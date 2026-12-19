package persona.core.designsystem

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * Tone, Text size and the working indicators (#32656) drawn on the JVM at a 360dp phone width, light and dark: the default
 * next to Warm (light) and OLED (dark), the Large text size, and every loading indicator in each capsule. Written to
 * `$PERSONA_SHOTS_DIR` (else `build/appearance-look-shots/`) to look at; never committed.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
class AppearanceLookShotsTest {
    @get:Rule val rule = createComposeRule()

    @After fun reset() {
        AppAppearance.tones = ToneChoice.Default
        AppAppearance.textSize = TextSize.Default
        AppAppearance.turnLoading = TurnLoadingStyle.Default
    }

    private fun out(): File = File(System.getenv("PERSONA_SHOTS_DIR") ?: "build/appearance-look-shots").also { it.mkdirs() }

    private fun capture(name: String): Bitmap {
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 7) for (x in 0 until bitmap.width step 7) if (bitmap.getPixel(x, y) != background) other++
        assertTrue("$name drew nothing", other > 100)
        File(out(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        return bitmap
    }

    @Test fun tonesAndTextSizeAtAPhonesWidth() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var tones by mutableStateOf(ToneChoice.Default)
        var size by mutableStateOf(TextSize.Standard)
        rule.setContent {
            CompositionLocalProvider(LocalToneChoice provides tones, LocalTextSize provides size) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    key(style, dark, tones, size) { Sample() }
                }
            }
        }
        val cases = listOf(
            Triple("default", ToneChoice.Default, TextSize.Standard),
            Triple("warm-oled", ToneChoice(SurfaceTone.Warm, SurfaceTone.Oled), TextSize.Standard),
            Triple("paper-midnight", ToneChoice(SurfaceTone.Paper, SurfaceTone.Midnight), TextSize.Standard),
            Triple("large", ToneChoice.Default, TextSize.Large),
        )
        for (s in AppStyle.entries) for (d in listOf(false, true)) for ((name, t, z) in cases) {
            if (s != AppStyle.Glass && name != "warm-oled") continue
            style = s; dark = d; tones = t; size = z
            capture("look-$name-${s.name.lowercase()}-${if (d) "dark" else "light"}")
        }
    }

    @Test fun everyLoadingIndicatorInEveryCapsule() {
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                key(dark) {
                    Column(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        for (surface in TurnLoadingSurface.entries) for (icon in TurnLoadingIcon.entries) {
                            TurnLoadingLine("${icon.key} · ${surface.key} · Editing WorkGroup.tsx", TurnLoadingStyle(icon, surface))
                        }
                        TurnLoadingLine("Received, not started", TurnLoadingStyle(TurnLoadingIcon.Arc, TurnLoadingSurface.Glow), working = false)
                    }
                }
            }
        }
        for (d in listOf(false, true)) {
            dark = d
            capture("loading-all-glass-${if (d) "dark" else "light"}")
        }
    }

    @Test fun withReduceMotionEveryIndicatorHoldsStill() {
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Column(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    for (icon in TurnLoadingIcon.entries.filter { it != TurnLoadingIcon.Persona }) {
                        TurnLoadingLine(icon.key, TurnLoadingStyle(icon, TurnLoadingSurface.Glow))
                    }
                }
            }
        }
        rule.mainClock.advanceTimeByFrame()
        val first = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        rule.mainClock.advanceTimeBy(650)
        val later = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        assertTrue("an indicator moved with Reduce Motion", first.sameAs(later))
    }

    @Test fun withMotionTheIndicatorsMove() {
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = false, style = AppStyle.Glass) {
                Column(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    for (icon in listOf(TurnLoadingIcon.Arc, TurnLoadingIcon.Grid, TurnLoadingIcon.Pulse)) {
                        TurnLoadingLine(icon.key, TurnLoadingStyle(icon, TurnLoadingSurface.Capsule))
                    }
                }
            }
        }
        rule.mainClock.advanceTimeByFrame()
        val first = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        rule.mainClock.advanceTimeBy(400)
        val later = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        assertFalse("the indicators did not move", first.sameAs(later))
    }

    /** A page's worth of the things a tone and a text size change: a title, grouped rows, a status line, a typing line. */
    @androidx.compose.runtime.Composable
    private fun Sample() {
        val palette = PersonaTheme.palette
        Column(Modifier.testTag("shot").width(360.dp).background(palette.background).padding(Tokens.Space.l),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Text("Persona", style = PersonaTheme.type.largeTitle, color = palette.ink)
            Column {
                listOf("Plan the Kyoto trip", "Weekly review", "Groceries").forEachIndexed { i, title ->
                    JGroupItem(GroupPosition.of(i, 3)) {
                        JRow(title, subtitle = "Updated 5 min ago", value = if (i == 0) "Today" else null, onClick = {})
                    }
                }
            }
            JCard(Modifier.fillMaxWidth()) {
                Text("A card on the page", style = PersonaTheme.type.headline, color = palette.ink)
                Text("Secondary words keep 4.5:1 on every tone.", style = PersonaTheme.type.callout, color = palette.ink2)
                Text("Tertiary caption", style = PersonaTheme.type.caption, color = palette.ink3)
            }
            StatusLine(StatusLineState(working = true, workDetail = "Editing WorkGroup.tsx"))
            TypingLine("Claude is getting ready…")
            JButton("Send", onClick = {})
        }
    }
}
