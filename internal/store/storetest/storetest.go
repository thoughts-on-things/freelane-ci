// Package storetest gives each test its own empty Postgres database.
package storetest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

// EnvVar names the Postgres server tests use, as a URL whose user may create databases.
const EnvVar = "FREELANE_TEST_DATABASE_URL"

// New creates a database, opens a migrated Store on it, and drops both when t ends.
func New(t testing.TB) *store.Store {
	t.Helper()
	s, _ := NewWithURL(t)
	return s
}

// NewWithURL is New that also returns the database's URL.
func NewWithURL(t testing.TB) (*store.Store, string) {
	t.Helper()
	base := os.Getenv(EnvVar)
	if base == "" {
		t.Fatalf("set %s to a Postgres server, such as postgres://postgres@127.0.0.1:5432/postgres (see CONTRIBUTING.md)", EnvVar)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connecting to %s: %v", EnvVar, err)
	}
	name := "freelane_test_" + strings.ToLower(rand.Text()[:12])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("creating test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("dropping test database: %v", err)
		}
		_ = admin.Close(ctx)
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parsing %s: %v", EnvVar, err)
	}
	u.Path = "/" + name
	s, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}
	t.Cleanup(s.Close)
	return s, u.String()
}

// Must fails t on err, for test setup.
func Must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(fmt.Errorf("setup: %w", err))
	}
}
