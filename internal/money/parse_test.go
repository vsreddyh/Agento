package money

import (
	"strings"
	"testing"
	"time"
)

// istDayOffset is a calendar day relative to the operator's today. Tests use
// it instead of literal dates so they never go stale; +2 stays in the future
// even if IST midnight ticks between computing it and checking it.
func istDayOffset(days int) string {
	return time.Now().In(IST).AddDate(0, 0, days).Format("2006-01-02")
}

// CheckWriteDay is a plain string comparison against TodayIST (CheckDay owns
// calendar validity), so the cases pin the boundary relative to today: today
// and every past day pass, anything after today fails naming the day and the
// operator's today.
func TestCheckWriteDay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		day     string
		wantErr bool
	}{
		{"today allowed", TodayIST(), false},
		{"padded today allowed", "  " + TodayIST() + " ", false},
		{"yesterday allowed", istDayOffset(-1), false},
		{"far past allowed", "2000-01-01", false},
		{"future rejected", istDayOffset(2), true},
		{"far future rejected", "9999-12-31", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckWriteDay(tc.day)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("CheckWriteDay(%q) = %v, want nil", tc.day, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckWriteDay(%q) was accepted; expected the future-date rejection", tc.day)
			}
			msg := err.Error()
			day := strings.TrimSpace(tc.day)
			if !strings.Contains(msg, day) {
				t.Errorf("error %q does not name the offending day %q", msg, day)
			}
			if !strings.Contains(msg, "in the future") || !strings.Contains(msg, "IST") {
				t.Errorf("error %q does not explain the IST future boundary", msg)
			}
		})
	}
}
