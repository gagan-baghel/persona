package persona.feature.chat

import android.content.Context
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.chatlist.ChatAnchorStore
import persona.core.chatlist.ChatReadingKey
import persona.core.chatlist.ChatReadingPosition
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionsListEvent
import persona.core.contracts.Subagent
import persona.core.contracts.UndeliveredMessage
import persona.core.contracts.UndeliveredReason
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSendReceipt
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.SocketHello
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class ChatDeliveryUiTest {
    @get:Rule val rule = createComposeRule()
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val key = SessionKey("box", "s1")

    @Test fun waitingLogicalBubblesShowCountdownAndHideDeleteInEveryStyle() {
        val now = Instant.parse("2026-11-28T10:00:00Z").toEpochMilli()
        val awaiting = UndeliveredMessage(
            id = "m-await",
            text = "First message",
            state = "waiting",
            error = "Waiting for receipt",
            reason = UndeliveredReason.AWAITING_RECEIPT,
            deadline = "2026-11-28T10:00:42Z",
            behind = 1,
        )
        val queued = UndeliveredMessage(
            id = "m-queued",
            text = "Second message",
            state = "waiting",
            error = "Queued; goes in next",
            reason = UndeliveredReason.QUEUED,
            ahead = 1,
        )
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = style) {
                Column {
                    UndeliveredBubble(awaiting, glass = style == AppStyle.Glass, busy = false, canSend = true, onAction = {}, nowMillis = now)
                    UndeliveredBubble(queued, glass = style == AppStyle.Glass, busy = false, canSend = true, onAction = {}, nowMillis = now)
                }
            }
        }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; Snapshot.sendApplyNotifications() }
            rule.waitForIdle()
            rule.onNodeWithText("Waiting for receipt · 42s left").assertExists()
            rule.onNodeWithText("Queued; goes in next").assertExists()
            rule.onAllNodesWithText("Delete").assertCountEquals(0)
            rule.onAllNodesWithText("Ignore").assertCountEquals(0)
            rule.onAllNodesWithText("Resend").assertCountEquals(0)
        }
    }

    @Test fun expiredBubbleOffersResendAndIgnoreInEveryStyleAndGuardsBusy() {
        val expired = UndeliveredMessage(
            id = "m-exp",
            text = "Timed out message",
            state = "failed",
            error = "No confirmation came in time",
            reason = UndeliveredReason.RECEIPT_EXPIRED,
        )
        val actions = mutableListOf<DeliveryAction>()
        var style by mutableStateOf(AppStyle.Glass)
        var busy by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = style) {
                UndeliveredBubble(expired, glass = style == AppStyle.Glass, busy = busy, canSend = true, onAction = { actions += it })
            }
        }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; busy = false; Snapshot.sendApplyNotifications() }
            rule.waitForIdle()
            rule.onNodeWithText("Resend").performClick()
            rule.onNodeWithText("Ignore").performClick()
        }
        assertEquals(
            listOf(
                DeliveryAction.Retry, DeliveryAction.Delete,
                DeliveryAction.Retry, DeliveryAction.Delete,
                DeliveryAction.Retry, DeliveryAction.Delete,
            ),
            actions,
        )
        rule.runOnIdle { busy = true; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithText("Resend").performClick()
        assertEquals(6, actions.size)
    }

    @Test fun deliveryBannerSummarizesAwaitingBehindQueuedAndExpiredAndCapsAtThree() {
        val now = Instant.parse("2026-11-28T10:00:00Z").toEpochMilli()
        val head = UndeliveredMessage(
            id = "m-head",
            text = "Head prompt",
            state = "waiting",
            reason = UndeliveredReason.AWAITING_RECEIPT,
            deadline = "2026-11-28T10:00:30Z",
            behind = 2,
        )
        val expiredRows = (1..4).map { idx ->
            UndeliveredMessage(
                id = "exp-$idx",
                text = "Expired prompt $idx",
                state = "failed",
                reason = UndeliveredReason.RECEIPT_EXPIRED,
            )
        }
        val legacyOnly = listOf(UndeliveredMessage("k1", "Old kept", state = "waiting", error = "offline"))
        var current by mutableStateOf(legacyOnly)
        var clock by mutableStateOf(now)
        val clicked = mutableListOf<Pair<String, DeliveryAction>>()
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                ChatDeliveryBanner(current, emptySet(), canSend = true, onAction = { m, a -> clicked += m.id to a }, nowMillis = clock)
            }
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("queued", substring = true).assertCountEquals(0)

        rule.runOnIdle { current = listOf(head) + expiredRows; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithText(
            "A message is not confirmed delivered yet: waiting for its receipt (30s left). It is never sent twice. 2 more messages wait behind it and go in by themselves.",
        ).assertExists()
        rule.onNodeWithText("Expired prompt 1").assertExists()
        rule.onNodeWithText("Expired prompt 3").assertExists()
        rule.onAllNodesWithText("Expired prompt 4").assertCountEquals(0)
        rule.onNodeWithText("And 1 more, shown with the messages above.").assertExists()
        rule.onNodeWithTag("chat-delivery-expired-exp-1").assertExists()
        rule.onAllNodesWithText("Resend")[0].performClick()
        rule.onAllNodesWithText("Ignore")[0].performClick()
        assertEquals(listOf("exp-1" to DeliveryAction.Retry, "exp-1" to DeliveryAction.Delete), clicked)

        // When deadline passes, awaiting switches to immediate-leave message.
        rule.runOnIdle { clock = Instant.parse("2026-11-28T10:01:00Z").toEpochMilli(); Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithText(
            "A message got no delivery confirmation in time: it leaves the send queue now, and later messages go on. 2 more messages wait behind it and go in by themselves.",
        ).assertExists()
    }

    @Config(qualifiers = "zh-w400dp-h900dp")
    @Test fun queuedMessagesNeverSpamProcessingAcrossStylesAndRefreshOnSessionsList() {
        val queued3 = (1..3).map { idx ->
            UndeliveredMessage(
                id = "q-$idx",
                text = "排队消息 $idx",
                state = "waiting",
                error = "排队中，马上发送",
                reason = UndeliveredReason.QUEUED,
                ahead = idx - 1,
            )
        }
        // Summary row omits undelivered; completeRow returns the 3 queued logical messages.
        val summary = Session(key.machineId, key.sessionId, title = "主对话", assistant = true, status = "working", state = "working", waiting = false, rev = 10)
        var complete = summary.copy(waiting = null, undelivered = emptyList())
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.Online)
            override val events = events
            override val currentHello = MutableStateFlow<SocketHello?>(null)
            override fun send(message: kotlinx.serialization.json.JsonObject) = true
            override fun reconnect() = Unit
        }
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun completeRow(session: Session) = complete
        }
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = MutableStateFlow(listOf(summary))
            override suspend fun refresh() = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(items = emptyList(), loading = false))
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val staleReceipts = queued3.map { MessageSendReceipt(key, it.id, "processing", Instant.now()) }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override val sendReceipts = MutableStateFlow(staleReceipts)
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val anchors = object : ChatAnchorStore {
            override fun read(key: ChatReadingKey) = ChatReadingPosition()
            override fun write(key: ChatReadingKey, position: ChatReadingPosition) = Unit
        }
        var style by mutableStateOf(AppStyle.Brief)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf("sessions_lookup")) {
                PersonaTheme(reduceMotion = true, style = style) {
                    ChatScreen(
                        key, chats, sender, interactions, sessionsRepo, onBack = {},
                        chrome = ChatChromeBindings(actions = actions, connection = connection),
                        renderStyle = ChatRenderStyle.Assistant,
                        readingKey = ChatReadingKey("test", key.path),
                        anchorStore = anchors,
                    )
                }
            }
        }
        // Now the hub queues 3 messages without changing rev, and emits SessionsListEvent.
        complete = summary.copy(waiting = null, undelivered = queued3)
        events.tryEmit(SessionsListEvent("rev-next"))
        val deadline = System.currentTimeMillis() + 10_000L
        while (System.currentTimeMillis() < deadline) {
            Snapshot.sendApplyNotifications()
            rule.mainClock.advanceTimeBy(150L)
            if (rule.onAllNodesWithText("3 条消息排队中，会自动发送。").fetchSemanticsNodes().isNotEmpty()) break
            Thread.sleep(15)
        }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; Snapshot.sendApplyNotifications() }
            repeat(4) { rule.mainClock.advanceTimeByFrame() }
            rule.onNodeWithText("3 条消息排队中，会自动发送。").assertExists()
            rule.onAllNodesWithText("处理中").assertCountEquals(0)
        }
        // Also verify OutboxStatus in Brief/Board never replaces a Queued badge with Processing.
        assertFalse(
            chatStatusState(
                context.resources, ChatSnapshot(loading = false), complete, null, emptyList(), emptyList(),
                answering = false, receipts = staleReceipts,
            ).processing,
        )
    }

    @Config(qualifiers = "zh-w400dp-h900dp")
    @Test fun outboxStatusNeverMislabeledAsProcessingWhenQueued() {
        val queued = OutboxMessage("q1", key, "还在排队", DeliveryState.Queued)
        val receipt = MessageSendReceipt(key, "q1", "processing", Instant.now())
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Brief) {
                OutboxStatus(queued, busy = false, onAction = {}, receipt = receipt)
            }
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("处理中").assertCountEquals(0)
    }

    @Config(qualifiers = "zh-w400dp-h900dp")
    @Test fun assistantChatNeverDuplicatesSendingIndicatorAcrossStyles() {
        val session = Session(key.machineId, key.sessionId, title = "主对话", assistant = true, status = "idle")
        val sessionsFlow = MutableStateFlow(listOf(session))
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }
        val chatFlow = MutableStateFlow(ChatSnapshot(items = emptyList(), loading = false))
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = chatFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val outboxFlow = MutableStateFlow(listOf(OutboxMessage("m1", key, "正在发的消息", DeliveryState.Sending)))
        val receiptsFlow = MutableStateFlow<List<MessageSendReceipt>>(emptyList())
        val sender = object : MessageSender {
            override val outbox = outboxFlow
            override val sendReceipts = receiptsFlow
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val anchors = object : ChatAnchorStore {
            override fun read(key: ChatReadingKey) = ChatReadingPosition()
            override fun write(key: ChatReadingKey, position: ChatReadingPosition) = Unit
        }
        var style by mutableStateOf(AppStyle.Glass)
        var reportedLatest: Item? = null
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = style) {
                ChatScreen(
                    key, chats, sender, interactions, sessionsRepo, onBack = {},
                    renderStyle = ChatRenderStyle.Assistant,
                    readingKey = ChatReadingKey("test", key.path),
                    anchorStore = anchors,
                    embedded = true,
                    showTopBar = false,
                    onLatestItemChanged = { reportedLatest = it },
                )
            }
        }
        fun settle() {
            Snapshot.sendApplyNotifications()
            repeat(4) { rule.mainClock.advanceTimeByFrame() }
        }
        // 1. Visible Queued or Sending bubble: Brief/Board show PendingBadge once (never duplicated by bottom StatusLine);
        //    Glass keeps bottom StatusLine as the single immediate "发送中" text, hides the outer clock for 500ms, then
        //    reveals it if still unaccepted without duplicating text ("连上后自动发送" never appears).
        for (initialState in listOf(DeliveryState.Queued, DeliveryState.Sending)) {
            outboxFlow.value = listOf(OutboxMessage("m1", key, "正在发的消息", initialState))
            for (s in AppStyle.entries) {
                style = s
                settle()
                rule.onAllNodesWithText("发送中").assertCountEquals(1)
                rule.onAllNodesWithText("连上后自动发送").assertCountEquals(0)
                if (s == AppStyle.Glass) {
                    rule.onAllNodesWithContentDescription("发送中").assertCountEquals(0)
                    rule.mainClock.advanceTimeBy(SEND_MARK_DELAY_MS + 50L)
                    settle()
                    rule.onNodeWithContentDescription("发送中").assertExists()
                    rule.onAllNodesWithText("发送中").assertCountEquals(1)
                }
            }
        }
        // 2. Unconfirmed receipt stays visible in bottom StatusLine even while a Sending bubble is present.
        receiptsFlow.value = listOf(MessageSendReceipt(key, "older", "unknown", Instant.now()))
        for (s in AppStyle.entries) {
            style = s
            settle()
            rule.onNodeWithText("上次操作结果待确认").assertExists()
            val expectedTextNodes = if (s == AppStyle.Glass) 0 else 1
            rule.onAllNodesWithText("发送中").assertCountEquals(expectedTextNodes)
        }
        // 3. No visible bubble yet: bottom StatusLine keeps the "发送中" fallback in every style.
        outboxFlow.value = emptyList()
        receiptsFlow.value = listOf(MessageSendReceipt(key, "m1", "sending", Instant.now()))
        for (s in AppStyle.entries) {
            style = s
            settle()
            rule.onAllNodesWithText("发送中").assertCountEquals(1)
        }
        // 4. A processing receipt belongs to the transcript tail row, inside the message list, in every style.
        receiptsFlow.value = listOf(MessageSendReceipt(key, "m1", "processing", Instant.now()))
        for (s in AppStyle.entries) {
            style = s
            settle()
            rule.onNodeWithText("处理中").assert(hasAnyAncestor(hasTestTag("chat-message-list")))
        }
        // 5. Once a real work row takes over, its spinner is the only running indicator; the receipt line does not linger.
        sessionsFlow.value = listOf(session.copy(status = "working", state = "working"))
        chatFlow.value = ChatSnapshot(
            items = listOf(
                Item("u1", 1, role = "user", kind = "text", text = "请检查"),
                Item("t1", 2, role = "assistant", kind = "tool_use", toolUseId = "call-1", toolName = "Bash"),
            ),
            loading = false,
        )
        for (s in AppStyle.entries) {
            style = s
            settle()
            rule.onAllNodesWithText("处理中").assertCountEquals(0)
            assertEquals(
                "running work indicator in $s", 1,
                rule.onAllNodes(SemanticsMatcher("running work indicator") { node ->
                    node.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty().any { it == "加载中" }
                }).fetchSemanticsNodes().size,
            )
        }
        assertEquals("t1", reportedLatest?.id)
    }

    @Config(qualifiers = "zh-w400dp-h900dp")
    @Test fun agentChatKeepsReadyLineWhileAssistantFooterOwnsSendProgress() {
        val assistantKey = SessionKey("desk", "s-assistant")
        val agentKey = SessionKey("desk", "s-agent")
        val assistantSession = Session(assistantKey.machineId, assistantKey.sessionId, title = "主对话", assistant = true, status = "idle")
        val agentSession = Session(agentKey.machineId, agentKey.sessionId, title = "Agent", assistant = false, agent = "claude", status = "idle")
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("desk", "Hub", online = true)))
            override val sessions = MutableStateFlow(listOf(assistantSession, agentSession))
            override suspend fun refresh() = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(items = emptyList(), loading = false))
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val outboxFlow = MutableStateFlow(
            listOf(
                OutboxMessage("m-assistant", assistantKey, "助手消息", DeliveryState.Sending),
                OutboxMessage("m-agent", agentKey, "Agent 消息", DeliveryState.Sending),
            ),
        )
        val receiptsFlow = MutableStateFlow<List<MessageSendReceipt>>(emptyList())
        val sender = object : MessageSender {
            override val outbox = outboxFlow
            override val sendReceipts = receiptsFlow
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val anchors = object : ChatAnchorStore {
            override fun read(key: ChatReadingKey) = ChatReadingPosition()
            override fun write(key: ChatReadingKey, position: ChatReadingPosition) = Unit
        }
        var renderStyle by mutableStateOf(ChatRenderStyle.Assistant)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            val activeKey = if (renderStyle == ChatRenderStyle.Assistant) assistantKey else agentKey
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    activeKey, chats, sender, interactions, sessionsRepo, onBack = {},
                    renderStyle = renderStyle,
                    readingKey = ChatReadingKey("test", activeKey.path),
                    anchorStore = anchors,
                    embedded = true,
                    showTopBar = false,
                )
            }
        }
        fun settle() {
            Snapshot.sendApplyNotifications()
            repeat(4) { rule.mainClock.advanceTimeByFrame() }
        }

        // Assistant owns footer progress -> footer shows "发送中" and suppresses inline "Persona 正在准备…".
        settle()
        rule.onAllNodesWithText("发送中").assertCountEquals(1)
        rule.onAllNodesWithText("Persona 正在准备…").assertCountEquals(0)

        // Agent footer passes sayState = false -> inline "Claude 正在准备…" stays visible.
        renderStyle = ChatRenderStyle.Agent
        settle()
        rule.onNodeWithText("Claude 正在准备…").assertExists()
    }

    @Config(qualifiers = "zh-w400dp-h900dp")
    @Test fun subagentWorkingCountIsWiredThroughTheProductionChatScreen() {
        // The working-count label and its announcement read LocalChatAnsweredCalls from the
        // composition root. The focused indicator test provides that local itself, so it stays
        // green when ChatPageBodyHost stops providing it; drive the real ChatScreen instead with
        // one foreground running subagent whose launch call has no tool_result yet.
        val child = Subagent(
            id = "agent-call-sub",
            sessionId = "s-sub",
            toolUseId = "call-sub",
            running = true,
            background = false,
        )
        val session = Session(key.machineId, key.sessionId, title = "主对话", assistant = true, status = "idle")
            .copy(status = "working", state = "working", subagents = listOf(child))
        val sessionsFlow = MutableStateFlow(listOf(session))
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Hub", online = true)))
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }
        val chatFlow = MutableStateFlow(
            ChatSnapshot(
                items = listOf(
                    Item("u1", 1, role = "user", kind = "text", text = "检查子 Agent"),
                    Item("t1", 2, role = "assistant", kind = "tool_use", toolUseId = "call-sub", toolName = "Agent"),
                ),
                loading = false,
            ),
        )
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = chatFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val outboxFlow = MutableStateFlow<List<OutboxMessage>>(emptyList())
        val receiptsFlow = MutableStateFlow<List<MessageSendReceipt>>(emptyList())
        val sender = object : MessageSender {
            override val outbox = outboxFlow
            override val sendReceipts = receiptsFlow
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val anchors = object : ChatAnchorStore {
            override fun read(key: ChatReadingKey) = ChatReadingPosition()
            override fun write(key: ChatReadingKey, position: ChatReadingPosition) = Unit
        }
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    key, chats, sender, interactions, sessionsRepo, onBack = {},
                    renderStyle = ChatRenderStyle.Assistant,
                    readingKey = ChatReadingKey("test", key.path),
                    anchorStore = anchors,
                    embedded = true,
                    showTopBar = false,
                )
            }
        }
        Snapshot.sendApplyNotifications()
        repeat(4) { rule.mainClock.advanceTimeByFrame() }
        rule.waitForIdle()
        rule.onNodeWithText("1 个子 Agent 正在工作").assertExists()
    }
}
