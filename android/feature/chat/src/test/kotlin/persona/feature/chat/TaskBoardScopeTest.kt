package persona.feature.chat

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.PlanTask
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskProgress
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AssistantTrayTokens
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TasksStore
import java.time.Instant

/**
 * Task board ("All") scope and count parity with [persona.core.domain.tasks.assistantEntries] and web
 * `taskInConversation`: main watches every task, topic conversations watch originated and supervised tasks,
 * and the tray's "All N" count matches the board's rendered rows.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class TaskBoardScopeTest {
    @get:Rule val rule = createComposeRule()

    private class FakeTasksApi(
        private val todos: List<Todo>,
        private val mainId: String? = "main",
        private val planList: List<TaskPlan> = emptyList(),
    ) : TasksApi {
        override suspend fun todos() = todos
        override suspend fun feed(conversation: String, since: String?) = FeedResponse(emptyList(), plans = planList.associateBy { it.id })
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = mainId
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private fun storeOf(
        todos: List<Todo>,
        mainId: String? = "main",
        plans: List<TaskPlan> = emptyList(),
    ): TasksStore = TasksStore(FakeTasksApi(todos, mainId, plans), FakeConnection(), CoroutineScope(Dispatchers.Unconfined)).apply {
        reloadTodos()
        mainConversation.value = mainId
        if (plans.isNotEmpty()) load(plans.first().conversation)
    }

    @Test
    fun mainConversationWatchesEveryTaskRegardlessOfOriginOrSupervisor() {
        val fromMain = Todo("t-main", "Prepare weekly summary", origin = "main")
        val fromTopic = Todo("t-topic", "Review migration checklist", origin = "topic-a")
        val transferred = Todo(
            "t-transferred",
            "Audit cache limits",
            origin = "topic-a",
            supervision = Supervision(supervisor = "topic-b", state = "accepted"),
        )
        val manual = Todo("t-manual", "Update local handbook", origin = null)
        val all = listOf(fromMain, fromTopic, transferred, manual)

        assertEquals(
            listOf("t-main", "t-topic", "t-transferred", "t-manual"),
            conversationTaskBoardTodos(all, conversation = "main", main = "main").map { it.id },
        )
    }

    @Test
    fun topicConversationIncludesOriginatedAndSupervisedTasksAndTracksHandoff() {
        val originated = Todo("t-origin", "Draft release notes", origin = "topic-a")
        val supervisedFromMain = Todo(
            "t-from-main",
            "Check database indexes",
            origin = "main",
            supervision = Supervision(supervisor = "topic-a", state = "accepted"),
        )
        val handedToTopicB = Todo(
            "t-handed",
            "Verify backup restore",
            origin = "topic-a",
            supervision = Supervision(supervisor = "topic-b", state = "accepted"),
        )
        val unrelated = Todo(
            "t-other",
            "Refactor log parser",
            origin = "topic-c",
            supervision = Supervision(supervisor = "topic-c", state = "accepted"),
        )
        val all = listOf(originated, supervisedFromMain, handedToTopicB, unrelated)

        assertEquals(
            listOf("t-origin", "t-from-main", "t-handed"),
            conversationTaskBoardTodos(all, conversation = "topic-a", main = "main").map { it.id },
        )
        assertEquals(
            listOf("t-handed"),
            conversationTaskBoardTodos(all, conversation = "topic-b", main = "main").map { it.id },
        )
        assertEquals(
            listOf("t-other"),
            conversationTaskBoardTodos(all, conversation = "topic-c", main = "main").map { it.id },
        )

        // Handoff to topic-c moves supervisor membership from topic-b to topic-c.
        val rehanded = all.map {
            if (it.id == "t-handed") it.copy(supervision = Supervision(supervisor = "topic-c", state = "accepted")) else it
        }
        assertEquals(
            emptyList<String>(),
            conversationTaskBoardTodos(rehanded, conversation = "topic-b", main = "main").map { it.id },
        )
        assertEquals(
            listOf("t-handed", "t-other"),
            conversationTaskBoardTodos(rehanded, conversation = "topic-c", main = "main").map { it.id },
        )
    }

    @Test
    fun blankOrNullMainDoesNotWidenScopeToAllTasks() {
        val own = Todo("t-own", "Check staging logs", origin = "topic-a")
        val supervised = Todo(
            "t-sup",
            "Inspect worker queue",
            origin = "main",
            supervision = Supervision(supervisor = "topic-a", state = "accepted"),
        )
        val other = Todo("t-other", "Clean temp directory", origin = "topic-b")
        val all = listOf(own, supervised, other)

        assertEquals(
            listOf("t-own", "t-sup"),
            conversationTaskBoardTodos(all, conversation = "topic-a", main = null).map { it.id },
        )
        assertEquals(
            listOf("t-own", "t-sup"),
            conversationTaskBoardTodos(all, conversation = "topic-a", main = "   ").map { it.id },
        )
    }

    @Test
    fun trayProgressIncludesSupervisedTaskInTopicConversation() {
        val now = Instant.now()
        val worker = Session(
            machineId = "box",
            sessionId = "worker-1",
            title = "Run schema verification",
            cwd = "/work/app",
            state = "working",
            status = "working",
        )
        val supervised = Todo(
            id = "t-sup",
            title = "Run schema verification",
            origin = "main",
            createdAt = now.minusSeconds(300).toString(),
            updatedAt = now.minusSeconds(60).toString(),
            agents = listOf(TodoAgent("box", "worker-1", cwd = "/work/app")),
            supervision = Supervision(
                supervisor = "topic-a",
                state = "accepted",
                progress = TaskProgress("progress", step = 2, steps = 4, text = "Validating constraints", at = now.toString()),
            ),
        )
        val store = storeOf(listOf(supervised), mainId = "main")
        val host = AssistantTaskHost(store, "topic-a", listOf(worker), { it }, {}, {}, {})

        val rows = trayProgress(listOf(supervised), emptyList(), host, everyTodo = false)
        assertEquals(listOf("t-sup"), rows.map { it.todo?.id })
        assertEquals("Validating constraints", rows.single().text)
        assertEquals(2, rows.single().completed)
        assertEquals(4, rows.single().total)
    }

    @Test
    fun mainBoardShowsEveryConversationTaskAndMatchesAllCountExcludingUnstartedPlans() {
        val now = Instant.now()
        val shelvedAt = now.minusSeconds(72 * 3600).toString()
        val workerMain = Session("box", "s-main", title = "Build export pipeline", cwd = "/work/app", state = "working", status = "working")
        val workerTopic = Session("box", "s-topic", title = "Audit API pagination", cwd = "/work/api", state = "working", status = "working")
        val standalone = Session("box", "s-manual", title = "Inspect benchmark run", cwd = "/work/bench", state = "working", status = "working")
        val todos = listOf(
            Todo("t-main", "Build export pipeline", origin = "main", createdAt = now.minusSeconds(600).toString(),
                updatedAt = now.minusSeconds(60).toString(), agents = listOf(TodoAgent("box", "s-main", cwd = "/work/app"))),
            Todo("t-topic", "Audit API pagination", origin = "topic-a", createdAt = now.minusSeconds(500).toString(),
                updatedAt = now.minusSeconds(30).toString(), agents = listOf(TodoAgent("box", "s-topic", cwd = "/work/api"))),
            Todo("t-shelved", "Archive legacy snapshots", origin = "topic-b", createdAt = shelvedAt, updatedAt = shelvedAt),
        )
        val unstartedPlan = TaskPlan(
            id = "plan-open",
            conversation = "main",
            tasks = listOf(
                PlanTask("Unstarted step one", prompt = "Do step one", machine = "box", cwd = "/work/app"),
                PlanTask("Unstarted step two", prompt = "Do step two", machine = "box", cwd = "/work/app"),
            ),
            state = "open",
        )
        val store = storeOf(todos, mainId = "main", plans = listOf(unstartedPlan))

        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val sheet = remember { mutableStateOf<TaskSheet?>(null) }
                val trayState = remember { AssistantTrayState().apply { expanded = AssistantTray.Running } }
                val host = AssistantTaskHost(store, "main", listOf(workerMain, workerTopic, standalone), { it }, {}, {}, {}, sheet = sheet)
                Column {
                    AssistantTrays(
                        host = host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { AssistantTrayTokens.maximumHeight },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
                AssistantTaskSheets(host)
            }
        }
        rule.mainClock.advanceTimeBy(1_000)
        rule.waitForIdle()

        // 3 todos (from main, topic-a, topic-b) + 1 standalone agent = 4; unstarted open plan tasks are not counted.
        rule.onNodeWithText("All 4").assertIsDisplayed()

        // Tapping the shelved shortcut opens the board with the shelved topic task visible.
        rule.onNodeWithTag("assistant-tray-shelved").performClick()
        rule.mainClock.advanceTimeBy(1_500)
        rule.waitForIdle()

        val inBoard = hasAnyAncestor(isDialog())
        rule.onNode(hasText("Build export pipeline") and inBoard).assertExists()
        rule.onNode(hasText("Audit API pagination") and inBoard).assertExists()
        rule.onNode(hasText("Archive legacy snapshots") and inBoard).assertExists()
        rule.onNode(hasText("Inspect benchmark run") and inBoard).assertExists()
        rule.onNode(hasText("Unstarted step one") and inBoard).assertDoesNotExist()
    }

    @Test
    fun topicBoardShowsTransferredSupervisedTasksAndMatchesAllCount() {
        val now = Instant.now()
        val shelvedAt = now.minusSeconds(72 * 3600).toString()
        val worker = Session("box", "s-sup", title = "Migrate search index", cwd = "/work/search", state = "working", status = "working")
        val todos = listOf(
            Todo(
                id = "t-sup-running",
                title = "Migrate search index",
                origin = "main",
                createdAt = now.minusSeconds(400).toString(),
                updatedAt = now.minusSeconds(60).toString(),
                agents = listOf(TodoAgent("box", "s-sup", cwd = "/work/search")),
                supervision = Supervision(supervisor = "topic-a", state = "accepted"),
            ),
            Todo(
                id = "t-sup-shelved",
                title = "Trim stale telemetry tables",
                origin = "main",
                createdAt = shelvedAt,
                updatedAt = shelvedAt,
                supervision = Supervision(supervisor = "topic-a", state = "accepted"),
            ),
            Todo(
                id = "t-unrelated",
                title = "Unrelated topic work",
                origin = "topic-b",
                createdAt = now.minusSeconds(200).toString(),
                updatedAt = now.minusSeconds(20).toString(),
            ),
        )
        val store = storeOf(todos, mainId = "main")

        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val sheet = remember { mutableStateOf<TaskSheet?>(null) }
                val trayState = remember { AssistantTrayState().apply { expanded = AssistantTray.Running } }
                val host = AssistantTaskHost(store, "topic-a", listOf(worker), { it }, {}, {}, {}, sheet = sheet)
                Column {
                    AssistantTrays(
                        host = host,
                        state = trayState,
                        requests = emptyList(),
                        inbox = emptyList(),
                        maximumHeight = { AssistantTrayTokens.maximumHeight },
                        busy = false,
                        enabled = true,
                        onApprove = {},
                        onReview = {},
                        onSend = {},
                    )
                }
                AssistantTaskSheets(host)
            }
        }
        rule.mainClock.advanceTimeBy(1_000)
        rule.waitForIdle()

        rule.onNodeWithText("All 2").assertIsDisplayed()
        rule.onNodeWithTag("assistant-task-board").performClick()
        rule.mainClock.advanceTimeBy(1_500)
        rule.waitForIdle()

        val inBoard = hasAnyAncestor(isDialog())
        rule.onNode(hasText("Migrate search index") and inBoard).assertExists()
        rule.onNode(hasText("Trim stale telemetry tables") and inBoard).assertExists()
        rule.onNode(hasText("Unrelated topic work") and inBoard).assertDoesNotExist()
        rule.onNode(hasText("No tasks yet") and inBoard).assertDoesNotExist()
    }
}
