package persona.feature.chat

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import kotlin.math.abs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.LnModeResponse
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class DrawerCollapsibleHeadersTest {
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

    private fun hostFor(
        todos: List<Todo> = emptyList(),
        sessions: List<Session> = emptyList(),
        lnEnabled: Boolean = false,
        intercepts: List<PushIntercept> = emptyList(),
    ): AssistantTaskHost {
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = todos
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
            override suspend fun lnMode(): LnModeResponse = LnModeResponse(lnEnabled)
            override suspend fun pushIntercepts(): PushInterceptsResponse = PushInterceptsResponse(intercepts)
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
            if (lnEnabled) it.refreshPushIntercepts()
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

    private fun assertAlignedCollapsibleHeader(
        label: String,
        headerTag: String,
        toggleTag: String,
        iconTag: String,
        titleText: String,
        expanded: Boolean,
    ) {
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        val toggleNode = rule.onNodeWithTag(toggleTag)
        val toggleBounds = toggleNode.fetchSemanticsNode().boundsInRoot
        val titleBounds = rule.onNodeWithText(titleText, useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
        val iconBounds = rule.onNodeWithTag(iconTag, useUnmergedTree = true).fetchSemanticsNode().boundsInRoot

        assertTrue(
            "$label: touch height ${toggleBounds.height}px < ${minTouchPx}px",
            toggleBounds.height >= minTouchPx - 1f,
        )
        assertTrue(
            "$label: title centerY=${titleBounds.center.y} vs icon centerY=${iconBounds.center.y}",
            abs(titleBounds.center.y - iconBounds.center.y) <= 1.5f,
        )
        assertTrue(
            "$label: full-row click bounds must contain title and chevron",
            titleBounds.left >= toggleBounds.left - 1f && iconBounds.right <= toggleBounds.right + 1f,
        )
        rule.onAllNodes(hasClickAction() and hasAnyAncestor(hasTestTag(headerTag)))
            .assertCountEquals(1)

        val expectedState = if (expanded) "Expanded" else "Collapsed"
        val expectedAction = if (expanded) "Collapse" else "Expand"
        toggleNode
            .assert(SemanticsMatcher.keyIsDefined(SemanticsProperties.Heading))
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.Role, Role.Button))
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, expectedState))
            .assert(SemanticsMatcher("onClick label is $expectedAction") {
                it.config.getOrNull(SemanticsActions.OnClick)?.label == expectedAction
            })
    }

    @Test fun notStartedCollapsibleHeaderAlignsAndTogglesOnWholeRowAcrossThreeStyles() {
        val personal = Todo(
            id = "t-personal-align",
            title = "Organize receipts",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val host = hostFor(todos = listOf(personal))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }
        var style by mutableStateOf(AppStyle.Glass)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 540.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        val title = "Not started \u00b7 1"
        for (appStyle in AppStyle.entries) {
            style = appStyle
            rule.waitForIdle()
            assertAlignedCollapsibleHeader(
                label = "not-started-$appStyle",
                headerTag = "assistant-running-not-started-header",
                toggleTag = "assistant-running-not-started-toggle",
                iconTag = "assistant-running-not-started-icon",
                titleText = title,
                expanded = false,
            )
        }

        // Clicking title text expands the not-started rows
        rule.onAllNodesWithTag("assistant-not-started-t-personal-align").assertCountEquals(0)
        rule.onNodeWithText(title, useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-not-started-t-personal-align").assertIsDisplayed()
        assertAlignedCollapsibleHeader(
            label = "not-started-expanded",
            headerTag = "assistant-running-not-started-header",
            toggleTag = "assistant-running-not-started-toggle",
            iconTag = "assistant-running-not-started-icon",
            titleText = title,
            expanded = true,
        )

        // Clicking chevron collapses back
        rule.onNodeWithTag("assistant-running-not-started-icon", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-not-started-t-personal-align").assertCountEquals(0)
    }

    @Test fun heldPushesP2HeaderAlignsAndTogglesOnWholeRowAcrossThreeStyles() {
        val p1 = PushIntercept(
            at = nowIso,
            level = "P1",
            reason = "ln_p1_held",
            title = "Important alert",
        )
        val p2 = PushIntercept(
            at = nowIso,
            level = "P2",
            reason = "ln_p2_silent",
            title = "Quiet background update",
        )
        val host = hostFor(lnEnabled = true, intercepts = listOf(p1, p2))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.HeldPushes }
        var style by mutableStateOf(AppStyle.Glass)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                    AssistantTrays(
                        host, trayState, emptyList(), emptyList(), { 540.dp },
                        busy = false, enabled = true, onApprove = {}, onReview = {}, onSend = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        val title = "P2 \u00b7 Quiet (1)"
        for (appStyle in AppStyle.entries) {
            style = appStyle
            rule.waitForIdle()
            assertAlignedCollapsibleHeader(
                label = "held-p2-$appStyle",
                headerTag = "assistant-held-p2-header",
                toggleTag = "assistant-held-p2-toggle",
                iconTag = "assistant-held-p2-icon",
                titleText = title,
                expanded = false,
            )
        }

        // Clicking title text expands P2 held pushes
        rule.onNodeWithText("Quiet background update", useUnmergedTree = true).assertDoesNotExist()
        rule.onNodeWithText(title, useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Quiet background update", useUnmergedTree = true).assertIsDisplayed()
        assertAlignedCollapsibleHeader(
            label = "held-p2-expanded",
            headerTag = "assistant-held-p2-header",
            toggleTag = "assistant-held-p2-toggle",
            iconTag = "assistant-held-p2-icon",
            titleText = title,
            expanded = true,
        )

        // Clicking chevron collapses P2 back
        rule.onNodeWithTag("assistant-held-p2-icon", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Quiet background update", useUnmergedTree = true).assertDoesNotExist()
    }
}
