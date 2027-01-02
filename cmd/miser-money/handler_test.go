package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"agento/internal/money"
	"agento/internal/mongo"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// These tests exist because the previous round of tests in this package proved the
// validators behave and said nothing about whether the handlers call them. Deleting a
// handler-side guard once left every unit test green, which is how a validation
// could be present and unwired at the same time.
//
// So the server is built exactly as main builds it — `registerTools` over an in-memory
// transport — and the tools are called through a real MCP client. `store` stays nil: a
// handler that reaches MongoDB before validating panics, and that panic is exactly the
// failure this file is here to catch.
//
// The gap being closed:
//
//   - `query_transactions` with empty bounds built `date >= "" && date <= ""`, matching
//     nothing: the caller saw zero transactions and no reason why.
//   - a lone `start` with no `end` (or the reverse) is rejected instead of being
//     silently ignored: the pair is either complete or absent, never half-applied.
//
// withTestStore swaps the package-global store for a seeded throwaway
// database (miser_cmd_test — never the internal package's miser_test, since
// `go test ./...` runs packages in parallel and sharing it would drop
// another suite's rows mid-run). Category existence is data-dependent now,
// so the unknown-category rejections run here instead of against nil.
func withTestStore(t *testing.T) {
	t.Helper()
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	db := c.Database("miser_cmd_test")
	_ = db.Drop(ctx)
	s, err := money.New(uri, "miser_cmd_test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	store = s
	// Every handler test assumes a Cash account exists, like the internal
	// package's testStore seed.
	if _, err := s.CreateAccount(ctx, "Cash", 0); err != nil {
		t.Fatalf("seed Cash: %v", err)
	}
	t.Cleanup(func() {
		store = nil
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = db.Drop(ctx)
	})
}

func callTool(t *testing.T, name string, args map[string]any) (string, string) {
	t.Helper()
	text, errMsg, _ := callToolFull(t, name, args)
	return text, errMsg
}

// callToolFull is callTool plus the protocol-level IsError flag, for the
// failure-contract test: a rejection must set IsError, a success must not.
func callToolFull(t *testing.T, name string, args map[string]any) (string, string, bool) {
	t.Helper()
	res, err := doCall(t, name, args)
	if err != nil {
		t.Fatalf("calling %s: %v", name, err)
	}

	// `structured` is this package's structured payload: a map with "ok" and "error".
	raw, mErr := json.Marshal(res.StructuredContent)
	if mErr != nil {
		t.Fatalf("marshalling result: %v", mErr)
	}
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshalling result: %v (raw %s)", err, raw)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return text, out.Error, res.IsError
}

// futureISTDay is comfortably after today in IST (+2, so an IST midnight tick
// mid-test cannot turn it into today): the future-date tests stay valid
// without a literal date that goes stale.
func futureISTDay() string {
	return time.Now().In(money.IST).AddDate(0, 0, 2).Format("2006-01-02")
}

func doCall(t *testing.T, name string, args map[string]any) (*mcp.CallToolResult, error) {
	t.Helper()

	// No Mongo here by design (see above): handlers validate before
	// touching the store, and a handler that reaches MongoDB before
	// validating panics — which is exactly the failure this file catches.

	s := mcp.NewServer(&mcp.Implementation{Name: "miser-money-test", Version: "0"}, nil)
	registerTools(s)

	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := s.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connecting server: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connecting client: %v", err)
	}
	defer session.Close()

	return session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
}

func TestQueryTransactionsRejectsUnusableBounds(t *testing.T) {
	cases := []struct {
		name       string
		start, end string
	}{
		{"both empty — used to return zero rows silently", "", ""},
		{"start empty", "", "2026-03-31"},
		{"end empty", "2026-01-01", ""},
		{"malformed start", "yesterday", "2026-03-31"},
		{"malformed end", "2026-01-01", "soon"},
		{"impossible calendar date", "2026-02-30", "2026-03-31"},
		// Two valid dates whose range is empty — the store would have returned zero rows
		// as a real answer.
		{"reversed range", "2026-03-31", "2026-01-01"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, errMsg := callTool(t, "query_transactions", map[string]any{
				"start": c.start, "end": c.end,
			})
			if errMsg == "" {
				t.Fatalf("query_transactions(%q, %q) was accepted; expected a rejection "+
					"rather than a silently empty result", c.start, c.end)
			}
			if !strings.Contains(errMsg, "query_transactions") {
				t.Errorf("error %q does not name the tool", errMsg)
			}
		})
	}
}

// Sort is two enums, not one string: sort_by names the field (date|amount),
// sort the direction (asc|desc); both default (date, asc) and both are echoed.
// Unknown values are rejected before any store touch (`store` is nil here),
// like the other range-mode validations.
func TestQueryTransactionsRejectsUnknownSort(t *testing.T) {
	// The schema enum rejects before the handler: a protocol-level failure
	// (IsError) whose text names the field — no structured payload, so like
	// the fractional-paise rejection this asserts on text, not errMsg.
	text, _, isErr := callToolFull(t, "query_transactions", map[string]any{
		"start": "2026-01-01", "end": "2026-01-31", "sort_by": "colour",
	})
	if !isErr {
		t.Fatal("an unknown sort_by was accepted; expected the enum rejection")
	}
	if !strings.Contains(text, "sort_by") {
		t.Errorf("rejection %q does not name the field", text)
	}
	// A value the schema enum allows but the store forbids is impossible by
	// construction (both read money.TxSortFields). The reverse drift is real
	// and deliberate: the store trims and lowercases, so direct callers may
	// send " Amount " or "DESC", while the exact schema enum rejects those
	// for MCP callers before the handler — documented on the tool.
	text, _, isErr = callToolFull(t, "query_transactions", map[string]any{
		"start": "2026-01-01", "end": "2026-01-31", "sort": "sideways",
	})
	if !isErr {
		t.Fatal("an unknown sort was accepted; expected the enum rejection")
	}
	if !strings.Contains(text, "sort") {
		t.Errorf("rejection %q does not name the field", text)
	}
}

// Like limit/offset, order args are filters on a range, not on a row: a
// non-blank sort with id is rejected rather than silently dropped (`store` is
// nil here).
func TestQueryByIdRejectsSortArgs(t *testing.T) {
	for _, extra := range []map[string]any{
		{"sort_by": "amount"},
		{"sort": "desc"},
	} {
		args := map[string]any{"id": "000000000000000000000001"}
		for k, v := range extra {
			args[k] = v
		}
		_, errMsg := callTool(t, "query_transactions", args)
		if errMsg == "" {
			t.Fatalf("query by id combined with %v was accepted; expected a rejection", extra)
		}
		if !strings.Contains(errMsg, "cannot be combined") {
			t.Errorf("error %q does not explain the exclusivity", errMsg)
		}
	}
}

// The applied order is echoed so the caller never guesses: defaults read
// back as date/asc, and an explicit pair orders + echoes.
func TestQueryTransactionsSortEchoAndOrder(t *testing.T) {
	withTestStore(t)
	ctx := context.Background()
	for _, row := range []struct {
		date  string
		paise int64
	}{{"2026-03-01", 50000}, {"2026-03-02", 10000}, {"2026-03-03", 30000}} {
		if _, _, err := store.Insert(ctx, row.date, row.paise, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	text, errMsg := callTool(t, "query_transactions", map[string]any{
		"start": "2026-03-01", "end": "2026-03-31",
	})
	if errMsg != "" {
		t.Fatalf("default query failed: %s", errMsg)
	}
	for _, want := range []string{`"sort_by":"date"`, `"sort":"asc"`, `"2026-03-01"`, `"2026-03-03"`} {
		if !strings.Contains(text, want) {
			t.Errorf("default query text misses %s: %q", want, text)
		}
	}
	text, errMsg = callTool(t, "query_transactions", map[string]any{
		"start": "2026-03-01", "end": "2026-03-31", "sort_by": "amount", "sort": "desc",
	})
	if errMsg != "" {
		t.Fatalf("amount-desc query failed: %s", errMsg)
	}
	for _, want := range []string{`"sort_by":"amount"`, `"sort":"desc"`} {
		if !strings.Contains(text, want) {
			t.Errorf("amount-desc query text misses %s: %q", want, text)
		}
	}
	first, third := strings.Index(text, "50000"), strings.Index(text, "10000")
	if first < 0 || third < 0 || first > third {
		t.Errorf("amount-desc did not order 50000 before 10000: %q", text)
	}
}

// An unknown account/category filter on a read is the empty page, not a
// rejection (#619): no row can carry the name, so count 0 is the truth.
// Closed sets (type) and by-id lookups still fail.
func TestQueryTransactionsUnknownFilterEmptiesOut(t *testing.T) {
	withTestStore(t)
	for _, args := range []map[string]any{
		{"start": "2026-03-01", "end": "2026-03-31", "category": "grocerys"},
		{"start": "2026-03-01", "end": "2026-03-31", "account": "no-such-account"},
	} {
		text, errMsg := callTool(t, "query_transactions", args)
		if errMsg != "" {
			t.Fatalf("unknown filter %v was rejected: %s", args, errMsg)
		}
		if !strings.Contains(text, `"count":0`) {
			t.Errorf("unknown filter %v did not return the empty page: %q", args, text)
		}
	}
	_, errMsg := callTool(t, "query_transactions", map[string]any{
		"start": "2026-03-01", "end": "2026-03-31", "type": "banana",
	})
	if errMsg == "" || !strings.Contains(errMsg, "does not exist") {
		t.Errorf("unknown type did not fail closed: %q", errMsg)
	}
	_, errMsg = callTool(t, "delete_transactions", map[string]any{
		"category": "grocerys", "dry_run": true,
	})
	if errMsg != "" {
		t.Fatalf("unknown delete category was rejected: %s", errMsg)
	}
}

// A negative offset is rejected like a reversed range, before any store
// touch (`store` is nil here): paging backwards is a typo, not page zero.
func TestQueryTransactionsRejectsNegativeOffset(t *testing.T) {
	_, errMsg := callTool(t, "query_transactions", map[string]any{
		"start": "2026-01-01", "end": "2026-01-31", "offset": -1,
	})
	if errMsg == "" {
		t.Fatal("a negative offset was accepted; expected a rejection")
	}
	if !strings.Contains(errMsg, "offset") {
		t.Errorf("error %q does not name the offset", errMsg)
	}
}

// By-id mode: an id addresses one row, so it cannot be combined with any
// other filter (start/end/type/category/account) — same rule as delete by
// id. Non-zero limit/offset are also rejected with id; the zero values are
// the unset defaults and pass through. Rejected before any store touch
// (`store` is nil here).
func TestQueryByIdRejectsCombinedFilters(t *testing.T) {
	for _, extra := range []map[string]any{
		{"start": "2026-01-01", "end": "2026-01-31"},
		{"type": "expense"},
		{"category": "groceries"},
		{"account": "Cash"},
	} {
		args := map[string]any{"id": "000000000000000000000001"}
		for k, v := range extra {
			args[k] = v
		}
		_, errMsg := callTool(t, "query_transactions", args)
		if errMsg == "" {
			t.Fatalf("query by id combined with %v was accepted; expected a rejection", extra)
		}
		if !strings.Contains(errMsg, "cannot be combined") {
			t.Errorf("error %q does not explain the exclusivity", errMsg)
		}
	}
}

// A malformed id fails in toMongoFilter before any store touch
// (`store` is nil here) — never a silent empty page.
func TestQueryByIdRejectsMalformedId(t *testing.T) {
	_, errMsg := callTool(t, "query_transactions", map[string]any{"id": "nope"})
	if errMsg == "" {
		t.Fatal("a malformed id was accepted; expected a rejection")
	}
	if !strings.Contains(errMsg, "transaction id") {
		t.Errorf("error %q does not name the id problem", errMsg)
	}
}

// A whitespace-only id counts as absent and falls through to range-mode
// bounds validation — it does not produce an id error. Rejected before any
// store touch (`store` is nil here).
func TestQueryBlankIdFallsThroughToRange(t *testing.T) {
	_, errMsg := callTool(t, "query_transactions", map[string]any{
		"id": "   ", "start": "2026-03-31", "end": "2026-01-01",
	})
	if errMsg == "" {
		t.Fatal("a blank id with a reversed range was accepted; expected the range rejection")
	}
	if !strings.Contains(errMsg, "after end") {
		t.Errorf("error %q is the range error, proving the blank id fell through", errMsg)
	}
	_, errMsg = callTool(t, "query_transactions", map[string]any{"id": "   "})
	if errMsg == "" {
		t.Fatal("a lone blank id was accepted; expected the missing-bounds rejection")
	}
}

// Paging args are filters on a range, not on a row: a non-zero limit or
// offset with id is rejected rather than silently dropped, before any
// store touch (`store` is nil here). Zero values are the unset defaults
// and pass through to the by-id lookup.
func TestQueryByIdRejectsPagingArgs(t *testing.T) {
	for _, args := range []map[string]any{
		{"id": "000000000000000000000001", "limit": 10},
		{"id": "000000000000000000000001", "offset": 5},
		{"id": "000000000000000000000001", "offset": -1},
	} {
		_, errMsg := callTool(t, "query_transactions", args)
		if errMsg == "" {
			t.Fatalf("query by id with paging %v was accepted; expected a rejection", args)
		}
		if !strings.Contains(errMsg, "cannot be combined") {
			t.Errorf("error %q does not explain the exclusivity", errMsg)
		}
	}
}

// An edit with no fields is rejected like a reversed range, before any
// store touch (`store` is nil here): setting nothing is a no-op the caller
// almost certainly did not mean.
func TestEditTransactionRejectsEmptyEdit(t *testing.T) {
	_, errMsg := callTool(t, "edit_transaction", map[string]any{
		"id": "68fakeid0000000000000000",
	})
	if errMsg == "" {
		t.Fatal("an empty edit was accepted; expected a rejection, not a silent no-op")
	}
	if !strings.Contains(errMsg, "at least one") {
		t.Errorf("error %q does not state the one-field rule", errMsg)
	}
}

// An unknown category used to be refiled under "other" and reported as if it had
// been stored: the caller asked for "utilities", got "other", and only found out
// by reading the row back. The store now rejects it before any write, so the
// handler surfaces a real error. Categories are user-managed, so existence is
// data-dependent: this runs against a seeded test store (whose defaults lack
// "utilities"), unlike the nil-store validations above.
func TestLogTransactionRejectsUnknownCategory(t *testing.T) {
	withTestStore(t)
	_, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "category": "utilities", "note": "t",
	})
	if errMsg == "" {
		t.Fatal("an unknown category was accepted; it used to be silently stored as 'other'")
	}
	if !strings.Contains(errMsg, "does not exist") || !strings.Contains(errMsg, "utilities") {
		t.Errorf("error %q does not name the offending category", errMsg)
	}
}

// A non-calendar date must be rejected like the read path rejects it, before
// any store touch (`store` is nil here): `2026-02-30` matches YYYY-MM-DD but
// is not a real date, so the write is invalid.
func TestLogTransactionRejectsNonCalendarDate(t *testing.T) {
	_, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "date": "2026-02-30", "note": "t",
	})
	if errMsg == "" {
		t.Fatal("a non-calendar date was accepted; the query bounds reject it")
	}
	if !strings.Contains(errMsg, "log_transaction") {
		t.Errorf("error %q does not name the tool", errMsg)
	}
}

// A date after today in IST is rejected like the store rejects it, before
// any store touch (`store` is nil here). Today itself is allowed, so only the
// future day is exercised at this layer.
func TestLogTransactionRejectsFutureDate(t *testing.T) {
	day := futureISTDay()
	_, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "date": day, "note": "t",
	})
	if errMsg == "" {
		t.Fatalf("a transaction dated %s (future) was accepted", day)
	}
	if !strings.Contains(errMsg, "log_transaction") || !strings.Contains(errMsg, day) {
		t.Errorf("error %q does not name the tool and the day", errMsg)
	}
}

// A keyed log is deliberately left to the store (only it can tell a replay
// from a new write), so it still fails there, with the same tool-prefixed text.
func TestLogTransactionKeyedFutureDateReachesStore(t *testing.T) {
	withTestStore(t)
	day := futureISTDay()
	_, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "date": day,
		"note": "t", "idempotency_key": "future-key",
	})
	if errMsg == "" {
		t.Fatalf("a keyed transaction dated %s (future) was accepted", day)
	}
	if !strings.Contains(errMsg, "log_transaction") || !strings.Contains(errMsg, day) {
		t.Errorf("error %q does not name the tool and the day", errMsg)
	}
}

// edit_transaction's future check lives in the store (the only layer that
// knows the stored date), so this runs end to end against a test store: a move
// to a future date is rejected while a move between past dates still works.
func TestEditTransactionRejectsFutureDateMove(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "date": "2020-01-01", "note": "t",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	day := futureISTDay()
	_, errMsg = callTool(t, "edit_transaction", map[string]any{"id": logged.ID, "date": day})
	if errMsg == "" {
		t.Fatalf("moving a transaction to %s (future) was accepted", day)
	}
	if !strings.Contains(errMsg, "edit_transaction") || !strings.Contains(errMsg, day) {
		t.Errorf("error %q does not name the tool and the day", errMsg)
	}
	if _, errMsg = callTool(t, "edit_transaction", map[string]any{"id": logged.ID, "date": "2020-02-01"}); errMsg != "" {
		t.Fatalf("moving to a past date was rejected: %s", errMsg)
	}
}

// Type is immutable once logged (#679): the store enforces it on the edit
// path, so a differing type is rejected with the rule named while the
// stored type is tolerated as a no-op (the shipped app echoes it).
func TestEditTransactionRejectsTypeChange(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "date": "2020-01-01", "note": "t",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	for _, args := range []map[string]any{
		{"id": logged.ID, "type": "income"},
		{"id": logged.ID, "type": "transfer", "sending_to": "Cash"},
	} {
		_, errMsg = callTool(t, "edit_transaction", args)
		if errMsg == "" || !strings.Contains(errMsg, "edit_transaction type cannot be changed") {
			t.Errorf("type change %v: got %q", args, errMsg)
		}
	}
	text, errMsg = callTool(t, "edit_transaction", map[string]any{
		"id": logged.ID, "type": "expense", "date": "2020-02-01",
	})
	if errMsg != "" {
		t.Fatalf("echoing stored type on edit: %s", errMsg)
	}
	var edited struct {
		Transaction map[string]any `json:"transaction"`
	}
	if err := json.Unmarshal([]byte(text), &edited); err != nil || edited.Transaction["type"] != "expense" {
		t.Fatalf("edit readback: %v (%s)", err, text)
	}
}

// The delete date filter is validated like writes/reads, before any store
// touch: a padded or non-calendar date must fail instead of silently matching
// nothing as `would_delete: 0`.
func TestDeleteTransactionsRejectsBadDate(t *testing.T) {
	for _, date := range []string{"2026-02-30", "not-a-date"} {
		_, errMsg := callTool(t, "delete_transactions", map[string]any{
			"date": date, "dry_run": true,
		})
		if errMsg == "" {
			t.Fatalf("delete date %q was accepted; expected a rejection, not a silent zero-match", date)
		}
		if !strings.Contains(errMsg, "delete_transactions") {
			t.Errorf("error %q does not name the tool", errMsg)
		}
	}
}

// `id` cannot be combined with any filter, including the new `type` filter —
// validated before any store touch.
func TestDeleteTransactionsRejectsIdWithType(t *testing.T) {
	_, errMsg := callTool(t, "delete_transactions", map[string]any{
		"id": "68fakeid0000000000000000", "type": "expense", "dry_run": true,
	})
	if errMsg == "" {
		t.Fatal("id+type was accepted; id must be exclusive")
	}
	if !strings.Contains(errMsg, "cannot be combined") {
		t.Errorf("error %q does not explain exclusivity", errMsg)
	}
}

// An explicit 0 amount is rejected like writes, before any store touch: 0
// would otherwise silently widen to every row matching the other filters.
func TestDeleteTransactionsRejectsZeroAmount(t *testing.T) {
	_, errMsg := callTool(t, "delete_transactions", map[string]any{
		"amount_paise": 0, "category": "groceries", "dry_run": true,
	})
	if errMsg == "" {
		t.Fatal("amount_paise=0 was accepted; 0 means absent and cannot narrow a delete")
	}
	if !strings.Contains(errMsg, "> 0") {
		t.Errorf("error %q does not state the positive-amount rule", errMsg)
	}
}

// amount_paise is an integer: a fractional value cannot even be expressed.
// The SDK's own schema validation rejects it before the handler runs (the
// message names the wanted type), so a stale rupee-float caller can never
// silently log truncated paise.
func TestDeleteTransactionsRejectsFractionalPaise(t *testing.T) {
	text, _ := callTool(t, "delete_transactions", map[string]any{
		"amount_paise": 10.555, "dry_run": true,
	})
	if !strings.Contains(text, "integer") {
		t.Fatalf("amount_paise=10.555 was not rejected as non-integer: %q", text)
	}
}

// Whitespace-only filters trim to absent like the query bounds: a padded
// account that trims to nothing must not error as "unknown account".
func TestDeleteTransactionsTrimsWhitespaceFilters(t *testing.T) {
	_, errMsg := callTool(t, "delete_transactions", map[string]any{
		"account": "   ", "dry_run": true,
	})
	if errMsg == "" {
		t.Fatal("whitespace-only account was accepted as a filter")
	}
	if !strings.Contains(errMsg, "Provide id") {
		t.Errorf("error %q should be the empty-filter error, not an unknown-account error", errMsg)
	}
}

// Paging math lives in pure helpers with unit tests (no handler wiring):
// absent/negative limits map to the 100 default (clamped to 500), and the
// window reports truncated/next_offset with an exact-multiple page reading
// as done (next_offset present as null, never omitted).
func TestClampLimit(t *testing.T) {
	for _, tc := range []struct {
		in, want int
	}{{-5, 100}, {0, 100}, {1, 1}, {100, 100}, {500, 500}, {501, 500}, {9999, 500}} {
		if got := clampLimit(tc.in); got != tc.want {
			t.Errorf("clampLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestPageWindow(t *testing.T) {
	truncated, next := pageWindow(0, 2, 5)
	if !truncated || next != 2 {
		t.Fatalf("partial page: truncated=%v next=%v, want true/2", truncated, next)
	}
	truncated, next = pageWindow(2, 2, 5)
	if !truncated || next != 4 {
		t.Fatalf("mid page: truncated=%v next=%v, want true/4", truncated, next)
	}
	// Exact multiple: offset+count reaches total exactly — done, not truncated.
	truncated, next = pageWindow(0, 5, 5)
	if truncated || next != nil {
		t.Fatalf("exact-multiple page: truncated=%v next=%v, want false/nil", truncated, next)
	}
	// Past the end: empty page, still done and still null (not missing).
	truncated, next = pageWindow(5, 0, 5)
	if truncated || next != nil {
		t.Fatalf("past-end page: truncated=%v next=%v, want false/nil", truncated, next)
	}
}

// A failed tool call is a protocol-level failure: IsError must be set, so a
// client keying off the protocol sees the rejection instead of a success with
// prose to parse. A valid call must not set it.
func TestFailuresSetMCPIsError(t *testing.T) {
	_, _, isErr := callToolFull(t, "query_transactions", map[string]any{
		"start": "", "end": "2026-03-31",
	})
	if !isErr {
		t.Fatal("a rejected call did not set IsError")
	}
	withTestStore(t)
	_, _, isErr = callToolFull(t, "get_balances", map[string]any{})
	if isErr {
		t.Fatal("a successful call set IsError")
	}
}

// edit_account validates before any store touch: blank name and an empty edit
// are rejected with nil store.
func TestEditAccountRejectsEmptyEdits(t *testing.T) {
	_, errMsg := callTool(t, "edit_account", map[string]any{"name": "   "})
	if errMsg == "" {
		t.Fatal("a blank name was accepted; expected the name requirement")
	}
	_, errMsg = callTool(t, "edit_account", map[string]any{"name": "Cash"})
	if errMsg == "" {
		t.Fatal("an empty edit was accepted; expected the one-field rule")
	}
	if !strings.Contains(errMsg, "at least one") {
		t.Errorf("error %q does not state the one-field rule", errMsg)
	}
}

// #662: an account is a name, a balance and an archived flag — there is no
// type any more. The published schema carries additionalProperties:false and no
// `type` property, so the SDK rejects a stray one before any handler runs
// (`unexpected additional properties ["type"]`) — loud and self-correcting,
// not a silently ignored field. The create echo and the list carry no type
// either, so the agent surface cannot drift back. The calls below send a real
// `type` argument and pin the rejection, rather than assuming it.
func TestAccountTypeIsGone(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "create_account", map[string]any{
		"name": "Legacy", "balance_paise": 500,
	})
	if errMsg != "" {
		t.Fatalf("create_account: %s", errMsg)
	}
	var out struct {
		Account map[string]any `json:"account"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("unmarshalling create_account: %v (raw %s)", err, text)
	}
	if _, present := out.Account["type"]; present {
		t.Fatalf("create_account echoed a type: %v", out.Account)
	}
	if out.Account["name"] != "Legacy" {
		t.Fatalf("created account = %v", out.Account)
	}
	rows, errMsg := callTool(t, "list_accounts", map[string]any{})
	if errMsg != "" {
		t.Fatalf("list_accounts: %s", errMsg)
	}
	if strings.Contains(rows, `"type"`) {
		t.Fatalf("list_accounts still carries an account type: %s", rows)
	}
	// The field is gone, not ignored: both write verbs refuse it at the
	// schema, so an old-style caller is corrected instead of silently
	// succeeding with the field dropped.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"create_account", map[string]any{"name": "Typed", "type": "card"}},
		{"edit_account", map[string]any{"name": "Legacy", "type": "card"}},
	} {
		text, _, isErr := callToolFull(t, tc.tool, tc.args)
		if !isErr || !strings.Contains(text, `unexpected additional properties ["type"]`) {
			t.Fatalf("%s with a type = (isError %v, %q), want the schema rejection", tc.tool, isErr, text)
		}
	}
}

// Category writes validate names before any store touch: blank names are
// rejected with nil store.
func TestCategoryToolsRejectBlankNames(t *testing.T) {
	_, errMsg := callTool(t, "create_category", map[string]any{"name": "   "})
	if errMsg == "" {
		t.Fatal("a blank category name was accepted")
	}
	_, errMsg = callTool(t, "update_category", map[string]any{"name": "groceries", "new_name": "  "})
	if errMsg == "" {
		t.Fatal("a blank new_name was accepted")
	}
	_, errMsg = callTool(t, "delete_category", map[string]any{"name": "  "})
	if errMsg == "" {
		t.Fatal("a blank delete name was accepted")
	}
}

// Null/absent means no change; "" or whitespace-only is rejected (#664).
// End to end through a test store: log with a note, leave it alone, then
// try to blank it and read the row back.
func TestEditTransactionNoteNullVsEmpty(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "note": "lunch",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	// Omitted note leaves the stored note alone.
	_, errMsg = callTool(t, "edit_transaction", map[string]any{
		"id": logged.ID, "category": "groceries",
	})
	if errMsg != "" {
		t.Fatalf("edit: %s", errMsg)
	}
	rows, err := store.Match(context.Background(), map[string]any{"id": logged.ID})
	if err != nil || len(rows) != 1 {
		t.Fatalf("re-read: %v %v", len(rows), err)
	}
	if rows[0]["note"] != "lunch" {
		t.Fatalf("omitted note changed the stored note: %v", rows[0]["note"])
	}
	// Explicit "" or whitespace-only is rejected, and the stored note stays.
	for _, blank := range []string{"", "   "} {
		_, errMsg = callTool(t, "edit_transaction", map[string]any{
			"id": logged.ID, "note": blank,
		})
		if errMsg == "" {
			t.Fatalf("blank note %q was accepted; expected the note requirement", blank)
		}
		if !strings.Contains(errMsg, "note") {
			t.Errorf("error %q does not name the note", errMsg)
		}
	}
	rows, err = store.Match(context.Background(), map[string]any{"id": logged.ID})
	if err != nil || len(rows) != 1 {
		t.Fatalf("re-read: %v %v", len(rows), err)
	}
	if rows[0]["note"] != "lunch" {
		t.Fatalf("rejected blank edit changed the stored note: %v", rows[0]["note"])
	}
}

// log_transaction rejects a missing or blank note before any store touch
// (nil store): the note is the row's human-readable identity (#664).
func TestLogTransactionRejectsBlankNote(t *testing.T) {
	// Missing entirely never reaches the handler: the schema marks note
	// required, so the SDK rejects before any store touch (nil store proves
	// the wiring — a handler that reached MongoDB would panic).
	text, _, isErr := callToolFull(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash",
	})
	if !isErr {
		t.Fatal("log_transaction without note was accepted; expected the required-field rejection")
	}
	if !strings.Contains(text, "note") {
		t.Errorf("rejection %q does not name the note", text)
	}
	// Present-but-blank reaches the handler, which rejects naming the tool.
	for _, note := range []string{"", "   "} {
		_, errMsg := callTool(t, "log_transaction", map[string]any{
			"type": "expense", "amount_paise": 10000, "account": "Cash", "note": note,
		})
		if errMsg == "" {
			t.Fatalf("log_transaction note %q was accepted; expected the note requirement", note)
		}
		if !strings.Contains(errMsg, "note") {
			t.Errorf("error %q does not name the note", errMsg)
		}
	}
}

// restore_transactions validates before any store touch: a blank id is
// rejected with nil store.
func TestRestoreTransactionRejectsBlankId(t *testing.T) {
	_, errMsg := callTool(t, "restore_transactions", map[string]any{"id": "   "})
	if errMsg == "" {
		t.Fatal("a blank id was accepted; expected the id requirement")
	}
}

// Unknown ids and live rows are rejected, not silent no-ops — through a
// test store, since existence is data-dependent.
func TestRestoreTransactionRejectsUnknownAndLive(t *testing.T) {
	withTestStore(t)
	_, errMsg := callTool(t, "restore_transactions", map[string]any{"id": "000000000000000000000000"})
	if errMsg == "" {
		t.Fatal("an unknown id was accepted")
	}
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "note": "t",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	_, errMsg = callTool(t, "restore_transactions", map[string]any{"id": logged.ID})
	if errMsg == "" {
		t.Fatal("restoring a live row was accepted; expected the not-deleted rejection")
	}
	if !strings.Contains(errMsg, "not deleted") {
		t.Errorf("error %q does not say the row is not deleted", errMsg)
	}
}

// A soft-deleted id is already deleted, not unknown — both dry-run and live
// delete name restore_transactions instead of reading as a typo.
func TestDeleteFlagsDeletedIdAsAlreadyDeleted(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "note": "t",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	if _, err := store.Delete(context.Background(), map[string]any{"id": logged.ID}); err != nil {
		t.Fatalf("flag: %v", err)
	}
	_, errMsg = callTool(t, "delete_transactions", map[string]any{"id": logged.ID, "dry_run": true})
	if errMsg == "" || !strings.Contains(errMsg, "already deleted") {
		t.Fatalf("dry-run re-delete: %q, want the already-deleted error", errMsg)
	}
	_, errMsg = callTool(t, "delete_transactions", map[string]any{"id": logged.ID, "dry_run": false})
	if errMsg == "" || !strings.Contains(errMsg, "already deleted") {
		t.Fatalf("live re-delete: %q, want the already-deleted error", errMsg)
	}
}

// A soft-deleted id reads as already-deleted on by-id query too — not as
// unknown (Match is live-only and would report 0 rows either way).
func TestQueryByIdFlagsDeletedIdAsAlreadyDeleted(t *testing.T) {
	withTestStore(t)
	text, errMsg := callTool(t, "log_transaction", map[string]any{
		"type": "expense", "amount_paise": 10000, "account": "Cash", "note": "t",
	})
	if errMsg != "" {
		t.Fatalf("log: %s", errMsg)
	}
	var logged struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &logged); err != nil || logged.ID == "" {
		t.Fatalf("log result has no id: %v (%s)", err, text)
	}
	if _, err := store.Delete(context.Background(), map[string]any{"id": logged.ID}); err != nil {
		t.Fatalf("flag: %v", err)
	}
	_, errMsg = callTool(t, "query_transactions", map[string]any{"id": logged.ID})
	if errMsg == "" || !strings.Contains(errMsg, "already deleted") {
		t.Fatalf("query by flagged id: %q, want the already-deleted error", errMsg)
	}
}
