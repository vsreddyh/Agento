package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"agento/internal/healthcheck"

	"github.com/google/jsonschema-go/jsonschema"
)

// Required sets come from store validation: required when the store
// rejects the call on a zero value, optional otherwise (omitempty is the
// only switch). Enums and IDs pin the second half of the contract below.
func TestToolInputSchemaRequired(t *testing.T) {
	cases := []struct {
		tool     string
		input    any
		required []string
	}{
		{"log_food", logFoodInput{}, []string{"what"}},
		{"get_food", foodIDInput{}, []string{"id"}},
		{"list_food", listFoodInput{}, []string{"start", "end"}},
		{"correct_food", correctFoodInput{}, []string{"id"}},
		{"delete_food", deleteFoodInput{}, []string{"id"}},
		{"log_weight", logWeightInput{}, []string{"kg"}},
		{"list_weight", listWeightInput{}, []string{"start", "end"}},
		{"delete_weight", deleteWeightInput{}, []string{"date"}},
		{"log_sleep", logSleepInput{}, []string{"hours"}},
		{"list_sleep", listSleepInput{}, []string{"start", "end"}},
		{"correct_sleep", correctSleepInput{}, []string{"id"}},
		{"delete_sleep", deleteSleepInput{}, []string{"id"}},
		{"log_workout", logWorkoutInput{}, []string{"minutes"}},
		{"list_workouts", listWorkoutsInput{}, []string{"start", "end"}},
		{"correct_workout", correctWorkoutInput{}, []string{"id"}},
		{"delete_workout", deleteWorkoutInput{}, []string{"id"}},
		{"daily_summary", dailySummaryInput{}, nil},
		{"get_health_profile", getHealthProfileInput{}, nil},
		{"update_health_profile", profileInput{}, []string{
			"weight_goal_kg", "protein_g", "fat_pct_of_cal", "fiber_g_per_1000_kcal",
			"carbs_pct_of_cal", "active_kcal_min", "workout_kcal_min", "steps_min"}},
	}

	for _, c := range cases {
		t.Run(c.tool, func(t *testing.T) {
			schema := schemaFor(t, c.input)
			got := slices.Clone(schema.Required)
			slices.Sort(got)
			want := slices.Clone(c.required)
			slices.Sort(want)

			if !slices.Equal(got, want) {
				t.Errorf("required = %v, want %v", got, want)
			}
			for _, name := range want {
				prop, ok := schema.Properties[name]
				if !ok {
					t.Errorf("required field %q has no property in the schema", name)
					continue
				}
				if prop.Type == "" && len(prop.Types) == 0 && prop.Ref == "" {
					t.Errorf("required field %q has no type (Type=%q Types=%v Ref=%q)",
						name, prop.Type, prop.Types, prop.Ref)
				}
			}
		})
	}
}

// Optional must not mean invisible: every optional field is present in the
// schema and not required.
func TestOptionalFieldsAreStillDocumented(t *testing.T) {
	optional := map[string][]string{
		"log_food":              {"qty", "kcal", "protein", "carbs", "fat", "fiber", "note", "datetime"},
		"get_food":              {},
		"list_food":             {"sort_by", "sort", "what"},
		"correct_food":          {"what", "qty", "kcal", "protein", "carbs", "fat", "fiber", "note", "clear_macros", "datetime"},
		"delete_food":           {"dry_run"},
		"log_weight":            {"date"},
		"list_weight":           {"sort_by", "sort"},
		"delete_weight":         {"dry_run"},
		"log_sleep":             {"date"},
		"list_sleep":            {"sort_by", "sort"},
		"correct_sleep":         {"minutes", "hours"},
		"delete_sleep":          {"dry_run"},
		"log_workout":           {"type", "kcal", "date"},
		"list_workouts":         {"sort_by", "sort", "type"},
		"correct_workout":       {"type", "minutes", "kcal", "clear_kcal"},
		"delete_workout":        {"dry_run"},
		"daily_summary":         {"date"},
		"get_health_profile":    {},
		"update_health_profile": {"modes"},
	}
	inputs := map[string]any{
		"log_food": logFoodInput{}, "get_food": foodIDInput{},
		"list_food": listFoodInput{}, "correct_food": correctFoodInput{},
		"delete_food": deleteFoodInput{}, "log_weight": logWeightInput{},
		"list_weight": listWeightInput{}, "delete_weight": deleteWeightInput{},
		"log_sleep": logSleepInput{}, "list_sleep": listSleepInput{},
		"correct_sleep": correctSleepInput{}, "delete_sleep": deleteSleepInput{},
		"log_workout": logWorkoutInput{}, "list_workouts": listWorkoutsInput{},
		"correct_workout": correctWorkoutInput{}, "delete_workout": deleteWorkoutInput{},
		"daily_summary":      dailySummaryInput{},
		"get_health_profile": getHealthProfileInput{}, "update_health_profile": profileInput{},
	}

	for tool, names := range optional {
		t.Run(tool, func(t *testing.T) {
			schema := schemaFor(t, inputs[tool])
			for _, name := range names {
				if slices.Contains(schema.Required, name) {
					t.Errorf("%s is required but should be optional", name)
				}
				if _, ok := schema.Properties[name]; !ok {
					t.Errorf("%s is missing from the schema entirely", name)
				}
			}
		})
	}
}

// Enums are published in the schema (not just validated server-side) so
// unknown values throw before the handler. Each list's sort_by names only
// its own fields; sort is asc|desc everywhere.
func TestSortEnumsPublished(t *testing.T) {
	cases := []struct {
		input  any
		sortBy []string
	}{
		{listFoodInput{}, healthcheck.FoodSortFields},
		{listWeightInput{}, healthcheck.WeightSortFields},
		{listSleepInput{}, healthcheck.SleepSortFields},
		{listWorkoutsInput{}, healthcheck.WorkoutSortFields},
	}
	for _, c := range cases {
		name := reflect.TypeOf(c.input).Name()
		t.Run(name, func(t *testing.T) {
			schema := enumSchema(c.input, map[string][]string{
				"sort_by": c.sortBy, "sort": {"asc", "desc"}})
			for field, want := range map[string][]string{"sort_by": c.sortBy, "sort": {"asc", "desc"}} {
				prop, ok := schema.Properties[field]
				if !ok {
					t.Fatalf("%s missing from schema", field)
				}
				var got []string
				for _, v := range prop.Enum {
					s, ok := v.(string)
					if !ok {
						t.Fatalf("%s enum value %v is not a string", field, v)
					}
					got = append(got, s)
				}
				slices.Sort(got)
				wantSorted := slices.Clone(want)
				slices.Sort(wantSorted)
				if !slices.Equal(got, wantSorted) {
					t.Errorf("%s enum = %v, want %v", field, got, wantSorted)
				}
			}
		})
	}
}

// A profile band is a range, not a pair of independent numbers: both ends
// are required in the nested schema, so lo-only or hi-only is rejected
// before the handler (and before the store's lo <= hi check).
func TestHealthProfileBandsRequireBothEnds(t *testing.T) {
	schema := schemaFor(t, profileInput{})
	for _, field := range []string{"protein_g", "fat_pct_of_cal", "carbs_pct_of_cal"} {
		prop, ok := schema.Properties[field]
		if !ok {
			t.Fatalf("%s missing from schema", field)
		}
		band := derefSchema(t, schema, prop)
		got := slices.Clone(band.Required)
		slices.Sort(got)
		if want := []string{"hi", "lo"}; !slices.Equal(got, want) {
			t.Errorf("%s required = %v, want %v", field, got, want)
		}
		for _, name := range []string{"lo", "hi"} {
			if _, ok := band.Properties[name]; !ok {
				t.Errorf("%s.%s missing from nested schema", field, name)
			}
		}
	}
}

// Modes is a per-target map: when the object is present, all seven targets
// must be named (a partial map would silently default the rest), and each is
// a string the store validates against manual|auto_maintain|auto_gains.
func TestHealthProfileModesRequireAllSeven(t *testing.T) {
	schema := schemaFor(t, profileInput{})
	prop, ok := schema.Properties["modes"]
	if !ok {
		t.Fatal("modes missing from schema")
	}
	modes := derefSchema(t, schema, prop)

	want := []string{"weight", "protein", "fat", "fiber", "active_kcal", "workout_kcal", "steps"}
	got := slices.Clone(modes.Required)
	slices.Sort(got)
	wantSorted := slices.Clone(want)
	slices.Sort(wantSorted)
	if !slices.Equal(got, wantSorted) {
		t.Errorf("modes required = %v, want %v", got, wantSorted)
	}
	for _, name := range want {
		field, ok := modes.Properties[name]
		if !ok {
			t.Errorf("modes.%s missing from nested schema", name)
			continue
		}
		if field.Type != "string" {
			t.Errorf("modes.%s type = %q, want string", name, field.Type)
		}
	}
}

// TestValidateProfileModesInput pins the handler-side check that closes the
// gap the published schema cannot: all seven keys present but some value "",
// which the store would normalize to manual and silently store.
func TestValidateProfileModesInput(t *testing.T) {
	valid := &profileModesInput{
		Weight: "manual", Protein: "auto_maintain", Fat: "auto_gains",
		Fiber: "manual", ActiveKcal: "auto_maintain", WorkoutKcal: "manual",
		Steps: "auto_gains",
	}

	t.Run("nil passes", func(t *testing.T) {
		if err := validateProfileModesInput(nil); err != nil {
			t.Errorf("nil modes: %v, want nil", err)
		}
	})

	t.Run("all valid values pass", func(t *testing.T) {
		if err := validateProfileModesInput(valid); err != nil {
			t.Errorf("valid modes: %v, want nil", err)
		}
	})

	// One case per target, so a check that skips a field fails here.
	fields := []struct {
		key string
		set func(m *profileModesInput, v string)
	}{
		{"weight", func(m *profileModesInput, v string) { m.Weight = v }},
		{"protein", func(m *profileModesInput, v string) { m.Protein = v }},
		{"fat", func(m *profileModesInput, v string) { m.Fat = v }},
		{"fiber", func(m *profileModesInput, v string) { m.Fiber = v }},
		{"active_kcal", func(m *profileModesInput, v string) { m.ActiveKcal = v }},
		{"workout_kcal", func(m *profileModesInput, v string) { m.WorkoutKcal = v }},
		{"steps", func(m *profileModesInput, v string) { m.Steps = v }},
	}
	for _, f := range fields {
		for _, bad := range []string{"", "   "} {
			t.Run(f.key+"/"+bad, func(t *testing.T) {
				m := *valid
				f.set(&m, bad)
				err := validateProfileModesInput(&m)
				if err == nil {
					t.Fatalf("%s = %q: want an error", f.key, bad)
				}
				if want := "modes." + f.key; !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %s", err, want)
				}
			})
		}
	}

	// Unknown non-empty values are the store's job, not this helper's: it
	// only rejects missing values, so ValidateProfile stays the one place
	// that rejects "auto".
	t.Run("unknown non-empty passes the helper", func(t *testing.T) {
		m := *valid
		m.Weight = "auto"
		if err := validateProfileModesInput(&m); err != nil {
			t.Errorf("unknown mode: %v, want nil from the helper", err)
		}
		if err := healthcheck.ValidateProfile(healthcheck.Profile{
			WeightGoalKg: 65, ProteinG: healthcheck.Band{Lo: 104, Hi: 143},
			FatPctOfCal: healthcheck.Band{Lo: 25, Hi: 35}, FiberGPer1000Kcal: 14,
			CarbsPctOfCal: healthcheck.Band{Lo: 45, Hi: 65}, ActiveKcalMin: 300,
			WorkoutKcalMin: 300, StepsMin: 8000,
			Modes: healthcheck.Modes{Weight: "auto"},
		}); err == nil {
			t.Error(`store accepted mode "auto", want a rejection`)
		}
	})
}

// derefSchema follows a local $ref to its $defs entry; an already-inlined
// schema is returned as-is.
func derefSchema(t *testing.T, root, s *jsonschema.Schema) *jsonschema.Schema {
	t.Helper()
	if s.Ref == "" {
		return s
	}
	name, ok := strings.CutPrefix(s.Ref, "#/$defs/")
	if !ok {
		t.Fatalf("unexpected ref %q", s.Ref)
	}
	def, ok := root.Defs[name]
	if !ok {
		t.Fatalf("ref %q has no $defs entry", s.Ref)
	}
	return def
}

// Dry-run is a pointer so nil means dry run: every delete defaults safe.
func TestDeleteDryRunDefaultsSafe(t *testing.T) {
	for _, in := range []any{deleteFoodInput{}, deleteWeightInput{}, deleteSleepInput{}, deleteWorkoutInput{}} {
		schema := schemaFor(t, in)
		prop, ok := schema.Properties["dry_run"]
		if !ok {
			t.Fatalf("%T has no dry_run in schema", in)
		}
		// Pointer emits a union including null; a bare boolean would not.
		hasNull := false
		for _, ty := range prop.Types {
			if ty == "null" {
				hasNull = true
			}
		}
		if len(prop.Types) > 0 && !hasNull {
			t.Errorf("%T dry_run should be nullable (nil = dry run)", in)
		}
	}
}

// schemaFor asks the SDK's own inferencer for a type's schema — the same
// call AddTool makes, so this asserts the published contract rather than a
// hand-written copy of it.
func schemaFor(t *testing.T, input any) *jsonschema.Schema {
	t.Helper()
	schema, err := jsonschema.ForType(reflect.TypeOf(input), nil)
	if err != nil {
		t.Fatalf("inferring schema: %v", err)
	}
	return schema
}
