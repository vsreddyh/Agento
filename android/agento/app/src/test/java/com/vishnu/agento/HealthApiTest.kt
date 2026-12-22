package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/** Health day rollup parsing (#632 Phase D): nulls stay null, corrupt
 * envelopes throw instead of reading as an empty healthy day. */
class HealthApiTest {

    @Test
    fun `parses full day`() {
        val d = parseHealthDay(
            """{"ok":true,"day":"2026-11-30","foods":3,"totals":{"kcal":1800.0,"protein":90.0},"macro_counts":{"protein":3},"cal_in":1800.0,"sleep_hours":7.5,"sessions":[{}],"workouts":[{"type":"run","minutes":30.0,"kcal":300.0}],"workout_kcal":300.0,"active_kcal":400.0,"steps":8000,"weight":{"date":"2026-11-30","kg":64.5}}""",
        )
        assertEquals("2026-11-30", d.day)
        assertEquals(1800.0, d.calIn!!, 0.001)
        assertEquals(90.0, d.proteinG!!, 0.001)
        assertEquals(1, d.workouts.size)
        assertEquals("run", d.workouts[0].type)
        assertEquals(64.5, d.weightKg!!, 0.001)
        assertEquals(8000L, d.steps)
    }

    @Test
    fun `missing data stays null`() {
        val d = parseHealthDay("""{"ok":true,"day":"2026-11-30","foods":0,"sessions":[],"workouts":[]}""")
        assertNull(d.calIn)
        assertNull(d.proteinG)
        assertNull(d.sleepHours)
        assertNull(d.weightKg)
        assertNull(d.steps)
        assertTrue(d.workouts.isEmpty())
    }

    @Test
    fun `missing day throws`() {
        try {
            parseHealthDay("""{"ok":true,"foods":0}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `non-object envelope throws`() {
        try {
            parseHealthDay("not json")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `parses fat and carbs counts`() {
        val d = parseHealthDay(
            """{"ok":true,"day":"2026-11-30","foods":2,"totals":{"fat":50.0,"carbs":200.0},"macro_counts":{"fat":2,"carbs":1}}""",
        )
        assertEquals(50.0, d.fatG!!, 0.001)
        assertEquals(2L, d.fatCount)
        assertEquals(1L, d.carbsCount)
    }

    @Test
    fun `parses kcal count for the lower-bound note`() {
        val d = parseHealthDay(
            """{"ok":true,"day":"2026-11-30","foods":3,"cal_in":1200.0,"totals":{"kcal":1200.0},"macro_counts":{"kcal":1}}""",
        )
        assertEquals(1200.0, d.calIn!!, 0.001)
        assertEquals(1L, d.kcalCount)
    }

    @Test
    fun `parses full profile envelope`() {
        val p = parseHealthProfile(
            """{"ok":true,"profile":{"weight_goal_kg":65,"protein_g":{"lo":104,"hi":143},"fat_pct_of_cal":{"lo":25,"hi":35},"fiber_g_per_1000_kcal":14,"carbs_pct_of_cal":{"lo":45,"hi":65},"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000,"updated_at":"2026-12-01T00:00:00Z"}}""",
        )
        assertEquals(65.0, p.weightGoalKg, 0.001)
        assertEquals(104.0, p.proteinG.lo, 0.001)
        assertEquals(143.0, p.proteinG.hi, 0.001)
        assertEquals(25.0, p.fatPctOfCal.lo, 0.001)
        assertEquals(35.0, p.fatPctOfCal.hi, 0.001)
        assertEquals(14.0, p.fiberGPer1000Kcal, 0.001)
        assertEquals(45.0, p.carbsPctOfCal.lo, 0.001)
        assertEquals(65.0, p.carbsPctOfCal.hi, 0.001)
        assertEquals(300.0, p.activeKcalMin, 0.001)
        assertEquals(300.0, p.workoutKcalMin, 0.001)
        assertEquals(8000.0, p.stepsMin, 0.001)
    }

    @Test
    fun `profile without a profile object throws`() {
        for (body in listOf("""{"ok":true}""", """{"ok":true,"profile":5}""", "not json")) {
            try {
                parseHealthProfile(body)
                fail("expected throw for $body")
            } catch (_: RuntimeException) {
            }
        }
    }

    @Test
    fun `profile with malformed or missing numeric throws`() {
        try {
            parseHealthProfile(
                """{"ok":true,"profile":{"weight_goal_kg":"heavy","protein_g":{"lo":104,"hi":143},"fat_pct_of_cal":{"lo":25,"hi":35},"fiber_g_per_1000_kcal":14,"carbs_pct_of_cal":{"lo":45,"hi":65},"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000}}""",
            )
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
        try {
            parseHealthProfile("""{"ok":true,"profile":{"weight_goal_kg":65}}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `profile json uses exact snake case keys and round-trips`() {
        val p = HealthProfile(
            weightGoalKg = 64.5,
            proteinG = HealthBand(104.0, 143.0),
            fatPctOfCal = HealthBand(25.0, 35.0),
            fiberGPer1000Kcal = 14.0,
            carbsPctOfCal = HealthBand(45.0, 65.0),
            activeKcalMin = 300.0,
            workoutKcalMin = 350.0,
            stepsMin = 8000.0,
        )
        val json = healthProfileJson(p)
        assertEquals(64.5, json.getDouble("weight_goal_kg"), 0.001)
        assertEquals(104.0, json.getJSONObject("protein_g").getDouble("lo"), 0.001)
        assertEquals(143.0, json.getJSONObject("protein_g").getDouble("hi"), 0.001)
        assertEquals(25.0, json.getJSONObject("fat_pct_of_cal").getDouble("lo"), 0.001)
        assertEquals(35.0, json.getJSONObject("fat_pct_of_cal").getDouble("hi"), 0.001)
        assertEquals(14.0, json.getDouble("fiber_g_per_1000_kcal"), 0.001)
        assertEquals(45.0, json.getJSONObject("carbs_pct_of_cal").getDouble("lo"), 0.001)
        assertEquals(65.0, json.getJSONObject("carbs_pct_of_cal").getDouble("hi"), 0.001)
        assertEquals(300.0, json.getDouble("active_kcal_min"), 0.001)
        assertEquals(350.0, json.getDouble("workout_kcal_min"), 0.001)
        assertEquals(8000.0, json.getDouble("steps_min"), 0.001)
        assertEquals(
            setOf(
                "weight_goal_kg", "protein_g", "fat_pct_of_cal", "fiber_g_per_1000_kcal",
                "carbs_pct_of_cal", "active_kcal_min", "workout_kcal_min", "steps_min",
            ),
            json.keys().asSequence().toSet(),
        )
        assertEquals(p, parseHealthProfile("""{"ok":true,"profile":$json}"""))
    }

    @Test
    fun `parses profile modes`() {
        val p = parseHealthProfile(
            """{"ok":true,"profile":{"weight_goal_kg":65,"protein_g":{"lo":104,"hi":143},"fat_pct_of_cal":{"lo":25,"hi":35},"fiber_g_per_1000_kcal":14,"carbs_pct_of_cal":{"lo":45,"hi":65},"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000,"modes":{"weight":"auto_maintain","protein":"auto_gains","fat":"manual","fiber":"auto_maintain","active_kcal":"auto_gains","workout_kcal":"manual","steps":"auto_maintain"}}}""",
        )
        assertEquals(HEALTH_MODE_AUTO_MAINTAIN, p.modes.weight)
        assertEquals(HEALTH_MODE_AUTO_GAINS, p.modes.protein)
        assertEquals(HEALTH_MODE_MANUAL, p.modes.fat)
        assertEquals(HEALTH_MODE_AUTO_MAINTAIN, p.modes.fiber)
        assertEquals(HEALTH_MODE_AUTO_GAINS, p.modes.activeKcal)
        assertEquals(HEALTH_MODE_MANUAL, p.modes.workoutKcal)
        assertEquals(HEALTH_MODE_AUTO_MAINTAIN, p.modes.steps)
        assertTrue(p.modes.anyAuto())
        assertFalse(p.modes.allManual())
    }

    @Test
    fun `missing or unknown modes fall back to manual`() {
        val base = """"weight_goal_kg":65,"protein_g":{"lo":104,"hi":143},"fat_pct_of_cal":{"lo":25,"hi":35},"fiber_g_per_1000_kcal":14,"carbs_pct_of_cal":{"lo":45,"hi":65},"active_kcal_min":300,"workout_kcal_min":300,"steps_min":8000"""
        val legacy = parseHealthProfile("""{"ok":true,"profile":{$base}}""")
        assertEquals(HealthModes(), legacy.modes)
        assertTrue(legacy.modes.allManual())
        val odd = parseHealthProfile(
            """{"ok":true,"profile":{$base,"modes":{"weight":"auto","protein":"","fat":null,"fiber":"AUTO_MAINTAIN","active_kcal":7,"workout_kcal":"auto_gains"}}}""",
        )
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.weight)
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.protein)
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.fat)
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.fiber)
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.activeKcal)
        assertEquals(HEALTH_MODE_AUTO_GAINS, odd.modes.workoutKcal)
        assertEquals(HEALTH_MODE_MANUAL, odd.modes.steps)
        val nonObject = parseHealthProfile("""{"ok":true,"profile":{$base,"modes":"nope"}}""")
        assertEquals(HealthModes(), nonObject.modes)
    }

    @Test
    fun `profile json omits modes when all manual`() {
        val p = HealthProfile(weightGoalKg = 64.5, stepsMin = 8000.0)
        val json = healthProfileJson(p)
        assertFalse(json.has("modes"))
        assertEquals(p, parseHealthProfile("""{"ok":true,"profile":$json}"""))
    }

    @Test
    fun `profile json includes all modes keys when any auto and round-trips`() {
        val p = HealthProfile(
            weightGoalKg = 64.5,
            proteinG = HealthBand(104.0, 143.0),
            modes = HealthModes(
                weight = HEALTH_MODE_AUTO_MAINTAIN,
                steps = HEALTH_MODE_AUTO_GAINS,
            ),
        )
        val json = healthProfileJson(p)
        val modes = json.getJSONObject("modes")
        assertEquals(
            setOf("weight", "protein", "fat", "fiber", "active_kcal", "workout_kcal", "steps"),
            modes.keys().asSequence().toSet(),
        )
        assertEquals(HEALTH_MODE_AUTO_MAINTAIN, modes.getString("weight"))
        assertEquals(HEALTH_MODE_AUTO_GAINS, modes.getString("steps"))
        assertEquals(HEALTH_MODE_MANUAL, modes.getString("protein"))
        assertEquals(p, parseHealthProfile("""{"ok":true,"profile":$json}"""))
    }

    @Test
    fun `parses day targets`() {
        val d = parseHealthDay(
            """{"ok":true,"day":"2026-11-30","targets":{"protein":{"display":"104-143 g","status":"ok","min":104.0,"personal_record":150.5},"fiber":{"display":null,"status":""},"fat":{"display":"","min":"x"},"weight":"nope","steps":{"min":8000}}}""",
        )
        val t = d.targets!!
        assertEquals("104-143 g", t.protein!!.display)
        assertEquals("ok", t.protein!!.status)
        assertEquals(104.0, t.protein!!.min!!, 0.001)
        assertEquals(150.5, t.protein!!.personalRecord!!, 0.001)
        assertNull(t.fiber!!.display)
        assertEquals("unknown", t.fiber!!.status)
        assertEquals("", t.fat!!.display)
        assertEquals("unknown", t.fat!!.status)
        assertNull(t.fat!!.min)
        assertNull(t.weight)
        assertNull(t.activeKcal)
        assertNull(t.workoutKcal)
        assertEquals(8000.0, t.steps!!.min!!, 0.001)
        assertNull(t.steps!!.display)
    }

    @Test
    fun `missing targets stays null`() {
        assertNull(parseHealthDay("""{"ok":true,"day":"2026-11-30"}""").targets)
        assertNull(parseHealthDay("""{"ok":true,"day":"2026-11-30","targets":null}""").targets)
    }
}