package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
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
import persona.core.contracts.HubScope
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.FinishedPane
import persona.core.contracts.api.FinishedPanes
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PANE_CWD_FEATURE
import persona.core.contracts.api.PANE_HOME_SPACE_FEATURE
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneSpaceRole
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneSplitResult
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.TerminalScreen
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.api.isPaneAddress
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.HttpTerminalPanes
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialTerminalControlState
import persona.spacepro.state.SpatialTerminalCoordinator
import persona.spacepro.state.SpatialTerminalPanesModel
import persona.spacepro.state.SpatialTerminalPanesState
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.ui.coreOrHubErrorRes

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave16TerminalPanesTest {

    private class FakeTerminalPanes(
        var writable: Boolean = true,
        var supportsHome: Boolean = true,
        var opensCwd: Boolean = true,
        var response: PanesResponse = defaultResponse(),
    ) : TerminalPanes {
        override val available: Flow<Boolean> = flowOf(true)
        override val homeSpaceAvailable: Flow<Boolean> = flowOf(true)
        override fun canWrite(machineId: String): Boolean = writable
        override fun supportsHomeSpace(machineId: String): Boolean = supportsHome
        override fun opensInFolder(machineId: String): Boolean = opensCwd

        var panesCalls = 0
        var panesGate: CompletableDeferred<Unit>? = null
        var homeGate: CompletableDeferred<Unit>? = null
        var splitGate: CompletableDeferred<Unit>? = null
        var panesResponses = ArrayDeque<PanesResponse>()
        var homeShellFailure: Throwable? = null
        var nextHomeTab = NewPaneTab(pane = "w0:p9", terminal = "pane:w0:p9", tabId = "t-home")
        var nextNewTab = NewPaneTab(pane = "w1:p5", terminal = "pane:w1:p5", tabId = "t-5")
        var nextSplit = PaneSplitResult(pane = "w1:p6", terminal = "pane:w1:p6")
        var previewFinished = FinishedPanes(closed = listOf(FinishedPane(pane = "w1:p2", why = "agent_stopped")))
        var confirmFinishedResult = FinishedPanes(closed = listOf(FinishedPane(pane = "w1:p2", why = "agent_stopped")))

        val homeCalls = mutableListOf<Triple<String, Boolean, String?>>()
        val newTabCalls = mutableListOf<List<String?>>()
        val splitCalls = mutableListOf<Triple<String, String, PaneSplitDirection>>()
        val renameCalls = mutableListOf<Triple<String, String, String>>()
        val closeCalls = mutableListOf<Pair<String, String>>()
        val closeTabCalls = mutableListOf<Pair<String, String>>()
        val closeFinishedCalls = mutableListOf<Triple<String, Boolean, List<String>>>()

        override suspend fun panes(machineId: String): PanesResponse {
            panesCalls += 1
            val resp = if (panesResponses.isNotEmpty()) panesResponses.removeFirst() else response
            panesGate?.await()
            return resp
        }

        override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?): NewPaneTab {
            homeCalls += Triple(machineId, reuse, kind)
            homeGate?.await()
            homeShellFailure?.let { throw it }
            return nextHomeTab
        }

        override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?): NewPaneTab {
            newTabCalls += listOf(machineId, workspaceId, kind, cwd)
            return nextNewTab
        }

        override suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult {
            splitCalls += Triple(machineId, pane, direction)
            splitGate?.await()
            return nextSplit
        }

        override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
            renameCalls += Triple(machineId, tabId, label)
        }

        override suspend fun close(machineId: String, pane: String) {
            closeCalls += machineId to pane
        }

        override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
            closeTabCalls += machineId to tabId
        }

        override suspend fun closeFinished(machineId: String, preview: Boolean, panes: List<String>): FinishedPanes {
            closeFinishedCalls += Triple(machineId, preview, panes)
            return if (preview) previewFinished else confirmFinishedResult
        }
    }

    private class RecordingTerminalTransport : TerminalTransport {
        override val connection = MutableStateFlow(ConnectionState.Online)
        override val features = MutableStateFlow(setOf(HttpTerminalPanes.TERMINAL_PANES))
        override val events = kotlinx.coroutines.flow.emptyFlow<persona.core.contracts.TerminalEvent>()

        val subscribed = mutableListOf<SessionKey>()
        val subscribedSizes = mutableListOf<Pair<SessionKey, TerminalSize?>>()
        val subscribedTakeovers = mutableListOf<Pair<SessionKey, Boolean>>()
        val unsubscribed = mutableListOf<SessionKey>()
        val inputs = mutableListOf<Pair<SessionKey, String>>()
        val keysCalls = mutableListOf<Triple<SessionKey, List<String>, String>>()
        var inputAccepts: Boolean = true
        var onInputSideEffect: (() -> Unit)? = null
        var screenCalls = 0
        var screenGate: CompletableDeferred<Unit>? = null
        var screenText = "$ pwd\n/Users/alex/persona\n"

        override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean): Boolean {
            subscribed += key
            subscribedSizes += key to size
            subscribedTakeovers += key to takeover
            return true
        }

        override fun unsubscribe(key: SessionKey) {
            unsubscribed += key
        }

        override fun input(
            key: SessionKey,
            text: String,
            size: TerminalSize?,
            scroll: Int,
            at: persona.core.contracts.api.TerminalCellPosition?,
            click: persona.core.contracts.api.TerminalCellPosition?,
        ): Boolean {
            if (!inputAccepts) return false
            onInputSideEffect?.invoke()
            inputs += key to text
            return true
        }

        override suspend fun screen(key: SessionKey): TerminalScreen {
            screenCalls += 1
            screenGate?.await()
            return TerminalScreen(text = screenText)
        }

        override suspend fun keys(key: SessionKey, keys: List<String>, text: String) {
            if (key.isPaneAddress) throw UnsupportedOperationException("pane address rejects /keys")
            keysCalls += Triple(key, keys, text)
        }
    }

    private companion object {
        fun onlineMachine(id: String = "mac-1", engineHosts: List<String>? = listOf("herdr")) = Machine(
            id = id,
            name = "Mac Studio",
            online = true,
            engineHosts = engineHosts,
        )

        fun defaultResponse(
            abilities: PaneAbilities = PaneAbilities(
                rename = true,
                closePane = true,
                split = true,
                closeTab = true,
                git = true,
                runHere = true,
                homeSpace = true,
            ),
        ) = PanesResponse(
            hosts = listOf(
                PaneHost(
                    kind = "herdr",
                    stream = true,
                    control = true,
                    newTab = true,
                    abilities = abilities,
                    workspaces = listOf(
                        PaneSpace(id = "ws-home", label = "Home", cwd = "~", role = PaneSpaceRole.WIRE_HOME),
                        PaneSpace(id = "ws-1", label = "persona", cwd = "/Users/alex/Projects/persona", branch = "main"),
                    ),
                    tabs = listOf(
                        PaneTab(id = "t-1", workspaceId = "ws-1", label = "build", number = 1),
                    ),
                    panes = listOf(
                        PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh", foreground = "zsh"),
                        PaneItem(pane = "w1:p2", terminal = "pane:w1:p2", tabId = "t-1", workspaceId = "ws-1", title = "Claude", agent = "claude", sessionId = "s-agent-1"),
                    ),
                ),
            ),
        )
    }

    private fun newLiveController(
        scope: CoroutineScope,
        machines: List<Machine> = listOf(onlineMachine()),
        panesApi: TerminalPanes = FakeTerminalPanes(),
        features: Set<String> = setOf(HttpTerminalPanes.TERMINAL_PANES, PANE_HOME_SPACE_FEATURE, PANE_CWD_FEATURE),
        canWrite: Boolean = true,
    ): SpatialAppController {
        val controller = SpatialAppController(scope)
        controller.terminalPanesOverrideForTest = panesApi
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubId = "hub-1",
                    hubAddress = "https://hub.example.test",
                    connectionState = ConnectionState.Online,
                ),
                activeWebDestination = HubWebDestination.Machines,
                machines = machines,
                hubFeatures = features,
                terminalPanes = SpatialTerminalPanesState(
                    available = HttpTerminalPanes.TERMINAL_PANES in features,
                    homeSpaceAvailable = PANE_HOME_SPACE_FEATURE in features,
                    openInFolderAvailable = PANE_CWD_FEATURE in features,
                    newSpaceAvailable = HttpTerminalPanes.offersNewSpace(features),
                    canWrite = canWrite,
                ),
            ),
        )
        return controller
    }

    @Test
    fun machineAndHomeShellEligibilityHonorFeaturesOnlineAndHostAbilities() {
        val online = onlineMachine("mac-1")
        val offline = Machine(id = "mac-2", name = "Offline", online = false)
        val noHosts = onlineMachine("mac-3", engineHosts = emptyList())
        val baseState = SpatialTerminalPanesState(available = true, homeSpaceAvailable = true, canWrite = true)

        assertTrue(SpatialTerminalPanesModel.canBrowseMachine(online, baseState))
        assertFalse(SpatialTerminalPanesModel.canBrowseMachine(offline, baseState))
        assertFalse(SpatialTerminalPanesModel.canBrowseMachine(noHosts, baseState))
        assertFalse(SpatialTerminalPanesModel.canBrowseMachine(online, baseState.copy(available = false)))

        // Missing inventory or empty hosts NEVER authorize Home Shell.
        assertFalse(SpatialTerminalPanesModel.canOpenHomeShell(online, baseState))
        val emptyHostsLoaded = baseState.copy(panesByMachine = mapOf("mac-1" to PanesResponse(hosts = emptyList())))
        assertFalse(SpatialTerminalPanesModel.canOpenHomeShell(online, emptyHostsLoaded))

        // Only a loaded host advertising `abilities.home_space = true` authorizes Home Shell.
        val homeLoaded = baseState.copy(panesByMachine = mapOf("mac-1" to defaultResponse()))
        assertTrue(SpatialTerminalPanesModel.canOpenHomeShell(online, homeLoaded))
        assertFalse(SpatialTerminalPanesModel.canOpenHomeShell(online, homeLoaded.copy(canWrite = false)))
        assertFalse(SpatialTerminalPanesModel.canOpenHomeShell(online, homeLoaded.copy(homeSpaceAvailable = false)))

        val noHomeLoaded = baseState.copy(
            panesByMachine = mapOf("mac-1" to defaultResponse(abilities = PaneAbilities(homeSpace = false))),
        )
        assertFalse(SpatialTerminalPanesModel.canOpenHomeShell(online, noHomeLoaded))
    }

    @Test
    fun openPaneRoutesAgentPanesToAgentInspectorPreservingMachinesReturnAndPlainShellsToStandalonePane() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = newLiveController(CoroutineScope(dispatcher))

        val agentPane = PaneItem(pane = "w1:p2", terminal = "pane:w1:p2", sessionId = "s-agent-1", title = "Claude")
        controller.openTerminalPaneItem("mac-1", agentPane, "herdr")
        assertEquals(
            SubwindowMode.AgentInspector(
                sessionKey = SessionKey("mac-1", "s-agent-1"),
                tab = SubwindowTab.Terminal,
                returnWebDestination = HubWebDestination.Machines,
            ),
            controller.state.value.subwindowMode,
        )

        // Pressing Back from an Agent pane opened from Machines returns straight to Machines workbench!
        controller.closeSubwindow()
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertEquals(HubWebDestination.Machines, controller.state.value.activeWebDestination)

        val shellPane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        controller.openTerminalPaneItem("mac-1", shellPane, "herdr")
        val mode = controller.state.value.subwindowMode as? SubwindowMode.TerminalPane
        assertNotNull(mode)
        assertEquals(TerminalAddress.key("mac-1", "pane:w1:p1"), mode!!.paneKey)
        assertTrue(mode.paneKey.isPaneAddress)
        assertEquals("zsh", mode.title)
        assertFalse(mode.isHomeSpace)
    }

    @Test
    fun homeShellOpensLocalizedStandaloneTerminalAndMapsNodeOutdatedTypedError() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeTerminalPanes()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)

        // Before inventory loads, Home Shell does not bypass host capability checks.
        controller.openMachineHomeShell("mac-1")
        advanceUntilIdle()
        assertTrue(api.homeCalls.isEmpty())

        // After inventory loads with `homeSpace = true`, Home Shell opens with localized isHomeSpace = true & empty title.
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()
        controller.openMachineHomeShell("mac-1")
        advanceUntilIdle()
        assertEquals(1, api.homeCalls.size)
        assertEquals(SpatialTerminalPanesModel.FEEDBACK_HOME_SHELL_OPENED, controller.state.value.terminalPanes.feedbackFor("mac-1")?.code)
        val opened = controller.state.value.subwindowMode as? SubwindowMode.TerminalPane
        assertNotNull(opened)
        assertEquals(TerminalAddress.key("mac-1", "pane:w0:p9"), opened!!.paneKey)
        assertTrue("Home Shell must use localized isHomeSpace flag rather than hardcoded English title", opened.isHomeSpace)
        assertEquals("", opened.title)

        // 409 node_outdated maps to typed ERROR_HOME_NODE_OUTDATED.
        api.homeShellFailure = HubFailure(HubError.Server, status = 409, code = HomeShellFailureKind.CODE_NODE_OUTDATED)
        controller.openMachineHomeShell("mac-1")
        advanceUntilIdle()
        assertEquals(SpatialTerminalPanesModel.ERROR_HOME_NODE_OUTDATED, controller.state.value.terminalPanes.errorFor("mac-1"))
    }

    @Test
    fun splitRenameClosePaneAndCloseTabHonorHostAbilitiesAndCloseInspectedPane() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeTerminalPanes()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)

        // Hydrate panes + reported HostAbilities first.
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()
        assertNotNull(controller.state.value.terminalPanes.responseFor("mac-1"))

        // Split pane opens the newly split standalone pane.
        controller.splitTerminalPane("mac-1", "w1:p1", PaneSplitDirection.Right, "herdr")
        advanceUntilIdle()
        assertEquals(listOf(Triple("mac-1", "w1:p1", PaneSplitDirection.Right)), api.splitCalls)
        assertEquals(
            TerminalAddress.key("mac-1", "pane:w1:p6"),
            (controller.state.value.subwindowMode as? SubwindowMode.TerminalPane)?.paneKey,
        )

        // Blank or >80 char tab label is rejected client-side without hitting API.
        controller.renameTerminalTab("mac-1", "t-1", "   ", "herdr")
        assertTrue(api.renameCalls.isEmpty())
        assertEquals(SpatialTerminalPanesModel.ERROR_INVALID_TAB_LABEL, controller.state.value.terminalPanes.errorFor("mac-1"))

        // Valid label normalizes whitespace and dispatches.
        controller.renameTerminalTab("mac-1", "t-1", "  Build   Logs  ", "herdr")
        advanceUntilIdle()
        assertEquals(listOf(Triple("mac-1", "t-1", "Build Logs")), api.renameCalls)

        // Closing the currently inspected standalone pane closes the subwindow automatically!
        controller.closeTerminalPane("mac-1", "w1:p6", "pane:w1:p6", "herdr")
        advanceUntilIdle()
        assertEquals(listOf("mac-1" to "w1:p6"), api.closeCalls)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)

        // Closing a tab also closes standalone inspector when inspecting a pane in that tab.
        controller.openTerminalPaneItem(
            "mac-1",
            PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh"),
            "herdr",
        )
        controller.closeTerminalTab("mac-1", "t-1", "herdr", paneTerminals = listOf("pane:w1:p1"))
        advanceUntilIdle()
        assertEquals(listOf("mac-1" to "t-1"), api.closeTabCalls)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
    }

    @Test
    fun closeFinishedTwoStepPreviewThenConfirmClosesOnlyConfirmedPaneIds() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeTerminalPanes()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)

        // Step 1: Preview populates finishedPreviewByMachine without closing anything.
        controller.previewCloseFinishedPanes("mac-1")
        advanceUntilIdle()
        assertEquals(1, api.closeFinishedCalls.size)
        assertTrue(api.closeFinishedCalls.single().second)
        assertEquals(listOf("w1:p2"), controller.state.value.terminalPanes.finishedPreviewFor("mac-1")?.closed?.map { it.pane })

        // Step 2: Confirm sends exact confirmed pane IDs with preview=false.
        controller.confirmCloseFinishedPanes("mac-1", listOf("w1:p2"))
        advanceUntilIdle()
        assertEquals(2, api.closeFinishedCalls.size)
        assertFalse(api.closeFinishedCalls.last().second)
        assertEquals(listOf("w1:p2"), api.closeFinishedCalls.last().third)
        assertNull(controller.state.value.terminalPanes.finishedPreviewFor("mac-1"))
        assertEquals(SpatialTerminalPanesModel.FEEDBACK_FINISHED_CLOSED, controller.state.value.terminalPanes.feedbackFor("mac-1")?.code)
    }

    @Test
    fun readOnlyDeviceAndRestrictedHostAbilitiesBlockAllMutations() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val restrictedApi = FakeTerminalPanes(
            writable = true,
            response = defaultResponse(abilities = PaneAbilities(rename = false, closePane = false, split = false, closeTab = false, homeSpace = false)),
        )
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = restrictedApi)
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()

        controller.splitTerminalPane("mac-1", "w1:p1", PaneSplitDirection.Down, "herdr")
        controller.renameTerminalTab("mac-1", "t-1", "New Name", "herdr")
        controller.closeTerminalPane("mac-1", "w1:p1", "pane:w1:p1", "herdr")
        controller.closeTerminalTab("mac-1", "t-1", "herdr")
        controller.openMachineHomeShell("mac-1")
        advanceUntilIdle()

        assertTrue(restrictedApi.splitCalls.isEmpty())
        assertTrue(restrictedApi.renameCalls.isEmpty())
        assertTrue(restrictedApi.closeCalls.isEmpty())
        assertTrue(restrictedApi.closeTabCalls.isEmpty())
        assertTrue(restrictedApi.homeCalls.isEmpty())
    }

    @Test
    fun staleRefreshSequenceCannotOverwriteNewerPanesResponse() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gate = CompletableDeferred<Unit>()
        val staleResp = PanesResponse(hosts = listOf(PaneHost(kind = "herdr", panes = listOf(PaneItem(pane = "stale-1", title = "Stale")))))
        val freshResp = PanesResponse(hosts = listOf(PaneHost(kind = "herdr", panes = listOf(PaneItem(pane = "fresh-2", title = "Fresh")))))
        val api = FakeTerminalPanes().apply {
            panesGate = gate
            panesResponses.addLast(staleResp)
            panesResponses.addLast(freshResp)
        }
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)

        controller.refreshMachineTerminalPanes("mac-1")
        runCurrent()

        // Second refresh cancels first and returns freshResp immediately!
        api.panesGate = null
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()
        gate.complete(Unit)
        advanceUntilIdle()

        val panes = controller.state.value.terminalPanes.responseFor("mac-1")?.hosts?.single()?.panes.orEmpty()
        assertEquals(listOf("fresh-2"), panes.map { it.pane })
    }

    @Test
    fun standalonePaneInputRequiresActiveControlAndNeverSilentlyDropsInput() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()

        // Screen read alone MUST NOT grant typing control before TerminalControlEvent("active").
        val beforeGrant = controller.state.value.terminalSnapshots[paneKey]
        assertNotNull(beforeGrant)
        assertFalse(beforeGrant!!.isLive)
        assertEquals(SpatialTerminalControlState.Starting, beforeGrant.controlState)
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "ls -la"))
        assertTrue(terminal.inputs.isEmpty())
        assertTrue(terminal.keysCalls.isEmpty())

        // Active control enables input through terminal_input (NEVER /keys).
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertTrue(controller.sendTerminalKeys(paneKey, listOf("enter"), "ls -la"))
        assertTrue("Standalone pane must NEVER call /keys", terminal.keysCalls.isEmpty())
        assertEquals(1, terminal.inputs.size)
        assertEquals(paneKey, terminal.inputs.single().first)
        assertEquals("ls -la\r", terminal.inputs.single().second)

        // Busy / taken / unsupported revoke input control immediately, and takeover requests takeover=true.
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "busy"))
        assertEquals(SpatialTerminalControlState.Busy, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "pwd"))
        assertEquals(1, terminal.inputs.size)
        assertTrue(controller.takeOverTerminal(paneKey))
        assertTrue(terminal.subscribedTakeovers.last().second)

        // When transport.input() returns false, sendTerminalKeys returns false and surfaces disconnected notice.
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        terminal.inputAccepts = false
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo hi"))
        assertFalse(controller.state.value.terminalSnapshots[paneKey]!!.isLive)
        assertNotNull(controller.state.value.bannerNotice)
    }

    @Test
    fun closeFinishedConfirmationRejectsUnpreviewedOrMismatchedPaneIds() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeTerminalPanes()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)

        // Without preview, confirm MUST NOT hit API.
        controller.confirmCloseFinishedPanes("mac-1", listOf("w1:p2"))
        advanceUntilIdle()
        assertTrue(api.closeFinishedCalls.isEmpty())

        // With preview for w1:p2, confirming a different pane ID is refused.
        controller.previewCloseFinishedPanes("mac-1")
        advanceUntilIdle()
        controller.confirmCloseFinishedPanes("mac-1", listOf("w1:p1"))
        advanceUntilIdle()
        assertEquals(1, api.closeFinishedCalls.size)

        // Demo mode also refuses unpreviewed confirm and never closes running Agent panes.
        val demoController = SpatialAppController(CoroutineScope(dispatcher))
        demoController.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                machines = listOf(onlineMachine("demo-mac-studio")),
                sessions = listOf(
                    persona.core.contracts.Session(
                        machineId = "demo-mac-studio",
                        sessionId = "demo-agent-1",
                        title = "Claude",
                        status = "working",
                    ),
                ),
                terminalPanes = SpatialTerminalPanesState(
                    available = true,
                    homeSpaceAvailable = true,
                    openInFolderAvailable = true,
                    newSpaceAvailable = true,
                    canWrite = true,
                ),
            ),
        )
        demoController.refreshMachineTerminalPanes("demo-mac-studio")
        val initialPanes = demoController.state.value.terminalPanes.responseFor("demo-mac-studio")!!.hosts.single().panes
        val runningAgentPane = initialPanes.first { !it.sessionId.isNullOrBlank() }
        demoController.confirmCloseFinishedPanes("demo-mac-studio", listOf(runningAgentPane.pane))
        val afterUnpreviewed = demoController.state.value.terminalPanes.responseFor("demo-mac-studio")!!.hosts.single().panes
        assertTrue(afterUnpreviewed.any { it.pane == runningAgentPane.pane })
    }

    @Test
    fun newTabSupportsWorkspaceLessHostAndHonorsHostNewTabCapability() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val workspaceLessHost = PanesResponse(
            hosts = listOf(
                PaneHost(
                    kind = "herdr",
                    newTab = true,
                    abilities = PaneAbilities(homeSpace = false),
                    workspaces = emptyList(),
                    tabs = emptyList(),
                    panes = emptyList(),
                ),
                PaneHost(
                    kind = "readonly-host",
                    newTab = false,
                    workspaces = listOf(PaneSpace(id = "ws-ro", label = "ro")),
                ),
            ),
        )
        val api = FakeTerminalPanes(response = workspaceLessHost)
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            panesApi = api,
            features = setOf(HttpTerminalPanes.TERMINAL_PANES, HttpTerminalPanes.NEW_SPACE),
        )
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()

        // Host with newTab = false is rejected.
        controller.openNewTerminalTab("mac-1", "ws-ro", hostKind = "readonly-host")
        advanceUntilIdle()
        assertTrue(api.newTabCalls.isEmpty())

        // Workspace-less host with newTab = true and pane_new_space passes cwd = "~".
        controller.openNewTerminalTab("mac-1", "", hostKind = "herdr")
        advanceUntilIdle()
        assertEquals(1, api.newTabCalls.size)
        assertEquals(listOf("mac-1", "", "herdr", "~"), api.newTabCalls.single())
    }

    @Test
    fun assistantNavigationClosesStandaloneTerminalAndUnsubscribes() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        assertTrue(paneKey in terminal.subscribed)

        // Opening an Assistant search hit closes the standalone terminal and dispatches terminal_unsubscribe!
        controller.openAssistantSearchResult(SessionKey("mac-1", "asst-2"), "Planning", updatedAt = null)
        advanceUntilIdle()
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertTrue("Expected terminal_unsubscribe for $paneKey", paneKey in terminal.unsubscribed)
    }

    @Test
    fun demoHomeShellReuseSelectsNewestEligiblePlainHomePane() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(CoroutineScope(dispatcher))
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                machines = listOf(onlineMachine("demo-mac-studio")),
                terminalPanes = SpatialTerminalPanesState(
                    available = true,
                    homeSpaceAvailable = true,
                    openInFolderAvailable = true,
                    newSpaceAvailable = true,
                    canWrite = true,
                ),
            ),
        )
        controller.refreshMachineTerminalPanes("demo-mac-studio")

        // Create a second Home shell tab (reuse = false).
        controller.openMachineHomeShell("demo-mac-studio", reuse = false)
        val secondOpened = (controller.state.value.subwindowMode as? SubwindowMode.TerminalPane)?.paneKey
        assertNotNull(secondOpened)
        assertTrue((controller.state.value.subwindowMode as SubwindowMode.TerminalPane).isHomeSpace)

        // Close and reopen Home shell with reuse = true -> must reuse the newest Home tab, matching live node behavior!
        controller.closeSubwindow()
        controller.openMachineHomeShell("demo-mac-studio", reuse = true)
        val reused = (controller.state.value.subwindowMode as? SubwindowMode.TerminalPane)?.paneKey
        assertEquals(secondOpened, reused)
    }

    @Test
    fun reconnectResetsActiveControlAndRoutineRefreshNeverReclaimsTakenControl() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()

        // Active grant on socket 1 allows typing.
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertTrue(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo 1"))

        // P1-1: Reconnect resets Active grant so input is blocked until socket 2 grants Active.
        controller.onTerminalSocketReconnectForTest()
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo lost"))
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        assertEquals(SpatialTerminalControlState.Starting, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo still-waiting"))

        // Socket 2 grants Active, then another device takes control ("taken").
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "taken"))
        assertEquals(SpatialTerminalControlState.TakenOver, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // P1-2: Routine session-list refresh MUST NOT resubscribe or request control!
        val subCountBefore = terminal.subscribedSizes.size
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = false))
        assertEquals(subCountBefore, terminal.subscribedSizes.size)

        // Even a reconnect after "taken" subscribes watch-only (size = null), NEVER stealing control!
        controller.onTerminalSocketReconnectForTest()
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        assertNull("Watch-only reconnect must pass size=null", terminal.subscribedSizes.last().second)
        assertEquals(SpatialTerminalControlState.TakenOver, controller.state.value.terminalSnapshots[paneKey]?.controlState)
    }

    @Test
    fun unsubscribeClearsSnapshotActiveStateAndDisconnectedNoticeUsesLocalizedResourceKey() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertTrue(controller.state.value.terminalSnapshots[paneKey]!!.isLive)

        // P2-9: Disconnected input emits canonical localized key mapped by coreOrHubErrorRes.
        terminal.inputAccepts = false
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "ls"))
        assertEquals(SpatialTerminalCoordinator.NOTICE_TERMINAL_INPUT_DISCONNECTED, controller.state.value.bannerNotice)
        assertEquals(
            R.string.spacepro_terminal_input_disconnected,
            coreOrHubErrorRes(SpatialTerminalCoordinator.NOTICE_TERMINAL_INPUT_DISCONNECTED),
        )

        // Re-grant Active, then close -> P2-3: snapshot immediately drops Active & isLive before reopen!
        terminal.inputAccepts = true
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        controller.closeSubwindow()
        val afterClose = controller.state.value.terminalSnapshots[paneKey]
        assertNotNull(afterClose)
        assertFalse(afterClose!!.isLive)
        assertEquals(SpatialTerminalControlState.Unknown, afterClose.controlState)
    }

    @Test
    fun unsupportedStreamActivatesScreenPollingFallbackAndStopsOnClose() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()
        assertEquals(1, terminal.screenCalls)

        // P2-4: Non-streaming host signals unsupported -> screen-polling refreshes updated screen text!
        terminal.screenText = "$ date\nFri Dec 18 17:00:00 CST 2026\n"
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "stream unsupported", unsupported = true))
        advanceTimeBy(1_100)
        runCurrent()
        assertTrue("Expected screen poll after unsupported stream", terminal.screenCalls >= 2)
        assertTrue(controller.state.value.terminalSnapshots[paneKey]!!.lines.any { it.contains("Fri Dec 18") })
        assertEquals(SpatialTerminalControlState.Unsupported, controller.state.value.terminalSnapshots[paneKey]!!.controlState)

        // Closing subwindow stops polling cleanly!
        controller.closeSubwindow()
        val callsAfterClose = terminal.screenCalls
        advanceTimeBy(2_500)
        runCurrent()
        assertEquals(callsAfterClose, terminal.screenCalls)
    }

    @Test
    fun delayedHomeShellCompletionDoesNotHijackAfterUserNavigatesToAssistant() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gate = CompletableDeferred<Unit>()
        val api = FakeTerminalPanes().apply { homeGate = gate }
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()

        // Start Home Shell from Machines, then navigate away to Assistant before it completes.
        controller.openMachineHomeShell("mac-1")
        runCurrent()
        controller.selectPrimaryDestination(PrimaryDestination.Assistant)
        assertNull(controller.state.value.activeWebDestination)

        // P2-5: Delayed response records feedback without hijacking Assistant with TerminalPane!
        gate.complete(Unit)
        advanceUntilIdle()
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertEquals(SpatialTerminalPanesModel.FEEDBACK_HOME_SHELL_OPENED, controller.state.value.terminalPanes.feedbackFor("mac-1")?.code)
    }

    @Test
    fun assistantSearchFromAgentPaneClosesAgentInspectorAndUnsubscribesTerminal() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val agentPane = PaneItem(pane = "w1:p2", terminal = "pane:w1:p2", sessionId = "s-agent-1", title = "Claude")
        val agentKey = SessionKey("mac-1", "s-agent-1")
        controller.openTerminalPaneItem("mac-1", agentPane, "herdr")
        advanceUntilIdle()
        assertTrue(agentKey in terminal.subscribed)

        // P2-6: Opening a remote Assistant search result closes AgentInspector & unsubscribes its terminal.
        controller.openAssistantSearchResult(SessionKey("mac-1", "asst-remote"), "Roadmap", updatedAt = null)
        advanceUntilIdle()
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertTrue(agentKey in terminal.unsubscribed)
        // Subsequent closeSubwindow() must NOT unexpectedly jump back to Machines.
        controller.closeSubwindow()
        assertNull(controller.state.value.activeWebDestination)
    }

    @Test
    fun groupHostSpacesAndTabsPreservesUnlistedWorkspacesAndTabsAndHomeSelectorMatchesNodeRule() {
        // P2-7: Pane w3:p1 referencing an unlisted workspace & pane w1:p9 referencing an unlisted tab MUST survive grouping.
        val host = PaneHost(
            kind = "herdr",
            workspaces = listOf(PaneSpace(id = "ws-1", label = "persona")),
            tabs = listOf(PaneTab(id = "t-1", workspaceId = "ws-1", label = "main", number = 1)),
            panes = listOf(
                PaneItem(pane = "w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh"),
                PaneItem(pane = "w1:p9", tabId = "t-unlisted", workspaceId = "ws-1", title = "orphan-tab-pane"),
                PaneItem(pane = "w3:p1", tabId = "t-3", workspaceId = "ws-unlisted", title = "orphan-ws-pane"),
            ),
        )
        val grouped = SpatialTerminalPanesModel.groupHostSpacesAndTabs(host)
        val allPaneIds = grouped.flatMap { s -> s.tabs.flatMap { t -> t.panes.map { it.pane } } }
        assertEquals(listOf("w1:p1", "w1:p9", "w3:p1"), allPaneIds)

        // P2-8: Splitting an older Home tab must NOT beat a higher-numbered plain Home tab; highest-numbered tab's FIRST pane wins.
        val homeHost = PaneHost(
            kind = "herdr",
            workspaces = listOf(PaneSpace(id = "ws-home", label = "Home", role = PaneSpaceRole.WIRE_HOME)),
            tabs = listOf(
                PaneTab(id = "tab-1", workspaceId = "ws-home", label = "shell-1", number = 1),
                PaneTab(id = "tab-2", workspaceId = "ws-home", label = "shell-2", number = 2),
                PaneTab(id = "tab-3", workspaceId = "ws-home", label = "agent-tab", number = 3),
            ),
            panes = listOf(
                PaneItem(pane = "w0:p1", tabId = "tab-1", workspaceId = "ws-home", title = "zsh"),
                PaneItem(pane = "w0:p2", tabId = "tab-2", workspaceId = "ws-home", title = "zsh-first-in-tab2"),
                PaneItem(pane = "w0:p3", tabId = "tab-2", workspaceId = "ws-home", title = "zsh-split-in-tab2"),
                PaneItem(pane = "w0:p4", tabId = "tab-3", workspaceId = "ws-home", title = "claude", agent = "claude", sessionId = "s-9"),
                // Appended LAST in older tab-1 (e.g. after splitting tab-1): must NOT beat tab-2!
                PaneItem(pane = "w0:p5", tabId = "tab-1", workspaceId = "ws-home", title = "zsh-split-in-tab1"),
            ),
        )
        val chosen = SpatialTerminalPanesModel.selectNewestPlainHomePane(homeHost, "ws-home")
        assertEquals("w0:p2", chosen?.pane)
    }

    @Test
    fun offlineSocketBlocksPaneInputAndLateUntrackedEventsAreDropped() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))

        // P1-1: If socket drops to Connecting before Hello arrives, sendTerminalKeys MUST reject input!
        terminal.connection.value = ConnectionState.Connecting
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo should-not-send"))
        assertTrue(terminal.inputs.isEmpty())
        assertEquals(SpatialTerminalCoordinator.NOTICE_TERMINAL_INPUT_DISCONNECTED, controller.state.value.bannerNotice)

        // Reconnect and close subwindow -> P2-4: late frame & late unsupported events MUST be ignored!
        terminal.connection.value = ConnectionState.Online
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        controller.closeSubwindow()
        assertFalse(controller.state.value.terminalSnapshots[paneKey]!!.isLive)
        val lateFrame = java.util.Base64.getEncoder().encodeToString("late-ghost-output\r\n".toByteArray())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, full = false, data = lateFrame))
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "unsupported", unsupported = true))
        assertFalse("Late frame after unsubscribe must not restore isLive", controller.state.value.terminalSnapshots[paneKey]!!.isLive)
        assertEquals(SpatialTerminalControlState.Unknown, controller.state.value.terminalSnapshots[paneKey]!!.controlState)

        // Reopening after dropped late unsupported event must still request control (size != null)!
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        assertNotNull("Reopen after dropped late unsupported event must request control", terminal.subscribedSizes.last().second)
    }

    @Test
    fun delayedHomeShellDoesNotDismissNeedsYouAndScreenPollingPreservesFull200LineOutput() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gate = CompletableDeferred<Unit>()
        val api = FakeTerminalPanes().apply { homeGate = gate }
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()

        // P2-5: Open NeedsYouReviewer while Home Shell is pending on Machines -> delayed reply must NOT dismiss reviewer!
        controller.openMachineHomeShell("mac-1")
        runCurrent()
        controller.reviewNextNeedsYou()
        assertTrue(controller.state.value.subwindowMode is SubwindowMode.NeedsYouReviewer)
        gate.complete(Unit)
        advanceUntilIdle()
        assertTrue(controller.state.value.subwindowMode is SubwindowMode.NeedsYouReviewer)

        // P2-8: Screen-polling preserves all 120 lines & 160-char wide lines without viewport clamping!
        val wideLine = "W".repeat(160)
        terminal.screenText = (1..120).joinToString("\n") { i -> if (i == 1) "FIRST:$wideLine" else "LINE-$i" } + "\n"
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "unsupported", unsupported = true))
        advanceTimeBy(1_100)
        runCurrent()
        val snap = controller.state.value.terminalSnapshots[paneKey]!!
        assertEquals(120, snap.lines.size)
        assertEquals("FIRST:$wideLine", snap.lines.first())
        assertEquals("LINE-120", snap.lines.last())
        controller.closeSubwindow()
    }

    @Test
    fun socketGenerationBindingHandlesGracePeriodSlowPingAndHydrationUpdating() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(1L)
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))

        // P2-2: Slow-ping Connecting on the SAME live socket (gen=1) must NOT break active input!
        terminal.connection.value = ConnectionState.Connecting
        assertTrue(
            "Same-socket slow-ping Connecting must preserve active grant",
            controller.sendTerminalKeys(paneKey, listOf("enter"), "echo slow-ping-ok"),
        )
        assertEquals(1, terminal.inputs.size)

        // P1-1: Socket drop during Online grace period (state still Online, currentHello == null) MUST reject input!
        terminal.connection.value = ConnectionState.Online
        activeSockGen = null
        assertFalse(
            "Socket drop during Online grace period must reject input without dropping user text",
            controller.sendTerminalKeys(paneKey, listOf("enter"), "echo grace-drop"),
        )
        assertEquals(1, terminal.inputs.size)
        assertEquals(SpatialTerminalCoordinator.NOTICE_TERMINAL_INPUT_DISCONNECTED, controller.state.value.bannerNotice)
        assertEquals(SpatialTerminalControlState.Unknown, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // R5 P1: Socket 2 connects (gen=2) & subscribes, while a delayed Socket 1 active arrives BEFORE Socket 2's
        // Hello crosses the FIFO events collector -> MUST be rejected!
        activeSockGen = 2L
        terminal.connection.value = ConnectionState.Updating
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(
            "Delayed Socket 1 active before Socket 2 Hello on events must be rejected",
            SpatialTerminalControlState.Starting,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo delayed-socket1"))

        // P2-3: Once Socket 2's Hello crosses events (gen=2), Socket 2's grant during Updating hydration MUST accept input!
        controller.simulateEventStreamHelloForTest(2L)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Stale async hello==null emission arriving AFTER Socket 2 already bound gen=2 must NOT wipe Socket 2's grant!
        controller.simulateSocketHelloDropForTest()
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertTrue(
            "Fresh Socket 2 grant during HTTP hydration (Updating) must accept input",
            controller.sendTerminalKeys(paneKey, listOf("enter"), "echo socket2-ok"),
        )
        assertEquals(2, terminal.inputs.size)
        controller.closeSubwindow()
    }

    @Test
    fun delayedGrantBeforeReopenSubscribeAndStaleTakeOverAreRejected() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")

        // Open, transition to Busy, then close.
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "busy"))
        assertEquals(SpatialTerminalControlState.Busy, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        controller.closeSubwindow()
        val subsBeforeStaleTakeOver = terminal.subscribed.size

        // R5 P2-4: Stale takeOverTerminal callback on a closed/untracked pane MUST be rejected!
        assertFalse("Takeover on untracked pane must fail", controller.takeOverTerminal(paneKey))
        assertEquals(subsBeforeStaleTakeOver, terminal.subscribed.size)

        // R5 P1 case 2: Reopen pane while HTTP /screen is still suspended (BEFORE new terminal_subscribe is sent).
        val gate = CompletableDeferred<Unit>()
        terminal.screenGate = gate
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()
        // Delayed Active from prior open arrives before new subscribe -> MUST NOT authorize input!
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertTrue(controller.state.value.terminalSnapshots[paneKey]?.controlState != SpatialTerminalControlState.Active)
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo premature"))

        // Also reject takeOverTerminal while Starting or Active!
        gate.complete(Unit)
        advanceUntilIdle()
        assertFalse("Takeover while Starting must fail", controller.takeOverTerminal(paneKey))
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertFalse("Takeover while Active must fail", controller.takeOverTerminal(paneKey))
        controller.closeSubwindow()
    }

    @Test
    fun staleHttpPreviewNeverOverwritesLiveFrameAndOnReadyPreservesSocket2Grant() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")

        // R5 P2-2a: Suspend initial HTTP /screen on Socket 1, then reconnect to Socket 2 and deliver a live VT frame.
        val screenGate = CompletableDeferred<Unit>()
        terminal.screenGate = screenGate
        terminal.screenText = "STALE-HTTP-PREVIEW\n"
        controller.simulateEventStreamHelloForTest(1L)
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()

        activeSockGen = 2L
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        controller.simulateEventStreamHelloForTest(2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        val subsAfterOnReady = terminal.subscribed.size
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        val liveFrame = java.util.Base64.getEncoder().encodeToString("LIVE-SOCKET-2-OUTPUT\r\n".toByteArray())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, full = true, cols = 80, rows = 24, data = liveFrame))
        val liveSnap = controller.state.value.terminalSnapshots[paneKey]
        assertTrue(
            "Expected LIVE-SOCKET-2-OUTPUT in lines=${liveSnap?.lines}, snap=$liveSnap",
            liveSnap?.lines?.any { "LIVE-SOCKET-2-OUTPUT" in it } == true,
        )

        // Now complete stale HTTP /screen -> MUST NOT overwrite live output, downgrade Active, or duplicate subscribe!
        screenGate.complete(Unit)
        advanceUntilIdle()
        val snapAfterStale = controller.state.value.terminalSnapshots[paneKey]!!
        assertTrue(snapAfterStale.lines.any { "LIVE-SOCKET-2-OUTPUT" in it })
        assertFalse(snapAfterStale.lines.any { "STALE-HTTP-PREVIEW" in it })
        assertEquals(SpatialTerminalControlState.Active, snapAfterStale.controlState)
        assertEquals(subsAfterOnReady, terminal.subscribed.size)

        // R5 P2-2b: Reverse ordering — onReady runs AFTER pane already subscribed & got Active on Socket 2!
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        assertEquals(
            "onReady for Socket 2 must preserve already-Active Socket 2 grant",
            SpatialTerminalControlState.Active,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )
        assertEquals("No duplicate subscribe on Socket 2", subsAfterOnReady, terminal.subscribed.size)
        controller.closeSubwindow()
    }

    @Test
    fun voicePromptDispatchClosesStandaloneTerminalAndBlocksDelayedSplit() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val splitGate = CompletableDeferred<Unit>()
        val api = FakeTerminalPanes().apply { this.splitGate = splitGate }
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)
        val asstSession = persona.core.contracts.Session(machineId = "mac-1", sessionId = "asst-1", title = "Assistant", status = "idle", assistant = true)
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
            sessions = listOf(asstSession),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                selectedAssistantSessionKey = asstSession.key,
                activeWebDestination = HubWebDestination.Machines,
            ),
        )
        controller.refreshMachineTerminalPanes("mac-1")
        advanceUntilIdle()

        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        assertTrue(paneKey in controller.activeTerminalSessionsSnapshot())

        // Start async split while viewing pane, then trigger voice prompt dispatch.
        controller.splitTerminalPane("mac-1", "w1:p1", PaneSplitDirection.Right, "herdr")
        runCurrent()
        assertTrue(controller.dispatchVoicePrompt("Summarize latest build logs"))

        // R5 P2-3: Voice dispatch closes standalone terminal, unsubscribes it, and invalidates pending split!
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertTrue(paneKey in terminal.unsubscribed)
        assertTrue(controller.activeTerminalSessionsSnapshot().isEmpty())

        splitGate.complete(Unit)
        advanceUntilIdle()
        assertEquals(
            "Delayed split after voice navigation must NOT hijack Assistant",
            SubwindowMode.None,
            controller.state.value.subwindowMode,
        )
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
    }

    @Test
    fun delayedHomeShellOnMachineADoesNotHijackNewerTerminalOpenedOnMachineB() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val gateA = CompletableDeferred<Unit>()
        val api = FakeTerminalPanes().apply { homeGate = gateA }
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher), panesApi = api)
        val macA = Machine(id = "mac-1", name = "Mac Studio A", online = true, engineHosts = listOf("herdr"))
        val macB = Machine(id = "mac-2", name = "Mac mini B", online = true, engineHosts = listOf("herdr"))
        controller.seedTestStateForTest(
            controller.state.value.copy(
                machines = listOf(macA, macB),
                activeWebDestination = HubWebDestination.Machines,
            ),
        )
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        controller.refreshMachineTerminalPanes("mac-1")
        controller.refreshMachineTerminalPanes("mac-2")
        advanceUntilIdle()

        // Launch Home Shell on mac-1 (in flight), then immediately open a pane on mac-2.
        controller.openMachineHomeShell("mac-1")
        runCurrent()
        val paneB = PaneItem(pane = "w9:p1", terminal = "pane:w9:p1", tabId = "t-b", workspaceId = "ws-b", title = "zsh-b")
        val keyB = TerminalAddress.key("mac-2", "pane:w9:p1")
        controller.openTerminalPaneItem("mac-2", paneB, "herdr")
        runCurrent()
        assertEquals(keyB, (controller.state.value.subwindowMode as? SubwindowMode.TerminalPane)?.paneKey)

        // P2-4: Delayed Home Shell completion on mac-1 MUST NOT replace mac-2's active terminal!
        gateA.complete(Unit)
        advanceUntilIdle()
        val finalMode = controller.state.value.subwindowMode as? SubwindowMode.TerminalPane
        assertNotNull(finalMode)
        assertEquals(keyB, finalMode?.paneKey)
        controller.closeSubwindow()
    }

    @Test
    fun sameSocketReopenBarrierBlocksDelayedGrantUnsolicitedFrameAndInitialPreviewSurvivingReconnect() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        val sentBarriers = mutableListOf<String>()
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.barrierPingOverrideForTest = { id -> sentBarriers += id; true }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(1L)

        // R6 P2-3: Reconnect reset MUST invalidate a newly opened pane awaiting its initial HTTP /screen
        // (before any subscribe/control entry existed in the three maps).
        val firstPreviewGate = CompletableDeferred<Unit>()
        terminal.screenGate = firstPreviewGate
        terminal.screenText = "STALE-FIRST-OPEN-HTTP\n"
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()
        activeSockGen = 2L
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        controller.simulateEventStreamHelloForTest(2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        // Complete the old Socket 1 HTTP /screen BEFORE any live frame arrives -> MUST be dropped!
        firstPreviewGate.complete(Unit)
        advanceUntilIdle()
        val afterStaleInitial = controller.state.value.terminalSnapshots[paneKey]
        assertTrue(
            "Initial HTTP preview from prior socket must not publish after reconnect reset",
            afterStaleInitial?.lines.orEmpty().none { "STALE-FIRST-OPEN-HTTP" in it },
        )

        // R6 P1 & P2-2: Close pane (emits unsubscribe + ping barrier), then reopen with /screen suspended.
        controller.closeSubwindow()
        assertEquals(1, sentBarriers.size)
        val barrierId = sentBarriers.single()
        val subsBeforeReopen = terminal.subscribed.size

        val reopenScreenGate = CompletableDeferred<Unit>()
        terminal.screenGate = reopenScreenGate
        terminal.screenText = "REOPEN-PREVIEW\n"
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()

        // R6 P2-2: Delayed frame arriving BEFORE reopen subscribes MUST be dropped & MUST NOT suppress subscribe!
        val delayedFrame = java.util.Base64.getEncoder().encodeToString("DELAYED-OLD-FRAME\r\n".toByteArray())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, full = true, cols = 80, rows = 24, data = delayedFrame))
        reopenScreenGate.complete(Unit)
        advanceUntilIdle()
        assertEquals("Reopened pane MUST complete its wire subscribe", subsBeforeReopen + 1, terminal.subscribed.size)

        // R6 P1: Delayed Active from previous subscription arrives AFTER new subscribe, BEFORE Pong(barrierId) -> MUST be rejected!
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(
            "Delayed prior-subscription Active before Pong barrier must stay Starting",
            SpatialTerminalControlState.Starting,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )
        assertFalse(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo stale-active"))

        // Once Pong(barrierId) arrives on FIFO events, the fresh subscription's Active grant IS accepted!
        controller.simulateEventStreamPongForTest(barrierId)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertTrue(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo fresh-active"))
        assertEquals(1, terminal.inputs.size)
        controller.closeSubwindow()
    }

    @Test
    fun barrierSocketGenLifetimeAndSingleBoundedStreamEndRecoveryWorkCleanly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        val sentBarriers = mutableListOf<String>()
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.barrierPingOverrideForTest = { id -> sentBarriers += id; true }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(1L)

        // Sub-case A (R7 P1-2): Dead Socket 1 barrier MUST be evicted on Socket 2 even if pane already subscribed on Socket 2!
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.closeSubwindow() // barrier #1 bound to Socket 1
        assertEquals(1, sentBarriers.size)
        activeSockGen = 2L
        controller.simulateEventStreamHelloForTest(2L)
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(
            "Dead Socket 1 barrier must NOT block fresh Socket 2 Active grant",
            SpatialTerminalControlState.Active,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )

        // Sub-case B (R7 P1-2): Delayed onReady(preserveSocketGen = 2L) MUST preserve Socket 2's active barrier!
        controller.closeSubwindow() // barrier #2 bound to Socket 2
        assertEquals(2, sentBarriers.size)
        val sock2Barrier = sentBarriers.last()
        val gate = CompletableDeferred<Unit>()
        terminal.screenGate = gate
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        runCurrent()
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(
            "Delayed onReady on Socket 2 must NOT erase Socket 2 barrier before Pong",
            SpatialTerminalControlState.Starting,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )
        gate.complete(Unit)
        advanceUntilIdle()
        controller.simulateEventStreamPongForTest(sock2Barrier)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Sub-case C (R7 P2-4): Delayed streamEnded from prior relay triggers 1 bounded recovery (unsubscribe + ping + resubscribe),
        // restoring Active after Pong; a 2nd consecutive streamEnded stops cleanly without infinite retry!
        val subsBeforeEnd = terminal.subscribed.size
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "prior relay ended"))
        assertEquals("Single recovery resubscribes once", subsBeforeEnd + 1, terminal.subscribed.size)
        assertEquals(3, sentBarriers.size)
        assertEquals(SpatialTerminalControlState.Starting, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        controller.simulateEventStreamPongForTest(sentBarriers.last())
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Second consecutive streamEnded (without any healthy live frame) stops permanently and reports error!
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "pane permanently closed"))
        assertEquals("No infinite retry on permanent stream end", subsBeforeEnd + 1, terminal.subscribed.size)
        assertEquals(SpatialTerminalControlState.Unknown, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertEquals("pane permanently closed", controller.state.value.bannerNotice)
        controller.closeSubwindow()
    }

    @Test
    fun round8PermanentStreamEndSuppressesRoutineRefreshAndStaleSocketActiveDowngradesOnRoutineSubscribe() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        val sentBarriers = mutableListOf<String>()
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.barrierPingOverrideForTest = { id -> sentBarriers += id; true }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(1L)

        // Open on Socket 1 and obtain Active.
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Sub-case A (R8 P2-3): Socket switches to gen=2 and a routine snapshot refresh runs BEFORE onReady reset!
        // Routine subscribe MUST downgrade Socket 1's stale Active to Starting (never leaving Socket 1 Active on Socket 2)
        // and preserve Socket 2's subscription so Socket 2's genuine Active enables typing cleanly.
        activeSockGen = 2L
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = false))
        assertEquals(
            "Routine subscribe on new Socket 2 must downgrade stale Socket 1 Active to Starting",
            SpatialTerminalControlState.Starting,
            controller.state.value.terminalSnapshots[paneKey]?.controlState,
        )
        assertFalse(
            "Stale Socket 1 grant must NOT allow sending keys on Socket 2",
            controller.sendTerminalKeys(paneKey, listOf("enter"), "echo stale-s1"),
        )
        // Now Socket 2 Hello + Active arrive -> input MUST succeed immediately!
        controller.simulateEventStreamHelloForTest(2L)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        assertTrue(controller.sendTerminalKeys(paneKey, listOf("enter"), "echo s2-ok"))
        assertEquals(1, terminal.inputs.size)

        // Sub-case B (R8 P2-2): Exhaust the single bounded streamEnded recovery on Socket 2.
        // Subsequent routine snapshot refreshes (isReconnect = false) MUST send ZERO extra subscribes!
        val subsBeforeStreamEnd = terminal.subscribed.size
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "relay 1 ended"))
        assertEquals(subsBeforeStreamEnd + 1, terminal.subscribed.size)
        controller.simulateEventStreamPongForTest(sentBarriers.last())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "pane permanently closed"))
        assertEquals(subsBeforeStreamEnd + 1, terminal.subscribed.size)
        assertEquals(SpatialTerminalControlState.Unknown, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Routine refresh on the same socket must NOT bypass the permanent stream-end suppression!
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = false))
        assertEquals(
            "Routine refresh after exhausted streamEnded recovery must NOT resubscribe on same socket",
            subsBeforeStreamEnd + 1,
            terminal.subscribed.size,
        )

        // Sub-case C (R8 P1): Closing emits unsubscribe + FIFO barrier atomically while holding hubStorageLock,
        // so immediate reopen is ALWAYS protected by the barrier and clears permanent stream-end suppression.
        val unsubsBeforeClose = terminal.unsubscribed.size
        val barriersBeforeClose = sentBarriers.size
        controller.closeSubwindow()
        assertEquals(unsubsBeforeClose + 1, terminal.unsubscribed.size)
        assertEquals(barriersBeforeClose + 1, sentBarriers.size)
        val closeBarrier = sentBarriers.last()
        val subsBeforeReopen = terminal.subscribed.size
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        assertEquals("Explicit reopen clears permanent suppression and subscribes once", subsBeforeReopen + 1, terminal.subscribed.size)
        // Delayed Active before closeBarrier Pong MUST stay Starting!
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Starting, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        controller.simulateEventStreamPongForTest(closeBarrier)
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)
        controller.closeSubwindow()
    }

    @Test
    fun round9SocketScopedRecoveryCancelledFallbackPollAndMidInputSocketSwapWorkCleanly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 1L
        val sentBarriers = mutableListOf<String>()
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.barrierPingOverrideForTest = { id -> sentBarriers += id; true }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(1L)

        // Sub-case A (R9 P2-1): Recovery budget is socket-generation-scoped.
        // Consume recovery on Socket 1, then switch to Socket 2 and subscribe BEFORE onReady(preserveSocketGen = 2L).
        // Socket 2 MUST STILL have its own fresh single recovery budget!
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "socket-1 transient end"))
        controller.simulateEventStreamPongForTest(sentBarriers.last())

        activeSockGen = 2L
        controller.simulateEventStreamHelloForTest(2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = false))
        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        val subsBeforeSocket2End = terminal.subscribed.size
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "socket-2 transient end"))
        assertEquals(
            "Socket 2 MUST get its own bounded recovery even if Socket 1 already used recovery",
            subsBeforeSocket2End + 1,
            terminal.subscribed.size,
        )
        controller.simulateEventStreamPongForTest(sentBarriers.last())
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "active"))
        assertEquals(SpatialTerminalControlState.Active, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Sub-case B (R9 P2-3): Concurrent socket swap during terminal.input() MUST fail closed (return false)
        // so the command field preserves user text instead of clearing on an ungranted replacement socket!
        terminal.onInputSideEffect = { activeSockGen = 3L }
        assertFalse(
            "Concurrent socket swap during terminal.input must fail closed",
            controller.sendTerminalKeys(paneKey, listOf("enter"), "echo swap-race"),
        )
        terminal.onInputSideEffect = null
        assertEquals(SpatialTerminalCoordinator.NOTICE_TERMINAL_INPUT_DISCONNECTED, controller.state.value.bannerNotice)
        assertEquals(SpatialTerminalControlState.Unknown, controller.state.value.terminalSnapshots[paneKey]?.controlState)

        // Sub-case C (R9 P2-2): Suspended unsupported fallback /screen poll completing AFTER newer live VT output
        // MUST NOT overwrite the newer live output!
        controller.simulateEventStreamHelloForTest(3L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = true))
        val pollGate = CompletableDeferred<Unit>()
        terminal.screenGate = pollGate
        terminal.screenText = "STALE-UNSUPPORTED-POLL\n"
        controller.applyTerminalControlEvent(TerminalControlEvent("mac-1", paneKey.sessionId, "unsupported"))
        // Advance past UNSUPPORTED_SCREEN_POLL_MS (1000ms) so fallback poll enters screen() and suspends on pollGate.
        testScheduler.advanceTimeBy(1_100L)
        runCurrent()

        // Now deliver a fresh live VT frame (cancelling the fallback poll + bumping previewSeq).
        val liveFrame = java.util.Base64.getEncoder().encodeToString("FRESH-LIVE-FRAME\r\n".toByteArray())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, full = true, cols = 80, rows = 24, data = liveFrame))
        assertTrue(controller.state.value.terminalSnapshots[paneKey]?.lines.orEmpty().any { "FRESH-LIVE-FRAME" in it })

        // Complete the stale fallback poll -> MUST NOT overwrite FRESH-LIVE-FRAME!
        pollGate.complete(Unit)
        advanceUntilIdle()
        val snap = controller.state.value.terminalSnapshots[paneKey]!!
        assertTrue("Fresh live frame must remain visible", snap.lines.any { "FRESH-LIVE-FRAME" in it })
        assertFalse("Cancelled fallback poll must NOT overwrite live output", snap.lines.any { "STALE-UNSUPPORTED-POLL" in it })
        assertTrue("Snapshot remains marked live after stale fallback poll returns", snap.isLive)
        controller.closeSubwindow()
    }

    @Test
    fun round10DelayedOnReadyPreservesPermanentSuppressionAndPreviewBumpKeepsUnsupportedPollAlive() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val terminal = RecordingTerminalTransport()
        val controller = newLiveController(CoroutineScope(dispatcher))
        var activeSockGen: Long? = 2L
        val sentBarriers = mutableListOf<String>()
        controller.hasLiveConnectionOverrideForTest = { true }
        controller.socketGenOverrideForTest = { activeSockGen }
        controller.barrierPingOverrideForTest = { id -> sentBarriers += id; true }
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "test-scope"),
            transport = object : persona.core.contracts.api.MessageTransport {
                override val readyToSend = MutableStateFlow(true)
                override val supportsClientOps = true
                override suspend fun send(request: persona.core.contracts.api.MessageRequest) =
                    persona.core.contracts.api.MessageTransportResult.Accepted
            },
            composer = null,
            terminalTransport = terminal,
        )
        val pane = PaneItem(pane = "w1:p1", terminal = "pane:w1:p1", tabId = "t-1", workspaceId = "ws-1", title = "zsh")
        val paneKey = TerminalAddress.key("mac-1", "pane:w1:p1")
        controller.simulateEventStreamHelloForTest(2L)

        // Sub-case A (R10 P2-1): Exhaust recovery on Socket 2, then run delayed onReady(preserveSocketGen = 2L).
        // Permanent suppression for Socket 2 MUST survive delayed onReady (zero extra subscribes on routine refresh!).
        controller.openTerminalPaneItem("mac-1", pane, "herdr")
        advanceUntilIdle()
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "end 1"))
        controller.simulateEventStreamPongForTest(sentBarriers.last())
        controller.applyTerminalEvent(TerminalEvent("mac-1", paneKey.sessionId, error = "permanent end"))
        val subsAfterPermanent = terminal.subscribed.size

        controller.onTerminalSocketReconnectForTest(preserveSocketGen = 2L)
        assertTrue(controller.resubscribeTerminalForTest(paneKey, isReconnect = false))
        assertEquals(
            "Delayed onReady on same Socket 2 MUST preserve permanent suppression",
            subsAfterPermanent,
            terminal.subscribed.size,
        )
        controller.closeSubwindow()

        // Sub-case B (R10 P2-2): Attaching a detached window while an Unsupported /screen poll is in flight
        // discards the stale in-flight read cleanly AND keeps the Unsupported fallback poller running!
        val agentKey = SessionKey("mac-1", "agent-1")
        controller.openAgentInSubwindow(agentKey, SubwindowTab.Terminal)
        runCurrent()
        controller.applyTerminalEvent(TerminalEvent("mac-1", agentKey.sessionId, error = "unsupported", unsupported = true))
        val pollGate = CompletableDeferred<Unit>()
        terminal.screenGate = pollGate
        terminal.screenText = "STALE-BEFORE-ATTACH\n"
        testScheduler.advanceTimeBy(1_100L)
        runCurrent()

        // Second preview bumps previewSeq (simulating attachDetachedAgentWindow); release stale gate and verify polling continues!
        terminal.screenGate = null
        terminal.screenText = "ATTACH-PREVIEW\n"
        controller.attachDetachedAgentWindow(agentKey)
        runCurrent()
        pollGate.complete(Unit)
        runCurrent()
        assertFalse(
            "Stale in-flight poll read must not overwrite newer attach preview",
            controller.state.value.terminalSnapshots[agentKey]?.lines.orEmpty().any { "STALE-BEFORE-ATTACH" in it },
        )

        val screensBeforeNextTicks = terminal.screenCalls
        terminal.screenText = "FRESH-POLL-TICK\n"
        testScheduler.advanceTimeBy(2_500L)
        runCurrent()
        assertTrue(
            "Unsupported fallback poller MUST stay alive after previewSeq bump (before=$screensBeforeNextTicks, after=${terminal.screenCalls})",
            terminal.screenCalls > screensBeforeNextTicks,
        )
        assertTrue(
            "Subsequent fallback poll tick MUST publish FRESH-POLL-TICK",
            controller.state.value.terminalSnapshots[agentKey]?.lines.orEmpty().any { "FRESH-POLL-TICK" in it },
        )
        controller.detachAgentWindow(agentKey)
        controller.closeSubwindow()
    }
}
