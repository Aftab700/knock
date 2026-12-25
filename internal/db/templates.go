package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Aftab700/knock/internal/templates"
)

const customTemplatePrefix = "custom-"

// ListTemplates returns the templates saved in the shared catalog.
func (s *Store) ListTemplates(ctx context.Context) (result []templates.Template, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, data FROM global_templates WHERE id LIKE $1 AND deleted = false ORDER BY id`, customTemplatePrefix+"%")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	items := make([]templates.Template, 0)
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var item templates.Template
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("decode template %q: %w", id, err)
		}
		item.ID = id
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) GetTemplate(ctx context.Context, id string) (templates.Template, error) {
	if !strings.HasPrefix(id, customTemplatePrefix) {
		return templates.Template{}, sql.ErrNoRows
	}
	var raw []byte
	var deleted bool
	err := s.DB.QueryRowContext(ctx, `SELECT data, deleted FROM global_templates WHERE id = $1`, id).Scan(&raw, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return templates.Template{}, sql.ErrNoRows
	}
	if err != nil {
		return templates.Template{}, err
	}
	if deleted {
		return templates.Template{}, sql.ErrNoRows
	}
	var item templates.Template
	if err := json.Unmarshal(raw, &item); err != nil {
		return templates.Template{}, fmt.Errorf("decode template %q: %w", id, err)
	}
	item.ID = id
	return item, nil
}

func (s *Store) CreateTemplate(ctx context.Context, item templates.Template) (templates.Template, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return templates.Template{}, fmt.Errorf("generate template ID: %w", err)
	}
	item.ID = customTemplatePrefix + hex.EncodeToString(random[:])
	raw, err := json.Marshal(item)
	if err != nil {
		return templates.Template{}, err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO global_templates (id, data) VALUES ($1, $2)`, item.ID, string(raw)); err != nil {
		return templates.Template{}, err
	}
	return item, nil
}

func (s *Store) UpdateTemplate(ctx context.Context, item templates.Template) error {
	if !strings.HasPrefix(item.ID, customTemplatePrefix) {
		return sql.ErrNoRows
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE global_templates SET data = $2 WHERE id = $1 AND deleted = false`, item.ID, string(raw))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteTemplate(ctx context.Context, id string) error {
	if !strings.HasPrefix(id, customTemplatePrefix) {
		return sql.ErrNoRows
	}
	result, err := s.DB.ExecContext(ctx, `DELETE FROM global_templates WHERE id = $1`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
