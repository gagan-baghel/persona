package persona.platform.phonetools.control

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.annotation.SuppressLint
import android.content.Context
import android.graphics.PixelFormat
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
import android.view.WindowManager
import android.widget.LinearLayout
import android.widget.TextView
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import persona.platform.phonetools.R
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlin.math.abs

/** What the overlay's buttons do; the runtime forwards them to the executor. */
interface TaskOverlayActions {
    fun onPause()
    fun onResume()
    fun onTakeOver()
    fun onHandBack()
    fun onFullScreen()
    fun onStop()
}

/**
 * The floating task status capsule on the phone's screen while a `phone_control` task runs: a small pill with the
 * status and step at the right edge, which expands into a card with the latest summary and the person's controls
 * (pause / resume, take over, hand back, stop). It opens by itself when the task needs the person, can be dragged up
 * and down, and fades out shortly after the task ends. During an inline handover it also offers Full screen, which moves
 * Persona's assistant overlay out of the way ([AssistOverlayHandoverBus]).
 *
 * It is a window of the accessibility service (no extra permission, never part of the screen the task reads) and
 * falls back to an app overlay window when the service is not connected but "Display over other apps" is granted.
 * The executor's screenshots and gestures go around it: [hiddenWhile] hides it for a screenshot and
 * [passingTouchesWhile] lets a gesture reach the app underneath. All window work runs on the main thread.
 *
 * Android can take the window away without telling the app: a change in the accessibility state (another service or a
 * UI automation client connecting) replaces the service's overlay window token and removes its windows, and the service
 * can be unbound and connected again. While a task is active the overlay puts its window back ([recheckWindow]): the
 * service calls it when the windows change or it connects or unbinds, and every [update] checks too.
 */
class TaskStatusOverlay(
    private val context: Context,
    private val actions: TaskOverlayActions,
    private val accessibilityHost: () -> Context? = { PhoneControlAccessibilityService.instance.value },
    private val canDrawOverlays: () -> Boolean = { runCatching { Settings.canDrawOverlays(context) }.getOrDefault(false) },
    private val windowManagerFor: (Context) -> WindowManager? = { it.getSystemService(WindowManager::class.java) },
    private val dismissDelayMs: Long = DISMISS_DELAY_MS,
    private val overlayWindowShown: () -> Boolean? = { PhoneControlAccessibilityService.instance.value?.ownOverlayWindowShown() },
) : AutoCloseable {
    private val main = Handler(Looper.getMainLooper())
    private val hiddenDepth = AtomicInteger(0)
    private val passThroughDepth = AtomicInteger(0)

    private var windowManager: WindowManager? = null
    private var view: TaskOverlayView? = null
    private var params: WindowManager.LayoutParams? = null
    private var host: Context? = null
    private var seenOnScreen = false
    private var missedOnce = false
    private var recheckPending = false

    @Volatile
    private var closed = false
    private var summary: OverlayTaskSummary = OverlayTaskSummary.Idle
    private var expandedByPerson = false
    private var dismiss: Runnable? = null

    /** True while the overlay window is attached. Read on the main thread. */
    val isShowing: Boolean get() = view != null

    internal val currentView: TaskOverlayView? get() = view
    internal val currentParams: WindowManager.LayoutParams? get() = params

    /** Shows [next] (attaching the window if needed); a finished task fades out after a moment. */
    fun update(next: OverlayTaskSummary) {
        val _ = main.post { updateOnMain(next) }
    }

    /** Removes the window now. */
    fun hide() {
        val _ = main.post { detachOnMain() }
    }

    /**
     * Checks soon that a running task still has its window and puts it back if Android removed it, or moves it to the
     * accessibility service that is connected now. Cheap and coalesced: several calls in a row run one check.
     */
    fun recheckWindow() {
        val _ = main.post {
            if (recheckPending) return@post
            recheckPending = true
            val _ = main.postDelayed({
                recheckPending = false
                recheckOnMain()
            }, RECHECK_DELAY_MS)
        }
    }

    /** Hides the overlay while [block] runs (a screenshot), so it is not part of the picture. */
    suspend fun <T> hiddenWhile(block: suspend () -> T): T {
        if (hiddenDepth.getAndIncrement() == 0) {
            val hidden = withContext(Dispatchers.Main.immediate) { setVisibleOnMain(false) }
            if (hidden) delay(FRAME_SETTLE_MS)
        }
        try {
            return block()
        } finally {
            withContext(NonCancellable + Dispatchers.Main.immediate) {
                if (hiddenDepth.decrementAndGet() == 0) setVisibleOnMain(true)
            }
        }
    }

    /** Lets touches pass through the overlay while [block] runs (a dispatched gesture), so it reaches the app. */
    suspend fun <T> passingTouchesWhile(block: suspend () -> T): T {
        if (passThroughDepth.getAndIncrement() == 0) {
            withContext(Dispatchers.Main.immediate) { setTouchableOnMain(false) }
        }
        try {
            return block()
        } finally {
            withContext(NonCancellable + Dispatchers.Main.immediate) {
                if (passThroughDepth.decrementAndGet() == 0) setTouchableOnMain(true)
            }
        }
    }

    override fun close() {
        closed = true
        hide()
        val _ = active.compareAndSet(this, null)
    }

    init {
        active.set(this)
    }

    private fun updateOnMain(next: OverlayTaskSummary) {
        cancelDismiss()
        if (next.taskId == null && !next.active) {
            summary = next
            detachOnMain()
            return
        }
        if (next.taskId != summary.taskId) expandedByPerson = false
        summary = next
        if (next.active && windowLostOnMain()) detachOnMain()
        val attached = view ?: attachOnMain() ?: return
        attached.bind(next, expanded = expandedByPerson || OverlayPresentation.forcesExpanded(next))
        if (!next.active) {
            val runnable = Runnable { attached.fadeOut { detachOnMain() } }
            dismiss = runnable
            val _ = main.postDelayed(runnable, dismissDelayMs)
        }
    }

    private fun attachOnMain(): TaskOverlayView? {
        for ((host, type) in windowCandidates()) {
            val wm = windowManagerFor(host) ?: continue
            val overlayView = TaskOverlayView(host, ::onButton, ::toggleExpanded, ::onDrag)
            val lp = layoutParams(type)
            val added = runCatching { wm.addView(overlayView, lp) }.isSuccess
            if (added) {
                windowManager = wm
                view = overlayView
                params = lp
                this.host = host
                seenOnScreen = false
                missedOnce = false
                if (hiddenDepth.get() > 0) overlayView.visibility = View.INVISIBLE
                if (passThroughDepth.get() > 0) setTouchableOnMain(false)
                return overlayView
            }
        }
        return null
    }

    private fun windowCandidates(): List<Pair<Context, Int>> = buildList {
        accessibilityHost()?.let { add(it to WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY) }
        if (canDrawOverlays()) add(context.applicationContext to WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY)
    }

    private fun layoutParams(type: Int): WindowManager.LayoutParams {
        val res = context.resources
        return WindowManager.LayoutParams(
            WindowManager.LayoutParams.WRAP_CONTENT,
            WindowManager.LayoutParams.WRAP_CONTENT,
            type,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.END
            x = res.getDimensionPixelSize(R.dimen.phonetools_overlay_margin_end)
            y = res.getDimensionPixelSize(R.dimen.phonetools_overlay_margin_top)
            title = WINDOW_TITLE
        }
    }

    /** Reattaches the window of an active task when [windowLostOnMain] says it is gone or on the wrong host. */
    private fun recheckOnMain() {
        val current = summary
        if (closed || !current.active) return
        if (view != null && !windowLostOnMain()) return
        detachOnMain()
        val attached = attachOnMain() ?: return
        attached.bind(current, expanded = expandedByPerson || OverlayPresentation.forcesExpanded(current))
    }

    /**
     * Whether the attached window must be attached again: it belongs to an accessibility service that is no longer the
     * connected one, it is an app overlay while the service is back, or the service's window list no longer has it
     * after having shown it, on two checks in a row (a list that never showed it proves nothing). Not decided while
     * hidden for a screenshot, when the window is legitimately off the list.
     */
    private fun windowLostOnMain(): Boolean {
        val lp = params ?: return false
        val a11yHost = accessibilityHost()
        if (lp.type == WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY) {
            if (a11yHost !== host) return true
            if (hiddenDepth.get() > 0) return false
            return when (overlayWindowShown()) {
                true -> {
                    seenOnScreen = true
                    missedOnce = false
                    false
                }
                false -> missingTwice()
                null -> false
            }
        }
        return a11yHost != null
    }

    /**
     * A window the list showed before and now misses is lost only when the next check misses it too: the list can lag
     * behind a window that was hidden for a screenshot a moment ago.
     */
    private fun missingTwice(): Boolean {
        if (!seenOnScreen) return false
        if (missedOnce) return true
        missedOnce = true
        recheckWindow()
        return false
    }

    private fun detachOnMain() {
        cancelDismiss()
        val wm = windowManager
        val v = view
        view = null
        params = null
        windowManager = null
        host = null
        seenOnScreen = false
        missedOnce = false
        if (wm != null && v != null) {
            v.stopPulse()
            val _ = runCatching { wm.removeViewImmediate(v) }
        }
    }

    private fun cancelDismiss() {
        dismiss?.let { main.removeCallbacks(it) }
        dismiss = null
        view?.cancelFade()
    }

    private fun setVisibleOnMain(visible: Boolean): Boolean {
        val v = view ?: return false
        v.visibility = if (visible) View.VISIBLE else View.INVISIBLE
        return true
    }

    private fun setTouchableOnMain(touchable: Boolean) {
        val wm = windowManager ?: return
        val v = view ?: return
        val lp = params ?: return
        lp.flags = if (touchable) {
            lp.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE.inv()
        } else {
            lp.flags or WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
        }
        val _ = runCatching { wm.updateViewLayout(v, lp) }
    }

    private fun onButton(button: OverlayButton) {
        when (button) {
            OverlayButton.Pause -> actions.onPause()
            OverlayButton.Resume -> actions.onResume()
            OverlayButton.TakeOver -> actions.onTakeOver()
            OverlayButton.HandBack -> actions.onHandBack()
            OverlayButton.FullScreen -> actions.onFullScreen()
            OverlayButton.Stop -> actions.onStop()
        }
    }

    /** A tap on the pill: opens or closes the card, unless the task needs the person (then it stays open). */
    internal fun toggleExpanded() {
        if (OverlayPresentation.forcesExpanded(summary)) return
        expandedByPerson = !expandedByPerson
        view?.bind(summary, expanded = expandedByPerson)
    }

    private fun onDrag(dy: Float) {
        val wm = windowManager ?: return
        val v = view ?: return
        val lp = params ?: return
        val minY = context.resources.getDimensionPixelSize(R.dimen.phonetools_overlay_min_top)
        val maxY = (context.resources.displayMetrics.heightPixels - v.height - minY).coerceAtLeast(minY)
        lp.y = (lp.y + dy.toInt()).coerceIn(minY, maxY)
        val _ = runCatching { wm.updateViewLayout(v, lp) }
    }

    companion object {
        const val WINDOW_TITLE = "PersonaTaskStatus"
        const val DISMISS_DELAY_MS = 2_500L
        private const val FRAME_SETTLE_MS = 48L
        internal const val RECHECK_DELAY_MS = 300L
        private val active = AtomicReference<TaskStatusOverlay?>(null)

        /** Hides the live overlay, if any, while [block] runs. */
        suspend fun <T> hidingActive(block: suspend () -> T): T = active.get()?.hiddenWhile(block) ?: block()

        /** Immediately hides the live overlay, if any (for example when Safe Pause triggers). */
        fun hideActive() {
            active.get()?.hide()
        }

        /** Asks the live overlay, if any, to check that its window is still there ([recheckWindow]). */
        fun recheckActiveWindow() {
            active.get()?.recheckWindow()
        }

        /** Lets touches pass through the live overlay, if any, while [block] runs. */
        suspend fun <T> passingTouchesThroughActive(block: suspend () -> T): T =
            active.get()?.passingTouchesWhile(block) ?: block()
    }
}

/** The capsule's view: a header (status dot, title, expand toggle) and, expanded, the summary and the buttons. */
@SuppressLint("ViewConstructor")
internal class TaskOverlayView(
    context: Context,
    private val onButton: (OverlayButton) -> Unit,
    private val onToggleExpanded: () -> Unit,
    private val onDrag: (Float) -> Unit,
) : LinearLayout(context) {
    private val res = context.resources
    private val capsule = GradientDrawable().apply {
        cornerRadius = res.getDimension(R.dimen.phonetools_overlay_corner_radius)
    }
    private val dot = View(context)
    private val title = text(R.dimen.phonetools_overlay_title_text, R.color.phonetools_overlay_text, bold = true)
    private val toggle = text(R.dimen.phonetools_overlay_title_text, R.color.phonetools_overlay_text_secondary, bold = true)
    private val summaryView = text(R.dimen.phonetools_overlay_detail_text, R.color.phonetools_overlay_text_secondary)
    private val buttonRow = LinearLayout(context)
    private var pulse: ObjectAnimator? = null
    private var fade: ObjectAnimator? = null
    private var tone: OverlayTone? = null

    internal var shownButtons: List<OverlayButton> = emptyList()
        private set
    internal var isExpanded: Boolean = false
        private set
    internal val titleText: CharSequence get() = title.text
    internal val summaryText: CharSequence get() = summaryView.text

    init {
        orientation = VERTICAL
        background = capsule
        val padH = res.getDimensionPixelSize(R.dimen.phonetools_overlay_padding_horizontal)
        val padV = res.getDimensionPixelSize(R.dimen.phonetools_overlay_padding_vertical)
        setPadding(padH, padV, padH, padV)
        elevation = res.getDimension(R.dimen.phonetools_overlay_elevation)

        val header = LinearLayout(context).apply {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            minimumHeight = res.getDimensionPixelSize(R.dimen.phonetools_overlay_header_height)
        }
        val dotSize = res.getDimensionPixelSize(R.dimen.phonetools_overlay_dot_size)
        header.addView(dot, LayoutParams(dotSize, dotSize).apply { marginEnd = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap) })
        title.maxLines = 1
        title.ellipsize = TextUtils.TruncateAt.END
        header.addView(title, LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))
        toggle.gravity = Gravity.CENTER
        val toggleSize = res.getDimensionPixelSize(R.dimen.phonetools_overlay_toggle_size)
        header.addView(toggle, LayoutParams(toggleSize, toggleSize).apply { marginStart = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap) })
        installDragOrTap(header) { onToggleExpanded() }
        addView(header, LayoutParams(res.getDimensionPixelSize(R.dimen.phonetools_overlay_width), LayoutParams.WRAP_CONTENT))

        summaryView.maxLines = 4
        summaryView.ellipsize = TextUtils.TruncateAt.END
        addView(
            summaryView,
            LayoutParams(res.getDimensionPixelSize(R.dimen.phonetools_overlay_width), LayoutParams.WRAP_CONTENT).apply {
                topMargin = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap)
            },
        )
        buttonRow.orientation = HORIZONTAL
        // Labels of different lengths must not shift buttons vertically.
        buttonRow.isBaselineAligned = false
        addView(
            buttonRow,
            LayoutParams(res.getDimensionPixelSize(R.dimen.phonetools_overlay_width), LayoutParams.WRAP_CONTENT).apply {
                topMargin = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap)
            },
        )
    }

    fun bind(summary: OverlayTaskSummary, expanded: Boolean) {
        cancelFade()
        val nextTone = OverlayPresentation.tone(summary)
        capsule.setColor(color(if (nextTone == OverlayTone.Attention) R.color.phonetools_overlay_bg_attention else R.color.phonetools_overlay_bg))
        capsule.setStroke(
            res.getDimensionPixelSize(R.dimen.phonetools_overlay_stroke_width),
            color(if (nextTone == OverlayTone.Attention) R.color.phonetools_overlay_stroke_attention else R.color.phonetools_overlay_stroke),
        )
        dot.background = GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(color(dotColor(nextTone)))
        }
        title.text = OverlayPresentation.title(context, summary)
        val buttons = OverlayPresentation.buttons(summary)
        val showDetails = expanded || !summary.active
        isExpanded = showDetails
        toggle.visibility = if (summary.active && !OverlayPresentation.forcesExpanded(summary)) VISIBLE else GONE
        toggle.text = res.getString(if (showDetails) R.string.phonetools_overlay_collapse else R.string.phonetools_overlay_expand)
        toggle.contentDescription = res.getString(if (showDetails) R.string.phonetools_overlay_collapse_cd else R.string.phonetools_overlay_expand_cd)
        summaryView.text = summary.summary
        summaryView.visibility = if (showDetails && summary.summary.isNotBlank()) VISIBLE else GONE
        if (buttons != shownButtons) {
            buttonRow.removeAllViews()
            buttons.forEachIndexed { index, button -> buttonRow.addView(buttonView(button), buttonParams(index)) }
            shownButtons = buttons
        }
        buttonRow.visibility = if (showDetails && buttons.isNotEmpty()) VISIBLE else GONE
        if (nextTone != tone) {
            tone = nextTone
            if (nextTone == OverlayTone.Attention && animationsEnabled()) startPulse() else stopPulse()
        }
    }

    fun fadeOut(onEnd: () -> Unit) {
        cancelFade()
        if (!animationsEnabled()) {
            onEnd()
            return
        }
        fade = ObjectAnimator.ofFloat(this, View.ALPHA, alpha, 0f).apply {
            duration = FADE_MS
            addListener(object : android.animation.AnimatorListenerAdapter() {
                private var cancelled = false
                override fun onAnimationCancel(animation: android.animation.Animator) {
                    cancelled = true
                }

                override fun onAnimationEnd(animation: android.animation.Animator) {
                    if (!cancelled) onEnd()
                }
            })
            start()
        }
    }

    fun cancelFade() {
        fade?.cancel()
        fade = null
        alpha = 1f
    }

    fun stopPulse() {
        pulse?.cancel()
        pulse = null
        dot.alpha = 1f
    }

    private fun startPulse() {
        stopPulse()
        pulse = ObjectAnimator.ofFloat(dot, View.ALPHA, 1f, 0.25f).apply {
            duration = PULSE_MS
            repeatMode = ValueAnimator.REVERSE
            repeatCount = ValueAnimator.INFINITE
            start()
        }
    }

    private fun animationsEnabled(): Boolean = ValueAnimator.areAnimatorsEnabled()

    private fun buttonView(button: OverlayButton): TextView {
        val (label, fill) = when (button) {
            OverlayButton.Pause -> R.string.phonetools_overlay_action_pause to R.color.phonetools_overlay_btn_neutral
            OverlayButton.Resume -> R.string.phonetools_overlay_action_resume to R.color.phonetools_overlay_btn_primary
            OverlayButton.TakeOver -> R.string.phonetools_overlay_action_take_over to R.color.phonetools_overlay_btn_neutral
            OverlayButton.HandBack -> R.string.phonetools_overlay_action_hand_back to R.color.phonetools_overlay_btn_primary
            OverlayButton.FullScreen -> R.string.phonetools_overlay_action_full_screen to R.color.phonetools_overlay_btn_neutral
            OverlayButton.Stop -> R.string.phonetools_overlay_action_stop to R.color.phonetools_overlay_btn_stop
        }
        return text(R.dimen.phonetools_overlay_button_text, R.color.phonetools_overlay_button_text, bold = true).apply {
            text = res.getString(label)
            gravity = Gravity.CENTER
            // One line: a long label (Japanese, three buttons side by side) shrinks to fit, then ellipsizes.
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
                setColor(color(fill))
            }
            isClickable = true
            isFocusable = true
            setOnClickListener { onButton(button) }
            tag = button
        }
    }

    private fun buttonParams(index: Int) = LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f).apply {
        if (index > 0) marginStart = res.getDimensionPixelSize(R.dimen.phonetools_overlay_gap)
    }

    private fun text(sizeRes: Int, colorRes: Int, bold: Boolean = false) = TextView(context).apply {
        setTextSize(TypedValue.COMPLEX_UNIT_PX, res.getDimension(sizeRes))
        setTextColor(color(colorRes))
        includeFontPadding = false
        if (bold) setTypeface(typeface, android.graphics.Typeface.BOLD)
    }

    private fun color(id: Int): Int = context.getColor(id)

    private fun dotColor(tone: OverlayTone): Int = when (tone) {
        OverlayTone.Running -> R.color.phonetools_overlay_dot_running
        OverlayTone.Paused, OverlayTone.Attention -> R.color.phonetools_overlay_dot_attention
        OverlayTone.Done -> R.color.phonetools_overlay_dot_done
        OverlayTone.Failed -> R.color.phonetools_overlay_dot_failed
    }

    /**
     * The header toggles the card through an ordinary click listener, so TalkBack and switch access can use it; the
     * touch listener only adds the vertical drag and turns a tap without movement into that click.
     */
    @SuppressLint("ClickableViewAccessibility") // DragOrTap calls performClick(); the click listener does the work.
    private fun installDragOrTap(view: View, onClick: () -> Unit) {
        view.setOnClickListener { onClick() }
        view.setOnTouchListener(DragOrTap(context, onDrag))
    }

    /** A vertical drag moves the window; a tap without movement is a click. */
    private class DragOrTap(context: Context, private val onDrag: (Float) -> Unit) : OnTouchListener {
        private val slop = ViewConfiguration.get(context).scaledTouchSlop
        private var downY = 0f
        private var lastY = 0f
        private var dragging = false

        @SuppressLint("ClickableViewAccessibility")
        override fun onTouch(v: View, event: MotionEvent): Boolean {
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    downY = event.rawY
                    lastY = event.rawY
                    dragging = false
                }
                MotionEvent.ACTION_MOVE -> {
                    if (!dragging && abs(event.rawY - downY) > slop) dragging = true
                    if (dragging) {
                        onDrag(event.rawY - lastY)
                        lastY = event.rawY
                    }
                }
                MotionEvent.ACTION_UP -> if (!dragging) {
                    val _ = v.performClick()
                }
            }
            return true
        }
    }

    private companion object {
        const val PULSE_MS = 700L
        const val FADE_MS = 300L
    }
}
