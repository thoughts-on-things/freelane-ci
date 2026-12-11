package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, login string, expires time.Time) error {
	if _, err := s.db.Exec(ctx, "INSERT INTO sessions (token_hash, login, expires_at) VALUES ($1, $2, $3)", tokenHash, login, expires); err != nil {
		return fmt.Errorf("saving session: %w", err)
	}
	return nil
}

// SessionLogin returns who an unexpired session belongs to.
func (s *Store) SessionLogin(ctx context.Context, tokenHash []byte, now time.Time) (string, error) {
	var login string
	err := s.db.QueryRow(ctx, "SELECT login FROM sessions WHERE token_hash = $1 AND expires_at > $2", tokenHash, now).Scan(&login)
	if err == pgx.ErrNoRows {
		return "", fmt.Errorf("session: %w", ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("reading session: %w", err)
	}
	return login, nil
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", tokenHash); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}
	return nil
}
