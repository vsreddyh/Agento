@file:OptIn(ExperimentalMaterial3Api::class)

package com.vishnu.agento

/**
 * Settings UI: the hub and every section (#163, third of four moves).
 *
 * Moved verbatim out of MainActivity.kt; the only changes are visibility
 * (`private` to `internal`, same package, so every caller keeps working)
 * and the import list, which carries exactly what this file uses.
 */
import android.Manifest
import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import android.speech.tts.TextToSpeech
import android.util.Log
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material.icons.filled.Cloud
import androidx.compose.material.icons.filled.DarkMode
import androidx.compose.material.icons.filled.Dashboard
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Backup
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Notifications
import androidx.compose.material.icons.filled.PowerSettingsNew
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.content.edit
import androidx.core.net.toUri
import androidx.health.connect.client.PermissionController
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.viewModelScope
import com.mikepenz.markdown.m3.Markdown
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
import top.yukonga.miuix.kmp.preference.ArrowPreference
import top.yukonga.miuix.kmp.theme.MiuixTheme
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlin.coroutines.resume
internal enum class SettingSection(val title: String) {
    Connection("Connection"),
    Health("Health sync"),
    Appearance("Appearance"),
    Widget("Widget"),
    Notifications("Notifications"),
    Behaviour("Behaviour"),
    Wake("Wake up device"),
    Storage("Backup"),
    About("About"),
}


/** App theme mode keys (prefs `theme_mode`; #28). */

/** Settings hub (#60, #493): subsections live in the hub and each gets its
 * own screen (#418). Theme toggle lives under Appearance (#28). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SettingsScreen(
    viewModel: MainViewModel,
    section: SettingSection?,
    wc: WindowClass = WindowClass.Compact,
    onMenu: () -> Unit = {},
    onPick: (SettingSection) -> Unit = {},
    onBack: () -> Unit = {},
    themeMode: String = ThemeStore.SYSTEM,
    onTheme: (String) -> Unit = {},
) {
    val state by viewModel.state
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val toasts = remember(scope) { ToastCenter(scope) }
    var error by remember { mutableStateOf("") }
    // Probe state for the Connection section: declared here (not inside
    // the section) so Save can clear the report AND the footer below can
    // read it — a stale "Connected" must not outlive a failed refetch,
    // and the "not set up yet" hint must not show next to a probe report.
    var testing by remember { mutableStateOf(false) }
    var report by remember { mutableStateOf<String?>(null) }
    // Bumped on every resume so the hub's widget count reflects a
    // placement added (or removed) while the app was in the background —
    // same reason the widget section re-reads.
    var resumeTick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { resumeTick++ }
    // Bumped after a settings import so the fields below reload from prefs.
    var settingsRefresh by remember { mutableIntStateOf(0) }

    /** Refreshes health state after any permission flow returns. */
    val hcPermissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) {
        viewModel.refresh()
    }

    val hcRequest = rememberLauncherForActivityResult(
        PermissionController.createRequestPermissionResultContract()
    ) { granted ->
        // Success is read from the launcher result, not from view-model
        // state: refresh() re-reads the grant asynchronously, so the state
        // immediately after it is still the pre-grant value (same reason
        // HealthScreen reads the result set). Full-set like everywhere
        // else (#672 review, round 13).
        viewModel.refresh()
        if (!HealthConnectManager.hasFullGrant(granted)) {
            viewModel.onSyncError("Permission screen returned without a grant")
        }
    }

    // The toast card floats top-end over the content (Box overlay, not
    // the bottom-anchored Scaffold slot) so it never shifts the layout.
    Box(modifier = Modifier.fillMaxSize()) {
    // Miuix scaffold: the popup host it provides is what the
    // OverlaySpinnerPreference selectors below render through.
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = section?.title ?: "Settings",
                navigationIcon = {
                    if (section != null) {
                        MiuixIconButton(onClick = onBack) {
                            MiuixIcon(Icons.Filled.ArrowBack, contentDescription = "Back")
                        }
                    } else {
                        MiuixIconButton(onClick = onMenu) {
                            MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                        }
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier.fillMaxSize().padding(padding),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(
                modifier = Modifier
                    .contentWidth(wc)
                    .verticalScroll(rememberScrollState())
                    .padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                when (section) {
                    null -> {
                        SettingsHub(
                            serverStatus = if (state.serverUrl.isBlank()) {
                                "Not set up"
                            } else {
                                state.serverUrl
                            },
                            healthStatus = hubHealthStatus(
                                healthAvailable = state.healthAvailable,
                                healthUpdateRequired = state.healthUpdateRequired,
                                healthTransient = state.healthTransient,
                                permissionsGranted = state.permissionsGranted,
                                syncing = state.syncing,
                                lastSyncAt = state.lastSyncAt,
                                paused = BehaviourSettings.syncPaused(context),
                            ),
                            themeStatus = when (themeMode) {
                                ThemeStore.LIGHT -> "Light"
                                ThemeStore.DARK -> "Dark"
                                else -> "System"
                            },
                            notificationsStatus = if (UpdateCheck.canPostNotification(context)) "On" else "Off",
                            behaviourStatus = remember(context, settingsRefresh, resumeTick) {
                                BehaviourSettings.hubStatus(context)
                            },
                            // Re-read on resume, keyed above.
                            widgetStatus = remember(context, resumeTick) {
                                val placed = taskWidgetIds(context).size
                                when (placed) {
                                    0 -> "Not added"
                                    1 -> "1 on home screen"
                                    else -> "$placed on home screen"
                                }
                            },
                            appVersion = remember(context) {
                                UpdateManager.currentVersion(context).first
                            },
                            onPick = onPick,
                        )
                    }
                    SettingSection.Connection -> {
                        SectionCard(
                            title = "Connection",
                        ) {
                            OutlinedTextField(
                                value = state.serverUrl,
                                onValueChange = viewModel::onServerUrl,
                                label = { Text("Server URL") },
                                placeholder = { Text("http://192.168.1.10:8080") },
                                singleLine = true,
                                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            var showPassword by remember { mutableStateOf(false) }
                            OutlinedTextField(
                                value = state.password,
                                onValueChange = viewModel::onPassword,
                                label = { Text("Password") },
                                singleLine = true,
                                visualTransformation = if (showPassword) {
                                    VisualTransformation.None
                                } else {
                                    PasswordVisualTransformation()
                                },
                                trailingIcon = {
                                    MiuixTextButton(
                                        text = if (showPassword) "Hide" else "Show",
                                        onClick = { showPassword = !showPassword },
                                    )
                                },
                                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                                keyboardActions = KeyboardActions(onDone = { /* saved via button */ }),
                                modifier = Modifier.fillMaxWidth(),
                            )
                            /** Saves the server URL + password. */
                            MiuixButton(
                                onClick = {
                                    val prefs = context.getSharedPreferences(
                                        AgentoApp.PREFS_NAME, android.content.Context.MODE_PRIVATE)
                                    prefs.edit {
                                        putString(ServerEndpoint.BASE_KEY, state.serverUrl.trim().trimEnd('/'))
                                        putString(ServerEndpoint.PASSWORD_KEY, state.password.trim())
                                        // Retired keys are deleted wherever the
                                        // canonical ones are written (#433):
                                        // nothing reads them any more, so a
                                        // stale copy must not survive a save.
                                        remove("api_base_url")
                                        remove("server_url")
                                        remove("auth_token")
                                    }
                                    error = ""
                                    report = null
                                    toasts.toast(Toasts.SERVER_SAVED, ToastKind.Success)
                                },
                                enabled = !testing,
                                modifier = Modifier.fillMaxWidth(),
                                colors = MiuixButtonDefaults.buttonColorsPrimary(),
                            ) {
                                MiuixText("Save server")
                            }
                            MiuixButton(
                                onClick = {
                                    testing = true
                                    report = null
                                    error = ""
                                    scope.launch {
                                        // The test is a probe, not a sync: a
                                        // lightweight authenticated GET that
                                        // proves reachability without Health
                                        // Connect grants, uploads, backfill
                                        // or first-sync flips.
                                        val r = withContext(Dispatchers.IO) {
                                            runCatching {
                                                SyncClient(context.applicationContext).probe()
                                            }.getOrNull()
                                        }
                                        if (r == null) {
                                            error = ServerEndpoint.UNCONFIGURED
                                        } else if (r.success) {
                                            report = r.message.ifBlank { "Connected — server reachable (${r.statusCode})." }
                                        } else {
                                            error = r.message.ifBlank { "Sync backend unreachable" }
                                        }
                                        testing = false
                                    }
                                },
                                enabled = !testing,
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                MiuixText(if (testing) "Testing…" else "Test connection")
                            }
                            if (testing) {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                            }
                            val rep = report
                            if (rep != null) {
                                HintLine(rep)
                            }
                        }
                        if (error.isNotEmpty()) {
                            ErrorCard(raw = error)
                        }
                    }
                    SettingSection.Appearance -> {
                        SectionCard(
                            title = "Theme",
                            subtitle = "Follow the system or pick a fixed look.",
                        ) {
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                listOf(
                                    ThemeStore.SYSTEM to "System",
                                    ThemeStore.LIGHT to "Light",
                                    ThemeStore.DARK to "Dark",
                                ).forEach { (value, text) ->
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        modifier = Modifier.selectable(
                                            selected = themeMode == value,
                                            onClick = { onTheme(value) },
                                            role = Role.RadioButton,
                                        ),
                                    ) {
                                        RadioButton(selected = themeMode == value, onClick = null)
                                        MiuixText(text, style = MiuixTheme.textStyles.body2)
                                    }
                                }
                            }
                        }
                    }
                    SettingSection.About -> {
                        AppUpdateSection(toasts)
                    }
                    SettingSection.Health -> {
                        HealthStatusCard(state)
                        // The shared server-side profile (#668): edited here
                        // or by the agent, same document. Above the Health
                        // Connect readiness gate, so it works even when
                        // Health Connect is missing or ungranted.
                        HealthProfileCard(resumeTick = resumeTick, toasts = toasts)

                        // Health sync cadence (#588): the interval,
                        // Wi-Fi-only and pause controls live with the Sync
                        // card, not in Behaviour. Declared here rather than
                        // in the gate branch below so a gate change never
                        // resets them; keyed on settingsRefresh so a
                        // settings import reloads them.
                        var syncHours by remember(settingsRefresh) {
                            mutableStateOf(BehaviourSettings.syncIntervalHours(context))
                        }
                        var wifiOnly by remember(settingsRefresh) {
                            mutableStateOf(BehaviourSettings.syncWifiOnly(context))
                        }
                        var paused by remember(settingsRefresh) {
                            mutableStateOf(BehaviourSettings.syncPaused(context))
                        }
                        // Re-read on resume: the toggle lives in a system
                        // screen, so returning from it is the only moment the
                        // answer can change.
                        val batteryExempt = remember(resumeTick) {
                            runCatching {
                                (context.getSystemService(Context.POWER_SERVICE) as PowerManager)
                                    .isIgnoringBatteryOptimizations(context.packageName)
                            }.getOrDefault(false)
                        }
                        val notifBlocked = remember(resumeTick) {
                            Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                                ContextCompat.checkSelfPermission(
                                    context, Manifest.permission.POST_NOTIFICATIONS,
                                ) != PackageManager.PERMISSION_GRANTED
                        }

                        /** Three-step gate: install Health Connect, grant permissions, then sync. */
                        when {
                            // SDK available but the client failed to build
                            // (#435 review): a dead provider, so a permission
                            // grant cannot fix it — offer a retry instead.
                            state.healthTransient -> {
                                SectionCard(
                                    title = "Health Connect isn't responding",
                                    subtitle = "The app is installed but isn't answering — retry the sync. Granting permissions again won't fix this.",
                                ) {
                                    MiuixButton(
                                        onClick = { viewModel.syncNow() },
                                        enabled = !state.syncing,
                                        modifier = Modifier.fillMaxWidth(),
                                        colors = MiuixButtonDefaults.buttonColorsPrimary(),
                                    ) {
                                        MiuixText(if (state.syncing) "Syncing…" else "Retry sync")
                                    }
                                    if (state.healthPackageInfo.isNotEmpty()) {
                                        HintLine("Health Connect: ${state.healthPackageInfo}")
                                    }
                                }
                            }
                            !state.healthAvailable -> {
                                SectionCard(
                                    // An outdated provider is not a missing one
                                    // (#435 review): the install branch used to
                                    // claim "not installed" for both, so the
                                    // update fix hid behind the wrong title.
                                    title = if (state.healthUpdateRequired) {
                                        "Update Health Connect"
                                    } else {
                                        "Install Health Connect"
                                    },
                                    subtitle = if (state.healthUpdateRequired) {
                                        "Health sync needs a newer Health Connect provider before anything else."
                                    } else {
                                        "Health sync needs the Health Connect app before anything else."
                                    },
                                ) {
                                    MiuixButton(
                                        onClick = {
                                            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                                                ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS)
                                                != PackageManager.PERMISSION_GRANTED
                                            ) {
                                                hcPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                                            }
                                            HealthConnectManager(context).openHealthConnectSettings(context)
                                        },
                                        modifier = Modifier.fillMaxWidth(),
                                        colors = MiuixButtonDefaults.buttonColorsPrimary(),
                                    ) {
                                        MiuixText("Install / update Health Connect")
                                    }
                                }
                            }
                            !state.permissionsGranted -> {
                                SectionCard(
                                    title = "Allow health data",
                                    subtitle = "Agento can only sync what you approve in Health Connect.",
                                ) {
                                    MiuixButton(
                                        onClick = {
                                            val mgr = HealthConnectManager(context)
                                            val launched = mgr.requestPermissions(hcRequest)
                                            if (!launched) {
                                                viewModel.onSyncError("Permission screen unavailable")
                                                mgr.openHealthConnectSettings(context)
                                            }
                                        },
                                        modifier = Modifier.fillMaxWidth(),
                                        colors = MiuixButtonDefaults.buttonColorsPrimary(),
                                    ) {
                                        MiuixText("Grant Health Connect permissions")
                                    }
                                    MiuixButton(
                                        onClick = {
                                            viewModel.onSyncError("Permissions still needed")
                                            HealthConnectManager(context).openHealthConnectSettings(context)
                                        },
                                        modifier = Modifier.fillMaxWidth(),
                                    ) {
                                        MiuixText("Open Health Connect app")
                                    }
                                    MiuixButton(
                                        onClick = {
                                            val intent = android.content.Intent(
                                                android.content.Intent.ACTION_VIEW,
                                                HealthConnectManager.playStoreUrl().toUri(),
                                            )
                                            runCatching { context.startActivity(intent) }
                                        },
                                        modifier = Modifier.fillMaxWidth(),
                                    ) {
                                        MiuixText("Get Health Connect (Play Store)")
                                    }
                                    if (state.healthPackageInfo.isNotEmpty()) {
                                        HintLine("Health Connect: ${state.healthPackageInfo}")
                                    }
                                }
                            }
                            else -> {
                                SectionCard(
                                    title = "Sync",
                                    subtitle = "Push the latest health data to your server now.",
                                ) {
                                    MiuixButton(
                                        onClick = { viewModel.syncNow() },
                                        enabled = !state.syncing,
                                        modifier = Modifier.fillMaxWidth(),
                                        colors = MiuixButtonDefaults.buttonColorsPrimary(),
                                    ) {
                                        MiuixText(if (state.syncing) "Syncing…" else "Sync now")
                                    }
                                    if (state.syncing) {
                                        LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
                                    }
                                }
                            }
                        }

                        // Health sync cadence (#588): the interval, Wi-Fi-only
                        // and pause controls live with the Sync card, not in
                        // Behaviour — and outside the readiness gate above,
                        // so cadence stays configurable before Health
                        // Connect is installed or granted.
                        SectionCard(
                            title = "Health sync cadence",
                            subtitle = "How often health data pushes while the app is idle. Changes apply from the next scheduled run.",
                        ) {
                            PrefsSpinner(
                                title = "Sync every",
                                value = syncHours.toString(),
                                options = BehaviourSettings.SYNC_INTERVAL_OPTIONS_HOURS.map {
                                    it.toString() to BehaviourSettings.intervalChoiceLabel(it)
                                },
                                unknownLabel = {
                                    it.toLongOrNull()?.let(BehaviourSettings::intervalChoiceLabel) ?: it
                                },
                                onPick = {
                                    it.toLongOrNull()?.let { h ->
                                        BehaviourSettings.setSyncIntervalHours(context, h)
                                        syncHours = BehaviourSettings.syncIntervalHours(context)
                                    }
                                },
                            )
                            SwitchRow(
                                text = "Wi-Fi only",
                                sub = "Sync on unmetered Wi-Fi; mobile data never syncs.",
                                checked = wifiOnly,
                                onChange = {
                                    BehaviourSettings.setSyncWifiOnly(context, it)
                                    wifiOnly = it
                                },
                            )
                            SwitchRow(
                                text = "Pause sync",
                                sub = "Stops health sync entirely until resumed (task refresh keeps running).",
                                checked = paused,
                                onChange = {
                                    BehaviourSettings.setSyncPaused(context, it)
                                    paused = it
                                },
                            )
                            HintLine(BehaviourSettings.syncCadenceLine(syncHours, wifiOnly, paused))
                            if (syncHours !in BehaviourSettings.SYNC_INTERVAL_OPTIONS_HOURS) {
                                HintLine("Kept from an import: this cadence isn't offered above, but it still applies.")
                            }
                        }

                        // Background reliability (#672): a periodic worker is
                        // only a promise. Doze and vendor app-killing can
                        // defer it for hours, and the deferred run is
                        // indistinguishable from a stalled watch. This row
                        // exists to make the state visible, because "sync
                        // every hour" reads as a guarantee otherwise. The
                        // exemption needs no runtime permission: opening the
                        // system list and letting the user toggle Agento is
                        // enough, and it avoids the Play policy around
                        // requesting the exemption directly.
                        SectionCard(
                            title = "Background reliability",
                            subtitle = "Android can defer or skip a background sync while the phone sleeps, " +
                                "and Xiaomi's own battery saver can do it far more aggressively. " +
                                "Unrestricted battery keeps Agento's schedule — the button below fixes " +
                                "Agento only; MI Fitness needs the same exemption separately from " +
                                "Xiaomi's own battery settings.",
                        ) {
                            HintLine(
                                if (batteryExempt) {
                                    "Agento is exempt from battery optimization."
                                } else {
                                    "Agento is battery-optimized — background syncs can be deferred."
                                }
                            )
                            // The stall nudge is a notification, so a blocked
                            // grant means the one warning that would have
                            // surfaced the gap never arrives (#672).
                            if (notifBlocked) {
                                HintLine("Notifications are blocked — the stalled-watch warning can't appear.")
                            }
                            MiuixButton(
                                onClick = {
                                    // A vendor ROM may have no such screen; the
                                    // failure is silent because the line above
                                    // already states the current truth.
                                    runCatching {
                                        context.startActivity(
                                            Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS),
                                        )
                                    }.onFailure { Log.e("SettingsScreen", "battery settings unavailable", it) }
                                },
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                MiuixText("Open Agento battery settings")
                            }
                        }

                        if (state.lastSyncAt.isNotEmpty()) {
                            HintLine("Last sync: ${formatSyncTime(state.lastSyncAt)}")
                        }
                        // Watch freshness (#672): last-sync says rows landed;
                        // this says whether the watch gave it
                        // anything. The stalled case is what used to surface
                        // weeks later as a silent hole in the ledger.
                        watchFreshnessLine(state.watchDataAt, java.time.Instant.now())
                            .takeIf { it.isNotEmpty() }?.let { HintLine(it) }
                        val syncFailure = syncFailureOf(state.lastResult)
                        if (syncFailure.isNotEmpty()) {
                            ErrorCard(raw = syncFailure)
                        } else if (state.lastResult.isNotEmpty() && state.lastResult != "syncing…" &&
                            !isFailureRecord(state.lastResult)
                        ) {
                            HintLine(state.lastResult)
                        }
                    }
                    SettingSection.Widget -> {
                        WidgetSettingsSection(refreshTick = settingsRefresh)
                    }
                    SettingSection.Notifications -> {
                        NotificationsSection(refreshTick = settingsRefresh)
                    }
                    SettingSection.Behaviour -> {
                        BehaviourSection(refreshTick = settingsRefresh)
                    }
                    SettingSection.Wake -> {
                        WakeSection()
                    }
                    SettingSection.Storage -> {
                        SettingsBackupSection(
                            scope = viewModel.viewModelScope,
                            busy = viewModel.state.value.backupBusy,
                            onBusy = viewModel::setBackupBusy,
                            claimBackup = viewModel::claimBackup,
                            onImported = {
                                viewModel.refresh()
                                settingsRefresh++
                                toasts.toast(Toasts.SAVED, ToastKind.Success)
                            },
                        )
                    }
                }
            }
        }
        ToastHost(center = toasts, modifier = Modifier.fillMaxWidth())
    }
    }
}

/** Settings hub overview: every subsection with its live status, opening
 * the matching subscreen on tap (titles match 1:1 per platform convention). */
@Composable
internal fun SettingsHub(
    serverStatus: String,
    healthStatus: String,
    themeStatus: String,
    notificationsStatus: String,
    behaviourStatus: String,
    widgetStatus: String,
    appVersion: String,
    onPick: (SettingSection) -> Unit,
) {
    val rows = remember(serverStatus, healthStatus, themeStatus, notificationsStatus, behaviourStatus, widgetStatus, appVersion) {
        listOf(
            HubRow(SettingSection.Connection, serverStatus),
            HubRow(SettingSection.Health, healthStatus),
            HubRow(SettingSection.Appearance, themeStatus),
            HubRow(SettingSection.Widget, widgetStatus),
            HubRow(SettingSection.Notifications, notificationsStatus),
            HubRow(SettingSection.Behaviour, behaviourStatus),
            HubRow(SettingSection.Wake, "Wake or sleep the laptop"),
            HubRow(SettingSection.Storage, "Export & import"),
            HubRow(SettingSection.About, appVersion),
        )
    }
    // One preference row per subsection (#589): the whole row is the tap
    // target, same as before — the Miuix row owns its own padding, so the
    // custom Row + onClickLabel ("Open <section>") goes away with it.
    MiuixCard(modifier = Modifier.fillMaxWidth()) {
        Column {
            rows.forEachIndexed { i, row ->
                if (i > 0) HorizontalDivider()
                ArrowPreference(
                    title = row.section.title,
                    summary = row.status,
                    onClick = { onPick(row.section) },
                    startAction = {
                        MiuixIcon(
                            row.section.hubIcon(),
                            contentDescription = null,
                            tint = MiuixTheme.colorScheme.primary,
                            modifier = Modifier.padding(end = 12.dp),
                        )
                    },
                )
            }
        }
    }
    // No footer hint (#590): the Connection row's own status ("Not set
    // up" vs the URL) already says what needs doing.
}

internal data class HubRow(val section: SettingSection, val status: String)

internal fun SettingSection.hubIcon() = when (this) {
    SettingSection.Connection -> Icons.Filled.Cloud
    SettingSection.Health -> Icons.Filled.Favorite
    SettingSection.Appearance -> Icons.Filled.DarkMode
    SettingSection.Widget -> Icons.Filled.Dashboard
    SettingSection.Notifications -> Icons.Filled.Notifications
    SettingSection.Behaviour -> Icons.Filled.Tune
    SettingSection.Wake -> Icons.Filled.PowerSettingsNew
    SettingSection.Storage -> Icons.Filled.Backup
    SettingSection.About -> Icons.Filled.Info
}

/** Notification permission hub (#493) + spoken-reminder voice (#615).
 *
 * Chat reply alerts are gone with chat. What remains are the reminder and
 * update notices, each with its own switch (reminders in Settings →
 * Behaviour, update notices next to their cadence there). This section
 * owns the one thing they share: the system-level grant — plus the
 * Speech card (voice and delivery for reminder speech), which is
 * notification delivery and lives here rather than in Behaviour.
 */
@Composable
internal fun NotificationsSection(refreshTick: Int = 0) {
    val context = LocalContext.current
    val appCtx = context.applicationContext
    var canPost by remember { mutableStateOf(UpdateCheck.canPostNotification(context)) }
    var status by remember { mutableStateOf("") }
    var failed by remember { mutableStateOf(false) }

    var ttsVoice by remember(refreshTick) {
        mutableStateOf(BehaviourSettings.ttsVoice(context))
    }
    var ttsRate by remember(refreshTick) {
        mutableStateOf(BehaviourSettings.ttsRatePct(context))
    }
    var ttsPitch by remember(refreshTick) {
        mutableStateOf(BehaviourSettings.ttsPitchPct(context))
    }

    LaunchedEffect(Unit) {
        canPost = UpdateCheck.canPostNotification(context)
    }

    /** Asks for the runtime notification grant (Android 13+). */
    val permLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        canPost = granted
        failed = !granted
        status = if (granted) {
            "Allowed — reminders and update notices will post."
        } else {
            "Notifications are still blocked. Allow them for Agento in system Settings."
        }
    }

    // Engine voices for the picker: a short-lived engine lists, then dies.
    // Matched by name at speak time (Voice objects are engine-specific).
    // Bounded: a broken engine answers null, never hangs the section.
    // Null = unknown until the first listing answers: initializing to
    // emptyList() would flash "no voices installed" on the first frame
    // before the engine is ever queried (#434 review). listingVoices starts
    // true for the same reason — the button reads "Loading…" until the
    // effect below settles, instead of offering a reload of nothing.
    var voices by remember { mutableStateOf<List<Pair<String, String>>?>(null) }
    // Unkeyed on purpose: keying on refreshTick would clear the list on
    // every import before the effect below runs, so the settled-skip could
    // never hit and every import would pay the binder spin unconditionally.
    // `listedGen`/`voiceGen` drive freshness instead.
    var listingVoices by remember { mutableStateOf(true) }
    var voiceGen by remember { mutableIntStateOf(0) }
    var listedGen by remember { mutableStateOf(-1) }
    LaunchedEffect(refreshTick, voiceGen) {
        val cur = voices
        val settled = cur != null && cur.isNotEmpty() && listedGen == voiceGen &&
            (ttsVoice.isEmpty() || cur.any { it.first == ttsVoice })
        if (!settled) {
            listingVoices = true
            try {
                // Null on timeout or engine failure: stays null so the hint
                // below reads as engine failure, not "no voices" (#434).
                voices = withTimeoutOrNull(10_000L) { listTtsVoices(appCtx) }
            } finally {
                listingVoices = false
            }
            listedGen = voiceGen
        }
    }

    SectionCard(
        title = "Notifications",
        subtitle = "Task reminders and app-update notices need " +
            "the system grant below. Per-kind switches live in " +
            "Settings → Behaviour.",
    ) {
        if (!canPost) {
            ErrorCard(raw = "Notifications are blocked at the system level.")
            MiuixButton(
                onClick = {
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                        permLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                    }
                },
                modifier = Modifier.fillMaxWidth(),
            ) {
                MiuixText("Allow notifications")
            }
        } else {
            HintLine("Notifications are allowed at the system level.")
        }
        if (status.isNotEmpty()) {
            if (failed) ErrorCard(raw = status) else HintLine(status)
        }
    }

    SectionCard(
        title = "Speech",
        subtitle = "Voice and delivery for reminder speech.",
    ) {
        PrefsSpinner(
            title = "Voice",
            value = ttsVoice,
            options = listOf("" to "Engine default") + voices.orEmpty(),
            unknownLabel = { saved -> voiceShown(saved, voices.orEmpty()) },
            onPick = {
                BehaviourSettings.setTtsVoice(context, it)
                ttsVoice = BehaviourSettings.ttsVoice(context)
            },
        )
        voiceListHint(listingVoices, voices, ttsVoice)?.let { HintLine(it) }
        MiuixTextButton(
            text = if (listingVoices) "Loading…" else "Reload voices",
            onClick = {
                // Eager: two rapid taps must not spin two engines before
                // the effect flips the flag itself.
                listingVoices = true
                voiceGen++
            },
            enabled = !listingVoices,
        )
        PrefsSpinner(
            title = "Rate",
            value = ttsRate.toString(),
            options = BehaviourSettings.TTS_PCT_OPTIONS.map {
                it.toString() to BehaviourSettings.ttsPctLabelFor(BehaviourSettings.KEY_TTS_RATE_PCT, it)
            },
            unknownLabel = {
                BehaviourSettings.ttsPctLabelFor(
                    BehaviourSettings.KEY_TTS_RATE_PCT,
                    it.toLongOrNull() ?: 0L,
                )
            },
            onPick = {
                it.toLongOrNull()?.let { p ->
                    BehaviourSettings.setTtsRatePct(context, p)
                    ttsRate = BehaviourSettings.ttsRatePct(context)
                }
            },
        )
        PrefsSpinner(
            title = "Pitch",
            value = ttsPitch.toString(),
            options = BehaviourSettings.TTS_PCT_OPTIONS.map {
                it.toString() to BehaviourSettings.ttsPctLabelFor(BehaviourSettings.KEY_TTS_PITCH_PCT, it)
            },
            unknownLabel = {
                BehaviourSettings.ttsPctLabelFor(
                    BehaviourSettings.KEY_TTS_PITCH_PCT,
                    it.toLongOrNull() ?: 0L,
                )
            },
            onPick = {
                it.toLongOrNull()?.let { p ->
                    BehaviourSettings.setTtsPitchPct(context, p)
                    ttsPitch = BehaviourSettings.ttsPitchPct(context)
                }
            },
        )
        if (ttsRate !in BehaviourSettings.TTS_PCT_OPTIONS) {
            HintLine("Kept from an import: this rate isn't offered above, but it still applies.")
        }
        if (ttsPitch !in BehaviourSettings.TTS_PCT_OPTIONS) {
            HintLine("Kept from an import: this pitch isn't offered above, but it still applies.")
        }
    }
}

private fun voiceShown(saved: String, voices: List<Pair<String, String>>): String {
    if (saved.isEmpty()) return "Engine default"
    return voices.firstOrNull { it.first == saved }?.second ?: saved
}

/**
 * Voice-picker hint (#434): a dead engine (null) reads as an engine failure
 * with a retry, distinct from an engine that genuinely offers no voices
 * (empty) and from a stored pick the engine no longer offers. Null while a
 * listing is in flight (the button reads "Loading…" instead).
 */
internal fun voiceListHint(
    listing: Boolean,
    voices: List<Pair<String, String>>?,
    savedVoice: String,
): String? {
    if (listing) return null
    if (voices == null) {
        if (savedVoice.isEmpty()) {
            return "The speech engine isn't answering — voice choices are unavailable until it responds."
        }
        return "The speech engine isn't answering — the pick is kept, and Reload voices retries it."
    }
    if (voices.isEmpty()) {
        if (savedVoice.isEmpty()) {
            return "This engine offers no voices — install a voice pack, or leave Engine default."
        }
        return "This engine offers no voices — the pick is kept, and Reload voices retries it."
    }
    if (savedVoice.isNotEmpty() && voices.none { it.first == savedVoice }) {
        return "Kept from an import: this engine no longer offers that voice, but the pick is kept."
    }
    return null
}

/** Lists engine voices as (name to display) pairs, then shuts down.
 * Never throws and never hangs the caller: a constructor failure or an
 * init failure answers null (pair with the timeout in the caller, which
 * cancels and resumes null via invokeOnCancellation's shutdown) — an
 * engine that inits fine but offers nothing answers an empty list, so
 * callers can tell "dead engine" apart from "no voices" (#434). */
private suspend fun listTtsVoices(appCtx: Context): List<Pair<String, String>>? =
    suspendCancellableCoroutine { cont ->
        val ref = java.util.concurrent.atomic.AtomicReference<TextToSpeech?>(null)
        val statusRef = java.util.concurrent.atomic.AtomicInteger(Int.MIN_VALUE)
        val done = java.util.concurrent.atomic.AtomicBoolean(false)
        fun finish(tts: TextToSpeech, status: Int) {
            if (!done.compareAndSet(false, true)) return
            val out = if (status == TextToSpeech.SUCCESS) {
                runCatching {
                    // Stable sort key (locale tag + name), localized label:
                    // sorting by displayName would reorder the picker on
                    // every system-language change.
                    tts.voices.orEmpty()
                        .sortedWith(compareBy({ it.locale?.toString().orEmpty() }, { it.name }))
                        .map { v ->
                            val loc = v.locale?.displayName?.takeIf { it.isNotBlank() }
                            v.name to if (loc != null) "$loc — ${v.name}" else v.name
                        }
                }.getOrNull()
            } else {
                null
            }
            runCatching { tts.shutdown() }
            if (cont.isActive) cont.resume(out)
        }
        // Synchronous-init OEMs run the callback inside the constructor,
        // before `ref` is assigned (see ReminderTts): the callback then only
        // stashes its status, and the tail below finishes explicitly. The
        // CAS keeps a racing async callback from finishing twice.
        //
        // A constructor that throws (missing/broken engine) answers null
        // instead of escaping the LaunchedEffect with `cont` unresumed.
        val tts = runCatching {
            TextToSpeech(appCtx) { status ->
                statusRef.set(status)
                ref.get()?.let { finish(it, status) }
            }
        }.getOrNull()
        if (tts == null) {
            if (done.compareAndSet(false, true) && cont.isActive) cont.resume(null)
            return@suspendCancellableCoroutine
        }
        ref.set(tts)
        val s = statusRef.get()
        if (s != Int.MIN_VALUE) finish(tts, s)
        cont.invokeOnCancellation { runCatching { ref.get()?.shutdown() } }
    }

/** Backup size past which the export status warns: the stored tasks file
 * rides wholesale, so large restores are slow. */
private const val BACKUP_LARGE_BYTES = 5_000_000

// The hard cap (BACKUP_HARD_CAP_BYTES) and its floor slack live on
// SettingsBackup: export() enforces the same wall at the boundary.

/** Names the first few skipped/unreadable files (#339): the count alone
 * says a file was lost, the name says which. */
private fun namesOf(names: List<String>): String {
    val shown = names.take(3).joinToString(", ")
    val more = if (names.size > 3) " (+${names.size - 3} more)" else ""
    return shown + more
}

/** Issue #16: manual settings export/import. SAF pickers need no storage
 * permission; the file the user keeps survives any reinstall gap that outlives
 * cloud backup. [onImported] reloads the on-screen fields from prefs. */
@Composable
internal fun SettingsBackupSection(
    scope: CoroutineScope,
    busy: Boolean,
    onBusy: (Boolean) -> Unit,
    claimBackup: () -> Boolean,
    onImported: () -> Unit,
) {
    val context = LocalContext.current
    // Application context for everything that crosses a suspend boundary: the
    // IO hops must not hold the Activity. UI-only work (toasts, pickers) does.
    val appContext = context.applicationContext
    // The scope is the ViewModel's, NOT the composition's (#339): a rotation
    // cancelled the export mid-write (a truncated backup file) or the import
    // mid-restore (half-applied). The ViewModel's scope outlives the
    // rotation, so the work finishes.

    var status by remember { mutableStateOf("") }
    var failed by remember { mutableStateOf(false) }
    // `busy` is the CALLER's (the ViewModel's) flag, not a local one
    // (#339): the export/import work runs in the ViewModel's scope so it
    // survives a rotation — a composition-scoped gate would reset on
    // rotation and let a second export start next to the first.

    /** Writes the export JSON to the user-picked location. */
    val exportPicker = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument("application/json")
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        // The VM owns the gate (#339): the button's enabled state is
        // UI-only, and two taps before the first recomposition would both
        // pass it — two exports, each holding the peak.
        if (!claimBackup()) return@rememberLauncherForActivityResult
        status = ""
        failed = false
        val job = scope.launch {
            val result = withContext(Dispatchers.IO) {
                runCatching {
                    // Metered BEFORE materializing: export() builds the whole
                    // compact string (~2x bytes as UTF-16) before the first
                    // chunk writes, so a huge backup OOMs before any warning
                    // could display. Lengths only (metadata, no reads).
                    val upfront = SettingsBackup.backupFilesBytes(appContext.filesDir)
                    // Hard refuse past the cap: the warning below is
                    // consent-to-proceed, but consent cannot survive an OOM —
                    // fail with a named error naming the remedy. Disk×2 +
                    // slack: the cap is heap peak, the meter is file bytes.
                    // DISK BYTES: `upfront` is File.length() of the export
                    // files. The cap is a HEAP peak, so the meter doubles it
                    // (the export string runs ~2x as UTF-16) plus the floor
                    // slack. disk x2 is an UPPER BOUND on the string's UTF-16
                    // size for every encoding (1 UTF-8 byte is at most 2
                    // UTF-16 bytes; 3-byte CJK is 2; a 4-byte emoji is a
                    // 2-char surrogate pair = 4), so this pre-meter can
                    // refuse early but never lets an over-cap export
                    // through. The AUTHORITATIVE meter is inside
                    // SettingsBackup.export, and it measures the built
                    // string — the two can disagree (JSON escaping), so
                    // its refusal is what binds. Do not "unify" them into
                    // one meter.
                    if (upfront * 2 + BACKUP_FLOOR_SLACK_BYTES > BACKUP_HARD_CAP_BYTES) {
                        throw IllegalStateException(SettingsBackup.backupTooLargeMessage(upfront))
                    }
                    // The floor counts the STORED FILES only (#339): the
                    // prefs snapshot and the JSON framing are not in
                    // `upfront`, so a prefs-heavy backup reads low here.
                    // The export's own wall (the built string) is what
                    // refuses — this is only the "this may take a moment"
                    // hint, and it may under-warn.
                    if (upfront > BACKUP_LARGE_BYTES) {
                        withContext(Dispatchers.Main) {
                            // Floor, not estimate: the export string runs ~2x
                            // bytes as UTF-16, so the on-disk size understates
                            // the peak.
                            status = "Large backup (${formatBytes(upfront)} on disk; runs larger in memory) — " +
                                "exporting now, this may take a moment."
                            failed = false
                        }
                    }
                    // Sized for the large-backup warning: the export holds
                    // stored files wholesale, so large task files make for
                    // slow restores. Streamed in chunks, not via toByteArray():
                    // the string must exist to write at all, but the duplicate
                    // byte[] copy is avoidable. Compact, not pretty.
                    val export = SettingsBackup.export(appContext)
                    val text = export.json.toString()
                    // Post-build peak check: a concurrent save can grow the
                    // stored files between the meter and this build. Measured
                    // on the STRING ITSELF (length × 2 = UTF-16 bytes:
                    // String.length counts code units, not disk bytes).
                    if (text.length.toLong() * 2 + BACKUP_FLOOR_SLACK_BYTES > BACKUP_HARD_CAP_BYTES) {
                        throw IllegalStateException(
                            "Backup grew past the safe limit during export. " +
                                "Delete old tasks, then try again.",
                        )
                    }
                    var written = 0L
                    val opened = appContext.contentResolver.openOutputStream(uri)
                        ?: throw IllegalStateException("Could not open the selected file for writing")
                    val counting = object : java.io.FilterOutputStream(opened) {
                        override fun write(b: Int) {
                            out.write(b)
                            written++
                        }
                        override fun write(b: ByteArray, off: Int, len: Int) {
                            out.write(b, off, len)
                            written += len
                        }
                        // Pinned explicitly: the 3-arg form is what counts, and
                        // single-arg write(ByteArray) only counts via delegation.
                        override fun write(b: ByteArray) {
                            write(b, 0, b.size)
                        }
                    }
                    try {
                        java.io.OutputStreamWriter(counting, Charsets.UTF_8).use { w ->
                            var off = 0
                            while (off < text.length) {
                                // Char-index split is safe: the Writer carries an
                                // unpaired high surrogate across the write()
                                // boundary, so a split pair never becomes a
                                // replacement char. Byte-counted chunks would.
                                val end = minOf(off + 65536, text.length)
                                w.write(text, off, end - off)
                                off = end
                            }
                        }
                    } catch (e: CancellationException) {
                        // A cancelled export would leave a HALF-WRITTEN file
                        // at the user's URI (#339): it looks like a finished
                        // backup and would fail to import. Delete the partial
                        // file — the user picked a destination, not a broken
                        // file. Then let the cancellation through.
                        runCatching { appContext.contentResolver.delete(uri, null, null) }
                            .onFailure { Log.w("Agento", "export cleanup failed", it) }
                        throw e
                    }
                    written to export.unreadable
                }.onFailure { e ->
                    // Cancellation is NOT a failure (#339): a cancelled
                    // export (navigated away) must not report an error
                    // toast — it rethrows, and the write block above already
                    // deleted the partial file.
                    if (e is CancellationException) throw e
                }
            }
            status = result.fold(
                onSuccess = { (size, unreadable) ->
                    val missing = if (unreadable.isEmpty()) {
                        ""
                    } else {
                        " " + unreadable.size + " file(s) could not be read: " + namesOf(unreadable)
                    }
                    if (size > BACKUP_LARGE_BYTES) {
                        Toasts.EXPORTED + " Large backup (${formatBytes(size)}) — " +
                            "large task files make restores slow." + missing
                    } else {
                        Toasts.EXPORTED + missing
                    }
                },
                onFailure = { e -> e.message ?: e.javaClass.simpleName },
            )
            failed = result.isFailure
        }
        // The gate drops with the work (#339): a cancelled export (the
        // scope dies with the screen) must not leave the buttons disabled
        // forever — and the flag lives in the ViewModel, so a rotation
        // keeps it while the export still runs.
        job.invokeOnCompletion { onBusy(false) }
    }

    /** Reads a previously exported file and applies its known keys. */
    val importPicker = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocument()
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        // The VM owns the gate (#339): the button's enabled state is
        // UI-only, and two taps before the first recomposition would both
        // pass it — two exports, each holding the peak.
        if (!claimBackup()) return@rememberLauncherForActivityResult
        status = ""
        failed = false
        val job = scope.launch {
            val result = withContext(Dispatchers.IO) {
                runCatching {
                    // Metered BEFORE reading: symmetric with the export
                    // pre-peak warning. SIZE via the provider (metadata, no
                    // read); unknown (-1) skips the warning, not the import.
                    val pickedBytes = runCatching {
                        appContext.contentResolver.query(uri, null, null, null, null)?.use { c ->
                            val i = c.getColumnIndex(android.provider.OpenableColumns.SIZE)
                            if (i >= 0 && c.moveToFirst()) c.getLong(i) else -1L
                        } ?: -1L
                    }.getOrDefault(-1L)
                    if (pickedBytes > BACKUP_LARGE_BYTES) {
                        withContext(Dispatchers.Main) {
                            // Same floor caveat as the export meter.
                            status = "Large backup (${formatBytes(pickedBytes)} on disk; runs larger in memory) — " +
                                "restoring may take a moment."
                            failed = false
                        }
                    }
                    // Symmetric hard refuse with the export path: readText() +
                    // JSONObject() hold ~2x the file bytes, so an unbounded
                    // import OOMs the same way an unbounded export would.
                    // DISK BYTES (provider-reported size).
                    if (pickedBytes >= 0 && pickedBytes * 2 + BACKUP_FLOOR_SLACK_BYTES > BACKUP_HARD_CAP_BYTES) {
                        throw IllegalStateException(
                            "Backup too large to import safely (${formatBytes(pickedBytes)} on disk). " +
                                "Delete old tasks, export a smaller backup, then try again.",
                        )
                    }
                    val text = appContext.contentResolver.openInputStream(uri)?.use { input ->
                        // Pinned UTF-8 like the writer side: the SAF stream
                        // carries no charset, so the platform default must not decide.
                        // BOUNDED read with early abort: the SIZE pre-read
                        // trusts provider metadata, which cloud providers may
                        // omit or understate — readText() would then materialize
                        // an unbounded string. Chunks abort mid-read on the cap.
                        // The cap is checked INSIDE the loop, so the string
                        // never exceeds it by more than one 64 KB chunk: an
                        // unknown size is bounded by the read, not by the
                        // pre-read. Refusing an unknown size up front would
                        // break the providers that do not report SIZE at all.
                        val sb = StringBuilder()
                        input.bufferedReader(Charsets.UTF_8).use { r ->
                            val buf = CharArray(65536)
                            while (true) {
                                val n = r.read(buf)
                                if (n < 0) break
                                sb.append(buf, 0, n)
                                // UTF-16 BYTES (StringBuilder length).
                                if (sb.length.toLong() * 2 + BACKUP_FLOOR_SLACK_BYTES > BACKUP_HARD_CAP_BYTES) {
                                    throw IllegalStateException(
                                        "Backup too large to import safely. " +
                                            "Delete old tasks, export a smaller backup, then try again.",
                                    )
                                }
                            }
                        }
                        sb.toString()
                    } ?: throw IllegalStateException("Could not open the selected file for reading")
                    // Post-read peak gate, mirroring the export post-build
                    // check: a lying provider would otherwise sail the pre-read
                    // refuse into an OOM readText() + JSONObject(). UTF-16
                    // BYTES (String.length counts code units, not bytes).
                    if (text.length.toLong() * 2 + BACKUP_FLOOR_SLACK_BYTES > BACKUP_HARD_CAP_BYTES) {
                        throw IllegalStateException(
                            "Backup too large to import safely. " +
                                "Delete old tasks, export a smaller backup, then try again.",
                        )
                    }
                    SettingsBackup.importFrom(appContext, org.json.JSONObject(text)).getOrThrow()
                }.onFailure { e ->
                    // A cancelled import is not a failure (#339): it must
                    // not report an error toast.
                    if (e is CancellationException) throw e
                }
            }
            result.fold(
                onSuccess = { outcome ->
                    // Skipped files are named (#339): a dropped stored file is
                    // not restored, and "Restored N" alone reads as success.
                    val skippedNote = if (outcome.skipped.isEmpty()) {
                        ""
                    } else {
                        " " + outcome.skipped.size + " file(s) skipped: " + namesOf(outcome.skipped)
                    }
                    status = "Restored ${outcome.applied} setting(s).$skippedNote"
                    onImported()
                },
                onFailure = { e -> status = e.message ?: e.javaClass.simpleName },
            )
            failed = result.isFailure
        }
        // The gate drops with the work (#339): a cancelled export (the
        // scope dies with the screen) must not leave the buttons disabled
        // forever — and the flag lives in the ViewModel, so a rotation
        // keeps it while the export still runs.
        job.invokeOnCompletion { onBusy(false) }
    }

    SectionCard(
        title = "Backup",
        subtitle = "Keep a copy of your settings somewhere safe. Restoring brings them back after a reinstall.",
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            MiuixButton(
                onClick = { exportPicker.launch("agento-settings.json") },
                enabled = !busy,
                modifier = Modifier.weight(1f),
            ) {
                MiuixText("Export settings")
            }
            MiuixButton(
                onClick = {
                    // Wide mime list (#339): many file managers report a
                    // .json backup as text/plain, and a filtered picker
                    // would then hide the user's only backup file.
                    importPicker.launch(arrayOf("application/json", "text/plain", "*/*"))
                },
                enabled = !busy,
                modifier = Modifier.weight(1f),
            ) {
                MiuixText("Import settings")
            }
        }
        if (busy) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(modifier = Modifier.size(20.dp))
                Spacer(modifier = Modifier.width(8.dp))
                MiuixText("Working…", style = MiuixTheme.textStyles.footnote1)
            }
        }
        if (status.isNotEmpty()) {
            if (failed) ErrorCard(raw = status) else HintLine(status)
        }
    }
}

/** Issue #6: check-then-install updater against GitHub Releases on main.
 *
 * Issue #366: the manual button now funnels through [UpdateCheck.run], so
 * this section, the startup one-shot and the periodic worker all read and
 * write the same persisted snapshot — the pending release below can never
 * disagree with a completed automatic check.
 *
 * About stays HintLine-free (#597): transient successes toast (the
 * section-wide [ToastHost] is the record for a tap that worked), while
 * failures — fresh or persisted — surface via [ErrorCard].
 */
@Composable
internal fun AppUpdateSection(toasts: ToastCenter) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    // Re-read on resume: an automatic check can land while the user is
    // looking at another tab, and this section must show it on return.
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }

    // Keyed like the pending release below: an in-place update + return
    // changes what "installed" means, and a stale pair would disagree with
    // the pending check until process restart.
    var checkSeq by remember { mutableIntStateOf(0) }
    val (installedName, installedCode) = remember(context, tick, checkSeq) {
        UpdateManager.currentVersion(context)
    }
    // The persisted outcome of the latest completed check (manual or
    // automatic). `checkSeq` re-derives it after our own manual check
    // finishes, so the pending release and the persisted failure below
    // always agree without refetching.
    val snapshot = remember(context, tick, checkSeq) { UpdateCheck.snapshot(context) }
    val pending = remember(context, tick, checkSeq) { UpdateCheck.pendingRelease(context) }
    var status by remember { mutableStateOf("") }
    var failed by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var progress by remember { mutableFloatStateOf(-1f) }
    // A background automatic check landing while a manual result is on
    // screen would show two answers at once: drop the manual one on
    // resume (never mid-check — `busy` guards the in-flight case).
    // Keyed on tick only, not checkSeq: our own completion bumps
    // checkSeq without touching tick, so our fresh result survives.
    // `busy` is deliberately NOT a key (#382): keying it would re-run this
    // effect when an in-flight check flips it false, which is precisely the
    // manual result the line above says must survive. The read is a
    // one-shot snapshot of "was a check running when we resumed", not a
    // subscription, so the stale-closure form is the intended one.
    LaunchedEffect(tick) {
        if (!busy) {
            status = ""
            failed = false
        }
    }

    /** Returns from the "install unknown apps" toggle — install if allowed now. */
    val unknownSourcesReturn = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) {
        if (UpdateManager.canInstallUnknownApps(context)) {
            toasts.toast("Allowed — tap Download & install again.")
        } else {
            failed = true
            status = "Install permission still off. Turn on “Allow from this source”, then retry."
        }
    }

    SectionCard(
        title = "Version",
        subtitle = "Installed: $installedName ($installedCode)",
    ) {
        /** Checks /releases/latest and diffs the tag against the installed build. */
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            MiuixButton(
                onClick = {
                    busy = true
                    progress = -1f
                    status = ""
                    failed = false
                    scope.launch {
                        // notify = false: the result is on screen already —
                        // a notification would duplicate it.
                        UpdateCheck.run(context, notify = false)
                            .onSuccess { rel ->
                                if (UpdateManager.isNewer(rel.tag, installedName, installedCode)) {
                                    toasts.toast("Update available: ${rel.name}")
                                } else {
                                    toasts.toast(Toasts.UP_TO_DATE, ToastKind.Success)
                                }
                                checkSeq++
                            }
                            .onFailure { e ->
                                failed = true
                                status = e.message ?: e.javaClass.simpleName
                                checkSeq++
                            }
                        busy = false
                    }
                },
                enabled = !busy,
                modifier = Modifier.weight(1f),
                colors = MiuixButtonDefaults.buttonColorsPrimary(),
            ) {
                MiuixText("Check for updates")
            }
            MiuixButton(
                onClick = {
                    val rel = pending ?: return@MiuixButton
                    if (!UpdateManager.canInstallUnknownApps(context)) {
                        runCatching { unknownSourcesReturn.launch(UpdateManager.unknownSourcesIntent(context)) }
                        failed = true
                        status = "Allow “install unknown apps” for Agento, then tap again."
                        return@MiuixButton
                    }
                    busy = true
                    progress = 0f
                    status = ""
                    failed = false
                    scope.launch {
                        val dest = java.io.File(
                            java.io.File(context.cacheDir, "updates"),
                            "agento-${rel.tag}.apk",
                        )
                        UpdateManager.download(rel.apkUrl, dest) { p -> progress = p }
                            .onSuccess { apk ->
                                toasts.toast("Downloaded — opening the installer…")
                                runCatching {
                                    context.startActivity(UpdateManager.installIntent(context, apk))
                                }.onFailure { e ->
                                    failed = true
                                    status = e.message ?: e.javaClass.simpleName
                                }
                            }
                            .onFailure { e ->
                                failed = true
                                status = e.message ?: e.javaClass.simpleName
                            }
                        busy = false
                    }
                },
                enabled = !busy && pending != null,
                modifier = Modifier.weight(1f),
                colors = MiuixButtonDefaults.buttonColorsPrimary(),
            ) {
                MiuixText("Download & install")
            }
        }
        if (busy && progress >= 0f) {
            LinearProgressIndicator(
                progress = { progress.coerceIn(0f, 1f) },
                modifier = Modifier.fillMaxWidth(),
            )
        } else if (busy) {
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
        }
        val rel = pending
        if (rel != null && rel.notes.isNotBlank()) {
            // Rendered as Markdown (not raw text) so changelog headings and
            // lists never show their `#`/`-` markers in the app. Full notes:
            // truncating raw Markdown mid-token can leave unclosed syntax
            // and render broken output.
            Markdown(
                content = rel.notes,
                modifier = Modifier.fillMaxWidth(),
            )
        }
        // Failures surface via ErrorCard, fresh or persisted: `status`
        // carries the manual result (cleared on resume), while
        // `snapshot.error` carries the last failed check until a later
        // success clears it — a failed background poll still shows after
        // reopening Settings. Success needs no line: the pending release
        // above (or its absence, confirmed by toast) already says what a
        // fresh check found.
        if (failed && status.isNotEmpty()) {
            ErrorCard(raw = status)
        } else if (snapshot.error.isNotBlank()) {
            ErrorCard(raw = "Last check failed: ${snapshot.error}")
        }
    }
}

/** Task-widget placement settings (Settings → Widget, #592): one static
 * entry plus Configure, and the widget refresh cadence (#595). Settings
 * configures the lowest-numbered placement; extra home-screen widgets keep
 * rendering with their saved settings (they just have no UI here any more).
 */
@Composable
internal fun WidgetSettingsSection(refreshTick: Int = 0) {
    val context = LocalContext.current
    var widgetMinutes by remember(refreshTick) {
        mutableStateOf(BehaviourSettings.widgetSyncIntervalMinutes(context))
    }
    // Re-read on resume: the user can add or drop a placement (or come
    // back from the launcher) while this screen sits in the back stack,
    // and a stale entry here is worse than useless.
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    // Filtered against each id's own provider info: the voice widget's
    // placement must never be listed (or configured) as a task widget.
    // Sorted ascending so "the first" placement is stable across reboots
    // and re-adds: raw host order can flip, which would retarget Configure
    // silently (#592 review).
    val widgetIds = remember(context, tick) {
        taskWidgetIds(context).sorted()
    }
    val canPin = remember(context) {
        AppWidgetManager.getInstance(context).isRequestPinAppWidgetSupported
    }
    val config = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) { tick++ }

    SectionCard(
        title = "Widget",
    ) {
        if (widgetIds.isEmpty()) {
            MiuixText(
                "No task widget on your home screen yet.",
                style = MiuixTheme.textStyles.body1,
            )
            MiuixText(
                "Long-press an empty spot on the home screen, then Widgets → Agento — or use the button below.",
                style = MiuixTheme.textStyles.footnote1,
                color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            )
            // Only where the launcher supports pinning: on the ones that
            // don't, requestPinAppWidget is a silent no-op, so a button
            // that does nothing would be worse than no button. The
            // instructions above still apply there.
            if (canPin) {
                MiuixButton(
                    onClick = {
                        AppWidgetManager.getInstance(context)
                            .requestPinAppWidget(
                                ComponentName(context, TaskWidget::class.java), null, null)
                    },
                ) { MiuixText("Add the widget") }
            }
        } else {
            // One static entry bound to the lowest placement id (#592):
            // the section configures exactly one widget.
            val first = widgetIds.first()
            // Custom title prefixes a static "Tasks"; a non-default view
            // is appended so the entry names the placement it configures
            // even without a custom title.
            val entryLabel = remember(context, tick, first) {
                val s = TaskWidget.settingsFor(context, first)
                val custom = widgetTitle(s.title, "")
                buildString {
                    if (custom.isNotEmpty()) append("$custom · ")
                    append("Tasks")
                    if (s.view != TaskWidgetView.Open) append(" · ${s.view.title}")
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(modifier = Modifier.weight(1f)) {
                    MiuixText(
                        entryLabel,
                        style = MiuixTheme.textStyles.body1,
                    )
                }
                Spacer(modifier = Modifier.width(12.dp))
                MiuixButton(
                    onClick = {
                        config.launch(
                            Intent(context, TaskWidgetConfigActivity::class.java)
                                .putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, first)
                        )
                    },
                ) { MiuixText("Configure") }
            }
            if (widgetIds.size > 1) {
                MiuixText(
                    "Settings configures the lowest-numbered placement; others keep their saved settings.",
                    style = MiuixTheme.textStyles.footnote1,
                    color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
                )
            }
        }
    }

    SectionCard(
        title = "Widget refresh",
        subtitle = "How often the home-screen widget re-renders.",
    ) {
        PrefsSpinner(
            title = "Refresh every",
            value = widgetMinutes.toString(),
            options = BehaviourSettings.WIDGET_SYNC_INTERVAL_OPTIONS_MINUTES.map {
                it.toString() to BehaviourSettings.minutesChoiceLabelFor(
                    BehaviourSettings.KEY_WIDGET_SYNC_INTERVAL_MINUTES, it)
            },
            unknownLabel = {
                BehaviourSettings.minutesChoiceLabelFor(
                    BehaviourSettings.KEY_WIDGET_SYNC_INTERVAL_MINUTES,
                    it.toLongOrNull() ?: 0L,
                )
            },
            onPick = {
                it.toLongOrNull()?.let { m ->
                    BehaviourSettings.setWidgetSyncIntervalMinutes(context, m)
                    widgetMinutes = BehaviourSettings.widgetSyncIntervalMinutes(context)
                }
            },
        )
        if (widgetMinutes !in BehaviourSettings.WIDGET_SYNC_INTERVAL_OPTIONS_MINUTES) {
            HintLine("Kept from an import: this interval isn't offered above, but it still applies.")
        }
    }
}

/** Settings Health card headline (#435 review): update-required outranks
 * not-installed. The old order checked availability first, which made the
 * update branch dead code — update-required devices read "not installed"
 * while the sync card said "needs an update". Pure so a JVM test pins the
 * order; the strings stay here, next to their renderer. */
internal fun healthStatusLine(
    healthAvailable: Boolean,
    healthUpdateRequired: Boolean,
    healthTransient: Boolean = false,
): String =
    when {
        healthUpdateRequired -> "Health Connect needs an update"
        // A transiently dead client reads as not responding, like the hub
        // row and the sync message — never "ready" for a client that
        // isn't answering (#471 review).
        healthTransient -> "Health Connect isn't responding"
        !healthAvailable -> "Health Connect not installed"
        else -> "Health Connect ready"
    }

/** Hub Health row (#435 review): same order as [healthStatusLine], short
 * strings for the hub. A transiently dead client reads as not responding,
 * never "setup needed" — setup cannot fix it. A paused sync reads Paused,
 * never Ready/Synced — nothing runs while paused (#588). Pure for the same reason. */
internal fun hubHealthStatus(
    healthAvailable: Boolean,
    healthUpdateRequired: Boolean,
    healthTransient: Boolean,
    permissionsGranted: Boolean,
    syncing: Boolean,
    lastSyncAt: String,
    paused: Boolean = false,
): String = when {
    healthUpdateRequired -> "Update needed"
    healthTransient -> "Not responding"
    !healthAvailable -> "Not installed"
    !permissionsGranted -> "Setup needed"
    paused -> "Paused"
    syncing -> "Syncing…"
    lastSyncAt.isNotEmpty() -> "Synced"
    else -> "Ready"
}

/** Settings Health card permission line (#435 review): a transiently dead
 * client forces an empty grant set, so "not granted yet" would imply a
 * grant that cannot fix anything — the line says unknown instead. Pure
 * for JVM pinning, like its neighbours. */
internal fun healthPermLine(permissionsGranted: Boolean, healthTransient: Boolean): String =
    when {
        healthTransient -> "Permissions unknown — the client isn't responding"
        permissionsGranted -> "Permissions granted"
        else -> "Permissions not granted yet"
    }

/** Summarizes Health Connect install vs. permission state for Settings. */
@Composable
internal fun HealthStatusCard(state: UiState) {
    MiuixCard(modifier = Modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            val healthText = healthStatusLine(
                state.healthAvailable,
                state.healthUpdateRequired,
                state.healthTransient,
            )
            val permText = healthPermLine(state.permissionsGranted, state.healthTransient)
            MiuixText(healthText, style = MiuixTheme.textStyles.subtitle)
            MiuixText(
                permText,
                style = MiuixTheme.textStyles.body2,
                color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            )
        }
    }
}
