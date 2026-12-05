package com.vishnu.agento

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * Release-asset selection (9.22.0 tag-driven releases with per-ABI APKs).
 *
 * The updater must install exactly one architecture's APK: a split for a
 * different ABI is not a fallback (the package installer rejects it, or a
 * broken app lands), so those cases assert null rather than a best guess.
 */
class UpdateManagerTest {

    private val version = "9.22.0"

    private val fullRelease = listOf(
        "agento-9.22.0-arm64-v8a-release.apk",
        "agento-9.22.0-armeabi-v7a-release.apk",
        "agento-9.22.0-x86_64-release.apk",
        "agento-9.22.0-x86-release.apk",
        "agento-9.22.0-universal-release.apk",
        // Compat copy the workflow adds for clients <= 9.21.x.
        "agento-9.22.0-release.apk",
        "agento-9.22.0-mapping.zip",
    )

    @Test
    fun `prefers the device ABI split`() {
        assertEquals(
            "agento-9.22.0-arm64-v8a-release.apk",
            UpdateManager.pickApkAsset(fullRelease, version, "arm64-v8a"),
        )
        assertEquals(
            "agento-9.22.0-armeabi-v7a-release.apk",
            UpdateManager.pickApkAsset(fullRelease, version, "armeabi-v7a"),
        )
    }

    @Test
    fun `falls back to universal when the ABI has no split`() {
        val names = fullRelease - "agento-9.22.0-arm64-v8a-release.apk"
        assertEquals(
            "agento-9.22.0-universal-release.apk",
            UpdateManager.pickApkAsset(names, version, "arm64-v8a"),
        )
        // Unknown ABI on the device: universal, never a random split.
        assertEquals(
            "agento-9.22.0-universal-release.apk",
            UpdateManager.pickApkAsset(fullRelease, version, ""),
        )
    }

    @Test
    fun `falls back to the legacy plain release name`() {
        val names = listOf("agento-9.22.0-release.apk")
        assertEquals(
            "agento-9.22.0-release.apk",
            UpdateManager.pickApkAsset(names, version, "arm64-v8a"),
        )
    }

    @Test
    fun `never installs another ABI split`() {
        val names = listOf("agento-9.22.0-x86_64-release.apk")
        assertNull(UpdateManager.pickApkAsset(names, version, "arm64-v8a"))
        // And never a non-release/debug artifact (#429).
        assertNull(
            UpdateManager.pickApkAsset(
                listOf("agento-9.22.0-arm64-v8a-debug.apk"),
                version,
                "arm64-v8a",
            ),
        )
    }

    @Test
    fun `unknown tag shape only accepts plain or universal releases`() {
        val names = listOf(
            "agento-9.22.0-arm64-v8a-release.apk",
            "agento-9.22.0-x86_64-release.apk",
        )
        assertNull(UpdateManager.pickApkAsset(names, "", "arm64-v8a"))
        assertEquals(
            "agento-9.22.0-release.apk",
            UpdateManager.pickApkAsset(names + "agento-9.22.0-release.apk", "", "arm64-v8a"),
        )
        assertNull(UpdateManager.pickApkAsset(emptyList(), version, "arm64-v8a"))
    }

    @Test
    fun `release version comes from the tag`() {
        assertEquals("9.22.0", UpdateManager.releaseVersion("agento-v9.22.0"))
        assertEquals("9.22.0", UpdateManager.releaseVersion("v9.22.0"))
        assertNull(UpdateManager.releaseVersion("nightly"))
    }
}
