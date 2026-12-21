package persona.android.ui

import android.app.Application
import android.content.ComponentName
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.lang.reflect.Proxy
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.android.navigation.AppNavigator
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.AssistantInboxDraft
import persona.core.contracts.api.AssistantInboxTrays
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ComposerDelivery
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.DraftKey
import persona.core.contracts.api.DraftRepository
import persona.core.contracts.api.DraftSnapshot
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MainConversationSender
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalReduceMotion
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.CoreTasksRoute
import persona.feature.agents.AgentsPreferences
import persona.feature.agents.taskskernel.CoreTaskSessionPaneSlot
import persona.feature.chat.ChatAppBindings
import persona.feature.chat.ChatServices
import persona.feature.chat.ChatWiringSource
import persona.feature.inbox.InboxRepository

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(application = ShellTasksPaneTestApp::class, sdk = [35], qualifiers = "en-w1000dp-h800dp-mdpi")
class ShellTasksPaneTest {
    @get:Rule
    val rule = createEmptyComposeRule()

    @After
    fun tearDown() {
        persona.platform.notify.Notify.viewing(null)
    }

    private inline fun <reified T> unused(): T = Proxy.newProxyInstance(
        T::class.java.classLoader,
        arrayOf(T::class.java),
    ) { _, method, _ ->
        when (method.name) {
            "toString" -> "Unused(${T::class.simpleName})"
            "hashCode" -> 0
            "equals" -> false
            else -> throw UnsupportedOperationException("${T::class.simpleName}.${method.name}")
        }
    } as T

    @Test
    fun shellTasksSessionPane_hostsShellChatWithDetailToggle_switchesSession_andMarksSeen() {
        val app = ApplicationProvider.getApplicationContext<ShellTasksPaneTestApp>()
        Shadows.shadowOf(app.packageManager).addActivityIfNotPresent(ComponentName(app, ComponentActivity::class.java))
        val sessionA = Session("mac", "s-a", title = "Primary task agent", state = "unread", updatedAt = "2026-12-10T09:00:00Z")
        val sessionB = Session("mac", "s-b", title = "Secondary task agent", state = "working", updatedAt = "2026-12-10T09:05:00Z")
        val markedSeen = mutableListOf<Pair<SessionKey, String>>()

        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("mac", "Studio Mac", online = true)))
            override val sessions = MutableStateFlow(listOf(sessionA, sessionB))
            override suspend fun refresh() = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(
                ChatSnapshot(
                    loading = false,
                    verified = true,
                    items = listOf(
                        Item(
                            id = "msg-${session.sessionId}",
                            seq = 1,
                            role = "assistant",
                            kind = "text",
                            text = if (session == sessionA.key) "Hello from agent A" else "Hello from agent B",
                            ts = "2026-12-10T09:00:00Z",
                        ),
                    ),
                ),
            )

            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override suspend fun markSeen(session: SessionKey, itemId: String) {
                markedSeen += session to itemId
            }
        }
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.Online)
            override val events = MutableSharedFlow<ServerEvent>()
            override val lastHello = Hello(serverVersion = "1.0", protocol = 1)
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val assistant = object : AssistantConversations by unused() {
            override val assistant = MutableStateFlow(AssistantSnapshot())
        }
        val inbox: InboxRepository = unused()
        val store = object : DataStore<Preferences> {
            override val data = MutableStateFlow<Preferences>(emptyPreferences())
            override suspend fun updateData(transform: suspend (Preferences) -> Preferences) = transform(data.value).also { data.value = it }
        }
        val hubPrefs = object : HubPreferences {
            override val preferences = MutableStateFlow(HubPreferencesSnapshot())
            override suspend fun refresh() = Unit
            override suspend fun markSeen(session: SessionKey, version: String) = Unit
            override suspend fun togglePin(path: String, space: Boolean) = Unit
            override suspend fun toggleMute(path: String, space: Boolean) = Unit
        }
        val preferences = AgentsPreferences(store, hubPrefs)
        val hubScope = HubScope("hub-1", "test-scope")
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val drafts = object : DraftRepository {
            override fun observe(key: DraftKey) = MutableStateFlow(DraftSnapshot(hubScope, key))
            override suspend fun read(key: DraftKey) = DraftSnapshot(hubScope, key)
            override suspend fun save(key: DraftKey, text: String, expectedVersion: Long) = DraftSnapshot(hubScope, key, text, expectedVersion + 1)
        }
        val management = object : AssistantManagement by unused() {
            override fun forManager(manager: String?) = this
            override suspend fun warm() = Unit
        }
        val composer = object : ChatComposerService {
            override val deliveries = MutableStateFlow(emptyMap<String, ComposerDelivery>())
            override suspend fun upload(session: SessionKey, name: String, file: File): String = error("unused")
            override suspend fun interrupt(session: SessionKey) = Unit
            override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): ComposerDelivery = error("unused")
        }
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction): ChatActionResult = error("unused")
            override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = error("unused")
        }
        val mainSender = object : MainConversationSender {
            override val outbox = sender.outbox
            override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = error("unused")
        }
        val bindings = ChatAppBindings(hubScope, scope, drafts, connection, actions, composer, unused(), management, mainSender)
        val wiring = object : ChatWiringSource {
            override val current = MutableStateFlow<ChatAppBindings?>(bindings)
        }
        app.component = object : ChatServices, persona.feature.chat.ChatRenameServices, dagger.hilt.internal.GeneratedComponent {
            override fun sessionRenamer() = object : persona.core.domain.sort.SessionRenamer {
                override fun project(source: kotlinx.coroutines.flow.Flow<List<Session>>) = source
                override suspend fun rename(session: Session, title: String?, tabName: String?) = false
            }
            override fun chats() = chats
            override fun messages() = sender
            override fun interactions() = interactions
            override fun sessions() = sessionsRepo
            override fun chatWiring() = wiring
            override fun inboxTrays() = object : AssistantInboxTrays {
                override fun drafts(scope: String) = MutableStateFlow(emptyList<AssistantInboxDraft>())
                override suspend fun send(scope: String, draft: AssistantInboxDraft, clientId: String) = false
                override suspend fun refresh(scope: String) = Unit
            }
            override fun assistantRepository() = assistant
        }

        val shellSession = ShellSession(hubScope.path, connection, sessionsRepo, chats, interactions, sender, assistant, inbox, preferences)
        val stack = mutableStateListOf<NavKey>(CoreTasksRoute)
        val navigator = AppNavigator(mapOf(AppTab.Persona to stack), { AppTab.Persona }, {}, chatTab = { AppTab.Agents })
        val feedback = object : AppFeedback {
            override fun failure(error: Throwable, operation: Boolean) = false
            override fun notice(message: String) = false
        }

        var currentKey by mutableStateOf(sessionA.key)
        var detailFolded by mutableStateOf(false)
        var toggles = 0

        ActivityScenario.launch(ComponentActivity::class.java).use { scenario ->
            scenario.onActivity { activity ->
                activity.setContent {
                    PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                        CompositionLocalProvider(LocalReduceMotion provides true) {
                            Box(Modifier.fillMaxSize()) {
                                ShellTasksSessionPane(
                                    slot = CoreTaskSessionPaneSlot(
                                        sessionKey = currentKey,
                                        detailFolded = detailFolded,
                                        taskTitle = "Ship tablet panes",
                                        onToggleDetail = {
                                            toggles++
                                            detailFolded = !detailFolded
                                        },
                                        onOpenFullSession = {},
                                    ),
                                    session = shellSession,
                                    navigator = navigator,
                                    feedback = feedback,
                                    onOpenCard = {},
                                    chatTerminal = { null },
                                )
                            }
                        }
                    }
                }
            }
            rule.waitForIdle()
            rule.onNodeWithText("Hello from agent A").assertIsDisplayed()
            rule.onNodeWithTag("tasks-toggle-detail").assertIsDisplayed().assertIsNotSelected().performClick()
            rule.waitForIdle()
            assertEquals(1, toggles)
            rule.onNodeWithTag("tasks-toggle-detail").assertIsSelected()
            assertEquals(listOf<NavKey>(CoreTasksRoute), stack.toList())

            rule.mainClock.advanceTimeBy(600)
            rule.waitForIdle()
            assertTrue("Expected markSeen for sessionA, got $markedSeen", markedSeen.any { it.first == sessionA.key })

            rule.runOnIdle { currentKey = sessionB.key }
            rule.waitForIdle()
            rule.onNodeWithText("Hello from agent B").assertIsDisplayed()
        }
    }
}

class ShellTasksPaneTestApp : Application(), dagger.hilt.internal.GeneratedComponentManager<Any> {
    lateinit var component: Any
    override fun generatedComponent(): Any = component
}
