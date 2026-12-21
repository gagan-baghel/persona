package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.heightIn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.api.ProviderSetup
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JModelSheet
import persona.core.designsystem.JRow
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic

internal data class RoleBindingCatalog(
    val providers: List<ModelProvider>,
    val models: ModelConfiguration,
    val providersApi: ProviderSetup?,
    val machine: String?,
)

private enum class RolePicker { Agent, Source, Model, Effort, Speed }

@Composable
internal fun RoleBindingFields(
    value: ModelProfileTierCandidate,
    catalog: RoleBindingCatalog,
    enabled: Boolean,
    onChange: (ModelProfileTierCandidate) -> Unit,
) {
    val providerId = value.providerId
    val available = remember(catalog.providers, providerId) { roleLauncherSources(catalog.providers, providerId) }
    val agentGroups = remember(available) { available.groupBy { it.agentId } }
    val provider = available.firstOrNull { it.id == providerId }
    val agent = provider?.agentId
    val sources = agent?.let(agentGroups::get).orEmpty()
    val providerName = provider?.displayName ?: value.runtime.orEmpty()
    var picker by remember(providerId) { mutableStateOf<RolePicker?>(null) }
    var refresh by remember(providerId) { mutableIntStateOf(0) }
    var models by remember(providerId) { mutableStateOf<ProviderModels?>(null) }
    var loading by remember(providerId) { mutableStateOf(false) }
    var error by remember(providerId) { mutableStateOf<UiText?>(null) }
    LaunchedEffect(catalog.models, catalog.providersApi, catalog.machine, providerId, refresh) {
        if (value.launcher.isBlank()) return@LaunchedEffect
        loading = true
        error = null
        try {
            when (val result = loadSavedOrLauncherModels(providerId, provider?.kind == "api", catalog.models,
                catalog.providersApi, catalog.machine, refresh > 0)) {
                is ProviderModelLoadResult.Ok -> models = result.list
                is ProviderModelLoadResult.Failed -> error = result.error
            }
        } finally {
            loading = false
        }
    }
    val res = LocalResources.current
    val sourceLabels = roleSourceLabels(res, sources)
    val agentTitle = stringResource(R.string.settings_roles_agent)
    val sourceTitle = stringResource(R.string.settings_roles_source)
    val listed = models?.models.orEmpty()
    val defaultLabel = stringResource(R.string.settings_src_model_provider_default)
    val inheritedModel = provider?.model.orEmpty()
    val binding = ModelVariantGroups.launcherBindingState(
        models = listed,
        model = value.model.orEmpty(),
        effort = value.effort.orEmpty(),
        followedModel = models?.localDefault?.model ?: inheritedModel,
        allowed = ModelProfileRules.EFFORT_LEVELS,
        effortRule = models?.effortRule,
    )
    val activeModel = binding.effectiveModel.ifBlank { value.model.orEmpty().ifBlank { models?.localDefault?.model ?: inheritedModel } }
    val efforts = if (binding.folded) binding.choices else profilePickerEffortLevels(providerId, catalog.providers, activeModel, listed, null, value.effort)
    val isOrchestrator = OrchestratorModelLogic.isOrchestratorModelId(activeModel) ||
        OrchestratorModelLogic.isOrchestratorModelRow(findAgentModel(activeModel, listed))
    val showEffort = !isOrchestrator && (efforts.isNotEmpty() || binding.value.isNotBlank())
    val effortLabel = binding.value.takeIf(String::isNotBlank)?.let { effortDisplayLabel(res, it) }
        ?: stringResource(R.string.settings_src_model_follow_default)
    val speedLabel = tierSpeedDisplayLabel(res, value.speed.orEmpty())
    val targeted = value.launcher.isNotBlank() || !value.runtime.isNullOrBlank() || !value.channel.isNullOrBlank()

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        JGroupItem(GroupPosition.of(0, 2)) {
            JRow(
                title = agentTitle,
                modifier = Modifier.heightIn(min = Tokens.MinTouch.android).testTag("collaboration-role-agent"),
                subtitle = (agent ?: value.runtime?.takeIf(String::isNotBlank))?.let(::bindingAgentName)
                    ?: stringResource(R.string.settings_roles_choose_agent),
                subtitleLines = Int.MAX_VALUE,
                enabled = enabled && agentGroups.isNotEmpty(),
                onClick = { picker = RolePicker.Agent },
            )
        }
        JGroupItem(GroupPosition.of(1, 2)) {
            JRow(
                title = sourceTitle,
                modifier = Modifier.heightIn(min = Tokens.MinTouch.android).testTag("collaboration-role-source"),
                subtitle = sourceLabels[providerId] ?: value.channel?.takeIf(String::isNotBlank)
                    ?: stringResource(R.string.settings_roles_choose_source),
                subtitleLines = Int.MAX_VALUE,
                enabled = enabled && sources.isNotEmpty(),
                onClick = { picker = RolePicker.Source },
            )
        }
        if (targeted) {
            val changeModel: (String) -> Unit = { model ->
                if (model.isBlank()) {
                    if (!value.model.isNullOrEmpty()) onChange(value.copy(model = "", effort = null, orchestrator = null))
                } else {
                    val patch = binding.pickModel(model)
                    val nextModel = patch.model ?: model
                    val nextEffort = patch.effort?.takeIf(String::isNotBlank)
                    if (nextModel != value.model.orEmpty() || nextEffort != value.effort) {
                        onChange(value.copy(model = nextModel, effort = nextEffort, orchestrator = null))
                    }
                }
            }
            ProfileModelField(
                value = value.model.orEmpty(),
                resolvedModelId = binding.model.ifBlank { value.model.orEmpty() },
                inheritedModel = inheritedModel,
                defaultLabel = defaultLabel,
                providerName = providerName,
                list = models,
                loading = loading,
                error = error,
                enabled = enabled,
                testTagPrefix = "collaboration-role-model",
                onPickSheet = { picker = RolePicker.Model },
                onChange = changeModel,
                onRetry = { refresh++ },
            )
            if (isOrchestrator) {
                val defaults = OrchestratorModelLogic.resolveRoleDefaults(activeModel, listed,
                    localDefault = models?.localDefault?.takeIf { value.model.isNullOrBlank() })
                OrchestratorPickerSection(
                    config = value.orchestrator,
                    models = listed,
                    defaultPlanner = defaults?.planner,
                    defaultExecutor = defaults?.executor,
                    enabled = enabled,
                    testTagPrefix = "collaboration-role-orchestration",
                    onChange = { onChange(value.copy(orchestrator = it)) },
                )
            }
            if (showEffort) {
                JGroupItem(GroupPosition.of(0, 2)) {
                    JRow(stringResource(R.string.settings_src_model_effort), value = effortLabel,
                        enabled = enabled, onClick = { picker = RolePicker.Effort })
                }
            }
            JGroupItem(if (showEffort) GroupPosition.of(1, 2) else GroupPosition.Single) {
                JRow(stringResource(R.string.settings_model_profiles_tier_speed), value = speedLabel,
                    enabled = enabled, onClick = { picker = RolePicker.Speed })
            }
            if (picker == RolePicker.Model) {
                JModelSheet(
                    note = stringResource(R.string.settings_src_model_sheet_note_default, providerName),
                    models = listed,
                    selected = value.model.orEmpty(),
                    defaultDetail = inheritedModel.takeIf(String::isNotBlank),
                    loading = loading,
                    error = error?.resolve(res),
                    onPick = changeModel,
                    onRefresh = { refresh++ },
                    onDismiss = { picker = null },
                    custom = true,
                    acceptsCustomId = { ModelPanel.typedModelId(it) != null },
                    suggestCustomId = { ModelPanel.suggestModelId(it, listed) },
                    foldVariants = true,
                )
            }
        }
    }
    when (picker) {
        RolePicker.Agent -> JActionSheet(agentGroups.map { (option, group) ->
            JAction(bindingAgentName(option), checked = option == agent) {
                if (option != agent) onChange(value.choosingSource(group.first()))
            }
        }, { picker = null }, title = agentTitle, multilineActions = true)
        RolePicker.Source -> JActionSheet(sources.map { option ->
            JAction(sourceLabels.getValue(option.id), checked = option.id == providerId) {
                if (option.id != providerId) onChange(value.choosingSource(option))
            }
        }, { picker = null }, title = sourceTitle, multilineActions = true)
        RolePicker.Effort -> JActionSheet(
            listOf(JAction(stringResource(R.string.settings_src_model_follow_default), checked = binding.value.isBlank()) {
                val patch = binding.pickEffort("")
                onChange(value.copy(model = patch.model ?: value.model, effort = patch.effort?.takeIf(String::isNotBlank)))
            }) + efforts.map { effort ->
                JAction(effortDisplayLabel(res, effort), checked = effort == binding.value) {
                    val patch = binding.pickEffort(effort)
                    onChange(value.copy(model = patch.model ?: value.model, effort = patch.effort?.takeIf(String::isNotBlank)))
                }
            }, { picker = null }, title = stringResource(R.string.settings_src_model_effort),
        )
        RolePicker.Speed -> JActionSheet(ModelProfileRules.TIER_SPEEDS.map { speed ->
            val current = value.speed.orEmpty().let { if (it == "standard") "" else it }
            JAction(tierSpeedDisplayLabel(res, speed), checked = speed == current) { onChange(value.copy(speed = speed)) }
        }, { picker = null }, title = stringResource(R.string.settings_model_profiles_tier_speed))
        RolePicker.Model, null -> Unit
    }
}
