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
    var status by remember { mutableStateOf<DeviceStatus?>(null) }
    var error by remember { mutableStateOf("") }
    var note by remember { mutableStateOf("") }

    suspend fun refresh() {
        if (status == null) loading = true
        DeviceApi(context).status().fold(
            onSuccess = {
                status = it
                error = ""
            },
            onFailure = {
                // A failed read is not a state: drop the last answer rather
                // than keep showing "Sleep" for a laptop that may since
                // have suspended, or a relay that is now unreachable.
                status = null
                error = it.message ?: "Could not read the device state"
            },
        )
        loading = false
    }

    // Re-read while the section is on screen: the laptop can suspend (lid,
    // idle, another client) while this screen stays composed, and a status
    // fetched once on entry would keep offering "Sleep" for a machine that
    // is already asleep. 15s sits well inside the relay's 60s active
    // window, so the button flips to "Wake up" about a minute after suspend.
    LaunchedEffect(Unit) {
        while (true) {
            refresh()
            delay(15_000)
        }
    }

    // The relay calls the laptop active while a heartbeat arrived within 60s,
    // and the agent beats once per ~20s poll cycle. A command therefore shows
    // up on a minute scale, so read until the state flips rather than treating
    // a 2-second-old answer as the result.
    suspend fun waitForState(expected: Boolean): DeviceStatus? {
        repeat(18) {
            delay(5_000)
            val next = DeviceApi(context).status().getOrNull() ?: return@repeat
            if (next.active == expected) return next
        }
        return null
    }

    SectionCard(
        title = "Wake up device",
        subtitle = "Queues a wake for the ESP32 on the home LAN, or suspends the laptop so it " +
            "can be woken later. The laptop must have its wired adapter plugged in.",
    ) {
        if (error.isNotEmpty()) ErrorCard(raw = error)

        val current = status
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
            HintLine(if (current.active) "Device is active." else "Device is inactive.")
            if (current.lastSeen.isNotBlank()) {
                HintLine("Last seen: ${formatSyncTime(current.lastSeen)}")
            }
            MiuixButton(
                onClick = {
                    if (busy) return@MiuixButton
                    busy = true
                    note = ""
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
                                error = ""
                            },
                            onFailure = { error = it.message ?: "Command failed" },
                        )
                        if (result.isSuccess) {
                            val changed = waitForState(expected = !sleeping)
                            if (changed != null) {
                                status = changed
                                note = if (changed.active) "Device is awake." else "Device is asleep."
                            } else {
                                note = "No change yet. The laptop reports within about a " +
                                    "minute and a half; retry if it stays the same."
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
