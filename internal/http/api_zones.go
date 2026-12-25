package httpserver

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/roles"
	"github.com/lib/pq"
)

func (a *API) listZones(w http.ResponseWriter, r *http.Request, user auth.User) {
	zones, err := a.Store.ListZones(r.Context(), user.ID, user.IsAdministrator)
	if err != nil {
		a.internal(w, "list zones", err)
		return
	}
	a.write(w, http.StatusOK, zones)
}

func (a *API) updateZoneRetention(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var input struct {
		MaxAgeDays *int `json:"max_age_days"`
		MaxCount   *int `json:"max_count"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.MaxAgeDays == nil || *input.MaxAgeDays < 0 || *input.MaxAgeDays > db.MaxRetentionAgeDays {
		a.fail(w, http.StatusBadRequest, fmt.Sprintf("max_age_days must be an integer from 0 to %d", db.MaxRetentionAgeDays))
		return
	}
	if input.MaxCount == nil || *input.MaxCount < 0 || *input.MaxCount > db.MaxRetentionCount {
		a.fail(w, http.StatusBadRequest, fmt.Sprintf("max_count must be an integer from 0 to %d", db.MaxRetentionCount))
		return
	}
	policy := db.InteractionRetention{MaxAgeDays: *input.MaxAgeDays, MaxCount: *input.MaxCount}
	err = a.Store.SetInteractionRetention(r.Context(), zoneID, policy)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "zone not found")
		return
	}
	if err != nil {
		a.internal(w, "update interaction retention", err)
		return
	}
	a.write(w, http.StatusOK, policy)
}

func (a *API) createZone(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator && !user.CanCreateZones {
		a.fail(w, http.StatusForbidden, "Create zones permission required")
		return
	}
	var input struct {
		Name string `json:"name"`
		Apex string `json:"apex"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	a.zoneMu.Lock()
	defer a.zoneMu.Unlock()
	name, apex, err := a.zoneNameAndApex(input.Name, input.Apex)
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zone, err := a.Store.CreateZoneForUser(r.Context(), name, apex, user.ID)
	if user.IsAdministrator {
		zone.Role = roles.Administrator
	}
	if err != nil {
		if isUniqueViolation(err) {
			a.fail(w, http.StatusConflict, "zone already exists")
		} else {
			a.internal(w, "create zone", err)
		}
		return
	}
	a.Zones.Add(zone.Name)
	a.write(w, http.StatusCreated, zone)
}

func (a *API) deleteZone(w http.ResponseWriter, r *http.Request, user auth.User) {
	if !user.IsAdministrator {
		a.fail(w, http.StatusForbidden, "administrator role required")
		return
	}
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	a.zoneMu.Lock()
	defer a.zoneMu.Unlock()
	zone, err := a.Store.DeleteZone(r.Context(), zoneID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "zone not found")
		return
	}
	if err != nil {
		a.internal(w, "delete zone", err)
		return
	}
	a.Zones.Remove(zone.Name)
	a.Rules.RemoveZone(zone.Name)
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) zoneNameAndApex(rawName, rawApex string) (string, string, error) {
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawName)), ".")
	apex := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawApex)), ".")
	if !a.Zones.IsApex(apex) {
		return "", "", errors.New("domain is not configured")
	}
	if name == "" || strings.Contains(name, ".") {
		return "", "", errors.New("zone name must be one subdomain label, without the domain")
	}
	name += "." + apex
	if name == a.DashboardDomain {
		return "", "", errors.New("zone name is reserved for the dashboard")
	}
	if _, err := a.Zones.ApexFor(name); err != nil {
		return "", "", err
	}
	return name, apex, nil
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	members, err := a.Auth.ListMembers(r.Context(), zoneID)
	if err != nil {
		a.internal(w, "list members", err)
		return
	}
	a.write(w, http.StatusOK, members)
}

func (a *API) setMember(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, err := pathID(r, "userID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if userID == user.ID {
		a.fail(w, http.StatusForbidden, "you cannot change your own zone access")
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	var input struct {
		Role string `json:"role"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !roles.ValidZoneRole(input.Role) {
		a.fail(w, http.StatusBadRequest, "zone role must be reader, rule_manager, or zone_manager")
		return
	}
	if err := a.Auth.SetMember(r.Context(), zoneID, userID, input.Role); err != nil {
		if isForeignKeyViolation(err) {
			a.fail(w, http.StatusNotFound, "user not found")
		} else {
			a.internal(w, "set zone member", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) addMemberByUsername(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	var input struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := readJSON(w, r, &input); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !roles.ValidZoneRole(input.Role) {
		a.fail(w, http.StatusBadRequest, "zone role must be reader, rule_manager, or zone_manager")
		return
	}
	member, err := a.Auth.FindUserByUsername(r.Context(), input.Username)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		if errors.Is(err, auth.ErrInvalidUsername) {
			a.fail(w, http.StatusBadRequest, err.Error())
		} else {
			a.internal(w, "find zone member", err)
		}
		return
	}
	if member.ID == user.ID {
		a.fail(w, http.StatusForbidden, "you cannot change your own zone access")
		return
	}
	if err := a.Auth.SetMember(r.Context(), zoneID, member.ID, input.Role); err != nil {
		if isForeignKeyViolation(err) {
			a.fail(w, http.StatusNotFound, "user not found")
		} else {
			a.internal(w, "add zone member", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}

func isForeignKeyViolation(err error) bool {
	var pqError *pq.Error
	return errors.As(err, &pqError) && pqError.Code == "23503"
}

func (a *API) deleteMember(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := pathID(r, "zoneID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	userID, err := pathID(r, "userID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if userID == user.ID {
		a.fail(w, http.StatusForbidden, "you cannot change your own zone access")
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	if err := a.Auth.DeleteMember(r.Context(), zoneID, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.fail(w, http.StatusNotFound, "zone member not found")
		} else {
			a.internal(w, "delete zone member", err)
		}
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"ok": true})
}
