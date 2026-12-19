package persona.core.designsystem

import android.graphics.Rect
import android.view.View
import android.view.accessibility.AccessibilityManager
import android.view.accessibility.AccessibilityNodeInfo
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.geometry.Rect as GeometryRect
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionOnScreen
import androidx.compose.ui.platform.LocalAccessibilityManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import kotlinx.coroutines.delay
import kotlin.math.roundToInt
import persona.core.designsystem.icons.PersonaIcons

/**
 * What a toast says about the thing just done (iOS `Toast.Style`): it chooses the icon, its colour, how long the toast stays
 * and the haptic it plays when none is named.
 */
enum class FeedbackStyle {
    Info, Success, Error;

    /** iOS plays success and error toasts' haptics; an info toast is quiet. */
    val haptic: Haptic? get() = when (this) { Info -> null; Success -> Haptic.Success; Error -> Haptic.Error }
}

/**
 * The one toast slot of a window (iOS `AppModel.toast`): the newest notice replaces the one showing, with no queue. The
 * host draws it ([JToastHost]); [show] plays its haptic.
 */
@Stable
class JToastState {
    var current: FeedbackNotice? by mutableStateOf(null)
        private set
    /** Bumps for every notice, so the same words shown again restart their time. */
    var serial by mutableStateOf(0)
        private set
    /** Once a notice is drawn at the list's bottom, it stays there for the rest of its stay. */
    var docked by mutableStateOf(false)
        private set

    private var presentedSerial = 0
    internal val pendingNotice: FeedbackNotice? get() = if (serial == presentedSerial) null else current

    internal fun markPresented() { presentedSerial = serial }

    fun show(notice: FeedbackNotice) {
        current = notice
        docked = false
        serial++
    }

    fun dockCurrent() {
        if (current != null) docked = true
    }

    fun dismiss(notice: FeedbackNotice) {
        if (current === notice) current = null
    }
}

@Composable
fun rememberToastState(): JToastState = remember { JToastState() }

class SheetToastHosts(private val window: JToastState) {
    private val hosts = mutableListOf<JToastState>()

    internal fun attach(host: JToastState) { hosts.add(host) }
    internal fun detach(host: JToastState) {
        hosts.remove(host)
        host.pendingNotice?.let(::show)
    }

    fun show(notice: FeedbackNotice) {
        (hosts.lastOrNull() ?: window).show(notice)
    }
}

val LocalSheetToastHosts = staticCompositionLocalOf<SheetToastHosts?> { null }

/** The list column that can host the window's toast at its bottom. */
@Stable
class ToastDockState {
    private var activeOwner by mutableStateOf<Any?>(null)
    private var activeBounds by mutableStateOf<GeometryRect?>(null)
    private var lastBounds by mutableStateOf<GeometryRect?>(null)
    val active: Boolean get() = activeOwner != null
    val bounds: GeometryRect? get() = activeBounds ?: lastBounds

    fun update(owner: Any, visible: Boolean, bounds: GeometryRect?) {
        if (visible) {
            activeOwner = owner
            if (bounds != null) lastBounds = bounds
            if (activeBounds != bounds) activeBounds = bounds
        } else if (activeOwner == owner) {
            activeOwner = null
            activeBounds = null
        }
    }

    fun remove(owner: Any) {
        if (activeOwner == owner) {
            activeOwner = null
            activeBounds = null
        }
    }
}

val LocalToastDock = staticCompositionLocalOf<ToastDockState?> { null }

@Composable
fun Modifier.inboxToastDock(dock: ToastDockState?, visible: Boolean): Modifier {
    if (dock == null) return this
    val owner = remember(dock) { Any() }
    val last = remember(dock) { arrayOfNulls<GeometryRect>(1) }
    DisposableEffect(dock, owner) { onDispose { dock.remove(owner) } }
    SideEffect { dock.update(owner, visible, last[0]) }
    return onGloballyPositioned { coordinates ->
        val bounds = coordinates.boundsInRoot()
        last[0] = bounds
        dock.update(owner, visible, bounds)
    }
}

/**
 * The least a toast with a button (Undo) stays (#18014, HIG-005): long enough to read it, find the button and press it.
 * Every Undo toast on Android uses this one value; none sets a shorter stay of its own.
 */
const val UndoToastMillis: Long = 8_000

/**
 * How long a toast stays before the accessibility timeout stretches it (iOS `ToastCapsule.shown`): [UndoToastMillis] with a
 * button (a longer stay a notice asks for is kept, a shorter one is raised to it), 4 s for an error, else 2.5 s.
 */
internal fun toastMillis(notice: FeedbackNotice): Long = when {
    notice.action != null || notice.secondary != null -> maxOf(notice.durationMillis ?: 0L, UndoToastMillis)
    else -> notice.durationMillis ?: if (notice.style == FeedbackStyle.Error) 4_000 else 2_500
}

/** How often a showing toast checks whether it is held (a screen reader's focus or the keyboard's on it). */
internal const val ToastHoldCheckMillis: Long = 250

/**
 * One toast's stay, counted only while nothing holds it (#18014): while TalkBack's focus (or the keyboard's) is on the
 * toast its time stands still, and it runs on from where it stopped once the focus leaves. Pure, so its rule is tested
 * without a clock.
 */
internal class ToastClock(val total: Long) {
    var elapsed: Long = 0
        private set
    val remaining: Long get() = (total - elapsed).coerceAtLeast(0)
    val done: Boolean get() = elapsed >= total

    /** [millis] passed; they count only when the toast was not [held]. */
    fun advance(millis: Long, held: Boolean) {
        if (!held) elapsed += millis
    }

    /** The next wait before [advance]: a check interval, never past the end. */
    fun nextStep(): Long = minOf(ToastHoldCheckMillis, remaining)
}

/** Whether the screen reader's focused node, its [focus] bounds, sits on the toast drawn at [toast] (same coordinates). */
internal fun screenReaderFocusOnToast(focus: Rect?, toast: Rect?): Boolean =
    focus != null && toast != null && !focus.isEmpty && toast.contains(focus.centerX(), focus.centerY())

/** This layout's bounds on the screen, in pixels, as a screen reader's node reports its own. */
private fun LayoutCoordinates.screenRect(): Rect {
    val at = positionOnScreen()
    return Rect(at.x.toInt(), at.y.toInt(), at.x.toInt() + size.width, at.y.toInt() + size.height)
}

/**
 * Where TalkBack's focus is in [view]'s window, or null when no screen reader explores the screen or nothing of this
 * window holds its focus. Asks the view's own accessibility node provider, as a screen reader does.
 */
private fun screenReaderFocusBounds(view: View, manager: AccessibilityManager?): Rect? {
    if (manager?.isEnabled != true) return null
    val node = view.accessibilityNodeProvider?.findFocus(AccessibilityNodeInfo.FOCUS_ACCESSIBILITY) ?: return null
    return Rect().also { node.getBoundsInScreen(it) }
}

/**
 * Top clearance below the status bar so window- and page-level toasts sit cleanly beneath
 * floating top bars ([ChatTopBar], [HomeNavigation], [PageBar]), matching iOS `ShellNavigationClearance`.
 */
val ToastTopBarClearance: Dp get() = Tokens.Space.xxl + Tokens.Space.xxl + Tokens.Space.m

/** Give the bottom host exactly the list column's bounds in the shared root. */
private fun Modifier.toastDockBounds(bounds: GeometryRect?): Modifier =
    if (bounds == null) fillMaxSize() else layout { measurable, constraints ->
        val left = bounds.left.roundToInt().coerceIn(0, constraints.maxWidth)
        val right = bounds.right.roundToInt().coerceIn(left, constraints.maxWidth)
        val top = bounds.top.roundToInt().coerceIn(0, constraints.maxHeight)
        val bottom = bounds.bottom.roundToInt().coerceIn(top, constraints.maxHeight)
        val content = measurable.measure(Constraints.fixed(right - left, bottom - top))
        layout(constraints.maxWidth, constraints.maxHeight) { content.place(left, top) }
    }

/**
 * The window's toast at the top of what it covers (iOS `ToastOverlay`): a capsule with the style's icon, the words and up
 * to two buttons, sliding in from the top over the content (it moves nothing). Only its buttons take touches; the rest of
 * the window keeps them. TalkBack announces it, and the system's accessibility timeout lengthens its stay. While TalkBack's
 * focus (or the keyboard's) is on it, its time stands still ([ToastClock], #18014).
 */
@Composable
fun JToastHost(state: JToastState, modifier: Modifier = Modifier, dock: ToastDockState? = null) {
    val notice = state.current
    val haptics = LocalHapticFeedback.current
    val accessibility = LocalAccessibilityManager.current
    val view = LocalView.current
    // Where the toast is on screen, and whether the keyboard's focus is in it: what holds its time.
    val toastBounds = remember { arrayOfNulls<Rect>(1) }
    var focused by remember { mutableStateOf(false) }
    val held = rememberUpdatedState(focused)
    LaunchedEffect(notice, state.serial) {
        notice ?: return@LaunchedEffect
        state.markPresented()
        (notice.haptic ?: notice.style.haptic)?.let { haptics.play(it) }
        val base = toastMillis(notice)
        val actionable = notice.action != null || notice.secondary != null
        val timeout = accessibility?.calculateRecommendedTimeoutMillis(base, containsIcons = true, containsText = true,
            containsControls = actionable) ?: base
        if (actionable) {
            val clock = ToastClock(timeout)
            val manager = view.context.getSystemService(AccessibilityManager::class.java)
            while (!clock.done) {
                val step = clock.nextStep()
                delay(step)
                clock.advance(step, held.value || screenReaderFocusOnToast(screenReaderFocusBounds(view, manager), toastBounds[0]))
            }
        } else {
            delay(timeout)
        }
        state.dismiss(notice)
    }
    val motion = PersonaTheme.motion
    // With reduced motion it is there, or gone, at once.
    val still = PersonaTheme.reduceMotion
    val bottom = dock != null && (dock.active || state.docked)
    SideEffect { if (dock?.active == true && notice != null) state.dockCurrent() }
    val hostModifier = if (bottom) Modifier.toastDockBounds(dock.bounds)
        .navigationBarsPadding().imePadding().padding(bottom = Tokens.Space.m) else modifier
    Box(hostModifier.fillMaxWidth(), contentAlignment = if (bottom) Alignment.BottomCenter else Alignment.TopCenter) {
        val direction = if (bottom) 1 else -1
        AnimatedVisibility(
            visible = notice != null,
            enter = if (still) EnterTransition.None else slideInVertically(motion.enter()) { direction * it } + fadeIn(motion.enter()),
            exit = if (still) ExitTransition.None else slideOutVertically(motion.enter()) { direction * it } + fadeOut(motion.enter()),
        ) {
            // The last notice stays drawn while it slides away.
            val shown = remember(notice) { notice } ?: return@AnimatedVisibility
            JToast(shown, dismiss = { state.dismiss(shown) }, modifier = Modifier
                .onGloballyPositioned { toastBounds[0] = it.screenRect() }
                .onFocusChanged { focused = it.hasFocus }
                .focusGroup())
        }
    }
}

/** One toast: the style's icon and the words on a floating capsule, then its buttons. */
@Composable
fun JToast(notice: FeedbackNotice, dismiss: () -> Unit, modifier: Modifier = Modifier) {
    val palette = PersonaTheme.palette
    val (icon, tint) = when (notice.style) {
        FeedbackStyle.Error -> PersonaIcons.errorFilled to palette.danger.dot
        FeedbackStyle.Success -> PersonaIcons.successFilled to palette.positive
        FeedbackStyle.Info -> PersonaIcons.infoFilled to palette.accent
    }
    Row(
        modifier.padding(horizontal = Tokens.Space.xl).testTag("toast")
            .floatingSurface(RoundedCornerShape(percent = 50))
            .semantics(mergeDescendants = notice.action == null && notice.secondary == null) { liveRegion = LiveRegionMode.Polite }
            .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JIcon(icon, null, size = Tokens.Size.iconXS, tint = tint, selected = true, decorative = true)
        Text(notice.message, Modifier.weight(1f, fill = false), style = PersonaTheme.type.labelSmall, color = palette.ink,
            maxLines = 3, overflow = TextOverflow.Ellipsis)
        // Its buttons as iOS draws them: the accent's words, semibold. They keep the capsule's height; Compose stretches
        // their touch area to Android's 48dp floor (the 44pt of HIG-005; TouchTargetTest "toast action").
        for (action in listOfNotNull(notice.secondary, notice.action)) {
            Text(action.label, Modifier.clip(RoundedCornerShape(percent = 50)).clickable(role = Role.Button) { dismiss(); action.run() }
                .padding(horizontal = Tokens.Space.xs), style = PersonaTheme.type.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                color = palette.accent, maxLines = 1)
        }
    }
}
