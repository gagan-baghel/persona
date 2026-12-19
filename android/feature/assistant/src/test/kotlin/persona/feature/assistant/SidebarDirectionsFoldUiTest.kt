package persona.feature.assistant

import android.content.Context
import android.graphics.Bitmap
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
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.LeaderCounts
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.JAssistantSwitcherHeader
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.LocalHomeDrawer
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class SidebarDirectionsFoldUiTest {
    @get:Rule val rule = createComposeRule()

    private val context get() = ApplicationProvider.getApplicationContext<Context>()

    @Before
    @After
    fun clearPreferences() {
        context.getSharedPreferences(SidebarFoldStore.PREFS_NAME, Context.MODE_PRIVATE).edit().clear().commit()
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun sampleGroups(zh: Boolean = false): ConversationGroups {
        val now = Instant.now()
        val main = Session(
            machineId = "hub",
            sessionId = "main",
            title = if (zh) "主对话" else "Main chat",
            status = "idle",
            updatedAt = now.minusSeconds(60).toString(),
        )
        val namesList = if (zh) {
            listOf("周末出行", "家居改造", "书单整理", "家庭预算", "健身计划", "园艺笔记")
        } else {
            listOf("Weekend Trip", "Home Renovation", "Reading List", "Family Budget", "Fitness Plan", "Garden Notes")
        }
        val directions = listOf(
            Session("hub", "d1", title = namesList[0], status = "working", state = "working", updatedAt = now.minusSeconds(120).toString()),
            Session("hub", "d2", title = namesList[1], status = "idle", updatedAt = now.minusSeconds(300).toString()),
            Session("hub", "d3", title = namesList[2], status = "idle", state = "unread", updatedAt = now.minusSeconds(600).toString()),
            Session("hub", "d4", title = namesList[3], status = "blocked", state = "needs_you", updatedAt = now.minusSeconds(900).toString()),
            Session("hub", "d5", title = namesList[4], status = "working", state = "working", updatedAt = now.minusSeconds(1200).toString()),
            Session("hub", "d6", title = namesList[5], status = "done", state = "unread", updatedAt = now.minusSeconds(1800).toString()),
        )
        val recent = listOf(
            Session("hub", "r1", title = if (zh) "晚餐菜谱" else "Dinner ideas", status = "idle", updatedAt = now.minusSeconds(2400).toString()),
            Session("hub", "r2", title = if (zh) "节日清单" else "Holiday checklist", status = "idle", state = "unread", updatedAt = now.minusSeconds(3600).toString()),
        )
        return ConversationGroups(
            main = main,
            directions = directions,
            others = recent,
            recent = recent,
            names = directions.mapIndexed { idx, s -> s.sessionId to namesList[idx] }.toMap(),
            counts = mapOf(
                "d1" to LeaderCounts(running = true, needsYou = 0),
                "d4" to LeaderCounts(running = false, needsYou = 1),
            ),
        )
    }

    @Test fun defaultUntouchedStateShowsAllDirectionsWithoutOverflowRow() {
        val store = AppStyleStore(context)
        val groups = sampleGroups()
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store, LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = groups,
                            active = groups.main?.key,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                        )
                    }
                }
            }
        }
        for (title in listOf("Weekend Trip", "Home Renovation", "Reading List", "Family Budget", "Fitness Plan", "Garden Notes")) {
            rule.onNodeWithText(title).assertExists()
        }
        rule.onAllNodesWithTag("sidebar-directions-overflow-toggle").assertCountEquals(0)
        rule.onAllNodesWithTag("sidebar-directions-folded-tally").assertCountEquals(0)
        assertFalse(SidebarFoldStore(context).directionsFolded)
    }

    @Test fun wholeSectionCollapsePersistsShowsTallyAndRevealsActiveDirectionWithoutOverwritingPreference() {
        val store = AppStyleStore(context)
        val groups = sampleGroups()
        var active by mutableStateOf<SessionKey?>(groups.main?.key)
        var shadedPlace by mutableStateOf<String?>(null)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store, LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = groups,
                            active = active,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                            shadedPlace = shadedPlace,
                        )
                    }
                }
            }
        }

        // Collapse Directions section -> hides all direction rows, persists preference, shows header StateTally.
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        assertTrue(SidebarFoldStore(context).directionsFolded)
        rule.onNodeWithText("Weekend Trip").assertDoesNotExist()
        rule.onNodeWithText("Garden Notes").assertDoesNotExist()
        rule.onNodeWithTag("sidebar-directions-folded-tally").assertExists()

        // Selecting a Direction reveals the section visually without overwriting persisted directionsFolded = true.
        rule.runOnIdle { active = SessionKey("hub", "d2") }
        rule.waitForIdle()
        rule.onNodeWithText("Home Renovation").assertExists()
        assertTrue("Auto-reveal must not overwrite persisted fold preference", SidebarFoldStore(context).directionsFolded)

        // Switching away to Main restores collapsed state.
        rule.runOnIdle { active = groups.main?.key }
        rule.waitForIdle()
        rule.onNodeWithText("Home Renovation").assertDoesNotExist()
        rule.onNodeWithTag("sidebar-directions-folded-tally").assertExists()

        // Switching to a place root (Inbox) while active is a Direction keeps collapsed state.
        rule.runOnIdle { active = SessionKey("hub", "d2"); shadedPlace = AssistantSidebarShade.Inbox }
        rule.waitForIdle()
        rule.onNodeWithText("Home Renovation").assertDoesNotExist()

        // Tapping header while collapsed reopens and persists false.
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        assertFalse(SidebarFoldStore(context).directionsFolded)
        rule.onNodeWithText("Weekend Trip").assertExists()
    }

    @Test fun overflowFoldingShowsToggleWithHiddenTallySurfacesActiveOverflowAndUpdatesLive() {
        val store = AppStyleStore(context)
        store.setDirectionsMaxVisible(3)
        val groups = sampleGroups()
        var active by mutableStateOf<SessionKey?>(groups.main?.key)
        var fullWindowSearch by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store, LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = groups,
                            active = active,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                            fullWindowSearch = fullWindowSearch,
                        )
                    }
                }
            }
        }

        // First 3 directions visible, remaining 3 behind "Show 3 more" + trailing StateTally.
        rule.onNodeWithText("Weekend Trip").assertExists()
        rule.onNodeWithText("Home Renovation").assertExists()
        rule.onNodeWithText("Reading List").assertExists()
        rule.onNodeWithText("Family Budget").assertDoesNotExist()
        rule.onNodeWithText("Fitness Plan").assertDoesNotExist()
        rule.onNodeWithText("Garden Notes").assertDoesNotExist()
        rule.onNodeWithText("Show 3 more").assertExists()
        rule.onNodeWithTag("sidebar-directions-overflow-tally", useUnmergedTree = true).assertExists()

        // Expand overflow -> all 6 visible, toggle says "Show less", tally disappears.
        rule.onNodeWithTag("sidebar-directions-overflow-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Family Budget").assertExists()
        rule.onNodeWithText("Fitness Plan").assertExists()
        rule.onNodeWithText("Garden Notes").assertExists()
        rule.onNodeWithText("Show less").assertExists()
        rule.onAllNodesWithTag("sidebar-directions-overflow-tally", useUnmergedTree = true).assertCountEquals(0)

        // Collapse overflow again.
        rule.onNodeWithTag("sidebar-directions-overflow-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Family Budget").assertDoesNotExist()
        rule.onNodeWithText("Show 3 more").assertExists()

        // Selecting an overflow direction (d5 = Fitness Plan) keeps it visible and updates overflow count to 2.
        rule.runOnIdle { active = SessionKey("hub", "d5") }
        rule.waitForIdle()
        rule.onNodeWithText("Fitness Plan").assertExists()
        rule.onNodeWithText("Family Budget").assertDoesNotExist()
        rule.onNodeWithText("Show 2 more").assertExists()

        // Live setting update via AppStyleStore: 5 -> Show 1 more, 0 -> no overflow row.
        rule.runOnIdle {
            active = groups.main?.key
            store.setDirectionsMaxVisible(5)
        }
        rule.waitForIdle()
        rule.onNodeWithText("Fitness Plan").assertExists()
        rule.onNodeWithText("Garden Notes").assertDoesNotExist()
        rule.onNodeWithText("Show 1 more").assertExists()

        // Wide mode also supports overflow toggle & whole-section collapse cleanly.
        rule.runOnIdle {
            store.setDirectionsMaxVisible(3)
            fullWindowSearch = true
        }
        rule.waitForIdle()
        rule.onNodeWithText("Show 3 more").assertExists()
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Weekend Trip").assertDoesNotExist()
        rule.onNodeWithTag("sidebar-directions-folded-tally", useUnmergedTree = true).assertExists()
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        rule.runOnIdle { store.setDirectionsMaxVisible(0) }
        rule.waitForIdle()
        rule.onNodeWithText("Garden Notes").assertExists()
        rule.onAllNodesWithTag("sidebar-directions-overflow-toggle").assertCountEquals(0)
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun captureEnglishSidebarShots() {
        val outDir = System.getenv("PERSONA_DIRECTIONS_SHOTS")?.let(::File) ?: return
        outDir.mkdirs()
        val store = AppStyleStore(context)
        store.setDirectionsMaxVisible(3)
        val groups = sampleGroups(zh = false)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store, LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = groups,
                            active = groups.main?.key,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                            onInbox = {},
                            inboxCount = 2,
                            onTodos = {},
                            todoCount = 3,
                            switcher = { head, trailing, _ ->
                                JAssistantSwitcherHeader(
                                    name = "Assistant",
                                    status = "Online",
                                    expanded = false,
                                    onClick = {},
                                    modifier = head,
                                    avatar = {},
                                    trailing = trailing,
                                )
                            },
                        )
                    }
                }
            }
        }
        // Light EN: overflow folded (Show 3 more + hidden tally)
        rule.waitForIdle()
        saveShot(outDir, "sidebar-directions-overflow-en-light.png")

        // Dark EN: whole-section collapsed (header + StateTally)
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        saveShot(outDir, "sidebar-directions-collapsed-en-dark.png")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun captureChineseSidebarShots() {
        val outDir = System.getenv("PERSONA_DIRECTIONS_SHOTS")?.let(::File) ?: return
        outDir.mkdirs()
        val store = AppStyleStore(context)
        store.setDirectionsMaxVisible(3)
        val groups = sampleGroups(zh = true)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store, LocalHomeDrawer provides true) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        AssistantDrawer(
                            query = "",
                            onQuery = {},
                            groups = groups,
                            active = groups.main?.key,
                            hasMain = true,
                            onEnd = null,
                            onMain = {},
                            onOpen = {},
                            onInfo = {},
                            onNew = {},
                            onSettings = {},
                            onInbox = {},
                            inboxCount = 2,
                            onTodos = {},
                            todoCount = 3,
                            switcher = { head, trailing, _ ->
                                JAssistantSwitcherHeader(
                                    name = "助手",
                                    status = "在线",
                                    expanded = false,
                                    onClick = {},
                                    modifier = head,
                                    avatar = {},
                                    trailing = trailing,
                                )
                            },
                        )
                    }
                }
            }
        }
        // Light ZH: overflow folded (再显示 3 个 + hidden tally)
        rule.waitForIdle()
        saveShot(outDir, "sidebar-directions-overflow-zh-light.png")

        // Dark ZH: whole-section collapsed (方向 + header tally)
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-directions-heading").performClick()
        rule.waitForIdle()
        saveShot(outDir, "sidebar-directions-collapsed-zh-dark.png")
    }

    private fun saveShot(dir: File, name: String) {
        val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        dir.resolve(name).outputStream().use { check(bmp.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }
}
