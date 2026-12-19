package persona.feature.assistant.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.launch
import persona.core.contracts.api.AssistantConfig
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JBottomBar
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitch
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.stableAlpha
import persona.feature.assistant.R
import java.text.NumberFormat

/** Single entry row on Settings › Assistant; omitted when an older hub reports none of the 8 fields. */
internal fun LazyListScope.autoCompactEntrySection(
    config: AssistantConfig,
    onOpen: () -> Unit,
) {
    if (!config.hasAutoCompactSettings) return
    item("auto-compact-entry-header") {
        JSectionHeader(stringResource(R.string.assistant_auto_compact_title))
    }
    item("auto-compact-entry-row") {
        val subtitle = autoCompactEntrySubtitle(config)
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.assistant_auto_compact_title),
                subtitle = subtitle,
                leadingIcon = PersonaIcons.compactContext,
                titleLines = 2,
                subtitleLines = 2,
                modifier = Modifier.testTag("assistant-settings-auto-compact"),
                onClick = onOpen,
            )
        }
    }
}

@Composable
private fun autoCompactEntrySubtitle(config: AssistantConfig): String {
    val idleOn = config.idleAutoCompact
    val release = config.idleReleaseMinutes
    return when {
        idleOn == true && release != null -> stringResource(R.string.assistant_auto_compact_entry_on, release)
        idleOn == false && release != null -> stringResource(R.string.assistant_auto_compact_entry_off, release)
        else -> stringResource(R.string.assistant_auto_compact_entry_summary)
    }
}

/**
 * Dedicated sub-page for assistant auto-compaction and idle release settings, matching Web `AutoCompactSettings`.
 */
@Composable
internal fun AutoCompactPart(
    config: AssistantConfig?,
    owner: String,
    onBack: () -> Unit,
    onSave: suspend (AutoCompactPatch) -> AutoCompactSaveOutcome,
) {
    var draft by remember(owner) { mutableStateOf(AutoCompactDraft()) }
    var feedback by remember(owner) { mutableStateOf<AutoCompactFeedback>(AutoCompactFeedback.Idle) }
    var mainUnsupported by remember(owner) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val saving = feedback is AutoCompactFeedback.Saving

    val form = evaluateAutoCompactForm(
        config = config,
        owner = owner,
        draft = draft,
        mainUnsupported = mainUnsupported,
        saving = saving,
    )

    fun editToggle(field: AutoCompactToggleField, value: Boolean) {
        if (saving) return
        draft = draft.withToggle(field, value)
        feedback = AutoCompactFeedback.Idle
    }

    fun editNumber(field: AutoCompactNumberField, value: String) {
        if (saving) return
        draft = draft.withNumber(field, value)
        feedback = AutoCompactFeedback.Idle
    }

    fun cancelDraft() {
        if (saving) return
        draft = AutoCompactDraft()
        feedback = AutoCompactFeedback.Idle
    }

    fun submit() {
        if (!form.canSave || saving) return
        val patch = form.patch
        feedback = AutoCompactFeedback.Saving
        scope.launch {
            when (val outcome = onSave(patch)) {
                is AutoCompactSaveOutcome.Saved -> {
                    draft = AutoCompactDraft()
                    feedback = AutoCompactFeedback.Saved
                }
                is AutoCompactSaveOutcome.Unconfirmed -> {
                    if (outcome.mainUnsupported) mainUnsupported = true
                    feedback = AutoCompactFeedback.Unconfirmed
                }
                AutoCompactSaveOutcome.WrongAssistant -> {
                    feedback = AutoCompactFeedback.WrongAssistant
                }
                is AutoCompactSaveOutcome.Failed -> {
                    feedback = AutoCompactFeedback.SaveError(outcome.message)
                }
            }
        }
    }

    JListPage(
        title = stringResource(R.string.assistant_auto_compact_title),
        modifier = Modifier.imePadding(),
        onBack = onBack,
        bottomBar = {
            AutoCompactActionBar(
                form = form,
                feedback = feedback,
                saving = saving,
                onCancel = ::cancelDraft,
                onSave = ::submit,
            )
        },
    ) {
        if (form.legacy) {
            item("auto-compact-legacy") {
                JNotice(
                    text = stringResource(R.string.assistant_auto_compact_legacy),
                    status = Status.NeedsYou,
                    modifier = Modifier.testTag("auto-compact-legacy-notice"),
                )
            }
        }

        item("auto-compact-main-header") {
            JSectionHeader(stringResource(R.string.assistant_auto_compact_main_title))
        }
        item("auto-compact-main-card") {
            JCard(Modifier.testTag("auto-compact-main-card")) {
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.MainCompactWindow,
                    label = stringResource(R.string.assistant_auto_compact_main_window),
                    value = form.displayedText(AutoCompactNumberField.MainCompactWindow),
                    invalid = form.isInvalid(AutoCompactNumberField.MainCompactWindow),
                    enabled = form.canEditNumber(AutoCompactNumberField.MainCompactWindow) && !saving,
                    tag = "auto-compact-main-window",
                    onChange = { editNumber(AutoCompactNumberField.MainCompactWindow, it) },
                )
            }
            Caption(stringResource(R.string.assistant_auto_compact_main_hint))
        }

        item("auto-compact-idle-header") {
            JSectionHeader(stringResource(R.string.assistant_auto_compact_idle_title))
        }
        item("auto-compact-idle-card") {
            JCard(Modifier.testTag("auto-compact-idle-card")) {
                AutoCompactToggleRow(
                    title = stringResource(R.string.assistant_auto_compact_idle_enabled),
                    checked = form.toggleOn(AutoCompactToggleField.IdleAutoCompact),
                    enabled = form.canEditToggle(AutoCompactToggleField.IdleAutoCompact) && !saving,
                    tag = "auto-compact-idle-switch",
                    onToggle = { editToggle(AutoCompactToggleField.IdleAutoCompact, it) },
                )
                Spacer(Modifier.height(Tokens.Space.s))
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.IdleAutoCompactMinutes,
                    label = stringResource(R.string.assistant_auto_compact_idle_minutes),
                    value = form.displayedText(AutoCompactNumberField.IdleAutoCompactMinutes),
                    invalid = form.isInvalid(AutoCompactNumberField.IdleAutoCompactMinutes),
                    enabled = form.canEditNumber(AutoCompactNumberField.IdleAutoCompactMinutes) && !saving,
                    tag = "auto-compact-idle-minutes",
                    onChange = { editNumber(AutoCompactNumberField.IdleAutoCompactMinutes, it) },
                )
                Spacer(Modifier.height(Tokens.Space.s))
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.IdleAutoCompactTokens,
                    label = stringResource(R.string.assistant_auto_compact_context_tokens),
                    value = form.displayedText(AutoCompactNumberField.IdleAutoCompactTokens),
                    invalid = form.isInvalid(AutoCompactNumberField.IdleAutoCompactTokens),
                    enabled = form.canEditNumber(AutoCompactNumberField.IdleAutoCompactTokens) && !saving,
                    tag = "auto-compact-idle-tokens",
                    onChange = { editNumber(AutoCompactNumberField.IdleAutoCompactTokens, it) },
                )
            }
            Caption(stringResource(R.string.assistant_auto_compact_idle_hint))
        }

        item("auto-compact-agy-header") {
            JSectionHeader(stringResource(R.string.assistant_auto_compact_agy_title))
        }
        item("auto-compact-agy-card") {
            JCard(Modifier.testTag("auto-compact-agy-card")) {
                AutoCompactToggleRow(
                    title = stringResource(R.string.assistant_auto_compact_agy_enabled),
                    checked = form.toggleOn(AutoCompactToggleField.AgyIdleAutoCompact),
                    enabled = form.canEditToggle(AutoCompactToggleField.AgyIdleAutoCompact) && !saving,
                    tag = "auto-compact-agy-switch",
                    onToggle = { editToggle(AutoCompactToggleField.AgyIdleAutoCompact, it) },
                )
                Spacer(Modifier.height(Tokens.Space.s))
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.AgyIdleAutoCompactMinutes,
                    label = stringResource(R.string.assistant_auto_compact_idle_minutes),
                    value = form.displayedText(AutoCompactNumberField.AgyIdleAutoCompactMinutes),
                    invalid = form.isInvalid(AutoCompactNumberField.AgyIdleAutoCompactMinutes),
                    enabled = form.canEditNumber(AutoCompactNumberField.AgyIdleAutoCompactMinutes) && !saving,
                    tag = "auto-compact-agy-minutes",
                    onChange = { editNumber(AutoCompactNumberField.AgyIdleAutoCompactMinutes, it) },
                )
                Spacer(Modifier.height(Tokens.Space.s))
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.AgyIdleAutoCompactTokens,
                    label = stringResource(R.string.assistant_auto_compact_context_tokens),
                    value = form.displayedText(AutoCompactNumberField.AgyIdleAutoCompactTokens),
                    invalid = form.isInvalid(AutoCompactNumberField.AgyIdleAutoCompactTokens),
                    enabled = form.canEditNumber(AutoCompactNumberField.AgyIdleAutoCompactTokens) && !saving,
                    tag = "auto-compact-agy-tokens",
                    onChange = { editNumber(AutoCompactNumberField.AgyIdleAutoCompactTokens, it) },
                )
            }
            Caption(stringResource(R.string.assistant_auto_compact_agy_hint))
        }

        item("auto-compact-release-header") {
            JSectionHeader(stringResource(R.string.assistant_auto_compact_release_title))
        }
        item("auto-compact-release-card") {
            JCard(Modifier.testTag("auto-compact-release-card")) {
                AutoCompactNumberInput(
                    field = AutoCompactNumberField.IdleReleaseMinutes,
                    label = stringResource(R.string.assistant_auto_compact_release_minutes),
                    value = form.displayedText(AutoCompactNumberField.IdleReleaseMinutes),
                    invalid = form.isInvalid(AutoCompactNumberField.IdleReleaseMinutes),
                    enabled = form.canEditNumber(AutoCompactNumberField.IdleReleaseMinutes) && !saving,
                    tag = "auto-compact-release-minutes",
                    onChange = { editNumber(AutoCompactNumberField.IdleReleaseMinutes, it) },
                )
            }
            Caption(stringResource(R.string.assistant_auto_compact_release_hint))
        }
    }
}

@Composable
private fun AutoCompactToggleRow(
    title: String,
    checked: Boolean,
    enabled: Boolean,
    tag: String,
    onToggle: (Boolean) -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .testTag(tag)
            .toggleable(value = checked, enabled = enabled, role = Role.Switch, onValueChange = onToggle)
            .stableAlpha(if (enabled) 1f else 0.45f)
            .padding(vertical = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = title,
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.body,
            color = PersonaTheme.palette.ink,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        Spacer(Modifier.width(Tokens.Space.m))
        JSwitch(checked = checked, onCheckedChange = null, enabled = enabled)
    }
}

@Composable
private fun AutoCompactNumberInput(
    field: AutoCompactNumberField,
    label: String,
    value: String,
    invalid: Boolean,
    enabled: Boolean,
    tag: String,
    onChange: (String) -> Unit,
) {
    val locale = currentLocale
    val formatter = remember(locale) { NumberFormat.getIntegerInstance(locale) }
    val minText = remember(formatter, field.min) { formatter.format(field.min) }
    val maxText = remember(formatter, field.max) { formatter.format(field.max) }
    val rangeText = when (field.rangeKind) {
        AutoCompactRangeKind.Main -> stringResource(R.string.assistant_auto_compact_range_main, minText, maxText)
        AutoCompactRangeKind.Minutes -> stringResource(R.string.assistant_auto_compact_range_minutes, minText, maxText)
        AutoCompactRangeKind.Tokens -> stringResource(R.string.assistant_auto_compact_range_tokens, minText, maxText)
    }
    val supporting = if (invalid) {
        stringResource(R.string.assistant_auto_compact_number_invalid, rangeText)
    } else {
        rangeText
    }
    JTextField(
        value = value,
        onValueChange = onChange,
        modifier = Modifier.fillMaxWidth().testTag(tag),
        label = label,
        supportingText = supporting,
        isError = invalid,
        singleLine = true,
        enabled = enabled,
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
        autofill = false,
    )
}

@Composable
private fun AutoCompactActionBar(
    form: AutoCompactFormState,
    feedback: AutoCompactFeedback,
    saving: Boolean,
    onCancel: () -> Unit,
    onSave: () -> Unit,
) {
    val errorText = when (feedback) {
        AutoCompactFeedback.Unconfirmed -> stringResource(R.string.assistant_auto_compact_unconfirmed)
        AutoCompactFeedback.WrongAssistant -> stringResource(R.string.assistant_auto_compact_wrong_assistant)
        is AutoCompactFeedback.SaveError -> stringResource(R.string.assistant_auto_compact_save_error, feedback.detail)
        else -> null
    }
    val statusText = when (feedback) {
        AutoCompactFeedback.Saving -> stringResource(R.string.assistant_auto_compact_saving)
        AutoCompactFeedback.Saved -> stringResource(R.string.assistant_auto_compact_saved)
        else -> null
    }

    JBottomBar {
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (errorText != null) {
                Text(
                    text = errorText,
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.danger.text,
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = Tokens.Space.xs)
                        .testTag("auto-compact-error-notice"),
                )
            }
            if (statusText != null || form.hasPendingChanges) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.xs),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = statusText.orEmpty(),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                        modifier = Modifier.testTag("auto-compact-status"),
                    )
                    if (form.hasPendingChanges) {
                        JButton(
                            text = stringResource(R.string.assistant_settings_cancel),
                            onClick = onCancel,
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            enabled = !saving,
                            modifier = Modifier.testTag("auto-compact-cancel"),
                        )
                    }
                }
            }
            JButton(
                text = stringResource(R.string.assistant_auto_compact_save),
                onClick = onSave,
                modifier = Modifier.fillMaxWidth().testTag("auto-compact-save"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = form.canSave,
                loading = saving,
                loadingText = stringResource(R.string.assistant_auto_compact_saving),
            )
        }
    }
}
