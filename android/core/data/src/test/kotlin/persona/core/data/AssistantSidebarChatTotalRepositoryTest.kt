package persona.core.data

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.AssistantSettingsChangedEvent
import persona.core.contracts.Hello
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.SessionsRepository

@OptIn(ExperimentalCoroutinesApi::class)
class AssistantSidebarChatTotalRepositoryTest {
    @After fun reset() = AssistantManagerChoice.reset()

    private class FakeTransport(
        override val scope: String = "hub-a",
        private val onAssistant: suspend (String?) -> JsonObject,
    ) : InboxAssistantTransport {
        override suspend fun assistantOf(manager: String?): JsonObject = onAssistant(manager)
        override suspend fun assistant(): JsonObject = onAssistant(null)
        override suspend fun pins(): JsonObject = buildJsonObject { put("sessions", buildJsonArray { }) }
        override suspend fun createConversation(main: Boolean): JsonObject = error("unused")
        override suspend fun inbox(): JsonObject = error("unused")
        override suspend fun setDone(itemId: String, done: Boolean): JsonObject = error("unused")
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = error("unused")
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = error("unused")
        override suspend fun mutes(): JsonObject = error("unused")
        override suspend fun media(ref: String): ByteArray = error("unused")
    }

    private fun sessions(): SessionsRepository = object : SessionsRepository {
        override val machines: StateFlow<List<Machine>> = MutableStateFlow(emptyList())
        override val sessions: StateFlow<List<Session>> = MutableStateFlow(emptyList())
        override suspend fun refresh() = Unit
    }

    private fun assistantJson(count: Int?): JsonObject = buildJsonObject {
        put("machine_id", "mac")
        put("main", "main-1")
        put("conversations", buildJsonArray { })
        if (count != null) {
            put("sidebar", buildJsonObject { put("unarchived_chat_count", count) })
        }
    }

    @Test fun decodesExplicitZeroAndOmitsOlderHubMissingSidebarWithoutReloadOnSidebarPush() = runTest {
        val reads = mutableListOf<String?>()
        var serverCount: Int? = 0
        val transport = FakeTransport { manager ->
            reads += manager
            assistantJson(serverCount)
        }
        val currentTransport = MutableStateFlow<InboxAssistantTransport?>(transport)
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        val bgScope = TestScope(StandardTestDispatcher(testScheduler))
        val repo = RealAssistantRepository(
            object : InboxAssistantConnection { override val current: StateFlow<InboxAssistantTransport?> = currentTransport },
            sessions(),
            bgScope,
            events = events,
        )
        bgScope.advanceUntilIdle()
        assertEquals(listOf("assistant"), reads)
        assertEquals(0, repo.assistant.value.sidebarUnarchivedChatCount)

        // Live sidebar push updates the count in place without issuing another HTTP read.
        events.tryEmit(AssistantSettingsChangedEvent(manager = "assistant", sidebarUnarchivedChatCount = 7))
        bgScope.advanceUntilIdle()
        assertEquals(7, repo.assistant.value.sidebarUnarchivedChatCount)
        assertEquals(listOf("assistant"), reads)

        // Default manager also accepts an empty/null manager stamp on sidebar pushes.
        events.tryEmit(AssistantSettingsChangedEvent(manager = null, sidebarUnarchivedChatCount = 0))
        bgScope.advanceUntilIdle()
        assertEquals(0, repo.assistant.value.sidebarUnarchivedChatCount)
        assertEquals(listOf("assistant"), reads)

        // Malformed sidebar push (null count with isSidebarUpdate = true) must neither clobber nor reload.
        events.tryEmit(AssistantSettingsChangedEvent(manager = "assistant", sidebarUnarchivedChatCount = null, isSidebarUpdate = true))
        bgScope.advanceUntilIdle()
        assertEquals(0, repo.assistant.value.sidebarUnarchivedChatCount)
        assertEquals(listOf("assistant"), reads)

        // Reconnect against an older hub omitting `sidebar` clears the count back to null.
        serverCount = null
        currentTransport.value = null
        bgScope.advanceUntilIdle()
        assertNull(repo.assistant.value.sidebarUnarchivedChatCount)
        currentTransport.value = transport
        bgScope.advanceUntilIdle()
        assertNull(repo.assistant.value.sidebarUnarchivedChatCount)
    }

    @Test fun isolatesTotalsAcrossManagersAndPreventsStaleRefreshFromOverwritingLivePush() = runTest {
        val reads = mutableListOf<String?>()
        val refreshGate = CompletableDeferred<Unit>()
        var blockNextWorkRead = false
        val serverCounts = mutableMapOf<String?, Int?>(
            "assistant" to 5,
            "work" to 12,
        )
        val transport = FakeTransport { manager ->
            reads += manager
            if (manager == "work" && blockNextWorkRead) {
                blockNextWorkRead = false
                refreshGate.await()
            }
            assistantJson(serverCounts[manager])
        }
        val currentTransport = MutableStateFlow<InboxAssistantTransport?>(transport)
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        val bgScope = TestScope(StandardTestDispatcher(testScheduler))
        val repo = RealAssistantRepository(
            object : InboxAssistantConnection { override val current: StateFlow<InboxAssistantTransport?> = currentTransport },
            sessions(),
            bgScope,
            events = events,
        )
        bgScope.advanceUntilIdle()
        assertEquals(5, repo.assistant.value.sidebarUnarchivedChatCount)

        // Push for non-selected manager "work" must not leak into "assistant".
        events.tryEmit(AssistantSettingsChangedEvent(manager = "work", sidebarUnarchivedChatCount = 99))
        bgScope.advanceUntilIdle()
        assertEquals(5, repo.assistant.value.sidebarUnarchivedChatCount)

        // Switching to "work" clears previous manager's count before work's response lands.
        blockNextWorkRead = true
        AssistantManagerChoice.choose("hub-a", "work", "assistant")
        bgScope.advanceUntilIdle()
        assertEquals("work", repo.assistant.value.managerId)
        assertNull(repo.assistant.value.sidebarUnarchivedChatCount)

        // A live push arriving for "work" while initial refresh is still in flight wins over the older read.
        events.tryEmit(AssistantSettingsChangedEvent(manager = "assistant", sidebarUnarchivedChatCount = 2))
        events.tryEmit(AssistantSettingsChangedEvent(manager = "work", sidebarUnarchivedChatCount = 15))
        bgScope.advanceUntilIdle()
        assertEquals(15, repo.assistant.value.sidebarUnarchivedChatCount)

        // Completing the older in-flight refresh (which carried stale 12) must keep 15.
        refreshGate.complete(Unit)
        bgScope.advanceUntilIdle()
        assertEquals(15, repo.assistant.value.sidebarUnarchivedChatCount)

        // Socket reconnect (Hello) triggers a fresh read whose newer server count reconciles cleanly.
        serverCounts["work"] = 11
        val helloJob = bgScope.launch {
            events.emit(Hello(hubId = "hub-a"))
        }
        bgScope.advanceTimeBy(500)
        bgScope.advanceUntilIdle()
        helloJob.join()
        assertEquals(11, repo.assistant.value.sidebarUnarchivedChatCount)
    }
}
