package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Audit actions, as stored and as the API reports them.
const (
	AuditSignedIn               = "signed_in"
	AuditSignInRefused          = "sign_in_refused"
	AuditSignedOut              = "signed_out"
	AuditMembershipLost         = "membership_lost"
	AuditSignedOutEveryone      = "signed_out_everyone"
	AuditEnrollmentTokenCreated = "enrollment_token_created"
	AuditAgentEnrolled          = "agent_enrolled"
	AuditAgentRevoked           = "agent_revoked"
	AuditDeviceApproved         = "device_approved"
	AuditAgentPaused            = "agent_paused"
	AuditAgentResumed           = "agent_resumed"
)

// AuditEvent records who did what to whom, and from where.
type AuditEvent struct {
	ID      int64
	At      time.Time
	Actor   string
	Action  string
	Subject string
	IP      string
}

func (s *Store) AddAuditEvent(ctx context.Context, e AuditEvent) error {
	return addAuditEvent(ctx, s.db, e)
}

func addAuditEvent(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, e AuditEvent) error {
	_, err := db.Exec(ctx, "INSERT INTO audit_events (at, actor, action, subject, ip) VALUES ($1, $2, $3, $4, $5)",
		e.At, e.Actor, e.Action, e.Subject, e.IP)
	if err != nil {
		return fmt.Errorf("recording audit event: %w", err)
	}
	return nil
}

// ListAuditEvents returns up to limit events, newest first, older than
// beforeID when it is set.
func (s *Store) ListAuditEvents(ctx context.Context, beforeID int64, limit int) ([]AuditEvent, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, at, actor, action, subject, ip FROM audit_events
		WHERE $1 = 0 OR id < $1 ORDER BY id DESC LIMIT $2`, beforeID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing audit events: %w", err)
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AuditEvent, error) {
		var e AuditEvent
		return e, row.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Subject, &e.IP)
	})
	if err != nil {
		return nil, fmt.Errorf("listing audit events: %w", err)
	}
	return events, nil
}
