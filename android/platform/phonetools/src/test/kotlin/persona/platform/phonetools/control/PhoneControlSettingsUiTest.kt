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
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.After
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
import java.io.File

/**
 * Settings › This phone › Remote control: off by default, the switch turns it on, the accessibility and notification
 * access rows and the two safety switches appear, and turning verification codes off hides notification access, in each
 * language (docs/protocol/i18n.md), light and dark. PNGs go to `build/i18n-shots/` (or
 * `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PhoneControlSettingsUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    @After fun stop() = scope.cancel()

    @Config(sdk = [35], qualifiers = "en-w400dp-h1400dp-xhdpi")
    @Test fun english() = run(
        "en", "Remote screen control", "Off", "Accessibility needed", "Stop at payments and transfers",
        "Verification codes from notifications", "Notification access",
    )

    @Config(sdk = [35], qualifiers = "zh-w400dp-h1400dp-xhdpi")
    @Test fun simplifiedChinese() = run("zh", "远程屏幕操控", "已关闭", "需要开启无障碍", "遇到付款和转账时停下", "从通知读取验证码", "通知使用权")

    @Config(sdk = [35], qualifiers = "ja-w400dp-h1400dp-xhdpi")
    @Test fun japanese() = run(
        "ja", "リモート画面操作", "オフ", "ユーザー補助が必要", "支払いと送金の前で止める", "通知から認証コードを読み取る", "通知へのアクセス",
    )

    private fun run(
        language: String,
        title: String,
        off: String,
        needsA11y: String,
        paymentTitle: String,
        otpTitle: String,
        notificationAccess: String,
    ) {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val settings = PhoneToolSettings(context, HubScope("control-ui-$language", "one"), scope)
        val snapshot = {
            DeviceControlSnapshot(
                masterEnabled = settings.remoteControlEnabled.value,
                interactive = true,
                keyguardShowing = false,
                deviceLocked = false,
                secure = true,
                helperAvailable = false,
                userUnlocked = true,
                permissions = PhoneControlPermissions(accessibility = false, batteryOptimizationIgnored = false),
                safetyPolicy = SafetyGateConfig(blockRealPayment = settings.blockRealPayment.value),
            )
        }
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(400.dp).wrapContentHeight().background(PersonaTheme.palette.background)) {
                    PhoneControlSection(settings, snapshot, revision = 0, onError = {})
                }
            }
        }
        rule.waitForIdle()
        assertFalse("off by default", settings.remoteControlEnabled.value)
        rule.onNodeWithText(off).assertExists()
        rule.onNodeWithText(paymentTitle).assertDoesNotExist()
        rule.onNodeWithText(otpTitle).assertDoesNotExist()
        capture("phone-control-$language-off-light")

        rule.onNodeWithText(title).performClick()
        rule.waitUntil(5_000) { settings.remoteControlEnabled.value }
        rule.waitForIdle()
        assertTrue(settings.remoteControlEnabled.value)
        rule.onNodeWithText(needsA11y).assertExists()
        rule.onNodeWithText(paymentTitle).assertExists()
        rule.onNodeWithText(otpTitle).assertExists()
        rule.onNodeWithText(notificationAccess).assertExists()
        assertTrue("verification codes on by default", settings.allowNotificationOtpAutoLogin.value)
        for (isDark in listOf(false, true)) {
            dark = isDark
            rule.waitForIdle()
            capture("phone-control-$language-on-${if (isDark) "dark" else "light"}")
        }

        rule.onNodeWithText(paymentTitle).performClick()
        rule.waitUntil(5_000) { !settings.blockRealPayment.value }

        // Verification codes off: no notification access row, and nothing is read.
        rule.onNodeWithText(otpTitle).performClick()
        rule.waitUntil(5_000) { !settings.allowNotificationOtpAutoLogin.value }
        rule.waitForIdle()
        rule.onNodeWithText(notificationAccess).assertDoesNotExist()
        dark = false
        rule.waitForIdle()
        capture("phone-control-$language-codes-off-light")
    }

    private fun capture(name: String) {
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val dir = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }
        val _ = File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
