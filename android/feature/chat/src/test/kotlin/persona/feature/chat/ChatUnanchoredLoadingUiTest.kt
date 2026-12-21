package persona.feature.chat

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.ItemsResponse
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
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

/**
 * End-to-end Compose UI regression test for #32010:
 * Opening a running agent session on an empty cache shows loading feedback first (not suppressed by a
 * synthetic LiveWorkId row), keeps a visible loading indicator above an unanchored incremental work bar
 * when WS pushes beat the initial `/items` page, and converges cleanly once the first page anchors.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp", application = QuestionTestApplication::class)
class ChatUnanchoredLoadingUiTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("computer-a", "running-agent-subtask")
    private val runningSession = Session(
        machineId = key.machineId,
        sessionId = key.sessionId,
        title = "Evaluation run",
        status = "working",
        agent = "antigravity",
    )

    private class FakeHubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class EmptyCache : ChatItemsCache {
        override suspend fun load(session: SessionKey) = CachedChat()
        override suspend fun save(session: SessionKey, snapshot: CachedChat) = Unit
    }

    private class DeferredTransport(
        private val session: Session,
        private val firstPage: CompletableDeferred<ItemsResponse>,
    ) : ChatTransport {
        override suspend fun machines(): List<Machine> = emptyList()
        override suspend fun sessions(): List<Session> = listOf(session)
        override suspend fun interactions(): List<Interaction> = emptyList()
        override suspend fun items(session: SessionKey, query: ItemsQuery): ItemsResponse = firstPage.await()
        override suspend fun fullItem(session: SessionKey, itemId: String): Item = Item(itemId)
        override suspend fun image(session: SessionKey, itemId: String): ByteArray = ByteArray(0)
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    private fun verifyUnanchoredLoadingFlow(style: AppStyle) {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val firstPage = CompletableDeferred<ItemsResponse>()
            val connection = FakeHubConnection()
            val sessions = object : SessionsRepository {
                override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Computer A", online = true)))
                override val sessions = MutableStateFlow(listOf(runningSession))
                override suspend fun refresh() = Unit
            }
            val chats = HubChatRepository(
                transport = DeferredTransport(runningSession, firstPage),
                connection = connection,
                cache = EmptyCache(),
                sessions = sessions,
                scope = scope,
                continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            )
            val sender = object : MessageSender {
                override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            }
            val interactions = object : InteractionCenter {
                override val pending = MutableStateFlow(emptyList<Interaction>())
                override suspend fun refresh() = Unit
                override suspend fun resolve(id: String, resolution: Resolution) = Unit
            }

            rule.setContent {
                PersonaTheme(reduceMotion = true, style = style) {
                    Box(Modifier.fillMaxSize()) {
                        ChatScreen(
                            sessionKey = key,
                            repository = chats,
                            sender = sender,
                            interactions = interactions,
                            sessions = sessions,
                            renderStyle = ChatRenderStyle.Agent,
                            onBack = {},
                        )
                    }
                }
            }

            // 1. Cold open of a running session with empty cache must display initial loading (ChatSkeleton / JLoading),
            //    not suppress it behind a synthetic empty LiveWorkId row.
            rule.waitUntil(10_000) {
                rule.onAllNodes(hasContentDescription("Loading"), useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }

            // 2. An unanchored incremental WS push arrives with a single live thinking step before /items responds.
            val liveThought = Item(
                id = "50#0",
                seq = 50,
                role = "assistant",
                kind = "thinking",
                text = "**Checking sample configuration**",
            )
            runBlocking {
                connection.events.emit(
                    ItemsEvent(
                        machineId = key.machineId,
                        sessionId = key.sessionId,
                        items = listOf(liveThought),
                        fromSeq = 49,
                        toSeq = 50,
                        backlog = false,
                        hasMore = null,
                    ),
                )
            }

            // The collapsed work bar renders AND the loading indicator above it stays visible while unanchored.
            rule.waitUntil(10_000) {
                rule.onAllNodes(hasText("Checking sample configuration", substring = true), useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }
            rule.onNodeWithTag("chat.loading-older").assertIsDisplayed()
            rule.onAllNodes(hasText("No messages yet", substring = true), useUnmergedTree = true).assertCountEquals(0)
            rule.onAllNodes(hasText("Load earlier messages", substring = true), useUnmergedTree = true).assertCountEquals(0)

            // 3. Authoritative first page lands and anchors: loading spinner disappears and history appears cleanly.
            val prompt = Item("1#0", 1, role = "user", kind = "text", text = "Run the benchmark configuration")
            val reply = Item("2#0", 2, role = "assistant", kind = "text", text = "Starting the benchmark now.")
            firstPage.complete(
                ItemsResponse(
                    items = listOf(prompt, reply, liveThought),
                    history = "h1",
                    toSeq = 50,
                    hasMore = true,
                ),
            )

            rule.waitUntil(10_000) {
                rule.onAllNodes(hasText("Run the benchmark configuration", substring = true), useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty() &&
                    rule.onAllNodes(hasText("Load earlier messages", substring = true), useUnmergedTree = true)
                        .fetchSemanticsNodes().isNotEmpty()
            }
            rule.onAllNodes(hasText("Starting the benchmark now.", substring = true), useUnmergedTree = true).assertCountEquals(1)
            rule.onNodeWithTag("chat.loading-older").assertDoesNotExist()
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun glassRunningSessionShowsLoadingForEmptyAndUnanchoredPushThenConverges() {
        verifyUnanchoredLoadingFlow(AppStyle.Glass)
    }

    @Test
    fun briefRunningSessionShowsLoadingForEmptyAndUnanchoredPushThenConverges() {
        verifyUnanchoredLoadingFlow(AppStyle.Brief)
    }
}
