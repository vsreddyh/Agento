// Package timetable owns the fixed schedule for recurring work (#709), split
// from the tasks collection so no task operation can change when a Timetable
// entry next materializes.
//
// A Timetable entry holds the task content, a structured repeat rule and an
// anchor date. Tasks materialized from it are independent snapshots stamped
// with their source entry and scheduled date; the materialization ledger makes
// each (entry, scheduled date) pair once-only regardless of what happens to
// the task afterwards.
package timetable

import (
	"time"

	"agento/internal/tasks"
)

// maxSteps bounds the occurrence walk so a hostile or corrupt stored rule
// cannot spin a midnight run. 20000 day steps covers ~55 years.
const maxSteps = 20000

// Rule is the structured recurrence a Timetable entry can carry. Free-form
// custom conditions are deliberately absent: the midnight job must be able to
// decide whether an arbitrary IST date matches.
type Rule struct {
	Every int
	Unit  string
	Days  []string
}

// ErrInvalidRule reports a rule the materializer cannot evaluate.
type ErrInvalidRule string

func (e ErrInvalidRule) Error() string { return string(e) }

// Repeat converts the rule to the shared tasks.Repeat validator.
func (r Rule) Repeat() tasks.Repeat {
	return tasks.Repeat{Every: r.Every, Unit: r.Unit, Days: r.Days}.Normalize()
}

// Validate accepts only structured, computable rules with a valid anchor:
// interval (every N days/weeks/months/years) or selected weekdays (weekly).
// For selected weekdays the anchor must itself fall on one of them, so the
// anchor is the first occurrence rather than a date that never matches.
func (r Rule) Validate(anchor string) error {
	rep := r.Repeat()
	if rep.Custom || rep.Text != "" {
		return ErrInvalidRule("custom repeat rules cannot be scheduled in the Timetable")
	}
	if !rep.IsStructured() {
		return ErrInvalidRule("a timetable entry needs a repeat rule (repeat_every/repeat_unit or repeat_days)")
	}
	if err := rep.Validate(); err != nil {
		return ErrInvalidRule(err.Error())
	}
	a, ok := parseDay(anchor)
	if !ok {
		return ErrInvalidRule("start_date must be YYYY-MM-DD")
	}
	if len(rep.Days) > 0 {
		wd := tasks.RepeatDays()[int(a.Weekday()+6)%7]
		for _, d := range rep.Days {
			if d == wd {
				return nil
			}
		}
		return ErrInvalidRule("start_date must be one of the selected days (" + joinDays(rep.Days) + ")")
	}
	return nil
}

func joinDays(days []string) string {
	out := ""
	for i, d := range days {
		if i > 0 {
			out += ", "
		}
		out += tasks.DayLabel(d)
	}
	return out
}

func parseDay(s string) (time.Time, bool) {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, false
	}
	return d, true
}

func containsDay(days []string, want string) bool {
	for _, d := range days {
		if d == want {
			return true
		}
	}
	return false
}

// nextOccurrence returns the first matching date on or after from, anchored at
// anchor. It never walks backwards and never returns a date before anchor.
func nextOccurrence(rep tasks.Repeat, anchor, from time.Time) (time.Time, bool) {
	rep = rep.Normalize()
	cur := anchor
	if from.After(cur) {
		cur = from
	}
	if len(rep.Days) > 0 {
		for i := 0; i < 7; i++ {
			wd := tasks.RepeatDays()[int(cur.Weekday()+6)%7]
			if containsDay(rep.Days, wd) {
				return cur, true
			}
			cur = cur.AddDate(0, 0, 1)
		}
		return time.Time{}, false
	}
	if rep.Every <= 0 || rep.Unit == "" {
		return time.Time{}, false
	}
	occ := anchor
	for i := 0; i < maxSteps; i++ {
		if !occ.Before(cur) {
			return occ, true
		}
		next := tasks.AdvanceDate(occ, rep.Every, rep.Unit)
		if !next.After(occ) {
			return time.Time{}, false
		}
		occ = next
	}
	return time.Time{}, false
}

// Matches reports whether day is an occurrence of the rule anchored at anchor.
// Invalid dates and days before anchor never match.
func (r Rule) Matches(day, anchor string) bool {
	d, ok := parseDay(day)
	if !ok {
		return false
	}
	a, ok := parseDay(anchor)
	if !ok || d.Before(a) {
		return false
	}
	got, ok := nextOccurrence(r.Repeat(), a, d)
	return ok && got.Equal(d)
}

// NextOnOrAfter returns the first ISO date on or after from when the rule
// anchored at anchor materializes a task.
func (r Rule) NextOnOrAfter(anchor, from string) (string, bool) {
	a, ok := parseDay(anchor)
	if !ok {
		return "", false
	}
	f := a
	if from != "" {
		if parsed, ok := parseDay(from); ok && parsed.After(f) {
			f = parsed
		}
	}
	got, ok := nextOccurrence(r.Repeat(), a, f)
	if !ok {
		return "", false
	}
	return got.Format("2006-01-02"), true
}
