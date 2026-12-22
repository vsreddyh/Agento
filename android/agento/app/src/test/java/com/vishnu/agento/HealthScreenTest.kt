package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Fat line parity with the server's partial-calorie rule (#715): when
 * fewer foods logged kcal than the day holds, the % of cal and the target
 * band are withheld (the server nils fat.display) and the note says why.
 */
class HealthScreenTest {

    @Test
    fun `calorie denominator is partial only when kcal count is below food count`() {
        assertFalse(caloriesPartial(null, 3)) // old server: no count, read as complete
        assertFalse(caloriesPartial(3, 3))
        assertFalse(caloriesPartial(4, 3))
        assertTrue(caloriesPartial(2, 3))
        assertEquals(2L, partialKcalCount(2, 3))
        assertNull(partialKcalCount(null, 3))
        assertNull(partialKcalCount(3, 3))
    }

    @Test
    fun `complete calories keeps the percent and the target band`() {
        assertEquals(
            "45 g (~45% of cal, 20–35% of cal)",
            fatLineValue(45.0, 900.0, "20–35% of cal", kcalPartial = false),
        )
    }

    @Test
    fun `partial calories drops the percent and the target band but keeps grams`() {
        assertEquals(
            "45 g",
            fatLineValue(45.0, 900.0, "20–35% of cal", kcalPartial = true),
        )
    }

    @Test
    fun `no intake keeps grams and only what is known`() {
        assertEquals(
            "45 g (20–35% of cal)",
            fatLineValue(45.0, null, "20–35% of cal", kcalPartial = false),
        )
        assertEquals("45 g", fatLineValue(45.0, null, null, kcalPartial = false))
    }

    @Test
    fun `fat note is unchanged when calories are complete`() {
        assertEquals(
            "Partial macros — 1 of 3 foods logged it, so this is a lower bound.",
            fatLineNote(fatCount = 1, foodCount = 3, hasFatTotal = true, kcalCount = 3),
        )
        assertNull(fatLineNote(fatCount = 3, foodCount = 3, hasFatTotal = true, kcalCount = 3))
    }

    @Test
    fun `partial calories adds a caveat without dropping the macro warning`() {
        assertEquals(
            "Partial calories — 2 of 3 foods logged kcal, so fat % of cal isn't definitive.",
            fatLineNote(fatCount = 3, foodCount = 3, hasFatTotal = true, kcalCount = 2),
        )
        assertEquals(
            "Partial macros — 1 of 3 foods logged it, so this is a lower bound. " +
                "Partial calories — 2 of 3 foods logged kcal, so fat % of cal isn't definitive.",
            fatLineNote(fatCount = 1, foodCount = 3, hasFatTotal = true, kcalCount = 2),
        )
    }

    @Test
    fun `no fat total keeps the existing note behavior`() {
        assertEquals(
            "Partial macros — 1 of 3 foods logged it, so nothing is counted yet.",
            fatLineNote(fatCount = 1, foodCount = 3, hasFatTotal = false, kcalCount = 1),
        )
        assertNull(fatLineNote(fatCount = 3, foodCount = 3, hasFatTotal = false, kcalCount = 2))
    }
}
