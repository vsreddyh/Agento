package healthcheck

import (
	"context"
	"math"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

// --- pure helpers -------------------------------------------------------

// The gains curve: base without observations or headroom, strictly rising
// with diminishing increments, and the ceiling exactly at 30 observations.
func TestLogGainTarget(t *testing.T) {
	for _, c := range []struct {
		base, ceiling float64
		obs           int
		want          float64
	}{
		{100, 200, 0, 100},  // no observations: base
		{100, 200, -5, 100}, // negative counts as none
		{100, 100, 10, 100},
		{100, 90, 10, 100}, // no headroom: never below base
	} {
		if got := logGainTarget(c.base, c.ceiling, c.obs); got != c.want {
			t.Fatalf("logGainTarget(%v, %v, %d) = %v, want %v", c.base, c.ceiling, c.obs, got, c.want)
		}
	}
	if got := logGainTarget(100, 200, historyDays); got != 200 {
		t.Fatalf("30 observations must reach the ceiling exactly: got %v", got)
	}
	if got := logGainTarget(100, 200, historyDays*2); got != 200 {
		t.Fatalf("the curve must cap at the ceiling: got %v", got)
	}
	prev := logGainTarget(100, 200, 0)
	prevDelta := math.Inf(1)
	for obs := 1; obs <= historyDays; obs++ {
		cur := logGainTarget(100, 200, obs)
		if cur <= prev {
			t.Fatalf("obs %d: %v is not above %v", obs, cur, prev)
		}
		if cur > 200 {
			t.Fatalf("obs %d: %v exceeds the ceiling", obs, cur)
		}
		delta := cur - prev
		if delta >= prevDelta {
			t.Fatalf("obs %d: increment %v is not smaller than %v", obs, delta, prevDelta)
		}
		prev, prevDelta = cur, delta
	}
}

func TestMedian(t *testing.T) {
	if got := median(nil); got != 0 {
		t.Fatalf("median of none = %v, want 0", got)
	}
	if got := median([]float64{500}); got != 500 {
		t.Fatalf("median of one = %v, want 500", got)
	}
	if got := median([]float64{3, 1, 2}); got != 2 {
		t.Fatalf("median odd = %v, want 2", got)
	}
	if got := median([]float64{4, 1, 3, 2}); got != 2.5 {
		t.Fatalf("median even = %v, want 2.5", got)
	}
	in := []float64{3, 1, 2}
	median(in)
	if in[0] != 3 || in[1] != 1 || in[2] != 2 {
		t.Fatalf("median must not reorder its input: %v", in)
	}
}

// The configured minimum is an unconditional floor even above the all-time
// record: the gains curve only runs toward a record it has headroom under, so
// a floor (or a window median) above the record wins and the target may exceed
// it. The record itself is never moved -- it stays the all-time best day.
func TestActivityResolvedFloorWinsAboveRecord(t *testing.T) {
	pr := fptr(80)
	for _, c := range []struct {
		name   string
		mode   string
		min    float64
		values []float64
		want   float64
	}{
		{"gains floor above record", ModeAutoGains, 100, []float64{80, 70}, 100},
		{"maintain floor above record", ModeAutoMaintain, 100, []float64{80, 70}, 100},
		{"gains median above record", ModeAutoGains, 50, []float64{90}, 90},
		{"gains below record stays under it", ModeAutoGains, 50, []float64{70, 72}, round1(logGainTarget(71, 80, 2))},
	} {
		if got := activityResolved(c.mode, c.min, c.values, pr); got != c.want {
			t.Fatalf("%s: activityResolved(%s, %v, %v, 80) = %v, want %v",
				c.name, c.mode, c.min, c.values, got, c.want)
		}
	}

	// With headroom the curve stays at or under the record and reaches it
	// exactly at 30 observations.
	values := make([]float64, 0, historyDays)
	for n := 1; n <= historyDays; n++ {
		values = append(values, 71)
		got := activityResolved(ModeAutoGains, 50, values, pr)
		if got > *pr {
			t.Fatalf("%d observations: target %v passed the record %v", n, got, *pr)
		}
		if n == historyDays && got != *pr {
			t.Fatalf("30 observations must reach the record: got %v want %v", got, *pr)
		}
	}
}

// --- database tests -----------------------------------------------------

// cleanTargetWindow removes every row the 30-day history window can read.
// wipeTargetHistory covers only the all-time-record collections, so food and
// weight need their own range cleanup.
func cleanTargetWindow(t *testing.T, s *Store, ctx context.Context, start, end string) {
	t.Helper()
	rng := bson.M{"$gte": start, "$lte": end}
	if _, err := s.food.DeleteMany(ctx, bson.M{"day": rng}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.weight.DeleteMany(ctx, bson.M{"date": rng}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.days.DeleteMany(ctx, bson.M{"date": rng}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.workouts.DeleteMany(ctx, bson.M{"day": rng}); err != nil {
		t.Fatal(err)
	}
}

// seedTargetFood logs one food row for a day.
func seedTargetFood(t *testing.T, s *Store, ctx context.Context, day string, macros map[string]float64) {
	t.Helper()
	dt, _ := time.Parse(time.RFC3339, day+"T12:00:00Z")
	if _, err := s.LogFood(ctx, day, dt, "meal", "", macros, ""); err != nil {
		t.Fatal(err)
	}
}

func seedTargetWeight(t *testing.T, s *Store, ctx context.Context, day string, kg float64) {
	t.Helper()
	if _, err := s.LogWeight(ctx, day, kg); err != nil {
		t.Fatal(err)
	}
}

func seedTargetDay(t *testing.T, s *Store, ctx context.Context, day string, steps int, active float64) {
	t.Helper()
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, Steps: &steps, ActiveKcal: &active}); err != nil {
		t.Fatal(err)
	}
}

func seedTargetWorkout(t *testing.T, s *Store, ctx context.Context, day, typ string, minutes, kcal float64) {
	t.Helper()
	if _, err := s.LogWorkout(ctx, day, typ, minutes, fptr(kcal)); err != nil {
		t.Fatal(err)
	}
}

// wantMode asserts one target entry's mode label.
func wantMode(t *testing.T, e bson.M, want string) {
	t.Helper()
	if e["mode"] != want {
		t.Fatalf("mode: got %v want %v (%v)", e["mode"], want, e)
	}
}

// wantNum asserts one numeric field of a target entry.
func wantNum(t *testing.T, e bson.M, key string, want float64) {
	t.Helper()
	got, ok := targetNum(e[key])
	if !ok || math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s: got %v want %v (%v)", key, e[key], want, e)
	}
}

// wantRecord asserts the all-time personal record field.
func wantRecord(t *testing.T, e bson.M, want float64) {
	t.Helper()
	got, ok := targetNum(e["personal_record"])
	if !ok || got != want {
		t.Fatalf("personal_record: got %v want %v (%v)", e["personal_record"], want, e)
	}
}

func autoProfile(modes Modes) Profile {
	p := DefaultProfile()
	p.Modes = modes
	return p
}

// All seven targets in auto_maintain: each resolved value comes from the
// window's observations, the activity minimum stays the configured floor,
// and the personal records stay all-time maxima.
func TestAutoMaintainTargets(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2027-01-20"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, start, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, start, day)
		cleanProfile(t, s, ctx)
	}()

	if _, err := s.UpdateProfile(ctx, autoProfile(Modes{
		Weight: ModeAutoMaintain, Protein: ModeAutoMaintain, Fat: ModeAutoMaintain,
		Fiber: ModeAutoMaintain, ActiveKcal: ModeAutoMaintain, WorkoutKcal: ModeAutoMaintain,
		Steps: ModeAutoMaintain,
	})); err != nil {
		t.Fatal(err)
	}

	days := []string{"2027-01-18", "2027-01-19", "2027-01-20"}
	for i, d := range days {
		seedTargetFood(t, s, ctx, d, map[string]float64{
			"kcal": 2000, "protein": []float64{100, 120, 140}[i],
			"fat": []float64{50, 60, 70}[i], "fiber": []float64{20, 30, 40}[i],
		})
		seedTargetWeight(t, s, ctx, d, []float64{70, 72, 74}[i])
		seedTargetDay(t, s, ctx, d, []int{9000, 10000, 11000}[i], []float64{400, 500, 600}[i])
	}
	// Two workouts on one day add up: the 2027-01-18 daily total is 300.
	seedTargetWorkout(t, s, ctx, "2027-01-18", "run", 30, 200)
	seedTargetWorkout(t, s, ctx, "2027-01-18", "lift", 20, 100)
	seedTargetWorkout(t, s, ctx, "2027-01-19", "run", 30, 400)
	seedTargetWorkout(t, s, ctx, "2027-01-20", "run", 30, 500)

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	// protein: avg 120 -> ±12% band; today 140 is over.
	e := wantTarget(t, sum, "protein", targetOver, "target 105.6–134.4 g")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "lo", 105.6)
	wantNum(t, e, "hi", 134.4)

	// fat: shares 22.5/27/31.5 -> avg 27 -> ±3 band; today 31.5% is over.
	e = wantTarget(t, sum, "fat", targetOver, "target 24–30% of cal")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "lo", 24)
	wantNum(t, e, "hi", 30)

	// fiber: 90 g over 6000 kcal -> 15 g/1000 kcal; today 40 g against 30 g.
	e = wantTarget(t, sum, "fiber", targetIn, "target ~30 g")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "rate", 15)

	// weight: median 72; today 74.
	e = wantTarget(t, sum, "weight", targetOver, "target 72 kg, +2.0")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "target", 72)

	// steps: median 10000; today 11000. min stays the configured 8000 and the
	// auto display names it as the floor.
	e = wantTarget(t, sum, "steps", targetIn, "auto target 10000 steps, min 8000 steps")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "min", 8000)
	wantNum(t, e, "target", 10000)
	wantRecord(t, e, 11000)

	// active: median 500; today 600.
	e = wantTarget(t, sum, "active_kcal", targetIn, "auto target 500 kcal, min 300 kcal")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "min", 300)
	wantNum(t, e, "target", 500)
	wantRecord(t, e, 600)

	// workout: daily sums 300/400/500 -> median 400; today 500.
	e = wantTarget(t, sum, "workout_kcal", targetIn, "auto target 400 kcal, min 300 kcal")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "min", 300)
	wantNum(t, e, "target", 400)
	wantRecord(t, e, 500)
}

// auto_gains moves from the window baseline toward the observed ceiling:
// the resolved values sit between the maintain baseline and the maximum, and
// the activity target never passes the all-time record.
func TestAutoGainsTargets(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2027-02-10"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, start, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, start, day)
		cleanProfile(t, s, ctx)
	}()

	if _, err := s.UpdateProfile(ctx, autoProfile(Modes{
		Weight: ModeAutoGains, Protein: ModeAutoGains, Fat: ModeAutoGains,
		Fiber: ModeAutoGains, ActiveKcal: ModeAutoGains, WorkoutKcal: ModeAutoGains,
		Steps: ModeAutoGains,
	})); err != nil {
		t.Fatal(err)
	}

	// Five food days: protein 100..140 (avg 120), fat shares 20..28 (avg 24),
	// fiber rates 10..30 (aggregate 20).
	foodDays := []string{"2027-02-06", "2027-02-07", "2027-02-08", "2027-02-09", "2027-02-10"}
	for i, d := range foodDays {
		seedTargetFood(t, s, ctx, d, map[string]float64{
			"kcal": 1800, "protein": []float64{100, 110, 120, 130, 140}[i],
			"fat": []float64{40, 44, 48, 52, 56}[i], "fiber": []float64{18, 27, 36, 45, 54}[i],
		})
	}
	measureDays := []string{"2027-02-08", "2027-02-09", "2027-02-10"}
	for i, d := range measureDays {
		seedTargetWeight(t, s, ctx, d, []float64{70, 72, 74}[i])
		seedTargetDay(t, s, ctx, d, []int{9000, 10000, 11000}[i], []float64{400, 500, 600}[i])
		seedTargetWorkout(t, s, ctx, d, "run", 30, []float64{300, 400, 500}[i])
	}

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	// protein: center walks from avg 120 toward max 140.
	center := logGainTarget(120, 140, 5)
	if center <= 120 || center >= 140 {
		t.Fatalf("protein gains center %v is not between avg and max", center)
	}
	e := targetOf(t, sum, "protein")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "lo", round1(center*0.88))
	wantNum(t, e, "hi", round1(center*1.12))

	// fat: center walks from 24 toward 28, band ±3.
	center = logGainTarget(24, 28, 5)
	e = targetOf(t, sum, "fat")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "lo", round1(center-3))
	wantNum(t, e, "hi", round1(center+3))

	// fiber: rate walks from the aggregate 20 toward the best day 30.
	e = targetOf(t, sum, "fiber")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "rate", round1(logGainTarget(20, 30, 5)))
	if rate, _ := targetNum(e["rate"]); rate <= 20 || rate >= 30 {
		t.Fatalf("fiber gains rate %v is not between aggregate and best day", rate)
	}

	// weight: median 72 toward max 74.
	e = targetOf(t, sum, "weight")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "target", round1(logGainTarget(72, 74, 3)))

	// steps: base 10000 toward the 11000 record, never past it.
	e = targetOf(t, sum, "steps")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "target", round1(logGainTarget(10000, 11000, 3)))
	if target, _ := targetNum(e["target"]); target < 10000 || target > 11000 {
		t.Fatalf("steps gains target %v is outside [base, PR]", target)
	}
	wantRecord(t, e, 11000)

	e = targetOf(t, sum, "active_kcal")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "target", round1(logGainTarget(500, 600, 3)))
	wantRecord(t, e, 600)

	e = targetOf(t, sum, "workout_kcal")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "target", round1(logGainTarget(400, 500, 3)))
	wantRecord(t, e, 500)
}

// Modes are independent per target: manual targets keep the configured value
// (and the pre-auto display) even while other targets derive from history.
func TestMixedTargetModes(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2027-02-20"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, start, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, start, day)
		cleanProfile(t, s, ctx)
	}()

	p := DefaultProfile()
	p.Modes = Modes{Protein: ModeAutoMaintain, Steps: ModeAutoGains}
	if _, err := s.UpdateProfile(ctx, p); err != nil {
		t.Fatal(err)
	}

	seedTargetFood(t, s, ctx, "2027-02-19", map[string]float64{"kcal": 2000, "protein": 100, "fat": 50, "fiber": 20})
	seedTargetFood(t, s, ctx, day, map[string]float64{"kcal": 2000, "protein": 140, "fat": 60, "fiber": 30})
	seedTargetWeight(t, s, ctx, "2027-02-19", 70)
	seedTargetWeight(t, s, ctx, day, 72)
	for i, d := range []string{"2027-02-18", "2027-02-19", day} {
		seedTargetDay(t, s, ctx, d, []int{9000, 10000, 11000}[i], []float64{400, 500, 600}[i])
	}
	seedTargetWorkout(t, s, ctx, day, "run", 30, 500)

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	// protein is auto: avg 120 -> 105.6..134.4; today 140 is over.
	e := targetOf(t, sum, "protein")
	wantMode(t, e, ModeAutoMaintain)
	wantNum(t, e, "lo", 105.6)
	wantNum(t, e, "hi", 134.4)

	// weight is manual: the configured goal, not the 71 median.
	e = wantTarget(t, sum, "weight", targetOver, "target 65 kg, +7.0")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 65)

	// fat and fiber are manual: the configured band/rate, not the history.
	e = wantTarget(t, sum, "fat", targetIn, "target 25–35% of cal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "lo", 25)
	wantNum(t, e, "hi", 35)

	e = wantTarget(t, sum, "fiber", targetIn, "target ~28 g")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "rate", 14)

	// steps are auto_gains: base 10000 toward the 11000 record, floor 8000.
	stepsTarget := round1(logGainTarget(10000, 11000, 3))
	e = wantTarget(t, sum, "steps", targetIn, "auto target "+compactNum(stepsTarget)+" steps, min 8000 steps")
	wantMode(t, e, ModeAutoGains)
	wantNum(t, e, "target", stepsTarget)
	wantRecord(t, e, 11000)

	// active/workout are manual: min is the target and the old display wins.
	e = wantTarget(t, sum, "active_kcal", targetIn, "min 300 kcal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 300)

	e = wantTarget(t, sum, "workout_kcal", targetIn, "min 300 kcal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 300)
}

// The 30-day window bounds what auto modes see, but personal records stay
// all-time: data older than the window must not move a resolved target, yet
// must still show up as the record.
func TestAutoWindowBoundary(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day, oldDay := "2027-03-10", "2027-02-08"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	if start != "2027-02-09" {
		t.Fatalf("window start: got %s want 2027-02-09", start)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, oldDay, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, oldDay, day)
		cleanProfile(t, s, ctx)
	}()

	if _, err := s.UpdateProfile(ctx, autoProfile(Modes{
		Weight: ModeAutoMaintain, Protein: ModeAutoMaintain, Fat: ModeAutoMaintain,
		Fiber: ModeAutoMaintain, ActiveKcal: ModeAutoMaintain, WorkoutKcal: ModeAutoMaintain,
		Steps: ModeAutoMaintain,
	})); err != nil {
		t.Fatal(err)
	}

	// One day just outside the window, deliberately extreme.
	seedTargetFood(t, s, ctx, oldDay, map[string]float64{"kcal": 2000, "protein": 1000, "fat": 500, "fiber": 500})
	seedTargetWeight(t, s, ctx, oldDay, 60)
	seedTargetDay(t, s, ctx, oldDay, 50000, 2000)
	seedTargetWorkout(t, s, ctx, oldDay, "run", 30, 900)

	// Recent days inside it.
	seedTargetFood(t, s, ctx, "2027-02-20", map[string]float64{"kcal": 2000, "protein": 100, "fat": 40, "fiber": 20})
	seedTargetFood(t, s, ctx, day, map[string]float64{"kcal": 2000, "protein": 110, "fat": 50, "fiber": 30})
	for i, d := range []string{"2027-02-20", "2027-02-21", day} {
		seedTargetWeight(t, s, ctx, d, []float64{70, 72, 74}[i])
		seedTargetDay(t, s, ctx, d, []int{9000, 10000, 11000}[i], []float64{400, 500, 600}[i])
		seedTargetWorkout(t, s, ctx, d, "run", 30, []float64{300, 400, 500}[i])
	}

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	// protein: avg of 100/110 only -> 105 -> band; the 1000 must not leak.
	e := targetOf(t, sum, "protein")
	wantNum(t, e, "lo", 92.4)
	wantNum(t, e, "hi", 117.6)

	// fat: shares 18/22.5 -> avg 20.25 ±3.
	e = targetOf(t, sum, "fat")
	wantNum(t, e, "lo", 17.3)
	wantNum(t, e, "hi", 23.3)

	// fiber: 50 g over 4000 kcal -> 12.5.
	e = targetOf(t, sum, "fiber")
	wantNum(t, e, "rate", 12.5)

	// weight: median of 70/72/74; a leaked 60 would make it 71.
	e = targetOf(t, sum, "weight")
	wantNum(t, e, "target", 72)

	// steps: window median 10000 (leaked median would be 10500), record 50000.
	e = targetOf(t, sum, "steps")
	wantNum(t, e, "target", 10000)
	wantRecord(t, e, 50000)

	e = targetOf(t, sum, "active_kcal")
	wantNum(t, e, "target", 500)
	wantRecord(t, e, 2000)

	e = targetOf(t, sum, "workout_kcal")
	wantNum(t, e, "target", 400)
	wantRecord(t, e, 900)
}

// No history at all: auto modes fall back to the configured values, the
// activity minimum is the target, and today's below-minimum measurements
// still display the auto target line (with the floor) instead of the manual
// "min" line.
func TestAutoNoHistoryFallback(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2027-04-10"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, start, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, start, day)
		cleanProfile(t, s, ctx)
	}()

	if _, err := s.UpdateProfile(ctx, autoProfile(Modes{
		Weight: ModeAutoMaintain, Protein: ModeAutoMaintain, Fat: ModeAutoMaintain,
		Fiber: ModeAutoMaintain, ActiveKcal: ModeAutoMaintain, WorkoutKcal: ModeAutoMaintain,
		Steps: ModeAutoMaintain,
	})); err != nil {
		t.Fatal(err)
	}

	// Only today, all below the configured minima: base stays the floor.
	seedTargetDay(t, s, ctx, day, 3000, 100)
	seedTargetWorkout(t, s, ctx, day, "run", 30, 50)

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	e := wantTarget(t, sum, "protein", targetUnknown, nil)
	wantNum(t, e, "lo", 104)
	wantNum(t, e, "hi", 143)

	e = wantTarget(t, sum, "fat", targetUnknown, nil)
	wantNum(t, e, "lo", 25)
	wantNum(t, e, "hi", 35)

	e = wantTarget(t, sum, "fiber", targetUnknown, nil)
	wantNum(t, e, "rate", 14)

	e = wantTarget(t, sum, "weight", targetUnknown, nil)
	wantNum(t, e, "target", 65)

	e = wantTarget(t, sum, "steps", targetUnder, "auto target 8000 steps, min 8000 steps")
	wantNum(t, e, "min", 8000)
	wantNum(t, e, "target", 8000)
	wantRecord(t, e, 3000)

	e = wantTarget(t, sum, "active_kcal", targetUnder, "auto target 300 kcal, min 300 kcal")
	wantNum(t, e, "min", 300)
	wantNum(t, e, "target", 300)
	wantRecord(t, e, 100)

	e = wantTarget(t, sum, "workout_kcal", targetUnder, "auto target 300 kcal, min 300 kcal")
	wantNum(t, e, "min", 300)
	wantNum(t, e, "target", 300)
	wantRecord(t, e, 50)
}

// The manual profile (the default) keeps every pre-auto display and status,
// and now reports mode plus the resolved fields that auto modes would use.
func TestManualTargetFields(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	day := "2027-04-20"
	start, _, err := historyWindow(day)
	if err != nil {
		t.Fatal(err)
	}
	wipeTargetHistory(t, s, ctx)
	cleanProfile(t, s, ctx)
	cleanTargetWindow(t, s, ctx, start, day)
	defer func() {
		cleanTargetWindow(t, s, ctx, start, day)
		cleanProfile(t, s, ctx)
	}()

	seedTargetFood(t, s, ctx, day, map[string]float64{"kcal": 2000, "protein": 120, "fat": 70, "fiber": 28})
	seedTargetWeight(t, s, ctx, day, 65)
	seedTargetDay(t, s, ctx, day, 9000, 350)
	seedTargetWorkout(t, s, ctx, day, "run", 30, 350)

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	e := wantTarget(t, sum, "protein", targetIn, "target 104–143 g")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "lo", 104)
	wantNum(t, e, "hi", 143)

	e = wantTarget(t, sum, "fat", targetIn, "target 25–35% of cal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "lo", 25)
	wantNum(t, e, "hi", 35)

	e = wantTarget(t, sum, "fiber", targetIn, "target ~28 g")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "rate", 14)

	e = wantTarget(t, sum, "weight", targetIn, "target 65 kg, +0.0")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 65)

	e = wantTarget(t, sum, "steps", targetIn, "min 8000 steps")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "min", 8000)
	wantNum(t, e, "target", 8000)

	e = wantTarget(t, sum, "active_kcal", targetIn, "min 300 kcal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 300)

	e = wantTarget(t, sum, "workout_kcal", targetIn, "min 300 kcal")
	wantMode(t, e, ModeManual)
	wantNum(t, e, "target", 300)
}
