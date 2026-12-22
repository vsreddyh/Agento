package healthcheck

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"agento/internal/mongo"

	"go.mongodb.org/mongo-driver/bson"
	mongoDrv "go.mongodb.org/mongo-driver/mongo"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	if os.Getenv("MONGODB_URI") == "" {
		t.Skip("MONGODB_URI not set")
	}
	// Its OWN throwaway database, not the shared `miser_test`. `go test ./...` runs
	// packages in parallel and internal/money drops `miser_test` — sharing it made this suite fail.
	t.Setenv("MONGODB_DB", "healthcheck_test")
	s, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

// A reversed range is a typo, not an empty window: all four lists fail
// like the money reads instead of returning a silent empty page.
func TestListReversedBoundsRejected(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, _, err := s.ListFood(ctx, "2026-02-01", "2026-01-01", "", "", ""); err == nil {
		t.Fatal("reversed list_food was accepted; expected the bounds rejection")
	}
	if _, _, err := s.ListWeight(ctx, "2026-02-01", "2026-01-01", "", ""); err == nil {
		t.Fatal("reversed list_weight was accepted; expected the bounds rejection")
	}
	if _, _, err := s.ListSleep(ctx, "2026-02-01", "2026-01-01", "", ""); err == nil {
		t.Fatal("reversed list_sleep was accepted; expected the bounds rejection")
	}
	if _, _, err := s.ListWorkouts(ctx, "2026-02-01", "2026-01-01", "", "", ""); err == nil {
		t.Fatal("reversed list_workouts was accepted; expected the bounds rejection")
	}
}

func TestFoodRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2026-09-01"
	cleanDay(t, s, ctx, day)
	dt, _ := time.Parse(time.RFC3339, "2026-09-01T12:30:00Z")

	if _, err := s.LogFood(ctx, day, dt, "  ", "", nil, ""); err == nil {
		t.Fatal("expected blank-what error")
	}
	if _, err := s.LogFood(ctx, day, dt, "rice", "", map[string]float64{"kcal": -1}, ""); err == nil {
		t.Fatal("expected negative-macro error")
	}
	if _, err := s.LogFood(ctx, day, dt, "rice", "", map[string]float64{"sugar": 1}, ""); err == nil {
		t.Fatal("expected unknown-macro error")
	}
	row, err := s.LogFood(ctx, day, dt, "rice", "1 bowl", map[string]float64{"kcal": 200, "protein": 4}, "lunch")
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	id, _ := row["id"].(string)
	if id == "" {
		t.Fatalf("no _id: %v", row)
	}
	if row["what_lc"] != nil {
		t.Fatalf("what_lc must not leak: %v", row)
	}
	got, err := s.GetFood(ctx, id)
	if err != nil || got["what"] != "rice" {
		t.Fatalf("get %v %v", got, err)
	}
	if _, err := s.GetFood(ctx, "000000000000000000000000"); err == nil {
		t.Fatal("expected unknown-id error")
	}
	rows, total, err := s.ListFood(ctx, day, day, "", "", "")
	if err != nil || len(rows) != 1 || total != 1 {
		t.Fatalf("list %v total=%d %v", rows, err, total)
	}
	// Round-trip: the listed datetime feeds straight back into correct.
	dtStr, _ := rows[0]["datetime"].(string)
	dtRT, err := time.Parse(time.RFC3339Nano, dtStr)
	if err != nil {
		t.Fatalf("listed datetime %q does not parse: %v", dtStr, err)
	}
	if _, err := s.CorrectFood(ctx, id, nil, nil, nil, nil, nil, &dtRT); err != nil {
		t.Fatalf("round-trip correct %v", err)
	}
	// Desc comes back newest-first.
	rows, _, err = s.ListFood(ctx, day, day, "", "desc", "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("desc list %v %v", rows, err)
	}
	rows, total, err = s.ListFood(ctx, day, day, "", "", "noodles")
	if err != nil || len(rows) != 0 {
		t.Fatalf("unmatched filter must be empty, got %v %v", rows, err)
	}
	if _, _, err := s.ListFood(ctx, day, day, "sugar", "", ""); err == nil {
		t.Fatal("expected unknown sort_by error")
	}
	if _, _, err := s.ListFood(ctx, day, day, "", "up", ""); err == nil {
		t.Fatal("expected unknown sort error")
	}
	// Whitespace-only counts as absent (the default) like money/cookbook,
	// not as an error — and the direction folds case.
	rows, _, err = s.ListFood(ctx, day, day, "   ", "  ", "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("whitespace sort %v %v", rows, err)
	}
	rows, _, err = s.ListFood(ctx, day, day, "", "DESC", "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("DESC sort %v %v", rows, err)
	}
	qty := "2 bowls"
	patched, err := s.CorrectFood(ctx, id, nil, &qty, nil, map[string]*float64{"kcal": fptr(210)}, nil, nil)
	if err != nil || patched["qty"] != "2 bowls" {
		t.Fatalf("correct %v %v", patched, err)
	}
	cleared, err := s.CorrectFood(ctx, id, nil, nil, nil, nil, []string{"kcal", "protein"}, nil)
	if err != nil {
		t.Fatalf("clear %v", err)
	}
	if _, ok := cleared["kcal"]; ok {
		t.Fatalf("kcal not cleared: %v", cleared)
	}
	if _, err := s.CorrectFood(ctx, id, nil, nil, nil, nil, []string{"sugar"}, nil); err == nil {
		t.Fatal("expected unknown-macro error on clear")
	}
	if _, err := s.CorrectFood(ctx, id, nil, nil, nil,
		map[string]*float64{"kcal": fptr(1e9)}, nil, nil); err == nil {
		t.Fatal("expected absurd-macro error on correct")
	}
	if _, err := s.CorrectFood(ctx, id, nil, nil, nil,
		map[string]*float64{"kcal": fptr(1)}, []string{"kcal"}, nil); err == nil {
		t.Fatal("expected set+clear overlap error")
	}
	if _, err := s.CorrectFood(ctx, id, nil, nil, nil, nil, nil, nil); err == nil {
		t.Fatal("expected empty-patch error")
	}
	dry, err := s.DeleteFood(ctx, id, true)
	if err != nil || dry["would_delete"] != 1 {
		t.Fatalf("dry run %v %v", dry, err)
	}
	if rows, _, _ := s.ListFood(ctx, day, day, "", "", ""); len(rows) != 1 {
		t.Fatal("dry run must not delete")
	}
	live, err := s.DeleteFood(ctx, id, false)
	if err != nil || live["deleted"] != 1 {
		t.Fatalf("live delete %v %v", live, err)
	}
	if _, err := s.DeleteFood(ctx, id, false); err == nil {
		t.Fatal("expected unknown-id error on second delete")
	}
	if _, _, err := s.ListFood(ctx, "bad-day", day, "", "", ""); err == nil {
		t.Fatal("expected bad-date error")
	}
}

func TestWeightRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2026-09-02"
	cleanDay(t, s, ctx, day)

	if _, err := s.LogWeight(ctx, day, 0); err == nil {
		t.Fatal("expected implausible error")
	}
	if _, err := s.LogWeight(ctx, day, 70.5); err != nil {
		t.Fatalf("weight: %v", err)
	}
	// Re-logging overwrites kg but keeps the original createdAt.
	first, _ := s.LogWeight(ctx, day, 70.5)
	if first["createdAt"] == nil || first["createdAt"] == "<nil>" {
		t.Fatalf("weight missing createdAt: %v", first)
	}
	// Upsert is the correction: re-log overwrites.
	if _, err := s.LogWeight(ctx, day, 71); err != nil {
		t.Fatalf("re-log: %v", err)
	}
	rows, total, err := s.ListWeight(ctx, day, day, "", "")
	if err != nil || len(rows) != 1 || rows[0]["kg"] != 71.0 || total != 1 {
		t.Fatalf("list %v total=%d %v", rows, total, err)
	}
	dry, err := s.DeleteWeight(ctx, day, true)
	if err != nil || dry["would_delete"] != 1 {
		t.Fatalf("dry run %v %v", dry, err)
	}
	if w, _ := dry["weight"].(bson.M); w["createdAt"] == nil {
		t.Fatalf("dry run should show createdAt: %v", dry)
	}
	live, err := s.DeleteWeight(ctx, day, false)
	if err != nil || live["deleted"] != 1 {
		t.Fatalf("live delete %v %v", live, err)
	}
	// Valid date, no row: empty, not error.
	again, err := s.DeleteWeight(ctx, day, false)
	if err != nil || again["deleted"] != 0 {
		t.Fatalf("repeat delete %v %v", again, err)
	}
}

func TestSleepWorkoutDedup(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2026-09-03"
	cleanDay(t, s, ctx, day)

	if _, err := s.LogSleep(ctx, day, 0); err == nil {
		t.Fatal("expected implausible error")
	}
	if _, err := s.LogSleep(ctx, day, 7.5); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	// Same manual entry twice: duplicate, not a second session.
	if _, err := s.LogSleep(ctx, day, 7.5); err == nil {
		t.Fatal("expected duplicate-sleep error")
	}
	days, total, err := s.ListSleep(ctx, day, day, "", "")
	if err != nil || len(days) != 1 || days[0]["sleep_hours"] != 7.5 || total != 1 {
		t.Fatalf("list %v total=%d %v", days, total, err)
	}
	sessArr, _ := days[0]["sessions"].([]bson.M)
	if len(sessArr) != 1 {
		t.Fatalf("sessions %v", days[0]["sessions"])
	}
	sessID, _ := sessArr[0]["id"].(string)

	if _, err := s.CorrectSleep(ctx, sessID, 8*60); err != nil {
		t.Fatalf("correct: %v", err)
	}
	corr, err := s.CorrectSleep(ctx, sessID, 8*60)
	if err != nil || corr["createdAt"] == nil || corr["day"] != day {
		t.Fatalf("correct should return the full session: %v %v", corr, err)
	}
	days, _, _ = s.ListSleep(ctx, day, day, "", "")
	if days[0]["sleep_hours"] != 8.0 {
		t.Fatalf("hours %v", days[0]["sleep_hours"])
	}
	if _, err := s.CorrectSleep(ctx, "nonexistent", 60); err == nil {
		t.Fatal("expected unknown-id error")
	}
	if _, err := s.CorrectSleep(ctx, sessID, 25*60); err == nil {
		t.Fatal("expected over-24h error")
	}
	dry, err := s.DeleteSleep(ctx, sessID, true)
	if err != nil || dry["would_delete"] != 1 {
		t.Fatalf("dry run %v %v", dry, err)
	}
	if live, err := s.DeleteSleep(ctx, sessID, false); err != nil || live["deleted"] != 1 {
		t.Fatalf("live delete %v %v", live, err)
	}

	// Workouts: manual log, type normalized, duplicate rejected.
	if _, err := s.LogWorkout(ctx, day, "Run", 30, fptr(300)); err != nil {
		t.Fatalf("workout: %v", err)
	}
	if _, err := s.LogWorkout(ctx, day, "Run", 30.5, fptr(300)); err == nil {
		t.Fatal("expected fractional-minutes error")
	}
	if _, err := s.LogWorkout(ctx, day, strings.Repeat("x", 61), 30, fptr(300)); err == nil {
		t.Fatal("expected over-60 type error")
	}
	// Rune count, not bytes: 60 multibyte chars pass, 61 fail.
	// kcal 0 keeps the passing row out of the later totals.
	if _, err := s.LogWorkout(ctx, day, strings.Repeat("é", 60), 30, nil); err != nil {
		t.Fatalf("60-char type should pass: %v", err)
	}
	if _, err := s.LogWorkout(ctx, day, strings.Repeat("é", 61), 30, nil); err == nil {
		t.Fatal("expected over-61 type error")
	}
	if _, err := s.LogWorkout(ctx, day, "run", 30, fptr(300)); err == nil {
		t.Fatal("expected duplicate-workout error (lowered type)")
	}
	wodays, wtotal, err := s.ListWorkouts(ctx, day, day, "", "", "RUN")
	if err != nil || len(wodays) != 1 || wtotal != 1 {
		t.Fatalf("type filter %v total=%d %v", wodays, wtotal, err)
	}
	wodays, _, err = s.ListWorkouts(ctx, day, day, "", "", "swim")
	if err != nil || len(wodays) != 0 {
		t.Fatalf("unmatched type must be empty, got %v %v", wodays, err)
	}
	// A day whose workouts carry no kcal reports null, not 0.
	nokDay := "2026-09-15"
	cleanDay(t, s, ctx, nokDay)
	if _, err := s.LogWorkout(ctx, nokDay, "yoga", 20, nil); err != nil {
		t.Fatal(err)
	}
	nokSum, err := s.DailySummary(ctx, nokDay)
	if err != nil {
		t.Fatal(err)
	}
	if nokSum["workout_kcal"] != nil {
		t.Fatalf("workout_kcal without kcal: %v", nokSum)
	}
	if wos, _ := nokSum["workouts"].([]bson.M); len(wos) != 1 {
		t.Fatalf("workouts: %v", nokSum)
	}
	// Unknown kcal sorts first in asc, distinct from a measured 0: a day
	// with an explicit 0-kcal workout reads after the unknown day.
	zeroDay := "2026-09-16"
	cleanDay(t, s, ctx, zeroDay)
	if _, err := s.LogWorkout(ctx, zeroDay, "walk", 10, fptr(0)); err != nil {
		t.Fatal(err)
	}
	kdays, _, err := s.ListWorkouts(ctx, nokDay, zeroDay, "kcal", "asc", "")
	if err != nil || len(kdays) != 2 {
		t.Fatalf("kcal sort %v %v", kdays, err)
	}
	if kdays[0]["day"] != nokDay || kdays[1]["day"] != zeroDay {
		t.Fatalf("unknown kcal did not sort first-distinct: %v then %v", kdays[0]["day"], kdays[1]["day"])
	}
	kdays, _, err = s.ListWorkouts(ctx, nokDay, zeroDay, "kcal", "desc", "")
	if err != nil || len(kdays) != 2 {
		t.Fatalf("kcal desc sort %v %v", kdays, err)
	}
	if kdays[0]["day"] != zeroDay || kdays[1]["day"] != nokDay {
		t.Fatalf("unknown kcal did not sort last in desc: %v then %v", kdays[0]["day"], kdays[1]["day"])
	}
	cleanDay(t, s, ctx, nokDay)
	cleanDay(t, s, ctx, zeroDay)
	allDays, _, _ := s.ListWorkouts(ctx, day, day, "", "", "")
	first := allDays[0]["workouts"].([]bson.M)[0]
	if _, ok := first["kcal"]; !ok {
		t.Fatalf("kcal should be present when provided: %v", first)
	}
	// No-kcal workout omits the key (unknown, never zero).
	nokcal, err := s.LogWorkout(ctx, day, "yoga", 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := nokcal["kcal"]; ok {
		t.Fatalf("absent kcal must not be stored as 0: %v", nokcal)
	}
	if _, err := s.DeleteWorkout(ctx, nokcal["id"].(string), false); err != nil {
		t.Fatal(err)
	}
	woid, _ := first["id"].(string)
	if _, err := s.CorrectWorkout(ctx, woid, nil, nil, nil, false); err == nil {
		t.Fatal("expected empty-patch error")
	}
	empty := ""
	if _, err := s.CorrectWorkout(ctx, woid, &empty, nil, nil, false); err == nil {
		t.Fatal("expected empty-type error")
	}
	huge := 2000.0
	if _, err := s.CorrectWorkout(ctx, woid, nil, &huge, nil, false); err == nil {
		t.Fatal("expected over-24h error")
	}
	if _, err := s.CorrectWorkout(ctx, woid, strptr("lift"), nil, nil, false); err != nil {
		t.Fatalf("correct: %v", err)
	}
	corrW, err := s.CorrectWorkout(ctx, woid, nil, nil, fptr(310), false)
	if err != nil || corrW["createdAt"] == nil || corrW["day"] != day {
		t.Fatalf("correct should return the full workout: %v %v", corrW, err)
	}
	clearedW, err := s.CorrectWorkout(ctx, woid, nil, nil, nil, true)
	if err != nil {
		t.Fatalf("clear kcal %v", err)
	}
	if _, ok := clearedW["kcal"]; ok {
		t.Fatalf("kcal not cleared: %v", clearedW)
	}
	if _, err := s.CorrectWorkout(ctx, woid, nil, nil, fptr(1), true); err == nil {
		t.Fatal("expected set+clear overlap error")
	}
	if _, err := s.CorrectWorkout(ctx, "nonexistent", nil, nil, nil, false); err == nil {
		t.Fatal("expected unknown-id error")
	}
	if _, err := s.DeleteWorkout(ctx, woid, false); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Sync path: steps overwrite, sessions dedup quietly, updatedAt is Date.
	steps := 1000
	kcal := 50.5
	woKcal := 150.0
	start, _ := time.Parse(time.RFC3339, "2026-09-03T22:00:00Z")
	rec := SyncRecord{Date: day, Steps: &steps, ActiveKcal: &kcal,
		Sleeps:   []SleepIn{{Day: day, Start: &start, Minutes: 400}},
		Workouts: []WorkoutIn{{Day: day, Type: "cycle", Minutes: 20, Kcal: &woKcal}}}
	res, err := s.RecordSync(ctx, rec)
	if err != nil || res.SessionsAdded != 1 || res.WorkoutsAdded != 1 {
		t.Fatalf("sync %v %v", res, err)
	}
	// Re-sent entries skip quietly (same content hashes) — Day is set by
	// the caller, never defaulted by the store.
	rec2 := SyncRecord{Date: day, Steps: &steps, ActiveKcal: &kcal,
		Sleeps:   []SleepIn{{Day: day, Start: &start, Minutes: 400}},
		Workouts: []WorkoutIn{{Day: day, Type: "cycle", Minutes: 20, Kcal: &woKcal}}}
	res2, err := s.RecordSync(ctx, rec2)
	if err != nil || res2.SessionsSkipped != 1 || res2.WorkoutsSkipped != 1 {
		t.Fatalf("resync %v %v", res2, err)
	}
	// Sync validation tiers: bad scalars fail the batch (422, not 500);
	// bad entries skip-and-count without blocking the rest.
	negSteps := -5
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, Steps: &negSteps}); err == nil {
		t.Fatal("expected negative-steps error")
	}
	negKcal := -1.0
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, ActiveKcal: &negKcal}); err == nil {
		t.Fatal("expected negative-kcal error")
	}
	hugeSteps := 2000000000
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, Steps: &hugeSteps}); err == nil {
		t.Fatal("expected absurd-steps error")
	}
	hugeKcal := 1e9
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, ActiveKcal: &hugeKcal}); err == nil {
		t.Fatal("expected absurd-kcal error")
	}
	// Entry validation runs before scalar validation, so a 422 still
	// carries the full invalid breakdown — a retry after fixing the
	// scalar sees no new invalids.
	badBoth, err := s.RecordSync(ctx, SyncRecord{Date: day, Steps: &negSteps,
		Sleeps: []SleepIn{{Day: "bad-day", Minutes: 60}}})
	if err == nil {
		t.Fatal("expected negative-steps error")
	}
	if badBoth.SessionsInvalid != 1 {
		t.Fatalf("scalar 422 must carry entry counts: %v", badBoth)
	}
	if _, err := s.LogFood(ctx, day, time.Now().UTC(), "oil", "", map[string]float64{"kcal": 1e9}, ""); err == nil {
		t.Fatal("expected absurd-macro error")
	}
	skipRes, err := s.RecordSync(ctx, SyncRecord{Date: day,
		Sleeps: []SleepIn{{Day: day, Minutes: 25 * 60}}})
	if err != nil || skipRes.SessionsInvalid != 1 || skipRes.SessionsAdded != 0 {
		t.Fatalf("invalid entry should skip, not fail: %v %v", skipRes, err)
	}
	// Empty Day is invalid, never silently re-bucketed onto the sync date.
	emptyDay, err := s.RecordSync(ctx, SyncRecord{Date: day,
		Sleeps: []SleepIn{{Minutes: 60}}})
	if err != nil || emptyDay.SessionsInvalid != 1 || emptyDay.SessionsAdded != 0 {
		t.Fatalf("empty Day should count invalid: %v %v", emptyDay, err)
	}
	// Entries-only sync with a valid date writes no day doc and echoes
	// no date: there are no scalars to attribute it to.
	entriesOnly, err := s.RecordSync(ctx, SyncRecord{Date: "2026-09-14",
		Sleeps: []SleepIn{{Day: "2026-09-14", Minutes: 60}}})
	if err != nil || entriesOnly.Date != "" || entriesOnly.SessionsAdded != 1 {
		t.Fatalf("entries-only sync %v %v", entriesOnly, err)
	}
	if n := countDay(t, ctx, s.days, "date", "2026-09-14"); n != 0 {
		t.Fatal("entries-only sync created a day doc")
	}
	cleanDay(t, s, ctx, "2026-09-14")
	// Bad batch date with no scalars: entries still write on their own
	// days instead of 422ing the whole payload.
	badDate, err := s.RecordSync(ctx, SyncRecord{Date: "not-a-day",
		Sleeps: []SleepIn{{Day: "2026-09-10", Minutes: 60}}})
	if err != nil || badDate.SessionsAdded != 1 {
		t.Fatalf("entries-only bad-date sync %v %v", badDate, err)
	}
	// Bad batch date WITH scalars stays a 422 (scalars are homeless).
	if _, err := s.RecordSync(ctx, SyncRecord{Date: "not-a-day",
		Steps: &steps}); err == nil {
		t.Fatal("expected bad-date error with scalars")
	}
	// Empty sync writes nothing — not even a bare day doc.
	if _, err := s.RecordSync(ctx, SyncRecord{Date: "2026-09-13"}); err != nil {
		t.Fatal(err)
	}
	if n := countDay(t, ctx, s.days, "date", "2026-09-13"); n != 0 {
		t.Fatal("empty sync created a day doc")
	}
	// Missing day: all scalars null (missing sync indistinguishable from
	// nothing measured — never a fake zero on one line only).
	ghost, err := s.DailySummary(ctx, "2026-09-30")
	if err != nil {
		t.Fatalf("ghost summary: %v", err)
	}
	if ghost["steps"] != nil || ghost["active_kcal"] != nil || ghost["weight"] != nil {
		t.Fatalf("ghost scalars: %v", ghost)
	}
	if ghost["sleep_hours"] != nil || ghost["workout_kcal"] != nil {
		t.Fatalf("ghost cal-out/sleep: %v", ghost)
	}
	if ghost["cal_in"] != nil || ghost["workout_kcal"] != nil || ghost["totals"] != nil || ghost["macro_counts"] != nil {
		t.Fatalf("ghost totals: %v", ghost)
	}
	// Partial-macro day: foods exist but none carries kcal — cal_in and
	// totals.kcal read null (unknown), not a measured zero.
	teaDay := "2026-09-04"
	cleanDay(t, s, ctx, teaDay)
	teaDT, _ := time.Parse(time.RFC3339, "2026-09-04T08:00:00Z")
	if _, err := s.LogFood(ctx, teaDay, teaDT, "tea", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	partial, err := s.DailySummary(ctx, teaDay)
	if err != nil {
		t.Fatalf("partial summary: %v", err)
	}
	if partial["cal_in"] != nil {
		t.Fatalf("cal_in without kcal rows: %v", partial)
	}
	if pt, _ := partial["totals"].(map[string]any); pt["kcal"] != nil || pt["protein"] != nil {
		t.Fatalf("totals without kcal rows: %v", pt)
	}
	cleanDay(t, s, ctx, teaDay)
	dt, _ := time.Parse(time.RFC3339, "2026-09-03T08:00:00Z")
	if _, err := s.LogFood(ctx, day, dt, "rice", "", map[string]float64{"kcal": 200}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogFood(ctx, day, dt, "tea", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if fval(sum["steps"]) != 1000 || sum["sleep_hours"] != 6.67 {
		t.Fatalf("summary %v", sum)
	}
	if _, ok := sum["net"]; ok {
		t.Fatalf("no single net: %v", sum)
	}
	if sum["workout_kcal"] != 150.0 || sum["active_kcal"] != 50.5 {
		t.Fatalf("split cal-out %v", sum)
	}
	mc, _ := sum["macro_counts"].(map[string]int64)
	if mc["kcal"] != 1 || mc["protein"] != 0 {
		t.Fatalf("macro_counts %v (rice had kcal only)", mc)
	}

	cleanDay(t, s, ctx, day)
}

func fptr(f float64) *float64 { return &f }

func strptr(s string) *string { return &s }

func countDay(t *testing.T, ctx context.Context, col *mongoDrv.Collection, key, day string) int {
	t.Helper()
	n, err := col.CountDocuments(ctx, bson.M{key: day})
	if err != nil {
		t.Fatal(err)
	}
	return int(n)
}

// cleanDay wipes one test day from all four collections, before and
// after. Aborted runs leave rows behind; without this a rerun trips the
// very dedup the suite is asserting.
func cleanDay(t *testing.T, s *Store, ctx context.Context, day string) {
	t.Helper()
	for _, c := range []struct {
		col *mongoDrv.Collection
		key string
	}{
		{s.days, "date"}, {s.sleep, "day"}, {s.workouts, "day"}, {s.food, "day"},
	} {
		if _, err := c.col.DeleteMany(ctx, bson.M{c.key: day}); err != nil {
			t.Fatal(err)
		}
	}
}

// Non-empty legacy hc_meals fails boot (fail-closed) instead of being
// dropped; an empty one is cleaned quietly.
func TestLegacyMealsGate(t *testing.T) {
	if os.Getenv("MONGODB_URI") == "" {
		t.Skip("MONGODB_URI not set")
	}
	t.Setenv("MONGODB_DB", "healthcheck_test")
	d, err := mongo.DB()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := d.Collection("hc_meals").InsertOne(ctx, bson.M{"date": "2020-01-01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(); err == nil {
		t.Fatal("expected refusal with non-empty hc_meals")
	} else if got := err.Error(); !strings.Contains(got, "hc_meals still holds") {
		t.Fatalf("wrong error: %v", err)
	}
	if _, err := d.Collection("hc_meals").DeleteMany(ctx, bson.M{}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(); err != nil {
		t.Fatalf("empty hc_meals should boot: %v", err)
	}
}

// A backfill's nights stay on their mornings: per-entry days survive
// RecordSync, rec.Date covers only the scalars.
func TestRecordSyncPreservesEntryDays(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for _, d := range []string{"2026-09-10", "2026-09-11", "2026-09-12", "2026-09-30"} {
		cleanDay(t, s, ctx, d)
	}
	start1, _ := time.Parse(time.RFC3339, "2026-09-10T22:00:00Z")
	start2, _ := time.Parse(time.RFC3339, "2026-09-11T22:00:00Z")
	steps := 100
	rec := SyncRecord{Date: "2026-09-12", Steps: &steps,
		Sleeps: []SleepIn{
			{Day: "2026-09-11", Start: &start1, Minutes: 400},
			{Day: "2026-09-12", Start: &start2, Minutes: 300},
		},
		Workouts: []WorkoutIn{{Day: "2026-09-10", Type: "run", Minutes: 30, Kcal: fptr(300)}},
	}
	res, err := s.RecordSync(ctx, rec)
	if err != nil || res.SessionsAdded != 2 || res.WorkoutsAdded != 1 {
		t.Fatalf("sync %v %v", res, err)
	}
	if n := countDay(t, ctx, s.sleep, "day", "2026-09-11"); n != 1 {
		t.Fatalf("2026-09-11 sessions: %d", n)
	}
	if n := countDay(t, ctx, s.sleep, "day", "2026-09-12"); n != 1 {
		t.Fatalf("2026-09-12 sessions: %d", n)
	}
	if n := countDay(t, ctx, s.workouts, "day", "2026-09-10"); n != 1 {
		t.Fatalf("2026-09-10 workouts: %d", n)
	}
	// Scalars land on rec.Date only.
	var d bson.M
	if err := s.days.FindOne(ctx, bson.M{"date": "2026-09-12"}).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if fval(d["steps"]) != 100 {
		t.Fatalf("steps %v (%T)", d["steps"], d["steps"])
	}
	// CorrectFood datetime refresh moves the day.
	dt, _ := time.Parse(time.RFC3339, "2026-09-10T08:00:00Z")
	row, err := s.LogFood(ctx, "2026-09-11", dt, "oats", "", map[string]float64{"kcal": 150}, "")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := row["id"].(string)
	newDT, _ := time.Parse(time.RFC3339, "2026-09-12T08:00:00+05:30")
	patched, err := s.CorrectFood(ctx, id, nil, nil, nil, nil, nil, &newDT)
	if err != nil {
		t.Fatal(err)
	}
	if patched["day"] != "2026-09-12" {
		t.Fatalf("day not refreshed: %v", patched)
	}
	// Cleanup.
	for _, c := range []struct {
		col *mongoDrv.Collection
		key string
	}{
		{s.days, "date"}, {s.sleep, "day"}, {s.workouts, "day"}, {s.food, "day"},
	} {
		if _, err := c.col.DeleteMany(ctx, bson.M{c.key: bson.M{"$gte": "2026-09-10", "$lte": "2026-09-12"}}); err != nil {
			t.Fatal(err)
		}
	}
}

// --- daily_summary targets ---------------------------------------------

// targetOf pulls one named target out of a daily summary, failing on a
// missing or malformed block.
func targetOf(t *testing.T, sum bson.M, name string) bson.M {
	t.Helper()
	targets, ok := sum["targets"].(bson.M)
	if !ok {
		t.Fatalf("targets missing or not an object: %v", sum["targets"])
	}
	entry, ok := targets[name].(bson.M)
	if !ok {
		t.Fatalf("target %s missing or not an object: %v", name, targets[name])
	}
	return entry
}

// wantTarget asserts one target's status and display (nil means the
// unknown contract: no measurement, no display).
func wantTarget(t *testing.T, sum bson.M, name, status string, display any) bson.M {
	t.Helper()
	e := targetOf(t, sum, name)
	if e["status"] != status {
		t.Fatalf("%s status: got %v want %v (%v)", name, e["status"], status, e)
	}
	if e["display"] != display {
		t.Fatalf("%s display: got %v want %v (%v)", name, e["display"], display, e)
	}
	return e
}

// wantActivity asserts a minimum-style target: status/display plus the
// always-present configured minimum and all-time record.
func wantActivity(t *testing.T, sum bson.M, name, status string, display any, min float64, record any) {
	t.Helper()
	e := wantTarget(t, sum, name, status, display)
	if e["min"] != min {
		t.Fatalf("%s min: got %v want %v", name, e["min"], min)
	}
	if e["personal_record"] != record {
		t.Fatalf("%s personal_record: got %v want %v", name, e["personal_record"], record)
	}
}

// cleanTargetDay wipes one day from every collection target evaluation
// reads; cleanDay misses hc_weight because no other summary test uses it.
func cleanTargetDay(t *testing.T, s *Store, ctx context.Context, day string) {
	t.Helper()
	cleanDay(t, s, ctx, day)
	if _, err := s.weight.DeleteMany(ctx, bson.M{"date": day}); err != nil {
		t.Fatal(err)
	}
}

// wipeTargetHistory clears the collections the all-time personal records
// read, so a leftover row from an aborted run cannot outrank the values a
// test inserts. Tests in one package run sequentially against the
// dedicated healthcheck_test database, so this is safe.
func wipeTargetHistory(t *testing.T, s *Store, ctx context.Context) {
	t.Helper()
	for _, col := range []*mongoDrv.Collection{s.days, s.workouts} {
		if _, err := col.DeleteMany(ctx, bson.M{}); err != nil {
			t.Fatal(err)
		}
	}
}

// Default profile: every target resolves with the documented default strings,
// and the whole status vocabulary (under/in/over) shows up across two days.
func TestDailySummaryTargetsDefaultProfile(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dayA, dayB := "2026-11-01", "2026-11-02"
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	for _, d := range []string{dayA, dayB} {
		cleanTargetDay(t, s, ctx, d)
	}
	defer func() {
		for _, d := range []string{dayA, dayB} {
			cleanTargetDay(t, s, ctx, d)
		}
		cleanProfile(t, s, ctx)
	}()

	dtA, _ := time.Parse(time.RFC3339, "2026-11-01T12:00:00Z")
	if _, err := s.LogFood(ctx, dayA, dtA, "thali", "",
		map[string]float64{"kcal": 2000, "protein": 150, "fat": 70, "fiber": 30}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWeight(ctx, dayA, 65.5); err != nil {
		t.Fatal(err)
	}
	stepsA, activeA, workoutA := 9000, 250.0, 350.0
	if _, err := s.RecordSync(ctx, SyncRecord{Date: dayA, Steps: &stepsA, ActiveKcal: &activeA}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWorkout(ctx, dayA, "run", 30, &workoutA); err != nil {
		t.Fatal(err)
	}
	sum, err := s.DailySummary(ctx, dayA)
	if err != nil {
		t.Fatal(err)
	}
	targets, _ := sum["targets"].(bson.M)
	if len(targets) != 7 {
		t.Fatalf("exactly seven targets expected: %v", targets)
	}
	if _, ok := targets["carbs"]; ok {
		t.Fatalf("carbs is reserved, not evaluated: %v", targets)
	}
	wantTarget(t, sum, "protein", targetOver, "target 104–143 g")
	wantTarget(t, sum, "fat", targetIn, "target 25–35% of cal")
	wantTarget(t, sum, "fiber", targetIn, "target ~28 g")
	wantTarget(t, sum, "weight", targetOver, "target 65 kg, +0.5")
	wantActivity(t, sum, "active_kcal", targetUnder, "min 300 kcal", 300, 250.0)
	wantActivity(t, sum, "workout_kcal", targetIn, "min 300 kcal", 300, 350.0)
	wantActivity(t, sum, "steps", targetIn, "min 8000 steps", 8000, 9000.0)

	dtB, _ := time.Parse(time.RFC3339, "2026-11-02T12:00:00Z")
	if _, err := s.LogFood(ctx, dayB, dtB, "salad", "",
		map[string]float64{"kcal": 1000, "protein": 90, "fat": 20, "fiber": 5}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWeight(ctx, dayB, 64); err != nil {
		t.Fatal(err)
	}
	stepsB, activeB, workoutB := 3000, 500.0, 100.0
	if _, err := s.RecordSync(ctx, SyncRecord{Date: dayB, Steps: &stepsB, ActiveKcal: &activeB}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWorkout(ctx, dayB, "walk", 20, &workoutB); err != nil {
		t.Fatal(err)
	}
	sum, err = s.DailySummary(ctx, dayB)
	if err != nil {
		t.Fatal(err)
	}
	wantTarget(t, sum, "protein", targetUnder, "target 104–143 g")
	wantTarget(t, sum, "fat", targetUnder, "target 25–35% of cal")
	wantTarget(t, sum, "fiber", targetUnder, "target ~14 g")
	wantTarget(t, sum, "weight", targetUnder, "target 65 kg, -1.0")
	// Records are all-time maxima across days, not today's value.
	wantActivity(t, sum, "active_kcal", targetIn, "min 300 kcal", 300, 500.0)
	wantActivity(t, sum, "workout_kcal", targetUnder, "min 300 kcal", 300, 350.0)
	wantActivity(t, sum, "steps", targetUnder, "min 8000 steps", 8000, 9000.0)
}

// Partial macro totals are lower bounds: the status stays "partial" even
// when the logged value alone would read over/in. For calorie-scaled targets
// (fat, fiber) a partial calorie denominator is itself a lower bound, so the
// display is dropped too: the "tea" food logs no macros, making kcal partial.
// Protein is a plain gram band, so it keeps its target display.
func TestDailySummaryTargetsPartialMacros(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2026-11-03"
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetDay(t, s, ctx, day)
	defer func() {
		cleanTargetDay(t, s, ctx, day)
		cleanProfile(t, s, ctx)
	}()

	dt, _ := time.Parse(time.RFC3339, "2026-11-03T12:00:00Z")
	if _, err := s.LogFood(ctx, day, dt, "shake", "",
		map[string]float64{"kcal": 2000, "protein": 500, "fat": 100, "fiber": 100}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogFood(ctx, day, dt, "tea", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	wantTarget(t, sum, "protein", targetPartial, "target 104–143 g")
	wantTarget(t, sum, "fat", targetPartial, nil)
	wantTarget(t, sum, "fiber", targetPartial, nil)
}

// Regression: a complete fat/fiber numerator against a partial calorie
// denominator must not produce a definitive status. Food A logs kcal+fat+
// fiber, food B logs only fat+fiber, so fat/fiber counts equal foodCount but
// kcal is a lower bound. The old code read fat 100 g of 2000 kcal as 45%
// (over) and fiber 30 g against ~28 g (in).
func TestDailySummaryTargetsPartialCalorieDenominator(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2026-11-06"
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetDay(t, s, ctx, day)
	defer func() {
		cleanTargetDay(t, s, ctx, day)
		cleanProfile(t, s, ctx)
	}()

	dt, _ := time.Parse(time.RFC3339, "2026-11-06T12:00:00Z")
	if _, err := s.LogFood(ctx, day, dt, "food-a", "",
		map[string]float64{"kcal": 2000, "fat": 90, "fiber": 10}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogFood(ctx, day, dt, "food-b", "",
		map[string]float64{"fat": 10, "fiber": 20}, ""); err != nil {
		t.Fatal(err)
	}
	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	wantTarget(t, sum, "fat", targetPartial, nil)
	wantTarget(t, sum, "fiber", targetPartial, nil)
}

// An empty day leaves every target unmeasured (nil display, unknown), but
// the activity entries still carry the configured minimum and the all-time
// record derived from other days.
func TestDailySummaryTargetsMissingMeasurements(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day, hist := "2026-11-05", "2026-11-04"
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	for _, d := range []string{day, hist} {
		cleanTargetDay(t, s, ctx, d)
	}
	defer func() {
		for _, d := range []string{day, hist} {
			cleanTargetDay(t, s, ctx, d)
		}
		cleanProfile(t, s, ctx)
	}()

	steps, active := 12000, 700.0
	if _, err := s.RecordSync(ctx, SyncRecord{Date: hist, Steps: &steps, ActiveKcal: &active}); err != nil {
		t.Fatal(err)
	}
	// Two workouts on one day: the record is their daily sum (600), which
	// is above either single workout.
	if _, err := s.LogWorkout(ctx, hist, "run", 30, fptr(200)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWorkout(ctx, hist, "lift", 20, fptr(400)); err != nil {
		t.Fatal(err)
	}

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"protein", "fat", "fiber", "weight"} {
		wantTarget(t, sum, name, targetUnknown, nil)
	}
	wantActivity(t, sum, "active_kcal", targetUnknown, nil, 300, 700.0)
	wantActivity(t, sum, "workout_kcal", targetUnknown, nil, 300, 600.0)
	wantActivity(t, sum, "steps", targetUnknown, nil, 8000, 12000.0)
}

// Compact formatting: integral values stay whole, fractions trim to at most
// two decimals.
func TestCompactNum(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{104, "104"}, {143, "143"}, {0, "0"}, {8000, "8000"},
		{25.5, "25.5"}, {25.25, "25.25"}, {29.4, "29.4"}, {1.239, "1.24"},
	}
	for _, c := range cases {
		if got := compactNum(c.in); got != c.want {
			t.Fatalf("compactNum(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// In-band values (and exact minima / exactly on the weight goal) read "in".
func TestEvaluateTargetsInBand(t *testing.T) {
	day := targetDay{
		totals:      map[string]any{"kcal": 2000.0, "protein": 120.0, "fat": 70.0, "fiber": 28.0},
		macroCounts: map[string]int64{"kcal": 1, "protein": 1, "fat": 1, "fiber": 1},
		foodCount:   1, weightKg: 65.0, steps: 8000, activeKcal: 300.0, workoutKcal: 300.0,
	}
	got := evaluateTargets(DefaultProfile(), day,
		personalRecords{activeKcal: 300.0, workoutKcal: 300.0, steps: 8000})
	for _, name := range []string{"protein", "fat", "fiber", "weight", "active_kcal", "workout_kcal", "steps"} {
		if e := got[name].(bson.M); e["status"] != targetIn {
			t.Fatalf("%s at its target: %v", name, e)
		}
	}
	if e := got["weight"].(bson.M); e["display"] != "target 65 kg, +0.0" {
		t.Fatalf("weight zero delta display: %v", e)
	}
}

// A fractional fiber target keeps its decimals instead of rounding away.
func TestFiberTargetFractionalDisplay(t *testing.T) {
	day := targetDay{
		totals:      map[string]any{"kcal": 2100.0, "fiber": 30.0},
		macroCounts: map[string]int64{"kcal": 1, "fiber": 1},
		foodCount:   1,
	}
	e := fiberTarget(day, DefaultProfile())
	if e["display"] != "target ~29.4 g" || e["status"] != targetIn {
		t.Fatalf("fiber: %v", e)
	}
}
