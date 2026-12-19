package persona.feature.settings

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isSelected
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.api.ResolvedBinding
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w320dp-h900dp-xhdpi")
class RoleBindingFieldsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val builtIn = ModelProvider("launcher.claude", "Claude Code", source = "builtin", agent = "claude")
    private val first = ModelProvider("launcher.team", "Team connection", source = "persona", agent = "claude")
    private val second = first.copy(id = "launcher.team-backup", agent = "Claude Code")
    private val codex = ModelProvider("launcher.codex", "Team connection", source = "path", agent = "codex")
    private val providers = listOf(builtIn, first, second, codex)
    private val models = object : ModelConfiguration {
        override suspend fun catalog(): ModelCatalog = error("Only the selected source's models should load")
        override suspend fun purpose(id: String): ModelPurposeDetail = error("No purposes are needed")
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave =
            error("Selecting a source only edits the draft")
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
    }

    @Test fun chooseAgentThenSourceAndKeepLauncherId() {
        var value by mutableStateOf(ModelProfileTierCandidate())
        val configured = ModelProfileTierCandidate(
            launcher = "team", model = "example-model", effort = "high", runtime = "example-runtime",
            channel = "example-channel", speed = "fast", orchestrator = OrchestratorConfig(planner = "example-planner"),
        )
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, 2f)) {
                PersonaTheme(reduceMotion = true) {
                    RoleBindingFields(value, RoleBindingCatalog(providers, models, null, null), true, { value = it })
                }
            }
        }
        val agentRow = rule.onNodeWithTag("collaboration-role-agent")
        val sourceRow = rule.onNodeWithTag("collaboration-role-source")
        sourceRow.assertIsNotEnabled()
        assertTrue(agentRow.getUnclippedBoundsInRoot().height >= 48.dp)
        agentRow.performClick()
        rule.onNodeWithText("Claude Code").performClick()
        assertEquals(ModelProfileTierCandidate(launcher = "claude"), value)
        sourceRow.assertTextContains("Built-in")
        assertTrue(sourceRow.getUnclippedBoundsInRoot().height >= 48.dp)

        rule.runOnIdle { value = configured }
        sourceRow.performClick()
        val current = rule.onNode(hasText("Team connection (team)") and isSelected())
        current.assertIsSelected().performClick()
        assertEquals(configured, value)

        sourceRow.performClick()
        val alternative = rule.onNodeWithText("Team connection (team-backup)").assertIsDisplayed()
        assertTrue(alternative.getUnclippedBoundsInRoot().height >= 48.dp)
        alternative.performClick()
        assertEquals(ModelProfileTierCandidate(launcher = "team-backup"), value)
        sourceRow.assertTextContains("Team connection (team-backup)")

        agentRow.performClick()
        rule.onNodeWithText("Codex").performClick()
        assertEquals(ModelProfileTierCandidate(launcher = "codex"), value)
    }

    @Test fun flatChoicesDistinguishAgentsAndSameAgentSources() {
        val options = providerOptions(rule.activity.resources, ModelPurpose("agent.new"), providers, "launcher.team")
        assertEquals(
            mapOf(
                "launcher.claude" to "Claude Code",
                "launcher.team" to "Team connection · Claude Code (team)",
                "launcher.team-backup" to "Team connection · Claude Code (team-backup)",
                "launcher.codex" to "Team connection · Codex",
            ),
            options.drop(1).associate { it.id to it.label },
        )
    }

    @Test fun summaryShowsResolvedAgentSourceAndModelAndKeepsMissingOrHiddenSelections() {
        val role = ModelRole(
            tier = ModelProfileTier(launcher = "claude", model = "saved-model"),
            resolved = ResolvedBinding(provider = "launcher.team-backup", model = "resolved-model", modelName = "Review model"),
        )
        val res = rule.activity.resources
        assertEquals("Claude Code, Team connection (team-backup), Review model", roleBindingSummary(res, role, providers))
        val hidden = second.copy(hidden = true)
        assertEquals(listOf(first), roleLauncherSources(listOf(first, hidden), ""))
        assertEquals(listOf(first, hidden), roleLauncherSources(listOf(first, hidden), hidden.id))
        assertEquals("Unavailable source", roleLauncherSources(emptyList(), "launcher.missing", "Unavailable source").single().name)
    }
}
