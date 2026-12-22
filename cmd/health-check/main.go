// Command health-check is the food + weight + sleep + workout + profile MCP
// server. Storage: MongoDB (hc_food_log, hc_weight, hc_days, hc_sleep,
// hc_workouts, hc_profile — all permanent, no prune, no TTL). Runs over
// stdio for MCP clients.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"agento/internal/healthcheck"
	"agento/internal/mcpschema"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var store *healthcheck.Store

func fail(err error) (*mcp.CallToolResult, map[string]any, error) {
	return nil, map[string]any{"ok": false, "error": err.Error()}, nil
}

func result(out map[string]any) (*mcp.CallToolResult, map[string]any, error) {
	b, _ := json.Marshal(out)
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(b)}},
		StructuredContent: out,
	}, out, nil
}

// Input types are named so schema_test.go pins the published contract from
// the same types AddTool publishes. Required = the store rejects the call
// without it (omitempty is the only switch); everything else is optional.
//
// Enums: the SDK infers plain strings, so sort_by/sort get real JSON-schema
// enums via mcpschema.EnumSchema (inferred base + enum patch, one source).
// Unknown values throw on both layers — schema first, then the store's
// fail() naming the allowed set.
func enumSchema(in any, enums map[string][]string) *jsonschema.Schema {
	return mcpschema.EnumSchema(in, enums)
}

var sortEnum = []string{"asc", "desc"}

type logFoodInput struct {
	What     string   `json:"what"`
	Qty      string   `json:"qty,omitempty"`
	Kcal     *float64 `json:"kcal,omitempty"`
	Protein  *float64 `json:"protein,omitempty"`
	Carbs    *float64 `json:"carbs,omitempty"`
	Fat      *float64 `json:"fat,omitempty"`
	Fiber    *float64 `json:"fiber,omitempty"`
	Note     string   `json:"note,omitempty"`
	Datetime string   `json:"datetime,omitempty"`
}

type foodIDInput struct {
	ID string `json:"id"`
}

type listFoodInput struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	SortBy string `json:"sort_by,omitempty"`
	Sort   string `json:"sort,omitempty"`
	What   string `json:"what,omitempty"`
}

type correctFoodInput struct {
	ID          string   `json:"id"`
	What        *string  `json:"what,omitempty"`
	Qty         *string  `json:"qty,omitempty"`
	Kcal        *float64 `json:"kcal,omitempty"`
	Protein     *float64 `json:"protein,omitempty"`
	Carbs       *float64 `json:"carbs,omitempty"`
	Fat         *float64 `json:"fat,omitempty"`
	Fiber       *float64 `json:"fiber,omitempty"`
	Note        *string  `json:"note,omitempty"`
	ClearMacros []string `json:"clear_macros,omitempty"`
	Datetime    *string  `json:"datetime,omitempty"`
}

type deleteFoodInput struct {
	ID     string `json:"id"`
	DryRun *bool  `json:"dry_run,omitempty"`
}

type logWeightInput struct {
	Kg   float64 `json:"kg"`
	Date string  `json:"date,omitempty"`
}

type listWeightInput struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	SortBy string `json:"sort_by,omitempty"`
	Sort   string `json:"sort,omitempty"`
}

type deleteWeightInput struct {
	Date   string `json:"date"`
	DryRun *bool  `json:"dry_run,omitempty"`
}

type logSleepInput struct {
	Hours float64 `json:"hours"`
	Date  string  `json:"date,omitempty"`
}

type listSleepInput struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	SortBy string `json:"sort_by,omitempty"`
	Sort   string `json:"sort,omitempty"`
}

type correctSleepInput struct {
	ID      string   `json:"id"`
	Minutes *int     `json:"minutes,omitempty"`
	Hours   *float64 `json:"hours,omitempty"`
}

type deleteSleepInput struct {
	ID     string `json:"id"`
	DryRun *bool  `json:"dry_run,omitempty"`
}

type logWorkoutInput struct {
	Type    string   `json:"type,omitempty"`
	Minutes float64  `json:"minutes"`
	Kcal    *float64 `json:"kcal,omitempty"`
	Date    string   `json:"date,omitempty"`
}

type listWorkoutsInput struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	SortBy string `json:"sort_by,omitempty"`
	Sort   string `json:"sort,omitempty"`
	Type   string `json:"type,omitempty"`
}

type workoutIDInput struct {
	ID string `json:"id"`
}

type correctWorkoutInput struct {
	ID        string   `json:"id"`
	Type      *string  `json:"type,omitempty"`
	Minutes   *float64 `json:"minutes,omitempty"`
	Kcal      *float64 `json:"kcal,omitempty"`
	ClearKcal *bool    `json:"clear_kcal,omitempty"`
}

type deleteWorkoutInput struct {
	ID     string `json:"id"`
	DryRun *bool  `json:"dry_run,omitempty"`
}

type dailySummaryInput struct {
	Date string `json:"date,omitempty"`
}

// profileBandInput is one inclusive target range. Both ends are required:
// a band is lo..hi, never half a range.
type profileBandInput struct {
	Lo float64 `json:"lo"`
	Hi float64 `json:"hi"`
}

// profileModesInput is one mode per target. Every field is required when the
// object is present: a partial modes map would silently mix a chosen mode
// with defaults for the rest. Values are manual|auto_maintain|auto_gains.
type profileModesInput struct {
	Weight      string `json:"weight"`
	Protein     string `json:"protein"`
	Fat         string `json:"fat"`
	Fiber       string `json:"fiber"`
	ActiveKcal  string `json:"active_kcal"`
	WorkoutKcal string `json:"workout_kcal"`
	Steps       string `json:"steps"`
}

// profileInput is the full singleton health profile. Every field except
// modes is required because update_health_profile replaces the whole
// document: an omitted field must be a schema error, never a silently
// defaulted value. modes is optional so legacy payloads (written before
// modes existed) keep working; an omitted modes means all-manual.
type profileInput struct {
	WeightGoalKg      float64            `json:"weight_goal_kg"`
	ProteinG          profileBandInput   `json:"protein_g"`
	FatPctOfCal       profileBandInput   `json:"fat_pct_of_cal"`
	FiberGPer1000Kcal float64            `json:"fiber_g_per_1000_kcal"`
	CarbsPctOfCal     profileBandInput   `json:"carbs_pct_of_cal"`
	ActiveKcalMin     float64            `json:"active_kcal_min"`
	WorkoutKcalMin    float64            `json:"workout_kcal_min"`
	StepsMin          float64            `json:"steps_min"`
	Modes             *profileModesInput `json:"modes,omitempty"`
}

// getHealthProfileInput is empty on purpose: the tool takes no arguments,
// and naming it keeps the schema test able to assert that it stays empty.
type getHealthProfileInput struct{}

// validateProfileModesInput rejects a modes object with a missing value. The
// fields are plain strings, so an absent key and an explicit "" are the same
// value; without this check the store's NormalizeModes would read "" as
// manual and silently store a mode the caller never sent (the REST endpoint
// rejects the same payload with 422 missing modes.<key>). Unknown non-empty
// values are left to the store's ValidateProfile, which is where "auto" is
// rejected. nil modes is fine: it means the legacy all-manual payload.
func validateProfileModesInput(m *profileModesInput) error {
	if m == nil {
		return nil
	}
	for _, v := range []struct {
		name string
		val  string
	}{
		{"weight", m.Weight},
		{"protein", m.Protein},
		{"fat", m.Fat},
		{"fiber", m.Fiber},
		{"active_kcal", m.ActiveKcal},
		{"workout_kcal", m.WorkoutKcal},
		{"steps", m.Steps},
	} {
		if strings.TrimSpace(v.val) == "" {
			return fmt.Errorf("modes.%s is required (manual|auto_maintain|auto_gains)", v.name)
		}
	}
	return nil
}

func dayOf(date string) string {
	// Trimmed: whitespace-only counts as absent (today), like every other
	// optional date in this PR — never a "bad date ''" rejection.
	if strings.TrimSpace(date) == "" {
		return time.Now().In(healthcheck.IST()).Format("2006-01-02")
	}
	return date
}

func dryRun(in *bool) bool {
	return in == nil || *in
}

func main() {
	var err error
	store, err = healthcheck.FromEnv()
	if err != nil {
		log.Fatalf("health-check: %v", err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "health-check", Version: "2.0.0"}, nil)

	mcp.AddTool(s, &mcp.Tool{Name: "log_food",
		Description: "Log one flat food entry: what eaten, free-text qty, optional estimated macros + note (what/qty/note trimmed; whitespace-only what fails like empty, whitespace-only qty/note means absent). Macros absent mean unknown, never zero; implausible values fail (kcal>100000, others>10000). datetime is RFC3339 (naive read as UTC); omitted or blank/whitespace-only means now."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logFoodInput) (*mcp.CallToolResult, map[string]any, error) {
			dt := time.Now().UTC()
			if strings.TrimSpace(in.Datetime) != "" {
				t, ok := healthcheck.ParseSyncTime(in.Datetime)
				if !ok {
					return fail(fmt.Errorf("bad datetime '%s' — use RFC3339 (naive read as UTC)", in.Datetime))
				}
				dt = t
			}
			macros := map[string]float64{}
			for k, v := range map[string]*float64{"kcal": in.Kcal, "protein": in.Protein, "carbs": in.Carbs, "fat": in.Fat, "fiber": in.Fiber} {
				if v != nil {
					macros[k] = *v
				}
			}
			day := dt.In(mustIST()).Format("2006-01-02")
			row, err := store.LogFood(ctx, day, dt, in.What, in.Qty, macros, in.Note)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "food": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "get_food",
		Description: "Fetch one food entry by id (trimmed — a padded hex works). Unknown ids fail."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in foodIDInput) (*mcp.CallToolResult, map[string]any, error) {
			row, err := store.GetFood(ctx, in.ID)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "food": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_food",
		Description: "List food entries between start/end dates (YYYY-MM-DD inclusive), capped at 500 rows (total echoed; truncated means narrow the dates). Sort_by names the field (datetime|kcal, default datetime), sort the direction; rows without the sort field sort first in asc and last in desc (unknown, not zero). Omit a field to default it over MCP — the published schema enum is exact, so a blank string is rejected before the handler; blank/whitespace-only means the defaults for direct store callers, and the applied pair is echoed. sort_by is case-sensitive, sort case-insensitive for direct store callers (over MCP the schema enum is exact — always send lowercase asc/desc). What is exact match on the trimmed lowercased entry text (blank/whitespace-only means absent, unfiltered). No match returns the empty page; reversed bounds are rejected, not silently empty.",
		InputSchema: enumSchema(listFoodInput{},
			map[string][]string{"sort_by": healthcheck.FoodSortFields, "sort": sortEnum})},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listFoodInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front so whitespace-only means absent (the
			// default), like the money/cookbook lists.
			sortBy := strings.TrimSpace(in.SortBy)
			sort := strings.TrimSpace(in.Sort)
			rows, total, err := store.ListFood(ctx, in.Start, in.End, sortBy, sort, in.What)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "count": len(rows), "total": total,
				"truncated": int64(len(rows)) < total, "foods": rows,
				"sort_by": orDefault(sortBy, healthcheck.FoodSortFields[0]), "sort": orDefault(normDir(sort), "asc")})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "correct_food",
		Description: "Patch one food entry by trimmed id: supplied fields replace, omitted keep; an empty or whitespace-only string clears qty/note (whitespace-only what fails like empty); clear_macros names macros to remove (JSON null and omitted both decode absent, so null cannot clear; setting and clearing the same macro in one call fails). datetime is RFC3339 (naive read as UTC; whitespace-only counts as absent — no change, like omitted). Ask-gated like edit_transaction."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in correctFoodInput) (*mcp.CallToolResult, map[string]any, error) {
			macros := map[string]*float64{}
			for k, v := range map[string]*float64{"kcal": in.Kcal, "protein": in.Protein, "carbs": in.Carbs, "fat": in.Fat, "fiber": in.Fiber} {
				if v != nil {
					macros[k] = v
				}
			}
			var dt *time.Time
			// Whitespace-only counts as absent (no change), like the log
			// path's now-default — never a "bad datetime" rejection.
			if in.Datetime != nil && strings.TrimSpace(*in.Datetime) != "" {
				t, ok := healthcheck.ParseSyncTime(*in.Datetime)
				if !ok {
					return fail(fmt.Errorf("bad datetime '%s' — use RFC3339 (naive read as UTC)", *in.Datetime))
				}
				dt = &t
			}
			row, err := store.CorrectFood(ctx, in.ID, in.What, in.Qty, in.Note, macros, in.ClearMacros, dt)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "food": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "delete_food",
		Description: "Hard-delete one food entry by trimmed id. Unknown ids fail, even on dry-run (unlike cookbook deletes / delete_weight). Dry-runs by default: reports the row, deletes nothing unless dry_run=false. Permanent, no restore."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteFoodInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.DeleteFood(ctx, in.ID, dryRun(in.DryRun))
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			out["dry_run"] = dryRun(in.DryRun)
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "log_weight",
		Description: "Log body weight in kg (0 < kg <= 500; upserts one row per date). Omitted or blank/whitespace-only date means today. Re-logging is the correction."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logWeightInput) (*mcp.CallToolResult, map[string]any, error) {
			w, err := store.LogWeight(ctx, dayOf(in.Date), in.Kg)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "weight": w})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_weight",
		Description: "List weights between start/end dates (YYYY-MM-DD inclusive), capped at 500 rows (total echoed; truncated means narrow the dates). sort_by names the field (date|kg, default date), sort the direction (asc|desc, default asc). Omit a field to default it over MCP — the published schema enum is exact, so a blank string is rejected before the handler; blank/whitespace-only means the defaults for direct store callers, and the applied pair is echoed. sort_by is case-sensitive, sort case-insensitive for direct store callers (over MCP the schema enum is exact — always send lowercase asc/desc). No match returns the empty page; reversed bounds are rejected, not silently empty.",
		InputSchema: enumSchema(listWeightInput{},
			map[string][]string{"sort_by": healthcheck.WeightSortFields, "sort": sortEnum})},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listWeightInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front so whitespace-only means absent (the
			// default), like the money/cookbook lists.
			sortBy := strings.TrimSpace(in.SortBy)
			sort := strings.TrimSpace(in.Sort)
			rows, total, err := store.ListWeight(ctx, in.Start, in.End, sortBy, sort)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "count": len(rows), "total": total,
				"truncated": int64(len(rows)) < total, "weights": rows,
				"sort_by": orDefault(sortBy, healthcheck.WeightSortFields[0]), "sort": orDefault(normDir(sort), "asc")})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "delete_weight",
		Description: "Hard-delete one date's weight row. A valid date with no row returns deleted:0 (empty, not an error — unlike id-keyed deletes); dry-run returns would_delete:0 with no weight key in that case. The date is required: unlike the log tools (blank/whitespace-only means today), a blank or whitespace-only date is rejected, not read as today. Dry-runs by default."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteWeightInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.DeleteWeight(ctx, in.Date, dryRun(in.DryRun))
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			out["dry_run"] = dryRun(in.DryRun)
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "log_sleep",
		Description: "Log a manual sleep in hours (0 < hours <= 24, no start time — sync sessions carry starts). Date = morning of wake-up; omitted or blank/whitespace-only means today."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logSleepInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.LogSleep(ctx, dayOf(in.Date), in.Hours)
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_sleep",
		Description: "List per-day sleep (derived hours + full sessions) between start/end dates, capped at 500 day-docs (total echoed; a returned day always carries all sessions; value sorts apply within the page). sort_by names the field (day|sleep_hours, default day), sort the direction (asc|desc, default asc). Omit a field to default it over MCP — the published schema enum is exact, so a blank string is rejected before the handler; blank/whitespace-only means the defaults for direct store callers, and the applied pair is echoed. sort_by is case-sensitive, sort case-insensitive for direct store callers (over MCP the schema enum is exact — always send lowercase asc/desc). No match returns the empty page; reversed bounds are rejected, not silently empty.",
		InputSchema: enumSchema(listSleepInput{},
			map[string][]string{"sort_by": healthcheck.SleepSortFields, "sort": sortEnum})},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listSleepInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front so whitespace-only means absent (the
			// default), like the money/cookbook lists.
			sortBy := strings.TrimSpace(in.SortBy)
			sort := strings.TrimSpace(in.Sort)
			rows, total, err := store.ListSleep(ctx, in.Start, in.End, sortBy, sort)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "count": len(rows), "total": total,
				"truncated": int64(len(rows)) < total, "days": rows,
				"sort_by": orDefault(sortBy, healthcheck.SleepSortFields[0]), "sort": orDefault(normDir(sort), "asc")})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "correct_sleep",
		Description: "Patch one sleep session by trimmed id: minutes or hours (one of the two — both-set fails), max 1440 minutes / 24 hours. Ask-gated."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in correctSleepInput) (*mcp.CallToolResult, map[string]any, error) {
			if in.Minutes != nil && in.Hours != nil {
				return fail(fmt.Errorf("correct_sleep takes minutes or hours, not both"))
			}
			minutes := 0
			if in.Minutes != nil {
				minutes = *in.Minutes
			} else if in.Hours != nil {
				minutes = int(*in.Hours*60 + 0.5)
			} else {
				return fail(fmt.Errorf("correct_sleep needs minutes or hours"))
			}
			row, err := store.CorrectSleep(ctx, in.ID, minutes)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "sleep": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "delete_sleep",
		Description: "Hard-delete one sleep session by trimmed entry id. Unknown ids fail, even on dry-run (unlike cookbook deletes / delete_weight). Dry-runs by default."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteSleepInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.DeleteSleep(ctx, in.ID, dryRun(in.DryRun))
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			out["dry_run"] = dryRun(in.DryRun)
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "log_workout",
		Description: "Log one manual workout (type free text, lowercased on write, max 60 chars, empty or whitespace-only becomes other; whole minutes, max 1440; kcal optional, absent means unknown never 0, max 100000; omitted or blank/whitespace-only date means today). Sync workouts arrive deduplicated through the same store."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in logWorkoutInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.LogWorkout(ctx, dayOf(in.Date), in.Type, in.Minutes, in.Kcal)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "workout": out})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "list_workouts",
		Description: "List per-day workouts between start/end dates, capped at 500 day-docs (total echoed; a returned day always carries all workouts; value sorts apply within the page). Sort_by names the field (day|minutes|kcal, default day), sort the direction; days without the sort field sort first in asc and last in desc (unknown, not zero). Omit a field to default it over MCP — the published schema enum is exact, so a blank string is rejected before the handler; blank/whitespace-only means the defaults for direct store callers, and the applied pair is echoed. sort_by is case-sensitive, sort case-insensitive for direct store callers (over MCP the schema enum is exact — always send lowercase asc/desc). Type is exact match on the trimmed lowered type (max 60 chars, blank/whitespace-only means no filter). No match returns the empty page; reversed bounds are rejected, not silently empty.",
		InputSchema: enumSchema(listWorkoutsInput{},
			map[string][]string{"sort_by": healthcheck.WorkoutSortFields, "sort": sortEnum})},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listWorkoutsInput) (*mcp.CallToolResult, map[string]any, error) {
			// Trimmed up front so whitespace-only means absent (the
			// default), like the money/cookbook lists.
			sortBy := strings.TrimSpace(in.SortBy)
			sort := strings.TrimSpace(in.Sort)
			rows, total, err := store.ListWorkouts(ctx, in.Start, in.End, sortBy, sort, in.Type)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "count": len(rows), "total": total,
				"truncated": int64(len(rows)) < total, "days": rows,
				"sort_by": orDefault(sortBy, healthcheck.WorkoutSortFields[0]), "sort": orDefault(normDir(sort), "asc")})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "correct_workout",
		Description: "Patch one workout by trimmed entry id: supplied fields replace, omitted keep; type capped at 60 chars and cannot be cleared to empty (whitespace-only fails like empty); minutes must be whole, max 1440; kcal max 100000, clear with clear_kcal:true (setting both fails). Ask-gated."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in correctWorkoutInput) (*mcp.CallToolResult, map[string]any, error) {
			row, err := store.CorrectWorkout(ctx, in.ID, in.Type, in.Minutes, in.Kcal, in.ClearKcal != nil && *in.ClearKcal)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "workout": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "delete_workout",
		Description: "Hard-delete one workout by trimmed entry id. Unknown ids fail, even on dry-run (unlike cookbook deletes / delete_weight). Dry-runs by default."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteWorkoutInput) (*mcp.CallToolResult, map[string]any, error) {
			out, err := store.DeleteWorkout(ctx, in.ID, dryRun(in.DryRun))
			if err != nil {
				return fail(err)
			}
			out["ok"] = true
			out["dry_run"] = dryRun(in.DryRun)
			return result(out)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "daily_summary",
		Description: "Daily recap: food-derived cal-in totals with per-macro counts (a partial-macro day reads as a lower bound), workout_kcal + active_kcal as separate cal-out lines (no single net), weight, sleep, steps. Missing data reads as null on every scalar — never a measured zero. Omitted or blank/whitespace-only date means today."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in dailySummaryInput) (*mcp.CallToolResult, map[string]any, error) {
			sum, err := store.DailySummary(ctx, dayOf(in.Date))
			if err != nil {
				return fail(err)
			}
			sum["ok"] = true
			return result(sum)
		})

	mcp.AddTool(s, &mcp.Tool{Name: "get_health_profile",
		Description: "Returns the server-side singleton health profile (goals, target bands, minimums and per-target modes) shared by the app and the agent. An absent profile returns the rollout defaults in the same shape, so readers never branch on existence. Fields: weight_goal_kg, protein_g{lo,hi}, fat_pct_of_cal{lo,hi}, fiber_g_per_1000_kcal, carbs_pct_of_cal{lo,hi}, active_kcal_min, workout_kcal_min, steps_min, modes{weight,protein,fat,fiber,active_kcal,workout_kcal,steps} (always all seven, manual|auto_maintain|auto_gains; manual keeps the configured target, the auto modes let the server resolve it from 30-day history) — plus updated_at once the profile has been written."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ getHealthProfileInput) (*mcp.CallToolResult, map[string]any, error) {
			row, err := store.GetProfile(ctx)
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "profile": row})
		})

	mcp.AddTool(s, &mcp.Tool{Name: "update_health_profile",
		Description: "FULL REPLACEMENT of the singleton health profile shared by the app and the agent: every field is required except modes, there is no partial patch (read with get_health_profile, change, send the whole profile back). modes is optional: omitted (legacy payloads) defaults every target to manual; when present all seven keys are required and each is manual|auto_maintain|auto_gains (plain \"auto\" is rejected) — modes control how the server resolves targets from 30-day history. Validation: every number finite and >= 0, each band lo <= hi, fat_pct_of_cal/carbs_pct_of_cal inside 0..100, caps weight_goal_kg <= 500, protein_g/fiber_g_per_1000_kcal <= 10000, active_kcal_min/workout_kcal_min <= 100000, steps_min <= 1000000. Ask-gated. Returns the stored profile including updated_at."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in profileInput) (*mcp.CallToolResult, map[string]any, error) {
			if err := validateProfileModesInput(in.Modes); err != nil {
				return fail(err)
			}
			modes := healthcheck.AllManualModes()
			if in.Modes != nil {
				modes = healthcheck.Modes{
					Weight:      in.Modes.Weight,
					Protein:     in.Modes.Protein,
					Fat:         in.Modes.Fat,
					Fiber:       in.Modes.Fiber,
					ActiveKcal:  in.Modes.ActiveKcal,
					WorkoutKcal: in.Modes.WorkoutKcal,
					Steps:       in.Modes.Steps,
				}
			}
			row, err := store.UpdateProfile(ctx, healthcheck.Profile{
				WeightGoalKg:      in.WeightGoalKg,
				ProteinG:          healthcheck.Band{Lo: in.ProteinG.Lo, Hi: in.ProteinG.Hi},
				FatPctOfCal:       healthcheck.Band{Lo: in.FatPctOfCal.Lo, Hi: in.FatPctOfCal.Hi},
				FiberGPer1000Kcal: in.FiberGPer1000Kcal,
				CarbsPctOfCal:     healthcheck.Band{Lo: in.CarbsPctOfCal.Lo, Hi: in.CarbsPctOfCal.Hi},
				ActiveKcalMin:     in.ActiveKcalMin,
				WorkoutKcalMin:    in.WorkoutKcalMin,
				StepsMin:          in.StepsMin,
				Modes:             modes,
			})
			if err != nil {
				return fail(err)
			}
			return result(map[string]any{"ok": true, "profile": row})
		})

	if err := s.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "health-check:", err)
		os.Exit(1)
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// normDir folds an already-trimmed sort direction for the echo, matching the
// store's case-insensitive match. sort_by echoes raw (trimmed): the field
// names are case-sensitive.
func normDir(v string) string { return strings.ToLower(v) }

// mustIST is the day-bucketing zone: IST, via the shared healthcheck
// helper (fixed offset — LoadLocation depends on tzdata the minimal
// container may not have).
func mustIST() *time.Location {
	return healthcheck.IST()
}
