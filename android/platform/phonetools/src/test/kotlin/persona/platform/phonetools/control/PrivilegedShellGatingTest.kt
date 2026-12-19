package persona.platform.phonetools.control

import android.content.Context
import android.os.Bundle
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.platform.phonetools.PhoneToolSettings
import persona.platform.phonetools.control.shell.PhoneControlHandoffProvider
import persona.platform.phonetools.control.shell.PhoneControlShellService
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellIdentity
import persona.platform.phonetools.control.shell.PrivilegedShellManager
import persona.platform.phonetools.control.shell.PrivilegedShellRegistry
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import persona.platform.phonetools.control.shell.PrivilegedShellUiState
import persona.platform.phonetools.control.shell.ShellHandoff
import java.util.UUID

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class PrivilegedShellGatingTest {

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val currentHello = MutableStateFlow<SocketHello?>(null)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private class RecordingPrivilegedShellController : PrivilegedShellController {
        private val _state = MutableStateFlow(PrivilegedShellUiState())
        override val state: StateFlow<PrivilegedShellUiState> = _state.asStateFlow()
        override var isActive: Boolean = false
            private set
        override val isReady: Boolean = false
        override val isWirelessPaired: Boolean = false
        override val isLoopbackTcpAuthorized: Boolean = false
        val activeHistory = mutableListOf<Boolean>()

        override fun setActive(active: Boolean) {
            isActive = active
            activeHistory += active
            _state.value = _state.value.copy(active = active)
        }

        override fun refreshStatus() = Unit
        override fun startPairingDiscovery() = Unit
        override fun stopDiscovery() = Unit
        override suspend fun pairWithCode(rawCode: String, manualPort: Int?): Boolean = false
        override suspend fun connectNow(portOverride: Int?) = Unit
        override suspend fun unpair() = Unit
        override suspend fun probeIdentity(): PrivilegedShellIdentity? = null
        override fun requestShizukuOrOpen(context: Context): Boolean = false
        override fun openWirelessDebuggingSettings(context: Context): Boolean = false
    }

    @After
    fun tearDown() {
        PrivacySafePauseStore.setPaused(ApplicationProvider.getApplicationContext(), paused = false)
        PhoneControlGateState.resetForShutdown()
        PrivilegedShellRegistry.resetForTest()
        Dispatchers.resetMain()
    }

    @Test
    fun managerStaysCompletelyDormantByDefaultWithZeroObserversAndZeroShizukuListeners() = runTest {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val manager = PrivilegedShellManager(ctx)

        assertFalse(manager.isActive)
        assertFalse(manager.isReady)
        assertFalse(manager.hasObserversRegistered)
        assertFalse(manager.isShizukuListening)
        assertEquals(PrivilegedShellStatus.NotConfigured, manager.state.value.status)
        assertNull(manager.probeIdentity())

        // Read-only refresh and gated actions while dormant must not activate observers or pairing.
        manager.refreshStatus()
        manager.startPairingDiscovery()
        assertFalse(manager.pairWithCode("123456", manualPort = 37123))
        assertFalse(manager.state.value.pairingDiscoveryActive)
        assertFalse(manager.hasObserversRegistered)
        assertFalse(manager.isShizukuListening)
    }

    @Test
    fun handoffProviderRejectsAttachWhenGateIsDormantWithoutInstantiatingManager() {
        PrivilegedShellRegistry.resetForTest()
        PhoneControlGateState.resetForShutdown()
        val provider = Robolectric.setupContentProvider(PhoneControlHandoffProvider::class.java)
        val result = provider.call(ShellHandoff.METHOD_ATTACH, null, Bundle())

        assertNotNull(result)
        assertFalse(result!!.getBoolean(ShellHandoff.KEY_ACCEPTED))
        assertEquals(ShellHandoff.Reject.GateDisabled.name, result.getString(ShellHandoff.KEY_REASON))
        assertNull(PrivilegedShellRegistry.peek())
    }

    @Test
    fun runtimeActivatesPrivilegedShellOnlyWhenBothMasterAndPrivilegedGatesAreEnabled() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val parentScope = CoroutineScope(SupervisorJob() + dispatcher)
        val settings = PhoneToolSettings(ctx, HubScope("priv-gate-${UUID.randomUUID()}", "gen-1"), parentScope)
        val controller = RecordingPrivilegedShellController()
        val runtime = PhoneControlRuntime(
            context = ctx,
            deviceId = "dev-test",
            settings = settings,
            connection = FakeConnection(),
            transport = null,
            parentScope = parentScope,
            overlayFactory = null,
            privilegedShell = controller,
        )
        try {
            advanceUntilIdle()
            assertFalse("privileged shell preference must default to false", settings.privilegedShellEnabled.value)
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())
            assertFalse(controller.activeHistory.contains(true))

            // Master alone (foreground control) leaves privileged shell dormant.
            settings.setRemoteControlEnabled(true)
            advanceUntilIdle()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())

            // Turning off master and enabling privileged alone also stays dormant.
            settings.setRemoteControlEnabled(false)
            settings.setPrivilegedShellEnabled(true)
            advanceUntilIdle()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())

            // Both switches on activates the privileged shell controller.
            settings.setRemoteControlEnabled(true)
            advanceUntilIdle()
            assertTrue(controller.isActive)
            assertTrue(PhoneControlGateState.isPrivilegedShellActive())

            // Disabling privileged shell immediately returns it to dormancy while keeping master on.
            settings.setPrivilegedShellEnabled(false)
            advanceUntilIdle()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())
            assertTrue(PhoneControlGateState.isMasterEnabled())

            // Re-enable both, then close() forces immediate dormancy.
            settings.setPrivilegedShellEnabled(true)
            advanceUntilIdle()
            assertTrue(controller.isActive)
            runtime.close()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())
        } finally {
            runtime.close()
            parentScope.cancel()
        }
    }

    @Test
    fun shellServiceEnforcesCallerUidAndReportsIdentityAndCapabilities() {
        var callerUid = 10456
        var destroyed = false
        val service = PhoneControlShellService(
            allowedUid = 10456,
            callingUidProvider = { callerUid },
            myUidProvider = { ShellHandoff.SHELL_UID },
            myPidProvider = { 4242 },
            onDestroyProcess = { destroyed = true },
        )

        assertArrayEquals(intArrayOf(ShellHandoff.SHELL_UID, 4242), service.identity())
        val caps = PhoneControlShellService.parseCapabilities(service.capabilities())
        assertTrue(PhoneControlShellService.CAPABILITY_SHELL_CHANNEL in caps)
        assertTrue("uid_2000" in caps)

        callerUid = ShellHandoff.SHELL_UID
        assertArrayEquals(intArrayOf(ShellHandoff.SHELL_UID, 4242), service.identity())

        callerUid = 10999
        val threw = try {
            val _ = service.identity()
            false
        } catch (_: SecurityException) {
            true
        }
        assertTrue("unrelated app UID must be rejected", threw)

        callerUid = 10456
        service.destroy()
        assertTrue(destroyed)
    }

    @Test
    fun runtimeDeactivatesPrivilegedShellWhileSafePauseIsActive() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        PrivacySafePauseStore.setPaused(ctx, paused = false)
        val parentScope = CoroutineScope(SupervisorJob() + dispatcher)
        val settings = PhoneToolSettings(ctx, HubScope("priv-safepause-${UUID.randomUUID()}", "gen-1"), parentScope)
        val controller = RecordingPrivilegedShellController()
        val runtime = PhoneControlRuntime(
            context = ctx,
            deviceId = "dev-test",
            settings = settings,
            connection = FakeConnection(),
            transport = null,
            parentScope = parentScope,
            overlayFactory = null,
            privilegedShell = controller,
        )
        try {
            settings.setRemoteControlEnabled(true)
            settings.setPrivilegedShellEnabled(true)
            advanceUntilIdle()
            assertTrue(controller.isActive)
            assertTrue(PhoneControlGateState.isPrivilegedShellActive())

            // Activating Banking Safe Pause must immediately deactivate both master and privileged shell.
            PrivacySafePauseStore.setPaused(ctx, paused = true)
            advanceUntilIdle()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isMasterEnabled())
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())

            // Exiting Safe Pause restores the enabled gate.
            PrivacySafePauseStore.setPaused(ctx, paused = false)
            advanceUntilIdle()
            assertTrue(controller.isActive)
            assertTrue(PhoneControlGateState.isPrivilegedShellActive())
        } finally {
            PrivacySafePauseStore.setPaused(ctx, paused = false)
            runtime.close()
            parentScope.cancel()
        }
    }

    @Test
    fun runtimeKeepsPrivilegedShellDormantInAutomationMode() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val parentScope = CoroutineScope(SupervisorJob() + dispatcher)
        val settings = PhoneToolSettings(ctx, HubScope("priv-auto-${UUID.randomUUID()}", "gen-1"), parentScope)
        val controller = RecordingPrivilegedShellController()
        val runtime = PhoneControlRuntime(
            context = ctx,
            deviceId = "dev-test",
            settings = settings,
            connection = FakeConnection(),
            transport = null,
            parentScope = parentScope,
            automation = true,
            overlayFactory = null,
            privilegedShell = controller,
        )
        try {
            settings.setRemoteControlEnabled(true)
            settings.setPrivilegedShellEnabled(true)
            advanceUntilIdle()
            assertFalse(controller.isActive)
            assertFalse(PhoneControlGateState.isPrivilegedShellActive())
            assertFalse(controller.activeHistory.contains(true))
        } finally {
            runtime.close()
            parentScope.cancel()
        }
    }
}
