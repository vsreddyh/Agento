package healthcheck

import (
	"context"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	mongoDrv "go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// profileID is the singleton key: the profile is one document, never a list.
const profileID = "profile"

// Profile plausibility caps. Where an absurdity bound already exists in
// store.go it is reused, so the profile cannot store a value the rest of
// the store would treat as garbage.
const (
	maxProfileWeightKg = 500
	maxProfilePct      = 100
)

// Band is an inclusive target range (lo..hi) for one metric.
type Band struct {
	Lo float64 `bson:"lo" json:"lo"`
	Hi float64 `bson:"hi" json:"hi"`
}

// Profile is the singleton health profile: the targets daily_summary
// evaluates against. One document, full replacement on update.
type Profile struct {
	WeightGoalKg      float64 `bson:"weight_goal_kg" json:"weight_goal_kg"`
	ProteinG          Band    `bson:"protein_g" json:"protein_g"`
	FatPctOfCal       Band    `bson:"fat_pct_of_cal" json:"fat_pct_of_cal"`
	FiberGPer1000Kcal float64 `bson:"fiber_g_per_1000_kcal" json:"fiber_g_per_1000_kcal"`
	CarbsPctOfCal     Band    `bson:"carbs_pct_of_cal" json:"carbs_pct_of_cal"`
	ActiveKcalMin     float64 `bson:"active_kcal_min" json:"active_kcal_min"`
	WorkoutKcalMin    float64 `bson:"workout_kcal_min" json:"workout_kcal_min"`
	StepsMin          float64 `bson:"steps_min" json:"steps_min"`
}

// DefaultProfile is the rollout default: an absent profile reads as these
// values, so every reader works before the first update.
func DefaultProfile() Profile {
	return Profile{
		WeightGoalKg:      65,
		ProteinG:          Band{Lo: 104, Hi: 143},
		FatPctOfCal:       Band{Lo: 25, Hi: 35},
		FiberGPer1000Kcal: 14,
		CarbsPctOfCal:     Band{Lo: 45, Hi: 65},
		ActiveKcalMin:     300,
		WorkoutKcalMin:    300,
		StepsMin:          8000,
	}
}

// checkProfileNum rejects NaN/Inf, negatives and values past the cap.
// Zero is allowed: it means "no minimum" for a target, not "unset".
func checkProfileNum(name string, v, cap float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fail("%s must be a finite number, got %v", name, v)
	}
	if v < 0 {
		return fail("%s must be >= 0, got %v", name, v)
	}
	if v > cap {
		return fail("%s must be <= %v, got %v", name, cap, v)
	}
	return nil
}

// checkProfileBand validates both ends and the ordering: a reversed band is
// a typo, not an empty target.
func checkProfileBand(name string, b Band, cap float64) error {
	if err := checkProfileNum(name+".lo", b.Lo, cap); err != nil {
		return err
	}
	if err := checkProfileNum(name+".hi", b.Hi, cap); err != nil {
		return err
	}
	if b.Lo > b.Hi {
		return fail("%s band must have lo <= hi, got lo %v > hi %v", name, b.Lo, b.Hi)
	}
	return nil
}

// ValidateProfile checks a profile before it is stored: every number
// finite and >= 0, every band ordered, percentages inside 0..100, and the
// store's absurdity caps. Errors are *StoreError like every other domain
// failure.
func ValidateProfile(p Profile) error {
	if err := checkProfileNum("weight_goal_kg", p.WeightGoalKg, maxProfileWeightKg); err != nil {
		return err
	}
	if err := checkProfileBand("protein_g", p.ProteinG, float64(maxFoodMacro)); err != nil {
		return err
	}
	if err := checkProfileBand("fat_pct_of_cal", p.FatPctOfCal, maxProfilePct); err != nil {
		return err
	}
	if err := checkProfileNum("fiber_g_per_1000_kcal", p.FiberGPer1000Kcal, float64(maxFoodMacro)); err != nil {
		return err
	}
	if err := checkProfileBand("carbs_pct_of_cal", p.CarbsPctOfCal, maxProfilePct); err != nil {
		return err
	}
	if err := checkProfileNum("active_kcal_min", p.ActiveKcalMin, float64(maxActiveKcal)); err != nil {
		return err
	}
	if err := checkProfileNum("workout_kcal_min", p.WorkoutKcalMin, float64(maxWorkoutKcal)); err != nil {
		return err
	}
	if err := checkProfileNum("steps_min", p.StepsMin, float64(maxSteps)); err != nil {
		return err
	}
	return nil
}

// profileMap renders a Profile as the canonical response map: nested bands
// as bson.M, numbers as-is. Shared by the default read and the stored read
// so the two shapes cannot drift.
func profileMap(p Profile) bson.M {
	return bson.M{
		"weight_goal_kg":        p.WeightGoalKg,
		"protein_g":             bson.M{"lo": p.ProteinG.Lo, "hi": p.ProteinG.Hi},
		"fat_pct_of_cal":        bson.M{"lo": p.FatPctOfCal.Lo, "hi": p.FatPctOfCal.Hi},
		"fiber_g_per_1000_kcal": p.FiberGPer1000Kcal,
		"carbs_pct_of_cal":      bson.M{"lo": p.CarbsPctOfCal.Lo, "hi": p.CarbsPctOfCal.Hi},
		"active_kcal_min":       p.ActiveKcalMin,
		"workout_kcal_min":      p.WorkoutKcalMin,
		"steps_min":             p.StepsMin,
	}
}

// profileDoc is the stored document: the profile fields inline plus the
// write timestamp. _id is the singleton key and never leaves the store.
type profileDoc struct {
	Profile   `bson:",inline"`
	UpdatedAt string `bson:"updated_at"`
}

// loadProfileDoc reads the singleton document. found is false when the
// profile was never stored (not an error: absent means defaults).
func (s *Store) loadProfileDoc(ctx context.Context) (doc profileDoc, found bool, err error) {
	err = s.profile.FindOne(ctx, bson.M{"_id": profileID}).Decode(&doc)
	if err == mongoDrv.ErrNoDocuments {
		return profileDoc{}, false, nil
	}
	if err != nil {
		return profileDoc{}, false, err
	}
	return doc, true, nil
}

// getProfileStruct is the typed profile read used by internal evaluation
// (daily_summary targets): same defaults-when-absent rule as GetProfile,
// without the response map.
func (s *Store) getProfileStruct(ctx context.Context) (Profile, error) {
	doc, found, err := s.loadProfileDoc(ctx)
	if err != nil {
		return Profile{}, err
	}
	if !found {
		return DefaultProfile(), nil
	}
	return doc.Profile, nil
}

// GetProfile reads the singleton profile. An absent document is not an
// error: the rollout defaults come back in the same shape (without
// updated_at), so readers never branch on existence.
func (s *Store) GetProfile(ctx context.Context) (bson.M, error) {
	doc, found, err := s.loadProfileDoc(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return profileMap(DefaultProfile()), nil
	}
	out := profileMap(doc.Profile)
	if doc.UpdatedAt != "" {
		out["updated_at"] = doc.UpdatedAt
	}
	return out, nil
}

// UpdateProfile replaces the singleton profile wholesale (every field,
// never a patch), stamping updated_at as RFC3339 UTC. It validates first,
// so an invalid profile is never stored, and returns the stored map
// including updated_at.
func (s *Store) UpdateProfile(ctx context.Context, p Profile) (bson.M, error) {
	if err := ValidateProfile(p); err != nil {
		return nil, err
	}
	doc := profileMap(p)
	doc["_id"] = profileID
	doc["updated_at"] = time.Now().UTC().Format(time.RFC3339)
	if _, err := s.profile.ReplaceOne(ctx, bson.M{"_id": profileID}, doc,
		options.Replace().SetUpsert(true)); err != nil {
		return nil, err
	}
	return s.GetProfile(ctx)
}
