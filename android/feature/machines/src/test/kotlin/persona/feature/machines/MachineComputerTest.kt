package persona.feature.machines

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonElement
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.ComputerApp
import persona.core.contracts.ComputerAppsAnswer
import persona.core.contracts.Machine
import persona.core.contracts.MachineComputer
import persona.core.contracts.MachineJob
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.ManagerRoster
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@OptIn(ExperimentalCoroutinesApi::class)
class MachineComputerTest {
    @Before fun main() = kotlinx.coroutines.Dispatchers.setMain(UnconfinedTestDispatcher())
    @After fun reset() = kotlinx.coroutines.Dispatchers.resetMain()

    private open class StubApi : MachineManagement {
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

    @Test fun computerViewStateCoversAllMachineStatesAndBackends() {
        assertEquals(ComputerViewState.Off, computerViewState(MachineComputer(enabled = false), online = true))
        assertEquals(ComputerViewState.Offline, computerViewState(MachineComputer(enabled = true), online = false))

        assertEquals(
            ComputerViewState.Installing(step = "Downloading", canCancel = true),
            computerViewState(MachineComputer(enabled = true, job = MachineJob("install", "running", step = "Downloading")), online = true),
        )
        assertEquals(
            ComputerViewState.Granting(listOf(ComputerPermission.ScreenRecording)),
            computerViewState(
                MachineComputer(
                    enabled = true,
                    installed = true,
                    daemon = true,
                    accessibility = "granted",
                    screenRecording = "missing",
                    job = MachineJob("grant", "running"),
                ),
                online = true,
            ),
        )
        assertEquals(
            ComputerViewState.NotInstalled(failed = false, error = null, isLcu = false),
            computerViewState(MachineComputer(enabled = true, installed = false), online = true),
        )
        assertEquals(
            ComputerViewState.NotInstalled(failed = true, error = "checksum mismatch", isLcu = true),
            computerViewState(
                MachineComputer(
                    enabled = true,
                    installed = false,
                    backend = "lcu",
                    job = MachineJob("install", "failed", error = "checksum mismatch"),
                ),
                online = true,
            ),
        )
        assertEquals(
            ComputerViewState.Locked,
            computerViewState(MachineComputer(enabled = true, installed = true, desktop = "locked"), online = true),
        )
        assertEquals(
            ComputerViewState.GrantedWaiting(listOf(ComputerPermission.Accessibility)),
            computerViewState(
                MachineComputer(
                    enabled = true,
                    installed = true,
                    daemon = true,
                    accessibility = "missing",
                    screenRecording = "granted",
                    job = MachineJob("grant", "done"),
                ),
                online = true,
            ),
        )
        assertEquals(
            ComputerViewState.MissingPermissions(
                missing = listOf(ComputerPermission.Accessibility, ComputerPermission.ScreenRecording),
                error = "timed out",
            ),
            computerViewState(
                MachineComputer(
                    enabled = true,
                    installed = true,
                    daemon = true,
                    accessibility = "missing",
                    screenRecording = "missing",
                    job = MachineJob("grant", "failed", error = "timed out"),
                ),
                online = true,
            ),
        )
        assertEquals(
            ComputerViewState.Ready(version = "0.38.0", isLcu = false),
            computerViewState(MachineComputer(enabled = true, installed = true, ready = true, version = "0.38.0"), online = true),
        )
        assertEquals(
            ComputerViewState.Ready(version = "1.2.0", isLcu = true),
            computerViewState(MachineComputer(enabled = true, installed = true, ready = true, backend = "lcu", version = "1.2.0"), online = true),
        )
        assertEquals(
            ComputerViewState.Unknown(note = "Daemon stopped"),
            computerViewState(MachineComputer(enabled = true, installed = true, ready = false, note = "Daemon stopped"), online = true),
        )
    }

    @Test fun watchesComputerPollsOnlyWhenRunningOrWaitingForGrantApproval() {
        val installing = MachineComputer(enabled = true, job = MachineJob("install", "running"))
        assertTrue(watchesComputer(installing, online = true))
        assertFalse(watchesComputer(installing, online = false))
        assertFalse(watchesComputer(installing.copy(enabled = false), online = true))

        val grantWaiting = MachineComputer(
            enabled = true,
            installed = true,
            daemon = true,
            accessibility = "missing",
            job = MachineJob("grant", "done"),
        )
        assertTrue(watchesComputer(grantWaiting, online = true))
        assertFalse(watchesComputer(grantWaiting.copy(accessibility = "granted", screenRecording = "granted"), online = true))
        assertFalse(watchesComputer(MachineComputer(enabled = true, installed = true, ready = true), online = true))
    }

    @Test fun grantStepsPutApprovedPermissionsFirstAndOrderRemainingSteps() {
        val bothMissing = computerGrantSteps(MachineComputer(accessibility = "missing", screenRecording = "missing"))
        assertEquals(listOf("accessibility", "screen", "prompt", "recheck"), bothMissing.map { it.id })
        assertTrue(bothMissing.none { it.done })
        assertEquals(R.string.machines_computer_step_screen_todo_same_place, bothMissing[1].textRes)

        val screenMissing = computerGrantSteps(MachineComputer(accessibility = "granted", screenRecording = "missing"))
        assertEquals(listOf("accessibility", "screen", "prompt", "recheck"), screenMissing.map { it.id })
        assertTrue(screenMissing[0].done)
        assertFalse(screenMissing[1].done)
        assertEquals(R.string.machines_computer_step_screen_todo, screenMissing[1].textRes)
    }

    @Test fun computerAppsOwnerResolvesStampedSameGroupAndCrossHubOwners() {
        val roster = ManagerRoster(
            managers = listOf(HubManager("mgr-default", name = "Main", isDefault = true)),
            defaultId = "mgr-default",
        )
        assertEquals("mgr-explicit", computerAppsOwner(Machine("mac", manager = "mgr-explicit"), roster, managerGroup = null))
        assertEquals("mgr-default", computerAppsOwner(Machine("mac", manager = null), roster, managerGroup = null))
        assertEquals(
            ManagerRoster.ASSISTANT_MANAGER,
            computerAppsOwner(Machine("mac~g0a1b2c3d", manager = null), roster, managerGroup = null),
        )
    }

    @Test fun classifyComputerAppsFailureMapsKnownServerAndProtocolCodes() {
        assertEquals(
            ComputerAppsFailure.OwnerChanged,
            classifyComputerAppsFailure(HubFailure(HubError.Server, "changed", 409, "machine_owner_changed")),
        )
        assertEquals(
            ComputerAppsFailure.Denied,
            classifyComputerAppsFailure(HubFailure(HubError.Server, "forbidden", 403)),
        )
        assertEquals(
            ComputerAppsFailure.Unsupported,
            classifyComputerAppsFailure(HubFailure(HubError.Server, "not found", 404)),
        )
        assertEquals(
            ComputerAppsFailure.InvalidResponse,
            classifyComputerAppsFailure(HubFailure(HubError.Protocol, "bad", code = "invalid_computer_apps_response")),
        )
        assertTrue(classifyComputerAppsFailure(IllegalStateException("boom")) is ComputerAppsFailure.Other)
    }

    @Test fun staleRefreshNeverOverwritesNewerSwitchToggle() = runTest {
        val slowRead = CompletableDeferred<MachineComputer>()
        val api = object : StubApi() {
            override suspend fun computer(machineId: String): MachineComputer = slowRead.await()
            override suspend fun setComputer(machineId: String, enabled: Boolean) = MachineComputer(enabled = enabled)
        }
        val model = MachineHealthViewModel(api)
        model.computerFromList("mac", MachineComputer(enabled = true, installed = false))

        val readJob = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { model.refreshComputer("mac") }
        model.setComputer("mac", false)
        assertEquals(false, model.state.value.computer?.enabled)

        slowRead.complete(MachineComputer(enabled = true, installed = false, job = MachineJob("install", "running", step = "old")))
        readJob.join()
        assertEquals("newer toggle must win over older in-flight read", false, model.state.value.computer?.enabled)
    }

    @Test fun computerWatchPollsEveryTwoSecondsAndReadsImmediatelyOnResume() = runTest {
        val running = MachineComputer(enabled = true, installed = false, job = MachineJob("install", "running", step = "download"))
        var reads = 0
        var answer = running
        val api = object : StubApi() {
            override suspend fun computer(machineId: String): MachineComputer {
                reads++
                return answer
            }
        }
        val model = MachineHealthViewModel(api)
        model.computerFromList("mac", running)

        val first = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
            model.watchComputer("mac") { model.watchesComputer(online = true) }
        }
        assertEquals(0, reads)
        testScheduler.advanceTimeBy(COMPUTER_POLL_MILLIS + 1)
        assertEquals(1, reads)
        first.cancel()

        answer = running.copy(installed = true, ready = true, job = MachineJob("install", "done"))
        val resumed = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
            model.watchComputer("mac", readFirst = true) { model.watchesComputer(online = true) }
        }
        assertEquals(2, reads)
        assertTrue(model.state.value.computer?.ready == true)
        assertFalse(model.watchesComputer(online = true))
        assertTrue(resumed.isCompleted)
    }

    @Test fun allowedAppsLoadRevokeAndHandleUnverifiedAndErrors() = runTest {
        val calc = ComputerApp("com.apple.calculator", "Calculator", "2026-12-14T01:02:00Z")
        val screen = ComputerApp("screen", "Whole screen")
        var currentApps = listOf(calc, screen)
        var verified = true
        var failRevoke: Throwable? = null
        val api = object : StubApi() {
            override suspend fun computerApps(machineId: String, expectedManager: String?) =
                ComputerAppsAnswer(apps = currentApps, manager = expectedManager, ownerVerified = verified)

            override suspend fun revokeComputerApp(machineId: String, bundleId: String, expectedManager: String?): ComputerAppsAnswer {
                failRevoke?.let { throw it }
                currentApps = currentApps.filterNot { it.bundleId == bundleId }
                return ComputerAppsAnswer(apps = currentApps, manager = expectedManager, ownerVerified = verified)
            }
        }
        val model = MachineHealthViewModel(api)
        model.computerFromList("mac", MachineComputer(enabled = true, ready = true))
        model.loadComputerApps("mac", "assistant", reset = true)
        assertEquals(listOf(calc, screen), model.state.value.computerApps)
        assertTrue(model.state.value.computerAppsVerified)
        assertNull(model.state.value.computerAppsLoadError)

        // Failed revoke records inline error without dismissing.
        failRevoke = HubFailure(HubError.Server, "owner changed", 409, "machine_owner_changed")
        var dismissed = false
        model.revokeComputerApp("mac", calc, "assistant") { dismissed = true }
        assertFalse(dismissed)
        assertEquals(ComputerAppsFailure.OwnerChanged, model.state.value.computerAppsRevokeError)

        // Successful revoke removes the app, sets revoked notice, and calls onSuccess.
        failRevoke = null
        model.revokeComputerApp("mac", calc, "assistant") { dismissed = true }
        assertTrue(dismissed)
        assertEquals(listOf(screen), model.state.value.computerApps)
        assertTrue(model.state.value.computerAppsRevokedNotice)
        assertNull(model.state.value.computerAppsRevokeError)

        // Unverified hub allows viewing but marks RevokeUnsupported.
        verified = false
        model.loadComputerApps("mac", "assistant", reset = true)
        assertFalse(model.state.value.computerAppsVerified)
        assertEquals(ComputerAppsFailure.RevokeUnsupported, model.state.value.computerAppsLoadError)
        assertEquals(listOf(screen), model.state.value.computerApps)
    }

    @Test fun computerSwitchAndJobErrorsEmitHealthNotices() = runTest {
        val api = object : StubApi() {
            override suspend fun setComputer(machineId: String, enabled: Boolean): MachineComputer =
                throw HubFailure(HubError.Server, "extension off", 404)

            override suspend fun computerJob(machineId: String, action: String): MachineComputer =
                throw HubFailure(HubError.Server, "machine is offline", 409)
        }
        val model = MachineHealthViewModel(api)
        model.computerFromList("mac", MachineComputer(enabled = false))
        val notices = mutableListOf<HealthNotice>()
        val collector = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) { model.notices.collect(notices::add) }

        model.setComputer("mac", true)
        model.computerJob("mac", "install")
        assertEquals(2, notices.size)
        assertTrue(notices[0] is HealthNotice.ComputerSwitchFailed)
        assertTrue(notices[1] is HealthNotice.ComputerJobFailed)
        collector.cancel()
    }
}
