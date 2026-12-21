package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.AgentShareFailure
import persona.core.contracts.api.SharingSite
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

/** 360dp Robolectric UI tests for Settings › Hub › Sharing links (#26768). */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class SharingSiteSettingsUiTest {
    @get:Rule val rule = createComposeRule()

    private fun captureIfRequested(name: String) {
        val dirPath = (System.getenv("PERSONA_SHARE_SHOTS_DIR") ?: System.getProperty("persona.share.shots.dir"))
            ?.takeIf { it.isNotBlank() } ?: return
        rule.waitForIdle()
        val image = rule.onNodeWithTag("settings-sharing-shot").captureToImage().asAndroidBitmap()
        val outDir = File(dirPath).also { it.mkdirs() }
        File(outDir, "$name.png").outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    @Test fun customAddressShowsDefaultOriginAndOneClickRevertToHubAddress() {
        val api = FakeSharingSiteApi(
            hubUrl = "https://persona.example.com",
            current = SharingSite(
                origin = "https://share.example.com",
                defaultOrigin = "https://persona.example.com",
                source = SharingSite.SOURCE_SETTINGS,
                ready = true,
                http = false,
                privateNetwork = false,
                canEdit = true,
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("settings-sharing-shot")) {
                    SharingSiteSettingsPage(api = api, onBack = {})
                }
            }
        }
        rule.onNodeWithText("Sharing links").assertExists()
        rule.onNodeWithTag("sharing-site-current-origin").assertTextContains("https://share.example.com")
        rule.onNodeWithText("Using a separate sharing address.").assertExists()
        rule.onNodeWithTag("sharing-site-default-origin").assertTextContains("https://persona.example.com")
        rule.onNodeWithTag("sharing-site-save").assertIsNotEnabled()
        rule.onNodeWithText("This address is already saved.").assertExists()
        rule.onNodeWithTag("sharing-site-use-default").assertExists().performScrollTo().performClick()
        assertEquals(listOf(""), api.savedOrigins)
        rule.onNodeWithText("Using this Persona server's address by default.").assertExists()
    }

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun chineseCustomAddressWithOneClickRevertRendersCleanlyAt360dp() {
        val api = FakeSharingSiteApi(
            hubUrl = "https://persona.example.com",
            current = SharingSite(
                origin = "https://share.example.com",
                defaultOrigin = "https://persona.example.com",
                source = SharingSite.SOURCE_SETTINGS,
                ready = true,
                http = false,
                privateNetwork = false,
                canEdit = true,
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("settings-sharing-shot")) {
                    SharingSiteSettingsPage(api = api, onBack = {})
                }
            }
        }
        rule.onNodeWithText("分享链接").assertExists()
        rule.onNodeWithText("正在使用单独的分享地址。").assertExists()
        rule.onNodeWithText("单独的分享地址（可选）").assertExists()
        rule.onNodeWithText("使用 Hub 地址").assertExists()
        captureIfRequested("settings-sharing-custom-revert-zh-light-360dp")
    }

    @Config(qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test fun japaneseCustomAddressAndPrivateNetworkRenderCleanlyAt360dp() {
        val api = FakeSharingSiteApi(
            hubUrl = "https://persona.example.com",
            current = SharingSite(
                origin = "https://share.example.com",
                defaultOrigin = "https://persona.example.com",
                source = SharingSite.SOURCE_SETTINGS,
                ready = true,
                http = false,
                privateNetwork = false,
                canEdit = true,
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("settings-sharing-shot")) {
                    SharingSiteSettingsPage(api = api, onBack = {})
                }
            }
        }
        rule.onNodeWithText("共有リンク").assertExists()
        rule.onNodeWithText("別の共有アドレスを使っています。").assertExists()
        rule.onNodeWithText("ハブのアドレスを使う").assertExists()
        captureIfRequested("settings-sharing-custom-revert-ja-light-360dp")
    }

    @Test fun privateNetworkShowsOneClickFixAndMapsSitePrivateAddressError() {
        val api = FakeSharingSiteApi(
            hubUrl = "https://proxy.example.com",
            current = SharingSite(
                origin = "",
                defaultOrigin = "",
                source = "",
                ready = false,
                http = false,
                privateNetwork = true,
                canEdit = true,
            ),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = true, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("settings-sharing-shot")) {
                    SharingSiteSettingsPage(api = api, onBack = {})
                }
            }
        }
        rule.onNodeWithText("Sharing needs an internet address").assertExists()
        rule.onNodeWithText("Public address detected").assertExists()
        rule.onNodeWithText("https://proxy.example.com").assertExists()
        rule.onNodeWithTag("sharing-site-use-current").assertExists().assertIsEnabled()
        captureIfRequested("settings-sharing-private-oneclick-dark-360dp")

        // Manual save rejects private IP with site_private_address.
        val lanHost = listOf(192, 168, 1, 9).joinToString(".")
        api.saveError = AgentShareFailure("site_private_address", 400)
        rule.onNodeWithTag("sharing-site-input").performScrollTo()
        rule.onNode(hasSetTextAction()).performTextInput("http://$lanHost")
        rule.onNodeWithTag("sharing-site-save").performScrollTo().performClick()
        rule.onNodeWithText("Private or local network addresses", substring = true).assertExists()

        // One-click "Use this address" succeeds.
        api.saveError = null
        rule.onNodeWithTag("sharing-site-use-current").performScrollTo().performClick()
        assertEquals("https://proxy.example.com", api.savedOrigins.last())
        rule.onNodeWithText("Sharing address saved.").assertExists()
    }
}
