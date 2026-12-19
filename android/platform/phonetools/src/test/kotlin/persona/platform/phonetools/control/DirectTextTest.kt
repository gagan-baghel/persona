package persona.platform.phonetools.control

import android.text.InputType
import android.view.inputmethod.EditorInfo
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DirectTextTest {
    private val normal = InputType.TYPE_CLASS_TEXT
    private val search = EditorInfo.IME_ACTION_SEARCH
    private val query = "示例 A🔎" // i18n-ignore: synthetic Unicode test

    @Test
    fun requiresPositiveEvidenceOfOrdinarySearch() {
        assertTrue(safeSearchEditor(normal, search, "Search", query))
        assertTrue(safeSearchEditor(normal or InputType.TYPE_TEXT_FLAG_AUTO_CORRECT, search, "搜索", query)) // i18n-ignore: test
        assertFalse(safeSearchEditor(normal, search, "", query))
        assertFalse(safeSearchEditor(normal, EditorInfo.IME_ACTION_SEND, "Search", query))
        assertFalse(safeSearchEditor(normal, search or EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING, "Search", query))
        for (type in listOf(InputType.TYPE_NULL, InputType.TYPE_CLASS_PHONE, InputType.TYPE_CLASS_NUMBER,
            normal or InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS)) {
            assertFalse(safeSearchEditor(type, search, "Search", query))
        }
        for (value in listOf("", " ", "123456", "１２３４", "12-34-56", "line\nfeed", "a".repeat(1025))) {
            assertFalse(safeSearchEditor(normal, search, "Search", value))
        }
    }

    @Test
    fun passwordsAndOtpMarkersFailEvenWithSearchAction() {
        for (type in listOf(
            normal or InputType.TYPE_TEXT_VARIATION_PASSWORD,
            normal or InputType.TYPE_TEXT_VARIATION_WEB_PASSWORD,
            normal or InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD,
            InputType.TYPE_CLASS_NUMBER or InputType.TYPE_NUMBER_VARIATION_PASSWORD,
        )) {
            assertFalse(safeTextTarget(type, "Search"))
            assertFalse(safeSearchEditor(type, search, "Search", query))
        }
        for (label in listOf("OTP", "enter PIN", "one-time", "verification code", "pwd", "验证码", "密码")) { // i18n-ignore: test
            assertFalse(safeTextTarget(normal, label))
            assertFalse(safeSearchEditor(normal, search, "search $label", query))
        }
    }

    @Test
    fun changedOrMissingEditorFailsEvenWithinSamePackage() {
        val token = Any()
        val observation = TextObservation("snap", "example.app", 3, 4, token, 100)
        assertTrue(observation.fresh(101))
        assertFalse(observation.fresh(60_101))
        assertFalse(observation.fresh(99))
        assertTrue(observation.sameEditor(token))
        assertFalse(observation.sameEditor(Any()))
        assertFalse(observation.sameEditor(null))
        assertFalse(TextObservation("snap", "example.app", 3, 4, null, 100).sameEditor(null))
    }

    @Test
    fun commitsWholeStringOnceAndChecksReadback() = runTest {
        var field = ""
        var writes = 0
        assertTrue(commitOnce(query, { it == field }) {
            writes++
            field = it
            true
        })
        assertEquals(1, writes)
        assertEquals(query, field)
        assertFalse(commitOnce(query, { it == field }) { error("must not overwrite") })
    }

    @Test
    fun noRetryAfterRefusalOrUnacknowledgedDispatch() = runTest {
        for (dispatched in listOf(false, true)) {
            var attempts = 0
            assertFalse(commitOnce(query, { it.isEmpty() }) {
                attempts++
                dispatched
            })
            assertEquals(1, attempts)
        }
        assertFalse(commitOnce(query, { false }) { error("unknown contents") })
    }
}
