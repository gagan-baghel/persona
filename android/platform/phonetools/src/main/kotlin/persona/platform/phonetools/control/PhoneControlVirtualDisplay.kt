package persona.platform.phonetools.control

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Paint
import android.graphics.PixelFormat
import android.hardware.display.DisplayManager
import android.media.ImageReader
import android.os.Handler
import android.os.HandlerThread
import android.os.SystemClock
import android.view.Display
import android.view.Surface
import android.view.WindowManager
import androidx.core.graphics.createBitmap
import androidx.core.graphics.get
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.platform.phonetools.control.shell.DisplayFrameGeometry
import persona.platform.phonetools.control.shell.IPhoneControlShell
import persona.platform.phonetools.control.shell.uprightDisplayFrame
import java.util.concurrent.atomic.AtomicInteger

/** Abstraction over [ImageReader] so frame capture can be tested deterministically on JVM/Robolectric. */
internal interface VirtualDisplayFrameSurface : AutoCloseable {
    val surface: Surface?
    fun setOnFrameAvailable(handler: Handler?, listener: () -> Unit)
    fun acquireLatestInto(reuse: Bitmap?, bufferHeight: Int): Bitmap?
    fun discardLatest() = Unit
}

private class ImageReaderFrameSurface(
    width: Int,
    height: Int,
) : VirtualDisplayFrameSurface {
    private val reader = ImageReader.newInstance(width, height, PixelFormat.RGBA_8888, 2)

    override val surface: Surface
        get() = reader.surface

    override fun setOnFrameAvailable(handler: Handler?, listener: () -> Unit) {
        reader.setOnImageAvailableListener({ listener() }, handler)
    }

    override fun acquireLatestInto(reuse: Bitmap?, bufferHeight: Int): Bitmap? {
        val image = runCatching { reader.acquireLatestImage() }.getOrNull() ?: return null
        return try {
            val plane = image.planes[0]
            val strideWidth = (plane.rowStride / plane.pixelStride).coerceAtLeast(1)
            val safeHeight = bufferHeight.coerceAtLeast(1)
            val bmp = if (reuse != null && !reuse.isRecycled && reuse.width == strideWidth && reuse.height == safeHeight) {
                reuse
            } else {
                reuse?.recycle()
                createBitmap(strideWidth, safeHeight)
            }
            val _ = plane.buffer.rewind()
            bmp.copyPixelsFromBuffer(plane.buffer)
            bmp
        } catch (_: Throwable) {
            reuse
        } finally {
            image.close()
        }
    }

    override fun discardLatest() {
        val _ = runCatching { reader.acquireLatestImage()?.close() }
    }

    override fun close() {
        val _ = runCatching { reader.setOnImageAvailableListener(null, null) }
        val _ = runCatching { reader.close() }
    }
}

/**
 * Strictly lazy, dual-gated background [android.hardware.display.VirtualDisplay] lifecycle manager
 * backed by the optional uid-2000 [IPhoneControlShell] helper.
 *
 * Guarantees:
 * - Allocates zero threads, [ImageReader] buffers, or virtual displays while idle or while any gate
 *   (remote phone control, privileged shell toggle, accessibility service, or Banking Safe Pause)
 *   disallows background execution.
 * - Returns `null` from [ensureCreated] whenever no privileged shell is active or creation fails,
 *   allowing [AndroidScreenController] to fall back cleanly to foreground accessibility.
 * - Deterministically releases the virtual display and all local resources via [release].
 */
internal class PhoneControlVirtualDisplay(
    private val context: Context,
    private val shellProvider: () -> IPhoneControlShell? = { null },
    private val masterEnabledProvider: () -> Boolean = PhoneControlGateState::isMasterEnabled,
    private val privilegedShellActiveProvider: () -> Boolean = PhoneControlGateState::isPrivilegedShellActive,
    private val safePausedProvider: () -> Boolean = { PrivacySafePauseStore.paused.value },
    private val accessibilityReadyProvider: () -> Boolean = { PhoneControlAccessibilityService.instance.value != null },
    private val displayGeometryProvider: (() -> Triple<Int, Int, Int>)? = null,
    private val frameSurfaceFactory: (width: Int, height: Int) -> VirtualDisplayFrameSurface = ::ImageReaderFrameSurface,
    private val displayRotationProvider: ((displayId: Int) -> Int)? = null,
    private val frameMinIntervalMs: Long = FRAME_MIN_INTERVAL_MS,
) {
    private val lock = Any()
    private val displayManager: DisplayManager?
        get() = context.getSystemService(DisplayManager::class.java)
    private val paint = Paint(Paint.FILTER_BITMAP_FLAG)

    private var frameThread: HandlerThread? = null
    private var frameHandler: Handler? = null
    private var frameSurface: VirtualDisplayFrameSurface? = null
    private var activeShell: IPhoneControlShell? = null
    private var activeLabel: String? = null
    private var bufferWidth: Int = 0
    private var bufferHeight: Int = 0
    private var fullFrame: Bitmap? = null
    private var hasFrame: Boolean = false
    private var lastFrameProcessMs: Long = 0L
    private var trailingCaptureScheduled: Boolean = false
    private var previewEnabled: Boolean = false
    private var lastPreviewHash: Long = 0L
    private var consecutiveBlackFrames: Int = 0

    private val _displayId = MutableStateFlow<Int?>(null)
    val displayId: StateFlow<Int?> = _displayId.asStateFlow()

    private val _previewFrames = MutableStateFlow<Bitmap?>(null)
    val previewFrames: StateFlow<Bitmap?> = _previewFrames.asStateFlow()

    private val _previewProtected = MutableStateFlow(false)
    val previewProtected: StateFlow<Boolean> = _previewProtected.asStateFlow()

    internal val isPreviewEnabled: Boolean
        get() = synchronized(lock) { previewEnabled }

    val isActive: Boolean
        get() = _displayId.value != null

    val currentLabel: String?
        get() = synchronized(lock) { activeLabel }

    val isBackendAvailable: Boolean
        get() = canUseVirtualDisplay() && shellProvider() != null

    val currentWidth: Int
        get() = currentGeometry().width

    val currentHeight: Int
        get() = currentGeometry().height

    internal val hasAllocatedResources: Boolean
        get() = synchronized(lock) {
            frameThread != null || frameSurface != null || fullFrame != null || _displayId.value != null
        }

    fun canUseVirtualDisplay(): Boolean =
        masterEnabledProvider() &&
            privilegedShellActiveProvider() &&
            !safePausedProvider() &&
            accessibilityReadyProvider()

    /**
     * Lazily creates a background virtual display if all gates allow it and a privileged shell is
     * attached. Returns `null` without leaking resources if gated off, unconfigured, or creation fails.
     */
    fun ensureCreated(): Int? = synchronized(lock) {
        if (!canUseVirtualDisplay()) {
            releaseLocked()
            return null
        }
        val shell = shellProvider()
        if (shell == null) {
            releaseLocked()
            return null
        }
        _displayId.value?.let { existingId ->
            if (activeShell === shell && runCatching { shell.identity() }.isSuccess) {
                return existingId
            }
            releaseLocked()
        }

        val (rawW, rawH, rawDpi) = displayGeometryProvider?.invoke() ?: resolveMainDisplayGeometry()
        val width = rawW.coerceIn(MIN_WIDTH, MAX_WIDTH)
        val height = rawH.coerceIn(MIN_HEIGHT, MAX_HEIGHT)
        val dpi = rawDpi.coerceIn(MIN_DPI, MAX_DPI)
        val label = "$DISPLAY_LABEL_PREFIX-${labelSequence.incrementAndGet()}"

        val createdSurface = runCatching { frameSurfaceFactory(width, height) }.getOrNull() ?: return null
        val targetSurface = createdSurface.surface
        if (targetSurface == null) {
            val _ = runCatching { createdSurface.close() }
            return null
        }

        ensureThreadLocked()
        bufferWidth = width
        bufferHeight = height
        frameSurface = createdSurface
        hasFrame = false
        lastFrameProcessMs = 0L
        // Register listener before creating the virtual display so the first rendered frame is captured.
        createdSurface.setOnFrameAvailable(frameHandler) { captureFromSurface(createdSurface) }

        val id = runCatching {
            shell.createDisplay(targetSurface, width, height, dpi, label)
        }.getOrDefault(-1)

        if (id <= Display.DEFAULT_DISPLAY) {
            val _ = runCatching { createdSurface.close() }
            frameSurface = null
            bufferWidth = 0
            bufferHeight = 0
            tearDownThreadLocked()
            _displayId.value = null
            return null
        }

        activeShell = shell
        activeLabel = label
        _displayId.value = id
        return id
    }

    fun topTaskPackage(): String? {
        val (id, sh) = synchronized(lock) { _displayId.value to activeShell }
        if (id == null || sh == null) return null
        return runCatching { sh.topTaskPackage(id) }.getOrNull()
    }

    fun topTaskId(): Int {
        val (id, sh) = synchronized(lock) { _displayId.value to activeShell }
        if (id == null || sh == null) return -1
        return runCatching { sh.topTaskId(id) }.getOrDefault(-1)
    }

    /** Moves the active virtual display's top task back to [Display.DEFAULT_DISPLAY] for user takeover. */
    fun moveTopTaskToDefaultDisplay(): Boolean {
        val (id, sh) = synchronized(lock) { _displayId.value to activeShell }
        if (id == null || sh == null) return false
        return runCatching { sh.moveTaskToDefaultDisplay(id) }.getOrDefault(false)
    }

    /**
     * Enables or disables throttled upright thumbnail generation for the mini-screen preview overlay.
     * While disabled, zero preview bitmaps are allocated and zero preview frames are emitted.
     */
    fun setPreviewEnabled(enabled: Boolean) = synchronized(lock) {
        if (previewEnabled == enabled) return@synchronized
        previewEnabled = enabled
        if (!enabled) {
            clearPreviewLocked()
            return@synchronized
        }
        val bmp = fullFrame
        if (_displayId.value != null && hasFrame && bmp != null && !bmp.isRecycled) {
            publishPreviewLocked(bmp)
        }
    }

    fun latestFrameJpeg(
        maxEdge: Int = ScreenshotEncoder.DEFAULT_MAX_EDGE,
        quality: Int = ScreenshotEncoder.DEFAULT_QUALITY,
    ): ScreenshotCaptureResult? {
        val upright = synchronized(lock) {
            val bmp = fullFrame
            if (!hasFrame || bmp == null || bmp.isRecycled) {
                null
            } else {
                uprightDisplayFrame(bmp, currentGeometry(), paint = paint)
            }
        } ?: return null
        return try {
            ScreenshotEncoder.encodeJpeg(upright, maxEdge, quality)
        } finally {
            upright.recycle()
        }
    }

    /** Deterministically destroys the virtual display (if any) and releases all local buffers/threads. */
    fun release() = synchronized(lock) {
        releaseLocked()
    }

    private fun releaseLocked() {
        val id = _displayId.value
        val sh = activeShell
        if (id != null && sh != null) {
            val _ = runCatching { sh.releaseDisplay(id) }
        }
        activeShell = null
        activeLabel = null
        _displayId.value = null
        val _ = runCatching { frameSurface?.close() }
        frameSurface = null
        fullFrame?.recycle()
        fullFrame = null
        hasFrame = false
        bufferWidth = 0
        bufferHeight = 0
        lastFrameProcessMs = 0L
        trailingCaptureScheduled = false
        clearPreviewLocked()
        tearDownThreadLocked()
    }

    private fun clearPreviewLocked() {
        lastPreviewHash = 0L
        consecutiveBlackFrames = 0
        _previewFrames.value = null
        _previewProtected.value = false
    }

    private fun publishPreviewLocked(source: Bitmap) {
        if (!previewEnabled || _displayId.value == null) return
        val geom = currentGeometry()
        val (sampleHash, mostlyBlack) = sampleBitmapHashAndBlack(source, bufferWidth, bufferHeight)
        if (mostlyBlack) {
            consecutiveBlackFrames = (consecutiveBlackFrames + 1).coerceAtMost(10)
            if (consecutiveBlackFrames >= PROTECTED_FRAME_THRESHOLD) {
                _previewProtected.value = true
            }
        } else {
            consecutiveBlackFrames = 0
            _previewProtected.value = false
        }
        if (sampleHash != lastPreviewHash || _previewFrames.value == null) {
            lastPreviewHash = sampleHash
            _previewFrames.value = uprightDisplayFrame(
                buffer = source,
                geometry = geom,
                maxWidth = PREVIEW_MAX_WIDTH_PX,
                paint = paint,
            )
        }
    }

    private fun currentGeometry(): DisplayFrameGeometry {
        val id = _displayId.value
        val rotation = if (id != null) {
            displayRotationProvider?.invoke(id)
                ?: runCatching { displayManager?.getDisplay(id)?.rotation }.getOrNull()
                ?: Surface.ROTATION_0
        } else {
            Surface.ROTATION_0
        }
        val w = if (bufferWidth > 0) bufferWidth else context.resources.displayMetrics.widthPixels.coerceAtLeast(1)
        val h = if (bufferHeight > 0) bufferHeight else context.resources.displayMetrics.heightPixels.coerceAtLeast(1)
        return DisplayFrameGeometry(w, h, rotation)
    }

    private fun ensureThreadLocked() {
        if (frameThread == null) {
            val thread = HandlerThread("persona-phone-control-vd").apply { start() }
            frameThread = thread
            frameHandler = Handler(thread.looper)
        }
    }

    private fun tearDownThreadLocked() {
        frameHandler?.removeCallbacksAndMessages(null)
        val _ = frameThread?.quitSafely()
        frameThread = null
        frameHandler = null
    }

    private fun captureFromSurface(surface: VirtualDisplayFrameSurface) {
        val now = SystemClock.uptimeMillis()
        synchronized(lock) {
            if (_displayId.value == null || frameSurface !== surface) return
            val elapsed = now - lastFrameProcessMs
            if (frameMinIntervalMs > 0L && lastFrameProcessMs > 0L && elapsed < frameMinIntervalMs) {
                if (!trailingCaptureScheduled) {
                    val handler = frameHandler
                    if (handler != null) {
                        trailingCaptureScheduled = true
                        val delayMs = (frameMinIntervalMs - elapsed).coerceAtLeast(16L)
                        val _ = handler.postDelayed({
                            synchronized(lock) { trailingCaptureScheduled = false }
                            captureFromSurface(surface)
                        }, delayMs)
                        return
                    }
                }
                surface.discardLatest()
                return
            }
            val updated = surface.acquireLatestInto(fullFrame, bufferHeight) ?: return
            fullFrame = updated
            hasFrame = true
            lastFrameProcessMs = now
            if (previewEnabled) {
                publishPreviewLocked(updated)
            }
        }
    }

    private fun sampleBitmapHashAndBlack(bmp: Bitmap, contentW: Int, contentH: Int): Pair<Long, Boolean> {
        val w = minOf(contentW, bmp.width)
        val h = minOf(contentH, bmp.height)
        if (w <= 0 || h <= 0) return 0L to false
        var hash = -3750763034362895579L
        val stepX = (w / 8).coerceAtLeast(1)
        val stepY = (h / 8).coerceAtLeast(1)
        var nonBlack = 0
        var total = 0
        var y = stepY / 2
        while (y < h) {
            var x = stepX / 2
            while (x < w) {
                val px = bmp[x, y]
                hash = (hash xor px.toLong()) * 1099511628211L
                val r = (px ushr 16) and 0xFF
                val g = (px ushr 8) and 0xFF
                val b = px and 0xFF
                if (r > 8 || g > 8 || b > 8) nonBlack++
                total++
                x += stepX
            }
            y += stepY
        }
        return hash to (total > 0 && nonBlack == 0)
    }

    private fun resolveMainDisplayGeometry(): Triple<Int, Int, Int> {
        val metrics = context.resources.displayMetrics
        val dpi = metrics.densityDpi.coerceAtLeast(MIN_DPI)
        val bounds = runCatching {
            context.getSystemService(WindowManager::class.java)?.maximumWindowMetrics?.bounds
        }.getOrNull()
        if (bounds != null && bounds.width() > 0 && bounds.height() > 0) {
            return Triple(bounds.width(), bounds.height(), dpi)
        }
        return Triple(metrics.widthPixels, metrics.heightPixels, dpi)
    }

    companion object {
        const val DISPLAY_LABEL_PREFIX = "persona-bg-vd"
        const val MIN_WIDTH = 720
        const val MAX_WIDTH = 1440
        const val MIN_HEIGHT = 1280
        const val MAX_HEIGHT = 3200
        const val MIN_DPI = 160
        const val MAX_DPI = 640
        internal const val PREVIEW_MAX_WIDTH_PX = 320
        internal const val PROTECTED_FRAME_THRESHOLD = 2
        private const val FRAME_MIN_INTERVAL_MS = 180L
        private val labelSequence = AtomicInteger(0)
    }
}
