package main

// Money write surface for the app (#632): log/edit/delete transactions,
// account create/edit/archive, category and budget CRUD. Reads live in
// money.go; this file owns every mutation.
//
// Every handler mirrors the miser-money MCP verbs: JSON shapes first (a
// present non-string/non-integer is a type error, never an empty value —
// like MCP typed-decode), then MCP-order semantics (blank category before
// a bad month/limit), then the store, which re-validates existence → month
// → limit in MCP order. Error text matches the MCP verbs verbatim,
// including their tool-name prefixes and CheckDay date wording; the store
// is the shared backstop with identical text where the MCP defers to it.
// Field names, dry-run defaults and response shapes mirror the MCP verbs,
// modulo the canonical `id` (never `_id`, #433).
//
// Idempotency rides along for the app's retry path: log accepts an optional
// idempotency_key with exactly the MCP contract (same payload replays,
// different payload rejects). Writes are tagged source="app" so the audit
// log distinguishes surfaces; dry_run defaults to true on the three deletes
// that support it (transactions, categories, budgets), like their MCP twins.

import (
	"agento/internal/money"
	"agento/internal/validate"
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// registerMoneyWrites adds the mutation routes next to the money.go reads.
func registerMoneyWrites(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/money/transactions", moneyLogTransaction)
	mux.HandleFunc("PATCH /api/money/transactions/", moneyEditTransaction)
	mux.HandleFunc("DELETE /api/money/transactions/", moneyDeleteTransaction)
	mux.HandleFunc("POST /api/money/transactions/", moneyRestoreTransaction)
	mux.HandleFunc("GET /api/money/accounts", moneyListAccounts)
	mux.HandleFunc("POST /api/money/accounts", moneyCreateAccount)
	mux.HandleFunc("PATCH /api/money/accounts/", moneyEditAccount)
	mux.HandleFunc("POST /api/money/accounts/", moneyAccountAction)
	mux.HandleFunc("GET /api/money/categories", moneyListCategories)
	mux.HandleFunc("POST /api/money/categories", moneyCreateCategory)
	mux.HandleFunc("PATCH /api/money/categories", moneyRenameCategory)
	mux.HandleFunc("DELETE /api/money/categories", moneyDeleteCategory)
	mux.HandleFunc("GET /api/money/budgets", moneyListBudgets)
	mux.HandleFunc("POST /api/money/budgets", moneyCreateBudget)
	mux.HandleFunc("PATCH /api/money/budgets/", moneyUpdateBudget)
	mux.HandleFunc("DELETE /api/money/budgets/", moneyDeleteBudget)
	mux.HandleFunc("GET /api/money/budget-status", moneyBudgetStatus)
}

// validateDay trims and validates one YYYY-MM-DD bound the way the MCP
// budget_status verb does (normalizeDayRange), tool prefix included.
func validateDay(tool, name, raw string) (string, error) {
	day, err := validate.CheckDay(raw)
	if err != nil {
		return "", &money.StoreError{Msg: tool + " " + name + ": " + err.Error()}
	}
	return day, nil
}

// moneyIDTail pulls one trailing id segment out of a subtree pattern.
// No id segment at all (or anything deeper than one segment) is a 404 —
// wrong path. A blank/whitespace id is returned as-is so the caller can
// 422 with the MCP verb's exact blank-id text (MCP trims before validating,
// so whitespace-only counts as blank, never as unknown).
func moneyIDTail(w http.ResponseWriter, r *http.Request, prefix string) (string, bool) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if rest == "" {
		writeJSON(w, http.StatusNotFound, bson.M{"detail": "not found"})
		return "", false
	}
	if strings.Contains(rest, "/") {
		writeJSON(w, http.StatusNotFound, bson.M{"detail": "not found"})
		return "", false
	}
	return rest, true
}

// moneyPaiseField reads an integer-paise JSON number. Fractions and
// non-numbers are caller bugs, not roundable values (the tasks.go taskInt
// rule): they fail at the door with a 422 naming the field. Bounds are the
// caller's job — amounts must be positive, opening seeds may be negative —
// so each site states its own bound with the MCP/store message instead of
// this helper guessing one.
func moneyPaiseField(fields map[string]any, key string) (int64, bool, error) {
	v, ok := fields[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	var n int64
	switch t := v.(type) {
	case float64:
		if t != math.Trunc(t) {
			return 0, false, &money.StoreError{Msg: key + " must be an integer"}
		}
		n = int64(t)
	case int:
		n = int64(t)
	case int64:
		n = t
	default:
		return 0, false, &money.StoreError{Msg: key + " must be an integer"}
	}
	return n, true, nil
}

// moneyStrPtr maps a JSON string field to the store's edit pointer
// convention: absent or null means no change. Whether blank means no change
// or "clear" is per field (the note clears, everything else ignores blanks),
// so callers normalize before passing.
func moneyStrPtr(fields map[string]any, key string) (*string, bool, error) {
	v, ok := fields[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, false, &money.StoreError{Msg: key + " must be a string"}
	}
	return &s, true, nil
}

// legacyAccountType reports whether the body carries the pre-#662 account
// `type` as a real value (a non-blank string) and validates the shape of the
// field on the way, exactly like the old handler did: a present non-string is
// still `type must be a string`, and null or a blank string still means
// absent. Only a non-blank string counts as the legacy field, so a junk value
// cannot ride the ignore path and turn a 422 into a 200 (#662 review).
func legacyAccountType(w http.ResponseWriter, fields map[string]any) (bool, bool) {
	v, ok := fields["type"]
	if !ok || v == nil {
		return false, true
	}
	s, isStr := v.(string)
	if !isStr {
		writeMoneyErr(w, &money.StoreError{Msg: "type must be a string"})
		return false, false
	}
	return strings.TrimSpace(s) != "", true
}

// moneyStr reads one JSON string field. Absent/null yields "" (callers
// decide whether blank means missing, no-change or clear); a present
// non-string is a shape error, not an empty value — taskStrField would
// silently coerce 7 to "" and misreport "required", so every HTTP string
// read goes through here instead of taskStrField.
func moneyStr(w http.ResponseWriter, fields map[string]any, key string) (string, bool) {
	v, ok := fields[key]
	if !ok || v == nil {
		return "", true
	}
	s, ok := v.(string)
	if !ok {
		writeMoneyErr(w, &money.StoreError{Msg: key + " must be a string"})
		return "", false
	}
	return s, true
}

// moneyLogTransaction files one income, expense or transfer row. Date
// defaults to today in IST when blank; validation errors quote the MCP
// verbs verbatim (tool-prefixed CheckDay/amount text), and the store
// re-validates everything on write.
func moneyLogTransaction(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	// Every string field goes through the shape check first: a present
	// non-string is a type error, never an empty value (taskStrField would
	// coerce 7 to "" and misreport "required").
	dateRaw, ok := moneyStr(w, fields, "date")
	if !ok {
		return
	}
	typRaw, ok := moneyStr(w, fields, "type")
	if !ok {
		return
	}
	catRaw, ok := moneyStr(w, fields, "category")
	if !ok {
		return
	}
	acctRaw, ok := moneyStr(w, fields, "account")
	if !ok {
		return
	}
	dstRaw, ok := moneyStr(w, fields, "sending_to")
	if !ok {
		return
	}
	noteRaw, ok := moneyStr(w, fields, "note")
	if !ok {
		return
	}
	keyRaw, ok := moneyStr(w, fields, "idempotency_key")
	if !ok {
		return
	}
	amount, _, err := moneyPaiseField(fields, "amount_paise")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// MCP order (handleLogTransaction): date CheckDay first, then the
	// amount bound — so a bad date beats a bad amount, like the MCP.
	date := strings.TrimSpace(dateRaw)
	if date == "" {
		date = money.TodayIST()
	} else if d, derr := validate.CheckDay(date); derr != nil {
		// MCP-verbatim (tool-prefixed CheckDay), including the normalized
		// day for the echo below.
		writeMoneyErr(w, &money.StoreError{Msg: fmt.Sprintf("log_transaction date: %s", derr.Error())})
		return
	} else {
		// Echo the normalized day, like the MCP: padded input stores
		// trimmed, so it must read back trimmed.
		date = d
	}
	// Absent counts as zero, rejected here with the MCP's exact text
	// (handleLogTransaction pre-checks before the store, like here).
	if amount <= 0 {
		writeMoneyErr(w, &money.StoreError{Msg: fmt.Sprintf("log_transaction amount_paise must be > 0 — got %d", amount)})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	tid, created, err := store.Insert(ctx, date, amount,
		typRaw, catRaw, acctRaw, dstRaw, noteRaw,
		"app", keyRaw)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Echo the stored row back by id (normalized category/account, both
	// transfer legs) instead of the raw input — the MCP log_transaction
	// rule. A failed re-read still reports ok:true (the write landed;
	// retrying without a key would double-log) with readback_error naming
	// the failure instead of silently omitting fields.
	out := bson.M{"ok": true, "id": tid, "date": date,
		"type":         strings.ToLower(strings.TrimSpace(typRaw)),
		"amount_paise": amount, "created": created}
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
		out["readback_error"] = "re-read by id returned no rows"
	}
	writeJSON(w, http.StatusOK, out)
}

// moneyEditTransaction patches one row by id. Every field is optional and
// null/absent means no change; blank means no change except on note, where
// "" or whitespace-only clears it (trimmed first, like the MCP verb). At
// least one field must be supplied — the MCP verb rejects an empty edit
// with the same sentence (the store itself would succeed with
// changed:false).
func moneyEditTransaction(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id, ok := moneyIDTail(w, r, "/api/money/transactions/")
	if !ok {
		return
	}
	// Trimmed up front like the MCP verb: blank is the MCP "required"
	// error, padded input quotes trimmed everywhere downstream.
	id = strings.TrimSpace(id)
	if id == "" {
		writeMoneyErr(w, &money.StoreError{Msg: "transaction id is required."})
		return
	}
	// Hex shape (like the store's own parse): a malformed id is a 422
	// without opening any store.
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		writeMoneyErr(w, &money.StoreError{Msg: "'" + id + "' is not a transaction id"})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	var amount *int64
	if a, present, err := moneyPaiseField(fields, "amount_paise"); err != nil {
		writeMoneyErr(w, err)
		return
	} else if present {
		amount = &a
	}
	strField := func(key string, blankIsNil bool) (*string, error) {
		v, present, err := moneyStrPtr(fields, key)
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, nil
		}
		if blankIsNil && strings.TrimSpace(*v) == "" {
			return nil, nil
		}
		return v, nil
	}
	typ, err := strField("type", true)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	category, err := strField("category", true)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	account, err := strField("account", true)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	sendingTo, err := strField("sending_to", true)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	date, err := strField("date", true)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	if date != nil {
		// MCP-verbatim (handleEditTransaction wraps CheckDay with the tool
		// name); the normalized day is what stores. Checked before the
		// amount bound below, like the MCP (CheckDay in-handler, amount
		// bound in the store) — a bad date beats a bad amount.
		if d, derr := validate.CheckDay(*date); derr != nil {
			writeMoneyErr(w, &money.StoreError{Msg: fmt.Sprintf("edit_transaction date: %s", derr.Error())})
			return
		} else {
			date = &d
		}
	}
	if amount != nil && *amount <= 0 {
		// Store text, checked pre-store so a bad amount stays a DB-free
		// 422 (the MCP reaches the same text through the store).
		writeMoneyErr(w, &money.StoreError{Msg: "amount_paise must be positive"})
		return
	}
	// Note is the exception: null/absent means no change, but "" or
	// whitespace-only clears it — so the value is trimmed first (the MCP
	// edit_transaction rule), unlike log which stores whitespace as-is.
	note, notePresent, err := moneyStrPtr(fields, "note")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	var noteArg *string
	if notePresent {
		t := strings.TrimSpace(*note)
		noteArg = &t
	}
	if amount == nil && typ == nil && category == nil && account == nil &&
		sendingTo == nil && date == nil && noteArg == nil {
		// Same sentence as the MCP verb (the store would not reject this
		// at all — a same-value supply succeeds with changed:false).
		writeMoneyErr(w, &money.StoreError{Msg: "provide at least one of amount_paise, type, category, account, sending_to, date, note."})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	changed, err := store.EditTransaction(ctx, id, amount, typ, category, account, sendingTo, date, noteArg)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Echo the edited row back by id (normalized, re-legged) instead of the
	// input — the MCP edit_transaction rule, with the same ok:true +
	// readback_error fallback when the re-read itself fails.
	out := bson.M{"ok": true, "id": strings.TrimSpace(id), "changed": changed}
	rows, merr := store.Match(ctx, map[string]any{"id": strings.TrimSpace(id)})
	if merr != nil {
		out["readback_error"] = merr.Error()
	} else if len(rows) == 1 {
		out["transaction"] = moneyRowID(rows[0])
	} else {
		out["readback_error"] = "re-read by id returned no rows"
	}
	writeJSON(w, http.StatusOK, out)
}

// moneyDeleteTransaction flags one row by id (soft-delete, recoverable
// server-side for 10 days via restore; the app confirms first).
// ?dry_run= defaults to true (reports would_delete, deletes nothing — the
// MCP delete_transactions rule); pass dry_run=false to flag. Unknown,
// malformed and already-deleted ids fail as 422 naming the problem.
func moneyDeleteTransaction(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id, ok := moneyIDTail(w, r, "/api/money/transactions/")
	if !ok {
		return
	}
	// Trimmed up front like the MCP verb: a blank id means "no id", which
	// with no other filters is the MCP "provide at least one" error —
	// never an unknown id.
	id = strings.TrimSpace(id)
	if id == "" {
		writeMoneyErr(w, &money.StoreError{Msg: "Provide id, or at least one of amount_paise, type, category, date, account."})
		return
	}
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		writeMoneyErr(w, &money.StoreError{Msg: "'" + id + "' is not a transaction id"})
		return
	}
	dry := true
	if raw := strings.TrimSpace(r.URL.Query().Get("dry_run")); raw != "" {
		d, err := strconv.ParseBool(raw)
		if err != nil {
			writeMoneyErr(w, &money.StoreError{Msg: "dry_run must be true or false"})
			return
		}
		dry = d
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := store.CheckID(ctx, id); err != nil {
		writeMoneyErr(w, err)
		return
	}
	if dry {
		// The matched row rides along (the MCP dry-run reports rows, not
		// just a count), canonicalized like every other HTTP surface.
		matched, merr := store.Match(ctx, map[string]any{"id": strings.TrimSpace(id)})
		if merr != nil {
			writeMoneyErr(w, merr)
			return
		}
		var rows []any
		for _, m := range matched {
			rows = append(rows, moneyRowID(m))
		}
		if rows == nil {
			rows = []any{}
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "dry_run": true,
			"would_delete": len(rows), "transactions": rows})
		return
	}
	n, err := store.Delete(ctx, map[string]any{"id": strings.TrimSpace(id)})
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// No id here (the MCP live shape): the caller already holds it.
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "dry_run": false, "deleted": n})
}

// moneyRestoreTransaction clears one flagged row's deletedAt so it reads
// everywhere again (the MCP restore_transactions rule). Unknown ids and
// live rows are rejected.
func moneyRestoreTransaction(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/money/transactions/"), "/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[1] != "restore" {
		writeJSON(w, http.StatusNotFound, bson.M{"detail": "not found"})
		return
	}
	// Trimmed up front like the MCP verb: blank reports required (not a
	// malformed id, not a 404), and padded input quotes trimmed downstream.
	id := strings.TrimSpace(parts[0])
	if id == "" {
		writeMoneyErr(w, &money.StoreError{Msg: "restore_transactions id is required."})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	row, err := store.RestoreTransaction(ctx, id)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true,
		"id": id, "transaction": moneyRowID(row)})
}

// moneyRowID canonicalizes one store row for the app: `id` in place of
// `_id`, like the other money reads (#433). Handles both hex-string ids
// (accounts, Match rows) and raw ObjectIDs.
func moneyRowID(r bson.M) bson.M {
	switch id := r["_id"].(type) {
	case string:
		r["id"] = id
	case primitive.ObjectID:
		r["id"] = id.Hex()
	}
	delete(r, "_id")
	return r
}

// moneyListAccounts lists accounts with their derived balances. Archived
// rows are hidden by default — ?include_archived=true shows them, like the
// MCP list_accounts verb.
func moneyListAccounts(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	incl := false
	if raw := strings.TrimSpace(r.URL.Query().Get("include_archived")); raw != "" {
		d, err := strconv.ParseBool(raw)
		if err != nil {
			writeMoneyErr(w, &money.StoreError{Msg: "include_archived must be true or false"})
			return
		}
		incl = d
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rows, err := store.ListAccounts(ctx, incl)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	if rows == nil {
		rows = []bson.M{}
	}
	for _, a := range rows {
		moneyRowID(a)
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "accounts": rows})
}

// moneyCreateAccount opens one account. An account is a name, a balance and
// an archived flag — there is no type (#662), and a legacy client that still
// sends one gets it ignored (a non-string type stays a 422, so the field is
// still shape-checked). The opening seed is an integer that may be negative
// (e.g. an overdrawn starting point); fractions are rejected.
func moneyCreateAccount(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	nameRaw, ok := moneyStr(w, fields, "name")
	if !ok {
		return
	}
	name := strings.TrimSpace(nameRaw)
	if name == "" {
		writeMoneyErr(w, &money.StoreError{Msg: "account name is required"})
		return
	}
	// Read and discard: the field is gone, but a malformed value must not
	// become a silently ignored one. Order matches the old handler (name →
	// type → opening).
	if _, ok := legacyAccountType(w, fields); !ok {
		return
	}
	opening, _, err := moneyPaiseField(fields, "balance_paise")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	acct, err := store.CreateAccount(ctx, name, opening)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "account": moneyRowID(acct)})
}

// moneyEditAccount renames and/or reseeds one account by id or name. At least
// one of new_name/opening_balance_paise must be supplied (the MCP edit_account
// rule). `type` is gone (#662): a pre-9.23 app still sends it, so a type-only
// edit (a non-blank string `type`) is a compatibility no-op — the unchanged
// account comes back rather than a 422 for "nothing to change". The field is
// still shape-checked, so a non-string `type` remains a 422 and a null/blank
// one still means absent.
func moneyEditAccount(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id, ok := moneyIDTail(w, r, "/api/money/accounts/")
	if !ok {
		return
	}
	// Trimmed up front like the MCP verb: blank means the name is
	// missing, not unknown.
	id = strings.TrimSpace(id)
	if id == "" {
		writeMoneyErr(w, &money.StoreError{Msg: "edit_account name is required."})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	var name *string
	if v, present, err := moneyStrPtr(fields, "new_name"); err != nil {
		writeMoneyErr(w, err)
		return
	} else if present && strings.TrimSpace(*v) != "" {
		name = v
	}
	// The legacy field is shape-checked here (old order: new_name → type →
	// opening) but never applied; only a non-blank string counts as "the old
	// app sent its type", so `{"type": 7}`, `{"type": null}` and
	// `{"type": ""}` behave as before (422 / absent / absent).
	legacyType, ok := legacyAccountType(w, fields)
	if !ok {
		return
	}
	var opening *int64
	if o, present, err := moneyPaiseField(fields, "opening_balance_paise"); err != nil {
		writeMoneyErr(w, err)
		return
	} else if present {
		opening = &o
	}
	if name == nil && opening == nil {
		// A legacy type-only edit is a no-op, not an error: the account has
		// nothing left to change, and the old app's save button must still
		// succeed. Anything else is a genuinely empty edit — rejected before
		// any store touch, like every other pure validation.
		if !legacyType {
			// Same sentence as the MCP verb.
			writeMoneyErr(w, &money.StoreError{Msg: "provide at least one of new_name or opening_balance_paise."})
			return
		}
		store, ok := moneyStore(w)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		acct, err := store.GetAccount(ctx, id)
		if err != nil {
			writeMoneyErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, bson.M{"ok": true, "account": moneyRowID(acct)})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	acct, err := store.EditAccount(ctx, id, name, opening)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "account": moneyRowID(acct)})
}

// moneyAccountAction archives or unarchives one account by id or name:
// POST /api/money/accounts/{id}/archive (and .../unarchive). The stored
// name is echoed back, never the raw input (the MCP rule).
func moneyAccountAction(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/money/accounts/"), "/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || (parts[1] != "archive" && parts[1] != "unarchive") {
		writeJSON(w, http.StatusNotFound, bson.M{"detail": "not found"})
		return
	}
	// Trimmed up front like the MCP verbs. A blank name is NOT a 404 here:
	// it falls through to the store, which reports unknown account ''
	// exactly like the MCP path does for a blank name.
	name := strings.TrimSpace(parts[0])
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var archived bool
	if parts[1] == "archive" {
		var err error
		name, archived, err = store.ArchiveAccount(ctx, name)
		if err != nil {
			writeMoneyErr(w, err)
			return
		}
	} else {
		var err error
		name, archived, err = store.UnarchiveAccount(ctx, name)
		if err != nil {
			writeMoneyErr(w, err)
			return
		}
	}
	if !archived {
		writeMoneyErr(w, &money.StoreError{Msg: "unknown account '" + name + "'"})
		return
	}
	key := map[string]string{"archive": "archived", "unarchive": "unarchived"}[parts[1]]
	writeJSON(w, http.StatusOK, bson.M{"ok": true, key: name})
}

// moneyListCategories lists the user-managed category set (sorted,
// including the `other` blank fallback).
func moneyListCategories(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	cats, err := store.ListCategories(ctx)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	if cats == nil {
		cats = []string{}
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "categories": cats})
}

// moneyCreateCategory adds one category (trimmed, lowercased, unique — the
// MCP create_category rule; `other` cannot be created).
func moneyCreateCategory(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	nameRaw, ok := moneyStr(w, fields, "name")
	if !ok {
		return
	}
	if strings.TrimSpace(nameRaw) == "" {
		// Same sentence as the MCP verb (failMsg, with period).
		writeMoneyErr(w, &money.StoreError{Msg: "create_category name is required."})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	c, err := store.CreateCategory(ctx, nameRaw)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "category": c})
}

// moneyRenameCategory renames a category everywhere (registry plus every
// transaction and budget row carrying it), echoing the renamed counts.
func moneyRenameCategory(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodPatch {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	oldName, ok := moneyStr(w, fields, "name")
	if !ok {
		return
	}
	newName, ok := moneyStr(w, fields, "new_name")
	if !ok {
		return
	}
	if strings.TrimSpace(oldName) == "" || strings.TrimSpace(newName) == "" {
		// One combined check like the MCP verb (which never reaches the
		// store on blank input), not the store's per-side messages.
		writeMoneyErr(w, &money.StoreError{Msg: "update_category name and new_name are required."})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	to, ntxn, nbud, err := store.UpdateCategory(ctx, oldName, newName)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "category": to,
		"transactions_renamed": ntxn, "budgets_renamed": nbud})
}

// moneyDeleteCategory removes a category. Dry run is the default (reports
// reference counts, deletes nothing); a live delete of a referenced
// category needs reassign_to naming another existing category (the MCP
// delete_category rule). Query params: ?name= (required) &reassign_to=
// &dry_run= (default true — pass dry_run=false to delete).
func moneyDeleteCategory(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	q := r.URL.Query()
	if strings.TrimSpace(q.Get("name")) == "" {
		// MCP sentence (with period): the MCP verb rejects blanks before
		// the store, so matching the store text here would be the wrong
		// target.
		writeMoneyErr(w, &money.StoreError{Msg: "delete_category category is required."})
		return
	}
	dry := true
	if raw := strings.TrimSpace(q.Get("dry_run")); raw != "" {
		d, err := strconv.ParseBool(raw)
		if err != nil {
			writeMoneyErr(w, &money.StoreError{Msg: "dry_run must be true or false"})
			return
		}
		dry = d
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	c, ntxn, nbud, err := store.DeleteCategory(ctx, q.Get("name"), q.Get("reassign_to"), dry)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	out := bson.M{"ok": true, "dry_run": dry, "category": c,
		"transactions": ntxn, "budgets": nbud}
	if !dry {
		out["deleted"] = 1
	}
	writeJSON(w, http.StatusOK, out)
}

// moneyListBudgets lists budget rows, optionally windowed by month and/or
// pinned to one category. Blank filters mean open-ended (the MCP rule); an
// unknown category (or salary, which can never be budgeted) matches
// nothing. Rows carry the MCP list_budgets shape: id, category, month,
// limit, effective_now plus creation/update stamps.
func moneyListBudgets(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	q := r.URL.Query()
	monthFrom, monthTo, category := strings.TrimSpace(q.Get("month_from")),
		strings.TrimSpace(q.Get("month_to")), strings.TrimSpace(q.Get("category"))
	for _, m := range []string{monthFrom, monthTo} {
		if m != "" {
			if _, err := money.CheckBudgetMonth("list_budgets", m); err != nil {
				writeMoneyErr(w, err)
				return
			}
		}
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rows, err := store.ListBudgets(ctx, monthFrom, monthTo, category)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	out := make([]any, 0, len(rows))
	for _, b := range rows {
		out = append(out, bson.M{
			"id": b.ID, "category": b.Category, "month": b.Month,
			"monthly_limit_paise": b.MonthlyLimitPaise,
			"effective_now":       b.EffectiveNow,
			"createdAt":           b.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			"updatedAt":           b.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "rows": out})
}

// moneyCreateBudget files one (category, month) budget version with an
// integer-paise monthly limit.
func moneyCreateBudget(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	// MCP order is category → month → limit (handleCreateBudget calls
	// CheckBudgetCategory first), and the store enforces exactly that order
	// — so after the JSON shape checks below, everything flows straight to
	// the store: no HTTP pre-check can report a different field first.
	catRaw, ok := moneyStr(w, fields, "category")
	if !ok {
		return
	}
	moRaw, ok := moneyStr(w, fields, "month")
	if !ok {
		return
	}
	limit, _, err := moneyPaiseField(fields, "monthly_limit_paise")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	if strings.TrimSpace(catRaw) == "" {
		// Same sentence the store produces for a blank category
		// (requireCategory), so blank reports identically with or
		// without a database behind it.
		writeMoneyErr(w, &money.StoreError{Msg: "create_budget category is required"})
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	b, err := store.CreateBudget(ctx, catRaw, moRaw, limit)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Flat like the MCP verb (no budget envelope).
	writeJSON(w, http.StatusOK, bson.M{"ok": true,
		"id": b.ID, "category": b.Category, "month": b.Month,
		"monthly_limit_paise": b.MonthlyLimitPaise})
}

// moneyUpdateBudget replaces one budget version's monthly limit.
func moneyUpdateBudget(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id, ok := moneyIDTail(w, r, "/api/money/budgets/")
	if !ok {
		return
	}
	fields, ok := decodeTaskBody(w, r)
	if !ok {
		return
	}
	limit, _, err := moneyPaiseField(fields, "monthly_limit_paise")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Absent counts as zero, rejected below with the exact MCP/store text.
	if _, err := money.CheckBudgetLimit("update_budget", limit); err != nil {
		writeMoneyErr(w, err)
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	b, err := store.UpdateBudget(ctx, id, limit)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Flat like the MCP verb (no budget envelope).
	writeJSON(w, http.StatusOK, bson.M{"ok": true,
		"id": b.ID, "category": b.Category, "month": b.Month,
		"monthly_limit_paise": b.MonthlyLimitPaise})
}

// moneyDeleteBudget removes one budget version. Dry run is the default
// (reports what governs the month after removal, deletes nothing — the MCP
// delete_budget rule); pass ?dry_run=false to delete.
func moneyDeleteBudget(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	id, ok := moneyIDTail(w, r, "/api/money/budgets/")
	if !ok {
		return
	}
	dry := true
	if raw := strings.TrimSpace(r.URL.Query().Get("dry_run")); raw != "" {
		d, err := strconv.ParseBool(raw)
		if err != nil {
			writeMoneyErr(w, &money.StoreError{Msg: "dry_run must be true or false"})
			return
		}
		dry = d
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := store.DeleteBudget(ctx, id, dry)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	// Flat like the MCP verb: the row fields first, then the
	// falls-back-to description, then the dry-run marker.
	out := bson.M{"ok": true, "dry_run": res.DryRun,
		"id": res.Row.ID, "category": res.Row.Category, "month": res.Row.Month,
		"monthly_limit_paise": res.Row.MonthlyLimitPaise}
	if res.Unbudgeted {
		out["falls_back_to_month"] = nil
		out["falls_back_to_limit_paise"] = int64(0)
		out["unbudgeted"] = true
	} else {
		out["falls_back_to_month"] = res.FallsBackToMonth
		out["falls_back_to_limit_paise"] = res.FallsBackToLimit
		out["unbudgeted"] = false
	}
	if !dry {
		out["deleted"] = res.Deleted
	}
	writeJSON(w, http.StatusOK, out)
}

// moneyNil helpers keep the budget-status nulls null (absent limits stay
// absent, never zero) the way the MCP shapes them.
func moneyNilI64(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func moneyNilF64(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func moneyNilBool(v *bool) any {
	if v == nil {
		return nil
	}
	return *v
}

// moneyBudgetStatus answers the budget table for a window: per-category
// spend vs limit plus the flat footer. Start/end are required (the same
// range rule as the transactions read); categories is an optional
// comma-separated allow-list; sort_by/order default to remaining/asc like
// the MCP verb.
func moneyBudgetStatus(w http.ResponseWriter, r *http.Request) {
	if code, detail := authorize(r); code != 0 {
		writeJSON(w, code, bson.M{"detail": detail})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, bson.M{"detail": "method not allowed"})
		return
	}
	q := r.URL.Query()
	start, end := strings.TrimSpace(q.Get("start")), strings.TrimSpace(q.Get("end"))
	if start == "" || end == "" {
		writeJSON(w, http.StatusUnprocessableEntity, bson.M{"detail": "start and end (YYYY-MM-DD) are required"})
		return
	}
	// Same range normalization as the MCP budget_status verb, tool prefix
	// included, so the same input fails with the same text.
	var err error
	if start, err = validateDay("budget_status", "start", start); err != nil {
		writeMoneyErr(w, err)
		return
	}
	if end, err = validateDay("budget_status", "end", end); err != nil {
		writeMoneyErr(w, err)
		return
	}
	if start > end {
		// Safe as a string compare: both sides are exactly YYYY-MM-DD.
		writeMoneyErr(w, &money.StoreError{Msg: "budget_status: start " + start + " is after end " + end + " — that range matches nothing"})
		return
	}
	var cats []string
	if raw := strings.TrimSpace(q.Get("categories")); raw != "" {
		for _, c := range strings.Split(raw, ",") {
			if c = strings.TrimSpace(c); c != "" {
				cats = append(cats, c)
			}
		}
		// Trimmed, lowercased, deduped like the MCP filter, so
		// ?categories=Groceries matches what list_categories shows.
		cats = money.NormalizeCategories(cats)
	}
	sortBy, err := money.NormalizeSort("budget_status",
		strings.TrimSpace(q.Get("sort_by")), "remaining",
		[]string{"remaining", "used", "spend", "limit", "name"})
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	order, err := money.NormalizeOrder("budget_status", strings.TrimSpace(q.Get("order")), "asc")
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	store, ok := moneyStore(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := store.BudgetStatus(ctx, start, end, cats, sortBy, order)
	if err != nil {
		writeMoneyErr(w, err)
		return
	}
	rows := make([]any, 0, len(res.Rows))
	for _, row := range res.Rows {
		rows = append(rows, bson.M{
			"category": row.Category, "budgeted": row.Budgeted,
			"limit_paise": row.LimitPaise, "spend_paise": row.SpendPaise,
			"remaining_paise":       moneyNilI64(row.RemainingPaise),
			"used_pct":              moneyNilF64(row.UsedPct),
			"over_budget":           row.OverBudget,
			"projected_month_paise": moneyNilI64(row.ProjectedMonthPaise),
			"projected_over_budget": moneyNilBool(row.ProjectedOverBudget),
		})
	}
	days, _ := money.DaysBetween(start, end)
	writeJSON(w, http.StatusOK, bson.M{"ok": true, "start": start, "end": end,
		"days":               days,
		"categories_applied": res.CategoriesApplied,
		"sort_by":            res.SortBy, "order": res.Order,
		"categories":                   rows,
		"total_limit_paise":            res.TotalLimitPaise,
		"total_spend_paise":            res.TotalSpendPaise,
		"total_remaining_paise":        res.TotalRemainingPaise,
		"total_used_pct":               moneyNilF64(res.TotalUsedPct),
		"total_over_budget":            res.TotalOverBudget,
		"budgeted_categories":          res.BudgetedCategories,
		"total_unbudgeted_spend_paise": res.TotalUnbudgetedSpendPaise,
		"projection_basis":             res.ProjectionBasis,
	})
}
