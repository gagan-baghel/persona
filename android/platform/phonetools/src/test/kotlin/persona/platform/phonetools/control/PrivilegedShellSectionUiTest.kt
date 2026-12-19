package persona.platform.phonetools.control

import android.content.Context
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.platform.phonetools.PhoneToolSettings
import persona.platform.phonetools.control.shell.PrivilegedShellBackend
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellIdentity
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import persona.platform.phonetools.control.shell.PrivilegedShellUiState
import java.io.File

/**
 * Verifies the collapsed-by-default background display section inside [PhoneControlSection]:
 * - Collapsed by default so everyday users are not cluttered with pairing controls.
 * - Expands to expose the opt-in `privilegedShellEnabled` switch, pairing code entry, and status tag
 *   in English, Simplified Chinese, and Japanese.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PrivilegedShellSectionUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    private class FakeController(
        initialState: PrivilegedShellUiState = PrivilegedShellUiState(
            active = true,
            status = PrivilegedShellStatus.NotConfigured,
            discoveredPairingPort = 37123,
        ),
    ) : PrivilegedShellController {
        private val _state = MutableStateFlow(initialState)
        override val state: StateFlow<PrivilegedShellUiState> = _state.asStateFlow()
        override val isActive: Boolean get() = _state.value.active
        override val isReady: Boolean get() = _state.value.isReady
        override val isWirelessPaired: Boolean get() = _state.value.wirelessPaired
        override val isLoopbackTcpAuthorized: Boolean = false
        val pairedAttempts = mutableListOf<Pair<String, Int?>>()
        var startDiscoveryCalls = 0
        var stopDiscoveryCalls = 0
        var connectNowCalls = 0
        var unpairCalls = 0

        override fun setActive(active: Boolean) = Unit
        override fun refreshStatus() = Unit
        override fun startPairingDiscovery() {
            startDiscoveryCalls++
        }
        override fun stopDiscovery() {
            stopDiscoveryCalls++
        }
        override suspend fun pairWithCode(rawCode: String, manualPort: Int?): Boolean {
            pairedAttempts += rawCode to manualPort
            _state.value = PrivilegedShellUiState(
                active = true,
                status = PrivilegedShellStatus.Running,
                backend = PrivilegedShellBackend.BuiltinWirelessAdb.wireName,
                wirelessPaired = true,
            )
            return true
        }
        override suspend fun connectNow(portOverride: Int?) {
            connectNowCalls++
            _state.value = _state.value.copy(
                active = true,
                status = PrivilegedShellStatus.Running,
                backend = PrivilegedShellBackend.BuiltinWirelessAdb.wireName,
                wirelessPaired = true,
            )
        }
        override suspend fun unpair() {
            unpairCalls++
            _state.value = PrivilegedShellUiState(
                active = true,
                status = PrivilegedShellStatus.NotConfigured,
                discoveredPairingPort = 37123,
            )
        }
        override suspend fun probeIdentity(): PrivilegedShellIdentity? = null
        override fun requestShizukuOrOpen(context: Context): Boolean = true
        override fun openWirelessDebuggingSettings(context: Context): Boolean = true
    }

    @After
    fun tearDown() = scope.cancel()

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test
    fun englishCollapsedByDefaultExpandsAndPairs() = verifyLocale(
        locale = "en",
        sectionTitle = "Background display",
        switchTitle = "Run tasks on a background display",
        pairAction = "Pair",
        reconnectAction = "Reconnect",
        unpairAction = "Unpair",
        readyStatus = "Ready",
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1400dp-xhdpi")
    @Test
    fun chineseCollapsedByDefaultExpandsAndPairs() = verifyLocale(
        locale = "zh",
        sectionTitle = "后台画面运行",
        switchTitle = "在后台独立画面中执行任务",
        pairAction = "配对",
        reconnectAction = "重新连接",
        unpairAction = "取消配对",
        readyStatus = "已就绪",
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1400dp-xhdpi")
    @Test
    fun japaneseCollapsedByDefaultExpandsAndPairs() = verifyLocale(
        locale = "ja",
        sectionTitle = "バックグラウンド画面",
        switchTitle = "バックグラウンド画面でタスクを実行",
        pairAction = "ペア設定",
        reconnectAction = "再接続",
        unpairAction = "ペア解除",
        readyStatus = "準備完了",
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1400dp-xhdpi")
    @Test
    fun pairedDisconnectedShowsReconnectRestartsDiscoveryAfterUnpairAndWrapsOn360dp() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val settings = PhoneToolSettings(context, HubScope("bg-section-reconnect-ja", "one"), scope)
        val controller = FakeController(
            initialState = PrivilegedShellUiState(
                active = true,
                status = PrivilegedShellStatus.WirelessDebuggingOff,
                wirelessPaired = true,
                shizukuInstalled = true,
                discoveredPairingPort = 37123,
            ),
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).wrapContentHeight().background(PersonaTheme.palette.background)) {
                    PrivilegedShellSection(settings = settings, controller = controller, onError = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("phonetools-bg-display-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("バックグラウンド画面でタスクを実行").performClick()
        rule.waitUntil(5_000) { settings.privilegedShellEnabled.value }
        rule.waitForIdle()

        // Paired but disconnected: Reconnect, Pair, Wireless debugging, Unpair, and Shizuku all render cleanly without overflow.
        assertTrue("discovery starts when enabled and not ready", controller.startDiscoveryCalls >= 1)
        rule.onNodeWithText("再接続").assertExists()
        rule.onNodeWithText("ペア設定").assertExists()
        rule.onNodeWithText("ワイヤレスデバッグ").assertExists()
        rule.onNodeWithText("ペア解除").assertExists()
        rule.onNodeWithText("Shizuku を使う").assertExists()
        capture("bg-display-ja-360dp-disconnected-light")
        dark = true
        rule.waitForIdle()
        capture("bg-display-ja-360dp-disconnected-dark")
        dark = false
        rule.waitForIdle()

        val stopsBeforeReconnect = controller.stopDiscoveryCalls
        rule.onNodeWithText("再接続").performClick()
        rule.waitUntil(5_000) { controller.connectNowCalls == 1 }
        rule.waitForIdle()
        rule.onNodeWithText("準備完了").assertExists()
        assertTrue(
            "DisposableEffect must stop NSD discovery once ready",
            controller.stopDiscoveryCalls > stopsBeforeReconnect,
        )

        val startsBeforeUnpair = controller.startDiscoveryCalls
        rule.onNodeWithText("ペア解除").performClick()
        rule.waitUntil(5_000) { controller.unpairCalls == 1 }
        rule.waitForIdle()
        assertTrue(
            "DisposableEffect must restart NSD discovery after Unpair returns to not-ready",
            controller.startDiscoveryCalls > startsBeforeUnpair,
        )
    }

    private fun verifyLocale(
        locale: String,
        sectionTitle: String,
        switchTitle: String,
        pairAction: String,
        reconnectAction: String,
        unpairAction: String,
        readyStatus: String,
    ) {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val settings = PhoneToolSettings(context, HubScope("bg-section-$locale", "one"), scope)
        val controller = FakeController()
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).wrapContentHeight().background(PersonaTheme.palette.background)) {
                    PrivilegedShellSection(settings = settings, controller = controller, onError = {})
                }
            }
        }
        rule.waitForIdle()
        assertFalse("privilegedShellEnabled must default to false", settings.privilegedShellEnabled.value)
        rule.onNodeWithText(sectionTitle).assertExists()
        rule.onNodeWithText(switchTitle).assertDoesNotExist()
        capture("bg-display-$locale-collapsed-light")

        // Expand section and enable background display.
        rule.onNodeWithTag("phonetools-bg-display-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithText(switchTitle).assertExists()

        rule.onNodeWithText(switchTitle).performClick()
        rule.waitUntil(5_000) { settings.privilegedShellEnabled.value }
        rule.waitForIdle()
        assertTrue(settings.privilegedShellEnabled.value)
        capture("bg-display-$locale-expanded-light")
        dark = true
        rule.waitForIdle()
        capture("bg-display-$locale-expanded-dark")
        dark = false
        rule.waitForIdle()

        // Enter 6-digit pairing code and submit.
        val stopsBeforePair = controller.stopDiscoveryCalls
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("phonetools-bg-display-code")))
            .performTextInput("123456")
        rule.onNodeWithText(pairAction).performClick()
        rule.waitUntil(5_000) { controller.pairedAttempts.isNotEmpty() }
        rule.waitForIdle()
        assertEquals(listOf("123456" to null), controller.pairedAttempts)
        rule.onNodeWithText(readyStatus).assertExists()
        rule.onNodeWithText(reconnectAction).assertExists()
        rule.onNodeWithText(unpairAction).assertExists()
        assertTrue("discovery stops once paired and ready", controller.stopDiscoveryCalls > stopsBeforePair)
        capture("bg-display-$locale-ready-light")
    }

    private fun capture(name: String) {
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val dir = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }
        val _ = File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
