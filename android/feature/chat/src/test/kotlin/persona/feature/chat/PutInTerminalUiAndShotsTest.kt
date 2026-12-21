package persona.feature.chat

import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalPanes
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.navigation.PendingTerminalPaste
import java.io.File

private class FakePutTerminalPanes(
    private val response: PanesResponse,
    var openError: Throwable? = null,
    private val canWriteValue: Boolean = true,
    private val homeSupported: Boolean = true,
) : TerminalPanes {
    override val available: Flow<Boolean> = flowOf(true)
    override val homeSpaceAvailable: Flow<Boolean> = flowOf(homeSupported)
    override fun supportsHomeSpace(machineId: String): Boolean = homeSupported
    override fun canWrite(machineId: String): Boolean = canWriteValue

    var openCalls = 0
    var lastCwd: String? = null
    var lastReuse: Boolean? = null

    override suspend fun panes(machineId: String): PanesResponse = response

    override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?): NewPaneTab =
        NewPaneTab("w9:p2", "pane:w9:p2", "w9:t2")

    override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?): NewPaneTab {
        openCalls++
        lastReuse = reuse
        lastCwd = cwd
        openError?.let { throw it }
        return NewPaneTab("w9:p9", "pane:w9:p9", "w9:t9")
    }
}

private class CodedFailure(override val status: Int, override val code: String, message: String) :
    Exception(message), HubCodedFailure

private fun homeCapableResponse(): PanesResponse = PanesResponse(
    hosts = listOf(
        PaneHost(
            kind = "herdr",
            stream = true,
            control = true,
            newTab = true,
            abilities = PaneAbilities(homeSpace = true),
            workspaces = listOf(PaneSpace(id = "w9", label = "Persona ~/", role = "home")),
            panes = listOf(
                PaneItem(pane = "w9:p1", terminal = "pane:w9:p1", tabId = "w9:t1", workspaceId = "w9", foreground = "zsh"),
            ),
        ),
    ),
)

private fun shotOutDir(): File = File(
    System.getProperty("persona.shots")
        ?: System.getenv("PERSONA_SHOTS")
        ?: "build/put-in-terminal-chat-shots",
).also { it.mkdirs() }

private fun savePng(dir: File, name: String, bitmap: Bitmap) {
    File(dir, name).outputStream().use {
        check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class PutInTerminalUiAndShotsTest {
    @get:Rule val rule = createComposeRule()

    @Before
    fun setUp() {
        PendingTerminalPaste.clear()
        SharedPutInTerminalReadsCache.clear()
    }

    @After
    fun tearDown() {
        PendingTerminalPaste.clear()
        SharedPutInTerminalReadsCache.clear()
    }

    @Test
    fun shellFenceShowsButtonAndHidesWhenStreamingNonShellDisabledOrOutsideChat() {
        val panes = FakePutTerminalPanes(homeCapableResponse())
        val cache = PutInTerminalReadsCache()
        var streaming by mutableStateOf(false)
        var settingEnabled by mutableStateOf(true)
        var inChat by mutableStateOf(true)
        var lang by mutableStateOf("bash")

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val res = LocalResources.current
                val ctx = LocalContext.current
                val controller = remember(settingEnabled) {
                    CodeTerminalController(
                        assistant = false,
                        chatMachineId = "mac",
                        sessionCwd = "/Users/dev/app",
                        machines = listOf(Machine(id = "mac", name = "Studio Mac", online = true)),
                        panes = panes,
                        onOpenHomeTerminal = { _, _ -> },
                        settingEnabled = settingEnabled,
                        readsCache = cache,
                        readRecency = { PutInTerminalRecency.EMPTY },
                        appScope = scope,
                        feedback = null,
                        copyToClipboard = {},
                        resources = res,
                    )
                }
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    cache.readListings(listOf("mac")) { panes.panes(it) }
                }
                CompositionLocalProvider(
                    LocalCodeTerminal provides (if (inChat) controller else null),
                    LocalReplyStreaming provides streaming,
                ) {
                    CodeText(text = "git status\n", language = lang, syntax = true, bar = true)
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size == 1 }
        rule.onNodeWithTag("code-block-put-in-terminal").assertIsDisplayed()

        // Streaming hides Put in terminal.
        streaming = true
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)

        // Completed reply shows it again.
        streaming = false
        rule.waitForIdle()
        assertEquals(1, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)

        // Non-shell fence hides it.
        lang = "python"
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)

        lang = "bash"
        rule.waitForIdle()
        assertEquals(1, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)

        // Turning off local preference hides it.
        settingEnabled = false
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)

        // Outside a chat (LocalCodeTerminal null) hides it.
        settingEnabled = true
        inChat = false
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size)
    }

    @Test
    fun tapOpensAgentTabOrShowsRecoverableInlineFailureWithRetryAndCopy() {
        val panes = FakePutTerminalPanes(homeCapableResponse(), openError = RuntimeException("host unreachable"))
        val cache = PutInTerminalReadsCache()
        val opened = mutableListOf<Pair<String?, String?>>()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val res = LocalResources.current
                val controller = remember {
                    CodeTerminalController(
                        assistant = false,
                        chatMachineId = "mac",
                        sessionCwd = "/Users/dev/app",
                        machines = listOf(Machine(id = "mac", name = "Studio Mac", online = true)),
                        panes = panes,
                        onOpenHomeTerminal = { mid, tid -> opened += mid to tid },
                        settingEnabled = true,
                        readsCache = cache,
                        readRecency = { PutInTerminalRecency.EMPTY },
                        appScope = scope,
                        feedback = null,
                        copyToClipboard = {},
                        resources = res,
                    )
                }
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    cache.readListings(listOf("mac")) { panes.panes(it) }
                }
                CompositionLocalProvider(LocalCodeTerminal provides controller, LocalReplyStreaming provides false) {
                    CodeText(text = "\$ npm test\npassed\n", language = "console", syntax = true, bar = true)
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size == 1 }
        rule.onNodeWithTag("code-block-put-in-terminal").performClick()

        // Failure shows inline notice with Retry and Copy buttons.
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-notice").fetchSemanticsNodes().size == 1 }
        rule.onNodeWithTag("code-block-put-notice-retry").assertIsDisplayed()
        rule.onNodeWithTag("code-block-put-notice-copy").assertIsDisplayed()
        assertEquals(1, panes.openCalls)
        assertEquals(false, panes.lastReuse)
        assertEquals("/Users/dev/app", panes.lastCwd)

        // Retry succeeds and hands sanitized command (without prompt or output, without Enter) to PendingTerminalPaste.
        panes.openError = null
        rule.onNodeWithTag("code-block-put-notice-retry").performClick()
        rule.waitUntil(5_000) { opened.isNotEmpty() }
        assertEquals(listOf("mac" to "pane:w9:p9"), opened)
        val pending = PendingTerminalPaste.pendingFor("mac", "pane:w9:p9")
        assertNotNull(pending)
        assertEquals("npm test", pending!!.text)
        assertEquals(1, pending.lines)
        assertTrue(pending.fresh)
    }

    @Test
    fun nodeOutdatedShowsOutdatedCopyNotice() {
        val panes = FakePutTerminalPanes(homeCapableResponse(), openError = CodedFailure(409, "node_outdated", "old node"))
        val cache = PutInTerminalReadsCache()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val res = LocalResources.current
                val controller = remember {
                    CodeTerminalController(
                        assistant = false,
                        chatMachineId = "mac",
                        sessionCwd = "/Users/dev/app",
                        machines = listOf(Machine(id = "mac", name = "Studio Mac", online = true)),
                        panes = panes,
                        onOpenHomeTerminal = { _, _ -> },
                        settingEnabled = true,
                        readsCache = cache,
                        readRecency = { PutInTerminalRecency.EMPTY },
                        appScope = scope,
                        feedback = null,
                        copyToClipboard = {},
                        resources = res,
                    )
                }
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    cache.readListings(listOf("mac")) { panes.panes(it) }
                }
                CompositionLocalProvider(LocalCodeTerminal provides controller, LocalReplyStreaming provides false) {
                    CodeText(text = "git status\n", language = "bash", syntax = true, bar = true)
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size == 1 }
        rule.onNodeWithTag("code-block-put-in-terminal").performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-notice").fetchSemanticsNodes().size == 1 }
        // Outdated notice offers Copy (and no Retry).
        rule.onNodeWithTag("code-block-put-notice-copy").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithTag("code-block-put-notice-retry").fetchSemanticsNodes().size)

        rule.onNodeWithTag("code-block-put-notice-copy").performClick()
        val clipboard = ApplicationProvider.getApplicationContext<Context>().getSystemService(ClipboardManager::class.java)
        assertEquals("git status", clipboard.primaryClip?.getItemAt(0)?.text?.toString())
    }

    @Test
    fun shots360dpZhAllStylesLightAndDark() {
        captureChatCodeBlockShots(localeTag = "zh")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun shots360dpEnAllStylesLightAndDark() {
        captureChatCodeBlockShots(localeTag = "en")
    }

    private fun captureChatCodeBlockShots(localeTag: String) {
        val panes = FakePutTerminalPanes(homeCapableResponse(), openError = RuntimeException("connection timed out"))
        val cache = PutInTerminalReadsCache()
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val scope = rememberCoroutineScope()
                val res = LocalResources.current
                val controller = remember {
                    CodeTerminalController(
                        assistant = false,
                        chatMachineId = "mac",
                        sessionCwd = "/Users/dev/app",
                        machines = listOf(Machine(id = "mac", name = "Studio Mac", online = true)),
                        panes = panes,
                        onOpenHomeTerminal = { _, _ -> },
                        settingEnabled = true,
                        readsCache = cache,
                        readRecency = { PutInTerminalRecency.EMPTY },
                        appScope = scope,
                        feedback = null,
                        copyToClipboard = {},
                        resources = res,
                    )
                }
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    cache.readListings(listOf("mac")) { panes.panes(it) }
                }
                CompositionLocalProvider(LocalCodeTerminal provides controller, LocalReplyStreaming provides false) {
                    Column(
                        Modifier
                            .testTag("shot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.l),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                    ) {
                        // First shell block: clean bar with Copy + Put in terminal.
                        CodeText(text = "git status -sb\n", language = "bash", syntax = true, bar = true)
                        // Second shell block: tap triggers inline failure bar with Retry + Copy.
                        CodeText(text = "\$ npm run build\nBuild succeeded\n", language = "shell-session", syntax = true, bar = true)
                    }
                }
            }
        }

        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-in-terminal").fetchSemanticsNodes().size == 2 }
        // Trigger inline failure notice on the second block.
        rule.onAllNodesWithTag("code-block-put-in-terminal")[1].performClick()
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("code-block-put-notice").fetchSemanticsNodes().size == 1 }

        val dir = shotOutDir()
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                savePng(dir, "chat-put-${s.name.lowercase()}-${if (d) "dark" else "light"}-$localeTag.png", bmp)
            }
        }
    }
}
