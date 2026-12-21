package persona.android.di

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonElement
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.contracts.api.MachinePersonaSessionFilterScope
import persona.core.contracts.api.MachinePersonaSessionFilterSource
import persona.core.contracts.api.PersonaSessionFilterSignal
import java.io.File

/**
 * Verifies multi-hub DI forwarding for Persona-only session filter calls and push streams across
 * [MachineManagement.inGroup], [mergedMachineManagement], [MachineManagementModule], and G19 language reload in
 * [ManagerRosterSource].
 */
class MachinePersonaSessionFilterWiringTest {
    private val primary = GroupNames(null)
    private val other = GroupNames("g0a1b2c3d")

    private class RecordingMachines(val hub: String) : MachineManagement {
        val calls = mutableListOf<String>()
        val signals = MutableSharedFlow<PersonaSessionFilterSignal>(extraBufferCapacity = 8)

        override suspend fun launchers(machineId: String): List<AgentLauncher> = emptyList()
        override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) = LauncherQuotaAnswer()
        override suspend fun reconnect(machineId: String) = Unit
        override suspend fun deploy(machineId: String) = Unit
        override suspend fun herdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun startHerdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun setEngine(machineId: String, engine: String) = Machine(machineId, "")
        override suspend fun claudeSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun codexSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()

        override suspend fun personaSessionFilter(machineId: String, manager: String?): MachinePersonaSessionFilter {
            calls += "get:$machineId:${manager.orEmpty()}"
            return MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Machine,
                hiddenCount = if (hub == "work") 4 else 1,
                totalCount = 9,
            )
        }

        override suspend fun setPersonaSessionFilter(
            machineId: String,
            on: Boolean,
            scope: MachinePersonaSessionFilterScope,
            manager: String?,
        ): MachinePersonaSessionFilter {
            calls += "put:$machineId:$on:$scope:${manager.orEmpty()}"
            return MachinePersonaSessionFilter(on = on, scope = scope, source = MachinePersonaSessionFilterSource.Machine)
        }

        override fun personaSessionFilterChanges(machineId: String, manager: String?): Flow<PersonaSessionFilterSignal> {
            calls += "changes:$machineId:${manager.orEmpty()}"
            return signals
        }
    }

    @Test fun routesPersonaSessionFilterAndChangesToOwningHubWithRawMachineId() = runBlocking<Unit> {
        val home = RecordingMachines("home")
        val work = RecordingMachines("work")
        val managed = mergedMachineManagement(object : MachineRoutes {
            override suspend fun <T> on(machineId: String, call: suspend (MachineManagement) -> T): T =
                if (other.owns(machineId)) call(work.inGroup(other)) else call(home.inGroup(primary))

            override fun <T> flowOn(machineId: String, observe: (MachineManagement) -> Flow<T>): Flow<T> =
                if (other.owns(machineId)) observe(work.inGroup(other)) else observe(home.inGroup(primary))
        })

        val workFilter = managed.personaSessionFilter("macbook~g0a1b2c3d", "mgr-work")
        assertEquals(4, workFilter?.hiddenCount)
        val saved = managed.setPersonaSessionFilter("macbook~g0a1b2c3d", on = false, manager = "mgr-work")
        assertEquals(false, saved.on)

        var received: PersonaSessionFilterSignal? = null
        val collectJob = launch {
            received = managed.personaSessionFilterChanges("macbook~g0a1b2c3d", "mgr-work").first()
        }
        kotlinx.coroutines.yield()
        work.signals.emit(PersonaSessionFilterSignal.FilterChanged)
        collectJob.join()
        assertEquals(PersonaSessionFilterSignal.FilterChanged, received)

        assertEquals(
            listOf(
                "get:macbook:mgr-work",
                "put:macbook:false:Machine:mgr-work",
                "changes:macbook:mgr-work",
            ),
            work.calls,
        )
        assertTrue("primary hub must not receive secondary-hub filter calls", home.calls.isEmpty())

        val homeFilter = managed.personaSessionFilter("macbook")
        assertEquals(1, homeFilter?.hiddenCount)
        assertEquals(listOf("get:macbook:"), home.calls)
    }

    @Test fun productionMachineManagementModuleWiresFlowOnAndRosterReloadsOnLanguageChange() {
        val repoRoot = generateSequence(File(System.getProperty("user.dir") ?: ".").absoluteFile) { it.parentFile }
            .first { File(it, "android/app/src/main/java/persona/android/di/MachineManagementModule.kt").isFile }
        val moduleSource = File(repoRoot, "android/app/src/main/java/persona/android/di/MachineManagementModule.kt").readText()
        assertTrue(
            "MachineManagementModule must override flowOn so personaSessionFilterChanges streams reach MachinesScreen",
            moduleSource.contains("override fun <T> flowOn("),
        )
        val rosterSource = File(repoRoot, "android/app/src/main/java/persona/android/di/ManagerRosterSource.kt").readText()
        assertTrue(
            "ManagerRosterSource must observe ClientLanguage.changes so G19 built-in assistant names refresh on language switch",
            rosterSource.contains("ClientLanguage.changes"),
        )
    }
}
