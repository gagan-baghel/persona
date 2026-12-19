package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.TodoContextHandoff
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.lines.CompactHandoffReference
import persona.core.domain.lines.EngineChange
import persona.core.domain.tasks.AssistantConversation
import persona.core.domain.tasks.BackgroundFolding
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class CollaborationHandoffShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun roleRowsStayBesideSupervisionAndOrdinaryWork() {
        val dark = mutableStateOf(false)
        val transcript = listOf(
            Item("ask", 1, role = "user", kind = "text", text = "Check the notes"),
            Item("read", 2, role = "assistant", kind = "tool_use", toolUseId = "read", toolName = "Read"),
            Item("read-result", 3, role = "user", kind = "tool_result", toolUseId = "read", text = "Notes found"),
            Item("review", 4, role = "assistant", kind = "tool_use", toolUseId = "review", toolName = "mcp__persona__task_spawn",
                toolInput = buildJsonObject { put("tier", "review"); put("prompt", "Check the dates.") }),
            Item("review-result", 5, role = "user", kind = "tool_result", toolUseId = "review", text = "Dates checked."),
            Item("answer", 6, role = "assistant", kind = "text", text = "The notes are ready."),
            Item("digest", 7, role = "user", kind = "text", text = "No tasks need attention.",
                injected = Injected("system", "supervise", "Supervision")),
            Item("quiet", 8, role = "assistant", kind = "text", text = "Everything is up to date.", narration = true),
            Item("next", 9, role = "user", kind = "text", text = "Thanks"),
            Item("welcome", 10, role = "assistant", kind = "text", text = "You’re welcome."),
        ).mapIndexed { index, item -> item.copy(ts = "2026-12-09T10:00:${index.toString().padStart(2, '0')}Z") }
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                var open by remember { mutableStateOf(emptySet<String>()) }
                val context = LocalContext.current
                val loader = remember { ImageLoader.Builder(context).build() }
                DisposableEffect(loader) { onDispose { loader.shutdown() } }
                val timeline = remember { ChatTimeline() }
                val raw = timeline.lines(transcript, false, open, collaborationRoles = true).lines
                val lines = AssistantConversation.project(raw, transcript, BackgroundFolding(open, rounds = false), inline = true).foreground
                Column(Modifier.fillMaxSize().testTag("collaboration-shot").background(PersonaTheme.palette.background)
                    .padding(Tokens.Space.l), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    lines.forEach { line ->
                        ChatLineContent(line, SessionKey("computer", "chat"), loader, 8, onToggle = { id ->
                            open = if (id in open) open - id else open + id
                        }, onFold = {}, folding = emptySet(), foldErrors = emptyMap(), onFullText = {}, style = ChatRenderStyle.Assistant)
                    }
                }
            }
        }
        rule.onNodeWithText("@review · Completed").assertIsDisplayed()
        rule.onNodeWithText("Handled in the background").assertIsDisplayed()
        rule.onNodeWithText("Tools 1", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Dates checked.").assertDoesNotExist()
        capture("collaboration-shot", "roles-light")
        rule.onNodeWithTag("collaboration-review").performClick()
        rule.onNodeWithText("Dates checked.").assertIsDisplayed()
        rule.runOnIdle { dark.value = true }
        capture("collaboration-shot", "roles-dark")
    }

    @Test fun dispatchAttemptsStayInTheWorkFoldAndTakeTheCatalogName() {
        val dark = mutableStateOf(false)
        val transcript = listOf(
            Item("ask", 1, role = "user", kind = "text", text = "Check the notes"),
            Item("read", 2, role = "assistant", kind = "tool_use", toolUseId = "read", toolName = "Read"),
            Item("read-result", 3, role = "user", kind = "tool_result", toolUseId = "read", text = "Notes found"),
            Item("start", 4, role = "assistant", kind = "tool_use", toolUseId = "start", toolName = "mcp__persona__agent_start",
                toolInput = buildJsonObject { put("tier", "review"); put("prompt", "Check the dates.") }),
            Item("start-failed", 5, role = "user", kind = "tool_result", toolUseId = "start", text = "No Agent was available.", isError = true),
            Item("retry", 6, role = "assistant", kind = "tool_use", toolUseId = "retry", toolName = "mcp__persona__agent_start",
                toolInput = buildJsonObject { put("tier", "review"); put("prompt", "Check the dates.") }),
            Item("retry-result", 7, role = "user", kind = "tool_result", toolUseId = "retry",
                text = """{"session_id":"child","machine_id":"computer","launch":{"preset":"review"}}"""),
            Item("answer", 8, role = "assistant", kind = "text", text = "The reviewer has the notes."),
        ).mapIndexed { index, item -> item.copy(ts = "2026-12-09T10:00:${index.toString().padStart(2, '0')}Z") }
        val catalog = mapOf("review" to ModelRole(ModelProfileTier(displayName = "Reviewer", launcher = "example")))
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                CompositionLocalProvider(LocalCollaborationRoles provides CollaborationRoles(catalog)) {
                    var open by remember { mutableStateOf(setOf("w-ask")) }
                    val context = LocalContext.current
                    val loader = remember { ImageLoader.Builder(context).build() }
                    DisposableEffect(loader) { onDispose { loader.shutdown() } }
                    val timeline = remember { ChatTimeline() }
                    val raw = timeline.lines(transcript, false, open, collaborationRoles = true).lines
                    val lines = AssistantConversation.project(raw, transcript, BackgroundFolding(open, rounds = false), inline = true).foreground
                    Column(Modifier.fillMaxSize().testTag("dispatch-shot").background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        lines.forEach { line ->
                            ChatLineContent(line, SessionKey("computer", "chat"), loader, 8, onToggle = { id ->
                                open = if (id in open) open - id else open + id
                            }, onFold = {}, folding = emptySet(), foldErrors = emptyMap(), onFullText = {}, style = ChatRenderStyle.Assistant)
                        }
                    }
                }
            }
        }
        // Both attempts stay under the work summary; the successful spawn alone would be a standalone card.
        rule.onAllNodesWithTag("collaboration-start").assertCountEquals(1)
        rule.onAllNodesWithTag("collaboration-retry").assertCountEquals(1)
        rule.onNodeWithText("Reviewer · Failed").assertIsDisplayed()
        rule.onNodeWithText("No Agent was available.").assertDoesNotExist()
        capture("dispatch-shot", "dispatch-fold-light")
        rule.onNodeWithTag("collaboration-start").performClick()
        rule.onNodeWithText("No Agent was available.").assertIsDisplayed()
        capture("dispatch-shot", "dispatch-fold-expanded-light")
        rule.runOnIdle { dark.value = true }
        capture("dispatch-shot", "dispatch-fold-expanded-dark")
    }

    @Test fun compactDetailsShowTheSavedRouteBudgetAndReceipt() {
        val dark = mutableStateOf(false)
        val reference = CompactHandoffReference("one", "task", "collect", "review")
        val change = EngineChange("runtime-a", "runtime-b", null, false, "Earlier text", reference)
        val record = JsonCodec.decodeFromString<TodoContextHandoff>("""
            {"id":"one","summary":"Dates and sources are ready to check.","budget":{"limit_tokens":1000,
             "reserved_tokens":100,"kept_tokens":500,"omitted_items":2},"delivery_status":"accepted"}
        """.trimIndent())
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                Column(Modifier.fillMaxSize().testTag("handoff-shot").background(PersonaTheme.palette.background)
                    .padding(Tokens.Space.l)) {
                    CompactHandoffDetails(change, reference, record)
                }
            }
        }
        rule.onNodeWithText("To @review").assertIsDisplayed()
        rule.onNodeWithText("500 of 1,000 tokens kept (100 reserved)").assertIsDisplayed()
        rule.onNodeWithText("2 items omitted").assertIsDisplayed()
        rule.onNodeWithText("Handoff delivered").assertIsDisplayed()
        capture("handoff-shot", "compact-handoff-light")
        rule.runOnIdle { dark.value = true }
        capture("handoff-shot", "compact-handoff-dark")
    }

    private fun capture(tag: String, filename: String) {
        val directory = File(System.getProperty("persona.shots") ?: "build/collaboration-handoff-shots").also { it.mkdirs() }
        val image = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        File(directory, "$filename.png").outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }
}
