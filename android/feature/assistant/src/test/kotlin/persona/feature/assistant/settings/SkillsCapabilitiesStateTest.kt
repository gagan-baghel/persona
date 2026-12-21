package persona.feature.assistant.settings

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.api.CapabilityLoadingState
import persona.core.contracts.api.CapabilityPin
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityPinScene
import persona.core.contracts.api.CapabilityPinUpdate
import persona.core.contracts.api.CapabilityPinning
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySensitiveLockedException
import persona.core.contracts.api.CapabilitySource
import persona.core.contracts.api.CapabilityUnsupportedException
import persona.core.contracts.api.CapabilityUsage
import persona.core.contracts.api.CapabilityUsageEntry
import persona.core.contracts.api.CapabilityUsageKind
import persona.core.contracts.api.CapabilityVisibility
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.CustomMcpEnvEntry
import persona.core.contracts.api.CustomMcpFormInput
import persona.core.contracts.api.ManagedMcpServer
import persona.core.contracts.api.ManagedMcpServers
import persona.core.contracts.api.McpServerEnablement
import persona.core.contracts.api.McpServerSource
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceConflictException
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolSurfaceSource
import persona.core.contracts.api.ToolSurfaceStatus
import persona.core.contracts.api.ToolVisibilityPolicies
import persona.core.contracts.api.ToolVisibilityRole
import persona.core.contracts.api.ToolVisibilityRule
import persona.feature.assistant.R

@OptIn(ExperimentalCoroutinesApi::class)
class SkillsCapabilitiesStateTest {
    private class FakeCapabilitiesApi : SkillsCapabilitiesApi {
        var usageHandler: suspend (CapabilityWindow, CapabilityScene) -> CapabilityUsage = { w, s ->
            CapabilityUsage(window = w, scene = s, loadingScene = s, eagerContextBytes = 4096, recommendedBudgetBytes = 16384)
        }
        var pinningHandler: suspend () -> CapabilityPinning = { CapabilityPinning() }
        var updatePinHandler: suspend (CapabilityPinUpdate) -> CapabilityPinning = { CapabilityPinning() }
        var visibilityHandler: suspend () -> ToolVisibilityPolicies = { ToolVisibilityPolicies() }
        var updateVisibilityHandler: suspend (ToolVisibilityPolicies) -> ToolVisibilityPolicies = { it }
        var surfaceHandler: suspend () -> ToolSurfaceStatus = {
            ToolSurfaceStatus(ToolSurfaceMode.LEGACY, ToolSurfaceMode.LEGACY, ToolSurfaceSource.DEFAULT, includesDirections = true)
        }
        var updateSurfaceHandler: suspend (ToolSurfaceMode, ToolSurfaceMode) -> ToolSurfaceStatus = { mode, _ ->
            ToolSurfaceStatus(mode, mode, ToolSurfaceSource.SETTINGS, includesDirections = true)
        }
        var mcpHandler: suspend () -> ManagedMcpServers = { ManagedMcpServers() }
        var updateMcpHandler: suspend (McpServerUpdate) -> ManagedMcpServers = { ManagedMcpServers() }

        val pinUpdates = mutableListOf<CapabilityPinUpdate>()
        val surfaceUpdates = mutableListOf<Pair<ToolSurfaceMode, ToolSurfaceMode>>()
        val visibilityUpdates = mutableListOf<ToolVisibilityPolicies>()
        val mcpUpdates = mutableListOf<McpServerUpdate>()

        override suspend fun capabilityUsage(window: CapabilityWindow, scene: CapabilityScene) = usageHandler(window, scene)
        override suspend fun capabilityPinning() = pinningHandler()
        override suspend fun updateCapabilityPinning(update: CapabilityPinUpdate): CapabilityPinning {
            pinUpdates += update
            return updatePinHandler(update)
        }
        override suspend fun toolVisibility() = visibilityHandler()
        override suspend fun updateToolVisibility(policies: ToolVisibilityPolicies): ToolVisibilityPolicies {
            visibilityUpdates += policies
            return updateVisibilityHandler(policies)
        }
        override suspend fun toolSurface() = surfaceHandler()
        override suspend fun updateToolSurface(mode: ToolSurfaceMode, expectedMode: ToolSurfaceMode): ToolSurfaceStatus {
            surfaceUpdates += mode to expectedMode
            return updateSurfaceHandler(mode, expectedMode)
        }
        override suspend fun managedMcpServers() = mcpHandler()
        override suspend fun updateManagedMcpServer(update: McpServerUpdate): ManagedMcpServers {
            mcpUpdates += update
            return updateMcpHandler(update)
        }
    }

    @Test fun concurrentSceneSwitchDropsStaleResponse() = runTest {
        val mainGate = CompletableDeferred<CapabilityUsage>()
        val leaderReport = CapabilityUsage(
            window = CapabilityWindow.DAYS_7,
            scene = CapabilityScene.LEADER,
            loadingScene = CapabilityScene.LEADER,
            eagerContextBytes = 2048,
            recommendedBudgetBytes = 16384,
        )
        val api = FakeCapabilitiesApi().apply {
            usageHandler = { _, scene ->
                if (scene == CapabilityScene.MAIN) mainGate.await() else leaderReport
            }
        }
        val controller = SkillsCapabilitiesController(api, "assistant")

        val mainJob = async { controller.loadUsage() }
        runCurrent()
        assertTrue(controller.state.value.usageLoading)

        controller.selectScene(CapabilityScene.LEADER)
        assertEquals(CapabilityScene.LEADER, controller.state.value.scene)
        assertEquals(2048, controller.state.value.usage?.eagerContextBytes)

        // Now complete the older MAIN response; generation guard must discard it.
        mainGate.complete(
            CapabilityUsage(
                window = CapabilityWindow.DAYS_7,
                scene = CapabilityScene.MAIN,
                loadingScene = CapabilityScene.MAIN,
                eagerContextBytes = 9999,
                recommendedBudgetBytes = 16384,
            ),
        )
        mainJob.await()
        assertEquals(CapabilityScene.LEADER, controller.state.value.scene)
        assertEquals(2048, controller.state.value.usage?.eagerContextBytes)
    }

    @Test fun toolSurface409ConflictRefreshesLatestStatusAndNotifiesUser() = runTest {
        var currentSurface = ToolSurfaceStatus(
            configuredMode = ToolSurfaceMode.LEGACY,
            effectiveMode = ToolSurfaceMode.LEGACY,
            source = ToolSurfaceSource.DEFAULT,
        )
        val api = FakeCapabilitiesApi().apply {
            surfaceHandler = { currentSurface }
            updateSurfaceHandler = { _, _ ->
                currentSurface = ToolSurfaceStatus(
                    configuredMode = ToolSurfaceMode.COMPACT,
                    effectiveMode = ToolSurfaceMode.COMPACT,
                    source = ToolSurfaceSource.SETTINGS,
                )
                throw ToolSurfaceConflictException(ToolSurfaceConflictException.CODE_CHANGED)
            }
        }
        val controller = SkillsCapabilitiesController(api, "work")
        controller.loadToolSurface()
        assertEquals(ToolSurfaceMode.LEGACY, controller.state.value.toolSurface?.configuredMode)

        controller.setToolSurfaceMode(ToolSurfaceMode.COMPACT)
        assertEquals(listOf(ToolSurfaceMode.COMPACT to ToolSurfaceMode.LEGACY), api.surfaceUpdates)
        assertEquals(ToolSurfaceMode.COMPACT, controller.state.value.toolSurface?.configuredMode)
        assertEquals(R.string.assistant_cap_surface_conflict, controller.state.value.notice?.text?.id)
        assertTrue(controller.state.value.notice?.error == true)
    }

    @Test fun sensitiveLockedToolRejectsPinLocallyAndOn422() = runTest {
        val api = FakeCapabilitiesApi()
        val controller = SkillsCapabilitiesController(api, "assistant")
        val lockedEntry = CapabilityUsageEntry(
            name = "shell_exec",
            kind = CapabilityUsageKind.TOOL,
            source = CapabilitySource.PERSONA,
            effectiveState = CapabilityLoadingState.FOLDED,
            defaultState = CapabilityLoadingState.FOLDED,
            sensitiveLocked = true,
        )
        controller.setToolPin(lockedEntry, CapabilityPinMode.PINNED)
        assertTrue("locally locked tool must never call server to pin", api.pinUpdates.isEmpty())
        assertEquals(R.string.assistant_cap_sensitive_locked_hint, controller.state.value.notice?.text?.id)

        // Server 422 fallback when client didn't know tool was locked
        api.updatePinHandler = { throw CapabilitySensitiveLockedException() }
        controller.setToolPin(lockedEntry.copy(sensitiveLocked = false), CapabilityPinMode.PINNED)
        assertEquals(1, api.pinUpdates.size)
        assertEquals(R.string.assistant_cap_sensitive_locked_hint, controller.state.value.notice?.text?.id)
    }

    @Test fun readOnlyAllSceneBlocksPinAndVisibilityMutations() = runTest {
        val api = FakeCapabilitiesApi()
        val controller = SkillsCapabilitiesController(api, "assistant")
        controller.selectScene(CapabilityScene.ALL)
        assertTrue(controller.state.value.isReadOnly)

        val tool = CapabilityUsageEntry(
            name = "todo_list",
            kind = CapabilityUsageKind.TOOL,
            source = CapabilitySource.PERSONA,
            visibility = CapabilityVisibility.ALLOWED,
        )
        controller.setToolPin(tool, CapabilityPinMode.PINNED)
        controller.toggleToolVisibility("todo_list", enabled = false)
        controller.resetAllPins()
        assertTrue(api.pinUpdates.isEmpty())
        assertTrue(api.visibilityUpdates.isEmpty())
    }

    @Test fun toggleToolVisibilityReadsModifiesAndSavesRoleRule() = runTest {
        val api = FakeCapabilitiesApi().apply {
            visibilityHandler = {
                ToolVisibilityPolicies(roles = mapOf(ToolVisibilityRole.LEADER to ToolVisibilityRule(denylist = listOf("other"))))
            }
        }
        val controller = SkillsCapabilitiesController(api, "assistant")
        controller.toggleToolVisibility("search_web", enabled = false)
        assertEquals(1, api.visibilityUpdates.size)
        val saved = api.visibilityUpdates.single()
        assertEquals(listOf("search_web"), saved.roles[ToolVisibilityRole.MAIN]?.denylist)
        assertEquals(listOf("other"), saved.roles[ToolVisibilityRole.LEADER]?.denylist)
    }

    @Test fun legacyHub404DegradesGracefullyWithoutErrors() = runTest {
        val api = FakeCapabilitiesApi().apply {
            usageHandler = { _, _ -> throw CapabilityUnsupportedException() }
            surfaceHandler = { throw CapabilityUnsupportedException() }
            mcpHandler = { throw CapabilityUnsupportedException() }
        }
        val controller = SkillsCapabilitiesController(api, "assistant")
        controller.loadAll()

        val st = controller.state.value
        assertTrue(st.isLegacyHub)
        assertNull(st.usageError)
        assertNull(st.surfaceError)
        assertNull(st.mcpError)
        assertNull(st.notice)
    }

    @Test fun customMcpFormValidationCatchesInvalidInputsAndAllowsEditsKeepingCurrent() {
        for (reserved in ProtocolCompatibility.personaServers + "persona-desktop") {
            assertEquals(
                CustomMcpFormError.InvalidName,
                validateCustomMcpForm(CustomMcpFormInput(name = reserved, transport = McpTransport.STDIO, command = "npx")),
            )
        }
        assertEquals(
            CustomMcpFormError.MissingCommand,
            validateCustomMcpForm(CustomMcpFormInput(name = "docs", transport = McpTransport.STDIO, command = "  ")),
        )
        assertEquals(
            CustomMcpFormError.InvalidEnvKey("1BAD"),
            validateCustomMcpForm(
                CustomMcpFormInput(
                    name = "docs",
                    transport = McpTransport.STDIO,
                    command = "npx",
                    envEntries = listOf(CustomMcpEnvEntry("1BAD", "secret")),
                ),
            ),
        )
        assertEquals(
            CustomMcpFormError.InvalidUrl,
            validateCustomMcpForm(
                CustomMcpFormInput(name = "remote", transport = McpTransport.HTTP, url = "https://u:p@example.com/mcp"),
            ),
        )
        assertNull(
            validateCustomMcpForm(
                CustomMcpFormInput(name = "remote", transport = McpTransport.HTTP, url = "https://mcp.example.com/sse"),
            ),
        )

        val existing = ManagedMcpServer(
            name = "docs",
            source = McpServerSource.CUSTOM,
            transport = McpTransport.STDIO,
            command = "npx",
            enabled = true,
            pinMode = CapabilityPinMode.DEFAULT,
            envKeys = listOf("API_TOKEN"),
            hasSecrets = true,
        )
        // Edit keeping command blank preserves existing command on server
        assertNull(
            validateCustomMcpForm(
                CustomMcpFormInput(name = "docs", transport = McpTransport.STDIO, command = ""),
                existing = existing,
            ),
        )
        // Switching transport from stdio -> http requires a URL
        assertEquals(
            CustomMcpFormError.InvalidUrl,
            validateCustomMcpForm(
                CustomMcpFormInput(name = "docs", transport = McpTransport.HTTP, url = ""),
                existing = existing,
            ),
        )
    }

    @Test fun saveMcpServerClearsStalePinOverrideWhenRequested() = runTest {
        val api = FakeCapabilitiesApi()
        val controller = SkillsCapabilitiesController(api, "assistant")
        val err = controller.saveMcpServer(
            update = McpServerUpdate(
                name = "docs",
                source = McpServerSource.CUSTOM,
                enabled = McpServerEnablement.ENABLED,
                pinMode = CapabilityPinMode.PINNED,
            ),
            clearPinOverride = true,
        )
        assertNull(err)
        assertEquals(1, api.mcpUpdates.size)
        assertEquals(1, api.pinUpdates.size)
        val clearPin = api.pinUpdates.single() as CapabilityPinUpdate.Single
        assertEquals(CapabilityUsageKind.MCP_SERVER, clearPin.pin.kind)
        assertEquals(CapabilityPinScene.WILDCARD, clearPin.pin.scene)
        assertEquals(CapabilityPinMode.DEFAULT, clearPin.pin.mode)
        assertNotNull(controller.state.value.mcpServers)
        assertFalse(controller.state.value.busyKey != null)
    }
}
