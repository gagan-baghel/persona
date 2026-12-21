package persona.feature.assistant.settings

import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AutoSupervisionMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.contracts.api.StandingMemoryBytes
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRadio
import persona.core.designsystem.JRow
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitch
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.stableAlpha
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.assistant.R

/** An older hub's retired `model_led` reads by its old name (Balanced); a newer hub's tier as it is. */
@Suppress("DEPRECATION")
@Composable
internal fun orchestrationPolicyLabel(policy: OrchestrationPolicy): String = when (policy) {
    OrchestrationPolicy.Guided -> stringResource(R.string.assistant_settings_orchestration_policy_guided)
    OrchestrationPolicy.Autonomous -> stringResource(R.string.assistant_settings_orchestration_policy_autonomous)
    OrchestrationPolicy.ModelLed -> stringResource(R.string.assistant_settings_orchestration_policy_model_led)
    else -> policy.wire
}

@Suppress("DEPRECATION")
@Composable
internal fun orchestrationPolicyDescription(policy: OrchestrationPolicy): String = when (policy) {
    OrchestrationPolicy.Guided -> stringResource(R.string.assistant_settings_orchestration_policy_desc_guided)
    OrchestrationPolicy.Autonomous -> stringResource(R.string.assistant_settings_orchestration_policy_desc_autonomous)
    OrchestrationPolicy.ModelLed -> stringResource(R.string.assistant_settings_orchestration_policy_desc_model_led_legacy)
    else -> stringResource(R.string.assistant_settings_orchestration_policy_caption)
}

@Composable
internal fun autoSupervisionModeLabel(mode: AutoSupervisionMode): String = when (mode) {
    AutoSupervisionMode.All -> stringResource(R.string.assistant_settings_auto_supervision_mode_all)
    AutoSupervisionMode.Outcomes -> stringResource(R.string.assistant_settings_auto_supervision_mode_outcomes)
    AutoSupervisionMode.Off -> stringResource(R.string.assistant_settings_auto_supervision_mode_off)
    is AutoSupervisionMode.Unknown -> mode.wire
}

@Composable
internal fun standingMemoryLabel(bytes: StandingMemoryBytes): String = when (bytes) {
    StandingMemoryBytes.Kb4 -> stringResource(R.string.assistant_settings_standing_memory_4kb)
    StandingMemoryBytes.Kb8 -> stringResource(R.string.assistant_settings_standing_memory_8kb)
    StandingMemoryBytes.Kb16 -> stringResource(R.string.assistant_settings_standing_memory_16kb)
    is StandingMemoryBytes.Unknown -> bytes.bytes.toString()
}

@Composable
internal fun followUpBehaviorLabel(immediate: Boolean): String = stringResource(
    if (immediate) R.string.assistant_settings_follow_up_behavior_immediate
    else R.string.assistant_settings_follow_up_behavior_queue,
)

/**
 * Unified follow-up message behavior picker (#3278, #23266, #32511) for both Assistant and Agents:
 * Queue (default, false) or Steer (true), shown only when the hub reports `interject_background`.
 */
@Composable
internal fun AssistantFollowUpBehaviorRow(
    immediate: Boolean,
    enabled: Boolean,
    onPick: (Boolean) -> Unit,
) {
    var choosing by remember { mutableStateOf(false) }
    val title = stringResource(R.string.assistant_settings_follow_up_behavior)
    JRow(
        title = title,
        modifier = Modifier.testTag("assistant-follow-up-behavior"),
        leadingIcon = PersonaIcons.message,
        value = followUpBehaviorLabel(immediate),
        enabled = enabled,
        titleLines = 3,
        onClick = { choosing = true },
    )
    if (choosing && enabled) {
        val options = listOf(false, true)
        JSheet(onDismiss = { choosing = false }, title = title) {
            LazyColumn {
                itemsIndexed(options, key = { _, option -> option }) { index, option ->
                    JGroupItem(GroupPosition.of(index, options.size)) {
                        JRow(
                            title = followUpBehaviorLabel(option),
                            subtitle = stringResource(
                                if (option) R.string.assistant_settings_follow_up_behavior_immediate_subtitle
                                else R.string.assistant_settings_follow_up_behavior_queue_subtitle,
                            ),
                            subtitleLines = 3,
                            leading = { JRadio(immediate == option, null) },
                            chevron = false,
                            onClick = {
                                choosing = false
                                onPick(option)
                            },
                        )
                    }
                }
            }
        }
    }
}

/** The orchestration choices Settings offers: Conservative (`guided`, the default) and Autonomous (#29028). */
internal val OrchestrationPolicyChoices: List<OrchestrationPolicy> = OrchestrationPolicy.OPTIONS

/** The hub's `orchestration_policy_notice` after it moved a retired `model_led` to `guided`. */
internal const val ModelLedRetiredNotice = "model_led_retired"

/** Remembers on this device that the owner has read the one-time notice that Balanced was retired. */
internal class OrchestrationNoticeSeen(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("persona-assistant", Context.MODE_PRIVATE)
    fun seen(notice: String): Boolean = prefs.getBoolean(KEY_PREFIX + notice, false)
    fun markSeen(notice: String) = prefs.edit().putBoolean(KEY_PREFIX + notice, true).apply()

    private companion object {
        const val KEY_PREFIX = "orchestration_policy_notice."
    }
}

/**
 * Two-choice task orchestration policy segmented control (Conservative / Autonomous),
 * rendered natively across Glass, Brief, and Board via [JSegmented] inside a [JCard].
 * Shown only when the hub reports `orchestration_policy`. A value this app does not offer (an older hub's `model_led`,
 * shown by its old name, or a newer hub's tier, shown as it is) selects no segment; either choice switches it in one tap
 * (Autonomous still asks first). [notice] is the hub's one-time `orchestration_policy_notice`, shown until the owner taps
 * Got it. [slims] are the prompt slimming switches the hub reports, drawn inside the same card under a divider (a group
 * of their own would draw the Glass group's top edge right under the card, which reads as a stray line in dark mode).
 */
@Composable
internal fun AssistantOrchestrationPolicyCard(
    policy: OrchestrationPolicy,
    enabled: Boolean,
    onPick: (OrchestrationPolicy) -> Unit,
    notice: String? = null,
    slims: List<Pair<PromptSlimSwitch, Boolean>> = emptyList(),
    onSlim: (PromptSlimSwitch, Boolean) -> Unit = { _, _ -> },
) {
    val options = OrchestrationPolicyChoices
    val selected = options.indexOf(policy)
    val current = orchestrationPolicyLabel(policy).takeIf { policy !in options }
    val context = LocalContext.current
    val seen = remember(context) { OrchestrationNoticeSeen(context) }
    var showNotice by remember(notice) { mutableStateOf(notice == ModelLedRetiredNotice && !seen.seen(notice)) }
    JCard(Modifier.testTag("assistant-orchestration-policy")) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                stringResource(R.string.assistant_settings_orchestration_policy),
                style = PersonaTheme.type.label,
                color = PersonaTheme.palette.ink,
            )
            if (current != null) {
                Text(
                    current,
                    modifier = Modifier.testTag("assistant-orchestration-policy-current"),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
        }
        Spacer(Modifier.height(Tokens.Space.s))
        JSegmented(
            options = options.map { JSegment(orchestrationPolicyLabel(it)) },
            selected = selected,
            onSelect = { index ->
                if (enabled) {
                    options.getOrNull(index)?.let(onPick)
                }
            },
            compact = true,
        )
        Spacer(Modifier.height(Tokens.Space.s))
        Text(
            orchestrationPolicyDescription(policy),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        if (showNotice && notice != null) {
            Spacer(Modifier.height(Tokens.Space.m))
            Column(Modifier.fillMaxWidth().testTag("assistant-orchestration-policy-notice")) {
                Text(
                    stringResource(R.string.assistant_settings_orchestration_policy_model_led_retired),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink,
                )
                JButton(
                    stringResource(R.string.assistant_settings_orchestration_policy_notice_dismiss),
                    {
                        seen.markSeen(notice)
                        showNotice = false
                    },
                    Modifier.padding(top = Tokens.Space.s).testTag("assistant-orchestration-policy-notice-dismiss"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                )
            }
        }
        val autonomous = policy == OrchestrationPolicy.Autonomous
        slims.forEach { (switch, value) ->
            JDivider(Modifier.padding(vertical = Tokens.Space.s))
            AssistantPromptSlimRow(switch, value, autonomous, enabled) { on -> onSlim(switch, on) }
        }
    }
}

/**
 * The three prompt slimming switches under the orchestration card, and the switches of the same form beside them
 * (scheduled conclusions in the main conversation, #30415; a launcher fallback for scheduled runs, #30414), each a
 * separate hub setting.
 */
internal enum class PromptSlimSwitch(val tag: String, val title: Int, val hint: Int) {
    RuntimeSlim("assistant-prompt-runtime-slim", R.string.assistant_settings_prompt_runtime_slim, R.string.assistant_settings_prompt_runtime_slim_hint),
    ContextDedup("assistant-prompt-context-dedup", R.string.assistant_settings_prompt_context_dedup, R.string.assistant_settings_prompt_context_dedup_hint),
    WorkerSlim("assistant-prompt-worker-slim", R.string.assistant_settings_prompt_worker_slim, R.string.assistant_settings_prompt_worker_slim_hint),
    ConclusionRelay(
        "assistant-schedule-conclusion-relay",
        R.string.assistant_settings_schedule_conclusion_relay,
        R.string.assistant_settings_schedule_conclusion_relay_hint,
    ),
    LauncherFallback(
        "assistant-schedule-launcher-fallback",
        R.string.assistant_settings_schedule_launcher_fallback,
        R.string.assistant_settings_schedule_launcher_fallback_hint,
    );

    /** The value the hub reported, or null on an older hub (the row is hidden). */
    fun value(config: AssistantConfig): Boolean? = when (this) {
        RuntimeSlim -> config.promptRuntimeSlim
        ContextDedup -> config.promptContextDedup
        WorkerSlim -> config.promptWorkerSlim
        ConclusionRelay -> config.scheduleConclusionRelay
        LauncherFallback -> config.scheduleLauncherFallback
    }

    /** A sparse update that writes only this switch. */
    fun update(on: Boolean): AssistantConfigUpdate = when (this) {
        RuntimeSlim -> AssistantConfigUpdate(promptRuntimeSlim = on)
        ContextDedup -> AssistantConfigUpdate(promptContextDedup = on)
        WorkerSlim -> AssistantConfigUpdate(promptWorkerSlim = on)
        ConclusionRelay -> AssistantConfigUpdate(scheduleConclusionRelay = on)
        LauncherFallback -> AssistantConfigUpdate(scheduleLauncherFallback = on)
    }

    fun with(config: AssistantConfig, on: Boolean?): AssistantConfig = when (this) {
        RuntimeSlim -> config.copy(promptRuntimeSlim = on)
        ContextDedup -> config.copy(promptContextDedup = on)
        WorkerSlim -> config.copy(promptWorkerSlim = on)
        ConclusionRelay -> config.copy(scheduleConclusionRelay = on)
        LauncherFallback -> config.copy(scheduleLauncherFallback = on)
    }
}

/**
 * Whether a prompt slimming switch is read-only: under Autonomous, when the hub reports it on. A hub from #29028 on
 * reports all three on there (the tier turns them on without rewriting what is saved). A hub before it lets the saved
 * value win under Autonomous and may report one off: that switch stays editable, because there what is saved applies.
 */
internal fun promptSlimLocked(autonomous: Boolean, value: Boolean): Boolean = autonomous && value

/**
 * One prompt slimming switch, a row inside the orchestration card. It shows the value the hub reports; when
 * [promptSlimLocked] it reads "On with Autonomous" and a tap writes nothing, otherwise a tap toggles it.
 */
@Composable
internal fun AssistantPromptSlimRow(
    switch: PromptSlimSwitch,
    value: Boolean,
    autonomous: Boolean,
    enabled: Boolean,
    onToggle: (Boolean) -> Unit,
) {
    val locked = promptSlimLocked(autonomous, value)
    val active = enabled && !locked
    Row(
        Modifier.fillMaxWidth().testTag(switch.tag)
            .toggleable(value = value, enabled = active, role = Role.Switch, onValueChange = { if (!locked) onToggle(it) })
            .stableAlpha(if (active) 1f else 0.45f)
            .padding(vertical = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(stringResource(switch.title), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
            Text(
                stringResource(if (locked) R.string.assistant_settings_prompt_slim_with_autonomous else switch.hint),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
            )
        }
        Spacer(Modifier.width(Tokens.Space.m))
        JSwitch(value, null, enabled = active)
    }
}

/** Explicit confirmation dialog required before escalating to Full Autonomy (`autonomous`). */
@Composable
internal fun AssistantAutonomousConfirmDialog(
    busy: Boolean,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.assistant_settings_autonomous_confirm_title),
        text = stringResource(R.string.assistant_settings_autonomous_confirm_body),
        confirm = stringResource(R.string.assistant_settings_autonomous_confirm_action) to onConfirm,
        dismiss = stringResource(R.string.assistant_settings_cancel) to onDismiss,
        confirmEnabled = !busy,
        confirmLoading = busy,
    )
}

/**
 * Automatic supervision messages picker (#16475): All / Results and decisions only / Off on current hubs,
 * or All / Off on hubs that only report the older boolean switch.
 */
@Composable
internal fun AssistantSupervisionModeRow(
    mode: AutoSupervisionMode,
    choices: List<AutoSupervisionMode>,
    enabled: Boolean,
    onPick: (AutoSupervisionMode) -> Unit,
) {
    var choosing by remember { mutableStateOf(false) }
    val title = stringResource(R.string.assistant_settings_auto_supervision_mode)
    JRow(
        title = title,
        modifier = Modifier.testTag("assistant-supervision-mode"),
        leadingIcon = PersonaIcons.notifications,
        value = autoSupervisionModeLabel(mode),
        enabled = enabled,
        titleLines = 3,
        onClick = { choosing = true },
    )
    if (choosing && enabled) {
        val items = if (mode in choices) choices else listOf(mode) + choices
        JSheet(onDismiss = { choosing = false }, title = title) {
            LazyColumn {
                itemsIndexed(items, key = { _, it -> it.wire }) { index, option ->
                    val pickable = option in choices
                    JGroupItem(GroupPosition.of(index, items.size)) {
                        JRow(
                            title = autoSupervisionModeLabel(option),
                            leading = { JRadio(mode == option, null, enabled = pickable) },
                            chevron = false,
                            enabled = pickable,
                            onClick = if (pickable) ({ choosing = false; onPick(option) }) else null,
                        )
                    }
                }
            }
        }
    }
}

/** One 0–1440 minute window of the opt-in routine supervision digest (#24025). */
@Composable
internal fun AssistantDigestMinutesRow(
    field: SupervisionDigestMinutesField,
    value: Int,
    enabled: Boolean,
    onSave: (Int) -> Unit,
) {
    var editing by remember { mutableStateOf(false) }
    var draft by remember(value, editing) { mutableStateOf(value.toString()) }
    val title = stringResource(when (field) {
        SupervisionDigestMinutesField.Batch -> R.string.assistant_settings_supervision_digest_batch
        SupervisionDigestMinutesField.TodoInterval -> R.string.assistant_settings_supervision_digest_todo_interval
        SupervisionDigestMinutesField.DedupWindow -> R.string.assistant_settings_supervision_digest_dedup_window
    })
    val parsed = draft.toIntOrNull()
    val valid = parsed != null && parsed in 0..1440
    JRow(
        title = title,
        modifier = Modifier.testTag("assistant-digest-${field.name.lowercase()}"),
        value = stringResource(R.string.assistant_settings_supervision_digest_value, value),
        enabled = enabled,
        titleLines = 2,
        onClick = { editing = true },
    )
    if (editing && enabled) {
        JSheet(onDismiss = { editing = false }, title = title) {
            Column(Modifier.padding(Tokens.Space.l)) {
                JTextField(
                    value = draft,
                    onValueChange = { draft = it.filter(Char::isDigit).take(4) },
                    label = title,
                    supportingText = stringResource(R.string.assistant_settings_supervision_digest_range),
                    isError = !valid,
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.fillMaxWidth().testTag("assistant-digest-minutes-input"),
                )
                JButton(
                    stringResource(R.string.assistant_settings_save),
                    { if (valid) { editing = false; onSave(parsed!!) } },
                    Modifier.fillMaxWidth().padding(top = Tokens.Space.m).testTag("assistant-digest-minutes-save"),
                    enabled = valid,
                )
            }
        }
    }
}

/**
 * Memory extension standing (always-in-context) budget picker (#17862): 4 KB (default) / 8 KB / 16 KB,
 * shown only when the hub reports `memory_extension_standing_bytes`.
 */
@Composable
internal fun AssistantStandingMemorySection(
    current: StandingMemoryBytes,
    enabled: Boolean,
    onPick: (StandingMemoryBytes) -> Unit,
) {
    var choosing by remember { mutableStateOf(false) }
    val title = stringResource(R.string.assistant_settings_standing_memory)
    Column(Modifier.padding(top = Tokens.Space.m)) {
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = title,
                modifier = Modifier.testTag("assistant-standing-memory"),
                subtitle = stringResource(R.string.assistant_settings_standing_memory_hint),
                subtitleLines = 3,
                leadingIcon = PersonaIcons.memory,
                value = standingMemoryLabel(current),
                enabled = enabled,
                titleLines = 2,
                onClick = { choosing = true },
            )
        }
        Caption(stringResource(R.string.assistant_settings_standing_memory_footer))
    }
    if (choosing && enabled) {
        val options = StandingMemoryBytes.OPTIONS
        val items = if (current in options) options else listOf(current) + options
        JSheet(onDismiss = { choosing = false }, title = title) {
            LazyColumn {
                itemsIndexed(items, key = { _, it -> it.bytes }) { index, option ->
                    val pickable = option in options
                    JGroupItem(GroupPosition.of(index, items.size)) {
                        JRow(
                            title = standingMemoryLabel(option),
                            leading = { JRadio(current == option, null, enabled = pickable) },
                            chevron = false,
                            enabled = pickable,
                            onClick = if (pickable) ({ choosing = false; onPick(option) }) else null,
                        )
                    }
                }
            }
        }
    }
}
