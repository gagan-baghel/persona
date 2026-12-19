package persona.android.assist

import java.util.Locale
import persona.core.contracts.ModelNames
import persona.core.contracts.ModelPick
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.DigitalAssistantModelCatalog
import persona.core.contracts.api.DigitalAssistantModelChoice
import persona.core.contracts.api.DigitalAssistantModelGroup
import persona.core.contracts.api.DigitalAssistantModelOption
import persona.core.contracts.api.LauncherModels
import persona.core.domain.lines.ModelChanges
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic

internal const val ASSIST_MODEL_SEARCH_THRESHOLD = 8
internal const val MAX_ASSIST_RECENT_MODELS = 3

/** Key identifying a concrete model row within a launcher's catalog for effort metadata lookup. */
internal data class AssistModelMetaKey(
    val launcher: String,
    val modelId: String,
)

/**
 * Per-model thinking effort capabilities extracted from the Hub's [LauncherModels] response.
 * Kept local to `:app` so the overlay picker can expose thinking efforts without modifying core
 * headless contracts.
 */
internal data class AssistModelEffortSpec(
    val efforts: List<String> = emptyList(),
    val defaultEffort: String? = null,
    val effortModels: Map<String, String> = emptyMap(),
    val aliases: List<String> = emptyList(),
    val explicitNoEfforts: Boolean = false,
)

/** Loaded overlay model catalog paired with per-model thinking effort metadata from the Hub. */
internal data class AssistOverlayModelCatalogPayload(
    val catalog: DigitalAssistantModelCatalog,
    val effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = emptyMap(),
)

/** One logical selectable model row inside the overlay model picker (after sibling variant folding). */
internal data class AssistPickerModelItem(
    val key: String,
    val launcher: String,
    val launcherTitle: String,
    val primaryPick: ModelPick,
    val displayName: String,
    val providerTag: String?,
    val description: String?,
    val rawModelId: String,
    val efforts: List<String>,
    val defaultEffort: String?,
    val foldedVariants: Boolean,
    val effortToPick: Map<String, ModelPick>,
    val defaultUnsetPick: ModelPick?,
    val memberModelIds: Set<String>,
    val searchTokens: String,
) {
    val supportsThinkingEffort: Boolean get() = efforts.size > 1

    fun matchesChoice(choice: DigitalAssistantModelChoice): Boolean {
        val pick = choice.pick ?: return false
        if (pick.launcher != launcher) return false
        if (pick == primaryPick) return true
        val model = pick.model?.trim()?.lowercase(Locale.ROOT).orEmpty()
        if (model.isEmpty()) return rawModelId.isEmpty()
        return model in memberModelIds
    }

    fun toDefaultChoice(): DigitalAssistantModelChoice = DigitalAssistantModelChoice(
        pick = if (efforts.isEmpty() && foldedVariants) primaryPick.copy(effort = null) else primaryPick,
        modelLabel = displayName,
        launcherLabel = launcherTitle,
    )

    /**
     * Resolves a [DigitalAssistantModelChoice] for the requested thinking [effort] (or `null` for
     * model default). Returns `null` if this model does not support thinking effort selection or if
     * [effort] is not among its supported [efforts], ensuring unsupported values are never sent.
     */
    fun choiceForEffort(effort: String?): DigitalAssistantModelChoice? {
        if (!supportsThinkingEffort) return null
        val normalized = effort?.trim()?.takeIf(String::isNotEmpty)?.let(ModelPanel::normalizeEffort)
        val resolvedPick = if (normalized == null) {
            if (foldedVariants) {
                defaultEffort?.let(effortToPick::get) ?: primaryPick
            } else {
                defaultUnsetPick ?: primaryPick.copy(effort = null)
            }
        } else {
            if (normalized !in efforts) return null
            effortToPick[normalized] ?: primaryPick.copy(effort = normalized)
        }
        return DigitalAssistantModelChoice(
            pick = resolvedPick,
            modelLabel = displayName,
            launcherLabel = launcherTitle,
        )
    }

    /** Returns the currently active effort level when [choice] matches this model, or `null` for Default. */
    fun activeEffortFor(choice: DigitalAssistantModelChoice): String? {
        if (!supportsThinkingEffort || !matchesChoice(choice)) return null
        val explicit = ModelPanel.normalizeEffort(choice.pick?.effort)
        if (explicit != null && explicit in efforts) return explicit
        if (foldedVariants) {
            val selectedModel = choice.pick?.model?.trim().orEmpty()
            effortToPick.entries.firstOrNull { (_, pick) ->
                pick.model.equals(selectedModel, ignoreCase = true)
            }?.key?.let { return it }
            return defaultEffort
        }
        return null
    }
}

/** One launcher section inside the overlay model picker. */
internal data class AssistPickerLauncherGroup(
    val launcher: String,
    val title: String,
    val items: List<AssistPickerModelItem>,
)

/** One recently chosen model that is still available in the active Hub catalog. */
internal data class AssistPickerRecentEntry(
    val choice: DigitalAssistantModelChoice,
    val item: AssistPickerModelItem,
    val effort: String?,
)

private val PREVIEW_DATE_SUFFIX_REGEX = Regex("""-(?:preview|exp)(?:-\d{2}-\d{2})?$""", RegexOption.IGNORE_CASE)
private val CLAUDE_TIER_PREFIX_REGEX = Regex("""^claude\s+(opus|sonnet|haiku|fable)\b""", RegexOption.IGNORE_CASE)
private val IGNORED_PROVIDER_PREFIXES = setOf("models")

/**
 * Extracts per-model thinking effort capabilities from the Hub's launcher model responses.
 * Orchestrator models and launchers declaring `effort_rule == "none"` or empty `efforts` are
 * explicitly marked effort-free so unsupported effort values are never shown or sent.
 */
internal fun buildAssistModelEffortCatalog(
    launchers: List<AgentLauncher>,
    modelsByLauncher: Map<String, LauncherModels?>,
): Map<AssistModelMetaKey, AssistModelEffortSpec> {
    val out = LinkedHashMap<AssistModelMetaKey, AssistModelEffortSpec>()
    for (launcher in launchers) {
        val launcherName = launcher.name.trim()
        if (launcherName.isEmpty()) continue
        val info = modelsByLauncher[launcherName] ?: continue
        if (!info.locked.isNullOrBlank()) continue
        val noEffortsForLauncher = info.effortRule.equals("none", ignoreCase = true)
        for (model in info.models) {
            val id = model.id.trim()
            if (id.isEmpty()) continue
            val key = AssistModelMetaKey(launcherName, id)
            if (noEffortsForLauncher ||
                OrchestratorModelLogic.isOrchestratorModelRow(model) ||
                OrchestratorModelLogic.isOrchestratorModelId(id)
            ) {
                out[key] = AssistModelEffortSpec(
                    efforts = emptyList(),
                    defaultEffort = null,
                    aliases = model.aliases,
                    explicitNoEfforts = true,
                )
                continue
            }
            val efforts = model.selectableEfforts
                .mapNotNull(ModelPanel::normalizeEffort)
                .distinct()
            val effortModels = buildMap {
                for (level in efforts) {
                    val mapped = model.modelForEffort(level).trim()
                    if (mapped.isNotEmpty() && mapped != id) {
                        put(level, mapped)
                    }
                }
            }
            val defaultEffort = ModelPanel.normalizeEffort(model.defaultEffort)?.takeIf { it in efforts }
            out[key] = AssistModelEffortSpec(
                efforts = efforts,
                defaultEffort = defaultEffort,
                effortModels = effortModels,
                aliases = model.aliases,
                explicitNoEfforts = efforts.isEmpty(),
            )
        }
    }
    return out
}

/**
 * Builds the overlay picker's launcher groups:
 * - Folds sibling effort-suffixed model variants (e.g. `gemini-4-neon-low/medium/high/xhigh`) into
 *   a single logical row linked to the thinking effort selector.
 * - Formats friendly display names consistent with the bottom pill and extracts lightweight
 *   provider prefix tags (e.g. `google-ai-plan`, `opencode-go`).
 * - Attaches per-model supported thinking efforts from [effortSpecs] while strictly suppressing
 *   efforts for models that declare none.
 */
internal fun buildAssistPickerGroups(
    catalog: DigitalAssistantModelCatalog,
    effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = emptyMap(),
): List<AssistPickerLauncherGroup> = catalog.groups.mapNotNull { group ->
    val items = buildLauncherItems(group, effortSpecs)
    if (items.isEmpty()) return@mapNotNull null
    AssistPickerLauncherGroup(
        launcher = group.launcher,
        title = group.title,
        items = items,
    )
}

private fun buildLauncherItems(
    group: DigitalAssistantModelGroup,
    effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec>,
): List<AssistPickerModelItem> {
    if (group.options.isEmpty()) return emptyList()
    val grouped = ModelVariantGroups.groupVariants(group.options) { option ->
        variantBaseOf(option)
    }
    return grouped.map { siblings ->
        if (siblings.size > 1) {
            buildFoldedItem(group, siblings, effortSpecs)
        } else {
            buildStandaloneItem(group, siblings.first(), effortSpecs)
        }
    }
}

private fun variantBaseOf(option: DigitalAssistantModelOption): String? {
    val modelId = option.pick.model?.trim().orEmpty()
    if (modelId.isEmpty() || OrchestratorModelLogic.isOrchestratorModelId(modelId)) return null
    ModelVariantGroups.effortVariantBase(modelId, option.pick.effort)?.let { return it }
    val split = ModelVariantGroups.splitAgyEffortVariant(modelId) ?: return null
    return "${split.base}${split.window}"
}

private fun siblingEffortOf(option: DigitalAssistantModelOption): String? {
    val modelId = option.pick.model?.trim().orEmpty()
    val declared = ModelPanel.normalizeEffort(option.pick.effort)
    if (declared != null && ModelVariantGroups.effortVariantBase(modelId, declared) != null) {
        return declared
    }
    return ModelVariantGroups.splitAgyEffortVariant(modelId)?.effort
}

private fun buildFoldedItem(
    group: DigitalAssistantModelGroup,
    siblings: List<DigitalAssistantModelOption>,
    effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec>,
): AssistPickerModelItem {
    val base = variantBaseOf(siblings.first()) ?: siblings.first().pick.model.orEmpty()
    val byLevel = LinkedHashMap<String, DigitalAssistantModelOption>()
    for (sibling in siblings) {
        val level = siblingEffortOf(sibling) ?: continue
        byLevel.putIfAbsent(level, sibling)
    }
    val orderedLevels = byLevel.keys.sortedBy(ModelVariantGroups::levelRank)
    val recommended = ModelVariantGroups.defaultVariant(siblings, ::siblingEffortOf)
    val defaultEffort = siblingEffortOf(recommended)?.takeIf { it in orderedLevels } ?: orderedLevels.firstOrNull()
    val commonRawName = ModelVariantGroups.variantName(
        siblings.map { it.modelLabel.ifBlank { it.pick.model.orEmpty() } },
        base,
    )
    val displayName = formatFriendlyAssistModelName(
        rawLabel = commonRawName,
        rawModelId = base,
        stripEffortQualifier = true,
    ).ifBlank { group.title }
    val providerTag = extractAssistModelProviderTag(
        rawModelId = base,
        rawLabel = commonRawName,
        launcher = group.launcher,
        launcherTitle = group.title,
    )
    val effortToPick = LinkedHashMap<String, ModelPick>()
    for (level in orderedLevels) {
        val opt = byLevel[level] ?: continue
        effortToPick[level] = opt.pick.copy(effort = level)
    }
    val primaryPick = defaultEffort?.let(effortToPick::get) ?: recommended.pick
    val memberIds = buildSet {
        add(base.trim().lowercase(Locale.ROOT))
        for (sibling in siblings) {
            sibling.pick.model?.trim()?.takeIf(String::isNotEmpty)?.let { id ->
                add(id.lowercase(Locale.ROOT))
                effortSpecs[AssistModelMetaKey(group.launcher, id)]?.aliases?.forEach { alias ->
                    alias.trim().takeIf(String::isNotEmpty)?.let { add(it.lowercase(Locale.ROOT)) }
                }
            }
        }
    }
    val description = recommended.description
        ?: siblings.firstNotNullOfOrNull { it.description }
    return AssistPickerModelItem(
        key = "${group.launcher}:$base",
        launcher = group.launcher,
        launcherTitle = group.title,
        primaryPick = primaryPick,
        displayName = displayName,
        providerTag = providerTag,
        description = description,
        rawModelId = base,
        efforts = orderedLevels,
        defaultEffort = defaultEffort,
        foldedVariants = true,
        effortToPick = effortToPick,
        defaultUnsetPick = null,
        memberModelIds = memberIds,
        searchTokens = buildSearchTokens(
            displayName = displayName,
            providerTag = providerTag,
            rawModelId = base,
            memberIds = memberIds,
            launcher = group.launcher,
            launcherTitle = group.title,
            description = description,
        ),
    )
}

private fun buildStandaloneItem(
    group: DigitalAssistantModelGroup,
    option: DigitalAssistantModelOption,
    effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec>,
): AssistPickerModelItem {
    val modelId = option.pick.model?.trim().orEmpty()
    val meta = if (modelId.isNotEmpty()) {
        effortSpecs[AssistModelMetaKey(group.launcher, modelId)]
    } else {
        null
    }
    val supportedEfforts = when {
        meta == null -> emptyList()
        meta.explicitNoEfforts -> emptyList()
        meta.efforts.size > 1 -> meta.efforts
        else -> emptyList()
    }
    val effortToPick = if (supportedEfforts.size > 1) {
        supportedEfforts.associateWith { level ->
            val concreteModel = meta?.effortModels?.get(level)?.takeIf(String::isNotBlank) ?: option.pick.model
            option.pick.copy(model = concreteModel, effort = level)
        }
    } else {
        emptyMap()
    }
    val defaultEffort = meta?.defaultEffort?.takeIf { it in supportedEfforts }
    val primaryPick = when {
        meta?.explicitNoEfforts == true -> option.pick.copy(effort = null)
        supportedEfforts.size > 1 -> {
            val currentEffort = ModelPanel.normalizeEffort(option.pick.effort)
            when {
                currentEffort != null && currentEffort in supportedEfforts -> effortToPick[currentEffort] ?: option.pick.copy(effort = currentEffort)
                defaultEffort != null -> effortToPick[defaultEffort] ?: option.pick.copy(effort = defaultEffort)
                else -> option.pick.copy(effort = null)
            }
        }
        else -> option.pick
    }
    val displayName = formatFriendlyAssistModelName(
        rawLabel = option.modelLabel.ifBlank { group.title },
        rawModelId = modelId.ifEmpty { null },
        stripEffortQualifier = supportedEfforts.size > 1,
    ).ifBlank { group.title }
    val providerTag = extractAssistModelProviderTag(
        rawModelId = modelId.ifEmpty { null },
        rawLabel = option.modelLabel,
        launcher = group.launcher,
        launcherTitle = group.title,
    )
    val memberIds = buildSet {
        if (modelId.isNotEmpty()) add(modelId.lowercase(Locale.ROOT))
        meta?.aliases?.forEach { alias ->
            alias.trim().takeIf(String::isNotEmpty)?.let { add(it.lowercase(Locale.ROOT)) }
        }
        meta?.effortModels?.values?.forEach { mapped ->
            mapped.trim().takeIf(String::isNotEmpty)?.let { add(it.lowercase(Locale.ROOT)) }
        }
    }
    return AssistPickerModelItem(
        key = "${group.launcher}:$modelId",
        launcher = group.launcher,
        launcherTitle = group.title,
        primaryPick = primaryPick,
        displayName = displayName,
        providerTag = providerTag,
        description = option.description,
        rawModelId = modelId,
        efforts = supportedEfforts,
        defaultEffort = defaultEffort,
        foldedVariants = false,
        effortToPick = effortToPick,
        defaultUnsetPick = if (supportedEfforts.size > 1) option.pick.copy(effort = null) else null,
        memberModelIds = memberIds,
        searchTokens = buildSearchTokens(
            displayName = displayName,
            providerTag = providerTag,
            rawModelId = modelId,
            memberIds = memberIds,
            launcher = group.launcher,
            launcherTitle = group.title,
            description = option.description,
        ),
    )
}

private fun buildSearchTokens(
    displayName: String,
    providerTag: String?,
    rawModelId: String,
    memberIds: Set<String>,
    launcher: String,
    launcherTitle: String,
    description: String?,
): String = buildList {
    add(displayName)
    providerTag?.let(::add)
    if (rawModelId.isNotBlank()) add(rawModelId)
    addAll(memberIds)
    add(launcher)
    add(launcherTitle)
    description?.takeIf(String::isNotBlank)?.let(::add)
}.joinToString(" ").lowercase(Locale.ROOT)

/** Filters [groups] by optional [selectedLauncher] and whitespace-separated search [query] terms. */
internal fun filterAssistPickerGroups(
    groups: List<AssistPickerLauncherGroup>,
    selectedLauncher: String?,
    query: String,
): List<AssistPickerLauncherGroup> {
    val activeLauncher = selectedLauncher?.takeIf { id -> groups.any { it.launcher == id } }
    val scoped = if (activeLauncher != null) {
        groups.filter { it.launcher == activeLauncher }
    } else {
        groups
    }
    val terms = query.trim().lowercase(Locale.ROOT).split(Regex("\\s+")).filter(String::isNotEmpty)
    if (terms.isEmpty()) return scoped
    return scoped.mapNotNull { group ->
        val matched = group.items.filter { item ->
            terms.all { term -> item.searchTokens.contains(term) }
        }
        if (matched.isEmpty()) null else group.copy(items = matched)
    }
}

/**
 * Resolves up to [maxCount] recently used choices against the currently available [groups],
 * discarding unavailable models and stripping any effort level no longer supported by the model.
 */
internal fun resolveRecentAssistPickerEntries(
    recentChoices: List<DigitalAssistantModelChoice>,
    groups: List<AssistPickerLauncherGroup>,
    maxCount: Int = MAX_ASSIST_RECENT_MODELS,
): List<AssistPickerRecentEntry> {
    if (recentChoices.isEmpty() || groups.isEmpty() || maxCount <= 0) return emptyList()
    val allItems = groups.flatMap { it.items }
    val seenKeys = HashSet<String>()
    val result = mutableListOf<AssistPickerRecentEntry>()
    for (recent in recentChoices) {
        if (recent.isDefault) continue
        val item = allItems.firstOrNull { it.matchesChoice(recent) } ?: continue
        if (!seenKeys.add(item.key)) continue
        val effort = item.activeEffortFor(recent)
        val sanitizedChoice = if (item.supportsThinkingEffort) {
            item.choiceForEffort(effort) ?: item.toDefaultChoice()
        } else {
            item.toDefaultChoice()
        }
        result += AssistPickerRecentEntry(
            choice = sanitizedChoice,
            item = item,
            effort = effort,
        )
        if (result.size >= maxCount) break
    }
    return result
}

/** Stable deduplication key for recent overlay model persistence (groups sibling effort variants together). */
internal fun assistRecentDedupeKey(choice: DigitalAssistantModelChoice): String? {
    val pick = choice.pick ?: return null
    val launcher = pick.launcher.trim().lowercase(Locale.ROOT)
    if (launcher.isEmpty()) return null
    val rawModel = pick.model?.trim().orEmpty()
    val logicalModel = if (rawModel.isNotEmpty() && !OrchestratorModelLogic.isOrchestratorModelId(rawModel)) {
        ModelVariantGroups.effortVariantBase(rawModel, pick.effort)
            ?: ModelVariantGroups.splitAgyEffortVariant(rawModel)?.let { "${it.base}${it.window}" }
            ?: rawModel
    } else {
        rawModel
    }
    return "$launcher::${logicalModel.lowercase(Locale.ROOT)}"
}

/**
 * Extracts a concise provider/gateway prefix tag (e.g. `google-ai-plan`, `opencode-go`, `openai`)
 * from a slash-qualified model ID, omitting generic `models/` path prefixes and names that merely
 * duplicate the launcher title.
 */
internal fun extractAssistModelProviderTag(
    rawModelId: String?,
    rawLabel: String?,
    launcher: String,
    launcherTitle: String,
): String? {
    val candidate = rawModelId?.trim()?.takeIf { it.contains('/') }
        ?: rawLabel?.trim()?.takeIf { !it.contains(' ') && it.contains('/') }
        ?: return null
    val prefix = candidate.substringBefore('/').trim()
    if (prefix.isEmpty()) return null
    val lower = prefix.lowercase(Locale.ROOT)
    if (lower in IGNORED_PROVIDER_PREFIXES) return null
    if (prefix.equals(launcher.trim(), ignoreCase = true) ||
        prefix.equals(launcherTitle.trim(), ignoreCase = true)
    ) {
        return null
    }
    return prefix
}

/**
 * Formats a friendly, human-readable model display name consistent with the overlay bottom pill:
 * - Converts raw provider-prefixed or kebab-case IDs (e.g. `google-ai-plan/gemini-4-neon` ->
 *   `Gemini 4 Neon`, `opencode-go/kimi-k2.5` -> `Kimi K2.5`, `openai/gpt-5.3-codex-20260401` ->
 *   `GPT-5.3 Codex`, `models/gemini-2.5-pro-preview-06-05` -> `Gemini 2.5 Pro`).
 * - Strips redundant leading `Claude ` before `Opus`/`Sonnet`/`Haiku`/`Fable`.
 * - Optionally strips trailing effort qualifiers like `(High)` when folded with the effort selector.
 */
internal fun formatFriendlyAssistModelName(
    rawLabel: String,
    rawModelId: String? = null,
    stripEffortQualifier: Boolean = false,
): String {
    val source = rawLabel.trim().ifBlank { rawModelId?.trim().orEmpty() }
    if (source.isEmpty()) return ""

    val looksLikeRawId = !source.contains(' ') && (source.contains('-') || source.contains('/') || source.contains('@'))
    var formatted = if (looksLikeRawId) {
        val bare = ModelChanges.bareModel(source).replace(PREVIEW_DATE_SUFFIX_REGEX, "")
        val fromNames = ModelNames.display(bare)
        if (fromNames.isNotBlank()) fromNames else ModelChanges.replyModelName(bare)
    } else {
        ModelNames.withoutContextQualifier(source).first
    }

    if (stripEffortQualifier) {
        formatted = ModelVariantGroups.withoutEffortQualifier(formatted)
    }
    if (CLAUDE_TIER_PREFIX_REGEX.containsMatchIn(formatted)) {
        formatted = formatted.replaceFirst(Regex("""^claude\s+""", RegexOption.IGNORE_CASE), "")
    }
    return formatted.trim()
}
