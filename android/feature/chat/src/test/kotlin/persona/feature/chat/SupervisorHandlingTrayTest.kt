package persona.feature.chat

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Interaction
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TasksStore

/**
 * Verifies supervisor-held task card grouping, "Supervisor handling" label in In progress,
 * and non-triggering of Needs you auto-open (#17453, #18154).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class SupervisorHandlingTrayTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val at = "2026-11-28T10:00:00Z"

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

    private fun hostFor(
        todo: Todo,
        session: Session,
        pending: List<Interaction>,
    ): AssistantTaskHost {
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = listOf(todo)
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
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
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val tasks = TasksStore(api, connection, scope).also {
            it.mainConversation.value = "main"
            it.load("main")
            it.reloadTodos()
        }
        return AssistantTaskHost(
            tasks, "main", listOf(session), { "Computer" }, {}, {}, {},
            pending = pending,
            sheet = mutableStateOf(null),
        )
    }

    @Test
    fun `supervisor-held task stays in In progress with Supervisor handling label and does not auto-open Needs you`() {
        val store = AppStyleStore(rule.activity).apply { setNeedsYouAutoOpen(true) }
        val worker = Session(machineId = "box", sessionId = "worker", title = "Worker", cwd = "/demo", state = "needs_you", status = "blocked", updatedAt = at)
        val todo = Todo(
            id = "t-held",
            title = "Deploy staging",
            origin = "main",
            createdAt = at,
            updatedAt = at,
            agents = listOf(TodoAgent(machineId = "box", sessionId = "worker", linkedAt = at)),
        )
        val held = Interaction(id = "ix-held", machineId = "box", sessionId = "worker", kind = "permission", delegating = true, createdAt = at)
        val host = hostFor(todo, worker, listOf(held))
        val trayState = AssistantTrayState()

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, listOf(held), emptyList(), { 480.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Must NOT auto-open Needs you when only supervisor-held cards exist
        assertNull(trayState.expanded)

        // Open In progress tray and confirm "Supervisor handling" is rendered
        rule.onNodeWithTag("assistant-entry-running").performClick()
        rule.waitForIdle()
        assertEquals(AssistantTray.Running, trayState.expanded)
        rule.onNodeWithText("Deploy staging", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Supervisor handling", useUnmergedTree = true).assertIsDisplayed()
    }

    @Test
    fun `escalated or owner-actionable card enters Needs you and triggers auto-open when enabled`() {
        val store = AppStyleStore(rule.activity).apply { setNeedsYouAutoOpen(true) }
        val worker = Session(machineId = "box", sessionId = "worker", title = "Worker", cwd = "/demo", state = "needs_you", status = "blocked", updatedAt = at)
        val todo = Todo(
            id = "t-owner",
            title = "Approve release",
            origin = "main",
            createdAt = at,
            updatedAt = at,
            agents = listOf(TodoAgent(machineId = "box", sessionId = "worker", linkedAt = at)),
        )
        val ownerCard = Interaction(id = "ix-owner", machineId = "box", sessionId = "worker", kind = "permission", delegating = false, createdAt = at)
        val host = hostFor(todo, worker, listOf(ownerCard))
        val trayState = AssistantTrayState()

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, listOf(ownerCard), emptyList(), { 480.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        assertEquals(AssistantTray.NeedsYou, trayState.expanded)
    }
}
