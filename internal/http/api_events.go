package httpserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Aftab700/knock/internal/auth"
	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/roles"
	"github.com/lib/pq"
)

type eventListResponse struct {
	Events       []db.StoredEvent `json:"events"`
	Cursor       int64            `json:"cursor"`
	TimeZoneAbbr string           `json:"time_zone_abbr,omitempty"`
}

func requestedTimeZone(r *http.Request, profileTimeZone string) (*time.Location, error) {
	name := r.URL.Query().Get("timezone")
	if name == "" {
		name = profileTimeZone
	}
	if name == "" {
		name = "UTC"
	}
	if name == "Local" || len(name) > 128 {
		return nil, errors.New("invalid time zone")
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, errors.New("invalid time zone")
	}
	return location, nil
}

func (a *API) listEvents(w http.ResponseWriter, r *http.Request, user auth.User) {
	location, err := requestedTimeZone(r, user.TimeZone)
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var currentAbbr string
	if location != nil {
		currentAbbr, _ = time.Now().In(location).Zone()
	}
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zone, ok := a.allowedZone(w, r, user, zoneID, roles.Reader)
	if !ok {
		return
	}
	values := r.URL.Query()
	filter := db.EventFilter{Zone: zone.Name, Protocol: values.Get("protocol"), Kind: values.Get("kind"), Search: strings.TrimSpace(values.Get("search")), Regex: strings.TrimSpace(values.Get("regex")), Field: values.Get("field"), Value: values.Get("value"), Limit: 50}
	if raw := values.Get("matched"); raw != "" {
		filter.MatchedOnly, err = strconv.ParseBool(raw)
		if err != nil {
			a.fail(w, http.StatusBadRequest, "invalid matched filter")
			return
		}
	}
	if raw := values.Get("starred"); raw != "" {
		filter.StarredOnly, err = strconv.ParseBool(raw)
		if err != nil {
			a.fail(w, http.StatusBadRequest, "invalid starred filter")
			return
		}
	}
	switch filter.Field {
	case "", "method", "dns_type", "smtp_from", "remote_addr":
	default:
		a.fail(w, http.StatusBadRequest, "invalid event field")
		return
	}
	if len(filter.Search) > 256 || len(filter.Regex) > 256 || len(filter.Value) > 256 {
		a.fail(w, http.StatusBadRequest, "filter is too long")
		return
	}
	if filter.Protocol != "" && filter.Protocol != "http" && filter.Protocol != "dns" && filter.Protocol != "smtp" {
		a.fail(w, http.StatusBadRequest, "invalid protocol")
		return
	}
	if filter.Regex != "" {
		if _, err := regexp.Compile(filter.Regex); err != nil {
			a.fail(w, http.StatusBadRequest, "invalid regular expression")
			return
		}
	}
	if raw := values.Get("before"); raw != "" {
		filter.Before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || filter.Before < 1 {
			a.fail(w, http.StatusBadRequest, "invalid before cursor")
			return
		}
	}
	if raw := values.Get("after"); raw != "" {
		filter.After, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || filter.After < 0 {
			a.fail(w, http.StatusBadRequest, "invalid after cursor")
			return
		}
	}
	if filter.Before > 0 && values.Has("after") {
		a.fail(w, http.StatusBadRequest, "before and after cursors cannot be combined")
		return
	}
	if raw := values.Get("limit"); raw != "" {
		filter.Limit, err = strconv.Atoi(raw)
		if err != nil || filter.Limit < 1 || filter.Limit > 101 {
			a.fail(w, http.StatusBadRequest, "limit must be 1–101")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	cursor, err := a.Store.LatestEventID(ctx, zone.Name)
	if err != nil {
		a.internal(w, "find latest event", err)
		return
	}
	filter.UpTo = cursor
	if filter.After >= cursor && values.Has("after") {
		a.write(w, http.StatusOK, eventListResponse{Events: []db.StoredEvent{}, Cursor: cursor, TimeZoneAbbr: currentAbbr})
		return
	}
	events, err := a.Store.ListEvents(ctx, filter)
	if err != nil {
		var pqError *pq.Error
		if errors.As(err, &pqError) && pqError.Code == "2201B" {
			a.fail(w, http.StatusBadRequest, "invalid regular expression")
		} else {
			a.internal(w, "list events", err)
		}
		return
	}
	if location != nil {
		for i := range events {
			events[i].TimeZoneAbbr, _ = events[i].CreatedAt.In(location).Zone()
		}
	}
	a.write(w, http.StatusOK, eventListResponse{Events: events, Cursor: cursor, TimeZoneAbbr: currentAbbr})
}

func (a *API) getEvent(w http.ResponseWriter, r *http.Request, user auth.User) {
	location, err := requestedTimeZone(r, user.TimeZone)
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zone, ok := a.allowedZone(w, r, user, zoneID, roles.Reader)
	if !ok {
		return
	}
	eventID, err := pathID(r, "eventID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	event, err := a.Store.GetEvent(r.Context(), eventID, zone.Name)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		a.internal(w, "get event", err)
		return
	}
	if location != nil {
		event.TimeZoneAbbr, _ = event.CreatedAt.In(location).Zone()
	}
	a.write(w, http.StatusOK, event)
}

func (a *API) deleteEvents(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	var input struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSONLimit(w, r, &input, 4*1024); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(input.IDs) < 1 || len(input.IDs) > 100 {
		a.fail(w, http.StatusBadRequest, "select 1–100 interactions")
		return
	}
	for _, id := range input.IDs {
		if id < 1 {
			a.fail(w, http.StatusBadRequest, "invalid interaction ID")
			return
		}
	}
	deleted, err := a.Store.DeleteEvents(r.Context(), zoneID, input.IDs)
	if err != nil {
		a.internal(w, "delete interactions", err)
		return
	}
	a.write(w, http.StatusOK, map[string]int64{"deleted": deleted})
}

func (a *API) starEvent(w http.ResponseWriter, r *http.Request, user auth.User) {
	zoneID, err := queryID(r, "zone_id")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := a.allowedZone(w, r, user, zoneID, roles.ZoneManager); !ok {
		return
	}
	eventID, err := pathID(r, "eventID")
	if err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var input struct {
		Starred *bool `json:"starred"`
	}
	if err := readJSONLimit(w, r, &input, 1024); err != nil {
		a.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.Starred == nil {
		a.fail(w, http.StatusBadRequest, "starred must be a boolean")
		return
	}
	err = a.Store.SetEventStarred(r.Context(), zoneID, eventID, *input.Starred)
	if errors.Is(err, sql.ErrNoRows) {
		a.fail(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		a.internal(w, "update interaction star", err)
		return
	}
	a.write(w, http.StatusOK, map[string]bool{"starred": *input.Starred})
}
