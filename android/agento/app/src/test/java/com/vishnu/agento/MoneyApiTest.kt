package com.vishnu.agento

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * Money read surface (#571).
 *
 * Row fields are lenient by contract — missing keys read blank/zero, corrupt
 * id-less rows are skipped. The envelopes are strict: `accounts` and
 * `transactions` are the only shapes that parse, and amounts stay int64
 * paise (no float crosses the wire).
 */
class MoneyApiTest {

    @Test
    fun `parseMoneyAccount reads full record`() {
        val a = parseMoneyAccount(
            JSONObject(
                """{"id":"abc","name":"Cash","archived":false,""" +
                    """"balance_paise":12345}""",
            ),
        )!!
        assertEquals("abc", a.id)
        assertEquals("Cash", a.name)
        assertEquals(false, a.archived)
        assertEquals(12345L, a.balancePaise)
    }

    @Test
    fun `parseMoneyAccount ignores a legacy type`() {
        // Accounts carry no type since #662; an old server still sends one and
        // it must not reappear anywhere in the model.
        val a = parseMoneyAccount(JSONObject("""{"id":"abc","name":"Cash","type":"bank"}"""))!!
        assertEquals("Cash", a.name)
    }

    @Test
    fun `parseMoneyAccount drops id-less rows and blanks`() {
        assertNull(parseMoneyAccount(JSONObject("""{"name":"Cash"}""")))
        val a = parseMoneyAccount(JSONObject("""{"id":"abc"}"""))!!
        assertEquals("", a.name)
        assertEquals(0L, a.balancePaise)
    }

    @Test
    fun `parseMoneyTransaction reads full record`() {
        val t = parseMoneyTransaction(
            JSONObject(
                """{"id":"r1","date":"2026-09-01","type":"expense",""" +
                    """"category":"groceries","account":"Cash",""" +
                    """"amount_paise":250050,"note":"lunch"}""",
            ),
        )!!
        assertEquals("r1", t.id)
        assertEquals("2026-09-01", t.date)
        assertEquals("groceries", t.category)
        assertEquals(250050L, t.amountPaise)
        assertEquals("lunch", t.note)
    }

    @Test
    fun `parseMoneyBalances reads envelope and total`() {
        val (accounts, total) = parseMoneyBalances(
            """{"ok":true,"total_paise":50000,"accounts":[""" +
                """{"id":"a","name":"Cash","balance_paise":20000},""" +
                """{"id":"b","name":"Bank","balance_paise":30000}]}""",
        )
        assertEquals(2, accounts.size)
        assertEquals(50000L, total)
        assertEquals(20000L, accounts[0].balancePaise)
    }

    @Test
    fun `parseMoneyBalances rejects missing envelope`() {
        try {
            parseMoneyBalances("""{"ok":true,"total_paise":0}""")
            assertTrue("missing accounts envelope was accepted", false)
        } catch (e: RuntimeException) {
            assertTrue(e.message!!.contains("money data"))
        }
    }

    @Test
    fun `formatPaise renders rupees with paise precision`() {
        // Display only — the ledger never sees this float.
        val s = formatPaise(250050L)
        assertTrue("got $s", s.contains("2,500.50"))
    }

    @Test
    fun `parseMoneyTransactions reads envelope with totals`() {
        val page = parseMoneyTransactions(
            """{"ok":true,"count":1,"total":250,"truncated":true,""" +
                """"transactions":[{"id":"r1","date":"2026-09-01","type":"expense",""" +
                """"category":"groceries","amount_paise":250050}]}""",
        )
        assertEquals(1, page.rows.size)
        assertEquals(250050L, page.rows[0].amountPaise)
        assertEquals(250L, page.total)
        assertEquals(true, page.truncated)
    }

    @Test
    fun `parseMoneyTransactions rejects missing footers`() {
        try {
            parseMoneyTransactions(
                """{"ok":true,"count":1,"transactions":[{"id":"r1"}]}""",
            )
            assertTrue("missing total/truncated was accepted", false)
        } catch (e: RuntimeException) {
            assertTrue(e.message!!.contains("money data"))
        }
    }

    @Test
    fun `parseMoneyBalances rejects missing total`() {
        try {
            parseMoneyBalances("""{"ok":true,"accounts":[{"id":"a"}]}""")
            assertTrue("missing total_paise was accepted", false)
        } catch (e: RuntimeException) {
            assertTrue(e.message!!.contains("money data"))
        }
    }

    @Test
    fun `parseMoneyBalances rejects wrong-typed total`() {
        // A numeric string coerces fine under optLong — strict means a real
        // JSON number, or the envelope reads as stale.
        try {
            parseMoneyBalances("""{"accounts":[],"total_paise":"50000"}""")
            assertTrue("string total_paise was accepted", false)
        } catch (e: RuntimeException) {
            assertTrue(e.message!!.contains("money data"))
        }
    }

    @Test
    fun `parseMoneyTransactions rejects wrong-typed footers`() {
        try {
            parseMoneyTransactions(
                """{"ok":true,"count":1,"transactions":[],"total":"5","truncated":"true"}""",
            )
            assertTrue("string total/truncated was accepted", false)
        } catch (e: RuntimeException) {
            assertTrue(e.message!!.contains("money data"))
        }
    }
}

/** Rupees input parsing for the log/edit form (#632 B1). */
class MoneyRupeesTest {

    @Test
    fun `parses plain and decimal rupees to paise`() {
        assertEquals(10000L, parseRupeesToPaise("100"))
        assertEquals(1050L, parseRupeesToPaise("10.50"))
        assertEquals(1L, parseRupeesToPaise("0.01"))
    }

    @Test
    fun `rejects blanks, non-numbers, fractional paise and non-positive`() {
        assertNull(parseRupeesToPaise(""))
        assertNull(parseRupeesToPaise("  "))
        assertNull(parseRupeesToPaise("abc"))
        assertNull(parseRupeesToPaise("10.555"))
        assertNull(parseRupeesToPaise("0"))
        assertNull(parseRupeesToPaise("-5"))
    }

    @Test
    fun `round-trips paise through the input format`() {
        assertEquals("100", paiseToRupeesInput(10000L))
        assertEquals("10.5", paiseToRupeesInput(1050L))
    }
}

/** Per-shape amount hints for the log/edit form (#634 review). */
class RupeesProblemTest {

    @Test
    fun `blank asks for an amount`() {
        assertEquals("Enter an amount.", rupeesProblem(""))
        assertEquals("Enter an amount.", rupeesProblem("   "))
    }

    @Test
    fun `non-numbers name the format`() {
        assertEquals("Enter a number like 250.00.", rupeesProblem("abc"))
    }

    @Test
    fun `fractional paise names precision, not positivity`() {
        assertEquals("At most 2 decimals — paise don't split.", rupeesProblem("10.555"))
    }

    @Test
    fun `zero and negatives name positivity`() {
        assertEquals("Enter an amount above ₹0.", rupeesProblem("0"))
        assertEquals("Enter an amount above ₹0.", rupeesProblem("-5"))
    }

    @Test
    fun `valid amounts report nothing`() {
        assertNull(rupeesProblem("100"))
        assertNull(rupeesProblem("10.50"))
    }
}

/** Opening-balance parsing for the manage-accounts sheet. */
class ParseOpeningTest {

    @Test
    fun `blank means zero`() {
        assertEquals(0L, parseOpeningToPaise(""))
        assertEquals(0L, parseOpeningToPaise("   "))
    }

    @Test
    fun `signed values parse`() {
        assertEquals(25000L, parseOpeningToPaise("250.00"))
        assertEquals(0L, parseOpeningToPaise("0"))
        assertEquals(-5000L, parseOpeningToPaise("-50"))
    }

    @Test
    fun `invalid shapes return null`() {
        assertNull(parseOpeningToPaise("abc"))
        assertNull(parseOpeningToPaise("10.555"))
    }
}

/** Category envelope parsing for the manage-categories sheet. */
class ParseMoneyCategoriesTest {

    @Test
    fun `parses list, skips blanks`() {
        val out = parseMoneyCategories("""{"ok":true,"categories":["groceries","","food"]}""")
        assertEquals(listOf("groceries", "food"), out)
    }

    @Test
    fun `missing envelope throws`() {
        try {
            parseMoneyCategories("""{"ok":true}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }
}

/** Delete-preview envelope parsing: fails closed, never reads as unused. */
class ParseMoneyCategoryRefsTest {

    @Test
    fun `parses counts`() {
        val r = parseMoneyCategoryRefs("""{"ok":true,"category":"groceries","transactions":3,"budgets":1}""")
        assertEquals("groceries", r.category)
        assertEquals(3L, r.transactions)
        assertEquals(1L, r.budgets)
    }

    @Test
    fun `list shape throws instead of reading as unused`() {
        try {
            parseMoneyCategoryRefs("""{"ok":true,"categories":["groceries"]}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `missing counts throw`() {
        try {
            parseMoneyCategoryRefs("""{"ok":true,"category":"groceries"}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `wrong-typed counts throw instead of reading as unused`() {
        try {
            parseMoneyCategoryRefs("""{"ok":true,"category":"groceries","transactions":"3","budgets":null}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }
}
/** Budget envelopes: strict shapes, fail-closed previews. */
class MoneyBudgetsTest {

    @Test
    fun `parses budget rows`() {
        val out = parseMoneyBudgets("""{"ok":true,"rows":[{"id":"abc","category":"food","month":"2026-11","monthly_limit_paise":50000}]}""")
        assertEquals(1, out.size)
        assertEquals("food", out[0].category)
        assertEquals("2026-11", out[0].month)
        assertEquals(50000L, out[0].limitPaise)
    }

    @Test
    fun `missing rows envelope throws`() {
        try {
            parseMoneyBudgets("""{"ok":true}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `preview parses fallback`() {
        val p = parseMoneyBudgetDeletePreview("""{"ok":true,"id":"abc","category":"food","month":"2026-11","monthly_limit_paise":50000,"falls_back_to_month":"2026-10","falls_back_to_limit_paise":40000,"unbudgeted":false}""")
        assertEquals("2026-10", p.fallsBackToMonth)
        assertEquals(40000L, p.fallsBackToLimitPaise)
    }

    @Test
    fun `preview rejects wrong-typed counts`() {
        try {
            parseMoneyBudgetDeletePreview("""{"ok":true,"category":"food","month":"2026-11","monthly_limit_paise":"50000","falls_back_to_limit_paise":0,"unbudgeted":false}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }

    @Test
    fun `month shape check`() {
        assertTrue(isValidBudgetMonth("2026-11"))
        assertTrue(!isValidBudgetMonth("2026-13"))
        assertTrue(!isValidBudgetMonth("26-11"))
        assertTrue(!isValidBudgetMonth(""))
    }

    @Test
    fun `corrupt budget row throws instead of rendering zero`() {
        try {
            parseMoneyBudgets("""{"ok":true,"rows":[{"id":"abc","category":"food","month":"2026-11"}]}""")
            fail("expected throw")
        } catch (_: RuntimeException) {
        }
    }
}