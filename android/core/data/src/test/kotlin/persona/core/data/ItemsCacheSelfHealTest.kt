package persona.core.data

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.SessionsRepository

@OptIn(ExperimentalCoroutinesApi::class)
class ItemsCacheSelfHealTest {
    @get:Rule val shadowParity = ShadowParityRule()
    @get:Rule val temporary = TemporaryFolder()

    @After fun reset() = AssistantManagerChoice.reset()

    private val key = SessionKey("machine", "session")
    private fun item(seq: Int) = Item("$seq#0", seq, role = "assistant", kind = "text", text = "msg $seq")

    @Test fun hubChatRepositoryFallsBackToNetworkAndClearsCacheWhenRetainAndLoadFail() = runTest {
        val cleared = mutableListOf<SessionKey>()
        val cache = object : ChatItemsCache {
            override suspend fun retain(session: SessionKey) {
                throw IllegalStateException("corrupt sqlite on retain")
            }
            override suspend fun release(session: SessionKey) {
                throw IllegalStateException("corrupt sqlite on release")
            }
            override suspend fun clear(session: SessionKey) {
                cleared += session
            }
            override suspend fun load(session: SessionKey): CachedChat {
                throw AssertionError("corrupt cache payload")
            }
            override suspend fun save(session: SessionKey, snapshot: CachedChat) {
                throw IllegalStateException("corrupt sqlite on save")
            }
        }
        val expected = listOf(item(1), item(2))
        val transport = FakeChatTransport().apply {
            fetch = { ItemsResponse(expected, history = "h1", toSeq = 2, hasMore = false) }
        }
        val repository = HubChatRepository(transport, FakeConnection(), cache, FakeSessions(), backgroundScope)

        var snapshot = ChatSnapshot()
        val collector = backgroundScope.launch { repository.observe(key).collect { snapshot = it } }
        runCurrent()
        assertTrue("network recovery must still verify chat", snapshot.verified)
        assertEquals(expected, snapshot.items)
        assertTrue("failing retain/load must clear corrupt session cache", key in cleared)
        collector.cancel()
        runCurrent()
    }

    @Test fun hubChatRepositorySurvivesReleaseThrowableAfterRetainSucceeds() = runTest {
        val cleared = mutableListOf<SessionKey>()
        var releaseCalled = false
        val cache = object : ChatItemsCache {
            override suspend fun retain(session: SessionKey) = Unit
            override suspend fun release(session: SessionKey) {
                releaseCalled = true
                throw AssertionError("corrupt db on release")
            }
            override suspend fun clear(session: SessionKey) {
                cleared += session
            }
            override suspend fun load(session: SessionKey) = CachedChat()
            override suspend fun save(session: SessionKey, snapshot: CachedChat) = Unit
        }
        val transport = FakeChatTransport().apply {
            fetch = { ItemsResponse(listOf(item(1)), history = "h1", toSeq = 1, hasMore = false) }
        }
        val repository = HubChatRepository(transport, FakeConnection(), cache, FakeSessions(), backgroundScope)

        val snapshot = repository.observe(key).first { it.verified }
        assertEquals(listOf(item(1)), snapshot.items)
        assertTrue("release must be attempted when retain succeeded", releaseCalled)
        assertTrue("failing release must clear corrupt session cache", key in cleared)
    }

    @Test fun realAssistantRepositoryDropsCorruptSnapshotOnRestoreAndRecoversOnRefresh() = runTest {
        val snapshots = ListSnapshotStore(temporary.newFolder())
        val snapshotKey = "scope:assistant"
        // Valid JSON object so snapshots.restore<JsonObject> returns it, but malformed conversations element fails decode().
        snapshots.write(snapshotKey, """{"machine_id":"mac","main":"main-1","conversations":[123]}""")

        var failRefresh = true
        val transport = object : InboxAssistantTransport {
            override val scope = "scope"
            override suspend fun assistantOf(manager: String?): JsonObject {
                if (failRefresh) throw java.io.IOException("offline")
                return buildJsonObject {
                    put("machine_id", "mac")
                    put("main", "main-fresh")
                    put("conversations", buildJsonArray { })
                }
            }
            override suspend fun assistant(): JsonObject = assistantOf(null)
            override suspend fun pins(): JsonObject = buildJsonObject { put("sessions", buildJsonArray { }) }
            override suspend fun createConversation(main: Boolean): JsonObject = error("unused")
            override suspend fun inbox(): JsonObject = error("unused")
            override suspend fun setDone(itemId: String, done: Boolean): JsonObject = error("unused")
            override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = error("unused")
            override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = error("unused")
            override suspend fun mutes(): JsonObject = error("unused")
            override suspend fun media(ref: String): ByteArray = error("unused")
        }
        val sessions = object : SessionsRepository {
            override val machines: StateFlow<List<Machine>> = MutableStateFlow(emptyList())
            override val sessions: StateFlow<List<Session>> = MutableStateFlow(emptyList())
            override suspend fun refresh() = Unit
        }
        val connection = object : InboxAssistantConnection {
            override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
        }
        val bgScope = TestScope(StandardTestDispatcher(testScheduler))
        val repository = RealAssistantRepository(connection, sessions, bgScope, snapshots = snapshots)
        withContext(Dispatchers.IO) {
            withTimeout(5_000) {
                while (snapshots.read(snapshotKey) != null) {
                    bgScope.advanceUntilIdle()
                    delay(10)
                }
            }
        }
        bgScope.advanceUntilIdle()

        assertNull("corrupt cached snapshot must be deleted on restore failure", snapshots.read(snapshotKey))
        assertNull(repository.assistant.value.mainSession)

        failRefresh = false
        repository.refresh()
        assertEquals(SessionKey("mac", "main-fresh"), repository.assistant.value.mainSession)
    }
}
