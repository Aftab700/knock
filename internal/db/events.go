package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

type StoredEvent struct {
	ID           int64           `json:"id"`
	Starred      bool            `json:"starred"`
	CreatedAt    time.Time       `json:"created_at"`
	TimeZoneAbbr string          `json:"time_zone_abbr,omitempty"`
	Protocol     string          `json:"protocol"`
	Kind         string          `json:"kind"`
	Host         string          `json:"host"`
	Zone         string          `json:"zone"`
	Port         int             `json:"port"`
	Remote       string          `json:"remote_addr"`
	Data         json.RawMessage `json:"data,omitempty"`
	ResponseRaw  string          `json:"response_raw,omitempty"`
	MatchedRules []string        `json:"matched_rules"`
}

type EventFilter struct {
	Zone        string
	Protocol    string
	Kind        string
	Search      string
	Regex       string
	Field       string
	Value       string
	Before      int64
	After       int64
	UpTo        int64
	Limit       int
	MatchedOnly bool
	StarredOnly bool
}

func (s *Store) ListEvents(ctx context.Context, filter EventFilter) ([]StoredEvent, error) {
	clauses := []string{"zone = $1"}
	args := []any{filter.Zone}
	const searchable = `(host || ' ' || remote_addr || ' ' || data::text || ' ' || encode(decode(coalesce(data->>'body', ''), 'base64'), 'escape') || ' ' || encode(decode(coalesce(data->>'raw', ''), 'base64'), 'escape'))`
	add := func(fragment string, value any) {
		args = append(args, value)
		clauses = append(clauses, fmt.Sprintf(fragment, len(args)))
	}
	if filter.Protocol != "" {
		add("protocol = $%d", filter.Protocol)
	}
	if filter.Kind != "" {
		add("kind = $%d", filter.Kind)
	}
	if filter.Search != "" {
		add("strpos(lower("+searchable+"), lower($%d)) > 0", filter.Search)
	}
	if filter.Regex != "" {
		add(searchable+" ~* $%d", filter.Regex)
	}
	if filter.Field != "" && filter.Value != "" {
		var column string
		switch filter.Field {
		case "method":
			column = "data->>'method'"
		case "dns_type":
			column = "data->>'type'"
		case "smtp_from":
			column = "data->>'from'"
		case "remote_addr":
			column = "remote_addr"
		default:
			return nil, fmt.Errorf("unsupported event field %q", filter.Field)
		}
		add(column+" = $%d", filter.Value)
	}
	if filter.StarredOnly {
		clauses = append(clauses, "starred")
	}
	if filter.MatchedOnly {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM rule_matches m WHERE m.event_id = events.id)")
	}
	if filter.Before > 0 {
		add("id < $%d", filter.Before)
	}
	if filter.After > 0 {
		add("id > $%d", filter.After)
	}
	if filter.UpTo > 0 {
		add("id <= $%d", filter.UpTo)
	}
	if filter.Limit < 1 || filter.Limit > 101 {
		filter.Limit = 50
	}
	args = append(args, filter.Limit)
	query := `SELECT id, created_at, protocol, kind, host, zone, port, remote_addr, starred,
		ARRAY(SELECT r.name FROM rule_matches m JOIN rules r ON r.id = m.rule_id WHERE m.event_id = events.id ORDER BY m.id)
		FROM events WHERE ` + strings.Join(clauses, " AND ") + ` ORDER BY id DESC LIMIT $` + strconv.Itoa(len(args))
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]StoredEvent, 0)
	for rows.Next() {
		var event StoredEvent
		if err := rows.Scan(&event.ID, &event.CreatedAt, &event.Protocol, &event.Kind, &event.Host, &event.Zone, &event.Port, &event.Remote, &event.Starred, pq.Array(&event.MatchedRules)); err != nil {
			return nil, err
		}
		event.CreatedAt = event.CreatedAt.UTC()
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Store) LatestEventID(ctx context.Context, zone string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM events WHERE zone = $1`, zone).Scan(&id)
	return id, err
}

func (s *Store) DeleteEvents(ctx context.Context, zoneID int64, ids []int64) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `DELETE FROM events
		WHERE zone = (SELECT name FROM zones WHERE id = $1 AND name <> apex) AND id = ANY($2)`, zoneID, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// SetEventStarred updates one interaction in the authorized zone.
func (s *Store) SetEventStarred(ctx context.Context, zoneID, eventID int64, starred bool) error {
	return s.DB.QueryRowContext(ctx, `UPDATE events SET starred = $3
		WHERE id = $2 AND zone = (SELECT name FROM zones WHERE id = $1 AND name <> apex)
		RETURNING id`, zoneID, eventID, starred).Scan(&eventID)
}

func (s *Store) GetEvent(ctx context.Context, id int64, zone string) (StoredEvent, error) {
	var event StoredEvent
	err := s.DB.QueryRowContext(ctx, `SELECT id, created_at, protocol, kind, host, zone, port, remote_addr, starred, data, COALESCE(response_raw, ''),
		ARRAY(SELECT r.name FROM rule_matches m JOIN rules r ON r.id = m.rule_id WHERE m.event_id = events.id ORDER BY m.id)
		FROM events WHERE id = $1 AND zone = $2`, id, zone).
		Scan(&event.ID, &event.CreatedAt, &event.Protocol, &event.Kind, &event.Host, &event.Zone, &event.Port, &event.Remote, &event.Starred, &event.Data, &event.ResponseRaw, pq.Array(&event.MatchedRules))
	if err == nil {
		event.CreatedAt = event.CreatedAt.UTC()
	}
	return event, err
}
