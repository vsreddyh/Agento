package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	health(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("got %s", w.Body.String())
	}
	// Liveness answers GET and HEAD only, like the gateway's handleHealth.
	req = httptest.NewRequest(http.MethodPost, "/health", nil)
	w = httptest.NewRecorder()
	health(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post: got %d, want 405", w.Code)
	}
	if allow := w.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("post Allow: got %q", allow)
	}
}

// The trailing-slash spelling serves the same static reply through the
// mux — an exact-only registration would answer Go's text/plain 404 with
// no detail envelope for a natural copy-paste probe.
func TestHealthTrailingSlashRoute(t *testing.T) {
	mux := http.NewServeMux()
	registerHealth(mux)
	for _, target := range []string{"/health", "/health/"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: got %d (%s), want 200", target, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"status":"ok"`) {
			t.Fatalf("%s: got %s", target, w.Body.String())
		}
	}
}

func TestAuthorize(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	req := httptest.NewRequest(http.MethodPost, "/api/health/sync", nil)
	if code, _ := authorize(req); code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", code)
	}
	req.Header.Set("Authorization", "Bearer wrong")
	if code, _ := authorize(req); code != http.StatusUnauthorized {
		t.Fatalf("wrong token: got %d", code)
	}
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	if code, _ := authorize(req); code != 0 {
		t.Fatalf("valid token: got %d", code)
	}
	// Same-length wrong token reaches the constant-time compare (#416).
	req.Header.Set("Authorization", "Bearer test-secret-12345679")
	if code, _ := authorize(req); code != http.StatusUnauthorized {
		t.Fatalf("same-length wrong token: got %d", code)
	}
	// Scheme folds like the gateway: a lowercase bearer authorizes.
	req.Header.Set("Authorization", "bearer test-secret-12345678")
	if code, _ := authorize(req); code != 0 {
		t.Fatalf("lowercase bearer: got %d", code)
	}
	// 401s carry the challenge for generic clients.
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "x"})
	if got := w.Header().Get("WWW-Authenticate"); got != `Bearer realm="agento"` {
		t.Fatalf("challenge: got %q", got)
	}
}

func TestAuthorizeMultiToken(t *testing.T) {
	t.Setenv("PASSWORD", "alpha-12345678, beta-12345678")
	for _, tok := range []string{"alpha-12345678", "beta-12345678"} {
		req := httptest.NewRequest(http.MethodPost, "/api/health/sync", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		if code, _ := authorize(req); code != 0 {
			t.Fatalf("token %q: got %d", tok, code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/health/sync", nil)
	req.Header.Set("Authorization", "Bearer gamma-1234567")
	if code, _ := authorize(req); code != http.StatusUnauthorized {
		t.Fatalf("unknown token: got %d", code)
	}
}

func TestLocalDate(t *testing.T) {
	// 2026-09-20T02:00:00Z = 07:30 IST same date.
	if d := localDate("2026-09-20T02:00:00Z"); d != "2026-09-20" {
		t.Fatalf("got %s", d)
	}
	// 2026-09-20T20:00:00Z = 01:30 IST next day.
	if d := localDate("2026-09-20T20:00:00Z"); d != "2026-09-21" {
		t.Fatalf("got %s", d)
	}
	// Garbage is invalid (""), never a guessed prefix: a corrupt
	// timestamp must fail or count invalid downstream, not land on a date.
	if d := localDate("not-a-date"); d != "" {
		t.Fatalf("got %s", d)
	}
	if d := localDate("2026-11-27 oops"); d != "" {
		t.Fatalf("got %s", d)
	}
	// Naive timestamps read as UTC: 08:00 naive = 13:30 IST same date.
	if d := localDate("2026-11-27T08:00:00"); d != "2026-11-27" {
		t.Fatalf("got %s", d)
	}
}

func TestMinutesBetween(t *testing.T) {
	m, ok := minutesBetween("2026-09-20T08:00:00+05:30", "2026-09-20T08:30:00+05:30")
	if !ok || m != 30 {
		t.Fatalf("got %d %v", m, ok)
	}
	if _, ok := minutesBetween("bogus", "2026-09-20T08:30:00+05:30"); ok {
		t.Fatal("expected failure")
	}
	if _, ok := minutesBetween("2026-09-20T08:30:00+05:30", "2026-09-20T08:00:00+05:30"); ok {
		t.Fatal("expected failure on reversed interval, not a 1-minute workout")
	}
	// Sub-minute intervals are invalid, not rounded up: sync never invents
	// a 1-minute workout from seconds of data.
	if _, ok := minutesBetween("2026-09-20T08:00:00Z", "2026-09-20T08:00:30Z"); ok {
		t.Fatal("expected sub-minute failure")
	}
}

func TestListTasksGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401 without touching MongoDB.
	req := httptest.NewRequest(http.MethodGet, "/api/tasks?state=open", nil)
	w := httptest.NewRecorder()
	listTasks(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", w.Code)
	}
	// Wrong method → 405 without touching MongoDB.
	req = httptest.NewRequest(http.MethodPost, "/api/tasks", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	listTasks(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post: got %d", w.Code)
	}
}

func TestChangesSinceGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401 without touching MongoDB.
	req := httptest.NewRequest(http.MethodGet, "/api/tasks/changes?since=3", nil)
	w := httptest.NewRecorder()
	changesSince(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", w.Code)
	}
	// Wrong method → 405 without touching MongoDB.
	req = httptest.NewRequest(http.MethodPost, "/api/tasks/changes", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	changesSince(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post: got %d", w.Code)
	}
}

// The changes route must resolve as its own path, not as a task id: /api/tasks/
// is the catch-all, and a registration that lost to it would answer "unknown
// task 'changes'" instead of the revision (#178).
func TestChangesRouteRegistration(t *testing.T) {
	mux := http.NewServeMux()
	registerTasks(mux)
	t.Setenv("PASSWORD", "test-secret-12345678")
	// Authenticated + wrong method reaches the handler, and the handler's own
	// 405 — not the id path's — proves which one the mux picked.
	req := httptest.NewRequest(http.MethodPost, "/api/tasks/changes", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("changes route not resolved: got %d (%s)", w.Code, w.Body.String())
	}
	// The trailing-slash variant must reach the same handler, not the task-id
	// catch-all (which would 422 "unknown task 'changes'").
	req = httptest.NewRequest(http.MethodPost, "/api/tasks/changes/", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("changes/ route not resolved: got %d (%s)", w.Code, w.Body.String())
	}
	// Anything deeper is not the marker: the subtree registration must not
	// turn /api/tasks/changes/anything into a marker answer.
	req = httptest.NewRequest(http.MethodGet, "/api/tasks/changes/anything", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("changes/anything: got %d (%s), want 404", w.Code, w.Body.String())
	}
}

func TestTaskItemGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401 without touching MongoDB.
	for _, target := range []string{"/api/tasks/abc", "/api/tasks/abc/complete", "/api/tasks"} {
		req := httptest.NewRequest(http.MethodPost, target, nil)
		w := httptest.NewRecorder()
		if strings.Contains(target, "/abc") {
			taskItem(w, req)
		} else {
			tasksRoot(w, req)
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s missing token: got %d", target, w.Code)
		}
	}
	// Unknown action → 404 without touching MongoDB.
	req := httptest.NewRequest(http.MethodPost, "/api/tasks/abc/frobnicate", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	taskItem(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown action: got %d", w.Code)
	}
	// Wrong method on a known action → 405 without touching MongoDB.
	req = httptest.NewRequest(http.MethodGet, "/api/tasks/abc/complete", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	taskItem(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("get on complete: got %d", w.Code)
	}
	// Invalid JSON body → 422 without touching MongoDB.
	req = httptest.NewRequest(http.MethodPost, "/api/tasks", strings.NewReader("{oops"))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	tasksRoot(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad json: got %d", w.Code)
	}
}

func TestTaskFieldValidation(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	post := func(target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w := httptest.NewRecorder()
		if strings.HasPrefix(target, "/api/tasks/") {
			taskItem(w, req)
		} else {
			tasksRoot(w, req)
		}
		return w
	}
	// Mistyped / fractional values fail before any MongoDB touch.
	for _, body := range []string{
		`{"name":"x","estimated_minutes":"lots"}`,
		`{"name":"x","estimated_minutes":1.5}`,
		`{"name":"x","estimated_minutes":-3}`,
		`{"name":"x","description":42}`,
		`{"name":"x","due_date":20260926}`,
		`{"name":"x","parallelable":"yes"}`,
		`{"name":"x","parallelable":1}`,
		`{"name":"x"}`,
		`{"name":"x","description":"d","due_date":"2026-10-05","due_time":"08:00","estimated_minutes":30}`,
		`{"name":"x","description":"","due_date":"2026-10-05","due_time":"08:00","estimated_minutes":30,"parallelable":false}`,
		`{"name":"x","description":"d","due_date":"  ","due_time":"08:00","estimated_minutes":30,"parallelable":false}`,
	} {
		if w := post("/api/tasks", body); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d (%s)", body, w.Code, w.Body.String())
		}
	}
	// Trailing slash with no id behaves like the collection root: GET is
	// auth-gated (tested) and would list; POST create validates first.
	if w := post("/api/tasks/", `{"estimated_minutes":"lots"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("trailing slash create: got %d", w.Code)
	}
	// PATCH validation also runs before any MongoDB touch.
	req := httptest.NewRequest(http.MethodPatch, "/api/tasks/abc", strings.NewReader(`{"estimated_minutes":2.5}`))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	taskItem(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("patch fractional: got %d (%s)", w.Code, w.Body.String())
	}
}

func TestProjectItemGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401 without touching MongoDB.
	for _, target := range []string{"/api/projects/abc", "/api/projects"} {
		req := httptest.NewRequest(http.MethodPost, target, nil)
		w := httptest.NewRecorder()
		if strings.Contains(target, "/abc") {
			projectItem(w, req)
		} else {
			projectsRoot(w, req)
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s missing token: got %d", target, w.Code)
		}
	}
	// Unknown sub-path → 404 without touching MongoDB.
	req := httptest.NewRequest(http.MethodPost, "/api/projects/abc/frobnicate", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	projectItem(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown sub-path: got %d", w.Code)
	}
	// Wrong method on the id → 405 without touching MongoDB.
	req = httptest.NewRequest(http.MethodPost, "/api/projects/abc", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	projectItem(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("post on id: got %d", w.Code)
	}
	// Invalid JSON body → 422 without touching MongoDB.
	req = httptest.NewRequest(http.MethodPost, "/api/projects", strings.NewReader("{oops"))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	projectsRoot(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad json: got %d", w.Code)
	}
}

func TestProjectFieldValidation(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	post := func(target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w := httptest.NewRecorder()
		if strings.HasPrefix(target, "/api/projects/") {
			projectItem(w, req)
		} else {
			projectsRoot(w, req)
		}
		return w
	}
	// Mistyped values fail before any MongoDB touch.
	for _, body := range []string{
		`{"name":"x","status":42}`,
		`{"name":"x","note":42}`,
		`{"name":"x","snoozeAt":42}`,
		`{"name":42}`,
	} {
		if w := post("/api/projects", body); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d (%s)", body, w.Code, w.Body.String())
		}
	}
}

// Sync answers POST only: a wrong method names the route with Allow,
// like the neighbouring handlers — and auth runs first, like every
// other authed verb in this binary.
func TestSyncMethodGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	req := httptest.NewRequest(http.MethodGet, "/api/health/sync", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	sync(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("get: got %d (%s), want 405", w.Code, w.Body.String())
	}
	if allow := w.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow: got %q, want POST", allow)
	}
	if body := w.Body.String(); !strings.Contains(body, "/api/health/sync accepts POST") {
		t.Fatalf("405 must name the route, got %s", body)
	}
}

// Sync client errors stay scrubbed + bounded, never raw driver/text:
// the decode error echoes client bytes and the store errors carry
// topology internals, while the app renders `detail` as-is.
func TestSyncInvalidJSONScrubbed(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	req := httptest.NewRequest(http.MethodPost, "/api/health/sync", strings.NewReader("{oops"))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	sync(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad json: got %d (%s)", w.Code, w.Body.String())
	}
	if body := w.Body.String(); !strings.Contains(body, "invalid JSON") {
		t.Fatalf("422 must name invalid JSON, got %s", body)
	}
}

// A 422 still reports what was countable: timestamp skips are tallied
// before validation fails, so the payload debugger sees invalid counts
// instead of just a detail string. Needs MongoDB; skipped without it.
func TestSync422CarriesSkipCounts(t *testing.T) {
	if os.Getenv("MONGODB_URI") == "" {
		t.Skip("MONGODB_URI not set")
	}
	t.Setenv("MONGODB_DB", "healthapi_sync_test")
	t.Setenv("PASSWORD", "test-secret-12345678")
	body := `{"device":"test","syncedAtIso":"2026-11-27T10:00:00Z",` +
		`"steps":-5,` +
		`"sleep":[{"startIso":"2026-11-26T22:00:00Z","endIso":"not-a-date","totalMinutes":400},` +
		`{"startIso":"bogus","endIso":"2026-11-26T07:00:00Z","totalMinutes":60}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/health/sync", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	sync(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad scalars: got %d (%s), want 422", w.Code, w.Body.String())
	}
	// Bad end (unparseable) + bad start (unparseable) both count; the
	// negative steps 422 the batch.
	for _, want := range []string{`"sessions_invalid":2`, `"workouts_invalid":0`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("422 must carry skip counts, got %s", w.Body.String())
		}
	}
}

func TestSyncBatchCapCarriesCounts(t *testing.T) {
	if os.Getenv("MONGODB_URI") == "" {
		t.Skip("MONGODB_URI not set")
	}
	t.Setenv("MONGODB_DB", "healthapi_sync_test")
	t.Setenv("PASSWORD", "test-secret-12345678")
	var sessions []string
	for i := 0; i < 101; i++ {
		sessions = append(sessions, fmt.Sprintf(`{"startIso":"2026-11-26T22:00:00Z","endIso":"2026-11-27T06:00:00Z","totalMinutes":%d}`, 400+i))
	}
	body := `{"device":"test","syncedAtIso":"2026-11-27T10:00:00Z","sleep":[` + strings.Join(sessions, ",") + `]}`
	req := httptest.NewRequest(http.MethodPost, "/api/health/sync", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w := httptest.NewRecorder()
	sync(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("oversize batch: got %d (%s), want 422", w.Code, w.Body.String())
	}
	for _, want := range []string{`"sessions_over_cap":101`, `"sessions_invalid":0`, `"workouts_over_cap":0`, `"workouts_invalid":0`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("batch-cap 422 must carry over-cap counts, got %s", w.Body.String())
		}
	}
	// Both sides over cap: one 422 names both, not just the first.
	var workouts []string
	for i := 0; i < 101; i++ {
		workouts = append(workouts, fmt.Sprintf(`{"startIso":"2026-11-26T10:00:00Z","endIso":"2026-11-26T10:30:00Z","title":"r%d"}`, i))
	}
	bodyBoth := `{"device":"test","syncedAtIso":"2026-11-27T10:00:00Z","sleep":[` + strings.Join(sessions, ",") +
		`],"workouts":[` + strings.Join(workouts, ",") + `]}`
	req = httptest.NewRequest(http.MethodPost, "/api/health/sync", strings.NewReader(bodyBoth))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	sync(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("oversize batch: got %d (%s), want 422", w.Code, w.Body.String())
	}
	for _, want := range []string{`"sessions_over_cap":101`, `"workouts_over_cap":101`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("both-sides batch-cap 422 must name both sides, got %s", w.Body.String())
		}
	}
}

// #519 reorder: collection-shaped verb, guarded before any MongoDB touch.
func TestProjectReorderGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401.
	req := httptest.NewRequest(http.MethodPost, "/api/projects/reorder", strings.NewReader(`{"status":"Todo"}`))
	w := httptest.NewRecorder()
	reorderProjects(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", w.Code)
	}
	// Wrong method names the route with Allow, after auth.
	req = httptest.NewRequest(http.MethodGet, "/api/projects/reorder", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	reorderProjects(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("get: got %d (%s), want 405", w.Code, w.Body.String())
	}
	if allow := w.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow: got %q, want POST", allow)
	}
	if body := w.Body.String(); !strings.Contains(body, "/api/projects/reorder accepts POST") {
		t.Fatalf("405 must name the route, got %s", body)
	}
	// Malformed bodies fail before the store opens.
	for _, body := range []string{
		`{oops`,
		`{"ids":[]}`,
		`{"status":"  ","ids":[]}`,
		`{"status":42,"ids":[]}`,
		`{"status":"Todo"}`,
		`{"status":"Todo","ids":"abc"}`,
		`{"status":"Todo","ids":[1]}`,
	} {
		req = httptest.NewRequest(http.MethodPost, "/api/projects/reorder", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w = httptest.NewRecorder()
		reorderProjects(w, req)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d (%s)", body, w.Code, w.Body.String())
		}
	}
	// The exact route wins over the /api/projects/ item handler, which
	// would answer 404 for this path.
	mux := http.NewServeMux()
	registerProjects(mux)
	req = httptest.NewRequest(http.MethodPost, "/api/projects/reorder", strings.NewReader(`{"status":"Todo"}`))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reorder route: got %d (%s)", w.Code, w.Body.String())
	}
	// The trailing-slash form must hit the same handler, not the item
	// handler (which would treat "reorder" as a project id).
	req = httptest.NewRequest(http.MethodPost, "/api/projects/reorder/", strings.NewReader(`{"status":"Todo"}`))
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reorder trailing slash: got %d (%s)", w.Code, w.Body.String())
	}
}

// #527 move: single-row verb, guarded before any MongoDB touch.
func TestProjectMoveGuard(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	// No token → 401.
	req := httptest.NewRequest(http.MethodPost, "/api/projects/move", strings.NewReader(`{"status":"Todo","id":"a","before":"b"}`))
	w := httptest.NewRecorder()
	moveProjects(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: got %d", w.Code)
	}
	// Wrong method names the route with Allow, after auth.
	req = httptest.NewRequest(http.MethodGet, "/api/projects/move", nil)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	w = httptest.NewRecorder()
	moveProjects(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("get: got %d (%s), want 405", w.Code, w.Body.String())
	}
	if allow := w.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow: got %q, want POST", allow)
	}
	if body := w.Body.String(); !strings.Contains(body, "/api/projects/move accepts POST") {
		t.Fatalf("405 must name the route, got %s", body)
	}
	// Malformed bodies and anchor/shape errors fail before the store opens.
	for _, body := range []string{
		`{oops`,
		`{"status":"Todo","id":"a"}`,
		`{"status":"Todo","before":"b"}`,
		`{"status":"  ","id":"a","before":"b"}`,
		`{"status":"Todo","id":"  ","before":"b"}`,
		`{"status":"Todo","id":"a","before":"b","after":"c"}`,
		`{"status":"Todo","id":"a","before":" "}`,
	} {
		req = httptest.NewRequest(http.MethodPost, "/api/projects/move", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w = httptest.NewRecorder()
		moveProjects(w, req)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: got %d (%s)", body, w.Code, w.Body.String())
		}
	}
	// The exact route wins over the /api/projects/ item handler, and the
	// trailing-slash form hits the same handler.
	mux := http.NewServeMux()
	registerProjects(mux)
	for _, target := range []string{"/api/projects/move", "/api/projects/move/"} {
		req = httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"status":"Todo","id":"a"}`))
		req.Header.Set("Authorization", "Bearer test-secret-12345678")
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("move route %s: got %d (%s)", target, w.Code, w.Body.String())
		}
	}
}

// loopbackAddr reserves a loopback port and returns it for a test server to
// bind. The close-then-rebind window is microseconds on loopback; the
// dial-poll below fails loudly instead of hanging if the port is stolen.
func loopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("release loopback port: %v", err)
	}
	return addr
}

// waitServing polls until something answers on addr or the timeout hits —
// cancelling before the listener exists would prove nothing about the drain.
func waitServing(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never came up on %s: %v", addr, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Cancelling the context drains a serving server and reports nil (#644):
// the container log carries "shutdown complete" instead of a silent kill.
func TestServeShutdownOnCancel(t *testing.T) {
	addr := loopbackAddr(t)
	srv := &http.Server{
		Addr:    addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, 5*time.Second) }()
	waitServing(t, addr)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown: got %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown: serve did not return")
	}
	// Drained means closed: new connections are refused.
	if conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		conn.Close()
		t.Fatalf("server still accepting on %s after shutdown", addr)
	}
}

// A listener that can never bind fails fast with the bind error (#644),
// not with a shutdown-shaped nil.
func TestServeReturnsListenError(t *testing.T) {
	srv := &http.Server{
		Addr:    "127.0.0.1:99999",
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
	}
	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), srv, 50*time.Millisecond) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("bad listen addr: got nil, want bind error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("bad listen addr: serve did not return")
	}
}

// An in-flight request outliving the drain deadline fails the shutdown
// (#644): the caller sees the deadline instead of hanging, and a second
// signal (the main-loop escape hatch) is never needed for this path.
func TestServeShutdownTimeout(t *testing.T) {
	addr := loopbackAddr(t)
	entered := make(chan struct{})
	srv := &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			// Block until the test's Close below tears the conn down —
			// Shutdown's deadline must fire first.
			<-r.Context().Done()
		}),
	}
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, 100*time.Millisecond) }()
	waitServing(t, addr)
	// One live request, then cancel: Shutdown waits for it past the
	// 100ms deadline and must report that instead of nil.
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("wedged drain: got nil, want deadline error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("wedged drain: serve did not return")
	}
}
