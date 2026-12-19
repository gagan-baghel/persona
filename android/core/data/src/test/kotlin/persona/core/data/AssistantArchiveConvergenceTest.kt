package persona.core.data

import java.io.IOException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionRowEvent
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.SessionsRepository

@OptIn(ExperimentalCoroutinesApi::class)
class AssistantArchiveConvergenceTest {
    private val mainKey = SessionKey("mac", "main")
    private val chatKey = SessionKey("mac", "c1")

    private class FakeSessions : SessionsRepository {
        override val machines: StateFlow<List<Machine>> = MutableStateFlow(emptyList())
        override val sessions = MutableStateFlow<List<Session>>(emptyList())
        override suspend fun refresh() = Unit
    }

    private class FakeTransport(
        var onAssistant: suspend () -> JsonObject,
    ) : InboxAssistantTransport {
        override val scope = "scope"
        override suspend fun assistant(): JsonObject = onAssistant()
        override suspend fun createConversation(main: Boolean): JsonObject = error("unused")
        override suspend fun pins(): JsonObject = buildJsonObject { put("sessions", buildJsonArray { }) }
        override suspend fun inbox(): JsonObject = error("unused")
        override suspend fun setDone(itemId: String, done: Boolean): JsonObject = error("unused")
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = error("unused")
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = error("unused")
        override suspend fun mutes(): JsonObject = error("unused")
        override suspend fun media(ref: String): ByteArray = error("unused")
    }

    private fun sessionJson(id: String, archived: Boolean = false, title: String = id): JsonObject =
        JsonCodec.parseToJsonElement(
            """{"machine_id":"mac","session_id":"$id","title":"$title","assistant":true,"archived":$archived,"status":"idle"}""",
        ) as JsonObject

    private fun assistantPayload(vararg chats: JsonObject): JsonObject = buildJsonObject {
        put("machine_id", "mac")
        put("main", "main")
        put("conversations", buildJsonArray {
            add(sessionJson("main"))
            chats.forEach(::add)
        })
    }

    @Test
    fun laggingSessionsCannotResurrectArchivedConversationUntilBothConverge() = runTest {
        var archivedOnHub = false
        val transport = FakeTransport {
            if (archivedOnHub) assistantPayload() else assistantPayload(sessionJson("c1", archived = false))
        }
        val sessions = FakeSessions()
        val events = MutableSharedFlow<ServerEvent>()
        val connection = object : InboxAssistantConnection {
            override val current = MutableStateFlow<InboxAssistantTransport?>(transport)
        }
        val repository = RealAssistantRepository(connection, sessions, backgroundScope, events = events)
        runCurrent()
        assertTrue(repository.assistant.value.conversations.any { it.key == chatKey && !it.archived })

        val finish = repository.beginConversationArchive(chatKey, archived = true)
        archivedOnHub = true
        finish(true)
        repository.refresh()
        runCurrent()
        assertFalse(repository.assistant.value.conversations.any { it.key == chatKey && !it.archived })

        // Lagging /sessions snapshot and stale row push arrive with archived=false: must not resurrect c1.
        sessions.sessions.value = listOf(
            Session(machineId = "mac", sessionId = "main", assistant = true),
            Session(machineId = "mac", sessionId = "c1", title = "stale", assistant = true, archived = false),
        )
        runCurrent()
        assertFalse(repository.assistant.value.conversations.any { it.key == chatKey })

        events.emit(SessionRowEvent(Session(machineId = "mac", sessionId = "c1", assistant = true, archived = false)))
        runCurrent()
        assertFalse(repository.assistant.value.conversations.any { it.key == chatKey })

        // /sessions catches up to archived=true -> both /assistant and /sessions have converged, clearing the fence.
        sessions.sessions.value = listOf(
            Session(machineId = "mac", sessionId = "main", assistant = true),
            Session(machineId = "mac", sessionId = "c1", assistant = true, archived = true),
        )
        runCurrent()
        assertTrue(repository.assistant.value.conversations.none { it.key == chatKey && !it.archived })

        // Once converged, a genuine external unarchive on another device flows through normally.
        sessions.sessions.value = listOf(
            Session(machineId = "mac", sessionId = "main", assistant = true),
            Session(machineId = "mac", sessionId = "c1", assistant = true, archived = false),
        )
        runCurrent()
        assertTrue(repository.assistant.value.conversations.any { it.key == chatKey && !it.archived })
    }

    @Test
    fun laggingSessionsCannotRevertUnarchivedConversationBackToArchived() = runTest {
        var archivedOnHub = true
        val transport = FakeTransport {
            if (archivedOnHub) assistantPayload() else assistantPayload(sessionJson("c1", archived = false))
        }
        val sessions = FakeSessions().apply {
            this.sessions.value = listOf(
                Session(machineId = "mac", sessionId = "main", assistant = true),
                Session(machineId = "mac", sessionId = "c1", assistant = true, archived = true),
            )
        }
        val connection = object : InboxAssistantConnection {
            override val current = MutableStateFlow<InboxAssistantTransport?>(transport)
        }
        val repository = RealAssistantRepository(connection, sessions, backgroundScope)
        runCurrent()
        assertTrue(repository.assistant.value.conversations.none { it.key == chatKey && !it.archived })

        val finish = repository.beginConversationArchive(chatKey, archived = false)
        archivedOnHub = false
        finish(true)
        repository.refresh()
        runCurrent()
        assertEquals(false, repository.assistant.value.conversations.single { it.key == chatKey }.archived)

        // Stale /sessions emits archived=true before HubSessionsRepository finishes invalidating: c1 stays open.
        sessions.sessions.value = listOf(
            Session(machineId = "mac", sessionId = "main", assistant = true),
            Session(machineId = "mac", sessionId = "c1", title = "stale", assistant = true, archived = true),
        )
        runCurrent()
        assertEquals(false, repository.assistant.value.conversations.single { it.key == chatKey }.archived)

        // /sessions catches up to archived=false -> fence clears cleanly.
        sessions.sessions.value = listOf(
            Session(machineId = "mac", sessionId = "main", assistant = true),
            Session(machineId = "mac", sessionId = "c1", assistant = true, archived = false),
        )
        runCurrent()
        assertEquals(false, repository.assistant.value.conversations.single { it.key == chatKey }.archived)
    }

    @Test
    fun failedArchiveRollsBackAndTimeoutReleasesUnconvergedFence() = runTest {
        val transport = FakeTransport { assistantPayload(sessionJson("c1", archived = false)) }
        val sessions = FakeSessions()
        val connection = object : InboxAssistantConnection {
            override val current = MutableStateFlow<InboxAssistantTransport?>(transport)
        }
        val repository = RealAssistantRepository(connection, sessions, backgroundScope)
        runCurrent()
        assertEquals(false, repository.assistant.value.conversations.single { it.key == chatKey }.archived)

        // Optimistic fence hides immediately, then rolls back when write fails.
        val failFinish = repository.beginConversationArchive(chatKey, archived = true)
        assertEquals(true, repository.assistant.value.conversations.single { it.key == chatKey }.archived)
        failFinish(false)
        assertEquals(false, repository.assistant.value.conversations.single { it.key == chatKey }.archived)

        // Committed archive whose /sessions never emits again expires cleanly after timeout.
        transport.onAssistant = { assistantPayload() }
        val okFinish = repository.beginConversationArchive(chatKey, archived = true)
        okFinish(true)
        repository.refresh()
        runCurrent()
        assertTrue(repository.assistant.value.conversations.none { it.key == chatKey && !it.archived })
        advanceTimeBy(RealAssistantRepository.PENDING_ARCHIVE_TIMEOUT_MILLIS + 100L)
        runCurrent()
        assertTrue(repository.assistant.value.conversations.none { it.key == chatKey && !it.archived })
    }

    @Test
    fun concurrentRefreshWaitsForNewerInFlightRefreshInsteadOfReturningStaleState() = runTest {
        val initialLoaded = CompletableDeferred<Unit>()
        var callCount = 0
        val call1Gate = CompletableDeferred<JsonObject>()
        val call2Gate = CompletableDeferred<JsonObject>()
        val transport = FakeTransport {
            when (++callCount) {
                1 -> assistantPayload(sessionJson("c1", archived = false)).also { initialLoaded.complete(Unit) }
                2 -> call1Gate.await()
                else -> call2Gate.await()
            }
        }
        val connection = object : InboxAssistantConnection {
            override val current = MutableStateFlow<InboxAssistantTransport?>(transport)
        }
        val repository = RealAssistantRepository(connection, FakeSessions(), backgroundScope)
        runCurrent()
        initialLoaded.await()
        runCurrent()
        assertTrue(repository.assistant.value.conversations.any { it.key == chatKey && !it.archived })

        // Caller starts refresh #1; WS invalidation concurrently starts refresh #2 (incrementing refreshVersion).
        val callerRefresh = async { repository.refresh() }
        runCurrent()
        val concurrentWsRefresh = async { repository.refresh() }
        runCurrent()

        // Refresh #1's HTTP call finishes first, while refresh #2 is still in flight.
        call1Gate.complete(assistantPayload())
        runCurrent()
        // Caller's refresh() must wait for refresh #2 to land rather than returning early with old base!
        assertFalse(callerRefresh.isCompleted)

        call2Gate.complete(assistantPayload())
        callerRefresh.await()
        concurrentWsRefresh.await()
        assertEquals(listOf(mainKey), repository.assistant.value.conversations.map { it.key })
    }

    @Test
    fun concurrentRefreshStillAppliesCallerSnapshotWhenNewerRefreshFails() = runTest {
        var callCount = 0
        val call1Gate = CompletableDeferred<JsonObject>()
        val call2Gate = CompletableDeferred<JsonObject>()
        val transport = FakeTransport {
            when (++callCount) {
                1 -> assistantPayload(sessionJson("c1", archived = false))
                2 -> call1Gate.await()
                else -> call2Gate.await()
            }
        }
        val connection = object : InboxAssistantConnection {
            override val current = MutableStateFlow<InboxAssistantTransport?>(transport)
        }
        val repository = RealAssistantRepository(connection, FakeSessions(), backgroundScope)
        runCurrent()

        val callerRefresh = async { repository.refresh() }
        runCurrent()
        val failingNewerRefresh = async { runCatching { repository.refresh() } }
        runCurrent()

        call1Gate.complete(assistantPayload())
        runCurrent()
        call2Gate.completeExceptionally(IOException("transient timeout"))

        callerRefresh.await()
        assertTrue(failingNewerRefresh.await().isFailure)
        assertEquals(listOf(mainKey), repository.assistant.value.conversations.map { it.key })
    }
}
