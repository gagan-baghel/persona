package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.pagePadding
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.ToolCall
import persona.core.domain.lines.WorkItem
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ContextInspectorUiTest {
    @get:Rule val rule = createComposeRule()

    private fun outDir(): File? =
        (System.getenv("PERSONA_CONTEXT_INSPECTOR_SHOTS") ?: System.getProperty("persona.contextInspectorShots"))
            ?.takeIf(String::isNotBlank)
            ?.let { dir -> File(dir).also { it.mkdirs() } }

    private fun saveShot(name: String) {
        val dir = outDir() ?: return
        val bitmap: Bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        File(dir, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun sampleInspection(chinese: Boolean = false): ContextInspection {
        val sys = Item(
            id = "sys-1",
            role = "system",
            kind = "text",
            text = if (chinese) {
                "工作区约定：保持改动聚焦、严格使用设计系统 Token、禁止修改核心路径并补充端到端验证用例。".repeat(24)
            } else {
                "Workspace rule: keep changes focused, use design system tokens only, avoid core paths, and add verification tests. ".repeat(14)
            },
        )
        val user = Item(
            id = "u-1",
            role = "user",
            kind = "text",
            text = if (chinese) {
                """<persona-context kind="memory" title="发布检查清单">${"确认 360dp 窄屏无裁切、无重叠，明暗模式对比度清晰，按钮热区不小于 48dp。".repeat(48)}</persona-context>请分析最近一次构建日志里耗时最长的步骤。"""
            } else {
                """<persona-context kind="memory" title="Release checklist">${"Verify 360dp narrow layout, dark mode contrast, and 48dp minimum touch targets. ".repeat(36)}</persona-context>Analyze the slowest step in the latest build log."""
            },
        )
        val injected = Item(
            id = "inj-1",
            role = "user",
            kind = "text",
            injected = Injected(
                title = if (chinese) "任务上下文" else "Task context",
                line = if (chinese) "关联模块：android/feature/chat" else "Target module: android/feature/chat",
                detail = if (chinese) "仅统计客户端已加载的消息。" else "Inspect loaded messages only.",
            ),
        )
        val toolUse = Item(
            id = "tool-1",
            role = "assistant",
            kind = "tool_use",
            toolUseId = "call-1",
            toolName = "Read",
            toolInput = buildJsonObject {
                put("path", "android/feature/chat/src/main/kotlin/persona/feature/chat/ContextInspector.kt")
                put("limit", 120)
            },
        )
        val toolResultLines = (1..140).joinToString("\n") { idx ->
            if (chinese) "第 $idx 行：gradle 任务 :feature:chat:testDebugUnitTest 编译输出详情"
            else "Line $idx: gradle task :feature:chat:testDebugUnitTest output sample"
        }
        val toolResult = Item(
            id = "tool-res-1",
            role = "user",
            kind = "tool_result",
            toolUseId = "call-1",
            text = toolResultLines,
        )
        val reply = Item(
            id = "a-1",
            role = "assistant",
            kind = "text",
            text = if (chinese) "主要耗时来自资源合并和单元测试初始化，已定位到具体任务。" else "Most time was spent in resource merging and unit test initialization.",
        )
        val unlocatable = Item(
            id = "offscreen-1",
            role = "assistant",
            kind = "text",
            text = if (chinese) "这条历史回复尚未映射到本地可见行。" else "This older reply is not mapped to a visible chat row.",
        )

        val lines = listOf(
            ChatLine.Row(ChatRow("notice", LineItem(sys))),
            ChatLine.Row(ChatRow("user", LineItem(user))),
            ChatLine.Row(ChatRow("injected", LineItem(injected))),
            ChatLine.Work(
                id = "work-1",
                steps = listOf(
                    WorkItem.Tool(ToolCall(LineItem(toolUse), LineItem(toolResult), emptyList())),
                ),
                live = false,
                start = null,
                end = null,
                open = false,
            ),
            ChatLine.Row(ChatRow("reply", LineItem(reply))),
        )
        return ContextInspector.build(
            items = listOf(sys, user, injected, toolUse, toolResult, reply, unlocatable),
            lines = lines,
            contextTokens = 48_000L,
            contextWindow = 200_000L,
            hasOlder = true,
        )
    }

    @Test
    fun threeLayerProgressiveDrillDownJumpAntiDoubleTapAndNarrowBounds() {
        val inspection = sampleInspection(chinese = false)
        val jumped = mutableListOf<String>()
        var dismissed = 0

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .testTag("shot-root")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(top = Tokens.Space.l),
                ) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(max = 700.dp)
                            .clip(PersonaTheme.shapes.sheetShape)
                            .background(PersonaTheme.palette.surfaceOpaque)
                            .padding(horizontal = pagePadding, vertical = Tokens.Space.l),
                    ) {
                        ContextInspectorContent(
                            inspection = inspection,
                            onDismiss = { dismissed++ },
                            onJumpToMessage = { jumped += it },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Layer 1: Overview visible with share bar and 48dp+ touch targets within 360dp width
        rule.onNodeWithTag("context-inspector-overview").assertIsDisplayed()
        rule.onNodeWithTag("context-inspector-share-bar").assertIsDisplayed()
        val turnsRow = rule.onNodeWithTag("context-inspector-bucket-TurnsAndOutputs")
        turnsRow.assertIsDisplayed()
        val turnsBounds = turnsRow.getUnclippedBoundsInRoot()
        assertTrue("Expected >= 48dp touch height, got ${turnsBounds.height}", turnsBounds.height >= 48.dp)
        assertTrue("Expected row within 360dp width, got right=${turnsBounds.right}", turnsBounds.right <= 360.dp)

        saveShot("en-light-overview.png")

        // Layer 2: Tap Turns & outputs category to drill down
        turnsRow.performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("context-inspector-bucket-detail").assertIsDisplayed()
        val tabBounds = rule.onNodeWithTag("context-inspector-tab-TurnsAndOutputs").getUnclippedBoundsInRoot()
        assertTrue("Expected >= 48dp tab height, got ${tabBounds.height}", tabBounds.height >= 48.dp)
        assertTrue("Expected tab within 360dp width, got right=${tabBounds.right}", tabBounds.right <= 360.dp)

        // Tap heaviest tool segment to open Layer 3 preview
        val toolSegment = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs).segments.first { it.itemId == "tool-1" }
        val segNode = rule.onNodeWithTag("context-inspector-segment-${toolSegment.id}")
        segNode.assertIsDisplayed()
        assertTrue(segNode.getUnclippedBoundsInRoot().height >= 48.dp)
        segNode.performClick()
        rule.waitForIdle()

        // Layer 3: Bounded payload preview, truncation note, Copy & Jump buttons without overlap
        rule.onNodeWithTag("context-inspector-preview").assertIsDisplayed()
        rule.onNodeWithTag("context-inspector-preview-text").assertIsDisplayed()
        rule.onNodeWithTag("context-inspector-truncated-note").assertIsDisplayed()
        val copyBounds = rule.onNodeWithTag("context-inspector-copy").getUnclippedBoundsInRoot()
        val jumpBounds = rule.onNodeWithTag("context-inspector-jump").getUnclippedBoundsInRoot()
        assertTrue("Copy button height >= 48dp, got ${copyBounds.height}", copyBounds.height >= 48.dp)
        assertTrue("Jump button height >= 48dp, got ${jumpBounds.height}", jumpBounds.height >= 48.dp)
        assertTrue("Copy and Jump must not overlap", copyBounds.right <= jumpBounds.left)
        assertTrue("Jump button must stay inside 360dp width", jumpBounds.right <= 360.dp)

        saveShot("en-light-preview-jump.png")

        // Rapid double click on Jump fires callback & dismiss at most once
        rule.onNodeWithTag("context-inspector-jump").performClick()
        rule.onNodeWithTag("context-inspector-jump").performClick()
        rule.waitForIdle()
        assertEquals(listOf("tool-1"), jumped)
        assertEquals(1, dismissed)
    }

    @Test
    fun unlocatableEntryHidesJumpButtonAndBackNavigatesAcrossLayers() {
        val inspection = sampleInspection(chinese = false)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).background(PersonaTheme.palette.surfaceOpaque).padding(pagePadding)) {
                    ContextInspectorContent(
                        inspection = inspection,
                        onDismiss = {},
                        onJumpToMessage = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("context-inspector-bucket-TurnsAndOutputs").performClick()
        rule.waitForIdle()
        val unlocatable = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs).segments.first { it.itemId == "offscreen-1" }
        rule.onNodeWithTag("context-inspector-segment-${unlocatable.id}").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("context-inspector-preview").assertIsDisplayed()
        rule.onNodeWithTag("context-inspector-jump").assertDoesNotExist()
        rule.onNodeWithTag("context-inspector-jump-unavailable").assertIsDisplayed()
        rule.onNodeWithTag("context-inspector-copy").assertIsDisplayed()

        // Back returns to Layer 2, then Layer 1
        rule.onNodeWithTag("context-inspector-back").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("context-inspector-bucket-detail").assertIsDisplayed()

        rule.onNodeWithTag("context-inspector-back").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("context-inspector-overview").assertIsDisplayed()
    }

    @Test
    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun exportChineseDarkShotsAndVerify360dpNarrowLayout() {
        val inspection = sampleInspection(chinese = true)
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .testTag("shot-root")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(top = Tokens.Space.l),
                ) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(max = 700.dp)
                            .clip(PersonaTheme.shapes.sheetShape)
                            .background(PersonaTheme.palette.surfaceOpaque)
                            .padding(horizontal = pagePadding, vertical = Tokens.Space.l),
                    ) {
                        ContextInspectorContent(
                            inspection = inspection,
                            onDismiss = {},
                            onJumpToMessage = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("context-inspector-overview").assertIsDisplayed()
        val turnsRow = rule.onNodeWithTag("context-inspector-bucket-TurnsAndOutputs")
        assertTrue(turnsRow.getUnclippedBoundsInRoot().height >= 48.dp)
        assertTrue(turnsRow.getUnclippedBoundsInRoot().right <= 360.dp)

        saveShot("zh-dark-overview.png")

        // Tap top loaded item directly to open Layer 3 preview in ZH Dark
        val topSeg = inspection.topSegments.first()
        rule.onNodeWithTag("context-inspector-overview").performScrollToKey("top:${topSeg.id}")
        rule.onNodeWithTag("context-inspector-top-${topSeg.id}").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("context-inspector-preview").assertIsDisplayed()
        val copyBounds = rule.onNodeWithTag("context-inspector-copy").getUnclippedBoundsInRoot()
        val jumpBounds = rule.onNodeWithTag("context-inspector-jump").getUnclippedBoundsInRoot()
        assertTrue(copyBounds.height >= 48.dp)
        assertTrue(jumpBounds.height >= 48.dp)
        assertTrue(copyBounds.right <= jumpBounds.left)
        assertTrue(jumpBounds.right <= 360.dp)

        saveShot("zh-dark-preview-jump.png")
    }

    @Test
    fun sessionOverviewExposesInspectContextEntryAndTriggersCallback() {
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun info(session: Session) = SessionInfo(
                sessionId = session.sessionId,
                cwd = "/repo/app",
                model = "claude-opus-5",
                contextTokens = 48_000,
                turns = 3,
                outputTokens = 8_000,
            )
        }
        val state = ChatChromeState(res, actions, CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate), {}, {})
        val session = Session(
            machineId = "mac",
            sessionId = "s-ctx",
            title = "Context test",
            cwd = "/repo/app",
            agent = "claude",
            state = "idle",
            contextTokens = 48_000,
            contextWindow = 200_000,
        )
        var inspected = 0
        var dismissed = 0

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                SessionOverviewSheet(
                    session = session,
                    machine = Machine("mac", "MacBook", online = true),
                    machines = listOf(Machine("mac", "MacBook", online = true)),
                    childRows = emptyList(),
                    state = state,
                    onInspectContext = { inspected++ },
                    onDismiss = { dismissed++ },
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("session-overview-list").performScrollToKey("ctx:inspect")
        rule.onNodeWithTag("overview-inspect-context").assertIsDisplayed().performClick()
        rule.waitForIdle()

        assertEquals(1, inspected)
        assertEquals(1, dismissed)
        rule.onNodeWithText("Inspect context").assertExists()
    }
}
