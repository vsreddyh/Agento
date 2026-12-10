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
        loading = true
        DeviceApi(context).status().fold(
            onSuccess = {
                status = it
                error = ""
            },
            onFailure = { error = it.message ?: "Could not read the device state" },
        )
        loading = false
    }

    LaunchedEffect(Unit) { refresh() }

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
                                note = if (sleeping) "Sleep queued." else "Wake queued."
                                error = ""
                            },
                            onFailure = { error = it.message ?: "Command failed" },
                        )
                        // The agent polls every ~20s and the ESP32 the same;
                        // give the command a beat, then re-read the truth.
                        delay(2500)
                        refresh()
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
