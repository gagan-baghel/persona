package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.HubUpdateStatus
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1000dp-xhdpi")
class HubUpdateNarrowScreenTest {
    @get:Rule val rule = createComposeRule()

    private fun textLayout(node: SemanticsNodeInteraction): TextLayoutResult {
        val layouts = mutableListOf<TextLayoutResult>()
        val action = node.fetchSemanticsNode().config[SemanticsActions.GetTextLayoutResult].action!!
        assertTrue(action(layouts))
        return layouts.single()
    }

    @Test fun autoNoticeStacksActionsBelowFullWidthCopyOn360dp() {
        var dark by mutableStateOf(false)
        val status = HubUpdateStatus(
            version = "1.42.0-dev-7c8a8dbb-20261213",
            channel = "release",
            canUpdate = true,
            auto = true,
            autoNotice = true,
            state = "idle",
            hideUpdateNotice = false,
        )
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    HubUpdateContent(HubUpdateState(status), emptyList(), onBack = {}, onMachine = null, model = null)
                }
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/hub-update-narrow-shots").also { it.mkdirs() }
        for (d in listOf(false, true)) {
            rule.runOnIdle { dark = d }
            rule.waitForIdle()

            val noticeNode = rule.onNodeWithText("The hub updates itself when idle.", useUnmergedTree = true)
            val turnOffNode = rule.onNodeWithText("Turn off", useUnmergedTree = true)
            val gotItNode = rule.onNodeWithText("Got it", useUnmergedTree = true)

            val noticeBounds = noticeNode.getUnclippedBoundsInRoot()
            val turnOffBounds = turnOffNode.getUnclippedBoundsInRoot()
            val gotItBounds = gotItNode.getUnclippedBoundsInRoot()

            assertTrue(
                "Turn off ($turnOffBounds) must sit below notice copy ($noticeBounds) on 360dp",
                turnOffBounds.top >= noticeBounds.bottom,
            )
            assertTrue(
                "Got it ($gotItBounds) must sit below notice copy ($noticeBounds) on 360dp",
                gotItBounds.top >= noticeBounds.bottom,
            )
            assertTrue(
                "Turn off ($turnOffBounds) and Got it ($gotItBounds) must not overlap horizontally",
                turnOffBounds.right <= gotItBounds.left,
            )

            // DESIGN_SYSTEM.md §1.2 Rule 3: button labels never wrap or truncate.
            for ((name, node) in listOf("Turn off" to turnOffNode, "Got it" to gotItNode)) {
                val layout = textLayout(node)
                assertEquals("'$name' button label must stay on one line (dark=$d)", 1, layout.lineCount)
                assertFalse("'$name' button label must not ellipsize (dark=$d)", layout.isLineEllipsized(0))
                assertEquals("'$name' button label must show all characters (dark=$d)", name.length, layout.getLineEnd(0, visibleEnd = true))
            }

            val noticeLayout = textLayout(noticeNode)
            val lastNoticeLine = noticeLayout.lineCount - 1
            assertFalse("Notice copy must not ellipsize (dark=$d)", noticeLayout.isLineEllipsized(lastNoticeLine))
            assertFalse("Notice copy must not overflow vertically (dark=$d)", noticeLayout.didOverflowHeight)

            val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(out, "hub-update-banner-after-${if (d) "dark" else "light"}.png").outputStream()
                .use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }
}
