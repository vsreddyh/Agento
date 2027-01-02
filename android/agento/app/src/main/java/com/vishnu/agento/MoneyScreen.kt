@file:OptIn(ExperimentalMaterial3Api::class)

package com.vishnu.agento

/**
 * Money section (#571, full client since #632): balances plus recent
 * transactions, with log/edit/delete running over the same health-api
 * contract the agent's miser-money tools speak. Balances are derived
 * server-side (`GET /api/money/balances`); tapping an account lists its
 * recent rows (`GET /api/money/transactions`). Amounts render from int64
 * paise via [formatPaise]; entry parses rupees to paise with no float
 * in between ([parseRupeesToPaise]).
 */

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccountBalanceWallet
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material.icons.filled.DateRange
import androidx.compose.material.icons.filled.Label
import androidx.compose.material.icons.filled.ManageAccounts
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Savings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
// Miuix (HyperOS) design system (#623): aliased where the names collide
// with the material3 wildcard above.
import top.yukonga.miuix.kmp.basic.Button as MiuixButton
import top.yukonga.miuix.kmp.basic.ButtonDefaults as MiuixButtonDefaults
import top.yukonga.miuix.kmp.basic.Card as MiuixCard
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Scaffold as MiuixScaffold
import top.yukonga.miuix.kmp.basic.SmallTopAppBar
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.overlay.OverlayDialog
import top.yukonga.miuix.kmp.theme.MiuixTheme
import top.yukonga.miuix.kmp.utils.PressFeedbackType

@Composable
internal fun MoneyScreen(
    onMenu: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val toasts = remember(scope) { ToastCenter(scope) }
    var accounts by remember { mutableStateOf<List<MoneyAccount>>(emptyList()) }
    var categories by remember { mutableStateOf<List<String>>(emptyList()) }
    var totalPaise by remember { mutableStateOf(0L) }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var loaded by remember { mutableStateOf(false) }
    var openAccount by remember { mutableStateOf<MoneyAccount?>(null) }
    // Log sheet state; edit/delete live in the drill-in view, where the
    // rows are. Both dialogs compose inside the scaffold below.
    var logging by remember { mutableStateOf(false) }
    // Idempotency key follows the draft content: a byte-identical retry
    // after an ambiguous failure replays as a no-op, while an edited draft
    // mints a fresh key (the server rejects same-key-different-payload).
    // Reset on success so logging the same values again is a new row.
    var logKey by remember { mutableStateOf("") }
    var logHash by remember { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf(false) }
    // Set when the pickers' source lists fail to load: the dialog shows
    // the failure with a retry instead of silently filing under fallbacks.
    var listsFailed by remember { mutableStateOf(false) }
    // Manage-accounts sheet state; the dialog composes inside the scaffold
    // below alongside the log sheet.
    var managing by remember { mutableStateOf(false) }
    var acctSaving by remember { mutableStateOf(false) }
    // Manage-categories sheet state; shares the scaffold with the log and
    // accounts sheets.
    var managingCats by remember { mutableStateOf(false) }
    var catSaving by remember { mutableStateOf(false) }
    // Manage-budgets sheet state; shares the scaffold with the other sheets.
    var managingBudgets by remember { mutableStateOf(false) }
    var budgetSaving by remember { mutableStateOf(false) }
    var budgets by remember { mutableStateOf<List<MoneyBudget>>(emptyList()) }

    fun fail(e: Throwable) {
        val fe = friendlyError(e.message ?: e.javaClass.simpleName)
        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
    }

    fun load(silent: Boolean = false) {
        if (!silent) { busy = true; error = "" }
        scope.launch {
            MoneyApi(context).balances().fold(
                onSuccess = {
                    accounts = it.first
                    totalPaise = it.second
                    loaded = true
                },
                onFailure = { e ->
                    error = e.message ?: e.javaClass.simpleName
                    loaded = true
                },
            )
            // Categories are user-managed from this screen (manage sheet
            // below), so every balances load refreshes them; a failed
            // fetch is surfaced in the sheets instead of silently
            // filing under ["other"].
            MoneyApi(context).listCategories().fold(
                onSuccess = { categories = it; listsFailed = false },
                onFailure = { listsFailed = true },
            )
            // Budgets feed the manage-budgets sheet; a failed fetch rides
            // the same flag so the sheet shows a retry, not an empty list.
            MoneyApi(context).listBudgets().fold(
                onSuccess = { budgets = it },
                onFailure = { listsFailed = true },
            )
            busy = false
        }
    }

    fun saveNew(draft: MoneyDraft) {
        if (saving) return
        // Same content retried after an ambiguous failure reuses the key
        // (the server no-ops it); changed content mints a fresh one, since
        // reusing a key across payloads is always rejected. The key resets
        // on success so logging the same values again is a new row.
        val h = draft.toString()
        if (logKey.isEmpty() || logHash != h) {
            logKey = java.util.UUID.randomUUID().toString()
            logHash = h
        }
        saving = true
        scope.launch {
            MoneyApi(context).logTransaction(
                date = draft.date.ifBlank { java.time.LocalDate.now(IST).toString() },
                amountPaise = draft.amountPaise,
                type = draft.type,
                category = draft.category.ifBlank { "other" },
                account = draft.account,
                sendingTo = draft.sendingTo.ifBlank { null },
                note = draft.note,
                idempotencyKey = logKey,
            ).fold(
                onSuccess = {
                    logging = false
                    logKey = ""
                    logHash = null
                    toasts.toast("Transaction saved.", ToastKind.Success)
                    load(silent = true)
                },
                onFailure = { fail(it) },
            )
            saving = false
        }
    }

    LaunchedEffect(Unit) { load() }

    fun createAcct(name: String, openingPaise: Long, onDone: () -> Unit = {}) {
        if (acctSaving) return
        acctSaving = true
        scope.launch {
            MoneyApi(context).createAccount(name, openingPaise).fold(
                onSuccess = {
                    toasts.toast("Account created.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            acctSaving = false
        }
    }

    fun editAcct(id: String, newName: String?, openingPaise: Long?, onDone: () -> Unit = {}) {
        if (acctSaving) return
        if (newName == null && openingPaise == null) {
            toasts.toast("Already up to date — no changes to save.", ToastKind.Info)
            return
        }
        acctSaving = true
        scope.launch {
            MoneyApi(context).editAccount(id, newName, openingPaise).fold(
                onSuccess = {
                    toasts.toast("Account saved.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            acctSaving = false
        }
    }

    fun toggleArchiveAcct(a: MoneyAccount) {
        if (acctSaving) return
        acctSaving = true
        scope.launch {
            (if (a.archived) MoneyApi(context).unarchiveAccount(a.id)
            else MoneyApi(context).archiveAccount(a.id)).fold(
                onSuccess = {
                    toasts.toast(if (a.archived) "Account unarchived." else "Account archived.", ToastKind.Success)
                    load(silent = true)
                },
                onFailure = { fail(it) },
            )
            acctSaving = false
        }
    }

    fun createCat(name: String, onDone: () -> Unit = {}) {
        if (catSaving) return
        catSaving = true
        scope.launch {
            MoneyApi(context).createCategory(name).fold(
                onSuccess = {
                    toasts.toast("Category created.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            catSaving = false
        }
    }

    fun renameCat(old: String, new: String, onDone: () -> Unit = {}) {
        if (catSaving) return
        if (old == new) {
            toasts.toast("Already up to date — no changes to save.", ToastKind.Info)
            return
        }
        catSaving = true
        scope.launch {
            MoneyApi(context).renameCategory(old, new).fold(
                onSuccess = {
                    toasts.toast("Category renamed.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            catSaving = false
        }
    }

    fun deleteCat(name: String, reassignTo: String?, onDone: () -> Unit = {}) {
        if (catSaving) return
        catSaving = true
        scope.launch {
            MoneyApi(context).deleteCategory(name, reassignTo).fold(
                onSuccess = {
                    toasts.toast("Category deleted.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            catSaving = false
        }
    }

    fun createBudget(category: String, month: String, limitPaise: Long, onDone: () -> Unit = {}) {
        if (budgetSaving) return
        budgetSaving = true
        scope.launch {
            MoneyApi(context).createBudget(category, month, limitPaise).fold(
                onSuccess = {
                    toasts.toast("Budget created.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            budgetSaving = false
        }
    }

    fun updateBudget(id: String, limitPaise: Long, onDone: () -> Unit = {}) {
        if (budgetSaving) return
        budgetSaving = true
        scope.launch {
            MoneyApi(context).updateBudget(id, limitPaise).fold(
                onSuccess = {
                    toasts.toast("Budget saved.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            budgetSaving = false
        }
    }

    fun deleteBudget(id: String, onDone: () -> Unit = {}) {
        if (budgetSaving) return
        budgetSaving = true
        scope.launch {
            MoneyApi(context).deleteBudget(id).fold(
                onSuccess = {
                    toasts.toast("Budget deleted.", ToastKind.Success)
                    load(silent = true)
                    onDone()
                },
                onFailure = { fail(it) },
            )
            budgetSaving = false
        }
    }

    // Account drill-in is in-screen state (not a destination): back returns
    // to balances without touching navigation.
    val open = openAccount
    if (open != null) {
        MoneyTransactionsView(
            account = open,
            onBack = { openAccount = null },
            // A drill-in write moves balances and totals: the parent list
            // behind this view must converge too, not just the open ledger.
            onChanged = { load(silent = true) },
        )
        return
    }

    Box(modifier = Modifier.fillMaxSize()) {
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = "Money",
                navigationIcon = {
                    MiuixIconButton(onClick = onMenu) {
                        MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                    }
                },
                actions = {
                    MiuixIconButton(onClick = { logging = true }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.Add, contentDescription = "Log transaction")
                    }
                    MiuixIconButton(onClick = { managing = true }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.ManageAccounts, contentDescription = "Manage accounts")
                    }
                    MiuixIconButton(onClick = { managingCats = true }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.Label, contentDescription = "Manage categories")
                    }
                    MiuixIconButton(onClick = { managingBudgets = true }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.Savings, contentDescription = "Manage budgets")
                    }
                    MiuixIconButton(onClick = { load() }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.Refresh, contentDescription = "Refresh")
                    }
                },
            )
        },
    ) { padding ->
        Column(modifier = Modifier.fillMaxSize().padding(padding)) {
            if (busy) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            // A failed refresh keeps old balances but says so — stale data
            // must not read as fresh.
            if (error.isNotEmpty()) {
                ErrorCard(raw = error, onRetry = { load() },
                    modifier = Modifier.padding(12.dp))
            }
            if (loaded && accounts.isEmpty() && error.isEmpty()) {
                EmptyState(
                    icon = Icons.Filled.AccountBalanceWallet,
                    title = "No accounts yet",
                    subtitle = "Create one with Manage accounts above — balances appear here once they exist.",
                )
            }
            if (accounts.isNotEmpty()) {
                MiuixCard(modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        MiuixText(
                            "Total (active)",
                            style = MiuixTheme.textStyles.body1,
                            modifier = Modifier.weight(1f),
                        )
                        MiuixText(
                            formatPaise(totalPaise),
                            style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
                        )
                    }
                }
            }
            LazyColumn(
                modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(vertical = 8.dp),
            ) {
                items(accounts, key = { it.id }) { account ->
                    MiuixCard(
                        onClick = { openAccount = account },
                        pressFeedbackType = PressFeedbackType.Sink,
                        showIndication = true,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                MiuixText(
                                    account.name.ifEmpty { "(unnamed account)" },
                                    style = MiuixTheme.textStyles.body1,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (account.archived) {
                                    MiuixText(
                                        "archived",
                                        style = MiuixTheme.textStyles.footnote2,
                                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                    )
                                }
                            }
                            MiuixText(
                                formatPaise(account.balancePaise),
                                style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
                            )
                        }
                    }
                }
            }
        }
        // Inside the scaffold: the log form's spinner renders through its
        // popup host (same rule as the other migrated screens).
        if (logging) {
            MoneyTransactionDialog(
                initial = null,
                accounts = accounts.filter { !it.archived }.map { it.name },
                categories = categories.ifEmpty { listOf("other") },
                listsFailed = listsFailed,
                onReloadLists = { load(silent = true) },
                onDismiss = { logging = false },
                onSave = ::saveNew,
                onDelete = null,
                saving = saving,
            )
        }
        if (managing) {
            MoneyAccountsDialog(
                accounts = accounts,
                onDismiss = { if (!acctSaving) managing = false },
                onCreate = ::createAcct,
                onEdit = ::editAcct,
                onToggleArchive = ::toggleArchiveAcct,
                saving = acctSaving,
            )
        }
        if (managingCats) {
            val api = remember(context) { MoneyApi(context) }
            MoneyCategoriesDialog(
                categories = categories,
                listsFailed = listsFailed,
                onReloadLists = { load(silent = true) },
                onDismiss = { if (!catSaving) managingCats = false },
                onCreate = ::createCat,
                onRename = ::renameCat,
                onPreviewDelete = { name, to -> api.deleteCategoryPreview(name, to) },
                onDelete = ::deleteCat,
                saving = catSaving,
            )
        }
        if (managingBudgets) {
            val api = remember(context) { MoneyApi(context) }
            MoneyBudgetsDialog(
                budgets = budgets,
                categories = categories,
                listsFailed = listsFailed,
                onReloadLists = { load(silent = true) },
                onDismiss = { if (!budgetSaving) managingBudgets = false },
                onCreate = ::createBudget,
                onUpdate = ::updateBudget,
                onPreviewDelete = { id -> api.deleteBudgetPreview(id) },
                onDelete = ::deleteBudget,
                saving = budgetSaving,
            )
        }
        ToastHost(center = toasts, modifier = Modifier.fillMaxWidth())
    }
    }
}

@Composable
private fun MoneyTransactionsView(
    account: MoneyAccount,
    onBack: () -> Unit,
    onChanged: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var rows by remember { mutableStateOf<List<MoneyTransaction>>(emptyList()) }
    var total by remember { mutableStateOf(0L) }
    var truncated by remember { mutableStateOf(false) }
    var nextOffset by remember { mutableStateOf<Int?>(null) }
    var error by remember { mutableStateOf("") }
    var appendError by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var appending by remember { mutableStateOf(false) }
    var loaded by remember { mutableStateOf(false) }
    // Edit/delete/log state lives here (not in the dialog): the confirm
    // and the forms all render inside this view's scaffold content.
    var categories by remember { mutableStateOf<List<String>>(emptyList()) }
    var accounts by remember { mutableStateOf<List<MoneyAccount>>(emptyList()) }
    var logging by remember { mutableStateOf(false) }
    // Idempotency key follows the draft content: a byte-identical retry
    // after an ambiguous failure replays as a no-op, while an edited draft
    // mints a fresh key (the server rejects same-key-different-payload).
    // Reset on success so logging the same values again is a new row.
    var logKey by remember { mutableStateOf("") }
    var logHash by remember { mutableStateOf<String?>(null) }
    var editingTx by remember { mutableStateOf<MoneyTransaction?>(null) }
    var deletingTx by remember { mutableStateOf<MoneyTransaction?>(null) }
    var saving by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    // Spinner sources gate the Add button: opening the log sheet before
    // the category list lands would silently file under the "other"
    // fallback with no loading state to tell in-flight apart from failed.
    var refsReady by remember { mutableStateOf(false) }
    // Set when a spinner source fails: the dialog shows the failure with
    // a retry instead of silently filing under fallback values.
    var listsFailed by remember { mutableStateOf(false) }
    val toasts = remember(scope) { ToastCenter(scope) }

    fun fail(e: Throwable) {
        val fe = friendlyError(e.message ?: e.javaClass.simpleName)
        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
    }

    fun load(silent: Boolean = false, offset: Int = 0, append: Boolean = false) {
        // Appends track their own in-flight flag: the button stays enabled
        // while busy is untouched on the silent path, so a second tap would
        // fire a duplicate page (same offset appended twice, ids doubled in
        // a keyed list). The shared busy flag is only for full loads, so a
        // finished append never hides an in-flight refresh either.
        if (append) {
            if (appending) return
            appending = true
        } else if (!silent) {
            busy = true
            error = ""
            appendError = ""
        }
        scope.launch {
            // Unflagged rows never expire: a wide window with paging. Newest
            // first (server order=desc), 100 per page — the subtitle counts
            // whether older rows remain, and an explicit control fetches
            // them via offset=next_offset (no silent dead end at 100).
            // Filtered by stable account id, so a rename never breaks the
            // drill-in the way a cached name would. The window is
            // 1970-01-01..2100-12-31: balances derive from all live rows
            // with no date cap, so a bounded window would hide
            // out-of-window rows the total includes.
            MoneyApi(context).transactions(
                start = "1970-01-01",
                end = "2100-12-31",
                account = account.id,
                limit = 100,
                offset = offset,
            ).fold(
                onSuccess = { page ->
                    rows = if (append) rows + page.rows else page.rows
                    total = page.total
                    truncated = page.truncated
                    nextOffset = if (page.truncated) offset + page.rows.size else null
                    if (append) appendError = "" else error = ""
                    loaded = true
                },
                onFailure = { e ->
                    val msg = e.message ?: e.javaClass.simpleName
                    if (append) appendError = msg else error = msg
                    loaded = true
                },
            )
            if (append) appending = false else busy = false
        }
    }

    fun saveNew(draft: MoneyDraft) {
        if (saving) return
        // Same content retried after an ambiguous failure reuses the key
        // (the server no-ops it); changed content mints a fresh one, since
        // reusing a key across payloads is always rejected. The key resets
        // on success so logging the same values again is a new row.
        val h = draft.toString()
        if (logKey.isEmpty() || logHash != h) {
            logKey = java.util.UUID.randomUUID().toString()
            logHash = h
        }
        saving = true
        scope.launch {
            MoneyApi(context).logTransaction(
                date = draft.date.ifBlank { java.time.LocalDate.now(IST).toString() },
                amountPaise = draft.amountPaise,
                type = draft.type,
                category = draft.category.ifBlank { "other" },
                account = draft.account,
                sendingTo = draft.sendingTo.ifBlank { null },
                note = draft.note,
                idempotencyKey = logKey,
            ).fold(
                onSuccess = {
                    logging = false
                    logKey = ""
                    logHash = null
                    toasts.toast("Transaction saved.", ToastKind.Success)
                    load(silent = true)
                    onChanged()
                },
                onFailure = { fail(it) },
            )
            saving = false
        }
    }

    fun saveEdit(id: String, draft: MoneyDraft, originalNote: String) {
        if (saving) return
        saving = true
        scope.launch {
            MoneyApi(context).editTransaction(
                id = id,
                amountPaise = draft.amountPaise,
                // Type is immutable on edit (#679); a transfer's category is
                // not meaningful, so leave it untouched too.
                category = if (draft.type == "transfer") null else draft.category,
                account = draft.account,
                sendingTo = draft.sendingTo.ifBlank { null },
                date = draft.date,
                // #664: an untouched note is omitted (the server leaves it
                // alone) instead of echoed back — echoing a legacy blank
                // note would read as clearing it and be rejected.
                note = if (draft.note == originalNote) null else draft.note,
            ).fold(
                onSuccess = {
                    editingTx = null
                    toasts.toast("Transaction saved.", ToastKind.Success)
                    load(silent = true)
                    onChanged()
                },
                onFailure = { fail(it) },
            )
            saving = false
        }
    }

    fun doDelete(t: MoneyTransaction) {
        if (deleting) return
        deletingTx = null
        editingTx = null
        deleting = true
        scope.launch {
            try {
                MoneyApi(context).deleteTransaction(t.id).fold(
                    onSuccess = {
                        toasts.toast("Transaction deleted.", ToastKind.Success)
                        load(silent = true)
                        onChanged()
                    },
                    onFailure = { fail(it) },
                )
            } finally {
                deleting = false
            }
        }
    }
    LaunchedEffect(account.id) { load() }
    // Spinner sources load once with the rows: accounts for the forms'
    // account pickers (unarchived first, the row's own account kept), and
    // the category set with the `other` fallback intact.
    fun reloadLists(onDone: () -> Unit = {}) {
        scope.launch {
            var ok = true
            if (MoneyApi(context).listAccounts().onSuccess { accounts = it }.isFailure) ok = false
            if (MoneyApi(context).listCategories().onSuccess { categories = it }.isFailure) ok = false
            // Ready either way: listsFailed carries the failure state, so
            // the dialog can offer a retry instead of stranding Add on
            // a permanent loading gate.
            listsFailed = !ok
            refsReady = true
            onDone()
        }
    }
    LaunchedEffect(Unit) { reloadLists() }

    Box(modifier = Modifier.fillMaxSize()) {
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = account.name,
                navigationIcon = {
                    MiuixIconButton(onClick = onBack) {
                        MiuixIcon(Icons.Filled.ArrowBack, contentDescription = "Back")
                    }
                },
                actions = {
                    // Disabled while appending too: a refresh racing an
                    // in-flight append would discard the appended page
                    // when it lands second (whichever finishes last
                    // wins `rows`).
                    MiuixIconButton(onClick = { logging = true }, enabled = !busy && !appending && refsReady) {
                        MiuixIcon(Icons.Filled.Add, contentDescription = "Log transaction")
                    }
                    MiuixIconButton(onClick = { load() }, enabled = !busy && !appending) {
                        MiuixIcon(Icons.Filled.Refresh, contentDescription = "Refresh")
                    }
                },
            )
        },
    ) { padding ->
        Column(modifier = Modifier.fillMaxSize().padding(padding)) {
            if (busy) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            // A failed refresh keeps old rows but says so — stale data must
            // not read as fresh.
            if (error.isNotEmpty()) {
                ErrorCard(raw = error, onRetry = { load() },
                    modifier = Modifier.padding(12.dp))
            }
            if (loaded && rows.isEmpty() && error.isEmpty()) {
                EmptyState(
                    icon = Icons.Filled.AccountBalanceWallet,
                    title = "No transactions",
                    subtitle = "Rows logged on ${account.name} appear here, newest first.",
                )
            }
            if (loaded && rows.isNotEmpty() && error.isEmpty()) {
                val showing = if (truncated) {
                    "Showing newest ${rows.size} of $total"
                } else {
                    val n = rows.size
                    "$n transaction" + if (n == 1) "" else "s"
                }
                MiuixText(
                    showing,
                    style = MiuixTheme.textStyles.footnote2,
                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 4.dp),
                )
            }
            LazyColumn(
                modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(vertical = 8.dp),
            ) {
                items(rows, key = { it.id }) { row ->
                    MiuixCard(
                        onClick = { editingTx = row },
                        pressFeedbackType = PressFeedbackType.Sink,
                        showIndication = true,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                val title = when (row.type) {
                                    "transfer" -> {
                                        val dst = row.sendingToAccount.ifEmpty { "?" }
                                        "${row.account} → $dst"
                                    }
                                    else -> row.category.ifEmpty { row.type }
                                }
                                MiuixText(
                                    title.ifEmpty { "(untitled)" },
                                    style = MiuixTheme.textStyles.body1,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                val meta = buildString {
                                    if (row.date.isNotEmpty()) append(row.date)
                                    if (row.note.isNotEmpty()) {
                                        if (isNotEmpty()) append(" · ")
                                        append(row.note)
                                    }
                                }
                                if (meta.isNotEmpty()) {
                                    MiuixText(
                                        meta,
                                        style = MiuixTheme.textStyles.footnote2,
                                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            val signed = when (row.type) {
                                "income" -> "+${formatPaise(row.amountPaise)}"
                                "expense" -> "-${formatPaise(row.amountPaise)}"
                                else -> formatPaise(row.amountPaise)
                            }
                            MiuixText(
                                signed,
                                style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
                                color = when (row.type) {
                                    "income" -> MiuixTheme.colorScheme.primary
                                    "expense" -> MiuixTheme.colorScheme.error
                                    else -> MiuixTheme.colorScheme.onSurface
                                },
                            )
                        }
                    }
                }
                // Older rows are one tap away, not a dead end: the server
                // pages newest-first, so offset=next_offset continues where
                // this page stopped and appends below. A failed append keeps
                // its own retry inline instead of hiding the button; an
                // in-flight append disables it (plus inline progress) so a
                // double-tap cannot append the same page twice.
                val more = nextOffset
                if (loaded && truncated && error.isEmpty() && more != null) {
                    item {
                        if (appendError.isEmpty()) {
                            if (appending) {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            } else {
                                MiuixButton(
                                    onClick = { load(silent = true, offset = more, append = true) },
                                    // A write's silent reload races an append
                                    // (last-writer-wins on rows), so paging
                                    // waits while a save/delete is in flight.
                                    enabled = !busy && !saving && !deleting,
                                    modifier = Modifier.fillMaxWidth(),
                                ) {
                                    MiuixText("Show older transactions")
                                }
                            }
                        } else {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                MiuixText(
                                    "Couldn't load older transactions.",
                                    style = MiuixTheme.textStyles.footnote1,
                                    color = MiuixTheme.colorScheme.error,
                                    modifier = Modifier.weight(1f),
                                )
                                MiuixTextButton(
                                    text = "Retry",
                                    onClick = { load(silent = true, offset = more, append = true) },
                                    enabled = !busy && !saving && !deleting,
                                )
                            }
                        }
                    }
                }
            }
        }
        // Inside the scaffold: the form and confirm render through its
        // popup host (same rule as the other migrated screens).
        if (logging) {
            MoneyTransactionDialog(
                initial = null,
                // An archived ledger offers no valid default: fall back to
                // the first unarchived account instead of preselecting one
                // the server will always reject.
                defaultAccount = if (account.archived) "" else account.name,
                ready = refsReady,
                accounts = accounts.filter { !it.archived }.map { it.name },
                categories = categories.ifEmpty { listOf("other") },
                listsFailed = listsFailed,
                onReloadLists = ::reloadLists,
                locked = appending,
                onDismiss = { logging = false },
                onSave = ::saveNew,
                onDelete = null,
                saving = saving,
            )
        }
        val edit = editingTx
        if (edit != null) {
            MoneyTransactionDialog(
                initial = edit,
                ready = refsReady,
                accounts = (accounts.filter { !it.archived }.map { it.name } + edit.account)
                    .distinct().filter { it.isNotEmpty() },
                categories = (categories.ifEmpty { listOf("other") } + edit.category).distinct(),
                listsFailed = listsFailed,
                onReloadLists = ::reloadLists,
                locked = appending,
                onDismiss = { editingTx = null },
                onSave = { saveEdit(edit.id, it, edit.note) },
                onDelete = { deletingTx = edit },
                saving = saving,
            )
        }
        val del = deletingTx
        if (del != null) {
            OverlayDialog(
                title = "Delete transaction?",
                show = true,
                onDismissRequest = { deletingTx = null },
            ) {
                MiuixText("This entry will stop appearing in the ledger. Balances update at once; the row itself is removed for good after 10 days.")
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    MiuixTextButton(
                        text = "Cancel",
                        onClick = { deletingTx = null },
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(modifier = Modifier.width(20.dp))
                    MiuixTextButton(
                        text = "Delete",
                        onClick = { doDelete(del) },
                        enabled = !deleting && !appending,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
        ToastHost(center = toasts, modifier = Modifier.fillMaxWidth())
    }
    }
}

/** The three transaction kinds, in server spelling. */
private val MONEY_TYPES = listOf("expense", "income", "transfer")

private fun moneyTypeLabel(t: String) = when (t) {
    "income" -> "Income"
    "transfer" -> "Transfer"
    else -> "Expense"
}

/**
 * Why a money row's date can't be saved, or null when it can. A new row may
 * not be dated after [today] (IST); an edit may not *move* a row into the
 * future either, but keeping a legacy row's own future date untouched stays
 * valid so existing future-dated rows remain editable instead of stranded.
 * Blank or unparseable input is not judged here: the form's "Pick a date."
 * covers blank, and the read-only field only ever holds a picked or stored
 * ISO date. Pure on purpose (today is passed in), so it unit-tests on the JVM.
 */
internal fun moneyDateProblem(
    date: String,
    today: java.time.LocalDate,
    originalDate: String? = null,
): String? {
    val picked = runCatching { java.time.LocalDate.parse(date.trim()) }.getOrNull() ?: return null
    val original = originalDate?.let { runCatching { java.time.LocalDate.parse(it.trim()) }.getOrNull() }
    if (picked == original) return null
    return if (picked.isAfter(today)) "Pick today or an earlier date." else null
}

/** Editable snapshot of one transaction row; `initial == null` is a new row. */
private data class MoneyDraft(
    val date: String,
    val amountPaise: Long,
    val type: String,
    val category: String,
    val account: String,
    val sendingTo: String,
    val note: String,
)

/**
 * Add/edit form for one transaction (log when [initial] is null). A
 * transaction's type is fixed once logged (#679): editing shows a locked
 * type label instead of a picker and omits `type` from the request (#667).
 * All fields validate inline and Save stays disabled until the obvious
 * client-side misses are fixed: a parseable positive amount, an account,
 * a date, a note (#664: required on log; on edit an unchanged note is
 * omitted, so a pre-#664 untitled row stays editable without inventing
 * one — while a cleared note stays disabled), and — for transfers — a
 * different destination account. The server still has the final say
 * (archived moves, races, auth). The dialog (and the delete confirm the
 * caller pairs it with) must compose inside a Miuix scaffold:
 * the spinner and confirm render through its popup host.
 */
@Composable
private fun MoneyTransactionDialog(
    initial: MoneyTransaction?,
    defaultAccount: String = "",
    ready: Boolean = true,
    accounts: List<String>,
    categories: List<String>,
    listsFailed: Boolean = false,
    onReloadLists: () -> Unit = {},
    locked: Boolean = false,
    onDismiss: () -> Unit,
    onSave: (MoneyDraft) -> Unit,
    onDelete: (() -> Unit)?,
    saving: Boolean,
) {
    var type by remember(initial) { mutableStateOf(initial?.type?.takeIf { it in MONEY_TYPES } ?: "expense") }
    var amountText by remember(initial) {
        mutableStateOf(if (initial == null) "" else paiseToRupeesInput(initial.amountPaise))
    }
    // "other" is always a valid category (the blank fallback); the account
    // defaults to the first offered one so a fresh log rarely needs the
    // picker touched at all.
    var category by remember(initial) {
        mutableStateOf(initial?.category?.takeIf { it.isNotBlank() } ?: "other")
    }
    var account by remember(initial) {
        // Editing keeps the row's own account; a fresh log defaults to the
        // caller's account (the drilled-in one in the transactions view) so
        // the common case needs no picker trip.
        mutableStateOf(initial?.account?.takeIf { it.isNotBlank() } ?: defaultAccount.ifBlank { accounts.firstOrNull().orEmpty() })
    }
    var sendingTo by remember(initial) { mutableStateOf(initial?.sendingToAccount ?: "") }
    var date by remember(initial) { mutableStateOf(initial?.date ?: java.time.LocalDate.now(IST).toString()) }
    var note by remember(initial) { mutableStateOf(initial?.note ?: "") }
    var showDate by remember { mutableStateOf(false) }

    val paise = remember(amountText) { parseRupeesToPaise(amountText) }
    // A future date is a field-level miss like a blank one: the date field
    // turns red and the hint line says why, while Save stays disabled.
    val today = java.time.LocalDate.now(IST)
    val dateProblem = moneyDateProblem(date, today, initial?.date)
    // Gated on the spinner sources like the Add button: opening a sheet
    // before the account/category lists land would file under fallbacks
    // with nothing to tell in-flight apart from failed. A failed fetch is
    // worse than a slow one — the sheet says so and offers a retry instead
    // of a submittable fallback.
    val hint = if (!ready) {
        "Loading lists…"
    } else if (listsFailed) {
        "Couldn't load accounts and categories — check the connection, then reload."
    } else if (locked) {
        "Still loading older rows — saving unlocks when they land."
    } else {
        rupeesProblem(amountText)
            ?: if (account.isBlank()) "Pick an account."
            else if (type == "transfer" && sendingTo.isBlank()) "Pick where the money goes."
            else if (type == "transfer" && sendingTo == account) "Source and destination must differ."
            else if (date.isBlank()) "Pick a date."
            else if (dateProblem != null) dateProblem
            // #664: the server rejects a missing/blank note on log and a
            // cleared note on edit. An edit that leaves the note untouched
            // omits it (see saveEdit), so a legacy untitled row is not
            // stranded here asking for a note it never had.
            else if (note.isBlank() && (initial == null || note != (initial.note ?: ""))) "Add a note."
            else null
    }
    // In-flight appends and failed lists both block saving: the first
    // would race the append's rows, the second would file under fallbacks.
    val valid = hint == null && !saving && !locked && !listsFailed

    OverlayDialog(
        title = if (initial == null) "Log transaction" else "Edit transaction",
        show = true,
        onDismissRequest = onDismiss,
    ) {
        Column(
            modifier = Modifier.verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (initial == null) {
                PrefsSpinner(
                    title = "Type",
                    value = type,
                    options = MONEY_TYPES.map { it to moneyTypeLabel(it) },
                    onPick = {
                        type = it
                        if (it != "transfer") sendingTo = ""
                    },
                )
            } else {
                MiuixText(
                    "Type: ${moneyTypeLabel(type)} (locked when editing)",
                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                )
            }
            OutlinedTextField(
                value = amountText,
                onValueChange = { amountText = it },
                label = { Text("Amount (₹)") },
                placeholder = { Text("250.00") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                modifier = Modifier.fillMaxWidth(),
            )
            if (type != "transfer") {
                PrefsSpinner(
                    title = "Category",
                    value = category,
                    options = (categories.ifEmpty { listOf("other") } + category)
                        .distinct().map { it to it },
                    onPick = { category = it },
                )
            }
            PrefsSpinner(
                title = "Account",
                value = account,
                options = (accounts + account).distinct().filter { it.isNotEmpty() }
                    .map { it to it },
                unknownLabel = { "(archived) $it" },
                onPick = { account = it },
            )
            if (type == "transfer") {
                PrefsSpinner(
                    title = "To account",
                    value = sendingTo,
                    options = (accounts + sendingTo).distinct().filter { it.isNotEmpty() }
                        .map { it to it },
                    unknownLabel = { "(archived) $it" },
                    onPick = { sendingTo = it },
                )
            }
            OutlinedTextField(
                value = date,
                onValueChange = {},
                readOnly = true,
                isError = dateProblem != null,
                label = { Text("Date") },
                trailingIcon = {
                    MiuixIconButton(onClick = { showDate = true }) {
                        MiuixIcon(Icons.Filled.DateRange, contentDescription = "Pick date")
                    }
                },
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = note,
                onValueChange = { note = it },
                label = { Text("Note") },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
            if (hint != null) HintLine(hint)
            if (listsFailed) {
                MiuixTextButton(
                    text = "Reload lists",
                    onClick = onReloadLists,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (onDelete != null) {
                    MiuixTextButton(
                        text = "Delete",
                        onClick = onDelete,
                        enabled = !saving,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
                MiuixTextButton(
                    text = "Cancel",
                    onClick = onDismiss,
                    enabled = !saving,
                    modifier = Modifier.weight(1f),
                )
                MiuixTextButton(
                    text = "Save",
                    onClick = {
                        onSave(
                            MoneyDraft(
                                date = date.trim(),
                                amountPaise = paise ?: 0L,
                                type = type,
                                category = category.ifBlank { "other" },
                                account = account,
                                sendingTo = if (type == "transfer") sendingTo.trim() else "",
                                note = note,
                            ),
                        )
                    },
                    enabled = valid,
                    colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }
    if (showDate) {
        DueDatePickerDialog(
            initial = date,
            onConfirm = { date = it; showDate = false },
            onDismiss = { showDate = false },
        )
    }
}

/** Parses an opening-balance rupees field into paise. Blank means zero
 * (a fresh account starts flat); otherwise a signed decimal with at most
 * 2 places inside int64 range. Null means invalid. */
internal fun parseOpeningToPaise(raw: String): Long? {
    val t = raw.trim()
    if (t.isEmpty()) return 0L
    return try {
        val bd = java.math.BigDecimal(t)
        if (bd.scale() > 2) return null
        val paise = bd.movePointRight(2)
        if (paise > java.math.BigDecimal(Long.MAX_VALUE) ||
            paise < java.math.BigDecimal(Long.MIN_VALUE)
        ) return null
        paise.toLong()
    } catch (_: Exception) {
        null
    }
}

/**
 * Manage-accounts sheet: create, rename/reseed, archive/unarchive. Accounts
 * carry no type (#662) — name, balance and archived state only.
 * Archive is reversible so it applies immediately with a toast; creates
 * and edits validate inline (non-blank name, parseable opening). Must
 * compose inside a Miuix scaffold like the transaction dialog.
 */
@Composable
private fun MoneyAccountsDialog(
    accounts: List<MoneyAccount>,
    onDismiss: () -> Unit,
    onCreate: (name: String, openingPaise: Long, onDone: () -> Unit) -> Unit,
    onEdit: (id: String, newName: String?, openingPaise: Long?, onDone: () -> Unit) -> Unit,
    onToggleArchive: (MoneyAccount) -> Unit,
    saving: Boolean,
) {
    var formOpen by remember { mutableStateOf(false) }
    var editingId by remember { mutableStateOf<String?>(null) }
    var name by remember { mutableStateOf("") }
    var openingText by remember { mutableStateOf("") }

    fun openCreate() {
        editingId = null
        name = ""
        openingText = ""
        formOpen = true
    }

    fun openEdit(a: MoneyAccount) {
        editingId = a.id
        name = a.name
        openingText = ""
        formOpen = true
    }

    val openingPaise = remember(openingText) { parseOpeningToPaise(openingText) }
    val editing = editingId?.let { id -> accounts.firstOrNull { it.id == id } }
    val hint = if (!formOpen) null else when {
        name.isBlank() -> "Enter an account name."
        openingPaise == null -> "Opening balance must be a number with at most 2 decimals."
        else -> null
    }
    val valid = hint == null && !saving

    OverlayDialog(
        title = "Manage accounts",
        show = true,
        onDismissRequest = onDismiss,
    ) {
        Column(
            modifier = Modifier.verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (!formOpen) {
                MiuixButton(
                    onClick = ::openCreate,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    MiuixText("New account")
                }
                accounts.forEach { a ->
                    MiuixCard(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                MiuixText(
                                    a.name.ifEmpty { "(unnamed account)" },
                                    style = MiuixTheme.textStyles.body1,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (a.archived) {
                                    MiuixText(
                                        "archived",
                                        style = MiuixTheme.textStyles.footnote2,
                                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                    )
                                }
                            }
                            MiuixTextButton(
                                text = "Edit",
                                onClick = { openEdit(a) },
                                enabled = !saving,
                            )
                            MiuixTextButton(
                                text = if (a.archived) "Unarchive" else "Archive",
                                onClick = { onToggleArchive(a) },
                                enabled = !saving,
                            )
                        }
                    }
                }
                MiuixTextButton(
                    text = "Done",
                    onClick = onDismiss,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it },
                    label = { Text(if (editing == null) "Name" else "New name") },
                    placeholder = { Text("Cash") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = openingText,
                    onValueChange = { openingText = it },
                    label = { Text(if (editing == null) "Opening balance (₹, optional)" else "New opening (₹, blank keeps)") },
                    placeholder = { Text("0.00") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (hint != null) HintLine(hint)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    MiuixTextButton(
                        text = "Back",
                        onClick = { formOpen = false },
                        enabled = !saving,
                        modifier = Modifier.weight(1f),
                    )
                    MiuixTextButton(
                        text = if (editing == null) "Create" else "Save",
                        onClick = {
                            // The form only closes on success (via onDone):
                            // a failure keeps the typed values so nothing
                            // is lost, mirroring the transaction sheets.
                            val close = { formOpen = false }
                            val id = editingId
                            if (id == null) {
                                onCreate(name.trim(), openingPaise ?: 0L, close)
                            } else {
                                val orig = editing
                                val newName = name.trim().takeIf { it != orig?.name }
                                // Blank opening keeps the stored seed; a
                                // typed value (including explicit zero)
                                // reseeds.
                                val newOpening = if (openingText.isBlank()) null else openingPaise
                                onEdit(id, newName, newOpening, close)
                            }
                        },
                        enabled = valid,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }
}

/**
 * Manage-categories sheet: create, rename, delete with dry-run preview.
 * Deletes with references require a reassign target; `other` is the blank
 * fallback and can neither be renamed nor deleted. The form only closes on
 * success (via onDone) so a failure keeps the typed values, mirroring the
 * accounts sheet. Must compose inside a Miuix scaffold.
 */
@Composable
private fun MoneyCategoriesDialog(
    categories: List<String>,
    listsFailed: Boolean = false,
    onReloadLists: () -> Unit = {},
    onDismiss: () -> Unit,
    onCreate: (name: String, onDone: () -> Unit) -> Unit,
    onRename: (old: String, new: String, onDone: () -> Unit) -> Unit,
    onPreviewDelete: suspend (name: String, reassignTo: String?) -> Result<MoneyApi.CategoryRefs>,
    onDelete: (name: String, reassignTo: String?, onDone: () -> Unit) -> Unit,
    saving: Boolean,
) {
    val scope = rememberCoroutineScope()
    var formOpen by remember { mutableStateOf(false) }
    var editingName by remember { mutableStateOf<String?>(null) }
    var name by remember { mutableStateOf("") }
    var deletingName by remember { mutableStateOf<String?>(null) }
    var preview by remember { mutableStateOf<MoneyApi.CategoryRefs?>(null) }
    var previewBusy by remember { mutableStateOf(false) }
    var previewError by remember { mutableStateOf("") }
    var reassignTo by remember { mutableStateOf("") }

    fun openCreate() {
        editingName = null
        name = ""
        formOpen = true
    }

    fun openRename(c: String) {
        editingName = c
        name = c
        formOpen = true
    }

    fun loadPreview(c: String) {
        previewBusy = true
        scope.launch {
            // Guard the landing: a late response for a superseded request
            // (cancelled, or another category opened since) must not
            // overwrite the current confirm's counts.
            val req = c
            onPreviewDelete(req, null).fold(
                onSuccess = { if (deletingName == req) preview = it },
                // Keep the confirm open with the error instead of toasting
                // from a detached ToastCenter the scaffold never hosts.
                onFailure = {
                    if (deletingName == req) {
                        val fe = friendlyError(it.message ?: it.javaClass.simpleName)
                        previewError = "${fe.title} — ${fe.nextStep}"
                    }
                },
            )
            if (deletingName == req) previewBusy = false
        }
    }

    fun openDelete(c: String) {
        deletingName = c
        preview = null
        previewError = ""
        reassignTo = ""
        loadPreview(c)
    }

    val hint = if (!formOpen) null else when {
        name.isBlank() -> "Enter a category name."
        else -> null
    }
    val valid = hint == null && !saving

    OverlayDialog(
        title = "Manage categories",
        show = true,
        onDismissRequest = { if (!saving) onDismiss() },
    ) {
        Column(
            modifier = Modifier.verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val del = deletingName
            if (listsFailed) {
                // A failed fetch must never read as "no categories": show
                // the failure with a retry instead of the empty list.
                MiuixText("Couldn't load categories — check the connection, then reload.")
                MiuixTextButton(
                    text = "Reload lists",
                    onClick = onReloadLists,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else if (del != null) {
                if (previewBusy) {
                    MiuixText("Checking where “$del” is used…")
                    MiuixTextButton(
                        text = "Cancel",
                        onClick = { deletingName = null },
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else if (previewError.isNotEmpty()) {
                    MiuixText(previewError)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MiuixTextButton(
                            text = "Cancel",
                            onClick = { deletingName = null },
                            modifier = Modifier.weight(1f),
                        )
                        MiuixTextButton(
                            text = "Retry",
                            onClick = {
                                previewError = ""
                                loadPreview(del)
                            },
                            modifier = Modifier.weight(1f),
                        )
                    }
                } else {
                    val p = preview
                    if (p == null) {
                        MiuixText("Couldn't load usage for “$del”.")
                    } else if (p.transactions == 0L && p.budgets == 0L) {
                        MiuixText("Delete “$del”? Nothing uses it.")
                    } else {
                        MiuixText("“$del” is used by ${p.transactions} transactions and ${p.budgets} budgets. Pick where they move.")
                        PrefsSpinner(
                            title = "Move to",
                            value = reassignTo,
                            options = (categories.filter { it != del } + reassignTo)
                                .distinct().filter { it.isNotEmpty() }.map { it to it },
                            onPick = { reassignTo = it },
                        )
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MiuixTextButton(
                            text = "Cancel",
                            onClick = { deletingName = null },
                            enabled = !saving,
                            modifier = Modifier.weight(1f),
                        )
                        MiuixTextButton(
                            text = "Delete",
                            onClick = {
                                onDelete(del, reassignTo.ifBlank { null }) { deletingName = null }
                            },
                            // Delete requires loaded counts: an unreferenced
                            // category needs no target, a referenced one
                            // needs a move-to target. No counts, no confirm.
                            enabled = !saving && p != null &&
                                ((p.transactions == 0L && p.budgets == 0L) ||
                                reassignTo.isNotBlank()),
                            colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
            } else if (!formOpen) {
                MiuixButton(
                    onClick = ::openCreate,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    MiuixText("New category")
                }
                categories.forEach { c ->
                    MiuixCard(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                MiuixText(
                                    c,
                                    style = MiuixTheme.textStyles.body1,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (c == "other") {
                                    MiuixText(
                                        "blank fallback",
                                        style = MiuixTheme.textStyles.footnote2,
                                        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                    )
                                }
                            }
                            if (c != "other") {
                                MiuixTextButton(
                                    text = "Rename",
                                    onClick = { openRename(c) },
                                    enabled = !saving,
                                )
                                MiuixTextButton(
                                    text = "Delete",
                                    onClick = { openDelete(c) },
                                    enabled = !saving,
                                )
                            }
                        }
                    }
                }
                MiuixTextButton(
                    text = "Done",
                    onClick = onDismiss,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                OutlinedTextField(
                    value = name,
                    onValueChange = { name = it },
                    label = { Text(if (editingName == null) "Name" else "New name") },
                    placeholder = { Text("groceries") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                if (hint != null) HintLine(hint)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    MiuixTextButton(
                        text = "Back",
                        onClick = { formOpen = false },
                        enabled = !saving,
                        modifier = Modifier.weight(1f),
                    )
                    MiuixTextButton(
                        text = if (editingName == null) "Create" else "Save",
                        onClick = {
                            val close = { formOpen = false }
                            val edit = editingName
                            if (edit == null) {
                                onCreate(name.trim(), close)
                            } else {
                                onRename(edit, name.trim(), close)
                            }
                        },
                        enabled = valid,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }
}

/** YYYY-MM shape check for the budget month field. */
internal fun isValidBudgetMonth(raw: String): Boolean {
    val t = raw.trim()
    if (!t.matches(Regex("\\d{4}-\\d{2}"))) return false
    val m = t.substring(5, 7).toIntOrNull() ?: return false
    return m in 1..12
}

/**
 * Manage-budgets sheet: per-category monthly limits. Create files a
 * (category, month) version, edit replaces its limit, delete previews what
 * governs the month afterwards (an earlier version or unbudgeted). The form
 * only closes on success so a failure keeps typed input. Must compose
 * inside a Miuix scaffold.
 */
@Composable
private fun MoneyBudgetsDialog(
    budgets: List<MoneyBudget>,
    categories: List<String>,
    listsFailed: Boolean = false,
    onReloadLists: () -> Unit = {},
    onDismiss: () -> Unit,
    onCreate: (category: String, month: String, limitPaise: Long, onDone: () -> Unit) -> Unit,
    onUpdate: (id: String, limitPaise: Long, onDone: () -> Unit) -> Unit,
    onPreviewDelete: suspend (id: String) -> Result<MoneyApi.BudgetDeletePreview>,
    onDelete: (id: String, onDone: () -> Unit) -> Unit,
    saving: Boolean,
) {
    val scope = rememberCoroutineScope()
    var monthFilter by remember { mutableStateOf(java.time.YearMonth.now(IST).toString()) }
    var formOpen by remember { mutableStateOf(false) }
    var editingId by remember { mutableStateOf<String?>(null) }
    var category by remember { mutableStateOf("") }
    var month by remember { mutableStateOf("") }
    var limitText by remember { mutableStateOf("") }
    var deletingId by remember { mutableStateOf<String?>(null) }
    var preview by remember { mutableStateOf<MoneyApi.BudgetDeletePreview?>(null) }
    var previewBusy by remember { mutableStateOf(false) }
    var previewError by remember { mutableStateOf("") }

    fun openCreate() {
        editingId = null
        category = ""
        month = java.time.YearMonth.now(IST).toString()
        limitText = ""
        formOpen = true
    }

    fun openEdit(b: MoneyBudget) {
        editingId = b.id
        category = b.category
        month = b.month
        limitText = paiseToRupeesInput(b.limitPaise)
        formOpen = true
    }

    fun loadPreview(id: String) {
        previewBusy = true
        scope.launch {
            val req = id
            onPreviewDelete(req).fold(
                onSuccess = { if (deletingId == req) preview = it },
                onFailure = {
                    if (deletingId == req) {
                        val fe = friendlyError(it.message ?: it.javaClass.simpleName)
                        previewError = "${fe.title} — ${fe.nextStep}"
                    }
                },
            )
            if (deletingId == req) previewBusy = false
        }
    }

    fun openDelete(id: String) {
        deletingId = id
        preview = null
        previewError = ""
        loadPreview(id)
    }

    val editing = editingId?.let { id -> budgets.firstOrNull { it.id == id } }
    val limitPaise = remember(limitText) { parseRupeesToPaise(limitText) }
    val hint = if (!formOpen) null else when {
        editing == null && category.isBlank() -> "Pick a category."
        // Salary is income: the server always rejects budgeting it, so it
        // never reaches the spinner — this is the belt-and-braces path.
        editing == null && category == "salary" -> "Salary is income and can't be budgeted."
        !isValidBudgetMonth(if (editing == null) month else editing.month) -> "Month must look like 2026-11."
        limitPaise == null -> rupeesProblem(limitText) ?: "Enter a limit above ₹0."
        editing != null && limitPaise == editing.limitPaise -> "Already at this limit — change it to save."
        else -> null
    }
    val valid = hint == null && !saving && !listsFailed
    // Carry-forward model: the row governing a category for the filter
    // month is the greatest month <= it, not the same-stamped row. An
    // invalid filter falls back to exact matching so typing never blanks
    // the list mid-keystroke into something stranger.
    val shown = remember(budgets, monthFilter) {
        val f = monthFilter.trim()
        if (!isValidBudgetMonth(f)) {
            budgets.filter { it.month == f }.sortedBy { it.category }
        } else {
            budgets.groupBy { it.category }.values.mapNotNull { rows ->
                rows.filter { it.month <= f }.maxByOrNull { it.month }
            }.sortedBy { it.category }
        }
    }

    OverlayDialog(
        title = "Manage budgets",
        show = true,
        onDismissRequest = { if (!saving) onDismiss() },
    ) {
        Column(
            modifier = Modifier.verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val del = deletingId
            if (listsFailed) {
                // Either source can trip the shared flag: name both so a
                // budgets-endpoint failure doesn't misdirect to categories.
                MiuixText("Couldn't load categories and budgets — check the connection, then reload.")
                MiuixTextButton(
                    text = "Reload lists",
                    onClick = onReloadLists,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else if (del != null) {
                if (previewBusy) {
                    MiuixText("Checking what governs the month afterwards…")
                    MiuixTextButton(
                        text = "Cancel",
                        onClick = { deletingId = null },
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else if (previewError.isNotEmpty()) {
                    MiuixText(previewError)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MiuixTextButton(
                            text = "Cancel",
                            onClick = { deletingId = null },
                            modifier = Modifier.weight(1f),
                        )
                        MiuixTextButton(
                            text = "Retry",
                            onClick = {
                                previewError = ""
                                loadPreview(del)
                            },
                            modifier = Modifier.weight(1f),
                        )
                    }
                } else {
                    val p = preview
                    if (p == null) {
                        MiuixText("Couldn't load the removal preview.")
                    } else if (p.unbudgeted) {
                        MiuixText("Delete the ${p.category} budget for ${p.month} (${formatPaise(p.limitPaise)})? The month becomes unbudgeted.")
                    } else {
                        MiuixText("Delete the ${p.category} budget for ${p.month} (${formatPaise(p.limitPaise)})? It falls back to ${p.fallsBackToMonth} (${formatPaise(p.fallsBackToLimitPaise)}).")
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        MiuixTextButton(
                            text = "Cancel",
                            onClick = { deletingId = null },
                            enabled = !saving,
                            modifier = Modifier.weight(1f),
                        )
                        MiuixTextButton(
                            text = "Delete",
                            onClick = { onDelete(del) { deletingId = null } },
                            enabled = !saving && p != null,
                            colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
            } else if (!formOpen) {
                OutlinedTextField(
                    value = monthFilter,
                    onValueChange = { monthFilter = it },
                    label = { Text("Month (YYYY-MM)") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth(),
                )
                MiuixButton(
                    onClick = ::openCreate,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    MiuixText("New budget")
                }
                if (shown.isEmpty()) {
                    MiuixText("No budgets in force for ${monthFilter.trim().ifBlank { "this filter" }} yet.")
                }
                shown.forEach { b ->
                    MiuixCard(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                MiuixText(
                                    b.category.ifBlank { "(blank)" },
                                    style = MiuixTheme.textStyles.body1,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                MiuixText(
                                    // Carried rows govern the filter month
                                    // from an earlier stamp: say so, or the
                                    // older month reads as a filter miss.
                                    if (b.month == monthFilter.trim()) b.month
                                    else "${b.month} (carried forward)",
                                    style = MiuixTheme.textStyles.footnote2,
                                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                )
                            }
                            MiuixText(
                                formatPaise(b.limitPaise),
                                style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
                            )
                            MiuixTextButton(
                                text = "Edit",
                                onClick = { openEdit(b) },
                                enabled = !saving,
                            )
                            MiuixTextButton(
                                text = "Delete",
                                onClick = { openDelete(b.id) },
                                enabled = !saving,
                            )
                        }
                    }
                }
                MiuixTextButton(
                    text = "Done",
                    onClick = onDismiss,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                if (editing == null) {
                    PrefsSpinner(
                        title = "Category",
                        value = category,
                        // Salary is income and can never be budgeted (the
                        // server 422s it), so it never reaches the picker.
                        options = ((categories - "salary") + category).distinct()
                            .filter { it.isNotEmpty() }.map { it to it },
                        unknownLabel = { "(archived) $it" },
                        onPick = { category = it },
                    )
                    OutlinedTextField(
                        value = month,
                        onValueChange = { month = it },
                        label = { Text("Month (YYYY-MM)") },
                        placeholder = { Text(java.time.YearMonth.now(IST).toString()) },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    MiuixText("${editing.category} · ${editing.month}")
                }
                OutlinedTextField(
                    value = limitText,
                    onValueChange = { limitText = it },
                    label = { Text("Monthly limit (₹)") },
                    placeholder = { Text("10000.00") },
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (hint != null) HintLine(hint)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    MiuixTextButton(
                        text = "Back",
                        onClick = { formOpen = false },
                        enabled = !saving,
                        modifier = Modifier.weight(1f),
                    )
                    MiuixTextButton(
                        text = if (editing == null) "Create" else "Save",
                        onClick = {
                            val close = { formOpen = false }
                            val id = editingId
                            if (id == null) {
                                onCreate(category.trim(), month.trim(), limitPaise ?: 0L, close)
                            } else {
                                onUpdate(id, limitPaise ?: 0L, close)
                            }
                        },
                        enabled = valid,
                        colors = MiuixButtonDefaults.textButtonColorsPrimary(),
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }
}
