package com.vishnu.agento

import org.junit.Assert.assertEquals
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
}