package healthcheck

import (
	"context"
	"math"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

// cleanProfile wipes the singleton, before and after: an aborted run must
// not leak a stored profile into the next one.
func cleanProfile(t *testing.T, s *Store, ctx context.Context) {
	t.Helper()
	if _, err := s.profile.DeleteMany(ctx, bson.M{"_id": profileID}); err != nil {
		t.Fatal(err)
	}
}

// bandOf reads a nested band out of a profile map.
func bandOf(t *testing.T, m bson.M, key string) Band {
	t.Helper()
	b, ok := m[key].(bson.M)
	if !ok {
		t.Fatalf("%s is not a nested band: %v", key, m[key])
	}
	lo, _ := b["lo"].(float64)
	hi, _ := b["hi"].(float64)
	return Band{Lo: lo, Hi: hi}
}

// Absent profile reads as the rollout defaults, in the same shape, without
// an invented updated_at.
func TestProfileDefaultsWhenAbsent(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cleanProfile(t, s, ctx)
	defer cleanProfile(t, s, ctx)

	got, err := s.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	def := DefaultProfile()
	if got["weight_goal_kg"] != def.WeightGoalKg ||
		got["fiber_g_per_1000_kcal"] != def.FiberGPer1000Kcal ||
		got["active_kcal_min"] != def.ActiveKcalMin ||
		got["workout_kcal_min"] != def.WorkoutKcalMin ||
		got["steps_min"] != def.StepsMin {
		t.Fatalf("default scalars: %v", got)
	}
	for key, want := range map[string]Band{
		"protein_g": def.ProteinG, "fat_pct_of_cal": def.FatPctOfCal, "carbs_pct_of_cal": def.CarbsPctOfCal,
	} {
		if b := bandOf(t, got, key); b != want {
			t.Fatalf("%s default: got %v want %v", key, b, want)
		}
	}
	if _, ok := got["updated_at"]; ok {
		t.Fatalf("absent profile must not invent updated_at: %v", got)
	}
	if _, ok := got["_id"]; ok {
		t.Fatalf("_id must not leak as profile data: %v", got)
	}
}

// Update then get round-trips every field, nested bands included, and an
// invalid update is rejected without touching the stored document.
func TestProfileUpdateGetRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cleanProfile(t, s, ctx)
	defer cleanProfile(t, s, ctx)

	p := Profile{
		WeightGoalKg:      70.5,
		ProteinG:          Band{Lo: 120, Hi: 160},
		FatPctOfCal:       Band{Lo: 20, Hi: 30},
		FiberGPer1000Kcal: 16,
		CarbsPctOfCal:     Band{Lo: 40, Hi: 55},
		ActiveKcalMin:     450,
		WorkoutKcalMin:    350,
		StepsMin:          10000,
	}
	out, err := s.UpdateProfile(ctx, p)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	ts, ok := out["updated_at"].(string)
	if !ok {
		t.Fatalf("update result missing updated_at: %v", out)
	}
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Fatalf("updated_at %q is not RFC3339: %v", ts, err)
	}
	if _, ok := out["_id"]; ok {
		t.Fatalf("_id must not leak as profile data: %v", out)
	}
	got, err := s.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got["weight_goal_kg"] != p.WeightGoalKg ||
		got["fiber_g_per_1000_kcal"] != p.FiberGPer1000Kcal ||
		got["active_kcal_min"] != p.ActiveKcalMin ||
		got["workout_kcal_min"] != p.WorkoutKcalMin ||
		got["steps_min"] != p.StepsMin {
		t.Fatalf("scalars did not round-trip: %v", got)
	}
	for key, want := range map[string]Band{
		"protein_g": p.ProteinG, "fat_pct_of_cal": p.FatPctOfCal, "carbs_pct_of_cal": p.CarbsPctOfCal,
	} {
		if b := bandOf(t, got, key); b != want {
			t.Fatalf("%s did not round-trip: got %v want %v", key, b, want)
		}
	}
	if got["updated_at"] != ts {
		t.Fatalf("get updated_at %v != update result %v", got["updated_at"], ts)
	}
	// Singleton: repeated writes keep exactly one document.
	if n := countDay(t, ctx, s.profile, "_id", profileID); n != 1 {
		t.Fatalf("profile documents: %d", n)
	}
	bad := p
	bad.WeightGoalKg = -1
	if _, err := s.UpdateProfile(ctx, bad); err == nil {
		t.Fatal("expected invalid-update error")
	}
	again, err := s.GetProfile(ctx)
	if err != nil || again["weight_goal_kg"] != p.WeightGoalKg {
		t.Fatalf("invalid update changed the stored profile: %v %v", again, err)
	}
}

// Update is a full replacement, not a merge: a second update with defaults
// leaves nothing from the first document behind.
func TestProfileFullReplacement(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cleanProfile(t, s, ctx)
	defer cleanProfile(t, s, ctx)

	p := DefaultProfile()
	p.WeightGoalKg = 72
	p.ProteinG = Band{Lo: 200, Hi: 220}
	p.StepsMin = 12000
	if _, err := s.UpdateProfile(ctx, p); err != nil {
		t.Fatalf("update: %v", err)
	}
	out, err := s.UpdateProfile(ctx, DefaultProfile())
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	def := DefaultProfile()
	if out["weight_goal_kg"] != def.WeightGoalKg || out["steps_min"] != def.StepsMin {
		t.Fatalf("scalars not replaced: %v", out)
	}
	if b := bandOf(t, out, "protein_g"); b != def.ProteinG {
		t.Fatalf("band not replaced: %v", b)
	}
	var raw bson.M
	if err := s.profile.FindOne(ctx, bson.M{"_id": profileID}).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	// _id + updated_at + the eight profile keys: no stale field survives.
	if len(raw) != 10 {
		t.Fatalf("unexpected stored keys after replacement: %v", raw)
	}
}

// Validation is pure: every rejection is a *StoreError, zero stays valid,
// and NaN/Inf, negatives, reversed bands, out-of-range percentages and the
// absurdity caps are all refused.
func TestProfileValidate(t *testing.T) {
	if err := ValidateProfile(DefaultProfile()); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
	zero := DefaultProfile()
	zero.WeightGoalKg, zero.StepsMin = 0, 0
	zero.ProteinG = Band{}
	if err := ValidateProfile(zero); err != nil {
		t.Fatalf("zero means no minimum and must validate: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*Profile)
	}{
		{"negative weight", func(p *Profile) { p.WeightGoalKg = -1 }},
		{"negative steps", func(p *Profile) { p.StepsMin = -1 }},
		{"reversed protein band", func(p *Profile) { p.ProteinG = Band{Lo: 143, Hi: 104} }},
		{"reversed fat band", func(p *Profile) { p.FatPctOfCal = Band{Lo: 35, Hi: 25} }},
		{"fat percent over 100", func(p *Profile) { p.FatPctOfCal = Band{Lo: 25, Hi: 101} }},
		{"carbs percent over 100", func(p *Profile) { p.CarbsPctOfCal = Band{Lo: 45, Hi: 101} }},
		{"NaN protein", func(p *Profile) { p.ProteinG = Band{Lo: math.NaN(), Hi: 143} }},
		{"infinite steps", func(p *Profile) { p.StepsMin = math.Inf(1) }},
		{"weight cap", func(p *Profile) { p.WeightGoalKg = 501 }},
		{"protein cap", func(p *Profile) { p.ProteinG = Band{Lo: 104, Hi: 10001} }},
		{"fiber cap", func(p *Profile) { p.FiberGPer1000Kcal = 10001 }},
		{"active cap", func(p *Profile) { p.ActiveKcalMin = 100001 }},
		{"workout cap", func(p *Profile) { p.WorkoutKcalMin = 100001 }},
		{"steps cap", func(p *Profile) { p.StepsMin = 1000001 }},
	}
	for _, tc := range cases {
		p := DefaultProfile()
		tc.mutate(&p)
		err := ValidateProfile(p)
		if err == nil {
			t.Fatalf("%s was accepted", tc.name)
		}
		if _, ok := err.(*StoreError); !ok {
			t.Fatalf("%s returned %T, not *StoreError", tc.name, err)
		}
	}
}

// A stored profile changes every resolved display, status and activity
// minimum; personal records stay all-time maxima and are never
// auto-adjusted to the new minimum.
func TestDailySummaryTargetsCustomProfile(t *testing.T) {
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

	p := DefaultProfile()
	p.WeightGoalKg = 70
	p.ProteinG = Band{Lo: 120, Hi: 160}
	p.FatPctOfCal = Band{Lo: 20, Hi: 30}
	p.FiberGPer1000Kcal = 16
	p.ActiveKcalMin = 450
	p.WorkoutKcalMin = 350
	p.StepsMin = 10000
	if _, err := s.UpdateProfile(ctx, p); err != nil {
		t.Fatal(err)
	}

	dt, _ := time.Parse(time.RFC3339, "2026-11-06T12:00:00Z")
	// kcal 2000, protein 140, fat 50 (22.5%), fiber 32 (16 * 2000 / 1000).
	if _, err := s.LogFood(ctx, day, dt, "bowl", "",
		map[string]float64{"kcal": 2000, "protein": 140, "fat": 50, "fiber": 32}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWeight(ctx, day, 70); err != nil {
		t.Fatal(err)
	}
	steps, active, workout := 9000, 500.0, 300.0
	if _, err := s.RecordSync(ctx, SyncRecord{Date: day, Steps: &steps, ActiveKcal: &active}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogWorkout(ctx, day, "row", 30, &workout); err != nil {
		t.Fatal(err)
	}

	sum, err := s.DailySummary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	wantTarget(t, sum, "protein", targetIn, "target 120–160 g")
	wantTarget(t, sum, "fat", targetIn, "target 20–30% of cal")
	wantTarget(t, sum, "fiber", targetIn, "target ~32 g")
	wantTarget(t, sum, "weight", targetIn, "target 70 kg, +0.0")
	// Steps are under the raised minimum but the record stays the measured
	// 9000, not the 10000 minimum.
	wantActivity(t, sum, "steps", targetUnder, "min 10000 steps", 10000, 9000.0)
	wantActivity(t, sum, "active_kcal", targetIn, "min 450 kcal", 450, 500.0)
	wantActivity(t, sum, "workout_kcal", targetUnder, "min 350 kcal", 350, 300.0)
}
