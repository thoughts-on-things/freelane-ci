package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Session is a GitHub sign-in.
type Session struct {
	Login string
	Admin bool
	// CheckedAt is when GitHub last confirmed the user's membership and role.
	CheckedAt time.Time
}

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, sess Session, expires time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO sessions (token_hash, login, admin, checked_at, expires_at) VALUES ($1, $2, $3, $4, $5)",
		tokenHash, sess.Login, sess.Admin, sess.CheckedAt, expires)
	if err != nil {
		return fmt.Errorf("saving session: %w", err)
	}
	return nil
}

// GetSession returns an unexpired session.
func (s *Store) GetSession(ctx context.Context, tokenHash []byte, now time.Time) (Session, error) {
	var sess Session
	err := s.db.QueryRow(ctx, "SELECT login, admin, checked_at FROM sessions WHERE token_hash = $1 AND expires_at > $2", tokenHash, now).
		Scan(&sess.Login, &sess.Admin, &sess.CheckedAt)
	if err == pgx.ErrNoRows {
		return Session{}, fmt.Errorf("session: %w", ErrNotFound)
	}
	if err != nil {
		return Session{}, fmt.Errorf("reading session: %w", err)
	}
	return sess, nil
}

// RecheckedSession records that GitHub confirmed a session's user again, with their role now.
func (s *Store) RecheckedSession(ctx context.Context, tokenHash []byte, admin bool, now time.Time) error {
	if _, err := s.db.Exec(ctx, "UPDATE sessions SET admin = $2, checked_at = $3 WHERE token_hash = $1", tokenHash, admin, now); err != nil {
		return fmt.Errorf("updating session: %w", err)
	}
	return nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", tokenHash); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}
	return nil
}

// DeleteSessions signs everyone out and returns how many sessions ended.
func (s *Store) DeleteSessions(ctx context.Context) (int64, error) {
	tag, err := s.db.Exec(ctx, "DELETE FROM sessions")
	if err != nil {
		return 0, fmt.Errorf("deleting sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}
