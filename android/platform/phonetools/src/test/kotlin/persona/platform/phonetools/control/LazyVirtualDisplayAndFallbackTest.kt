package persona.platform.phonetools.control

import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageInfo
import android.content.pm.ResolveInfo
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.SurfaceTexture
import android.os.Handler
import android.view.Display
import android.view.KeyEvent
import android.view.Surface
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
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.platform.phonetools.PhoneToolSettings
import persona.platform.phonetools.control.shell.IPhoneControlShell
import persona.platform.phonetools.control.shell.PhoneControlShellService
import persona.platform.phonetools.control.shell.PrivilegedShellBackend
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellIdentity
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import persona.platform.phonetools.control.shell.PrivilegedShellUiState
import java.util.UUID

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class LazyVirtualDisplayAndFallbackTest {

    private class FakeShell : IPhoneControlShell.Stub() {
        var nextDisplayId = 20
        var createDisplayOverride: Int? = null
        var startAppResult = PhoneControlShellService.START_OK
        var alive = true
        val createdLabels = mutableListOf<String>()
        val releasedDisplays = mutableListOf<Int>()
        val startedApps = mutableListOf<Pair<Int, String>>()
        val injectedTaps = mutableListOf<Triple<Int, Int, Int>>()
        val injectedStrokes = mutableListOf<Int>()
        val injectedKeys = mutableListOf<Pair<Int, Int>>()
        val injectedTexts = mutableListOf<Pair<Int, String>>()
        val movedToDefaultDisplays = mutableListOf<Int>()
        var moveToDefaultResult = true
        val topPackages = mutableMapOf<Int, String>()
        var releaseAllCount = 0

        override fun identity(): IntArray {
            if (!alive) error("shell dead")
            return intArrayOf(2000, 4321)
        }

        override fun capabilities(): String =
            "shell_channel,virtual_display,display_input,uid_2000"

        override fun releaseAll() {
            releaseAllCount++
            topPackages.clear()
        }

        override fun destroy() {
            releaseAll()
        }

        override fun createDisplay(surface: Surface?, width: Int, height: Int, dpi: Int, label: String?): Int {
            createdLabels += label.orEmpty()
            createDisplayOverride?.let { return it }
            return nextDisplayId++
        }

        override fun releaseDisplay(displayId: Int) {
            releasedDisplays += displayId
            val _ = topPackages.remove(displayId)
        }

        override fun startApp(displayId: Int, packageName: String?): Int {
            startedApps += displayId to packageName.orEmpty()
            if (startAppResult == PhoneControlShellService.START_OK && !packageName.isNullOrBlank()) {
                topPackages[displayId] = packageName
            }
            return startAppResult
        }

        override fun topTaskId(displayId: Int): Int = if (topPackages.containsKey(displayId)) 77 else -1

        override fun topTaskPackage(displayId: Int): String? = topPackages[displayId]

        override fun injectTap(displayId: Int, x: Int, y: Int): Boolean {
            injectedTaps += Triple(displayId, x, y)
            return true
        }

        override fun injectStroke(displayId: Int, xs: IntArray?, ys: IntArray?, times: LongArray?): Boolean {
            injectedStrokes += displayId
            return true
        }

        override fun injectKey(displayId: Int, keyCode: Int): Boolean {
            injectedKeys += displayId to keyCode
            return true
        }

        override fun injectText(displayId: Int, text: String?): Boolean {
            injectedTexts += displayId to text.orEmpty()
            return true
        }

        override fun moveTaskToDefaultDisplay(displayId: Int): Boolean {
            movedToDefaultDisplays += displayId
            return moveToDefaultResult && topPackages.containsKey(displayId)
        }
    }

    private class FakeFrameSurface : VirtualDisplayFrameSurface {
        private val texture = SurfaceTexture(0)
        override val surface: Surface = Surface(texture)
        private var listener: (() -> Unit)? = null
        var pendingFrame: Bitmap? = null
        var closed = false

        override fun setOnFrameAvailable(handler: Handler?, listener: () -> Unit) {
            this.listener = listener
        }

        fun emitFrame(color: Int = Color.GREEN) {
            pendingFrame = Bitmap.createBitmap(32, 64, Bitmap.Config.ARGB_8888).apply { eraseColor(color) }
            listener?.invoke()
        }

        override fun acquireLatestInto(reuse: Bitmap?, bufferHeight: Int): Bitmap? {
            val next = pendingFrame ?: return null
            pendingFrame = null
            return next
        }

        override fun close() {
            closed = true
            surface.release()
            texture.release()
        }
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val currentHello = MutableStateFlow<SocketHello?>(null)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private class ControllablePrivilegedShell(
        private val shell: FakeShell,
    ) : PrivilegedShellController {
        private val _state = MutableStateFlow(PrivilegedShellUiState())
        override val state: StateFlow<PrivilegedShellUiState> = _state.asStateFlow()
        override var isActive: Boolean = false
            private set
        override val isReady: Boolean
            get() = _state.value.isReady
        override val isWirelessPaired: Boolean = true
        override val isLoopbackTcpAuthorized: Boolean = false
        var releaseAllCalls = 0
        var shellAttached = true

        fun markRunning(running: Boolean) {
            shellAttached = running
            _state.value = _state.value.copy(
                active = isActive,
                status = if (isActive && running) PrivilegedShellStatus.Running else PrivilegedShellStatus.NotConfigured,
                backend = if (isActive && running) PrivilegedShellBackend.BuiltinWirelessAdb.wireName else PrivilegedShellBackend.None.wireName,
            )
        }

        override fun setActive(active: Boolean) {
            isActive = active
            _state.value = _state.value.copy(
                active = active,
                status = if (active && shellAttached) PrivilegedShellStatus.Running else PrivilegedShellStatus.NotConfigured,
                backend = if (active && shellAttached) PrivilegedShellBackend.BuiltinWirelessAdb.wireName else PrivilegedShellBackend.None.wireName,
            )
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
        override fun activeShell(): IPhoneControlShell? = if (isActive && shellAttached) shell else null
        override fun releaseAllDisplays() {
            releaseAllCalls++
            shell.releaseAll()
        }
    }

    @After
    fun tearDown() {
        PhoneControlAccessibilityService.setInstanceForTest(null)
        PrivacySafePauseStore.setPaused(ApplicationProvider.getApplicationContext(), paused = false)
        PhoneControlGateState.resetForShutdown()
        Dispatchers.resetMain()
    }

    private fun registerTestApp(context: Context, packageName: String, label: String = "Test App") {
        val shadowPm = shadowOf(context.packageManager)
        val pkgInfo = PackageInfo().apply { this.packageName = packageName }
        shadowPm.installPackage(pkgInfo)
        val resolveInfo = ResolveInfo().apply {
            activityInfo = ActivityInfo().apply {
                this.packageName = packageName
                this.name = "$packageName.MainActivity"
            }
            nonLocalizedLabel = label
        }
        val launchIntent = Intent(Intent.ACTION_MAIN).apply {
            addCategory(Intent.CATEGORY_LAUNCHER)
            setPackage(packageName)
        }
        shadowPm.addResolveInfoForIntent(launchIntent, resolveInfo)
    }

    private fun bindTestAccessibilityService(): PhoneControlAccessibilityService {
        val service = Robolectric.setupService(PhoneControlAccessibilityService::class.java)
        PhoneControlAccessibilityService.setInstanceForTest(service)
        return service
    }

    @Test
    fun virtualDisplayStaysStrictlyDormantWhenAnyGateBlocksCreation() {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val shell = FakeShell()
        var master = false
        var privActive = true
        var safePaused = false
        var a11yReady = true
        var surfaceFactoryCalls = 0

        val vd = PhoneControlVirtualDisplay(
            context = ctx,
            shellProvider = { shell },
            masterEnabledProvider = { master },
            privilegedShellActiveProvider = { privActive },
            safePausedProvider = { safePaused },
            accessibilityReadyProvider = { a11yReady },
            frameSurfaceFactory = { _, _ ->
                surfaceFactoryCalls++
                FakeFrameSurface()
            },
        )

        // Zero allocation on construction.
        assertFalse(vd.hasAllocatedResources)
        assertFalse(vd.isActive)

        // Gate 1: master remote control off.
        assertNull(vd.ensureCreated())
        assertEquals(0, surfaceFactoryCalls)
        assertTrue(shell.createdLabels.isEmpty())

        // Gate 2: privileged shell off.
        master = true
        privActive = false
        assertNull(vd.ensureCreated())
        assertEquals(0, surfaceFactoryCalls)

        // Gate 3: accessibility unavailable.
        privActive = true
        a11yReady = false
        assertNull(vd.ensureCreated())
        assertEquals(0, surfaceFactoryCalls)

        // Gate 4: Banking Safe Pause active.
        a11yReady = true
        safePaused = true
        assertNull(vd.ensureCreated())
        assertEquals(0, surfaceFactoryCalls)
        assertFalse(vd.hasAllocatedResources)

        // All gates open -> creates lazily on demand and cleans up on release.
        safePaused = false
        val id = vd.ensureCreated()
        assertEquals(20, id)
        assertTrue(vd.isActive)
        assertTrue(vd.hasAllocatedResources)
        assertEquals(1, surfaceFactoryCalls)
        assertEquals(1, shell.createdLabels.size)

        vd.release()
        assertFalse(vd.isActive)
        assertFalse(vd.hasAllocatedResources)
        assertEquals(listOf(20), shell.releasedDisplays)
    }

    @Test
    fun launchAppFallsBackCleanlyToForegroundWhenUnconfiguredOrCreationFailsOrInUseOnMain() = runTest {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val pkg = "com.example.fallbackapp"
        registerTestApp(ctx, pkg)
        val a11y = bindTestAccessibilityService()

        // Case 1: no privileged shell -> foreground launch with zero errors.
        val vdNoShell = PhoneControlVirtualDisplay(
            context = ctx,
            shellProvider = { null },
            masterEnabledProvider = { true },
            privilegedShellActiveProvider = { true },
            safePausedProvider = { false },
            accessibilityReadyProvider = { true },
            frameSurfaceFactory = { _, _ -> FakeFrameSurface() },
        )
        val controllerNoShell = AndroidScreenController(
            context = ctx,
            notifications = NotificationBuffer(),
            serviceProvider = { a11y },
            virtualDisplay = vdNoShell,
            shellProvider = { null },
            actionSettleMs = 0L,
            launchSettleMs = 0L,
        )
        val res1 = controllerNoShell.launchApp(pkg)
        assertTrue("expected foreground launch Ok, got $res1", res1 is ActionOutcome.Ok)
        assertFalse(controllerNoShell.isUsingVirtualDisplay())
        assertFalse(vdNoShell.hasAllocatedResources)

        // Case 2: shell createDisplay fails (-1) -> releases local surface/thread and falls back to foreground.
        val failingShell = FakeShell().apply { createDisplayOverride = -1 }
        lateinit var failingSurface: FakeFrameSurface
        val vdFailCreate = PhoneControlVirtualDisplay(
            context = ctx,
            shellProvider = { failingShell },
            masterEnabledProvider = { true },
            privilegedShellActiveProvider = { true },
            safePausedProvider = { false },
            accessibilityReadyProvider = { true },
            frameSurfaceFactory = { _, _ -> FakeFrameSurface().also { failingSurface = it } },
        )
        val controllerFailCreate = AndroidScreenController(
            context = ctx,
            notifications = NotificationBuffer(),
            serviceProvider = { a11y },
            virtualDisplay = vdFailCreate,
            shellProvider = { failingShell },
            actionSettleMs = 0L,
            launchSettleMs = 0L,
        )
        val res2 = controllerFailCreate.launchApp(pkg)
        assertTrue("expected foreground fallback Ok, got $res2", res2 is ActionOutcome.Ok)
        assertFalse(controllerFailCreate.isUsingVirtualDisplay())
        assertTrue(failingSurface.closed)
        assertFalse(vdFailCreate.hasAllocatedResources)

        // Case 3: app is already open on main screen -> destroys empty virtual display & falls back to foreground.
        val busyMainShell = FakeShell().apply { startAppResult = PhoneControlShellService.START_IN_USE_ON_MAIN }
        val vdBusyMain = PhoneControlVirtualDisplay(
            context = ctx,
            shellProvider = { busyMainShell },
            masterEnabledProvider = { true },
            privilegedShellActiveProvider = { true },
            safePausedProvider = { false },
            accessibilityReadyProvider = { true },
            frameSurfaceFactory = { _, _ -> FakeFrameSurface() },
        )
        val controllerBusyMain = AndroidScreenController(
            context = ctx,
            notifications = NotificationBuffer(),
            serviceProvider = { a11y },
            virtualDisplay = vdBusyMain,
            shellProvider = { busyMainShell },
            actionSettleMs = 0L,
            launchSettleMs = 0L,
        )
        val res3 = controllerBusyMain.launchApp(pkg)
        assertTrue("expected foreground fallback Ok, got $res3", res3 is ActionOutcome.Ok)
        assertFalse(controllerBusyMain.isUsingVirtualDisplay())
        assertFalse(vdBusyMain.isActive)
        assertEquals(listOf(20), busyMainShell.releasedDisplays)
    }

    @Test
    fun privilegedVirtualDisplayRoutesLaunchInputFrameAndGuardsMainHome() = runTest {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val pkg = "com.example.bgapp"
        registerTestApp(ctx, pkg)
        val a11y = bindTestAccessibilityService()
        val shell = FakeShell()
        lateinit var fakeSurface: FakeFrameSurface
        val vd = PhoneControlVirtualDisplay(
            context = ctx,
            shellProvider = { shell },
            masterEnabledProvider = { true },
            privilegedShellActiveProvider = { true },
            safePausedProvider = { false },
            accessibilityReadyProvider = { true },
            displayGeometryProvider = { Triple(1080, 2400, 420) },
            frameSurfaceFactory = { _, _ -> FakeFrameSurface().also { fakeSurface = it } },
            displayRotationProvider = { Surface.ROTATION_0 },
            frameMinIntervalMs = 0L,
        )
        val controller = AndroidScreenController(
            context = ctx,
            notifications = NotificationBuffer(),
            serviceProvider = { a11y },
            virtualDisplay = vd,
            shellProvider = { shell },
            actionSettleMs = 0L,
            launchSettleMs = 0L,
            emptyTreeRetryDelayMs = 0L,
            virtualFrameRetryDelayMs = 0L,
        )

        val launch = controller.launchApp(pkg)
        assertTrue(launch is ActionOutcome.Ok)
        assertTrue(controller.isUsingVirtualDisplay())
        assertEquals(20, vd.displayId.value)
        assertEquals(listOf(20 to pkg), shell.startedApps)

        // Emit frame and verify JPEG capture succeeds without falling back to foreground display.
        fakeSurface.emitFrame(Color.CYAN)
        val jpeg = vd.latestFrameJpeg(maxEdge = 320, quality = 70)
        assertNotNull(jpeg?.payload)
        assertTrue((jpeg?.payload?.bytes ?: 0) > 0)

        // Input actions route to shell on virtual display id 20.
        assertTrue(controller.tapXY(120, 240) is ActionOutcome.Ok)
        assertEquals(listOf(Triple(20, 120, 240)), shell.injectedTaps)

        assertTrue(controller.swipe(100, 500, 100, 100, 200L) is ActionOutcome.Ok)
        assertEquals(listOf(20), shell.injectedStrokes)

        assertTrue(controller.pressBack() is ActionOutcome.Ok)
        assertEquals(listOf(20 to KeyEvent.KEYCODE_BACK), shell.injectedKeys)

        // Home and Recents stay guarded so user's main screen is untouched.
        val home = controller.pressHome()
        assertTrue(home is ActionOutcome.Ok && !home.uiChanged)
        val recents = controller.pressRecents()
        assertTrue(recents is ActionOutcome.Ok && !recents.uiChanged)

        // Deterministic release clears virtual display and resets to default display.
        controller.releaseVirtualDisplay()
        assertFalse(controller.isUsingVirtualDisplay())
        assertFalse(vd.isActive)
        assertFalse(vd.hasAllocatedResources)
        assertTrue(fakeSurface.closed)
        assertEquals(listOf(20), shell.releasedDisplays)
    }

    @Test
    fun executorReleasesVirtualDisplayOnSessionTerminalStopAndResetAndReportsFlag() = runTest {
        var releaseCalls = 0
        var virtualActive = true
        val fakePort = object : ScreenPort {
            override suspend fun captureSnapshot(
                includeScreenshot: Boolean,
                screenshotMaxEdge: Int,
                screenshotQuality: Int,
            ): ScreenSnapshot = ScreenSnapshot(
                snapshotId = "snap_vd",
                displayId = if (virtualActive) 20 else Display.DEFAULT_DISPLAY,
                width = 1080,
                height = 2400,
                topPackage = "com.example.bgapp",
                elements = emptyList(),
                visibleTexts = listOf("Ready"),
                hasPasswordField = false,
                uiHash = 42L,
                usingVirtualDisplay = virtualActive,
            )

            override suspend fun tapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
            override suspend fun tapXY(x: Int, y: Int) = ActionOutcome.Ok("ok")
            override suspend fun doubleTapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
            override suspend fun longPressRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
            override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long) = ActionOutcome.Ok("ok")
            override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean) = ActionOutcome.Ok("ok")
            override suspend fun inputText(
                ref: String?,
                snapshotId: String?,
                text: String,
                clearFirst: Boolean,
                authorize: (ActionRiskContext) -> Boolean,
            ) = ActionOutcome.Ok("ok")
            override suspend fun pressBack() = ActionOutcome.Ok("ok")
            override suspend fun pressHome() = ActionOutcome.Ok("ok")
            override suspend fun pressRecents() = ActionOutcome.Ok("ok")
            override suspend fun launchApp(packageOrName: String) = ActionOutcome.Ok("ok")
            override suspend fun listLaunchableApps(): List<LaunchableApp> = emptyList()
            override suspend fun findLatestOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?): ExtractedOtp? = null
            override suspend fun consumeOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?, consume: Boolean): ExtractedOtp? = null
            override suspend fun fillVerificationCode(
                ref: String?,
                snapshotId: String?,
                otpId: String?,
                appHint: String?,
                sinceMs: Long,
                clearFirst: Boolean,
            ) = ActionOutcome.Ok("ok")
            override suspend fun waitMs(ms: Long) = Unit
            override fun releaseVirtualDisplay() {
                releaseCalls++
                virtualActive = false
            }
            override fun isUsingVirtualDisplay(): Boolean = virtualActive
        }

        val executor = PhoneControlExecutor(
            screenFactory = { fakePort },
            masterEnabledProvider = { true },
            safetyPolicyProvider = { SafetyGateConfig() },
            deviceStateProvider = DeviceControlStateProvider {
                DeviceControlSnapshot(
                    masterEnabled = true,
                    interactive = true,
                    keyguardShowing = false,
                    deviceLocked = false,
                    secure = false,
                    helperAvailable = true,
                    userUnlocked = true,
                    permissions = PhoneControlPermissions(accessibility = true),
                )
            },
        )

        val obs = executor.execute(
            PhoneControlCall(
                callId = "c1",
                idempotencyKey = "",
                op = "observe",
                deadlineMs = 5_000L,
                args = buildJsonObject { put("task_id", "task-1") },
            ),
        )
        assertTrue(obs.ok)
        assertTrue(obs.result!!["using_virtual_display"]!!.jsonPrimitive.boolean)

        // Terminal session status `done` releases virtual display deterministically.
        val done = executor.execute(
            PhoneControlCall(
                callId = "c2",
                idempotencyKey = "",
                op = "session",
                deadlineMs = 5_000L,
                args = buildJsonObject {
                    put("task_id", "task-1")
                    put("status", "done")
                },
            ),
        )
        assertTrue(done.ok)
        assertEquals(1, releaseCalls)

        // Emergency stop from phone also releases virtual display.
        virtualActive = true
        val _ = executor.execute(
            PhoneControlCall(
                callId = "c3",
                idempotencyKey = "",
                op = "session",
                deadlineMs = 5_000L,
                args = buildJsonObject {
                    put("task_id", "task-2")
                    put("status", "running")
                },
            ),
        )
        assertTrue(executor.stopFromPhone())
        assertEquals(2, releaseCalls)

        // resetSession releases virtual display too.
        executor.resetSession()
        assertEquals(3, releaseCalls)
    }

    @Test
    fun runtimeDeterministicallyReleasesVirtualDisplayOnSafePauseToggleOffShellDropAndClose() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val a11y = bindTestAccessibilityService()
        val scope = CoroutineScope(SupervisorJob() + dispatcher)
        val settings = PhoneToolSettings(ctx, HubScope("test-${UUID.randomUUID()}", "gen-1"), scope)
        val shell = FakeShell()
        val controller = ControllablePrivilegedShell(shell)
        val runtime = PhoneControlRuntime(
            context = ctx,
            deviceId = "device-test",
            settings = settings,
            connection = FakeConnection(),
            transport = null,
            parentScope = scope,
            overlayFactory = null,
            privilegedShell = controller,
        )
        try {
            advanceUntilIdle()
            // Dormant by default: zero virtual display resources allocated.
            assertFalse(runtime.virtualDisplay.isActive)
            assertFalse(runtime.virtualDisplay.hasAllocatedResources)

            settings.setRemoteControlEnabled(true)
            settings.setPrivilegedShellEnabled(true)
            advanceUntilIdle()
            assertTrue(controller.isActive)

            // Manually trigger lazy creation through runtime's virtualDisplay and verify Safe Pause releases it.
            // (Use a fresh runtime-like virtualDisplay check for frame surface since Robolectric ImageReader works too.)
            val createdId = runtime.virtualDisplay.ensureCreated()
            assertNotNull(createdId)
            assertTrue(runtime.virtualDisplay.isActive)

            // Safe Pause activates -> virtual display immediately released and shell releaseAll invoked.
            PrivacySafePauseStore.setPaused(ctx, paused = true)
            advanceUntilIdle()
            assertFalse(runtime.virtualDisplay.isActive)
            assertFalse(runtime.virtualDisplay.hasAllocatedResources)
            assertTrue(controller.releaseAllCalls >= 1)
            assertTrue(shell.releasedDisplays.contains(createdId))

            // Resume Safe Pause -> recreate -> shell disconnects -> virtual display cleaned up.
            PrivacySafePauseStore.setPaused(ctx, paused = false)
            advanceUntilIdle()
            val secondId = runtime.virtualDisplay.ensureCreated()
            assertNotNull(secondId)
            assertTrue(runtime.virtualDisplay.isActive)

            controller.markRunning(false)
            advanceUntilIdle()
            assertFalse(runtime.virtualDisplay.isActive)
            assertFalse(runtime.virtualDisplay.hasAllocatedResources)

            // Re-enable shell -> recreate -> accessibility unbinds -> virtual display cleaned up.
            controller.markRunning(true)
            advanceUntilIdle()
            val thirdId = runtime.virtualDisplay.ensureCreated()
            assertNotNull(thirdId)
            assertTrue(runtime.virtualDisplay.isActive)

            PhoneControlAccessibilityService.setInstanceForTest(null)
            advanceUntilIdle()
            assertFalse(runtime.virtualDisplay.isActive)
            assertFalse(runtime.virtualDisplay.hasAllocatedResources)

            // Re-bind accessibility -> recreate -> runtime close -> cleaned up.
            PhoneControlAccessibilityService.setInstanceForTest(a11y)
            advanceUntilIdle()
            val fourthId = runtime.virtualDisplay.ensureCreated()
            assertNotNull(fourthId)
            assertTrue(runtime.virtualDisplay.isActive)

            runtime.close()
            assertFalse(runtime.virtualDisplay.isActive)
            assertFalse(runtime.virtualDisplay.hasAllocatedResources)
            assertTrue(shell.releasedDisplays.contains(fourthId))
        } finally {
            runtime.close()
            scope.cancel()
        }
    }
}
