package persona.feature.machines

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertHeightIsAtLeast
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertWidthIsAtLeast
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonElement
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineSystem
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricsDashboard
import persona.core.contracts.MetricsHistory
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.contracts.api.MachinePersonaSessionFilterScope
import persona.core.contracts.api.MachinePersonaSessionFilterSource
import persona.core.contracts.api.PersonaSessionFilterSignal
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

@RunWith(AndroidJUnit4::class)
class MachinePersonaFilterUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val lab = Machine(
        id = "lab",
        name = "Lab",
        kind = "ssh",
        sshHost = "lab.example.com",
        online = true,
        system = MachineSystem(os = "linux", name = "Ubuntu 24.04", cores = 4),
    )

    private val metricsApi = object : MachineMetricsApi {
        override suspend fun dashboard() = MetricsDashboard(emptyList(), step = 60)
        override suspend fun history(machineId: String, range: MetricRange) =
            MetricsHistory(MachineMetrics(machineId, true, lab.system), range.wire, range.step)
    }

    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private class FakeSessions(
        initialMachines: List<Machine>,
        initialSessions: List<Session>,
    ) : SessionsRepository {
        override val machines = MutableStateFlow(initialMachines)
        override val sessions = MutableStateFlow(initialSessions)
        var refreshCalls = 0
        override suspend fun refresh() {
            refreshCalls++
        }
    }

    private class FakeManagement : MachineManagement {
        var filter: MachinePersonaSessionFilter? = MachinePersonaSessionFilter(
            on = true,
            scope = MachinePersonaSessionFilterScope.Machine,
            source = MachinePersonaSessionFilterSource.Machine,
            hiddenCount = 3,
            totalCount = 5,
        )
        var putGate: CompletableDeferred<Unit>? = null
        var putError: Exception? = null
        val signals = MutableSharedFlow<PersonaSessionFilterSignal>(extraBufferCapacity = 8)
        val putCalls = mutableListOf<Triple<String, Boolean, MachinePersonaSessionFilterScope>>()
        var getCalls = 0

        override suspend fun launchers(machineId: String): List<AgentLauncher> = emptyList()
        override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) = LauncherQuotaAnswer()
        override suspend fun reconnect(machineId: String) = Unit
        override suspend fun deploy(machineId: String) = Unit
        override suspend fun herdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun startHerdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun setEngine(machineId: String, engine: String) = Machine(machineId, engine = engine)
        override suspend fun claudeSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun codexSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()

        override suspend fun personaSessionFilter(machineId: String, manager: String?): MachinePersonaSessionFilter? {
            getCalls++
            return filter
        }

        override suspend fun setPersonaSessionFilter(
            machineId: String,
            on: Boolean,
            scope: MachinePersonaSessionFilterScope,
            manager: String?,
        ): MachinePersonaSessionFilter {
            putCalls += Triple(machineId, on, scope)
            putGate?.await()
            putError?.let { throw it }
            val next = MachinePersonaSessionFilter(on = on, scope = scope, source = MachinePersonaSessionFilterSource.Machine)
            filter = next
            return next
        }

        override fun personaSessionFilterChanges(machineId: String, manager: String?): Flow<PersonaSessionFilterSignal> = signals
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun chipShowsAboveSessionsFits360dpHas48dpDismissAndTurnsOffWithBusyGuard() {
        val management = FakeManagement()
        val gate = CompletableDeferred<Unit>()
        management.putGate = gate
        val sessions = FakeSessions(
            listOf(lab),
            listOf(
                Session("lab", "s1", title = "Fix login flow", cwd = "/home/me/app", status = "working"),
                Session("lab", "s2", title = "Release notes", cwd = "/home/me/docs", status = "idle"),
            ),
        )
        val model = MachinesViewModel(metricsApi, sessions, "lab") { 1_793_600_000L }
        runBlocking { model.load(MetricRange.Hour) }
        val actions = MachineActionsViewModel(management, sessions, personaFilterDebounceMillis = 50L)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("root").width(360.dp).height(1400.dp)) {
                    MachinesScreen("lab", model, navigator, actions)
                }
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isNotEmpty()
        }

        val rootBounds = rule.onNodeWithTag("root").getUnclippedBoundsInRoot()
        val chipNode = rule.onNodeWithTag(PERSONA_FILTER_CHIP_TAG).assertIsDisplayed()
        val chipBounds = chipNode.getUnclippedBoundsInRoot()
        val firstSessionBounds = rule.onNodeWithText("Fix login flow").assertIsDisplayed().getUnclippedBoundsInRoot()
        assertTrue("chip should sit directly above the session list", chipBounds.bottom <= firstSessionBounds.top)
        assertTrue("chip must fit within 360dp width without overflow", chipBounds.right <= rootBounds.right)

        rule.onNodeWithText("Persona sessions only").assertIsDisplayed()
        rule.onNodeWithText("3 hidden").assertIsDisplayed()

        val dismissButton = rule.onNodeWithTag(PERSONA_FILTER_CHIP_OFF_TAG)
            .assertIsDisplayed()
            .assertWidthIsAtLeast(48.dp)
            .assertHeightIsAtLeast(48.dp)
        rule.onNodeWithContentDescription("Turn off the Persona-only session filter").assertIsDisplayed()

        // Tap once -> enters busy state; second tap ignored while in flight.
        dismissButton.performClick()
        rule.waitUntil(timeoutMillis = 5_000) { actions.state.value.personaSessionFilterSaving }
        rule.onNodeWithTag(PERSONA_FILTER_CHIP_OFF_TAG).assertIsNotEnabled()
        rule.onNodeWithTag(PERSONA_FILTER_CHIP_OFF_TAG).performClick()
        assertEquals(1, management.putCalls.size)
        assertEquals(Triple("lab", false, MachinePersonaSessionFilterScope.Machine), management.putCalls.single())

        // Complete PUT -> chip disappears and sessions refresh.
        gate.complete(Unit)
        rule.waitUntil(timeoutMillis = 5_000) {
            !actions.state.value.personaSessionFilterSaving &&
                rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isEmpty()
        }
        assertEquals(1, sessions.refreshCalls)
    }

    @Config(sdk = [35], qualifiers = "en-w390dp-h1400dp-xhdpi")
    @Test fun omitsHiddenCountForOlderHubAndHidesChipWhenOffOrNull() {
        val management = FakeManagement().apply {
            filter = MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Default,
                hiddenCount = null,
                totalCount = null,
            )
        }
        val sessions = FakeSessions(listOf(lab), listOf(Session("lab", "s1", title = "Task", cwd = "/app", status = "idle")))
        val model = MachinesViewModel(metricsApi, sessions, "lab") { 1_793_600_000L }
        runBlocking { model.load(MetricRange.Hour) }
        val actions = MachineActionsViewModel(management, sessions)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                Box(Modifier.testTag("root").width(390.dp).height(1400.dp)) {
                    MachinesScreen("lab", model, navigator, actions)
                }
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Persona sessions only").assertIsDisplayed()
        rule.onNodeWithTag(PERSONA_FILTER_CHIP_OFF_TAG).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("hidden").fetchSemanticsNodes().isEmpty())

        // Push event turns filter off -> chip disappears and sessions refresh.
        management.filter = MachinePersonaSessionFilter(on = false, scope = MachinePersonaSessionFilterScope.Machine)
        management.signals.tryEmit(PersonaSessionFilterSignal.FilterChanged)
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isEmpty()
        }
        assertTrue(sessions.refreshCalls >= 1)
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1400dp-xhdpi")
    @Test fun failurePreservesChipAndEmitsErrorNoticeAndPushRefreshesCount() {
        val management = FakeManagement().apply {
            filter = MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Machine,
                hiddenCount = 3,
                totalCount = 7,
            )
            putError = IllegalStateException("read-only device")
        }
        val sessions = FakeSessions(listOf(lab), emptyList())
        val model = MachinesViewModel(metricsApi, sessions, "lab") { 1_793_600_000L }
        runBlocking { model.load(MetricRange.Hour) }
        val actions = MachineActionsViewModel(management, sessions, personaFilterDebounceMillis = 20L)

        val receivedNotices = mutableListOf<MachineNotice>()
        val noticeScope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.Dispatchers.Unconfined)
        val noticeJob = noticeScope.launch { receivedNotices += actions.notices.first() }
        try {
            rule.setContent {
                PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Board) {
                    Box(Modifier.testTag("root").width(360.dp).height(1400.dp)) {
                        MachinesScreen("lab", model, navigator, actions)
                    }
                }
            }
            rule.waitUntil(timeoutMillis = 5_000) {
                rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isNotEmpty()
            }
            rule.onNodeWithText("仅显示 Persona 会话").assertIsDisplayed()
            rule.onNodeWithText("3 个已隐藏").assertIsDisplayed()

            // Tap dismiss -> PUT fails -> chip stays on and error notice fires.
            rule.onNodeWithTag(PERSONA_FILTER_CHIP_OFF_TAG).performClick()
            rule.waitUntil(timeoutMillis = 5_000) {
                !actions.state.value.personaSessionFilterSaving && receivedNotices.isNotEmpty()
            }
            assertEquals(FeedbackStyle.Error, receivedNotices.single().feedbackStyle)
            assertTrue(actions.state.value.personaSessionFilter?.on == true)
            rule.onNodeWithText("3 个已隐藏").assertIsDisplayed()

            // SessionsListEvent debounced refresh updates hidden count to 5.
            management.filter = management.filter!!.copy(hiddenCount = 5)
            management.signals.tryEmit(PersonaSessionFilterSignal.SessionsChanged)
            rule.waitUntil(timeoutMillis = 5_000) {
                actions.state.value.personaSessionFilter?.hiddenCount == 5
            }
            rule.onNodeWithText("5 个已隐藏").assertIsDisplayed()
            assertFalse(actions.state.value.personaSessionFilterSaving)
            assertNull(actions.state.value.removeError)
        } finally {
            noticeJob.cancel()
        }
    }
}
