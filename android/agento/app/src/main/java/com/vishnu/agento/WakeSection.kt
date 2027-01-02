package com.vishnu.agento

import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import top.yukonga.miuix.kmp.basic.Button as MiuixButton
import top.yukonga.miuix.kmp.basic.ButtonDefaults as MiuixButtonDefaults
import top.yukonga.miuix.kmp.basic.Text as MiuixText

/**
 * Settings → "Wake up device".
 *
 * One button whose meaning follows the laptop's reported state: "Wake up"
 * when it is inactive, "Sleep" when it is active. The state comes from the
 * laptop agent's heartbeat through the relay; the command is queued through
 * health-api, so the app needs nothing beyond its existing server URL and
 * password.
 *
 * The active action is suspend, not power-off: this laptop's Ethernet is a USB
 * adapter, and a full shutdown cuts its power, leaving nothing to receive the
 * magic packet. Suspend keeps the NIC armed.
 */
@Composable
internal fun WakeSection() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var loading by remember { mutableStateOf(true) }
    var busy by remember { mutableStateOf(false) }
    var refreshing by remember { mutableStateOf(false) }
    var status by remember { mutableStateOf<DeviceStatus?>(null) }
    // Read and command failures are separate slots: a periodic read must not
    // wipe a failed Sleep/Wake message, nor a command clear a read error.
    var readError by remember { mutableStateOf("") }
    var commandError by remember { mutableStateOf("") }
    var note by remember { mutableStateOf("") }
    // The active value `note` describes (set when a command finishes). A
    // later periodic read that observes the opposite state clears the note
    // instead of leaving "Device is awake." under a "Wake up" button after
    // the laptop suspends on its own. Null while a command is still queued.
    var noteActive by remember { mutableStateOf<Boolean?>(null) }

    suspend fun refresh() {
        // One read at a time: the periodic loop, Retry, and the post-command
        // refresh must not race, or a slow stale answer overwrites a fresh one.
        if (refreshing) return
        refreshing = true
        try {
            val wasNull = status == null
            if (wasNull) loading = true
            DeviceApi(context).status().fold(
                onSuccess = {
                    val previousReason = status?.reason
                    status = it
                    readError = ""
                    // Recovering from the Retry screen: the discarded state
                    // took its command error with it, so do not resurrect a
                    // stale failed-command message over the fresh button.
                    if (wasNull) commandError = ""
                    // Clear the command note on a state flip, or when the
                    // agent withdraws a refusal reason (adapter plugged in).
                    if (noteActive != null && (it.active != noteActive ||
                            (previousReason?.isNotBlank() == true && it.reason.isBlank()))) {
                        note = ""
                        noteActive = null
                    }
                },
                onFailure = {
                    readError = it.message ?: "Could not read the device state"
                    // A failed read is not a state: drop the last answer rather
                    // than keep showing "Sleep" for a laptop that may since
                    // have suspended, or a relay that is now unreachable. Never
                    // while a command is in flight: blanking status then would
                    // unmount the Working button mid-command and offer Retry
                    // alongside the still-running wait.
                    if (!busy) status = null
                },
            )
        } finally {
            refreshing = false
            loading = false
        }
    }

    // Re-read while the section is on screen: the laptop can suspend (lid,
    // idle, another client) while this screen stays composed, and a status
    // fetched once on entry would keep offering "Sleep" for a machine that
    // is already asleep. The relay flips active=false as soon as a sleep is
    // delivered, with the 60s heartbeat window only as a fallback for an
    // agent that disappears without a sleep command; this loop reads every
    // 15s. Suspended ticks while busy: waitForState polls every 5s.
    LaunchedEffect(Unit) {
        while (true) {
            if (!busy) refresh()
            delay(15_000)
        }
    }

    // Sleep delivery marks the laptop inactive within a second, so the button
    // leaves "Working…" on the first 5s tick. A refused sleep (no wired WoL
    // adapter) instead reports a reason while staying active, so stop there
    // too rather than waiting out the 90s fallback for a lost agent. A wake
    // never stops on a refusal reason — only on the laptop actually waking.
    suspend fun waitForState(expected: Boolean, stopOnReason: Boolean = false): DeviceStatus? {
        repeat(18) {
            delay(5_000)
            val next = DeviceApi(context).status().getOrNull() ?: return@repeat
            if (next.active == expected || (stopOnReason && next.reason.isNotBlank())) return next
        }
        return null
    }

    SectionCard(
        title = "Wake up device",
        subtitle = "Queues a wake for the ESP32 on the home LAN, or suspends the laptop so it " +
            "can be woken later. The laptop must have its wired adapter plugged in.",
    ) {
        val current = status
        // On the Retry screen the read failure is what emptied the screen,
        // so it wins over any older failed-command message.
        val shownError = if (current == null) readError else commandError.ifEmpty { readError }
        if (shownError.isNotEmpty()) ErrorCard(raw = shownError)
        if (current == null) {
            if (loading) {
                HintLine("Checking the device…")
                LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            }
            MiuixButton(
                onClick = { if (!loading) scope.launch { refresh() } },
                enabled = !loading,
                modifier = Modifier.fillMaxWidth(),
            ) {
                MiuixText("Retry")
            }
        } else {
            HintLine(
                if (current.active && current.reason.isNotBlank()) current.reason
                else if (current.active) "Device is active."
                else "Device is inactive.",
            )
            if (current.lastSeen.isNotBlank()) {
                HintLine("Last seen: ${formatSyncTime(current.lastSeen)}")
            }
            MiuixButton(
                onClick = {
                    if (busy) return@MiuixButton
                    busy = true
                    note = ""
                    noteActive = null
                    commandError = ""
                    val sleeping = current.active
                    scope.launch {
                        val result = if (sleeping) {
                            DeviceApi(context).sleep()
                        } else {
                            DeviceApi(context).wake()
                        }
                        result.fold(
                            onSuccess = {
                                note = (if (sleeping) "Sleep queued; " else "Wake queued; ") +
                                    "waiting for the laptop (up to ~90s)…"
                                commandError = ""
                            },
                            onFailure = { commandError = it.message ?: "Command failed" },
                        )
                        if (result.isSuccess) {
                            val changed = waitForState(expected = !sleeping, stopOnReason = sleeping)
                            if (changed != null) {
                                status = changed
                                // A refusal reason is already shown by the
                                // status hint line; don't render it twice.
                                note = when {
                                    sleeping && changed.reason.isNotBlank() -> ""
                                    changed.active -> "Device is awake."
                                    else -> "Device is asleep."
                                }
                                noteActive = changed.active
                            } else {
                                note = "No change yet. The laptop reports within about a " +
                                    "minute and a half; retry if it stays the same."
                                // Describes the still-unchanged state: a later
                                // read that sees the flip clears the note.
                                noteActive = sleeping
                                refresh()
                            }
                        }
                        busy = false
                    }
                },
                enabled = !busy,
                modifier = Modifier.fillMaxWidth(),
                colors = MiuixButtonDefaults.buttonColorsPrimary(),
            ) {
                MiuixText(
                    when {
                        busy -> "Working…"
                        current.active -> "Sleep"
                        else -> "Wake up"
                    },
                )
            }
            if (busy) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            HintLine(
                "Sleep keeps the USB adapter powered so the magic packet can wake it; " +
                    "a full power-off usually cannot.",
            )
        }
        if (note.isNotEmpty()) HintLine(note)
    }
}
