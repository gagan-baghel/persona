package persona.android.quota

import android.app.Application
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.RuleChain
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.android.ui.ComponentActivityHostRule
import persona.core.designsystem.PersonaTheme

@RunWith(RobolectricTestRunner::class)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w411dp-h915dp-xhdpi")
class QuotaEditorTest {
    private val rule = createComposeRule()
    @get:Rule val host = RuleChain.outerRule(ComponentActivityHostRule()).around(rule)
    private val now = Instant.now()
    private val state = demoSnapshot(now).display(now.epochSecond, false, true)
    private var saved: Set<String>? = null
    private var cancelled = false

    private fun open(initial: Set<String> = emptySet()) {
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                QuotaEditor(state, initial, { cancelled = true }, {}) { saved = it }
            }
        }
    }

    @Test fun manualNeedsAChoiceAndSavesOnlyCheckedItems() {
        open()
        rule.onNodeWithText("Save").assertIsEnabled()
        rule.onNodeWithText("Choose").performClick()
        rule.onNodeWithText("Save").assertIsNotEnabled()
        rule.onNodeWithText("Claude · 5h").performClick()
        rule.onNodeWithText("Claude · 7d").performClick()
        rule.onNodeWithText("Claude · 5h").performClick()
        rule.onNodeWithText("Save").performClick()
        assertEquals(setOf(state.rows.single { it.provider == "Claude" && it.label == "7d" }.identity), saved)
    }

    @Test fun automaticClearsTheFilter() {
        open(setOf(state.rows.first().identity))
        rule.onNodeWithText("Automatic").performClick()
        rule.onNodeWithText("Save").performClick()
        assertEquals(emptySet<String>(), saved)
    }

    @Test fun cancellingDiscardsChanges() {
        open()
        rule.onNodeWithText("Codex · 5h").performClick()
        rule.onNodeWithText("Cancel").performClick()
        assertTrue(cancelled)
        assertNull(saved)
    }

    @Test fun refreshNoticeFollowsTheCurrentSelectionWithoutHidingOtherChoices() {
        val at = now.epochSecond
        val before = QuotaSnapshot()
            .update("one/usage", at, mapOf("plan" to listOf(QuotaRow("Online", "5h", 50, null, identity = "a"))))
            .update("two/usage", at, mapOf("plan" to listOf(QuotaRow("Backup", "5h", 20, null, identity = "b"))))
        val display = mutableStateOf(before.display(at, true, false))
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                QuotaEditor(display.value, emptySet(), {}, {
                    display.value = before.update("two/usage", at + 10, emptyMap(), failed = true)
                        .display(at + 10, true, false)
                }) {}
            }
        }
        rule.onNodeWithText("Refresh limits").performClick()
        rule.onNodeWithText("Update failed").assertDoesNotExist()
        rule.onNodeWithText("Backup · 5h").performClick()
        rule.onNodeWithText("Update failed").assertExists()
        rule.onNodeWithText("Online · 5h").performClick()
        rule.onNodeWithText("Backup · 5h").performClick()
        rule.onNodeWithText("Update failed").assertDoesNotExist()
    }
}
