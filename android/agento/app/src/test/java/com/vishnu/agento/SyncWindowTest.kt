package com.vishnu.agento

import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Rolling sync window (#672): Agento used to read only the UTC day containing
 * `now`, so a Health Connect record written late — MI Fitness flushes a day
 * or two behind — fell outside every future read and was lost for good even
 * though the data was on the phone. These pin the two halves of the fix: the
 * IST day windows the read aggregates over, and the freshness maths that
 * turns a stalled watch into something the user can see.
 */
class SyncWindowTest {

    /** 2026-03-10 01:00 IST — the hour where the old UTC-day read is wrong. */
    private val lateNightIst: Instant = Instant.parse("2026-03-09T19:30:00Z")

    @Test
    fun `windows run oldest first and end on today`() {
        val windows = istDayWindows(lateNightIst, 3)
        assertEquals(3, windows.size)
        assertEquals(listOf("2026-03-08", "2026-03-09", "2026-03-10"), windows.map { it.day })
    }

    @Test
    fun `each window is that IST calendar day, not a UTC one`() {
        // The regression: at 01:00 IST the UTC date is still the 9th, so a
        // UTC-midnight window aggregated the 9th and stamped it onto a sync
        // whose IST date was the 10th. Both halves must be the 10th here.
        val today = istDayWindows(lateNightIst, 1).single()
        assertEquals(Instant.parse("2026-03-09T18:30:00Z"), today.start)
        assertEquals(lateNightIst, today.end)
        assertEquals("2026-03-10", today.start.atZone(IST).toLocalDate().toString())
    }

    @Test
    fun `a stamp always files onto its own window's IST date`() {
        // The server buckets scalars by the IST date of syncedAtIso, so the
        // stamp is the join between the read window and the stored day — and
        // it is never in the future, since it is what the ledger claims the
        // sync happened at.
        for (window in istDayWindows(lateNightIst, 5)) {
            val stamp = Instant.parse(window.stamp)
            assertEquals(window.day, stamp.atZone(IST).toLocalDate().toString())
            assertFalse(stamp < window.start)
            assertFalse(stamp > window.end)
        }
    }

    @Test
    fun `past days are whole days and today is clipped at now`() {
        val windows = istDayWindows(lateNightIst, 3)
        // Yesterday: a full IST day, 00:00 to 00:00.
        assertEquals(
            Instant.parse("2026-03-08T18:30:00Z"),
            windows[1].start,
        )
        assertEquals(windows[2].start, windows[1].end)
        // Today stops at now, so an aggregate never asks for the future.
        assertEquals(lateNightIst, windows.last().end)
    }

    @Test
    fun `a zero or negative window yields nothing`() {
        assertTrue(istDayWindows(lateNightIst, 0).isEmpty())
        assertTrue(istDayWindows(lateNightIst, -3).isEmpty())
    }

    @Test
    fun `a late flush two days back is still inside the window`() {
        // The whole point: a record Health Connect received today but
        // time-stamped two days ago lands in a window this run reads.
        val windows = istDayWindows(lateNightIst, SYNC_LOOKBACK_DAYS)
        val twoDaysAgo = Instant.parse("2026-03-07T20:00:00Z") // 01:30 IST on the 8th
        assertTrue(windows[0].start <= twoDaysAgo && twoDaysAgo < windows[0].end)
    }

    @Test
    fun `staleness floors at zero and never reads negative`() {
        val now = Instant.parse("2026-03-10T00:00:00Z")
        assertEquals(0L, staleHours(now.plusSeconds(3600), now))
        assertEquals(0L, staleHours(now, now))
        assertEquals(11L, staleHours(now.minusSeconds(11 * 3600 + 59), now))
    }

    @Test
    fun `the live probe wins, the stored stamp keeps old stalls ageing`() {
        val now = Instant.parse("2026-03-10T00:00:00Z")
        val fresh = now.minusSeconds(2 * 3600)
        val oldStored = now.minusSeconds(10 * 24 * 3600).toString()
        // Probe answered: its timestamp is the truth, stored is replaced.
        assertEquals(2L, effectiveStaleHours(fresh, oldStored, now))
        // Probe empty (a stall older than the probe window): the stored
        // stamp keeps the stall ageing and nudging. A failed probe is a
        // different case — an error is not an empty, so the caller returns
        // early with no update and no nudge (#672 review).
        assertEquals(240L, effectiveStaleHours(null, oldStored, now))
        // Neither: fresh install, or an account that never logs steps — no
        // baseline, so nothing to call stale.
        assertEquals(null, effectiveStaleHours(null, "", now))
        assertEquals(null, effectiveStaleHours(null, "not a timestamp", now))
    }

    @Test
    fun `only validation refusals skip, auth routing and limits abort`() {
        // The poison-oldest-day case is bad scalars (422, possibly 400), so
        // only those skip past to land today. Auth (401/403), routing
        // (404/405) and rate-limit (429) are per-request, not per-day:
        // skipping them would re-POST bad auth per payload — or hammer a
        // server that asked for backoff — instead of aborting on the first.
        assertTrue(isSkippableRefusal(400))
        assertTrue(isSkippableRefusal(422))
        assertFalse(isSkippableRefusal(401))
        assertFalse(isSkippableRefusal(403))
        assertFalse(isSkippableRefusal(404))
        assertFalse(isSkippableRefusal(405))
        assertFalse(isSkippableRefusal(429))
        assertFalse(isSkippableRefusal(499))
        assertFalse(isSkippableRefusal(500))
        assertFalse(isSkippableRefusal(200))
    }

    @Test
    fun `the nudge waits for the threshold and then fires once a day`() {
        val today = "2026-03-10"
        assertFalse(shouldWarnStale(WATCH_STALE_HOURS - 1, "", today))
        assertTrue(shouldWarnStale(WATCH_STALE_HOURS, "", today))
        // Already nudged today: the next hourly tick stays quiet.
        assertFalse(shouldWarnStale(WATCH_STALE_HOURS + 5, today, today))
        // Yesterday's nudge does not silence today's.
        assertTrue(shouldWarnStale(WATCH_STALE_HOURS + 5, "2026-03-09", today))
    }

    @Test
    fun `an empty window reads as a plain OK, never OK-null`() {
        // A rolling window with nothing in it posts nothing: there is no
        // status code, and "OK (null) — no health data" would read as a bug
        // rather than the empty pipeline it reports (#672).
        assertEquals("OK — no health data in the window", successRecord(null, "no health data in the window"))
        assertEquals("OK (200) — synced", successRecord(200, "synced"))
        // Same 80-char cap the card always had.
        assertEquals(80, successRecord(null, "x".repeat(200)).removePrefix("OK — ").length)
    }

    @Test
    fun `the nudge and the card share one age wording`() {
        // Round-6: the nudge used to interpolate raw hours ("240 hours")
        // while the card read days ("10 days old") for the same stall.
        // Both sides now render through the same units; the card takes the
        // "old" suffixed form, the nudge the bare duration that fits "No
        // new steps for …" (round-7: "for 10 days old").
        assertEquals("12 hours", staleDuration(12))
        assertEquals("23 hours", staleDuration(23))
        assertEquals("1 day", staleDuration(24))
        assertEquals("1 day", staleDuration(30))
        assertEquals("10 days", staleDuration(240))
        assertEquals("30 days", staleDuration(720))
        assertEquals("12 hours old", staleAge(12))
        assertEquals("1 day old", staleAge(30))
        assertEquals("10 days old", staleAge(240))
    }

    @Test
    fun `the freshness line is blank when nothing was ever recorded`() {
        val now = Instant.parse("2026-03-10T00:00:00Z")
        assertEquals("", watchFreshnessLine("", now))
        assertEquals("", watchFreshnessLine("not a timestamp", now))
    }

    @Test
    fun `the freshness line reads hours, then days, and marks a stall`() {
        val now = Instant.parse("2026-03-10T00:00:00Z")
        assertEquals("Watch data: just now", watchFreshnessLine(now.minusSeconds(60).toString(), now))
        assertEquals("Watch data: 1 hour old", watchFreshnessLine(now.minusSeconds(3600).toString(), now))
        assertEquals(
            "Watch data: 5 hours old",
            watchFreshnessLine(now.minusSeconds(5 * 3600).toString(), now),
        )
        // Same threshold as the notification: the card and the nudge agree.
        assertEquals(
            "Watch data: 13 hours old — stalled",
            watchFreshnessLine(now.minusSeconds(13 * 3600).toString(), now),
        )
        assertEquals(
            "Watch data: 1 day old — stalled",
            watchFreshnessLine(now.minusSeconds(30 * 3600).toString(), now),
        )
        assertEquals(
            "Watch data: 3 days old — stalled",
            watchFreshnessLine(now.minusSeconds(72 * 3600).toString(), now),
        )
    }
}
