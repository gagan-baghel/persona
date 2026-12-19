package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.LocalRippleConfiguration
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackGate
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.AgentHandoff
import persona.core.domain.tasks.HandoffWake
import persona.core.domain.tasks.TasksStore

/**
 * #8312: the hand-off card says the failure and the cut-off, Needs you and In progress carry the actions, and what just
 * finished is under Finished (#10922), where opening it keeps it. Native captures in build/quiet-task-shots.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
class QuietTasksUiTest {
    @get:Rule val rule = createComposeRule()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
    @After fun close() = scope.cancel()

    private val at = Instant.now().minusSeconds(3600).toString()
    private val cut = Session("desk", "cut", title = "Rewrite the intro", state = "idle",
        turnError = "The model service stopped responding.")
    private val resetAt = Instant.now().plusSeconds(3 * 3600).toString()
    private val limited = Session("desk", "limit", title = "Wait out the limit", state = "idle",
        turnError = "Weekly limit reached", turnErrorKind = "usage_limit", turnErrorResetsAt = resetAt)
    private val failed = Todo("failed", "Publish the notes", origin = "main", startError = "rpc: connection closed",
        doneAt = at, createdAt = at, updatedAt = at)
    private val interrupted = Todo("cut", "Rewrite the intro", origin = "main", createdAt = at, updatedAt = at,
        agents = listOf(TodoAgent("desk", "cut", linkedAt = at)))
    private val waiting = Todo("limit", "Wait out the limit", origin = "main", createdAt = at, updatedAt = at,
        agents = listOf(TodoAgent("desk", "limit", linkedAt = at)))
    private val finished = Todo("done", "Rename the button", origin = "main", doneAt = at, createdAt = at, updatedAt = at)
    private val receipt = FeedItem("receipt", "main", at, "receipt", "done", body = buildJsonObject { put("summary", "Renamed the button") })
    private val handoffs = listOf(
        AgentHandoff("cut", "Rewrite the intro", HandoffWake.Created, machineId = "desk", sessionId = "cut", todoId = "cut"),
        AgentHandoff("failed", "Publish the notes", HandoffWake.Created, todoId = "failed", failure = "rpc: connection closed"),
        AgentHandoff("limit", "Wait out the limit", HandoffWake.Created, machineId = "desk", sessionId = "limit", todoId = "limit"),
    )

    private class Connection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class Api(var rows: List<Todo>, var items: List<FeedItem>) : TasksApi {
        val retried = mutableListOf<String>()
        val removed = mutableListOf<String>()
        val seen = mutableListOf<String>()
        override val features = MutableStateFlow(setOf("todo_seen"))
        override suspend fun todos() = rows
        override suspend fun feed(conversation: String, since: String?) = FeedResponse(items)
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo { retried += todoId; return rows.first { it.id == todoId } }
        override suspend fun removeTask(todoId: String) { removed += todoId }
        override suspend fun setTodoSeen(id: String, seen: Boolean): Todo {
            this.seen += id
            return rows.first { it.id == id }.copy(seenAt = Instant.now().toString())
        }
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = "main"
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
    }

    private fun ready(extra: List<Todo> = emptyList()): Pair<Api, AssistantTaskHost> {
        val api = Api(listOf(failed, interrupted, waiting, finished) + extra, listOf(receipt))
        val store = TasksStore(api, Connection(), scope)
        store.reloadTodos()
        store.load("main")
        val host = AssistantTaskHost(store, "main", listOf(cut, limited), { it }, {}, { throw it }, {})
        return api to host
    }

    @Test fun unrecoverableWireKindUsesTheLocalizedInvalidConversationOutcome() {
        showInvalidConversationOutcome(cut.copy(turnErrorKind = "unrecoverable"), shots = "default")
    }

    @Config(fontScale = 2f)
    @Test fun unrecoverableWireKindUsesTheLocalizedInvalidConversationOutcomeAtLargestText() {
        showInvalidConversationOutcome(cut.copy(turnErrorKind = "unrecoverable"), shots = "large")
    }

    @Test fun compactionSealedWireCodeUsesTheLocalizedInvalidConversationOutcome() {
        showInvalidConversationOutcome(cut.copy(turnErrorCode = "compaction_sealed"))
    }

    private fun showInvalidConversationOutcome(session: Session, shots: String? = null) {
        val raw = "opaque account transition 7A99"
        val sealed = session.copy(turnError = raw)
        val api = Api(listOf(interrupted), emptyList())
        val store = TasksStore(api, Connection(), scope)
        store.reloadTodos()
        store.load("main")
        val host = AssistantTaskHost(store, "main", listOf(sealed), { it }, {}, { throw it }, {})
        val tray = AssistantTrayState().also { it.expanded = AssistantTray.NeedsYou }
        val explanation = "Conversation invalid: its compacted context belongs to another account. Start a new conversation to continue."
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Text(explanation, Modifier.testTag("invalid-two-line-control").width(200.dp),
                    style = PersonaTheme.type.caption, maxLines = 2)
                Column(Modifier.testTag("invalid-shot").background(PersonaTheme.palette.background)) {
                    AssistantTrays(host, tray, emptyList(), emptyList(), { 900.dp }, busy = false, enabled = true,
                        onApprove = {}, onReview = {}, onSend = {})
                }
            }
        }
        val inOutcome = hasAnyAncestor(hasTestTag("assistant-tray-interrupted"))
        rule.onNode(hasText("Invalid conversation") and inOutcome).assertIsDisplayed()
        val texts = rule.onAllNodes(inOutcome).fetchSemanticsNodes().flatMap { node ->
            node.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text }
        }
        assertEquals(explanation, texts.single { it != interrupted.title && it != "Invalid conversation" })
        rule.onNode(hasText(explanation) and inOutcome).assertIsDisplayed()
        rule.onNodeWithText(raw).assertDoesNotExist()
        rule.onNodeWithTag("assistant-tray-continue").assertDoesNotExist()
        val subtitle = rule.onNode(hasText(explanation) and hasAnyAncestor(hasTestTag("assistant-tray-interrupted")))
        val subtitleHeight = subtitle.getUnclippedBoundsInRoot().height
        val twoLines = rule.onNodeWithTag("invalid-two-line-control").getUnclippedBoundsInRoot().height
        assertTrue("The invalid-conversation explanation must not be clipped to two lines: $subtitleHeight vs $twoLines",
            subtitleHeight > twoLines)
        rule.runOnIdle { assertTrue(api.retried.isEmpty()) }
        if (shots != null) {
            val output = File("build/invalid-conversation-shots").also { it.mkdirs() }
            for (s in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) for (d in listOf(false, true)) {
                style = s; dark = d
                Snapshot.sendApplyNotifications()
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("invalid-shot").captureToImage().asAndroidBitmap()
                File(output, "invalid-${s.name.lowercase()}-${if (d) "dark" else "light"}-$shots.png").outputStream()
                    .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }
    }

    @Test fun theRowsActOnTheirOwnAndFinishedKeepsWhatWasOpened() {
        val (api, host) = ready()
        val tray = AssistantTrayState().also { it.expanded = AssistantTray.NeedsYou }
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                AssistantTrays(host, tray, emptyList(), emptyList(), { 900.dp }, busy = false, enabled = true,
                    onApprove = {}, onReview = {}, onSend = {})
            }
        }
        rule.onNodeWithText("Didn't start: The connection to this computer dropped", substring = true).assertDoesNotExist()
        rule.onNodeWithText("The connection to this computer dropped").assertIsDisplayed()
        rule.onNodeWithText("Retry").performClick()
        rule.runOnIdle { assertEquals(listOf("failed"), api.retried); assertNull(host.sheet.value) }
        rule.onNodeWithText("Remove").performClick()
        rule.runOnIdle { assertEquals(emptyList<String>(), api.removed) }
        rule.onAllNodesWithText("Remove").onLast().performClick()
        rule.runOnIdle { assertEquals(listOf("failed"), api.removed); assertNull(host.sheet.value) }
        rule.onNodeWithText("Continue").performClick()
        rule.runOnIdle { assertEquals(listOf("failed", "cut"), api.retried); assertNull(host.sheet.value) }
        rule.onNodeWithText("Publish the notes").performClick()
        rule.runOnIdle { assertEquals(TaskSheet.Task("failed"), host.sheet.value) }
        rule.runOnIdle { tray.expanded = AssistantTray.Running }
        rule.waitForIdle()
        // what finished is no longer under In progress: it has its own entry (#10922)
        rule.onNodeWithText("Just finished").assertDoesNotExist()
        rule.onNodeWithText("Renamed the button").assertDoesNotExist()
        rule.onNodeWithText("Usage Limit", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Weekly limit reached", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Resets", substring = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-entry-running").assertIsDisplayed()
        rule.onNodeWithText("Continue").performClick()
        rule.runOnIdle { assertEquals(listOf("failed", "cut", "limit"), api.retried) }
        rule.onNodeWithTag("assistant-entry-finished").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-tray-finished").assertIsDisplayed()
        rule.onNodeWithTag("assistant-finished-row-new").assert(hasText("Just finished")).assert(hasText("Renamed the button"))
        rule.onNodeWithTag("assistant-finished-row-new").performClick()
        rule.runOnIdle {
            assertEquals(TaskSheet.Task("done"), host.sheet.value)
            assertEquals(listOf("done"), api.seen)
        }
        rule.waitForIdle()
        // seen, it stays: Done instead of Just finished, and the entry still lists it
        rule.onNodeWithTag("assistant-finished-row-new").assertDoesNotExist()
        rule.onNodeWithTag("assistant-finished-row").assert(hasText("Done")).assert(hasText("Renamed the button"))
        rule.onNodeWithTag("assistant-entry-finished").assertIsDisplayed()
    }

    private var style by mutableStateOf(AppStyle.Glass)
    private var dark by mutableStateOf(false)

    private val seen = finished.copy(id = "seen", title = "Review notes", seenAt = Instant.now().toString())

    @Test fun clearSeenAndRemoveOnlyHideVisibleCompletionsWithUndo() {
        val (api, host) = ready(listOf(seen, seen.copy(id = "second", title = "Fix typo")))
        val tray = AssistantTrayState().also { it.expanded = AssistantTray.Finished }
        val feedback = FeedbackGate({ ConnectionState.WaitingForNetwork }) { error("unexpected failure") }
        val notices = mutableListOf<FeedbackNotice>()
        scope.launch { feedback.notices.collect { notices.add(it) } }
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalAppFeedback provides feedback) {
                    AssistantTrays(host, tray, emptyList(), emptyList(), { 700.dp }, busy = false, enabled = true,
                        onApprove = {}, onReview = {}, onSend = {})
                }
            }
        }
        val badge = rule.onNodeWithTag("assistant-entry-finished")
        badge.assert(hasText("3"))
        rule.onNodeWithText("Clear seen").assertIsDisplayed().performClick()
        rule.onNodeWithText("Clear seen").assertDoesNotExist()
        rule.onNodeWithText("Review notes").assertDoesNotExist()
        rule.onNodeWithText("Fix typo").assertDoesNotExist()
        rule.onNodeWithText("1 item").assertIsDisplayed()
        badge.assert(hasText("1"))
        rule.runOnIdle {
            assertEquals("Seen tasks cleared from Finished", notices.single().message)
            assertEquals("Undo", notices.single().action?.label)
            checkNotNull(notices.single().action).run()
        }
        rule.onNodeWithText("3 items").assertIsDisplayed()
        rule.onNodeWithText("Clear seen").performClick()
        rule.onNodeWithContentDescription("Remove \"Rename the button\" from Finished").performClick()
        rule.onNodeWithText("Nothing finished in the last 24 hours").assertIsDisplayed()
        rule.onNodeWithText("0 items").assertIsDisplayed()
        badge.assertIsDisplayed()
        rule.onNodeWithTag("assistant-tray-close").performClick()
        badge.assertDoesNotExist()
        rule.runOnIdle {
            assertNull(host.sheet.value)
            assertTrue(api.seen.isEmpty() && api.removed.isEmpty())
            assertEquals(api.rows.size, host.tasks.todos.value.size)
            assertEquals("Removed \"Rename the button\" from Finished. The task is kept in To-dos.", notices.last().message)
            checkNotNull(notices.last().action).run()
        }
        badge.assert(hasText("1")).performClick()
        rule.onNodeWithTag("assistant-finished-row-new").assertIsDisplayed()
        rule.onNodeWithText("Clear seen").assertDoesNotExist()
        rule.runOnIdle {
            val newer = Instant.now().minusSeconds(5).toString()
            api.rows = api.rows.map { if (it.id == seen.id) it.copy(doneAt = newer, updatedAt = newer) else it }
            host.tasks.reloadTodos()
        }
        rule.onNodeWithText("Review notes").assertIsDisplayed()
        badge.assert(hasText("2"))
    }

    @Test fun shotsInEveryStyleLightAndDark() {
        val (_, host) = ready(listOf(seen))
        val needs = AssistantTrayState().also { it.expanded = AssistantTray.NeedsYou }
        val running = AssistantTrayState().also { it.expanded = AssistantTray.Running }
        val finishedTray = AssistantTrayState().also { it.expanded = AssistantTray.Finished }
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalRippleConfiguration provides null) {
                    Column(Modifier.testTag("shot").width(400.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.m),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        AgentHandoffCards(handoffs, host)
                        AssistantTrays(host, needs, emptyList(), emptyList(), { 700.dp }, busy = false, enabled = true,
                            onApprove = {}, onReview = {}, onSend = {})
                        AssistantTrays(host, running, emptyList(), emptyList(), { 700.dp }, busy = false, enabled = true,
                            onApprove = {}, onReview = {}, onSend = {})
                        AssistantTrays(host, finishedTray, emptyList(), emptyList(), { 700.dp }, busy = false, enabled = true,
                            onApprove = {}, onReview = {}, onSend = {})
                    }
                }
            }
        }
        rule.onNodeWithText("Interrupted · The model service stopped responding.").assertIsDisplayed()
        rule.onNodeWithText("Didn't start: The connection to this computer dropped").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Usage Limit", substring = true).fetchSemanticsNodes().size >= 2)
        rule.onNodeWithText("Resets", substring = true).assertIsDisplayed()
        rule.onNodeWithText("resets", substring = true).assertIsDisplayed()
        val output = File("build/quiet-task-shots").also { it.mkdirs() }
        val light = mutableMapOf<AppStyle, Bitmap>()
        for (s in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) for (d in listOf(false, true)) {
            style = s; dark = d
            Snapshot.sendApplyNotifications()
            rule.waitForIdle()
            rule.onNodeWithTag("assistant-finished-row-new").assert(hasText("Just finished"))
            rule.onNodeWithText("Retry").assertIsDisplayed()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            if (!d) light[s] = bitmap.copy(Bitmap.Config.ARGB_8888, false)
            else assertFalse("Light and dark must differ for $s", light.getValue(s).sameAs(bitmap))
            File(output, "quiet-${s.name.lowercase()}-${if (d) "dark" else "light"}.png").outputStream()
                .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }
}
