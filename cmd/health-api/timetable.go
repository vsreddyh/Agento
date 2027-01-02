package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	syncpkg "sync"
	"time"

	"agento/internal/mongostore"
	"agento/internal/timetable"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Timetable CRUD routes (#709). Entries own the repeat rule; task writes never
// touch them, and creating/updating an entry never creates today's task
// immediately — matching entries materialize at IST midnight only.

var (
	timetableStoreMu syncpkg.Mutex
	timetableCache   *timetable.Store
)

func timetableStore(w http.ResponseWriter) (*timetable.Store, bool) {
	timetableStoreMu.Lock()
	defer timetableStoreMu.Unlock()
	if timetableCache != nil {
		return timetableCache, true
	}
	store, err := timetable.FromEnv()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "MONGODB_URI not set"})
		return nil, false
	}
	timetableCache = store
	return store, true
}

func writeTimetableErr(w http.ResponseWriter, err error) {
	var se *timetable.StoreError
	if errors.As(err, &se) {
		code := http.StatusUnprocessableEntity
		if se.NotFound {
			code = http.StatusNotFound
		}
		writeJSON(w, code, bson.M{"detail": se.Msg})
		return
	}
	log.Printf("timetable: internal error: %v", err)
	writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "internal error"})
}

// entryFromBody strictly reads one entry body, rejecting mistyped fields
// rather than silently ignoring them. Absent fields keep their zero values.
func entryFromBody(fields map[string]any) (timetable.Entry, error) {
	var e timetable.Entry
	// Unknown keys are refused, not ignored: a request carrying a valid
	// structured rule plus a custom `repeat_rule` (or a typo) must not
	// silently save a different schedule than the caller believes.
	allowed := map[string]bool{
		"name": true, "description": true, "speak_name": true, "due_time": true,
		"estimated_minutes": true, "parallelable": true,
		"repeat_every": true, "repeat_unit": true, "repeat_days": true,
		"start_date": true,
	}
	for k := range fields {
		if !allowed[k] {
			return e, &timetable.StoreError{Msg: "unknown field '" + k + "'"}
		}
	}
	str := func(key string) error {
		v, ok := fields[key]
		if !ok || v == nil {
			return nil
		}
		s, ok := v.(string)
		if !ok {
			return &timetable.StoreError{Msg: key + " must be a string"}
		}
		switch key {
		case "name":
			e.Name = s
		case "description":
			e.Description = s
		case "speak_name":
			e.SpeakName = s
		case "due_time":
			e.DueTime = s
		case "repeat_unit":
			e.Unit = s
		case "start_date":
			e.StartDate = s
		}
		return nil
	}
	for _, key := range []string{"name", "description", "speak_name", "due_time", "repeat_unit", "start_date"} {
		if err := str(key); err != nil {
			return e, err
		}
	}
	if v, ok := fields["estimated_minutes"]; ok && v != nil {
		n, ok := taskInt(v)
		if !ok {
			return e, &timetable.StoreError{Msg: "estimated_minutes must be an integer >= 0"}
		}
		e.EstimatedMinutes = n
	}
	if v, ok := fields["repeat_every"]; ok && v != nil {
		n, ok := taskInt(v)
		if !ok {
			return e, &timetable.StoreError{Msg: "repeat_every must be an integer"}
		}
		e.Every = n
	}
	if v, ok := fields["parallelable"]; ok && v != nil {
		b, ok := v.(bool)
		if !ok {
			return e, &timetable.StoreError{Msg: "parallelable must be a boolean"}
		}
		e.Parallelable = b
	}
	if v, ok := fields["repeat_days"]; ok && v != nil {
		arr, ok := v.([]any)
		if !ok {
			return e, &timetable.StoreError{Msg: "repeat_days must be an array of weekdays"}
		}
		for _, item := range arr {
			s, ok := item.(string)
			if !ok {
				return e, &timetable.StoreError{Msg: "repeat_days must be an array of weekdays"}
			}
			e.Days = append(e.Days, s)
		}
	}
	return e, nil
}

// withNext adds the entry's next IST materialization date to the wire shape.
func withNext(d bson.M, today string) bson.M {
	out := bson.M{}
	for k, v := range d {
		out[k] = v
	}
	start, _ := d["start_date"].(string)
	rule := timetable.Rule{}
	if n, ok := d["repeat_every"].(int); ok {
		rule.Every = n
	} else if n, ok := d["repeat_every"].(int32); ok {
		rule.Every = int(n)
	}
	rule.Unit, _ = d["repeat_unit"].(string)
	if raw, ok := d["repeat_days"].([]any); ok {
		for _, item := range raw {
			if s, ok := item.(string); ok {
				rule.Days = append(rule.Days, s)
			}
		}
	} else if raw, ok := d["repeat_days"].(primitive.A); ok {
		for _, item := range raw {
			if s, ok := item.(string); ok {
				rule.Days = append(rule.Days, s)
			}
		}
	}
	if next, ok := rule.NextOnOrAfter(start, today); ok {
		out["next_materialization"] = next
	}
	return out
}

func istToday(now time.Time) string {
	// Asia/Kolkata has no DST; fixed +05:30 matches the store's IST day rule.
	return now.In(time.FixedZone("IST", 5*3600+30*60)).Format("2006-01-02")
}

func timetableRoot(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	store, ok := timetableStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch r.Method {
	case http.MethodGet:
		limit := parseLimitParam(r.URL.Query())
		if limit < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "limit must be >= 0"})
			return
		}
		// Same clamp policy as the other list endpoints (mongostore.ClampLimit):
		// default 100, ceiling 500, never an error for asking for more.
		limit = mongostore.ClampLimit(limit, 100, 500)
		offset := 0
		if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "offset must be >= 0"})
				return
			}
			offset = n
		}
		rows, err := store.List(ctx)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		today := istToday(time.Now())
		out := make([]bson.M, 0, len(rows))
		for _, d := range rows {
			out = append(out, withNext(d, today))
		}
		sort.Slice(out, func(i, j int) bool {
			ni, _ := out[i]["next_materialization"].(string)
			nj, _ := out[j]["next_materialization"].(string)
			if ni != nj {
				return ni < nj
			}
			ti, _ := out[i]["due_time"].(string)
			tj, _ := out[j]["due_time"].(string)
			if ti != tj {
				return ti < tj
			}
			ai, _ := out[i]["name"].(string)
			aj, _ := out[j]["name"].(string)
			return ai < aj
		})
		total := len(out)
		page := []bson.M{}
		end := total
		if offset < total {
			end = offset + limit
			if end > total {
				end = total
			}
			page = out[offset:end]
		}
		res := bson.M{
			"ok": true, "entries": page, "count": len(page), "total": total, "truncated": end < total,
		}
		if end < total {
			res["next_offset"] = end
		} else {
			res["next_offset"] = nil
		}
		writeJSON(w, http.StatusOK, res)
	case http.MethodPost:
		fields, ok := decodeTaskBody(w, r)
		if !ok {
			return
		}
		entry, err := entryFromBody(fields)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		created, err := store.Create(ctx, entry)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "entry": withNext(created, istToday(time.Now()))})
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "GET, POST only"})
	}
}

func timetableItem(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/timetable/"), "/")
	if id == "" || strings.Contains(id, "/") {
		writeJSON(w, http.StatusBadRequest, bson.M{"detail": "timetable entry id is required"})
		return
	}
	store, ok := timetableStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	switch r.Method {
	case http.MethodGet:
		d, err := store.Get(ctx, id)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "entry": withNext(d, istToday(time.Now()))})
	case http.MethodPatch, http.MethodPut:
		fields, ok := decodeTaskBody(w, r)
		if !ok {
			return
		}
		// Full entry replacement: start_date and the repeat rule are required
		// on every edit, so a partial PATCH cannot silently clear them.
		entry, err := entryFromBody(fields)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		updated, err := store.Update(ctx, id, entry)
		if err != nil {
			writeTimetableErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "entry": withNext(updated, istToday(time.Now()))})
	case http.MethodDelete:
		if err := store.Delete(ctx, id); err != nil {
			writeTimetableErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "id": id})
	default:
		w.Header().Set("Allow", "GET, PATCH, PUT, DELETE")
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "GET, PATCH, DELETE only"})
	}
}

func registerTimetable(mux *http.ServeMux) {
	mux.HandleFunc("/api/timetable", timetableRoot)
	mux.HandleFunc("/api/timetable/", timetableItem)
}
