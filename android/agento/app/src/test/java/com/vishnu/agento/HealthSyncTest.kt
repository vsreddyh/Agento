package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Health duplicate error cards (#643): one failed sync rendered the same
 * "Server had a problem" twice — a top card with Retry plus a nested one
 * with no way to act — and the nested one went stale once the server
 * recovered.
 */
class HealthSyncTest {

    @Test
    fun `only exact stamps unstamped`() {
        assertEquals("", syncFailureOf("FAILEDfoo"))
        assertEquals("", syncFailureOf("FAILED — "))
        assertEquals("", syncFailureOf("FAILED —"))
        assertEquals("", syncFailureOf("FAILED "))
        assertEquals("", syncFailureOf("FAILED"))
    }

    @Test
    fun `a stamped record is a failure even with no message`() {
        assertTrue(isFailureRecord("FAILED"))
        assertTrue(isFailureRecord("FAILED "))
        assertTrue(isFailureRecord("FAILED —"))
        assertTrue(isFailureRecord("FAILED — "))
        assertTrue(isFailureRecord("FAILED — HTTP 500: boom"))
        assertFalse(isFailureRecord("FAILEDfoo"))
        assertFalse(isFailureRecord("syncing…"))
        assertFalse(isFailureRecord("OK (200) — synced"))
        assertFalse(isFailureRecord(""))
    }

    @Test
    fun `a sync failure always carries its status`() {
        // The summary GET formats "HTTP <code>: <detail>"; the sync record
        // must headline the same way, or the same JSON-envelope error reads
        // as two incidents (the raw envelope has no status needle).
        assertEquals("HTTP 500", syncErrorMessage(500, null))
        assertEquals("HTTP 500", syncErrorMessage(500, ""))
        assertEquals("HTTP 500", syncErrorMessage(500, "   "))
        assertEquals("HTTP 500: boom", syncErrorMessage(500, "boom"))
        assertEquals(
            "HTTP 500: {\"detail\":\"health store unavailable\"}",
            syncErrorMessage(500, "{\"detail\":\"health store unavailable\"}"),
        )
    }

    @Test
    fun `success keeps its body unprefixed`() {
        // The status prefix is failure-only: success already stamps its code
        // ("OK (200) — …"), so prefixing would duplicate it and eat payload.
        assertEquals("{\"status\":\"ok\"}", syncResultMessage(true, 200, "{\"status\":\"ok\"}"))
        assertEquals("", syncResultMessage(true, 200, null))
        assertEquals("HTTP 500: boom", syncResultMessage(false, 500, "boom"))
        assertEquals("HTTP 500", syncResultMessage(false, 500, null))
    }

    @Test
    fun `a blank record renders nothing and survives recovery`() {
        // No message to headline or match: like the old blank-ErrorCard
        // early return it stays invisible (never a leaked stamp) until the
        // next sync overwrites it.
        assertEquals("", syncFailureOf("FAILED — "))
        assertFalse(showNestedSyncCard("", "HTTP 500: boom"))
        assertEquals("FAILED — ", clearedSyncResult("FAILED — ", "HTTP 500: boom"))
    }

    @Test
    fun `only failures unstamped, everything else reads as no failure`() {
        assertEquals("HTTP 500: boom", syncFailureOf("FAILED — HTTP 500: boom"))
        assertEquals("HTTP 500: boom", syncFailureOf("FAILED HTTP 500: boom"))
        assertEquals("", syncFailureOf("FAILED"))
        assertEquals("", syncFailureOf(""))
        assertEquals("", syncFailureOf("syncing…"))
        assertEquals("", syncFailureOf("OK (200) — synced 12 rows"))
    }

    @Test
    fun `provider-side failures name Health Connect`() {
        assertTrue(isHealthConnectFailure("Health Connect isn't responding — try again"))
        assertFalse(isHealthConnectFailure("HTTP 500: boom"))
        assertFalse(isHealthConnectFailure(""))
    }

    @Test
    fun `the same incident reads the same however each side formats it`() {
        // The summary GET extracts the envelope detail ("HTTP 500: <detail>")
        // while the sync POST records the status-prefixed body — the headline
        // matches either way, which is what makes them one incident.
        assertTrue(sameIncident("Internal Server Error", "HTTP 500: Internal Server Error"))
        assertTrue(sameIncident("HTTP 503: maintenance", "HTTP 503: maintenance window"))
        // Real producer shapes: JSON envelope on POST, extracted detail on
        // GET, same Mongo outage / same wrong password.
        assertTrue(
            sameIncident(
                "HTTP 500: {\"detail\":\"health store unavailable\"}",
                "HTTP 500: health store unavailable",
            ),
        )
        assertTrue(
            sameIncident(
                "HTTP 401: {\"detail\":\"invalid token\"}",
                "HTTP 401: invalid token",
            ),
        )
        assertFalse(sameIncident("HTTP 401: denied", "HTTP 500: boom"))
    }

    @Test
    fun `unclassifiable failures never read as one incident`() {
        // Both headline generic with different Details — suppressing one
        // would hide information, not a duplicate.
        assertFalse(sameIncident("weird sync failure", "weird summary failure"))
        assertFalse(sameIncident("", "HTTP 500: boom"))
        assertFalse(sameIncident("HTTP 500: boom", ""))
        assertFalse(sameIncident("", ""))
    }

    @Test
    fun `the nested card shows for anything but the incident already up top`() {
        assertTrue(showNestedSyncCard("HTTP 500: boom", ""))
        // Same incident already up top with its own Retry: suppressed.
        assertFalse(showNestedSyncCard("Internal Server Error", "HTTP 500: Internal Server Error"))
        // A different incident stays visible — its Details prescribe a
        // different fix (e.g. summary 401 hides nothing about sync 500).
        assertTrue(showNestedSyncCard("HTTP 500: boom", "HTTP 401: denied"))
        // Provider-side failures never share the summary's server headline,
        // so a server incident neither suppresses nor clears them.
        assertTrue(showNestedSyncCard("Permission screen unavailable", "HTTP 500: boom"))
        assertTrue(showNestedSyncCard("Health Connect unavailable on this device", "HTTP 500: boom"))
        // Nothing to card.
        assertFalse(showNestedSyncCard("", ""))
        assertFalse(showNestedSyncCard("", "HTTP 500: boom"))
    }

    @Test
    fun `a recovery clears only the incident that recovered`() {
        // Same incident, now fetching fine: the record goes with the card.
        assertEquals("", clearedSyncResult("FAILED — HTTP 500: boom", "HTTP 500: boom"))
        assertEquals("", clearedSyncResult("FAILED Internal Server Error", "HTTP 500: Internal Server Error"))
        // Real producer shapes: the envelope-wrapped POST record clears
        // against the extracted-detail summary error, and vice versa.
        assertEquals(
            "",
            clearedSyncResult(
                "FAILED — HTTP 500: {\"detail\":\"health store unavailable\"}",
                "HTTP 500: health store unavailable",
            ),
        )
        assertEquals(
            "",
            clearedSyncResult(
                "FAILED — HTTP 401: {\"detail\":\"invalid token\"}",
                "HTTP 401: invalid token",
            ),
        )
        // A sync-only failure with a healthy summary stays for the next sync
        // to overwrite — the GET says nothing about the POST.
        assertEquals(
            "FAILED — HTTP 500: boom",
            clearedSyncResult("FAILED — HTTP 500: boom", ""),
        )
        // A different incident stays too.
        assertEquals(
            "FAILED — HTTP 500: boom",
            clearedSyncResult("FAILED — HTTP 500: boom", "HTTP 401: denied"),
        )
        // Provider-side and transient records survive a server recovery, as do
        // in-flight and success results.
        assertEquals(
            "FAILED — Permission screen returned without a grant",
            clearedSyncResult("FAILED — Permission screen returned without a grant", "HTTP 500: boom"),
        )
        assertEquals(
            "FAILED — Permission screen unavailable",
            clearedSyncResult("FAILED — Permission screen unavailable", "HTTP 500: boom"),
        )
        assertEquals(
            "FAILED — Health Connect unavailable on this device",
            clearedSyncResult("FAILED — Health Connect unavailable on this device", "HTTP 500: boom"),
        )
        assertEquals(
            "FAILED — sync already in progress",
            clearedSyncResult("FAILED — sync already in progress", "HTTP 500: boom"),
        )
        assertEquals("syncing…", clearedSyncResult("syncing…", "HTTP 500: boom"))
        assertEquals("OK (200) — synced", clearedSyncResult("OK (200) — synced", "HTTP 500: boom"))
        assertEquals("", clearedSyncResult("", "HTTP 500: boom"))
    }
}
