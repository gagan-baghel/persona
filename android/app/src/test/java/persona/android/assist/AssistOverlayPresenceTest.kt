package persona.android.assist

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** #26114: overlay presence counts sessions by token, so an old session's late callbacks cannot clear a newer one. */
class AssistOverlayPresenceTest {
    @Test fun aSessionShownThenHiddenTogglesPresence() {
        val presence = AssistOverlayPresenceState()
        assertFalse(presence.visible.value)
        presence.shown(1)
        assertTrue(presence.visible.value)
        presence.hidden(1)
        assertFalse(presence.visible.value)
    }

    @Test fun anOldSessionsLateDestroyDoesNotHideTheNewSession() {
        val presence = AssistOverlayPresenceState()
        presence.shown(1)
        // The user opens the assistant again before the first session finished tearing down.
        presence.shown(2)
        presence.hidden(1)
        assertTrue("the second session is still on screen", presence.visible.value)
        presence.hidden(2)
        assertFalse(presence.visible.value)
    }

    @Test fun repeatedCallbacksAreIdempotent() {
        val presence = AssistOverlayPresenceState()
        presence.shown(3)
        presence.shown(3)
        presence.hidden(3)
        assertFalse("onShow twice is still one session", presence.visible.value)
        // onHide then onDestroy both report hidden.
        presence.hidden(3)
        assertFalse(presence.visible.value)
    }
}
