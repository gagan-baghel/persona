package persona.spacepro

import androidx.compose.ui.semantics.SemanticsConfiguration
import androidx.compose.ui.semantics.SemanticsProperties
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.spacepro.remote.ScreenKeysyms
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialKeyboardShortcuts
import persona.spacepro.state.SpatialShortcutAction
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SpatialWorkspacePrefs
import persona.spacepro.state.SpatialWorkspaceSnapshot
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.ui.QuickSwitchEntry
import persona.spacepro.ui.QuickSwitchTarget
import persona.spacepro.ui.RemoteScreenZoom
import persona.spacepro.ui.SpatialQuickSwitcherModel
import persona.spacepro.ui.quickSwitchResult
import kotlin.random.Random

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave2BShortcutsAndWorkspaceTest {

    // -------------------------------------------------------------------------
    // 1. Hardware Keyboard Shortcut Non-Hijacking & Terminal Safety Invariants
    // -------------------------------------------------------------------------

    @Test
    fun keyboardShortcutsResolveCanonicalChordsAndNeverHijackEditingOrTerminalCtrl() {
        // Core navigation chords (Meta or Ctrl when not in terminal)
        assertEquals(
            SpatialShortcutAction.ToggleQuickSwitcher,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_K, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.ToggleQuickSwitcher,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_K, metaPressed = false, ctrlPressed = true, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.OpenAssistant,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_1, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.OpenAgents,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_2, metaPressed = false, ctrlPressed = true, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.OpenSettings,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_COMMA, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.ToggleSidebar,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_B, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.NewAssistantChat,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_N, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false),
        )
        assertEquals(
            SpatialShortcutAction.ToggleDictation,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_D, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = true),
        )

        // Escape dismisses only when a modal/layer is active
        assertNull(
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_ESCAPE, false, false, false, false, canDismissLayer = false),
        )
        assertEquals(
            SpatialShortcutAction.DismissTopLayer,
            SpatialKeyboardShortcuts.resolve(SpatialKeyboardShortcuts.KEYCODE_ESCAPE, false, false, false, false, canDismissLayer = true),
        )

        // Terminal invariant: Ctrl+B (tmux), Ctrl+K, Ctrl+N, Ctrl+1 NEVER get intercepted when terminal is focused!
        listOf(
            SpatialKeyboardShortcuts.KEYCODE_B,
            SpatialKeyboardShortcuts.KEYCODE_K,
            SpatialKeyboardShortcuts.KEYCODE_N,
            SpatialKeyboardShortcuts.KEYCODE_1,
            SpatialKeyboardShortcuts.KEYCODE_2,
        ).forEach { code ->
            assertNull(
                "Ctrl+$code must pass through to live terminal",
                SpatialKeyboardShortcuts.resolve(code, metaPressed = false, ctrlPressed = true, altPressed = false, shiftPressed = false, terminalActive = true),
            )
            assertNotNull(
                "Cmd/Meta+$code still works when terminal is focused",
                SpatialKeyboardShortcuts.resolve(code, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false, terminalActive = true),
            )
        }

        // Standard editing chords (C=31, V=50, X=52, A=29, Z=54) and all unmodified printable keys must NEVER be hijacked
        val editingKeys = listOf(29, 31, 50, 52, 54)
        for (code in editingKeys) {
            assertNull(SpatialKeyboardShortcuts.resolve(code, metaPressed = true, ctrlPressed = false, altPressed = false, shiftPressed = false))
            assertNull(SpatialKeyboardShortcuts.resolve(code, metaPressed = false, ctrlPressed = true, altPressed = false, shiftPressed = false))
        }
        for (code in 0..200) {
            if (code == SpatialKeyboardShortcuts.KEYCODE_ESCAPE) continue
            assertNull(
                "Unmodified key $code must never trigger a global shortcut",
                SpatialKeyboardShortcuts.resolve(code, metaPressed = false, ctrlPressed = false, altPressed = false, shiftPressed = false, canDismissLayer = true),
            )
        }
    }

    // -------------------------------------------------------------------------
    // 2. Spatial Workspace Snapshot Persistence & Corruption Resilience
    // -------------------------------------------------------------------------

    @Test
    fun workspaceSnapshotRoundTripsAndRejectsCorruptedOrStaleTargets() {
        val original = SpatialWorkspaceSnapshot(
            detachedAgentKey = SessionKey("m-studio", "sess-42"),
            remoteScreenMachineId = "m-studio",
            overviewOpen = true,
        )
        val encoded = SpatialWorkspacePrefs.encode(original)
        assertEquals(original, SpatialWorkspacePrefs.decode(encoded))

        // Corrupted / empty / wrong-type JSON must never throw and must return null
        listOf(
            null,
            "",
            "   ",
            "not-json",
            "[]",
            "{}",
            """{"overview_open":false}""",
            """{"agent_machine_id":123,"agent_session_id":{}}""",
            """{"agent_machine_id":"m1"}""",
        ).forEach { raw ->
            assertNull("Expected null for '$raw'", SpatialWorkspacePrefs.decode(raw))
        }

        // resolveAvailable filters out missing sessions and offline machines
        val liveState = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h1", ConnectionState.Online),
            machines = listOf(
                Machine(id = "m-studio", name = "Mac Studio", online = false),
                Machine(id = "m-mbp", name = "MacBook", online = true),
            ),
            sessions = listOf(
                Session(machineId = "m-mbp", sessionId = "sess-other", assistant = false),
            ),
        )
        val resolved = SpatialWorkspacePrefs.resolveAvailable(original, liveState)
        assertNotNull(resolved)
        assertNull("Missing session must be filtered out", resolved!!.detachedAgentKey)
        assertNull("Offline machine must be filtered out", resolved.remoteScreenMachineId)
        assertTrue("Overview flag stays available", resolved.overviewOpen)

        assertNull(
            "Unpaired mode must never surface restorable workspace",
            SpatialWorkspacePrefs.resolveAvailable(original, SpatialUiState(workspaceMode = WorkspaceMode.Unpaired)),
        )
    }

    // -------------------------------------------------------------------------
    // 3. Quick Switcher Fuzzy Ranking & Controller Back-Layer Stack
    // -------------------------------------------------------------------------

    @Test
    fun quickSwitcherBuildsRankedEntriesAndFuzzyMatchesDeterministically() {
        val studio = Machine(id = "m1", name = "Mac Studio", online = true, os = "darwin")
        val state = SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example.com", "h1", ConnectionState.Online),
            machines = listOf(studio),
            sessions = listOf(
                Session(machineId = "m1", sessionId = "asst-main", title = "Main", assistant = true),
                Session(machineId = "m1", sessionId = "ag-1", title = "Fix Spatial Layout", status = "blocked", state = "needs_you", pendingInteractions = 1),
                Session(machineId = "m1", sessionId = "ag-2", title = "Build Release APK", status = "working", state = "working"),
            ),
            mainAssistantSessionId = "asst-main",
        )
        val saved = SpatialWorkspaceSnapshot(detachedAgentKey = SessionKey("m1", "ag-1"), remoteScreenMachineId = "m1")
        val entries = SpatialQuickSwitcherModel.buildEntries(state, savedWorkspace = saved)

        // Restore Workspace appears first, then NeedsYou agent, then Working agent, then Main chat
        assertTrue(entries.first().target is QuickSwitchTarget.RestoreWorkspace)
        assertEquals("agent:m1/ag-1", entries[1].id)
        assertEquals("agent:m1/ag-2", entries[2].id)

        // Exact prefix match beats subsequence match
        val layoutMatches = SpatialQuickSwitcherModel.filterEntries(entries, "fix spatial")
        assertEquals("agent:m1/ag-1", layoutMatches.first().id)

        // Subsequence match ("fsl" -> "Fix Spatial Layout")
        val fuzzyMatches = SpatialQuickSwitcherModel.filterEntries(entries, "fsl")
        assertTrue(fuzzyMatches.any { it.id == "agent:m1/ag-1" })

        // Workbench lookup works
        val wbMatches = SpatialQuickSwitcherModel.filterEntries(entries, "inbox")
        assertTrue(wbMatches.any { it.target == QuickSwitchTarget.Workbench(HubWebDestination.Inbox) })
    }

    @Test
    fun quickSwitchSelectionFollowsTheHighlightAndKeepsOneCompleteLabelPerResult() {
        val inbox = QuickSwitchEntry("inbox", "Inbox", "Unread", QuickSwitchTarget.Workbench(HubWebDestination.Inbox), badgeCount = 3)
        val todos = QuickSwitchEntry("todos", "To-dos", "", QuickSwitchTarget.Workbench(HubWebDestination.Todos))
        val entries = listOf(inbox, todos)
        fun semantics(highlight: Int) = entries.mapIndexed { index, entry ->
            SemanticsConfiguration().apply { quickSwitchResult(entry, "Workspace", index == highlight) }
        }

        val initial = semantics(0)
        assertEquals(listOf(true, false), initial.map { it[SemanticsProperties.Selected] })
        assertEquals(listOf("Inbox Unread 3 Workspace"), initial[0][SemanticsProperties.ContentDescription])
        assertEquals(listOf("To-dos Workspace"), initial[1][SemanticsProperties.ContentDescription])
        val next = semantics(SpatialQuickSwitcherModel.stepHighlight(0, 1, entries.size))
        assertEquals(listOf(false, true), next.map { it[SemanticsProperties.Selected] })
    }

    @Test
    fun controllerQuickSwitcherDismissesBeforeSubwindowAndFocusComputerAgentsFiltersCleanly() = runTest {
        val noopMsg = object : MessageTransport {
            override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
            override val supportsClientOps: Boolean = false
            override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
        }
        val controller = SpatialAppController(scope = backgroundScope)

        // Unpaired mode must refuse to open Quick Switcher
        controller.openQuickSwitcher()
        assertFalse("Unpaired state must not open Quick Switcher", controller.state.value.quickSwitcherOpen)

        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noopMsg,
            composer = null,
            workspaceMode = WorkspaceMode.Demo,
            sessions = listOf(Session(machineId = "m-studio", sessionId = "ag-1", title = "Agent 1", assistant = false)),
        )
        controller.openHubWebDestination(HubWebDestination.Inbox)
        controller.openSettings()
        controller.toggleQuickSwitcher()
        assertTrue(controller.state.value.quickSwitcherOpen)
        assertTrue(controller.handleBackNavigation())
        assertFalse("First Back closes Quick Switcher", controller.state.value.quickSwitcherOpen)
        assertTrue("Settings stays open until next Back", controller.state.value.settingsOpen)
        assertTrue(controller.handleBackNavigation())
        assertFalse(controller.state.value.settingsOpen)
        assertFalse("No remaining modal layer returns false", controller.handleBackNavigation())

        controller.openAgentInSubwindow(SessionKey("m-studio", "ag-1"), SubwindowTab.Chat)
        assertTrue(controller.state.value.subwindowMode is SubwindowMode.AgentInspector)
        controller.openQuickSwitcher()
        controller.focusComputerAgents("   ")
        assertTrue("Blank machineId is ignored", controller.state.value.quickSwitcherOpen)

        controller.focusComputerAgents("m-studio")
        assertEquals(PrimaryDestination.Agents, controller.state.value.primaryDestination)
        assertEquals("m-studio", controller.state.value.selectedMachineFilterId)
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertFalse(controller.state.value.settingsOpen)
        assertFalse(controller.state.value.quickSwitcherOpen)
        assertNull(controller.state.value.activeWebDestination)
    }

    // -------------------------------------------------------------------------
    // 4. Remote Screen Zoom Bounds & Standalone Navigation Keysyms
    // -------------------------------------------------------------------------

    @Test
    fun remoteScreenZoomAndStandaloneKeysymsHoldInvariants() {
        assertEquals(RemoteScreenZoom.MIN, RemoteScreenZoom.clamp(Float.NaN))
        assertEquals(RemoteScreenZoom.MIN, RemoteScreenZoom.clamp(Float.NEGATIVE_INFINITY))
        assertEquals(RemoteScreenZoom.MIN, RemoteScreenZoom.clamp(Float.POSITIVE_INFINITY))
        val rng = Random(777L)
        var z = RemoteScreenZoom.MIN
        repeat(100) {
            z = if (rng.nextBoolean()) RemoteScreenZoom.zoomIn(z) else RemoteScreenZoom.zoomOut(z)
            assertTrue("Zoom escaped [MIN, MAX]: $z", z in RemoteScreenZoom.MIN..RemoteScreenZoom.MAX)
        }

        // Standalone navigation keys never carry Cmd/Ctrl modifiers; letter shortcuts do
        listOf(
            ScreenKeysyms.ESCAPE,
            ScreenKeysyms.TAB,
            ScreenKeysyms.RETURN,
            ScreenKeysyms.BACKSPACE,
            ScreenKeysyms.LEFT,
            ScreenKeysyms.UP,
            ScreenKeysyms.RIGHT,
            ScreenKeysyms.DOWN,
        ).forEach { key ->
            assertTrue("Keysym 0x${key.toString(16)} must be standalone", ScreenKeysyms.isStandaloneKey(key))
        }
        assertFalse(ScreenKeysyms.isStandaloneKey('c'.code))
        assertFalse(ScreenKeysyms.isStandaloneKey('v'.code))
        assertFalse(ScreenKeysyms.isStandaloneKey('z'.code))
    }
}
