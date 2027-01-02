// Command wol-relay is a token-authenticated one-slot queue between a phone
// and an ESP32 that sits on a home LAN behind CGNAT.
//
// The ESP32 cannot accept an inbound connection, so it polls this relay. The
// phone POSTs /wake from anywhere; the relay holds a single pending flag and
// hands it to exactly one /poll, after which the ESP32 sends the Wake-on-LAN
// magic packet on its own LAN. Nothing else lives here: no storage, no Mongo,
// no state that survives a restart — a lost flag costs one lost wake.
//
// "/" serves a single-button HTML page so a phone can trigger a wake without
// any app; the token comes from the URL fragment or localStorage and is sent
// as a header, never as a query parameter.
//
// It also carries the laptop agent's half: POST /heartbeat records that the
// laptop is awake, GET /status reports whether it is, and POST /sleep plus
// GET /agent/poll deliver a suspend. The ESP32 and the laptop agent have
// separate queues, so neither can consume the other's command.
//
// Env: WOL_TOKEN (required), WOL_LISTEN (default ":8000").
package main

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// pendingTTL is how long a queued wake stays claimable. A poll that finds
	// a flag older than this discards it rather than waking the house hours
	// after the phone asked.
	pendingTTL = 90 * time.Second
	// wakeCooldown is the rate limit: at most one accepted wake per window, so
	// a retry loop on the phone cannot turn into a magic-packet storm.
	wakeCooldown = 2 * time.Second
	// pollInterval is how often a long-poll re-checks the flag.
	pollInterval = 250 * time.Millisecond
	// maxWait caps ?wait=SECONDS so a client cannot pin a handler open.
	maxWait = 25 * time.Second
	// activeWindow is the fallback for an agent that disappears without a
	// sleep command: a laptop heartbeat keeps it "active" this long. When a
	// sleep is actually delivered to /agent/poll, the relay marks it asleep
	// after sleepGrace instead of waiting out the window (#711).
	activeWindow = 60 * time.Second
	// sleepGrace gives the agent a moment to report a preflight refusal (no
	// wired WoL adapter) after receiving sleep, so the app never sees a false
	// "asleep" for a sleep that did not happen. Well inside the app's 5s poll.
	sleepGrace = 3 * time.Second
	// maxReasonBytes caps the agent's status note, which the app renders.
	maxReasonBytes = 200
)

// relay is the whole state: one token, one pending flag, one cooldown stamp,
// and the laptop's reported status. Every field is small enough that a mutex
// beats anything cleverer.
type relay struct {
	token string

	mu         sync.Mutex
	pendingAt  time.Time // zero: no wake queued
	lastWake   time.Time // zero: no wake accepted yet
	sleepAt    time.Time // zero: no sleep queued
	lastSleep  time.Time // zero: no sleep accepted yet
	lastSeen   time.Time // zero: the laptop agent has never checked in
	sleepingAt time.Time // set when sleep is handed to the agent, cleared by a heartbeat
	reason     string    // agent-reported reason a sleep was refused (empty: none)

	// now is time.Now in production and a stub in tests; the expiry and
	// cooldown rules are time-based, so they need a clock they can move.
	now func() time.Time
}

func newRelay(token string) *relay {
	return &relay{token: token, now: time.Now}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	// nosniff on every JSON body: none of writeJSON's responses is HTML, and a
	// browser should never get to guess otherwise at a token-authenticated
	// endpoint. The wake page sets its own type explicitly in root().
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A wake is consumed once; a cached reply would fake a second one.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// tokenOK accepts the token from the X-Wol-Token header (the phone and the
// ESP32 both send it there) or from ?token=, which makes a bare curl or a
// browser tab usable while debugging. Comparison is constant-time: the token
// is the only credential this binary has.
func (r *relay) tokenOK(req *http.Request) bool {
	got := req.Header.Get("X-Wol-Token")
	if got == "" {
		got = req.URL.Query().Get("token")
	}
	if got == "" || r.token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(r.token)) == 1
}

// claim takes the pending flag if there is a live one. Callers hold it open
// for exactly one response.
func (r *relay) claim() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingAt.IsZero() || r.now().Sub(r.pendingAt) > pendingTTL {
		r.pendingAt = time.Time{}
		return false
	}
	r.pendingAt = time.Time{}
	return true
}

// queue stores a wake unless the cooldown says one was accepted moments ago.
func (r *relay) queue() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if !r.lastWake.IsZero() && now.Sub(r.lastWake) < wakeCooldown {
		return false
	}
	r.lastWake = now
	r.pendingAt = now
	return true
}

// heartbeat records that the laptop agent is awake and reachable, along with
// an optional reason why a sleep was refused. It clears the asleep marker, so
// a suspend refused by a sleep inhibitor self-heals on the next beat (#711).
// It is the only source of the "active" state the app's Sleep/Wake button keys
// off.
func (r *relay) heartbeat(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastSeen = r.now()
	r.sleepingAt = time.Time{}
	r.reason = cleanReason(reason)
}

// cleanReason bounds and sanitizes the agent's status note before it reaches
// the app, where it is rendered as a hint line.
func cleanReason(raw string) string {
	var b strings.Builder
	for _, c := range strings.TrimSpace(raw) {
		if c < 0x20 || c == 0x7F {
			continue
		}
		if b.Len() >= maxReasonBytes {
			break
		}
		b.WriteRune(c)
	}
	return strings.TrimSpace(b.String())
}

// snapshot reads the whole status under one lock so /status never pairs a
// stale active=false with a freshly reported reason (or vice versa). A sleep
// delivered to the agent marks it asleep after sleepGrace; before that a
// heartbeat with a refusal reason still wins. A heartbeat within activeWindow
// otherwise keeps it active, and an expired window clears any old reason.
func (r *relay) snapshot() (active bool, seen time.Time, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	asleep := !r.sleepingAt.IsZero() && now.Sub(r.sleepingAt) >= sleepGrace
	active = !asleep && !r.lastSeen.IsZero() && now.Sub(r.lastSeen) <= activeWindow
	if !r.lastSeen.IsZero() && now.Sub(r.lastSeen) > activeWindow {
		// A refusal reason must never outlive the agent's heartbeat window:
		// /status should not pair active=false with an old reason.
		r.reason = ""
	}
	return active, r.lastSeen, r.reason
}

// claimSleep takes the queued sleep if there is a live one, mirroring claim,
// and stamps the asleep grace period as soon as the command is handed to the
// agent — the kernel may suspend within a second, so the 60s heartbeat window
// must not keep telling the app the laptop is still active (#711).
func (r *relay) claimSleep() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sleepAt.IsZero() || r.now().Sub(r.sleepAt) > pendingTTL {
		r.sleepAt = time.Time{}
		return false
	}
	r.sleepAt = time.Time{}
	r.sleepingAt = r.now()
	r.reason = ""
	return true
}

// queueSleep stores a sleep unless one was accepted moments ago. The cooldown
// is shared with wake only in spirit: a separate stamp, same 2s window, so a
// double tap cannot suspend twice or race a wake.
func (r *relay) queueSleep() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if !r.lastSleep.IsZero() && now.Sub(r.lastSleep) < wakeCooldown {
		return false
	}
	r.lastSleep = now
	r.sleepAt = now
	return true
}

func (r *relay) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", r.health)
	mux.HandleFunc("/wake", r.wake)
	mux.HandleFunc("/poll", r.poll)
	mux.HandleFunc("/heartbeat", r.heartbeatHandler)
	mux.HandleFunc("/status", r.status)
	mux.HandleFunc("/sleep", r.sleep)
	mux.HandleFunc("/agent/poll", r.agentPoll)
	// "/" is the wake button (root), and any other unmatched path stays a JSON
	// 404, so a mistyped client sees the same shape it gets from every other
	// path instead of Go's text/plain "404 page not found".
	mux.HandleFunc("/", r.root)
	return mux
}

// root serves the only page this binary has: a one-button wake UI for a phone.
// It is the reason the phone does not need a shortcut app or a POST-capable
// browser extension — a bookmark to /#TOKEN and one tap is the whole flow.
//
// The token never reaches the server in a URL: the page reads it from the
// fragment (which browsers do not send) or localStorage, and sends it as
// X-Wol-Token. That keeps it out of nginx/podman access logs, unlike ?token=.
func (r *relay) root(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path != "/" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(wakePage))
}

func (r *relay) health(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (r *relay) wake(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !r.queue() {
		log.Printf("wake rate limited from %s", req.RemoteAddr)
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
		return
	}
	log.Printf("wake queued from %s", req.RemoteAddr)
	writeJSON(w, http.StatusAccepted, map[string]bool{"queued": true})
}

func (r *relay) poll(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	r.longPoll(w, req, r.claim, actionWake)
}

// agentPoll is the laptop agent's queue. It is separate from the ESP32's
// because the two consumers must never steal each other's command: a wake
// claimed by the laptop would do nothing, and a sleep claimed by the ESP32
// would be lost.
func (r *relay) agentPoll(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	r.longPoll(w, req, r.claimSleep, actionSleep)
}

const (
	actionWake  = "wake"
	actionSleep = "sleep"
)

// longPoll holds the request until claim reports an item, ?wait= expires, or
// the deadline passes. Shared by the ESP32 and the laptop agent so the two
// queues cannot drift in their waiting behaviour.
func (r *relay) longPoll(w http.ResponseWriter, req *http.Request, claim func() bool, action string) {
	// Long-poll is opt-in; without ?wait= a poll is a single check, which is
	// what a test or a manual probe wants.
	deadline := r.now().Add(waitFor(req))
	for {
		if claim() {
			log.Printf("%s delivered to %s", action, req.RemoteAddr)
			writeJSON(w, http.StatusOK, map[string]string{"action": action})
			return
		}
		left := deadline.Sub(r.now())
		if left <= 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if left > pollInterval {
			left = pollInterval
		}
		// Return as soon as the client goes away. A phone on a dead radio or a
		// proxy that gave up must not keep a handler goroutine for the whole
		// window just so it can write to a closed connection.
		t := time.NewTimer(left)
		select {
		case <-req.Context().Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// heartbeatHandler records an agent beat. It is deliberately not a long-poll:
// the agent calls it right after each poll returns, so one request per cycle
// keeps the status fresh without a second loop.
func (r *relay) heartbeatHandler(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	// The agent reports a refusal reason in the POST body (or ?reason= for a
	// manual probe); an absent/empty reason clears the previous one.
	_ = req.ParseForm()
	reason := req.PostFormValue("reason")
	if reason == "" {
		reason = req.URL.Query().Get("reason")
	}
	r.heartbeat(reason)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// status is what the app reads to choose between "Wake up", "Sleep", and a
// refused-sleep reason.
func (r *relay) status(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	active, seen, reason := r.snapshot()
	out := map[string]any{"active": active}
	if !seen.IsZero() {
		out["lastSeen"] = seen.UTC().Format(time.RFC3339)
	}
	if reason != "" {
		out["reason"] = reason
	}
	writeJSON(w, http.StatusOK, out)
}

// sleep queues a suspend for the laptop agent, the counterpart of wake.
func (r *relay) sleep(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !r.tokenOK(req) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !r.queueSleep() {
		log.Printf("sleep rate limited from %s", req.RemoteAddr)
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
		return
	}
	log.Printf("sleep queued from %s", req.RemoteAddr)
	writeJSON(w, http.StatusAccepted, map[string]bool{"queued": true})
}

// waitFor reads ?wait=SECONDS, clamped to [0, maxWait]. A missing, negative or
// unparsable value means "do not wait" rather than an error: the ESP32's poll
// should degrade to a short one, not break.
func waitFor(req *http.Request) time.Duration {
	raw := req.URL.Query().Get("wait")
	if raw == "" {
		return 0
	}
	secs, err := strconv.Atoi(raw)
	if err != nil || secs <= 0 {
		return 0
	}
	wait := time.Duration(secs) * time.Second
	if wait > maxWait {
		wait = maxWait
	}
	return wait
}

// wakePage is inline (no assets, no template) because the whole UI is one
// button and the binary stays a single static file. It talks to "wake" and
// "poll" relative to its own directory, so the same page works behind the
// /wol/ proxy prefix and on the bare :8090 container port.
const wakePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Wake laptop</title>
<style>
  :root{color-scheme:dark}
  body{font:16px system-ui,sans-serif;margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#111;color:#eee}
  main{width:min(92vw,22rem);text-align:center}
  h1{font-size:1.2rem;font-weight:600;margin:0 0 1.2rem}
  button{font:inherit;font-weight:600;width:100%;padding:1.1rem;border:0;border-radius:.8rem;background:#2f7cf6;color:#fff}
  button:disabled{opacity:.5}
  input{font:inherit;width:100%;box-sizing:border-box;padding:.8rem;border-radius:.6rem;border:1px solid #555;background:#1b1b1b;color:#eee;margin-bottom:.8rem}
  p{min-height:1.4em;color:#9ab;font-size:.9rem;margin:1rem 0 0}
  .hint{color:#889;text-align:left;margin:0 0 .8rem}
</style>
</head>
<body>
<main>
  <h1>Wake laptop</h1>
  <div id="setup" hidden>
    <input id="tok" type="password" placeholder="Relay token" autocomplete="off">
    <p class="hint">Paste the WOL_TOKEN, or open this page with #TOKEN on the end.</p>
  </div>
  <button id="go">Wake</button>
  <p id="msg"></p>
</main>
<script>
(function () {
  var KEY = "wolToken";
  var msg = document.getElementById("msg");
  var setup = document.getElementById("setup");
  var tok = document.getElementById("tok");
  var go = document.getElementById("go");

  function fromFragment() {
    var h = location.hash.replace(/^#/, "");
    if (!h) return "";
    try { localStorage.setItem(KEY, h); } catch (e) {}
    history.replaceState(null, "", location.pathname + location.search);
    return h;
  }
  function stored() { try { return localStorage.getItem(KEY) || ""; } catch (e) { return ""; } }
  function save(t) { try { localStorage.setItem(KEY, t); } catch (e) {} }

  var token = fromFragment() || stored();
  if (!token) { setup.hidden = false; tok.focus(); }

  go.addEventListener("click", function () {
    if (!token) {
      token = tok.value.trim();
      if (!token) { msg.textContent = "Enter the token first."; return; }
      save(token);
    }
    go.disabled = true;
    msg.textContent = "Sending…";
    fetch("wake", { method: "POST", headers: { "X-Wol-Token": token } })
      .then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (b) { return { s: r.status, b: b }; });
      })
      .then(function (x) {
        if (x.s === 202) msg.textContent = "Queued. The ESP32 wakes the laptop within a few seconds.";
        else if (x.s === 429) msg.textContent = "Already queued a moment ago — wait a second and retry.";
        else if (x.s === 401) { msg.textContent = "Token rejected."; token = ""; try { localStorage.removeItem(KEY); } catch (e) {} setup.hidden = false; }
        else msg.textContent = "Relay said " + x.s + ".";
      })
      .catch(function () { msg.textContent = "Network error — relay unreachable."; })
      .then(function () { go.disabled = false; });
  });
})();
</script>
</body>
</html>
`

func main() {
	token := os.Getenv("WOL_TOKEN")
	if token == "" {
		log.Fatal("WOL_TOKEN is not set")
	}
	listen := os.Getenv("WOL_LISTEN")
	if listen == "" {
		listen = ":8000"
	}

	srv := &http.Server{
		Addr:    listen,
		Handler: newRelay(token).routes(),
		// A long-poll is bounded at maxWait, so these are generous but real:
		// they cap a stalled client instead of letting it hold a socket.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("wol-relay listening on %s", listen)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
