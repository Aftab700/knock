package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	MaxRetentionAgeDays = 36500
	MaxRetentionCount   = 1000000
	RetentionBatchSize  = 1000
)

type InteractionRetention struct {
	MaxAgeDays int `json:"max_age_days"`
	MaxCount   int `json:"max_count"`
}

func (s *Store) SetInteractionRetention(ctx context.Context, zoneID int64, policy InteractionRetention) error {
	return s.DB.QueryRowContext(ctx, `UPDATE zones SET retention_days = $2, retention_count = $3
		WHERE id = $1 AND name <> apex RETURNING id`, zoneID, policy.MaxAgeDays, policy.MaxCount).Scan(&zoneID)
}

func (s *Store) RetentionZonesAfter(ctx context.Context, after int64) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM zones
		WHERE id > $1 AND name <> apex AND (retention_days > 0 OR retention_count > 0)
		ORDER BY id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PruneInteractions applies one batch under the current policy. The zone lock
// serializes cleanup with policy updates, zone deletion and other workers.
func (s *Store) PruneInteractions(ctx context.Context, zoneID int64) (deleted int64, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback interaction cleanup: %w", rollbackErr))
		}
	}()
	var zone string
	var policy InteractionRetention
	err = tx.QueryRowContext(ctx, `SELECT name, retention_days, retention_count FROM zones
		WHERE id = $1 AND name <> apex AND (retention_days > 0 OR retention_count > 0)
		FOR NO KEY UPDATE SKIP LOCKED`, zoneID).Scan(&zone, &policy.MaxAgeDays, &policy.MaxCount)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	if policy.MaxAgeDays > 0 {
		result, err := tx.ExecContext(ctx, `DELETE FROM events WHERE NOT starred AND id IN (
			SELECT id FROM events WHERE zone = $1 AND NOT starred
				AND created_at < statement_timestamp() - make_interval(hours => $2::integer * 24)
			ORDER BY created_at, id LIMIT $3
		)`, zone, policy.MaxAgeDays, RetentionBatchSize)
		if err != nil {
			return 0, err
		}
		deleted, err = result.RowsAffected()
		if err != nil {
			return 0, err
		}
	}
	if policy.MaxCount > 0 && deleted < RetentionBatchSize {
		// Starred interactions count toward the limit but are never deleted.
		// Keep the newest unstarred IDs in any remaining slots. Allow capture
		// handlers time to finish saving rule matches and responses.
		result, err := tx.ExecContext(ctx, `DELETE FROM events WHERE NOT starred AND id IN (
			SELECT id FROM events WHERE zone = $1 AND NOT starred
				AND id <= (SELECT id FROM events WHERE zone = $1 AND NOT starred
					ORDER BY id DESC LIMIT 1 OFFSET GREATEST($2::bigint -
						(SELECT count(*) FROM (SELECT 1 FROM events WHERE zone = $1 AND starred LIMIT $2) AS stars), 0))
				AND created_at < statement_timestamp() - interval '1 minute'
			ORDER BY id LIMIT $3
		)`, zone, policy.MaxCount, RetentionBatchSize-deleted)
		if err != nil {
			return 0, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		deleted += count
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}
