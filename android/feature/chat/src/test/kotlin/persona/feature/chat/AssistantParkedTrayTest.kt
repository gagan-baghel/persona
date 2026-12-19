package persona.feature.chat

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.test.swipeUp
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.Year
import java.time.ZoneId
import kotlinx.coroutines.CompletableDeferred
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
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TaskWatchUnsupportedException
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitContact
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitPRBlocker
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchFailure
import persona.core.contracts.generated.TodoWaitWatchFailureCode
import persona.core.contracts.generated.TodoWaitWatchObservation
import persona.core.contracts.generated.TodoWaitWatchResult
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class AssistantParkedTrayTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val nowInstant = Instant.now()
    private val nowIso = nowInstant.toString()
    private val currentYear = Year.now(ZoneId.systemDefault()).value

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
        todos: List<Todo>,
        sessions: List<Session> = emptyList(),
        onCheckWatch: (suspend (String, String) -> Unit)? = null,
        onStopWatch: (suspend (String, String) -> Unit)? = null,
    ): AssistantTaskHost {
        val currentTodos = mutableStateOf(todos)
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = currentTodos.value
            override suspend fun checkTaskWatch(todoId: String, parkAt: String) {
                onCheckWatch?.invoke(todoId, parkAt) ?: super.checkTaskWatch(todoId, parkAt)
            }
            override suspend fun stopTaskWatch(todoId: String, parkAt: String) {
                onStopWatch?.invoke(todoId, parkAt) ?: super.stopTaskWatch(todoId, parkAt)
            }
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
            tasks = tasks,
            conversation = "main",
            sessions = sessions,
            machineName = { "Computer" },
            onOpen = {},
            onError = {},
            say = {},
            pending = emptyList(),
            sheet = mutableStateOf(null),
        )
    }

    @Test
    fun `parked tray separates parked count from running, folds personal not-started tasks, and renders across all styles`() {
        val worker = Session("m1", "s-work", title = "Worker", state = "working", status = "working", updatedAt = nowIso)
        val active = Todo(
            id = "t-active",
            title = "Ship feature",
            origin = "main",
            agents = listOf(TodoAgent("m1", "s-work", linkedAt = nowIso)),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val personal = Todo(
            id = "t-personal",
            title = "Renew passport",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val parkedDate = Todo(
            id = "t-parked-date",
            title = "Recheck canary rollout",
            origin = "main",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "$currentYear-12-08 00:06"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val parkedReply = Todo(
            id = "t-parked-reply",
            title = "Confirm contract terms",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.PersonReply,
                waitingOn = "Alex",
                wakeCondition = "Alex replies by email",
                contact = TodoWaitContact(channel = "email", sender = "Persona", request = "Please confirm the timeline"),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val host = hostFor(listOf(active, personal, parkedDate, parkedReply), listOf(worker))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState()
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                        backgroundRecords = true, onBackground = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // In progress badge counts only active task (1), excluding parked (2) and untouched personal task (1)
        rule.onAllNodes(hasText("1") and hasAnyAncestor(hasTestTag("assistant-entry-running")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onAllNodes(hasText("2") and hasAnyAncestor(hasTestTag("assistant-entry-parked")), useUnmergedTree = true)
            .assertCountEquals(1)

        // Open In progress: untouched personal task is folded under Not started · 1, Background records preserved
        rule.onNodeWithTag("assistant-entry-running").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-running-not-started-header").assertIsDisplayed()
        rule.onNodeWithText("Not started \u00b7 1", useUnmergedTree = true).assertIsDisplayed()
        rule.onAllNodesWithTag("assistant-not-started-t-personal").assertCountEquals(0)
        rule.onNodeWithTag("assistant-running-not-started-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-not-started-t-personal").assertIsDisplayed()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-tray-background"))
        rule.onNodeWithTag("assistant-tray-background").assertIsDisplayed()

        // Open Parked across Glass / Brief / Board (light & dark) and verify natural wait summaries & details toggle
        rule.onNodeWithTag("assistant-entry-parked").performClick()
        rule.waitForIdle()
        assertEquals(AssistantTray.Parked, trayState.expanded)
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            style = s
            dark = d
            rule.waitForIdle()
            rule.onNodeWithTag("assistant-tray-parked").assertIsDisplayed()
            rule.onNodeWithText("2 items", useUnmergedTree = true).assertIsDisplayed()
            rule.onNodeWithText("Auto-recheck Dec 8, 00:06", substring = true, useUnmergedTree = true).assertIsDisplayed()
            rule.onNodeWithText("Waiting on Alex to reply", substring = true, useUnmergedTree = true).assertIsDisplayed()
        }

        // Expand wait details independently on the reply row
        rule.onAllNodesWithTag("assistant-parked-wait-details-t-parked-reply").assertCountEquals(0)
        rule.onNodeWithTag("assistant-parked-wait-toggle-t-parked-reply").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-wait-details-t-parked-reply").assertIsDisplayed()
        rule.onNodeWithText("Wakes when: Alex replies by email", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Please confirm the timeline", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-parked-wait-toggle-t-parked-reply").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-parked-wait-details-t-parked-reply").assertCountEquals(0)
    }

    @Test
    fun `parked tray folds part_of subtasks under parent by default, keeps orphans top-level, enforces 48dp touch floor, and guards cycles`() {
        val parent = Todo(
            id = "p-parent",
            title = "Release Android v3",
            origin = "main",
            prUrl = "https://github.com/org/repo/pull/123",
            wait = TodoWait(
                kind = TodoWaitKind.PrMerge,
                waitingOn = "PR #123",
                since = nowInstant.minusSeconds(48 * 3600).toString(),
                prBlockers = listOf(TodoWaitPRBlocker.ReviewRequired),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val middleRunning = Todo(
            id = "p-mid",
            title = "Intermediate non-parked milestone",
            origin = "main",
            partOf = "p-parent",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val directChild = Todo(
            id = "p-child",
            title = "Wait on legal sign-off",
            origin = "main",
            partOf = "p-parent",
            wait = TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Legal", since = nowInstant.minusSeconds(24 * 3600).toString()),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val grandChild = Todo(
            id = "p-grandchild",
            title = "Wait on store review",
            origin = "main",
            partOf = "p-mid",
            wait = TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "Play Store", since = nowInstant.minusSeconds(8 * 3600).toString()),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val orphanChild = Todo(
            id = "p-orphan",
            title = "Orphan parked child",
            origin = "main",
            partOf = "non-parked-parent",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "$currentYear-12-09 09:00", since = nowInstant.minusSeconds(30 * 3600).toString()),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val selfCycle = Todo(
            id = "p-self",
            title = "Self-referencing parked task",
            origin = "main",
            partOf = "p-self",
            supervision = Supervision(state = "parked"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val host = hostFor(listOf(parent, middleRunning, directChild, grandChild, orphanChild, selfCycle))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 640.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Parked counts one per tree, as the web counts roots: the parent (its idle intermediate p-mid, child and grandchild
        // folded under it), the orphan and the self-cycle
        rule.onAllNodes(hasText("3") and hasAnyAncestor(hasTestTag("assistant-entry-parked")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText("3 items", useUnmergedTree = true).assertIsDisplayed()

        // Parent renders with PR marker, natural merge copy, and collapsed "2 subtasks" toggle (>= 48dp touch floor)
        rule.onNodeWithTag("assistant-parked-row-p-parent").assertIsDisplayed()
        rule.onNodeWithTag("assistant-parked-pr-p-parent", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("PR #123", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Waiting for PR #123 to merge", substring = true, useUnmergedTree = true).assertIsDisplayed()
        val toggle = rule.onNodeWithTag("assistant-parked-subtasks-toggle-p-parent")
        toggle.assertIsDisplayed()
        rule.onNodeWithText("3 subtasks", useUnmergedTree = true).assertIsDisplayed()
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        val collapsedNode = toggle.fetchSemanticsNode()
        assertTrue("Subtasks toggle must satisfy 48dp minimum touch height", collapsedNode.boundsInRoot.height >= minTouchPx - 1f)
        assertEquals("Collapsed", collapsedNode.config.getOrNull(SemanticsProperties.StateDescription))

        // Direct child & grandchild are folded away by default; orphan and self-cycle stay top-level
        rule.onAllNodesWithTag("assistant-parked-subtasks-p-parent").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-parked-row-p-child").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-parked-row-p-grandchild").assertCountEquals(0)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-parked-row-p-orphan"))
        rule.onNodeWithTag("assistant-parked-row-p-orphan").assertIsDisplayed()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-parked-row-p-self"))
        rule.onNodeWithTag("assistant-parked-row-p-self").assertIsDisplayed()

        // Expand folded subtasks on parent card and verify nested child + grandchild render and open on tap
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-parked-subtasks-toggle-p-parent"))
        toggle.performClick()
        rule.waitForIdle()
        assertEquals("Expanded", toggle.fetchSemanticsNode().config.getOrNull(SemanticsProperties.StateDescription))
        rule.onNodeWithTag("assistant-parked-subtasks-p-parent").assertIsDisplayed()
        rule.onNodeWithTag("assistant-parked-row-p-child").assertIsDisplayed()
        rule.onNodeWithText("Waiting on Legal to reply", substring = true, useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-parked-row-p-grandchild").assertIsDisplayed()
        rule.onNodeWithText("Waiting on Play Store", substring = true, useUnmergedTree = true).assertIsDisplayed()
        // the idle milestone between them waits with its parked parent, not as an In progress row (no wait start: last)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-parked-row-p-mid"))
        rule.onNodeWithTag("assistant-parked-row-p-mid").assertIsDisplayed()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-parked-row-p-child"))

        // Tapping a nested subtask opens that task
        rule.onNodeWithText("Wait on legal sign-off", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(TaskSheet.Task("p-child"), host.sheet.value)

        // Collapsing hides nested subtasks again
        toggle.performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-parked-subtasks-p-parent").assertCountEquals(0)
    }

    @Test
    fun `emptied parked tray stays reachable while open and renders empty state`() {
        val host = hostFor(emptyList())
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true, style = AppStyle.Brief) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 540.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("assistant-entry-parked").assertIsDisplayed()
        rule.onNodeWithTag("assistant-tray-parked").assertIsDisplayed()
        rule.onNodeWithText("0 items", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("No tasks parked", useUnmergedTree = true).assertIsDisplayed()
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w400dp-h900dp")
    fun `parked tray renders natural Chinese wait copy and subtask toggle`() {
        val parent = Todo(
            id = "zh-parent",
            title = "Canary rollout",
            origin = "main",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "$currentYear-12-08 00:06"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val child = Todo(
            id = "zh-child",
            title = "Confirm contract",
            origin = "main",
            partOf = "zh-parent",
            wait = TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val host = hostFor(listOf(parent, child))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // "\u6682\u7f13" = Parked; "12\u67088\u65e5 00:06 \u81ea\u52a8\u590d\u67e5" = Auto-recheck Dec 8, 00:06
        rule.onAllNodes(hasText("\u6682\u7f13") and hasAnyAncestor(hasTestTag("assistant-entry-parked")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText("12\u67088\u65e5 00:06 \u81ea\u52a8\u590d\u67e5", substring = true, useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("\u542b 1 \u9879\u5b50\u4efb\u52a1", useUnmergedTree = true).assertIsDisplayed()

        rule.onNodeWithTag("assistant-parked-subtasks-toggle-zh-parent").performClick()
        rule.waitForIdle()
        // "\u7b49 Alex \u56de\u590d" = Waiting on Alex to reply
        rule.onNodeWithText("\u7b49 Alex \u56de\u590d", substring = true, useUnmergedTree = true).assertIsDisplayed()
    }

    @Test
    @Config(sdk = [35], qualifiers = "ja-w400dp-h900dp")
    fun `parked tray renders natural Japanese wait copy and subtask toggle`() {
        val parent = Todo(
            id = "ja-parent",
            title = "Canary rollout",
            origin = "main",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "$currentYear-12-08 00:06"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val child = Todo(
            id = "ja-child",
            title = "Confirm contract",
            origin = "main",
            partOf = "ja-parent",
            wait = TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex"),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val host = hostFor(listOf(parent, child))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // "\u4fdd\u7559" = Parked; "12\u67088\u65e5 00:06 \u306b\u81ea\u52d5\u78ba\u8a8d" = Auto-recheck Dec 8, 00:06
        rule.onAllNodes(hasText("\u4fdd\u7559") and hasAnyAncestor(hasTestTag("assistant-entry-parked")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText("12\u67088\u65e5 00:06 \u306b\u81ea\u52d5\u78ba\u8a8d", substring = true, useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("\u30b5\u30d6\u30bf\u30b9\u30af 1 \u4ef6", useUnmergedTree = true).assertIsDisplayed()

        rule.onNodeWithTag("assistant-parked-subtasks-toggle-ja-parent").performClick()
        rule.waitForIdle()
        // "Alex \u306e\u8fd4\u4fe1\u5f85\u3061" = Waiting on Alex to reply
        rule.onNodeWithText("Alex \u306e\u8fd4\u4fe1\u5f85\u3061", substring = true, useUnmergedTree = true).assertIsDisplayed()
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w400dp-h900dp")
    fun `long wait summary preserves wait age and keeps subtasks and details toggles isolated from opening task`() {
        val parent = Todo(
            id = "narrow-parent",
            title = "\u5ba2\u6237\u7aef\u540c\u6b65\u6a21\u5757\u540e\u7eed\u51b2\u523a\u4e0e\u5c01\u7248\u4ea4\u4ed8",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "\u5b63\u5ea6\u53d1\u5e03\u5c01\u7248\u7f13\u51b2\u590d\u6838\u8282\u70b9\uff08\u622a\u7a3f 12-19 09:00\uff09\u4e0e\u5b50\u5f85\u529e\u9a8c\u6536\u7ed3\u5355",
                since = nowInstant.minusSeconds(26 * 3600).toString(),
                wakeCondition = "\u5b50\u5f85\u529e\u5b8c\u6210\u9a8c\u6536\u540e\u63d0\u524d\u5173\u5355",
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val child = Todo(
            id = "narrow-child",
            title = "\u9636\u6bb5\u516d\uff1a\u516c\u5f00\u6587\u6863\u6574\u7406\u4e0e\u53d1\u5e03",
            origin = "main",
            partOf = "narrow-parent",
            wait = TodoWait(
                kind = TodoWaitKind.PersonReply,
                waitingOn = "\u8bc4\u5ba1\u786e\u8ba4",
                since = nowInstant.minusSeconds(5 * 3600).toString(),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val host = hostFor(listOf(parent, child))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Summary and independent age suffix both render on a 400dp phone without age being truncated away
        rule.onNodeWithTag("assistant-parked-summary-narrow-parent", useUnmergedTree = true).assertIsDisplayed()
        val ageNode = rule.onNodeWithTag("assistant-parked-age-narrow-parent", useUnmergedTree = true)
        ageNode.assertIsDisplayed()
        val ageBounds = ageNode.fetchSemanticsNode().boundsInRoot
        assertTrue("Wait age suffix must remain visible with non-zero width", ageBounds.width > 0f)

        // Subtasks toggle sits on title row, wait details toggle sits below it without horizontal collision
        val subtasksBounds = rule.onNodeWithTag("assistant-parked-subtasks-toggle-narrow-parent").fetchSemanticsNode().boundsInRoot
        val detailsBounds = rule.onNodeWithTag("assistant-parked-wait-toggle-narrow-parent").fetchSemanticsNode().boundsInRoot
        assertTrue(
            "Wait details toggle should sit below subtasks toggle rather than crowding the title row",
            detailsBounds.top >= subtasksBounds.bottom - 1f,
        )
        val detailsMinTouchPx = with(rule.density) { (Tokens.Size.wellXS + Tokens.Space.xs).toPx() }
        assertTrue(
            "Wait details toggle should keep a comfortable >= 32dp touch height",
            detailsBounds.height >= detailsMinTouchPx - 1f,
        )

        // Clicking subtasks toggle or wait details toggle must NOT open the task sheet
        rule.onNodeWithTag("assistant-parked-subtasks-toggle-narrow-parent").performClick()
        rule.waitForIdle()
        assertEquals(null, host.sheet.value)
        rule.onNodeWithTag("assistant-parked-wait-toggle-narrow-parent").performClick()
        rule.waitForIdle()
        assertEquals(null, host.sheet.value)
        rule.onNodeWithTag("assistant-parked-wait-details-narrow-parent").assertIsDisplayed()
        // Expanded summary flows inline with wait age in a single text block (no separate side column)
        rule.onAllNodesWithTag("assistant-parked-age-narrow-parent", useUnmergedTree = true).assertCountEquals(0)
        rule.onNodeWithTag("assistant-parked-summary-narrow-parent", useUnmergedTree = true).assertIsDisplayed()

        // Clicking the title still opens the task sheet
        rule.onNodeWithText(parent.title, useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(TaskSheet.Task("narrow-parent"), host.sheet.value)
    }

    @Test
    fun `park_watch renders full details, discloses read-only command, and supports Check now and Stop watching`() {
        val parkAt = "2026-12-13T10:00:00Z"
        val watchTodo = Todo(
            id = "t-watch",
            title = "Wait for nightly build",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "CI pipeline",
                wakeCondition = "Nightly build passes",
                until = nowInstant.plusSeconds(7200).toString(),
                watch = TodoWaitWatch(
                    parkAt = parkAt,
                    machine = "build-box",
                    command = "gh run list --limit 1 --json status",
                    intervalS = 120,
                    timeoutS = 30,
                    trigger = TodoWaitWatchTrigger.Match,
                    exitCode = 0,
                    match = "completed",
                    risk = TodoWaitWatchRisk.High,
                    observation = TodoWaitWatchObservation(
                        checkedAt = nowInstant.minusSeconds(300).toString(),
                        result = TodoWaitWatchResult(
                            exitCode = 0,
                            outputHash = "sha256:abc123",
                            summary = "Still running step 4/6",
                            matched = false,
                        ),
                        failures = 2,
                        hit = false,
                    ),
                ),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val checkCalls = mutableListOf<Pair<String, String>>()
        val stopCalls = mutableListOf<Pair<String, String>>()
        val checkGate = CompletableDeferred<Unit>()
        val host = hostFor(
            todos = listOf(watchTodo),
            onCheckWatch = { id, at ->
                checkCalls += id to at
                checkGate.await()
            },
            onStopWatch = { id, at ->
                stopCalls += id to at
            },
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 760.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Expand wait details
        rule.onNodeWithTag("assistant-parked-wait-toggle-t-watch").performClick()
        rule.waitForIdle()

        // Summary facts visible; raw command stays collapsed by default
        rule.onNodeWithTag("assistant-parked-watch-summary-t-watch").assertIsDisplayed()
        rule.onNodeWithText("Wakes when: Nightly build passes", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("On build-box \u00b7 every 120 s", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Risk: Needs approval", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Still running step 4/6", substring = true, useUnmergedTree = true).assertIsDisplayed()
        rule.onAllNodesWithTag("assistant-parked-watch-command-details-t-watch").assertCountEquals(0)
        rule.onAllNodesWithText("gh run list --limit 1 --json status", useUnmergedTree = true).assertCountEquals(0)

        // Scroll to bring the command disclosure toggle into view, expand it, and inspect technical fields
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeUp() }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-watch-command-toggle-t-watch").performClick()
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeUp() }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-watch-command-details-t-watch").assertIsDisplayed()
        rule.onNodeWithText("Output contains: completed", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Time limit per check: 30 s", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Exit status: 0", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Output fingerprint: sha256:abc123", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Consecutive failures: 2", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("gh run list --limit 1 --json status", useUnmergedTree = true).assertIsDisplayed()

        // Collapse command details again while toggle is visible, then scroll back up to the action buttons
        rule.onNodeWithTag("assistant-parked-watch-command-toggle-t-watch").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-parked-watch-command-details-t-watch").assertCountEquals(0)
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeDown() }
        rule.waitForIdle()

        // Click Check now: enters loading state, blocks double-tap, disables Stop watching until complete
        val checkButton = rule.onNodeWithTag("assistant-parked-watch-check-t-watch")
        val stopButton = rule.onNodeWithTag("assistant-parked-watch-stop-t-watch")
        checkButton.assertIsEnabled()
        stopButton.assertIsEnabled()
        checkButton.performClick()
        checkButton.performClick()
        rule.waitForIdle()
        assertEquals(listOf("t-watch" to parkAt), checkCalls)
        rule.onNodeWithText("Requesting check\u2026", useUnmergedTree = true).assertIsDisplayed()
        stopButton.assertIsNotEnabled()

        // Complete Check now: shows notice and re-enables actions
        checkGate.complete(Unit)
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeUp() }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-watch-notice-t-watch").assertIsDisplayed()
        rule.onNodeWithText("Check requested", useUnmergedTree = true).assertIsDisplayed()
        stopButton.assertIsEnabled()

        // Click Stop watching: hides action buttons and shows Watch stopped
        stopButton.performClick()
        rule.waitForIdle()
        assertEquals(listOf("t-watch" to parkAt), stopCalls)
        rule.onNodeWithTag("assistant-parked-watch-stopped-t-watch").assertIsDisplayed()
        rule.onNodeWithText("Watch stopped", useUnmergedTree = true).assertIsDisplayed()
        rule.onAllNodesWithTag("assistant-parked-watch-check-t-watch").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-parked-watch-stop-t-watch").assertCountEquals(0)
    }

    @Test
    fun `park_watch displays server policy refusal and older-hub unsupported error inline and stays retryable`() {
        val parkAt = "2026-12-13T11:00:00Z"
        val watchTodo = Todo(
            id = "t-watch-err",
            title = "Monitor production rollout",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                watch = TodoWaitWatch(
                    parkAt = parkAt,
                    machine = "prod-host",
                    command = "curl -fsS https://example.invalid/health",
                    intervalS = 60,
                    timeoutS = 15,
                    trigger = TodoWaitWatchTrigger.ExitCode,
                    exitCode = 0,
                    risk = TodoWaitWatchRisk.Forbidden,
                    observation = TodoWaitWatchObservation(
                        checkedAt = nowInstant.minusSeconds(120).toString(),
                        failure = TodoWaitWatchFailure(
                            code = TodoWaitWatchFailureCode.Unavailable,
                            message = "Computer prod-host is offline",
                        ),
                        failures = 3,
                    ),
                ),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        var nextError: Throwable? = HubFailure(
            kind = HubError.Server,
            message = "This watch command requires approval under the current policy.",
            status = 403,
            code = "forbidden",
            retryable = false,
            delivered = "none",
        )
        val host = hostFor(
            todos = listOf(watchTodo),
            onCheckWatch = { _, _ -> nextError?.let { throw it } },
            onStopWatch = { _, _ -> throw TaskWatchUnsupportedException() },
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 760.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("assistant-parked-wait-toggle-t-watch-err").performClick()
        rule.waitForIdle()

        // Without wait.wakeCondition, trigger falls back as Wakes when; failure and Forbidden risk render cleanly
        rule.onNodeWithText("Wakes when: Exit status: 0", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Risk: Not allowed", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Computer prod-host is offline", substring = true, useUnmergedTree = true).assertIsDisplayed()

        // 403 policy refusal message from hub is passed through verbatim
        rule.onNodeWithTag("assistant-parked-watch-check-t-watch-err").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-watch-error-t-watch-err").assertIsDisplayed()
        rule.onNodeWithText("This watch command requires approval under the current policy.", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("assistant-parked-watch-check-t-watch-err").assertIsEnabled()

        // Older hub (TaskWatchUnsupportedException) shows localized unsupported copy
        rule.onNodeWithTag("assistant-parked-watch-stop-t-watch-err").performClick()
        rule.waitForIdle()
        rule.onNodeWithText(
            "This Persona server does not support watch controls yet. Update the Persona server and try again.",
            useUnmergedTree = true,
        ).assertIsDisplayed()

        // Retry after clearing error succeeds and clears the previous error
        nextError = null
        rule.onNodeWithTag("assistant-parked-watch-check-t-watch-err").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-parked-watch-error-t-watch-err").assertCountEquals(0)
        rule.onNodeWithText("Check requested", useUnmergedTree = true).assertIsDisplayed()
    }
}
