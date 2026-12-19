package persona.feature.agents

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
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
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewModelScope
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.api.OrchestratorSpec
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

/**
 * Native JVM Compose captures of Android New Agent's unified start-blocker footer and located fields across
 * Glass, Brief, and Board in light and dark themes (and 2× text size) (#21341).
 * PNGs write to `build/new-agent-start-blocker-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h780dp-xhdpi")
class NewAgentStartBlockerShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File =
        File(System.getProperty("persona.shots") ?: "build/new-agent-start-blocker-shots").also { it.mkdirs() }

    private val computers = listOf(Machine("box", "Workstation", online = true, home = "/home/example"))

    private class Store : AgentCreationStore {
        override suspend fun lastMachine(scope: String) = "box"
        override suspend fun defaults(scope: String, machine: String) = AgentDefaults("/code/app", "claude")
        override suspend fun saveDefaults(scope: String, machine: String, defaults: AgentDefaults) = Unit
        override suspend fun pending(scope: String): AgentStartOperation? = null
        override suspend fun pending(scope: String, value: AgentStartOperation?) = Unit
    }

    private class Service : AgentCreationService {
        override val scope = "hub/pairing"
        private val list = listOf(
            AgentLauncher("claude", agentType = "claude"),
            AgentLauncher("codex", agentType = "codex", promptOptional = false),
            AgentLauncher("agy-work", agentType = "agy"),
        )
        override suspend fun launchers(machineId: String) = list
        override suspend fun launcherList(machineId: String) = AssistantLaunchers(list)
        override suspend fun directories(machineId: String, path: String) = AgentDirectories(path.ifEmpty { "/code/app" })
        override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Unknown
        override suspend fun operation(operationId: String) = AgentStartResult.Unknown
        override suspend fun newAgentModel(): ModelPurposeDetail? = null
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? =
            if (launcher == "agy-work") {
                LauncherModels(
                    agent = "agy",
                    models = listOf(
                        AgentModel(id = "gemini-4-neon", name = "Gemini 4 Neon", isDefault = true),
                        AgentModel(
                            id = "gemini-pro-orchestrator",
                            name = "Gemini Pro Orchestrator",
                            orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon", defaultExecutor = "claude-4"),
                        ),
                        AgentModel(id = "claude-4", name = "Claude 4"),
                    ),
                )
            } else {
                LauncherModels(agent = "claude")
            }
    }

    private fun capture(name: String) {
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        out().resolve("$name.png").outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test
    fun capturesBlockerFooterAndLocatedFieldsAcrossStylesLightAndDark() {
        val model = NewAgentViewModel(Service(), Store(), MutableStateFlow(computers))
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.testTag("shot").width(400.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    NewAgentPage(model, computers, online = true, onBack = {})
                }
            }
        }
        try {
            rule.waitUntil(10_000) { model.state.value.initialized && !model.state.value.loading }

            // 1. Required first message blocker (info tone).
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "codex")) }
            rule.waitForIdle()
            for (s in AppStyle.entries) for (d in listOf(false, true)) {
                rule.runOnIdle { style = s; dark = d }
                rule.waitForIdle()
                rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
                rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
                capture("prompt-required-${s.name.lowercase()}-${if (d) "dark" else "light"}")
            }

            // 2. Orchestrator validation blocker (error tone + auto-located Orchestrator field).
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "agy-work")) }
            rule.waitUntil(10_000) { model.state.value.modelList != null && !model.state.value.models.loading }
            rule.runOnIdle {
                model.pickModel("gemini-pro-orchestrator")
                model.orchestrator(OrchestratorConfig(planner = "gemini-pro-orchestrator"))
            }
            rule.waitForIdle()
            for (s in AppStyle.entries) for (d in listOf(false, true)) {
                rule.runOnIdle { style = s; dark = d }
                rule.waitForIdle()
                rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
                rule.onNodeWithTag("newAgent.orch.planner.error").assertIsDisplayed()
                capture("orchestrator-invalid-${s.name.lowercase()}-${if (d) "dark" else "light"}")
            }

            // 3. Invalid directory blocker (error tone + inline error on Directory).
            rule.runOnIdle {
                model.selection(model.state.value.selection.copy(launcher = "claude", cwd = "relative/folder"))
            }
            rule.waitForIdle()
            for (d in listOf(false, true)) {
                rule.runOnIdle { style = AppStyle.Glass; dark = d }
                rule.waitForIdle()
                rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
                rule.onNodeWithTag("newAgent.directory.error").assertIsDisplayed()
                capture("directory-invalid-glass-${if (d) "dark" else "light"}")
            }
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w400dp-h780dp-xhdpi", fontScale = 2f)
    fun capturesChineseAtLargeTextSize() {
        val model = NewAgentViewModel(Service(), Store(), MutableStateFlow(computers))
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.testTag("shot").width(400.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    NewAgentPage(model, computers, online = true, onBack = {})
                }
            }
        }
        try {
            rule.waitUntil(10_000) { model.state.value.initialized && !model.state.value.loading }
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "codex")) }
            rule.waitForIdle()
            for (d in listOf(false, true)) {
                rule.runOnIdle { dark = d }
                rule.waitForIdle()
                rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
                capture("prompt-required-zh-2x-${if (d) "dark" else "light"}")
            }
        } finally {
            model.viewModelScope.cancel()
        }
    }
}
