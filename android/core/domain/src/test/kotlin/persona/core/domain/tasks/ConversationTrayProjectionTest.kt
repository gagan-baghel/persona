package persona.core.domain.tasks

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AssistantTrayEvent
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.FeedPageReader
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayEntries
import persona.core.contracts.generated.ConversationTrayEntry
import persona.core.contracts.generated.ConversationTrayEpoch
import persona.core.contracts.generated.ConversationTrayRow
import persona.core.contracts.generated.ConversationTrayRowKey

/**
 * Unit tests for [newerTray], [withTrayRunning], and [TasksStore] per-conversation tray persistence
 * (aligned with `web/src/lib/conversation-tray.test.ts`, #25810, #26144).
 */
class ConversationTrayProjectionTest {
    private val at = "2026-12-08T09:00:00Z"

    private fun task(id: String, partOf: String? = null): RunningEntry.Task = RunningEntry.Task(
        todo = Todo(id = id, title = id, origin = "main", createdAt = at, updatedAt = at, partOf = partOf),
        status = TriageStatus.Working,
    )

    private fun tray(
        running: ConversationTrayEntry?,
        rev: Int = 1,
        epoch: String = "e1",
    ): ConversationTray = ConversationTray(
        epoch = ConversationTrayEpoch(epoch),
        rev = rev,
        asOf = 1796000000000L,
        entries = ConversationTrayEntries(running = running),
    )

    private fun row(key: String, root: String? = null, uncounted: Boolean? = null): ConversationTrayRow =
        ConversationTrayRow(
            key = ConversationTrayRowKey(key),
            root = root?.let(::ConversationTrayRowKey),
            uncounted = uncounted,
        )

    @Test fun newerTrayKeepsHighestRevPerEpochAndAcceptsNewEpoch() {
        assertTrue(newerTray(null, tray(ConversationTrayEntry(n = 0), rev = 1)))
        assertFalse(newerTray(tray(ConversationTrayEntry(n = 0), rev = 3), tray(ConversationTrayEntry(n = 0), rev = 2)))
        assertTrue(newerTray(tray(ConversationTrayEntry(n = 0), rev = 3), tray(ConversationTrayEntry(n = 0), rev = 3)))
        assertTrue(newerTray(tray(ConversationTrayEntry(n = 0), rev = 3, epoch = "e1"), tray(ConversationTrayEntry(n = 0), rev = 1, epoch = "e2")))
    }

    @Test fun withTrayRunningFallsBackCleanlyWithoutServerTrayOrRunningEntry() {
        val own = AssistantEntries(
            needsYou = emptyList(),
            running = listOf(task("a")),
            shelved = emptyList(),
            runningCount = 1,
        )
        val withoutTray = withTrayRunning(own, null)
        assertNull(withoutTray.runningCount)
        assertSame(own, withoutTray.entries)

        val withoutRunning = withTrayRunning(own, tray(running = null, rev = 1))
        assertNull(withoutRunning.runningCount)
        assertSame(own, withoutRunning.entries)
    }

    @Test fun withTrayRunningAppliesServerOrderRootsCountAndShelved() {
        val a = task("a")
        val b = task("b", partOf = "a")
        val old = task("old")
        val own = AssistantEntries(
            needsYou = emptyList(),
            running = listOf(b, a),
            shelved = listOf(old),
            runningCount = 2,
            runningRoots = mapOf("a" to "a", "b" to "b", "old" to "old"),
        )
        val got = withTrayRunning(
            own,
            tray(
                ConversationTrayEntry(
                    n = 1,
                    rows = listOf(row("task:a"), row("task:b", root = "task:a")),
                ),
            ),
        )
        assertEquals(1, got.runningCount)
        assertEquals(1, got.entries.runningCount)
        assertEquals(listOf("task:a", "task:b"), got.entries.running.map { it.key })
        assertEquals("a", got.entries.runningRoots["a"])
        assertEquals("a", got.entries.runningRoots["b"])
        // Hub tray shelves nothing -> old shelved task is no longer folded under In progress.
        assertEquals(emptyList<RunningEntry>(), got.entries.shelved)
    }

    @Test fun withTrayRunningPullsParkedRowsAndProtectsLocalNeedsYouAndToVerify() {
        val parked = task("parked")
        val asking = task("asking")
        val verify = task("verify")
        val own = AssistantEntries(
            needsYou = listOf(
                NeedsYouEntry.Task(asking.todo, TriageStatus.NeedsYou, emptyList()),
                NeedsYouEntry.Task(verify.todo, TriageStatus.Unread, emptyList()),
            ),
            running = emptyList(),
            shelved = emptyList(),
            parked = listOf(parked),
            parkedCount = 1,
        )
        val got = withTrayRunning(
            own,
            tray(
                ConversationTrayEntry(
                    n = 1,
                    rows = listOf(
                        row("task:parked"),
                        row("task:asking"),
                        row("task:verify"),
                        row("task:unknown"),
                    ),
                ),
            ),
        )
        assertEquals(1, got.runningCount)
        assertEquals(listOf("task:parked"), got.entries.running.map { it.key })
        assertEquals(emptyList<RunningEntry>(), got.entries.parked)
        assertEquals(0, got.entries.parkedCount)
        assertEquals(listOf("task:asking", "task:verify"), got.entries.needsYou.map { it.key })
    }

    @Test fun withTrayRunningKeepsRecentlyAnsweredLocalRunningRowAtFootUntilNextTray() {
        val a = task("a")
        val answered = task("answered")
        val own = AssistantEntries(
            needsYou = emptyList(),
            running = listOf(answered, a),
            shelved = emptyList(),
            runningCount = 2,
            runningRoots = mapOf("answered" to "answered", "a" to "a"),
        )
        val got = withTrayRunning(
            own,
            tray(ConversationTrayEntry(n = 1, rows = listOf(row("task:a")))),
        )
        assertEquals(listOf("task:a", "task:answered"), got.entries.running.map { it.key })
        assertEquals(1, got.runningCount)
        assertEquals("answered", got.entries.runningRoots["answered"])
    }

    @Test fun withTrayRunningMatchesNamespacedGroupAgentsByRawKeyForOrderNeedsYouAndUncounted() {
        val taskA = task("a")
        val runningAgent = RunningEntry.Agent(
            Session(
                machineId = "mac~g0a1b2c3d",
                sessionId = "s1",
                title = "Grouped worker",
                state = "working",
                status = "working",
                updatedAt = at,
            ),
        )
        val uncountedAgent = RunningEntry.Agent(
            Session(
                machineId = "mac~g0a1b2c3d",
                sessionId = "s2",
                title = "Uncounted grouped worker",
                state = "working",
                status = "working",
                updatedAt = at,
            ),
        )
        val askingAgentSession = Session(
            machineId = "mac~g0a1b2c3d",
            sessionId = "s-ask",
            title = "Asking grouped worker",
            state = "needs_you",
            status = "blocked",
            updatedAt = at,
        )
        val own = AssistantEntries(
            needsYou = listOf(NeedsYouEntry.Agent(askingAgentSession, emptyList())),
            running = listOf(taskA, uncountedAgent, runningAgent),
            shelved = emptyList(),
            runningCount = 3,
        )
        val got = withTrayRunning(
            own,
            tray(
                ConversationTrayEntry(
                    n = 2,
                    rows = listOf(
                        row("agent:mac/s1"),
                        row("task:a"),
                        row("agent:mac/s-ask"),
                        row("agent:mac/s2", uncounted = true),
                    ),
                ),
            ),
        )
        assertEquals(2, got.runningCount)
        // Namespaced agents match raw hub keys in exact server order without duplicating at foot;
        // asking agent stays protected in needsYou (not pulled into running).
        assertEquals(
            listOf("agent:mac~g0a1b2c3d/s1", "task:a", "agent:mac~g0a1b2c3d/s2"),
            got.entries.running.map { it.key },
        )
        assertEquals(listOf("agent:mac~g0a1b2c3d/s-ask"), got.entries.needsYou.map { it.key })
        // uncountedKeys stores the matched local key so UI lookups by entry.key succeed.
        assertEquals(setOf("agent:mac~g0a1b2c3d/s2"), got.uncountedKeys)
    }

    @Test fun tasksStoreKeepsPerConversationTraysMonotonicallyAcrossFeedPagesAndEvents() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val mainTrayRev2 = tray(ConversationTrayEntry(n = 2, rows = listOf(row("task:a"))), rev = 2, epoch = "e1")
            val mainTrayRev1 = tray(ConversationTrayEntry(n = 9, rows = listOf(row("task:stale"))), rev = 1, epoch = "e1")
            val mainTrayRev3 = tray(ConversationTrayEntry(n = 3, rows = listOf(row("task:b"))), rev = 3, epoch = "e1")
            val mainTrayNewEpoch = tray(ConversationTrayEntry(n = 1, rows = listOf(row("task:c"))), rev = 0, epoch = "e2")
            val sideTray = tray(ConversationTrayEntry(n = 1, rows = listOf(row("task:side"))), rev = 1, epoch = "e1")

            val api = object : TasksApi {
                override val features: StateFlow<Set<String>> = MutableStateFlow(setOf("assistant_tray"))
                override suspend fun todos(): List<Todo> = emptyList()
                override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
                override fun feedPages(conversation: String): FeedPageReader = FeedPageReader { _, cursor ->
                    when {
                        conversation == "main" && cursor == null ->
                            FeedResponse(nextCursor = "page2", tray = mainTrayRev2)
                        conversation == "main" && cursor == "page2" ->
                            // Page 2 with snapshot=0 omits tray: must NOT overwrite page 1's tray.
                            FeedResponse(nextCursor = "", tray = null)
                        conversation == "legacy" ->
                            FeedResponse(tray = null)
                        else -> FeedResponse()
                    }
                }
                override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
                override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
                override suspend fun retryTask(todoId: String): Todo = error("unused")
                override suspend fun answerTaskStart(todoId: String, choice: String): Todo = error("unused")
                override suspend fun removeTask(todoId: String) = Unit
                override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
                override suspend fun today(conversation: String): FeedItem = error("unused")
                override suspend fun mainConversation(): String = "main"
                override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
            }
            val events = MutableSharedFlow<ServerEvent>()
            val connection = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
                override val events = events
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            }
            val store = TasksStore(api, connection, scope)

            // 1. Paginated feed load keeps page 1's tray even when page 2 omits tray.
            store.load("main", whole = true)
            assertEquals(mainTrayRev2, store.trays.value["main"])

            // 2. Older hub feed with null tray leaves conversation absent (graceful fallback).
            store.load("legacy", whole = true)
            assertNull(store.trays.value["legacy"])

            // 3. Stale out-of-order assistant_tray event (lower rev in same epoch) is ignored.
            events.emit(AssistantTrayEvent(conversation = "main", tray = mainTrayRev1))
            assertEquals(mainTrayRev2, store.trays.value["main"])

            // 4. Higher rev in same epoch updates main; another conversation stays independently scoped.
            events.emit(AssistantTrayEvent(conversation = "main", tray = mainTrayRev3))
            events.emit(AssistantTrayEvent(conversation = "side", tray = sideTray))
            assertEquals(mainTrayRev3, store.trays.value["main"])
            assertEquals(sideTray, store.trays.value["side"])

            // 5. New epoch (manager restart) replaces kept tray even with lower rev (0).
            events.emit(AssistantTrayEvent(conversation = "main", tray = mainTrayNewEpoch))
            assertEquals(mainTrayNewEpoch, store.trays.value["main"])
            assertEquals(sideTray, store.trays.value["side"])
        } finally {
            scope.cancel()
        }
    }
}
