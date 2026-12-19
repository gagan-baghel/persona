package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The `session` op and the person's controls on the phone (A8): what the overlay and the notification are told, what
 * the hub reads back in `overlay_control`, and which actions are refused while the task is paused, taken over or
 * stopped.
 */
class PhoneControlSessionTest {

    private class Recorder {
        val overlay = mutableListOf<OverlayTaskSummary>()
        val attention = mutableListOf<AttentionRequest?>()
        val lifecycle = mutableListOf<Pair<Boolean, Boolean>>()
        val taps = mutableListOf<String>()
    }

    private fun executor(rec: Recorder): PhoneControlExecutor {
        val screen = object : ScreenPort by NoScreen {
            override suspend fun tapRef(ref: String, snapshotId: String): ActionOutcome {
                val _ = rec.taps.add(ref)
                return ActionOutcome.Ok("Tapped $ref")
            }
        }
        return PhoneControlExecutor(
            screenFactory = { screen },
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
                    permissions = PhoneControlPermissions(accessibility = true),
                )
            },
            onSessionLifecycle = { active, terminal -> val _ = rec.lifecycle.add(active to terminal) },
            onOverlayUpdate = { val _ = rec.overlay.add(it) },
            onAttention = { val _ = rec.attention.add(it) },
        )
    }

    private fun call(op: String, args: JsonObject, id: String = "c-${op}-${args.hashCode()}") =
        PhoneControlCall(callId = id, idempotencyKey = "", op = op, deadlineMs = 30_000L, args = args)

    /** A `session` call whose answer the test does not read. */
    private suspend fun PhoneControlExecutor.session(vararg pairs: Pair<String, Any>) {
        val _ = control(*pairs)
    }

    /** A `session` call; returns its `overlay_control`. */
    private suspend fun PhoneControlExecutor.control(vararg pairs: Pair<String, Any>): JsonObject {
        val res = execute(
            call(
                "session",
                buildJsonObject {
                    pairs.forEach { (k, v) ->
                        when (v) {
                            is String -> put(k, v)
                            is Int -> put(k, v)
                            is Boolean -> put(k, v)
                        }
                    }
                },
            ),
        )
        assertTrue(res.error?.message ?: "", res.ok)
        return res.result!!["overlay_control"]!!.jsonObject
    }

    private suspend fun PhoneControlExecutor.tap(id: String): JsonObject {
        val res = execute(
            call(
                "action",
                buildJsonObject {
                    put("task_id", "t1")
                    put("action", "tap")
                    putJsonObject("params") { put("ref", "@e1") }
                },
                id,
            ),
        )
        assertTrue(res.ok)
        return res.result!!
    }

    private fun JsonObject.flag(name: String) = this[name]?.jsonPrimitive?.boolean ?: false

    @Test
    fun runningSessionShowsTheOverlayAndAPollChangesNothing() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        val ctrl = ex.control("task_id" to "t1", "status" to "running", "step" to 3, "summary" to "Opening the shop")
        assertFalse(ctrl.flag("paused"))
        val shown = rec.overlay.last()
        assertEquals("t1", shown.taskId)
        assertEquals("running", shown.status)
        assertEquals(3, shown.step)
        assertEquals("Opening the shop", shown.summary)
        assertTrue(shown.active)
        assertEquals(listOf(true to false), rec.lifecycle)

        val before = rec.overlay.size
        val polled = ex.control("task_id" to "t1")
        assertFalse(polled.flag("paused"))
        assertEquals("a poll publishes nothing", before, rec.overlay.size)
    }

    @Test
    fun pauseOnThePhoneRefusesActionsUntilResumed() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "running")
        assertTrue(ex.togglePauseFromPhone())
        assertTrue(rec.overlay.last().paused)

        val refused = ex.tap("a1")
        assertTrue(refused.flag("paused_on_phone"))
        assertFalse(refused.flag("ok"))
        assertTrue(rec.taps.isEmpty())
        assertTrue(ex.control("task_id" to "t1").flag("paused"))

        assertTrue(ex.togglePauseFromPhone())
        assertFalse(ex.control("task_id" to "t1").flag("paused"))
        assertTrue(ex.tap("a2").flag("ok"))
        assertEquals(listOf("@e1"), rec.taps)
    }

    @Test
    fun waitingOnPhoneAsksForThePersonAndTakeOverAndHandBackAnswerIt() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "running", "app" to "com.example.shop")
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "waiting_for" to "payment", "summary" to "Confirm the payment")
        val request = rec.attention.last()!!
        assertEquals("t1", request.taskId)
        assertEquals("payment", request.waitingFor)
        assertEquals("Confirm the payment", request.reason)
        assertEquals("com.example.shop", request.app)
        assertTrue(rec.overlay.last().waitingOnPhone)

        assertTrue(ex.takeOverFromPhone())
        assertNull("taking over answers the request", rec.attention.last())
        assertTrue(rec.overlay.last().takenOver)
        val gated = ex.tap("a1")
        assertTrue(gated.flag("gated"))
        assertEquals("manual_takeover", gated["waiting_for"]!!.jsonPrimitive.content)
        assertTrue(ex.control("task_id" to "t1").flag("takeover_requested"))

        // The hub repeats waiting_on_phone while it waits: no new request while the person has control.
        val asked = rec.attention.size
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "summary" to "Confirm the payment")
        assertEquals(asked, rec.attention.size)

        assertTrue(ex.handBackFromPhone())
        val handedBack = ex.control("task_id" to "t1")
        assertTrue(handedBack.flag("resumed_from_phone"))
        assertFalse(handedBack.flag("takeover_requested"))

        // The hub continues with clear_flags: the choices reset and actions run again.
        val cleared = ex.control("task_id" to "t1", "status" to "running", "clear_flags" to true)
        assertFalse(cleared.flag("resumed_from_phone"))
        assertTrue(ex.tap("a2").flag("ok"))
    }

    @Test
    fun stopOnThePhoneCancelsTheTaskAndKeepsTellingTheHub() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "summary" to "Solve the puzzle")
        assertTrue(ex.stopFromPhone())
        assertFalse("a second stop is a no-op", ex.stopFromPhone())
        assertNull(rec.attention.last())
        assertFalse(rec.overlay.last().active)
        assertEquals("cancelled", rec.overlay.last().status)
        assertEquals(false to true, rec.lifecycle.last())

        val refused = ex.tap("a1")
        assertTrue(refused.flag("cancelled_on_phone"))
        assertTrue(rec.taps.isEmpty())
        val polled = ex.control("task_id" to "t1")
        assertTrue(polled.flag("stop_requested"))
        assertTrue(polled.flag("user_cancelled"))
        assertEquals("polls after a stop do not keep the connection again", false to true, rec.lifecycle.last())
        assertFalse(ex.togglePauseFromPhone())
        assertFalse(ex.takeOverFromPhone())

        ex.session("task_id" to "t1", "status" to "cancelled")
        assertNull(ex.controlState.value.taskId)
    }

    @Test
    fun afterAStopOnThePhoneOnlyTheEndOfTheTaskCounts() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "waiting_for" to "payment", "summary" to "Confirm the payment")
        assertTrue(ex.stopFromPhone())
        val attention = rec.attention.toList()
        val overlay = rec.overlay.toList()
        val lifecycle = rec.lifecycle.toList()

        // What the hub may still send before it reads stop_requested: the request repeated (also one that needs the
        // full screen), a status, a step, a retry with clear_flags.
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "waiting_for" to "payment", "summary" to "Confirm the payment")
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "summary" to "Unlock the phone", "requires_foreground" to true)
        ex.session("task_id" to "t1", "status" to "running", "step" to 7, "summary" to "Paying")
        val retried = ex.control("task_id" to "t1", "status" to "running", "clear_flags" to true)

        assertEquals("no new request, no notification", attention, rec.attention)
        assertEquals("the stopped capsule is not brought back", overlay, rec.overlay)
        assertEquals("the connection is not kept for the task again", lifecycle, rec.lifecycle)
        assertEquals(HandoverPhase.NONE, ex.controlState.value.handoverPhase)
        assertTrue(retried.flag("stop_requested"))
        val polled = ex.control("task_id" to "t1")
        assertTrue("clear_flags does not undo the stop", polled.flag("stop_requested"))
        assertTrue(polled.flag("user_cancelled"))
        assertTrue(ex.tap("a1").flag("cancelled_on_phone"))
        assertTrue(rec.taps.isEmpty())

        // The hub ends the task: that one is taken.
        ex.session("task_id" to "t1", "status" to "cancelled", "summary" to "Stopped on the phone")
        assertEquals("cancelled", rec.overlay.last().status)
        assertFalse(rec.overlay.last().active)
        assertNull(ex.controlState.value.taskId)
    }

    @Test
    fun aTerminalStatusEndsTheTaskAndClearsTheRequest() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "waiting_on_phone", "summary" to "Unlock")
        ex.session("task_id" to "t1", "status" to "done", "summary" to "Ordered")
        assertNull(rec.attention.last())
        val last = rec.overlay.last()
        assertEquals("done", last.status)
        assertEquals("Ordered", last.summary)
        assertFalse(last.active)
        assertFalse(ex.hasActiveSession)
        assertEquals(false to true, rec.lifecycle.last())
    }

    @Test
    fun aLostHubPausesTheTaskAndANewTaskStartsClean() = runTest {
        val rec = Recorder()
        val ex = executor(rec)
        ex.session("task_id" to "t1", "status" to "running")
        ex.pauseForDisconnect()
        assertTrue(ex.controlState.value.paused)
        assertEquals("Connection lost. Paused.", rec.overlay.last().summary)

        ex.session("task_id" to "t2", "status" to "running")
        assertFalse(ex.controlState.value.paused)
        assertEquals("t2", ex.controlState.value.taskId)

        ex.resetSession()
        assertEquals(OverlayTaskSummary.Idle, rec.overlay.last())
    }

    @Test
    fun withoutATaskThePhoneControlsDoNothing() {
        val rec = Recorder()
        val ex = executor(rec)
        assertFalse(ex.togglePauseFromPhone())
        assertFalse(ex.takeOverFromPhone())
        assertFalse(ex.handBackFromPhone())
        assertFalse(ex.stopFromPhone())
        ex.pauseForDisconnect()
        assertTrue(rec.overlay.isEmpty())
    }

    /** A screen that answers everything the session tests do not use. */
    private object NoScreen : ScreenPort {
        override suspend fun captureSnapshot(includeScreenshot: Boolean, screenshotMaxEdge: Int, screenshotQuality: Int) =
            ScreenSnapshot("snap", 0, 1080, 2400, "com.example.shop", emptyList(), emptyList(), false, 1L)
        override suspend fun tapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("tap")
        override suspend fun tapXY(x: Int, y: Int) = ActionOutcome.Ok("tap")
        override suspend fun doubleTapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("tap")
        override suspend fun longPressRef(ref: String, snapshotId: String) = ActionOutcome.Ok("press")
        override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long) = ActionOutcome.Ok("swipe")
        override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean) = ActionOutcome.Ok("scroll")
        override suspend fun inputText(ref: String?, snapshotId: String?, text: String, clearFirst: Boolean, authorize: (ActionRiskContext) -> Boolean) = ActionOutcome.Ok("text")
        override suspend fun pressBack() = ActionOutcome.Ok("back")
        override suspend fun pressHome() = ActionOutcome.Ok("home")
        override suspend fun pressRecents() = ActionOutcome.Ok("recents")
        override suspend fun launchApp(packageOrName: String) = ActionOutcome.Ok("launch")
        override suspend fun listLaunchableApps(): List<LaunchableApp> = emptyList()
        override suspend fun findLatestOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?): ExtractedOtp? = null
        override suspend fun consumeOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?, consume: Boolean): ExtractedOtp? = null
        override suspend fun fillVerificationCode(
            ref: String?, snapshotId: String?, otpId: String?, appHint: String?, sinceMs: Long, clearFirst: Boolean,
        ) = ActionOutcome.Failed("none")
        override suspend fun waitMs(ms: Long) = Unit
    }
}
