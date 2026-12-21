package persona.feature.terminal

import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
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
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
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
import persona.core.navigation.PendingPaste
import persona.core.navigation.PendingTerminalPaste
import java.io.File

private class PasteFakeTransport : TerminalTransport {
    override val connection = MutableStateFlow(ConnectionState.Online)
    override val features = MutableStateFlow(setOf("terminal_stream", "terminal_control"))
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
    val typedText = mutableListOf<String>()
    val sentKeys = mutableListOf<String>()

    override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean): Boolean {
        events.tryEmit(TerminalControlEvent(key.machineId, key.sessionId, "active"))
        return true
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
        if (text.isNotEmpty()) typedText += text
        return true
    }

    override suspend fun screen(key: SessionKey): TerminalScreen =
        TerminalScreen(text = "dev@mac ~ % ", status = "online")

    override suspend fun keys(key: SessionKey, keys: List<String>, text: String) {
        if (text.isNotEmpty()) typedText += text
        sentKeys += keys
    }
}

private class PasteFakeSessions(machinesList: List<Machine>) : SessionsRepository {
    override val sessions = MutableStateFlow<List<Session>>(emptyList())
    override val machines = MutableStateFlow(machinesList)
    override suspend fun refresh() = Unit
}

private class PasteFakePanes(private val listing: PanesResponse) : TerminalPanes {
    override val available = MutableStateFlow(true)
    override val homeSpaceAvailable = MutableStateFlow(true)
    override fun supportsHomeSpace(machineId: String) = true
    override fun canWrite(machineId: String) = true
    override suspend fun panes(machineId: String) = listing
    override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) =
        NewPaneTab("w-home:p9", "pane:w-home:p9", "w-home:t9")
}

private class PasteTestNav : Navigator {
    override fun navigate(key: NavKey) = Unit
    override fun back() = Unit
    override fun selectTab(tab: AppTab) = Unit
}

private fun listingWithForeground(foreground: String): PanesResponse = PanesResponse(
    hosts = listOf(
        PaneHost(
            kind = "herdr",
            stream = true,
            control = true,
            newTab = true,
            abilities = PaneAbilities(rename = true, closePane = true, closeTab = true, homeSpace = true),
            workspaces = listOf(PaneSpace(id = "w-home", label = "Persona ~/", number = 1, role = "home")),
            tabs = listOf(PaneTab(id = "w-home:t1", workspaceId = "w-home", label = "shell", number = 1)),
            panes = listOf(
                PaneItem(
                    pane = "w-home:p1",
                    terminal = "pane:w-home:p1",
                    tabId = "w-home:t1",
                    workspaceId = "w-home",
                    title = "zsh",
                    foreground = foreground,
                ),
            ),
        ),
    ),
)

private fun terminalShotDir(): File = File(
    System.getProperty("persona.shots")
        ?: System.getenv("PERSONA_SHOTS")
        ?: "build/put-in-terminal-shell-shots",
).also { it.mkdirs() }

private fun writeTerminalShot(dir: File, name: String, bmp: Bitmap) {
    File(dir, name).outputStream().use {
        check(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class PendingPasteUiAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Before
    fun setUp() {
        PendingTerminalPaste.clear()
    }

    @After
    fun tearDown() {
        PendingTerminalPaste.clear()
    }

    @Test
    fun unsafeForegroundCopiesToClipboardAndShowsFallbackBanner() {
        val transport = PasteFakeTransport()
        val sessions = PasteFakeSessions(listOf(Machine("mac", "Studio Mac", online = true)))
        val panes = PasteFakePanes(listingWithForeground("vim"))
        val model = HomeTerminalViewModel(
            panes = panes,
            sessions = sessions,
            preferences = MemoryTerminalPreferences(drive = true),
            initialMachineId = "mac",
            initialTerminalId = "pane:w-home:p1",
        )
        PendingTerminalPaste.set(
            PendingPaste(
                machineId = "mac",
                terminalId = "pane:w-home:p1",
                text = "git status",
                lines = 1,
                computerName = "Studio Mac",
                fresh = false,
            ),
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                HomeTerminalScreen(
                    model = model,
                    navigator = PasteTestNav(),
                    transportFor = { transport },
                    preferencesForTerminal = { MemoryTerminalPreferences(drive = true) },
                )
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("home-terminal-paste-banner").fetchSemanticsNodes().size == 1 }
        rule.onNodeWithTag("home-terminal-paste-copy").assertIsDisplayed()
        // Never typed into vim and never pressed Enter.
        assertTrue(transport.typedText.isEmpty())
        assertTrue(transport.sentKeys.isEmpty())
        assertNull(PendingTerminalPaste.current.value)

        // Copied to clipboard as fallback.
        val clipboard = ApplicationProvider.getApplicationContext<Context>().getSystemService(ClipboardManager::class.java)
        assertEquals("git status", clipboard.primaryClip?.getItemAt(0)?.text?.toString())
    }

    @Test
    fun shots360dpZhAllStylesLightAndDark() {
        captureTerminalBannerShots(localeTag = "zh")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun shots360dpEnAllStylesLightAndDark() {
        captureTerminalBannerShots(localeTag = "en")
    }

    private fun captureTerminalBannerShots(localeTag: String) {
        val transport = PasteFakeTransport()
        val sessions = PasteFakeSessions(listOf(Machine("mac", "Studio Mac", online = true)))
        val panes = PasteFakePanes(listingWithForeground("zsh"))
        val model = HomeTerminalViewModel(
            panes = panes,
            sessions = sessions,
            preferences = MemoryTerminalPreferences(drive = true),
            initialMachineId = "mac",
            initialTerminalId = "pane:w-home:p1",
        )
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        val banner = if (localeTag == "zh") {
            HomePendingPasteBanner.Pasted("已填入 Studio Mac 上的 shell，点 ⏎ 运行。")
        } else {
            HomePendingPasteBanner.Pasted("Pasted into shell on Studio Mac. Tap ⏎ to run it.")
        }

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(640.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    HomeTerminalScreen(
                        model = model,
                        navigator = PasteTestNav(),
                        transportFor = { transport },
                        preferencesForTerminal = { MemoryTerminalPreferences(drive = true) },
                        initialPasteBanner = banner,
                    )
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("home-terminal-paste-banner").fetchSemanticsNodes().size == 1 }
        val dir = terminalShotDir()
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                writeTerminalShot(dir, "terminal-banner-${s.name.lowercase()}-${if (d) "dark" else "light"}-$localeTag.png", bmp)
            }
        }
    }
}
