package persona.module.knowledge

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.api.MeetingAttendanceRole
import persona.core.contracts.api.MeetingLiveRoomState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JRow
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSpinner
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.core.designsystem.text

/**
 * Pure state machine for Persona's Participant / Listener attendance role on a live meeting-bot recording
 * (#28521, aligned with iOS `HubMeetingAttendanceState` #28520 and server/web #27632).
 */
internal data class MeetingAttendanceState(
    /** Role last confirmed by the hub (`GET …/live?parts=room` or `PUT …/attendance`). */
    val hubRole: MeetingAttendanceRole? = null,
    /** True only while a live server-hosted capture reports `can_speak: true`. */
    val canSpeak: Boolean = false,
    /** Why Persona cannot speak while `canSpeak == false`, if the hub reports one. */
    val speakUnavailable: String? = null,
    /** True when the hub reports room state `ended` or `deleted`. */
    val roomEnded: Boolean = false,
    /** Optimistic pick while `PUT …/attendance` is in flight; displayed immediately. */
    val pending: MeetingAttendanceRole? = null,
    /** Inline failure reason shown directly under the Persona row until the next switch. */
    val problem: UiText? = null,
    /** Highest `room` revision seen from live reads; older `meeting_live` events are ignored. */
    val roomRev: Long? = null,
    /** Monotonic count of switches started; a read from an older epoch never overwrites a newer switch. */
    val writes: Int = 0,
    /** True when the repository does not support live room reads. */
    val unsupported: Boolean = false,
) {
    val busy: Boolean get() = pending != null

    /** Displayed role: pending optimistic pick, else hub's live role, else recording metadata fallback. */
    fun shown(fallback: MeetingAttendanceRole?): MeetingAttendanceRole? = pending ?: hubRole ?: fallback

    /**
     * Switch control is offered only while the meeting runs (recording not ended/complete/trimmed, room not ended),
     * recording writes are active, and the hub reports `can_speak == true`.
     */
    fun offersSwitch(recordingEnded: Boolean, recordingWritable: Boolean = true): Boolean =
        recordingWritable && canSpeak && !roomEnded && !recordingEnded

    /**
     * Applies a `GET …/live?parts=room` response unless a switch started at or after [epoch] overtook it.
     * Returns the next state and whether the read was accepted.
     */
    fun applyRead(answer: MeetingLiveRoomState, epoch: Int): Pair<MeetingAttendanceState, Boolean> {
        if (epoch != writes || pending != null) return this to false
        val nextRev = answer.roomRev?.let { rev -> roomRev?.let { maxOf(it, rev) } ?: rev } ?: roomRev
        return copy(
            hubRole = answer.role,
            canSpeak = answer.canSpeak == true,
            speakUnavailable = answer.speakUnavailable?.trim()?.takeIf { it.isNotEmpty() },
            roomEnded = answer.roomEnded ?: roomEnded,
            roomRev = nextRev,
        ) to true
    }

    /**
     * Begins an optimistic switch to [role] from [current]. Returns false when another switch is already in flight
     * or [role] is already shown.
     */
    fun begin(role: MeetingAttendanceRole, current: MeetingAttendanceRole?): Pair<MeetingAttendanceState, Boolean> {
        if (pending != null || role == current) return this to false
        return copy(
            pending = role,
            problem = null,
            writes = writes + 1,
        ) to true
    }

    /** Settles a switch with the hub's authoritative `PUT …/attendance` response. */
    fun succeeded(answer: MeetingLiveRoomState): MeetingAttendanceState = copy(
        hubRole = answer.role ?: pending ?: hubRole,
        canSpeak = answer.canSpeak ?: canSpeak,
        speakUnavailable = if (answer.canSpeak != null) {
            answer.speakUnavailable?.trim()?.takeIf { it.isNotEmpty() }
        } else {
            speakUnavailable
        },
        roomEnded = answer.roomEnded ?: roomEnded,
        pending = null,
        problem = null,
    )

    /** Rolls back an in-flight switch to the previous role and records the inline failure reason. */
    fun failed(reason: UiText): MeetingAttendanceState = copy(
        pending = null,
        problem = reason,
    )

    /**
     * Clears any in-flight optimistic switch and resets [unsupported] on same-scope reconnect
     * while preserving the last confirmed [hubRole] and [canSpeak] so the row does not flicker
     * before the fresh `?parts=room` read completes.
     */
    fun cancelPending(): MeetingAttendanceState = copy(
        pending = null,
        unsupported = false,
    )

    companion object {
        /** True when a `meeting_live` event names `room` with a revision newer than [knownRoomRev] (or no revision). */
        fun wantsRead(changed: List<String>, revs: Map<String, Long>, knownRoomRev: Long?): Boolean {
            if ("room" !in changed) return false
            val rev = revs["room"] ?: return true
            val known = knownRoomRev ?: return true
            return rev > known
        }
    }
}

internal fun meetingAttendanceError(error: Throwable): UiText =
    UiText.Res(R.string.knowledge_ui_attendance_failed, listOf(failureReasonText(error)))

@Composable
internal fun MeetingAttendanceRole.label(): String = stringResource(
    when (this) {
        MeetingAttendanceRole.Participant -> R.string.knowledge_ui_recording_participant
        MeetingAttendanceRole.Listener -> R.string.knowledge_ui_recording_listener
    },
)

/**
 * The "Persona" row inside the Recording facts card:
 * - While the meeting runs and `can_speak` is true: interactive Participant / Listener segmented switch,
 *   role hint, busy spinner during network confirmation, and inline failure reason on rollback.
 * - Otherwise (ended, still transcribing after end, or `can_speak` is false): read-only role label only.
 */
@Composable
internal fun MeetingAttendanceRow(
    role: MeetingAttendanceRole,
    switchable: Boolean,
    busy: Boolean,
    problem: UiText?,
    onSelect: (MeetingAttendanceRole) -> Unit,
) {
    if (!switchable && problem == null) {
        JRow(
            title = stringResource(R.string.knowledge_ui_recording_persona),
            value = role.label(),
            modifier = Modifier.testTag("recording-attendance-readonly"),
        )
        return
    }
    JRow(
        modifier = Modifier.testTag(
            if (switchable) "recording-attendance-switch-row" else "recording-attendance-readonly",
        ),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = stringResource(R.string.knowledge_ui_recording_persona),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (switchable && busy) {
                        JSpinner(
                            modifier = Modifier
                                .size(Tokens.Size.badge)
                                .testTag("recording-attendance-spinner"),
                            stroke = Tokens.Android.Size.spinnerStroke,
                        )
                    }
                }
                Spacer(Modifier.width(Tokens.Space.s))
                if (switchable) {
                    JSegmented(
                        options = listOf(
                            JSegment(stringResource(R.string.knowledge_ui_recording_participant)),
                            JSegment(stringResource(R.string.knowledge_ui_recording_listener)),
                        ),
                        selected = if (role == MeetingAttendanceRole.Participant) 0 else 1,
                        onSelect = { index ->
                            if (!busy) {
                                onSelect(
                                    if (index == 0) MeetingAttendanceRole.Participant else MeetingAttendanceRole.Listener,
                                )
                            }
                        },
                        modifier = Modifier
                            .testTag("recording-attendance-segmented")
                            .stableAlpha(if (busy) 0.5f else 1f),
                        compact = true,
                    )
                } else {
                    Text(
                        text = role.label(),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink2,
                        maxLines = 1,
                    )
                }
            }
            if (switchable) {
                Text(
                    text = stringResource(
                        if (role == MeetingAttendanceRole.Participant) R.string.knowledge_ui_attendance_participant
                        else R.string.knowledge_ui_attendance_listener,
                    ),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.testTag("recording-attendance-hint"),
                )
            }
            problem?.let { failure ->
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("recording-attendance-error"),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JIcon(
                        icon = PersonaIcons.error,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = PersonaTheme.palette.danger.dot,
                        modifier = Modifier.padding(top = Tokens.Space.xxs),
                    )
                    Text(
                        text = failure.text(),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.danger.text,
                    )
                }
            }
        }
    }
}
