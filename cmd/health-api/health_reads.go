package main

// Health reads: the app-facing surface over the healthcheck store (#632
// Phase C). The agent reads and writes through the health-check MCP
// server; the app reads here (the device writes via /api/health/sync).
// Shapes mirror the MCP list verbs (including the sort_by/sort echo);
// like the money reads, validation failures are the app's own 422s.
// Natural keys, not row ids: food rows carry `id`, weight rows are keyed
// by `date`, sleep/workout day-docs by `day` (entries inside carry `id`);
// a stray `_id` is canonicalized to `id` (#433).

import (
	"agento/internal/healthcheck"
	"agento/internal/validate"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// registerHealthReads wires the read-only health routes. Called from
// registerHealth so main stays a list of domains.
func registerHealthReads(mux *http.ServeMux) {
	mux.HandleFunc("/api/health/daily-summary", healthDailySummary)
	mux.HandleFunc("/api/health/food", healthFood)
	mux.HandleFunc("/api/health/weight", healthWeight)
	mux.HandleFunc("/api/health/sleep", healthSleep)
	mux.HandleFunc("/api/health/workouts", healthWorkouts)
}

func writeHealthErr(w http.ResponseWriter, err error) {
	var se *healthcheck.StoreError
	if errors.As(err, &se) {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": se.Error()})
		return
	}
	writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "internal error"})
}

// healthBounds validates the shared start/end window (both required,
// YYYY-MM-DD, start <= end). It mirrors the money transactions bounds so
// the two read surfaces fail the same way on the same input.
func healthBounds(r *http.Request) (start, end string, code int, detail string) {
	q := r.URL.Query()
	start, end = strings.TrimSpace(q.Get("start")), strings.TrimSpace(q.Get("end"))
	if start == "" || end == "" {
		return "", "", http.StatusUnprocessableEntity, "start and end (YYYY-MM-DD) are required"
	}
	if _, err := validate.CheckDay(start); err != nil {
		return "", "", http.StatusUnprocessableEntity, "start must be YYYY-MM-DD"
	}
	if _, err := validate.CheckDay(end); err != nil {
		return "", "", http.StatusUnprocessableEntity, "end must be YYYY-MM-DD"
	}
	if start > end {
		return "", "", http.StatusUnprocessableEntity, "start is after end"
	}
	return start, end, 0, ""
}

// canonID fills a missing top-level `id` from a raw `_id` (#433). Only
// food rows arrive with `_id` (the store's foodOut already canonicalizes
// most of them); weight rows are keyed by `date`, sleep/workout day-docs
// by `day`, with entry ids inside `sessions`/`workouts` — the app keys
// those lists by their date keys, not by row id.
func canonID(r bson.M) {
	if _, ok := r["id"]; ok {
		return
	}
	id, ok := r["_id"]
	if !ok {
		return
	}
	if o, ok := id.(primitive.ObjectID); ok {
		r["id"] = o.Hex()
	} else {
		r["id"] = fmt.Sprint(id)
	}
	delete(r, "_id")
}

// healthList serves one healthcheck range list: validated bounds, the
// store's own sort/filter params passed straight through (blank means the
// MCP default — the store owns sort validation like the MCP path), and the
// money-style count/total/truncated envelope over the store-capped rows.
// The sort pair echoes back normalized like the MCP verbs (default field,
// lowercased direction), so a caller can confirm what was applied.
func healthList(w http.ResponseWriter, r *http.Request, key string, defSortBy string, list func(ctx context.Context, store *healthcheck.Store, start, end string) ([]bson.M, int64, error)) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	start, end, code, detail := healthBounds(r)
	if code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	store, err := healthStore()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "MONGODB_URI not set"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rows, total, err := list(ctx, store, start, end)
	if err != nil {
		writeHealthErr(w, err)
		return
	}
	if rows == nil {
		rows = []bson.M{}
	}
	for _, row := range rows {
		canonID(row)
	}
	// Normalized like the MCP echo: the default field when blank, the
	// direction lowercased with blank reading as asc (matching the store's
	// case-insensitive match).
	sortBy := strings.TrimSpace(r.URL.Query().Get("sort_by"))
	if sortBy == "" {
		sortBy = defSortBy
	}
	sort := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sort == "" {
		sort = "asc"
	}
	writeJSON(w, http.StatusOK, bson.M{
		"ok": true, "start": start, "end": end,
		"sort_by": sortBy, "sort": sort,
		"count": len(rows), "total": total,
		"truncated": int64(len(rows)) < total,
		key:         rows,
	})
}

// healthDailySummary serves one day's rollup (food-derived cal-in with
// per-macro counts, sleep hours + sessions, workouts, weight, steps and
// active kcal). Missing data reads as null on every scalar, never a
// measured zero — the store's rule, passed through untouched.
func healthDailySummary(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	if day == "" {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "day (YYYY-MM-DD) is required"})
		return
	}
	if _, err := validate.CheckDay(day); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "day must be YYYY-MM-DD"})
		return
	}
	store, err := healthStore()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "MONGODB_URI not set"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	out, err := store.DailySummary(ctx, day)
	if err != nil {
		writeHealthErr(w, err)
		return
	}
	out["ok"] = true
	writeJSON(w, http.StatusOK, out)
}

func healthFood(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	healthList(w, r, "foods", "datetime", func(ctx context.Context, store *healthcheck.Store, start, end string) ([]bson.M, int64, error) {
		return store.ListFood(ctx, start, end,
			strings.TrimSpace(q.Get("sort_by")), strings.TrimSpace(q.Get("sort")),
			strings.TrimSpace(q.Get("what")))
	})
}

func healthWeight(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	healthList(w, r, "weights", "date", func(ctx context.Context, store *healthcheck.Store, start, end string) ([]bson.M, int64, error) {
		return store.ListWeight(ctx, start, end,
			strings.TrimSpace(q.Get("sort_by")), strings.TrimSpace(q.Get("sort")))
	})
}

func healthSleep(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	healthList(w, r, "days", "day", func(ctx context.Context, store *healthcheck.Store, start, end string) ([]bson.M, int64, error) {
		return store.ListSleep(ctx, start, end,
			strings.TrimSpace(q.Get("sort_by")), strings.TrimSpace(q.Get("sort")))
	})
}

func healthWorkouts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	healthList(w, r, "days", "day", func(ctx context.Context, store *healthcheck.Store, start, end string) ([]bson.M, int64, error) {
		return store.ListWorkouts(ctx, start, end,
			strings.TrimSpace(q.Get("sort_by")), strings.TrimSpace(q.Get("sort")),
			strings.TrimSpace(q.Get("type")))
	})
}
