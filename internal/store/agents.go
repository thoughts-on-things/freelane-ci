package store

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// Agent is a node agent and what it last said it offers.
type Agent struct {
	ID         string
	Name       string
	Arch       string
	Slots      int
	Pools      []string
	Version    string
	Cache      bool
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// Offer is what an agent announces when it connects.
type Offer struct {
	Arch    string
	Slots   int
	Pools   []string
	Version string
	Cache   bool
}

const agentColumns = "id, name, arch, slots, pools, version, cache, created_at, coalesce(last_seen_at, 'epoch')"

func scanAgent(row pgx.Row) (Agent, error) {
	var a Agent
	var id uuid.UUID
	err := row.Scan(&id, &a.Name, &a.Arch, &a.Slots, &a.Pools, &a.Version, &a.Cache, &a.CreatedAt, &a.LastSeenAt)
	a.ID = id.String()
	if a.LastSeenAt.Equal(time.Unix(0, 0)) {
		a.LastSeenAt = time.Time{}
	}
	return a, err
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
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE agents SET arch = $2, slots = $3, pools = $4, version = $5, cache = $6, last_seen_at = $7
			WHERE id = $1`, id, offer.Arch, offer.Slots, offer.Pools, offer.Version, offer.Cache, now)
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

// TouchAgent records that an agent was seen at now. It notifies only when
// the agent had been silent for longer than quiet, so the dashboard learns it
// came back without a notification per report.
func (s *Store) TouchAgent(ctx context.Context, id string, now time.Time, quiet time.Duration) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var last *time.Time
		err := tx.QueryRow(ctx, "SELECT last_seen_at FROM agents WHERE id = $1 FOR UPDATE", id).Scan(&last)
		if err == pgx.ErrNoRows {
			return fmt.Errorf("agent %s: %w", id, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("reading agent: %w", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET last_seen_at = $2 WHERE id = $1", id, now); err != nil {
			return fmt.Errorf("touching agent: %w", err)
		}
		if last == nil || now.Sub(*last) > quiet {
			return notify(ctx, tx, fleetTopic)
		}
		return nil
	})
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

// Serves reports whether the agent may run p's runners now: it is online,
// serves the pool and runs on its architecture.
func (a Agent) Serves(p Pool, now time.Time) bool {
	return a.Online(now) && a.Arch == p.Arch && slices.Contains(a.Pools, p.Name)
}

// Online reports whether the agent reported recently enough to get work.
func (a Agent) Online(now time.Time) bool {
	return !a.LastSeenAt.IsZero() && now.Sub(a.LastSeenAt) < OfflineAfter
}
