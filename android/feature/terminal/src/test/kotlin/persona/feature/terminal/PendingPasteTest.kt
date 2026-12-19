package persona.feature.terminal

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalScreen
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.navigation.PendingPaste

@OptIn(ExperimentalCoroutinesApi::class)
class PendingPasteTest {
    private val ready = PendingPasteFacts(
        typing = true,
        canBracketedPaste = true,
        wantsDrive = true,
        control = PendingPasteControl.Active,
        listed = true,
        foreground = "zsh",
        lines = 1,
        fresh = false,
    )

    @Test
    fun evaluatePendingPasteAllowsKnownShellsAndFreshUnknownSingleLine() {
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready))
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready.copy(foreground = "bash")))
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready.copy(foreground = "-fish")))
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready.copy(foreground = "", fresh = true, lines = 1)))
    }

    @Test
    fun evaluatePendingPasteWaitsWhileUnreadyOrUnknownOldShellOrFreshMultiline() {
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(typing = false, control = PendingPasteControl.Starting)))
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(typing = false, control = PendingPasteControl.Watching)))
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(listed = false)))
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(foreground = "", fresh = false)))
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(foreground = null, fresh = false)))
        assertEquals(PendingPasteStep.Wait, evaluatePendingPaste(ready.copy(foreground = "", fresh = true, lines = 2)))
    }

    @Test
    fun evaluatePendingPasteRefusesBusyWatchingNonShellAgentAndUnsafeMultiline() {
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Busy),
            evaluatePendingPaste(ready.copy(typing = false, control = PendingPasteControl.Busy)),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Watching),
            evaluatePendingPaste(ready.copy(typing = false, control = PendingPasteControl.Declined)),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Watching),
            evaluatePendingPaste(ready.copy(typing = false, control = PendingPasteControl.Watching, wantsDrive = false)),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Program("vim")),
            evaluatePendingPaste(ready.copy(foreground = "vim")),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Program("claude")),
            evaluatePendingPaste(ready.copy(foreground = "claude")),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Lines),
            evaluatePendingPaste(ready.copy(foreground = "bash", lines = 2)),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Lines),
            evaluatePendingPaste(ready.copy(foreground = "sh", lines = 3)),
        )
        assertEquals(
            PendingPasteStep.Copy(PendingPasteCopyReason.Lines),
            evaluatePendingPaste(ready.copy(foreground = "zsh", lines = 2, canBracketedPaste = false)),
        )
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready.copy(foreground = "zsh", lines = 2)))
        assertEquals(PendingPasteStep.Paste, evaluatePendingPaste(ready.copy(foreground = "fish", lines = 4)))
    }

    @Test
    fun effectiveForegroundPrioritizesRunningAgentOverShell() {
        val withAgent = PaneItem(pane = "w9:p1", terminal = "pane:w9:p1", agent = "claude", foreground = "zsh")
        assertEquals("claude", effectivePasteForeground(withAgent))
        val plain = PaneItem(pane = "w9:p1", terminal = "pane:w9:p1", foreground = "zsh")
        assertEquals("zsh", effectivePasteForeground(plain))
    }

    @Test
    fun missedPendingPasteClassifiesResolutions() {
        val pending = PendingPaste("mac", "pane:w9:p1", "ls", 1, "Mac", fresh = true)
        assertNull(missedPendingPaste(HomeTerminalResolution.Reading, pending))
        assertNull(missedPendingPaste(HomeTerminalResolution.Loading("mac"), pending))
        assertNull(missedPendingPaste(HomeTerminalResolution.Create("mac"), pending))
        assertNull(missedPendingPaste(HomeTerminalResolution.Show("mac", "pane:w9:p1"), pending))
        assertEquals(PendingPasteMissedReason.Gone, missedPendingPaste(HomeTerminalResolution.Show("mac", "pane:w9:p2"), pending))
        assertEquals(PendingPasteMissedReason.Gone, missedPendingPaste(HomeTerminalResolution.Closed("mac"), pending))
        assertEquals(PendingPasteMissedReason.Offline, missedPendingPaste(HomeTerminalResolution.Offline("mac"), pending))
        assertEquals(PendingPasteMissedReason.Unreachable, missedPendingPaste(HomeTerminalResolution.ReadError("mac", "boom"), pending))
        assertEquals(
            PendingPasteMissedReason.Unreachable,
            missedPendingPaste(HomeTerminalResolution.Unsupported("mac", HomeUnavailable.NodeOutdated), pending),
        )
    }

    @Test
    fun sanitizeCommandStripsTrailingNewlinesAndControlChars() {
        assertEquals("git status", sanitizeCommandForTerminalPaste("git status\r\n", multiline = false))
        assertEquals("echo hi", sanitizeCommandForTerminalPaste("echo\thi\n", multiline = false))
        assertEquals("a[201~\nb", sanitizeCommandForTerminalPaste("a\u001b[201~\nb\n", multiline = true))
        assertEquals("", sanitizeCommandForTerminalPaste("\n\r\u001b", multiline = false))
    }

    @Test
    fun terminalViewModelPastesWithoutEnterAndBracketsMultiline() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val sentInputs = mutableListOf<String>()
        val sentLegacyKeys = mutableListOf<List<String>>()
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        val transport = object : TerminalTransport {
            override val connection = MutableStateFlow(ConnectionState.Online)
            override val features = MutableStateFlow(setOf("terminal_stream", "terminal_control"))
            override val events = events
            override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean) = true
            override fun unsubscribe(key: SessionKey) = Unit
            override fun input(key: SessionKey, text: String, size: TerminalSize?, scroll: Int, at: TerminalCellPosition?, click: TerminalCellPosition?): Boolean {
                if (text.isNotEmpty()) sentInputs += text
                return true
            }
            override suspend fun screen(key: SessionKey) = TerminalScreen(text = "", status = "online")
            override suspend fun keys(key: SessionKey, keys: List<String>, text: String) {
                sentLegacyKeys += keys
            }
        }
        val key = SessionKey("mac", "pane:w9:p1")
        val vm = TerminalViewModel(key, transport, parserDispatcher = dispatcher, preferences = MemoryTerminalPreferences(drive = true))
        vm.grid(TerminalSize(80, 24))
        val runJob = backgroundScope.launch(dispatcher) { vm.run() }
        testScheduler.runCurrent()
        events.tryEmit(TerminalControlEvent(machineId = "mac", sessionId = "pane:w9:p1", state = "active"))
        testScheduler.runCurrent()

        // Single-line command typed directly with no trailing CR/LF and no Enter key.
        assertTrue(vm.pasteCommandWithoutEnter("git status\n", multiline = false))
        assertEquals(listOf("git status"), sentInputs)
        assertTrue(sentLegacyKeys.isEmpty())

        // Multi-line command wrapped once in bracketed paste, with no trailing Enter outside the bracket.
        assertTrue(vm.pasteCommandWithoutEnter("cd app\nnpm test\n", multiline = true))
        assertEquals("\u001b[200~cd app\rnpm test\u001b[201~", sentInputs.last())
        assertFalse(sentInputs.last().endsWith('\r'))
        assertFalse(sentInputs.last().endsWith('\n'))

        // When not driving (watching), multi-line paste is refused rather than sent line-by-line via /keys.
        vm.watch(remember = false)
        testScheduler.runCurrent()
        assertFalse(vm.pasteCommandWithoutEnter("cd app\nnpm test", multiline = true))

        runJob.cancel()
    }
}
