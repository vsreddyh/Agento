package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef"

// fakeClock drives the expiry and cooldown rules from a test instead of from
// the wall clock, so the 90s / 2s boundaries are exercised in microseconds.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newFakeRelay(c *fakeClock) *relay       { r := newRelay(testToken); r.now = c.now; return r }
func newTestRelay() (*relay, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
	return newFakeRelay(c), c
}

func do(h http.Handler, method, target, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("X-Wol-Token", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestHealth(t *testing.T) {
	r, _ := newTestRelay()
	w := do(r.routes(), http.MethodGet, "/health", "")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("got %s", w.Body.String())
	}
}

func TestWakeRejectsBadToken(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	for _, token := range []string{"", "wrong"} {
		w := do(h, http.MethodPost, "/wake", token)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("token %q: got %d, want 401", token, w.Code)
		}
	}
	// The poll side is the same credential: a wrong token must not be able to
	// consume somebody else's queued wake.
	if w := do(h, http.MethodGet, "/poll", "wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("poll: got %d, want 401", w.Code)
	}
}

func TestWakeThenPollDeliversOnce(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()

	w := do(h, http.MethodPost, "/wake", testToken)
	if w.Code != http.StatusAccepted {
		t.Fatalf("wake: got %d, want 202", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"queued":true`) {
		t.Fatalf("wake body: %s", w.Body.String())
	}

	w = do(h, http.MethodGet, "/poll", testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("poll: got %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"action":"wake"`) {
		t.Fatalf("poll body: %s", w.Body.String())
	}

	// Exactly once: the flag is spent, so the next poll is an empty 204.
	w = do(h, http.MethodGet, "/poll", testToken)
	if w.Code != http.StatusNoContent {
		t.Fatalf("second poll: got %d, want 204", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("second poll body: %q, want empty", w.Body.String())
	}
}

func TestWakeAcceptsQueryToken(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	w := do(h, http.MethodPost, "/wake?token="+testToken, "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("got %d, want 202", w.Code)
	}
}

func TestWakeRequiresPost(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		w := do(h, method, "/wake", testToken)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /wake: got %d, want 405", method, w.Code)
		}
		if allow := w.Header().Get("Allow"); allow != "POST" {
			t.Fatalf("%s /wake Allow: got %q, want POST", method, allow)
		}
	}
	// A queued wake must not be spendable by a POST either.
	if w := do(h, http.MethodPost, "/poll", testToken); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /poll: got %d, want 405", w.Code)
	}
	if w := do(h, http.MethodGet, "/poll", testToken); w.Code != http.StatusNoContent {
		t.Fatalf("nothing was queued, got %d, want 204", w.Code)
	}
}

func TestWakeRateLimited(t *testing.T) {
	r, clock := newTestRelay()
	h := r.routes()

	if w := do(h, http.MethodPost, "/wake", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("first wake: got %d, want 202", w.Code)
	}
	w := do(h, http.MethodPost, "/wake", testToken)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate second wake: got %d, want 429", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"error":"rate_limited"`) {
		t.Fatalf("body: %s", w.Body.String())
	}
	// The rejected wake must not have refreshed the cooldown: after the window
	// the next one is accepted again.
	clock.advance(wakeCooldown)
	if w := do(h, http.MethodPost, "/wake", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("wake after cooldown: got %d, want 202", w.Code)
	}
}

func TestPendingExpires(t *testing.T) {
	r, clock := newTestRelay()
	h := r.routes()

	if w := do(h, http.MethodPost, "/wake", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("wake: got %d, want 202", w.Code)
	}
	clock.advance(pendingTTL + time.Second)
	// A stale wake is dropped, not delivered: waking the LAN two minutes after
	// the phone asked is worse than dropping it.
	if w := do(h, http.MethodGet, "/poll", testToken); w.Code != http.StatusNoContent {
		t.Fatalf("stale poll: got %d, want 204", w.Code)
	}
}

// A long-poll waiting on the flag has to notice a wake that lands while it is
// held open, and return it to that poll rather than to the next one.
func TestPollLongWaitReturnsWhenQueued(t *testing.T) {
	r := newRelay(testToken)
	h := r.routes()

	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		got <- do(h, http.MethodGet, "/poll?wait=5", testToken)
	}()
	time.Sleep(150 * time.Millisecond)

	if w := do(h, http.MethodPost, "/wake", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("wake: got %d, want 202", w.Code)
	}

	select {
	case w := <-got:
		if w.Code != http.StatusOK {
			t.Fatalf("long poll: got %d, want 200", w.Code)
		}
		if !strings.Contains(w.Body.String(), `"action":"wake"`) {
			t.Fatalf("long poll body: %s", w.Body.String())
		}
	case <-time.After(4 * time.Second):
		t.Fatal("long poll did not return after a wake was queued")
	}
}

func TestWaitForClamps(t *testing.T) {
	cases := []struct {
		query string
		want  time.Duration
	}{
		{"", 0},
		{"?wait=0", 0},
		{"?wait=-3", 0},
		{"?wait=abc", 0},
		{"?wait=1", time.Second},
		{"?wait=99", maxWait},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "/poll"+c.query, nil)
		if got := waitFor(req); got != c.want {
			t.Fatalf("%q: got %v, want %v", c.query, got, c.want)
		}
	}
}

func TestUnknownPathIs404(t *testing.T) {
	r, _ := newTestRelay()
	w := do(r.routes(), http.MethodGet, "/nope", testToken)
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404", w.Code)
	}
}

func TestStatusTracksHeartbeat(t *testing.T) {
	r, c := newTestRelay()
	h := r.routes()
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("before heartbeat: got %s, want active=false", w.Body.String())
	}
	if w := do(h, http.MethodPost, "/heartbeat", testToken); w.Code != http.StatusOK {
		t.Fatalf("heartbeat: got %d, want 200", w.Code)
	}
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("after heartbeat: got %s, want active=true", w.Body.String())
	}
	c.advance(activeWindow + time.Second)
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("after expiry: got %s, want active=false", w.Body.String())
	}
}

func TestSleepDeliveryMarksAsleepWithinGrace(t *testing.T) {
	r, c := newTestRelay()
	h := r.routes()
	if w := do(h, http.MethodPost, "/heartbeat", testToken); w.Code != http.StatusOK {
		t.Fatalf("heartbeat: got %d", w.Code)
	}
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("before sleep: got %s", w.Body.String())
	}
	if w := do(h, http.MethodPost, "/sleep", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("sleep: got %d", w.Code)
	}
	w := do(h, http.MethodGet, "/agent/poll", testToken)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"action":"sleep"`) {
		t.Fatalf("agent poll: got %d %s", w.Code, w.Body.String())
	}
	// A brief grace lets a preflight refusal beat the asleep claim; well
	// before the 60s heartbeat window and the app's 5s poll.
	c.advance(sleepGrace - time.Second)
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("within grace: got %s, want active=true", w.Body.String())
	}
	c.advance(time.Second)
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("after grace: got %s, want active=false", w.Body.String())
	}
	c.advance(time.Second)
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("within activeWindow: got %s, want active=false", w.Body.String())
	}
	// A suspend refused by a sleep inhibitor self-heals on the next heartbeat.
	if w := do(h, http.MethodPost, "/heartbeat", testToken); w.Code != http.StatusOK {
		t.Fatalf("recovery beat: got %d", w.Code)
	}
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("after recovery: got %s, want active=true", w.Body.String())
	}
	// The window still covers an agent that disappears without a sleep command.
	c.advance(activeWindow + time.Second)
	if w := do(h, http.MethodGet, "/status", testToken); !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("after expiry: got %s, want active=false", w.Body.String())
	}
}

func TestHeartbeatReasonReportedAndCleared(t *testing.T) {
	r, c := newTestRelay()
	h := r.routes()
	heartbeat := func(reason string) {
		t.Helper()
		body := ""
		if reason != "" {
			body = url.Values{"reason": {reason}}.Encode()
		}
		req := httptest.NewRequest(http.MethodPost, "/heartbeat", strings.NewReader(body))
		req.Header.Set("X-Wol-Token", testToken)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("heartbeat %q: got %d %s", reason, w.Code, w.Body.String())
		}
	}
	const noNic = "no wired adapter attached"
	heartbeat(noNic)
	w := do(h, http.MethodGet, "/status", testToken)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"active":true`) ||
		!strings.Contains(w.Body.String(), `"reason":"`+noNic+`"`) {
		t.Fatalf("with reason: got %s", w.Body.String())
	}
	// Delivering a sleep clears the stale reason and marks the laptop asleep.
	if w := do(h, http.MethodPost, "/sleep", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("sleep: got %d", w.Code)
	}
	if w := do(h, http.MethodGet, "/agent/poll", testToken); w.Code != http.StatusOK {
		t.Fatalf("agent poll: got %d", w.Code)
	}
	c.advance(sleepGrace)
	w = do(h, http.MethodGet, "/status", testToken)
	if !strings.Contains(w.Body.String(), `"active":false`) || strings.Contains(w.Body.String(), `"reason"`) {
		t.Fatalf("after sleep delivery: got %s", w.Body.String())
	}
	// Preflight refusal reports the reason and restores active=true.
	heartbeat(noNic)
	w = do(h, http.MethodGet, "/status", testToken)
	if !strings.Contains(w.Body.String(), `"active":true`) || !strings.Contains(w.Body.String(), `"reason":"`+noNic+`"`) {
		t.Fatalf("after refusal: got %s", w.Body.String())
	}
	// A plain heartbeat clears it.
	heartbeat("")
	w = do(h, http.MethodGet, "/status", testToken)
	if strings.Contains(w.Body.String(), `"reason"`) {
		t.Fatalf("reason survived plain beat: %s", w.Body.String())
	}
	// ?reason= also works for a manual probe, and oversized notes are capped.
	w = do(h, http.MethodPost, "/heartbeat?reason="+url.QueryEscape(strings.Repeat("x", maxReasonBytes+50)), testToken)
	if w.Code != http.StatusOK {
		t.Fatalf("query reason: got %d", w.Code)
	}
	w = do(h, http.MethodGet, "/status", testToken)
	if !strings.Contains(w.Body.String(), `"`+strings.Repeat("x", maxReasonBytes)+`"`) ||
		strings.Contains(w.Body.String(), strings.Repeat("x", maxReasonBytes+1)) {
		t.Fatalf("reason not capped: %s", w.Body.String())
	}
	// A reason must not outlive the heartbeat window as active=false.
	c.advance(activeWindow + time.Second)
	w = do(h, http.MethodGet, "/status", testToken)
	if !strings.Contains(w.Body.String(), `"active":false`) || strings.Contains(w.Body.String(), `"reason"`) {
		t.Fatalf("after window expiry: got %s", w.Body.String())
	}
}

// A preflight refusal reported during sleepGrace must win over the asleep
// marker: the app must never see active=false for a refused sleep (#724 review).
func TestPreflightRefusalBeatsSleepGrace(t *testing.T) {
	r, c := newTestRelay()
	h := r.routes()
	if w := do(h, http.MethodPost, "/heartbeat", testToken); w.Code != http.StatusOK {
		t.Fatalf("heartbeat: got %d", w.Code)
	}
	if w := do(h, http.MethodPost, "/sleep", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("sleep: got %d", w.Code)
	}
	if w := do(h, http.MethodGet, "/agent/poll", testToken); w.Code != http.StatusOK {
		t.Fatalf("agent poll: got %d", w.Code)
	}
	const reason = "no wired adapter attached"
	body := url.Values{"reason": {reason}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/heartbeat", strings.NewReader(body))
	req.Header.Set("X-Wol-Token", testToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("refusal beat: got %d", w.Code)
	}
	c.advance(sleepGrace + time.Second)
	w = do(h, http.MethodGet, "/status", testToken)
	if !strings.Contains(w.Body.String(), `"active":true`) || !strings.Contains(w.Body.String(), `"reason":"`+reason+`"`) {
		t.Fatalf("after refusal: got %s, want active=true with reason", w.Body.String())
	}
}

func TestSleepQueueIsSeparateFromWake(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	if w := do(h, http.MethodPost, "/sleep", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("sleep: got %d, want 202", w.Code)
	}
	// The ESP32's queue must not see or consume the sleep.
	if w := do(h, http.MethodGet, "/poll", testToken); w.Code != http.StatusNoContent {
		t.Fatalf("esp32 poll: got %d, want 204", w.Code)
	}
	// The agent takes it exactly once.
	w := do(h, http.MethodGet, "/agent/poll", testToken)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sleep"`) {
		t.Fatalf("agent poll: got %d %s, want 200 sleep", w.Code, w.Body.String())
	}
	if w := do(h, http.MethodGet, "/agent/poll", testToken); w.Code != http.StatusNoContent {
		t.Fatalf("agent poll twice: got %d, want 204", w.Code)
	}
}

func TestWakeQueueIsNotDeliveredToAgent(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	if w := do(h, http.MethodPost, "/wake", testToken); w.Code != http.StatusAccepted {
		t.Fatalf("wake: got %d, want 202", w.Code)
	}
	if w := do(h, http.MethodGet, "/agent/poll", testToken); w.Code != http.StatusNoContent {
		t.Fatalf("agent poll: got %d, want 204", w.Code)
	}
	if w := do(h, http.MethodGet, "/poll", testToken); w.Code != http.StatusOK {
		t.Fatalf("esp32 poll: got %d, want 200", w.Code)
	}
}

func TestAgentEndpointsRequireToken(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/heartbeat"},
		{http.MethodGet, "/status"},
		{http.MethodPost, "/sleep"},
		{http.MethodGet, "/agent/poll"},
	} {
		if w := do(h, tc.method, tc.path, "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: got %d, want 401", tc.method, tc.path, w.Code)
		}
	}
}

func TestRootServesWakePage(t *testing.T) {
	r, _ := newTestRelay()
	h := r.routes()
	w := do(h, http.MethodGet, "/", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /: got %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content-type %q, want text/html", ct)
	}
	if !strings.Contains(w.Body.String(), "Wake laptop") {
		t.Fatalf("page body missing title: %q", w.Body.String())
	}
	// The page must never embed the token: it arrives via the fragment or
	// localStorage, so a cached or logged copy of the HTML is worthless.
	if strings.Contains(w.Body.String(), testToken) {
		t.Fatal("wake page leaked the relay token")
	}
	if w := do(h, http.MethodPost, "/", ""); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /: got %d, want 405", w.Code)
	}
}
