package timetable

import "testing"

func TestRuleMatchesAndNext(t *testing.T) {
	cases := []struct {
		name   string
		rule   Rule
		anchor string
		day    string
		match  bool
		next   string
	}{
		{
			name: "daily from anchor", rule: Rule{Every: 1, Unit: "days"},
			anchor: "2026-12-19", day: "2026-12-26", match: true, next: "2026-12-26",
		},
		{
			name: "weekly on anchor weekday", rule: Rule{Every: 1, Unit: "weeks"},
			anchor: "2026-12-19", day: "2026-12-20", match: false, next: "2026-12-26",
		},
		{
			name: "selected weekdays", rule: Rule{Days: []string{"mon", "wed", "fri"}},
			anchor: "2026-12-21", day: "2026-12-23", match: true, next: "2026-12-23",
		},
		{
			name: "selected weekdays skip weekend", rule: Rule{Days: []string{"mon", "wed", "fri"}},
			anchor: "2026-12-21", day: "2026-12-26", match: false, next: "2026-12-28",
		},
		{
			name: "month clamp", rule: Rule{Every: 1, Unit: "months"},
			anchor: "2026-01-31", day: "2026-02-28", match: true, next: "2026-02-28",
		},
		{
			name: "every 2 weeks", rule: Rule{Every: 2, Unit: "weeks"},
			anchor: "2026-12-19", day: "2026-12-26", match: false, next: "2027-01-02",
		},
		{
			name: "before anchor", rule: Rule{Every: 1, Unit: "days"},
			anchor: "2026-12-19", day: "2026-12-18", match: false, next: "2026-12-19",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rule.Matches(tc.day, tc.anchor); got != tc.match {
				t.Errorf("Matches(%s, %s) = %v, want %v", tc.day, tc.anchor, got, tc.match)
			}
			got, ok := tc.rule.NextOnOrAfter(tc.anchor, tc.day)
			if !ok || got != tc.next {
				t.Errorf("NextOnOrAfter(%s, %s) = %q %v, want %q", tc.anchor, tc.day, got, ok, tc.next)
			}
		})
	}
}

func TestRuleValidateRejectsCustomAndBadAnchor(t *testing.T) {
	bad := []struct {
		name   string
		rule   Rule
		anchor string
	}{
		{"empty rule", Rule{}, "2026-12-19"},
		{"selected day mismatch", Rule{Days: []string{"sat"}}, "2026-12-20"}, // Sunday
		{"bad anchor", Rule{Every: 1, Unit: "days"}, "2026-02-30"},
		{"bad count", Rule{Every: 0, Unit: "days"}, "2026-12-19"},
		{"bad unit", Rule{Every: 1, Unit: "hours"}, "2026-12-19"},
		{"bad weekday", Rule{Days: []string{"funday"}}, "2026-12-19"},
		{"both modes", Rule{Every: 1, Unit: "days", Days: []string{"sat"}}, "2026-12-19"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.rule.Validate(tc.anchor); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if err := (Rule{Days: []string{"sat"}}).Validate("2026-12-19"); err != nil {
		t.Fatalf("valid Saturday anchor rejected: %v", err)
	}
}
