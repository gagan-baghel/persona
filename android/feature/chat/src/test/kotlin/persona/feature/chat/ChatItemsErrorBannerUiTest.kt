package persona.feature.chat

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.net.SocketTimeoutException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.SenderOption
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.data.CachedChat
import persona.core.data.ChatItemsCache
import persona.core.data.HubChatRepository
import persona.core.data.KotlinContinuityAdapter
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.answer.AnswerDraft

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp", application = QuestionTestApplication::class)
class ChatItemsErrorBannerUiTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("computer-a", "assistant-timeout")
    private val session = Session(
        machineId = key.machineId,
        sessionId = key.sessionId,
        title = "Assistant",
        status = "idle",
        agent = "assistant",
        assistant = true,
    )

    private class FakeHubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class EmptyCache : ChatItemsCache {
        override suspend fun load(session: SessionKey) = CachedChat()
        override suspend fun save(session: SessionKey, snapshot: CachedChat) = Unit
    }

    private class TimeoutTransport(private val session: Session) : ChatTransport {
        override suspend fun machines(): List<Machine> = emptyList()
        override suspend fun sessions(): List<Session> = listOf(session)
        override suspend fun interactions(): List<Interaction> = emptyList()
        override suspend fun items(session: SessionKey, query: ItemsQuery): ItemsResponse =
            throw SocketTimeoutException("read timed out")
        override suspend fun fullItem(session: SessionKey, itemId: String): Item = Item(itemId)
        override suspend fun image(session: SessionKey, itemId: String): ByteArray = ByteArray(0)
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    @Test
    fun emptyTranscriptTimeoutShowsPinnedItemsErrorBannerWithoutDuplicateBottomErrorOrEmptyState() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val sessions = object : SessionsRepository {
                override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Computer A", online = true)))
                override val sessions = MutableStateFlow(listOf(session))
                override suspend fun refresh() = Unit
            }
            val chats = HubChatRepository(
                transport = TimeoutTransport(session),
                connection = FakeHubConnection(),
                cache = EmptyCache(),
                sessions = sessions,
                scope = scope,
                continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
                itemsAutoRetryDelaysMillis = longArrayOf(60_000L, 60_000L, 60_000L),
            )
            val sender = object : MessageSender {
                override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            }
            val interactions = object : InteractionCenter {
                override val pending = MutableStateFlow(
                    listOf(
                        Interaction(
                            id = "ix-feed-card",
                            machineId = key.machineId,
                            sessionId = key.sessionId,
                            kind = "permission",
                            toolName = "lark_send",
                            summary = "Assistant feed card",
                        ),
                    ),
                )
                override suspend fun refresh() = Unit
                override suspend fun resolve(id: String, resolution: Resolution) = Unit
            }

            rule.setContent {
                PersonaTheme(reduceMotion = true, style = AppStyle.Brief) {
                    Box(Modifier.fillMaxSize()) {
                        ChatScreen(
                            sessionKey = key,
                            repository = chats,
                            sender = sender,
                            interactions = interactions,
                            sessions = sessions,
                            renderStyle = ChatRenderStyle.Assistant,
                            onBack = {},
                        )
                    }
                }
            }

            rule.waitUntil(10_000) {
                rule.onAllNodes(hasText("Message history timed out. Your chat isn't lost.", substring = true), useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }
            rule.onNodeWithTag("chat.items-error-banner").assertIsDisplayed()
            rule.onNodeWithTag("chat.items-error-retry").assertIsDisplayed()
            // Must NOT duplicate legacy bottom composerError or show empty chat state ("No messages yet")!
            rule.onAllNodes(hasText("sync messages", substring = true), useUnmergedTree = true).assertCountEquals(0)
            rule.onAllNodes(hasText("Couldn't refresh", substring = true), useUnmergedTree = true).assertCountEquals(0)
            rule.onAllNodes(hasText("No messages yet", substring = true), useUnmergedTree = true).assertCountEquals(0)
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun permissionSenderPickerRendersPersonalWarningAndServerHintIndependently() {
        val userWithHint = SenderOption(
            key = "user:1",
            label = "Personal Account",
            connector = "lark",
            identity = "user",
            hint = "Will deliver to external group",
        )
        val card = Interaction(
            id = "ix-user-hint",
            machineId = key.machineId,
            sessionId = key.sessionId,
            kind = "permission",
            toolName = "lark_send",
            senderOptions = listOf(userWithHint),
            defaultSender = "user:1",
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                PermissionSenderPicker(interaction = card, draft = AnswerDraft(), update = {}, editable = true)
            }
        }
        rule.onNodeWithText("This will send a message or reply as you.").assertIsDisplayed()
        rule.onNodeWithText("Will deliver to external group").assertIsDisplayed()
    }
}
