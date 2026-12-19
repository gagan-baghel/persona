package persona.core.designsystem

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FiniteAnimationSpec
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerEventType
import androidx.compose.ui.input.pointer.PointerInputScope
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.input.pointer.util.addPointerInputChange
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsPropertyKey
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.roundToInt
import kotlin.math.sign
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.designsystem.icons.PhIcon

/**
 * The mark iOS puts on a row that swipes (`SwipeRowMark`, `AssistantSidebar.swift:719`, applied at line 1802).
 * The open drawer yields a leftward drag on a node that carries it (line 500), including when the row sits in a
 * vertical list that would otherwise take the move (lines 540-544). The key draws nothing.
 */
val SwipeRowMark = SemanticsPropertyKey<Unit>("SwipeRowMark")

/** Marks a swipe row whose action button is currently revealed so an open drawer yields a collapse swipe back. */
internal val SwipeRowRevealed = SemanticsPropertyKey<Boolean>("SwipeRowRevealed")

/**
 * The tint iOS gives a swipe action (`.tint(Theme.positive)` for finishing something, `.tint(Theme.accent)` for putting it
 * back). Glass draws the action as a fill of that colour; Brief and Board keep their neutral backing.
 */
enum class SwipeTone { Accent, Positive }

/**
 * A swipe gesture on a row. A gentle swipe settles open revealing the action button so a tap confirms it, while a deep
 * full swipe triggers [onTrigger] directly and resets, matching iOS `.swipeActions(allowsFullSwipe: true)`.
 * [destructive] ones ("Close") are drawn in the danger colour instead of the status's. [tone] (Glass only) fills the
 * action with iOS's tint, its icon and words in the colour the palette sets on that fill; without one, or in Brief and
 * Board, the action is drawn in its [status]'s colour.
 */
@Immutable
data class SwipeAction(
    val label: String, val icon: PhIcon, val status: Status, val onTrigger: () -> Unit, val destructive: Boolean = false,
    val tone: SwipeTone? = null,
)

/** What a revealed swipe action is painted with: the fill behind it, the colour of its icon and words, and whether the fill is a tint. */
internal data class SwipeColors(val fill: Color, val content: Color, val tinted: Boolean = false)

/** The contrast iOS holds white on its tints to (decision 2 of #4194: white on the accent, 3.5:1). */
private const val WhiteOnTintFloor = 3.5

private const val FullSwipeFraction = 0.58f
private const val MaxRevealFraction = 0.45f
private const val RevealOpenFraction = 0.40f
private const val CollapseKeepFraction = 0.65f
private const val FlickTouchWidthsPerSecond = 6.25f
private const val MinFlickDistanceTouchFraction = 0.35f

internal enum class SwipeSide { None, Start, End }

/**
 * The colours of [action] revealed: on Glass a [SwipeTone] fills it with iOS's tint, its icon and words white as iOS draws
 * them, wherever white reads at [WhiteOnTintFloor] (the accent, the positive green in light), else in the words the palette
 * sets on that fill (the bright positive green in dark); every other action, and Brief and Board, keep the neutral backing
 * and the action's own colour.
 */
internal fun PersonaPalette.swipeColors(action: SwipeAction, glass: Boolean): SwipeColors = when {
    action.destructive || !glass -> neutral(action)
    action.tone == SwipeTone.Accent -> SwipeColors(accent, onAccent, tinted = true)
    action.tone == SwipeTone.Positive -> SwipeColors(positive,
        if (ExtensionThemeColors.contrast(onAccent, positive) >= WhiteOnTintFloor) onAccent
        else positiveRole?.onDot ?: ExtensionThemeColors.on(positive), tinted = true)
    else -> neutral(action)
}

private fun PersonaPalette.neutral(action: SwipeAction) =
    SwipeColors(statusSurface, if (action.destructive) danger.text else status(action.status).text)

/** The actions of the [JSwipeActions] around a row, as a screen reader's custom actions; a row puts them on its own node. */
private val LocalSwipeActions = compositionLocalOf<List<CustomAccessibilityAction>> { emptyList() }

/**
 * Puts the actions of the [JSwipeActions] around this row on the row's own node, as custom accessibility actions: a
 * screen reader (TalkBack) or switch access cannot swipe, and reaches the same actions from the row's Actions menu. A
 * row inside [JSwipeActions] applies it to the node that carries its click, since only that node takes the focus (an
 * ancestor's custom actions are not reached); outside one, or while the swipe has no actions, it adds nothing.
 */
fun Modifier.swipeActionSemantics(): Modifier = composed {
    val actions = LocalSwipeActions.current
    if (actions.isEmpty()) this else semantics { customActions = actions }
}

private class SwipeRuntime {
    val anim = Animatable(0f)
    var settledSide by mutableStateOf(SwipeSide.None)
    var dragging by mutableStateOf(false)
    var dragOffset by mutableFloatStateOf(0f)
    var rowWidthPx by mutableIntStateOf(0)
    var startButtonWidthPx by mutableIntStateOf(0)
    var endButtonWidthPx by mutableIntStateOf(0)

    val shownOffset: Float
        get() = if (dragging) dragOffset else anim.value

    val isRevealed: Boolean
        get() = settledSide != SwipeSide.None || abs(shownOffset) > 1f

    fun revealOffsetPx(side: SwipeSide, minTouchPx: Float, gapInsetPx: Float): Float {
        if (side == SwipeSide.None) return 0f
        val maxReveal = if (rowWidthPx > 0) max(minTouchPx, rowWidthPx * MaxRevealFraction) else minTouchPx * 2f
        val measured = if (side == SwipeSide.Start) startButtonWidthPx else endButtonWidthPx
        val buttonWidth = (if (measured > 0) measured.toFloat() else minTouchPx * 2f).coerceIn(minTouchPx, maxReveal)
        return (buttonWidth + gapInsetPx).coerceAtMost(max(minTouchPx, if (rowWidthPx > 0) rowWidthPx * 0.48f else buttonWidth + gapInsetPx))
    }

    fun fullSwipeThresholdPx(side: SwipeSide, minTouchPx: Float, gapInsetPx: Float): Float {
        val reveal = revealOffsetPx(side, minTouchPx, gapInsetPx)
        val byWidth = if (rowWidthPx > 0) rowWidthPx * FullSwipeFraction else reveal + minTouchPx
        return max(byWidth, reveal + minTouchPx * 0.25f)
    }
}

@Composable
fun JSwipeActions(
    modifier: Modifier = Modifier,
    start: SwipeAction? = null,
    end: SwipeAction? = null,
    content: @Composable () -> Unit,
) {
    if (start == null && end == null) return Box(modifier) { content() }
    val palette = PersonaTheme.palette
    val glass = PersonaTheme.style == AppStyle.Glass
    val reduceMotion = PersonaTheme.reduceMotion
    val enterSpec = PersonaTheme.motion.enter<Float>()
    val settleSpec: FiniteAnimationSpec<Float> = if (reduceMotion) SharedMotion.instant() else enterSpec
    val density = LocalDensity.current
    val rtl = LocalLayoutDirection.current == LayoutDirection.Rtl
    val dirSign = if (rtl) -1f else 1f
    val haptics = rememberHaptics()
    val scope = rememberCoroutineScope()
    val runtime = remember { SwipeRuntime() }
    val actions = rememberUpdatedState(start to end)
    val latestSpec = rememberUpdatedState(settleSpec)
    val latestHaptics = rememberUpdatedState(haptics)
    val minTouchPx = with(density) { Tokens.MinTouch.android.toPx() }
    val gapInsetPx = with(density) { Tokens.Space.xs.toPx() }

    LaunchedEffect(start != null, end != null) {
        if ((start == null && (runtime.settledSide == SwipeSide.Start || runtime.shownOffset > 0f)) ||
            (end == null && (runtime.settledSide == SwipeSide.End || runtime.shownOffset < 0f))
        ) {
            runtime.settledSide = SwipeSide.None
            runtime.dragging = false
            runtime.anim.snapTo(0f)
        }
    }

    LaunchedEffect(runtime.settledSide, runtime.rowWidthPx, runtime.startButtonWidthPx, runtime.endButtonWidthPx) {
        val side = runtime.settledSide
        if (side != SwipeSide.None && !runtime.dragging) {
            val sideSign = if (side == SwipeSide.Start) 1f else -1f
            val target = sideSign * runtime.revealOffsetPx(side, minTouchPx, gapInsetPx)
            if (abs(runtime.anim.targetValue - target) > 0.5f) {
                runtime.anim.animateTo(target, latestSpec.value)
            }
        }
    }

    // The same actions for a screen reader. Kept while the labels hold, so a row that redraws with the same actions does not
    // redraw its readers; each runs the latest action, as the gesture does.
    val screenReader = remember(start?.label, end?.label) {
        listOfNotNull(
            start?.let { CustomAccessibilityAction(it.label) { actions.value.first?.onTrigger?.invoke(); true } },
            end?.let { CustomAccessibilityAction(it.label) { actions.value.second?.onTrigger?.invoke(); true } },
        )
    }

    fun collapse() {
        runtime.settledSide = SwipeSide.None
        scope.launch {
            if (runtime.dragging) {
                runtime.anim.snapTo(runtime.dragOffset)
                runtime.dragging = false
            }
            runtime.anim.animateTo(0f, latestSpec.value)
        }
    }

    fun fireAndReset(side: SwipeSide, fromOffset: Float? = null) {
        val action = when (side) {
            SwipeSide.Start -> actions.value.first
            SwipeSide.End -> actions.value.second
            SwipeSide.None -> null
        }
        runtime.settledSide = SwipeSide.None
        scope.launch {
            if (fromOffset != null) {
                runtime.anim.snapTo(fromOffset)
                runtime.dragging = false
            }
            try {
                action?.onTrigger?.invoke()
            } finally {
                runtime.anim.animateTo(0f, latestSpec.value)
            }
        }
    }

    val shownOffset = runtime.shownOffset
    val revealed = runtime.isRevealed
    val activeAction = when {
        shownOffset > 0f -> start
        shownOffset < 0f -> end
        else -> null
    }

    CompositionLocalProvider(LocalSwipeActions provides screenReader) {
        Box(
            modifier = modifier
                .defaultMinSize(minHeight = Tokens.MinTouch.android)
                .clipToBounds()
                .onSizeChanged { runtime.rowWidthPx = it.width }
                .semantics {
                    this[SwipeRowMark] = Unit
                    if (revealed) this[SwipeRowRevealed] = true
                }
                .pointerInput(start != null, end != null, dirSign, minTouchPx, gapInsetPx) {
                    trackHorizontalSwipe(
                        runtime = runtime,
                        hasStart = start != null,
                        hasEnd = end != null,
                        dirSign = dirSign,
                        minTouchPx = minTouchPx,
                        gapInsetPx = gapInsetPx,
                        scope = scope,
                        specOf = { latestSpec.value },
                        onArmFullSwipe = { latestHaptics.value(Haptic.Tap) },
                        onFullSwipe = { side, finalOffset -> fireAndReset(side, finalOffset) },
                    )
                },
        ) {
            // Only while open or dragging, and only in the gap the row leaves: rows without a fill of their own (the
            // Agents tree in glass and brief) and translucent ones would otherwise show the action colour under words.
            if (activeAction != null && abs(shownOffset) > gapInsetPx) {
                val colors = palette.swipeColors(activeAction, glass)
                val fromEnd = shownOffset < 0f
                val buttonWidth = with(density) { max(0f, abs(shownOffset) - gapInsetPx).toDp() }
                val maxRevealDp = with(density) {
                    (if (runtime.rowWidthPx > 0) max(minTouchPx, runtime.rowWidthPx * MaxRevealFraction) else minTouchPx * 3f).toDp()
                }
                Box(
                    Modifier.matchParentSize(),
                    contentAlignment = if (fromEnd) Alignment.CenterEnd else Alignment.CenterStart,
                ) {
                    Box(
                        Modifier
                            .fillMaxHeight()
                            .width(buttonWidth)
                            .clip(PersonaTheme.shapes.cardShape)
                            .background(colors.fill)
                            .then(
                                if (runtime.settledSide != SwipeSide.None) {
                                    Modifier.clickable(role = Role.Button) {
                                        fireAndReset(if (fromEnd) SwipeSide.End else SwipeSide.Start)
                                    }
                                } else Modifier,
                            ),
                        contentAlignment = if (fromEnd) Alignment.CenterEnd else Alignment.CenterStart,
                    ) {
                        Row(
                            Modifier
                                .wrapContentWidth(if (fromEnd) Alignment.End else Alignment.Start, unbounded = true)
                                .widthIn(max = maxRevealDp)
                                .defaultMinSize(minWidth = Tokens.MinTouch.android, minHeight = Tokens.MinTouch.android)
                                .onSizeChanged { size ->
                                    if (fromEnd) runtime.endButtonWidthPx = size.width else runtime.startButtonWidthPx = size.width
                                }
                                .padding(horizontal = 24.dp.dense),
                            horizontalArrangement = Arrangement.Center,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            // A tint is a fill with plain marks on it, as iOS draws them; the neutral backing keeps the filled mark.
                            JIcon(activeAction.icon, null, size = 22.dp, tint = colors.content, selected = !colors.tinted)
                            Spacer(Modifier.width(8.dp.dense))
                            Text(
                                activeAction.label,
                                style = PersonaTheme.type.label,
                                color = colors.content,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
            Box(
                Modifier
                    .offset { IntOffset((shownOffset * dirSign).roundToInt(), 0) }
                    .pointerInput(Unit) {
                        interceptRevealedBodyTap(runtime, onCollapse = ::collapse)
                    },
            ) {
                content()
            }
        }
    }
}

private suspend fun PointerInputScope.interceptRevealedBodyTap(
    runtime: SwipeRuntime,
    onCollapse: () -> Unit,
) {
    val slop = viewConfiguration.touchSlop
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        if (runtime.settledSide == SwipeSide.None && abs(runtime.shownOffset) <= 1f) return@awaitEachGesture
        // Block the row's own click / long-press while a swipe button is revealed; a tap collapses the button first.
        down.consume()
        val pointer = down.id
        val origin = down.position
        var movedPastSlop = false
        while (true) {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            if (runtime.dragging) return@awaitEachGesture
            val change = event.changes.firstOrNull { it.id == pointer } ?: return@awaitEachGesture
            if (!change.pressed) {
                change.consume()
                if (!movedPastSlop && event.type != PointerEventType.Exit) {
                    onCollapse()
                }
                return@awaitEachGesture
            }
            if (hypot(change.position.x - origin.x, change.position.y - origin.y) >= slop) {
                movedPastSlop = true
            }
        }
    }
}

private suspend fun PointerInputScope.trackHorizontalSwipe(
    runtime: SwipeRuntime,
    hasStart: Boolean,
    hasEnd: Boolean,
    dirSign: Float,
    minTouchPx: Float,
    gapInsetPx: Float,
    scope: CoroutineScope,
    specOf: () -> FiniteAnimationSpec<Float>,
    onArmFullSwipe: () -> Unit,
    onFullSwipe: (SwipeSide, Float) -> Unit,
) {
    val slop = viewConfiguration.touchSlop
    val flickVelocity = minTouchPx * FlickTouchWidthsPerSecond
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        val pointer = down.id
        val origin = down.position
        val startedSide = runtime.settledSide
        val startOffset = runtime.shownOffset
        val tracker = VelocityTracker()
        tracker.addPointerInputChange(down)
        var took = false
        var blockedSwipe = false
        var slopSign = 0f
        var armed = false

        fun clampLogical(raw: Float): Float {
            val maxBound = if (runtime.rowWidthPx > 0) runtime.rowWidthPx.toFloat() else Float.MAX_VALUE
            val minVal = when {
                startedSide == SwipeSide.Start -> 0f
                hasEnd -> -maxBound
                else -> 0f
            }
            val maxVal = when {
                startedSide == SwipeSide.End -> 0f
                hasStart -> maxBound
                else -> 0f
            }
            return raw.coerceIn(minVal, maxVal)
        }

        while (true) {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            val change = event.changes.firstOrNull { it.id == pointer }
            if (change == null || !change.pressed) {
                if (blockedSwipe) {
                    change?.consume()
                } else if (took) {
                    val cancelled = change == null || change.isConsumed
                    change?.consume()
                    val finalOffset = runtime.dragOffset
                    if (cancelled) {
                        val restTarget = when (startedSide) {
                            SwipeSide.Start -> runtime.revealOffsetPx(SwipeSide.Start, minTouchPx, gapInsetPx)
                            SwipeSide.End -> -runtime.revealOffsetPx(SwipeSide.End, minTouchPx, gapInsetPx)
                            SwipeSide.None -> 0f
                        }
                        scope.launch {
                            runtime.anim.snapTo(finalOffset)
                            runtime.dragging = false
                            runtime.anim.animateTo(restTarget, specOf())
                        }
                    } else {
                        val vx = tracker.calculateVelocity().x * dirSign
                        val side = when {
                            finalOffset > 0f -> SwipeSide.Start
                            finalOffset < 0f -> SwipeSide.End
                            else -> SwipeSide.None
                        }
                        val distance = abs(finalOffset)
                        val fullThreshold = runtime.fullSwipeThresholdPx(side, minTouchPx, gapInsetPx)
                        if (side != SwipeSide.None && runtime.rowWidthPx > 0 && distance >= fullThreshold) {
                            onFullSwipe(side, finalOffset)
                        } else if (side == SwipeSide.None) {
                            runtime.settledSide = SwipeSide.None
                            scope.launch {
                                runtime.anim.snapTo(finalOffset)
                                runtime.dragging = false
                                runtime.anim.animateTo(0f, specOf())
                            }
                        } else {
                            val revealOffset = runtime.revealOffsetPx(side, minTouchPx, gapInsetPx)
                            val openingSign = if (side == SwipeSide.Start) 1f else -1f
                            val openingVelocity = vx * openingSign
                            val shouldStayOpen = if (startedSide == side) {
                                openingVelocity > -flickVelocity * 0.5f && distance >= revealOffset * CollapseKeepFraction
                            } else {
                                val flickedOpen = openingVelocity >= flickVelocity &&
                                    distance >= minTouchPx * MinFlickDistanceTouchFraction
                                val draggedOpen = distance >= revealOffset * RevealOpenFraction &&
                                    openingVelocity >= -flickVelocity * 0.5f
                                flickedOpen || draggedOpen
                            }
                            val targetSide = if (shouldStayOpen) side else SwipeSide.None
                            val targetOffset = if (shouldStayOpen) openingSign * revealOffset else 0f
                            runtime.settledSide = targetSide
                            scope.launch {
                                runtime.anim.snapTo(finalOffset)
                                runtime.dragging = false
                                runtime.anim.animateTo(targetOffset, specOf())
                            }
                        }
                    }
                }
                break
            }
            if (!took && !blockedSwipe && change.isConsumed) break
            val dx = change.position.x - origin.x
            val dy = change.position.y - origin.y
            tracker.addPointerInputChange(change)
            if (blockedSwipe) {
                change.consume()
            } else if (!took) {
                if (hypot(dx, dy) < slop) continue
                if (abs(dx) <= abs(dy)) break
                if (change.uptimeMillis - down.uptimeMillis >= viewConfiguration.longPressTimeoutMillis) break
                val logicalDx = dx * dirSign
                val canMove = when {
                    startedSide == SwipeSide.Start -> hasStart || logicalDx < 0f
                    startedSide == SwipeSide.End -> hasEnd || logicalDx > 0f
                    logicalDx > 0f -> hasStart
                    logicalDx < 0f -> hasEnd
                    else -> false
                }
                if (!canMove) {
                    blockedSwipe = true
                    change.consume()
                    continue
                }
                val next = clampLogical(startOffset + (logicalDx - sign(logicalDx) * slop))
                if (next == startOffset && startOffset == 0f) {
                    blockedSwipe = true
                    change.consume()
                    continue
                }
                took = true
                slopSign = sign(logicalDx)
                runtime.dragOffset = next
                runtime.dragging = true
                scope.launch { runtime.anim.stop() }
                val activeSide = if (next > 0f) SwipeSide.Start else if (next < 0f) SwipeSide.End else SwipeSide.None
                armed = activeSide != SwipeSide.None && runtime.rowWidthPx > 0 &&
                    abs(next) >= runtime.fullSwipeThresholdPx(activeSide, minTouchPx, gapInsetPx)
                if (armed) onArmFullSwipe()
                change.consume()
            } else {
                val logicalDx = dx * dirSign - slopSign * slop
                val next = clampLogical(startOffset + logicalDx)
                runtime.dragOffset = next
                val activeSide = if (next > 0f) SwipeSide.Start else if (next < 0f) SwipeSide.End else SwipeSide.None
                val nowArmed = activeSide != SwipeSide.None && runtime.rowWidthPx > 0 &&
                    abs(next) >= runtime.fullSwipeThresholdPx(activeSide, minTouchPx, gapInsetPx)
                if (nowArmed != armed) {
                    armed = nowArmed
                    if (nowArmed) onArmFullSwipe()
                }
                change.consume()
            }
        }
    }
}
