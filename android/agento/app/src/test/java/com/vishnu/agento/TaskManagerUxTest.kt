package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Task Manager UX helpers (#288): the list-level last-synced stamp and
 * the revision-race detector.
 */
class TaskManagerUxTest {

    @Test
    fun `no stamp before the first successful load`() {
        assertNull(formatLastSynced(0L, 1_000_000L))
        assertNull(formatLastSynced(-5L, 1_000_000L))
    }

    @Test
    fun `just synced reads just now`() {
        assertEquals("just now", formatLastSynced(1_000_000L, 1_000_000L))
        assertEquals("just now", formatLastSynced(1_000_000L, 1_059_000L))
    }

    @Test
    fun `minutes and hours`() {
        assertEquals("1m ago", formatLastSynced(0L + 1, 60_001L))
        assertEquals("2m ago", formatLastSynced(1_000_000L, 1_000_000L + 150_000L))
        assertEquals("59m ago", formatLastSynced(1_000_000L, 1_000_000L + 59 * 60_000L))
        assertEquals("1h ago", formatLastSynced(1_000_000L, 1_000_000L + 60 * 60_000L))
        assertEquals("26h ago", formatLastSynced(1_000_000L, 1_000_000L + 26 * 3_600_000L))
    }

    @Test
    fun `a future stamp never goes negative`() {
        assertEquals("just now", formatLastSynced(2_000_000L, 1_000_000L))
    }

    @Test
    fun `conflict is exactly the 409 shape the server sends`() {
        assertTrue(isConflict(RuntimeException("HTTP 409: revision mismatch")))
        assertFalse(isConflict(RuntimeException("HTTP 500: boom")))
        assertFalse(isConflict(RuntimeException("Server URL not configured")))
        assertFalse(isConflict(RuntimeException()))
    }

    // ── Background refresh (#308) ────────────────────────────────────────────

    @Test
    fun `a row mid-exit survives the refresh that lands during its animation`() {
        // The server drops a completed task the moment it is done, so the
        // fresh page no longer lists `a` — but its leave animation is still
        // running and it has to stay on screen for it.
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "b")),
            previous = listOf(ServerTask(id = "a"), ServerTask(id = "b")),
            protectedIds = setOf("a"),
        )
        assertEquals(listOf("a", "b"), merged.map { it.id })
    }

    @Test
    fun `a carried row keeps its place, not the end of the list`() {
        // `b` is the one leaving, mid-list: it must not jump to the bottom for
        // the ~220ms it has left (nor reorder neighbours whose sort keys tie).
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "a"), ServerTask(id = "c")),
            previous = listOf(ServerTask(id = "a"), ServerTask(id = "b"), ServerTask(id = "c")),
            protectedIds = setOf("b"),
        )
        assertEquals(listOf("a", "b", "c"), merged.map { it.id })
    }

    @Test
    fun `several carried rows stay in their original order`() {
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "c")),
            previous = listOf(ServerTask(id = "a"), ServerTask(id = "b"), ServerTask(id = "c")),
            protectedIds = setOf("a", "b"),
        )
        assertEquals(listOf("a", "b", "c"), merged.map { it.id })
    }

    @Test
    fun `a carried index past the end of the fresh page is clamped`() {
        // `c` sat at index 2 but the fresh page is only one row long — it goes
        // at the end rather than out of range.
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "a")),
            previous = listOf(ServerTask(id = "a"), ServerTask(id = "b"), ServerTask(id = "c")),
            protectedIds = setOf("c"),
        )
        assertEquals(listOf("a", "c"), merged.map { it.id })
    }

    @Test
    fun `a row whose exit already finished is not resurrected`() {
        // protected set here as it is when the response lands, after the row
        // was dropped: an empty set means nothing is carried over.
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "b")),
            previous = listOf(ServerTask(id = "a"), ServerTask(id = "b")),
            protectedIds = emptySet(),
        )
        assertEquals(listOf("b"), merged.map { it.id })
    }

    @Test
    fun `a refresh does not duplicate a row the server still lists`() {
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "a")),
            previous = listOf(ServerTask(id = "a")),
            protectedIds = setOf("a"),
        )
        assertEquals(listOf("a"), merged.map { it.id })
    }

    @Test
    fun `a plain refresh is just the fresh page`() {
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "x")),
            previous = listOf(ServerTask(id = "y")),
            protectedIds = emptySet(),
        )
        assertEquals(listOf("x"), merged.map { it.id })
    }

    // ── Rapid triage (#635) ──────────────────────────────────────────────────

    @Test
    fun `a row with a request in flight keeps the local version`() {
        // The page was read before the edit reached the server: its copy is
        // the pre-edit row, and taking it would undo the edit on screen.
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "a", name = "old")),
            previous = listOf(ServerTask(id = "a", name = "new")),
            protectedIds = setOf("a"),
        )
        assertEquals(listOf("new"), merged.map { it.name })
    }

    @Test
    fun `a row whose delete is in flight stays gone even though the page lists it`() {
        // The delete removed it locally; the page predates the delete, so its
        // copy must not come back — and there is no local row to carry.
        val merged = mergeRefresh(
            fresh = listOf(ServerTask(id = "a"), ServerTask(id = "b")),
            previous = listOf(ServerTask(id = "b")),
            protectedIds = setOf("a"),
        )
        assertEquals(listOf("b"), merged.map { it.id })
    }

    @Test
    fun `a page that went out before a mutation landed is discarded`() {
        // Complete A started the refetch; complete B landed while it was in
        // flight, so the page still lists B as open. Applying it would
        // resurrect B, so it is dropped and fetched again.
        assertTrue(isStalePage(requestedGeneration = 3, currentGeneration = 4))
    }

    @Test
    fun `a page that went out after the mutation landed is applied`() {
        assertFalse(isStalePage(requestedGeneration = 4, currentGeneration = 4))
    }

    @Test
    fun `a filter only lists the rows it can show`() {
        // The busy-row guard asks this before keeping a local row over the
        // page, so a row from another filter can never be carried in.
        val open = ServerTask(id = "a")
        val done = ServerTask(id = "b", completedAt = "2026-01-01T00:00:00Z")
        assertTrue(ServerTaskFilter.Open.lists(open))
        assertFalse(ServerTaskFilter.Open.lists(done))
        assertFalse(ServerTaskFilter.Done.lists(open))
        assertTrue(ServerTaskFilter.Done.lists(done))
        assertTrue(ServerTaskFilter.All.lists(open))
        assertTrue(ServerTaskFilter.All.lists(done))
    }

    @Test
    fun `a mutation only drops its row where the row does not belong`() {
        // A completed row still belongs on Done/All, a reopened row on
        // Open/All — only a delete drops it everywhere. The guard protects a
        // locally-removed row exactly on the filters it no longer belongs to,
        // so a filter switch mid-flight keeps the row instead of losing it.
        assertFalse(PendingMutation.Keep.dropsRowFrom(ServerTaskFilter.Open))
        assertFalse(PendingMutation.Keep.dropsRowFrom(ServerTaskFilter.Done))
        assertFalse(PendingMutation.Keep.dropsRowFrom(ServerTaskFilter.All))
        assertTrue(PendingMutation.Resolve.dropsRowFrom(ServerTaskFilter.Open))
        assertFalse(PendingMutation.Resolve.dropsRowFrom(ServerTaskFilter.Done))
        assertFalse(PendingMutation.Resolve.dropsRowFrom(ServerTaskFilter.All))
        assertFalse(PendingMutation.Reopen.dropsRowFrom(ServerTaskFilter.Open))
        assertTrue(PendingMutation.Reopen.dropsRowFrom(ServerTaskFilter.Done))
        assertFalse(PendingMutation.Reopen.dropsRowFrom(ServerTaskFilter.All))
        assertTrue(PendingMutation.Remove.dropsRowFrom(ServerTaskFilter.Open))
        assertTrue(PendingMutation.Remove.dropsRowFrom(ServerTaskFilter.Done))
        assertTrue(PendingMutation.Remove.dropsRowFrom(ServerTaskFilter.All))
    }

    @Test
    fun `bulk verbs map to what they do to the row`() {
        assertEquals(PendingMutation.Resolve, pendingMutationForVerb("complete"))
        assertEquals(PendingMutation.Resolve, pendingMutationForVerb("skip"))
        assertEquals(PendingMutation.Reopen, pendingMutationForVerb("reopen"))
        assertEquals(PendingMutation.Remove, pendingMutationForVerb("delete"))
        assertEquals(PendingMutation.Keep, pendingMutationForVerb("update"))
        assertEquals(PendingMutation.Keep, pendingMutationForVerb("duplicate"))
    }
}
