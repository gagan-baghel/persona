package persona.feature.chat

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.AssistantTrayEvent
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskProgress
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayEntries
import persona.core.contracts.generated.ConversationTrayEntry
import persona.core.contracts.generated.ConversationTrayEpoch
import persona.core.contracts.generated.ConversationTrayRow
import persona.core.contracts.generated.ConversationTrayRowKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TasksStore

/**
 * End-to-end Compose UI tests verifying that Android's unified In progress tray (#31835) reads the
 * hub's server-ordered, server-counted `tray` / `assistant_tray` (#25810, #26144), folds subtasks
 * under their server-assigned `root` with direct task & agent navigation (#25173), enforces monotonic
 * `(epoch, rev)` updates, and falls back gracefully on older hubs without `tray`.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class AssistantRunningServerTrayTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val nowIso = Instant.now().toString()

    @Before
    fun setUp() {
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @After
    fun tearDown() {
        scope.cancel()
        rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun row(key: String, root: String? = null, uncounted: Boolean? = null): ConversationTrayRow =
        ConversationTrayRow(
            key = ConversationTrayRowKey(key),
            root = root?.let(::ConversationTrayRowKey),
            uncounted = uncounted,
        )

    private fun serverTray(
        n: Int,
        rows: List<ConversationTrayRow> = emptyList(),
        shelved: List<ConversationTrayRow>? = null,
        rev: Int = 1,
        epoch: String = "e1",
    ): ConversationTray = ConversationTray(
        epoch = ConversationTrayEpoch(epoch),
        rev = rev,
        asOf = 1796000000000L,
        entries = ConversationTrayEntries(
            running = ConversationTrayEntry(
                n = n,
                rows = rows.ifEmpty { null },
                shelved = shelved?.ifEmpty { null },
            ),
        ),
    )

    private data class Harness(
        val host: AssistantTaskHost,
        val events: MutableSharedFlow<ServerEvent>,
        val openedAgents: MutableList<SessionKey>,
    )

    private fun harnessFor(
        todos: List<Todo>,
        sessions: List<Session>,
        initialTray: ConversationTray?,
    ): Harness {
        val openedAgents = mutableListOf<SessionKey>()
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(
                if (initialTray != null) setOf("assistant_tray") else emptySet(),
            )
            override suspend fun todos(): List<Todo> = todos
            override suspend fun feed(conversation: String, since: String?): FeedResponse =
                FeedResponse(tray = initialTray)
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun answerTaskStart(todoId: String, choice: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String = "main"
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        val events = MutableSharedFlow<ServerEvent>()
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = events
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val tasks = TasksStore(api, connection, scope).also {
            it.mainConversation.value = "main"
            it.load("main")
            it.reloadTodos()
        }
        val host = AssistantTaskHost(
            tasks = tasks,
            conversation = "main",
            sessions = sessions,
            machineName = { "MacBook" },
            onOpen = { openedAgents += it },
            onError = {},
            say = {},
            pending = emptyList(),
            sheet = mutableStateOf(null),
        )
        return Harness(host, events, openedAgents)
    }

    @Test
    fun serverTrayDrivesCountOrderRootFoldedSubtasksAndDirectSubtaskAgentNavigation() {
        val workerA = Session("box", "w-a", title = "API worker", state = "working", status = "working", activity = "Implementing tray decoder", updatedAt = nowIso)
        val workerB = Session("box", "w-b", title = "UI worker", state = "working", status = "working", activity = "Wiring Compose fold", updatedAt = nowIso)
        val manualAgent = Session("box", "m-free", title = "Standalone explorer", state = "working", status = "working", activity = "Checking logs", updatedAt = nowIso)

        val rootTask = Todo(id = "t-root", title = "Ship conversation tray", origin = "main", createdAt = nowIso, updatedAt = nowIso)
        val subDone = Todo(id = "t-sub-done", title = "Generate wire schema", partOf = "t-root", origin = "main", doneAt = nowIso, createdAt = nowIso, updatedAt = nowIso)
        val subA = Todo(
            id = "t-sub-a",
            title = "Decode server tray payload",
            partOf = "t-root",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-a", title = "API worker", linkedAt = nowIso)),
            supervision = Supervision(progress = TaskProgress(text = "Streaming tray decoder ready")),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val subB = Todo(
            id = "t-sub-b",
            title = "Fold subtasks in In progress",
            partOf = "t-root",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-b", title = "UI worker", linkedAt = nowIso)),
            supervision = Supervision(progress = TaskProgress(text = "Testing 360dp disclosure")),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val uncountedTask = Todo(id = "t-uncounted", title = "Water office plants", origin = "main", createdAt = nowIso, updatedAt = nowIso)

        // Hub tray orders manual agent BEFORE t-root (reversing local default order where tasks precede agents),
        // folds subA and subB under t-root, marks t-uncounted uncounted, and reports n = 2.
        val initialTray = serverTray(
            n = 2,
            rev = 2,
            rows = listOf(
                row("agent:box/m-free"),
                row("task:t-sub-a", root = "task:t-root"),
                row("task:t-root"),
                row("task:t-sub-b", root = "task:t-root"),
                row("task:t-uncounted", uncounted = true),
            ),
        )
        val harness = harnessFor(
            todos = listOf(rootTask, subDone, subA, subB, uncountedTask),
            sessions = listOf(workerA, workerB, manualAgent),
            initialTray = initialTray,
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host = harness.host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { 560.dp },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // 1. Unified single list (no Overview / Details mode switch).
        assertTrue(rule.onAllNodesWithTag("assistant-running-mode-toggle").fetchSemanticsNodes().isEmpty())

        // 2. Capsule badge and tray header both display hub count 2 (not 4 raw tasks).
        rule.onAllNodes(hasText("2") and hasAnyAncestor(hasTestTag("assistant-entry-running")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText("2 items", useUnmergedTree = true).assertIsDisplayed()

        // 3. Server order preserved: manual agent sits above t-root; folded subtasks are NOT top-level rows.
        val agentTop = rule.onNodeWithTag("assistant-agent-m-free").fetchSemanticsNode().boundsInRoot.top
        val rootTop = rule.onNodeWithTag("assistant-progress-todo:t-root").fetchSemanticsNode().boundsInRoot.top
        assertTrue("Server order must place manual agent above t-root ($agentTop < $rootTop)", agentTop < rootTop)
        assertTrue(rule.onAllNodesWithTag("assistant-progress-todo:t-sub-a").fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithTag("assistant-progress-todo:t-sub-b").fetchSemanticsNodes().isEmpty())

        // 4. Uncounted row folds into Not started section.
        rule.onNodeWithTag("assistant-running-not-started-header").assertIsDisplayed()

        // 5. Collapsed root row shows subtask count (1/3) and expands in place on tap.
        rule.onNodeWithText("Subtasks 1/3", substring = true, useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-progress-todo:t-root").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-row-steps-t-root").assertIsDisplayed()
        rule.onNodeWithTag("assistant-row-step-t-sub-a").assertIsDisplayed()
        rule.onNodeWithTag("assistant-row-step-t-sub-b").assertIsDisplayed()

        // 6. Tapping a subtask row opens its task details; tapping its Agent button opens its Agent session directly.
        rule.onNodeWithTag("assistant-row-step-t-sub-a").performClick()
        rule.waitForIdle()
        assertEquals(TaskSheet.Task("t-sub-a"), harness.host.sheet.value)

        rule.onNodeWithTag("assistant-row-step-agent-t-sub-b").performClick()
        rule.waitForIdle()
        assertEquals(listOf(SessionKey("box", "w-b")), harness.openedAgents)

        // 7. Out-of-order assistant_tray event (lower rev=1 in same epoch) is ignored.
        runBlocking {
            harness.events.emit(
                AssistantTrayEvent(
                    conversation = "main",
                    tray = serverTray(n = 9, rev = 1, epoch = "e1", rows = listOf(row("task:t-root"))),
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithText("2 items", useUnmergedTree = true).assertIsDisplayed()

        // 8. Collapse t-root, emit newer rev=3 event reordering t-root above manual agent, and verify live update.
        rule.onNodeWithTag("assistant-progress-todo:t-root").performClick()
        rule.waitForIdle()
        runBlocking {
            harness.events.emit(
                AssistantTrayEvent(
                    conversation = "main",
                    tray = serverTray(
                        n = 3,
                        rev = 3,
                        epoch = "e1",
                        rows = listOf(
                            row("task:t-root"),
                            row("task:t-sub-a", root = "task:t-root"),
                            row("task:t-sub-b", root = "task:t-root"),
                            row("agent:box/m-free"),
                        ),
                    ),
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithText("3 items", useUnmergedTree = true).assertIsDisplayed()
        val reorderedRootTop = rule.onNodeWithTag("assistant-progress-todo:t-root").fetchSemanticsNode().boundsInRoot.top
        val reorderedAgentTop = rule.onNodeWithTag("assistant-agent-m-free").fetchSemanticsNode().boundsInRoot.top
        assertTrue("Updated server order must place t-root above manual agent", reorderedRootTop < reorderedAgentTop)
    }

    @Test
    fun workingSubtaskUnderShelvedParentStaysVisibleInRunningTray() {
        val staleIso = Instant.now().minusSeconds(60 * 3600L).toString()
        val childWorker = Session("box", "w-new", title = "Fresh worker", state = "working", status = "working", activity = "Running tests", updatedAt = nowIso)
        val staleParent = Todo(id = "t-old", title = "Old exploration", origin = "main", createdAt = staleIso, updatedAt = staleIso)
        val activeChild = Todo(
            id = "t-new",
            title = "New follow-up lead",
            partOf = "t-old",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-new", linkedAt = nowIso)),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        // Server fixture `a_working_step_under_a_stale_parent`: root is shelved, child is running, n = 1.
        val tray = serverTray(
            n = 1,
            rev = 1,
            rows = listOf(row("task:t-new", root = "task:t-old")),
            shelved = listOf(row("task:t-old")),
        )
        val harness = harnessFor(
            todos = listOf(staleParent, activeChild),
            sessions = listOf(childWorker),
            initialTray = tray,
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host = harness.host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { 560.dp },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("1 item", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-progress-todo:t-new").assertIsDisplayed()
        rule.onNodeWithTag("assistant-tray-shelved").assertIsDisplayed()
    }

    @Test
    fun olderHubWithoutTrayFallsBackGracefullyToLocalProjection() {
        val worker = Session("box", "w-legacy", title = "Legacy worker", state = "working", status = "working", updatedAt = nowIso)
        val parent = Todo(id = "t-parent", title = "Legacy parent", origin = "main", createdAt = nowIso, updatedAt = nowIso)
        val child = Todo(
            id = "t-child",
            title = "Legacy subtask",
            partOf = "t-parent",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-legacy", linkedAt = nowIso)),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val harness = harnessFor(
            todos = listOf(parent, child),
            sessions = listOf(worker),
            initialTray = null,
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host = harness.host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { 560.dp },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Graceful fallback: local root folding yields 1 top-level row and 1 item count with no errors.
        rule.onAllNodes(hasText("1") and hasAnyAncestor(hasTestTag("assistant-entry-running")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText("1 item", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-progress-todo:t-parent").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-row-step-t-child").assertIsDisplayed()
    }

    @Test
    fun notStartedParentRowTogglesChevronBetweenCollapsedAndExpanded() {
        val parent = Todo(id = "t-garden", title = "Tidy the garden", origin = "main", createdAt = nowIso, updatedAt = nowIso)
        val child = Todo(
            id = "t-seeds",
            title = "Buy seeds",
            partOf = "t-garden",
            origin = "main",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val tray = serverTray(
            n = 0,
            rev = 1,
            rows = listOf(
                row("task:t-garden", uncounted = true),
                row("task:t-seeds", root = "task:t-garden", uncounted = true),
            ),
        )
        val harness = harnessFor(
            todos = listOf(parent, child),
            sessions = emptyList(),
            initialTray = tray,
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host = harness.host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { 560.dp },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Open Not started section -> parent starts collapsed with disclosure chevron.
        rule.onNodeWithTag("assistant-running-not-started-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-not-started-t-garden").assertIsDisplayed()
        rule.onNodeWithTag("assistant-not-started-chevron-collapsed-t-garden", useUnmergedTree = true).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("assistant-row-steps-t-garden").fetchSemanticsNodes().isEmpty())

        // Tap parent -> expands subtasks and switches chevron to PersonaIcons.expand.
        rule.onNodeWithTag("assistant-not-started-t-garden").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-not-started-chevron-expanded-t-garden", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-row-steps-t-garden").assertIsDisplayed()
        rule.onNodeWithTag("assistant-row-step-t-seeds").assertIsDisplayed()

        // Tap parent again -> collapses subtasks and switches chevron back to PersonaIcons.disclosure.
        rule.onNodeWithTag("assistant-not-started-t-garden").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-not-started-chevron-collapsed-t-garden", useUnmergedTree = true).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("assistant-row-steps-t-garden").fetchSemanticsNodes().isEmpty())
    }
}
