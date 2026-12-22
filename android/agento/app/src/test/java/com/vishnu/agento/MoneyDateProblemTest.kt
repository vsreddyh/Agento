package com.vishnu.agento

import java.time.LocalDate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * Future-date guard for the money log/edit form (#666).
 *
 * The rule is pure (the caller passes today), so these pin the boundary
 * (today allowed, tomorrow not) and the edit escape hatch that keeps a
 * legacy future-dated row editable while it stays on its own date.
 */
class MoneyDateProblemTest {

    private val today = LocalDate.of(2026, 12, 22)

    @Test
    fun `today and past dates are accepted`() {
        assertNull(moneyDateProblem("2026-12-22", today))
        assertNull(moneyDateProblem("2026-12-21", today))
        assertNull(moneyDateProblem("2020-01-01", today))
    }

    @Test
    fun `future date is rejected with the exact hint`() {
        assertEquals("Pick today or an earlier date.", moneyDateProblem("2026-12-23", today))
        assertEquals("Pick today or an earlier date.", moneyDateProblem("2030-01-01", today))
    }

    @Test
    fun `blank and unparseable dates are not judged`() {
        assertNull(moneyDateProblem("", today))
        assertNull(moneyDateProblem("   ", today))
        assertNull(moneyDateProblem("not-a-date", today))
        assertNull(moneyDateProblem("2026-13-40", today))
    }

    @Test
    fun `unchanged future original stays editable`() {
        // A legacy row dated in the future must not be stranded: keeping its
        // own date is valid even though a new row could not pick it.
        assertNull(moneyDateProblem("2030-01-01", today, "2030-01-01"))
    }

    @Test
    fun `moving a future original to another future date is rejected`() {
        assertEquals(
            "Pick today or an earlier date.",
            moneyDateProblem("2031-01-01", today, "2030-01-01"),
        )
    }

    @Test
    fun `moving a past original into the future is rejected`() {
        assertEquals(
            "Pick today or an earlier date.",
            moneyDateProblem("2030-01-01", today, "2026-01-01"),
        )
    }

    @Test
    fun `moving a future original back to today is accepted`() {
        assertNull(moneyDateProblem("2026-12-22", today, "2030-01-01"))
    }

    @Test
    fun `whitespace around dates is trimmed before comparing`() {
        assertNull(moneyDateProblem(" 2030-01-01 ", today, "2030-01-01"))
        assertEquals(
            "Pick today or an earlier date.",
            moneyDateProblem(" 2030-01-01 ", today),
        )
    }

    @Test
    fun `unparseable original is treated as no original`() {
        assertEquals(
            "Pick today or an earlier date.",
            moneyDateProblem("2030-01-01", today, "legacy"),
        )
        assertNull(moneyDateProblem("2026-12-22", today, "legacy"))
    }
}
