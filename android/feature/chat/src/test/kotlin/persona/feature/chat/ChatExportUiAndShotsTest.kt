package persona.feature.chat

import android.content.ClipboardManager
import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.LocalRippleConfiguration
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import java.io.File
import java.time.Instant

/**
 * End-to-end Compose UI, rendering, accessibility, and 360dp three-style screenshot tests for #9470:
 * long-press Select messages -> multi-select bar with Include questions & Forward/Copy/Export image ->
 * live preview & PNG rendering -> multi-page pagination -> permission-free share handoff.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class ChatExportUiAndShotsTest {
    @get:Rule val rule = createComposeRule()

    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val session = Session(
        machineId = "macbook",
        sessionId = "export-demo",
        title = "周末徒步与装备清单",
        cwd = "/notes/hiking",
        agent = "claude",
        status = "idle",
        state = "idle",
    )
    private val rows = listOf(
        Item("m1", 1, "2026-12-15T08:10:00Z", "user", "text", "周末去香山轻徒步，需要准备哪些装备？"),
        Item(
            "m2",
            2,
            "2026-12-15T08:11:00Z",
            "assistant",
            "text",
            "### 轻徒步建议清单\n\n- **防滑徒步鞋**：石阶和落叶路段更稳。\n- **分层穿搭**：速干打底 + 轻薄防风外套。\n- **补给**：1L 饮用水和少量坚果能量棒。",
        ),
        Item("m3", 3, "2026-12-15T08:14:00Z", "user", "text", "顺便帮我写个出发前检查脚本"),
        Item(
            "m4",
            4,
            "2026-12-15T08:15:00Z",
            "assistant",
            "text",
            "好的，下面是一个简短的出发检查清单：\n\n```kotlin\nval checklist = listOf(\"水壶\", \"冲锋衣\", \"充电宝\")\nchecklist.forEach { println(\"检查: \$it\") }\n```",
        ),
    )
    private val machines = listOf(Machine("macbook", "MacBook", online = true))
    private val chatFlow = MutableStateFlow(ChatSnapshot(items = rows, loading = false))
    private val repository = object : ChatRepository {
        override fun observe(session: SessionKey) = chatFlow
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        override suspend fun fullText(session: SessionKey, itemId: String): String =
            rows.firstOrNull { it.id == itemId }?.text.orEmpty()
    }
    private val sessionsRepo = object : SessionsRepository {
        override val sessions = MutableStateFlow(listOf(session))
        override val machines = MutableStateFlow(this@ChatExportUiAndShotsTest.machines)
        override suspend fun refresh() = Unit
    }
    private val interactions = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }
    private val sender = object : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }
    private val forwarding = ChatForwarding(
        agents = sessionsRepo.sessions,
        machines = sessionsRepo.machines,
        assistant = MutableStateFlow(AssistantSnapshot()),
        personaGroupOf = { true },
        conversationTitle = { it.title },
        memory = { null },
        openChat = { _, _ -> },
        openPersonaHome = {},
        openNewAgent = {},
    )

    @Before
    fun resetPrefs() {
        context.getSharedPreferences("persona_chat_export", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun shotsDir(): File = File(
        System.getenv("PERSONA_EXPORT_SHOTS")?.takeIf(String::isNotBlank)
            ?: System.getProperty("persona.shots")?.takeIf(String::isNotBlank)
            ?: "build/chat-export-shots",
    ).also { it.mkdirs() }

    private fun captureWindow(name: String) {
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        val bmp = rule.runOnIdle { forwardWindowBitmap() }
        try {
            File(shotsDir(), "$name.png").outputStream().use { assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        } finally {
            bmp.recycle()
        }
    }

    private fun captureTag(tag: String, name: String) {
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
        val bmp = rule.onNodeWithTag(tag, useUnmergedTree = true).captureToImage().asAndroidBitmap()
        try {
            File(shotsDir(), "$name.png").outputStream().use { assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        } finally {
            bmp.recycle()
        }
    }

    private fun runSelectAndCopyFlow(style: AppStyle, dark: Boolean) {
        val label = "${style.name.lowercase()}-${if (dark) "dark" else "light"}"
        val placements = MutableStateFlow(selectionLayout())
        rule.setContent {
            val cfg = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(
                LocalConfiguration provides cfg,
                LocalRippleConfiguration provides null,
                LocalChatForwarding provides forwarding,
                LocalUIPlacementState provides placements,
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("export-host").fillMaxSize().background(PersonaTheme.palette.background)) {
                        ChatScreen(session.key, repository, sender, interactions, sessionsRepo, onBack = {})
                    }
                }
            }
        }

        // Wait for transcript to settle.
        rule.waitUntil(10_000) {
            rule.onAllNodesWithText("检查清单", substring = true, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty()
        }

        // 1. Long-press the latest reply and verify "多选" sits at the bottom of the menu.
        rule.onNodeWithText("检查清单", substring = true, useUnmergedTree = true).performTouchInput { longClick() }
        rule.waitForIdle()
        val selectLabel = context.getString(R.string.chat_export_select_messages)
        fun menuItem(text: String) = rule.onNode(hasAnyAncestor(isDialog()) and hasText(text))
        menuItem(selectLabel).assertDoesNotExist()
        menuItem(context.getString(R.string.chat_menu_forward)).assertIsEnabled()
        menuItem(context.getString(R.string.chat_menu_copy)).assertIsEnabled()
        captureWindow("default-menu-$label")
        rule.runOnIdle { placements.value = selectionLayout(SecondaryAction.SelectMessages) }
        val menuTexts = rule.onAllNodes(hasAnyAncestor(isDialog()), useUnmergedTree = true).fetchSemanticsNodes()
            .flatMap { node -> node.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text } }
        assertTrue("Expected $selectLabel in $menuTexts", selectLabel in menuTexts)
        assertEquals("Select messages must be the last item in the long-press menu", selectLabel, menuTexts.last())
        captureWindow("menu-$label")

        // 2. Tap "多选" -> immediately enters picking mode with m4 checked and m3 brought along!
        menuItem(selectLabel).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("forward-pick-m4", useUnmergedTree = true).assertIsOn()
        rule.onNodeWithTag("pick-include-questions", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("forward-picked", useUnmergedTree = true).assertIsEnabled()
        rule.onNodeWithTag("pick-copy", useUnmergedTree = true).assertIsEnabled()
        val export = rule.onNodeWithTag("pick-export-image", useUnmergedTree = true)
        export.assertDoesNotExist()
        captureTag("export-host", "copy-only-$label")
        rule.runOnIdle { placements.value = selectionLayout(SecondaryAction.SelectMessages, SecondaryAction.ExportImage) }
        export.assertIsEnabled()

        // Verify TalkBack stateDescription on the brought question m3.
        val m3State = rule.onNodeWithTag("forward-pick-m3", useUnmergedTree = true)
            .fetchSemanticsNode().config.getOrNull(SemanticsProperties.StateDescription)
        assertEquals(context.getString(R.string.chat_export_goes_with_answer), m3State)
        captureTag("export-host", "pick-$label")
        rule.runOnIdle { placements.value = selectionLayout(SecondaryAction.SelectMessages) }
        export.assertDoesNotExist()

        // 3. Tapping Copy copies both the brought question (m3) and picked reply (m4) in chat order!
        rule.onNodeWithTag("pick-copy", useUnmergedTree = true).performClick()
        rule.waitUntil(5_000) {
            val clip = context.getSystemService(ClipboardManager::class.java)?.primaryClip
            clip != null && clip.itemCount > 0 && clip.getItemAt(0).text.toString().contains("出发前检查脚本")
        }
        val copied = context.getSystemService(ClipboardManager::class.java)!!.primaryClip!!.getItemAt(0).text.toString()
        val qIdx = copied.indexOf("顺便帮我写个出发前检查脚本")
        val aIdx = copied.indexOf("出发检查清单")
        assertTrue("Question must precede answer in copied text: $copied", qIdx >= 0 && aIdx > qIdx)
    }

    private fun awaitExportReady() {
        rule.mainClock.advanceTimeBy(100)
        rule.waitForIdle()
        // Robolectric only runs View.draw (and thus GraphicsLayer.record) when something draws the window, so each
        // staging layout needs one capture, and one records all of its layers. Draw each new stage once (#32514): a
        // Glass window draw (Liquid glass refraction rendered on the CPU) takes about 1 s under Robolectric on a
        // Windows host, and drawing on every one of the 3-12 polls an export takes used up most of this wait.
        val drawnStages = HashSet<Int>()
        rule.waitUntil(15_000) {
            val stage = rule.onAllNodes(
                androidx.compose.ui.test.hasTestTag("export-stage"),
                useUnmergedTree = true,
            ).fetchSemanticsNodes().firstOrNull()
            if (stage != null && stage.id !in drawnStages) {
                try {
                    rule.onNodeWithTag("chat-export-page", useUnmergedTree = true).captureToImage()
                    drawnStages += stage.id
                } catch (_: Throwable) {
                    // Stage unmounted or Haze skipped an intermediate Robolectric frame; retry on next tick.
                }
            }
            val retryVisible = rule.onAllNodesWithText(context.getString(R.string.chat_export_retry), useUnmergedTree = true)
                .fetchSemanticsNodes().isNotEmpty()
            if (retryVisible) {
                val allTexts = rule.onAllNodes(androidx.compose.ui.test.hasAnyAncestor(androidx.compose.ui.test.hasTestTag("chat-export-page")), useUnmergedTree = true)
                    .fetchSemanticsNodes()
                    .flatMap { it.config.getOrNull(SemanticsProperties.Text).orEmpty().map { t -> t.text } }
                throw AssertionError("Export rendering failed unexpectedly: $allTexts")
            }
            val shareNode = rule.onNodeWithTag("export-share-button", useUnmergedTree = true).fetchSemanticsNode()
            val pageReady = rule.onAllNodes(
                androidx.compose.ui.test.hasTestTag("export-page-ready-1"),
                useUnmergedTree = true,
            ).fetchSemanticsNodes().isNotEmpty()
            shareNode.config.getOrNull(SemanticsProperties.Disabled) == null && pageReady
        }
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
    }

    private fun runSinglePageExportPreview(style: AppStyle, dark: Boolean) {
        val label = "${style.name.lowercase()}-${if (dark) "dark" else "light"}"
        var sharedFiles by mutableStateOf<List<File>>(emptyList())
        var include by mutableStateOf(true)
        val prefs = InMemoryChatExportPreferences(include = true, heading = true)
        val sampleWithQuestions = listOf(
            ExportMessage("m1", ForwardMessage.Role.User, "我", rows[0].text!!, Instant.parse(rows[0].ts)),
            ExportMessage("m2", ForwardMessage.Role.Agent, "Claude", rows[1].text!!, Instant.parse(rows[1].ts)),
            ExportMessage("m3", ForwardMessage.Role.User, "我", rows[2].text!!, Instant.parse(rows[2].ts)),
            ExportMessage("m4", ForwardMessage.Role.Agent, "Claude", rows[3].text!!, Instant.parse(rows[3].ts)),
        )
        val sampleWithoutQuestions = listOf(sampleWithQuestions[1], sampleWithQuestions[3])

        rule.setContent {
            val cfg = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(LocalConfiguration provides cfg, LocalRippleConfiguration provides null) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    ChatExportContent(
                        title = session.title,
                        agent = "Claude",
                        offersQuestions = true,
                        includeQuestions = include,
                        onToggleIncludeQuestions = { include = it; true },
                        loadMessages = { inc -> if (inc) sampleWithQuestions else sampleWithoutQuestions },
                        preferences = prefs,
                        onShareFiles = { files -> sharedFiles = files; true },
                        onDismiss = {},
                    )
                }
            }
        }

        awaitExportReady()

        rule.onNodeWithTag("export-page-1", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("export-toggle-questions", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("export-toggle-heading", useUnmergedTree = true).assertExists()
        captureTag("chat-export-page", "preview-$label")

        // Click Share and verify the actual exported PNG file is readable and non-empty.
        rule.onNodeWithTag("export-share-button", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(1, sharedFiles.size)
        val pngFile = sharedFiles.single()
        assertTrue(pngFile.exists() && pngFile.length() > 1000L)
        val decoded = BitmapFactory.decodeFile(pngFile.absolutePath)
        assertNotNull(decoded)
        assertTrue("Exported width should be phone-width at >=2x: ${decoded!!.width}", decoded.width >= 720)
        assertTrue("Exported height should be positive: ${decoded.height}", decoded.height > 200)
        decoded.recycle()
        pngFile.copyTo(File(shotsDir(), "exported-$label.png"), overwrite = true)

        // Toggle Title and date off and verify re-render produces a shorter image without crashing.
        val heightWithHeading = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            .also { BitmapFactory.decodeFile(pngFile.absolutePath, it) }.outHeight
        rule.onNodeWithTag("export-toggle-heading", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        awaitExportReady()
        rule.onNodeWithTag("export-share-button", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        val heightWithoutHeading = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            .also { BitmapFactory.decodeFile(sharedFiles.single().absolutePath, it) }.outHeight
        assertTrue("Hiding heading must reduce exported height ($heightWithoutHeading < $heightWithHeading)", heightWithoutHeading < heightWithHeading)
    }

    @Test fun glassLightFlowAndPreview() {
        runSelectAndCopyFlow(AppStyle.Glass, dark = false)
    }

    @Test fun glassLightPreview() = runSinglePageExportPreview(AppStyle.Glass, dark = false)
    @Test fun glassDarkFlow() = runSelectAndCopyFlow(AppStyle.Glass, dark = true)
    @Test fun glassDarkPreview() = runSinglePageExportPreview(AppStyle.Glass, dark = true)
    @Test fun briefLightFlow() = runSelectAndCopyFlow(AppStyle.Brief, dark = false)
    @Test fun briefLightPreview() = runSinglePageExportPreview(AppStyle.Brief, dark = false)
    @Test fun briefDarkFlow() = runSelectAndCopyFlow(AppStyle.Brief, dark = true)
    @Test fun briefDarkPreview() = runSinglePageExportPreview(AppStyle.Brief, dark = true)
    @Test fun boardLightFlow() = runSelectAndCopyFlow(AppStyle.Board, dark = false)
    @Test fun boardLightPreview() = runSinglePageExportPreview(AppStyle.Board, dark = false)
    @Test fun boardDarkFlow() = runSelectAndCopyFlow(AppStyle.Board, dark = true)
    @Test fun boardDarkPreview() = runSinglePageExportPreview(AppStyle.Board, dark = true)

    @Test
    fun longConversationAutoPaginatesIntoNumberedPngs() {
        var sharedFiles by mutableStateOf<List<File>>(emptyList())
        val longMessages = (1..6).flatMap { turn ->
            listOf(
                ExportMessage(
                    id = "u$turn",
                    role = ForwardMessage.Role.User,
                    author = "我",
                    text = "第 $turn 步：请整理这一阶段的执行计划和注意事项。",
                    time = Instant.parse("2026-12-15T09:0$turn:00Z"),
                ),
                ExportMessage(
                    id = "a$turn",
                    role = ForwardMessage.Role.Agent,
                    author = "Persona",
                    text = "### 第 $turn 阶段方案\n\n" +
                        "1. 先核对目标清单，确保每个关键步骤都有明确的验收口径与回滚预案。\n" +
                        "2. 分批验证结果，在单页导出超出高度阈值时自动按安全边界切分为带页码的图片。",
                    time = Instant.parse("2026-12-15T09:0$turn:30Z"),
                ),
            )
        }

        rule.setContent {
            CompositionLocalProvider(LocalRippleConfiguration provides null) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ChatExportContent(
                        title = "多页长图自动分页验证",
                        agent = "Persona",
                        offersQuestions = false,
                        includeQuestions = false,
                        onToggleIncludeQuestions = { true },
                        loadMessages = { longMessages },
                        preferences = InMemoryChatExportPreferences(include = false, heading = true),
                        // Tight per-page height cap to exercise real multi-page block splitting and numbered footers.
                        maxPageHeightPxOverride = 950,
                        onShareFiles = { files -> sharedFiles = files; true },
                        onDismiss = {},
                    )
                }
            }
        }

        awaitExportReady()

        rule.onNodeWithTag("export-page-strip", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("export-page-heading-1", useUnmergedTree = true).assertExists()
        captureTag("chat-export-page", "multipage-preview-glass-light")

        rule.onNodeWithTag("export-share-button", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertTrue("Expected at least 3 paginated PNGs, got ${sharedFiles.size}", sharedFiles.size >= 3)
        sharedFiles.forEachIndexed { index, file ->
            assertEquals("Persona-${index + 1}.png", file.name)
            val bmp = BitmapFactory.decodeFile(file.absolutePath)
            assertNotNull("Page ${index + 1} must decode cleanly", bmp)
            assertTrue("Page ${index + 1} height ${bmp!!.height} must respect page cap", bmp.height <= 1050)
            bmp.recycle()
            if (index < 3) file.copyTo(File(shotsDir(), "multipage-page-${index + 1}.png"), overwrite = true)
        }
    }

    @Test
    fun photoOnlyUserBubbleOmitsDuplicatePlaceholderWhenPhotosLoadedAndFallsBackWhenEmpty() {
        val loadedPhoto = Bitmap.createBitmap(160, 120, Bitmap.Config.ARGB_8888)
        var showLoaded by mutableStateOf(true)
        val photoOnlyMsg = ExportMessage(
            id = "u-photo",
            role = ForwardMessage.Role.User,
            author = "我",
            text = "",
            photos = listOf("photos/a.jpg"),
            hasImages = true,
        )
        try {
            rule.setContent {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ExportUserBubbleBlock(
                        message = photoOnlyMsg,
                        photos = if (showLoaded) listOf(loadedPhoto) else emptyList(),
                    )
                }
            }
            rule.waitForIdle()
            val placeholder = context.getString(R.string.chat_export_image_placeholder)
            assertEquals(
                "Loaded photo grid must not render a duplicate $placeholder bubble",
                0,
                rule.onAllNodesWithText(placeholder, useUnmergedTree = true).fetchSemanticsNodes().size,
            )

            showLoaded = false
            rule.waitForIdle()
            assertEquals(
                "When photo loading fails, fallback $placeholder bubble should render",
                1,
                rule.onAllNodesWithText(placeholder, useUnmergedTree = true).fetchSemanticsNodes().size,
            )
        } finally {
            loadedPhoto.recycle()
        }
    }

    @Test
    fun emptySanitizedUserMessageDoesNotStallExportPreview() {
        var sharedFiles by mutableStateOf<List<File>>(emptyList())
        val messages = listOf(
            ExportMessage("u-empty", ForwardMessage.Role.User, "我", text = "", photos = emptyList(), hasImages = false),
            ExportMessage("a1", ForwardMessage.Role.Agent, "Claude", text = "只保留非空回答也能顺利导出。"),
        )
        rule.setContent {
            CompositionLocalProvider(LocalRippleConfiguration provides null) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ChatExportContent(
                        title = "空正文过滤验证",
                        agent = "Claude",
                        offersQuestions = false,
                        includeQuestions = false,
                        onToggleIncludeQuestions = { true },
                        loadMessages = { messages },
                        preferences = InMemoryChatExportPreferences(include = false, heading = false),
                        onShareFiles = { files -> sharedFiles = files; true },
                        onDismiss = {},
                    )
                }
            }
        }
        awaitExportReady()
        rule.onNodeWithTag("export-share-button", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(1, sharedFiles.size)
        assertTrue(sharedFiles.single().exists() && sharedFiles.single().length() > 500L)
    }
}
