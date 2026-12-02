@file:OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)

package com.vishnu.agento

/**
 * Task Manager UI: the list, rows, detail sheet, editor dialog and the
 * date/time pickers (#163, second of four moves).
 *
 * Moved verbatim out of MainActivity.kt; the only changes are visibility
 * (`private` to `internal`, same package, so every caller keeps working)
 * and the import list, which carries exactly what this file uses.
 */
import android.content.Context
import android.util.Log
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccessTime
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Assignment
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.DateRange
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Groups
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.List
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.RadioButtonUnchecked
import androidx.compose.material.icons.filled.Repeat
import androidx.compose.material.icons.filled.Schedule
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.SkipNext
import androidx.compose.material.icons.filled.Sort
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import java.util.Locale
import kotlinx.coroutines.delay
import org.json.JSONObject
// Miuix (HyperOS) design system (#623): aliased where the names collide
// with the material3 wildcard above.
import top.yukonga.miuix.kmp.basic.Button as MiuixButton
import top.yukonga.miuix.kmp.basic.ButtonDefaults as MiuixButtonDefaults
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Scaffold as MiuixScaffold
import top.yukonga.miuix.kmp.basic.SmallTopAppBar
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.overlay.OverlayDialog
import top.yukonga.miuix.kmp.theme.MiuixTheme
// REQUIRED, do not remove as an unused import: `collect { }` on a Flow with a lambda is
// the kotlinx.coroutines.flow EXTENSION, not the FlowCollector member. Removing it fails to
// compile. Flagged as redundant in review twice; it is load-bearing.
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
/** Task Manager: the user's own tasks from the shared `tasks` collection
 * (the same rows the assistant manages over MCP). Full CRUD here; the
 * assistant stays a second writer, same as before. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun TaskManagerScreen(
    wc: WindowClass,
    onMenu: () -> Unit = {},
    deepLinkId: String? = null,
    onDeepLinkConsumed: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    // One client for the screen (its OkHttpClient is shared process-wide).
    val api = remember(context) { TasksApi(context) }
    var tasks by remember { mutableStateOf<List<ServerTask>>(emptyList()) }
    // When the local list was last fetched from the server (epoch millis,
    // persisted — failures leave it untouched). Shown in the count line.
    var lastSyncedAt by remember { mutableLongStateOf(readLastSyncedAt(context)) }
    // Whether the server held back rows beyond its cap: the list below
    // must say so rather than silently ending mid-collection (#168).
    var listTruncated by remember { mutableStateOf(false) }
    // Rows the server sent but this app could not parse (empty id/name):
    // the count rides with the page so the list says so instead of
    // shrinking silently (#430). Reset with the rows, like listTruncated.
    var droppedCount by remember { mutableStateOf(0) }
    // Rows that parsed only by resetting a mistyped numeric field to its
    // default (#437): shown, not dropped — but the reset must be visible,
    // so its count rides with the page like droppedCount and the key/raw/
    // became detail rides the log line into the diagnostics log.
    var coercedCount by remember { mutableStateOf(0) }
    // Persisted by enum name (enums have no default Saveable saver);
    // rotation used to reset these while the search query survived.
    var filterName by rememberSaveable { mutableStateOf(ServerTaskFilter.Open.name) }
    // Derived through a function rather than only as the local below: a
    // coroutine armed in one composition (the safety-net timer in doComplete)
    // runs after later ones, and has to see the filter that is showing when it
    // fires — not the snapshot that was current when it was armed.
    fun filterNow(): ServerTaskFilter = filterForName(filterName)
    val filter = filterNow()
    var sortName by rememberSaveable { mutableStateOf(ServerTaskSort.Start.name) }
    val sort = sortForName(sortName)
    // A corrupt or version-skewed saved value resets to the default above
    // (#437) — and that reset is logged once per distinct raw value per
    // vintage, naming what was stored and what it became. The list itself
    // offers no on-screen reason for the reset (#603: no toasts), so the
    // log line is the record. A clean read re-arms the dedupe, so a
    // fix-then-rebreak logs again like the widget path
    // (#480 review). Saveable like the names themselves: a plain
    // remember would reset on rotation while the corrupt name survives,
    // re-logging the same value (#437 review). Lists, not sets — a Set
    // is not Bundle-saveable (see BulkSelectionSaver below).
    var filterCoercionNoted by rememberSaveable { mutableStateOf(listOf<String>()) }
    var sortCoercionNoted by rememberSaveable { mutableStateOf(listOf<String>()) }
    LaunchedEffect(filterName) {
        val filterMsg = filterCoercionMessage(filterName)
        if (filterMsg == null) {
            // Clean read ends the vintage: this screen shows one filter,
            // so forget the whole noted list (not the current clean name,
            // which by construction is never in it) — a later
            // re-corruption notifies again, mirroring the widget path
            // (#480 review). Assigning unconditionally would loop
            // recomposition; the emptiness guard writes only on change.
            if (filterCoercionNoted.isNotEmpty()) {
                filterCoercionNoted = emptyList()
            }
        } else if (filterName !in filterCoercionNoted) {
            filterCoercionNoted = filterCoercionNoted + filterName
            runCatching { Log.w("TaskManager", "coerced filter $filterMsg") }
        }
    }
    LaunchedEffect(sortName) {
        val sortMsg = sortCoercionMessage(sortName)
        if (sortMsg == null) {
            if (sortCoercionNoted.isNotEmpty()) {
                sortCoercionNoted = emptyList()
            }
        } else if (sortName !in sortCoercionNoted) {
            sortCoercionNoted = sortCoercionNoted + sortName
            runCatching { Log.w("TaskManager", "coerced sort $sortMsg") }
        }
    }
    var query by rememberSaveable { mutableStateOf("") }
    var sortMenu by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf<ServerTask?>(null) }
    // Bulk selection (#345): entered via long-press only, with checkboxes
    // on rows and tap-to-toggle while active. Capped at
    // MAX_BULK_SELECT so every bulk run fits in one atomic batch; exiting
    // clears the selection, and there is deliberately no select-all (the
    // list is truncated past the server cap, so "all" would act on rows
    // never fetched).
    var bulkMode by rememberSaveable { mutableStateOf(false) }
    var bulkSelected by rememberSaveable(stateSaver = BulkSelectionSaver) { mutableStateOf(setOf<String>()) }
    // Bulk move date dialog (#345): one date for the whole selection.
    var bulkMoveOpen by rememberSaveable { mutableStateOf(false) }
    var loading by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf("") }
    // Bumped after every load/mutation so the loader below reruns.
    var refreshTick by remember { mutableIntStateOf(0) }
    // Set immediately before a `refreshTick++` (#308) to make that one run a
    // BACKGROUND refresh: the fresh rows are swapped in with no full-list
    // spinner, so completing a task — or returning to a stale screen — never
    // blanks the list the user is reading. Consumed and cleared by the
    // loader, so it can only ever describe the run it was set for; the next
    // bump defaults back to a visible reload.
    var silentRefresh by remember { mutableStateOf(false) }
    // True while any list fetch is in flight; spins the top-bar sync
    // button (#578) instead of the old thin progress bar.
    var syncing by remember { mutableStateOf(false) }
    // Bumped when a mutation's response lands (#635). From that moment the
    // list reflects the mutation, so a fetch that was already in flight
    // cannot be allowed to overwrite it: the page's snapshot was taken before
    // the mutation reached the server, and applying it would put back rows the
    // mutation removed (rapid triage: complete A starts a silent refetch,
    // complete B finishes while it is in flight, the refetch lands still
    // listing B as open — B flickers back). The loader samples this as the
    // request goes out and compares it when the page lands.
    var mutationGeneration by remember { mutableIntStateOf(0) }
    // Rows playing their leave animation (#308), each mapped to the filter it
    // is leaving UNDER. A completed row stays in `tasks` until its animation
    // reports it has finished leaving, and a fetch that lands meanwhile
    // carries it over rather than yanking it out from under the animation
    // (see mergeRefresh).
    //
    // The filter is part of the entry because an exit belongs to the view it
    // started in. All and Done legitimately list completed tasks, so a row
    // completed on Open and carried into them must NOT play an exit there —
    // it would blink out of a list that is supposed to show it. Reads go
    // through [exitingHere], which is empty unless the filter is the one the
    // exit was started under.
    var exiting by remember { mutableStateOf(mapOf<String, ServerTaskFilter>()) }
    // The exits that belong to the filter showing now (#308). A remembered
    // derivation for the render and the sheet; the loader reads `exiting`
    // directly instead, because it has to see the set as it stands when the
    // response lands rather than when the request went out.
    val exitingHere = remember(exiting, filter) {
        exiting.filterValues { it == filter }.keys
    }
    // The task ids the list held per filter the last time that filter was
    // DRAWN (#308), absent until it has been drawn once. A row animates in
    // only when its id was not among them, so the first paint of a filter, a
    // re-sort and a search draw in place while a row that genuinely arrives —
    // a repeat's next occurrence, a task created here or by the agent — still
    // animates in. Keyed by filter because "was this row already on screen" is
    // a question about the list that was showing: a global set would cascade
    // the whole page on the first visit to Done or All. Absent (not the empty
    // set) marks "never drawn", so the first task created into an empty list
    // animates too.
    var knownIdsByFilter by remember { mutableStateOf(mapOf<String, Set<String>>()) }
    // Which filter the rows in `tasks` actually came from (#308), set by the
    // loader on success. The effect below files `tasks` under THIS name rather
    // than the filter showing at the time it runs, so a filter change can never
    // record one filter's ids under another's name.
    var rowsFilterName by remember { mutableStateOf(filterName) }
    // True once the loader below has completed at least once (success or
    // failure). The resume check below must not refetch on the very first
    // resume: the initial load is already in flight, and re-bumping the tick
    // would fetch the whole list twice for one screen opening.
    var hasLoaded by remember { mutableStateOf(false) }

    // #185: surface a task-response contract mismatch. Without this collector the
    // warning was recorded and shown to nobody, which is the bug the check exists to
    // fix. With toasts gone (#603) the surfacing is the log line below; the list
    // still refreshes first to what was actually stored, since the detail sheet
    // reads from the cached list and the user must not keep looking at a stale
    // row. consume() inside the collector clears the value, so a
    // recomposition does not re-show the same warning — but only if it is still the one
    // that was shown, or a warning that arrived meanwhile would be lost.
    LaunchedEffect(Unit) {
        ContractWarnings.mismatched.collect { mismatch ->
            if (mismatch == null) return@collect
            // Refresh FIRST, then drop the report: the list must show what
            // was actually stored, and the detail sheet reads from the cached
            // list — so the user must not keep looking at the stale row. The
            // refresh is silent (no toast, #603) and the mismatch detail
            // rides the log line below, so no generation dance is needed.
            // Backgrounded (#308): the list is swapped under the user
            // rather than blanked to a spinner.
            silentRefresh = true
            refreshTick++
            runCatching {
                Log.w(
                    "TaskManager",
                    "contract mismatch: ${ContractWarnings.message(mismatch.fields, mismatch.taskName)}",
                )
            }
            // Clear by GENERATION, not by the field list: another report
            // can land while this one is up, and matching on the list
            // would wipe that one whenever the fields happen to be the
            // same — which, against one broken server, they usually are.
            ContractWarnings.consume(mismatch.generation)
        }
    }

    // Editor draft (id empty = new task) and delete target.
    var editing by remember { mutableStateOf<ServerTaskDraft?>(null) }
    var deleting by remember { mutableStateOf<ServerTask?>(null) }
    // Set when an edit conflicts (#603): the draft reopens only once the
    // reload it triggered lands, stamped with the fresh row's revision —
    // reopening immediately would carry the losing revision and every
    // re-save would 409 again. A failed reload simply leaves it parked
    // (dialog still closed) until the next success; rotation clears it,
    // like any unsaved in-memory state. The loader consumes it below.
    var pendingReopen by remember { mutableStateOf<ServerTaskDraft?>(null) }
    // In-flight mutation per task id (#288): only that row's checkbox is
    // disabled while its request runs — the rest of the list, the top bar
    // and the editor stay live. Synthetic "__create__" covers the dialog
    // save path, which has no task id of its own.
    //
    // The value says what the request will do to the row (#635), which the
    // merge needs to decide whether a page that lands meanwhile may show its
    // own copy: a delete or a resolve that already left the local list must
    // not come back, while the same row on Done/All is supposed to be there.
    //
    // Every launch site clears its mark in `finally`: a cancelled request
    // must not leave a row disabled until the next composition.
    var busyIds by remember { mutableStateOf(mapOf<String, PendingMutation>()) }
    fun markBusy(id: String, kind: PendingMutation) { busyIds = busyIds + (id to kind) }
    fun unmarkBusy(id: String) { busyIds = busyIds - id }
    // Day-grouped sections (Overdue/Today/…); flat list when off or on
    // the Done filter, where buckets carry no meaning.
    var groupByDay by rememberSaveable { mutableStateOf(true) }
    // Widget/alarm deep-link into one task's detail sheet: staged here,
    // opened once the list carries the row, then cleared upstream.
    var pendingDeepLink by rememberSaveable { mutableStateOf<String?>(null) }
    // Set when the screen itself switched filters to chase a deep-link;
    // the filter-change clearer below must not eat the id it just set.
    var deepLinkAutoSwitched by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(deepLinkId) {
        if (deepLinkId != null) {
            pendingDeepLink = deepLinkId
            onDeepLinkConsumed()
        }
    }
    // Due-time reminders moved to Settings → Behaviour (#355): the bell,
    // its permission flow and its state lived here and now live there, on
    // the same `task_reminders_enabled` key — no re-tap needed.

    // First successful load also (re)arms due-time alarms, covering
    // agent-side changes made while the app was closed.
    var scheduledOnce by remember { mutableStateOf(false) }

    LaunchedEffect(filter, refreshTick) {
        // Which kind of run this is (#308): a bump with [silentRefresh] set
        // swaps the fresh rows in WITHOUT the full-list spinner, so a
        // completion, a resume or a conflict reload never blanks the list the
        // user is reading. The flag is consumed here and cleared, so it can
        // only describe the run it was set for.
        //
        // Both flags are written at the top of every run rather than only at
        // the end: a run cancelled by a newer one (they share the tick as a
        // key) must not leave a spinner or a spinning sync button behind.
        val background = silentRefresh
        silentRefresh = false
        // A background run assumes there are rows on screen for it to protect,
        // which is only true once a load has landed: a silent run before that
        // has nothing to keep, so it takes the spinner (#308). Keyed on
        // hasLoaded rather than on the list being empty, because a silent
        // refresh of a legitimately empty list — completing the last open task
        // of a repeat — should settle to the empty state, not blink through a
        // spinner to get back to it.
        loading = !background || !hasLoaded
        syncing = true
        if (!background) error = ""
        // The mutation generation this page is answered against (#635):
        // sampled as the request goes out, compared when it lands.
        val startedAtGeneration = mutationGeneration
        // Set when the landed page is thrown away because a mutation's
        // response beat it; the retry below fetches again once this run's
        // flags are cleared.
        var stalePage = false
        // fold's lambdas are not suspend, so the cursor read below runs after
        // the fold, not inside onSuccess.
        val loaded = api.list(filter.state, source = "manager").fold(
            onSuccess = { page ->
                // #635: a page that went out before a mutation landed cannot
                // describe the list any more. Discarding it is the safe half
                // of the fix — the local list already shows the mutation —
                // and the retry below fetches an authoritative page instead of
                // letting this one resurrect the row the mutation removed.
                if (isStalePage(startedAtGeneration, mutationGeneration)) {
                    stalePage = true
                    runCatching {
                        Log.w("TaskManager", "discarded a page a mutation outran (#635)")
                    }
                    return@fold false
                }
                // Rows still playing their leave animation are carried over
                // the fresh page (#308): the server stops listing a task the
                // moment it is completed, so without this the row would be
                // pulled out mid-animation and the list would blink.
                //
                // Read from `exiting` HERE rather than from the composition's
                // `exitingHere`: what matters is the set as it stands when the
                // response LANDS. An exit that starts while the fetch is in
                // flight — the user completes a row, and the page that was
                // already on its way back does not list it — would otherwise be
                // dropped by this merge, which is the exact blink the carry is
                // there to prevent. Scoped to the filter this run was launched
                // for, since that is the view these rows are going into.
                //
                // Rows with a request in flight are protected the same way
                // (#635): the server may not have applied that mutation yet,
                // so the page's copy of the row may be the pre-mutation one.
                // A local copy is only kept while it belongs to the list this
                // page answers: after a filter switch `tasks` still holds the
                // previous filter's rows, and an edit started on Done must not
                // insert its completed row into Open. A row with no local copy
                // was removed here (a delete, or an exit that finished) and
                // must not come back — but only where the row does not belong:
                // a completed row IS on Done/All, so that page's copy is kept
                // (dropping it there would lose the row until the next fetch,
                // since the success path patches by id and fires no refetch).
                // See PendingMutation.dropsRowFrom.
                val leaving = exiting.filterValues { it == filter }.keys
                val busyHere = busyIds.filter { (id, kind) ->
                    val local = tasks.firstOrNull { it.id == id }
                    if (local != null) filter.lists(local) else kind.dropsRowFrom(filter)
                }.keys
                tasks = mergeRefresh(page.tasks, tasks, leaving + busyHere)
                listTruncated = page.truncated
                droppedCount = page.dropped
                coercedCount = page.coerced
                // This screen switches states per filter: a new page for one
                // prunes the diagnostics notes of the filters no longer
                // shown, so About never names another filter's resets next
                // to this count (#480 review). Failure keeps the old rows —
                // and their notes — untouched.
                TasksApi.clearCoercedNotesExcept("manager", filter.state)
                error = ""
                // Which filter these rows are the answer for (#308): recorded
                // with the rows themselves, so the enter-animation effect never
                // files one filter's ids under another's name.
                rowsFilterName = filter.name
                // List-level last fetch, persisted (#288): set on success
                // only, so a failed fetch leaves the old stamp untouched.
                lastSyncedAt = System.currentTimeMillis()
                writeLastSyncedAt(context, lastSyncedAt)
                // Conflict reopen (#603): a draft parked here by a 409 opens
                // now that fresh rows have landed, stamped with the fresh
                // row's revision — a re-save guards against the new server
                // state instead of 409ing on the losing one again. Skipped
                // if the user opened something else meanwhile: clobbering
                // an in-progress edit would lose worse than it saves.
                pendingReopen?.let { draft ->
                    pendingReopen = null
                    if (editing == null) {
                        val fresh = tasks.firstOrNull { it.id == draft.id }
                        // Missing row (deleted elsewhere): open the draft
                        // as-is — the save fails as unknown, but the input
                        // is still on screen to copy out.
                        editing = if (fresh != null) draft.copy(revision = fresh.revision) else draft
                    } else {
                        runCatching {
                            Log.w("TaskManager", "dropping conflict reopen: editor busy")
                        }
                    }
                }
                if (!scheduledOnce) {
                    scheduledOnce = true
                    TaskReminders.refresh(context)
                }
                true
            },
            onFailure = { e ->
                if (background) {
                    // A silent refresh that fails keeps the rows on screen
                    // (#308): replacing a list the user is reading with an
                    // error card because a refetch missed would be the worse
                    // surprise. The sync button stopping is the only signal —
                    // no toast (#603).
                    runCatching { Log.w("TaskManager", "background refresh failed", e) }
                } else {
                    error = serverDetail(e.message ?: e.javaClass.simpleName)
                    // Kept with the rows, like the background path: a failed
                    // fetch leaves yesterday's rows up, and the counts and
                    // notes describe those rows — visible or not. Resetting
                    // them while keeping the rows would split count, detail
                    // and rows three ways (#480 review). Everything refreshes
                    // together on the next landed load.
                }
                false
            },
        )
        // The cursor describes what is on screen (#178): recorded after the
        // rows land, never ahead of them. Best-effort — if the marker is
        // unreachable the cursor keeps its old value, so the next resume does
        // one redundant refetch and then converges (stale is the failure
        // direction that is never allowed; redundant is always safe).
        if (loaded) {
            api.changes(lastSeenChangeRevision(context)).getOrNull()?.let {
                noteChangeRevision(context, it.revision)
            }
        }
        loading = false
        hasLoaded = true
        if (stalePage) {
            // Fetch again now that the outrun page is out of the way (#635).
            // Silent: the list already shows the mutation that invalidated it,
            // so the retry only picks up everything else that changed.
            // `syncing` stays true across the retry, so the sync button keeps
            // spinning until an authoritative page lands. Bounded by
            // mutations: each retry can only be invalidated by another
            // response landing, never by this loop.
            silentRefresh = true
            refreshTick++
        } else {
            syncing = false
        }
    }

    // Recorded only AFTER the rows have actually been on screen once (#308),
    // so the paint that first shows them is not treated as an arrival: an
    // effect runs after composition, which is exactly what makes this the
    // "what this filter was showing last time" set rather than one the paint
    // that first shows it already sees.
    LaunchedEffect(tasks, rowsFilterName, loading, error) {
        if (!loading && error.isEmpty()) {
            knownIdsByFilter = knownIdsByFilter +
                (rowsFilterName to tasks.map { it.id }.toSet())
        }
    }

    // Coming back to a screen the agent may have written to while we were away
    // (#178).
    //
    // The marker, not a timer: the tasks store advances ONE revision on every
    // task write, whichever side made it, so "is it different from what I last
    // saw" is a one-call question. Refetching unconditionally on resume would
    // cost a full list on every re-entry for something that changes a few
    // times a day — and never refetching is exactly the bug this replaces,
    // because a task the agent created over MCP while the app sat in the
    // background never reached the open list at all.
    //
    // A marker that cannot be read refreshes anyway. "Cannot answer" must
    // never degrade to "nothing changed", or the undecided case would be the
    // one that goes stale.
    //
    // The cursor is recorded by the loader, not here (#178): this effect and
    // the list fetch race, and recording a revision the in-flight rows do not
    // contain yet would leave a pre-write screen behind a post-write cursor —
    // equal on every later resume, stale until the next write. So a resume
    // that finds new data only bumps the tick; the loader records the cursor
    // once the fresh rows actually land. A resume before the first load
    // finishes does nothing at all — that load is already fetching, and it
    // owns the cursor.
    LifecycleResumeEffect(Unit) {
        // The block must end in onPauseOrDispose, so the pre-first-load
        // no-op takes the empty handler rather than an early return.
        if (hasLoaded) {
            val job = scope.launch {
                val marker = api.changes(lastSeenChangeRevision(context)).getOrNull()
                if (marker == null || marker.changed) {
                    // Backgrounded (#308): a screen the user just returned to
                    // refreshes underneath them instead of flashing a spinner
                    // over rows that are mostly the same.
                    silentRefresh = true
                    refreshTick++
                }
            }
            onPauseOrDispose { job.cancel() }
        } else {
            onPauseOrDispose { }
        }
    }

    // Open the deep-linked row as soon as it is in the list. A later
    // filter switch is an explicit context change, so a still-missing id
    // is dropped there instead of lingering (e.g. a deleted task) —
    // unless the switch was our own auto-chase below. The first run is
    // skipped so a fresh deep-link survives initial load.
    var seenFilter by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(filterName) {
        if (seenFilter == null) seenFilter = filterName
        else if (seenFilter != filterName) {
            seenFilter = filterName
            if (deepLinkAutoSwitched) deepLinkAutoSwitched = false
            else pendingDeepLink = null
        }
    }
    // If a loaded, non-empty list doesn't carry the id and we haven't
    // tried All yet, switch there automatically (a Done-view row tapped
    // while the Manager sits on Open); otherwise the id is truly gone.
    LaunchedEffect(tasks, loading, pendingDeepLink) {
        val id = pendingDeepLink ?: return@LaunchedEffect
        tasks.firstOrNull { it.id == id }?.let {
            selected = it
            pendingDeepLink = null
            deepLinkAutoSwitched = false
            return@LaunchedEffect
        }
        if (loading) return@LaunchedEffect
        if (tasks.isEmpty() || filter == ServerTaskFilter.All || deepLinkAutoSwitched) {
            pendingDeepLink = null
            deepLinkAutoSwitched = false
        } else {
            deepLinkAutoSwitched = true
            filterName = ServerTaskFilter.All.name
        }
    }

    // Mutation failures revert in place and log (#603): with no toasts,
    // the list updating (or pointedly not updating) plus the sync button
    // stopping is the feedback; the log line keeps the reason, naming the
    // row so a failure is attributable.
    fun fail(e: Throwable, item: String? = null) {
        val what = item?.takeIf { it.isNotBlank() }?.let { " — $it" }.orEmpty()
        runCatching {
            Log.w("TaskManager", serverDetail(e.message ?: e.javaClass.simpleName) + what, e)
        }
    }

    // Push fresh counts to the home-screen widget (#101) after mutations,
    // and re-arm due-time alarms (completions/deletions/edits change them).
    fun pokeWidget() {
        TaskWidget.refresh(context)
        TaskReminders.refresh(context)
    }

    /**
     * A completed row has finished leaving the list (#308): drop it for real.
     *
     * Called twice by design — once by the row's own animation, and once by
     * the timer [doComplete] arms for rows that are not on screen to report
     * it (a search hides them, so no slot exists). The guard makes the second
     * call a no-op, and stops a row the user has since got back (a completed
     * request that failed and was reverted) from being removed here.
     *
     * The list is only touched while the filter the exit was started under is
     * still the one showing: that is the filter a completed row has to leave.
     * If the user switched filters while it was on its way out, the other
     * filter's own fetch decides what belongs on screen (a completed row
     * belongs on All/Done), so removing it here would fight that. Either way
     * the id is dropped from [exiting], so the transition is not left open.
     */
    fun onRowExited(id: String) {
        val under = exiting[id] ?: return
        exiting = exiting - id
        if (filterNow() == under) {
            tasks = tasks.filterNot { it.id == id }
        }
    }

    /**
     * Marks [id] as already on screen for the filter these rows belong to
     * (#308).
     *
     * An optimistic placeholder is swapped for the server's row when the
     * request lands, which changes the row's key — without this the row would
     * replay its entrance on the swap even though it never left, and the
     * collapse-and-grow would bounce everything below it. Best-effort: the
     * effect that records the drawn ids would catch up on the next paint
     * anyway, this only covers the paint the swap itself lands on.
     */
    fun noteRowShown(id: String) {
        val known = knownIdsByFilter[rowsFilterName].orEmpty()
        knownIdsByFilter = knownIdsByFilter + (rowsFilterName to (known + id))
    }

    /**
     * Duplicate a task 1:1 (issue #161) via the canonical server duplicate:
     * every field carried over verbatim — name, speak_name, description, due
     * date/time, estimate, the whole repeat block and the parallel flag — as
     * a new **open** task. Nothing is "smarter" than the original: a past due
     * date stays a past due date, and a cadence comes across as the same
     * cadence. A duplicate is a starting point to edit, not a rescheduled twin.
     *
     * The server validates the source (a task with no usable contents is
     * rejected with the reason), so there is no client-side precheck: the
     * sheet is already dismissed, and the failure is logged naming the
     * source row.
     */
    fun doDuplicate(t: ServerTask) {
        // One duplicate per tap: a second tap while the first is in flight
        // would send a second one-op batch and mint a second copy. Same
        // guard shape as doResolve — and marking the source id (not just
        // the placeholder) also holds the bulk bar, whose liveness check
        // reads these same ids.
        if (exiting.containsKey(t.id) || t.id in busyIds) return
        // Closed here rather than by the caller, so the sheet is gone
        // before the placeholder swaps into the list.
        selected = null
        // Optimistic placeholder: the copy appears instantly with a temp id
        // and is swapped for the server answer — no full-reload flicker.
        val tempId = "__pending__${System.nanoTime()}"
        val prev = tasks
        val placeholder = t.copy(id = tempId)
        // The server filters by state: on the Done filter an open copy
        // belongs nowhere visible, so skip the placeholder there (success
        // still pokes; the row appears on the next reload only
        // if the filter would carry it). Success and failure look the same
        // here (spin only, #603) — switch filters to verify.
        tasks = if (filter == ServerTaskFilter.Done) prev else listOf(placeholder) + prev
        // Busy only what is shown: on Done the placeholder never renders, so
        // an orphan tempId would sit in the set for the whole request.
        if (filter != ServerTaskFilter.Done) markBusy(tempId, PendingMutation.Keep)
        markBusy(t.id, PendingMutation.Keep)
        scope.launch {
            try {
                api.batch(listOf(BulkOp("duplicate", t.id))).fold(
                    onSuccess = { items ->
                        val copy = items.firstOrNull()?.task
                        if (copy == null) {
                            tasks = prev
                            fail(IllegalStateException("Duplicate failed."), t.name)
                        } else {
                            mutationGeneration++
                            editing = null
                            // Only when the placeholder is still there to be replaced:
                            // if a filter change already dropped it, the server row is
                            // a genuine arrival and must animate in (#308).
                            if (tasks.any { it.id == tempId }) noteRowShown(copy.id)
                            tasks = tasks.map { if (it.id == tempId) copy else it }
                            pokeWidget()
                        }
                    },
                    onFailure = { e ->
                        tasks = prev
                        fail(e, t.name)
                    },
                )
            } finally {
                unmarkBusy(tempId)
                unmarkBusy(t.id)
            }
        }
    }

    /**
     * Marks [t] resolved via [verb] ("complete" or "skip", #345): same leave
     * animation, same silent-refetch-on-rollover, same custom-repeat recreate
     * draft — only the verb differs, so the two stay in step by sharing
     * this body instead of being two near-copies.
     */
    fun doResolve(t: ServerTask, verb: String) {
        // Already on its way out, or still in flight (#308): the exit
        // animation owns the removal, and a second request here would finish
        // first on failure and cancel the first one's animation with
        // `tasks = prev` — leaving the completed row stuck in the Open list.
        // The row is disabled while busy/exiting, and this covers every other
        // caller (the detail sheet, a deep link) as well.
        if (exiting.containsKey(t.id) || t.id in busyIds) return
        // The sheet is already dismissed by the caller. On the Open filter the
        // row is NOT removed here (#308): it is marked as leaving and plays its
        // exit animation, then onRowExited drops it. The request runs in the
        // background meanwhile.
        selected = null
        val prev = tasks
        if (filter == ServerTaskFilter.Open) {
            // The filter is recorded with the id: if the user switches filters
            // before the animation ends, the new list is authoritative about
            // this row (All and Done list completed tasks) and the exit must
            // not play there.
            exiting = exiting + (t.id to filter)
            // The row is left in `tasks` exactly as it is until it has
            // finished leaving: marking it completed would move it to the
            // Completed bucket (dueBucket keys off `isOpen`) and teleport it
            // out of its section mid-animation. The row renders as done from
            // the exiting set instead.
            //
            // Safety net for a row that is not on screen at all (a search
            // hides it, so there is no slot to report the animation): drop it
            // after ROW_EXIT_FALLBACK_MS anyway. A second report is harmless —
            // onRowExited ignores an id it has already handled.
            scope.launch {
                delay(ROW_EXIT_FALLBACK_MS)
                onRowExited(t.id)
            }
        } else {
            // All/Done: writing the completed stamp is what moves the row to
            // the Completed section, and it does so on the spot — the row jumps
            // bucket with only its colour animated. Deliberate here, unlike the
            // Open path above: these filters already list completed tasks, so
            // the row has not left the screen and there is no shrink to keep it
            // in place for.
            tasks = prev.map { if (it.id == t.id) it.copy(completedAt = "__pending__") else it }
        }
        markBusy(t.id, PendingMutation.Resolve)
        scope.launch {
            try {
                val finish = if (verb == "skip") api.skip(t.id) else api.complete(t.id)
                finish.fold(
                    onSuccess = { done ->
                        // This response is part of the list now (#635): any
                        // page still in flight predates it and must not be
                        // applied over it.
                        mutationGeneration++
                        // The task is gone from this device's future: its
                        // posted visuals, failure notices AND queued speech
                        // go with it — like the notification-tap path
                        // (cancelPosted), not just future alarms (#470
                        // review). A surviving queue entry would later speak
                        // a done task or resurrect a cancelled tag.
                        TaskReminders.cancelPosted(context, t.id)
                        ReminderTts.dropTask(context, t.id)
                        // A structured cadence rolled itself over server-side:
                        // the next occurrence is a NEW row this response does
                        // not carry, so only then fall back to a refetch — a
                        // silent one, so the list under the leaving row stays put
                        // (#308). The row mid-exit is carried over that swap by
                        // the loader, so its animation finishes rather than being
                        // cut short. Every other completion patches in place.
                        val next = done?.nextDueDate.orEmpty()
                        if (next.isNotEmpty()) {
                            silentRefresh = true
                            refreshTick++
                            // The widget and the alarm set still need the push:
                            // the loader never pokes, and the new occurrence's
                            // reminders are not armed until it does.
                            pokeWidget()
                        } else if (filter == ServerTaskFilter.Open) {
                            pokeWidget()
                            // A custom condition is nobody's to compute but
                            // ours, so the prefilled draft asks for the date —
                            // unless an editor is already open, which must not
                            // be discarded. One-shot tasks are skipped.
                            if (editing == null && t.hasRepeat) {
                                editing = ServerTaskDraft(
                                    name = t.name,
                                    description = t.description,
                                    // Only the date is cleared: recreating means
                                    // picking a new one (save stays gated on it),
                                    // but every other field is the user's own and
                                    // is carried over verbatim. Clearing the time
                                    // too made the user re-pick a value they had
                                    // already set (#148). The time field is
                                    // disabled until a date exists, so the kept
                                    // time is revealed, not stranded.
                                    dueDate = "",
                                    dueTime = t.dueTime,
                                    estimatedMinutes = t.estimatedMinutes.toString(),
                                    repeatEvery = if (t.repeatEvery > 0) t.repeatEvery.toString() else "",
                                    repeatUnit = t.repeatUnit.ifEmpty { "days" },
                                    repeatDays = t.repeatDays,
                                    repeatCustom = t.repeatCustom,
                                    repeatRule = t.repeatRule,
                                    parallelable = t.parallelable,
                                )
                            }
                        } else {
                            tasks = tasks.map { if (it.id == t.id) done else it }
                            pokeWidget()
                        }
                    },
                    onFailure = { e ->
                        // Cancel the leave animation: clearing the id puts the row
                        // back on screen, where it fades in where it was (#308).
                        // Restoring `prev` also covers the case where the
                        // animation had already finished and onRowExited had
                        // dropped the row.
                        exiting = exiting - t.id
                        tasks = prev
                        fail(e, t.name)
                    },
                )
            } finally {
                unmarkBusy(t.id)
            }
        }
    }

    fun doComplete(t: ServerTask) = doResolve(t, "complete")
    fun doSkip(t: ServerTask) = doResolve(t, "skip")

    fun doReopen(t: ServerTask) {
        selected = null
        // One request per row (#308), plus [exitingHere] — deliberately NOT the
        // raw `exiting`: its entries are keyed by the filter an exit is under,
        // so for the fallback window the id of an ordinary completed row on the
        // filter showing now can still be in it, and guarding on that would
        // swallow a legitimate reopen. Scoped, this is a no-op for a reopen
        // target today (a leaving row still has an open model, so the toggle
        // routes it to doComplete) and becomes live if reopening ever animates
        // out on Done (#310).
        if (t.id in exitingHere || t.id in busyIds) return
        val prev = tasks
        tasks = if (filter == ServerTaskFilter.Done) {
            prev.filterNot { it.id == t.id }
        } else {
            prev.map { if (it.id == t.id) it.copy(completedAt = "") else it }
        }
        markBusy(t.id, PendingMutation.Reopen)
        scope.launch {
            try {
                api.reopen(t.id).fold(
                    onSuccess = { reopened ->
                        // Landed mutation (#635): pages already in flight
                        // must not overwrite the reopened row.
                        mutationGeneration++
                        if (filter != ServerTaskFilter.Done) {
                            tasks = tasks.map { if (it.id == t.id) reopened else it }
                        }
                        pokeWidget()
                    },
                    onFailure = { e ->
                        tasks = prev
                        fail(e, t.name)
                    },
                )
            } finally {
                unmarkBusy(t.id)
            }
        }
    }

    fun doDelete(t: ServerTask) {
        deleting = null
        editing = null
        selected = null
        // One request per row (#308), plus [exitingHere] — deliberately NOT the
        // raw `exiting`: its entries are keyed by the filter an exit is under,
        // so for the fallback window the id of an ordinary completed row on the
        // filter showing now can still be in it, and guarding on that would
        // swallow a legitimate delete. The UI state above is still cleared
        // first, so a repeat confirm cannot leave a dialog open.
        if (t.id in exitingHere || t.id in busyIds) return
        val prev = tasks
        tasks = prev.filterNot { it.id == t.id }
        markBusy(t.id, PendingMutation.Remove)
        scope.launch {
            try {
                api.delete(t.id).fold(
                    onSuccess = {
                        // Landed mutation (#635): a page already in flight
                        // must not bring the deleted row back.
                        mutationGeneration++
                        // Gone means gone everywhere: visuals, failure
                        // notices and queued speech, like a resolve (#470
                        // review).
                        TaskReminders.cancelPosted(context, t.id)
                        ReminderTts.dropTask(context, t.id)
                        pokeWidget()
                    },
                    onFailure = { e ->
                        tasks = prev
                        fail(e, t.name)
                    },
                )
            } finally {
                unmarkBusy(t.id)
            }
        }
    }

    /**
     * Toggles [id] in the bulk selection (#345): the cap refuses a new id
     * silently — the bar count not moving is the signal. Deselecting the
     * last row exits selection instead of leaving an empty bar (#603).
     */
    fun toggleBulk(id: String) {
        val before = bulkSelected
        val next = toggleBulkId(before, id) ?: return
        bulkSelected = next
        if (next.isEmpty() && before.isNotEmpty()) bulkMode = false
    }

    fun exitBulk() {
        bulkMode = false
        bulkSelected = emptySet()
    }

    /**
     * Runs one atomic bulk batch (#345): one background refresh in, one
     * widget/alarm poke. Success clears the selection and leaves bulk
     * mode; failure keeps the selection for retry after the reload lands.
     * No toasts either way (#603): the swapped-in list is the record.
     * Returns whether the batch was launched: the guards below can still
     * drop it (over-cap, busy/empty), and callers with UI to dismiss must
     * close only on true.
     */
    fun runBulkOps(ops: List<BulkOp>): Boolean {
        // Ops carry normalized ids (BulkOp trims at construction), so the
        // busy set keys exactly what the wire sends and the error names.
        val ids = ops.map { it.id }
        // Cap guard, like the 50-cap on selection: unreachable via the UI
        // (toggleBulkId refuses over-cap adds), but a future direct caller
        // building BulkOp lists by hand must stop here, not with a server
        // 422 mid-flow. Silent in UI like the selection cap — but logged,
        // since nothing is reverted and no sync runs.
        if (ops.size > MAX_BULK_SELECT) {
            runCatching {
                Log.w("TaskManager", "bulk batch over cap: ${ops.size} > $MAX_BULK_SELECT")
            }
            return false
        }
        // Re-checked here, not just on the button: recomposition lags a
        // frame, so two taps in the same frame would both pass a stale
        // enabled=true and send two batches (a duplicate batch copies
        // twice). The button state is only the visual hint. Dropped taps
        // are logged like the over-cap guard above: nothing was sent and
        // no sync runs, so the log is the only record.
        if (!bulkActionsLive(ids.toSet(), busyIds.keys)) {
            runCatching { Log.w("TaskManager", "bulk batch dropped: selection busy or empty") }
            return false
        }
        ops.forEach { markBusy(it.id, pendingMutationForVerb(it.op)) }
        // Pre-batch rows for the update-purge gate below: read now, not on
        // success — a background refresh in between would compare against
        // already-new values and miss the move (#470 review).
        val prevById = tasks.associateBy { it.id }
        scope.launch {
            try {
                api.batch(ops).fold(
                    onSuccess = {
                        // Landed batch (#635): a page already in flight
                        // predates it.
                        mutationGeneration++
                        // Same cleanup as the single-task paths, per verb
                        // (#470 review): resolved tasks lose visuals +
                        // notices + speech; moved tasks keep their visuals
                        // (still live) but lose stale speech AND failure
                        // notices, which describe the pre-move schedule;
                        // duplicates touch nothing existing. Updates purge
                        // only when their fields move speech/schedule
                        // state — a description/repeat-only bulk keeps
                        // live speech like a no-op single edit.
                        for ((verb, verbed) in ops.groupBy({ it.op })) {
                            when (verb) {
                                "complete", "skip" -> verbed.map { it.id }.forEach {
                                    TaskReminders.cancelPosted(context, it)
                                    ReminderTts.dropTask(context, it)
                                }
                                "update" -> verbed.forEach { op ->
                                    if (updateMovesSpeech(op.fields, prevById[op.id])) {
                                        ReminderTts.dropTask(context, op.id)
                                        ReminderTts.cancelFailures(context, op.id)
                                    }
                                }
                            }
                        }
                        silentRefresh = true
                        refreshTick++
                        pokeWidget()
                        exitBulk()
                    },
                    onFailure = { e ->
                        // The selection is kept: the batch changed nothing, so
                        // the same set is still the right one to retry once the
                        // reload underneath lands. The failure is logged with
                        // the same item detail the old toast carried (#603):
                        // the unchanged list plus the idle sync button is the
                        // on-screen signal; the log names the failing row.
                        silentRefresh = true
                        refreshTick++
                        val named = e.message?.let(::parseBatchError)
                        val target = named?.id?.takeIf { it.isNotEmpty() }?.let { id ->
                            tasks.firstOrNull { it.id == id }?.name?.ifEmpty { null } ?: id
                        } ?: named?.let { if (it.index >= 0) "item ${it.index + 1}" else null }
                        val detail = (named?.detail ?: serverDetail(e.message ?: e.javaClass.simpleName)) +
                            (target?.let { " — $it" } ?: "")
                        runCatching {
                            Log.w("TaskManager", "bulk ${ops.firstOrNull()?.op} failed: $detail", e)
                        }
                    },
                )
            } finally {
                ids.forEach(::unmarkBusy)
            }
        }
        // Launched, not landed: true means the batch was handed to IO.
        // Callers with UI to dismiss (the bulk move dialog) close only on
        // true; failures still surface through the paths above.
        return true
    }

    /**
     * One atomic bulk resolve (#345): every selected task completed or
     * skipped in a single batch. No per-row exit animation — the set can
     * span what is on screen, so the shared runner swaps the whole list in.
     */
    fun doBulkResolve(verb: String) {
        val ids = bulkSelected.toList()
        if (ids.isEmpty()) return
        val byId = tasks.associateBy { it.id }
        // Act on what's actionable: only open rows in the fetched page can
        // resolve. Rows that left the page (filter switch) or are already
        // resolved are set aside instead of failing the whole atomic batch
        // on one stale row — or going out unguarded. Nothing here needs a
        // refresh: the list is already current for this filter. An
        // all-set-aside tap is a silent no-op: the unchanged selection is
        // the whole signal. (Best-effort like the disabled buttons above:
        // a tasks change between composition and tap can still land here.)
        val actionable = ids.filter { byId[it]?.isOpen() == true }
        if (actionable.isEmpty()) {
            return
        }
        runBulkOps(actionable.map { BulkOp(verb, it) })
    }

    /** One atomic bulk move (#345): one date for the whole selection.
     * Unlike resolve, move applies to any state: re-dating a done row is a
     * legitimate edit, the same as the single-task dialog, which edits done
     * rows freely. */
    fun doBulkMove(dueDate: String): Boolean {
        if (dueDate.isBlank()) return false
        val ids = bulkSelected.toList()
        if (ids.isEmpty()) return false
        // Guarded like the single-task edit: each op carries the revision
        // the list showed, so a task changed elsewhere fails the whole batch
        // instead of overwriting. Complete/skip stay unguarded by design —
        // the single verbs are last-write-wins too, with no revision to
        // guard on. Only fetched rows move: rows that left the page are set
        // aside, since there is no revision to guard them with. An empty
        // op set sends nothing and leaves the date dialog open (#603): the
        // open dialog is the signal the move did not happen, and the user
        // cancels explicitly instead of watching a close that did nothing.
        val byId = tasks.associateBy { it.id }
        val ops = ids.mapNotNull { id ->
            byId[id]?.let { t ->
                val fields = JSONObject().put("due_date", dueDate)
                fields.put("expected_revision", t.revision)
                BulkOp("update", id, fields = fields)
            }
        }
        if (ops.isEmpty()) {
            return false
        }
        return runBulkOps(ops)
    }

    /** One atomic bulk duplicate (#345): one canonical server copy each.
     * Duplicate takes any state by design: the copy is always a new open
     * task, so resolving the source first would be pointless. */
    fun doBulkDuplicate() {
        val ids = bulkSelected.toList()
        if (ids.isEmpty()) return
        runBulkOps(ids.map { BulkOp("duplicate", it) })
    }

    // Any fetch or any mutation write in flight spins the top-bar sync
    // button (#578): one affordance for every run, silent or not.
    val syncActive = syncing || busyIds.isNotEmpty()
    Box(modifier = Modifier.fillMaxSize()) {
        // Overlay dialogs (delete confirm, task editor) render through
        // this scaffold's popup host, so they compose inside its content.
        MiuixScaffold(
            topBar = {
                if (bulkMode) {
                    // Bulk mode (#345): the bar counts the selection and
                    // finishes it — Skip and Complete need at least one row.
                    SmallTopAppBar(
                        title = "${bulkSelected.size}/$MAX_BULK_SELECT selected",
                        navigationIcon = {
                            MiuixIconButton(onClick = ::exitBulk) {
                                MiuixIcon(Icons.Filled.Close, contentDescription = "Exit selection")
                            }
                        },
                        actions = {
                            // Disabled while any selected row is in flight:
                            // a second tap would send a second batch, and a
                            // duplicate batch copies twice. Skip/Complete need
                            // at least one open row in view, not just a
                            // non-empty selection: a fully stale selection
                            // shows disabled buttons instead of a tap that
                            // silently does nothing (#603).
                            val bulkLive = bulkActionsLive(bulkSelected, busyIds.keys)
                            val bulkResolvable = remember(bulkSelected, tasks) {
                                bulkSelected.any { id ->
                                    tasks.any { it.id == id && it.isOpen() }
                                }
                            }
                            MiuixIconButton(
                                onClick = { doBulkResolve("skip") },
                                enabled = bulkLive && bulkResolvable,
                            ) {
                                MiuixIcon(
                                    Icons.Filled.SkipNext,
                                    contentDescription = "Skip selected",
                                )
                            }
                            MiuixIconButton(
                                onClick = { bulkMoveOpen = true },
                                enabled = bulkLive,
                            ) {
                                MiuixIcon(
                                    Icons.Filled.DateRange,
                                    contentDescription = "Move selected to a date",
                                )
                            }
                            MiuixIconButton(
                                onClick = { doBulkDuplicate() },
                                enabled = bulkLive,
                            ) {
                                MiuixIcon(
                                    Icons.Filled.ContentCopy,
                                    contentDescription = "Duplicate selected",
                                )
                            }
                            MiuixIconButton(
                                onClick = { doBulkResolve("complete") },
                                enabled = bulkLive && bulkResolvable,
                            ) {
                                MiuixIcon(
                                    Icons.Filled.Check,
                                    contentDescription = "Complete selected",
                                )
                            }
                            // The same sync affordance as the normal bar
                            // (#578): a bulk batch is the longest run on
                            // this screen, so the spin must live here too.
                            // Never gated, like its twin below.
                            MiuixIconButton(onClick = {
                                silentRefresh = true
                                refreshTick++
                            }) {
                                SyncButtonIcon(spinning = syncActive)
                            }
                        },
                    )
                } else {
                    SmallTopAppBar(
                    title = "Task Manager",
                    navigationIcon = {
                        MiuixIconButton(onClick = onMenu) {
                            MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                        }
                    },
                    // Never gated: mutations are per-row now, so New and Sync
                    // stay live while a request runs.
                    actions = {
                        MiuixIconButton(onClick = { editing = ServerTaskDraft() }) {
                            MiuixIcon(Icons.Filled.Add, contentDescription = "New task")
                        }
                        MiuixIconButton(onClick = {
                            // Backgrounded (#308): an explicit sync should
                            // not blank the list either — the button itself
                            // spins until the fresh rows land (#578).
                            silentRefresh = true
                            refreshTick++
                        }) {
                            SyncButtonIcon(spinning = syncActive)
                        }
                        },
                    )
                }
            },
        ) { padding ->
            Column(
            modifier = Modifier.fillMaxSize().padding(padding),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            // Sync state lives on the top-bar button (#578): it spins while
            // any fetch or mutation write is in flight, and rests idle
            // otherwise. No fetch-state toast, no linear bar.
            Column(
                modifier = Modifier.contentWidth(wc)
                    .verticalScroll(rememberScrollState())
                    .padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it },
                    label = { Text("Search tasks") },
                    leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
                    trailingIcon = {
                        if (query.isNotEmpty()) {
                            IconButton(onClick = { query = "" }) {
                                Icon(Icons.Filled.Close, contentDescription = "Clear search")
                            }
                        }
                    },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Row(
                        modifier = Modifier.weight(1f)
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ServerTaskFilter.entries.forEach { f ->
                            FilterChip(
                                selected = filter == f,
                                onClick = { filterName = f.name },
                                label = { Text(f.title) },
                            )
                        }
                        FilterChip(
                            selected = groupByDay,
                            onClick = { groupByDay = !groupByDay },
                            label = { Text("Group by time") },
                        )
                    }
                    Box {
                        // The menu itself stays M3 (no verified Miuix menu);
                        // only its anchor rides the new theme.
                        MiuixButton(onClick = { sortMenu = true }) {
                            MiuixIcon(Icons.Filled.Sort, contentDescription = null)
                            Spacer(modifier = Modifier.width(4.dp))
                            MiuixText(sort.title)
                        }
                        DropdownMenu(
                            expanded = sortMenu,
                            onDismissRequest = { sortMenu = false },
                        ) {
                            ServerTaskSort.entries.forEach { s ->
                                DropdownMenuItem(
                                    text = { Text(s.title) },
                                    onClick = { sortName = s.name; sortMenu = false },
                                )
                            }
                        }
                    }
                }
                // Derived once per composition: search narrows, sort orders.
                // `today` is a remember key below so buckets recompute
                // past midnight while the app stays open.
                // IST-pinned (#124) like every other displayed date.
                // One clock per composition, reused by the overdue tests
                // and the buckets below: separate now() reads can straddle
                // midnight and disagree about what day it is.
                val now = java.time.LocalDateTime.now(IST)
                val day = now.toLocalDate()
                val today = day.toString()
                val visible = remember(tasks, query, sort, today) {
                    val q = query.trim().lowercase(Locale.ROOT)
                    tasks
                        .filter { t ->
                            q.isEmpty() ||
                                t.name.lowercase(Locale.ROOT).contains(q) ||
                                t.description.lowercase(Locale.ROOT).contains(q)
                        }
                        .sortedByMode(sort)
                }
                if (loading) {
                    Box(
                        modifier = Modifier.fillMaxWidth().padding(32.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        CircularProgressIndicator()
                    }
                } else if (error.isNotEmpty()) {
                    ErrorCard(raw = error)
                    MiuixButton(
                        onClick = { refreshTick++ },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        MiuixText("Retry")
                    }
                } else if (tasks.isEmpty() && droppedCount == 0) {
                    EmptyState(
                        icon = Icons.Filled.Assignment,
                        title = when (filter) {
                            ServerTaskFilter.Done -> "Nothing completed yet"
                            ServerTaskFilter.All -> "No tasks yet"
                            else -> "No open tasks"
                        },
                        subtitle = "Capture your first to-do.",
                        actionLabel = "New task",
                        onAction = { editing = ServerTaskDraft() },
                    )
                } else if (tasks.isEmpty()) {
                    // Every row unparseable: the page is a failure, not an
                    // empty list — the state above would claim there is
                    // nothing to do (#430).
                    ErrorCard(raw = taskDropMessage(droppedCount))
                    MiuixButton(
                        onClick = { refreshTick++ },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        MiuixText("Retry")
                    }
                } else if (visible.isEmpty()) {
                    // Both page-level warnings survive filtering: a query
                    // matching nothing must not hide them (#430).
                    if (droppedCount > 0) {
                        HintLine(taskDropMessage(droppedCount))
                    }
                    if (coercedCount > 0) {
                        HintLine(taskCoercedMessage(coercedCount))
                    }
                    if (listTruncated) {
                        HintLine("The server held back rows — showing the first ${tasks.size}.")
                    }
                    EmptyState(
                        icon = Icons.Filled.Search,
                        title = "No matches",
                        subtitle = "Try a different search.",
                        actionLabel = "Clear search",
                        onAction = { query = "" },
                    )
                } else {
                    // The minute ticker drives the time buckets AND the
                    // "synced Xm ago" stamp below, so it runs whenever the
                    // list is on screen — not only when buckets are shown.
                    // One recomposition a minute keeps both honest.
                    var clockTick by remember { mutableIntStateOf(0) }
                    LaunchedEffect(Unit) {
                        while (true) {
                            // Aligned to the top of the minute: a plain
                            // 60s sleep drifts by however long the
                            // composition took, so a task would sit in the
                            // wrong bucket for up to a minute past its
                            // boundary.
                            val toNextMinute = 60_000L -
                                (System.currentTimeMillis() % 60_000L)
                            delay(toNextMinute)
                            clockTick++
                        }
                    }
                    // Read through a remember key, so this frame recomposes
                    // each minute even with grouping off or on Done.
                    val syncedLabel = remember(lastSyncedAt, clockTick) {
                        formatLastSynced(lastSyncedAt, System.currentTimeMillis())
                    }
                    MiuixText(
                        "${visible.size} of ${tasks.size}" +
                            // No narrowing promise: search filters the fetched
                            // page client-side, so past the cap it cannot
                            // find what was never fetched (#168 follow-up is
                            // wiring ?search= end to end).
                            (if (listTruncated) " — showing the first ${tasks.size}" else "") +
                            // List-level, not per-task (#288): when the local
                            // rows were last fetched. Absent before the first
                            // successful load.
                            (syncedLabel?.let { " · synced $it" } ?: ""),
                        style = MiuixTheme.textStyles.footnote1,
                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                    )
                    // Unparseable rows are a gateway-shape problem the user
                    // can report, not a filter: the count sits with the
                    // count line, above the rows it describes (#430). A
                    // reset value is the same class of signal (#437).
                    if (droppedCount > 0) {
                        HintLine(taskDropMessage(droppedCount))
                    }
                    if (coercedCount > 0) {
                        HintLine(taskCoercedMessage(coercedCount))
                    }
                    // Time sections (skipped on the Done filter, where due
                    // buckets carry no meaning); within a section the
                    // current sort still applies. IST-pinned (#124).
                    val bucketing = groupByDay && filter != ServerTaskFilter.Done
                    // Everything time-derived in this list reads clockKey,
                    // the minute-truncated instant the groups are keyed on —
                    // not the raw now(): nanos would miss the memo on every
                    // recomposition, and two different instants would let a
                    // row be coloured overdue inside a group that disagrees.
                    // The cost is a whole minute's granularity, which is the
                    // same cadence the minute ticker already refreshes at.
                    val clockKey = now.truncatedTo(java.time.temporal.ChronoUnit.MINUTES)
                    val sections = remember(visible, bucketing, filter, day, clockKey, clockTick) {
                        if (!groupByDay || filter == ServerTaskFilter.Done) {
                            listOf(null to visible)
                        } else {
                            DueBucket.entries.mapNotNull { b ->
                                val rows = visible.filter { it.dueBucket(day, clockKey) == b }
                                if (rows.isEmpty()) null else b to rows
                            }
                        }
                    }
                    sections.forEach { (bucket, rows) ->
                        Column(modifier = Modifier.fillMaxWidth()) {
                            if (bucket != null) {
                                MiuixText(
                                    "${bucket.title} · ${rows.size}",
                                    style = MiuixTheme.textStyles.subtitle,
                                    color = if (bucket == DueBucket.Overdue) {
                                        MiuixTheme.colorScheme.error
                                    } else {
                                        MiuixTheme.colorScheme.primary
                                    },
                                    modifier = Modifier.padding(top = 8.dp, bottom = 2.dp),
                                )
                            }
                            rows.forEachIndexed { i, t ->
                                // Keyed by task id (#308): these rows are
                                // rebuilt on every sort, filter and bucket
                                // change, and the animation state has to
                                // belong to the task rather than to the slot
                                // it currently sits in — otherwise a re-sort
                                // would replay an entrance for a row that
                                // never left.
                                key(t.id) {
                                    TaskRowSlot(
                                        taskId = t.id,
                                        exiting = t.id in exitingHere,
                                        // A row whose id this filter was
                                        // already showing is drawn in place;
                                        // only a genuinely new one animates.
                                        animateEnter = knownIdsByFilter[rowsFilterName]
                                            ?.contains(t.id) == false,
                                        onExited = ::onRowExited,
                                    ) {
                                        Column {
                                            ServerTaskRow(
                                                task = t,
                                                // Same instant the groups were
                                                // built from, so a row can
                                                // never be coloured overdue
                                                // inside a group that says
                                                // otherwise.
                                                overdue = t.isOverdue(today, clockKey),
                                                today = day,
                                                // Per-row (#288): only the row
                                                // with an in-flight request is
                                                // disabled — plus a row that is
                                                // leaving (#308), which must not
                                                // accept a second tap.
                                                actionsEnabled = t.id !in busyIds &&
                                                    t.id !in exitingHere,
                                                // Leaving (#308): it reads as
                                                // completed while it goes, but
                                                // only in what is drawn — the
                                                // row keeps its own data so the
                                                // bucket it was in does not
                                                // change underneath it.
                                                completed = t.id in exitingHere,
                                                // Bulk mode (#345): checkboxes
                                                // instead of the toggle, and a
                                                // tap toggles membership
                                                // instead of opening the sheet.
                                                bulkMode = bulkMode,
                                                bulkChecked = t.id in bulkSelected,
                                                // A leaving row is not a
                                                // target: opening it would
                                                // race the request that is
                                                // taking it away.
                                                onOpen = {
                                                    if (bulkMode) {
                                                        toggleBulk(t.id)
                                                    } else if (t.id !in exitingHere) {
                                                        selected = t
                                                    }
                                                },
                                                onToggle = {
                                                    if (bulkMode) {
                                                        toggleBulk(t.id)
                                                    } else {
                                                        if (t.isOpen()) doComplete(t) else doReopen(t)
                                                        selected = null
                                                    }
                                                },
                                                // Long-press enters bulk mode
                                                // with this row selected (#345);
                                                // in bulk mode taps toggle, so
                                                // there is nothing to enter.
                                                onLongPress = {
                                                    if (!bulkMode) {
                                                        bulkMode = true
                                                        toggleBulk(t.id)
                                                    }
                                                },
                                                // Per-task Skip (#345): the
                                                // same flow as the sheet's
                                                // Skip button.
                                                onSkip = { doSkip(t) },
                                                // Left-swipe Duplicate (#576):
                                                // same flow as the sheet's
                                                // Duplicate button.
                                                onDuplicate = { doDuplicate(t) },
                                            )
                                            if (i < rows.lastIndex) {
                                                HorizontalDivider(
                                                    modifier = Modifier.padding(start = 56.dp),
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                // Widget display settings moved to Settings -> Home-screen
                // widget: they configure the home screen, not this task
                // list, and they were the only controls below the rows.
                HintLine("Your tasks, shared with your assistant — changes here and from the assistant land in the same list.")
                }
            }

            // Overlay dialogs live INSIDE the scaffold content (not as siblings after it):
            // OverlayDialog renders through the scaffold popup host. M3 sheets/pickers stay out.
        val draft = editing
        if (draft != null) {
            ServerTaskDialog(
                initial = draft,
                isNew = draft.id.isEmpty(),
                onDismiss = { editing = null },
                onDelete = if (draft.id.isEmpty()) null else ({
                    editing = null
                    deleting = tasks.firstOrNull { it.id == draft.id }
                }),
                onSave = { next ->
                    // Unreachable via UI: Save stays disabled until the form is
                    // valid, with "Fill all * fields to enable Save." shown —
                    // but a race between composition and tap must still fail
                    // closed, never write a bad estimate. The dialog stays open
                    // on the bad value so the user fixes it in place.
                    val mins = next.estimatedMinutes.trim().toIntOrNull()
                    if (mins == null || mins < 0) {
                        return@ServerTaskDialog
                    }
                    // Optimistic (#288): the dialog dismisses and the list
                    // patches instantly; the request runs in the background.
                    // Success patches the row with the server answer (revision
                    // included) — no full-reload flicker. Failure reverts.
                    // Offline just fails and reverts; no queue.
                    if (next.id.isEmpty()) {
                        val rep = next.repeatOrNull()
                        val tempId = "__pending__${System.nanoTime()}"
                        val prev = tasks
                        // Open task on the Done filter: nothing visible to patch
                        // (see doDuplicate); the reload on the next resume
                        // converges. Success and failure look the same here
                        // (spin only, #603) — the row cannot render under this
                        // filter, so switch filters to verify.
                        tasks = if (filter == ServerTaskFilter.Done) {
                            prev
                        } else {
                            listOf(
                            ServerTask(
                                id = tempId,
                                name = next.name,
                                speakName = next.speakName,
                                description = next.description,
                                dueDate = next.dueDate,
                                dueTime = next.dueTime,
                                estimatedMinutes = mins,
                                repeatEvery = rep?.every ?: 0,
                                repeatUnit = rep?.unit.orEmpty(),
                                repeatDays = rep?.days.orEmpty(),
                                repeatCustom = rep?.custom == true,
                                repeatRule = rep?.text.orEmpty(),
                                parallelable = next.parallelable,
                            ),
                        ) + prev
                        }
                        editing = null
                        markBusy(tempId, PendingMutation.Keep)
                        scope.launch {
                            try {
                                api.create(
                                    name = next.name,
                                    speakName = next.speakName,
                                    description = next.description,
                                    dueDate = next.dueDate,
                                    dueTime = next.dueTime,
                                    estimatedMinutes = mins,
                                    repeatEvery = rep?.every ?: 0,
                                    repeatUnit = rep?.unit.orEmpty(),
                                    repeatDays = rep?.days.orEmpty(),
                                    repeatCustom = rep?.custom == true,
                                    repeatRule = rep?.text.orEmpty(),
                                    parallelable = next.parallelable,
                                ).fold(
                                    onSuccess = { created ->
                                        // Landed create (#635): a page already
                                        // in flight does not carry this row and
                                        // must not drop the swapped-in copy.
                                        mutationGeneration++
                                        // Only when the placeholder is still there to
                                        // be replaced: if a filter change already
                                        // dropped it, the server row is a genuine
                                        // arrival and must animate in (#308).
                                        if (tasks.any { it.id == tempId }) noteRowShown(created.id)
                                        tasks = tasks.map { if (it.id == tempId) created else it }
                                        pokeWidget()
                                    },
                                    onFailure = { e ->
                                        tasks = prev
                                        fail(e, next.name)
                                    },
                                )
                            } finally {
                                unmarkBusy(tempId)
                            }
                        }
                    } else {
                        // Only resend the recurrence when it actually
                        // changed: an unrelated edit (a name tweak) must
                        // not read as a repeat rewrite, and a task edited
                        // by an older build keeps whatever cadence it has.
                        val was = editing?.repeatOrNull()
                        val nowRep = next.repeatOrNull()
                        val repChanged = was != nowRep
                        val prev = tasks
                        val prevRow = prev.firstOrNull { it.id == next.id }
                        var optimistic = (prevRow ?: ServerTask(id = next.id)).copy(
                            name = next.name,
                            speakName = next.speakName,
                            description = next.description,
                            dueDate = next.dueDate,
                            dueTime = next.dueTime,
                            estimatedMinutes = mins,
                            parallelable = next.parallelable,
                        )
                        if (repChanged && nowRep != null) {
                            optimistic = optimistic.copy(
                                repeatEvery = nowRep.every,
                                repeatUnit = nowRep.unit,
                                repeatDays = nowRep.days,
                                repeatCustom = nowRep.custom,
                                repeatRule = nowRep.text,
                            )
                        }
                        tasks = prev.map { if (it.id == next.id) optimistic else it }
                        editing = null
                        markBusy(next.id, PendingMutation.Keep)
                        scope.launch {
                            try {
                                api.update(
                                    id = next.id,
                                    name = next.name,
                                    speakName = next.speakName,
                                    description = next.description,
                                    dueDate = next.dueDate,
                                    dueTime = next.dueTime,
                                    estimatedMinutes = mins,
                                    repeatEvery = if (repChanged) nowRep?.every else null,
                                    repeatUnit = if (repChanged) nowRep?.unit else null,
                                    repeatDays = if (repChanged) nowRep?.days.orEmpty() else null,
                                    repeatCustom = if (repChanged) nowRep?.custom else null,
                                    repeatRule = if (repChanged) nowRep?.text else null,
                                    parallelable = next.parallelable,
                                    // The revision the dialog read, not a fresh
                                    // lookup: the task may have scrolled out of the
                                    // fetched page, and a null lookup would send
                                    // the edit unguarded (#184).
                                    expectedRevision = next.revision,
                                ).fold(
                                    onSuccess = { saved ->
                                        // Landed edit (#635): a page already in
                                        // flight carries the pre-edit row.
                                        mutationGeneration++
                                        // Purge only when speech/schedule-relevant
                                        // fields moved — or the pre-edit row is
                                        // unknown: exactly the background
                                        // schedule-diff's rule, so a
                                        // description/repeat-only edit keeps live
                                        // speech and notices on both paths (#470
                                        // review). Posted visuals stay either
                                        // way — the task itself is live.
                                        val moved = prevRow == null ||
                                            prevRow.name != next.name ||
                                            prevRow.speakName != next.speakName ||
                                            prevRow.dueDate != next.dueDate ||
                                            prevRow.dueTime != next.dueTime ||
                                            prevRow.estimatedMinutes != mins
                                        if (moved) {
                                            ReminderTts.dropTask(context, next.id)
                                            ReminderTts.cancelFailures(context, next.id)
                                        }
                                        if (prevRow == null) {
                                            // The row was not in the fetched page at
                                            // all: backgrounded (#308) so pulling the
                                            // list in does not blank what is on screen.
                                            silentRefresh = true
                                            refreshTick++
                                        } else {
                                            tasks = tasks.map { if (it.id == next.id) saved else it }
                                        }
                                        pokeWidget()
                                    },
                                    onFailure = { e ->
                                        tasks = prev
                                        if (isConflict(e)) {
                                            // Someone else wrote first: reload silently,
                                            // and reopen the draft once the fresh rows
                                            // land (see the loader) — the edit is not
                                            // lost, and the open dialog is the signal
                                            // to reapply it onto the fresh rows (#603).
                                            // A toast would fight the list it is
                                            // describing. The reopened draft carries
                                            // the fresh revision, so a re-save guards
                                            // against the new server state instead of
                                            // 409ing on the losing one again.
                                            silentRefresh = true
                                            refreshTick++
                                            pendingReopen = next
                                        }
                                        fail(e, next.name)
                                    },
                                )
                            } finally {
                                unmarkBusy(next.id)
                            }
                        }
                    }
                },
            )
        }

        val target = deleting
        if (target != null) {
            OverlayDialog(
                title = "Delete task?",
                show = true,
                onDismissRequest = { deleting = null },
            ) {
                MiuixText("“${target.name}” will be permanently deleted.")
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    MiuixTextButton(
                        text = "Cancel",
                        onClick = { deleting = null },
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(modifier = Modifier.width(20.dp))
                    MiuixTextButton(
                        text = "Delete",
                        onClick = { doDelete(target) },
                        enabled = target.id !in busyIds && target.id !in exitingHere,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
        }
    }

    // Bulk move (#345): one date picker for the whole selection. The
    // dialog closes on confirm only when a batch actually launches: an
    // empty pick or a dropped guard keeps it open, so a confirm-close
    // means something went out. (Dismissal via cancel/back closes without
    // launching, as usual.)
    if (bulkMoveOpen) {
        DueDatePickerDialog(
            initial = "",
            onConfirm = { date ->
                if (doBulkMove(date)) bulkMoveOpen = false
            },
            onDismiss = { bulkMoveOpen = false },
        )
    }

    val open = selected?.let { s -> tasks.firstOrNull { it.id == s.id } ?: s }
    if (open != null) {
        // One clock for the date and the overdue test, so the sheet can
        // never straddle midnight between the two, truncated to the minute
        // for the same reason as the list — otherwise a task due at
        // 14:00:30 could be red in this sheet and not in the list it was
        // just tapped from. IST-pinned (#124).
        val sheetNow = java.time.LocalDateTime.now(IST)
            .truncatedTo(java.time.temporal.ChronoUnit.MINUTES)
        val sheetDay = sheetNow.toLocalDate()
        ServerTaskDetailSheet(
            task = open,
            overdue = open.isOverdue(sheetDay.toString(), sheetNow),
            today = sheetDay,
            actionsEnabled = open.id !in busyIds && open.id !in exitingHere,
            onDismiss = { selected = null },
            onEdit = {
                selected = null
                editing = open.toDraft()
            },
            onToggle = {
                selected = null
                if (open.isOpen()) doComplete(open) else doReopen(open)
            },
            onSkip = {
                selected = null
                doSkip(open)
            },
            onDuplicate = { doDuplicate(open) },
            onDelete = {
                selected = null
                deleting = open
            },
        )
    }
}

/**
 * How long a task row takes to arrive in or leave the list (#308). Short
 * enough to feel immediate, long enough that the eye can follow it.
 */
private const val ROW_ANIM_MS = 220

/**
 * How long the safety net in `doComplete` waits before dropping a leaving row
 * that no slot reported (#308) — a row hidden by a search, so nothing is
 * animating and nothing will call back.
 *
 * Comfortably longer than [ROW_ANIM_MS] rather than just past it: the row's
 * own animation reports first whenever the row is on screen, and under a
 * janked frame that report can be arbitrarily late, so a tight window would
 * have the timer cut the shrink short instead of standing behind it. The cost
 * of the longer wait is only that an invisible row lingers in `tasks` a little
 * longer.
 */
private const val ROW_EXIT_FALLBACK_MS = 500L

/**
 * One task row wrapped in its enter/leave animation (#308).
 *
 * Composed under `key(task.id)`, so the transition belongs to the task: a
 * re-sort or re-filter that merely moves a row does not replay anything, and
 * a row added by a repeat rolling over grows in where it lands. When
 * [exiting] flips true the row shrinks and fades, and only after that does
 * [onExited] run — so the caller drops the row at the moment it has actually
 * finished leaving, instead of yanking it out on the tap.
 *
 * [animateEnter] is read once, when the row first composes: the caller sets it
 * only for a row whose id the list was not already showing, so the first
 * population, a filter switch and a re-sort draw in place and only a row that
 * genuinely arrived animates in.
 */
@Composable
private fun TaskRowSlot(
    taskId: String,
    exiting: Boolean,
    animateEnter: Boolean,
    onExited: (String) -> Unit,
    content: @Composable () -> Unit,
) {
    // Hidden at first only when this row is meant to animate in; otherwise it
    // starts visible and is simply drawn. Rows already composed keep whatever
    // state they are in (that is what the key buys).
    val visibleState = remember { MutableTransitionState(!animateEnter) }
    visibleState.targetState = !exiting
    AnimatedVisibility(
        visibleState = visibleState,
        enter = fadeIn(tween(ROW_ANIM_MS)) +
            expandVertically(tween(ROW_ANIM_MS, easing = FastOutSlowInEasing)),
        exit = fadeOut(tween(ROW_ANIM_MS / 2)) +
            shrinkVertically(tween(ROW_ANIM_MS, easing = FastOutSlowInEasing)),
    ) {
        content()
    }
    // Reported from an effect rather than during composition, so the removal
    // is a state write and not a composition side effect. Keyed on the
    // transition state rather than wrapped in an `if`: an effect inside a
    // conditional branch has no stable identity (Compose lint flags it), and
    // the body's own check is just as cheap.
    LaunchedEffect(taskId, visibleState.currentState, visibleState.targetState) {
        if (!visibleState.currentState && !visibleState.targetState) onExited(taskId)
    }
}

/**
 * Whether a page that went out at [requestedGeneration] is too old to apply
 * now that it has landed at [currentGeneration] (#635).
 *
 * The generation is bumped when a mutation's response lands, so a page
 * requested before that cannot describe the list any more: it may have read
 * the server before the mutation was applied, and the list has already
 * applied it locally. Such a page is discarded and fetched again rather than
 * merged, because the merge has nothing left to protect a row whose exit
 * animation already finished — the exact row that would flicker back.
 *
 * A mutation that is still IN FLIGHT when the page lands is a different
 * case, handled by the merge: its row is carried from the local list, since
 * the page may or may not include it. That is why the generation is bumped on
 * the response and not on the request — a mutation started but not landed is
 * not proof the page predates it.
 */
internal fun isStalePage(requestedGeneration: Int, currentGeneration: Int): Boolean =
    requestedGeneration != currentGeneration

/**
 * The row list to show after a fetch lands (#308, #635).
 *
 * The server stops listing a task the moment it is completed, so a refresh
 * that arrives while that row is still playing its leave animation would pull
 * the row out from under the animation and the list would blink. Rows marked
 * [protectedIds] are therefore kept from the local list, and dropped for real
 * when their animation reports it has finished.
 *
 * A protected row is put back at the index it had, not appended: it is still
 * on screen, and moving it to the end would visibly jump it — and, where the
 * sort keys tie, reorder its neighbours — for the ~220ms it has left. The
 * index is clamped, because the fresh page can be shorter than the one the row
 * came from.
 *
 * The local list wins for every protected id, not just for rows the page
 * omits (#635): a row with a request in flight is also protected, and the
 * page's copy of it is the pre-mutation one — the server may not have applied
 * the request yet. So a protected row that is still in the local list keeps
 * the local version, and one the local list already dropped (a delete or a
 * finished exit) stays dropped even if the page still lists it.
 *
 * [protectedIds] is passed by the caller as it is AT THE MOMENT the response
 * arrives, never as it was before the request went out: a row whose animation
 * finished while the fetch was in flight must not be resurrected by it.
 */
internal fun mergeRefresh(
    fresh: List<ServerTask>,
    previous: List<ServerTask>,
    protectedIds: Set<String>,
): List<ServerTask> {
    if (protectedIds.isEmpty()) return fresh
    // One pass for the local rows, carrying each one's index with it.
    val kept = previous.withIndex().filter { (_, row) -> row.id in protectedIds }
    // The page's copy of a protected row is never used: the local list is
    // authoritative about it. Drop them all, then put the kept ones back.
    val merged = fresh.filterNot { it.id in protectedIds }.toMutableList()
    // Indices ascend (we walk `previous` in order), so inserting each kept row
    // at its own clamped index keeps them in their original relative order.
    kept.forEach { (index, row) -> merged.add(index.coerceAtMost(merged.size), row) }
    return merged
}

/** Flat task row: checkbox toggles complete/reopen, tap opens the
 * detail sheet. Name + one friendly due line; description, estimate,
 * repeat, and timestamps live on the detail page. Overdue open tasks
 * render the due line in error color; done rows dim with a
 * strikethrough. Swipe right skips an open task and swipe left duplicates
 * it (#576) — both snap back and neither replaces the tap. Deliberately
 * cardless — the section stacks the rows with inset dividers. */
@Composable
internal fun ServerTaskRow(
    task: ServerTask,
    overdue: Boolean,
    today: java.time.LocalDate,
    actionsEnabled: Boolean,
    /**
     * Draw the row as completed without the model saying so (#308): a row
     * playing its leave animation reads as done while it goes, but its data
     * is left alone so the bucket it sits in does not change under it.
     */
    completed: Boolean = false,
    /**
     * Bulk selection (#345): checkboxes instead of the complete/reopen
     * toggle, and both tap and checkbox toggle membership.
     */
    bulkMode: Boolean = false,
    bulkChecked: Boolean = false,
    onOpen: () -> Unit,
    onToggle: () -> Unit,
    onLongPress: () -> Unit = {},
    /**
     * Per-task Skip (#345). Null hides it: bulk mode taps toggle, and
     * closed tasks have nothing to skip. Also the right-swipe action
     * (#576), offered for open tasks in normal mode only.
     */
    onSkip: (() -> Unit)? = null,
    /**
     * Per-task Duplicate (#576): the left-swipe action, same flow as the
     * detail sheet's Duplicate. Null disables swiping entirely.
     */
    onDuplicate: (() -> Unit)? = null,
) {
    val done = !task.isOpen() || completed
    // On the Done/All filters a completion leaves the row where it is and
    // only flips its state, so the flip itself is animated here; the Open
    // filter animates the whole row out instead (TaskRowSlot). Colour is what
    // animates — a strikethrough has no animatable form.
    val scheme = MiuixTheme.colorScheme
    val nameColor by animateColorAsState(
        targetValue = if (done) {
            scheme.onSurfaceVariantSummary
        } else {
            scheme.onSurface
        },
        animationSpec = tween(ROW_ANIM_MS),
        label = "taskRowName",
    )
    // Neither swipe dismisses the row (#576): each action is refused after it
    // runs, so the box settles back to rest and the action's own UI owns what
    // happens next — the leave animation for Skip, the placeholder row for
    // Duplicate. Read through `rememberUpdatedState` so the remembered state
    // never holds a stale task or callback after a refresh.
    val currentTask by rememberUpdatedState(task)
    val currentOnSkip by rememberUpdatedState(onSkip)
    val currentOnDuplicate by rememberUpdatedState(onDuplicate)
    val skipSwipeAvailable = task.isOpen() && onSkip != null
    val swipeState = rememberSwipeToDismissBoxState(
        confirmValueChange = { target ->
            when (target) {
                SwipeToDismissBoxValue.StartToEnd -> {
                    // A closed task has nothing to skip: the gesture settles
                    // back untouched rather than doing something else.
                    if (currentTask.isOpen()) currentOnSkip?.invoke()
                    false
                }
                SwipeToDismissBoxValue.EndToStart -> {
                    currentOnDuplicate?.invoke()
                    false
                }
                SwipeToDismissBoxValue.Settled -> true
            }
        },
    )
    SwipeToDismissBox(
        state = swipeState,
        backgroundContent = {
            TaskSwipeBackground(state = swipeState, skipAvailable = skipSwipeAvailable)
        },
        // Bulk mode has no per-row gesture (a swipe would fight the toggle),
        // and a row with a request in flight or one that is leaving must not
        // start another action.
        gesturesEnabled = !bulkMode && actionsEnabled && onDuplicate != null,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth()
                .combinedClickable(onClick = onOpen, onLongClick = onLongPress)
                .padding(horizontal = 4.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (bulkMode) {
                // The selection control: checked state only, the row tap and
                // this box do the same toggle.
                Checkbox(
                    checked = bulkChecked,
                    onCheckedChange = { onToggle() },
                    enabled = actionsEnabled,
                )
            } else {
            MiuixIconButton(onClick = onToggle, enabled = actionsEnabled) {
                // Two different questions, two different answers. The ICON follows
                // what is DRAWN (`done`), so a row that is leaving (#308) shows the
                // filled check its dimmed, struck-through text already implies
                // rather than an empty circle. The LABEL names the action this
                // button is, which is still "complete" while that leave animation
                // runs: the row is being completed, not reopened, and TalkBack
                // reads the label, not the glyph.
                if (done) {
                    MiuixIcon(
                        Icons.Filled.CheckCircle,
                        contentDescription = if (task.isOpen()) "Complete task" else "Reopen task",
                        tint = scheme.primary,
                        modifier = Modifier.size(26.dp),
                    )
                } else {
                    MiuixIcon(
                        Icons.Filled.RadioButtonUnchecked,
                        contentDescription = "Complete task",
                        tint = scheme.onSurfaceVariantSummary,
                        modifier = Modifier.size(26.dp),
                    )
                }
            }
            }
            Column(modifier = Modifier.weight(1f)) {
                MiuixText(
                    task.name,
                    style = MiuixTheme.textStyles.body1,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    textDecoration = if (done) TextDecoration.LineThrough else null,
                    color = nameColor,
                )
                // One line, always all three (#532): due → repeat → parallel.
                // The widget composes its own line from per-placement switches
                // (#536), so it can drop any of the three; the in-app row does
                // not.
                val dueBits = task.dueBits(today)
                if (dueBits.isNotEmpty()) {
                    MiuixText(
                        dueBits,
                        style = MiuixTheme.textStyles.footnote1,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        fontWeight = if (overdue) FontWeight.SemiBold else null,
                        color = if (overdue) {
                            scheme.error
                        } else {
                            scheme.onSurfaceVariantSummary
                        },
                    )
                } else if (task.description.isNotEmpty()) {
                    MiuixText(
                        task.description,
                        style = MiuixTheme.textStyles.footnote1,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        color = scheme.onSurfaceVariantSummary,
                    )
                }
            }
            // No "Has details" glyph (#576): the note is already the row's
            // second line, and tapping the row opens the rest.
            // Per-task Skip (#345): one tap from the row into the same flow as
            // the sheet's Skip. Open tasks in normal mode only: in bulk mode
            // taps toggle membership, and a closed task has nothing to skip.
            if (onSkip != null && task.isOpen() && !bulkMode) {
                MiuixTextButton(
                    text = "Skip",
                    onClick = onSkip,
                    enabled = actionsEnabled,
                    insideMargin = PaddingValues(horizontal = 4.dp),
                )
            }
        }
    }
}

/** What sits behind a task row while it swipes (#576): skip on a right
 * swipe, duplicate on a left swipe. A closed task has no skip action, so its
 * right swipe reveals nothing. */
@Composable
private fun TaskSwipeBackground(
    state: SwipeToDismissBoxState,
    skipAvailable: Boolean,
) {
    val direction = state.dismissDirection
    val scheme = MiuixTheme.colorScheme
    val container = when (direction) {
        SwipeToDismissBoxValue.StartToEnd ->
            if (skipAvailable) scheme.secondaryContainer else Color.Transparent
        SwipeToDismissBoxValue.EndToStart -> scheme.tertiaryContainer
        SwipeToDismissBoxValue.Settled -> Color.Transparent
    }
    Row(
        modifier = Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(12.dp))
            .background(container)
            .padding(horizontal = 20.dp),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (direction == SwipeToDismissBoxValue.StartToEnd && skipAvailable) {
            MiuixIcon(
                Icons.Filled.SkipNext,
                contentDescription = "Skip",
                tint = scheme.onSecondaryContainer,
            )
        } else {
            Spacer(modifier = Modifier.width(24.dp))
        }
        if (direction == SwipeToDismissBoxValue.EndToStart) {
            MiuixIcon(
                Icons.Filled.ContentCopy,
                contentDescription = "Duplicate",
                tint = scheme.onTertiaryContainer,
            )
        } else {
            Spacer(modifier = Modifier.width(24.dp))
        }
    }
}

/** Full detail sheet for one task: every field plus Complete/Reopen,
 * Edit, and Delete actions. Opened by tapping a compact row. */
@Composable
internal fun ServerTaskDetailSheet(
    task: ServerTask,
    overdue: Boolean,
    today: java.time.LocalDate,
    actionsEnabled: Boolean,
    onDismiss: () -> Unit,
    onEdit: () -> Unit,
    onToggle: () -> Unit,
    onSkip: () -> Unit,
    onDuplicate: () -> Unit,
    onDelete: () -> Unit,
) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            modifier = Modifier.fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp)
                .padding(bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // No status badge beside the title (#576): "Open" reads as a dead
            // button and the rest is noise — the row's own filter already
            // says where the task sits, and the Due line below still
            // highlights when the task is overdue.
            MiuixText(
                task.name,
                style = MiuixTheme.textStyles.title1,
                modifier = Modifier.fillMaxWidth(),
            )
            if (task.description.isNotEmpty()) {
                SelectionContainer {
                    MiuixText(
                        task.description,
                        style = MiuixTheme.textStyles.body1,
                    )
                }
            }
            HorizontalDivider()
            DetailLine(
                icon = Icons.Filled.Schedule,
                label = "Due",
                value = when {
                    task.dueDate.isEmpty() -> "No due date"
                    else -> friendlyDue(task.dueDate, task.dueTime, today)
                        .ifEmpty { task.dueDate }
                },
                highlight = overdue,
            )
            DetailLine(
                icon = Icons.Filled.PlayArrow,
                label = "Starts",
                value = when {
                    task.dueDate.isBlank() -> "No due time set"
                    // A date with no time has no start instant at all, so
                    // there is nothing to subtract an estimate from.
                    task.dueMillisOrNull() == null -> "Needs a due time"
                    // A zero estimate has no start of its own. Compared as
                    // instants: the two sides are rendered from different
                    // sources, so equal moments can differ as text.
                    task.startMillisOrNull() == task.dueMillisOrNull() ->
                        "Same as the due time"
                    else -> task.startParts()
                        ?.let { (d, t) -> friendlyDue(d, t, today) }
                        ?.takeIf { it.isNotEmpty() }
                        ?: "Same as the due time"
                },
            )
            DetailLine(
                icon = Icons.Filled.Repeat,
                label = "Repeats",
                value = task.repeatLabel().ifEmpty { "Does not repeat" },
            )
            DetailLine(
                icon = Icons.Filled.Groups,
                label = "Parallel",
                value = if (task.parallelable) {
                    "Yes — can run with other tasks"
                } else {
                    "No"
                },
            )
            if (task.createdAt.isNotEmpty() || task.completedAt.isNotEmpty()) {
                DetailLine(
                    icon = Icons.Filled.History,
                    label = "History",
                    value = listOf(
                        task.createdAt.take(10).takeIf { it.isNotEmpty() }
                            ?.let { "Created $it" },
                        task.completedAt.take(10).takeIf { it.isNotEmpty() }
                            ?.let { if (task.skipped) "Skipped $it" else "Done $it" },
                    ).filterNotNull().joinToString(" · ").ifEmpty { "—" },
                )
            }
            Row(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                MiuixButton(
                    onClick = onToggle,
                    enabled = actionsEnabled,
                    modifier = Modifier.weight(1f),
                    colors = MiuixButtonDefaults.buttonColorsPrimary(),
                ) {
                    MiuixText(if (task.isOpen()) "Complete" else "Reopen")
                }
                // Skip sits beside Complete (#345): the same skip the bulk
                // bar and the notification action run, with the same
                // silent-refresh behaviour as completing. Closed tasks keep
                // Edit here instead.
                if (task.isOpen()) {
                    MiuixButton(
                        onClick = onSkip,
                        enabled = actionsEnabled,
                        modifier = Modifier.weight(1f),
                    ) {
                        MiuixText("Skip")
                    }
                } else {
                    MiuixButton(
                        onClick = onEdit,
                        enabled = actionsEnabled,
                        modifier = Modifier.weight(1f),
                    ) {
                        MiuixIcon(Icons.Filled.Edit, contentDescription = null)
                        Spacer(modifier = Modifier.width(4.dp))
                        MiuixText("Edit")
                    }
                }
            }
            // Edit joins Duplicate on the second row for open tasks; for
            // closed ones the second row is unchanged (Duplicate + Delete).
            if (task.isOpen()) {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    MiuixButton(
                        onClick = onEdit,
                        enabled = actionsEnabled,
                        modifier = Modifier.weight(1f),
                    ) {
                        MiuixIcon(Icons.Filled.Edit, contentDescription = null)
                        Spacer(modifier = Modifier.width(4.dp))
                        MiuixText("Edit")
                    }
                    MiuixButton(
                        onClick = onDuplicate,
                        enabled = actionsEnabled,
                        modifier = Modifier.weight(1f),
                    ) {
                        MiuixIcon(Icons.Filled.ContentCopy, contentDescription = null)
                        Spacer(modifier = Modifier.width(4.dp))
                        MiuixText("Duplicate")
                    }
                }
                // Destructive stays M3: the error-tinted outline carries the
                // "this deletes" meaning, and Miuix button-color customization
                // is unverified — a wrong guess here loses the warning.
                OutlinedButton(
                    onClick = onDelete,
                    enabled = actionsEnabled,
                    colors = ButtonDefaults.outlinedButtonColors(
                        contentColor = MaterialTheme.colorScheme.error,
                    ),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Filled.Delete, contentDescription = null)
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("Delete")
                }
            } else {
            // Duplicate sits beside Delete rather than joining the primary
            // row: three buttons on one line is the cramped case, and both
            // of these are secondary.
            Row(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                MiuixButton(
                    onClick = onDuplicate,
                    enabled = actionsEnabled,
                    modifier = Modifier.weight(1f),
                ) {
                    MiuixIcon(Icons.Filled.ContentCopy, contentDescription = null)
                    Spacer(modifier = Modifier.width(4.dp))
                    MiuixText("Duplicate")
                }
                // Destructive stays M3: the error-tinted outline carries the
                // "this deletes" meaning, and Miuix button-color customization
                // is unverified — a wrong guess here loses the warning.
                OutlinedButton(
                    onClick = onDelete,
                    enabled = actionsEnabled,
                    colors = ButtonDefaults.outlinedButtonColors(
                        contentColor = MaterialTheme.colorScheme.error,
                    ),
                    modifier = Modifier.weight(1f),
                ) {
                    Icon(Icons.Filled.Delete, contentDescription = null)
                    Spacer(modifier = Modifier.width(4.dp))
                    Text("Delete")
                }
            }
            }
        }
    }
}

/** One icon + label + value entry in the detail sheet. Stacked
 * (label above value) so narrow screens never wrap labels mid-word. */
@Composable
internal fun DetailLine(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    label: String,
    value: String,
    highlight: Boolean = false,
) {
    Row(
        verticalAlignment = Alignment.Top,
    ) {
        val scheme = MiuixTheme.colorScheme
        MiuixIcon(
            icon,
            contentDescription = null,
            tint = if (highlight) {
                scheme.error
            } else {
                scheme.onSurfaceVariantSummary
            },
            modifier = Modifier.padding(top = 2.dp),
        )
        Spacer(modifier = Modifier.width(12.dp))
        Column(modifier = Modifier.weight(1f)) {
            MiuixText(
                label,
                style = MiuixTheme.textStyles.footnote1,
                color = scheme.onSurfaceVariantSummary,
            )
            MiuixText(
                value,
                style = MiuixTheme.textStyles.body1,
                color = if (highlight) {
                    scheme.error
                } else {
                    scheme.onSurface
                },
            )
        }
    }
}

/** New/edit dialog for a server task. Everything except Repeats is
 * required (save stays disabled until all are filled); due date/time are
 * picked, not typed. Single-column layout with scrolling chip rows for
 * tall/narrow screens. */
@Composable
internal fun ServerTaskDialog(
    initial: ServerTaskDraft,
    isNew: Boolean,
    onDismiss: () -> Unit,
    onDelete: (() -> Unit)?,
    onSave: (ServerTaskDraft) -> Unit,
) {
    var name by remember(initial) { mutableStateOf(initial.name) }
    var speakName by remember(initial) { mutableStateOf(initial.speakName) }
    var description by remember(initial) { mutableStateOf(initial.description) }
    var dueDate by remember(initial) { mutableStateOf(initial.dueDate) }
    var dueTime by remember(initial) { mutableStateOf(initial.dueTime) }
    var minutes by remember(initial) { mutableStateOf(initial.estimatedMinutes) }
    var repeatEvery by remember(initial) { mutableStateOf(initial.repeatEvery) }
    var repeatUnit by remember(initial) { mutableStateOf(initial.repeatUnit) }
    var repeatDays by remember(initial) { mutableStateOf(initial.repeatDays) }
    var repeatCustom by remember(initial) { mutableStateOf(initial.repeatCustom) }
    var repeatRule by remember(initial) { mutableStateOf(initial.repeatRule) }
    var parallelable by remember(initial) { mutableStateOf(initial.parallelable) }
    var showDatePicker by remember { mutableStateOf(false) }
    var showTimePicker by remember { mutableStateOf(false) }
    // The recurrence has to parse too: a custom condition with no words,
    // or a count outside 1-28, leaves Save disabled with the reason shown
    // under the fields.
    val repeat = ServerTaskDraft(
        repeatEvery = repeatEvery,
        repeatUnit = repeatUnit,
        repeatDays = repeatDays,
        repeatCustom = repeatCustom,
        repeatRule = repeatRule,
    ).repeatOrNull()
    // The selected-days rule (#304): the due date above is the FIRST
    // occurrence, so it has to be one of the days. Gated here rather than
    // discovered on save — the server rejects the contradiction, and a form
    // that enabled Save anyway would fail after the dialog had already
    // dismissed, leaving the user with nothing to fix.
    val daysOnDueDate = dueDateIsSelectedDay(dueDate, repeatDays)
    val formValid = name.trim().isNotEmpty() &&
        description.trim().isNotEmpty() &&
        dueDate.trim().isNotEmpty() &&
        dueTime.trim().isNotEmpty() &&
        (minutes.trim().toIntOrNull()?.let { it >= 0 } == true) &&
        repeat != null &&
        daysOnDueDate

    // Shown conditionally by the caller, so `show` is a constant true —
    // the dialog renders through the screen's Miuix scaffold popup host.
    OverlayDialog(
        title = if (isNew) "New task" else "Edit task",
        show = true,
        onDismissRequest = onDismiss,
    ) {
            Column(
                modifier = Modifier.verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it },
                    label = { Text("Name *") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = speakName,
                    // Bytes, not chars: the builder and the server cap at
                    // SPEAK_NAME_MAX_BYTES bytes, so the field caps the same
                    // way — otherwise a multibyte phrase would shrink on save.
                    // Trim-then-truncate, matching the builder/store/fingerprint
                    // order: truncating first would waste cap on whitespace the
                    // save then trims away. Leading only — trailing space is
                    // still being typed, and the save trims it.
                    onValueChange = { speakName = truncateUtf8Bytes(it.trimStart(), SPEAK_NAME_MAX_BYTES) },
                    label = { Text("Speak as (voice)") },
                    placeholder = { Text("e.g. pay the power bill") },
                    singleLine = true,
                    supportingText = {
                        Text("${speakName.toByteArray(Charsets.UTF_8).size}/$SPEAK_NAME_MAX_BYTES")
                    },
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = description,
                    onValueChange = { description = it },
                    label = { Text("Details *") },
                    minLines = 2,
                    modifier = Modifier.fillMaxWidth(),
                )
                FormLabel("Due")
                val dateInteraction = remember { MutableInteractionSource() }
                val timeInteraction = remember { MutableInteractionSource() }
                OutlinedTextField(
                    value = dueDate,
                    onValueChange = {},
                    readOnly = true,
                    label = { Text("Due date *") },
                    placeholder = { Text("Tap to pick") },
                    singleLine = true,
                    interactionSource = dateInteraction,
                    trailingIcon = {
                        if (dueDate.isNotEmpty()) {
                            // An explicit "no due date" also drops the
                            // time: a time silently reappearing when the
                            // next date is picked is more surprising than
                            // losing it. The recreate flow above is the
                            // opposite case on purpose — there the date
                            // is what the user must choose.
                            IconButton(onClick = { dueDate = ""; dueTime = "" }) {
                                Icon(Icons.Filled.Close, contentDescription = "Clear due date and time")
                            }
                        } else {
                            Icon(Icons.Filled.DateRange, contentDescription = null)
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = dueTime,
                    onValueChange = {},
                    readOnly = true,
                    enabled = dueDate.isNotEmpty(),
                    label = { Text("Time *") },
                    placeholder = { Text("Pick a date first") },
                    singleLine = true,
                    interactionSource = timeInteraction,
                    trailingIcon = {
                        if (dueTime.isNotEmpty()) {
                            IconButton(onClick = { dueTime = "" }) {
                                Icon(Icons.Filled.Close, contentDescription = "Clear due time")
                            }
                        } else {
                            Icon(Icons.Filled.AccessTime, contentDescription = null)
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                )
                // Recreate draft: a kept time with no date yet is the one
                // state the labels don't explain on their own, so say it
                // here — with no toasts, this HintLine is the only surface.
                if (dueDate.isEmpty() && dueTime.isNotEmpty()) {
                    HintLine("Time kept from the completed task — pick a date to keep it.")
                }
                // Tapping a read-only field opens its picker (the trailing
                // icon only clears); Release avoids firing while scrolling.
                LaunchedEffect(dateInteraction) {
                    dateInteraction.interactions.collect {
                        if (it is PressInteraction.Release) showDatePicker = true
                    }
                }
                LaunchedEffect(timeInteraction) {
                    timeInteraction.interactions.collect {
                        if (it is PressInteraction.Release && dueDate.isNotEmpty()) showTimePicker = true
                    }
                }
                FormLabel("Estimate")
                OutlinedTextField(
                    value = minutes,
                    onValueChange = { minutes = it.filter { c -> c.isDigit() } },
                    label = { Text("Minutes *") },
                    placeholder = { Text("30") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    for (m in listOf("5", "15", "30", "60")) {
                        FilterChip(
                            selected = minutes == m,
                            onClick = { minutes = m },
                            label = { Text(m) },
                        )
                    }
                }
                // Recurrence: a real cadence (count + unit, or a set of days) or
                // the user's own words, never a mix — the server rejects the
                // combination. A blank count and no selected days is the
                // one-shot case, so the unit chips only light up once there is
                // a count to apply them to.
                FormLabel("Repeats")
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedTextField(
                        value = repeatEvery,
                        onValueChange = { input ->
                            repeatEvery = input.filter { c -> c.isDigit() }.take(2)
                        },
                        label = { Text("Every") },
                        placeholder = { Text("Never") },
                        singleLine = true,
                        // Disabled while the selection is the active mode, the
                        // same way it is disabled for a custom condition: two
                        // cadences cannot both be the answer, and a field that
                        // accepted input the server would ignore is worse than
                        // one that plainly does not.
                        enabled = !repeatCustom && repeatDays.isEmpty(),
                        keyboardOptions = KeyboardOptions(
                            keyboardType = KeyboardType.Number),
                        modifier = Modifier.width(112.dp),
                    )
                    Row(
                        modifier = Modifier
                            .weight(1f)
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val on = !repeatCustom && repeatDays.isEmpty() && repeatEvery.isNotEmpty()
                        for (unit in REPEAT_UNITS) {
                            FilterChip(
                                selected = on && repeatUnit == unit,
                                enabled = !repeatCustom && repeatDays.isEmpty(),
                                onClick = {
                                    repeatUnit = unit
                                    // Picking a unit with no count means
                                    // every single one of them.
                                    if (repeatEvery.isEmpty()) repeatEvery = "1"
                                },
                                label = { Text(unit.removeSuffix("s").replaceFirstChar { it.uppercase() }) },
                            )
                        }
                    }
                }
                // "Select days" (#304): a peer of the count above, not a variant
                // of the custom condition — the server rolls this cadence over
                // itself, exactly like "every N days". Picking a day clears the
                // count, because a task carrying both is the one thing the
                // server refuses; tap it again to take it back out.
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    for (day in REPEAT_DAYS) {
                        FilterChip(
                            selected = repeatDays.contains(day),
                            enabled = !repeatCustom,
                            onClick = {
                                repeatDays = if (repeatDays.contains(day)) {
                                    repeatDays - day
                                } else {
                                    // Selecting a day also leaves the custom
                                    // mode: the chips and the custom words are
                                    // two answers to one question, and leaving
                                    // the checkbox ticked would save the words
                                    // and silently drop the days.
                                    repeatCustom = false
                                    repeatEvery = ""
                                    canonicalRepeatDays(repeatDays + day)
                                }
                            },
                            label = { Text(dayLabel(day)) },
                        )
                    }
                }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .toggleable(
                            value = repeatCustom,
                            role = Role.Checkbox,
                            onValueChange = {
                                repeatCustom = it
                                // Entering the custom mode drops the selected
                                // days: the chips are disabled from here on, so
                                // leaving them lit would show a selection the
                                // saved task does not have.
                                if (it) repeatDays = emptyList()
                            },
                        ),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Checkbox(
                        checked = repeatCustom,
                        onCheckedChange = null,
                    )
                    MiuixText(
                        "Custom condition",
                        style = MiuixTheme.textStyles.body2,
                    )
                }
                OutlinedTextField(
                    value = repeatRule,
                    onValueChange = { repeatRule = it },
                    label = { Text("Custom condition *") },
                    placeholder = { Text("mon-fri only, every 3rd Friday…") },
                    singleLine = true,
                    enabled = repeatCustom,
                    modifier = Modifier.fillMaxWidth(),
                )
                if (repeatCustom && repeatRule.isBlank()) {
                    HintLine("A custom condition needs the words.")
                } else if (repeatCustom) {
                    // The date above is the first occurrence; the words only
                    // say what comes after it. Worth saying: the two sit far
                    // apart in the form and read like they compete.
                    HintLine("The due date you picked is the first one — this is the rule for the ones after it.")
                } else if (repeatDays.isNotEmpty() && !daysOnDueDate) {
                    // The one state the chips cannot explain, and the reason
                    // Save is disabled: the date is the first occurrence, so it
                    // has to be one of the days picked.
                    HintLine("The due date must be one of the selected days.")
                } else if (repeatDays.isNotEmpty()) {
                    HintLine("Repeats weekly on the selected days.")
                } else if (!repeatCustom && repeatEvery.trim().toIntOrNull()
                    ?.let { it < REPEAT_EVERY_MIN || it > REPEAT_EVERY_MAX } == true
                ) {
                    HintLine("Every $REPEAT_EVERY_MIN-$REPEAT_EVERY_MAX only.")
                }
                if (!formValid) {
                    HintLine("Fill all * fields to enable Save.")
                }
                Row(
                    modifier = Modifier.fillMaxWidth()
                        .toggleable(
                            value = parallelable,
                            role = Role.Checkbox,
                            onValueChange = { parallelable = it },
                        ),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Checkbox(
                        checked = parallelable,
                        onCheckedChange = null,
                    )
                    Column {
                        MiuixText(
                            "Can run in parallel",
                            style = MiuixTheme.textStyles.body2,
                        )
                        MiuixText(
                            "Runs alongside other tasks",
                            style = MiuixTheme.textStyles.footnote1,
                            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                        )
                    }
                }
            }
            Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (onDelete != null) {
                MiuixTextButton(
                    text = "Delete",
                    onClick = onDelete,
                    colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                    modifier = Modifier.weight(1f),
                )
            }
            MiuixTextButton(
                text = "Cancel",
                onClick = onDismiss,
                modifier = Modifier.weight(1f),
            )
            MiuixTextButton(
                text = "Save",
                onClick = {
                    onSave(
                        initial.copy(
                            name = name.trim(),
                            speakName = speakName.trim(),
                            description = description.trim(),
                            dueDate = dueDate.trim(),
                            dueTime = dueTime.trim(),
                            estimatedMinutes = minutes.trim(),
                            // Written from the PARSED recurrence, not the raw
                            // widgets: the update path re-parses this draft and
                            // compares it with what the dialog opened on, so a
                            // "0" left in a one-shot's count would re-parse as an
                            // out-of-range number and read as a change.
                            repeatEvery = if (repeat!!.every > 0) repeat!!.every.toString() else "",
                            repeatUnit = repeat!!.unit,
                            repeatDays = repeat!!.days,
                            repeatCustom = repeat!!.custom,
                            repeatRule = repeat!!.text,
                            parallelable = parallelable,
                        )
                    )
                },
                    // Save stays gated on validity alone: the dialog
                    // dismisses instantly on save and the request runs in the
                    // background (#288), so there is no in-flight state to gate
                    // on here.
                    enabled = formValid,
                    colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                    modifier = Modifier.weight(1f),
                )
            }
    }
    if (showDatePicker) {
        DueDatePickerDialog(
            initial = dueDate,
            onConfirm = { dueDate = it; showDatePicker = false },
            onDismiss = { showDatePicker = false },
        )
    }
    if (showTimePicker) {
        DueTimePickerDialog(
            initial = dueTime,
            onConfirm = { dueTime = it; showTimePicker = false },
            onDismiss = { showTimePicker = false },
        )
    }
}

/** Small section header inside the task dialog form. */
@Composable
internal fun FormLabel(text: String) {
    MiuixText(
        text,
        style = MiuixTheme.textStyles.subtitle,
        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
        modifier = Modifier.padding(top = 4.dp),
    )
}

/** Material3 date picker returning YYYY-MM-DD. The picker speaks
 * UTC-midnight millis, so seed and read back in UTC — seeding IST
 * midnight shifts the highlight a day back on non-IST devices. */
@Composable
internal fun DueDatePickerDialog(
    initial: String,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val initialMillis = remember(initial) {
        val day = runCatching { java.time.LocalDate.parse(initial.trim()) }.getOrNull()
            ?: java.time.LocalDate.now(IST)
        day.atStartOfDay(java.time.ZoneOffset.UTC).toInstant().toEpochMilli()
    }
    val state = rememberDatePickerState(initialSelectedDateMillis = initialMillis)
    DatePickerDialog(
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = {
                val picked = state.selectedDateMillis?.let {
                    java.time.Instant.ofEpochMilli(it).atZone(java.time.ZoneOffset.UTC).toLocalDate().toString()
                } ?: java.time.LocalDate.now(IST).toString()
                onConfirm(picked)
            }) { Text("OK") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    ) {
        DatePicker(state = state)
    }
}

/** Material3 24-hour time picker returning HH:MM; defaults to 09:00. */
@Composable
internal fun DueTimePickerDialog(
    initial: String,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
    title: String = "Due time",
) {
    val (initHour, initMinute) = remember(initial) {
        val parts = initial.trim().split(":")
        val h = parts.getOrNull(0)?.toIntOrNull()?.takeIf { it in 0..23 } ?: 9
        val m = parts.getOrNull(1)?.toIntOrNull()?.takeIf { it in 0..59 } ?: 0
        h to m
    }
    val state = rememberTimePickerState(
        initialHour = initHour,
        initialMinute = initMinute,
        is24Hour = true,
    )
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { TimePicker(state = state) },
        confirmButton = {
            TextButton(onClick = {
                onConfirm("%02d:%02d".format(Locale.US, state.hour, state.minute))
            }) { Text("OK") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

// ── The change marker this device last saw (#178) ────────────────────────────
//
// Deliberately NOT in SettingsBackup. A restored backup would claim a
// revision the new device has never observed, and the first resume would
// then compare the server against a number imported from another phone —
// concluding "changed" and refetching, at best, or "unchanged" and showing a
// list that has never been fetched here, at worst. The cursor is this
// install's own business, so it starts at 0 on every install.
private const val CHANGE_CURSOR_KEY = "task_change_revision"

private fun changePrefs(context: Context) =
    context.applicationContext.getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)

/** The revision this device last observed, or 0 if it has never looked. */
private fun lastSeenChangeRevision(context: Context): Long =
    changePrefs(context).getLong(CHANGE_CURSOR_KEY, 0L)

/** Remember the revision we have now seen. */
private fun noteChangeRevision(context: Context, revision: Long) {
    changePrefs(context).edit().putLong(CHANGE_CURSOR_KEY, revision).apply()
}

private const val LAST_SYNCED_KEY = "tasks_last_synced_at"

/** When the task list was last fetched, or 0 before the first success. */
private fun readLastSyncedAt(context: Context): Long =
    context.applicationContext
        .getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
        .getLong(LAST_SYNCED_KEY, 0L)

/** Persist the last fetch; failures never call this, so a failed load
 * leaves the old stamp untouched. */
private fun writeLastSyncedAt(context: Context, at: Long) {
    context.applicationContext
        .getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
        .edit().putLong(LAST_SYNCED_KEY, at).apply()
}

/**
 * Relative last-synced label (#288): "just now" under a minute, "Xm ago"
 * under an hour, "Xh ago" beyond. Null before the first successful load —
 * the count line shows no stamp rather than an invented one.
 */
internal fun formatLastSynced(syncedAt: Long, nowMillis: Long): String? {
    if (syncedAt <= 0) return null
    val mins = ((nowMillis - syncedAt).coerceAtLeast(0L) / 60_000L)
    return when {
        mins < 1 -> "just now"
        mins < 60 -> "${mins}m ago"
        else -> "${mins / 60}h ago"
    }
}

/** True when the failure is a revision race: someone else wrote first. */
internal fun isConflict(e: Throwable): Boolean =
    "HTTP 409" in (e.message ?: "")

/** Shared copy for unparseable task rows (#430): the count, not the rows. */
internal fun taskDropMessage(dropped: Int): String =
    if (dropped == 1) {
        "1 task could not be parsed — the server sent a row this app cannot read."
    } else {
        "$dropped tasks could not be parsed — the server sent rows this app cannot read."
    }

/** Shared copy for reset task values (#437): rows that parsed only by
 * resetting a mistyped value to its default. Counts ROWS with resets,
 * not reset values: one row with three bad fields counts once (#480
 * review). The count sits in the list; the key, raw value and reset
 * value ride the diagnostics log line for adb readers. */
internal fun taskCoercedMessage(coerced: Int): String =
    if (coerced == 1) {
        "1 task showed reset values."
    } else {
        "$coerced tasks showed reset values."
    }

/**
 * How many tasks one bulk selection may hold (#345). Matches the server's
 * batch cap (BatchMaxOps in internal/tasks/batch.go — keep the two in sync),
 * so a whole selection always fits in one atomic batch and no chunking
 * protocol is needed on either side.
 */
internal const val MAX_BULK_SELECT = 50

/**
 * Selection survives rotation (#345): a Set is not Bundle-saveable, so it
 * rides as a List. The cap still holds on restore — a set cannot grow past
 * it by rotating.
 */
internal val BulkSelectionSaver: Saver<Set<String>, List<String>> =
    Saver(
        save = { it.toList() },
        // Enforce the cap on restore too: rotation cannot grow the set
        // today, but a lowered cap or a corrupt Bundle must not sneak an
        // over-cap selection past the guard into a 422 batch.
        restore = { it.take(MAX_BULK_SELECT).toSet() },
    )

/**
 * Whether the bulk bar is live (#345): a non-empty selection with nothing
 * in flight. A second tap while a batch runs would send a second batch —
 * and a duplicate batch copies twice — so the bar goes dead until the
 * first lands.
 */
internal fun bulkActionsLive(selected: Set<String>, busyIds: Set<String>): Boolean =
    selected.isNotEmpty() && selected.none { it in busyIds }

/**
 * Toggles [id] in a bulk selection: trims it first, so the set, the wire,
 * and any error all name the same id; removes it when present, adds it when
 * there is room, and returns null when the cap refuses a new id (the caller
 * leaves the selection alone). Blank ids never enter the
 * set: one would ride out as an unguarded op and 422 the whole atomic batch.
 */
internal fun toggleBulkId(selected: Set<String>, id: String): Set<String>? {
    val clean = id.trim()
    if (clean.isEmpty()) return selected
    return if (clean in selected) {
        selected - clean
    } else if (selected.size >= MAX_BULK_SELECT) {
        null
    } else {
        selected + clean
    }
}
