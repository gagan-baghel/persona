package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Item
import persona.core.contracts.api.DeliveryState
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * A sent message that starts with a `> ` quote (web `QuoteBlock`): the quote as a compact bar at the top of the bubble
 * that opens on a tap, and the words typed under it shown whole, never pushed behind the bubble's fold by the quote; a
 * message of only a quote, a card's answer that quotes, a message still in the outbox and an ordinary message, on Glass,
 * Brief and Board, light and dark. PNGs in `build/sent-quote-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h1600dp-xhdpi")
class SentQuoteBubbleTest {
    @get:Rule val rule = createComposeRule()

    private val passage = (1..24).joinToString("\n") { "> Line $it of the assistant's long answer about the release checklist." }
    private val typed = "Do step 3 first, then ship it."
    private fun item(id: String, text: String) = Item(id, role = "user", kind = "text", text = text, ts = "2026-12-07T10:00:00Z")

    @Test fun longQuoteLeavesTheTypedWordsWhole() {
        rule.setContent { Scene(AppStyle.Glass, false) { MergedUserBubble(listOf(item("u1", "$passage\n\n$typed"))) } }
        rule.onNodeWithTag(SENT_QUOTE_TAG).assertIsDisplayed()
        rule.onNodeWithText(typed).assertIsDisplayed()
        // the quote no longer counts toward the bubble's fold, and its `>` marks are gone
        rule.onNodeWithTag("bubble-fold-expand").assertDoesNotExist()
        assertTrue(rule.onAllNodesWithText("> Line 1", substring = true).fetchSemanticsNodes().isEmpty())
        // two lines of it until it is opened
        rule.onNodeWithText("Line 1 of the assistant's long answer", substring = true).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("$SENT_QUOTE_TAG-open", useUnmergedTree = true).fetchSemanticsNodes().isEmpty())
    }

    @Test fun aTapOnTheBarOpensAndClosesTheWholeQuote() {
        rule.setContent { Scene(AppStyle.Brief, false) { MergedUserBubble(listOf(item("u1", "$passage\n\n$typed"))) } }
        rule.onNodeWithTag(SENT_QUOTE_TAG).performClick()
        rule.onNodeWithTag("$SENT_QUOTE_TAG-open", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Line 24 of the assistant's long answer", substring = true).assertExists()
        rule.onNodeWithText(typed).assertIsDisplayed()
        rule.onNodeWithTag(SENT_QUOTE_TAG).performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("$SENT_QUOTE_TAG-open", useUnmergedTree = true).fetchSemanticsNodes().isEmpty())
    }

    @Test fun aShortQuoteIsNotATapTarget() {
        rule.setContent { Scene(AppStyle.Board, false) { MergedUserBubble(listOf(item("u1", "> a short line\n\nyes"))) } }
        rule.onNodeWithTag(SENT_QUOTE_TAG).assertIsDisplayed()
        rule.onNodeWithText("a short line").assertIsDisplayed()
        rule.onNodeWithText("yes").assertIsDisplayed()
        rule.onNodeWithTag(SENT_QUOTE_TAG).performClick()
        assertTrue(rule.onAllNodesWithTag("$SENT_QUOTE_TAG-open", useUnmergedTree = true).fetchSemanticsNodes().isEmpty())
    }

    @Test fun aMessageOfOnlyAQuoteKeepsItAndNoEmptyText() {
        rule.setContent { Scene(AppStyle.Glass, false) { MergedUserBubble(listOf(item("u1", "> only the quote, nothing typed"))) } }
        rule.onNodeWithTag(SENT_QUOTE_TAG).assertIsDisplayed()
        rule.onNodeWithText("only the quote, nothing typed").assertIsDisplayed()
    }

    @Test fun ordinaryOutboxAndCardAnswersKeepTheirShape() {
        val card = "> the option it chose\n\nGo with B\n<persona-action view=\"a1/0\" action=\"choose-b\">{\"values\":{}}</persona-action>"
        rule.setContent {
            Scene(AppStyle.Glass, false) {
                MergedUserBubble(listOf(item("u1", "Just a normal message")))
                MergedUserBubble(listOf(item("u2", "> quoted\n\nstill sending")), pending = DeliveryState.Rejected, faded = true)
                CompositionLocalProvider(LocalCardReplyPlaces provides mapOf("u3" to CardReplyPlace(true, "a1"))) {
                    MergedUserBubble(listOf(item("u3", card)))
                }
            }
        }
        rule.onNodeWithText("Just a normal message").assertIsDisplayed()
        // the outbox bubble and the card's answer that quotes both keep the bubble, with the quote as a bar
        assertEquals(2, rule.onAllNodesWithTag(SENT_QUOTE_TAG).fetchSemanticsNodes().size)
        rule.onNodeWithText("still sending").assertIsDisplayed()
        rule.onNodeWithText("Go with B").assertIsDisplayed()
        rule.onNodeWithText("From a card").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("card-reply-attached").fetchSemanticsNodes().isEmpty())
    }

    @Config(qualifiers = "zh-w400dp-h1600dp-xhdpi")
    @Test fun drawsInEveryStyleLightAndDark() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        val zhPassage = (1..18).joinToString("\n") { "> 第 $it 行：助手上一条很长的回答，包括发布清单、回滚步骤和注意事项。" }
        rule.setContent {
            Scene(style, dark) {
                MergedUserBubble(listOf(item("u1", "$zhPassage\n\n先做第三步，再发版。")))
                MergedUserBubble(listOf(item("u2", "> 第一段引用\n>\n> 第二段引用，带一个空的 > 行\n\n> 另一段引用\n\n两段都按这个改")))
                MergedUserBubble(listOf(item("u3", "这是一条普通消息，不受影响")))
            }
        }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            style = s; dark = d
            rule.waitForIdle()
            shot("sent-quote-${s.name.lowercase()}-${if (d) "dark" else "light"}.png")
        }
        // the long one opened, on Glass
        style = AppStyle.Glass; dark = false
        rule.onAllNodesWithTag(SENT_QUOTE_TAG)[0].performClick()
        rule.waitForIdle()
        shot("sent-quote-glass-light-open.png")
    }

    private fun shot(name: String) {
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val out = File(System.getProperty("persona.shots") ?: "build/sent-quote-shots").also { it.mkdirs() }
        File(out, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Composable
    private fun Scene(style: AppStyle, dark: Boolean, content: @Composable () -> Unit) {
        PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
            Column(Modifier.testTag("shot").width(400.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) { content() }
        }
    }
}
