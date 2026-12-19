package persona.platform.phonetools.control

import android.graphics.Rect
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/**
 * [ScreenTreeCollector.collect] across the supported API levels (minSdk 30): it orders content windows by
 * [AccessibilityWindowInfo.getLayer], which the platform has had since API 21, so Android 11 to 12L must read the
 * same z-order as API 33.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [30, 31, 32, 33])
class ScreenTreeCollectorApiLevelsTest {

    @Test
    fun collectOrdersContentWindowsByLayerOnEverySupportedApiLevel() {
        val back = window(layer = 1, type = AccessibilityWindowInfo.TYPE_APPLICATION, pkg = "com.example.back", label = "Back app", top = 0)
        val dialog = window(layer = 9, type = AccessibilityWindowInfo.TYPE_SYSTEM, pkg = "com.example.system", label = "System dialog", top = 800)
        val front = window(layer = 5, type = AccessibilityWindowInfo.TYPE_APPLICATION, pkg = "com.example.front", label = "Front app", top = 1600)
        val ime = window(layer = 12, type = AccessibilityWindowInfo.TYPE_INPUT_METHOD, pkg = "com.example.ime", label = "Keyboard", top = 2000)

        // The list arrives lowest layer first, so only the layer sort puts the topmost windows first.
        val screen = ScreenTreeCollector.collect(
            windows = listOf(back, front, dialog, ime),
            width = 1080,
            height = 2400,
            ownPackage = "com.example.own",
        )

        assertEquals(listOf("System dialog", "Front app", "Back app"), screen.nodes.map { it.element.name })
        assertEquals(listOf("@e1", "@e2", "@e3"), screen.nodes.map { it.element.ref })
        assertEquals("the topmost application window names the package", "com.example.front", screen.topPackage)
        assertEquals(3, screen.contentWindowCount)
        assertTrue("the keyboard window counts as a visible IME", screen.imeVisible)
        assertFalse("the keyboard is not content", screen.visibleTexts.contains("Keyboard"))
    }

    private fun window(layer: Int, type: Int, pkg: String, label: String, top: Int): AccessibilityWindowInfo {
        val bounds = Rect(0, top, 1080, top + 400)
        val root = AccessibilityNodeInfo.obtain().apply {
            packageName = pkg
            className = "android.widget.Button"
            text = label
            isClickable = true
            isVisibleToUser = true
            setBoundsInScreen(bounds)
        }
        return AccessibilityWindowInfo.obtain().also { w ->
            val shadow = shadowOf(w)
            shadow.setType(type)
            shadow.setLayer(layer)
            shadow.setRoot(root)
        }
    }
}
