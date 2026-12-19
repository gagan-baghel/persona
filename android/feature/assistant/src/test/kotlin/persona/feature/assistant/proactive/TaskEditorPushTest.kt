package persona.feature.assistant.proactive

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1600dp")
class TaskEditorPushTest {
    @get:Rule val rule = createComposeRule()

    private val now = Instant.parse("2026-11-02T09:00:00Z")
    private val zone = ZoneId.of("UTC")

    private class RecordingApi(initial: List<ScheduledTask>) : ProactiveApi {
        var table: List<ScheduledTask> = initial
        val writes = mutableListOf<ScheduledTask>()
        private var nextId = 1

        override suspend fun tasks(): List<ScheduledTask> = table
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask {
            writes += task
            val previous = table.firstOrNull { it.id == task.id }
            val saved = task.copy(
                id = task.id.ifBlank { "task_${nextId++}" },
                push = task.push ?: previous?.push,
                inbox = task.inbox ?: previous?.inbox,
            )
            table = if (previous != null) table.map { if (it.id == saved.id) saved else it } else table + saved
            return saved
        }
        override suspend fun deleteTask(id: String) { table = table.filterNot { it.id == id } }
        override suspend fun runTask(id: String) = SessionKey("server", "run-$id")
        override suspend fun freshTask(id: String) = table.first { it.id == id }
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun assistantMachine() = "server"
    }

    private fun scrollToPush() {
        // Scroll by key because the New Routine bottom bar covers the bottom of the list.
        rule.onAllNodes(hasScrollAction())[0].performScrollToKey("push-header")
        rule.waitForIdle()
    }

    private fun scrollToWhen() {
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("When"))
        rule.waitForIdle()
    }

    @Test fun newRecurringTaskDefaultsToAskedTracksRepeatUntilTouchedAndPostsExplicitEvery() {
        val api = RecordingApi(emptyList())
        var closed = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.PUSH_FEATURE, ScheduledTask.CRON_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    val state by store.state.collectAsStateWithLifecycle()
                    TaskEditorPage(
                        id = null, template = BlankTask, state = state, store = store,
                        now = now, zone = zone, onClose = { closed = true }, onOpenConversation = {},
                        onAllRuns = {}, onRunNow = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()

        // Before touching Push, switching between Once and Daily / Every / Cron follows each repeat kind's default.
        scrollToWhen()
        rule.onNodeWithText("Once").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()

        scrollToWhen()
        rule.onNodeWithText("Every").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()

        scrollToWhen()
        rule.onNodeWithText("Once").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()

        scrollToWhen()
        rule.onNodeWithText("Cron").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()

        // Explicitly picking Every Run sticks across repeat switches and posts explicit push = "".
        scrollToPush()
        rule.onNodeWithText("Every Run").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()

        scrollToWhen()
        rule.onNode(hasText("Every day") and SemanticsMatcher.expectValue(SemanticsProperties.Role, Role.Tab)).performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()

        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Name"))
        rule.waitForIdle()
        rule.onAllNodes(hasSetTextAction())[0].performTextInput("Morning brief")
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Write it like in a chat: what to look at and how to report."))
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasText("Write it like in a chat: what to look at and how to report."))
            .performTextInput("Send daily summary")
        rule.waitForIdle()
        rule.onNodeWithText("Add").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertTrue(closed)
        val written = api.writes.single()
        assertEquals(ScheduledTask.DAILY, written.repeats)
        assertEquals("", written.push)
        assertTrue(written.editable().containsKey("push"))
        assertEquals("", written.editable()["push"].toString().trim('"'))
    }

    @Test fun newOneOffDefaultsToEveryAndManualAskedSticksWhenSwitchingToOnce() {
        val api = RecordingApi(emptyList())
        var editorKey by mutableStateOf("oneoff")
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.PUSH_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    val state by store.state.collectAsStateWithLifecycle()
                    key(editorKey) {
                        val template = if (editorKey == "oneoff") BlankTask else RoutineTemplates[1].draft(say)
                        TaskEditorPage(
                            id = null, template = template, state = state, store = store,
                            now = now, zone = zone, onClose = {}, onOpenConversation = {},
                            onAllRuns = {}, onRunNow = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Switching blank task to Once leaves push at "" and omits push on POST.
        rule.onNodeWithText("Once").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Write it like in a chat: what to look at and how to report."))
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasText("Write it like in a chat: what to look at and how to report."))
            .performTextInput("Check build in an hour")
        rule.waitForIdle()
        rule.onNodeWithText("Add").assertIsEnabled().performClick()
        rule.waitForIdle()

        val oneOffWrite = api.writes.single()
        assertEquals(ScheduledTask.ONCE, oneOffWrite.repeats)
        assertNull(oneOffWrite.push)
        assertFalse(oneOffWrite.editable().containsKey("push"))

        // Template starts at "Only Its Alerts"; explicitly tapping "Only Its Alerts" makes it stick even on Once.
        rule.runOnIdle { editorKey = "template" }
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()
        rule.onNodeWithText("Only Its Alerts").performClick()
        rule.waitForIdle()

        scrollToWhen()
        rule.onNodeWithText("Once").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()

        rule.onNodeWithText("Add").assertIsEnabled().performClick()
        rule.waitForIdle()

        val askedOnceWrite = api.writes.last()
        assertEquals(ScheduledTask.ONCE, askedOnceWrite.repeats)
        assertEquals(ScheduledTask.PUSH_ASKED, askedOnceWrite.push)
        assertEquals("asked", askedOnceWrite.editable()["push"].toString().trim('"'))
    }

    @Test fun existingTasksPreservePushAcrossRepeatSwitchesAndHidePushOnLegacyHub() {
        val legacy = ScheduledTask(
            id = "rt_old", title = "Legacy", prompt = "Daily report",
            repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
        )
        val asked = ScheduledTask(
            id = "rt_asked", title = "Patrol", prompt = "Watch service",
            repeats = ScheduledTask.DAILY, time = "09:00", enabled = true, push = ScheduledTask.PUSH_ASKED,
        )
        val api = RecordingApi(listOf(legacy, asked))
        var features by mutableStateOf(setOf(ScheduledTask.PUSH_FEATURE))
        var page by mutableStateOf("routine:rt_old")
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides features) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    key(page, features) {
                        ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = page)
                    }
                }
            }
        }
        rule.waitForIdle()

        // Existing legacy task keeps Every Run when switching repeat, and PUT omits push.
        scrollToPush()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()
        scrollToWhen()
        rule.onNodeWithText("Every").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes the answer to your phone after every run.").assertExists()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertNull(api.writes.last().push)
        assertFalse(api.writes.last().editable().containsKey("push"))

        // Existing asked task keeps Only Its Alerts when switching to Once, and PUT omits push.
        rule.runOnIdle { page = "routine:rt_asked" }
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()
        scrollToWhen()
        rule.onNodeWithText("Once").performClick()
        rule.waitForIdle()
        scrollToPush()
        rule.onNodeWithText("Pushes only when a run decides", substring = true).assertExists()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertNull(api.writes.last().push)
        assertFalse(api.writes.last().editable().containsKey("push"))
        assertEquals(ScheduledTask.PUSH_ASKED, api.table.single { it.id == "rt_asked" }.push)

        // Older hub without task_push hides Push When Done on a legacy task and omits push on PUT.
        rule.runOnIdle {
            features = emptySet()
            page = "routine:rt_old"
        }
        rule.waitForIdle()
        rule.onNodeWithText("Push When Done").assertDoesNotExist()
        rule.onNodeWithText("Every day").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertNull(api.writes.last().push)
        assertFalse(api.writes.last().editable().containsKey("push"))
    }
}
