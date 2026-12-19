package persona.feature.settings

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import persona.core.contracts.api.ExternalPolicyBaseline
import persona.core.contracts.api.ExternalPreFilter
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.externalsources.ExternalPolicyDraft
import persona.core.domain.externalsources.ExternalPolicyFilterMode
import persona.core.domain.externalsources.ExternalSourcesDraft

@Composable
private fun PolicyChoiceGroup(
    label: String,
    value: String,
    options: List<String>,
    inherited: String?,
    originText: String?,
    disabled: Boolean,
    onChange: (String) -> Unit,
) {
    val res = LocalResources.current
    val hint = when {
        value.isEmpty() && !inherited.isNullOrBlank() && !originText.isNullOrBlank() ->
            "${ExternalSourcesText.policyOptionLabel(res, inherited)} · $originText"
        value.isEmpty() && !inherited.isNullOrBlank() ->
            ExternalSourcesText.policyOptionLabel(res, inherited)
        else -> originText
    }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(text = label, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JChip(
                text = stringResource(R.string.settings_ext_src_inherit),
                selected = value.isEmpty(),
                onClick = if (disabled) null else ({ onChange("") }),
            )
            options.forEach { option ->
                JChip(
                    text = ExternalSourcesText.policyOptionLabel(res, option),
                    selected = value == option,
                    onClick = if (disabled) null else ({ onChange(option) }),
                )
            }
        }
        hint?.takeIf { it.isNotBlank() }?.let {
            Text(text = it, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
        }
    }
}

@Composable
private fun InheritedFilterSummary(filter: ExternalPreFilter?) {
    if (filter == null) return
    val res = LocalResources.current
    val activeFields = ExternalSourcesDraft.FILTER_FIELDS.filter { filter.termsFor(it).isNotEmpty() }
    if (activeFields.isEmpty()) {
        Text(
            text = stringResource(R.string.settings_ext_src_no_filter),
            style = PersonaTheme.type.micro,
            color = PersonaTheme.palette.ink3,
        )
        return
    }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        activeFields.forEach { field ->
            val summary = "${ExternalSourcesText.filterFieldLabel(res, field)}: ${filter.termsFor(field).joinToString(" · ")}"
            Text(text = summary, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
        }
    }
}

@Composable
internal fun PolicyFields(
    value: ExternalPolicyDraft,
    onChange: (ExternalPolicyDraft) -> Unit,
    baseline: ExternalPolicyBaseline?,
    overrideSource: String,
    disabled: Boolean = false,
) {
    val res = LocalResources.current
    var showAdvanced by remember { mutableStateOf(false) }

    fun originText(field: String, overridden: Boolean): String? {
        val source = if (overridden) overrideSource else baseline?.provenance?.originFor(field)?.source
        return source?.takeIf { it.isNotBlank() }?.let { ExternalSourcesText.policyOriginLabel(res, it) }
    }

    val useInterval = ExternalSourcesDraft.allowsInterval(value.mode)
    val intervalOrigin = originText("digest_interval_minutes", value.interval.isNotEmpty())
    val intervalSupporting = if (useInterval) {
        intervalOrigin ?: stringResource(R.string.settings_ext_src_interval_hint)
    } else {
        stringResource(R.string.settings_ext_src_interval_hint)
    }
    val hasInheritedFilter = value.filter == ExternalPolicyFilterMode.Inherit &&
        baseline?.policy?.preFilter?.hasTerms() == true

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        JSectionHeader(stringResource(R.string.settings_ext_src_policy))
        PolicyChoiceGroup(
            label = stringResource(R.string.settings_ext_src_mode),
            value = value.mode,
            options = ExternalSourcesDraft.FORWARD_MODES,
            inherited = baseline?.policy?.mode,
            originText = originText("mode", value.mode.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(mode = it)) },
        )
        JTextField(
            value = if (useInterval) value.interval else "",
            onValueChange = { onChange(value.copy(interval = it)) },
            modifier = Modifier.fillMaxWidth().testTag("ext-src-interval-input"),
            label = stringResource(R.string.settings_ext_src_interval),
            placeholder = baseline?.policy?.digestIntervalMinutes?.toString()
                ?: stringResource(R.string.settings_ext_src_inherit),
            supportingText = intervalSupporting,
            singleLine = true,
            enabled = !disabled && useInterval,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
        )
        PolicyChoiceGroup(
            label = stringResource(R.string.settings_ext_src_role),
            value = value.role,
            options = ExternalSourcesDraft.ACTION_ROLES,
            inherited = baseline?.policy?.actionRole,
            originText = originText("action_role", value.role.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(role = it)) },
        )
        PolicyChoiceGroup(
            label = stringResource(R.string.settings_ext_src_new_item),
            value = value.newItem,
            options = ExternalSourcesDraft.NEW_ITEM_POLICIES,
            inherited = baseline?.policy?.newItemPolicy,
            originText = originText("new_item_policy", value.newItem.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(newItem = it)) },
        )
        PolicyFiltersSection(
            value = value,
            baseline = baseline,
            filterOrigin = originText("pre_filter", value.filter == ExternalPolicyFilterMode.Replace),
            configured = value.filter == ExternalPolicyFilterMode.Replace || hasInheritedFilter,
            expanded = showAdvanced,
            disabled = disabled,
            onToggle = { showAdvanced = !showAdvanced },
            onChange = onChange,
        )
    }
}

@Composable
private fun PolicyFiltersSection(
    value: ExternalPolicyDraft,
    baseline: ExternalPolicyBaseline?,
    filterOrigin: String?,
    configured: Boolean,
    expanded: Boolean,
    disabled: Boolean,
    onToggle: () -> Unit,
    onChange: (ExternalPolicyDraft) -> Unit,
) {
    val res = LocalResources.current
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.settings_ext_src_advanced_filters),
                trailing = if (configured) {
                    { JTag(stringResource(R.string.settings_ext_src_advanced_configured)) }
                } else null,
                leadingIcon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                chevron = false,
                enabled = !disabled,
                onClick = onToggle,
            )
        }
        if (expanded) {
            Text(
                text = stringResource(R.string.settings_ext_src_filter),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
            )
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JChip(
                    text = stringResource(R.string.settings_ext_src_inherit),
                    selected = value.filter == ExternalPolicyFilterMode.Inherit,
                    onClick = if (disabled) null else ({ onChange(value.copy(filter = ExternalPolicyFilterMode.Inherit)) }),
                )
                JChip(
                    text = stringResource(R.string.settings_ext_src_filter_custom),
                    selected = value.filter == ExternalPolicyFilterMode.Replace,
                    onClick = if (disabled) null else ({ onChange(value.copy(filter = ExternalPolicyFilterMode.Replace)) }),
                )
            }
            filterOrigin?.takeIf { it.isNotBlank() }?.let {
                Text(text = it, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
            }
            if (value.filter == ExternalPolicyFilterMode.Inherit) {
                InheritedFilterSummary(baseline?.policy?.preFilter)
            } else {
                Text(
                    text = stringResource(R.string.settings_ext_src_filter_hint),
                    style = PersonaTheme.type.micro,
                    color = PersonaTheme.palette.ink3,
                )
                ExternalSourcesDraft.FILTER_FIELDS.forEach { field ->
                    JTextField(
                        value = value.fieldValue(field),
                        onValueChange = { onChange(value.withField(field, it)) },
                        modifier = Modifier.fillMaxWidth().testTag("ext-src-filter-$field"),
                        label = ExternalSourcesText.filterFieldLabel(res, field),
                        singleLine = false,
                        minLines = 2,
                        maxLines = 4,
                        enabled = !disabled,
                    )
                }
            }
        }
    }
}
