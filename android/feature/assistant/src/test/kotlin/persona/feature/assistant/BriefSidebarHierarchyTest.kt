package persona.feature.assistant

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isSelected
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Direction
import persona.core.contracts.DirectionAgent
import persona.core.contracts.DirectionCounts
import persona.core.contracts.DirectionTask
import persona.core.contracts.DirectionTaskState
import persona.core.contracts.DirectionTree
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.LeaderCounts
import persona.core.designsystem.AppStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JDirectionTreeGuide
import persona.core.designsystem.JIcon
import persona.core.designsystem.JShellDrawer
import persona.core.designsystem.LocalHomeDrawer
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.tasks.directionAgentFoldKey
import persona.core.domain.tasks.directionTaskFoldKey
import java.io.File
import java.time.Instant
import kotlin.math.abs

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1500dp-xhdpi")
class BriefSidebarHierarchyTest {
    @get:Rule val rule = createComposeRule()

    private val context get() = ApplicationProvider.getApplicationContext<Context>()
    private val minutesAgo = { m: Long -> Instant.now().minusSeconds(m * 60).toString() }

    @Before
    @After
    fun clearFolds() {
        context.getSharedPreferences(SidebarFoldStore.PREFS_NAME, Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/brief-sidebar-shots").also { it.mkdirs() }

    private fun saveShot(bitmap: Bitmap, name: String) {
        File(outDir(), "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private fun colorDistance(a: Int, b: Int): Int {
        val dr = abs(((a shr 16) and 0xFF) - ((b shr 16) and 0xFF))
        val dg = abs(((a shr 8) and 0xFF) - ((b shr 8) and 0xFF))
        val db = abs((a and 0xFF) - (b and 0xFF))
        return maxOf(dr, dg, db)
    }

    @Test fun directionLinesComputesNestedTreeGuidesAcrossLevels() {
        val parentAgent = DirectionAgent(
            machineId = "hub",
            sessionId = "a1",
            title = "主执行 Agent",
            state = "working",
            children = listOf(DirectionAgent(machineId = "hub", sessionId = "a1@sub", title = "验证子 Agent", state = "working")),
        )
        val secondAgent = DirectionAgent(machineId = "hub", sessionId = "a2", title = "巡检 Agent", state = "idle")
        val direction = Direction(
            id = "dir-guides-unit",
            name = "个人项目",
            tasks = listOf(
                DirectionTask("t1", "优化第1幕镜头", DirectionTaskState.Working, listOf(parentAgent, secondAgent)),
                DirectionTask("t2", "制作2D日漫预告", DirectionTaskState.Planned),
            ),
        )
        val openSet = setOf(
            directionTaskFoldKey("dir-guides-unit", "t1"),
            directionAgentFoldKey("t1", parentAgent.key),
        )
        val lines = directionLines(direction, openSet)
        assertEquals(5, lines.size)
        assertEquals(
            listOf(JDirectionTreeGuide(level = 0, first = true, last = false)),
            lines[0].guides,
        )
        assertEquals(
            listOf(
                JDirectionTreeGuide(level = 0, first = false, last = false),
                JDirectionTreeGuide(level = 1, first = true, last = false),
            ),
            lines[1].guides,
        )
        assertEquals(
            listOf(
                JDirectionTreeGuide(level = 0, first = false, last = false),
                JDirectionTreeGuide(level = 1, first = false, last = false),
                JDirectionTreeGuide(level = 2, first = true, last = true),
            ),
            lines[2].guides,
        )
        assertEquals(
            listOf(
                JDirectionTreeGuide(level = 0, first = false, last = false),
                JDirectionTreeGuide(level = 1, first = false, last = true),
            ),
            lines[3].guides,
        )
        assertEquals(
            listOf(JDirectionTreeGuide(level = 0, first = false, last = true)),
            lines[4].guides,
        )
    }

    @Test fun selectedConversationRowUsesChatCircleNotCheckCircleAndSpansFullHeight() {
        val session = Session(
            machineId = "hub",
            sessionId = "proj-icon-check",
            title = "个人项目",
            status = "idle",
            tags = listOf("创作"),
            lastText = "已完成分镜与声画时间轴对齐。",
            updatedAt = minutesAgo(3),
            assistant = true,
        )
        var style by mutableStateOf(AppStyle.Brief)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Column(Modifier.background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    Box(Modifier.testTag("conv-row").width(320.dp)) {
                        ConversationRow(
                            session = session,
                            selected = true,
                            onOpen = {},
                            onEnd = null,
                            position = GroupPosition.Single,
                        )
                    }
                    Box(Modifier.testTag("ref-chat").background(PersonaTheme.palette.statusSurface)) {
                        JIcon(
                            PhIcons.ChatCircle, null, selected = true,
                            tint = if (style == AppStyle.Brief) PersonaTheme.palette.ink else PersonaTheme.palette.accent,
                        )
                    }
                    Box(Modifier.testTag("ref-check").background(PersonaTheme.palette.statusSurface)) {
                        JIcon(
                            PhIcons.CheckCircle, null, selected = true,
                            tint = if (style == AppStyle.Brief) PersonaTheme.palette.ink else PersonaTheme.palette.accent,
                        )
                    }
                }
            }
        }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            rule.runOnIdle { style = s; dark = d }
            rule.waitForIdle()
            rule.onNodeWithText("个人项目").assertIsSelected()
            rule.onAllNodes(isSelected()).assertCountEquals(1)

            val refChat = rule.onNodeWithTag("ref-chat").captureToImage().asAndroidBitmap()
            val refCheck = rule.onNodeWithTag("ref-check").captureToImage().asAndroidBitmap()
            assertFalse("reference ChatCircle and CheckCircle must differ ($s/$d)", refChat.sameAs(refCheck))

            val rowBitmap = rule.onNodeWithTag("conv-row").captureToImage().asAndroidBitmap()
            val iconLeftPx = with(rule.density) {
                (if (s == AppStyle.Glass) 16.dp else if (s == AppStyle.Board) 14.dp else 0.dp).roundToPx()
            }
            var bestChatDiff = Int.MAX_VALUE
            var checkDiffAtIconY = 0
            for (y0 in 0..(rowBitmap.height - refChat.height)) {
                var cDiff = 0
                var kDiff = 0
                for (dy in 0 until refChat.height) for (dx in 0 until refChat.width) {
                    val rowPx = rowBitmap.getPixel(iconLeftPx + dx, y0 + dy)
                    if (colorDistance(rowPx, refChat.getPixel(dx, dy)) > 24) cDiff++
                    if (colorDistance(rowPx, refCheck.getPixel(dx, dy)) > 24) kDiff++
                }
                if (cDiff < bestChatDiff) {
                    bestChatDiff = cDiff
                    checkDiffAtIconY = kDiff
                }
            }
            assertTrue(
                "$s/$d leading icon must match ChatCircle (diff=$bestChatDiff) rather than CheckCircle (diff=$checkDiffAtIconY)",
                bestChatDiff <= 8 && checkDiffAtIconY >= 80,
            )

            // Verify no top/bottom plate split: the selected plate color behind JRow matches the plate color behind the bottom status/time line.
            val sampleX = rowBitmap.width - with(rule.density) { 20.dp.roundToPx() }
            val topPlate = rowBitmap.getPixel(sampleX, with(rule.density) { 8.dp.roundToPx() })
            val bottomPlate = rowBitmap.getPixel(sampleX, rowBitmap.height - with(rule.density) { 4.dp.roundToPx() })
            assertEquals("$s/$d selected plate must span from top to bottom without split", topPlate, bottomPlate)
        }
    }

    @Test fun briefShellDrawerRendersUnclippedSelectionAndThreeLevelDirectionTreeInLightAndDark() {
        val main = Session(machineId = "hub", sessionId = "main-brief-shot", title = "主对话", status = "idle", assistant = true)
        val project = Session(
            machineId = "hub",
            sessionId = "proj-brief-shot",
            title = "个人项目",
            origin = "spawned",
            status = "idle",
            updatedAt = minutesAgo(3),
            lastText = "已完成第一幕镜头复查与渲染队列编排。",
            assistant = true,
        )
        val other = Session(
            machineId = "hub",
            sessionId = "other-brief-shot",
            title = "日常随记",
            status = "idle",
            updatedAt = minutesAgo(45),
            lastText = "周末书单与读书笔记。",
            assistant = true,
        )
        val agent1 = DirectionAgent(
            machineId = "hub",
            sessionId = "agent-render-shot",
            title = "重抽镜头 02/04 执行器",
            state = "working",
            children = listOf(DirectionAgent(machineId = "hub", sessionId = "agent-render-shot@sub", title = "色彩一致性校验子 Agent", state = "working")),
        )
        val agent2 = DirectionAgent(machineId = "hub", sessionId = "agent-audio-shot", title = "音轨卡点对齐 Agent", state = "idle")
        val tree = DirectionTree(
            listOf(
                Direction(
                    id = "proj-brief-shot",
                    name = "个人项目",
                    counts = DirectionCounts(working = 1, planned = 1),
                    tasks = listOf(
                        DirectionTask("t1-shot", "优化第1幕：重抽镜02/04并统一色调", DirectionTaskState.Working, listOf(agent1, agent2)),
                        DirectionTask("t2-shot", "制作《豆包×奶蛙》2D日漫预告", DirectionTaskState.Planned),
                    ),
                ),
            ),
        )
        val groups = ConversationGroups(
            main = main,
            directions = listOf(project),
            others = listOf(other),
            recent = listOf(other),
            names = mapOf("proj-brief-shot" to "个人项目"),
            counts = mapOf("proj-brief-shot" to LeaderCounts(running = false, needsYou = 0)),
            tree = tree,
        )

        var style by mutableStateOf(AppStyle.Brief)
        var dark by mutableStateOf(false)
        var active by mutableStateOf<SessionKey?>(project.key)
        var shadedPlace by mutableStateOf<String?>(null)

        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.testTag("shell-shot").width(392.dp).height(1120.dp)) {
                    JShellDrawer(
                        opened = true,
                        onDismiss = {},
                        drawer = {
                            AssistantDrawer(
                                query = "",
                                onQuery = {},
                                groups = groups,
                                active = active,
                                hasMain = true,
                                onEnd = null,
                                onMain = {},
                                onOpen = { active = it; shadedPlace = null },
                                onInfo = {},
                                onNew = {},
                                onSettings = {},
                                onInbox = {},
                                inboxCount = 2,
                                onTodos = {},
                                todoCount = 2,
                                onOpenTodo = {},
                                onOpenAgent = { shadedPlace = AssistantSidebarShade.agent(it) },
                                fullWindowSearch = true,
                                shadedPlace = shadedPlace,
                            )
                        },
                    ) {
                        Box(Modifier.width(392.dp).height(1120.dp).background(PersonaTheme.palette.background))
                    }
                }
            }
        }

        // Open direction -> Task 1 -> Parent Agent to expose all three levels + sub-Agent.
        rule.onNodeWithContentDescription("个人项目 的待办").performClick()
        rule.onNodeWithContentDescription("优化第1幕：重抽镜02/04并统一色调 的 Agent").performClick()
        rule.onNodeWithContentDescription("重抽镜头 02/04 执行器 的 Agent").performClick()
        rule.mainClock.advanceTimeBy(1_000)
        rule.waitForIdle()

        for (d in listOf(false, true)) {
            val tone = if (d) "dark" else "light"
            rule.runOnIdle {
                style = AppStyle.Brief
                dark = d
                active = project.key
                shadedPlace = null
            }
            Snapshot.sendApplyNotifications()
            rule.mainClock.advanceTimeBy(1_000)
            rule.waitForIdle()

            // 1. Exact alignment & indentation hierarchy in Brief:
            val parentTitleBounds = rule.onNodeWithText("个人项目", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val task1TextBounds = rule.onNodeWithText("优化第1幕：重抽镜02/04并统一色调", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val task2TextBounds = rule.onNodeWithText("制作《豆包×奶蛙》2D日漫预告", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val agent1TextBounds = rule.onNodeWithText("重抽镜头 02/04 执行器", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val subAgentTextBounds = rule.onNodeWithText("色彩一致性校验子 Agent", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot

            val expectedTaskTextOffsetPx = with(rule.density) { (Tokens.Space.Standard.l + Tokens.Space.s).toPx() }
            assertEquals(
                "Brief/$tone task leading icon aligns with parent title left (task text = parentTitle.left + 16dp icon + 8dp gap)",
                parentTitleBounds.left + expectedTaskTextOffsetPx,
                task1TextBounds.left,
                2f,
            )
            assertEquals("Brief/$tone sibling tasks align", task1TextBounds.left, task2TextBounds.left, 1f)
            assertTrue("Brief/$tone agent sits deeper than task", agent1TextBounds.left > task1TextBounds.left + with(rule.density) { 10.dp.toPx() })
            assertTrue("Brief/$tone sub-agent sits deeper than agent", subAgentTextBounds.left > agent1TextBounds.left + with(rule.density) { 12.dp.toPx() })

            // 2. Capture Brief with parent direction selected and verify unclipped 3dp ink bar + darkened plate + tree spine.
            val parentSelectedShot = rule.onNodeWithTag("shell-shot").captureToImage().asAndroidBitmap()
            saveShot(parentSelectedShot, "robolectric-brief-$tone-selected-parent")
            val parentRowBounds = rule.onNodeWithText("个人项目").fetchSemanticsNode().boundsInRoot
            val inkBarX = with(rule.density) { 5.dp.roundToPx() }
            val parentMidY = ((parentRowBounds.top + parentRowBounds.bottom) / 2f).toInt()
            val outerMarginColor = parentSelectedShot.getPixel(1, parentMidY)
            val inkBarColor = parentSelectedShot.getPixel(inkBarX, parentMidY)
            assertNotEquals("Brief/$tone 3dp ink bar is visible inside drawer left margin (not clipped)", outerMarginColor, inkBarColor)

            // 3. Switch selection to the associated Agent and verify single selection + tree spine coexistence.
            rule.runOnIdle { shadedPlace = AssistantSidebarShade.agent(agent1.key) }
            Snapshot.sendApplyNotifications()
            rule.mainClock.advanceTimeBy(1_000)
            rule.waitForIdle()
            rule.onNodeWithText("重抽镜头 02/04 执行器").assertIsSelected()
            rule.onAllNodes(isSelected()).assertCountEquals(1)
            val agentSelectedShot = rule.onNodeWithTag("shell-shot").captureToImage().asAndroidBitmap()
            saveShot(agentSelectedShot, "robolectric-brief-$tone-selected-agent")

            val agentRowBounds = rule.onNodeWithText("重抽镜头 02/04 执行器").fetchSemanticsNode().boundsInRoot
            val agentMidY = ((agentRowBounds.top + agentRowBounds.bottom) / 2f).toInt()
            val spineCenterPx = with(rule.density) { 27.dp.roundToPx() }
            val plateRefPx = agentSelectedShot.getPixel(with(rule.density) { 19.dp.roundToPx() }, agentMidY)
            val spineVisible = (-2..2).any { dx -> agentSelectedShot.getPixel(spineCenterPx + dx, agentMidY) != plateRefPx }
            assertTrue("Brief/$tone primary tree spine remains visible over selected Agent plate", spineVisible)
        }

        // Also capture Board and Glass light/dark to confirm zero visual or semantic regressions.
        for (otherStyle in listOf(AppStyle.Board, AppStyle.Glass)) for (d in listOf(false, true)) {
            val tone = if (d) "dark" else "light"
            rule.runOnIdle {
                style = otherStyle
                dark = d
                active = project.key
                shadedPlace = null
            }
            Snapshot.sendApplyNotifications()
            rule.mainClock.advanceTimeBy(1_000)
            rule.waitForIdle()
            rule.onNodeWithText("个人项目").assertIsSelected()
            rule.onAllNodes(isSelected()).assertCountEquals(1)
            val shot = rule.onNodeWithTag("shell-shot").captureToImage().asAndroidBitmap()
            saveShot(shot, "robolectric-${otherStyle.name.lowercase()}-$tone-selected-parent")
        }
    }

    @Test fun compactDrawerBranchMaintainsStrictParentTaskAgentIndentation() {
        val lead = Session(machineId = "hub", sessionId = "compact-indent-dir", title = "个人项目", status = "idle", assistant = true)
        val agent = DirectionAgent(
            machineId = "hub",
            sessionId = "compact-a1",
            title = "主 Agent",
            state = "working",
            children = listOf(DirectionAgent(machineId = "hub", sessionId = "compact-a1@sub", title = "子 Agent", state = "working")),
        )
        val tree = DirectionTree(
            listOf(
                Direction(
                    id = "compact-indent-dir",
                    name = "个人项目",
                    tasks = listOf(DirectionTask("compact-t1", "子任务一", DirectionTaskState.Working, listOf(agent))),
                ),
            ),
        )
        val groups = ConversationGroups(main = null, directions = listOf(lead), names = mapOf("compact-indent-dir" to "个人项目"), tree = tree)
        var style by mutableStateOf(AppStyle.Brief)
        var dark by mutableStateOf(false)
        var fullWindowSearch by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeDrawer provides (style == AppStyle.Glass)) {
                    Box(Modifier.testTag("compact-shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.surfaceOpaque)) {
                        AssistantDrawer(
                            query = "", onQuery = {}, groups = groups, active = lead.key, hasMain = false,
                            onEnd = null, onMain = {}, onOpen = {}, onInfo = {}, onNew = {}, onSettings = {},
                            fullWindowSearch = fullWindowSearch,
                        )
                    }
                }
            }
        }
        rule.onNodeWithContentDescription("个人项目 的待办").performClick()
        rule.onNodeWithContentDescription("子任务一 的 Agent").performClick()
        rule.onNodeWithContentDescription("主 Agent 的 Agent").performClick()

        for (wide in listOf(false, true)) for (s in AppStyle.entries) for (d in listOf(false, true)) {
            rule.runOnIdle { fullWindowSearch = wide; style = s; dark = d }
            Snapshot.sendApplyNotifications()
            rule.waitForIdle()

            val parentLeft = rule.onNodeWithText("个人项目", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left
            val taskLeft = rule.onNodeWithText("子任务一", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left
            val agentLeft = rule.onNodeWithText("主 Agent", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left
            val subAgentLeft = rule.onNodeWithText("子 Agent", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot.left

            assertTrue("wide=$wide $s/$d task ($taskLeft) > parent ($parentLeft)", taskLeft > parentLeft + with(rule.density) { 12.dp.toPx() })
            assertTrue("wide=$wide $s/$d agent ($agentLeft) > task ($taskLeft)", agentLeft > taskLeft + with(rule.density) { 10.dp.toPx() })
            assertTrue("wide=$wide $s/$d sub-agent ($subAgentLeft) > agent ($agentLeft)", subAgentLeft > agentLeft + with(rule.density) { 10.dp.toPx() })

            if (!wide && s == AppStyle.Brief) {
                val shot = rule.onNodeWithTag("compact-shot").captureToImage().asAndroidBitmap()
                val taskBounds = rule.onNodeWithText("子任务一", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
                val midY = ((taskBounds.top + taskBounds.bottom) / 2f).toInt()
                val spineX = with(rule.density) { 42.dp.roundToPx() }
                val bgPx = shot.getPixel(with(rule.density) { 18.dp.roundToPx() }, midY)
                val spineDrawn = (-2..2).any { dx -> shot.getPixel(spineX + dx, midY) != bgPx }
                assertTrue("narrow Brief/$d draws level-0 tree spine beneath parent chevron", spineDrawn)
            }
        }
    }
}
