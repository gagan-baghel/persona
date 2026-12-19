package persona.core.designsystem

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The first item of a glass group draws a light edge along its top. It used to be a straight line that stopped where the
 * rounded corners begin, so on the black page it read as a stray divider laid over the card; the edge now runs round
 * the corners and fades down them, as a separate card's border does.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h300dp-xhdpi")
class GroupTopEdgeShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun glassTopEdgeFollowsTheCorners() {
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.background(Color.Black).padding(16.dp)) {
                    Box(Modifier.width(320.dp).testTag("group")) {
                        JGroupItem(GroupPosition.Single) { JRow("Assistant", value = "Assistant") }
                    }
                }
            }
        }
        rule.waitForIdle()
        val shot = rule.onNodeWithTag("group").captureToImage().asAndroidBitmap()
        save(shot, "group-top-edge-glass-dark.png")

        // Inside the card, well clear of its edges: the surface itself.
        val surface = brightness(shot, shot.width / 2, shot.height / 2 + 10)
        // Along the corner's diagonal the edge is lighter than the surface; before, only the surface's own anti-aliased
        // rim was there, never lighter than the surface.
        val corner = (0 until 30).maxOf { brightness(shot, it, it) }
        assertTrue("corner edge $corner should be lighter than the surface $surface", corner > surface + 12)
        // The straight top keeps its highlight.
        val top = (0..2).maxOf { brightness(shot, shot.width / 2, it) }
        assertTrue("top edge $top should be lighter than the surface $surface", top > surface + 12)
    }

    private fun brightness(bitmap: Bitmap, x: Int, y: Int): Int {
        val c = bitmap.getPixel(x, y)
        return ((c shr 16 and 0xFF) + (c shr 8 and 0xFF) + (c and 0xFF)) / 3
    }

    private fun save(bitmap: Bitmap, name: String) {
        val out = File(System.getProperty("persona.shots") ?: "build/group-top-edge-shots").also { it.mkdirs() }
        File(out, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
