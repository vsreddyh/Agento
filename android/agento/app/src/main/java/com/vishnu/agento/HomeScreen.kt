package com.vishnu.agento

/**
 * Home landing (#632 Phase E): the default destination. Summary cards per
 * area plus Vico charts — 30-day spend, weight trend, 7-day completions —
 * all derived client-side from the existing endpoints (no new server
 * surface). A stale section reads as stale (error card), never as empty.
 */

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import android.graphics.Path
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Menu
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.patrykandpatrick.vico.compose.cartesian.CartesianChartHost
import com.patrykandpatrick.vico.compose.cartesian.layer.rememberColumnCartesianLayer
import com.patrykandpatrick.vico.compose.cartesian.layer.rememberLine
import com.patrykandpatrick.vico.compose.cartesian.layer.rememberLineCartesianLayer
import com.patrykandpatrick.vico.compose.cartesian.VicoScrollState
import com.patrykandpatrick.vico.compose.cartesian.rememberCartesianChart
import com.patrykandpatrick.vico.compose.cartesian.rememberVicoScrollState
import com.patrykandpatrick.vico.compose.common.component.rememberShapeComponent
import com.patrykandpatrick.vico.core.cartesian.layer.LineCartesianLayer
import com.patrykandpatrick.vico.core.common.Fill
import com.patrykandpatrick.vico.core.common.shape.Shape
import com.patrykandpatrick.vico.compose.cartesian.axis.rememberBottom
import com.patrykandpatrick.vico.core.cartesian.Scroll
import com.patrykandpatrick.vico.core.cartesian.axis.HorizontalAxis
import com.patrykandpatrick.vico.core.cartesian.data.CartesianChartModelProducer
import com.patrykandpatrick.vico.core.cartesian.data.CartesianValueFormatter
import com.patrykandpatrick.vico.core.cartesian.data.columnSeries
import com.patrykandpatrick.vico.core.cartesian.data.lineSeries
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.launch
// Miuix (HyperOS) design system (#623): aliased where the names collide
// with the material3 wildcard above.
import top.yukonga.miuix.kmp.basic.Card as MiuixCard
import top.yukonga.miuix.kmp.basic.Icon as MiuixIcon
import top.yukonga.miuix.kmp.basic.IconButton as MiuixIconButton
import top.yukonga.miuix.kmp.basic.Scaffold as MiuixScaffold
import top.yukonga.miuix.kmp.basic.SmallTopAppBar
import top.yukonga.miuix.kmp.basic.Text as MiuixText
import top.yukonga.miuix.kmp.basic.TextButton as MiuixTextButton
import top.yukonga.miuix.kmp.theme.MiuixTheme

/** Chart windows, in days. */
internal const val HOME_SPEND_DAYS = 30
internal const val HOME_COMPLETIONS_DAYS = 7
internal const val HOME_WEIGHT_DAYS = 30

/** Per-day expense totals (rupees) for the last [days] ending [today],
 * oldest first; days without expenses read as 0. Transfers and income
 * are not spend. */
internal fun spendPerDay(
    transactions: List<MoneyTransaction>,
    days: Int,
    today: java.time.LocalDate,
): List<Double> {
    val byDay = mutableMapOf<String, Long>()
    for (t in transactions) {
        if (t.type != "expense") continue
        val d = t.date.trim()
        if (d.isEmpty()) continue
        byDay[d] = (byDay[d] ?: 0L) + t.amountPaise
    }
    return (days - 1 downTo 0).map { back ->
        val key = today.minusDays(back.toLong()).toString()
        (byDay[key] ?: 0L) / 100.0
    }
}

/** IST calendar day for a completion stamp (RFC3339 instant, falling back
 * to a leading YYYY-MM-DD); null when neither parses. */
internal fun completionDay(raw: String): String? {
    val t = raw.trim()
    if (t.isEmpty()) return null
    runCatching {
        return java.time.Instant.parse(t).atZone(IST).toLocalDate().toString()
    }
    return runCatching { java.time.LocalDate.parse(t.take(10)).toString() }.getOrNull()
}

/** Completions per day for the last [days] ending [today], oldest first,
 * from change-log instants (already windowed server-side). */
internal fun completionsPerDay(
    instants: List<String>,
    days: Int,
    today: java.time.LocalDate,
): List<Int> {
    val window = (days - 1 downTo 0).map { today.minusDays(it.toLong()).toString() }.toSet()
    val counts = mutableMapOf<String, Int>()
    for (raw in instants) {
        val d = completionDay(raw) ?: continue
        if (d in window) counts[d] = (counts[d] ?: 0) + 1
    }
    return (days - 1 downTo 0).map { back ->
        counts[today.minusDays(back.toLong()).toString()] ?: 0
    }
}

/** Weight trend runs: contiguous measured stretches over the last [days]
 * ending [today], oldest first. Each run is (x, y) index/value lists where
 * x is the day offset into the window — plotting runs as separate series
 * breaks the line at gaps while keeping true time spacing. */
internal fun weightRuns(
    weights: List<HealthWeight>,
    days: Int,
    today: java.time.LocalDate,
): List<Pair<List<Int>, List<Double>>> {
    val byDay = weights
        .filter { it.date.isNotBlank() && it.kg != null }
        .associate { it.date to it.kg!! }
    val runs = mutableListOf<Pair<List<Int>, List<Double>>>()
    var xs = mutableListOf<Int>()
    var ys = mutableListOf<Double>()
    for (back in days - 1 downTo 0) {
        val idx = days - 1 - back
        val kg = byDay[today.minusDays(back.toLong()).toString()]
        if (kg == null) {
            if (xs.isNotEmpty()) {
                runs.add(xs.toList() to ys.toList())
                xs = mutableListOf()
                ys = mutableListOf()
            }
        } else {
            xs.add(idx)
            ys.add(kg)
        }
    }
    if (xs.isNotEmpty()) runs.add(xs.toList() to ys.toList())
    return runs
}

@Composable
internal fun HomeScreen(
    onMenu: () -> Unit = {},
    onOpenMoney: () -> Unit = {},
    onOpenHealth: () -> Unit = {},
    onOpenTasks: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val toasts = remember(scope) { ToastCenter(scope) }

    var totalPaise by remember { mutableStateOf<Long?>(null) }
    var moneyOk by remember { mutableStateOf(false) }
    var spend by remember { mutableStateOf<List<Double>>(emptyList()) }
    var spendTruncated by remember { mutableStateOf(false) }
    var spendOk by remember { mutableStateOf(false) }
    var calIn by remember { mutableStateOf<Double?>(null) }
    var healthOk by remember { mutableStateOf(false) }
    var weightKg by remember { mutableStateOf<Double?>(null) }
    var weightRuns by remember { mutableStateOf<List<Pair<List<Int>, List<Double>>>>(emptyList()) }
    var weightsOk by remember { mutableStateOf(false) }
    var openTasks by remember { mutableStateOf<Int?>(null) }
    var openTruncated by remember { mutableStateOf(false) }
    var openOk by remember { mutableStateOf(false) }
    var completions by remember { mutableStateOf<List<Int>>(emptyList()) }
    var completionsTruncated by remember { mutableStateOf(false) }
    var completionsOk by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var loaded by remember { mutableStateOf(false) }
    // The day load() fetched for: charts pin their windows to this
    // snapshot instead of recomputing today at composition (a midnight
    // IST rollover between fetch and compose would otherwise shift the
    // axis off the data).
    var loadDay by remember { mutableStateOf<java.time.LocalDate?>(null) }

    fun fail(e: Throwable) {
        val fe = friendlyError(e.message ?: e.javaClass.simpleName)
        toasts.toast("${fe.title} — ${fe.nextStep}", ToastKind.Error)
    }

    fun load() {
        if (busy) return
        busy = true
        error = ""
        scope.launch {
            val today = java.time.LocalDate.now(IST)
            loadDay = today
            val start30 = today.minusDays((HOME_SPEND_DAYS - 1).toLong()).toString()
            val end = today.toString()
            val start7 = today.minusDays((HOME_COMPLETIONS_DAYS - 1).toLong()).toString()
            val money = MoneyApi(context)
            val health = HealthApi(context)
            val tasks = TasksApi(context)
            // One failure anywhere surfaces once; sections keep their last
            // good render on refresh failure (their ok flags only ever flip
            // true), so a stale section reads as stale behind the error
            // card, never as empty — first-load failures still show the
            // per-section miss.
            val errs = mutableListOf<String>()
            awaitAll(
                async {
                    money.balances().fold(
                        onSuccess = { totalPaise = it.second; moneyOk = true },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
                async {
                    money.transactions(start30, end, limit = 500).fold(
                        onSuccess = {
                            spend = spendPerDay(it.rows, HOME_SPEND_DAYS, today)
                            spendTruncated = it.truncated
                            spendOk = true
                        },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
                async {
                    health.dailySummary(end).fold(
                        onSuccess = {
                            calIn = it.calIn
                            weightKg = it.weightKg
                            healthOk = true
                        },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
                async {
                    health.listWeights(start30, end).fold(
                        onSuccess = {
                            weightRuns = weightRuns(it, HOME_WEIGHT_DAYS, today)
                            weightsOk = true
                        },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
                async {
                    // Windowed server-side (since) against the 90d mutation
                    // log: unlike the done list (3-day task TTL, due_date
                    // order), this actually covers the 7-day window. The
                    // bound is IST midnight — the same zone the buckets
                    // use — so day-1 early hours are inside the filter.
                    val since = today.minusDays((HOME_COMPLETIONS_DAYS - 1).toLong())
                        .atStartOfDay(IST).toInstant()
                        .toString()
                    tasks.mutations("complete", since, limit = 500).fold(
                        onSuccess = { (rows, truncated) ->
                            completions = completionsPerDay(rows.map { it.at }, HOME_COMPLETIONS_DAYS, today)
                            completionsTruncated = truncated
                            completionsOk = true
                        },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
                async {
                    tasks.list("open", limit = 500).fold(
                        onSuccess = {
                            openTasks = it.tasks.size
                            openTruncated = it.truncated
                            openOk = true
                        },
                        onFailure = { errs.add(it.message ?: it.javaClass.simpleName) },
                    )
                },
            )
            error = errs.firstOrNull() ?: ""
            loaded = true
            busy = false
        }
    }

    LaunchedEffect(Unit) { load() }

    Box(modifier = Modifier.fillMaxSize()) {
    MiuixScaffold(
        topBar = {
            SmallTopAppBar(
                title = "Home",
                navigationIcon = {
                    MiuixIconButton(onClick = onMenu) {
                        MiuixIcon(Icons.Filled.Menu, contentDescription = "Menu")
                    }
                },
                actions = {
                    MiuixIconButton(onClick = { load() }, enabled = !busy) {
                        MiuixIcon(Icons.Filled.Refresh, contentDescription = "Refresh")
                    }
                },
            )
        },
    ) { padding ->
        Column(
            modifier = Modifier.fillMaxSize().padding(padding)
                .verticalScroll(rememberScrollState()).padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (busy) LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
            if (error.isNotEmpty()) {
                ErrorCard(raw = error, onRetry = { load() })
            }
            // Money summary + 30-day spend. Totals and empty messages render
            // only when their own load succeeded — a failed section shows
            // its miss instead of a genuine-looking zero.
            HomeCard(title = "Money", onOpen = onOpenMoney, showOpen = loaded) {
                if (!moneyOk && !spendOk && loaded) {
                    SectionMiss()
                } else {
                    HomeLine(
                        label = "Total (active)",
                        value = totalPaise?.let { formatPaise(it) },
                    )
                    val spendTotal = spend.sum()
                    HomeLine(
                        label = "Spent (30d)",
                        value = if (spendOk) {
                            formatPaise(kotlin.math.round(spendTotal * 100).toLong()) +
                                (if (spendTruncated) "+" else "")
                        } else null,
                    )
                    if (spendTruncated && spendOk) {
                        SectionNote("Capped at 500 rows — total may undercount.")
                    }
                    if (spendOk) {
                        // Newest-first paging evicts the oldest days when
                        // truncated, so zero bars would assert knowledge
                        // the page does not have — the chart hides behind
                        // the undercount note instead.
                        if (spend.any { it > 0 } && !spendTruncated) {
                            SpendChart(spend)
                        } else if (!spendTruncated) {
                            EmptyChartLine("No spending in the last 30 days.")
                        } else {
                            SectionNote("Capped at 500 rows with days missing — chart hidden, total may undercount.")
                        }
                    }
                }
            }
            // Health summary + weight trend.
            HomeCard(title = "Health", onOpen = onOpenHealth, showOpen = loaded) {
                if (!healthOk && !weightsOk && loaded) {
                    SectionMiss()
                } else {
                    HomeLine(
                        label = "Today in",
                        value = calIn?.let { "${whole(it)} kcal" },
                    )
                    HomeLine(
                        label = "Weight",
                        value = weightKg?.let { "${"%.1f".format(java.util.Locale.US, it)} kg" },
                    )
                    if (weightsOk) {
                        val points = weightRuns.sumOf { it.second.size }
                        val start = loadDay?.minusDays((HOME_WEIGHT_DAYS - 1).toLong())
                        if (points >= 2 && start != null) {
                            WeightChart(weightRuns, start)
                        } else {
                            EmptyChartLine("Log weight a few days to see the trend.")
                        }
                    }
                }
            }
            // Tasks summary + 7-day completions.
            HomeCard(title = "Tasks", onOpen = onOpenTasks, showOpen = loaded) {
                if (!openOk && !completionsOk && loaded) {
                    SectionMiss()
                } else {
                    HomeLine(
                        label = "Open",
                        value = openTasks?.let { if (openTruncated) "$it+" else "$it" },
                    )
                    HomeLine(
                        label = "Done (7d)",
                        value = if (completionsOk) {
                            "${completions.sum()}" + (if (completionsTruncated) "+" else "")
                        } else null,
                    )
                    if (completionsTruncated && completionsOk) {
                        SectionNote("Capped at 500 rows — count may undercount.")
                    }
                    if (completionsOk) {
                        // Same eviction rule as spend: a truncated page may
                        // have dropped the oldest days, so no zero bars.
                        if (completions.any { it > 0 } && !completionsTruncated) {
                            CompletionsChart(completions.map { it.toDouble() })
                        } else if (!completionsTruncated) {
                            EmptyChartLine("No completions in the last 7 days.")
                        } else {
                            SectionNote("Capped at 500 rows with days missing — chart hidden, count may undercount.")
                        }
                    }
                }
            }
        }
        ToastHost(center = toasts, modifier = Modifier.fillMaxWidth())
    }
    }
}

/** Whole-unit display, rounding like the server instead of truncating. */
private fun whole(v: Double): Long = kotlin.math.round(v).toLong()

/** One Home section: title, optional rows, and a link into the section. */
@Composable
private fun HomeCard(
    title: String,
    onOpen: () -> Unit,
    showOpen: Boolean,
    content: @Composable ColumnScope.() -> Unit,
) {
    MiuixCard(modifier = Modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                MiuixText(
                    title,
                    style = MiuixTheme.textStyles.body1.copy(fontWeight = FontWeight.Bold),
                    modifier = Modifier.weight(1f),
                )
                if (showOpen) {
                    MiuixTextButton(text = "Open", onClick = onOpen)
                }
            }
            content()
        }
    }
}

/** One summary row; null reads as not-loaded, never zero. */
@Composable
private fun HomeLine(label: String, value: String?) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        MiuixText(
            label,
            style = MiuixTheme.textStyles.footnote1,
            color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
            modifier = Modifier.weight(1f),
        )
        MiuixText(value ?: "—", style = MiuixTheme.textStyles.body1)
    }
}

@Composable
private fun SectionMiss() {
    MiuixText(
        "Couldn't load this section.",
        style = MiuixTheme.textStyles.footnote2,
        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
    )
}

@Composable
private fun SectionNote(text: String) {
    MiuixText(
        text,
        style = MiuixTheme.textStyles.footnote2,
        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
    )
}

@Composable
private fun EmptyChartLine(text: String) {
    MiuixText(
        text,
        style = MiuixTheme.textStyles.footnote2,
        color = MiuixTheme.colorScheme.onSurfaceVariantSummary,
    )
}

@Composable
private fun SpendChart(values: List<Double>) {
    val producer = remember { CartesianChartModelProducer() }
    LaunchedEffect(values) {
        producer.runTransaction {
            columnSeries { series(values) }
        }
    }
    ScrollHintChart {
        CartesianChartHost(
            chart = rememberCartesianChart(rememberColumnCartesianLayer()),
            modelProducer = producer,
            scrollState = it,
            modifier = Modifier.fillMaxSize(),
        )
    }
}

/** #652: the column charts keep Vico's sideways-scrollable columns, so a
 * glance shows only a slice of the window with nothing saying it scrolls.
 * Edge fades over the card surface say more bars sit off-screen in each
 * direction. Both are gated on the chart's own scroll state (value and max
 * are snapshot state, so hints recompose on scroll and on layout): the
 * leading fade shows only past the start, the trailing one only before
 * the end, and neither shows when everything fits (wide viewport). The
 * chart lands on the newest bars: bare initialScroll cannot do it (the
 * producer is still empty on first layout, so End resolves to 0 and locks
 * — 2.5.2 applies initialScroll exactly once), so a one-shot effect drives
 * an explicit scroll to End once layout reports a real max. Overlays take
 * no input, so swipes still reach the chart. Fades to
 * the Miuix card container, matching HomeCard's default colors. */
@Composable
private fun ScrollHintChart(
    height: Dp = 160.dp,
    content: @Composable BoxScope.(VicoScrollState) -> Unit,
) {
    val scrollState = rememberVicoScrollState(initialScroll = Scroll.Absolute.End)
    // One-shot newest-first landing (see KDoc): re-fires only if the max
    // itself changes later, never on plain scrolls.
    var landedAtEnd by remember { mutableStateOf(false) }
    LaunchedEffect(scrollState.maxValue) {
        if (!landedAtEnd && scrollState.maxValue > 0f) {
            landedAtEnd = true
            scrollState.scroll(Scroll.Absolute.End)
        }
    }
    Box(modifier = Modifier.fillMaxWidth().height(height)) {
        content(scrollState)
        if (scrollState.value > 0f) {
            Box(
                modifier = Modifier
                    .align(Alignment.CenterStart)
                    .fillMaxHeight()
                    .width(28.dp)
                    .background(
                        Brush.horizontalGradient(
                            0f to MiuixTheme.colorScheme.surfaceContainer,
                            1f to Color.Transparent,
                        ),
                    ),
            )
        }
        if (scrollState.value < scrollState.maxValue) {
            Box(
                modifier = Modifier
                    .align(Alignment.CenterEnd)
                    .fillMaxHeight()
                    .width(28.dp)
                    .background(
                        Brush.horizontalGradient(
                            0f to Color.Transparent,
                            1f to MiuixTheme.colorScheme.surfaceContainer,
                        ),
                    ),
            )
        }
    }
}

/** Weight trend over the 30-day window: one line series per contiguous
 * run (gaps break the line) with x pinned to day offsets, plus a date
 * axis so spaced-apart points keep their true time spacing. Every entry
 * also gets a dot (#651: one-point runs draw no segments, so isolated
 * weigh-ins were invisible without markers). The window
 * start is passed in from the load snapshot — recomputing "today" here
 * would shift the axis off the data on a midnight rollover. */
@Composable
private fun WeightChart(
    runs: List<Pair<List<Int>, List<Double>>>,
    windowStart: java.time.LocalDate,
) {
    val producer = remember { CartesianChartModelProducer() }
    LaunchedEffect(runs) {
        producer.runTransaction {
            lineSeries {
                runs.forEach { (xs, ys) -> series(xs, ys) }
            }
        }
    }
    CartesianChartHost(
        chart = rememberCartesianChart(
            // #651: one-point runs draw no segments, so isolated weigh-ins
            // were invisible (Vico draws segments, not points, and no
            // markers were configured). Dots on every entry keep the
            // per-run gap breaks while making single-day runs visible.
            // Line + dots share the theme primary so the series stays one
            // color in light and dark mode.
            rememberLineCartesianLayer(
                lineProvider = LineCartesianLayer.LineProvider.series(
                    LineCartesianLayer.rememberLine(
                        fill = LineCartesianLayer.LineFill.single(
                            Fill(MaterialTheme.colorScheme.primary.toArgb()),
                        ),
                        pointProvider = LineCartesianLayer.PointProvider.single(
                            LineCartesianLayer.Point(
                                rememberShapeComponent(
                                    Fill(MaterialTheme.colorScheme.primary.toArgb()),
                                    // 2.5.2 core ships no oval (only
                                    // Shape.Rectangle), so the dot is a
                                    // bounds-fitted oval drawn by hand.
                                    Shape { _, path, left, top, right, bottom ->
                                        path.addOval(
                                            left,
                                            top,
                                            right,
                                            bottom,
                                            Path.Direction.CW,
                                        )
                                    },
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            bottomAxis = HorizontalAxis.rememberBottom(
                valueFormatter = CartesianValueFormatter { _, x, _ ->
                    // Round to the nearest day and leave out-of-range
                    // padding ticks blank instead of folding them onto
                    // an edge date they are not on.
                    val idx = kotlin.math.round(x).toInt()
                    if (idx !in 0 until HOME_WEIGHT_DAYS) {
                        ""
                    } else {
                        windowStart.plusDays(idx.toLong())
                            .format(java.time.format.DateTimeFormatter.ofPattern("d MMM", java.util.Locale.ENGLISH))
                    }
                },
            ),
        ),
        modelProducer = producer,
        modifier = Modifier.fillMaxWidth().height(160.dp),
    )
}

@Composable
private fun CompletionsChart(values: List<Double>) {
    val producer = remember { CartesianChartModelProducer() }
    LaunchedEffect(values) {
        producer.runTransaction {
            columnSeries { series(values) }
        }
    }
    ScrollHintChart(height = 120.dp) {
        CartesianChartHost(
            chart = rememberCartesianChart(rememberColumnCartesianLayer()),
            modelProducer = producer,
            scrollState = it,
            modifier = Modifier.fillMaxSize(),
        )
    }
}
