package persona.feature.settings

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AppUpdate
import persona.core.contracts.api.AppUpdates
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubGroups
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.PairingRequest
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionState
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.PairedDevices
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.TodosV2AutoSeen
import persona.core.contracts.api.UrgentCallRingStatus
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ChatRoute
import persona.core.navigation.TodoDetailRoute

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PushGradingSettingsUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun todayIso(): String =
        DateTimeFormatter.ISO_OFFSET_DATE_TIME.format(Instant.now().atOffset(ZoneOffset.UTC))

    private class FakeDeviceSettings : DeviceSettings {
        override suspend fun devices() = PairedDevices(emptyList(), null)
        override suspend fun revoke(credentialId: String) = Unit
        override suspend fun preferences() = DeviceNotificationPreferences()
        override suspend fun savePreferences(preferences: DeviceNotificationPreferences) = preferences
    }

    private class FakePushGradingUiApi(
        var enabled: Boolean? = false,
        var intercepts: PushInterceptsResponse? = PushInterceptsResponse(emptyList()),
        var knownTodos: Set<String> = emptySet(),
        var attention: AttentionStatusResponse? = AttentionStatusResponse(
            attention = AttentionState(mode = AttentionMode.NORMAL),
            canWrite = true,
            maxMinutes = 480,
        ),
        var urgent: UrgentCallRingStatus? = UrgentCallRingStatus(ringComputers = true, canWrite = true),
    ) : PushGradingApi {
        var heldCalls = 0
        val attentionRequests = mutableListOf<AttentionUpdateRequest>()

        override suspend fun pushGradingEnabled(): Boolean? = enabled
        override suspend fun setPushGradingEnabled(enabled: Boolean): Boolean {
            this.enabled = enabled
            return enabled
        }
        override suspend fun heldPushes(): PushInterceptsResponse? {
            heldCalls++
            return intercepts
        }
        override fun knownTodoIds(): Set<String> = knownTodos
        override suspend fun attentionMode(manager: String?): AttentionStatusResponse? = attention
        override suspend fun setAttentionMode(request: AttentionUpdateRequest, manager: String?): AttentionStatusResponse {
            attentionRequests += request
            val updated = AttentionStatusResponse(
                attention = AttentionState(
                    mode = request.mode,
                    until = if (request.mode == AttentionMode.NORMAL) null else "2026-12-04T09:30:00+08:00",
                    setBy = "user",
                ),
                canWrite = true,
                maxMinutes = 480,
            )
            attention = updated
            return updated
        }
        override suspend fun urgentCallRing(manager: String?): UrgentCallRingStatus? = urgent
        override suspend fun setUrgentCallRingComputers(
            current: UrgentCallRingStatus,
            ringComputers: Boolean,
            manager: String?,
        ): UrgentCallRingStatus {
            val next = current.copy(ringComputers = ringComputers)
            urgent = next
            return next
        }
    }

    @Test fun pushGradingToggleRevealsHeldPushesSheetAndNavigatesToTodoAndSession() {
        val now = todayIso()
        val api = FakePushGradingUiApi(
            enabled = false,
            knownTodos = setOf("todo_1"),
            intercepts = PushInterceptsResponse(
                listOf(
                    PushIntercept(
                        at = now,
                        level = "P1",
                        reason = "attn_fragment_batch",
                        title = "Review release checklist",
                        also = listOf("Follow-up summary"),
                        todoId = "todo_1",
                        manager = "assistant",
                    ),
                    PushIntercept(
                        at = now,
                        level = "P2",
                        reason = "ln_p2_silent",
                        title = "Background agent finished",
                        machineId = "mac-1",
                        sessionId = "sess-9",
                    ),
                ),
            ),
        )
        val navigated = mutableListOf<NavKey>()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val controller = remember { DeviceSettingsState(FakeDeviceSettings()) {} }
                val items = NotificationPreferences(
                    controller = controller,
                    available = true,
                    pushGrading = api,
                    assistant = CurrentAssistant(),
                    onNavigate = { navigated += it },
                )
                LazyColumn(Modifier.testTag("notify-list")) { items() }
            }
        }
        rule.waitForIdle()

        // Initially push grading is off -> Held pushes entry is hidden.
        rule.onNodeWithTag("notify-list").performScrollToKey("push-grading")
        rule.waitForIdle()
        rule.onNodeWithTag("held-pushes-entry").assertDoesNotExist()
        rule.onNodeWithTag("push-grading-switch").performClick()
        rule.waitForIdle()

        // Turning push grading on reveals Held pushes entry and opens sheet on tap.
        rule.onNodeWithTag("notify-list").performScrollToKey("push-grading")
        rule.onNodeWithTag("held-pushes-entry").performClick()
        rule.waitForIdle()
        assertEquals(1, api.heldCalls)

        // P1 primary & folded `also` summaries appear immediately; P2 starts folded.
        rule.onNodeWithText("Review release checklist").assertIsDisplayed()
        rule.onNodeWithText("Follow-up summary").assertIsDisplayed()
        rule.onNodeWithText("Background agent finished").assertDoesNotExist()

        // Expanding P2 reveals the quiet session item; tapping opens ChatRoute.
        rule.onNodeWithTag("held-pushes-p2-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Background agent finished").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf<NavKey>(ChatRoute("mac-1", "sess-9")), navigated)

        // Re-open sheet and tap the P1 Todo item -> opens TodoDetailRoute.
        rule.onNodeWithTag("notify-list").performScrollToKey("push-grading")
        rule.onNodeWithTag("held-pushes-entry").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Review release checklist").performClick()
        rule.waitForIdle()
        assertEquals(listOf<NavKey>(ChatRoute("mac-1", "sess-9"), TodoDetailRoute("todo_1")), navigated)
    }

    @Test fun olderHubShowsUnsupportedRowWithoutSwitchAndAttentionModeUpdates() {
        val api = FakePushGradingUiApi(
            enabled = null,
            attention = AttentionStatusResponse(
                attention = AttentionState(mode = AttentionMode.NORMAL),
                canWrite = true,
                maxMinutes = 480,
            ),
            urgent = null,
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val controller = remember { DeviceSettingsState(FakeDeviceSettings()) {} }
                val items = NotificationPreferences(
                    controller = controller,
                    available = true,
                    pushGrading = api,
                    assistant = CurrentAssistant(),
                )
                LazyColumn(Modifier.testTag("notify-list")) { items() }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("notify-list").performScrollToKey("push-grading")
        rule.waitForIdle()
        rule.onNodeWithTag("push-grading-unsupported").assertIsDisplayed()
        rule.onNodeWithTag("push-grading-switch").assertDoesNotExist()

        // Select Deep work attention mode.
        rule.onNodeWithTag("notify-list").performScrollToKey("attention-mode")
        rule.waitForIdle()
        rule.onNodeWithTag("attention-mode-immersive").performClick()
        rule.waitForIdle()
        assertEquals(AttentionMode.IMMERSIVE, api.attentionRequests.last().mode)
        rule.onNodeWithTag("notify-list").performScrollToKey("attention-mode")
        rule.onNodeWithTag("attention-mode-end-now").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(AttentionMode.NORMAL, api.attentionRequests.last().mode)
    }

    @Test fun todosV2AttentionPrefsBodyRendersAllControlsAndCommitsChanges() {
        val updates = mutableListOf<AssistantConfigUpdate>()
        var cfg = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.ALL_AUTONOMOUS,
            todosV2PendingReviewSlaHours = 24,
            todosV2CanWaitSlaHours = 48,
            todosV2FoldChildren = true,
            todosV2DigestWindowMinutes = 0,
        )
        val assistantApi = object : LabsAssistantApi {
            override suspend fun config() = cfg
            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
                updates += update
                cfg = cfg.copy(
                    todosV2AutoSeen = update.todosV2AutoSeen ?: cfg.todosV2AutoSeen,
                    todosV2PendingReviewSlaHours = update.todosV2PendingReviewSlaHours ?: cfg.todosV2PendingReviewSlaHours,
                    todosV2CanWaitSlaHours = update.todosV2CanWaitSlaHours ?: cfg.todosV2CanWaitSlaHours,
                    todosV2FoldChildren = update.todosV2FoldChildren ?: cfg.todosV2FoldChildren,
                    todosV2DigestWindowMinutes = update.todosV2DigestWindowMinutes ?: cfg.todosV2DigestWindowMinutes,
                )
                return cfg
            }
        }
        val controller = TodosV2AttentionPrefsController(
            shownManagerId = "assistant",
            requestManager = null,
            assistantApi = assistantApi,
            pushGradingApi = null,
            initialConfig = cfg,
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    TodosV2AttentionPrefsBody(controller = controller)
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("todos-v2-auto-seen-subtasks").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-pending-review-12").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-can-wait-72").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-fold-children").performScrollTo()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-digest-60").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-fold-children").performClick()
        rule.waitForIdle()

        assertEquals(
            listOf(
                AssistantConfigUpdate(todosV2AutoSeen = TodosV2AutoSeen.SUBTASKS),
                AssistantConfigUpdate(todosV2PendingReviewSlaHours = 12),
                AssistantConfigUpdate(todosV2CanWaitSlaHours = 72),
                AssistantConfigUpdate(todosV2DigestWindowMinutes = 60),
                AssistantConfigUpdate(todosV2FoldChildren = false),
            ),
            updates,
        )
    }

    private class FakeAssistantRepoForPrefs(initial: AssistantSnapshot) : AssistantRepository {
        val mutable = MutableStateFlow(initial)
        override val assistant: StateFlow<AssistantSnapshot> = mutable
        override suspend fun refresh() = Unit
        override suspend fun applyAssistantConfig(owner: String, config: AssistantConfig) {
            if (mutable.value.managerId == owner) {
                mutable.value = mutable.value.copy(
                    timelineHighlights = config.timelineHighlights,
                    agentsHighlights = config.agentsHighlights,
                )
            }
        }
    }

    private class FakeAssistantManagementForPrefs(
        var current: AssistantConfig,
        var failConfig: Throwable? = null,
        var configGate: CompletableDeferred<AssistantConfig>? = null,
    ) : AssistantManagement {
        var configCalls = 0
        val updates = mutableListOf<AssistantConfigUpdate>()

        private fun self(): AssistantManagement = this

        override fun forManager(manager: String?): AssistantManagement = self()
        override suspend fun warm() = Unit
        override suspend fun config(): AssistantConfig {
            configCalls++
            configGate?.let { return it.await() }
            failConfig?.let { throw it }
            return current
        }
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            updates += update
            current = current.copy(
                todosV2AutoSeen = update.todosV2AutoSeen ?: current.todosV2AutoSeen,
                todosV2PendingReviewSlaHours = update.todosV2PendingReviewSlaHours ?: current.todosV2PendingReviewSlaHours,
                todosV2CanWaitSlaHours = update.todosV2CanWaitSlaHours ?: current.todosV2CanWaitSlaHours,
                todosV2FoldChildren = update.todosV2FoldChildren ?: current.todosV2FoldChildren,
                todosV2QuietHours = update.todosV2QuietHours ?: current.todosV2QuietHours,
                todosV2DigestWindowMinutes = update.todosV2DigestWindowMinutes ?: current.todosV2DigestWindowMinutes,
            )
            return current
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

    @Test fun notificationsTaskPrefsSheetFetchesFullConfigAndDisplaysSavedValuesInsteadOfDefaults() {
        val repo = FakeAssistantRepoForPrefs(AssistantSnapshot(managerId = "assistant"))
        val savedConfig = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.OFF,
            todosV2PendingReviewSlaHours = 12,
            todosV2CanWaitSlaHours = 72,
            todosV2FoldChildren = false,
            todosV2QuietHours = "23:00-07:00",
            todosV2DigestWindowMinutes = 30,
        )
        val management = FakeAssistantManagementForPrefs(savedConfig)
        val api = FakePushGradingUiApi(enabled = false)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val controller = remember { DeviceSettingsState(FakeDeviceSettings()) {} }
                val items = NotificationPreferences(
                    controller = controller,
                    available = true,
                    pushGrading = api,
                    assistantManagement = management,
                    assistant = CurrentAssistant(),
                    assistantRepository = repo,
                )
                LazyColumn(Modifier.testTag("notify-list")) { items() }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("notify-list").performScrollToKey("task-attention-prefs-entry")
        rule.waitForIdle()
        rule.onNodeWithTag("notifications-task-attention-prefs-entry").performClick()
        rule.waitForIdle()

        // Must fetch full GET /api/v1/assistant config instead of reusing the labs-only snapshot.
        assertEquals(1, management.configCalls)

        // All saved non-default values must be displayed instead of policy defaults.
        rule.onNodeWithTag("todos-v2-auto-seen-off").assertIsSelected()
        rule.onNodeWithTag("todos-v2-auto-seen-all_autonomous").assertIsNotSelected()
        rule.onNodeWithTag("todos-v2-pending-review-12").assertIsSelected()
        rule.onNodeWithTag("todos-v2-pending-review-24").assertIsNotSelected()
        rule.onNodeWithTag("todos-v2-can-wait-72").assertIsSelected()
        rule.onNodeWithTag("todos-v2-can-wait-48").assertIsNotSelected()
        rule.onNodeWithTag("todos-v2-quiet-hours-start").assertTextContains("23:00").assertIsSelected()
        rule.onNodeWithTag("todos-v2-quiet-hours-end").assertTextContains("07:00").assertIsSelected()
        rule.onNodeWithTag("todos-v2-fold-children").performScrollTo()
        rule.waitForIdle()
        rule.onNodeWithTag("todos-v2-digest-30").assertIsSelected()
        rule.onNodeWithTag("todos-v2-digest-0").assertIsNotSelected()
        rule.onNodeWithTag("todos-v2-fold-children").assertIsOff()
    }

    @Test fun notificationsTaskPrefsSheetShowsErrorInsteadOfDefaultsWhenConfigLoadFailsAndRecoversOnRetry() {
        val repo = FakeAssistantRepoForPrefs(AssistantSnapshot(managerId = "assistant"))
        val savedConfig = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.OFF,
            todosV2PendingReviewSlaHours = 12,
            todosV2CanWaitSlaHours = 72,
            todosV2FoldChildren = false,
            todosV2QuietHours = "23:00-07:00",
            todosV2DigestWindowMinutes = 30,
        )
        val management = FakeAssistantManagementForPrefs(
            current = savedConfig,
            failConfig = RuntimeException("assistant config unavailable"),
        )
        val api = FakePushGradingUiApi(enabled = false)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val controller = remember { DeviceSettingsState(FakeDeviceSettings()) {} }
                val items = NotificationPreferences(
                    controller = controller,
                    available = true,
                    pushGrading = api,
                    assistantManagement = management,
                    assistant = CurrentAssistant(),
                    assistantRepository = repo,
                )
                LazyColumn(Modifier.testTag("notify-list")) { items() }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("notify-list").performScrollToKey("task-attention-prefs-entry")
        rule.waitForIdle()
        rule.onNodeWithTag("notifications-task-attention-prefs-entry").performClick()
        rule.waitForIdle()

        assertEquals(1, management.configCalls)
        rule.onNodeWithTag("todos-v2-prefs-load-error").assertIsDisplayed()
        rule.onNodeWithTag("todos-v2-auto-seen-all_autonomous").assertDoesNotExist()
        rule.onNodeWithTag("todos-v2-fold-children").assertDoesNotExist()

        // Recovering and tapping Retry fetches the full config and displays saved values.
        management.failConfig = null
        rule.onNodeWithText(rule.activity.getString(R.string.settings_push_grading_retry)).performClick()
        rule.waitForIdle()

        assertEquals(2, management.configCalls)
        rule.onNodeWithTag("todos-v2-prefs-load-error").assertDoesNotExist()
        rule.onNodeWithTag("todos-v2-auto-seen-off").assertIsSelected()
        rule.onNodeWithTag("todos-v2-fold-children").performScrollTo().assertIsOff()
    }

    @Test
    @Config(qualifiers = "en-w400dp-h2600dp-xhdpi")
    fun labsPageWaitsForAuthoritativeConfigBeforeShowingTodosV2AttentionPrefs() {
        val repo = FakeAssistantRepoForPrefs(AssistantSnapshot(managerId = "assistant", timelineHighlights = true))
        val gate = CompletableDeferred<AssistantConfig>()
        val savedConfig = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.OFF,
            todosV2PendingReviewSlaHours = 12,
            todosV2CanWaitSlaHours = 72,
            todosV2FoldChildren = false,
            todosV2QuietHours = "23:00-07:00",
            todosV2DigestWindowMinutes = 30,
        )
        val management = FakeAssistantManagementForPrefs(current = savedConfig, configGate = gate)
        val services = SettingsServices(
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
            hubs = HubGroups.None,
            assistant = repo,
            assistantManagement = management,
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                LabsPage(
                    services = services,
                    assistant = CurrentAssistant(),
                    connection = ConnectionState.Online,
                    onBack = {},
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("labs-toggle-timeline_highlights").assertIsOn()
        rule.onNodeWithTag("labs-toggle-todos_v2").assertDoesNotExist()
        rule.onNodeWithTag("todos-v2-attention-prefs").assertDoesNotExist()

        // Once authoritative GET /api/v1/assistant completes, the saved preferences appear without duplicate GETs.
        gate.complete(savedConfig)
        rule.waitForIdle()

        assertEquals(1, management.configCalls)
        rule.onNodeWithTag("todos-v2-auto-seen-off").performScrollTo().assertIsSelected()
        rule.onNodeWithTag("todos-v2-pending-review-12").performScrollTo().assertIsSelected()
        rule.onNodeWithTag("todos-v2-can-wait-72").performScrollTo().assertIsSelected()
        rule.onNodeWithTag("todos-v2-quiet-hours-start").performScrollTo().assertTextContains("23:00")
        rule.onNodeWithTag("todos-v2-digest-30").performScrollTo().assertIsSelected()
        rule.onNodeWithTag("todos-v2-fold-children").performScrollTo().assertIsOff()
    }
}
