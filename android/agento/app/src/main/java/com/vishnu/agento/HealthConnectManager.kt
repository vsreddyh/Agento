package com.vishnu.agento

import android.content.Context
import android.util.Log
import androidx.activity.result.ActivityResultLauncher
import androidx.health.connect.client.HealthConnectClient
import androidx.health.connect.client.permission.HealthPermission
import androidx.health.connect.client.records.ActiveCaloriesBurnedRecord
import androidx.health.connect.client.records.DistanceRecord
import androidx.health.connect.client.records.ExerciseSessionRecord
import androidx.health.connect.client.records.SleepSessionRecord
import androidx.health.connect.client.records.StepsRecord
import androidx.health.connect.client.records.TotalCaloriesBurnedRecord
import androidx.health.connect.client.request.AggregateRequest
import androidx.health.connect.client.request.ReadRecordsRequest
import androidx.health.connect.client.time.TimeRangeFilter
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.time.Duration
import java.time.Instant

/**
 * Reads health data from Health Connect and shapes it into [HealthSyncPayload]
 * for upload. All reads run on Dispatchers.IO. A missing/unusable client
 * degrades to empty results (never throws), but those are a transport floor,
 * not data: callers MUST check [available] first and report a missing
 * client as unavailable (#435) — disambiguating transient (SDK AVAILABLE,
 * retry) from absent (install/update) via [availabilityStatus] — never as
 * an empty day or a denial.
 */
class HealthConnectManager(context: Context) {

    /** Null when Health Connect is missing/unusable. Callers must NOT read
     * null as "no data" (#435): [available] exists so an absent platform is
     * reported as unavailable, never as an empty day. */
    private val client: HealthConnectClient? = runCatching {
        HealthConnectClient.getOrCreate(context)
    }.getOrNull()

    /** True when the Health Connect client exists on this device. False
     * means no usable client — either an absent platform OR a transient
     * build failure (provider IPC crash: SDK AVAILABLE, `getOrCreate`
     * threw) — never a statement about the user's data (#435): an empty
     * day, an absent platform and a dead client are three different facts.
     * Disambiguate with [availabilityStatus]: AVAILABLE + !available is a
     * transient retry, anything else is install/update (#471 review). */
    val available: Boolean get() = client != null

    /** Static helpers: permission set, install diagnostics, timestamp format. */
    companion object {
        private const val TAG = "HealthConnectManager"

        const val HEALTH_CONNECT_PACKAGE = "com.google.android.apps.healthdata"

        /** Every Health Connect permission the app needs (must mirror the manifest). */
        val PERMISSIONS = setOf(
            HealthPermission.getReadPermission(StepsRecord::class),
            HealthPermission.getReadPermission(ActiveCaloriesBurnedRecord::class),
            HealthPermission.getReadPermission(TotalCaloriesBurnedRecord::class),
            HealthPermission.getReadPermission(DistanceRecord::class),
            HealthPermission.getReadPermission(SleepSessionRecord::class),
            HealthPermission.getReadPermission(ExerciseSessionRecord::class),
        )

        /** Whether [granted] includes the Steps read — the one permission the
         * sync aggregates and the freshness probe both need (#672 review).
         * An any-grant check reads Sleep-only as healthy while every step
         * read throws, so no gate answers "can we sync?" with any-grant.
         * Steps is necessary everywhere but sufficient only for the
         * freshness probe (which reads Steps alone): the sync itself
         * aggregates every type in [PERMISSIONS], so it gates on
         * [hasFullGrant] — a denied Sleep would otherwise throw out of
         * `readSleep` and fail the whole run past the gate. */
        fun hasStepsGrant(granted: Set<String>): Boolean =
            granted.contains(HealthPermission.getReadPermission(StepsRecord::class))

        /** Whether [granted] covers every permission the sync aggregates
         * (#672 review, round 13): the gate for `syncOnce`, the UI grant
         * state and both grant-result checks. Partial grants read as
         * ungranted — a granted-Steps-but-denied-Sleep run would otherwise
         * throw out of the Sleep read and FAILED with provider text and no
         * next step. */
        fun hasFullGrant(granted: Set<String>): Boolean =
            granted.containsAll(PERMISSIONS)

        /** Maps the Health Connect SDK status to the app's availability enum. */
        fun availabilityStatus(context: Context): HealthConnectAvailability =
            when (HealthConnectClient.getSdkStatus(context)) {
                HealthConnectClient.SDK_UNAVAILABLE -> HealthConnectAvailability.UNAVAILABLE
                HealthConnectClient.SDK_UNAVAILABLE_PROVIDER_UPDATE_REQUIRED ->
                    HealthConnectAvailability.UPDATE_REQUIRED
                else -> HealthConnectAvailability.AVAILABLE
            }

        /** Human-readable Health Connect install state for the Health section. */
        fun healthConnectPackageInfo(context: Context): String {
            return try {
                val pm = context.packageManager
                val info = pm.getPackageInfo(HEALTH_CONNECT_PACKAGE, 0)
                "installed v${info.versionName}, enabled=${info.applicationInfo?.enabled}"
            } catch (e: Exception) {
                "NOT installed"
            }
        }

        fun playStoreUrl(): String =
            "https://play.google.com/store/apps/details?id=$HEALTH_CONNECT_PACKAGE"
    }

    /** Currently granted permissions (subset of [PERMISSIONS]). Empty when
     * the client is missing — check [available] first (#435), or an absent
     * platform reads as "permissions not granted". */
    suspend fun grantedPermissions(): Set<String> {
        val c = client ?: return emptySet()
        return withContext(Dispatchers.IO) {
            c.permissionController.getGrantedPermissions()
        }
    }

    /** Launches the system permission sheet; false only if the launch itself fails. */
    fun requestPermissions(
        launcher: ActivityResultLauncher<Set<String>>,
        permissions: Set<String> = PERMISSIONS,
    ): Boolean {
        return runCatching { launcher.launch(permissions) }
            .onFailure { Log.e(TAG, "permission launch failed", it) }
            .isSuccess
    }

    /** Opens the Health Connect manage-data screen (fallback when rationale isn't enough). */
    fun openHealthConnectSettings(context: Context) {
        runCatching {
            context.startActivity(HealthConnectClient.getHealthConnectManageDataIntent(context))
        }.onFailure { Log.e(TAG, "open HC settings failed", it) }
    }

    /**
     * Up to one day payload per non-empty IST day, oldest first, for the
     * newest [days] days (30 on first install, a small rolling window
     * afterwards) — plus a single entries-only carrier when the window
     * holds sessions but no scalars, and overflow carriers when sessions
     * exceed the day payloads' capacity (see below).
     *
     * Re-reading a window every run is what makes a late Health Connect write
     * recoverable (#672): the watch's companion app can flush a day late, and
     * a today-only read leaves that record behind forever even though Health
     * Connect holds it. Months of "steps missing for a day" were exactly this.
     * Re-sending is free on the server — the day's scalars upsert, sleep
     * entries dedupe by (day, start, minutes) and workouts by (day, type,
     * minutes, kcal) — so the same window overlapping itself run after run
     * costs nothing but a repeat.
     *
     * Days with nothing to say are dropped rather than posted: an empty
     * payload writes nothing server-side, so posting it is pure noise.
     *
     * Sessions ride along in ≤100-entry chunks — the server caps a batch at
     * 100 sleeps + 100 workouts and 422s the whole payload past that, so a
     * 30-day backfill posting a month of sessions on one payload would wedge
     * itself: the newest payload 422s, `first_sync_done` never lands, and
     * every retry re-posts the same oversized payload. Chunks fill day
     * payloads newest-first (oldest-first posting then lands day scalars
     * before their sessions); overflow becomes entries-only payloads, which
     * the server files by each entry's own timestamps without touching day
     * scalars.
     *
     * A missing client yields an empty list — a transport floor, not a week
     * with no data. Check [available] first (#435).
     */
    suspend fun collectDays(days: Int = 30): List<HealthSyncPayload> {
        val c = client ?: return emptyList()
        return withContext(Dispatchers.IO) {
            val now = Instant.now()
            val windows = istDayWindows(now, days)
            if (windows.isEmpty()) return@withContext emptyList()
            val sleep = readSleep(c, windows.first().start, now)
            val workouts = readWorkouts(c, windows.first().start, now)
            // Scalars per day; days with neither are dropped here — sessions
            // join below, so a session-only day still posts.
            val payloads = windows.mapNotNull { window ->
                if (window.end <= window.start) return@mapNotNull null
                val steps = aggregateSteps(c, window.start, window.end)
                val calories = aggregateActiveCalories(c, window.start, window.end)
                if (steps == null && calories == null) return@mapNotNull null
                HealthSyncPayload(syncedAtIso = window.stamp, steps = steps, activeCaloriesKcal = calories)
            }.toMutableList()
            if (payloads.isEmpty() && sleep.isEmpty() && workouts.isEmpty()) return@withContext emptyList()
            if (payloads.isEmpty()) {
                // Sessions with no day scalars at all still need a carrier:
                // entries-only, filed by each entry's own timestamps.
                payloads.add(HealthSyncPayload(syncedAtIso = now.toString()))
            }
            var s = 0
            var w = 0
            // Fill day payloads newest-first, one ≤100 chunk of each per
            // payload — the server's per-batch cap.
            for (i in payloads.indices.reversed()) {
                if (s >= sleep.size && w >= workouts.size) break
                val sEnd = minOf(s + 100, sleep.size)
                val wEnd = minOf(w + 100, workouts.size)
                payloads[i] = payloads[i].copy(
                    sleep = sleep.subList(s, sEnd).toList(),
                    workouts = workouts.subList(w, wEnd).toList(),
                )
                s = sEnd
                w = wEnd
            }
            // Overflow past what the day payloads hold becomes entries-only
            // payloads stamped now — scalars untouched server-side.
            while (s < sleep.size || w < workouts.size) {
                val sEnd = minOf(s + 100, sleep.size)
                val wEnd = minOf(w + 100, workouts.size)
                payloads.add(
                    HealthSyncPayload(
                        syncedAtIso = now.toString(),
                        sleep = sleep.subList(s, sEnd).toList(),
                        workouts = workouts.subList(w, wEnd).toList(),
                    )
                )
                s = sEnd
                w = wEnd
            }
            payloads
        }
    }

    /**
     * End time of the newest step record in the last [days] days, or null
     * when Health Connect has no steps in the window. This is the
     * watch-freshness signal (#672): it answers "when did the watch last
     * actually deliver data?" instead of the sync card's "when did Agento
     * last POST?", which keeps saying "synced 12 minutes ago" while every
     * day is empty. The window matches the first-install backfill so a
     * returning watch is still inside it; a stall older than that leans on
     * the stored `watch_data_at` instead (see [effectiveStaleHours]), so the
     * nudge never freezes silent just because the probe came back empty.
     */
    suspend fun newestStepAt(days: Int = 30): Instant? {
        val c = client ?: return null
        return withContext(Dispatchers.IO) {
            val now = Instant.now()
            val records = c.readRecords(
                ReadRecordsRequest(
                    recordType = StepsRecord::class,
                    timeRangeFilter = TimeRangeFilter.between(now.minusSeconds(days * 86400L), now),
                    ascendingOrder = false,
                    pageSize = 1,
                )
            ).records
            records.maxOfOrNull { it.endTime }
        }
    }

    /** Total steps in [start, end] via an aggregate query (null = no data). */
    private suspend fun aggregateSteps(client: HealthConnectClient, start: Instant, end: Instant): Long? {
        val response = client.aggregate(
            AggregateRequest(
                metrics = setOf(StepsRecord.COUNT_TOTAL),
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        )
        return response[StepsRecord.COUNT_TOTAL]
    }

    /** Active calories in kcal in [start, end] (excludes basal metabolic rate). */
    private suspend fun aggregateActiveCalories(client: HealthConnectClient, start: Instant, end: Instant): Double? {
        val response = client.aggregate(
            AggregateRequest(
                metrics = setOf(ActiveCaloriesBurnedRecord.ACTIVE_CALORIES_TOTAL),
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        )
        return response[ActiveCaloriesBurnedRecord.ACTIVE_CALORIES_TOTAL]?.inKilocalories
    }

    /** Sleep sessions in [start, end] with per-stage minute counts. */
    private suspend fun readSleep(client: HealthConnectClient, start: Instant, end: Instant): List<SleepEntry> {
        val records = client.readRecords(
            ReadRecordsRequest(
                recordType = SleepSessionRecord::class,
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        )
        return records.records.map { record ->
            val stageCounts = record.stages.groupingBy { it.stage }
                .eachCount()
                .mapKeys { (stageInt, _) -> sleepStageName(stageInt) }
                .mapValues { (_, count) -> count.toLong() }
            SleepEntry(
                startIso = record.startTime.toString(),
                endIso = record.endTime.toString(),
                totalMinutes = Duration
                    .between(record.startTime, record.endTime).toMinutes(),
                stages = stageCounts,
            )
        }
    }

    /** Exercise sessions enriched with distance + calories joined by record id. */
    private suspend fun readWorkouts(client: HealthConnectClient, start: Instant, end: Instant): List<WorkoutEntry> {
        val sessions = client.readRecords(
            ReadRecordsRequest(
                recordType = ExerciseSessionRecord::class,
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        ).records

        val distanceBySession = readDistanceAggregates(client, start, end)
        val caloriesBySession = readCaloriesAggregates(client, start, end)

        return sessions.map { session ->
            WorkoutEntry(
                startIso = session.startTime.toString(),
                endIso = session.endTime.toString(),
                title = session.title ?: "Workout",
                type = session.exerciseType.toString(),
                distanceMeters = distanceBySession[session.metadata.id],
                caloriesKcal = caloriesBySession[session.metadata.id],
            )
        }
    }

    /** Distance records keyed by session id for the workout join. */
    private suspend fun readDistanceAggregates(client: HealthConnectClient, start: Instant, end: Instant): Map<String, Double> {
        val records = client.readRecords(
            ReadRecordsRequest(
                recordType = DistanceRecord::class,
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        ).records
        return records.associate { it.metadata.id to it.distance.inMeters }
    }

    /** Total-calories records keyed by session id for the workout join. */
    private suspend fun readCaloriesAggregates(client: HealthConnectClient, start: Instant, end: Instant): Map<String, Double> {
        val records = client.readRecords(
            ReadRecordsRequest(
                recordType = TotalCaloriesBurnedRecord::class,
                timeRangeFilter = TimeRangeFilter.between(start, end),
            )
        ).records
        return records.associate { it.metadata.id to it.energy.inKilocalories }
    }
}

/**
 * One IST calendar day's read window (#672): the instant range to
 * aggregate over, plus the stamp that files it server-side.
 *
 * [stamp] is noon IST, not midnight: the server buckets scalars onto the IST
 * date of `syncedAtIso` (health-api `localDate`), so any instant inside the
 * day works — noon is the one furthest from both boundaries, so no rounding
 * or inclusivity difference can move it to a neighbouring date. It is also
 * never in the future (today's window before noon stamps `now`), because the
 * stamp is what the ledger claims the sync happened at. The old code
 * aggregated a UTC day and stamped it with `now`, which filed everything
 * taken before 05:30 IST under the previous day.
 */
internal data class DayWindow(
    /** The IST calendar date this window covers, `YYYY-MM-DD`. */
    val day: String,
    val start: Instant,
    val end: Instant,
    val stamp: String,
)

/**
 * The newest [days] IST calendar days ending on [now]'s IST date, oldest
 * first, with today's window clipped at [now]. Pure so the day arithmetic —
 * which is the whole bug this fixes — is testable without a device.
 * Fewer than one day, or [now] exactly at an IST midnight, still yields
 * [days] windows; a window never runs backwards.
 */
internal fun istDayWindows(now: Instant, days: Int): List<DayWindow> {
    if (days <= 0) return emptyList()
    val today = now.atZone(IST).toLocalDate()
    return (days - 1 downTo 0).map { back ->
        val day = today.minusDays(back.toLong())
        val start = day.atStartOfDay(IST).toInstant()
        val end = minOf(day.plusDays(1).atStartOfDay(IST).toInstant(), now)
        val noon = day.atTime(12, 0).atZone(IST).toInstant()
        DayWindow(
            day = day.toString(),
            start = start,
            end = end,
            stamp = minOf(noon, end).toString(),
        )
    }
}

/** Install/readiness state of Health Connect on this device. */
enum class HealthConnectAvailability {
    AVAILABLE,
    UPDATE_REQUIRED,
    UNAVAILABLE,
}

/**
 * Sleep stage number to its display name, off the public
 * `SleepSessionRecord.STAGE_TYPE_*` constants. The library's internal map
 * is off-limits (RestrictedApi), so the vocabulary is stated here — all
 * eight constants, explicitly. These strings ARE the sync payload
 * (`SleepEntry.stages`), so the wording is the contract: a runnable test
 * pinning all eight plus the fallback belongs here once the app has a
 * test source set (#162). Until then this when is total by inspection.
 * The fallback keeps the old code's exact string: ints outside the map
 * produced "UNKNOWN" before.
 */
internal fun sleepStageName(stage: Int): String = when (stage) {
    SleepSessionRecord.STAGE_TYPE_UNKNOWN -> "unknown"
    SleepSessionRecord.STAGE_TYPE_AWAKE -> "awake"
    SleepSessionRecord.STAGE_TYPE_SLEEPING -> "sleeping"
    SleepSessionRecord.STAGE_TYPE_OUT_OF_BED -> "out_of_bed"
    SleepSessionRecord.STAGE_TYPE_LIGHT -> "light"
    SleepSessionRecord.STAGE_TYPE_DEEP -> "deep"
    SleepSessionRecord.STAGE_TYPE_REM -> "rem"
    SleepSessionRecord.STAGE_TYPE_AWAKE_IN_BED -> "awake_in_bed"
    else -> "UNKNOWN"
}

