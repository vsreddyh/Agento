package com.vishnu.agento

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.util.concurrent.TimeUnit

/** The laptop control-plane state the relay reports. `lastSeen` is an RFC3339
 * instant, blank when the agent has never checked in. `reason` is the agent's
 * note explaining why a sleep was refused (#711), blank when there is none. */
internal data class DeviceStatus(
    val active: Boolean,
    val lastSeen: String = "",
    val reason: String = "",
)

/** Parses one `/api/device` status body. Lenient on missing keys so an older
 * relay without `reason` still reads; pure so it unit-tests on the JVM. */
internal fun parseDeviceStatus(body: String): DeviceStatus {
    val o = JSONObject(body)
    return DeviceStatus(
        active = o.optBoolean("active", false),
        lastSeen = o.optString("lastSeen", ""),
        reason = o.optString("reason", ""),
    )
}

/**
 * The "Wake up device" section's client. health-api owns the auth and forwards
 * to the wol-relay with the server-side token, so this app keeps its one
 * credential (the app password):
 *
 *   GET  /api/device       -> {"active":bool,"lastSeen":"…","reason":"…"}
 *   POST /api/device/wake  -> 202 {"queued":"wake"}
 *   POST /api/device/sleep -> 202 {"queued":"sleep"}
 *
 * `sleep` suspends the laptop (not a power-off): the USB Ethernet NIC must
 * stay powered for the magic packet to work, and a full shutdown usually cuts
 * it.
 */
internal class DeviceApi(context: Context) {

    companion object {
        // One shared client, like every other API object here: a per-call
        // OkHttpClient would leak a pool and its dispatcher threads.
        private val sharedHttp: OkHttpClient by lazy {
            OkHttpClient.Builder()
                .connectTimeout(10, TimeUnit.SECONDS)
                .readTimeout(20, TimeUnit.SECONDS)
                .build()
        }
    }

    private val appCtx = context.applicationContext
    private val prefs = appCtx.getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
    private val http: OkHttpClient get() = sharedHttp

    private fun base(): String = ServerEndpoint.base(prefs)
    private fun password(): String = ServerEndpoint.password(prefs)

    suspend fun status(): Result<DeviceStatus> = withContext(Dispatchers.IO) {
        request("GET", "/api/device").mapCatching(::parseDeviceStatus)
    }

    suspend fun wake(): Result<Unit> = withContext(Dispatchers.IO) {
        request("POST", "/api/device/wake").map { }
    }

    suspend fun sleep(): Result<Unit> = withContext(Dispatchers.IO) {
        request("POST", "/api/device/sleep").map { }
    }

    private fun request(method: String, path: String): Result<String> {
        val base = base()
        if (base.isEmpty()) {
            return Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
        }
        return runCatching {
            val builder = Request.Builder()
                .url(base + path)
                .header("Authorization", "Bearer ${password()}")
            when (method) {
                "GET" -> builder.get()
                "POST" -> builder.post("{}".toRequestBody(JSON_MEDIA))
                else -> throw IllegalArgumentException("Unknown method: $method")
            }
            http.newCall(builder.build()).execute().use { response ->
                val text = response.body?.string() ?: ""
                if (!response.isSuccessful) {
                    // health-api's error envelope is `detail`; prefer it over a
                    // bare code so the section can show why (e.g. relay down).
                    val detail = runCatching { JSONObject(text).optString("detail") }
                        .getOrDefault("")
                    throw RuntimeException(
                        if (detail.isNotBlank()) detail
                        else "HTTP ${response.code}: ${text.take(200)}"
                    )
                }
                text
            }
        }
    }
}

private val JSON_MEDIA = "application/json; charset=utf-8".toMediaType()
