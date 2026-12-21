package persona.feature.terminal

import android.content.ClipData
import android.content.ClipboardManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.os.Handler
import android.os.Looper
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowDialog
import org.robolectric.shadows.ShadowLooper
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalScreen
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryAction.TerminalFind
import persona.core.moduleapi.SecondaryAction.TerminalLineInput
import persona.core.moduleapi.SecondaryAction.TerminalSettings
import persona.core.moduleapi.SecondaryAction.TerminalShortcuts
import persona.core.moduleapi.SecondaryPlacementRegion
import java.io.File
import java.util.Base64

private class FakeEnhancementsTransport(
    private val sampleText: String = "$ git status\r\nOn branch main\r\nmodified: src/app.kt\r\nmodified: src/Terminal.kt\r\n$ npm test\r\nPASS src/app.test.ts\r\nPASS src/terminal.test.ts\r\n$ ",
    streaming: Boolean = true,
) : TerminalTransport {
    override val connection = MutableStateFlow(ConnectionState.Online)
    override val features = MutableStateFlow(
        if (streaming) setOf("terminal_stream", "terminal_control", "terminal_scroll", "terminal_click")
        else emptySet(),
    )
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
    val inputs = mutableListOf<String>()
    val legacyKeys = mutableListOf<Pair<List<String>, String>>()

    private val mainHandler = Handler(Looper.getMainLooper())
    private var seq = 0L

    override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean): Boolean {
        if ("terminal_stream" in features.value) {
            val frameSeq = ++seq
            mainHandler.post {
                if (size != null) {
                    events.tryEmit(TerminalControlEvent(key.machineId, key.sessionId, "active"))
                }
                events.tryEmit(
                    TerminalEvent(
                        machineId = key.machineId,
                        sessionId = key.sessionId,
                        epoch = "e$frameSeq",
                        seq = 1,
                        full = true,
                        cols = size?.cols ?: 60,
                        rows = size?.rows ?: 24,
                        data = Base64.getEncoder().encodeToString(sampleText.toByteArray()),
                    ),
                )
            }
            return true
        }
        return false
    }

    override fun unsubscribe(key: SessionKey) = Unit

    override fun input(
        key: SessionKey,
        text: String,
        size: TerminalSize?,
        scroll: Int,
        at: TerminalCellPosition?,
        click: TerminalCellPosition?,
    ): Boolean {
        if (text.isNotEmpty()) inputs += text
        if (size != null && "terminal_stream" in features.value) {
            val frameSeq = ++seq
            mainHandler.post {
                events.tryEmit(
                    TerminalEvent(
                        machineId = key.machineId,
                        sessionId = key.sessionId,
                        epoch = "e$frameSeq",
                        seq = 1,
                        full = true,
                        cols = size.cols,
                        rows = size.rows,
                        data = Base64.getEncoder().encodeToString(sampleText.toByteArray()),
                    ),
                )
            }
        }
        return true
    }

    override suspend fun screen(key: SessionKey): TerminalScreen = TerminalScreen(sampleText, status = "online")

    override suspend fun keys(key: SessionKey, keys: List<String>, text: String) {
        legacyKeys += keys to text
    }
}

private fun enhancementShotDir(): File = File(
    System.getProperty("persona.shots")
        ?: System.getenv("PERSONA_SHOTS")
        ?: "build/terminal-enhancements-shots",
).also { it.mkdirs() }

private fun writeShot(name: String, bitmap: Bitmap) {
    File(enhancementShotDir(), name).outputStream().use {
        check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
}

private fun mergeDialogShot(base: Bitmap, dialog: Bitmap?, bottomAligned: Boolean = true): Bitmap {
    if (dialog == null) return base
    val out = base.copy(Bitmap.Config.ARGB_8888, true)
    val canvas = Canvas(out)
    val fullWindow = dialog.width >= out.width - 4 && dialog.height >= out.height - 4
    if (!fullWindow) {
        val scrim = Paint().apply { color = 0x66000000 }
        canvas.drawRect(0f, 0f, out.width.toFloat(), out.height.toFloat(), scrim)
    }
    val left = ((out.width - dialog.width) / 2f).coerceAtLeast(0f)
    val top = if (fullWindow) 0f
    else if (bottomAligned) (out.height - dialog.height).coerceAtLeast(0).toFloat()
    else ((out.height - dialog.height) / 2f).coerceAtLeast(0f)
    canvas.drawBitmap(dialog, left, top, null)
    return out
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class TerminalEnhancementsEnglish360dpTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun settle() {
        repeat(6) {
            ShadowLooper.idleMainLooper()
            rule.mainClock.advanceTimeBy(250)
            Thread.sleep(15)
        }
        ShadowLooper.idleMainLooper()
        rule.mainClock.advanceTimeByFrame()
    }

    private fun terminalLayout(vararg choices: Pair<SecondaryAction, UIPlacementVisibility>): UIPlacementEditorState {
        val surface = SecondaryPlacementRegion.Terminal
        val binding = UIPlacementBinding(hosts = listOf("android"))
        val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), surface.region.id,
            entries = surface.actions.map { UIPlacementEntry(it.id, binding, it.defaultVisibility) }))
        val overrides = listOf(UIPlacementBucket(UIPlacementScope("android:compact"), surface.region.id,
            entries = choices.map { (action, visibility) -> UIPlacementEntry(action.id, visibility = visibility) }))
        return UIPlacementEditorState(UIPlacementSnapshot(UIPlacementLayout(baseline = baseline, overrides = overrides),
            UIPlacementRecommendation("example", baseline)), UIPlacementAccess.Ready)
    }

    @Test
    fun terminalLaunchersFollowOneChoiceAcrossKeyBarSheetAndOverflow() = checkTerminalLayout("default")

    @Test
    @Config(qualifiers = "en-w360dp-h780dp-xhdpi", fontScale = 2f)
    fun terminalLaunchersAtLargeText() = checkTerminalLayout("large")

    private fun checkTerminalLayout(size: String) {
        val source = MutableStateFlow(UIPlacementEditorState())
        val transport = FakeEnhancementsTransport()
        val model = TerminalViewModel(SessionKey("mac", "s1"), transport, preferences = MemoryTerminalPreferences(drive = true))
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("shot").background(PersonaTheme.palette.background)) {
                        TerminalPage(model, onBack = {}, sessionTitle = "Terminal", grab = null)
                    }
                }
            }
        }
        settle()
        val settings = rule.activity.getString(R.string.terminal_display_settings)
        val commands = rule.activity.getString(R.string.terminal_saved_commands_title)
        fun openOptions() {
            rule.onNodeWithContentDescription(settings).performClick()
            settle()
        }
        fun closeOptions() {
            ShadowDialog.getLatestDialog().onBackPressed()
            settle()
            rule.onNode(isDialog()).assertDoesNotExist()
        }
        fun noKeyBarTools() {
            rule.onNodeWithTag("terminal-keybar-find").assertDoesNotExist()
            rule.onNodeWithTag("terminal-keybar-line-box").assertDoesNotExist()
            rule.onNodeWithContentDescription(commands).assertDoesNotExist()
        }
        fun noSheetTools() {
            rule.onNodeWithTag("terminal-option-mouse-reporting").assertExists()
            rule.onNodeWithTag("terminal-option-find").assertDoesNotExist()
            rule.onNodeWithTag("terminal-option-line-box").assertDoesNotExist()
            rule.onNodeWithTag("terminal-option-saved-commands").assertDoesNotExist()
        }
        noKeyBarTools()
        for (appStyle in AppStyle.entries) for (night in listOf(false, true)) {
            style = appStyle
            dark = night
            settle()
            val name = "$size-${style.name.lowercase()}-${if (dark) "dark" else "light"}"
            val base = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            writeShot("terminal-keybar-$name.png", base)
            openOptions()
            noSheetTools()
            writeShot("terminal-display-$name.png", mergeDialogShot(base, rule.onNode(isDialog()).captureToImage().asAndroidBitmap()))
            closeOptions()
        }

        source.value = terminalLayout(TerminalFind to Pinned, TerminalLineInput to Pinned, TerminalShortcuts to Pinned)
        settle()
        rule.onNodeWithTag("terminal-keybar-find").assertExists()
        rule.onNodeWithTag("terminal-keybar-line-box").assertExists()
        rule.onNodeWithContentDescription(commands).assertExists()
        openOptions()
        noSheetTools()
        source.value = terminalLayout(TerminalFind to More, TerminalLineInput to More, TerminalShortcuts to More)
        settle()
        rule.onNodeWithTag("terminal-option-line-box").assertExists()
        rule.onNodeWithTag("terminal-option-saved-commands").assertExists()
        rule.onNodeWithTag("terminal-option-find").performSemanticsAction(SemanticsActions.OnClick)
        settle()
        rule.onNodeWithTag("terminal-find-close").performClick()
        settle()
        noKeyBarTools()

        source.value = terminalLayout()
        settle()
        noKeyBarTools()
        openOptions()
        noSheetTools()

        // Hiding Display while it is open moves More to the pane menu without leaving a second launcher.
        source.value = terminalLayout(TerminalSettings to Hidden, TerminalLineInput to More)
        settle()
        rule.onNode(isDialog()).assertDoesNotExist()
        openOptions()
        rule.onNodeWithText("Find").assertDoesNotExist()
        rule.onNodeWithText(commands).assertDoesNotExist()
        rule.onNodeWithText("Line input").performClick()
        settle()
        rule.onNodeWithTag("terminal-line-box").assertExists()
        assertTrue(transport.inputs.isEmpty())
    }

    @Test
    fun defaultKeyBarStillSendsKeysAndConfirmsMultilinePasteWithoutEnter() {
        val transport = FakeEnhancementsTransport()
        val model = TerminalViewModel(SessionKey("mac", "s1"), transport, preferences = MemoryTerminalPreferences(drive = true))
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                TerminalPage(model, onBack = {}, sessionTitle = "Terminal", grab = null)
            }
        }
        settle()
        rule.onNodeWithContentDescription("Ctrl").assertIsEnabled()
        rule.onNodeWithContentDescription(rule.activity.getString(R.string.terminal_keyboard_show_description)).assertExists()
        rule.onNodeWithText("Esc").performClick()
        val clipboard = rule.activity.getSystemService(ClipboardManager::class.java)
        clipboard.setPrimaryClip(ClipData.newPlainText("text", "pwd\n"))
        rule.onNodeWithText("Paste").performSemanticsAction(SemanticsActions.OnClick)
        settle()
        assertEquals(listOf("\u001b", "pwd"), transport.inputs)
        clipboard.setPrimaryClip(ClipData.newPlainText("text", "pwd\nls\n"))
        rule.onNodeWithText("Paste").performSemanticsAction(SemanticsActions.OnClick)
        settle()
        rule.onNodeWithText("Paste several lines?").assertExists()
        assertEquals(listOf("\u001b", "pwd"), transport.inputs)
        rule.onNode(hasText("Paste") and hasAnyAncestor(isDialog())).performClick()
        settle()
        assertEquals(listOf("\u001b", "pwd", "\u001b[200~pwd\rls\u001b[201~"), transport.inputs)
    }

    @Test
    fun findBarLineBoxPasswordReadOnlyShortcutsAndOptionsEn360dp() {
        val transport = FakeEnhancementsTransport()
        val prefs = MemoryTerminalPreferences(drive = true)
        val model = TerminalViewModel(SessionKey("mac", "s1"), transport, preferences = prefs)
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        rule.mainClock.autoAdvance = false

        val source = MutableStateFlow(terminalLayout(TerminalFind to Pinned, TerminalLineInput to Pinned, TerminalShortcuts to More))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        TerminalPage(model, onBack = {}, sessionTitle = "Terminal", grab = null)
                    }
                }
            }
        }
        settle()

        // 1. Inline FindBar: search, step next/prev, case toggle, clear, capture Glass light & Brief dark.
        rule.onNodeWithTag("terminal-keybar-find").performClick()
        settle()
        rule.onNodeWithTag("terminal-find-bar").assertIsDisplayed()
        rule.onNodeWithTag("terminal-find-input").performTextInput("pass")
        settle()
        rule.onNodeWithTag("terminal-find-count").assertIsDisplayed()
        rule.onNodeWithText("1/2").assertIsDisplayed()
        rule.onNodeWithTag("terminal-find-next").performClick()
        settle()
        rule.onNodeWithText("2/2").assertIsDisplayed()
        writeShot("terminal-find-en-glass-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Case sensitive toggle: "pass" has 0 exact matches (buffer has "PASS").
        rule.onNodeWithTag("terminal-find-case").performClick()
        settle()
        rule.onNodeWithText("No results").assertIsDisplayed()
        rule.onNodeWithTag("terminal-find-clear").performClick()
        settle()
        rule.onNodeWithTag("terminal-find-close").performClick()
        settle()

        // 2. LineBox: normal send + password mode (masks, sends, clears & closes) + read-only guard.
        rule.onNodeWithTag("terminal-keybar-line-box").performClick()
        settle()
        rule.onNodeWithTag("terminal-line-box").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNode(hasSetTextAction()).performTextInput("echo hi")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()
        writeShot("terminal-linebox-en-glass-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Switch to Password mode -> existing plain draft MUST be cleared immediately (Send disabled until fresh secret is typed).
        rule.runOnIdle {
            dark = true
            style = AppStyle.Brief
        }
        settle()
        rule.onNodeWithTag("terminal-line-box-password-toggle").performClick()
        settle()
        rule.onNodeWithText("Password input").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNode(hasSetTextAction()).performTextInput("s3cret")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()
        writeShot("terminal-password-en-brief-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Submit secret line -> sent with Enter, cleared & closed.
        transport.inputs.clear()
        rule.onNodeWithTag("terminal-line-box-send").performClick()
        settle()
        assertEquals(listOf("s3cret", "\r"), transport.inputs)

        // Read-only mode disables LineBox sending.
        model.watch()
        settle()
        rule.onNodeWithTag("terminal-keybar-line-box").performClick()
        settle()
        rule.onNodeWithText("Read-only mode: take over the terminal to send input.").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNodeWithTag("terminal-line-box-close").performClick()
        settle()

        // Re-take control for options & light terminal preview in Board style.
        model.takeOver()
        settle()
        dark = false
        style = AppStyle.Board
        model.setThemeMode(TerminalThemeMode.Light)
        model.setCursorStyle(TerminalCursorStyle.Underline)
        model.setCursorBlink(true)
        model.setMouseReporting(false)
        settle()
        writeShot("terminal-light-canvas-en-board-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Open Display options sheet (warm-up once for Robolectric ModalBottomSheet).
        val settingsDesc = rule.activity.getString(R.string.terminal_display_settings)
        rule.onNodeWithContentDescription(settingsDesc).performClick()
        settle()
        rule.activity.onBackPressedDispatcher.onBackPressed()
        settle()
        rule.onNodeWithContentDescription(settingsDesc).performClick()
        settle()
        rule.onNodeWithText("Terminal theme").assertIsDisplayed()
        rule.onNodeWithText("Dark").assertIsDisplayed()
        rule.onNodeWithText("Light").assertIsDisplayed()
        rule.onNodeWithText("Follow app").assertIsDisplayed()
        rule.onNodeWithText("Block").assertIsDisplayed()
        rule.onNodeWithText("Underline").assertIsDisplayed()
        rule.onNodeWithText("Bar").assertIsDisplayed()
        writeShot(
            "terminal-options-en-board-light.png",
            mergeDialogShot(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
            ),
        )
        // Open Saved commands directly from the Display sheet row so Display closes cleanly first.
        rule.onNodeWithTag("terminal-option-saved-commands").performClick()
        settle()
        rule.onAllNodesWithText("Saved commands").onFirst().assertIsDisplayed()
        writeShot(
            "terminal-shortcuts-en-board-light.png",
            mergeDialogShot(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
            ),
        )
        // Enter Edit mode and verify explicit Edit / Reorder / Delete actions + edit-mode copy on 360dp.
        rule.onNodeWithTag("saved-commands-manage-toggle").performClick()
        settle()
        rule.onNodeWithText("Stored only on this device. Edit, reorder, delete commands, or reset defaults.").assertIsDisplayed()
        rule.onAllNodesWithText("git status").onFirst().assertIsDisplayed()
        writeShot(
            "terminal-shortcuts-edit-en-board-light.png",
            mergeDialogShot(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
            ),
        )
        // Leave Edit mode and run one command with Enter.
        rule.onNodeWithTag("saved-commands-manage-toggle").performClick()
        settle()
        transport.inputs.clear()
        rule.onNodeWithContentDescription("Run git status").performClick()
        settle()
        assertEquals(listOf("git status", "\r"), transport.inputs)
    }

    @Test
    fun canvasDefersFindScrollUntilLayoutIsReady() {
        val view = TerminalCanvasView(rule.activity, 0xffe6e3da.toInt(), 0xff0e0f12.toInt())
        val manyLines = (0 until 60).joinToString("\n") { i -> if (i == 3) "TARGET_LINE_3" else "line $i" }
        val rows = persona.core.terminal.TerminalGrid.rows(manyLines)
        val uiState = TerminalUiState(lines = rows, cols = 40, rows = rows.size, loaded = true, online = true)
        val match = TerminalFindMatch(row = 3, startCol = 0, endColExclusive = 13)
        val highlights = TerminalFindHighlights(matches = listOf(match), activeIndex = 0, revision = 1)

        // Before layout (height == 0), follow rests at the bottom of the 60-line buffer and pending find scroll must NOT be discarded.
        view.render(uiState, wrap = true, fg = 0xffe6e3da.toInt(), bg = 0xff0e0f12.toInt(), highlights = highlights)
        val preLayoutOffset = view.currentOffsetY
        assertTrue("Expected pre-layout watching offset near bottom, was $preLayoutOffset", preLayoutOffset > 500f)

        // Once measured & laid out with a 300px viewport, pending find scroll executes automatically to scroll up to row 3.
        view.layout(0, 0, 400, 300)
        assertTrue(
            "Expected canvas to scroll up toward matched row 3 after layout, offsetY=${view.currentOffsetY} (preLayout=$preLayoutOffset)",
            view.currentOffsetY < 200f,
        )
    }

    @Test
    fun lineBoxNonStreamingDisablesMultilineAndAllowsSingleLineAndSecretEn360dp() {
        val transport = FakeEnhancementsTransport(streaming = false)
        val prefs = MemoryTerminalPreferences(drive = false)
        val model = TerminalViewModel(SessionKey("mac", "s-legacy"), transport, preferences = prefs)
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        rule.mainClock.autoAdvance = false

        val source = MutableStateFlow(terminalLayout(TerminalLineInput to Pinned))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        TerminalPage(model, onBack = {}, sessionTitle = "Terminal", grab = null)
                    }
                }
            }
        }
        settle()
        assertFalse(model.state.value.isReadOnly)
        assertFalse(model.state.value.driving)

        // Open LineBox on legacy non-streaming hub: Multi-line toggle is disabled and hint explains why.
        rule.onNodeWithTag("terminal-keybar-line-box").performClick()
        settle()
        rule.onNodeWithTag("terminal-line-box").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-multiline-toggle").assertIsDisplayed().assertIsNotEnabled()
        rule.onNodeWithText("Take over the terminal to paste multiple lines safely.").assertIsDisplayed()
        writeShot("terminal-linebox-nonstreaming-en-glass-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
        rule.runOnIdle {
            dark = true
            style = AppStyle.Brief
        }
        settle()
        writeShot("terminal-linebox-nonstreaming-en-brief-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Pasting multi-line text into single-line box keeps draft, disables Send, and shows hint.
        rule.onNode(hasSetTextAction()).performTextInput("echo 1\necho 2")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNodeWithText("Take over the terminal to paste multiple lines safely.").assertIsDisplayed()
        rule.onNodeWithText("echo 1\necho 2").assertIsDisplayed()

        // Replacing with single-line text sends normally via /keys.
        rule.onNode(hasSetTextAction()).performTextReplacement("pwd")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()
        rule.onNodeWithTag("terminal-line-box-send").performClick()
        settle()
        assertTrue(transport.legacyKeys.any { (_, text) -> text == "pwd" })
        assertTrue(transport.legacyKeys.any { (keys, _) -> "enter" in keys })

        // Password mode also sends normally via /keys on non-streaming hub.
        transport.legacyKeys.clear()
        rule.onNodeWithTag("terminal-line-box-password-toggle").performClick()
        settle()
        rule.onNodeWithText("Password input").assertIsDisplayed()
        rule.onNode(hasSetTextAction()).performTextInput("s3cret")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()
        rule.onNodeWithTag("terminal-line-box-send").performClick()
        settle()
        assertTrue(transport.legacyKeys.any { (_, text) -> text == "s3cret" })
        assertTrue(transport.legacyKeys.any { (keys, _) -> "enter" in keys })
    }

    @Test
    fun lineBoxPreservesMultilineDraftOnDrivingLossAndRecoversEn360dp() {
        val transport = FakeEnhancementsTransport(streaming = true)
        val prefs = MemoryTerminalPreferences(drive = true)
        val model = TerminalViewModel(SessionKey("mac", "s-fit"), transport, preferences = prefs)
        var dark by mutableStateOf(false)
        rule.mainClock.autoAdvance = false

        val source = MutableStateFlow(terminalLayout(TerminalLineInput to Pinned))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides source) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        TerminalPage(model, onBack = {}, sessionTitle = "Terminal", grab = null)
                    }
                }
            }
        }
        settle()
        assertTrue(model.state.value.driving)

        // Start in driving mode, switch to multi-line, and compose a multi-line draft.
        rule.onNodeWithTag("terminal-keybar-line-box").performClick()
        settle()
        rule.onNodeWithTag("terminal-line-box-multiline-toggle").assertIsEnabled().performClick()
        settle()
        rule.onNode(hasSetTextAction()).performTextInput("echo 1\necho 2")
        settle()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()

        // Degrade at runtime to fitted (non-driving, non-read-only): draft stays intact, Send disables, hint displays.
        transport.events.tryEmit(TerminalControlEvent("mac", "s-fit", "fitted", 44, 30))
        settle()
        assertTrue(model.state.value.fitted)
        assertFalse(model.state.value.driving)
        assertFalse(model.state.value.isReadOnly)
        rule.onNodeWithText("echo 1\necho 2").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNodeWithText("Take over the terminal to paste multiple lines safely.").assertIsDisplayed()
        writeShot("terminal-linebox-degraded-en-glass-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        rule.runOnIdle {
            dark = true
        }
        settle()
        writeShot("terminal-linebox-degraded-en-glass-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // Leaving multi-line mode while draft still contains a newline keeps draft, keeps Send disabled, and disables re-entering multi-line.
        rule.onNodeWithTag("terminal-line-box-multiline-toggle").performClick()
        settle()
        rule.onNodeWithText("echo 1\necho 2").assertIsDisplayed()
        rule.onNodeWithTag("terminal-line-box-send").assertIsNotEnabled()
        rule.onNodeWithTag("terminal-line-box-multiline-toggle").assertIsNotEnabled()

        // Restoring driving re-enables multi-line toggle and Send, and submits the preserved multi-line draft atomically.
        transport.inputs.clear()
        transport.events.tryEmit(TerminalControlEvent("mac", "s-fit", "active"))
        settle()
        assertTrue(model.state.value.driving)
        rule.onNodeWithTag("terminal-line-box-multiline-toggle").assertIsEnabled()
        rule.onNodeWithTag("terminal-line-box-send").assertIsEnabled()
        rule.onNodeWithTag("terminal-line-box-send").performClick()
        settle()
        assertEquals(listOf("\u001b[200~echo 1\recho 2\u001b[201~", "\r"), transport.inputs)
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
class TerminalEnhancementsChinese360dpTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun settle() {
        repeat(6) {
            ShadowLooper.idleMainLooper()
            rule.mainClock.advanceTimeBy(250)
            Thread.sleep(15)
        }
        ShadowLooper.idleMainLooper()
        rule.mainClock.advanceTimeByFrame()
    }

    @Test
    fun renderFindBarLineBoxLightTerminalAndShortcutsZh360dp() {
        val transport = FakeEnhancementsTransport()
        val prefs = MemoryTerminalPreferences(drive = true, themeMode = TerminalThemeMode.Light, cursorStyle = TerminalCursorStyle.Bar)
        val model = TerminalViewModel(SessionKey("mac", "s1"), transport, preferences = prefs)
        var dark by mutableStateOf(true)
        var style by mutableStateOf(AppStyle.Glass)
        rule.mainClock.autoAdvance = false

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    TerminalPage(
                        model = model,
                        onBack = {},
                        sessionTitle = "开发终端",
                        grab = null,
                        initialFindOpen = true,
                        initialFindQuery = "src",
                        initialLineBoxOpen = true,
                    )
                }
            }
        }
        settle()
        rule.onNodeWithText("1/4").assertIsDisplayed()
        writeShot("terminal-find-linebox-zh-glass-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        rule.runOnIdle {
            dark = false
            style = AppStyle.Brief
        }
        settle()
        rule.onNodeWithTag("terminal-line-box-password-toggle").performClick()
        settle()
        rule.onNodeWithText("密码输入").assertIsDisplayed()
        writeShot("terminal-password-lightcanvas-zh-brief-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
class TerminalEnhancementsJapanese360dpTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun settle() {
        repeat(6) {
            ShadowLooper.idleMainLooper()
            rule.mainClock.advanceTimeBy(250)
            Thread.sleep(15)
        }
        ShadowLooper.idleMainLooper()
        rule.mainClock.advanceTimeByFrame()
    }

    @Test
    fun renderFindBarLineBoxAndOptionsJa360dp() {
        val transport = FakeEnhancementsTransport()
        val prefs = MemoryTerminalPreferences(drive = true, themeMode = TerminalThemeMode.FollowApp, cursorStyle = TerminalCursorStyle.Underline)
        val model = TerminalViewModel(SessionKey("mac", "s1"), transport, preferences = prefs)
        var dark by mutableStateOf(true)
        var style by mutableStateOf(AppStyle.Board)
        rule.mainClock.autoAdvance = false

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    TerminalPage(
                        model = model,
                        onBack = {},
                        sessionTitle = "ターミナル",
                        grab = null,
                        initialFindOpen = true,
                        initialFindQuery = "PASS",
                        initialLineBoxOpen = true,
                        initialLineBoxSecret = true,
                    )
                }
            }
        }
        settle()
        rule.onNodeWithText("1/2").assertIsDisplayed()
        writeShot("terminal-find-password-ja-board-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        dark = false
        style = AppStyle.Glass
        settle()
        writeShot("terminal-followapp-light-ja-glass-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }
}
