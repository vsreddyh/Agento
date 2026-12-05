plugins {
    // AGP 9 has built-in Kotlin support; the standalone kotlin-android
    // plugin is neither needed nor compatible with its new DSL.
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

// Single source of truth: android/agento/VERSION. No fallbacks — a missing
// or malformed file fails the build instead of shipping a stale version.
// versionCode derives from semver so it rises with every bump (segments < 1000).
val appVersion: String = rootProject.file("VERSION").readText().trim().also {
    require(it.matches(Regex("""\d+\.\d+\.\d+"""))) {
        "VERSION must hold MAJOR.MINOR.PATCH, got '$it'"
    }
}
val appVersionCode: Int = appVersion.split(".").map(String::toInt).let { (maj, min, pat) ->
    require(maj < 1000 && min < 1000 && pat < 1000) {
        "VERSION segments must each be < 1000, got '$appVersion'"
    }
    maj * 1000000 + min * 1000 + pat
}

android {
    namespace = "com.vishnu.agento"
    // Compose 1.12 and Miuix are compiled against API 37, so the app must
    // compile against it too (AGP 9.1+ required; AGP 8.13 tops out at 36).
    // AGP 9's new DSL takes the version through the compileSdk block.
    compileSdk {
        version = release(37)
    }

    defaultConfig {
        applicationId = "com.vishnu.agento"
        minSdk = 28
        targetSdk = 35
        // Version comes ONLY from android/agento/VERSION (no fallback — a
        // missing or malformed file fails fast). versionCode is derived from
        // semver (MAJOR*1000000 + MINOR*1000 + PATCH) so it always increases
        // with every bump and no CI build number is needed anywhere.
        // Constraint: each segment must be < 1000.
        versionCode = appVersionCode
        versionName = appVersion
    }

    // Per-ABI APKs (like Daily_Gita): a phone downloads only its own
    // architecture instead of a universal APK carrying all four. The
    // universal APK stays on for devices whose ABI is unknown and for
    // clients from before splits — the release job publishes it under the
    // old `agento-<version>-release.apk` name too, so an installed 9.21.x
    // can still find an installable update (it only looks for "release").
    // Splits are APK-only here: this workflow never builds a bundle, so
    // the bundle+splits shrinkResources incompatibility cannot bite.
    splits {
        abi {
            isEnable = true
            reset()
            include("arm64-v8a", "armeabi-v7a", "x86_64", "x86")
            isUniversalApk = true
        }
    }

    signingConfigs {
        create("release") {
            // Stable signature is REQUIRED for auto-updates: Android rejects
            // an update signed with a different key. Provide a committed
            // keystore via repo secrets (see android-apk.yml); the generated
            // debug keystore fallback is for PR/ephemeral builds only.
            val keystorePath = System.getenv("KEYSTORE_PATH")
                ?: (System.getProperty("user.home") + "/.android/debug.keystore")
            storeFile = file(keystorePath)
            // takeUnless: unset GitHub secrets arrive as empty strings, not null.
            storePassword = System.getenv("KEYSTORE_PASSWORD").takeUnless { it.isNullOrEmpty() } ?: "android"
            keyAlias = System.getenv("KEY_ALIAS").takeUnless { it.isNullOrEmpty() } ?: "androiddebugkey"
            keyPassword = System.getenv("KEY_PASSWORD").takeUnless { it.isNullOrEmpty() } ?: "android"
        }
    }

    buildTypes {
        release {
            // 9.21.4 core fix. The 9.21.0 device logcat names the crash:
            // NoSuchMethodException androidx.work.impl.WorkDatabase_Impl.<init>
            // via WorkManagerInitializer in androidx.startup init — R8 code
            // shrinking strips the generated impl's no-arg constructor,
            // which Room instantiates reflectively. proguard-rules.pro now
            // keeps <init>() on every RoomDatabase, so full shrinking
            // (code + resources, the 9.21.0 shape) returns behind the rule.
            // Resource shrinking is excluded as a contributor by mechanism,
            // not by test: it strips res/ files and cannot remove a
            // constructor — only code shrinking can produce this trace. If
            // 9.21.4 still closes, the trace (not the config) says what next.
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro",
            )
            signingConfig = signingConfigs.getByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    buildFeatures {
        compose = true
    }
}

// Built-in Kotlin defaults jvmTarget to compileOptions.targetCompatibility,
// but pinning it keeps the Kotlin and Java targets from drifting apart.
kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

// APKs carry the project name + version so downloads and Release assets are
// self-describing: agento-0.3.0-arm64-v8a.apk per ABI, plus
// agento-0.3.0-universal.apk. IMPORTANT: release splits deliberately do NOT
// contain the word "release". Clients <= 9.21.x pick the first ".apk" asset
// whose name contains "release" and GitHub does not guarantee asset order, so
// the only "release"-named asset on a release is the compat copy
// agento-<version>-release.apk (universal bytes) — an old client can never
// land on another ABI's split. AGP 9 removed the legacy `applicationVariants`
// API; `androidComponents` is its replacement and its public
// `outputFileName` property is settable from Kotlin DSL (the ABI is exposed
// through `output.filters`).
androidComponents {
    onVariants { variant ->
        variant.outputs.forEach { output ->
            val abi = output.filters.firstOrNull {
                it.filterType == com.android.build.api.variant.FilterConfiguration.FilterType.ABI
            }?.identifier
            val abiSegment = abi ?: "universal"
            // Release omits the variant suffix (see above); debug keeps it so
            // a debug APK is never mistakable for a release artifact.
            val suffix = if (variant.buildType == "release") "" else "-${variant.buildType}"
            output.outputFileName.set("agento-$appVersion-$abiSegment$suffix.apk")
        }
    }
}

dependencies {
    // Compose 1.12.1 (material3 1.4.0). The Miuix design system (HyperOS)
    // and the markdown renderer both target this line, so the BOM, the
    // Kotlin compiler (2.4.21) and every Compose consumer move together.
    val composeBom = platform("androidx.compose:compose-bom:2026.09.00")
    implementation(composeBom)

    // #650: activity MUST stay >= 1.12 (enforced by the strictly floor
    // below, not just this comment — a bare version pin would let a future
    // edit silently reintroduce the crash). 1.12 is where ComponentActivity
    // implements NavigationEventDispatcherOwner; Miuix OverlayDialog installs
    // a NavigationBackHandler unconditionally, and on 1.9.3 no view-tree
    // owner exists so every dialog crashed on open.
    implementation("androidx.activity:activity-compose:1.12.4") {
        version {
            strictly("[1.12,)")
        }
    }
    implementation("androidx.compose.material3:material3")
    // Icon versions come from the BOM (1.7.8 in this BOM line — verified in
    // the published BOM pom, which still manages both artifacts). Core holds
    // the common set; extended holds
    // MenuBook/Description/Tune/History/Folder/Alarm.
    implementation("androidx.compose.material:material-icons-core")
    implementation("androidx.compose.material:material-icons-extended")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-tooling-preview")
    debugImplementation("androidx.compose.ui:ui-tooling")
    // Lifecycle group rides with activity (activity-compose 1.12.4 pulls
    // lifecycle 2.9.4 transitively — staying on 2.8.7 would mix minor lines
    // in one graph, #650 review).
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.9.4")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.4")

    implementation("androidx.health.connect:connect-client:1.1.0")

    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.7.3")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")

    // Markdown chat bubbles (assistant messages). 0.46.0 is the release that
    // targets Compose 1.12.x + Kotlin 2.4.21, i.e. exactly this BOM and
    // compiler — bump together with the BOM.
    implementation("com.mikepenz:multiplatform-markdown-renderer-android:0.46.0")
    implementation("com.mikepenz:multiplatform-markdown-renderer-m3-android:0.46.0")

    // Miuix (HyperOS) design system (#623): core components + preference
    // rows (Settings hub/selectors). 0.9.4 pairs with this BOM's Compose
    // 1.12 / Kotlin 2.4.21 — bump together with the BOM.
    implementation("top.yukonga.miuix.kmp:miuix-ui-android:0.9.4")
    implementation("top.yukonga.miuix.kmp:miuix-preference-android:0.9.4")

    // Charts (Home page, #632 Phase E): Vico 2.5.2 compose + core, the
    // verified pick — Kotlin 2.4.0 build, pairs with this BOM line.
    implementation("com.patrykandpatrick.vico:compose:2.5.2")
    implementation("com.patrykandpatrick.vico:core:2.5.2")

    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.work:work-runtime-ktx:2.10.0")

    // Unit tests (#162). Plain JUnit4 on the JVM: every rule these cover is a
    // pure function, so nothing here needs Robolectric, an emulator, or a
    // device — which is the only reason the suite can gate a merge cheaply.
    testImplementation("junit:junit:4.13.2")
    // The real org.json, because the android.jar on the unit-test classpath has every
    // org.json method stubbed to throw "not mocked".
    //
    // This cost a confusing debugging round on #214: `readSseStream` wraps each frame
    // in `runCatching`, so the stubbed throw was swallowed and the parse looked like it
    // was dropping good frames — empty text, zero tool-progress events, no error frame.
    // The `[DONE]` check still worked, because that one is a plain string compare and
    // touches no JSON, so the failure had a shape that read as a parser bug rather than
    // a missing dependency.
    //
    // Any test that exercises code parsing JSON needs this. Tests that only exercise
    // pure functions do not, which is why the suite went a long time without it.
    testImplementation("org.json:json:20231013")
}
