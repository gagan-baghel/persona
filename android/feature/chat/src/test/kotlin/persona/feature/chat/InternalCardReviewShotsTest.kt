package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.tasks.*
import java.io.File

/**
 * Web #22683 parity: a routed internal card review turn in Persona's conversation is one collapsed "Reviewed background
 * card (…)" line in Glass, Brief and Board alike (one shared projection and fold line), opening to the whole exchange and
 * closing again; "Reviewing background card (…)…" while it runs; zh and ja wording. Native JVM captures with synthetic data.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class InternalCardReviewShotsTest {
    @get:Rule val rule = createComposeRule()
    private val session = SessionKey("computer", "main")
    private fun at(n: Int) = "2026-11-12T10:00:${n.toString().padStart(2, '0')}Z"
    private val prompt = "@Persona Non-owner card (agent_question) routed to you for a decision.\n" +
        "interaction_id=ix_sample kind=question machine=sample-machine session_id=sample-session tool=ask_user"
    private val decided = "Answered the card: the caller owns this task."

    private fun transcript(live: Boolean, withOutcome: Boolean) = buildList {
        add(Item("ask", 1, ts = at(1), role = "user", kind = "text", text = "Is the login fix merged?"))
        add(Item("answer", 2, ts = at(2), role = "assistant", kind = "text", text = "Yes, it was merged this morning."))
        add(Item("review", 3, ts = at(3), role = "user", kind = "text", text = prompt))
        add(Item("use", 4, ts = at(4), role = "assistant", kind = "tool_use", toolUseId = "call", toolName = "interaction_answer"))
        if (!live) {
            add(Item("result", 5, ts = at(5), role = "user", kind = "tool_result", toolUseId = "call", text = "ok"))
            if (withOutcome) add(Item("decided", 6, ts = at(6), role = "assistant", kind = "text", text = decided))
            add(Item("next", 7, ts = at(7), role = "user", kind = "text", text = "Thanks"))
            add(Item("welcome", 8, ts = at(8), role = "assistant", kind = "text", text = "You're welcome."))
        }
    }

    private fun show(style: AppStyle, live: Boolean = false, dark: MutableState<Boolean> = mutableStateOf(false), withOutcome: Boolean = true) {
        val open = mutableStateOf(emptySet<String>())
        val items = transcript(live, withOutcome)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true, style = style) {
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                val original = ChatTimeline().lines(items, live, open.value).lines
                // as the chat page does for Persona's conversation: folding on, the background rounds switch off
                val lines = AssistantConversation.project(original, items, BackgroundFolding(open.value, rounds = false),
                    inline = true).foreground
                // no ripples: Robolectric has no render thread, so a tapped line would keep a frozen one in the shots
                CompositionLocalProvider(androidx.compose.material3.LocalRippleConfiguration provides null, LocalHomeChrome provides HomeChrome(
                    listOf(NavItem("assistant", "Assistant", PhIcons.House)), "assistant", onSelect = {}, leading = {})) {
                    Column(Modifier.fillMaxSize().testTag("card-review-shot").background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        lines.forEach { line -> key(line.contentKey) {
                            ChatLineContent(line, session, loader, 8, onToggle = { id ->
                                open.value = if (id in open.value) open.value - id else open.value + id
                            }, onFold = {}, folding = emptySet(), foldErrors = emptyMap(), onFullText = {}, style = ChatRenderStyle.Assistant)
                        } }
                    }
                }
            }
        }
    }

    private fun settle() {
        Snapshot.sendApplyNotifications()
        repeat(4) { rule.mainClock.advanceTimeByFrame() }
        rule.mainClock.advanceTimeBy(500)
    }

    private fun capture(name: String): Int {
        val directory = File(System.getProperty("persona.shots") ?: "build/card-review-shots").also { it.mkdirs() }
        val bitmap = rule.onNodeWithTag("card-review-shot").captureToImage().asAndroidBitmap()
        File(directory, "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        return bitmap.getPixel(2, 2)
    }

    private fun foldsAndOpens(style: AppStyle) {
        val dark = mutableStateOf(false)
        show(style, dark = dark)
        val colors = mutableListOf<Int>()
        val name = style.name.lowercase()
        for (night in listOf(false, true)) {
            dark.value = night; settle()
            val mode = if (night) "dark" else "light"
            val line = rule.onNodeWithTag("background-round-bg-review")
            line.assertIsDisplayed().assert(SemanticsMatcher.expectValue(
                androidx.compose.ui.semantics.SemanticsProperties.StateDescription, "Collapsed"))
            rule.onNodeWithText(decided, substring = true).assertIsDisplayed()
            // The collapsed line summarizes the outcome. The exchange and its identifiers stay inside the fold.
            rule.onNodeWithText("interaction_id", substring = true).assertDoesNotExist()
            rule.onNodeWithText(decided).assertDoesNotExist()
            rule.onNodeWithText("Is the login fix merged?").assertIsDisplayed()
            rule.onNodeWithText("You're welcome.").assertIsDisplayed()
            colors += capture("card-review-$name-$mode")
            line.performClick(); settle()
            line.assert(SemanticsMatcher.expectValue(androidx.compose.ui.semantics.SemanticsProperties.StateDescription, "Expanded"))
            rule.onNodeWithText(decided).assertIsDisplayed()
            rule.onNodeWithText("interaction_id", substring = true).assertIsDisplayed()
            capture("card-review-$name-open-$mode")
            line.performClick(); settle()
            rule.onNodeWithText(decided).assertDoesNotExist()
            rule.onNodeWithText("interaction_id", substring = true).assertDoesNotExist()
        }
        assertNotEquals("dark capture must differ from light", colors[0], colors[1])
    }

    @Test fun glassFoldsTheReviewTurnIntoOneLineThatOpensAndCloses() = foldsAndOpens(AppStyle.Glass)
    @Test fun briefFoldsTheReviewTurnIntoOneLineThatOpensAndCloses() = foldsAndOpens(AppStyle.Brief)
    @Test fun boardFoldsTheReviewTurnIntoOneLineThatOpensAndCloses() = foldsAndOpens(AppStyle.Board)

    @Test fun aRunningReviewSaysItIsReviewing() {
        show(AppStyle.Brief, live = true); settle()
        rule.onNodeWithText("Reviewing background card (agent_question)…").assertIsDisplayed()
        rule.onNodeWithText("interaction_id", substring = true).assertDoesNotExist()
        capture("card-review-brief-live-light")
    }

    @Config(qualifiers = "zh-w400dp-h900dp-xhdpi")
    @Test fun chineseWording() {
        show(AppStyle.Glass, withOutcome = false); settle()
        rule.onNodeWithText("已后台审核卡片（agent_question）").assertIsDisplayed() // i18n-ignore: asserted zh-Hans resource
        capture("card-review-glass-zh-light")
    }

    @Config(qualifiers = "ja-w400dp-h900dp-xhdpi")
    @Test fun japaneseWording() {
        show(AppStyle.Board, live = true); settle()
        rule.onNodeWithText("バックグラウンドのカードを確認中（agent_question）…").assertIsDisplayed() // i18n-ignore: asserted ja resource
        capture("card-review-board-ja-live-light")
    }
}
