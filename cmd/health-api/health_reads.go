package main

// Health reads + profile: the app-facing surface over the healthcheck
// store (#632 Phase C). The agent reads and writes through the
// health-check MCP server; the app reads here (the device writes activity
// via /api/health/sync) and owns the profile singleton (GET/PUT
// /api/health/profile, #668). Shapes mirror the MCP list verbs (including
// the sort_by/sort echo); like the money reads, validation failures are
// the app's own 422s. Natural keys, not row ids: food rows carry `id`,
// weight rows are keyed by `date`, sleep/workout day-docs by `day`
// (entries inside carry `id`); a stray `_id` is canonicalized to `id`
// (#433).

import (
	"agento/internal/healthcheck"
	"agento/internal/validate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// registerHealthReads wires the health read routes plus the profile
// singleton. Called from registerHealth so main stays a list of domains.
func registerHealthReads(mux *http.ServeMux) {
	mux.HandleFunc("/api/health/daily-summary", healthDailySummary)
	mux.HandleFunc("/api/health/food", healthFood)
	mux.HandleFunc("/api/health/weight", healthWeight)
	mux.HandleFunc("/api/health/sleep", healthSleep)
	mux.HandleFunc("/api/health/workouts", healthWorkouts)
	mux.HandleFunc("/api/health/profile", healthProfile)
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

// healthProfile serves the profile singleton: GET reads it (defaults when
// nothing is stored yet), PUT replaces every field. The document is the
// target source for daily_summary, so one shape serves app, agent and the
// summary alike.
func healthProfile(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	switch r.Method {
	case http.MethodGet:
		healthProfileGet(w, r)
	case http.MethodPut:
		healthProfilePut(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
	}
}

func healthProfileGet(w http.ResponseWriter, r *http.Request) {
	store, err := healthStore()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "MONGODB_URI not set"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	profile, err := store.GetProfile(ctx)
	if err != nil {
		writeHealthErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "profile": profile})
}

// profileBandBody is a Band with both ends required: a pointer tells an
// absent end from a legitimate zero, so a missing `hi` is a missing field
// rather than a silent 0.
type profileBandBody struct {
	Lo *float64 `json:"lo"`
	Hi *float64 `json:"hi"`
}

// profileModesBody is the per-target modes object. Pointers so an absent key
// is a missing field, never an empty mode; a present key must still be
// non-empty. Values are validated by the store (manual|auto_maintain|
// auto_gains — plain "auto" is rejected).
type profileModesBody struct {
	Weight      *string `json:"weight"`
	Protein     *string `json:"protein"`
	Fat         *string `json:"fat"`
	Fiber       *string `json:"fiber"`
	ActiveKcal  *string `json:"active_kcal"`
	WorkoutKcal *string `json:"workout_kcal"`
	Steps       *string `json:"steps"`
}

// profileBody is the PUT body: the profile fields directly, no wrapper,
// every field required except modes. Pointers (not values) so "absent" never
// decodes as zero; DisallowUnknownFields rejects typos instead of ignoring
// them.
type profileBody struct {
	WeightGoalKg      *float64          `json:"weight_goal_kg"`
	ProteinG          *profileBandBody  `json:"protein_g"`
	FatPctOfCal       *profileBandBody  `json:"fat_pct_of_cal"`
	FiberGPer1000Kcal *float64          `json:"fiber_g_per_1000_kcal"`
	CarbsPctOfCal     *profileBandBody  `json:"carbs_pct_of_cal"`
	ActiveKcalMin     *float64          `json:"active_kcal_min"`
	WorkoutKcalMin    *float64          `json:"workout_kcal_min"`
	StepsMin          *float64          `json:"steps_min"`
	Modes             *profileModesBody `json:"modes"`
}

// profile converts a decoded body to the store type, collecting the names
// of every absent field (nested band ends and mode keys included) so one 422
// lists them all instead of failing on the first. An omitted modes object is
// the legacy payload: it means all-manual, never a missing field.
func (b profileBody) profile() (healthcheck.Profile, []string) {
	var p healthcheck.Profile
	var missing []string
	num := func(name string, v *float64) float64 {
		if v == nil {
			missing = append(missing, name)
			return 0
		}
		return *v
	}
	band := func(name string, v *profileBandBody) healthcheck.Band {
		if v == nil {
			missing = append(missing, name)
			return healthcheck.Band{}
		}
		return healthcheck.Band{Lo: num(name+".lo", v.Lo), Hi: num(name+".hi", v.Hi)}
	}
	p.WeightGoalKg = num("weight_goal_kg", b.WeightGoalKg)
	p.ProteinG = band("protein_g", b.ProteinG)
	p.FatPctOfCal = band("fat_pct_of_cal", b.FatPctOfCal)
	p.FiberGPer1000Kcal = num("fiber_g_per_1000_kcal", b.FiberGPer1000Kcal)
	p.CarbsPctOfCal = band("carbs_pct_of_cal", b.CarbsPctOfCal)
	p.ActiveKcalMin = num("active_kcal_min", b.ActiveKcalMin)
	p.WorkoutKcalMin = num("workout_kcal_min", b.WorkoutKcalMin)
	p.StepsMin = num("steps_min", b.StepsMin)
	if b.Modes == nil {
		// Legacy payload from before modes existed: keep it working by
		// meaning all-manual, exactly like an absent stored modes.
		p.Modes = healthcheck.AllManualModes()
	} else {
		mode := func(name string, v *string) string {
			if v == nil || *v == "" {
				missing = append(missing, "modes."+name)
				return ""
			}
			return *v
		}
		p.Modes = healthcheck.Modes{
			Weight:      mode("weight", b.Modes.Weight),
			Protein:     mode("protein", b.Modes.Protein),
			Fat:         mode("fat", b.Modes.Fat),
			Fiber:       mode("fiber", b.Modes.Fiber),
			ActiveKcal:  mode("active_kcal", b.Modes.ActiveKcal),
			WorkoutKcal: mode("workout_kcal", b.Modes.WorkoutKcal),
			Steps:       mode("steps", b.Modes.Steps),
		}
	}
	return p, missing
}

// healthProfilePut replaces the singleton. Decoding is strict and happens
// before any store is opened (malformed JSON, unknown fields, missing
// fields and wrong types are all DB-free 422s); domain validation is the
// store's, mapped to 422 by writeHealthErr. No partial patch: every field
// is required and every field is written, except modes: omitted (legacy
// payloads) means all-manual, while a present modes object must carry all
// seven keys with values manual|auto_maintain|auto_gains.
func healthProfilePut(w http.ResponseWriter, r *http.Request) {
	var body profileBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "invalid JSON: " + boundedDetail(err)})
		return
	}
	// One object, nothing after it: a second value would be silently
	// ignored by a single Decode.
	if dec.More() {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "invalid JSON: unexpected data after the profile object"})
		return
	}
	p, missing := body.profile()
	if len(missing) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "missing required field(s): " + strings.Join(missing, ", ")})
		return
	}
	store, err := healthStore()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, bson.M{"detail": "MONGODB_URI not set"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	stored, err := store.UpdateProfile(ctx, p)
	if err != nil {
		writeHealthErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "profile": stored})
}
