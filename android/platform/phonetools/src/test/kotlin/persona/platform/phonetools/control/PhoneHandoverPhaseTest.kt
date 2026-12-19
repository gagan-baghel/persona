package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

/**
 * Handover (A9): which requests need the full screen, the `handover_phase` the hub reads, and the assistant overlay
 * hold, which only a fullscreen handover takes and every way out of it releases.
 */
class PhoneHandoverPhaseTest {
    private val attention = mutableListOf<AttentionRequest?>()

    @Before fun clean() = AssistOverlayHandoverBus.clearAll()

    @After fun tearDown() = AssistOverlayHandoverBus.clearAll()

    private fun executor() = PhoneControlExecutor(
        screenFactory = { error("no screen in these tests") },
        masterEnabledProvider = { true },
        safetyPolicyProvider = { SafetyGateConfig() },
        deviceStateProvider = {
            DeviceControlSnapshot(
                masterEnabled = true,
                interactive = true,
                keyguardShowing = false,
                deviceLocked = false,
                secure = true,
                helperAvailable = true,
                userUnlocked = true,
            )
        },
        onAttention = { val _ = attention.add(it) },
    )

    private suspend fun PhoneControlExecutor.session(build: kotlinx.serialization.json.JsonObjectBuilder.() -> Unit): JsonObject {
        val res = execute(PhoneControlCall("c${System.nanoTime()}", "", "session", 30_000L, buildJsonObject(build)))
        assertTrue(res.ok)
        return res.result!!["overlay_control"]!!.jsonObject
    }

    private suspend fun PhoneControlExecutor.waitOnPhone(
        reason: String,
        waitingFor: String = "hand_to_user",
        extra: kotlinx.serialization.json.JsonObjectBuilder.() -> Unit = {},
    ) {
        val _ = session {
            put("task_id", "t1")
            put("status", "waiting_on_phone")
            put("waiting_for", waitingFor)
            put("summary", reason)
            extra()
        }
    }

    private suspend fun PhoneControlExecutor.phase(): String? =
        session { put("task_id", "t1") }["handover_phase"]?.jsonPrimitive?.content

    @Test
    fun onlyHardwareAndSystemLimitsNeedTheFullScreen() {
        val full = HandoverRules::needsFullscreen
        assertTrue(full("screen_locked", "", null))
        assertTrue(full("biometric_or_captcha", "Biometric prompt detected; complete on phone", null))
        assertTrue(full("hand_to_user", "Use Face ID to continue", null))
        assertTrue(full("hand_to_user", "请完成指纹验证", null)) // i18n-ignore: biometric prompt text
        assertTrue(full("hand_to_user", "", "com.android.systemui.biometrics"))
        assertTrue(full("hand_to_user", "This screen is protected (FLAG_SECURE)", null))
        assertFalse("a graphic CAPTCHA is handled in place", full("biometric_or_captcha", "Graphic CAPTCHA detected; complete on phone", null))
        assertFalse(full("payment_confirmation", "Real payment confirmation blocked by phone safety gate; confirm on device", "com.example.shop"))
        assertFalse(full("login_verification", "Enter the password on the login page", null))
        assertFalse("'face' only as a word", full("hand_to_user", "Pick a typeface in the interface settings", null))
    }

    @Test
    fun inlineHandoverKeepsTheAssistantAndFullScreenSuspendsItUntilHandBack() = runTest {
        val ex = executor()
        ex.waitOnPhone("Solve the slider puzzle", waitingFor = "biometric_or_captcha")
        assertEquals("pending_attention", ex.phase())
        assertFalse(attention.last()!!.fullscreen)

        assertTrue(ex.takeOverFromPhone())
        assertEquals("inline", ex.phase())
        assertFalse(AssistOverlayHandoverBus.isSuspended)

        assertTrue(ex.switchToFullScreenFromPhone())
        assertFalse("only once", ex.switchToFullScreenFromPhone())
        assertEquals("fullscreen", ex.phase())
        assertTrue(AssistOverlayHandoverBus.isSuspended)
        assertEquals(1, AssistOverlayHandoverBus.holderCount())

        assertTrue(ex.handBackFromPhone())
        assertNull(ex.phase())
        assertFalse(AssistOverlayHandoverBus.isSuspended)
    }

    @Test
    fun aFullScreenRequestGoesStraightToTheFullScreen() = runTest {
        val ex = executor()
        ex.waitOnPhone("Verify your fingerprint", waitingFor = "biometric_or_captcha")
        assertTrue(attention.last()!!.fullscreen)
        assertFalse("nothing moves before the person acts", AssistOverlayHandoverBus.isSuspended)
        assertTrue(ex.takeOverFromPhone())
        assertEquals("fullscreen", ex.phase())
        assertTrue(AssistOverlayHandoverBus.isSuspended)
        assertFalse("already on the full screen", ex.switchToFullScreenFromPhone())
    }

    @Test
    fun theHubsHintWinsOverTheRules() = runTest {
        val ex = executor()
        ex.waitOnPhone("Verify your fingerprint") { put("requires_foreground", false) }
        assertFalse(attention.last()!!.fullscreen)
        ex.waitOnPhone("Pick the seat") { put("handover_hint", "fullscreen") }
        assertTrue(attention.last()!!.fullscreen)
    }

    @Test
    fun aHintOfTheWrongShapeIsInvalidParams() = runTest {
        val ex = executor()
        for (bad in listOf<Pair<String, kotlinx.serialization.json.JsonElement>>(
            "requires_foreground" to buildJsonObject { put("x", 1) },
            "handover_hint" to kotlinx.serialization.json.JsonArray(emptyList()),
        )) {
            val res = ex.execute(
                PhoneControlCall(
                    "c${System.nanoTime()}", "", "session", 30_000L,
                    buildJsonObject {
                        put("task_id", "t1")
                        put("status", "waiting_on_phone")
                        put("summary", "Pick the seat")
                        put(bad.first, bad.second)
                    },
                ),
            )
            assertFalse(res.ok)
            assertEquals("invalid_params", res.error?.code)
        }
        assertFalse("nothing was asked of the person", AssistOverlayHandoverBus.isSuspended)
    }

    @Test
    fun everyWayOutReleasesTheAssistant() = runTest {
        suspend fun PhoneControlExecutor.onFullScreen() {
            waitOnPhone("Unlock the phone", waitingFor = "screen_locked")
            assertTrue(takeOverFromPhone())
            assertTrue(AssistOverlayHandoverBus.isSuspended)
        }

        val stop = executor()
        stop.onFullScreen()
        assertTrue(stop.stopFromPhone())
        assertFalse("stop", AssistOverlayHandoverBus.isSuspended)

        val done = executor()
        done.onFullScreen()
        val _ = done.session { put("task_id", "t1"); put("status", "failed") }
        assertFalse("terminal status", AssistOverlayHandoverBus.isSuspended)

        val cleared = executor()
        cleared.onFullScreen()
        val _ = cleared.session { put("task_id", "t1"); put("status", "running"); put("clear_flags", true) }
        assertFalse("clear_flags", AssistOverlayHandoverBus.isSuspended)

        val reset = executor()
        reset.onFullScreen()
        reset.resetSession()
        assertFalse("reset (switch off, hub gone)", AssistOverlayHandoverBus.isSuspended)

        val next = executor()
        next.onFullScreen()
        val _ = next.session { put("task_id", "t2"); put("status", "running") }
        assertFalse("a new task", AssistOverlayHandoverBus.isSuspended)
        assertEquals(0, AssistOverlayHandoverBus.holderCount())
    }

    @Test
    fun twoExecutorsHoldIndependently() = runTest {
        val a = executor()
        val b = executor()
        a.waitOnPhone("Unlock", waitingFor = "screen_locked")
        b.waitOnPhone("Unlock", waitingFor = "screen_locked")
        assertTrue(a.takeOverFromPhone())
        assertTrue(b.takeOverFromPhone())
        assertTrue(a.handBackFromPhone())
        assertTrue("b still holds it", AssistOverlayHandoverBus.isSuspended)
        assertTrue(b.handBackFromPhone())
        assertFalse(AssistOverlayHandoverBus.isSuspended)
    }
}
