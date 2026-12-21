package persona.feature.terminal

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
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
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalCellPosition
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.TerminalScreen
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

private class FakeHomeTerminalTransport : TerminalTransport {
    override val connection = MutableStateFlow(ConnectionState.Online)
    override val features = MutableStateFlow(emptySet<String>())
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
    val typedText = mutableListOf<String>()
    val sentKeys = mutableListOf<String>()

    override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean): Boolean = false
    override fun unsubscribe(key: SessionKey) = Unit
    override fun input(
        key: SessionKey,
        text: String,
        size: TerminalSize?,
        scroll: Int,
        at: TerminalCellPosition?,
        click: TerminalCellPosition?,
    ): Boolean {
        if (text.isNotEmpty()) typedText += text
        return true
    }

    override suspend fun screen(key: SessionKey): TerminalScreen =
        TerminalScreen(
            text = "dev@studio-mac ~ % ls -la\nREADME.md  docs  server  android\ndev@studio-mac ~ % ",
            status = "online",
        )

    override suspend fun keys(key: SessionKey, keys: List<String>, text: String) {
        if (text.isNotEmpty()) typedText += text
        sentKeys += keys
    }
}

private class TestNavigator : Navigator {
    val navigated = mutableListOf<NavKey>()
    override fun navigate(key: NavKey) { navigated += key }
    override fun back() = Unit
    override fun selectTab(tab: AppTab) = Unit
}

private fun sampleHomeListing() = PanesResponse(
    hosts = listOf(
        PaneHost(
            kind = "herdr",
            stream = true,
            control = true,
            newTab = true,
            abilities = PaneAbilities(rename = true, closePane = true, closeTab = true, homeSpace = true),
            workspaces = listOf(
                PaneSpace(id = "w-home", label = "Persona ~/", number = 1, role = "home"),
                PaneSpace(id = "w-tilde", label = "~", number = 2, cwd = "/Users/dev"),
                PaneSpace(id = "w-app", label = "persona", number = 3, cwd = "/Users/dev/persona", branch = "main"),
            ),
            tabs = listOf(
                PaneTab(id = "w-home:t1", workspaceId = "w-home", label = "shell", number = 1),
                PaneTab(id = "w-home:t2", workspaceId = "w-home", label = "dev-server", number = 2),
                PaneTab(id = "w-tilde:t1", workspaceId = "w-tilde", label = "notes", number = 1),
                PaneTab(id = "w-app:t1", workspaceId = "w-app", label = "agent", number = 1),
            ),
            panes = listOf(
                PaneItem("w-home:p1", "pane:w-home:p1", "w-home:t1", "w-home", title = "zsh", foreground = "zsh", cwd = "/Users/dev"),
                PaneItem("w-home:p2", "pane:w-home:p2", "w-home:t2", "w-home", title = "npm", foreground = "npm", cwd = "/Users/dev/app"),
                PaneItem("w-tilde:p1", "pane:w-tilde:p1", "w-tilde:t1", "w-tilde", title = "zsh", foreground = "zsh", cwd = "/Users/dev"),
                PaneItem("w-app:p1", "pane:w-app:p1", "w-app:t1", "w-app", agent = "claude", status = "working", title = "Review PR", cwd = "/Users/dev/persona", sessionId = "s-1"),
            ),
        ),
    ),
)

private fun sampleOutdatedListing() = PanesResponse(
    hosts = listOf(
        PaneHost(
            kind = "herdr",
            stream = true,
            control = true,
            newTab = true,
            abilities = PaneAbilities(rename = true, closeTab = true, homeSpace = false),
        ),
    ),
)

private fun saveShot(dir: File, name: String, bitmap: Bitmap) {
    dir.mkdirs()
    File(dir, name).outputStream().use {
        check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
}

private fun shotDir(): File = File(
    System.getProperty("persona.shots")
        ?: System.getenv("PERSONA_SHOTS")
        ?: "build/home-terminal-shots",
)

private fun captureShotWithDialog(
    base: Bitmap,
    dialog: Bitmap?,
    bottomAligned: Boolean = false,
): Bitmap {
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
class HomeTerminalEnglish360dpTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Test fun myTerminalsGroupCommandsCloseConfirmAndOutdatedEnLight() {
        val listing = sampleHomeListing()
        val panes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override val homeSpaceAvailable = MutableStateFlow(true)
            override fun supportsHomeSpace(machineId: String) = true
            override suspend fun panes(machineId: String) =
                if (machineId == "old-box") sampleOutdatedListing() else listing
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
            override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?) =
                NewPaneTab("w-home:p1", "pane:w-home:p1", "w-home:t1")
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(
                listOf(
                    Machine("studio", "Studio Mac", online = true, home = "/Users/dev"),
                    Machine("old-box", "Build Box", online = true, home = "/home/dev"),
                ),
            )
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val navigator = TestNavigator()
        val transport = FakeHomeTerminalTransport()
        val prefs = MemoryTerminalPreferences(
            homeRecency = HomeTerminalRecency(order = listOf("studio"), pane = mapOf("studio" to "pane:w-home:p1")),
        )

        var mode by mutableStateOf("panes")
        val panesVm = TerminalPanesViewModel(panes, sessions)
        val homeVm = HomeTerminalViewModel(panes, sessions, prefs, initialMachineId = "studio", initialTerminalId = "pane:w-home:p1")
        val outdatedVm = HomeTerminalViewModel(panes, sessions, prefs, initialMachineId = "old-box")

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    when (mode) {
                        "panes" -> TerminalPanesScreen(panesVm, navigator)
                        "home" -> HomeTerminalScreen(homeVm, navigator, transportFor = { transport }, preferencesForTerminal = { prefs })
                        "outdated" -> HomeTerminalScreen(outdatedVm, navigator, transportFor = { transport }, preferencesForTerminal = { prefs })
                    }
                }
            }
        }

        // 1. My terminals group on TerminalPanesScreen (360dp EN light)
        panesVm.refresh()
        rule.waitForIdle()
        rule.onNodeWithText("My terminals").assertIsDisplayed()
        // Raw node label "Persona ~/" must NEVER be exposed; ordinary "~" workspace stays intact!
        assertTrue(rule.onAllNodesWithText("Persona ~/").fetchSemanticsNodes().isEmpty())
        rule.onNodeWithText("~").assertIsDisplayed()
        saveShot(shotDir(), "my-terminals-panes-en-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // 2. HomeTerminalScreen + Saved Commands sheet + typing without Enter (360dp EN light)
        mode = "home"
        homeVm.refresh()
        rule.waitForIdle()
        rule.onNodeWithTag("my-terminals-shell-w-home:t1").assertIsDisplayed()
        rule.onNodeWithTag("my-terminals-shell-w-home:t2").assertIsDisplayed()
        // Open Saved commands sheet (warm-up pass once for Robolectric ModalBottomSheet positioning)
        val commandsDesc = rule.activity.getString(R.string.terminal_saved_commands_title)
        rule.onNodeWithContentDescription(commandsDesc).performClick()
        rule.waitForIdle()
        rule.activity.onBackPressedDispatcher.onBackPressed()
        rule.waitForIdle()
        rule.onNodeWithContentDescription(commandsDesc).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Saved commands").onFirst().assertIsDisplayed()
        rule.onNodeWithText("git status").assertIsDisplayed()
        saveShot(
            shotDir(),
            "home-terminal-commands-en-light.png",
            captureShotWithDialog(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
                bottomAligned = true,
            ),
        )

        // Clicking a saved command types text WITHOUT pressing Enter
        rule.onNodeWithText("git status").performClick()
        rule.waitForIdle()
        assertEquals(listOf("git status"), transport.typedText)
        assertFalse(transport.typedText.any { '\n' in it || '\r' in it })
        assertTrue(transport.sentKeys.isEmpty())

        // 3. Running non-shell program ("npm") in tab 2 triggers close confirmation dialog
        rule.onNodeWithTag("my-terminals-shell-w-home:t2").performClick()
        rule.waitForIdle()
        // Tap active tab to open its menu
        rule.onNodeWithTag("my-terminals-shell-w-home:t2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText(rule.activity.getString(R.string.terminal_panes_close_tab)).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("npm is still running in this tab. Closing the tab stops it.").assertIsDisplayed()
        saveShot(
            shotDir(),
            "home-terminal-tab-confirm-en-light.png",
            captureShotWithDialog(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
                bottomAligned = false,
            ),
        )
        rule.activity.onBackPressedDispatcher.onBackPressed()
        rule.waitForIdle()

        // 4. Outdated node degraded state in plain everyday language (zero HTTP codes / jargon)
        mode = "outdated"
        outdatedVm.refresh()
        rule.waitForIdle()
        rule.onNodeWithText("Update Persona on Build Box").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("409", substring = true).fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithText("node_outdated", substring = true).fetchSemanticsNodes().isEmpty())
        saveShot(shotDir(), "home-terminal-outdated-en-light.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
class HomeTerminalChineseDark360dpTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Test fun myTerminalsCommandsAndOfflineDegradedZhDark() {
        val listing = sampleHomeListing()
        val panes = object : TerminalPanes {
            override val available = MutableStateFlow(true)
            override val homeSpaceAvailable = MutableStateFlow(true)
            override fun supportsHomeSpace(machineId: String) = true
            override suspend fun panes(machineId: String) = listing
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")
            override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?) =
                NewPaneTab("w-home:p1", "pane:w-home:p1", "w-home:t1")
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(
                listOf(
                    Machine("studio", "Studio Mac", online = true, home = "/Users/dev"),
                    Machine("laptop", "Work Laptop", online = false, home = "/Users/dev"),
                ),
            )
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val navigator = TestNavigator()
        val transport = FakeHomeTerminalTransport()
        val prefs = MemoryTerminalPreferences(
            homeRecency = HomeTerminalRecency(order = listOf("laptop", "studio"), pane = mapOf("laptop" to "pane:w-home:p1")),
        )

        var mode by mutableStateOf("panes")
        val panesVm = TerminalPanesViewModel(panes, sessions)
        val offlineVm = HomeTerminalViewModel(panes, sessions, prefs)
        val homeVm = HomeTerminalViewModel(panes, sessions, prefs, initialMachineId = "studio", initialTerminalId = "pane:w-home:p1")

        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    when (mode) {
                        "panes" -> TerminalPanesScreen(panesVm, navigator)
                        "home" -> HomeTerminalScreen(homeVm, navigator, transportFor = { transport }, preferencesForTerminal = { prefs })
                        "offline" -> HomeTerminalScreen(offlineVm, navigator, transportFor = { transport }, preferencesForTerminal = { prefs })
                    }
                }
            }
        }

        // 1. My terminals group on TerminalPanesScreen (360dp ZH dark)
        panesVm.refresh()
        rule.waitForIdle()
        rule.onNodeWithText("我的终端").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Persona ~/").fetchSemanticsNodes().isEmpty())
        saveShot(shotDir(), "my-terminals-panes-zh-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())

        // 2. HomeTerminalScreen + Saved commands (360dp ZH dark)
        mode = "home"
        homeVm.refresh()
        rule.waitForIdle()
        val commandsDesc = rule.activity.getString(R.string.terminal_saved_commands_title)
        rule.onNodeWithContentDescription(commandsDesc).performClick()
        rule.waitForIdle()
        rule.activity.onBackPressedDispatcher.onBackPressed()
        rule.waitForIdle()
        rule.onNodeWithContentDescription(commandsDesc).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("常用命令").onLast().assertIsDisplayed()
        rule.onNodeWithText("git status").assertIsDisplayed()
        saveShot(
            shotDir(),
            "home-terminal-commands-zh-dark.png",
            captureShotWithDialog(
                rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap(),
                rule.onNode(isDialog()).captureToImage().asAndroidBitmap(),
                bottomAligned = true,
            ),
        )
        rule.activity.onBackPressedDispatcher.onBackPressed()
        rule.waitForIdle()

        // 3. Offline remembered computer stays on offline state — NEVER silently jumps to online Studio Mac!
        mode = "offline"
        offlineVm.refresh()
        rule.waitForIdle()
        rule.onNodeWithText("Work Laptop 已离线").assertIsDisplayed()
        saveShot(shotDir(), "home-terminal-offline-zh-dark.png", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
    }
}
