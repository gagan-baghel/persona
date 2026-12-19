package persona.feature.chat

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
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
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Interaction
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyleStore
import persona.core.domain.tasks.TasksStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme

/**
 * Regression tests for the off-by-default Needs you auto-open preference on entering Main chat (#17100).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class NeedsYouAutoOpenTrayTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope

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

    private fun hostFor(conversation: String, mainId: String = "main"): AssistantTaskHost {
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = emptyList()
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun answerTaskStart(todoId: String, choice: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String = mainId
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val tasks = TasksStore(api, connection, scope).also {
            it.mainConversation.value = mainId
            it.load(conversation)
        }
        return AssistantTaskHost(tasks, conversation, emptyList(), { "Computer" }, {}, {}, {}, sheet = mutableStateOf(null))
    }

    private fun pendingInteraction(sessionId: String = "main") = Interaction(
        id = "req-1",
        machineId = "computer-1",
        sessionId = sessionId,
        kind = "question",
        toolName = "AskUserQuestion",
    )

    @Test fun purePredicateGatesAutoOpenStrictly() {
        assertTrue(shouldAutoOpenNeedsYou(isMain = true, autoOpenEnabled = true, handled = false, expanded = null, needsCount = 1))
        assertFalse(shouldAutoOpenNeedsYou(isMain = false, autoOpenEnabled = true, handled = false, expanded = null, needsCount = 1))
        assertFalse(shouldAutoOpenNeedsYou(isMain = true, autoOpenEnabled = false, handled = false, expanded = null, needsCount = 1))
        assertFalse(shouldAutoOpenNeedsYou(isMain = true, autoOpenEnabled = true, handled = true, expanded = null, needsCount = 1))
        assertFalse(shouldAutoOpenNeedsYou(isMain = true, autoOpenEnabled = true, handled = false, expanded = AssistantTray.Running, needsCount = 1))
        assertFalse(shouldAutoOpenNeedsYou(isMain = true, autoOpenEnabled = true, handled = false, expanded = null, needsCount = 0))
    }

    @Test fun defaultOffLeavesNeedsYouCollapsedAndManualCapsuleStillOpens() {
        val store = AppStyleStore(rule.activity)
        val tray = AssistantTrayState()
        val host = hostFor("main")
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, tray, listOf(pendingInteraction("main")), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        assertNull("default off keeps Needs you collapsed on entry", tray.expanded)
        rule.onNodeWithTag("assistant-entry-needs").performClick()
        rule.waitForIdle()
        assertEquals(AssistantTray.NeedsYou, tray.expanded)
    }

    @Test fun optedInAutoOpensOnceOnEnteringMainChatAndRespectsManualCollapse() {
        val store = AppStyleStore(rule.activity).apply { setNeedsYouAutoOpen(true) }
        val tray = AssistantTrayState()
        val host = hostFor("main")
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    AssistantTrays(
                        host, tray, listOf(pendingInteraction("main")), emptyList(), { 600.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        assertEquals(AssistantTray.NeedsYou, tray.expanded)

        // Manual collapse stays collapsed without re-opening.
        rule.onNodeWithTag("assistant-entry-needs").performClick()
        rule.waitForIdle()
        assertNull(tray.expanded)
    }

    @Test fun optedInDoesNotAutoOpenOnNonMainChatOrMidSessionArrival() {
        val store = AppStyleStore(rule.activity).apply { setNeedsYouAutoOpen(true) }
        val otherTray = AssistantTrayState()
        val otherHost = hostFor("side-chat", mainId = "main")
        var mainRequests by mutableStateOf<List<Interaction>>(emptyList())
        val mainTray = AssistantTrayState()
        val mainHost = hostFor("main", mainId = "main")
        var showMain by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    if (!showMain) {
                        AssistantTrays(
                            otherHost, otherTray, listOf(pendingInteraction("side-chat")), emptyList(), { 600.dp },
                            busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                        )
                    } else {
                        AssistantTrays(
                            mainHost, mainTray, mainRequests, emptyList(), { 600.dp },
                            busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        assertNull("non-main chat does not auto-open", otherTray.expanded)

        // Enter main chat with 0 waiting items, then receive one mid-session: stays collapsed.
        rule.runOnIdle { showMain = true }
        rule.waitForIdle()
        assertNull(mainTray.expanded)
        rule.runOnIdle { mainRequests = listOf(pendingInteraction("main")) }
        rule.waitForIdle()
        assertNull("mid-session arrival does not pop open tray", mainTray.expanded)
    }
}
