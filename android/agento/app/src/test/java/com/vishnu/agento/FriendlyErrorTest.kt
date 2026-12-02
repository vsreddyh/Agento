package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Issue #430: all-dropped pages render the drop message through
 * [ErrorCard], which headlines [friendlyError]. The count must lead —
 * hiding it behind Details reintroduces the silent shrink.
 */
class FriendlyErrorTest {

    @Test
    fun `shape errors headline the mismatch`() {
        assertEquals(
            "The server sent a response this app doesn't understand",
            friendlyError("Unexpected response shape").title,
        )
        assertTrue(friendlyError("Unexpected response shape").nextStep.contains("About → Version"))
    }

    @Test
    fun `drop counts headline the raw count`() {
        assertEquals(
            "3 tasks could not be parsed",
            friendlyError(taskDropMessage(3)).title,
        )
    }

    @Test
    fun `drop next step points at the Version card`() {
        assertTrue(friendlyError(taskDropMessage(2)).nextStep.contains("About → Version"))
    }

    @Test
    fun `unrelated failures still read generic`() {
        assertEquals(
            "Something went wrong",
            friendlyError("weird opaque failure").title,
        )
    }

    @Test
    fun `gone paths read as gone, not as an outdated app`() {
        val gone = friendlyError("HTTP 404: not found")
        assertEquals("That is no longer on the server", gone.title)
        assertTrue(gone.nextStep.contains("Refresh"))
    }

    @Test
    fun `broken parent chain reads as gone too`() {
        val gone = friendlyError("HTTP 400: invalid path")
        assertEquals("That is no longer on the server", gone.title)
        assertTrue(gone.nextStep.contains("Refresh"))
    }

    @Test
    fun `unknown routes still point at the Version card`() {
        val route = friendlyError("HTTP 404: 404 page not found")
        assertTrue(route.nextStep.contains("About → Version"))
    }

    @Test
    fun `folder delete refusal keeps its VPS guidance`() {
        val folder = friendlyError("HTTP 400: not a file: folders are cleared on the VPS, not here")
        assertEquals("Folders can't be deleted here", folder.title)
        assertTrue(folder.nextStep.contains("VPS"))
    }

    @Test
    fun `setup next-steps name the Connection section`() {
        assertTrue(friendlyError("Server URL not configured").nextStep.contains("Settings → Connection"))
        assertTrue(friendlyError("HTTP 401: unauthorized").nextStep.contains("Settings → Connection"))
    }

    @Test
    fun `health pre-Phase-C 404 names the server update, not the app`() {
        val stale = friendlyError("This health endpoint needs a newer server — update the server, then retry.")
        assertEquals("Something went wrong", stale.title)
        assertTrue(stale.nextStep.contains("Details below"))
    }

    @Test
    fun `permission screen failures headline permission even when unavailable`() {
        // "unavailable" used to route these into the 5xx arm (#643): a grant
        // flow headlined as a server problem, with wait-and-retry guidance.
        assertEquals("Permission needed", friendlyError("Permission screen unavailable").title)
        assertEquals("Permission needed", friendlyError("Permission screen returned without a grant").title)
    }

    @Test
    fun `device-side unavailable never reads as a server problem`() {
        // The Health Connect platform strings share no headline with any
        // server incident, so no server recovery clears or suppresses them.
        assertEquals("Something went wrong", friendlyError("Health Connect unavailable on this device").title)
    }

    @Test
    fun `classification ignores the device locale`() {
        // tr lowercases "I" to "ı", which used to reroute "INTERNAL ERROR" to
        // generic (#643). Pin it under an explicit locale so any machine
        // covers it, not just tr-locale CI. ("Internal Server Error" is
        // covered by the 5xx arm's "server error" needle either way.)
        val previous = java.util.Locale.getDefault()
        try {
            java.util.Locale.setDefault(java.util.Locale("tr", "TR"))
            assertEquals("Server had a problem", friendlyError("INTERNAL ERROR: disk failed").title)
            assertEquals("Server had a problem", friendlyError("Internal Server Error").title)
            assertEquals("Server had a problem", friendlyError("HTTP 500: Internal Server Error").title)
        } finally {
            java.util.Locale.setDefault(previous)
        }
    }
}
