package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migrationStep struct {
	name  string
	apply func(context.Context, *sql.Tx) error
}

var migrationSteps = [...]migrationStep{
	{name: "001_schema", apply: applyInitialSchema},
	{name: "002_single_administrator", apply: applySingleAdministrator},
	{name: "003_manage_templates", apply: applyManageTemplates},
	{name: "004_interaction_retention", apply: applyInteractionRetention},
	{name: "005_dns_response_sequence", apply: applyDNSResponseSequence},
	{name: "006_starred_interactions", apply: applyStarredInteractions},
}

func applyStarredInteractions(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/006_starred_interactions.sql")
	if err != nil {
		return fmt.Errorf("read starred interactions migration: %w", err)
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func applyDNSResponseSequence(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/005_dns_response_sequence.sql")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func applyInteractionRetention(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/004_interaction_retention.sql")
	if err != nil {
		return fmt.Errorf("read interaction retention migration: %w", err)
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func applyManageTemplates(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/003_manage_templates.sql")
	if err != nil {
		return fmt.Errorf("read manage templates migration: %w", err)
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func applySingleAdministrator(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/002_single_administrator.sql")
	if err != nil {
		return fmt.Errorf("read single administrator migration: %w", err)
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func applyInitialSchema(ctx context.Context, tx *sql.Tx) error {
	schema, err := migrationFiles.ReadFile("migrations/001_schema.sql")
	if err != nil {
		return fmt.Errorf("read initial schema: %w", err)
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func appliedMigrations(ctx context.Context, tx *sql.Tx) (count int, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT version, name FROM schema_migrations ORDER BY version`)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var version int
		var name string
		if err := rows.Scan(&version, &name); err != nil {
			return 0, err
		}
		if version != count+1 || count >= len(migrationSteps) || name != migrationSteps[count].name {
			return 0, fmt.Errorf("unknown or out-of-order database migration %d (%q)", version, name)
		}
		count++
	}
	return count, rows.Err()
}

// The transaction lock prevents two server instances from applying the same
// migration concurrently. A schema change and its version commit together.
func applyMigrations(ctx context.Context, database *sql.DB) (err error) {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback database migrations: %w", rollbackErr))
		}
	}()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(0x5048415255534d47)); err != nil {
		return fmt.Errorf("lock database migrations: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY CHECK (version > 0),
		name TEXT NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("create migration history: %w", err)
	}
	count, err := appliedMigrations(ctx, tx)
	if err != nil {
		return fmt.Errorf("read migration history: %w", err)
	}
	for i := count; i < len(migrationSteps); i++ {
		step := migrationSteps[i]
		if err := step.apply(ctx, tx); err != nil {
			return fmt.Errorf("apply migration %s: %w", step.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, i+1, step.name); err != nil {
			return fmt.Errorf("record migration %s: %w", step.name, err)
		}
	}
	return tx.Commit()
}
