package persona.feature.machines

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
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonElement
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.MachineMetrics
import persona.core.contracts.MachineSystem
import persona.core.contracts.MetricRange
import persona.core.contracts.MetricsDashboard
import persona.core.contracts.MetricsHistory
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.contracts.api.MachinePersonaSessionFilterScope
import persona.core.contracts.api.MachinePersonaSessionFilterSource
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

/**
 * Visual acceptance screenshots for the computer detail Work Persona-only filter chip (#26762) across all three
 * Android styles (Glass, Brief, Board), light and dark themes, at 360dp-390dp phone width in English, Simplified
 * Chinese, and Japanese. PNGs go to `build/persona-filter-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MachinePersonaFilterShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/persona-filter-shots").also { it.mkdirs() }

    private val now = 1_793_600_000L
    private val lab = Machine(
        id = "lab",
        name = "Studio Mac",
        kind = "ssh",
        sshHost = "studio.example.com",
        online = true,
        hostname = "studio.local",
        system = MachineSystem(os = "darwin", name = "macOS 26", cores = 10, memory = 32L shl 30),
    )
    private val api = object : MachineMetricsApi {
        override suspend fun dashboard() = MetricsDashboard(emptyList(), step = 60)
        override suspend fun history(machineId: String, range: MetricRange) =
            MetricsHistory(MachineMetrics(machineId, true, lab.system), range.wire, range.step)
    }
    private val repository = object : SessionsRepository {
        override val machines = MutableStateFlow(listOf(lab))
        override val sessions = MutableStateFlow(
            listOf(
                Session("lab", "s1", title = "Fix sign-in redirect", cwd = "/Users/dev/persona", status = "working"),
                Session("lab", "s2", title = "Update release checklist", cwd = "/Users/dev/docs", status = "blocked"),
            ),
        )
        override suspend fun refresh() = Unit
    }
    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun fakeManagement(hiddenCount: Int?): MachineManagement = object : MachineManagement {
        override suspend fun launchers(machineId: String): List<AgentLauncher> = emptyList()
        override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) = LauncherQuotaAnswer()
        override suspend fun reconnect(machineId: String) = Unit
        override suspend fun deploy(machineId: String) = Unit
        override suspend fun herdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun startHerdr(machineId: String) = HerdrState(false, false, false)
        override suspend fun setEngine(machineId: String, engine: String) = Machine(machineId, engine = engine)
        override suspend fun claudeSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun codexSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun personaSessionFilter(machineId: String, manager: String?) = MachinePersonaSessionFilter(
            on = true,
            scope = MachinePersonaSessionFilterScope.Machine,
            source = MachinePersonaSessionFilterSource.Machine,
            hiddenCount = hiddenCount,
            totalCount = hiddenCount?.let { it + 2 },
        )
    }

    @Config(sdk = [35], qualifiers = "en-w390dp-h1200dp-xhdpi")
    @Test fun englishAllStylesLightAndDark() = capture(
        language = "en",
        widthDp = 390,
        expectedLabel = "Persona sessions only",
        expectedHidden = "3 hidden",
        styles = AppStyle.entries,
        themes = listOf(false, true),
        hiddenCount = 3,
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    @Test fun chineseAllStylesLightAndDark360dp() = capture(
        language = "zh",
        widthDp = 360,
        expectedLabel = "仅显示 Persona 会话",
        expectedHidden = "3 个已隐藏",
        styles = AppStyle.entries,
        themes = listOf(false, true),
        hiddenCount = 3,
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1200dp-xhdpi")
    @Test fun japaneseNarrow360dp() = capture(
        language = "ja",
        widthDp = 360,
        expectedLabel = "Persona セッションのみ",
        expectedHidden = "3件非表示",
        styles = listOf(AppStyle.Glass),
        themes = listOf(false, true),
        hiddenCount = 3,
    )

    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    @Test fun legacyNoHiddenCount360dp() = capture(
        language = "en-nocount",
        widthDp = 360,
        expectedLabel = "Persona sessions only",
        expectedHidden = null,
        styles = listOf(AppStyle.Glass),
        themes = listOf(false),
        hiddenCount = null,
    )

    private fun capture(
        language: String,
        widthDp: Int,
        expectedLabel: String,
        expectedHidden: String?,
        styles: List<AppStyle>,
        themes: List<Boolean>,
        hiddenCount: Int?,
    ) {
        val page = MachinesViewModel(api, repository, "lab") { now }
        runBlocking { page.load(MetricRange.Hour) }
        val actions = MachineActionsViewModel(fakeManagement(hiddenCount), repository)
        var style by mutableStateOf(styles.first())
        var dark by mutableStateOf(themes.first())
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(widthDp.dp)
                        .height(1200.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    MachinesScreen("lab", page, navigator, actions)
                }
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag(PERSONA_FILTER_CHIP_TAG).fetchSemanticsNodes().isNotEmpty()
        }
        for (s in styles) {
            for (dk in themes) {
                rule.runOnIdle { style = s; dark = dk }
                rule.waitForIdle()
                val shotBounds = rule.onNodeWithTag("shot").getUnclippedBoundsInRoot()
                val chipBounds = rule.onNodeWithTag(PERSONA_FILTER_CHIP_TAG).assertIsDisplayed().getUnclippedBoundsInRoot()
                assertTrue("chip fits in ${widthDp}dp width ($language/${s.name}/dark=$dk)", chipBounds.right <= shotBounds.right)
                rule.onNodeWithText(expectedLabel).assertIsDisplayed()
                if (expectedHidden != null) rule.onNodeWithText(expectedHidden).assertIsDisplayed()
                val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                val name = "persona-filter-$language-${widthDp}dp-${s.name.lowercase()}-${if (dk) "dark" else "light"}.png"
                File(out(), name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }
    }
}
