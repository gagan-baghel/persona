package persona.core.designsystem

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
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
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/**
 * Side-by-side enabled vs disabled [JButton] variants (Primary, Secondary, Quiet, Destructive, plus Loading)
 * across every [AppStyle], light and dark. PNGs go to `build/jbutton-disabled-shots/` (or `-Dpersona.shots=<dir>`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w420dp-h720dp-xhdpi")
class JButtonDisabledShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun everyStyleLightAndDark() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                val palette = PersonaTheme.palette
                Column(
                    Modifier.testTag("stage").width(400.dp).background(palette.background).padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    Text(
                        "${style.name} ${if (dark) "Dark" else "Light"} — Enabled vs Disabled",
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    for (kind in listOf(JButtonKind.Primary, JButtonKind.Secondary, JButtonKind.Quiet, JButtonKind.Destructive)) {
                        Text(kind.name, style = PersonaTheme.type.micro, color = palette.ink3)
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                            JButton("Apply", {}, Modifier.weight(1f), kind = kind, enabled = true)
                            JButton("Apply", {}, Modifier.weight(1f), kind = kind, enabled = false)
                        }
                    }
                    Text("Primary Loading (enabled = false, loading = true)", style = PersonaTheme.type.micro, color = palette.ink3)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        JButton("Apply", {}, Modifier.weight(1f), kind = JButtonKind.Primary, enabled = true, loading = true, loadingText = "Applying")
                        JButton("Apply", {}, Modifier.weight(1f), kind = JButtonKind.Primary, enabled = false, loading = true, loadingText = "Applying")
                    }
                }
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/jbutton-disabled-shots").also { it.mkdirs() }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            rule.runOnIdle { style = s; dark = d }
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("stage").captureToImage().asAndroidBitmap()
            File(out, "jbutton-${s.name.lowercase()}-${if (d) "dark" else "light"}.png").outputStream()
                .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }
}
