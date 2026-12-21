package persona.core.domain.models

import persona.core.contracts.ModelNames
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.modelName
import java.util.Locale

/** Parsed components of a concrete Antigravity effort-variant model ID (e.g. `gemini-4-neon-xhigh[1m]`). */
data class EffortVariantParts(
    val base: String,
    val effort: String,
    val window: String,
)

/** One selectable thinking-effort level folded into a single [PanelModel] row. */
data class EffortVariantLevel(
    val effort: String,
    val id: String,
)

/**
 * Effort-suffixed sibling models folded into one logical row (#12315, #14392, #14436; mirrors
 * `web/src/lib/model-panel.ts` `EffortVariants`).
 */
data class EffortVariants(
    /** The ID without its level suffix (preserving any `[1m]` marker): row key and override key. */
    val base: String,
    /** Each level and the concrete model ID that runs it, weakest first. */
    val levels: List<EffortVariantLevel>,
    /** Recommended default level: Medium when listed, else the first variant in catalog order. */
    val first: String,
)

/** Patch returned by [LauncherBindingState] when editing model or effort on a launcher binding form. */
data class LauncherBindingPatch(
    val model: String? = null,
    val effort: String? = null,
)

/**
 * Coordinated model + effort form state for settings, profiles, collaboration roles, and scheduled tasks
 * (mirrors `web/src/lib/launcher-model-binding.ts` `launcherBindingState`).
 */
data class LauncherBindingState(
    val model: String,
    val effectiveModel: String,
    val value: String,
    val defaultEffort: String?,
    val choices: List<String>,
    val folded: Boolean,
    val legacy: LauncherBindingPatch?,
    private val onPickModel: (String) -> LauncherBindingPatch,
    private val onPickEffort: (String) -> LauncherBindingPatch,
) {
    fun pickModel(next: String): LauncherBindingPatch = onPickModel(next)
    fun pickEffort(next: String): LauncherBindingPatch = onPickEffort(next)
}

/**
 * Pure domain helpers for folding sibling thinking-effort model variants, stripping effort qualifiers,
 * deduplicating pill/label display, and resolving canonical `(model, effort)` pairs.
 *
 * Mirrors `web/src/lib/model-variant-groups.ts`, `web/src/lib/launcher-models.ts`,
 * `web/src/lib/launcher-model-binding.ts`, and server `proto.ResolveEffortVariantModel`.
 */
object ModelVariantGroups {
    /** Concrete Antigravity effort levels encoded as model-ID suffixes (`proto.EffortLevels`). */
    val AGY_EFFORT_LEVELS: Set<String> = setOf("low", "medium", "high", "xhigh", "max")

    /** Weakest-to-strongest ordering across all supported effort words. */
    val EFFORT_ORDER: List<String> = listOf("minimal", "low", "medium", "high", "xhigh", "max", "ultra")

    private val emptyEffortTokens: Set<String> = setOf("", "off", "none")
    private val windowSuffixRegex = Regex("""\[1m]$""", RegexOption.IGNORE_CASE)
    private val effortQualifierRegex = Regex(
        "\\s*[(\uff08](?:minimal|low|medium|high|xhigh|max|ultra)[)\uff09](?=(?:\\s*[(\uff08\\[][^()\uff08\uff09\\[\\]]*[)\uff09\\]])*\\s*$)",
        RegexOption.IGNORE_CASE,
    )

    fun levelRank(effort: String): Int {
        val index = EFFORT_ORDER.indexOf(effort.trim().lowercase(Locale.ROOT))
        return if (index >= 0) index else EFFORT_ORDER.size
    }

    /**
     * Drops an effort qualifier in parentheses (e.g. `(Low)`, `(XHigh)`) from trailing qualifiers
     * while preserving context-window and other qualifiers (mirrors `withoutEffortQualifier`).
     */
    fun withoutEffortQualifier(name: String): String =
        name.replace(effortQualifierRegex, "").trimEnd().ifEmpty { name }

    /**
     * Splits a concrete Antigravity effort-variant model ID (preserving any trailing `[1m]` window marker)
     * into its base, effort suffix, and window marker. Returns `null` for non-variant and Orchestrator IDs.
     */
    fun splitAgyEffortVariant(id: String?): EffortVariantParts? {
        val trimmed = id?.trim().orEmpty()
        if (trimmed.isEmpty() || OrchestratorModelLogic.isOrchestratorModelId(trimmed)) return null
        val windowMatch = windowSuffixRegex.find(trimmed)
        val window = windowMatch?.value.orEmpty()
        val core = if (window.isNotEmpty()) trimmed.dropLast(window.length) else trimmed
        if (core.isEmpty() || OrchestratorModelLogic.isOrchestratorModelId(core)) return null
        val dash = core.lastIndexOf('-')
        if (dash <= 0) return null
        val effort = core.substring(dash + 1).lowercase(Locale.ROOT)
        if (effort !in AGY_EFFORT_LEVELS) return null
        return EffortVariantParts(base = core.substring(0, dash), effort = effort, window = window)
    }

    /**
     * Maps an effort-suffixed Antigravity model ID (e.g. `gemini-4-neon-medium` or `gemini-4-neon-medium[1m]`)
     * plus an explicit effort level (`xhigh`) to the concrete sibling variant ID (`gemini-4-neon-xhigh` /
     * `gemini-4-neon-xhigh[1m]`). Mirrors `proto.ResolveEffortVariantModel` and Web `resolveAgyEffortVariant`.
     */
    fun resolveAgyEffortVariant(model: String?, effort: String?): String? {
        val eff = effort?.trim()?.lowercase(Locale.ROOT)
        if (eff.isNullOrEmpty() || eff !in AGY_EFFORT_LEVELS) return null
        val parts = splitAgyEffortVariant(model) ?: return null
        return "${parts.base}-$eff${parts.window}"
    }

    /**
     * Returns the base model ID (preserving any trailing `[1m]` window marker) when [id] encodes [effort]
     * as its trailing `-<effort>` suffix. Never matches Orchestrator IDs.
     */
    fun effortVariantBase(id: String, effort: String?): String? {
        val eff = effort?.trim()?.lowercase(Locale.ROOT).orEmpty()
        if (eff.isEmpty()) return null
        val trimmed = id.trim()
        if (trimmed.isEmpty() || OrchestratorModelLogic.isOrchestratorModelId(trimmed)) return null
        val window = windowSuffixRegex.find(trimmed)?.value.orEmpty()
        val core = if (window.isNotEmpty()) trimmed.dropLast(window.length) else trimmed
        if (core.isEmpty() || OrchestratorModelLogic.isOrchestratorModelId(core)) return null
        val suffix = "-$eff"
        if (!core.lowercase(Locale.ROOT).endsWith(suffix) || core.length <= suffix.length) return null
        return core.dropLast(suffix.length) + window
    }

    /** Keeps catalog order, putting siblings with the same base ID at the position of their first variant. */
    fun <M> groupVariants(models: List<M>, baseOf: (M) -> String?): List<List<M>> {
        val groups = mutableListOf<MutableList<M>>()
        val byBase = HashMap<String, MutableList<M>>()
        for (model in models) {
            val base = baseOf(model)
            val key = base?.lowercase(Locale.ROOT)
            val existing = key?.let(byBase::get)
            if (existing != null) {
                existing.add(model)
            } else {
                val own = mutableListOf(model)
                groups.add(own)
                if (key != null) byBase[key] = own
            }
        }
        return groups
    }

    /**
     * Common display name for a folded variant group after stripping effort qualifiers.
     * Falls back to [base] when variant names disagree.
     */
    fun variantName(names: List<String>, base: String): String {
        if (names.isEmpty()) return base
        val plain = names.map(::withoutEffortQualifier)
        val first = plain.first()
        return if (plain.all { it == first }) first.ifEmpty { base } else base
    }

    /** Medium when listed, otherwise the first variant in catalog order. */
    fun <M> defaultVariant(models: List<M>, effortOf: (M) -> String?): M =
        models.firstOrNull { effortOf(it)?.trim()?.equals("medium", ignoreCase = true) == true } ?: models.first()

    /** The effort [target] stands for on [row] when it is one of the row's effort-suffixed mappings. */
    fun effortOfModel(row: AgentModel?, target: String?): String? {
        val want = target?.trim()?.lowercase(Locale.ROOT).orEmpty()
        if (row == null || want.isEmpty()) return null
        row.effortOptions?.firstOrNull { it.model?.trim()?.lowercase(Locale.ROOT) == want }?.id
            ?.takeIf(String::isNotBlank)
            ?.let { return it }
        row.effortModels?.entries?.firstOrNull { (_, id) -> id.trim().lowercase(Locale.ROOT) == want }?.key
            ?.takeIf(String::isNotBlank)
            ?.let { return it }
        return null
    }

    /**
     * Deduplicates a pill's model name against its displayed [effort] label (mirrors Web `ModelPill.tsx`
     * `pillDisplayName`): strips a trailing effort qualifier such as `(XHigh)`, and for Antigravity also strips
     * a trailing `-<effort>` ID suffix or space-separated effort word before the catalog arrives.
     */
    fun pillDisplayName(model: String?, effort: String?, engine: String?): String? {
        if (model.isNullOrBlank() || effort.isNullOrBlank()) return model
        val cleanEffort = effort.trim()
        if (engine.equals("agy", ignoreCase = true)) {
            val lowerModel = model.lowercase(Locale.ROOT)
            val lowerEffort = cleanEffort.lowercase(Locale.ROOT)
            val named = if (lowerModel.endsWith(" $lowerEffort") && model.length > lowerEffort.length + 1) {
                model.dropLast(lowerEffort.length + 1).trimEnd()
            } else null
            val base = effortVariantBase(model, cleanEffort) ?: named
            if (!base.isNullOrBlank()) return base
        }
        return withoutEffortQualifier(model)
    }

    /**
     * Extracts clean `(displayName, variantEffort)` for a model pill from a matched catalog [row] and [active] ID
     * (mirrors `web/src/lib/session-models.ts` `pillModel`).
     */
    fun pillModel(row: AgentModel?, active: String?, fallback: String? = active): Pair<String?, String?> {
        if (row == null) {
            return fallback?.takeIf(String::isNotEmpty)?.let(AgentModelPanel::modelLabel) to null
        }
        effortOfModel(row, active)?.let { variant ->
            return row.label to variant
        }
        val base = effortVariantBase(row.id, row.defaultEffort) ?: return row.label to null
        val rawName = row.name.trim().ifEmpty { row.id }
        val cleanName = if (rawName.equals(row.id, ignoreCase = true)) {
            AgentModelPanel.modelLabel(base)
        } else {
            ModelNames.withoutContextQualifier(withoutEffortQualifier(rawName)).first
        }
        return cleanName to row.defaultEffort?.trim()?.takeIf(String::isNotEmpty)
    }

    private fun agentVariantBase(model: AgentModel): String? =
        if (model.custom || model.id == AgentModelPanel.LAUNCHER_DEFAULT_MODEL_ID) null
        else effortVariantBase(model.id, model.defaultEffort)

    /** True when [model] is a folded multi-variant representative produced by [foldLauncherModels]. */
    fun isFoldedLauncherModel(model: AgentModel): Boolean {
        val base = model.resolved?.takeIf(String::isNotBlank) ?: return false
        return effortVariantBase(model.id, model.defaultEffort)?.equals(base, ignoreCase = true) == true &&
            model.aliases.size > 1
    }

    /**
     * Folds sibling effort-suffixed [AgentModel] rows into a single representative option per base model
     * while leaving standalone singletons, custom models, Orchestrator models, and non-variant catalogs untouched.
     * Mirrors `web/src/lib/launcher-model-binding.ts` `foldLauncherModels`.
     */
    fun foldLauncherModels(models: List<AgentModel>): List<AgentModel> =
        groupVariants(models, ::agentVariantBase).map { group ->
            if (group.size == 1) {
                group[0]
            } else {
                val rec = defaultVariant(group) { it.defaultEffort }
                val base = agentVariantBase(group[0])!!
                val strippedName = variantName(group.map { it.name.ifBlank { it.id } }, base)
                val aliases = group.flatMap { listOf(it.id) + it.aliases }.distinct()
                val efforts = group.mapNotNull { it.defaultEffort?.trim()?.takeIf(String::isNotEmpty) }
                    .distinct()
                    .sortedBy(::levelRank)
                AgentModel(
                    id = rec.id,
                    name = modelName(base, strippedName),
                    description = rec.description,
                    resolved = base,
                    aliases = aliases,
                    isDefault = group.any { it.isDefault },
                    efforts = efforts,
                    defaultEffort = rec.defaultEffort,
                    contextWindow = rec.contextWindow ?: group.firstNotNullOfOrNull { it.contextWindow },
                )
            }
        }

    /** Finds a row in [models] by exact ID, folded alias, or folded variant base ID. */
    fun exactModelMatch(models: List<AgentModel>, id: String): AgentModel? {
        val target = id.trim()
        if (target.isEmpty()) return null
        return models.firstOrNull { it.id.equals(target, ignoreCase = true) }
            ?: models.firstOrNull { it.aliases.any { a -> a.equals(target, ignoreCase = true) } }
            ?: models.firstOrNull { isFoldedLauncherModel(it) && it.resolved.equals(target, ignoreCase = true) }
    }

    /**
     * Clean display name for [selectedModelId] against [models]: returns the stripped base model name when
     * [selectedModelId] belongs to a folded multi-variant group (by variant ID or base ID), else the row's label.
     */
    fun foldedDisplayName(models: List<AgentModel>, selectedModelId: String?): String? {
        val target = selectedModelId?.trim().orEmpty()
        if (target.isEmpty()) return null
        val folded = foldLauncherModels(models)
        return exactModelMatch(folded, target)?.label
    }

    /**
     * Computes coordinated model + effort display state and pick patches for a launcher catalog.
     * Supports concrete variant IDs (`gemini-4-neon-xhigh`), legacy misaligned pairs (`gemini-4-neon-medium` + `xhigh`),
     * and base ID + effort pairs (`gemini-4-neon` + `xhigh`).
     * Mirrors `web/src/lib/launcher-model-binding.ts` `launcherBindingState`.
     */
    fun launcherBindingState(
        models: List<AgentModel>,
        model: String,
        effort: String,
        followedModel: String = "",
        followedEffort: String = "",
        allowed: List<String> = AgentModelPanel.CLAUDE_EFFORTS,
        allowUnknown: Boolean = true,
        keepEffortField: Boolean = false,
        preserveEmptyEffort: Boolean = false,
        effortRule: String? = null,
    ): LauncherBindingState {
        fun levelOf(m: AgentModel): String? = m.defaultEffort?.trim()?.takeIf(String::isNotEmpty)
        fun levelModel(group: List<AgentModel>, level: String?): AgentModel? {
            val target = level?.trim().orEmpty()
            if (target.isEmpty()) return null
            return group.firstOrNull { levelOf(it).equals(target, ignoreCase = true) }
        }
        fun recommended(group: List<AgentModel>): AgentModel = defaultVariant(group, ::levelOf)
        fun variantsOfBase(base: String?): List<AgentModel>? {
            val key = base?.trim()?.takeIf(String::isNotEmpty) ?: return null
            val siblings = models.filter { agentVariantBase(it)?.equals(key, ignoreCase = true) == true }
            return siblings.takeIf { it.size > 1 }
        }
        fun variantsOfModel(selected: AgentModel?): List<AgentModel>? =
            variantsOfBase(selected?.let(::agentVariantBase))
        fun listed(id: String): AgentModel? =
            models.firstOrNull { it.id.equals(id, ignoreCase = true) }
                ?: models.firstOrNull { it.aliases.any { a -> a.equals(id, ignoreCase = true) } }
                ?: models.firstOrNull { it.resolved.equals(id, ignoreCase = true) }
        fun asVariant(m: AgentModel) = LauncherBindingPatch(model = m.id, effort = "")

        val trimmedModel = model.trim()
        val trimmedEffort = effort.trim()
        val id = trimmedModel.ifEmpty { followedModel.trim() }

        val selected = if (id.isNotEmpty()) {
            listed(id)
        } else {
            models.firstOrNull { it.isDefault }
        }
        val variant = if (id.isEmpty() && !selected?.resolved.isNullOrBlank()) {
            listed(selected!!.resolved!!) ?: selected
        } else {
            selected
        }
        val variants = variantsOfModel(variant) ?: if (id.isNotEmpty()) variantsOfBase(id) else null
        val legacyChoice = variants?.let { levelModel(it, trimmedEffort) }
        val explicitVariant = if (trimmedModel.isNotEmpty() && variants != null) {
            legacyChoice ?: variant ?: recommended(variants)
        } else null
        val preferred = legacyChoice ?: explicitVariant
        val emptyEffort = trimmedEffort.lowercase(Locale.ROOT) in emptyEffortTokens
        val resolvedValue = explicitVariant?.let(::levelOf) ?: trimmedEffort

        val canonicalPatch: LauncherBindingPatch? = when {
            variants != null && trimmedModel.isNotEmpty() && variant == null && preferred != null -> {
                // Saved as a base ID (e.g. `gemini-4-neon` + `xhigh`): canonicalize to the concrete sibling ID.
                if (preserveEmptyEffort && emptyEffort) {
                    LauncherBindingPatch(model = preferred.id, effort = trimmedEffort)
                } else if (keepEffortField) {
                    LauncherBindingPatch(model = preferred.id, effort = levelOf(preferred).orEmpty())
                } else {
                    asVariant(preferred)
                }
            }
            variants != null && trimmedEffort.isNotEmpty() && !(preserveEmptyEffort && emptyEffort) -> {
                if (preferred != null) {
                    if (keepEffortField) {
                        LauncherBindingPatch(model = preferred.id, effort = levelOf(preferred).orEmpty())
                    } else {
                        asVariant(preferred)
                    }
                } else {
                    LauncherBindingPatch(model = "", effort = "")
                }
            }
            else -> null
        }

        val legacy = canonicalPatch?.takeUnless {
            it.model == trimmedModel && it.effort == trimmedEffort
        }
        val value = if (preserveEmptyEffort && emptyEffort) trimmedEffort else resolvedValue
        val defaultEffort = when {
            preserveEmptyEffort && emptyEffort -> null
            variants != null -> {
                val baseChoice = if (trimmedModel.isNotEmpty()) {
                    recommended(variants)
                } else {
                    levelModel(variants, followedEffort) ?: variant ?: recommended(variants)
                }
                levelOf(baseChoice)
            }
            else -> followedEffort.takeIf(String::isNotEmpty) ?: selected?.let(::levelOf)
        }
        val choices = when {
            effortRule == "none" -> emptyList()
            variants != null -> EFFORT_ORDER.filter { levelModel(variants, it) != null }
            selected != null && !selected.custom -> {
                val opts = selected.effortOptions
                if (opts != null) opts.map { it.id }
                else selected.efforts.filter { it in allowed }
            }
            effortRule == "listed" -> emptyList()
            allowUnknown -> allowed
            else -> emptyList()
        }
        val effectiveModel = legacy?.model?.takeIf(String::isNotEmpty)
            ?: id.takeIf(String::isNotEmpty)
            ?: selected?.resolved?.takeIf(String::isNotEmpty)
            ?: selected?.id?.takeUnless { it == AgentModelPanel.LAUNCHER_DEFAULT_MODEL_ID }
            ?: ""

        return LauncherBindingState(
            model = if (trimmedModel.isNotEmpty() && legacy?.model != null) legacy.model else trimmedModel,
            effectiveModel = effectiveModel,
            value = value,
            defaultEffort = defaultEffort,
            choices = choices,
            folded = variants != null,
            legacy = legacy,
            onPickModel = { next ->
                val cleanNext = next.trim()
                val nextRow = listed(cleanNext)
                val group = variantsOfModel(nextRow) ?: variantsOfBase(cleanNext)
                if (group != null) {
                    val choice = levelModel(group, resolvedValue) ?: recommended(group)
                    when {
                        preserveEmptyEffort && emptyEffort -> LauncherBindingPatch(model = choice.id, effort = trimmedEffort)
                        keepEffortField -> LauncherBindingPatch(model = choice.id, effort = levelOf(choice).orEmpty())
                        else -> asVariant(choice)
                    }
                } else if (keepEffortField && variants != null && trimmedEffort.isNotEmpty() && !emptyEffort) {
                    LauncherBindingPatch(model = cleanNext, effort = "")
                } else {
                    LauncherBindingPatch(model = cleanNext)
                }
            },
            onPickEffort = { next ->
                val cleanNext = next.trim()
                if (variants == null) {
                    LauncherBindingPatch(effort = cleanNext)
                } else if (preserveEmptyEffort && cleanNext.lowercase(Locale.ROOT) in emptyEffortTokens) {
                    LauncherBindingPatch(effort = cleanNext)
                } else {
                    val choice = when {
                        cleanNext.isNotEmpty() -> levelModel(variants, cleanNext) ?: explicitVariant
                        trimmedModel.isNotEmpty() -> recommended(variants)
                        else -> null
                    }
                    when {
                        choice == null -> LauncherBindingPatch(effort = "")
                        keepEffortField -> LauncherBindingPatch(model = choice.id, effort = levelOf(choice).orEmpty())
                        else -> asVariant(choice)
                    }
                }
            },
        )
    }
}
