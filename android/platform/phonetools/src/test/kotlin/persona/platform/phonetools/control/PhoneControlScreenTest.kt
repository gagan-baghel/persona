package persona.platform.phonetools.control

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Color
import android.util.Base64
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class PhoneControlScreenTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()

    @After
    fun tearDown() {
        PhoneControlGateState.resetForShutdown()
        PhoneControlAccessibilityService.setInstanceForTest(null)
    }

    @Test
    fun encoderScalesTheLongerEdgeAndReportsTheScale() {
        val source = Bitmap.createBitmap(2000, 1000, Bitmap.Config.ARGB_8888).apply { eraseColor(Color.GRAY) }
        val payload = ScreenshotEncoder.encodeJpeg(source, requestedMaxEdge = 1000).payload!!
        assertEquals("image/jpeg", payload.mimeType)
        assertEquals(1000, payload.width)
        assertEquals(500, payload.height)
        assertEquals(2.0, payload.scaleX, 0.001)
        assertEquals(payload.bytes, Base64.decode(payload.dataBase64, Base64.NO_WRAP).size)
        assertFalse("the caller's bitmap stays usable", source.isRecycled)
    }

    @Test
    fun encoderClampsRequestsAndGivesUpPastTheByteCap() {
        val source = Bitmap.createBitmap(4000, 400, Bitmap.Config.ARGB_8888).apply { eraseColor(Color.WHITE) }
        val clamped = ScreenshotEncoder.encodeJpeg(source, requestedMaxEdge = 99_999).payload!!
        assertEquals(ScreenshotEncoder.MAX_MAX_EDGE, clamped.width)

        val tooBig = ScreenshotEncoder.encodeJpeg(source, maxBytes = 1)
        assertNull(tooBig.payload)
        assertEquals("size_limit", tooBig.omittedReason)
    }

    @Test
    fun screenshotRetriesOnceAfterTheSystemThrottle() = runTest {
        val payload = ScreenshotPayload("image/jpeg", 1, 1, 1.0, 1.0, 1, "AA==")
        val attempts = ArrayDeque(
            listOf(
                PhoneControlAccessibilityService.ScreenshotAttempt.Throttled,
                PhoneControlAccessibilityService.ScreenshotAttempt.Done(ScreenshotCaptureResult(payload = payload)),
            ),
        )
        var calls = 0
        val result = PhoneControlAccessibilityService.captureScreenshotWithRetry(throttleRetryDelayMs = 1L) {
            calls++
            attempts.removeFirst()
        }
        assertEquals(2, calls)
        assertEquals(payload, result.payload)

        val throttledTwice = PhoneControlAccessibilityService.captureScreenshotWithRetry(throttleRetryDelayMs = 1L) {
            PhoneControlAccessibilityService.ScreenshotAttempt.Throttled
        }
        assertEquals("capture_throttled", throttledTwice.omittedReason)

        val failed = PhoneControlAccessibilityService.captureScreenshotWithRetry {
            PhoneControlAccessibilityService.ScreenshotAttempt.Failed
        }
        assertEquals("capture_failed", failed.omittedReason)
    }

    @Test
    fun controllerWithoutTheServiceFailsAsOffline() = runTest {
        val controller = AndroidScreenController(context, NotificationBuffer(), serviceProvider = { null })
        try {
            val _ = controller.captureSnapshot(includeScreenshot = false)
            fail("expected accessibility_offline")
        } catch (e: PhoneControlException) {
            assertEquals("accessibility_offline", e.code)
        }
    }

    @Test
    fun launchAppRejectsUriSchemesAndUnknownApps() = runTest {
        val controller = AndroidScreenController(context, NotificationBuffer(), serviceProvider = { null })
        val uri = controller.launchApp("example://open?x=1")
        assertTrue(uri is ActionOutcome.Failed && uri.error.contains("URI scheme"))
        val blank = controller.launchApp("  ")
        assertTrue(blank is ActionOutcome.Failed)
        val unknown = controller.launchApp("com.example.not.installed")
        assertTrue(unknown is ActionOutcome.Failed && unknown.error.startsWith("App not found"))
    }

    @Test
    fun otpLookupsReadTheSharedBufferWithoutTheService() = runTest {
        val buffer = NotificationBuffer()
        buffer.record(
            NotificationEntry(
                id = "n1",
                packageName = "com.example.sms",
                title = "Shop",
                text = "Your verification code is 731904",
                postedAtMs = System.currentTimeMillis(),
            ),
        )
        val controller = AndroidScreenController(context, buffer, serviceProvider = { null })
        assertNotNull(controller.findLatestOtp())
        assertEquals("731904", controller.consumeOtp(otpId = "n1")?.code)
        assertNull(controller.consumeOtp(otpId = "n1"))
    }

    @Test
    fun serviceIsNotEnabledByDefault() {
        assertFalse(PhoneControlAccessibilityService.isEnabled(context))
        assertNull(PhoneControlAccessibilityService.instance.value)
    }
}
