package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Workstations is how the control plane registers workstation pools.
type Workstations struct {
	// Scope is the org login or owner/name the pools' scale sets register to.
	Scope         string
	RunnerGroupID int
	// MaxRunners caps each owner's pool, across their machines.
	MaxRunners int
	// Image is the runner image of Linux guests.
	Image string
	// AdminsOnly keeps members from adding their own machines.
	AdminsOnly bool
}

// Platform is a kind of guest a workstation starts.
type Platform struct {
	OS        string
	OSVersion string
	Slots     int
}

// maxPoolName keeps runner names, a pool name plus 9 characters, within
// what GitHub and protocol.RunnerName accept.
const maxPoolName = 40

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// WorkstationPool names an owner's pool for a platform, such as
// octocat-macos26-arm64. Logins that are too long to fit, or hold an
// underscore (managed users' logins do), are cut and given a hash, so the
// name stays unique and within a runs-on label's length.
func WorkstationPool(owner, os, osVersion, arch string) string {
	login := strings.ToLower(owner)
	platform := os + notName.ReplaceAllString(strings.ToLower(osVersion), "") + "-" + arch
	if name := login + "-" + platform; len(name) <= maxPoolName && !strings.Contains(login, "_") {
		return name
	}
	sum := sha256.Sum256([]byte(login))
	tag := hex.EncodeToString(sum[:])[:6]
	login = strings.Trim(notName.ReplaceAllString(login, "-"), "-")
	keep := min(len(login), maxPoolName-len(platform)-len(tag)-2)
	return strings.TrimRight(login[:keep], "-") + "-" + tag + "-" + platform
}

// EnsureWorkstationPools makes sure the workstation's owner has a pool for
// each platform the machine on arch offers, and returns the pools' names in
// platform order. A pools-file pool with the same name is ErrConflict. The
// machine offers the pools from the same transaction, so PruneWorkstationPools
// never removes one in between.
func (s *Store) EnsureWorkstationPools(ctx context.Context, ws Workstations, a Agent, arch string, platforms []Platform) ([]string, error) {
	owner := a.Owner
	names := make([]string, len(platforms))
	err := s.tx(ctx, func(tx pgx.Tx) error {
		added := false
		for i, p := range platforms {
			names[i] = WorkstationPool(owner, p.OS, p.OSVersion, arch)
			var mine bool
			var inserted bool
			err := tx.QueryRow(ctx, `
				INSERT INTO pools (name, scope, runner_group_id, arch, image, nano_cpus, memory_bytes, min_runners, max_runners, owner, os, os_version)
				VALUES ($1, $2, $3, $4, $5, 0, 0, 0, $6, $7, $8, $9)
				ON CONFLICT (name) DO UPDATE SET name = pools.name
				RETURNING lower(owner) = lower($7), xmax = 0`,
				names[i], ws.Scope, ws.RunnerGroupID, arch, ws.Image, ws.MaxRunners, owner, p.OS, p.OSVersion).Scan(&mine, &inserted)
			if err != nil {
				return fmt.Errorf("saving workstation pool %s: %w", names[i], err)
			}
			if !mine {
				return fmt.Errorf("pool %s belongs to the pools file or another owner: %w", names[i], ErrConflict)
			}
			added = added || inserted
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET pools = $2 WHERE id = $1", a.ID, names); err != nil {
			return fmt.Errorf("offering workstation pools: %w", err)
		}
		if !added {
			return nil
		}
		return notify(ctx, tx, fleetTopic)
	})
	return names, err
}

// PruneWorkstationPools removes workstation pools that no agent offers and
// no runner uses, such as an owner's last machine was revoked or moved to a
// newer image, and retires their scale sets. It returns the pools removed.
func (s *Store) PruneWorkstationPools(ctx context.Context) ([]string, error) {
	var pruned []string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM pools p
			WHERE p.owner <> ''
				AND NOT EXISTS (SELECT 1 FROM agents a WHERE p.name = ANY(a.pools))
				AND NOT EXISTS (SELECT 1 FROM runners r WHERE r.pool = p.name)
			RETURNING p.name, p.scope, p.scale_set_id`)
		if err != nil {
			return fmt.Errorf("pruning workstation pools: %w", err)
		}
		var retired []RetiredScaleSet
		var name, scope string
		var id int64
		if _, err := pgx.ForEachRow(rows, []any{&name, &scope, &id}, func() error {
			pruned = append(pruned, name)
			if id != 0 {
				retired = append(retired, RetiredScaleSet{ID: id, Scope: scope})
			}
			return nil
		}); err != nil {
			return fmt.Errorf("pruning workstation pools: %w", err)
		}
		for _, r := range retired {
			if _, err := tx.Exec(ctx, "INSERT INTO retired_scale_sets (id, scope) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING", r.ID, r.Scope); err != nil {
				return fmt.Errorf("retiring scale set %d: %w", r.ID, err)
			}
		}
		if len(pruned) == 0 {
			return nil
		}
		return notify(ctx, tx, fleetTopic)
	})
	return pruned, err
}

// DeviceLogin is a workstation waiting for its owner's approval.
type DeviceLogin struct {
	// DeviceHash is the hash of the code only the machine holds.
	DeviceHash []byte
	// UserCode is what the owner approves.
	UserCode   string
	Host       string
	OS         string
	Arch       string
	IP         string
	ApprovedBy string
	ExpiresAt  time.Time
}

// userCodeAlphabet leaves out vowels, so codes spell no words, and letters
// that look alike.
const userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// NewUserCode returns a code such as WDJB-MJHT: 8 letters, about 34 bits.
func NewUserCode() string {
	code := make([]byte, 0, 9)
	var b [1]byte
	for len(code) < 9 {
		if len(code) == 4 {
			code = append(code, '-')
			continue
		}
		_, _ = rand.Read(b[:]) // never fails; see crypto/rand.Read
		// Rejecting the top of the range keeps every letter equally likely.
		if b[0] < 240 {
			code = append(code, userCodeAlphabet[b[0]%byte(len(userCodeAlphabet))])
		}
	}
	return string(code)
}

// CreateDeviceLogin saves a login. A user code already in use is ErrConflict.
func (s *Store) CreateDeviceLogin(ctx context.Context, d DeviceLogin) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO device_logins (device_hash, user_code, host, os, arch, ip, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		d.DeviceHash, d.UserCode, d.Host, d.OS, d.Arch, d.IP, d.ExpiresAt)
	if isUniqueViolation(err) {
		return fmt.Errorf("user code %s: %w", d.UserCode, ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("saving device login: %w", err)
	}
	return nil
}

const deviceLoginColumns = "device_hash, user_code, host, os, arch, ip, approved_by, expires_at"

// PendingDeviceLogin finds an unexpired login nobody has approved yet.
func (s *Store) PendingDeviceLogin(ctx context.Context, userCode string, now time.Time) (DeviceLogin, error) {
	var d DeviceLogin
	err := s.db.QueryRow(ctx, "SELECT "+deviceLoginColumns+" FROM device_logins WHERE user_code = $1 AND expires_at > $2 AND approved_by = ''",
		userCode, now).Scan(&d.DeviceHash, &d.UserCode, &d.Host, &d.OS, &d.Arch, &d.IP, &d.ApprovedBy, &d.ExpiresAt)
	if err == pgx.ErrNoRows {
		return DeviceLogin{}, fmt.Errorf("device login %s: %w", userCode, ErrNotFound)
	}
	if err != nil {
		return DeviceLogin{}, fmt.Errorf("reading device login: %w", err)
	}
	return d, nil
}

// ApproveDeviceLogin makes the machine behind an unexpired, unapproved user
// code login's workstation.
func (s *Store) ApproveDeviceLogin(ctx context.Context, userCode, login, ip string, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var host string
		err := tx.QueryRow(ctx, `
			UPDATE device_logins SET approved_by = $2 WHERE user_code = $1 AND expires_at > $3 AND approved_by = ''
			RETURNING host`, userCode, login, now).Scan(&host)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("device login %s: %w", userCode, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("approving device login: %w", err)
		}
		return addAuditEvent(ctx, tx, AuditEvent{At: now, Actor: login, Action: AuditDeviceApproved, Subject: host, IP: ip})
	})
}

// FinishDeviceLogin trades an approved login for a workstation agent owned by
// its approver, with credentialHash. It reports pending while nobody has
// approved it; an unknown or expired login is ErrNotFound.
func (s *Store) FinishDeviceLogin(ctx context.Context, deviceHash, credentialHash []byte, now time.Time) (Agent, bool, error) {
	var agent Agent
	pending := false
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var host, owner, ip string
		err := tx.QueryRow(ctx, "SELECT host, approved_by, ip FROM device_logins WHERE device_hash = $1 AND expires_at > $2 FOR UPDATE",
			deviceHash, now).Scan(&host, &owner, &ip)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("device login: %w", ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("reading device login: %w", err)
		}
		if owner == "" {
			pending = true
			return nil
		}
		if _, err := tx.Exec(ctx, "DELETE FROM device_logins WHERE device_hash = $1", deviceHash); err != nil {
			return fmt.Errorf("spending device login: %w", err)
		}
		name, err := freeAgentName(ctx, tx, agentName(host))
		if err != nil {
			return err
		}
		id, err := uuid.NewRandomFromReader(rand.Reader)
		if err != nil {
			return fmt.Errorf("making agent ID: %w", err)
		}
		agent, err = scanAgent(tx.QueryRow(ctx, `
			INSERT INTO agents (id, name, credential_hash, owner, created_at) VALUES ($1, $2, $3, $4, $5)
			RETURNING `+agentColumns, id, name, credentialHash, owner, now))
		if err != nil {
			return fmt.Errorf("creating agent %s: %w", name, err)
		}
		if err := addAuditEvent(ctx, tx, AuditEvent{At: now, Actor: name, Action: AuditAgentEnrolled, Subject: "workstation of " + owner, IP: ip}); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic)
	})
	return agent, pending, err
}

// DeleteExpiredDeviceLogins forgets logins nobody finished in time.
func (s *Store) DeleteExpiredDeviceLogins(ctx context.Context, now time.Time) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM device_logins WHERE expires_at <= $1", now); err != nil {
		return fmt.Errorf("deleting expired device logins: %w", err)
	}
	return nil
}

// agentName turns a host name into an agent name: lowercase letters, digits
// and dashes, as servers are named.
func agentName(host string) string {
	host, _, _ = strings.Cut(strings.ToLower(host), ".")
	name := strings.Trim(notName.ReplaceAllString(host, "-"), "-")
	if len(name) > 50 {
		name = strings.TrimRight(name[:50], "-")
	}
	if name == "" {
		return "workstation"
	}
	return name
}

// freeAgentName returns base, or base-2, base-3 and so on, whichever no agent
// or enrollment token has taken.
func freeAgentName(ctx context.Context, tx pgx.Tx, base string) (string, error) {
	rows, err := tx.Query(ctx, `
		SELECT name FROM agents WHERE name = $1 OR name LIKE $1 || '-%'
		UNION SELECT name FROM enrollment_tokens WHERE name = $1 OR name LIKE $1 || '-%'`, base)
	if err != nil {
		return "", fmt.Errorf("listing agent names: %w", err)
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", fmt.Errorf("listing agent names: %w", err)
	}
	used := map[string]bool{}
	for _, name := range taken {
		used[name] = true
	}
	name := base
	for n := 2; used[name]; n++ {
		name = base + "-" + strconv.Itoa(n)
	}
	return name, nil
}
