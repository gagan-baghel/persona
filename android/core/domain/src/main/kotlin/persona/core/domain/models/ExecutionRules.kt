package persona.core.domain.models

import persona.core.contracts.ModelNames
import persona.core.contracts.ModelPick
import persona.core.contracts.api.ChannelConfig
import persona.core.contracts.api.ChannelModel
import persona.core.contracts.api.ChannelSupply
import persona.core.contracts.api.CombinationVerdict
import persona.core.contracts.api.ExecutionCatalog
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.MachineReadiness

/** One recommended choice for the simplified two-dimension model sheet (model + effort). */
data class RecommendedPick(
    val model: String,
    val effort: String,
    val spec: ExecutionSpec,
    val launcher: String?,
    val verdict: CombinationVerdict,
)

/** Per-computer online/offline breakdown for a declared runtime. */
data class RuntimeReadiness(
    val online: List<MachineReadiness>,
    val offline: List<MachineReadiness>,
) {
    val total: Int get() = online.size + offline.size
}

/** Validation problems for a managed channel draft before saving. */
enum class ChannelDraftProblem {
    InvalidName,
    MissingBaseUrl,
    MissingEndpoints,
    InvalidBindings,
}

/**
 * Pure four-dimension execution rules mirroring Web `web/src/lib/execution.ts`:
 * recommended picks, cascading dimension narrowing (`runtime -> channel -> model -> effort`),
 * alias lookup, readiness grouping, and channel draft validation.
 */
object ExecutionRules {
    private val channelNameRegex = Regex("^[A-Za-z0-9_-]{1,40}$")

    val CHANNEL_PROTOCOLS: List<String> = listOf(
        "anthropic_messages",
        "openai_responses",
        "openai_chat",
        "gemini_native",
    )

    private val runtimeNames: Map<String, String> = mapOf(
        "claude" to "Claude Code",
        "codex" to "Codex",
        "agy" to "Antigravity",
        "omp" to "Oh My Pi",
        "pi" to "Pi",
        "grok" to "Grok",
    )

    private val protocolNames: Map<String, String> = mapOf(
        "anthropic_messages" to "Anthropic Messages",
        "openai_responses" to "OpenAI Responses",
        "openai_chat" to "OpenAI Chat",
        "gemini_native" to "Gemini",
        "acp_native" to "ACP",
    )

    /** Product name of a runtime (not translated). */
    fun runtimeLabel(runtime: String?): String {
        val value = runtime?.trim().orEmpty()
        if (value.isEmpty()) return ""
        return runtimeNames[value] ?: value
    }

    /** Human-readable wire protocol label (not translated). */
    fun protocolLabel(protocol: String): String = protocolNames[protocol] ?: protocol

    /** Whether [name] satisfies the hub's managed channel name rule (`^[A-Za-z0-9_-]{1,40}$`). */
    fun isValidChannelName(name: String): Boolean = channelNameRegex.matches(name.trim())

    /** Validates a managed channel draft; returns the first problem or null when valid. */
    fun validateChannelDraft(config: ChannelConfig): ChannelDraftProblem? = when {
        !isValidChannelName(config.name) -> ChannelDraftProblem.InvalidName
        config.baseUrl.isBlank() -> ChannelDraftProblem.MissingBaseUrl
        config.endpoints.isEmpty() -> ChannelDraftProblem.MissingEndpoints
        config.bindings.isEmpty() || config.bindings.any { it.runtime.isBlank() || it.alias.isBlank() } ->
            ChannelDraftProblem.InvalidBindings
        else -> null
    }

    /**
     * Everyday model-picker recommendations from `catalog.combinations`: excludes blocked verdicts,
     * non-recommended verdicts, and experimental bridges; keeps the first entry per `(model, effort)` pair.
     */
    fun recommendedPicks(catalog: ExecutionCatalog?): List<RecommendedPick> {
        val combos = catalog?.combinations.orEmpty()
        if (combos.isEmpty()) return emptyList()
        val seen = HashSet<String>(combos.size)
        val out = ArrayList<RecommendedPick>(combos.size)
        for (verdict in combos) {
            if (verdict.isBlocked || !verdict.recommended || verdict.tier == CombinationVerdict.TIER_BRIDGED_EXPERIMENTAL) {
                continue
            }
            val model = verdict.spec.model.orEmpty()
            val effort = verdict.spec.effort.orEmpty()
            val key = "$model\u0000$effort"
            if (!seen.add(key)) continue
            out += RecommendedPick(
                model = model,
                effort = effort,
                spec = verdict.spec.cleaned(),
                launcher = verdict.launcher,
                verdict = verdict,
            )
        }
        return out
    }

    /** Distinct recommended models in hub order. */
    fun pickModels(picks: List<RecommendedPick>): List<String> = picks.mapTo(LinkedHashSet()) { it.model }.toList()

    /** Distinct recommended efforts for [model] in hub order. */
    fun pickEfforts(picks: List<RecommendedPick>, model: String): List<String> =
        picks.asSequence().filter { it.model == model }.mapTo(LinkedHashSet()) { it.effort }.toList()

    /** Exact `(model, effort)` pick, falling back to the first pick for [model]. */
    fun choosePick(picks: List<RecommendedPick>, model: String, effort: String): RecommendedPick? =
        picks.firstOrNull { it.model == model && it.effort == effort }
            ?: picks.firstOrNull { it.model == model }

    /** Declared runtime IDs in catalog order. */
    fun runtimeOptions(catalog: ExecutionCatalog?): List<String> =
        catalog?.runtimes.orEmpty().map { it.runtime }

    /**
     * Channels usable for [runtime] on [machine]. When the hub has not reported channels for [machine],
     * all catalog channels supporting [runtime] remain available.
     */
    fun channelOptions(catalog: ExecutionCatalog?, machine: String?, runtime: String?): List<ChannelSupply> {
        val targetMachine = machine?.takeIf(String::isNotBlank)?.let { id ->
            catalog?.machines.orEmpty().firstOrNull { it.machine == id }
        }
        val allowedOnMachine = targetMachine?.channels?.takeIf { targetMachine.known || it.isNotEmpty() }?.toSet()
        val targetRuntime = runtime?.trim()?.takeIf(String::isNotEmpty)
        return catalog?.channels.orEmpty().filter { channel ->
            (targetRuntime == null || targetRuntime in channel.runtimes) &&
                (allowedOnMachine == null || channel.name in allowedOnMachine)
        }
    }

    /** Models listed by [channel], or empty when unlisted. */
    fun modelOptions(catalog: ExecutionCatalog?, channel: String?): List<ChannelModel> {
        val target = channel?.trim()?.takeIf(String::isNotEmpty) ?: return emptyList()
        return catalog?.channels.orEmpty().firstOrNull { it.name == target }?.models.orEmpty()
    }

    /** Efforts offered by [model] on [channel], falling back to [runtime]'s declared efforts. */
    fun effortOptions(catalog: ExecutionCatalog?, channel: String?, model: String?, runtime: String?): List<String> {
        val targetModel = model?.trim()?.takeIf(String::isNotEmpty)
        if (targetModel != null) {
            val fromModel = modelOptions(catalog, channel).firstOrNull { it.canonical == targetModel }?.efforts.orEmpty()
            if (fromModel.isNotEmpty()) return fromModel
        }
        val targetRuntime = runtime?.trim()?.takeIf(String::isNotEmpty) ?: return emptyList()
        return catalog?.runtimes.orEmpty().firstOrNull { it.runtime == targetRuntime }?.efforts.orEmpty()
    }

    /** Four-dimension spec represented by [launcher] in `catalog.aliases`. */
    fun aliasSpec(catalog: ExecutionCatalog?, launcher: String?): ExecutionSpec? {
        val target = launcher?.trim()?.takeIf(String::isNotEmpty) ?: return null
        return catalog?.aliases.orEmpty().firstOrNull { it.launcher == target }?.spec
    }

    /** Launcher alias name for `[spec.runtime]` on `[spec.channel]`, or null if unmatched. */
    fun aliasFor(catalog: ExecutionCatalog?, spec: ExecutionSpec): String? {
        val runtime = spec.runtime?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val channel = spec.channel?.trim()?.takeIf(String::isNotEmpty) ?: return null
        return catalog?.aliases.orEmpty()
            .firstOrNull { it.spec.runtime == runtime && it.spec.channel == channel }
            ?.launcher
    }

    /**
     * Applies a dimension change and clears downstream dimensions that no longer fit
     * (`runtime -> channel -> model -> effort`), matching Web `narrowSpec`.
     */
    fun narrowSpec(
        catalog: ExecutionCatalog?,
        machine: String?,
        spec: ExecutionSpec,
        runtimeChanged: Boolean = false,
        channelChanged: Boolean = false,
        effortChanged: Boolean = false,
        runtime: String? = spec.runtime,
        channel: String? = spec.channel,
        model: String? = spec.model,
        effort: String? = spec.effort,
    ): ExecutionSpec {
        var nextChannel = channel?.trim()?.takeIf(String::isNotEmpty)
        var nextModel = model?.trim()?.takeIf(String::isNotEmpty)
        var nextEffort = effort?.trim()?.takeIf(String::isNotEmpty)
        val nextRuntime = runtime?.trim()?.takeIf(String::isNotEmpty)

        if (runtimeChanged && nextChannel != null &&
            channelOptions(catalog, machine, nextRuntime).none { it.name == nextChannel }
        ) {
            nextChannel = null
        }
        val models = modelOptions(catalog, nextChannel)
        if ((runtimeChanged || channelChanged) && nextModel != null && models.isNotEmpty() &&
            models.none { it.canonical == nextModel }
        ) {
            nextModel = null
        }
        val efforts = effortOptions(catalog, nextChannel, nextModel, nextRuntime)
        if (!effortChanged && nextEffort != null && efforts.isNotEmpty() && nextEffort !in efforts) {
            nextEffort = null
        }
        return ExecutionSpec(
            runtime = nextRuntime,
            channel = nextChannel,
            model = nextModel,
            effort = nextEffort,
        )
    }

    /** Converts a resolved spec + launcher alias into a wire [ModelPick]. */
    fun pickOfSpec(spec: ExecutionSpec, launcher: String?, fallbackLauncher: String): ModelPick {
        val cleaned = spec.cleaned()
        return ModelPick(
            launcher = launcher?.trim()?.takeIf(String::isNotEmpty) ?: fallbackLauncher,
            model = cleaned.model,
            effort = cleaned.effort,
            runtime = cleaned.runtime,
            channel = cleaned.channel,
        )
    }

    /** Online and offline computers that report [runtime]. */
    fun runtimeReadiness(catalog: ExecutionCatalog?, runtime: String): RuntimeReadiness {
        val matching = catalog?.machines.orEmpty().filter { runtime in it.runtimes }
        return RuntimeReadiness(
            online = matching.filter { it.online },
            offline = matching.filterNot { it.online },
        )
    }

    /** Looks up a model's display name across all catalog channels, falling back to its friendly display name. */
    fun modelDisplayName(catalog: ExecutionCatalog?, model: String): String {
        val trimmed = model.trim()
        if (trimmed.isEmpty()) return ""
        for (channel in catalog?.channels.orEmpty()) {
            val found = channel.models.firstOrNull { it.canonical == trimmed }?.name?.takeIf(String::isNotBlank)
            if (found != null) {
                return if (!found.equals(trimmed, ignoreCase = true)) {
                    ModelNames.withoutContextQualifier(found).first
                } else {
                    ModelNames.display(trimmed).ifEmpty { trimmed }
                }
            }
        }
        return ModelNames.display(trimmed).ifEmpty { trimmed }
    }

    /** Returns true when two specs are semantically equal after trimming empty dimensions. */
    fun sameSpec(a: ExecutionSpec, b: ExecutionSpec): Boolean = a.cleaned() == b.cleaned()
}
