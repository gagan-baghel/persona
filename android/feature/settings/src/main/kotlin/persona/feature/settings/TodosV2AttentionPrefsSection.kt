package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import java.time.LocalTime
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.QuietHours
import persona.core.contracts.api.TodosV2AttentionPrefsPolicy
import persona.core.contracts.api.TodosV2AutoSeen
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTimePickerDialog
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

/**
 * Progressive-disclosure attention & display preferences panel aligned 1:1 with
 * `web/src/views/settings/TodosV2AttentionPrefs.tsx`:
 * - Auto-clear unseen badge (`todos_v2_auto_seen`)
 * - Pending review quiet window (`todos_v2_pending_review_sla_hours`)
 * - Non-urgent decision deferral window (`todos_v2_can_wait_sla_hours`)
 * - Task quiet hours (`todos_v2_quiet_hours`, 24h HH:MM-HH:MM with distinct start/end)
 * - Digest batch window (`todos_v2_digest_window_minutes`, synced via `/attention-prefs` with `/assistant` fallback)
 * - Fold non-urgent subtasks under parent goals (`todos_v2_fold_children`)
 */
@Composable
internal fun TodosV2AttentionPrefsSection(
    shownManagerId: String,
    requestManager: String?,
    assistantApi: LabsAssistantApi?,
    pushGradingApi: PushGradingApi?,
    config: AssistantConfig?,
    onConfigSaved: (AssistantConfig) -> Unit = {},
    standalone: Boolean = false,
) {
    val latestOnConfigSaved by rememberUpdatedState(onConfigSaved)
    val controller = remember(shownManagerId, requestManager, assistantApi, pushGradingApi) {
        TodosV2AttentionPrefsController(
            shownManagerId = shownManagerId,
            requestManager = requestManager,
            assistantApi = assistantApi,
            pushGradingApi = pushGradingApi,
            onConfigSaved = { latestOnConfigSaved(it) },
            initialConfig = config,
        )
    }
    LaunchedEffect(controller, config) {
        controller.syncConfig(config)
    }
    LaunchedEffect(controller) {
        controller.load(config)
    }
    TodosV2AttentionPrefsBody(controller = controller, standalone = standalone)
}

@Composable
internal fun TodosV2AttentionPrefsSheet(
    shownManagerId: String,
    requestManager: String?,
    assistantApi: LabsAssistantApi?,
    pushGradingApi: PushGradingApi?,
    config: AssistantConfig?,
    onConfigSaved: (AssistantConfig) -> Unit = {},
    onDismiss: () -> Unit,
) {
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_push_grading_task_prefs_title),
        scrollable = true,
        modifier = Modifier.testTag("todos-v2-attention-prefs-sheet"),
    ) {
        TodosV2AttentionPrefsSection(
            shownManagerId = shownManagerId,
            requestManager = requestManager,
            assistantApi = assistantApi,
            pushGradingApi = pushGradingApi,
            config = config,
            onConfigSaved = onConfigSaved,
            standalone = true,
        )
    }
}

@Composable
internal fun TodosV2AttentionPrefsBody(
    controller: TodosV2AttentionPrefsController,
    standalone: Boolean = false,
) {
    val ui by controller.state.collectAsState()
    val scope = rememberCoroutineScope()
    val enabled = !ui.saving

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("todos-v2-attention-prefs"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (!ui.loaded) {
            val loadErr = ui.loadError
            if (loadErr != null) {
                JNotice(
                    text = loadErr.resolve(LocalContext.current.resources),
                    title = if (loadErr is SettingsUiText.Raw) {
                        stringResource(R.string.settings_push_grading_task_prefs_load_failed)
                    } else null,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_push_grading_retry),
                    onAction = { scope.launch { controller.load(configHint = null) } },
                    modifier = Modifier.testTag("todos-v2-prefs-load-error"),
                )
            } else {
                JLoading(
                    text = stringResource(R.string.settings_push_grading_task_prefs_loading),
                    modifier = Modifier.testTag("todos-v2-prefs-loading"),
                )
            }
        } else {
            if (!standalone || ui.saving || ui.saved) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    if (!standalone) {
                        Text(
                            text = stringResource(R.string.settings_push_grading_task_prefs_title),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink2,
                        )
                    } else {
                        Text("", style = PersonaTheme.type.caption)
                    }
                    when {
                        ui.saving -> Text(
                            text = stringResource(R.string.settings_push_grading_task_prefs_saving),
                            style = PersonaTheme.type.micro,
                            color = PersonaTheme.palette.ink3,
                        )
                        ui.saved -> Text(
                            text = stringResource(R.string.settings_push_grading_task_prefs_saved),
                            style = PersonaTheme.type.micro,
                            color = PersonaTheme.palette.ink2,
                            modifier = Modifier.testTag("todos-v2-prefs-saved"),
                        )
                    }
                }
            }
            ui.error?.let { err ->
                JNotice(
                    text = err.resolve(LocalContext.current.resources),
                    status = Status.NeedsYou,
                    modifier = Modifier.testTag("todos-v2-prefs-error"),
                )
            }

            Column {
                JGroupItem(GroupPosition.of(0, 6)) {
                    ChipChoiceRow(
                        title = stringResource(R.string.settings_push_grading_auto_seen_label),
                        subtitle = stringResource(R.string.settings_push_grading_auto_seen_hint),
                        options = TodosV2AttentionPrefsPolicy.AUTO_SEEN_OPTIONS,
                        selected = ui.prefs.autoSeen,
                        enabled = enabled,
                        labelOf = { autoSeenLabel(it) },
                        tagOf = { "todos-v2-auto-seen-$it" },
                        onSelect = { scope.launch { controller.saveAutoSeen(it) } },
                    )
                }
                JGroupItem(GroupPosition.of(1, 6)) {
                    ChipChoiceRow(
                        title = stringResource(R.string.settings_push_grading_pending_review_label),
                        subtitle = stringResource(R.string.settings_push_grading_pending_review_hint),
                        options = TodosV2AttentionPrefsPolicy.PENDING_REVIEW_SLA_OPTIONS,
                        selected = ui.prefs.pendingReviewSlaHours,
                        enabled = enabled,
                        labelOf = { hoursOptionLabel(it, R.string.settings_push_grading_pending_review_off) },
                        tagOf = { "todos-v2-pending-review-$it" },
                        onSelect = { scope.launch { controller.savePendingReviewSla(it) } },
                    )
                }
                JGroupItem(GroupPosition.of(2, 6)) {
                    ChipChoiceRow(
                        title = stringResource(R.string.settings_push_grading_can_wait_label),
                        subtitle = stringResource(R.string.settings_push_grading_can_wait_hint),
                        options = TodosV2AttentionPrefsPolicy.CAN_WAIT_SLA_OPTIONS,
                        selected = ui.prefs.canWaitSlaHours,
                        enabled = enabled,
                        labelOf = { hoursOptionLabel(it, R.string.settings_push_grading_can_wait_off) },
                        tagOf = { "todos-v2-can-wait-$it" },
                        onSelect = { scope.launch { controller.saveCanWaitSla(it) } },
                    )
                }
                JGroupItem(GroupPosition.of(3, 6)) {
                    TaskQuietHoursRow(
                        savedRange = ui.prefs.quietHours,
                        invalid = ui.quietValidationError,
                        enabled = enabled,
                        onClearInvalid = controller::clearQuietValidationError,
                        onSave = { start, end -> scope.launch { controller.saveQuietHours(start, end) } },
                        onClear = { scope.launch { controller.clearQuietHours() } },
                    )
                }
                JGroupItem(GroupPosition.of(4, 6)) {
                    ChipChoiceRow(
                        title = stringResource(R.string.settings_push_grading_digest_label),
                        subtitle = stringResource(R.string.settings_push_grading_digest_hint),
                        options = TodosV2AttentionPrefsPolicy.DIGEST_WINDOW_OPTIONS,
                        selected = ui.prefs.digestWindowMinutes,
                        enabled = enabled,
                        labelOf = { minutesOptionLabel(it, R.string.settings_push_grading_digest_off) },
                        tagOf = { "todos-v2-digest-$it" },
                        onSelect = { scope.launch { controller.saveDigestWindow(it) } },
                    )
                }
                JGroupItem(GroupPosition.of(5, 6)) {
                    JSwitchRow(
                        title = stringResource(R.string.settings_push_grading_fold_children_label),
                        checked = ui.prefs.foldChildren,
                        onCheckedChange = { scope.launch { controller.saveFoldChildren(it) } },
                        modifier = Modifier.testTag("todos-v2-fold-children"),
                        subtitle = stringResource(R.string.settings_push_grading_fold_children_hint),
                        enabled = enabled,
                        subtitleLines = Int.MAX_VALUE,
                        titleLines = 2,
                    )
                }
            }
        }
    }
}

@Composable
private fun <T> ChipChoiceRow(
    title: String,
    subtitle: String,
    options: List<T>,
    selected: T,
    enabled: Boolean,
    labelOf: @Composable (T) -> String,
    tagOf: (T) -> String,
    onSelect: (T) -> Unit,
) {
    JRow {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(text = title, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
            Text(text = subtitle, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = Tokens.Space.xs)
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                options.forEach { option ->
                    JChip(
                        text = labelOf(option),
                        selected = option == selected,
                        onClick = if (enabled) ({ onSelect(option) }) else null,
                        muted = !enabled,
                        modifier = Modifier.testTag(tagOf(option)),
                    )
                }
            }
        }
    }
}

@Composable
private fun TaskQuietHoursRow(
    savedRange: String,
    invalid: Boolean,
    enabled: Boolean,
    onClearInvalid: () -> Unit,
    onSave: (String, String) -> Unit,
    onClear: () -> Unit,
) {
    val parsed = remember(savedRange) { TodosV2AttentionPrefsPolicy.parseQuietHours(savedRange) }
    var draftStart by remember(savedRange) { mutableStateOf(parsed?.first.orEmpty()) }
    var draftEnd by remember(savedRange) { mutableStateOf(parsed?.second.orEmpty()) }
    var pickingStart by remember { mutableStateOf<Boolean?>(null) }

    val hasDraft = draftStart.isNotEmpty() || draftEnd.isNotEmpty()
    val dirty = if (!hasDraft) savedRange.isNotEmpty() else "$draftStart-$draftEnd" != savedRange

    JRow {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = stringResource(R.string.settings_push_grading_quiet_hours_label),
                style = PersonaTheme.type.body,
                color = PersonaTheme.palette.ink,
            )
            Text(
                text = stringResource(R.string.settings_push_grading_quiet_hours_hint),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
            )
            if (invalid) {
                Text(
                    text = stringResource(R.string.settings_push_grading_quiet_hours_invalid),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.danger.text,
                    modifier = Modifier.testTag("todos-v2-quiet-hours-error"),
                )
            }
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = Tokens.Space.xs)
                    .horizontalScroll(rememberScrollState()),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JChip(
                    text = draftStart.ifEmpty { stringResource(R.string.settings_push_grading_quiet_hours_start) },
                    selected = draftStart.isNotEmpty(),
                    onClick = if (enabled) ({ pickingStart = true }) else null,
                    muted = !enabled,
                    modifier = Modifier.testTag("todos-v2-quiet-hours-start"),
                )
                Text("–", style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
                JChip(
                    text = draftEnd.ifEmpty { stringResource(R.string.settings_push_grading_quiet_hours_end) },
                    selected = draftEnd.isNotEmpty(),
                    onClick = if (enabled) ({ pickingStart = false }) else null,
                    muted = !enabled,
                    modifier = Modifier.testTag("todos-v2-quiet-hours-end"),
                )
                JButton(
                    text = stringResource(R.string.settings_push_grading_quiet_hours_save),
                    onClick = { onSave(draftStart, draftEnd) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = enabled && dirty,
                    modifier = Modifier.testTag("todos-v2-quiet-hours-save"),
                )
                if (savedRange.isNotEmpty() || hasDraft) {
                    JTextButton(
                        text = stringResource(R.string.settings_push_grading_quiet_hours_clear),
                        onClick = {
                            draftStart = ""
                            draftEnd = ""
                            onClearInvalid()
                            onClear()
                        },
                        enabled = enabled,
                        modifier = Modifier.testTag("todos-v2-quiet-hours-clear"),
                    )
                }
            }
        }
    }

    pickingStart?.let { isStart ->
        val currentClock = if (isStart) draftStart.ifEmpty { QuietHours.DEFAULT_START } else draftEnd.ifEmpty { QuietHours.DEFAULT_END }
        val initial = QuietHours.minutes(currentClock)?.let { LocalTime.of(it / 60, it % 60) }
        JTimePickerDialog(
            initial = initial,
            onPick = { picked ->
                val formatted = QuietHours.clock(picked.hour * 60 + picked.minute)
                if (isStart) draftStart = formatted else draftEnd = formatted
                onClearInvalid()
            },
            onDismiss = { pickingStart = null },
            title = stringResource(
                if (isStart) R.string.settings_push_grading_quiet_hours_start
                else R.string.settings_push_grading_quiet_hours_end,
            ),
        )
    }
}

@Composable
private fun autoSeenLabel(value: String): String = when (value) {
    TodosV2AutoSeen.OFF -> stringResource(R.string.settings_push_grading_auto_seen_off)
    TodosV2AutoSeen.SUBTASKS -> stringResource(R.string.settings_push_grading_auto_seen_subtasks)
    else -> stringResource(R.string.settings_push_grading_auto_seen_all)
}

@Composable
private fun hoursOptionLabel(hours: Int, offRes: Int): String =
    if (hours == 0) stringResource(offRes)
    else stringResource(R.string.settings_push_grading_attention_hours, hours)

@Composable
private fun minutesOptionLabel(minutes: Int, offRes: Int): String =
    if (minutes == 0) stringResource(offRes)
    else stringResource(R.string.settings_push_grading_attention_minutes, minutes)
