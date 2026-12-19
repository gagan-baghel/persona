package persona.core.data

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import persona.core.contracts.AssistantSettingsChangedEvent
import persona.core.contracts.DirectionsEvent
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ConversationPin
import persona.core.contracts.api.HubPreferenceSet
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.SessionsRepository

class AssistantConversationPinsTest {
    @get:Rule val temporary = TemporaryFolder()

    @After fun reset() = AssistantManagerChoice.reset()

    private class FakeTransport(
        private val onAssistant: suspend (String?) -> JsonObject,
        private val onTree: suspend (String?, Boolean) -> JsonObject = { _, _ -> buildJsonObject { } },
        private val onCreate: suspend (String?, Boolean) -> JsonObject = { _, _ -> error("unused") },
    ) : InboxAssistantTransport {
        override val scope = "scope"
        override suspend fun assistantOf(manager: String?): JsonObject = onAssistant(manager)
        override suspend fun assistant(): JsonObject = onAssistant(null)
        override suspend fun directionsTreeOf(manager: String?, conversationHomes: Boolean): JsonObject =
            onTree(manager, conversationHomes)
        override suspend fun pins(): JsonObject = buildJsonObject { put("sessions", buildJsonArray { }) }
        override suspend fun createConversation(main: Boolean): JsonObject = onCreate(null, main)
        override suspend fun createConversationOf(manager: String?, main: Boolean, launcher: String?): JsonObject =
            onCreate(manager, main)
        override suspend fun inbox(): JsonObject = error("unused")
        override suspend fun setDone(itemId: String, done: Boolean): JsonObject = error("unused")
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = error("unused")
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = error("unused")
        override suspend fun mutes(): JsonObject = error("unused")
        override suspend fun media(ref: String): ByteArray = error("unused")
    }

    private fun sessionsRepo(initial: List<Session> = emptyList()): SessionsRepository = object : SessionsRepository {
        override val machines: StateFlow<List<Machine>> = MutableStateFlow(emptyList())
        override val sessions: StateFlow<List<Session>> = MutableStateFlow(initial)
        override suspend fun refresh() = Unit
    }

    private fun connection(transport: InboxAssistantTransport): InboxAssistantConnection = object : InboxAssistantConnection {
        override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
    }

    private fun prefsWith(vararg sessionPaths: String): HubPreferences = object : HubPreferences {
        override val preferences = MutableStateFlow(
            HubPreferencesSnapshot(pins = HubPreferenceSet(sessions = sessionPaths.toList())),
        )
        override suspend fun togglePin(path: String, space: Boolean) = Unit
        override suspend fun toggleMute(path: String, space: Boolean) = Unit
        override suspend fun markSeen(session: SessionKey, version: String) = Unit
        override suspend fun refresh() = Unit
    }

    private fun sessionJson(machine: String, id: String, title: String = id) = buildJsonObject {
        put("machine_id", machine)
        put("session_id", id)
        put("title", title)
        put("status", "idle")
        put("assistant", true)
    }

    private fun assistantPayload(
        main: String = "main",
        leaders: List<String> = emptyList(),
        pins: List<ConversationPin> = emptyList(),
        supported: Boolean? = true,
        orthogonal: Boolean? = null,
        conversations: List<JsonObject> = listOf(
            sessionJson("mac", "main", "Main"),
            sessionJson("mac", "chat-a", "Chat A"),
            sessionJson("mac", "chat-b", "Chat B"),
            sessionJson("mac", "lead-1", "Lead 1"),
        ),
    ): JsonObject = buildJsonObject {
        put("machine_id", "mac")
        put("main", main)
        put("leaders", buildJsonArray { leaders.forEach { add(JsonPrimitive(it)) } })
        supported?.let { put("conversation_pins_supported", it) }
        orthogonal?.let { put("conversation_pins_orthogonal", it) }
        if (pins.isNotEmpty()) {
            put("pinned_conversations", buildJsonArray {
                pins.forEach { pin ->
                    add(buildJsonObject {
                        put("conversation_id", pin.conversationId)
                        put("machine_id", pin.machineId)
                    })
                }
            })
        }
        put("conversations", buildJsonArray { conversations.forEach { add(it) } })
    }

    private suspend fun withScope(block: suspend (CoroutineScope) -> Unit) {
        val bg = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            block(bg)
        } finally {
            bg.cancel()
        }
    }

    @Test fun settingsEventUpdatesConversationPinsLeadersCapabilityAndCacheInOneGet() = runBlocking {
        withScope { bg ->
            var payload = assistantPayload(
                leaders = listOf("lead-1"),
                pins = listOf(ConversationPin("chat-a", "mac")),
                supported = true,
            )
            val reads = java.util.Collections.synchronizedList(mutableListOf<String?>())
            val store = ListSnapshotStore(temporary.newFolder())
            val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 4)
            val prefs = prefsWith("mac/other-agent-pref")
            val transport = FakeTransport(onAssistant = { mgr ->
                reads += mgr
                payload
            })
            val repo = RealAssistantRepository(
                connection(transport),
                sessionsRepo(),
                bg,
                snapshots = store,
                preferences = prefs,
                events = events,
            )

            withTimeout(5_000) {
                repo.assistant.first { it.conversationPinsSupported && it.conversationPins.size == 1 }
            }
            assertEquals(listOf("assistant"), reads.toList())
            assertEquals(listOf(ConversationPin("chat-a", "mac")), repo.assistant.value.conversationPins)
            // preferences.pins.sessions stays completely independent from ordinary conversationPins.
            assertEquals(setOf(SessionKey("mac", "other-agent-pref")), repo.pinned.value)

            // Event for another manager is ignored.
            payload = assistantPayload(
                leaders = emptyList(),
                pins = listOf(ConversationPin("lead-1", "mac"), ConversationPin("chat-a", "mac")),
                supported = true,
            )
            events.tryEmit(AssistantSettingsChangedEvent("work"))
            kotlinx.coroutines.delay(150)
            assertEquals(listOf("assistant"), reads.toList())

            // Event for selected manager updates pins, leaders, capability and disk cache with a single GET.
            events.tryEmit(AssistantSettingsChangedEvent("assistant"))
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.size == 2 && it.leaders.isEmpty() }
            }
            assertEquals(listOf("assistant", "assistant"), reads.toList())
            assertEquals(
                listOf(ConversationPin("lead-1", "mac"), ConversationPin("chat-a", "mac")),
                repo.assistant.value.conversationPins,
            )
            assertTrue(repo.assistant.value.conversationPinsSupported)
            assertEquals(setOf(SessionKey("mac", "other-agent-pref")), repo.pinned.value)
            val saved = store.read("scope:assistant").orEmpty()
            assertTrue(saved.contains("\"lead-1\""))
            assertFalse(saved.contains("\"conversation_pins_supported\""))
        }
    }

    @Test fun coldStartRestoresPinnedConversationsButWithholdsWriteCapabilityUntilLiveRefresh() = runBlocking {
        withScope { bg ->
            val store = ListSnapshotStore(temporary.newFolder())
            store.write(
                "scope:assistant",
                assistantPayload(
                    pins = listOf(ConversationPin("chat-b", "mac"), ConversationPin("chat-a", "mac")),
                    supported = true,
                ).toString(),
            )

            val releaseLive = CompletableDeferred<JsonObject>()
            val transport = FakeTransport(onAssistant = { releaseLive.await() })
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg, snapshots = store)

            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.size == 2 }
            }
            // Restored cache renders ordinary pins immediately offline, without granting live write capability.
            assertEquals(
                listOf(ConversationPin("chat-b", "mac"), ConversationPin("chat-a", "mac")),
                repo.assistant.value.conversationPins,
            )
            assertFalse(repo.assistant.value.conversationPinsSupported)

            // Server rollback / N-1 hub omits conversation_pins_supported -> remains unsupported and clears pins.
            releaseLive.complete(assistantPayload(pins = emptyList(), supported = null))
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.isEmpty() }
            }
            assertFalse(repo.assistant.value.conversationPinsSupported)
        }
    }

    @Test fun legacyCacheWithoutPinFieldsRestoresCleanly() = runBlocking {
        withScope { bg ->
            val store = ListSnapshotStore(temporary.newFolder())
            store.write(
                "scope:assistant",
                buildJsonObject {
                    put("machine_id", "mac")
                    put("main", "main")
                    put("conversations", buildJsonArray { add(sessionJson("mac", "main")); add(sessionJson("mac", "chat-a")) })
                }.toString(),
            )

            val releaseLive = CompletableDeferred<JsonObject>()
            val transport = FakeTransport(onAssistant = { releaseLive.await() })
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg, snapshots = store)

            withTimeout(5_000) {
                repo.assistant.first { it.conversations.size == 2 }
            }
            assertEquals(emptyList<ConversationPin>(), repo.assistant.value.conversationPins)
            assertFalse(repo.assistant.value.conversationPinsSupported)
            releaseLive.cancel()
        }
    }

    @Test fun directionsRefreshDropsConflictingPinsWhilePreservingOthers() = runBlocking {
        withScope { bg ->
            val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 4)
            var tree = buildJsonObject {
                put("directions", buildJsonArray {
                    add(buildJsonObject {
                        put("id", "lead-1")
                        put("name", "Lead One")
                    })
                })
            }
            val transport = FakeTransport(
                onAssistant = {
                    assistantPayload(
                        leaders = listOf("lead-1"),
                        pins = listOf(ConversationPin("chat-a", "mac"), ConversationPin("chat-b", "mac")),
                        supported = true,
                    )
                },
                onTree = { _, _ -> tree },
            )
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg, events = events)
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.size == 2 && it.leaders == listOf("lead-1") }
            }

            // chat-a is promoted to a direction; DirectionsEvent strips chat-a from ordinary pins while keeping chat-b.
            tree = buildJsonObject {
                put("directions", buildJsonArray {
                    add(buildJsonObject { put("id", "lead-1"); put("name", "Lead One") })
                    add(buildJsonObject { put("id", "chat-a"); put("name", "Chat A Direction") })
                })
            }
            events.tryEmit(DirectionsEvent)
            withTimeout(5_000) {
                repo.assistant.first { it.leaders == listOf("lead-1", "chat-a") }
            }
            assertEquals(listOf(ConversationPin("chat-b", "mac")), repo.assistant.value.conversationPins)
            assertTrue(repo.assistant.value.conversationPinsSupported)
        }
    }

    @Test fun pendingArchiveRollbackRestoresPinWithoutClobberingConcurrentPin() = runBlocking {
        withScope { bg ->
            val transport = FakeTransport(onAssistant = {
                assistantPayload(
                    pins = listOf(ConversationPin("chat-a", "mac")),
                    supported = true,
                )
            })
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg)
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.size == 1 }
            }

            // Stage archive on chat-a: hidden from both conversations and conversationPins.
            val finishArchive = repo.beginConversationArchive(SessionKey("mac", "chat-a"), archived = true)
            assertEquals(emptyList<ConversationPin>(), repo.assistant.value.conversationPins)

            // Concurrently pin chat-b while chat-a's archive is still in flight.
            val updatePins = repo.conversationPinsUpdater()
            updatePins(listOf(ConversationPin("chat-b", "mac")))
            assertEquals(listOf(ConversationPin("chat-b", "mac")), repo.assistant.value.conversationPins)

            // Roll back failed archive on chat-a: restores chat-a's pin AND preserves chat-b's new pin.
            finishArchive(false)
            assertEquals(
                listOf(ConversationPin("chat-a", "mac"), ConversationPin("chat-b", "mac")),
                repo.assistant.value.conversationPins,
            )
            assertTrue(repo.assistant.value.conversations.any { it.sessionId == "chat-a" && !it.archived })
        }
    }

    @Test fun createConversationPersistsExistingOrdinaryPinsInManualSnapshot() = runBlocking {
        withScope { bg ->
            val store = ListSnapshotStore(temporary.newFolder())
            val transport = FakeTransport(
                onAssistant = {
                    assistantPayload(
                        pins = listOf(ConversationPin("chat-a", "mac")),
                        supported = true,
                    )
                },
                onCreate = { _, _ ->
                    buildJsonObject { put("session", sessionJson("mac", "chat-new", "New Chat")) }
                },
            )
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg, snapshots = store)
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPins.size == 1 }
            }

            repo.startConversation()
            val saved = store.read("scope:assistant").orEmpty()
            assertTrue("Manual snapshot save must keep pinned_conversations", saved.contains("\"pinned_conversations\""))
            assertTrue("Manual snapshot save must keep chat-a pin", saved.contains("\"chat-a\""))
            assertFalse("Disk cache must not persist conversation_pins_supported", saved.contains("\"conversation_pins_supported\""))
        }
    }

    @Test fun conversationPinsUpdaterRemainsScopedToCapturedManagerAfterSwitch() = runBlocking {
        withScope { bg ->
            val transport = FakeTransport(onAssistant = { mgr ->
                if (mgr == "work") {
                    assistantPayload(
                        main = "work-main",
                        pins = listOf(ConversationPin("work-a", "mac")),
                        supported = true,
                        conversations = listOf(sessionJson("mac", "work-main"), sessionJson("mac", "work-a")),
                    )
                } else {
                    assistantPayload(
                        pins = listOf(ConversationPin("chat-a", "mac")),
                        supported = true,
                    )
                }
            })
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg)
            withTimeout(5_000) {
                repo.assistant.first { it.managerId == "assistant" && it.conversationPins.size == 1 }
            }

            val defaultUpdater = repo.conversationPinsUpdater()
            AssistantManagerChoice.choose("hub", "work", "assistant")
            withTimeout(5_000) {
                repo.assistant.first { it.managerId == "work" && it.conversationPins == listOf(ConversationPin("work-a", "mac")) }
            }

            // Running the captured updater from default manager must not overwrite work manager's snapshot.
            defaultUpdater(listOf(ConversationPin("chat-b", "mac")))
            assertEquals(listOf(ConversationPin("work-a", "mac")), repo.assistant.value.conversationPins)
        }
    }

    @Test fun orthogonalPinsPreservePinnedLeadersExcludeMainAndStripCapabilityFromDiskCache() = runBlocking {
        withScope { bg ->
            val store = ListSnapshotStore(temporary.newFolder())
            var payload = assistantPayload(
                leaders = listOf("lead-1"),
                pins = listOf(
                    ConversationPin("main", "mac"),
                    ConversationPin("lead-1", "mac"),
                    ConversationPin("chat-a", "mac"),
                ),
                supported = true,
                orthogonal = true,
            )
            val transport = FakeTransport(onAssistant = { payload })
            val repo = RealAssistantRepository(connection(transport), sessionsRepo(), bg, snapshots = store)
            withTimeout(5_000) {
                repo.assistant.first { it.conversationPinsOrthogonal && it.conversationPins.size == 2 }
            }
            assertEquals(
                listOf(ConversationPin("lead-1", "mac"), ConversationPin("chat-a", "mac")),
                repo.assistant.value.conversationPins,
            )
            assertTrue(repo.assistant.value.conversationPinsSupported)
            assertTrue(repo.assistant.value.conversationPinsOrthogonal)

            // Disk cache must strip conversation_pins_orthogonal alongside conversation_pins_supported.
            repo.refresh()
            val saved = store.read("scope:assistant").orEmpty()
            assertTrue(saved.contains("\"lead-1\""))
            assertFalse(saved.contains("\"conversation_pins_supported\""))
            assertFalse(saved.contains("\"conversation_pins_orthogonal\""))

            // Rollback to an older hub omitting conversation_pins_orthogonal restores legacy leader exclusion.
            payload = assistantPayload(
                leaders = listOf("lead-1"),
                pins = listOf(
                    ConversationPin("lead-1", "mac"),
                    ConversationPin("chat-a", "mac"),
                ),
                supported = true,
                orthogonal = null,
            )
            repo.refresh()
            assertFalse(repo.assistant.value.conversationPinsOrthogonal)
            assertEquals(listOf(ConversationPin("chat-a", "mac")), repo.assistant.value.conversationPins)
        }
    }
}
