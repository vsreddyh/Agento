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
        // The summary GET wraps the body ("HTTP 500: <body>") while the sync
        // POST records it bare — raw equality never matches, the headline does.
        assertTrue(sameIncident("Internal Server Error", "HTTP 500: Internal Server Error"))
        assertTrue(sameIncident("HTTP 503: maintenance", "HTTP 503: maintenance window"))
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
