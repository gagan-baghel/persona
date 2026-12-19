package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The row a detail pane shows stays readable: its plate lies behind what the row draws, its edge on top. The plate
 * is an opaque surface since #6224, so drawn over the row it hid the title and avatar. Native rendering, 1 px per dp.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-mdpi")
class SelectedRowTest {
    @get:Rule val rule = createComposeRule()

    private val looks = AppStyle.entries.flatMap { style -> listOf(false, true).map { dark -> style to dark } }

    @Test fun aSelectedRowsContentShowsAboveItsPlateAndItsEdgeAboveBoth() {
        rule.setContent {
            Column {
                for ((style, dark) in looks) PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.testTag("$style dark=$dark").size(120.dp, 40.dp).selectedRow(true)) {
                        Box(Modifier.fillMaxSize().background(Content))
                    }
                }
            }
        }
        rule.waitForIdle()
        for ((style, dark) in looks) {
            val tag = "$style dark=$dark"
            val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
            assertEquals("$tag: the row's content shows", Content.toArgb(), bitmap.getPixel(60, 20))
            // The edge: 3 dp at the start (Brief's lies beside the row, outside this node), from 20 % to 80 % of its height.
            if (style != AppStyle.Brief) assertNotEquals("$tag: the edge is drawn over the content", Content.toArgb(), bitmap.getPixel(1, 20))
        }
    }

    @Test fun briefSidebarSelectionDrawsElevatedPlateAndInkEdgeOverSidebarSurface() {
        rule.setContent {
            Column {
                for (dark in listOf(false, true)) {
                    PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Brief) {
                        CompositionLocalProvider(LocalSidebarSurface provides true) {
                            Box(
                                Modifier
                                    .testTag("brief-sidebar-$dark")
                                    .background(PersonaTheme.palette.surfaceOpaque)
                                    .padding(horizontal = Tokens.Space.Standard.l, vertical = Tokens.Space.s)
                                    .size(160.dp, 48.dp)
                                    .selectedRow(true),
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        for (dark in listOf(false, true)) {
            val tag = "brief-sidebar-$dark"
            val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
            val palette = Palettes.of(AppStyle.Brief, dark)
            // Outer sidebar margin (x=1, y=24) stays surfaceOpaque; x=5 sits inside the 3dp ink bar (x=4..7); center sits on surfaceStrong plate.
            assertEquals("$tag outer margin", palette.surfaceOpaque.toArgb(), bitmap.getPixel(1, 24))
            assertEquals("$tag 3dp ink edge bar", palette.ink.toArgb(), bitmap.getPixel(5, 32))
            assertEquals("$tag deepened plate", palette.surfaceStrong.toArgb(), bitmap.getPixel(90, 32))
            assertNotEquals("$tag plate contrasts with sidebar surface", palette.surfaceOpaque.toArgb(), bitmap.getPixel(90, 32))
        }
    }

    @Test fun groupItemSupportsInsetAndSuppressedSubtreeTopDividers() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                Column(Modifier.testTag("group").size(160.dp, 96.dp).background(PersonaTheme.palette.background)) {
                    JGroupItem(GroupPosition(first = true, last = false)) { Box(Modifier.size(160.dp, 32.dp)) }
                    JGroupItem(GroupPosition(first = false, last = false), dividerInset = rowTitleStart) {
                        Box(Modifier.size(160.dp, 32.dp))
                    }
                    JGroupItem(GroupPosition(first = false, last = true), showTopDivider = false) {
                        Box(Modifier.size(160.dp, 32.dp))
                    }
                }
            }
        }
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("group").captureToImage().asAndroidBitmap()
        val paper = Palettes.BriefLight.background.toArgb()
        // Second item's divider is inset to rowTitleStart (36dp): left tree-guide lane at x=10 stays clean paper, x=80 draws the divider.
        assertEquals("left of inset divider stays clean", paper, bitmap.getPixel(10, 32))
        assertNotEquals("inset divider draws from rowTitleStart onward", paper, bitmap.getPixel(80, 32))
        // Third item suppresses its top divider completely so a task and its Agent rows read as one unit.
        assertEquals("suppressed divider leaves paper at x=80", paper, bitmap.getPixel(80, 64))
    }

    private companion object {
        /** Not a colour of any style: a plate drawn over the row hides it. */
        val Content = Color(0xFFFF00FF)
    }
}
