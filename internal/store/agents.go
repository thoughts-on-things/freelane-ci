package store

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// Agent is a node agent and what it last said it offers.
type Agent struct {
	ID    string
	Name  string
	Arch  string
	Slots int
	Pools []string
	// PoolSlots caps how many of a pool's runners the agent runs at once,
	// below Slots. Only workstations set it.
	PoolSlots  map[string]int
	Version    string
	Cache      bool
	CreatedAt  time.Time
	LastSeenAt time.Time
	// Owner is the GitHub login of a workstation's owner; empty for servers.
	Owner string
	// Away is why a workstation said it takes no new jobs; empty when it does.
	Away string
	// PausedUntil is when a paused workstation takes jobs again.
	PausedUntil time.Time
}

// Why a workstation takes no new jobs, as it reports.
const (
	AwayOnBattery = "on_battery"
	AwayInUse     = "in_use"
)

// Offer is what an agent announces when it connects.
type Offer struct {
	Arch      string
	Slots     int
	Pools     []string
	PoolSlots map[string]int
	Version   string
	Cache     bool
}

const agentColumns = "id, name, arch, slots, pools, pool_slots, version, cache, created_at, coalesce(last_seen_at, 'epoch'), " +
	"owner, away, coalesce(paused_until, 'epoch')"

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	var id uuid.UUID
	err := row.Scan(&id, &a.Name, &a.Arch, &a.Slots, &a.Pools, &a.PoolSlots, &a.Version, &a.Cache, &a.CreatedAt, &a.LastSeenAt,
		&a.Owner, &a.Away, &a.PausedUntil)
	a.ID = id.String()
	a.LastSeenAt = unlessEpoch(a.LastSeenAt)
	a.PausedUntil = unlessEpoch(a.PausedUntil)
	return a, err
}

// unlessEpoch turns the epoch that stands in for NULL back into the zero time.
func unlessEpoch(t time.Time) time.Time {
	if t.Equal(time.Unix(0, 0)) {
		return time.Time{}
	}
	return t
}

// CreateEnrollmentToken stores the hash of a token that enrolls one agent
// named name. It fails with ErrConflict while that name is taken.
func (s *Store) CreateEnrollmentToken(ctx context.Context, tokenHash []byte, name, createdBy string, expires time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var taken bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM agents WHERE name = $1)", name).Scan(&taken); err != nil {
			return fmt.Errorf("checking agent name: %w", err)
		}
		if taken {
			return fmt.Errorf("an agent named %s: %w", name, ErrConflict)
		}
		// An unused token for the same name is replaced, so a lost one can be reissued.
		_, err := tx.Exec(ctx, `
			INSERT INTO enrollment_tokens (token_hash, name, created_by, expires_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (name) DO UPDATE SET token_hash = EXCLUDED.token_hash, created_by = EXCLUDED.created_by, expires_at = EXCLUDED.expires_at`,
			tokenHash, name, createdBy, expires)
		if err != nil {
			return fmt.Errorf("saving enrollment token: %w", err)
		}
		return nil
	})
}

// Enroll spends an unexpired enrollment token and creates its agent with the
// credential hash. An unknown, used or expired token is ErrNotFound.
func (s *Store) Enroll(ctx context.Context, tokenHash, credentialHash []byte, ip string, now time.Time) (Agent, error) {
	var agent Agent
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var name, createdBy string
		err := tx.QueryRow(ctx, "DELETE FROM enrollment_tokens WHERE token_hash = $1 AND expires_at > $2 RETURNING name, created_by", tokenHash, now).Scan(&name, &createdBy)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("enrollment token: %w", ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("spending enrollment token: %w", err)
		}
		id, err := uuid.NewRandomFromReader(rand.Reader)
		if err != nil {
			return fmt.Errorf("making agent ID: %w", err)
		}
		agent, err = scanAgent(tx.QueryRow(ctx, `
			INSERT INTO agents (id, name, credential_hash, created_at) VALUES ($1, $2, $3, $4)
			RETURNING `+agentColumns, id, name, credentialHash, now))
		if isUniqueViolation(err) {
			return fmt.Errorf("an agent named %s: %w", name, ErrConflict)
		}
		if err != nil {
			return fmt.Errorf("creating agent %s: %w", name, err)
		}
		if err := addAuditEvent(ctx, tx, AuditEvent{At: now, Actor: name, Action: AuditAgentEnrolled, Subject: "token from " + createdBy, IP: ip}); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic)
	})
	return agent, err
}

// AgentByCredential finds the agent a credential hash belongs to.
func (s *Store) AgentByCredential(ctx context.Context, credentialHash []byte) (Agent, error) {
	a, err := scanAgent(s.db.QueryRow(ctx, "SELECT "+agentColumns+" FROM agents WHERE credential_hash = $1", credentialHash))
	if err == pgx.ErrNoRows {
		return Agent{}, fmt.Errorf("agent credential: %w", ErrNotFound)
	}
	if err != nil {
		return Agent{}, fmt.Errorf("reading agent: %w", err)
	}
	return a, nil
}

// SaveOffer records what an agent offers and that it was seen at now.
func (s *Store) SaveOffer(ctx context.Context, id string, offer Offer, now time.Time) error {
	poolSlots := offer.PoolSlots
	if poolSlots == nil {
		poolSlots = map[string]int{}
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE agents SET arch = $2, slots = $3, pools = $4, pool_slots = $5, version = $6, cache = $7, last_seen_at = $8
			WHERE id = $1`, id, offer.Arch, offer.Slots, offer.Pools, poolSlots, offer.Version, offer.Cache, now)
		if err != nil {
			return fmt.Errorf("saving agent offer: %w", err)
		}
		// Replan unsent work if the agent dropped a pool or can no longer
		// fit its placements. Registered runners may already have jobs.
		_, err = tx.Exec(ctx, `
			DELETE FROM runners r USING pools p
			WHERE r.agent_id = $1 AND r.pool = p.name
				AND r.state IN ('pending', 'starting') AND r.github_runner_id = 0
				AND (p.arch <> $2 OR NOT (r.pool = ANY($3))
					OR (SELECT count(*) FROM runners WHERE agent_id = $1) > $4)`,
			id, offer.Arch, offer.Pools, offer.Slots)
		if err != nil {
			return fmt.Errorf("releasing stale placements: %w", err)
		}
		return notify(ctx, tx, fleetTopic)
	})
}

// TouchAgent records that an agent was seen at now and why it is away, if
// it is. It notifies only when the agent had been silent for longer than
// quiet or its away reason changed, so the dashboard learns what changed
// without a notification per report.
func (s *Store) TouchAgent(ctx context.Context, id string, away string, now time.Time, quiet time.Duration) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var last *time.Time
		var wasAway string
		err := tx.QueryRow(ctx, "SELECT last_seen_at, away FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&last, &wasAway)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("agent %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("reading agent: %w", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET last_seen_at = $2, away = $3 WHERE id = $1", id, now, away); err != nil {
			return fmt.Errorf("touching agent: %w", err)
		}
		if last == nil || now.Sub(*last) > quiet || away != wasAway {
			return notify(ctx, tx, fleetTopic)
		}
		return nil
	})
}

// PauseAgent stops a workstation getting new jobs until until, or resumes it
// when until is zero. Servers can't be paused (ErrConflict). by is the user
// or agent that asked, for the audit log.
func (s *Store) PauseAgent(ctx context.Context, id string, until time.Time, by, ip string, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var name, owner string
		err := tx.QueryRow(ctx, "SELECT name, owner FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&name, &owner)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("agent %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("reading agent: %w", err)
		}
		if owner == "" {
			return fmt.Errorf("%s is a server, not a workstation: %w", name, ErrConflict)
		}
		var pausedUntil *time.Time
		event := AuditEvent{At: now, Actor: by, Action: AuditAgentResumed, Subject: name, IP: ip}
		if !until.IsZero() {
			pausedUntil = &until
			event.Action = AuditAgentPaused
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET paused_until = $2 WHERE id = $1", id, pausedUntil); err != nil {
			return fmt.Errorf("pausing agent: %w", err)
		}
		if err := addAuditEvent(ctx, tx, event); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic)
	})
}

func (s *Store) GetAgent(ctx context.Context, id string) (Agent, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Agent{}, fmt.Errorf("agent %q: %w", id, ErrNotFound)
	}
	a, err := scanAgent(s.db.QueryRow(ctx, "SELECT "+agentColumns+" FROM agents WHERE id = $1", id))
	if err == pgx.ErrNoRows {
		return Agent{}, fmt.Errorf("agent %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Agent{}, fmt.Errorf("reading agent: %w", err)
	}
	return a, nil
}

func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.Query(ctx, "SELECT "+agentColumns+" FROM agents ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("listing agents: %w", err)
	}
	agents, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Agent, error) { return scanAgent(row) })
	if err != nil {
		return nil, fmt.Errorf("listing agents: %w", err)
	}
	return agents, nil
}

// DeleteAgent removes an agent and its runners' rows, returning its name and
// those runners so the caller can deregister them.
func (s *Store) DeleteAgent(ctx context.Context, id string, now time.Time) (string, []Runner, error) {
	var name string
	var runners []Runner
	err := s.tx(ctx, func(tx pgx.Tx) error {
		// Block new placements, then lock the runners so the cascade removes
		// exactly the registrations we return for cleanup.
		err := tx.QueryRow(ctx, "SELECT name FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&name)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("agent %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("locking agent: %w", err)
		}
		runners, err = s.queryRunners(ctx, tx, "WHERE agent_id = $1 FOR UPDATE", id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM agents WHERE id = $1", id); err != nil {
			return fmt.Errorf("deleting agent: %w", err)
		}
		if err := closeJobs(ctx, tx, runners, now); err != nil {
			return err
		}
		return notify(ctx, tx, fleetTopic, agentTopic(id))
	})
	return name, runners, err
}

// OfflineAfter is how long an agent may go without reporting, three missed
// reports, before it counts as offline.
const OfflineAfter = 3 * protocol.ReportEvery

// Serves reports whether the agent may run p's runners now: it is
// available, serves the pool, runs on its architecture and, for a
// workstation pool, belongs to the pool's owner.
func (a Agent) Serves(p Pool, now time.Time) bool {
	return a.Available(now) && a.Arch == p.Arch && strings.EqualFold(a.Owner, p.Owner) && slices.Contains(a.Pools, p.Name)
}

// Available reports whether the agent takes new jobs now: it is online, and
// a workstation neither away nor paused.
func (a Agent) Available(now time.Time) bool {
	return a.Online(now) && a.Away == "" && !now.Before(a.PausedUntil)
}

// Room is how many more of p's runners the agent can start, given how many
// runners it runs in all (used) and in p (inPool).
func (a Agent) Room(p Pool, used, inPool int) int {
	free := a.Slots - used
	if limit, ok := a.PoolSlots[p.Name]; ok {
		free = min(free, limit-inPool)
	}
	return max(0, free)
}

// Online reports whether the agent reported recently enough to get work.
func (a Agent) Online(now time.Time) bool {
	return !a.LastSeenAt.IsZero() && now.Sub(a.LastSeenAt) < OfflineAfter
}
