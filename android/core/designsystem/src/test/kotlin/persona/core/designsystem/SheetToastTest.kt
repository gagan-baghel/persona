package persona.core.designsystem

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.click
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ConnectionState

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class SheetToastTest {
    @get:Rule val rule = createComposeRule()
    private var undoCount = 0

    private fun show() = rule.setContent {
        val gate = remember { FeedbackGate({ ConnectionState.Online }, localize = { it.toString() }) }
        val window = rememberToastState()
        val hosts = remember(window) { SheetToastHosts(window) }
        var parent by remember { mutableStateOf(false) }
        var child by remember { mutableStateOf(false) }
        LaunchedEffect(gate) { gate.notices.collect(hosts::show) }
        PersonaTheme(reduceMotion = true) {
            CompositionLocalProvider(LocalSheetToastHosts provides hosts, LocalAppFeedback provides gate) {
                Box(Modifier.fillMaxSize()) {
                    Column {
                        JTextButton("Open model sheet", { parent = true })
                        JTextButton("Notify from window", { gate.notice("Window notice") })
                    }
                    JToastHost(window, Modifier.align(Alignment.TopCenter))
                }
                if (parent) {
                    JSheet(onDismiss = { parent = false }, modifier = Modifier.testTag("model-sheet"), title = "Model") {
                        val feedback = LocalAppFeedback.current
                        Spacer(Modifier.height(128.dp))
                        JTextButton("Save model", {
                            feedback?.notice("Model saved", FeedbackAction("Undo") { undoCount++ })
                        })
                        JTextButton("Notify from model", { feedback?.notice("Model notice") })
                        JTextButton("Open nested sheet", { child = true })
                        JTextButton("Close model sheet", { parent = false })
                        JTextButton("Save and close", {
                            feedback?.notice("Settings saved")
                            parent = false
                        })
                        if (child) {
                            JSheet(onDismiss = { child = false }, title = "Nested") {
                                Spacer(Modifier.height(128.dp))
                                JTextButton("Notify from nested", { feedback?.notice("Nested notice") })
                                JTextButton("Close nested sheet", { child = false })
                            }
                        }
                    }
                }
            }
        }
    }

    private fun inSheet(text: String) = rule.onNode(hasText(text) and hasAnyAncestor(isDialog()))

    @Test fun aSheetNoticeAppearsInItsWindowAndCanBeActedOnWithoutResizing() {
        show()
        rule.onNodeWithText("Open model sheet").performClick()
        val frame = rule.onNodeWithTag("model-sheet")
        val before = frame.getBoundsInRoot()
        rule.onNodeWithText("Save model").performClick()
        inSheet("Model saved").assertIsDisplayed()
        assertEquals(before, frame.getBoundsInRoot())
        assertTrue(inSheet("Model").getBoundsInRoot().bottom <= inSheet("Model saved").getBoundsInRoot().top)
        inSheet("Undo").performTouchInput { click() }
        assertEquals(1, undoCount)
    }

    @Test fun aNoticeFromAnActionThatClosesTheSheetAppearsInTheWindow() {
        show()
        rule.onNodeWithText("Open model sheet").performClick()
        rule.onNodeWithText("Save and close").performClick()
        rule.onNodeWithTag("model-sheet").assertDoesNotExist()
        rule.onNodeWithText("Settings saved").assertIsDisplayed()
    }

    @Test fun closingTheFrontSheetReturnsNoticesToThePreviousHost() {
        show()
        rule.onNodeWithText("Open model sheet").performClick()
        rule.onNodeWithText("Open nested sheet").performClick()
        rule.onNodeWithText("Notify from nested").performClick()
        inSheet("Nested notice").assertIsDisplayed()
        rule.onNodeWithText("Close nested sheet").performClick()
        inSheet("Nested notice").assertDoesNotExist()
        rule.onNodeWithText("Notify from model").performClick()
        inSheet("Model notice").assertIsDisplayed()
        rule.onNodeWithText("Close model sheet").performClick()
        rule.onNodeWithText("Notify from window").performClick()
        rule.onNodeWithText("Window notice").assertIsDisplayed()
        inSheet("Window notice").assertDoesNotExist()
    }
}
