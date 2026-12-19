package persona.spacepro

import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.spacepro.ui.ReflectionFade
import persona.spacepro.ui.SpatialAccents
import persona.spacepro.ui.SpatialGlass
import persona.spacepro.ui.reflectionEnd
import persona.spacepro.ui.spatialWindowColors

class SpaceProGlassTest {
    @Test
    fun reflectedLightFadesOffTheBottomAcrossWindowAndControlShapes() {
        val panels = listOf(Size(1280f, 800f), Size(284f, 800f), Size(500f, 56f))
        for (size in panels) {
            val end = reflectionEnd(size)
            fun position(point: Offset): Float =
                (point.x * end.x + point.y * end.y) / end.getDistanceSquared()

            assertEquals(0f, position(Offset.Zero), .001f)
            assertTrue(position(Offset(size.width, 0f)) in .4f..ReflectionFade)
            assertTrue(position(Offset(0f, size.height)) > ReflectionFade)
            assertTrue(position(Offset(size.width, size.height)) > ReflectionFade)
        }
    }

    @Test
    fun readingTextAndKeyboardFocusStayDistinctOnLightAndDarkSurroundings() {
        assertEquals(Color.White, SpatialAccents.ReadingSurface)
        assertTrue(SpatialGlass.Floating.elevation > SpatialGlass.Sidebar.elevation)
        for (surrounding in listOf(Color.White, Color.Black)) {
            val window = SpatialGlass.Window.fill.compositeOver(surrounding)
            val sidebar = SpatialGlass.Sidebar.fill.compositeOver(window)
            val composer = SpatialGlass.Floating.fill.compositeOver(SpatialAccents.ReadingSurface)
            for (surface in listOf(sidebar, composer, SpatialAccents.ReadingSurface, SpatialAccents.UserBubbleSurface)) {
                assertTrue(contrast(surface, spatialWindowColors.labelSecondary) >= 4.5f)
                assertTrue(contrast(surface, SpatialAccents.FocusInk) >= 3f)
                assertTrue(contrast(surface, SpatialAccents.TabIndicator) >= 3f)
            }
        }
    }

    @Test
    fun secondaryNavigationAndStopRemainLegibleOnTheLightButton() {
        val button = SpatialAccents.ReadingInset
        assertTrue(button.luminance() > .85f)
        assertTrue(contrast(button, spatialWindowColors.labelPrimary) >= 7f)
        assertTrue(contrast(button, SpatialAccents.DangerRed) >= 4.5f)
        assertTrue(contrast(button, SpatialAccents.FocusInk) >= 3f)
    }

    private fun contrast(surface: Color, ink: Color) = (surface.luminance() + .05f) / (ink.luminance() + .05f)
}
