// Package postgres is the outbound PostgreSQL adapter of this service. This file
// holds the plumbing every repository here uses: connection pools, transactions that carry the tenant context for
// row-level security, retry on serialisation failures, and translation of
// PostgreSQL errors into domain errors.
//
// EventHub is database-first: there is no ORM. Each service adapter writes
// plain SQL and executes it with pgx.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect opens a pooled connection to one service database.
// statement_timeout and lock_timeout stop a slow query or a lock queue from
// exhausting the pool during a traffic spike.
func Connect(ctx context.Context, dsn, appName string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	rp := cfg.ConnConfig.RuntimeParams
	rp["application_name"] = appName
	rp["statement_timeout"] = "5000"
	rp["lock_timeout"] = "2000"
	rp["idle_in_transaction_session_timeout"] = "10000"
	rp["timezone"] = "UTC"

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return pool, nil
}

// Querier is satisfied by *pgxpool.Pool, *pgxpool.Conn and pgx.Tx, so
// repository methods work both standalone and inside a caller's transaction.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Scope is the security context of one request, taken from the verified JWT.
// It is written into transaction-local settings that the RLS policies read.
type Scope struct {
	OrgID  uuid.UUID // acting organisation (organiser screens); uuid.Nil if none
	UserID uuid.UUID // acting user; uuid.Nil for background jobs
	System bool      // trusted internal job (sweeper, event consumer)
}

// SystemScope is used by background workers and message consumers.
var SystemScope = Scope{System: true}

// WithTx runs fn in one transaction with the scope applied via SET LOCAL
// (set_config(..., true)), so it can never leak to the next user of the
// pooled connection. Serialisation failures and deadlocks are retried.
func WithTx(ctx context.Context, pool *pgxpool.Pool, scope Scope, fn func(tx pgx.Tx) error) error {
	const maxAttempts = 3
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if err := applyScope(ctx, tx, scope); err != nil {
				return err
			}
			return fn(tx)
		})
		if !isRetryable(err) {
			return err
		}
		time.Sleep(time.Duration(attempt*attempt) * 10 * time.Millisecond)
	}
	return err
}

func applyScope(ctx context.Context, tx pgx.Tx, s Scope) error {
	str := func(id uuid.UUID) string {
		if id == uuid.Nil {
			return ""
		}
		return id.String()
	}
	scope := ""
	if s.System {
		scope = "system"
	}
	_, err := tx.Exec(ctx, `
		SELECT set_config('app.org_id',  $1, true),
		       set_config('app.user_id', $2, true),
		       set_config('app.scope',   $3, true)`,
		str(s.OrgID), str(s.UserID), scope)
	return err
}

func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01" // serialization_failure, deadlock_detected
	}
	return false
}
