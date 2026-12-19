package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class BlockedRoundSectionTest {
    @get:Rule val rule = createComposeRule()

    @Test fun operationFeedbackPreserves409AnswerRecordedHubMessageVerbatim() {
        val hubMsg = "Already recorded \"Ryokan Hanami\"; send it again instead."
        val failure = HubFailure(
            kind = HubError.Server,
            message = hubMsg,
            status = 409,
            code = "answer_recorded",
            retryable = false,
            delivered = "none",
        )
        val feedback = operationFeedback(failure)
        assertEquals(UiText.Plain(hubMsg), feedback.text)
    }

    @Test fun blockedRoundSectionShowsVerbatimChosenAndAllThreeActions() {
        val chosen = "**Ryokan** `Hanami`"
        var resent = 0
        var openedTerminal = 0
        var declined = 0
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                JCard(Modifier.width(360.dp)) {
                    BlockedRoundSection(
                        chosen = chosen,
                        dialog = "Trust workspace?",
                        onSendAgain = { resent++ },
                        onOpenTerminal = { openedTerminal++ },
                        onDontHandle = { declined++ },
                    )
                }
            }
        }

        rule.onNodeWithTag("blocked-round-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        rule.onNodeWithTag("blocked-round-dialog").assertIsDisplayed()
        rule.onNodeWithTag("blocked-round-send-again").assertIsDisplayed().performClick()
        rule.onNodeWithTag("blocked-round-open-terminal").assertIsDisplayed().performClick()
        rule.onNodeWithTag("blocked-round-dont-handle").assertIsDisplayed().performClick()
        assertEquals(1, resent)
        assertEquals(1, openedTerminal)
        assertEquals(1, declined)
    }

    @Test fun blockedRoundSectionRendersAt360dpAcrossStylesAndThemesEnglish() {
        verifyMatrix()
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h800dp-xhdpi")
    fun blockedRoundSectionRendersAt360dpAcrossStylesAndThemesChinese() {
        verifyMatrix()
    }

    private fun verifyMatrix() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Column(
                    Modifier
                        .testTag("blocked-round-matrix")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    JCard(Modifier.fillMaxWidth(), status = Status.NeedsYou) {
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                            Text(
                                text = "Book Kyoto ryokan",
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink2,
                            )
                            Text(
                                text = "Which ryokan should we book?",
                                style = PersonaTheme.type.bodyStrong,
                                color = PersonaTheme.palette.ink,
                            )
                            BlockedRoundSection(
                                chosen = "**Ryokan** `Hanami`",
                                dialog = "Approve terminal dialog",
                                onSendAgain = {},
                                onOpenTerminal = {},
                                onDontHandle = {},
                            )
                        }
                    }
                }
            }
        }

        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                rule.runOnIdle { style = s; dark = d }
                rule.waitForIdle()
                rule.onNodeWithTag("blocked-round-chosen").assertIsDisplayed()
                rule.onNodeWithTag("blocked-round-send-again").assertIsDisplayed()
                rule.onNodeWithTag("blocked-round-open-terminal").assertIsDisplayed()
                rule.onNodeWithTag("blocked-round-dont-handle").assertIsDisplayed()
            }
        }
    }
}
