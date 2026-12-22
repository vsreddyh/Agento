package com.vishnu.agento

/**
 * Settings → Health: the editable health profile (#668).
 *
 * One profile, stored server-side, is what daily-summary evaluates against
 * and what the agent reads/writes through `get_health_profile` /
 * `update_health_profile`. Neither side is authoritative, so this card
 * loads on composition and on every resume, and refetches right after a
 * save: an agent edit shows up here, and a save here is what the agent
 * reads next.
 */

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import top.yukonga.miuix.kmp.basic.Button as MiuixButton
import top.yukonga.miuix.kmp.basic.ButtonDefaults as MiuixButtonDefaults
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.theme.MiuixTheme
import kotlin.math.floor

/**
 * Editable health-profile card: loads the saved goals, validates the form
 * the way the server does, and saves only on an explicit tap.
 *
 * [resumeTick] is the Settings screen's resume counter, so coming back to
 * the app reloads the profile (the agent may have edited it in between).
 * [toasts] surfaces save outcomes; load and validation failures stay inline.
 */
@Composable
internal fun HealthProfileCard(resumeTick: Int, toasts: ToastCenter) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var fields by remember { mutableStateOf<ProfileFields?>(null) }
    var loading by remember { mutableStateOf(true) }
    var saving by remember { mutableStateOf(false) }
    var loadError by remember { mutableStateOf("") }
    var saveError by remember { mutableStateOf("") }
    var validation by remember { mutableStateOf("") }
    var reloadTick by remember { mutableIntStateOf(0) }

    // First composition, every resume, and Retry all land here. A failed
    // load clears the form: stale editable values would look saved.
    LaunchedEffect(resumeTick, reloadTick) {
        loading = true
        loadError = ""
        HealthApi(context).getProfile().fold(
            onSuccess = { fields = fieldsOf(it) },
            onFailure = { e ->
                fields = null
                loadError = e.message ?: e.javaClass.simpleName
            },
        )
        loading = false
    }

    /** Applies one field edit, and drops a validation message it may have fixed. */
    fun update(change: (ProfileFields) -> ProfileFields) {
        fields = fields?.let(change)
        validation = ""
    }

    fun save(profile: HealthProfile) {
        validation = ""
        saveError = ""
        saving = true
        scope.launch {
            val api = HealthApi(context)
            api.updateProfile(profile).fold(
                onSuccess = { saved ->
                    // The server's answer is the stored truth: show it, then
                    // refetch in case the agent wrote between the two calls
                    // (the app always refetches after a write).
                    fields = fieldsOf(saved)
                    toasts.toast("Health targets saved.", ToastKind.Success)
                    api.getProfile().fold(
                        onSuccess = { stored -> fields = fieldsOf(stored) },
                        onFailure = { e -> saveError = e.message ?: e.javaClass.simpleName },
                    )
                },
                onFailure = { e ->
                    val raw = e.message ?: e.javaClass.simpleName
                    saveError = raw
                    val friendly = friendlyError(raw)
                    toasts.toast("${friendly.title} — ${friendly.nextStep}", ToastKind.Error)
                },
            )
            saving = false
        }
    }

    SectionCard(
        title = "Health targets",
        subtitle = "Saved on your server and shared with the agent: what you set here is " +
            "what it reads, and its edits show up here on the next load.",
    ) {
        val f = fields
        if (loading) {
            MiuixText(
                "Loading targets…",
                style = MiuixTheme.textStyles.body2,
                color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            )
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
        } else if (f == null) {
            ErrorCard(
                raw = loadError.ifBlank { "Couldn't load health targets." },
                onRetry = { reloadTick++ },
            )
        } else {
            FieldTitle("Weight goal")
            ModeSpinner(
                title = "Weight goal mode",
                value = f.weightMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(weightMode = v) } },
            )
            NumField(
                label = "Goal (kg)",
                value = f.weight,
                enabled = !saving,
                onChange = { v -> update { it.copy(weight = v) } },
                modifier = Modifier.fillMaxWidth(),
            )

            ModeSpinner(
                title = "Protein mode",
                value = f.proteinMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(proteinMode = v) } },
            )
            BandFields(
                title = "Protein (g)",
                lo = f.proteinLo,
                hi = f.proteinHi,
                enabled = !saving,
                onLo = { v -> update { it.copy(proteinLo = v) } },
                onHi = { v -> update { it.copy(proteinHi = v) } },
            )
            ModeSpinner(
                title = "Fat mode",
                value = f.fatMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(fatMode = v) } },
            )
            BandFields(
                title = "Fat (% of calories)",
                lo = f.fatLo,
                hi = f.fatHi,
                enabled = !saving,
                onLo = { v -> update { it.copy(fatLo = v) } },
                onHi = { v -> update { it.copy(fatHi = v) } },
            )
            FieldTitle("Fiber")
            ModeSpinner(
                title = "Fiber mode",
                value = f.fiberMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(fiberMode = v) } },
            )
            NumField(
                label = "g per 1000 kcal",
                value = f.fiber,
                enabled = !saving,
                onChange = { v -> update { it.copy(fiber = v) } },
                modifier = Modifier.fillMaxWidth(),
            )
            BandFields(
                title = "Carbs (% of calories) — reserved",
                lo = f.carbsLo,
                hi = f.carbsHi,
                enabled = !saving,
                onLo = { v -> update { it.copy(carbsLo = v) } },
                onHi = { v -> update { it.copy(carbsHi = v) } },
            )
            HintLine("Carbs are stored but not evaluated yet.")

            FieldTitle("Activity minimums")
            ModeSpinner(
                title = "Active kcal mode",
                value = f.activeMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(activeMode = v) } },
            )
            NumField(
                label = "Active kcal",
                value = f.active,
                enabled = !saving,
                onChange = { v -> update { it.copy(active = v) } },
                modifier = Modifier.fillMaxWidth(),
            )
            ModeSpinner(
                title = "Workout kcal mode",
                value = f.workoutMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(workoutMode = v) } },
            )
            NumField(
                label = "Workout kcal",
                value = f.workout,
                enabled = !saving,
                onChange = { v -> update { it.copy(workout = v) } },
                modifier = Modifier.fillMaxWidth(),
            )
            ModeSpinner(
                title = "Steps mode",
                value = f.stepsMode,
                enabled = !saving,
                onPick = { v -> update { it.copy(stepsMode = v) } },
            )
            NumField(
                label = "Steps",
                value = f.steps,
                enabled = !saving,
                onChange = { v -> update { it.copy(steps = v) } },
                modifier = Modifier.fillMaxWidth(),
            )
            HintLine(
                "Auto modes are recomputed server-side on every read from history: Auto " +
                    "maintain follows the last 30 days (median or average), and Auto gains " +
                    "follows a logarithmic improvement curve toward your 30-day best — or " +
                    "your all-time personal record for activity.",
            )
            HintLine(
                "Manual values are the fallback when there is no history. For activity, the " +
                    "minimum stays an unconditional floor and your all-time personal record is " +
                    "your best observed day: the gains curve never pushes past it when the " +
                    "baseline is below it, but a higher floor can exceed it.",
            )

            if (validation.isNotEmpty()) {
                MiuixText(
                    validation,
                    style = MiuixTheme.textStyles.footnote1,
                    color = MiuixTheme.colorScheme.error,
                )
            }
            if (saveError.isNotEmpty()) ErrorCard(raw = saveError)
            if (saving) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            MiuixButton(
                onClick = {
                    // Validate before the network: invalid input never
                    // reaches the server (it would reject it anyway).
                    val (profile, problem) = f.parse()
                    if (profile == null) {
                        validation = problem ?: "Check the values and try again."
                    } else {
                        save(profile)
                    }
                },
                enabled = !saving,
                modifier = Modifier.fillMaxWidth(),
                colors = MiuixButtonDefaults.buttonColorsPrimary(),
            ) {
                MiuixText(if (saving) "Saving…" else "Save targets")
            }
        }
    }
}

/** Small caption above a group of fields. */
@Composable
private fun FieldTitle(text: String) {
    MiuixText(
        text,
        style = MiuixTheme.textStyles.footnote1,
        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
    )
}

/** One numeric input: decimal keyboard, single line, no autosave. */
@Composable
private fun NumField(
    label: String,
    value: String,
    enabled: Boolean,
    onChange: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    OutlinedTextField(
        value = value,
        onValueChange = onChange,
        label = { Text(label) },
        singleLine = true,
        enabled = enabled,
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
        modifier = modifier,
    )
}

/** The three wire modes, in the order the spinner offers them. */
private val MODE_OPTIONS = listOf(
    HEALTH_MODE_MANUAL to "Manual",
    HEALTH_MODE_AUTO_MAINTAIN to "Auto maintain",
    HEALTH_MODE_AUTO_GAINS to "Auto gains",
)

/** One target's resolution mode. Picks are ignored while [enabled] is
 * false (a save is in flight), like the numeric fields around it.
 */
@Composable
private fun ModeSpinner(
    title: String,
    value: String,
    enabled: Boolean,
    onPick: (String) -> Unit,
) {
    PrefsSpinner(
        title = title,
        value = value,
        options = MODE_OPTIONS,
        unknownLabel = { it },
        onPick = { picked -> if (enabled) onPick(picked) },
        modifier = Modifier.fillMaxWidth(),
    )
}

/** A lo/hi band (protein, fat, carbs) side by side under one caption. */
@Composable
private fun BandFields(
    title: String,
    lo: String,
    hi: String,
    enabled: Boolean,
    onLo: (String) -> Unit,
    onHi: (String) -> Unit,
) {
    FieldTitle(title)
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        NumField(
            label = "Low",
            value = lo,
            enabled = enabled,
            onChange = onLo,
            modifier = Modifier.weight(1f),
        )
        NumField(
            label = "High",
            value = hi,
            enabled = enabled,
            onChange = onHi,
            modifier = Modifier.weight(1f),
        )
    }
}

/** Editable text mirror of one [HealthProfile]: every scalar is a string,
 * so a half-typed number never collapses to a zero behind the user's back.
 */
private data class ProfileFields(
    val weight: String = "",
    val proteinLo: String = "",
    val proteinHi: String = "",
    val fatLo: String = "",
    val fatHi: String = "",
    val fiber: String = "",
    val carbsLo: String = "",
    val carbsHi: String = "",
    val active: String = "",
    val workout: String = "",
    val steps: String = "",
    // Per-target resolution modes (#671). Edit state like the numbers: a
    // loaded auto mode is kept as-is and written back on save.
    val weightMode: String = HEALTH_MODE_MANUAL,
    val proteinMode: String = HEALTH_MODE_MANUAL,
    val fatMode: String = HEALTH_MODE_MANUAL,
    val fiberMode: String = HEALTH_MODE_MANUAL,
    val activeMode: String = HEALTH_MODE_MANUAL,
    val workoutMode: String = HEALTH_MODE_MANUAL,
    val stepsMode: String = HEALTH_MODE_MANUAL,
)

/** Text for one stored number: whole values without a trailing ".0"
 * ("65", not "65.0"), anything else as the Double prints. */
private fun numText(v: Double): String {
    if (!v.isFinite()) return v.toString()
    return if (v == floor(v)) v.toLong().toString() else v.toString()
}

private fun fieldsOf(p: HealthProfile): ProfileFields = ProfileFields(
    weight = numText(p.weightGoalKg),
    proteinLo = numText(p.proteinG.lo),
    proteinHi = numText(p.proteinG.hi),
    fatLo = numText(p.fatPctOfCal.lo),
    fatHi = numText(p.fatPctOfCal.hi),
    fiber = numText(p.fiberGPer1000Kcal),
    carbsLo = numText(p.carbsPctOfCal.lo),
    carbsHi = numText(p.carbsPctOfCal.hi),
    active = numText(p.activeKcalMin),
    workout = numText(p.workoutKcalMin),
    steps = numText(p.stepsMin),
    weightMode = p.modes.weight,
    proteinMode = p.modes.protein,
    fatMode = p.modes.fat,
    fiberMode = p.modes.fiber,
    activeMode = p.modes.activeKcal,
    workoutMode = p.modes.workoutKcal,
    stepsMode = p.modes.steps,
)

// Plausibility caps, mirroring the server's ValidateProfile bounds
// (internal/healthcheck/store_profile.go and store.go).
private const val MAX_WEIGHT_KG = 500.0
private const val MAX_MACRO_G = 10_000.0
private const val MAX_PCT_OF_CAL = 100.0
private const val MAX_ACTIVE_KCAL = 100_000.0
private const val MAX_WORKOUT_KCAL = 100_000.0
private const val MAX_STEPS = 1_000_000.0

/** Parses fields and keeps the FIRST problem, so one clear message comes
 * back instead of a pile of them. Every failure leaves a 0 behind for the
 * profile it builds, but that profile is never used: a non-null error
 * means the caller does not save.
 */
private class FieldReader {
    var error: String? = null

    fun num(label: String, text: String, cap: Double): Double {
        val v = text.trim().toDoubleOrNull()
        if (v == null || !v.isFinite()) {
            fail("$label needs a number.")
            return 0.0
        }
        if (v < 0) {
            fail("$label can't be negative.")
            return 0.0
        }
        if (v > cap) {
            fail("$label must be at most ${numText(cap)}.")
            return 0.0
        }
        return v
    }

    fun band(name: String, loText: String, hiText: String, cap: Double): HealthBand {
        val lo = num("$name low", loText, cap)
        val hi = num("$name high", hiText, cap)
        if (lo > hi) fail("$name low must be ≤ high.")
        return HealthBand(lo = lo, hi = hi)
    }

    private fun fail(message: String) {
        if (error == null) error = message
    }
}

/** The profile these fields describe, or a null profile plus the first
 * validation problem. Mirrors the server: finite numbers >= 0, ordered
 * bands, percents inside 0..100 and the same plausibility caps.
 */
private fun ProfileFields.parse(): Pair<HealthProfile?, String?> {
    val r = FieldReader()
    val weightKg = r.num("Weight goal (kg)", weight, MAX_WEIGHT_KG)
    val proteinBand = r.band("Protein (g)", proteinLo, proteinHi, MAX_MACRO_G)
    val fatBand = r.band("Fat (% of cal)", fatLo, fatHi, MAX_PCT_OF_CAL)
    val fiberRate = r.num("Fiber (g/1000 kcal)", fiber, MAX_MACRO_G)
    val carbsBand = r.band("Carbs (% of cal)", carbsLo, carbsHi, MAX_PCT_OF_CAL)
    val activeMin = r.num("Active kcal min", active, MAX_ACTIVE_KCAL)
    val workoutMin = r.num("Workout kcal min", workout, MAX_WORKOUT_KCAL)
    val stepsMin = r.num("Steps min", steps, MAX_STEPS)
    val problem = r.error
    if (problem != null) return null to problem
    return HealthProfile(
        weightGoalKg = weightKg,
        proteinG = proteinBand,
        fatPctOfCal = fatBand,
        fiberGPer1000Kcal = fiberRate,
        carbsPctOfCal = carbsBand,
        activeKcalMin = activeMin,
        workoutKcalMin = workoutMin,
        stepsMin = stepsMin,
        // The loaded modes ride along: dropping them here would silently
        // reset every auto target to manual on the next save.
        modes = HealthModes(
            weight = weightMode,
            protein = proteinMode,
            fat = fatMode,
            fiber = fiberMode,
            activeKcal = activeMode,
            workoutKcal = workoutMode,
            steps = stepsMode,
        ),
    ) to null
}
