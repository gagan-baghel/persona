package persona.feature.assistant

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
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
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1100dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class SidebarConversationTreesTest {
    @get:Rule val compose = createComposeRule()

    private fun chat(id: String, title: String = id, pending: Int = 0) =
        Session(machineId = "hub", sessionId = id, title = title, status = "idle", pendingInteractions = pending)

    private val main = chat("main")
    private val agent = DirectionAgent("workstation", "worker", title = "Research Agent", state = "working")

    @Test fun pendingDeduplicatesMirrorsAndTasksAcrossHomesAndCountsUserCheckOnce() {
        val ownTaskAgent = DirectionAgent("hub", "asking", title = "Agent waiting")
        val secretary = Direction("main", secretary = true, running = true,
            counts = DirectionCounts(needsYou = 1, stuck = 2, review = 3, userCheck = 1),
            tasks = listOf(DirectionTask("own-task", state = DirectionTaskState.NeedsYou, agents = listOf(ownTaskAgent))),
            sessions = listOf(DirectionAgent("hub", "filed-agent")))
        val ordinary = Direction("ordinary", tasks = listOf(DirectionTask("separately-owned", agents = listOf(agent))))
        val direct = Interaction("direct", "hub", "main", kind = "question")
        val requests = listOf(
            direct, direct.copy(id = "mirror", mirrorOf = "direct"),
            Interaction("task-ask", "hub", "asking", foldedUnder = "main", kind = "question"),
            Interaction("task-ask-mirror", "hub", "main", kind = "question", mirrorOf = "task-ask"),
            Interaction("filed-ask", "hub", "filed-agent", foldedUnder = "main", kind = "question"),
            Interaction("ordinary-ask", "workstation", "worker", foldedUnder = "main",
                foldedUnderMachineId = "hub", kind = "question"),
        )
        val activity = mainSidebarActivity(chat("main", pending = 99), main.key, secretary, listOf(ordinary), requests)
        assertEquals(MainSidebarActivity(running = true, needsYou = 3, stuck = 2, review = 2, userCheck = 1), activity)
        assertEquals(8, activity.pending)
        assertEquals(3, mainSidebarActivity(chat("main", pending = 3), main.key, secretary, emptyList(), emptyList()).needsYou)
    }

    @Test fun runningConversationStaysInRecentOnlyWhileOptedInAndPreservesOrder() {
        val now = Instant.now()
        val chats = (0..6).map { chat("recent-$it").copy(updatedAt = now.minusSeconds(it.toLong()).toString()) }
        val oldRunning = chats.last()
        val tree = DirectionTree(conversations = listOf(Direction(oldRunning.sessionId, running = true)), conversationHomes = true)
        val snapshot = AssistantSnapshot(mainSession = main.key, conversations = listOf(main) + chats, directionTree = tree)
        assertEquals(chats.take(5), recentConversations(snapshot))
        assertEquals(chats.take(5) + oldRunning, recentConversations(snapshot, conversationTreeEnabled = true))
        assertEquals(chats.take(5), recentConversations(snapshot.copy(
            directionTree = tree.copy(conversationHomes = false)), conversationTreeEnabled = true))
    }

    @Test fun narrowDrawerTogglesLiveAndOpensBothTheSingleAgentAndItsBackingTask() {
        val regular = chat("regular", "Weekend planning")
        val pinned = chat("pinned", "Pinned chat")
        val secretary = Direction("main", secretary = true, running = true, counts = DirectionCounts(needsYou = 1),
            tasks = listOf(DirectionTask("secretary-task", "Prepare the brief", DirectionTaskState.NeedsYou)))
        val pinnedHome = Direction("pinned", tasks = listOf(DirectionTask("pinned-task", "Pinned delivery")))
        val conversation = Direction("regular", running = true,
            tasks = listOf(DirectionTask("research-task", "Research a route", agents = listOf(agent))), sessions = listOf(agent))
        val tree = DirectionTree(listOf(pinnedHome, secretary), listOf(conversation), conversationHomes = true)
        assertEquals(1, directionLines(conversation, emptySet(), SidebarTreeMode.Conversation).size)
        assertTrue(directionLines(conversation, emptySet(), SidebarTreeMode.Main).first() is DirectionLine.Task)
        val withNestedAgent = conversation.copy(tasks = listOf(conversation.tasks.single().copy(
            agents = listOf(agent.copy(children = listOf(DirectionAgent("workstation", "helper")))),
        )))
        assertTrue(directionLines(withNestedAgent, emptySet(), SidebarTreeMode.Conversation).first() is DirectionLine.Task)

        var enabled by mutableStateOf(false)
        var dark by mutableStateOf(false)
        var openedAgent: SessionKey? = null
        var openedTask: String? = null
        var openedChat: SessionKey? = null
        compose.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("sidebar-tree-shot")) {
                    AssistantDrawer(
                        query = "", onQuery = {},
                        groups = ConversationGroups(main, directions = listOf(pinned), recent = listOf(regular), tree = tree,
                            conversationTreeEnabled = enabled),
                        active = null, hasMain = true, onEnd = null, onMain = {}, onOpen = { openedChat = it },
                        onInfo = {}, onNew = {}, onSettings = {}, onInbox = {}, onCopy = {},
                        onOpenTodo = { openedTask = it }, onOpenAgent = { openedAgent = it },
                    )
                }
            }
        }
        compose.onNodeWithTag("sidebar-header-main").assertExists()
        compose.onNodeWithContentDescription("To-dos of Pinned chat").performClick()
        compose.onNodeWithText("Pinned delivery").assertExists()
        compose.onNodeWithContentDescription("To-dos of Weekend planning").assertDoesNotExist()

        compose.runOnIdle { enabled = true }
        compose.onNodeWithTag("sidebar-header-main").assertDoesNotExist()
        compose.onNodeWithTag("sidebar-main-progress", useUnmergedTree = true).assertExists()
        compose.onNodeWithContentDescription("1 need you", useUnmergedTree = true).assertExists()
        compose.onNodeWithContentDescription("To-dos of Main chat").performClick()
        compose.onNodeWithText("Prepare the brief").assertExists()
        compose.onNodeWithContentDescription("To-dos of Weekend planning").performClick()
        compose.onNodeWithText("Research Agent").performClick()
        compose.onNodeWithContentDescription("Open task Research a route").performClick()
        compose.onNodeWithText("Weekend planning").performClick()
        assertEquals(agent.openKey, openedAgent)
        assertEquals("research-task", openedTask)
        assertEquals(regular.key, openedChat)
        compose.onNodeWithText("Pinned delivery").assertExists()
        capture("light")
        compose.runOnIdle { dark = true }
        capture("dark")

        compose.runOnIdle { enabled = false }
        compose.onNodeWithTag("sidebar-header-main").assertExists()
        compose.onNodeWithTag("sidebar-main-progress", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithText("Research Agent").assertDoesNotExist()
        compose.onNodeWithText("Pinned delivery").assertExists()
    }

    private fun capture(theme: String) {
        val output = System.getenv("PERSONA_SIDEBAR_SHOTS")?.let(::File) ?: return
        output.mkdirs()
        File(output, "drawer-conversation-tree-$theme.png").outputStream().use {
            compose.onNodeWithTag("sidebar-tree-shot").captureToImage().asAndroidBitmap()
                .compress(Bitmap.CompressFormat.PNG, 100, it)
        }
    }
}
