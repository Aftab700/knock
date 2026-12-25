package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Aftab700/knock/internal/roles"
)

type Zone struct {
	ID        int64                `json:"id"`
	Name      string               `json:"name"`
	Apex      string               `json:"apex"`
	Role      string               `json:"role"`
	Retention InteractionRetention `json:"retention"`
}

func (s *Store) EnsureApex(ctx context.Context, apex string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO zones (name, apex) VALUES ($1, $1) ON CONFLICT (name) DO NOTHING`, apex)
	return err
}

func (s *Store) CreateDomain(ctx context.Context, apex string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO zones (name, apex) VALUES ($1, $1)`, apex)
	return err
}

func (s *Store) ZoneRecords(ctx context.Context) ([]Zone, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, apex FROM zones`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]Zone, 0)
	for rows.Next() {
		var record Zone
		if err := rows.Scan(&record.ID, &record.Name, &record.Apex); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *Store) ListZones(ctx context.Context, userID int64, administrator bool) ([]Zone, error) {
	query := `SELECT z.id, z.name, z.apex, $1::text, z.retention_days, z.retention_count
		FROM zones z WHERE z.name <> z.apex ORDER BY z.name`
	args := []any{roles.Administrator}
	if !administrator {
		query = `SELECT z.id, z.name, z.apex, m.role, z.retention_days, z.retention_count
			FROM zones z JOIN zone_members m ON m.zone_id = z.id WHERE m.user_id = $1 AND z.name <> z.apex ORDER BY z.name`
		args = []any{userID}
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	zones := make([]Zone, 0)
	for rows.Next() {
		var zone Zone
		if err := rows.Scan(&zone.ID, &zone.Name, &zone.Apex, &zone.Role, &zone.Retention.MaxAgeDays, &zone.Retention.MaxCount); err != nil {
			return nil, err
		}
		zones = append(zones, zone)
	}
	return zones, rows.Err()
}

func (s *Store) GetZone(ctx context.Context, id int64) (Zone, error) {
	var zone Zone
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, apex, retention_days, retention_count FROM zones WHERE id = $1`, id).
		Scan(&zone.ID, &zone.Name, &zone.Apex, &zone.Retention.MaxAgeDays, &zone.Retention.MaxCount)
	return zone, err
}

func (s *Store) CreateZone(ctx context.Context, name, apex string) (Zone, error) {
	var zone Zone
	err := s.DB.QueryRowContext(ctx, `INSERT INTO zones (name, apex) VALUES ($1, $2) RETURNING id, name, apex`, name, apex).Scan(&zone.ID, &zone.Name, &zone.Apex)
	zone.Role = roles.Administrator
	return zone, err
}

func (s *Store) DeleteZone(ctx context.Context, id int64) (zone Zone, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return zone, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback zone deletion: %w", rollbackErr))
		}
	}()
	if err = tx.QueryRowContext(ctx, `DELETE FROM zones WHERE id = $1 AND name <> apex RETURNING id, name, apex`, id).
		Scan(&zone.ID, &zone.Name, &zone.Apex); err != nil {
		return zone, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM events WHERE zone = $1`, zone.Name); err != nil {
		return zone, err
	}
	return zone, tx.Commit()
}

// CreateZoneForUser atomically creates a zone and assigns its creator Zone manager.
func (s *Store) CreateZoneForUser(ctx context.Context, name, apex string, userID int64) (zone Zone, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return zone, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback zone creation: %w", rollbackErr))
		}
	}()
	if err = tx.QueryRowContext(ctx, `INSERT INTO zones (name, apex) VALUES ($1, $2) RETURNING id, name, apex`, name, apex).Scan(&zone.ID, &zone.Name, &zone.Apex); err != nil {
		return zone, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO zone_members (zone_id, user_id, role) VALUES ($1, $2, $3)`, zone.ID, userID, roles.ZoneManager); err != nil {
		return zone, err
	}
	zone.Role = roles.ZoneManager
	return zone, tx.Commit()
}
