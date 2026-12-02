package com.vishnu.agento

import android.os.Build
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Sync
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.AssistChip
import androidx.compose.material3.AssistChipDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
// Miuix (HyperOS) design system (#623): aliased so the still-Material3
// widgets in this file (ToastHost, StatusChip) keep resolving to androidx
// without ambiguity.
import top.yukonga.miuix.kmp.basic.Card as MiuixCard
import top.yukonga.miuix.kmp.basic.CardDefaults as MiuixCardDefaults
import top.yukonga.miuix.kmp.basic.DropdownItem
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.preference.OverlaySpinnerPreference
import top.yukonga.miuix.kmp.theme.ColorSchemeMode
import top.yukonga.miuix.kmp.theme.MiuixTheme
import top.yukonga.miuix.kmp.theme.ThemeController

/**
 * Shared design system for the Agento UI overhaul (#64), now on Miuix (#623).
 *
 * - [AgentoTheme]: Miuix outer theme with the seeded green Material3
 *   scheme nested inside. Both layers track the same color source the old
 *   M3-only theme used — wallpaper dynamic color on Android 12+, brand
 *   green seed below — so unmigrated M3 widgets keep their exact colors on
 *   every API level. Every screen renders inside it — no bare
 *   `lightColorScheme()` / `darkColorScheme()` calls elsewhere.
 * - [friendlyError]: maps raw technical failures (HTTP codes, IOExceptions,
 *   gateway messages) to a human title + next step. The raw text is never
 *   shown as the headline; [ErrorCard] tucks it behind Details.
 * - [EmptyState], [SectionCard], [ErrorCard], [HintLine], [PrefsSpinner]:
 *   Miuix components. [ToastHost] (custom overlay) and [StatusChip] (no
 *   Miuix chip exists) stay Material3 until their screen migrates.
 */

// ---------------------------------------------------------------------------
// Theme
// ---------------------------------------------------------------------------

private val Seed = Color(0xFF1B5E20)

private val LightSeedScheme = lightColorScheme(
    primary = Color(0xFF1B5E20),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFD9EDDA),
    onPrimaryContainer = Color(0xFF0B2E0E),
    secondary = Color(0xFF4C6444),
    secondaryContainer = Color(0xFFCDEBC0),
    tertiary = Color(0xFF38656A),
    error = Color(0xFFBA1A1A),
    surfaceVariant = Color(0xFFE7EFE4),
)

private val DarkSeedScheme = darkColorScheme(
    primary = Color(0xFF8FD694),
    onPrimary = Color(0xFF00390F),
    primaryContainer = Color(0xFF144A1E),
    onPrimaryContainer = Color(0xFFD9EDDA),
    secondary = Color(0xFFB1CBA5),
    secondaryContainer = Color(0xFF33492D),
    tertiary = Color(0xFF8CD0D4),
    error = Color(0xFFFFB4AB),
    surfaceVariant = Color(0xFF1E2B1F),
)

/**
 * Branded app theme: Miuix Monet light/dark following the caller's [dark]
 * resolution (ThemeStore → system), with the Material3 scheme nested inside
 * for unmigrated widgets. Both layers track the same source the old theme
 * used: wallpaper dynamic color on Android 12+ (Miuix `Monet` without a
 * seed, M3 `dynamicDark/LightColorScheme`), brand-green seed below that —
 * so nothing changes color on any API level until its screen migrates.
 */
@Composable
fun AgentoTheme(dark: Boolean, content: @Composable () -> Unit) {
    val context = LocalContext.current
    // Wallpaper dynamic color exists only on Android 12+; below that both
    // layers fall back to the brand-green seed, exactly as the old theme did.
    val dynamic = Build.VERSION.SDK_INT >= Build.VERSION_CODES.S
    val controller = remember(dark, dynamic) {
        if (dynamic) {
            // No keyColor: Monet derives from the system wallpaper, matching
            // the nested M3 dynamic scheme next to it.
            ThemeController(if (dark) ColorSchemeMode.MonetDark else ColorSchemeMode.MonetLight)
        } else {
            ThemeController(
                if (dark) ColorSchemeMode.MonetDark else ColorSchemeMode.MonetLight,
                keyColor = Seed,
            )
        }
    }
    MiuixTheme(controller = controller) {
        MaterialTheme(
            colorScheme = when {
                dynamic && dark -> dynamicDarkColorScheme(context)
                dynamic -> dynamicLightColorScheme(context)
                dark -> DarkSeedScheme
                else -> LightSeedScheme
            },
            content = content,
        )
    }
}

// ---------------------------------------------------------------------------
// Responsive helpers
// ---------------------------------------------------------------------------

/** Width buckets driving adaptive layouts (phones → tablets → landscape). */
enum class WindowClass { Compact, Medium, Expanded }

fun windowClassFor(maxWidth: Dp): WindowClass = when {
    maxWidth < 600.dp -> WindowClass.Compact
    maxWidth < 840.dp -> WindowClass.Medium
    else -> WindowClass.Expanded
}

/** Centers content with a readable max width on every screen size. */
fun Modifier.contentWidth(wc: WindowClass): Modifier = when (wc) {
    WindowClass.Compact -> this.fillMaxWidth()
    WindowClass.Medium -> this.fillMaxWidth().widthIn(max = 720.dp)
    WindowClass.Expanded -> this.fillMaxWidth().widthIn(max = 960.dp)
}

// ---------------------------------------------------------------------------
// Friendly errors — user-facing copy lives here, not inline in screens.
// ---------------------------------------------------------------------------

/** Human headline + next step for a raw technical failure. */
data class FriendlyError(val title: String, val nextStep: String)

/**
 * Headline for failures no arm classifies (#643): the same-incident check
 * treats this title as "unknown", so two unclassifiable failures never read
 * as one incident with different Details.
 */
internal const val GENERIC_ERROR_TITLE = "Something went wrong"

fun friendlyError(raw: String): FriendlyError {
    val r = raw.trim()
    // Locale-fixed (#643): the default locale lowercases I differently (tr
    // reads "Internal Server Error" as "ınternal…"), which silently reroutes
    // the 5xx arm to generic. Classification must not depend on the device.
    val low = r.lowercase(java.util.Locale.ROOT)
    fun has(vararg needles: String) = needles.any { it in low }
    return when {
        r.isEmpty() -> FriendlyError(
            GENERIC_ERROR_TITLE,
            "Please try again.",
        )
        has("server url not configured", "server not configured", "not configured — see settings") -> FriendlyError(
            "Server not set up yet",
            "Open Settings → Connection and enter the server URL and password.",
        )
        has("http 401", "http 403", "unauthorized", "forbidden", "invalid password", "wrong password") -> FriendlyError(
            "Server rejected the password",
            "Check the password in Settings → Connection, save, and retry.",
        )
        has("folder not found") -> FriendlyError(
            "That folder no longer exists",
            "Tap Refresh to reload the listing, then retry.",
        )
        // A path the server no longer has (VPS-deleted file/folder, a row
        // deleted elsewhere, or a chain broken above it — resolveExport
        // answers those as "invalid path"): the caller refreshes, never
        // an app update. Unknown routes ("404 page not found") keep the
        // generic arm below.
        has("not a file") -> FriendlyError(
            "Folders can't be deleted here",
            "Clear the folder on the VPS itself — the app only deletes files.",
        )
        (has("not found") && !has("page not found")) || has("invalid path") -> FriendlyError(
            "That is no longer on the server",
            "Refresh to reload the listing, then retry.",
        )
        has("http 404", "not found") -> FriendlyError(
            "Server didn't recognise that request",
            "The app may be outdated — check Settings → About → Version, then retry.",
        )
        has("http 429", "rate limit", "too many requests") -> FriendlyError(
            "Server is busy",
            "Wait a moment and try again.",
        )
        // Permission outranks the server arms below (#643): "Permission
        // screen unavailable" names a grant flow, not a 5xx, and must not
        // fall into the server bucket's "unavailable" needle.
        has("permission", "not granted") -> FriendlyError(
            "Permission needed",
            "Grant the requested permission in the system dialog or app settings.",
        )
        // The 503 reason phrase in full (#643): bare "unavailable" also
        // matched device-side text ("Permission screen unavailable",
        // "Health Connect unavailable on this device"), collapsing provider
        // causes into the server bucket with the wrong fix.
        has("http 500", "http 502", "http 503", "http 504", "internal error", "server error", "bad gateway", "service unavailable") -> FriendlyError(
            "Server had a problem",
            "The request reached the server but it failed. Wait a bit and retry.",
        )
        has("file_too_large") -> FriendlyError(
            "That file is too big to upload",
            "Uploads are capped at 25 MiB — shrink the file and try again.",
        )
        has("file_exists") -> FriendlyError(
            "A file with that name is already there",
            "Rename the file on your device and upload again — uploads never replace existing files.",
        )
        has("invalid_name", "file_missing") -> FriendlyError(
            "That file can't be uploaded as named",
            "Pick a plain file name without folders or special characters and try again.",
        )
        has("http 4") && has("http") -> FriendlyError(
            "Request failed",
            "Check your settings and try again.",
        )
        has("failed to connect", "unable to resolve", "unknownhost", "connectexception",
            "socket", "network is unreachable", "no address", "eai_nodata") -> FriendlyError(
            "Can't reach the server",
            "Check the server URL, make sure you're on the right network, then retry.",
        )
        has("timeout", "timed out", "deadline exceeded") -> FriendlyError(
            "Server took too long",
            "The connection timed out. Check your network and retry.",
        )
        has("ssl", "certificate", "tls", "handshake") -> FriendlyError(
            "Secure connection failed",
            "Use http:// for local addresses or fix the server certificate, then retry.",
        )
        has("empty reply", "empty response") -> FriendlyError(
            "Assistant sent an empty reply",
            "Try asking again or pick a different model.",
        )
        has("no providers", "no apk asset", "no releases") -> FriendlyError(
            "Nothing available yet",
            "Check the server side, then reload and try again.",
        )
        has("unexpected response shape") -> FriendlyError(
            "The server sent a response this app doesn't understand",
            "Check Settings → About → Version for a newer app, then retry. " +
                "Details below carry the raw error.",
        )
        has("could not be parsed") -> {
            // App-generated drop counts (#430): the count leads the raw
            // string ("N tasks could not be parsed — ..."), so headline
            // it instead of a generic title — the number is the news,
            // not a detail to expand for.
            FriendlyError(
                r.substringBefore(" — "),
                "The server sent rows this app doesn't understand. " +
                    "Check Settings → About → Version for a newer app, then retry.",
            )
        }
        else -> FriendlyError(
            GENERIC_ERROR_TITLE,
            "Please try again. Details below can help diagnose it.",
        )
    }
}

/** Status-line copy for transient confirmations (toasts, never raw dumps). */
object Toasts {
    const val SAVED = "Saved."
    const val SERVER_SAVED = "Server saved."
    const val TASK_SAVED = "Task saved."
    const val TASK_DELETED = "Task deleted."
    const val EXPORTED = "Settings exported — keep the file somewhere safe."
    const val DOWNLOADING = "Downloading — check the notification shade."
    const val COPIED = "Copied."
    const val TEST_SENT = "Test sent — check the notification shade."
    const val UP_TO_DATE = "You're up to date."
}

/** Severity of a transient toast: tints the [ToastHost] card. */
enum class ToastKind { Info, Success, Error }

/** One queued toast: the text plus how it renders. */
data class ToastMsg(val id: Long, val text: String, val kind: ToastKind)

/**
 * Non-suspending, queued toast center (#288).
 *
 * Replaces `SnackbarHostState` everywhere: `showSnackbar` SUSPENDS its
 * caller for the full display duration, which froze the ContractWarnings
 * collector dance and forced every plain button callback through a
 * `scope.launch`. `toast()` only enqueues and returns — one toast shows
 * at a time, top-end, auto-dismissing after [TOAST_MS] with an instant
 * X dismiss.
 *
 * Main-thread only, like every caller (button callbacks and
 * `LaunchedEffect` collectors all run on the main dispatcher).
 */
class ToastCenter(private val scope: CoroutineScope) {
    private val _current = MutableStateFlow<ToastMsg?>(null)
    val current: StateFlow<ToastMsg?> = _current.asStateFlow()
    private val queue = ArrayDeque<ToastMsg>()
    private var nextId = 0L
    private var dismissJob: Job? = null

    /** Enqueue a toast; blank text is dropped, never shown empty. */
    fun toast(text: String, kind: ToastKind = ToastKind.Info) {
        val clean = text.trim()
        if (clean.isEmpty()) return
        queue.addLast(ToastMsg(nextId++, clean, kind))
        pump()
    }

    /** Dismiss the visible toast now and show the next queued one. */
    fun dismiss() {
        dismissJob?.cancel()
        dismissJob = null
        _current.value = null
        pump()
    }

    private fun pump() {
        if (_current.value != null) return
        val msg = queue.removeFirstOrNull() ?: return
        _current.value = msg
        dismissJob = scope.launch {
            delay(TOAST_MS)
            _current.value = null
            dismissJob = null
            pump()
        }
    }

    companion object {
        /** Auto-dismiss delay: long enough to read, short enough to leave. */
        const val TOAST_MS = 4_500L
    }
}

/**
 * Top-end slide-in toast card with a dismiss button (#288).
 *
 * Overlay it in a `Box` over the screen (not the Scaffold `snackbarHost`
 * slot, which is bottom-anchored): the card floats above the content
 * without shifting the layout, one at a time, newest queued behind.
 */
@Composable
fun ToastHost(center: ToastCenter, modifier: Modifier = Modifier) {
    val current by center.current.collectAsState()
    Box(
        modifier = modifier.fillMaxWidth().padding(top = 8.dp, start = 16.dp, end = 16.dp),
        contentAlignment = Alignment.TopEnd,
    ) {
        AnimatedVisibility(
            visible = current != null,
            enter = slideInVertically(initialOffsetY = { -it }) + fadeIn(),
            exit = slideOutVertically(targetOffsetY = { -it }) + fadeOut(),
        ) {
            val msg = current
            if (msg != null) {
                val container = when (msg.kind) {
                    ToastKind.Success -> MaterialTheme.colorScheme.secondaryContainer
                    ToastKind.Error -> MaterialTheme.colorScheme.errorContainer
                    ToastKind.Info -> MaterialTheme.colorScheme.surfaceVariant
                }
                val onContainer = when (msg.kind) {
                    ToastKind.Success -> MaterialTheme.colorScheme.onSecondaryContainer
                    ToastKind.Error -> MaterialTheme.colorScheme.onErrorContainer
                    ToastKind.Info -> MaterialTheme.colorScheme.onSurfaceVariant
                }
                val icon = when (msg.kind) {
                    ToastKind.Success -> Icons.Filled.Check
                    ToastKind.Error -> Icons.Filled.Warning
                    ToastKind.Info -> Icons.Filled.Info
                }
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = container),
                    elevation = CardDefaults.cardElevation(defaultElevation = 6.dp),
                ) {
                    Row(
                        modifier = Modifier.padding(start = 12.dp, top = 8.dp, bottom = 8.dp, end = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Icon(icon, contentDescription = null, tint = onContainer)
                        Spacer(modifier = Modifier.width(8.dp))
                        Text(
                            msg.text,
                            style = MaterialTheme.typography.bodyMedium,
                            color = onContainer,
                            modifier = Modifier.weight(1f),
                        )
                        IconButton(onClick = center::dismiss) {
                            Icon(Icons.Filled.Close, contentDescription = "Dismiss", tint = onContainer)
                        }
                    }
                }
            }
        }
    }
}

// ---------------------------------------------------------------------------
// Components
// ---------------------------------------------------------------------------

/** Friendly empty state: icon + headline + explainer + optional action. */
@Composable
fun EmptyState(
    modifier: Modifier = Modifier,
    icon: ImageVector,
    title: String,
    subtitle: String,
    actionLabel: String? = null,
    onAction: (() -> Unit)? = null,
) {
    Column(
        modifier = modifier.fillMaxWidth().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        MiuixCard(
            colors = MiuixCardDefaults.defaultColors(
                color = MiuixTheme.colorScheme.secondaryContainer,
            ),
        ) {
            MiuixIcon(
                icon,
                contentDescription = null,
                tint = MiuixTheme.colorScheme.onSecondaryContainer,
                modifier = Modifier.padding(16.dp).size(32.dp),
            )
        }
        MiuixText(title, style = MiuixTheme.textStyles.title3)
        MiuixText(
            subtitle,
            style = MiuixTheme.textStyles.body2,
            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
        )
        if (actionLabel != null && onAction != null) {
            Spacer(modifier = Modifier.height(4.dp))
            MiuixTextButton(text = actionLabel, onClick = onAction)
        }
    }
}

/** Titled card grouping one settings section (title + explainer + content). */
@Composable
fun SectionCard(
    modifier: Modifier = Modifier,
    title: String,
    subtitle: String = "",
    content: @Composable () -> Unit,
) {
    MiuixCard(modifier = modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            MiuixText(title, style = MiuixTheme.textStyles.subtitle)
            if (subtitle.isNotEmpty()) {
                MiuixText(
                    subtitle,
                    style = MiuixTheme.textStyles.footnote1,
                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                )
            }
            content()
        }
    }
}

/** Colored status chip (tasks); unknown values fall back to neutral Todo. */
@Composable
fun StatusChip(modifier: Modifier = Modifier, status: String, onClick: (() -> Unit)? = null) {
    val (container, content) = when (status) {
        "Ongoing" -> MaterialTheme.colorScheme.primaryContainer to MaterialTheme.colorScheme.onPrimaryContainer
        "Testing" -> Color(0xFFD7E6FF) to Color(0xFF0B2E5E)
        "Paused" -> Color(0xFFFFE3B3) to Color(0xFF4A2C00)
        "Done" -> Color(0xFFCDEBC0) to Color(0xFF0B2E0E)
        else -> MaterialTheme.colorScheme.surfaceVariant to MaterialTheme.colorScheme.onSurfaceVariant
    }
    val chip: @Composable () -> Unit = {
        AssistChip(
            onClick = { onClick?.invoke() },
            enabled = onClick != null,
            label = { Text(status) },
            leadingIcon = {
                if (status == "Done") {
                    Icon(Icons.Filled.Check, contentDescription = null)
                }
            },
            colors = AssistChipDefaults.assistChipColors(containerColor = container, labelColor = content),
            modifier = modifier,
        )
    }
    chip()
}

/** Inline error: friendly headline + next step + expandable technical details. */
@Composable
fun ErrorCard(
    modifier: Modifier = Modifier,
    raw: String,
    onRetry: (() -> Unit)? = null,
) {
    if (raw.isBlank()) return
    val friendly = remember(raw) { friendlyError(raw) }
    var expanded by remember(raw) { mutableStateOf(false) }
    val clipboard = LocalClipboardManager.current
    MiuixCard(
        modifier = modifier.fillMaxWidth(),
        colors = MiuixCardDefaults.defaultColors(
            color = MiuixTheme.colorScheme.errorContainer,
        ),
    ) {
        Column(modifier = Modifier.fillMaxWidth().padding(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                MiuixIcon(
                    Icons.Filled.Warning,
                    contentDescription = null,
                    tint = MiuixTheme.colorScheme.onErrorContainer,
                )
                Spacer(modifier = Modifier.width(8.dp))
                MiuixText(
                    friendly.title,
                    style = MiuixTheme.textStyles.subtitle,
                    color = MiuixTheme.colorScheme.onErrorContainer,
                    modifier = Modifier.weight(1f),
                )
                if (onRetry != null) {
                    MiuixTextButton(text = "Retry", onClick = onRetry)
                }
            }
            MiuixText(
                friendly.nextStep,
                style = MiuixTheme.textStyles.footnote1,
                color = MiuixTheme.colorScheme.onErrorContainer,
            )
            Row(verticalAlignment = Alignment.CenterVertically) {
                MiuixTextButton(
                    text = if (expanded) "Hide details" else "Details",
                    onClick = { expanded = !expanded },
                )
                Spacer(modifier = Modifier.weight(1f))
                MiuixIconButton(onClick = { clipboard.setText(AnnotatedString(raw)) }) {
                    MiuixIcon(
                        Icons.Filled.ContentCopy,
                        contentDescription = "Copy error details",
                        tint = MiuixTheme.colorScheme.onErrorContainer,
                    )
                }
            }
            if (expanded) {
                MiuixText(
                    raw.take(600),
                    style = MiuixTheme.textStyles.footnote1,
                    color = MiuixTheme.colorScheme.onErrorContainer,
                )
            }
        }
    }
}

/** Small status line with an info icon (setup hints, sync state, versions). */
@Composable
fun HintLine(text: String, modifier: Modifier = Modifier) {
    Row(modifier = modifier, verticalAlignment = Alignment.CenterVertically) {
        MiuixIcon(
            Icons.Filled.Info,
            contentDescription = null,
            tint = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            modifier = Modifier.size(16.dp),
        )
        Spacer(modifier = Modifier.width(6.dp))
        MiuixText(
            text,
            style = MiuixTheme.textStyles.footnote1,
            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
        )
    }
}

/** `1.1 MB`-style rendering of [bytes] for limit errors. One decimal at MB
 * and above, integer KB below that, plain count below 1000 B (never blank).
 * Pinned to US formatting: user-visible strings must not render `1,1 MB`.
 * Never renders a cross-unit value: the KB branch floors up to 999_950, where
 * 1-decimal MB reads "1.0". Negative input renders "unknown size".
 * Decimal SI throughout (1000-based KB/MB). */
fun formatBytes(bytes: Long): String {
    if (bytes < 0) return "unknown size"
    if (bytes < 1_000L) return "$bytes B"
    // Floor + 999_950 threshold per the KDoc above: no cross-unit values.
    if (bytes < 999_950L) return "${bytes / 1_000} KB"
    return "${"%.1f".format(java.util.Locale.US, bytes / 1_000_000.0)} MB"
}

/**
 * Read-only option spinner (saved values stay intact; picks write the slug).
 *
 * A [OverlaySpinnerPreference] over (value to label) pairs. A saved value
 * with no offered row (kept from a settings import, or an archived account
 * on an old row) renders as a trailing extra row instead of silently
 * selecting the first option — unless the value is blank, which renders
 * nothing extra and just waits for a pick. Picking the extra/unknown row
 * is a no-op; the caller explains below when the value still applies.
 */
@Composable
internal fun PrefsSpinner(
    title: String,
    value: String,
    options: List<Pair<String, String>>,
    unknownLabel: (String) -> String = { it },
    onPick: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val known = options.indexOfFirst { it.first == value }
    val items = options.map { DropdownItem(text = it.second) } +
        // Blank means "nothing picked yet", not an unknown value: no
        // phantom row, just an empty selection until the user picks.
        (if (known >= 0 || value.isBlank()) emptyList() else listOf(DropdownItem(text = unknownLabel(value))))
    OverlaySpinnerPreference(
        title = title,
        items = items,
        selectedIndex = if (known >= 0) known else items.lastIndex,
        onSelectedIndexChange = { i ->
            if (i < options.size) onPick(options[i].first)
        },
        modifier = modifier,
    )
}

/** A top-bar sync button's icon, shared by Tasks and Task Manager (#578,
 * #579): a plain sync glyph at rest, a continuously rotating one while any
 * fetch or mutation write is in flight. TalkBack names the state, not just
 * the button. Descriptions are overridable for non-sync uses (the sidebar
 * update check reuses the spin). */
@Composable
internal fun SyncButtonIcon(
    spinning: Boolean,
    idleDescription: String = "Sync",
    spinningDescription: String = "Syncing",
) {
    if (spinning) {
        val transition = rememberInfiniteTransition(label = "syncSpin")
        val angle by transition.animateFloat(
            initialValue = 0f,
            targetValue = 360f,
            animationSpec = infiniteRepeatable(
                animation = tween(1000, easing = LinearEasing),
            ),
            label = "syncAngle",
        )
        Icon(
            Icons.Filled.Sync,
            contentDescription = spinningDescription,
            modifier = Modifier.rotate(angle),
        )
    } else {
        Icon(Icons.Filled.Sync, contentDescription = idleDescription)
    }
}
