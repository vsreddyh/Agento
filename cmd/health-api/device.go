package main

// Device control: the app's "Wake up device" section calls these authed
// endpoints; this service forwards them to the wol-relay container with the
// shared WOL_TOKEN. The app therefore keeps its one credential (PASSWORD) and
// never learns the relay token.
//
// The relay owns the queues and the laptop heartbeat. This file is only auth
// and translation: GET /status passes through verbatim (including the optional
// agent-reported reason a sleep was refused, #711), POST /wake and /sleep queue
// a command, and a relay that is down or unconfigured is a 502/503, never a
// misleading 200.

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	wolRelayDefaultURL = "http://wol-relay:8000"
	wolRequestTimeout  = 8 * time.Second
)

// errWolUnconfigured means WOL_TOKEN is empty, so the relay would reject the
// server's own call. It is distinct from "relay down" so the app gets an
// actionable 503 rather than a generic gateway error.
var errWolUnconfigured = errors.New("wake relay not configured")

func registerDevice(mux *http.ServeMux) {
	mux.HandleFunc("/api/device", deviceStatus)
	mux.HandleFunc("/api/device/wake", deviceWake)
	mux.HandleFunc("/api/device/sleep", deviceSleep)
}

func wolRelayURL() string {
	if v := strings.TrimSpace(os.Getenv("WOL_RELAY_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return wolRelayDefaultURL
}

// wolRelayCall performs one relay request and returns its status and body. A
// transport failure is an error, never a fabricated success.
func wolRelayCall(method, path string) (int, []byte, error) {
	token := strings.TrimSpace(os.Getenv("WOL_TOKEN"))
	if token == "" {
		return 0, nil, errWolUnconfigured
	}
	req, err := http.NewRequest(method, wolRelayURL()+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Wol-Token", token)
	client := &http.Client{Timeout: wolRequestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func writeDeviceErr(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func deviceStatus(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, map[string]string{"detail": detail})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeDeviceErr(w, http.StatusMethodNotAllowed, "/api/device accepts GET")
		return
	}
	code, body, err := wolRelayCall(http.MethodGet, "/status")
	if errors.Is(err, errWolUnconfigured) {
		writeDeviceErr(w, http.StatusServiceUnavailable, "wake relay not configured (WOL_TOKEN)")
		return
	}
	if err != nil {
		writeDeviceErr(w, http.StatusBadGateway, "wake relay unreachable")
		return
	}
	if code != http.StatusOK {
		writeDeviceErr(w, http.StatusBadGateway, "wake relay answered HTTP "+strconv.Itoa(code))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// deviceCommand queues one relay action. Both verbs share the same mapping so
// a new command cannot implement a different failure contract.
func deviceCommand(w http.ResponseWriter, r *http.Request, path, action string) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, map[string]string{"detail": detail})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeDeviceErr(w, http.StatusMethodNotAllowed, r.URL.Path+" accepts POST")
		return
	}
	code, _, err := wolRelayCall(http.MethodPost, path)
	if errors.Is(err, errWolUnconfigured) {
		writeDeviceErr(w, http.StatusServiceUnavailable, "wake relay not configured (WOL_TOKEN)")
		return
	}
	if err != nil {
		writeDeviceErr(w, http.StatusBadGateway, "wake relay unreachable")
		return
	}
	switch code {
	case http.StatusAccepted:
		writeJSON(w, http.StatusAccepted, map[string]string{"queued": action})
	case http.StatusTooManyRequests:
		writeDeviceErr(w, http.StatusTooManyRequests, "already queued a moment ago; retry shortly")
	case http.StatusUnauthorized:
		writeDeviceErr(w, http.StatusBadGateway, "wake relay rejected the server token")
	default:
		writeDeviceErr(w, http.StatusBadGateway, "wake relay answered HTTP "+strconv.Itoa(code))
	}
}

func deviceWake(w http.ResponseWriter, r *http.Request) {
	deviceCommand(w, r, "/wake", "wake")
}

func deviceSleep(w http.ResponseWriter, r *http.Request) {
	deviceCommand(w, r, "/sleep", "sleep")
}
