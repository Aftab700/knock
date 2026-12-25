package httpserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/responses"
	"github.com/Aftab700/knock/internal/roles"
	"github.com/Aftab700/knock/internal/rules"
)

func (a *API) listRules(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.RuleManager); !ok {
		return
	}
	items, err := a.Store.ListRules(r.Context(), zoneID)
	if err != nil {
		a.internal(w, "list rules", err)
		return
	}
	a.write(w, http.StatusOK, items)
}

type ruleInput struct {
	ZoneID     int64            `json:"zone_id"`
	Protocol   string           `json:"protocol"`
	Name       string           `json:"name"`
	Expression string           `json:"expression"`
	Enabled    bool             `json:"enabled"`
	Response   responses.Config `json:"response"`
}

func (a *API) parseRuleInput(w http.ResponseWriter, r *http.Request) (ruleInput, bool) {
	var input ruleInput
	if err := readJSONLimit(w, r, &input, 0); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return input, false
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Expression = strings.TrimSpace(input.Expression)
	if input.Protocol != "http" && input.Protocol != "dns" && input.Protocol != "smtp" {
		a.fail(w, http.StatusBadRequest, "rule protocol must be http, dns, or smtp")
		return input, false
	}
	if input.ZoneID < 1 || len(input.Name) < 1 || len(input.Name) > 120 || len(input.Expression) < 1 {
		a.fail(w, http.StatusBadRequest, "rule requires a zone, a name up to 120 characters, and an expression")
		return input, false
	}
	if _, err := rules.CompileFor(input.Protocol, input.Expression); err != nil {
		a.fail(w, http.StatusBadRequest, "invalid expression: "+err.Error())
		return input, false
	}
	if input.Response.Protocol != "" && input.Response.Protocol != input.Protocol {
		a.fail(w, http.StatusBadRequest, "response protocol must match rule protocol")
		return input, false
	}
	if err := input.Response.Validate(); err != nil {
		a.fail(w, http.StatusBadRequest, "invalid response: "+err.Error())
		return input, false
	}
	return input, true
}

func (a *API) reloadRules() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.Rules.Reload(ctx)
}

func (a *API) createRule(w http.ResponseWriter, r *http.Request, user auth.User) {
	input, ok := a.parseRuleInput(w, r)
	if !ok {
		return
	}
	if _, ok := a.allowedZone(w, r, user, input.ZoneID, roles.RuleManager); !ok {
		return
	}
	rule, err := a.Store.CreateRule(r.Context(), input.ZoneID, input.Protocol, input.Name, input.Expression, input.Enabled, input.Response)
	if err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "a rule with this name already exists in this zone")
		} else {
			a.internal(w, "create rule", err)
		}
		return
	}
	if err := a.reloadRules(); err != nil {
		a.internal(w, "reload rules", err)
		return
	}
	a.write(w, http.StatusCreated, rule)
}

func (a *API) updateRule(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, err := pathID(r, "ruleID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	input, ok := a.parseRuleInput(w, r)
	if !ok {
		return
	}
	if _, ok := a.allowedZone(w, r, user, input.ZoneID, roles.RuleManager); !ok {
		return
	}
	rule, err := a.Store.UpdateRule(r.Context(), id, input.ZoneID, input.Protocol, input.Name, input.Expression, input.Enabled, input.Response)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "rule not found")
		return
	}
	if err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "a rule with this name already exists in this zone")
		} else {
			a.internal(w, "update rule", err)
		}
		return
	}
	if err := a.reloadRules(); err != nil {
		a.internal(w, "reload rules", err)
		return
	}
	a.write(w, http.StatusOK, rule)
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request, user auth.User) {
	id, err := pathID(r, "ruleID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.RuleManager); !ok {
		return
	}
	if err := a.Store.DeleteRule(r.Context(), id, zoneID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.fail(w, http.StatusNotFound, "rule not found")
		} else {
			a.internal(w, "delete rule", err)
		}
		return
	}
	if err := a.reloadRules(); err != nil {
		a.internal(w, "reload rules", err)
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) validateRule(w http.ResponseWriter, r *http.Request, user auth.User) {
	var input struct {
		ZoneID     int64            `json:"zone_id"`
		Protocol   string           `json:"protocol"`
		Expression string           `json:"expression"`
		Response   responses.Config `json:"response"`
	}
	if err := readJSONLimit(w, r, &input, 0); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.ZoneID < 1 {
		a.fail(w, http.StatusBadRequest, "invalid zone_id")
		return
	}
	if _, ok := a.allowedZone(w, r, user, input.ZoneID, roles.RuleManager); !ok {
		return
	}
	if _, err := rules.CompileFor(input.Protocol, input.Expression); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.Response.Protocol != "" && input.Response.Protocol != input.Protocol {
		a.fail(w, http.StatusBadRequest, "response protocol must match rule protocol")
		return
	}
	if err := input.Response.Validate(); err != nil {
		a.fail(w, http.StatusBadRequest, "invalid response: "+err.Error())
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"valid": true})
}

func (a *API) listRuleMatches(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.Reader); !ok {
		return
	}
	matches, err := a.Store.ListRuleMatches(r.Context(), zoneID, 50)
	if err != nil {
		a.internal(w, "list rule matches", err)
		return
	}
	a.write(w, http.StatusOK, matches)
}
