package persona.feature.assistant

import android.graphics.Bitmap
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
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Session
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class SidebarAllChatsTotalUiTest {
    @get:Rule val rule = createComposeRule()

    private fun ago(minutes: Long): String = Instant.now().minusSeconds(minutes * 60).toString()

    private fun sampleSnapshot(unarchivedChatCount: Int?, chats: List<Session>): AssistantSnapshot =
        AssistantSnapshot(
            mainSession = chats.firstOrNull()?.key,
            conversations = chats,
            sidebarUnarchivedChatCount = unarchivedChatCount,
        )

    private fun maybeWriteShot(name: String) {
        val dirPath = System.getenv("PERSONA_CHAT_TOTAL_SHOTS_DIR")?.takeIf(String::isNotBlank)
            ?: System.getProperty("persona.chatTotalShotsDir")?.takeIf(String::isNotBlank)
            ?: return
        val dir = File(dirPath).apply { mkdirs() }
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun narrowDrawerShowsPositiveExplicitZeroAndOmitsCountOnOlderHubWithoutOverlap() {
        val main = Session(machineId = "hub", sessionId = "main", title = "Main chat", status = "idle", updatedAt = ago(1), assistant = true)
        val trip = Session(machineId = "hub", sessionId = "c1", title = "Autumn Kyoto itinerary", status = "idle", updatedAt = ago(5), assistant = true)
        val notes = Session(machineId = "hub", sessionId = "c2", title = "Weekly reading notes", status = "done", updatedAt = ago(15), assistant = true)
        val older = Session(machineId = "hub", sessionId = "c3", title = "Home network checklist", status = "idle", updatedAt = ago(45), assistant = true)
        val words = ConversationWords("New chat", "Continue", "Continue: %s", "Background supervisor")

        var snapshot by mutableStateOf(sampleSnapshot(12, listOf(main, trip, notes, older)))
        var fullWindow by mutableStateOf(false)

        rule.setContent {
            val groups = conversationGroups(snapshot, "", words)
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                    AssistantDrawer(
                        query = "",
                        onQuery = {},
                        groups = groups,
                        active = main.key,
                        hasMain = groups.main != null,
                        onEnd = null,
                        onMain = {},
                        onOpen = {},
                        onInfo = {},
                        onNew = {},
                        onSettings = {},
                        fullWindowSearch = fullWindow,
                    )
                }
            }
        }

        // Positive count on narrow 360dp drawer: title and trailing count do not overlap or clip.
        val rowNode = rule.onNodeWithTag("sidebar-all-chats").performScrollTo().fetchSemanticsNode()
        val totalNode = rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).fetchSemanticsNode()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("12")
        assertEquals(
            listOf("12 unarchived chats"),
            totalNode.config[SemanticsProperties.ContentDescription],
        )
        assertTrue("Count must stay inside row right bound", totalNode.boundsInRoot.right <= rowNode.boundsInRoot.right)
        assertTrue("Count must stay inside row vertical bounds", totalNode.boundsInRoot.top >= rowNode.boundsInRoot.top && totalNode.boundsInRoot.bottom <= rowNode.boundsInRoot.bottom)
        maybeWriteShot("en-light-narrow-12")

        // Expanding All chats keeps the server total visible on the header row.
        rule.onNodeWithTag("sidebar-all-chats").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("12")
        maybeWriteShot("en-light-narrow-expanded-12")

        // Wide/tablet sidebar path renders the same server total via DrawerItem/JRow.
        fullWindow = true
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats").performScrollTo()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("12")
        maybeWriteShot("en-light-wide-12")

        // Explicit zero stays clearly visible even when the local conversation list is empty.
        fullWindow = false
        snapshot = AssistantSnapshot(mainSession = null, conversations = emptyList(), sidebarUnarchivedChatCount = 0)
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats").performScrollTo()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("0")
        assertEquals(
            listOf("0 unarchived chats"),
            rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).fetchSemanticsNode().config[SemanticsProperties.ContentDescription],
        )
        maybeWriteShot("en-light-narrow-zero")

        // Older hub omits sidebar.unarchived_chat_count: keep All chats row clean with zero fabricated count.
        snapshot = sampleSnapshot(null, listOf(main, trip, notes))
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats").performScrollTo()
        rule.onNodeWithText("All chats").assertExists()
        rule.onAllNodesWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertCountEquals(0)
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun zhDarkNarrowDrawerShowsCountAndExplicitZeroCleanly() {
        val main = Session(machineId = "hub", sessionId = "main", title = "主对话", status = "idle", updatedAt = ago(1), assistant = true)
        val trip = Session(machineId = "hub", sessionId = "c1", title = "周末出行清单", status = "idle", updatedAt = ago(6), assistant = true)
        val notes = Session(machineId = "hub", sessionId = "c2", title = "读书笔记整理", status = "done", updatedAt = ago(20), assistant = true)
        val older = Session(machineId = "hub", sessionId = "c3", title = "家庭网络排查", status = "idle", updatedAt = ago(50), assistant = true)
        val words = ConversationWords("新对话", "接力", "接力：%s", "后台督办")

        var snapshot by mutableStateOf(sampleSnapshot(12, listOf(main, trip, notes, older)))

        rule.setContent {
            val groups = conversationGroups(snapshot, "", words)
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                    AssistantDrawer(
                        query = "",
                        onQuery = {},
                        groups = groups,
                        active = main.key,
                        hasMain = groups.main != null,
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

        val rowNode = rule.onNodeWithTag("sidebar-all-chats").performScrollTo().fetchSemanticsNode()
        val totalNode = rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).fetchSemanticsNode()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("12")
        assertEquals(
            listOf("12 个未归档对话"),
            totalNode.config[SemanticsProperties.ContentDescription],
        )
        assertTrue("Count must stay inside row right bound", totalNode.boundsInRoot.right <= rowNode.boundsInRoot.right)
        maybeWriteShot("zh-dark-narrow-12")

        rule.onNodeWithTag("sidebar-all-chats").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("12")
        maybeWriteShot("zh-dark-narrow-expanded-12")

        snapshot = AssistantSnapshot(mainSession = null, conversations = emptyList(), sidebarUnarchivedChatCount = 0)
        rule.waitForIdle()
        rule.onNodeWithTag("sidebar-all-chats").performScrollTo()
        rule.onNodeWithTag("sidebar-all-chats-total", useUnmergedTree = true).assertTextEquals("0")
        maybeWriteShot("zh-dark-narrow-zero")
    }
}
