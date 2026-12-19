package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.Build
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.chatlist.rememberChatListState
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.designsystem.AgentMarkKind
import persona.core.designsystem.AgentMarkSpec
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.LocalPersonaName
import persona.core.designsystem.PersonaBrandLockup
import persona.core.designsystem.PersonaTheme
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.LineItem
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class ChatScreenshotBannerTest {
    @get:Rule val rule = createComposeRule()

    private val context = ApplicationProvider.getApplicationContext<Context>()

    private val assistantSession = Session(
        machineId = "hub",
        sessionId = "assistant-main",
        title = "周末徒步计划",
        cwd = "",
        agent = "persona",
        status = "idle",
        state = "idle",
        assistant = true,
    )

    private val agentSession = Session(
        machineId = "macbook",
        sessionId = "agent-work",
        title = "Android Screenshot Banner",
        cwd = "/workspace/persona",
        agent = "claude",
        status = "idle",
        state = "idle",
        assistant = false,
    )

    private val machines = listOf(Machine("macbook", "MacBook", online = true))

    private val sampleItems = listOf(
        Item("m1", 1, "2026-12-15T09:00:00Z", "user", "text", "周末去香山看红叶，需要带什么装备？"),
        Item(
            "m2",
            2,
            "2026-12-15T09:01:00Z",
            "assistant",
            "text",
            "### 轻徒步建议\n\n- **防滑徒步鞋**：石阶和落叶路段更稳。\n- **分层外套**：山顶风大，早晚温差明显。\n- **补给**：准备 1L 饮用水与能量棒。",
        ),
        Item("m3", 3, "2026-12-15T09:03:00Z", "user", "text", "顺便帮我查一下明早八点出发的天气和路线。"),
    )

    private val repository = object : ChatRepository {
        private val flow = MutableStateFlow(ChatSnapshot(items = sampleItems, loading = false))
        override fun observe(session: SessionKey) = flow
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        override suspend fun fullText(session: SessionKey, itemId: String): String =
            sampleItems.firstOrNull { it.id == itemId }?.text.orEmpty()
    }

    private class FakeScreenCaptureObserver : ScreenCaptureObserver {
        private val active = mutableListOf<() -> Unit>()
        var registerCount = 0
        var unregisterCount = 0

        val activeCount: Int get() = active.size

        override fun register(onCapture: () -> Unit): AutoCloseable {
            registerCount++
            active += onCapture
            var closed = false
            return AutoCloseable {
                if (!closed) {
                    closed = true
                    unregisterCount++
                    active.remove(onCapture)
                }
            }
        }

        fun fireCapture() {
            active.toList().forEach { it() }
        }
    }

    @Before fun resetPrefs() {
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @Test fun activityObserverRegistersOnApi35AndNoOpsBelowApi34() {
        val controller = Robolectric.buildActivity(ComponentActivity::class.java).setup()
        val activity = controller.get()

        // Pre-API 34: safe graceful degradation no-op.
        val legacy = ActivityScreenCaptureObserver(activity, sdkInt = Build.VERSION_CODES.TIRAMISU)
        val legacyHandle = legacy.register { error("should not fire on API 33") }
        legacyHandle.close()

        // API 34+: registers and unregisters without crashing.
        val modern = ActivityScreenCaptureObserver(activity, sdkInt = Build.VERSION_CODES.VANILLA_ICE_CREAM)
        val modernHandle = modern.register { }
        modernHandle.close()
    }

    @Test fun resolvesAssistantIdentityAcrossSingleAndMultiAssistantHubs() {
        val singleChoice = CurrentAssistant()
        val singleAssistant = resolveScreenshotAssistantIdentity(assistantSession, null, singleChoice, "Mochi")
        assertEquals("Mochi", singleAssistant.displayName)
        assertNull(singleAssistant.nonDefaultManager)

        val singleAgent = resolveScreenshotAssistantIdentity(agentSession, null, singleChoice, "Mochi")
        assertEquals("Mochi", singleAgent.displayName)
        assertNull(singleAgent.nonDefaultManager)

        val defaultMgr = HubManager(id = "default", name = "家里", online = true)
        val workMgr = HubManager(id = "work", name = "工作助理", online = true)
        val multiRoster = ManagerRoster(defaultId = "default", managers = listOf(defaultMgr, workMgr))
        val workChoice = CurrentAssistant(roster = multiRoster, choice = AssistantManagerChoice.Choice(manager = "work"))

        val workIdentity = resolveScreenshotAssistantIdentity(agentSession, multiRoster, workChoice, "Persona")
        assertEquals("工作助理", workIdentity.displayName)
        assertEquals("work", workIdentity.nonDefaultManager?.id)

        val defaultSessionIdentity = resolveScreenshotAssistantIdentity(
            assistantSession.copy(manager = "default"),
            multiRoster,
            workChoice,
            "Persona",
        )
        assertEquals("家里", defaultSessionIdentity.displayName)
        assertNull(defaultSessionIdentity.nonDefaultManager)
    }

    @Test fun collectsVisibleMessagesOrFallsBackToRecentPickableItems() {
        val withdrawn = Item("m-gone", 4, "2026-12-15T09:05:00Z", "user", "text", "withdrawn", withdrawn = true)
        val timeline = sampleItems + withdrawn
        val linesByKey = mapOf<Any, ChatLine>(
            "row-m2" to ChatLine.Row(ChatRow(type = "assistant", item = LineItem(sampleItems[1]))),
            "row-m3" to ChatLine.Row(ChatRow(type = "user", item = LineItem(sampleItems[2]))),
        )

        val visible = collectScreenshotTargets(
            visibleKeys = listOf("row-m3", "row-m2"),
            linesByKey = linesByKey,
            timeline = timeline,
        )
        // Must preserve chronological chat order and exclude withdrawn items.
        assertEquals(listOf("m2", "m3"), visible.map { it.id })

        // No visible pickable keys -> falls back to recent pickable items (excluding withdrawn).
        val fallback = collectScreenshotTargets(
            visibleKeys = listOf("day-header"),
            linesByKey = linesByKey,
            timeline = timeline,
            maxMessages = 2,
        )
        assertEquals(listOf("m2", "m3"), fallback.map { it.id })
    }

    private fun awaitScreenshotReady() {
        rule.mainClock.advanceTimeBy(100)
        rule.waitForIdle()
        rule.waitUntil(timeoutMillis = 15_000) {
            // Robolectric only runs View.draw (and thus GraphicsLayer.record) when a draw pass runs.
            val ready = rule.onAllNodes(
                androidx.compose.ui.test.hasTestTag("chat-screenshot-banner-share"),
                useUnmergedTree = true,
            ).fetchSemanticsNodes().isNotEmpty()
            if (!ready) {
                try {
                    rule.onRoot().captureToImage()
                } catch (_: Throwable) {
                    // Stage transitioning; retry on next tick.
                }
            }
            ready
        }
        rule.waitForIdle()
    }

    @Test fun assistantChatRegistersSynthesizesSharesSavesDismissesAndUnregistersOnToggleOff() {
        val store = AppStyleStore(context)
        val observer = FakeScreenCaptureObserver()
        var mounted by mutableStateOf(true)
        var sharedFiles by mutableStateOf<List<File>>(emptyList())
        var savedBytes by mutableStateOf<ByteArray?>(null)

        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalPersonaName provides "Mochi",
                LocalScreenCaptureObserver provides observer,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    if (mounted) {
                        val chatList = rememberChatListState(readingKey = null, store = null)
                        ChatScreenshotBannerHost(
                            key = assistantSession.key,
                            session = assistantSession,
                            machine = null,
                            renderStyle = ChatRenderStyle.Assistant,
                            repository = repository,
                            chatListState = chatList,
                            lines = emptyList(),
                            timeline = sampleItems,
                            textUpdates = emptyMap(),
                            canonicalIds = emptyMap(),
                            blocked = false,
                            onShareFiles = { files ->
                                sharedFiles = files
                                true
                            },
                            onSaveBytes = { bytes ->
                                savedBytes = bytes
                                true
                            },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        assertEquals(0, observer.registerCount)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        rule.runOnIdle { store.setScreenshotBannerEnabled(true) }
        rule.waitForIdle()
        assertEquals(1, observer.activeCount)

        // Trigger simulated system screenshot.
        rule.runOnIdle { observer.fireCapture() }
        awaitScreenshotReady()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertIsDisplayed()

        // Share hands out a real valid PNG file.
        rule.onNodeWithTag("chat-screenshot-banner-share").performClick()
        rule.waitForIdle()
        assertEquals(1, sharedFiles.size)
        val outFile = sharedFiles.single()
        assertTrue(outFile.exists() && outFile.length() > 0)
        val decoded = BitmapFactory.decodeFile(outFile.absolutePath)
        assertNotNull(decoded)
        assertTrue(decoded.width > 0 && decoded.height > 0)
        decoded.recycle()
        System.getenv("PERSONA_SCREENSHOT_BANNER_SHOTS")?.takeIf(String::isNotBlank)?.let { dir ->
            val target = File(dir).apply { mkdirs() }
            outFile.copyTo(File(target, "synthesized_assistant_glass_light.png"), overwrite = true)
        }

        // Save reads valid PNG bytes.
        rule.onNodeWithTag("chat-screenshot-banner-save").performClick()
        rule.waitUntil(timeoutMillis = 5_000) { savedBytes != null }
        assertTrue(requireNotNull(savedBytes).size > 100)

        // Dismiss closes the floating bar.
        rule.onNodeWithTag("chat-screenshot-banner-dismiss").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        // Turning off Settings › Appearance toggle unregisters immediately.
        rule.runOnIdle { store.setScreenshotBannerEnabled(false) }
        rule.waitForIdle()
        assertEquals(0, observer.activeCount)

        // Turning back on re-registers, and leaving chat unregisters.
        rule.runOnIdle { store.setScreenshotBannerEnabled(true) }
        rule.waitForIdle()
        assertEquals(1, observer.activeCount)

        mounted = false
        rule.waitForIdle()
        assertEquals(0, observer.activeCount)
    }

    @Test fun agentChatRequiresStoreAndUnregistersWhenCovered() {
        var store by mutableStateOf<AppStyleStore?>(null)
        val observer = FakeScreenCaptureObserver()
        var blocked by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalPersonaName provides "Mochi",
                LocalScreenCaptureObserver provides observer,
            ) {
                PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Brief) {
                    val chatList = rememberChatListState(readingKey = null, store = null)
                    ChatScreenshotBannerHost(
                        key = agentSession.key,
                        session = agentSession,
                        machine = machines.first(),
                        renderStyle = ChatRenderStyle.Agent,
                        repository = repository,
                        chatListState = chatList,
                        lines = emptyList(),
                        timeline = sampleItems,
                        textUpdates = emptyMap(),
                        canonicalIds = emptyMap(),
                        blocked = blocked,
                    )
                }
            }
        }
        rule.waitForIdle()
        assertEquals(0, observer.registerCount)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        store = AppStyleStore(context).apply { setScreenshotBannerEnabled(true) }
        rule.waitForIdle()
        assertEquals(1, observer.activeCount)

        // Trigger capture in Agent chat.
        rule.runOnIdle { observer.fireCapture() }
        awaitScreenshotReady()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertIsDisplayed()

        // Covering the chat (e.g. Files/Terminal/Export) unregisters and dismisses the overlay immediately.
        blocked = true
        rule.waitForIdle()
        assertEquals(0, observer.activeCount)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        // Uncovering re-registers cleanly without replaying the previous screenshot.
        blocked = false
        rule.waitForIdle()
        assertEquals(1, observer.activeCount)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()
    }

    @Test fun switchingSessionsDismissesOverlayAndCancelsInFlightCapture() {
        val store = AppStyleStore(context).apply { setScreenshotBannerEnabled(true) }
        val observer = FakeScreenCaptureObserver()
        val sessionB = assistantSession.copy(sessionId = "assistant-second", title = "第二段对话")
        var currentSession by mutableStateOf(assistantSession)
        val slowGate = CompletableDeferred<String>()
        var slowStarted = false
        var slowCancelled = false
        val cutItem = Item("m-cut", 10, "2026-12-15T09:10:00Z", "assistant", "text", "截断文本", fullSize = 4096)
        var currentTimeline by mutableStateOf(sampleItems)
        val switchRepo = object : ChatRepository {
            private val flow = MutableStateFlow(ChatSnapshot(items = sampleItems, loading = false))
            override fun observe(session: SessionKey) = flow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override suspend fun fullText(session: SessionKey, itemId: String): String {
                if (itemId == cutItem.id) {
                    slowStarted = true
                    try {
                        return slowGate.await()
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        slowCancelled = true
                        throw e
                    }
                }
                return sampleItems.firstOrNull { it.id == itemId }?.text.orEmpty()
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalPersonaName provides "Mochi",
                LocalScreenCaptureObserver provides observer,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.fillMaxSize()) {
                        val chatList = rememberChatListState(readingKey = null, store = null)
                        ChatScreenshotBannerHost(
                            key = currentSession.key,
                            session = currentSession,
                            machine = null,
                            renderStyle = ChatRenderStyle.Assistant,
                            repository = switchRepo,
                            chatListState = chatList,
                            lines = emptyList(),
                            timeline = currentTimeline,
                            textUpdates = emptyMap(),
                            canonicalIds = emptyMap(),
                            blocked = false,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // 1. Ready overlay in Session A disappears immediately when switching to Session B and never replays.
        rule.runOnIdle { observer.fireCapture() }
        awaitScreenshotReady()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertIsDisplayed()

        rule.runOnIdle { currentSession = sessionB }
        rule.waitForIdle()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()
        // Forcing a draw pass right after dismissal must never hit a recycled thumbnail bitmap.
        rule.onRoot().captureToImage()

        // 2. An in-flight Preparing capture in Session B is cancelled when switching back to Session A.
        rule.runOnIdle { currentTimeline = listOf(cutItem) }
        rule.waitForIdle()
        rule.runOnIdle { observer.fireCapture() }
        rule.mainClock.advanceTimeBy(100)
        rule.waitForIdle()
        assertTrue("Expected slow fullText fetch to start for Session B", slowStarted)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertIsDisplayed()

        rule.runOnIdle {
            currentTimeline = sampleItems
            currentSession = assistantSession
        }
        rule.waitForIdle()
        assertTrue("In-flight fullText fetch must be cancelled on session switch", slowCancelled)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        // Completing the old deferred later must never resurface the old session's overlay.
        slowGate.complete("来自旧会话的延迟文本")
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()
    }

    @Test fun dismissingDuringPreparingCancelsInFlightCaptureAndNeverResurfaces() {
        val store = AppStyleStore(context).apply { setScreenshotBannerEnabled(true) }
        val observer = FakeScreenCaptureObserver()
        val slowGate = CompletableDeferred<String>()
        var slowStarted = false
        var slowCancelled = false
        val cutItem = Item("m-prep", 11, "2026-12-15T09:11:00Z", "assistant", "text", "准备中文本", fullSize = 4096)
        val slowRepo = object : ChatRepository {
            private val flow = MutableStateFlow(ChatSnapshot(items = listOf(cutItem), loading = false))
            override fun observe(session: SessionKey) = flow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override suspend fun fullText(session: SessionKey, itemId: String): String {
                slowStarted = true
                try {
                    return slowGate.await()
                } catch (e: kotlinx.coroutines.CancellationException) {
                    slowCancelled = true
                    throw e
                }
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalPersonaName provides "Mochi",
                LocalScreenCaptureObserver provides observer,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.fillMaxSize()) {
                        val chatList = rememberChatListState(readingKey = null, store = null)
                        ChatScreenshotBannerHost(
                            key = assistantSession.key,
                            session = assistantSession,
                            machine = null,
                            renderStyle = ChatRenderStyle.Assistant,
                            repository = slowRepo,
                            chatListState = chatList,
                            lines = emptyList(),
                            timeline = listOf(cutItem),
                            textUpdates = emptyMap(),
                            canonicalIds = emptyMap(),
                            blocked = false,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        assertEquals(1, observer.activeCount)

        rule.runOnIdle { observer.fireCapture() }
        rule.mainClock.advanceTimeBy(100)
        rule.waitForIdle()
        assertTrue("Expected slow fullText fetch to start during Preparing", slowStarted)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertIsDisplayed()

        // Tap Dismiss while Preparing: cancels in-flight fetch immediately and never pops back up.
        rule.onNodeWithTag("chat-screenshot-banner-dismiss").performClick()
        rule.waitForIdle()
        assertTrue("Dismissing during Preparing must cancel the in-flight job", slowCancelled)
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()

        slowGate.complete("已取消任务不应弹回")
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        rule.onNodeWithTag("chat-screenshot-banner-overlay").assertDoesNotExist()
    }

    @Test fun chatExportBrandFooterSignatureRemainsUnchanged() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ExportBrandFooter(pageLabel = null)
            }
        }
        rule.onNodeWithText("Persona").assertIsDisplayed()
        rule.onNodeWithText(PersonaBrandLockup.REPOSITORY, substring = true).assertDoesNotExist()
        rule.onNodeWithTag("persona-banner-github-mark").assertDoesNotExist()
    }

    @Test fun rendersThreeStylesLightDarkAndOverlayScreenshotsAt360dp() {
        val shotsDir = System.getenv("PERSONA_SCREENSHOT_BANNER_SHOTS")
            ?.takeIf(String::isNotBlank)
            ?.let(::File)
            ?: File("build/screenshot-banner-shots")
        shotsDir.mkdirs()

        val assistantMessages = listOf(
            ExportMessage(
                id = "m1",
                role = ForwardMessage.Role.User,
                author = "我",
                text = "周末去香山轻徒步，需要准备哪些装备？",
                time = Instant.parse("2026-12-15T09:00:00Z"),
            ),
            ExportMessage(
                id = "m2",
                role = ForwardMessage.Role.Persona,
                author = "Mochi",
                text = "### 轻徒步建议\n\n- **防滑徒步鞋**：石阶和落叶路段更稳。\n- **分层外套**：山顶风大，早晚温差明显。\n- **补给**：准备 1L 饮用水与少量坚果。",
                time = Instant.parse("2026-12-15T09:01:00Z"),
            ),
        )
        val assistantBlocks = ChatExportRenderer.buildBlocks(
            messages = assistantMessages,
            title = "",
            subtitle = "",
            showHeading = false,
        )
        val assistantCache = runBlocking { ChatExportRenderer.prewarmMarkdown(assistantBlocks) }

        // Agent chat branded screenshot with a very long assistant name -> tail truncation, GitHub group whole.
        val agentMessages = listOf(
            ExportMessage(
                id = "a1",
                role = ForwardMessage.Role.User,
                author = "我",
                text = "把 Android 聊天截屏横幅和设置开关补齐并跑通测试。",
                time = Instant.parse("2026-12-15T10:00:00Z"),
            ),
            ExportMessage(
                id = "a2",
                role = ForwardMessage.Role.Agent,
                author = "Claude Code",
                text = "已完成 `PersonaBannerRow` 两级退化与 API 34+ `ScreenCaptureCallback` 监听，所有本地单测和设计系统检查均已通过。",
                time = Instant.parse("2026-12-15T10:01:00Z"),
                mark = AgentMarkSpec(AgentMarkKind.Claude, "Claude Code", null),
            ),
        )
        val agentBlocks = ChatExportRenderer.buildBlocks(
            messages = agentMessages,
            title = "",
            subtitle = "",
            showHeading = false,
        )
        val agentCache = runBlocking { ChatExportRenderer.prewarmMarkdown(agentBlocks) }

        var styleState by mutableStateOf(AppStyle.Glass)
        var darkState by mutableStateOf(false)
        var showAgentLong by mutableStateOf(false)

        rule.setContent {
            Box(Modifier.width(360.dp)) {
                BrandedScreenshotCard(
                    identity = ScreenshotAssistantIdentity(
                        displayName = if (showAgentLong) "家庭生活、研究资料与日程整理全能助理" else "Mochi",
                    ),
                    blocks = if (showAgentLong) agentBlocks else assistantBlocks,
                    markdownCache = if (showAgentLong) agentCache else assistantCache,
                    dark = darkState,
                    style = styleState,
                )
            }
        }

        for (style in AppStyle.entries) {
            for (dark in listOf(false, true)) {
                val mode = if (dark) "dark" else "light"
                rule.runOnIdle {
                    showAgentLong = false
                    styleState = style
                    darkState = dark
                }
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("branded-screenshot-card").captureToImage().asAndroidBitmap()
                try {
                    File(shotsDir, "branded_chat_${style.key}_${mode}.png").outputStream().use {
                        assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
                    }
                } finally {
                    bmp.recycle()
                }
            }
        }

        rule.runOnIdle {
            showAgentLong = true
            styleState = AppStyle.Glass
            darkState = false
        }
        rule.waitForIdle()
        val agentBmp = rule.onNodeWithTag("branded-screenshot-card").captureToImage().asAndroidBitmap()
        try {
            File(shotsDir, "branded_agent_long_name_light.png").outputStream().use {
                assertTrue(agentBmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        } finally {
            agentBmp.recycle()
        }
    }

    @Test fun rendersFloatingOverlayBarScreenshotAt360dp() {
        val shotsDir = System.getenv("PERSONA_SCREENSHOT_BANNER_SHOTS")
            ?.takeIf(String::isNotBlank)
            ?.let(::File)
            ?: File("build/screenshot-banner-shots")
        shotsDir.mkdirs()

        val store = AppStyleStore(context).apply { setScreenshotBannerEnabled(true) }
        val observer = FakeScreenCaptureObserver()
        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalPersonaName provides "Mochi",
                LocalScreenCaptureObserver provides observer,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .fillMaxSize()
                            .background(PersonaTheme.palette.background)
                            .testTag("overlay-shot-root"),
                    ) {
                        val chatList = rememberChatListState(readingKey = null, store = null)
                        ChatScreenshotBannerHost(
                            key = assistantSession.key,
                            session = assistantSession,
                            machine = null,
                            renderStyle = ChatRenderStyle.Assistant,
                            repository = repository,
                            chatListState = chatList,
                            lines = emptyList(),
                            timeline = sampleItems,
                            textUpdates = emptyMap(),
                            canonicalIds = emptyMap(),
                            blocked = false,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.runOnIdle { observer.fireCapture() }
        awaitScreenshotReady()
        val overlayBmp = rule.onNodeWithTag("chat-screenshot-banner-overlay").captureToImage().asAndroidBitmap()
        try {
            File(shotsDir, "screenshot_overlay_bar_light.png").outputStream().use {
                assertTrue(overlayBmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        } finally {
            overlayBmp.recycle()
        }
    }
}
