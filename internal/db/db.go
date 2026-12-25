package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Aftab700/knock/internal/responses"
	"github.com/lib/pq"
)

type Store struct{ DB *sql.DB }

type EventWriter interface {
	Save(context.Context, Event) error
}

type EventRecorder interface {
	EventWriter
	Record(context.Context, Event) (RecordResult, error)
	SaveResponse(context.Context, int64, string) error
}

type RecordResult struct {
	ID       int64
	Response *responses.Config
}

type Event struct {
	SkipResponse bool
	Protocol     string
	Kind         string
	Host         string
	Zone         string
	Port         int
	Remote       string
	Data         any
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	return OpenWithPool(ctx, dsn, 16, 4)
}

func OpenWithPool(ctx context.Context, dsn string, maxOpen, maxIdle int) (*Store, error) {
	cfg, err := databaseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("configure PostgreSQL: %w", err)
	}
	connector, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL: %w", err)
	}
	database := sql.OpenDB(connector)
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(maxIdle)
	database.SetConnMaxIdleTime(5 * time.Minute)
	database.SetConnMaxLifetime(time.Hour)
	if err := database.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("ping PostgreSQL: %w", err), database.Close())
	}
	if err := applyMigrations(ctx, database); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate PostgreSQL schema: %w", err), database.Close())
	}
	return &Store{DB: database}, nil
}

func databaseConfig(dsn string) (pq.Config, error) {
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return cfg, err
	}
	if cfg.ConnectTimeout <= 0 || cfg.ConnectTimeout > 5*time.Second {
		cfg.ConnectTimeout = 5 * time.Second
	}
	if cfg.Runtime == nil {
		cfg.Runtime = make(map[string]string)
	}
	// Server-side limits also cover delayed cancellation packets, costly
	// event searches, and abandoned transactions.
	cfg.Runtime["statement_timeout"] = "5000"
	cfg.Runtime["lock_timeout"] = "2000"
	cfg.Runtime["idle_in_transaction_session_timeout"] = "10000"
	return cfg, nil
}

func (s *Store) Save(ctx context.Context, event Event) error {
	_, err := s.SaveWithID(ctx, event)
	return err
}

func (s *Store) SaveWithID(ctx context.Context, event Event) (int64, error) {
	data, err := json.Marshal(event.Data)
	if err != nil {
		return 0, fmt.Errorf("encode event: %w", err)
	}
	data, err = escapeJSONNUL(data)
	if err != nil {
		return 0, fmt.Errorf("encode event with escaped NUL: %w", err)
	}
	event.Host = postgresText(event.Host)
	event.Zone = postgresText(event.Zone)
	event.Remote = postgresText(event.Remote)
	event.Protocol = postgresText(event.Protocol)
	event.Kind = postgresText(event.Kind)
	var id int64
	err = s.DB.QueryRowContext(ctx, `INSERT INTO events
		(protocol, kind, host, zone, port, remote_addr, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		event.Protocol, event.Kind, event.Host, event.Zone, event.Port, event.Remote, data).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("save %s event: %w", event.Protocol, err)
	}
	return id, nil
}

func (s *Store) SaveResponse(ctx context.Context, id int64, raw string) error {
	raw = postgresText(raw)
	const maxResponseBytes = 128 * 1024
	const marker = "\n[response truncated at 128 KiB]"
	if len(raw) > maxResponseBytes {
		end := maxResponseBytes - len(marker)
		for end > 0 && !utf8.RuneStart(raw[end]) {
			end--
		}
		raw = raw[:end] + marker
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE events SET response_raw = $2 WHERE id = $1`, id, raw)
	if err != nil {
		return fmt.Errorf("save event response: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated event responses: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("event %d does not exist", id)
	}
	return nil
}

func postgresText(value string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", `\x00`), "�")
}

// PostgreSQL JSONB cannot represent U+0000. Escape it only for events that
// actually contain one; raw byte payloads remain available as base64 fields.
func escapeJSONNUL(data []byte) ([]byte, error) {
	if !bytes.Contains(data, []byte(`\u0000`)) {
		return data, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(escapeNULValues(value))
}

func escapeNULValues(value any) any {
	switch current := value.(type) {
	case string:
		return strings.ReplaceAll(current, "\x00", `\x00`)
	case []any:
		for index := range current {
			current[index] = escapeNULValues(current[index])
		}
	case map[string]any:
		sanitized := make(map[string]any, len(current))
		for key, item := range current {
			sanitized[strings.ReplaceAll(key, "\x00", `\x00`)] = escapeNULValues(item)
		}
		return sanitized
	}
	return value
}

func (s *Store) Close() error { return s.DB.Close() }
