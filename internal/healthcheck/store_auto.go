package healthcheck

import (
	"context"
	"math"
	"sort"
	"time"

	"agento/internal/validate"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Auto-target resolution (#671): the per-target auto modes derive their
// target from the raw history of the 30 days ending on the requested day.
// Nothing resolved is ever stored -- every read recomputes -- so a food
// correction or a new weight shows up on the next daily_summary.
//
// The curve is deliberately conservative: auto_gains walks from the recent
// baseline toward the observed ceiling with a logarithmic step, so early
// progress is noticeable and later increments shrink, and 30 observations
// reach the ceiling without ever passing it.

// historyDays is the resolution window length: the requested day and the
// 29 calendar days before it.
const historyDays = 30

// foodDayTotals is one day's summed food macros. nil means no row that day
// carried the macro (unknown), never a measured zero.
type foodDayTotals struct {
	Protein *float64
	Fat     *float64
	Fiber   *float64
	Kcal    *float64
}

// dayMeasure is one hc_days row's sync scalars; nil means unmeasured.
type dayMeasure struct {
	Steps      *float64
	ActiveKcal *float64
}

// targetHistory is the 30-day window one auto resolution reads. The zero
// value is the empty history: every resolver falls back to the manual target.
type targetHistory struct {
	food        map[string]foodDayTotals
	weights     []float64
	days        map[string]dayMeasure
	workoutKcal map[string]float64 // daily sums, only days with numeric kcal
}

// historyWindow returns the inclusive window [day-29, day] as day strings.
// YYYY-MM-DD sorts lexically, so the bounds feed $gte/$lte directly. The
// arithmetic is calendar arithmetic in IST, the store's day-bucketing zone.
func historyWindow(day string) (string, string, error) {
	d, err := time.ParseInLocation("2006-01-02", day, IST())
	if err != nil {
		return "", "", fail("invalid day '%s'", day)
	}
	return d.AddDate(0, 0, -(historyDays - 1)).Format("2006-01-02"), day, nil
}

// loadTargetHistory reads the window ending on day from the four history
// collections. Every query is bounded by the window's day range, and the
// caller only reaches it when some target is in an auto mode.
func (s *Store) loadTargetHistory(ctx context.Context, day string) (targetHistory, error) {
	day, err := mustDay(day)
	if err != nil {
		return targetHistory{}, err
	}
	start, end, err := historyWindow(day)
	if err != nil {
		return targetHistory{}, err
	}
	food, err := s.foodHistory(ctx, start, end)
	if err != nil {
		return targetHistory{}, err
	}
	weights, err := s.weightHistory(ctx, start, end)
	if err != nil {
		return targetHistory{}, err
	}
	days, err := s.dayHistory(ctx, start, end)
	if err != nil {
		return targetHistory{}, err
	}
	workoutKcal, err := s.workoutHistory(ctx, start, end)
	if err != nil {
		return targetHistory{}, err
	}
	return targetHistory{food: food, weights: weights, days: days, workoutKcal: workoutKcal}, nil
}

// sumOrNil sums a day's macro values in tenths; nil when no row carried the
// macro, so unknown stays distinct from a measured zero.
func sumOrNil(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	v := sumTenths(vals)
	return &v
}

// foodHistory groups hc_food_log rows by day and sums each macro. A macro is
// present only on days where at least one row carried it, matching foodTotals.
func (s *Store) foodHistory(ctx context.Context, start, end string) (map[string]foodDayTotals, error) {
	out := map[string]foodDayTotals{}
	cur, err := s.food.Find(ctx, bson.M{"day": bson.M{"$gte": start, "$lte": end}},
		options.Find().SetProjection(bson.M{"day": 1, "protein": 1, "fat": 1, "fiber": 1, "kcal": 1}))
	if err != nil {
		return nil, err
	}
	var rows []bson.M
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	raw := map[string]map[string][]float64{}
	for _, r := range rows {
		d, _ := r["day"].(string)
		for _, m := range []string{"protein", "fat", "fiber", "kcal"} {
			v, ok := r[m]
			if !ok {
				continue
			}
			f, err := validate.ToFloat(v)
			if err != nil {
				continue
			}
			if raw[d] == nil {
				raw[d] = map[string][]float64{}
			}
			raw[d][m] = append(raw[d][m], f)
		}
	}
	for d, macros := range raw {
		out[d] = foodDayTotals{
			Protein: sumOrNil(macros["protein"]),
			Fat:     sumOrNil(macros["fat"]),
			Fiber:   sumOrNil(macros["fiber"]),
			Kcal:    sumOrNil(macros["kcal"]),
		}
	}
	return out, nil
}

// weightHistory collects the window's numeric weights. The same plausibility
// bound LogWeight enforces at write time keeps corrupt legacy rows out.
func (s *Store) weightHistory(ctx context.Context, start, end string) ([]float64, error) {
	cur, err := s.weight.Find(ctx, bson.M{"date": bson.M{"$gte": start, "$lte": end}},
		options.Find().SetProjection(bson.M{"kg": 1}))
	if err != nil {
		return nil, err
	}
	var rows []bson.M
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := []float64{}
	for _, r := range rows {
		f, err := validate.ToFloat(r["kg"])
		if err != nil || f <= 0 || f > maxProfileWeightKg {
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// dayHistory collects the window's steps and active-kcal measurements.
// Numeric zeros are kept: a synced zero is a measurement, unlike a missing
// field.
func (s *Store) dayHistory(ctx context.Context, start, end string) (map[string]dayMeasure, error) {
	out := map[string]dayMeasure{}
	cur, err := s.days.Find(ctx, bson.M{"date": bson.M{"$gte": start, "$lte": end}},
		options.Find().SetProjection(bson.M{"date": 1, "steps": 1, "active_kcal": 1}))
	if err != nil {
		return nil, err
	}
	var rows []bson.M
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		d, _ := r["date"].(string)
		var dm dayMeasure
		if v, ok := r["steps"]; ok {
			if f, err := validate.ToFloat(v); err == nil {
				dm.Steps = &f
			}
		}
		if v, ok := r["active_kcal"]; ok {
			if f, err := validate.ToFloat(v); err == nil {
				dm.ActiveKcal = &f
			}
		}
		if dm.Steps != nil || dm.ActiveKcal != nil {
			out[d] = dm
		}
	}
	return out, nil
}

// workoutHistory groups the window's workouts by day and sums numeric kcal.
// A day is absent when no workout carried kcal (unknown, never zero), and two
// workouts on one day add up -- the same rule as maxWorkoutDayKcal.
func (s *Store) workoutHistory(ctx context.Context, start, end string) (map[string]float64, error) {
	cur, err := s.workouts.Find(ctx,
		bson.M{"day": bson.M{"$gte": start, "$lte": end}, "kcal": bson.M{"$type": "number", "$gte": 0}},
		options.Find().SetProjection(bson.M{"day": 1, "kcal": 1}))
	if err != nil {
		return nil, err
	}
	var rows []bson.M
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	raw := map[string][]float64{}
	for _, r := range rows {
		d, _ := r["day"].(string)
		if f, err := validate.ToFloat(r["kcal"]); err == nil {
			raw[d] = append(raw[d], f)
		}
	}
	out := map[string]float64{}
	for d, vals := range raw {
		out[d] = sumTenths(vals)
	}
	return out, nil
}

// logGainTarget is the auto_gains curve from base toward ceiling: no
// observations or no headroom keeps base; otherwise progress grows like
// ln(1+n)/ln(31), capped at 1. Increments shrink as observations pile up and
// 30 observations reach the ceiling exactly -- never past it.
func logGainTarget(base, ceiling float64, observations int) float64 {
	if observations <= 0 || ceiling <= base {
		return base
	}
	progress := math.Log1p(float64(observations)) / math.Log1p(float64(historyDays))
	if progress > 1 {
		progress = 1
	}
	return base + (ceiling-base)*progress
}

// median returns the middle value: the element for odd lengths, the mean of
// the two middle elements for even ones, 0 for none. The input is not
// reordered.
func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// meanOf is the arithmetic mean; 0 for none.
func meanOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

// maxOf is the largest value; 0 for none.
func maxOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	m := values[0]
	for _, v := range values[1:] {
		if v > m {
			m = v
		}
	}
	return m
}

// targetMode normalizes one target's mode for both behavior and output:
// empty (legacy) and unknown values read as manual. Validation rejects typos
// on the write path; this keeps direct callers safe and always reports one of
// the three documented labels.
func targetMode(s string) string {
	if validMode(s) {
		return s
	}
	return ModeManual
}

// targetHistoryArg picks the optional history: pre-history callers pass none
// and get the empty history (manual resolutions), evaluation passes the
// loaded window.
func targetHistoryArg(history []targetHistory) targetHistory {
	if len(history) == 0 {
		return targetHistory{}
	}
	return history[0]
}

// proteinResolved is the day's protein band. Manual keeps the profile band;
// auto derives it from the window's daily protein totals: a ±12% band around
// the mean, or around the log-gain curve toward the best day in gains mode.
func proteinResolved(p Profile, hist targetHistory) (float64, float64) {
	mode := targetMode(p.Modes.Protein)
	if mode == ModeManual {
		return p.ProteinG.Lo, p.ProteinG.Hi
	}
	values := []float64{}
	for _, t := range hist.food {
		if t.Protein != nil {
			values = append(values, *t.Protein)
		}
	}
	if len(values) == 0 {
		return p.ProteinG.Lo, p.ProteinG.Hi
	}
	center := meanOf(values)
	if mode == ModeAutoGains {
		center = logGainTarget(center, maxOf(values), len(values))
	}
	return round1(center * 0.88), round1(center * 1.12)
}

// fatResolved is the day's fat share band (percent of calories). Auto uses
// days with both fat and a positive calorie total; the band is ±3 points
// around the mean, or the gains curve toward the highest observed share.
func fatResolved(p Profile, hist targetHistory) (float64, float64) {
	mode := targetMode(p.Modes.Fat)
	if mode == ModeManual {
		return p.FatPctOfCal.Lo, p.FatPctOfCal.Hi
	}
	shares := []float64{}
	for _, t := range hist.food {
		if t.Fat == nil || t.Kcal == nil || *t.Kcal <= 0 {
			continue
		}
		shares = append(shares, *t.Fat*9 / *t.Kcal * 100)
	}
	if len(shares) == 0 {
		return p.FatPctOfCal.Lo, p.FatPctOfCal.Hi
	}
	center := meanOf(shares)
	if mode == ModeAutoGains {
		center = logGainTarget(center, maxOf(shares), len(shares))
	}
	lo := math.Max(0, round1(center-3))
	hi := math.Min(100, round1(center+3))
	if lo > hi {
		lo = hi
	}
	return lo, hi
}

// fiberResolved is the fiber rate (grams per 1000 kcal). Auto aggregates the
// window: the rate is total fiber over total calories, moving up the gains
// curve toward the best single day's rate.
func fiberResolved(p Profile, hist targetHistory) float64 {
	mode := targetMode(p.Modes.Fiber)
	if mode == ModeManual {
		return p.FiberGPer1000Kcal
	}
	var sumFiber, sumKcal float64
	rates := []float64{}
	for _, t := range hist.food {
		if t.Fiber == nil || t.Kcal == nil || *t.Kcal <= 0 {
			continue
		}
		sumFiber += *t.Fiber
		sumKcal += *t.Kcal
		rates = append(rates, *t.Fiber / *t.Kcal * 1000)
	}
	if len(rates) == 0 {
		return p.FiberGPer1000Kcal
	}
	rate := sumFiber / sumKcal * 1000
	if mode == ModeAutoGains {
		rate = logGainTarget(rate, maxOf(rates), len(rates))
	}
	return round1(rate)
}

// weightResolved is the weight target. Auto takes the median of the window's
// weights (gains: toward the highest weight); manual keeps the goal.
func weightResolved(p Profile, hist targetHistory) float64 {
	mode := targetMode(p.Modes.Weight)
	if mode == ModeManual || len(hist.weights) == 0 {
		return p.WeightGoalKg
	}
	target := median(hist.weights)
	if mode == ModeAutoGains {
		target = logGainTarget(target, maxOf(hist.weights), len(hist.weights))
	}
	return round1(target)
}

// activityResolved is a minimum-style target threshold. The configured min is
// an unconditional floor: the auto baseline is max(min, median of the window's
// daily values). Gains moves from that baseline toward the all-time personal
// record and never pushes past it while the baseline is at or below the
// record; when the floor (or the median) is above the record, the floor/base
// wins and the resolved target may exceed it. The record stays the all-time
// best observed day -- an informational ceiling on the curve, not on the
// floor. Manual keeps the configured minimum exactly.
func activityResolved(mode string, min float64, values []float64, pr *float64) float64 {
	mode = targetMode(mode)
	if mode == ModeManual {
		return min
	}
	base := min
	if len(values) > 0 {
		base = math.Max(min, median(values))
	}
	if mode == ModeAutoGains && pr != nil && *pr > base {
		base = logGainTarget(base, *pr, len(values))
	}
	return round1(base)
}

// numPtr reads a measurement as an optional number (nil when unknown), for
// the personal record passed to activityResolved.
func numPtr(v any) *float64 {
	f, ok := targetNum(v)
	if !ok {
		return nil
	}
	return &f
}

// stepsValues is the window's measured step counts.
func stepsValues(hist targetHistory) []float64 {
	out := []float64{}
	for _, d := range hist.days {
		if d.Steps != nil {
			out = append(out, *d.Steps)
		}
	}
	return out
}

// activeKcalValues is the window's measured active calories.
func activeKcalValues(hist targetHistory) []float64 {
	out := []float64{}
	for _, d := range hist.days {
		if d.ActiveKcal != nil {
			out = append(out, *d.ActiveKcal)
		}
	}
	return out
}

// workoutKcalValues is the window's daily workout-kcal sums.
func workoutKcalValues(hist targetHistory) []float64 {
	out := []float64{}
	for _, v := range hist.workoutKcal {
		out = append(out, v)
	}
	return out
}
