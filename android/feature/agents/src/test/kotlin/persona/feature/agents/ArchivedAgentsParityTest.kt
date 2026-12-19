package persona.feature.agents

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ArchiveSource
import persona.core.contracts.GroupKeys
import persona.core.contracts.Hello
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentArchives
import persona.core.contracts.api.AgentSearchResult
import persona.core.contracts.api.AgentDisplayApi
import persona.core.contracts.api.AgentsDisplayHub
import persona.core.contracts.api.AgentsDisplayHubs
import persona.core.contracts.api.AgentsDisplaySettings
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.SocketHello
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.Navigator
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ArchivedAgentsParityTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val archivedRows = listOf(
        Session(
            machineId = "mac-1",
            sessionId = "arch-1",
            title = "Quarterly release retro",
            cwd = "/code/persona",
            agent = "claude",
            archived = true,
            updatedAt = "2026-12-01T11:00:00Z",
            archiveSource = ArchiveSource(kind = "user", action = "archive_close", client = "ios-app", device = "Phone"),
        ),
        Session(
            machineId = "mac-1",
            sessionId = "arch-2",
            title = "Refactor build cache",
            cwd = "/code/persona",
            agent = "codex",
            archived = true,
            updatedAt = "2026-11-30T10:00:00Z",
            archiveSource = ArchiveSource(kind = "task_retired", todoId = "todo_12"),
        ),
        Session(
            machineId = "mac-1",
            sessionId = "arch-3",
            title = "Legacy unknown provenance",
            cwd = "/code/persona",
            agent = "claude",
            archived = true,
            updatedAt = "2026-11-29T09:00:00Z",
            archiveSource = ArchiveSource(kind = "future_internal_kind"),
        ),
    )

    @Test fun agentArchivesScreenShowsLocalizedOriginAndOpensAndRestores() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        var restoredKey: SessionKey? = null
        var openedSession: Session? = null
        val api = object : AgentArchives {
            override val supported = true
            override suspend fun list() = archivedRows.filterNot { it.key == restoredKey }
            override suspend fun archive(key: SessionKey) = Unit
            override suspend fun restore(key: SessionKey) { restoredKey = key }
        }
        val state = AgentArchivesState(api, scope) { _, _ -> }
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(700.dp).testTag("archives-shot")) {
                    AgentArchivesScreen(
                        model = state,
                        machineNames = mapOf("mac-1" to "MacBook Pro"),
                        onBack = {},
                        onOpen = { openedSession = it },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Quarterly release retro").assertIsDisplayed()
        rule.onNodeWithText("Closed and archived manually · iOS · Phone", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Automatically archived after the task finished", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Not recorded", substring = true).assertIsDisplayed()
        saveShot("agent-archives-en-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("agent-archives-en-dark")

        rule.onNodeWithText("Quarterly release retro").performClick()
        rule.waitForIdle()
        assertEquals(archivedRows[0].key, openedSession?.key)
    }

    @Test fun compactAgentsSearchShowsActiveAndArchivedHitsAndOpensArchivedSession() {
        val active = Session(
            machineId = "mac-1",
            sessionId = "live-1",
            title = "Quarterly release checklist",
            cwd = "/code/persona",
            agent = "claude",
            state = "idle",
            updatedAt = "2026-12-01T12:00:00Z",
        )
        val archived = archivedRows[0]
        var requestedIncludeArchived = false
        val repo = object : SessionsRepository {
            override val sessions = MutableStateFlow(listOf(active))
            override val machines = MutableStateFlow(listOf(Machine("mac-1", "MacBook Pro", online = true, engine = "herdr")))
            override suspend fun refresh() = Unit
            override suspend fun searchAgentSessions(query: String, limit: Int, includeArchived: Boolean): AgentSearchResult {
                requestedIncludeArchived = includeArchived
                return AgentSearchResult(listOf(active, archived), setOf(null))
            }
        }
        val navKeys = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { navKeys += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val model = AgentsViewModel(
            repository = repo,
            interactions = object : InteractionCenter {
                override val pending = MutableStateFlow(emptyList<Interaction>())
                override suspend fun refresh() = Unit
                override suspend fun resolve(id: String, resolution: Resolution) = Unit
            },
            connection = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.Online)
                override val events = MutableSharedFlow<ServerEvent>()
                override val lastHello = Hello(serverVersion = "1.0.0", protocol = 1, features = listOf("sessions_search", "agent_session_archives"))
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            },
            sender = object : MessageSender {
                override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            },
            preferences = testPreferences(),
        )
        model.query("Quarterly")
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(700.dp).testTag("agents-search-shot")) {
                    AgentsScreen(model = model, navigator = navigator, metadata = AgentsMetadata())
                }
            }
        }
        rule.waitUntil(2_000L) { requestedIncludeArchived && model.archivedSearchHits.value.isNotEmpty() }
        rule.waitForIdle()
        assertTrue(requestedIncludeArchived)
        rule.onNodeWithText("Quarterly release checklist").assertIsDisplayed()
        rule.onNodeWithText("Quarterly release retro").assertIsDisplayed()
        rule.onNodeWithText("Closed and archived manually · iOS · Phone", substring = true).assertIsDisplayed()
        saveShot("agents-search-en-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("agents-search-en-dark")

        rule.onNodeWithTag("archived-search-hit:${archived.key.path}").performClick()
        rule.waitForIdle()
        assertEquals(ChatRoute(archived.machineId, archived.sessionId), navKeys.lastOrNull())
    }

    @Test fun archivedSearchHitsExcludesHiddenBotmuxSessions() {
        val visibleArchived = archivedRows[0]
        val hiddenPrimaryBotmux = Session(
            machineId = "mac-1",
            sessionId = "bot-hidden",
            title = "Quarterly botmux primary",
            paneId = "botmux:room-1",
            archived = true,
            updatedAt = "2026-12-01T10:00:00Z",
        )
        val secondaryMachine = GroupKeys.machine("mac-2", "g1a2b3c4d")
        val visibleSecondaryBotmux = Session(
            machineId = secondaryMachine,
            sessionId = "bot-visible",
            title = "Quarterly botmux work",
            paneId = "botmux:room-2",
            archived = true,
            updatedAt = "2026-12-01T09:00:00Z",
        )
        val repo = object : SessionsRepository {
            override val sessions = MutableStateFlow(emptyList<Session>())
            override val machines = MutableStateFlow(
                listOf(
                    Machine("mac-1", "MacBook Pro", online = true, engine = "herdr"),
                    Machine(secondaryMachine, "Work Mac", online = true, engine = "herdr"),
                ),
            )
            override suspend fun refresh() = Unit
            override suspend fun searchAgentSessions(query: String, limit: Int, includeArchived: Boolean) =
                AgentSearchResult(listOf(visibleArchived, hiddenPrimaryBotmux, visibleSecondaryBotmux), setOf(null, "g1a2b3c4d"))
        }
        val socket = MutableStateFlow<SocketHello?>(SocketHello(1, Hello(protocol = 1, serverVersion = "1.0.0")))
        val hiddenPrimaryApi = object : AgentDisplayApi {
            override suspend fun read() = AgentsDisplaySettings(showBotmux = false, configured = true)
            override suspend fun migrateHidden() = AgentsDisplaySettings(showBotmux = false, configured = true)
        }
        val visibleSecondaryApi = object : AgentDisplayApi {
            override suspend fun read() = AgentsDisplaySettings(showBotmux = true, configured = true)
            override suspend fun migrateHidden() = AgentsDisplaySettings(showBotmux = true, configured = true)
        }
        val displayHubs = AgentsDisplayHubs {
            MutableStateFlow(
                listOf(
                    AgentsDisplayHub("primary", null, true, socket, hiddenPrimaryApi),
                    AgentsDisplayHub("work", "g1a2b3c4d", false, socket, visibleSecondaryApi),
                ),
            )
        }
        val model = AgentsViewModel(
            repository = repo,
            interactions = object : InteractionCenter {
                override val pending = MutableStateFlow(emptyList<Interaction>())
                override suspend fun refresh() = Unit
                override suspend fun resolve(id: String, resolution: Resolution) = Unit
            },
            connection = object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.Online)
                override val events = MutableSharedFlow<ServerEvent>()
                override val lastHello = Hello(serverVersion = "1.0.0", protocol = 1, features = listOf("sessions_search", "agent_session_archives"))
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            },
            sender = object : MessageSender {
                override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            },
            preferences = testPreferences(displayHubs),
        )
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        model.query("Quarterly")
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(700.dp)) {
                    AgentsScreen(model = model, navigator = navigator, metadata = AgentsMetadata())
                }
            }
        }
        rule.waitUntil(2_000L) {
            model.archivedSearchHits.value.map { it.key } == listOf(visibleArchived.key, visibleSecondaryBotmux.key)
        }
        assertEquals(
            listOf(visibleArchived.key, visibleSecondaryBotmux.key),
            model.archivedSearchHits.value.map { it.key },
        )
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    fun zhCnAgentArchivesScreenRendersLocalizedProvenanceCleanly() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val api = object : AgentArchives {
            override val supported = true
            override suspend fun list() = archivedRows
            override suspend fun archive(key: SessionKey) = Unit
            override suspend fun restore(key: SessionKey) = Unit
        }
        val state = AgentArchivesState(api, scope) { _, _ -> }
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(700.dp).testTag("archives-shot")) {
                    AgentArchivesScreen(
                        model = state,
                        machineNames = mapOf("mac-1" to "MacBook Pro"),
                        onBack = {},
                        onOpen = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("手动关闭并归档 · iOS · Phone", substring = true).assertIsDisplayed()
        rule.onNodeWithText("关联任务完成后自动归档", substring = true).assertIsDisplayed()
        rule.onNodeWithText("未记录", substring = true).assertIsDisplayed()
        saveShot("agent-archives-zh-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        saveShot("agent-archives-zh-dark")
    }

    private fun testPreferences(displayHubs: AgentsDisplayHubs? = null): AgentsPreferences {
        val store = object : DataStore<Preferences> {
            override val data = MutableStateFlow(emptyPreferences())
            override suspend fun updateData(transform: suspend (Preferences) -> Preferences) =
                transform(data.value).also { data.value = it }
        }
        val hub = object : HubPreferences {
            override val preferences = MutableStateFlow(HubPreferencesSnapshot())
            override suspend fun refresh() = Unit
            override suspend fun togglePin(path: String, space: Boolean) = Unit
            override suspend fun toggleMute(path: String, space: Boolean) = Unit
            override suspend fun markSeen(session: SessionKey, version: String) = Unit
        }
        return if (displayHubs == null) AgentsPreferences(store, hub) else AgentsPreferences(store, hub, displayHubs)
    }

    private fun saveShot(name: String) {
        val dirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))?.takeIf(String::isNotBlank) ?: return
        val dir = File(dirPath).also { it.mkdirs() }
        val tag = if (name.startsWith("agents-search")) "agents-search-shot" else "archives-shot"
        val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
