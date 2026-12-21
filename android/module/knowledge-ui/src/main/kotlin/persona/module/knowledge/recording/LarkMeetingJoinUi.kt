package persona.module.knowledge.recording

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingNowWire
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkUpcomingMeeting
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSecretField
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.module.knowledge.R
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.util.Locale

internal data class LarkMeetingCallbacks(
    val onSelectSource: (MeetingSourceChoice) -> Unit = {},
    val onSelectEvent: (LarkUpcomingMeeting) -> Unit = {},
    val onNumberChange: (String) -> Unit = {},
    val onPasswordChange: (String) -> Unit = {},
    val onTogglePassword: () -> Unit = {},
    val onRetryCalendar: () -> Unit = {},
    val onAllowCalendarGrant: () -> Unit = {},
    val onOpenGrantLink: (String) -> Unit = {},
    val onSubmitJoin: () -> Unit = {},
    val onRetryJoin: (String?) -> Unit = {},
    val onCancelWaiting: () -> Unit = {},
    val onEnablePermissions: () -> Unit = {},
    val onOpenPermissionsLink: (String) -> Unit = {},
    val onOpenJoinedRecording: (String) -> Unit = {},
    val onOpenElsewhereRecording: (String) -> Unit = {},
    val onLeaveJoin: () -> Unit = {},
    val onRecordWithThisDevice: () -> Unit = {},
    val onStopElsewhere: (String) -> Unit = {},
    val onDismissElsewhereError: () -> Unit = {},
    val onMeetingsTabVisible: (Boolean) -> Unit = {},
    val onRefresh: () -> Unit = {},
)

/**
 * Active recordings running on another device or by Persona's Feishu meeting bot (`GET /api/v1/recordings?now=1`).
 * Never mislabels `device = "lark"` as a phone.
 */
internal fun LazyListScope.recordingsElsewhereSection(
    elsewhere: List<RecordingNowWire>,
    stoppingIds: Set<String>,
    stopError: Boolean,
    activeLocalRecordingId: String?,
    onOpenRecording: (String) -> Unit,
    onStopElsewhere: (String) -> Unit,
    onDismissStopError: () -> Unit,
) {
    val visible = elsewhere.filter { it.id.isNotBlank() && it.id != activeLocalRecordingId }
    if (stopError) {
        item("recording-elsewhere-error", contentType = "recording-elsewhere-error") {
            JNotice(
                text = stringResource(R.string.knowledge_ui_recording_elsewhere_stop_failed),
                modifier = Modifier
                    .padding(vertical = Tokens.Space.xs)
                    .testTag("recording-elsewhere-stop-error"),
                status = Status.NeedsYou,
                actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_close),
                onAction = onDismissStopError,
                inlineAction = true,
            )
        }
    }
    if (visible.isEmpty()) return
    items(
        items = visible,
        key = { rec -> "recording-elsewhere/${rec.id}" },
        contentType = { "recording-elsewhere" },
    ) { rec ->
        RecordingElsewhereRow(
            recording = rec,
            stopping = rec.id in stoppingIds,
            onOpen = { onOpenRecording(rec.id) },
            onStop = { onStopElsewhere(rec.id) },
        )
    }
}

@Composable
internal fun RecordingElsewhereRow(
    recording: RecordingNowWire,
    stopping: Boolean,
    onOpen: () -> Unit,
    onStop: () -> Unit,
) {
    val palette = PersonaTheme.palette
    var confirmStop by remember(recording.id) { mutableStateOf(false) }
    val recorderLabel = elsewhereRecorderLabel(recording.device)
    val titleLine = recording.name.trim().ifEmpty { stringResource(R.string.knowledge_ui_lark_untitled) }

    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.xs)
            .testTag("recording-elsewhere-card-${recording.id}"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JStatusDot(Status.Error)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        text = recorderLabel,
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.testTag("recording-elsewhere-label-${recording.id}"),
                    )
                    Text(
                        text = titleLine,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            if (stopping) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JSpinner()
                    Text(
                        text = stringResource(R.string.knowledge_ui_recording_elsewhere_stopping),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            } else {
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JButton(
                        text = stringResource(R.string.knowledge_ui_lark_open_recording),
                        onClick = onOpen,
                        modifier = Modifier
                            .weight(1f)
                            .testTag("recording-elsewhere-open-${recording.id}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.open,
                    )
                    JButton(
                        text = stringResource(R.string.knowledge_ui_record_stop),
                        onClick = { confirmStop = true },
                        modifier = Modifier
                            .weight(1f)
                            .testTag("recording-elsewhere-stop-${recording.id}"),
                        kind = JButtonKind.Destructive,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.interrupt,
                    )
                }
            }
        }
    }

    if (confirmStop) {
        JDialog(
            onDismiss = { confirmStop = false },
            title = stringResource(R.string.knowledge_ui_recording_elsewhere_stop_title),
            text = stringResource(R.string.knowledge_ui_recording_elsewhere_stop_body),
            confirm = stringResource(R.string.knowledge_ui_record_stop) to {
                confirmStop = false
                onStop()
            },
            dismiss = stringResource(R.string.knowledge_ui_recording_elsewhere_keep) to {
                confirmStop = false
            },
            destructive = true,
        )
    }
}

@Composable
internal fun elsewhereRecorderLabel(device: RecordingDevice): String = when (device) {
    RecordingDevice.Lark -> stringResource(R.string.knowledge_ui_recording_elsewhere_lark)
    RecordingDevice.Phone -> stringResource(
        R.string.knowledge_ui_recording_elsewhere_on,
        stringResource(R.string.knowledge_ui_recording_phone),
    )
    RecordingDevice.Watch -> stringResource(
        R.string.knowledge_ui_recording_elsewhere_on,
        stringResource(R.string.knowledge_ui_recording_watch),
    )
    RecordingDevice.Computer -> stringResource(
        R.string.knowledge_ui_recording_elsewhere_on,
        stringResource(R.string.knowledge_ui_recording_device_computer),
    )
    RecordingDevice.UNKNOWN -> stringResource(R.string.knowledge_ui_recording_elsewhere_other)
}

/**
 * Meetings quick-start card when `lark_meeting_join` is available on the hub: offers a segmented source selector
 * ("This device" / "Feishu meeting"). When "This device" is selected, shows local recording controls; when
 * "Feishu meeting" is selected, shows today's Feishu calendar meetings, a meeting number/link input, an optional
 * masked password field, and "Let Persona join" (never recording with the phone's microphone).
 */
@Composable
internal fun MeetingSourceEntryCard(
    recordingOn: Boolean,
    larkState: LarkMeetingUiState,
    onStartLocalRecording: () -> Unit,
    larkCallbacks: LarkMeetingCallbacks,
) {
    val palette = PersonaTheme.palette
    val larkSelected = larkState.sourceChoice == MeetingSourceChoice.FeishuMeeting
    val segments = listOf(
        JSegment(stringResource(R.string.knowledge_ui_meeting_source_this_device)),
        JSegment(stringResource(R.string.knowledge_ui_meeting_source_lark)),
    )

    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("meeting-record-entry"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            JSegmented(
                options = segments,
                selected = if (larkSelected) 1 else 0,
                onSelect = { index ->
                    larkCallbacks.onSelectSource(
                        if (index == 1) MeetingSourceChoice.FeishuMeeting
                        else MeetingSourceChoice.ThisDevice,
                    )
                },
                modifier = Modifier.testTag("meeting-source-selector"),
                compact = true,
            )

            if (!larkSelected) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    JIcon(
                        PersonaIcons.recording,
                        contentDescription = null,
                        size = Tokens.Size.icon,
                        tint = if (recordingOn) palette.accent else palette.ink3,
                    )
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                        Text(
                            stringResource(R.string.knowledge_ui_record_action),
                            style = PersonaTheme.type.title,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            stringResource(
                                if (recordingOn) R.string.knowledge_ui_record_meeting_subtitle
                                else R.string.knowledge_ui_record_module_off,
                            ),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (recordingOn) {
                    JButton(
                        text = stringResource(R.string.knowledge_ui_record_action),
                        onClick = onStartLocalRecording,
                        modifier = Modifier
                            .fillMaxWidth()
                            .testTag("meeting-record-start-button"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.dictate,
                    )
                    Text(
                        stringResource(R.string.knowledge_ui_record_privacy_hub),
                        style = PersonaTheme.type.micro,
                        color = palette.ink3,
                    )
                }
            } else {
                LarkMeetingPicker(
                    calendar = larkState.calendar,
                    pick = larkState.pick,
                    callbacks = larkCallbacks,
                )
                Text(
                    text = stringResource(R.string.knowledge_ui_lark_info),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    modifier = Modifier.testTag("lark-bot-info"),
                )
                JButton(
                    text = stringResource(R.string.knowledge_ui_lark_join_button),
                    onClick = larkCallbacks.onSubmitJoin,
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("lark-join-submit-button"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.video,
                    enabled = larkState.pick.isReady,
                )
            }
        }
    }
}

@Composable
private fun LarkMeetingPicker(
    calendar: LarkCalendarState,
    pick: LarkMeetingPick,
    callbacks: LarkMeetingCallbacks,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("lark-meeting-picker"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        LarkCalendarSection(
            calendar = calendar,
            selectedEventId = pick.event?.eventId?.raw,
            onSelectEvent = callbacks.onSelectEvent,
            onRetryCalendar = callbacks.onRetryCalendar,
            onAllowGrant = callbacks.onAllowCalendarGrant,
            onOpenGrantLink = callbacks.onOpenGrantLink,
        )
        JDivider()
        LarkNumberAndPasswordSection(
            pick = pick,
            onNumberChange = callbacks.onNumberChange,
            onPasswordChange = callbacks.onPasswordChange,
            onTogglePassword = callbacks.onTogglePassword,
        )
    }
}

@Composable
private fun LarkCalendarSection(
    calendar: LarkCalendarState,
    selectedEventId: String?,
    onSelectEvent: (LarkUpcomingMeeting) -> Unit,
    onRetryCalendar: () -> Unit,
    onAllowGrant: () -> Unit,
    onOpenGrantLink: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    if (calendar is LarkCalendarState.Unavailable) {
        Text(
            text = stringResource(R.string.knowledge_ui_lark_unavailable),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            modifier = Modifier.testTag("lark-calendar-unavailable"),
        )
        return
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("lark-calendar-section"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Text(
            text = stringResource(R.string.knowledge_ui_lark_upcoming),
            style = PersonaTheme.type.caption,
            color = palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        when (calendar) {
            LarkCalendarState.Loading -> {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = Tokens.Space.xs)
                        .testTag("lark-calendar-loading"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JSpinner()
                    Text(
                        text = stringResource(R.string.knowledge_ui_lark_loading),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            LarkCalendarState.Failed -> {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("lark-calendar-failed"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = stringResource(R.string.knowledge_ui_lark_load_failed),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        modifier = Modifier.weight(1f),
                    )
                    JButton(
                        text = stringResource(R.string.knowledge_ui_lark_retry),
                        onClick = onRetryCalendar,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.retry,
                        modifier = Modifier.testTag("lark-calendar-retry-button"),
                    )
                }
            }
            is LarkCalendarState.NeedsGrant -> {
                LarkCalendarGrantRow(
                    state = calendar,
                    onAllow = onAllowGrant,
                    onOpenLink = onOpenGrantLink,
                )
            }
            is LarkCalendarState.Ready -> {
                if (calendar.events.isEmpty()) {
                    Text(
                        text = stringResource(R.string.knowledge_ui_lark_empty),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        modifier = Modifier.testTag("lark-calendar-empty"),
                    )
                } else {
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                        calendar.events.forEach { event ->
                            LarkEventRow(
                                event = event,
                                selected = event.eventId.raw == selectedEventId,
                                onClick = { onSelectEvent(event) },
                            )
                        }
                    }
                }
            }
            LarkCalendarState.Unavailable -> Unit
        }
    }
}

@Composable
private fun LarkCalendarGrantRow(
    state: LarkCalendarState.NeedsGrant,
    onAllow: () -> Unit,
    onOpenLink: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.controlShape
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(shape)
                .background(palette.sunken)
                .padding(Tokens.Space.m)
                .testTag("lark-calendar-grant-row"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Box(
                    modifier = Modifier
                        .size(Tokens.Size.wellXS)
                        .clip(CircleShape)
                        .background(palette.surfaceOpaque),
                    contentAlignment = Alignment.Center,
                ) {
                    if (state.grantPending) {
                        JSpinner()
                    } else {
                        JIcon(
                            PersonaIcons.calendarView,
                            contentDescription = null,
                            size = Tokens.Size.markS,
                            tint = palette.ink2,
                        )
                    }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        text = stringResource(
                            if (state.grantPending) R.string.knowledge_ui_lark_grant_pending_title
                            else R.string.knowledge_ui_lark_grant_title,
                        ),
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = stringResource(
                            if (state.grantPending) R.string.knowledge_ui_lark_grant_pending_detail
                            else R.string.knowledge_ui_lark_grant_detail,
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            val link = state.grantLink
            if (state.grantPending && link != null) {
                JButton(
                    text = stringResource(
                        if (state.openedGrant) R.string.knowledge_ui_lark_grant_open_again
                        else R.string.knowledge_ui_lark_grant_open,
                    ),
                    onClick = { onOpenLink(link) },
                    kind = if (state.openedGrant) JButtonKind.Secondary else JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.openExternal,
                    modifier = Modifier.testTag("lark-grant-open-button"),
                )
            } else {
                JButton(
                    text = stringResource(R.string.knowledge_ui_lark_grant_allow),
                    onClick = onAllow,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    loading = state.askingGrant,
                    modifier = Modifier.testTag("lark-grant-allow-button"),
                )
            }
        }
        if (state.grantError) {
            JNotice(
                text = stringResource(R.string.knowledge_ui_lark_grant_failed),
                status = Status.NeedsYou,
                modifier = Modifier.testTag("lark-grant-error-notice"),
            )
        }
    }
}

@Composable
private fun LarkEventRow(
    event: LarkUpcomingMeeting,
    selected: Boolean,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val shape = PersonaTheme.shapes.controlShape
    val startClock = remember(event.start, locale) { formatLarkClock(event.start, locale) }
    val endClock = remember(event.end, locale) { formatLarkClock(event.end, locale) }
    val organizer = if (!event.isOrganizer) event.organizerName?.trim().orEmpty() else ""
    val title = event.title.trim().ifEmpty { stringResource(R.string.knowledge_ui_lark_untitled) }

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = Tokens.MinTouch.android)
            .clip(shape)
            .background(if (selected) palette.accentSoft else palette.sunken)
            .then(
                if (selected) Modifier.border(Tokens.Size.line, palette.accent, shape)
                else Modifier,
            )
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { this.selected = selected }
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("lark-event-row-${event.eventId.raw}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        Column(
            horizontalAlignment = Alignment.Start,
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            if (startClock.isNotEmpty()) {
                Text(
                    text = startClock,
                    style = PersonaTheme.type.caption,
                    color = palette.ink,
                    maxLines = 1,
                )
            }
            if (endClock.isNotEmpty()) {
                Text(
                    text = endClock,
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                )
            }
        }
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = title,
                    style = PersonaTheme.type.bodyStrong,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (event.private) {
                    JIcon(
                        PersonaIcons.locked,
                        contentDescription = stringResource(R.string.knowledge_ui_lark_private),
                        size = Tokens.Size.markXS,
                        tint = palette.ink3,
                    )
                }
            }
            if (event.inProgress || organizer.isNotEmpty()) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    if (event.inProgress) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            modifier = Modifier.testTag("lark-event-in-progress-${event.eventId.raw}"),
                        ) {
                            Box(
                                Modifier
                                    .size(Tokens.Size.dotS)
                                    .clip(CircleShape)
                                    .background(palette.done.dot),
                            )
                            Text(
                                text = stringResource(R.string.knowledge_ui_lark_in_progress),
                                style = PersonaTheme.type.micro,
                                color = palette.done.text,
                                maxLines = 1,
                            )
                        }
                    }
                    if (organizer.isNotEmpty()) {
                        Text(
                            text = stringResource(R.string.knowledge_ui_lark_organizer, organizer),
                            style = PersonaTheme.type.micro,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
        if (selected) {
            JIcon(
                PersonaIcons.done,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = palette.accent,
            )
        }
    }
}

@Composable
private fun LarkNumberAndPasswordSection(
    pick: LarkMeetingPick,
    onNumberChange: (String) -> Unit,
    onPasswordChange: (String) -> Unit,
    onTogglePassword: () -> Unit,
) {
    val palette = PersonaTheme.palette
    var focusedOnce by remember { mutableStateOf(false) }
    var leftField by remember { mutableStateOf(false) }
    val typed = pick.number.trim().isNotEmpty()
    val invalid = pick.numberRefused || (typed && leftField && meetingDigits(pick.number) == null)
    val errorText = if (invalid) {
        pick.numberErrorMessage?.takeIf { it.isNotBlank() }
            ?: stringResource(R.string.knowledge_ui_lark_number_invalid)
    } else null

    Column(
        modifier = Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JTextField(
            value = pick.number,
            onValueChange = onNumberChange,
            modifier = Modifier
                .fillMaxWidth()
                .onFocusChanged { focusState ->
                    if (focusState.isFocused) {
                        focusedOnce = true
                        leftField = false
                    } else if (focusedOnce) {
                        leftField = true
                    }
                }
                .testTag("lark-number-field"),
            label = stringResource(R.string.knowledge_ui_lark_number_label),
            placeholder = stringResource(R.string.knowledge_ui_lark_number_placeholder),
            supportingText = errorText,
            singleLine = true,
            isError = invalid,
            visualTransformation = MeetingNumberVisualTransformation,
            autofill = false,
            keyboardOptions = KeyboardOptions(
                keyboardType = KeyboardType.Text,
                autoCorrectEnabled = false,
                imeAction = ImeAction.Done,
            ),
        )

        Row(
            modifier = Modifier
                .clip(PersonaTheme.shapes.controlShape)
                .clickable(role = Role.Button, onClick = onTogglePassword)
                .padding(vertical = Tokens.Space.xs)
                .testTag("lark-password-toggle"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(
                if (pick.passwordExpanded) PersonaIcons.collapse else PersonaIcons.expand,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink2,
            )
            Text(
                text = stringResource(R.string.knowledge_ui_lark_password_optional),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }

        if (pick.passwordExpanded) {
            JSecretField(
                value = pick.password,
                onValueChange = onPasswordChange,
                label = stringResource(R.string.knowledge_ui_lark_password_label),
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("lark-password-field"),
            )
        }
    }
}

/**
 * Status card shown while Persona is joining, waiting for, in, or failed to join a Feishu meeting.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun LarkJoinStatusCard(
    join: LarkJoinCardState,
    callbacks: LarkMeetingCallbacks,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val digits = meetingDigits(join.request.meetingNo)
    val formattedNo = if (digits != null) groupMeetingDigits(digits) else join.request.meetingNo
    val meetingTitle = join.title.trim().ifEmpty {
        stringResource(R.string.knowledge_ui_lark_number_title, formattedNo)
    }
    val statusLine = when (join.phase) {
        LarkJoinPhase.Joining -> stringResource(R.string.knowledge_ui_lark_joining)
        LarkJoinPhase.Joined -> stringResource(R.string.knowledge_ui_lark_joined)
        LarkJoinPhase.Waiting -> join.message.ifBlank { stringResource(R.string.knowledge_ui_lark_waiting) }
        LarkJoinPhase.Failed -> stringResource(R.string.knowledge_ui_lark_failed_title)
    }

    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("lark-join-status-card"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                LarkJoinStatusMark(phase = join.phase)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        text = meetingTitle,
                        style = PersonaTheme.type.title,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = statusLine,
                        style = PersonaTheme.type.caption,
                        color = if (join.phase == LarkJoinPhase.Failed) palette.cautionText else palette.ink2,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.testTag("lark-join-phase-status"),
                    )
                }
            }

            when (join.phase) {
                LarkJoinPhase.Joining -> Unit
                LarkJoinPhase.Waiting -> {
                    val giveUpClock = remember(join.giveUpAt, locale) { formatLarkClock(join.giveUpAt, locale) }
                    if (giveUpClock.isNotEmpty()) {
                        Text(
                            text = stringResource(R.string.knowledge_ui_lark_gives_up, giveUpClock),
                            style = PersonaTheme.type.micro,
                            color = palette.ink3,
                            modifier = Modifier.testTag("lark-join-give-up"),
                        )
                    }
                    if (join.cancelError) {
                        JNotice(
                            text = stringResource(R.string.knowledge_ui_lark_cancel_failed),
                            status = Status.NeedsYou,
                            modifier = Modifier.testTag("lark-join-cancel-error"),
                        )
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JButton(
                            text = stringResource(R.string.knowledge_ui_lark_cancel),
                            onClick = callbacks.onCancelWaiting,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.close,
                            loading = join.cancelling,
                            modifier = Modifier.testTag("lark-join-cancel-button"),
                        )
                    }
                }
                LarkJoinPhase.Joined -> {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        join.recordingId?.raw?.takeIf { it.isNotBlank() }?.let { recId ->
                            JButton(
                                text = stringResource(R.string.knowledge_ui_lark_open_recording),
                                onClick = { callbacks.onOpenJoinedRecording(recId) },
                                kind = JButtonKind.Primary,
                                size = JButtonSize.Medium,
                                icon = PersonaIcons.open,
                                modifier = Modifier.testTag("lark-join-open-button"),
                            )
                        }
                        JButton(
                            text = stringResource(R.string.knowledge_ui_lark_choose_another),
                            onClick = callbacks.onLeaveJoin,
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Medium,
                            modifier = Modifier.testTag("lark-join-another-button"),
                        )
                    }
                }
                LarkJoinPhase.Failed -> {
                    LarkJoinFailedBody(join = join, callbacks = callbacks)
                }
            }
        }
    }
}

@Composable
private fun LarkJoinStatusMark(phase: LarkJoinPhase) {
    val palette = PersonaTheme.palette
    Box(
        modifier = Modifier
            .size(Tokens.Size.wellXS)
            .clip(CircleShape)
            .background(palette.sunken),
        contentAlignment = Alignment.Center,
    ) {
        when (phase) {
            LarkJoinPhase.Joining -> JSpinner()
            LarkJoinPhase.Joined -> JStatusDot(Status.Error)
            LarkJoinPhase.Waiting -> JIcon(
                PersonaIcons.time,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink2,
            )
            LarkJoinPhase.Failed -> JIcon(
                PersonaIcons.error,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.caution,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun LarkJoinFailedBody(
    join: LarkJoinCardState,
    callbacks: LarkMeetingCallbacks,
) {
    val palette = PersonaTheme.palette
    var retryPassword by remember(join.request, join.phase, join.action) { mutableStateOf("") }
    val asksPassword = join.action == LarkMeetingJoinAction.Password
    val offersPermissions = join.action == LarkMeetingJoinAction.EnablePermissions
    val messageText = join.message.ifBlank {
        when (join.note) {
            LarkJoinFailureNote.Off -> stringResource(R.string.knowledge_ui_lark_off)
            LarkJoinFailureNote.Forbidden -> stringResource(R.string.knowledge_ui_lark_forbidden)
            else -> stringResource(R.string.knowledge_ui_lark_failed)
        }
    }

    Text(
        text = messageText,
        style = PersonaTheme.type.body,
        color = palette.ink,
        modifier = Modifier.testTag("lark-join-error-message"),
    )

    if (asksPassword) {
        JSecretField(
            value = retryPassword,
            onValueChange = { retryPassword = it.take(LARK_PASSWORD_MAX) },
            label = stringResource(R.string.knowledge_ui_lark_password_label),
            modifier = Modifier
                .fillMaxWidth()
                .testTag("lark-retry-password-field"),
        )
    }

    join.permissionsOutcome?.let { outcome ->
        when {
            outcome.ok -> JNotice(
                text = stringResource(R.string.knowledge_ui_lark_permissions_ok),
                status = Status.Unread,
                icon = PersonaIcons.success,
                modifier = Modifier.testTag("lark-permissions-ok-notice"),
            )
            outcome.words.isNotEmpty() -> JNotice(
                text = outcome.words,
                status = Status.NeedsYou,
                modifier = Modifier.testTag("lark-permissions-words-notice"),
            )
        }
    }
    if (join.permissionsError) {
        JNotice(
            text = stringResource(R.string.knowledge_ui_lark_permissions_failed),
            status = Status.NeedsYou,
            modifier = Modifier.testTag("lark-permissions-error-notice"),
        )
    }

    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (offersPermissions) {
            val outcomeLink = join.permissionsOutcome?.takeIf { !it.ok }?.link
            if (outcomeLink != null) {
                val isApply = join.permissionsOutcome.isApplyLink
                JButton(
                    text = stringResource(
                        if (isApply) R.string.knowledge_ui_lark_permissions_apply
                        else R.string.knowledge_ui_lark_permissions_console,
                    ),
                    onClick = { callbacks.onOpenPermissionsLink(outcomeLink) },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.openExternal,
                    modifier = Modifier.testTag("lark-permissions-link-button"),
                )
            } else {
                JButton(
                    text = stringResource(R.string.knowledge_ui_lark_enable_permissions),
                    onClick = callbacks.onEnablePermissions,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    loading = join.enablingPermissions,
                    modifier = Modifier.testTag("lark-enable-permissions-button"),
                )
            }
        }
        if (join.retryable) {
            JButton(
                text = stringResource(R.string.knowledge_ui_lark_try_again),
                onClick = {
                    val secret = if (asksPassword) retryPassword else null
                    retryPassword = ""
                    callbacks.onRetryJoin(secret)
                },
                kind = if (offersPermissions) JButtonKind.Secondary else JButtonKind.Primary,
                size = JButtonSize.Small,
                icon = PersonaIcons.retry,
                enabled = !asksPassword || retryPassword.isNotBlank(),
                modifier = Modifier.testTag("lark-join-retry-button"),
            )
        }
        JButton(
            text = stringResource(R.string.knowledge_ui_lark_choose_another),
            onClick = callbacks.onLeaveJoin,
            kind = JButtonKind.Quiet,
            size = JButtonSize.Small,
            modifier = Modifier.testTag("lark-join-back-button"),
        )
    }

    JDivider()
    JButton(
        text = stringResource(R.string.knowledge_ui_lark_record_here),
        onClick = callbacks.onRecordWithThisDevice,
        modifier = Modifier
            .fillMaxWidth()
            .testTag("lark-record-here-button"),
        kind = JButtonKind.Secondary,
        size = JButtonSize.Medium,
        icon = PersonaIcons.dictate,
    )
}

/** Formats an RFC 3339 timestamp as HH:mm when today, or month/day + HH:mm when another day. */
internal fun formatLarkClock(
    iso: String?,
    locale: Locale,
    zone: ZoneId = ZoneId.systemDefault(),
    today: LocalDate = LocalDate.now(zone),
): String {
    val instant: Instant = parseLarkInstant(iso) ?: return ""
    val date = instant.atZone(zone).toLocalDate()
    val skeleton = if (date == today) LocalizedFormats.TIME_24 else LocalizedFormats.MONTH_DAY_TIME_24
    return LocalizedFormats.format24(instant, skeleton, locale, zone)
}
