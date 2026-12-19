package persona.platform.phonetools.control

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.SurfaceTexture
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.MotionEvent
import android.view.Surface
import android.view.View
import android.view.WindowManager
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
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
import persona.platform.phonetools.control.shell.IPhoneControlShell
import persona.platform.phonetools.control.shell.PhoneControlShellService
import persona.platform.phonetools.control.shell.PrivilegedShellBackend
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellIdentity
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import persona.platform.phonetools.control.shell.PrivilegedShellUiState

/**
 * Verifies PR-3 background mini-screen preview overlay and foreground handoff:
 * - Strictly dormant (zero windows, zero thumbnail frames) when remote control is off, Safe Pause
 *   is active, or a task runs on the foreground accessibility path (`usingVirtualDisplay == false`).
 * - Renders live upright thumbnails and protected-screen fallback while `usingVirtualDisplay == true`,
 *   supports collapse/expand between card and edge pill, clamps drag positions and snaps to left/right
 *   safe edges, and avoids overlapping the foreground [TaskStatusOverlay].
 * - Take over moves the virtual-display task to `Display.DEFAULT_DISPLAY`, deterministically closes
 *   the preview overlay and destroys the virtual display (0 leaks), and hands control cleanly to the
 *   foreground [TaskStatusOverlay].
 * - Stop, terminal session status, Safe Pause, and runtime close deterministically detach the preview
 *   overlay and release the virtual display with 0 leaks.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class VirtualDisplayPreviewAndHandoffTest {

    private val context: Context = ApplicationProvider.getApplicationContext()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    private class FakeShell : IPhoneControlShell.Stub() {
        var nextDisplayId = 42
        val releasedDisplays = mutableListOf<Int>()
        val movedDisplays = mutableListOf<Int>()
        val topPackages = mutableMapOf<Int, String>()
        var moveResult = true
        var releaseAllCalls = 0

        override fun identity(): IntArray = intArrayOf(2000, 9001)
        override fun capabilities(): String = "shell_channel,virtual_display,display_input,task_handoff,uid_2000"
        override fun releaseAll() {
            releaseAllCalls++
            topPackages.clear()
        }
        override fun destroy() = releaseAll()
        override fun createDisplay(surface: Surface?, width: Int, height: Int, dpi: Int, label: String?): Int =
            nextDisplayId++
        override fun releaseDisplay(displayId: Int) {
            releasedDisplays += displayId
            val _ = topPackages.remove(displayId)
        }
        override fun startApp(displayId: Int, packageName: String?): Int {
            if (!packageName.isNullOrBlank()) topPackages[displayId] = packageName
            return PhoneControlShellService.START_OK
        }
        override fun topTaskId(displayId: Int): Int = if (topPackages.containsKey(displayId)) 500 + displayId else -1
        override fun topTaskPackage(displayId: Int): String? = topPackages[displayId]
        override fun injectTap(displayId: Int, x: Int, y: Int): Boolean = true
        override fun injectStroke(displayId: Int, xs: IntArray?, ys: IntArray?, times: LongArray?): Boolean = true
        override fun injectKey(displayId: Int, keyCode: Int): Boolean = true
        override fun injectText(displayId: Int, text: String?): Boolean = true
        override fun moveTaskToDefaultDisplay(displayId: Int): Boolean {
            movedDisplays += displayId
            return moveResult && topPackages.containsKey(displayId)
        }
    }

    private class FakeFrameSurface : VirtualDisplayFrameSurface {
        private val texture = SurfaceTexture(0)
        override val surface: Surface = Surface(texture)
        private var listener: (() -> Unit)? = null
        var pendingFrame: Bitmap? = null

        override fun setOnFrameAvailable(handler: Handler?, listener: () -> Unit) {
            this.listener = listener
        }

        fun emitColor(color: Int) {
            pendingFrame = Bitmap.createBitmap(64, 128, Bitmap.Config.ARGB_8888).apply { eraseColor(color) }
            listener?.invoke()
        }

        override fun acquireLatestInto(reuse: Bitmap?, bufferHeight: Int): Bitmap? {
            val frame = pendingFrame ?: return null
            pendingFrame = null
            return frame
        }

        override fun close() {
            listener = null
            surface.release()
            texture.release()
        }
    }

    private class FakePrivilegedController(private val shell: FakeShell) : PrivilegedShellController {
        private val _state = MutableStateFlow(PrivilegedShellUiState())
        override val state: StateFlow<PrivilegedShellUiState> = _state.asStateFlow()
        override var isActive: Boolean = false
            private set
        override var isReady: Boolean = false
            private set
        override val isWirelessPaired: Boolean = true
        override val isLoopbackTcpAuthorized: Boolean = false
        var releaseAllDisplaysCalls = 0

        override fun setActive(active: Boolean) {
            isActive = active
            isReady = active
            _state.value = if (active) {
                PrivilegedShellUiState(
                    active = true,
                    status = PrivilegedShellStatus.Running,
                    backend = PrivilegedShellBackend.BuiltinWirelessAdb.wireName,
                    wirelessPaired = true,
                )
            } else {
                PrivilegedShellUiState(active = false, status = PrivilegedShellStatus.NotConfigured)
            }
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
        override fun activeShell(): IPhoneControlShell? = if (isActive) shell else null
        override fun releaseAllDisplays() {
            releaseAllDisplaysCalls++
            shell.releaseAll()
        }
    }

    private class FakeScreenPort(
        private val onBringToForeground: () -> Boolean = { true },
        private val onRelease: () -> Unit = {},
    ) : ScreenPort {
        var virtualActive = false
        var bringToForegroundCalls = 0
        var releaseCalls = 0

        override fun isUsingVirtualDisplay(): Boolean = virtualActive

        override fun bringVirtualTaskToForeground(): Boolean {
            bringToForegroundCalls++
            val moved = onBringToForeground()
            virtualActive = false
            releaseVirtualDisplay()
            return moved
        }

        override fun releaseVirtualDisplay() {
            releaseCalls++
            virtualActive = false
            onRelease()
        }

        override suspend fun captureSnapshot(includeScreenshot: Boolean, screenshotMaxEdge: Int, screenshotQuality: Int) =
            ScreenSnapshot(
                snapshotId = "s1",
                displayId = if (virtualActive) 42 else 0,
                width = 1080,
                height = 2340,
                topPackage = "com.example.shop",
                elements = emptyList(),
                visibleTexts = emptyList(),
                hasPasswordField = false,
                uiHash = 1L,
                usingVirtualDisplay = virtualActive,
            )

        override suspend fun tapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun tapXY(x: Int, y: Int) = ActionOutcome.Ok("ok")
        override suspend fun doubleTapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun longPressRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long) = ActionOutcome.Ok("ok")
        override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean) = ActionOutcome.Ok("ok")
        override suspend fun inputText(ref: String?, snapshotId: String?, text: String, clearFirst: Boolean, authorize: (ActionRiskContext) -> Boolean) =
            ActionOutcome.Ok("ok")
        override suspend fun pressBack() = ActionOutcome.Ok("ok")
        override suspend fun pressHome() = ActionOutcome.Ok("ok")
        override suspend fun pressRecents() = ActionOutcome.Ok("ok")
        override suspend fun launchApp(packageOrName: String) = ActionOutcome.Ok("ok")
        override suspend fun listLaunchableApps(): List<LaunchableApp> = emptyList()
        override suspend fun findLatestOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?): ExtractedOtp? = null
        override suspend fun consumeOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?, consume: Boolean): ExtractedOtp? = null
        override suspend fun fillVerificationCode(ref: String?, snapshotId: String?, otpId: String?, appHint: String?, sinceMs: Long, clearFirst: Boolean) =
            ActionOutcome.Ok("ok")
        override suspend fun waitMs(ms: Long) = Unit
    }

    private class FakeHubConnection : HubConnection {
        override val state: StateFlow<ConnectionState> = MutableStateFlow(ConnectionState.Online)
        override val currentHello: StateFlow<SocketHello?> = MutableStateFlow(null)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private class FakeRelayTransport : DeviceRelayTransport {
        override fun register(registration: DeviceRelayChannelRegistration): Boolean = true
        override fun unregister(channel: String): Boolean = true
        override fun result(channel: String, callId: String, result: DeviceRelayResult): Boolean = true
        override fun callsFor(channel: String): Flow<DeviceRelayCall> = emptyFlow()
        override fun cancelsFor(channel: String): Flow<DeviceRelayCancel> = emptyFlow()
        override fun discardPending(channel: String) = Unit
    }

    @Before
    fun setUp() {
        PrivacySafePauseStore.setPaused(context, false)
        PhoneControlGateState.resetForShutdown()
    }

    @After
    fun tearDown() {
        PrivacySafePauseStore.setPaused(context, false)
        PhoneControlGateState.resetForShutdown()
        scope.cancel()
    }

    private fun idle() = shadowOf(Looper.getMainLooper()).idle()

    private fun runningSummary(step: Int = 3, summary: String = "Checking cart") =
        OverlayTaskSummary(taskId = "task-1", status = "running", step = step, summary = summary, active = true)

    @Test
    fun previewOverlayStaysDormantUnlessVirtualDisplayAndGatesAreActive() {
        val pressed = mutableListOf<String>()
        val visibilityEvents = mutableListOf<Boolean>()
        val preview = VirtualDisplayPreviewOverlay(
            context = context,
            actions = object : VirtualDisplayPreviewActions {
                override fun onTakeOver() { val _ = pressed.add("take_over") }
                override fun onStop() { val _ = pressed.add("stop") }
            },
            accessibilityHost = { context },
            canDrawOverlays = { false },
            onVisibilityChanged = { visibilityEvents += it },
        )

        // Foreground accessibility task: preview overlay remains 100% dormant.
        assertFalse(preview.update(runningSummary(), usingVirtualDisplay = false, gateAllowed = true))
        idle()
        assertFalse(preview.isShowing)
        assertNull(preview.currentView)

        // Gate off / Safe Pause: preview overlay remains 100% dormant even if virtual display flag is true.
        assertFalse(preview.update(runningSummary(), usingVirtualDisplay = true, gateAllowed = false))
        idle()
        assertFalse(preview.isShowing)

        // Taken over or terminal summary: preview overlay remains dormant.
        assertFalse(preview.update(runningSummary().copy(takenOver = true), usingVirtualDisplay = true, gateAllowed = true))
        assertFalse(preview.update(runningSummary().copy(active = false), usingVirtualDisplay = true, gateAllowed = true))
        idle()
        assertFalse(preview.isShowing)
        assertTrue(visibilityEvents.isEmpty())

        // Frame updates while dormant are strict no-ops.
        val bmp = Bitmap.createBitmap(32, 64, Bitmap.Config.ARGB_8888).apply { eraseColor(Color.CYAN) }
        preview.updateFrame(bmp, protectedFrame = false)
        idle()
        assertFalse(preview.isShowing)

        preview.close()
        idle()
    }

    @Test
    fun previewOverlayDisplaysThumbnailCollapsesExpandsDragsAndForwardsActions() {
        val pressed = mutableListOf<String>()
        val preview = VirtualDisplayPreviewOverlay(
            context = context,
            actions = object : VirtualDisplayPreviewActions {
                override fun onTakeOver() { val _ = pressed.add("take_over") }
                override fun onStop() { val _ = pressed.add("stop") }
            },
            accessibilityHost = { context },
            canDrawOverlays = { false },
        )

        assertTrue(preview.update(runningSummary(step = 5, summary = "Opening store"), usingVirtualDisplay = true, gateAllowed = true))
        idle()
        assertTrue(preview.isShowing)
        val params = preview.currentParams!!
        assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, params.type)
        assertEquals(VirtualDisplayPreviewOverlay.WINDOW_TITLE, params.title)
        assertTrue(params.flags and WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE != 0)

        val view = preview.currentView!!
        assertFalse("starts expanded to preview card", view.isCollapsed)
        assertEquals("Background · Step 5", view.titleText.toString())
        assertEquals("Opening store", view.summaryText.toString())
        assertFalse(view.hasDisplayedBitmap)

        // Live thumbnail replaces placeholder; protected content switches to protected hint.
        val bmp = Bitmap.createBitmap(64, 128, Bitmap.Config.ARGB_8888).apply { eraseColor(Color.BLUE) }
        preview.updateFrame(bmp, protectedFrame = false)
        idle()
        assertTrue(view.hasDisplayedBitmap)

        preview.updateFrame(null, protectedFrame = true)
        idle()
        assertFalse(view.hasDisplayedBitmap)
        assertTrue(view.placeholderMessage.toString().contains("Protected"))

        // Clicking header collapses to compact edge pill and clicking again expands back.
        val header = view.findViewWithTag<View>(VirtualDisplayPreviewOverlay.TAG_HEADER)
        assertNotNull(header)
        assertTrue(header.performClick())
        idle()
        assertTrue(view.isCollapsed)

        // waiting_on_phone automatically expands even when previously collapsed by the user.
        assertTrue(
            preview.update(
                runningSummary(step = 6, summary = "Approve payment").copy(status = "waiting_on_phone", waitingOnPhone = true),
                usingVirtualDisplay = true,
                gateAllowed = true,
            ),
        )
        idle()
        assertFalse(view.isCollapsed)
        assertEquals("Needs you · Step 6", view.titleText.toString())

        // Action buttons stay single-line and forward Take over / Stop.
        val takeOverBtn = view.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_TAKE_OVER)
        val stopBtn = view.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_STOP)
        assertEquals(1, takeOverBtn.maxLines)
        assertEquals(1, stopBtn.maxLines)
        assertTrue(takeOverBtn.performClick())
        assertTrue(stopBtn.performClick())
        assertEquals(listOf("take_over", "stop"), pressed)

        // Dragging clamps inside safe bounds and snaps to left/right edge on ACTION_UP.
        val now = SystemClock.uptimeMillis()
        val down = MotionEvent.obtain(now, now, MotionEvent.ACTION_DOWN, 700f, 300f, 0)
        val move = MotionEvent.obtain(now, now + 40, MotionEvent.ACTION_MOVE, 100f, 500f, 0)
        val up = MotionEvent.obtain(now, now + 80, MotionEvent.ACTION_UP, 100f, 500f, 0)
        try {
            assertTrue(header.dispatchTouchEvent(down))
            assertTrue(header.dispatchTouchEvent(move))
            assertTrue(header.dispatchTouchEvent(up))
        } finally {
            down.recycle()
            move.recycle()
            up.recycle()
        }
        idle()
        val edgeMargin = context.resources.getDimensionPixelSize(persona.platform.phonetools.R.dimen.phonetools_vpreview_margin_edge)
        assertEquals("dragged to left half snaps to left safe edge", edgeMargin, preview.currentParams!!.x)

        preview.close()
        idle()
        assertFalse(preview.isShowing)
    }

    @Test
    fun geometryClampsBoundsAndSnapsToNearestHorizontalEdge() {
        val (x1, y1) = VirtualDisplayPreviewGeometry.clampPosition(
            x = -50,
            y = -20,
            viewWidth = 300,
            viewHeight = 400,
            screenWidth = 1080,
            screenHeight = 2340,
            edgeMargin = 16,
            minTop = 48,
            bottomMargin = 180,
        )
        assertEquals(16, x1)
        assertEquals(48, y1)

        val (x2, y2) = VirtualDisplayPreviewGeometry.clampPosition(
            x = 2000,
            y = 5000,
            viewWidth = 300,
            viewHeight = 400,
            screenWidth = 1080,
            screenHeight = 2340,
            edgeMargin = 16,
            minTop = 48,
            bottomMargin = 180,
        )
        assertEquals(1080 - 300 - 16, x2)
        assertEquals(2340 - 400 - 180, y2)

        val (leftX, isRightLeft) = VirtualDisplayPreviewGeometry.snapEdgeX(100, 300, 1080, 16)
        assertEquals(16, leftX)
        assertFalse(isRightLeft)

        val (rightX, isRightRight) = VirtualDisplayPreviewGeometry.snapEdgeX(600, 300, 1080, 16)
        assertEquals(1080 - 300 - 16, rightX)
        assertTrue(isRightRight)
    }

    @Test
    fun virtualDisplayEmitsThumbnailsOnlyWhenPreviewEnabledAndDetectsProtectedFrames() {
        val shell = FakeShell()
        val surface = FakeFrameSurface()
        val vd = PhoneControlVirtualDisplay(
            context = context,
            shellProvider = { shell },
            masterEnabledProvider = { true },
            privilegedShellActiveProvider = { true },
            safePausedProvider = { false },
            accessibilityReadyProvider = { true },
            displayGeometryProvider = { Triple(720, 1280, 320) },
            frameSurfaceFactory = { _, _ -> surface },
            frameMinIntervalMs = 0L,
        )

        val id = vd.ensureCreated()
        assertNotNull(id)
        // Preview disabled by default: frames stay zero-overhead (no preview bitmap allocated).
        surface.emitColor(Color.GREEN)
        assertNull(vd.previewFrames.value)
        assertFalse(vd.previewProtected.value)

        // Enabling preview immediately publishes an upright thumbnail from the cached frame.
        vd.setPreviewEnabled(true)
        val firstThumb = vd.previewFrames.value
        assertNotNull(firstThumb)
        assertTrue(firstThumb!!.width <= PhoneControlVirtualDisplay.PREVIEW_MAX_WIDTH_PX)
        assertFalse(vd.previewProtected.value)

        // Consecutive all-black frames mark preview as protected (FLAG_SECURE).
        surface.emitColor(Color.BLACK)
        surface.emitColor(Color.BLACK)
        assertTrue(vd.previewProtected.value)

        // Non-black frame clears protected flag.
        surface.emitColor(Color.RED)
        assertFalse(vd.previewProtected.value)

        // Disabling preview clears cached preview state cleanly.
        vd.setPreviewEnabled(false)
        assertNull(vd.previewFrames.value)
        assertFalse(vd.previewProtected.value)

        // Handoff delegates to AIDL transaction 14 on the active display.
        shell.startApp(id!!, "com.example.shop")
        assertTrue(vd.moveTopTaskToDefaultDisplay())
        assertEquals(listOf(id), shell.movedDisplays)

        vd.release()
        assertFalse(vd.isActive)
        assertFalse(vd.hasAllocatedResources)
    }

    @Test
    fun runtimeCoordinatesPreviewOverlayForegroundOverlayHandoffStopAndSafePause() = runBlocking {
        val shell = FakeShell()
        val controller = FakePrivilegedController(shell)
        val settings = PhoneToolSettings(context, HubScope("vpreview-runtime", "one"), scope)
        settings.setRemoteControlEnabled(true)
        settings.setPrivilegedShellEnabled(true)
        withTimeout(5_000L) {
            settings.remoteControlEnabled.first { it }
            settings.privilegedShellEnabled.first { it }
        }

        val fakeScreen = FakeScreenPort(
            onBringToForeground = { shell.moveTaskToDefaultDisplay(42) },
        )
        lateinit var fgOverlay: TaskStatusOverlay
        lateinit var bgPreview: VirtualDisplayPreviewOverlay

        val runtime = PhoneControlRuntime(
            context = context,
            deviceId = "dev-1",
            settings = settings,
            connection = FakeHubConnection(),
            transport = FakeRelayTransport(),
            parentScope = scope,
            screenFactoryOverride = { fakeScreen },
            deviceStateProviderOverride = DeviceControlStateProvider {
                DeviceControlSnapshot(
                    masterEnabled = settings.remoteControlEnabled.value && !PrivacySafePauseStore.paused.value,
                    interactive = true,
                    keyguardShowing = false,
                    deviceLocked = false,
                    secure = true,
                    helperAvailable = true,
                    userUnlocked = true,
                    permissions = PhoneControlPermissions(accessibility = true, batteryOptimizationIgnored = true),
                    safetyPolicy = SafetyGateConfig(),
                )
            },
            overlayFactory = { actions ->
                TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false })
                    .also { fgOverlay = it }
            },
            privilegedShell = controller,
            previewOverlayFactory = { actions ->
                VirtualDisplayPreviewOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false })
                    .also { bgPreview = it }
            },
        )
        idle()

        // 1. Foreground fallback task (virtualActive = false): only TaskStatusOverlay shows; preview stays dormant.
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "c0",
                idempotencyKey = "c0",
                op = "observe",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-fg")
                    put("step", 1)
                },
            ),
        )
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "c1",
                idempotencyKey = "c1",
                op = "session",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-fg")
                    put("status", "running")
                    put("step", 1)
                    put("summary", "Foreground task")
                },
            ),
        )
        idle()
        assertTrue("foreground overlay active", fgOverlay.isShowing)
        assertFalse("preview overlay dormant during foreground task", bgPreview.isShowing)
        assertFalse(runtime.virtualDisplay.isPreviewEnabled)

        // 2. Active background virtual display task: preview overlay mounts and foreground overlay hides (no overlap).
        shell.topPackages[42] = "com.example.shop"
        fakeScreen.virtualActive = true
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "c2",
                idempotencyKey = "c2",
                op = "session",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-bg")
                    put("status", "running")
                    put("step", 2)
                    put("summary", "Shopping in background")
                },
            ),
        )
        idle()
        assertTrue("preview overlay active on virtual display", bgPreview.isShowing)
        assertFalse("foreground overlay suppressed to prevent overlap", fgOverlay.isShowing)
        assertTrue(runtime.virtualDisplay.isPreviewEnabled)

        // 3. Clicking Take over moves task to main display, closes preview overlay & virtual display, and hands off to foreground overlay.
        val takeOverBtn = bgPreview.currentView!!.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_TAKE_OVER)
        assertTrue(takeOverBtn.performClick())
        idle()
        assertEquals(1, fakeScreen.bringToForegroundCalls)
        assertEquals(listOf(42), shell.movedDisplays)
        assertFalse("virtual display released after takeover", fakeScreen.virtualActive)
        assertFalse("preview overlay closed after takeover", bgPreview.isShowing)
        assertFalse(runtime.virtualDisplay.isPreviewEnabled)
        assertTrue("foreground overlay shows taken-over Hand back controls", fgOverlay.isShowing)

        // 4. Resume virtual display session and trigger Stop: both overlays close deterministically with 0 leaks.
        fakeScreen.virtualActive = true
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "c3",
                idempotencyKey = "c3",
                op = "session",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-bg-2")
                    put("status", "running")
                    put("step", 3)
                    put("summary", "Running again")
                },
            ),
        )
        idle()
        assertTrue(bgPreview.isShowing)

        val stopBtn = bgPreview.currentView!!.findViewWithTag<TextView>(VirtualDisplayPreviewOverlay.TAG_STOP)
        assertTrue(stopBtn.performClick())
        idle()
        assertFalse("preview overlay closed immediately on Stop", bgPreview.isShowing)
        assertFalse("foreground overlay stays closed after background Stop", fgOverlay.isShowing)
        assertFalse(fakeScreen.virtualActive)
        assertFalse(runtime.virtualDisplay.isActive)
        assertFalse(runtime.virtualDisplay.isPreviewEnabled)

        // 5. Safe Pause activation deterministically shuts down preview overlay and releases virtual displays.
        fakeScreen.virtualActive = true
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "c4",
                idempotencyKey = "c4",
                op = "session",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-bg-3")
                    put("status", "running")
                    put("step", 1)
                    put("summary", "Before Safe Pause")
                },
            ),
        )
        idle()
        assertTrue(bgPreview.isShowing)

        PrivacySafePauseStore.setPaused(context, true)
        idle()
        assertFalse("Safe Pause closes preview overlay immediately", bgPreview.isShowing)
        assertFalse("Safe Pause disables preview frame listener", runtime.virtualDisplay.isPreviewEnabled)
        assertFalse("Safe Pause leaves zero active virtual displays", runtime.virtualDisplay.isActive)
        assertTrue(controller.releaseAllDisplaysCalls > 0)

        runtime.close()
        idle()
        assertFalse(bgPreview.isShowing)
        assertFalse(fgOverlay.isShowing)
    }

    @Test
    fun disablingBackgroundDisplayMidTaskHandsBackToForegroundOverlayWithoutGap() = runBlocking {
        val shell = FakeShell()
        val controller = FakePrivilegedController(shell)
        val settings = PhoneToolSettings(context, HubScope("vpreview-mid-fallback", "one"), scope)
        settings.setRemoteControlEnabled(true)
        settings.setPrivilegedShellEnabled(true)
        withTimeout(5_000L) {
            settings.remoteControlEnabled.first { it }
            settings.privilegedShellEnabled.first { it }
        }

        val fakeScreen = FakeScreenPort()
        lateinit var fgOverlay: TaskStatusOverlay
        lateinit var bgPreview: VirtualDisplayPreviewOverlay

        val runtime = PhoneControlRuntime(
            context = context,
            deviceId = "dev-2",
            settings = settings,
            connection = FakeHubConnection(),
            transport = FakeRelayTransport(),
            parentScope = scope,
            screenFactoryOverride = { fakeScreen },
            deviceStateProviderOverride = DeviceControlStateProvider {
                DeviceControlSnapshot(
                    masterEnabled = settings.remoteControlEnabled.value && !PrivacySafePauseStore.paused.value,
                    interactive = true,
                    keyguardShowing = false,
                    deviceLocked = false,
                    secure = true,
                    helperAvailable = true,
                    userUnlocked = true,
                    permissions = PhoneControlPermissions(accessibility = true, batteryOptimizationIgnored = true),
                    safetyPolicy = SafetyGateConfig(),
                )
            },
            overlayFactory = { actions ->
                TaskStatusOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false })
                    .also { fgOverlay = it }
            },
            privilegedShell = controller,
            previewOverlayFactory = { actions ->
                VirtualDisplayPreviewOverlay(context, actions, accessibilityHost = { context }, canDrawOverlays = { false })
                    .also { bgPreview = it }
            },
        )
        idle()

        // Start active task on background virtual display.
        fakeScreen.virtualActive = true
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "obs-1",
                idempotencyKey = "obs-1",
                op = "observe",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-fallback")
                    put("step", 1)
                },
            ),
        )
        val _ = runtime.executor.execute(
            PhoneControlCall(
                callId = "sess-1",
                idempotencyKey = "sess-1",
                op = "session",
                deadlineMs = 10_000L,
                args = buildJsonObject {
                    put("task_id", "t-fallback")
                    put("status", "running")
                    put("step", 2)
                    put("summary", "Continuing on foreground")
                },
            ),
        )
        idle()
        assertTrue("preview overlay active on virtual display", bgPreview.isShowing)
        assertFalse("foreground overlay hidden while preview owns status", fgOverlay.isShowing)

        // Turning off ONLY background display (while remote control stays on and Safe Pause is off)
        // releases virtual display, hides preview overlay, and smoothly restores foreground TaskStatusOverlay.
        settings.setPrivilegedShellEnabled(false)
        withTimeout(5_000L) {
            settings.privilegedShellEnabled.first { !it }
        }
        idle()
        assertFalse("preview overlay closes when background display is turned off", bgPreview.isShowing)
        assertFalse("preview frame listening stops", runtime.virtualDisplay.isPreviewEnabled)
        assertFalse("virtual display is released", runtime.virtualDisplay.isActive)
        assertTrue("foreground TaskStatusOverlay seamlessly takes over active task", fgOverlay.isShowing)

        // Activating Safe Pause still deterministically closes both overlays.
        PrivacySafePauseStore.setPaused(context, true)
        idle()
        assertFalse(bgPreview.isShowing)
        assertFalse(fgOverlay.isShowing)

        runtime.close()
        idle()
    }
}
