package persona.feature.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.ComposerStarterAction

/** Verifies module-contributed trailing actions in [ChatComposer] (#31272). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ComposerTrailingActionTest {
    @get:Rule val rule = createComposeRule()

    @Test fun primaryTrailingActionShowsWhenEmptyAndHidesWhenDisabledOrSendingOrAbsent() {
        val state = ChatComposerState()
        var clicks = 0
        var enabled by mutableStateOf(true)
        var sending by mutableStateOf(false)
        var action by mutableStateOf<ComposerStarterAction?>(
            ComposerStarterAction(
                id = "voice.starter.call",
                label = "Call Persona",
                icon = PersonaIcons.voiceChannel,
                onClick = { clicks++ },
                testTag = "composer-voice-call",
                primary = true,
            ),
        )

        rule.setContent {
            PersonaTheme {
                ChatComposer(
                    session = SessionKey("m", "s"),
                    state = state,
                    working = false,
                    sending = sending,
                    canClear = false,
                    service = null,
                    onSend = {},
                    onCommand = {},
                    onNotice = {},
                    enabled = enabled,
                    assistantChat = true,
                    dictate = null,
                    trailingAction = action,
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed().performClick()
        assertEquals(1, clicks)

        // Typing keeps the action accessible as a secondary icon beside Send.
        state.value = TextFieldValue("Hello Persona")
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertIsDisplayed().performClick()
        assertEquals(2, clicks)

        // Sending or disabling hides the action.
        sending = true
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertDoesNotExist()

        sending = false
        enabled = false
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertDoesNotExist()

        // Removing the module action leaves the composer unchanged with no trailing button.
        enabled = true
        action = null
        state.value = TextFieldValue("")
        rule.waitForIdle()
        rule.onNodeWithTag("composer-voice-call").assertDoesNotExist()
    }
}
