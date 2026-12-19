package persona.spacepro

import java.time.Instant
import java.time.ZoneOffset
import kotlin.math.abs
import kotlin.random.Random
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.HubUpdateEvent
import persona.core.contracts.Machine
import persona.core.contracts.MetricPoint
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SwarmMessage
import persona.core.contracts.Todo
import persona.core.contracts.api.DoneNotification
import persona.core.contracts.api.HubRelease
import persona.core.contracts.api.HubUpdateDevelopment
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.HubUpdatesUnsupported
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.PairedDevice
import persona.core.contracts.api.PairedDevices
import persona.core.contracts.generated.HubUpgradeCandidateID
import persona.core.contracts.generated.HubUpgradeClient
import persona.core.contracts.generated.HubUpgradeEpoch
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeStatus
import persona.spacepro.state.CockpitDictationShortcutAction
import persona.spacepro.state.DetachedWindowBinding
import persona.spacepro.state.HubParitySnapshot
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.InboxItemSummary
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.QuietHoursValidation
import persona.spacepro.state.ScrollTailFingerprint
import persona.spacepro.state.SpatialAgentLifecycleState
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialDeskPresetKind
import persona.spacepro.state.SpatialDeskPresetsModel
import persona.spacepro.state.SpatialDictationOwner
import persona.spacepro.state.SpatialDictationShortcutPolicy
import persona.spacepro.state.SpatialFollowBottomPolicy
import persona.spacepro.state.SpatialLightboxPan
import persona.spacepro.state.SpatialMachineTelemetryModel
import persona.spacepro.state.SpatialServerSettingsModel
import persona.spacepro.state.SpatialSessionStreamCoordinator
import persona.spacepro.state.SpatialSwarmBoardModel
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.ui.DetachedWindowLaunchGate
import persona.spacepro.ui.InboxWorkbenchFilter
import persona.spacepro.ui.SpatialWorkbenchModel
import persona.spacepro.ui.TodosWorkbenchFilter

/**
 * Pure JVM seeded randomized property and state-machine tests formalizing invariants
 * discovered and hardened across Space Pro Waves 1–19 (zero filesystem or network I/O).
 */
@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProFormalInvariantsPropertyTest {

    private object NoopTransport : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
    }

    private class ScriptedHubUpdates(
        var onStatus: suspend () -> HubUpdateStatus,
        var onCheck: suspend (Boolean) -> HubUpdateStatus,
        var onStart: suspend (Boolean, String?) -> HubUpdateStatus,
        var onSettings: suspend (Boolean?) -> HubUpdateStatus,
    ) : HubUpdates {
        var startDispatches = 0
        var settingsDispatches = 0

        override suspend fun status(): HubUpdateStatus = onStatus()
        override suspend fun check(): HubUpdateStatus = onCheck(false)
        override suspend fun check(preview: Boolean): HubUpdateStatus = onCheck(preview)
        override suspend fun start(now: Boolean): HubUpdateStatus = start(now, null)
        override suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus {
            startDispatches += 1
            return onStart(now, confirmClientCompat)
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?): HubUpdateStatus {
            settingsDispatches += 1
            return onSettings(auto)
        }
        override suspend fun cancel(): HubUpdateStatus = onStatus()
        override suspend fun history(): List<HubUpdateRecord> = emptyList()
    }

    // ---- Waves 1–4: Follow-bottom scroll, lightbox pan bounds & detached window binding/launch gate ----

    @Test
    fun propertyFollowBottomAndLightboxPanRespectGeometryInvariants() {
        val rng = Random(2026_0104)
        repeat(500) { trial ->
            val total = rng.nextInt(1, 40)
            val lastIdx = total - 1
            val lastVisible = rng.nextInt(0, total)
            val viewportEnd = rng.nextInt(200, 1600)
            val slop = rng.nextInt(0, 96)
            val lastBottom = rng.nextInt(0, 2400)

            val near = SpatialFollowBottomPolicy.isNearBottom(
                totalCount = total,
                lastVisibleIndex = lastVisible,
                lastVisibleBottomPx = lastBottom,
                viewportEndPx = viewportEnd,
                bottomSlopPx = slop,
            )
            val expectedNear = lastVisible == lastIdx && lastBottom <= viewportEnd + slop
            assertEquals("Trial $trial pixel near-bottom invariant failed", expectedNear, near)

            val overflow = SpatialFollowBottomPolicy.bottomOverflowPx(lastBottom, viewportEnd)
            assertEquals((lastBottom - viewportEnd).coerceAtLeast(0), overflow)

            val k1 = SessionKey("m1", "s-${rng.nextInt(3)}")
            val k2 = SessionKey("m1", "s-${rng.nextInt(3)}")
            val prevFp = ScrollTailFingerprint(k1, rng.nextInt(1, 20), rng.nextInt(0, 500), "id-${rng.nextInt(3)}")
            val nextFp = ScrollTailFingerprint(k2, rng.nextInt(1, 20), rng.nextInt(0, 500), "id-${rng.nextInt(3)}")
            if (k1 != k2) {
                assertTrue("Session switch must always auto-scroll", SpatialFollowBottomPolicy.shouldAutoScroll(false, prevFp, nextFp))
            } else {
                assertFalse("Unpinned reader in same session must never be yanked", SpatialFollowBottomPolicy.shouldAutoScroll(false, prevFp, nextFp))
                assertFalse("Identical fingerprint must never re-trigger scroll", SpatialFollowBottomPolicy.shouldAutoScroll(true, prevFp, prevFp))
            }
        }

        // Lightbox zoom/pan bounds across adversarial floats (NaN, Infinity, extreme offsets, aspect ratios).
        val specialFloats = floatArrayOf(Float.NaN, Float.POSITIVE_INFINITY, Float.NEGATIVE_INFINITY, -100f, 0f, 0.5f, 1f, 2.5f, 9f)
        repeat(500) { trial ->
            val rawZoom = if (trial < specialFloats.size) specialFloats[trial] else rng.nextFloat() * 6f - 1f
            val clampedZoom = SpatialLightboxPan.clampZoom(rawZoom)
            assertTrue("Clamped zoom must be finite", clampedZoom.isFinite())
            assertTrue(
                "Clamped zoom must stay in [${SpatialLightboxPan.MIN_ZOOM}, ${SpatialLightboxPan.MAX_ZOOM}]",
                clampedZoom in SpatialLightboxPan.MIN_ZOOM..SpatialLightboxPan.MAX_ZOOM,
            )
            val vw = rng.nextInt(200, 1920).toFloat()
            val vh = rng.nextInt(200, 1080).toFloat()
            val iw = if (rng.nextBoolean()) rng.nextInt(100, 3000).toFloat() else 0f
            val ih = if (rng.nextBoolean()) rng.nextInt(100, 3000).toFloat() else 0f
            val ox = rng.nextFloat() * 4000f - 2000f
            val oy = rng.nextFloat() * 4000f - 2000f

            val (atOneX, atOneY) = SpatialLightboxPan.clampOffset(ox, oy, 1f, vw, vh, iw, ih)
            assertEquals("1x zoom must always recenter X", 0f, atOneX, 1e-4f)
            assertEquals("1x zoom must always recenter Y", 0f, atOneY, 1e-4f)

            val (cx, cy) = SpatialLightboxPan.clampOffset(ox, oy, clampedZoom, vw, vh, iw, ih)
            val (ncx, ncy) = SpatialLightboxPan.clampOffset(-ox, -oy, clampedZoom, vw, vh, iw, ih)
            assertTrue("Clamped offsets must be finite", cx.isFinite() && cy.isFinite())
            assertEquals("Clamping must be odd-symmetric in X", -cx, ncx, 1e-3f)
            assertEquals("Clamping must be odd-symmetric in Y", -cy, ncy, 1e-3f)
            val maxPossibleX = (vw * clampedZoom - vw) / 2f + 1e-2f
            val maxPossibleY = (vh * clampedZoom - vh) / 2f + 1e-2f
            assertTrue("X offset bounded by zoomed viewport overflow", abs(cx) <= maxPossibleX)
            assertTrue("Y offset bounded by zoomed viewport overflow", abs(cy) <= maxPossibleY)
        }
    }

    @Test
    fun propertyDetachedWindowBindingAndLaunchGateExhaustiveSafety() {
        val rng = Random(2026_0418)
        val popped = SessionKey("m-pop", "s-pop")
        repeat(200) {
            val rawM = when (rng.nextInt(4)) {
                0 -> null
                1 -> "   "
                2 -> "m-${rng.nextInt(5)}"
                else -> " m-${rng.nextInt(5)} "
            }
            val rawS = when (rng.nextInt(4)) {
                0 -> null
                1 -> ""
                2 -> "s-${rng.nextInt(5)}"
                else -> " s-${rng.nextInt(5)} "
            }
            val hasM = !rawM.isNullOrBlank()
            val hasS = !rawS.isNullOrBlank()
            val binding = DetachedWindowBinding.resolve(rawM, rawS, if (rng.nextBoolean()) popped else null)
            when {
                hasM && hasS -> {
                    assertTrue(binding is DetachedWindowBinding.Binding.Bound)
                    assertEquals(SessionKey(rawM.trim(), rawS.trim()), binding.key)
                }
                hasM != hasS -> {
                    assertTrue("Partial extras must NEVER adopt fallback or bind", binding is DetachedWindowBinding.Binding.Unbound)
                    assertNull(binding.key)
                }
            }
        }

        // Exhaustive truth table for DetachedWindowLaunchGate.isInteractive across all 5 dimensions:
        val bools = listOf(false, true)
        val nullableLongs = listOf(null, 1L)
        for (hubMismatch in bools) {
            for (focusExcluded in bools) {
                for (layoutVer in nullableLongs) {
                    for (hasTarget in bools) {
                        for (attachedId in nullableLongs) {
                            val interactive = DetachedWindowLaunchGate.isInteractive(
                                hubMismatched = hubMismatch,
                                focusExcluded = focusExcluded,
                                bundleLayoutVersion = layoutVer,
                                hasAttachTarget = hasTarget,
                                attachedWindowId = attachedId,
                            )
                            val expected = !hubMismatch &&
                                !focusExcluded &&
                                !(layoutVer != null && hasTarget && attachedId == null)
                            assertEquals(expected, interactive)
                        }
                    }
                }
            }
        }
    }

    // ---- Waves 5–10: Dictation shortcut ownership & strict hub-generation isolation ----

    @Test
    fun propertyDictationShortcutNeverInterruptsForeignOwnerOrHiddenSurface() {
        val rng = Random(2026_0510)
        val assistantKey = SessionKey("m1", "assistant-1")
        val agentWritableKey = SessionKey("m1", "agent-w")
        val agentReadOnlyKey = SessionKey("m1", "agent-ro")
        val sessions = listOf(
            Session(machineId = "m1", sessionId = "assistant-1", title = "Assistant", assistant = true, status = "idle"),
            Session(machineId = "m1", sessionId = "agent-w", title = "Agent W", assistant = false, status = "idle"),
            Session(machineId = "m1", sessionId = "agent-ro", title = "Agent RO", assistant = false, status = "offline", archived = true),
        )
        val destinations = PrimaryDestination.entries
        val subwindows = listOf(
            SubwindowMode.None,
            SubwindowMode.AgentInspector(agentWritableKey, SubwindowTab.Chat),
            SubwindowMode.AgentInspector(agentWritableKey, SubwindowTab.Terminal),
            SubwindowMode.AgentInspector(agentReadOnlyKey, SubwindowTab.Chat),
            SubwindowMode.TerminalPane(agentWritableKey, title = "Pane"),
        )
        val owners = listOf(null, SpatialDictationOwner.Cockpit, SpatialDictationOwner.DetachedAgent)

        repeat(400) { trial ->
            val settingsOpen = rng.nextBoolean()
            val quickOpen = rng.nextBoolean()
            val unpaired = rng.nextBoolean()
            val dest = destinations[rng.nextInt(destinations.size)]
            val sub = subwindows[rng.nextInt(subwindows.size)]
            val webDest = if (rng.nextBoolean()) null else HubWebDestination.Inbox
            val activeKey = when (rng.nextInt(4)) {
                0 -> null
                1 -> assistantKey
                2 -> agentWritableKey
                else -> SessionKey("m2", "other")
            }
            val owner = if (activeKey == null) null else owners[rng.nextInt(owners.size)]

            val ui = SpatialUiState(
                workspaceMode = if (unpaired) WorkspaceMode.Unpaired else WorkspaceMode.Demo,
                settingsOpen = settingsOpen,
                quickSwitcherOpen = quickOpen,
                primaryDestination = dest,
                subwindowMode = sub,
                activeWebDestination = webDest,
                sessions = sessions,
                selectedAssistantSessionKey = assistantKey,
                activeDictationSessionKey = activeKey,
                activeDictationOwner = owner,
            )

            val resolved = SpatialDictationShortcutPolicy.resolveCockpitWritableComposerSession(ui)
            val action = SpatialDictationShortcutPolicy.resolveCockpitToggleAction(ui)

            if (settingsOpen || quickOpen || unpaired || sub is SubwindowMode.TerminalPane) {
                assertNull("Trial $trial: hidden/blocked surface must have no writable composer", resolved)
                assertEquals(CockpitDictationShortcutAction.Ignore, action)
            }
            if (owner == SpatialDictationOwner.DetachedAgent && activeKey != null) {
                assertEquals(
                    "Trial $trial: cockpit shortcut must NEVER interrupt a detached agent dictation owner",
                    CockpitDictationShortcutAction.Ignore,
                    action,
                )
            }
            if (action is CockpitDictationShortcutAction.Stop) {
                assertEquals(SpatialDictationOwner.Cockpit, owner)
                assertEquals(resolved, action.sessionKey)
            }
            if (action is CockpitDictationShortcutAction.Start) {
                assertNull(activeKey)
                assertEquals(resolved, action.sessionKey)
            }
        }
    }

    // ---- Waves 11–17: Workbenches total ordering, archived-stub exclusion & Swarm message merge ----

    @Test
    fun propertyWorkbenchesAndSwarmBoardPreserveFilteringOrderingAndMemoryBounds() {
        val rng = Random(2026_1117)
        val states = listOf("waiting_on_you", "stuck", "done_for_review", "working", null)
        repeat(150) { trial ->
            val inbox = List(rng.nextInt(0, 25)) { i ->
                InboxItemSummary(
                    id = "in-$i",
                    title = "Item $i",
                    source = "mail",
                    preview = "Preview $i",
                    done = rng.nextBoolean(),
                    unread = rng.nextBoolean(),
                    linkedProgressState = states[rng.nextInt(states.size)],
                )
            }
            val open = SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.Open)
            val done = SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.Done)
            val all = SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.All)
            assertEquals("Trial $trial: Open + Done must partition All", all.size, open.size + done.size)
            assertTrue(open.all { !it.done })
            assertTrue(done.all { it.done })
            // Open items must precede Done items in All:
            val firstDoneIdx = all.indexOfFirst { it.done }
            if (firstDoneIdx >= 0) {
                assertTrue(all.drop(firstDoneIdx).all { it.done })
            }

            // Machines cards must never count archived or archived_stub sessions and always rank online first:
            val machines = List(rng.nextInt(1, 8)) { m ->
                Machine(id = "m-$m", name = "Host $m", online = rng.nextBoolean())
            }
            val sessions = List(rng.nextInt(0, 25)) { s ->
                val mid = machines[rng.nextInt(machines.size)].id
                val archived = rng.nextBoolean()
                val stub = rng.nextBoolean()
                Session(
                    machineId = mid,
                    sessionId = "s-$s",
                    title = "Session $s",
                    assistant = rng.nextInt(5) == 0,
                    archived = archived,
                    sourceKind = if (stub) SpatialSessionStreamCoordinator.READ_ONLY_ARCHIVED_STUB_SOURCE_KIND else null,
                    status = if (rng.nextBoolean()) "working" else "idle",
                )
            }
            val cards = SpatialWorkbenchModel.buildMachineCards(machines, sessions, HubParitySnapshot())
            val firstOffline = cards.indexOfFirst { !it.machine.online }
            if (firstOffline >= 0) {
                assertTrue("Offline machines must never precede online machines", cards.drop(firstOffline).all { !it.machine.online })
            }
            for (card in cards) {
                val expectedActive = sessions.count {
                    it.machineId == card.machine.id &&
                        !it.assistant &&
                        !it.archived &&
                        it.sourceKind != SpatialSessionStreamCoordinator.READ_ONLY_ARCHIVED_STUB_SOURCE_KIND
                }
                assertEquals("Archived and archived_stub sessions must be excluded from machine cards", expectedActive, card.totalSessions)
            }

            // Todos partition: Done todos never appear in Open or Waiting:
            val now = Instant.parse("2026-12-19T10:00:00Z")
            val todos = List(rng.nextInt(0, 20)) { t ->
                Todo(
                    id = "t-$t",
                    title = "Todo $t",
                    doneAt = if (rng.nextBoolean()) now.minusSeconds(rng.nextLong(1, 3600)).toString() else null,
                    priority = if (rng.nextBoolean()) "high" else null,
                    startError = if (rng.nextInt(4) == 0) "boom" else null,
                )
            }
            val tOpen = SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Open, emptyMap(), now, ZoneOffset.UTC)
            val tWait = SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Waiting, emptyMap(), now, ZoneOffset.UTC)
            val tDone = SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Done, emptyMap(), now, ZoneOffset.UTC)
            assertTrue(tOpen.none { it.isDone })
            assertTrue(tWait.none { it.isDone })
            assertTrue(tDone.all { it.isDone })
            assertEquals(todos.size, tOpen.size + tDone.size)
        }

        // Swarm message merge: randomized out-of-order batches + collisions stay strictly ascending & capped:
        val cap = 25
        var merged = emptyList<SwarmMessage>()
        val latestBodyBySeq = HashMap<Long, String>()
        repeat(60) { batchIdx ->
            val batch = List(rng.nextInt(0, 12)) { j ->
                val seq = rng.nextLong(1L, 60L)
                val body = "b$batchIdx-$j"
                SwarmMessage(seq = seq, agent = "w-${rng.nextInt(3)}", text = body)
            }
            for (m in batch) latestBodyBySeq[m.seq] = m.text
            merged = SpatialSwarmBoardModel.mergeMessages(merged, batch, maxCount = cap)
            assertTrue("Merged messages must stay bounded by maxCount=$cap", merged.size <= cap)
            for (i in 1 until merged.size) {
                assertTrue("Merged messages must be strictly ascending by seq", merged[i - 1].seq < merged[i].seq)
            }
            for (m in merged) {
                assertEquals("Newer entry must win on seq collision", latestBodyBySeq[m.seq], m.text)
            }
        }
    }

    // ---- Wave 18: Telemetry sparkline summary & Spatial Desk Presets safety ----

    @Test
    fun propertyTelemetrySummariesAndDeskPresetsEnforceStrictBoundsAndEligibility() {
        val rng = Random(2026_0018)
        repeat(400) { trial ->
            val n = rng.nextInt(0, 40)
            val points = List(n) { i ->
                val isGap = rng.nextInt(4) == 0
                val cpu = when {
                    isGap -> null
                    rng.nextInt(15) == 0 -> Double.NaN
                    rng.nextInt(15) == 0 -> Double.POSITIVE_INFINITY
                    else -> rng.nextDouble(-20.0, 130.0)
                }
                MetricPoint(t = 1_700_000_000L + i * 60L, cpu = cpu, gap = isGap)
            }
            val summary = SpatialMachineTelemetryModel.summarizeCpuHistoryPoints(points)
            val validValues = points.mapNotNull { p ->
                if (p.gap) null else p.cpu?.takeIf(Double::isFinite)
            }
            if (validValues.isEmpty()) {
                assertNull("Trial $trial: all-gap/non-finite series must produce null summary", summary)
            } else {
                assertNotNull(summary)
                val s = summary!!
                assertTrue("min <= latest <= max", s.minPercent <= s.latestPercent && s.latestPercent <= s.maxPercent)
                assertTrue("bounds in 0..100", s.minPercent in 0..100 && s.maxPercent in 0..100)
                // Count interior contiguous gap runs independently:
                var expectedGaps = 0
                var seenValid = false
                var inGap = false
                for (p in points) {
                    val v = if (p.gap) null else p.cpu?.takeIf(Double::isFinite)
                    if (v == null) {
                        if (seenValid) inGap = true
                    } else {
                        if (inGap) {
                            expectedGaps += 1
                            inGap = false
                        }
                        seenValid = true
                    }
                }
                assertEquals("Trial $trial: interior gap run count mismatch", expectedGaps, s.gapCount)
            }
        }

        // Spatial Desk Presets across 300 random workspaces:
        repeat(300) { trial ->
            val machines = List(rng.nextInt(1, 5)) { m ->
                Machine(id = "m-$m", name = "Host $m", online = rng.nextBoolean())
            }
            val sessions = List(rng.nextInt(0, 15)) { s ->
                val mid = machines[rng.nextInt(machines.size)].id
                val kind = when (rng.nextInt(5)) {
                    0 -> SpatialSwarmBoardModel.READ_ONLY_SWARM_STUB_SOURCE_KIND
                    1 -> SpatialSessionStreamCoordinator.READ_ONLY_ARCHIVED_STUB_SOURCE_KIND
                    else -> null
                }
                Session(
                    machineId = mid,
                    sessionId = "s-$s",
                    title = "Session $s",
                    assistant = rng.nextInt(4) == 0,
                    archived = rng.nextBoolean(),
                    sourceKind = kind,
                    status = if (rng.nextInt(4) == 0) "offline" else "working",
                    updatedAt = "2026-12-19T10:${(s % 59).toString().padStart(2, '0')}:00Z",
                )
            }
            val pendingRemovals = sessions.filter { rng.nextInt(5) == 0 }.mapTo(HashSet()) { it.key }
            val ui = SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                machines = machines,
                sessions = sessions,
                agentLifecycle = SpatialAgentLifecycleState(pendingRemovals = pendingRemovals),
            )
            val onlineMachineIds = machines.filter { it.online }.mapTo(HashSet()) { it.id }
            val sessionByKey = sessions.associateBy { it.key }

            val focusPlan = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.Focus, ui)
            assertTrue("Trial $trial: Focus must never open overview", !focusPlan.openOverviewWindow)
            assertTrue("Trial $trial: Focus must detach 0 agents", focusPlan.detachedAgentKeys.isEmpty())
            assertNull("Trial $trial: Focus must open no remote screen", focusPlan.remoteScreenMachine)

            val dualPlan = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.DualReview, ui)
            assertTrue("Trial $trial: DualReview detaches <= 1 agent", dualPlan.detachedAgentKeys.size <= 1)

            val cmdPlan = SpatialDeskPresetsModel.planFor(SpatialDeskPresetKind.MultiAgentCommand, ui)
            assertTrue("Trial $trial: MultiAgentCommand detaches <= 2 agents", cmdPlan.detachedAgentKeys.size <= 2)
            cmdPlan.remoteScreenMachine?.let { rs ->
                assertTrue("Trial $trial: RemoteScreen machine must be online", rs.online)
            }

            for (key in dualPlan.detachedAgentKeys + cmdPlan.detachedAgentKeys) {
                val s = sessionByKey[key]!!
                assertFalse("Trial $trial: planned detached agent cannot be assistant", s.assistant)
                assertFalse("Trial $trial: planned detached agent cannot be archived", s.archived)
                assertFalse("Trial $trial: planned detached agent cannot be swarm_stub", SpatialSwarmBoardModel.isReadOnlySwarmStub(s))
                assertTrue(
                    "Trial $trial: planned detached agent cannot be archived_stub",
                    s.sourceKind != SpatialSessionStreamCoordinator.READ_ONLY_ARCHIVED_STUB_SOURCE_KIND,
                )
                assertTrue("Trial $trial: planned detached agent cannot be pending removal", key !in pendingRemovals)
                assertTrue("Trial $trial: planned detached agent must belong to an online machine", s.machineId in onlineMachineIds)
                assertFalse("Trial $trial: planned detached agent cannot be offline", s.status.equals("offline", ignoreCase = true))
            }
        }
    }

    // ---- Wave 19: Source selection, Paired Devices, Quiet Hours & Randomized Server-Updates State Machine ----

    @Test
    fun propertyServerSettingsSourceSelectionDeviceRevocationAndQuietHoursInvariants() {
        // 1. Source selection matches server/internal/hub/selfupdate.go:1130 (configured availability != web-dev selection):
        val devConfigured = HubUpdateDevelopment(configured = true, branch = "main")
        val releaseWithDevAvail = HubUpdateStatus(
            version = "1.46.0",
            build = 4600,
            channel = "release",
            source = "release",
            development = devConfigured,
        )
        assertEquals("release", SpatialServerSettingsModel.effectiveUpdateSource(releaseWithDevAvail))
        assertFalse(
            "Release hub with development support configured must NOT be labeled development auto-updates",
            SpatialServerSettingsModel.isDevelopmentUpdateSource(releaseWithDevAvail),
        )
        val betaWithDevAvail = releaseWithDevAvail.copy(channel = "beta", source = "beta")
        assertEquals("beta", SpatialServerSettingsModel.effectiveUpdateSource(betaWithDevAvail))
        assertFalse(
            "Beta hub with development support configured must NOT be labeled development auto-updates",
            SpatialServerSettingsModel.isDevelopmentUpdateSource(betaWithDevAvail),
        )
        val omittedSourceWithDevAvail = releaseWithDevAvail.copy(source = null, channel = "release")
        assertEquals("release", SpatialServerSettingsModel.effectiveUpdateSource(omittedSourceWithDevAvail))
        assertFalse(
            "Omitted source fallback must NOT treat development.configured availability as web-dev selection",
            SpatialServerSettingsModel.isDevelopmentUpdateSource(omittedSourceWithDevAvail),
        )
        val selectedWebDev = releaseWithDevAvail.copy(source = "web-dev")
        assertEquals("web-dev", SpatialServerSettingsModel.effectiveUpdateSource(selectedWebDev))
        assertTrue(SpatialServerSettingsModel.isDevelopmentUpdateSource(selectedWebDev))

        // 2. Partial prefs payload emits strictly the non-null edited keys:
        val pInputOnly = SpatialServerSettingsModel.partialNotificationPrefsPayload(input = false, done = null)
        assertEquals(setOf("input"), pInputOnly.keys)
        val pDoneOnly = SpatialServerSettingsModel.partialNotificationPrefsPayload(input = null, done = DoneNotification.Off)
        assertEquals(setOf("done"), pDoneOnly.keys)
        val pBoth = SpatialServerSettingsModel.partialNotificationPrefsPayload(input = true, done = DoneNotification.Always)
        assertEquals(setOf("input", "done"), pBoth.keys)
        val pNone = SpatialServerSettingsModel.partialNotificationPrefsPayload(input = null, done = null)
        assertTrue(pNone.isEmpty())

        // 3. Quiet-Hours HH:MM validation property across 500 random inputs:
        val rng = Random(2026_1901)
        val hhmmRegex = Regex("^([01]\\d|2[0-3]):[0-5]\\d$")
        repeat(500) {
            val enabled = rng.nextBoolean()
            val h1 = rng.nextInt(-2, 27)
            val m1 = rng.nextInt(-2, 65)
            val h2 = rng.nextInt(-2, 27)
            val m2 = rng.nextInt(-2, 65)
            val raw1 = if (rng.nextInt(10) == 0) "bad" else "${h1.toString().padStart(2, '0')}:${m1.toString().padStart(2, '0')}"
            val raw2 = if (rng.nextInt(10) == 0) "" else "${h2.toString().padStart(2, '0')}:${m2.toString().padStart(2, '0')}"
            val res = SpatialServerSettingsModel.validateQuietHours(enabled, raw1, raw2)
            val v1 = h1 in 0..23 && m1 in 0..59 && raw1 != "bad"
            val v2 = h2 in 0..23 && m2 in 0..59 && raw2.isNotEmpty()
            when {
                !v1 || !v2 -> assertEquals(QuietHoursValidation.InvalidTimeFormat, res)
                enabled && h1 == h2 && m1 == m2 -> assertEquals(QuietHoursValidation.EmptyWindow, res)
                else -> {
                    assertTrue(res is QuietHoursValidation.Valid)
                    val valid = res as QuietHoursValidation.Valid
                    assertTrue(hhmmRegex.matches(valid.start))
                    assertTrue(hhmmRegex.matches(valid.end))
                    if (enabled) assertTrue(valid.start != valid.end)
                }
            }
        }

        // 4. Paired devices self-revocation protection & collision-free shortDeviceId:
        repeat(200) { trial ->
            val sharedSuffix = "abc123"
            val count = rng.nextInt(2, 8)
            val devices = List(count) { i ->
                val id = if (i < 2) "dev_collide_${i}_$sharedSuffix" else "dev_unique_${trial}_${i}_${100000 + i}"
                PairedDevice(
                    id = id,
                    name = "Device $i",
                    kind = "phone",
                    role = "full",
                    revokedAt = if (i == count - 1 && rng.nextBoolean()) "2026-12-18T00:00:00Z" else null,
                )
            }
            val currentIdx = rng.nextInt(count)
            val currentId = devices[currentIdx].id
            val resolvedFromServer = rng.nextBoolean()
            val paired = PairedDevices(
                devices = devices.filter { it.revokedAt == null },
                currentId = if (resolvedFromServer) currentId else null,
                revoked = devices.filter { it.revokedAt != null },
            )
            val localId = if (resolvedFromServer) null else currentId
            // Unresolved current device must block ALL revocations:
            val unresolvedPaired = paired.copy(currentId = null)
            for (d in paired.devices) {
                assertFalse("Unresolved current device must block revoking ${d.id}", SpatialServerSettingsModel.canRevokeDevice(unresolvedPaired, d, localDeviceId = null))
            }
            // Current device can NEVER be revoked, and already-revoked devices can NEVER be revoked:
            for (d in devices) {
                val canRevoke = SpatialServerSettingsModel.canRevokeDevice(paired, d, localDeviceId = localId)
                if (d.id == currentId || !d.revokedAt.isNullOrBlank()) {
                    assertFalse("Trial $trial: current or revoked device ${d.id} must NEVER be revocable", canRevoke)
                }
            }
            // Colliding 6-char suffix IDs must fall back to full IDs so labels remain unique:
            val activeIds = paired.devices.map { it.id }
            val shortLabels = activeIds.map { SpatialServerSettingsModel.shortDeviceId(it, activeIds) }
            assertEquals("Active shortDeviceId labels must never collide", activeIds.distinct().size, shortLabels.distinct().size)
        }
    }

    @Test
    fun randomizedServerUpdatesStateMachineEnforcesCausalMonotonicityAndRouteFencing() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = HubRelease(version = "2.0.0", build = 2000L, newer = true)
        val epochA = HubUpgradeEpoch("prop-epoch-a")
        val epochB = HubUpgradeEpoch("prop-epoch-b")
        val candId = HubUpgradeCandidateID("prop-cand-1")

        for (seed in 1..15) {
            val rng = Random(seed * 10007L + 19L)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(
                HubScope("hub-prop-$seed", "gen-1"),
                NoopTransport,
                null,
                sessions = emptyList(),
            )
            val gen = c.currentLifecycleGenForTest()
            var serverEpoch = epochA
            var serverRev = 1
            var serverAuto = false
            var serverRisk: HubUpgradeRisk? = null
            var serverSource = "release"
            var routeCurrent = true

            fun makeStatus(
                epoch: HubUpgradeEpoch = serverEpoch,
                rev: Int = serverRev,
                auto: Boolean = serverAuto,
                risk: HubUpgradeRisk? = serverRisk,
                source: String = serverSource,
                authorized: Boolean = true,
            ): HubUpdateStatus = HubUpdateStatus(
                version = "1.99.0",
                build = 1990L,
                channel = if (source == "beta") "beta" else "release",
                source = source,
                canUpdate = risk != HubUpgradeRisk.HardBlock,
                auto = auto,
                state = "available",
                latest = rel,
                confirmClientCompat = if (authorized && risk == HubUpgradeRisk.ClientCompatWarning) "tok-$seed-$rev" else null,
                upgrade = HubUpgradeStatus(
                    epoch = epoch,
                    revision = rev,
                    candidateId = candId,
                    risk = risk,
                    newlyIncompatibleCount = if (risk == HubUpgradeRisk.ClientCompatWarning) 1 else null,
                    affectedClients = if (authorized && risk == HubUpgradeRisk.ClientCompatWarning) {
                        listOf(HubUpgradeClient(name = "iPhone", online = true, previouslyIncompatible = false))
                    } else {
                        null
                    },
                ),
            )

            val api = ScriptedHubUpdates(
                onStatus = {
                    if (!routeCurrent) {
                        throw HubUpdatesUnsupported()
                    }
                    makeStatus(authorized = true)
                },
                onCheck = { _ ->
                    // Simulate 15s server-cached check occasionally carrying stale auto polarity:
                    val staleAuto = if (rng.nextInt(3) == 0) !serverAuto else serverAuto
                    makeStatus(auto = staleAuto, authorized = true)
                },
                onStart = { _, _ ->
                    makeStatus(authorized = true).copy(state = "downloading", canCancel = true)
                },
                onSettings = { auto ->
                    serverAuto = auto == true
                    makeStatus(authorized = true)
                },
            )
            c.hubUpdatesOverrideForTest = api
            c.updatesRouteCurrentOverrideForTest = { routeCurrent }

            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesLoaded)
            assertTrue(c.state.value.serverSettings.updatesSupported)
            assertNotNull("Initial refresh must populate updateStatus", c.state.value.serverSettings.updateStatus)
            assertFalse("Initial refresh must settle non-stale", c.state.value.serverSettings.updatesStatusStale)

            var highestCommittedRevInEpochA = 1
            var highestCommittedRevInEpochB = 0

            repeat(25) { step ->
                val ssBefore = c.state.value.serverSettings
                val startsBefore = api.startDispatches
                val settingsBefore = api.settingsDispatches

                when (rng.nextInt(8)) {
                    0 -> {
                        // Advance server revision or risk and push redacted broadcast:
                        serverRev += 1
                        serverRisk = when (rng.nextInt(3)) {
                            0 -> null
                            1 -> HubUpgradeRisk.ClientCompatWarning
                            else -> HubUpgradeRisk.HardBlock
                        }
                        c.applyServerEventForTest(
                            HubUpdateEvent(makeStatus(authorized = false), redacted = true),
                            expectedHubGen = gen,
                        )
                    }
                    1 -> {
                        // Delayed older-revision push within current epoch must NEVER regress displayed revision:
                        val staleRev = (serverRev - rng.nextInt(1, 3)).coerceAtLeast(1)
                        c.applyServerEventForTest(
                            HubUpdateEvent(makeStatus(rev = staleRev, risk = null, authorized = false), redacted = true),
                            expectedHubGen = gen,
                        )
                    }
                    2 -> {
                        // Competing epoch push (HardBlock) -> must trigger reconciliation or mark stale:
                        val otherEpoch = if (serverEpoch == epochA) epochB else epochA
                        c.applyServerEventForTest(
                            HubUpdateEvent(makeStatus(epoch = otherEpoch, rev = 1, risk = HubUpgradeRisk.HardBlock, authorized = false), redacted = true),
                            expectedHubGen = gen,
                        )
                    }
                    3 -> {
                        // Toggle auto-update: if stale BEFORE call, MUST execute 0 PUTs:
                        c.setServerAutoUpdate(!serverAuto, expectedHubGen = gen, expectedSource = serverSource)
                        if (ssBefore.updatesStatusStale) {
                            advanceUntilIdle()
                            assertEquals("Seed $seed step $step: stale status must block auto-update PUT", settingsBefore, api.settingsDispatches)
                        }
                    }
                    4 -> {
                        // Attempt Install: if stale OR hard-blocked BEFORE call, MUST execute 0 starts:
                        c.startServerUpdate(now = true, expectedHubGen = gen)
                        if (ssBefore.updatesStatusStale || ssBefore.updatesHardBlocked || ssBefore.updateStatus?.isHardBlocked == true) {
                            advanceUntilIdle()
                            assertEquals("Seed $seed step $step: stale/hard-blocked status must block start()", startsBefore, api.startDispatches)
                        }
                    }
                    5 -> {
                        // Async Check (possibly returning stale cached auto polarity):
                        c.checkServerUpdates(expectedHubGen = gen)
                    }
                    6 -> {
                        // Flip route obsolete -> obsolete 404 must NEVER clear updatesSupported=true or cached status -> recover route:
                        val cachedBeforeRouteFlip = ssBefore.updateStatus
                        routeCurrent = false
                        c.refreshServerUpdates(expectedHubGen = gen)
                        advanceUntilIdle()
                        assertTrue("Seed $seed step $step: obsolete-route 404 must never flip updatesSupported=false", c.state.value.serverSettings.updatesSupported)
                        assertEquals("Seed $seed step $step: obsolete-route 404 must preserve cached updateStatus", cachedBeforeRouteFlip, c.state.value.serverSettings.updateStatus)
                        assertTrue("Seed $seed step $step: obsolete-route 404 must mark status stale", c.state.value.serverSettings.updatesStatusStale)
                        assertEquals("hub_err_transport", c.state.value.serverSettings.updatesError)
                        routeCurrent = true
                    }
                    7 -> {
                        // Stale hubGen event/action must be completely ignored even after coroutine scheduler advances:
                        c.setServerAutoUpdate(!serverAuto, expectedHubGen = gen + 99L)
                        c.applyServerEventForTest(
                            HubUpdateEvent(makeStatus(epoch = epochB, rev = 99, risk = HubUpgradeRisk.HardBlock), redacted = false),
                            expectedHubGen = gen + 99L,
                        )
                        advanceUntilIdle()
                        assertEquals("Seed $seed step $step: stale hubGen auto PUT must execute 0 dispatches", settingsBefore, api.settingsDispatches)
                        assertEquals("Seed $seed step $step: stale hubGen event/PUT must leave serverSettings unchanged", ssBefore, c.state.value.serverSettings)
                    }
                }
                advanceUntilIdle()

                // Universal post-step safety invariants:
                val ssAfter = c.state.value.serverSettings
                assertTrue("Seed $seed step $step: live hub must retain updatesSupported=true", ssAfter.updatesSupported)
                val displayed = ssAfter.updateStatus
                assertNotNull("Seed $seed step $step: live hub must never silently discard updateStatus", displayed)
                val status = displayed!!
                val ep = status.upgrade?.epoch
                val rev = status.upgrade?.revision ?: 0
                if (ep == epochA) {
                    assertTrue(
                        "Seed $seed step $step: epochA revision must never regress ($rev < $highestCommittedRevInEpochA)",
                        rev >= highestCommittedRevInEpochA,
                    )
                    highestCommittedRevInEpochA = rev
                } else if (ep == epochB) {
                    assertTrue(
                        "Seed $seed step $step: epochB revision must never regress ($rev < $highestCommittedRevInEpochB)",
                        rev >= highestCommittedRevInEpochB,
                    )
                    highestCommittedRevInEpochB = rev
                }
                // Actionable client_compat_warning must never be published non-stale without a token:
                if (!ssAfter.updatesStatusStale &&
                    status.isClientCompatWarning &&
                    SpatialServerSettingsModel.canStartUpdate(status)
                ) {
                    assertFalse(
                        "Seed $seed step $step: non-stale actionable ClientCompatWarning must carry token",
                        status.confirmClientCompat.isNullOrBlank(),
                    )
                }
                // Stale hubGen teardown isolation check on last step:
                if (step == 24) {
                    c.teardownActiveHubForTest()
                    assertTrue("Teardown must advance hub lifecycle generation", c.currentLifecycleGenForTest() > gen)
                    assertEquals(0, c.retryOpIdCountForTest())
                    assertNull(c.state.value.serverSettings.updateStatus)
                }
            }
        }
    }
}
