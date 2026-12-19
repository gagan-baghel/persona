package persona.module.weeklyreview

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.time.ZoneId
import java.util.Locale

/**
 * Meeting slot choice and booked status bar rendered beneath the weekly review presenter's pages
 * (`docs/assistant/weekly-review.md` "Meeting").
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun WeeklyReviewMeetingBar(
    meeting: WeeklyReviewMeeting,
    pickingKey: String?,
    pickError: String?,
    changing: Boolean,
    onChanging: (Boolean) -> Unit,
    onPick: (WeeklyReviewMeetingPick, String) -> Unit,
    modifier: Modifier = Modifier,
    locale: Locale = Locale.getDefault(),
    zone: ZoneId = ZoneId.systemDefault(),
) {
    if (meeting.state == WeeklyReviewMeetingState.Unknown) return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val choosing = meeting.state != WeeklyReviewMeetingState.Booked || changing
    val busy = pickingKey != null
    val lead = if (changing) {
        stringResource(R.string.weekly_review_meeting_offer)
    } else {
        meetingLeadText(meeting, locale, zone)
    }
    JCard(
        modifier = modifier
            .fillMaxWidth()
            .testTag("weekly-review-meeting"),
        padding = Tokens.Space.l,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                text = lead,
                style = type.callout,
                color = palette.ink2,
            )
            if (choosing && meeting.slots.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    meeting.slots.forEach { slot ->
                        JButton(
                            text = WeeklyReviewText.meetingTime(slot, locale, zone),
                            onClick = { onPick(WeeklyReviewMeetingPick.slot(slot), slot) },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            enabled = !busy,
                            loading = pickingKey == slot,
                            modifier = Modifier.testTag("weekly-review-slot-$slot"),
                        )
                    }
                }
            }
            MeetingSecondaryActions(
                meeting = meeting,
                choosing = choosing,
                changing = changing,
                pickingKey = pickingKey,
                onChanging = onChanging,
                onPick = onPick,
            )
            if (!pickError.isNullOrBlank()) {
                Text(
                    text = pickError,
                    style = type.caption,
                    color = palette.danger.text,
                    modifier = Modifier.testTag("weekly-review-meeting-error"),
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MeetingSecondaryActions(
    meeting: WeeklyReviewMeeting,
    choosing: Boolean,
    changing: Boolean,
    pickingKey: String?,
    onChanging: (Boolean) -> Unit,
    onPick: (WeeklyReviewMeetingPick, String) -> Unit,
) {
    val busy = pickingKey != null
    val onCall = meeting.call == WeeklyReviewMeetingCall.Ringing || meeting.call == WeeklyReviewMeetingCall.Answered
    val canCallNow = meeting.state == WeeklyReviewMeetingState.Booked &&
        !changing &&
        !onCall &&
        meeting.call != WeeklyReviewMeetingCall.Ended
    val canChange = meeting.state == WeeklyReviewMeetingState.Booked && !changing && meeting.slots.isNotEmpty()
    val showDocumentAndSkip = choosing &&
        (meeting.state == WeeklyReviewMeetingState.Offered || meeting.state == WeeklyReviewMeetingState.Booked)
    if (!canCallNow && !canChange && !showDocumentAndSkip && !changing) return

    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (canCallNow) {
            JButton(
                text = stringResource(R.string.weekly_review_meeting_call_now),
                onClick = { onPick(WeeklyReviewMeetingPick.call(), KEY_CALL) },
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                enabled = !busy,
                loading = pickingKey == KEY_CALL,
                modifier = Modifier.testTag("weekly-review-call-now"),
            )
        }
        if (canChange) {
            JButton(
                text = stringResource(R.string.weekly_review_meeting_change),
                onClick = { onChanging(true) },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !busy,
                modifier = Modifier.testTag("weekly-review-meeting-change"),
            )
        }
        if (showDocumentAndSkip) {
            JButton(
                text = stringResource(R.string.weekly_review_meeting_document),
                onClick = { onPick(WeeklyReviewMeetingPick.document(), KEY_DOCUMENT) },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !busy,
                loading = pickingKey == KEY_DOCUMENT,
                modifier = Modifier.testTag("weekly-review-meeting-document"),
            )
            JButton(
                text = stringResource(R.string.weekly_review_meeting_skip),
                onClick = { onPick(WeeklyReviewMeetingPick.skip(), KEY_SKIP) },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !busy,
                loading = pickingKey == KEY_SKIP,
                modifier = Modifier.testTag("weekly-review-meeting-skip"),
            )
        }
        if (changing) {
            JButton(
                text = stringResource(R.string.weekly_review_meeting_keep),
                onClick = { onChanging(false) },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !busy,
                modifier = Modifier.testTag("weekly-review-meeting-keep"),
            )
        }
    }
}

@Composable
private fun meetingLeadText(
    meeting: WeeklyReviewMeeting,
    locale: Locale,
    zone: ZoneId,
): String = when (meeting.state) {
    WeeklyReviewMeetingState.Booked -> {
        val formatted = meeting.at?.let { WeeklyReviewText.meetingTime(it, locale, zone) }
        if (formatted == null) {
            stringResource(R.string.weekly_review_meeting_offer)
        } else {
            when (meeting.call) {
                WeeklyReviewMeetingCall.Ringing -> stringResource(R.string.weekly_review_meeting_call_ringing)
                WeeklyReviewMeetingCall.Answered -> stringResource(R.string.weekly_review_meeting_call_answered)
                WeeklyReviewMeetingCall.Missed -> stringResource(R.string.weekly_review_meeting_call_missed, formatted)
                WeeklyReviewMeetingCall.Ended -> stringResource(R.string.weekly_review_meeting_call_ended, formatted)
                else -> stringResource(R.string.weekly_review_meeting_booked, formatted)
            }
        }
    }
    WeeklyReviewMeetingState.Document -> stringResource(R.string.weekly_review_meeting_document_lead)
    WeeklyReviewMeetingState.Skipped -> stringResource(R.string.weekly_review_meeting_skipped_lead)
    WeeklyReviewMeetingState.Offered -> if (meeting.slots.isEmpty()) {
        stringResource(R.string.weekly_review_meeting_none)
    } else {
        stringResource(R.string.weekly_review_meeting_offer)
    }
    WeeklyReviewMeetingState.Unknown -> ""
}

private const val KEY_CALL = "call"
private const val KEY_DOCUMENT = "document"
private const val KEY_SKIP = "skip"
