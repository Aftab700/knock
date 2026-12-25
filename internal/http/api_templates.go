package httpserver

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/roles"
	"github.com/Aftab700/knock/internal/rules"
	"github.com/Aftab700/knock/internal/templates"
)

func (a *API) listTemplates(w http.ResponseWriter, r *http.Request, _ auth.User) {
	items, err := a.Store.ListTemplates(r.Context())
	if err != nil {
		a.internal(w, "list templates", err)
		return
	}
	a.write(w, http.StatusOK, items)
}

type templateInput struct {
	Name        string         `json:"name"`
	Category    string         `json:"category"`
	Description string         `json:"description"`
	Usage       string         `json:"usage"`
	Rule        templates.Rule `json:"rule"`
}

func validateTemplateInput(input templateInput) (templates.Template, error) {
	item := templates.Template{
		Name: strings.TrimSpace(input.Name), Category: strings.TrimSpace(input.Category),
		Description: strings.TrimSpace(input.Description), Usage: strings.TrimSpace(input.Usage), Rule: input.Rule,
	}
	item.Rule.Expression = strings.TrimSpace(item.Rule.Expression)
	if len(item.Name) < 1 || len(item.Name) > 120 || len(item.Category) < 1 || len(item.Category) > 80 ||
		len(item.Description) > 500 || len(item.Usage) > 1000 {
		return item, errors.New("template requires a name up to 120 characters and category up to 80 characters; description and usage must be at most 500 and 1000 characters")
	}
	if item.Rule.Protocol != "http" && item.Rule.Protocol != "dns" && item.Rule.Protocol != "smtp" {
		return item, errors.New("template rule protocol must be http, dns, or smtp")
	}
	if len(item.Rule.Expression) < 1 {
		return item, errors.New("template rule expression is required")
	}
	if _, err := rules.CompileFor(item.Rule.Protocol, item.Rule.Expression); err != nil {
		return item, errors.New("invalid expression: " + err.Error())
	}
	if item.Rule.Response.Protocol != "" && item.Rule.Response.Protocol != item.Rule.Protocol {
		return item, errors.New("response protocol must match rule protocol")
	}
	if err := item.Rule.Response.Validate(); err != nil {
		return item, errors.New("invalid response: " + err.Error())
	}
	return item, nil
}

func (a *API) parseTemplateInput(w http.ResponseWriter, r *http.Request) (templates.Template, bool) {
	var input templateInput
	if err := readJSONLimit(w, r, &input, 0); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return templates.Template{}, false
	}
	item, err := validateTemplateInput(input)
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return templates.Template{}, false
	}
	return item, true
}

func (a *API) createTemplate(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator && !user.CanManageTemplates {
		a.fail(w, http.StatusForbidden, "Administrator role or Manage rule templates permission required")
		return
	}
	item, ok := a.parseTemplateInput(w, r)
	if !ok {
		return
	}
	created, err := a.Store.CreateTemplate(r.Context(), item)
	if err != nil {
		a.internal(w, "create template", err)
		return
	}
	a.write(w, http.StatusCreated, created)
}

func (a *API) updateTemplate(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator && !user.CanManageTemplates {
		a.fail(w, http.StatusForbidden, "Administrator role or Manage rule templates permission required")
		return
	}
	item, ok := a.parseTemplateInput(w, r)
	if !ok {
		return
	}
	item.ID = r.PathValue("templateID")
	if err := a.Store.UpdateTemplate(r.Context(), item); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.fail(w, http.StatusNotFound, "template not found")
		} else {
			a.internal(w, "update template", err)
		}
		return
	}
	a.write(w, http.StatusOK, item)
}

func (a *API) deleteTemplate(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator && !user.CanManageTemplates {
		a.fail(w, http.StatusForbidden, "Administrator role or Manage rule templates permission required")
		return
	}
	if err := a.Store.DeleteTemplate(r.Context(), r.PathValue("templateID")); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.fail(w, http.StatusNotFound, "template not found")
		} else {
			a.internal(w, "delete template", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) importTemplate(w http.ResponseWriter, r *http.Request, user auth.User) {
	template, err := a.Store.GetTemplate(r.Context(), r.PathValue("templateID"))
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "template not found")
		return
	}
	if err != nil {
		a.internal(w, "get template", err)
		return
	}
	var input struct {
		ZoneID int64 `json:"zone_id"`
	}
	if err := readJSON(w, r, &input); err != nil {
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
	item := template.Rule
	if _, err := rules.CompileFor(item.Protocol, item.Expression); err != nil {
		a.internal(w, "compile template rule", err)
		return
	}
	if err := item.Response.Validate(); err != nil {
		a.internal(w, "validate template response", err)
		return
	}
	created, err := a.Store.CreateRules(r.Context(), input.ZoneID, []db.RuleSpec{{
		Protocol: item.Protocol, Name: template.Name, Expression: item.Expression, Response: item.Response,
	}})
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "zone not found")
		return
	}
	if err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "a rule name was created concurrently; try importing again")
		} else {
			a.internal(w, "import template", err)
		}
		return
	}
	if len(created) != 1 {
		a.internal(w, "import template", errors.New("template import did not create exactly one rule"))
		return
	}
	if err := a.reloadRules(); err != nil {
		a.internal(w, "reload imported rules", err)
		return
	}
	a.write(w, http.StatusCreated, map[string]any{"template_id": template.ID, "rule": created[0]})
}
