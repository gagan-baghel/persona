package persona.feature.assistant

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.UndeliveredMessage
import persona.core.contracts.UndeliveredReason
import persona.core.contracts.api.*
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class AssistantCompactionConvergenceTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val main = Session(machineId = "mac", sessionId = "main", title = "Main", assistant = true)
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    @Test fun manualCompactRefreshesRepositoryAndConvergesToCompacted() {
        var refreshes = 0
        var afterCompact: SessionCompaction? = null
        val hub = object : AssistantRepository, MessageSender, MainConversationSender, AssistantManagement {
            override val assistant = MutableStateFlow(AssistantSnapshot(main.key, listOf(main)))
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun compactConversation(session: SessionKey) {
                afterCompact = SessionCompaction("done", startedAt = "2026-11-28T10:00:00Z", finishedAt = "2026-11-28T10:00:05Z")
            }
            override suspend fun refresh() {
                refreshes++
                afterCompact?.let { c -> assistant.value = AssistantSnapshot(main.key, listOf(main.copy(compaction = c))) }
            }
            override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            override suspend fun warm() = Unit
            override suspend fun endConversation(session: SessionKey) = error("unused")
            override suspend fun tasks(): List<ScheduledTask> = emptyList()
            override suspend fun saveTask(task: ScheduledTask) = error("unused")
            override suspend fun deleteTask(id: String) = error("unused")
            override suspend fun runTask(id: String): SessionKey = error("unused")
            override suspend fun freshTask(id: String): ScheduledTask = error("unused")
            override suspend fun runs(): List<Run> = emptyList()
            override suspend fun notes() = AssistantNotes()
            override suspend fun setNotes(text: String) = error("unused")
            override suspend fun memory(): List<MemoryFile> = emptyList()
            override suspend fun saveMemory(name: String, content: String) = error("unused")
            override suspend fun deleteMemory(name: String) = error("unused")
        }
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(CompactFeature)) {
                PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                    AssistantScreen(
                        navigator, hub, hub, startConversation = { error("unused") },
                        requestedSession = main.key, management = hub, mainConversationSender = hub, composerService = null,
                        chatContent = { key -> Text("chat:${key.sessionId}") },
                    )
                }
            }
        }
        rule.onNodeWithText("chat:main").assertExists()
        rule.onNodeWithText("Persona").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Developer").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Compact context").performClick()
        rule.waitForIdle()
        assertTrue("compactConversation must trigger repository.refresh()", refreshes >= 2)
        rule.onAllNodesWithText("Compacting context…").assertCountEquals(0)
        rule.onNodeWithText("Compacted").assertExists()
    }

    @Test fun conversationRowShowsLogicalUndeliveredWaitingAndExpiredLines() {
        val waitingRow = Session(
            machineId = "mac",
            sessionId = "c-wait",
            title = "Waiting chat",
            assistant = true,
            undelivered = listOf(
                UndeliveredMessage("w1", "one", state = "waiting", reason = UndeliveredReason.QUEUED),
                UndeliveredMessage("w2", "two", state = "waiting", reason = UndeliveredReason.BEHIND_UNCONFIRMED),
            ),
        )
        val expiredRow = Session(
            machineId = "mac",
            sessionId = "c-exp",
            title = "Expired chat",
            assistant = true,
            undelivered = listOf(
                UndeliveredMessage("e1", "old", state = "failed", reason = UndeliveredReason.RECEIPT_EXPIRED),
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                Column {
                    ConversationRow(waitingRow, selected = false, onOpen = {}, onEnd = null)
                    ConversationRow(expiredRow, selected = false, onOpen = {}, onEnd = null)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("2 messages not delivered yet").assertExists()
        rule.onNodeWithText("1 message not delivered: needs you").assertExists()
    }
}
