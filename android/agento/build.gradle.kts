plugins {
    // Compose 1.12 (and Miuix) require AGP 9.1+ and compileSdk 37. 9.5.3 is
    // the current stable line; it needs Gradle 9.6.0 (wrapper is pinned to it).
    id("com.android.application") version "9.5.3" apply false
    // AGP 9 compiles Kotlin itself (built-in Kotlin), so the old
    // `org.jetbrains.kotlin.android` plugin is gone. Built-in Kotlin starts
    // from KGP 2.2.10 and aligns to any Kotlin plugin declared here, so these
    // two 2.4.x compiler plugins pull KGP 2.4.21 in — the version the Miuix
    // and markdown-renderer releases are built with.
    id("org.jetbrains.kotlin.plugin.compose") version "2.4.21" apply false
    id("org.jetbrains.kotlin.plugin.serialization") version "2.4.21" apply false
}
