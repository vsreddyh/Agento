package money

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agento/internal/mongo"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	mongoDrv "go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	// Intentionally ignores MONGODB_DB and uses `miser_test` unconditionally:
	// `go test ./...` runs packages in parallel and this helper calls db.Drop
	// on the whole database — sharing CI's `MONGODB_DB=ci_test` with reports
	// (which reads the env) would drop another suite's rows mid-run. So
	// `MONGODB_DB=miser_test go test ./internal/money` works, but the env var
	// is a no-op for this package; isolation holds because the name is hardcoded.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	db := c.Database("miser_test")
	_ = db.Drop(ctx)
	s, err := New(uri, "miser_test")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	if _, err := s.CreateAccount(ctx, "Cash", 0); err != nil {
		t.Fatalf("seed Cash: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = db.Drop(ctx)
	})
	_ = bson.M{}
	_ = mongoDrv.ErrNoDocuments
	return s
}

func balances(t *testing.T, s *Store) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	out, err := s.Balances(ctx)
	if err != nil {
		t.Fatalf("Balances: %v", err)
	}
	m := map[string]int64{}
	for _, a := range out["accounts"].([]bson.M) {
		name, _ := a["name"].(string)
		m[name] = paiseOf(a["balance_paise"])
	}
	return m
}

// inum reads an int64 paise field, failing the test on a type surprise.
func inum(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(int64)
	if !ok {
		t.Fatalf("want int64 paise, got %T (%v)", v, v)
	}
	return n
}

// Operator "today" is IST, not server UTC: a log at 00:30 IST must land on
// the user's date, not UTC's yesterday. IST has no DST, so the fixed zone is
// exact with no tzdata dependency — and these midnight-boundary cases pin
// that down with fixed instants instead of racing time.Now().
func TestTodayInHandlesMidnightBoundaries(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"2026-01-01T18:29:59Z", "2026-01-01"}, // 23:59:59 IST, still Jan 1
		{"2026-01-01T18:30:00Z", "2026-01-02"}, // 00:00 IST, already Jan 2
		{"2026-06-15T00:00:00Z", "2026-06-15"}, // 05:30 IST, same day
	} {
		in, err := time.Parse(time.RFC3339, tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := todayIn(IST, in); got != tc.want {
			t.Errorf("todayIn(IST, %s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

// Smoke test: TodayIST agrees with a UTC+5:30 shift of now. Both sides read
// the clock, so an IST-midnight tick between the two reads is accepted
// (either adjacent date is correct); anything else is a zone bug.
func TestTodayISTMatchesUTCPlus530(t *testing.T) {
	before := time.Now().UTC().Add(5*time.Hour + 30*time.Minute).Format("2006-01-02")
	got := TodayIST()
	after := time.Now().UTC().Add(5*time.Hour + 30*time.Minute).Format("2006-01-02")
	if got != before && got != after {
		t.Fatalf("TodayIST() = %s, want %s (or %s across a midnight tick)", got, before, after)
	}
}

func TestAccountsCRUD(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	created, err := s.CreateAccount(ctx, "HDFC", 100000)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// The echo reports the derived total under `balance`, like list/get —
	// the `openingBalance` storage field never surfaces.
	if inum(t, created["balance_paise"]) != 100000 {
		t.Fatalf("create echo balance %v, want 100000", created["balance_paise"])
	}
	if _, ok := created["openingBalance"]; ok {
		t.Fatalf("create echo leaks the storage field: %v", created["openingBalance"])
	}
	names := map[string]bool{}
	rows, _ := s.ListAccounts(ctx, false)
	for _, a := range rows {
		names[a["name"].(string)] = true
		if _, ok := a["openingBalance"]; ok {
			t.Fatalf("list row leaks the storage field: %v", a["openingBalance"])
		}
	}
	if !names["Cash"] || !names["HDFC"] {
		t.Fatalf("got %v", names)
	}
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err == nil {
		t.Fatal("expected duplicate error")
	}
	if _, ok, _ := s.ArchiveAccount(ctx, "HDFC"); !ok {
		t.Fatal("archive failed")
	}
	rows, _ = s.ListAccounts(ctx, false)
	for _, a := range rows {
		if a["name"] == "HDFC" {
			t.Fatal("archived visible")
		}
	}
	rows, _ = s.ListAccounts(ctx, true)
	found := false
	for _, a := range rows {
		if a["name"] == "HDFC" {
			found = true
		}
	}
	if !found {
		t.Fatal("archived missing with flag")
	}
}

func TestInsertBalances(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "HDFC", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-02", 500000, "income", "salary", "HDFC", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	b := balances(t, s)
	if b["HDFC"] != 100000-30000+500000 || b["Cash"] != 0 {
		t.Fatalf("got %v", b)
	}
}

func TestTransferBalances(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "Cash", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	b := balances(t, s)
	if b["HDFC"] != 80000 || b["Cash"] != 20000 {
		t.Fatalf("got %v", b)
	}
}

// A padded id-hex transfer receiver resolves like a padded account: `resolve`
// trims before hex-parse like `findAccount`, so `sending_to="  <hex>  "`
// finds the `_id` instead of looking up a name that equals the hex.
func TestTransferToPaddedIdHex(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAccounts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var cashID string
	for _, a := range rows {
		if a["name"] == "Cash" {
			cashID, _ = a["_id"].(string)
		}
	}
	if cashID == "" {
		t.Fatal("Cash has no id")
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "  "+cashID+"  ", "n", "", ""); err != nil {
		t.Fatalf("padded hex sending_to failed: %v", err)
	}
	if b := balances(t, s); b["HDFC"] != 80000 || b["Cash"] != 20000 {
		t.Fatalf("got %v", b)
	}
}

func TestTransferValidation(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	bad := []struct {
		typ, dst string
		extra    string
	}{
		{"transfer", "HDFC", ""}, // same source/dest
		{"transfer", "", ""},     // no sending_to
		{"transfer", "Nope", ""}, // unknown dest
		{"expense", "Cash", "x"}, // sending_to on non-transfer
	}
	for _, c := range bad {
		st := c.dst
		if c.extra != "" {
			st = "Cash"
		}
		if _, _, err := s.Insert(ctx, "2026-09-01", 10000, c.typ, "other", "HDFC", st, "n", "", ""); err == nil {
			t.Fatalf("expected error for %+v", c)
		}
	}
	if _, _, err := s.ArchiveAccount(ctx, "Cash"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "transfer", "other", "HDFC", "Cash", "n", "", ""); err == nil {
		t.Fatal("expected archived-dest error")
	}
	rows, _, err := s.Query(ctx, "2026-01-01", "2026-12-31", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("got %v %v", rows, err)
	}
	if b := balances(t, s); b["HDFC"] != 100000 {
		t.Fatalf("got %v", b)
	}
}

func TestBlankAccountRequiresSetup(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.accts.DeleteMany(ctx, bson.M{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "other", "", "", "n", "", ""); err == nil {
		t.Fatal("expected no-accounts error")
	} else if es := err.Error(); len(es) < 10 || !containsStr(es, "no accounts found") {
		t.Fatalf("got %v", err)
	}
	if _, err := s.CreateAccount(ctx, "Cash", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "other", "", "", "n", "", ""); err == nil {
		t.Fatal("expected account-required error")
	} else if !containsStr(err.Error(), "account is required") {
		t.Fatalf("got %v", err)
	}
	rows, _, err := s.Query(ctx, "2026-01-01", "2026-12-31", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("got %v %v", rows, err)
	}
}

func TestDeleteInvertsBalances(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "Cash", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	n, err := s.Delete(ctx, map[string]any{"category": "other"})
	if err != nil || n != 1 {
		t.Fatalf("got %d %v", n, err)
	}
	if b := balances(t, s); b["HDFC"] != 100000 || b["Cash"] != 0 {
		t.Fatalf("got %v", b)
	}
}

func TestEditTransactionAmountAdjustsBalance(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	tid, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	amt := int64(35000)
	changed, err := s.EditTransaction(ctx, tid, &amt, nil, nil, nil, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("got changed=%v err=%v", changed, err)
	}
	if b := balances(t, s); b["Cash"] != -35000 {
		t.Fatalf("got %v", b)
	}
	// Same-value edit is a no-op success: no error, changed=false.
	changed, err = s.EditTransaction(ctx, tid, &amt, nil, nil, nil, nil, nil, nil)
	if err != nil || changed {
		t.Fatalf("got changed=%v err=%v", changed, err)
	}
}

func TestEditTransactionMovesTransferLegs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount(ctx, "Savings", 0); err != nil {
		t.Fatal(err)
	}
	tid, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "Cash", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dst, amt := "Savings", int64(30000)
	changed, err := s.EditTransaction(ctx, tid, &amt, nil, nil, nil, &dst, nil, nil)
	if err != nil || !changed {
		t.Fatalf("got changed=%v err=%v", changed, err)
	}
	if b := balances(t, s); b["HDFC"] != 70000 || b["Cash"] != 0 || b["Savings"] != 30000 {
		t.Fatalf("got %v", b)
	}
}

func TestEditTransactionRejectsBadEdits(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	tid, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	badAmt := int64(-5)
	if _, err := s.EditTransaction(ctx, tid, &badAmt, nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("negative edit was accepted")
	}
	zero := int64(0)
	if _, err := s.EditTransaction(ctx, tid, &zero, nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("zero-amount edit was accepted")
	}
	toTransfer := "transfer"
	if _, err := s.EditTransaction(ctx, tid, nil, &toTransfer, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("type change was accepted")
	}
	dst := "Cash"
	if _, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, &dst, nil, nil); err == nil {
		t.Fatal("sending_to on a non-transfer was accepted")
	}
	bogus := "nope"
	if _, err := s.EditTransaction(ctx, tid, nil, nil, &bogus, nil, nil, nil, nil); err == nil {
		t.Fatal("unknown category edit was accepted")
	}
	if _, err := s.EditTransaction(ctx, "68fakeid0000000000000000", nil, nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("unknown id edit was accepted")
	}
	// Row untouched by the rejected edits.
	if b := balances(t, s); b["Cash"] != -10000 {
		t.Fatalf("got %v", b)
	}
}

// Resupplying the leg a row already sits on is not a move: it must work even
// when that account is archived, or the read-then-edit flow (copy `account`
// from a query back into the edit) breaks on exactly the rows the docs say
// stay editable. Moving the leg TO an archived account still rejects.
func TestEditTransactionKeepsArchivedLegWhenUnmoved(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	tid, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ArchiveAccount(ctx, "Cash"); err != nil {
		t.Fatal(err)
	}
	same := "Cash"
	note := "still archived"
	changed, err := s.EditTransaction(ctx, tid, nil, nil, nil, &same, nil, nil, &note)
	if err != nil {
		t.Fatalf("resupplying the archived leg rejected: %v", err)
	}
	if !changed {
		t.Fatal("note change on an archived leg reported no change")
	}
	if b := balances(t, s); b["Cash"] != -10000 {
		t.Fatalf("got %v — editing around an archived leg moved the balance", b)
	}
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ArchiveAccount(ctx, "HDFC"); err != nil {
		t.Fatal(err)
	}
	other := "HDFC"
	if _, err := s.EditTransaction(ctx, tid, nil, nil, nil, &other, nil, nil, nil); err == nil {
		t.Fatal("moving a leg onto an archived account was accepted")
	}
}

// A transaction's type is fixed once logged (#679): supplying the stored
// type stays a valid no-op (the shipped app echoes it on every edit), while
// a differing type is rejected before touching the row — no conversion can
// reinterpret a category filed under another type or collapse transfer legs.
func TestEditTransactionTypeIsImmutable(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount(ctx, "Savings", 0); err != nil {
		t.Fatal(err)
	}
	expense, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	toIncome := "income"
	if _, err := s.EditTransaction(ctx, expense, nil, &toIncome, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "edit_transaction type cannot be changed") {
		t.Fatalf("expense -> income: got %v", err)
	}
	toTransfer := "transfer"
	dst := "Savings"
	if _, err := s.EditTransaction(ctx, expense, nil, &toTransfer, nil, nil, &dst, nil, nil); err == nil || !strings.Contains(err.Error(), "edit_transaction type cannot be changed") {
		t.Fatalf("expense -> transfer: got %v", err)
	}
	bogus := "nope"
	if _, err := s.EditTransaction(ctx, expense, nil, &bogus, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "type must be one of") {
		t.Fatalf("unknown type: got %v", err)
	}
	// Same-value echo (including padded/case-varied spelling) is a no-op.
	sameExpense := " EXPENSE "
	if changed, err := s.EditTransaction(ctx, expense, nil, &sameExpense, nil, nil, nil, nil, nil); err != nil || changed {
		t.Fatalf("echoing stored type: changed=%v err=%v", changed, err)
	}
	// Fields valid for the row's one type still edit normally.
	newCat, note := "transport", "edited"
	if changed, err := s.EditTransaction(ctx, expense, nil, &sameExpense, &newCat, nil, nil, nil, &note); err != nil || !changed {
		t.Fatalf("edit on expense: changed=%v err=%v", changed, err)
	}
	rows, err := s.Match(ctx, map[string]any{"id": expense})
	if err != nil || len(rows) != 1 {
		t.Fatalf("re-read: %v %v", rows, err)
	}
	if rows[0]["type"] != "expense" || rows[0]["category"] != "transport" || rows[0]["note"] != "edited" {
		t.Fatalf("edited expense row: %v", rows[0])
	}
	if _, ok := rows[0]["sending_to"]; ok {
		t.Fatalf("expense gained sending_to: %v", rows[0])
	}

	// A transfer cannot become an expense either; its legs stay put.
	tid, _, err := s.Insert(ctx, "2026-09-02", 20000, "transfer", "other", "HDFC", "Savings", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	toExpense := "expense"
	sameDst := "Savings"
	if _, err := s.EditTransaction(ctx, tid, nil, &toExpense, nil, nil, &sameDst, nil, nil); err == nil || !strings.Contains(err.Error(), "edit_transaction type cannot be changed") {
		t.Fatalf("transfer -> expense: got %v", err)
	}
	if b := balances(t, s); b["HDFC"] != 80000 || b["Savings"] != 20000 {
		t.Fatalf("rejected edit moved legs: %v", b)
	}
	// The transfer's own destination still moves, with the stored type echoed.
	sameTransfer := "transfer"
	newDst := "Cash"
	if changed, err := s.EditTransaction(ctx, tid, nil, &sameTransfer, nil, nil, &newDst, nil, nil); err != nil || !changed {
		t.Fatalf("move transfer destination: changed=%v err=%v", changed, err)
	}
	if b := balances(t, s); b["HDFC"] != 80000 || b["Savings"] != 0 || b["Cash"] != 10000 {
		t.Fatalf("transfer legs after destination move: %v", b)
	}
}

func TestConcurrentInserts(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 20)
	for i := 0; i < 20; i++ {
		go func() {
			_, _, err := s.Insert(ctx, "2026-09-01", 1000, "income", "salary", "HDFC", "", "n", "", "")
			done <- err
		}()
	}
	for i := 0; i < 20; i++ {
		if err := <-done; err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	if b := balances(t, s); b["HDFC"] != 20000 {
		t.Fatalf("got %v", b)
	}
}

// Rows are permanent: there is no expiry surface at all — no `expiresAt`
// field, no TTL index — so a 2020 row is still here, queryable, with its
// balance leg intact. The migration in EnsureSchema also strips both from
// databases created by older builds (drops ttl_expiresAt, unsets the field).
func TestRowsNeverExpire(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatal(err)
	}
	old, _, err := s.Insert(ctx, "2020-01-01", 10000, "expense", "other", "HDFC", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Match(ctx, map[string]any{"id": old})
	if err != nil || len(rows) != 1 {
		t.Fatalf("re-read: %v %v", rows, err)
	}
	if _, ok := rows[0]["expiresAt"]; ok {
		t.Fatalf("row carries expiresAt %v — nothing reads it, nothing should write it", rows[0]["expiresAt"])
	}
	got, _, err := s.Query(ctx, "2020-01-01", "2020-12-31", nil, nil, nil, 0, 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d rows %v — the old row is gone with no delete", len(got), err)
	}
	if b := balances(t, s); b["HDFC"] != 90000 {
		t.Fatalf("got %v", b)
	}
	cur, err := s.txns.Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for cur.Next(ctx) {
		var spec bson.M
		if err := cur.Decode(&spec); err != nil {
			t.Fatal(err)
		}
		if name, _ := spec["name"].(string); name == "ttl_expiresAt" {
			t.Fatal("ttl_expiresAt index still exists — it would keep deleting rows")
		}
	}
	if err := cur.Err(); err != nil {
		t.Fatal(err)
	}
}

// Upgrade path: a database created by an older build still carries the
// ttl_expiresAt index and expiresAt fields. The first EnsureSchema after
// deploy must remove both — otherwise the retired index keeps deleting rows
// with no code referencing it. Seeds that legacy state, re-runs EnsureSchema
// (testStore already ran it once on a fresh DB), and asserts removal while
// the row itself survives. The seeded expiry is future-dated so the test
// never races a live TTL firing mid-run.
func TestEnsureSchemaDropsLegacyExpiry(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.txns.InsertOne(ctx, bson.M{"date": "2020-01-01", "amount": int64(100),
		"type": "expense", "category": "other", "note": "", "source": "mcp",
		"accountId": primitive.NewObjectID(),
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC()),
		"expiresAt": primitive.NewDateTimeFromTime(time.Now().UTC().AddDate(0, 0, 90))}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.txns.Indexes().CreateOne(ctx, mongoDrv.IndexModel{
		Keys:    bson.D{{Key: "expiresAt", Value: 1}},
		Options: options.Index().SetName("ttl_expiresAt").SetExpireAfterSeconds(0)}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	var doc bson.M
	if err := s.txns.FindOne(ctx, bson.M{"date": "2020-01-01"}).Decode(&doc); err != nil {
		t.Fatalf("legacy row missing after migration: %v", err)
	}
	if _, ok := doc["expiresAt"]; ok {
		t.Fatalf("expiresAt survived the migration: %v", doc["expiresAt"])
	}
	cur, err := s.txns.Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for cur.Next(ctx) {
		var spec bson.M
		if err := cur.Decode(&spec); err != nil {
			t.Fatal(err)
		}
		if name, _ := spec["name"].(string); name == "ttl_expiresAt" {
			t.Fatal("ttl_expiresAt index still exists — it would keep deleting rows")
		}
	}
	if err := cur.Err(); err != nil {
		t.Fatal(err)
	}
}

// A legacy account with surviving rows migrates to opening = stored − legs:
// the stored total already absorbed every leg, so subtracting the survivors
// recovers the seed. Balances() then re-adds them and lands back on the
// stored total.
func TestMigratedOpeningSubtractsSurvivingLegs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	res, err := s.accts.InsertOne(ctx, bson.M{"name": "Legacy",
		"balance": 100.5, "archived": false,
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())})
	if err != nil {
		t.Fatal(err)
	}
	legacyID, _ := res.InsertedID.(primitive.ObjectID)
	if _, err := s.txns.InsertOne(ctx, bson.M{"date": "2026-09-01", "amount": int64(1000),
		"type": "income", "category": "salary", "note": "", "source": "mcp",
		"accountId": legacyID,
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	var a bson.M
	if err := s.accts.FindOne(ctx, bson.M{"name": "Legacy"}).Decode(&a); err != nil {
		t.Fatal(err)
	}
	// Stored 100.50 absorbed a +10.00 income leg, so the seed was 90.50.
	if ob, ok := a["openingBalance"].(int64); !ok || ob != 9050 {
		t.Fatalf("openingBalance migrated to %v (%T), want int64 9050", a["openingBalance"], a["openingBalance"])
	}
	if b := balances(t, s); b["Legacy"] != 10050 {
		t.Fatalf("got %v — derived total must equal the pre-migration stored balance", b)
	}
}

func TestUnknownCategoryIsRejected(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "utilities", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("an unknown category was accepted; it used to be refiled under 'other'")
	} else if !containsStr(err.Error(), "does not exist") {
		t.Fatalf("got %v", err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "", "Cash", "", "n", "", ""); err != nil {
		t.Fatalf("blank category should still default to other: %v", err)
	}
}

// #664: the note is the row's human-readable identity, so every write —
// expense, income and transfer — rejects a missing or blank note. An edit
// that leaves the existing note untouched stays valid.
func TestNoteIsRequiredOnWrite(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 100000); err != nil {
		t.Fatalf("seed HDFC: %v", err)
	}
	for _, typ := range []string{"expense", "income", "transfer"} {
		dst := ""
		cat := "groceries"
		if typ == "transfer" {
			dst = "Cash"
			cat = "other"
		}
		for _, note := range []string{"", "   "} {
			if _, _, err := s.Insert(ctx, "2026-09-01", 1000, typ, cat, "HDFC", dst, note, "", ""); err == nil {
				t.Fatalf("%s with note %q was accepted; expected the note requirement", typ, note)
			} else if !containsStr(err.Error(), "note") {
				t.Fatalf("%s blank note: got %v, want a note error", typ, err)
			}
		}
	}
	id, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "groceries", "Cash", "", "kept", "", "")
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	// An edit that does not touch the note stays valid.
	if _, err := s.EditTransaction(ctx, id, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("noteless edit should stay valid: %v", err)
	}
	// Clearing the note is rejected, and the stored note survives.
	for _, blank := range []string{"", "   "} {
		n := blank
		if _, err := s.EditTransaction(ctx, id, nil, nil, nil, nil, nil, nil, &n); err == nil {
			t.Fatalf("clearing note to %q was accepted", blank)
		} else if !containsStr(err.Error(), "note") {
			t.Fatalf("clearing note: got %v, want a note error", err)
		}
	}
	rows, err := s.Match(ctx, map[string]any{"id": id})
	if err != nil || len(rows) != 1 || rows[0]["note"] != "kept" {
		t.Fatalf("rejected clear changed the stored note: %v %v", rows, err)
	}
}

func TestIdempotencyKeyMakesARetryANoOp(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	id1, created1, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "retry-1")
	if err != nil || !created1 {
		t.Fatalf("first: created=%v err=%v", created1, err)
	}
	id2, created2, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "retry-1")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if created2 {
		t.Fatal("the retry wrote a second row")
	}
	if id1 != id2 {
		t.Fatalf("retry returned %s, want the original %s", id2, id1)
	}
	if b := balances(t, s); b["Cash"] != -30000 {
		t.Fatalf("balance %v — the retry moved it", b)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
}

// An overlong key is rejected, never truncated: truncating to the cap makes a
// 201-byte key byte-identical to the 200-byte key that is its own prefix, so
// the unique index sees a duplicate and a genuinely different request is handed
// the first one's row as a "replay".
func TestOverlongIdempotencyKeyIsRejectedNotTruncated(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	atLimit := strings.Repeat("k", IdempotencyKeyMax)
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", "n", "", atLimit); err != nil {
		t.Fatalf("a key of exactly the limit must be accepted: %v", err)
	}
	over := atLimit + "X"
	if _, _, err := s.Insert(ctx, "2026-09-01", 9900, "expense", "other", "Cash", "", "n", "", over); err == nil {
		t.Fatal("an overlong key was accepted; it would collide with its own prefix")
	} else if !containsStr(err.Error(), "shorter key") {
		t.Fatalf("the error does not say how to fix it: %v", err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v — the overlong request wrote", len(rows), err)
	}
}

func TestUnarchiveRestoresWrites(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, ok, err := s.ArchiveAccount(ctx, "Cash"); err != nil || !ok {
		t.Fatalf("archive: %v %v", ok, err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("an archived account accepted a write")
	}
	if _, ok, err := s.UnarchiveAccount(ctx, "Cash"); err != nil || !ok {
		t.Fatalf("unarchive: %v %v", ok, err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", "n", "", ""); err != nil {
		t.Fatalf("unarchived account still refuses writes: %v", err)
	}
}

// Every other account path trims; archive/unarchive must too, or the same
// name succeeds in one tool and reports "unknown account" in another. They
// return the resolved name, never the raw input.
func TestArchiveUnarchiveTrimNamesLikeWrites(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if name, ok, err := s.ArchiveAccount(ctx, " Cash "); err != nil || !ok {
		t.Fatalf("padded archive missed: %v %v", ok, err)
	} else if name != "Cash" {
		t.Fatalf("archive echoed %q, want the stored name %q", name, "Cash")
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("a padded-archived account still accepts writes")
	}
	if _, ok, err := s.UnarchiveAccount(ctx, "  Cash  "); err != nil || !ok {
		t.Fatalf("padded unarchive missed: %v %v", ok, err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", " Cash ", "", "n", "", ""); err != nil {
		t.Fatalf("unarchived account still refuses padded writes: %v", err)
	}
}

func TestDeleteByIDLeavesSiblings(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	id1, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	n, err := s.Delete(ctx, map[string]any{"id": id1})
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v — the sibling went too", len(rows), err)
	}
	if b := balances(t, s); b["Cash"] != -30000 {
		t.Fatalf("balance %v", b)
	}
}

func TestMatchIsADryRun(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Match(ctx, map[string]any{"category": "groceries"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("matched %d, %v", len(rows), err)
	}
	if rows[0]["account"] != "Cash" {
		t.Fatalf("row has no account name: %v", rows[0])
	}
	after, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(after) != 2 {
		t.Fatalf("Match deleted rows: %d, %v", len(after), err)
	}
}

// Match by id resolves one row: the by-id query path and the delete/edit
// readbacks all funnel through here. A well-formed unknown id matches
// nothing (the handler rejects it); a malformed one fails in the filter.
func TestMatchByIdResolvesOneRow(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	tid, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.Match(ctx, map[string]any{"id": tid})
	if err != nil || len(rows) != 1 {
		t.Fatalf("matched %d, %v", len(rows), err)
	}
	if inum(t, rows[0]["amount_paise"]) != 10000 {
		t.Fatalf("matched the wrong row: %v", rows[0])
	}
	rows, err = s.Match(ctx, map[string]any{"id": "000000000000000000000000"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("unknown id matched %d, %v", len(rows), err)
	}
	if _, err := s.Match(ctx, map[string]any{"id": "nope"}); err == nil {
		t.Fatal("malformed id matched instead of failing")
	}
}

// A rupee-float delete filter converts to paise: Match on 10.1 finds the row
// stored as 1010. Inexact floats and strings fail instead of silently
// matching nothing.
func TestMatchFloatAmountConvertsToPaise(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 1010, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Match(ctx, map[string]any{"amount": 10.1})
	if err != nil || len(rows) != 1 {
		t.Fatalf("float-amount match got %d rows, %v", len(rows), err)
	}
	if _, err := s.Match(ctx, map[string]any{"amount": 10.555}); err == nil {
		t.Fatal("inexact-paise amount matched instead of failing")
	}
	if _, err := s.Match(ctx, map[string]any{"amount": "ten"}); err == nil {
		t.Fatal("string amount matched instead of failing")
	}
}

// Opening balances validate like every other write: 0.005 is rejected,
// not silently stored as 1 paise. Zero and negatives still pass exactness.
func TestCreateAccountStoresExactPaiseInteger(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// Paise are integers end to end: odd values store exactly, and negative
	// seeds (overdraft openings) stay allowed like before.
	if _, err := s.CreateAccount(ctx, "Dust", 1055); err != nil {
		t.Fatalf("1055-paise seed rejected: %v", err)
	}
	if _, err := s.CreateAccount(ctx, "Over", -500); err != nil {
		t.Fatalf("negative seed rejected: %v", err)
	}
	rows, err := s.ListAccounts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r["name"] == "Dust" && inum(t, r["balance_paise"]) != 1055 {
			t.Fatalf("balance %v, want exactly 1055", r["balance_paise"])
		}
		if r["name"] == "Over" && inum(t, r["balance_paise"]) != -500 {
			t.Fatalf("balance %v, want exactly -500", r["balance_paise"])
		}
	}
}

func TestQueryNamesItsAccounts(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "Cash", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
	if rows[0]["account"] != "HDFC" || rows[0]["sending_to_account"] != "Cash" {
		t.Fatalf("names missing from the row: %v", rows[0])
	}
	accts, err := s.ListAccounts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accts {
		if id, _ := a["_id"].(string); id == "" {
			t.Fatalf("account %v has no id", a["name"])
		}
	}
}

// Query must return hex `_id`s so the documented `delete by id` workflow is
// reachable from a query: without this, `delete_transactions id=<queried id>`
// cannot be built from `query_transactions` output.
func TestQueryReturnsIdsForDeleteById(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
	id, _ := rows[0]["_id"].(string)
	if id == "" {
		t.Fatalf("query row has no _id: %v", rows[0])
	}
	n, err := s.Delete(ctx, map[string]any{"id": id})
	if err != nil || n != 1 {
		t.Fatalf("delete by queried id %q: deleted %d, %v", id, n, err)
	}
}

// Writes lowercase category/type; reads must normalize the same way, or
// `query category=Groceries` silently matches nothing logged as `groceries`.
func TestFiltersAreCaseInsensitiveLikeWrites(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	upperType, upperCat := "Expense", "Groceries"
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", &upperType, &upperCat, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("case-insensitive query got %d rows, %v", len(rows), err)
	}
	matched, err := s.Match(ctx, map[string]any{"category": "Groceries", "type": "Expense"})
	if err != nil || len(matched) != 1 {
		t.Fatalf("case-insensitive match got %d rows, %v", len(matched), err)
	}
	n, err := s.Delete(ctx, map[string]any{"category": "GROCERIES"})
	if err != nil || n != 1 {
		t.Fatalf("case-insensitive delete got %d, %v", n, err)
	}
}

// The same idempotency key with a different payload must fail, not return the
// old row as a false "replay".
func TestIdempotencyKeyRejectsDifferentPayload(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "same-key"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name                string
		date                string
		amount              int64
		typ, cat, acct, dst string
	}{
		{"different amount", "2026-09-01", 99900, "expense", "groceries", "Cash", ""},
		{"different date", "2026-09-02", 30000, "expense", "groceries", "Cash", ""},
		{"different category", "2026-09-01", 30000, "expense", "bills", "Cash", ""},
		{"different type", "2026-09-01", 30000, "income", "groceries", "Cash", ""},
	}
	for _, c := range cases {
		if _, _, err := s.Insert(ctx, c.date, c.amount, c.typ, c.cat, c.acct, c.dst, "n", "", "same-key"); err == nil {
			t.Fatalf("%s was accepted under a reused key; expected a mismatch rejection", c.name)
		} else if !containsStr(err.Error(), "idempotency_key") {
			t.Fatalf("%s error %q does not name the key", c.name, err)
		}
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("reused key wrote extra rows: %d, %v", len(rows), err)
	}
	if b := balances(t, s); b["Cash"] != -30000 {
		t.Fatalf("balance %v — the mismatched retry moved it", b)
	}
}

// Notes cap at 300 bytes on a UTF-8 boundary, never mid-rune: a naive s[:300]
// can split a multi-byte character and store invalid bytes.
func TestLongNoteTruncatesOnUTF8Boundary(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	long := strings.Repeat("é", 200) // 400 bytes, 200 runes
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", long, "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
	note, _ := rows[0]["note"].(string)
	if len(note) > 300 {
		t.Fatalf("note is %d bytes, over the 300-byte cap", len(note))
	}
	if !validString(note) {
		t.Fatal("truncated note is not valid UTF-8: cut mid-rune")
	}
}

// A non-calendar date must fail like the read path rejects it: `2026-02-30`
// matches YYYY-MM-DD but is not a real date, so the write is invalid —
// unlike a bad bound, which the query would silently match nothing on.
func TestInsertRejectsNonCalendarDate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-02-30", 1000, "expense", "other", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("non-calendar date was stored; the query bounds reject it")
	} else if !containsStr(err.Error(), "real calendar date") {
		t.Fatalf("error %q does not explain the calendar problem", err)
	}
	if _, _, err := s.Insert(ctx, " 2026-09-01 ", 1000, "expense", "other", "Cash", "", "n", "", ""); err != nil {
		t.Fatalf("padded date should trim like reads: %v", err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("padded write not stored trimmed: %d rows, %v", len(rows), err)
	}
	if fmt.Sprint(rows[0]["date"]) != "2026-09-01" {
		t.Fatalf("stored date %q is not trimmed", rows[0]["date"])
	}
}

// #662: accounts have no type. A row written by an older build still holds
// the field, so EnsureSchema drops it from storage (dropAccountTypes) —
// reads never strip anything, because post-migration there is nothing left
// to strip.
func TestAccountTypeDroppedByMigration(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	created, err := s.CreateAccount(ctx, "Fresh", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := created["type"]; ok {
		t.Fatalf("create echo carries a type: %v", created["type"])
	}
	// A row written before #662, still holding the old field.
	if _, err := s.accts.InsertOne(ctx, bson.M{"name": "Legacy", "type": "bank",
		"openingBalance": int64(1000), "archived": false,
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	var stored bson.M
	if err := s.accts.FindOne(ctx, bson.M{"name": "Legacy"}).Decode(&stored); err != nil {
		t.Fatal(err)
	}
	if _, ok := stored["type"]; ok {
		t.Fatalf("type survived the migration in storage: %v", stored)
	}
	rows, err := s.ListAccounts(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, a := range rows {
		if _, ok := a["type"]; ok {
			t.Fatalf("list row %v carries a type", a["name"])
		}
		if a["name"] == "Legacy" {
			seen = true
			if inum(t, a["balance_paise"]) != 1000 {
				t.Fatalf("legacy balance = %v, want 1000", a["balance_paise"])
			}
		}
	}
	if !seen {
		t.Fatal("legacy row missing from list_accounts")
	}
	// Balances carry none either: the field is gone from storage, not just
	// from the one surface the app lists accounts from.
	bal, err := s.Balances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range bal["accounts"].([]bson.M) {
		if _, ok := a["type"]; ok {
			t.Fatalf("balances row %v carries a type", a["name"])
		}
	}
}

// The account filter matches EITHER side of a transfer by design ($or on
// accountId/sending_to): document it and pin it, so a delete-by-account of
// the receiver does not surprise.
func TestAccountFilterMatchesEitherSideOfTransfer(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 20000, "transfer", "other", "HDFC", "Cash", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	receiver := "Cash"
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, &receiver, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("receiver-side query got %d rows, %v", len(rows), err)
	}
	matched, err := s.Match(ctx, map[string]any{"account": "Cash"})
	if err != nil || len(matched) != 1 {
		t.Fatalf("receiver-side match got %d rows, %v", len(matched), err)
	}
}

// The delete date filter trims like writes/reads: a padded filter finds what
// `log_transaction` stored trimmed instead of reporting `would_delete: 0`.
func TestDeleteDateFilterTrimsLikeWrites(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Match(ctx, map[string]any{"date": " 2026-09-01 "})
	if err != nil || len(rows) != 1 {
		t.Fatalf("padded delete filter matched %d rows, %v", len(rows), err)
	}
}

// Paise storage is exact: three 10-paise writes total exactly 30 paise.
// With float64 storage the balance compared as -0.30000000000000004 != -0.3.
func TestPaiseArithmeticIsExact(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, _, err := s.Insert(ctx, "2026-09-01", 10, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if b := balances(t, s); b["Cash"] != -30 {
		t.Fatalf("balance %v, want exactly -30", b)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
	for _, r := range rows {
		if inum(t, r["amount_paise"]) != 10 {
			t.Fatalf("amount %v, want exactly 10", r["amount_paise"])
		}
	}
}

func TestIntegerPaiseRoundTrips(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// Paise are integers end to end: no float crosses the surface, so there
	// is nothing to round — odd values like 1055 store and read back exactly.
	if _, _, err := s.Insert(ctx, "2026-09-01", 1055, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("got %d rows, %v", len(rows), err)
	}
	if inum(t, rows[0]["amount_paise"]) != 1055 {
		t.Fatalf("amount %v, want exactly 1055", rows[0]["amount_paise"])
	}
	if b := balances(t, s); b["Cash"] != -1055 {
		t.Fatalf("balance %v, want exactly -1055", b)
	}
}

func TestNonPositiveAmountsAreRejected(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// Paise are integers end to end, so sub-paise input is unrepresentable by
	// construction; the only invalid amounts are zero and negative.
	if _, _, err := s.Insert(ctx, "2026-09-01", 0, "expense", "other", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("a zero amount was stored; zero means absent and cannot narrow a delete")
	} else if !containsStr(err.Error(), "positive") {
		t.Fatalf("error %q does not demand a positive amount", err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", -5, "expense", "other", "Cash", "", "n", "", ""); err == nil {
		t.Fatal("a negative amount was stored")
	}
	// The 1-paise minimum stores and reads back exactly.
	if _, _, err := s.Insert(ctx, "2026-09-01", 1, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatalf("1-paise amount rejected: %v", err)
	}
}

// Legacy float-rupee docs migrate to int64 paise on EnsureSchema, idempotently:
// the filter matches doubles and decimals only (ints are already paise),
// so reruns and fresh databases find nothing.
func TestLegacyFloatDocsMigrateToPaise(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.accts.InsertOne(ctx, bson.M{"name": "Legacy",
		"balance": 100.5, "archived": false,
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.txns.InsertOne(ctx, bson.M{"date": "2026-09-01", "amount": 10.1,
		"type": "expense", "category": "groceries", "note": "", "source": "mcp",
		"accountId": primitive.NewObjectID(),
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	// A stray Decimal128 converts exactly like a double, not left behind.
	dec, err := primitive.ParseDecimal128("3.02")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.txns.InsertOne(ctx, bson.M{"date": "2026-09-02", "amount": dec,
		"type": "expense", "category": "bills", "note": "", "source": "mcp",
		"accountId": primitive.NewObjectID(),
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	// Legacy sub-paise dust (allowed by the old amount<=0 check) floors to
	// the 1-paise minimum instead of becoming a 0 row the new code calls
	// invalid and the tool cannot delete by amount.
	if _, err := s.txns.InsertOne(ctx, bson.M{"date": "2026-09-03", "amount": 0.004,
		"type": "expense", "category": "groceries", "note": "", "source": "mcp",
		"accountId": primitive.NewObjectID(),
		"createdAt": primitive.NewDateTimeFromTime(time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	var a bson.M
	if err := s.accts.FindOne(ctx, bson.M{"name": "Legacy"}).Decode(&a); err != nil {
		t.Fatal(err)
	}
	if ob, ok := a["openingBalance"].(int64); !ok || ob != 10050 {
		t.Fatalf("openingBalance migrated to %v (%T), want int64 10050", a["openingBalance"], a["openingBalance"])
	}
	if _, ok := a["balance"]; ok {
		t.Fatalf("legacy `balance` field survived the migration: %v", a["balance"])
	}
	var txn bson.M
	if err := s.txns.FindOne(ctx, bson.M{"date": "2026-09-01"}).Decode(&txn); err != nil {
		t.Fatal(err)
	}
	if amt, ok := txn["amount"].(int64); !ok || amt != 1010 {
		t.Fatalf("amount migrated to %v (%T), want int64 1010", txn["amount"], txn["amount"])
	}
	var decTxn bson.M
	if err := s.txns.FindOne(ctx, bson.M{"date": "2026-09-02"}).Decode(&decTxn); err != nil {
		t.Fatal(err)
	}
	if amt, ok := decTxn["amount"].(int64); !ok || amt != 302 {
		t.Fatalf("decimal amount migrated to %v (%T), want int64 302", decTxn["amount"], decTxn["amount"])
	}
	var dustTxn bson.M
	if err := s.txns.FindOne(ctx, bson.M{"date": "2026-09-03"}).Decode(&dustTxn); err != nil {
		t.Fatal(err)
	}
	if amt, ok := dustTxn["amount"].(int64); !ok || amt != 1 {
		t.Fatalf("sub-paise amount migrated to %v (%T), want int64 1 (floored, never 0)", dustTxn["amount"], dustTxn["amount"])
	}
	// No zero-amount rows exist post-migration, so the tool's 0-rejection
	// ("no zero rows exist") holds on migrated DBs too.
	n, err := s.txns.CountDocuments(ctx, bson.M{"amount": 0})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("migration left %d zero-amount rows, which the tool cannot delete by amount", n)
	}
	// The floored row reads back as 0.01 rupees and is matchable by its
	// paise value.
	matched, err := s.Match(ctx, map[string]any{"amount": int64(1)})
	if err != nil || len(matched) != 1 {
		t.Fatalf("paise-1 match got %d rows, %v", len(matched), err)
	}
	if inum(t, matched[0]["amount_paise"]) != 1 {
		t.Fatalf("floored row reads back as %v, want 1", matched[0]["amount_paise"])
	}
	// Idempotent: a second run changes nothing and errors nothing.
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("second EnsureSchema: %v", err)
	}
	// New writes compose with migrated balances exactly.
	if _, _, err := s.Insert(ctx, "2026-09-02", 50, "expense", "other", "Legacy", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAccounts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r["name"] == "Legacy" && inum(t, r["balance_paise"]) != 10000 {
			t.Fatalf("balance %v, want exactly 10000", r["balance_paise"])
		}
	}
}

// Pagination slices by date order with a stable _id tiebreak, and reports
// the unpaged total so a short page is never mistaken for the end.
// limit==0 means no cap (offset still applies); negative limits are rejected
// like negative offsets.
func TestQueryPaginationSlicesAndTotals(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for i := 1; i <= 5; i++ {
		day := fmt.Sprintf("2026-09-%02d", i)
		if _, _, err := s.Insert(ctx, day, int64(i*10000), "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	rows, total, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 0)
	if err != nil || len(rows) != 2 || total != 5 {
		t.Fatalf("page 1: got %d rows total %d, %v", len(rows), total, err)
	}
	if fmt.Sprint(rows[0]["date"]) != "2026-09-01" || fmt.Sprint(rows[1]["date"]) != "2026-09-02" {
		t.Fatalf("page 1 order wrong: %v, %v", rows[0]["date"], rows[1]["date"])
	}
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 2)
	if err != nil || len(rows) != 2 || total != 5 {
		t.Fatalf("page 2: got %d rows total %d, %v", len(rows), total, err)
	}
	if fmt.Sprint(rows[0]["date"]) != "2026-09-03" || fmt.Sprint(rows[1]["date"]) != "2026-09-04" {
		t.Fatalf("page 2 order wrong: %v, %v", rows[0]["date"], rows[1]["date"])
	}
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 4)
	if err != nil || len(rows) != 1 || total != 5 {
		t.Fatalf("page 3: got %d rows total %d, %v", len(rows), total, err)
	}
	if fmt.Sprint(rows[0]["date"]) != "2026-09-05" {
		t.Fatalf("page 3 row %v, want 2026-09-05", rows[0]["date"])
	}
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 5)
	if err != nil || len(rows) != 0 || total != 5 {
		t.Fatalf("past-end page: got %d rows total %d, %v", len(rows), total, err)
	}
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 5 || total != 5 {
		t.Fatalf("unlimited: got %d rows total %d, %v", len(rows), total, err)
	}
	// Offset applies without a limit: limit 0 means no cap, not restart.
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 2)
	if err != nil || len(rows) != 3 || total != 5 {
		t.Fatalf("uncapped offset page: got %d rows total %d, %v", len(rows), total, err)
	}
	if fmt.Sprint(rows[0]["date"]) != "2026-09-03" || fmt.Sprint(rows[1]["date"]) != "2026-09-04" || fmt.Sprint(rows[2]["date"]) != "2026-09-05" {
		t.Fatalf("uncapped offset order wrong: %v, %v, %v", rows[0]["date"], rows[1]["date"], rows[2]["date"])
	}
	// Negative offsets fail here too, not just in the handler.
	if _, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, -1); err == nil {
		t.Fatal("negative store offset was accepted; expected a rejection")
	}
	// A negative limit fails instead of silently dumping everything: only
	// an explicit 0 means no cap.
	if _, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, -1, 0); err == nil {
		t.Fatal("negative store limit was accepted as unlimited; expected a rejection")
	} else if !containsStr(err.Error(), "limit") {
		t.Fatalf("error %q does not name the limit", err)
	}
}

// Same-day rows come back in insertion (_id) order: the date sort ties, so
// without the _id tiebreak their order would be unspecified. Distinct amounts
// mark insertion order unambiguously. Fetched across page boundaries (not one
// fetch) so a date-only sort is less likely to pass by luck on Mongo's
// natural order (which on a fresh test collection often matches insertion
// order — paging reduces, not eliminates, that luck).
func TestQuerySameDayRowsFollowInsertionOrder(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, amt := range []int64{10000, 20000, 30000} {
		if _, _, err := s.Insert(ctx, "2026-09-15", amt, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Page across the same-day set: 2 + 1, asserting amounts per page so a
	// date-only sort that returns same-day rows in any other order fails.
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("same-day page 1: got %d rows, %v", len(rows), err)
	}
	for i, want := range []int64{10000, 20000} {
		if inum(t, rows[i]["amount_paise"]) != want {
			t.Fatalf("page 1 row %d amount %v, want %v (insertion order)", i, rows[i]["amount_paise"], want)
		}
	}
	rows2, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 2, 2)
	if err != nil || len(rows2) != 1 {
		t.Fatalf("same-day page 2: got %d rows, %v", len(rows2), err)
	}
	if inum(t, rows2[0]["amount_paise"]) != 30000 {
		t.Fatalf("page 2 amount %v, want 30000 (insertion order)", rows2[0]["amount_paise"])
	}
	rows = append(rows, rows2...)
	for i, want := range []int64{10000, 20000, 30000} {
		if inum(t, rows[i]["amount_paise"]) != want {
			t.Fatalf("row %d amount %v, want %v (insertion order)", i, rows[i]["amount_paise"], want)
		}
	}
	prev := ""
	for i, r := range rows {
		id, _ := r["_id"].(string)
		if id == "" || (prev != "" && id <= prev) {
			t.Fatalf("row %d id %q not strictly increasing: tiebreak broken", i, id)
		}
		prev = id
	}
}

// An account literally named with 24 hex chars resolves by name (like
// findAccount's $or), not just by `_id`: the old if/else preferred `_id` and
// made hex-shaped names unreachable via `log`.
func TestHexShapedAccountNameResolvesByName(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	hexName := "5f1d7f3a2b3c4d5e6f7a8b9c"
	if _, err := s.CreateAccount(ctx, hexName, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", hexName, "", "n", "", ""); err != nil {
		t.Fatalf("hex-shaped account name failed via log path: %v", err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, &hexName, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("query by hex-shaped name got %d rows, %v", len(rows), err)
	}
}

// An `_id` from `list_accounts` round-trips through archive/unarchive: they
// accept id hex like every other account path, not name-only.
func TestArchiveAcceptsIdHexLikeOtherPaths(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.CreateAccount(ctx, "HDFC", 0); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAccounts(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, a := range rows {
		if a["name"] == "HDFC" {
			id, _ = a["_id"].(string)
		}
	}
	if id == "" {
		t.Fatal("HDFC has no id to round-trip")
	}
	if _, ok, err := s.ArchiveAccount(ctx, id); err != nil || !ok {
		t.Fatalf("archive by id missed: %v %v", ok, err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "HDFC", "", "n", "", ""); err == nil {
		t.Fatal("id-archived account still accepts writes")
	}
	if _, ok, err := s.UnarchiveAccount(ctx, id); err != nil || !ok {
		t.Fatalf("unarchive by id missed: %v %v", ok, err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 1000, "expense", "other", "HDFC", "", "n", "", ""); err != nil {
		t.Fatalf("id-unarchived account still refuses writes: %v", err)
	}
}

// Closed sets still fail; dynamic refs empty out. `type` and the by-id
// verbs address a fixed list or exactly one row, so an unknown value is a
// wrong address and stays an error. An unknown account/category filter names
// nothing any row can carry, so the read comes back empty (ok:true) instead
// of failing — typo protection moved to the write path (#619).
func TestUnknownTypeStillFailsWhileUnknownRefsEmptyOut(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	badType := "banana"
	if _, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", &badType, nil, nil, 0, 0); err == nil {
		t.Fatal("unknown query type matched nothing instead of failing")
	} else if !containsStr(err.Error(), "does not exist") {
		t.Fatalf("query type error %q does not name the problem", err)
	}
	if _, err := s.Match(ctx, map[string]any{"type": "banana"}); err == nil {
		t.Fatal("unknown delete type matched nothing instead of failing")
	}
	badCat := "utilities"
	rows, total, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, &badCat, nil, 0, 0)
	if err != nil {
		t.Fatalf("unknown query category failed: %v", err)
	}
	if len(rows) != 0 || total != 0 {
		t.Fatalf("unknown query category returned %d rows total %d, want the empty page", len(rows), total)
	}
	badAcct := "no-such-account"
	rows, total, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, &badAcct, 0, 0)
	if err != nil {
		t.Fatalf("unknown query account failed: %v", err)
	}
	if len(rows) != 0 || total != 0 {
		t.Fatalf("unknown query account returned %d rows total %d, want the empty page", len(rows), total)
	}
	for _, filt := range []map[string]any{{"category": "utilities"}, {"account": "no-such-account"}} {
		rows, err := s.Match(ctx, filt)
		if err != nil {
			t.Fatalf("unknown match filter %v failed: %v", filt, err)
		}
		if len(rows) != 0 {
			t.Fatalf("unknown match filter %v returned %d rows, want would_delete: 0", filt, len(rows))
		}
		if n, err := s.Delete(ctx, filt); err != nil || n != 0 {
			t.Fatalf("unknown delete filter %v deleted %d rows err %v, want 0 with no error", filt, n, err)
		}
	}
	if n, err := s.CountRange(ctx, "2026-09-01", "2026-09-30", &badAcct); err != nil || n != 0 {
		t.Fatalf("unknown count account returned %d err %v, want 0 with no error", n, err)
	}
}

// `type` is a first-class delete filter like query: deleting by type narrows
// to that type instead of being unreachable.
func TestDeleteByTypeFilter(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 500000, "income", "salary", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Match(ctx, map[string]any{"type": "Expense"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("case-insensitive type match got %d rows, %v", len(rows), err)
	}
	n, err := s.Delete(ctx, map[string]any{"type": "expense"})
	if err != nil || n != 1 {
		t.Fatalf("delete by type got %d, %v", n, err)
	}
	after, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(after) != 1 {
		t.Fatalf("got %d rows after type delete, %v", len(after), err)
	}
}

// Sort is two enums, not one string: sort_by names the field (date|amount),
// sort the direction (asc|desc); blank means the defaults (date, asc).
// Unknown values fail naming the allowed set, on the store layer (the schema
// enum stops them first for MCP callers). The _id tiebreak follows the
// direction, so paging with limit/offset stays deterministic either way.
func TestQuerySorted(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.Insert(ctx, "2026-09-01", 50000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-02", 10000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-03", 30000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	// Default: date-ascending.
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d rows %v", len(rows), err)
	}
	if rows[0]["date"] != "2026-09-01" || rows[2]["date"] != "2026-09-03" {
		t.Fatalf("default order is not date-asc: %v %v %v", rows[0]["date"], rows[1]["date"], rows[2]["date"])
	}
	// Amount-descending: the 50000 row first, the 10000 row last.
	rows, _, err = s.QuerySorted(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, "amount", "desc", 0, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d rows %v", len(rows), err)
	}
	if rows[0]["amount_paise"] != int64(50000) || rows[2]["amount_paise"] != int64(10000) {
		t.Fatalf("amount-desc misordered: %v %v %v", rows[0]["amount_paise"], rows[1]["amount_paise"], rows[2]["amount_paise"])
	}
	// Amount-ascending: reverse of the above.
	rows, _, err = s.QuerySorted(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, "amount", "asc", 0, 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %d rows %v", len(rows), err)
	}
	if rows[0]["amount_paise"] != int64(10000) || rows[2]["amount_paise"] != int64(50000) {
		t.Fatalf("amount-asc misordered: %v %v %v", rows[0]["amount_paise"], rows[1]["amount_paise"], rows[2]["amount_paise"])
	}
	// Blank pair matches the default exactly.
	def, _, err := s.QuerySorted(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, "", "", 0, 0)
	if err != nil || len(def) != 3 {
		t.Fatalf("got %d rows %v", len(def), err)
	}
	plain, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := range def {
		if def[i]["_id"] != plain[i]["_id"] {
			t.Fatalf("blank sort pair diverges from Query at row %d", i)
		}
	}
	// Unknown values fail naming the allowed set, on both axes.
	if _, _, err := s.QuerySorted(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, "colour", "", 0, 0); err == nil {
		t.Fatal("unknown sort_by was accepted")
	} else if !containsStr(err.Error(), "sort_by") || !containsStr(err.Error(), "date") || !containsStr(err.Error(), "amount") {
		t.Fatalf("sort_by error %q does not name the allowed set", err)
	}
	if _, _, err := s.QuerySorted(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, "", "sideways", 0, 0); err == nil {
		t.Fatal("unknown sort was accepted")
	} else if !containsStr(err.Error(), "asc") || !containsStr(err.Error(), "desc") {
		t.Fatalf("sort error %q does not name the allowed set", err)
	}
	// Equal amounts keep the _id tiebreak in the sort's own direction: insert
	// two same-amount rows and read amount-desc — the later _id comes first.
	if _, _, err := s.Insert(ctx, "2026-09-10", 70000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-11", 70000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, _, err = s.QuerySorted(ctx, "2026-09-10", "2026-09-11", nil, nil, nil, "amount", "desc", 0, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("got %d rows %v", len(rows), err)
	}
	if rows[0]["date"] != "2026-09-11" || rows[1]["date"] != "2026-09-10" {
		t.Fatalf("desc tiebreak is not _id-desc: %v then %v", rows[0]["date"], rows[1]["date"])
	}
	rows, _, err = s.QuerySorted(ctx, "2026-09-10", "2026-09-11", nil, nil, nil, "amount", "asc", 0, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("got %d rows %v", len(rows), err)
	}
	if rows[0]["date"] != "2026-09-10" || rows[1]["date"] != "2026-09-11" {
		t.Fatalf("asc tiebreak is not _id-asc: %v then %v", rows[0]["date"], rows[1]["date"])
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func validString(s string) bool { return utf8.ValidString(s) }

// Soft-delete (#570): one lifecycle test to keep the Atlas-backed suite
// under CI's default 10-minute package timeout — each testStore setup costs
// several seconds, so flag/exclude/restore/TTL/idempotency share one store.
func TestSoftDeleteLifecycle(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	// Flag instead of removing: the row vanishes from every read path at
	// once, but still exists underneath with deletedAt set.
	id1, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Delete(ctx, map[string]any{"id": id1}); err != nil || n != 1 {
		t.Fatalf("delete flagged %d, %v", n, err)
	}
	// A second delete matches nothing — like an unknown id, not a double delete.
	if n, err := s.Delete(ctx, map[string]any{"id": id1}); err != nil || n != 0 {
		t.Fatalf("re-delete matched %d, %v", n, err)
	}
	rows, _, err := s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("query sees %d rows, want 1 live (%v)", len(rows), err)
	}
	matched, err := s.Match(ctx, map[string]any{"category": "groceries"})
	if err != nil || len(matched) != 1 {
		t.Fatalf("dry-run sees %d rows, want 1 live (%v)", len(matched), err)
	}
	if b := balances(t, s); b["Cash"] != -10000 {
		t.Fatalf("balance %v, want -10000 (flagged leg excluded)", b)
	}
	var raw bson.M
	if err := s.txns.FindOne(ctx, bson.M{"_id": mustOID(t, id1)}).Decode(&raw); err != nil {
		t.Fatalf("flagged row missing: %v", err)
	}
	if _, ok := raw["deletedAt"]; !ok {
		t.Fatal("flagged row carries no deletedAt")
	}

	// The TTL index removes flagged rows 10 days after flagging — spec-pinned
	// here (actually waiting it out is not a test strategy).
	cur, err := s.txns.Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for cur.Next(ctx) {
		var spec bson.M
		if err := cur.Decode(&spec); err != nil {
			t.Fatal(err)
		}
		if name, _ := spec["name"].(string); name != "ttl_deleted_at" {
			continue
		}
		found = true
		keys, _ := spec["key"].(bson.M)
		if len(keys) != 1 {
			t.Fatalf("ttl index keys = %v, want only deletedAt", keys)
		}
		if exp, _ := spec["expireAfterSeconds"].(int32); exp != 864000 {
			t.Fatalf("expireAfterSeconds = %d, want 864000 (10 days)", exp)
		}
	}
	if err := cur.Err(); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("ttl_deleted_at index missing — flagged rows would never be removed")
	}

	// Restore returns the row with no other write; restoring a live row or
	// an unknown/malformed id fails instead of no-op succeeding.
	row, err := s.RestoreTransaction(ctx, id1)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if fmt.Sprint(row["_id"]) != id1 {
		t.Fatalf("restored wrong row: %v", row["_id"])
	}
	rows, _, err = s.Query(ctx, "2026-09-01", "2026-09-30", nil, nil, nil, 0, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("restored DB reads back %d rows, %v", len(rows), err)
	}
	if b := balances(t, s); b["Cash"] != -40000 {
		t.Fatalf("balance after restore %v, want -40000", b)
	}
	if _, err := s.RestoreTransaction(ctx, id1); err == nil {
		t.Fatal("restoring a live row was accepted")
	}
	if _, err := s.RestoreTransaction(ctx, "000000000000000000000000"); err == nil {
		t.Fatal("restoring an unknown id was accepted")
	}
	if _, err := s.RestoreTransaction(ctx, "nope"); err == nil {
		t.Fatal("restoring a malformed id was accepted")
	}

	// A soft-deleted reference stops counting: it must not block a category
	// delete guard that only cares about live rows.
	if _, err := s.CreateCategory(ctx, "gifts"); err != nil {
		t.Fatal(err)
	}
	id2, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "gifts", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, map[string]any{"id": id2}); err != nil {
		t.Fatal(err)
	}
	if _, ntxn, nbud, err := s.DeleteCategory(ctx, "gifts", "", true); err != nil || ntxn+nbud != 0 {
		t.Fatalf("dry run after soft delete = %d/%d/%v, want 0/0", ntxn, nbud, err)
	}
	if _, _, _, err := s.DeleteCategory(ctx, "gifts", "", false); err != nil {
		t.Fatalf("category blocked by a soft-deleted row: %v", err)
	}

	// Idempotency survives the flag as a rejection, not a silent no-op: the
	// id a replay would hand back is invisible in every read until restored,
	// so returning it would read as a write that never landed.
	id3, _, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "retry-x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, map[string]any{"id": id3}); err != nil {
		t.Fatal(err)
	}
	id4, created, err := s.Insert(ctx, "2026-09-01", 30000, "expense", "groceries", "Cash", "", "n", "", "retry-x")
	if err == nil || created || id4 != "" {
		t.Fatalf("replay of soft-deleted row = %s/%v/%v, want a rejection naming restore", id4, created, err)
	} else if !containsStr(err.Error(), "restore_transactions") {
		t.Fatalf("replay error %q does not name restore_transactions", err)
	}
	if _, _, err := s.Insert(ctx, "2026-09-01", 99900, "expense", "groceries", "Cash", "", "n", "", "retry-x"); err == nil {
		t.Fatal("different payload under a soft-deleted key was accepted")
	} else if !containsStr(err.Error(), "mismatch in amount") {
		t.Fatalf("flagged mismatch error %q does not name the field (must not detour through restore)", err)
	}

	// Editing a flagged row fails upfront naming restore — succeeding would
	// leave it flagged (balances unmoved) while the readback reports 0 rows
	// as a fake glitch.
	id5, _, err := s.Insert(ctx, "2026-09-01", 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, map[string]any{"id": id5}); err != nil {
		t.Fatal(err)
	}
	note := "x"
	if _, err := s.EditTransaction(ctx, id5, nil, nil, nil, nil, nil, nil, &note); err == nil {
		t.Fatal("editing a soft-deleted row was accepted")
	} else if !containsStr(err.Error(), "restore_transactions") {
		t.Fatalf("edit-deleted error %q does not name restore_transactions", err)
	}
	// CheckID distinguishes unknown from already-deleted for the by-id
	// verbs (both are invisible to the live-only Match/Delete).
	if _, err := s.CheckID(ctx, "000000000000000000000000"); err == nil || !containsStr(err.Error(), "unknown") {
		t.Fatalf("CheckID unknown = %v, want unknown-id error", err)
	}
	if deleted, err := s.CheckID(ctx, id5); err == nil || !deleted || !containsStr(err.Error(), "already deleted") {
		t.Fatalf("CheckID flagged = %v/%v, want already-deleted error", deleted, err)
	}
	if deleted, err := s.CheckID(ctx, id1); err != nil || deleted {
		t.Fatalf("CheckID live = %v/%v, want false/nil", deleted, err)
	}
	// Dry-run validates reassign_to when it would be used, so the preview
	// catches the typo instead of the live call.
	if _, _, _, err := s.DeleteCategory(ctx, "groceries", "typo-target", true); err == nil {
		t.Fatal("dry run with typo'd reassign_to was accepted")
	}
}

func mustOID(t *testing.T, hex string) primitive.ObjectID {
	t.Helper()
	oid, err := primitive.ObjectIDFromHex(hex)
	if err != nil {
		t.Fatalf("bad id %q: %v", hex, err)
	}
	return oid
}

// A new write after today in IST is rejected, while today and the past still
// store. Relative days keep it true forever (istDayOffset lives in
// parse_test.go).
func TestInsertRejectsFutureDate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	future := istDayOffset(2)
	if _, _, err := s.Insert(ctx, future, 1000, "expense", "groceries", "Cash", "", "n", "", ""); err == nil {
		t.Fatalf("a transaction dated %s (future) was accepted", future)
	} else if !containsStr(err.Error(), "log_transaction date") || !containsStr(err.Error(), future) {
		t.Fatalf("future insert error %q does not name the tool and the day", err)
	}
	for _, day := range []string{TodayIST(), istDayOffset(-2)} {
		if _, _, err := s.Insert(ctx, day, 1000, "expense", "groceries", "Cash", "", "n", "", ""); err != nil {
			t.Fatalf("transaction dated %s: %v", day, err)
		}
	}
}

// The future-date check sits after the idempotency replay on purpose: a retry
// of a row logged before the rule existed (here: a row later moved into the
// future directly, as legacy data) must return that row, not fail.
func TestInsertIdempotentReplayOfLegacyFutureRow(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	future := istDayOffset(2)
	id, created, err := s.Insert(ctx, istDayOffset(-2), 1000, "expense", "groceries", "Cash", "", "n", "", "legacy-key")
	if err != nil || !created {
		t.Fatalf("seed: created=%v err=%v", created, err)
	}
	if _, err := s.txns.UpdateOne(ctx, bson.M{"_id": mustOID(t, id)}, bson.M{"$set": bson.M{"date": future}}); err != nil {
		t.Fatalf("seeding the legacy future row: %v", err)
	}
	got, created, err := s.Insert(ctx, future, 1000, "expense", "groceries", "Cash", "", "n", "", "legacy-key")
	if err != nil {
		t.Fatalf("replay of a legacy future-dated row was rejected: %v", err)
	}
	if created || got != id {
		t.Fatalf("replay returned id=%s created=%v, want the original %s and created=false", got, created, id)
	}
}

// EditTransaction gates only a real date move: a past -> future move is
// rejected, while moving between past dates (and resupplying one) stays valid.
func TestEditTransactionFutureDateRules(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	past := istDayOffset(-5)
	tid, _, err := s.Insert(ctx, past, 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	future := istDayOffset(2)
	if _, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, &future, nil); err == nil {
		t.Fatalf("moving a transaction to %s (future) was accepted", future)
	} else if !containsStr(err.Error(), "edit_transaction date") || !containsStr(err.Error(), future) {
		t.Fatalf("future move error %q does not name the tool and the day", err)
	}
	// The rejected move changed nothing: another past date still moves.
	older := istDayOffset(-10)
	changed, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, &older, nil)
	if err != nil || !changed {
		t.Fatalf("past move: changed=%v err=%v", changed, err)
	}
	// Same-date resupply is a no-op success.
	changed, err = s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, &older, nil)
	if err != nil || changed {
		t.Fatalf("same-date resupply: changed=%v err=%v", changed, err)
	}
}

// A legacy future-dated row stays readable and editable: resupplying its
// stored date or omitting the date succeeds, only a move to another future
// date is rejected.
func TestEditTransactionLegacyFutureRowStaysEditable(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	future := istDayOffset(2)
	tid, _, err := s.Insert(ctx, istDayOffset(-5), 10000, "expense", "groceries", "Cash", "", "n", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.txns.UpdateOne(ctx, bson.M{"_id": mustOID(t, tid)}, bson.M{"$set": bson.M{"date": future}}); err != nil {
		t.Fatalf("seeding the legacy future row: %v", err)
	}
	// Resupplying the stored date (the read-then-edit flow) is not a move.
	same := future
	if changed, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, &same, nil); err != nil || changed {
		t.Fatalf("resupplying the stored future date: changed=%v err=%v", changed, err)
	}
	// Omitting the date while changing another field is also fine.
	note := "edited while future"
	if changed, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, nil, &note); err != nil || !changed {
		t.Fatalf("noteless edit of a future row: changed=%v err=%v", changed, err)
	}
	// A move to a different future date is still rejected.
	other := istDayOffset(3)
	if _, err := s.EditTransaction(ctx, tid, nil, nil, nil, nil, nil, &other, nil); err == nil {
		t.Fatalf("moving a legacy future row to %s was accepted", other)
	}
	// Reads are untouched by the write rule: by id and by a covering range.
	rows, err := s.Match(ctx, map[string]any{"id": tid})
	if err != nil || len(rows) != 1 || rows[0]["date"] != future {
		t.Fatalf("by-id read of the future row: %v %v", rows, err)
	}
	qrows, total, err := s.Query(ctx, istDayOffset(1), istDayOffset(5), nil, nil, nil, 10, 0)
	if err != nil || total != 1 || len(qrows) != 1 || qrows[0]["date"] != future {
		t.Fatalf("range read of the future row: total=%d rows=%v err=%v", total, qrows, err)
	}
}
