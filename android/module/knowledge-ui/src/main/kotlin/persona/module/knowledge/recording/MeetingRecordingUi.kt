package persona.module.knowledge.recording

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.module.knowledge.R

internal data class MeetingRecordingCallbacks(
    val onStart: () -> Unit = {},
    val onStop: () -> Unit = {},
    val onBookmark: () -> Unit = {},
    val onRetrySync: () -> Unit = {},
    val onOpenMinutes: (String) -> Unit = {},
    val onDeleteLocal: (String) -> Unit = {},
    val onDismissCompleted: () -> Unit = {},
    val onDismissAlert: () -> Unit = {},
    val onOpenSettings: () -> Unit = {},
)

/**
 * Adds the meeting recorder surface to Knowledge › Meetings / Recordings:
 * - While recording or finalizing: live recording card with status dot, elapsed clock, level bar,
 *   upload sync status, Hub transcription privacy notice, Bookmark and Stop buttons.
 * - After stopping: completion wrap-up card with sync status and a direct "Open minutes" button.
 * - When idle on the Meetings tab (and hub recording module is enabled): one-tap "Record" card.
 * - Inline permission or audio-focus notice when needed (never prompted on screen open).
 * - Any pending local/recovered recordings awaiting sync.
 */
internal fun LazyListScope.meetingRecorderSection(
    state: MeetingRecordingUiState,
    showIdleEntry: Boolean,
    recordingOn: Boolean,
    callbacks: MeetingRecordingCallbacks,
    larkJoinAvailable: Boolean = false,
    larkState: LarkMeetingUiState? = null,
    larkCallbacks: LarkMeetingCallbacks? = null,
) {
    if (showIdleEntry && larkState != null && larkCallbacks != null) {
        recordingsElsewhereSection(
            elsewhere = larkState.elsewhere,
            stoppingIds = larkState.stoppingElsewhereIds,
            stopError = larkState.elsewhereStopError,
            activeLocalRecordingId = state.activeRecordingId,
            onOpenRecording = larkCallbacks.onOpenElsewhereRecording,
            onStopElsewhere = larkCallbacks.onStopElsewhere,
            onDismissStopError = larkCallbacks.onDismissElsewhereError,
        )
    }

    state.alert?.let { alert ->
        item("meeting-recording-alert", contentType = "recording-alert") {
            RecordingAlertCard(
                alert = alert,
                onRetryRecord = callbacks.onStart,
                onOpenSettings = callbacks.onOpenSettings,
                onDismiss = callbacks.onDismissAlert,
            )
        }
    }

    when (state.phase) {
        MeetingRecordingPhase.Recording,
        MeetingRecordingPhase.Finalizing,
        -> {
            item("meeting-recording-live", contentType = "recording-live") {
                LiveMeetingRecordingCard(
                    state = state,
                    onStop = callbacks.onStop,
                    onBookmark = callbacks.onBookmark,
                    onRetrySync = callbacks.onRetrySync,
                )
            }
        }
        MeetingRecordingPhase.Completed -> {
            val completedId = state.completedRecordingId
            if (completedId != null) {
                item("meeting-recording-completed", contentType = "recording-completed") {
                    CompletedMeetingRecordingCard(
                        state = state,
                        recordingId = completedId,
                        onOpenMinutes = { callbacks.onOpenMinutes(completedId) },
                        onRetrySync = callbacks.onRetrySync,
                        onDismiss = callbacks.onDismissCompleted,
                    )
                }
            }
        }
        MeetingRecordingPhase.Idle -> {
            if (showIdleEntry) {
                val activeLarkJoin = larkState?.join
                when {
                    activeLarkJoin != null && larkCallbacks != null -> {
                        item("lark-meeting-join-status", contentType = "lark-join-status") {
                            LarkJoinStatusCard(
                                join = activeLarkJoin,
                                callbacks = larkCallbacks,
                            )
                        }
                    }
                    larkJoinAvailable && larkState != null && larkCallbacks != null -> {
                        item("meeting-recording-start", contentType = "recording-start") {
                            MeetingSourceEntryCard(
                                recordingOn = recordingOn,
                                larkState = larkState,
                                onStartLocalRecording = callbacks.onStart,
                                larkCallbacks = larkCallbacks,
                            )
                        }
                    }
                    else -> {
                        item("meeting-recording-start", contentType = "recording-start") {
                            IdleRecordEntryCard(
                                recordingOn = recordingOn,
                                onStart = callbacks.onStart,
                            )
                        }
                    }
                }
            }
        }
    }

    if (showIdleEntry && state.localPending.isNotEmpty()) {
        val visiblePending = state.localPending.filter { it.id != state.completedRecordingId }
        if (visiblePending.isNotEmpty()) {
            item("meeting-recording-local-header", contentType = "section") {
                JSectionHeader(
                    stringResource(R.string.knowledge_ui_record_local_section),
                    count = visiblePending.size,
                )
            }
            itemsIndexed(
                visiblePending,
                key = { _, rec -> "local-rec/${rec.id}" },
                contentType = { _, _ -> "local-recording" },
            ) { index, record ->
                JGroupItem(GroupPosition.of(index, visiblePending.size)) {
                    PendingLocalRecordingRow(
                        record = record,
                        onRetry = callbacks.onRetrySync,
                        onDelete = { callbacks.onDeleteLocal(record.id) },
                    )
                }
            }
        }
    }
}

@Composable
private fun IdleRecordEntryCard(
    recordingOn: Boolean,
    onStart: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("meeting-record-entry"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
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
                    onClick = onStart,
                    modifier = Modifier.fillMaxWidth().testTag("meeting-record-start-button"),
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
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun LiveMeetingRecordingCard(
    state: MeetingRecordingUiState,
    onStop: () -> Unit,
    onBookmark: () -> Unit,
    onRetrySync: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val finalizing = state.phase == MeetingRecordingPhase.Finalizing
    val statusText = stringResource(
        if (finalizing) R.string.knowledge_ui_record_finalizing_status
        else R.string.knowledge_ui_record_live_status,
    )
    val clock = formatElapsedClock(state.elapsedSeconds)

    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("meeting-record-live-card")
            .semantics { stateDescription = "$statusText $clock" },
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (finalizing) {
                    JSpinner()
                } else {
                    JStatusDot(Status.NeedsYou)
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        state.title.ifBlank { statusText },
                        style = PersonaTheme.type.title,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        statusText,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    clock,
                    style = PersonaTheme.type.headline,
                    color = palette.ink,
                    maxLines = 1,
                    modifier = Modifier.testTag("meeting-record-clock"),
                )
            }

            if (!finalizing) {
                AudioLevelMeter(level = state.inputLevel)
            }

            FlowRow(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                val syncTagTone = when (state.syncStatus) {
                    RecordingSyncStatus.Synced -> Tone.Positive
                    RecordingSyncStatus.Paused,
                    RecordingSyncStatus.Failed,
                    RecordingSyncStatus.WaitingRetry,
                    RecordingSyncStatus.HubTranscriptionUnavailable,
                    -> Tone.Caution
                    else -> Tone.Neutral
                }
                JTag(
                    text = syncStatusLabel(state),
                    tone = syncTagTone,
                    modifier = Modifier.testTag("meeting-record-sync-status"),
                )
                if (state.bookmarkCount > 0) {
                    JTag(
                        text = stringResource(R.string.knowledge_ui_record_bookmarks_count, state.bookmarkCount),
                    )
                }
            }

            if (state.syncStatus == RecordingSyncStatus.Paused ||
                state.syncStatus == RecordingSyncStatus.WaitingRetry ||
                state.syncStatus == RecordingSyncStatus.Failed
            ) {
                val detailText = syncDetailMessage(state)
                if (detailText != null) {
                    JNotice(
                        text = detailText,
                        status = Status.NeedsYou,
                        actionLabel = stringResource(R.string.knowledge_ui_record_retry_upload),
                        onAction = onRetrySync,
                        inlineAction = true,
                        modifier = Modifier.testTag("meeting-record-sync-notice"),
                    )
                }
            }

            Text(
                stringResource(R.string.knowledge_ui_record_privacy_hub),
                style = PersonaTheme.type.micro,
                color = palette.ink3,
                modifier = Modifier.testTag("meeting-record-privacy-note"),
            )

            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.knowledge_ui_record_stop),
                    onClick = onStop,
                    modifier = Modifier.weight(1f).testTag("meeting-record-stop-button"),
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.interrupt,
                    enabled = !finalizing,
                    loading = finalizing,
                    loadingText = stringResource(R.string.knowledge_ui_record_finalizing_status),
                )
                if (!finalizing) {
                    JButton(
                        text = stringResource(R.string.knowledge_ui_record_bookmark),
                        onClick = onBookmark,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.pin,
                        modifier = Modifier.testTag("meeting-record-bookmark-button"),
                    )
                }
            }
        }
    }
}

@Composable
private fun AudioLevelMeter(level: Float) {
    val palette = PersonaTheme.palette
    val clamped = level.coerceIn(0.06f, 1f)
    Box(
        Modifier
            .fillMaxWidth()
            .height(Tokens.Size.bar)
            .clip(CircleShape)
            .background(palette.idle.tint),
    ) {
        Box(
            Modifier
                .fillMaxWidth(clamped)
                .height(Tokens.Size.bar)
                .clip(CircleShape)
                .background(palette.accent),
        )
    }
}

@Composable
private fun CompletedMeetingRecordingCard(
    state: MeetingRecordingUiState,
    recordingId: String,
    onOpenMinutes: () -> Unit,
    onRetrySync: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(
        Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("meeting-record-completed-card"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JIcon(
                    PersonaIcons.success,
                    contentDescription = null,
                    size = Tokens.Size.iconS,
                    tint = palette.accent,
                )
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        state.completedTitle.ifBlank { stringResource(R.string.knowledge_ui_record_completed_status) },
                        style = PersonaTheme.type.title,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        stringResource(R.string.knowledge_ui_record_completed_status) +
                            " · " + formatElapsedClock(state.completedDurationSeconds),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            Text(
                stringResource(
                    if (state.completedSynced) R.string.knowledge_ui_record_completed_ready
                    else R.string.knowledge_ui_record_completed_pending,
                ),
                style = PersonaTheme.type.body,
                color = palette.ink2,
            )

            if (!state.completedSynced && (state.syncStatus == RecordingSyncStatus.Paused ||
                    state.syncStatus == RecordingSyncStatus.WaitingRetry ||
                    state.syncStatus == RecordingSyncStatus.Failed)
            ) {
                syncDetailMessage(state)?.let { detail ->
                    JNotice(
                        text = detail,
                        status = Status.NeedsYou,
                        actionLabel = stringResource(R.string.knowledge_ui_record_retry_upload),
                        onAction = onRetrySync,
                        inlineAction = true,
                    )
                }
            }

            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.knowledge_ui_record_open_minutes),
                    onClick = onOpenMinutes,
                    modifier = Modifier.weight(1f).testTag("meeting-record-open-minutes-$recordingId"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.recording,
                )
                JButton(
                    text = stringResource(R.string.knowledge_ui_record_dismiss),
                    onClick = onDismiss,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("meeting-record-dismiss-button"),
                )
            }
        }
    }
}

@Composable
private fun RecordingAlertCard(
    alert: MeetingRecordingAlert,
    onRetryRecord: () -> Unit,
    onOpenSettings: () -> Unit,
    onDismiss: () -> Unit,
) {
    when (alert) {
        MeetingRecordingAlert.PermissionDenied -> {
            JCard(
                Modifier
                    .fillMaxWidth()
                    .padding(vertical = Tokens.Space.s)
                    .testTag("meeting-record-permission-alert"),
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Text(
                        stringResource(R.string.knowledge_ui_record_permission_denied),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink,
                    )
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JButton(
                            text = stringResource(R.string.knowledge_ui_record_permission_retry),
                            onClick = onRetryRecord,
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Small,
                            modifier = Modifier.testTag("meeting-record-permission-retry"),
                        )
                        JButton(
                            text = stringResource(R.string.knowledge_ui_record_permission_settings),
                            onClick = onOpenSettings,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            modifier = Modifier.testTag("meeting-record-permission-settings"),
                        )
                    }
                }
            }
        }
        else -> {
            val resId = when (alert) {
                MeetingRecordingAlert.AudioFocusBusy -> R.string.knowledge_ui_record_audio_focus_busy
                MeetingRecordingAlert.AudioFocusLost -> R.string.knowledge_ui_record_audio_focus_lost
                MeetingRecordingAlert.CaptureFailed -> R.string.knowledge_ui_record_capture_failed
                MeetingRecordingAlert.ModuleOff -> R.string.knowledge_ui_record_module_off
                MeetingRecordingAlert.PermissionDenied -> R.string.knowledge_ui_record_permission_denied
            }
            JNotice(
                text = stringResource(resId),
                modifier = Modifier.padding(vertical = Tokens.Space.s).testTag("meeting-record-alert-notice"),
                status = Status.NeedsYou,
                actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_close),
                onAction = onDismiss,
                inlineAction = true,
            )
        }
    }
}

@Composable
private fun PendingLocalRecordingRow(
    record: LocalRecordingRecord,
    onRetry: () -> Unit,
    onDelete: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val subtitle = buildString {
        append(formatElapsedClock(record.durationSeconds.toLong()))
        if (record.recovered) {
            append(" · ")
            append(stringResource(R.string.knowledge_ui_record_recovered_note))
        } else {
            append(" · ")
            append(stringResource(R.string.knowledge_ui_record_sync_waiting, record.finalizedSegments.size))
        }
    }
    JRow(modifier = Modifier.testTag("local-recording-row-${record.id}")) {
        Column(
            Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                JIcon(
                    PersonaIcons.recording,
                    contentDescription = null,
                    size = Tokens.Size.iconS,
                    tint = palette.ink2,
                    modifier = Modifier.padding(top = Tokens.Space.xxs),
                )
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        record.hubName?.takeIf { it.isNotBlank() } ?: record.title.ifBlank { record.id },
                        style = PersonaTheme.type.title,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        subtitle,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                JButton(
                    text = stringResource(R.string.knowledge_ui_record_retry_upload),
                    onClick = onRetry,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                )
                JButton(
                    text = stringResource(R.string.knowledge_ui_record_delete_local),
                    onClick = onDelete,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            }
        }
    }
}

@Composable
private fun syncStatusLabel(state: MeetingRecordingUiState): String = when (state.syncStatus) {
    RecordingSyncStatus.Starting -> stringResource(R.string.knowledge_ui_record_sync_starting)
    RecordingSyncStatus.Uploading -> stringResource(
        R.string.knowledge_ui_record_sync_uploading,
        state.uploadedSegmentCount,
        maxOf(state.finalizedSegmentCount, 1),
    )
    RecordingSyncStatus.Synced -> if (state.uploadedSegmentCount > 0) {
        stringResource(R.string.knowledge_ui_record_sync_uploaded, state.uploadedSegmentCount)
    } else {
        stringResource(R.string.knowledge_ui_record_live_status)
    }
    RecordingSyncStatus.WaitingRetry -> stringResource(
        R.string.knowledge_ui_record_sync_waiting,
        state.finalizedSegmentCount,
    )
    RecordingSyncStatus.HubTranscriptionUnavailable -> stringResource(R.string.knowledge_ui_record_sync_hub_unavailable)
    RecordingSyncStatus.Paused -> stringResource(R.string.knowledge_ui_record_sync_paused_tag)
    RecordingSyncStatus.Failed -> stringResource(R.string.knowledge_ui_record_sync_paused_tag)
    RecordingSyncStatus.Idle -> stringResource(R.string.knowledge_ui_record_live_status)
}

@Composable
private fun syncDetailMessage(state: MeetingRecordingUiState): String? = when (state.syncStatus) {
    RecordingSyncStatus.Paused -> when (state.pauseReason) {
        RecordingSyncPauseReason.KbDisabled -> stringResource(R.string.knowledge_ui_record_sync_paused_disabled)
        RecordingSyncPauseReason.KbReadOnly -> stringResource(R.string.knowledge_ui_record_sync_paused_readonly)
        else -> stringResource(R.string.knowledge_ui_record_sync_paused_auth)
    }
    RecordingSyncStatus.WaitingRetry -> stringResource(R.string.knowledge_ui_record_sync_failed)
    RecordingSyncStatus.Failed -> stringResource(R.string.knowledge_ui_record_sync_failed)
    else -> null
}
