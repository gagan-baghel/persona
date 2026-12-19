package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.contracts.generated.ModelInheritanceRoot
import persona.core.contracts.generated.ModelInheritanceState
import persona.core.contracts.generated.ModelOverrideField
import persona.core.contracts.generated.ModelOverrideResetResult
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.contracts.generated.ModelOverrideScopeKind
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelPurposeID
import persona.core.contracts.generated.ModelResetResolved
import persona.core.domain.models.OrchestratorModelLogic

internal val INHERITANCE_ROOT_ORDER: List<ModelInheritanceRoot> = listOf(
    ModelInheritanceRoot.Assistant,
    ModelInheritanceRoot.AgentNew,
    ModelInheritanceRoot.Kb,
)

private val ASSISTANT_CHILD_ORDER = listOf(
    "assistant.main",
    "assistant.supervise",
    "meeting.room",
    "lark.agent",
    "larkx.guest",
    "owner_words.progress",
)
private val AGENT_CHILD_ORDER = listOf("inbox.agent")
private val KB_DIRECT_CHILD_ORDER = listOf("meeting.minutes", "inbox.triage")
private val TRIAGE_CHILD_ORDER = listOf("agent.delegate", "translate", "owner_words.triage")

internal enum class InheritanceStatusTone { Accent, Neutral, Muted }

internal data class PrimaryInheritanceStatus(
    val text: String,
    val tone: InheritanceStatusTone,
)

internal data class ResetImpactItem(
    val id: String,
    val name: String,
    val reason: String,
    val compatible: Boolean?,
)

internal data class ResetImpactNote(
    val id: String,
    val name: String,
    val reason: String,
)

internal data class ResetImpactSummary(
    val total: Int,
    val restorable: Int,
    val kept: Int,
    val keptItems: List<ResetImpactItem>,
    val notes: List<ResetImpactNote>,
)

internal data class InheritanceRootGroup(
    val rootId: ModelInheritanceRoot,
    val title: String,
    val rootPurpose: ModelPurpose?,
    val children: List<ModelPurpose>,
    val allChildren: List<ModelPurpose>,
    val readOnlyUses: List<ModelPurpose>,
    val allReadOnlyUses: List<ModelPurpose>,
    val overrideCount: Int,
    val impact: ResetImpactSummary,
)

internal data class InheritanceViewModel(
    val roots: List<InheritanceRootGroup>,
    val allImpact: ResetImpactSummary,
    val totalOverrides: Int,
    val plugins: List<ModelPurpose>,
    val allPlugins: List<ModelPurpose>,
    val pluginOverrides: Int,
    val pluginImpact: ResetImpactSummary,
    val independent: List<ModelPurpose>,
    val allIndependent: List<ModelPurpose>,
    val hasMatches: Boolean,
)

/** In-memory reset feedback and optional Manager-signed undo receipt (never persisted to disk). */
internal data class OverrideResetFeedback(
    val result: ModelOverrideResetResult,
    val undoReceipt: ModelOverrideUndoReceipt?,
)

internal fun inheritanceRootName(res: Resources, rootId: ModelInheritanceRoot): String = when (rootId) {
    ModelInheritanceRoot.Assistant -> res.getString(R.string.settings_model_inh_root_assistant_name)
    ModelInheritanceRoot.AgentNew -> res.getString(R.string.settings_model_inh_root_agent_new_name)
    ModelInheritanceRoot.Kb -> res.getString(R.string.settings_model_inh_root_kb_name)
    is ModelInheritanceRoot.Unknown -> rootId.raw
}

internal fun inheritanceRootHint(res: Resources, rootId: ModelInheritanceRoot, rolesOwnDispatch: Boolean): String = when (rootId) {
    ModelInheritanceRoot.Assistant -> res.getString(R.string.settings_model_inh_root_assistant_hint)
    ModelInheritanceRoot.AgentNew -> res.getString(
        if (rolesOwnDispatch) R.string.settings_model_inh_root_agent_new_hint_manual
        else R.string.settings_model_inh_root_agent_new_hint,
    )
    ModelInheritanceRoot.Kb -> res.getString(R.string.settings_model_inh_root_kb_hint)
    is ModelInheritanceRoot.Unknown -> ""
}

internal fun inheritancePurposeName(res: Resources, id: String, purposes: List<ModelPurpose> = emptyList()): String =
    when (id) {
        "assistant" -> inheritanceRootName(res, ModelInheritanceRoot.Assistant)
        "agent.new" -> inheritanceRootName(res, ModelInheritanceRoot.AgentNew)
        "kb" -> inheritanceRootName(res, ModelInheritanceRoot.Kb)
        else -> purposes.firstOrNull { it.id == id }?.displayName ?: id
    }

internal fun inheritanceParentId(purpose: ModelPurpose): String? =
    purpose.inheritance?.parentId?.raw?.takeIf(String::isNotBlank) ?: purpose.parent?.takeIf(String::isNotBlank)

internal fun inheritanceParentName(res: Resources, purpose: ModelPurpose, purposes: List<ModelPurpose> = emptyList()): String? =
    inheritanceParentId(purpose)?.let { inheritancePurposeName(res, it, purposes) }

internal fun resolvedOriginLine(purpose: ModelPurpose?, providers: List<ModelProvider>): String? {
    val er = purpose?.effectiveResolved ?: return null
    val origin = er.originLabel?.trim()?.takeIf(String::isNotEmpty) ?: return null
    val providerId = er.provider?.takeIf(String::isNotBlank) ?: purpose.effective.provider?.takeIf(String::isNotBlank)
    val provider = er.providerName?.takeIf(String::isNotBlank)
        ?: providerId?.let { id -> providers.firstOrNull { it.id == id }?.displayName ?: id }
    return origin.takeIf { it != provider?.trim() }
}

internal fun formatResetResolved(
    res: Resources,
    resolved: ModelResetResolved?,
    providers: List<ModelProvider> = emptyList(),
): String {
    if (resolved == null) return ""
    val provider = resolved.providerName?.takeIf(String::isNotBlank)
        ?: resolved.provider?.takeIf(String::isNotBlank)?.let { id ->
            providers.firstOrNull { it.id == id }?.displayName ?: id
        }
    val model = resolvedModelDisplay(resolved.model, resolved.modelName)
    val isOrch = isOrchestratorModelForProvider(resolved.model, resolved.provider, providers)
    val orch = if (isOrch && resolved.orchestrator != null) {
        OrchestratorModelLogic.formatSummary(
            config = OrchestratorConfig(planner = resolved.orchestrator?.planner, executor = resolved.orchestrator?.executor),
            models = emptyList(),
            plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
            executorLabel = res.getString(R.string.settings_src_orch_executor_short),
        ).takeIf(String::isNotEmpty)
    } else null
    val effort = if (isOrch) null else resolved.effort?.trim()?.takeIf(String::isNotEmpty)?.let { effortDisplayLabel(res, it) }
    return listOfNotNull(provider, model, orch, effort).joinToString(" · ")
}

private fun overrideFieldLabel(res: Resources, field: ModelOverrideField): String = when (field) {
    ModelOverrideField.Provider -> res.getString(R.string.settings_model_inh_override_field_provider)
    ModelOverrideField.Model -> res.getString(R.string.settings_model_inh_override_field_model)
    ModelOverrideField.Effort -> res.getString(R.string.settings_model_inh_override_field_effort)
    ModelOverrideField.Orchestrator -> res.getString(R.string.settings_model_inh_override_field_orchestrator)
    is ModelOverrideField.Unknown -> field.raw
}

internal fun formatOverriddenFieldsStatus(res: Resources, fields: List<ModelOverrideField>): String {
    val unique = fields.distinct()
    if (unique.isEmpty()) return res.getString(R.string.settings_src_model_agents_separate)
    val labels = unique.map { overrideFieldLabel(res, it) }
    return when (labels.size) {
        1 -> res.getString(R.string.settings_model_inh_state_overridden_single, labels[0])
        2 -> res.getString(R.string.settings_model_inh_state_overridden_pair, labels[0], labels[1])
        else -> res.getString(
            R.string.settings_model_inh_state_overridden_list,
            labels.joinToString(res.getString(R.string.settings_model_inh_override_field_sep)),
        )
    }
}

internal fun primaryInheritanceStatus(
    res: Resources,
    purpose: ModelPurpose,
    purposes: List<ModelPurpose> = emptyList(),
): PrimaryInheritanceStatus {
    val inh = purpose.inheritance
    if (inh == null) {
        val overridden = listOf(purpose.override.provider, purpose.override.model, purpose.override.effort)
            .any { !it.isNullOrBlank() } || purpose.override.orchestrator?.isEmpty == false
        return if (overridden) {
            PrimaryInheritanceStatus(res.getString(R.string.settings_src_model_agents_separate), InheritanceStatusTone.Accent)
        } else {
            PrimaryInheritanceStatus(res.getString(R.string.settings_model_inh_state_default), InheritanceStatusTone.Neutral)
        }
    }
    if (inh.modelState == ModelInheritanceState.Disabled) {
        return PrimaryInheritanceStatus(res.getString(R.string.settings_model_inh_state_disabled), InheritanceStatusTone.Muted)
    }
    if (inh.modelState == ModelInheritanceState.Overridden || inh.overriddenFields.isNotEmpty()) {
        return PrimaryInheritanceStatus(formatOverriddenFieldsStatus(res, inh.overriddenFields), InheritanceStatusTone.Accent)
    }
    if (inh.modelState == ModelInheritanceState.Inherited) {
        val parentName = inheritanceParentName(res, purpose, purposes).orEmpty()
        return PrimaryInheritanceStatus(res.getString(R.string.settings_src_model_follows, parentName), InheritanceStatusTone.Neutral)
    }
    if (purpose.kind == "plugin") {
        return PrimaryInheritanceStatus(res.getString(R.string.settings_model_inh_state_plugin_default), InheritanceStatusTone.Neutral)
    }
    return PrimaryInheritanceStatus(res.getString(R.string.settings_model_inh_state_default), InheritanceStatusTone.Neutral)
}

internal fun summarizeResetImpact(res: Resources, purposes: List<ModelPurpose>): ResetImpactSummary {
    var total = 0
    var restorable = 0
    var kept = 0
    val keptItems = mutableListOf<ResetImpactItem>()
    val notes = mutableListOf<ResetImpactNote>()
    for (p in purposes) {
        val inh = p.inheritance ?: continue
        if (inh.overriddenFields.isEmpty()) continue
        total++
        val reset = inh.reset
        if (reset?.compatible == true) {
            restorable++
            val note = reset.reason?.trim()?.takeIf(String::isNotEmpty)
            if (note != null) notes += ResetImpactNote(p.id, p.displayName, note)
        } else {
            kept++
            keptItems += ResetImpactItem(
                id = p.id,
                name = p.displayName,
                reason = reset?.reason?.trim()?.takeIf(String::isNotEmpty)
                    ?: res.getString(R.string.settings_model_inh_reset_kept_generic),
                compatible = reset?.compatible,
            )
        }
    }
    return ResetImpactSummary(total, restorable, kept, keptItems, notes)
}

internal fun formatResetImpact(res: Resources, impact: ResetImpactSummary): String = when {
    impact.restorable > 0 && impact.kept > 0 ->
        res.getString(R.string.settings_model_inh_reset_impact_mixed, impact.restorable, impact.kept)
    impact.restorable > 0 ->
        res.getString(R.string.settings_model_inh_reset_impact_all, impact.restorable)
    impact.kept > 0 ->
        res.getString(R.string.settings_model_inh_reset_impact_kept_only, impact.kept)
    else -> ""
}

internal fun formatResetResultSummary(res: Resources, result: ModelOverrideResetResult): String {
    val applied = result.applied.size
    val kept = result.skipped.size
    return when {
        applied > 0 && kept > 0 -> res.getString(R.string.settings_model_inh_reset_result_mixed, applied, kept)
        applied > 0 -> res.getString(R.string.settings_model_inh_reset_result_applied, applied)
        else -> res.getString(R.string.settings_model_inh_reset_result_kept_only, kept)
    }
}

private fun sortChildrenForRoot(rootId: ModelInheritanceRoot, children: List<ModelPurpose>): List<ModelPurpose> {
    val index = children.mapIndexed { i, p -> p.id to i }.toMap()
    fun orig(p: ModelPurpose): Int = index[p.id] ?: 0
    return when (rootId) {
        ModelInheritanceRoot.Assistant -> children.sortedWith(
            compareBy<ModelPurpose> { p ->
                val fixed = ASSISTANT_CHILD_ORDER.indexOf(p.id)
                when {
                    fixed >= 0 -> fixed
                    p.id.startsWith("task.") -> 1000
                    else -> 500
                }
            }.thenBy(::orig),
        )
        ModelInheritanceRoot.AgentNew -> children.sortedWith(
            compareBy<ModelPurpose> { p ->
                val fixed = AGENT_CHILD_ORDER.indexOf(p.id)
                if (fixed >= 0) fixed else 500
            }.thenBy(::orig),
        )
        ModelInheritanceRoot.Kb -> {
            val triageChildren = children
                .filter { it.inheritance?.parentId?.raw == "inbox.triage" }
                .sortedWith(
                    compareBy<ModelPurpose> { p ->
                        val fixed = TRIAGE_CHILD_ORDER.indexOf(p.id)
                        if (fixed >= 0) fixed else 500
                    }.thenBy(::orig),
                )
            val triageIds = triageChildren.map { it.id }.toSet()
            val topLevel = children
                .filterNot { it.id in triageIds }
                .sortedWith(
                    compareBy<ModelPurpose> { p ->
                        val fixed = KB_DIRECT_CHILD_ORDER.indexOf(p.id)
                        when {
                            fixed >= 0 -> fixed
                            p.id.startsWith("extension.") -> 800
                            else -> 500
                        }
                    }.thenBy(::orig),
                )
            val ordered = mutableListOf<ModelPurpose>()
            var insertedTriage = false
            for (p in topLevel) {
                ordered += p
                if (p.id == "inbox.triage") {
                    ordered += triageChildren
                    insertedTriage = true
                }
            }
            if (!insertedTriage) ordered += triageChildren
            ordered
        }
        is ModelInheritanceRoot.Unknown -> children
    }
}

private fun purposeMatchesInheritanceQuery(
    res: Resources,
    purpose: ModelPurpose,
    query: String,
    purposes: List<ModelPurpose>,
    providers: List<ModelProvider>,
    extraText: String,
): Boolean {
    if (query.isEmpty()) return true
    val haystacks = listOf(
        purpose.name,
        purpose.id,
        purpose.description.orEmpty(),
        extraText,
        effectiveOverviewSummary(res, purpose, providers),
        primaryInheritanceStatus(res, purpose, purposes).text,
        purpose.inheritance?.reset?.reason.orEmpty(),
    )
    return haystacks.any { it.contains(query, ignoreCase = true) }
}

internal fun buildInheritanceView(
    res: Resources,
    catalog: ModelCatalog,
    query: String,
): InheritanceViewModel? {
    if (!catalog.hasInheritanceLayout) return null
    val counts = catalog.counts ?: return null
    val q = query.trim()
    val purposes = catalog.purposes
    val providers = catalog.providers
    val byId = purposes.associateBy { it.id }

    val roots = INHERITANCE_ROOT_ORDER.map { rootId ->
        val title = inheritanceRootName(res, rootId)
        val rootPurpose = byId[rootId.raw]
        val allChildren = sortChildrenForRoot(
            rootId,
            purposes.filter { it.inheritance?.kind == ModelInheritanceKind.Child && it.inheritance?.rootId == rootId },
        )
        val allReadOnlyUses = purposes.filter {
            it.inheritance?.kind == ModelInheritanceKind.ReadOnly && it.inheritance?.rootId == rootId
        }
        val children = if (q.isEmpty()) allChildren else allChildren.filter {
            purposeMatchesInheritanceQuery(res, it, q, purposes, providers, title)
        }
        val readOnlyUses = if (q.isEmpty()) allReadOnlyUses else allReadOnlyUses.filter {
            purposeMatchesInheritanceQuery(res, it, q, purposes, providers, title)
        }
        val overrideCount = counts.byRoot[rootId.raw] ?: 0
        val impact = summarizeResetImpact(res, allChildren)
        InheritanceRootGroup(
            rootId = rootId,
            title = title,
            rootPurpose = rootPurpose,
            children = children,
            allChildren = allChildren,
            readOnlyUses = readOnlyUses,
            allReadOnlyUses = allReadOnlyUses,
            overrideCount = overrideCount,
            impact = impact,
        )
    }

    val allImpact = summarizeResetImpact(res, roots.flatMap { it.allChildren })
    val allPlugins = purposes.filter { it.kind == "plugin" }
    val pluginsTitle = res.getString(R.string.settings_model_inh_plugins_section_title)
    val plugins = if (q.isEmpty()) allPlugins else allPlugins.filter {
        purposeMatchesInheritanceQuery(res, it, q, purposes, providers, pluginsTitle)
    }
    val pluginImpact = summarizeResetImpact(res, allPlugins)

    val allIndependent = purposes.filter {
        it.inheritance?.kind == ModelInheritanceKind.Independent && it.kind != "plugin"
    }
    val independentTitle = res.getString(R.string.settings_model_inh_independent_review_title)
    val independent = if (q.isEmpty()) allIndependent else allIndependent.filter {
        purposeMatchesInheritanceQuery(res, it, q, purposes, providers, independentTitle)
    }

    val hasMatches = roots.any { it.children.isNotEmpty() || it.readOnlyUses.isNotEmpty() } ||
        plugins.isNotEmpty() ||
        independent.isNotEmpty()

    return InheritanceViewModel(
        roots = roots,
        allImpact = allImpact,
        totalOverrides = counts.total,
        plugins = plugins,
        allPlugins = allPlugins,
        pluginOverrides = counts.plugins,
        pluginImpact = pluginImpact,
        independent = independent,
        allIndependent = allIndependent,
        hasMatches = hasMatches,
    )
}

internal fun purposeResetScope(id: String): ModelOverrideScope =
    ModelOverrideScope(kind = ModelOverrideScopeKind.Purpose, id = ModelPurposeID(id))

internal fun rootResetScope(rootId: ModelInheritanceRoot): ModelOverrideScope =
    ModelOverrideScope(kind = ModelOverrideScopeKind.Root, id = ModelPurposeID(rootId.raw))

internal fun allResetScope(): ModelOverrideScope =
    ModelOverrideScope(kind = ModelOverrideScopeKind.All)

internal fun pluginsResetScope(): ModelOverrideScope =
    ModelOverrideScope(kind = ModelOverrideScopeKind.Plugins)
