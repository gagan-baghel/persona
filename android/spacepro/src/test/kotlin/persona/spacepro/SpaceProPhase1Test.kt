package persona.spacepro

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.TerminalSize
import persona.spacepro.state.DemoTerminalInput
import persona.spacepro.state.DetachedWindowBinding
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.TerminalPanelRole
import persona.spacepro.state.TerminalViewportArbiter
import persona.spacepro.state.RemoteScreenCredentials
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.RemoteScreenTargets
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TerminalGeometry
import persona.spacepro.state.TerminalKeyMapper
import persona.spacepro.state.TerminalKeyMapper.Input
import persona.spacepro.state.TerminalSnapshot
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.voice.VoiceEffect
import persona.spacepro.voice.VoiceOrbEvent
import persona.spacepro.voice.VoiceOrbReducer
import persona.spacepro.voice.VoiceOrbState

/** Phase 1 hardening of the PICO Space Pro client (#21529). */
class SpaceProPhase1Test {
    // region Detached window binding

    @Test
    fun detachedWindowWithBothExtrasIsBound() {
        val popped = SessionKey("mac-b", "s-9")
        val binding = DetachedWindowBinding.resolve("mac-a", "s-1", popped)
        assertEquals(DetachedWindowBinding.Binding.Bound(SessionKey("mac-a", "s-1")), binding)
    }

    @Test
    fun detachedWindowWithoutExtrasAdoptsThePopOutKeyOnly() {
        val popped = SessionKey("mac-b", "s-9")
        assertEquals(DetachedWindowBinding.Binding.LegacyFallback(popped), DetachedWindowBinding.resolve(null, null, popped))
        assertEquals(DetachedWindowBinding.Binding.LegacyFallback(popped), DetachedWindowBinding.resolve(" ", "", popped))
    }

    @Test
    fun detachedWindowWithPartialOrNoExtrasAndNothingToAdoptIsUnbound() {
        val popped = SessionKey("mac-b", "s-9")
        assertEquals(DetachedWindowBinding.Binding.Unbound, DetachedWindowBinding.resolve("mac-a", null, popped))
        assertEquals(DetachedWindowBinding.Binding.Unbound, DetachedWindowBinding.resolve(null, "s-1", popped))
        assertEquals(DetachedWindowBinding.Binding.Unbound, DetachedWindowBinding.resolve(null, null, null))
        assertNull(DetachedWindowBinding.Binding.Unbound.key)
    }

    @Test
    fun boundWindowIgnoresLaterPopOuts() {
        val first = DetachedWindowBinding.resolve("mac-a", "s-1", SessionKey("mac-a", "s-1"))
        val afterAnotherPopOut = DetachedWindowBinding.resolve("mac-a", "s-1", SessionKey("mac-b", "s-2"))
        assertEquals(first, afterAnotherPopOut)
        assertEquals(SessionKey("mac-a", "s-1"), afterAnotherPopOut.key)
    }

    // endregion

    // region Remote screen hydration

    private val liveCredentials = RemoteScreenCredentials(
        hubUrl = "https://hub.example.com",
        bearerToken = "token-placeholder",
        hubFingerprint = "fp",
        systemTrusted = false,
    )

    @Test
    fun remoteScreenTargetHydratesFromMachinesAndCredentials() {
        val state = SpatialUiState(
            machines = listOf(Machine(id = "mac-a", name = "Studio A", online = true)),
            remoteScreenCredentials = liveCredentials,
        )
        val target = state.remoteScreenTargetFor("mac-a")
        assertNotNull(target)
        assertEquals("Studio A", target!!.machineName)
        assertEquals("https://hub.example.com", target.hubUrl)
        assertEquals("token-placeholder", target.bearerToken)
        assertEquals("fp", target.hubFingerprint)
        assertTrue(target.viewOnly)
        assertFalse(target.demoMode)
    }

    @Test
    fun explicitRemoteScreenTargetWinsOverHydration() {
        val explicit = RemoteScreenTarget(machineId = "mac-a", machineName = "Pinned", viewOnly = false)
        val state = SpatialUiState(
            machines = listOf(Machine(id = "mac-a", name = "Studio A", online = true)),
            remoteScreenTargets = mapOf("mac-a" to explicit),
            remoteScreenCredentials = liveCredentials,
        )
        assertEquals(explicit, state.remoteScreenTargetFor("mac-a"))
    }

    @Test
    fun coldStartDeepLinkWaitsForItsMachineAndNeverSwitches() {
        val beforeMachines = SpatialUiState(remoteScreenCredentials = liveCredentials)
        assertNull(beforeMachines.remoteScreenTargetFor("mac-a"))

        val otherMachineOnly = beforeMachines.copy(machines = listOf(Machine(id = "mac-b", name = "Other", online = true)))
        assertNull(otherMachineOnly.remoteScreenTargetFor("mac-a"))

        val arrived = otherMachineOnly.copy(machines = otherMachineOnly.machines + Machine(id = "mac-a", name = "Studio A", online = true))
        assertEquals("mac-a", arrived.remoteScreenTargetFor("mac-a")?.machineId)
    }

    @Test
    fun remoteScreenTargetNeedsAConnection() {
        val unpaired = SpatialUiState(machines = listOf(Machine(id = "mac-a", online = true)))
        assertNull(unpaired.remoteScreenTargetFor("mac-a"))
    }

    @Test
    fun demoCredentialsHydrateDemoTargets() {
        val state = SpatialUiState(
            machines = listOf(Machine(id = "demo-mac", name = "Demo")),
            remoteScreenCredentials = RemoteScreenTargets.demoCredentials,
        )
        val target = state.remoteScreenTargetFor("demo-mac")
        assertNotNull(target)
        assertTrue(target!!.demoMode)
        assertNull(target.bearerToken)
    }

    @Test
    fun unboundRemoteScreenFallsBackToTheActiveMachine() {
        val state = SpatialUiState(
            machines = listOf(Machine(id = "mac-a", name = "Studio A", online = true)),
            remoteScreenCredentials = liveCredentials,
            activeRemoteScreenMachineId = "mac-a",
        )
        assertEquals("mac-a", state.remoteScreenTarget?.machineId)
    }

    @Test
    fun systemTrustRequiresNoPinOrATrustedOrigin() {
        assertTrue(RemoteScreenTargets.systemTrusted(null, "https://hub.example.com", emptySet()))
        assertTrue(RemoteScreenTargets.systemTrusted("fp", "https://hub.example.com", setOf("hub.example.com:443")))
        assertFalse(RemoteScreenTargets.systemTrusted("fp", "https://hub.example.com", setOf("other.example.com:443")))
        assertFalse(RemoteScreenTargets.systemTrusted("fp", null, setOf("hub.example.com:443")))
        val credentials = RemoteScreenTargets.credentialsFor("https://hub.example.com", "t", "fp", setOf("hub.example.com:443"))
        assertTrue(credentials.systemTrusted)
        assertFalse(credentials.demoMode)
    }

    // endregion

    // region Terminal geometry

    private val cell = TerminalGeometry.Cell(widthDp = 8.4f, heightDp = 22.8f)

    @Test
    fun terminalFitsMeasuredPanel() {
        assertEquals(TerminalSize(85, 17), TerminalGeometry.fit(720f, 400f, cell))
    }

    @Test
    fun terminalFitClampsToProtocolBounds() {
        assertEquals(TerminalSize(TerminalGeometry.MIN_COLS, TerminalGeometry.MIN_ROWS), TerminalGeometry.fit(40f, 30f, cell))
        assertEquals(TerminalSize(1000, 1000), TerminalGeometry.fit(100_000f, 100_000f, cell))
        assertEquals(TerminalGeometry.defaultSize, TerminalGeometry.fit(0f, 0f, cell))
    }

    @Test
    fun terminalCellEstimateScalesWithFont() {
        val base = TerminalGeometry.estimateCell(fontSp = 14f, lineSpacingDp = 6f)
        assertEquals(8.4f, base.widthDp, 0.001f)
        assertEquals(22.8f, base.heightDp, 0.001f)
        val large = TerminalGeometry.estimateCell(fontSp = 14f, lineSpacingDp = 6f, fontScale = 2f)
        assertEquals(16.8f, large.widthDp, 0.001f)
    }

    @Test
    fun terminalResizesOnlyWhenTheGridDiffers() {
        val fitted = TerminalSize(60, 20)
        assertTrue(TerminalGeometry.shouldResize(null, fitted))
        assertFalse(TerminalGeometry.shouldResize(TerminalSnapshot(cols = 60, rows = 20), fitted))
        assertTrue(TerminalGeometry.shouldResize(TerminalSnapshot(cols = 61, rows = 20), fitted))
        assertTrue(TerminalGeometry.shouldResize(TerminalSnapshot(cols = 60, rows = 19), fitted))
    }

    // endregion

    // region Terminal hardware keys

    @Test
    fun namedKeysMatchTheKeysEndpoint() {
        assertEquals(Input.Named("enter"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_ENTER, '\n'.code, false, false, false))
        assertEquals(Input.Named("enter"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_NUMPAD_ENTER, 0, false, false, false))
        assertEquals(Input.Named("backspace"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_DEL, 0, false, false, false))
        assertEquals(Input.Named("up"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_DPAD_UP, 0, false, false, false))
        assertEquals(Input.Named("esc"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_ESCAPE, 0, false, false, false))
        assertEquals(Input.Named("f5"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_F1 + 4, 0, false, false, false))
        assertEquals(Input.Named("f12"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_F12, 0, false, false, false))
    }

    @Test
    fun modifiersPrefixNamedKeysInCanonicalOrder() {
        assertEquals(Input.Named("shift+tab"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_TAB, '\t'.code, false, false, true))
        assertEquals(Input.Named("ctrl+alt+left"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_DPAD_LEFT, 0, true, true, false))
        assertEquals(Input.Named("shift+enter"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_ENTER, 0, false, false, true))
    }

    @Test
    fun printableKeysAreTextAndChordsAreNamed() {
        assertEquals(Input.Text("a"), TerminalKeyMapper.map(29, 'a'.code, false, false, false))
        assertEquals(Input.Text("A"), TerminalKeyMapper.map(29, 'A'.code, false, false, true))
        assertEquals(Input.Named("ctrl+c"), TerminalKeyMapper.map(31, 'c'.code, true, false, false))
        assertEquals(Input.Named("alt+b"), TerminalKeyMapper.map(30, 'b'.code, false, true, false))
        assertEquals(Input.Named("ctrl+space"), TerminalKeyMapper.map(62, ' '.code, true, false, false))
        assertEquals(Input.Text("é"), TerminalKeyMapper.map(0, 'é'.code, false, false, false))
    }

    @Test
    fun ctrlShiftLetterIsLeftToTheSystemAndNeverInterrupts() {
        // Ctrl+Shift+C is the usual terminal copy: it must not go out as ctrl+c.
        assertNull(TerminalKeyMapper.map(31, 'C'.code, true, false, true))
        assertNull(TerminalKeyMapper.map(50, 'V'.code, true, false, true))
        assertEquals(Input.Named("ctrl+shift+up"), TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_DPAD_UP, 0, true, false, true))
    }

    @Test
    fun modifierOnlyAndUnknownKeysSendNothing() {
        assertTrue(TerminalKeyMapper.isModifierOnly(TerminalKeyMapper.KEYCODE_SHIFT_LEFT))
        assertNull(TerminalKeyMapper.map(TerminalKeyMapper.KEYCODE_CTRL_LEFT, 0, true, false, false))
        assertNull(TerminalKeyMapper.map(999, 0, false, false, false))
        assertNull(TerminalKeyMapper.map(999, 0x07, false, false, false))
    }

    // endregion

    // region Two panels of one session (review P2)

    private val sessionKey = SessionKey("mac-a", "s-1")
    private val inspectorSize = TerminalSize(40, 20)
    private val detachedSize = TerminalSize(100, 30)

    @Test
    fun popOutWindowDrivesTheSizeAndTheInspectorFollows() {
        val arbiter = TerminalViewportArbiter()
        val first = arbiter.report(sessionKey, TerminalPanelRole.Inspector, inspectorSize)
        assertTrue(first.isDriver)
        assertEquals(inspectorSize, first.effective)

        val popped = arbiter.report(sessionKey, TerminalPanelRole.Detached, detachedSize)
        assertTrue(popped.isDriver)
        assertTrue(popped.changed)
        assertEquals(detachedSize, popped.effective)

        // The inspector re-measuring (or redrawing after a frame) never takes the size back.
        repeat(5) {
            val again = arbiter.report(sessionKey, TerminalPanelRole.Inspector, TerminalSize(40 + it, 20))
            assertFalse(again.isDriver)
            assertFalse(again.changed)
            assertEquals(detachedSize, again.effective)
        }
        assertEquals(TerminalPanelRole.Detached, arbiter.driver(sessionKey))
    }

    @Test
    fun closingThePopOutHandsTheSizeBack() {
        val arbiter = TerminalViewportArbiter()
        arbiter.report(sessionKey, TerminalPanelRole.Inspector, inspectorSize)
        arbiter.report(sessionKey, TerminalPanelRole.Detached, detachedSize)
        val released = arbiter.release(sessionKey, TerminalPanelRole.Detached)
        assertTrue(released.changed)
        assertEquals(inspectorSize, released.effective)

        val gone = arbiter.release(sessionKey, TerminalPanelRole.Inspector)
        assertFalse(gone.changed)
        assertNull(gone.effective)
        assertNull(arbiter.driver(sessionKey))
    }

    @Test
    fun releasingANonDrivingPanelChangesNothing() {
        val arbiter = TerminalViewportArbiter()
        arbiter.report(sessionKey, TerminalPanelRole.Inspector, inspectorSize)
        arbiter.report(sessionKey, TerminalPanelRole.Detached, detachedSize)
        val released = arbiter.release(sessionKey, TerminalPanelRole.Inspector)
        assertFalse(released.changed)
        assertEquals(detachedSize, released.effective)
    }

    @Test
    fun sessionsAreArbitratedIndependently() {
        val arbiter = TerminalViewportArbiter()
        val other = SessionKey("mac-a", "s-2")
        arbiter.report(sessionKey, TerminalPanelRole.Detached, detachedSize)
        val inspectorOther = arbiter.report(other, TerminalPanelRole.Inspector, inspectorSize)
        assertTrue(inspectorOther.isDriver)
        assertEquals(inspectorSize, arbiter.effective(other))
        assertEquals(detachedSize, arbiter.effective(sessionKey))
    }

    @Test
    fun twoVisiblePanelsDoNotResizeBackAndForth() {
        val controller = SpatialAppController()
        controller.seedTestStateForTest(SpatialUiState(workspaceMode = WorkspaceMode.Demo))
        // Demo terminal (no hub): a typed key draws the session's grid at its current size.
        controller.sendTerminalKeys(sessionKey, listOf("enter"))
        fun cols() = controller.state.value.terminalSnapshots.getValue(sessionKey).cols

        controller.setTerminalViewport(sessionKey, TerminalPanelRole.Inspector, inspectorSize)
        assertEquals(40, cols())
        controller.setTerminalViewport(sessionKey, TerminalPanelRole.Detached, detachedSize)
        assertEquals(100, cols())

        // Both panels keep reporting their own size, as their LaunchedEffects do after every redraw.
        val seen = mutableListOf<Int>()
        repeat(6) {
            controller.setTerminalViewport(sessionKey, TerminalPanelRole.Inspector, inspectorSize)
            seen += cols()
            controller.setTerminalViewport(sessionKey, TerminalPanelRole.Detached, detachedSize)
            seen += cols()
        }
        assertEquals(List(12) { 100 }, seen)

        controller.releaseTerminalViewport(sessionKey, TerminalPanelRole.Detached)
        assertEquals(40, cols())
    }

    @Test
    fun oversizedViewportReportsAreBoundBeforeTheyReachTheTerminalGrid() {
        val controller = SpatialAppController()
        controller.seedTestStateForTest(SpatialUiState(workspaceMode = WorkspaceMode.Demo))
        controller.sendTerminalKeys(sessionKey, listOf("enter"))

        controller.setTerminalViewport(sessionKey, TerminalPanelRole.Inspector, TerminalSize(5000, 5000))

        val snapshot = controller.state.value.terminalSnapshots.getValue(sessionKey)
        assertEquals(TerminalGeometry.MAX_DIM, snapshot.cols)
        assertEquals(TerminalGeometry.MAX_DIM, snapshot.rows)
    }

    // endregion

    // region Demo terminal typing (review P3)

    @Test
    fun demoTextJoinsThePromptLineUntilEnter() {
        var line = ""
        val bytes = StringBuilder()
        for (ch in "ls -la") {
            val r = DemoTerminalInput.apply(line, emptyList(), ch.toString())
            bytes.append(r.bytes)
            line = r.line
        }
        assertEquals("ls -la", bytes.toString())
        assertEquals("ls -la", line)
        val submitted = DemoTerminalInput.apply(line, listOf("enter"), "")
        assertEquals("\r\n${DemoTerminalInput.QUEUED}\r\n${DemoTerminalInput.PROMPT}", submitted.bytes)
        assertEquals("", submitted.line)
    }

    @Test
    fun demoEnterOnAnEmptyLineOnlyStartsANewPrompt() {
        assertEquals(DemoTerminalInput.Result("\r\n$ ", ""), DemoTerminalInput.apply("", listOf("enter"), ""))
    }

    @Test
    fun demoTextWithEnterSubmitsInOneRequest() {
        // The command field sends its text and Enter together.
        val r = DemoTerminalInput.apply("", listOf("enter"), "git status")
        assertEquals("git status\r\n${DemoTerminalInput.QUEUED}\r\n$ ", r.bytes)
        assertEquals("", r.line)
        val newline = DemoTerminalInput.apply("", emptyList(), "pwd\nls")
        assertEquals("pwd\r\n${DemoTerminalInput.QUEUED}\r\n$ ls", newline.bytes)
        assertEquals("ls", newline.line)
    }

    @Test
    fun demoBackspaceAndCtrlCEditTheLine() {
        val back = DemoTerminalInput.apply("lsx", listOf("backspace"), "")
        assertEquals("\b \b", back.bytes)
        assertEquals("ls", back.line)
        assertEquals(DemoTerminalInput.Result("", ""), DemoTerminalInput.apply("", listOf("backspace"), ""))
        assertEquals(DemoTerminalInput.Result("^C\r\n$ ", ""), DemoTerminalInput.apply("rm", listOf("ctrl+c"), ""))
        assertEquals(DemoTerminalInput.Result("", "rm"), DemoTerminalInput.apply("rm", listOf("f5"), ""))
    }

    @Test
    fun demoKeyboardTypingStaysOnOnePromptLine() {
        val controller = SpatialAppController()
        controller.seedTestStateForTest(SpatialUiState(workspaceMode = WorkspaceMode.Demo))
        for (ch in "ls") controller.sendTerminalKeys(sessionKey, emptyList(), ch.toString())
        val typed = controller.state.value.terminalSnapshots.getValue(sessionKey).lines.map(String::trimEnd)
        assertTrue(typed.toString(), typed.contains("$ ls"))
        assertFalse(typed.toString(), typed.any { it == "$ l" || it == "$ s" })
        assertEquals(1, typed.count { it.startsWith("$ ") && it != "$ " && it.contains("ls") })

        controller.sendTerminalKeys(sessionKey, listOf("enter"))
        val submitted = controller.state.value.terminalSnapshots.getValue(sessionKey).lines.map(String::trimEnd)
        assertTrue(submitted.toString(), submitted.contains(DemoTerminalInput.QUEUED))
        assertEquals("$", submitted.last { it.isNotBlank() })
    }

    // endregion

    // region Voice orb

    private fun reduce(state: VoiceOrbState, event: VoiceOrbEvent) = VoiceOrbReducer.reduce(state, event, "en-US")

    @Test
    fun tapStartsAndStopsTheRecognizer() {
        assertEquals(VoiceOrbState.Starting to VoiceEffect.StartRecognizer("en-US"), reduce(VoiceOrbState.Idle, VoiceOrbEvent.Tapped))
        assertEquals(VoiceOrbState.Idle to VoiceEffect.StopRecognizer, reduce(VoiceOrbState.Listening("hi"), VoiceOrbEvent.Tapped))
        assertEquals(VoiceOrbState.Idle to VoiceEffect.StopRecognizer, reduce(VoiceOrbState.Starting, VoiceOrbEvent.Tapped))
        val dispatching = VoiceOrbState.Dispatching("hello")
        assertEquals(dispatching to null, reduce(dispatching, VoiceOrbEvent.Tapped))
    }

    @Test
    fun tapRetriesAfterAFailure() {
        val retry = VoiceOrbState.Starting to VoiceEffect.StartRecognizer("en-US")
        assertEquals(retry, reduce(VoiceOrbState.Error(7), VoiceOrbEvent.Tapped))
        assertEquals(retry, reduce(VoiceOrbState.Unavailable(VoiceOrbState.Reason.Permission), VoiceOrbEvent.Tapped))
    }

    @Test
    fun partialResultsShowWhileListening() {
        assertEquals(VoiceOrbState.Listening() to null, reduce(VoiceOrbState.Starting, VoiceOrbEvent.Ready))
        assertEquals(VoiceOrbState.Listening("show me") to null, reduce(VoiceOrbState.Listening(), VoiceOrbEvent.Partial(" show me ")))
        assertEquals(VoiceOrbState.Idle to null, reduce(VoiceOrbState.Idle, VoiceOrbEvent.Partial("late")))
    }

    @Test
    fun finalTranscriptIsSentOnce() {
        val (state, effect) = reduce(VoiceOrbState.Listening("what"), VoiceOrbEvent.Final("  what needs me?  "))
        assertEquals(VoiceOrbState.Dispatching("what needs me?"), state)
        assertEquals(VoiceEffect.SendPrompt("what needs me?"), effect)
        assertEquals(VoiceOrbState.Idle to null, reduce(state, VoiceOrbEvent.Dispatched))
        // A result arriving after the user stopped is dropped.
        assertEquals(VoiceOrbState.Idle to null, reduce(VoiceOrbState.Idle, VoiceOrbEvent.Final("late")))
    }

    @Test
    fun transcriptWithNowhereToGoSaysSo() {
        val (sending, _) = reduce(VoiceOrbState.Listening(), VoiceOrbEvent.Final("hello"))
        assertEquals(
            VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected) to null,
            reduce(sending, VoiceOrbEvent.NotConnected),
        )
    }

    @Test
    fun blankTranscriptSendsNothing() {
        assertEquals(VoiceOrbState.Idle to null, reduce(VoiceOrbState.Listening(), VoiceOrbEvent.Final("   ")))
    }

    @Test
    fun failuresLandInExplainableStates() {
        assertEquals(VoiceOrbState.Error(7) to null, reduce(VoiceOrbState.Listening(), VoiceOrbEvent.Failed(7)))
        assertEquals(VoiceOrbState.Idle to null, reduce(VoiceOrbState.Idle, VoiceOrbEvent.Failed(7)))
        assertEquals(
            VoiceOrbState.Unavailable(VoiceOrbState.Reason.Recognizer) to null,
            reduce(VoiceOrbState.Starting, VoiceOrbEvent.RecognizerUnavailable),
        )
        assertEquals(
            VoiceOrbState.Unavailable(VoiceOrbState.Reason.Permission) to null,
            reduce(VoiceOrbState.Starting, VoiceOrbEvent.PermissionDenied),
        )
        assertEquals(VoiceOrbState.Idle to VoiceEffect.StopRecognizer, reduce(VoiceOrbState.Listening(), VoiceOrbEvent.Cancelled))
    }

    @Test
    fun listeningFlagFollowsTheOrb() {
        assertTrue(SpatialUiState(voiceOrb = VoiceOrbState.Listening()).voiceListening)
        assertTrue(SpatialUiState(voiceOrb = VoiceOrbState.Starting).voiceListening)
        assertFalse(SpatialUiState(voiceOrb = VoiceOrbState.Error(1)).voiceListening)
    }

    @Test
    fun recognizerLanguageFollowsTheAppLanguage() {
        assertEquals("zh-CN", VoiceOrbReducer.recognizerLanguageTag("zh-Hans", "en-US"))
        assertEquals("ja-JP", VoiceOrbReducer.recognizerLanguageTag("ja", "en-US"))
        assertEquals("en-US", VoiceOrbReducer.recognizerLanguageTag("en", "ja-JP"))
        assertEquals("ja-JP", VoiceOrbReducer.recognizerLanguageTag("", "ja-JP"))
        assertEquals("en-US", VoiceOrbReducer.recognizerLanguageTag("", "fr-FR"))
    }

    // endregion
}
