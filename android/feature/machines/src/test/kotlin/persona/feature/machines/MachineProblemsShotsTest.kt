package persona.feature.machines

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

/**
 * The node's machine problems (#20496) on Machines and in the limit sheet: a card with too many processes, too many open
 * files and a nearly full disk, and the sheet for each limit, in all three styles light and dark in English, plus Chinese
 * and Japanese. Native JVM Compose captures to `build/i18n-shots/` (or `-Dpersona.shots=<dir>`), not emulator shots.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MachineProblemsShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
    @Test fun english() = shots("en", culprit = "ExampleHelper holds 912 processes that ended but were never cleaned up.",
        refused = "Persona doesn't start new Agents here until this is resolved.", row = "Too many processes · 2,666 of 2,666")

    @Config(sdk = [35], qualifiers = "zh-w400dp-h2400dp-xhdpi")
    @Test fun simplifiedChinese() = shots("zh", culprit = "ExampleHelper 留着 912 个已经结束却没有回收的进程。",
        refused = "这个问题解决之前，Persona 不会在这里启动新的 Agent。", row = "进程太多 · 2,666 / 2,666")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h2400dp-xhdpi")
    @Test fun japanese() = shots("ja", culprit = "ExampleHelper が、終了したまま回収されていないプロセスを 912 個抱えています。",
        refused = "解決するまで、Persona はここで新しい Agent を起動しません。", row = "プロセスが多すぎます · 2,666 / 2,666")

    private val now = 1_793_600_000L
    private val office = Machine("office-mini", name = "Office Mini", kind = "ssh", online = true, hostname = "office-mini.local",
        system = MachineSystem(os = "darwin", distro = "macos", name = "macOS 26", cores = 8, memory = 16L shl 30))
    private val build = Machine("build", name = "Build Box", kind = "ssh", online = true,
        system = MachineSystem(os = "linux", name = "Ubuntu 24.04", cores = 16, memory = 64L shl 30))
    private val problems = listOf(
        MachineProblem(MachineProblemKind.Processes, MachineProblemSeverity.Critical, 2666, 2666, culprit = "ExampleHelper", culpritCount = 912),
        MachineProblem(MachineProblemKind.OpenFiles, MachineProblemSeverity.Warning, 9310, 10240),
        MachineProblem(MachineProblemKind.Disk, MachineProblemSeverity.Warning, 459L shl 30, 460L shl 30, mount = "/System/Volumes/Data", holds = listOf("persona", "home", "temp")),
    )
    private val officeSample = MetricSample(now - 5, cpu = 9.0, load = 1.2, memUsed = 5L shl 30, memTotal = 16L shl 30, netRx = 2048.0,
        netTx = 512.0, diskUsed = 152L shl 30, diskTotal = 460L shl 30, problems = problems)
    private val buildSample = MetricSample(now - 5, cpu = 22.0, load = 3.0, memUsed = 20L shl 30, memTotal = 64L shl 30, netRx = 4096.0,
        netTx = 1024.0, diskUsed = 300L shl 30, diskTotal = 1000L shl 30)
    private val points = (0 until 360).map { i -> MetricPoint(now - 3600 + i * 10, cpu = 9.0 + i % 7, mem = (5L shl 30).toDouble(), rx = 2048.0, tx = 512.0) }
    private val metrics = listOf(MachineMetrics("office-mini", true, office.system, officeSample, points),
        MachineMetrics("build", true, build.system, buildSample, points))

    private val api = object : MachineMetricsApi {
        override suspend fun dashboard() = MetricsDashboard(metrics, step = 10)
        override suspend fun history(machineId: String, range: MetricRange) = MetricsHistory(metrics.first { it.machineId == machineId }, range.wire, range.step)
    }
    private val repository = object : SessionsRepository {
        override val machines = MutableStateFlow(listOf(build, office))
        override val sessions = MutableStateFlow(emptyList<Session>())
        override suspend fun refresh() = Unit
    }
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun save(tag: String, name: String) {
        val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        File(out(), name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun shots(language: String, culprit: String, refused: String, row: String) {
        val list = MachinesViewModel(api, repository, null) { now }
        runBlocking { list.load(MetricRange.Hour) }
        val alerts = alerts(officeSample, 8)
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var sheet by mutableStateOf<MetricAlert?>(null)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val open = sheet
                if (open == null) {
                    Box(Modifier.testTag("shot").width(400.dp).height(1100.dp).background(PersonaTheme.palette.background)) {
                        MachinesScreen(null, list, navigator)
                    }
                } else {
                    // The sheet's own surface and title, as JSheet draws them, without the window it opens in.
                    Column(Modifier.testTag("shot").width(400.dp).background(PersonaTheme.palette.surfaceOpaque).padding(Tokens.Space.l)) {
                        Text("Office Mini", style = PersonaTheme.type.title, color = PersonaTheme.palette.ink)
                        MachineLimitBody(open)
                    }
                }
            }
        }
        val styles = if (language == "en") AppStyle.entries else listOf(AppStyle.Glass)
        for (s in styles) for (dk in listOf(false, true)) {
            if (language != "en" && dk) continue
            val look = "${s.name.lowercase()}-${if (dk) "dark" else "light"}"
            rule.runOnIdle { style = s; dark = dk; sheet = null }
            rule.waitForIdle()
            // Office Mini comes first: its processes are critical. Its two limits are buttons; its disk keeps its words.
            rule.onNodeWithText(row).assertExists()
            rule.onAllNodesWithTag("machine-limit-row").assertCountEquals(2)
            save("shot", "machine-problems-list-$language-$look.png")
            for (kind in listOf(MetricAlertKind.Processes, MetricAlertKind.OpenFiles)) {
                rule.runOnIdle { sheet = alerts.first { it.kind == kind } }
                rule.waitForIdle()
                if (kind == MetricAlertKind.Processes) {
                    rule.onNodeWithText(culprit).assertExists()
                    rule.onNodeWithText(refused).assertExists()
                } else {
                    rule.onNodeWithTag("machine-limit-culprit").assertDoesNotExist()
                    rule.onNodeWithTag("machine-limit-refused").assertDoesNotExist()
                }
                save("shot", "machine-problems-sheet-${if (kind == MetricAlertKind.Processes) "processes" else "open-files"}-$language-$look.png")
            }
        }
        // A tap on the row opens the real sheet.
        rule.runOnIdle { style = AppStyle.Glass; dark = false; sheet = null }
        rule.waitForIdle()
        rule.onAllNodesWithTag("machine-limit-row").onFirst().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("machine-limit-sheet").assertExists()
        rule.onNodeWithText(culprit).assertExists()
    }
}
