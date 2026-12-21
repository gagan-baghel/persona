package persona.core.domain.tasks

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskPrerequisite
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.TodoID
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind

class TodoDependenciesTest {
    @Test
    fun resolvesPrerequisitesByTitleNeverExposingRawIds() {
        val openCrossRequest = Todo(id = "todo_1", title = "Migrate auth schema", partOf = "req_other")
        val doneTask = Todo(id = "todo_2", title = "Seed fixtures", doneAt = "2026-12-10T09:00:00Z", doneBy = "user")
        val cancelledTask = Todo(
            id = "todo_3",
            title = "Legacy sync",
            doneAt = "2026-12-10T09:00:00Z",
            cancelledAt = "2026-12-10T09:00:00Z",
        )
        val target = Todo(
            id = "todo_target",
            title = "Ship Android beta",
            after = listOf("todo_1", "todo_2", "todo_3", "todo_deleted_99"),
            prerequisites = listOf(
                TaskPrerequisite(todoId = TodoID("todo_server_only"), title = "Server-provided title", done = false),
            ),
        )
        val byId = listOf(openCrossRequest, doneTask, cancelledTask, target).associateBy { it.id }

        val resolved = resolveTodoPrerequisites(target, byId)
        assertEquals(
            listOf("todo_1", "todo_2", "todo_3", "todo_deleted_99", "todo_server_only"),
            resolved.map { it.id },
        )
        assertEquals("Migrate auth schema", resolved[0].title)
        assertEquals(TodoPrerequisiteState.Open, resolved[0].state)
        assertTrue(resolved[0].openable)
        assertTrue(resolved[0].removable)

        assertEquals("Seed fixtures", resolved[1].title)
        assertEquals(TodoPrerequisiteState.Done, resolved[1].state)

        assertEquals("Legacy sync", resolved[2].title)
        assertEquals(TodoPrerequisiteState.Cancelled, resolved[2].state)

        // Deleted target must NEVER fall back to raw todo_ ID.
        assertNull(resolved[3].title)
        assertFalse(resolved[3].openable)
        assertTrue(resolved[3].removable)

        assertEquals("Server-provided title", resolved[4].title)
        assertTrue(resolved[4].openable)
        assertFalse(resolved[4].removable)
    }

    @Test
    fun resolvesUnmetPrerequisitesAndOpenDependents() {
        val prereqOpen = Todo(id = "todo_a", title = "Prepare release notes", createdAt = "2026-12-10T08:00:00Z")
        val prereqDone = Todo(id = "todo_b", title = "Run benchmarks", doneAt = "2026-12-10T08:30:00Z")
        val target = Todo(
            id = "todo_c",
            title = "Publish build",
            after = listOf("todo_a", "todo_b"),
            createdAt = "2026-12-10T09:00:00Z",
        )
        val openDependent = Todo(
            id = "todo_d",
            title = "Announce launch",
            after = listOf("todo_c"),
            createdAt = "2026-12-10T10:00:00Z",
        )
        val closedDependent = Todo(
            id = "todo_e",
            title = "Old announcement",
            after = listOf("todo_c"),
            doneAt = "2026-12-10T11:00:00Z",
        )
        val todos = listOf(prereqOpen, prereqDone, target, openDependent, closedDependent)
        val byId = todos.associateBy { it.id }

        val unmet = resolveUnmetTodoPrerequisites(target, byId)
        assertEquals(listOf("Prepare release notes"), unmet.map { it.title })

        val blocks = resolveTodoDependents(target, todos)
        assertEquals(listOf(TodoDependentItem("todo_d", "Announce launch")), blocks)
    }

    @Test
    fun eligibleAfterCandidatesExcludeSelfExistingParentClosedDifferentManagerAndCycles() {
        val parent = Todo(id = "todo_parent", title = "Release epic")
        val existing = Todo(id = "todo_existing", title = "Already prerequisite")
        val target = Todo(
            id = "todo_target",
            title = "Current task",
            partOf = "todo_parent",
            after = listOf("todo_existing"),
            manager = "assistant",
        )
        val directDependent = Todo(id = "todo_dep_1", title = "Waits on current", after = listOf("todo_target"))
        val transitiveDependent = Todo(id = "todo_dep_2", title = "Waits on dep 1", after = listOf("todo_dep_1"))
        val doneTodo = Todo(id = "todo_done", title = "Already finished", doneAt = "2026-12-10T08:00:00Z")
        val otherManager = Todo(id = "todo_other_mgr", title = "Ops task", manager = "ops")
        val eligible1 = Todo(id = "todo_ok_1", title = "Audit API tokens", manager = "assistant")
        val eligible2 = Todo(id = "todo_ok_2", title = "Audit billing logs")

        val all = listOf(
            parent,
            existing,
            target,
            directDependent,
            transitiveDependent,
            doneTodo,
            otherManager,
            eligible1,
            eligible2,
        )

        val unfiltered = eligibleAfterCandidates(target, all)
        assertEquals(listOf("todo_ok_1", "todo_ok_2"), unfiltered.map { it.id })

        val filtered = eligibleAfterCandidates(target, all, query = "tokens")
        assertEquals(listOf("todo_ok_1"), filtered.map { it.id })
    }

    @Test
    fun resolveWaitHandoffTitleNeverReturnsRawId() {
        val byId = mapOf("todo_1" to Todo(id = "todo_1", title = "Review schema"))
        val withTitle = TodoWait(
            kind = TodoWaitKind.TodoHandoff,
            waitingOn = "Custom title",
            handoffTodoId = TodoID("todo_1"),
        )
        assertEquals("Custom title", resolveWaitHandoffTitle(withTitle, byId))

        val withRawIdInWaitingOn = TodoWait(
            kind = TodoWaitKind.TodoHandoff,
            waitingOn = "todo_1",
            handoffTodoId = TodoID("todo_1"),
        )
        assertEquals("Review schema", resolveWaitHandoffTitle(withRawIdInWaitingOn, byId))

        val deletedTarget = TodoWait(
            kind = TodoWaitKind.TodoHandoff,
            waitingOn = "todo_missing",
            handoffTodoId = TodoID("todo_missing"),
        )
        assertNull(resolveWaitHandoffTitle(deletedTarget, byId))
    }

    @Test
    fun tasksStoreSetTodoAfterCleansIdsAndUpdatesFlow() = runBlocking {
        var captured: Pair<String, List<String>>? = null
        val initial = listOf(
            Todo(id = "todo_a", title = "Prepare data"),
            Todo(id = "todo_b", title = "Run export"),
        )
        val api = object : TasksApi {
            override suspend fun todos() = initial
            override suspend fun setTodoAfter(id: String, after: List<String>): Todo {
                captured = id to after
                return Todo(id = id, title = "Run export", after = after, prerequisiteBlockers = after)
            }
            override suspend fun feed(conversation: String, since: String?) = FeedResponse(emptyList(), emptyMap())
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String? = null
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        val conn = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.Online)
            override val events = MutableSharedFlow<ServerEvent>()
            override val lastHello = Hello(serverVersion = "1.0.0", protocol = 1)
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val store = TasksStore(api, conn, CoroutineScope(Dispatchers.Unconfined))
        store.reloadTodos()

        val updated = store.setTodoAfter("todo_b", listOf(" todo_a ", "", "todo_a"))
        assertEquals("todo_b" to listOf("todo_a"), captured)
        assertEquals(listOf("todo_a"), updated.after)
        assertEquals(listOf("todo_a"), store.todos.value.first { it.id == "todo_b" }.after)
    }
}
