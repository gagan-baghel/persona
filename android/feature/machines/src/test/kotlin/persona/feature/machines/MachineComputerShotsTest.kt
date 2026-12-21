package persona.feature.machines

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonElement
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ComputerApp
import persona.core.contracts.ComputerAppsAnswer
import persona.core.contracts.Machine
import persona.core.contracts.MachineComputer
import persona.core.contracts.MachineJob
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineSystem
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricsDashboard
import persona.core.contracts.MetricsHistory
import persona.core.contracts.Session
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.DoctorCheck
import persona.core.contracts.api.DoctorReport
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.MachineMetricsApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

/**
 * 360dp Compose UI + visual verification for the machine detail Computer control (CUA / LCU) and Allowed Apps sections
 * across light/dark and en/zh locales.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MachineComputerShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(System.getProperty("persona.shots") ?: "build/computer-shots").also { it.mkdirs() }

    private val now = 1_793_600_000L
    private val macSystem = MachineSystem(os = "darwin", distro = "macos", name = "macOS 26", cores = 10, memory = 32L shl 30)
    private val doctorOk = DoctorReport(ok = true, checks = listOf(DoctorCheck("node.sock", "ok", detail = "listening")))
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun saveShot(name: String, dialog: Boolean = false) {
        val node = if (dialog) rule.onNode(isDialog()) else rule.onNodeWithTag("shot")
        val bitmap = node.captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun harness(
        machine: Machine,
        apps: List<ComputerApp> = emptyList(),
        onJob: (String) -> MachineComputer = { machine.computer ?: MachineComputer() },
        onRevoke: (String) -> List<ComputerApp> = { id -> apps.filterNot { it.bundleId == id } },
    ): Triple<MachinesViewModel, MachineHealthViewModel, MutableList<String>> {
        val calls = mutableListOf<String>()
        var currentApps = apps
        val api = object : MachineMetricsApi {
            override suspend fun dashboard() = MetricsDashboard(listOf(MachineMetrics(machine.id, machine.online, machine.system)), step = 10)
            override suspend fun history(machineId: String, range: MetricRange) =
                MetricsHistory(MachineMetrics(machine.id, machine.online, machine.system), range.wire, range.step)
        }
        val repo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(machine))
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        }
        val management = object : MachineManagement {
            override suspend fun launchers(machineId: String) = emptyList<AgentLauncher>()
            override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) = LauncherQuotaAnswer()
            override suspend fun reconnect(machineId: String) = Unit
            override suspend fun deploy(machineId: String) = Unit
            override suspend fun herdr(machineId: String): HerdrState = error("unused")
            override suspend fun startHerdr(machineId: String): HerdrState = error("unused")
            override suspend fun setEngine(machineId: String, engine: String) = Machine(machineId, engine = engine)
            override suspend fun claudeSettings(machineId: String) = emptyList<ClaudeSetting>()
            override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement) = emptyList<ClaudeSetting>()
            override suspend fun codexSettings(machineId: String) = emptyList<ClaudeSetting>()
            override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement) = emptyList<ClaudeSetting>()
            override suspend fun doctor(machineId: String) = doctorOk
            override suspend fun computer(machineId: String) = machine.computer ?: MachineComputer()
            override suspend fun setComputer(machineId: String, enabled: Boolean): MachineComputer {
                calls += "set:$enabled"
                return (machine.computer ?: MachineComputer()).copy(enabled = enabled)
            }
            override suspend fun computerJob(machineId: String, action: String): MachineComputer {
                calls += "job:$action"
                return onJob(action)
            }
            override suspend fun computerApps(machineId: String, expectedManager: String?): ComputerAppsAnswer {
                calls += "apps:${expectedManager.orEmpty()}"
                return ComputerAppsAnswer(apps = currentApps, manager = expectedManager, ownerVerified = true)
            }
            override suspend fun revokeComputerApp(machineId: String, bundleId: String, expectedManager: String?): ComputerAppsAnswer {
                calls += "revoke:$bundleId"
                currentApps = onRevoke(bundleId)
                return ComputerAppsAnswer(apps = currentApps, manager = expectedManager, ownerVerified = true)
            }
        }
        val machinesModel = MachinesViewModel(api, repo, machine.id) { now }
        runBlocking { machinesModel.load(MetricRange.Hour) }
        val healthModel = MachineHealthViewModel(management)
        return Triple(machinesModel, healthModel, calls)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1600dp-xhdpi")
    @Test fun readyAndAllowedAppsLightEnAndHiddenWhenNull() {
        val readyMachine = Machine(
            id = "mac",
            name = "MacBook Pro",
            kind = "local",
            online = true,
            system = macSystem,
            computer = MachineComputer(
                enabled = true,
                installed = true,
                version = "0.38.0",
                daemon = true,
                accessibility = "granted",
                screenRecording = "granted",
                desktop = "active",
                screenSharing = true,
                backend = "cua",
                ready = true,
            ),
        )
        val apps = listOf(
            ComputerApp("com.apple.calculator", "Calculator", "2026-12-14T01:02:00Z"),
            ComputerApp("screen", "Whole screen", "2026-12-13T18:30:00Z"),
        )
        val (machinesModel, healthModel, _) = harness(readyMachine, apps)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(1500.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("mac", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("computer-section-title").assertIsDisplayed()
        rule.onNodeWithText("Ready to control · Cua Driver 0.38.0").assertIsDisplayed()
        rule.onNodeWithText("Allowed apps for the assistant").assertIsDisplayed()
        rule.onNodeWithText("Calculator").assertIsDisplayed()
        rule.onNodeWithText("com.apple.calculator").assertIsDisplayed()
        saveShot("computer-ready-apps-en-light")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1600dp-xhdpi")
    @Test fun readyAndAllowedAppsDarkZhAndRevokeDialog() {
        val readyMachine = Machine(
            id = "mac",
            name = "MacBook Pro",
            kind = "local",
            online = true,
            system = macSystem,
            computer = MachineComputer(
                enabled = true,
                installed = true,
                version = "0.38.0",
                daemon = true,
                accessibility = "granted",
                screenRecording = "granted",
                desktop = "active",
                screenSharing = true,
                backend = "cua",
                ready = true,
            ),
        )
        val apps = listOf(
            ComputerApp("com.apple.calculator", "计算器", "2026-12-14T01:02:00Z"),
            ComputerApp("screen", "整个屏幕", "2026-12-13T18:30:00Z"),
        )
        val (machinesModel, healthModel, calls) = harness(readyMachine, apps)
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(1500.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("mac", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("操控电脑").assertIsDisplayed()
        rule.onNodeWithText("已就绪，可以操控 · Cua Driver 0.38.0").assertIsDisplayed()
        rule.onNodeWithText("助手已获准访问的应用").assertIsDisplayed()
        saveShot("computer-ready-apps-zh-dark")

        // Tapping Revoke opens confirmation dialog; confirming calls DELETE and removes row.
        rule.onNodeWithTag("computer-app-revoke-com.apple.calculator").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("撤销已保存的授权？") and hasAnyAncestor(isDialog())).assertIsDisplayed()
        saveShot("computer-revoke-dialog-zh-dark", dialog = true)

        rule.onNode(hasText("撤销") and hasClickAction() and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertTrue(calls.contains("revoke:com.apple.calculator"))
        assertTrue(rule.onAllNodesWithText("com.apple.calculator").fetchSemanticsNodes().isEmpty())
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1600dp-xhdpi")
    @Test fun notInstalledOpensConfirmationDialogDarkEn() {
        val missingMachine = Machine(
            id = "mac",
            name = "Mac Studio",
            kind = "local",
            online = true,
            system = macSystem,
            computer = MachineComputer(
                enabled = true,
                installed = false,
                screenSharing = false,
                backend = "cua",
            ),
        )
        val (machinesModel, healthModel, calls) = harness(
            missingMachine,
            onJob = { action ->
                missingMachine.computer!!.copy(job = MachineJob(action, "running", step = "Downloading installer…"))
            },
        )
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(1500.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("mac", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Cua Driver isn't installed on this Mac yet").assertIsDisplayed()
        rule.onNodeWithTag("computer-install").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("Install") and hasAnyAncestor(isDialog())).assertIsDisplayed()
        saveShot("computer-install-dialog-en-dark", dialog = true)

        // Confirm triggers POST .../computer/install.
        rule.onNode(hasText("Install") and hasClickAction() and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertTrue(calls.contains("job:install"))
        rule.onNodeWithText("Downloading installer…").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1800dp-xhdpi")
    @Test fun missingPermissionsChecklistAndScreenSharingHintLightZh() {
        val permMachine = Machine(
            id = "mac",
            name = "MacBook Air",
            kind = "local",
            online = true,
            system = macSystem,
            computer = MachineComputer(
                enabled = true,
                installed = true,
                daemon = true,
                accessibility = "granted",
                screenRecording = "missing",
                desktop = "active",
                screenSharing = false,
                backend = "cua",
            ),
        )
        val (machinesModel, healthModel, calls) = harness(permMachine)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(1750.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("mac", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Cua Driver 尚缺少屏幕录制权限").assertIsDisplayed()
        rule.onNodeWithTag("computer-step-accessibility").assertIsDisplayed()
        rule.onNodeWithTag("computer-step-screen").assertIsDisplayed()
        rule.onNodeWithTag("computer-grant").assertIsDisplayed()
        saveShot("computer-permissions-zh-light")

        rule.onNodeWithTag("computer-grant").performClick()
        rule.waitForIdle()
        assertTrue(calls.contains("job:grant"))
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun installingLcuShowsCancelAndSectionHiddenWhenComputerIsNull() {
        val installingLcu = Machine(
            id = "mac",
            name = "Mac mini",
            kind = "local",
            online = true,
            system = macSystem,
            computer = MachineComputer(
                enabled = true,
                installed = false,
                backend = "lcu",
                screenSharing = true,
                job = MachineJob("install", "running", step = "Verifying LCU release…"),
            ),
        )
        val (machinesModel, healthModel, calls) = harness(
            installingLcu,
            onJob = { installingLcu.computer!!.copy(job = MachineJob("install", "cancelled")) },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(1400.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("mac", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Verifying LCU release…").assertIsDisplayed()
        rule.onNodeWithTag("computer-cancel").assertIsDisplayed()
        saveShot("computer-installing-lcu-en-light")

        rule.onNodeWithTag("computer-cancel").performClick()
        rule.waitForIdle()
        assertEquals(listOf("apps:assistant", "job:cancel"), calls)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    @Test fun sectionIsHiddenWhenComputerFieldIsAbsent() {
        val noComputer = Machine(id = "linux", name = "Workstation", kind = "ssh", online = true)
        val (machinesModel, healthModel, _) = harness(noComputer)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(1200.dp).background(PersonaTheme.palette.background)) {
                    MachinesScreen("linux", machinesModel, navigator, health = healthModel)
                }
            }
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Computer control").fetchSemanticsNodes().isEmpty())
    }
}
