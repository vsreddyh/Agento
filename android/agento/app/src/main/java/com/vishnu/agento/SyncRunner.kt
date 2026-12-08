package com.vishnu.agento

import android.content.Context
import android.util.Log
import androidx.core.content.edit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.util.concurrent.atomic.AtomicBoolean

/** Unavailable-platform wording (#435): top-level and pure so a JVM test
 * can pin that "no Health Connect" never reads as "no permission" or an
 * empty day. */
internal const val HEALTH_CONNECT_UNAVAILABLE_MESSAGE =
    "Health Connect unavailable on this device"

/** Update-required wording (#435 review): the platform exists but the
 * provider needs an update — a different fix from "not installed", so it
 * gets its own line instead of sharing the unavailable one. */
internal const val HEALTH_CONNECT_UPDATE_REQUIRED_MESSAGE =
    "Health Connect needs an update before syncing"

/** Transient-client wording (#435 review): the SDK reports AVAILABLE but
 * the client failed to build (provider IPC crash, transient bind failure).
 * That is a "try again", never a device state — and it keeps the sync card
 * consistent with the settings card, which reads "isn't responding" for
 * the same SDK state. */
internal const val HEALTH_CONNECT_TRANSIENT_MESSAGE =
    "Health Connect isn't responding — try again"

/**
 * How many days every routine sync re-reads (#672). Health Connect's writer
 * is the watch's phone app, which flushes late — a day or two is normal —
 * and a today-only read turns every late flush into a permanent hole. Three
 * days covers a weekend of lag at the cost of a handful of small aggregates
 * per run; nothing older is worth it, because Health Connect itself only
 * keeps a bounded history and the first-install backfill already seeds it.
 */
internal const val SYNC_LOOKBACK_DAYS = 3

/**
 * Age past which the newest step record means the watch has stopped
 * delivering (#672). Twelve hours is a normal night plus a morning; beyond
 * that, a working watch has stepped at *some* point, so silence is the
 * pipeline being broken, not a quiet day.
 */
internal const val WATCH_STALE_HOURS = 12L

/** Bookkeeping pref: end time of the newest step record seen, ISO instant. */
internal const val KEY_WATCH_DATA_AT = "watch_data_at"

/** Bookkeeping pref: IST date the stale-watch nudge last posted, so the
 * alarm is once a day rather than once an hour. */
internal const val KEY_WATCH_STALE_WARNED = "watch_stale_warned"

/** Single-flight orchestrator: backfills history once, then sends a rolling
 * multi-day window on every run. */
object SyncRunner {
    private const val TAG = "SyncRunner"
    private val inFlight = AtomicBoolean(false)

    /** Collects from Health Connect and posts; no-ops with a failure result when permissions/config are missing. */
    suspend fun run(context: Context): SyncResult {
        if (!inFlight.compareAndSet(false, true)) {
            return SyncResult(false, null, "sync already in progress")
        }
        return try {
            val manager = HealthConnectManager(context)
            val result = syncOnce(context, manager)
            // Freshness runs whatever the POST did (#672 review): the probe
            // answers "when did the watch last deliver?", which stays worth
            // knowing when the server is unreachable or rejects the batch —
            // exactly when "stalled vs quiet" matters most. Readability is
            // gated inside [recordFreshness], never here — including the
            // POST result itself, so a client-config abort stays silent.
            recordFreshness(context, manager, result)
            result
        } catch (e: Exception) {
            Log.e(TAG, "sync failed", e)
            SyncResult(false, null, e.message ?: e.javaClass.simpleName)
        } finally {
            inFlight.set(false)
        }
    }

    /** One collect-and-post pass; provider/config refusals come back as failed results, never exceptions. */
    private suspend fun syncOnce(context: Context, manager: HealthConnectManager): SyncResult {
        // Absent platform first (#435): without this the null client
        // answers an empty permission set, and the sync reports "not
        // granted" — a permissions story for a device that has no Health
        // Connect at all. Never post an empty payload either: that would
        // look like a day with no data. The message follows the SDK status
        // the settings card gates on (#435 review): an outdated provider
        // names its fix, and an AVAILABLE platform with a dead client reads
        // as transient ("try again"), not as a device state — the settings
        // section offers the same retry for that state instead of a
        // permission grant.
        if (!manager.available) {
            val message = when (HealthConnectManager.availabilityStatus(context)) {
                HealthConnectAvailability.UPDATE_REQUIRED ->
                    HEALTH_CONNECT_UPDATE_REQUIRED_MESSAGE
                HealthConnectAvailability.AVAILABLE ->
                    HEALTH_CONNECT_TRANSIENT_MESSAGE
                else -> HEALTH_CONNECT_UNAVAILABLE_MESSAGE
            }
            return SyncResult(false, null, message)
        }
        val granted = manager.grantedPermissions()
        // Full-set gate (#672 review, round 13): Steps-only is necessary
        // but not sufficient — the run also aggregates calories, sleep and
        // workouts, and a denied type throws out of its read past an
        // any-grant gate. Partial grants get the clean refusal, not a
        // SecurityException from the first denied aggregate.
        if (!HealthConnectManager.hasFullGrant(granted)) {
            return SyncResult(false, null, "Health Connect permissions not granted")
        }
        val client = SyncClient(context)
        val prefs = context.getSharedPreferences(
            AgentoApp.PREFS_NAME, Context.MODE_PRIVATE,
        )
        val firstSyncDone = prefs.getBoolean("first_sync_done", false)
        if (!firstSyncDone) {
            return backfill(client, manager)
        }
        // A rolling window, not today-only (#672): re-reading the newest few
        // days every run is what lets a late Health Connect write heal
        // instead of disappearing.
        return send(client, manager.collectDays(SYNC_LOOKBACK_DAYS))
    }

    /** Uploads the backfill window in order; the flag lands once the window is fully attempted. */
    private suspend fun backfill(client: SyncClient, manager: HealthConnectManager): SyncResult {
        val result = send(client, manager.collectDays(30))
        // The flag lands once every day the window holds has either posted
        // or been refused: a refused day's 400/422 is deterministic, so
        // holding the whole backfill open for it would retry the same
        // refusal forever instead of progressing — and a refused day that
        // falls outside the later 3-day window is not retried. Any abort
        // (transport, 5xx or non-skippable 4xx) leaves the flag down for a
        // full retry.
        if (result.success) client.markFirstSyncDone()
        return result
    }

    /**
     * Posts payloads oldest-first. A 400/422 refusal is deterministic for
     * the same payload, so the day is skipped — aborting would head-of-line
     * block every newer day behind one poison oldest day (bad scalars 422
     * that day's payload), and today would stop landing until the poison
     * day ages out of the window. A skipped day is retried on subsequent
     * runs while it stays inside the rolling window; a refused backfill
     * day that falls outside it is not retried (holding the backfill open
     * for a deterministic refusal would retry it forever). Transport
     * failures and non-skippable statuses abort the run instead:
     * continuing would just burn the window — but the abort names the
     * progress, so landed days never read as zero progress.
     * Success means the window is fully attempted: every day landed, or
     * the misses were deterministic refusals (named in the message — total
     * refusal included, so an all-refused backfill still marks done);
     * any abort (transport, 5xx or non-skippable 4xx) reports the failure.
     */
    private suspend fun send(client: SyncClient, payloads: List<HealthSyncPayload>): SyncResult {
        if (payloads.isEmpty()) return SyncResult(true, null, "no health data in the window")
        val dayTotal = payloads.count { it.steps != null || it.activeCaloriesKcal != null }
        val carrierTotal = payloads.size - dayTotal
        var landedDays = 0
        var landedCarriers = 0
        var lastSuccess: SyncResult? = null
        val refused = mutableListOf<Int>()
        var last: SyncResult = SyncResult(true, null, "")
        // "2 of 3 days posted (+1 of 1 session batches)" — carriers
        // counted separately, so overflow batches never inflate the day
        // denominator, and either half is omitted when its total is zero
        // (a sessions-only window has no days to count, #672 review). The
        // "+" joins the carrier half to a days half, never leads.
        fun progressPhrase(): String {
            val daysPart = if (dayTotal == 0) null else "$landedDays of $dayTotal days posted"
            val carrierPart =
                if (carrierTotal == 0) null else "$landedCarriers of $carrierTotal session batches"
            val parts = listOfNotNull(daysPart, carrierPart)
            return if (parts.size == 2) "${parts[0]} (+${parts[1]})" else parts.joinToString(" ")
        }
        for (p in payloads) {
            val r = client.post(p)
            last = r
            if (r.success) {
                if (p.steps != null || p.activeCaloriesKcal != null) landedDays++ else landedCarriers++
                lastSuccess = r
                continue
            }
            val code = r.statusCode
            if (code != null && isSkippableRefusal(code)) {
                refused.add(code)
                continue
            }
            if (landedDays + landedCarriers == 0) return r
            return SyncResult(
                false,
                r.statusCode,
                "${r.message} (${progressPhrase()} before the abort; " +
                    "next run retries the window from the oldest)",
                landed = landedDays + landedCarriers,
            )
        }
        if (landedDays + landedCarriers == 0 && refused.isEmpty()) return last
        // Clean run: every payload landed, last one carries the result.
        if (refused.isEmpty()) return last.copy(landed = landedDays + landedCarriers)
        // Every miss was a deterministic refusal: the window is fully
        // attempted, so this is success-with-note, not failure — otherwise
        // an all-refused backfill would wedge itself open retrying the
        // same 422s forever (#672 review). The stamp is a landed POST's,
        // or absent when nothing landed: "OK (422)" would read as a bug.
        val okMessage = lastSuccess?.message.orEmpty()
        val note = "${progressPhrase()} (${refused.size} refused: ${
            refused.distinct().sorted().joinToString { "HTTP $it" }
        })"
        val message = if (okMessage.isBlank()) note else "$okMessage — $note"
        return SyncResult(true, lastSuccess?.statusCode, message, landed = landedDays + landedCarriers)
    }

    /**
     * Records how fresh the watch data is and nudges once a day when it has
     * gone quiet (#672). Both live here because this is the one place the
     * newest step timestamp is read: the pref drives the "Watch data: N h
     * old" line the Health and Settings cards show, and the nudge is the
     * same fact said once, out loud, instead of being discovered weeks later.
     *
     * Runs whatever the POST did: a dead server must not silence the
     * watch-stalled signal. But it does nothing without Steps readability —
     * no platform, or no Steps grant, means the probe cannot answer, and a
     * "stalled watch" nudge for a missing permission would prescribe the
     * wrong fix (re-grant, not open MI Fitness). The nudge additionally
     * needs the full grant: a Steps-only run is grant-blocked and can
     * refill nothing, so the permissions hint owns the next step — while
     * the staleness pref still updates, since the line stays truthful
     * regardless. Same for a client-config POST abort (401/403/404/405):
     * refill is impossible until Settings → Connection is fixed, so the
     * nudge stays silent there too — while transport/5xx still nudge,
     * since refill resumes when the server recovers. A probe failure is
     * never a sync failure either: the payload path already reported, and a
     * dead probe must not turn a green run red — nor nudge, since an error
     * is not an empty: only a genuine empty probe falls back to the stored
     * stamp.
     */
    private suspend fun recordFreshness(context: Context, manager: HealthConnectManager, result: SyncResult) {
        if (!manager.available) return
        val granted = try {
            manager.grantedPermissions()
        } catch (e: Exception) {
            Log.w(TAG, "freshness grant check failed", e)
            return
        }
        // Steps specifically, not any-grant (#672 review): the signal is the
        // newest StepsRecord, so Sleep-only (or anything-but-Steps) is
        // Steps-unreadable — nudging "open MI Fitness" would prescribe the
        // wrong fix there, exactly like the zero-grant case.
        if (!HealthConnectManager.hasStepsGrant(granted)) return
        val prefs = context.getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
        // A fresh probe first: when Health Connect answers, its timestamp is
        // the truth and the stored one is replaced.
        var probeFailed = false
        val probe = try {
            manager.newestStepAt()
        } catch (e: Exception) {
            Log.w(TAG, "freshness probe failed", e)
            probeFailed = true
            null
        }
        if (probeFailed) return
        if (probe != null) {
            prefs.edit { putString(KEY_WATCH_DATA_AT, probe.toString()) }
        }
        // When the probe is genuinely empty — no steps inside its window —
        // fall back to the stored timestamp (#672 review): a stall older
        // than the probe window must keep ageing and keep nudging instead of
        // freezing silent. A failed probe (flagged above) never falls back:
        // an error is not an empty, and nudging "open MI Fitness" for a
        // provider crash would prescribe the wrong fix. With neither, there
        // is no baseline yet (fresh install, or a user who never logs
        // steps), so there is nothing to call stale.
        val now = Instant.now()
        val hours = effectiveStaleHours(probe, prefs.getString(KEY_WATCH_DATA_AT, "").orEmpty(), now)
            ?: return
        val today = now.atZone(IST).toLocalDate().toString()
        val warned = prefs.getString(KEY_WATCH_STALE_WARNED, "").orEmpty()
        if (!shouldWarnStale(hours, warned, today)) return
        // Grant-blocked, unconfigured or paused runs can't refill: the
        // permissions hint, Settings → Connection, or unpausing owns the
        // next step, so the MI Fitness nudge stays silent even with a stale
        // watch (round 14/16). The staleness pref above still updates — the
        // line stays truthful while the blocker prescribes.
        if (!HealthConnectManager.hasFullGrant(granted)) return
        if (ServerEndpoint.base(prefs).isEmpty()) return
        if (BehaviourSettings.syncPaused(context)) return
        // Client-config abort (round 17): 401/403/404/405 means refill is
        // impossible until Settings → Connection is fixed — nudging "open
        // MI Fitness" would prescribe the wrong fix, like the unconfigured
        // case. Transport/5xx fall through and still nudge.
        if (!result.success && result.statusCode in setOf(401, 403, 404, 405)) return
        prefs.edit { putString(KEY_WATCH_STALE_WARNED, today) }
        SyncNotifications.notifyWatchStale(context, hours)
    }

    /** Fire-and-forget entry point for Service/Worker callbacks; result is delivered via onDone. */
    fun runAsync(context: Context, onDone: (SyncResult) -> Unit = {}) {
        CoroutineScope(Dispatchers.IO).launch {
            onDone(run(context))
        }
    }
}

/** Whole hours since [newest], floored at 0 (a future-dated record reads as fresh). */
internal fun staleHours(newest: Instant, now: Instant): Long =
    Duration.between(newest, now).toHours().coerceAtLeast(0)

/**
 * Staleness in whole hours from the best timestamp available (#672 review):
 * the live probe when Health Connect answered, else the stored
 * `watch_data_at` from the last answering run. Null when neither exists —
 * a fresh install, or an account that never logs steps, has no baseline to
 * call stale. Pure so the fallback — the half of the nudge that keeps
 * stalls older than the probe window ageing — is testable without a device.
 */
internal fun effectiveStaleHours(probe: Instant?, storedIso: String, now: Instant): Long? {
    val at = probe ?: runCatching { Instant.parse(storedIso) }.getOrNull() ?: return null
    return staleHours(at, now)
}

/**
 * Blunt age wording shared by the cards and the stall nudge (#672 review):
 * past a day a count of days reads better than "30 hours", and "the same
 * fact said once, out loud" only holds when both sides render the same
 * units — a 10-day stall reads "10 days" in both places, never "240
 * hours" in one of them. The nudge only fires past [WATCH_STALE_HOURS],
 * but both functions stay total so the card's sub-day reads come from the
 * same place. [staleAge] is the card form ("10 days old"); [staleDuration]
 * is the nudge form that fits "No new steps for …" ("10 days", no "old").
 */
internal fun staleDuration(hours: Long): String {
    val days = hours / 24
    return when {
        hours < 1 -> "just now"
        hours == 1L -> "1 hour"
        hours < 24 -> "$hours hours"
        days == 1L -> "1 day"
        else -> "$days days"
    }
}

/** Card form of [staleDuration]: "10 days old" where the nudge says "10 days". */
internal fun staleAge(hours: Long): String {
    val duration = staleDuration(hours)
    return if (duration == "just now") duration else "$duration old"
}

/**
 * One-line freshness readout for the Health and Settings cards (#672), or
 * "" when nothing has been recorded yet. The " — stalled" tail is the same
 * threshold that posts the nudge, so the card and the notification can
 * never disagree about whether the watch is late.
 */
internal fun watchFreshnessLine(iso: String, now: Instant): String {
    val at = runCatching { Instant.parse(iso) }.getOrNull() ?: return ""
    val hours = staleHours(at, now)
    val stalled = if (hours >= WATCH_STALE_HOURS) " — stalled" else ""
    return "Watch data: ${staleAge(hours)}$stalled"
}

/**
 * Whether the stale-watch nudge is due: old enough to be a stall, and not
 * already posted today (IST). One per day, deliberately — a nudge that
 * repeats every hourly tick is noise you learn to ignore, and the failure it
 * reports does not change between ticks.
 */
internal fun shouldWarnStale(hours: Long, lastWarnDay: String, todayIst: String): Boolean =
    hours >= WATCH_STALE_HOURS && lastWarnDay != todayIst

/**
 * Whether a failed day-POST is a deterministic validation refusal worth
 * skipping past (#672 review): 400/422 for the same payload recurs on
 * retry, so aborting would head-of-line block every newer day behind one
 * poison oldest day. Auth (401/403), routing (404/405) and rate-limit
 * (429) abort instead — those are per-request, not per-day, and
 * skip-and-continue would burn the window re-POSTing (or hammer a server
 * that asked for backoff). Transport failures (null) and 5xx abort too.
 * Null stays outside: callers check it first so the smart cast holds at
 * the call site.
 */
internal fun isSkippableRefusal(statusCode: Int): Boolean =
    statusCode == 400 || statusCode == 422
