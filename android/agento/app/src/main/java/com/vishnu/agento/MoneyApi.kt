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

/** One money account with its derived balance in paise (int64 — never a
 * float on the wire; formatting to rupees happens only for display). */
@Immutable
data class MoneyAccount(
    val id: String,
    val name: String,
    val type: String = "",
    val archived: Boolean = false,
    val balancePaise: Long = 0L,
)

/** One ledger row. `amountPaise` is signed by display convention only at
 * render time — storage carries the raw amount plus `type`. */
@Immutable
data class MoneyTransaction(
    val id: String,
    val date: String = "",
    val type: String = "",
    val category: String = "",
    val account: String = "",
    val sendingToAccount: String = "",
    val amountPaise: Long = 0L,
    val note: String = "",
)

internal fun parseMoneyAccount(o: JSONObject): MoneyAccount? {
    val id = optJsonStr(o, "id")
    if (id.isEmpty()) return null
    return MoneyAccount(
        id = id,
        name = optJsonStr(o, "name"),
        type = optJsonStr(o, "type"),
        archived = o.optBoolean("archived", false),
        balancePaise = o.optLong("balance_paise", 0L),
    )
}

internal fun parseMoneyTransaction(o: JSONObject): MoneyTransaction? {
    val id = optJsonStr(o, "id")
    if (id.isEmpty()) return null
    return MoneyTransaction(
        id = id,
        date = optJsonStr(o, "date"),
        type = optJsonStr(o, "type"),
        category = optJsonStr(o, "category"),
        account = optJsonStr(o, "account"),
        sendingToAccount = optJsonStr(o, "sending_to_account"),
        amountPaise = o.optLong("amount_paise", 0L),
        note = optJsonStr(o, "note"),
    )
}

/** Parses the balances envelope: the canonical `accounts` list plus
 * a numeric `total_paise`. Missing, null, or wrong-typed footers throw —
 * a stale/corrupt server must read as stale, never as a ₹0 broke account.
 * JSON numbers arrive as Integer/Long/Double, all of them `Number`;
 * anything else (including numeric strings) is rejected. */
internal fun parseMoneyBalances(body: String): Pair<List<MoneyAccount>, Long> {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val arr = root.optJSONArray("accounts")
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val totalRaw = root.opt("total_paise")
    if (totalRaw !is Number) throw RuntimeException(MONEY_SHAPE_ERROR)
    val out = mutableListOf<MoneyAccount>()
    for (i in 0 until arr.length()) {
        val o = arr.optJSONObject(i) ?: continue
        parseMoneyAccount(o)?.let { out.add(it) }
    }
    return out to totalRaw.toLong()
}

/** One page of ledger rows plus the window totals, so the UI can say
 * showing-N-of-M instead of reading as complete. */
data class MoneyPage(
    val rows: List<MoneyTransaction>,
    val total: Long = 0L,
    val truncated: Boolean = false,
)

/** Parses the transactions envelope: the canonical `transactions` list plus
 * numeric `total` and boolean `truncated` for the showing-N-of-total
 * indicator. Missing, null, or wrong-typed footers throw like a missing
 * envelope — defaulting `total` to the page size would read as complete
 * when older rows exist. */
internal fun parseMoneyTransactions(body: String): MoneyPage {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val arr = root.optJSONArray("transactions")
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val totalRaw = root.opt("total")
    val truncatedRaw = root.opt("truncated")
    if (totalRaw !is Number || truncatedRaw !is Boolean) {
        throw RuntimeException(MONEY_SHAPE_ERROR)
    }
    val out = mutableListOf<MoneyTransaction>()
    for (i in 0 until arr.length()) {
        val o = arr.optJSONObject(i) ?: continue
        parseMoneyTransaction(o)?.let { out.add(it) }
    }
    return MoneyPage(out, totalRaw.toLong(), truncatedRaw)
}

/** One message for a server that does not speak the money shape: names the
 * missing envelope and the fix, never a clean empty that reads as broke. */
internal const val MONEY_SHAPE_ERROR =
    "Unexpected response shape — the server sent no money data. Update the server."

/** A money id echoed back by a write (`{"ok":true,"id":...}`). */
internal fun parseMoneyId(body: String): String {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    return optJsonStr(root, "id").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) }
}

/** Parses the categories envelope (`{"ok":true,"categories":[...]}`). */
internal fun parseMoneyCategories(body: String): List<String> {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val arr = root.optJSONArray("categories")
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    return buildList {
        for (i in 0 until arr.length()) {
            arr.optString(i)?.takeIf { it.isNotEmpty() }?.let { add(it) }
        }
    }
}

/** Parses a category delete dry-run envelope (`{"ok":true,"category":…,
 * "transactions":N,"budgets":M}`). Fails closed: a response missing the
 * counts (e.g. the list shape) throws instead of reading as "unused". */
internal fun parseMoneyCategoryRefs(body: String): MoneyApi.CategoryRefs {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    // Wrong-typed counts (string/null) must throw like a missing envelope,
    // never parse as 0/0 "unused".
    val txRaw = root.opt("transactions")
    val budRaw = root.opt("budgets")
    if (txRaw !is Number || budRaw !is Number) {
        throw RuntimeException(MONEY_SHAPE_ERROR)
    }
    return MoneyApi.CategoryRefs(
        optJsonStr(root, "category").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) },
        txRaw.toLong(),
        budRaw.toLong(),
    )
}

/** One budget version: the monthly limit for a category in a YYYY-MM month. */
@Immutable
data class MoneyBudget(
    val id: String,
    val category: String,
    val month: String,
    val limitPaise: Long,
)

internal fun parseMoneyBudget(o: JSONObject): MoneyBudget {
    val id = optJsonStr(o, "id")
    val category = optJsonStr(o, "category")
    val month = optJsonStr(o, "month")
    val limitRaw = o.opt("monthly_limit_paise")
    // Fail closed like the other budget parser: a row missing its limit
    // (or carrying a wrong-typed one) must surface as a load failure with
    // a retry, never as a ₹0 row — zero and unbudgeted are different.
    if (id.isEmpty() || category.isEmpty() || month.isEmpty() || limitRaw !is Number) {
        throw RuntimeException(MONEY_SHAPE_ERROR)
    }
    return MoneyBudget(
        id = id,
        category = category,
        month = month,
        limitPaise = limitRaw.toLong(),
    )
}

/** Parses the budgets list envelope (`{"ok":true,"rows":[...]}`). A corrupt
 * row fails the whole list (surfaced with a retry) rather than rendering a
 * misleading ₹0 or filter-missing row. */
internal fun parseMoneyBudgets(body: String): List<MoneyBudget> {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val arr = root.optJSONArray("rows")
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    return buildList {
        for (i in 0 until arr.length()) {
            add(parseMoneyBudget(arr.optJSONObject(i) ?: throw RuntimeException(MONEY_SHAPE_ERROR)))
        }
    }
}

/** Parses a budget delete dry-run envelope. Fails closed: a response
 * missing the fallback description throws instead of reading as a plain
 * delete. */
internal fun parseMoneyBudgetDeletePreview(body: String): MoneyApi.BudgetDeletePreview {
    val root = runCatching { JSONObject(body) }.getOrNull()
        ?: throw RuntimeException(MONEY_SHAPE_ERROR)
    val unbudgeted = root.opt("unbudgeted")
    val limitRaw = root.opt("monthly_limit_paise")
    val fallRaw = root.opt("falls_back_to_limit_paise")
    if (unbudgeted !is Boolean || limitRaw !is Number || fallRaw !is Number) {
        throw RuntimeException(MONEY_SHAPE_ERROR)
    }
    return MoneyApi.BudgetDeletePreview(
        category = optJsonStr(root, "category").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) },
        month = optJsonStr(root, "month").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) },
        limitPaise = limitRaw.toLong(),
        unbudgeted = unbudgeted,
        fallsBackToMonth = optJsonStr(root, "falls_back_to_month").ifBlank { null },
        fallsBackToLimitPaise = fallRaw.toLong(),
    )
}

/** Formats int64 paise as Indian rupees for display only (₹1,234.56).
 * Ledger math stays in paise everywhere else. */
internal fun formatPaise(paise: Long): String =
    java.text.NumberFormat.getCurrencyInstance(java.util.Locale("en", "IN"))
        .format(paise / 100.0)

/** Parses a rupees string typed into a form into int64 paise. Rejects blanks,
 * non-numbers, more than 2 decimals (fractional paise), overflow and
 * anything not strictly positive — the server would 422 those anyway, but
 * the Save button stays disabled with the forms own hint instead. No float
 * anywhere: the decimal scale is checked first, then the point shifts.
 */
internal fun parseRupeesToPaise(raw: String): Long? {
    val t = raw.trim()
    if (t.isEmpty()) return null
    return try {
        val bd = java.math.BigDecimal(t)
        if (bd.scale() > 2) return null
        val paise = bd.movePointRight(2)
        if (paise > java.math.BigDecimal(Long.MAX_VALUE)) return null
        paise.toLong().takeIf { it > 0 }
    } catch (_: Exception) {
        null
    }
}

/** Names *why* an amount field is invalid, so the hint can tell "too
 * precise" apart from "not a number" and "not positive" instead of blaming
 * the amount for every shape. Null means the value parses. */
internal fun rupeesProblem(raw: String): String? {
    val t = raw.trim()
    if (t.isEmpty()) return "Enter an amount."
    val bd = try {
        java.math.BigDecimal(t)
    } catch (_: Exception) {
        return "Enter a number like 250.00."
    }
    if (bd.scale() > 2) return "At most 2 decimals — paise don't split."
    val paise = try {
        bd.movePointRight(2)
    } catch (_: ArithmeticException) {
        return "That amount is too large."
    }
    if (paise > java.math.BigDecimal(Long.MAX_VALUE)) return "That amount is too large."
    if (paise <= java.math.BigDecimal.ZERO) return "Enter an amount above ₹0."
    return null
}

/** Paise back to a rupees string for prefilling the amount field. */
internal fun paiseToRupeesInput(paise: Long): String =
    java.math.BigDecimal(paise).movePointLeft(2).stripTrailingZeros().toPlainString()

/**
 * Money client over health-api (`/api/money`, same bearer auth as the other
 * health-api clients). Reads (balances, paged transactions, accounts,
 * categories) plus the write verbs the app's Money section needs
 * (log/edit/delete, idempotent on retry) — the same contract the agent's
 * miser-money tools speak.
 */
class MoneyApi(context: Context) {

    private val appCtx = context.applicationContext
    private val prefs = appCtx.getSharedPreferences(AgentoApp.PREFS_NAME, Context.MODE_PRIVATE)
    private val http = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(30, TimeUnit.SECONDS)
        .build()

    companion object {
        /** Path encoding (`+` is a space in form encoding, not in a path). */
        internal fun encode(v: String): String =
            java.net.URLEncoder.encode(v, Charsets.UTF_8.name()).replace("+", "%20")
    }

    private fun base(): String = ServerEndpoint.base(prefs)

    private fun password(): String = ServerEndpoint.password(prefs)

    private fun call(url: String): Result<String> {
        val base = base()
        if (base.isEmpty()) {
            return Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
        }
        return runCatching {
            val request = Request.Builder()
                .url(base + url)
                .header("Authorization", "Bearer ${password()}")
                .get()
                .build()
            http.newCall(request).execute().use { response ->
                textOrThrow(response)
            }
        }
    }

    /** Same as [call] but with a JSON body for the write verbs (POST/PATCH/
     * DELETE). The server answers `{"detail": ...}` on 4xx, so the thrown
     * message carries that detail (truncated) instead of the raw envelope —
     * the app's friendlyError() already knows how to headline HTTP codes. */
    private fun callJson(method: String, url: String, body: JSONObject?): Result<String> {
        val base = base()
        if (base.isEmpty()) {
            return Result.failure(IllegalStateException(ServerEndpoint.UNCONFIGURED))
        }
        return runCatching {
            val request = Request.Builder()
                .url(base + url)
                .header("Authorization", "Bearer ${password()}")
                .method(
                    method,
                    (body ?: JSONObject()).toString()
                        .toRequestBody("application/json; charset=utf-8".toMediaType()),
                )
                .build()
            http.newCall(request).execute().use { response ->
                textOrThrow(response)
            }
        }
    }

    private fun textOrThrow(response: okhttp3.Response): String {
        val text = response.body?.string() ?: ""
        if (!response.isSuccessful) {
            val detail = runCatching { JSONObject(text).optString("detail", "") }.getOrElse { "" }
            val msg = if (detail.isNotBlank()) detail else text
            throw RuntimeException("HTTP ${response.code}: ${msg.take(200)}")
        }
        return text
    }

    /** Current per-account balances plus the active total, both in paise. */
    suspend fun balances(): Result<Pair<List<MoneyAccount>, Long>> =
        withContext(Dispatchers.IO) {
            call("/api/money/balances").mapCatching { parseMoneyBalances(it) }
        }

    /** One page of the ledger, newest first. The server pages from the
     * newest end on `order=desc`, so the first page is the recent rows —
     * with `total`/`truncated` saying whether older rows remain. */
    suspend fun transactions(
        start: String,
        end: String,
        account: String? = null,
        limit: Int = 100,
        offset: Int = 0,
    ): Result<MoneyPage> =
        withContext(Dispatchers.IO) {
            val url = buildString {
                append("/api/money/transactions?start=${encode(start)}&end=${encode(end)}")
                append("&limit=$limit&offset=$offset&order=desc")
                if (!account.isNullOrBlank()) append("&account=${encode(account)}")
            }
            call(url).mapCatching { parseMoneyTransactions(it) }
        }

    /** Logs one income, expense or transfer row. `date` defaults to today
     * (IST) server-side when blank. The idempotency key is the caller's:
     * pass one per log sheet (stable across that sheet's retries) so an
     * ambiguous failure followed by another Save replays as a no-op instead
     * of a second row. Returns the stored row id. */
    suspend fun logTransaction(
        date: String,
        amountPaise: Long,
        type: String,
        category: String,
        account: String,
        sendingTo: String? = null,
        note: String = "",
        idempotencyKey: String,
    ): Result<String> = withContext(Dispatchers.IO) {
        val body = JSONObject()
            .put("date", date)
            .put("amount_paise", amountPaise)
            .put("type", type)
            .put("category", category)
            .put("account", account)
            .put("idempotency_key", idempotencyKey)
        if (!sendingTo.isNullOrBlank()) body.put("sending_to", sendingTo)
        if (note.isNotBlank()) body.put("note", note)
        callJson("POST", "/api/money/transactions", body).mapCatching { parseMoneyId(it) }
    }

    /** Edits one transaction by id; null/absent fields are left alone and
     * blank values are passed through (the server treats whitespace-only
     * as no-change, except a note which clears). Returns true when the
     * row actually changed. */
    suspend fun editTransaction(
        id: String,
        amountPaise: Long? = null,
        type: String? = null,
        category: String? = null,
        account: String? = null,
        sendingTo: String? = null,
        date: String? = null,
        note: String? = null,
    ): Result<Boolean> = withContext(Dispatchers.IO) {
        val body = JSONObject()
        if (amountPaise != null) body.put("amount_paise", amountPaise)
        if (type != null) body.put("type", type)
        if (category != null) body.put("category", category)
        if (account != null) body.put("account", account)
        if (sendingTo != null) body.put("sending_to", sendingTo)
        if (date != null) body.put("date", date)
        if (note != null) body.put("note", note)
        callJson("PATCH", "/api/money/transactions/${encode(id)}", body).mapCatching {
            runCatching { JSONObject(it).optBoolean("changed", false) }.getOrDefault(false)
        }
    }

    /** Soft-deletes one transaction by id (dry_run=false: the app confirms
     * first, so it always deletes for real). Returns the deleted count. */
    suspend fun deleteTransaction(id: String): Result<Int> = withContext(Dispatchers.IO) {
        callJson("DELETE", "/api/money/transactions/${encode(id)}?dry_run=false", null)
            .mapCatching {
                runCatching { JSONObject(it).optInt("deleted", 0) }.getOrDefault(0)
            }
    }

    /** All accounts including archived ones (the picker filters archived
     * itself; the manage UI in phase B needs them). */
    suspend fun listAccounts(): Result<List<MoneyAccount>> = withContext(Dispatchers.IO) {
        call("/api/money/accounts?include_archived=true").mapCatching { body ->
            val root = runCatching { JSONObject(body) }.getOrNull()
                ?: throw RuntimeException(MONEY_SHAPE_ERROR)
            val arr = root.optJSONArray("accounts")
                ?: throw RuntimeException(MONEY_SHAPE_ERROR)
            buildList {
                for (i in 0 until arr.length()) {
                    arr.optJSONObject(i)?.let { parseMoneyAccount(it)?.let { a -> add(a) } }
                }
            }
        }
    }

    /** The user-managed category set (sorted, `other` included). */
    suspend fun listCategories(): Result<List<String>> = withContext(Dispatchers.IO) {
        call("/api/money/categories").mapCatching { parseMoneyCategories(it) }
    }

    /** Creates one account. Type is cash|bank|card|wallet|other (blank
     * defaults server-side); opening seed is int64 paise and may be
     * negative. Returns the new row id. */
    suspend fun createAccount(
        name: String,
        type: String,
        openingPaise: Long = 0L,
    ): Result<String> = withContext(Dispatchers.IO) {
        val body = JSONObject()
            .put("name", name)
            .put("type", type)
            .put("balance_paise", openingPaise)
        callJson("POST", "/api/money/accounts", body).mapCatching { text ->
            val root = runCatching { JSONObject(text) }.getOrNull()
                ?: throw RuntimeException(MONEY_SHAPE_ERROR)
            val acct = root.optJSONObject("account")
                ?: throw RuntimeException(MONEY_SHAPE_ERROR)
            optJsonStr(acct, "id").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) }
        }
    }

    /** Renames/retypes/reseeds one account by id. Null fields are left
     * alone; at least one must be non-null or the server 422s. */
    suspend fun editAccount(
        id: String,
        newName: String? = null,
        type: String? = null,
        openingPaise: Long? = null,
    ): Result<Unit> = withContext(Dispatchers.IO) {
        val body = JSONObject()
        if (newName != null) body.put("new_name", newName)
        if (type != null) body.put("type", type)
        if (openingPaise != null) body.put("opening_balance_paise", openingPaise)
        callJson("PATCH", "/api/money/accounts/${encode(id)}", body).map { }
    }

    /** Archives one account by id (rows stay, new writes to it 422). */
    suspend fun archiveAccount(id: String): Result<Unit> = withContext(Dispatchers.IO) {
        callJson("POST", "/api/money/accounts/${encode(id)}/archive", null).map { }
    }

    /** Unarchives one account by id. */
    suspend fun unarchiveAccount(id: String): Result<Unit> = withContext(Dispatchers.IO) {
        callJson("POST", "/api/money/accounts/${encode(id)}/unarchive", null).map { }
    }

    /** Creates one category (trimmed, lowercased server-side). Returns it. */
    suspend fun createCategory(name: String): Result<String> = withContext(Dispatchers.IO) {
        callJson("POST", "/api/money/categories", JSONObject().put("name", name))
            .mapCatching { text ->
                val root = runCatching { JSONObject(text) }.getOrNull()
                    ?: throw RuntimeException(MONEY_SHAPE_ERROR)
                optJsonStr(root, "category").ifEmpty { throw RuntimeException(MONEY_SHAPE_ERROR) }
            }
    }

    /** Renames a category everywhere (transactions + budgets). */
    suspend fun renameCategory(name: String, newName: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            callJson(
                "PATCH", "/api/money/categories",
                JSONObject().put("name", name).put("new_name", newName),
            ).map { }
        }

    /** Dry-run delete preview: reference counts, deletes nothing. DELETE
     * with `dry_run` defaulting to true (omitted) — a GET on this path
     * would hit the list endpoint and parse as zero references. Fails
     * closed: a response missing the counts throws instead of reading as
     * "unused". */
    data class CategoryRefs(val category: String, val transactions: Long, val budgets: Long)

    suspend fun deleteCategoryPreview(name: String, reassignTo: String? = null): Result<CategoryRefs> =
        withContext(Dispatchers.IO) {
            val url = buildString {
                append("/api/money/categories?name=${encode(name)}")
                if (!reassignTo.isNullOrBlank()) append("&reassign_to=${encode(reassignTo)}")
            }
            callJson("DELETE", url, null).mapCatching { parseMoneyCategoryRefs(it) }
        }

    /** Live-deletes a category. With references present, `reassignTo` must
     * name another existing category; `other` cannot be deleted. */
    suspend fun deleteCategory(name: String, reassignTo: String? = null): Result<Unit> =
        withContext(Dispatchers.IO) {
            val url = buildString {
                append("/api/money/categories?name=${encode(name)}&dry_run=false")
                if (!reassignTo.isNullOrBlank()) append("&reassign_to=${encode(reassignTo)}")
            }
            callJson("DELETE", url, null).map { }
        }

    /** All budget versions (newest versions per category+month; the sheet
     * filters by month client-side). */
    suspend fun listBudgets(): Result<List<MoneyBudget>> = withContext(Dispatchers.IO) {
        call("/api/money/budgets").mapCatching { parseMoneyBudgets(it) }
    }

    /** Files one (category, month) budget version with an integer-paise
     * monthly limit. Month is YYYY-MM. Returns the new row id. */
    suspend fun createBudget(category: String, month: String, limitPaise: Long): Result<String> =
        withContext(Dispatchers.IO) {
            callJson(
                "POST", "/api/money/budgets",
                JSONObject().put("category", category).put("month", month)
                    .put("monthly_limit_paise", limitPaise),
            ).mapCatching { parseMoneyId(it) }
        }

    /** Replaces one budget version's monthly limit. */
    suspend fun updateBudget(id: String, limitPaise: Long): Result<Unit> =
        withContext(Dispatchers.IO) {
            callJson(
                "PATCH", "/api/money/budgets/${encode(id)}",
                JSONObject().put("monthly_limit_paise", limitPaise),
            ).map { }
        }

    /** Live-deletes a budget by id. The dry-run preview reports what
     * governs the month after removal (an earlier version or unbudgeted)
     * and deletes nothing. */
    data class BudgetDeletePreview(
        val category: String,
        val month: String,
        val limitPaise: Long,
        val unbudgeted: Boolean,
        val fallsBackToMonth: String?,
        val fallsBackToLimitPaise: Long,
    )

    suspend fun deleteBudgetPreview(id: String): Result<BudgetDeletePreview> =
        withContext(Dispatchers.IO) {
            // No dry_run param: the server defaults to true (preview).
            callJson("DELETE", "/api/money/budgets/${encode(id)}", null)
                .mapCatching { parseMoneyBudgetDeletePreview(it) }
        }

    /** Live-deletes one budget version by id. */
    suspend fun deleteBudget(id: String): Result<Unit> = withContext(Dispatchers.IO) {
        callJson("DELETE", "/api/money/budgets/${encode(id)}?dry_run=false", null).map { }
    }
}
