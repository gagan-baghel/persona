package persona.feature.settings

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.*
import java.io.File

/**
 * Settings › Appearance's Tone, Text size and Processing & working status (#32656) at a 360dp phone width, light and dark:
 * the defaults, then Warm / OLED, Large text and the Pulse Dot in a Warm Glow capsule. Choices made on the page reach the
 * store. Written to `$PERSONA_SHOTS_DIR` (else `build/appearance-look-shots/`) to look at; never committed.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h2400dp-xhdpi")
class AppearanceLookSettingsTest {
    @get:Rule val rule = createComposeRule()

    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val preferences get() = context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)

    @Before fun clear() { preferences.edit().clear().commit() }

    @After fun reset() {
        preferences.edit().clear().commit()
        AppAppearance.tones = ToneChoice.Default
        AppAppearance.textSize = TextSize.Default
        AppAppearance.turnLoading = TurnLoadingStyle.Default
        AppAppearance.scheme = ColorSchemeChoice.Default
    }

    private fun out(): File = File(System.getenv("PERSONA_SHOTS_DIR") ?: "build/appearance-look-shots").also { it.mkdirs() }

    private fun capture(name: String) {
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) if (bitmap.getPixel(x, y) != background) other++
        assertTrue("$name drew nothing", other > 100)
        File(out(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun theNewSectionsAtAPhonesWidth() {
        val store = AppStyleStore(context)
        var style by mutableStateOf(AppStyle.Glass)
        var run by mutableIntStateOf(0)
        rule.setContent {
            val scheme by store.scheme.collectAsState()
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = scheme.dark ?: false, reduceMotion = true, style = style) {
                    key(run) {
                        Column(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background).padding(horizontal = Tokens.Space.l)) {
                            ToneOptions(store)
                            TextSizeOptions(store)
                            TurnLoadingOptions(store)
                        }
                    }
                }
            }
        }
        for (dark in listOf(false, true)) {
            store.setScheme(if (dark) ColorSchemeChoice.Dark else ColorSchemeChoice.Light)
            val suffix = if (dark) "dark" else "light"
            store.setTone(false, SurfaceTone.Default); store.setTone(true, SurfaceTone.Default)
            store.setTextSize(TextSize.Standard)
            store.setTurnLoadingIcon(TurnLoadingIcon.Auto); store.setTurnLoadingSurface(TurnLoadingSurface.Plain)
            run++
            capture("settings-look-default-glass-$suffix")
            store.setTone(false, SurfaceTone.Warm); store.setTone(true, SurfaceTone.Oled)
            store.setTextSize(TextSize.Large)
            store.setTurnLoadingIcon(TurnLoadingIcon.Pulse); store.setTurnLoadingSurface(TurnLoadingSurface.Glow)
            run++
            capture("settings-look-chosen-glass-$suffix")
        }
        for (s in listOf(AppStyle.Brief, AppStyle.Board)) {
            style = s
            store.setScheme(ColorSchemeChoice.Light)
            run++
            capture("settings-look-chosen-${s.name.lowercase()}-light")
        }
        store.setScheme(ColorSchemeChoice.System)
    }

    @Test fun choicesOnThePageReachTheStore() {
        val store = AppStyleStore(context)
        store.setScheme(ColorSchemeChoice.Light)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Column(Modifier.width(360.dp).verticalScroll(androidx.compose.foundation.rememberScrollState())) {
                        ToneOptions(store)
                        TextSizeOptions(store)
                        TurnLoadingOptions(store)
                    }
                }
            }
        }
        // The appearance in use opens first and says so.
        rule.onNodeWithText("浅色色调 · 使用中").assertExists()
        rule.onNodeWithTag("settings-tone-light-paper").performScrollTo().performClick()
        assertEquals(SurfaceTone.Paper, store.tones.value.light)
        assertEquals(SurfaceTone.Default, store.tones.value.dark)
        rule.onNodeWithText("深色色调").performClick()
        rule.onNodeWithTag("settings-tone-dark-oled").performScrollTo().performClick()
        assertEquals(ToneChoice(SurfaceTone.Paper, SurfaceTone.Oled), store.tones.value)
        rule.onNodeWithText("大").performScrollTo().performClick()
        assertEquals(TextSize.Large, store.textSize.value)
        rule.onNodeWithTag("settings-turn-loading-icon-grid").performScrollTo().performClick()
        rule.onNodeWithTag("settings-turn-loading-icon-grid").assertIsSelected()
        rule.onNodeWithText("暖光胶囊").performScrollTo().performClick()
        assertEquals(TurnLoadingStyle(TurnLoadingIcon.Grid, TurnLoadingSurface.Glow), store.turnLoading.value)
        rule.onNodeWithTag("settings-turn-loading-preview").assertExists()
        store.setScheme(ColorSchemeChoice.System)
    }
}
