package persona.feature.settings

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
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
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.navigation.SettingsPage
import java.io.File

private fun settingsShotDir(): File = File(
    System.getProperty("persona.shots")
        ?: System.getenv("PERSONA_SHOTS")
        ?: "build/put-in-terminal-settings-shots",
).also { it.mkdirs() }

private fun writeSettingsShot(dir: File, name: String, bmp: Bitmap) {
    File(dir, name).outputStream().use {
        check(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class PutInTerminalSettingTest {
    @get:Rule val rule = createComposeRule()

    private lateinit var context: Context
    private lateinit var store: AppStyleStore

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
        store = AppStyleStore(context)
    }

    @Test
    fun switchTogglesAndPersistsInAppStyleStore() {
        assertTrue(store.putInTerminalEnabled.value)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalAppStyleStore provides store) {
                    PutInTerminalSetting(store)
                }
            }
        }

        rule.onNodeWithTag("settings-put-in-terminal").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertFalse(store.putInTerminalEnabled.value)
        assertFalse(AppStyleStore(context).putInTerminalEnabled.value)

        rule.onNodeWithTag("settings-put-in-terminal").performClick()
        rule.waitForIdle()
        assertTrue(store.putInTerminalEnabled.value)
        assertTrue(AppStyleStore(context).putInTerminalEnabled.value)
    }

    @Test
    fun settingsSearchFindsAgentPageByPutInTerminalAliases() {
        val res = context.resources
        val title = res.getString(R.string.settings_home_agents)
        val subtitle = res.getString(R.string.settings_home_agents_detail)
        val aliases = listOf(
            res.getString(R.string.settings_search_agents_aliases),
            settingsFormerEntryAliases(res, SettingsPage.AgentSettings),
        ).joinToString(" ")

        assertTrue(settingsSearchMatches("填入终端", title, subtitle, aliases))
        assertTrue(settingsSearchMatches("放进终端", title, subtitle, aliases))
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun settingsSearchFindsAgentPageInEnglish() {
        val res = context.resources
        val title = res.getString(R.string.settings_home_agents)
        val subtitle = res.getString(R.string.settings_home_agents_detail)
        val aliases = listOf(
            res.getString(R.string.settings_search_agents_aliases),
            settingsFormerEntryAliases(res, SettingsPage.AgentSettings),
        ).joinToString(" ")

        assertTrue(settingsSearchMatches("Put in terminal", title, subtitle, aliases))
    }

    @Test
    fun shots360dpZhAllStylesLightAndDark() {
        captureSettingShots(localeTag = "zh")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun shots360dpEnAllStylesLightAndDark() {
        captureSettingShots(localeTag = "en")
    }

    private fun captureSettingShots(localeTag: String) {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l),
                ) {
                    Column(Modifier.fillMaxWidth()) {
                        PutInTerminalSetting(store)
                    }
                }
            }
        }

        rule.waitForIdle()
        val dir = settingsShotDir()
        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                rule.waitForIdle()
                val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                writeSettingsShot(dir, "settings-put-${s.name.lowercase()}-${if (d) "dark" else "light"}-$localeTag.png", bmp)
            }
        }
    }
}
