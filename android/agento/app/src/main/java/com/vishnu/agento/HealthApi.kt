package com.vishnu.agento

import android.content.Context
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.util.concurrent.TimeUnit
import androidx.compose.runtime.Immutable
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** One workout entry inside a day's summary (minutes + optional kcal). */
@Immutable
data class HealthWorkout(
    val type: String = "",
    val minutes: Double? = null,
    val kcal: Double? = null,
)

/** One day's health rollup. Every scalar is nullable: missing data reads
 * as null, never a measured zero (the server's contract — a partial-macro
 * food day is a lower bound, and a day with no food rows has null totals).
 */
@Immutable
data class HealthDay(
    val day: String = "",
    val foodCount: Long = 0L,
    val calIn: Double? = null,
    val proteinG: Double? = null,
    val proteinCount: Long? = null,
    val fiberG: Double? = null,
    val fiberCount: Long? = null,
    val fatG: Double? = null,
    val fatCount: Long? = null,
    val carbsG: Double? = null,
    val carbsCount: Long? = null,
    val kcalCount: Long? = null,
    val sleepHours: Double? = null,
    val sessionCount: Int = 0,
    val workouts: List<HealthWorkout> = emptyList(),
    val workoutKcal: Double? = null,
    val activeKcal: Double? = null,
    val steps: Long? = null,
    val weightKg: Double? = null,
)

internal fun parseHealthWorkout(o: JSONObject): HealthWorkout {
    fun num(key: String): Double? {
        if (o.isNull(key)) return null
        val v = o.opt(key)
        return (v as? Number)?.toDouble()
    }
    return HealthWorkout(
        type = o.optString("type", ""),
        minutes = num("minutes"),
        kcal = num("kcal"),
    )
}

/** Parses a daily-summary envelope (`{"ok":true,"day":…}` plus the
 * rollup). Missing, null, or wrong-typed scalars stay null; a missing
 * day or a non-object envelope throws — a corrupt summary must read as
 * stale, never as an empty healthy day. */
internal fun parseHealthDay(body: String): HealthDay {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    val day = optJsonStr(root, "day")
    if (day.isEmpty()) throw RuntimeException(HEALTH_SHAPE_ERROR)
    fun num(key: String): Double? {
        if (root.isNull(key)) return null
        return (root.opt(key) as? Number)?.toDouble()
    }
    fun lng(key: String): Long? {
        if (root.isNull(key)) return null
        return (root.opt(key) as? Number)?.toLong()
    }
    var protein: Double? = null
    var proteinCount: Long? = null
    var fiber: Double? = null
    var fiberCount: Long? = null
    var fat: Double? = null
    var fatCount: Long? = null
    var carbs: Double? = null
    var carbsCount: Long? = null
    var kcalCount: Long? = null
    if (!root.isNull("totals")) {
        root.optJSONObject("totals")?.let { t ->
            if (!t.isNull("protein")) protein = (t.opt("protein") as? Number)?.toDouble()
            if (!t.isNull("fiber")) fiber = (t.opt("fiber") as? Number)?.toDouble()
            if (!t.isNull("fat")) fat = (t.opt("fat") as? Number)?.toDouble()
            if (!t.isNull("carbs")) carbs = (t.opt("carbs") as? Number)?.toDouble()
        }
    }
    if (!root.isNull("macro_counts")) {
        root.optJSONObject("macro_counts")?.let { m ->
            if (!m.isNull("kcal")) kcalCount = (m.opt("kcal") as? Number)?.toLong()
            if (!m.isNull("protein")) proteinCount = (m.opt("protein") as? Number)?.toLong()
            if (!m.isNull("fiber")) fiberCount = (m.opt("fiber") as? Number)?.toLong()
            if (!m.isNull("fat")) fatCount = (m.opt("fat") as? Number)?.toLong()
            if (!m.isNull("carbs")) carbsCount = (m.opt("carbs") as? Number)?.toLong()
        }
    }
    val workouts = buildList {
        root.optJSONArray("workouts")?.let { arr ->
            for (i in 0 until arr.length()) {
                arr.optJSONObject(i)?.let { add(parseHealthWorkout(it)) }
            }
        }
    }
    var weightKg: Double? = null
    if (!root.isNull("weight")) {
        root.optJSONObject("weight")?.let { w ->
            if (!w.isNull("kg")) weightKg = (w.opt("kg") as? Number)?.toDouble()
        }
    }
    return HealthDay(
        day = day,
        foodCount = lng("foods") ?: 0L,
        calIn = num("cal_in"),
        proteinG = protein,
        proteinCount = proteinCount,
        fiberG = fiber,
        fiberCount = fiberCount,
        fatG = fat,
        fatCount = fatCount,
        carbsG = carbs,
        carbsCount = carbsCount,
        kcalCount = kcalCount,
        sleepHours = num("sleep_hours"),
        sessionCount = root.optJSONArray("sessions")?.length() ?: 0,
        workouts = workouts,
        workoutKcal = num("workout_kcal"),
        activeKcal = num("active_kcal"),
        steps = lng("steps"),
        weightKg = weightKg,
    )
}

/** One weight row: the day's measurement in kg. */
@Immutable
data class HealthWeight(
    val date: String = "",
    val kg: Double? = null,
)

internal fun parseHealthWeight(o: JSONObject): HealthWeight? {
    val date = optJsonStr(o, "date")
    if (date.isEmpty()) return null
    if (o.isNull("kg")) return HealthWeight(date, null)
    return HealthWeight(date, (o.opt("kg") as? Number)?.toDouble())
}

/** Parses a weight range envelope (`{"ok":true,"weights":[...]}`). Rows
 * without a date are skipped; a missing envelope throws. */
internal fun parseHealthWeights(body: String): List<HealthWeight> {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    val arr = root.optJSONArray("weights")
        ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    return buildList {
        for (i in 0 until arr.length()) {
            arr.optJSONObject(i)?.let { parseHealthWeight(it)?.let { w -> add(w) } }
        }
    }
}

/** One message for a server that does not speak the health shape. No
 * upgrade direction here: ErrorCard pairs the raw with friendlyError's
 * unexpected-shape arm (check for a newer app), so naming the server
 * would contradict it on the same card. */
internal const val HEALTH_SHAPE_ERROR =
    "Unexpected response shape — the server sent no health data."

/**
 * Health client over health-api (`/api/health`, same bearer auth as the
 * other health-api clients). Today the app needs one verb: the day
 * rollup the Health page renders as today cards.
 */
class HealthApi(context: Context) {

    private val appCtx = context.applicationContext
    private val prefs = appCtx.getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
    private val http = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .build()

    private fun base(): String = ServerEndpoint.base(prefs)

    private fun password(): String = ServerEndpoint.password(prefs)

    /** The day rollup for one YYYY-MM-DD date (usually today, IST). */
    suspend fun dailySummary(day: String): Result<HealthDay> =
        withContext(Dispatchers.IO) {
            val base = base()
            if (base.isEmpty()) {
                return@withContext Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
            }
            runCatching {
                val request = Request.Builder()
                    .url(base + "/api/health/daily-summary?day=" + MoneyApi.encode(day))
                    .header("Authorization", "Bearer ${password()}")
                    .get()
                    .build()
                http.newCall(request).execute().use { response ->
                    val text = response.body?.string() ?: ""
                    if (!response.isSuccessful) {
                        // Brand-new endpoint, so a 404 means the server
                        // predates Phase C — the update direction is the
                        // server's, opposite the shared 404 arm's app-side
                        // guess. Say so without the "404"/"not found"
                        // tokens so friendlyError can't misroute it there.
                        if (response.code == 404) {
                            throw RuntimeException("This health endpoint needs a newer server — update the server, then retry.")
                        }
                        val detail = runCatching { JSONObject(text).optString("detail", "") }.getOrElse { "" }
                        val msg = if (detail.isNotBlank()) detail else text
                        throw RuntimeException("HTTP ${response.code}: ${msg.take(200)}")
                    }
                    parseHealthDay(text)
                }
            }
        }

    /** Weight rows for a YYYY-MM-DD window (inclusive), ascending. */
    suspend fun listWeights(start: String, end: String): Result<List<HealthWeight>> =
        withContext(Dispatchers.IO) {
            val base = base()
            if (base.isEmpty()) {
                return@withContext Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
            }
            runCatching {
                val request = Request.Builder()
                    .url(base + "/api/health/weight?start=" + MoneyApi.encode(start) + "&end=" + MoneyApi.encode(end))
                    .header("Authorization", "Bearer ${password()}")
                    .get()
                    .build()
                http.newCall(request).execute().use { response ->
                    val text = response.body?.string() ?: ""
                    if (!response.isSuccessful) {
                        // Same pre-Phase-C story as dailySummary: a 404
                        // names the server update without the 404 tokens.
                        if (response.code == 404) {
                            throw RuntimeException("This health endpoint needs a newer server — update the server, then retry.")
                        }
                        val detail = runCatching { JSONObject(text).optString("detail", "") }.getOrElse { "" }
                        val msg = if (detail.isNotBlank()) detail else text
                        throw RuntimeException("HTTP ${response.code}: ${msg.take(200)}")
                    }
                    parseHealthWeights(text)
                }
            }
        }
}
