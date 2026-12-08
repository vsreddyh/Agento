package com.vishnu.agento

import android.app.Application
import androidx.compose.runtime.State
import androidx.compose.runtime.mutableStateOf
import androidx.core.content.edit
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.launch

/** Health-sync UI state; persisted fields live in SharedPreferences, rest is queried. */
data class UiState(
    val serverUrl: String = "",
    val password: String = "",
    val healthAvailable: Boolean = false,
    val healthUpdateRequired: Boolean = false,
    /** SDK available but the client failed to build (#435 review): a
     * transiently dead provider, not a missing one. Settings offers a
     * retry for this, never a permission grant that cannot fix it. */
    val healthTransient: Boolean = false,
    val healthPackageInfo: String = "",
    val permissionsGranted: Boolean = false,
    val syncing: Boolean = false,
    /** A backup export/import is running (#339): the work lives in this
     * ViewModel's scope (it must survive a rotation), so the gate that
     * disables the buttons lives here too — a composition-scoped flag
     * would reset on rotation and let a second export start next to the
     * first. */
    val backupBusy: Boolean = false,
    val lastResult: String = "",
    val lastSyncAt: String = "",
    /** Newest Health Connect step record seen by the last Steps-readable run
     * (#672): the watch's freshness, as opposed to [lastSyncAt], which only
     * advances when Agento lands rows. Freshness is recorded whenever the
     * Steps read is granted, even if the server upload failed — after
     * an offline/401 run with a live watch, this advances while last-sync
     * does not, which is the intended signal. */
    val watchDataAt: String = "",
)

/** Owns health-sync config and status for the thin phone client. */
class MainViewModel(app: Application) : AndroidViewModel(app) {

    private val _state = mutableStateOf(UiState())
    val state: State<UiState> = _state

    init {
        refresh()
    }

    /** Marks a backup export/import as running (#339): the flag shares the
     * work's lifetime (both live in this ViewModel), so a rotation cannot
     * let a second export start next to the first. */
    fun setBackupBusy(busy: Boolean) {
        _state.value = _state.value.copy(backupBusy = busy)
    }

    /** Claims the backup slot, or refuses when one is already running
     * (#339): the button's `enabled` state is UI-only, and two taps
     * before the first recomposition would both pass it — two exports
     * would each hold the ~25 MB peak. Returns false when the slot is
     * taken. */
    fun claimBackup(): Boolean {
        if (_state.value.backupBusy) return false
        _state.value = _state.value.copy(backupBusy = true)
        return true
    }

    /** Reloads prefs plus Health Connect availability; permission check runs async. */
    fun refresh() {
        val prefs = getApplication<Application>().getSharedPreferences(
            AgentoApp.PREFS_NAME, android.content.Context.MODE_PRIVATE,
        )
        // Canonical keys only (#433): a config that still holds the retired
        // per-feature keys reads as unconfigured, so Settings shows empty
        // fields and the user re-enters them once instead of the app quietly
        // bridging to whichever stale value happened to win.
        _state.value = _state.value.copy(
            serverUrl = ServerEndpoint.base(prefs),
            password = ServerEndpoint.password(prefs),
            lastSyncAt = prefs.getString("last_sync_at", "") ?: "",
            watchDataAt = prefs.getString(KEY_WATCH_DATA_AT, "") ?: "",
        )
        val availability = HealthConnectManager.availabilityStatus(getApplication())
        _state.value = _state.value.copy(
            healthAvailable = availability == HealthConnectAvailability.AVAILABLE,
            healthUpdateRequired = availability == HealthConnectAvailability.UPDATE_REQUIRED,
            healthPackageInfo = HealthConnectManager.healthConnectPackageInfo(getApplication()),
        )
        viewModelScope.launch {
            val mgr = HealthConnectManager(getApplication())
            val granted = try {
                mgr.grantedPermissions()
            } catch (e: Exception) {
                emptySet()
            }
            _state.value = _state.value.copy(
                // Full-set gate (#672 review, round 13): Steps is necessary
                // but not sufficient — the run aggregates every type, so a
                // partial grant reads as ungranted instead of FAILEDing with
                // provider text past the gate.
                permissionsGranted = HealthConnectManager.hasFullGrant(granted),
                // SDK available but the client failed to build (#435
                // review): the null client also forces an empty grant set,
                // so without this the section demands permissions for a
                // dead client. [availability] is captured above, same
                // refresh, so the two halves cannot straddle a change.
                healthTransient = !mgr.available &&
                    availability == HealthConnectAvailability.AVAILABLE,
            )
        }
    }

    /** Updates draft server URL in memory; persisted by Save server. */
    fun onServerUrl(v: String) {
        _state.value = _state.value.copy(serverUrl = v)
    }

    /** Updates draft password in memory; persisted by Save server. */
    fun onPassword(v: String) {
        _state.value = _state.value.copy(password = v)
    }

    /** Surfaces permission/setup failures without starting a sync. */
    fun onSyncError(message: String) {
        _state.value = _state.value.copy(lastResult = "FAILED — $message")
    }

    /**
     * Clears a recorded sync failure once the incident it reports demonstrably
     * recovers (#643): [summaryError] is the summary failure showing when a
     * fetch now succeeds, so a sync failure for the same incident goes with
     * it instead of lingering next to fresh cards until the next Sync now.
     * Anything else — a sync-only failure with a healthy summary, a different
     * incident, an in-flight or success result — is left for the next sync to
     * overwrite, since a GET success says nothing about it.
     */
    fun clearSyncErrorFor(summaryError: String) {
        val cleared = clearedSyncResult(_state.value.lastResult, summaryError)
        if (cleared != _state.value.lastResult) {
            _state.value = _state.value.copy(lastResult = cleared)
        }
    }

    /** Guards re-entry; stamps last sync time when the run landed rows, then refreshes. */
    fun syncNow() {
        if (_state.value.syncing) return
        _state.value = _state.value.copy(syncing = true, lastResult = "syncing…")
        val app = getApplication<Application>()
        SyncRunner.runAsync(app) { result ->
            val prefs = app.getSharedPreferences(AgentoApp.PREFS_NAME, android.content.Context.MODE_PRIVATE)
            // Landed rows only (#672 review): an all-refused run is
            // success-with-note with zero rows written, and an abort can
            // carry landed progress with success=false — stamping either
            // blindly would misread. Rows on the server is what advances
            // the stamp, whatever the verdict.
            if (result.landed > 0) {
                prefs.edit {
                    putString("last_sync_at", java.time.Instant.now().toString())
                }
            }
            _state.value = _state.value.copy(
                syncing = false,
                lastResult = if (result.success) {
                    successRecord(result.statusCode, result.message)
                } else {
                    "FAILED — ${result.message}"
                },
            )
            refresh()
        }
    }
}

/**
 * The sync card's success record (#672): the status when a POST produced
 * one, and a bare "OK" when the run posted nothing at all — a rolling window
 * with no data in it never reaches the server, and "OK (null) — …" reads
 * like a bug rather than the empty pipeline it is reporting.
 */
internal fun successRecord(statusCode: Int?, message: String): String {
    val stamp = statusCode?.let { "OK ($it)" } ?: "OK"
    return "$stamp — ${message.take(80)}"
}

/**
 * Whether [lastResult] is a stamped sync failure at all (#643), as opposed
 * to an in-flight ("syncing…"), success ("OK …") or idle ("") result. Counts
 * the bare stamps ("FAILED", "FAILED ", "FAILED —") and anything carrying a
 * stamped prefix ("FAILED …", "FAILED — …"); anything else starting with
 * those letters (e.g. "FAILEDfoo") is not a stamped result.
 */
internal fun isFailureRecord(lastResult: String): Boolean =
    lastResult == "FAILED" || lastResult.startsWith("FAILED ") || lastResult.startsWith("FAILED —")

/**
 * The sync failure without the view-model stamp (#643): the message, or ""
 * when the record carries none. A stamped-but-empty record ("FAILED — ")
 * cannot headline, card or match an incident — like the old blank-ErrorCard
 * early return, it renders nothing until the next sync overwrites it.
 */
internal fun syncFailureOf(lastResult: String): String {
    if (!isFailureRecord(lastResult)) return ""
    if (lastResult == "FAILED" || lastResult == "FAILED " || lastResult == "FAILED —") return ""
    if (lastResult.startsWith("FAILED — ")) return lastResult.removePrefix("FAILED — ")
    // Remaining stamped shapes start with "FAILED " by construction.
    return lastResult.removePrefix("FAILED ")
}

/**
 * Names the "Health Connect"*-prefixed sync failures (#643): they never
 * reached the server, so they render as plain text instead of headlining as
 * a server problem. Other provider-side failures (permission, transient)
 * card under their own headline, never the server one.
 */
internal fun isHealthConnectFailure(stripped: String): Boolean =
    stripped.startsWith("Health Connect")

/**
 * Whether [syncFailure] (already unstamped, see [syncFailureOf]) and
 * [summaryError] report the same incident (#643).
 *
 * Compared by friendly headline, not raw text: the summary GET extracts the
 * envelope detail ("HTTP 500: <detail>") while the sync POST records the
 * status-prefixed body, so string equality never matches. A generic headline
 * never matches either: two unclassifiable failures sharing it are different
 * Details, not one incident.
 */
internal fun sameIncident(syncFailure: String, summaryError: String): Boolean {
    if (syncFailure.isEmpty() || summaryError.isEmpty()) return false
    val title = friendlyError(syncFailure).title
    return title != GENERIC_ERROR_TITLE && title == friendlyError(summaryError).title
}

/**
 * The sync result to keep after a summary fetch that failed with
 * [summaryError] now succeeds (#643): "" when the recorded failure reports
 * the same incident (it demonstrably recovered), the result untouched
 * otherwise — a sync-only failure, a different incident, an in-flight or
 * success result all stay for the next sync to overwrite.
 */
internal fun clearedSyncResult(lastResult: String, summaryError: String): String =
    if (sameIncident(syncFailureOf(lastResult), summaryError)) "" else lastResult
