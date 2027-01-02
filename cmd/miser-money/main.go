// Command miser-money is the multi-account money-management MCP server.
//
// Storage: MongoDB (money_accounts + money_transactions + money_budgets +
// money_categories; unflagged rows permanent, flagged rows TTL-removed 10
// days after flagging). Balances are derived from the ledger on every read — there is
// no stored running total and no multi-document writes. Runs over stdio for
// MCP clients.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"agento/internal/mcpschema"
	"agento/internal/money"
	"agento/internal/validate"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var store *money.Store

// fail reports a rejection as a protocol-level failure: IsError is set, so a
// client keying off the protocol sees the rejection instead of a successful
// call with prose to parse. The structured payload still carries ok:false
// plus the message for the agent.
func fail(err error) (*mcp.CallToolResult, map[string]any, error) {
	out := map[string]any{"ok": false, "error": err.Error()}
	b, _ := json.Marshal(out)
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
		StructuredContent: out,
	}, out, nil
}

// failMsg is fail for a formatted message — the single constructor for every
// explicit ok:false path, so no rejection can leak back as a success.
func failMsg(format string, args ...any) (*mcp.CallToolResult, map[string]any, error) {
	return fail(fmt.Errorf(format, args...))
}

func ok(payload map[string]any) (*mcp.CallToolResult, map[string]any, error) {
	payload["ok"] = true
	return nil, payload, nil
}

func result(out map[string]any) (*mcp.CallToolResult, map[string]any, error) {
	b, _ := json.Marshal(out)
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
		StructuredContent: out,
	}, out, nil
}

func today() string { return money.TodayIST() }

// Input types are named rather than inline so `schema_test.go` can infer the schema from
// the same types `AddTool` publishes. Fields without `omitempty` are advertised as
// required. (Handler-defaulted arguments like `log_transaction.date` and described-optional
// filters carry `omitempty`, so they stay out of the required set — that is what the tag
// is for.)
//
// Two kinds of "required" appear below and the difference matters:
//
//   - required because the server rejects the call without it (store validation)
//   - required because absence produces a SILENTLY wrong answer rather than an error —
//     `query_transactions` is the case in point: store.Query does no date validation, so
//     empty start/end builds `date >= "" && date <= ""` and returns nothing at all. That is
//     worse than a rejection, and required is the honest way to say so.
//
// And one tool has no required field at all, because its constraint is "at least one
// of" — `delete_transactions` (at least one filter). It is enforced server-side.
// Expressing that as `anyOf` would be more precise than this schema can be, and
// a constraint the caller cannot see is still better than one it sees wrongly.
type createAccountInput struct {
	// store.CreateAccount rejects an empty name.
	Name string `json:"name"`
	// Opening balance in paise (int64); 0 is a real starting balance.
	BalancePaise int64 `json:"balance_paise,omitempty"`
}

type listAccountsInput struct {
	// False by default: archived accounts stay hidden.
	IncludeArchived bool `json:"include_archived,omitempty"`
}

type archiveAccountInput struct {
	// A name or id hex (the hex goes in this same `name` field); trimmed and
	// resolved, so this one cannot be defaulted.
	Name string `json:"name"`
}

// getBalancesInput is empty on purpose: the tool takes no arguments, and naming it keeps
// the schema test able to assert that it stays empty.
type getBalancesInput struct{}

type logTransactionInput struct {
	Type string `json:"type"`
	// Integer paise (> 0). No floats cross the surface — the storage is
	// int64 paise, so the input is too.
	AmountPaise int64 `json:"amount_paise"`
	// NOT required: the store lowercases an empty category to "other", so an
	// absent category is never rejected. An *unknown* name is rejected — the
	// caller must learn that it does not exist — but marking the field required
	// would reject a call the server accepts (blank means "other").
	Category string `json:"category,omitempty"`
	// "account required" per the tool description.
	Account string `json:"account"`
	// Required only for a transfer, which a schema cannot express conditionally; the
	// store enforces it when type is transfer.
	SendingTo string `json:"sending_to,omitempty"`
	// Required (non-blank): the note is the human-readable identity of the row
	// (#664). Capped at 300 bytes like before.
	Note string `json:"note"`
	// The handler fills in today() when absent.
	Date string `json:"date,omitempty"`
	// Makes a retried call a no-op: the first write wins and the same id comes
	// back. Optional, so a caller that never retries need not supply one.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type queryTransactionsInput struct {
	// Fetch exactly one row by id, or list in a date range — one of the two
	// is required, and the server decides which. No single field is required.
	// An id addresses one row, so it cannot be combined with any other
	// filter (start/end/type/category/account) — "the entry I just logged"
	// must not turn into "every row like it" (same rule as delete by id).
	// Non-zero limit/offset are also rejected with id; the zero values are
	// the unset defaults and pass through. Every argument is trimmed
	// upfront, so whitespace-only filters/bounds count as absent — and a
	// whitespace-only id counts as absent too, falling through to
	// range-mode bounds validation.
	ID string `json:"id,omitempty"`
	// Required in range mode for the reason in the note above: the store does
	// not validate these, so absent bounds return nothing silently rather
	// than failing.
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
	// "Optional type/category/account filters."
	Type     string `json:"type,omitempty"`
	Category string `json:"category,omitempty"`
	Account  string `json:"account,omitempty"`
	// Range-mode order, two enums: sort_by names the field (date|amount) and
	// sort the direction (asc|desc). Blank means the defaults (date, asc).
	// Both are echoed in the response so the applied order is never a guess.
	// Like limit/offset, a non-blank value with id is rejected — a by-id fetch
	// is one row, and its order is fixed.
	SortBy string `json:"sort_by,omitempty"`
	Sort   string `json:"sort,omitempty"`
	// Page size in range mode; <=0 means the 100-row default, clamped to 500.
	// The store speaks limit<=0 as unlimited, but the handler never forwards
	// that — an unbounded MCP read is how full-history dumps happen.
	// By-id mode ignores paging defaults (limit/offset 0) and rejects any
	// non-zero paging args instead of silently dropping them.
	Limit int `json:"limit,omitempty"`
	// Page start in range mode; negative is rejected like a reversed range.
	// With id, any non-zero offset is rejected as a combination, not as a
	// paging typo.
	Offset int `json:"offset,omitempty"`
}

type deleteTransactionsInput struct {
	// Targets exactly one row. Cannot be combined with the filters below —
	// "the entry I just logged" must not turn into "every row like it".
	ID string `json:"id,omitempty"`
	// At least one filter (or id) is required, and the server rejects none — so no field
	// can be marked required without forbidding a legitimate combination.
	// Amount is a pointer so an explicit 0 is distinguishable from absent:
	// 0 would otherwise silently widen the filter (no zero-amount rows exist).
	AmountPaise *int64 `json:"amount_paise,omitempty"`
	Type        string `json:"type,omitempty"`
	Category    string `json:"category,omitempty"`
	Date        string `json:"date,omitempty"`
	Account     string `json:"account,omitempty"`
	// A pointer because nil is meaningful: nil means dry run, which is the safe
	// default for anything that deletes.
	DryRun *bool `json:"dry_run,omitempty"`
}

type restoreTransactionInput struct {
	// A soft-deleted transaction id hex. Unknown ids and live (never
	// deleted) rows are rejected, not silent no-ops.
	ID string `json:"id"`
}

type editTransactionInput struct {
	// A transaction id hex; the row must exist (a missing id is rejected,
	// not a silent 0, like delete by id).
	ID string `json:"id"`
	// Every edit field is optional: absent means leave it alone (note too —
	// null/absent means no change, "" or whitespace-only is rejected).
	// Amount is a pointer so an explicit
	// 0 is rejected, not mistaken for absent; at least one field must be
	// supplied or the call is rejected (a same-value supply succeeds with
	// changed:false).
	AmountPaise *int64  `json:"amount_paise,omitempty"`
	// Immutable once logged (#679): the stored type is accepted as a no-op
	// (the shipped app echoes it), any differing type is rejected.
	Type        string  `json:"type,omitempty"`
	Category    string  `json:"category,omitempty"`
	Account     string  `json:"account,omitempty"`
	SendingTo   string  `json:"sending_to,omitempty"`
	Date        string  `json:"date,omitempty"`
	Note        *string `json:"note,omitempty"`
}

type unarchiveAccountInput struct {
	// A name or id hex like archive_account (the hex goes in `name`).
	Name string `json:"name"`
}

// normalizeDayRange validates a start/end pair and returns it NORMALIZED, for two
// reasons that each produce a wrong answer rather than an error if skipped:
//
//   - empty or malformed bounds build a filter like `date >= "" && date <= ""`, which
//     matches nothing, so `query_transactions` returns zero transactions with no reason
//     given;
//   - a REVERSED pair is two individually valid dates and still matches nothing, so it
//     needs an explicit comparison. Lexicographic is safe here precisely because both
//     sides have been normalised to YYYY-MM-DD.
//
// It returns the normalized values because `validate.CheckDay` trims whitespace while
// `store.Query` compares raw strings: forwarding `" 2026-01-01 "` would pass validation and
// then match nothing at all.
//
// A schema `required` list cannot do any of this. It is a client-side hint, and a caller
// can send `"start": ""` explicitly and pass validation — so the check lives here, where it
// holds whatever the client believes. Errors are plain `error` values; handlers wrap them
// with `fail`, which is this package's MCP-result helper, not an error constructor.
func normalizeDayRange(what, start, end string) (string, string, error) {
	sd, err := validate.CheckDay(start)
	if err != nil {
		return "", "", fmt.Errorf("%s start: %w", what, err)
	}
	ed, err := validate.CheckDay(end)
	if err != nil {
		return "", "", fmt.Errorf("%s end: %w", what, err)
	}
	// Safe as a string compare: both sides are exactly YYYY-MM-DD by this point.
	if sd > ed {
		return "", "", fmt.Errorf("%s: start %s is after end %s — that range matches nothing",
			what, sd, ed)
	}
	return sd, ed, nil
}

// clampLimit maps the requested query page size to the applied one: absent
// or non-positive means the 100-row default, above 500 clamps to the cap.
// There is no unlimited MCP page — only Query itself accepts limit==0 for
// no cap (direct store use only).
func clampLimit(in int) int {
	if in <= 0 {
		return 100
	}
	if in > 500 {
		return 500
	}
	return in
}

// pageWindow reports whether more rows remain after this page and the offset
// to fetch them with. `next` is nil when done — always present as JSON null,
// never omitted — so a client can distinguish "last page" from a missing
// field. An exact-multiple page (count reaches total exactly) is not
// truncated: there is nothing after it.
func pageWindow(offset, count int, total int64) (truncated bool, next any) {
	if int64(offset+count) < total {
		return true, offset + count
	}
	return false, nil
}

func main() {
	var err error
	store, err = money.FromEnv()
	if err != nil {
		log.Fatalf("miser-money: %v", err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "miser-money", Version: "1.0.0"}, nil)
	registerTools(s)

	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "miser-money:", err)
		os.Exit(1)
	}
}

// registerTools attaches every tool to s. It is separate from main so a test can build the
// same server and call a handler without a live MongoDB — which is how the input
// validation below is verified as *wired up*, not merely as a function that behaves.
//
// `store` is the package variable, so a test that only exercises validation can leave it
// nil: a handler that reaches the store before validating panics, and that panic is the
// signal that the guard was removed.
func registerTools(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "create_account",
		Description: "Create a money account (e.g. Cash, HDFC Checking). name unique, trimmed, case-sensitive (Cash and cash are different accounts). Accounts have no type — name, balance and archived state only (#662), and the schema accepts no `type` argument. Optional opening balance seed in int64 paise in the same call (defaults to 0, so no separate funding entry is needed; stored once as the seed and changeable only via edit_account — later movement otherwise comes only from logged rows)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in createAccountInput) (*mcp.CallToolResult, map[string]any, error) {
			acct, err := store.CreateAccount(ctx, in.Name, in.BalancePaise)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "account": acct})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_accounts",
		Description: "List accounts with their current (derived) balances and ids. Hides archived accounts by default — pass include_archived=true to see them. Transaction rows reference accounts by id, so this is how an id maps back to a name."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listAccountsInput) (*mcp.CallToolResult, map[string]any, error) {
			rows, err := store.ListAccounts(ctx, in.IncludeArchived)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "accounts": rows})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "archive_account",
		Description: "Soft-delete an account (history stays queryable; blocked from new log_transaction writes — delete/edit still apply to its rows). `name` accepts a name or id hex (trimmed, so an _id from list_accounts round-trips); the stored name is echoed back, never the raw input. The name stays taken."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in archiveAccountInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front so the unknown-account error quotes the same
			// value the success path echoes and the store looked up.
			in.Name = strings.TrimSpace(in.Name)
			resolved, done, err := store.ArchiveAccount(ctx, in.Name)
			if err != nil {
				return fail(err)
			}
			if !done {
				return failMsg("unknown account '%s'", in.Name)
			}
			return result(map[string]any{"ok": true, "archived": resolved})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "unarchive_account",
		Description: "Restore an archived account so it accepts writes again (inverse of archive_account). `name` accepts a name or id hex (trimmed); the stored name is echoed back."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in unarchiveAccountInput) (*mcp.CallToolResult, map[string]any, error) {
			in.Name = strings.TrimSpace(in.Name)
			resolved, done, err := store.UnarchiveAccount(ctx, in.Name)
			if err != nil {
				return fail(err)
			}
			if !done {
				return failMsg("unknown account '%s'", in.Name)
			}
			return result(map[string]any{"ok": true, "unarchived": resolved})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "get_balances",
		Description: "Current per-account balances, derived from the ledger (including archived accounts), plus total across active accounts only — total is NOT the sum of the listed rows once anything is archived, unlike list_accounts which hides archived by default."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in getBalancesInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.Balances(ctx)
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "log_transaction",
		Description: "Log an income, expense, or transfer (a single write; the balance is derived from rows, so there is nothing to keep in sync). account required (case-sensitive exact name or id hex); sending_to required for transfers (name or id hex, like account, and must differ from the source — same-account transfers are rejected; forbidden on non-transfers except whitespace-only, which counts as absent); date YYYY-MM-DD defaults to today in IST (empty or whitespace-only also means today, unlike query's rejected empty bounds in range mode; must be a real calendar date — 2026-02-30 is rejected, like range-mode query — and padded dates are trimmed; a date after today in IST is rejected (today itself is allowed, and the boundary is the operator's calendar day, not UTC's), so no new future-dated row can be logged (an idempotency replay still returns its original row), while already-stored future-dated rows stay readable and editable and still count in balances and in any totals or budget window that covers them; unflagged rows never expire, so a past date stores with immediate balance effect and stays until flagged). category must exist (list_categories shows the live set; blank or whitespace-only = other; anything else is rejected). amount_paise is integer paise (> 0 — stored as int64 paise, and no floats cross the surface). note required (non-blank for all three types — missing or whitespace-only is rejected; capped at 300 bytes, cut on a UTF-8 boundary). idempotency_key (trimmed, max 200 bytes — a UUID is 36; longer is rejected; blank/whitespace-only means no key, each call logs anew) makes a retry a no-op; a payload mismatch is always rejected first (use a new key — restoring cannot fix it), and only a same-payload replay of a soft-deleted key is rejected naming restore_transactions (restore first, then retry) — use a new key for a new request; note differences are ignored on replay (first write wins, correction needs a new key). Returns the stored category/account/note (normalized, not the raw input) plus sending_to/sending_to_account for transfers; if the post-write re-read itself fails, ok stays true (the write succeeded — retrying without a key would double-log) and readback_error names the failure instead of silently omitting fields."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logTransactionInput) (*mcp.CallToolResult, map[string]any, error) {
			day := in.Date
			if strings.TrimSpace(day) == "" {
				day = today()
			}
			// Validated like the read path, so a non-calendar date never stores:
			// `CheckDay` trims + rejects bad format and impossible dates, and the
			// normalized value is what reaches the store and the echo below.
			var err error
			if day, err = validate.CheckDay(day); err != nil {
				return fail(fmt.Errorf("log_transaction date: %w", err))
			}
			// Future dates are rejected here like the store rejects them, but a
			// keyed call is left to the store: only it can tell a new write from
			// a replay of a row logged before this rule existed.
			if strings.TrimSpace(in.IdempotencyKey) == "" {
				if err := money.CheckWriteDay(day); err != nil {
					return fail(fmt.Errorf("log_transaction date: %w", err))
				}
			}
			// Normalized exactly like the store, so the echoed `type` equals the
			// stored row: without the trim, `type=" Expense "` stored `expense`
			// but returned `" expense "`.
			typ := strings.ToLower(strings.TrimSpace(in.Type))
			if in.AmountPaise <= 0 {
				return fail(fmt.Errorf("log_transaction amount_paise must be > 0 \u2014 got %d", in.AmountPaise))
			}
			// Required like amount, before any store touch (nil-store wiring):
			// missing or whitespace-only is rejected, never stored (#664).
			if strings.TrimSpace(in.Note) == "" {
				return failMsg("log_transaction note is required")
			}
			tid, created, err := store.Insert(ctx, day, in.AmountPaise, typ, in.Category, in.Account, in.SendingTo, in.Note, "log_transaction", in.IdempotencyKey)
			if err != nil {
				return fail(err)
			}
			// Read the stored row back by id so the result reports normalized
			// values (category lowercased, blank→other; account resolved from
			// hex; note truncated; both transfer legs) instead of the raw input.
			// If the re-read itself fails, ok stays true — the write succeeded
			// and retrying without a key would double-log — with readback_error
			// naming the failure instead of silently omitting fields.
			out := map[string]any{"ok": true, "id": tid, "date": day, "type": typ,
				"amount_paise": in.AmountPaise, "created": created}
			if rows, merr := store.Match(ctx, map[string]any{"id": tid}); merr != nil {
				out["readback_error"] = merr.Error()
			} else if len(rows) == 1 {
				out["category"] = rows[0]["category"]
				out["account"] = rows[0]["account"]
				if n, ok := rows[0]["note"]; ok {
					out["note"] = n
				}
				if st, ok := rows[0]["sending_to"]; ok {
					out["sending_to"] = st
				}
				if sta, ok := rows[0]["sending_to_account"]; ok {
					out["sending_to_account"] = sta
				}
			} else {
				out["readback_error"] = fmt.Sprintf("re-read by id %s returned %d rows", tid, len(rows))
			}
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "query_transactions",
		Description: "Fetch one transaction by id, or list transactions between start and end dates (YYYY-MM-DD inclusive, padded bounds trimmed like log/delete, start <= end; anything else is rejected rather than returning nothing. Bounds are plain calendar-day strings with no timezone conversion — pass IST dates to match how rows are stored (stored rows default to IST today). Give an id OR a start/end pair: an id addresses one row, so it cannot be combined with any other argument except the zero-valued paging defaults — whitespace-only filters/bounds count as absent, since every argument is trimmed upfront (an unknown id is rejected, not a silent empty page; an already-deleted id names restore_transactions instead of reading as unknown). The id itself is trimmed: a padded hex works, while a blank id counts as absent and falls through to range mode; without an id both bounds are required. A by-id fetch returns a fixed single-row envelope — count:1, total:1, limit:1, truncated:false, next_offset:null, and no sort keys (one row has no order). All paging and ordering below is range-mode only. In range mode, optional type/category/account filters (whitespace-only means absent); account is a case-sensitive exact name or id hex, unlike type/category — `cash` does not find `Cash` — and matches EITHER side of a transfer (sender or receiver), so a transfer appears under both accounts. Unknown type is rejected like a write (closed set — type names a fixed list); an unknown account/category filter is not a typo rejection — no row can carry it, so it returns the empty page (count 0), the same as a valid-but-empty query. Typo protection lives on the write path (log/edit reject unknown names). Paged: limit defaults to 100, clamped to 500; offset defaults to 0. Paging typos, in range mode: offset: -1 is rejected (a negative skip is a typo, not page 0); limit: 0 or negative silently means 100, not unlimited (check the echoed limit — expect 100); limit above 500 (e.g. 9999) silently clamps to 500 — check the echoed limit. Ordered: sort_by names the field (date|amount, default date), sort the direction (asc|desc, default asc); unknown values are rejected on both layers (schema enum first, then the store), and the applied pair is echoed in every range-mode response. The store trims and lowercases (blank/whitespace-only means the defaults), so direct store callers may send padded/cased values; over MCP the published schema enum is exact — omit a field to default it, and always send exact lowercase values when present — the tiebreak follows the direction (_id-asc with asc, _id-desc with desc) so paging with limit/offset stays deterministic either way. The response carries count (rows in this page — unlike total, which counts all matches), limit (the applied cap), total, truncated and next_offset so a short page is never mistaken for the end. There is no unlimited `query_transactions` page on MCP (delete dry-runs stay unbounded by design) — to read everything, repeat with offset = next_offset until truncated is false (next_offset is null then).",
		InputSchema: mcpschema.EnumSchema(queryTransactionsInput{},
			map[string][]string{"sort_by": money.TxSortFields, "sort": {"asc", "desc"}})},
		func(ctx context.Context, _ *mcp.CallToolRequest, in queryTransactionsInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front like delete's filters, so whitespace-only means
			// absent instead of an error.
			in.ID = strings.TrimSpace(in.ID)
			in.Start = strings.TrimSpace(in.Start)
			in.End = strings.TrimSpace(in.End)
			in.Type = strings.TrimSpace(in.Type)
			in.Category = strings.TrimSpace(in.Category)
			in.Account = strings.TrimSpace(in.Account)
			in.SortBy = strings.TrimSpace(in.SortBy)
			in.Sort = strings.TrimSpace(in.Sort)
			if in.ID != "" {
				if in.Start != "" || in.End != "" || in.Type != "" || in.Category != "" || in.Account != "" {
					return failMsg("id cannot be combined with start, end, type, category or account.")
				}
				// Paging args are filters on a range, not on a row: a non-zero
				// limit/offset with id is rejected rather than silently
				// dropped, so `{id, limit: 10}` fails loudly instead of
				// succeeding while ignoring what was asked for. Zero values
				// are the unset defaults and pass through. The order args are
				// the same class: one row has no order to choose.
				if in.Limit != 0 || in.Offset != 0 {
					return failMsg("id cannot be combined with limit or offset — a by-id fetch is a single row.")
				}
				if in.SortBy != "" || in.Sort != "" {
					return failMsg("id cannot be combined with sort_by or sort — a by-id fetch is a single row, in a fixed order.")
				}
				// Same already-deleted distinction as the delete path: Match
				// is live-only and would report a flagged id as unknown.
				if _, err := store.CheckID(ctx, in.ID); err != nil {
					return fail(err)
				}
				// CheckID validates the id up front (malformed and unknown
				// fail there, like delete/edit by id) — Match below is
				// live-only and would report a flagged id as unknown.
				rows, err := store.Match(ctx, map[string]any{"id": in.ID})
				if err != nil {
					return fail(err)
				}
				if len(rows) == 0 {
					return failMsg("unknown transaction id '%s'", in.ID)
				}
				return result(map[string]any{"ok": true, "count": 1, "total": int64(1),
					"truncated": false, "next_offset": nil, "limit": 1,
					"transactions": rows})
			}
			var typ, cat, acct *string
			if in.Type != "" {
				typ = &in.Type
			}
			if in.Category != "" {
				cat = &in.Category
			}
			if in.Account != "" {
				acct = &in.Account
			}
			start, end, err := normalizeDayRange("query_transactions", in.Start, in.End)
			if err != nil {
				return fail(err)
			}
			// Validated here so the error names the tool, then again in the
			// store for direct callers. Unknown values fail on both layers;
			// blank takes the documented default.
			sortBy, err := money.NormalizeSort("query_transactions", in.SortBy, money.TxSortFields[0], money.TxSortFields)
			if err != nil {
				return fail(err)
			}
			order, err := money.NormalizeOrder("query_transactions", in.Sort, "asc")
			if err != nil {
				return fail(err)
			}
			limit := clampLimit(in.Limit)
			if in.Offset < 0 {
				return fail(fmt.Errorf("query_transactions offset must be >= 0 — got %d", in.Offset))
			}
			rows, total, err := store.QuerySorted(ctx, start, end, typ, cat, acct, sortBy, order, limit, in.Offset)
			if err != nil {
				return fail(err)
			}
			truncated, next := pageWindow(in.Offset, len(rows), total)
			return result(map[string]any{"ok": true, "count": len(rows), "total": total,
				"truncated": truncated, "next_offset": next, "limit": limit,
				"sort_by": sortBy, "sort": order,
				"transactions": rows})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "delete_transactions",
		Description: "Delete transactions (soft delete: flagged rows stop contributing to balances, which are derived from what remains, and vanish from every ledger read immediately; the ttl_deleted_at index removes them for good 10 days after flagging — restore with restore_transactions inside that window). Target one row by id (trimmed — a padded hex works, like query) (and an already-deleted id names restore_transactions instead of reading as unknown) — or filter by amount_paise (integer paise > 0; an explicit 0 is rejected, not a wildcard)/type/category/date/account (whitespace-only means absent; account is a case-sensitive exact name or id hex, unlike type/category); dates are plain calendar-day strings with no timezone conversion — pass IST dates to match how rows are stored. id cannot be combined with filters. account matches EITHER side of a transfer, so deleting by account removes transfers where it only received; check dry_run first. Unknown type is rejected like a write (closed set); an unknown account/category matches nothing, so the dry run reports would_delete: 0 — the empty answer is the truth when no row can carry the name. dry_run=true (default) only reports what would go (uncapped by design — a dry run must show everything it would delete); pass dry_run=false to delete. A filter matching nothing — including an unknown account/category, which no row can carry — reports would_delete: 0 on a dry run and deleted: 0 on a live delete, exactly like a valid-but-empty filter; the dry run is the typo guard, so check it first."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteTransactionsInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed before the emptiness checks like the query bounds, so
			// whitespace-only means absent (not an "unknown account" error):
			// `account="   "` filters nothing instead of failing.
			in.ID = strings.TrimSpace(in.ID)
			in.Type = strings.TrimSpace(in.Type)
			in.Category = strings.TrimSpace(in.Category)
			in.Date = strings.TrimSpace(in.Date)
			in.Account = strings.TrimSpace(in.Account)
			filt := map[string]any{}
			if in.ID != "" {
				if in.AmountPaise != nil || in.Type != "" || in.Category != "" || in.Date != "" || in.Account != "" {
					return failMsg("id cannot be combined with amount_paise, type, category, date or account.")
				}
				// Distinguishes unknown from already-deleted before Match/Delete
				// (both are live-only and would report 0 either way): a flagged
				// id names restore_transactions instead of reading as a typo.
				if _, err := store.CheckID(ctx, in.ID); err != nil {
					return fail(err)
				}
				filt["id"] = in.ID
			} else {
				if in.AmountPaise != nil {
					// Rejected like writes: 0 is not a narrower filter (no
					// zero-amount rows exist), it would silently widen to
					// every row matching the remaining filters.
					if *in.AmountPaise <= 0 {
						return fail(fmt.Errorf("delete_transactions amount_paise must be > 0 — 0 means absent and cannot narrow a delete"))
					}
					filt["amount"] = *in.AmountPaise
				}
				if in.Type != "" {
					filt["type"] = in.Type
				}
				if in.Category != "" {
					filt["category"] = in.Category
				}
				if in.Date != "" {
					// Trimmed + calendar-validated like writes/reads: without this,
					// `date=" 2026-09-01 "` silently reports `would_delete: 0`
					// for a row that exists, and `2026-02-30` matches nothing
					// instead of being rejected.
					d, err := validate.CheckDay(in.Date)
					if err != nil {
						return fail(fmt.Errorf("delete_transactions date: %w", err))
					}
					filt["date"] = d
				}
				if in.Account != "" {
					filt["account"] = in.Account
				}
				if len(filt) == 0 {
					return failMsg("Provide id, or at least one of amount_paise, type, category, date, account.")
				}
			}
			dry := true
			if in.DryRun != nil {
				dry = *in.DryRun
			}
			// A non-existent id is rejected, not a silent 0: with id there is
			// no second signal, so 0 would read as "nothing to delete" for a
			// typo. Other filters may validly match nothing — including an
			// unknown account/category, which no row can carry (#619) — so
			// they keep the 0.
			byID := in.ID != ""
			if dry {
				rows, err := store.Match(ctx, filt)
				if err != nil {
					return fail(err)
				}
				if byID && len(rows) == 0 {
					return failMsg("unknown transaction id '%s'", in.ID)
				}
				return result(map[string]any{"ok": true, "dry_run": true,
					"would_delete": len(rows), "transactions": rows})
			}
			n, err := store.Delete(ctx, filt)
			if err != nil {
				return fail(err)
			}
			if byID && n == 0 {
				return failMsg("unknown transaction id '%s'", in.ID)
			}
			return result(map[string]any{"ok": true, "dry_run": false, "deleted": n})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "edit_transaction",
		Description: "Edit one transaction by id (the row changes in place; balances derive from rows, so no separate rebalance step exists and a move can never half-land). Required: id (trimmed — a padded hex works, like query; a missing id is rejected, not a silent 0). Optional: amount_paise (integer paise > 0; explicit 0 rejected), type (immutable once logged (#679): supplying the stored type is a no-op so read-then-edit keeps working; a differing type is rejected — blank/whitespace-only means no change, unknown rejected), category (normalized + validated like writes, except blank/whitespace-only means no change — pass explicit `other` to reset the category; unknown rejected), account/sending_to (trimmed; case-sensitive exact name or id hex like writes, unlike type/category; blank/whitespace-only means no change; a transfer requires sending_to unless the row already has a destination — edits on a transfer keep its legs unless a new destination is passed, and it must differ; forbidden on non-transfers except whitespace-only (counts as absent); moving a leg onto an archived account rejects, but resupplying the leg already on the row does not — it is not a move, so copying `account` from a query back into the edit keeps working), date (real YYYY-MM-DD calendar date, IST day like writes when supplied — empty/whitespace means no change, unlike log where it means today; changing it to a date after today in IST is rejected, while resupplying the row's stored date is allowed even for a legacy future-dated row; unflagged rows never expire, so any past date stays put), note (capped at 300 bytes like writes; null/absent means no change; \"\" or whitespace-only is rejected (#664) — the handler trims, unlike log which stores whitespace as-is). Absent means no change; at least one field must be supplied (a same-value supply succeeds with changed:false). Returns the edited row read back by id; if the re-read fails, `ok` stays true with `readback_error` (like log_transaction)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in editTransactionInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed before the emptiness checks like delete's filters, so
			// whitespace-only means absent (no change) instead of an error.
			in.ID = strings.TrimSpace(in.ID)
			if in.ID == "" {
				return failMsg("transaction id is required.")
			}
			in.Type = strings.TrimSpace(in.Type)
			in.Category = strings.TrimSpace(in.Category)
			in.Account = strings.TrimSpace(in.Account)
			in.SendingTo = strings.TrimSpace(in.SendingTo)
			in.Date = strings.TrimSpace(in.Date)
			var typ, cat, acct, dst, date, note *string
			if in.Type != "" {
				typ = &in.Type
			}
			if in.Category != "" {
				cat = &in.Category
			}
			if in.Account != "" {
				acct = &in.Account
			}
			if in.SendingTo != "" {
				dst = &in.SendingTo
			}
			if in.Date != "" {
				// Calendar-validated like delete's filter: a padded or
				// non-calendar date fails instead of storing. A future date
				// is checked by the store, which is the only layer that knows
				// the stored date: resupplying it must stay valid even for a
				// legacy future-dated row.
				d, err := validate.CheckDay(in.Date)
				if err != nil {
					return fail(fmt.Errorf("edit_transaction date: %w", err))
				}
				date = &d
			}
			// Null/absent means no change; "" or whitespace-only is rejected
			// (#664) — clearing the note would untitle the row. Trimmed like
			// everywhere else, before any store touch (nil-store wiring).
			if in.Note != nil {
				t := strings.TrimSpace(*in.Note)
				if t == "" {
					return failMsg("edit_transaction note must not be blank")
				}
				note = &t
			}
			if in.AmountPaise == nil && typ == nil && cat == nil && acct == nil && dst == nil && date == nil && note == nil {
				return failMsg("provide at least one of amount_paise, type, category, account, sending_to, date, note.")
			}
			changed, err := store.EditTransaction(ctx, in.ID, in.AmountPaise, typ, cat, acct, dst, date, note)
			if err != nil {
				return fail(err)
			}
			// Read the edited row back by id so the result reports stored
			// values (normalized, truncated, re-legged) instead of the input.
			out := map[string]any{"ok": true, "id": in.ID, "changed": changed}
			if rows, merr := store.Match(ctx, map[string]any{"id": in.ID}); merr != nil {
				out["readback_error"] = merr.Error()
			} else if len(rows) == 1 {
				out["transaction"] = rows[0]
			} else {
				out["readback_error"] = fmt.Sprintf("re-read by id %s returned %d rows", in.ID, len(rows))
			}
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "restore_transactions",
		Description: "Restore one soft-deleted transaction by id (trimmed — a padded hex works, like query; clears its deletedAt flag so it reads everywhere again; balances move back with no other write). Unknown ids and live rows are rejected. Flagged rows are removed for good 10 days after flagging by the ttl_deleted_at index — restore only works inside that window."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in restoreTransactionInput) (*mcp.CallToolResult, map[string]any, error) {
			in.ID = strings.TrimSpace(in.ID)
			if in.ID == "" {
				return failMsg("restore_transactions id is required.")
			}
			row, err := store.RestoreTransaction(ctx, in.ID)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "id": in.ID, "transaction": row})
		})

	registerAnalysisTools(s)
	registerBudgetTools(s)
	registerAccountLifecycleTools(s)
	registerCategoryTools(s)
}
