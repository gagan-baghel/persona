package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.navigation.SettingsPage
import java.io.File
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AppearanceSidebarDirectionsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val prefs get() = rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)

    @Before
    @After
    fun clearPreferences() {
        prefs.edit().clear().commit()
    }

    @Test fun pickerPersistsPresetsRemovesKeyAtDefaultAndRestoresAcrossStoreRecreation() {
        val store = AppStyleStore(rule.activity)
        assertEquals(0, store.directionsMaxVisible.value)
        assertFalse(prefs.contains("sidebar_directions_max_visible"))

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    AppearanceSettings(Modifier.background(PersonaTheme.palette.background).verticalScroll(rememberScrollState()))
                }
            }
        }
        rule.onNodeWithTag("settings-directions-max-visible-option").performScrollTo().assertExists()
        rule.onNodeWithText("No limit").assertIsSelected()

        for (preset in listOf(3, 5, 8, 10)) {
            rule.onNodeWithText(preset.toString()).performClick()
            rule.waitForIdle()
            assertEquals(preset, store.directionsMaxVisible.value)
            assertEquals(preset, AppStyleStore(rule.activity).directionsMaxVisible.value)
            assertTrue(prefs.contains("sidebar_directions_max_visible"))
        }

        // Returning to "No limit" sets 0 and removes the SharedPreferences key.
        rule.onNodeWithText("No limit").performClick()
        rule.waitForIdle()
        assertEquals(0, store.directionsMaxVisible.value)
        assertEquals(0, AppStyleStore(rule.activity).directionsMaxVisible.value)
        assertFalse(prefs.contains("sidebar_directions_max_visible"))
    }

    @Test fun translatedOptionTitlesMatchSettingsSearchForAppearance() {
        val expected = mapOf(
            "en" to "Directions in the sidebar",
            "zh-CN" to "侧栏方向数量",
            "ja" to "サイドバーの方向数",
        )
        for ((tag, title) in expected) {
            val config = Configuration(rule.activity.resources.configuration).apply {
                setLocale(Locale.forLanguageTag(tag))
            }
            val resources = rule.activity.createConfigurationContext(config).resources
            assertEquals(title, resources.getString(R.string.settings_directions_max_visible))
            val aliases = listOf(
                resources.getString(R.string.settings_search_appearance_aliases),
                settingsFormerEntryAliases(resources, SettingsPage.Appearance),
            ).joinToString(" ")
            assertTrue(
                "Settings search should find Appearance for $tag ($title)",
                settingsSearchMatches(title, resources.getString(R.string.settings_style_title), aliases = aliases),
            )
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
    fun captureEnglishAppearanceShots() {
        captureAppearanceShots("en")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
    fun captureChineseAppearanceShots() {
        captureAppearanceShots("zh")
    }

    @Test
    @Config(sdk = [35], qualifiers = "ja-w360dp-h1200dp-xhdpi")
    fun captureJapaneseAppearanceShots() {
        captureAppearanceShots("ja")
    }

    private fun captureAppearanceShots(localeTag: String) {
        val outDir = System.getenv("PERSONA_DIRECTIONS_SHOTS")?.let(::File) ?: return
        outDir.mkdirs()
        val store = AppStyleStore(rule.activity)
        store.setDirectionsMaxVisible(5)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Box(
                        Modifier
                            .testTag("appearance-shot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.l),
                    ) {
                        SidebarDirectionsOption(store)
                    }
                }
            }
        }
        for (darkTheme in listOf(false, true)) {
            rule.runOnIdle { dark = darkTheme }
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("appearance-shot").captureToImage().asAndroidBitmap()
            val mode = if (darkTheme) "dark" else "light"
            outDir.resolve("settings-directions-picker-$localeTag-$mode.png").outputStream().use {
                check(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }
}
