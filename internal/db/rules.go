package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/responses"
	"github.com/lib/pq"
)

type Rule struct {
	ID         int64            `json:"id"`
	ZoneID     int64            `json:"zone_id"`
	Protocol   string           `json:"protocol"`
	Name       string           `json:"name"`
	Expression string           `json:"expression"`
	Enabled    bool             `json:"enabled"`
	Response   responses.Config `json:"response"`
	CreatedAt  time.Time        `json:"created_at"`
	UpdatedAt  time.Time        `json:"updated_at"`
}

type RuleSpec struct {
	Protocol   string
	Name       string
	Expression string
	Response   responses.Config
}

func scanRule(scanner interface{ Scan(...any) error }) (Rule, error) {
	var rule Rule
	var raw []byte
	if err := scanner.Scan(&rule.ID, &rule.ZoneID, &rule.Protocol, &rule.Name, &rule.Expression, &rule.Enabled, &raw, &rule.CreatedAt, &rule.UpdatedAt); err != nil {
		return rule, err
	}
	if err := json.Unmarshal(raw, &rule.Response); err != nil {
		return rule, fmt.Errorf("decode rule response: %w", err)
	}
	return rule, nil
}

const ruleColumns = `id, zone_id, protocol, name, expression, enabled, response, created_at, updated_at`

func (s *Store) ListRules(ctx context.Context, zoneID int64) ([]Rule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ruleColumns+` FROM rules WHERE zone_id = $1 ORDER BY id DESC`, zoneID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := make([]Rule, 0)
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *Store) ActiveRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+ruleColumns+` FROM rules WHERE enabled = true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := make([]Rule, 0)
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *Store) CreateRule(ctx context.Context, zoneID int64, protocol, name, expression string, enabled bool, response responses.Config) (Rule, error) {
	raw, err := json.Marshal(response)
	if err != nil {
		return Rule{}, err
	}
	return scanRule(s.DB.QueryRowContext(ctx, `INSERT INTO rules (zone_id, protocol, name, expression, enabled, response) VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+ruleColumns, zoneID, protocol, name, expression, enabled, string(raw)))
}

// CreateRules imports a bundle atomically. Names receive numeric suffixes when
// an existing rule in the zone already uses the same name.
func (s *Store) CreateRules(ctx context.Context, zoneID int64, specs []RuleSpec) (created []Rule, err error) {
	if len(specs) == 0 {
		return nil, fmt.Errorf("rule bundle is empty")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin rule import: %w", err)
	}
	finished := false
	defer func() {
		if !finished {
			if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, fmt.Errorf("roll back rule import: %w", rollbackErr))
			}
		}
	}()
	var lockedID int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM zones WHERE id = $1 FOR UPDATE`, zoneID).Scan(&lockedID); err != nil {
		return nil, fmt.Errorf("lock import zone: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT lower(btrim(name)) FROM rules WHERE zone_id = $1`, zoneID)
	if err != nil {
		return nil, fmt.Errorf("list existing rule names: %w", err)
	}
	used := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		used[name] = struct{}{}
	}
	if err == nil {
		err = rows.Err()
	}
	if closeErr := rows.Close(); closeErr != nil {
		err = errors.Join(err, closeErr)
	}
	if err != nil {
		return nil, fmt.Errorf("read existing rule names: %w", err)
	}
	created = make([]Rule, 0, len(specs))
	for _, spec := range specs {
		name := spec.Name
		for number := 2; ; number++ {
			if _, exists := used[strings.ToLower(strings.TrimSpace(name))]; !exists {
				break
			}
			suffix := " (" + strconv.Itoa(number) + ")"
			base := spec.Name
			if len(base)+len(suffix) > 120 {
				base = base[:120-len(suffix)]
			}
			name = base + suffix
		}
		used[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
		raw, marshalErr := json.Marshal(spec.Response)
		if marshalErr != nil {
			return nil, fmt.Errorf("encode imported rule response: %w", marshalErr)
		}
		rule, insertErr := scanRule(tx.QueryRowContext(ctx, `INSERT INTO rules (zone_id, protocol, name, expression, enabled, response) VALUES ($1, $2, $3, $4, true, $5) RETURNING `+ruleColumns, zoneID, spec.Protocol, name, spec.Expression, string(raw)))
		if insertErr != nil {
			return nil, fmt.Errorf("create imported rule %q: %w", name, insertErr)
		}
		created = append(created, rule)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rule import: %w", err)
	}
	finished = true
	return created, nil
}

func (s *Store) UpdateRule(ctx context.Context, id, zoneID int64, protocol, name, expression string, enabled bool, response responses.Config) (Rule, error) {
	raw, err := json.Marshal(response)
	if err != nil {
		return Rule{}, err
	}
	return scanRule(s.DB.QueryRowContext(ctx, `UPDATE rules SET protocol = $3, name = $4, expression = $5, enabled = $6, dns_response_position = CASE WHEN response IS DISTINCT FROM $7::jsonb THEN 0 ELSE dns_response_position END, response = $7, updated_at = now() WHERE id = $1 AND zone_id = $2 RETURNING `+ruleColumns, id, zoneID, protocol, name, expression, enabled, string(raw)))
}

// AdvanceDNSResponse atomically assigns a position only while the stored rule
// still has the response that was evaluated by the caller.
func (s *Store) AdvanceDNSResponse(ctx context.Context, id int64, response responses.Config) (int, error) {
	raw, err := json.Marshal(response)
	if err != nil {
		return 0, err
	}
	sequence := response.DNS.Sequence
	total := sequence.FirstCount + sequence.SecondCount
	var next int
	err = s.DB.QueryRowContext(ctx, `UPDATE rules SET dns_response_position = (dns_response_position + 1) % $3 WHERE id = $1 AND enabled AND response = $2::jsonb RETURNING dns_response_position`, id, string(raw), total).Scan(&next)
	if err != nil {
		return 0, err
	}
	return (next + total - 1) % total, nil
}

func (s *Store) DeleteRule(ctx context.Context, id, zoneID int64) error {
	result, err := s.DB.ExecContext(ctx, `DELETE FROM rules WHERE id = $1 AND zone_id = $2`, id, zoneID)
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

func (s *Store) SaveRuleMatch(ctx context.Context, zoneID, ruleID, eventID int64) (bool, error) {
	result, err := s.DB.ExecContext(ctx, `INSERT INTO rule_matches (zone_id, rule_id, event_id) VALUES ($1, $2, $3) ON CONFLICT (rule_id, event_id) DO NOTHING`, zoneID, ruleID, eventID)
	if err != nil {
		var constraint *pq.Error
		if eventID > 0 && errors.As(err, &constraint) && constraint.Code == "23503" && constraint.Constraint == "rule_matches_event_id_fkey" {
			// A concurrent interaction deletion can race with evaluation.
			// Let evaluation continue so later rules can still supply a reply.
			return false, nil
		}
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

type RuleMatch struct {
	ID        int64     `json:"id"`
	RuleID    int64     `json:"rule_id"`
	RuleName  string    `json:"rule_name"`
	EventID   int64     `json:"event_id"`
	Protocol  string    `json:"protocol"`
	Host      string    `json:"host"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) ListRuleMatches(ctx context.Context, zoneID int64, limit int) ([]RuleMatch, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, m.rule_id, r.name, m.event_id, e.protocol, e.host, m.created_at FROM rule_matches m JOIN rules r ON r.id = m.rule_id JOIN events e ON e.id = m.event_id WHERE m.zone_id = $1 ORDER BY m.id DESC LIMIT $2`, zoneID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := make([]RuleMatch, 0)
	for rows.Next() {
		var match RuleMatch
		if err := rows.Scan(&match.ID, &match.RuleID, &match.RuleName, &match.EventID, &match.Protocol, &match.Host, &match.CreatedAt); err != nil {
			return nil, err
		}
		matches = append(matches, match)
	}
	return matches, rows.Err()
}
