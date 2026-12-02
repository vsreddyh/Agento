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
        assertTrue(isHealthConnectFailure("Health Connect isn't responding"))
        assertFalse(isHealthConnectFailure("HTTP 500: boom"))
        assertFalse(isHealthConnectFailure(""))
    }

    @Test
    fun `the nested card shows only for a server failure with no summary error`() {
        assertTrue(showNestedSyncCard("HTTP 500: boom", ""))
        // Same incident already up top with its own Retry: suppressed.
        assertFalse(showNestedSyncCard("HTTP 500: boom", "HTTP 500: boom"))
        // Provider-side text never reaches a card either way.
        assertFalse(showNestedSyncCard("Health Connect isn't responding", ""))
        assertFalse(showNestedSyncCard("Health Connect isn't responding", "HTTP 500: boom"))
        // Nothing to card.
        assertFalse(showNestedSyncCard("", ""))
        assertFalse(showNestedSyncCard("", "HTTP 500: boom"))
    }
}
