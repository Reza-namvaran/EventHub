package tests

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Reza-namvaran/EventHub/authz-service/internal/adapters/outbound/postgres"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/infrastructure/database"
)

// setupDB creates a fresh database for this test run, applies the service's
// migrations twice (the second run must be a no-op) and returns a superuser pool.
//
//	EVENTHUB_TEST_PG='postgres://postgres:pw@localhost:55432/postgres?sslmode=disable' go test ./tests -v
func setupDB(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	adminURL := os.Getenv("EVENTHUB_TEST_PG")
	if adminURL == "" {
		t.Skip("EVENTHUB_TEST_PG not set: skipping PostgreSQL integration test")
	}
	name := "eh_test_" + strings.ReplaceAll("authz-service", "-", "_")
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer admin.Close(ctx)
	for _, stmt := range []string{"DROP DATABASE IF EXISTS " + name + " WITH (FORCE)", "CREATE DATABASE " + name} {
		if _, err := admin.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	dbURL := withDatabase(adminURL, name, "")
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Migrate(ctx, conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if again, err := database.Migrate(ctx, conn); err != nil || len(again) != 0 {
		t.Fatalf("second migrate run: applied=%v err=%v", again, err)
	}
	conn.Close(ctx)
	pool, err := postgres.Connect(ctx, dbURL, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, adminURL
}

// loginPool connects as a login role that inherits group (a least-privilege
// role created by the migrations), so RLS and REVOKEs are really exercised.
func loginPool(t *testing.T, adminURL, group string) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	login := group + "_test_login"
	if _, err := admin.Exec(ctx, `DO $$ BEGIN CREATE ROLE `+login+` LOGIN PASSWORD 'pw' IN ROLE `+group+`;
		EXCEPTION WHEN duplicate_object THEN NULL; END $$`); err != nil {
		t.Fatal(err)
	}
	name := "eh_test_" + strings.ReplaceAll("authz-service", "-", "_")
	pool, err := postgres.Connect(ctx, withDatabase(adminURL, name, login), "test-app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func withDatabase(raw, database, user string) string {
	u, _ := url.Parse(raw)
	u.Path = "/" + database
	if user != "" {
		u.User = url.UserPassword(user, "pw")
	}
	return u.String()
}

// bus is an in-memory stand-in for NATS JetStream used with postgres.RelayOnce.
type bus struct {
	mu   sync.Mutex
	msgs []message
}

type message struct {
	subject, id string
	payload     []byte
}

func (b *bus) Publish(_ context.Context, subject, id string, payload []byte, _ map[string]string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.msgs = append(b.msgs, message{subject, id, payload})
	return nil
}

func (b *bus) take(subject string) []message {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out, rest []message
	for _, m := range b.msgs {
		if m.subject == subject {
			out = append(out, m)
		} else {
			rest = append(rest, m)
		}
	}
	b.msgs = rest
	return out
}

// must unwraps (value, error); an error panics, which fails the test with the line.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("want error %v, got %v", target, err)
	}
}
