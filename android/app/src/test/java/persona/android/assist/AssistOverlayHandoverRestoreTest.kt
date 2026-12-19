package persona.android.assist

import android.app.Activity
import android.app.Application
import android.os.Looper
import android.service.voice.VoiceInteractionSession
import android.view.View
import android.view.WindowManager
import android.widget.FrameLayout
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.LifecycleRegistry
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.feature.chat.AssistDraftBus
import persona.platform.phonetools.control.AssistOverlayHandoverBus

/**
 * The assistant overlay during a fullscreen phone control handover (A9): it hides in place and lets every touch through
 * while the bus is suspended, keeps its draft, ignores Back and system-dialog closes meanwhile, and comes back when the
 * last hold is released. The ACTION_ASSIST activity follows the bus through [followAssistHandover].
 */
@RunWith(AndroidJUnit4::class)
// A plain Application: the session is built directly, without the app's services starting around it.
@Config(application = Application::class, sdk = [35])
class AssistOverlayHandoverRestoreTest {
    private val notTouchable = WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
    private val notFocusable = WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE

    @Before fun clean() {
        AssistOverlayHandoverBus.clearAll()
        AssistDraftBus.clear()
    }

    @After fun tearDown() {
        AssistOverlayHandoverBus.clearAll()
        AssistDraftBus.clear()
    }

    private fun idle() = shadowOf(Looper.getMainLooper()).idle()

    @Test
    fun theSessionHidesInPlaceKeepsItsDraftAndComesBack() {
        val host = Robolectric.buildActivity(Activity::class.java).create().get()
        val session = PersonaVoiceInteractionSession(ApplicationProvider.getApplicationContext<Application>())
        session.windowOverrideForTest = host.window
        session.onCreate()
        val root = session.onCreateContentView()
        session.onShow(null, 0)
        idle()
        val controller = session.overlayControllerOrNull()!!
        controller.updateDraftText("Draft about tomorrow's plans")

        val before = VoiceInteractionSession.Insets()
        session.onComputeInsets(before)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_FRAME, before.touchableInsets)

        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        idle()
        assertTrue(session.isSuspendedForHandover)
        assertEquals(View.GONE, root.visibility)
        assertTrue(host.window.attributes.flags and notTouchable != 0)
        assertTrue(host.window.attributes.flags and notFocusable != 0)
        val during = VoiceInteractionSession.Insets()
        session.onComputeInsets(during)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_REGION, during.touchableInsets)
        assertTrue(during.touchableRegion.isEmpty)

        // Back and system-dialog closes belong to the app being handled; the session stays.
        session.onBackPressed()
        session.onCloseSystemDialogs()
        idle()
        assertTrue(session.isSuspendedForHandover)

        // A second hold keeps it suspended until both are released.
        AssistOverlayHandoverBus.suspendForFullscreen("task-b")
        AssistOverlayHandoverBus.releaseFullscreen("task-a")
        idle()
        assertTrue(session.isSuspendedForHandover)
        AssistOverlayHandoverBus.releaseFullscreen("task-b")
        idle()
        assertFalse(session.isSuspendedForHandover)
        assertEquals(View.VISIBLE, root.visibility)
        assertEquals(0, host.window.attributes.flags and (notTouchable or notFocusable))
        assertEquals("Draft about tomorrow's plans", controller.state.value.draftText)
        val after = VoiceInteractionSession.Insets()
        session.onComputeInsets(after)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_FRAME, after.touchableInsets)

        session.onHide()
        session.onDestroy()
    }

    @Test
    fun aSessionShownDuringAHandoverStartsHiddenAndHidingItRestoresTheWindow() {
        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        val host = Robolectric.buildActivity(Activity::class.java).create().get()
        val session = PersonaVoiceInteractionSession(ApplicationProvider.getApplicationContext<Application>())
        session.windowOverrideForTest = host.window
        session.onCreate()
        val root = session.onCreateContentView()
        idle()
        assertFalse("not on screen yet", session.isSuspendedForHandover)

        session.onShow(null, 0)
        idle()
        assertTrue(session.isSuspendedForHandover)
        assertEquals(View.GONE, root.visibility)

        session.onHide()
        assertFalse(session.isSuspendedForHandover)
        assertEquals(0, host.window.attributes.flags and notTouchable)
        session.onDestroy()
    }

    @Test
    fun theAssistActivityFollowsTheBusWhileItLivesAndKeepsItsKeyboardSetting() {
        val host = Robolectric.buildActivity(Activity::class.java).create().get()
        val root = FrameLayout(host)
        host.setContentView(root)
        // The activity's own lifecycle, driven by hand: AssistActivity calls followAssistHandover in onPostCreate.
        val owner = object : LifecycleOwner {
            val registry = LifecycleRegistry(this)
            override val lifecycle: Lifecycle get() = registry
        }
        owner.registry.currentState = Lifecycle.State.RESUMED
        followAssistHandover(owner, host.window, root)
        idle()

        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        idle()
        assertEquals(View.GONE, root.visibility)
        assertTrue(host.window.attributes.flags and notTouchable != 0)

        AssistOverlayHandoverBus.releaseFullscreen("task-a")
        idle()
        assertEquals(View.VISIBLE, root.visibility)
        assertEquals(0, host.window.attributes.flags and (notTouchable or notFocusable))
        val adjust = host.window.attributes.softInputMode and WindowManager.LayoutParams.SOFT_INPUT_MASK_ADJUST
        assertEquals(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING, adjust)

        // Once the activity is gone, the bus no longer reaches it.
        owner.registry.currentState = Lifecycle.State.DESTROYED
        AssistOverlayHandoverBus.suspendForFullscreen("task-b")
        idle()
        assertEquals(View.VISIBLE, root.visibility)
    }
}
