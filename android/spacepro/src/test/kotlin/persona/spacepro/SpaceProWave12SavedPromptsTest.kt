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
import persona.core.contracts.SavedPromptsEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionRowEvent
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.SavedPrompt
import persona.core.contracts.api.SavedPromptsApi
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.ServerEventRefreshSignal
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialSavedPromptsModel
import persona.spacepro.state.SpatialServerEventProjection
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave12SavedPromptsTest {

    private fun noOpMessageTransport() = object : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest) = MessageTransportResult.Accepted
    }

    @Test
    fun insertPromptIntoDraftPreservesFormattingAndHandlesCjk() {
        assertEquals("Summarize today", SpatialSavedPromptsModel.insertPromptIntoDraft("", "  Summarize today  "))
        assertEquals("Existing draft", SpatialSavedPromptsModel.insertPromptIntoDraft("Existing draft", "   "))
        assertEquals(
            "Check PRs please Summarize today",
            SpatialSavedPromptsModel.insertPromptIntoDraft("Check PRs please", "Summarize today"),
        )
        assertEquals(
            "Notes:\nSummarize today",
            SpatialSavedPromptsModel.insertPromptIntoDraft("Notes:\n", "Summarize today"),
        )
        assertEquals(
            "  Draft: Summarize today",
            SpatialSavedPromptsModel.insertPromptIntoDraft("  Draft: ", "Summarize today"),
        )
        assertEquals(
            "帮我看看总结未读消息",
            SpatialSavedPromptsModel.insertPromptIntoDraft("帮我看看", "总结未读消息"),
        )
    }

    @Test
    fun validatePromptInputMatchesServerContractAndDemoNamesAreValid() {
        val demo = SpatialSavedPromptsModel.demoPrompts()
        demo.forEach { p ->
            assertTrue(
                "Demo prompt ${p.name} must satisfy server name/text rules",
                SpatialSavedPromptsModel.validatePromptInput(p.name, p.text, emptyList())
                    is SpatialSavedPromptsModel.ValidationResult.Valid,
            )
        }
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Invalid("saved_prompt_err_name"),
            SpatialSavedPromptsModel.validatePromptInput("has space", "ok", emptyList()),
        )
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Invalid("saved_prompt_err_name"),
            SpatialSavedPromptsModel.validatePromptInput("a".repeat(33), "ok", emptyList()),
        )
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Valid("standup", "Line1\nLine2"),
            SpatialSavedPromptsModel.validatePromptInput(" /standup ", "Line1\r\nLine2", emptyList()),
        )
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Invalid("saved_prompt_err_name_taken"),
            SpatialSavedPromptsModel.validatePromptInput("MORNING-BRIEFING", "text", demo),
        )
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Invalid("saved_prompt_err_text"),
            SpatialSavedPromptsModel.validatePromptInput("ok", "a".repeat(8_001), emptyList()),
        )
        val full = (1..100).map { SavedPrompt(id = "id$it", name = "p$it", text = "t$it") }
        assertEquals(
            SpatialSavedPromptsModel.ValidationResult.Invalid("saved_prompt_err_too_many"),
            SpatialSavedPromptsModel.validatePromptInput("p101", "t101", full),
        )
    }

    @Test
    fun formatSavedPromptErrorPreservesLocalizedServer4xxAcrossLocales() {
        val zhRefusal = HubFailure(
            kind = HubError.Server,
            status = 409,
            message = "已有同名提示词",
        )
        assertEquals("已有同名提示词", SpatialSavedPromptsModel.formatSavedPromptError(zhRefusal, "zh-Hans"))
        val jaRefusal = HubFailure(
            kind = HubError.Server,
            status = 400,
            message = "プロンプト名が不正です",
        )
        assertEquals("プロンプト名が不正です", SpatialSavedPromptsModel.formatSavedPromptError(jaRefusal, "ja"))
    }

    @Test
    fun movePromptReordersWithinBoundsAndNoOpsAtEdges() {
        val list = listOf(
            SavedPrompt(id = "p1", name = "One", text = "1"),
            SavedPrompt(id = "p2", name = "Two", text = "2"),
            SavedPrompt(id = "p3", name = "Three", text = "3"),
        )
        assertEquals(list, SpatialSavedPromptsModel.movePrompt(list, "p1", -1))
        assertEquals(list, SpatialSavedPromptsModel.movePrompt(list, "p3", +1))
        assertEquals(list, SpatialSavedPromptsModel.movePrompt(list, "missing", -1))
        assertEquals(listOf("p2", "p1", "p3"), SpatialSavedPromptsModel.movePrompt(list, "p2", -1).map(SavedPrompt::id))
        assertEquals(listOf("p1", "p3", "p2"), SpatialSavedPromptsModel.movePrompt(list, "p2", +1).map(SavedPrompt::id))
    }

    @Test
    fun liveSavedPromptsSupportsLoadAppendSaveFailureRetryReorder409ResyncDeleteRollbackAnd404Degradation() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)

        val remote = mutableListOf(
            SavedPrompt(id = "p1", name = "morning-briefing", text = "Summarize today"),
            SavedPrompt(id = "p2", name = "unread-digest", text = "Group unread"),
        )
        var failSave = false
        var failDelete = false
        var failReorderConflict = false
        var return404 = false
        var nextId = 3
        var capturedSavedText: String? = null
        controller.savedPromptsApiOverride = object : SavedPromptsApi {
            override suspend fun list(): List<SavedPrompt>? = if (return404) null else remote.toList()
            override suspend fun save(id: String?, name: String, text: String): SavedPrompt {
                if (failSave) throw IOException("save failed")
                capturedSavedText = text
                val created = SavedPrompt(id = id ?: "p${nextId++}", name = name, text = text)
                val idx = remote.indexOfFirst { it.id == created.id }
                if (idx >= 0) remote[idx] = created else remote.add(created)
                return created
            }
            override suspend fun reorder(ids: List<String>): List<SavedPrompt> {
                if (failReorderConflict) {
                    // Simulate another device adding p4 before our reorder hit the server -> 409 Conflict
                    if (remote.none { it.id == "p4" }) {
                        remote.add(SavedPrompt(id = "p4", name = "remote-added", text = "From Mac"))
                    }
                    throw HubFailure(kind = HubError.Server, status = 409, message = "Order out of date")
                }
                val byId = remote.associateBy(SavedPrompt::id)
                val next = ids.mapNotNull { byId[it] }
                remote.clear()
                remote.addAll(next)
                return next
            }
            override suspend fun delete(id: String) {
                if (failDelete) throw IOException("delete failed")
                remote.removeAll { it.id == id }
            }
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
        )

        // 1. Load
        controller.refreshSavedPrompts()
        scope.advanceUntilIdle()
        assertTrue(controller.state.value.savedPrompts.supported)
        assertEquals(listOf("p1", "p2"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // 2. Save failure preserves saveSuccessSeq (so composer draft stays intact) and records saveError
        failSave = true
        val longText = "A".repeat(5_500) + "\uD83D\uDE80"
        controller.saveSavedPrompt(null, "standup", longText)
        scope.advanceUntilIdle()
        assertEquals(0L, controller.state.value.savedPrompts.saveSuccessSeq)
        assertNotNull(controller.state.value.savedPrompts.saveError)
        assertFalse(controller.state.value.savedPrompts.saving)

        // 3. Retry save succeeds without truncating >4,000-char text and appends at the end matching server order
        failSave = false
        controller.saveSavedPrompt(null, "standup", longText)
        scope.advanceUntilIdle()
        assertEquals(1L, controller.state.value.savedPrompts.saveSuccessSeq)
        assertNull(controller.state.value.savedPrompts.saveError)
        assertEquals(longText, capturedSavedText)
        assertEquals(listOf("p1", "p2", "p3"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // 4. Reorder 409 Conflict immediately re-reads authoritative server list (picking up p4)
        failReorderConflict = true
        controller.moveSavedPrompt("p3", -1)
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p2", "p3", "p4"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        failReorderConflict = false
        controller.moveSavedPrompt("p3", -1)
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p3", "p2", "p4"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
        assertNull(controller.state.value.savedPrompts.error)

        // 5. Delete rollback on failure, then succeed
        failDelete = true
        controller.deleteSavedPrompt("p3")
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p3", "p2", "p4"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
        assertNotNull(controller.state.value.savedPrompts.error)

        failDelete = false
        controller.deleteSavedPrompt("p3")
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p2", "p4"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
        assertNull(controller.state.value.savedPrompts.error)

        // 6. Older hub 404 degrades gracefully to unsupported with zero error
        return404 = true
        controller.refreshSavedPrompts()
        scope.advanceUntilIdle()
        assertFalse(controller.state.value.savedPrompts.supported)
        assertTrue(controller.state.value.savedPrompts.prompts.isEmpty())
        assertNull(controller.state.value.savedPrompts.error)
    }

    @Test
    fun mutationCancellingInFlightLoadSchedulesDeferredResync() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)
        val firstGate = CompletableDeferred<List<SavedPrompt>>()
        val delayedLoadGate = CompletableDeferred<List<SavedPrompt>>()
        var listCalls = 0
        controller.savedPromptsApiOverride = object : SavedPromptsApi {
            override suspend fun list(): List<SavedPrompt> {
                listCalls += 1
                return when (listCalls) {
                    1 -> firstGate.await()
                    2 -> listOf(
                        SavedPrompt(id = "p1", name = "one", text = "1"),
                        SavedPrompt(id = "p2", name = "two", text = "2"),
                    )
                    3 -> delayedLoadGate.await()
                    else -> listOf(
                        SavedPrompt(id = "p1", name = "one", text = "1"),
                        SavedPrompt(id = "p-other-device", name = "from-mac", text = "Synced"),
                    )
                }
            }
            override suspend fun save(id: String?, name: String, text: String) =
                SavedPrompt(id = "p3", name = name, text = text)
            override suspend fun reorder(ids: List<String>) = ids.map { SavedPrompt(id = it, name = it, text = it) }
            override suspend fun delete(id: String) = Unit
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
        )

        // Newer refresh supersedes older load
        controller.refreshSavedPrompts()
        scope.runCurrent()
        controller.refreshSavedPrompts()
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p2"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        firstGate.complete(listOf(SavedPrompt(id = "stale", name = "stale", text = "Old")))
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p2"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // Delete cancels in-flight GET #3 and schedules deferred resync GET #4 so cross-device edits aren't lost
        controller.refreshSavedPrompts()
        scope.runCurrent()
        controller.deleteSavedPrompt("p2")
        scope.advanceUntilIdle()
        assertEquals(4, listCalls)
        assertEquals(listOf("p1", "p-other-device"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // Completing cancelled GET #3 later cannot resurrect p2
        delayedLoadGate.complete(
            listOf(
                SavedPrompt(id = "p1", name = "one", text = "1"),
                SavedPrompt(id = "p2", name = "two", text = "2"),
            ),
        )
        scope.advanceUntilIdle()
        assertEquals(listOf("p1", "p-other-device"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
    }

    @Test
    fun concurrentMutationsAreSerializedUnderSingleGate() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)
        val saveGate = CompletableDeferred<SavedPrompt>()
        var deleteCalls = 0
        var reorderCalls = 0
        controller.savedPromptsApiOverride = object : SavedPromptsApi {
            override suspend fun list(): List<SavedPrompt> = listOf(
                SavedPrompt(id = "p1", name = "one", text = "1"),
                SavedPrompt(id = "p2", name = "two", text = "2"),
            )
            override suspend fun save(id: String?, name: String, text: String): SavedPrompt = saveGate.await()
            override suspend fun reorder(ids: List<String>): List<SavedPrompt> {
                reorderCalls += 1
                return emptyList()
            }
            override suspend fun delete(id: String) {
                deleteCalls += 1
            }
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
        )
        controller.refreshSavedPrompts()
        scope.advanceUntilIdle()

        controller.saveSavedPrompt(null, "three", "3")
        scope.runCurrent()
        assertTrue(controller.state.value.savedPrompts.isMutating)
        controller.deleteSavedPrompt("p1")
        controller.moveSavedPrompt("p2", -1)
        scope.runCurrent()
        assertEquals(0, deleteCalls)
        assertEquals(0, reorderCalls)

        saveGate.complete(SavedPrompt(id = "p3", name = "three", text = "3"))
        scope.advanceUntilIdle()
        assertFalse(controller.state.value.savedPrompts.isMutating)
        assertEquals(listOf("p1", "p2", "p3"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
    }

    @Test
    fun managerScopingFollowsActiveAssistantFallbackAndServerRowUpdates() = runTest {
        val scope = TestScope(StandardTestDispatcher(testScheduler))
        val controller = SpatialAppController(scope)

        val workPrompts = mutableListOf(SavedPrompt(id = "w1", name = "work-brief", text = "Work summary"))
        val homePrompts = mutableListOf(SavedPrompt(id = "h1", name = "home-list", text = "Groceries"))
        val requestedManagers = mutableListOf<String?>()
        controller.savedPromptsApiFactoryOverride = { manager ->
            requestedManagers += manager
            val backing = if (manager == "home") homePrompts else workPrompts
            object : SavedPromptsApi {
                override suspend fun list(): List<SavedPrompt> = backing.toList()
                override suspend fun save(id: String?, name: String, text: String): SavedPrompt =
                    SavedPrompt(id = id ?: "new", name = name, text = text).also { backing += it }
                override suspend fun reorder(ids: List<String>): List<SavedPrompt> = backing.toList()
                override suspend fun delete(id: String) { backing.removeAll { it.id == id } }
            }
        }
        val mainHomeSession = Session(
            machineId = "hub",
            sessionId = "asst-main-home",
            title = "Home Main",
            assistant = true,
            manager = "home",
        )
        val newerWorkSession = Session(
            machineId = "hub",
            sessionId = "asst-work",
            title = "Work",
            assistant = true,
            manager = "work",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noOpMessageTransport(),
            composer = null,
            sessions = listOf(newerWorkSession, mainHomeSession),
        )
        // Reconcile sets mainAssistantSessionId = asst-main-home -> fallback prefers main assistant ("home")
        controller.reconcileLiveSnapshotForTest(
            sessions = listOf(newerWorkSession, mainHomeSession),
            mainAssistantId = "asst-main-home",
        )
        controller.refreshSavedPrompts()
        scope.advanceUntilIdle()
        assertEquals("home", controller.state.value.savedPrompts.activeManager)
        assertEquals(listOf("h1"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // Select work assistant session -> fetches manager="work"
        controller.selectAssistantSession(SessionKey("hub", "asst-work"))
        scope.advanceUntilIdle()
        assertEquals("work", controller.state.value.savedPrompts.activeManager)
        assertEquals(listOf("w1"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // ServerEvent classification check
        assertEquals(
            ServerEventRefreshSignal.SavedPrompts,
            SpatialServerEventProjection.classifyRefreshSignal(SavedPromptsEvent("work")),
        )

        // Event for another manager ("home") is ignored while "work" is active
        val requestsBeforeIgnored = requestedManagers.size
        workPrompts += SavedPrompt(id = "w2", name = "work-pr", text = "Review PRs")
        controller.applyServerEventForTest(SavedPromptsEvent(manager = "home"))
        scope.advanceUntilIdle()
        assertEquals(requestsBeforeIgnored, requestedManagers.size)
        assertEquals(listOf("w1"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // Event for active manager ("work") triggers live refresh
        controller.applyServerEventForTest(SavedPromptsEvent(manager = "work"))
        scope.advanceUntilIdle()
        assertEquals(listOf("w1", "w2"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))

        // Server-driven SessionRowEvent updates active session's authoritative manager -> reloads prompts
        controller.applyServerEventForTest(SessionRowEvent(newerWorkSession.copy(manager = "home")))
        scope.advanceUntilIdle()
        assertEquals("home", controller.state.value.savedPrompts.activeManager)
        assertEquals(listOf("h1"), controller.state.value.savedPrompts.prompts.map(SavedPrompt::id))
    }
}
