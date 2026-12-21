package persona.feature.chat

import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.QuietRelayDeliveryResult
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class ChatQueueStripDeliverNowTest {
    @get:Rule val rule = createComposeRule()
    private val res = ApplicationProvider.getApplicationContext<Context>().resources

    private class StubActions : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
    }

    private class FakeAssistantManagement(
        private val onDeliver: suspend (SessionKey) -> QuietRelayDeliveryResult,
    ) : AssistantManagement {
        val deliveredKeys = mutableListOf<SessionKey>()
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = SessionKey("box", id)
        override suspend fun freshTask(id: String): ScheduledTask = ScheduledTask(id = id)
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
        override suspend fun deliverQuietRelays(session: SessionKey): QuietRelayDeliveryResult {
            deliveredKeys += session
            return onDeliver(session)
        }
    }

    private val baseAssistant = Session(
        machineId = "box",
        sessionId = "conv-1",
        title = "Persona",
        assistant = true,
        status = "idle",
    )

    @Test fun hidesDeliverNowWhenNoDeliverableQuietOrDeferredRelaysOrSessionIsRestricted() {
        val management = FakeAssistantManagement { QuietRelayDeliveryResult.Admitted(1) }
        val quietLine = "来自「日报」（不唤醒）：今日摘要已整理好"
        val normalLine = "来自「早报」：常规中继"
        var session by mutableStateOf(baseAssistant.copy(queued = listOf("普通排队消息"), queuedRelayed = 0))
        var readOnly by mutableStateOf(false)
        var online by mutableStateOf(true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                ChatQueueStrip(
                    session = session,
                    actions = StubActions(),
                    composer = ChatComposerState(),
                    onNotice = {},
                    refresh = {},
                    initiallyExpanded = true,
                    assistantManagement = management,
                    readOnly = readOnly,
                    online = online,
                )
            }
        }

        // Plain user message: no Deliver now.
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        // Normal relay only: no Deliver now.
        session = baseAssistant.copy(queued = listOf(normalLine), queuedRelayed = 1)
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        // Lookalike quiet string in owner's own queue (not in relayed tail): no Deliver now.
        session = baseAssistant.copy(queued = listOf(quietLine, normalLine), queuedRelayed = 1)
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        // Deliverable quiet relay, but read-only / offline / compacting / non-assistant: hidden.
        val waiting = baseAssistant.copy(queued = listOf(quietLine), queuedRelayed = 1)
        session = waiting; readOnly = true; online = true
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        readOnly = false; online = false
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        online = true; session = waiting.copy(compaction = SessionCompaction(state = "running"))
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        session = waiting.copy(assistant = false)
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)

        // Restoring writable, online, non-compacting assistant session makes Deliver now appear once.
        session = waiting
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(1)
        rule.onNodeWithText("立即投递").assertExists()
    }

    @Test fun showsDistinctNotesForQuietAndDeferredRelaysGuardsDoubleSubmitAndKeepsRowsUntilHubRefresh() {
        val gate = CompletableDeferred<QuietRelayDeliveryResult>()
        val management = FakeAssistantManagement { gate.await() }
        val notices = mutableListOf<String>()
        var refreshCount = 0
        var session by mutableStateOf(
            baseAssistant.copy(
                queued = listOf(
                    "来自「日报」（不唤醒）：今日工作摘要已更新",
                    "来自「日程」（稍后唤醒）：下午三点前确认航班值机",
                ),
                queuedRelayed = 2,
            ),
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.width(360.dp)) {
                    ChatQueueStrip(
                        session = session,
                        actions = StubActions(),
                        composer = ChatComposerState(),
                        onNotice = { notices += it },
                        refresh = { refreshCount++ },
                        initiallyExpanded = true,
                        assistantManagement = management,
                    )
                }
            }
        }

        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        val containerRightPx = with(rule.density) { 360.dp.toPx() }

        // Deliver now exists once, has >=48dp touch target, and stays inside the 360dp narrow viewport without clipping.
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(1)
        val deliverNode = rule.onNodeWithTag("queue-deliver-now")
        deliverNode.assertIsEnabled()
        deliverNode.assert(
            SemanticsMatcher.expectValue(
                SemanticsProperties.StateDescription,
                res.getString(R.string.chat_queue_deliver_now_description),
            ),
        )
        val deliverBounds = deliverNode.fetchSemanticsNode().boundsInRoot
        val deliverTouch = deliverNode.fetchSemanticsNode().touchBoundsInRoot
        assertTrue("touch width >= 48dp", deliverTouch.width >= minTouchPx - 0.5f)
        assertTrue("touch height >= 48dp", deliverTouch.height >= minTouchPx - 0.5f)
        assertTrue("fits within 360dp viewport", deliverBounds.right <= containerRightPx + 0.5f)

        // Relayed-only expanded strip flattens rows directly without a nested summary line and shows quiet/deferred notes.
        rule.onAllNodesWithText("还有 2 条别的对话在排队").assertCountEquals(0)
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertExists()
        rule.onNodeWithText(res.getString(R.string.chat_queue_relayed_note_no_wake)).assertExists()
        rule.onNodeWithText(res.getString(R.string.chat_queue_relayed_note_deferred)).assertExists()

        // Rapid double click triggers only one in-flight call and keeps the expanded strip open.
        deliverNode.performClick()
        deliverNode.performClick()
        rule.waitForIdle()
        assertEquals(listOf(SessionKey("box", "conv-1")), management.deliveredKeys)
        rule.onNodeWithTag("queue-deliver-now").assertIsNotEnabled()
        rule.onNodeWithText("正在入队…").assertExists()
        rule.onNodeWithContentDescription("排队中 2 条，已展开").assertExists()
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertExists()

        // Complete admission: shows queued feedback, keeps rows visible until hub clears them.
        gate.complete(QuietRelayDeliveryResult.Admitted(2))
        rule.waitUntil(5_000) { notices.isNotEmpty() && refreshCount == 1 }
        rule.waitForIdle()
        val expectedFeedback = res.getQuantityString(R.plurals.chat_queue_deliver_queued, 2, 2)
        assertEquals(listOf(expectedFeedback), notices)
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        rule.onNodeWithText(expectedFeedback).assertExists()
        rule.onNodeWithText(res.getString(R.string.chat_queue_relayed_note_no_wake)).assertExists()
        rule.onNodeWithText(res.getString(R.string.chat_queue_relayed_note_deferred)).assertExists()

        // Once the hub removes the promoted quiet/deferred relays, Deliver now disappears and positive feedback clears.
        session = baseAssistant.copy(queued = listOf("来自「早报」：自动送达"), queuedRelayed = 1)
        rule.waitForIdle()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(0)
        rule.onAllNodesWithTag("queue-relay-feedback").assertCountEquals(0)
    }

    @Test fun showsDegradedFeedbackForOlderHubErrorAndConflictAndIgnoresStaleSessionResponse() {
        val firstGate = CompletableDeferred<QuietRelayDeliveryResult>()
        val results = ArrayDeque<suspend (SessionKey) -> QuietRelayDeliveryResult>(
            listOf(
                { QuietRelayDeliveryResult.Unsupported },
                { QuietRelayDeliveryResult.AlreadyDelivering("conflict", "in flight") },
                { QuietRelayDeliveryResult.Forbidden("full_access_required", "denied") },
                { throw IllegalStateException("network dropped") },
                { firstGate.await() },
            ),
        )
        val management = FakeAssistantManagement { key -> results.removeFirst().invoke(key) }
        val notices = mutableListOf<String>()
        var session by mutableStateOf(
            baseAssistant.copy(queued = listOf("来自「日报」（不唤醒）：备忘"), queuedRelayed = 1),
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                ChatQueueStrip(
                    session = session,
                    actions = StubActions(),
                    composer = ChatComposerState(),
                    onNotice = { notices += it },
                    refresh = {},
                    initiallyExpanded = false,
                    assistantManagement = management,
                )
            }
        }

        // Folded single-tap flow: older hub 404/405/501 -> Unsupported feedback; rows remain visible.
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        assertEquals(res.getString(R.string.chat_queue_deliver_unsupported), notices.last())
        rule.onNodeWithText(res.getString(R.string.chat_queue_deliver_unsupported)).assertExists()

        // 409 conflict -> already in flight feedback.
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        assertEquals(res.getString(R.string.chat_queue_deliver_already_in_flight), notices.last())

        // 403 forbidden -> owner-only feedback.
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        assertEquals(res.getString(R.string.chat_queue_deliver_forbidden), notices.last())

        // Transport failure -> retryable failure feedback.
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        assertEquals(res.getString(R.string.chat_queue_deliver_failed), notices.last())

        // Stale A -> B -> A session switch guard: late response from A1 must not notify A2.
        val countBeforeSwitch = notices.size
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        session = baseAssistant.copy(sessionId = "conv-2", queued = listOf("来自「日报」（不唤醒）：另一对话"), queuedRelayed = 1)
        rule.waitForIdle()
        session = baseAssistant.copy(sessionId = "conv-1", queued = listOf("来自「日报」（不唤醒）：备忘"), queuedRelayed = 1)
        rule.waitForIdle()
        firstGate.complete(QuietRelayDeliveryResult.Admitted(1))
        rule.waitForIdle()
        assertEquals(countBeforeSwitch, notices.size)
        rule.onAllNodesWithTag("queue-relay-feedback").assertCountEquals(0)
        rule.onNodeWithTag("queue-deliver-now").assertIsEnabled()
    }

    @Test fun hidesSendNowInMixedQueueWhileQuietRelayDeliveryIsInFlightBothExpandedAndCollapsed() {
        val gate = CompletableDeferred<QuietRelayDeliveryResult>()
        val management = FakeAssistantManagement { gate.await() }
        val notices = mutableListOf<String>()
        val mixed = baseAssistant.copy(
            status = "working",
            queued = listOf(
                "我自己的排队消息",
                "来自「日报」（不唤醒）：今日摘要已整理好",
            ),
            queuedRelayed = 1,
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                ChatQueueStrip(
                    session = mixed,
                    actions = StubActions(),
                    composer = ChatComposerState(),
                    onNotice = { notices += it },
                    refresh = {},
                    initiallyExpanded = true,
                    assistantManagement = management,
                )
            }
        }

        // Idle expanded mixed queue shows both header Send now (for own row) and relayed Deliver now.
        rule.onAllNodesWithText("立即发送").assertCountEquals(1)
        rule.onNodeWithTag("queue-deliver-now").assertIsEnabled()

        // Clicking Deliver now enters busy state: header must hide Send now (not leave a dead button).
        rule.onNodeWithTag("queue-deliver-now").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)
        rule.onNodeWithTag("queue-deliver-now").assertIsNotEnabled()
        rule.onNodeWithText("正在入队…").assertExists()

        // Collapsing while still in flight must also keep Send now hidden and show disabled Queuing state on header.
        rule.onNodeWithContentDescription("排队中 2 条，已展开").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("立即发送").assertCountEquals(0)
        rule.onNodeWithTag("queue-deliver-now").assertIsNotEnabled()
        rule.onNodeWithText("正在入队…").assertExists()

        // Once delivery admission finishes, feedback appears and header restores Send now.
        gate.complete(QuietRelayDeliveryResult.Admitted(1))
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        rule.waitForIdle()
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        rule.onAllNodesWithText("立即发送").assertCountEquals(1)
    }
}
