package persona.core.domain.tasks

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger

class TaskWatchControlTest {
    private class StubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class WatchApi(
        var rows: List<Todo>,
        var checkGate: CompletableDeferred<Unit>? = null,
        var failCheck: Throwable? = null,
    ) : TasksApi {
        val calls = mutableListOf<Triple<String, String, String?>>()
        var todoReads = 0

        override suspend fun todos(): List<Todo> {
            todoReads++
            return rows
        }

        override suspend fun checkTaskWatch(todoId: String, parkAt: String) {
            calls += Triple("check:$todoId", parkAt, currentCoroutineContext()[RequestManager]?.id)
            checkGate?.await()
            failCheck?.let { throw it }
        }

        override suspend fun stopTaskWatch(todoId: String, parkAt: String) {
            calls += Triple("stop:$todoId", parkAt, currentCoroutineContext()[RequestManager]?.id)
            rows = rows.map { row ->
                val wait = row.wait
                val watch = wait?.watch
                if (row.id == todoId && wait != null && watch != null && watch.parkAt == parkAt) {
                    row.copy(wait = wait.copy(watch = watch.copy(stopped = true)))
                } else row
            }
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
    }

    private fun watchTodo(
        id: String = "t-watch",
        parkAt: String = "2026-12-13T10:00:00Z",
        manager: String? = "work",
        stopped: Boolean? = null,
    ) = Todo(
        id = id,
        title = "Watch CI",
        origin = "main",
        manager = manager,
        wait = TodoWait(
            kind = TodoWaitKind.ExternalEvent,
            watch = TodoWaitWatch(
                parkAt = parkAt,
                machine = "build-box",
                command = "gh pr checks 42",
                intervalS = 120,
                timeoutS = 30,
                trigger = TodoWaitWatchTrigger.ExitCode,
                exitCode = 0,
                risk = TodoWaitWatchRisk.Low,
                stopped = stopped,
            ),
        ),
    )

    @Test
    fun `checkTaskWatch routes to todo manager, prevents duplicate in-flight calls, and reloads todos`() = runTest(UnconfinedTestDispatcher()) {
        val todo = watchTodo()
        val gate = CompletableDeferred<Unit>()
        val api = WatchApi(listOf(todo), checkGate = gate)
        val store = TasksStore(api, StubConnection(), backgroundScope)
        val readsBefore = api.todoReads

        val first = async { store.checkTaskWatch(todo, "2026-12-13T10:00:00Z") }
        assertTrue(TasksStore.watchControlKey(todo.id) in store.busy.value)

        // Concurrent tap is dropped without hitting the API a second time.
        assertFalse(store.checkTaskWatch(todo, "2026-12-13T10:00:00Z"))
        assertEquals(1, api.calls.size)

        gate.complete(Unit)
        assertTrue(first.await())
        assertFalse(TasksStore.watchControlKey(todo.id) in store.busy.value)
        assertEquals(Triple("check:t-watch", "2026-12-13T10:00:00Z", "work"), api.calls.single())
        assertTrue(api.todoReads > readsBefore)
    }

    @Test
    fun `stopTaskWatch marks the matching watch round stopped locally and clears busy on error`() = runTest(UnconfinedTestDispatcher()) {
        val todo = watchTodo()
        val api = WatchApi(listOf(todo), failCheck = IllegalStateException("policy refused"))
        val store = TasksStore(api, StubConnection(), backgroundScope)

        try {
            store.checkTaskWatch(todo, "2026-12-13T10:00:00Z")
            fail("Expected failure to propagate")
        } catch (err: IllegalStateException) {
            assertEquals("policy refused", err.message)
        }
        assertFalse(TasksStore.watchControlKey(todo.id) in store.busy.value)

        assertTrue(store.stopTaskWatch(todo, "2026-12-13T10:00:00Z"))
        assertEquals(true, store.todos.value.single().wait?.watch?.stopped)

        // Blank parkAt is a safe no-op.
        assertFalse(store.checkTaskWatch(todo, "   "))
        assertEquals(2, api.calls.size)
    }
}
