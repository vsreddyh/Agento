package com.vishnu.agento

/**
 * Health section (#632 Phase D): today cards over the Phase C
 * daily-summary endpoint, plus sync status from the shared view model.
 * Targets live here, next to the UI that states them: weight 65 kg,
 * protein 1.6–2.2 g/kg (104–143 g), fiber 14 g per 1000 kcal, fat
 * 25–35 % of calories. Missing data reads as not-logged, never zero.
 */

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.health.connect.client.PermissionController
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
// Miuix (HyperOS) design system (#623): aliased where the names collide
// with the material3 wildcard above.
import top.yukonga.miuix.kmp.basic.Card as MiuixCard
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Scaffold as MiuixScaffold
import top.yukonga.miuix.kmp.basic.SmallTopAppBar
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.theme.MiuixTheme

/** Target weight, kg (chat contract). */
internal const val HEALTH_TARGET_KG = 65.0
/** Protein target band for 65 kg at 1.6–2.2 g/kg, grams. */
internal const val HEALTH_PROTEIN_LO = 104.0
internal const val HEALTH_PROTEIN_HI = 143.0
/** Fiber grams per 1000 kcal eaten. */
internal const val HEALTH_FIBER_PER_1000_KCAL = 14.0

@Composable
internal fun HealthScreen(
    model: MainViewModel,
    onMenu: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val toasts = remember(scope) { ToastCenter(scope) }
    val sync = model.state.value
    var day by remember { mutableStateOf<HealthDay?>(null) }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var loaded by remember { mutableStateOf(false) }

    fun fail(e: Throwable) {
        val fe = friendlyError(e.message ?: e.javaClass.simpleName)
        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
    }

    fun load(silent: Boolean = false) {
        // Silent reloads (post-sync) never touch busy: they must neither
        // hide an in-flight manual load nor clear its flag early (which
        // would re-enable Refresh mid-fetch and allow duplicate calls).
        // Snapshot the failure showing now, before the reset below: the
        // success path clears a recorded sync failure only for this same
        // incident (#643), and by the time the page lands `error` is gone.
        val recoveringFrom = error
        if (!silent) { busy = true; error = "" }
        scope.launch {
            val today = java.time.LocalDate.now(IST).toString()
            HealthApi(context).dailySummary(today).fold(
                // Any success clears the error: a silent post-sync fetch
                // must not leave a stale ErrorCard next to fresh cards. A
                // recorded sync failure for the same incident goes with it
                // (#643) instead of lingering until the next Sync now —
                // anything else stays for the next sync to overwrite.
                onSuccess = { day = it; loaded = true; error = ""; model.clearSyncErrorFor(recoveringFrom) },
                onFailure = { e ->
                    error = e.message ?: e.javaClass.simpleName
                    loaded = true
                },
            )
            if (!silent) busy = false
        }
    }

    LaunchedEffect(Unit) { load() }

    // Cards go stale after a manual sync (new steps/sleep land server-side
    // while the screen holds pre-sync data): reload once the sync
    // finishes instead of asking for a second Refresh tap.
    var wasSyncing by remember { mutableStateOf(false) }
    LaunchedEffect(sync.syncing) {
        if (wasSyncing && !sync.syncing) load(silent = true)
        wasSyncing = sync.syncing
    }
    // One-tap grant like Settings: the launcher result carries the granted
    // set, so success is read from it — not from view-model state, whose
    // grant half refreshes asynchronously after an IPC round-trip (reading
    // it here would report failure even on success).
    val hcGrant = rememberLauncherForActivityResult(
        PermissionController.createRequestPermissionResultContract(),
    ) { granted ->
        model.refresh()
        // Full-set like the view model below (#672 review, round 13):
        // anything less than every permission still needs the grant flow,
        // even when the set is non-empty.
        if (!HealthConnectManager.hasFullGrant(granted)) {
            model.onSyncError("Permission screen returned without a grant")
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = "Health",
                navigationIcon = {
                    MiuixIconButton(onClick = onMenu) {
                        MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                    }
                },
                actions = {
                    MiuixIconButton(onClick = { load() }, enabled = !busy && !sync.syncing) {
                        MiuixIcon(Icons.Filled.Refresh, contentDescription = "Refresh")
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier.fillMaxSize().padding(padding)
                .verticalScroll(rememberScrollState()).padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (busy) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            if (error.isNotEmpty()) {
                // Retry shares Refresh's gate: an always-on retry would
                // launch a second fetch mid-load with last-to-finish wins.
                ErrorCard(raw = error, onRetry = { load() }.takeIf { !busy && !sync.syncing })
            }
            // Sync status, owned by the shared view model: the same
            // last-sync the Settings screen reports (same IST formatting),
            // with a manual trigger.
            HealthCard(title = "Sync") {
                when {
                    sync.syncing || sync.lastResult == "syncing…" ->
                        MiuixText("Syncing…")
                    sync.lastSyncAt.isNotBlank() ->
                        MiuixText("Last sync ${formatSyncTime(sync.lastSyncAt)}")
                    else -> MiuixText("No rows landed yet on this device.")
                }
                // Watch freshness (#672): "last sync" answers when Agento
                // last landed rows; this answers whether the watch delivered
                // anything worth posting. Without it a stalled watch reads
                // as a perfectly healthy sync.
                watchFreshnessLine(sync.watchDataAt, java.time.Instant.now()).takeIf { it.isNotEmpty() }
                    ?.let { line ->
                        MiuixText(
                            line,
                            style = MiuixTheme.textStyles.footnote2,
                            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                        )
                    }
                val syncFailure = syncFailureOf(sync.lastResult)
                if (syncFailure.isNotEmpty()) {
                    // Failures ride ErrorCard like Settings (prefix stripped,
                    // headline + next-step + Details). "Health Connect"-named
                    // ones never reached the server, so they render as plain
                    // text instead of headlining as a server problem; every
                    // other failure cards under friendlyError's own headline.
                    if (isHealthConnectFailure(syncFailure)) {
                        MiuixText(
                            syncFailure,
                            style = MiuixTheme.textStyles.footnote2,
                            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                        )
                    } else if (showNestedSyncCard(syncFailure, error)) {
                        // One error surface per incident (#643): while the
                        // summary card above reports this same failure with
                        // its own Retry, a second identical card here would
                        // double-report it with no way to act. A different
                        // incident stays visible — its Details prescribe a
                        // different fix. Its Retry re-runs the sync (same
                        // gate as Sync now: never a second run mid-sync or
                        // mid-load).
                        ErrorCard(
                            raw = syncFailure,
                            onRetry = { model.syncNow() }.takeIf { !sync.syncing && !busy },
                        )
                    }
                } else if (sync.lastResult.isNotEmpty() && sync.lastResult != "syncing…" &&
                    !isFailureRecord(sync.lastResult)
                ) {
                    // A non-failure note (usually the last "OK …"): failure
                    // records with an empty message render nothing — like the
                    // old blank-ErrorCard early return, never a leaked stamp.
                    MiuixText(
                        sync.lastResult,
                        style = MiuixTheme.textStyles.footnote2,
                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                    )
                }
                if (!sync.permissionsGranted) {
                    // Three states, three next-steps (mirroring Settings):
                    // a dead client retries, a missing/outdated provider
                    // installs, and only the healthy-but-ungranted case
                    // points at the grant flow.
                    val setupHint = when {
                        sync.healthTransient ->
                            "Health Connect isn't responding — retry the sync. Granting permissions again won't fix this."
                        !sync.healthAvailable ->
                            if (sync.healthUpdateRequired)
                                "Health sync needs a newer Health Connect provider first."
                            else
                                "Health sync needs the Health Connect app first."
                        else ->
                            "Health Connect permissions are missing — grant them in Settings to sync."
                    }
                    MiuixText(
                        setupHint,
                        style = MiuixTheme.textStyles.footnote2,
                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                    )
                }
                if (!sync.healthAvailable) {
                    // No provider to sync through: Sync now would just
                    // produce another FAILED, so offer the install/update
                    // opener like Settings does.
                    MiuixTextButton(
                        text = "Open Health Connect settings",
                        onClick = { HealthConnectManager(context).openHealthConnectSettings(context) },
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else if (!sync.permissionsGranted && !sync.healthTransient) {
                    // Healthy but ungranted: Sync now cannot succeed, so
                    // offer the grant itself instead of a disabled button
                    // the hint can't reach.
                    MiuixTextButton(
                        text = "Grant Health Connect permissions",
                        onClick = {
                            val launched = HealthConnectManager(context).requestPermissions(hcGrant)
                            if (!launched) {
                                model.onSyncError("Permission screen unavailable")
                                HealthConnectManager(context).openHealthConnectSettings(context)
                            }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    // Transient retries (the fix there is retrying) and
                    // granted syncs both go through Sync now.
                    MiuixTextButton(
                        text = "Sync now",
                        onClick = { model.syncNow() },
                        enabled = !sync.syncing && !busy,
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            }
            val d = day
            if (loaded && d != null) {
                // The served day, so an overnight-open screen reads as
                // yesterday-with-a-date instead of today-without-one.
                MiuixText(
                    "Showing ${formatHealthDay(d.day)}",
                    style = MiuixTheme.textStyles.footnote2,
                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                )
                // Calories: food-derived in, device and workout out as
                // separate lines with no net — Health Connect active
                // calories already include exercise burn, so a net would
                // double-count (the server keeps them separate too). The
                // food count rides its own line so a kcal-less day still
                // shows what was logged.
                HealthCard(title = "Calories") {
                    HealthLine(
                        label = "In",
                        value = d.calIn?.let { "${whole(it)} kcal" },
                        note = partialNote(d.kcalCount, d.foodCount, d.calIn != null),
                    )
                    HealthLine(
                        label = "Foods",
                        value = if (d.foodCount > 0) {
                            (if (d.foodCount == 1L) "1 food" else "${d.foodCount} foods") +
                                (if (d.calIn == null) ", no kcal logged" else "")
                        } else null,
                    )
                    HealthLine(
                        label = "Active out",
                        value = d.activeKcal?.let { "${whole(it)} kcal" },
                    )
                    HealthLine(
                        label = "Workout out",
                        value = d.workoutKcal?.let { "${whole(it)} kcal" },
                    )
                    HealthLine(label = "Steps", value = d.steps?.let { "$it" })
                }
                // Protein, fiber, fat and carbs against the chat targets.
                // Each carries the partial-macro warning when fewer foods
                // logged it than the day holds — every macro total is a
                // lower bound, not just protein.
                HealthCard(title = "Protein & fiber") {
                    HealthLine(
                        label = "Protein",
                        value = d.proteinG?.let { "${whole(it)} g (target ${HEALTH_PROTEIN_LO.toLong()}–${HEALTH_PROTEIN_HI.toLong()} g)" },
                        note = partialNote(d.proteinCount, d.foodCount, d.proteinG != null),
                    )
                    val fiberTarget = d.calIn?.let { HEALTH_FIBER_PER_1000_KCAL * it / 1000.0 }
                    HealthLine(
                        label = "Fiber",
                        value = d.fiberG?.let { g ->
                            "${whole(g)} g" + (fiberTarget?.let { " (target ~${whole(it)} g)" } ?: "")
                        },
                        note = partialNote(d.fiberCount, d.foodCount, d.fiberG != null),
                    )
                    HealthLine(
                        label = "Fat",
                        value = d.fatG?.let { fat ->
                            val pct = d.calIn?.takeIf { it > 0 }?.let { fat * 9 / it * 100 }
                            "${whole(fat)} g" + (pct?.let { " (~${whole(it)}% of cal, target 25–35%)" } ?: "")
                        },
                        note = partialNote(d.fatCount, d.foodCount, d.fatG != null),
                    )
                    HealthLine(
                        label = "Carbs",
                        value = d.carbsG?.let { "${whole(it)} g" },
                        note = partialNote(d.carbsCount, d.foodCount, d.carbsG != null),
                    )
                }
                // Weight against the 65 kg target.
                HealthCard(title = "Weight") {
                    HealthLine(
                        label = "Today",
                        value = d.weightKg?.let {
                            val delta = it - HEALTH_TARGET_KG
                            val sign = if (delta >= 0) "+" else ""
                            val kg = "%.1f".format(java.util.Locale.US, it)
                            "$kg kg (target ${HEALTH_TARGET_KG.toLong()} kg, $sign${"%.1f".format(java.util.Locale.US, delta)})"
                        },
                    )
                }
                // Sleep: derived hours plus the session count.
                HealthCard(title = "Sleep") {
                    HealthLine(
                        label = "Last night",
                        value = d.sleepHours?.let {
                            val sess = if (d.sessionCount == 1) "1 session" else "${d.sessionCount} sessions"
                            "${"%.1f".format(java.util.Locale.US, it)} h ($sess)"
                        },
                    )
                }
                // Workouts: one row per entry.
                HealthCard(title = "Workouts") {
                    if (d.workouts.isEmpty()) {
                        MiuixText(
                            "Nothing logged yet.",
                            style = MiuixTheme.textStyles.footnote2,
                            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                        )
                    }
                    d.workouts.forEach { w ->
                        val detail = buildList {
                            w.minutes?.let { add("${whole(it)} min") }
                            w.kcal?.let { add("${whole(it)} kcal") }
                        }.joinToString(" · ")
                        HealthLine(
                            label = w.type.ifBlank { "Workout" },
                            // An entry with neither field still happened
                            // (e.g. a type-only sync row): "Logged", never
                            // "Not logged yet."
                            value = detail.ifBlank { "Logged" },
                        )
                    }
                }
            }
        }
        ToastHost(center = toasts, modifier = Modifier.fillMaxWidth())
    }
    }
}

/** Partial-macro lower-bound note: fewer foods logged this macro than the
 * day holds. Null when the count is absent or complete. When the total
 * itself is missing the note says what is counted so far instead of
 * claiming a lower bound on nothing. */
private fun partialNote(count: Long?, foodCount: Long, hasTotal: Boolean): String? {
    if (count == null || count >= foodCount) return null
    return if (hasTotal) {
        "Partial macros — $count of $foodCount foods logged it, so this is a lower bound."
    } else {
        "Partial macros — $count of $foodCount foods logged it, so nothing is counted yet."
    }
}

/** Whole-unit display: halves round like the server's tenth-rounded
 * totals instead of truncating (toLong understates by up to ~1 unit). */
private fun whole(v: Double): Long = kotlin.math.round(v).toLong()

/** Served-day label ("30 Nov"); raw ISO on the way out if unparseable. */
private fun formatHealthDay(day: String): String =
    runCatching {
        java.time.LocalDate.parse(day.trim())
            .format(java.time.format.DateTimeFormatter.ofPattern("d MMM", java.util.Locale.ENGLISH))
    }.getOrDefault(day)

/**
 * Whether the Sync card shows its own FAILED card for [syncFailure] (already
 * unstamped, see [syncFailureOf]) while [summaryError] is showing (#643).
 *
 * One error surface per incident: while the summary card above reports this
 * same failure (see [sameIncident]) with its own Retry, a second identical
 * card here would double-report it with no way to act — so it is suppressed.
 * A different incident stays visible with its own Details. Provider-side
 * failures card under their own headline (permission, generic), never the
 * server one — "Health Connect"*-prefixed ones render as plain text instead
 * — so no summary incident suppresses or clears them. That holds because no
 * summary GET failure headlines that way today (server, network and shape
 * arms); it is producer-dependent, not structural — a permission-headlined
 * summary error would match by design.
 */
internal fun showNestedSyncCard(syncFailure: String, summaryError: String): Boolean =
    syncFailure.isNotEmpty() && !sameIncident(syncFailure, summaryError)

/** One titled card on the Health page. */
@Composable
private fun HealthCard(
    title: String,
    content: @Composable ColumnScope.() -> Unit,
) {
    MiuixCard(modifier = Modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            MiuixText(
                title,
                style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
            )
            content()
        }
    }
}

/** One label/value row; a null value reads as not-logged, never zero. */
@Composable
private fun HealthLine(
    label: String,
    value: String?,
    note: String? = null,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        MiuixText(
            label,
            style = MiuixTheme.textStyles.footnote1,
            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            modifier = Modifier.weight(1f),
        )
        MiuixText(
            value ?: "Not logged yet.",
            style = MiuixTheme.textStyles.body1,
            maxLines = 2,
        )
    }
    // The note renders even when the total is missing: a 0-of-N count
    // still says foods were logged without the macro.
    if (note != null) {
        MiuixText(
            note,
            style = MiuixTheme.textStyles.footnote2,
            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
        )
    }
}
