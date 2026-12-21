package persona.feature.settings

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaBrandLockup
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ScreenshotBannerSettingTest {
    @get:Rule val rule = createComposeRule()

    private val context = ApplicationProvider.getApplicationContext<Context>()

    @Before fun resetPrefs() {
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @Test fun toggleDefaultsOffAndPersistsBothChoicesInAppearanceSettings() {
        val store = AppStyleStore(context)
        assertFalse(store.screenshotBannerEnabled.value)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ScreenshotBannerOption(store = store, supported = true)
                }
            }
        }

        rule.onNodeWithTag("settings-screenshot-banner")
            .assertIsDisplayed()
            .assertIsEnabled()
            .assertIsOff()
        rule.onNodeWithText(PersonaBrandLockup.REPOSITORY, substring = true).assertIsDisplayed()

        rule.onNodeWithTag("settings-screenshot-banner").performClick().assertIsOn()
        assertTrue(store.screenshotBannerEnabled.value)
        assertTrue(AppStyleStore(context).screenshotBannerEnabled.value)

        rule.onNodeWithTag("settings-screenshot-banner").performClick().assertIsOff()
        assertFalse(store.screenshotBannerEnabled.value)
        assertFalse(AppStyleStore(context).screenshotBannerEnabled.value)
    }

    @Test fun preApi34ShowsHonestUnsupportedStateAndDisablesSwitch() {
        val store = AppStyleStore(context)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ScreenshotBannerOption(store = store, supported = false)
                }
            }
        }

        rule.onNodeWithTag("settings-screenshot-banner")
            .assertIsDisplayed()
            .assertIsNotEnabled()
            .assertIsOff()
        rule.onNodeWithText("Android 14", substring = true).assertIsDisplayed()
    }
}
