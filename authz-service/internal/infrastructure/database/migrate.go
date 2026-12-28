// Package database applies this service's embedded SQL migrations.
//
// Scripts in migrations/ run in file-name order, each in its own transaction.
// Applied scripts are recorded in public.schema_migrations with a SHA-256
// checksum: editing a script after it was applied is reported as an error
// instead of being silently skipped. An advisory lock stops two replicas
// migrating the same database at the same time.
package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5"

	"github.com/Reza-namvaran/EventHub/authz-service/migrations"
)

// Migrate applies every script not yet applied and returns their names.
func Migrate(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	return MigrateFS(ctx, conn, migrations.FS)
}

func MigrateFS(ctx context.Context, conn *pgx.Conn, scripts fs.FS) ([]string, error) {
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('eventhub.migrate'))`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('eventhub.migrate'))`)

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS public.schema_migrations (
			script      text        PRIMARY KEY,
			checksum    text        NOT NULL,
			applied_at  timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return nil, err
	}

	names, err := fs.Glob(scripts, "*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)

	var applied []string
	for _, name := range names {
		body, err := fs.ReadFile(scripts, name)
		if err != nil {
			return applied, err
		}
		sum := sha256.Sum256(body)
		checksum := hex.EncodeToString(sum[:])

		var existing string
		err = conn.QueryRow(ctx, `SELECT checksum FROM public.schema_migrations WHERE script = $1`, name).Scan(&existing)
		switch {
		case err == nil && existing == checksum:
			continue // already applied, unchanged
		case err == nil:
			return applied, fmt.Errorf("%s was edited after it was applied; add a new script instead", name)
		case !errors.Is(err, pgx.ErrNoRows):
			return applied, err
		}

		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			// Simple protocol: one script holds many statements, including DO blocks.
			if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			_, err := tx.Exec(ctx, `INSERT INTO public.schema_migrations (script, checksum) VALUES ($1, $2)`, name, checksum)
			return err
		})
		if err != nil {
			return applied, err
		}
		applied = append(applied, name)
	}
	return applied, nil
}
