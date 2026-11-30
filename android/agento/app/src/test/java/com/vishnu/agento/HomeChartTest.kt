package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.time.LocalDate

/** Home chart bucketing (#632 Phase E): pure functions over existing
 * endpoint rows, so windows are pinned without a server. */
class HomeChartTest {

    private val today = LocalDate.of(2026, 11, 30)

    @Test
    fun `spend sums expenses per day, transfers and income excluded`() {
        val tx = listOf(
            MoneyTransaction(id = "1", date = "2026-11-30", type = "expense", amountPaise = 10000),
            MoneyTransaction(id = "2", date = "2026-11-30", type = "expense", amountPaise = 5000),
            MoneyTransaction(id = "3", date = "2026-11-29", type = "income", amountPaise = 99999),
            MoneyTransaction(id = "4", date = "2026-11-29", type = "transfer", amountPaise = 99999),
            MoneyTransaction(id = "5", date = "2026-11-28", type = "expense", amountPaise = 250),
        )
        assertEquals(listOf(0.0, 2.5, 0.0, 150.0), spendPerDay(tx, 4, today))
    }

    @Test
    fun `spend window aligns oldest first`() {
        val tx = listOf(
            MoneyTransaction(id = "1", date = "2026-11-01", type = "expense", amountPaise = 100),
        )
        val out = spendPerDay(tx, 30, today)
        assertEquals(30, out.size)
        assertEquals(1.0, out[0], 0.001)
        assertEquals(0.0, out[29], 0.001)
    }

    @Test
    fun `completions bucket by IST day`() {
        val ats = listOf(
            "2026-11-30T10:00:00Z",
            "2026-11-30T10:00:00Z",
            "2026-11-24T10:00:00Z",
            "",
            "not-a-day",
        )
        // 7d window 11-24..11-30: 11-24 -> 1, 11-30 -> 2.
        assertEquals(listOf(1, 0, 0, 0, 0, 0, 2), completionsPerDay(ats, 7, today))
    }

    @Test
    fun `completion day falls back to leading date`() {
        assertEquals("2026-11-29", completionDay("2026-11-29"))
        assertNull(completionDay(""))
        assertNull(completionDay("junk"))
    }

    @Test
    fun `weight runs split gaps and keep day offsets`() {
        val ws = listOf(
            HealthWeight(date = "2026-11-30", kg = 64.5),
            HealthWeight(date = "2026-11-28", kg = null),
            HealthWeight(date = "", kg = 70.0),
            HealthWeight(date = "2026-11-29", kg = 64.8),
            HealthWeight(date = "2026-11-27", kg = 65.0),
        )
        // Window 11-27..11-30 -> offsets 0..3: run [(0,65.0)] gap [(2,64.8),(3,64.5)].
        val runs = weightRuns(ws, 4, today)
        assertEquals(2, runs.size)
        assertEquals(listOf(0) to listOf(65.0), runs[0])
        assertEquals(listOf(2, 3) to listOf(64.8, 64.5), runs[1])
    }
}
