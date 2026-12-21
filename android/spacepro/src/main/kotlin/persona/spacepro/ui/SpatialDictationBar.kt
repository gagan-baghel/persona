package persona.spacepro.ui

import android.view.MotionEvent
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.AwaitPointerEventScope
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.input.pointer.util.addPointerInputChange
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.StateFlow
import persona.spacepro.R
import persona.spacepro.state.VoiceCaptureStatus
import persona.spacepro.state.VoiceMeterFrame

/**
 * Thresholds matching Persona Android's `DictationMic.kt` and iOS `DictationHold.swift` (`DESIGN_SYSTEM.md` §4.2):
 * hold >= 300 ms to dictate while pressed, drag left to cancel, release to keep joined into draft.
 */
object SpatialDictationHold {
    const val HOLD_MILLIS = 300L
    const val CANCEL_DRAG_DP = -150f
    const val RELEASE_CANCEL_DP = -100f
    const val FLICK_CANCEL_VEL = -400f

    fun shouldCancel(dxDp: Float, release: Boolean, velocityX: Float = 0f): Boolean =
        if (release) dxDp < RELEASE_CANCEL_DP || velocityX < FLICK_CANCEL_VEL else dxDp < CANCEL_DRAG_DP

    /**
     * Joins [heard] onto [draft] matching Persona's CJK-safe dictation spacing:
     * inserts one ASCII space when an ASCII word or sentence-punctuation joins an ASCII word/digit;
     * CJK joins directly without spurious spaces.
     */
    fun joinDraft(draft: String, heard: String): String {
        val addition = heard.trim()
        if (addition.isEmpty()) return draft
        if (draft.isBlank()) return addition
        val base = draft.trimEnd()
        val last = base.last()
        val first = addition.first()
        val asciiBoundary = last.code < 128 && (last.isLetterOrDigit() || last in ",.;:!?")
        val needSpace = asciiBoundary && first.code < 128 && first.isLetterOrDigit()
        return if (needSpace) "$base $addition" else "$base$addition"
    }
}

/** Wrapper distinguishing pointer-stolen / ACTION_CANCEL (`change == null`) from timeout (`null`). */
private class MicPointerEnd(val change: PointerInputChange? = null)

private suspend fun AwaitPointerEventScope.trackMicPointer(
    down: PointerInputChange,
    tracker: VelocityTracker,
    onMoveDx: (Float) -> Unit,
): MicPointerEnd {
    while (true) {
        val event = awaitPointerEvent(PointerEventPass.Initial)
        val change = event.changes.firstOrNull { it.id == down.id } ?: return MicPointerEnd()
        if (change.isConsumed) return MicPointerEnd()
        change.consume()
        if (!change.pressed && (event.motionEvent == null || event.motionEvent?.actionMasked == MotionEvent.ACTION_CANCEL)) {
            return MicPointerEnd()
        }
        tracker.addPointerInputChange(change)
        if (!change.pressed) return MicPointerEnd(change)
        onMoveDx(change.position.x - down.position.x)
    }
}

/**
 * Compact WeChat / Persona-aligned mic button sitting right beside Send inside every composer:
 * - Tap (< 300 ms): opens the in-place `SpatialInlineDictationBar` (`[✕] ● 0:04 ── wave ── [■] [↑]`).
 * - Hold (>= 300 ms, even while motionless): dictates while pressed; release keeps text in draft; slide left cancels.
 */
@Composable
fun SpatialDictationMicButton(
    onTap: () -> Unit,
    onHoldStart: () -> Long,
    onHoldEnd: (cancelled: Boolean, captureToken: Long?) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val confirmHaptic = rememberSpatialConfirmHaptic()
    val playSound = rememberSpatialAudioFeedback()
    val desc = stringResource(R.string.spacepro_composer_dictate_desc)
    val currentOnTap by rememberUpdatedState(onTap)
    val currentOnHoldStart by rememberUpdatedState(onHoldStart)
    val currentOnHoldEnd by rememberUpdatedState(onHoldEnd)
    var holding by remember { mutableStateOf(false) }

    // Stable pointerInput(Unit) key prevents partial-transcript recompositions from aborting an active hold.
    val gestureModifier = Modifier.pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            down.consume()
            val tracker = VelocityTracker().also { it.addPointerInputChange(down) }
            var enteredHold = false
            var holdResolved = false
            var holdToken: Long? = null

            try {
                // Uses AwaitPointerEventScope.withTimeoutOrNull (Compose member required under
                // @RestrictsSuspension; kotlinx.coroutines.withTimeoutOrNull is neither needed nor valid here,
                // matching android/feature/chat/src/main/kotlin/persona/feature/chat/DictationMic.kt).
                val quickEnd = this@awaitEachGesture.withTimeoutOrNull(SpatialDictationHold.HOLD_MILLIS) {
                    trackMicPointer(down, tracker) {}
                }
                if (quickEnd != null) {
                    // Only a real finger lift triggers tap; ACTION_CANCEL / stolen pointer is ignored.
                    if (quickEnd.change != null) {
                        confirmHaptic()
                        playSound(SpatialSoundCue.On)
                        currentOnTap()
                    }
                } else {
                    enteredHold = true
                    holding = true
                    confirmHaptic()
                    playSound(SpatialSoundCue.On)
                    holdToken = currentOnHoldStart().takeIf { it > 0L }
                    var draggedOut = false
                    val releaseEnd = trackMicPointer(down, tracker) { dxPx ->
                        if (!draggedOut && SpatialDictationHold.shouldCancel(dxPx / density, release = false)) {
                            draggedOut = true
                        }
                    }
                    val releaseChange = releaseEnd.change
                    val drop = draggedOut || (
                        releaseChange != null && SpatialDictationHold.shouldCancel(
                            dxDp = (releaseChange.position.x - down.position.x) / density,
                            release = true,
                            velocityX = tracker.calculateVelocity().x / density,
                        )
                    )
                    holdResolved = true
                    holding = false
                    playSound(if (drop) SpatialSoundCue.Close else SpatialSoundCue.Off)
                    currentOnHoldEnd(drop, holdToken)
                }
            } finally {
                if (enteredHold && !holdResolved) {
                    holding = false
                    currentOnHoldEnd(false, holdToken)
                }
            }
        }
    }

    Box(
        modifier = modifier
            .spatialIconTarget()
            .clip(CircleShape)
            .background(if (holding) palette.accent else palette.controlFill)
            .spatialControlFocus(SpatialTokens.PillRadius)
            .spatialHoverEffect()
            .then(gestureModifier)
            .semantics {
                contentDescription = desc
                role = Role.Button
                onClick(label = desc) {
                    confirmHaptic()
                    playSound(SpatialSoundCue.On)
                    currentOnTap()
                    true
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        SpatialLeadingIcon(
            drawableRes = R.drawable.ic_lucide_mic,
            tint = if (holding) Color.White else palette.secondaryInk,
        )
    }
}

/**
 * Persona canonical inline dictation bar (`DictationBar.swift` / `DictationBar.tsx`):
 * replaces the composer's action row in-place with `[✕]  ● 0:04  ── wave ──  [■] [↑]`.
 * Zero layout thrash: reads `meterFlow` directly inside a single `Canvas`.
 */
@Composable
fun SpatialInlineDictationBar(
    status: VoiceCaptureStatus,
    meterFlow: StateFlow<VoiceMeterFrame>,
    canSend: Boolean,
    onCancel: () -> Unit,
    onStopKeep: () -> Unit,
    onSend: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val confirmHaptic = rememberSpatialConfirmHaptic()
    val playSound = rememberSpatialAudioFeedback()
    val listening = status == VoiceCaptureStatus.Listening
    val finishing = status == VoiceCaptureStatus.Processing

    var elapsedSeconds by remember(listening) { mutableIntStateOf(0) }
    LaunchedEffect(listening) {
        if (!listening) return@LaunchedEffect
        while (true) {
            delay(1_000L)
            elapsedSeconds++
        }
    }

    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // [✕] Cancel and drop heard words (restores original draft untouched)
        SpatialSecondaryIconButton(
            onClick = {
                playSound(SpatialSoundCue.Close)
                onCancel()
            },
            modifier = Modifier.spatialIconTarget(),
        ) {
            SpatialLeadingIcon(
                drawableRes = R.drawable.ic_spacepro_close,
                contentDescription = stringResource(R.string.spacepro_cancel),
                tint = palette.secondaryInk,
            )
        }

        // Recording indicator dot + elapsed timer
        StatusDot(
            color = if (listening) palette.dangerAccent else palette.tertiaryInk,
            size = 8.dp,
        )
        Text(
            text = if (finishing) {
                stringResource(R.string.spacepro_voice_orb_processing_title)
            } else {
                "${elapsedSeconds / 60}:${(elapsedSeconds % 60).toString().padStart(2, '0')}"
            },
            style = spatialMetaStyle(),
            color = PicoTheme.colorScheme.labelSecondary,
            maxLines = 1,
        )

        // Zero-layout-thrash single-Canvas live waveform
        SpatialWaveformCanvas(
            meterFlow = meterFlow,
            active = listening,
            modifier = Modifier
                .weight(1f)
                .height(36.dp),
        )

        // [■] Stop & keep words in draft (sits in the exact spot of the mic button)
        val stopLabel = stringResource(R.string.spacepro_voice_orb_stop)
        Box(
            modifier = Modifier
                .spatialIconTarget()
                .clip(CircleShape)
                .background(palette.controlFill)
                .spatialControlFocus(SpatialTokens.PillRadius)
                .spatialHoverEffect()
                .clickable(enabled = !finishing, role = Role.Button) {
                    confirmHaptic()
                    playSound(SpatialSoundCue.Off)
                    onStopKeep()
                }
                .semantics { contentDescription = stopLabel },
            contentAlignment = Alignment.Center,
        ) {
            SpatialLeadingIcon(
                drawableRes = R.drawable.ic_spacepro_stop,
                tint = palette.primaryInk,
            )
        }

        // [↑] Stop, join into draft, and send immediately
        val sendLabel = stringResource(R.string.spacepro_send)
        Box(
            modifier = Modifier
                .spatialIconTarget()
                .clip(CircleShape)
                .background(if (canSend && !finishing) palette.accent else palette.controlFill)
                .spatialControlFocus(SpatialTokens.PillRadius)
                .spatialHoverEffect()
                .clickable(enabled = canSend && !finishing, role = Role.Button) {
                    confirmHaptic()
                    playSound(SpatialSoundCue.Success)
                    onSend()
                }
                .semantics { contentDescription = sendLabel },
            contentAlignment = Alignment.Center,
        ) {
            SpatialLeadingIcon(
                drawableRes = R.drawable.ic_lucide_arrow_up,
                tint = if (canSend && !finishing) Color.White else palette.secondaryInk,
            )
        }
    }
}

/**
 * Single-Canvas 16-bar speech waveform driven directly by [meterFlow] (zero Box relayouts, zero spring coroutines).
 * Collects [meterFlow] locally inside this leaf composable so parent windows never recompose at 30 Hz.
 */
@Composable
fun SpatialWaveformCanvas(
    meterFlow: StateFlow<VoiceMeterFrame>,
    active: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = LocalSpatialPalette.current
    val meter by meterFlow.collectAsState()
    val activeColor = if (meter.speechDetected) palette.accent else palette.unreadDot
    val idleColor = palette.tertiaryInk.copy(alpha = 0.35f)
    val trackFill = palette.readingInset

    Canvas(
        modifier = modifier
            .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
            .background(trackFill)
            .padding(horizontal = 14.dp, vertical = 6.dp),
    ) {
        val barCount = 16
        val bands = meter.bands
        val rms = if (active) meter.rms else 0f
        val barWidth = 5.dp.toPx()
        val gap = if (barCount > 1) {
            ((size.width - barCount * barWidth) / (barCount - 1)).coerceIn(3.dp.toPx(), 10.dp.toPx())
        } else {
            0f
        }
        val totalWidth = barCount * barWidth + (barCount - 1) * gap
        val startX = (size.width - totalWidth) * 0.5f
        val maxBarHeight = size.height
        val corner = CornerRadius(barWidth * 0.5f, barWidth * 0.5f)

        for (i in 0 until barCount) {
            val raw = if (i < bands.size) bands[i] else 0f
            val centerWeight = 1f - kotlin.math.abs((i - (barCount - 1) / 2f) / (barCount / 2f)) * 0.42f
            val frac = if (active) {
                (0.16f + (raw * 0.72f + rms * 0.42f) * centerWeight).coerceIn(0.16f, 1f)
            } else {
                0.16f
            }
            val h = maxBarHeight * frac
            val x = startX + i * (barWidth + gap)
            val y = (size.height - h) * 0.5f
            val color = if (active) activeColor.copy(alpha = 0.50f + 0.50f * frac) else idleColor
            drawRoundRect(
                color = color,
                topLeft = Offset(x, y),
                size = Size(barWidth, h),
                cornerRadius = corner,
            )
        }
    }
}
