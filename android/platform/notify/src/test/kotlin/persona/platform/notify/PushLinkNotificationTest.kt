package persona.platform.notify

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.core.contracts.JsonCodec
import persona.core.contracts.NotifyEvent
import persona.core.contracts.ServerEvent

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class PushLinkNotificationTest {
    @Test
    fun decodesOptionalLinkFieldOnNotifyEvent() {
        val raw = """{"type":"notify","kind":"assistant","machine_id":"","session_id":"","title":"Week 49 review ready","body":"Tap to open","link":"/reviews/2026-W49"}"""
        val event = JsonCodec.decodeFromString(ServerEvent.serializer(), raw) as NotifyEvent
        assertEquals("/reviews/2026-W49", event.link)
    }

    @Test
    fun validatesSafeAppPathsAndBuildsOpenRouteUri() {
        assertTrue(isSafeAppPath("/reviews/2026-W49"))
        assertFalse(isSafeAppPath("//evil.example/reviews/2026-W49"))
        assertFalse(isSafeAppPath("/reviews/../secret"))
        assertFalse(isSafeAppPath("https://evil.example/reviews/2026-W49"))
        assertFalse(isSafeAppPath("/"))

        val uri = appLinkUri("/reviews/2026-W49")
        assertNotNull(uri)
        assertEquals("persona", uri?.scheme)
        assertEquals("open", uri?.authority)
        assertEquals("/reviews/2026-W49", uri?.getQueryParameter("route"))
        assertNull(appLinkUri("https://evil.example"))
    }
}
