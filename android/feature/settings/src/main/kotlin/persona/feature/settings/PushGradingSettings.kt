package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.parseTime
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons

/**
 * Holds remembered state & sheet visibility for Settings › Notifications › Push grading,
 * Attention mode, Urgent calls, Held pushes, and Task attention preferences.
 *
 * Strictly obeys the multi-manager contract:
 * - Local keying uses [shownManagerId] (`assistant.id` / `choice.shown`).
 * - HTTP `X-Persona-Manager` header uses [requestManager] (`assistant.choice.manager`).
 */
internal class PushGradingHost(
    val controller: PushGradingSettingsController,
    val shownManagerId: String,
    val requestManager: String?,
    val pushGradingApi: PushGradingApi?,
    val labsApi: LabsAssistantApi?,
    val scope: CoroutineScope,
    val onOpenHeld: () -> Unit,
    val onOpenTaskPrefs: () -> Unit,
)

@Composable
internal fun rememberPushGradingHost(
    available: Boolean,
    pushGradingApi: PushGradingApi?,
    fallbackDeviceSettings: DeviceSettings?,
    assistantManagement: AssistantManagement?,
    assistant: CurrentAssistant,
    assistantRepository: AssistantRepository?,
    onNavigate: ((NavKey) -> Unit)?,
): PushGradingHost {
    val shownManagerId = assistant.id.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
    val requestManager = assistant.choice.manager
    val scope = rememberCoroutineScope()
    val controller = remember(pushGradingApi, fallbackDeviceSettings) {
        PushGradingSettingsController(
            api = pushGradingApi,
            fallbackDeviceSettings = fallbackDeviceSettings,
        )
    }
    val labsApi = remember(assistantManagement, shownManagerId) {
        assistantManagement?.forManager(shownManagerId)?.labsApi()
    }
    var heldOpen by remember { mutableStateOf(false) }
    var taskPrefsOpen by remember { mutableStateOf(false) }

    LaunchedEffect(controller, available) {
        if (available) {
            controller.loadSwitch()
        }
    }
    LaunchedEffect(controller, available, shownManagerId, requestManager) {
        if (available) {
            controller.loadAttention(requestManager)
            controller.loadUrgentCallRing(requestManager)
        }
    }
    LaunchedEffect(heldOpen, controller) {
        if (heldOpen) {
            controller.loadHeldPushes()
        } else {
            controller.cancelHeldPushes()
        }
    }

    val state by controller.state.collectAsState()
    if (heldOpen && available && state.showHeldEntry) {
        HeldPushesSheet(
            state = state.heldPushes,
            onRefresh = { scope.launch { controller.loadHeldPushes() } },
            onDismiss = { heldOpen = false },
            onNavigate = onNavigate,
        )
    }
    if (taskPrefsOpen && available && labsApi != null) {
        // Always pass config = null so the standalone sheet fetches the full GET /api/v1/assistant config
        // (AssistantSnapshot only carries Labs booleans and omits the six todos_v2_* preference fields).
        TodosV2AttentionPrefsSheet(
            shownManagerId = shownManagerId,
            requestManager = requestManager,
            assistantApi = labsApi,
            pushGradingApi = pushGradingApi,
            config = null,
            onConfigSaved = { cfg ->
                scope.launch { assistantRepository?.applyAssistantConfig(shownManagerId, cfg) }
            },
            onDismiss = { taskPrefsOpen = false },
        )
    }

    return remember(controller, shownManagerId, requestManager, pushGradingApi, labsApi, scope) {
        PushGradingHost(
            controller = controller,
            shownManagerId = shownManagerId,
            requestManager = requestManager,
            pushGradingApi = pushGradingApi,
            labsApi = labsApi,
            scope = scope,
            onOpenHeld = { heldOpen = true },
            onOpenTaskPrefs = { taskPrefsOpen = true },
        )
    }
}

internal fun LazyListScope.urgentCallRingItems(host: PushGradingHost, available: Boolean) {
    if (!available) return
    item("urgent-call-ring") {
        val ui by host.controller.state.collectAsState()
        val urgent = ui.urgentCallRing ?: return@item
        Column(Modifier.padding(top = Tokens.Space.s).testTag("urgent-call-ring-group")) {
            JSectionHeader(stringResource(R.string.settings_push_grading_urgent_title))
            JGroupItem(GroupPosition.Single) {
                JSwitchRow(
                    title = stringResource(R.string.settings_push_grading_urgent_computers),
                    checked = urgent.ringComputers,
                    onCheckedChange = { on ->
                        host.scope.launch { host.controller.toggleUrgentCallRing(on, host.requestManager) }
                    },
                    subtitle = stringResource(R.string.settings_push_grading_urgent_computers_hint),
                    leadingIcon = PersonaIcons.phone,
                    enabled = urgent.canWrite && !ui.urgentCallBusy,
                    modifier = Modifier.testTag("urgent-call-ring-switch"),
                )
            }
            ui.urgentCallError?.let { err ->
                JNotice(
                    text = err.resolve(LocalContext.current.resources),
                    status = Status.NeedsYou,
                    modifier = Modifier.padding(top = Tokens.Space.xs),
                )
            }
        }
    }
}

internal fun LazyListScope.pushGradingItems(host: PushGradingHost, available: Boolean) {
    if (!available) return
    item("push-grading") {
        PushGradingGroup(host)
    }
    item("attention-mode") {
        AttentionModeGroup(host)
    }
    if (host.labsApi != null) {
        item("task-attention-prefs-entry") {
            Column(Modifier.padding(top = Tokens.Space.m)) {
                JGroupItem(GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.settings_push_grading_task_prefs_title),
                        subtitle = stringResource(R.string.settings_push_grading_task_prefs_entry_hint),
                        leadingIcon = PersonaIcons.options,
                        onClick = host.onOpenTaskPrefs,
                        modifier = Modifier.testTag("notifications-task-attention-prefs-entry"),
                    )
                }
            }
        }
    }
}

@Composable
private fun PushGradingGroup(host: PushGradingHost) {
    val ui by host.controller.state.collectAsState()
    val hasHeldRow = ui.showHeldEntry && host.pushGradingApi != null
    val groupCount = if (hasHeldRow) 2 else 1

    Column(Modifier.padding(top = Tokens.Space.m).testTag("push-grading-group")) {
        JSectionHeader(stringResource(R.string.settings_push_grading_section))
        when (val sw = ui.switchState) {
            PushGradingSwitchState.Loading -> {
                JGroupItem(GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.settings_notify_low_distraction),
                        subtitle = stringResource(R.string.settings_push_grading_loading),
                        leadingIcon = PersonaIcons.notifications,
                        trailing = { JLoading() },
                        modifier = Modifier.testTag("push-grading-loading"),
                    )
                }
            }
            PushGradingSwitchState.Unsupported -> {
                JGroupItem(GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.settings_notify_low_distraction),
                        subtitle = stringResource(R.string.settings_push_grading_unsupported),
                        leadingIcon = PersonaIcons.notifications,
                        subtitleLines = Int.MAX_VALUE,
                        modifier = Modifier.testTag("push-grading-unsupported"),
                    )
                }
            }
            is PushGradingSwitchState.Error -> {
                JNotice(
                    text = sw.detail ?: stringResource(R.string.settings_push_grading_load_failed),
                    title = stringResource(R.string.settings_push_grading_load_failed),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_push_grading_retry),
                    onAction = { host.scope.launch { host.controller.loadSwitch() } },
                    modifier = Modifier.testTag("push-grading-load-error"),
                )
            }
            is PushGradingSwitchState.Ready -> {
                JGroupItem(GroupPosition.of(0, groupCount)) {
                    JSwitchRow(
                        title = stringResource(R.string.settings_notify_low_distraction),
                        checked = sw.enabled,
                        onCheckedChange = { on ->
                            host.scope.launch { host.controller.toggleSwitch(on) }
                        },
                        subtitle = stringResource(R.string.settings_notify_low_distraction_subtitle),
                        leadingIcon = PersonaIcons.notifications,
                        enabled = !ui.switchBusy,
                        modifier = Modifier.testTag("push-grading-switch"),
                    )
                }
                if (hasHeldRow) {
                    JGroupItem(GroupPosition.of(1, groupCount)) {
                        JRow(
                            title = stringResource(R.string.settings_push_grading_held_entry),
                            subtitle = stringResource(R.string.settings_push_grading_held_entry_hint),
                            leadingIcon = PersonaIcons.backgroundWaiting,
                            onClick = host.onOpenHeld,
                            modifier = Modifier.testTag("held-pushes-entry"),
                        )
                    }
                }
            }
        }
        ui.switchError?.let { err ->
            JNotice(
                text = err.resolve(LocalContext.current.resources),
                status = Status.NeedsYou,
                modifier = Modifier
                    .padding(top = Tokens.Space.xs)
                    .testTag("push-grading-save-error"),
            )
        }
        SettingsCaption(
            text = stringResource(R.string.settings_notify_low_distraction_footer),
            modifier = Modifier.padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.s),
        )
    }
}

@Composable
private fun AttentionModeGroup(host: PushGradingHost) {
    val ui by host.controller.state.collectAsState()
    when (val attn = ui.attentionState) {
        AttentionModeUiState.Unsupported -> return
        AttentionModeUiState.Loading -> {
            Column(Modifier.padding(top = Tokens.Space.s)) {
                JSectionHeader(stringResource(R.string.settings_push_grading_attention_title))
                JGroupItem(GroupPosition.Single) {
                    JLoading(modifier = Modifier.padding(Tokens.Space.m))
                }
            }
        }
        is AttentionModeUiState.Error -> {
            Column(Modifier.padding(top = Tokens.Space.s)) {
                JSectionHeader(stringResource(R.string.settings_push_grading_attention_title))
                JNotice(
                    text = attn.detail ?: stringResource(R.string.settings_push_grading_attention_load_failed),
                    title = stringResource(R.string.settings_push_grading_attention_load_failed),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_push_grading_retry),
                    onAction = { host.scope.launch { host.controller.loadAttention(host.requestManager) } },
                    modifier = Modifier.testTag("attention-mode-load-error"),
                )
            }
        }
        is AttentionModeUiState.Ready -> {
            AttentionModeCard(
                status = attn.status,
                busy = ui.attentionBusy,
                error = ui.attentionError,
                onSelect = { mode, minutes ->
                    host.scope.launch { host.controller.setAttentionMode(mode, minutes, host.requestManager) }
                },
            )
        }
    }
}

@Composable
private fun AttentionModeCard(
    status: AttentionStatusResponse,
    busy: Boolean,
    error: SettingsUiText?,
    onSelect: (mode: String, minutes: Int?) -> Unit,
) {
    val active = status.attention
    val locale = currentLocale
    val presets = remember(status.maxMinutes) {
        val cap = status.maxMinutes.coerceAtLeast(1)
        PushGradingSettingsController.ATTENTION_DURATION_PRESETS.filter { it <= cap }
            .ifEmpty { listOf(cap) }
    }
    var selectedMinutes by remember(presets) {
        mutableIntStateOf(
            if (PushGradingSettingsController.DEFAULT_ATTENTION_MINUTES in presets) {
                PushGradingSettingsController.DEFAULT_ATTENTION_MINUTES
            } else {
                presets.first()
            },
        )
    }
    val modes = remember(status.modes) {
        status.modes.filter { it in AttentionMode.ORDERED }.ifEmpty { AttentionMode.ORDERED }
    }
    val untilFormatted = remember(active.until, locale) {
        active.until?.let(::parseTime)?.let { LocalizedFormats.format(it, LocalizedFormats.TIME, locale) }
    }

    Column(Modifier.padding(top = Tokens.Space.s).testTag("attention-mode-group")) {
        JSectionHeader(stringResource(R.string.settings_push_grading_attention_title))
        JGroupItem(GroupPosition.Single) {
            JRow {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        text = attentionModeDescription(active.mode),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                    )
                    if (active.isActive && untilFormatted != null) {
                        Text(
                            text = stringResource(R.string.settings_push_grading_attention_until, untilFormatted),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink,
                            modifier = Modifier.testTag("attention-mode-until"),
                        )
                    }
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        modes.forEach { mode ->
                            JChip(
                                text = attentionModeLabel(mode),
                                selected = active.mode == mode,
                                onClick = if (status.canWrite && !busy) {
                                    {
                                        val mins = if (mode == AttentionMode.NORMAL) null else selectedMinutes
                                        onSelect(mode, mins)
                                    }
                                } else null,
                                muted = !status.canWrite || busy,
                                modifier = Modifier.testTag("attention-mode-$mode"),
                            )
                        }
                    }
                    if (status.canWrite) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .horizontalScroll(rememberScrollState()),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            Text(
                                text = stringResource(R.string.settings_push_grading_attention_duration),
                                style = PersonaTheme.type.micro,
                                color = PersonaTheme.palette.ink3,
                            )
                            presets.forEach { minutes ->
                                JChip(
                                    text = formatDurationPreset(minutes),
                                    selected = selectedMinutes == minutes,
                                    onClick = if (!busy) {
                                        {
                                            selectedMinutes = minutes
                                            if (active.isActive) onSelect(active.mode, minutes)
                                        }
                                    } else null,
                                    muted = busy,
                                    modifier = Modifier.testTag("attention-duration-$minutes"),
                                )
                            }
                        }
                        if (active.isActive) {
                            JButton(
                                text = stringResource(R.string.settings_push_grading_attention_end_now),
                                onClick = { onSelect(AttentionMode.NORMAL, null) },
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Small,
                                enabled = !busy,
                                modifier = Modifier.testTag("attention-mode-end-now"),
                            )
                        }
                    } else {
                        Text(
                            text = stringResource(R.string.settings_push_grading_attention_readonly),
                            style = PersonaTheme.type.micro,
                            color = PersonaTheme.palette.ink3,
                            modifier = Modifier.testTag("attention-mode-readonly"),
                        )
                    }
                }
            }
        }
        error?.let { err ->
            JNotice(
                text = err.resolve(LocalContext.current.resources),
                status = Status.NeedsYou,
                modifier = Modifier
                    .padding(top = Tokens.Space.xs)
                    .testTag("attention-mode-save-error"),
            )
        }
        SettingsCaption(
            text = stringResource(R.string.settings_push_grading_attention_footer),
            modifier = Modifier.padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.s),
        )
    }
}

@Composable
private fun attentionModeLabel(mode: String): String = when (mode) {
    AttentionMode.FRAGMENT -> stringResource(R.string.settings_push_grading_attention_mode_fragment)
    AttentionMode.IMMERSIVE -> stringResource(R.string.settings_push_grading_attention_mode_immersive)
    AttentionMode.QUIET -> stringResource(R.string.settings_push_grading_attention_mode_quiet)
    else -> stringResource(R.string.settings_push_grading_attention_mode_normal)
}

@Composable
private fun attentionModeDescription(mode: String): String = when (mode) {
    AttentionMode.FRAGMENT -> stringResource(R.string.settings_push_grading_attention_desc_fragment)
    AttentionMode.IMMERSIVE -> stringResource(R.string.settings_push_grading_attention_desc_immersive)
    AttentionMode.QUIET -> stringResource(R.string.settings_push_grading_attention_desc_quiet)
    else -> stringResource(R.string.settings_push_grading_attention_desc_normal)
}

@Composable
private fun formatDurationPreset(minutes: Int): String =
    if (minutes >= 60 && minutes % 60 == 0) {
        stringResource(R.string.settings_push_grading_attention_hours, minutes / 60)
    } else {
        stringResource(R.string.settings_push_grading_attention_minutes, minutes)
    }
