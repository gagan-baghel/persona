package persona.core.domain.tasks

import java.io.File
import java.time.Instant
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodosPageResponse
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.api.TodoListSnapshot
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoBoardDueGroup
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.generated.TodoBoardProjection
import persona.core.contracts.generated.TodoID

class TodoDueGroupsTest {
    private fun fixtureFile(): File {
        System.getProperty("persona.repo.root")?.let { root ->
            val candidate = File(root, "spec/fixtures/todo-board/cases.json")
            if (candidate.isFile) return candidate
        }
        var dir: File? = File(System.getProperty("user.dir")).absoluteFile
        while (dir != null) {
            val candidate = File(dir, "spec/fixtures/todo-board/cases.json")
            if (candidate.isFile) return candidate
            dir = dir.parentFile
        }
        error("Cannot locate spec/fixtures/todo-board/cases.json")
    }

    private fun loadMergedManagersFixture(): Pair<List<Todo>, TodoBoardDue> {
        val root = JsonCodec.parseToJsonElement(fixtureFile().readText()).jsonObject
        val cases: JsonArray = root.getValue("cases").jsonArray
        val mergedCase: JsonObject = cases.first {
            it.jsonObject.getValue("name").jsonPrimitive.content == "merged_managers"
        }.jsonObject
        val expectedList = mergedCase.getValue("expected").jsonObject.getValue("list")
        val page = JsonCodec.decodeFromJsonElement(TodosPageResponse.serializer(), expectedList)
        val due = requireNotNull(page.board?.due) { "merged_managers fixture must carry board.due" }
        return page.todos to due
    }

    @Test
    fun mapsFixtureBoardDueInHubOrderWithHubCountsAndFilteredCountsAndSkipsUnknown() {
        val (todos, due) = loadMergedManagersFixture()
        assertEquals("2026-12-05T17:00:00+08:00", due.nextBoundary)
        assertEquals("Asia/Shanghai", due.zone)
        assertTrue(hasKnownDueBuckets(due))

        val byId = todos.associateBy { it.id }

        // Unfiltered: exact hub order and hub counts.
        val sections = consumeBoardDue(due, byId, narrowed = false)
        assertEquals(listOf(TodoBoardDueKey.Overdue, TodoBoardDueKey.DueToday, TodoBoardDueKey.Later), sections.map { it.key })
        assertEquals(
            listOf(
                listOf("todo_a_pr"),
                listOf("todo_a_decision", "todo_b_decision"),
                listOf("todo_a_report", "todo_b_pr"),
            ),
            sections.map { sec -> sec.items.map { it.id } },
        )
        assertEquals(listOf(1, 2, 2), sections.map { it.count })

        // Unfiltered with an unloaded row still keeps the hub's total_count.
        val partialById = byId.filterKeys { it != "todo_b_pr" }
        val partialSections = consumeBoardDue(due, partialById, narrowed = false)
        assertEquals(listOf("todo_a_report"), partialSections.last().items.map { it.id })
        assertEquals(2, partialSections.last().count)

        // Filtered/searched: hides non-matching rows, counts shown rows, and omits emptied buckets.
        val filteredById = byId.filterKeys { it in setOf("todo_a_decision", "todo_b_pr") }
        val filteredSections = consumeBoardDue(due, filteredById, narrowed = true)
        assertEquals(listOf(TodoBoardDueKey.DueToday, TodoBoardDueKey.Later), filteredSections.map { it.key })
        assertEquals(listOf(listOf("todo_a_decision"), listOf("todo_b_pr")), filteredSections.map { s -> s.items.map { it.id } })
        assertEquals(listOf(1, 1), filteredSections.map { it.count })

        // Unknown bucket key is skipped without dropping known buckets, and duplicate ids are not drawn twice.
        val withUnknownAndDup = due.copy(
            groups = due.groups + listOf(
                TodoBoardDueGroup(
                    key = TodoBoardDueKey.Unknown("next_week"),
                    totalCount = 1,
                    visibleCount = 1,
                    todoIds = listOf(TodoID("todo_a_pr")),
                ),
            ),
        )
        val sanitized = consumeBoardDue(withUnknownAndDup, byId, narrowed = false)
        assertEquals(listOf(TodoBoardDueKey.Overdue, TodoBoardDueKey.DueToday, TodoBoardDueKey.Later), sanitized.map { it.key })
    }

    @Test
    fun omitsEmptyBucketsAndPreservesExplicitHubRowOrderWithoutSorting() {
        val todos = listOf("a", "b", "c", "d").map { Todo(id = it, title = "Todo $it") }
        val due = TodoBoardDue(
            groups = listOf(
                TodoBoardDueGroup(
                    key = TodoBoardDueKey.Overdue,
                    totalCount = 2,
                    visibleCount = 2,
                    // Deliberately non-alphabetical to verify client does not re-sort.
                    todoIds = listOf(TodoID("c"), TodoID("a")),
                ),
                TodoBoardDueGroup(
                    key = TodoBoardDueKey.DueToday,
                    totalCount = 0,
                    visibleCount = 0,
                    todoIds = emptyList(),
                ),
                TodoBoardDueGroup(
                    key = TodoBoardDueKey.Later,
                    totalCount = 2,
                    visibleCount = 2,
                    // "a" is duplicated from Overdue and must be skipped on the second occurrence.
                    todoIds = listOf(TodoID("d"), TodoID("a"), TodoID("b")),
                ),
            ),
        )
        val sections = consumeBoardDue(due, todos.associateBy { it.id }, narrowed = false)
        assertEquals(listOf(TodoBoardDueKey.Overdue, TodoBoardDueKey.Later), sections.map { it.key })
        assertEquals(listOf(listOf("c", "a"), listOf("d", "b")), sections.map { s -> s.items.map { it.id } })
        assertEquals(listOf(2, 2), sections.map { it.count })
    }

    @Test
    fun recognizesKnownDueBucketsOnlyWhenAtLeastOneKnownKeyExists() {
        assertFalse(hasKnownDueBuckets(null))
        assertFalse(hasKnownDueBuckets(TodoBoardDue(groups = emptyList())))
        assertFalse(
            hasKnownDueBuckets(
                TodoBoardDue(
                    groups = listOf(
                        TodoBoardDueGroup(key = TodoBoardDueKey.Unknown("next_week"), totalCount = 1, visibleCount = 1),
                    ),
                ),
            ),
        )
        assertTrue(
            hasKnownDueBuckets(
                TodoBoardDue(
                    groups = listOf(
                        TodoBoardDueGroup(key = TodoBoardDueKey.Overdue, totalCount = 0, visibleCount = 0),
                    ),
                ),
            ),
        )
    }

    @Test
    fun groupingOfferedAndResolvedRespectsHubCapabilitiesWithoutOverwritingChoice() {
        assertEquals(TodoListGrouping.DueDate, TodoListGrouping.of("due"))
        assertEquals(TodoListGrouping.Status, TodoListGrouping.of("unknown_grouping"))

        assertEquals(listOf(TodoListGrouping.Status), TodoListGrouping.offered(hasDirections = false, hasDue = false))
        assertEquals(listOf(TodoListGrouping.Status, TodoListGrouping.DueDate), TodoListGrouping.offered(hasDirections = false, hasDue = true))
        assertEquals(listOf(TodoListGrouping.Status, TodoListGrouping.Direction), TodoListGrouping.offered(hasDirections = true, hasDue = false))
        assertEquals(
            listOf(TodoListGrouping.Status, TodoListGrouping.DueDate, TodoListGrouping.Direction),
            TodoListGrouping.offered(hasDirections = true, hasDue = true),
        )

        assertEquals(TodoListGrouping.Status, TodoListGrouping.resolve(TodoListGrouping.DueDate, hasDirections = true, hasDue = false))
        assertEquals(TodoListGrouping.DueDate, TodoListGrouping.resolve(TodoListGrouping.DueDate, hasDirections = false, hasDue = true))
        assertEquals(TodoListGrouping.Status, TodoListGrouping.resolve(TodoListGrouping.Direction, hasDirections = false, hasDue = true))
        assertEquals(TodoListGrouping.Direction, TodoListGrouping.resolve(TodoListGrouping.Direction, hasDirections = true, hasDue = false))
    }

    @Test
    fun parsesDueBoundariesAndSchedulesGraceAndBoundedPastRetries() = runTest {
        val boundary = "2026-12-06T00:00:00+08:00"
        val at = requireNotNull(parseDueBoundary(boundary))
        assertEquals(Instant.parse("2026-12-05T16:00:00Z"), at)
        assertEquals(at, parseDueBoundary("2026-12-05T16:00:00.000000000Z"))
        assertNull(parseDueBoundary(null))
        assertNull(parseDueBoundary(""))
        assertNull(parseDueBoundary("not-a-timestamp"))

        // Delay calculations
        assertEquals(91_000L, dueBoundaryDelayMs(at, at.minusSeconds(90), tried = 0))
        assertEquals(DUE_BOUNDARY_STEP_MS, dueBoundaryDelayMs(at, at.minusSeconds(3L * 86_400L), tried = 0))
        assertEquals(DUE_BOUNDARY_GRACE_MS, dueBoundaryDelayMs(at, at.plusSeconds(5), tried = 0))
        assertEquals(DUE_BOUNDARY_RETRY_MS, dueBoundaryDelayMs(at, at.plusSeconds(5), tried = 1))

        // Future boundary 90s away: delays 91s, refreshes once, then retries bounded if unchanged.
        run {
            var now = at.minusSeconds(90)
            val delays = mutableListOf<Long>()
            var refreshes = 0
            runDueBoundaryRefresh(
                boundary = boundary,
                nowProvider = { now },
                delayFn = { ms ->
                    delays += ms
                    now = now.plusMillis(ms)
                },
                onRefresh = { refreshes += 1 },
            )
            assertEquals(listOf(91_000L, DUE_BOUNDARY_RETRY_MS, DUE_BOUNDARY_RETRY_MS), delays)
            assertEquals(DUE_BOUNDARY_MAX_TRIES, refreshes)
        }

        // Far-future boundary (13h away): sleeps in 6h steps without refreshing early, then refreshes just after boundary.
        run {
            var now = at.minusSeconds(13L * 3600L)
            val delays = mutableListOf<Long>()
            val refreshTimes = mutableListOf<Instant>()
            runDueBoundaryRefresh(
                boundary = boundary,
                nowProvider = { now },
                delayFn = { ms ->
                    delays += ms
                    now = now.plusMillis(ms)
                },
                onRefresh = { refreshTimes += now },
            )
            assertEquals(
                listOf(
                    DUE_BOUNDARY_STEP_MS,
                    DUE_BOUNDARY_STEP_MS,
                    3_600_000L + DUE_BOUNDARY_GRACE_MS,
                    DUE_BOUNDARY_RETRY_MS,
                    DUE_BOUNDARY_RETRY_MS,
                ),
                delays,
            )
            assertEquals(DUE_BOUNDARY_MAX_TRIES, refreshTimes.size)
            assertFalse(refreshTimes.first().isBefore(at))
            assertEquals(at.plusMillis(DUE_BOUNDARY_GRACE_MS), refreshTimes.first())
        }

        // Past boundary: retries bounded times (grace, retry, retry) and stops.
        run {
            var now = at.plusSeconds(300)
            val delays = mutableListOf<Long>()
            var refreshes = 0
            runDueBoundaryRefresh(
                boundary = boundary,
                nowProvider = { now },
                delayFn = { ms ->
                    delays += ms
                    now = now.plusMillis(ms)
                },
                onRefresh = { refreshes += 1 },
            )
            assertEquals(listOf(DUE_BOUNDARY_GRACE_MS, DUE_BOUNDARY_RETRY_MS, DUE_BOUNDARY_RETRY_MS), delays)
            assertEquals(DUE_BOUNDARY_MAX_TRIES, refreshes)
        }

        // Null / invalid boundary does nothing.
        run {
            var refreshes = 0
            runDueBoundaryRefresh(boundary = null, delayFn = { error("should not delay") }, onRefresh = { refreshes += 1 })
            assertEquals(0, refreshes)
        }
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun tasksStorePublishesBoardAndBoardsByManagerFromTodoListSnapshot() = runTest {
        val (todos, due) = loadMergedManagersFixture()
        val board = TodoBoardProjection(due = due)
        val perManager = mapOf("assistant" to board)
        val api = object : TasksApi {
            override suspend fun todos(): List<Todo> = todos
            override suspend fun todoList(): TodoListSnapshot = TodoListSnapshot(
                todos = todos,
                board = board,
                boardsByManager = perManager,
            )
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
        val hub = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val store = TasksStore(api, hub, backgroundScope)
        store.reloadTodos()
        runCurrent()
        assertEquals(board, store.todoListMetadata.value.board)
        assertEquals(perManager, store.todoListMetadata.value.boardsByManager)
    }
}
