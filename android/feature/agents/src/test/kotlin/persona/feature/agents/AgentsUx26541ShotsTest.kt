package persona.feature.agents

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onRoot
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
import java.io.File

/**
 * 360dp light and dark screenshots for #26541 New Agent defaults and flat Agents directory.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class AgentsUx26541ShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(
        System.getProperty("persona.shots")
            ?: System.getenv("PERSONA_SHOTS")
            ?: "build/shots-26541-agents",
    ).also { it.mkdirs() }

    private fun save(name: String) {
        rule.waitForIdle()
        val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use {
            assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test
    fun captureNewAgentResolvedDefaults360dpLightAndDark() {
        val machines = listOf(Machine("mac", "Studio", online = true))
        val service = object : AgentCreationService {
            override val scope = "hub/shots"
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
        val store = object : AgentCreationStore {
            override suspend fun lastMachine(scope: String) = "mac"
            override suspend fun defaults(scope: String, machine: String) = AgentDefaults(cwd = "/code/app", launcher = "claude", mode = "")
            override suspend fun saveDefaults(scope: String, machine: String, defaults: AgentDefaults) = Unit
            override suspend fun pending(scope: String): AgentStartOperation? = null
            override suspend fun pending(scope: String, value: AgentStartOperation?) = Unit
        }
        val model = NewAgentViewModel(service, store, MutableStateFlow(machines))
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                NewAgentPage(model, machines, online = true, onBack = {})
            }
        }
        try {
            rule.waitUntil(5_000) { !model.state.value.loading && model.state.value.launchers.isNotEmpty() }
            for (d in listOf(false, true)) {
                rule.runOnIdle { dark = d }
                save("agents-new-agent-default-mode-${if (d) "dark" else "light"}")
            }
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun captureFlatAgentsDirectory360dpLightAndDark() {
        val sessions = listOf(
            Session(
                machineId = "mac",
                sessionId = "s1",
                title = "Approve release migration",
                cwd = "/code/app",
                state = "needs_you",
                agent = "claude",
                lastText = "Push the migration tag to origin?",
                updatedAt = "2026-01-01T00:00:50Z",
            ),
            Session(
                machineId = "mac",
                sessionId = "s2",
                title = "Fix login retry backoff",
                cwd = "/code/app",
                state = "working",
                agent = "claude",
                lastText = "Running test suite across core modules.",
                updatedAt = "2026-01-01T00:00:40Z",
            ),
            Session(
                machineId = "mac",
                sessionId = "s3",
                title = "Clean staging config",
                cwd = "/code/api",
                state = "idle",
                agent = "codex",
                lastText = null,
                updatedAt = "2026-01-01T00:00:30Z",
            ),
        )
        val machines = listOf(Machine("mac", "MacBook Pro", online = true, icon = "laptop"))
        val pending = listOf(
            Interaction("ix-1", machineId = "mac", sessionId = "s1", kind = "permission", toolName = "Bash"),
        )
        val deps = agentsDependencies(sessions, machines)
        val center = object : InteractionCenter {
            override val pending = MutableStateFlow(pending)
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val model = AgentsViewModel(deps.sessions(), center, deps.connection(), deps.sender(), deps.preferences())
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalHomeChrome provides HomeChrome(emptyList(), "Agents", onSelect = {}, leading = {})) {
                    AgentsScreen(model, NoNavigation, AgentsMetadata())
                }
            }
        }
        rule.waitUntil(5_000) { model.page.value.loaded }
        rule.runOnIdle { model.grouping(AgentGrouping.Recent) }
        for (d in listOf(false, true)) {
            rule.runOnIdle { dark = d }
            save("agents-directory-flat-${if (d) "dark" else "light"}")
        }
    }
}
