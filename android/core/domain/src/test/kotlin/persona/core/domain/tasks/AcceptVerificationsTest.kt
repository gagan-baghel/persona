package persona.core.domain.tasks

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AcceptanceRecheck
import persona.core.contracts.DecisionReview
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Interaction
import persona.core.contracts.ServerEvent
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskReview
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoDelivery
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.api.AcceptVerificationItem
import persona.core.contracts.api.AcceptVerificationResult
import persona.core.contracts.api.AcceptVerificationsResponse
import persona.core.contracts.api.AcceptVerificationsUnsupportedException
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import java.time.Clock
import java.time.Instant
import java.time.ZoneOffset

class AcceptVerificationsTest {

    private val round = "2026-12-03T13:00:00.123456789Z"

    private fun verificationTodo(
        id: String,
        state: String = "user_check",
        ask: TodoAsk? = null,
        doneAt: String? = null,
        cancelledAt: String? = null,
        startError: String? = null,
        delivery: TodoDelivery? = null,
        decisionReview: DecisionReview? = null,
        recheck: AcceptanceRecheck? = null,
    ): Todo = Todo(
        id = id,
        title = "Task $id",
        origin = "main",
        doneAt = doneAt,
        cancelledAt = cancelledAt,
        startError = startError,
        ask = ask,
        delivery = delivery,
        decisionReview = decisionReview,
        supervision = Supervision(
            supervisor = "main",
            state = state,
            reviews = listOf(TaskReview(at = round, verdict = "accepted", note = "Ready")),
            acceptanceRecheck = recheck,
        ),
    )

    private fun taskRow(
        todo: Todo,
        status: TriageStatus = TriageStatus.FollowUp,
        asks: List<Interaction> = emptyList(),
    ): TrayNeedsYouRow.Task = TrayNeedsYouRow.Task(NeedsYouEntry.Task(todo, status, asks))

    @Test
    fun requiresAtLeastTwoEligibleItemsInMainConversation() {
        val first = verificationTodo("t1", ask = TodoAsk(outcome = "done", verdict = "Ready", askedAt = round))
        val second = verificationTodo("t2")

        assertNull(acceptAllVerificationsBatch("main", "main", emptyList()))
        assertNull(acceptAllVerificationsBatch("main", "main", listOf(taskRow(first))))
        assertNull(acceptAllVerificationsBatch("side", "main", listOf(taskRow(first), taskRow(second))))
        assertNull(acceptAllVerificationsBatch("main", null, listOf(taskRow(first), taskRow(second))))

        val batch = acceptAllVerificationsBatch("main", "main", listOf(taskRow(first), taskRow(second)))
        assertNotNull(batch)
        assertEquals("main", batch!!.conversation)
        assertEquals(
            listOf(
                AcceptVerificationItem(todoId = "t1", askedAt = round),
                AcceptVerificationItem(todoId = "t2", askedAt = null),
            ),
            batch.items,
        )
    }

    @Test
    fun excludesNonVerificationTasksAndPreservesDisplayOrder() {
        val plainDone = verificationTodo("plain-done", ask = TodoAsk(outcome = "done", verdict = "Done", askedAt = round))
        val plainNoOutcome = verificationTodo("plain-empty", ask = TodoAsk(outcome = "", verdict = "Ready", askedAt = round))
        val plainNoAsk = verificationTodo("plain-no-ask")
        val closed = verificationTodo("closed", doneAt = round)
        val cancelled = verificationTodo("cancelled", cancelledAt = round)
        val failedStart = verificationTodo("failed-start", startError = "Offline")
        val needsUser = verificationTodo("needs-user", state = "needs_user")
        val rework = verificationTodo("rework", state = "rework")
        val dismissed = verificationTodo("dismissed", decisionReview = DecisionReview(reviewAt = round, dismissalId = "d1"))
        val ownerHold = verificationTodo("owner-hold", delivery = TodoDelivery(state = "pr", unblock = "user", at = round))
        val recheck = verificationTodo("recheck", recheck = AcceptanceRecheck(reason = "delivery", requestedAt = round, queued = true))
        val localRecheck = verificationTodo("local-recheck")
        val decide = verificationTodo("decide", ask = TodoAsk(outcome = "decide", verdict = "Pick one", askedAt = round))
        val cannot = verificationTodo("cannot", ask = TodoAsk(outcome = "cannot", verdict = "Blocked", askedAt = round))
        val unknown = verificationTodo("unknown", ask = TodoAsk(outcome = "other", verdict = "Other", askedAt = round))
        val question = verificationTodo("question", ask = TodoAsk(verdict = "Ready", askedAt = round, question = "Which branch?"))
        val options = verificationTodo(
            "options",
            ask = TodoAsk(verdict = "Ready", askedAt = round, options = listOf(TodoDecisionOption(label = "A"))),
        )
        val asking = verificationTodo("asking")
        val interaction = Interaction(id = "ix-1", machineId = "m1", sessionId = "s1", kind = "question")
        val interrupted = verificationTodo("interrupted")

        val rows: List<TrayNeedsYouRow> = listOf(
            TrayNeedsYouRow.Card(interaction),
            TrayNeedsYouRow.Plan(NeedsYouEntry.Plan(TaskPlan(id = "p1", conversation = "main", tasks = emptyList(), state = "open"))),
            taskRow(closed),
            taskRow(cancelled),
            taskRow(failedStart, status = TriageStatus.Failed),
            taskRow(needsUser),
            taskRow(rework),
            taskRow(dismissed),
            taskRow(ownerHold),
            taskRow(recheck),
            taskRow(localRecheck),
            taskRow(decide),
            taskRow(cannot),
            taskRow(unknown),
            taskRow(question),
            taskRow(options),
            taskRow(asking, asks = listOf(interaction)),
            taskRow(interrupted, status = TriageStatus.Interrupted),
            taskRow(plainNoAsk),
            taskRow(plainDone),
            taskRow(plainNoOutcome),
            taskRow(plainDone), // duplicate ignored
        )

        val batch = acceptAllVerificationsBatch(
            conversation = "main",
            main = "main",
            rows = rows,
            awaitingRecheckIds = setOf("local-recheck"),
        )
        assertNotNull(batch)
        assertEquals(
            listOf(
                AcceptVerificationItem("plain-no-ask", null),
                AcceptVerificationItem("plain-done", round),
                AcceptVerificationItem("plain-empty", round),
            ),
            batch!!.items,
        )
    }

    @Test
    fun capsBatchAtFiftyItemsInOrder() {
        val rows = (1..60).map { index ->
            taskRow(verificationTodo("task-$index", ask = TodoAsk(outcome = "done", verdict = "Ready", askedAt = round)))
        }
        val batch = acceptAllVerificationsBatch("main", "main", rows)
        assertNotNull(batch)
        assertEquals(ACCEPT_ALL_VERIFICATIONS_MAX, batch!!.items.size)
        assertEquals("task-1", batch.items.first().todoId)
        assertEquals("task-50", batch.items.last().todoId)
    }

    @Test
    fun summarizesResponsesAndFailuresAccurately() {
        assertEquals(
            AcceptVerificationsFeedback.AllVerified(3),
            summarizeAcceptVerifications(AcceptVerificationsResponse(accepted = 2, handled = 1, skipped = 0, failed = 0)),
        )
        assertEquals(
            AcceptVerificationsFeedback.PartialActiveWork(verified = 1, remaining = 2),
            summarizeAcceptVerifications(
                AcceptVerificationsResponse(
                    results = listOf(
                        AcceptVerificationResult("t1", AcceptVerificationResult.RESULT_ACCEPTED),
                        AcceptVerificationResult("t2", AcceptVerificationResult.RESULT_SKIPPED, AcceptVerificationResult.SKIP_ACTIVE_WORK),
                        AcceptVerificationResult("t3", AcceptVerificationResult.RESULT_SKIPPED, AcceptVerificationResult.SKIP_ACTIVE_WORK),
                    ),
                    accepted = 1,
                    skipped = 2,
                ),
            ),
        )
        val partial = summarizeAcceptVerifications(
            AcceptVerificationsResponse(accepted = 1, handled = 0, skipped = 1, failed = 1),
        )
        assertEquals(AcceptVerificationsFeedback.PartialOrNone(verified = 1, remaining = 2), partial)
        assertEquals(AcceptVerificationsTone.Info, partial.tone)

        val none = summarizeAcceptVerifications(
            AcceptVerificationsResponse(accepted = 0, handled = 0, skipped = 2, failed = 0),
        )
        assertEquals(AcceptVerificationsFeedback.PartialOrNone(verified = 0, remaining = 2), none)
        assertEquals(AcceptVerificationsTone.Error, none.tone)

        // Derives counts from results when explicit counts are omitted.
        assertEquals(
            AcceptVerificationsFeedback.AllVerified(2),
            summarizeAcceptVerifications(
                AcceptVerificationsResponse(
                    results = listOf(
                        AcceptVerificationResult("t1", AcceptVerificationResult.RESULT_ACCEPTED),
                        AcceptVerificationResult("t2", AcceptVerificationResult.RESULT_HANDLED),
                    ),
                ),
            ),
        )

        // Failure mapping: 404 / 405 / 501 / UnsupportedException -> UnsupportedHub.
        assertEquals(
            AcceptVerificationsFeedback.UnsupportedHub,
            summarizeAcceptVerificationsFailure(AcceptVerificationsUnsupportedException()),
        )
        for (status in listOf(404, 405, 501)) {
            assertEquals(
                AcceptVerificationsFeedback.UnsupportedHub,
                summarizeAcceptVerificationsFailure(FakeCodedFailure(status)),
            )
        }
        val forbidden = FakeCodedFailure(403, "not_main_conversation")
        val failed = summarizeAcceptVerificationsFailure(forbidden)
        assertTrue(failed is AcceptVerificationsFeedback.RequestFailed)
        assertEquals(AcceptVerificationsTone.Error, failed.tone)
    }

    @Test
    fun tasksStorePreventsDoubleSubmissionAndRefreshesTodos() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val gate = CompletableDeferred<Unit>()
            var postCount = 0
            var todosReads = 0
            val todo1 = verificationTodo("t1", ask = TodoAsk(outcome = "done", verdict = "Ready", askedAt = round))
            val todo2 = verificationTodo("t2")
            var currentTodos = listOf(todo1, todo2)

            val api = object : TasksApi {
                override suspend fun todos(): List<Todo> {
                    todosReads++
                    return currentTodos
                }
                override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
                override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
                override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
                override suspend fun retryTask(todoId: String): Todo = error("unused")
                override suspend fun removeTask(todoId: String) = Unit
                override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
                override suspend fun today(conversation: String): FeedItem = error("unused")
                override suspend fun mainConversation(): String = "main"
                override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
                override suspend fun acceptVerifications(
                    conversation: String,
                    items: List<AcceptVerificationItem>,
                ): AcceptVerificationsResponse {
                    postCount++
                    gate.await()
                    currentTodos = listOf(
                        todo1.copy(doneAt = round, ask = null),
                        todo2.copy(doneAt = round),
                    )
                    return AcceptVerificationsResponse(
                        results = items.map { AcceptVerificationResult(it.todoId, AcceptVerificationResult.RESULT_ACCEPTED) },
                        accepted = items.size,
                    )
                }
            }
            val conn = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
                override val events = MutableSharedFlow<ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            }
            val clock = Clock.fixed(Instant.parse(round), ZoneOffset.UTC)
            val store = TasksStore(api, conn, scope, clock = clock)
            store.reloadTodos()
            val readsBefore = todosReads
            val items = listOf(AcceptVerificationItem("t1", round), AcceptVerificationItem("t2", null))

            val firstCall = async(start = CoroutineStart.UNDISPATCHED) { store.acceptVerifications("main", items) }
            assertTrue(TasksStore.acceptVerificationsKey("main") in store.busy.value)
            val secondResult = store.acceptVerifications("main", items)
            assertNull("Second concurrent call must be ignored while busy", secondResult)

            gate.complete(Unit)
            val firstResult = firstCall.await()
            assertEquals(AcceptVerificationsFeedback.AllVerified(2), firstResult)
            assertEquals(1, postCount)
            assertTrue(TasksStore.acceptVerificationsKey("main") !in store.busy.value)
            assertTrue("reloadTodos must refresh after batch acceptance", todosReads > readsBefore)
            assertTrue(store.todos.value.all { it.isDone && it.ask == null })
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun tasksStoreMapsOlderHubUnsupportedWithoutThrowing() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val api = object : TasksApi {
                override suspend fun todos(): List<Todo> = emptyList()
                override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
                override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
                override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
                override suspend fun retryTask(todoId: String): Todo = error("unused")
                override suspend fun removeTask(todoId: String) = Unit
                override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
                override suspend fun today(conversation: String): FeedItem = error("unused")
                override suspend fun mainConversation(): String = "main"
                override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
            }
            val conn = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
                override val events = MutableSharedFlow<ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            }
            val store = TasksStore(api, conn, scope)
            val outcome = store.acceptVerifications("main", listOf(AcceptVerificationItem("t1"), AcceptVerificationItem("t2")))
            assertEquals(AcceptVerificationsFeedback.UnsupportedHub, outcome)
            assertTrue(TasksStore.acceptVerificationsKey("main") !in store.busy.value)
        } finally {
            scope.cancel()
        }
    }

    private class FakeCodedFailure(
        override val status: Int,
        override val code: String? = null,
        override val rawBody: String? = null,
    ) : RuntimeException("HTTP $status"), HubCodedFailure
}
