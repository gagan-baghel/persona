package persona.feature.assistant.settings

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.MemoryFile

class ParkWatchAutoApproveStateTest {
    private class Api : AssistantSettingsApi {
        var stored = AssistantConfig(manager = "assistant", parkWatchAutoApprove = false)
        var writes = mutableListOf<AssistantConfigUpdate>()
        var fail = false
        var echo: ((AssistantConfig) -> AssistantConfig)? = null

        override suspend fun config() = stored
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            writes += update
            if (fail) error("refused")
            val next = stored.copy(parkWatchAutoApprove = update.parkWatchAutoApprove)
            stored = echo?.invoke(next) ?: next
            return stored
        }
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun deleteMemory(name: String) = Unit
    }

    private class Zone : TimezoneChoice {
        override val phoneZone = "UTC"
        override var followPhone = false
    }

    @Test fun writesOnlyTheWatchFieldAndKeepsTheHubValue() = runTest {
        val api = Api()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertTrue(state.setParkWatchAutoApprove(true))
        assertEquals(1, api.writes.size)
        assertEquals(true, api.writes.single().parkWatchAutoApprove)
        assertEquals(true, state.state.value.config?.parkWatchAutoApprove)
    }

    @Test fun refusalAndUnconfirmedEchoRollBack() = runTest {
        val api = Api().apply { fail = true }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertFalse(state.setParkWatchAutoApprove(true))
        assertEquals(false, state.state.value.config?.parkWatchAutoApprove)

        api.fail = false
        api.echo = { it.copy(parkWatchAutoApprove = false) }
        assertFalse(state.setParkWatchAutoApprove(true))
        assertEquals(false, state.state.value.config?.parkWatchAutoApprove)
    }

    @Test fun olderHubWithoutTheSettingDoesNotWrite() = runTest {
        val api = Api().apply { stored = stored.copy(parkWatchAutoApprove = null) }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertFalse(state.setParkWatchAutoApprove(true))
        assertTrue(api.writes.isEmpty())
    }
}
