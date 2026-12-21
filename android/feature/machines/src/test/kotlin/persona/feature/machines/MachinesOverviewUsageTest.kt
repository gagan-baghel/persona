package persona.feature.machines

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineSystem
import persona.core.contracts.MachineUsageCard
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricsDashboard
import persona.core.contracts.MetricsHistory
import persona.core.contracts.Session
import persona.core.contracts.UsageTokens
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.MachineDetailRoute
import persona.core.navigation.Navigator
import java.time.Instant

/** Regression tests for Machines overview "Subscription limits" single placement and provider toggles (#32551). */
@RunWith(AndroidJUnit4::class)
class MachinesOverviewUsageTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val now = 1_793_600_000L
    private fun at(offsetSeconds: Long) = Instant.ofEpochSecond(now + offsetSeconds).toString()

    private val mac = Machine(
        id = "mac",
        name = "MacBook",
        kind = "local",
        online = true,
        system = MachineSystem(os = "darwin", distro = "macos", name = "macOS 26", cores = 10, memory = 32L shl 30),
    )

    private val accounts = listOf(
        UsageAccount(
            id = "claude-1",
            provider = "claude",
            name = "Claude Max",
            plan = "max",
            sampledAt = at(-40),
            machines = listOf("MacBook"),
            windows = listOf(UsageWindow("5h", 300, 42.0, at(3600)), UsageWindow("7d", 10080, 35.0, at(3 * 86400))),
        ),
        UsageAccount(
            id = "codex-1",
            provider = "codex",
            name = "Codex Pro",
            plan = "pro",
            sampledAt = at(-60),
            machines = listOf("MacBook"),
            windows = listOf(UsageWindow("5h", 300, 20.0, at(1800)), UsageWindow("7d", 10080, 15.0, at(4 * 86400))),
        ),
    )

    @Before
    fun clearHiddenProviders() {
        writeHiddenUsageProviders(rule.activity.applicationContext, emptySet())
    }

    private fun switchRow(label: String): SemanticsMatcher =
        SemanticsMatcher.expectValue(SemanticsProperties.Role, Role.Switch) and hasText(label)

    @Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
    @Test fun subscriptionLimitsRendersOnceBelowComputersAndRespectsProviderSwitches() {
        val navigated = mutableListOf<NavKey>()
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { navigated += key }
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val usage = MachineUsageCard(today = UsageTokens(input = 10_000, output = 5_000, requests = 4))
        val api = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(
                listOf(MachineMetrics("mac", online = true, system = mac.system, usage = usage)),
                step = 10,
            )
            override suspend fun history(machineId: String, range: MetricRange) =
                MetricsHistory(MachineMetrics("mac", online = true, system = mac.system), range.wire, range.step)
        }
        val repository = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(mac))
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val model = MachinesViewModel(api, repository, null) { now }
        runBlocking { model.load(MetricRange.Hour) }

        rule.setContent {
            val usageState = remember { mutableStateOf(accounts) }
            CompositionLocalProvider(LocalSidebarUsage provides usageState) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(400.dp).height(2400.dp)) {
                        MachinesScreen(null, model, navigator)
                    }
                }
            }
        }
        rule.waitForIdle()

        val usageTitle = rule.activity.getString(R.string.machines_usage_title)
        val usageTypesTitle = rule.activity.getString(R.string.machines_usage_types_title)
        val todayTokensTitle = rule.activity.getString(R.string.machines_tokens_today_title)

        // Subscription limits and its per-type switches appear exactly once.
        rule.onAllNodesWithText(usageTitle).assertCountEquals(1)
        rule.onAllNodesWithText(usageTypesTitle).assertCountEquals(1)
        rule.onAllNodesWithText("42%").assertCountEquals(1)
        rule.onAllNodesWithText("20%").assertCountEquals(1)

        // Ordering matches iOS: Today's tokens -> computers grid -> Subscription limits.
        val todayTop = rule.onNodeWithText(todayTokensTitle).assertIsDisplayed().getUnclippedBoundsInRoot().top
        val machineCard = rule.onNode(hasText("MacBook") and hasClickAction()).assertIsDisplayed()
        val machineBounds = machineCard.getUnclippedBoundsInRoot()
        val usageTitleBounds = rule.onNodeWithText(usageTitle).assertIsDisplayed().getUnclippedBoundsInRoot()
        assertTrue("Today's tokens should sit above the computer card", todayTop < machineBounds.top)
        assertTrue("Subscription limits should sit below the computer card", machineBounds.bottom <= usageTitleBounds.top)

        // Computer card interaction stays intact.
        machineCard.performClick()
        assertEquals(listOf(MachineDetailRoute("mac")), navigated)

        // Per-type switches hide and restore the provider in the single section and persist locally.
        rule.onNode(switchRow("Codex")).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Codex Pro").assertCountEquals(0)
        rule.onAllNodesWithText("20%").assertCountEquals(0)
        rule.onAllNodesWithText("42%").assertCountEquals(1)
        assertTrue("codex" in readHiddenUsageProviders(rule.activity.applicationContext))

        rule.onNode(switchRow("Codex")).performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("20%").assertCountEquals(1)
        assertFalse("codex" in readHiddenUsageProviders(rule.activity.applicationContext))
    }

    @Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
    @Test fun subscriptionLimitsRendersOnceWhenNoComputersExist() {
        val navigator = object : Navigator {
            override fun navigate(key: NavKey) = Unit
            override fun back() = Unit
            override fun selectTab(tab: AppTab) = Unit
        }
        val api = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(emptyList(), step = 10)
            override suspend fun history(machineId: String, range: MetricRange) = error("overview only")
        }
        val repository = object : SessionsRepository {
            override val machines = MutableStateFlow(emptyList<Machine>())
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val model = MachinesViewModel(api, repository, null) { now }
        runBlocking { model.load(MetricRange.Hour) }

        rule.setContent {
            val usageState = remember { mutableStateOf(accounts) }
            CompositionLocalProvider(LocalSidebarUsage provides usageState) {
                PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(400.dp).height(2400.dp)) {
                        MachinesScreen(null, model, navigator)
                    }
                }
            }
        }
        rule.waitForIdle()

        val usageTitle = rule.activity.getString(R.string.machines_usage_title)
        val emptyTitle = rule.activity.getString(R.string.machines_empty_title)

        rule.onAllNodesWithText(usageTitle).assertCountEquals(1)
        val emptyBounds = rule.onNodeWithText(emptyTitle).assertIsDisplayed().getUnclippedBoundsInRoot()
        val usageTitleBounds = rule.onNodeWithText(usageTitle).assertIsDisplayed().getUnclippedBoundsInRoot()
        assertTrue("Subscription limits should sit below the empty state", emptyBounds.bottom <= usageTitleBounds.top)
    }
}
