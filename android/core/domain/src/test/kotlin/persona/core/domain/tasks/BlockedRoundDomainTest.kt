package persona.core.domain.tasks

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.AskAnswer
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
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
import persona.core.domain.ServerWordedRefusalCodes

@OptIn(ExperimentalCoroutinesApi::class)
class BlockedRoundDomainTest {
    private class CodedTestException(
        override val message: String,
        override val status: Int?,
        override val code: String?,
        override val delivered: String? = "none",
        override val recorded: Boolean = false,
    ) : Exception(message), HubCodedFailure

    private val connection = object : HubConnection {
        override val state = MutableStateFlow<ConnectionState>(ConnectionState.WaitingForNetwork)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private open class StubTasksApi(private var rows: List<Todo>) : TasksApi {
        val answered = mutableListOf<Triple<String, String, AskAnswer>>()
        val askAnswers = mutableListOf<Triple<String, String, TodoAskAnswer>>()
        var acceptResult: () -> TaskAnswerDelivery = { TaskAnswerDelivery.Delivered }
        var askResult: () -> TodoAskAnswered = {
            TodoAskAnswered(ask = "todo:decision@t", outcome = TodoAskOutcome.ANSWERED, delivered = "none")
        }

        override suspend fun todos(): List<Todo> = rows
        override suspend fun answerTask(todoId: String, askedAt: String, answer: AskAnswer) {
            answered += Triple(todoId, askedAt, answer)
            val _ = acceptResult()
        }
        override suspend fun answerTaskWithDelivery(todoId: String, askedAt: String, answer: AskAnswer): TaskAnswerDelivery {
            answered += Triple(todoId, askedAt, answer)
            return acceptResult()
        }
        override suspend fun answerAsk(
            todoId: String,
            askId: String,
            answer: TodoAskAnswer,
            operationId: String?,
        ): TodoAskAnswered {
            askAnswers += Triple(todoId, askId, answer)
            return askResult()
        }
        override suspend fun acceptTask(todoId: String, askedAt: String) {
            val _ = acceptResult()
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

    @Test fun resolvesBlockedRoundFromBothTodoAskAndTodoViewAsksVerbatim() {
        val markdownChoice = "**Ryokan** `Hanami`"
        val fromTodoAsk = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = "2026-12-10T09:00:00Z",
                delivery = "blocked",
                chosen = markdownChoice,
                resumeTerminal = TodoDecisionTerminal(MachineID("m1"), SessionID("s1")),
            ),
        )
        assertTrue(fromTodoAsk.isBlockedDecision)
        assertEquals(markdownChoice, fromTodoAsk.blockedDecisionChoice())
        assertEquals("todo:decision@2026-12-10T09:00:00Z", fromTodoAsk.blockedDecisionAskId())
        assertEquals(SessionKey("m1", "s1"), fromTodoAsk.blockedDecisionTerminal())

        val fromViewAsk = Todo(
            id = "t2",
            title = "Step task",
            view = TodoSummary(
                asks = listOf(
                    OwnerAsk(
                        id = "step:s1/todo:decision@2026-12-10T10:00:00Z",
                        kind = "decision",
                        home = "todo",
                        round = "2026-12-10T10:00:00Z",
                        delivery = "blocked",
                        chosen = markdownChoice,
                        run = TodoRunRef(MachineID("m2"), SessionID("s2")),
                    ),
                ),
            ),
        )
        assertTrue(fromViewAsk.isBlockedDecision)
        assertEquals(markdownChoice, fromViewAsk.blockedDecisionChoice())
        assertEquals("step:s1/todo:decision@2026-12-10T10:00:00Z", fromViewAsk.blockedDecisionAskId())
        assertEquals("2026-12-10T10:00:00Z", fromViewAsk.blockedDecisionRound())
        assertEquals(SessionKey("m2", "s2"), fromViewAsk.blockedDecisionTerminal())
    }

    @Test fun answerTaskNeverSwallows409AnswerRecordedAsAlreadyHandled() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val todo = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = "2026-12-10T09:00:00Z",
                delivery = "blocked",
                chosen = "Ryokan Hanami",
                options = listOf(TodoDecisionOption(label = "Ryokan Hanami"), TodoDecisionOption(label = "Kaede")),
            ),
        )
        val hubMessage = "Already recorded \"Ryokan Hanami\"; send it again."
        val api = StubTasksApi(listOf(todo)).apply {
            acceptResult = {
                throw CodedTestException(hubMessage, status = 409, code = "answer_recorded", delivered = "none")
            }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        var surfacedError: Throwable? = null
        var doneCalled = false
        store.answerTask(
            todo = todo,
            answer = AskAnswer.Option("Kaede"),
            onError = { surfacedError = it },
            onChanged = { error("should not fire onChanged") },
            onDone = { doneCalled = true },
        )
        storeScope.advanceUntilIdle()

        assertFalse("409 answer_recorded must NOT be treated as silently handled", doneCalled)
        assertEquals(hubMessage, surfacedError?.message)
        assertTrue(isAnswerRecordedConflict(requireNotNull(surfacedError)))
        assertTrue("answer_recorded" in ServerWordedRefusalCodes)
    }

    @Test fun answerTaskStillTreats409AskStaleAsAlreadyHandled() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val todo = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(outcome = "decide", verdict = "Which?", askedAt = "2026-12-10T09:00:00Z"),
        )
        val api = StubTasksApi(listOf(todo)).apply {
            acceptResult = {
                throw CodedTestException("Already handled", status = 409, code = "ask_stale", delivered = "none")
            }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        var surfacedError: Throwable? = null
        var takenResult: Boolean? = null
        store.answerTask(
            todo = todo,
            answer = AskAnswer.Option("Kaede"),
            onError = { surfacedError = it },
            onChanged = {},
            onDone = { takenResult = it },
        )
        storeScope.advanceUntilIdle()

        assertNull(surfacedError)
        assertEquals(false, takenResult)
    }

    @Test fun declineBlockedAskSubmitsDeclineAndRemovesAskOn200DeliveredNone() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val todo = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = "2026-12-10T09:00:00Z",
                delivery = "blocked",
                chosen = "Ryokan Hanami",
            ),
            view = TodoSummary(
                asks = listOf(
                    OwnerAsk(
                        id = "todo:decision@2026-12-10T09:00:00Z",
                        kind = "decision",
                        home = "todo",
                        round = "2026-12-10T09:00:00Z",
                        delivery = "blocked",
                        chosen = "Ryokan Hanami",
                    ),
                ),
            ),
        )
        var serverTodos = listOf(todo)
        val api = object : StubTasksApi(serverTodos) {
            override suspend fun todos(): List<Todo> = serverTodos
            override suspend fun answerAsk(todoId: String, askId: String, answer: TodoAskAnswer, operationId: String?): TodoAskAnswered {
                serverTodos = listOf(todo.copy(ask = null, view = TodoSummary(asks = null)))
                return super.answerAsk(todoId, askId, answer, operationId)
            }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        var taken: Boolean? = null
        var delivered: String? = null
        store.declineBlockedAsk(
            todo = todo,
            onError = { throw AssertionError("unexpected error: $it") },
            onDone = { ok, reply ->
                taken = ok
                delivered = reply?.delivered
            },
        )
        storeScope.advanceUntilIdle()

        assertEquals(true, taken)
        assertEquals("none", delivered)
        assertEquals(1, api.askAnswers.size)
        assertEquals("todo:decision@2026-12-10T09:00:00Z", api.askAnswers.single().second)
        assertEquals(TodoAskAnswerOutcome.DECLINE, api.askAnswers.single().third.outcome)
        assertNull(store.todos.value.single().ask)
        assertNull(store.todos.value.single().view?.asks)
    }

    @Test fun acceptBriefSurfaces409AnswerRecordedInsteadOfAlreadyHandled() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val hubMessage = "Already recorded \"Ryokan Hanami\"."
        val api = StubTasksApi(emptyList()).apply {
            acceptResult = {
                throw CodedTestException(hubMessage, status = 409, code = "answer_recorded", delivered = "none")
            }
        }
        val store = TasksStore(api, connection, storeScope)

        var errorMsg: String? = null
        store.acceptBrief("t1", "2026-12-10T09:00:00Z", onError = { errorMsg = it.message })
        storeScope.advanceUntilIdle()

        assertEquals(hubMessage, errorMsg)
        assertNull(store.briefOutcomes.value[briefAcceptOutcomeKey("t1", "2026-12-10T09:00:00Z")])
    }

    @Test fun pendingAnswerDoesNotHideSubsequentBlockedRoundOnSameAskedAt() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val askedAt = "2026-12-10T09:00:00Z"
        val openTodo = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = askedAt,
                options = listOf(TodoDecisionOption(label = "Ryokan Hanami"), TodoDecisionOption(label = "Kaede")),
            ),
        )
        val blockedTodo = openTodo.copy(
            ask = openTodo.ask!!.copy(delivery = "blocked", chosen = "Ryokan Hanami"),
        )
        var serverTodos = listOf(openTodo)
        val api = object : StubTasksApi(serverTodos) {
            override suspend fun todos(): List<Todo> = serverTodos
        }.apply {
            acceptResult = { TaskAnswerDelivery.Pending }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        var deliveryResult: TaskAnswerDelivery? = null
        store.answerTaskWithDelivery(
            todo = openTodo,
            answer = AskAnswer.Option("Ryokan Hanami"),
            onError = { throw AssertionError("unexpected error: $it") },
            onChanged = { throw AssertionError("unexpected onChanged") },
            onDone = { taken, delivery ->
                assertTrue(taken)
                deliveryResult = delivery
            },
        )
        storeScope.advanceUntilIdle()
        assertEquals(TaskAnswerDelivery.Pending, deliveryResult)

        // Agent machine subsequently refuses delivery on the exact same askedAt: hub pushes delivery="blocked".
        serverTodos = listOf(blockedTodo)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        val afterReload = store.todos.value.single()
        assertTrue("Pending must not enter acceptedAsks and hide a subsequent blocked round", afterReload.isBlockedDecision)
        assertEquals("Ryokan Hanami", afterReload.blockedDecisionChoice())
    }

    @Test fun resendBlockedDecisionPendingDoesNotHideSubsequentBlockedRound() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val askedAt = "2026-12-10T09:00:00Z"
        val blockedTodo = Todo(
            id = "t1",
            title = "Kyoto",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = askedAt,
                delivery = "blocked",
                chosen = "Ryokan Hanami",
            ),
        )
        var serverTodos = listOf(blockedTodo)
        val api = object : StubTasksApi(serverTodos) {
            override suspend fun todos(): List<Todo> = serverTodos
        }.apply {
            acceptResult = { TaskAnswerDelivery.Pending }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        val delivery = store.resendBlockedDecision("t1", askedAt, "Ryokan Hanami")
        assertEquals(TaskAnswerDelivery.Pending, delivery)
        storeScope.advanceUntilIdle()

        // Reload still sees the same blocked round after the retry also gets blocked.
        serverTodos = listOf(blockedTodo)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        val afterReload = store.todos.value.single()
        assertTrue(afterReload.isBlockedDecision)
        assertEquals("Ryokan Hanami", afterReload.blockedDecisionChoice())
    }

    @Test fun stepViewAskBlockedRoundResendsViaAnswerAskInsteadOfAccept() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val storeScope = TestScope(dispatcher)
        val stepAskId = "step:s1/todo:decision@2026-12-10T10:00:00Z"
        val stepTodo = Todo(
            id = "t-parent",
            title = "Parent task",
            ask = null,
            view = TodoSummary(
                asks = listOf(
                    OwnerAsk(
                        id = stepAskId,
                        kind = "decision",
                        home = "todo",
                        round = "2026-12-10T10:00:00Z",
                        delivery = "blocked",
                        chosen = "Ryokan Hanami",
                    ),
                ),
            ),
        )
        val api = StubTasksApi(listOf(stepTodo)).apply {
            askResult = {
                TodoAskAnswered(ask = stepAskId, outcome = TodoAskOutcome.ANSWERED, delivered = "pending")
            }
        }
        val store = TasksStore(api, connection, storeScope)
        store.reloadTodos()
        storeScope.advanceUntilIdle()

        var deliveryFromAnswer: TaskAnswerDelivery? = null
        store.answerTaskWithDelivery(
            todo = stepTodo,
            answer = AskAnswer.Option("Ryokan Hanami"),
            onError = { throw AssertionError("unexpected error: $it") },
            onChanged = { throw AssertionError("unexpected onChanged") },
            onDone = { taken, delivery ->
                assertTrue(taken)
                deliveryFromAnswer = delivery
            },
        )
        storeScope.advanceUntilIdle()

        assertTrue("step: view ask must NOT route through /accept", api.answered.isEmpty())
        assertEquals(1, api.askAnswers.size)
        assertEquals("t-parent", api.askAnswers[0].first)
        assertEquals(stepAskId, api.askAnswers[0].second)
        assertEquals(TodoAskAnswer(option = "Ryokan Hanami"), api.askAnswers[0].third)
        assertEquals(TaskAnswerDelivery.Pending, deliveryFromAnswer)

        // DecisionQueueSource resendBlockedDecision also routes via answerAsk with askId.
        val deliveryFromQueue = store.resendBlockedDecision(
            todoId = "t-parent",
            askedAt = "2026-12-10T10:00:00Z",
            chosen = "Ryokan Hanami",
            askId = stepAskId,
        )
        storeScope.advanceUntilIdle()
        assertTrue(api.answered.isEmpty())
        assertEquals(2, api.askAnswers.size)
        assertEquals(stepAskId, api.askAnswers[1].second)
        assertEquals(TodoAskAnswer(option = "Ryokan Hanami"), api.askAnswers[1].third)
        assertEquals(TaskAnswerDelivery.Pending, deliveryFromQueue)
    }
}
