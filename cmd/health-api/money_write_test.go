package main

// DB-free paths of the money write routes (#632): auth, method dispatch,
// JSON shape and field validation fail before any store is opened, so these
// hold without MONGODB_URI. Live round-trips go through a real store below.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"agento/internal/money"
	"agento/internal/mongo"
)

// futureISTDay is comfortably after today in IST (+2, so an IST midnight tick
// mid-test cannot turn it into today): the future-date tests stay valid
// without a literal date that goes stale.
func futureISTDay() string {
	return time.Now().In(money.IST).AddDate(0, 0, 2).Format("2006-01-02")
}

func moneyWriteMux() *http.ServeMux {
	mux := http.NewServeMux()
	registerMoneyWrites(mux)
	return mux
}

func moneyCall(t *testing.T, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("PASSWORD", "test-secret-12345678")
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	req.Header.Set("Authorization", "Bearer test-secret-12345678")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	moneyWriteMux().ServeHTTP(w, req)
	return w
}

func TestMoneyWritesRequireAuth(t *testing.T) {
	t.Setenv("PASSWORD", "test-secret-12345678")
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodPost, "/api/money/transactions", `{"amount_paise":100,"type":"expense","account":"Cash"}`},
		{http.MethodPatch, "/api/money/transactions/abc", `{"note":"x"}`},
		{http.MethodDelete, "/api/money/transactions/abc", ""},
		{http.MethodDelete, "/api/money/transactions/abc?dry_run=maybe", ""},
		{http.MethodPost, "/api/money/transactions/abc", ""},
		{http.MethodGet, "/api/money/accounts", ""},
		{http.MethodPost, "/api/money/accounts", `{"name":"Cash"}`},
		{http.MethodPatch, "/api/money/accounts/abc", `{"name":"x"}`},
		{http.MethodPost, "/api/money/accounts/abc/archive", ""},
		{http.MethodPost, "/api/money/accounts/abc/unarchive", ""},
		{http.MethodGet, "/api/money/categories", ""},
		{http.MethodPost, "/api/money/categories", `{"name":"x"}`},
		{http.MethodPatch, "/api/money/categories", `{"name":"x","new_name":"y"}`},
		{http.MethodPost, "/api/money/transactions/abc123abc123abc123abc123/restore", ""},
		{http.MethodDelete, "/api/money/categories?name=x", ""},
		{http.MethodGet, "/api/money/budgets", ""},
		{http.MethodPost, "/api/money/budgets", `{"category":"x","month":"2026-01","monthly_limit_paise":100}`},
		{http.MethodPatch, "/api/money/budgets/abc", `{"monthly_limit_paise":100}`},
		{http.MethodDelete, "/api/money/budgets/abc", ""},
		{http.MethodGet, "/api/money/budget-status?start=2026-01-01&end=2026-01-31", ""},
	} {
		var rdr io.Reader
		if tc.body != "" {
			rdr = strings.NewReader(tc.body)
		}
		req := httptest.NewRequest(tc.method, tc.target, rdr)
		w := httptest.NewRecorder()
		moneyWriteMux().ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: got %d, want 401", tc.method, tc.target, w.Code)
		}
	}
}

func TestMoneyWritesRejectMethod(t *testing.T) {
	for _, tc := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/api/money/transactions", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/money/accounts/abc", http.StatusNotFound},
		{http.MethodDelete, "/api/money/accounts", http.StatusMethodNotAllowed},
	} {
		if w := moneyCall(t, tc.method, tc.target, ""); w.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.target, w.Code, tc.want)
		}
	}
}

// Live round-trip through the HTTP handlers against a real store: log,
// edit, delete, accounts, categories and budgets. Skips without MONGODB_URI
// like the read-path DB test above.
func TestMoneyWritesRoundTrip(t *testing.T) {
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	const dbName = "money_api_writes_test"
	t.Setenv("MONGODB_URI", uri)
	t.Setenv("MONGODB_DB", dbName)
	t.Setenv("PASSWORD", "test-secret-12345678")
	moneyStoreMu.Lock()
	moneyCache = nil
	moneyStoreMu.Unlock()
	defer func() {
		moneyStoreMu.Lock()
		moneyCache = nil
		moneyStoreMu.Unlock()
	}()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	if err := c.Database(dbName).Drop(context.Background()); err != nil {
		t.Fatalf("drop test db: %v", err)
	}
	call := func(method, target, body string) (int, map[string]any) {
		t.Helper()
		w := moneyCall(t, method, target, body)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: decode: %v (%s)", method, target, err, w.Body.String())
		}
		return w.Code, out
	}

	// Accounts: create, then id is used for everything below. A negative
	// seed stores (MCP create_account rule); an unknown `type` key from an
	// older client is ignored (never read), not rejected (#662).
	code, cash := call(http.MethodPost, "/api/money/accounts",
		`{"name":"writes-test-cash"}`)
	if code != http.StatusOK {
		t.Fatalf("create default account: got %d (%v)", code, cash)
	}
	code, acct := call(http.MethodPost, "/api/money/accounts",
		`{"name":"writes-test","type":"bank","balance_paise":-500}`)
	if code != http.StatusOK || acct["account"] == nil {
		t.Fatalf("create account: got %d (%v)", code, acct)
	}
	aid, _ := acct["account"].(map[string]any)["id"].(string)
	if aid == "" {
		t.Fatalf("create account: no id in %v", acct)
	}
	if _, ok := acct["account"].(map[string]any)["type"]; ok {
		t.Fatalf("create account echoed a type: %v", acct)
	}
	// A type-only edit is an empty edit like any other: 422, no store touch.
	code, empty := call(http.MethodPatch, "/api/money/accounts/"+aid, `{"type":"card"}`)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("type-only edit: got %d (%v), want 422", code, empty)
	}

	// Log: defaults date to today, echoes the normalized row.
	// Echo carries the normalized row, like the MCP verb; padded input
	// stores trimmed and echoes trimmed.
	code, logged := call(http.MethodPost, "/api/money/transactions",
		`{"amount_paise":250,"type":"expense","category":"groceries","account":"writes-test","note":"http","date":" 2026-03-04 "}`)
	if code != http.StatusOK || logged["created"] != true {
		t.Fatalf("log: got %d (%v)", code, logged)
	}
	if logged["category"] != "groceries" || logged["account"] != "writes-test" || logged["date"] != "2026-03-04" {
		t.Fatalf("log echo: want normalized category/account/date, got %v", logged)
	}
	tid, _ := logged["id"].(string)
	if tid == "" {
		t.Fatalf("log: no id in %v", logged)
	}
	// Idempotent replay: same key + same payload is a no-op for the same id.
	code, replay := call(http.MethodPost, "/api/money/transactions",
		`{"amount_paise":250,"type":"expense","category":"groceries","account":"writes-test","note":"http","idempotency_key":"write-test-key"}`)
	if code != http.StatusOK || replay["created"] != true {
		t.Fatalf("log keyed: got %d (%v)", code, replay)
	}
	kid, _ := replay["id"].(string)
	code, replay2 := call(http.MethodPost, "/api/money/transactions",
		`{"amount_paise":250,"type":"expense","category":"groceries","account":"writes-test","note":"http","idempotency_key":"write-test-key"}`)
	if code != http.StatusOK || replay2["created"] != false || replay2["id"] != kid {
		t.Fatalf("log replay: got %d (%v), want same id %v uncreated", code, replay2, kid)
	}

	// Edit: change the note; empty edit is rejected without touching the row.
	code, edited := call(http.MethodPatch, "/api/money/transactions/"+tid, `{"note":"edited"}`)
	if code != http.StatusOK || edited["changed"] != true {
		t.Fatalf("edit: got %d (%v)", code, edited)
	}
	if _, ok := edited["transaction"]; !ok {
		t.Fatalf("edit: no readback row in %v", edited)
	}
	if code, _ := call(http.MethodPatch, "/api/money/transactions/"+tid, `{}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("empty edit: got %d, want 422", code)
	}
	// Type is immutable on edit (#679): echoing the stored type (as the
	// shipped app does) stays valid, a differing type is 422 with the rule
	// named, matching the MCP verb.
	code, echoed := call(http.MethodPatch, "/api/money/transactions/"+tid,
		`{"type":" EXPENSE ","note":"echoed"}`)
	if code != http.StatusOK || echoed["changed"] != true {
		t.Fatalf("same-type echo edit: got %d (%v)", code, echoed)
	}
	w := moneyCall(t, http.MethodPatch, "/api/money/transactions/"+tid, `{"type":"income"}`)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "edit_transaction type cannot be changed") {
		t.Fatalf("type-change edit: got %d %s", w.Code, w.Body.String())
	}

	// Delete then double-delete: the second names the already-deleted row.
	// Delete dry-runs by default (reports, deletes nothing); live delete,
	// restore, live delete again, then a second live delete fails.
	code, drydel := call(http.MethodDelete, "/api/money/transactions/"+tid, "")
	if code != http.StatusOK || drydel["dry_run"] != true || drydel["would_delete"] != float64(1) {
		t.Fatalf("delete dry run: got %d (%v)", code, drydel)
	}
	if rows, _ := drydel["transactions"].([]any); len(rows) != 1 {
		t.Fatalf("delete dry run: want 1 echoed row, got %v", drydel)
	}
	code, restored := call(http.MethodPost, "/api/money/transactions/"+kid+"/restore", "")
	if code == http.StatusOK {
		t.Fatalf("restore live row: got %d, want 422 (%v)", code, restored)
	}
	code, deleted := call(http.MethodDelete, "/api/money/transactions/"+tid+"?dry_run=false", "")
	if code != http.StatusOK || deleted["dry_run"] != false || deleted["deleted"] != float64(1) {
		t.Fatalf("delete: got %d (%v)", code, deleted)
	}
	code, restored = call(http.MethodPost, "/api/money/transactions/"+tid+"/restore", "")
	if code != http.StatusOK || restored["id"] != tid {
		t.Fatalf("restore: got %d (%v)", code, restored)
	}
	code, deleted = call(http.MethodDelete, "/api/money/transactions/"+tid+"?dry_run=false", "")
	if code != http.StatusOK || deleted["deleted"] != float64(1) {
		t.Fatalf("re-delete: got %d (%v)", code, deleted)
	}
	if code, body := call(http.MethodDelete, "/api/money/transactions/"+tid+"?dry_run=false", ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("double delete: got %d, want 422 (%v)", code, body)
	}

	// Categories: create, rename (rows move), dry-run delete, live delete.
	if code, body := call(http.MethodPost, "/api/money/categories", `{"name":"httpcat"}`); code != http.StatusOK {
		t.Fatalf("create category: got %d (%v)", code, body)
	}
	code, renamed := call(http.MethodPatch, "/api/money/categories", `{"name":"httpcat","new_name":"httpcat2"}`)
	if code != http.StatusOK || renamed["category"] != "httpcat2" {
		t.Fatalf("rename category: got %d (%v)", code, renamed)
	}
	code, dry := call(http.MethodDelete, "/api/money/categories?name=httpcat2", "")
	if code != http.StatusOK || dry["dry_run"] != true {
		t.Fatalf("delete category dry run: got %d (%v)", code, dry)
	}
	code, live := call(http.MethodDelete, "/api/money/categories?name=httpcat2&dry_run=false", "")
	if code != http.StatusOK || live["deleted"] != float64(1) {
		t.Fatalf("delete category: got %d (%v)", code, live)
	}

	// Budgets: create, list, update, dry-run delete, budget-status.
	code, created := call(http.MethodPost, "/api/money/budgets",
		`{"category":"groceries","month":"2026-01","monthly_limit_paise":10000}`)
	if code != http.StatusOK {
		t.Fatalf("create budget: got %d (%v)", code, created)
	}
	// Store order (category → month → limit) matches the MCP verbs: an
	// unknown category reports before a bad month, and a bad month before
	// a bad limit — verbatim MCP text in each case.
	for _, tc := range []struct{ name, body, want string }{
		{"unknown category", `{"category":"nope","month":"2026-01","monthly_limit_paise":100}`, "does not exist"},
		{"bad month", `{"category":"groceries","month":"2026-13","monthly_limit_paise":100}`, "must be a real YYYY-MM month"},
		{"zero limit", `{"category":"groceries","month":"2026-01","monthly_limit_paise":0}`, "must be > 0"},
	} {
		c, b := call(http.MethodPost, "/api/money/budgets", tc.body)
		d, _ := b["detail"].(string)
		if c != http.StatusUnprocessableEntity || !strings.Contains(d, tc.want) {
			t.Fatalf("create budget %s: got %d %v, want 422 containing %q", tc.name, c, b, tc.want)
		}
	}
	bid, _ := created["id"].(string)
	code, listed := call(http.MethodGet, "/api/money/budgets?month_from=2026-01&month_to=2026-01", "")
	if code != http.StatusOK {
		t.Fatalf("list budgets: got %d (%v)", code, listed)
	}
	found := false
	for _, r := range listed["rows"].([]any) {
		if m, _ := r.(map[string]any); m["id"] == bid {
			found = true
		}
	}
	if !found {
		t.Fatalf("list budgets: created row missing in %v", listed)
	}
	code, updated := call(http.MethodPatch, "/api/money/budgets/"+bid, `{"monthly_limit_paise":20000}`)
	if code != http.StatusOK {
		t.Fatalf("update budget: got %d (%v)", code, updated)
	}
	// Update with a missing limit zeroes it, which the store rejects with
	// the MCP verb's exact text.
	code, ubad := call(http.MethodPatch, "/api/money/budgets/"+bid, `{}`)
	if d, _ := ubad["detail"].(string); code != http.StatusUnprocessableEntity ||
		!strings.Contains(d, "update_budget monthly_limit_paise must be > 0") {
		t.Fatalf("update budget empty: got %d %v", code, ubad)
	}
	if updated["monthly_limit_paise"] != float64(20000) {
		t.Fatalf("update budget: limit not applied in %v", updated)
	}
	if _, ok := updated["budget"]; ok {
		t.Fatalf("update budget: want flat shape, got envelope in %v", updated)
	}
	code, bdel := call(http.MethodDelete, "/api/money/budgets/"+bid, "")
	if code != http.StatusOK || bdel["dry_run"] != true || bdel["id"] != bid {
		t.Fatalf("delete budget dry run: got %d (%v)", code, bdel)
	}
	code, bstatus := call(http.MethodGet, "/api/money/budget-status?start=2026-01-01&end=2026-01-31", "")
	if code != http.StatusOK || bstatus["days"] != float64(31) {
		t.Fatalf("budget status: got %d (%v)", code, bstatus)
	}
	// Uppercase filter normalizes like the MCP (trim+lowercase+dedupe).
	code, bupper := call(http.MethodGet, "/api/money/budget-status?start=2000-01-01&end=2100-12-31&categories=GROCERIES", "")
	if code != http.StatusOK {
		t.Fatalf("budget status uppercase filter: got %d (%v)", code, bupper)
	}
	if rows, _ := bupper["categories"].([]any); len(rows) != 1 {
		t.Fatalf("budget status uppercase filter: want 1 groceries row, got %v", bupper)
	}

	// Accounts: archive blocks, unarchive restores the name.
	code, archived := call(http.MethodPost, "/api/money/accounts/"+aid+"/archive", "")
	if code != http.StatusOK || archived["archived"] == "" {
		t.Fatalf("archive: got %d (%v)", code, archived)
	}
	// Archived hidden by default (MCP list_accounts rule), visible on ask.
	code, listed = call(http.MethodGet, "/api/money/accounts", "")
	if code != http.StatusOK {
		t.Fatalf("list accounts: got %d (%v)", code, listed)
	}
	for _, r := range listed["accounts"].([]any) {
		if m, _ := r.(map[string]any); m["id"] == aid {
			t.Fatalf("list hid nothing: archived %v listed by default", aid)
		}
	}
	code, listedAll := call(http.MethodGet, "/api/money/accounts?include_archived=true", "")
	if code != http.StatusOK {
		t.Fatalf("list accounts all: got %d (%v)", code, listedAll)
	}
	foundArchived := false
	for _, r := range listedAll["accounts"].([]any) {
		if m, _ := r.(map[string]any); m["id"] == aid {
			foundArchived = true
		}
	}
	if !foundArchived {
		t.Fatalf("list include_archived: archived %v missing", aid)
	}
	code, unarch := call(http.MethodPost, "/api/money/accounts/"+aid+"/unarchive", "")
	if code != http.StatusOK || unarch["unarchived"] == "" {
		t.Fatalf("unarchive: got %d (%v)", code, unarch)
	}
	// Blank name reaches the store like the MCP verb (no blank pre-check):
	// unknown, quoted verbatim.
	code, noacct := call(http.MethodPost, "/api/money/accounts/%20/archive", "")
	if code != http.StatusUnprocessableEntity || noacct["detail"] != "unknown account ''" {
		t.Fatalf("blank archive: got %d (%v), want 422 unknown", code, noacct)
	}
}

func TestMoneyLogValidatesBody(t *testing.T) {
	base := `{"type":"expense","account":"Cash"}`
	for _, tc := range []struct {
		name, body string
	}{
		{"missing amount", base},
		{"zero amount", `{"amount_paise":0,"type":"expense","account":"Cash"}`},
		{"negative amount", `{"amount_paise":-5,"type":"expense","account":"Cash"}`},
		{"fractional amount", `{"amount_paise":10.5,"type":"expense","account":"Cash"}`},
		{"string amount", `{"amount_paise":"100","type":"expense","account":"Cash"}`},
		{"bad date", `{"amount_paise":100,"type":"expense","account":"Cash","date":"2026-02-30"}`},
		{"future date", `{"amount_paise":100,"type":"expense","account":"Cash","note":"t","date":"` + futureISTDay() + `"}`},
		{"non-string type", `{"amount_paise":100,"type":7,"account":"Cash"}`},
		{"missing note", `{"amount_paise":100,"type":"expense","account":"Cash"}`},
		{"blank note", `{"amount_paise":100,"type":"expense","account":"Cash","note":"   "}`},
		{"not JSON", `{oops`},
	} {
		w := moneyCall(t, http.MethodPost, "/api/money/transactions", tc.body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d, want 422 (%s)", tc.name, w.Code, w.Body.String())
		}
	}
}

// Store-exact error text, pinned: the claim is byte-identical store text,
// so the strings are asserted verbatim, not just the 422 status.
func TestMoneyErrorTextMatchesStore(t *testing.T) {
	money := func(target, body string) string {
		t.Helper()
		w := moneyCall(t, http.MethodPost, target, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("POST %s: got %d, want 422 (%s)", target, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if body := money("/api/money/transactions",
		`{"amount_paise":100,"type":"expense","account":"Cash","date":"01/02/2026"}`); !strings.Contains(body, "log_transaction date: bad date") {
		t.Errorf("shape date: body %s lacks MCP text", body)
	}
	if body := money("/api/money/transactions",
		`{"amount_paise":100,"type":"expense","account":"Cash","date":"2026-02-30"}`); !strings.Contains(body, "log_transaction date: bad date") || !strings.Contains(body, "2026-02-30") {
		t.Errorf("non-calendar date: body %s lacks MCP text", body)
	}
	future := futureISTDay()
	if body := money("/api/money/transactions",
		`{"amount_paise":100,"type":"expense","account":"Cash","note":"t","date":"`+future+`"}`); !strings.Contains(body, "log_transaction date:") || !strings.Contains(body, future) || !strings.Contains(body, "in the future") {
		t.Errorf("future date: body %s lacks the MCP future-date text", body)
	}
	get := func(target string) string {
		t.Helper()
		w := moneyCall(t, http.MethodGet, target, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("GET %s: got %d, want 422 (%s)", target, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if body := get("/api/money/budget-status?start=2026-02-30&end=2026-03-01"); !strings.Contains(body, "budget_status start: bad date") {
		t.Errorf("status bad start: body %s lacks MCP text", body)
	}
	if body := get("/api/money/budget-status?start=2026-02-28&end=2026-02-27"); !strings.Contains(body, "budget_status: start 2026-02-28 is after end 2026-02-27") {
		t.Errorf("status reversal: body %s lacks MCP text", body)
	}
	if body := money("/api/money/transactions",
		`{"amount_paise":0,"type":"expense","account":"Cash"}`); !strings.Contains(body, "log_transaction amount_paise must be") {
		t.Errorf("zero amount: body %s lacks MCP text", body)
	}
	if body := money("/api/money/transactions",
		`{"amount_paise":10.5,"type":"expense","account":"Cash"}`); !strings.Contains(body, "amount_paise must be an integer") {
		t.Errorf("fractional amount: body %s lacks shape text", body)
	}
	if body := money("/api/money/accounts", `{}`); !strings.Contains(body, "account name is required") {
		t.Errorf("missing account name: body %s lacks store text", body)
	}
	if body := money("/api/money/categories", `{}`); !strings.Contains(body, "create_category name is required.") {
		t.Errorf("missing category name: body %s lacks MCP text", body)
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/categories", `{"name":"x"}`); !strings.Contains(w.Body.String(), "update_category name and new_name are required.") {
		t.Errorf("half rename: body %s lacks MCP text", w.Body.String())
	}
	if w := moneyCall(t, http.MethodDelete, "/api/money/categories?name=", ""); !strings.Contains(w.Body.String(), "delete_category category is required.") {
		t.Errorf("blank category delete: body %s lacks MCP text", w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/transactions/abc123abc123abc123abc123", `{}`); !strings.Contains(w.Body.String(), "provide at least one of amount_paise") {
		t.Errorf("empty edit: body %s lacks MCP text", w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/accounts/abc123abc123abc123abc123", `{}`); !strings.Contains(w.Body.String(), "provide at least one of new_name") {
		t.Errorf("empty account edit: body %s lacks MCP text", w.Body.String())
	}
	// Blank category beats a bad month (both pure checks, MCP order); a
	// fractional limit is a shape error in both stacks (MCP fails its typed
	// decode first), covered by the shape test above.
	if body := money("/api/money/budgets", `{"category":"   ","month":"2026-13","monthly_limit_paise":100}`); !strings.Contains(body, "create_budget category is required") {
		t.Errorf("blank category beats bad month: body %s lacks MCP order", body)
	}
	if w := moneyCall(t, http.MethodPost, "/api/money/transactions/%20%20/restore", ""); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "restore_transactions id is required.") {
		t.Errorf("blank restore id: got %d %s, want 422 required", w.Code, w.Body.String())
	}
	// MCP order: date is validated before amount, so a doubly-bad log
	// reports the date, like handleLogTransaction.
	if w := moneyCall(t, http.MethodPost, "/api/money/transactions",
		`{"amount_paise":0,"type":"expense","account":"Cash","date":"not-a-date"}`); !strings.Contains(w.Body.String(), "log_transaction date: bad date") {
		t.Errorf("log date-before-amount: got %s, want date error", w.Body.String())
	}
	// Same for edit: MCP CheckDays the date in-handler, the amount bound
	// lives in the store.
	if w := moneyCall(t, http.MethodPatch, "/api/money/transactions/abc123abc123abc123abc123",
		`{"amount_paise":0,"date":"2026-02-30"}`); !strings.Contains(w.Body.String(), "edit_transaction date: bad date") {
		t.Errorf("edit date-before-amount: got %s, want date error", w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/transactions/%20", `{"note":"x"}`); !strings.Contains(w.Body.String(), "transaction id is required.") {
		t.Errorf("blank edit id: got %d %s, want MCP blank text", w.Code, w.Body.String())
	}
	if w := moneyCall(t, http.MethodDelete, "/api/money/transactions/%20", ""); !strings.Contains(w.Body.String(), "Provide id, or at least one of") {
		t.Errorf("blank delete id: got %d %s, want MCP no-filter text", w.Code, w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/accounts/%20", `{"new_name":"x"}`); !strings.Contains(w.Body.String(), "edit_account name is required.") {
		t.Errorf("blank edit account: got %d %s, want MCP text", w.Code, w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/transactions/abc123abc123abc123abc123", `{"date":"2026-13-45"}`); !strings.Contains(w.Body.String(), "edit_transaction date: bad date") {
		t.Errorf("edit bad date: got %s, want MCP text", w.Body.String())
	}
	if w := moneyCall(t, http.MethodPatch, "/api/money/transactions/abc123abc123abc123abc123", `{"note":"   "}`); !strings.Contains(w.Body.String(), "edit_transaction note must not be blank") {
		t.Errorf("edit blank note: got %s, want MCP text", w.Body.String())
	}
	if w := moneyCall(t, http.MethodPost, "/api/money/transactions", `{"amount_paise":100,"type":"expense","account":"Cash"}`); !strings.Contains(w.Body.String(), "log_transaction note is required") {
		t.Errorf("log missing note: got %s, want MCP text", w.Body.String())
	}
}

func TestMoneyEditValidatesBody(t *testing.T) {
	for _, tc := range []struct {
		name, target, body string
		want               int
	}{
		{"empty edit", "/api/money/transactions/abc123abc123abc123abc123", `{}`, http.StatusUnprocessableEntity},
		{"fractional amount", "/api/money/transactions/abc123abc123abc123abc123", `{"amount_paise":1.5}`, http.StatusUnprocessableEntity},
		{"non-string note", "/api/money/transactions/abc123abc123abc123abc123", `{"note":7}`, http.StatusUnprocessableEntity},
		{"blank note", "/api/money/transactions/abc123abc123abc123abc123", `{"note":""}`, http.StatusUnprocessableEntity},
		{"whitespace note", "/api/money/transactions/abc123abc123abc123abc123", `{"note":"   "}`, http.StatusUnprocessableEntity},
		// Malformed ids fail before any database read (ObjectID parse is pure).
		{"malformed id", "/api/money/transactions/nope", `{"note":"x"}`, http.StatusUnprocessableEntity},
		{"empty tail", "/api/money/transactions/", `{"note":"x"}`, http.StatusNotFound},
	} {
		if w := moneyCall(t, http.MethodPatch, tc.target, tc.body); w.Code != tc.want {
			t.Errorf("%s: got %d, want %d (%s)", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
}

func TestMoneyDeleteRejectsMalformedID(t *testing.T) {
	w := moneyCall(t, http.MethodDelete, "/api/money/transactions/nope", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("got %d, want 422 (%s)", w.Code, w.Body.String())
	}
	if w := moneyCall(t, http.MethodDelete, "/api/money/transactions/", ""); w.Code != http.StatusNotFound {
		t.Errorf("empty tail: got %d, want 404", w.Code)
	}
}

func TestMoneyAccountsValidateBody(t *testing.T) {
	for _, tc := range []struct {
		name, target, body string
		method             string
	}{
		{"create missing name", "/api/money/accounts", `{}`, http.MethodPost},
		{"create fractional opening", "/api/money/accounts", `{"name":"Cash","balance_paise":1.5}`, http.MethodPost},
		{"create non-string name", "/api/money/accounts", `{"name":7}`, http.MethodPost},
		{"edit empty", "/api/money/accounts/abc123abc123abc123abc123", `{}`, http.MethodPatch},
		// No valid fields at all: a lone unknown `type` is an empty edit.
		{"edit type-only", "/api/money/accounts/abc123abc123abc123abc123", `{"type":"card"}`, http.MethodPatch},
		{"edit fractional opening", "/api/money/accounts/abc123abc123abc123abc123", `{"opening_balance_paise":2.5}`, http.MethodPatch},
		{"edit fractional opening", "/api/money/accounts/abc123abc123abc123abc123", `{"opening_balance_paise":2.5}`, http.MethodPatch},
		{"edit non-string name", "/api/money/accounts/abc123abc123abc123abc123", `{"new_name":7}`, http.MethodPatch},
		{"action unknown verb", "/api/money/accounts/abc/freeze", "", http.MethodPost},
		{"bad include_archived", "/api/money/accounts?include_archived=maybe", "", http.MethodGet},
	} {
		if w := moneyCall(t, tc.method, tc.target, tc.body); w.Code != http.StatusUnprocessableEntity &&
			!(tc.name == "action unknown verb" && w.Code == http.StatusNotFound) {
			t.Errorf("%s: got %d (%s)", tc.name, w.Code, w.Body.String())
		}
	}
}

func TestMoneyCategoriesValidateBody(t *testing.T) {
	for _, tc := range []struct {
		name, target, body string
		method             string
		want               int
	}{
		{"create missing name", "/api/money/categories", `{}`, http.MethodPost, http.StatusUnprocessableEntity},
		{"rename missing new", "/api/money/categories", `{"name":"x"}`, http.MethodPatch, http.StatusUnprocessableEntity},
		{"rename non-string name", "/api/money/categories", `{"name":7,"new_name":"y"}`, http.MethodPatch, http.StatusUnprocessableEntity},
		{"rename missing old", "/api/money/categories", `{"new_name":"y"}`, http.MethodPatch, http.StatusUnprocessableEntity},
		{"delete missing name", "/api/money/categories", "", http.MethodDelete, http.StatusUnprocessableEntity},
		{"delete bad dry_run", "/api/money/categories?name=x&dry_run=maybe", "", http.MethodDelete, http.StatusUnprocessableEntity},
	} {
		if w := moneyCall(t, tc.method, tc.target, tc.body); w.Code != tc.want {
			t.Errorf("%s: got %d, want %d (%s)", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
}

func TestMoneyBudgetsValidateBody(t *testing.T) {
	for _, tc := range []struct {
		name, target, body string
		method             string
		want               int
	}{
		{"create blank category beats bad month", "/api/money/budgets", `{"category":"   ","month":"2026-13","monthly_limit_paise":100}`, http.MethodPost, http.StatusUnprocessableEntity},
		{"create fractional limit", "/api/money/budgets", `{"category":"x","month":"2026-01","monthly_limit_paise":1.5}`, http.MethodPost, http.StatusUnprocessableEntity},
		{"create non-string month", "/api/money/budgets", `{"category":"x","month":7,"monthly_limit_paise":100}`, http.MethodPost, http.StatusUnprocessableEntity},
		{"update missing limit", "/api/money/budgets/abc", `{}`, http.MethodPatch, http.StatusUnprocessableEntity},
		{"delete bad dry_run", "/api/money/budgets/abc?dry_run=maybe", "", http.MethodDelete, http.StatusUnprocessableEntity},
		{"list bad month filter", "/api/money/budgets?month_from=2026-13", "", http.MethodGet, http.StatusUnprocessableEntity},
		{"status missing bounds", "/api/money/budget-status", "", http.MethodGet, http.StatusUnprocessableEntity},
		{"status bad start", "/api/money/budget-status?start=2026-02-30&end=2026-03-01", "", http.MethodGet, http.StatusUnprocessableEntity},
		{"status start after end", "/api/money/budget-status?start=2026-03-01&end=2026-01-01", "", http.MethodGet, http.StatusUnprocessableEntity},
		{"status bad sort", "/api/money/budget-status?start=2026-01-01&end=2026-01-31&sort_by=sideways", "", http.MethodGet, http.StatusUnprocessableEntity},
	} {
		if w := moneyCall(t, tc.method, tc.target, tc.body); w.Code != tc.want {
			t.Errorf("%s: got %d, want %d (%s)", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
}
