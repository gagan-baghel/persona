package persona.android.ui

import android.app.Application
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.rules.RuleChain
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantViewAnswer
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
import persona.core.contracts.generated.ExtensionViewAction
import persona.core.contracts.generated.ExtensionViewActionInput
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalViewBlocks
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.TasksStore
import persona.core.domain.views.AssistantCardActions
import persona.feature.chat.ChatChromeBindings
import persona.feature.chat.ChatRenderStyle
import persona.feature.chat.ChatScreen
import persona.feature.settings.PersonaViewBlocks

/**
 * End-to-end regression test through ChatScreen + StructuredContent + PersonaViewBlocks + AssistantViewCard:
 * when a streamed `realtime-delta` reply settles to a server `segment` ID via `ChatSnapshot.canonicalItemIds`,
 * its `persona-view` card hits `AssistantViewStore.cards.blocks`, unlocks, restores clickable actions, and submits
 * under the canonical `<segmentId>/0` key while keeping the displayed item ID unchanged.
 */
@RunWith(AndroidJUnit4::class)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class StreamedPersonaViewCardUnlockTest {
    private val rule = createAndroidComposeRule<ComponentActivity>()
    @get:Rule val host = RuleChain.outerRule(ComponentActivityHostRule()).around(rule)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)

    @After fun tearDown() {
        scope.cancel()
    }

    private class FakeTasksApi : TasksApi {
        override val features = MutableStateFlow(setOf(AssistantCardActions.Views))
        val sent = mutableListOf<Triple<String, String, ExtensionViewActionInput>>()

        override suspend fun todos() = emptyList<Todo>()
        override suspend fun feed(conversation: String, since: String?) = FeedResponse()
        override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
        override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
        override suspend fun retryTask(todoId: String): Todo = error("unused")
        override suspend fun removeTask(todoId: String) = Unit
        override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
        override suspend fun today(conversation: String): FeedItem = error("unused")
        override suspend fun mainConversation(): String? = null
        override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer {
            sent += Triple(conversation, key, input)
            return AssistantViewAnswer.Recorded(
                ExtensionViewAction(
                    key = key,
                    action = input.action,
                    values = input.values,
                    clientMsgId = input.clientMsgId,
                    status = "sent",
                    revision = 2L,
                    at = "2026-12-05T02:00:00Z",
                ),
            )
        }
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer =
            error("unused")
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun send(message: JsonObject) = true
        override fun reconnect() = Unit
    }

    @Test fun streamedPersonaViewCardUnlocksAndSubmitsCanonicalKeyInChatScreen() {
        val key = SessionKey("hub", "conv-1")
        val draftId = "realtime-delta:hub/conv-1:1#0"
        val canonicalId = "segment:reply-42#0"
        val cardMarkdown = """Ready to proceed:

```persona-view
{"title":"Release decision","fallback":"Reply to ship release.","sections":[{"items":[{"type":"row","title":"Ship release","subtitle":"Publish to users","action":{"id":"ship","reply":"Ship release now"}}]}]}
```""".trimIndent()

        val userItem = Item("u1#0", seq = 1, role = "user", kind = "text", text = "What next?")
        val streamedItem = Item(draftId, seq = 2, role = "assistant", kind = "text", text = cardMarkdown)
        val snapshots = MutableStateFlow(
            ChatSnapshot(
                items = listOf(userItem, streamedItem),
                loading = false,
                verified = true,
                streamingItemIds = setOf(draftId),
            ),
        )

        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshots
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
            override suspend fun refresh() = Unit
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("hub", name = "Hub", online = true)))
            override val sessions = MutableStateFlow(
                listOf(Session("hub", "conv-1", title = "Persona", status = "idle", assistant = true)),
            )
            override suspend fun refresh() = Unit
        }
        val api = FakeTasksApi()
        val tasks = TasksStore(api, FakeConnection(), scope)
        // Server registers the persisted block under its canonical segment key.
        tasks.cards.block("conv-1", "$canonicalId/0")

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalViewBlocks provides PersonaViewBlocks.blocks) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = sender,
                        interactions = interactions,
                        sessions = sessions,
                        onBack = {},
                        chrome = ChatChromeBindings(tasks = tasks),
                        renderStyle = ChatRenderStyle.Assistant,
                        embedded = true,
                        showTopBar = false,
                    )
                }
            }
        }

        // While streaming and unaliased, the card renders locked (no clickable action).
        // Transcript preparation can finish after Compose first becomes idle.
        rule.waitUntil(5_000) { rule.onNodeWithText("Ship release").isDisplayed() }
        rule.onNodeWithText("Ship release").assertIsDisplayed().assertHasNoClickAction()

        // Transcript settles: item.id remains the stable display draftId, while canonicalItemIds exposes the segment ID.
        rule.runOnIdle {
            snapshots.value = ChatSnapshot(
                items = listOf(userItem, streamedItem),
                loading = false,
                verified = true,
                streamingItemIds = emptySet(),
                canonicalItemIds = mapOf(draftId to canonicalId),
            )
        }
        rule.waitUntil(5_000) { rule.onNode(hasText("Ship release") and hasClickAction()).isDisplayed() }

        // The real AssistantViewCard unlocks automatically and submits using `<canonicalId>/0`.
        rule.onNodeWithText("Ship release").assertIsDisplayed().assertHasClickAction().performClick()
        rule.waitForIdle()

        assertEquals(1, api.sent.size)
        val (conversation, sentKey, input) = api.sent.single()
        assertEquals("conv-1", conversation)
        assertEquals("$canonicalId/0", sentKey)
        assertEquals("ship", input.action)
    }
}
