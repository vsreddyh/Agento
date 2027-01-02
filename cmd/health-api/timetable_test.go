package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"agento/internal/mongo"
)

func TestTimetableCRUD(t *testing.T) {
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	const dbName = "timetable_api_test"
	t.Setenv("MONGODB_URI", uri)
	t.Setenv("MONGODB_DB", dbName)
	t.Setenv("PASSWORD", "pw")
	timetableStoreMu.Lock()
	timetableCache = nil
	timetableStoreMu.Unlock()
	defer func() {
		timetableStoreMu.Lock()
		timetableCache = nil
		timetableStoreMu.Unlock()
	}()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	if err := c.Database(dbName).Drop(context.Background()); err != nil {
		t.Fatalf("drop test db: %v", err)
	}
	mux := http.NewServeMux()
	registerTimetable(mux)
	call := func(method, target, body string, withAuth bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if withAuth {
			req.Header.Set("Authorization", "Bearer pw")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	createBody := `{"name":"Nails","description":"Trim your nails","speak_name":"trim your nails",` +
		`"due_time":"10:00","estimated_minutes":15,"repeat_every":1,"repeat_unit":"weeks","start_date":"2026-12-19"}`
	// Auth and method gates.
	if w := call(http.MethodPost, "/api/timetable", createBody, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodDelete, "/api/timetable", createBody, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE collection: %d %s", w.Code, w.Body.String())
	}
	// Bad bodies are 422, not silent zero values.
	for _, body := range []string{
		`{}`,
		`{"name":"x","due_time":"10:00","repeat_every":1,"repeat_unit":"days","start_date":"2026-12-19","estimated_minutes":2.5}`,
		`{"name":"x","due_time":"10:00","repeat_days":"sat","start_date":"2026-12-19"}`,
		`{"name":"x","due_time":"10:00","repeat_days":["sat"],"start_date":"2026-12-20"}`,
		`{"name":"x","due_time":"10:00","repeat_rule":"3rd Friday","start_date":"2026-12-19"}`,
		`{"name":"x","due_time":"10:00","repeat_every":1,"repeat_unit":"weeks","repeat_rule":"3rd Friday","start_date":"2026-12-19"}`,
	} {
		if w := call(http.MethodPost, "/api/timetable", body, true); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("bad create %s: got %d %s", body, w.Code, w.Body.String())
		}
	}

	w := call(http.MethodPost, "/api/timetable", createBody, true)
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Entry map[string]any `json:"entry"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("create body: %v (%s)", err, w.Body.String())
	}
	id, _ := out.Entry["id"].(string)
	if id == "" || out.Entry["name"] != "Nails" || out.Entry["next_materialization"] == nil {
		t.Fatalf("create entry: %v", out.Entry)
	}
	// Saving an entry must not create today's task.
	var taskCount int64
	taskCount, err = c.Database(dbName).Collection("tasks").CountDocuments(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("create materialized %d tasks immediately", taskCount)
	}

	w = call(http.MethodGet, "/api/timetable/"+id, "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Nails"`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "/api/timetable", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"count":1`) || !strings.Contains(w.Body.String(), `"next_materialization"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	// Pagination: total is the real collection count, and every entry is
	// reachable via next_offset in next-materialization order.
	for _, body := range []string{
		`{"name":"Earlier","due_time":"07:00","repeat_every":1,"repeat_unit":"days","start_date":"2026-12-19"}`,
		`{"name":"Later","due_time":"11:00","repeat_every":1,"repeat_unit":"days","start_date":"2026-12-26"}`,
	} {
		if w := call(http.MethodPost, "/api/timetable", body, true); w.Code != http.StatusOK {
			t.Fatalf("create paging entry: %d %s", w.Code, w.Body.String())
		}
	}
	w = call(http.MethodGet, "/api/timetable?limit=2", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"count":2`) ||
		!strings.Contains(w.Body.String(), `"total":3`) || !strings.Contains(w.Body.String(), `"truncated":true`) ||
		!strings.Contains(w.Body.String(), `"next_offset":2`) {
		t.Fatalf("page 1: %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "/api/timetable?limit=2&offset=2", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"count":1`) ||
		!strings.Contains(w.Body.String(), `"total":3`) || !strings.Contains(w.Body.String(), `"truncated":false`) ||
		!strings.Contains(w.Body.String(), `"next_offset":null`) {
		t.Fatalf("page 2: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/timetable?offset=-1", "", true); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("negative offset: got %d %s", w.Code, w.Body.String())
	}
	// limit clamps to 500; a huge offset must not overflow end or emit a
	// negative next_offset.
	w = call(http.MethodGet, "/api/timetable?limit=501", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":3`) {
		t.Fatalf("clamped limit: %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodGet, "/api/timetable?offset=9223372036854775807&limit=100", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"count":0`) ||
		!strings.Contains(w.Body.String(), `"truncated":false`) || !strings.Contains(w.Body.String(), `"next_offset":null`) {
		t.Fatalf("huge offset: %d %s", w.Code, w.Body.String())
	}
	// PATCH is a full replacement: edit time and repeat rule, keep schedule.
	edit := `{"name":"Nails","due_time":"11:00","estimated_minutes":15,` +
		`"repeat_every":1,"repeat_unit":"weeks","start_date":"2026-12-19"}`
	w = call(http.MethodPatch, "/api/timetable/"+id, edit, true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"due_time":"11:00"`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodPost, "/api/timetable/"+id+"/complete", "", true); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown item path: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/timetable/000000000000000000000000", "", true); w.Code != http.StatusNotFound {
		t.Fatalf("missing id: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodDelete, "/api/timetable/"+id, "", true); w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/timetable/"+id, "", true); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d %s", w.Code, w.Body.String())
	}
}

func TestTimetableSelectedDaysAndTimestampShape(t *testing.T) {
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	const dbName = "timetable_api_test"
	t.Setenv("MONGODB_URI", uri)
	t.Setenv("MONGODB_DB", dbName)
	t.Setenv("PASSWORD", "pw")
	timetableStoreMu.Lock()
	timetableCache = nil
	timetableStoreMu.Unlock()
	defer func() {
		timetableStoreMu.Lock()
		timetableCache = nil
		timetableStoreMu.Unlock()
	}()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	if err := c.Database(dbName).Drop(context.Background()); err != nil {
		t.Fatalf("drop test db: %v", err)
	}
	mux := http.NewServeMux()
	registerTimetable(mux)
	call := func(method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer pw")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	check := func(label string, w *httptest.ResponseRecorder) string {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", label, w.Code, w.Body.String())
		}
		var out struct {
			Entry map[string]any `json:"entry"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s body: %v (%s)", label, err, w.Body.String())
		}
		e := out.Entry
		if e["next_materialization"] == nil || e["next_materialization"] == "" {
			t.Fatalf("%s missing next_materialization: %v", label, e)
		}
		for _, k := range []string{"createdAt", "updatedAt"} {
			s, ok := e[k].(string)
			if !ok || s == "" {
				t.Fatalf("%s %s is not an RFC3339 string: %v", label, k, e[k])
			}
			if _, err := time.Parse(time.RFC3339, s); err != nil {
				t.Fatalf("%s %s not RFC3339: %q %v", label, k, s, err)
			}
		}
		id, _ := e["id"].(string)
		return id
	}

	create := `{"name":"Nails","due_time":"10:00","repeat_days":["sat"],"start_date":"2026-12-19"}`
	id := check("create", call(http.MethodPost, "/api/timetable", create))
	check("get", call(http.MethodGet, "/api/timetable/"+id, ""))
	edit := `{"name":"Nails","due_time":"11:00","repeat_days":["sat"],"start_date":"2026-12-19"}`
	check("patch", call(http.MethodPatch, "/api/timetable/"+id, edit))
	var listed struct {
		Entries []map[string]any `json:"entries"`
	}
	if w := call(http.MethodGet, "/api/timetable", ""); w.Code != http.StatusOK ||
		json.Unmarshal(w.Body.Bytes(), &listed) != nil || len(listed.Entries) != 1 ||
		listed.Entries[0]["next_materialization"] == nil {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
}
