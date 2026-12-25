package httpserver

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/zones"
)

func (a *API) domains(w http.ResponseWriter, _ *http.Request, user auth.User) {
	if !user.IsAdministrator && !user.CanCreateZones {
		a.fail(w, http.StatusForbidden, "Administrator role or Create zones permission required")
		return
	}
	a.write(w, http.StatusOK, a.Zones.Apexes())
}

func (a *API) createDomain(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(input.Name)), ".")
	if err := zones.ValidateApex(name, a.DevHTTP); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	a.zoneMu.Lock()
	defer a.zoneMu.Unlock()
	if a.Zones.IsApex(name) {
		a.fail(w, http.StatusConflict, "domain already exists")
		return
	}
	if err := a.Store.CreateDomain(r.Context(), name); err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "domain already exists")
		} else {
			a.internal(w, "create domain", err)
		}
		return
	}
	a.Zones.AddApex(name)
	if a.OnDomainAdded != nil {
		a.OnDomainAdded(name)
	}
	a.write(w, http.StatusCreated, map[string]string{"name": name})
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	users, err := a.Auth.ListUsers(r.Context())
	if err != nil {
		a.internal(w, "list users", err)
		return
	}
	a.write(w, http.StatusOK, users)
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	var input struct {
		Username string `json:"username"`
		FullName string `json:"full_name"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := a.Auth.CreateUser(r.Context(), input.Username, input.FullName, input.Password)
	if err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "username already exists")
		} else if errors.Is(err, auth.ErrInvalidUsername) || errors.Is(err, auth.ErrInvalidFullName) || errors.Is(err, auth.ErrInvalidPassword) {
			a.fail(w, http.StatusBadRequest, err.Error())
		} else {
			a.internal(w, "create user", err)
		}
		return
	}
	a.write(w, http.StatusCreated, created)
}

func (a *API) updateUserProfile(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	userID, err := pathID(r, "userID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var input struct {
		FullName           *string `json:"full_name"`
		Username           *string `json:"username"`
		CanCreateZones     *bool   `json:"can_create_zones"`
		CanManageTemplates *bool   `json:"can_manage_templates"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.FullName == nil && input.Username == nil && input.CanCreateZones == nil && input.CanManageTemplates == nil {
		a.fail(w, http.StatusBadRequest, "full_name, username, can_create_zones, or can_manage_templates is required")
		return
	}
	if userID == user.ID && (input.CanCreateZones != nil || input.CanManageTemplates != nil) {
		a.fail(w, http.StatusForbidden, "you cannot change your own server permissions")
		return
	}
	updated, err := a.Auth.UpdateUser(r.Context(), userID, input.FullName, input.Username, input.CanCreateZones, input.CanManageTemplates)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "user not found")
	} else if isUniqueViolation(err) {
		a.fail(w, http.StatusConflict, "username already exists")
	} else if errors.Is(err, auth.ErrInvalidFullName) || errors.Is(err, auth.ErrInvalidUsername) {
		a.fail(w, http.StatusBadRequest, err.Error())
	} else if err != nil {
		a.internal(w, "update user profile", err)
	} else {
		a.write(w, http.StatusOK, updated)
	}
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	userID, err := pathID(r, "userID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.Auth.DeleteUser(r.Context(), userID); err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			a.fail(w, http.StatusNotFound, "user not found")
		case errors.Is(err, auth.ErrAdministratorProtected):
			a.fail(w, http.StatusForbidden, err.Error())
		default:
			a.internal(w, "delete user", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) listAllMemberships(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	memberships, err := a.Auth.ListZoneMemberships(r.Context())
	if err != nil {
		a.internal(w, "list zone memberships", err)
		return
	}
	a.write(w, http.StatusOK, memberships)
}
