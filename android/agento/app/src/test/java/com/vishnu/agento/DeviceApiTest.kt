package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** Status parsing for the "Wake up device" section (#711). */
class DeviceApiTest {

    @Test
    fun `parses active status with reason`() {
        val s = parseDeviceStatus(
            """{"active":true,"lastSeen":"2026-12-20T11:54:46Z","reason":"no wired adapter attached"}""",
        )
        assertTrue(s.active)
        assertEquals("2026-12-20T11:54:46Z", s.lastSeen)
        assertEquals("no wired adapter attached", s.reason)
    }

    @Test
    fun `older relay without reason reads blank`() {
        val s = parseDeviceStatus("""{"active":false,"lastSeen":"2026-12-20T11:54:46Z"}""")
        assertFalse(s.active)
        assertEquals("2026-12-20T11:54:46Z", s.lastSeen)
        assertEquals("", s.reason)
    }

    @Test
    fun `missing keys read as inactive and blank`() {
        val s = parseDeviceStatus("{}")
        assertFalse(s.active)
        assertEquals("", s.lastSeen)
        assertEquals("", s.reason)
    }
}
