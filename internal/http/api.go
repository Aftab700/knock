package httpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/netlimit"
	"github.com/Aftab700/knock/internal/roles"
	"github.com/Aftab700/knock/internal/rules"
	"github.com/Aftab700/knock/internal/zones"
	"github.com/lib/pq"
)

const sessionCookie = "__Host-knock_session"

func sessionCookieName(r *http.Request) string {
	if r.TLS == nil {
		return "knock_session"
	}
	return sessionCookie
}

type loginWindow struct {
	count int
	until time.Time
}

type API struct {
	Store           *db.Store
	Auth            *auth.Service
	Zones           *zones.Registry
	Rules           *rules.Engine
	DevHTTP         bool
	DashboardDomain string
	OnDomainAdded   func(string)
	Logger          *slog.Logger
	RequestLimit    *netlimit.Limit
	zoneMu          sync.Mutex
	loginMu         sync.Mutex
	logins          map[string]loginWindow
}

func (a *API) Handler() http.Handler {
	a.loginMu.Lock()
	if a.logins == nil {
		a.logins = make(map[string]loginWindow)
	}
	a.loginMu.Unlock()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/logout", a.require(a.logout))
	mux.HandleFunc("GET /api/auth/me", a.require(a.me))
	mux.HandleFunc("PUT /api/auth/profile", a.require(a.updateOwnProfile))
	mux.HandleFunc("PUT /api/auth/password", a.require(a.changeOwnPassword))
	mux.HandleFunc("GET /api/auth/photo", a.require(a.getOwnPhoto))
	mux.HandleFunc("PUT /api/auth/photo", a.require(a.putOwnPhoto))
	mux.HandleFunc("DELETE /api/auth/photo", a.require(a.deleteOwnPhoto))
	mux.HandleFunc("GET /api/domains", a.require(a.domains))
	mux.HandleFunc("POST /api/domains", a.require(a.createDomain))
	mux.HandleFunc("GET /api/users", a.require(a.listUsers))
	mux.HandleFunc("POST /api/users", a.require(a.createUser))
	mux.HandleFunc("PUT /api/users/{userID}", a.require(a.updateUserProfile))
	mux.HandleFunc("DELETE /api/users/{userID}", a.require(a.deleteUser))
	mux.HandleFunc("GET /api/memberships", a.require(a.listAllMemberships))
	mux.HandleFunc("GET /api/zones", a.require(a.listZones))
	mux.HandleFunc("POST /api/zones", a.require(a.createZone))
	mux.HandleFunc("DELETE /api/zones/{zoneID}", a.require(a.deleteZone))
	mux.HandleFunc("PUT /api/zones/{zoneID}/retention", a.require(a.updateZoneRetention))
	mux.HandleFunc("GET /api/zones/{zoneID}/members", a.require(a.listMembers))
	mux.HandleFunc("POST /api/zones/{zoneID}/members", a.require(a.addMemberByUsername))
	mux.HandleFunc("PUT /api/zones/{zoneID}/members/{userID}", a.require(a.setMember))
	mux.HandleFunc("DELETE /api/zones/{zoneID}/members/{userID}", a.require(a.deleteMember))
	mux.HandleFunc("GET /api/events", a.require(a.listEvents))
	mux.HandleFunc("GET /api/events/{eventID}", a.require(a.getEvent))
	mux.HandleFunc("PUT /api/events/{eventID}/star", a.require(a.starEvent))
	mux.HandleFunc("POST /api/events/delete", a.require(a.deleteEvents))
	mux.HandleFunc("GET /api/rules", a.require(a.listRules))
	mux.HandleFunc("GET /api/templates", a.require(a.listTemplates))
	mux.HandleFunc("POST /api/templates", a.require(a.createTemplate))
	mux.HandleFunc("PUT /api/templates/{templateID}", a.require(a.updateTemplate))
	mux.HandleFunc("DELETE /api/templates/{templateID}", a.require(a.deleteTemplate))
	mux.HandleFunc("POST /api/templates/{templateID}/import", a.require(a.importTemplate))
	mux.HandleFunc("POST /api/rules", a.require(a.createRule))
	mux.HandleFunc("PUT /api/rules/{ruleID}", a.require(a.updateRule))
	mux.HandleFunc("DELETE /api/rules/{ruleID}", a.require(a.deleteRule))
	mux.HandleFunc("POST /api/rules/validate", a.require(a.validateRule))
	mux.HandleFunc("GET /api/rule-matches", a.require(a.listRuleMatches))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { a.fail(w, http.StatusNotFound, "API endpoint not found") })
	slots := a.RequestLimit
	if slots == nil {
		slots = netlimit.New(8)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slots.Acquire() {
			a.fail(w, http.StatusServiceUnavailable, "dashboard is busy; retry shortly")
			return
		}
		defer slots.Release()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		a.Logger.Error("write API response", "error", err)
	}
}

func (a *API) fail(w http.ResponseWriter, status int, message string) {
	a.write(w, status, map[string]string{"error": message})
}

func (a *API) internal(w http.ResponseWriter, action string, err error) {
	a.Logger.Error(action, "error", err)
	a.fail(w, http.StatusInternalServerError, "internal server error")
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) error {
	return readJSONLimit(w, r, value, 64*1024)
}

// Rule and template payloads need room for response bodies, but every API
// request must be bounded before decoding attacker-controlled JSON.
func readJSONLimit(w http.ResponseWriter, r *http.Request, value any, limit int64) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errors.New("Content-Type must be application/json")
	}
	if limit <= 0 {
		limit = 2 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return err == nil && parsed.Scheme == scheme && parsed.Host == r.Host && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Path == ""
}

func (a *API) require(next func(http.ResponseWriter, *http.Request, auth.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !sameOrigin(r) {
			a.fail(w, http.StatusForbidden, "cross-origin request denied")
			return
		}
		cookie, err := r.Cookie(sessionCookieName(r))
		if err != nil {
			a.fail(w, http.StatusUnauthorized, "authentication required")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		user, err := a.Auth.Session(ctx, cookie.Value)
		if errors.Is(err, sql.ErrNoRows) {
			a.fail(w, http.StatusUnauthorized, "session expired")
			return
		}
		if err != nil {
			a.internal(w, "load session", err)
			return
		}
		next(w, r.WithContext(ctx), user)
	}
}

func (a *API) allowLogin(remote string) bool {
	ip, _, err := net.SplitHostPort(remote)
	if err != nil {
		ip = remote
	}
	now := time.Now()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if len(a.logins) >= 10000 {
		for key, window := range a.logins {
			if now.After(window.until) {
				delete(a.logins, key)
			}
		}
	}
	if _, exists := a.logins[ip]; !exists && len(a.logins) >= 10000 {
		return false
	}
	window := a.logins[ip]
	if now.After(window.until) {
		window = loginWindow{until: now.Add(time.Minute)}
	}
	window.count++
	a.logins[ip] = window
	return window.count <= 10
}

func isUniqueViolation(err error) bool {
	var pqError *pq.Error
	return errors.As(err, &pqError) && pqError.Code == "23505"
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return id, nil
}

func queryID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return id, nil
}

func (a *API) allowedZone(w http.ResponseWriter, r *http.Request, user auth.User, zoneID int64, minRole string) (db.Zone, bool) {
	var empty db.Zone
	zone, err := a.Store.GetZone(r.Context(), zoneID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "zone not found")
		return empty, false
	}
	if err != nil {
		a.internal(w, "load zone", err)
		return empty, false
	}
	if zone.Name == zone.Apex {
		a.fail(w, http.StatusNotFound, "zone not found")
		return empty, false
	}
	role, err := a.Auth.Role(r.Context(), user, zoneID)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusForbidden, "zone access denied")
		return empty, false
	}
	if err != nil {
		a.internal(w, "load zone role", err)
		return empty, false
	}
	allowed := roles.Allows(role, minRole)
	if !allowed {
		a.fail(w, http.StatusForbidden, "insufficient zone permission")
		return empty, false
	}
	return zone, true
}
