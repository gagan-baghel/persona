package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withContext
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineProblem
import persona.core.contracts.MachineProblemKind
import persona.core.contracts.MachineProblemSeverity
import persona.core.contracts.MachineUsageCard
import persona.core.domain.sort.canSend
import persona.core.contracts.MetricPoint
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricSample
import persona.core.contracts.MetricsDashboard
import persona.core.contracts.MetricsHistory
import persona.core.contracts.Session
import persona.core.contracts.UsageTokens
import persona.core.contracts.api.ComputerOs
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.MetricsUnavailable
import persona.spacepro.remote.ScreenKeysyms
import persona.spacepro.remote.ScreenPhase
import persona.spacepro.state.AgentQuickFilter
import persona.spacepro.state.CockpitDictationShortcutAction
import persona.spacepro.state.HubParitySnapshot
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.OverviewGlance
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.RemoteScreenCredentials
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.RemoteScreenTargets
import persona.spacepro.state.toVoiceOrbWindowSlice
import persona.spacepro.state.SpatialAgentLifecycleState
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialDeskPresetKind
import persona.spacepro.state.SpatialDeskPresetsModel
import persona.spacepro.state.SpatialMachineTelemetryModel
import persona.spacepro.state.SpatialMachineTelemetryState
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SpatialWorkspacePrefs
import persona.spacepro.state.SpatialWorkspaceSnapshot
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.VoiceCaptureStatus
import persona.spacepro.state.VoiceOrbState
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.toDetachedAgentWindowSlice
import persona.spacepro.state.toOverviewWindowSlice
import persona.spacepro.state.toRemoteScreenWindowSlice
import persona.spacepro.ui.RemoteScreenInputState
import persona.spacepro.ui.SpatialRemoteScreenErgonomics
import java.time.Instant

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave18DeskTelemetryTest {

    private class FakeMetricsApi(
        private val historyHandler: suspend (String, MetricRange) -> List<MetricPoint>,
    ) : MachineMetricsApi {
        val requests = mutableListOf<Pair<String, MetricRange>>()

        override suspend fun dashboard(): MetricsDashboard = MetricsDashboard()

        override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
            requests += machineId to range
            val pts = historyHandler(machineId, range)
            return MetricsHistory(
                metrics = MachineMetrics(machineId = machineId, online = true, points = pts),
                range = range.wire,
            )
        }
    }

    private object NoopMessageTransport : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
    }

    @Test
    fun telemetryModelProjectsRatiosFormattingGapBreakingSparklineFreshnessAndProblems() {
        val gib = 1024L * 1024L * 1024L
        val sample = MetricSample(
            t = 1_700_000_000L,
            cpu = 62.6,
            load = 3.45,
            memUsed = 20L * gib,
            memTotal = 32L * gib,
            swapUsed = 1L * gib,
            swapTotal = 4L * gib,
            diskUsed = 800L * gib,
            diskTotal = 1000L * gib,
            netRx = 4.2 * 1024.0 * 1024.0,
            netTx = 256.0 * 1024.0,
            tempC = 74.4,
            batteryPercent = 88.2,
            batteryCharging = true,
            problems = listOf(
                MachineProblem(kind = MachineProblemKind.OpenFiles, severity = MachineProblemSeverity.Warning, used = 900, limit = 1024),
                MachineProblem(kind = MachineProblemKind.Unknown, severity = MachineProblemSeverity.Critical, used = 1, limit = 1),
                MachineProblem(kind = MachineProblemKind.Disk, severity = MachineProblemSeverity.Critical, used = 960L * gib, limit = 1000L * gib, mount = "/"),
            ),
        )

        assertEquals(63, SpatialMachineTelemetryModel.cpuPercent(sample))
        assertEquals(63, SpatialMachineTelemetryModel.memoryPercent(sample))
        assertEquals(80, SpatialMachineTelemetryModel.diskPercent(sample))
        assertEquals(25, SpatialMachineTelemetryModel.swapPercent(sample))
        assertEquals(74, SpatialMachineTelemetryModel.tempCelsius(sample))
        assertEquals(3.45, SpatialMachineTelemetryModel.loadAverage(sample)!!, 0.001)
        assertEquals(88, SpatialMachineTelemetryModel.batteryPercent(sample))
        assertEquals("20.0 GB", SpatialMachineTelemetryModel.formatBytes(20L * gib))
        assertEquals("4.2 MB/s", SpatialMachineTelemetryModel.formatByteRate(sample.netRx))
        assertEquals("256 KB/s", SpatialMachineTelemetryModel.formatByteRate(sample.netTx))
        assertNull(SpatialMachineTelemetryModel.formatBytes(-5L))
        assertNull(SpatialMachineTelemetryModel.formatByteRate(Double.NaN))

        val problems = SpatialMachineTelemetryModel.activeProblems(sample)
        assertEquals(2, problems.size)
        assertEquals(MachineProblemKind.Disk, problems.first().kind)
        assertEquals(MachineProblemSeverity.Critical, SpatialMachineTelemetryModel.highestProblemSeverity(sample))

        // Outage gaps MUST be preserved as null breaks (never bridged across outages).
        val shortWithGap = listOf(
            MetricPoint(t = 1L, cpu = 20.0),
            MetricPoint(t = 2L, cpu = 40.0),
            MetricPoint(t = 3L, cpu = null, gap = true),
            MetricPoint(t = 4L, cpu = 80.0),
        )
        val shortSpark = SpatialMachineTelemetryModel.cpuSparklineValues(shortWithGap, maxPoints = 20)
        assertEquals(4, shortSpark.size)
        assertEquals(0.2f, shortSpark[0]!!, 0.001f)
        assertEquals(0.4f, shortSpark[1]!!, 0.001f)
        assertNull("Monitoring outage gap MUST remain null in sparkline series", shortSpark[2])
        assertEquals(0.8f, shortSpark[3]!!, 0.001f)

        // Downsampled series MUST also preserve outage gaps rather than bridging across them.
        val longWithGap = List(60) { i ->
            MetricPoint(
                t = 1_700_000_000L + i * 60L,
                cpu = if (i == 5) Double.NaN else (i * 2.0),
                gap = i == 30,
            )
        }
        val downsampled = SpatialMachineTelemetryModel.cpuSparklineValues(longWithGap, maxPoints = 20)
        assertEquals(20, downsampled.size)
        assertTrue("Downsampled sparkline must keep null breaks for outage/NaN buckets", downsampled.any { it == null })
        assertTrue(downsampled.filterNotNull().all { it in 0f..1f })

        // Timestamp-monotonic merge: stale dashboard sample must NOT regress newer history sample (and vice versa).
        val newerMetrics = MachineMetrics(
            machineId = "mac-1",
            online = true,
            latest = MetricSample(t = 2_000L, cpu = 60.0),
            points = listOf(MetricPoint(t = 2_000L, cpu = 60.0)),
            usage = MachineUsageCard(today = UsageTokens(input = 500L)),
        )
        val staleDashboard = MachineMetrics(
            machineId = "mac-1",
            online = true,
            latest = MetricSample(t = 1_500L, cpu = 12.0),
            points = listOf(MetricPoint(t = 1_500L, cpu = 12.0)),
            usage = MachineUsageCard(today = UsageTokens(input = 100L)),
        )
        val mergedAfterStale = SpatialMachineTelemetryModel.mergeFreshMetrics(
            existing = newerMetrics,
            incoming = staleDashboard,
            incomingPointsAreHour = true,
        )
        assertEquals(2_000L, mergedAfterStale.latest?.t)
        assertEquals(60.0, mergedAfterStale.latest?.cpu!!, 0.001)
        assertEquals(500L, mergedAfterStale.usage?.today?.input)
        assertEquals(listOf(2_000L), mergedAfterStale.points.map { it.t })
        assertEquals(
            2_000L,
            SpatialMachineTelemetryModel.mergeFreshLoad(newerMetrics.latest, staleDashboard.latest!!).t,
        )
    }

    @Test
    fun overviewGlanceV2EnrichesComputersFromRichMetricsAndFallsBackToLoads() {
        val gib = 1024L * 1024L * 1024L
        val m1 = Machine(id = "mac-1", name = "Mac Studio", online = true)
        val m2 = Machine(id = "mac-2", name = "Linux Box", online = true)
        val m3 = Machine(id = "mac-3", name = "Offline Mini", online = false)

        val richMetrics = MachineMetrics(
            machineId = "mac-1",
            online = true,
            latest = MetricSample(
                t = 1_700_000_000L,
                cpu = 42.0,
                load = 2.1,
                memUsed = 16L * gib,
                memTotal = 32L * gib,
                diskUsed = 700L * gib,
                diskTotal = 1000L * gib,
                tempC = 58.0,
                problems = listOf(
                    MachineProblem(kind = MachineProblemKind.Disk, severity = MachineProblemSeverity.Warning, used = 700L * gib, limit = 1000L * gib, mount = "/"),
                ),
            ),
            points = listOf(
                MetricPoint(t = 1, cpu = 20.0),
                MetricPoint(t = 2, cpu = 40.0),
                MetricPoint(t = 3, cpu = 60.0),
            ),
            usage = MachineUsageCard(today = UsageTokens(input = 100_000L, output = 50_000L)),
        )

        val uiState = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            machines = listOf(m1, m2, m3),
            hubParity = HubParitySnapshot(
                machineLoads = mapOf(
                    "mac-2" to MetricSample(
                        t = 1_700_000_000L,
                        cpu = 77.0,
                        memUsed = 81L * gib,
                        memTotal = 100L * gib,
                    ),
                ),
                machineMetrics = mapOf("mac-1" to richMetrics),
            ),
        )

        val glance = OverviewGlance.from(
            state = uiState,
            now = Instant.parse("2026-12-18T12:00:00Z"),
        )

        val c1 = glance.computers.first { it.id == "mac-1" }
        assertEquals(42, c1.cpuPercent)
        assertEquals(50, c1.memoryPercent)
        assertEquals(70, c1.diskPercent)
        assertEquals(58, c1.tempCelsius)
        assertEquals(2.1, c1.loadAverage!!, 0.001)
        assertEquals(3, c1.sparkline.size)
        assertEquals(1, c1.problemCount)
        assertEquals(MachineProblemSeverity.Warning, c1.highestProblem)
        assertEquals(150_000L, c1.todayTokens)

        val c2 = glance.computers.first { it.id == "mac-2" }
        assertEquals(77, c2.cpuPercent)
        assertEquals(81, c2.memoryPercent)
        assertNull(c2.diskPercent)
        assertTrue(c2.sparkline.isEmpty())

        val c3 = glance.computers.first { it.id == "mac-3" }
        assertFalse(c3.online)
        assertNull(c3.cpuPercent)
    }

    @Test
    fun historyCoordinatorFencesNonCooperativeSupersedeConcurrentMachines404ClearAndInFlightHubTeardown() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))

        // 1. Demo mode hydrates deterministic metrics & serves 1h/6h/24h history offline.
        val demoMachines = listOf(
            Machine(id = "demo-mac", name = "Mac Studio", online = true),
            Machine(id = "demo-linux", name = "Linux Build", online = true),
        )
        val demoMetrics = SpatialMachineTelemetryModel.demoMetrics(demoMachines)
        assertEquals(2, demoMetrics.size)
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                machines = demoMachines,
                hubParity = HubParitySnapshot(machineMetrics = demoMetrics),
                savedWorkspace = SpatialWorkspaceSnapshot(overviewOpen = true),
                remoteScreenCredentials = RemoteScreenCredentials(demoMode = true),
            ),
        )

        controller.loadMachineMetricsHistory("demo-mac", MetricRange.SixHours)
        advanceUntilIdle()
        val demoHistory = controller.state.value.machineTelemetry.historyByMachine["demo-mac"]
        assertNotNull(demoHistory)
        assertEquals(MetricRange.SixHours, demoHistory!!.selectedRange)
        assertEquals(24, demoHistory.points.size)
        assertFalse(demoHistory.loading)
        assertFalse(demoHistory.unsupported)

        // 2. P1 #2: Teardown atomically clears machines, sessions, hubParity telemetry, savedWorkspace, and Remote Screen state!
        controller.teardownActiveHubForTest()
        val postTeardown = controller.state.value
        assertTrue("Teardown MUST clear machines", postTeardown.machines.isEmpty())
        assertTrue("Teardown MUST clear hubParity.machineMetrics", postTeardown.hubParity.machineMetrics.isEmpty())
        assertTrue("Teardown MUST clear hubParity.machineLoads", postTeardown.hubParity.machineLoads.isEmpty())
        assertNull("Teardown MUST clear savedWorkspace", postTeardown.savedWorkspace)
        assertNull("Teardown MUST clear remoteScreenCredentials", postTeardown.remoteScreenCredentials)
        assertTrue("Teardown MUST clear remoteScreenTargets", postTeardown.remoteScreenTargets.isEmpty())

        // 3. Live mode: non-cooperative cancellation sequence guard + concurrent second machine + 404 clears prior range points!
        val firstGate = CompletableDeferred<List<MetricPoint>>()
        val secondGate = CompletableDeferred<List<MetricPoint>>()
        val peerGate = CompletableDeferred<List<MetricPoint>>()
        val teardownGate = CompletableDeferred<List<MetricPoint>>()
        val api = FakeMetricsApi { machineId, range ->
            when {
                machineId == "mac-peer" -> peerGate.await()
                machineId == "mac-teardown" -> withContext(NonCancellable) { teardownGate.await() }
                range == MetricRange.Hour -> withContext(NonCancellable) { firstGate.await() }
                range == MetricRange.Day -> secondGate.await()
                else -> throw MetricsUnavailable()
            }
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-1", pairingGeneration = "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(
                    Machine(id = "mac-live", name = "Mac Live", online = true),
                    Machine(id = "mac-peer", name = "Mac Peer", online = true),
                    Machine(id = "mac-teardown", name = "Mac Teardown", online = true),
                ),
            ),
        )
        controller.machineMetricsApiOverrideForTest = api
        val liveGen = controller.currentLifecycleGenForTest()

        controller.loadMachineMetricsHistory("mac-live", MetricRange.Hour, expectedHubGen = liveGen)
        controller.loadMachineMetricsHistory("mac-peer", MetricRange.Hour, expectedHubGen = liveGen)
        runCurrent()
        // Supersede mac-live with 24h while non-cancellable 1h is still running!
        controller.loadMachineMetricsHistory("mac-live", MetricRange.Day, expectedHubGen = liveGen)
        runCurrent()

        secondGate.complete(listOf(MetricPoint(t = 200L, cpu = 82.0)))
        peerGate.complete(listOf(MetricPoint(t = 300L, cpu = 45.0)))
        advanceUntilIdle()
        // Now release non-cancellable stale 1h response -> per-machine seq fence MUST drop it!
        firstGate.complete(listOf(MetricPoint(t = 100L, cpu = 11.0)))
        advanceUntilIdle()

        val afterSupersede = controller.state.value.machineTelemetry.historyByMachine["mac-live"]!!
        assertEquals(MetricRange.Day, afterSupersede.selectedRange)
        assertEquals(listOf(200L), afterSupersede.points.map { it.t })
        assertEquals(listOf(300L), controller.state.value.machineTelemetry.historyByMachine["mac-peer"]!!.points.map { it.t })

        // 4. P2 #4: 404 (MetricsUnavailable) after populated 24h MUST clear stale 24h points and mark unsupported!
        controller.loadMachineMetricsHistory("mac-live", MetricRange.SixHours, expectedHubGen = liveGen)
        advanceUntilIdle()
        val after404 = controller.state.value.machineTelemetry.historyByMachine["mac-live"]!!
        assertTrue(after404.unsupported)
        assertNull(after404.error)
        assertEquals(MetricRange.SixHours, after404.selectedRange)
        assertTrue("404 for 6h MUST clear prior 24h points", after404.points.isEmpty())

        // 5. In-flight hub teardown drops non-cancellable response from prior hub generation!
        controller.loadMachineMetricsHistory("mac-teardown", MetricRange.Hour, expectedHubGen = liveGen)
        runCurrent()
        controller.teardownActiveHubForTest()
        teardownGate.complete(listOf(MetricPoint(t = 999L, cpu = 95.0)))
        advanceUntilIdle()
        assertTrue(
            "In-flight response from replaced hub MUST NOT populate new hub telemetry",
            controller.state.value.machineTelemetry.historyByMachine.isEmpty(),
        )
    }

    @Test
    fun deskPresetsExcludeInvalidTargetsAndSupportFocusCompanionClearAndRestore() {
        val onlineMac = Machine(id = "mac-1", name = "Mac Studio", online = true)
        val offlineMac = Machine(id = "mac-2", name = "Offline", online = false)
        val archivedAsst = Session(machineId = "mac-1", sessionId = "main-arch", title = "Old Asst", assistant = true, status = "idle", archived = true)
        val activeAsst = Session(machineId = "mac-1", sessionId = "main-live", title = "Assistant", assistant = true, status = "idle")
        val archivedAgent = Session(machineId = "mac-1", sessionId = "a-arch", title = "Archived", assistant = false, status = "needs_you", archived = true)
        val offlineMachineAgent = Session(machineId = "mac-2", sessionId = "a-off-mac", title = "Offline Mac Agent", assistant = false, status = "working")
        val offlineStatusAgent = Session(machineId = "mac-1", sessionId = "a-off-stat", title = "Offline Status", assistant = false, status = "offline")
        val pendingRemovalAgent = Session(machineId = "mac-1", sessionId = "a-removing", title = "Removing", assistant = false, status = "working")
        val workingAgent = Session(machineId = "mac-1", sessionId = "a-work", title = "Worker", assistant = false, status = "working", updatedAt = "2026-12-18T11:00:00Z")
        val needsYouAgent = Session(machineId = "mac-1", sessionId = "a-need", title = "Approval", assistant = false, status = "waiting", updatedAt = "2026-12-18T10:00:00Z")
        val idleAgent = Session(machineId = "mac-1", sessionId = "a-idle", title = "Idle", assistant = false, status = "idle", updatedAt = "2026-12-18T09:00:00Z")

        val state = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            machines = listOf(offlineMac, onlineMac),
            sessions = listOf(
                archivedAsst,
                activeAsst,
                archivedAgent,
                offlineMachineAgent,
                offlineStatusAgent,
                pendingRemovalAgent,
                workingAgent,
                needsYouAgent,
                idleAgent,
            ),
            selectedAssistantSessionKey = archivedAsst.key,
            mainAssistantSessionId = "main-live",
            pendingInteractions = listOf(
                Interaction(id = "i-1", machineId = "mac-1", sessionId = "a-need", kind = "permission", summary = "Allow?"),
            ),
            agentLifecycle = SpatialAgentLifecycleState(pendingRemovals = setOf(pendingRemovalAgent.key)),
        )

        // P2 #3: Archived, offline-machine, offline-status, and pending-removal agents MUST all be excluded!
        val prioritized = SpatialDeskPresetsModel.prioritizedAgentSessions(state)
        assertEquals(listOf("a-need", "a-work", "a-idle"), prioritized.map { it.sessionId })

        val focus = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.Focus, state)
        assertEquals(PrimaryDestination.Assistant, focus.primaryDestination)
        assertTrue(focus.sidebarCollapsed)
        assertFalse(focus.openOverviewWindow)
        assertTrue(focus.detachedAgentKeys.isEmpty())
        assertNull(focus.remoteScreenMachine)
        assertEquals("Focus MUST skip archived selected assistant", activeAsst.key, focus.focusAssistantKey)

        val dual = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.DualReview, state)
        assertEquals(PrimaryDestination.Agents, dual.primaryDestination)
        assertEquals(AgentQuickFilter.NeedsYou, dual.agentFilter)
        assertTrue(dual.openOverviewWindow)
        assertEquals(listOf(needsYouAgent.key), dual.detachedAgentKeys)

        val multi = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.MultiAgentCommand, state)
        assertEquals(PrimaryDestination.Agents, multi.primaryDestination)
        assertTrue(multi.openOverviewWindow)
        assertEquals(listOf(needsYouAgent.key, workingAgent.key), multi.detachedAgentKeys)
        assertEquals(onlineMac, multi.remoteScreenMachine)

        // Snapshot JSON round-trip preserves activePreset and resolveAvailable filters invalid targets
        // (respecting MAX_DETACHED_AGENTS = 4 across encode/decode).
        val snap = SpatialWorkspaceSnapshot(
            detachedAgentKeys = listOf(archivedAgent.key, offlineMachineAgent.key, offlineStatusAgent.key, needsYouAgent.key),
            remoteScreenMachineId = onlineMac.id,
            overviewOpen = true,
            sidebarCollapsed = false,
            activeAssistantSessionKey = archivedAsst.key,
            activePreset = SpatialDeskPresetKind.MultiAgentCommand,
        )
        val decoded = SpatialWorkspacePrefs.decode(SpatialWorkspacePrefs.encode(snap))!!
        assertEquals(SpatialDeskPresetKind.MultiAgentCommand, decoded.activePreset)

        val resolved = SpatialWorkspacePrefs.resolveAvailable(decoded, state)!!
        assertEquals(listOf(needsYouAgent.key), resolved.normalizedDetachedKeys)
        assertNull("Archived assistant must be stripped during restore", resolved.activeAssistantSessionKey)
        assertEquals(SpatialDeskPresetKind.MultiAgentCommand, resolved.activePreset)

        // Pending-removal agent is also filtered out during restore.
        val pendingSnap = SpatialWorkspaceSnapshot(
            detachedAgentKeys = listOf(pendingRemovalAgent.key, workingAgent.key),
            overviewOpen = false,
        )
        val resolvedPending = SpatialWorkspacePrefs.resolveAvailable(pendingSnap, state)!!
        assertEquals(listOf(workingAgent.key), resolvedPending.normalizedDetachedKeys)

        // P2 #7: Focus-only snapshot without companion windows resolves when requireCompanionTarget = false.
        val focusOnlySnap = SpatialWorkspaceSnapshot(
            sidebarCollapsed = true,
            activeAssistantSessionKey = activeAsst.key,
            activePreset = SpatialDeskPresetKind.Focus,
        )
        assertNull(SpatialWorkspacePrefs.resolveAvailable(focusOnlySnap, state, requireCompanionTarget = true))
        val resolvedFocus = SpatialWorkspacePrefs.resolveAvailable(focusOnlySnap, state, requireCompanionTarget = false)
        assertNotNull(resolvedFocus)
        assertEquals(SpatialDeskPresetKind.Focus, resolvedFocus!!.activePreset)
    }

    @Test
    fun controllerPresetGenerationFencingFocusCompanionClearingAndRemoteErgonomicsPhaseAwareness() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))

        // Unpaired guard: presets are a no-op before entering Demo or Live workspace.
        assertNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus))
        assertNull(controller.saveCurrentDeskLayout(null))

        val mac = Machine(id = "mac-1", name = "Mac Studio", online = true)
        val asst = Session(machineId = "mac-1", sessionId = "main", title = "Assistant", assistant = true, status = "idle")
        val agent = Session(machineId = "mac-1", sessionId = "agent-1", title = "Agent 1", assistant = false, status = "working")
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                machines = listOf(mac),
                sessions = listOf(asst, agent),
                mainAssistantSessionId = "main",
            ),
        )
        val gen = controller.currentLifecycleGenForTest()

        // 1. P1 #1: Stale expectedHubGen is strictly rejected for apply, save, restore, and clear!
        assertNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.MultiAgentCommand, expectedHubGen = gen - 1L))
        assertNull(controller.saveCurrentDeskLayout(null, expectedHubGen = gen - 1L))
        assertFalse(controller.restoreSavedWorkspace(null, expectedHubGen = gen - 1L))
        assertNull(controller.state.value.activeDeskPreset)

        // 2. P2 #7: Multi-Agent Command -> Focus MUST clear stale companions in savedWorkspace, and Focus-only restores cleanly!
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.MultiAgentCommand, expectedHubGen = gen))
        assertEquals(listOf(agent.key), controller.state.value.savedWorkspace?.normalizedDetachedKeys)
        assertEquals(mac.id, controller.state.value.savedWorkspace?.remoteScreenMachineId)

        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        assertEquals(SpatialDeskPresetKind.Focus, controller.state.value.activeDeskPreset)
        assertTrue(controller.state.value.sidebarCollapsed)
        assertTrue("Focus MUST clear prior detached agents", controller.state.value.savedWorkspace?.normalizedDetachedKeys.orEmpty().isEmpty())
        assertNull("Focus MUST clear prior Remote Screen ID", controller.state.value.savedWorkspace?.remoteScreenMachineId)
        assertFalse("Focus MUST clear prior overviewOpen", controller.state.value.savedWorkspace?.overviewOpen == true)

        // Save Focus-only layout, toggle sidebar back open, then restore Focus-only layout!
        val savedFocus = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)
        assertNotNull(savedFocus)
        controller.seedTestStateForTest(controller.state.value.copy(sidebarCollapsed = false, activeDeskPreset = null))
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = gen, requireCompanionTarget = false))
        assertTrue(controller.state.value.sidebarCollapsed)
        assertEquals(SpatialDeskPresetKind.Focus, controller.state.value.activeDeskPreset)

        // Clear saved layout with matching generation works, stale generation ignored!
        controller.clearSavedDeskLayout(null, expectedHubGen = gen - 1L)
        assertNotNull(controller.state.value.savedWorkspace)
        controller.clearSavedDeskLayout(null, expectedHubGen = gen)
        assertNull(controller.state.value.savedWorkspace)
        assertNull(controller.state.value.activeDeskPreset)

        // 3. P2 #8: Remote Screen ergonomics zoom presets, OS modifiers, and phase-aware live input indicator!
        assertEquals(listOf(1.0f, 1.25f, 1.5f, 2.0f), SpatialRemoteScreenErgonomics.ZOOM_PRESETS)
        assertTrue(SpatialRemoteScreenErgonomics.isNearPreset(1.2502f, 1.25f))
        assertFalse(SpatialRemoteScreenErgonomics.isNearPreset(1.5f, 1.25f))
        assertEquals("150%", SpatialRemoteScreenErgonomics.labelForZoom(1.5f))
        assertEquals(ScreenKeysyms.SUPER_L, ScreenKeysyms.shortcutModifier(ComputerOs.Mac))
        assertEquals(ScreenKeysyms.CONTROL_L, ScreenKeysyms.shortcutModifier(ComputerOs.Linux))
        assertEquals(ScreenKeysyms.CONTROL_L, ScreenKeysyms.shortcutModifier(ComputerOs.Windows))

        val baseTarget = RemoteScreenTarget(machineId = "mac-1", machineName = "Mac", viewOnly = false, demoMode = false, phase = ScreenPhase.Live)
        assertEquals(RemoteScreenInputState.LiveActive, SpatialRemoteScreenErgonomics.inputState(baseTarget))
        assertEquals(RemoteScreenInputState.ViewOnly, SpatialRemoteScreenErgonomics.inputState(baseTarget.copy(viewOnly = true)))
        assertEquals(RemoteScreenInputState.Paused, SpatialRemoteScreenErgonomics.inputState(baseTarget.copy(demoMode = true)))
        assertEquals(RemoteScreenInputState.Paused, SpatialRemoteScreenErgonomics.inputState(baseTarget.copy(phase = ScreenPhase.Connecting)))
        assertEquals(RemoteScreenInputState.Paused, SpatialRemoteScreenErgonomics.inputState(baseTarget.copy(phase = ScreenPhase.SignIn)))
        assertEquals(RemoteScreenInputState.Unconfirmed, SpatialRemoteScreenErgonomics.inputState(baseTarget.copy(phase = ScreenPhase.Unknown)))
        assertTrue(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget))
        assertFalse(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget.copy(viewOnly = true)))
        assertFalse(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget.copy(demoMode = true)))
        assertFalse(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget.copy(phase = ScreenPhase.Connecting)))
        assertFalse(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget.copy(phase = ScreenPhase.SignIn)))
        assertFalse(SpatialRemoteScreenErgonomics.isLiveInputActive(baseTarget.copy(phase = ScreenPhase.Unknown)))
    }

    @Test
    fun round2HardeningCoversAllElevenAuditInvariants() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))

        val onlineMac = Machine(id = "mac-1", name = "Mac Studio", online = true)
        val offlineMac = Machine(id = "mac-off", name = "Offline Box", online = false)
        val asst = Session(machineId = "mac-1", sessionId = "main", title = "Assistant", assistant = true, status = "idle")
        val agent = Session(machineId = "mac-1", sessionId = "agent-1", title = "Agent 1", assistant = false, status = "working")
        val offlineAgent = Session(machineId = "mac-off", sessionId = "agent-off", title = "Offline Agent", assistant = false, status = "idle")
        val missingMachineAgent = Session(machineId = "mac-ghost", sessionId = "agent-ghost", title = "Ghost Agent", assistant = false, status = "idle")

        // Finding #3: resolveAvailable strictly rejects offline-only workspaces and missing machines.
        val allOfflineState = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            machines = listOf(offlineMac),
            sessions = listOf(offlineAgent, missingMachineAgent),
        )
        assertNull(
            SpatialWorkspacePrefs.resolveAvailable(
                SpatialWorkspaceSnapshot(detachedAgentKeys = listOf(offlineAgent.key, missingMachineAgent.key)),
                allOfflineState,
            ),
        )

        // Finding #10: RemoteScreenTargets.resolve rejects offline live machines (including cold-start hydration),
        // while permitting Demo mode.
        val liveHydrationState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h1", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(onlineMac, offlineMac),
            remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://hub.example.com", bearerToken = "tok"),
        )
        assertNotNull(RemoteScreenTargets.resolve(liveHydrationState, onlineMac.id))
        assertNull(RemoteScreenTargets.resolve(liveHydrationState, offlineMac.id))
        val demoHydrationState = liveHydrationState.copy(
            workspaceMode = WorkspaceMode.Demo,
            remoteScreenCredentials = RemoteScreenCredentials(demoMode = true),
        )
        assertNotNull(RemoteScreenTargets.resolve(demoHydrationState, offlineMac.id))

        // Finding #11 & #5: Overview splits critical vs warning problem counts accurately and respects metricsUnsupported.
        val mixedProblemSample = MetricSample(
            t = 5000L,
            cpu = 88.0,
            memUsed = 65L,
            memTotal = 100L,
            problems = listOf(
                MachineProblem(kind = MachineProblemKind.Disk, severity = MachineProblemSeverity.Critical, used = 97, limit = 100, mount = "/"),
                MachineProblem(kind = MachineProblemKind.OpenFiles, severity = MachineProblemSeverity.Warning, used = 900, limit = 1024),
                MachineProblem(kind = MachineProblemKind.Disk, severity = MachineProblemSeverity.Warning, used = 85, limit = 100, mount = "/data"),
            ),
        )
        val metricsState = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            machines = listOf(onlineMac),
            hubParity = HubParitySnapshot(
                machineLoads = mapOf(onlineMac.id to mixedProblemSample),
                machineMetrics = mapOf(
                    onlineMac.id to MachineMetrics(
                        machineId = onlineMac.id,
                        online = true,
                        latest = mixedProblemSample,
                        points = listOf(MetricPoint(t = 5000L, cpu = 88.0, mem = 65.0)),
                    ),
                ),
            ),
        )
        val glanceOk = OverviewGlance.from(metricsState)
        assertEquals(1, glanceOk.computers.first().criticalProblemCount)
        assertEquals(2, glanceOk.computers.first().warningProblemCount)
        assertEquals(3, glanceOk.computers.first().problemCount)
        assertEquals(MachineProblemSeverity.Critical, glanceOk.computers.first().highestProblem)

        val unsupportedMetricsState = metricsState.copy(
            machineTelemetry = SpatialMachineTelemetryState(metricsUnsupported = true),
        )
        val glanceUnsupported = OverviewGlance.from(unsupportedMetricsState)
        assertNull("metricsUnsupported must suppress stale CPU in Overview", glanceUnsupported.computers.first().cpuPercent)
        assertTrue("metricsUnsupported must suppress stale sparkline in Overview", glanceUnsupported.computers.first().sparkline.isEmpty())
        assertEquals(0, glanceUnsupported.computers.first().problemCount)

        // Finding #6: Delayed 1h history (t=1500) must NOT regress displayed 1h history when parity already holds t=2000.
        val delayedHour = CompletableDeferred<MetricsHistory>()
        val freshParitySample = MetricSample(t = 2000L, cpu = 71.0, memUsed = 50L, memTotal = 100L)
        val freshParityPoint = MetricPoint(t = 2000L, cpu = 71.0, mem = 50.0)
        val staleHistorySample = MetricSample(t = 1500L, cpu = 22.0, memUsed = 30L, memTotal = 100L)
        val staleHistoryPoint = MetricPoint(t = 1500L, cpu = 22.0, mem = 30.0)
        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-r2", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(asst, agent),
            hubParity = HubParitySnapshot(
                machineLoads = mapOf(onlineMac.id to freshParitySample),
                machineMetrics = mapOf(
                    onlineMac.id to MachineMetrics(
                        machineId = onlineMac.id,
                        online = true,
                        latest = freshParitySample,
                        points = listOf(freshParityPoint),
                    ),
                ),
            ),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(onlineMac),
                sessions = listOf(asst, agent),
                mainAssistantSessionId = asst.sessionId,
            ),
        )
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = delayedHour.await()
        }
        val liveGen = controller.currentLifecycleGenForTest()
        controller.loadMachineMetricsHistory(onlineMac.id, MetricRange.Hour, expectedHubGen = liveGen)
        runCurrent()
        delayedHour.complete(
            MetricsHistory(
                range = MetricRange.Hour.wire,
                metrics = MachineMetrics(
                    machineId = onlineMac.id,
                    online = true,
                    latest = staleHistorySample,
                    points = listOf(staleHistoryPoint),
                ),
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Displayed 1h history must keep fresher t=2000 points over delayed t=1500 response",
            listOf(2000L),
            controller.state.value.machineTelemetry.historyByMachine[onlineMac.id]?.points?.map { it.t },
        )

        // Finding #1, #2, #4, #7, #8: Companion attachment, Focus suppression, Destination + Settings restore,
        // detach clearing poppedAgentWindowKey, stale expectedHubGen fencing, and hub teardown isolation.
        controller.attachDetachedAgentWindow(agent.key, expectedHubGen = liveGen - 1L)
        controller.attachDetachedAgentWindow(agent.key, expectedHubGen = liveGen)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                poppedAgentWindowKey = agent.key,
                activeRemoteScreenMachineId = onlineMac.id,
                overviewWindowOpen = true,
                primaryDestination = PrimaryDestination.Agents,
                settingsOpen = true,
                activeWebDestination = HubWebDestination.Machines,
                subwindowMode = SubwindowMode.AgentInspector(agent.key),
            ),
        )
        // Remote screen and detached agent window slices carry hubGeneration (Finding #2 & #4).
        assertEquals(liveGen, controller.state.value.toRemoteScreenWindowSlice(onlineMac.id).hubGeneration)
        assertEquals(liveGen, controller.state.value.toDetachedAgentWindowSlice(agent.key).hubGeneration)

        // Stale expectedHubGen rejected on selectAssistantSession, closeSubwindow, setRemoteScreenPhase, detachAgentWindow.
        controller.selectAssistantSession(asst.key, expectedHubGen = liveGen - 1L)
        assertNull(controller.state.value.selectedAssistantSessionKey)
        controller.closeSubwindow(expectedHubGen = liveGen - 1L)
        assertTrue(controller.state.value.subwindowMode is SubwindowMode.AgentInspector)

        // Finding #7 & Round 5 #5: Applying Focus clears live companion pointers, suppresses pre-Focus attached
        // windows & Overview on Save, while keeping overviewWindowOpen truthful to the mounted OS window!
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = liveGen))
        assertNull(controller.state.value.poppedAgentWindowKey)
        assertNull(controller.state.value.activeRemoteScreenMachineId)
        assertTrue(
            "Focus must preserve truthful mounted overviewWindowOpen until the OS window actually closes",
            controller.state.value.overviewWindowOpen,
        )
        assertFalse(controller.state.value.savedWorkspace!!.overviewOpen)
        val savedAfterFocus = controller.saveCurrentDeskLayout(null, expectedHubGen = liveGen)!!
        assertTrue("Save after Focus must NOT resurrect detached agents", savedAfterFocus.normalizedDetachedKeys.isEmpty())
        assertNull("Save after Focus must NOT resurrect Remote Screen", savedAfterFocus.remoteScreenMachineId)
        assertFalse("Save after Focus must NOT resurrect Overview", savedAfterFocus.overviewOpen)
        assertEquals(PrimaryDestination.Assistant, savedAfterFocus.primaryDestination)

        // Finding #8: Navigate to Agents + open Settings + drop assistant key -> Restore Focus restores Assistant & dismisses Settings!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                primaryDestination = PrimaryDestination.Agents,
                settingsOpen = true,
                activeWebDestination = HubWebDestination.Machines,
                sidebarCollapsed = false,
                activeDeskPreset = null,
                savedWorkspace = savedAfterFocus.copy(activeAssistantSessionKey = null),
            ),
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = liveGen, requireCompanionTarget = false))
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertFalse(controller.state.value.settingsOpen)
        assertNull(controller.state.value.activeWebDestination)
        assertTrue(controller.state.value.sidebarCollapsed)
        assertEquals(SpatialDeskPresetKind.Focus, controller.state.value.activeDeskPreset)

        // Finding #7 & #4: Closing a detached window clears poppedAgentWindowKey, and teardown clears detached tracking!
        controller.attachDetachedAgentWindow(agent.key, expectedHubGen = liveGen)
        controller.seedTestStateForTest(controller.state.value.copy(poppedAgentWindowKey = agent.key))
        // Detach twice (from earlier attach + new attach) until last window closes.
        controller.detachAgentWindow(agent.key, expectedHubGen = liveGen)
        controller.detachAgentWindow(agent.key, expectedHubGen = liveGen)
        assertNull("Closing last detached window must clear poppedAgentWindowKey", controller.state.value.poppedAgentWindowKey)

        // Re-attach then tear down hub -> next hub's Save must NOT inherit previous hub's detached window!
        controller.attachDetachedAgentWindow(agent.key, expectedHubGen = liveGen)
        controller.teardownActiveHubForTest()
        val nextGen = controller.currentLifecycleGenForTest()
        assertTrue(nextGen > liveGen)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Demo,
                machines = listOf(onlineMac),
                sessions = listOf(asst, agent),
                mainAssistantSessionId = asst.sessionId,
            ),
        )
        val savedOnNextHub = controller.saveCurrentDeskLayout(null, expectedHubGen = nextGen)!!
        assertTrue("New hub must never inherit prior hub detached windows", savedOnNextHub.normalizedDetachedKeys.isEmpty())
    }

    @Test
    fun round3HardeningCoversAllNineAuditInvariants() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))

        val onlineMac = Machine(id = "mac-1", name = "Mac Studio", online = true)
        val offlineMac = Machine(id = "mac-off", name = "Offline Mac", online = false)
        val agentA = Session(machineId = "mac-1", sessionId = "agent-a", title = "Agent A", assistant = false, status = "working")

        // Finding #5 & Round 6 #4: Authoritative dashboard refresh with latest=null drops obsolete sample AND points!
        val staleCritical = MetricSample(
            t = 2000L,
            cpu = 95.0,
            problems = listOf(MachineProblem(kind = MachineProblemKind.Disk, severity = MachineProblemSeverity.Critical, used = 99, limit = 100, mount = "/")),
        )
        val clearedByDashboard = SpatialMachineTelemetryModel.mergeFreshMetrics(
            existing = MachineMetrics(
                machineId = onlineMac.id,
                online = true,
                latest = staleCritical,
                points = listOf(MetricPoint(t = 2000L, cpu = 95.0)),
            ),
            incoming = MachineMetrics(machineId = onlineMac.id, online = true, latest = null, points = emptyList()),
            incomingPointsAreHour = true,
            authoritativeDashboard = true,
        )
        assertNull("Authoritative dashboard with latest=null must clear obsolete sample", clearedByDashboard.latest)
        assertTrue("Authoritative dashboard with latest=null & empty points must clear obsolete CPU points", clearedByDashboard.points.isEmpty())

        // Finding #8: resolveUnbound must NOT fall back to an offline machine left in remoteScreenTargets.
        val unboundOfflineState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h1", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(offlineMac),
            activeRemoteScreenMachineId = offlineMac.id,
            remoteScreenTargets = mapOf(
                offlineMac.id to RemoteScreenTarget(machineId = offlineMac.id, machineName = "Offline Mac", demoMode = false),
            ),
            remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://hub.example.com", bearerToken = "tok"),
        )
        assertNull("resolveUnbound must reject offline machine fallback", RemoteScreenTargets.resolveUnbound(unboundOfflineState))

        // Finding #4: In-flight history completing after metricsUnsupported=true must NOT repopulate telemetry maps.
        val inFlightHistory = CompletableDeferred<MetricsHistory>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-r3", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(onlineMac),
                sessions = listOf(agentA),
            ),
        )
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = inFlightHistory.await()
        }
        val gen = controller.currentLifecycleGenForTest()
        controller.loadMachineMetricsHistory(onlineMac.id, MetricRange.Hour, expectedHubGen = gen)
        runCurrent()
        // Simulate dashboard 404 flipping metricsUnsupported = true before in-flight history returns.
        controller.seedTestStateForTest(
            controller.state.value.copy(
                hubParity = HubParitySnapshot(),
                machineTelemetry = SpatialMachineTelemetryState(hubGeneration = gen, metricsUnsupported = true),
            ),
        )
        inFlightHistory.complete(
            MetricsHistory(
                range = MetricRange.Hour.wire,
                metrics = MachineMetrics(
                    machineId = onlineMac.id,
                    online = true,
                    latest = MetricSample(t = 9000L, cpu = 42.0),
                    points = listOf(MetricPoint(t = 9000L, cpu = 42.0)),
                ),
            ),
        )
        advanceUntilIdle()
        assertTrue("In-flight history must not repopulate metrics after dashboard 404", controller.state.value.hubParity.machineMetrics.isEmpty())
        assertTrue("In-flight history must not repopulate historyByMachine after dashboard 404", controller.state.value.machineTelemetry.historyByMachine.isEmpty())

        // Finding #6 & #7: Focus with detached Agent A -> mixed restore (Remote Screen only) keeps Agent A excluded,
        // and restoring Focus while AgentInspector has returnWebDestination=Machines must NOT snap back to Machines!
        controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        // Mixed snapshot with Remote Screen only (no Agent A): restore must NOT drop Agent A's Focus exclusion!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                savedWorkspace = SpatialWorkspaceSnapshot(
                    remoteScreenMachineId = onlineMac.id,
                    primaryDestination = PrimaryDestination.Agents,
                ),
            ),
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = gen, requireCompanionTarget = false))
        val savedAfterMixedRestore = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
        assertTrue("Mixed restore must preserve Focus exclusion for Agent A", savedAfterMixedRestore.normalizedDetachedKeys.isEmpty())

        // Finding #7: AgentInspector with returnWebDestination=Machines + restore Focus (null assistant key) -> stays Assistant & clears web destination!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                primaryDestination = PrimaryDestination.Agents,
                subwindowMode = SubwindowMode.AgentInspector(agentA.key, returnWebDestination = HubWebDestination.Machines),
                savedWorkspace = SpatialWorkspaceSnapshot(
                    sidebarCollapsed = true,
                    activePreset = SpatialDeskPresetKind.Focus,
                    primaryDestination = PrimaryDestination.Assistant,
                    activeAssistantSessionKey = null,
                ),
            ),
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = gen, requireCompanionTarget = false))
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertNull("Closing inspector during restore must NOT restore returnWebDestination=Machines", controller.state.value.activeWebDestination)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)

        // Round 4 #1: Detached-window send/quick-prompt/interrupt/terminal actions strictly fence expectedHubGen!
        controller.sendMessage(agentA.key, "stale-msg", expectedHubGen = gen - 1L)
        assertTrue(controller.state.value.optimisticMessages[agentA.key].orEmpty().isEmpty())
        assertFalse(controller.sendTerminalKeys(agentA.key, listOf("Enter"), expectedHubGen = gen - 1L))
        assertFalse(controller.takeOverTerminal(agentA.key, expectedHubGen = gen - 1L))

        // Round 4 #2: loadMachineHistory is a no-op when metricsUnsupported=true (does NOT recreate a stuck loading entry)!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machineTelemetry = SpatialMachineTelemetryState(hubGeneration = gen, metricsUnsupported = true),
            ),
        )
        controller.loadMachineMetricsHistory(onlineMac.id, MetricRange.Hour, expectedHubGen = gen)
        assertTrue(
            "loadMachineHistory must NOT create loading entry while metricsUnsupported=true",
            controller.state.value.machineTelemetry.historyByMachine.isEmpty(),
        )

        // Round 4 #4 & Round 5 #4: Per-attachment Focus epochs isolate multiple windows for the same session!
        val agentB = Session(machineId = "mac-1", sessionId = "agent-b", title = "Agent B", assistant = false, status = "working")
        controller.seedTestStateForTest(
            controller.state.value.copy(
                sessions = listOf(agentA, agentB),
            ),
        )
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        // Simulate pre-Focus Agent B window mounting AFTER Focus was already applied (launchFocusEpoch = 0L).
        val preFocusAttachId = controller.attachDetachedAgentWindow(agentB.key, expectedHubGen = gen, launchFocusEpoch = 0L)
        assertNotNull(preFocusAttachId)
        val savedAfterDelayedPreFocusAttach = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
        assertTrue(
            "Delayed pre-Focus detached attachment must NOT reappear in Save current layout",
            savedAfterDelayedPreFocusAttach.normalizedDetachedKeys.isEmpty(),
        )
        // Reopen Agent B post-Focus, then receive ANOTHER delayed pre-Focus attach for the same Agent B:
        val postFocusAttachId = controller.attachDetachedAgentWindow(agentB.key, expectedHubGen = gen)
        assertNotNull(postFocusAttachId)
        val delayedPreFocusSecondId = controller.attachDetachedAgentWindow(agentB.key, expectedHubGen = gen, launchFocusEpoch = 0L)
        assertNotNull(delayedPreFocusSecondId)
        val savedWithReopenedAndDelayed = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
        assertEquals(
            "Delayed pre-Focus attach for same session must NOT hide an already-reopened post-Focus window",
            listOf(agentB.key),
            savedWithReopenedAndDelayed.normalizedDetachedKeys,
        )
        // Closing the post-Focus attachment clears poppedAgentWindowKey and restores Focus exclusion for remaining pre-Focus attachments!
        controller.seedTestStateForTest(controller.state.value.copy(poppedAgentWindowKey = agentB.key))
        controller.detachAgentWindow(agentB.key, expectedHubGen = gen, attachmentId = postFocusAttachId)
        assertNull(
            "Closing the post-Focus attachment must clear poppedAgentWindowKey when only pre-Focus attachments remain",
            controller.state.value.poppedAgentWindowKey,
        )
        val savedAfterClosingPostFocus = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
        assertTrue(
            "Closing the post-Focus window must restore Focus exclusion for remaining pre-Focus attachments",
            savedAfterClosingPostFocus.normalizedDetachedKeys.isEmpty(),
        )

        // Round 6 #3 & Round 49 P2-4: Delayed Overview mount after Focus must be rejected (neither registering open,
        // rendering connected Glance cards, nor overwriting savedWorkspace)!
        controller.setOverviewWindowOpen(false)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        assertFalse("Delayed Overview mount after Focus must be rejected", controller.setOverviewWindowOpen(true))
        assertFalse("Rejected delayed Overview mount must NOT register overviewWindowOpen=true", controller.state.value.overviewWindowOpen)
        assertTrue("Focus-excluded Overview slice must report focusExcluded=true", controller.state.value.toOverviewWindowSlice().focusExcluded)
        assertFalse("Focus-excluded Overview slice must suppress connected Glance rendering", controller.state.value.toOverviewWindowSlice().connected)
        assertFalse("Delayed Overview mount must NOT overwrite savedWorkspace.overviewOpen=false", controller.state.value.savedWorkspace!!.overviewOpen)
        assertFalse("Save after delayed Overview mount must NOT resurrect Overview", controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.overviewOpen)

        // Round 6 #5 & Round 7 #4/#5/#7: Remote Screen per-attachment Focus epochs, cold-start active hydration, and phase reset on disposal!
        val macB = Machine(id = "mac-2", name = "Mac Mini", online = true)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(onlineMac, macB),
                activeRemoteScreenMachineId = null,
                remoteScreenTargets = mapOf(
                    onlineMac.id to RemoteScreenTarget(
                        machineId = onlineMac.id,
                        machineName = onlineMac.displayName,
                        demoMode = false,
                        viewOnly = false,
                        phase = ScreenPhase.Live,
                    ),
                ),
            ),
        )
        // Cold-start deep-link attach hydrates activeRemoteScreenMachineId so Save captures it (#5).
        val screenAId = controller.attachRemoteScreenWindow(onlineMac.id, expectedHubGen = gen)
        assertNotNull(screenAId)
        assertEquals(onlineMac.id, controller.state.value.activeRemoteScreenMachineId)
        assertEquals(onlineMac.id, controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.remoteScreenMachineId)

        // Focus bumps remoteScreenFocusEpoch -> opening B then closing B must NOT fall back to pre-Focus A (#4)!
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        assertNull(controller.state.value.activeRemoteScreenMachineId)
        val screenBId = controller.attachRemoteScreenWindow(macB.id, expectedHubGen = gen)
        assertNotNull(screenBId)
        assertEquals(macB.id, controller.state.value.activeRemoteScreenMachineId)
        controller.detachRemoteScreenWindow(macB.id, expectedHubGen = gen, attachmentId = screenBId)
        assertNull("Closing B must NOT fall back to pre-Focus Remote Screen A", controller.state.value.activeRemoteScreenMachineId)
        assertNull("Save must NOT resurrect pre-Focus Remote Screen A", controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.remoteScreenMachineId)

        // Closing the last window for A resets cached phase back to Unknown (#7).
        controller.detachRemoteScreenWindow(onlineMac.id, expectedHubGen = gen, attachmentId = screenAId)
        assertEquals(ScreenPhase.Unknown, controller.state.value.remoteScreenTargets[onlineMac.id]?.phase)

        // Round 7 #9: Restoring a custom all-machines layout clears a single-machine filter back to null!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                selectedMachineFilterId = onlineMac.id,
                savedWorkspace = SpatialWorkspaceSnapshot(
                    primaryDestination = PrimaryDestination.Agents,
                    selectedMachineId = null,
                    agentFilter = AgentQuickFilter.All,
                ),
            ),
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = gen, requireCompanionTarget = false))
        assertNull(
            "Restoring a custom all-machines layout must clear the prior single-machine filter",
            controller.state.value.selectedMachineFilterId,
        )

        // Round 7 #3: Detached-window destructive actions strictly reject stale expectedHubGen!
        controller.closeAgentSession(agentA.key, expectedHubGen = gen - 1L)
        controller.deleteAgentSession(agentA.key, expectedHubGen = gen - 1L)
        controller.archiveAgentSession(agentA.key, expectedHubGen = gen - 1L)
        assertTrue(
            "Stale expectedHubGen must NEVER remove or mutate agentA",
            controller.state.value.sessions.any { it.key == agentA.key },
        )

        // Round 6 #7: Untargeted Remote Screen request skips offline previously-active computer and falls back to online computer!
        val fallbackState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h1", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(offlineMac, onlineMac),
            activeRemoteScreenMachineId = offlineMac.id,
        )
        assertEquals(
            "Untargeted Remote Screen command must fall back to online machine when previous machine is offline",
            onlineMac.id,
            RemoteScreenTargets.machineForRequest(fallbackState, null)?.id,
        )

        // Round 5 #1 & Round 6 #1: Listening inline dictation carries captured expectedHubGen so stale-hub or post-teardown
        // stop(sendNow=true) never dispatches or overwrites drafts on the active hub!
        controller.simulateInlineDictationForTest(
            sessionKey = agentA.key,
            baseDraft = "stale base",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                finalTranscript = "stale detached dictation",
            ),
            expectedHubGen = gen - 1L,
        )
        controller.seedTestStateForTest(controller.state.value.copy(drafts = mapOf(agentA.key to "active draft")))
        assertEquals(agentA.key, controller.state.value.activeDictationSessionKey)
        controller.stopInlineDictation(sendNow = true)
        assertTrue(
            "Stale-hub inline dictation stop(sendNow=true) must NOT send to the active hub generation",
            controller.state.value.optimisticMessages[agentA.key].orEmpty().isEmpty(),
        )
        assertEquals(
            "Stale-hub inline dictation must NOT overwrite active hub's draft",
            "active draft",
            controller.state.value.drafts[agentA.key],
        )

        // Round 8 #1: Stale captureToken callback from an earlier inline dictation session must be dropped!
        controller.simulateInlineDictationForTest(
            sessionKey = agentB.key,
            baseDraft = "session B base",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "fresh words",
            ),
            expectedHubGen = gen,
        )
        val liveToken = controller.state.value.voiceState.captureToken
        assertTrue(liveToken > 0L)
        // Deliver a stale final transcript stamped with an older captureToken:
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "leaked from session A",
                captureToken = liveToken - 1L,
            ),
        )
        assertEquals(agentB.key, controller.state.value.activeDictationSessionKey)
        assertFalse(
            "Stale captureToken event must NEVER leak transcript into session B's draft",
            controller.state.value.drafts[agentB.key].orEmpty().contains("leaked"),
        )

        // Round 8 #8: Stale session key / hubGen on stop/cancel inline dictation cannot interrupt session B!
        controller.stopInlineDictation(sendNow = true, expectedSessionKey = agentA.key, expectedHubGen = gen)
        controller.cancelInlineDictation(expectedSessionKey = agentA.key, expectedHubGen = gen)
        controller.stopInlineDictation(sendNow = true, expectedSessionKey = agentB.key, expectedHubGen = gen - 1L)
        controller.cancelInlineDictation(expectedSessionKey = agentB.key, expectedHubGen = gen - 1L)
        assertEquals(
            "Stale session/gen stop or cancel must NOT abort active dictation for session B",
            agentB.key,
            controller.state.value.activeDictationSessionKey,
        )

        // Round 8 #2: cancelVoiceListening() clears finalTranscript so hub switch never leaks prior speech!
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                finalTranscript = "old hub speech",
                captureToken = liveToken,
            ),
        )
        controller.cancelVoiceListening()
        assertEquals("", controller.state.value.voiceState.finalTranscript)
        assertNull(controller.state.value.activeDictationSessionKey)

        // Round 8 #3: Non-destructive detached-window mode & lifecycle mutations strictly fence expectedHubGen!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Demo,
                sessions = listOf(
                    agentA.copy(
                        agent = "claude",
                        status = "done",
                        state = "idle",
                        paneId = "pane-1",
                        permissionMode = "default",
                        canFork = true,
                    ),
                ),
            ),
        )
        val demoGen = controller.currentLifecycleGenForTest()
        controller.setAgentPermissionMode(agentA.key, "plan", expectedHubGen = demoGen - 1L)
        controller.renameAgentSession(agentA.key, "Renamed From Stale Hub", expectedHubGen = demoGen - 1L)
        controller.forkAgentSession(agentA.key, expectedHubGen = demoGen - 1L)
        controller.toggleAgentPin(agentA.key, expectedHubGen = demoGen - 1L)
        assertEquals("default", controller.state.value.sessions.first { it.key == agentA.key }.permissionMode)
        assertEquals("Agent A", controller.state.value.sessions.first { it.key == agentA.key }.title)
        assertEquals(1, controller.state.value.sessions.size)
        assertTrue(controller.state.value.agentLifecycle.pins.sessions.isEmpty())

        // Round 8 #4: Delayed pre-Focus Remote Screen attach (launchFocusEpoch = 0L) stays excluded after Focus!
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = demoGen))
        val delayedPreFocusScreenId = controller.attachRemoteScreenWindow(
            machineId = onlineMac.id,
            expectedHubGen = demoGen,
            launchFocusEpoch = 0L,
        )
        assertNotNull(delayedPreFocusScreenId)
        assertNull(
            "Delayed pre-Focus Remote Screen attach must NOT hydrate activeRemoteScreenMachineId",
            controller.state.value.activeRemoteScreenMachineId,
        )
        assertNull(
            "Delayed pre-Focus Remote Screen attach must NOT reappear in Save current layout",
            controller.saveCurrentDeskLayout(null, expectedHubGen = demoGen)!!.remoteScreenMachineId,
        )
        controller.detachRemoteScreenWindow(onlineMac.id, expectedHubGen = demoGen, attachmentId = delayedPreFocusScreenId)

        // Round 8 #7: Ordinary navigation/sidebar clicks must NOT overwrite an explicitly saved desk layout!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                primaryDestination = PrimaryDestination.Agents,
                selectedMachineFilterId = null,
                agentFilter = AgentQuickFilter.All,
                sidebarCollapsed = false,
            ),
        )
        val explicitlySaved = controller.saveCurrentDeskLayout(null, expectedHubGen = demoGen)!!
        assertNull(explicitlySaved.selectedMachineId)
        assertEquals(AgentQuickFilter.All, explicitlySaved.agentFilter)
        assertEquals(false, explicitlySaved.sidebarCollapsed)

        controller.selectMachineFilter(onlineMac.id)
        controller.selectAgentFilter(AgentQuickFilter.Working)
        controller.toggleSidebarCollapsed()
        assertEquals(onlineMac.id, controller.state.value.selectedMachineFilterId)
        assertEquals(AgentQuickFilter.Working, controller.state.value.agentFilter)
        assertTrue(controller.state.value.sidebarCollapsed)
        assertNull(
            "selectMachineFilter must NOT overwrite savedWorkspace.selectedMachineId",
            controller.state.value.savedWorkspace!!.selectedMachineId,
        )
        assertEquals(
            "selectAgentFilter must NOT overwrite savedWorkspace.agentFilter",
            AgentQuickFilter.All,
            controller.state.value.savedWorkspace!!.agentFilter,
        )
        assertEquals(
            "toggleSidebarCollapsed must NOT overwrite savedWorkspace.sidebarCollapsed",
            false,
            controller.state.value.savedWorkspace!!.sidebarCollapsed,
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = demoGen, requireCompanionTarget = false))
        assertNull(controller.state.value.selectedMachineFilterId)
        assertEquals(AgentQuickFilter.All, controller.state.value.agentFilter)
        assertFalse(controller.state.value.sidebarCollapsed)

        // Round 9 #1: Late voice callback after cancelVoiceListening() must be dropped (never restores speech to Orb)!
        controller.simulateInlineDictationForTest(
            sessionKey = agentA.key,
            baseDraft = "draft",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "secret agent words",
            ),
            expectedHubGen = demoGen,
        )
        val canceledToken = controller.state.value.voiceState.captureToken
        // Round 9 #3: Voice Orb slice masks active inline Agent dictation so Orb cannot display or send it to Assistant!
        val maskedOrbSlice = controller.state.value.toVoiceOrbWindowSlice()
        assertEquals("", maskedOrbSlice.voiceState.activeTranscript)
        assertFalse(maskedOrbSlice.voiceState.isListening)
        controller.sendVoiceTranscript()
        assertTrue(
            "sendVoiceTranscript() during inline Agent dictation must NEVER dispatch to Assistant",
            controller.state.value.optimisticMessages.isEmpty(),
        )
        // Now cancel and deliver a delayed callback with the cancelled token:
        controller.cancelVoiceListening()
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "delayed old hub speech",
                captureToken = canceledToken,
            ),
        )
        assertEquals(
            "Late callback after cancelVoiceListening() must NEVER repopulate Voice Orb transcript",
            "",
            controller.state.value.voiceState.finalTranscript,
        )

        // Round 9 #5: updateDraft, toggleMessageStar, and startSessionReview reject stale expectedHubGen!
        controller.seedTestStateForTest(controller.state.value.copy(drafts = mapOf(agentA.key to "current hub draft")))
        controller.updateDraft(agentA.key, "stale hub draft", expectedHubGen = demoGen - 1L)
        assertEquals("current hub draft", controller.state.value.drafts[agentA.key])

        // Round 9 #7: Selecting an Assistant chat or toggling Overview NEVER overwrites an explicitly saved desk layout!
        val asst1 = Session(machineId = onlineMac.id, sessionId = "asst-1", title = "Main", assistant = true, status = "idle")
        val asst2 = Session(machineId = onlineMac.id, sessionId = "asst-2", title = "Other", assistant = true, status = "idle")
        controller.seedTestStateForTest(
            controller.state.value.copy(
                sessions = listOf(asst1, asst2, agentA),
                selectedAssistantSessionKey = asst1.key,
                overviewWindowOpen = false,
            ),
        )
        val explicitDesk = controller.saveCurrentDeskLayout(null, expectedHubGen = demoGen)!!
        assertEquals(asst1.key, explicitDesk.activeAssistantSessionKey)
        assertFalse(explicitDesk.overviewOpen)
        controller.selectAssistantSession(asst2.key, expectedHubGen = demoGen)
        controller.setOverviewWindowOpen(true)
        assertEquals(
            "Selecting another Assistant chat must NOT rewrite savedWorkspace.activeAssistantSessionKey",
            asst1.key,
            controller.state.value.savedWorkspace!!.activeAssistantSessionKey,
        )
        assertFalse(
            "Opening Overview must NOT rewrite savedWorkspace.overviewOpen",
            controller.state.value.savedWorkspace!!.overviewOpen,
        )

        // Round 9 #9 & Round 10: Actually reopen already-mounted Remote Screen and verify live Blocked phase is preserved!
        val mountedId = controller.attachRemoteScreenWindow(onlineMac.id, expectedHubGen = demoGen)
        assertNotNull(mountedId)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                remoteScreenTargets = mapOf(
                    onlineMac.id to RemoteScreenTarget(
                        machineId = onlineMac.id,
                        machineName = onlineMac.displayName,
                        demoMode = true,
                        viewOnly = false,
                        phase = ScreenPhase.Blocked,
                    ),
                ),
            ),
        )
        controller.openRemoteScreenWindow(null, onlineMac, expectedHubGen = demoGen)
        assertEquals(
            "Reopening an already-mounted Remote Screen must preserve its live Blocked phase",
            ScreenPhase.Blocked,
            controller.state.value.remoteScreenTargets[onlineMac.id]?.phase,
        )
        controller.detachRemoteScreenWindow(onlineMac.id, expectedHubGen = demoGen, attachmentId = mountedId)

        // Round 10 #1: Completing inline Agent dictation writes to agent draft & publishes blank VoiceOrbState so Orb never sees it!
        controller.simulateInlineDictationForTest(
            sessionKey = agentA.key,
            baseDraft = "hello",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "agent world",
            ),
            expectedHubGen = demoGen,
        )
        val inlineTok = controller.state.value.voiceState.captureToken
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "agent final speech",
                captureToken = inlineTok,
            ),
        )
        assertNull(controller.state.value.activeDictationSessionKey)
        assertEquals("hello agent final speech", controller.state.value.drafts[agentA.key])
        assertEquals(
            "Completed inline Agent dictation must NOT leave transcript in shared voiceState for Voice Orb",
            "",
            controller.state.value.voiceState.finalTranscript,
        )
        assertEquals("", controller.state.value.toVoiceOrbWindowSlice().voiceState.activeTranscript)

        // Round 10 #5 & #11 & #12: dispatchVoicePrompt, markPlanReviewed, and terminal viewport reject stale expectedHubGen!
        assertFalse(controller.dispatchVoicePrompt("stale voice", expectedHubGen = demoGen - 1L))
        controller.markPlanReviewed("plan-1", expectedHubGen = demoGen - 1L)
        assertFalse("plan-1" in controller.state.value.reviewedPlanIds)
        controller.setTerminalViewport(agentA.key, persona.spacepro.state.TerminalPanelRole.Detached, persona.core.contracts.api.TerminalSize(90, 30), expectedHubGen = demoGen - 1L)

        // Round 11 #1 & #2: sendVoiceTranscript requires a live Orb token; stop/cancelInlineDictation reject mismatched captureToken even on same session & hubGen!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                voiceState = VoiceOrbState(
                    status = VoiceCaptureStatus.Idle,
                    isListening = false,
                    finalTranscript = "orphaned transcript without live token",
                    captureToken = 0L,
                ),
            ),
        )
        controller.sendVoiceTranscript()
        assertTrue(
            "sendVoiceTranscript must NOT dispatch orphaned transcript when activeDictationToken == 0L",
            controller.state.value.optimisticMessages.isEmpty(),
        )
        controller.simulateInlineDictationForTest(
            sessionKey = agentA.key,
            baseDraft = "round11 base",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "current capture",
            ),
            expectedHubGen = demoGen,
        )
        val r11Token = controller.state.value.voiceState.captureToken
        assertTrue(r11Token > 0L)
        controller.stopInlineDictation(
            sendNow = true,
            expectedSessionKey = agentA.key,
            expectedHubGen = demoGen,
            expectedCaptureToken = r11Token - 1L,
        )
        controller.cancelInlineDictation(
            expectedSessionKey = agentA.key,
            expectedHubGen = demoGen,
            expectedCaptureToken = r11Token - 1L,
        )
        assertEquals(
            "Stale captureToken stop/cancel on same session & hubGen must NOT interrupt current dictation",
            agentA.key,
            controller.state.value.activeDictationSessionKey,
        )
        controller.cancelInlineDictation(
            expectedSessionKey = agentA.key,
            expectedHubGen = demoGen,
            expectedCaptureToken = r11Token,
        )
        assertNull(controller.state.value.activeDictationSessionKey)

        // Round 11 #5 & #6: focusComputerAgents, retrySessionItems, and loadChatImage fence expectedHubGen cleanly!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                primaryDestination = PrimaryDestination.Assistant,
                selectedMachineFilterId = null,
                subwindowMode = SubwindowMode.AgentInspector(agentA.key),
            ),
        )
        controller.focusComputerAgents(onlineMac.id, expectedHubGen = demoGen - 1L)
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertEquals(SubwindowMode.AgentInspector(agentA.key), controller.state.value.subwindowMode)
        controller.focusComputerAgents(onlineMac.id, expectedHubGen = demoGen)
        assertEquals(PrimaryDestination.Agents, controller.state.value.primaryDestination)
        assertEquals(onlineMac.id, controller.state.value.selectedMachineFilterId)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertNull(controller.loadChatImage(agentA.key, "img-1", expectedHubGen = demoGen - 1L))
        controller.retrySessionItems(agentA.key, expectedHubGen = demoGen - 1L)

        // Round 11 #8: Applying a non-Focus preset (with null context / no reopen) must NOT promote a pre-Focus detached window!
        val preFocusDetachedId = controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen)
        assertNotNull(preFocusDetachedId)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = demoGen))
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.DualReview, expectedHubGen = demoGen))
        val savedAfterNonFocusWithoutReopen = controller.saveCurrentDeskLayout(null, expectedHubGen = demoGen)!!
        assertTrue(
            "Non-Focus preset without actual post-Focus reopen must NOT promote pre-Focus detached window",
            savedAfterNonFocusWithoutReopen.normalizedDetachedKeys.isEmpty(),
        )
        controller.detachAgentWindow(agentA.key, expectedHubGen = demoGen, attachmentId = preFocusDetachedId)

        // Round 12 P1 #2: Switching Assistant conversations stops active inline dictation on the departed chat!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                sessions = listOf(asst1, asst2, agentA),
                selectedAssistantSessionKey = asst1.key,
            ),
        )
        controller.simulateInlineDictationForTest(
            sessionKey = asst1.key,
            baseDraft = "chat1",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "dictating on chat 1",
            ),
            expectedHubGen = demoGen,
        )
        assertEquals(asst1.key, controller.state.value.activeDictationSessionKey)
        controller.selectAssistantSession(asst2.key, expectedHubGen = demoGen)
        assertNull(
            "Switching from dictating chat A to chat B must stop chat A's inline dictation",
            controller.state.value.activeDictationSessionKey,
        )

        // Round 12 P2 #7: Preserved read-only archived/starred session stubs (status="done") are excluded from presets & workspace snapshots!
        val starredStubKey = persona.core.contracts.SessionKey(onlineMac.id, "archived-starred-stub-1")
        controller.ensureAgentSessionStubForTest(starredStubKey, title = "Archived Starred Session")
        assertTrue(
            "Read-only archived stub must NOT appear in prioritizedAgentSessions",
            SpatialDeskPresetsModel.prioritizedAgentSessions(controller.state.value).none { it.key == starredStubKey },
        )
        val snapshotWithStub = SpatialDeskPresetsModel.captureCurrentSnapshot(
            state = controller.state.value,
            attachedDetachedKeys = listOf(starredStubKey),
        )
        assertTrue(
            "Read-only archived stub must NOT be captured into workspace snapshot",
            snapshotWithStub.normalizedDetachedKeys.isEmpty(),
        )
        val resolvedStubSnapshot = SpatialWorkspacePrefs.resolveAvailable(
            snapshot = SpatialWorkspaceSnapshot(detachedAgentKeys = listOf(starredStubKey)),
            state = controller.state.value,
            requireCompanionTarget = true,
        )
        assertNull(
            "Read-only archived stub must NOT be restored by SpatialWorkspacePrefs.resolveAvailable",
            resolvedStubSnapshot,
        )

        // Round 13 P1 #3, #4, #5: Saved prompts, terminal pane actions, and verified-star stub insertion strictly fence expectedHubGen!
        val promptsBefore = controller.state.value.savedPrompts.prompts.size
        controller.saveSavedPrompt(id = null, name = "stale", text = "stale prompt body", expectedHubGen = demoGen - 1L)
        assertEquals(promptsBefore, controller.state.value.savedPrompts.prompts.size)
        controller.openMachineHomeShell(onlineMac.id, expectedHubGen = demoGen - 1L)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        controller.openAssistantSearchResult(
            sessionKey = persona.core.contracts.SessionKey(onlineMac.id, "stale-hub-asst-stub"),
            title = "Stale Hub Search",
            expectedHubGen = demoGen - 1L,
        )
        assertTrue(
            "Stale expectedHubGen must NOT insert assistant stub into active hub",
            controller.state.value.sessions.none { it.sessionId == "stale-hub-asst-stub" },
        )

        // Round 14 P2 #1 & #5: Out-of-order lower stateSeq Processing cannot overwrite Idle, and stop(sendNow=false) cannot revoke prior sendNow=true!
        controller.simulateOrbDictationForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "hello orb",
            ),
            expectedHubGen = demoGen,
        )
        val seqOrbTok = controller.state.value.voiceState.captureToken
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "done",
                captureToken = seqOrbTok,
                stateSeq = 10L,
            ),
        )
        assertEquals(VoiceCaptureStatus.Idle, controller.state.value.voiceState.status)
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Processing,
                isListening = false,
                partialTranscript = "stale processing",
                captureToken = seqOrbTok,
                stateSeq = 9L,
            ),
        )
        assertEquals(
            "Stale lower stateSeq Processing callback must NEVER overwrite Idle",
            VoiceCaptureStatus.Idle,
            controller.state.value.voiceState.status,
        )
        controller.cancelVoiceListening()

        // Round 14 P1 #2: Stale searchAssistantChats returns emptyList when expectedHubGen mismatches!
        assertTrue(controller.searchAssistantChats("Main", expectedHubGen = demoGen - 1L).isEmpty())

        // Round 15 P1 #2: Stale startQuickAgentSession(expectedHubGen) is a complete no-op!
        controller.closeSubwindow()
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        controller.startQuickAgentSession(machineId = onlineMac.id, expectedHubGen = demoGen - 1L)
        assertEquals(
            "Stale expectedHubGen must NOT start quick agent or open subwindow",
            SubwindowMode.None,
            controller.state.value.subwindowMode,
        )

        // Round 15 P1 #3: Keyboard dictation shortcut ONLY activates on visibly mounted, writable composers!
        val writableAssistant = controller.state.value.activeAssistantSession!!
        val baseAssistantState = controller.state.value.copy(
            settingsOpen = false,
            quickSwitcherOpen = false,
            activeWebDestination = null,
            primaryDestination = persona.spacepro.state.PrimaryDestination.Assistant,
            subwindowMode = SubwindowMode.None,
        )
        assertEquals(
            writableAssistant.key,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(baseAssistantState),
        )
        assertNull(
            "Settings open must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(settingsOpen = true),
            ),
        )
        assertNull(
            "Workbench open must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(activeWebDestination = persona.spacepro.state.HubWebDestination.Inbox),
            ),
        )
        assertNull(
            "Quick switcher open must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(quickSwitcherOpen = true),
            ),
        )
        assertNull(
            "Agents list without open Chat inspector must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(primaryDestination = persona.spacepro.state.PrimaryDestination.Agents),
            ),
        )
        val firstAgent = controller.state.value.agentSessions.first { it.canSend }
        assertNull(
            "Non-Chat inspector tab must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(
                    primaryDestination = persona.spacepro.state.PrimaryDestination.Agents,
                    subwindowMode = SubwindowMode.AgentInspector(firstAgent.key, persona.spacepro.state.SubwindowTab.Terminal),
                ),
            ),
        )
        assertEquals(
            firstAgent.key,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(
                    primaryDestination = persona.spacepro.state.PrimaryDestination.Agents,
                    subwindowMode = SubwindowMode.AgentInspector(firstAgent.key, persona.spacepro.state.SubwindowTab.Chat),
                ),
            ),
        )
        val readOnlyAgent = firstAgent.copy(archived = true)
        assertNull(
            "Read-only/archived agent session must suppress dictation shortcut",
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(
                baseAssistantState.copy(
                    sessions = baseAssistantState.sessions.map { if (it.key == readOnlyAgent.key) readOnlyAgent else it },
                    primaryDestination = persona.spacepro.state.PrimaryDestination.Agents,
                    subwindowMode = SubwindowMode.AgentInspector(readOnlyAgent.key, persona.spacepro.state.SubwindowTab.Chat),
                ),
            ),
        )

        // Round 15 P2 #4 & #5 (plus repeated-stop pending-send invariant):
        // 1) Out-of-order lower stateSeq inline Listening must NOT regress Processing draft!
        // 2) stop(sendNow=true) followed by stop(sendNow=false) AND attempted replacement capture must preserve explicit send!
        val inlineTarget = writableAssistant.key
        controller.simulateInlineDictationForTest(
            sessionKey = inlineTarget,
            baseDraft = "Prefix",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "initial",
                stateSeq = 10L,
            ),
            expectedHubGen = demoGen,
        )
        val r15InlineTok = controller.state.value.voiceState.captureToken
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Processing,
                isListening = false,
                partialTranscript = "finalized phrase",
                captureToken = r15InlineTok,
                stateSeq = 20L,
            ),
        )
        assertEquals(VoiceCaptureStatus.Processing, controller.state.value.voiceState.status)
        assertEquals("Prefix finalized phrase", controller.state.value.drafts[inlineTarget])
        // Out-of-order delayed Listening callback with lower stateSeq=15 must be dropped!
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "stale older",
                captureToken = r15InlineTok,
                stateSeq = 15L,
            ),
        )
        assertEquals(VoiceCaptureStatus.Processing, controller.state.value.voiceState.status)
        assertEquals("Prefix finalized phrase", controller.state.value.drafts[inlineTarget])
        // Arm explicit send, then simulate disposal/nav stop(sendNow=false) AND another capture attempt!
        val optimisticBefore = controller.state.value.optimisticMessages[inlineTarget].orEmpty().size
        controller.stopInlineDictation(sendNow = true, expectedSessionKey = inlineTarget, expectedHubGen = demoGen, expectedCaptureToken = r15InlineTok)
        controller.stopInlineDictation(sendNow = false, expectedSessionKey = inlineTarget, expectedHubGen = demoGen, expectedCaptureToken = r15InlineTok)
        val dummyContext = android.content.ContextWrapper(null)
        assertEquals(
            "Starting another inline capture during pending explicit send must return 0L without discarding the pending send",
            0L,
            controller.startInlineDictation(dummyContext, firstAgent.key, expectedHubGen = demoGen),
        )
        controller.startVoiceListening(dummyContext)
        assertEquals(
            "Starting Voice Orb during pending explicit send must preserve active inline ownership",
            inlineTarget,
            controller.state.value.activeDictationSessionKey,
        )
        // Finalization delivers Idle -> explicit pending send MUST still dispatch!
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "finalized phrase",
                captureToken = r15InlineTok,
                stateSeq = 25L,
            ),
        )
        assertEquals(
            "Explicit sendNow=true must survive subsequent stop(sendNow=false) and dispatch on final Idle",
            optimisticBefore + 1,
            controller.state.value.optimisticMessages[inlineTarget].orEmpty().size,
        )
        assertNull(controller.state.value.activeDictationSessionKey)

        // Round 15 P2 #6: RemoteScreenWindowSlice distinguishes Offline vs Missing computers in Live mode!
        val liveOfflineState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "hub-live-r15", persona.core.contracts.api.ConnectionState.Online),
            remoteScreenCredentials = persona.spacepro.state.RemoteScreenCredentials(hubUrl = "https://hub.example.com", bearerToken = "tok"),
            machines = listOf(
                onlineMac.copy(id = "mac-offline-1", online = false),
                onlineMac.copy(id = "mac-online-1", online = true),
            ),
        )
        val offlineSlice = liveOfflineState.toRemoteScreenWindowSlice("mac-offline-1")
        assertNull(offlineSlice.target)
        assertTrue("Offline listed computer must set boundMachineOffline=true", offlineSlice.boundMachineOffline)
        val missingSlice = liveOfflineState.toRemoteScreenWindowSlice("mac-does-not-exist")
        assertNull(missingSlice.target)
        assertFalse("Unknown computer ID must set boundMachineOffline=false", missingSlice.boundMachineOffline)

        // Round 16 P2 #5: Cached remoteScreenTargets entry MUST NOT resolve once machine is removed from populated Live list!
        val cachedRemovedState = liveOfflineState.copy(
            remoteScreenTargets = mapOf(
                "mac-removed" to persona.spacepro.state.RemoteScreenTarget(
                    machineId = "mac-removed",
                    machineName = "Removed Mac",
                ),
            ),
        )
        assertNull(
            "Removed computer must not resolve stale cached remoteScreenTargets entry",
            RemoteScreenTargets.resolve(cachedRemovedState, "mac-removed"),
        )

        // Round 16 P2 #2 & #3:
        // 1) Orb dispatchQuickVoicePrompt during pending inline explicit send must NOT discard inline capture/send!
        // 2) Closing cockpit inspector on Terminal tab OR while detached Agent window owns session must NOT stop dictation!
        controller.simulateInlineDictationForTest(
            sessionKey = inlineTarget,
            baseDraft = "Keep",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "this prompt",
                stateSeq = 30L,
            ),
            expectedHubGen = demoGen,
        )
        val orbGuardTok = controller.state.value.voiceState.captureToken
        controller.stopInlineDictation(
            sendNow = true,
            expectedSessionKey = inlineTarget,
            expectedHubGen = demoGen,
            expectedCaptureToken = orbGuardTok,
        )
        val optimisticPreOrbQuick = controller.state.value.optimisticMessages[inlineTarget].orEmpty().size
        controller.dispatchQuickVoicePrompt(dummyContext, "Quick orb status check")
        assertEquals(
            "Orb quick prompt must NOT clear active inline dictation ownership",
            inlineTarget,
            controller.state.value.activeDictationSessionKey,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "this prompt",
                captureToken = orbGuardTok,
                stateSeq = 35L,
            ),
        )
        assertEquals(
            "Explicit pending inline send must still dispatch after Orb quick prompt",
            optimisticPreOrbQuick + 2,
            controller.state.value.optimisticMessages[inlineTarget].orEmpty().size,
        )

        // Closing cockpit Terminal inspector must NOT stop detached window dictation on the same session!
        controller.openAgentInSubwindow(firstAgent.key, persona.spacepro.state.SubwindowTab.Terminal, expectedHubGen = demoGen)
        controller.simulateInlineDictationForTest(
            sessionKey = firstAgent.key,
            baseDraft = "Detached",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "speech",
                stateSeq = 40L,
            ),
            expectedHubGen = demoGen,
        )
        controller.closeSubwindow(expectedHubGen = demoGen)
        assertEquals(
            "Closing Terminal tab inspector must NOT stop dictation owned by detached Agent window",
            firstAgent.key,
            controller.state.value.activeDictationSessionKey,
        )
        controller.cancelInlineDictation(expectedSessionKey = firstAgent.key, expectedHubGen = demoGen)

        // Round 17 P2 #2 & #3:
        // 1) Orb interruptVoiceOrAssistant() must NOT discard an active inline dictation capture or pending inline send!
        controller.simulateInlineDictationForTest(
            sessionKey = inlineTarget,
            baseDraft = "Keep",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "inline prompt",
                stateSeq = 50L,
            ),
            expectedHubGen = demoGen,
        )
        val interruptTok = controller.state.value.voiceState.captureToken
        controller.stopInlineDictation(
            sendNow = true,
            expectedSessionKey = inlineTarget,
            expectedHubGen = demoGen,
            expectedCaptureToken = interruptTok,
        )
        controller.interruptVoiceOrAssistant()
        assertEquals(
            "Orb interrupt must NOT discard active inline dictation or pending send",
            inlineTarget,
            controller.state.value.activeDictationSessionKey,
        )
        controller.cancelInlineDictation(expectedSessionKey = inlineTarget, expectedHubGen = demoGen)

        // 2) focusComputerAgents departing a Terminal inspector must NOT stop detached window dictation on that session!
        controller.openAgentInSubwindow(firstAgent.key, persona.spacepro.state.SubwindowTab.Terminal, expectedHubGen = demoGen)
        controller.simulateInlineDictationForTest(
            sessionKey = firstAgent.key,
            baseDraft = "Detached",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "keep alive",
                stateSeq = 60L,
            ),
            expectedHubGen = demoGen,
        )
        controller.focusComputerAgents(firstAgent.machineId, expectedHubGen = demoGen)
        assertEquals(
            "focusComputerAgents departing Terminal inspector must NOT stop detached dictation",
            firstAgent.key,
            controller.state.value.activeDictationSessionKey,
        )
        controller.cancelInlineDictation(expectedSessionKey = firstAgent.key, expectedHubGen = demoGen)

        // Round 17 P2 #5: Authoritative empty 1h dashboard/history clears expired 1h points!
        val expiredExisting = MachineMetrics(
            machineId = onlineMac.id,
            online = true,
            latest = MetricSample(t = 100L, cpu = 35.0),
            points = listOf(MetricPoint(t = 100L, cpu = 35.0)),
        )
        val freshEmptyHour = MachineMetrics(
            machineId = onlineMac.id,
            online = true,
            latest = MetricSample(t = 5000L, cpu = 12.0),
            points = emptyList(),
        )
        val mergedClearedHour = SpatialMachineTelemetryModel.mergeFreshMetrics(
            existing = expiredExisting,
            incoming = freshEmptyHour,
            incomingPointsAreHour = true,
            authoritativeDashboard = true,
        )
        assertTrue(
            "Authoritative empty 1h points must clear expired 1h series",
            mergedClearedHour.points.isEmpty(),
        )

        // Round 17 P2 #6: Recovered mounted Remote Screen window restores activeRemoteScreenMachineId when machine returns!
        controller.attachRemoteScreenWindow(machineId = onlineMac.id, expectedHubGen = demoGen)
        controller.reconcileLiveSnapshotForTest(machines = emptyList())
        assertNull(controller.state.value.activeRemoteScreenMachineId)
        controller.reconcileLiveSnapshotForTest(machines = listOf(onlineMac.copy(online = true)))
        assertEquals(
            "Mounted eligible Remote Screen window must recover activeRemoteScreenMachineId when computer returns online",
            onlineMac.id,
            controller.state.value.activeRemoteScreenMachineId,
        )

        // Round 18 P2 #3: Active Remote Screen B going offline falls back to eligible online mounted Remote Screen A!
        val r18MacA = onlineMac.copy(id = "mac-screen-a", name = "Screen A", online = true)
        val r18MacB = onlineMac.copy(id = "mac-screen-b", name = "Screen B", online = true)
        controller.reconcileLiveSnapshotForTest(machines = listOf(r18MacA, r18MacB))
        controller.attachRemoteScreenWindow(machineId = r18MacA.id, expectedHubGen = demoGen)
        controller.openRemoteScreenWindow(null, r18MacB, expectedHubGen = demoGen)
        controller.attachRemoteScreenWindow(machineId = r18MacB.id, expectedHubGen = demoGen)
        assertEquals(r18MacB.id, controller.state.value.activeRemoteScreenMachineId)
        controller.reconcileLiveSnapshotForTest(machines = listOf(r18MacA, r18MacB.copy(online = false)))
        assertEquals(
            "When active Remote Screen B goes offline, reconciliation must fall back to eligible online mounted screen A",
            r18MacA.id,
            controller.state.value.activeRemoteScreenMachineId,
        )

        // Round 19 P2 #3: Live MachinesEvent going offline for active screen B must promote mounted online screen A!
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r18MacA, r18MacB.copy(online = true))),
            expectedHubGen = demoGen,
        )
        controller.openRemoteScreenWindow(null, r18MacB, expectedHubGen = demoGen)
        assertEquals(r18MacB.id, controller.state.value.activeRemoteScreenMachineId)
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r18MacA, r18MacB.copy(online = false))),
            expectedHubGen = demoGen,
        )
        assertEquals(
            "Live MachinesEvent taking active screen B offline must promote eligible online mounted screen A",
            r18MacA.id,
            controller.state.value.activeRemoteScreenMachineId,
        )

        // Round 19 P2 #4: Closing active Remote Screen C with A online and B offline must select online A, not offline B!
        val r19MacC = onlineMac.copy(id = "mac-screen-c", name = "Screen C", online = true)
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(
                machines = listOf(r18MacA, r18MacB.copy(online = false), r19MacC),
            ),
            expectedHubGen = demoGen,
        )
        val screenCId = controller.attachRemoteScreenWindow(machineId = r19MacC.id, expectedHubGen = demoGen)
        controller.openRemoteScreenWindow(null, r19MacC, expectedHubGen = demoGen)
        assertEquals(r19MacC.id, controller.state.value.activeRemoteScreenMachineId)
        controller.detachRemoteScreenWindow(machineId = r19MacC.id, expectedHubGen = demoGen, attachmentId = screenCId)
        assertEquals(
            "Closing active Remote Screen C must skip offline B and select online mounted screen A",
            r18MacA.id,
            controller.state.value.activeRemoteScreenMachineId,
        )

        // Round 19 P2 #1 & #2: Cached dashboard repeats (503) must NOT resurrect cleared telemetry,
        // and delayed empty dashboard responses must NOT erase newer 1h history!
        val r19Mac = Machine(id = "mac-r19-tel", name = "Telemetry Mac", online = true)
        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-r19-tel", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(firstAgent),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r19Mac),
                sessions = listOf(firstAgent),
            ),
        )
        val r19Gen = controller.currentLifecycleGenForTest()
        val cachedInstance = MachineMetrics(
            machineId = r19Mac.id,
            online = true,
            latest = MetricSample(t = 1000L, cpu = 64.0),
            points = listOf(MetricPoint(t = 1000L, cpu = 64.0)),
        )
        // Poll 1: fresh dashboard populates telemetry and records cachedInstance.
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r19Mac.id to cachedInstance))
        assertEquals(64.0, controller.state.value.hubParity.machineLoads[r19Mac.id]?.cpu)
        // Authoritative empty 1h history clears latest, loads, and 1h points.
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, latest = null, points = emptyList()),
            )
        }
        controller.loadMachineMetricsHistory(r19Mac.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertNull(controller.state.value.hubParity.machineMetrics[r19Mac.id]?.latest)
        assertNull(controller.state.value.hubParity.machineLoads[r19Mac.id])
        assertTrue(controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points.orEmpty().isEmpty())

        // Poll 2: manager 503 returns the EXACT same cachedInstance -> must NOT resurrect cleared telemetry!
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r19Mac.id to cachedInstance))
        assertNull(
            "Cached manager fallback repeat must NOT resurrect cleared machineMetrics.latest",
            controller.state.value.hubParity.machineMetrics[r19Mac.id]?.latest,
        )
        assertNull(
            "Cached manager fallback repeat must NOT resurrect cleared machineLoads",
            controller.state.value.hubParity.machineLoads[r19Mac.id],
        )
        assertTrue(
            "Cached manager fallback repeat must NOT resurrect cleared 1h points",
            controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points.orEmpty().isEmpty(),
        )

        // Finding #2: Delayed empty dashboard (started BEFORE newer 1h history) must NOT erase newer 1h history!
        val delayedDashboardSeq = controller.startDashboardMetricsOrderSeqForTest()
        val newerSample = MetricSample(t = 5000L, cpu = 41.0)
        val newerPoint = MetricPoint(t = 5000L, cpu = 41.0)
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = newerSample,
                    points = listOf(newerPoint),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r19Mac.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(41.0, controller.state.value.hubParity.machineLoads[r19Mac.id]?.cpu)
        assertEquals(listOf(5000L), controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points?.map { it.t })

        // Now the delayed empty dashboard (fresh instance, older orderSeq) finally completes.
        val delayedEmptyDashboard = MachineMetrics(
            machineId = r19Mac.id,
            online = true,
            latest = null,
            points = emptyList(),
        )
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(r19Mac.id to delayedEmptyDashboard),
            dashboardOrderSeq = delayedDashboardSeq,
        )
        assertEquals(
            "Delayed empty dashboard must NOT erase newer 1h machineMetrics.latest",
            41.0,
            controller.state.value.hubParity.machineMetrics[r19Mac.id]?.latest?.cpu,
        )
        assertEquals(
            "Delayed empty dashboard must NOT erase newer 1h machineLoads",
            41.0,
            controller.state.value.hubParity.machineLoads[r19Mac.id]?.cpu,
        )
        assertEquals(
            "Delayed empty dashboard must NOT erase newer 1h history points",
            listOf(5000L),
            controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points?.map { it.t },
        )

        // Round 20 P2 #1: Canceled dashboard refresh that populated HTTP cache must NOT resurrect cleared telemetry on 503!
        val canceledCachedInstance = MachineMetrics(
            machineId = r19Mac.id,
            online = true,
            latest = MetricSample(t = 5500L, cpu = 77.0),
            points = listOf(MetricPoint(t = 5500L, cpu = 77.0)),
        )
        // Simulate Poll 1 decoding canceledCachedInstance into HTTP cache and then getting canceled before applying.
        controller.recordCanceledDashboardFetchForTest(mapOf(r19Mac.id to canceledCachedInstance))
        // Authoritative empty 1h history clears telemetry.
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, latest = null, points = emptyList()),
            )
        }
        controller.loadMachineMetricsHistory(r19Mac.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertNull(controller.state.value.hubParity.machineLoads[r19Mac.id])
        // Poll 2 gets 503 fallback returning exact canceledCachedInstance -> must NOT resurrect cleared telemetry!
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r19Mac.id to canceledCachedInstance))
        assertNull(
            "Canceled dashboard cache instance returned on 503 must NOT resurrect cleared loads",
            controller.state.value.hubParity.machineLoads[r19Mac.id],
        )
        assertNull(
            "Canceled dashboard cache instance returned on 503 must NOT resurrect cleared metrics.latest",
            controller.state.value.hubParity.machineMetrics[r19Mac.id]?.latest,
        )

        // Round 20 P2 #2: Delayed HTTP snapshot must NOT reverse a newer MachinesEvent offline transition!
        val r20MacA = Machine(id = "mac-r20-a", name = "Studio A", online = true)
        val r20MacB = Machine(id = "mac-r20-b", name = "Studio B", online = true)
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r20MacA, r20MacB)),
            expectedHubGen = r19Gen,
        )
        controller.attachRemoteScreenWindow(machineId = r20MacA.id, expectedHubGen = r19Gen)
        controller.openRemoteScreenWindow(null, r20MacB, expectedHubGen = r19Gen)
        controller.attachRemoteScreenWindow(machineId = r20MacB.id, expectedHubGen = r19Gen)
        val snapshotStartMachinesSeq = controller.currentMachinesEventSeqForTest()
        // Live MachinesEvent marks B offline -> promotes A.
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r20MacA, r20MacB.copy(online = false))),
            expectedHubGen = r19Gen,
        )
        assertEquals(r20MacA.id, controller.state.value.activeRemoteScreenMachineId)
        // Older HTTP snapshot (started before MachinesEvent) arrives with B still online -> must NOT revert B!
        controller.reconcileLiveSnapshotForTest(
            machines = listOf(r20MacA, r20MacB.copy(online = true)),
            startMachinesEventSeq = snapshotStartMachinesSeq,
        )
        assertFalse(
            "Delayed HTTP snapshot must NOT restore offline machine B back to online",
            controller.state.value.machines.first { it.id == r20MacB.id }.online,
        )
        assertEquals(
            "Delayed HTTP snapshot must NOT revert active Remote Screen back from A",
            r20MacA.id,
            controller.state.value.activeRemoteScreenMachineId,
        )

        // Round 20 P2 #3: Delayed dashboard omitting a machine must NOT erase newer 6h/24h telemetry!
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r19Mac, r20MacA)),
            expectedHubGen = r19Gen,
        )
        val olderDashSeqFor6h = controller.startDashboardMetricsOrderSeqForTest()
        val sixHourSample = MetricSample(t = 6600L, cpu = 55.0)
        val sixHourPoints = listOf(MetricPoint(t = 6500L, cpu = 50.0), MetricPoint(t = 6600L, cpu = 55.0))
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = sixHourSample,
                    points = sixHourPoints,
                ),
            )
        }
        controller.loadMachineMetricsHistory(r19Mac.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(55.0, controller.state.value.hubParity.machineLoads[r19Mac.id]?.cpu)
        assertEquals(MetricRange.SixHours, controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.selectedRange)
        // Delayed dashboard (started before 6h load) omits r19Mac -> must preserve r19Mac's 6h history and load!
        controller.applyDashboardMetricsForTest(
            fullMetrics = emptyMap(),
            dashboardOrderSeq = olderDashSeqFor6h,
        )
        assertEquals(
            "Delayed dashboard omitting machine must preserve newer 6h machineLoads",
            55.0,
            controller.state.value.hubParity.machineLoads[r19Mac.id]?.cpu,
        )
        assertEquals(
            "Delayed dashboard omitting machine must preserve newer 6h history points",
            listOf(6500L, 6600L),
            controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points?.map { it.t },
        )

        // Round 20 P2 #4: Stale 1h history MetricsUnavailable failure must NOT hide valid points from a newer dashboard!
        val staleFailureGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = staleFailureGate.await()
        }
        controller.loadMachineMetricsHistory(r19Mac.id, MetricRange.Hour, expectedHubGen = r19Gen)
        runCurrent()
        // Newer authoritative dashboard arrives with valid 1h points while the older 1h request is still pending.
        val newerDashValid = MachineMetrics(
            machineId = r19Mac.id,
            online = true,
            latest = MetricSample(t = 7000L, cpu = 33.0),
            points = listOf(MetricPoint(t = 7000L, cpu = 33.0)),
        )
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r19Mac.id to newerDashValid))
        assertEquals(listOf(7000L), controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]?.points?.map { it.t })
        // Now the older 1h history fails with MetricsUnavailable -> must NOT mark unsupported or clear valid points!
        staleFailureGate.completeExceptionally(MetricsUnavailable())
        advanceUntilIdle()
        val finalHist = controller.state.value.machineTelemetry.historyByMachine[r19Mac.id]
        assertFalse(
            "Stale 1h MetricsUnavailable failure must NOT mark history unsupported after newer dashboard succeeded",
            finalHist?.unsupported == true,
        )
        assertEquals(
            "Stale 1h MetricsUnavailable failure must preserve newer dashboard 1h points",
            listOf(7000L),
            finalHist?.points?.map { it.t },
        )

        // Round 21 P2 #1: Cached 503 fallback containing only A must NOT erase omitted machine B!
        val r21MacA = Machine(id = "mac-r21-a", name = "Cached A", online = true)
        val r21MacB = Machine(id = "mac-r21-b", name = "Fresh B", online = true)
        controller.applyServerEventForTest(
            persona.core.contracts.MachinesEvent(machines = listOf(r21MacA, r21MacB)),
            expectedHubGen = r19Gen,
        )
        val cachedOnlyA = MachineMetrics(
            machineId = r21MacA.id,
            online = true,
            latest = MetricSample(t = 8000L, cpu = 20.0),
            points = listOf(MetricPoint(t = 8000L, cpu = 20.0)),
        )
        controller.recordCanceledDashboardFetchForTest(mapOf(r21MacA.id to cachedOnlyA))
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = MetricSample(t = 8100L, cpu = 48.0),
                    points = listOf(MetricPoint(t = 8100L, cpu = 48.0)),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(48.0, controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu)
        // 503 replay containing ONLY cachedOnlyA -> non-authoritative for membership, MUST preserve B!
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r21MacA.id to cachedOnlyA))
        assertEquals(
            "Cached 503 dashboard containing only A must NOT remove omitted machine B loads",
            48.0,
            controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu,
        )
        assertEquals(
            "Cached 503 dashboard containing only A must NOT remove omitted machine B history",
            listOf(8100L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )

        // Round 21 P2 #2: Newer successful dashboard must recover previously failed/unsupported 1h history!
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
                throw MetricsUnavailable()
            }
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.unsupported == true)
        val recoveredDashB = MachineMetrics(
            machineId = r21MacB.id,
            online = true,
            latest = MetricSample(t = 8500L, cpu = 31.0),
            points = listOf(MetricPoint(t = 8500L, cpu = 31.0)),
        )
        controller.applyDashboardMetricsForTest(fullMetrics = mapOf(r21MacB.id to recoveredDashB))
        val recoveredHistB = controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]
        assertFalse(
            "Newer successful dashboard must clear unsupported flag on 1h history",
            recoveredHistB?.unsupported == true,
        )
        assertEquals(
            "Newer successful dashboard must repopulate recovered 1h history points",
            listOf(8500L),
            recoveredHistB?.points?.map { it.t },
        )

        // Round 21 P2 #3: Delayed dashboard 404 (older orderSeq) must NOT wipe newer successful history!
        val olderDash404Seq = controller.startDashboardMetricsOrderSeqForTest()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = MetricSample(t = 9000L, cpu = 62.0),
                    points = listOf(MetricPoint(t = 9000L, cpu = 62.0)),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.Hour, expectedHubGen = r19Gen)
        advanceUntilIdle()
        controller.applyDashboardMetricsForTest(
            fullMetrics = null,
            dashboardOrderSeq = olderDash404Seq,
            metricsUnsupported = true,
        )
        assertFalse(
            "Delayed dashboard 404 started before newer history must NOT set metricsUnsupported=true",
            controller.state.value.machineTelemetry.metricsUnsupported,
        )
        assertEquals(
            "Delayed dashboard 404 must preserve newer machineLoads",
            62.0,
            controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu,
        )
        assertEquals(
            "Delayed dashboard 404 must preserve newer history points",
            listOf(9000L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )

        // Round 22 P2 #1: 6h/24h telemetry must preserve monotonic non-regression on older non-empty refreshes
        // while still honoring authoritative empty responses!
        val fresher6h = listOf(MetricPoint(t = 9200L, cpu = 40.0), MetricPoint(t = 9500L, cpu = 45.0))
        val older6h = listOf(MetricPoint(t = 9100L, cpu = 20.0))
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, points = fresher6h),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(listOf(9200L, 9500L), controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t })

        // Older non-empty 6h response must NOT regress newer 6h history.
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, points = older6h),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(
            "Refreshing 6h history with older non-empty response must NOT regress newer 6h series",
            listOf(9200L, 9500L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )

        // Authoritative empty 6h response MUST still clear expired 6h points.
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, points = emptyList()),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertTrue(
            "Authoritative empty 6h response must clear expired 6h points",
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points.orEmpty().isEmpty(),
        )

        // Round 23 P2 #2: Delayed dashboard omitting a machine while a newer 6h history request is STILL in flight
        // must preserve the active loading entry AND prior points needed for monotonic merging!
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(machineId = machineId, online = true, points = fresher6h),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(listOf(9200L, 9500L), controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t })

        val olderDashSeqBeforeInFlight = controller.startDashboardMetricsOrderSeqForTest()
        val inFlight6hGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = inFlight6hGate.await()
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        runCurrent()
        assertTrue(controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.loading == true)
        // Delayed older dashboard arrives omitting r21MacB BEFORE inFlight6hGate completes!
        controller.applyDashboardMetricsForTest(
            fullMetrics = emptyMap(),
            dashboardOrderSeq = olderDashSeqBeforeInFlight,
        )
        val midFlightHist = controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]
        assertNotNull("Delayed dashboard must preserve newer in-flight 6h history entry", midFlightHist)
        assertTrue("Delayed dashboard must preserve loading=true for newer in-flight 6h request", midFlightHist?.loading == true)
        assertEquals(
            "Delayed dashboard must preserve prior 6h points while newer 6h request is in flight",
            listOf(9200L, 9500L),
            midFlightHist?.points?.map { it.t },
        )
        // Complete with older non-empty 6h points -> monotonic merge MUST retain [9200, 9500]!
        inFlight6hGate.complete(
            MetricsHistory(
                range = MetricRange.SixHours.wire,
                metrics = MachineMetrics(machineId = r21MacB.id, online = true, points = older6h),
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Monotonic merge after delayed dashboard must still retain fresher [9200, 9500] 6h points",
            listOf(9200L, 9500L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )

        // Round 24 P2 #1 & #2:
        // (1) Delayed dashboard 404 started BEFORE a newer in-flight history request must NOT cancel that request or mark unsupported!
        val olderDash404BeforeInFlight = controller.startDashboardMetricsOrderSeqForTest()
        val r24Pending6hGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = r24Pending6hGate.await()
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        runCurrent()
        controller.applyDashboardMetricsForTest(
            fullMetrics = null,
            dashboardOrderSeq = olderDash404BeforeInFlight,
            metricsUnsupported = true,
        )
        assertFalse(
            "Delayed dashboard 404 must NOT set metricsUnsupported=true while a newer history request is in flight",
            controller.state.value.machineTelemetry.metricsUnsupported,
        )
        // (2) While 6h history is pending, a dashboard delivering fresher non-empty 1h points MUST still update 1h Overview series!
        val fresher1hDuringPending6h = MachineMetrics(
            machineId = r21MacB.id,
            online = true,
            latest = MetricSample(t = 9900L, cpu = 29.0),
            points = listOf(MetricPoint(t = 9900L, cpu = 29.0)),
        )
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(r21MacB.id to fresher1hDuringPending6h),
            dashboardOrderSeq = olderDash404BeforeInFlight,
        )
        assertEquals(
            "Pending 6h history must NOT suppress fresh 1h dashboard points for Overview sparkline",
            listOf(9900L),
            controller.state.value.hubParity.machineMetrics[r21MacB.id]?.points?.map { it.t },
        )
        // Now complete the pending 6h request -> must NOT have been canceled by the delayed 404!
        val r24Fresh6h = listOf(MetricPoint(t = 9800L, cpu = 37.0), MetricPoint(t = 9950L, cpu = 39.0))
        r24Pending6hGate.complete(
            MetricsHistory(
                range = MetricRange.SixHours.wire,
                metrics = MachineMetrics(machineId = r21MacB.id, online = true, points = r24Fresh6h),
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Newer in-flight 6h history must complete cleanly after delayed dashboard 404",
            listOf(9800L, 9950L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )
        // Round 25 P2: Fresher dashboard sample (29% at t=9900) received while 6h history was pending
        // must survive after 6h history completes without latest!
        assertEquals(
            "Fresher dashboard latest sample must survive after pending 6h history completes without latest",
            29.0,
            controller.state.value.hubParity.machineMetrics[r21MacB.id]?.latest?.cpu,
        )
        assertEquals(
            "Fresher dashboard machineLoad must survive after pending 6h history completes without latest",
            29.0,
            controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu,
        )

        // Round 26 P2 #1: Reverse completion order — 6h history without latest completes BEFORE older dashboard arrives;
        // older dashboard with fresher non-null sample (t=10500) must STILL update latest & machineLoads!
        val reverseDashSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = null,
                    points = listOf(MetricPoint(t = 10400L, cpu = 44.0)),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r21MacB.id to MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = MetricSample(t = 10500L, cpu = 17.0),
                    points = listOf(MetricPoint(t = 10500L, cpu = 17.0)),
                ),
            ),
            dashboardOrderSeq = reverseDashSeq,
        )
        assertEquals(
            "6h history without latest must NOT block a fresher dashboard sample arriving afterward",
            17.0,
            controller.state.value.hubParity.machineMetrics[r21MacB.id]?.latest?.cpu,
        )
        assertEquals(
            "6h history without latest must NOT block a fresher dashboard load arriving afterward",
            17.0,
            controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu,
        )

        // Round 26 P2 #2: Pending 1h history must NOT suppress valid fresher non-empty dashboard 1h points if 1h later fails!
        val dashBeforePending1h = controller.startDashboardMetricsOrderSeqForTest()
        val failing1hGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = failing1hGate.await()
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.Hour, expectedHubGen = r19Gen)
        runCurrent()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r21MacB.id to MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = MetricSample(t = 11000L, cpu = 25.0),
                    points = listOf(MetricPoint(t = 11000L, cpu = 25.0)),
                ),
            ),
            dashboardOrderSeq = dashBeforePending1h,
        )
        failing1hGate.completeExceptionally(java.io.IOException("transient 1h error"))
        advanceUntilIdle()
        assertEquals(
            "Fresher non-empty 1h dashboard points received during a pending 1h load must survive if that load fails",
            listOf(11000L),
            controller.state.value.machineTelemetry.historyByMachine[r21MacB.id]?.points?.map { it.t },
        )

        // Round 27 P2-1: Empty dashboard sample (latest=null) while 6h history is pending, followed by 6h history
        // without latest, must clear obsolete latest & machineLoads identically in BOTH completion orders!
        val staleLoad = MetricSample(t = 11500L, cpu = 96.0)
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r21MacB.id to MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = staleLoad,
                    points = listOf(MetricPoint(t = 11500L, cpu = 96.0)),
                ),
            ),
        )
        assertEquals(96.0, controller.state.value.hubParity.machineLoads[r21MacB.id]?.cpu)
        val dashNullSeq = controller.startDashboardMetricsOrderSeqForTest()
        val pending6hNoLatestGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = pending6hNoLatestGate.await()
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        runCurrent()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r21MacB.id to MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = null,
                    points = emptyList(),
                ),
            ),
            dashboardOrderSeq = dashNullSeq,
        )
        pending6hNoLatestGate.complete(
            MetricsHistory(
                range = MetricRange.SixHours.wire,
                metrics = MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = null,
                    points = listOf(MetricPoint(t = 11600L, cpu = 22.0)),
                ),
            ),
        )
        advanceUntilIdle()
        assertNull(
            "Empty dashboard latest=null followed by 6h without latest must clear obsolete latest sample",
            controller.state.value.hubParity.machineMetrics[r21MacB.id]?.latest,
        )
        assertNull(
            "Empty dashboard latest=null followed by 6h without latest must clear obsolete machineLoad",
            controller.state.value.hubParity.machineLoads[r21MacB.id],
        )

        // Round 27 P2-2: Newer-started 6h history returning latest.t=12000 followed by older-started dashboard
        // returning latest.t=12500 must upgrade BOTH latest and machineLoads to t=12500 (matching reverse order)!
        val olderDashFresherTSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = MetricSample(t = 12000L, cpu = 41.0),
                    points = listOf(MetricPoint(t = 12000L, cpu = 41.0)),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r21MacB.id, MetricRange.SixHours, expectedHubGen = r19Gen)
        advanceUntilIdle()
        assertEquals(12000L, controller.state.value.hubParity.machineLoads[r21MacB.id]?.t)
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r21MacB.id to MachineMetrics(
                    machineId = r21MacB.id,
                    online = true,
                    latest = MetricSample(t = 12500L, cpu = 63.0),
                    points = listOf(MetricPoint(t = 12500L, cpu = 63.0)),
                ),
            ),
            dashboardOrderSeq = olderDashFresherTSeq,
        )
        assertEquals(
            "Timestamp-fresher older-seq dashboard latest (t=12500) must upgrade older-t 6h sample (t=12000)",
            12500L,
            controller.state.value.hubParity.machineMetrics[r21MacB.id]?.latest?.t,
        )
        assertEquals(
            "Timestamp-fresher older-seq dashboard load (t=12500) must upgrade older-t 6h load (t=12000)",
            12500L,
            controller.state.value.hubParity.machineLoads[r21MacB.id]?.t,
        )

        // Round 27 P1: Direct sendMessage (e.g., IME Send) during active inline dictation MUST route through
        // single capture-aware finalization (never double-dispatching during Processing or leaving capture active).
        val sentPayloads = mutableListOf<MessageRequest>()
        val r27Session = Session(
            machineId = r21MacB.id,
            sessionId = "r27-dict-session",
            assistant = true,
            title = "Main",
            status = "idle",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r27", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    sentPayloads += request
                    return MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r27Session),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                sessions = listOf(r27Session),
                selectedAssistantSessionKey = r27Session.key,
                primaryDestination = PrimaryDestination.Assistant,
            ),
        )
        val r27Gen = controller.currentLifecycleGenForTest()
        // (a) Processing after Dictation Send + redundant IME sendMessage -> sends ONCE!
        controller.simulateInlineDictationForTest(
            sessionKey = r27Session.key,
            baseDraft = "Ship",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "release",
                stateSeq = 10L,
            ),
            expectedHubGen = r27Gen,
        )
        val r27Tok1 = controller.state.value.voiceState.captureToken
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Processing,
                isListening = false,
                partialTranscript = "release now",
                captureToken = r27Tok1,
                stateSeq = 20L,
            ),
        )
        controller.stopInlineDictation(sendNow = true, expectedSessionKey = r27Session.key, expectedHubGen = r27Gen, expectedCaptureToken = r27Tok1)
        assertEquals(r27Session.key, controller.state.value.activeDictationSessionKey)
        // Redundant IME send during Processing MUST be intercepted without creating a second optimistic send!
        controller.sendMessage(r27Session.key, "Ship release now", expectedHubGen = r27Gen)
        assertEquals(0, controller.state.value.optimisticMessages[r27Session.key].orEmpty().size)
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "release now",
                captureToken = r27Tok1,
                stateSeq = 25L,
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Dictation Send followed by IME Send during Processing must dispatch exactly ONE message",
            1,
            sentPayloads.size,
        )
        assertEquals("Ship release now", sentPayloads.single().text)
        assertNull(controller.state.value.activeDictationSessionKey)

        // (b) Direct IME sendMessage while Listening -> routes into stop-and-send, finalizes & sends ONCE!
        controller.simulateInlineDictationForTest(
            sessionKey = r27Session.key,
            baseDraft = "Check",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "logs",
                stateSeq = 30L,
            ),
            expectedHubGen = r27Gen,
        )
        val r27Tok2 = controller.state.value.voiceState.captureToken
        controller.sendMessage(r27Session.key, "Check logs", expectedHubGen = r27Gen)
        // Capture is still awaiting finalization (not dispatched directly while Listening!)
        assertEquals(1, sentPayloads.size)
        assertEquals(r27Session.key, controller.state.value.activeDictationSessionKey)
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "logs",
                captureToken = r27Tok2,
                stateSeq = 35L,
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "IME send during Listening must finalize cleanly and dispatch exactly ONE additional message",
            2,
            sentPayloads.size,
        )
        assertEquals("Check logs", sentPayloads.last().text)
        assertNull(controller.state.value.activeDictationSessionKey)

        // Round 27 P2-3: Cockpit dictation keyboard shortcut must NEVER stop a detached Agent's recording
        // or fire while Settings/QuickSwitcher/workbench is open!
        val detachedAgent = Session(
            machineId = r21MacB.id,
            sessionId = "r27-detached-agent",
            assistant = false,
            title = "Worker",
            status = "running",
        )
        val baseCockpitState = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            primaryDestination = PrimaryDestination.Assistant,
            sessions = listOf(r27Session, detachedAgent),
            selectedAssistantSessionKey = r27Session.key,
            activeDictationSessionKey = detachedAgent.key,
        )
        assertEquals(
            "Cockpit shortcut must ignore dictation owned by a detached Agent session",
            CockpitDictationShortcutAction.Ignore,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(baseCockpitState),
        )
        assertEquals(
            "Cockpit shortcut must ignore dictation while Settings is open",
            CockpitDictationShortcutAction.Ignore,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(
                baseCockpitState.copy(settingsOpen = true, activeDictationSessionKey = r27Session.key),
            ),
        )
        assertEquals(
            "Cockpit shortcut must ignore dictation while Quick Switcher is open",
            CockpitDictationShortcutAction.Ignore,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(
                baseCockpitState.copy(quickSwitcherOpen = true, activeDictationSessionKey = r27Session.key),
            ),
        )
        assertEquals(
            "Cockpit shortcut stops inline dictation ONLY when cockpit's visible writable session owns it",
            CockpitDictationShortcutAction.Stop(r27Session.key),
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(
                baseCockpitState.copy(
                    activeDictationSessionKey = r27Session.key,
                    activeDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
                ),
            ),
        )
        assertEquals(
            "Cockpit shortcut starts inline dictation when cockpit's visible writable composer is idle",
            CockpitDictationShortcutAction.Start(r27Session.key),
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(
                baseCockpitState.copy(activeDictationSessionKey = null, activeDictationOwner = null),
            ),
        )

        // Round 28 regressions:
        // (a) P1: updateDraft during active inline dictation must NOT let visible draft diverge from finalized text!
        controller.simulateInlineDictationForTest(
            sessionKey = r27Session.key,
            baseDraft = "Deploy",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "staging",
                stateSeq = 40L,
            ),
            expectedHubGen = r27Gen,
        )
        val r28Tok = controller.state.value.voiceState.captureToken
        controller.updateDraft(r27Session.key, "diverged manual edit", expectedHubGen = r27Gen)
        assertEquals(
            "Manual updateDraft during active inline dictation must be ignored so visible & finalized text never diverge",
            "Deploy staging",
            controller.state.value.drafts[r27Session.key],
        )
        controller.cancelInlineDictation(expectedSessionKey = r27Session.key, expectedHubGen = r27Gen, expectedCaptureToken = r28Tok)

        // (b) P2-1: Mirrored same-session Agent Inspector in Cockpit must NOT stop DetachedAgent-owned dictation!
        val mirroredAgentCockpitState = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            primaryDestination = PrimaryDestination.Agents,
            subwindowMode = SubwindowMode.AgentInspector(detachedAgent.key, persona.spacepro.state.SubwindowTab.Chat),
            sessions = listOf(r27Session, detachedAgent),
            activeDictationSessionKey = detachedAgent.key,
            activeDictationOwner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
        )
        assertEquals(
            "Cockpit shortcut must ignore DetachedAgent-owned dictation even when the same Agent is mounted in AgentInspector",
            CockpitDictationShortcutAction.Ignore,
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(mirroredAgentCockpitState),
        )
        assertEquals(
            "Cockpit shortcut stops AgentInspector dictation when Cockpit itself owns the capture",
            CockpitDictationShortcutAction.Stop(detachedAgent.key),
            persona.spacepro.state.SpatialDictationShortcutPolicy.resolveCockpitToggleAction(
                mirroredAgentCockpitState.copy(activeDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit),
            ),
        )

        // (c) P2-2: Teardown must clear drafts so a fresh Demo/Live activation never inherits prior drafts!
        controller.updateDraft(r27Session.key, "unsent before teardown", expectedHubGen = r27Gen)
        assertEquals("unsent before teardown", controller.state.value.drafts[r27Session.key])
        controller.teardownActiveHubForTest()
        assertTrue(
            "Teardown must clear drafts so fresh Demo/Live activation never inherits stale unsent text",
            controller.state.value.drafts.isEmpty(),
        )

        // (d) P2-3: Timestamp-fresher 1h sparkline points MUST upgrade older-timestamp points symmetrically
        // across BOTH older-seq 1h history and older-seq dashboard completion orders!
        val r28Mac = Machine(id = "mac-r28", name = "Studio R28", online = true)
        val r28Gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.com", "hub-r28", persona.core.contracts.api.ConnectionState.Online),
                machines = listOf(r28Mac),
                machineTelemetry = SpatialMachineTelemetryState(hubGeneration = r28Gen),
            ),
        )
        // Order 1: Older-started 1h history returns fresher points (t=2000) AFTER newer-started dashboard returned older points (t=1000).
        val r28HistGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = r28HistGate.await()
        }
        controller.loadMachineMetricsHistory(r28Mac.id, MetricRange.Hour, expectedHubGen = r28Gen)
        runCurrent()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r28Mac.id to MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = MetricSample(t = 1000L, cpu = 25.0),
                    points = listOf(MetricPoint(t = 1000L, cpu = 25.0)),
                ),
            ),
        )
        r28HistGate.complete(
            MetricsHistory(
                range = MetricRange.Hour.wire,
                metrics = MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = MetricSample(t = 2000L, cpu = 55.0),
                    points = listOf(MetricPoint(t = 1000L, cpu = 25.0), MetricPoint(t = 2000L, cpu = 55.0)),
                ),
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Timestamp-fresher older-seq 1h history must upgrade Overview 1h sparkline points",
            listOf(1000L, 2000L),
            controller.state.value.hubParity.machineMetrics[r28Mac.id]?.points?.map { it.t },
        )
        assertEquals(
            "Timestamp-fresher older-seq 1h history must upgrade detail 1h history points",
            listOf(1000L, 2000L),
            controller.state.value.machineTelemetry.historyByMachine[r28Mac.id]?.points?.map { it.t },
        )
        // Order 2: Older-started dashboard returns fresher points (t=3000) AFTER newer-started 1h history returned older points (t=2500).
        val olderDashSeqR28 = controller.startDashboardMetricsOrderSeqForTest()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(
                range = range.wire,
                metrics = MachineMetrics(
                    machineId = machineId,
                    online = true,
                    latest = MetricSample(t = 2500L, cpu = 40.0),
                    points = listOf(MetricPoint(t = 2500L, cpu = 40.0)),
                ),
            )
        }
        controller.loadMachineMetricsHistory(r28Mac.id, MetricRange.Hour, expectedHubGen = r28Gen)
        advanceUntilIdle()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r28Mac.id to MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = MetricSample(t = 3000L, cpu = 70.0),
                    points = listOf(MetricPoint(t = 2500L, cpu = 40.0), MetricPoint(t = 3000L, cpu = 70.0)),
                ),
            ),
            dashboardOrderSeq = olderDashSeqR28,
        )
        assertEquals(
            "Timestamp-fresher older-seq dashboard must upgrade Overview 1h sparkline points",
            listOf(2500L, 3000L),
            controller.state.value.hubParity.machineMetrics[r28Mac.id]?.points?.map { it.t },
        )
        assertEquals(
            "Timestamp-fresher older-seq dashboard must upgrade detail 1h history points",
            listOf(2500L, 3000L),
            controller.state.value.machineTelemetry.historyByMachine[r28Mac.id]?.points?.map { it.t },
        )

        // Round 29 regressions:
        // (a) P2-3: Fresher 1h sparkline points MUST NOT resurrect an authoritatively cleared latest=null sample!
        val olderDashBeforeClear = controller.startDashboardMetricsOrderSeqForTest()
        val olderHistBeforeClearGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = olderHistBeforeClearGate.await()
        }
        controller.loadMachineMetricsHistory(r28Mac.id, MetricRange.Hour, expectedHubGen = r28Gen)
        runCurrent()
        // Newer authoritative dashboard clears latest=null while retaining non-empty 1h points (t=3100).
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r28Mac.id to MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = null,
                    points = listOf(MetricPoint(t = 3100L, cpu = 20.0)),
                ),
            ),
        )
        assertNull(controller.state.value.hubParity.machineMetrics[r28Mac.id]?.latest)
        assertNull(controller.state.value.hubParity.machineLoads[r28Mac.id])
        // Older dashboard with fresher points (t=3200) + obsolete latest must update points ONLY, keeping latest=null!
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r28Mac.id to MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = MetricSample(t = 3200L, cpu = 88.0),
                    points = listOf(MetricPoint(t = 3100L, cpu = 20.0), MetricPoint(t = 3200L, cpu = 88.0)),
                ),
            ),
            dashboardOrderSeq = olderDashBeforeClear,
        )
        assertEquals(listOf(3100L, 3200L), controller.state.value.hubParity.machineMetrics[r28Mac.id]?.points?.map { it.t })
        assertNull(
            "Older dashboard with fresher 1h points must NOT resurrect authoritatively cleared latest=null",
            controller.state.value.hubParity.machineMetrics[r28Mac.id]?.latest,
        )
        assertNull(controller.state.value.hubParity.machineLoads[r28Mac.id])
        // Older 1h history with even fresher points (t=3300) + obsolete latest must ALSO update points ONLY!
        olderHistBeforeClearGate.complete(
            MetricsHistory(
                range = MetricRange.Hour.wire,
                metrics = MachineMetrics(
                    machineId = r28Mac.id,
                    online = true,
                    latest = MetricSample(t = 3300L, cpu = 91.0),
                    points = listOf(MetricPoint(t = 3200L, cpu = 88.0), MetricPoint(t = 3300L, cpu = 91.0)),
                ),
            ),
        )
        advanceUntilIdle()
        assertEquals(listOf(3200L, 3300L), controller.state.value.hubParity.machineMetrics[r28Mac.id]?.points?.map { it.t })
        assertNull(
            "Older 1h history with fresher points must NOT resurrect authoritatively cleared latest=null",
            controller.state.value.hubParity.machineMetrics[r28Mac.id]?.latest,
        )

        // (b) P2-1 & P2-2: DetachedAgentWindowSlice projects activeDictationOwner & anyInlineDictationActive,
        // AND cross-surface stop/cancel/send with mismatched expectedOwner is strictly ignored!
        val r29SessionA = Session(machineId = r28Mac.id, sessionId = "r29-a", assistant = false, title = "Agent A", status = "idle")
        val r29SessionB = Session(machineId = r28Mac.id, sessionId = "r29-b", assistant = false, title = "Agent B", status = "idle")
        val r29SendGate = CompletableDeferred<MessageTransportResult>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r29", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult = r29SendGate.await()
            },
            composer = null,
            sessions = listOf(r29SessionA, r29SessionB),
        )
        val r29Gen = controller.currentLifecycleGenForTest()
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "hello", stateSeq = 50L),
            expectedHubGen = r29Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
        )
        val r29Tok = controller.state.value.voiceState.captureToken
        val sliceA = controller.state.value.toDetachedAgentWindowSlice(r29SessionA.key)
        val sliceB = controller.state.value.toDetachedAgentWindowSlice(r29SessionB.key)
        assertEquals(persona.spacepro.state.SpatialDictationOwner.DetachedAgent, sliceA.activeDictationOwner)
        assertEquals(persona.spacepro.state.SpatialDictationOwner.DetachedAgent, sliceA.toScopedUiState().activeDictationOwner)
        assertTrue("Other detached window slice must see anyInlineDictationActive=true", sliceB.anyInlineDictationActive)
        assertNull(sliceB.activeDictationOwner)
        // Mirrored Cockpit stop/cancel/send MUST NOT touch DetachedAgent-owned capture!
        controller.stopInlineDictation(
            sendNow = false,
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r29Gen,
            expectedCaptureToken = r29Tok,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        controller.cancelInlineDictation(
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r29Gen,
            expectedCaptureToken = r29Tok,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        controller.sendMessage(
            r29SessionA.key,
            "hello",
            expectedHubGen = r29Gen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        assertEquals(
            "Cockpit stop/cancel/send must NOT interrupt DetachedAgent-owned dictation",
            r29SessionA.key,
            controller.state.value.activeDictationSessionKey,
        )
        // Owning DetachedAgent cancel succeeds cleanly!
        controller.cancelInlineDictation(
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r29Gen,
            expectedCaptureToken = r29Tok,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
        )
        assertNull(controller.state.value.activeDictationSessionKey)

        // (c) P1: Failed earlier send completing AFTER inline dictation started on the same session must mark
        // the optimistic message Failed WITHOUT restoring stale text/photos into the active dictation composer!
        controller.sendMessage(r29SessionA.key, "earlier failed text", expectedHubGen = r29Gen)
        runCurrent()
        assertEquals("", controller.state.value.drafts[r29SessionA.key])
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "", stateSeq = 60L),
            expectedHubGen = r29Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        r29SendGate.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        assertEquals(
            "Failed earlier send must NOT inject stale text into an active dictation composer",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertTrue(
            "Failed earlier send must still mark its optimistic timeline entry Failed",
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().any {
                it.status == persona.spacepro.state.OptimisticStatus.Failed
            },
        )

        // Round 30 regressions:
        // (a) P2-1: A second detached Agent window (same DetachedAgent owner, different session) calling
        // startInlineDictation must return 0L and NEVER supersede/cancel the first session's active recording!
        val r30DummyCtx = android.content.ContextWrapper(null)
        controller.cancelVoiceListening()
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "First",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "still speaking", stateSeq = 70L),
            expectedHubGen = r29Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
        )
        assertEquals(
            "Second detached Agent window mic must NOT supersede active dictation in another session",
            0L,
            controller.startInlineDictation(
                r30DummyCtx,
                r29SessionB.key,
                expectedHubGen = r29Gen,
                owner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
            ),
        )
        assertEquals(r29SessionA.key, controller.state.value.activeDictationSessionKey)

        // (b) P2-3: Voice Orb startVoiceListening during ordinary Listening (not just pending explicit send!)
        // must NOT discard active inline dictation!
        controller.startVoiceListening(r30DummyCtx)
        assertEquals(
            "Voice Orb activation during ordinary inline Listening must preserve active inline dictation",
            r29SessionA.key,
            controller.state.value.activeDictationSessionKey,
        )

        // (c) P2-2: Mirrored Cockpit composer photo mutations (beginPhotoCapture / removePendingPhoto)
        // must be rejected while DetachedAgent owns active inline dictation on that session!
        val r30Photo = persona.spacepro.photo.PendingPhoto(
            id = "p-r30-1",
            name = "shot.jpg",
            localPath = "/tmp/shot.jpg",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/shot.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(r30Photo)),
            ),
        )
        controller.removePendingPhoto(
            r29SessionA.key,
            r30Photo.id,
            expectedHubGen = r29Gen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        assertEquals(
            "Mirrored Cockpit composer must NOT remove attachments while DetachedAgent owns dictation",
            1,
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().size,
        )
        assertNull(
            "Mirrored Cockpit composer must NOT begin photo capture while DetachedAgent owns dictation",
            controller.beginPhotoCapture(
                r29SessionA.key,
                expectedHubGen = r29Gen,
                expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
            ),
        )

        // (d) P1: allowedPhotoIds captured atomically under hubStorageLock before releasing dictation ownership
        // prevents foreign photos restored after finalization from being silently attached to the dictated send!
        controller.cancelVoiceListening()
        val r30CapturedRequests = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r30", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r30CapturedRequests += request
                    return MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r30Gen = controller.currentLifecycleGenForTest()
        val r30ForeignPhoto = persona.spacepro.photo.PendingPhoto(
            id = "p-foreign-restored",
            name = "foreign.jpg",
            localPath = "/tmp/foreign.jpg",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/foreign.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(r30ForeignPhoto)),
            ),
        )
        // Dispatch with allowedPhotoIds = emptySet() (simulating dictation finalized when 0 photos were staged,
        // before a failed send restored r30ForeignPhoto into pendingPhotos!).
        controller.sendMessageForTestWithAllowedPhotos(
            sessionKey = r29SessionA.key,
            rawText = "dictated text only",
            expectedHubGen = r30Gen,
            allowedPhotoIds = emptySet(),
        )
        advanceUntilIdle()
        assertEquals(1, r30CapturedRequests.size)
        assertEquals("dictated text only", r30CapturedRequests.single().text)
        assertEquals(
            "Foreign photo restored after dictation finalization must stay staged in pendingPhotos, NOT sent",
            listOf(r30ForeignPhoto.id),
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id },
        )

        // Round 31 regressions:
        // (a) P1: Failed photo send during inline dictation must NEVER permanently delete local photo or drop attachment recovery;
        // once inline dictation ends/sends/cancels, deferred photo recovers cleanly without leaking into the dictated send!
        controller.cancelVoiceListening()
        val r31FailGate = CompletableDeferred<MessageTransportResult>()
        val r31SentRequests = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r31", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r31SentRequests += request
                    return if (r31SentRequests.size == 1) r31FailGate.await() else MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA, r29SessionB),
        )
        val r31Gen = controller.currentLifecycleGenForTest()
        val r31PhotoFile = java.io.File.createTempFile("r31-photo-", ".jpg").apply {
            writeBytes(byteArrayOf(1, 2, 3, 4))
            deleteOnExit()
        }
        val r31Photo = persona.spacepro.photo.PendingPhoto(
            id = "p-r31-recover",
            name = "recover.jpg",
            localPath = r31PhotoFile.absolutePath,
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/recover.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(r31Photo)),
                drafts = mapOf(r29SessionA.key to "photo caption"),
            ),
        )
        // Start photo send (will hang on r31FailGate while moving photo into sendingPhotos and clearing composer).
        controller.sendMessage(r29SessionA.key, "photo caption", expectedHubGen = r31Gen)
        runCurrent()
        assertEquals(1, controller.state.value.sendingPhotos[r29SessionA.key].orEmpty().size)
        // Start inline dictation on the SAME session while photo send is still in flight.
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "fresh dictated message",
                stateSeq = 10L,
            ),
            expectedHubGen = r31Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val r31DictToken = controller.state.value.voiceState.captureToken
        assertTrue(r31DictToken > 0L)
        // Earlier photo send now fails with NotSent during active inline dictation!
        r31FailGate.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        assertTrue(
            "Local photo file must NOT be deleted when failed send is deferred during active inline dictation",
            r31PhotoFile.exists(),
        )
        assertTrue(
            "Deferred failed photo must NOT be injected into active dictation composer pendingPhotos while dictating",
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().isEmpty(),
        )
        // Stop-and-send: dictated send must NOT attach the deferred failed photo, AND after send finishes
        // the deferred failed photo + caption must recover back into pendingPhotos/drafts!
        controller.stopInlineDictation(
            sendNow = true,
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r31Gen,
            expectedCaptureToken = r31DictToken,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "fresh dictated message",
                captureToken = r31DictToken,
                stateSeq = 20L,
            ),
        )
        advanceUntilIdle()
        assertEquals(2, r31SentRequests.size)
        assertEquals(
            "Dictated send must contain ONLY the dictated text without the deferred failed photo",
            "fresh dictated message",
            r31SentRequests[1].text,
        )
        assertEquals(
            "Deferred failed photo must recover into pendingPhotos once dictation releases ownership",
            listOf(r31Photo.id),
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id },
        )
        assertTrue("Recovered photo file must still exist on disk", r31PhotoFile.exists())
        assertEquals(
            "Deferred failed caption must recover into now-empty draft after dictated send",
            "photo caption",
            controller.state.value.drafts[r29SessionA.key],
        )
        r31PhotoFile.delete()

        // (b) P2-2 + P2-3: Atomic single-critical-section ownership guarantees concurrent inline start & Voice Orb
        // activation can NEVER supersede or cancel an active inline capture!
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "Keep",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "speaking", stateSeq = 30L),
            expectedHubGen = r31Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val r31OwnerToken = controller.state.value.voiceState.captureToken
        assertTrue(r31OwnerToken > 0L)
        assertEquals(
            "Second inline start from another owner/session must fail atomically with 0L",
            0L,
            controller.startInlineDictation(
                context = r30DummyCtx,
                sessionKey = r29SessionB.key,
                expectedHubGen = r31Gen,
                owner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
            ),
        )
        controller.startVoiceListening(r30DummyCtx)
        assertEquals(r29SessionA.key, controller.state.value.activeDictationSessionKey)
        assertEquals(
            persona.spacepro.state.SpatialDictationOwner.Cockpit,
            controller.state.value.activeDictationOwner,
        )
        controller.cancelInlineDictation(
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r31Gen,
            expectedCaptureToken = r31OwnerToken,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )

        // (c) P2-5: Authoritative empty dashboard arriving BEFORE a newer in-flight 1h history request fails transiently
        // must clear expired sparkline points rather than leaving them visible!
        val r31Machine = Machine(id = "m-r31", name = "Studio R31", online = true)
        val r31ExpiredPts = listOf(MetricPoint(t = 1_700_000_100L, cpu = 42.0, load = 1.5))
        val r31SeedMetrics = MachineMetrics(
            machineId = r31Machine.id,
            online = true,
            latest = MetricSample(t = 1_700_000_100L, cpu = 42.0, load = 1.5),
            points = r31ExpiredPts,
        )
        val r31HistGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard(): MetricsDashboard = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory = r31HistGate.await()
        }
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r31Machine),
                hubParity = controller.state.value.hubParity.copy(
                    machineMetrics = mapOf(r31Machine.id to r31SeedMetrics),
                ),
                machineTelemetry = SpatialMachineTelemetryState(
                    historyByMachine = mapOf(
                        r31Machine.id to persona.spacepro.state.SpatialMachineHistoryState(
                            selectedRange = MetricRange.Hour,
                            points = r31ExpiredPts,
                        ),
                    ),
                ),
            ),
        )
        // Reserve older dashboard seq BEFORE starting newer 1h history load:
        val r31DashOrderSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.loadMachineMetricsHistory(r31Machine.id, MetricRange.Hour, expectedHubGen = r31Gen)
        runCurrent()
        // Older dashboard returns authoritative empty 1h points while newer 1h history is still pending:
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(
                r31Machine.id to MachineMetrics(
                    machineId = r31Machine.id,
                    online = true,
                    latest = MetricSample(t = 1_700_000_200L, cpu = 10.0, load = 0.5),
                    points = emptyList(),
                ),
            ),
            dashboardOrderSeq = r31DashOrderSeq,
        )
        // While 1h history is in flight, old points stay temporarily visible to avoid flicker:
        assertEquals(1, controller.state.value.hubParity.machineMetrics[r31Machine.id]?.points?.size)
        // Now the newer 1h history request fails with a transient error -> deferred empty clear MUST apply!
        r31HistGate.completeExceptionally(java.net.SocketTimeoutException("transient 1h timeout"))
        advanceUntilIdle()
        assertTrue(
            "Transient 1h failure after authoritative empty dashboard must clear expired Overview sparkline points",
            controller.state.value.hubParity.machineMetrics[r31Machine.id]?.points.orEmpty().isEmpty(),
        )
        assertTrue(
            "Transient 1h failure after authoritative empty dashboard must clear expired history chart points",
            controller.state.value.machineTelemetry.historyByMachine[r31Machine.id]?.points.orEmpty().isEmpty(),
        )
        assertNotNull(
            "Transient 1h failure must still report its error notice",
            controller.state.value.machineTelemetry.historyByMachine[r31Machine.id]?.error,
        )

        // Round 32 regressions:
        // (a) P1 + P2: Failed photo+caption send (NoReceipt) during dictation + stop-and-keep unrelated dictated text
        // must NOT discard caption or mix photo into dictated text, and once dictated text is sent & Accepted,
        // the original photo+caption restores AND retrying it reuses the ORIGINAL opId!
        controller.cancelVoiceListening()
        val r32FailGate = CompletableDeferred<MessageTransportResult>()
        val r32Requests = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r32", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r32Requests += request
                    return if (r32Requests.size == 1) r32FailGate.await() else MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r32Gen = controller.currentLifecycleGenForTest()
        val r32PhotoFile = java.io.File.createTempFile("r32-photo-", ".jpg").apply {
            writeBytes(byteArrayOf(5, 6, 7, 8))
            deleteOnExit()
        }
        val r32Photo = persona.spacepro.photo.PendingPhoto(
            id = "p-r32-idempotent",
            name = "idemp.jpg",
            localPath = r32PhotoFile.absolutePath,
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/idemp.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(r32Photo)),
                drafts = mapOf(r29SessionA.key to "original caption"),
            ),
        )
        controller.sendMessage(r29SessionA.key, "original caption", expectedHubGen = r32Gen)
        runCurrent()
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "unrelated dictated", stateSeq = 10L),
            expectedHubGen = r32Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val r32Tok = controller.state.value.voiceState.captureToken
        r32FailGate.complete(MessageTransportResult.NoReceipt)
        advanceUntilIdle()
        // Stop-and-keep (sendNow = false): composer holds "unrelated dictated" -> deferred photo+caption must wait!
        controller.stopInlineDictation(
            sendNow = false,
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r32Gen,
            expectedCaptureToken = r32Tok,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(status = VoiceCaptureStatus.Idle, isListening = false, finalTranscript = "unrelated dictated", captureToken = r32Tok, stateSeq = 20L),
        )
        advanceUntilIdle()
        assertEquals("unrelated dictated", controller.state.value.drafts[r29SessionA.key])
        assertTrue(
            "Deferred failed photo must NOT be mixed onto unrelated kept dictated draft",
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().isEmpty(),
        )
        // Send the unrelated dictated draft (Accepted) -> must NOT attach r32Photo, must restore original caption+photo,
        // and must NOT wipe original message's retry opId!
        controller.sendMessage(r29SessionA.key, "unrelated dictated", expectedHubGen = r32Gen)
        advanceUntilIdle()
        assertEquals(2, r32Requests.size)
        assertEquals("unrelated dictated", r32Requests[1].text)
        assertEquals("original caption", controller.state.value.drafts[r29SessionA.key])
        assertEquals(listOf(r32Photo.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        // Retry restored original photo+caption -> MUST reuse the exact original opId!
        controller.sendMessage(r29SessionA.key, "original caption", expectedHubGen = r32Gen)
        advanceUntilIdle()
        assertEquals(3, r32Requests.size)
        assertEquals(
            "Retrying restored deferred photo message after an unrelated Accepted send must reuse its original opId",
            r32Requests[0].opId,
            r32Requests[2].opId,
        )
        r32PhotoFile.delete()

        // (b) P2: Authoritative dashboard omitting a machine while a newer history request is pending must remove
        // metrics, loads, and history if that history request subsequently fails!
        val r32Machine = Machine(id = "m-r32-omit", name = "Omit Studio", online = true)
        val r32Pts = listOf(MetricPoint(t = 1_700_000_500L, cpu = 55.0, load = 2.0))
        val r32Sample = MetricSample(t = 1_700_000_500L, cpu = 55.0, load = 2.0)
        val r32HistGate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard(): MetricsDashboard = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory = r32HistGate.await()
        }
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r32Machine),
                hubParity = controller.state.value.hubParity.copy(
                    machineMetrics = mapOf(r32Machine.id to MachineMetrics(machineId = r32Machine.id, online = true, latest = r32Sample, points = r32Pts)),
                    machineLoads = mapOf(r32Machine.id to r32Sample),
                ),
                machineTelemetry = SpatialMachineTelemetryState(
                    historyByMachine = mapOf(
                        r32Machine.id to persona.spacepro.state.SpatialMachineHistoryState(
                            selectedRange = MetricRange.Hour,
                            points = r32Pts,
                        ),
                    ),
                ),
            ),
        )
        val r32OmitDashSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.loadMachineMetricsHistory(r32Machine.id, MetricRange.Hour, expectedHubGen = r32Gen)
        runCurrent()
        // Authoritative dashboard omits r32Machine while newer 1h history is pending -> temporarily preserved.
        controller.applyDashboardMetricsForTest(
            fullMetrics = emptyMap(),
            dashboardOrderSeq = r32OmitDashSeq,
        )
        assertNotNull(controller.state.value.hubParity.machineMetrics[r32Machine.id])
        // Pending history fails with timeout -> deferred omission MUST remove metrics, loads, and history!
        r32HistGate.completeExceptionally(java.net.SocketTimeoutException("omitted machine history timeout"))
        advanceUntilIdle()
        assertNull(
            "Deferred authoritative omission must clear obsolete machineMetrics when pending history fails",
            controller.state.value.hubParity.machineMetrics[r32Machine.id],
        )
        assertNull(
            "Deferred authoritative omission must clear obsolete machineLoads when pending history fails",
            controller.state.value.hubParity.machineLoads[r32Machine.id],
        )
        assertNull(
            "Deferred authoritative omission must clear obsolete historyByMachine when pending history fails",
            controller.state.value.machineTelemetry.historyByMachine[r32Machine.id],
        )

        // Round 33 regressions:
        // (a) P1 + P2: Consecutive send failures (A fails during dictation, B sends & restores A, then B fails)
        // must NEVER discard B's text or mix B's photo onto A's draft — B queues cleanly until A is sent!
        controller.cancelVoiceListening()
        val r33GateA = CompletableDeferred<MessageTransportResult>()
        val r33GateB = CompletableDeferred<MessageTransportResult>()
        val r33Requests = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r33", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r33Requests += request
                    return when (r33Requests.size) {
                        1 -> r33GateA.await()
                        2 -> r33GateB.await()
                        else -> MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r33Gen = controller.currentLifecycleGenForTest()
        val r33PhotoA = persona.spacepro.photo.PendingPhoto(
            id = "p-r33-a",
            name = "a.jpg",
            localPath = "",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/a.jpg"),
        )
        val r33PhotoB = persona.spacepro.photo.PendingPhoto(
            id = "p-r33-b",
            name = "b.jpg",
            localPath = "",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/b.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(r33PhotoA)),
                drafts = mapOf(r29SessionA.key to "msg A"),
            ),
        )
        controller.sendMessage(r29SessionA.key, "msg A", expectedHubGen = r33Gen)
        runCurrent()
        // Start inline dictation with photo B staged, fail A during dictation, then stop-and-send B!
        controller.seedTestStateForTest(
            controller.state.value.copy(pendingPhotos = mapOf(r29SessionA.key to listOf(r33PhotoB))),
        )
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "msg B", stateSeq = 10L),
            expectedHubGen = r33Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val r33Tok = controller.state.value.voiceState.captureToken
        r33GateA.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        controller.stopInlineDictation(
            sendNow = true,
            expectedSessionKey = r29SessionA.key,
            expectedHubGen = r33Gen,
            expectedCaptureToken = r33Tok,
            expectedOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(status = VoiceCaptureStatus.Idle, isListening = false, finalTranscript = "msg B", captureToken = r33Tok, stateSeq = 20L),
        )
        runCurrent()
        // Sending B immediately restored A into the composer!
        assertEquals("msg A", controller.state.value.drafts[r29SessionA.key])
        assertEquals(listOf(r33PhotoA.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        // Now B ALSO fails -> B must queue cleanly WITHOUT discarding "msg B" or mixing photo B onto A!
        r33GateB.complete(MessageTransportResult.NoReceipt)
        advanceUntilIdle()
        assertEquals("msg A", controller.state.value.drafts[r29SessionA.key])
        assertEquals(
            "Failing B while A occupies composer must NOT mix photo B onto A",
            listOf(r33PhotoA.id),
            controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id },
        )
        // Sending A empties composer -> B pops cleanly with BOTH its text and photo B!
        controller.sendMessage(r29SessionA.key, "msg A", expectedHubGen = r33Gen)
        advanceUntilIdle()
        assertEquals("msg B", controller.state.value.drafts[r29SessionA.key])
        assertEquals(listOf(r33PhotoB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })

        // (b) P2: Late delivered receipt clears queued deferred entry so already-delivered message is never restored!
        val r33LateGate = CompletableDeferred<MessageTransportResult>()
        val r33LateReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r33-late", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r33LateReqs += request
                    return r33LateGate.await()
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r33LateGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "late receipt text", expectedHubGen = r33LateGen)
        runCurrent()
        controller.updateDraft(r29SessionA.key, "newer draft", expectedHubGen = r33LateGen)
        r33LateGate.complete(MessageTransportResult.NoReceipt)
        advanceUntilIdle()
        // Late delivered event arrives for the deferred NoReceipt message:
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = r33LateReqs.single().clientMessageId,
                state = "delivered",
                at = "2026-12-19T00:00:00Z",
            ),
            expectedHubGen = r33LateGen,
        )
        // Clearing newer draft must NOT resurrect the already-delivered message!
        controller.updateDraft(r29SessionA.key, "", expectedHubGen = r33LateGen)
        assertEquals(
            "Late delivered receipt must purge deferred recovery entry so delivered message never returns to composer",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )

        // (c) P2: Deferred global dashboard 404 (metricsUnsupported=true) suppressed by a newer in-flight history
        // request must apply once that history request fails!
        val r33Mac = Machine(id = "m-r33-404", name = "Studio 404", online = true)
        val r33Pts = listOf(MetricPoint(t = 1_700_000_900L, cpu = 33.0, load = 1.2))
        val r33Sample = MetricSample(t = 1_700_000_900L, cpu = 33.0, load = 1.2)
        val r33Hist404Gate = CompletableDeferred<MetricsHistory>()
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard(): MetricsDashboard = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory = r33Hist404Gate.await()
        }
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r33Mac),
                hubParity = controller.state.value.hubParity.copy(
                    machineMetrics = mapOf(r33Mac.id to MachineMetrics(machineId = r33Mac.id, online = true, latest = r33Sample, points = r33Pts)),
                    machineLoads = mapOf(r33Mac.id to r33Sample),
                ),
                machineTelemetry = SpatialMachineTelemetryState(
                    metricsUnsupported = false,
                    historyByMachine = mapOf(
                        r33Mac.id to persona.spacepro.state.SpatialMachineHistoryState(
                            selectedRange = MetricRange.Hour,
                            points = r33Pts,
                        ),
                    ),
                ),
            ),
        )
        val r33Dash404Seq = controller.startDashboardMetricsOrderSeqForTest()
        controller.loadMachineMetricsHistory(r33Mac.id, MetricRange.Hour, expectedHubGen = r33LateGen)
        runCurrent()
        // Dashboard 404 arrives while newer 1h history is pending -> suppressed temporarily.
        controller.applyDashboardMetricsForTest(
            fullMetrics = null,
            metricsUnsupported = true,
            dashboardOrderSeq = r33Dash404Seq,
        )
        assertFalse(controller.state.value.machineTelemetry.metricsUnsupported)
        // Newer 1h history fails transiently -> deferred global 404 MUST now apply and clear stale metrics!
        r33Hist404Gate.completeExceptionally(java.net.SocketTimeoutException("history timeout after 404"))
        advanceUntilIdle()
        assertTrue(
            "Deferred dashboard 404 must apply once all newer in-flight history requests fail",
            controller.state.value.machineTelemetry.metricsUnsupported,
        )
        assertTrue(controller.state.value.hubParity.machineMetrics.isEmpty())
        assertTrue(controller.state.value.hubParity.machineLoads.isEmpty())
        assertTrue(controller.state.value.machineTelemetry.historyByMachine.isEmpty())

        // Round 34 regressions (SpatialMessageSendCoordinator):
        // (a) P1: Stale Send callback carrying prior message A's text after sending A restored queued message B
        // (with photo B) must be rejected and NEVER mix A's text with B's photo or erase B's draft!
        val r34Reqs = mutableListOf<MessageRequest>()
        val r34Gate1 = CompletableDeferred<MessageTransportResult>()
        val r34Gate2 = CompletableDeferred<MessageTransportResult>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r34", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r34Reqs += request
                    return when (r34Reqs.size) {
                        1 -> r34Gate1.await()
                        2 -> r34Gate2.await()
                        else -> MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r34Gen = controller.currentLifecycleGenForTest()
        val r34PhotoB = persona.spacepro.photo.PendingPhoto(
            id = "p-r34-b",
            name = "b.jpg",
            localPath = "",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/r34-b.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                drafts = mapOf(r29SessionA.key to "msg B"),
                pendingPhotos = mapOf(r29SessionA.key to listOf(r34PhotoB)),
            ),
        )
        controller.sendMessage(r29SessionA.key, "msg B", expectedHubGen = r34Gen)
        runCurrent()
        // While B is in flight, stage A and let B fail -> B queues behind A!
        controller.updateDraft(r29SessionA.key, "msg A", expectedHubGen = r34Gen)
        r34Gate1.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        // Sending A restores B ("msg B" + photo B) into composer!
        controller.sendMessage(r29SessionA.key, "msg A", expectedHubGen = r34Gen)
        r34Gate2.complete(MessageTransportResult.Accepted)
        advanceUntilIdle()
        assertEquals("msg B", controller.state.value.drafts[r29SessionA.key])
        assertEquals(listOf(r34PhotoB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        // Stale UI Send callback carrying "msg A" fires -> MUST be rejected cleanly!
        val beforeStaleCount = r34Reqs.size
        controller.sendMessage(r29SessionA.key, "msg A", expectedHubGen = r34Gen)
        advanceUntilIdle()
        assertEquals("Stale Send callback carrying A's text must NOT dispatch against restored B", beforeStaleCount, r34Reqs.size)
        assertEquals("msg B", controller.state.value.drafts[r29SessionA.key])
        assertEquals(listOf(r34PhotoB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })

        // (b) P2-2: Overlapping identical retries claim distinct FIFO opIds ([A, B, A, B]) with zero stranded IDs!
        val r34DupGates = List(4) { CompletableDeferred<MessageTransportResult>() }
        val r34DupReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r34-dup", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    val idx = r34DupReqs.size
                    r34DupReqs += request
                    return r34DupGates[idx].await()
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r34DupGen = controller.currentLifecycleGenForTest()
        assertTrue(
            "Precondition: switching hubScope must clear prior test's staged photos so both messages carry identical text-only payloads",
            controller.state.value.pendingPhotos[r29SessionA.key].isNullOrEmpty(),
        )
        controller.sendMessage(r29SessionA.key, "same text", expectedHubGen = r34DupGen)
        controller.sendMessage(r29SessionA.key, "same text", expectedHubGen = r34DupGen)
        runCurrent()
        assertEquals("same text", r34DupReqs[0].text)
        assertEquals("same text", r34DupReqs[1].text)
        r34DupGates[0].complete(MessageTransportResult.NoReceipt)
        r34DupGates[1].complete(MessageTransportResult.NoReceipt)
        advanceUntilIdle()
        // First retry restores second queued identical message immediately -> send both overlapping!
        controller.sendMessage(r29SessionA.key, "same text", expectedHubGen = r34DupGen)
        controller.sendMessage(r29SessionA.key, "same text", expectedHubGen = r34DupGen)
        runCurrent()
        assertEquals(4, r34DupReqs.size)
        assertEquals("same text", r34DupReqs[2].text)
        assertEquals("same text", r34DupReqs[3].text)
        assertEquals(r34DupReqs[0].opId, r34DupReqs[2].opId)
        assertEquals(r34DupReqs[1].opId, r34DupReqs[3].opId)
        assertTrue(r34DupReqs[0].opId != r34DupReqs[1].opId)
        r34DupGates[2].complete(MessageTransportResult.Accepted)
        r34DupGates[3].complete(MessageTransportResult.Accepted)
        advanceUntilIdle()
        assertEquals("Zero retry opIds may remain stranded after both overlapping retries succeed", 0, controller.retryOpIdCountForTest())

        // (c) P2-3 + P2-4 + P2-5: Delivery receipt clears an ALREADY-RESTORED draft from composer, transport exception
        // never overrides an earlier delivered receipt, and whitespace-only draft never discards failed text!
        val r34ReceiptGate = CompletableDeferred<MessageTransportResult>()
        val r34ReceiptReqs = mutableListOf<MessageRequest>()
        var r34ThrowNext = false
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r34-rec", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r34ReceiptReqs += request
                    if (r34ThrowNext) {
                        r34ReceiptGate.await()
                        throw java.io.IOException("late transport drop")
                    }
                    return MessageTransportResult.NoReceipt
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r34RecGen = controller.currentLifecycleGenForTest()
        // Whitespace-only draft must NOT discard failed text ("recovered over spaces")!
        controller.sendMessage(r29SessionA.key, "recovered over spaces", expectedHubGen = r34RecGen)
        controller.updateDraft(r29SessionA.key, "   ", expectedHubGen = r34RecGen)
        advanceUntilIdle()
        assertEquals(
            "Whitespace-only draft must NOT discard failed message text",
            "recovered over spaces",
            controller.state.value.drafts[r29SessionA.key],
        )
        // Late delivered receipt arrives AFTER the message was ALREADY restored into the composer -> clears composer!
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = r34ReceiptReqs[0].clientMessageId,
                state = "delivered",
                at = "2026-12-19T00:00:00Z",
            ),
            expectedHubGen = r34RecGen,
        )
        assertEquals(
            "Late delivered receipt must clear already-restored draft from composer so it is no longer sendable",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        // Delivered event followed by transport exception must keep OptimisticStatus.Delivered and NOT restore text!
        r34ThrowNext = true
        controller.sendMessage(r29SessionA.key, "delivered before io drop", expectedHubGen = r34RecGen)
        runCurrent()
        val deliveredMsgId = r34ReceiptReqs[1].clientMessageId
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = deliveredMsgId,
                state = "delivered",
                at = "2026-12-19T00:00:01Z",
            ),
            expectedHubGen = r34RecGen,
        )
        r34ReceiptGate.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        assertEquals(
            "Transport exception after authoritative delivered receipt must NOT downgrade optimistic status to Failed",
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().first { it.clientMessageId == deliveredMsgId }.status,
        )
        assertEquals(
            "Transport exception after authoritative delivered receipt must NOT restore delivered text into composer",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )

        // Round 35 regressions (1 P1 + 7 P2):
        // (1) P1: Photo-only A (empty caption) + deferred photo-only B (empty caption): replaying A's UI Send
        // callback (allowedPhotoIds={A}, expectedComposerGen=genA) after sending A restores B MUST NOT dispatch B!
        val r35PhotoReqs = mutableListOf<MessageRequest>()
        val r35PhotoGate1 = CompletableDeferred<MessageTransportResult>()
        val r35PhotoGate2 = CompletableDeferred<MessageTransportResult>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-photo", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r35PhotoReqs += request
                    return when (r35PhotoReqs.size) {
                        1 -> r35PhotoGate1.await()
                        2 -> r35PhotoGate2.await()
                        else -> MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35PhotoGen = controller.currentLifecycleGenForTest()
        val photoOnlyA = persona.spacepro.photo.PendingPhoto(
            id = "p-r35-a",
            name = "a.jpg",
            localPath = "",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/r35-a.jpg"),
        )
        val photoOnlyB = persona.spacepro.photo.PendingPhoto(
            id = "p-r35-b",
            name = "b.jpg",
            localPath = "",
            state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/r35-b.jpg"),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                drafts = mapOf(r29SessionA.key to ""),
                pendingPhotos = mapOf(r29SessionA.key to listOf(photoOnlyB)),
            ),
        )
        controller.sendMessage(r29SessionA.key, "", expectedHubGen = r35PhotoGen)
        runCurrent()
        // Stage photo-only A while B fails -> B queues behind A!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(photoOnlyA)),
            ),
        )
        r35PhotoGate1.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        val composerGenForA = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        // Send A with its rendered frame's allowedPhotoIds & composerGen -> restores B and bumps composerGen!
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "",
            expectedHubGen = r35PhotoGen,
            allowedPhotoIds = setOf(photoOnlyA.id),
            expectedComposerGen = composerGenForA,
        )
        r35PhotoGate2.complete(MessageTransportResult.Accepted)
        advanceUntilIdle()
        assertEquals(listOf(photoOnlyB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        val composerGenForB = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        assertTrue("Restoring photo B must advance composerGenerations", composerGenForB > composerGenForA)
        // Replay A's stale UI Send callback -> MUST be rejected (0 extra sends)!
        val reqsBeforeReplay = r35PhotoReqs.size
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "",
            expectedHubGen = r35PhotoGen,
            allowedPhotoIds = setOf(photoOnlyA.id),
            expectedComposerGen = composerGenForA,
        )
        advanceUntilIdle()
        assertEquals("Replaying stale photo-only A Send callback must NOT dispatch restored photo B", reqsBeforeReplay, r35PhotoReqs.size)
        assertEquals(listOf(photoOnlyB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        // Deliberate send with B's frame succeeds:
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "",
            expectedHubGen = r35PhotoGen,
            allowedPhotoIds = setOf(photoOnlyB.id),
            expectedComposerGen = composerGenForB,
        )
        advanceUntilIdle()
        assertEquals(reqsBeforeReplay + 1, r35PhotoReqs.size)
        assertTrue(r35PhotoReqs.last().text.contains("/remote/r35-b.jpg"))

        // (2) P2-2: Stale Send callback after late receipt cleared restored "hello" must NOT resend "hello",
        // while manually retyping "hello" via updateDraft DOES send cleanly!
        val r35ReceiptReqs = mutableListOf<MessageRequest>()
        var r35FailNext = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-stale-rec", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r35ReceiptReqs += request
                    return if (r35FailNext) {
                        r35FailNext = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35RecGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "hello", expectedHubGen = r35RecGen)
        advanceUntilIdle()
        assertEquals("hello", controller.state.value.drafts[r29SessionA.key])
        val genBeforeReceipt = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = r35ReceiptReqs[0].clientMessageId,
                state = "delivered",
                at = "2026-12-19T00:00:02Z",
            ),
            expectedHubGen = r35RecGen,
        )
        assertEquals("", controller.state.value.drafts[r29SessionA.key])
        // Both stale UI callback (old composerGen) AND stale direct sendMessage("hello") must be rejected!
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "hello",
            expectedHubGen = r35RecGen,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = genBeforeReceipt,
        )
        controller.sendMessage(r29SessionA.key, "hello", expectedHubGen = r35RecGen)
        advanceUntilIdle()
        assertEquals("Stale Send callbacks after late receipt cleared composer must NOT resend hello", 1, r35ReceiptReqs.size)
        // Manually typing "hello" again succeeds with a fresh opId:
        controller.updateDraft(r29SessionA.key, "hello", expectedHubGen = r35RecGen)
        controller.sendMessage(r29SessionA.key, "hello", expectedHubGen = r35RecGen)
        advanceUntilIdle()
        assertEquals(2, r35ReceiptReqs.size)
        assertTrue(r35ReceiptReqs[1].opId != r35ReceiptReqs[0].opId)

        // (3) P2-3 & P2-4: Dictating into restored draft enables ordinary Send, AND late receipt during inline
        // dictation anchored on a restored draft clears dictationBaseDraft (no cancel resurrection / no resend)!
        val r35DictReqs = mutableListOf<MessageRequest>()
        var r35DictReturnNoReceipt = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-dict", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r35DictReqs += request
                    return if (r35DictReturnNoReceipt) MessageTransportResult.NoReceipt else MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35DictGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "hello", expectedHubGen = r35DictGen)
        advanceUntilIdle()
        assertEquals("hello", controller.state.value.drafts[r29SessionA.key])
        // Dictate "world" into restored "hello" and keep (sendNow=false):
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "hello",
            voice = VoiceOrbState(
                status = VoiceCaptureStatus.Listening,
                isListening = true,
                partialTranscript = "world",
            ),
            expectedHubGen = r35DictGen,
        )
        val dictTok1 = controller.state.value.voiceState.captureToken
        controller.stopInlineDictation(sendNow = false, expectedSessionKey = r29SessionA.key, expectedHubGen = r35DictGen, expectedCaptureToken = dictTok1)
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "world",
                captureToken = dictTok1,
                stateSeq = 2L,
            ),
        )
        advanceUntilIdle()
        assertEquals("hello world", controller.state.value.drafts[r29SessionA.key])
        r35DictReturnNoReceipt = false
        controller.sendMessage(r29SessionA.key, "hello world", expectedHubGen = r35DictGen)
        advanceUntilIdle()
        assertEquals("Ordinary Send after dictating into restored draft must succeed", 2, r35DictReqs.size)
        assertEquals("hello world", r35DictReqs[1].text)

        // P2-4: Restored "old" -> start inline dictation -> late delivered receipt -> cancel & stop-and-send must NOT resurrect/resend "old"!
        r35DictReturnNoReceipt = true
        controller.sendMessage(r29SessionA.key, "old", expectedHubGen = r35DictGen)
        advanceUntilIdle()
        val oldMsgId = r35DictReqs.last().clientMessageId
        assertEquals("old", controller.state.value.drafts[r29SessionA.key])
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "old",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true),
            expectedHubGen = r35DictGen,
        )
        val dictTok2 = controller.state.value.voiceState.captureToken
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = oldMsgId,
                state = "delivered",
                at = "2026-12-19T00:00:03Z",
            ),
            expectedHubGen = r35DictGen,
        )
        assertEquals("", controller.state.value.drafts[r29SessionA.key])
        controller.cancelInlineDictation(expectedSessionKey = r29SessionA.key, expectedHubGen = r35DictGen, expectedCaptureToken = dictTok2)
        assertEquals("Canceling inline dictation after receipt cleared restored draft must NOT resurrect old text", "", controller.state.value.drafts[r29SessionA.key])

        // Also test pending stop-and-send with empty transcript after late receipt clears restored draft:
        controller.sendMessage(r29SessionA.key, "old2", expectedHubGen = r35DictGen)
        advanceUntilIdle()
        val old2MsgId = r35DictReqs.last().clientMessageId
        val reqsBeforeStopAndSend = r35DictReqs.size
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "old2",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true),
            expectedHubGen = r35DictGen,
        )
        val dictTok3 = controller.state.value.voiceState.captureToken
        controller.stopInlineDictation(sendNow = true, expectedSessionKey = r29SessionA.key, expectedHubGen = r35DictGen, expectedCaptureToken = dictTok3)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = old2MsgId,
                state = "delivered",
                at = "2026-12-19T00:00:04Z",
            ),
            expectedHubGen = r35DictGen,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "",
                captureToken = dictTok3,
                stateSeq = 3L,
            ),
        )
        advanceUntilIdle()
        assertEquals("Pending stop-and-send with empty transcript after receipt cleared restored draft must NOT resend old2", reqsBeforeStopAndSend, r35DictReqs.size)

        // (4) P2-5: Identical messages with different failure outcomes (A throws IOException, B gets NoReceipt):
        // retrying restored A must NOT claim B's queued retryOpId!
        val r35MixedGates = List(4) { CompletableDeferred<MessageTransportResult>() }
        val r35MixedReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-mixed", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    val idx = r35MixedReqs.size
                    r35MixedReqs += request
                    return if (idx == 0) {
                        r35MixedGates[0].await()
                        throw java.io.IOException("A transport error")
                    } else {
                        r35MixedGates[idx].await()
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35MixGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "dup", expectedHubGen = r35MixGen)
        controller.sendMessage(r29SessionA.key, "dup", expectedHubGen = r35MixGen)
        runCurrent()
        val idA = r35MixedReqs[0].opId
        val idB = r35MixedReqs[1].opId
        r35MixedGates[0].complete(MessageTransportResult.NotSent) // triggers IOException for A -> activeRestored(reusable=false)
        advanceUntilIdle()
        r35MixedGates[1].complete(MessageTransportResult.NoReceipt) // B -> deferredRestores(reusable=true) + retryOpIds=[idB]
        advanceUntilIdle()
        // Retrying restored A must mint a FRESH opId (NOT claim idB!) and restore B into composer:
        controller.sendMessage(r29SessionA.key, "dup", expectedHubGen = r35MixGen)
        runCurrent()
        assertEquals(3, r35MixedReqs.size)
        assertTrue("Retrying HubError-restored A must NOT steal NoReceipt-queued B's opId", r35MixedReqs[2].opId != idB)
        assertTrue("Retrying HubError-restored A must mint a fresh opId", r35MixedReqs[2].opId != idA)
        // B is now restored in composer; late delivery receipt for B clears B cleanly without touching A:
        assertEquals("dup", controller.state.value.drafts[r29SessionA.key])
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = idB,
                state = "delivered",
                at = "2026-12-19T00:00:05Z",
            ),
            expectedHubGen = r35MixGen,
        )
        assertEquals("", controller.state.value.drafts[r29SessionA.key])
        assertEquals(0, controller.retryOpIdCountForTest())
        r35MixedGates[2].complete(MessageTransportResult.Accepted)
        advanceUntilIdle()

        // (5) P2-6 & P2-7: Stub cancellation after authoritative delivery receipt preserves Delivered & retry=0,
        // AND late Held transport result never downgrades OptimisticStatus.Delivered!
        val r35DeliveredReqs = mutableListOf<MessageRequest>()
        val r35HeldGate = CompletableDeferred<MessageTransportResult>()
        var r35ReturnNoReceiptFirst = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-deliv", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r35DeliveredReqs += request
                    return if (r35ReturnNoReceiptFirst) {
                        r35ReturnNoReceiptFirst = false
                        MessageTransportResult.NoReceipt
                    } else {
                        r35HeldGate.await()
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35DelivGen = controller.currentLifecycleGenForTest()
        // First send gets NoReceipt -> restored into composer with retryOpId queued:
        controller.sendMessage(r29SessionA.key, "stub race", expectedHubGen = r35DelivGen)
        advanceUntilIdle()
        val stubRaceId = r35DeliveredReqs[0].clientMessageId
        // Retry starts (coroutine NOT yet executed before runCurrent!), then receipt arrives AND session genuinely converts to a read-only Swarm stub!
        controller.sendMessage(r29SessionA.key, "stub race", expectedHubGen = r35DelivGen)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = stubRaceId,
                state = "delivered",
                at = "2026-12-19T00:00:06Z",
            ),
            expectedHubGen = r35DelivGen,
        )
        // Drop the authoritative row first so openWorkerSessionWithGenForTest actually creates a read-only Swarm stub!
        controller.reconcileLiveSnapshotForTest(sessions = emptyList())
        controller.openWorkerSessionWithGenForTest(r29SessionA.key, "Read-only stub", r35DelivGen)
        assertTrue(
            "Precondition: session must actually be a read-only Swarm stub before dispatch runs",
            persona.spacepro.state.SpatialSwarmBoardModel.isReadOnlySwarmStub(
                controller.state.value.sessions.firstOrNull { it.key == r29SessionA.key },
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Stub cancellation after delivered receipt must NOT send again",
            1,
            r35DeliveredReqs.size,
        )
        assertEquals(
            "Stub cancellation after delivered receipt must NOT restore draft",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertEquals(
            "Stub cancellation after delivered receipt must NOT requeue retryOpId",
            0,
            controller.retryOpIdCountForTest(),
        )
        assertEquals(
            "Stub cancellation after delivered receipt must preserve Delivered optimistic bubble",
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().first { it.clientMessageId == stubRaceId }.status,
        )
        // P2-7: Promote session back to writable, send a fresh message, receive delivered receipt, then resolve Held!
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r35-held", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r35DeliveredReqs += request
                    return r35HeldGate.await()
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r35HeldGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "held after delivered", expectedHubGen = r35HeldGen)
        runCurrent()
        val heldRaceId = r35DeliveredReqs.last().clientMessageId
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = heldRaceId,
                state = "delivered",
                at = "2026-12-19T00:00:07Z",
            ),
            expectedHubGen = r35HeldGen,
        )
        r35HeldGate.complete(MessageTransportResult.Held)
        advanceUntilIdle()
        assertEquals(
            "Late Held transport result must NEVER downgrade OptimisticStatus.Delivered",
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().first { it.clientMessageId == heldRaceId }.status,
        )

        // (6) P2-8: Dashboard 404 followed by partial 503 replay of identical cached MachineMetrics instance
        // must NOT resurrect cleared telemetry!
        val r35CachedSample = MetricSample(t = 5000L, cpu = 62.0, load = 4.2)
        val r35CachedMetrics = MachineMetrics(
            machineId = "m-r35",
            online = true,
            latest = r35CachedSample,
            points = listOf(MetricPoint(t = 5000L, cpu = 62.0)),
        )
        val r35Seq1 = controller.startDashboardMetricsOrderSeqForTest()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf("m-r35" to r35CachedMetrics),
            dashboardOrderSeq = r35Seq1,
        )
        assertEquals(62.0, controller.state.value.hubParity.machineLoads["m-r35"]?.cpu)
        // Authoritative 404 clears telemetry & resets HTTP fallback cache while keeping seen-instance identity tracking:
        val r35Seq2 = controller.startDashboardMetricsOrderSeqForTest()
        controller.applyDashboardMetricsForTest(
            fullMetrics = null,
            dashboardOrderSeq = r35Seq2,
            metricsUnsupported = true,
        )
        assertTrue(controller.state.value.hubParity.machineLoads.isEmpty())
        assertTrue(controller.state.value.machineTelemetry.metricsUnsupported)
        // Subsequent partial 503 replays the IDENTICAL cached r35CachedMetrics instance -> MUST NOT resurrect load!
        val r35Seq3 = controller.startDashboardMetricsOrderSeqForTest()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf("m-r35" to r35CachedMetrics),
            dashboardOrderSeq = r35Seq3,
        )
        assertNull(
            "Dashboard 404 followed by cached-instance 503 replay must NEVER resurrect cleared telemetry",
            controller.state.value.hubParity.machineLoads["m-r35"],
        )
        assertTrue(
            "Cached-only dashboard 503 replay after authoritative 404 must keep metricsUnsupported=true",
            controller.state.value.machineTelemetry.metricsUnsupported,
        )

        // Round 36 regressions (2 P1 + 5 P2):
        // (1) P1-1: DetachedAgentWindowSlice projects composerGenerations so detached window sends succeed after gen advances!
        val r36Reqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-detached", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36Reqs += request
                    return MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r36Gen = controller.currentLifecycleGenForTest()
        controller.updateDraft(r29SessionA.key, "first detached", expectedHubGen = r36Gen)
        val detachedSlice1 = controller.state.value.toDetachedAgentWindowSlice(r29SessionA.key).toScopedUiState()
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = detachedSlice1.drafts[r29SessionA.key].orEmpty(),
            expectedHubGen = r36Gen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = detachedSlice1.composerGenerations[r29SessionA.key] ?: 0L,
        )
        advanceUntilIdle()
        assertEquals(1, r36Reqs.size)
        controller.updateDraft(r29SessionA.key, "second detached", expectedHubGen = r36Gen)
        val detachedSlice2 = controller.state.value.toDetachedAgentWindowSlice(r29SessionA.key).toScopedUiState()
        assertTrue(
            "DetachedAgentWindowSlice must project bumped composerGenerations into scoped state",
            (detachedSlice2.composerGenerations[r29SessionA.key] ?: 0L) > 0L,
        )
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = detachedSlice2.drafts[r29SessionA.key].orEmpty(),
            expectedHubGen = r36Gen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.DetachedAgent,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = detachedSlice2.composerGenerations[r29SessionA.key] ?: 0L,
        )
        advanceUntilIdle()
        assertEquals("Second send from detached Agent window must succeed with projected composerGen", 2, r36Reqs.size)
        assertEquals("second detached", r36Reqs[1].text)

        // (2) P1-2: Stale photo A Send callback arriving AFTER photo B restored & same-owner inline dictation started
        // must be rejected BEFORE interceptActiveInlineSend (never dispatching B via stop-and-send)!
        val r36DictPhotoGate = CompletableDeferred<MessageTransportResult>()
        val r36DictPhotoReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-dict-photo", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36DictPhotoReqs += request
                    return if (r36DictPhotoReqs.size == 1) r36DictPhotoGate.await() else MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r36DictPhotoGen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(photoOnlyB)),
            ),
        )
        controller.sendMessage(r29SessionA.key, "", expectedHubGen = r36DictPhotoGen)
        runCurrent()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                pendingPhotos = mapOf(r29SessionA.key to listOf(photoOnlyA)),
            ),
        )
        r36DictPhotoGate.complete(MessageTransportResult.NotSent)
        advanceUntilIdle()
        val genForPhotoA = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "",
            expectedHubGen = r36DictPhotoGen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
            allowedPhotoIds = setOf(photoOnlyA.id),
            expectedComposerGen = genForPhotoA,
        )
        advanceUntilIdle()
        assertEquals(listOf(photoOnlyB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
        // Start same-owner inline dictation on restored photo B, then replay A's stale Send callback!
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true),
            expectedHubGen = r36DictPhotoGen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val dictTokenB = controller.state.value.voiceState.captureToken
        val sentBeforeStaleDictSend = r36DictPhotoReqs.size
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "",
            expectedHubGen = r36DictPhotoGen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
            allowedPhotoIds = setOf(photoOnlyA.id),
            expectedComposerGen = genForPhotoA,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "",
                captureToken = dictTokenB,
                stateSeq = 2L,
            ),
        )
        advanceUntilIdle()
        assertEquals(
            "Stale photo-A Send callback during inline dictation on restored photo B must NOT trigger stop-and-send for B",
            sentBeforeStaleDictSend,
            r36DictPhotoReqs.size,
        )
        assertEquals(listOf(photoOnlyB.id), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })

        // (3) P2-3: Stale UI text-only Send callback carrying "hello" after draft was edited to "hello world"
        // must be rejected (neither sending truncated "hello" nor wiping "hello world")!
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-stale-text", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36Reqs += request
                    return MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r36TextGen = controller.currentLifecycleGenForTest()
        controller.updateDraft(r29SessionA.key, "hello", expectedHubGen = r36TextGen)
        val genBeforeEdit = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.updateDraft(r29SessionA.key, "hello world", expectedHubGen = r36TextGen)
        val countBeforeStaleText = r36Reqs.size
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "hello",
            expectedHubGen = r36TextGen,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = genBeforeEdit,
        )
        advanceUntilIdle()
        assertEquals("Stale UI Send carrying outdated text must NOT send", countBeforeStaleText, r36Reqs.size)
        assertEquals("Stale UI Send carrying outdated text must NOT clear newer draft", "hello world", controller.state.value.drafts[r29SessionA.key])

        // (4) P2-4: Opening and canceling camera capture on a restored draft must preserve late-receipt reconciliation!
        val r36CamReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-cam", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36CamReqs += request
                    return MessageTransportResult.NoReceipt
                }
            },
            composer = object : persona.core.contracts.api.ChatComposerService {
                override val deliveries: StateFlow<Map<String, persona.core.contracts.api.ComposerDelivery>> = MutableStateFlow(emptyMap())
                override suspend fun upload(session: persona.core.contracts.SessionKey, name: String, file: java.io.File): String = "/remote/$name"
                override suspend fun interrupt(session: persona.core.contracts.SessionKey) = Unit
                override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): persona.core.contracts.api.ComposerDelivery =
                    error("unused")
            },
            sessions = listOf(r29SessionA),
        )
        val r36CamGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "cam cancel draft", expectedHubGen = r36CamGen)
        advanceUntilIdle()
        val camDraftId = r36CamReqs[0].clientMessageId
        assertEquals("cam cancel draft", controller.state.value.drafts[r29SessionA.key])
        val capPhotoId = controller.beginPhotoCapture(r29SessionA.key, expectedHubGen = r36CamGen)
        assertNotNull(capPhotoId)
        controller.onPhotoCaptureFailed(r29SessionA.key, capPhotoId!!, persona.spacepro.photo.PhotoFailure.Cancelled)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = camDraftId,
                state = "delivered",
                at = "2026-12-19T00:00:08Z",
            ),
            expectedHubGen = r36CamGen,
        )
        assertEquals(
            "Canceling camera capture must NOT disable late-receipt cleanup of restored draft",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )

        // (5) P2-5: Restored quick prompt (withComposer=false) after NoReceipt preserves retry opId idempotency!
        val r36QuickReqs = mutableListOf<MessageRequest>()
        var r36QuickFail = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-quick", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36QuickReqs += request
                    return if (r36QuickFail) {
                        r36QuickFail = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r36QuickGen = controller.currentLifecycleGenForTest()
        controller.sendQuickPrompt(r29SessionA.key, "Summarize status", expectedHubGen = r36QuickGen)
        advanceUntilIdle()
        assertEquals("Summarize status", controller.state.value.drafts[r29SessionA.key])
        val quickOpId = r36QuickReqs[0].opId
        controller.sendMessage(r29SessionA.key, "Summarize status", expectedHubGen = r36QuickGen)
        advanceUntilIdle()
        assertEquals(2, r36QuickReqs.size)
        assertEquals(
            "Retrying restored quick prompt after NoReceipt must reuse its original opId for idempotency",
            quickOpId,
            r36QuickReqs[1].opId,
        )
        assertEquals(0, controller.retryOpIdCountForTest())

        // (6) P2-6: Delayed "processing" receipt arriving AFTER "delivered" must NOT downgrade Delivered
        // or let subsequent NoReceipt restore the already-delivered message!
        val r36LateProcGate = CompletableDeferred<MessageTransportResult>()
        val r36LateProcReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r36-late-proc", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r36LateProcReqs += request
                    return r36LateProcGate.await()
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r36ProcGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "monotonic delivered", expectedHubGen = r36ProcGen)
        runCurrent()
        val procId = r36LateProcReqs[0].clientMessageId
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = procId,
                state = "delivered",
                at = "2026-12-19T00:00:09Z",
            ),
            expectedHubGen = r36ProcGen,
        )
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = procId,
                state = "processing",
                at = "2026-12-19T00:00:10Z",
            ),
            expectedHubGen = r36ProcGen,
        )
        assertEquals(
            "Delayed processing event must NEVER downgrade OptimisticStatus.Delivered",
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().first { it.clientMessageId == procId }.status,
        )
        r36LateProcGate.complete(MessageTransportResult.NoReceipt)
        advanceUntilIdle()
        assertEquals(
            "NoReceipt after delivered + delayed processing must keep Delivered and NOT restore draft",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertEquals(
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key].orEmpty().first { it.clientMessageId == procId }.status,
        )

        // Round 37 regressions (1 P1 + 2 P2):
        // (1) P1: Stale text-only Send callback captured for "original" BEFORE editing to "new draft" and starting
        // same-owner inline dictation ("private") must NOT trigger stop-and-send for "new draft private"!
        val r37Reqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r37-dict-stale", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r37Reqs += request
                    return MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r37Gen = controller.currentLifecycleGenForTest()
        controller.updateDraft(r29SessionA.key, "original", expectedHubGen = r37Gen)
        val genForOriginal = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.updateDraft(r29SessionA.key, "new draft", expectedHubGen = r37Gen)
        controller.simulateInlineDictationForTest(
            sessionKey = r29SessionA.key,
            baseDraft = "new draft",
            voice = VoiceOrbState(status = VoiceCaptureStatus.Listening, isListening = true, partialTranscript = "private"),
            expectedHubGen = r37Gen,
            owner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
        )
        val dictTokR37 = controller.state.value.voiceState.captureToken
        // Replay stale UI Send callback captured before inline dictation started:
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "original",
            expectedHubGen = r37Gen,
            expectedDictationOwner = persona.spacepro.state.SpatialDictationOwner.Cockpit,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = genForOriginal,
        )
        controller.emitVoiceStateForTest(
            VoiceOrbState(
                status = VoiceCaptureStatus.Idle,
                isListening = false,
                finalTranscript = "private",
                captureToken = dictTokR37,
                stateSeq = 2L,
            ),
        )
        advanceUntilIdle()
        assertEquals("Stale pre-dictation Send callback must NOT dispatch dictated content", 0, r37Reqs.size)
        assertEquals("new draft private", controller.state.value.drafts[r29SessionA.key])

        // (2) P2-1: Removing a PermissionDenied camera tile (no photo ever captured) must preserve late-receipt cleanup!
        val r37PermReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r37-perm-tile", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r37PermReqs += request
                    return MessageTransportResult.NoReceipt
                }
            },
            composer = object : persona.core.contracts.api.ChatComposerService {
                override val deliveries: StateFlow<Map<String, persona.core.contracts.api.ComposerDelivery>> = MutableStateFlow(emptyMap())
                override suspend fun upload(session: persona.core.contracts.SessionKey, name: String, file: java.io.File): String = "/remote/$name"
                override suspend fun interrupt(session: persona.core.contracts.SessionKey) = Unit
                override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): persona.core.contracts.api.ComposerDelivery =
                    error("unused")
            },
            sessions = listOf(r29SessionA),
        )
        val r37PermGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "perm denied draft", expectedHubGen = r37PermGen)
        advanceUntilIdle()
        val permDraftId = r37PermReqs[0].clientMessageId
        val deniedPhotoId = controller.beginPhotoCapture(r29SessionA.key, expectedHubGen = r37PermGen)!!
        controller.onPhotoCaptureFailed(r29SessionA.key, deniedPhotoId, persona.spacepro.photo.PhotoFailure.PermissionDenied)
        controller.removePendingPhoto(r29SessionA.key, deniedPhotoId, expectedHubGen = r37PermGen)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = permDraftId,
                state = "delivered",
                at = "2026-12-19T00:00:11Z",
            ),
            expectedHubGen = r37PermGen,
        )
        assertEquals(
            "Removing a PermissionDenied camera tile must preserve late-receipt cleanup of restored draft",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertEquals(0, controller.retryOpIdCountForTest())

        // (3) P2-2: Cached dashboard replay must NOT cancel a deferred authoritative omission!
        val r37HistGate = CompletableDeferred<MetricsHistory>()
        val r37MachineId = "m-r37-omit"
        val r37InitialMetrics = MachineMetrics(
            machineId = r37MachineId,
            online = true,
            latest = MetricSample(t = 6000L, cpu = 48.0, load = 2.5),
            points = listOf(MetricPoint(t = 6000L, cpu = 48.0)),
        )
        var r37HistoryRequested = false
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(Machine(id = r37MachineId, name = "Omit Mac", online = true)),
            ),
        )
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard(): MetricsDashboard = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
                r37HistoryRequested = true
                return r37HistGate.await()
            }
        }
        val r37InitSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(r37MachineId to r37InitialMetrics),
            dashboardOrderSeq = r37InitSeq,
        )
        assertEquals(48.0, controller.state.value.hubParity.machineLoads[r37MachineId]?.cpu)
        // Authoritative omission dashboard starts BEFORE newer history load starts:
        val r37OmitSeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.loadMachineMetricsHistory(r37MachineId, MetricRange.Hour, expectedHubGen = r37PermGen)
        runCurrent()
        assertTrue("Precondition: newer history request must be in flight", r37HistoryRequested)
        // Authoritative empty dashboard omits m-r37-omit -> deferred because newer history is in flight!
        controller.applyDashboardMetricsForTest(
            fullMetrics = emptyMap(),
            dashboardOrderSeq = r37OmitSeq,
        )
        assertNotNull(controller.state.value.hubParity.machineLoads[r37MachineId])
        // Cached-only 503 replay returns identical r37InitialMetrics instance -> MUST NOT cancel deferred omission!
        val r37CachedReplaySeq = controller.startDashboardMetricsOrderSeqForTest()
        controller.applyDashboardMetricsForTest(
            fullMetrics = mapOf(r37MachineId to r37InitialMetrics),
            dashboardOrderSeq = r37CachedReplaySeq,
        )
        // Newer history load fails -> deferred authoritative omission MUST execute and remove metrics, load, and history!
        r37HistGate.completeExceptionally(java.net.SocketTimeoutException("history timeout"))
        advanceUntilIdle()
        assertNull("Deferred authoritative omission must remove obsolete load after cached replay + history failure", controller.state.value.hubParity.machineLoads[r37MachineId])
        assertNull("Deferred authoritative omission must remove obsolete metrics after cached replay + history failure", controller.state.value.hubParity.machineMetrics[r37MachineId])
        assertNull("Deferred authoritative omission must remove obsolete history after cached replay + history failure", controller.state.value.machineTelemetry.historyByMachine[r37MachineId])

        // Round 38 regressions (1 P1 + 2 P2):
        // (1) P1: Abandoning a NoReceipt draft A by editing to B and sending B must purge A's retryOpId so a
        // later brand-new A mints a fresh opId (and cannot be suppressed by a late delivery receipt for old A)!
        val r38Reqs = mutableListOf<MessageRequest>()
        var r38FailFirst = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r38-abandon", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r38Reqs += request
                    return if (r38FailFirst) {
                        r38FailFirst = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r38Gen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "A", expectedHubGen = r38Gen)
        advanceUntilIdle()
        val oldAId = r38Reqs[0].opId
        assertEquals(1, controller.retryOpIdCountForTest())
        // User replaces restored A with B and sends B:
        controller.updateDraft(r29SessionA.key, "B", expectedHubGen = r38Gen)
        assertEquals("Editing away from restored draft must purge its abandoned retryOpId", 0, controller.retryOpIdCountForTest())
        controller.sendMessage(r29SessionA.key, "B", expectedHubGen = r38Gen)
        advanceUntilIdle()
        // Later user sends brand-new A; late receipt for old A arrives BEFORE dispatch coroutine runs:
        controller.updateDraft(r29SessionA.key, "A", expectedHubGen = r38Gen)
        controller.sendMessage(r29SessionA.key, "A", expectedHubGen = r38Gen)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = oldAId,
                state = "delivered",
                at = "2026-12-19T00:00:12Z",
            ),
            expectedHubGen = r38Gen,
        )
        advanceUntilIdle()
        assertEquals("Brand-new A after abandoning old A must actually dispatch on the wire", 3, r38Reqs.size)
        assertTrue("Brand-new A must mint a fresh opId instead of reusing abandoned oldAId", r38Reqs[2].opId != oldAId)

        // (2) P2-1 + P2-2: Photo staging failure preserves late-receipt cleanup after tile removal, AND late
        // camera cancellation for an already-removed capturing tile must NOT bump composerGen or reject valid Send!
        val r38PhotoReqs = mutableListOf<MessageRequest>()
        var r38PhotoNoReceipt = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r38-stage", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r38PhotoReqs += request
                    return if (r38PhotoNoReceipt) {
                        r38PhotoNoReceipt = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = object : persona.core.contracts.api.ChatComposerService {
                override val deliveries: StateFlow<Map<String, persona.core.contracts.api.ComposerDelivery>> = MutableStateFlow(emptyMap())
                override suspend fun upload(session: persona.core.contracts.SessionKey, name: String, file: java.io.File): String = "/remote/$name"
                override suspend fun interrupt(session: persona.core.contracts.SessionKey) = Unit
                override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): persona.core.contracts.api.ComposerDelivery =
                    error("unused")
            },
            sessions = listOf(r29SessionA),
        )
        val r38PhotoGen = controller.currentLifecycleGenForTest()
        val origStager = controller.photoStager
        controller.photoStager = { _, _ -> throw java.io.IOException("decode failed") }
        try {
            controller.sendMessage(r29SessionA.key, "stage fail draft", expectedHubGen = r38PhotoGen)
            advanceUntilIdle()
            val stageDraftId = r38PhotoReqs[0].clientMessageId
            val stagePhotoId = controller.beginPhotoCapture(r29SessionA.key, expectedHubGen = r38PhotoGen)!!
            val tmpRaw = java.io.File.createTempFile("spacepro-r38-stage", ".jpg")
            controller.onPhotoCaptured(r29SessionA.key, stagePhotoId, tmpRaw)
            advanceUntilIdle()
            controller.removePendingPhoto(r29SessionA.key, stagePhotoId, expectedHubGen = r38PhotoGen)
            controller.applyServerEventForTest(
                persona.core.contracts.MessageSendStateEvent(
                    machineId = r29SessionA.key.machineId,
                    sessionId = r29SessionA.key.sessionId,
                    clientMessageId = stageDraftId,
                    state = "delivered",
                    at = "2026-12-19T00:00:13Z",
                ),
                expectedHubGen = r38PhotoGen,
            )
            assertEquals(
                "Removing a staging-failed camera tile must preserve late-receipt cleanup of untouched restored draft",
                "",
                controller.state.value.drafts[r29SessionA.key],
            )
        } finally {
            controller.photoStager = origStager
        }

        // P2-2: Removing a capturing tile, typing fresh text, capturing Send gen, then receiving late camera
        // cancellation for the already-removed tile must NOT advance composerGen or block the valid Send!
        val staleCapId = controller.beginPhotoCapture(r29SessionA.key, expectedHubGen = r38PhotoGen)!!
        controller.removePendingPhoto(r29SessionA.key, staleCapId, expectedHubGen = r38PhotoGen)
        controller.updateDraft(r29SessionA.key, "fresh valid text", expectedHubGen = r38PhotoGen)
        val validComposerGen = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.onPhotoCaptureFailed(r29SessionA.key, staleCapId, persona.spacepro.photo.PhotoFailure.Cancelled)
        assertEquals(
            "Late cancellation of already-removed camera tile must NOT bump composerGenerations",
            validComposerGen,
            controller.state.value.composerGenerations[r29SessionA.key] ?: 0L,
        )
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "fresh valid text",
            expectedHubGen = r38PhotoGen,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = validComposerGen,
        )
        advanceUntilIdle()
        assertEquals("Valid Send after late cancellation of already-removed camera tile must succeed", 2, r38PhotoReqs.size)
        assertEquals("fresh valid text", r38PhotoReqs[1].text)

        // Round 39 regressions (4 P2s):
        // (1) P2-1: Removing a photo while it is in PhotoState.Staging must preserve late-receipt cleanup of untouched restored draft!
        val r39StageReqs = mutableListOf<MessageRequest>()
        var r39StageNoReceipt = true
        val r39StagerGate = CompletableDeferred<java.io.File>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r39-staging", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r39StageReqs += request
                    return if (r39StageNoReceipt) {
                        r39StageNoReceipt = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = object : persona.core.contracts.api.ChatComposerService {
                override val deliveries: StateFlow<Map<String, persona.core.contracts.api.ComposerDelivery>> = MutableStateFlow(emptyMap())
                override suspend fun upload(session: persona.core.contracts.SessionKey, name: String, file: java.io.File): String = "/remote/$name"
                override suspend fun interrupt(session: persona.core.contracts.SessionKey) = Unit
                override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): persona.core.contracts.api.ComposerDelivery =
                    error("unused")
            },
            sessions = listOf(r29SessionA),
        )
        val r39StageGen = controller.currentLifecycleGenForTest()
        val origStagerR39 = controller.photoStager
        controller.photoStager = { _, _ -> r39StagerGate.await() }
        try {
            controller.sendMessage(r29SessionA.key, "staging remove draft", expectedHubGen = r39StageGen)
            advanceUntilIdle()
            val stagingDraftId = r39StageReqs[0].clientMessageId
            val stagingPhotoId = controller.beginPhotoCapture(r29SessionA.key, expectedHubGen = r39StageGen)!!
            val tmpStageRaw = java.io.File.createTempFile("spacepro-r39-staging", ".jpg")
            controller.onPhotoCaptured(r29SessionA.key, stagingPhotoId, tmpStageRaw)
            runCurrent()
            assertEquals(
                persona.spacepro.photo.PhotoState.Staging,
                controller.state.value.pendingPhotos[r29SessionA.key]?.firstOrNull { it.id == stagingPhotoId }?.state,
            )
            controller.removePendingPhoto(r29SessionA.key, stagingPhotoId, expectedHubGen = r39StageGen)
            controller.applyServerEventForTest(
                persona.core.contracts.MessageSendStateEvent(
                    machineId = r29SessionA.key.machineId,
                    sessionId = r29SessionA.key.sessionId,
                    clientMessageId = stagingDraftId,
                    state = "delivered",
                    at = "2026-12-19T00:00:14Z",
                ),
                expectedHubGen = r39StageGen,
            )
            assertEquals(
                "Removing a PhotoState.Staging tile must preserve late-receipt cleanup of untouched restored draft",
                "",
                controller.state.value.drafts[r29SessionA.key],
            )
            val tmpStagedOut = java.io.File.createTempFile("spacepro-r39-staged-out", ".jpg")
            r39StagerGate.complete(tmpStagedOut)
            advanceUntilIdle()
        } finally {
            controller.photoStager = origStagerR39
        }

        // (2) P2-2: Manual A -> B -> A edits must advance composerGenerations so a stale Send callback captured for
        // original restored A is rejected after original A's delivery receipt arrives!
        val r39EditReqs = mutableListOf<MessageRequest>()
        var r39EditNoReceipt = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r39-aba", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r39EditReqs += request
                    return if (r39EditNoReceipt) {
                        r39EditNoReceipt = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r39EditGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "A", expectedHubGen = r39EditGen)
        advanceUntilIdle()
        val origAId = r39EditReqs[0].clientMessageId
        val staleSendGenForOriginalA = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.updateDraft(r29SessionA.key, "B", expectedHubGen = r39EditGen)
        controller.updateDraft(r29SessionA.key, "A", expectedHubGen = r39EditGen)
        controller.applyServerEventForTest(
            persona.core.contracts.MessageSendStateEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                clientMessageId = origAId,
                state = "delivered",
                at = "2026-12-19T00:00:15Z",
            ),
            expectedHubGen = r39EditGen,
        )
        // Replaying old Send callback captured before A -> B -> A MUST be rejected:
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "A",
            expectedHubGen = r39EditGen,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = staleSendGenForOriginalA,
        )
        advanceUntilIdle()
        assertEquals(
            "Stale Send callback captured before A -> B -> A manual edits must NOT resend A",
            1,
            r39EditReqs.size,
        )
        // Fresh Send callback with current composerGen succeeds with a fresh opId:
        val freshAGen = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
        controller.sendMessage(
            sessionKey = r29SessionA.key,
            rawText = "A",
            expectedHubGen = r39EditGen,
            allowedPhotoIds = emptySet(),
            expectedComposerGen = freshAGen,
        )
        advanceUntilIdle()
        assertEquals(2, r39EditReqs.size)
        assertTrue(r39EditReqs[1].opId != origAId)

        // (3) P2-3: Language change between initial photo-only NoReceipt send and untouched retry must preserve
        // both identical wire text and identical opId!
        val r39LangReqs = mutableListOf<MessageRequest>()
        val r39LangSendGate = CompletableDeferred<MessageTransportResult>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r39-photo-lang", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r39LangReqs += request
                    return if (r39LangReqs.size == 1) r39LangSendGate.await() else MessageTransportResult.Accepted
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r39LangGen = controller.currentLifecycleGenForTest()
        val origPhotoOnlyWords = controller.photoOnlyWordsForTest
        try {
            controller.photoOnlyWordsForTest = "Sent a photo"
            val r39Photo = persona.spacepro.photo.PendingPhoto(
                id = "p-r39-lang",
                name = "lang.jpg",
                localPath = "",
                state = persona.spacepro.photo.PhotoState.Ready(remotePath = "/remote/lang.jpg"),
            )
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    pendingPhotos = mapOf(r29SessionA.key to listOf(r39Photo)),
                ),
            )
            controller.sendMessage(r29SessionA.key, "", expectedHubGen = r39LangGen)
            runCurrent()
            // Occupy composer so NoReceipt defers the photo-only entry:
            controller.updateDraft(r29SessionA.key, "blocking draft", expectedHubGen = r39LangGen)
            r39LangSendGate.complete(MessageTransportResult.NoReceipt)
            advanceUntilIdle()
            // Switch app language while deferred, then clear blocking draft so photo-only entry restores:
            controller.photoOnlyWordsForTest = "写真を送信しました"
            controller.updateDraft(r29SessionA.key, "", expectedHubGen = r39LangGen)
            assertEquals(listOf("p-r39-lang"), controller.state.value.pendingPhotos[r29SessionA.key].orEmpty().map { it.id })
            // Retry untouched restored photo-only message:
            val retryGen = controller.state.value.composerGenerations[r29SessionA.key] ?: 0L
            controller.sendMessage(
                sessionKey = r29SessionA.key,
                rawText = "",
                expectedHubGen = r39LangGen,
                allowedPhotoIds = setOf("p-r39-lang"),
                expectedComposerGen = retryGen,
            )
            advanceUntilIdle()
            assertEquals(2, r39LangReqs.size)
            assertEquals(
                "Untouched photo-only retry after language change must preserve exact original opId",
                r39LangReqs[0].opId,
                r39LangReqs[1].opId,
            )
            assertEquals(
                "Untouched photo-only retry after language change must preserve exact original wire text",
                r39LangReqs[0].text,
                r39LangReqs[1].text,
            )
        } finally {
            controller.photoOnlyWordsForTest = origPhotoOnlyWords
        }

        // (4) P2-4: Stale "View sessions" (openComputerSessions) and selectMachineFilter callbacks from an earlier
        // hub generation must NOT navigate or apply machine filters on the replacement hub!
        val oldHubGen = controller.currentLifecycleGenForTest()
        controller.teardownActiveHubForTest()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r39-replacement", "gen-2"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val newHubGen = controller.currentLifecycleGenForTest()
        assertTrue(newHubGen > oldHubGen)
        controller.selectPrimaryDestination(PrimaryDestination.Assistant, expectedHubGen = newHubGen)
        controller.selectMachineFilter(null, expectedHubGen = newHubGen)
        controller.openComputerSessions("stale-mac-id", expectedHubGen = oldHubGen)
        controller.selectMachineFilter("stale-mac-id", expectedHubGen = oldHubGen)
        assertEquals(
            "Stale openComputerSessions callback must NOT switch replacement hub away from Assistant",
            PrimaryDestination.Assistant,
            controller.state.value.primaryDestination,
        )
        assertNull(
            "Stale openComputerSessions/selectMachineFilter callback must NOT set previous hub machine filter",
            controller.state.value.selectedMachineFilterId,
        )
        // Current hub gen succeeds cleanly:
        controller.openComputerSessions("mac-current", expectedHubGen = newHubGen)
        assertEquals(PrimaryDestination.Agents, controller.state.value.primaryDestination)
        assertEquals("mac-current", controller.state.value.selectedMachineFilterId)

        // Round 40 regressions (4 P2s):
        // (1) P2-2: Authoritative transcript echo (ItemsEvent with matching clientMsgId) after NoReceipt MUST clear
        // the restored draft, purge retryOpIds, and mark the optimistic message Delivered even without MessageSendStateEvent!
        val r40Reqs = mutableListOf<MessageRequest>()
        var r40NoReceipt = true
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r40-echo", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r40Reqs += request
                    return if (r40NoReceipt) {
                        r40NoReceipt = false
                        MessageTransportResult.NoReceipt
                    } else {
                        MessageTransportResult.Accepted
                    }
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r40Gen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "echoed backlog msg", expectedHubGen = r40Gen)
        advanceUntilIdle()
        val echoedCid = r40Reqs[0].clientMessageId
        assertEquals("echoed backlog msg", controller.state.value.drafts[r29SessionA.key])
        assertEquals(1, controller.retryOpIdCountForTest())
        controller.applyServerEventForTest(
            persona.core.contracts.ItemsEvent(
                machineId = r29SessionA.key.machineId,
                sessionId = r29SessionA.key.sessionId,
                items = listOf(
                    persona.core.contracts.Item(
                        id = "srv-item-1",
                        seq = 1,
                        role = "user",
                        kind = "text",
                        text = "echoed backlog msg",
                        clientMsgId = echoedCid,
                    ),
                ),
                backlog = true,
            ),
            expectedHubGen = r40Gen,
        )
        assertEquals(
            "Authoritative transcript echo must clear restored draft even if MessageSendStateEvent was missed",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertEquals(
            "Authoritative transcript echo must purge retryOpIds",
            0,
            controller.retryOpIdCountForTest(),
        )
        assertEquals(
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key]?.firstOrNull { it.clientMessageId == echoedCid }?.status,
        )

        // (2) P2-3: Working session with an actionable pending interaction BEFORE its foldedState updates to NeedsYou
        // must appear in filteredAgentSessions when Dual Review selects AgentQuickFilter.NeedsYou!
        val r40Mac = Machine(id = "mac-r40", name = "Mac R40", online = true)
        val r40WorkingWithApproval = Session(
            machineId = r40Mac.id,
            sessionId = "agent-working-approval",
            title = "Working Agent",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T10:00:00Z",
        )
        val r40PendingIx = persona.core.contracts.Interaction(
            id = "ix-r40-1",
            kind = "permission",
            machineId = r40Mac.id,
            sessionId = r40WorkingWithApproval.sessionId,
            toolName = "Bash",
            summary = "Run tests",
        )
        val r40State = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r40", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r40WorkingWithApproval),
            pendingInteractions = listOf(r40PendingIx),
        )
        val r40Plan = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.DualReview, r40State)
        assertEquals(PrimaryDestination.Agents, r40Plan.primaryDestination)
        assertEquals(AgentQuickFilter.NeedsYou, r40Plan.agentFilter)
        val filteredAfterDualReview = r40State.copy(agentFilter = r40Plan.agentFilter!!).filteredAgentSessions
        assertEquals(
            "Dual Review selecting NeedsYou must display working session with pending actionable interaction",
            listOf(r40WorkingWithApproval.key),
            filteredAfterDualReview.map { it.key },
        )

        // (3) P2-4: Desk preset prioritization must compare timestamps chronologically (NOT lexicographically)
        // so 10:00:00.500Z sorts ahead of older 10:00:00Z!
        val r40OlderWholeSec = Session(
            machineId = r40Mac.id,
            sessionId = "agent-older",
            title = "Older Whole Sec",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T10:00:00Z",
        )
        val r40NewerFracSec = Session(
            machineId = r40Mac.id,
            sessionId = "agent-newer",
            title = "Newer Frac Sec",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T10:00:00.500Z",
        )
        val r40ChronoState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r40", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r40OlderWholeSec, r40NewerFracSec),
        )
        val prioritized = SpatialDeskPresetsModel.prioritizedAgentSessions(r40ChronoState)
        assertEquals(
            "10:00:00.500Z must rank ahead of older 10:00:00Z in Desk preset prioritization",
            listOf(r40NewerFracSec.key, r40OlderWholeSec.key),
            prioritized.map { it.key },
        )

        // Round 41 regressions (4 P2s):
        // (1) P2-2: SpatialUiState.isSessionNeedsYou() unifies sorting, filteredAgentSessions, and AgentsPane
        // section boundaries so a folded NeedsYou session + a Working session with pending approval + an Idle
        // session puts BOTH attention sessions in the NeedsYou section (waiting == 2)!
        val r41FoldedNeedsYou = Session(
            machineId = r40Mac.id,
            sessionId = "agent-folded-ny",
            title = "Folded NY",
            assistant = false,
            state = "needs_you",
            status = "blocked",
            updatedAt = "2026-12-19T10:00:00Z",
        )
        val r41Idle = Session(
            machineId = r40Mac.id,
            sessionId = "agent-idle",
            title = "Idle",
            assistant = false,
            status = "idle",
            updatedAt = "2026-12-19T10:00:01Z",
        )
        val r41SplitState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r41", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r41Idle, r40WorkingWithApproval, r41FoldedNeedsYou),
            pendingInteractions = listOf(r40PendingIx),
        )
        val r41Sorted = r41SplitState.filteredAgentSessions
        assertEquals(2, r41Sorted.count(r41SplitState::isSessionNeedsYou))
        assertTrue(r41SplitState.isSessionNeedsYou(r41Sorted[0]))
        assertTrue(r41SplitState.isSessionNeedsYou(r41Sorted[1]))
        assertFalse(r41SplitState.isSessionNeedsYou(r41Sorted[2]))

        // (2) P2-3: Sub-millisecond ISO-8601 timestamps compare directly as Instants (no toEpochMilli truncation),
        // so 10:00:00.500001Z ranks strictly ahead of older 10:00:00.500Z!
        val r41NewerSubMs = Session(
            machineId = r40Mac.id,
            sessionId = "agent-sub-ms",
            title = "Newer Sub-ms",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T10:00:00.500001Z",
        )
        val r41SubMsState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r41", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r40NewerFracSec, r41NewerSubMs),
        )
        assertEquals(
            "10:00:00.500001Z must rank strictly ahead of older 10:00:00.500Z",
            listOf(r41NewerSubMs.key, r40NewerFracSec.key),
            SpatialDeskPresetsModel.prioritizedAgentSessions(r41SubMsState).map { it.key },
        )

        // (3) P2-4: User transcript item with empty-string clientMsgId="" and id matching clientMessageId
        // must deduplicate in buildTranscriptRows() identically to echo reconciliation (only 1 bubble rendered)!
        val r41Cid = "opt-empty-client-msg-id"
        val r41UserItem = persona.core.contracts.Item(
            id = r41Cid,
            seq = 1,
            role = "user",
            kind = "text",
            text = "Hello world",
            clientMsgId = "",
        )
        val r41Opt = persona.spacepro.state.OptimisticMessage(
            clientMessageId = r41Cid,
            text = "Hello world",
            status = persona.spacepro.state.OptimisticStatus.Delivered,
        )
        val r41Rows = persona.spacepro.state.projectTranscriptRows(
            items = listOf(r41UserItem),
            optimistic = listOf(r41Opt),
        )
        assertEquals(
            "User item with empty clientMsgId and matching id must deduplicate matching optimistic bubble",
            1,
            r41Rows.size,
        )

        // Round 42 regressions (3 P2s):
        // (1) P2-1: Grouped Agents tree & SpatialAgentsGrouping must rank and count Working sessions with pending
        // actionable approvals identically to folded NeedsYou sessions!
        val r42WorktreeIdle = Session(
            machineId = r40Mac.id,
            sessionId = "wt-idle",
            title = "WT A Idle",
            assistant = false,
            status = "idle",
            repoRoot = "/work/repo-a",
            worktree = "/work/repo-a",
            updatedAt = "2026-12-19T10:05:00Z",
        )
        val r42WorktreeApproval = Session(
            machineId = r40Mac.id,
            sessionId = "wt-approval",
            title = "WT B Approval",
            assistant = false,
            status = "working",
            repoRoot = "/work/repo-b",
            worktree = "/work/repo-b",
            updatedAt = "2026-12-19T10:00:00Z",
        )
        val r42Ix = persona.core.contracts.Interaction(
            id = "ix-r42-wt",
            kind = "permission",
            machineId = r40Mac.id,
            sessionId = r42WorktreeApproval.sessionId,
            toolName = "Bash",
            summary = "Approve command",
        )
        val r42GroupedState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r42", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r42WorktreeIdle, r42WorktreeApproval),
            pendingInteractions = listOf(r42Ix),
        )
        val r42Sections = persona.spacepro.ui.SpatialAgentsGrouping.buildSections(
            r42GroupedState.agentTree,
            r42GroupedState.actionableCountBySession,
        )
        assertEquals(2, r42Sections.size)
        assertEquals(
            "Repo group with pending actionable approval on Working session must sort first",
            "repo-b",
            r42Sections[0].repoLabel,
        )
        assertEquals(
            "Repo group with pending actionable approval on Working session must show needsYouCount=1",
            1,
            r42Sections[0].needsYouCount,
        )
        assertEquals(1, r42GroupedState.agentTree.first().needsYouCount)

        // (2) P2-2: Replayed transcript item carrying the same server id with empty clientMsgId must preserve the
        // earlier non-blank clientMsgId so the retained Delivered optimistic message never resurrects a duplicate bubble!
        val r42InitialEcho = persona.core.contracts.Item(
            id = "srv-r42-1",
            seq = 1,
            role = "user",
            kind = "text",
            text = "Sent once",
            clientMsgId = "cid-r42-1",
        )
        val r42ReplayedEmpty = r42InitialEcho.copy(clientMsgId = "")
        val r42Merged = persona.spacepro.state.SpatialParityCodecs.mergeSessionItems(
            existing = listOf(r42InitialEcho),
            incoming = listOf(r42ReplayedEmpty),
        )
        assertEquals("cid-r42-1", r42Merged.single().clientMsgId)
        val r42Rows = persona.spacepro.state.projectTranscriptRows(
            items = r42Merged,
            optimistic = listOf(
                persona.spacepro.state.OptimisticMessage(
                    clientMessageId = "cid-r42-1",
                    text = "Sent once",
                    status = persona.spacepro.state.OptimisticStatus.Delivered,
                ),
            ),
        )
        assertEquals("Replayed server item with empty clientMsgId must NOT resurrect duplicate optimistic bubble", 1, r42Rows.size)

        // (3) P2-3: MultiAgentCommand preset must prefer an online machine with Screen Sharing enabled over an
        // earlier online machine with Screen Sharing disabled (matching RemoteScreenTargets.defaultMachine)!
        val r42MacNoShare = Machine(
            id = "mac-no-share",
            name = "Alpha Mac",
            online = true,
            computer = persona.core.contracts.MachineComputer(screenSharing = false),
        )
        val r42MacShareOn = Machine(
            id = "mac-share-on",
            name = "Beta Mac",
            online = true,
            computer = persona.core.contracts.MachineComputer(screenSharing = true),
        )
        val r42MultiState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r42", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r42MacNoShare, r42MacShareOn),
            sessions = emptyList(),
        )
        val r42MultiPlan = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.MultiAgentCommand, r42MultiState)
        assertEquals(
            "MultiAgentCommand must prefer online machine with Screen Sharing enabled",
            r42MacShareOn.id,
            r42MultiPlan.remoteScreenMachine?.id,
        )

        // Round 43 regressions (2 P2s):
        // (1) P2-1: Initial transcript batch (existing = emptyList()) containing an original echo followed by a replay
        // sharing its server id with empty/null/whitespace clientMsgId must preserve clientMsgId and render 1 bubble!
        for (blankReplay in listOf("", null, "   ")) {
            val r43Merged = persona.spacepro.state.SpatialParityCodecs.mergeSessionItems(
                existing = emptyList(),
                incoming = listOf(r42InitialEcho, r42InitialEcho.copy(clientMsgId = blankReplay)),
            )
            assertEquals("Initial batch replay ($blankReplay) must preserve non-blank clientMsgId", "cid-r42-1", r43Merged.single().clientMsgId)
            val r43Rows = persona.spacepro.state.projectTranscriptRows(
                items = r43Merged,
                optimistic = listOf(
                    persona.spacepro.state.OptimisticMessage(
                        clientMessageId = "cid-r42-1",
                        text = "Sent once",
                        status = persona.spacepro.state.OptimisticStatus.Delivered,
                    ),
                ),
            )
            assertEquals("Initial batch replay ($blankReplay) must render 1 bubble without duplicate optimistic row", 1, r43Rows.size)
        }

        // (2) P2-2: Computers workbench buildMachineCards() must count Working sessions with pending actionable approvals
        // identically to grouped Agents tree!
        val r43Cards = persona.spacepro.ui.SpatialWorkbenchModel.buildMachineCards(
            machines = r42GroupedState.machines,
            sessions = r42GroupedState.sessions,
            parity = r42GroupedState.hubParity,
            actionableCountBySession = r42GroupedState.actionableCountBySession,
        )
        assertEquals(
            "Computers workbench card must report needsYouCount=1 for Working session carrying a pending approval",
            1,
            r43Cards.single().needsYouCount,
        )

        // Round 44 regressions (3 P2s):
        // (1) P2-1: Quick Switcher must assign priority=1 (NeedsYou) to a Working session carrying an actionable
        // approval so it stays visible ahead of 18 alphabetically-earlier Working sessions!
        val r44ManyWorking = (1..18).map { i ->
            Session(
                machineId = r40Mac.id,
                sessionId = "w-${i.toString().padStart(2, '0')}",
                title = "Alpha ${i.toString().padStart(2, '0')}",
                assistant = false,
                status = "working",
            )
        }
        val r44ZebraApproval = Session(
            machineId = r40Mac.id,
            sessionId = "zebra-approval",
            title = "Zebra Approval",
            assistant = false,
            status = "working",
        )
        val r44ApprovalIx = persona.core.contracts.Interaction(
            id = "ix-r44-zebra",
            kind = "permission",
            machineId = r40Mac.id,
            sessionId = r44ZebraApproval.sessionId,
            toolName = "Bash",
            summary = "Approve zebra",
        )
        val r44QsState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r44", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = r44ManyWorking + r44ZebraApproval,
            pendingInteractions = listOf(r44ApprovalIx),
        )
        val r44Entries = persona.spacepro.ui.SpatialQuickSwitcherModel.buildEntries(
            state = r44QsState,
            savedWorkspace = null,
            mainChatTitle = "Main chat",
            restoreTitle = "Restore",
            restoreSubtitle = "Restore",
            workbenchTitle = { it.name },
        )
        val r44Visible = persona.spacepro.ui.SpatialQuickSwitcherModel.visibleEntries(r44Entries, query = "")
        assertEquals(
            "Working session with actionable approval must rank first (priority=1) in capped Quick Switcher results",
            "agent:${r44ZebraApproval.key.path}",
            r44Visible.first().id,
        )

        // (2) P2-2: Computers workbench cards must exclude archived and pending-removal sessions just like state.agentSessions!
        val r44Archived = r42WorktreeApproval.copy(sessionId = "arch-approval", archived = true)
        val r44PendingRemoval = r42WorktreeApproval.copy(sessionId = "rem-approval")
        val r44ArchivedIx = r42Ix.copy(id = "ix-arch", sessionId = r44Archived.sessionId)
        val r44PendingRemovalIx = r42Ix.copy(id = "ix-rem", sessionId = r44PendingRemoval.sessionId)
        val r44FilteredState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h-r44", persona.core.contracts.api.ConnectionState.Online),
            machines = listOf(r40Mac),
            sessions = listOf(r44Archived, r44PendingRemoval),
            pendingInteractions = listOf(r44ArchivedIx, r44PendingRemovalIx),
            agentLifecycle = persona.spacepro.state.SpatialAgentLifecycleState(
                pendingRemovals = setOf(r44PendingRemoval.key),
            ),
        )
        val r44MachineCards = persona.spacepro.ui.SpatialWorkbenchModel.buildMachineCards(
            machines = r44FilteredState.machines,
            sessions = r44FilteredState.agentSessions,
            parity = r44FilteredState.hubParity,
            actionableCountBySession = r44FilteredState.actionableCountBySession,
        )
        assertEquals(0, r44MachineCards.single().totalSessions)
        assertEquals(0, r44MachineCards.single().needsYouCount)

        // (3) P2-3: Opening a verified starred user message outside the recent transcript window must invoke echo
        // reconciliation so a NoReceipt draft & retryOpId for that echoed message are immediately cleared!
        val r44StarReqs = mutableListOf<MessageRequest>()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r44-star", "gen-1"),
            transport = object : MessageTransport {
                override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
                override val supportsClientOps: Boolean = true
                override suspend fun send(request: MessageRequest): MessageTransportResult {
                    r44StarReqs += request
                    return MessageTransportResult.NoReceipt
                }
            },
            composer = null,
            sessions = listOf(r29SessionA),
        )
        val r44StarGen = controller.currentLifecycleGenForTest()
        controller.sendMessage(r29SessionA.key, "starred user msg", expectedHubGen = r44StarGen)
        advanceUntilIdle()
        val r44StarCid = r44StarReqs[0].clientMessageId
        assertEquals("starred user msg", controller.state.value.drafts[r29SessionA.key])
        assertEquals(1, controller.retryOpIdCountForTest())
        val r44StarItem = persona.core.contracts.Item(
            id = "srv-star-1",
            seq = 1,
            role = "user",
            kind = "text",
            text = "starred user msg",
            clientMsgId = r44StarCid,
        )
        val r44StarSnap = persona.core.contracts.api.StarredSnapshot(
            id = "star-r44-1",
            machineId = r29SessionA.key.machineId,
            sessionId = r29SessionA.key.sessionId,
            itemId = r44StarItem.id,
            conversation = persona.core.contracts.api.StarredConversation.Agent,
            role = "user",
            text = "starred user msg",
            speaker = "User",
            title = r29SessionA.title,
        )
        val prevStarApi = controller.starredMessagesApiOverride
        controller.starredMessagesApiOverride = object : persona.core.contracts.api.StarredMessagesApi {
            override suspend fun index() = null
            override suspend fun list() = null
            override suspend fun add(star: persona.core.contracts.api.StarredSnapshot) = star
            override suspend fun remove(id: String) = null
            override suspend fun fullItem(session: persona.core.contracts.SessionKey, itemId: String) = r44StarItem
        }
        try {
            controller.openStarredSnapshot(r44StarSnap, expectedHubGen = r44StarGen)
            advanceUntilIdle()
        } finally {
            controller.starredMessagesApiOverride = prevStarApi
        }
        assertEquals(
            "Verified starred-message recall must clear NoReceipt restored draft via echo reconciliation",
            "",
            controller.state.value.drafts[r29SessionA.key],
        )
        assertEquals(
            "Verified starred-message recall must purge retryOpIds",
            0,
            controller.retryOpIdCountForTest(),
        )
        assertEquals(
            persona.spacepro.state.OptimisticStatus.Delivered,
            controller.state.value.optimisticMessages[r29SessionA.key]?.firstOrNull { it.clientMessageId == r44StarCid }?.status,
        )

        // Round 46 regressions:
        // (1) P2-1: Archived starred session stubs (`archived_stub`) stay readable in `sessions` for Agent Inspector
        //     but MUST be excluded from `state.agentSessions` and `SpatialWorkbenchModel.buildMachineCards()`.
        val r46StubKey = persona.core.contracts.SessionKey(r40Mac.id, "archived-starred-stub-r46")
        val r46ActiveAgent = r29SessionA.copy(machineId = r40Mac.id, sessionId = "r46-active-agent", assistant = false)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r40Mac),
                sessions = listOf(r46ActiveAgent),
            ),
        )
        controller.ensureAgentSessionStubForTest(r46StubKey, title = "Starred Archived Stub")
        assertTrue(
            "Archived stub must remain in raw sessions for Agent Inspector read-only viewing",
            controller.state.value.sessions.any { it.key == r46StubKey },
        )
        assertFalse(
            "Archived stub must NOT appear in active agentSessions",
            controller.state.value.agentSessions.any { it.key == r46StubKey },
        )
        val r46CardsFromAgentSessions = persona.spacepro.ui.SpatialWorkbenchModel.buildMachineCards(
            machines = controller.state.value.machines,
            sessions = controller.state.value.agentSessions,
            parity = controller.state.value.hubParity,
            actionableCountBySession = controller.state.value.actionableCountBySession,
        )
        assertEquals(1, r46CardsFromAgentSessions.single().totalSessions)
        val r46CardsFromRawSessions = persona.spacepro.ui.SpatialWorkbenchModel.buildMachineCards(
            machines = controller.state.value.machines,
            sessions = controller.state.value.sessions,
            parity = controller.state.value.hubParity,
            actionableCountBySession = controller.state.value.actionableCountBySession,
        )
        assertEquals(
            "Direct buildMachineCards callers must also exclude READ_ONLY_ARCHIVED_STUB_SOURCE_KIND",
            1,
            r46CardsFromRawSessions.single().totalSessions,
        )

        // (2) P2-2: Focus preset AND Focus workspace restore must close mounted Detached Agent and Remote Screen
        //     OS windows alongside Overview, and DualReview restore must use canonical isSessionNeedsYou().
        val r46Mac2 = Machine(id = "mac-r46-2", name = "Mac Mini R46", online = true)
        val r46AgentB = r29SessionA.copy(sessionId = "r46-agent-b", machineId = r46Mac2.id, title = "Agent B")
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(r40Mac, r46Mac2),
                sessions = listOf(r29SessionA, r46AgentB),
                poppedAgentWindowKey = r46AgentB.key,
                activeRemoteScreenMachineId = r40Mac.id,
                remoteScreenTargets = mapOf(
                    r40Mac.id to RemoteScreenTarget(
                        machineId = r40Mac.id,
                        machineName = r40Mac.displayName,
                        demoMode = false,
                        viewOnly = false,
                        phase = ScreenPhase.Live,
                    ),
                ),
            ),
        )
        val r46Gen = controller.currentLifecycleGenForTest()
        controller.attachDetachedAgentWindow(r29SessionA.key, expectedHubGen = r46Gen)
        controller.attachRemoteScreenWindow(r46Mac2.id, expectedHubGen = r46Gen)

        var overviewCloses = 0
        val closedAgentKeys = mutableListOf<persona.core.contracts.SessionKey>()
        val closedScreenIds = mutableListOf<String>()
        val r46Ctx = android.content.ContextWrapper(null)
        persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = { overviewCloses += 1 }
        persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { m, s ->
            closedAgentKeys += persona.core.contracts.SessionKey(m, s)
        }
        persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { m ->
            closedScreenIds += m
        }
        try {
            assertNotNull(controller.applyDeskPreset(r46Ctx, SpatialDeskPresetKind.Focus, expectedHubGen = r46Gen))
            assertEquals(1, overviewCloses)
            assertEquals(setOf(r29SessionA.key, r46AgentB.key), closedAgentKeys.toSet())
            assertEquals(setOf(r40Mac.id, r46Mac2.id), closedScreenIds.toSet())

            // Re-attach companion windows and restore a saved Focus workspace -> must ALSO close them!
            overviewCloses = 0
            closedAgentKeys.clear()
            closedScreenIds.clear()
            controller.attachDetachedAgentWindow(r29SessionA.key, expectedHubGen = r46Gen)
            controller.attachRemoteScreenWindow(r46Mac2.id, expectedHubGen = r46Gen)
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        activePreset = SpatialDeskPresetKind.Focus,
                        primaryDestination = PrimaryDestination.Assistant,
                        overviewOpen = false,
                    ),
                ),
            )
            assertTrue(controller.restoreSavedWorkspace(r46Ctx, expectedHubGen = r46Gen, requireCompanionTarget = false))
            assertEquals(1, overviewCloses)
            assertEquals(setOf(r29SessionA.key), closedAgentKeys.toSet())
            assertEquals(setOf(r40Mac.id, r46Mac2.id), closedScreenIds.toSet())
        } finally {
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
        }

        // DualReview restore without explicit primaryDestination must align with isSessionNeedsYou() (folded NeedsYou
        // without pendingInteractions still routes to Agents).
        val r46FoldedNeedsYou = r29SessionA.copy(
            sessionId = "r46-folded-ny",
            status = "blocked",
            state = "needs_you",
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                primaryDestination = PrimaryDestination.Assistant,
                sessions = listOf(r46FoldedNeedsYou),
                pendingInteractions = emptyList(),
                savedWorkspace = SpatialWorkspaceSnapshot(
                    activePreset = SpatialDeskPresetKind.DualReview,
                    primaryDestination = null,
                    overviewOpen = true,
                ),
            ),
        )
        assertTrue(controller.restoreSavedWorkspace(null, expectedHubGen = r46Gen, requireCompanionTarget = false))
        assertEquals(
            "DualReview restore must route to Agents when an agent session has folded NeedsYou state",
            PrimaryDestination.Agents,
            controller.state.value.primaryDestination,
        )

        // (3) P2-3: Clicking Refresh (`refreshHubParity()`) must reload active non-1h (`6h`/`24h`) histories for
        //     online machines while skipping `1h`, unsupported, and offline machines!
        val r46OfflineMac = Machine(id = "mac-r46-off", name = "Offline Mac", online = false)
        val r46HistoryCalls = mutableListOf<Pair<String, MetricRange>>()
        val r46PrevMetricsApi = controller.machineMetricsApiOverrideForTest
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(machines = emptyList())
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
                r46HistoryCalls += machineId to range
                return MetricsHistory(
                    range = range.wire,
                    metrics = MachineMetrics(
                        machineId = machineId,
                        online = true,
                        latest = MetricSample(t = 5000L, cpu = 42.0),
                        points = listOf(MetricPoint(t = 4900L, cpu = 35.0), MetricPoint(t = 5000L, cpu = 42.0)),
                    ),
                )
            }
        }
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    activeWebDestination = HubWebDestination.Machines,
                    settingsOpen = false,
                    forceWebParity = false,
                    machines = listOf(r40Mac, r46Mac2, r46OfflineMac),
                    machineTelemetry = SpatialMachineTelemetryState(
                        hubGeneration = r46Gen,
                        metricsUnsupported = false,
                        historyByMachine = mapOf(
                            r40Mac.id to persona.spacepro.state.SpatialMachineHistoryState(
                                selectedRange = MetricRange.SixHours,
                                points = listOf(MetricPoint(t = 1000L, cpu = 15.0)),
                            ),
                            r46Mac2.id to persona.spacepro.state.SpatialMachineHistoryState(
                                selectedRange = MetricRange.Hour,
                                points = listOf(MetricPoint(t = 1000L, cpu = 20.0)),
                            ),
                            r46OfflineMac.id to persona.spacepro.state.SpatialMachineHistoryState(
                                selectedRange = MetricRange.Day,
                                points = listOf(MetricPoint(t = 1000L, cpu = 10.0)),
                            ),
                        ),
                    ),
                ),
            )
            val r46TrendConsumer = controller.attachMachineHistoryTrendConsumer(r40Mac.id)
            try {
                controller.refreshHubParity()
            } finally {
                controller.detachMachineHistoryTrendConsumer(r40Mac.id, r46TrendConsumer)
            }
            advanceUntilIdle()
        } finally {
            controller.machineMetricsApiOverrideForTest = r46PrevMetricsApi
        }
        assertEquals(
            "refreshHubParity() must refresh active 6h/24h histories on online machines only",
            listOf(r40Mac.id to MetricRange.SixHours),
            r46HistoryCalls,
        )
        assertEquals(
            5000L,
            controller.state.value.machineTelemetry.historyByMachine[r40Mac.id]?.points?.lastOrNull()?.t,
        )
    }

    @Test
    fun round47HardeningCoversRestoreStubFocusCleanupUsageFreshnessRouteRehydrateAndTrendSummary() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val mac = Machine(id = "mac-r47", name = "Mac Studio R47", online = true)

        // (1) P2-1: Restoring an archived session whose read-only `archived_stub` was opened via Starred recall
        // MUST replace the placeholder stub in `sessions`, clear `searchOpenedSessions`, and make it immediately
        // visible in `state.agentSessions` (both Live and Demo restore)!
        val archivedKey = persona.core.contracts.SessionKey(mac.id, "agent-arch-r47")
        val archivedSession = Session(
            machineId = mac.id,
            sessionId = archivedKey.sessionId,
            title = "Archived R47 Work",
            assistant = false,
            status = "done",
            state = "idle",
            archived = true,
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Demo,
                hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                machines = listOf(mac),
                sessions = emptyList(),
                agentLifecycle = SpatialAgentLifecycleState(
                    archivesSupported = true,
                    archivedSessions = listOf(archivedSession),
                ),
            ),
        )
        controller.ensureAgentSessionStubForTest(archivedKey, title = archivedSession.title)
        assertTrue(controller.state.value.agentSessions.none { it.key == archivedKey })
        controller.restoreArchivedAgentSession(archivedKey)
        advanceUntilIdle()
        assertTrue(
            "Demo restore must replace archived_stub so restored session appears in agentSessions",
            controller.state.value.agentSessions.any { it.key == archivedKey },
        )
        assertTrue(controller.state.value.agentLifecycle.archivedSessions.none { it.key == archivedKey })

        // Same invariant on Live restore!
        controller.teardownActiveHubForTest()
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r47", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val liveGen = controller.currentLifecycleGenForTest()
        controller.agentArchivesOverride = object : persona.core.contracts.api.AgentArchives {
            override val supported: Boolean = true
            override suspend fun list() = listOf(archivedSession)
            override suspend fun archive(key: persona.core.contracts.SessionKey) = Unit
            override suspend fun restore(key: persona.core.contracts.SessionKey) = Unit
        }
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                    machines = listOf(mac),
                    sessions = emptyList(),
                    agentLifecycle = SpatialAgentLifecycleState(
                        archivesSupported = true,
                        archivedSessions = listOf(archivedSession),
                    ),
                ),
            )
            controller.ensureAgentSessionStubForTest(archivedKey, title = archivedSession.title)
            assertTrue(controller.state.value.agentSessions.none { it.key == archivedKey })
            controller.restoreArchivedAgentSession(archivedKey)
            advanceUntilIdle()
            assertTrue(
                "Live restore must replace archived_stub so restored session appears immediately in agentSessions",
                controller.state.value.agentSessions.any { it.key == archivedKey },
            )
            assertFalse(
                "Live restore must clear archived_stub sourceKind",
                controller.state.value.sessions.first { it.key == archivedKey }.sourceKind == "archived_stub",
            )
        } finally {
            controller.agentArchivesOverride = null
        }

        // (2) P2-2: Applying Focus after a pending detached launch (before Compose attaches) must clean up
        // `subscribedSessions` and `activeTerminalSessions`, and a delayed pre-Focus attachment must NOT
        // re-subscribe or start terminal tracking, while shared non-detached consumers stay alive!
        val agentA = Session(machineId = mac.id, sessionId = "agent-a-r47", title = "Agent A", assistant = false, status = "working")
        val agentShared = Session(machineId = mac.id, sessionId = "agent-shared-r47", title = "Shared", assistant = false, status = "working")
        controller.seedTestStateForTest(
            state = controller.state.value.copy(
                machines = listOf(mac),
                sessions = listOf(agentA, agentShared),
                poppedAgentWindowKey = agentA.key,
                subwindowMode = SubwindowMode.AgentInspector(agentShared.key, persona.spacepro.state.SubwindowTab.Terminal),
            ),
            subscribed = setOf(agentA.key, agentShared.key),
            activeTerminals = setOf(agentA.key, agentShared.key),
        )
        val preFocusEpoch = controller.attachDetachedAgentWindow(agentShared.key, expectedHubGen = liveGen)
        assertNotNull(preFocusEpoch)
        // Focus runs while agentA is popped/pending-mount and agentShared is also open in AgentInspector(Terminal):
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = liveGen))
        assertNull(controller.state.value.poppedAgentWindowKey)
        assertFalse(
            "Focus must unsubscribe canceled pending detached launch A",
            agentA.key in controller.trackedSubscribedSessionsForTest(),
        )
        assertFalse(
            "Focus must stop tracking terminal for canceled pending detached launch A",
            agentA.key in controller.trackedActiveTerminalsForTest(),
        )
        // Delayed pre-Focus attachment (launchFocusEpoch = 0L) arriving after Focus must NOT re-subscribe A!
        val delayedId = controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = liveGen, launchFocusEpoch = 0L)
        assertNotNull(delayedId)
        assertFalse(
            "Delayed pre-Focus detached attachment must NOT re-subscribe session A",
            agentA.key in controller.trackedSubscribedSessionsForTest(),
        )
        assertFalse(
            "Delayed pre-Focus detached attachment must NOT start terminal tracking for A",
            agentA.key in controller.trackedActiveTerminalsForTest(),
        )

        // (3) P2-3: A faster 6h history response carrying `latest` but `usage = null` MUST NOT suppress a freshly
        // decoded dashboard daily token total!
        val initialUsage = MachineUsageCard(today = UsageTokens(input = 60L, output = 40L, requests = 2L))
        val freshUsage = MachineUsageCard(today = UsageTokens(input = 300L, output = 200L, requests = 8L))
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(mac),
                hubParity = controller.state.value.hubParity.copy(
                    machineMetrics = mapOf(
                        mac.id to MachineMetrics(
                            machineId = mac.id,
                            online = true,
                            latest = MetricSample(t = 1000L, cpu = 25.0),
                            points = listOf(MetricPoint(t = 1000L, cpu = 25.0)),
                            usage = initialUsage,
                        ),
                    ),
                ),
            ),
        )
        val dashOrderSeq = controller.startDashboardMetricsOrderSeqForTest()
        val histGate = CompletableDeferred<MetricsHistory>()
        val prevMetricsApi = controller.machineMetricsApiOverrideForTest
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = histGate.await()
        }
        try {
            // Start newer 6h history request H (orderSeq = dashOrderSeq + 1) and complete it FIRST with usage=null:
            controller.loadMachineMetricsHistory(mac.id, MetricRange.SixHours, expectedHubGen = liveGen)
            histGate.complete(
                MetricsHistory(
                    range = MetricRange.SixHours.wire,
                    metrics = MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 2000L, cpu = 48.0),
                        points = listOf(MetricPoint(t = 1900L, cpu = 40.0), MetricPoint(t = 2000L, cpu = 48.0)),
                        usage = null,
                    ),
                ),
            )
            advanceUntilIdle()
            assertEquals(100L, controller.state.value.hubParity.machineMetrics[mac.id]?.usage?.today?.total)

            // Now dashboard D (orderSeq = dashOrderSeq) arrives with same latest.t=2000 and fresh usage=500!
            controller.applyDashboardMetricsForTest(
                dashboardOrderSeq = dashOrderSeq,
                fullMetrics = mapOf(
                    mac.id to MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 2000L, cpu = 48.0),
                        points = listOf(MetricPoint(t = 2000L, cpu = 48.0)),
                        usage = freshUsage,
                    ),
                ),
            )
            assertEquals(
                "6h history without usage must NOT suppress fresh dashboard daily token total",
                500L,
                controller.state.value.hubParity.machineMetrics[mac.id]?.usage?.today?.total,
            )
        } finally {
            controller.machineMetricsApiOverrideForTest = prevMetricsApi
        }

        // (4) P2-4: Switching hub route within the same generation rehydrates cached Remote Screen targets
        // with the new hubUrl/TLS credentials and resets phase to Unknown while preserving viewOnly preference!
        val oldTarget = RemoteScreenTarget(
            machineId = mac.id,
            machineName = mac.displayName,
            hubUrl = "https://old.example.com",
            bearerToken = "tok-1",
            hubFingerprint = "fp-1",
            systemTrusted = false,
            demoMode = false,
            viewOnly = false,
            phase = ScreenPhase.Live,
        )
        val newCreds = RemoteScreenCredentials(
            hubUrl = "https://new.example.com",
            bearerToken = "tok-1",
            hubFingerprint = "fp-1",
            systemTrusted = true,
            demoMode = false,
        )
        val rehydratedMap = RemoteScreenTargets.rehydrateForRoute(mapOf(mac.id to oldTarget), newCreds)
        assertEquals("https://new.example.com", rehydratedMap[mac.id]?.hubUrl)
        assertTrue(rehydratedMap[mac.id]?.systemTrusted == true)
        assertFalse("User viewOnly=false preference must be preserved across route change", rehydratedMap[mac.id]?.viewOnly == true)
        assertEquals("Stale phase must reset to Unknown on route change", ScreenPhase.Unknown, rehydratedMap[mac.id]?.phase)
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = WorkspaceMode.Live("https://old.example.com", "h1", persona.core.contracts.api.ConnectionState.Online),
                machines = listOf(mac),
                remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://old.example.com", bearerToken = "tok-1"),
                remoteScreenTargets = mapOf(mac.id to oldTarget),
            ),
        )
        controller.simulateHubRouteChangeForTest("https://new.example.com")
        assertEquals("https://new.example.com", controller.state.value.remoteScreenTargetFor(mac.id)?.hubUrl)
        assertEquals(ScreenPhase.Unknown, controller.state.value.remoteScreenTargetFor(mac.id)?.phase)
        assertFalse(controller.state.value.remoteScreenTargetFor(mac.id)?.viewOnly == true)

        // (5) P2-5: Accessible CPU trend summary accurately reports latest, min, max, and contiguous gap count!
        val summaryWithGaps = SpatialMachineTelemetryModel.summarizeCpuTrend(
            listOf(0.20f, null, null, 0.85f, null, 0.50f),
        )
        assertNotNull(summaryWithGaps)
        assertEquals(50, summaryWithGaps!!.latestPercent)
        assertEquals(20, summaryWithGaps.minPercent)
        assertEquals(85, summaryWithGaps.maxPercent)
        assertEquals(2, summaryWithGaps.gapCount)
        assertNull(SpatialMachineTelemetryModel.summarizeCpuTrend(listOf(null, null)))
    }

    @Test
    fun round48HardeningCoversUncertainRestoreStubSwarmFocusEpochRemoteFocusSliceUsageRegressionLoopbackCredsAndExactTrendSummary() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val mac = Machine(id = "mac-r48", name = "Mac Studio R48", online = true)
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r48", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()

        // (1) P2-1: Uncertain restore of an archived session whose preserved `archived_stub` exists MUST NOT
        // falsely confirm against the placeholder stub when an authoritative snapshot omits the session!
        val archKey = persona.core.contracts.SessionKey(mac.id, "arch-stub-r48")
        val archSession = Session(
            machineId = mac.id,
            sessionId = archKey.sessionId,
            title = "Archived R48",
            assistant = false,
            status = "done",
            state = "idle",
            archived = true,
        )
        val restoreGate = CompletableDeferred<Unit>()
        controller.agentArchivesOverride = object : persona.core.contracts.api.AgentArchives {
            override val supported: Boolean = true
            override suspend fun list() = listOf(archSession)
            override suspend fun archive(key: persona.core.contracts.SessionKey) = Unit
            override suspend fun restore(key: persona.core.contracts.SessionKey) {
                restoreGate.await()
            }
        }
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                    machines = listOf(mac),
                    sessions = emptyList(),
                    agentLifecycle = SpatialAgentLifecycleState(
                        archivesSupported = true,
                        archivedSessions = listOf(archSession),
                    ),
                ),
            )
            controller.ensureAgentSessionStubForTest(archKey, title = archSession.title)
            controller.restoreArchivedAgentSession(archKey)
            runCurrent()
            // Authoritative machine snapshot omitting the archived session arrives before IOException:
            controller.reconcileMachineSessionsForTest(mac.id, emptyList())
            restoreGate.completeExceptionally(java.io.IOException("network dropped"))
            advanceUntilIdle()
            assertTrue(
                "Uncertain restore MUST NOT falsely confirm against preserved archived_stub",
                controller.state.value.agentLifecycle.isUncertain(
                    persona.spacepro.state.SpatialAgentLifecycleModel.OP_RESTORE,
                    archKey,
                ),
            )
            assertTrue(
                "Archived session must remain in archivedSessions after uncertain restore",
                controller.state.value.agentLifecycle.archivedSessions.any { it.key == archKey },
            )
        } finally {
            controller.agentArchivesOverride = null
        }

        // (2) P2-2: Focus-excluded detached attachment (epoch 0 after Focus) must NOT keep Swarm visibility eligible!
        val swarmSession = Session(machineId = mac.id, sessionId = "swarm-r48", title = "Swarm R48", assistant = false, status = "working")
        var swarmApiCalls = 0
        controller.swarmBoardApiOverrideForTest = object : persona.core.contracts.api.SwarmBoardApi {
            override suspend fun sessionSwarm(
                session: persona.core.contracts.SessionKey,
                sinceSeq: Long,
                limit: Int?,
                summary: Boolean,
            ): persona.core.contracts.api.SwarmBoardReadResult {
                swarmApiCalls += 1
                return persona.core.contracts.api.SwarmBoardReadResult.Loaded(persona.core.contracts.SwarmBoardResponse(present = false))
            }

            override suspend fun assistantSwarm(
                conversationId: String,
                machineId: String?,
                manager: String?,
                sinceSeq: Long,
                limit: Int?,
                summary: Boolean,
            ): persona.core.contracts.api.SwarmBoardReadResult {
                swarmApiCalls += 1
                return persona.core.contracts.api.SwarmBoardReadResult.Loaded(persona.core.contracts.SwarmBoardResponse(present = false))
            }
        }
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    machines = listOf(mac),
                    sessions = listOf(swarmSession),
                    subwindowMode = SubwindowMode.None,
                ),
            )
            controller.attachDetachedAgentWindow(swarmSession.key, expectedHubGen = gen)
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            // Delayed pre-Focus attachment with epoch 0:
            controller.attachDetachedAgentWindow(swarmSession.key, expectedHubGen = gen, launchFocusEpoch = 0L)
            controller.openSwarmBoard(swarmSession, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Focus-excluded detached attachment must NOT allow Swarm Board polling", 0, swarmApiCalls)
        } finally {
            controller.swarmBoardApiOverrideForTest = null
        }

        // (3) P2-3: Delayed Remote Screen attachment with pre-Focus launchFocusEpoch must resolve target=null (focusExcluded=true)!
        val screenTarget = RemoteScreenTarget(
            machineId = mac.id,
            machineName = mac.displayName,
            hubUrl = "https://hub.example.com",
            bearerToken = "tok",
            demoMode = false,
            viewOnly = false,
            phase = ScreenPhase.Live,
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(mac),
                remoteScreenTargets = mapOf(mac.id to screenTarget),
                remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://hub.example.com", bearerToken = "tok"),
            ),
        )
        val epochBeforeFocus = controller.state.value.remoteScreenFocusEpoch
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        val sliceAfterFocus = controller.state.value.toRemoteScreenWindowSlice(
            boundMachineId = mac.id,
            launchFocusEpoch = epochBeforeFocus,
        )
        assertTrue("Pre-Focus Remote Screen slice must report focusExcluded=true", sliceAfterFocus.focusExcluded)
        assertNull("Pre-Focus Remote Screen slice must gate target to null after Focus", sliceAfterFocus.target)

        // (4) P2-4: Older request carrying a newer CPU sample timestamp MUST NOT regress newer daily usage (500 -> 100)
        // in EITHER direction (Dashboard after History OR History after Dashboard)!
        val usage500 = MachineUsageCard(today = UsageTokens(input = 300L, output = 200L, requests = 5L))
        val usage100 = MachineUsageCard(today = UsageTokens(input = 60L, output = 40L, requests = 1L))
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(mac),
                hubParity = controller.state.value.hubParity.copy(machineMetrics = emptyMap()),
            ),
        )
        // Direction A: Older Dashboard (seq 1, latest.t=3000, usage=100) arrives AFTER newer History (seq 2, latest.t=2000, usage=500):
        val olderDashSeq = controller.startDashboardMetricsOrderSeqForTest()
        val newerHistGate = CompletableDeferred<MetricsHistory>()
        val prevMetricsApi = controller.machineMetricsApiOverrideForTest
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard()
            override suspend fun history(machineId: String, range: MetricRange) = newerHistGate.await()
        }
        try {
            controller.loadMachineMetricsHistory(mac.id, MetricRange.SixHours, expectedHubGen = gen)
            newerHistGate.complete(
                MetricsHistory(
                    range = MetricRange.SixHours.wire,
                    metrics = MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 2000L, cpu = 40.0),
                        points = listOf(MetricPoint(t = 2000L, cpu = 40.0)),
                        usage = usage500,
                    ),
                ),
            )
            advanceUntilIdle()
            assertEquals(500L, controller.state.value.hubParity.machineMetrics[mac.id]?.usage?.today?.total)

            controller.applyDashboardMetricsForTest(
                dashboardOrderSeq = olderDashSeq,
                fullMetrics = mapOf(
                    mac.id to MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 3000L, cpu = 60.0),
                        points = listOf(MetricPoint(t = 3000L, cpu = 60.0)),
                        usage = usage100,
                    ),
                ),
            )
            assertEquals(
                "Older dashboard with newer sample timestamp must NOT regress newer daily usage (500 -> 100)",
                500L,
                controller.state.value.hubParity.machineMetrics[mac.id]?.usage?.today?.total,
            )

            // Direction B: Older History (started BEFORE newer Dashboard) carrying newer latest.t=4000 & usage=100
            // arrives AFTER newer Dashboard (usage=500) -> must STILL preserve 500!
            val olderHistGate = CompletableDeferred<MetricsHistory>()
            controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
                override suspend fun dashboard() = MetricsDashboard()
                override suspend fun history(machineId: String, range: MetricRange) = olderHistGate.await()
            }
            controller.loadMachineMetricsHistory(mac.id, MetricRange.Day, expectedHubGen = gen)
            val newerDashSeq = controller.startDashboardMetricsOrderSeqForTest()
            controller.applyDashboardMetricsForTest(
                dashboardOrderSeq = newerDashSeq,
                fullMetrics = mapOf(
                    mac.id to MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 3500L, cpu = 55.0),
                        points = listOf(MetricPoint(t = 3500L, cpu = 55.0)),
                        usage = usage500,
                    ),
                ),
            )
            olderHistGate.complete(
                MetricsHistory(
                    range = MetricRange.Day.wire,
                    metrics = MachineMetrics(
                        machineId = mac.id,
                        online = true,
                        latest = MetricSample(t = 4000L, cpu = 70.0),
                        points = listOf(MetricPoint(t = 4000L, cpu = 70.0)),
                        usage = usage100,
                    ),
                ),
            )
            advanceUntilIdle()
            assertEquals(
                "Older history with newer sample timestamp must NOT regress newer dashboard usage (500 -> 100)",
                500L,
                controller.state.value.hubParity.machineMetrics[mac.id]?.usage?.today?.total,
            )
        } finally {
            controller.machineMetricsApiOverrideForTest = prevMetricsApi
        }

        // (5) P2-5: RemoteScreenTargets.credentialsFor(webAccess, ...) preserves WebView-compatible loopback HTTP!
        val loopbackWebAccess = persona.spacepro.state.SpatialHubEndpoints.resolveHubWebAccess(
            liveUrl = "https://127.0.0.1:18662",
            allAllowedUrls = listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662"),
            token = "tok-loop",
            fingerprint = "fp-self-signed",
            systemOrigins = emptySet(),
        )
        val loopbackCreds = RemoteScreenTargets.credentialsFor(
            webAccess = loopbackWebAccess,
            fallbackUrl = "https://127.0.0.1:18662",
            token = "tok-loop",
            fingerprint = "fp-self-signed",
            systemOrigins = emptySet(),
        )
        assertEquals("http://127.0.0.1:18660", loopbackCreds.hubUrl)
        assertTrue(loopbackCreds.systemTrusted)
        assertNull(loopbackCreds.hubFingerprint)
        val loopbackTarget = RemoteScreenTarget(
            machineId = mac.id,
            machineName = mac.displayName,
            hubUrl = "http://127.0.0.1:18660",
            bearerToken = "tok-loop",
            hubFingerprint = null,
            systemTrusted = true,
            demoMode = false,
            viewOnly = false,
            phase = ScreenPhase.Live,
        )
        val rehydratedLoopback = RemoteScreenTargets.rehydrateTargetForRoute(loopbackTarget, loopbackCreds)
        assertEquals("Loopback HTTP target must remain Live without regressing to self-signed HTTPS", ScreenPhase.Live, rehydratedLoopback.phase)

        // (6) P2-7: Accessible CPU summary computed from full undownsampled history preserves exact endpoints & extrema!
        val full84Points = List(84) { idx ->
            val cpu = when (idx) {
                0 -> 5.0
                83 -> 95.0
                else -> 40.0
            }
            MetricPoint(t = 1000L + idx * 60L, cpu = cpu)
        }
        val exactSummary = SpatialMachineTelemetryModel.summarizeCpuHistoryPoints(full84Points)
        assertNotNull(exactSummary)
        assertEquals("Exact summary must report final 95% (not downsampled midpoint 40%)", 95, exactSummary!!.latestPercent)
        assertEquals("Exact summary must report minimum 5% (not downsampled midpoint 40%)", 5, exactSummary.minPercent)
        assertEquals("Exact summary must report maximum 95% (not downsampled midpoint 40%)", 95, exactSummary.maxPercent)
        assertEquals(0, exactSummary.gapCount)
    }

    @Test
    fun round49HardeningCoversLoopbackRemoteScreenSwarmRestoreDetachedOverviewFocusAndDenseGapHistory() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val mac = Machine(id = "mac-r49", name = "Studio R49", online = true)
        val agent = Session(
            machineId = mac.id,
            sessionId = "agent-r49",
            title = "Worker R49",
            assistant = false,
            status = "working",
        )
        val swarmWorkerKey = persona.core.contracts.SessionKey(mac.id, "swarm-worker-r49")
        val swarmStub = Session(
            machineId = mac.id,
            sessionId = swarmWorkerKey.sessionId,
            title = "Swarm Worker",
            assistant = false,
            status = "idle",
            sourceKind = persona.spacepro.state.SpatialSwarmBoardModel.READ_ONLY_SWARM_STUB_SOURCE_KIND,
        )
        val archivedWorker = Session(
            machineId = mac.id,
            sessionId = swarmWorkerKey.sessionId,
            title = "Restored Worker",
            assistant = false,
            status = "idle",
            archived = true,
            sourceKind = "claude",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r49", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agent, swarmStub),
            hubUrl = "https://127.0.0.1:18662",
            candidates = listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662"),
            token = "tok-r49",
            fingerprint = "fp-self-signed-r49",
        )
        val gen = controller.currentLifecycleGenForTest()
        val loopbackWebAccess = persona.spacepro.state.SpatialHubEndpoints.resolveHubWebAccess(
            liveUrl = "https://127.0.0.1:18662",
            allAllowedUrls = listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662"),
            token = "tok-r49",
            fingerprint = "fp-self-signed-r49",
            systemOrigins = emptySet(),
        )
        val loopbackCreds = RemoteScreenTargets.credentialsFor(
            webAccess = loopbackWebAccess,
            fallbackUrl = "https://127.0.0.1:18662",
            token = "tok-r49",
            fingerprint = "fp-self-signed-r49",
            systemOrigins = emptySet(),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                machines = listOf(mac),
                sessions = listOf(agent, swarmStub),
                hubWebAccess = loopbackWebAccess,
                remoteScreenCredentials = loopbackCreds,
                remoteScreenTargets = mapOf(
                    mac.id to RemoteScreenTarget(
                        machineId = mac.id,
                        machineName = mac.displayName,
                        hubUrl = "http://127.0.0.1:18660",
                        bearerToken = "tok-r49",
                        hubFingerprint = null,
                        systemTrusted = true,
                        demoMode = false,
                        viewOnly = false,
                        phase = ScreenPhase.Live,
                    ),
                ),
                agentLifecycle = controller.state.value.agentLifecycle.copy(
                    archivesSupported = true,
                    archivedSessions = listOf(archivedWorker),
                ),
            ),
        )

        // (1) P2-1: Loopback Remote Screen recall uses credentialsFor() so hubFingerprint stays null and Live phase is preserved!
        val screenAttachId = controller.attachRemoteScreenWindow(mac.id, expectedHubGen = gen)
        assertNotNull(screenAttachId)
        controller.openRemoteScreenWindow(null, mac, expectedHubGen = gen)
        val recalledTarget = controller.state.value.remoteScreenTargets[mac.id]!!
        assertEquals("http://127.0.0.1:18660", recalledTarget.hubUrl)
        assertNull("Loopback HTTP initial target must NOT restore HTTPS fingerprint", recalledTarget.hubFingerprint)
        assertTrue(recalledTarget.systemTrusted)
        assertEquals("Loopback Remote Screen recall must preserve Live phase", ScreenPhase.Live, recalledTarget.phase)
        val rehydratedAfterRecall = RemoteScreenTargets.rehydrateTargetForRoute(recalledTarget, loopbackCreds)
        assertEquals("Completion rehydration on loopback HTTP must preserve Live phase", ScreenPhase.Live, rehydratedAfterRecall.phase)

        // (2) P2-2: Restoring an archived worker whose session was opened as a read-only Swarm placeholder MUST replace swarm_stub!
        val prevArchives = controller.agentArchivesOverride
        try {
            controller.agentArchivesOverride = object : persona.core.contracts.api.AgentArchives {
                override val supported: Boolean = true
                override suspend fun list(): List<Session> = listOf(archivedWorker)
                override suspend fun archive(key: persona.core.contracts.SessionKey) = Unit
                override suspend fun restore(key: persona.core.contracts.SessionKey) = Unit
            }
            controller.restoreArchivedAgentSession(swarmWorkerKey)
            advanceUntilIdle()
            val restoredLiveRow = controller.state.value.sessions.firstOrNull { it.key == swarmWorkerKey }
            assertNotNull("Live restore must keep/replace session row", restoredLiveRow)
            assertFalse(
                "Live restore must replace read-only swarm_stub placeholder with real writable session",
                persona.spacepro.state.SpatialSwarmBoardModel.isReadOnlySwarmStub(restoredLiveRow),
            )
            assertFalse(restoredLiveRow!!.archived)
            assertTrue("Restored session must appear in agentSessions for Desk presets", controller.state.value.agentSessions.any { it.key == swarmWorkerKey })
        } finally {
            controller.agentArchivesOverride = prevArchives
        }
        // Also verify Demo restore replaces read-only swarm_stub!
        val demoController = SpatialAppController(scope = TestScope(dispatcher))
        demoController.seedTestStateForTest(
            demoController.state.value.copy(
                workspaceMode = WorkspaceMode.Demo,
                hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                machines = listOf(mac),
                sessions = listOf(swarmStub),
                agentLifecycle = demoController.state.value.agentLifecycle.copy(
                    archivesSupported = true,
                    archivedSessions = listOf(archivedWorker),
                ),
            ),
        )
        demoController.restoreArchivedAgentSession(swarmWorkerKey)
        val restoredDemoRow = demoController.state.value.sessions.firstOrNull { it.key == swarmWorkerKey }
        assertNotNull(restoredDemoRow)
        assertFalse(
            "Demo restore must replace read-only swarm_stub placeholder with real writable session",
            persona.spacepro.state.SpatialSwarmBoardModel.isReadOnlySwarmStub(restoredDemoRow),
        )
        assertTrue(demoController.state.value.agentSessions.any { it.key == swarmWorkerKey })

        // (3) P2-3: Focus-excluded detached Agent window slice clears session/computer and marks focusExcluded=true!
        val preFocusEpoch = controller.state.value.detachedFocusEpoch
        val preFocusSlice = controller.state.value.toDetachedAgentWindowSlice(agent.key, launchFocusEpoch = preFocusEpoch)
        assertFalse(preFocusSlice.focusExcluded)
        assertEquals(agent.key, preFocusSlice.session?.key)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        assertTrue(
            "Focus must increment detachedFocusEpoch in SpatialUiState",
            controller.state.value.detachedFocusEpoch > preFocusEpoch,
        )
        val excludedDetachedSlice = controller.state.value.toDetachedAgentWindowSlice(agent.key, launchFocusEpoch = preFocusEpoch)
        assertTrue("Pre-Focus detached Agent slice must report focusExcluded=true", excludedDetachedSlice.focusExcluded)
        assertNull("Focus-excluded detached Agent slice must withhold session to disable actions/composer", excludedDetachedSlice.session)
        assertNull("Focus-excluded detached Agent slice must withhold computer", excludedDetachedSlice.computer)

        // (4) P2-4: Delayed Overview mounts after Focus are rejected, excluded from Glance rendering, and stay unregistered!
        assertFalse("Delayed Overview mount after Focus must be rejected", controller.setOverviewWindowOpen(true, launchFocusEpoch = 0L))
        assertFalse("overviewWindowOpen must stay false after rejected delayed mount", controller.state.value.overviewWindowOpen)
        val excludedOverviewSlice = controller.state.value.toOverviewWindowSlice(launchFocusEpoch = 0L)
        assertTrue("Focus-excluded Overview slice must report focusExcluded=true", excludedOverviewSlice.focusExcluded)
        assertFalse("Focus-excluded Overview slice must report connected=false", excludedOverviewSlice.connected)
        assertFalse("OverviewGlance derived from Focus-excluded slice must report connected=false", OverviewGlance.from(excludedOverviewSlice).connected)
        // Applying Overview-opening Desk preset clears Focus exclusion for the new epoch while stale epoch 0 stays excluded!
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))
        assertTrue(
            "Stale pre-Focus Overview launch epoch 0 must STILL be excluded even after DualReview reopens Overview",
            controller.state.value.toOverviewWindowSlice(launchFocusEpoch = 0L).focusExcluded,
        )
        val currentOverviewEpoch = controller.state.value.overviewFocusEpoch
        assertFalse(
            "Fresh post-Focus Overview launch epoch must be eligible",
            controller.state.value.toOverviewWindowSlice(launchFocusEpoch = currentOverviewEpoch).focusExcluded,
        )
        assertTrue(
            "Fresh post-Focus Overview mount must register open",
            controller.setOverviewWindowOpen(true, launchFocusEpoch = currentOverviewEpoch),
        )
        assertTrue(controller.state.value.overviewWindowOpen)

        // (5) P2-5: Dense intermittent gaps (1 gap per 3-point bucket across 84 points) must retain valid history & summary!
        val denseGap84 = List(84) { idx ->
            if (idx % 3 == 1) {
                MetricPoint(t = 1000L + idx * 60L, gap = true)
            } else {
                MetricPoint(t = 1000L + idx * 60L, cpu = idx.toDouble())
            }
        }
        val presentation = SpatialMachineTelemetryModel.buildCpuHistoryPresentation(denseGap84)
        assertFalse("Downsampled sparkline may collapse to empty when every bucket has a gap", presentation.hasSparkline)
        assertTrue("History availability MUST be based on original samples, not downsampled sparkline buckets", presentation.hasValidHistory)
        val summary = presentation.summary!!
        assertEquals(83, summary.latestPercent)
        assertEquals(0, summary.minPercent)
        assertEquals(83, summary.maxPercent)
        assertEquals(28, summary.gapCount)
    }

    @Test
    fun round50HardeningCoversSwarmRestoreTerminalOverviewAttachmentsLoopbackHttpOsRefreshVisibleHistoryAndDoubleRounding() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macUnknownOs = Machine(id = "mac-r50", name = "Workstation R50", online = true, os = null)
        val swarmWorkerKey = persona.core.contracts.SessionKey(macUnknownOs.id, "swarm-r50")
        val swarmStub = Session(
            machineId = macUnknownOs.id,
            sessionId = swarmWorkerKey.sessionId,
            title = "Swarm Worker R50",
            assistant = false,
            status = "idle",
            sourceKind = persona.spacepro.state.SpatialSwarmBoardModel.READ_ONLY_SWARM_STUB_SOURCE_KIND,
        )
        val archivedWorker = Session(
            machineId = macUnknownOs.id,
            sessionId = swarmWorkerKey.sessionId,
            title = "Restored Worker R50",
            assistant = false,
            status = "working",
            archived = true,
            sourceKind = "claude",
        )
        var terminalFetches = 0
        val fakeTerm = object : persona.core.contracts.api.TerminalTransport {
            override val connection = kotlinx.coroutines.flow.MutableStateFlow(persona.core.contracts.api.ConnectionState.Online)
            override val features = kotlinx.coroutines.flow.MutableStateFlow(emptySet<String>())
            override val events = kotlinx.coroutines.flow.MutableSharedFlow<persona.core.contracts.ServerEvent>()
            override fun subscribe(
                key: persona.core.contracts.SessionKey,
                epoch: String?,
                after: Int,
                size: persona.core.contracts.api.TerminalSize?,
                takeover: Boolean,
            ): Boolean {
                terminalFetches += 1
                return true
            }
            override fun unsubscribe(key: persona.core.contracts.SessionKey) = Unit
            override fun input(
                key: persona.core.contracts.SessionKey,
                text: String,
                size: persona.core.contracts.api.TerminalSize?,
                scroll: Int,
                at: persona.core.contracts.api.TerminalCellPosition?,
                click: persona.core.contracts.api.TerminalCellPosition?,
            ): Boolean = true
            override suspend fun screen(key: persona.core.contracts.SessionKey): persona.core.contracts.api.TerminalScreen {
                terminalFetches += 1
                return persona.core.contracts.api.TerminalScreen("restored-terminal")
            }
        }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r50", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(swarmStub),
            terminalTransport = fakeTerm,
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                hubFeatures = setOf(persona.core.contracts.api.AgentArchives.FEATURE),
                machines = listOf(macUnknownOs),
                sessions = listOf(swarmStub),
                agentLifecycle = controller.state.value.agentLifecycle.copy(
                    archivesSupported = true,
                    archivedSessions = listOf(archivedWorker),
                ),
            ),
        )

        // (1) P2-1: Restoring a Swarm placeholder mounted in a Detached Agent Window MUST immediately recover its terminal!
        val detachedId = controller.attachDetachedAgentWindow(swarmWorkerKey, expectedHubGen = gen)
        assertNotNull(detachedId)
        assertTrue("Swarm stub must NOT track terminal before restore", controller.trackedActiveTerminalsForTest().isEmpty())
        val prevArchives = controller.agentArchivesOverride
        try {
            controller.agentArchivesOverride = object : persona.core.contracts.api.AgentArchives {
                override val supported: Boolean = true
                override suspend fun list(): List<Session> = listOf(archivedWorker)
                override suspend fun archive(key: persona.core.contracts.SessionKey) = Unit
                override suspend fun restore(key: persona.core.contracts.SessionKey) = Unit
            }
            controller.restoreArchivedAgentSession(swarmWorkerKey)
            advanceUntilIdle()
            assertTrue(
                "Restoring a mounted Swarm placeholder MUST immediately track and attach its terminal",
                swarmWorkerKey in controller.trackedActiveTerminalsForTest(),
            )
            assertTrue("Terminal preview fetch must fire on promoted Swarm stub restore", terminalFetches >= 1)
        } finally {
            controller.agentArchivesOverride = prevArchives
        }

        // (2) P2-2: Stale pre-Focus Overview disposal MUST NOT unregister a freshly reopened post-Focus Overview window!
        val preFocusOverviewId = controller.attachOverviewWindow(launchFocusEpoch = 0L)
        assertNotNull(preFocusOverviewId)
        assertTrue(controller.state.value.overviewWindowOpen)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))
        val postFocusEpoch = controller.state.value.overviewFocusEpoch
        val postFocusOverviewId = controller.attachOverviewWindow(launchFocusEpoch = postFocusEpoch)
        assertNotNull(postFocusOverviewId)
        // Old pre-Focus mount disposes AFTER fresh post-Focus mount registered:
        controller.detachOverviewWindow(preFocusOverviewId)
        assertTrue(
            "Disposing stale pre-Focus Overview mount must NOT clear overviewWindowOpen for active post-Focus mount",
            controller.state.value.overviewWindowOpen,
        )
        assertTrue(
            "Save current layout must preserve overviewOpen=true after stale Overview disposal",
            controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.overviewOpen,
        )
        // Disposing the active post-Focus mount finally clears overviewWindowOpen:
        controller.detachOverviewWindow(postFocusOverviewId)
        assertFalse(controller.state.value.overviewWindowOpen)

        // (3) P2-3: Switching from self-signed loopback HTTPS (with HTTP fallback) to direct loopback HTTP keeps Live phase!
        val fallbackWebAccess = persona.spacepro.state.SpatialHubEndpoints.resolveHubWebAccess(
            liveUrl = "https://127.0.0.1:18662",
            allAllowedUrls = listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662"),
            token = "tok-r50",
            fingerprint = "fp-self-signed-r50",
            systemOrigins = emptySet(),
        )
        val directWebAccess = persona.spacepro.state.SpatialHubEndpoints.resolveHubWebAccess(
            liveUrl = "http://127.0.0.1:18660",
            allAllowedUrls = listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662"),
            token = "tok-r50",
            fingerprint = "fp-self-signed-r50",
            systemOrigins = emptySet(),
        )
        val fallbackCreds = RemoteScreenTargets.credentialsFor(fallbackWebAccess, "https://127.0.0.1:18662", "tok-r50", "fp-self-signed-r50", emptySet())
        val directCreds = RemoteScreenTargets.credentialsFor(directWebAccess, "http://127.0.0.1:18660", "tok-r50", "fp-self-signed-r50", emptySet())
        assertEquals("Direct loopback HTTP credentials must match loopback HTTP fallback credentials", fallbackCreds, directCreds)
        assertNull(directCreds.hubFingerprint)
        assertTrue(directCreds.systemTrusted)
        val liveLoopbackTarget = RemoteScreenTarget(
            machineId = macUnknownOs.id,
            machineName = macUnknownOs.displayName,
            hubUrl = fallbackCreds.hubUrl,
            bearerToken = fallbackCreds.bearerToken,
            hubFingerprint = fallbackCreds.hubFingerprint,
            systemTrusted = fallbackCreds.systemTrusted,
            demoMode = false,
            viewOnly = false,
            phase = ScreenPhase.Live,
        )
        assertEquals(
            "Rehydrating from loopback HTTPS fallback to direct loopback HTTP must keep Live phase",
            ScreenPhase.Live,
            RemoteScreenTargets.rehydrateTargetForRoute(liveLoopbackTarget, directCreds).phase,
        )

        // (4) P2-4: Authoritative MachinesEvent updating os (null -> windows) refreshes cached Remote Screen target OS while keeping phase!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macUnknownOs),
                remoteScreenTargets = mapOf(
                    macUnknownOs.id to liveLoopbackTarget.copy(os = null),
                ),
            ),
        )
        val macWindows = macUnknownOs.copy(name = "Windows Workstation R50", os = "windows")
        controller.applyServerEventForTest(persona.core.contracts.MachinesEvent(listOf(macWindows)), expectedHubGen = gen)
        val refreshedTarget = controller.state.value.remoteScreenTargets[macUnknownOs.id]!!
        assertEquals(persona.core.contracts.api.ComputerOs.Windows, refreshedTarget.os)
        assertEquals("Windows Workstation R50", refreshedTarget.machineName)
        assertEquals("Refreshing cached machine metadata must preserve Live phase", ScreenPhase.Live, refreshedTarget.phase)

        // (5) P2-5: Hidden/collapsed non-1h history charts MUST NOT continue polling on periodic refreshHubParity()!
        val histCalls = mutableListOf<Pair<String, MetricRange>>()
        val prevMetrics = controller.machineMetricsApiOverrideForTest
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(machines = emptyList())
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
                histCalls += machineId to range
                return MetricsHistory(
                    range = range.wire,
                    metrics = MachineMetrics(
                        machineId = machineId,
                        online = true,
                        latest = MetricSample(t = 6000L, cpu = 45.0),
                        points = listOf(MetricPoint(t = 5900L, cpu = 40.0), MetricPoint(t = 6000L, cpu = 45.0)),
                    ),
                )
            }
        }
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    activeWebDestination = HubWebDestination.Machines,
                    settingsOpen = false,
                    forceWebParity = false,
                    machines = listOf(macWindows),
                    machineTelemetry = SpatialMachineTelemetryState(
                        hubGeneration = gen,
                        metricsUnsupported = false,
                        historyByMachine = mapOf(
                            macWindows.id to persona.spacepro.state.SpatialMachineHistoryState(
                                selectedRange = MetricRange.SixHours,
                                points = listOf(MetricPoint(t = 1000L, cpu = 20.0)),
                            ),
                        ),
                    ),
                ),
            )
            // With NO visible expanded trend consumer (collapsed or navigated to Assistant): zero history polls!
            controller.refreshHubParity()
            advanceUntilIdle()
            assertTrue("Hidden/collapsed 6h history must NOT poll on refreshHubParity()", histCalls.isEmpty())
            // Mount & expand consumer -> refreshHubParity() polls 6h history once:
            val trendConsumer = controller.attachMachineHistoryTrendConsumer(macWindows.id)
            controller.refreshHubParity()
            advanceUntilIdle()
            assertEquals(listOf(macWindows.id to MetricRange.SixHours), histCalls)
            // Collapse / navigate away -> detaches consumer -> subsequent refreshHubParity() does NOT poll!
            controller.detachMachineHistoryTrendConsumer(macWindows.id, trendConsumer)
            controller.refreshHubParity()
            advanceUntilIdle()
            assertEquals("Detached/collapsed 6h history must stop polling immediately", 1, histCalls.size)
        } finally {
            controller.machineMetricsApiOverrideForTest = prevMetrics
        }

        // (6) P3: summarizeCpuHistoryPoints rounds directly from Double without Float loss (52.5% -> 53%, matching cpuPercent)!
        val halfPoint = MetricPoint(t = 7000L, cpu = 52.5)
        val exactSummary = SpatialMachineTelemetryModel.summarizeCpuHistoryPoints(listOf(halfPoint))!!
        assertEquals(
            "Accessible summary must round 52.5% to 53% directly from Double (matching cpuPercent)",
            SpatialMachineTelemetryModel.cpuPercent(MetricSample(t = 7000L, cpu = 52.5)),
            exactSummary.latestPercent,
        )
        assertEquals(53, exactSummary.minPercent)
        assertEquals(53, exactSummary.maxPercent)
    }

    @Test
    fun round51HardeningCoversRenameStreamStabilityGuardedStaleCloseReopenFreshMetadataAndDestinationFencedHistory() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macUnknown = Machine(id = "mac-r51", name = "Studio R51", online = true, os = null)
        val agent = Session(
            machineId = macUnknown.id,
            sessionId = "agent-r51",
            title = "Worker R51",
            assistant = false,
            status = "working",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r51", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agent),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macUnknown),
                sessions = listOf(agent),
            ),
        )

        // (1) P2-3: Reopening Remote Screen with a stale caller Machine object MUST resolve the authoritative
        //     machine metadata (name + OS) under lock instead of reverting Windows -> null!
        controller.openRemoteScreenWindow(null, macUnknown, expectedHubGen = gen)
        assertNull(controller.state.value.remoteScreenTargets[macUnknown.id]?.os)
        val macWindows = macUnknown.copy(name = "Studio R51 Windows", os = "windows")
        controller.applyServerEventForTest(persona.core.contracts.MachinesEvent(listOf(macWindows)), expectedHubGen = gen)
        assertEquals(persona.core.contracts.api.ComputerOs.Windows, controller.state.value.remoteScreenTargets[macUnknown.id]?.os)
        // Reopen with stale captured macUnknown (os = null, old name):
        controller.openRemoteScreenWindow(null, macUnknown, expectedHubGen = gen)
        val targetAfterReopen = controller.state.value.remoteScreenTargets[macUnknown.id]!!
        assertEquals(
            "Reopening Remote Screen with stale caller Machine must NOT revert authoritative Windows OS to null",
            persona.core.contracts.api.ComputerOs.Windows,
            targetAfterReopen.os,
        )
        assertEquals(
            "Reopening Remote Screen with stale caller Machine must preserve authoritative display name",
            "Studio R51 Windows",
            targetAfterReopen.machineName,
        )

        // (2) P2-2: Stale pre-Focus Overview / Detached Agent / Remote Screen close guards MUST NOT issue OS
        //     closeWindowContainer calls when a freshly reopened post-Focus window owns that shared tag!
        val fakeCtx = android.content.ContextWrapper(null)
        var overviewCloses = 0
        var agentCloses = 0
        var screenCloses = 0
        persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = { overviewCloses += 1 }
        persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, _ -> agentCloses += 1 }
        persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { _ -> screenCloses += 1 }
        try {
            // Overview: attach epoch 0 -> Focus -> DualReview -> attach epoch 1 -> stale epoch 0 attach/close must NOT close fresh Overview!
            val ov0 = controller.attachOverviewWindow(launchFocusEpoch = 0L)
            assertNotNull(ov0)
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            // While Focus IS active and no post-Focus Overview exists, stale close DOES fire:
            controller.closeExcludedOverviewWindowIfStale(fakeCtx)
            assertEquals("Stale Overview close should fire while Focus is active with no fresh Overview", 1, overviewCloses)
            // Reopen via DualReview and register fresh post-Focus Overview:
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))
            val ov1Epoch = controller.state.value.overviewFocusEpoch
            val ov1 = controller.attachOverviewWindow(launchFocusEpoch = ov1Epoch)
            assertNotNull(ov1)
            // Delayed epoch-0 attachment with Context is rejected AND must NOT issue an OS close on the fresh Overview!
            assertNull(controller.attachOverviewWindow(launchFocusEpoch = 0L, context = fakeCtx))
            controller.closeExcludedOverviewWindowIfStale(fakeCtx)
            assertEquals("Stale Overview mount/effect must NOT close a freshly reopened Overview", 1, overviewCloses)
            controller.detachOverviewWindow(ov0)
            controller.detachOverviewWindow(ov1)

            // Detached Agent & Remote Screen: stale epoch-0 close must fire when excluded with no fresh mount,
            // and MUST NOT fire once a post-Focus mount owns the same shared tag!
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            controller.closeExcludedDetachedAgentWindowIfStale(fakeCtx, agent.key, excludedFocusEpoch = 0L)
            controller.closeExcludedRemoteScreenWindowIfStale(fakeCtx, macWindows.id, excludedFocusEpoch = 0L)
            assertEquals(1, agentCloses)
            assertEquals(1, screenCloses)
            val freshAgentAttach = controller.attachDetachedAgentWindow(agent.key, expectedHubGen = gen)
            val freshScreenAttach = controller.attachRemoteScreenWindow(macWindows.id, expectedHubGen = gen)
            assertNotNull(freshAgentAttach)
            assertNotNull(freshScreenAttach)
            controller.closeExcludedDetachedAgentWindowIfStale(fakeCtx, agent.key, excludedFocusEpoch = 0L)
            controller.closeExcludedRemoteScreenWindowIfStale(fakeCtx, macWindows.id, excludedFocusEpoch = 0L)
            assertEquals("Stale detached Agent effect must NOT close freshly reopened Agent window", 1, agentCloses)
            assertEquals("Stale Remote Screen effect must NOT close freshly reopened Remote Screen window", 1, screenCloses)
        } finally {
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
        }

        // (3) P3: Navigating from Machines to Inbox synchronously skips non-1h history refresh even BEFORE
        //     Compose disposes the expanded trend consumer!
        val histCalls = mutableListOf<Pair<String, MetricRange>>()
        val prevMetrics = controller.machineMetricsApiOverrideForTest
        controller.machineMetricsApiOverrideForTest = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(machines = emptyList())
            override suspend fun history(machineId: String, range: MetricRange): MetricsHistory {
                histCalls += machineId to range
                return MetricsHistory(
                    range = range.wire,
                    metrics = MachineMetrics(
                        machineId = machineId,
                        online = true,
                        latest = MetricSample(t = 8000L, cpu = 30.0),
                        points = listOf(MetricPoint(t = 7900L, cpu = 25.0), MetricPoint(t = 8000L, cpu = 30.0)),
                    ),
                )
            }
        }
        val consumerId = controller.attachMachineHistoryTrendConsumer(macWindows.id)
        try {
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    activeWebDestination = HubWebDestination.Machines,
                    settingsOpen = false,
                    forceWebParity = false,
                    machines = listOf(macWindows),
                    machineTelemetry = SpatialMachineTelemetryState(
                        hubGeneration = gen,
                        metricsUnsupported = false,
                        historyByMachine = mapOf(
                            macWindows.id to persona.spacepro.state.SpatialMachineHistoryState(
                                selectedRange = MetricRange.SixHours,
                                points = listOf(MetricPoint(t = 1000L, cpu = 10.0)),
                            ),
                        ),
                    ),
                ),
            )
            // Navigate to Inbox (synchronously triggers refreshHubParity before Compose disposes consumerId!):
            controller.openHubWebDestination(HubWebDestination.Inbox, forceWeb = false, expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(
                "Leaving Machines for Inbox must NOT trigger a hidden 6h history refresh even before trend disposal",
                histCalls.isEmpty(),
            )
            // Returning to native Machines allows refreshHubParity() to refresh the visible 6h chart:
            controller.openHubWebDestination(HubWebDestination.Machines, forceWeb = false, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(listOf(macWindows.id to MetricRange.SixHours), histCalls)
        } finally {
            controller.detachMachineHistoryTrendConsumer(macWindows.id, consumerId)
            controller.machineMetricsApiOverrideForTest = prevMetrics
        }
    }

    @Test
    fun round52HardeningCoversStaleDetachedAndRemoteScreenDisposalPreservingFreshLaunchAndFallbackTracking() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r52-a", name = "Mac A", online = true, os = "macos")
        val macB = Machine(id = "mac-r52-b", name = "Mac B", online = true, os = "macos")
        val macOffline = Machine(id = "mac-r52-off", name = "Offline Mac", online = false, os = "linux")
        val agent = Session(
            machineId = macA.id,
            sessionId = "agent-r52",
            title = "Worker R52",
            assistant = false,
            status = "working",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r52", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agent),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB, macOffline),
                sessions = listOf(agent),
            ),
        )

        // (1) P2-2: Stale pre-Focus Remote Screen A disposal MUST NOT switch activeRemoteScreenMachineId to B
        //     when A was explicitly reopened after Focus (pending fresh mount)!
        controller.openRemoteScreenWindow(null, macA, expectedHubGen = gen)
        val staleAttachA = controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen)
        assertNotNull(staleAttachA)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        // Open and mount B post-Focus:
        controller.openRemoteScreenWindow(null, macB, expectedHubGen = gen)
        val freshAttachB = controller.attachRemoteScreenWindow(macB.id, expectedHubGen = gen)
        assertNotNull(freshAttachB)
        assertEquals(macB.id, controller.state.value.activeRemoteScreenMachineId)
        // Explicitly reopen A post-Focus (before A's fresh container mounts):
        controller.openRemoteScreenWindow(null, macA, expectedHubGen = gen)
        assertEquals(macA.id, controller.state.value.activeRemoteScreenMachineId)
        // Old pre-Focus A attachment disposes BEFORE fresh A mounts -> active computer MUST STAY macA!
        controller.detachRemoteScreenWindow(macA.id, expectedHubGen = gen, attachmentId = staleAttachA)
        assertEquals(
            "Stale pre-Focus A disposal must NOT overwrite activeRemoteScreenMachineId with B while fresh A launch owns it",
            macA.id,
            controller.state.value.activeRemoteScreenMachineId,
        )
        // Fresh A mounts and Save Current Layout persists macA (NOT macB):
        val freshAttachA = controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen)
        assertNotNull(freshAttachA)
        assertEquals(macA.id, controller.state.value.activeRemoteScreenMachineId)
        assertEquals(macA.id, controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.remoteScreenMachineId)

        // (2) P2-1: Stale pre-Focus Detached Agent disposal MUST NOT clear fresh post-Focus pending launch
        //     or allow stale-close guard to close the freshly launched container!
        val fakeCtx = android.content.ContextWrapper(null)
        var agentCloses = 0
        var screenCloses = 0
        persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, _ -> agentCloses += 1 }
        persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { _ -> screenCloses += 1 }
        persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
        try {
            val staleAgentAttach = controller.attachDetachedAgentWindow(agent.key, expectedHubGen = gen, launchFocusEpoch = 0L)
            assertNotNull(staleAgentAttach)
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            // Simulate a post-Focus launch of agent.key (before fresh container mounts):
            controller.popOutAgentWindow(fakeCtx, agent.key, expectedHubGen = gen)
            assertEquals(agent.key, controller.state.value.poppedAgentWindowKey)
            // Dispose the stale epoch-0 attachment -> must NOT clear poppedAgentWindowKey or launch ownership!
            controller.detachAgentWindow(agent.key, expectedHubGen = gen, attachmentId = staleAgentAttach)
            assertEquals(
                "Stale pre-Focus detached disposal must preserve freshly reopened poppedAgentWindowKey",
                agent.key,
                controller.state.value.poppedAgentWindowKey,
            )
            // Stale-close guard must REFUSE to close the freshly launched agent container!
            controller.closeExcludedDetachedAgentWindowIfStale(fakeCtx, agent.key, excludedFocusEpoch = 0L)
            assertEquals("Stale-close guard must NOT close freshly launched Agent after stale disposal", 0, agentCloses)

            // (3) P2-3: Fallback Remote Screen launch for an offline computer protects against stale close when
            //     launched==true AND cleans up launch marker when launched==false!
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            controller.handleIncomingCommand(
                fakeCtx,
                persona.spacepro.hooks.PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen(machineId = macOffline.id),
            )
            controller.closeExcludedRemoteScreenWindowIfStale(fakeCtx, macOffline.id, excludedFocusEpoch = 0L)
            assertEquals("Active fallback Remote Screen launch must block stale pre-Focus close", 0, screenCloses)
            // Now test failed fallback launch cleans up marker cleanly after a new Focus epoch:
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> false }
            controller.handleIncomingCommand(
                fakeCtx,
                persona.spacepro.hooks.PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen(machineId = macOffline.id),
            )
            controller.closeExcludedRemoteScreenWindowIfStale(fakeCtx, macOffline.id, excludedFocusEpoch = 0L)
            assertEquals("Failed fallback launch must clean up launch marker cleanly", 1, screenCloses)
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
        }
    }

    @Test
    fun round53HardeningCoversPostFocusScreenPhasePendingAgentSaveSupersededPresetAbortAndPreLaunchOwnership() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val mac = Machine(id = "mac-r53", name = "Studio R53", online = true, os = "macos")
        val agentA = Session(machineId = mac.id, sessionId = "agent-r53-a", title = "Agent A", assistant = false, status = "working")
        val agentB = Session(machineId = mac.id, sessionId = "agent-r53-b", title = "Agent B", assistant = false, status = "working")
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r53", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(mac),
                sessions = listOf(agentA, agentB),
            ),
        )

        // (1) P2-1: Reopening Remote Screen after Focus while pre-Focus attachment is still mounted MUST NOT inherit stale Live phase!
        controller.openRemoteScreenWindow(null, mac, expectedHubGen = gen)
        val preFocusScreenId = controller.attachRemoteScreenWindow(mac.id, expectedHubGen = gen)
        assertNotNull(preFocusScreenId)
        controller.setRemoteScreenPhase(mac.id, ScreenPhase.Live, expectedHubGen = gen)
        assertEquals(ScreenPhase.Live, controller.state.value.remoteScreenTargets[mac.id]?.phase)
        assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
        // Pre-Focus screen attachment is STILL mounted; reopening post-Focus must reset phase to Unknown!
        controller.openRemoteScreenWindow(null, mac, expectedHubGen = gen)
        assertEquals(
            "Reopening Remote Screen after Focus while pre-Focus attachment remains mounted must NOT inherit Live phase",
            ScreenPhase.Unknown,
            controller.state.value.remoteScreenTargets[mac.id]?.phase,
        )
        controller.detachRemoteScreenWindow(mac.id, expectedHubGen = gen, attachmentId = preFocusScreenId)

        // (2) P2-2: Save Current Layout preserves BOTH pending-launch Agent A and mounted Agent B after Focus & stale A disposal!
        val fakeCtx = android.content.ContextWrapper(null)
        persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
        persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
        try {
            val staleAId = controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen, launchFocusEpoch = 0L)
            assertNotNull(staleAId)
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            // Launch both A and B post-Focus:
            controller.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen)
            controller.popOutAgentWindow(fakeCtx, agentB.key, expectedHubGen = gen)
            // Mount B first, then dispose stale pre-Focus A before fresh A mounts:
            val freshBId = controller.attachDetachedAgentWindow(agentB.key, expectedHubGen = gen)
            assertNotNull(freshBId)
            controller.detachAgentWindow(agentA.key, expectedHubGen = gen, attachmentId = staleAId)
            val saved = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertTrue("Save Current Layout must keep pending post-Focus Agent A", agentA.key in saved.normalizedDetachedKeys)
            assertTrue("Save Current Layout must keep mounted post-Focus Agent B", agentB.key in saved.normalizedDetachedKeys)
            controller.detachAgentWindow(agentB.key, expectedHubGen = gen, attachmentId = freshBId)

            // (3) P2-3: Injecting Focus during Multi-Agent Command's first Agent launch aborts remaining launches!
            val openedAgents = mutableListOf<String>()
            val openedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { _ -> }
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, sid, _, _ ->
                openedAgents += sid
                if (openedAgents.size == 1) {
                    // Focus supersedes Multi-Agent Command mid-launch!
                    controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen)
                }
                true
            }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { mid, _, _ ->
                openedScreens += mid
                true
            }
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.MultiAgentCommand, expectedHubGen = gen))
            assertEquals("Superseded Multi-Agent Command must NOT launch second Agent after Focus intervened", 1, openedAgents.size)
            assertEquals("Superseded first Agent launch must be closed once Focus intervened mid-launch", openedAgents, closedAgents)
            assertTrue("Superseded Multi-Agent Command must NOT launch Remote Screen after Focus intervened", openedScreens.isEmpty())
            assertEquals(SpatialDeskPresetKind.Focus, controller.state.value.activeDeskPreset)

            // (4) P2-4: Registering Agent ownership BEFORE OS launch prevents a stale close firing during launch!
            var closedDuringLaunch = 0
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, _ -> closedDuringLaunch += 1 }
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ ->
                // Stale pre-Focus close guard fires WHILE openDetachedAgentWindow is executing:
                controller.closeExcludedDetachedAgentWindowIfStale(fakeCtx, agentA.key, excludedFocusEpoch = 0L)
                true
            }
            controller.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen)
            assertEquals("Pre-launch ownership registration must block stale close during openDetachedAgentWindow", 0, closedDuringLaunch)
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
        }
    }

    @Test
    fun round54HardeningCoversStalePhaseEpochSupersededLaunchCompletionOverviewRecallSaveAndMachinesPeriodicRefresh() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r54-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r54-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(machineId = macA.id, sessionId = "agent-r54-a", title = "Agent A", assistant = false, status = "working")
        val agentB = Session(machineId = macB.id, sessionId = "agent-r54-b", title = "Agent B", assistant = false, status = "working")
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r54", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                sessions = listOf(agentA, agentB),
            ),
        )

        val fakeCtx = android.content.ContextWrapper(null)
        try {
            // (1) P2-1: Queued Live phase event from a pre-Focus WebView (epoch 0) MUST be rejected after Focus
            //     and post-Focus reopen + attach (epoch 1), keeping phase Unknown!
            controller.openRemoteScreenWindow(null, macA, expectedHubGen = gen)
            val oldEpoch = controller.state.value.remoteScreenFocusEpoch
            val oldAttId = controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen, launchFocusEpoch = oldEpoch)!!
            controller.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen, expectedFocusEpoch = oldEpoch)
            assertEquals(ScreenPhase.Live, controller.state.value.remoteScreenTargets[macA.id]?.phase)
            assertNotNull(controller.applyDeskPreset(null, SpatialDeskPresetKind.Focus, expectedHubGen = gen))
            val newEpoch = controller.state.value.remoteScreenFocusEpoch
            assertTrue(newEpoch > oldEpoch)
            controller.openRemoteScreenWindow(null, macA, expectedHubGen = gen)
            val newAttId = controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen, launchFocusEpoch = newEpoch)!!
            assertEquals(ScreenPhase.Unknown, controller.state.value.remoteScreenTargets[macA.id]?.phase)
            // Queued Live callback from pre-Focus WebView arrives BEFORE old attachment disposes:
            controller.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen, expectedFocusEpoch = oldEpoch)
            assertEquals(
                "Stale pre-Focus WebView phase callback must NOT restore Live after Focus",
                ScreenPhase.Unknown,
                controller.state.value.remoteScreenTargets[macA.id]?.phase,
            )
            controller.detachRemoteScreenWindow(macA.id, expectedHubGen = gen, attachmentId = oldAttId)
            assertEquals(ScreenPhase.Unknown, controller.state.value.remoteScreenTargets[macA.id]?.phase)
            // Current-epoch Live callback succeeds cleanly:
            controller.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen, expectedFocusEpoch = newEpoch)
            assertEquals(ScreenPhase.Live, controller.state.value.remoteScreenTargets[macA.id]?.phase)
            controller.detachRemoteScreenWindow(macA.id, expectedHubGen = gen, attachmentId = newAttId)
            assertEquals(ScreenPhase.Unknown, controller.state.value.remoteScreenTargets[macA.id]?.phase)

            // (2) P2-2: Superseded restoreSavedWorkspace() whose Remote Screen A launch completes AFTER
            //     Multi-Agent Command switched to Remote Screen B MUST NOT overwrite activeRemoteScreenMachineId back to A!
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            // Seed saved layout targeting screen A, and make B active as Multi-Agent Command's screen target:
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.DualReview,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                    selectedMachineFilterId = macB.id,
                    activeRemoteScreenMachineId = macB.id,
                ),
            )
            var injectedPreset = false
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { mid, _, _ ->
                if (mid == macA.id && !injectedPreset) {
                    injectedPreset = true
                    // While restore's launch for A is in flight, Multi-Agent Command runs and targets B!
                    controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.MultiAgentCommand, expectedHubGen = gen)
                }
                true
            }
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            assertEquals(
                "Superseded restore completing A must NOT overwrite newer preset's activeRemoteScreenMachineId (B)",
                macB.id,
                controller.state.value.activeRemoteScreenMachineId,
            )
            assertTrue("Obsolete A screen launch should be closed once superseded by newer preset", macA.id in closedScreens)
            val savedAfterSupersede = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertEquals("Saved layout must capture active machine B, not superseded A", macB.id, savedAfterSupersede.remoteScreenMachineId)

            // (3) P2-3: Saving current desk layout during the 280 ms Overview recall gap preserves overviewOpen = true,
            //     and Focus or failed reopen clears pending recall cleanly!
            var pendingReopen: (() -> Unit)? = null
            var overviewOpens = 0
            var overviewCloses = 0
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = { overviewCloses += 1 }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ ->
                overviewOpens += 1
                true
            }
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = { _, reopen ->
                pendingReopen = reopen
            }
            val ovId1 = controller.attachOverviewWindow(context = fakeCtx)!!
            assertTrue(controller.state.value.overviewWindowOpen)
            controller.openOrRecallOverviewWindow(fakeCtx)
            // Old Overview disposes BEFORE the 280 ms reopen fires:
            controller.detachOverviewWindow(ovId1)
            assertFalse(controller.state.value.overviewWindowOpen)
            val savedDuringRecall = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertTrue("Save during Overview recall gap MUST preserve overviewOpen = true", savedDuringRecall.overviewOpen)
            // Now let the 280 ms reopen run and mount the recalled Overview, then close it:
            pendingReopen!!.invoke()
            assertEquals(1, overviewOpens)
            val ovId2 = controller.attachOverviewWindow(context = fakeCtx)!!
            controller.detachOverviewWindow(ovId2)
            val savedAfterClose = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertFalse("Once recalled Overview mounts and later closes, saved snapshot must record overviewOpen = false", savedAfterClose.overviewOpen)
            // Verify failed reopen clears pending recall cleanly:
            val ovId3 = controller.attachOverviewWindow(context = fakeCtx)!!
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> false }
            controller.openOrRecallOverviewWindow(fakeCtx)
            controller.detachOverviewWindow(ovId3)
            pendingReopen.invoke()
            val savedAfterFailedReopen = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertFalse("Failed Overview recall reopen must clear pending recall", savedAfterFailedReopen.overviewOpen)

            // (4) P2-4: Native Machines periodic refresh keeps 6h/24h CPU history live when Overview is closed,
            //     and pauses automatically (zero duplicate polling) while Overview is attached!
            var historyCalls = 0
            controller.machineMetricsApiOverrideForTest = FakeMetricsApi { _, _ ->
                historyCalls += 1
                listOf(
                    MetricPoint(t = 1_700_000_000_000L + historyCalls * 60_000L, cpu = 30.0 + historyCalls),
                )
            }
            controller.openHubWebDestination(HubWebDestination.Machines, expectedHubGen = gen)
            val trendConsumerId = controller.attachMachineHistoryTrendConsumer(macA.id)
            controller.loadMachineMetricsHistory(macA.id, MetricRange.SixHours, expectedHubGen = gen)
            advanceUntilIdle()
            val callsAfterInitialLoad = historyCalls
            assertTrue(callsAfterInitialLoad >= 1)
            // Mount native Machines workbench with Overview CLOSED -> periodic refresh ticks every 60s:
            val machinesAttId = controller.attachMachinesWorkbench(expectedHubGen = gen)!!
            testScheduler.advanceTimeBy(SpatialAppController.MACHINES_PERIODIC_REFRESH_MS + 1L)
            runCurrent()
            assertEquals(
                "Visible native Machines with Overview closed must periodically refresh expanded 6h history",
                callsAfterInitialLoad + 1,
                historyCalls,
            )
            // Attach Overview -> Machines periodic refresh MUST pause to avoid duplicate polling:
            val ovId4 = controller.attachOverviewWindow(context = fakeCtx)!!
            val callsWithOverview = historyCalls
            testScheduler.advanceTimeBy(SpatialAppController.MACHINES_PERIODIC_REFRESH_MS * 2L)
            runCurrent()
            assertEquals(
                "Machines periodic refresh must pause while Overview is driving periodic refreshes",
                callsWithOverview,
                historyCalls,
            )
            // Detach Overview while Machines remains mounted -> Machines periodic refresh resumes cleanly!
            controller.detachOverviewWindow(ovId4)
            testScheduler.advanceTimeBy(SpatialAppController.MACHINES_PERIODIC_REFRESH_MS + 1L)
            runCurrent()
            assertEquals(
                "Closing Overview while native Machines remains mounted must resume periodic history refresh",
                callsWithOverview + 1,
                historyCalls,
            )
            // Detach Machines workbench -> periodic refresh stops cleanly!
            controller.detachMachinesWorkbench(machinesAttId)
            controller.detachMachineHistoryTrendConsumer(macA.id, trendConsumerId)
            val callsAfterUnmount = historyCalls
            testScheduler.advanceTimeBy(SpatialAppController.MACHINES_PERIODIC_REFRESH_MS * 2L)
            runCurrent()
            assertEquals("Unmounting native Machines must stop periodic history refresh", callsAfterUnmount, historyCalls)
        } finally {
            controller.machineMetricsApiOverrideForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = null
        }
    }

    @Test
    fun round55HardeningCoversRevokedLaunchAttachmentPendingOverviewTransferAndAutomaticRefreshCoalescing() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r55-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r55-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r55-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-18T12:00:00Z",
        )
        val agentB = Session(
            machineId = macB.id,
            sessionId = "agent-r55-b",
            title = "Agent B",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r55", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                sessions = listOf(agentA, agentB),
            ),
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            // (1) P2-1: Superseded restore whose Screen A OR Agent A attempts to attach AFTER Dual Review
            //     bumped presetLayoutVersion MUST reject attachment (return null), close obsolete window,
            //     and NOT pollute activeRemoteScreenMachineId / saved layout!
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            var attachedRevokedScreenId: Long? = -1L
            var attachedRevokedAgentId: Long? = -1L
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> true }
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                    activeRemoteScreenMachineId = null,
                ),
            )
            var injectedDualReviewForAgent = false
            var injectedDualReviewForScreen = false
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, sid, launchGen, launchEpoch ->
                val launchVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest
                if (sid == agentA.sessionId && !injectedDualReviewForAgent) {
                    injectedDualReviewForAgent = true
                    // Dual Review supersedes restore without bumping Focus epoch!
                    controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen)
                    attachedRevokedAgentId = controller.attachDetachedAgentWindow(
                        sessionKey = agentA.key,
                        expectedHubGen = launchGen,
                        launchFocusEpoch = launchEpoch,
                        launchLayoutVersion = launchVer,
                    )
                }
                true
            }
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            assertNull("Revoked Agent launch attachment must be rejected after superseding Dual Review", attachedRevokedAgentId)
            assertTrue("Obsolete superseded Agent window must be closed", agentA.sessionId in closedAgents)

            // Same test for Remote Screen A directly:
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                    activeRemoteScreenMachineId = null,
                ),
            )
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { mid, launchGen, launchEpoch ->
                val launchVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest
                if (mid == macA.id && !injectedDualReviewForScreen) {
                    injectedDualReviewForScreen = true
                    controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen)
                    attachedRevokedScreenId = controller.attachRemoteScreenWindow(
                        machineId = macA.id,
                        expectedHubGen = launchGen,
                        launchFocusEpoch = launchEpoch,
                        launchLayoutVersion = launchVer,
                    )
                }
                true
            }
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            assertNull("Revoked Remote Screen attachment must be rejected after superseding Dual Review", attachedRevokedScreenId)
            assertNull("Superseded Screen A must NOT become activeRemoteScreenMachineId", controller.state.value.activeRemoteScreenMachineId)
            assertTrue("Obsolete superseded Screen A window must be closed", macA.id in closedScreens)
            val savedAfterRevokedScreen = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertNull("Saved layout must NOT capture revoked Screen A", savedAfterRevokedScreen.remoteScreenMachineId)

            // (2) P2-2: Applying Dual Review during a pending Overview recall gap (after old attachment
            //     disposed, with openOverviewWindow returning true and new attachment deferred) MUST keep
            //     overviewOpen = true in saveCurrentDeskLayout(), and invalidate the old recall timer!
            var oldRecallCallback: (() -> Unit)? = null
            var directOpenCount = 0
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = {}
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ ->
                directOpenCount += 1
                true
            }
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = { _, reopen ->
                oldRecallCallback = reopen
            }
            val ov1 = controller.attachOverviewWindow(context = fakeCtx)!!
            controller.openOrRecallOverviewWindow(fakeCtx)
            controller.detachOverviewWindow(ov1)
            assertFalse(controller.state.value.overviewWindowOpen)
            // Apply Dual Review during the 280 ms recall gap (new Overview attachment deferred):
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))
            assertEquals("Dual Review should directly open Overview once", 1, directOpenCount)
            val savedDuringDualReviewOpen = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertTrue("Save during accepted replacement Overview direct-open must record overviewOpen = true", savedDuringDualReviewOpen.overviewOpen)
            // Firing the old invalidated recall callback must NOT trigger a duplicate open!
            oldRecallCallback!!.invoke()
            assertEquals("Superseded recall timer must NOT issue a second openOverviewWindow", 1, directOpenCount)
            // Once Overview mounts and later closes, saveCurrentDeskLayout records overviewOpen = false:
            val ov2 = controller.attachOverviewWindow(context = fakeCtx)!!
            controller.detachOverviewWindow(ov2)
            assertFalse(controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!.overviewOpen)

            // (3) P2-3: Overview attachment + initial automatic refreshHubParity(automatic = true) while
            //     Machines' 60s 6h history refresh is IN FLIGHT MUST coalesce (ZERO duplicate requests),
            //     while explicit user refreshHubParity() still forces a fresh request!
            val inFlightHistoryGate = CompletableDeferred<List<MetricPoint>>()
            var historyRequestCount = 0
            controller.machineMetricsApiOverrideForTest = FakeMetricsApi { _, _ ->
                historyRequestCount += 1
                if (historyRequestCount == 2) {
                    inFlightHistoryGate.await()
                } else {
                    listOf(MetricPoint(t = 1_700_000_000_000L + historyRequestCount * 60_000L, cpu = 40.0))
                }
            }
            controller.openHubWebDestination(HubWebDestination.Machines, expectedHubGen = gen)
            val trendConsumer = controller.attachMachineHistoryTrendConsumer(macA.id)
            controller.loadMachineMetricsHistory(macA.id, MetricRange.SixHours, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(1, historyRequestCount)
            val machinesAtt = controller.attachMachinesWorkbench(expectedHubGen = gen)!!
            // Advance to 60s periodic tick -> starts request #2 (suspended in inFlightHistoryGate):
            testScheduler.advanceTimeBy(SpatialAppController.MACHINES_PERIODIC_REFRESH_MS + 1L)
            runCurrent()
            assertEquals(2, historyRequestCount)
            // Overview attaches and runs its initial automatic refresh while request #2 is still in flight:
            val ov3 = controller.attachOverviewWindow(context = fakeCtx)!!
            controller.refreshHubParity(automatic = true)
            runCurrent()
            assertEquals(
                "Overview's automatic refresh during in-flight Machines 6h refresh must coalesce (0 duplicates)",
                2,
                historyRequestCount,
            )
            // Complete request #2 cleanly:
            inFlightHistoryGate.complete(listOf(MetricPoint(t = 1_700_000_120_000L, cpu = 55.0)))
            advanceUntilIdle()
            assertEquals(2, historyRequestCount)
            // Explicit user refresh (automatic = false) MUST still trigger request #3!
            controller.refreshHubParity(automatic = false)
            advanceUntilIdle()
            assertEquals(3, historyRequestCount)
            controller.detachOverviewWindow(ov3)
            controller.detachMachinesWorkbench(machinesAtt)
            controller.detachMachineHistoryTrendConsumer(macA.id, trendConsumer)
        } finally {
            controller.machineMetricsApiOverrideForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
        }
    }

    @Test
    fun round56HardeningCoversPostLaunchRevokedPruneAutoRangeRevalidationAndAtomicRefreshReservation() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r56-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r56-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r56-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-18T12:00:00Z",
        )
        val agentB = Session(
            machineId = macB.id,
            sessionId = "agent-r56-b",
            title = "Agent B",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val agentDirect = Session(
            machineId = macA.id,
            sessionId = "agent-r56-direct",
            title = "Direct Agent",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-17T12:00:00Z",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r56", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB, agentDirect),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                sessions = listOf(agentA, agentB, agentDirect),
            ),
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            // (1) P2-1: Restore completes OS launches for Agent A & Screen A (deferring Compose attachment),
            //     while a direct pop-out (agentDirect) is also pending. Then Dual Review replaces restore (targeting Agent B).
            //     Unattached preset launches A are pruned (while direct agentDirect is preserved!), delayed A attachments
            //     return null, revoked close guards CLOSE both A windows, and Save Current Layout drops A cleanly!
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // Independently requested direct pop-out MUST be preserved across preset replacement:
            controller.popOutAgentWindow(fakeCtx, agentDirect.key, expectedHubGen = gen)

            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            val restoreAgentLayoutVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest!!
            val restoreScreenLayoutVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            assertEquals(macA.id, controller.state.value.activeRemoteScreenMachineId)

            // Replace restore with Dual Review (ranks Agent B first, no Remote Screen):
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))

            // Delayed A attachments using their original layout versions MUST return null:
            assertNull(
                controller.attachDetachedAgentWindow(
                    sessionKey = agentA.key,
                    expectedHubGen = gen,
                    launchFocusEpoch = 0L,
                    launchLayoutVersion = restoreAgentLayoutVer,
                ),
            )
            assertNull(
                controller.attachRemoteScreenWindow(
                    machineId = macA.id,
                    expectedHubGen = gen,
                    launchFocusEpoch = 0L,
                    launchLayoutVersion = restoreScreenLayoutVer,
                ),
            )
            // Revoked close guards MUST now close both unattached superseded A windows:
            controller.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            controller.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Revoked close guard must close superseded unattached Agent A", agentA.sessionId in closedAgents)
            assertTrue("Revoked close guard must close superseded unattached Screen A", macA.id in closedScreens)

            val saved = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertFalse("Save Current Layout must NOT capture revoked unattached Agent A", agentA.key in saved.normalizedDetachedKeys)
            assertTrue("Save Current Layout must keep Dual Review's Agent B", agentB.key in saved.normalizedDetachedKeys)
            assertTrue("Save Current Layout must preserve independently direct-opened agentDirect", agentDirect.key in saved.normalizedDetachedKeys)
            assertNull("Save Current Layout must NOT capture revoked unattached Screen A", saved.remoteScreenMachineId)

            // (2) P2-2: Automatic refresh targeting 6h after user switched selection to 24h MUST be rejected
            //     inside loadMachineHistory()'s lock without cancelling the 24h load or reverting selectedRange!
            val dayGate = CompletableDeferred<List<MetricPoint>>()
            val requestedRanges = mutableListOf<MetricRange>()
            controller.machineMetricsApiOverrideForTest = FakeMetricsApi { _, range ->
                requestedRanges += range
                if (range == MetricRange.Day) {
                    dayGate.await()
                } else {
                    listOf(MetricPoint(t = 1_700_000_060_000L, cpu = 33.0))
                }
            }
            controller.openHubWebDestination(HubWebDestination.Machines, expectedHubGen = gen)
            val trendConsumer = controller.attachMachineHistoryTrendConsumer(macA.id)
            controller.loadMachineMetricsHistory(macA.id, MetricRange.SixHours, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(listOf(MetricRange.SixHours), requestedRanges)
            // User switches to 24h (now in flight in dayGate):
            controller.loadMachineMetricsHistory(macA.id, MetricRange.Day, expectedHubGen = gen)
            runCurrent()
            assertEquals(MetricRange.Day, controller.state.value.machineTelemetry.historyByMachine[macA.id]?.selectedRange)
            assertEquals(listOf(MetricRange.SixHours, MetricRange.Day), requestedRanges)
            // Simulated stale automatic refresh carrying 6h MUST NOT cancel 24h or revert selectedRange:
            controller.loadMachineMetricsHistory(
                machineId = macA.id,
                range = MetricRange.SixHours,
                expectedHubGen = gen,
                coalesceIfActive = true,
            )
            runCurrent()
            assertEquals(
                "Stale automatic 6h refresh must NOT overwrite user-selected 24h range",
                MetricRange.Day,
                controller.state.value.machineTelemetry.historyByMachine[macA.id]?.selectedRange,
            )
            assertEquals(
                "Stale automatic 6h refresh must NOT dispatch a duplicate 6h request while 24h is selected",
                listOf(MetricRange.SixHours, MetricRange.Day),
                requestedRanges,
            )

            // (3) P2-3: Atomic reservation under lock coalesces concurrent automatic 24h refreshes cleanly
            //     without cancelling the in-flight 24h request or dispatching a duplicate!
            controller.refreshHubParity(automatic = true)
            runCurrent()
            assertEquals(
                "Concurrent automatic refresh while 24h is reserved/in-flight must coalesce (0 duplicates)",
                listOf(MetricRange.SixHours, MetricRange.Day),
                requestedRanges,
            )
            dayGate.complete(listOf(MetricPoint(t = 1_700_000_120_000L, cpu = 61.0)))
            advanceUntilIdle()
            assertEquals(MetricRange.Day, controller.state.value.machineTelemetry.historyByMachine[macA.id]?.selectedRange)
            assertEquals(61.0, controller.state.value.machineTelemetry.historyByMachine[macA.id]?.points?.single()?.cpu)
            controller.detachMachineHistoryTrendConsumer(macA.id, trendConsumer)
        } finally {
            controller.machineMetricsApiOverrideForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
        }
    }

    @Test
    fun round57HardeningCoversDirectPresetSameKeyPreservationAndDemoRelocalizationMountedReattach() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r57-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r57-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r57-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-18T12:00:00Z",
        )
        val agentB = Session(
            machineId = macB.id,
            sessionId = "agent-r57-b",
            title = "Agent B",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r57", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                sessions = listOf(agentA, agentB),
            ),
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            // (1) P2-1: Directly open Agent A & Remote Screen A (attachments deferred). Then restore a saved
            //     workspace targeting those SAME two windows (attachments still deferred). Then apply Dual Review
            //     targeting Agent B. Independent direct ownership MUST survive restore & Dual Review: revoked
            //     close guards MUST NOT close shared tags, and Save Current Layout MUST preserve both A windows!
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            controller.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen)
            controller.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen)
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            val restoreAgentVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest!!
            val restoreScreenVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))

            // Superseded restore attachments still return null, BUT revoked close guards MUST respect pending direct ownership!
            assertNull(controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = restoreAgentVer))
            assertNull(controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = restoreScreenVer))
            controller.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            controller.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Independent direct Agent A must NOT be closed by superseded preset close guard", closedAgents.isEmpty())
            assertTrue("Independent direct Screen A must NOT be closed by superseded preset close guard", closedScreens.isEmpty())

            val savedSameKey = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertTrue("Independent direct Agent A must be preserved in saved layout", agentA.key in savedSameKey.normalizedDetachedKeys)
            assertEquals("Independent direct Screen A must be preserved in saved layout", macA.id, savedSameKey.remoteScreenMachineId)

            // (2) P2-2: In Demo mode, mount Remote Screen & Detached Agent from Multi-Agent Command (preset ver 1),
            //     then apply Dual Review (preset ver 2, preserving mounted companions), then perform in-place Demo
            //     relocalization (preserveFocusEpochs = true) -> mounted companions MUST reattach cleanly (NOT be
            //     rejected or closed!), while an unmounted superseded companion with preset ver 1 MUST still be rejected,
            //     and a real hub switch (preserveFocusEpochs = false) clears relocalization allowances!
            val demoController = SpatialAppController(scope = TestScope(dispatcher))
            demoController.installLiveTransportsForTest(
                hubScope = HubScope("demo-r57", "gen-1"),
                transport = NoopMessageTransport,
                composer = null,
                sessions = listOf(agentA, agentB),
            )
            val demoGen1 = demoController.currentLifecycleGenForTest()
            demoController.seedTestStateForTest(
                demoController.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                ),
            )

            val plan1 = demoController.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.MultiAgentCommand, expectedHubGen = demoGen1)!!
            val preset1Ver = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            val mountedMacId = plan1.remoteScreenMachine!!.id
            val otherMacId = if (mountedMacId == macA.id) macB.id else macA.id
            val mountedScreenId = demoController.attachRemoteScreenWindow(
                machineId = mountedMacId,
                expectedHubGen = demoGen1,
                launchFocusEpoch = 0L,
                launchLayoutVersion = preset1Ver,
            )
            assertNotNull("Initial Demo Multi-Agent Command Remote Screen must attach cleanly", mountedScreenId)
            val mountedAgentId = demoController.attachDetachedAgentWindow(
                sessionKey = agentA.key,
                expectedHubGen = demoGen1,
                launchFocusEpoch = 0L,
                launchLayoutVersion = preset1Ver,
            )
            assertNotNull("Initial Demo Multi-Agent Command Detached Agent must attach cleanly", mountedAgentId)

            // Apply Dual Review (bumps presetLayoutVersion to 2 while mounted Remote Screen & Agent remain open):
            assertNotNull(demoController.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = demoGen1))

            // In-place Demo relocalization (language change): teardown with preserveFocusEpochs = true!
            demoController.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demoGen2 = demoController.currentLifecycleGenForTest()
            assertTrue("Demo relocalization must advance hubGen", demoGen2 > demoGen1)
            demoController.seedTestStateForTest(
                demoController.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                ),
            )

            // Previously mounted companions reattach cleanly with their original bundle layout version (preset1Ver):
            val reattachedScreen = demoController.attachRemoteScreenWindow(
                machineId = mountedMacId,
                expectedHubGen = demoGen2,
                launchFocusEpoch = 0L,
                launchLayoutVersion = preset1Ver,
            )
            assertNotNull("Mounted Remote Screen must reattach cleanly after Demo language switch", reattachedScreen)
            val reattachedAgent = demoController.attachDetachedAgentWindow(
                sessionKey = agentA.key,
                expectedHubGen = demoGen2,
                launchFocusEpoch = 0L,
                launchLayoutVersion = preset1Ver,
            )
            assertNotNull("Mounted Detached Agent must reattach cleanly after Demo language switch", reattachedAgent)

            // A genuinely unmounted superseded screen with preset1Ver MUST still be rejected after relocalization!
            assertNull(
                "Unmounted superseded screen must still be rejected after Demo language switch",
                demoController.attachRemoteScreenWindow(
                    machineId = otherMacId,
                    expectedHubGen = demoGen2,
                    launchFocusEpoch = 0L,
                    launchLayoutVersion = preset1Ver,
                ),
            )
            // A real hub teardown (preserveFocusEpochs = false) clears relocalization allowances cleanly!
            demoController.teardownActiveHubForTest(preserveFocusEpochs = false)
            val demoGen3 = demoController.currentLifecycleGenForTest()
            assertNull(
                "Cross-hub teardown must clear relocalized mounted allowances",
                demoController.attachRemoteScreenWindow(
                    machineId = mountedMacId,
                    expectedHubGen = demoGen3,
                    launchFocusEpoch = 0L,
                    launchLayoutVersion = preset1Ver,
                ),
            )
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
        }
    }

    @Test
    fun round58HardeningCoversSameEpochDisposalLaunchTokenRelocalizationStaleCloseAndPendingFallback() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val macA = Machine(id = "mac-r58-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r58-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r58-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-18T12:00:00Z",
        )
        val agentB = Session(
            machineId = macB.id,
            sessionId = "agent-r58-b",
            title = "Agent B",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val agentDirect = Session(
            machineId = macA.id,
            sessionId = "agent-r58-direct",
            title = "Agent Direct",
            assistant = false,
            status = "idle",
            updatedAt = "2026-12-17T12:00:00Z",
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r58", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = listOf(agentA, agentB, agentDirect),
        )
        val gen = controller.currentLifecycleGenForTest()
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                sessions = listOf(agentA, agentB, agentDirect),
            ),
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) P2-1: Restore & mount Agent A + Screen A (ver 1), directly reopen both (deferring new attachments),
            //     then dispose the original ver 1 attachments (same Focus epoch). Monotonic launchToken MUST preserve
            //     the newer pending direct launches across disposal, subsequent restore (ver 2), and Dual Review!
            controller.seedTestStateForTest(
                controller.state.value.copy(
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            val restore1AgentVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest!!
            val restore1ScreenVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            val oldAgentAtt = controller.attachDetachedAgentWindow(
                sessionKey = agentA.key,
                expectedHubGen = gen,
                launchFocusEpoch = 0L,
                launchLayoutVersion = restore1AgentVer,
            )!!
            val oldScreenAtt = controller.attachRemoteScreenWindow(
                machineId = macA.id,
                expectedHubGen = gen,
                launchFocusEpoch = 0L,
                launchLayoutVersion = restore1ScreenVer,
            )!!

            // Directly reopen both while old containers are still mounted (new direct containers deferred):
            controller.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen)
            val directAgentTokR58 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            controller.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen)
            val directScreenTokR58 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!

            // Old ver 1 containers dispose in the SAME Focus epoch before new direct containers mount:
            controller.detachAgentWindow(agentA.key, expectedHubGen = gen, attachmentId = oldAgentAtt)
            controller.detachRemoteScreenWindow(macA.id, expectedHubGen = gen, attachmentId = oldScreenAtt)

            // Subsequent restore targeting A (ver 2) + Dual Review targeting B:
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            val restore2AgentVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest!!
            val restore2ScreenVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))

            // Superseded ver 2 attachments are rejected, yet revoked-close guards MUST NOT close shared tags!
            assertNull(controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = restore2AgentVer))
            assertNull(controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = restore2ScreenVer))
            controller.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            controller.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Old same-epoch disposal must NOT strip direct Agent A ownership", closedAgents.isEmpty())
            assertTrue("Old same-epoch disposal must NOT strip direct Screen A ownership", closedScreens.isEmpty())

            val savedP21 = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertTrue("Save Current Layout must preserve direct Agent A after old disposal", agentA.key in savedP21.normalizedDetachedKeys)
            assertEquals("Save Current Layout must preserve direct Screen A after old disposal", macA.id, savedP21.remoteScreenMachineId)

            // Also verify no leak when the direct container finally mounts, is targeted by a superseded preset, and closes:
            val directAgentAtt = controller.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = null, launchToken = directAgentTokR58)!!
            val directScreenAtt = controller.attachRemoteScreenWindow(macA.id, expectedHubGen = gen, launchFocusEpoch = 0L, launchLayoutVersion = null, launchToken = directScreenTokR58)!!
            assertTrue(controller.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen))
            assertNotNull(controller.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen))
            controller.detachAgentWindow(agentA.key, expectedHubGen = gen, attachmentId = directAgentAtt)
            controller.detachRemoteScreenWindow(macA.id, expectedHubGen = gen, attachmentId = directScreenAtt)
            val savedAfterDirectClose = controller.saveCurrentDeskLayout(null, expectedHubGen = gen)!!
            assertFalse("Closing direct Agent A must not leak launch ownership", agentA.key in savedAfterDirectClose.normalizedDetachedKeys)
            assertNull("Closing direct Screen A must not leak activeRemoteScreenMachineId", savedAfterDirectClose.remoteScreenMachineId)

            // (2) P2-2: Demo relocalization stale-close protection & pending direct launch preservation:
            val demoController = SpatialAppController(scope = TestScope(dispatcher))
            demoController.installLiveTransportsForTest(
                hubScope = HubScope("demo-r58", "gen-1"),
                transport = NoopMessageTransport,
                composer = null,
                sessions = listOf(agentA, agentB, agentDirect),
            )
            val demoGen1 = demoController.currentLifecycleGenForTest()
            demoController.seedTestStateForTest(
                demoController.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB, agentDirect),
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(demoController.restoreSavedWorkspace(fakeCtx, expectedHubGen = demoGen1))
            val demoVer1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            assertNotNull(demoController.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen1, launchFocusEpoch = 0L, launchLayoutVersion = demoVer1))
            assertNotNull(demoController.attachRemoteScreenWindow(macA.id, expectedHubGen = demoGen1, launchFocusEpoch = 0L, launchLayoutVersion = demoVer1))

            // Open an independent pending direct agent & screen (attachments deferred) alongside mounted ver 1 A windows:
            demoController.popOutAgentWindow(fakeCtx, agentDirect.key, expectedHubGen = demoGen1)
            demoController.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = demoGen1)

            // Restore A again at ver 2 (deferred), then apply Dual Review (ver 3):
            assertTrue(demoController.restoreSavedWorkspace(fakeCtx, expectedHubGen = demoGen1))
            val demoVer2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            assertNotNull(demoController.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = demoGen1))

            // In-place Demo relocalization (language change):
            demoController.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demoGen2 = demoController.currentLifecycleGenForTest()
            demoController.seedTestStateForTest(
                demoController.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB, agentDirect),
                ),
            )

            // Stale ver 2 containers arrive BEFORE ver 1 finishes reattaching: attach returns null AND revoked-close
            // guards MUST NOT close shared tags while relocalizedMounted* awaits ver 1 reattach!
            assertNull(demoController.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchLayoutVersion = demoVer2))
            assertNull(demoController.attachRemoteScreenWindow(macA.id, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchLayoutVersion = demoVer2))
            demoController.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            demoController.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            demoController.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentDirect.key)
            demoController.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macB.id)
            assertTrue("Relocalization guard must NOT close mounted Agent A or pending direct Agent before reattach", closedAgents.isEmpty())
            assertTrue("Relocalization guard must NOT close mounted Screen A or pending direct Screen B before reattach", closedScreens.isEmpty())

            // Mounted ver 1 companions still reattach cleanly afterward, and pending direct launches survived relocalization:
            assertNotNull(demoController.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchLayoutVersion = demoVer1))
            assertNotNull(demoController.attachRemoteScreenWindow(macA.id, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchLayoutVersion = demoVer1))
            val demoSaved = demoController.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)!!
            assertTrue("Pending direct Agent must survive Demo relocalization", agentDirect.key in demoSaved.normalizedDetachedKeys)
            assertTrue("Reattached mounted Agent A must be preserved", agentA.key in demoSaved.normalizedDetachedKeys)

            // (3) P2-3: Pending-aware Remote Screen fallback across MachinesEvent removal and detach:
            val fbController = SpatialAppController(scope = TestScope(dispatcher))
            fbController.installLiveTransportsForTest(
                hubScope = HubScope("hub-r58-fb", "gen-1"),
                transport = NoopMessageTransport,
                composer = null,
                sessions = listOf(agentA, agentB),
            )
            val fbGen = fbController.currentLifecycleGenForTest()
            fbController.seedTestStateForTest(
                fbController.state.value.copy(
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                ),
            )
            // Directly open online Screen A (attachment deferred), then open Screen B:
            fbController.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = fbGen)
            fbController.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = fbGen)
            assertEquals(macB.id, fbController.state.value.activeRemoteScreenMachineId)

            // MachinesEvent removes B while A is still pending & online -> activeRemoteScreenMachineId MUST fall back to A!
            fbController.applyServerEventForTest(
                persona.core.contracts.MachinesEvent(machines = listOf(macA)),
                expectedHubGen = fbGen,
            )
            assertEquals(
                "Removing active Screen B via MachinesEvent must fall back to pending online Screen A",
                macA.id,
                fbController.state.value.activeRemoteScreenMachineId,
            )
            assertEquals(
                macA.id,
                fbController.saveCurrentDeskLayout(null, expectedHubGen = fbGen)?.remoteScreenMachineId,
            )

            // Restore B online, open & mount B, then detach B while A is STILL pending & online -> detach MUST also fall back to A!
            fbController.applyServerEventForTest(
                persona.core.contracts.MachinesEvent(machines = listOf(macA, macB)),
                expectedHubGen = fbGen,
            )
            fbController.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = fbGen)
            val bTokR58 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val attB = fbController.attachRemoteScreenWindow(macB.id, expectedHubGen = fbGen, launchFocusEpoch = 0L, launchToken = bTokR58)!!
            assertEquals(macB.id, fbController.state.value.activeRemoteScreenMachineId)
            fbController.detachRemoteScreenWindow(macB.id, expectedHubGen = fbGen, attachmentId = attB)
            assertEquals(
                "Detaching mounted Screen B must fall back to pending online Screen A",
                macA.id,
                fbController.state.value.activeRemoteScreenMachineId,
            )
            assertEquals(
                macA.id,
                fbController.saveCurrentDeskLayout(null, expectedHubGen = fbGen)?.remoteScreenMachineId,
            )
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round59HardeningCoversLaunchTokenAttachmentReverseDisposalFailedRollbackAndDemoPendingSave() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r59-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r59-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r59-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-18T12:00:00Z",
        )
        val agentB = Session(
            machineId = macB.id,
            sessionId = "agent-r59-b",
            title = "Agent B",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) P2-1: Restore ver 1 deferred -> direct reopen deferred -> deliver ver 1 attachments (with their own
            //     originating launchTokens!) -> dispose ver 1 attachments while direct launches remain pending ->
            //     Save Current Layout MUST still preserve BOTH direct Agent A and Screen A!
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            c1.installLiveTransportsForTest(HubScope("hub-r59-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA, agentB))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(
                c1.state.value.copy(
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(c1.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen1))
            val restoreAgentVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest!!
            val restoreScreenVer = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            val restoreAgentTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            val restoreScreenTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!

            // Directly reopen both (attachments still deferred):
            c1.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen1)
            val directAgentTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            val directScreenTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!

            // Delayed ver 1 attachments arrive carrying their own launchTokens (before any preset change):
            val ver1AgentAtt = c1.attachDetachedAgentWindow(
                sessionKey = agentA.key,
                expectedHubGen = gen1,
                launchFocusEpoch = 0L,
                launchLayoutVersion = restoreAgentVer,
                launchToken = restoreAgentTok,
            )!!
            val ver1ScreenAtt = c1.attachRemoteScreenWindow(
                machineId = macA.id,
                expectedHubGen = gen1,
                launchFocusEpoch = 0L,
                launchLayoutVersion = restoreScreenVer,
                launchToken = restoreScreenTok,
            )!!
            // Dispose ver 1 attachments while direct launches remain pending:
            c1.detachAgentWindow(agentA.key, expectedHubGen = gen1, attachmentId = ver1AgentAtt)
            c1.detachRemoteScreenWindow(macA.id, expectedHubGen = gen1, attachmentId = ver1ScreenAtt)
            val savedP21 = c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)!!
            assertTrue("Disposing delayed ver 1 attachment must NOT strip pending direct Agent A", agentA.key in savedP21.normalizedDetachedKeys)
            assertEquals("Disposing delayed ver 1 attachment must NOT strip pending direct Screen A", macA.id, savedP21.remoteScreenMachineId)

            // (2) P2-2: Reverse disposal order (mount ver 1 -> direct reopen & mount direct -> dispose direct FIRST ->
            //     dispose ver 1 SECOND) MUST leave ZERO leaked ownership and unblock revoked-close guards!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("hub-r59-2", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA, agentB))
            val gen2 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                    savedWorkspace = SpatialWorkspaceSnapshot(
                        detachedAgentKeys = listOf(agentA.key),
                        remoteScreenMachineId = macA.id,
                        activePreset = SpatialDeskPresetKind.MultiAgentCommand,
                        primaryDestination = PrimaryDestination.Agents,
                    ),
                ),
            )
            assertTrue(c2.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen2))
            val r2Ver = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            val r2AgentTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            val r2ScreenTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val origAgentAtt = c2.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen2, launchFocusEpoch = 0L, launchLayoutVersion = r2Ver, launchToken = r2AgentTok)!!
            val origScreenAtt = c2.attachRemoteScreenWindow(macA.id, expectedHubGen = gen2, launchFocusEpoch = 0L, launchLayoutVersion = r2Ver, launchToken = r2ScreenTok)!!

            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen2)
            val newerAgentTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c2.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen2)
            val newerScreenTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val newerAgentAtt = c2.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen2, launchFocusEpoch = 0L, launchToken = newerAgentTok)!!
            val newerScreenAtt = c2.attachRemoteScreenWindow(macA.id, expectedHubGen = gen2, launchFocusEpoch = 0L, launchToken = newerScreenTok)!!

            // Dispose newer attachments FIRST, then original attachments SECOND:
            c2.detachAgentWindow(agentA.key, expectedHubGen = gen2, attachmentId = newerAgentAtt)
            c2.detachRemoteScreenWindow(macA.id, expectedHubGen = gen2, attachmentId = newerScreenAtt)
            c2.detachAgentWindow(agentA.key, expectedHubGen = gen2, attachmentId = origAgentAtt)
            c2.detachRemoteScreenWindow(macA.id, expectedHubGen = gen2, attachmentId = origScreenAtt)

            val savedP22 = c2.saveCurrentDeskLayout(null, expectedHubGen = gen2)!!
            assertFalse("Reverse disposal order must NOT leak closed Agent A into saved layout", agentA.key in savedP22.normalizedDetachedKeys)
            assertNull("Reverse disposal order must NOT leak closed Screen A into saved layout", savedP22.remoteScreenMachineId)
            c2.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            c2.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Closed Agent A must unblock revoked-close guard", agentA.sessionId in closedAgents)
            assertTrue("Closed Screen A must unblock revoked-close guard", macA.id in closedScreens)

            // Clean up c1 direct launches via their exact tokens too:
            val c1DirectAgentAtt = c1.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = directAgentTok)!!
            val c1DirectScreenAtt = c1.attachRemoteScreenWindow(macA.id, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = directScreenTok)!!
            c1.detachAgentWindow(agentA.key, expectedHubGen = gen1, attachmentId = c1DirectAgentAtt)
            c1.detachRemoteScreenWindow(macA.id, expectedHubGen = gen1, attachmentId = c1DirectScreenAtt)
            val savedC1Final = c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)!!
            assertFalse(agentA.key in savedC1Final.normalizedDetachedKeys)
            assertNull(savedC1Final.remoteScreenMachineId)

            // (3) P2-3: Failed Remote Screen launch rollback (both direct openRemoteScreenWindow and intent fallback)
            //     MUST clear phantom activeRemoteScreenMachineId if MachinesEvent promoted it during launch!
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("hub-r59-3", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA, agentB))
            val gen3 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA, agentB),
                ),
            )
            c3.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen3)
            val bTokR59 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val bAtt = c3.attachRemoteScreenWindow(macB.id, expectedHubGen = gen3, launchFocusEpoch = 0L, launchToken = bTokR59)!!
            assertEquals(macB.id, c3.state.value.activeRemoteScreenMachineId)
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                // Mid-launch, B disappears so reconciliation provisionally promotes A; then launch returns false!
                c3.applyServerEventForTest(
                    persona.core.contracts.MachinesEvent(machines = listOf(macA)),
                    expectedHubGen = gen3,
                )
                false
            }
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen3)
            assertNull("Failed Remote Screen A launch rollback must NOT leave phantom activeRemoteScreenMachineId=macA", c3.state.value.activeRemoteScreenMachineId)
            assertNull("Saved layout must NOT capture Screen A whose launch failed", c3.saveCurrentDeskLayout(null, expectedHubGen = gen3)?.remoteScreenMachineId)
            c3.detachRemoteScreenWindow(macB.id, expectedHubGen = gen3, attachmentId = bAtt)

            // Intent OpenRemoteScreen fallback failure path:
            val macOffline = Machine(id = "mac-r59-off", name = "Studio Offline", online = false, os = "macos")
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    machines = listOf(macOffline, macB),
                    activeRemoteScreenMachineId = macB.id,
                ),
            )
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                // Offline machine flips online & B disappears during fallback launch, then launch returns false!
                c3.applyServerEventForTest(
                    persona.core.contracts.MachinesEvent(machines = listOf(macOffline.copy(online = true))),
                    expectedHubGen = gen3,
                )
                false
            }
            c3.handleIncomingCommand(
                fakeCtx,
                persona.spacepro.hooks.PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen(machineId = macOffline.id),
            )
            assertNull("Failed intent fallback rollback must NOT leave phantom activeRemoteScreenMachineId", c3.state.value.activeRemoteScreenMachineId)
            assertNull(c3.saveCurrentDeskLayout(null, expectedHubGen = gen3)?.remoteScreenMachineId)

            // (4) P2-4: Demo relocalization preserves pending direct Screen A in Save Current Layout BEFORE A attaches!
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("demo-r59-4", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demoGen1 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(
                c4.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                ),
            )
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demoGen1)
            // In-place Demo language relocalization (resets activeRemoteScreenMachineId = null while preserving pending direct launch):
            c4.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demoGen2 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(
                c4.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                ),
            )
            val savedDemoPending = c4.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)!!
            assertEquals(
                "Save Current Layout after Demo relocalization must preserve pending direct Remote Screen A before it attaches",
                macA.id,
                savedDemoPending.remoteScreenMachineId,
            )
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round60HardeningCoversUnpairedTokenlessDirectLaunchMountedDemoRelocalizationMaxTokenFallbackAndRejectedLaunchGate() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r60-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r60-b", name = "Studio B", online = true, os = "macos")
        val macC = Machine(id = "mac-r60-c", name = "Studio C", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r60-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) P2-1: Unpaired OpenAgentWindow launch carries its own token (and even a tokenless attachment must NEVER
            //     consume a newer connected bundle-token direct launch!):
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            assertEquals(WorkspaceMode.Unpaired, c1.state.value.workspaceMode)
            c1.handleIncomingCommand(
                fakeCtx,
                persona.spacepro.hooks.PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow(
                    machineId = agentA.machineId,
                    sessionId = agentA.sessionId,
                ),
            )
            val unpairedTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest
            assertNotNull("Unpaired Agent launch must still receive a monotonic launchToken", unpairedTok)
            c1.installLiveTransportsForTest(HubScope("hub-r60-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(c1.state.value.copy(machines = listOf(macA), sessions = listOf(agentA)))
            // Directly pop out A after connecting (attachment deferred):
            c1.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen1)
            val directTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            // Deliver both the unpaired token attachment AND a tokenless attachment, then dispose both:
            val unpairedAtt = c1.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen1, launchToken = unpairedTok)!!
            c1.detachAgentWindow(agentA.key, expectedHubGen = gen1, attachmentId = unpairedAtt)
            val tokenlessAtt = c1.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen1, launchToken = null)!!
            c1.detachAgentWindow(agentA.key, expectedHubGen = gen1, attachmentId = tokenlessAtt)
            val savedP21 = c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)!!
            assertTrue("Unpaired or tokenless attach/dispose must NOT strip newer connected direct Agent launch", agentA.key in savedP21.normalizedDetachedKeys)
            assertEquals(agentA.key, c1.state.value.poppedAgentWindowKey)
            // When the actual direct container attaches and closes, ownership cleans up with zero leak:
            val directAtt = c1.attachDetachedAgentWindow(agentA.key, expectedHubGen = gen1, launchToken = directTok)!!
            c1.detachAgentWindow(agentA.key, expectedHubGen = gen1, attachmentId = directAtt)
            assertFalse(agentA.key in c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)!!.normalizedDetachedKeys)

            // (2) P2-2: Demo relocalization preserves ALREADY-MOUNTED direct Agent A & Screen A BEFORE Compose reattaches!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("demo-r60-2", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demoGen1 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                ),
            )
            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demoGen1)
            val demoAgentTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c2.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demoGen1)
            val demoScreenTok = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c2.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen1, launchFocusEpoch = 0L, launchToken = demoAgentTok))
            assertNotNull(c2.attachRemoteScreenWindow(macA.id, expectedHubGen = demoGen1, launchFocusEpoch = 0L, launchToken = demoScreenTok))
            // Language switch (in-place Demo relocalization, deferring both Compose reattachments):
            c2.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demoGen2 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                    poppedAgentWindowKey = null,
                ),
            )
            // Save Current Layout BEFORE reattachment MUST retain both mounted direct companions!
            val savedDemoMounted = c2.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)!!
            assertTrue("Demo relocalization must retain mounted direct Agent A before reattachment", agentA.key in savedDemoMounted.normalizedDetachedKeys)
            assertEquals("Demo relocalization must retain mounted direct Screen A before reattachment", macA.id, savedDemoMounted.remoteScreenMachineId)
            // Revoked-close guards must refuse to close shared tags awaiting direct reattachment:
            c2.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            c2.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue(closedAgents.isEmpty())
            assertTrue(closedScreens.isEmpty())
            // Reattach both direct companions, then close both -> zero leak!
            val reattachedAgent = c2.attachDetachedAgentWindow(agentA.key, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchToken = demoAgentTok)!!
            val reattachedScreen = c2.attachRemoteScreenWindow(macA.id, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchToken = demoScreenTok)!!
            c2.detachAgentWindow(agentA.key, expectedHubGen = demoGen2, attachmentId = reattachedAgent)
            c2.detachRemoteScreenWindow(macA.id, expectedHubGen = demoGen2, attachmentId = reattachedScreen)
            val savedAfterDemoClose = c2.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)!!
            assertFalse(agentA.key in savedAfterDemoClose.normalizedDetachedKeys)
            assertNull(savedAfterDemoClose.remoteScreenMachineId)

            // (3) P2-3: Failed retry of Screen A must NOT corrupt fallback recency order (B MUST win over A when C detaches)!
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("hub-r60-3", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen3 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(c3.state.value.copy(machines = listOf(macA, macB, macC), sessions = listOf(agentA)))
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen3)
            c3.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen3)
            c3.openRemoteScreenWindow(fakeCtx, macC, expectedHubGen = gen3)
            val tokC = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val attC = c3.attachRemoteScreenWindow(macC.id, expectedHubGen = gen3, launchFocusEpoch = 0L, launchToken = tokC)!!
            // Retry A with hook failing:
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> false }
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen3)
            // Detach C -> fallback MUST pick B (higher surviving launchToken), NOT A!
            c3.detachRemoteScreenWindow(macC.id, expectedHubGen = gen3, attachmentId = attC)
            assertEquals("Failed retry of A must NOT outrank newer surviving pending launch B", macB.id, c3.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c3.saveCurrentDeskLayout(null, expectedHubGen = gen3)?.remoteScreenMachineId)

            // (4) P2-4: Rejected preset containers must remain non-interactive until attachment succeeds:
            assertFalse(
                "Preset container whose attachment returned null must NOT be interactive",
                persona.spacepro.ui.DetachedWindowLaunchGate.isInteractive(
                    hubMismatched = false,
                    focusExcluded = false,
                    bundleLayoutVersion = 1L,
                    hasAttachTarget = true,
                    attachedWindowId = null,
                ),
            )
            assertTrue(
                "Preset container with accepted attachment must be interactive",
                persona.spacepro.ui.DetachedWindowLaunchGate.isInteractive(
                    hubMismatched = false,
                    focusExcluded = false,
                    bundleLayoutVersion = 1L,
                    hasAttachTarget = true,
                    attachedWindowId = 42L,
                ),
            )
            assertTrue(
                "Direct container (null layoutVersion) remains interactive when hub/focus match",
                persona.spacepro.ui.DetachedWindowLaunchGate.isInteractive(
                    hubMismatched = false,
                    focusExcluded = false,
                    bundleLayoutVersion = null,
                    hasAttachTarget = true,
                    attachedWindowId = null,
                ),
            )
            assertFalse(
                "Focus-excluded or hub-mismatched container must never be interactive",
                persona.spacepro.ui.DetachedWindowLaunchGate.isInteractive(
                    hubMismatched = false,
                    focusExcluded = true,
                    bundleLayoutVersion = null,
                    hasAttachTarget = true,
                    attachedWindowId = 42L,
                ),
            )
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round61HardeningCoversRetryPromotionRollbackRelocalizationDisposalTokenMatchedRelocalizationAndRecencyOrder() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r61-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r61-b", name = "Studio B", online = true, os = "macos")
        val macC = Machine(id = "mac-r61-c", name = "Studio C", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r61-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) P2-1: Failed retry of A after MachinesEvent removes C (provisionally promoting A via retry's token)
            //     MUST recompute fallback and select B (highest surviving token), NOT A!
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            c1.installLiveTransportsForTest(HubScope("hub-r61-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(c1.state.value.copy(machines = listOf(macA, macB, macC), sessions = listOf(agentA)))
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            c1.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen1)
            c1.openRemoteScreenWindow(fakeCtx, macC, expectedHubGen = gen1)
            val tokC = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c1.attachRemoteScreenWindow(macC.id, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = tokC))
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                // Remove C mid-retry so reconciliation provisionally picks A (retry token), then fail the retry!
                c1.applyServerEventForTest(
                    persona.core.contracts.MachinesEvent(machines = listOf(macA, macB)),
                    expectedHubGen = gen1,
                )
                false
            }
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            assertEquals("Failed retry rollback must recompute fallback to B (highest surviving token)", macB.id, c1.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)?.remoteScreenMachineId)
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }

            // (2) P2-2: Closing companions during Demo relocalization (finalContainerDispose=true with gen1 & attId)
            //     retires preserved ownership so closed companions are NOT saved and revoked-close guards fire!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("demo-r61-2", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo2Gen1 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                ),
            )
            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo2Gen1)
            val aTok2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c2.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo2Gen1)
            val sTok2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val aAtt2 = c2.attachDetachedAgentWindow(agentA.key, expectedHubGen = demo2Gen1, launchFocusEpoch = 0L, launchToken = aTok2)!!
            val sAtt2 = c2.attachRemoteScreenWindow(macA.id, expectedHubGen = demo2Gen1, launchFocusEpoch = 0L, launchToken = sTok2)!!

            c2.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demo2Gen2 = c2.currentLifecycleGenForTest()
            // Container closes during relocalization BEFORE reattaching in demo2Gen2:
            c2.detachAgentWindow(agentA.key, expectedHubGen = demo2Gen1, attachmentId = aAtt2, finalContainerDispose = true)
            c2.detachRemoteScreenWindow(macA.id, expectedHubGen = demo2Gen1, attachmentId = sAtt2, finalContainerDispose = true)
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                    poppedAgentWindowKey = null,
                ),
            )
            val savedClosedDemo = c2.saveCurrentDeskLayout(null, expectedHubGen = demo2Gen2)!!
            assertFalse("Closed relocalized Agent A must NOT remain in saved layout", agentA.key in savedClosedDemo.normalizedDetachedKeys)
            assertNull("Closed relocalized Screen A must NOT remain in saved layout", savedClosedDemo.remoteScreenMachineId)
            c2.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            c2.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Closed relocalized Agent A must unblock revoked-close guard", agentA.sessionId in closedAgents)
            assertTrue("Closed relocalized Screen A must unblock revoked-close guard", macA.id in closedScreens)
            closedAgents.clear()
            closedScreens.clear()

            // (3) P2-3: Delayed older T1 attachment MUST NOT consume mounted T2's relocalized allowance!
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("demo-r61-3", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo3Gen1 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                ),
            )
            c3.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo3Gen1)
            val agentT1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c3.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo3Gen1)
            val agentT2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo3Gen1)
            val screenT1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo3Gen1)
            val screenT2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!

            // Mount T2 first (consumes T1 and T2 from pending):
            assertNotNull(c3.attachDetachedAgentWindow(agentA.key, expectedHubGen = demo3Gen1, launchFocusEpoch = 0L, launchToken = agentT2))
            assertNotNull(c3.attachRemoteScreenWindow(macA.id, expectedHubGen = demo3Gen1, launchFocusEpoch = 0L, launchToken = screenT2))
            // Relocalize Demo:
            c3.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demo3Gen2 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                    poppedAgentWindowKey = null,
                ),
            )
            // Delayed T1 arrives and disposes BEFORE T2 reattaches -> T2's relocalized allowance MUST remain intact!
            val delayedAgentT1Att = c3.attachDetachedAgentWindow(agentA.key, expectedHubGen = demo3Gen2, launchFocusEpoch = 0L, launchToken = agentT1)!!
            val delayedScreenT1Att = c3.attachRemoteScreenWindow(macA.id, expectedHubGen = demo3Gen2, launchFocusEpoch = 0L, launchToken = screenT1)!!
            c3.detachAgentWindow(agentA.key, expectedHubGen = demo3Gen2, attachmentId = delayedAgentT1Att)
            c3.detachRemoteScreenWindow(macA.id, expectedHubGen = demo3Gen2, attachmentId = delayedScreenT1Att)

            val savedBeforeT2 = c3.saveCurrentDeskLayout(null, expectedHubGen = demo3Gen2)!!
            assertTrue("Delayed T1 must NOT consume T2's relocalized Agent allowance", agentA.key in savedBeforeT2.normalizedDetachedKeys)
            assertEquals("Delayed T1 must NOT consume T2's relocalized Screen allowance", macA.id, savedBeforeT2.remoteScreenMachineId)
            c3.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            c3.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("T2's relocalized Agent must still block revoked-close guard", closedAgents.isEmpty())
            assertTrue("T2's relocalized Screen must still block revoked-close guard", closedScreens.isEmpty())
            // T2 finally reattaches and closes -> zero leak!
            val t2AgentReatt = c3.attachDetachedAgentWindow(agentA.key, expectedHubGen = demo3Gen2, launchFocusEpoch = 0L, launchToken = agentT2)!!
            val t2ScreenReatt = c3.attachRemoteScreenWindow(macA.id, expectedHubGen = demo3Gen2, launchFocusEpoch = 0L, launchToken = screenT2)!!
            c3.detachAgentWindow(agentA.key, expectedHubGen = demo3Gen2, attachmentId = t2AgentReatt)
            c3.detachRemoteScreenWindow(macA.id, expectedHubGen = demo3Gen2, attachmentId = t2ScreenReatt)
            assertFalse(agentA.key in c3.saveCurrentDeskLayout(null, expectedHubGen = demo3Gen2)!!.normalizedDetachedKeys)
            assertNull(c3.saveCurrentDeskLayout(null, expectedHubGen = demo3Gen2)!!.remoteScreenMachineId)

            // (4) P2-4: Demo relocalization preserves per-attachment Remote Screen recency (mount A, B, then A again -> A wins)!
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("demo-r61-4", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo4Gen1 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(
                c4.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                ),
            )
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo4Gen1)
            val tokA1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c4.attachRemoteScreenWindow(macA.id, expectedHubGen = demo4Gen1, launchFocusEpoch = 0L, launchToken = tokA1))
            c4.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = demo4Gen1)
            val tokB1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c4.attachRemoteScreenWindow(macB.id, expectedHubGen = demo4Gen1, launchFocusEpoch = 0L, launchToken = tokB1))
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo4Gen1)
            val tokA2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c4.attachRemoteScreenWindow(macA.id, expectedHubGen = demo4Gen1, launchFocusEpoch = 0L, launchToken = tokA2))
            assertEquals(macA.id, c4.state.value.activeRemoteScreenMachineId)

            c4.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demo4Gen2 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(
                c4.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA, macB),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                ),
            )
            val savedRecency = c4.saveCurrentDeskLayout(null, expectedHubGen = demo4Gen2)!!
            assertEquals(
                "Demo relocalization must select A (most recently mounted overlapping screen), NOT B",
                macA.id,
                savedRecency.remoteScreenMachineId,
            )
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round62HardeningCoversNonPromotedRetryCrossRelocalizationFailUnattachedRetirePerAttachmentPhaseAndOverviewRecallRelocalization() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r62-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r62-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r62-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) P2-1: Failed retry of ALREADY-ACTIVE pending A (with B mounted, NO intervening machine event)
            //     MUST preserve A as active & saved (not revert to mounted B)!
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            c1.installLiveTransportsForTest(HubScope("hub-r62-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(c1.state.value.copy(machines = listOf(macA, macB), sessions = listOf(agentA)))
            c1.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen1)
            val tokB = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c1.attachRemoteScreenWindow(macB.id, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = tokB))
            // Successfully launch A (deferred) -> A becomes active:
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            assertEquals(macA.id, c1.state.value.activeRemoteScreenMachineId)
            // Retry A with hook failing (NO machine event):
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> false }
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            assertEquals("Failed retry of already-active pending A must NOT revert active screen to mounted B", macA.id, c1.state.value.activeRemoteScreenMachineId)
            assertEquals(macA.id, c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)?.remoteScreenMachineId)

            // (2) P2-2: Failed direct launches whose hook triggers Demo relocalization (preserveFocusEpochs=true)
            //     before returning false MUST still retire their failed launch owner across the new Demo generation!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("demo-r62-2", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo2Gen1 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ ->
                c2.teardownActiveHubForTest(preserveFocusEpochs = true)
                false
            }
            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo2Gen1)
            val demo2Gen2 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            assertFalse("Failed direct Agent launch across Demo relocalization must NOT leak into saved layout", agentA.key in c2.saveCurrentDeskLayout(null, expectedHubGen = demo2Gen2)!!.normalizedDetachedKeys)
            c2.closeRevokedDetachedAgentWindowIfStale(fakeCtx, agentA.key)
            assertTrue("Failed direct Agent launch across Demo relocalization must NOT block revoked-close", agentA.sessionId in closedAgents)

            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                c2.teardownActiveHubForTest(preserveFocusEpochs = true)
                false
            }
            c2.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo2Gen2)
            val demo2Gen3 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                c2.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            assertNull("Failed direct Screen launch across Demo relocalization must NOT leak into saved layout", c2.saveCurrentDeskLayout(null, expectedHubGen = demo2Gen3)?.remoteScreenMachineId)
            c2.closeRevokedRemoteScreenWindowIfStale(fakeCtx, macA.id)
            assertTrue("Failed direct Screen launch across Demo relocalization must NOT block revoked-close", macA.id in closedScreens)
            closedAgents.clear()
            closedScreens.clear()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }

            // (3) P2-3: Closing a never-attached container retires ONLY its matching pending launch token
            //     while preserving unrelated same-key pending launches!
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("demo-r62-3", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo3Gen1 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            c3.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo3Gen1)
            val agentTok1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo3Gen1)
            val screenTok1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            c3.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demo3Gen2 = c3.currentLifecycleGenForTest()
            // Container closes BEFORE ever attaching -> retires matching pending token:
            c3.retireUnattachedAgentLaunch(agentA.key, launchToken = agentTok1)
            c3.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = screenTok1)
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                    activeRemoteScreenMachineId = null,
                    poppedAgentWindowKey = null,
                ),
            )
            val savedAfterUnattachedClose = c3.saveCurrentDeskLayout(null, expectedHubGen = demo3Gen2)!!
            assertFalse("Closing never-attached Agent container must retire its pending token", agentA.key in savedAfterUnattachedClose.normalizedDetachedKeys)
            assertNull("Closing never-attached Screen container must retire its pending token", savedAfterUnattachedClose.remoteScreenMachineId)

            // Also verify retiring token 1 preserves an unrelated concurrent pending token 2 for the same key:
            c3.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo3Gen2)
            val aTokA = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c3.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo3Gen2)
            c3.retireUnattachedAgentLaunch(agentA.key, launchToken = aTokA)
            assertTrue("Retiring unattached token 1 must preserve unrelated pending token 2", agentA.key in c3.saveCurrentDeskLayout(null, expectedHubGen = demo3Gen2)!!.normalizedDetachedKeys)

            // (4) P2-4: Overlapping Remote Screen attachments T1 & T2 -> T2 goes Live, T1 goes Closed and disposes ->
            //     surviving T2 MUST keep ScreenPhase.Live (keyboard/WebView control remains enabled)!
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("hub-r62-4", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen4 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(c4.state.value.copy(machines = listOf(macA), sessions = listOf(agentA)))
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen4)
            val sTok1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val att1 = c4.attachRemoteScreenWindow(macA.id, expectedHubGen = gen4, launchFocusEpoch = 0L, launchToken = sTok1)!!
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen4)
            val sTok2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val att2 = c4.attachRemoteScreenWindow(macA.id, expectedHubGen = gen4, launchFocusEpoch = 0L, launchToken = sTok2)!!
            c4.toggleRemoteScreenViewOnly(macA.id, expectedHubGen = gen4)
            c4.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen4, expectedFocusEpoch = 0L, attachmentId = att2)
            assertEquals(ScreenPhase.Live, c4.state.value.remoteScreenTargets[macA.id]?.phase)
            // Older T1 reports Closed and disposes while T2 remains Live:
            c4.setRemoteScreenPhase(macA.id, ScreenPhase.Closed, expectedHubGen = gen4, expectedFocusEpoch = 0L, attachmentId = att1)
            assertEquals("Older T1 Closed must NOT overwrite surviving T2 Live phase", ScreenPhase.Live, c4.state.value.remoteScreenTargets[macA.id]?.phase)
            c4.detachRemoteScreenWindow(macA.id, expectedHubGen = gen4, attachmentId = att1)
            assertEquals("Disposing T1 must preserve surviving T2 Live phase", ScreenPhase.Live, c4.state.value.remoteScreenTargets[macA.id]?.phase)
            // When T2 itself later transitions to Closed, effective phase updates cleanly:
            c4.setRemoteScreenPhase(macA.id, ScreenPhase.Closed, expectedHubGen = gen4, expectedFocusEpoch = 0L, attachmentId = att2)
            assertEquals(ScreenPhase.Closed, c4.state.value.remoteScreenTargets[macA.id]?.phase)
            c4.detachRemoteScreenWindow(macA.id, expectedHubGen = gen4, attachmentId = att2)
            assertEquals(ScreenPhase.Unknown, c4.state.value.remoteScreenTargets[macA.id]?.phase)

            // (5) P2-5: Demo relocalization preserves an outstanding Overview recall callback & saveable state!
            var capturedReopen: (() -> Unit)? = null
            var overviewOpens = 0
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = {}
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = { _ ->
                overviewOpens += 1
                true
            }
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = { _, reopen ->
                capturedReopen = reopen
            }
            val c5 = SpatialAppController(scope = TestScope(dispatcher))
            c5.installLiveTransportsForTest(HubScope("demo-r62-5", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo5Gen1 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            val ovAtt = c5.attachOverviewWindow(launchFocusEpoch = 0L)
            assertTrue(c5.state.value.overviewWindowOpen)
            c5.openOrRecallOverviewWindow(fakeCtx)
            assertNotNull("Recall must schedule delayed reopen callback", capturedReopen)
            c5.detachOverviewWindow(ovAtt)
            // Demo relocalization happens mid-recall!
            c5.teardownActiveHubForTest(preserveFocusEpochs = true)
            val demo5Gen2 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            // Captured reopen callback fires after Demo relocalization -> MUST reopen Overview!
            val reopenCallback = capturedReopen!!
            reopenCallback.invoke()
            assertEquals("Pending Overview recall must survive Demo relocalization and invoke openOverviewWindow", 1, overviewOpens)
            assertTrue(
                "Save Current Layout must preserve overviewOpen across Demo relocalization during recall",
                c5.saveCurrentDeskLayout(null, expectedHubGen = demo5Gen2)!!.overviewOpen,
            )
            // Actual hub switch (preserveFocusEpochs=false) still invalidates pending Overview recall!
            c5.teardownActiveHubForTest(preserveFocusEpochs = false)
            val demo5Gen3 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            reopenCallback.invoke()
            assertEquals("Cross-hub teardown must invalidate Overview recall callback", 1, overviewOpens)
            assertFalse(c5.saveCurrentDeskLayout(null, expectedHubGen = demo5Gen3)!!.overviewOpen)
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.recallOverviewWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round63HardeningCoversScopedReloadLocalPhaseRouteRotationProvisionalTokenDemoDirectSuccessAndUnattachedCleanup() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r63-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r63-b", name = "Studio B", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r63-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:00:00Z",
        )
        val agentShared = Session(
            machineId = macA.id,
            sessionId = "agent-r63-shared",
            title = "Agent Shared",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T12:01:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            val closedScreens = mutableListOf<String>()
            val closedAgents = mutableListOf<String>()
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = { mid -> closedScreens += mid }
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = { _, sid -> closedAgents += sid }

            // (1) & (2) P2-1 & P2-2: Scoped Ctrl+R reset & Reconnect pass attachmentId + expectedRouteEpoch so
            //     T1 reloading/failing never overwrites surviving T2 Live phase, while T1 retains its own
            //     Closed/Blocked phase (enabling Reconnect & disabling keys) and takes over once T2 detaches!
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            c1.installLiveTransportsForTest(HubScope("hub-r63-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(
                c1.state.value.copy(
                    remoteScreenCredentials = RemoteScreenCredentials(
                        hubUrl = "https://hub-r63.local",
                        bearerToken = "tok-1",
                    ),
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            val tok1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val att1 = c1.attachRemoteScreenWindow(macA.id, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = tok1)!!
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            val tok2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val att2 = c1.attachRemoteScreenWindow(macA.id, expectedHubGen = gen1, launchFocusEpoch = 0L, launchToken = tok2)!!
            val initialRouteEpoch = c1.state.value.remoteScreenRouteEpoch
            c1.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen1, expectedFocusEpoch = 0L, attachmentId = att2, expectedRouteEpoch = initialRouteEpoch)
            assertEquals(ScreenPhase.Live, c1.state.value.remoteScreenTargets[macA.id]?.phase)

            // T1 triggers Ctrl+R scoped reset & reports Closed -> T2 Live stays intact!
            c1.resetRemoteScreenPhase(macA.id, expectedHubGen = gen1, expectedFocusEpoch = 0L, attachmentId = att1, expectedRouteEpoch = initialRouteEpoch)
            assertEquals("Scoped Ctrl+R reset from T1 must NOT clobber T2 Live phase", ScreenPhase.Live, c1.state.value.remoteScreenTargets[macA.id]?.phase)
            c1.setRemoteScreenPhase(macA.id, ScreenPhase.Closed, expectedHubGen = gen1, expectedFocusEpoch = 0L, attachmentId = att1, expectedRouteEpoch = initialRouteEpoch)
            assertEquals("T1 Closed must NOT clobber T2 Live phase", ScreenPhase.Live, c1.state.value.remoteScreenTargets[macA.id]?.phase)
            assertTrue("Closed phase offers Reconnect", ScreenPhase.Closed.offersReconnect)
            assertFalse("Closed phase disables page keys", ScreenPhase.Closed.takesKeys)
            assertTrue("Blocked phase offers Reconnect", ScreenPhase.Blocked.offersReconnect)
            assertFalse("Live phase does not offer Reconnect", ScreenPhase.Live.offersReconnect)

            // (3) P2-3: Same-generation route rotation invalidates ALL cached attachment phases and bumps
            //     remoteScreenRouteEpoch so neither detaching a sibling nor stale old-route callbacks resurrect Live!
            c1.simulateHubRouteChangeForTest("https://hub-r63-rotated.local")
            val rotatedRouteEpoch = c1.state.value.remoteScreenRouteEpoch
            assertTrue("Route rotation must advance remoteScreenRouteEpoch", rotatedRouteEpoch > initialRouteEpoch)
            assertEquals("Route rotation must reset target phase to Unknown", ScreenPhase.Unknown, c1.state.value.remoteScreenTargets[macA.id]?.phase)
            // Detaching T1 must NOT resurrect T2's pre-rotation Live phase:
            c1.detachRemoteScreenWindow(macA.id, expectedHubGen = gen1, attachmentId = att1)
            assertEquals("Detaching sibling after route rotation must NOT resurrect pre-rotation Live", ScreenPhase.Unknown, c1.state.value.remoteScreenTargets[macA.id]?.phase)
            // Stale old-route-epoch callback from T2 is ignored:
            c1.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen1, expectedFocusEpoch = 0L, attachmentId = att2, expectedRouteEpoch = initialRouteEpoch)
            assertEquals("Stale old-route-epoch Live callback must be ignored", ScreenPhase.Unknown, c1.state.value.remoteScreenTargets[macA.id]?.phase)
            // Fresh new-route-epoch callback from T2 is accepted:
            c1.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen1, expectedFocusEpoch = 0L, attachmentId = att2, expectedRouteEpoch = rotatedRouteEpoch)
            assertEquals("New-route-epoch Live callback must be accepted", ScreenPhase.Live, c1.state.value.remoteScreenTargets[macA.id]?.phase)

            // (4) P2-4: Provisional active token is cleared by explicit activation so retiring older promoted A1
            //     after explicit newer A2 launch keeps A active rather than reverting to mounted B!
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("hub-r63-4", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen4 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(c4.state.value.copy(machines = listOf(macA, macB), sessions = listOf(agentA)))
            // Launch A1 (unattached pending):
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen4)
            val tokA1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            // Open & mount B (B becomes active):
            c4.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen4)
            val tokB = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c4.attachRemoteScreenWindow(macB.id, expectedHubGen = gen4, launchFocusEpoch = 0L, launchToken = tokB))
            assertEquals(macB.id, c4.state.value.activeRemoteScreenMachineId)
            // MachinesEvent takes B offline -> A1 is promoted as provisional fallback:
            c4.applyServerEventForTest(persona.core.contracts.MachinesEvent(machines = listOf(macA, macB.copy(online = false))), expectedHubGen = gen4)
            assertEquals(macA.id, c4.state.value.activeRemoteScreenMachineId)
            // B comes back online:
            c4.applyServerEventForTest(persona.core.contracts.MachinesEvent(machines = listOf(macA, macB)), expectedHubGen = gen4)
            // User explicitly launches A2 (pending) -> clears provisional attribution from A1!
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen4)
            assertEquals(macA.id, c4.state.value.activeRemoteScreenMachineId)
            // Older A1 container closes without attaching -> MUST keep A active (via explicit A2), NOT revert to B!
            c4.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = tokA1)
            assertEquals("Retiring older A1 after explicit A2 activation must keep A active", macA.id, c4.state.value.activeRemoteScreenMachineId)
            assertEquals(macA.id, c4.saveCurrentDeskLayout(null, expectedHubGen = gen4)?.remoteScreenMachineId)

            // (5) P2-5: Successful direct Agent & Remote Screen launches that cross an in-place Demo
            //     relocalization MUST retain their pending ownership and NEVER fire spurious closes!
            val c5 = SpatialAppController(scope = TestScope(dispatcher))
            c5.installLiveTransportsForTest(HubScope("demo-r63-5", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val demo5Gen1 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ ->
                c5.teardownActiveHubForTest(preserveFocusEpochs = true)
                true
            }
            c5.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = demo5Gen1)
            val demo5Gen2 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            assertTrue(
                "Successful direct Agent launch across Demo relocalization must stay saveable",
                agentA.key in c5.saveCurrentDeskLayout(null, expectedHubGen = demo5Gen2)!!.normalizedDetachedKeys,
            )
            assertTrue("Successful direct Agent launch across Demo relocalization must NOT close window", closedAgents.isEmpty())

            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                c5.teardownActiveHubForTest(preserveFocusEpochs = true)
                true
            }
            c5.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demo5Gen2)
            val demo5Gen3 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(
                c5.state.value.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            assertEquals(
                "Successful direct Screen launch across Demo relocalization must stay saveable",
                macA.id,
                c5.saveCurrentDeskLayout(null, expectedHubGen = demo5Gen3)?.remoteScreenMachineId,
            )
            assertTrue("Successful direct Screen launch across Demo relocalization must NOT close window", closedScreens.isEmpty())
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }

            // (6) P2-6: Retiring a never-attached Agent launch cleans up its session subscription & terminal
            //     tracking when no other owner remains, while preserving shared Inspector or sibling pending owners!
            val c6 = SpatialAppController(scope = TestScope(dispatcher))
            c6.installLiveTransportsForTest(HubScope("hub-r63-6", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA, agentShared))
            val gen6 = c6.currentLifecycleGenForTest()
            c6.seedTestStateForTest(
                state = c6.state.value.copy(
                    machines = listOf(macA),
                    sessions = listOf(agentA, agentShared),
                    subwindowMode = SubwindowMode.AgentInspector(agentShared.key, persona.spacepro.state.SubwindowTab.Terminal),
                ),
                subscribed = setOf(agentA.key, agentShared.key),
                activeTerminals = setOf(agentA.key, agentShared.key),
            )
            c6.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen6)
            val unattachedTokA = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            c6.popOutAgentWindow(fakeCtx, agentShared.key, expectedHubGen = gen6)
            val unattachedTokShared = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            assertTrue(agentA.key in c6.trackedSubscribedSessionsForTest())
            assertTrue(agentA.key in c6.trackedActiveTerminalsForTest())

            // Never-attached Agent A closes -> MUST unsubscribe & stop terminal tracking immediately!
            c6.retireUnattachedAgentLaunch(agentA.key, launchToken = unattachedTokA)
            assertFalse("Retiring sole never-attached Agent launch must unsubscribe session", agentA.key in c6.trackedSubscribedSessionsForTest())
            assertFalse("Retiring sole never-attached Agent launch must stop terminal tracking", agentA.key in c6.trackedActiveTerminalsForTest())

            // Never-attached Agent Shared closes while Inspector(Terminal) still displays it -> MUST keep active!
            c6.retireUnattachedAgentLaunch(agentShared.key, launchToken = unattachedTokShared)
            assertTrue("Retiring never-attached launch must preserve shared Inspector subscription", agentShared.key in c6.trackedSubscribedSessionsForTest())
            assertTrue("Retiring never-attached launch must preserve shared Inspector terminal", agentShared.key in c6.trackedActiveTerminalsForTest())
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.closeDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }

    @Test
    fun round64HardeningCoversSuccessiveProvisionalRetirementsFailedRetryCleanupAndRouteBounceEpoch() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val macA = Machine(id = "mac-r64-a", name = "Studio A", online = true, os = "macos")
        val macB = Machine(id = "mac-r64-b", name = "Studio B", online = true, os = "macos")
        val macC = Machine(id = "mac-r64-c", name = "Studio C", online = true, os = "macos")
        val agentA = Session(
            machineId = macA.id,
            sessionId = "agent-r64-a",
            title = "Agent A",
            assistant = false,
            status = "working",
            updatedAt = "2026-12-19T13:00:00Z",
        )
        val fakeCtx = android.content.ContextWrapper(null)
        try {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ -> true }
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }

            // (1) P2-1: Successive unattached Remote Screen retirements (A1 -> B1 -> A2 -> C1; retire C1 -> A2 promoted;
            //     retire A2 -> MUST select B1 as most recent surviving launch, NOT older A1)!
            val c1 = SpatialAppController(scope = TestScope(dispatcher))
            c1.installLiveTransportsForTest(HubScope("hub-r64-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen1 = c1.currentLifecycleGenForTest()
            c1.seedTestStateForTest(c1.state.value.copy(machines = listOf(macA, macB, macC), sessions = listOf(agentA)))
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            c1.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen1)
            c1.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen1)
            val tokA2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            c1.openRemoteScreenWindow(fakeCtx, macC, expectedHubGen = gen1)
            val tokC1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertEquals(macC.id, c1.state.value.activeRemoteScreenMachineId)

            // Retire C1 -> rollback installs A2 as provisional active:
            c1.retireUnattachedRemoteScreenLaunch(macC.id, launchToken = tokC1)
            assertEquals(macA.id, c1.state.value.activeRemoteScreenMachineId)
            // Save layout while A2 is active -> side-effect free (must NOT disturb provisional attribution):
            assertEquals(macA.id, c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)?.remoteScreenMachineId)
            // Retire A2 -> must NOT stick to older A1; must promote most recent surviving launch B1!
            c1.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = tokA2)
            assertEquals("Retiring provisional A2 must promote B1 (most recent surviving launch), not older A1", macB.id, c1.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c1.saveCurrentDeskLayout(null, expectedHubGen = gen1)?.remoteScreenMachineId)

            // (2) P2-2: Failed Agent retry whose hook retires older pending A1 and returns false for A2
            //     MUST unsubscribe session & stop terminal tracking when A2 was the final owner!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("hub-r64-2", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen2 = c2.currentLifecycleGenForTest()
            c2.seedTestStateForTest(
                state = c2.state.value.copy(machines = listOf(macA), sessions = listOf(agentA)),
                subscribed = setOf(agentA.key),
                activeTerminals = setOf(agentA.key),
            )
            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen2)
            val tokAgent1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest!!
            assertTrue(agentA.key in c2.trackedSubscribedSessionsForTest())
            assertTrue(agentA.key in c2.trackedActiveTerminalsForTest())
            // Second launch A2: hook retires A1 (skipped cleanup because A2 still pending), then fails A2!
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = { _, _, _, _ ->
                c2.retireUnattachedAgentLaunch(agentA.key, launchToken = tokAgent1)
                false
            }
            c2.popOutAgentWindow(fakeCtx, agentA.key, expectedHubGen = gen2)
            assertNull("Failed final Agent retry must clear poppedAgentWindowKey", c2.state.value.poppedAgentWindowKey)
            assertFalse("Failed final Agent retry must unsubscribe session", agentA.key in c2.trackedSubscribedSessionsForTest())
            assertFalse("Failed final Agent retry must stop terminal tracking", agentA.key in c2.trackedActiveTerminalsForTest())

            // (3) P2-3: Rapid A -> B -> A route bounce within one generation advances remoteScreenRouteEpoch twice,
            //     invalidates cached attachment phases, and rejects delayed callbacks carrying the initial route epoch!
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("hub-r64-3", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen3 = c3.currentLifecycleGenForTest()
            c3.seedTestStateForTest(
                c3.state.value.copy(
                    remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://route-a.local", bearerToken = "tok"),
                    machines = listOf(macA),
                    sessions = listOf(agentA),
                ),
            )
            c3.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen3)
            val tokS = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            val attS = c3.attachRemoteScreenWindow(macA.id, expectedHubGen = gen3, launchFocusEpoch = 0L, launchToken = tokS)!!
            val epochA1 = c3.state.value.remoteScreenRouteEpoch
            c3.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen3, expectedFocusEpoch = 0L, attachmentId = attS, expectedRouteEpoch = epochA1)
            assertEquals(ScreenPhase.Live, c3.state.value.remoteScreenTargets[macA.id]?.phase)
            // Rapid route bounce A -> B -> A before Compose processes B:
            c3.simulateHubRouteChangeForTest("https://route-b.local")
            c3.simulateHubRouteChangeForTest("https://route-a.local")
            val epochA2 = c3.state.value.remoteScreenRouteEpoch
            assertEquals("Route bounce A -> B -> A must advance remoteScreenRouteEpoch by 2", epochA1 + 2L, epochA2)
            assertEquals(ScreenPhase.Unknown, c3.state.value.remoteScreenTargets[macA.id]?.phase)
            // Delayed Live callback from original route epoch A1 is rejected:
            c3.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen3, expectedFocusEpoch = 0L, attachmentId = attS, expectedRouteEpoch = epochA1)
            assertEquals("Stale A1 route epoch callback after A->B->A bounce must be rejected", ScreenPhase.Unknown, c3.state.value.remoteScreenTargets[macA.id]?.phase)
            // Fresh callback bound to A2 succeeds:
            c3.setRemoteScreenPhase(macA.id, ScreenPhase.Live, expectedHubGen = gen3, expectedFocusEpoch = 0L, attachmentId = attS, expectedRouteEpoch = epochA2)
            assertEquals(ScreenPhase.Live, c3.state.value.remoteScreenTargets[macA.id]?.phase)

            // (4) Round 65 P2-1: Preset pruning removes provisional/dominating preset A2 while preserving
            //     older direct A1 & newer direct B1 -> Dual Review MUST recompute fallback to B1!
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("hub-r65-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen4 = c4.currentLifecycleGenForTest()
            c4.seedTestStateForTest(c4.state.value.copy(machines = listOf(macA, macB, macC), sessions = listOf(agentA)))
            // 1. Directly launch A1 and save layout:
            c4.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen4)
            assertEquals(macA.id, c4.saveCurrentDeskLayout(null, expectedHubGen = gen4)?.remoteScreenMachineId)
            // 2. Directly launch B1:
            c4.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen4)
            // 3. Restore saved layout (creates preset-owned A2):
            assertNotNull(c4.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen4))
            // 4. Directly launch C1:
            c4.openRemoteScreenWindow(fakeCtx, macC, expectedHubGen = gen4)
            val tokC1R65 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            // 5. Retire C1 -> promotes preset A2 provisionally:
            c4.retireUnattachedRemoteScreenLaunch(macC.id, launchToken = tokC1R65)
            assertEquals(macA.id, c4.state.value.activeRemoteScreenMachineId)
            // 6. Apply Dual Review -> prunes preset A2 while preserving direct A1 & B1 -> MUST promote B1!
            assertNotNull(c4.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen4))
            assertEquals("Pruning provisional preset A2 while A1 & B1 survive must promote B1", macB.id, c4.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c4.saveCurrentDeskLayout(null, expectedHubGen = gen4)?.remoteScreenMachineId)

            // (5) Round 66 P2-1a: Direct A1 -> save -> Direct B1 -> Restore A2 -> Direct A3 -> Dual Review ->
            //     Retire unattached A3 -> MUST promote B1 (NOT older A1)!
            val c5 = SpatialAppController(scope = TestScope(dispatcher))
            c5.installLiveTransportsForTest(HubScope("hub-r66-1a", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen5 = c5.currentLifecycleGenForTest()
            c5.seedTestStateForTest(c5.state.value.copy(machines = listOf(macA, macB), sessions = listOf(agentA)))
            c5.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen5)
            assertEquals(macA.id, c5.saveCurrentDeskLayout(null, expectedHubGen = gen5)?.remoteScreenMachineId)
            c5.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen5)
            assertNotNull(c5.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen5))
            c5.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen5)
            val tokA3R66 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c5.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen5))
            assertEquals("Newer explicit direct A3 must stay active after Dual Review prunes older preset A2", macA.id, c5.state.value.activeRemoteScreenMachineId)
            c5.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = tokA3R66)
            assertEquals("Retiring explicit active owner A3 must promote B1 over older A1", macB.id, c5.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c5.saveCurrentDeskLayout(null, expectedHubGen = gen5)?.remoteScreenMachineId)

            // (6) Round 66 P2-1b: Mount B1 -> Direct A1 -> save -> Restore A2 whose launch hook injects Dual Review
            //     and returns false -> in-flight A2 never activated, so active A1 MUST survive (NOT revert to B1)!
            val c6 = SpatialAppController(scope = TestScope(dispatcher))
            c6.installLiveTransportsForTest(HubScope("hub-r66-1b", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen6 = c6.currentLifecycleGenForTest()
            c6.seedTestStateForTest(c6.state.value.copy(machines = listOf(macA, macB), sessions = listOf(agentA)))
            c6.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen6)
            val tokB1R66 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            assertNotNull(c6.attachRemoteScreenWindow(macB.id, expectedHubGen = gen6, launchFocusEpoch = 0L, launchToken = tokB1R66))
            c6.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen6)
            assertEquals(macA.id, c6.saveCurrentDeskLayout(null, expectedHubGen = gen6)?.remoteScreenMachineId)
            var injectedDualReview = false
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ ->
                if (!injectedDualReview) {
                    injectedDualReview = true
                    c6.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen6)
                }
                false
            }
            assertNotNull(c6.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen6))
            assertEquals("Failed in-flight preset A2 pruned by Dual Review must preserve active direct A1 over mounted B1", macA.id, c6.state.value.activeRemoteScreenMachineId)
            assertEquals(macA.id, c6.saveCurrentDeskLayout(null, expectedHubGen = gen6)?.remoteScreenMachineId)

            // (7) Round 67 P2-1: Direct A1 -> save -> Direct B1 -> Restore A2 -> Direct A3 -> delayed preset A2
            //     attaches & detaches before A3 attaches -> Dual Review -> retire unattached A3 -> MUST promote B1!
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = { _, _, _ -> true }
            val c7 = SpatialAppController(scope = TestScope(dispatcher))
            c7.installLiveTransportsForTest(HubScope("hub-r67-1", "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
            val gen7 = c7.currentLifecycleGenForTest()
            c7.seedTestStateForTest(c7.state.value.copy(machines = listOf(macA, macB), sessions = listOf(agentA)))
            c7.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen7)
            assertEquals(macA.id, c7.saveCurrentDeskLayout(null, expectedHubGen = gen7)?.remoteScreenMachineId)
            c7.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = gen7)
            assertNotNull(c7.restoreSavedWorkspace(fakeCtx, expectedHubGen = gen7))
            val layoutVerA2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
            val tokA2R67 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            c7.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = gen7)
            val tokA3R67 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
            // Delayed preset A2 attaches and detaches before A3 attaches -> must NOT strip A3's active ownership:
            val attA2R67 = c7.attachRemoteScreenWindow(
                machineId = macA.id,
                expectedHubGen = gen7,
                launchFocusEpoch = 0L,
                launchLayoutVersion = layoutVerA2,
                launchToken = tokA2R67,
            )!!
            c7.detachRemoteScreenWindow(macA.id, expectedHubGen = gen7, attachmentId = attA2R67)
            assertEquals(macA.id, c7.state.value.activeRemoteScreenMachineId)
            assertNotNull(c7.applyDeskPreset(fakeCtx, SpatialDeskPresetKind.DualReview, expectedHubGen = gen7))
            c7.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = tokA3R67)
            assertEquals("Retiring A3 after delayed A2 attach/detach must promote B1 over older A1", macB.id, c7.state.value.activeRemoteScreenMachineId)
            assertEquals(macB.id, c7.saveCurrentDeskLayout(null, expectedHubGen = gen7)?.remoteScreenMachineId)

            // (8) Round 68 P2-1: Demo relocalization MUST preserve explicit pending Remote Screen A3 ownership
            //     across BOTH (a) final cross-generation disposal of A2 and (b) reattach + detach of A2!
            suspend fun verifyDemoRelocalizationPreservesExplicitPendingA3(hubId: String, reattachBeforeDispose: Boolean) {
                val c = SpatialAppController(scope = TestScope(dispatcher))
                c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = listOf(agentA))
                val demoGen1 = c.currentLifecycleGenForTest()
                c.seedTestStateForTest(
                    c.state.value.copy(
                        workspaceMode = WorkspaceMode.Demo,
                        machines = listOf(macA, macB),
                        sessions = listOf(agentA),
                    ),
                )
                // 1. Launch A1 and save layout:
                c.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demoGen1)
                assertEquals(macA.id, c.saveCurrentDeskLayout(null, expectedHubGen = demoGen1)?.remoteScreenMachineId)
                // 2. Launch & mount B1:
                c.openRemoteScreenWindow(fakeCtx, macB, expectedHubGen = demoGen1)
                val tokB1 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
                val attB1 = c.attachRemoteScreenWindow(macB.id, expectedHubGen = demoGen1, launchFocusEpoch = 0L, launchToken = tokB1)!!
                // 3. Restore saved layout (launches preset A2):
                assertNotNull(c.restoreSavedWorkspace(fakeCtx, expectedHubGen = demoGen1))
                val layoutVerA2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenLayoutVersionForTest!!
                val tokA2 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
                // 4. Directly launch A3 (left pending):
                c.openRemoteScreenWindow(fakeCtx, macA, expectedHubGen = demoGen1)
                val tokA3 = persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest!!
                // 5. Attach delayed preset A2:
                val attA2 = c.attachRemoteScreenWindow(
                    machineId = macA.id,
                    expectedHubGen = demoGen1,
                    launchFocusEpoch = 0L,
                    launchLayoutVersion = layoutVerA2,
                    launchToken = tokA2,
                )!!
                // 6. Demo language relocalization (preserveFocusEpochs=true + Demo state restore):
                c.teardownActiveHubForTest(preserveFocusEpochs = true)
                val demoGen2 = c.currentLifecycleGenForTest()
                c.simulateDemoRelocalizationStateRestoreForTest(machines = listOf(macA, macB), sessions = listOf(agentA))
                // Reattach B1 in demoGen2:
                assertNotNull(c.attachRemoteScreenWindow(macB.id, expectedHubGen = demoGen2, launchFocusEpoch = 0L, launchToken = tokB1))
                // 7. Dispose A2 before A3 attaches (either cross-gen final dispose or reattach + detach):
                if (reattachBeforeDispose) {
                    val attA2Gen2 = c.attachRemoteScreenWindow(
                        machineId = macA.id,
                        expectedHubGen = demoGen2,
                        launchFocusEpoch = 0L,
                        launchLayoutVersion = layoutVerA2,
                        launchToken = tokA2,
                    )!!
                    c.detachRemoteScreenWindow(macA.id, expectedHubGen = demoGen2, attachmentId = attA2Gen2)
                } else {
                    c.detachRemoteScreenWindow(
                        machineId = macA.id,
                        expectedHubGen = demoGen1,
                        attachmentId = attA2,
                        finalContainerDispose = true,
                    )
                }
                // 8. Save current layout -> A MUST remain active & saved while explicit A3 is pending!
                assertEquals("Explicit pending A3 must remain active after Demo relocalization & A2 disposal ($hubId)", macA.id, c.state.value.activeRemoteScreenMachineId)
                assertEquals(macA.id, c.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)?.remoteScreenMachineId)
                // And once A3 itself retires without attaching, mounted B1 cleanly takes over!
                c.retireUnattachedRemoteScreenLaunch(macA.id, launchToken = tokA3)
                assertEquals("Retiring A3 after A2 disposal must promote mounted B1 ($hubId)", macB.id, c.state.value.activeRemoteScreenMachineId)
                assertEquals(macB.id, c.saveCurrentDeskLayout(null, expectedHubGen = demoGen2)?.remoteScreenMachineId)
                // Suppress unused warning on attB1:
                assertTrue(attB1 > 0L)
            }
            verifyDemoRelocalizationPreservesExplicitPendingA3("demo-r68-final-dispose", reattachBeforeDispose = false)
            verifyDemoRelocalizationPreservesExplicitPendingA3("demo-r68-reattach-dispose", reattachBeforeDispose = true)
        } finally {
            persona.spacepro.hooks.PicoOsHooks.openDetachedAgentWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.openDetachedRemoteScreenWindowHookForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedDetachedAgentTokenForTest = null
            persona.spacepro.hooks.PicoOsHooks.lastLaunchedRemoteScreenTokenForTest = null
        }
    }
}
