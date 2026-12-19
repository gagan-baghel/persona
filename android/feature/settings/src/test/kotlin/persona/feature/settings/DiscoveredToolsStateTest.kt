package persona.feature.settings

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ChannelCatalogView
import persona.core.contracts.api.ChannelConfig
import persona.core.contracts.api.CombinationVerdict
import persona.core.contracts.api.DiscoveredMachineView
import persona.core.contracts.api.DiscoveredOptInUpdate
import persona.core.contracts.api.DiscoveredToolView
import persona.core.contracts.api.DiscoveredToolsResponse
import persona.core.contracts.api.ExecutionCatalog
import persona.core.contracts.api.ExecutionChannelDelete
import persona.core.contracts.api.ExecutionChannelMutation
import persona.core.contracts.api.ExecutionChannelRollback
import persona.core.contracts.api.ExecutionConfig
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.HubLauncher
import persona.core.contracts.api.NewProvider
import persona.core.contracts.api.ProviderPreset
import persona.core.contracts.api.ProviderSetup

class DiscoveredToolsStateTest {
    private class FakeExecution : ExecutionConfig {
        var discoveredResponse: DiscoveredToolsResponse? = DiscoveredToolsResponse(
            version = 1,
            machines = listOf(
                DiscoveredMachineView(
                    machine = "mac-1",
                    name = "Studio Mac",
                    online = true,
                    tools = listOf(
                        DiscoveredToolView(
                            key = "shell:zshrc:cursor",
                            machine = "mac-1",
                            machineName = "Studio Mac",
                            online = true,
                            launcher = "cursor",
                            displayName = "Cursor",
                            agent = "cursor",
                            source = "zshrc",
                            sourceKind = "shell_path",
                            enabled = false,
                        ),
                        DiscoveredToolView(
                            key = "shell:zshrc:pi",
                            machine = "mac-1",
                            machineName = "Studio Mac",
                            online = true,
                            launcher = "pi",
                            displayName = "pi",
                            agent = "pi",
                            source = "zshrc",
                            sourceKind = "shell_path",
                            enabled = false,
                        ),
                        DiscoveredToolView(
                            key = "shell:zshrc:hidden-tool",
                            machine = "mac-1",
                            online = true,
                            launcher = "hidden-tool",
                            source = "zshrc",
                            sourceKind = "shell_path",
                            enabled = false,
                            hidden = true,
                        ),
                    ),
                ),
                DiscoveredMachineView(
                    machine = "mac-empty",
                    name = "Empty Mac",
                    online = true,
                    tools = emptyList(),
                ),
            ),
        )
        var lastUpdate: DiscoveredOptInUpdate? = null
        var saveFailure: Exception? = null

        override suspend fun catalog(machine: String?): ExecutionCatalog? = null
        override suspend fun validate(spec: ExecutionSpec, machine: String?): CombinationVerdict? = null
        override suspend fun channels(): ChannelCatalogView? = null
        override suspend fun saveChannel(config: ChannelConfig, revision: Long?): ExecutionChannelMutation =
            ExecutionChannelMutation.Saved(1L)
        override suspend fun deleteChannel(name: String, revision: Long?): ExecutionChannelDelete =
            ExecutionChannelDelete.Deleted(1L)
        override suspend fun rollbackChannels(revision: Long?): ExecutionChannelRollback =
            ExecutionChannelRollback.RolledBack(1L)

        override suspend fun discovered(machine: String?): DiscoveredToolsResponse? = discoveredResponse

        override suspend fun saveDiscovered(update: DiscoveredOptInUpdate): DiscoveredToolsResponse {
            lastUpdate = update
            saveFailure?.let { throw it }
            val current = discoveredResponse ?: DiscoveredToolsResponse()
            val updatedMachines = current.machines.map { m ->
                if (m.machine != update.machine) m
                else m.copy(
                    tools = m.tools.map { t ->
                        if (t.launcher == update.launcher && t.source == update.source) t.copy(enabled = update.enabled)
                        else t
                    },
                )
            }
            val next = current.copy(machines = updatedMachines)
            discoveredResponse = next
            return next
        }
    }

    @Test
    fun loadsDiscoveredToolsHidesCoreCursorAndFiltersEmptyMachines() = runTest {
        val fake = FakeExecution()
        val model = DiscoveredToolsModel(fake)
        model.load()

        assertFalse(model.state.value.unsupported)
        assertNull(model.state.value.error)
        assertEquals(1, model.state.value.machinesWithTools.size)
        val launchers = model.state.value.machinesWithTools.first().tools.map { it.launcher }
        assertFalse(launchers.contains("cursor"))
        assertEquals(listOf("pi", "hidden-tool"), launchers)
    }

    @Test
    fun olderHub404MarksUnsupportedWithoutError() = runTest {
        val fake = FakeExecution().apply { discoveredResponse = null }
        val model = DiscoveredToolsModel(fake)
        model.load()

        assertTrue(model.state.value.unsupported)
        assertNull(model.state.value.error)
    }

    @Test
    fun togglingExternalToolEnablesItAndRefusesHiddenTool() = runTest {
        val fake = FakeExecution()
        val model = DiscoveredToolsModel(fake)
        model.load()

        val tools = model.state.value.machinesWithTools.first().tools
        val pi = tools[0]
        val hidden = tools[1]

        assertFalse(model.toggle(hidden, true))
        assertNull(fake.lastUpdate)

        assertTrue(model.toggle(pi, true))
        assertEquals("mac-1", fake.lastUpdate?.machine)
        assertEquals("pi", fake.lastUpdate?.launcher)
        assertEquals(true, fake.lastUpdate?.enabled)
        assertTrue(model.state.value.machinesWithTools.first().tools.first().enabled)
        assertNotNull(model.state.value.notice)
    }

    @Test
    fun providerDetailModelUpdatesCursorDefaultPermissionMode() = runTest {
        var savedMode: String? = null
        val cursorLauncher = HubLauncher(
            name = "cursor",
            displayName = "Cursor",
            source = "zshrc",
            agent = "cursor",
            defaultPermissionMode = "bypassPermissions",
        )
        val providers = object : ProviderSetup {
            override suspend fun presets(): List<ProviderPreset> = emptyList()
            override suspend fun add(provider: NewProvider) {}
            override suspend fun launcher(name: String): HubLauncher = cursorLauncher
            override suspend fun setDefaultPermissionMode(name: String, mode: String): HubLauncher {
                savedMode = mode
                return cursorLauncher.copy(defaultPermissionMode = mode)
            }
        }
        val model = ProviderDetailModel(providers, "cursor")
        model.load()
        assertEquals("bypassPermissions", model.state.value.launcher?.defaultPermissionMode)

        assertTrue(model.setDefaultPermissionMode("plan"))
        assertEquals("plan", savedMode)
        assertEquals("plan", model.state.value.launcher?.defaultPermissionMode)
        assertNotNull(model.state.value.savedNotice)
        assertNull(model.state.value.notice)
    }
}
