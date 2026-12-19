package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.LocalCLIDefault
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.api.ResolvedBinding
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic

internal sealed interface OriginJumpTarget {
    data class Purpose(val id: String) : OriginJumpTarget
    data class Agent(val tab: String) : OriginJumpTarget
    data object Providers : OriginJumpTarget
}

internal fun parseOriginJumpTarget(raw: String?): OriginJumpTarget? {
    val target = raw?.trim().orEmpty()
    if (target.isEmpty()) return null
    if (target == "providers") return OriginJumpTarget.Providers
    if (target.startsWith("purpose:") && target.length > "purpose:".length) {
        return OriginJumpTarget.Purpose(target.removePrefix("purpose:"))
    }
    if (target.startsWith("agent:") && target.length > "agent:".length) {
        return OriginJumpTarget.Agent(target.removePrefix("agent:"))
    }
    return null
}

internal fun resolvedModelDisplay(model: String?, modelName: String?): String? {
    val id = model?.trim().orEmpty()
    val name = modelName?.trim().orEmpty()
    return when {
        name.isNotEmpty() && id.isNotEmpty() && name != id -> "$name ($id)"
        name.isNotEmpty() -> name
        id.isNotEmpty() -> id
        else -> null
    }
}

internal fun resolvedModelDisplay(resolved: ResolvedBinding?): String? =
    resolved?.let { resolvedModelDisplay(it.model, it.modelName) }

internal fun localCliModelDisplay(localDefault: LocalCLIDefault?): String? =
    localDefault?.let { resolvedModelDisplay(it.model, it.modelName) }

internal fun resolvedEffortDisplay(res: Resources, effort: String?): String? =
    effort?.trim()?.takeIf(String::isNotEmpty)?.let { effortDisplayLabel(res, it) }

internal fun findAgentModel(modelId: String?, models: List<AgentModel>): AgentModel? {
    val query = modelId?.trim().orEmpty()
    if (query.isEmpty()) return models.firstOrNull { it.isDefault }
    return models.firstOrNull { candidate ->
        ModelPanel.isCurrentModel(candidate.id, candidate.resolved, query, candidate.aliases)
    } ?: ModelVariantGroups.exactModelMatch(ModelVariantGroups.foldLauncherModels(models), query)?.let { folded ->
        models.firstOrNull { it.id == folded.id } ?: folded
    }
}

internal fun filteredEffortLevels(
    modelId: String?,
    models: List<AgentModel>,
    resolvedEfforts: List<String>? = null,
    fallback: List<String> = ModelProfileRules.EFFORT_LEVELS,
    currentEffort: String? = null,
    effortRule: String? = null,
): List<String> {
    val matched = findAgentModel(modelId, models)
    val matchedEffortOptions = matched?.effortOptions
    val base = when {
        effortRule == "none" -> emptyList()
        matchedEffortOptions != null -> matchedEffortOptions.map { it.id }
        matched != null && matched.efforts.isNotEmpty() -> matched.efforts
        effortRule == "listed" -> emptyList()
        !resolvedEfforts.isNullOrEmpty() -> resolvedEfforts
        else -> fallback
    }
    val cur = currentEffort?.trim().orEmpty()
    return if (cur.isNotEmpty() && cur !in base) base + cur else base
}

internal fun resolvedDefaultEffort(
    modelId: String?,
    models: List<AgentModel>,
    resolved: ResolvedBinding? = null,
    localDefault: LocalCLIDefault? = null,
): String? {
    resolved?.effort?.trim()?.takeIf(String::isNotEmpty)?.let { return it }
    val matched = findAgentModel(modelId, models)
    matched?.defaultEffort?.trim()?.takeIf(String::isNotEmpty)?.let { return it }
    localDefault?.effort?.trim()?.takeIf(String::isNotEmpty)?.let { return it }
    return null
}

/**
 * Resolves the default effort shown for an empty/inherited selection on [purpose] with live [draft] values,
 * never echoing [purpose]'s own saved effort override back as the default when an override is currently saved.
 */
internal fun purposeDefaultEffort(
    purpose: ModelPurpose,
    draftProvider: String,
    draftModel: String,
    modelList: ProviderModels?,
): String? {
    val inheritedUnchanged = purpose.override.effort.isNullOrBlank() &&
        draftProvider.trim() == purpose.override.provider.orEmpty() &&
        draftModel.trim() == purpose.override.model.orEmpty()
    val effectiveForDefault = if (inheritedUnchanged) purpose.effectiveResolved else null
    val effectiveModel = draftModel.trim().ifEmpty {
        if (draftProvider.trim().isEmpty() || draftProvider.trim() == purpose.effective.provider.orEmpty()) {
            purpose.effectiveResolved?.model ?: purpose.effective.model.orEmpty()
        } else {
            ""
        }
    }
    return resolvedDefaultEffort(
        modelId = effectiveModel,
        models = modelList?.models.orEmpty(),
        resolved = effectiveForDefault,
        localDefault = modelList?.localDefault,
    )
}

internal fun followDefaultEffortLabel(
    res: Resources,
    resolvedDefault: String?,
    baseResId: Int = R.string.settings_src_model_follow_default,
    formattedResId: Int = R.string.settings_src_model_follow_default_value,
): String {
    val formatted = resolvedEffortDisplay(res, resolvedDefault) ?: return res.getString(baseResId)
    return res.getString(formattedResId, formatted)
}

internal fun isAgyProvider(provider: ModelProvider?): Boolean =
    provider != null && (provider.agent == "agy" || provider.id == "launcher.agy")

internal fun isAgyProviderId(providerId: String?, providers: List<ModelProvider>): Boolean {
    val clean = providerId?.trim().orEmpty()
    if (clean.isEmpty()) return false
    val found = providers.firstOrNull { it.id == clean }
    if (found != null) return isAgyProvider(found)
    return clean == "launcher.agy" || clean.startsWith("launcher.agy")
}

internal fun isOrchestratorModelForProvider(
    modelId: String?,
    providerId: String?,
    providers: List<ModelProvider>,
): Boolean {
    if (!OrchestratorModelLogic.isOrchestratorModelId(modelId)) return false
    val cleanProvider = providerId?.trim().orEmpty()
    return cleanProvider.isEmpty() || isAgyProviderId(cleanProvider, providers)
}

internal fun hasChildOverride(purpose: ModelPurpose): Boolean {
    purpose.inheritance?.let { inh ->
        return inh.kind == ModelInheritanceKind.Child && inh.overriddenFields.isNotEmpty()
    }
    if (purpose.parent.isNullOrBlank()) return false
    if (purpose.fields != null && purpose.fields.orEmpty().isEmpty()) return false
    val o = purpose.override
    return listOf(o.provider, o.model, o.effort).any { !it.isNullOrBlank() } ||
        o.orchestrator?.isEmpty == false
}

internal fun pinnedChildOverrides(purposes: List<ModelPurpose>): List<ModelPurpose> =
    purposes.filter(::hasChildOverride)

/**
 * Overridden child purposes that are NOT written by [targetPurposes] (so they remain unchanged on profile switch).
 * An explicit empty `{}` entry in [targetPurposes] still resets that slot, so `containsKey` excludes it.
 */
internal fun unchangedPinnedOverrides(
    purposes: List<ModelPurpose>,
    targetPurposes: Map<String, ModelBinding>,
): List<ModelPurpose> = pinnedChildOverrides(purposes).filterNot { it.id in targetPurposes }

internal fun followTargetLabel(
    res: Resources,
    purpose: ModelPurpose,
    purposes: List<ModelPurpose>,
    activeProfileName: String?,
): String {
    val parentId = purpose.parent?.takeIf(String::isNotBlank)
        ?: return res.getString(R.string.settings_src_model_follow_scheme)
    val parentName = when (parentId) {
        "assistant" -> res.getString(R.string.settings_src_model_overview_assistant_default)
        "agent.new" -> res.getString(R.string.settings_src_model_overview_new_agent)
        else -> purposes.firstOrNull { it.id == parentId }?.displayName ?: parentId
    }
    val scheme = activeProfileName?.trim()?.takeIf(String::isNotEmpty)
    return if (scheme != null) {
        res.getString(R.string.settings_src_model_follow_target_scheme, parentName, scheme)
    } else {
        res.getString(R.string.settings_src_model_follow_target, parentName)
    }
}

internal enum class EffectiveOverviewSlot {
    MainChat,
    Scheduled,
    NewAgent,
    Background,
}

internal data class EffectiveOverviewEntry(
    val slot: EffectiveOverviewSlot,
    val purpose: ModelPurpose?,
    val resolvedText: String,
    val originLabel: String?,
    val pinned: Boolean,
)

internal fun effectiveOverviewSummary(
    res: Resources,
    purpose: ModelPurpose?,
    providers: List<ModelProvider>,
): String {
    if (purpose == null) return ""
    val er = purpose.effectiveResolved
    val resolvedProviderId = er?.provider?.takeIf(String::isNotBlank)
        ?: purpose.effective.provider?.takeIf(String::isNotBlank)
    val resolvedProvider = er?.providerName?.takeIf(String::isNotBlank)
        ?: resolvedProviderId?.let { id -> providers.firstOrNull { it.id == id }?.displayName ?: id }
    val rawModelId = er?.model?.takeIf(String::isNotBlank) ?: purpose.effective.model?.takeIf(String::isNotBlank)
    val isOrch = isOrchestratorModelForProvider(rawModelId, resolvedProviderId, providers)
    val resolvedOrch = if (isOrch) {
        OrchestratorModelLogic.formatSummary(
            config = er?.orchestrator ?: purpose.effective.orchestrator,
            models = emptyList(),
            plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
            executorLabel = res.getString(R.string.settings_src_orch_executor_short),
        ).takeIf(String::isNotEmpty)
    } else null
    val resolvedEffortRaw = if (isOrch) {
        null
    } else {
        er?.effort?.takeIf(String::isNotBlank) ?: purpose.effective.effort?.takeIf(String::isNotBlank)
    }
    val resolvedEffort = resolvedEffortRaw?.let { effortDisplayLabel(res, it) }
    val rawResolvedModel = resolvedModelDisplay(er) ?: purpose.effective.model?.takeIf(String::isNotBlank)
    val resolvedModel = if (rawResolvedModel != null && resolvedEffortRaw != null) {
        ModelVariantGroups.withoutEffortQualifier(rawResolvedModel)
    } else rawResolvedModel
    val detail = listOfNotNull(resolvedProvider, resolvedModel, resolvedOrch, resolvedEffort).joinToString(" · ")
    if (detail.isNotEmpty()) return detail
    return if (purpose.effective.provider.isNullOrBlank()) {
        res.getString(R.string.settings_src_state_not_configured)
    } else {
        res.getString(R.string.settings_src_default)
    }
}

internal fun effectiveOverviewItems(
    res: Resources,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
): List<EffectiveOverviewEntry> {
    val byId = purposes.associateBy { it.id }
    val assistant = byId["assistant"]
    val mainChat = byId["assistant.main"] ?: assistant
    val scheduled = byId["schedule"] ?: assistant
    val newAgent = byId["agent.new"]
    val background = byId["kb"] ?: byId["inbox.triage"]

    fun entry(slot: EffectiveOverviewSlot, purpose: ModelPurpose?): EffectiveOverviewEntry =
        EffectiveOverviewEntry(
            slot = slot,
            purpose = purpose,
            resolvedText = effectiveOverviewSummary(res, purpose, providers),
            originLabel = purpose?.effectiveResolved?.originLabel?.takeIf(String::isNotBlank),
            pinned = purpose?.let(::hasChildOverride) == true,
        )

    return listOf(
        entry(EffectiveOverviewSlot.MainChat, mainChat),
        entry(EffectiveOverviewSlot.Scheduled, scheduled),
        entry(EffectiveOverviewSlot.NewAgent, newAgent),
        entry(EffectiveOverviewSlot.Background, background),
    )
}
