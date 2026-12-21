package persona.feature.chat

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.AskAnswer
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TaskAnswerDelivery
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.OwnerAsk
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoDecisionTerminal
import persona.core.contracts.generated.TodoRunRef
import persona.core.contracts.generated.TodoSummary
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TasksStore
import persona.core.domain.tasks.TodoAnswerDeliveryTracker
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class BlockedRoundDecisionUiTest {
    @get:Rule val rule = createComposeRule()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    @After fun close() {
        scope.cancel()
    }

    private val askedAt = Instant.now().minusSeconds(600).toString()

    private val connection = object : HubConnection {
        override val state = MutableStateFlow<ConnectionState>(ConnectionState.WaitingForNetwork)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class FakeBlockedTasksApi(
        private val rows: List<Todo>,
        private val onAnswer: suspend (String, String, AskAnswer) -> TaskAnswerDelivery = { _, _, _ -> TaskAnswerDelivery.Delivered },
        private val onAskAnswer: suspend (String, String, TodoAskAnswer) -> TodoAskAnswered = { _, askId, _ ->
            TodoAskAnswered(ask = askId, outcome = TodoAskOutcome.ANSWERED, delivered = "none")
        },
    ) : TasksApi {
        val sentAnswers = mutableListOf<Triple<String, String, AskAnswer>>()
        val sentAskAnswers = mutableListOf<Triple<String, String, TodoAskAnswer>>()

        override suspend fun taskAgent(key: SessionKey): Session? = null
        override suspend fun todos(): List<Todo> = rows
        override suspend fun answerTask(todoId: String, askedAt: String, answer: AskAnswer) {
            sentAnswers += Triple(todoId, askedAt, answer)
            val _ = onAnswer(todoId, askedAt, answer)
        }
        override suspend fun answerTaskWithDelivery(todoId: String, askedAt: String, answer: AskAnswer): TaskAnswerDelivery {
            sentAnswers += Triple(todoId, askedAt, answer)
            return onAnswer(todoId, askedAt, answer)
        }
        override suspend fun answerAsk(
            todoId: String,
            askId: String,
            answer: TodoAskAnswer,
            operationId: String?,
        ): TodoAskAnswered {
            sentAskAnswers += Triple(todoId, askId, answer)
            return onAskAnswer(todoId, askId, answer)
        }
        override suspend fun feed(conversation: String, since: String?) = FeedResponse(emptyList())
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
    }

    private fun host(
        store: TasksStore,
        onOpenTerminal: ((SessionKey) -> Unit)? = null,
    ) = AssistantTaskHost(
        tasks = store,
        conversation = "conv-1",
        sessions = emptyList(),
        machineName = { it },
        onOpen = {},
        onError = {},
        say = {},
        onOpenTerminal = onOpenTerminal,
    )

    @Test fun blockedTodoAskShowsVerbatimChosenHidesOptionsAndSupportsSendAgainTerminalAndDecline() {
        val chosen = "**Ryokan** `Hanami`"
        val todo = Todo(
            id = "todo-1",
            title = "Book Kyoto trip",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                question = "Which ryokan should we book?",
                askedAt = askedAt,
                recommend = chosen,
                options = listOf(
                    TodoDecisionOption(label = chosen, leadsTo = "Books Hanami"),
                    TodoDecisionOption(label = "Kaede", leadsTo = "Books Kaede"),
                ),
                responses = listOf("decide_yourself", "explain_first"),
                delivery = "blocked",
                chosen = chosen,
                resumeTerminal = TodoDecisionTerminal(MachineID("m-1"), SessionID("s-1")),
            ),
        )
        val api = FakeBlockedTasksApi(listOf(todo))
        val store = TasksStore(api, connection, scope).apply { reloadTodos() }
        var openedTerminal: SessionKey? = null

        rule.setContent {
            PersonaTheme {
                TaskOwnerDecision(todo = todo, host = host(store) { openedTerminal = it })
            }
        }
        rule.waitForIdle()

        // Verbatim chosen shown; options and regular answer controls hidden.
        rule.onNodeWithTag("decision-blocked-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        rule.onNodeWithTag("decision-leads-0").assertDoesNotExist()
        rule.onNodeWithTag("decision-leads-1").assertDoesNotExist()
        rule.onNodeWithTag("decision-answers").assertDoesNotExist()
        rule.onNodeWithText("Kaede").assertDoesNotExist()

        // Open terminal works.
        rule.onNodeWithTag("decision-blocked-open-terminal").assertIsDisplayed().performClick()
        assertEquals(SessionKey("m-1", "s-1"), openedTerminal)

        // Send again sends the recorded chosen answer.
        rule.onNodeWithTag("decision-blocked-send-again").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf(Triple("todo-1", askedAt, AskAnswer.Option(chosen))), api.sentAnswers)
        rule.onNodeWithTag("decision-done").assertIsDisplayed()
    }

    @Test fun blockedViewAskWithoutTodoAskRendersAndDeclinePostsOutcomeDecline() {
        val chosen = "Use `staging` cluster"
        val askId = "todo:decision@$askedAt"
        val todo = Todo(
            id = "todo-view-1",
            title = "Deploy target",
            ask = null,
            view = TodoSummary(
                asks = listOf(
                    OwnerAsk(
                        id = askId,
                        kind = "decision",
                        home = "todo",
                        round = askedAt,
                        text = "Which cluster?",
                        delivery = "blocked",
                        chosen = chosen,
                        run = TodoRunRef(MachineID("m-2"), SessionID("s-2")),
                    ),
                ),
            ),
        )
        val api = FakeBlockedTasksApi(listOf(todo))
        val store = TasksStore(api, connection, scope).apply { reloadTodos() }

        rule.setContent {
            PersonaTheme {
                TaskOwnerDecision(todo = todo, host = host(store) {})
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("decision-blocked-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        rule.onNodeWithTag("decision-blocked-open-terminal").assertIsDisplayed()
        rule.onNodeWithTag("decision-blocked-dont-handle").assertIsDisplayed().performClick()
        rule.waitForIdle()

        assertEquals(1, api.sentAskAnswers.size)
        assertEquals(askId, api.sentAskAnswers.single().second)
        assertEquals(TodoAskAnswerOutcome.DECLINE, api.sentAskAnswers.single().third.outcome)
        rule.onNodeWithTag("decision-done").assertIsDisplayed()
        rule.onNodeWithText("supervisor will pass it on", substring = true).assertIsDisplayed()
    }

    @Test fun conflict409AnswerRecordedDisplaysHubMessageInsteadOfHandled() {
        val hubMsg = "Already recorded \"Ryokan Hanami\"; send it again."
        val todo = Todo(
            id = "todo-409",
            title = "Book Kyoto trip",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = askedAt,
                delivery = "blocked",
                chosen = "Ryokan Hanami",
            ),
        )
        val api = FakeBlockedTasksApi(
            rows = listOf(todo),
            onAnswer = { _, _, _ ->
                throw HubFailure(
                    kind = HubError.Server,
                    message = hubMsg,
                    status = 409,
                    code = "answer_recorded",
                    retryable = false,
                    delivered = "none",
                )
            },
        )
        val store = TasksStore(api, connection, scope).apply { reloadTodos() }

        rule.setContent {
            PersonaTheme {
                TaskOwnerDecision(todo = todo, host = host(store))
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("decision-blocked-send-again").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("decision-failure").assertIsDisplayed()
        rule.onNodeWithText(hubMsg, substring = true).assertIsDisplayed()
        rule.onNodeWithTag("decision-done").assertDoesNotExist()
    }

    @Test fun fixedResponseRecordedRefusalShowsBlockedSectionAndResendsExactResponse() {
        val todo = Todo(
            id = "todo-resp-refused",
            title = "Pick deployment strategy",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which strategy should we use?",
                askedAt = askedAt,
                options = listOf(TodoDecisionOption(label = "Canary"), TodoDecisionOption(label = "Blue-green")),
                responses = listOf("decide_yourself", "explain_first"),
            ),
        )
        var attempts = 0
        val api = FakeBlockedTasksApi(
            rows = listOf(todo),
            onAnswer = { _, _, _ ->
                attempts++
                if (attempts == 1) {
                    throw HubFailure(
                        kind = HubError.Server,
                        message = "Unsent draft in input box",
                        status = 409,
                        code = "input_draft",
                        retryable = false,
                        delivered = "none",
                        recorded = true,
                    )
                } else {
                    TaskAnswerDelivery.Delivered
                }
            },
        )
        val store = TasksStore(api, connection, scope).apply { reloadTodos() }

        rule.setContent {
            PersonaTheme {
                TaskOwnerDecision(todo = todo, host = host(store))
            }
        }
        rule.waitForIdle()

        // Open overflow menu ("More answers") and choose fixed response "You decide".
        rule.onNodeWithContentDescription("More answers", substring = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("You decide", substring = true).performClick()
        rule.waitForIdle()

        // Must render recorded-refused BlockedRoundSection (never red decision-failure!).
        rule.onNodeWithTag("decision-failure").assertDoesNotExist()
        rule.onNodeWithTag("decision-blocked-section").assertIsDisplayed()
        rule.onNodeWithTag("decision-blocked-reason").assertTextContains("Unsent draft in input box", substring = true)

        // Tap Send again -> resends exact AskAnswer.Response("decide_yourself") and settles.
        rule.onNodeWithTag("decision-blocked-send-again").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(
            listOf(
                Triple("todo-resp-refused", askedAt, AskAnswer.Response("decide_yourself")),
                Triple("todo-resp-refused", askedAt, AskAnswer.Response("decide_yourself")),
            ),
            api.sentAnswers,
        )
        rule.onNodeWithTag("decision-done").assertIsDisplayed()
    }

    @Test fun taskDecisionAnswersHydratesPreexistingPendingOnMountAndSettlesToRefusedAndDelivered() {
        val todoFail = Todo(
            id = "todo-chat-remount-fail",
            title = "Book Kyoto ryokan",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                question = "Which ryokan should we book?",
                askedAt = askedAt,
                options = listOf(
                    TodoDecisionOption(label = "Ryokan Hanami"),
                    TodoDecisionOption(label = "Kaede"),
                ),
            ),
        )
        val todoOk = Todo(
            id = "todo-chat-remount-ok",
            title = "Pick cluster",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which cluster?",
                question = "Which cluster should we deploy to?",
                askedAt = askedAt,
                options = listOf(
                    TodoDecisionOption(label = "Staging"),
                    TodoDecisionOption(label = "Prod"),
                ),
            ),
        )
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        val liveConnection = object : HubConnection {
            override val state = MutableStateFlow<ConnectionState>(ConnectionState.WaitingForNetwork)
            override val currentHello = MutableStateFlow<SocketHello?>(SocketHello(1L, Hello(hubId = "hub", todoSendState = 1)))
            override val events = events
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val tracker = TodoAnswerDeliveryTracker()
        tracker.trackPending(todoFail.id, askedAt, operationId = "op-chat-fail", chosen = "Ryokan Hanami")
        tracker.trackPending(todoOk.id, askedAt, operationId = "op-chat-ok", chosen = "Staging")
        val api = FakeBlockedTasksApi(listOf(todoFail, todoOk))
        val store = TasksStore(api, liveConnection, scope, answerDeliveryTracker = tracker)

        rule.setContent {
            PersonaTheme {
                androidx.compose.foundation.layout.Column {
                    TaskOwnerDecision(todo = todoFail, host = host(store))
                    TaskOwnerDecision(todo = todoOk, host = host(store))
                }
            }
        }
        rule.waitForIdle()

        // Immediately after mount, neither card shows answer buttons or Send again; both show pending delivery.
        assertEquals(2, rule.onAllNodesWithText("Delivering it to the Agent", substring = true).fetchSemanticsNodes().size)
        rule.onNodeWithTag("decision-answers").assertDoesNotExist()
        rule.onNodeWithTag("decision-blocked-send-again").assertDoesNotExist()
        rule.onNodeWithText("Answered: Staging", substring = true).assertDoesNotExist()

        // Settle first card to failed -> switches live to retryable BlockedRoundSection with Send again.
        rule.runOnIdle {
            events.tryEmit(
                TodoSendStateEvent(
                    todoId = todoFail.id,
                    clientOpId = "op-chat-fail",
                    state = "failed",
                    at = "2026-12-10T09:00:05Z",
                    socketGeneration = 1L,
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithTag("decision-blocked-section").assertIsDisplayed()
        rule.onNodeWithTag("decision-blocked-send-again").assertIsDisplayed()

        // Settle second card to delivered -> switches live to chosen confirmation without re-enabling options.
        rule.runOnIdle {
            events.tryEmit(
                TodoSendStateEvent(
                    todoId = todoOk.id,
                    clientOpId = "op-chat-ok",
                    state = "delivered",
                    at = "2026-12-10T09:00:06Z",
                    socketGeneration = 1L,
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithText("Answered: Staging", substring = true).assertIsDisplayed()
        rule.onNodeWithTag("decision-answers").assertDoesNotExist()
    }
}
