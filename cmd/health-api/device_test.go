package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testWolToken = "0123456789abcdef0123456789abcdef"

// deviceCall runs one device handler with the app credential already set.
func deviceCall(t *testing.T, handler http.HandlerFunc, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler(w, req)
	return w
}

// fakeRelay answers every request with status/code and records the last call,
// so one helper covers status, wake and sleep without a per-test server.
func fakeRelay(t *testing.T, code int, body string, gotMethod, gotPath *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotMethod != nil {
			*gotMethod = r.Method
		}
		if gotPath != nil {
			*gotPath = r.URL.Path
		}
		if r.Header.Get("X-Wol-Token") != testWolToken {
			t.Errorf("relay saw token %q", r.Header.Get("X-Wol-Token"))
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDeviceStatusProxiesRelay(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	var method, path string
	srv := fakeRelay(t, http.StatusOK, `{"active":true,"lastSeen":"2026-12-10T00:00:00Z"}`, &method, &path)
	t.Setenv("WOL_RELAY_URL", srv.URL)

	w := deviceCall(t, deviceStatus, http.MethodGet, "/api/device", "pw")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200: %s", w.Code, w.Body.String())
	}
	if method != http.MethodGet || path != "/status" {
		t.Fatalf("relay saw %s %s, want GET /status", method, path)
	}
	if !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestDeviceStatusPassesThroughReason(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	body := `{"active":true,"lastSeen":"2026-12-20T11:54:46Z","reason":"no wired adapter attached"}`
	srv := fakeRelay(t, http.StatusOK, body, nil, nil)
	t.Setenv("WOL_RELAY_URL", srv.URL)

	w := deviceCall(t, deviceStatus, http.MethodGet, "/api/device", "pw")
	if w.Code != http.StatusOK || w.Body.String() != body {
		t.Fatalf("got %d %q, want reason passed through", w.Code, w.Body.String())
	}
}

func TestDeviceWakeQueues(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	var method, path string
	srv := fakeRelay(t, http.StatusAccepted, `{"queued":true}`, &method, &path)
	t.Setenv("WOL_RELAY_URL", srv.URL)

	w := deviceCall(t, deviceWake, http.MethodPost, "/api/device/wake", "pw")
	if w.Code != http.StatusAccepted {
		t.Fatalf("got %d, want 202: %s", w.Code, w.Body.String())
	}
	if method != http.MethodPost || path != "/wake" {
		t.Fatalf("relay saw %s %s, want POST /wake", method, path)
	}
	if !strings.Contains(w.Body.String(), `"queued":"wake"`) {
		t.Fatalf("body %s", w.Body.String())
	}
}

func TestDeviceSleepRateLimitedIs429(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	srv := fakeRelay(t, http.StatusTooManyRequests, `{"error":"rate_limited"}`, nil, nil)
	t.Setenv("WOL_RELAY_URL", srv.URL)

	w := deviceCall(t, deviceSleep, http.MethodPost, "/api/device/sleep", "pw")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("got %d, want 429", w.Code)
	}
}

func TestDeviceUnconfiguredIs503(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", "")
	w := deviceCall(t, deviceStatus, http.MethodGet, "/api/device", "pw")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", w.Code)
	}
}

func TestDeviceRelayDownIs502(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	// A port nothing listens on: the call fails before any response.
	t.Setenv("WOL_RELAY_URL", "http://127.0.0.1:1")
	w := deviceCall(t, deviceWake, http.MethodPost, "/api/device/wake", "pw")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502", w.Code)
	}
}

func TestDeviceRequiresAppPassword(t *testing.T) {
	t.Setenv("PASSWORD", "pw")
	t.Setenv("WOL_TOKEN", testWolToken)
	for _, tc := range []struct {
		handler http.HandlerFunc
		method  string
		path    string
	}{
		{deviceStatus, http.MethodGet, "/api/device"},
		{deviceWake, http.MethodPost, "/api/device/wake"},
		{deviceSleep, http.MethodPost, "/api/device/sleep"},
	} {
		if w := deviceCall(t, tc.handler, tc.method, tc.path, ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: got %d, want 401", tc.path, w.Code)
		}
		if w := deviceCall(t, tc.handler, tc.method, tc.path, "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s wrong token: got %d, want 401", tc.path, w.Code)
		}
	}
}
