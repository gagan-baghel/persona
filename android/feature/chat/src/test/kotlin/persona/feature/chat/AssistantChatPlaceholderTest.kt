package persona.feature.chat

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.HomeChrome
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.NavItem
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PhIcons

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class AssistantChatPlaceholderTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val assistantKey = SessionKey("mac", "lead-1")
    private val agentKey = SessionKey("mac", "agent-1")

    private fun fixture(session: Session): Triple<ChatRepository, MessageSender, SessionsRepository> {
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = flowOf(ChatSnapshot(loading = false, items = emptyList()))
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("mac", name = "MacBook", online = true)))
            override val sessions = MutableStateFlow(listOf(session))
            override suspend fun refresh() = Unit
        }
        return Triple(chats, sender, sessions)
    }

    @Test
    fun assistantChatUsesProvidedPlaceholderAndFallsBackWhenNullOrBlank() {
        val session = Session(machineId = "mac", sessionId = "lead-1", title = "Growth", status = "idle", assistant = true)
        val (chats, sender, sessions) = fixture(session)
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<persona.core.contracts.Interaction>())
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun refresh() = Unit
        }
        var placeholder by mutableStateOf<String?>("Message Growth…")
        var readOnly by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalAssistantChatPlaceholder provides placeholder) {
                    ChatScreen(
                        assistantKey, chats, sender, interactions, sessions, onBack = {},
                        renderStyle = ChatRenderStyle.Assistant,
                        embedded = true, showTopBar = false,
                        historyReadOnly = readOnly,
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Message Growth…").assertExists()
        rule.onAllNodesWithText("Ask Persona…").assertCountEquals(0)

        rule.runOnIdle { placeholder = null }
        rule.waitForIdle()
        rule.onNodeWithText("Ask Persona…").assertExists()

        rule.runOnIdle { placeholder = "   " }
        rule.waitForIdle()
        rule.onNodeWithText("Ask Persona…").assertExists()

        rule.runOnIdle {
            placeholder = "Message Growth…"
            readOnly = true
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("Message Growth…").assertCountEquals(0)
    }

    @Test
    fun agentChatIgnoresAssistantPlaceholderOverride() {
        val session = Session(machineId = "mac", sessionId = "agent-1", title = "Repo work", status = "idle", launcher = "claude", assistant = false)
        val (chats, sender, sessions) = fixture(session)
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<persona.core.contracts.Interaction>())
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun refresh() = Unit
        }
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalAssistantChatPlaceholder provides "Message Growth…") {
                    ChatScreen(
                        agentKey, chats, sender, interactions, sessions, onBack = {},
                        renderStyle = ChatRenderStyle.Agent,
                        embedded = true, showTopBar = false,
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("Message Growth…").assertCountEquals(0)
        rule.onNodeWithText("Message Claude").assertExists()
    }

    @Test
    fun homeAssistantHostKeepsCustomPlaceholderAndFallsBackWhenClearedOrReadOnly() {
        val session = Session(machineId = "mac", sessionId = "lead-1", title = "Growth", status = "idle", assistant = true)
        val (chats, sender, sessions) = fixture(session)
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<persona.core.contracts.Interaction>())
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun refresh() = Unit
        }
        val homeChrome = HomeChrome(
            items = listOf(NavItem("assistant", "Assistant", PhIcons.House)),
            selected = "assistant",
            onSelect = {},
            leading = {},
        )
        var placeholder by mutableStateOf<String?>("Message Growth…")
        var readOnly by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(
                    LocalHomeChrome provides homeChrome,
                    LocalAssistantChatPlaceholder provides placeholder,
                ) {
                    ChatScreen(
                        assistantKey, chats, sender, interactions, sessions, onBack = {},
                        renderStyle = ChatRenderStyle.Assistant,
                        embedded = true, showTopBar = false,
                        historyReadOnly = readOnly,
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Message Growth…").assertExists()
        rule.onAllNodesWithText("Ask Persona").assertCountEquals(0)

        rule.runOnIdle { placeholder = null }
        rule.waitForIdle()
        rule.onNodeWithText("Ask Persona").assertExists()
        rule.onAllNodesWithText("Message Growth…").assertCountEquals(0)

        rule.runOnIdle { placeholder = "   " }
        rule.waitForIdle()
        rule.onNodeWithText("Ask Persona").assertExists()

        rule.runOnIdle {
            placeholder = "Message Growth…"
            readOnly = true
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("Message Growth…").assertCountEquals(0)
        rule.onAllNodesWithText("Ask Persona").assertCountEquals(0)
    }
}
