package persona.android.assist

import android.app.Application
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.ComposeTimeoutException
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.RuleChain
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.android.ui.ComponentActivityHostRule
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantViewAnswer
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
import persona.core.contracts.generated.ExtensionViewAction
import persona.core.contracts.generated.ExtensionViewActionInput
import persona.core.domain.tasks.TasksStore
import persona.core.domain.views.AssistantCardActions
import persona.core.domain.views.AssistantCardsHost

/**
 * The Digital Assistant overlay draws a reply's cards as the chat does (not their JSON), answers through the hub's card
 * store, shows the conversation's live cards, and keeps the end of a long reply or a tall card in view while it follows.
 */
@RunWith(RobolectricTestRunner::class)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w411dp-h915dp-xhdpi")
class AssistOverlayCardsUiTest {
    private val rule = createComposeRule()
    @get:Rule val host = RuleChain.outerRule(ComponentActivityHostRule()).around(rule)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)

    @After fun tearDown() {
        scope.cancel()
    }

    private class FakeTasksApi : TasksApi {
        override val features = MutableStateFlow(setOf(AssistantCardActions.Views))
        val sent = mutableListOf<Triple<String, String, ExtensionViewActionInput>>()

        override suspend fun todos() = emptyList<Todo>()
        override suspend fun feed(conversation: String, since: String?) = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer {
            sent += Triple(conversation, key, input)
            return AssistantViewAnswer.Recorded(
                ExtensionViewAction(
                    key = key,
                    action = input.action,
                    values = input.values,
                    clientMsgId = input.clientMsgId,
                    status = "sent",
                    revision = 2L,
                    at = "2026-12-06T10:00:10Z",
                ),
            )
        }
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer =
            error("unused")
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun send(message: JsonObject) = true
        override fun reconnect() = Unit
    }

    private val cardMarkdown = """Ready to proceed:

```persona-view
{"title":"Release decision","fallback":"Reply to ship release.","sections":[{"items":[{"type":"row","title":"Ship release","subtitle":"Publish to users","action":{"id":"ship","reply":"Ship release now"}}]}]}
```"""

    private fun setOverlay(ui: () -> AssistOverlayUiState, opened: MutableList<String> = mutableListOf()) {
        rule.setContent {
            val state = ui()
            AssistOverlayEnvironment(
                onOpenExternalUri = { opened += it },
                cardsHost = state.cardsHost,
                visualSettings = state.visualSettings,
            ) {
                AssistOverlaySheet(
                    ui = state,
                    onDraftChange = {},
                    onDictationHeard = {},
                    onNotice = {},
                    onAttachScreen = {},
                    onRemoveScreen = {},
                    onSend = {},
                    onOpenInPersona = {},
                    onDismiss = {},
                )
            }
        }
    }

    @Test
    fun personaViewReplyDrawsAsCardAndAnswersUnderTheHubsKey() {
        val api = FakeTasksApi()
        val tasks = TasksStore(api, FakeConnection(), scope)
        val canonicalId = "segment:reply-42#0"
        // The hub registered the reply's block from the transcript under its canonical item id.
        tasks.cards.block("conv-1", "$canonicalId/0")
        val ui = AssistOverlayUiState(
            hubStatus = AssistHubStatus.Ready,
            turns = listOf(
                AssistOverlayTurn(id = "u-1", fromUser = true, text = "What next?"),
                AssistOverlayTurn(id = "realtime-delta:a-1", fromUser = false, text = cardMarkdown, canonicalId = canonicalId),
            ),
            cardsHost = AssistantCardsHost("conv-1", tasks.cards, tasks.cardActions, interactive = true),
        )
        setOverlay({ ui })

        rule.waitForIdle()
        // A card, never the raw JSON code block the overlay fell back to without the app's renderer.
        assertEquals(0, rule.onAllNodesWithText("\"sections\"", substring = true).fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("persona-view", substring = true).fetchSemanticsNodes().size)
        rule.onNodeWithText("Ship release").assertIsDisplayed().assertHasClickAction().performClick()
        rule.waitForIdle()

        val (conversation, key, input) = api.sent.single()
        assertEquals("conv-1", conversation)
        assertEquals("$canonicalId/0", key)
        assertEquals("ship", input.action)
    }

    @Test
    fun cardConfirmationOpensInTheOverlayAndSystemBackClosesOnlyIt() {
        val api = FakeTasksApi()
        val tasks = TasksStore(api, FakeConnection(), scope)
        val canonicalId = "segment:reply-43#0"
        tasks.cards.block("conv-1", "$canonicalId/0")
        val confirmMarkdown = cardMarkdown.replace(""""reply":"Ship release now"}""", """"reply":"Ship release now","confirm":"Publish to every user?"}""")
        val ui = AssistOverlayUiState(
            hubStatus = AssistHubStatus.Ready,
            turns = listOf(
                AssistOverlayTurn(id = "u-1", fromUser = true, text = "What next?"),
                AssistOverlayTurn(id = "realtime-delta:a-2", fromUser = false, text = confirmMarkdown, canonicalId = canonicalId),
            ),
            cardsHost = AssistantCardsHost("conv-1", tasks.cards, tasks.cardActions, interactive = true),
        )
        var overlayClosed = 0
        var dispatcher: androidx.activity.OnBackPressedDispatcher? = null
        rule.setContent {
            // As AssistActivity (and the voice session's fallback) do: back with no layer open ends the overlay.
            androidx.activity.compose.BackHandler { overlayClosed++ }
            dispatcher = androidx.activity.compose.LocalOnBackPressedDispatcherOwner.current?.onBackPressedDispatcher
            AssistOverlayEnvironment(onOpenExternalUri = {}, cardsHost = ui.cardsHost, visualSettings = ui.visualSettings) {
                AssistOverlaySheet(
                    ui = ui, onDraftChange = {}, onDictationHeard = {}, onNotice = {}, onAttachScreen = {}, onRemoveScreen = {},
                    onSend = {}, onOpenInPersona = {}, onDismiss = { overlayClosed++ },
                )
            }
        }
        fun roots() = rule.onAllNodes(androidx.compose.ui.test.isRoot()).fetchSemanticsNodes().size
        val rootsBefore = roots()

        rule.onNodeWithText("Ship release").performClick()
        rule.waitForIdle()
        // The confirmation draws in the overlay's own window: a platform Dialog has no token there and closed the session.
        rule.onNodeWithTag("in-window-dialog").assertIsDisplayed()
        rule.onNodeWithText("Publish to every user?", substring = true).assertIsDisplayed()
        assertEquals(rootsBefore, roots())

        // System back closes the confirmation, not the overlay, and sends nothing.
        rule.runOnIdle { dispatcher!!.onBackPressed() }
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("in-window-dialog").fetchSemanticsNodes().size)
        assertEquals(0, overlayClosed)
        assertTrue(api.sent.isEmpty())
        rule.onNodeWithText("Ship release").assertIsDisplayed()

        // With no layer open, back reaches the overlay again.
        rule.runOnIdle { dispatcher!!.onBackPressed() }
        rule.waitForIdle()
        assertEquals(1, overlayClosed)
    }

    @Test
    fun liveCardShowsTheHubsLatestVersionAndAnswers() {
        val api = FakeTasksApi()
        val tasks = TasksStore(api, FakeConnection(), scope)
        fun liveCard(version: Int, title: String) = JsonCodec.parseToJsonElement(
            """{"id":"card-1","version":$version,"view":{"title":"Trip","fallback":"Pick a hotel.","sections":[{"items":[""" +
                """{"type":"row","title":"$title","subtitle":"Near the station","action":{"id":"pick","reply":"Book it"}}]}]}}""",
        )
        tasks.cards.view("conv-1", liveCard(1, "Hotel A"))
        val ui = AssistOverlayUiState(
            hubStatus = AssistHubStatus.Ready,
            turns = listOf(
                AssistOverlayTurn(id = "u-1", fromUser = true, text = "Find a hotel"),
                AssistOverlayTurn(id = "view:card-1", fromUser = false, text = "", viewRef = "card-1"),
            ),
            cardsHost = AssistantCardsHost("conv-1", tasks.cards, tasks.cardActions, interactive = true),
        )
        setOverlay({ ui })

        rule.onNodeWithTag("assist-live-card-card-1").assertExists()
        rule.onNodeWithText("Hotel A").assertIsDisplayed()

        // view_update: the overlay redraws the hub's newer version in place.
        rule.runOnIdle { tasks.cards.view("conv-1", liveCard(2, "Hotel B")) }
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Hotel A").fetchSemanticsNodes().size)
        rule.onNodeWithText("Hotel B").assertIsDisplayed().assertHasClickAction().performClick()
        rule.waitForIdle()

        val (conversation, key, input) = api.sent.single()
        assertEquals("conv-1", conversation)
        assertEquals("card-1", key)
        assertEquals("pick", input.action)
    }

    @Test
    fun longReplyFollowsToItsEndButNotAfterTheUserScrollsBack() {
        fun reply(paragraphs: Int, last: String) =
            (1..paragraphs).joinToString("\n\n") { "Paragraph $it of a long answer that wraps over more than one line in the overlay." } +
                "\n\n$last"
        var ui by mutableStateOf(
            AssistOverlayUiState(
                hubStatus = AssistHubStatus.Ready,
                turns = listOf(
                    AssistOverlayTurn(id = "u-1", fromUser = true, text = "Explain"),
                    AssistOverlayTurn(id = "a-1", fromUser = false, text = reply(40, "TAIL-ONE"), streaming = true),
                ),
            ),
        )
        setOverlay({ ui })

        fun waitForMarker(marker: String) {
            rule.waitUntil(5_000) { rule.onAllNodesWithText(marker, substring = true).fetchSemanticsNodes().isNotEmpty() }
        }

        fun endInView(marker: String): Boolean {
            val transcript = rule.onNodeWithTag("assist-transcript").getUnclippedBoundsInRoot()
            val end = rule.onNodeWithText(marker, substring = true).getUnclippedBoundsInRoot()
            return end.bottom <= transcript.bottom + 1.dp && end.top >= transcript.top
        }

        fun assertEndInView(message: String, marker: String) {
            try {
                waitForMarker(marker)
                // Since #25159 the reply compiles off the main thread, so its row can grow after idle.
                rule.waitUntil(5_000) { endInView(marker) }
            } catch (timeout: ComposeTimeoutException) {
                throw AssertionError(message, timeout)
            }
        }

        // The reply is taller than the transcript: its end, not its first line, is in view.
        rule.waitForIdle()
        assertEndInView("the end of a long reply must be scrolled into view", "TAIL-ONE")

        // Streaming more text keeps the end in view.
        rule.runOnIdle { ui = ui.copy(turns = listOf(ui.turns[0], ui.turns[1].copy(text = reply(60, "TAIL-TWO")))) }
        rule.waitForIdle()
        assertEndInView("streamed text keeps following the end", "TAIL-TWO")

        // The user scrolls back to read: new output no longer pulls the transcript down.
        rule.onNodeWithTag("assist-transcript").performTouchInput { swipeDown() }
        rule.waitForIdle()
        rule.runOnIdle { ui = ui.copy(turns = listOf(ui.turns[0], ui.turns[1].copy(text = reply(80, "TAIL-THREE")))) }
        rule.waitForIdle()
        waitForMarker("TAIL-THREE")
        // A later parse only makes the reply taller below the viewport, so the end stays out of view.
        assertTrue("a reader scrolled up stays where they are", !endInView("TAIL-THREE"))

        // Sending a new message follows the end again.
        rule.runOnIdle {
            ui = ui.copy(
                turns = ui.turns + AssistOverlayTurn(id = "u-2", fromUser = true, text = "And then? TAIL-FOUR"),
                awaitingReply = true,
            )
        }
        rule.waitForIdle()
        assertEndInView("an own message returns to the end", "TAIL-FOUR")
    }
}
