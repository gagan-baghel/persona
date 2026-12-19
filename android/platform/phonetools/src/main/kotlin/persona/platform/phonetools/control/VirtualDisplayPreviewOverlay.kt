package persona.platform.phonetools.control

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Outline
import android.graphics.PixelFormat
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.text.TextUtils
import android.util.TypedValue
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewOutlineProvider
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.view.isVisible
import persona.platform.phonetools.R
import kotlin.math.abs

/** Actions exposed by [VirtualDisplayPreviewOverlay]. */
interface VirtualDisplayPreviewActions {
    fun onTakeOver()
    fun onStop()
}

/** Pure geometry helpers for clamping and edge-snapping the mini-screen preview window. */
internal object VirtualDisplayPreviewGeometry {
    fun clampPosition(
        x: Int,
        y: Int,
        viewWidth: Int,
        viewHeight: Int,
        screenWidth: Int,
        screenHeight: Int,
        edgeMargin: Int,
        minTop: Int,
        bottomMargin: Int,
    ): Pair<Int, Int> {
        val safeScreenW = screenWidth.coerceAtLeast(1)
        val safeScreenH = screenHeight.coerceAtLeast(1)
        val maxX = (safeScreenW - viewWidth - edgeMargin).coerceAtLeast(edgeMargin)
        val maxY = (safeScreenH - viewHeight - bottomMargin).coerceAtLeast(minTop)
        return x.coerceIn(edgeMargin, maxX) to y.coerceIn(minTop, maxY)
    }

    fun snapEdgeX(
        currentX: Int,
        viewWidth: Int,
        screenWidth: Int,
        edgeMargin: Int,
    ): Pair<Int, Boolean> {
        val maxX = (screenWidth.coerceAtLeast(1) - viewWidth - edgeMargin).coerceAtLeast(edgeMargin)
        val centerX = currentX + viewWidth / 2
        val snapRight = centerX >= screenWidth / 2
        val snappedX = if (snapRight) maxX else edgeMargin
        return snappedX to snapRight
    }
}

/**
 * Compact floating mini-screen preview overlay mounted ONLY while a remote control task is actively
 * running on a background [PhoneControlVirtualDisplay] (`usingVirtualDisplay == true`).
 *
 * Strict dormancy guarantees:
 * - Zero window attachment, zero frame references, and zero animations while remote control is off,
 *   Safe Pause is active, a task runs on the foreground accessibility path, or a task has ended.
 * - Supports collapsing between a live thumbnail card and a compact edge pill, dragging within safe
 *   screen bounds with left/right edge snapping, and one-tap **Take over** / **Stop** controls.
 */
class VirtualDisplayPreviewOverlay(
    private val context: Context,
    private val actions: VirtualDisplayPreviewActions,
    private val accessibilityHost: () -> Context? = { PhoneControlAccessibilityService.instance.value },
    private val canDrawOverlays: () -> Boolean = { runCatching { Settings.canDrawOverlays(context) }.getOrDefault(false) },
    private val windowManagerFor: (Context) -> WindowManager? = { it.getSystemService(WindowManager::class.java) },
    private val onVisibilityChanged: (Boolean) -> Unit = {},
) : AutoCloseable {

    private val main = Handler(Looper.getMainLooper())

    private var windowManager: WindowManager? = null
    private var view: VirtualDisplayPreviewView? = null
    private var params: WindowManager.LayoutParams? = null
    private var host: Context? = null
    private var lastSummary: OverlayTaskSummary = OverlayTaskSummary.Idle
    private var latestFrame: Bitmap? = null
    private var protectedContent: Boolean = false
    private var collapsedByUser: Boolean = false
    private var dockedRight: Boolean = true
    private var currentlyVisible: Boolean = false

    @Volatile
    private var closed: Boolean = false

    /** True while the preview overlay window is attached on screen. Read on the main thread. */
    val isShowing: Boolean
        get() = view != null

    internal val currentView: VirtualDisplayPreviewView?
        get() = view

    internal val currentParams: WindowManager.LayoutParams?
        get() = params

    internal val isCollapsed: Boolean
        get() = view?.isCollapsed ?: collapsedByUser

    /**
     * Synchronizes the preview overlay with the current task summary and execution mode.
     * Returns `true` when the preview overlay is eligible to own the on-screen task status.
     */
    fun update(
        summary: OverlayTaskSummary,
        usingVirtualDisplay: Boolean,
        gateAllowed: Boolean,
    ): Boolean {
        val shouldShow = shouldMount(summary, usingVirtualDisplay, gateAllowed)
        runOnMain {
            updateOnMain(summary, shouldShow)
        }
        return shouldShow
    }

    /** Delivers the latest upright thumbnail frame while the preview window is active. No-op while dormant. */
    fun updateFrame(bitmap: Bitmap?, protectedFrame: Boolean) {
        if (closed) return
        runOnMain {
            val attached = view ?: return@runOnMain
            latestFrame = bitmap
            protectedContent = protectedFrame
            attached.bindFrame(bitmap, protectedFrame)
        }
    }

    /** Collapses to the compact edge pill or expands to the live preview card. */
    fun setCollapsed(collapsed: Boolean) {
        runOnMain {
            collapsedByUser = collapsed
            applyCollapseStateOnMain()
        }
    }

    fun toggleCollapsed() {
        runOnMain {
            collapsedByUser = !collapsedByUser
            applyCollapseStateOnMain()
        }
    }

    /** Deterministically detaches the preview window and clears cached frame references. */
    fun hide() {
        runOnMain { detachOnMain() }
    }

    override fun close() {
        closed = true
        runOnMain { detachOnMain() }
    }

    private fun shouldMount(
        summary: OverlayTaskSummary,
        usingVirtualDisplay: Boolean,
        gateAllowed: Boolean,
    ): Boolean = !closed &&
        gateAllowed &&
        usingVirtualDisplay &&
        summary.active &&
        !summary.takenOver &&
        summary.taskId != null

    private fun updateOnMain(summary: OverlayTaskSummary, shouldShow: Boolean) {
        if (!shouldShow || closed) {
            lastSummary = OverlayTaskSummary.Idle
            detachOnMain()
            return
        }
        if (summary.taskId != lastSummary.taskId) {
            collapsedByUser = false
        }
        lastSummary = summary
        if (hostInvalidOnMain()) {
            detachOnMain()
        }
        val attached = view ?: attachOnMain() ?: return
        val collapsed = collapsedByUser && !summary.waitingOnPhone
        attached.bind(summary, collapsed = collapsed)
        attached.bindFrame(latestFrame, protectedContent)
        realignToDockedEdgeOnMain(collapsed)
    }

    private fun applyCollapseStateOnMain() {
        val attached = view ?: return
        val collapsed = collapsedByUser && !lastSummary.waitingOnPhone
        attached.bind(lastSummary, collapsed = collapsed)
        attached.bindFrame(latestFrame, protectedContent)
        realignToDockedEdgeOnMain(collapsed)
    }

    private fun attachOnMain(): VirtualDisplayPreviewView? {
        for ((candidateHost, windowType) in windowCandidates()) {
            val wm = windowManagerFor(candidateHost) ?: continue
            val previewView = VirtualDisplayPreviewView(
                context = candidateHost,
                onToggleCollapse = ::toggleCollapsed,
                onTakeOver = actions::onTakeOver,
                onStop = actions::onStop,
                onDragBy = ::onDragBy,
                onDragEnded = ::onDragEnded,
            )
            val collapsed = collapsedByUser && !lastSummary.waitingOnPhone
            val lp = buildLayoutParams(windowType, collapsed)
            val added = runCatching { wm.addView(previewView, lp) }.isSuccess
            if (added) {
                windowManager = wm
                view = previewView
                params = lp
                host = candidateHost
                notifyVisibilityChanged(true)
                return previewView
            }
        }
        notifyVisibilityChanged(false)
        return null
    }

    private fun detachOnMain() {
        val existingView = view
        val existingWm = windowManager
        view = null
        windowManager = null
        params = null
        host = null
        latestFrame = null
        protectedContent = false
        if (existingView != null) {
            existingView.clearFrame()
            existingView.stopPulse()
            val _ = runCatching { existingWm?.removeViewImmediate(existingView) }
        }
        notifyVisibilityChanged(false)
    }

    private fun notifyVisibilityChanged(visible: Boolean) {
        if (currentlyVisible == visible) return
        currentlyVisible = visible
        onVisibilityChanged(visible)
    }

    private fun hostInvalidOnMain(): Boolean {
        val currentHost = host ?: return false
        val lp = params ?: return false
        val service = accessibilityHost()
        if (lp.type == WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY && service !== currentHost) {
            return true
        }
        if (lp.type == WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY && service != null) {
            return true
        }
        return false
    }

    private fun windowCandidates(): List<Pair<Context, Int>> = buildList {
        accessibilityHost()?.let { add(it to WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY) }
        if (canDrawOverlays()) add(context.applicationContext to WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY)
    }

    private fun buildLayoutParams(windowType: Int, collapsed: Boolean): WindowManager.LayoutParams {
        val res = context.resources
        val widthPx = targetWidthPx(collapsed)
        val screenW = res.displayMetrics.widthPixels.coerceAtLeast(widthPx)
        val edgeMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_edge)
        val topMargin = res.getDimensionPixelSize(R.dimen.phonetools_overlay_margin_top)
        val startX = if (dockedRight) {
            (screenW - widthPx - edgeMargin).coerceAtLeast(edgeMargin)
        } else {
            edgeMargin
        }
        return WindowManager.LayoutParams(
            widthPx,
            WindowManager.LayoutParams.WRAP_CONTENT,
            windowType,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            x = startX
            y = topMargin
            title = WINDOW_TITLE
        }
    }

    private fun targetWidthPx(collapsed: Boolean): Int =
        context.resources.getDimensionPixelSize(
            if (collapsed) R.dimen.phonetools_vpreview_pill_width else R.dimen.phonetools_vpreview_card_width,
        )

    private fun realignToDockedEdgeOnMain(collapsed: Boolean) {
        val wm = windowManager ?: return
        val v = view ?: return
        val lp = params ?: return
        val res = context.resources
        val widthPx = targetWidthPx(collapsed)
        val heightPx = v.height.takeIf { it > 0 } ?: res.getDimensionPixelSize(R.dimen.phonetools_vpreview_frame_height)
        val edgeMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_edge)
        val minTop = res.getDimensionPixelSize(R.dimen.phonetools_overlay_min_top)
        val bottomMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_bottom)
        val screenW = res.displayMetrics.widthPixels
        val screenH = res.displayMetrics.heightPixels
        val desiredX = if (dockedRight) (screenW - widthPx - edgeMargin).coerceAtLeast(edgeMargin) else edgeMargin
        val (clampedX, clampedY) = VirtualDisplayPreviewGeometry.clampPosition(
            x = desiredX,
            y = lp.y,
            viewWidth = widthPx,
            viewHeight = heightPx,
            screenWidth = screenW,
            screenHeight = screenH,
            edgeMargin = edgeMargin,
            minTop = minTop,
            bottomMargin = bottomMargin,
        )
        lp.width = widthPx
        lp.x = clampedX
        lp.y = clampedY
        val _ = runCatching { wm.updateViewLayout(v, lp) }
    }

    private fun onDragBy(deltaX: Float, deltaY: Float) {
        val wm = windowManager ?: return
        val v = view ?: return
        val lp = params ?: return
        val res = context.resources
        val widthPx = v.width.takeIf { it > 0 } ?: lp.width
        val heightPx = v.height.takeIf { it > 0 } ?: res.getDimensionPixelSize(R.dimen.phonetools_overlay_header_height)
        val (clampedX, clampedY) = VirtualDisplayPreviewGeometry.clampPosition(
            x = lp.x + deltaX.toInt(),
            y = lp.y + deltaY.toInt(),
            viewWidth = widthPx,
            viewHeight = heightPx,
            screenWidth = res.displayMetrics.widthPixels,
            screenHeight = res.displayMetrics.heightPixels,
            edgeMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_edge),
            minTop = res.getDimensionPixelSize(R.dimen.phonetools_overlay_min_top),
            bottomMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_bottom),
        )
        lp.x = clampedX
        lp.y = clampedY
        val _ = runCatching { wm.updateViewLayout(v, lp) }
    }

    private fun onDragEnded() {
        val wm = windowManager ?: return
        val v = view ?: return
        val lp = params ?: return
        val res = context.resources
        val widthPx = v.width.takeIf { it > 0 } ?: lp.width
        val (snappedX, right) = VirtualDisplayPreviewGeometry.snapEdgeX(
            currentX = lp.x,
            viewWidth = widthPx,
            screenWidth = res.displayMetrics.widthPixels,
            edgeMargin = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_margin_edge),
        )
        dockedRight = right
        lp.x = snappedX
        val _ = runCatching { wm.updateViewLayout(v, lp) }
    }

    private fun runOnMain(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            val _ = main.post(block)
        }
    }

    companion object {
        const val WINDOW_TITLE = "PersonaVirtualDisplayPreviewOverlay"
        const val TAG_HEADER = "vpreview_header"
        const val TAG_TOGGLE = "vpreview_toggle"
        const val TAG_FRAME_IMAGE = "vpreview_frame_image"
        const val TAG_PLACEHOLDER = "vpreview_placeholder"
        const val TAG_SUMMARY = "vpreview_summary"
        const val TAG_TAKE_OVER = "vpreview_take_over"
        const val TAG_STOP = "vpreview_stop"
    }
}

/**
 * Compact view backing [VirtualDisplayPreviewOverlay]: switches cleanly between a compact edge pill
 * and a rounded mini-screen preview card with live thumbnail, step summary, and single-line actions.
 */
@SuppressLint("ViewConstructor")
internal class VirtualDisplayPreviewView(
    context: Context,
    private val onToggleCollapse: () -> Unit,
    private val onTakeOver: () -> Unit,
    private val onStop: () -> Unit,
    private val onDragBy: (Float, Float) -> Unit,
    private val onDragEnded: () -> Unit,
) : LinearLayout(context) {

    private val res = context.resources
    private val backgroundDrawable = GradientDrawable().apply {
        cornerRadius = res.getDimension(R.dimen.phonetools_overlay_corner_radius)
    }
    private val dotDrawable = GradientDrawable().apply { shape = GradientDrawable.OVAL }
    private val dot: View
    private val titleView: TextView
    private val toggleView: TextView
    private val headerRow: LinearLayout
    private val bodyContainer: LinearLayout
    private val previewFrameBox: FrameLayout
    private val previewImage: ImageView
    private val placeholderText: TextView
    private val summaryView: TextView
    private val takeOverButton: TextView
    private val stopButton: TextView
    private var pulseAnimator: ObjectAnimator? = null

    val isCollapsed: Boolean
        get() = !bodyContainer.isVisible

    val titleText: CharSequence
        get() = titleView.text

    val summaryText: CharSequence
        get() = summaryView.text

    val placeholderMessage: CharSequence
        get() = placeholderText.text

    val hasDisplayedBitmap: Boolean
        get() = previewImage.drawable != null && previewImage.isVisible

    init {
        orientation = VERTICAL
        background = backgroundDrawable
        elevation = res.getDimension(R.dimen.phonetools_overlay_elevation)
        val padH = res.getDimensionPixelSize(R.dimen.phonetools_overlay_padding_horizontal)
        val padV = res.getDimensionPixelSize(R.dimen.phonetools_overlay_padding_vertical)
        setPadding(padH, padV, padH, padV)

        val dotSize = res.getDimensionPixelSize(R.dimen.phonetools_overlay_dot_size)
        val gap = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap)
        val headerHeight = res.getDimensionPixelSize(R.dimen.phonetools_overlay_header_height)

        dot = View(context).apply { background = dotDrawable }
        titleView = buildText(R.dimen.phonetools_overlay_title_text, R.color.phonetools_overlay_text, bold = true).apply {
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            setAutoSizeTextTypeUniformWithConfiguration(
                res.getDimensionPixelSize(R.dimen.phonetools_vpreview_title_text_min),
                res.getDimensionPixelSize(R.dimen.phonetools_overlay_title_text),
                1,
                TypedValue.COMPLEX_UNIT_PX,
            )
        }
        toggleView = buildText(R.dimen.phonetools_overlay_title_text, R.color.phonetools_overlay_text_secondary, bold = true).apply {
            gravity = Gravity.CENTER
            tag = VirtualDisplayPreviewOverlay.TAG_TOGGLE
        }
        headerRow = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            tag = VirtualDisplayPreviewOverlay.TAG_HEADER
            addView(dot, LayoutParams(dotSize, dotSize))
            addView(
                titleView,
                LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f).apply { marginStart = gap },
            )
            val toggleSize = res.getDimensionPixelSize(R.dimen.phonetools_overlay_toggle_size)
            addView(toggleView, LayoutParams(toggleSize, toggleSize))
        }
        installDragOrTap(headerRow, onToggleCollapse)
        addView(headerRow, LayoutParams(LayoutParams.MATCH_PARENT, headerHeight))

        val frameCorner = res.getDimension(R.dimen.phonetools_vpreview_frame_corner_radius)
        previewImage = ImageView(context).apply {
            scaleType = ImageView.ScaleType.FIT_CENTER
            contentDescription = res.getString(R.string.phonetools_vpreview_image_cd)
            visibility = GONE
            tag = VirtualDisplayPreviewOverlay.TAG_FRAME_IMAGE
        }
        placeholderText = buildText(
            R.dimen.phonetools_vpreview_placeholder_text,
            R.color.phonetools_vpreview_placeholder_text,
            bold = false,
        ).apply {
            gravity = Gravity.CENTER
            text = res.getString(R.string.phonetools_vpreview_starting)
            setPadding(padH, padV, padH, padV)
            tag = VirtualDisplayPreviewOverlay.TAG_PLACEHOLDER
        }
        previewFrameBox = FrameLayout(context).apply {
            background = GradientDrawable().apply {
                cornerRadius = frameCorner
                setColor(context.getColor(R.color.phonetools_vpreview_surface))
            }
            outlineProvider = object : ViewOutlineProvider() {
                override fun getOutline(view: View, outline: Outline) {
                    outline.setRoundRect(0, 0, view.width, view.height, frameCorner)
                }
            }
            clipToOutline = true
            addView(previewImage, FrameLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
            addView(placeholderText, FrameLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        }

        summaryView = buildText(R.dimen.phonetools_overlay_detail_text, R.color.phonetools_overlay_text_secondary).apply {
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            tag = VirtualDisplayPreviewOverlay.TAG_SUMMARY
        }

        takeOverButton = buildActionButton(
            labelRes = R.string.phonetools_overlay_action_take_over,
            colorRes = R.color.phonetools_overlay_btn_primary,
            viewTag = VirtualDisplayPreviewOverlay.TAG_TAKE_OVER,
            onClick = onTakeOver,
        )
        stopButton = buildActionButton(
            labelRes = R.string.phonetools_overlay_action_stop,
            colorRes = R.color.phonetools_overlay_btn_stop,
            viewTag = VirtualDisplayPreviewOverlay.TAG_STOP,
            onClick = onStop,
        )
        val buttonRow = LinearLayout(context).apply {
            orientation = HORIZONTAL
            addView(takeOverButton, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
            addView(stopButton, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f).apply { marginStart = gap })
        }

        val frameWidth = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_frame_width)
        val frameHeight = res.getDimensionPixelSize(R.dimen.phonetools_vpreview_frame_height)
        bodyContainer = LinearLayout(context).apply {
            orientation = VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            addView(previewFrameBox, LayoutParams(frameWidth, frameHeight).apply { topMargin = gap })
            addView(summaryView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply { topMargin = gap })
            addView(buttonRow, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply { topMargin = gap })
        }
        addView(bodyContainer, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
    }

    fun bind(summary: OverlayTaskSummary, collapsed: Boolean) {
        val needsAttention = summary.waitingOnPhone || summary.status == "waiting_on_phone"
        val bgColor = context.getColor(
            if (needsAttention) R.color.phonetools_overlay_bg_attention else R.color.phonetools_overlay_bg,
        )
        val strokeColor = context.getColor(
            if (needsAttention) R.color.phonetools_overlay_stroke_attention else R.color.phonetools_overlay_stroke,
        )
        backgroundDrawable.setColor(bgColor)
        backgroundDrawable.setStroke(res.getDimensionPixelSize(R.dimen.phonetools_overlay_stroke_width), strokeColor)

        val dotColor = context.getColor(
            when {
                needsAttention || summary.paused -> R.color.phonetools_overlay_dot_attention
                else -> R.color.phonetools_overlay_dot_running
            },
        )
        dotDrawable.setColor(dotColor)
        if (needsAttention) startPulse() else stopPulse()

        val statusLabel = res.getString(
            when {
                needsAttention -> R.string.phonetools_overlay_status_attention
                summary.paused -> R.string.phonetools_overlay_status_paused
                else -> R.string.phonetools_vpreview_status_bg
            },
        )
        titleView.text = if (summary.step > 0) {
            res.getString(R.string.phonetools_overlay_title_step, statusLabel, summary.step)
        } else {
            statusLabel
        }
        toggleView.text = res.getString(
            if (collapsed) R.string.phonetools_overlay_expand else R.string.phonetools_overlay_collapse,
        )
        headerRow.contentDescription = res.getString(
            if (collapsed) R.string.phonetools_overlay_expand_cd else R.string.phonetools_overlay_collapse_cd,
        )

        bodyContainer.visibility = if (collapsed) GONE else VISIBLE
        val text = summary.summary.trim()
        summaryView.text = text
        summaryView.visibility = if (text.isNotEmpty()) VISIBLE else GONE
    }

    fun bindFrame(bitmap: Bitmap?, protectedFrame: Boolean) {
        if (protectedFrame) {
            previewImage.setImageBitmap(null)
            previewImage.visibility = GONE
            placeholderText.text = res.getString(R.string.phonetools_vpreview_protected)
            placeholderText.visibility = VISIBLE
            return
        }
        if (bitmap != null && !bitmap.isRecycled) {
            previewImage.setImageBitmap(bitmap)
            previewImage.visibility = VISIBLE
            placeholderText.visibility = GONE
        } else {
            previewImage.setImageBitmap(null)
            previewImage.visibility = GONE
            placeholderText.text = res.getString(R.string.phonetools_vpreview_starting)
            placeholderText.visibility = VISIBLE
        }
    }

    fun clearFrame() {
        previewImage.setImageBitmap(null)
        previewImage.visibility = GONE
        placeholderText.text = res.getString(R.string.phonetools_vpreview_starting)
        placeholderText.visibility = VISIBLE
    }

    fun stopPulse() {
        pulseAnimator?.cancel()
        pulseAnimator = null
        dot.alpha = 1f
    }

    private fun startPulse() {
        if (pulseAnimator != null) return
        pulseAnimator = ObjectAnimator.ofFloat(dot, ALPHA, 1f, 0.35f).apply {
            duration = PULSE_MS
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            start()
        }
    }

    private fun buildActionButton(
        labelRes: Int,
        colorRes: Int,
        viewTag: String,
        onClick: () -> Unit,
    ): TextView = buildText(
        R.dimen.phonetools_overlay_button_text,
        R.color.phonetools_overlay_button_text,
        bold = true,
    ).apply {
        text = res.getString(labelRes)
        gravity = Gravity.CENTER
        maxLines = 1
        ellipsize = TextUtils.TruncateAt.END
        setAutoSizeTextTypeUniformWithConfiguration(
            res.getDimensionPixelSize(R.dimen.phonetools_overlay_button_text_min),
            res.getDimensionPixelSize(R.dimen.phonetools_overlay_button_text),
            1,
            TypedValue.COMPLEX_UNIT_PX,
        )
        minHeight = res.getDimensionPixelSize(R.dimen.phonetools_overlay_button_height)
        val pad = res.getDimensionPixelSize(R.dimen.phonetools_overlay_button_padding)
        setPadding(pad, 0, pad, 0)
        background = GradientDrawable().apply {
            cornerRadius = res.getDimension(R.dimen.phonetools_overlay_button_corner_radius)
            setColor(context.getColor(colorRes))
        }
        isClickable = true
        isFocusable = true
        tag = viewTag
        setOnClickListener { onClick() }
    }

    private fun buildText(sizeRes: Int, colorRes: Int, bold: Boolean = false) = TextView(context).apply {
        setTextSize(TypedValue.COMPLEX_UNIT_PX, res.getDimension(sizeRes))
        setTextColor(context.getColor(colorRes))
        includeFontPadding = false
        if (bold) setTypeface(typeface, Typeface.BOLD)
    }

    @SuppressLint("ClickableViewAccessibility")
    private fun installDragOrTap(view: View, onClick: () -> Unit) {
        view.setOnClickListener { onClick() }
        view.setOnTouchListener(EdgeDragOrTap(context, onDragBy, onDragEnded))
    }

    private class EdgeDragOrTap(
        context: Context,
        private val onDragBy: (Float, Float) -> Unit,
        private val onDragEnded: () -> Unit,
    ) : OnTouchListener {
        private val slop = ViewConfiguration.get(context).scaledTouchSlop
        private var downX = 0f
        private var downY = 0f
        private var lastX = 0f
        private var lastY = 0f
        private var dragging = false

        @SuppressLint("ClickableViewAccessibility")
        override fun onTouch(v: View, event: MotionEvent): Boolean {
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downX = event.rawX
                    downY = event.rawY
                    lastX = event.rawX
                    lastY = event.rawY
                    dragging = false
                }
                MotionEvent.ACTION_MOVE -> {
                    if (!dragging && (abs(event.rawX - downX) > slop || abs(event.rawY - downY) > slop)) {
                        dragging = true
                    }
                    if (dragging) {
                        onDragBy(event.rawX - lastX, event.rawY - lastY)
                        lastX = event.rawX
                        lastY = event.rawY
                    }
                }
                MotionEvent.ACTION_UP -> {
                    if (dragging) {
                        onDragEnded()
                    } else {
                        val _ = v.performClick()
                    }
                }
                MotionEvent.ACTION_CANCEL -> {
                    if (dragging) onDragEnded()
                }
            }
            return true
        }
    }

    private companion object {
        const val PULSE_MS = 700L
    }
}
