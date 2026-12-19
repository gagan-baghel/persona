package persona.platform.phonetools.control

import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/** How `tap` with a ref reaches its element: an accessibility click natively, a tap gesture on a web page. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class TapRouteTest {
    private fun node(className: String, clickable: Boolean = false) = AccessibilityNodeInfo().apply {
        this.className = className
        isClickable = clickable
    }

    private fun entry(node: AccessibilityNodeInfo, centerX: Int = 288, centerY: Int = 709) = CollectedNode(
        element = UiElement(
            ref = "@e1", role = "Button", name = "Sign in", centerX = centerX, centerY = centerY,
            bounds = listOf(centerX - 10, centerY - 10, centerX + 10, centerY + 10), clickable = node.isClickable,
        ),
        node = node,
    )

    private fun route(target: AccessibilityNodeInfo, vararg ancestors: AccessibilityNodeInfo) =
        tapRoute(entry(target), listOf(target, *ancestors))

    @Test
    fun aNativeButtonGetsAnAccessibilityClick() {
        val button = node("android.widget.Button", clickable = true)
        val route = route(button, node("android.widget.LinearLayout"), node("android.widget.FrameLayout"))
        assertSame(button, (route as TapRoute.Click).node)
    }

    @Test
    fun aNativeLabelIsClickedThroughItsNearestClickableAncestor() {
        val row = node("android.widget.LinearLayout", clickable = true)
        val label = node("android.widget.TextView")
        val route = route(label, row, node("android.widget.FrameLayout", clickable = true))
        assertSame(row, (route as TapRoute.Click).node)
    }

    @Test
    fun aClickableAncestorBeyondEightLevelsIsNotUsed() {
        val target = node("android.widget.TextView")
        val plain = Array(7) { node("android.widget.FrameLayout") }
        val farClickable = node("android.widget.FrameLayout", clickable = true)
        assertEquals(TapRoute.Gesture(288, 709), route(target, *plain, farClickable))
    }

    @Test
    fun aWebPageButtonGetsAGestureAtTheCenterOfItsVisiblePart() {
        // As Chrome exposes it: the page's <button> is a clickable Button under the page's WebView node, and
        // ACTION_CLICK on it reports success without the page seeing any event.
        val webButton = node("android.widget.Button", clickable = true)
        val webView = node("android.webkit.WebView")
        val route = route(webButton, webView, node("android.widget.FrameLayout"), node("android.view.ViewGroup"))
        assertEquals(TapRoute.Gesture(288, 709), route)
    }

    @Test
    fun aDeeplyNestedPageElementAndTheWebViewItselfGetTheGestureToo() {
        val link = node("android.view.View", clickable = true)
        val dom = Array(20) { node("android.view.View") }
        assertTrue(route(link, *dom, node("android.webkit.WebView"), node("android.widget.FrameLayout")) is TapRoute.Gesture)

        val webView = node("android.webkit.WebView", clickable = true)
        assertTrue(route(webView, node("android.widget.FrameLayout")) is TapRoute.Gesture)
    }

    @Test
    fun anElementWithNothingClickableGetsTheGesture() {
        val image = node("android.widget.ImageView")
        assertEquals(TapRoute.Gesture(288, 709), route(image, node("android.widget.FrameLayout")))
    }
}
