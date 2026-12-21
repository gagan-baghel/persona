package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SwarmBoardResponse
import persona.core.contracts.SwarmGoal
import persona.core.contracts.SwarmMember
import persona.core.contracts.SwarmMessage
import persona.core.contracts.SwarmMeta
import persona.core.contracts.SwarmPlan
import persona.core.contracts.SwarmThread
import persona.core.contracts.api.SwarmBoardApi
import persona.core.contracts.api.SwarmBoardReadResult
import persona.core.domain.sort.canRead
import persona.core.domain.sort.canSend
import persona.core.hub.HubError
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SettingsSection
import persona.spacepro.state.SpatialAgentLifecycleModel
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialSwarmBoardModel
import persona.spacepro.state.SpatialSwarmError
import persona.spacepro.state.SpatialSwarmReadStatus
import persona.spacepro.state.SpatialSwarmTarget
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.toDetachedAgentWindowSlice

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave17SwarmBoardTest {

    private data class RecordedCall(
        val isAssistant: Boolean,
        val mid: String?,
        val sid: String,
        val manager: String?,
        val sinceSeq: Long,
        val limit: Int?,
        val summary: Boolean,
    )

    private class FakeSwarmBoardApi : SwarmBoardApi {
        val calls = mutableListOf<RecordedCall>()
        val queuedResponses = ArrayDeque<SwarmBoardReadResult>()
        val queuedSummaryResponses = ArrayDeque<SwarmBoardReadResult>()
        var defaultResult: SwarmBoardReadResult = SwarmBoardReadResult.Loaded(SwarmBoardResponse(present = false))
        var nextGate: CompletableDeferred<Unit>? = null
        var summaryGate: CompletableDeferred<Unit>? = null

        private fun nextResult(summary: Boolean): SwarmBoardReadResult = when {
            summary && queuedSummaryResponses.isNotEmpty() -> queuedSummaryResponses.removeFirst()
            queuedResponses.isNotEmpty() -> queuedResponses.removeFirst()
            else -> defaultResult
        }

        override suspend fun sessionSwarm(
            session: SessionKey,
            sinceSeq: Long,
            limit: Int?,
            summary: Boolean,
        ): SwarmBoardReadResult {
            calls += RecordedCall(false, session.machineId, session.sessionId, null, sinceSeq, limit, summary)
            val result = nextResult(summary)
            if (summary) summaryGate?.await() else nextGate?.await()
            return result
        }

        override suspend fun assistantSwarm(
            conversationId: String,
            machineId: String?,
            manager: String?,
            sinceSeq: Long,
            limit: Int?,
            summary: Boolean,
        ): SwarmBoardReadResult {
            calls += RecordedCall(true, machineId, conversationId, manager, sinceSeq, limit, summary)
            val result = nextResult(summary)
            if (summary) summaryGate?.await() else nextGate?.await()
            return result
        }
    }

    private fun sampleBoard(
        swarmId: String = "sw-1",
        active: Boolean = true,
        latestSeq: Long = 2L,
        hasMore: Boolean = false,
        coordinatorSessionId: String? = "conv-1",
        messages: List<SwarmMessage> = listOf(
            SwarmMessage(seq = 1L, agent = "coordinator", text = "Start wave", time = "10:00:00"),
            SwarmMessage(seq = 2L, agent = "worker-a", text = "Building UI", time = "10:01:00"),
        ),
    ): SwarmBoardResponse = SwarmBoardResponse(
        present = true,
        active = active,
        machineId = "mac-1",
        sessionId = "sess-1",
        latestSeq = latestSeq,
        hasMore = hasMore,
        swarm = SwarmMeta(swarmId = swarmId, title = "Release Swarm"),
        plan = SwarmPlan(
            goal = SwarmGoal(title = "Ship Wave 17", line = "Live Swarm Board monitor"),
            threads = listOf(
                SwarmThread(id = "t-ui", title = "UI", tasks = listOf("worker-a")),
                SwarmThread(id = "t-qa", title = "QA", tasks = listOf("worker-b")),
            ),
        ),
        members = listOf(
            SwarmMember(
                name = "coordinator",
                role = "coordinator",
                state = "waiting",
                appliedModel = "gpt-6.3",
                machineId = "mac-1",
                sessionId = coordinatorSessionId,
            ),
            SwarmMember(
                name = "worker-a",
                role = "worker",
                state = if (active) "working" else "stopped",
                appliedModel = "claude-sonnet",
                machineId = "mac-1",
                sessionId = "worker-sess-a",
            ),
            SwarmMember(
                name = "worker-b",
                role = "worker",
                state = "stopped",
                appliedModel = "gemini-2.5",
            ),
        ),
        messages = messages,
    )

    private fun newLiveController(
        scope: CoroutineScope,
        api: SwarmBoardApi,
        sessions: List<Session> = emptyList(),
        selectedAssistantKey: SessionKey? = null,
    ): SpatialAppController {
        val controller = SpatialAppController(scope = scope)
        controller.swarmBoardApiOverrideForTest = api
        controller.setSwarmPollDelaysForTest(activeMs = 1_000L, catchupMs = 100L)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://mac.local",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                sessions = sessions,
                selectedAssistantSessionKey = selectedAssistantKey,
            ),
        )
        return controller
    }

    @Test
    fun summaryProbeCachesPresenceAndMarksUnsupportedTargets() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true, manager = "mgr-1")
        val agent = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY", status = "working", agent = "agy")
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst, agent), selectedAssistantKey = asst.key)

        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))
        controller.probeSwarmSummary(asst)
        advanceUntilIdle()

        assertEquals(1, api.calls.size)
        assertTrue(api.calls.single().isAssistant)
        assertTrue(api.calls.single().summary)
        assertEquals("mgr-1", api.calls.single().manager)
        val summary = controller.state.value.swarmBoard.summaryFor(asst)
        assertNotNull(summary)
        assertTrue(summary!!.present)
        assertTrue(summary.active)
        assertEquals(1, summary.workingCount)

        // Unsupported route degrades silently and avoids repeat probes until forced or reconnected.
        api.queuedResponses += SwarmBoardReadResult.Unsupported
        controller.probeSwarmSummary(agent)
        advanceUntilIdle()
        assertNull(controller.state.value.swarmBoard.summaryFor(agent))
        val targetKey = SpatialSwarmTarget.forSession(agent).cacheKey
        assertTrue(targetKey in controller.state.value.swarmBoard.unsupportedTargets)

        controller.probeSwarmSummary(agent)
        advanceUntilIdle()
        assertEquals("Unsupported target must not re-probe without force", 2, api.calls.size)
    }

    @Test
    fun incrementalPaginationUsesDeliveredSeqAndDrainsEndedBoardsWithoutSkipping() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val agent = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY", status = "working", agent = "agy")
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(agent))
        controller.openAgentInSubwindow(agent.key, SubwindowTab.Chat)

        // Initial tail returns seq 7..8 (latestSeq=8, active=true).
        // Server contract (server/internal/node/agyswarm/swarm_test.go:229-237):
        // Next incremental call (sinceSeq=8) returns page [9, 10] with board-wide latestSeq=12, hasMore=true,
        // even though the board just ended (active=false)!
        // Client MUST advance cursor ONLY to 10 (NOT 12!), drain [11, 12] at catchup interval, then stop!
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = true,
                latestSeq = 8L,
                hasMore = true, // Older messages before tail; initial load cursor starts at tail end (8).
                messages = listOf(
                    SwarmMessage(seq = 7L, agent = "coordinator", text = "Step 7"),
                    SwarmMessage(seq = 8L, agent = "worker-a", text = "Step 8"),
                ),
            ),
        )
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = false,
                latestSeq = 12L,
                hasMore = true,
                messages = listOf(
                    SwarmMessage(seq = 9L, agent = "worker-a", text = "Step 9"),
                    SwarmMessage(seq = 10L, agent = "worker-a", text = "Step 10"),
                ),
            ),
        )
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = false,
                latestSeq = 12L,
                hasMore = false,
                messages = listOf(
                    SwarmMessage(seq = 11L, agent = "worker-b", text = "Step 11"),
                    SwarmMessage(seq = 12L, agent = "coordinator", text = "All done"),
                ),
            ),
        )

        controller.openSwarmBoard(agent)
        runCurrent()
        assertEquals(SpatialSwarmReadStatus.Loaded, controller.state.value.swarmBoard.readStatus)
        assertEquals(listOf(7L, 8L), controller.state.value.swarmBoard.messages.map { it.seq })
        assertEquals(8L, controller.state.value.swarmBoard.baselineSeq)
        assertTrue(controller.state.value.swarmBoard.baselineInitialized)
        assertEquals(0L, api.calls[0].sinceSeq)

        // Advance active poll interval (1000ms) -> sinceSeq = 8 -> gets [9, 10], latestSeq = 12, hasMore = true, active = false.
        advanceTimeBy(1_050L)
        runCurrent()
        assertEquals(2, api.calls.size)
        assertEquals(8L, api.calls[1].sinceSeq)
        assertEquals(listOf(7L, 8L, 9L, 10L), controller.state.value.swarmBoard.messages.map { it.seq })
        assertEquals(2, controller.state.value.swarmBoard.newMessagesSinceOpenCount)

        // Must drain remaining incremental page at catch-up interval (100ms) using sinceSeq = 10 (NOT 12!), even though active=false!
        advanceTimeBy(150L)
        runCurrent()
        assertEquals(3, api.calls.size)
        assertEquals("Incremental cursor MUST advance by delivered max (10), never board latestSeq (12)", 10L, api.calls[2].sinceSeq)
        assertEquals(listOf(7L, 8L, 9L, 10L, 11L, 12L), controller.state.value.swarmBoard.messages.map { it.seq })
        assertEquals(4, controller.state.value.swarmBoard.newMessagesSinceOpenCount)

        // Once drained & ended, polling MUST stop cleanly!
        advanceTimeBy(10_000L)
        runCurrent()
        assertEquals("Ended and drained swarm must stop polling", 3, api.calls.size)
    }

    @Test
    fun visibilityReconciliationStopsHiddenPollersAndPreservesSharedDetachedBoards() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asstMgrA = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true, manager = "mgr-a")
        val asstMgrB = asstMgrA.copy(manager = "mgr-b")
        val agentA = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY 1", status = "working", agent = "agy")
        val agentB = Session(machineId = "mac-1", sessionId = "agy-2", title = "AGY 2", status = "working", agent = "agy")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asstMgrA, agentA, agentB),
            selectedAssistantKey = asstMgrA.key,
        )
        api.defaultResult = SwarmBoardReadResult.Loaded(sampleBoard(active = true))

        // 1. Agent Inspector Chat -> Terminal tab MUST cancel board polling immediately!
        controller.openAgentInSubwindow(agentA.key, SubwindowTab.Chat)
        controller.openSwarmBoard(agentA)
        runCurrent()
        assertNotNull(controller.state.value.swarmBoard.openTarget)
        val callsBeforeTabSwitch = api.calls.size
        controller.switchSubwindowTab(SubwindowTab.Terminal)
        assertNull("Switching Chat -> Terminal must close hidden board", controller.state.value.swarmBoard.openTarget)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals(callsBeforeTabSwitch, api.calls.size)

        // 2. Agent Inspector Chat -> NeedsYou reviewer MUST cancel board polling!
        controller.switchSubwindowTab(SubwindowTab.Chat)
        controller.openSwarmBoard(agentA)
        runCurrent()
        val callsBeforeReviewer = api.calls.size
        controller.reviewNextNeedsYou()
        assertNull("Switching Inspector -> NeedsYou must close hidden board", controller.state.value.swarmBoard.openTarget)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals(callsBeforeReviewer, api.calls.size)

        // 3. Assistant -> Agents via focusComputerAgents (even with subwindowMode == None) MUST cancel Assistant board!
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        controller.openSwarmBoard(asstMgrA)
        runCurrent()
        assertNotNull(controller.state.value.swarmBoard.openTarget)
        val callsBeforeFocus = api.calls.size
        controller.focusComputerAgents("mac-1")
        assertNull("focusComputerAgents must close hidden Assistant board", controller.state.value.swarmBoard.openTarget)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals(callsBeforeFocus, api.calls.size)

        // 4. Assistant manager change under the same SessionKey MUST close old manager's board!
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        controller.openSwarmBoard(asstMgrA)
        runCurrent()
        assertEquals("mgr-a", controller.state.value.swarmBoard.openTarget?.manager)
        controller.seedTestStateForTest(controller.state.value.copy(sessions = listOf(asstMgrB, agentA, agentB)))
        controller.reconcileSwarmBoardVisibility()
        assertNull("Changing Assistant manager must close old manager's board", controller.state.value.swarmBoard.openTarget)

        // 5. Detached window refcounting & main-window independence (P2-6):
        // Attach TWO detached windows for agentA; open board; main window navigates to Settings / Web / Agents -> board STAYS OPEN!
        controller.attachDetachedAgentWindow(agentA.key)
        controller.attachDetachedAgentWindow(agentA.key)
        controller.openSwarmBoard(agentA)
        runCurrent()
        assertEquals(agentA.key, controller.state.value.swarmBoard.openTarget?.sessionKey)

        controller.openSettings(SettingsSection.Connection)
        controller.openHubWebDestination(HubWebDestination.Inbox)
        controller.selectPrimaryDestination(PrimaryDestination.Agents)
        controller.closeSubwindow()
        assertEquals(
            "Main window navigation must NOT close an unrelated detached window's open Swarm Board",
            agentA.key,
            controller.state.value.swarmBoard.openTarget?.sessionKey,
        )

        // Closing 1 of 2 detached windows keeps shared board open; closing the 2nd cancels it!
        controller.detachAgentWindow(agentA.key)
        assertEquals("One detached consumer still mounted -> keep board open", agentA.key, controller.state.value.swarmBoard.openTarget?.sessionKey)
        val callsBeforeFinalDetach = api.calls.size
        controller.detachAgentWindow(agentA.key)
        assertNull("Last detached consumer closed -> must close board", controller.state.value.swarmBoard.openTarget)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals(callsBeforeFinalDetach, api.calls.size)

        // 6. Detached session disappearing/archived closes detached board immediately!
        controller.attachDetachedAgentWindow(agentB.key)
        controller.openSwarmBoard(agentB)
        runCurrent()
        assertEquals(agentB.key, controller.state.value.swarmBoard.openTarget?.sessionKey)
        controller.seedTestStateForTest(
            controller.state.value.copy(sessions = listOf(asstMgrB, agentA, agentB.copy(archived = true))),
        )
        controller.reconcileSwarmBoardVisibility()
        assertNull("Archiving a detached session must close its open Swarm Board", controller.state.value.swarmBoard.openTarget)
    }

    @Test
    fun closeAndHubTeardownCancelInFlightPollingAndRejectStaleResponses() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gate = CompletableDeferred<Unit>()
        val api = FakeSwarmBoardApi().apply { nextGate = gate }
        val agent = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY", status = "working", agent = "agy")
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(agent))
        controller.openAgentInSubwindow(agent.key, SubwindowTab.Chat)
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))

        controller.openSwarmBoard(agent)
        runCurrent()
        assertEquals(SpatialSwarmReadStatus.Loading, controller.state.value.swarmBoard.readStatus)

        // Close before response returns -> stale response MUST be ignored & zero further polls scheduled.
        controller.closeSwarmBoard()
        gate.complete(Unit)
        advanceTimeBy(5_000L)
        runCurrent()
        assertNull(controller.state.value.swarmBoard.openTarget)
        assertNull(controller.state.value.swarmBoard.board)
        assertEquals(1, api.calls.size)

        // Reopen, load active board, then teardown hub -> polling MUST stop immediately and state reset.
        api.nextGate = null
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))
        controller.openSwarmBoard(agent)
        runCurrent()
        assertNotNull(controller.state.value.swarmBoard.board)
        val callsBeforeTeardown = api.calls.size
        controller.teardownActiveHubForTest()
        advanceTimeBy(5_000L)
        runCurrent()
        assertNull(controller.state.value.swarmBoard.openTarget)
        assertTrue(controller.state.value.swarmBoard.summariesByTarget.isEmpty())
        assertEquals(callsBeforeTeardown, api.calls.size)
    }

    @Test
    fun forbiddenAbsenceAndSanitizedErrorsProtectCopyAndProgressiveDisclosure() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val agent = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY", status = "working", agent = "agy")
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(agent))
        controller.openAgentInSubwindow(agent.key, SubwindowTab.Chat)

        // Seed summary badge first, then Forbidden MUST clear cached summary and sanitize "Hub" copy.
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))
        controller.probeSwarmSummary(agent)
        advanceUntilIdle()
        assertNotNull(controller.state.value.swarmBoard.summaryFor(agent))

        api.queuedResponses += SwarmBoardReadResult.Forbidden("Hub role lacks board read scope")
        controller.openSwarmBoard(agent)
        advanceTimeBy(5_000L)
        runCurrent()
        val status = controller.state.value.swarmBoard.readStatus as? SpatialSwarmReadStatus.Forbidden
        assertNotNull(status)
        assertNull("Forbidden error detail must fail closed to localized UI fallback", status!!.detail)
        assertNull("Forbidden must clear previously cached summary badge", controller.state.value.swarmBoard.summaryFor(agent))
        assertEquals(2, api.calls.size)

        // Loaded board encountering raw transport failure ("503 hub restarting") sanitizes to localized fallback (detail == null)
        // with ZERO "hub" copy, preserves readable messages, and stops after 3 consecutive errors!
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, latestSeq = 2L))
        api.queuedResponses += SwarmBoardReadResult.Failed("503 hub restarting")
        api.queuedResponses += SwarmBoardReadResult.Failed("503 hub restarting")
        api.queuedResponses += SwarmBoardReadResult.Failed("503 hub restarting")
        controller.openSwarmBoard(agent)
        runCurrent()
        assertEquals(2, controller.state.value.swarmBoard.messages.size)

        advanceTimeBy(1_050L); runCurrent()
        assertEquals(
            "Raw HTTP transport error must fall back to localized string resource (detail == null)",
            SpatialSwarmError(detail = null),
            controller.state.value.swarmBoard.inlineError,
        )
        assertEquals("Loaded messages preserved across transient poll failure", 2, controller.state.value.swarmBoard.messages.size)

        advanceTimeBy(2_100L); runCurrent()
        advanceTimeBy(2_100L); runCurrent()
        val callsAfterBackoffCap = api.calls.size
        advanceTimeBy(15_000L); runCurrent()
        assertEquals("Polling stops after 3 consecutive errors until user retries", callsAfterBackoffCap, api.calls.size)

        // Confirmed absence (present=false) MUST remove cached summary AND close open panel (P2-8)!
        api.queuedResponses += SwarmBoardReadResult.Loaded(SwarmBoardResponse(present = false))
        controller.refreshSwarmBoard()
        runCurrent()
        assertNull("present=false must clear cached summary", controller.state.value.swarmBoard.summaryFor(agent))
        assertNull("present=false must close open panel", controller.state.value.swarmBoard.openTarget)
    }

    @Test
    fun lateSummaryProbeSwarmReplacementAndInitiallyEmptyBoardWorkCleanly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val probeGate = CompletableDeferred<Unit>()
        val api = FakeSwarmBoardApi().apply { summaryGate = probeGate }
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)

        // P2-4: Start a summary probe that suspends, then open board & load present=true.
        // Completing the stale probe with Unsupported MUST NOT erase the fresh badge!
        api.queuedSummaryResponses += SwarmBoardReadResult.Unsupported
        controller.probeSwarmSummary(asst)
        runCurrent()

        // P2-9: Board starts initially EMPTY (latestSeq = 0, messages = emptyList, active = true).
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(swarmId = "sw-1", active = true, latestSeq = 0L, messages = emptyList()),
        )
        controller.openSwarmBoard(asst)
        runCurrent()
        probeGate.complete(Unit)
        runCurrent()
        assertNotNull("Stale probe must NOT overwrite fresh open board summary", controller.state.value.swarmBoard.summaryFor(asst))
        assertTrue(controller.state.value.swarmBoard.baselineInitialized)
        assertEquals(0L, controller.state.value.swarmBoard.baselineSeq)
        assertEquals(0, controller.state.value.swarmBoard.newMessagesSinceOpenCount)

        // First messages arriving on an initially empty board MUST be marked as new!
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                swarmId = "sw-1",
                active = true,
                latestSeq = 2L,
                messages = listOf(
                    SwarmMessage(seq = 1L, agent = "coordinator", text = "First"),
                    SwarmMessage(seq = 2L, agent = "worker-a", text = "Second"),
                ),
            ),
        )
        advanceTimeBy(1_050L); runCurrent()
        assertEquals("Messages arriving on an initially empty board MUST count as new", 2, controller.state.value.swarmBoard.newMessagesSinceOpenCount)
        assertEquals(
            listOf(1L, 2L),
            SpatialSwarmBoardModel.filterMessages(
                messages = controller.state.value.swarmBoard.messages,
                selectedMember = null,
                selectedThread = null,
                onlyNew = true,
                baselineSeq = controller.state.value.swarmBoard.baselineSeq,
                baselineInitialized = controller.state.value.swarmBoard.baselineInitialized,
            ).map { it.seq },
        )

        // P2-5: Replacement swarm (`sw-2`) arrives during incremental polling with restarted seq=1!
        // Coordinator MUST clear old history & filters and immediately re-fetch sw-2 from sinceSeq=0!
        controller.selectSwarmMemberFilter("worker-a")
        controller.toggleSwarmOnlyNew()
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(swarmId = "sw-2", active = true, latestSeq = 1L, messages = emptyList()),
        )
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                swarmId = "sw-2",
                active = false,
                latestSeq = 1L,
                messages = listOf(SwarmMessage(seq = 1L, agent = "coordinator", text = "Fresh sw-2 brief")),
            ),
        )
        advanceTimeBy(1_050L); runCurrent()
        assertEquals("sw-2", controller.state.value.swarmBoard.board?.swarm?.swarmId)
        assertEquals(listOf("Fresh sw-2 brief"), controller.state.value.swarmBoard.messages.map { it.text })
        assertNull("Swarm replacement must clear stale member filter", controller.state.value.swarmBoard.selectedMember)
        assertFalse("Swarm replacement must clear stale onlyNew filter", controller.state.value.swarmBoard.onlyNew)
        assertEquals("Immediate replacement refetch must use sinceSeq=0", 0L, api.calls.last().sinceSeq)
    }

    @Test
    fun reconnectAndLiveActivityDiscoverNewlyStartedSwarms() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        var nowMs = 10_000L
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)
        controller.setSwarmProbeClockForTest(cooldownMs = 15_000L, clockMs = { nowMs })

        // Initially unsupported on old server -> reconnect clears unsupported & immediately reprobes!
        api.queuedResponses += SwarmBoardReadResult.Unsupported
        controller.probeSwarmSummary(asst)
        advanceUntilIdle()
        assertTrue(SpatialSwarmTarget.forSession(asst).cacheKey in controller.state.value.swarmBoard.unsupportedTargets)

        api.queuedResponses += SwarmBoardReadResult.Loaded(SwarmBoardResponse(present = false))
        controller.simulateSwarmHubReconnectedForTest()
        advanceUntilIdle()
        assertEquals(1L, controller.state.value.swarmBoard.reconnectEpoch)
        assertTrue(controller.state.value.swarmBoard.unsupportedTargets.isEmpty())
        assertEquals(2, api.calls.size)

        // Within cooldown window -> live activity does NOT immediately spam probes, and schedules 1 trailing probe.
        nowMs += 5_000L
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))
        controller.simulateSwarmLiveActivityForTest()
        runCurrent()
        assertEquals("Activity inside cooldown must not dispatch immediately", 2, api.calls.size)
        // Multiple rapid events inside cooldown coalesce into ONE trailing probe.
        controller.simulateSwarmLiveActivityForTest()
        runCurrent()
        assertEquals("Coalesced cooldown activity must still wait", 2, api.calls.size)

        // Once the remaining cooldown elapses -> trailing probe fires once and discovers newly created swarm!
        nowMs += 10_000L
        advanceTimeBy(10_050L)
        runCurrent()
        assertEquals(3, api.calls.size)
        assertNotNull("Mid-conversation swarm discovered via trailing cooldown reprobe", controller.state.value.swarmBoard.summaryFor(asst))
    }

    @Test
    fun onePinchWorkerJumpValidatesMembershipBlocksCoordinatorSelfJumpAndGuardsHubGen() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)

        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false, coordinatorSessionId = "conv-1"))
        controller.openSwarmBoard(asst)
        runCurrent()

        val sb = controller.state.value.swarmBoard
        val board = sb.board!!
        val coordinator = board.members.first { it.isCoordinator }
        val workerA = board.members.first { it.name == "worker-a" }
        val workerB = board.members.first { it.name == "worker-b" }
        val foreignMember = SwarmMember(name = "ghost", role = "worker", state = "working", machineId = "mac-1", sessionId = "ghost-1")

        // P2-10: Coordinator self-jump MUST NOT be openable or enter Agent Inspector!
        assertNull(SpatialSwarmBoardModel.canOpenMemberSession(coordinator, board, asst.key))
        assertFalse(controller.openSwarmMemberSession(coordinator, expectedOpenGeneration = sb.openGeneration))

        // Worker without sessionId, foreign member, or stale openGeneration MUST be rejected!
        assertFalse(controller.openSwarmMemberSession(workerB, expectedOpenGeneration = sb.openGeneration))
        assertFalse(controller.openSwarmMemberSession(foreignMember, expectedOpenGeneration = sb.openGeneration))
        assertFalse(controller.openSwarmMemberSession(workerA, expectedOpenGeneration = sb.openGeneration - 1L))

        // Valid worker jumps cleanly into AgentInspector, closes Swarm Board, and creates stub.
        assertTrue(controller.openSwarmMemberSession(workerA, expectedOpenGeneration = sb.openGeneration))
        assertNull(controller.state.value.swarmBoard.openTarget)
        assertEquals(PrimaryDestination.Agents, controller.state.value.primaryDestination)
        val mode = controller.state.value.subwindowMode as? SubwindowMode.AgentInspector
        assertNotNull(mode)
        assertEquals(SessionKey("mac-1", "worker-sess-a"), mode!!.sessionKey)
        assertTrue(controller.state.value.sessions.any { it.key == SessionKey("mac-1", "worker-sess-a") })

        // P1-3: Hub replacement between capture and atomic worker open MUST reject stale hubGen and insert ZERO stubs!
        val staleHubGen = controller.currentHubGenForTest()
        controller.teardownActiveHubForTest()
        controller.seedTestStateForTest(controller.state.value.copy(sessions = emptyList()))
        val staleWorkerKey = SessionKey("mac-1", "stale-worker-from-hub1")
        assertFalse(controller.openWorkerSessionWithGenForTest(staleWorkerKey, "stale-worker", expectedHubGen = staleHubGen))
        assertFalse(
            "Stale hubGen worker jump must NEVER insert a stub into a replacement hub",
            controller.state.value.sessions.any { it.key == staleWorkerKey },
        )
        assertFalse(controller.openSwarmMemberSession(workerA, expectedOpenGeneration = sb.openGeneration))
    }

    @Test
    fun modelFiltersMergeBoundsAndDetachedSliceIsolationWorkCleanly() {
        // Bounded merge keeps newest 500 strictly ascending & deduplicates collisions.
        val bulk = (1L..550L).map { SwarmMessage(seq = it, agent = "w1", text = "m-$it") }
        val merged = SpatialSwarmBoardModel.mergeMessages(
            existing = bulk,
            incoming = listOf(SwarmMessage(seq = 550L, agent = "w1", text = "updated-550")),
        )
        assertEquals(SpatialSwarmBoardModel.MAX_CACHED_MESSAGES, merged.size)
        assertEquals(51L, merged.first().seq)
        assertEquals("updated-550", merged.last().text)

        // Member + Thread + Only-New filters compose accurately.
        val board = sampleBoard(
            messages = listOf(
                SwarmMessage(seq = 1L, agent = "coordinator", text = "plan"),
                SwarmMessage(seq = 2L, agent = "worker-a", text = "old-ui"),
                SwarmMessage(seq = 3L, agent = "worker-a", text = "new-ui"),
                SwarmMessage(seq = 4L, agent = "worker-b", text = "new-qa"),
            ),
        )
        val uiThread = board.plan!!.threads.first()
        val onlyNewUi = SpatialSwarmBoardModel.filterMessages(
            messages = board.messages,
            selectedMember = null,
            selectedThread = uiThread,
            onlyNew = true,
            baselineSeq = 2L,
            baselineInitialized = true,
        )
        assertEquals(listOf(3L), onlyNewUi.map { it.seq })

        // Detached window slice isolates Swarm Board state per target session.
        val s1 = Session(machineId = "mac-1", sessionId = "s-1", title = "S1", status = "working")
        val s2 = Session(machineId = "mac-1", sessionId = "s-2", title = "S2", status = "working")
        val t1 = SpatialSwarmTarget.forSession(s1)
        val t2 = SpatialSwarmTarget.forSession(s2)
        val baseUi = SpatialAppController().state.value.copy(
            sessions = listOf(s1, s2),
            swarmBoard = persona.spacepro.state.SpatialSwarmBoardState(
                summariesByTarget = mapOf(
                    t1.cacheKey to board.toSummary(),
                    t2.cacheKey to board.toSummary().copy(title = "Other"),
                ),
                openTarget = t1,
                board = board,
            ),
        )
        val slice1 = baseUi.toDetachedAgentWindowSlice(s1.key)
        val slice2 = baseUi.toDetachedAgentWindowSlice(s2.key)
        assertEquals(t1, slice1.swarmBoard.openTarget)
        assertNull("Sibling detached window must not inherit another session's open board", slice2.swarmBoard.openTarget)
        assertEquals("Other", slice2.swarmBoard.summaryFor(s2)?.title)
    }

    @Test
    fun demoModeProvidesDeterministicSwarmBoundedRefreshAndBackNavigation() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = CoroutineScope(dispatcher))
        val asst = Session(machineId = "mac-demo", sessionId = "asst-demo", title = "Assistant", status = "idle", assistant = true)
        val worker = Session(machineId = "mac-demo", sessionId = "agent-demo-1", title = "Claude", status = "working", agent = "claude")
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Demo,
                sessions = listOf(asst, worker),
                selectedAssistantSessionKey = asst.key,
            ),
        )

        controller.openSwarmBoard(asst)
        assertEquals(SpatialSwarmReadStatus.Loaded, controller.state.value.swarmBoard.readStatus)
        val board = controller.state.value.swarmBoard.board!!
        assertEquals(4, board.members.size)
        assertEquals(4, controller.state.value.swarmBoard.messages.size)

        // P2-14: Repeated Demo refreshes stay bounded at MAX_CACHED_MESSAGES in BOTH `messages` and `board.messages`!
        repeat(SpatialSwarmBoardModel.MAX_CACHED_MESSAGES + 10) {
            controller.refreshSwarmBoard()
        }
        assertEquals(SpatialSwarmBoardModel.MAX_CACHED_MESSAGES, controller.state.value.swarmBoard.messages.size)
        assertEquals(SpatialSwarmBoardModel.MAX_CACHED_MESSAGES, controller.state.value.swarmBoard.board!!.messages.size)

        // Back navigation closes Swarm Board first before touching subwindows.
        assertTrue(controller.handleBackNavigation())
        assertNull(controller.state.value.swarmBoard.openTarget)
    }

    @Test
    fun round2CrossHubProbeReadOnlyStubDrainRetryBackIsolationReconnectAndErrorSanitizationWork() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val agentA = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY 1", status = "working", agent = "agy")
        val hiddenAgent = Session(machineId = "mac-1", sessionId = "agy-hidden", title = "Hidden", status = "working", agent = "agy")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asst, agentA, hiddenAgent),
            selectedAssistantKey = asst.key,
        )

        // 1. P1-1: Cross-hub summary probe pinned to stale hubGen MUST be rejected without dispatching to replacement hub!
        val hub1Gen = controller.currentHubGenForTest()
        controller.teardownActiveHubForTest()
        val callsBeforeStaleProbe = api.calls.size
        controller.probeSwarmSummaryWithGenForTest(asst, force = true, expectedHubGen = hub1Gen)
        advanceUntilIdle()
        assertEquals("Stale-hub summary probe MUST NOT hit replacement hub", callsBeforeStaleProbe, api.calls.size)

        // 2. P1-2: Unlisted worker jump stub MUST be strictly read-only (canRead=true, canSend/canDelete/canArchive/canClose/canRename/canFork=false)!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Live("https://mac.local", "hub-2", persona.core.contracts.api.ConnectionState.Online),
                sessions = listOf(asst, agentA, hiddenAgent),
                selectedAssistantSessionKey = asst.key,
            ),
        )
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(asst)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }
        assertTrue(controller.openSwarmMemberSession(workerA, expectedOpenGeneration = controller.state.value.swarmBoard.openGeneration))
        val stub = controller.state.value.sessions.first { it.key == SessionKey("mac-1", "worker-sess-a") }
        assertTrue("Worker stub must be readable", stub.canRead)
        assertFalse("Worker stub must NOT allow sending messages", stub.canSend)
        assertFalse("Worker stub must NOT allow deletion", stub.canDelete)
        assertFalse("Worker stub lifecycle canDelete must be false", SpatialAgentLifecycleModel.canDelete(stub))
        assertFalse("Worker stub lifecycle canArchive must be false", SpatialAgentLifecycleModel.canArchive(stub, archivesSupported = true))
        assertFalse("Worker stub lifecycle canClose must be false", SpatialAgentLifecycleModel.canClose(stub))
        assertFalse("Worker stub lifecycle canRename must be false", SpatialAgentLifecycleModel.canRename(stub))
        assertFalse("Worker stub lifecycle canFork must be false", SpatialAgentLifecycleModel.canFork(stub))

        // 3. P2-1: Transient failure while draining an ended board retries with preserved cursor AND manual refresh resumes draining!
        controller.openAgentInSubwindow(agentA.key, SubwindowTab.Chat)
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = true,
                latestSeq = 8L,
                messages = listOf(SwarmMessage(seq = 7L, agent = "coordinator", text = "m7"), SwarmMessage(seq = 8L, agent = "worker-a", text = "m8")),
            ),
        )
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = false,
                latestSeq = 12L,
                hasMore = true,
                messages = listOf(SwarmMessage(seq = 9L, agent = "worker-a", text = "m9"), SwarmMessage(seq = 10L, agent = "worker-a", text = "m10")),
            ),
        )
        api.queuedResponses += SwarmBoardReadResult.Failed("ConnectionRefused")
        api.queuedResponses += SwarmBoardReadResult.Failed("Timeout")
        api.queuedResponses += SwarmBoardReadResult.Failed("NoNetwork")
        controller.openSwarmBoard(agentA)
        runCurrent()
        advanceTimeBy(1_050L); runCurrent() // gets [9, 10], active=false, hasMore=true
        advanceTimeBy(150L); runCurrent() // drain attempt 1 fails -> schedules retry even though active=false!
        assertNotNull(controller.state.value.swarmBoard.inlineError)
        assertNull("HubError enum name must sanitize to localized fallback (null)", controller.state.value.swarmBoard.inlineError?.detail)
        advanceTimeBy(2_100L); runCurrent() // drain retry 2 fails
        advanceTimeBy(2_100L); runCurrent() // drain retry 3 fails -> stops
        // Manual retry MUST resume from sinceSeq=10 and preserve [7,8,9,10] while fetching [11,12]!
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(
                active = false,
                latestSeq = 12L,
                hasMore = false,
                messages = listOf(SwarmMessage(seq = 11L, agent = "worker-b", text = "m11"), SwarmMessage(seq = 12L, agent = "coordinator", text = "m12")),
            ),
        )
        controller.refreshSwarmBoard()
        runCurrent()
        assertEquals("Manual drain retry MUST resume from delivered cursor 10", 10L, api.calls.last().sinceSeq)
        assertEquals(listOf(7L, 8L, 9L, 10L, 11L, 12L), controller.state.value.swarmBoard.messages.map { it.seq })

        // 4. P2-3: Sequence restart to latestSeq = 0 (same swarmId) on manual refresh MUST clear old history & filters!
        controller.selectSwarmMemberFilter("worker-a")
        controller.toggleSwarmOnlyNew()
        api.queuedResponses += SwarmBoardReadResult.Loaded(
            sampleBoard(swarmId = "sw-1", active = true, latestSeq = 0L, messages = emptyList()),
        )
        controller.refreshSwarmBoard()
        runCurrent()
        assertTrue("Restarted empty board must clear old messages", controller.state.value.swarmBoard.messages.isEmpty())
        assertEquals(0L, controller.state.value.swarmBoard.baselineSeq)
        assertTrue(controller.state.value.swarmBoard.baselineInitialized)
        assertNull("Restarted board must clear stale member filter", controller.state.value.swarmBoard.selectedMember)
        assertFalse("Restarted board must clear stale onlyNew filter", controller.state.value.swarmBoard.onlyNew)

        // 5. P2-6: Forbidden on previously loaded board clears stale board, messages, summary, and invalidates openGeneration!
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, latestSeq = 2L))
        controller.openSwarmBoard(agentA)
        runCurrent()
        val preForbiddenGen = controller.state.value.swarmBoard.openGeneration
        val preForbiddenWorker = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }
        api.queuedResponses += SwarmBoardReadResult.Forbidden("Access revoked")
        advanceTimeBy(1_050L); runCurrent()
        assertTrue(controller.state.value.swarmBoard.readStatus is SpatialSwarmReadStatus.Forbidden)
        assertNull("Forbidden must clear stale board header", controller.state.value.swarmBoard.board)
        assertTrue("Forbidden must clear stale messages", controller.state.value.swarmBoard.messages.isEmpty())
        assertTrue("Forbidden must advance openGeneration", controller.state.value.swarmBoard.openGeneration > preForbiddenGen)
        assertFalse(
            "Stale worker callback from before Forbidden must be rejected",
            controller.openSwarmMemberSession(preForbiddenWorker, expectedOpenGeneration = preForbiddenGen),
        )

        // 6. P2-4 & P2-5: Reconnect fences hidden in-flight probes AND recovers an open Unsupported/stopped board!
        val hiddenGate = CompletableDeferred<Unit>()
        api.summaryGate = hiddenGate
        api.queuedSummaryResponses += SwarmBoardReadResult.Unsupported
        controller.probeSwarmSummary(hiddenAgent)
        runCurrent()

        api.summaryGate = null
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false, latestSeq = 2L))
        controller.simulateSwarmHubReconnectedForTest()
        runCurrent()
        hiddenGate.complete(Unit)
        runCurrent()
        assertEquals(SpatialSwarmReadStatus.Loaded, controller.state.value.swarmBoard.readStatus)
        assertFalse(
            "Stale pre-reconnect hidden probe must NOT repopulate unsupportedTargets",
            SpatialSwarmTarget.forSession(hiddenAgent).cacheKey in controller.state.value.swarmBoard.unsupportedTargets,
        )

        // 7. P2-2: Main-window Back / Escape dismisses Settings instead of closing an unrelated Detached board!
        controller.closeSwarmBoard()
        controller.closeSubwindow()
        controller.attachDetachedAgentWindow(agentA.key)
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(agentA)
        runCurrent()
        controller.openSettings(SettingsSection.Connection)
        assertTrue(controller.state.value.settingsOpen)
        assertTrue(controller.handleBackNavigation())
        assertFalse("Main Back must close Settings first", controller.state.value.settingsOpen)
        assertEquals(
            "Main Back must NOT close an unrelated detached window's open Swarm Board",
            agentA.key,
            controller.state.value.swarmBoard.openTarget?.sessionKey,
        )
        controller.detachAgentWindow(agentA.key)

        // 8. P2-8: Every HubError enum name and untrusted server/transport text fails closed to localized fallback (null)!
        for (err in HubError.entries) {
            assertNull("HubError.${err.name} must sanitize to localized fallback", SpatialSwarmBoardModel.sanitizeErrorDetail(err.name))
        }
        assertNull(
            "Untrusted server error detail must fail closed to localized fallback",
            SpatialSwarmBoardModel.sanitizeErrorDetail("Hub token expired"),
        )
    }

    @Test
    fun round3CrossHubUiFencingStarredStubUpgradeWriteBlockingFilterResetAndCompoundSanitizationWork() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val agentA = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY 1", status = "working", agent = "agy")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asst, agentA),
            selectedAssistantKey = asst.key,
        )

        // 1. P1-1: UI callbacks pinned to hubGeneration from Hub 1 MUST be rejected after hub teardown/replacement!
        val hub1Gen = controller.state.value.swarmBoard.hubGeneration
        controller.teardownActiveHubForTest()
        val hub2Gen = controller.state.value.swarmBoard.hubGeneration
        assertTrue("Teardown must advance swarmBoard.hubGeneration", hub2Gen > hub1Gen)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Live("https://mac.local", "hub-2", persona.core.contracts.api.ConnectionState.Online),
                sessions = listOf(asst, agentA),
                selectedAssistantSessionKey = asst.key,
            ),
        )
        // Detached slice preserves hubGeneration and reconnectEpoch!
        val detachedSlice = controller.state.value.toDetachedAgentWindowSlice(agentA.key)
        assertEquals(hub2Gen, detachedSlice.swarmBoard.hubGeneration)

        val callsBeforeStaleUi = api.calls.size
        controller.probeSwarmSummary(asst, expectedHubGen = hub1Gen)
        controller.openSwarmBoard(asst, expectedHubGen = hub1Gen)
        advanceUntilIdle()
        assertEquals("Stale UI callbacks from Hub 1 must NEVER dispatch on Hub 2", callsBeforeStaleUi, api.calls.size)
        assertNull(controller.state.value.swarmBoard.openTarget)

        // 2. P1-2 & P1-3: Pre-existing Starred placeholder upgraded to strict read-only worker stub,
        // and ALL write paths (submitMessage, sendQuickPrompt, sendTerminalKeys, resolveInteraction) are blocked!
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        controller.ensureStarredStubForTest(workerKey, "Old Starred Stub")
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(asst, expectedHubGen = hub2Gen)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }
        assertTrue(controller.openSwarmMemberSession(workerA, expectedOpenGeneration = controller.state.value.swarmBoard.openGeneration))
        val upgradedStub = controller.state.value.sessions.first { it.key == workerKey }
        assertTrue("Pre-existing Starred placeholder must be upgraded to read-only swarm stub", SpatialSwarmBoardModel.isReadOnlySwarmStub(upgradedStub))
        assertFalse("Upgraded stub must NOT allow sending", upgradedStub.canSend)
        assertFalse("Upgraded stub must NOT allow deleting", upgradedStub.canDelete)
        assertFalse("Upgraded stub lifecycle canArchive must be false", SpatialAgentLifecycleModel.canArchive(upgradedStub, archivesSupported = true))

        var messageSentCount = 0
        var terminalSubCount = 0
        var terminalInputCount = 0
        val terminalSent = mutableListOf<String>()
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-2", "scope-2"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest): persona.core.contracts.api.MessageTransportResult {
                    messageSentCount += 1
                    return persona.core.contracts.api.MessageTransportResult.Accepted
                }
            },
            composer = null,
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean {
                    terminalSubCount += 1
                    return true
                }
                override fun unsubscribe(key: SessionKey) = Unit
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean {
                    terminalInputCount += 1
                    return true
                }
                override suspend fun screen(key: SessionKey) = persona.core.contracts.api.TerminalScreen("")
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) { terminalSent += text }
            },
            sessions = controller.state.value.sessions,
        )
        assertEquals(
            SpatialAppController.SubmitResult.NothingToSend,
            controller.submitMessage(workerKey, "do not send", withComposer = false),
        )
        controller.sendQuickPrompt(workerKey, "quick prompt blocked")
        controller.sendTerminalKeys(workerKey, listOf("enter"), "echo blocked")
        controller.switchSubwindowTab(SubwindowTab.Terminal)
        controller.setTerminalViewport(
            workerKey,
            persona.spacepro.state.TerminalPanelRole.Inspector,
            persona.core.contracts.api.TerminalSize(cols = 100, rows = 30),
        )
        advanceUntilIdle()
        assertEquals("Read-only worker stub must block message & quick-prompt writes", 0, messageSentCount)
        assertTrue("Read-only worker stub must block terminal key writes", terminalSent.isEmpty())
        assertEquals("Read-only worker stub must NOT subscribe to terminal control", 0, terminalSubCount)
        assertEquals("Read-only worker stub must NOT send terminal resize input", 0, terminalInputCount)

        // 3. P2-4: Forbidden/Unsupported clears stale member, thread, onlyNew, and goalExpanded filters!
        controller.openAgentInSubwindow(agentA.key, SubwindowTab.Chat)
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, latestSeq = 2L))
        controller.openSwarmBoard(agentA, expectedHubGen = controller.currentHubGenForTest())
        runCurrent()
        controller.selectSwarmMemberFilter("worker-a")
        controller.selectSwarmThreadFilter("t-ui")
        controller.toggleSwarmOnlyNew()
        controller.toggleSwarmGoalExpanded()
        api.queuedResponses += SwarmBoardReadResult.Forbidden("Denied")
        advanceTimeBy(1_050L); runCurrent()
        assertNull("Forbidden must clear selectedMember", controller.state.value.swarmBoard.selectedMember)
        assertNull("Forbidden must clear selectedThreadKey", controller.state.value.swarmBoard.selectedThreadKey)
        assertFalse("Forbidden must clear onlyNew", controller.state.value.swarmBoard.onlyNew)
        assertFalse("Forbidden must clear goalExpanded", controller.state.value.swarmBoard.goalExpanded)

        // 4. P2-5: Compound Hub identifiers fail closed to localized fallback (null) — ZERO 'hub' copy can escape!
        for (raw in listOf("HubConnection failed", "HubFailure", "hub_unreachable", "HubSocketReset", "503 hub restarting")) {
            assertNull("Compound Hub error '$raw' must fail closed to null", SpatialSwarmBoardModel.sanitizeErrorDetail(raw))
        }

        // 5. Round 4: exitDemo() / SpatialUiState resets preserve runtime hubGeneration, AND read-only worker stubs
        // block terminal preview/resize, independent reviews, and actionable interactions across all windows!
        controller.exitDemo()
        assertEquals(
            "exitDemo() SpatialUiState reset MUST carry current lifecycleGen into swarmBoard.hubGeneration",
            controller.currentHubGenForTest(),
            controller.state.value.swarmBoard.hubGeneration,
        )
        val stubInteraction = persona.core.contracts.Interaction(
            id = "int-stub-1",
            machineId = workerKey.machineId,
            sessionId = workerKey.sessionId,
            sessionTitle = "Approve bash",
            kind = "permission",
        )
        val stateWithStubAndInteraction = controller.state.value.copy(
            hubFeatures = setOf(persona.core.contracts.SESSION_REVIEW_FEATURE),
            sessions = listOf(upgradedStub),
            pendingInteractions = listOf(stubInteraction),
        )
        assertFalse(
            "AgentToolbar.canReview must be false for read-only worker stub",
            persona.spacepro.ui.AgentToolbar.Inspector.canReview(stateWithStubAndInteraction, upgradedStub),
        )
        assertTrue(
            "actionableInteractions must exclude read-only worker stub interactions across Main, Detached, and NeedsYou",
            stateWithStubAndInteraction.actionableInteractions.isEmpty(),
        )
        assertTrue(
            "DetachedAgentWindowSlice must expose zero actionable interactions for read-only worker stub",
            stateWithStubAndInteraction.toDetachedAgentWindowSlice(workerKey).pendingForSession.isEmpty(),
        )
    }

    @Test
    fun round5TeardownClearQueuedTerminalStubConversionReconnectFenceJsonFailClosedAndHiddenBoardGuardWork() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val oldHubSession = Session(machineId = "mac-old", sessionId = "conv-old", title = "Old Hub", status = "idle", assistant = true)
        val newHubSession = Session(machineId = "mac-1", sessionId = "conv-new", title = "New Hub", status = "idle", assistant = true)
        val agentA = Session(machineId = "mac-1", sessionId = "agy-1", title = "AGY 1", status = "working", agent = "agy")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(oldHubSession),
            selectedAssistantKey = oldHubSession.key,
        )

        // 1. P1-1: Teardown atomically clears session-bearing state alongside lifecycleGen advancement,
        // and a stale probe/open using an old-hub session with the NEW generation is rejected!
        controller.teardownActiveHubForTest()
        val postTeardownSnapshot = controller.state.value
        assertTrue("Teardown must atomically clear sessions", postTeardownSnapshot.sessions.isEmpty())
        assertNull("Teardown must atomically clear selectedAssistantSessionKey", postTeardownSnapshot.selectedAssistantSessionKey)
        val newHubGen = postTeardownSnapshot.swarmBoard.hubGeneration
        controller.seedTestStateForTest(
            postTeardownSnapshot.copy(
                workspaceMode = WorkspaceMode.Live("https://mac-new.local", "hub-new", persona.core.contracts.api.ConnectionState.Online),
                sessions = listOf(newHubSession, agentA),
                selectedAssistantSessionKey = newHubSession.key,
            ),
        )
        val callsBeforeOldProbe = api.calls.size
        controller.probeSwarmSummary(oldHubSession, force = true, expectedHubGen = newHubGen)
        controller.openSwarmBoard(oldHubSession, expectedHubGen = newHubGen)
        advanceUntilIdle()
        assertEquals("Old-hub session stamped with new generation must NEVER dispatch to replacement API", callsBeforeOldProbe, api.calls.size)

        // 2. P1-2: Queued terminal writes, active terminal subscription, in-flight preview, and late frames are
        // revoked when an existing Starred placeholder converts into a read-only swarm_stub!
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        controller.ensureStarredStubForTest(workerKey, "Pre-existing Starred")
        val sentKeys = mutableListOf<String>()
        val unsubscribedKeys = mutableListOf<SessionKey>()
        val screenGate = CompletableDeferred<Unit>()
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-new", "scope-new"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean = true
                override fun unsubscribe(key: SessionKey) { unsubscribedKeys += key }
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean = true
                override suspend fun screen(key: SessionKey): persona.core.contracts.api.TerminalScreen {
                    screenGate.await()
                    return persona.core.contracts.api.TerminalScreen("stale preview output")
                }
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) { sentKeys += text }
            },
            sessions = controller.state.value.sessions,
        )
        // Open Swarm Board first, attach placeholder in Detached window so terminal preview + tracking start,
        // then queue a key write and IMMEDIATELY convert to swarm_stub BEFORE the key queue drains!
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(newHubSession, expectedHubGen = newHubGen)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

        controller.attachDetachedAgentWindow(workerKey)
        controller.sendTerminalKeys(workerKey, listOf("enter"), "rm -rf /should-never-send")
        assertTrue("Placeholder must be terminal-tracked before conversion", workerKey in controller.activeTerminalSessionsSnapshot())
        assertTrue(controller.openSwarmMemberSession(workerA))
        screenGate.complete(Unit)
        advanceUntilIdle()
        assertTrue("Queued terminal write MUST be dropped after conversion to swarm_stub", sentKeys.isEmpty())
        assertTrue("Conversion to swarm_stub MUST unsubscribe tracked terminal", workerKey in unsubscribedKeys)
        assertFalse("Conversion to swarm_stub MUST untrack terminal session", workerKey in controller.activeTerminalSessionsSnapshot())
        assertNull("Late preview result for swarm_stub MUST be rejected", controller.state.value.terminalSnapshots[workerKey])
        controller.applyTerminalEvent(
            persona.core.contracts.TerminalEvent(
                machineId = workerKey.machineId,
                sessionId = workerKey.sessionId,
                data = java.util.Base64.getEncoder().encodeToString("late frame".toByteArray()),
                cols = 80,
                rows = 24,
                full = true,
            ),
        )
        assertNull("Late terminal frame for swarm_stub MUST be ignored", controller.state.value.terminalSnapshots[workerKey])
        controller.detachAgentWindow(workerKey)

        // 3. P2-1: Reconnect fences an IN-FLIGHT suspended board request so its stale Unsupported response cannot win!
        controller.closeSubwindow()
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        val inFlightGate = CompletableDeferred<Unit>()
        api.nextGate = inFlightGate
        api.queuedResponses += SwarmBoardReadResult.Unsupported
        controller.openSwarmBoard(newHubSession, expectedHubGen = newHubGen)
        runCurrent()

        // Reconnect while the first request is still suspended, then release the stale Unsupported response!
        api.nextGate = null
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false, latestSeq = 3L))
        controller.simulateSwarmHubReconnectedForTest()
        runCurrent()
        inFlightGate.complete(Unit)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals(
            "In-flight pre-reconnect Unsupported response MUST be fenced by reconnect replacement loop",
            SpatialSwarmReadStatus.Loaded,
            controller.state.value.swarmBoard.readStatus,
        )
        assertEquals(3L, controller.state.value.swarmBoard.latestSeq)

        // 4. P2-2: Real JsonCodec malformed payload diagnostic fails closed to null (zero raw payload leakage)!
        val jsonErr = runCatching {
            persona.core.contracts.JsonCodec.decodeFromString(
                SwarmBoardResponse.serializer(),
                """{"present":true,"messages":[{"text":"secret board message""",
            )
        }.exceptionOrNull()
        assertNotNull(jsonErr)
        assertNull(
            "Malformed JSON decoding diagnostic containing raw payload MUST fail closed to null",
            SpatialSwarmBoardModel.sanitizeErrorDetail(jsonErr!!.message),
        )

        // 5. P2-3: Hidden boards CANNOT start polling (e.g. delayed callback after opening Settings),
        // AND disposing Main Cockpit stops Main-only polling while preserving Detached window boards!
        controller.closeSwarmBoard()
        controller.openSettings(SettingsSection.Connection)
        val callsBeforeHiddenOpen = api.calls.size
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, latestSeq = 5L))
        controller.openSwarmBoard(newHubSession, expectedHubGen = newHubGen)
        advanceTimeBy(5_000L); runCurrent()
        assertEquals("Delayed openSwarmBoard while Settings covers Main must dispatch 0 API calls", callsBeforeHiddenOpen, api.calls.size)
        assertNull("Hidden openSwarmBoard must keep openTarget null", controller.state.value.swarmBoard.openTarget)

        // Close Settings, open active board in Main Cockpit, then dispose Main Cockpit -> polling stops immediately!
        controller.closeSettings()
        api.queuedResponses.clear()
        api.defaultResult = SwarmBoardReadResult.Loaded(sampleBoard(active = true, latestSeq = 5L))
        controller.openSwarmBoard(newHubSession, expectedHubGen = newHubGen)
        runCurrent()
        assertNotNull(controller.state.value.swarmBoard.openTarget)
        controller.setMainCockpitSwarmVisible(false)
        assertNull("Disposing Main Cockpit must immediately close Main-only board", controller.state.value.swarmBoard.openTarget)
        val callsAfterDispose = api.calls.size
        advanceTimeBy(10_000L); runCurrent()
        assertEquals("Disposed Main Cockpit board must NOT keep polling", callsAfterDispose, api.calls.size)

        // While Main Cockpit is disposed, a Detached Agent Window board STILL opens and polls normally!
        controller.attachDetachedAgentWindow(agentA.key)
        controller.openSwarmBoard(agentA, expectedHubGen = newHubGen)
        runCurrent()
        assertEquals(agentA.key, controller.state.value.swarmBoard.openTarget?.sessionKey)
        controller.detachAgentWindow(agentA.key)
        assertNull("Detaching last Detached window must close board and stop polling", controller.state.value.swarmBoard.openTarget)
        controller.setMainCockpitSwarmVisible(true)
    }

    @Test
    fun round6QueuedOperationsAcrossStubConversionAndRestorationNeedsYouCountAndCooldownTrailingProbeWork() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asst),
            selectedAssistantKey = asst.key,
        )
        controller.ensureStarredStubForTest(workerKey, "Pre-existing Starred")

        val sentMessages = mutableListOf<String>()
        val sentKeys = mutableListOf<String>()
        val screenCalls = mutableListOf<SessionKey>()
        val resolvedIds = mutableListOf<String>()
        val reviewStarts = mutableListOf<SessionKey>()
        val stubInteraction = persona.core.contracts.Interaction(
            id = "int-queued-1",
            machineId = workerKey.machineId,
            sessionId = workerKey.sessionId,
            sessionTitle = "Approve tool",
            kind = "permission",
        )
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-1", "scope-1"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest): persona.core.contracts.api.MessageTransportResult {
                    sentMessages += request.text
                    return persona.core.contracts.api.MessageTransportResult.Accepted
                }
            },
            composer = null,
            chatTransport = object : persona.core.contracts.api.ChatTransport {
                override suspend fun machines(): List<persona.core.contracts.Machine> = emptyList()
                override suspend fun sessions(): List<Session> = emptyList()
                override suspend fun interactions(): List<persona.core.contracts.Interaction> = emptyList()
                override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                    persona.core.contracts.ItemsResponse()
                override suspend fun fullItem(session: SessionKey, itemId: String) =
                    persona.core.contracts.Item(itemId, 1)
                override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
                override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
                override suspend fun resolveOccurrence(
                    interaction: persona.core.contracts.Interaction,
                    resolution: persona.core.contracts.Resolution,
                    handoffCard: Boolean,
                ): persona.core.contracts.api.ResolveOutcome {
                    resolvedIds += interaction.id
                    return persona.core.contracts.api.ResolveOutcome()
                }
            },
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean = true
                override fun unsubscribe(key: SessionKey) = Unit
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean = true
                override suspend fun screen(key: SessionKey): persona.core.contracts.api.TerminalScreen {
                    screenCalls += key
                    return persona.core.contracts.api.TerminalScreen("should never run")
                }
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) { sentKeys += text }
            },
            sessions = controller.state.value.sessions,
        )
        controller.reviewApiOverride = object : persona.core.contracts.api.ReviewApi {
            override suspend fun getSessionReviewState(machine: String, session: String) =
                persona.core.contracts.SessionReviewStateResponse()
            override suspend fun startSessionReview(machine: String, session: String, request: persona.core.contracts.SessionReviewRequest): persona.core.contracts.SessionReviewStartResponse {
                reviewStarts += SessionKey(machine, session)
                return persona.core.contracts.SessionReviewStartResponse(running = true)
            }
            override suspend fun getSecondOpinionStatus(manager: String?) =
                persona.core.contracts.SecondOpinionStatus()
            override suspend fun requestSecondOpinion(request: persona.core.contracts.SecondOpinionRequest, manager: String?) =
                throw UnsupportedOperationException()
        }
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingInteractions = listOf(stubInteraction),
            ),
        )

        // Open Swarm Board so we can convert workerKey immediately after queueing operations.
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(asst)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

        // Queue send, resolveInteraction, startSessionReview, terminal preview, and terminal keys BEFORE conversion!
        controller.attachDetachedAgentWindow(workerKey)
        assertEquals(SpatialAppController.SubmitResult.Sent, controller.submitMessage(workerKey, "queued msg", withComposer = false))
        controller.startSessionReview(workerKey)
        controller.resolveInteraction(stubInteraction, persona.core.domain.answer.AnswerAction.Allow)
        controller.sendTerminalKeys(workerKey, listOf("enter"), "queued-key")

        // Convert to swarm_stub AND even restore an authoritative row BEFORE the queued coroutines run!
        assertTrue(controller.openSwarmMemberSession(workerA))
        assertEquals(
            "needsYouCount must match actionableInteractions.size (0) for read-only stub",
            0,
            controller.state.value.needsYouCount,
        )
        val restoredAuthoritative = Session(
            machineId = workerKey.machineId,
            sessionId = workerKey.sessionId,
            title = "Restored Worker",
            status = "working",
            agent = "agy",
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                sessions = controller.state.value.sessions.map { if (it.key == workerKey) restoredAuthoritative else it },
            ),
        )
        advanceUntilIdle()

        assertTrue("Queued message MUST be dropped after stub conversion + restoration", sentMessages.isEmpty())
        assertTrue("Queued optimistic message MUST be cleaned up", controller.state.value.optimisticMessages[workerKey].isNullOrEmpty())
        assertTrue("Queued review start MUST be dropped after stub conversion + restoration", reviewStarts.isEmpty())
        assertFalse("Queued review starting flag MUST be cleared", controller.state.value.sessionReviews[workerKey]?.starting == true)
        assertTrue("Queued approval resolution MUST be dropped after stub conversion + restoration", resolvedIds.isEmpty())
        assertTrue("Resolving interaction IDs MUST be cleaned up", controller.state.value.resolvingInteractionIds.isEmpty())
        assertTrue("Queued terminal preview screen() MUST be dropped after stub conversion", screenCalls.isEmpty())
        assertTrue("Queued terminal keys MUST be dropped even after authoritative restoration", sentKeys.isEmpty())
        controller.detachAgentWindow(workerKey)

        // P2: Activity during probe cooldown schedules ONE trailing probe that discovers a newly started swarm!
        controller.closeSubwindow()
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        api.calls.clear()
        api.queuedSummaryResponses.clear()
        api.queuedSummaryResponses += SwarmBoardReadResult.Loaded(SwarmBoardResponse(present = false))
        controller.probeSwarmSummary(asst)
        runCurrent()
        assertEquals(1, api.calls.size)
        assertNull(controller.state.value.swarmBoard.summaryFor(asst))

        // Live activity arrives 5s later (inside 15s cooldown) while a new swarm is now present on the server!
        api.queuedSummaryResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true))
        advanceTimeBy(5_000L)
        controller.simulateSwarmLiveActivityForTest()
        runCurrent()
        assertEquals("Suppressed during cooldown; trailing probe scheduled", 1, api.calls.size)

        advanceTimeBy(20_000L); runCurrent()
        assertEquals("Trailing probe must fire after cooldown expires", 2, api.calls.size)
        assertNotNull("Newly started swarm must be discovered by trailing probe", controller.state.value.swarmBoard.summaryFor(asst))
    }

    @Test
    fun round7DraftRestorationSlowProbeNonStarvationAndDetachedTerminalRecoveryWork() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "conv-1", title = "Assistant", status = "idle", assistant = true)
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asst),
            selectedAssistantKey = asst.key,
        )
        controller.ensureStarredStubForTest(workerKey, "Pre-existing Starred")

        val sentMessages = mutableListOf<String>()
        val screenCalls = mutableListOf<SessionKey>()
        val unsubscribed = mutableListOf<SessionKey>()
        val subscribed = mutableListOf<SessionKey>()
        val fakeEvents = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-1", "scope-1"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest): persona.core.contracts.api.MessageTransportResult {
                    sentMessages += request.text
                    return persona.core.contracts.api.MessageTransportResult.Accepted
                }
            },
            composer = null,
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = fakeEvents
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean {
                    subscribed += key
                    return true
                }
                override fun unsubscribe(key: SessionKey) { unsubscribed += key }
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean = true
                override suspend fun screen(key: SessionKey): persona.core.contracts.api.TerminalScreen {
                    screenCalls += key
                    return persona.core.contracts.api.TerminalScreen("recovered terminal")
                }
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) = Unit
            },
            sessions = controller.state.value.sessions,
        )

        // 1. P1: Same-hub composer send canceled by stub conversion MUST restore unsent draft text!
        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(asst)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }
        controller.updateDraft(workerKey, "important unsent draft")
        assertEquals(SpatialAppController.SubmitResult.Sent, controller.submitMessage(workerKey, "important unsent draft", withComposer = true))
        assertEquals("", controller.state.value.drafts[workerKey])
        controller.attachDetachedAgentWindow(workerKey)
        assertTrue(controller.openSwarmMemberSession(workerA))
        advanceUntilIdle()
        assertTrue("Canceled send must NOT dispatch to transport", sentMessages.isEmpty())
        assertEquals("Canceled composer send MUST restore unsent draft", "important unsent draft", controller.state.value.drafts[workerKey])
        assertTrue("Stub conversion must have unsubscribed terminal", workerKey in unsubscribed)
        assertFalse("Stub must NOT be terminal-tracked", workerKey in controller.activeTerminalSessionsSnapshot())

        // 2. P2-3: Authoritative snapshot promotion for a mounted Detached window recovers terminal tracking, preview & subscription!
        val authoritativeWorker = Session(
            machineId = workerKey.machineId,
            sessionId = workerKey.sessionId,
            title = "Authoritative Worker",
            status = "working",
            agent = "agy",
        )
        controller.reconcileLiveSnapshotForTest(sessions = listOf(asst, authoritativeWorker))
        advanceUntilIdle()
        assertTrue("Promoted mounted Detached stub MUST recover terminal tracking", workerKey in controller.activeTerminalSessionsSnapshot())
        assertTrue("Promoted mounted Detached stub MUST restart terminal preview", workerKey in screenCalls)
        assertTrue("Promoted mounted Detached stub MUST resubscribe live terminal", workerKey in subscribed)
        controller.detachAgentWindow(workerKey)

        // 3. P2-1 & P2-2: Slow 16s summary probe with recurring live activity every 5s is NEVER canceled/starved,
        // and its response is applied followed cleanly by ONE coalesced reprobe!
        controller.closeSubwindow()
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        api.calls.clear()
        api.queuedSummaryResponses.clear()
        controller.setSwarmProbeClockForTest(cooldownMs = 15_000L, clockMs = { testScheduler.currentTime })
        val slowGate1 = CompletableDeferred<Unit>()
        api.summaryGate = slowGate1
        api.queuedSummaryResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, swarmId = "slow-1"))
        controller.probeSwarmSummary(asst)
        runCurrent()
        assertEquals(1, api.calls.size)

        // Recurring activity at 5s, 10s, 15s while request #1 is still in flight MUST NOT cancel request #1!
        advanceTimeBy(5_000L); controller.simulateSwarmLiveActivityForTest(); runCurrent()
        advanceTimeBy(5_000L); controller.simulateSwarmLiveActivityForTest(); runCurrent()
        advanceTimeBy(6_000L); controller.simulateSwarmLiveActivityForTest(); runCurrent()
        assertEquals("Slow in-flight probe must NEVER be canceled/starved by cooldown activity", 1, api.calls.size)

        // Complete slow request #1 -> its summary is applied AND the coalesced pending reprobe fires cleanly!
        api.summaryGate = null
        api.queuedSummaryResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = true, swarmId = "fresh-2"))
        slowGate1.complete(Unit)
        advanceUntilIdle()
        assertEquals("Pending reprobe fires once after slow probe completes", 2, api.calls.size)
        assertEquals("fresh-2", controller.state.value.swarmBoard.summaryFor(asst)?.swarmId)
    }

    @Test
    fun round8PromotionFencesHubSwitchPreservesRetryIdempotencyAndRejectsUnmountedDetachedResurrection() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "asst-1", title = "Assistant", status = "working", assistant = true)
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            api,
            sessions = listOf(asst),
            selectedAssistantKey = asst.key,
        )
        controller.ensureStarredStubForTest(workerKey, "Worker Placeholder")

        val dispatchedOpIds = mutableListOf<String>()
        var nextSendResult: persona.core.contracts.api.MessageTransportResult =
            persona.core.contracts.api.MessageTransportResult.NoReceipt
        val screenCalls = mutableListOf<SessionKey>()
        val subscribed = mutableListOf<SessionKey>()
        val fakeEvents = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-1", "scope-1"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest): persona.core.contracts.api.MessageTransportResult {
                    dispatchedOpIds += request.opId
                    return nextSendResult
                }
            },
            composer = null,
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = fakeEvents
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean {
                    subscribed += key
                    return true
                }
                override fun unsubscribe(key: SessionKey) = Unit
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean = true
                override suspend fun screen(key: SessionKey): persona.core.contracts.api.TerminalScreen {
                    screenCalls += key
                    return persona.core.contracts.api.TerminalScreen("screen")
                }
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) = Unit
            },
            sessions = controller.state.value.sessions,
        )

        // 1. P2: Stub cancellation after an earlier NoReceipt MUST preserve retry opId for identical retry after promotion!
        controller.updateDraft(workerKey, "retry me safely")
        assertEquals(SpatialAppController.SubmitResult.Sent, controller.submitMessage(workerKey, "retry me safely", withComposer = true))
        advanceUntilIdle()
        assertEquals(1, dispatchedOpIds.size)
        val initialOpId = dispatchedOpIds.single()
        assertEquals("NoReceipt must restore draft", "retry me safely", controller.state.value.drafts[workerKey])

        api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
        controller.openSwarmBoard(asst)
        runCurrent()
        val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

        // Queue identical retry, then convert session to read-only swarm_stub BEFORE retry coroutine dispatches!
        nextSendResult = persona.core.contracts.api.MessageTransportResult.Accepted
        assertEquals(SpatialAppController.SubmitResult.Sent, controller.submitMessage(workerKey, "retry me safely", withComposer = true))
        assertTrue(controller.openSwarmMemberSession(workerA))
        advanceUntilIdle()
        assertEquals("Stub-canceled retry must NOT dispatch", 1, dispatchedOpIds.size)
        assertEquals("Stub-canceled retry must restore draft", "retry me safely", controller.state.value.drafts[workerKey])

        // Promote to authoritative row and retry identical text -> MUST reuse exact initialOpId!
        val authoritativeWorker = Session(
            machineId = workerKey.machineId,
            sessionId = workerKey.sessionId,
            title = "Authoritative Worker",
            status = "working",
            agent = "agy",
        )
        controller.reconcileLiveSnapshotForTest(sessions = listOf(asst, authoritativeWorker))
        advanceUntilIdle()
        assertEquals(SpatialAppController.SubmitResult.Sent, controller.submitMessage(workerKey, "retry me safely", withComposer = true))
        advanceUntilIdle()
        assertEquals(2, dispatchedOpIds.size)
        assertEquals("Retry after stub-cancellation + promotion MUST preserve idempotency opId", initialOpId, dispatchedOpIds[1])

        // 2. P2: Detached-window closure leaves NO mounted consumer; promotion preview with requireMountedConsumer = true
        // MUST NOT resurrect tracking/preview even if poppedAgentWindowKey is stale!
        screenCalls.clear()
        subscribed.clear()
        controller.attachDetachedAgentWindow(workerKey)
        controller.seedTestStateForTest(controller.state.value.copy(poppedAgentWindowKey = workerKey))
        controller.detachAgentWindow(workerKey)
        assertNull("Closing last detached window must clear matching poppedAgentWindowKey", controller.state.value.poppedAgentWindowKey)
        // Even if poppedAgentWindowKey is still populated before unmount finishes, promotion recovery excludes it:
        controller.seedTestStateForTest(controller.state.value.copy(poppedAgentWindowKey = workerKey))
        val currentGen = controller.state.value.swarmBoard.hubGeneration
        controller.ensureTerminalPreviewForTest(workerKey, expectedHubGen = currentGen, requireMountedConsumer = true)
        advanceUntilIdle()
        assertFalse("Unmounted detached window MUST NOT be re-tracked on promotion", workerKey in controller.activeTerminalSessionsSnapshot())
        assertTrue("Unmounted detached window MUST NOT fetch /screen", screenCalls.isEmpty())
        assertTrue("Unmounted detached window MUST NOT subscribe terminal", subscribed.isEmpty())

        // 3. P1: Promotion callback stamped with previous hub generation MUST NOT subscribe on a replacement hub!
        val oldGen = controller.state.value.swarmBoard.hubGeneration
        controller.teardownActiveHubForTest()
        val replacementScreenCalls = mutableListOf<SessionKey>()
        val replacementSubscribed = mutableListOf<SessionKey>()
        controller.installLiveTransportsForTest(
            hubScope = persona.core.contracts.HubScope("hub-2", "scope-2"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = kotlinx.coroutines.flow.MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = object : persona.core.contracts.api.TerminalTransport {
                override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
                override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
                override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
                override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: persona.core.contracts.api.TerminalSize?, takeover: Boolean): Boolean {
                    replacementSubscribed += key
                    return true
                }
                override fun unsubscribe(key: SessionKey) = Unit
                override fun input(key: SessionKey, text: String, size: persona.core.contracts.api.TerminalSize?, scroll: Int, at: persona.core.contracts.api.TerminalCellPosition?, click: persona.core.contracts.api.TerminalCellPosition?): Boolean = true
                override suspend fun screen(key: SessionKey): persona.core.contracts.api.TerminalScreen {
                    replacementScreenCalls += key
                    return persona.core.contracts.api.TerminalScreen("replacement")
                }
                override suspend fun keys(key: SessionKey, keys: List<String>, text: String) = Unit
            },
            sessions = emptyList(),
        )
        // Mount workerKey on replacement hub's subwindow state, then invoke stale oldGen promotion callback:
        controller.seedTestStateForTest(
            controller.state.value.copy(
                subwindowMode = SubwindowMode.AgentInspector(workerKey, SubwindowTab.Terminal),
            ),
        )
        controller.ensureTerminalPreviewForTest(workerKey, expectedHubGen = oldGen, requireMountedConsumer = true)
        advanceUntilIdle()
        assertTrue("Stale old-hub promotion MUST NOT fetch /screen on replacement hub", replacementScreenCalls.isEmpty())
        assertTrue("Stale old-hub promotion MUST NOT subscribe on replacement hub", replacementSubscribed.isEmpty())
        assertFalse("Stale old-hub promotion MUST NOT track terminal on replacement hub", workerKey in controller.activeTerminalSessionsSnapshot())
    }

    @Test
    fun round9QueuedDeleteArchiveAndRenameCanceledAcrossStubConversionAndPromotion() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeSwarmBoardApi()
        val asst = Session(machineId = "mac-1", sessionId = "asst-1", title = "Assistant", status = "working", assistant = true)
        val workerKey = SessionKey("mac-1", "worker-sess-a")
        val deleteCalls = mutableListOf<SessionKey>()
        val renameCalls = mutableListOf<SessionKey>()
        val archiveCalls = mutableListOf<SessionKey>()

        val fakeOps = object : persona.core.contracts.api.AgentOperations {
            override val scope: String = "hub-1"
            override suspend fun pins() = persona.core.contracts.api.AgentOperationPreferences()
            override suspend fun mutes() = persona.core.contracts.api.AgentOperationPreferences()
            override suspend fun savePins(value: persona.core.contracts.api.AgentOperationPreferences) = Unit
            override suspend fun saveMutes(value: persona.core.contracts.api.AgentOperationPreferences) = Unit
            override suspend fun renameSession(key: SessionKey, title: String?, tabName: String?) { renameCalls += key }
            override suspend fun renameSpace(machineId: String, workspaceId: String, name: String) = Unit
            override suspend fun closeSession(key: SessionKey) = Unit
            override suspend fun deleteSession(key: SessionKey) { deleteCalls += key }
            override suspend fun forkSession(key: SessionKey): String = "fork-1"
        }
        val fakeArchives = object : persona.core.contracts.api.AgentArchives {
            override val supported: Boolean = true
            override suspend fun list(): List<Session> = emptyList()
            override suspend fun archive(key: SessionKey) { archiveCalls += key }
            override suspend fun restore(key: SessionKey) = Unit
        }

        // Case 1: Delete queued against Starred placeholder -> converted to swarm_stub -> promoted to live working session -> MUST NOT dispatch!
        run {
            val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)
            controller.agentOperationsOverride = fakeOps
            controller.agentArchivesOverride = fakeArchives
            controller.ensureStarredStubForTest(workerKey, "Placeholder")
            api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
            controller.openSwarmBoard(asst)
            runCurrent()
            val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

            controller.deleteAgentSession(workerKey)
            assertTrue(workerKey in controller.state.value.agentLifecycle.pendingRemovals)
            assertTrue(workerKey in controller.state.value.agentLifecycle.busySessionKeys)
            assertTrue(controller.openSwarmMemberSession(workerA))
            // Even if promoted to an authoritative working session BEFORE the coroutine runs, stubGen advanced!
            val liveWorker = Session(machineId = workerKey.machineId, sessionId = workerKey.sessionId, title = "Live", status = "working", agent = "agy")
            controller.reconcileLiveSnapshotForTest(sessions = listOf(asst, liveWorker))
            advanceUntilIdle()

            assertTrue("Queued delete MUST NOT dispatch after swarm_stub conversion + promotion", deleteCalls.isEmpty())
            assertFalse("pendingRemovals must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.pendingRemovals)
            assertFalse("busySessionKeys must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.busySessionKeys)
            assertEquals(SubwindowMode.AgentInspector(workerKey, SubwindowTab.Chat), controller.state.value.subwindowMode)
        }

        // Case 2: Archive queued against Starred placeholder -> converted to swarm_stub -> promoted to live working session -> MUST NOT dispatch!
        run {
            val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)
            controller.agentOperationsOverride = fakeOps
            controller.agentArchivesOverride = fakeArchives
            controller.ensureStarredStubForTest(workerKey, "Placeholder")
            api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
            controller.openSwarmBoard(asst)
            runCurrent()
            val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

            controller.archiveAgentSession(workerKey)
            assertTrue(workerKey in controller.state.value.agentLifecycle.pendingRemovals)
            assertTrue(controller.openSwarmMemberSession(workerA))
            val liveWorker = Session(machineId = workerKey.machineId, sessionId = workerKey.sessionId, title = "Live", status = "working", agent = "agy")
            controller.reconcileLiveSnapshotForTest(sessions = listOf(asst, liveWorker))
            advanceUntilIdle()

            assertTrue("Queued archive MUST NOT dispatch after swarm_stub conversion + promotion", archiveCalls.isEmpty())
            assertFalse("pendingRemovals must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.pendingRemovals)
            assertFalse("busySessionKeys must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.busySessionKeys)
            assertEquals(SubwindowMode.AgentInspector(workerKey, SubwindowTab.Chat), controller.state.value.subwindowMode)
        }

        // Case 3: Rename queued against rename-capable preserved stub -> converted to swarm_stub -> MUST NOT dispatch and MUST clear pendingRenames!
        run {
            val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)
            controller.agentOperationsOverride = fakeOps
            controller.agentArchivesOverride = fakeArchives
            controller.seedPreservedSessionStubForTest(
                Session(
                    machineId = workerKey.machineId,
                    sessionId = workerKey.sessionId,
                    title = "Placeholder",
                    status = "idle",
                    agent = "claude",
                    capabilities = persona.core.contracts.SessionCapabilities(rename = true),
                ),
            )
            api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
            controller.openSwarmBoard(asst)
            runCurrent()
            val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

            controller.renameAgentSession(workerKey, "Should Not Rename")
            assertTrue(workerKey in controller.state.value.agentLifecycle.pendingRenames)
            assertTrue(controller.openSwarmMemberSession(workerA))
            advanceUntilIdle()

            assertTrue("Queued rename MUST NOT dispatch after swarm_stub conversion", renameCalls.isEmpty())
            assertFalse("pendingRenames must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.pendingRenames)
            assertFalse("busySessionKeys must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.busySessionKeys)
        }

        // Case 4 (Round 10 P2): Canceled Pin/Mute during suspended preference refresh MUST retain unrelated
        // authoritative pins/mutes and leave prefsLoaded == true!
        for (testPin in listOf(true, false)) {
            val pinsGate = CompletableDeferred<Unit>()
            val unrelatedKey = SessionKey("mac-1", "unrelated-agent")
            val savePinCalls = mutableListOf<persona.core.contracts.api.AgentOperationPreferences>()
            val saveMuteCalls = mutableListOf<persona.core.contracts.api.AgentOperationPreferences>()
            val gatedOps = object : persona.core.contracts.api.AgentOperations {
                override val scope: String = "hub-1"
                override suspend fun pins(): persona.core.contracts.api.AgentOperationPreferences {
                    pinsGate.await()
                    return persona.core.contracts.api.AgentOperationPreferences(sessions = listOf(unrelatedKey.path))
                }
                override suspend fun mutes(): persona.core.contracts.api.AgentOperationPreferences =
                    persona.core.contracts.api.AgentOperationPreferences(sessions = listOf(unrelatedKey.path))
                override suspend fun savePins(value: persona.core.contracts.api.AgentOperationPreferences) { savePinCalls += value }
                override suspend fun saveMutes(value: persona.core.contracts.api.AgentOperationPreferences) { saveMuteCalls += value }
                override suspend fun renameSession(key: SessionKey, title: String?, tabName: String?) = Unit
                override suspend fun renameSpace(machineId: String, workspaceId: String, name: String) = Unit
                override suspend fun closeSession(key: SessionKey) = Unit
                override suspend fun deleteSession(key: SessionKey) = Unit
                override suspend fun forkSession(key: SessionKey): String = "fork-1"
            }
            val controller = newLiveController(CoroutineScope(dispatcher), api, sessions = listOf(asst), selectedAssistantKey = asst.key)
            controller.agentOperationsOverride = gatedOps
            controller.ensureStarredStubForTest(workerKey, "Placeholder")
            api.queuedResponses += SwarmBoardReadResult.Loaded(sampleBoard(active = false))
            controller.openSwarmBoard(asst)
            runCurrent()
            val workerA = controller.state.value.swarmBoard.board!!.members.first { it.name == "worker-a" }

            controller.refreshAgentLifecyclePreferences()
            runCurrent()
            if (testPin) controller.toggleAgentPin(workerKey) else controller.toggleAgentMute(workerKey)
            runCurrent()
            assertTrue(controller.openSwarmMemberSession(workerA))
            val liveWorker = Session(machineId = workerKey.machineId, sessionId = workerKey.sessionId, title = "Live", status = "working", agent = "agy")
            controller.reconcileLiveSnapshotForTest(sessions = listOf(asst, liveWorker))
            pinsGate.complete(Unit)
            advanceUntilIdle()

            assertTrue("Canceled toggle must NOT save pins", savePinCalls.isEmpty())
            assertTrue("Canceled toggle must NOT save mutes", saveMuteCalls.isEmpty())
            assertFalse("busySessionKeys must clear on stub cancellation", workerKey in controller.state.value.agentLifecycle.busySessionKeys)
            assertTrue("Authoritative prefsLoaded MUST remain true", controller.state.value.agentLifecycle.prefsLoaded)
            assertTrue("Unrelated authoritative pin MUST be retained", unrelatedKey.path in controller.state.value.agentLifecycle.pins.sessions)
            assertTrue("Unrelated authoritative mute MUST be retained", unrelatedKey.path in controller.state.value.agentLifecycle.mutes.sessions)
        }
    }
}
