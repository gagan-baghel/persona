package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionRowEvent
import persona.core.contracts.StarredMessagesEvent
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.StarredConversation
import persona.core.contracts.api.StarredIndex
import persona.core.contracts.api.StarredList
import persona.core.contracts.api.StarredMessagesApi
import persona.core.contracts.api.StarredReference
import persona.core.contracts.api.StarredSnapshot
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.HighlightedMessageTarget
import persona.spacepro.state.ServerEventRefreshSignal
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialServerEventProjection
import persona.spacepro.state.SpatialStarredMessagesModel
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.projectTranscriptRows
import persona.spacepro.ui.QuickSwitchTarget
import persona.spacepro.ui.SpatialQuickSwitcherModel
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave13StarredMessagesTest {

    private fun noOpMessageTransport() = object : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest) = MessageTransportResult.Accepted
    }

    @Test
    fun sourceForRowEnforcesFingerprintsExcludesSyntheticAndAttachmentOnlyAndPreservesFrom() {
        val agent = Session(machineId = "mac", sessionId = "s1", title = "Claude", assistant = false)
        val proof = "0123456789abcdef0123456789abcdef"
        val items = listOf(
            Item(id = "msg-1", seq = 1, role = "assistant", kind = "text", text = "Stable reply", from = "Alice"),
            Item(id = "line12#0", seq = 2, role = "assistant", kind = "text", text = "Unverified positional"),
            Item(id = "line12#1", seq = 3, role = "assistant", kind = "text", text = "Verified positional", sourceFingerprint = proof),
            Item(id = "realtime-9", seq = 4, role = "assistant", kind = "text", text = "Synthetic"),
            Item(id = "wake-1", seq = 5, role = "assistant", kind = "text", text = "Wake", wake = true),
            Item(id = "narr-1", seq = 6, role = "assistant", kind = "text", text = "Narration", narration = true),
            Item(id = "notice-1", seq = 7, role = "assistant", kind = "notice", text = "Notice"),
        )
        val rows = projectTranscriptRows(items, emptyList()).filterIsInstance<TranscriptRow.MessageRow>()
        val byId = rows.associateBy { it.stableId }

        assertNotNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("msg-1")))
        assertEquals("Alice", SpatialStarredMessagesModel.draftForRow(agent, byId.getValue("msg-1"), "Fallback")?.speaker)
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("line12#0")))
        assertNotNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("line12#1")))
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("realtime-9")))
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("wake-1")))
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("narr-1")))
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, byId.getValue("notice-1")))

        // Attachment-only text row with blank text and no fullSize is rejected cleanly
        val attachmentOnlyRow = TranscriptRow.MessageRow(
            stableId = "img-only-1",
            isUser = true,
            text = "",
            imageCount = 1,
            itemId = "img-only-1",
            itemRole = "user",
            fullSize = null,
            starEligible = true,
        )
        assertNull(SpatialStarredMessagesModel.sourceForRow(agent, attachmentOnlyRow))
    }

    @Test
    fun builtInAssistantManagerPreservesExplicitIdAndMatchesNullEventBroadcasts() {
        assertNull(SpatialServerEventProjection.normalizeManager(null))
        assertNull(SpatialServerEventProjection.normalizeManager(""))
        assertEquals("assistant", SpatialServerEventProjection.normalizeManager("assistant"))
        assertEquals("work", SpatialServerEventProjection.normalizeManager("work"))
        assertTrue(SpatialServerEventProjection.matchesActiveManager(null, "assistant"))
        assertTrue(SpatialServerEventProjection.matchesActiveManager("assistant", null))
        assertFalse(SpatialServerEventProjection.matchesActiveManager("work", "assistant"))
    }

    @Test
    fun liveStarUnstarFullTextHydrationMergesOlderStarPreservesManagerAndHandles404() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)
        val session = Session(machineId = "hub", sessionId = "asst-1", title = "Main", assistant = true, manager = "assistant")
        val truncatedItem = Item(
            id = "m-big",
            seq = 1,
            role = "assistant",
            kind = "text",
            text = "Preview...",
            fullSize = 200,
        )
        val fullText = "Complete authoritative message body from /full"

        val stored = mutableListOf<StarredSnapshot>()
        var return404 = false
        var itemDeleted = false
        var failRemove = false
        var fullItemCalls = 0
        controller.starredMessagesApiOverride = object : StarredMessagesApi {
            override suspend fun index(): StarredIndex? = if (return404) null else StarredIndex(
                refs = stored.map {
                    StarredReference(
                        id = it.id!!,
                        machineId = it.machineId,
                        sessionId = it.sessionId,
                        itemId = it.itemId,
                        conversation = it.conversation,
                        sourceFingerprint = it.sourceFingerprint,
                    )
                },
                canWrite = true,
            )

            override suspend fun list(): StarredList? = if (return404) null else StarredList(
                stars = stored.toList(),
                canWrite = true,
            )

            override suspend fun add(star: StarredSnapshot): StarredSnapshot {
                val created = star.copy(id = "star-${stored.size + 1}")
                stored.add(0, created)
                return created
            }

            override suspend fun remove(id: String): StarredSnapshot? {
                if (failRemove) throw IOException("remove failed")
                val idx = stored.indexOfFirst { it.id == id }
                return if (idx >= 0) stored.removeAt(idx) else null
            }

            override suspend fun fullItem(session: SessionKey, itemId: String): Item {
                fullItemCalls += 1
                if (itemDeleted) throw HubFailure(kind = HubError.Server, status = 404, message = "Not found")
                return Item(id = itemId, seq = 1, role = "assistant", kind = "text", text = fullText)
            }
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
            sessions = listOf(session),
        )

        // 1. Load index & empty list, then verify live event refreshes empty loaded list
        controller.refreshStarredIndex()
        controller.refreshStarredList()
        scope.advanceUntilIdle()
        assertTrue(controller.state.value.starredMessages.supported)
        assertEquals(0, controller.state.value.starredMessages.count)

        // Built-in assistant ("assistant") receives managerless event and refreshes list even when previously empty
        val remoteSnap = StarredSnapshot(
            id = "star-remote",
            machineId = "hub",
            sessionId = "asst-unlisted",
            itemId = "old-1",
            conversation = StarredConversation.Assistant,
            role = "assistant",
            title = "Older Chat",
            speaker = "Persona",
            sourceManager = "work",
            text = "Older starred note",
        )
        stored.add(remoteSnap)
        controller.applyServerEventForTest(StarredMessagesEvent(manager = null))
        scope.advanceUntilIdle()
        assertEquals(1, controller.state.value.starredMessages.snapshots.size)

        // 2. Opening an older unlisted star merges fullItem into itemsBySession AND preserves sourceManager on stub
        controller.openStarredSnapshot(remoteSnap)
        scope.advanceUntilIdle()
        val unlistedKey = SessionKey("hub", "asst-unlisted")
        assertEquals(HighlightedMessageTarget(unlistedKey, "old-1"), controller.state.value.highlightedMessageTarget)
        assertTrue(controller.state.value.itemsBySession[unlistedKey].orEmpty().any { it.id == "old-1" })
        assertEquals("work", controller.state.value.sessions.firstOrNull { it.key == unlistedKey }?.manager)

        // 2b. Opening an unlisted/archived Agent star restores a session stub so Agent inspector never shows unavailable
        val archivedAgentSnap = StarredSnapshot(
            id = "star-agent",
            machineId = "mac-1",
            sessionId = "archived-agent-9",
            itemId = "line5#0",
            conversation = StarredConversation.Agent,
            sourceFingerprint = "0123456789abcdef0123456789abcdef",
            role = "assistant",
            title = "Archived Agent",
            speaker = "Claude",
            text = "Archived result",
        )
        // Use a stable-id agent star so fullItem matches without needing custom fingerprint on fake item
        val stableAgentSnap = archivedAgentSnap.copy(itemId = "agent-msg-9", sourceFingerprint = null)
        controller.openStarredSnapshot(stableAgentSnap)
        scope.advanceUntilIdle()
        val archivedAgentKey = SessionKey("mac-1", "archived-agent-9")
        assertTrue(controller.state.value.sessions.any { it.key == archivedAgentKey && !it.assistant })
        assertEquals(HighlightedMessageTarget(archivedAgentKey, "agent-msg-9"), controller.state.value.highlightedMessageTarget)

        // Switch back to main session and hydrate snapshots for star/unstar flow
        controller.selectAssistantSession(session.key)
        controller.refreshStarredList()
        scope.advanceUntilIdle()

        // 3. Star a truncated message -> fetches fullItem before POST /starred
        val row = projectTranscriptRows(listOf(truncatedItem), emptyList()).single() as TranscriptRow.MessageRow
        controller.toggleMessageStar(session, row, "Persona")
        scope.advanceUntilIdle()
        assertEquals(3, fullItemCalls)
        assertEquals(fullText, controller.state.value.starredMessages.snapshots.first().text)

        // 4. Quick Switcher surfaces starred snapshot cleanly
        val qsEntries = SpatialQuickSwitcherModel.buildEntries(controller.state.value)
        assertTrue(qsEntries.any { it.target is QuickSwitchTarget.StarredMessage })

        // 5. Failed unstar sets mutationError preserved across drawer refresh, and retryFailedMutationOrRefresh retries it
        failRemove = true
        controller.toggleMessageStar(session, row, "Persona")
        scope.advanceUntilIdle()
        assertNotNull(controller.state.value.starredMessages.mutationError)
        controller.refreshStarredList(clearMutationError = false)
        scope.advanceUntilIdle()
        assertNotNull(controller.state.value.starredMessages.mutationError)
        assertNotNull(controller.state.value.starredMessages.displayError)
        val countBeforeRetry = controller.state.value.starredMessages.count
        failRemove = false
        controller.retryStarredMutationOrRefresh()
        scope.advanceUntilIdle()
        assertNull(controller.state.value.starredMessages.mutationError)
        assertEquals(countBeforeRetry - 1, controller.state.value.starredMessages.count)

        // 6. Missing original item shows calm localized notice key
        controller.clearHighlightedMessage()
        itemDeleted = true
        controller.openStarredSnapshot(controller.state.value.starredMessages.snapshots.first())
        scope.advanceUntilIdle()
        assertNull(controller.state.value.highlightedMessageTarget)
        assertEquals("starred_original_unavailable", controller.state.value.bannerNotice)

        // 7. Unstar succeeds and decrements count even for legacy unverified positional snapshots
        failRemove = false
        val legacySnap = StarredSnapshot(
            id = "star-legacy",
            machineId = "hub",
            sessionId = "asst-1",
            itemId = "line99#0",
            conversation = StarredConversation.Assistant,
            sourceFingerprint = null,
            role = "assistant",
            title = "Main",
            speaker = "Persona",
            text = "Legacy positional star",
        )
        stored.add(legacySnap)
        controller.refreshStarredList(clearMutationError = true)
        scope.advanceUntilIdle()
        val countBeforeLegacyUnstar = controller.state.value.starredMessages.count
        controller.unstarSnapshot(legacySnap)
        scope.advanceUntilIdle()
        assertEquals(countBeforeLegacyUnstar - 1, controller.state.value.starredMessages.count)

        // 8. Older server 404 degrades cleanly to unsupported with zero error
        return404 = true
        controller.refreshStarredIndex()
        scope.advanceUntilIdle()
        assertFalse(controller.state.value.starredMessages.supported)
        assertNull(controller.state.value.starredMessages.error)
    }

    @Test
    fun managerScopingConcurrentOpensAndDuplicateToggleRacesAreFenced() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)

        val addGate = CompletableDeferred<StarredSnapshot>()
        val firstOpenGate = CompletableDeferred<Item>()
        var addCalls = 0
        val workRef = StarredReference("sw-1", "hub", "asst-work", "m1", StarredConversation.Assistant)
        val homeRef = StarredReference("sh-1", "hub", "asst-home", "m2", StarredConversation.Assistant)
        val workRefs = mutableListOf(workRef)
        val requestedManagers = mutableListOf<String?>()

        controller.starredMessagesApiFactoryOverride = { manager ->
            requestedManagers += manager
            object : StarredMessagesApi {
                override suspend fun index(): StarredIndex =
                    StarredIndex(refs = if (manager == "home") listOf(homeRef) else workRefs.toList(), canWrite = true)
                override suspend fun list(): StarredList = StarredList(
                    stars = if (manager == "home") {
                        listOf(
                            StarredSnapshot(
                                id = "sh-1",
                                machineId = "hub",
                                sessionId = "asst-home",
                                itemId = "m2",
                                conversation = StarredConversation.Assistant,
                                role = "assistant",
                                title = "Home",
                                speaker = "Persona",
                                text = "Home star",
                            ),
                        )
                    } else {
                        emptyList()
                    },
                    canWrite = true,
                )
                override suspend fun add(star: StarredSnapshot): StarredSnapshot {
                    addCalls += 1
                    return addGate.await()
                }
                override suspend fun remove(id: String): StarredSnapshot? = null
                override suspend fun fullItem(session: SessionKey, itemId: String): Item =
                    if (itemId == "slow-1") firstOpenGate.await()
                    else Item(id = itemId, seq = 1, role = "assistant", kind = "text", text = "Body")
            }
        }
        val workSession = Session(machineId = "hub", sessionId = "asst-work", title = "Work", assistant = true, manager = "work")
        val homeSession = Session(machineId = "hub", sessionId = "asst-home", title = "Home", assistant = true, manager = "home")
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
            sessions = listOf(workSession, homeSession),
        )

        controller.selectAssistantSession(workSession.key)
        scope.advanceUntilIdle()
        assertEquals("work", controller.state.value.starredMessages.activeManager)
        assertEquals(1, controller.state.value.starredMessages.count)

        assertEquals(
            ServerEventRefreshSignal.StarredMessages,
            SpatialServerEventProjection.classifyRefreshSignal(StarredMessagesEvent("work")),
        )

        // Concurrent openStarredSnapshot: second open cancels slow first open
        val slowSnap = StarredSnapshot("s-slow", "hub", "asst-work", "slow-1", StarredConversation.Assistant, null, "assistant", "Work", "Persona", "work", null, null, "Slow")
        val fastSnap = StarredSnapshot("s-fast", "hub", "asst-work", "fast-2", StarredConversation.Assistant, null, "assistant", "Work", "Persona", "work", null, null, "Fast")
        controller.openStarredSnapshot(slowSnap)
        scope.runCurrent()
        controller.openStarredSnapshot(fastSnap)
        scope.advanceUntilIdle()
        assertEquals(HighlightedMessageTarget(workSession.key, "fast-2"), controller.state.value.highlightedMessageTarget)
        firstOpenGate.complete(Item(id = "slow-1", seq = 1, role = "assistant", kind = "text", text = "Slow"))
        scope.advanceUntilIdle()
        assertEquals(HighlightedMessageTarget(workSession.key, "fast-2"), controller.state.value.highlightedMessageTarget)

        // Event for another manager ("home") is ignored while "work" is active
        val reqBefore = requestedManagers.size
        workRefs += StarredReference("sw-2", "hub", "asst-work", "m9", StarredConversation.Assistant)
        controller.applyServerEventForTest(StarredMessagesEvent("home"))
        scope.advanceUntilIdle()
        assertEquals(reqBefore, requestedManagers.size)

        // Event for active manager ("work") triggers live index refresh
        controller.applyServerEventForTest(StarredMessagesEvent("work"))
        scope.advanceUntilIdle()
        assertEquals(2, controller.state.value.starredMessages.count)

        // Duplicate toggle on the same source while in-flight is ignored
        val newItem = Item(id = "m-new", seq = 5, role = "assistant", kind = "text", text = "New message")
        val row = projectTranscriptRows(listOf(newItem), emptyList()).single() as TranscriptRow.MessageRow
        controller.toggleMessageStar(workSession, row, "Persona")
        scope.runCurrent()
        controller.toggleMessageStar(workSession, row, "Persona")
        scope.runCurrent()
        assertEquals(1, addCalls)

        val savedSnap = SpatialStarredMessagesModel.draftForRow(workSession, row, "Persona")!!.copy(id = "sw-3")
        addGate.complete(savedSnap)
        scope.advanceUntilIdle()
        assertEquals(3, controller.state.value.starredMessages.count)

        // Server-driven SessionRowEvent manager change clears work stars and loads home stars cleanly
        controller.applyServerEventForTest(SessionRowEvent(workSession.copy(manager = "home")))
        scope.advanceUntilIdle()
        assertEquals("home", controller.state.value.starredMessages.activeManager)
        assertEquals(1, controller.state.value.starredMessages.count)
        assertTrue(homeRef.source in controller.state.value.starredMessages.refs)
        assertFalse(workRef.source in controller.state.value.starredMessages.refs)
    }

    @Test
    fun seedDemoStateProducesVerifiedStarredMessage() {
        val demoSession = Session(machineId = "demo", sessionId = "asst", title = "Demo", assistant = true)
        val items = listOf(Item(id = "demo-1", seq = 1, role = "assistant", kind = "text", text = "Hello from Demo"))
        val seeded = SpatialStarredMessagesModel.seedDemoState(demoSession, items, "Persona")
        assertTrue(seeded.supported)
        assertTrue(seeded.canWrite)
        assertEquals(1, seeded.count)
        assertEquals(1, seeded.snapshots.size)
        assertTrue(seeded.snapshots.single().source.isVerified)

        val entries = SpatialQuickSwitcherModel.buildEntries(SpatialUiState(starredMessages = seeded))
        assertEquals(1, entries.count { it.target is QuickSwitchTarget.StarredMessage })
    }
}
