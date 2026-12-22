package main

// DB-free paths of the health read routes (#632 Phase C): auth, method
// dispatch and window validation fail before any store is opened, so these
// hold without MONGODB_URI. The profile singleton (#668) adds strict JSON
// decode tests on the same rule. Reads themselves go through the shared
// healthcheck store (live round-trips below skip without MONGODB_URI).

import (
	"agento/internal/mongo"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	stdsync "sync"
	"testing"
)

func healthReadReq(t *testing.T, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("PASSWORD", "test-secret-12345678")
	r := httptest.NewRequest(method, target, nil)
	r.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	switch {
	case len(target) >= 23 && target[:23] == "/api/health/daily-summa":
		healthDailySummary(w, r)
	case len(target) >= 17 && target[:17] == "/api/health/weight":
		healthWeight(w, r)
	case len(target) >= 16 && target[:16] == "/api/health/sleep":
		healthSleep(w, r)
	case len(target) >= 19 && target[:19] == "/api/health/workouts":
		healthWorkouts(w, r)
	default:
		healthFood(w, r)
	}
	return w
}

func TestHealthReadsRequireAuth(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	targets := map[string]func(http.ResponseWriter, *http.Request){
		"/api/health/daily-summary?day=2026-11-01":             healthDailySummary,
		"/api/health/food?start=2026-11-01&end=2026-11-30":     healthFood,
		"/api/health/weight?start=2026-11-01&end=2026-11-30":   healthWeight,
		"/api/health/sleep?start=2026-11-01&end=2026-11-30":    healthSleep,
		"/api/health/workouts?start=2026-11-01&end=2026-11-30": healthWorkouts,
	}
	for target, h := range targets {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		h(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s: got %d, want 401", target, w.Code)
		}
	}
}

func TestHealthReadsRejectMethod(t *testing.T) {
	for _, target := range []string{
		"/api/health/daily-summary?day=2026-11-01",
		"/api/health/food?start=2026-11-01&end=2026-11-30",
	} {
		w := healthReadReq(t, http.MethodPost, target)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s: got %d, want 405", target, w.Code)
		}
	}
}

func TestHealthListsRequireBounds(t *testing.T) {
	for _, target := range []string{
		"/api/health/food",
		"/api/health/food?start=2026-11-01",
		"/api/health/food?start=2026-11-30&end=2026-11-01",
		"/api/health/food?start=2026-13-01&end=2026-11-30",
		"/api/health/weight?start=2026-11-01",
		"/api/health/sleep?end=2026-11-30",
		"/api/health/workouts?start=not-a-day&end=2026-11-30",
	} {
		w := healthReadReq(t, http.MethodGet, target)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("GET %s: got %d, want 422", target, w.Code)
		}
	}
}

func TestHealthDailySummaryRequiresDay(t *testing.T) {
	for _, target := range []string{
		"/api/health/daily-summary",
		"/api/health/daily-summary?day=2026-13-01",
		"/api/health/daily-summary?day=tomorrow",
	} {
		w := healthReadReq(t, http.MethodGet, target)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("GET %s: got %d, want 422", target, w.Code)
		}
	}
}

// Live round-trips through a real store. Skips without MONGODB_URI like
// the money write round-trips.
func TestHealthReadsRoundTrip(t *testing.T) {
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	t.Setenv("MONGODB_URI", uri)
	t.Setenv("PASSWORD", "test-secret-12345678")

	auth := func(target string) *httptest.ResponseRecorder {
		return healthReadReq(t, http.MethodGet, target)
	}
	// Empty windows read as empty pages, not errors.
	for _, target := range []string{
		"/api/health/food?start=1999-01-01&end=1999-01-02",
		"/api/health/weight?start=1999-01-01&end=1999-01-02",
		"/api/health/sleep?start=1999-01-01&end=1999-01-02",
		"/api/health/workouts?start=1999-01-01&end=1999-01-02",
		"/api/health/daily-summary?day=1999-01-01",
	} {
		if w := auth(target); w.Code != http.StatusOK {
			t.Fatalf("GET %s: got %d (%s), want 200", target, w.Code, w.Body.String())
		}
	}
	// Unknown sort fails closed through the store's own validation.
	if w := auth("/api/health/food?start=1999-01-01&end=1999-01-02&sort_by=bogus"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad sort_by: got %d, want 422", w.Code)
	}
	if w := auth("/api/health/food?start=1999-01-01&end=1999-01-02&sort=bogus"); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad sort: got %d, want 422", w.Code)
	}
	// The MCP direction param is `sort`: descending order works, and the
	// applied pair echoes back normalized like the MCP verbs.
	if w := auth("/api/health/food?start=1999-01-01&end=1999-01-02&sort=desc"); w.Code != http.StatusOK {
		t.Fatalf("sort=desc: got %d, want 200", w.Code)
	}
	echo := func(target string) (sortBy, sort string) {
		t.Helper()
		w := auth(target)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: got %d, want 200", target, w.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET %s: bad JSON: %v", target, err)
		}
		sb, _ := body["sort_by"].(string)
		s, _ := body["sort"].(string)
		return sb, s
	}
	// Blank echoes the MCP defaults (first field, asc)…
	if sb, s := echo("/api/health/food?start=1999-01-01&end=1999-01-02"); sb != "datetime" || s != "asc" {
		t.Fatalf("default echo: got %q/%q, want datetime/asc", sb, s)
	}
	// …and an upper-case direction echoes folded, matching the store's
	// case-insensitive match.
	if sb, s := echo("/api/health/food?start=1999-01-01&end=1999-01-02&sort_by=kcal&sort=DESC"); sb != "kcal" || s != "desc" {
		t.Fatalf("DESC echo: got %q/%q, want kcal/desc", sb, s)
	}
}

// validProfileJSON is a complete PUT body: every field, bands with both
// ends. The strict-decode tests below mutate one thing at a time from it.
// It has no modes on purpose: legacy payloads must keep working (omitted
// modes means all-manual).
const validProfileJSON = `{"weight_goal_kg":65,` +
	`"protein_g":{"lo":104,"hi":143},` +
	`"fat_pct_of_cal":{"lo":25,"hi":35},` +
	`"fiber_g_per_1000_kcal":14,` +
	`"carbs_pct_of_cal":{"lo":45,"hi":65},` +
	`"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000}`

// validProfileModesJSON is validProfileJSON plus a full seven-key modes
// object (mixed auto/manual). A present modes object must name every target.
const validProfileModesJSON = `{"weight_goal_kg":65,` +
	`"protein_g":{"lo":104,"hi":143},` +
	`"fat_pct_of_cal":{"lo":25,"hi":35},` +
	`"fiber_g_per_1000_kcal":14,` +
	`"carbs_pct_of_cal":{"lo":45,"hi":65},` +
	`"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000,` +
	`"modes":{"weight":"auto_maintain","protein":"auto_gains","fat":"manual",` +
	`"fiber":"manual","active_kcal":"auto_maintain","workout_kcal":"manual","steps":"auto_gains"}}`

// healthProfileCall drives the profile handler directly, like
// healthReadReq does for the reads.
func healthProfileCall(t *testing.T, method, body string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("PASSWORD", "test-secret-12345678")
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/health/profile", rdr)
	if auth {
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
	}
	w := httptest.NewRecorder()
	healthProfile(w, req)
	return w
}

// Both verbs are authed: no token 401s before method or body is looked at.
func TestHealthProfileRequiresAuth(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if w := healthProfileCall(t, method, "", false); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token: got %d, want 401", method, w.Code)
		}
	}
}

func TestHealthProfileRejectsMethod(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		w := healthProfileCall(t, method, "", true)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: got %d, want 405", method, w.Code)
		}
		if !strings.Contains(w.Body.String(), "method not allowed") {
			t.Fatalf("%s: 405 must say method not allowed, got %s", method, w.Body.String())
		}
	}
}

// The PUT body is strict: malformed JSON, unknown fields, missing fields
// (nested band ends included), wrong types and trailing data are 422s with
// a detail, all before any store is opened.
func TestHealthProfilePutStrictDecode(t *testing.T) {
	trim := func(s string) string { return strings.TrimSuffix(s, "}") }
	cases := []struct {
		name, body, want string
	}{
		{"malformed", `{oops`, "invalid JSON"},
		{"empty", ``, "invalid JSON"},
		{"unknown field", trim(validProfileJSON) + `,"bogus":1}`, "unknown field"},
		{"missing field", strings.Replace(validProfileJSON, `"fiber_g_per_1000_kcal":14,`, "", 1), "fiber_g_per_1000_kcal"},
		{"wrong scalar type", strings.Replace(validProfileJSON, `"weight_goal_kg":65`, `"weight_goal_kg":"65"`, 1), "weight_goal_kg"},
		{"missing band end", strings.Replace(validProfileJSON, `"protein_g":{"lo":104,"hi":143}`, `"protein_g":{"lo":104}`, 1), "protein_g.hi"},
		{"wrong band type", strings.Replace(validProfileJSON, `"fat_pct_of_cal":{"lo":25,"hi":35}`, `"fat_pct_of_cal":{"lo":25,"hi":"35"}`, 1), "fat_pct_of_cal"},
		{"missing mode", strings.Replace(validProfileModesJSON, `,"steps":"auto_gains"`, "", 1), "modes.steps"},
		{"empty mode", strings.Replace(validProfileModesJSON, `"fat":"manual"`, `"fat":""`, 1), "modes.fat"},
		{"unknown mode field", strings.Replace(validProfileModesJSON, `"fat":"manual"`, `"fat":"manual","bogus":"manual"`, 1), "unknown field"},
		{"wrong mode type", strings.Replace(validProfileModesJSON, `"fiber":"manual"`, `"fiber":1`, 1), "invalid JSON"},
		{"trailing data", validProfileJSON + `{}`, "unexpected data"},
	}
	for _, tc := range cases {
		w := healthProfileCall(t, http.MethodPut, tc.body, true)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d (%s), want 422", tc.name, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: bad JSON body: %v", tc.name, err)
		}
		detail, _ := out["detail"].(string)
		if detail == "" {
			t.Fatalf("%s: 422 must carry a detail, got %s", tc.name, w.Body.String())
		}
		if !strings.Contains(detail, tc.want) {
			t.Fatalf("%s: detail %q must mention %q", tc.name, detail, tc.want)
		}
	}
}

// Without Mongo the handler still gates on the store after a clean decode:
// GET and a fully valid PUT both answer 500 MONGODB_URI not set, never a
// silent 200. Skipped when a URI is configured so this can never touch a
// live profile.
func TestHealthProfileWithoutStore(t *testing.T) {
	if os.Getenv("MONGODB_URI") != "" {
		t.Skip("MONGODB_URI set: would reach a live store")
	}
	for _, tc := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPut, validProfileJSON},
		{http.MethodPut, validProfileModesJSON},
	} {
		w := healthProfileCall(t, tc.method, tc.body, true)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("%s: got %d (%s), want 500", tc.method, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "MONGODB_URI not set") {
			t.Fatalf("%s: 500 must name the missing URI, got %s", tc.method, w.Body.String())
		}
	}
}

// Live profile round-trip through the HTTP handlers, against its own
// throwaway database (the shared store is reset to read it, then reset
// again so later tests reconnect from their own env). Skips without
// MONGODB_URI like the reads round-trip above.
func TestHealthProfileRoundTrip(t *testing.T) {
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	const dbName = "healthapi_profile_test"
	t.Setenv("MONGODB_URI", uri)
	t.Setenv("MONGODB_DB", dbName)
	t.Setenv("PASSWORD", "test-secret-12345678")
	hcStoreOnce = stdsync.Once{}
	hcStore = nil
	defer func() {
		hcStoreOnce = stdsync.Once{}
		hcStore = nil
	}()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	defer func() {
		_ = c.Database(dbName).Drop(context.Background())
	}()

	do := func(method, body string) (int, map[string]any) {
		t.Helper()
		w := healthProfileCall(t, method, body, true)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: bad JSON: %v (%s)", method, err, w.Body.String())
		}
		return w.Code, out
	}
	profileOf := func(out map[string]any) map[string]any {
		t.Helper()
		p, ok := out["profile"].(map[string]any)
		if !ok {
			t.Fatalf("no profile envelope: %v", out)
		}
		return p
	}
	modesOf := func(p map[string]any) map[string]any {
		t.Helper()
		m, ok := p["modes"].(map[string]any)
		if !ok {
			t.Fatalf("no modes object in profile: %v", p)
		}
		return m
	}
	// wantModes pins the whole map: GET always carries all seven keys, so
	// a missing or extra key is a contract break too.
	wantModes := func(p map[string]any, want map[string]string) {
		t.Helper()
		m := modesOf(p)
		if len(m) != len(want) {
			t.Fatalf("modes = %v, want %v", m, want)
		}
		for k, v := range want {
			if m[k] != v {
				t.Fatalf("modes.%s = %v, want %q (all: %v)", k, m[k], v, m)
			}
		}
	}
	allManual := map[string]string{
		"weight": "manual", "protein": "manual", "fat": "manual",
		"fiber": "manual", "active_kcal": "manual", "workout_kcal": "manual", "steps": "manual",
	}

	// Absent profile reads as the rollout defaults, with no invented
	// updated_at.
	code, out := do(http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET defaults: got %d (%v)", code, out)
	}
	p := profileOf(out)
	if p["weight_goal_kg"] != float64(65) || p["steps_min"] != float64(8000) {
		t.Fatalf("GET defaults: %v", p)
	}
	if _, ok := p["updated_at"]; ok {
		t.Fatalf("absent profile must not invent updated_at: %v", p)
	}
	if _, ok := p["_id"]; ok {
		t.Fatalf("_id must not leak: %v", p)
	}

	// PUT replaces every field and echoes the stored document with its
	// stamp.
	const put = `{"weight_goal_kg":70.5,` +
		`"protein_g":{"lo":120,"hi":160},` +
		`"fat_pct_of_cal":{"lo":20,"hi":30},` +
		`"fiber_g_per_1000_kcal":15,` +
		`"carbs_pct_of_cal":{"lo":40,"hi":60},` +
		`"active_kcal_min":350,"workout_kcal_min":320,"steps_min":9000}`
	code, out = do(http.MethodPut, put)
	if code != http.StatusOK {
		t.Fatalf("PUT: got %d (%v)", code, out)
	}
	p = profileOf(out)
	if p["weight_goal_kg"] != 70.5 || p["steps_min"] != float64(9000) {
		t.Fatalf("PUT echo: %v", p)
	}
	band, _ := p["protein_g"].(map[string]any)
	if band["lo"] != float64(120) || band["hi"] != float64(160) {
		t.Fatalf("PUT echo band: %v", p["protein_g"])
	}
	if _, ok := p["updated_at"].(string); !ok {
		t.Fatalf("PUT echo must carry updated_at: %v", p)
	}
	// The payload had no modes: legacy means all-manual, stored whole.
	wantModes(p, allManual)

	// GET reads the same document back.
	code, out = do(http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET stored: got %d (%v)", code, out)
	}
	if p = profileOf(out); p["active_kcal_min"] != float64(350) {
		t.Fatalf("GET stored: %v", p)
	}
	wantModes(p, allManual)

	// Domain validation is the store's: a reversed band and a negative
	// number are 422s, and nothing is stored.
	for _, bad := range []string{
		strings.Replace(put, `"lo":120,"hi":160`, `"lo":160,"hi":120`, 1),
		strings.Replace(put, `"weight_goal_kg":70.5`, `"weight_goal_kg":-1`, 1),
	} {
		if code, out = do(http.MethodPut, bad); code != http.StatusUnprocessableEntity {
			t.Fatalf("PUT %s: got %d (%v), want 422", bad, code, out)
		}
	}
	if code, out = do(http.MethodGet, ""); code != http.StatusOK || profileOf(out)["weight_goal_kg"] != 70.5 {
		t.Fatalf("rejected PUT must not store: %d %v", code, out)
	}

	// Modes persist exactly as sent, mixed auto/manual included.
	mixed := map[string]string{
		"weight": "auto_maintain", "protein": "auto_gains", "fat": "manual",
		"fiber": "manual", "active_kcal": "auto_maintain", "workout_kcal": "manual", "steps": "auto_gains",
	}
	putModes := strings.TrimSuffix(put, "}") + `,"modes":{` +
		`"weight":"auto_maintain","protein":"auto_gains","fat":"manual",` +
		`"fiber":"manual","active_kcal":"auto_maintain","workout_kcal":"manual","steps":"auto_gains"}}`
	if code, out = do(http.MethodPut, putModes); code != http.StatusOK {
		t.Fatalf("PUT modes: got %d (%v)", code, out)
	}
	wantModes(profileOf(out), mixed)
	if code, out = do(http.MethodGet, ""); code != http.StatusOK {
		t.Fatalf("GET modes: got %d (%v)", code, out)
	}
	wantModes(profileOf(out), mixed)

	// The store validates each mode: plain "auto" is a 422 and the stored
	// profile (modes included) is untouched.
	badMode := strings.Replace(putModes, `"weight":"auto_maintain"`, `"weight":"auto"`, 1)
	if code, out = do(http.MethodPut, badMode); code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT bad mode: got %d (%v), want 422", code, out)
	}
	if code, out = do(http.MethodGet, ""); code != http.StatusOK {
		t.Fatalf("GET after bad mode: got %d (%v)", code, out)
	}
	wantModes(profileOf(out), mixed)
}
