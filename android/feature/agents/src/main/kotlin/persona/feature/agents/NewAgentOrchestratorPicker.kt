package persona.feature.agents

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.OrchestratorConfig
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.rowPadding
import persona.core.domain.models.OrchestratorModelLogic
import persona.core.domain.models.OrchestratorRoleFamily
import persona.core.domain.models.OrchestratorRoleProblem

@Composable
internal fun NewAgentOrchestratorPicker(
    config: OrchestratorConfig?,
    models: List<AgentModel>,
    modifier: Modifier = Modifier,
    defaultPlanner: String? = null,
    defaultExecutor: String? = null,
    enabled: Boolean = true,
    focusInvalidRequest: Int = 0,
    onChange: (OrchestratorConfig?) -> Unit,
) {
    val families = remember(models) { OrchestratorModelLogic.roleFamilies(models) }
    val plannerHasProblem = remember(config?.planner, models) {
        OrchestratorModelLogic.validateRole(config?.planner.orEmpty(), models).problem != null
    }
    val executorHasProblem = remember(config?.executor, models) {
        OrchestratorModelLogic.validateRole(config?.executor.orEmpty(), models).problem != null
    }
    val updateRole: (planner: Boolean, value: String) -> Unit = { isPlanner, raw ->
        val next = if (isPlanner) {
            OrchestratorConfig(planner = raw.ifBlank { null }, executor = config?.executor)
        } else {
            OrchestratorConfig(planner = config?.planner, executor = raw.ifBlank { null })
        }
        onChange(OrchestratorModelLogic.normalize(next))
    }

    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JSectionHeader(stringResource(R.string.agents_orch_section))
        NewAgentOrchestratorRoleField(
            roleKey = "planner",
            title = stringResource(R.string.agents_orch_planner),
            value = config?.planner.orEmpty(),
            defaultRoleId = defaultPlanner,
            families = families,
            models = models,
            enabled = enabled,
            focusInvalidRequest = if (plannerHasProblem) focusInvalidRequest else 0,
            onChange = { next ->
                val raw = next.trim()
                if (raw.isEmpty()) {
                    onChange(OrchestratorModelLogic.normalize(OrchestratorConfig(executor = config?.executor)))
                } else {
                    onChange(OrchestratorConfig(planner = next, executor = config?.executor))
                }
            },
            onPickId = { id -> updateRole(true, id) },
        )
        NewAgentOrchestratorRoleField(
            roleKey = "executor",
            title = stringResource(R.string.agents_orch_executor),
            value = config?.executor.orEmpty(),
            defaultRoleId = defaultExecutor,
            families = families,
            models = models,
            enabled = enabled,
            focusInvalidRequest = if (!plannerHasProblem && executorHasProblem) focusInvalidRequest else 0,
            onChange = { next ->
                val raw = next.trim()
                if (raw.isEmpty()) {
                    onChange(OrchestratorModelLogic.normalize(OrchestratorConfig(planner = config?.planner)))
                } else {
                    onChange(OrchestratorConfig(planner = config?.planner, executor = next))
                }
            },
            onPickId = { id -> updateRole(false, id) },
        )
        androidx.compose.material3.Text(
            text = stringResource(R.string.agents_orch_hint),
            modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.xs),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
    }
}

@Composable
private fun NewAgentOrchestratorRoleField(
    roleKey: String,
    title: String,
    value: String,
    defaultRoleId: String?,
    families: List<OrchestratorRoleFamily>,
    models: List<AgentModel>,
    enabled: Boolean,
    focusInvalidRequest: Int = 0,
    onChange: (String) -> Unit,
    onPickId: (String) -> Unit,
) {
    val res = agentResources()
    var pickingModel by remember { mutableStateOf(false) }
    var pickingDepth by remember { mutableStateOf(false) }
    var customOpen by remember(roleKey) { mutableStateOf(false) }
    val customFocus = remember(roleKey) { FocusRequester() }
    var handledFocus by remember(roleKey) { mutableIntStateOf(0) }

    val trimmed = value.trim()
    val (selectedFamily, selectedVariantId) = remember(families, trimmed) {
        OrchestratorModelLogic.selectedFamily(families, trimmed)
    }
    val validation = remember(trimmed, models) { OrchestratorModelLogic.validateRole(trimmed, models) }
    val defaultSummary = remember(defaultRoleId, models) {
        defaultRoleId?.takeIf(String::isNotBlank)?.let { OrchestratorModelLogic.roleDisplayName(it, models) }
    }
    val followLabel = if (!defaultSummary.isNullOrEmpty()) {
        stringResource(R.string.agents_orch_follow_resolved, defaultSummary)
    } else {
        stringResource(R.string.agents_orch_follow_default)
    }
    val valueLabel = when {
        trimmed.isEmpty() -> followLabel
        selectedFamily != null -> selectedFamily.name
        else -> trimmed
    }
    val depthFamily = selectedFamily?.takeIf { it.variants.size > 1 }
    val showCustomField = customOpen || validation.problem != null || (trimmed.isNotEmpty() && selectedFamily == null)
    LaunchedEffect(focusInvalidRequest, showCustomField) {
        if (focusInvalidRequest == 0 || focusInvalidRequest == handledFocus || !showCustomField) return@LaunchedEffect
        handledFocus = focusInvalidRequest
        withFrameNanos { }
        val _ = runCatching { customFocus.requestFocus() }
    }
    val rowCount = if (depthFamily != null) 2 else 1

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        JGroupItem(GroupPosition.of(0, rowCount)) {
            JRow(
                title = title,
                value = valueLabel,
                modifier = Modifier.testTag("newAgent.orch.$roleKey"),
                enabled = enabled,
                onClick = { pickingModel = true },
            )
        }
        if (depthFamily != null) {
            val activeVariant = depthFamily.variants.firstOrNull { it.id == selectedVariantId }
                ?: depthFamily.variants.first()
            val depthRaw = activeVariant.effort ?: activeVariant.label
            val depthLabel = activeVariant.effort?.let { agentEffortLabel(res, it) } ?: depthRaw
            JGroupItem(GroupPosition.of(1, rowCount)) {
                JRow(
                    title = stringResource(R.string.agents_orch_role_effort),
                    value = depthLabel,
                    modifier = Modifier.testTag("newAgent.orch.$roleKey.effort"),
                    enabled = enabled,
                    onClick = { pickingDepth = true },
                )
            }
        }
        if (showCustomField) {
            JTextField(
                value = value,
                onValueChange = { onChange(it) },
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = Tokens.Space.xs)
                    .focusRequester(customFocus)
                    .testTag("newAgent.orch.$roleKey.custom"),
                label = title,
                placeholder = stringResource(R.string.agents_orch_custom_placeholder),
                singleLine = true,
                enabled = enabled,
                isError = validation.problem != null,
            )
        }
        when (validation.problem) {
            OrchestratorRoleProblem.Recursive -> JInlineStatus(
                stringResource(R.string.agents_orch_err_recursive),
                Modifier.testTag("newAgent.orch.$roleKey.error"),
                tone = InlineTone.Failed,
            )
            OrchestratorRoleProblem.Invalid -> JInlineStatus(
                stringResource(R.string.agents_orch_err_model_id),
                Modifier.testTag("newAgent.orch.$roleKey.error"),
                tone = InlineTone.Failed,
            )
            null -> Unit
        }
    }

    if (pickingModel) {
        val actions = buildList {
            add(
                JAction(
                    label = followLabel,
                    checked = trimmed.isEmpty() && !customOpen,
                    onClick = {
                        customOpen = false
                        onPickId("")
                    },
                ),
            )
            for (family in families) {
                val targetId = if (selectedFamily?.baseId == family.baseId && !selectedVariantId.isNullOrEmpty()) {
                    selectedVariantId
                } else {
                    OrchestratorModelLogic.defaultVariantId(family)
                }
                add(
                    JAction(
                        label = family.name,
                        checked = selectedFamily?.baseId == family.baseId && !customOpen,
                        onClick = {
                            customOpen = false
                            onPickId(targetId)
                        },
                    ),
                )
            }
            add(
                JAction(
                    label = stringResource(R.string.agents_orch_custom_action),
                    checked = showCustomField,
                    separatorBefore = true,
                    onClick = { customOpen = true },
                ),
            )
        }
        JActionSheet(actions, onDismiss = { pickingModel = false }, title = title)
    }

    if (pickingDepth && selectedFamily != null) {
        val actions = selectedFamily.variants.map { variant ->
            val depthLabel = variant.effort?.let { agentEffortLabel(res, it) } ?: variant.label
            JAction(
                label = depthLabel,
                checked = variant.id == selectedVariantId,
                onClick = { onPickId(variant.id) },
            )
        }
        JActionSheet(
            actions,
            onDismiss = { pickingDepth = false },
            title = stringResource(R.string.agents_orch_role_effort),
        )
    }
}

private fun agentEffortLabel(res: Resources, effort: String): String =
    effortLevels.firstOrNull { it.first == effort }?.second?.let(res::getString) ?: effort
