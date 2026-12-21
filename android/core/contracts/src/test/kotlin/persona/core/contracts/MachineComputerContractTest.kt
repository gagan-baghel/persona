package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import kotlinx.serialization.json.JsonElement

class MachineComputerContractTest {
    @Test fun machineWithoutComputerDecodesNullForOlderHubsOrDisabledExtension() {
        val machine = JsonCodec.decodeFromString<Machine>("""{"id":"mac","name":"MacBook","online":true}""")
        assertNull(machine.computer)
    }

    @Test fun machineWithFullComputerPayloadDecodesAllFields() {
        val raw = """
            {
              "id": "mac",
              "name": "MacBook",
              "online": true,
              "computer": {
                "enabled": true,
                "installed": true,
                "version": "0.38.0",
                "daemon": true,
                "accessibility": "granted",
                "screen_recording": "missing",
                "desktop": "active",
                "screen_sharing": true,
                "ready": false,
                "note": "Screen Recording missing",
                "backend": "lcu",
                "chatgpt": true,
                "no_auto_lock": true,
                "screen_x264": true,
                "checked": "2026-12-14T01:00:00Z",
                "job": {
                  "kind": "grant",
                  "state": "running",
                  "step": "Opening settings",
                  "error": ""
                }
              }
            }
        """.trimIndent()
        val machine = JsonCodec.decodeFromString<Machine>(raw)
        val c = requireNotNull(machine.computer)
        assertTrue(c.enabled)
        assertTrue(c.installed)
        assertEquals("0.38.0", c.version)
        assertTrue(c.daemon)
        assertEquals("granted", c.accessibility)
        assertEquals("missing", c.screenRecording)
        assertEquals("active", c.desktop)
        assertTrue(c.screenSharing)
        assertFalse(c.ready)
        assertEquals("Screen Recording missing", c.note)
        assertEquals("lcu", c.backend)
        assertTrue(c.chatgpt)
        assertTrue(c.noAutoLock)
        assertTrue(c.screenX264)
        assertEquals("2026-12-14T01:00:00Z", c.checked)
        assertEquals(MachineJob(kind = "grant", state = "running", step = "Opening settings", error = ""), c.job)
    }

    @Test fun computerMinimalPayloadAndAppDecodeWithDefaults() {
        val minimal = JsonCodec.decodeFromString<MachineComputer>("""{"enabled":false}""")
        assertFalse(minimal.enabled)
        assertFalse(minimal.installed)
        assertNull(minimal.backend)
        assertNull(minimal.job)

        val app = JsonCodec.decodeFromString<ComputerApp>("""{"bundle_id":"com.apple.calculator","name":"Calculator","at":"2026-12-14T01:02:00Z"}""")
        assertEquals("com.apple.calculator", app.bundleId)
        assertEquals("Calculator", app.name)
        assertEquals("2026-12-14T01:02:00Z", app.at)
    }

    @Test fun machineManagementDefaultComputerMethodsThrowUnsupported() = runBlocking {
        val stub = object : MachineManagement {
            override suspend fun launchers(machineId: String) = emptyList<AgentLauncher>()
            override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) = LauncherQuotaAnswer()
            override suspend fun reconnect(machineId: String) = Unit
            override suspend fun deploy(machineId: String) = Unit
            override suspend fun herdr(machineId: String): HerdrState = error("unused")
            override suspend fun startHerdr(machineId: String): HerdrState = error("unused")
            override suspend fun setEngine(machineId: String, engine: String) = Machine(machineId)
            override suspend fun claudeSettings(machineId: String) = emptyList<ClaudeSetting>()
            override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement) = emptyList<ClaudeSetting>()
            override suspend fun codexSettings(machineId: String) = emptyList<ClaudeSetting>()
            override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement) = emptyList<ClaudeSetting>()
        }
        assertTrue(runCatching { stub.computer("m") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { stub.setComputer("m", true) }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { stub.computerJob("m", "install") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { stub.computerApps("m") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { stub.revokeComputerApp("m", "com.apple.calculator") }.exceptionOrNull() is UnsupportedOperationException)
    }
}
