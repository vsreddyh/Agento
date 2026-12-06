package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Inexact-alarm downgrade lives in Settings only.
 *
 * The toggle enables away on the inexact path when the exact-alarm grant
 * is missing, so the toggle sub must name its true mode. Posted
 * notifications never carry inexact copy — no per-alert badge, no late
 * warning. Pure copy — the live grant read ([canScheduleExactAlarms])
 * needs a device and stays out of this suite by design.
 */
class InexactBadgeTest {

    @Test
    fun `exact toggle sub is the bare inventory line`() {
        assertEquals(REMINDER_TOGGLE_SUB, reminderToggleSub(true))
    }

    @Test
    fun `inexact toggle sub keeps the inventory line and names the mode`() {
        val sub = reminderToggleSub(false)
        assertTrue(
            "inexact sub must keep the base text, got: $sub",
            sub.startsWith(REMINDER_TOGGLE_SUB),
        )
        assertTrue(
            "inexact sub must carry the shared badge, got: $sub",
            sub.contains(INEXACT_BADGE_SHORT),
        )
    }
}
