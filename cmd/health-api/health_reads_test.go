package main

// DB-free paths of the health read routes (#632 Phase C): auth, method
// dispatch and window validation fail before any store is opened, so these
// hold without MONGODB_URI. Reads themselves go through the shared
// healthcheck store (live round-trip below skips without MONGODB_URI).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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
