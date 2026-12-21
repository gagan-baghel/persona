package persona.feature.terminal

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalSize
import persona.core.terminal.ModifierState
import persona.core.terminal.TermColor
import persona.core.terminal.TerminalGrid
import persona.core.terminal.TerminalModifiers

@OptIn(ExperimentalCoroutinesApi::class)
class TerminalEnhancementsLogicTest {

    @Test
    fun findTerminalMatchesHandlesLiteralCaseCjkAndLimits() {
        val rows = TerminalGrid.rows("Error: foo [bar]\n中文error Foo\nfoo foo")

        // Case-insensitive literal search (regex metacharacters stay literal).
        val bracket = findTerminalMatches(rows, "[bar]", caseSensitive = false)
        assertEquals(listOf(TerminalFindMatch(row = 0, startCol = 11, endColExclusive = 16)), bracket.matches)
        assertFalse(bracket.truncated)

        // Case-insensitive vs case-sensitive across rows, including double-width CJK columns.
        val insensitive = findTerminalMatches(rows, "foo", caseSensitive = false)
        assertEquals(4, insensitive.matches.size)
        // Row 1: "中文" takes columns 0..3, "error " takes 4..9, "Foo" takes 10..13.
        assertEquals(TerminalFindMatch(row = 1, startCol = 10, endColExclusive = 13), insensitive.matches[1])

        val sensitive = findTerminalMatches(rows, "Foo", caseSensitive = true)
        assertEquals(listOf(TerminalFindMatch(row = 1, startCol = 10, endColExclusive = 13)), sensitive.matches)

        val cjk = findTerminalMatches(rows, "中文", caseSensitive = true)
        assertEquals(listOf(TerminalFindMatch(row = 1, startCol = 0, endColExclusive = 4)), cjk.matches)

        // Limit & truncation flag.
        val capped = findTerminalMatches(rows, "o", caseSensitive = false, limit = 3)
        assertEquals(3, capped.matches.size)
        assertTrue(capped.truncated)
    }

    @Test
    fun findStateStepsWrapsFormatsCountAndResetsOnClearOrClose() {
        val rows = TerminalGrid.rows("alpha beta\nALPHA\nbeta alpha")
        var state = TerminalFindState().opened(rows)
        assertEquals("", state.countLabel("No results"))

        state = state.withQuery("alpha", rows)
        assertEquals(3, state.matches.size)
        assertEquals(0, state.activeIndex)
        assertEquals("1/3", state.countLabel("No results"))

        state = state.stepped(1)
        assertEquals("2/3", state.countLabel("No results"))
        state = state.stepped(1)
        assertEquals("3/3", state.countLabel("No results"))
        // Wraps forward to 1/3
        state = state.stepped(1)
        assertEquals("1/3", state.countLabel("No results"))
        // Wraps backward to 3/3
        state = state.stepped(-1)
        assertEquals("3/3", state.countLabel("No results"))

        // Case-sensitive narrows to lowercase matches only
        state = state.toggledCaseSensitive(rows)
        assertEquals(2, state.matches.size)
        assertEquals("1/2", state.countLabel("No results"))

        // No matches shows localized no-results label
        state = state.withQuery("nonexistent", rows)
        assertEquals("No results", state.countLabel("No results"))
        assertFalse(state.hasMatches)

        // Clear keeps bar open with empty query
        state = state.cleared()
        assertTrue(state.open)
        assertEquals("", state.query)
        assertEquals("", state.countLabel("No results"))

        // Close clears everything
        state = state.withQuery("alpha", rows).closed()
        assertFalse(state.open)
        assertEquals("", state.query)
        assertTrue(state.matches.isEmpty())
    }

    @Test
    fun themeModeAndCursorStyleKeepBackwardCompatibleDefaults() {
        assertEquals(TerminalThemeMode.Dark, TerminalThemeMode.fromKey(null))
        assertEquals(TerminalThemeMode.Dark, TerminalThemeMode.fromKey("unknown"))
        assertEquals(TerminalThemeMode.Light, TerminalThemeMode.fromKey("light"))
        assertEquals(TerminalThemeMode.FollowApp, TerminalThemeMode.fromKey("follow_app"))

        assertTrue(TerminalThemeMode.Dark.isDark(appDarkTheme = false))
        assertTrue(TerminalThemeMode.Dark.isDark(appDarkTheme = true))
        assertFalse(TerminalThemeMode.Light.isDark(appDarkTheme = false))
        assertFalse(TerminalThemeMode.Light.isDark(appDarkTheme = true))
        assertFalse(TerminalThemeMode.FollowApp.isDark(appDarkTheme = false))
        assertTrue(TerminalThemeMode.FollowApp.isDark(appDarkTheme = true))

        assertEquals(TerminalCursorStyle.Block, TerminalCursorStyle.fromKey(null))
        assertEquals(TerminalCursorStyle.Block, TerminalCursorStyle.fromKey("legacy"))
        assertEquals(TerminalCursorStyle.Underline, TerminalCursorStyle.fromKey("underline"))
        assertEquals(TerminalCursorStyle.Bar, TerminalCursorStyle.fromKey("bar"))
    }

    @Test
    fun prepareLineBoxSubmissionSanitizesSecretAndNormalPayloads() {
        // Secret mode strips control chars & newlines, never multiline, always sends Enter.
        val secret = prepareLineBoxSubmission("s3cr\u001b3t\n\r\t!", secretMode = true, multiline = true)
        assertNotNull(secret)
        assertEquals("s3cr3t!", secret!!.text)
        assertTrue(secret.isSecret)
        assertTrue(secret.sendEnter)
        assertFalse(secret.multiline)

        assertNull(prepareLineBoxSubmission("\n\r\u001b\u0000", secretMode = true, multiline = false))

        // Normal single-line strips trailing Enter & unsafe controls.
        val single = prepareLineBoxSubmission("echo hello\r\n", secretMode = false, multiline = false)
        assertEquals(TerminalLineBoxPayload("echo hello", sendEnter = true, multiline = false, isSecret = false), single)

        // Normal multi-line preserves internal newlines and strips trailing Enter.
        val multi = prepareLineBoxSubmission("cd app\r\nnpm test\u0007\n", secretMode = false, multiline = true)
        assertEquals(TerminalLineBoxPayload("cd app\nnpm test", sendEnter = true, multiline = true, isSecret = false), multi)

        // Internal newlines pasted into single-line mode (or kept after turning multi-line off) still require multi-line transport.
        val pastedMulti = prepareLineBoxSubmission("echo 1\necho 2\n", secretMode = false, multiline = false)
        assertEquals(TerminalLineBoxPayload("echo 1\necho 2", sendEnter = true, multiline = true, isSecret = false), pastedMulti)

        // canSendLineBoxPayload matches read-only and active-stream bracketed-paste rules.
        assertFalse(canSendLineBoxPayload(null, canSend = true, canSendMultiline = true))
        assertFalse(canSendLineBoxPayload(single, canSend = false, canSendMultiline = false))
        assertTrue(canSendLineBoxPayload(single, canSend = true, canSendMultiline = false))
        assertTrue(canSendLineBoxPayload(secret, canSend = true, canSendMultiline = false))
        assertFalse(canSendLineBoxPayload(multi, canSend = true, canSendMultiline = false))
        assertFalse(canSendLineBoxPayload(pastedMulti, canSend = true, canSendMultiline = false))
        assertTrue(canSendLineBoxPayload(multi, canSend = true, canSendMultiline = true))
        assertTrue(canSendLineBoxPayload(pastedMulti, canSend = true, canSendMultiline = true))
    }

    @Test
    fun prepareClipboardPasteReusesSafeSanitizationAndReportsMetadata() {
        assertNull(prepareClipboardPaste(""))
        assertNull(prepareClipboardPaste("\u001b\u0000\r\n"))

        val singleTrailing = prepareClipboardPaste("git status\r\n")
        assertNotNull(singleTrailing)
        assertEquals("git status", singleTrailing!!.sanitized)
        assertEquals(1, singleTrailing.lineCount)
        assertFalse(singleTrailing.isMultiline)
        assertTrue(singleTrailing.hadTrailingNewline)
        assertFalse(singleTrailing.strippedControlChars)

        val multiEsc = prepareClipboardPaste("echo a\u001b[201~\necho b\n")
        assertNotNull(multiEsc)
        assertEquals("echo a[201~\necho b", multiEsc!!.sanitized)
        assertEquals(2, multiEsc.lineCount)
        assertTrue(multiEsc.isMultiline)
        assertTrue(multiEsc.strippedControlChars)
        assertTrue(multiEsc.hadTrailingNewline)
    }

    @Test
    fun viewModelPersistsOptionsGatesMouseMacrosAndLineBoxByReadOnly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        try {
            val transport = FakeTerminal()
            val prefs = MemoryTerminalPreferences()
            val model = TerminalViewModel(SessionKey("m1", "s1"), transport, dispatcher, prefs)
            val runJob = launch { model.run() }
            runCurrent()
            model.grid(TerminalSize(80, 24))
            advanceTimeBy(250)
            runCurrent()
            transport.events.emit(TerminalControlEvent("m1", "s1", "active"))
            runCurrent()

            // Local options persist to preferences & state.
            model.setThemeMode(TerminalThemeMode.Light)
            model.setCursorStyle(TerminalCursorStyle.Bar)
            model.setCursorBlink(true)
            model.setMouseReporting(false)
            assertEquals(TerminalThemeMode.Light, prefs.themeMode)
            assertEquals(TerminalCursorStyle.Bar, prefs.cursorStyle)
            assertTrue(prefs.cursorBlink)
            assertFalse(prefs.mouseReporting)
            assertEquals(TerminalThemeMode.Light, model.state.value.themeMode)
            assertEquals(TerminalCursorStyle.Bar, model.state.value.cursorStyle)
            assertTrue(model.state.value.cursorBlink)
            assertFalse(model.state.value.mouseReporting)

            // Mouse reporting OFF blocks wheel and click transport forwarding.
            model.wheel(3, TerminalCellPosition(2, 2))
            model.click(TerminalCellPosition(2, 2))
            assertTrue(transport.inputs.isEmpty())

            // Turning mouse reporting ON resumes forwarding.
            model.setMouseReporting(true)
            model.wheel(3, TerminalCellPosition(2, 2))
            model.click(TerminalCellPosition(4, 5))
            assertEquals(2, transport.inputs.size)
            transport.inputs.clear()

            // Saved commands local CRUD + reorder + reset never hit transport.
            model.addSavedCommand("docker ps")
            assertEquals("docker ps", model.state.value.savedCommands.last())
            val lastIdx = model.state.value.savedCommands.lastIndex
            model.moveSavedCommand(lastIdx, -1)
            assertEquals("docker ps", model.state.value.savedCommands[lastIdx - 1])
            model.updateSavedCommand(lastIdx - 1, "docker ps -a")
            assertEquals("docker ps -a", model.state.value.savedCommands[lastIdx - 1])
            model.removeSavedCommand(lastIdx - 1)
            assertFalse("docker ps -a" in model.state.value.savedCommands)
            model.resetSavedCommands()
            assertNull(prefs.savedCommands)
            assertEquals(SavedCommands.SHELL_DEFAULTS, model.state.value.savedCommands)
            assertTrue(transport.inputs.isEmpty())

            // Sending macro: type-only vs run-with-enter.
            assertTrue(model.sendSavedCommand("ls -la", run = false))
            assertEquals(listOf("ls -la"), transport.inputs.map { it.text })
            transport.inputs.clear()

            assertTrue(model.sendSavedCommand("git status", run = true))
            assertEquals(listOf("git status", "\r"), transport.inputs.map { it.text })
            transport.inputs.clear()

            // LineBox sends normal and secret lines with Enter while active.
            val secretPayload = prepareLineBoxSubmission("tok_12345", secretMode = true, multiline = false)!!
            assertTrue(model.sendLineBox(secretPayload))
            assertEquals(listOf("tok_12345", "\r"), transport.inputs.map { it.text })
            transport.inputs.clear()

            val multiPayload = prepareLineBoxSubmission("echo 1\necho 2", secretMode = false, multiline = true)!!
            assertTrue(model.sendLineBox(multiPayload))
            assertEquals(listOf("\u001b[200~echo 1\recho 2\u001b[201~", "\r"), transport.inputs.map { it.text })
            transport.inputs.clear()

            // Switching to read-only (Watching) blocks macros and line-box sending.
            model.watch()
            runCurrent()
            assertTrue(model.state.value.isReadOnly)
            assertFalse(model.sendSavedCommand("ls -la", run = true))
            assertFalse(model.sendLineBox(secretPayload))
            assertTrue(transport.inputs.isEmpty())
            assertTrue(transport.keys.isEmpty())

            // Disconnected/offline also blocks sending.
            transport.connection.value = ConnectionState.Connecting
            runCurrent()
            assertTrue(model.state.value.isReadOnly)
            assertFalse(model.sendLineBox(secretPayload))

            runJob.cancel()
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test
    fun stickyModifiersDoNotHijackOrGetConsumedByMacrosAndLineBoxEnter() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        try {
            val transport = FakeTerminal()
            val model = TerminalViewModel(SessionKey("m1", "s1"), transport, dispatcher)
            val runJob = launch { model.run() }
            runCurrent()
            model.grid(TerminalSize(80, 24))
            advanceTimeBy(250)
            runCurrent()
            transport.events.emit(TerminalControlEvent("m1", "s1", "active"))
            runCurrent()

            // Arm Ctrl (ONCE) and Alt (LOCKED) sticky modifiers.
            model.modifier(TerminalModifiers.Key.CTRL, "tap", quick = false)
            model.modifier(TerminalModifiers.Key.ALT, "tap", quick = false)
            model.modifier(TerminalModifiers.Key.ALT, "tap", quick = true)
            assertEquals(ModifierState.ONCE, model.state.value.modifiers[TerminalModifiers.Key.CTRL])
            assertEquals(ModifierState.LOCKED, model.state.value.modifiers[TerminalModifiers.Key.ALT])

            // Running a saved command sends plain Enter ("\r"), not ctrl+alt+enter, and leaves modifiers untouched.
            assertTrue(model.sendSavedCommand("git status", run = true))
            assertEquals(listOf("git status", "\r"), transport.inputs.map { it.text })
            assertEquals(ModifierState.ONCE, model.state.value.modifiers[TerminalModifiers.Key.CTRL])
            assertEquals(ModifierState.LOCKED, model.state.value.modifiers[TerminalModifiers.Key.ALT])
            transport.inputs.clear()

            // Submitting normal and secret LineBox payloads also sends plain Enter without consuming modifiers.
            val normalPayload = prepareLineBoxSubmission("echo ok", secretMode = false, multiline = false)!!
            assertTrue(model.sendLineBox(normalPayload))
            assertEquals(listOf("echo ok", "\r"), transport.inputs.map { it.text })
            assertEquals(ModifierState.ONCE, model.state.value.modifiers[TerminalModifiers.Key.CTRL])
            assertEquals(ModifierState.LOCKED, model.state.value.modifiers[TerminalModifiers.Key.ALT])
            transport.inputs.clear()

            val secretPayload = prepareLineBoxSubmission("pw123", secretMode = true, multiline = false)!!
            assertTrue(model.sendLineBox(secretPayload))
            assertEquals(listOf("pw123", "\r"), transport.inputs.map { it.text })
            assertEquals(ModifierState.ONCE, model.state.value.modifiers[TerminalModifiers.Key.CTRL])
            assertEquals(ModifierState.LOCKED, model.state.value.modifiers[TerminalModifiers.Key.ALT])

            runJob.cancel()
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test
    fun legacyNonStreamingHubWithDriveFalseRemainsWritableWhileStreamingWatchingBusyTakenOverOfflineBlock() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        try {
            // 1. Legacy non-streaming Hub (`streaming == false`) with stored `drive = false` must NOT lock out macros or single-line LineBox.
            val legacyTransport = FakeTerminal()
            legacyTransport.features.value = emptySet()
            val legacyModel = TerminalViewModel(
                SessionKey("m-old", "s-old"),
                legacyTransport,
                dispatcher,
                MemoryTerminalPreferences(drive = false),
            )
            val legacyJob = launch { legacyModel.run() }
            runCurrent()
            advanceTimeBy(250)
            runCurrent()
            assertFalse(legacyModel.state.value.streaming)
            assertFalse(legacyModel.state.value.drive)
            assertFalse(legacyModel.state.value.isReadOnly)

            val singleLine = prepareLineBoxSubmission("pwd", secretMode = false, multiline = false)!!
            val secretLine = prepareLineBoxSubmission("tok_old", secretMode = true, multiline = false)!!
            val multiLine = prepareLineBoxSubmission("echo 1\necho 2", secretMode = false, multiline = true)!!
            assertFalse(legacyModel.state.value.driving)
            assertFalse(canSendLineBoxPayload(multiLine, canSend = !legacyModel.state.value.isReadOnly, canSendMultiline = legacyModel.state.value.driving))
            assertFalse(legacyModel.sendLineBox(multiLine))
            assertTrue(legacyTransport.inputs.isEmpty())
            assertTrue(legacyTransport.keys.isEmpty())
            assertTrue(legacyModel.sendSavedCommand("ls -la", run = true))
            assertTrue(legacyModel.sendLineBox(singleLine))
            assertTrue(legacyModel.sendLineBox(secretLine))
            runCurrent()
            assertTrue(legacyTransport.keys.any { it.text == "ls -la" || "enter" in it.keys })
            assertTrue(legacyTransport.keys.any { it.text == "pwd" || "enter" in it.keys })
            assertTrue(legacyTransport.keys.any { it.text == "tok_old" || "enter" in it.keys })
            legacyJob.cancel()

            // 1b. Fitted terminal (Orca: online, not streaming, not driving, not read-only): blocks multi-line while allowing single-line and password.
            val fitTransport = FakeTerminal()
            fitTransport.features.value = setOf("terminal_stream", "terminal_control", "terminal_fit")
            val fitModel = TerminalViewModel(SessionKey("m-fit", "s-fit"), fitTransport, dispatcher)
            fitModel.grid(TerminalSize(44, 30))
            val fitJob = launch { fitModel.run() }
            runCurrent()
            fitTransport.events.emit(TerminalControlEvent("m-fit", "s-fit", "fitted", 44, 30))
            advanceTimeBy(300)
            runCurrent()
            assertTrue(fitModel.state.value.fitted)
            assertFalse(fitModel.state.value.driving)
            assertFalse(fitModel.state.value.isReadOnly)
            assertFalse(canSendLineBoxPayload(multiLine, canSend = !fitModel.state.value.isReadOnly, canSendMultiline = fitModel.state.value.driving))
            assertFalse(fitModel.sendLineBox(multiLine))
            assertTrue(fitTransport.inputs.isEmpty())
            assertTrue(fitTransport.keys.isEmpty())
            assertTrue(canSendLineBoxPayload(singleLine, canSend = !fitModel.state.value.isReadOnly, canSendMultiline = fitModel.state.value.driving))
            assertTrue(fitModel.sendLineBox(singleLine))
            assertTrue(canSendLineBoxPayload(secretLine, canSend = !fitModel.state.value.isReadOnly, canSendMultiline = fitModel.state.value.driving))
            assertTrue(fitModel.sendLineBox(secretLine))
            runCurrent()
            assertTrue(fitTransport.keys.any { it.text == "pwd" || "enter" in it.keys })
            assertTrue(fitTransport.keys.any { it.text == "tok_old" || "enter" in it.keys })
            fitJob.cancel()

            // 2. Streaming Hub: Watching, Busy, TakenOver, and Offline must all stay strictly read-only.
            val streamTransport = FakeTerminal()
            val streamModel = TerminalViewModel(
                SessionKey("m-new", "s-new"),
                streamTransport,
                dispatcher,
                MemoryTerminalPreferences(drive = false),
            )
            val streamJob = launch { streamModel.run() }
            runCurrent()
            streamModel.grid(TerminalSize(80, 24))
            advanceTimeBy(250)
            runCurrent()
            assertTrue(streamModel.state.value.streaming)
            assertTrue(streamModel.state.value.isReadOnly)
            assertFalse(streamModel.sendSavedCommand("ls", run = true))
            assertFalse(streamModel.sendLineBox(singleLine))

            // Busy blocks.
            streamModel.takeOver()
            runCurrent()
            streamTransport.events.emit(TerminalControlEvent("m-new", "s-new", "busy"))
            runCurrent()
            assertTrue(streamModel.state.value.isReadOnly)
            assertFalse(streamModel.sendLineBox(singleLine))

            // TakenOver blocks.
            streamModel.takeOver(force = true)
            runCurrent()
            streamTransport.events.emit(TerminalControlEvent("m-new", "s-new", "taken"))
            runCurrent()
            assertTrue(streamModel.state.value.isReadOnly)
            assertFalse(streamModel.sendSavedCommand("ls", run = false))

            // Offline blocks.
            streamTransport.connection.value = ConnectionState.Connecting
            runCurrent()
            assertTrue(streamModel.state.value.isReadOnly)
            assertFalse(streamModel.sendLineBox(singleLine))

            streamJob.cancel()
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test
    fun inverseCellInsideFindMatchUsesReadableDefaultForeground() {
        val defaultFg = 0xffe6e3da.toInt()
        val defaultBg = 0xff0e0f12.toInt()
        val resolve: (TermColor, Int) -> Int = { color, standard ->
            when (color) {
                TermColor.Standard -> standard
                is TermColor.Rgb -> (0xff shl 24) or (color.red shl 16) or (color.green shl 8) or color.blue
                is TermColor.Indexed -> standard
            }
        }
        // Outside find match, inverse swaps fg to bg as usual.
        assertEquals(
            defaultBg,
            TerminalCanvasView.resolveCellForegroundColor(
                styleFg = TermColor.Standard,
                styleBg = TermColor.Standard,
                inverse = true,
                inFindMatch = false,
                defaultFg = defaultFg,
                defaultBg = defaultBg,
                resolveColor = resolve,
            ),
        )
        // Inside find match, inverse cell keeps readable defaultFg instead of invisible background color.
        assertEquals(
            defaultFg,
            TerminalCanvasView.resolveCellForegroundColor(
                styleFg = TermColor.Standard,
                styleBg = TermColor.Standard,
                inverse = true,
                inFindMatch = true,
                defaultFg = defaultFg,
                defaultBg = defaultBg,
                resolveColor = resolve,
            ),
        )
    }
}
