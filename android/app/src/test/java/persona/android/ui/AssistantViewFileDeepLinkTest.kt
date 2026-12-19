package persona.android.ui

import android.app.Application
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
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
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.ExtensionAssistantHTMLActionInput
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
 * End-to-end regression test through ChatScreen + ChatPageState + PersonaViewBlocks + AssistantViewCard:
 * tapping a `persona://file/<machine>/<path>` action inside a `persona-view` card routes through
 * `ChatChromeBindings.onOpenMachineFile` without falling back to an external URI handler.
 */
@RunWith(AndroidJUnit4::class)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class AssistantViewFileDeepLinkTest {
    private val rule = createAndroidComposeRule<ComponentActivity>()
    @get:Rule val host = RuleChain.outerRule(ComponentActivityHostRule()).around(rule)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)

    @After fun tearDown() {
        scope.cancel()
    }

    private class FakeTasksApi : TasksApi {
        override val features = MutableStateFlow(setOf(AssistantCardActions.Views))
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
        override suspend fun viewAction(conversation: String, key: String, input: ExtensionViewActionInput): AssistantViewAnswer = error("unused")
        override suspend fun viewHtmlAction(conversation: String, key: String, input: ExtensionAssistantHTMLActionInput): AssistantViewAnswer = error("unused")
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun send(message: JsonObject) = true
        override fun reconnect() = Unit
    }

    @Test fun personaFileOpenActionRoutesThroughChatChromeBindings() {
        val key = SessionKey("hub", "conv-1")
        val cardMarkdown = """Inspect the report:

```persona-view
{"title":"Build report","fallback":"Open /tmp/report.md on my-mac.","sections":[{"items":[{"type":"button","title":"Open report","action":{"id":"open-file","open":"persona://file/my-mac/%2Ftmp%2Freport.md"}}]}]}
```""".trimIndent()

        val snapshots = MutableStateFlow(
            ChatSnapshot(
                items = listOf(Item("msg-1#0", seq = 1, role = "assistant", kind = "text", text = cardMarkdown)),
                loading = false,
                verified = true,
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
        val tasks = TasksStore(FakeTasksApi(), FakeConnection(), scope)
        val openedFiles = mutableListOf<Pair<String, String>>()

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
                        chrome = ChatChromeBindings(
                            tasks = tasks,
                            onOpenMachineFile = { machineId, path -> openedFiles += machineId to path },
                        ),
                        renderStyle = ChatRenderStyle.Assistant,
                        embedded = true,
                        showTopBar = false,
                    )
                }
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Open report").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Open report").assertIsDisplayed().performClick()
        rule.waitForIdle()

        assertEquals(listOf("my-mac" to "/tmp/report.md"), openedFiles)
    }
}
