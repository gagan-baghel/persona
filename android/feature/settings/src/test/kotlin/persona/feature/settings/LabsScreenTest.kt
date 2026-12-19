package persona.feature.settings

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ASSISTANT_CONFIGURATION_CONFLICT_CODE
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.HubGroups
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PairingRequest
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.AppUpdate
import persona.core.contracts.api.AppUpdates
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h2600dp-xhdpi")
class LabsScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class FakeAssistantRepo(initial: AssistantSnapshot) : AssistantRepository {
        val mutable = MutableStateFlow(initial)
        override val assistant: StateFlow<AssistantSnapshot> = mutable
        var refreshCount = 0

        override suspend fun refresh() {
            refreshCount++
        }

        override suspend fun applyAssistantConfig(owner: String, config: AssistantConfig) {
            if (mutable.value.managerId == owner) {
                mutable.value = mutable.value.copy(
                    timelineHighlights = config.timelineHighlights,
                    agentsHighlights = config.agentsHighlights,
                    collaborationRoles = config.collaborationRoles,
                )
            }
        }
    }

    private class FakeAssistantManagement(
        private val configs: MutableMap<String, AssistantConfig>,
        private val failUpdate: ((String, AssistantConfigUpdate) -> Throwable?)? = null,
    ) : AssistantManagement {
        val getManagers = mutableListOf<String>()
        val updates = mutableListOf<Pair<String, AssistantConfigUpdate>>()

        private fun scoped(manager: String) = object : AssistantManagement {
            override fun forManager(manager: String?): AssistantManagement =
                this@FakeAssistantManagement.forManager(manager)

            override suspend fun warm() = Unit

            override suspend fun config(): AssistantConfig {
                getManagers += manager
                return configs.getValue(manager)
            }

            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
                updates += manager to update
                failUpdate?.invoke(manager, update)?.let { throw it }
                val current = configs.getValue(manager)
                val updated = current.copy(
                    timelineHighlights = update.timelineHighlights ?: current.timelineHighlights,
                    agentsHighlights = update.agentsHighlights ?: current.agentsHighlights,
                    collaborationRoles = update.collaborationRoles ?: current.collaborationRoles,
                )
                configs[manager] = updated
                return updated
            }

            override suspend fun endConversation(session: SessionKey) = throw UnsupportedOperationException()
            override suspend fun tasks(): List<ScheduledTask> = emptyList()
            override suspend fun saveTask(task: ScheduledTask): ScheduledTask = throw UnsupportedOperationException()
            override suspend fun deleteTask(id: String) = throw UnsupportedOperationException()
            override suspend fun runTask(id: String): SessionKey = throw UnsupportedOperationException()
            override suspend fun freshTask(id: String): ScheduledTask = throw UnsupportedOperationException()
            override suspend fun runs(): List<Run> = emptyList()
            override suspend fun notes(): AssistantNotes = throw UnsupportedOperationException()
            override suspend fun setNotes(text: String) = throw UnsupportedOperationException()
            override suspend fun memory(): List<MemoryFile> = emptyList()
            override suspend fun saveMemory(name: String, content: String) = throw UnsupportedOperationException()
            override suspend fun deleteMemory(name: String) = throw UnsupportedOperationException()
        }

        override fun forManager(manager: String?): AssistantManagement =
            scoped(manager?.takeIf(String::isNotBlank) ?: ManagerRoster.ASSISTANT_MANAGER)

        override suspend fun warm() = Unit
        override suspend fun config(): AssistantConfig = scoped(ManagerRoster.ASSISTANT_MANAGER).config()
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig =
            scoped(ManagerRoster.ASSISTANT_MANAGER).updateConfig(update)
        override suspend fun endConversation(session: SessionKey) = throw UnsupportedOperationException()
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = throw UnsupportedOperationException()
        override suspend fun deleteTask(id: String) = throw UnsupportedOperationException()
        override suspend fun runTask(id: String): SessionKey = throw UnsupportedOperationException()
        override suspend fun freshTask(id: String): ScheduledTask = throw UnsupportedOperationException()
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = throw UnsupportedOperationException()
        override suspend fun setNotes(text: String) = throw UnsupportedOperationException()
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = throw UnsupportedOperationException()
        override suspend fun deleteMemory(name: String) = throw UnsupportedOperationException()
    }

    private class Conflict409 : Exception("setting changed elsewhere"), HubCodedFailure {
        override val status: Int = 409
        override val code: String = ASSISTANT_CONFIGURATION_CONFLICT_CODE
    }

    private fun currentAssistantOf(
        id: String,
        name: String,
        online: Boolean = true,
    ): CurrentAssistant {
        val manager = HubManager(id = id, name = name, online = online, isDefault = id == "assistant")
        val roster = ManagerRoster(
            defaultId = "assistant",
            managers = listOf(
                if (id == "assistant") manager else HubManager(id = "assistant", name = "Persona", online = true, isDefault = true),
            ) + if (id == "assistant") emptyList() else listOf(manager),
        )
        return CurrentAssistant(
            roster = roster,
            choice = AssistantManagerChoice.Choice(hubId = "hub", manager = id.takeUnless { it == "assistant" }, defaultId = "assistant"),
        )
    }

    private fun services(
        demo: Boolean = false,
        assistant: AssistantRepository? = null,
        management: AssistantManagement? = null,
    ) = SettingsServices(
        pairing = object : PairingService {
            override val isPaired = MutableStateFlow(true)
            override suspend fun pair(request: PairingRequest) = Unit
            override suspend fun unpair() = Unit
        },
        connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.Online)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = false
        },
        sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(emptyList<Machine>())
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        },
        updates = object : AppUpdates { override suspend fun check(): AppUpdate? = null },
        demo = demo,
        hubs = HubGroups.None,
        assistant = assistant,
        assistantManagement = management,
    )

    @Test fun labsOmitsGraduatedSwitchesAndKeepsSupportedToggles() {
        val store = AppStyleStore(rule.activity)
        store.setNativeInboxChats(true)
        val repo = FakeAssistantRepo(
            AssistantSnapshot(
                managerId = "assistant",
                timelineHighlights = false,
                agentsHighlights = false,
            ),
        )
        val management = FakeAssistantManagement(
            mutableMapOf(
                "assistant" to AssistantConfig(
                    manager = "assistant",
                    timelineHighlights = false,
                    agentsHighlights = false,
                ),
            ),
        )
        var showLabs by mutableStateOf(false)
        val svc = services(assistant = repo, management = management)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    if (showLabs) {
                        LabsPage(
                            services = svc,
                            assistant = currentAssistantOf("assistant", "Persona"),
                            connection = ConnectionState.Online,
                            onBack = { showLabs = false },
                        )
                    } else {
                        SettingsHomePage(
                            services = svc,
                            query = "",
                            onQuery = {},
                            extensionsAvailable = true,
                            inboxSources = true,
                            extensionSummary = null,
                            channelsAvailable = true,
                            channelList = emptyList(),
                            knowledgeSelectionAvailable = false,
                            connection = ConnectionState.Online,
                            translationValue = null,
                            hubUpdateStatus = null,
                            updateValue = null,
                            selected = null,
                            onOpen = { if (it == persona.core.navigation.SettingsPage.Labs) showLabs = true },
                            onNavigate = {},
                            onClose = null,
                            onDemo = null,
                            onExitDemo = null,
                            footer = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Integrations & Extensions").assertIsDisplayed()

        rule.onNodeWithText("Labs").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("labs-intro").assertExists()
        rule.onNodeWithTag("labs-toggle-integrations_v2").assertDoesNotExist()
        rule.onNodeWithTag("labs-toggle-todos_v2").assertDoesNotExist()
        rule.onNodeWithTag("labs-toggle-timeline_highlights").assertIsOff().assertIsEnabled().performClick()
        rule.onNodeWithTag("labs-toggle-native_inbox_chats").assertIsOn().assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(
            listOf("assistant" to AssistantConfigUpdate(timelineHighlights = true, expectedTimelineHighlights = false)),
            management.updates,
        )
        assertTrue(repo.assistant.value.timelineHighlightsEnabled)
        assertTrue(repo.refreshCount >= 1)
        assertFalse(store.nativeInboxChats.value)

        rule.runOnIdle { showLabs = false }
        rule.onNodeWithText("Integrations & Extensions").assertIsDisplayed()
    }

    @Test fun conflict409RefreshesAndDisplaysNonSilentConflictNotice() {
        val configs = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                timelineHighlights = false,
                agentsHighlights = false,
            ),
        )
        val management = FakeAssistantManagement(configs) { manager, _ ->
            // Simulate concurrent change on another device before our write lands.
            configs[manager] = configs.getValue(manager).copy(agentsHighlights = true)
            Conflict409()
        }
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                LabsPage(
                    services = services(management = management),
                    assistant = currentAssistantOf("assistant", "Persona"),
                    connection = ConnectionState.Online,
                    onBack = {},
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("labs-toggle-agents_highlights").assertIsOff().performClick()
        rule.waitForIdle()

        // Switch refreshes to authoritative hub value (ON) and displays conflict notice.
        rule.onNodeWithTag("labs-toggle-agents_highlights").assertIsOn()
        rule.onNodeWithTag("labs-notice").assertIsDisplayed()
        rule.onNodeWithText("This setting changed on another device. Showing the latest value from the hub.").assertExists()
    }

    @Test fun olderHubDisablesUnsupportedFlagsWithoutSendingWrites() {
        val management = FakeAssistantManagement(mutableMapOf("assistant" to AssistantConfig(manager = "assistant")))
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                LabsPage(
                    services = services(management = management),
                    assistant = currentAssistantOf("assistant", "Persona"),
                    connection = ConnectionState.Online,
                    onBack = {},
                )
            }
        }
        rule.waitForIdle()
        for (flag in AssistantLabFlag.entries) {
            rule.onNodeWithTag("labs-toggle-${flag.wireKey}").assertIsNotEnabled().assertIsOff()
        }
        assertTrue(management.updates.isEmpty())
    }

    @Test fun collaborationRolesTracksSelectedAssistantSettingAndWritesCas() {
        val repo = FakeAssistantRepo(AssistantSnapshot(managerId = "work", collaborationRoles = false))
        val management = FakeAssistantManagement(mutableMapOf("work" to AssistantConfig(manager = "work", collaborationRoles = true)))
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                LabsPage(services(assistant = repo, management = management), currentAssistantOf("work", "Work"),
                    ConnectionState.Online, onBack = {})
            }
        }
        val toggle = rule.onNodeWithTag("labs-toggle-collaboration_roles")
        toggle.assertIsOn().performClick()
        toggle.assertIsOff()
        assertEquals("work" to AssistantConfigUpdate(collaborationRoles = false, expectedCollaborationRoles = true),
            management.updates.single())
        rule.runOnIdle { repo.mutable.value = repo.mutable.value.copy(collaborationRoles = true) }
        toggle.assertIsOn()
        rule.runOnIdle { repo.mutable.value = repo.mutable.value.copy(collaborationRoles = null) }
        toggle.assertIsOff().assertIsNotEnabled()
        assertEquals(1, management.updates.size)
    }

    @Test fun demoModeIsReadOnlyWithZeroNetworkCallsWhileDeviceSwitchWorks() {
        val store = AppStyleStore(rule.activity)
        store.setNativeInboxChats(true)
        val management = FakeAssistantManagement(mutableMapOf("assistant" to AssistantConfig(manager = "assistant")))
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    LabsPage(
                        services = services(demo = true, management = management),
                        assistant = currentAssistantOf("assistant", "Persona"),
                        connection = ConnectionState.Online,
                        onBack = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("labs-demo-notice").assertIsDisplayed()
        rule.onNodeWithTag("labs-toggle-todos_v2").assertDoesNotExist()
        rule.onNodeWithTag("labs-toggle-timeline_highlights").assertIsNotEnabled().assertIsOff()
        assertTrue(management.getManagers.isEmpty())
        assertTrue(management.updates.isEmpty())

        rule.onNodeWithTag("labs-toggle-native_inbox_chats").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertFalse(store.nativeInboxChats.value)
    }

    @Test fun switchingAssistantReloadsLabsForSelectedAssistant() {
        val management = FakeAssistantManagement(
            mutableMapOf(
                "assistant" to AssistantConfig(manager = "assistant", timelineHighlights = false, agentsHighlights = false),
                "work" to AssistantConfig(manager = "work", timelineHighlights = true, agentsHighlights = true),
            ),
        )
        var current by mutableStateOf(currentAssistantOf("assistant", "Persona"))
        val svc = services(management = management)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                LabsPage(
                    services = svc,
                    assistant = current,
                    connection = ConnectionState.Online,
                    onBack = {},
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("labs-toggle-timeline_highlights").assertIsOff()

        rule.runOnIdle {
            current = currentAssistantOf("work", "Work")
        }
        rule.waitForIdle()
        rule.onNodeWithTag("labs-toggle-timeline_highlights").assertIsOn()
        assertEquals(listOf("assistant", "work"), management.getManagers)
    }

    @Test fun offlineAssistantShowsOfflineNoticeWhileKeepingDeviceTogglesUsable() {
        val store = AppStyleStore(rule.activity)
        store.setNativeInboxChats(true)
        val management = FakeAssistantManagement(mutableMapOf("work" to AssistantConfig(manager = "work")))
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    LabsPage(
                        services = services(management = management),
                        assistant = currentAssistantOf("work", "Work", online = false),
                        connection = ConnectionState.Online,
                        onBack = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("labs-assistant-offline").assertIsDisplayed()
        assertTrue(management.getManagers.isEmpty())
        rule.onNodeWithTag("labs-toggle-native_inbox_chats").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertFalse(store.nativeInboxChats.value)

        val terminalNativeVt = rule.onNodeWithTag("labs-toggle-terminal_native_vt")
        terminalNativeVt.assertIsEnabled().assertIsOff().performClick()
        terminalNativeVt.assertIsOn()
        assertTrue(store.terminalNativeVt.value)

        terminalNativeVt.performClick()
        terminalNativeVt.assertIsOff()
        assertFalse(store.terminalNativeVt.value)
        assertTrue(management.updates.isEmpty())
    }

    @Test fun labsRendersCleanlyAcrossAllThreeThemesInLightAndDarkModes() {
        val store = AppStyleStore(rule.activity)
        val state = LabsUiState(
            config = AssistantConfig(
                manager = "assistant",
                timelineHighlights = false,
                agentsHighlights = true,
            ),
        )
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                    LabsPageContent(
                        assistantName = "Persona",
                        assistantOffline = false,
                        demo = false,
                        apiAvailable = true,
                        uiState = state,
                        styleStore = store,
                        onToggle = { _, _ -> },
                        onRetry = {},
                        onBack = {},
                    )
                }
            }
        }
        for (s in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) {
            for (d in listOf(false, true)) {
                rule.runOnIdle {
                    style = s
                    dark = d
                }
                rule.waitForIdle()
                rule.onNodeWithText("Labs").assertExists()
                rule.onNodeWithTag("labs-toggle-agents_highlights").assertIsOn()
                rule.onNodeWithTag("labs-toggle-native_inbox_chats").assertExists()
                rule.onNodeWithTag("labs-toggle-terminal_native_vt").assertExists()
            }
        }
    }
}
