package persona.feature.settings

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.ConnectionDiagnostics
import persona.core.contracts.api.ConnectionDiagnosticsSource
import persona.core.contracts.api.ConnectionEndpoints
import persona.core.contracts.api.ConnectionEndpointsState
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.EndpointCheck
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubGroupInfo
import persona.core.contracts.api.HubMemberInfo
import persona.core.contracts.api.PairingService
import persona.core.designsystem.AppStyle
import persona.core.designsystem.ConnectionTitle
import persona.core.designsystem.JLinkPill
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

/**
 * Verifies incompatible stopped connection states (`AppTooOld` / `HubTooOld`) across top-bar titles / link pills,
 * hub switcher rows, and connection diagnostics in light and dark modes without pulsing `Status.Working` or showing
 * "连接中" / "正在选路…".
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h1200dp-xhdpi")
class IncompatibleConnectionShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/incompat-shots").also { it.mkdirs() }

    private fun capture(name: String) {
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val background = bitmap.getPixel(1, 1)
        var drawn = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) {
            if (bitmap.getPixel(x, y) != background) drawn++
        }
        assertTrue("$name drew nothing", drawn > 100)
        File(out(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test
    fun hubGroupStatusMapsIncompatibleStatesToNeedsYouInsteadOfWorking() {
        assertEquals(Status.NeedsYou, hubGroupStatus(ConnectionState.AppTooOld))
        assertEquals(Status.NeedsYou, hubGroupStatus(ConnectionState.HubTooOld))
        assertEquals(Status.Working, hubGroupStatus(ConnectionState.Connecting))
        assertEquals(Status.Unread, hubGroupStatus(ConnectionState.Online))
    }

    @Test
    fun rendersTopBarLinkPillAndHubSwitcherForIncompatibleStatesLightAndDark() {
        val groups = listOf(
            HubGroupInfo(
                id = "home",
                name = "Home Hub",
                namespace = null,
                selected = true,
                state = ConnectionState.AppTooOld,
                hubs = listOf(HubMemberInfo("hub-home", "Home Hub", paired = true, connected = false)),
            ),
            HubGroupInfo(
                id = "office",
                name = "Office Hub",
                namespace = "office",
                selected = false,
                state = ConnectionState.HubTooOld,
                hubs = listOf(HubMemberInfo("hub-office", "Office Hub", paired = true, connected = false)),
            ),
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Column(
                    modifier = Modifier
                        .testTag("shot")
                        .width(400.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    ConnectionTitle(title = "需要更新 App", busy = false)
                    JLinkPill(ConnectionState.AppTooOld)
                    JLinkPill(ConnectionState.HubTooOld)
                    MultiHubOnlySwitcher(groups = groups, onPickHub = {})
                    HubSwitcherSection(groups = groups, onPickHub = {}, showAssistantsHeading = false)
                }
            }
        }
        for (isDark in listOf(false, true)) {
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()
            rule.onAllNodes(androidx.compose.ui.test.hasText("需要更新 App"))[0].assertIsDisplayed()
            rule.onNodeWithText("需要更新服务器").assertIsDisplayed()
            rule.onAllNodes(androidx.compose.ui.test.hasText("Home Hub"))[0].assertIsDisplayed()
            rule.onNodeWithText("Office Hub").assertIsDisplayed()
            rule.onNodeWithText("连接中…").assertDoesNotExist()
            rule.onNodeWithText("正在连接…").assertDoesNotExist()
            capture("incompat-header-switcher-${if (isDark) "dark" else "light"}")
        }
    }

    @Test
    fun rendersDiagnosticsIncompatibleAppTooOldAndHubTooOldLightAndDark() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val connState = MutableStateFlow(ConnectionState.AppTooOld)
        val diagFlow = MutableStateFlow(ConnectionDiagnostics(lastDisconnectReason = "app_too_old"))
        val endpointsApi = object : ConnectionEndpoints {
            override val state = MutableStateFlow(ConnectionEndpointsState(activeUrl = null, entries = emptyList()))
            override fun check(address: String, replacing: String?) = EndpointCheck.Valid(address, "name")
            override suspend fun add(address: String): String = address
            override suspend fun replace(url: String, address: String): String = address
            override suspend fun remove(url: String) = Unit
            override suspend fun setEnabled(url: String, enabled: Boolean) = Unit
            override suspend fun reorder(urls: List<String>) = Unit
            override suspend fun resetOrder() = Unit
            override suspend fun test(url: String) = error("unused in test")
        }
        val demo = demoSettingsServices(context.resources)
        val services = demo.copy(
            connection = object : HubConnection by demo.connection {
                override val state = connState
            },
            pairing = object : PairingService by demo.pairing {
                override val isPaired = MutableStateFlow(true)
            },
            liveDiagnostics = object : ConnectionDiagnosticsSource {
                override val diagnostics = diagFlow
                override suspend fun readDiagnostics() = diagFlow.value
            },
            diagnostics = null,
            endpoints = endpointsApi,
            hubAddress = "https://hub.example.com",
            demo = false,
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(400.dp)
                        .height(920.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    DiagnosticsScreen(services)
                }
            }
        }

        for (targetState in listOf(ConnectionState.AppTooOld, ConnectionState.HubTooOld)) {
            val expectedLabel = if (targetState == ConnectionState.AppTooOld) "需要更新 App" else "需要更新服务器"
            val reason = if (targetState == ConnectionState.AppTooOld) "app_too_old" else "hub_too_old"
            val tag = if (targetState == ConnectionState.AppTooOld) "app-too-old" else "hub-too-old"
            for (isDark in listOf(false, true)) {
                rule.runOnIdle {
                    connState.value = targetState
                    diagFlow.value = ConnectionDiagnostics(lastDisconnectReason = reason)
                    dark = isDark
                }
                rule.waitForIdle()
                val matches = rule.onAllNodes(androidx.compose.ui.test.hasText(expectedLabel))
                matches[0].assertIsDisplayed()
                matches[1].assertIsDisplayed()
                rule.onNodeWithText("正在选路…").assertDoesNotExist()
                rule.onNodeWithText("连接中…").assertDoesNotExist()
                capture("incompat-diagnostics-$tag-${if (isDark) "dark" else "light"}")
            }
        }
    }
}
