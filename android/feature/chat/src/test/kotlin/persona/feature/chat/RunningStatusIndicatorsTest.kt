package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.Density
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Item
import persona.core.contracts.MessageSource
import persona.core.contracts.SessionKey
import persona.core.contracts.Subagent
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.Subagents
import persona.core.domain.lines.TaskIndex
import persona.core.domain.tasks.BackgroundRound
import java.io.File

/** Native JVM rendering for the live indicators, with no device or committed image dependency. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h700dp-xhdpi")
class RunningStatusIndicatorsTest {
    @get:Rule val rule = createComposeRule()
    private val loading = ApplicationProvider.getApplicationContext<Context>().getString(DesignR.string.designsystem_loading)

    private fun spinners() = rule.onAllNodes(SemanticsMatcher("loading spinner") { node ->
        node.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty().any { it == loading }
    })

    private fun capture(name: String): Int {
        val directory = File(System.getProperty("persona.shots") ?: "build/running-status-indicator-shots").also { it.mkdirs() }
        val bitmap = rule.onNodeWithTag("running-status-shot").captureToImage().asAndroidBitmap()
        File(directory, "$name.png").outputStream().use { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        return bitmap.getPixel(2, 2)
    }

    @Test fun backgroundRoundSpinsOnlyWhileLiveInEveryStyleAndAppearanceWithReducedMotion() {
        var live by mutableStateOf(true)
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var fontScale by mutableStateOf(1f)
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Column(Modifier.fillMaxSize().testTag("running-status-shot").background(PersonaTheme.palette.background)) {
                        BackgroundRoundLine(BackgroundRound("round", MessageSource("scheduled_task", title = "Morning report"),
                            live, false, emptyList()), onToggle = {})
                    }
                }
            }
        }
        for (each in AppStyle.entries) {
            val corners = mutableListOf<Int>()
            for (night in listOf(false, true)) {
                rule.runOnIdle { style = each; dark = night; live = true; Snapshot.sendApplyNotifications() }
                rule.waitForIdle()
                spinners().assertCountEquals(1)
                corners += capture("background-${each.name.lowercase()}-${if (night) "dark" else "light"}-live")
                rule.runOnIdle { fontScale = 2f; Snapshot.sendApplyNotifications() }
                rule.waitForIdle()
                spinners().assertCountEquals(1)
                capture("background-${each.name.lowercase()}-${if (night) "dark" else "light"}-live-large-text")
                rule.runOnIdle { fontScale = 1f; live = false; Snapshot.sendApplyNotifications() }
                rule.waitForIdle()
                spinners().assertCountEquals(0)
                capture("background-${each.name.lowercase()}-${if (night) "dark" else "light"}-done")
            }
            assertNotEquals("dark capture must differ from light", corners[0], corners[1])
        }
    }

    @Test fun workLineCountsOnlyForegroundCallsItStillWaitsOn() {
        fun use(seq: Int, call: String) = Item("u$seq", seq, role = "assistant", kind = "tool_use",
            toolUseId = call, toolName = "Agent")
        fun result(seq: Int, call: String, text: String) = Item("r$seq", seq, role = "user", kind = "tool_result",
            toolUseId = call, text = text)
        val items = listOf(
            Item("ask", 0, role = "user", kind = "text", text = "Check the change"),
            use(1, "a"), use(2, "b"), use(3, "c"), result(4, "c", "done"),
            use(5, "d"), result(6, "d", "Async agent launched successfully.\nagentId: agent-d"),
        )
        fun agent(call: String?, running: Boolean = true, background: Boolean = false) =
            Subagent("agent-${call ?: "none"}", toolUseId = call, running = running, background = background)
        val waiting = listOf(agent("a"), agent("b"))
        val excluded = listOf(agent("c"), agent("d"), agent("e", running = false), agent("f", background = true), agent(null))
        var listed by mutableStateOf(waiting + excluded)
        var live by mutableStateOf(true)
        var answeredKnown by mutableStateOf(true)
        var dark by mutableStateOf(false)
        var assistant by mutableStateOf(true)
        var fontScale by mutableStateOf(1f)
        val key = SessionKey("computer", "main")
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    val context = LocalContext.current
                    val loader = remember { ImageLoader.Builder(context).build() }
                    DisposableEffect(loader) { onDispose { loader.shutdown() } }
                    val line = ChatTimeline().lines(items, live, emptySet()).lines.filterIsInstance<ChatLine.Work>().single()
                    val agents = listed.associateBy(Subagents::callOf)
                    CompositionLocalProvider(
                        LocalChatSubagents provides ChatSubagents(emptyMap(), null, agents),
                        LocalChatTaskIndex provides TaskIndex.build(items.map(::LineItem)),
                        LocalChatAnsweredCalls provides (if (answeredKnown) answeredCalls(items) else null),
                    ) {
                        Column(Modifier.fillMaxWidth().testTag("running-status-shot").background(PersonaTheme.palette.background)) {
                            ChatLineContent(line, key, loader, recordedDuration = null, onToggle = {}, onFold = {},
                                folding = emptySet(), foldErrors = emptyMap(), onFullText = {},
                                style = if (assistant) ChatRenderStyle.Assistant else ChatRenderStyle.Agent)
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        val corners = mutableListOf<Int>()
        for (night in listOf(false, true)) {
            rule.runOnIdle { dark = night; Snapshot.sendApplyNotifications() }
            rule.waitForIdle()
            rule.onNodeWithText("2 subagents working").assertIsDisplayed()
            val spoken = rule.onNodeWithText("2 subagents working").fetchSemanticsNode().config
                .getOrNull(SemanticsProperties.ContentDescription).orEmpty()
            assertTrue("the row must announce its working count: $spoken", spoken.any { "2 subagents working" in it })
            corners += capture("work-line-two-subagents-${if (night) "dark" else "light"}")
            rule.runOnIdle { fontScale = 2f; Snapshot.sendApplyNotifications() }
            rule.waitForIdle()
            rule.onNodeWithText("2 subagents working").assertIsDisplayed()
            capture("work-line-two-subagents-${if (night) "dark" else "light"}-large-text")
            rule.runOnIdle { fontScale = 1f; Snapshot.sendApplyNotifications() }
        }
        assertNotEquals("dark capture must differ from light", corners[0], corners[1])

        rule.runOnIdle { listed = excluded; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("subagents working", substring = true).assertCountEquals(0)

        rule.runOnIdle { listed = waiting + excluded; answeredKnown = false; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("subagents working", substring = true).assertCountEquals(0)

        rule.runOnIdle { answeredKnown = true; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithText("2 subagents working").assertIsDisplayed()

        rule.runOnIdle { live = false; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("subagents working", substring = true).assertCountEquals(0)

        rule.runOnIdle { live = true; assistant = false; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("subagents working", substring = true).assertCountEquals(0)
    }
}
