package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.AccessibilityServiceInfo
import android.accessibilityservice.GestureDescription
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Path
import android.os.Build
import android.os.Bundle
import android.view.Display
import android.view.accessibility.AccessibilityEvent
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/**
 * The accessibility service behind remote screen control: reads windows, dispatches gestures, sets text and takes
 * screenshots. Android keeps it off until the person enables it in the system's accessibility settings, and
 * every entry point returns at once while the Remote screen control switch is off ([PhoneControlGateState]).
 */
class PhoneControlAccessibilityService : AccessibilityService() {

    override fun onServiceConnected() {
        super.onServiceConnected()
        serviceInfo?.let { info ->
            val needed = AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS or
                AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS or
                AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS
            if ((info.flags and needed) != needed) {
                info.flags = info.flags or needed
                serviceInfo = info
            }
        }
        _instance.value = this
        syncEditorFlag()
        TaskStatusOverlay.recheckActiveWindow()
        PrivacySafePauseStore.onAccessibilityServiceConnected(this)
    }

    // Dynamic flag only while remote control is enabled. This does not replace the user's keyboard.
    internal fun syncEditorFlag() {
        if (Build.VERSION.SDK_INT < 33 || instance.value !== this) return
        val _ = runCatching {
            val info = serviceInfo ?: return
            val flag = AccessibilityServiceInfo.FLAG_INPUT_METHOD_EDITOR
            val flags = if (PhoneControlGateState.isMasterEnabled()) info.flags or flag else info.flags and flag.inv()
            if (flags != info.flags) {
                info.flags = flags
                serviceInfo = info
            }
        }
    }

    // Screens are read on demand when a call asks. The only event used is a change in the window list, after which the
    // task status overlay checks that Android did not remove its window.
    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event?.eventType == AccessibilityEvent.TYPE_WINDOWS_CHANGED) TaskStatusOverlay.recheckActiveWindow()
    }

    override fun onInterrupt() = Unit

    override fun onUnbind(intent: Intent?): Boolean {
        val _ = _instance.compareAndSet(this, null)
        TaskStatusOverlay.recheckActiveWindow()
        PrivacySafePauseStore.onAccessibilityServiceDisconnected()
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        val _ = _instance.compareAndSet(this, null)
        PrivacySafePauseStore.onAccessibilityServiceDisconnected()
        super.onDestroy()
    }

    /**
     * Whether one of this app's accessibility overlay windows (the task status overlay) is on the default display's
     * window list, or null when the list cannot be read.
     */
    fun ownOverlayWindowShown(): Boolean? {
        if (!PhoneControlGateState.isMasterEnabled()) return null
        return runCatching {
            windows.any { window ->
                window.type == AccessibilityWindowInfo.TYPE_ACCESSIBILITY_OVERLAY && window.root?.packageName == packageName
            }
        }.getOrNull()
    }

    fun windowsOnDisplay(displayId: Int): List<AccessibilityWindowInfo> {
        if (!PhoneControlGateState.isMasterEnabled()) return emptyList()
        return windowsOnAllDisplays[displayId].orEmpty()
    }

    // The keyboard can appear or move between observe and gesture dispatch.
    internal fun tapOutsideIme(displayId: Int, x: Int, y: Int): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        return runCatching {
            val bounds = ScreenTreeCollector.imeBounds(windowsOnDisplay(displayId))
            bounds.isEmpty() || !bounds.blocksImeTap(x, y)
        }.getOrDefault(false)
    }

    suspend fun tap(displayId: Int, x: Float, y: Float, durationMs: Long = 60L): Boolean {
        if (!tapOutsideIme(displayId, x.toInt(), y.toInt())) return false
        val path = Path().apply { moveTo(x, y) }
        return dispatchStrokes(displayId, listOf(GestureDescription.StrokeDescription(path, 0L, durationMs.coerceAtLeast(1L))))
    }

    suspend fun doubleTap(displayId: Int, x: Float, y: Float): Boolean {
        if (!tapOutsideIme(displayId, x.toInt(), y.toInt())) return false
        val path = Path().apply { moveTo(x, y) }
        val first = GestureDescription.StrokeDescription(path, 0L, 45L)
        val second = GestureDescription.StrokeDescription(path, 110L, 45L)
        return dispatchStrokes(displayId, listOf(first, second))
    }

    suspend fun longPress(displayId: Int, x: Float, y: Float, durationMs: Long = 650L): Boolean {
        if (!tapOutsideIme(displayId, x.toInt(), y.toInt())) return false
        val path = Path().apply { moveTo(x, y) }
        return dispatchStrokes(displayId, listOf(GestureDescription.StrokeDescription(path, 0L, durationMs)))
    }

    suspend fun swipe(displayId: Int, x1: Float, y1: Float, x2: Float, y2: Float, durationMs: Long = 320L): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        val path = Path().apply {
            moveTo(x1, y1)
            lineTo(x2, y2)
        }
        return dispatchStrokes(
            displayId,
            listOf(GestureDescription.StrokeDescription(path, 0L, durationMs.coerceIn(50L, 2000L))),
        )
    }

    fun setNodeText(node: AccessibilityNodeInfo, text: String, clearFirst: Boolean, canWrite: () -> Boolean = { true }): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        if (!node.isFocused) { val _ = node.performAction(AccessibilityNodeInfo.ACTION_FOCUS) }
        if (!canWrite()) return false
        if (clearFirst) {
            val clearArgs = Bundle().apply {
                putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "")
            }
            val _ = node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, clearArgs)
        }
        val args = Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
        }
        return PhoneControlGateState.isMasterEnabled() && canWrite() && node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)
    }

    /** A global action (Back, Home, Recents); refused while the switch is off. */
    fun performControlGlobalAction(action: Int): Boolean {
        if (!PhoneControlGateState.isMasterEnabled()) return false
        return performGlobalAction(action)
    }

    private suspend fun dispatchStrokes(
        displayId: Int,
        strokes: List<GestureDescription.StrokeDescription>,
    ): Boolean {
        val builder = GestureDescription.Builder()
        val _ = builder.setDisplayId(displayId)
        strokes.forEach { stroke -> val _ = builder.addStroke(stroke) }
        val gesture = builder.build()
        // A gesture on the task status overlay's spot must reach the app underneath.
        return TaskStatusOverlay.passingTouchesThroughActive { dispatchGestureAndAwait(gesture) }
    }

    private suspend fun dispatchGestureAndAwait(gesture: GestureDescription): Boolean =
        suspendCancellableCoroutine { cont ->
            val callback = object : GestureResultCallback() {
                override fun onCompleted(gestureDescription: GestureDescription?) {
                    if (cont.isActive) cont.resume(true)
                }

                override fun onCancelled(gestureDescription: GestureDescription?) {
                    if (cont.isActive) cont.resume(false)
                }
            }
            if (!dispatchGesture(gesture, callback, null) && cont.isActive) {
                cont.resume(false)
            }
        }

    /**
     * A screenshot of [displayId], scaled and capped by [ScreenshotEncoder]. Android allows one screenshot
     * per interval, so a throttled attempt is retried once after it.
     */
    suspend fun captureScreenshotJpeg(
        displayId: Int = Display.DEFAULT_DISPLAY,
        maxEdge: Int = ScreenshotEncoder.DEFAULT_MAX_EDGE,
        quality: Int = ScreenshotEncoder.DEFAULT_QUALITY,
    ): ScreenshotCaptureResult {
        if (!PhoneControlGateState.isMasterEnabled()) {
            return ScreenshotCaptureResult(omittedReason = "control_disabled")
        }
        // The task status overlay is hidden for each attempt only, not during the throttle backoff between them.
        return captureScreenshotWithRetry {
            TaskStatusOverlay.hidingActive { screenshotOnce(displayId, maxEdge, quality) }
        }
    }

    internal sealed interface ScreenshotAttempt {
        data class Done(val result: ScreenshotCaptureResult) : ScreenshotAttempt
        data object Throttled : ScreenshotAttempt
        data object Failed : ScreenshotAttempt
    }

    private suspend fun screenshotOnce(displayId: Int, maxEdge: Int, quality: Int): ScreenshotAttempt =
        suspendCancellableCoroutine { cont ->
            takeScreenshot(displayId, mainExecutor, object : TakeScreenshotCallback {
                override fun onSuccess(result: ScreenshotResult) {
                    val encoded = runCatching {
                        result.hardwareBuffer.use { buffer ->
                            val hw = Bitmap.wrapHardwareBuffer(buffer, result.colorSpace)
                                ?: return@runCatching ScreenshotCaptureResult(omittedReason = "hardware_buffer_failed")
                            val sw = hw.copy(Bitmap.Config.ARGB_8888, false)
                            hw.recycle()
                            if (sw == null) {
                                return@runCatching ScreenshotCaptureResult(omittedReason = "bitmap_copy_failed")
                            }
                            try {
                                ScreenshotEncoder.encodeJpeg(sw, maxEdge, quality)
                            } finally {
                                sw.recycle()
                            }
                        }
                    }.getOrElse { ScreenshotCaptureResult(omittedReason = "capture_error") }
                    if (cont.isActive) {
                        cont.resume(ScreenshotAttempt.Done(encoded))
                    }
                }

                override fun onFailure(errorCode: Int) {
                    if (!cont.isActive) return
                    cont.resume(
                        if (errorCode == ERROR_TAKE_SCREENSHOT_INTERVAL_TIME_SHORT) ScreenshotAttempt.Throttled else ScreenshotAttempt.Failed,
                    )
                }
            })
        }

    companion object {
        private val _instance = MutableStateFlow<PhoneControlAccessibilityService?>(null)

        /** The connected service, or null while it is disabled or unbound. */
        val instance: StateFlow<PhoneControlAccessibilityService?> = _instance.asStateFlow()

        /** Whether the person enabled the service in Android's accessibility settings (bound or not yet bound). */
        fun isEnabled(context: Context): Boolean =
            PrivacySafePauseStore.isAccessibilityServiceEnabled(
                context = context,
                component = ComponentName(context, PhoneControlAccessibilityService::class.java),
                liveBound = _instance.value != null,
            )

        internal var disableSelfInvoker: (AccessibilityService) -> Unit = { service ->
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                service.disableSelf()
            }
        }

        /** Calls official AccessibilityService.disableSelf() when API >= 24 and an instance is live. */
        fun requestDisableSelf(): Boolean {
            val current = _instance.value ?: return false
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return false
            return runCatching {
                disableSelfInvoker(current)
                true
            }.getOrDefault(false)
        }

        internal const val SCREENSHOT_THROTTLE_RETRY_DELAY_MS = 1_050L

        internal suspend fun captureScreenshotWithRetry(
            throttleRetryDelayMs: Long = SCREENSHOT_THROTTLE_RETRY_DELAY_MS,
            takeOnce: suspend () -> ScreenshotAttempt,
        ): ScreenshotCaptureResult {
            val first = takeOnce()
            if (first != ScreenshotAttempt.Throttled) {
                return (first as? ScreenshotAttempt.Done)?.result
                    ?: ScreenshotCaptureResult(omittedReason = "capture_failed")
            }
            delay(throttleRetryDelayMs)
            return (takeOnce() as? ScreenshotAttempt.Done)?.result
                ?: ScreenshotCaptureResult(omittedReason = "capture_throttled")
        }

        internal fun setInstanceForTest(service: PhoneControlAccessibilityService?) {
            _instance.value = service
        }
    }
}
