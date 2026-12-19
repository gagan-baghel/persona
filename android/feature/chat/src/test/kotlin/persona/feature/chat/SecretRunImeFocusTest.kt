package persona.feature.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performImeAction
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.requestFocus
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionField
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi", application = QuestionTestApplication::class)
class SecretRunImeFocusTest {
    @get:Rule val rule = createComposeRule()

    private val secretRun = Interaction(
        id = "ix_secret_ime",
        machineId = "hub",
        sessionId = "chat",
        sessionTitle = "Persona",
        kind = "permission",
        toolName = "secret_run",
        summary = "Mac mini\nRun privileged helper\n$ sudo -S -k -p '' echo ok",
        toolInput = buildJsonObject {
            put("machine", "macmini")
            put("machine_name", "Mac mini")
            put("purpose", "Run privileged helper")
            put("commands", JsonArray(listOf(JsonPrimitive("sudo -S -k -p '' echo ok"))))
            put("delivery", "stdin")
        },
        fields = listOf(InteractionField(key = "password", label = "Password", secret = true)),
    )

    private fun field() = rule.onNode(hasSetTextAction())
    private fun editableText() = field().fetchSemanticsNode().config[SemanticsProperties.EditableText].text
    private fun typedLength() = editableText().length
    private fun visibleFieldHeightPx() = field().fetchSemanticsNode().boundsInRoot.height

    @Test fun toDecidePanelKeepsSecretRunFieldFocusedAndTypedWhenHeightDropsBelow150dp() {
        var height by mutableStateOf(400.dp)
        val sent = mutableListOf<Resolution>()
        val card = ToDecideCard(secretRun, task = false)
        val ids = listOf(card.id, "ix_other")
        val state = ToDecideState(current = card.id)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ToDecidePanel(
                    card = card, ids = ids, index = 0, state = state, height = height,
                    machine = null, busy = false, uncertain = false, linkVisible = false,
                    blocked = null, onViewSource = null, onAnswer = { sent += it },
                )
            }
        }
        field().requestFocus()
        field().performTextInput("hunter2")
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())

        height = 180.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        assertTrue("Expected visible password field at 180dp, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)

        height = 120.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        assertTrue("Expected visible password field at 120dp, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)

        height = 400.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        rule.onNodeWithText("Run").performClick()
        assertEquals(listOf(Resolution(allow = true, values = mapOf("password" to "hunter2"))), sent)
    }

    @Test fun toDecidePanelPreservesSecretRunPasswordWhenImeDoneClearsFocusBeforeHeightRestores() {
        var height by mutableStateOf(400.dp)
        val sent = mutableListOf<Resolution>()
        val card = ToDecideCard(secretRun, task = false)
        val ids = listOf(card.id)
        val state = ToDecideState(current = card.id)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ToDecidePanel(
                    card = card, ids = ids, index = 0, state = state, height = height,
                    machine = null, busy = false, uncertain = false, linkVisible = false,
                    blocked = null, onViewSource = null, onAnswer = { sent += it },
                )
            }
        }
        field().requestFocus()
        field().performTextInput("hunter2")
        height = 120.dp
        rule.waitForIdle()
        // Keyboard Done clears focus before the IME dismiss animation restores the panel height.
        field().performImeAction()
        rule.waitForIdle()
        assertEquals(7, typedLength())

        height = 400.dp
        rule.waitForIdle()
        assertEquals(7, typedLength())
        rule.onNodeWithText("Run").performClick()
        assertEquals(listOf(Resolution(allow = true, values = mapOf("password" to "hunter2"))), sent)
    }

    @Test fun toDecidePanelKeepsFocusedQuestionOtherInputMountedBelow150dpWhileUnfocusedYields() {
        val question = Interaction(
            id = "ix_q_other",
            machineId = "hub",
            sessionId = "chat",
            kind = "question",
            questions = listOf(Question(
                question = "Which target should run?",
                options = listOf(QuestionOption("Staging"), QuestionOption("Production")),
            )),
        )
        var height by mutableStateOf(120.dp)
        val card = ToDecideCard(question, task = false)
        val ids = listOf(card.id, "ix_next")
        val state = ToDecideState(current = card.id)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                ToDecidePanel(
                    card = card, ids = ids, index = 0, state = state, height = height,
                    machine = null, busy = false, uncertain = false, linkVisible = false,
                    blocked = null, onViewSource = null, onAnswer = {},
                )
            }
        }
        // Unfocused multiple-choice question still yields to the compact Open full page strip below 150dp.
        rule.onNodeWithText("Open full page").assertIsDisplayed()
        rule.onNodeWithTag("to-decide-panel").assertDoesNotExist()

        height = 400.dp
        rule.waitForIdle()
        rule.onNodeWithText("Other answer…").performClick()
        rule.waitForIdle()
        field().requestFocus()
        field().performTextInput("Canary")
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals("Canary", editableText())

        height = 120.dp
        rule.waitForIdle()
        rule.onNodeWithTag("to-decide-panel").assertExists()
        field().assertIsFocused()
        assertEquals("Canary", editableText())
        assertTrue("Expected visible other-answer field at 120dp, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)
    }

    @Test fun interactionPanelKeepsSecretRunFieldFocusedAndTypedWhenKeyboardShrinksHeight() {
        var height by mutableStateOf(400.dp)
        var keyboard by mutableStateOf(false)
        val sent = mutableListOf<Resolution>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(secretRun), machine = null, maxHeight = height,
                    busyId = null, uncertainIds = emptySet(),
                    onResolve = { _, resolution -> sent += resolution },
                    onTerminal = null, onOverlay = {}, keyboard = keyboard,
                )
            }
        }
        field().requestFocus()
        field().performTextInput("hunter2")
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())

        keyboard = true
        height = 180.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        assertTrue("Expected visible password field at 180dp, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)

        height = 120.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        assertTrue("Expected visible password field at 120dp, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)

        keyboard = false
        height = 400.dp
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())
        rule.onNodeWithText("Run").performClick()
        assertEquals(listOf(Resolution(allow = true, values = mapOf("password" to "hunter2"))), sent)
    }

    @Test fun interactionPanelFullPageSheetKeepsSecretRunFieldFocusedAndTypedWhenKeyboardShrinksHeight() {
        var height by mutableStateOf(400.dp)
        var keyboard by mutableStateOf(false)
        val sent = mutableListOf<Resolution>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(secretRun), machine = null, maxHeight = height,
                    busyId = null, uncertainIds = emptySet(),
                    onResolve = { _, resolution -> sent += resolution },
                    onTerminal = null, onOverlay = {}, keyboard = keyboard,
                )
            }
        }
        rule.onNodeWithContentDescription("Open full page").performClick()
        rule.waitForIdle()
        // Only the sheet's copy of the form is mounted while the full page is open.
        rule.onNode(hasSetTextAction() and hasAnyAncestor(isDialog())).assertExists()
        field().requestFocus()
        field().performTextInput("hunter2")
        rule.waitForIdle()
        field().assertIsFocused()
        assertEquals(7, typedLength())

        // The keyboard rises and falls behind the sheet: the dock below resizes, the sheet's field keeps focus and text.
        for (step in listOf(true to 180.dp, true to 120.dp, false to 400.dp)) {
            keyboard = step.first
            height = step.second
            rule.waitForIdle()
            field().assertIsFocused()
            assertEquals(7, typedLength())
            assertTrue("Expected visible password field in the sheet, got ${visibleFieldHeightPx()}px", visibleFieldHeightPx() > 0f)
        }
        rule.onNode(hasAnyAncestor(isDialog()) and androidx.compose.ui.test.hasText("Run")).performClick()
        assertEquals(listOf(Resolution(allow = true, values = mapOf("password" to "hunter2"))), sent)
    }
}
