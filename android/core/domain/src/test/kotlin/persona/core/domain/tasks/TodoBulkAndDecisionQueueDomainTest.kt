package persona.core.domain.tasks

import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneOffset
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DecisionReview
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoDecisionBatchItem
import persona.core.contracts.TodoDecisionBatchResponse
import persona.core.contracts.TodoDecisionBatchResult
import persona.core.contracts.TodoDue
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.OwnerAsk
import persona.core.contracts.generated.TodoDecisionCauseKind
import persona.core.contracts.generated.TodoDecisionGroup
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoID
import persona.core.contracts.generated.TodoSummary
import kotlin.coroutines.coroutineContext

class TodoBulkAndDecisionQueueDomainTest {
    private class StubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class FakeApi(var rows: List<Todo>) : TasksApi {
        val clearedDue = mutableListOf<String>()
        val priorities = mutableListOf<Pair<String, String>>()
        val batches = mutableListOf<Pair<String?, List<TodoDecisionBatchItem>>>()
        var failClear = false
        var failPriority = false
        var todosReads = 0

        override suspend fun todos(): List<Todo> {
            todosReads++
            return rows
        }

        override suspend fun clearTodoDue(id: String): Todo {
            if (failClear) error("clear failed")
            clearedDue += id
            return rows.first { it.id == id }.withoutDue()
        }

        override suspend fun setTodoPriority(id: String, priority: String): Todo {
            if (failPriority) error("priority failed")
            priorities += id to priority
            return rows.first { it.id == id }.copy(priority = priority.ifEmpty { null })
        }

        override suspend fun submitTodoDecisionsBatch(items: List<TodoDecisionBatchItem>): TodoDecisionBatchResponse {
            val mgr = coroutineContext[RequestManager]?.id
            batches += mgr to items
            return TodoDecisionBatchResponse(
                results = items.map { TodoDecisionBatchResult(todoId = it.todoId, ok = true) },
                succeeded = items.size,
                failed = 0,
            )
        }

        override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
    }

    @Test
    fun dueForDayPreservesTimeOfDayForTimedTodosAndUsesAllDayOtherwise() {
        val zone = ZoneOffset.UTC
        val timed = Todo("t1", title = "Timed", dueAt = "2026-12-03T15:30:00Z")
        val allDay = Todo("t2", title = "Day", dueDate = "2026-12-03")
        val undated = Todo("t3", title = "None")
        val target = LocalDate.of(2026, 12, 8)

        assertEquals(TodoDue.At(Instant.parse("2026-12-08T15:30:00Z")), timed.dueForDay(target, zone))
        assertEquals(TodoDue.Day(target), allDay.dueForDay(target, zone))
        assertEquals(TodoDue.Day(target), undated.dueForDay(target, zone))
    }

    @Test
    fun bulkDuePresetsComputesTodayTomorrowAndNextWeekStart() {
        // 2026-12-03 is Thursday
        val now = Instant.parse("2026-12-03T10:00:00Z")
        val presets = bulkDuePresets(now, ZoneOffset.UTC, DayOfWeek.MONDAY)
        assertEquals(LocalDate.of(2026, 12, 3), presets.today)
        assertEquals(LocalDate.of(2026, 12, 4), presets.tomorrow)
        assertEquals(LocalDate.of(2026, 12, 7), presets.nextWeek)
    }

    @Test
    fun pendingDecisionItemsMatchesServerEligibilityAndExtractsRoundIds() {
        val eligibleView = Todo(
            id = "t1",
            title = "Deploy build",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Deploy?",
                askedAt = "2026-12-03T08:00:00Z",
                whyOwner = "irreversible",
                options = listOf(TodoDecisionOption(label = "Deploy"), TodoDecisionOption(label = "Hold")),
            ),
            view = TodoSummary(
                asks = listOf(
                    OwnerAsk(
                        id = "todo:decision@2026-12-03T08:00:00Z",
                        kind = "decision",
                        home = "todo",
                        round = "2026-12-03T08:00:00Z",
                    ),
                ),
            ),
        )
        val eligibleLegacy = Todo(
            id = "t2",
            title = "Merge PR",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Merge?",
                askedAt = "2026-12-03T09:00:00Z",
                options = listOf(TodoDecisionOption(label = "Merge")),
            ),
        )
        val closed = eligibleLegacy.copy(id = "t3", doneAt = "2026-12-03T09:30:00Z")
        val dismissed = eligibleLegacy.copy(id = "t4", decisionReview = DecisionReview(dismissalId = "dis_1"))
        val noOptions = eligibleLegacy.copy(id = "t5", ask = eligibleLegacy.ask!!.copy(options = emptyList()))

        val items = pendingDecisionItems(listOf(eligibleView, eligibleLegacy, closed, dismissed, noOptions)) {
            if (it == "t1") "Release" else null
        }
        assertEquals(listOf("t1", "t2"), items.map { it.todoId })
        assertEquals("todo:decision@2026-12-03T08:00:00Z", items[0].askId)
        assertTrue(items[0].requiresConfirmation)
        assertEquals("Release", items[0].directionLabel)
        assertEquals("todo:decision@2026-12-03T09:00:00Z", items[1].askId)
        assertFalse(items[1].requiresConfirmation)
    }

    @Test
    fun clusterPendingDecisionsGroupsAppendsRemainingAndStripsUnsafeUrls() {
        val ask = TodoAsk(outcome = "decide", verdict = "Choose", askedAt = "2026-12-03T08:00:00Z", options = listOf(TodoDecisionOption(label = "Yes")))
        val items = listOf(
            PendingDecisionItem("t1", "One", "todo:decision@1", "2026-12-03T08:00:00Z", ask),
            PendingDecisionItem("t2", "Two", "todo:decision@2", "2026-12-03T08:00:00Z", ask),
            PendingDecisionItem("t3", "Three", "todo:decision@3", "2026-12-03T08:00:00Z", ask),
        )
        val groups = listOf(
            TodoDecisionGroup(
                key = "pr:1",
                causeKind = TodoDecisionCauseKind.SharedPr,
                label = "PR #1",
                url = "https://github.com/org/repo/pull/1",
                todoIds = listOf(TodoID("t1"), TodoID("t2")),
                count = 2,
            ),
            TodoDecisionGroup(
                key = "dup",
                causeKind = TodoDecisionCauseKind.SharedBlocker,
                label = "Unsafe",
                url = "javascript:alert(1)",
                todoIds = listOf(TodoID("t1")),
                count = 1,
            ),
        )
        val clustered = clusterPendingDecisions(items, groups, "Other decisions")!!
        assertEquals(2, clustered.size)
        assertEquals(listOf("t1", "t2"), clustered[0].items.map { it.todoId })
        assertEquals("https://github.com/org/repo/pull/1", clustered[0].url)
        assertEquals("standalone:unlisted", clustered[1].key)
        assertEquals(listOf("t3"), clustered[1].items.map { it.todoId })
        assertNull(clusterPendingDecisions(items, emptyList(), "Other"))
    }

    @Test
    fun tasksStoreClearDuePriorityAndMultiManagerBatchSubmission() = runTest {
        val t1 = Todo("t1", title = "A", dueDate = "2026-12-05", manager = null)
        val t2 = Todo("t2", title = "B", priority = null, manager = "work")
        val api = FakeApi(listOf(t1, t2))
        val store = TasksStore(api, StubConnection(), backgroundScope)
        store.reloadTodos(); runCurrent()

        store.clearTodoDue("t1")
        assertNull(store.todos.value.first { it.id == "t1" }.dueDate)
        assertEquals(listOf("t1"), api.clearedDue)

        api.failPriority = true
        val failed = runCatching { store.setTodoPriority("t2", "high") }
        assertTrue(failed.isFailure)
        assertNull("failed priority update must roll back", store.todos.value.first { it.id == "t2" }.priority)

        api.failPriority = false
        store.setTodoPriority("t2", "high")
        assertEquals("high", store.todos.value.first { it.id == "t2" }.priority)

        val readsBefore = api.todosReads
        val batchRes = store.submitDecisionBatch(
            listOf(
                TodoDecisionBatchItem("t1", option = "Go"),
                TodoDecisionBatchItem("t2", reply = "Approved"),
            ),
        )
        runCurrent()
        assertEquals(2, batchRes.succeeded)
        assertEquals(0, batchRes.failed)
        assertEquals(listOf("t1", "t2"), batchRes.results.map { it.todoId })
        assertEquals(2, api.batches.size)
        assertEquals(null, api.batches[0].first)
        assertEquals("work", api.batches[1].first)
        assertTrue("successful batch triggers todos reload", api.todosReads > readsBefore)
    }
}
