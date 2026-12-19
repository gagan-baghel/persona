package persona.feature.agents

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.lifecycle.viewModelScope
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.LauncherDefault
import persona.core.designsystem.HomeChrome
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.PersonaTheme
import persona.core.domain.sort.AgentGrouping

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h1000dp-xhdpi")
class NewAgentDefaultsAndDirectoryTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val store = object : AgentCreationStore {
        override suspend fun lastMachine(scope: String) = "mac"
        override suspend fun defaults(scope: String, machine: String) = AgentDefaults(cwd = "/code/app", launcher = "claude", mode = "")
        override suspend fun saveDefaults(scope: String, machine: String, defaults: AgentDefaults) = Unit
        override suspend fun pending(scope: String): AgentStartOperation? = null
        override suspend fun pending(scope: String, value: AgentStartOperation?) = Unit
    }

    @Test
    fun newAgentDisplaysResolvedEffectiveDefaultPermissionModeAndFallsBackOnOlderHubs() {
        val machines = listOf(Machine("mac", "Studio", online = true))
        val modernService = object : AgentCreationService {
            override val scope = "hub/modern"
            override suspend fun launchers(machineId: String) = listOf(
                AgentLauncher("claude", agentType = "claude", defaultPermissionMode = "auto"),
            )
            override suspend fun launcherList(machineId: String, host: String?) = AssistantLaunchers(
                launchers = launchers(machineId),
                default = LauncherDefault(provider = "launcher.claude", permissionMode = "auto"),
            )
            override suspend fun directories(machineId: String, path: String) = AgentDirectories("/code/app")
            override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Unknown
            override suspend fun operation(operationId: String) = AgentStartResult.Unknown
        }
        val model = NewAgentViewModel(modernService, store, MutableStateFlow(machines))
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                NewAgentPage(model, machines, online = true, onBack = {})
            }
        }
        try {
            rule.waitUntil(5_000) { !model.state.value.loading && model.state.value.launchers.isNotEmpty() }
            assertEquals("auto", model.state.value.resolvedDefaultPermissionMode)
            val res = rule.activity.resources
            val modeLabel = resolvedPermissionModeLabel(res, "auto")
            val expectedValue = res.getString(R.string.agents_mode_follow_resolved, modeLabel)
            rule.onNodeWithText(expectedValue, substring = true).assertIsDisplayed()
            rule.onNodeWithTag("newAgent.permissionModeHint")
                .assertIsDisplayed()
                .assertTextContains(modeLabel, substring = true)
        } finally {
            model.viewModelScope.cancel()
        }

        // Older hub omitting default_permission_mode falls back cleanly to plain "Follow launcher".
        val olderState = NewAgentState(
            launchers = listOf(AgentLauncher("claude", agentType = "claude", defaultPermissionMode = null)),
            selection = AgentDefaults(launcher = "claude", mode = ""),
        )
        assertNull(olderState.resolvedDefaultPermissionMode)
        val res = rule.activity.resources
        val choices = labeledPermissionChoices(res, permissionModes, olderState.resolvedDefaultPermissionMode)
        assertEquals(res.getString(R.string.agents_mode_follow), choices.first().second)
    }

    @Test
    fun agentsDirectoryShowsPluralizedCountsDirectRowsAndTogglesHiddenSessionsButton() {
        val visible = Session(
            machineId = "mac",
            sessionId = "s1",
            title = "Refactor auth flow",
            cwd = "/code/app",
            state = "working",
            agent = "claude",
            lastText = "Running unit tests now.",
            updatedAt = "2026-01-01T00:00:40Z",
        )
        val noMessages = Session(
            machineId = "mac",
            sessionId = "s2",
            title = "Fresh workspace",
            cwd = "/code/app",
            state = "idle",
            agent = "claude",
            lastText = null,
            updatedAt = "2026-01-01T00:00:30Z",
        )
        val hidden = Session(
            machineId = "mac",
            sessionId = "s-hidden",
            title = "Secret folder run",
            cwd = "/private/secret",
            state = "idle",
            agent = "claude",
            lastText = "Hidden session output",
            updatedAt = "2026-01-01T00:00:20Z",
            hiddenByDirectory = true,
        )
        val machines = listOf(Machine("mac", "MacBook Pro", online = true, icon = "laptop"))
        val pendingApproval = Interaction(
            id = "ix-1",
            machineId = "mac",
            sessionId = "s1",
            kind = "permission",
            toolName = "Bash",
        )
        val deps = agentsDependencies(listOf(visible, noMessages, hidden), machines)
        val center = object : InteractionCenter {
            override val pending = MutableStateFlow(listOf(pendingApproval))
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val placement = MutableStateFlow(UIPlacementEditorState())
        val sidebar = mutableStateOf<AgentsSidebarLayout?>(null)
        val model = AgentsViewModel(deps.sessions(), center, deps.connection(), deps.sender(), deps.preferences())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalUIPlacementState provides placement, LocalHomeChrome provides HomeChrome(emptyList(), "Agents", onSelect = {}, leading = {})) {
                    AgentsScreen(model, NoNavigation, AgentsMetadata(), sidebar = sidebar.value)
                }
            }
        }
        rule.waitUntil(5_000) { model.page.value.loaded }
        rule.runOnIdle { model.grouping(AgentGrouping.Recent) }
        rule.waitForIdle()

        // Pluralized count for 2 visible sessions (hidden excluded by default).
        rule.onNodeWithTag("agents-session-count").assertIsDisplayed()
        rule.onNodeWithText("2 sessions").assertIsDisplayed()
        rule.onNodeWithText("Refactor auth flow").assertIsDisplayed()
        rule.onNodeWithText("Fresh workspace").assertIsDisplayed()
        rule.onNodeWithText("No messages yet").assertIsDisplayed()
        rule.onNodeWithText("1 pending approval").assertIsDisplayed()
        rule.onAllNodesWithText("Secret folder run").assertCountEquals(0)
        assertFalse(model.page.value.includeHidden)

        rule.onNodeWithTag("agents-include-hidden").assertDoesNotExist()
        rule.runOnIdle { placement.value = agentPlacement(SecondaryAction.DirectoryIncludeHidden) }
        // Toggle "Include hidden sessions" secondary button -> reveals hidden session and updates plural count to 3 sessions.
        rule.onNodeWithTag("agents-include-hidden").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) { model.page.value.includeHidden }
        rule.waitForIdle()
        assertTrue(model.page.value.includeHidden)
        rule.onNodeWithText("3 sessions").assertIsDisplayed()
        rule.onNodeWithText("Secret folder run").assertIsDisplayed()
        rule.onNodeWithTag("agents-hidden-note").assertIsDisplayed()

        // The merged sidebar must clear the shared filter even while the toggle remains pinned.
        rule.runOnIdle {
            sidebar.value = AgentsSidebarLayout(
                prefix = {}, footer = {}, waiting = emptyList(), onSearch = {}, searchPick = null, onSearchPicked = {},
            )
        }
        rule.waitUntil(5_000) { !model.page.value.includeHidden }
        rule.onNodeWithTag("agents-include-hidden").assertDoesNotExist()
        rule.onAllNodesWithText("Secret folder run").assertCountEquals(0)
        rule.runOnIdle { sidebar.value = null }
        rule.onNodeWithText("2 sessions").assertIsDisplayed()
        rule.onNodeWithTag("agents-include-hidden").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) { model.page.value.includeHidden }

        // A new window layout must not strand the list in its temporary mode.
        rule.runOnIdle { placement.value = UIPlacementEditorState() }
        rule.waitUntil(5_000) { !model.page.value.includeHidden }
        rule.onNodeWithTag("agents-include-hidden").assertDoesNotExist()
        rule.onAllNodesWithText("Secret folder run").assertCountEquals(0)

        rule.runOnIdle {
            placement.value = agentPlacement(SecondaryAction.DirectoryIncludeHidden, UIPlacementVisibility.More)
        }
        rule.onNodeWithTag("agents-include-hidden").assertDoesNotExist()
        rule.onNodeWithTag("agents-directory-more").performClick()
        rule.onNodeWithTag("agents-include-hidden").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) { model.page.value.includeHidden }
        rule.onNodeWithTag("agents-include-hidden").assertDoesNotExist()
        rule.onNodeWithText("Secret folder run").assertIsDisplayed()

        // Verify singular pluralization ("1 session").
        val res = rule.activity.resources
        assertEquals("1 session", res.getQuantityString(R.plurals.agents_count_sessions, 1, 1))
        assertEquals("2 sessions", res.getQuantityString(R.plurals.agents_count_sessions, 2, 2))
        assertEquals("1 pending approval", res.getQuantityString(R.plurals.agents_dir_pending_approvals, 1, 1))
        assertEquals("3 pending approvals", res.getQuantityString(R.plurals.agents_dir_pending_approvals, 3, 3))
    }
}
