// Command wol-relay is a token-authenticated one-slot queue between a phone
// and an ESP32 that sits on a home LAN behind CGNAT.
//
// The ESP32 cannot accept an inbound connection, so it polls this relay. The
// phone POSTs /wake from anywhere; the relay holds a single pending flag and
// hands it to exactly one /poll, after which the ESP32 sends the Wake-on-LAN
// magic packet on its own LAN. Nothing else lives here: no storage, no Mongo,
// no state that survives a restart — a lost flag costs one lost wake.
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
)

// relay is the whole state: one token, one pending flag, one cooldown stamp.
// Every field is small enough that a mutex beats anything cleverer.
type relay struct {
	token string

	mu        sync.Mutex
	pendingAt time.Time // zero: nothing queued
	lastWake  time.Time // zero: no wake accepted yet

	// now is time.Now in production and a stub in tests; the expiry and
	// cooldown rules are time-based, so they need a clock they can move.
	now func() time.Time
}

func newRelay(token string) *relay {
	return &relay{token: token, now: time.Now}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	// nosniff on every body: nothing here is HTML, and a browser should never
	// get to guess otherwise at a token-authenticated endpoint.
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

func (r *relay) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", r.health)
	mux.HandleFunc("/wake", r.wake)
	mux.HandleFunc("/poll", r.poll)
	// Anything else is a 404 with a JSON body, so a mistyped client sees the
	// same shape it gets from every other path instead of Go's text/plain
	// "404 page not found".
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	})
	return mux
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
	// Long-poll is opt-in; without ?wait= a poll is a single check, which is
	// what a test or a manual probe wants.
	deadline := r.now().Add(waitFor(req))
	for {
		if r.claim() {
			log.Printf("wake delivered to %s", req.RemoteAddr)
			writeJSON(w, http.StatusOK, map[string]string{"action": "wake"})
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
		time.Sleep(left)
	}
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
