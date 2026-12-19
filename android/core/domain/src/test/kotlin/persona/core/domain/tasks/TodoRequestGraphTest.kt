package persona.core.domain.tasks

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Supervision
import persona.core.contracts.TODO_IMAGES_FEATURE
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoCausalTraceEvent
import persona.core.contracts.TodoCausalTraceResponse
import persona.core.contracts.TodoImage
import persona.core.contracts.TodoImageUpload
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi

class TodoRequestGraphTest {
    private fun session(mid: String, sid: String, status: String) = Session(
        machineId = mid,
        sessionId = sid,
        title = "Agent $sid",
        status = status,
    )

    @Test
    fun standaloneTodoReturnsNullGraph() {
        val solo = Todo(id = "solo", title = "Buy milk")
        assertNull(buildTodoRequestGraphFor("solo", listOf(solo), { null }))
    }

    @Test
    fun buildsLayeredDagForParentAndPiecesWithStatesAndLineage() {
        val parent = Todo(
            id = "req-1",
            title = "Ship Android B2",
            notes = "Your words: \"Align TodoImages, graph and trace with Web\"",
            createdAt = "2026-12-03T08:00:00Z",
        )
        val p1 = Todo(
            id = "p1",
            title = "Core contracts",
            partOf = "req-1",
            createdAt = "2026-12-03T08:01:00Z",
            doneAt = "2026-12-03T08:30:00Z",
            doneBy = "user",
        )
        val p2 = Todo(
            id = "p2",
            title = "Hub HTTP routes",
            partOf = "req-1",
            after = listOf("p1"),
            createdAt = "2026-12-03T08:02:00Z",
            agents = listOf(TodoAgent(machineId = "m1", sessionId = "s2")),
        )
        val p3 = Todo(
            id = "p3",
            title = "Detail Compose UI",
            partOf = "req-1",
            after = listOf("p2"),
            createdAt = "2026-12-03T08:03:00Z",
        )
        val p4 = Todo(
            id = "p4",
            title = "Parallel QA review",
            partOf = "req-1",
            createdAt = "2026-12-03T08:04:00Z",
            ask = TodoAsk(verdict = "Approve layout?", outcome = "decide", askedAt = "2026-12-03T08:10:00Z", question = "Approve layout?"),
        )
        val sessions = mapOf(SessionKey("m1", "s2") to session("m1", "s2", "working"))
        val todos = listOf(parent, p1, p2, p3, p4)

        val graph = buildTodoRequestGraphFor("p3", todos, sessions::get)
        assertNotNull(graph)
        graph!!
        assertEquals("req-1", graph.rootTodo?.id)
        assertEquals("Ship Android B2", graph.rootTitle)
        assertEquals("Align TodoImages, graph and trace with Web", graph.rootQuote)
        assertEquals(3, graph.layers)
        assertEquals(1, graph.doneCount)
        assertEquals(4, graph.totalCount)

        val byId = graph.nodes.associateBy { it.todoId }
        assertEquals(1, byId["p1"]?.layer)
        assertEquals(GraphNodeState.Done, byId["p1"]?.state)
        assertEquals(2, byId["p2"]?.layer)
        assertEquals(GraphNodeState.Working, byId["p2"]?.state)
        assertEquals(3, byId["p3"]?.layer)
        assertEquals(GraphNodeState.Queued, byId["p3"]?.state)
        assertEquals(listOf("Hub HTTP routes"), byId["p3"]?.waitsFor?.map { it.title })
        assertEquals(1, byId["p4"]?.layer)
        assertEquals(GraphNodeState.NeedsYou, byId["p4"]?.state)

        // Edge into queued p3 is dashed; edge into working p2 is solid.
        assertTrue(graph.edges.any { it.from == "todo:p2" && it.to == "todo:p3" && it.dashed })
        assertTrue(graph.edges.any { it.from == "todo:p1" && it.to == "todo:p2" && !it.dashed })

        // Lineage of p2 includes root, p1, p2, p3 but excludes parallel branch p4.
        val lin = requestGraphLineage(graph, nodeKey("p2"))
        assertTrue(ROOT_NODE_KEY in lin)
        assertTrue("todo:p1" in lin)
        assertTrue("todo:p2" in lin)
        assertTrue("todo:p3" in lin)
        assertFalse("todo:p4" in lin)
    }

    @Test
    fun breaksDependencyCyclesAndHonorsExternalPrerequisiteBlockers() {
        val a = Todo(id = "a", title = "Step A", after = listOf("b"), createdAt = "2026-12-03T08:00:00Z")
        val b = Todo(
            id = "b",
            title = "Step B",
            after = listOf("a"),
            prerequisiteBlockers = listOf("missing-ext"),
            createdAt = "2026-12-03T08:01:00Z",
        )
        val graph = buildTodoRequestGraphFor("a", listOf(a, b), { null })!!
        assertEquals(2, graph.nodes.size)
        val nodeB = graph.nodes.first { it.todoId == "b" }
        assertEquals(GraphNodeState.Queued, nodeB.state)
        assertEquals(listOf(""), nodeB.waitsFor.map { it.title })
    }

    @Test
    fun resolvesCrossRequestAfterTitlesWithoutRawIds() {
        val otherRoot = Todo(id = "req-other", title = "Other request")
        val otherPiece = Todo(id = "todo_ext_1", title = "Migrate billing schema", partOf = "req-other")
        val root = Todo(id = "req-main", title = "Main request")
        val piece = Todo(
            id = "todo_main_1",
            title = "Switch checkout endpoint",
            partOf = "req-main",
            after = listOf("todo_ext_1", "todo_deleted_9"),
        )
        val graph = buildTodoRequestGraphFor("todo_main_1", listOf(otherRoot, otherPiece, root, piece), { null })!!
        val node = graph.nodes.first { it.todoId == "todo_main_1" }
        assertEquals(GraphNodeState.Queued, node.state)
        assertEquals(listOf("Migrate billing schema", ""), node.waitsFor.map { it.title })
    }

    @Test
    fun mapsFailedCancelledAndReviewStates() {
        val root = Todo(id = "r", title = "Root")
        val failed = Todo(id = "f", title = "Failed start", partOf = "r", startError = "offline")
        val cancelled = Todo(id = "c", title = "Cancelled", partOf = "r", cancelledAt = "2026-12-03T09:00:00Z", cancelledReason = "duplicate")
        val review = Todo(
            id = "rev",
            title = "Auto done unseen",
            partOf = "r",
            doneAt = "2026-12-03T09:05:00Z",
            doneBy = "auto",
            supervision = Supervision(state = "pending_review"),
        )
        val ready = Todo(id = "rdy", title = "Ready piece", partOf = "r")
        val graph = buildTodoRequestGraphFor("r", listOf(root, failed, cancelled, review, ready), { null })!!
        val states = graph.nodes.associate { it.todoId to it.state }
        assertEquals(GraphNodeState.Failed, states["f"])
        assertEquals(GraphNodeState.Cancelled, states["c"])
        assertEquals(GraphNodeState.Review, states["rev"])
        assertEquals(GraphNodeState.Ready, states["rdy"])
    }

    @Test
    fun extractsOwnerQuoteAcrossLanguages() {
        assertEquals("Build it clean", extractRequestQuote("用户原话（10:00）：「Build it clean」"))
        assertEquals("Check logs", extractRequestQuote("Your words: \"Check logs\""))
        assertEquals("確認して", extractRequestQuote("ユーザーの言葉：確認して"))
    }

    @Test
    fun tasksStoreForwardsTodoImagesAndCausalTraceCalls() = runBlocking {
        val png = byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47)
        val captured = mutableListOf<String>()
        val api = object : TasksApi {
            override val features = MutableStateFlow(setOf(TODO_IMAGES_FEATURE))
            override suspend fun todos() = emptyList<Todo>()
            override suspend fun createTodoWithImages(
                title: String,
                notes: String,
                due: persona.core.contracts.TodoDue?,
                images: List<TodoImageUpload>,
                operationId: String?,
            ): Todo {
                captured += "create:$title:${images.size}:$operationId"
                return Todo(
                    id = "t-new",
                    title = title,
                    images = images.map { TodoImage(id = it.id, mime = it.mime, url = "/api/v1/todos/t-new/images/${it.id}") },
                )
            }
            override suspend fun todoImageBytes(todoId: String, imageId: String, manager: String?): ByteArray {
                captured += "img:$todoId:$imageId:$manager"
                return png
            }
            override suspend fun todoCausalTrace(todoId: String, manager: String?): TodoCausalTraceResponse {
                captured += "trace:$todoId:$manager"
                return TodoCausalTraceResponse(
                    todoId = todoId,
                    events = listOf(TodoCausalTraceEvent(id = "e1", category = "lifecycle", summary = "Created")),
                    count = 1,
                )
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
        assertTrue(store.todoImagesSupported)
        val created = store.createTodoWithImages(
            title = "With photo",
            images = listOf(TodoImageUpload("img-1", "image/png", "AA==")),
            operationId = "op-1",
        )
        assertEquals("t-new", created.id)
        assertArrayEquals(png, store.todoImageBytes("t-new", "img-1", "mgr-a"))
        val trace = store.causalTrace("t-new", "mgr-a")!!
        assertEquals(1, trace.events.size)
        assertEquals(
            listOf("create:With photo:1:op-1", "img:t-new:img-1:mgr-a", "trace:t-new:mgr-a"),
            captured,
        )
    }
}
