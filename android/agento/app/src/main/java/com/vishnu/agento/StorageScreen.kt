@file:OptIn(ExperimentalMaterial3Api::class)

package com.vishnu.agento

/**
 * VPS exports browser (#163, last of four moves): a readable tree with
 * per-file download + delete (#583).
 *
 * Folders expand inline (one server list per folder, fetched on first
 * expansion and cached), files show an icon + name + size with download
 * and delete icon buttons. Deletes confirm first, then refresh the
 * parent folder. Uploads land at the root; the tree shows them after the
 * refresh.
 */
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.CloudDownload
import androidx.compose.material.icons.filled.CloudUpload
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Description
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
// Miuix (HyperOS) design system (#623): aliased where the names collide
// with the material3 wildcard above.
import top.yukonga.miuix.kmp.basic.Card as MiuixCard
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Scaffold as MiuixScaffold
import top.yukonga.miuix.kmp.basic.SmallTopAppBar
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.basic.ButtonDefaults as MiuixButtonDefaults
import top.yukonga.miuix.kmp.overlay.OverlayDialog
import top.yukonga.miuix.kmp.theme.MiuixTheme
import top.yukonga.miuix.kmp.utils.PressFeedbackType

/** One folder's cached listing: subfolders first, then files. */
internal data class DirListing(
    val dirs: List<RemoteEntry>,
    val files: List<RemoteEntry>,
)

/** One visible tree row, flattened with its indent depth. */
internal sealed interface TreeRow {
    data class Dir(val path: String, val name: String, val depth: Int) : TreeRow
    data class File(val dir: String, val entry: RemoteEntry, val depth: Int) : TreeRow
    /** An open folder with nothing in it — drawn so an empty folder does
     * not read as a failed load. */
    data class Empty(val dir: String, val depth: Int) : TreeRow
}

/** Flattens the cached tree into visible rows: every folder lists its
 * subfolders (then its files), and an open folder's rows follow it one
 * level deeper. An open folder with an empty listing draws one [Empty]
 * row; folders with no cached listing contribute nothing — the row is
 * only drawn once its list has landed. */
internal fun flattenTree(
    tree: Map<String, DirListing>,
    open: Set<String>,
): List<TreeRow> {
    val out = mutableListOf<TreeRow>()
    fun walk(path: String, depth: Int) {
        val listing = tree[path] ?: return
        listing.dirs.forEach { d ->
            val p = if (path.isEmpty()) d.name else "$path/${d.name}"
            out.add(TreeRow.Dir(p, d.name, depth))
            if (p in open) walk(p, depth + 1)
        }
        listing.files.forEach { f -> out.add(TreeRow.File(path, f, depth)) }
        // The root's emptiness belongs to the full-screen EmptyState; only
        // subfolders draw the inline hint, at the depth their rows would
        // have had.
        if (path.isNotEmpty() && path in open &&
            listing.dirs.isEmpty() && listing.files.isEmpty()
        ) {
            out.add(TreeRow.Empty(path, depth))
        }
    }
    walk("", 0)
    return out
}

@Composable
internal fun StorageScreen(onMenu: () -> Unit = {}) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val toasts = remember(scope) { ToastCenter(scope) }
    // Path -> cached listing, fetched on first expansion. Keys are the
    // slash-joined relative paths the server lists by ("" = root).
    var tree by remember { mutableStateOf(mapOf<String, DirListing>()) }
    var openDirs by remember { mutableStateOf(setOf<String>()) }
    // One folder's fetch in flight: the row shows a spinner of its own, so
    // expanding a folder never blanks the rows already on screen.
    var loadingDirs by remember { mutableStateOf(setOf<String>()) }
    var error by remember { mutableStateOf("") }
    var uploading by remember { mutableStateOf(false) }
    // (dir, file) awaiting delete confirmation.
    var deleting by remember { mutableStateOf<Pair<String, RemoteEntry>?>(null) }

    // Set by manual Refresh: when the root listing lands, open folders are
    // pruned to what the fresh root (plus cached parent listings) can
    // still reach, and only the survivors refetch. A VPS-deleted parent
    // therefore prunes its whole subtree before any child refetch can
    // toast for it — landing order stops mattering.
    var refreshAfterRoot by remember { mutableStateOf(false) }

    // Folders whose listing changed while a fetch was in flight (a delete
    // or upload landing mid-load): the in-flight list was snapshotted
    // before the change, so it is refetched once it lands instead of
    // settling stale.
    var pendingReload by remember { mutableStateOf(setOf<String>()) }

    // Drops a folder and everything under it from the open set, the cache
    // and the queued refetches — on collapse (a collapsed subtree is
    // invisible, so keeping its rows would serve them stale on re-expand
    // and refetch them pointlessly on Refresh) and on prune (the VPS
    // removed it out from under the app, so keeping it would re-request a
    // path that can never list again). Children are cut by prefix, not
    // just cached keys: an in-flight child has an open entry but no
    // listing yet, and must not survive on its own.
    fun dropSubtree(p: String) {
        val cut = setOf(p) + openDirs.filter { it.startsWith("$p/") } +
            tree.keys.filter { it.startsWith("$p/") }
        openDirs = openDirs - cut
        tree = tree - cut
        pendingReload = pendingReload - cut
    }

    // True for refusals that describe the path, not the moment: the folder
    // is gone (or its chain broke), so retrying cannot help. Transient
    // failures (auth, 5xx, network) — and unknown routes ("page not
    // found", the version-skew case friendlyError keeps on the app-update
    // copy) — keep their cache entries.
    fun isGone(msg: String) =
        ("HTTP 404" in msg || "invalid path" in msg) && "page not found" !in msg

    fun loadDir(p: String, force: Boolean = false) {
        // A cached folder opens without refetching; a refresh passes force
        // (delete, upload, manual refresh).
        if (!force && p in tree) {
            openDirs = openDirs + p
            return
        }
        // A forced refresh that arrives mid-load is queued, not dropped:
        // dropping it would land the pre-change snapshot as the settled
        // list (a deleted file reappearing, an upload missing).
        if (p in loadingDirs) {
            if (force) pendingReload = pendingReload + p
            return
        }
        loadingDirs = loadingDirs + p
        if (p.isEmpty()) error = ""
        scope.launch {
            StorageApi(context).list(p).fold(
                onSuccess = { (_, d, f) ->
                    // Cache only what is still wanted: a collapse or prune
                    // that landed mid-flight must not resurrect an invisible
                    // listing (the next expansion refetches fresh instead
                    // of serving it stale). The root always renders.
                    if (p.isEmpty() || p in openDirs) {
                        tree = tree + (p to DirListing(d, f))
                    }
                    if (p.isEmpty() && refreshAfterRoot) {
                        refreshAfterRoot = false
                        val keep = mutableSetOf("")
                        openDirs.filter { it.isNotEmpty() }.sortedBy { it.length }
                            .forEach { q ->
                                val parent = q.substringBeforeLast("/", "")
                                if (parent in keep &&
                                    tree[parent]?.dirs?.any { it.name == q.substringAfterLast("/") } == true
                                ) {
                                    keep += q
                                }
                            }
                        (openDirs - keep).forEach { dropSubtree(it) }
                        openDirs.filter { it.isNotEmpty() }.forEach { q ->
                            loadDir(q, force = true)
                        }
                    }
                },
                onFailure = { e ->
                    val msg = e.message ?: e.javaClass.simpleName
                    // A chained child refetch never starts when the root
                    // itself failed: the root error owns the outcome.
                    if (p.isEmpty()) refreshAfterRoot = false
                    // A failed folder keeps its collapsed row in place and
                    // says so out loud — unless the path itself is gone, in
                    // which case its rows are pruned so Refresh stops
                    // re-requesting them. A failed root replaces the list
                    // with the error card on first load, but toasts once
                    // rows are already on screen — otherwise a manual
                    // refresh on a flaky network would fail silently under
                    // a stale tree.
                    if (p.isNotEmpty() && isGone(msg)) {
                        // Already pruned by a parent's prune (or collapsed
                        // mid-flight): its rows went with it, so a second
                        // toast would narrate an invisible path.
                        if (p in openDirs || p in tree) {
                            dropSubtree(p)
                            val fe = friendlyError(msg)
                            toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
                        }
                    } else if (p.isEmpty() && "" !in tree) error = msg
                    else {
                        val fe = friendlyError(msg)
                        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
                    }
                },
            )
            loadingDirs = loadingDirs - p
            if (p in pendingReload) {
                pendingReload = pendingReload - p
                // Only if still open (the root always is): a collapse
                // mid-flight must not be undone by the queued refetch,
                // which would repopulate the cache Refresh just evicted.
                if (p.isEmpty() || p in openDirs) loadDir(p, force = true)
            }
        }
    }

    fun doDownload(dir: String, f: RemoteEntry) {
        // DownloadManager reports HTTP failures (wrong password, vanished
        // file) asynchronously in its own notification — enqueueing throws
        // only for local failures. So auth and existence are confirmed
        // first, where a refusal still toasts with recovery guidance. A
        // failed pre-check routes through the forced reload (prune + one
        // toast) instead of duplicating its handling here.
        scope.launch {
            val res = StorageApi(context).list(dir)
            val (_, dirs, files) = res.getOrElse {
                loadDir(dir, force = true)
                return@launch
            }
            // Cache the fresh listing (same guard as loadDir): the fetch
            // already happened, so leaving the tree stale would hide rows
            // the app holds until the next manual Refresh.
            if (dir.isEmpty() || dir in openDirs) {
                tree = tree + (dir to DirListing(dirs, files))
            }
            if (files.none { it.name == f.name }) {
                val where = if (dir.isEmpty()) "Exports root" else dir
                toasts.toast(
                    "“${f.name}” in $where is no longer on the server — refreshing.",
                    ToastKind.Error,
                )
                loadDir(dir, force = true)
                return@launch
            }
            runCatching { StorageApi(context).download(dir, f.name) }.onFailure { e ->
                val fe = friendlyError(e.message ?: "")
                toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
            }.onSuccess {
                // Enqueueing is silent by design (the "Saving…" card is
                // gone), but the tap still needs feedback: the system
                // notification only arrives on completion.
                toasts.toast(Toasts.DOWNLOADING)
            }
        }
    }

    fun doDelete(dir: String, f: RemoteEntry) {
        deleting = null
        scope.launch {
            StorageApi(context).delete(dir, f.name).fold(
                onSuccess = {
                    val where = if (dir.isEmpty()) "Exports root" else dir
                    toasts.toast("Deleted “$it” in $where", ToastKind.Success)
                    loadDir(dir, force = true)
                },
                onFailure = { e ->
                    val msg = e.message ?: ""
                    if (isGone(msg)) {
                        // Already gone (second client, VPS rm, or a
                        // VPS-deleted parent, which answers 400, not 404):
                        // the forced reload drops the rows and toasts once
                        // with guidance (or lands silently when the parent
                        // listing is intact) — no second toast here.
                        loadDir(dir, force = true)
                    } else {
                        val fe = friendlyError(msg)
                        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
                    }
                },
            )
        }
    }

    // Uploads go through the system picker (OpenDocument: no storage
    // permission needed, same SAF shape as Settings import) and always land
    // at the root (#583): per-folder targets need a per-row affordance that
    // does not exist yet. The server confines, caps (25 MiB) and never
    // replaces; every refusal is a named error the toast shows
    // verbatim-shaped via friendlyError.
    fun uploadFrom(uri: Uri) {
        uploading = true
        // error is deliberately left alone: a failed upload must not wipe
        // a root listing error (the ErrorCard + Retry would vanish into a
        // spinner with nothing loading).
        // Grabbed up front on Main (cheap handle, not IO): the blocking
        // query/open below must not re-reach into the Activity per call.
        val cr = context.contentResolver
        scope.launch {
            try {
                // Metadata reads ride IO: SAF queries can block on a slow
                // provider, and this launcher runs on Main. One runCatching
                // over metadata AND the upload, so a server refusal keeps
                // its named error instead of collapsing to generic text.
                val result = withContext(Dispatchers.IO) {
                    runCatching {
                        var displayName = "upload"
                        var size = -1L
                        // Narrow projection: only the two columns read below.
                        cr.query(
                            uri,
                            arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE),
                            null, null, null,
                        )?.use { c ->
                            val ni = c.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                            val si = c.getColumnIndex(OpenableColumns.SIZE)
                            if (c.moveToFirst()) {
                                if (ni >= 0) {
                                    c.getString(ni)?.trim()?.takeIf { it.isNotEmpty() }?.let {
                                        displayName = it
                                    }
                                }
                                // NULL size means unknown, not zero: getLong
                                // on NULL yields 0, which would declare an
                                // empty body while streaming real bytes.
                                if (si >= 0 && !c.isNull(si)) size = c.getLong(si)
                            }
                        }
                        // Separators cannot survive the server's name check; fold them
                        // here so a trivially fixable name never fails the upload.
                        displayName = displayName.replace('/', '_').replace('\\', '_')
                        if (size > FILES_UPLOAD_LIMIT_BYTES) {
                            throw IllegalStateException(
                                "file_too_large: this file is over the 25 MiB upload limit")
                        }
                        val mime = cr.getType(uri) ?: "application/octet-stream"
                        StorageApi(context).upload("", displayName, mime, size) {
                            cr.openInputStream(uri)
                        }.getOrThrow()
                    }
                }
                result.fold(
                    onSuccess = {
                        toasts.toast("Uploaded ${it.name}", ToastKind.Success)
                        loadDir("", force = true)
                    },
                    onFailure = { e ->
                        // Refusals are the expected path here, not an edge
                        // case: the toast carries the guidance (rename?
                        // shrink?), not just the headline.
                        val fe = friendlyError(e.message ?: "")
                        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
                    },
                )
            } finally {
                // Stuck-disabled Upload after a throw outside the Result
                // wrappers must be impossible.
                uploading = false
            }
        }
    }

    val picker = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocument(),
    ) { uri: Uri? ->
        if (uri != null) uploadFrom(uri)
    }

    LaunchedEffect(Unit) { loadDir("", force = true) }

    val rows = remember(tree, openDirs) { flattenTree(tree, openDirs) }
    val rootLoaded = "" in tree
    // Any list fetch or the upload in flight spins the top-bar sync
    // button (#582): one affordance for every run.
    val syncing = loadingDirs.isNotEmpty() || uploading

    // The toast card floats top-end over the content (Box overlay, not
    // the bottom-anchored Scaffold slot) so it never shifts the layout.
    Box(modifier = Modifier.fillMaxSize()) {
    // The delete confirm below renders through this scaffold's popup host,
    // so it composes inside the content.
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = "Files",
                navigationIcon = {
                    MiuixIconButton(onClick = onMenu) {
                        MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                    }
                },
                actions = {
                    MiuixIconButton(
                        onClick = { picker.launch(arrayOf("*/*")) },
                        enabled = !uploading,
                    ) {
                        MiuixIcon(Icons.Filled.CloudUpload, contentDescription = "Upload")
                    }
                    MiuixIconButton(
                        // Refetches the root; open folders refetch from its
                        // landing (pruned to what is still reachable), so a
                        // VPS-deleted parent prunes its whole subtree before
                        // any child refetch can toast for it. Closed folders
                        // drop their listings, so the next expansion
                        // refetches instead of serving a VPS-changed cache.
                        // Never gated, like Task Manager and Projects: a tap
                        // only queues an idempotent reload.
                        onClick = {
                            tree = tree.filterKeys { it.isEmpty() || it in openDirs }
                            refreshAfterRoot = true
                            loadDir("", force = true)
                        },
                    ) {
                        // Sync state lives on the button itself (#582): it
                        // spins while any list fetch or the upload is in
                        // flight, and rests idle otherwise.
                        SyncButtonIcon(spinning = syncing)
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier.fillMaxSize().padding(padding),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(modifier = Modifier.contentWidth(WindowClass.Compact)) {
                if ("" !in tree && error.isEmpty()) {
                    // First load has no rows to protect yet: a centered
                    // spinner instead of the old linear bar (#582).
                    Box(
                        modifier = Modifier.fillMaxWidth().padding(32.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        CircularProgressIndicator()
                    }
                }
                HintLine(
                    "Uploads land in the Exports root.",
                    modifier = Modifier.padding(horizontal = 12.dp),
                )
                if (error.isNotEmpty() && !rootLoaded) {
                    ErrorCard(raw = error, onRetry = { loadDir("", force = true) },
                        modifier = Modifier.padding(12.dp))
                }
                if (rootLoaded && rows.isEmpty() && error.isEmpty()) {
                    EmptyState(
                        icon = Icons.Filled.Folder,
                        title = "Exports is empty",
                        subtitle = "Use Upload to park a file here, or drop files into the VPS exports folder to see them.",
                        actionLabel = "Refresh",
                        onAction = { loadDir("", force = true) },
                    )
                }
                LazyColumn(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    contentPadding = PaddingValues(vertical = 8.dp),
                ) {
                    items(rows, key = {
                        when (it) {
                            is TreeRow.Dir -> "d:${it.path}"
                            is TreeRow.File -> "f:${it.dir}/${it.entry.name}"
                            is TreeRow.Empty -> "e:${it.dir}"
                        }
                    }) { row ->
                        when (row) {
                            is TreeRow.Dir -> {
                                val open = row.path in openDirs
                                MiuixCard(
                                    onClick = {
                                        if (open) dropSubtree(row.path)
                                        else {
                                            // Optimistic: the chevron flips
                                            // at once; the rows follow when
                                            // the list lands.
                                            openDirs = openDirs + row.path
                                            loadDir(row.path)
                                        }
                                    },
                                    pressFeedbackType = PressFeedbackType.Sink,
                                    showIndication = true,
                                    modifier = Modifier.fillMaxWidth()
                                        .padding(start = (row.depth * 20).dp),
                                ) {
                                    Row(
                                        modifier = Modifier.padding(12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        MiuixIcon(
                                            if (open) Icons.Filled.KeyboardArrowDown
                                            else Icons.Filled.KeyboardArrowRight,
                                            contentDescription =
                                                if (open) "Collapse ${row.name}"
                                                else "Expand ${row.name}",
                                        )
                                        MiuixIcon(Icons.Filled.Folder, contentDescription = null)
                                        Spacer(modifier = Modifier.width(8.dp))
                                        MiuixText(
                                            row.name,
                                            style = MiuixTheme.textStyles.body1,
                                            modifier = Modifier.weight(1f),
                                        )
                                        if (row.path in loadingDirs) {
                                            CircularProgressIndicator(
                                                modifier = Modifier.size(20.dp),
                                                strokeWidth = 2.dp,
                                            )
                                        }
                                    }
                                }
                            }
                            is TreeRow.File -> {
                                MiuixCard(
                                    modifier = Modifier.fillMaxWidth()
                                        .padding(start = (row.depth * 20).dp),
                                ) {
                                    Row(
                                        modifier = Modifier.padding(12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        MiuixIcon(Icons.Filled.Description, contentDescription = null)
                                        Spacer(modifier = Modifier.width(8.dp))
                                        Column(modifier = Modifier.weight(1f)) {
                                            MiuixText(
                                                row.entry.name,
                                                style = MiuixTheme.textStyles.body1,
                                            )
                                            MiuixText(
                                                humanSize(row.entry.size),
                                                style = MiuixTheme.textStyles.footnote1,
                                                color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                            )
                                        }
                                        MiuixIconButton(onClick = {
                                            doDownload(row.dir, row.entry)
                                        }) {
                                            MiuixIcon(
                                                Icons.Filled.CloudDownload,
                                                contentDescription = "Download ${row.entry.name}",
                                            )
                                        }
                                        MiuixIconButton(onClick = {
                                            deleting = row.dir to row.entry
                                        }) {
                                            MiuixIcon(
                                                Icons.Filled.Delete,
                                                contentDescription = "Delete ${row.entry.name}",
                                            )
                                        }
                                    }
                                }
                            }
                            is TreeRow.Empty -> {
                                MiuixText(
                                    "This folder is empty",
                                    style = MiuixTheme.textStyles.footnote1,
                                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                                    modifier = Modifier.fillMaxWidth()
                                        .padding(
                                            start = (row.depth * 20 + 44).dp,
                                            top = 2.dp,
                                            bottom = 2.dp,
                                        ),
                                )
                            }
                        }
                    }
                }
            }
        }
        // Delete confirm renders through the scaffold popup host, so it
        // composes inside the content (not as a sibling after it).
        val target = deleting
        if (target != null) {
            OverlayDialog(
                title = "Delete file?",
                show = true,
                onDismissRequest = { deleting = null },
            ) {
                // Names the parent folder: the tree row had indent context,
                // and IMG_001-style names repeat across folders.
                val where = if (target.first.isEmpty()) "Exports root"
                else target.first
                MiuixText("“${target.second.name}” in $where will be permanently deleted.")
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
                        onClick = { doDelete(target.first, target.second) },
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
