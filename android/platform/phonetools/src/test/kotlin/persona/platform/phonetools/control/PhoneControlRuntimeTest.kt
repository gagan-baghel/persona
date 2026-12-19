package persona.platform.phonetools.control

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.DeviceRelayCall
import persona.core.contracts.api.DeviceRelayCancel
import persona.core.contracts.api.DeviceRelayChannelRegistration
import persona.core.contracts.api.DeviceRelayResult
import persona.core.contracts.api.DeviceRelayTransport
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.platform.phonetools.PhoneToolSettings
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.ContinuationInterceptor

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PhoneControlRuntimeTest {

    private class FakeRelayTransport : DeviceRelayTransport {
        val calls = MutableSharedFlow<DeviceRelayCall>(extraBufferCapacity = 16, onBufferOverflow = BufferOverflow.DROP_OLDEST)
        val cancels = MutableSharedFlow<DeviceRelayCancel>(extraBufferCapacity = 16)
        val registrations = mutableListOf<DeviceRelayChannelRegistration>()
        val unregistrations = mutableListOf<String>()
        val results = mutableListOf<Pair<String, DeviceRelayResult>>()
        var accept: (DeviceRelayChannelRegistration) -> Boolean = { true }

        override fun callsFor(channel: String): Flow<DeviceRelayCall> = calls
        override fun cancelsFor(channel: String): Flow<DeviceRelayCancel> = cancels
        override fun discardPending(channel: String) = Unit
        override fun register(registration: DeviceRelayChannelRegistration): Boolean {
            val _ = registrations.add(registration)
            return accept(registration)
        }
        override fun unregister(channel: String): Boolean {
            val _ = unregistrations.add(channel)
            return true
        }
        override fun result(channel: String, callId: String, result: DeviceRelayResult): Boolean {
            val _ = results.add(callId to result)
            return true
        }
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val currentHello = MutableStateFlow<SocketHello?>(null)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    /** Answers `observe` after [gate] completes, so a test can cancel or time out a call in flight. */
    private class SlowScreen(val gate: CompletableDeferred<Unit>) : ScreenPort {
        override suspend fun captureSnapshot(includeScreenshot: Boolean, screenshotMaxEdge: Int, screenshotQuality: Int): ScreenSnapshot {
            gate.await()
            return ScreenSnapshot("snap", 0, 1080, 2400, "com.example.app", emptyList(), emptyList(), false, 1L)
        }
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

    private class Harness(
        val runtime: PhoneControlRuntime,
        val settings: PhoneToolSettings,
        val transport: FakeRelayTransport,
        val connection: FakeConnection,
        val keepAlive: MutableList<Boolean>,
        val scope: CoroutineScope,
        /** What the fake device state reports as `resident_connection`; the app sets it with the runtime's own. */
        val resident: AtomicBoolean,
    )

    private fun TestScope.harness(hubId: String, accessibility: () -> Boolean = { true }, screenGate: CompletableDeferred<Unit>? = null): Harness {
        val scheduler = (coroutineContext[ContinuationInterceptor] as TestDispatcher).scheduler
        Dispatchers.setMain(StandardTestDispatcher(scheduler))
        val scope = CoroutineScope(coroutineContext + SupervisorJob())
        val context = ApplicationProvider.getApplicationContext<Context>()
        val settings = PhoneToolSettings(context, HubScope(hubId, "gen-1"), scope)
        val transport = FakeRelayTransport()
        val connection = FakeConnection()
        val keepAlive = mutableListOf<Boolean>()
        val resident = AtomicBoolean(false)
        val runtime = PhoneControlRuntime(
            context = context,
            deviceId = "device-1",
            settings = settings,
            connection = connection,
            transport = transport,
            parentScope = scope,
            deviceName = "Example Phone",
            appVersion = "1.0",
            onKeepAliveLeaseChanged = { val _ = keepAlive.add(it) },
            screenFactoryOverride = { SlowScreen(screenGate ?: CompletableDeferred(Unit)) },
            deviceStateProviderOverride = {
                DeviceControlSnapshot(
                    masterEnabled = settings.remoteControlEnabled.value,
                    interactive = true,
                    keyguardShowing = false,
                    deviceLocked = false,
                    secure = true,
                    helperAvailable = accessibility(),
                    userUnlocked = true,
                    residentConnection = resident.get(),
                    permissions = PhoneControlPermissions(accessibility = accessibility()),
                    safetyPolicy = SafetyGateConfig(blockRealPayment = settings.blockRealPayment.value),
                )
            },
            disconnectGraceMs = 1_000L,
        )
        return Harness(runtime, settings, transport, connection, keepAlive, scope, resident)
    }

    @After
    fun tearDown() {
        PhoneControlGateState.resetForShutdown()
        Dispatchers.resetMain()
    }

    private fun call(id: String, op: String, args: JsonObject = JsonObject(emptyMap()), deadlineMs: Long = 30_000L) =
        DeviceRelayCall(
            channel = PhoneControlRuntime.CHANNEL,
            callId = id,
            deadlineMs = deadlineMs,
            payload = buildJsonObject {
                put("op", op)
                put("args", args)
            },
        )

    @Test
    fun switchedOffNothingIsRegisteredAndTheGateStaysClosed() = runTest {
        val h = harness("rt-off")
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()
        assertTrue(h.transport.registrations.isEmpty())
        assertFalse(PhoneControlGateState.isMasterEnabled())
        h.runtime.close()
        assertTrue(h.transport.unregistrations.isEmpty())
        h.scope.cancel()
    }

    @Test
    fun registersWithMetaReRegistersOnChangeAndReconnectAndUnregistersWhenOff() = runTest {
        val h = harness("rt-register")
        h.settings.setRemoteControlEnabled(true)
        advanceUntilIdle()
        assertTrue(PhoneControlGateState.isMasterEnabled())
        assertTrue("no socket, nothing sent", h.transport.registrations.isEmpty())

        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()
        val first = h.transport.registrations.single()
        assertEquals(PhoneControlRuntime.CHANNEL, first.channel)
        assertEquals("device-1", first.deviceId)
        assertEquals("Example Phone", first.deviceName)
        assertTrue(first.meta["ready"]!!.jsonPrimitive.boolean)
        assertTrue(first.meta["safety_policy"]!!.jsonObject["block_real_payment"]!!.jsonPrimitive.boolean)

        h.settings.setBlockRealPayment(false)
        advanceUntilIdle()
        assertEquals(2, h.transport.registrations.size)
        assertFalse(h.transport.registrations.last().meta["safety_policy"]!!.jsonObject["block_real_payment"]!!.jsonPrimitive.boolean)

        h.resident.set(true)
        h.runtime.setResidentConnection(true)
        advanceUntilIdle()
        assertEquals(3, h.transport.registrations.size)
        assertTrue(h.transport.registrations.last().meta["runtime"]!!.jsonObject["resident_connection"]!!.jsonPrimitive.boolean)
        val beforeReconnect = h.transport.registrations.size

        h.connection.currentHello.value = null
        advanceUntilIdle()
        h.connection.currentHello.value = SocketHello(2L, Hello())
        advanceUntilIdle()
        assertEquals(beforeReconnect + 1, h.transport.registrations.size)

        h.settings.setRemoteControlEnabled(false)
        advanceUntilIdle()
        assertFalse(PhoneControlGateState.isMasterEnabled())
        assertTrue(h.transport.unregistrations.isNotEmpty())
        h.runtime.close()
        h.scope.cancel()
    }

    @Test
    fun refusedRegistrationIsRetriedWithBackoff() = runTest {
        val h = harness("rt-retry")
        var failures = 2
        h.transport.accept = { failures-- <= 0 }
        h.settings.setRemoteControlEnabled(true)
        advanceUntilIdle()
        h.connection.currentHello.value = SocketHello(1L, Hello())
        runCurrent()
        assertEquals(1, h.transport.registrations.size)
        advanceTimeBy(250L)
        runCurrent()
        assertEquals(2, h.transport.registrations.size)
        advanceTimeBy(500L)
        runCurrent()
        assertEquals(3, h.transport.registrations.size)
        advanceTimeBy(10_000L)
        runCurrent()
        assertEquals("accepted on the third attempt, no more retries", 3, h.transport.registrations.size)
        h.runtime.close()
        assertEquals(listOf(PhoneControlRuntime.CHANNEL), h.transport.unregistrations)
        h.scope.cancel()
    }

    @Test
    fun callsAreAnsweredAndBadPayloadsRefused() = runTest {
        val h = harness("rt-calls")
        h.settings.setRemoteControlEnabled(true)
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()

        h.transport.calls.emit(call("c1", "device_state"))
        h.transport.calls.emit(
            DeviceRelayCall(PhoneControlRuntime.CHANNEL, "c2", 30_000L, buildJsonObject { put("args", buildJsonObject {}) }),
        )
        advanceUntilIdle()
        val byId = h.transport.results.toMap()
        assertTrue(byId["c1"]!!.ok)
        assertEquals("ready", byId["c1"]!!.result!!["status"]!!.jsonPrimitive.content)
        assertEquals("invalid_params", byId["c2"]!!.error?.code)
        h.runtime.close()
        h.scope.cancel()
    }

    @Test
    fun relayCancelAndDeadlineEndACallInFlight() = runTest {
        val gate = CompletableDeferred<Unit>()
        val h = harness("rt-cancel", screenGate = gate)
        h.settings.setRemoteControlEnabled(true)
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()

        h.transport.calls.emit(call("slow", "observe"))
        runCurrent()
        h.transport.cancels.emit(DeviceRelayCancel(PhoneControlRuntime.CHANNEL, "slow", "hub_cancelled"))
        advanceUntilIdle()
        assertEquals("cancelled", h.transport.results.toMap()["slow"]?.error?.code)

        h.transport.calls.emit(call("late", "observe", deadlineMs = 1_000L))
        advanceTimeBy(1_001L)
        runCurrent()
        assertEquals("timeout", h.transport.results.toMap()["late"]?.error?.code)
        h.runtime.close()
        h.scope.cancel()
    }

    @Test
    fun aTaskHoldsKeepAliveUntilItEndsOrItsHubStaysAway() = runTest {
        val h = harness("rt-keepalive")
        h.settings.setRemoteControlEnabled(true)
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()

        h.transport.calls.emit(call("s1", "session", buildJsonObject { put("task_id", "t1"); put("status", "running") }))
        advanceUntilIdle()
        assertEquals(listOf(true), h.keepAlive)
        assertTrue(h.runtime.isKeepAliveHeld.value)

        h.transport.calls.emit(call("s2", "session", buildJsonObject { put("task_id", "t1"); put("status", "done") }))
        advanceUntilIdle()
        assertEquals(listOf(true, false), h.keepAlive)
        assertFalse(h.runtime.executor.hasActiveSession)

        h.transport.calls.emit(call("s3", "session", buildJsonObject { put("task_id", "t2"); put("status", "running") }))
        advanceUntilIdle()
        h.connection.currentHello.value = null
        advanceTimeBy(500L)
        runCurrent()
        assertTrue("still within the grace period", h.runtime.executor.hasActiveSession)
        assertTrue("paused while the hub is away", h.runtime.executor.controlState.value.paused)
        advanceTimeBy(600L)
        runCurrent()
        assertFalse(h.runtime.executor.hasActiveSession)
        assertNull(h.runtime.executor.controlState.value.taskId)
        assertEquals(listOf(true, false, true, false), h.keepAlive)
        h.runtime.close()
        h.scope.cancel()
    }

    @Test
    fun notificationActionsReachOnlyTheRunningTask() = runTest {
        val h = harness("rt-notification")
        h.settings.setRemoteControlEnabled(true)
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()
        h.transport.calls.emit(call("s1", "session", buildJsonObject { put("task_id", "t1"); put("status", "waiting_on_phone") }))
        advanceUntilIdle()

        PhoneControlNotificationBridge.dispatch(PhoneControlNotifications.ACTION_STOP, "another-task")
        assertFalse(h.runtime.executor.controlState.value.stopRequested)
        PhoneControlNotificationBridge.dispatch(PhoneControlNotifications.ACTION_TAKE_OVER, "t1")
        assertTrue(h.runtime.executor.controlState.value.takeoverRequested)
        PhoneControlNotificationBridge.dispatch(PhoneControlNotifications.ACTION_STOP, "t1")
        assertTrue(h.runtime.executor.controlState.value.stopRequested)
        assertFalse("a stopped task releases the connection", h.runtime.isKeepAliveHeld.value)

        h.runtime.close()
        PhoneControlNotificationBridge.dispatch(PhoneControlNotifications.ACTION_STOP, "t1")
        h.scope.cancel()
    }

    @Test
    fun withoutAccessibilityTheChannelRegistersAsNotReady() = runTest {
        val h = harness("rt-a11y", accessibility = { false })
        h.settings.setRemoteControlEnabled(true)
        h.connection.currentHello.value = SocketHello(1L, Hello())
        advanceUntilIdle()
        val meta = h.transport.registrations.single().meta
        assertFalse(meta["ready"]!!.jsonPrimitive.boolean)
        assertFalse(meta["permissions"]!!.jsonObject["accessibility"]!!.jsonPrimitive.boolean)
        assertEquals(PhoneControlStatus.NeedsAccessibility, phoneControlStatus(enabled = true, accessibility = false))
        assertEquals(PhoneControlStatus.Off, phoneControlStatus(enabled = false, accessibility = true))
        h.runtime.close()
        h.scope.cancel()
    }
}
