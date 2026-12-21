package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.*
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText
import persona.core.domain.models.LauncherBindingState
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

/** The purposes grouped by their hub group (empty: "Other"), in the hub's order, matching [query] by name, group, id or model. */
internal fun modelPurposeGroups(res: Resources, purposes: List<ModelPurpose>, providers: List<ModelProvider>, query: String): List<Pair<String, List<ModelPurpose>>> {
    val q = query.trim()
    return purposes.filter { purpose ->
        q.isEmpty() || (listOf(purpose.name, purpose.group, purpose.id) + summaryWords(res, purpose, providers)).any { it.contains(q, ignoreCase = true) }
    }.groupBy { it.group.ifBlank { res.getString(R.string.settings_src_model_group_other) } }.toList()
}

/** What is in effect, piece by piece (`ModelPurpose.summaryParts` in words of [res]): the provider's name, the model, the effort. */
internal fun summaryWords(res: Resources, purpose: ModelPurpose, providers: List<ModelProvider>): List<String> {
    val resolved = purpose.effectiveResolved
    if (resolved != null) {
        val providerId = resolved.provider?.takeIf(String::isNotBlank)
            ?: purpose.effective.provider?.takeIf(String::isNotBlank)
        val provider = resolved.providerName?.takeIf(String::isNotBlank)
            ?: providerId?.let { id -> providers.firstOrNull { it.id == id }?.displayName ?: id }
        val isOrch = isOrchestratorModelForProvider(resolved.model ?: purpose.effective.model, providerId, providers)
        val orch = if (isOrch) {
            OrchestratorModelLogic.formatSummary(
                config = resolved.orchestrator ?: purpose.effective.orchestrator,
                models = emptyList(),
                plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
                executorLabel = res.getString(R.string.settings_src_orch_executor_short),
            ).takeIf(String::isNotEmpty)
        } else null
        val effortRaw = if (isOrch) null else resolved.effort?.takeIf(String::isNotBlank)
        val model = resolvedModelDisplay(resolved)?.let { display ->
            if (effortRaw != null) ModelVariantGroups.withoutEffortQualifier(display) else display
        }
        val effort = effortRaw?.let { res.getString(R.string.settings_src_model_effort_summary, it) }
        val words = listOfNotNull(provider, model, orch, effort)
        if (words.isNotEmpty()) return words
    }
    val effProviderId = purpose.effective.provider
    val isOrch = isOrchestratorModelForProvider(purpose.effective.model, effProviderId, providers)
    val orch = if (isOrch) {
        OrchestratorModelLogic.formatSummary(
            config = purpose.effective.orchestrator,
            models = emptyList(),
            plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
            executorLabel = res.getString(R.string.settings_src_orch_executor_short),
        ).takeIf(String::isNotEmpty)
    } else null
    val effort = if (isOrch) null else purpose.effective.effort?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_src_model_effort_summary, it) }
    return listOfNotNull(
        effProviderId?.takeIf { it.isNotBlank() }?.let { id -> providers.firstOrNull { it.id == id }?.displayName ?: id },
        purpose.effective.model?.takeIf { it.isNotBlank() },
        orch,
        effort,
    )
}

/** A use of Agents the hub lets the user set apart (Lark /agent, the AI twin): it has fields of its own and follows
 *  Agents while they are empty. Other uses of a category have no fields and stay read-only. */
internal fun agentsOverride(purpose: ModelPurpose): Boolean =
    purpose.parent == "agent.new" && purpose.id != "lark.agent" && purpose.fields.orEmpty().any {
        it == "provider" || it == "model" || it == "effort" || it == "orchestrator"
    }

/** Current Lark /agent follows Conversation defaults; an older catalog still says agent.new. */
internal fun larkFollowsConversationDefaults(purpose: ModelPurpose): Boolean =
    purpose.id == "lark.agent" && purpose.parent == "assistant" && purpose.fields.orEmpty().any {
        it == "provider" || it == "model" || it == "effort" || it == "orchestrator"
    }

/** A model-only or effort-only selection is also an explicit override, even when its provider is inherited. */
internal fun agentsOverrideMode(res: Resources, purpose: ModelPurpose): String? {
    val followsConversation = larkFollowsConversationDefaults(purpose)
    if (!agentsOverride(purpose) && !followsConversation) return null
    val separate = listOf(purpose.override.provider, purpose.override.model, purpose.override.effort).any { !it.isNullOrBlank() } ||
        purpose.override.orchestrator?.isEmpty == false
    if (followsConversation && !separate) {
        return res.getString(R.string.settings_src_model_lark_follow_conversation)
    }
    return res.getString(
        if (separate) R.string.settings_src_model_agents_separate else R.string.settings_src_model_agents_follow
    )
}

/** How many lines a purpose's row may take: three for what is in effect, and room for what it is for when the hub says so. */
internal fun purposeSubtitleLines(purpose: ModelPurpose): Int = if (purpose.about != null) 6 else 3

/** A purpose's row: what it is for (#5086, the hub's sentence), what is in effect, then the hub's warning, status, or origin. */
internal fun purposeSubtitle(res: Resources, purpose: ModelPurpose, catalog: ModelCatalog): String {
    val resolved = purpose.effectiveResolved
    val warning = resolved?.warning?.takeIf(String::isNotBlank)
    val origin = resolved?.originLabel?.takeIf(String::isNotBlank)
    val pinnedBadge = res.getString(R.string.settings_src_model_pinned_badge).takeIf { hasChildOverride(purpose) }
    val modeLabel = agentsOverrideMode(res, purpose)
    val pinnedLine = when {
        pinnedBadge != null && modeLabel != null -> "$pinnedBadge · $modeLabel"
        pinnedBadge != null -> pinnedBadge
        else -> modeLabel
    }
    return listOfNotNull(
        purpose.about,
        summaryWords(res, purpose, catalog.providers).joinToString(res.getString(R.string.settings_src_model_summary_separator))
            .ifEmpty { res.getString(R.string.settings_src_state_not_configured) },
        pinnedLine,
        warning ?: purpose.status?.takeIf { it.isNotBlank() }
            ?: origin?.takeIf { !agentsOverride(purpose) }
            ?: purpose.inheritedFrom?.takeIf { it.isNotBlank() && !agentsOverride(purpose) }?.let { from ->
                res.getString(R.string.settings_src_model_follows, catalog.purposes.firstOrNull { it.id == from }?.displayName ?: from)
            },
    ).joinToString("\n")
}

internal data class ProviderOption(val id: String, val label: String)

/** "Use default", then the providers the purpose can use (hidden ones marked), and a reference the hub no longer offers. */
internal fun providerOptions(res: Resources, purpose: ModelPurpose, providers: List<ModelProvider>, chosen: String): List<ProviderOption> {
    val candidates = purpose.providersFrom(providers)
    val labels = purposeProviderLabels(res, candidates)
    return listOf(ProviderOption("", res.getString(R.string.settings_src_model_follow_default))) +
        candidates.map { ProviderOption(it.id, labels.getValue(it.id)) } +
        listOfNotNull(ProviderOption(chosen, res.getString(R.string.settings_src_model_provider_unavailable, chosen))
            .takeIf { chosen.isNotEmpty() && candidates.none { it.id == chosen } })
}

/** Effort is a field of launchers, Responses APIs, and Chat APIs marked chat_effort; a Messages API provider or Orchestrator model has none to set. */
internal fun showsEffort(purpose: ModelPurpose, provider: ModelProvider?, isOrchestrator: Boolean = false): Boolean =
    !isOrchestrator && purpose.supports("effort") && (
        agentsOverride(purpose) ||
            !(provider?.kind == "api" && provider.api != "responses" && !(provider.api == "chat" && provider.chatEffort))
        )

internal data class ModelCatalogState(
    val catalog: ModelCatalog? = null,
    val loading: Boolean = false,
    val resettingPurposeId: String? = null,
    val busyResetKey: String? = null,
    val resetFeedback: OverrideResetFeedback? = null,
    val resetError: UiText? = null,
    val resetConflict: Boolean = false,
    val error: ResText? = null,
    val unsupported: Boolean = false,
) {
    val anyResetBusy: Boolean get() = resettingPurposeId != null || busyResetKey != null
}

/**
 * [purposes] with [own], a use the hub's catalog leaves out, after the last one of its group (the hub's order within the
 * group stands), or at the end when no listed use is in that group. Unchanged when the catalog lists it already.
 */
internal fun modelPurposesWith(purposes: List<ModelPurpose>, own: ModelPurpose): List<ModelPurpose> {
    if (purposes.any { it.id == own.id }) return purposes
    val last = purposes.indexOfLast { it.group == own.group }
    return if (last < 0) purposes + own else purposes.subList(0, last + 1) + own + purposes.subList(last + 1, purposes.size)
}

internal class ModelCatalogModel(
    private val api: ModelConfiguration,
    private val writeApi: ModelConfiguration = api,
) {
    private val mutable = MutableStateFlow(ModelCatalogState())
    val state = mutable.asStateFlow()

    /**
     * The background supervisor's use (#4927, [BackgroundSupervisor.PURPOSE]). A hub since #5806 lists it in its catalog,
     * last of its group, which is where this page always drew it: nothing more is asked for. A hub from before leaves it
     * out, and it is read by its own id and put after the last use of its group (docs/assistant/model-config.md). A hub
     * without it, or one that cannot answer now, lists the catalog as it is.
     */
    private suspend fun withBackgroundSupervisor(catalog: ModelCatalog): ModelCatalog {
        if (catalog.purposes.any { it.id == BackgroundSupervisor.PURPOSE }) return catalog
        val own = try { api.purpose(BackgroundSupervisor.PURPOSE).purpose }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) { return catalog }
        return if (own.id == BackgroundSupervisor.PURPOSE) catalog.copy(purposes = modelPurposesWith(catalog.purposes, own)) else catalog
    }

    private suspend fun fetchCatalog(): ModelCatalog {
        val raw = api.inheritanceCatalog()
        return if (raw.hasInheritanceLayout) raw else withBackgroundSupervisor(raw)
    }

    suspend fun load(keepResetState: Boolean = false) {
        if (state.value.loading) return
        mutable.update {
            if (keepResetState) it.copy(loading = true)
            else it.copy(loading = true, resetFeedback = null, resetError = null, resetConflict = false)
        }
        try {
            val catalog = fetchCatalog()
            mutable.update { it.copy(catalog = catalog, error = null, unsupported = false) }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: ModelConfigurationUnsupported) { mutable.update { it.copy(unsupported = true, error = null) } }
        catch (error: Exception) { mutable.update { it.copy(error = ResText.of(R.string.settings_src_read_failed, failureReasonText(error))) } }
        finally { mutable.update { it.copy(loading = false) } }
    }

    fun dismissResetFeedback() {
        mutable.update { it.copy(resetFeedback = null) }
    }

    suspend fun resetOverrides(
        res: Resources,
        scope: ModelOverrideScope,
        key: String,
        targetPurpose: ModelPurpose? = null,
    ): ResText? {
        val current = state.value
        val catalog = current.catalog ?: return null
        val revision = catalog.overridesRevision
        if (current.loading || current.anyResetBusy || !catalog.canWriteInheritanceOverrides || revision.isNullOrBlank()) return null
        mutable.update { it.copy(busyResetKey = key, resetError = null, resetConflict = false) }
        return try {
            when (val outcome = writeApi.resetOverrides(ModelOverrideResetRequest(scope = scope, expectedRevision = revision, dryRun = false))) {
                is ModelOverrideResetOutcome.Done -> {
                    val result = outcome.result
                    mutable.update {
                        it.copy(
                            resetFeedback = OverrideResetFeedback(result = result, undoReceipt = result.undoReceipt),
                            resetError = null,
                            resetConflict = false,
                        )
                    }
                    refreshAfterMutation()
                    val appliedCount = result.applied.size
                    val skippedCount = result.skipped.size
                    when {
                        targetPurpose != null && appliedCount == 1 && skippedCount == 0 -> {
                            if (targetPurpose.kind == "plugin") {
                                ResText.of(R.string.settings_model_inh_plugin_reset_done, targetPurpose.displayName)
                            } else {
                                val parentName = inheritanceParentName(res, targetPurpose, catalog.purposes)
                                if (parentName != null) {
                                    ResText.of(R.string.settings_model_inh_pinned_reset_done_target, targetPurpose.displayName, parentName)
                                } else {
                                    ResText.of(R.string.settings_src_model_pinned_reset_done, targetPurpose.displayName)
                                }
                            }
                        }
                        appliedCount > 0 && skippedCount > 0 ->
                            ResText.of(R.string.settings_model_inh_reset_result_mixed, appliedCount, skippedCount)
                        appliedCount > 0 ->
                            ResText.of(R.string.settings_model_inh_reset_result_applied, appliedCount)
                        else ->
                            ResText.of(R.string.settings_model_inh_reset_result_kept_only, skippedCount)
                    }
                }
                ModelOverrideResetOutcome.Conflict -> {
                    mutable.update {
                        it.copy(
                            resetConflict = true,
                            resetError = UiText.Res(R.string.settings_model_inh_override_conflict),
                        )
                    }
                    refreshAfterMutation()
                    null
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(resetError = failureReasonText(error)) }
            null
        } finally {
            mutable.update { it.copy(busyResetKey = null) }
        }
    }

    suspend fun undoOverrideReset(): ResText? {
        val current = state.value
        val receipt = current.resetFeedback?.undoReceipt ?: return null
        if (current.loading || current.anyResetBusy) return null
        mutable.update { it.copy(busyResetKey = "undo", resetError = null, resetConflict = false) }
        return try {
            when (writeApi.restoreOverrides(receipt)) {
                ModelRestoreOutcome.Restored -> {
                    mutable.update { it.copy(resetFeedback = null, resetError = null, resetConflict = false) }
                    refreshAfterMutation()
                    ResText.of(R.string.settings_model_inh_undo_restored)
                }
                ModelRestoreOutcome.Conflict -> {
                    mutable.update {
                        it.copy(
                            resetFeedback = it.resetFeedback?.copy(undoReceipt = null),
                            resetConflict = true,
                            resetError = UiText.Res(R.string.settings_model_inh_override_conflict),
                        )
                    }
                    refreshAfterMutation()
                    null
                }
                ModelRestoreOutcome.Expired -> {
                    mutable.update {
                        it.copy(
                            resetFeedback = it.resetFeedback?.copy(undoReceipt = null),
                            resetError = UiText.Res(R.string.settings_model_inh_undo_expired),
                        )
                    }
                    null
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(resetError = failureReasonText(error)) }
            null
        } finally {
            mutable.update { it.copy(busyResetKey = null) }
        }
    }

    private suspend fun refreshAfterMutation() {
        try {
            val refreshed = fetchCatalog()
            mutable.update { it.copy(catalog = refreshed, error = null, unsupported = false) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Keep the authoritative reset/conflict banner visible even if the follow-up read fails.
        }
    }

    suspend fun resetOverride(purpose: ModelPurpose): Boolean {
        if (state.value.loading || state.value.anyResetBusy) return false
        mutable.update { it.copy(resettingPurposeId = purpose.id) }
        return try {
            when (api.save(purpose, ModelConfigurationDraft(clearsRuntime = false))) {
                is ModelPurposeSave.Saved -> {
                    val refreshed = fetchCatalog()
                    mutable.update { it.copy(catalog = refreshed, error = null, unsupported = false) }
                    true
                }
                ModelPurposeSave.Conflict -> {
                    mutable.update { it.copy(error = ResText.of(R.string.settings_src_model_conflict)) }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(resettingPurposeId = null) }
        }
    }
}

/** A launcher provider's /model list for "Model" (#943); [loaded] with no [list]: the hub has none for it. */
internal data class ProviderModelsState(
    val provider: String = "",
    val list: ProviderModels? = null,
    val loading: Boolean = false,
    val loaded: Boolean = false,
    val error: UiText? = null,
)

internal data class ModelPurposeState(
    val detail: ModelPurposeDetail? = null,
    val draft: ModelConfigurationDraft = ModelConfigurationDraft(),
    val busy: Boolean = false,
    val error: ResText? = null,
    /** Another device saved first: saving stays off until the page is reloaded (which drops the edit). */
    val conflict: Boolean = false,
    val models: ProviderModelsState = ProviderModelsState(),
) {
    val purpose: ModelPurpose? get() = detail?.purpose
    /** The provider the form talks about: the chosen one, else the one in effect. */
    val provider: ModelProvider? get() = detail?.providers?.firstOrNull { it.id == (draft.provider.ifEmpty { purpose?.effective?.provider }) }
    val changed: Boolean get() = purpose?.let { draft != ModelConfigurationDraft.from(it) } == true
    val candidateProviders: List<ModelProvider> get() = purpose?.candidateProviders(detail?.providers.orEmpty()).orEmpty()
    val candidateChanged: Boolean get() = purpose?.let { draft.candidates?.change(it) } != null

    val candidateProblem: ResText? get() {
        val edit = draft.candidates ?: return null
        val setting = purpose?.extensionCandidates() ?: return null
        if (edit.mode != "custom") return null
        val providers = candidateProviders
        if (providers.isEmpty()) return ResText.of(R.string.settings_candidate_no_providers)
        if (edit.custom.size !in 1..setting.most) return ResText.of(R.string.settings_candidate_count, setting.most)
        val seen = mutableSetOf<Pair<String, String>>()
        for (row in edit.custom) {
            if (providers.none { it.id == row.provider }) return ResText.of(R.string.settings_candidate_choose_provider)
            val model = row.model.trim()
            if (model.isNotEmpty() && ModelPanel.typedModelId(model) == null) return ResText.of(R.string.settings_candidate_model_id)
            if (!seen.add(row.provider to model)) return ResText.of(R.string.settings_candidate_duplicate)
        }
        return null
    }

    val invalidModelDraft: Boolean get() =
        purpose?.supports("model") == true && draft.model.trim().let { it.isNotEmpty() && ModelPanel.typedModelId(it) == null }

    /** The effective model ID evaluated for effort/Orchestrator UI (explicit draft or inherited/provider default). */
    val activeModelIdForDraft: String get() = resolveEffectiveModelId(draft.model)

    val isOrchestratorActive: Boolean get() = isOrchestratorModel(draft.model)

    val resolvedOrchestratorDefaults: OrchestratorConfig? get() {
        if (!isOrchestratorActive) return null
        val purp = purpose
        val sameProvider = draft.provider.isEmpty() || draft.provider == purp?.effectiveResolved?.provider
        val sameModel = sameProvider && draft.model.isBlank() &&
            (purp?.override?.orchestrator?.normalized() == null)
        val inherited = if (sameModel) {
            purp?.effectiveResolved?.orchestrator ?: purp?.effective?.orchestrator
        } else null
        val useLocalDefault = (sameProvider || draft.provider.isNotEmpty()) && draft.model.isBlank()
        val localDefault = modelList?.localDefault?.takeIf { useLocalDefault }
        return OrchestratorModelLogic.resolveRoleDefaults(
            modelId = activeModelIdForDraft,
            models = modelList?.models.orEmpty(),
            inherited = inherited,
            localDefault = localDefault,
        )
    }

    val orchestratorProblem: Boolean get() =
        isOrchestratorActive && OrchestratorModelLogic.hasProblems(draft.orchestrator, modelList?.models.orEmpty())

    fun isOrchestratorModel(modelId: String): Boolean {
        val purp = purpose ?: return false
        if (!isAgyProvider(provider) || purp.kind == "plugin" || !purp.supports("model")) return false
        val effectiveId = resolveEffectiveModelId(modelId)
        val row = findAgentModel(effectiveId, modelList?.models.orEmpty())
        return OrchestratorModelLogic.isOrchestratorModelId(effectiveId) ||
            OrchestratorModelLogic.isOrchestratorModelRow(row)
    }

    /** Coordinated model + effort binding state for effort-suffixed variant folding (mirrors Web `launcherBindingState`). */
    val launcherBinding: LauncherBindingState get() {
        val purp = purpose
        val sameProvider = draft.provider.isEmpty() || draft.provider == purp?.effectiveResolved?.provider ||
            draft.provider == purp?.effective?.provider
        val followedModel = if (sameProvider) {
            purp?.effectiveResolved?.model?.takeIf(String::isNotBlank)
                ?: purp?.effective?.model?.takeIf(String::isNotBlank)
                ?: provider?.model.orEmpty()
        } else {
            provider?.model.orEmpty()
        }
        val followedEffort = if (sameProvider && purp?.override?.effort.isNullOrBlank()) {
            purp?.effectiveResolved?.effort?.takeIf(String::isNotBlank)
                ?: purp?.effective?.effort?.takeIf(String::isNotBlank)
                ?: ""
        } else ""
        return ModelVariantGroups.launcherBindingState(
            models = modelList?.models.orEmpty(),
            model = draft.model,
            effort = draft.effort,
            followedModel = followedModel,
            followedEffort = followedEffort,
            allowed = ModelProfileRules.EFFORT_LEVELS,
            effortRule = modelList?.effortRule,
        )
    }

    fun draftPickingModel(nextModel: String): ModelConfigurationDraft {
        val nextIsOrch = isOrchestratorModel(nextModel)
        if (nextIsOrch) {
            return draft.copy(model = nextModel, effort = "", orchestrator = draft.orchestrator)
        }
        if (nextModel.isBlank()) {
            return draft.copy(model = "", orchestrator = null)
        }
        val patch = launcherBinding.pickModel(nextModel)
        return draft.copy(
            model = patch.model ?: nextModel,
            effort = patch.effort ?: draft.effort,
            orchestrator = null,
        )
    }

    fun draftPickingEffort(nextEffort: String): ModelConfigurationDraft {
        val patch = launcherBinding.pickEffort(nextEffort)
        return draft.copy(
            model = patch.model ?: draft.model,
            effort = patch.effort ?: draft.effort,
        )
    }

    private fun resolveEffectiveModelId(modelId: String): String {
        val explicit = modelId.trim()
        if (explicit.isNotEmpty()) return explicit
        val purp = purpose
        val resolvedSameProvider = draft.provider.isEmpty() || draft.provider == purp?.effectiveResolved?.provider
        val effSameProvider = draft.provider.isEmpty() || draft.provider == purp?.effective?.provider
        val followed = (if (resolvedSameProvider) purp?.effectiveResolved?.model else null)?.takeIf(String::isNotBlank)
            ?: (if (effSameProvider) purp?.effective?.model else null)?.takeIf(String::isNotBlank)
        if (!followed.isNullOrEmpty()) return followed
        modelList?.localDefault?.model?.trim()?.takeIf(String::isNotEmpty)?.let { return it }
        modelList?.models?.firstOrNull { it.isDefault }?.id?.trim()?.takeIf(String::isNotEmpty)?.let { return it }
        return provider?.model?.trim().orEmpty()
    }

    /** The launcher or Direct API provider whose model list "Model" picks from; "": an extension's, unmanaged, none. */
    val listProvider: String get() = provider?.takeIf {
        (it.kind == "launcher" || (it.kind == "api" && it.id.startsWith("launcher."))) &&
            purpose?.kind != "plugin" && purpose?.supports("model") == true
    }?.id.orEmpty()
    /** The list for [listProvider] once it is in (the state may still hold another provider's). */
    val modelList: ProviderModels? get() = models.list?.takeIf { models.provider == listProvider && listProvider.isNotEmpty() }
    /** "Model" is a pick from the list (or one coming); otherwise the plain field (an older hub, a failure, no list). */
    val picksModel: Boolean get() = listProvider.isNotEmpty() && models.provider == listProvider &&
        (modelList?.models?.isNotEmpty() == true || (models.loading && !models.loaded))

    /** What an empty "Model" runs: the model inherited while the provider is too, else the CLI/provider default. */
    val defaultModelDetail: String? get() {
        val resolved = purpose?.effectiveResolved
        if (resolved != null && draft.provider.isEmpty() && purpose?.override?.model.isNullOrBlank()) {
            resolvedModelDisplay(resolved)?.let { return it }
        }
        val inherited = purpose?.effective?.model?.takeIf { draft.provider.isEmpty() && purpose?.override?.model.isNullOrBlank() && it.isNotBlank() }
        if (inherited != null) return inherited
        localCliModelDisplay(modelList?.localDefault)?.let { return it }
        val default = modelList?.models?.firstOrNull { it.isDefault } ?: return null
        return default.resolved?.takeIf { it.isNotBlank() } ?: default.label
    }
}

internal sealed interface ProviderModelLoadResult {
    data class Ok(val list: ProviderModels?) : ProviderModelLoadResult
    data class Failed(val error: UiText) : ProviderModelLoadResult
}

internal suspend fun loadSavedOrLauncherModels(
    providerId: String,
    isApiProvider: Boolean,
    modelsApi: ModelConfiguration?,
    providersApi: ProviderSetup?,
    machineId: String?,
    refresh: Boolean,
): ProviderModelLoadResult {
    return if (isApiProvider) {
        if (providersApi == null) return ProviderModelLoadResult.Ok(null)
        val result = try {
            providersApi.discover(ProviderProbe(name = providerId.removePrefix("launcher.")))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: UnsupportedOperationException) {
            return ProviderModelLoadResult.Ok(null)
        } catch (error: Exception) {
            return ProviderModelLoadResult.Failed(failureReasonText(error))
        }
        val mapped = result.models.map { preset ->
            AgentModel(
                id = preset.id,
                name = preset.name.orEmpty(),
                efforts = preset.efforts.orEmpty(),
                defaultEffort = preset.defaultEffort,
            )
        }
        val error = result.error?.takeIf(String::isNotBlank)
        if (mapped.isEmpty() && error != null) {
            ProviderModelLoadResult.Failed(UiText.Plain(error))
        } else {
            ProviderModelLoadResult.Ok(ProviderModels(agent = "api", models = mapped))
        }
    } else {
        if (modelsApi == null) return ProviderModelLoadResult.Ok(null)
        try {
            ProviderModelLoadResult.Ok(modelsApi.providerModels(providerId, refresh, machineId))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            ProviderModelLoadResult.Failed(failureReasonText(error))
        }
    }
}

/** One purpose's edit; a conflict never overwrites another device's change, and the draft survives it. */
internal class ModelPurposeModel(
    private val api: ModelConfiguration,
    private val id: String,
    private val providers: ProviderSetup? = null,
) {
    private val mutable = MutableStateFlow(ModelPurposeState())
    val state = mutable.asStateFlow()

    suspend fun load() {
        if (state.value.busy) return
        mutable.update { it.copy(busy = true, error = null) }
        try {
            val detail = api.purpose(id)
            mutable.update { it.copy(detail = detail, draft = ModelConfigurationDraft.from(detail.purpose), conflict = false) }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(error = ResText.of(R.string.settings_src_read_failed, failureReasonText(error))) } }
        finally { mutable.update { it.copy(busy = false) } }
    }

    fun edit(draft: ModelConfigurationDraft) = mutable.update { if (it.busy) it else it.copy(draft = draft) }

    /**
     * A provider was just added ("New model provider" from the provider sheet): the providers are read again, the edit kept, and
     * the new one picked when this use can take it.
     */
    suspend fun providerAdded(providerId: String) {
        if (state.value.busy) return
        mutable.update { it.copy(busy = true, error = null) }
        try {
            val detail = api.purpose(id)
            mutable.update { s ->
                val usable = detail.purpose.providersFrom(detail.providers).any { it.id == providerId }
                val oldPolicyEdited = s.candidateChanged
                val conflict = s.conflict || oldPolicyEdited && s.purpose?.revision != detail.purpose.revision
                val refreshed = if (oldPolicyEdited) s.draft else s.draft.copy(candidates = detail.purpose.extensionCandidates()?.draft())
                s.copy(detail = detail, draft = if (usable) refreshed.choosingProvider(providerId) else refreshed,
                    conflict = conflict, error = if (conflict) ResText.of(R.string.settings_src_model_conflict) else s.error)
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(error = ResText.of(R.string.settings_src_read_failed, failureReasonText(error))) } }
        finally { mutable.update { it.copy(busy = false) } }
    }

    /** The model list of [ModelPurposeState.listProvider] (again with [refresh]); a provider without one clears it. */
    suspend fun loadModels(refresh: Boolean = false) {
        val provider = state.value.listProvider
        val isApi = state.value.provider?.kind == "api"
        val current = state.value.models
        if (provider.isEmpty()) { mutable.update { it.copy(models = ProviderModelsState()) }; return }
        if (!refresh && current.provider == provider && (current.loaded || current.loading)) return
        mutable.update { it.copy(models = ProviderModelsState(provider, list = current.list.takeIf { refresh && current.provider == provider }, loading = true, loaded = refresh && current.loaded)) }
        when (val outcome = loadSavedOrLauncherModels(provider, isApi, api, providers, state.value.purpose?.machineId, refresh)) {
            is ProviderModelLoadResult.Ok -> mutable.update {
                if (it.models.provider != provider) it else it.copy(models = it.models.copy(list = outcome.list, loading = false, loaded = true, error = null))
            }
            is ProviderModelLoadResult.Failed -> mutable.update {
                if (it.models.provider != provider) it else it.copy(models = it.models.copy(loading = false, error = outcome.error))
            }
        }
    }

    /** The notice to show when the hub took it ([restore]: every override of this purpose cleared); null otherwise. */
    suspend fun save(restore: Boolean = false): ResText? {
        val current = state.value
        val purpose = current.purpose ?: return null
        if (current.busy || current.conflict || (!restore && (current.invalidModelDraft || current.orchestratorProblem)) || current.candidateChanged && (restore || current.candidateProblem != null)) return null
        val canonicalDraft = current.launcherBinding.legacy?.let { patch ->
            current.draft.copy(
                model = patch.model ?: current.draft.model,
                effort = patch.effort ?: current.draft.effort,
            )
        } ?: current.draft
        val draftToSave = when {
            restore -> ModelConfigurationDraft.Restore
            current.isOrchestratorActive -> canonicalDraft.copy(
                effort = "",
                orchestrator = OrchestratorModelLogic.normalize(canonicalDraft.orchestrator),
            )
            else -> canonicalDraft.copy(orchestrator = null)
        }
        mutable.update { it.copy(busy = true, error = null) }
        return try {
            when (val result = api.save(purpose, draftToSave)) {
                is ModelPurposeSave.Saved -> {
                    mutable.update { it.copy(detail = result.detail, draft = ModelConfigurationDraft.from(result.detail.purpose)) }
                    ResText.of(if (restore) R.string.settings_src_model_restored else R.string.settings_src_model_saved)
                }
                ModelPurposeSave.Conflict -> {
                    mutable.update { it.copy(conflict = true, error = ResText.of(R.string.settings_src_model_conflict)) }
                    null
                }
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(error = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }; null }
        finally { mutable.update { it.copy(busy = false) } }
    }
}
