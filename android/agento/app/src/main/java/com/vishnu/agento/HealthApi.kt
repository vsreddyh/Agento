package com.vishnu.agento

import android.content.Context
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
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

/** One goal row from the server's daily summary: the rendered line, a
 * status word, the target floor and the user's best. Every field is
 * optional because an older or partial payload may omit it.
 */
@Immutable
data class HealthTarget(
    val display: String? = null,
    val status: String = "unknown",
    val min: Double? = null,
    val personalRecord: Double? = null,
)

/** The daily-summary goal rows, one per tracked metric. A missing entry
 * stays null rather than becoming a zero target.
 */
@Immutable
data class HealthTargets(
    val protein: HealthTarget? = null,
    val fiber: HealthTarget? = null,
    val fat: HealthTarget? = null,
    val weight: HealthTarget? = null,
    val activeKcal: HealthTarget? = null,
    val workoutKcal: HealthTarget? = null,
    val steps: HealthTarget? = null,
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
    val targets: HealthTargets? = null,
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

/** Lenient target-row read: a wrong-typed or missing field yields its
 * default (null display/min/record, status "unknown") instead of
 * throwing, because one odd goal row must not hide the whole day.
 */
internal fun parseHealthTarget(o: JSONObject): HealthTarget {
    fun num(key: String): Double? {
        if (o.isNull(key)) return null
        return (o.opt(key) as? Number)?.toDouble()
    }
    val display = if (o.isNull("display")) null else o.opt("display") as? String
    val status = if (o.isNull("status")) "" else o.optString("status", "")
    return HealthTarget(
        display = display,
        status = status.ifBlank { "unknown" },
        min = num("min"),
        personalRecord = num("personal_record"),
    )
}

/** Target rows from a daily-summary `targets` object. A non-object entry
 * is skipped (stays null) rather than failing the day.
 */
internal fun parseHealthTargets(o: JSONObject): HealthTargets {
    fun entry(key: String): HealthTarget? =
        o.optJSONObject(key)?.let { parseHealthTarget(it) }
    return HealthTargets(
        protein = entry("protein"),
        fiber = entry("fiber"),
        fat = entry("fat"),
        weight = entry("weight"),
        activeKcal = entry("active_kcal"),
        workoutKcal = entry("workout_kcal"),
        steps = entry("steps"),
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
    val targets = root.optJSONObject("targets")?.let { parseHealthTargets(it) }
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
        targets = targets,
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

/** One inclusive numeric band (low..high) from the health profile. */
@Immutable
data class HealthBand(
    val lo: Double = 0.0,
    val hi: Double = 0.0,
)

/** How one target is resolved: a fixed manual value, or a server-computed
 * automatic one (#671). Only these three strings are valid on the wire.
 */
internal const val HEALTH_MODE_MANUAL = "manual"
internal const val HEALTH_MODE_AUTO_MAINTAIN = "auto_maintain"
internal const val HEALTH_MODE_AUTO_GAINS = "auto_gains"

/** Per-target resolution modes from the health profile, one field per
 * target. Unknown or missing values read as [HEALTH_MODE_MANUAL], never a
 * throw, so an older server (no "modes" at all) behaves as before.
 */
@Immutable
data class HealthModes(
    val weight: String = HEALTH_MODE_MANUAL,
    val protein: String = HEALTH_MODE_MANUAL,
    val fat: String = HEALTH_MODE_MANUAL,
    val fiber: String = HEALTH_MODE_MANUAL,
    val activeKcal: String = HEALTH_MODE_MANUAL,
    val workoutKcal: String = HEALTH_MODE_MANUAL,
    val steps: String = HEALTH_MODE_MANUAL,
) {
    /** True when every target is manually set (the pre-#671 wire shape). */
    internal fun allManual(): Boolean = !anyAuto()

    /** True when at least one target is server-computed. */
    internal fun anyAuto(): Boolean = listOf(
        weight, protein, fat, fiber, activeKcal, workoutKcal, steps,
    ).any { it != HEALTH_MODE_MANUAL }
}

/** The user's health goals, as stored by the server. Every field defaults
 * to a neutral zero so a caller can build one up field by field.
 */
@Immutable
data class HealthProfile(
    val weightGoalKg: Double = 0.0,
    val proteinG: HealthBand = HealthBand(),
    val fatPctOfCal: HealthBand = HealthBand(),
    val fiberGPer1000Kcal: Double = 0.0,
    val carbsPctOfCal: HealthBand = HealthBand(),
    val activeKcalMin: Double = 0.0,
    val workoutKcalMin: Double = 0.0,
    val stepsMin: Double = 0.0,
    val modes: HealthModes = HealthModes(),
)

/** The profile fields as the PUT body: snake_case keys, no envelope. The
 * "modes" object is written only when a target is non-manual, so a fully
 * manual profile stays readable by pre-#671 servers that reject unknown
 * fields; when it is written, all seven keys are (the server reads it as a
 * full modes object).
 */
internal fun healthProfileJson(profile: HealthProfile): JSONObject {
    val json = JSONObject()
        .put("weight_goal_kg", profile.weightGoalKg)
        .put(
            "protein_g",
            JSONObject().put("lo", profile.proteinG.lo).put("hi", profile.proteinG.hi),
        )
        .put(
            "fat_pct_of_cal",
            JSONObject().put("lo", profile.fatPctOfCal.lo).put("hi", profile.fatPctOfCal.hi),
        )
        .put("fiber_g_per_1000_kcal", profile.fiberGPer1000Kcal)
        .put(
            "carbs_pct_of_cal",
            JSONObject().put("lo", profile.carbsPctOfCal.lo).put("hi", profile.carbsPctOfCal.hi),
        )
        .put("active_kcal_min", profile.activeKcalMin)
        .put("workout_kcal_min", profile.workoutKcalMin)
        .put("steps_min", profile.stepsMin)
    val modes = profile.modes
    if (modes.anyAuto()) {
        json.put(
            "modes",
            JSONObject()
                .put("weight", modes.weight)
                .put("protein", modes.protein)
                .put("fat", modes.fat)
                .put("fiber", modes.fiber)
                .put("active_kcal", modes.activeKcal)
                .put("workout_kcal", modes.workoutKcal)
                .put("steps", modes.steps),
        )
    }
    return json
}

/** Parses the profile envelope (`{"ok":true,"profile":{…}}`). Unlike the
 * day parser, a malformed profile is a hard error: the PUT screen must
 * never silently save zeros over real goals. `updated_at` is ignored.
 */
internal fun parseHealthProfile(body: String): HealthProfile {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    val p = root.optJSONObject("profile")
        ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    fun num(key: String): Double {
        if (p.isNull(key)) throw RuntimeException(HEALTH_SHAPE_ERROR)
        return (p.opt(key) as? Number)?.toDouble()
            ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
    }
    fun band(key: String): HealthBand {
        val o = p.optJSONObject(key) ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
        fun side(k: String): Double {
            if (o.isNull(k)) throw RuntimeException(HEALTH_SHAPE_ERROR)
            return (o.opt(k) as? Number)?.toDouble()
                ?: throw RuntimeException(HEALTH_SHAPE_ERROR)
        }
        return HealthBand(lo = side("lo"), hi = side("hi"))
    }
    // Optional "modes" (#671): an older server omits it, and an unknown or
    // blank mode falls back to manual rather than failing the profile.
    fun mode(m: JSONObject, key: String): String {
        val raw = if (m.isNull(key)) "" else m.optString(key, "")
        return when (raw) {
            HEALTH_MODE_AUTO_MAINTAIN, HEALTH_MODE_AUTO_GAINS -> raw
            else -> HEALTH_MODE_MANUAL
        }
    }
    val modesObj = p.optJSONObject("modes")
    val modes = if (modesObj == null) {
        HealthModes()
    } else {
        HealthModes(
            weight = mode(modesObj, "weight"),
            protein = mode(modesObj, "protein"),
            fat = mode(modesObj, "fat"),
            fiber = mode(modesObj, "fiber"),
            activeKcal = mode(modesObj, "active_kcal"),
            workoutKcal = mode(modesObj, "workout_kcal"),
            steps = mode(modesObj, "steps"),
        )
    }
    return HealthProfile(
        weightGoalKg = num("weight_goal_kg"),
        proteinG = band("protein_g"),
        fatPctOfCal = band("fat_pct_of_cal"),
        fiberGPer1000Kcal = num("fiber_g_per_1000_kcal"),
        carbsPctOfCal = band("carbs_pct_of_cal"),
        activeKcalMin = num("active_kcal_min"),
        workoutKcalMin = num("workout_kcal_min"),
        stepsMin = num("steps_min"),
        modes = modes,
    )
}

/** One message for a server that does not speak the health shape. No
 * upgrade direction here: ErrorCard pairs the raw with friendlyError's
 * unexpected-shape arm (check for a newer app), so naming the server
 * would contradict it on the same card. */
internal const val HEALTH_SHAPE_ERROR =
    "Unexpected response shape — the server sent no health data."

private val HEALTH_JSON_MEDIA = "application/json; charset=utf-8".toMediaType()

/**
 * Health client over health-api (`/api/health`, same bearer auth as the
 * other health-api clients): the day rollup the Health page renders as
 * today cards (GET daily-summary) and the saved goals (GET/PUT profile).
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

    /** GET (body null) or PUT the profile, returning the raw envelope. Same
     * error contract as the other health routes: a 404 names the server
     * update, everything else carries the server's `detail` (truncated).
     */
    private fun profileRequest(method: String, body: JSONObject?): Result<String> {
        val base = base()
        if (base.isEmpty()) {
            return Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
        }
        return runCatching {
            val builder = Request.Builder()
                .url(base + "/api/health/profile")
                .header("Authorization", "Bearer ${password()}")
            if (method == "PUT") {
                builder.put(
                    (body ?: JSONObject()).toString().toRequestBody(HEALTH_JSON_MEDIA),
                )
            } else {
                builder.get()
            }
            http.newCall(builder.build()).execute().use { response ->
                val text = response.body?.string() ?: ""
                if (!response.isSuccessful) {
                    // Same pre-Phase-C story as dailySummary: a 404 means
                    // the server predates the endpoint, so the update
                    // direction is the server's. No "404"/"not found"
                    // tokens, or friendlyError would misroute it app-side.
                    if (response.code == 404) {
                        throw RuntimeException("This health endpoint needs a newer server — update the server, then retry.")
                    }
                    val detail = runCatching { JSONObject(text).optString("detail", "") }.getOrElse { "" }
                    val msg = if (detail.isNotBlank()) detail else text
                    throw RuntimeException("HTTP ${response.code}: ${msg.take(200)}")
                }
                text
            }
        }
    }

    /** Parses the profile envelope both verbs answer with, so the wire
     * shape has one home next to the call that reads it. */
    private fun parseProfileBody(text: String): HealthProfile = parseHealthProfile(text)

    /** The saved health profile (goals, bands and activity minimums). */
    suspend fun getProfile(): Result<HealthProfile> =
        withContext(Dispatchers.IO) {
            profileRequest("GET", null).mapCatching { parseProfileBody(it) }
        }

    /** Replaces the whole profile and returns what the server stored. */
    suspend fun updateProfile(profile: HealthProfile): Result<HealthProfile> =
        withContext(Dispatchers.IO) {
            profileRequest("PUT", healthProfileJson(profile))
                .mapCatching { parseProfileBody(it) }
        }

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
