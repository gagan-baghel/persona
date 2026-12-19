package persona.feature.chat

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.QueueEdit
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.R as DesignR

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "zh-w400dp-h800dp")
class ChatGhostQueueRefreshTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("hub", "persistent-chat")

    private fun expandSingleItemQueue() {
        val resources = ApplicationProvider.getApplicationContext<Context>().resources
        val count = resources.getString(R.string.chat_queue_count, 1)
        val collapsed = resources.getString(DesignR.string.designsystem_collapsed)
        rule.onNode(hasContentDescription(count, substring = true) and hasContentDescription(collapsed, substring = true))
            .performClick()
    }

    private fun fakeChatRepo() = object : ChatRepository {
        override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(items = emptyList(), loading = false))
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
    }

    private fun fakeSender() = object : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }

    private fun fakeInteractions() = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    @Test fun openAssistantChatClearsConsumedRelayedQueueWithoutFlashingOwnQueuedOrSendNow() {
        val relays = (1..4).map { "来自「早报」（不唤醒）：汇总 $it" }
        val idleSummary = Session(
            key.machineId, key.sessionId, title = "主对话", assistant = true,
            status = "idle", state = "idle", waiting = false, rev = 10, updatedAt = "2026-12-04T08:00:00Z",
        )
        val idleComplete = idleSummary.copy(waiting = null, queued = relays, queuedRelayed = 4)
        val workingClearedComplete = idleSummary.copy(
            waiting = null, status = "working", state = "working",
            queued = null, queuedRelayed = null, updatedAt = "2026-12-04T08:01:00Z",
        )
        val sessionsFlow = MutableStateFlow(listOf(idleSummary))
        val secondReadGate = CompletableDeferred<Unit>()
        var reads = 0
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun info(session: Session) = SessionInfo(session.sessionId)
            override suspend fun completeRow(session: Session): Session {
                val n = ++reads
                if (n == 1) return idleComplete
                secondReadGate.await()
                return workingClearedComplete
            }
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }

        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf("sessions_lookup")) {
                PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                    ChatScreen(
                        key, fakeChatRepo(), fakeSender(), fakeInteractions(), sessionsRepo, onBack = {},
                        chrome = ChatChromeBindings(actions = actions),
                        renderStyle = ChatRenderStyle.Assistant,
                    )
                }
            }
        }

        // Initial completeRow shows 4 relayed items folded (no Send Now button); 1 tap flattens relayed rows directly.
        rule.waitUntil(10_000) { reads == 1 }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 4 条，已收起").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 4 条，已展开").assertExists()
        rule.onAllNodesWithContentDescription("还有 4 条别的对话在排队").assertCountEquals(0)
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)
        rule.onNodeWithContentDescription("第 1 条：来自「早报」：汇总 1。随下一轮消息送达").assertExists()

        // Hub consumes all 4 quiet relays and starts working; summary updates status without rev changing yet.
        rule.runOnIdle {
            sessionsFlow.value = listOf(
                idleSummary.copy(status = "working", state = "working", updatedAt = "2026-12-04T08:01:00Z"),
            )
        }
        rule.waitUntil(10_000) { reads == 2 }
        rule.waitForIdle()
        // While completeRow is still in flight, relayed items must NOT become ownQueued or show Send Now.
        rule.onNodeWithContentDescription("排队中 4 条，已展开").assertExists()
        rule.onAllNodesWithContentDescription("还有 4 条别的对话在排队").assertCountEquals(0)
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)
        rule.onNodeWithContentDescription("第 1 条：来自「早报」：汇总 1。随下一轮消息送达").assertExists()

        // Complete row returns empty queue -> ghost queue vanishes completely.
        secondReadGate.complete(Unit)
        rule.waitUntil(10_000) {
            rule.onAllNodesWithText("排队中", substring = true).fetchSemanticsNodes().isEmpty()
        }
        rule.onAllNodesWithText("排队中", substring = true).assertCountEquals(0)
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)
    }

    @Test fun openChatRefreshesCompleteRowWhenWorkingSummaryAdvancesUpdatedAtAndClearsQueue() {
        val workingSummary = Session(
            key.machineId, key.sessionId, title = "主对话", assistant = true,
            status = "working", state = "working", waiting = false, rev = 20,
            updatedAt = "2026-12-04T08:00:00Z", lastText = "step 1",
        )
        var complete = workingSummary.copy(waiting = null, queued = listOf("补充一条"), queuedRelayed = null)
        val sessionsFlow = MutableStateFlow(listOf(workingSummary))
        var reads = 0
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun info(session: Session) = SessionInfo(session.sessionId)
            override suspend fun completeRow(session: Session): Session {
                reads++
                return complete
            }
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }

        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf("sessions_lookup")) {
                PersonaTheme(style = AppStyle.Brief, reduceMotion = true) {
                    ChatScreen(
                        key, fakeChatRepo(), fakeSender(), fakeInteractions(), sessionsRepo, onBack = {},
                        chrome = ChatChromeBindings(actions = actions),
                        renderStyle = ChatRenderStyle.Assistant,
                    )
                }
            }
        }

        rule.waitUntil(10_000) { reads == 1 }
        rule.waitForIdle()
        expandSingleItemQueue()
        rule.onNodeWithText("补充一条").assertExists()
        rule.onNodeWithText("立即发送").assertExists()

        // Queue is consumed mid-turn while status/state/rev stay unchanged; only updatedAt/lastText advance.
        complete = workingSummary.copy(
            waiting = null, queued = null, queuedRelayed = null,
            updatedAt = "2026-12-04T08:00:05Z", lastText = "step 2",
        )
        rule.runOnIdle {
            sessionsFlow.value = listOf(workingSummary.copy(updatedAt = "2026-12-04T08:00:05Z", lastText = "step 2"))
        }
        rule.waitUntil(10_000) {
            reads >= 2 && rule.onAllNodesWithText("补充一条").fetchSemanticsNodes().isEmpty()
        }
        rule.onAllNodesWithText("排队中", substring = true).assertCountEquals(0)
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)

        // Further streaming updates with an empty queue do not trigger redundant completeRow reads.
        val settledReads = reads
        rule.runOnIdle {
            sessionsFlow.value = listOf(workingSummary.copy(updatedAt = "2026-12-04T08:00:10Z", lastText = "step 3"))
        }
        rule.waitForIdle()
        assertEquals(settledReads, reads)
    }

    @Test fun agentChatOnPagedSummaryHydratesQueueAndRefreshesCompleteRowOnSendNow() {
        val agentKey = SessionKey("box", "agent-1")
        val summary = Session(
            agentKey.machineId, agentKey.sessionId, title = "Claude", agent = "claude", paneId = "pane-1",
            status = "working", state = "working", waiting = false, rev = 5,
        )
        var complete = summary.copy(waiting = null, queued = listOf("run tests"))
        val sessionsFlow = MutableStateFlow(listOf(summary))
        var reads = 0
        var listRefreshes = 0
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun info(session: Session) = SessionInfo(session.sessionId)
            override suspend fun completeRow(session: Session): Session {
                reads++
                return complete
            }
            override suspend fun sendQueuedNow(session: Session) {
                complete = summary.copy(waiting = null, queued = null)
            }
            override suspend fun editQueue(session: Session, keep: List<Int>) = QueueEdit()
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(agentKey.machineId, "Box", online = true)))
            override val sessions = sessionsFlow
            override suspend fun refresh() { listRefreshes++ }
        }

        // Brief style has trackSwitch = false; Agent chat on a summary row still fetches completeRow.
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf("sessions_lookup")) {
                PersonaTheme(style = AppStyle.Brief, reduceMotion = true) {
                    ChatScreen(
                        agentKey, fakeChatRepo(), fakeSender(), fakeInteractions(), sessionsRepo, onBack = {},
                        chrome = ChatChromeBindings(actions = actions),
                        renderStyle = ChatRenderStyle.Agent,
                    )
                }
            }
        }

        rule.waitUntil(10_000) { reads == 1 }
        rule.waitForIdle()
        expandSingleItemQueue()
        rule.onNodeWithText("run tests").assertExists()

        // Send Now refreshes completeRow and clears the strip even when sessions.refresh() returns summary rows.
        rule.onNodeWithText("立即发送").performClick()
        rule.waitUntil(10_000) {
            reads >= 2 && listRefreshes >= 1 && rule.onAllNodesWithText("run tests").fetchSemanticsNodes().isEmpty()
        }
        assertTrue(reads >= 2)
        assertTrue(listRefreshes >= 1)
        rule.onAllNodesWithContentDescription("第 1 条", substring = true).assertCountEquals(0)
    }
}
