package persona.feature.settings

import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelProfile
import persona.core.contracts.api.ModelProfileLauncherModels
import persona.core.contracts.api.ModelProfileSave
import persona.core.contracts.api.ModelProfileSaveInput
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelProfilesView
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.OrchestratorConfig
import persona.core.designsystem.failureReasonText
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.OrchestratorModelLogic
import persona.core.hub.HubFailure

internal object ModelProfileRules {
    val CATEGORY_IDS = listOf("assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate")
    val LAUNCHER_MODEL_FIELDS = listOf(
        "model", "small_model", "subagent_model", "opus_model", "sonnet_model", "haiku_model", "fable_model", "effort",
    )
    val EFFORT_LEVELS = listOf("low", "medium", "high", "xhigh", "max")
    val CODEX_EFFORT_LEVELS = listOf("minimal") + EFFORT_LEVELS + "ultra"
    val TIER_SPEEDS = listOf("", "fast", "ultrafast")
    val VALID_SPEEDS = setOf("", "standard", "fast", "ultrafast")
    val PERMISSION_MODES = listOf("default", "acceptEdits", "plan", "auto", "bypassPermissions")
    val VALID_PERMISSION_MODES = PERMISSION_MODES.toSet()

    const val MAX_PROFILES = 20
    const val MAX_PROFILE_ID = 32
    const val MAX_MODEL_TIERS = 12
    const val MAX_PROFILE_NAME = 40
    const val MAX_PROFILE_DESCRIPTION = 300
    const val MAX_TIER_DESCRIPTION = 100
    const val MAX_PROFILE_VALUE_BYTES = 200
    val TIER_NAME_REGEX = Regex("^[a-z][a-z0-9_-]{0,23}$")
    val PROFILE_ID_REGEX = Regex("^[a-z0-9][a-z0-9_-]{0,31}$")
    val RESERVED_PROFILE_IDS = setOf("rollback")
    val AUTO_AVOID_PROFILE_IDS = setOf("rollback", "deactivate")
}

private fun profileEffortAgent(providerId: String, providers: List<ModelProvider>, purposeKind: String?): String? {
    val provider = providers.firstOrNull { it.id == providerId }
    if (provider != null && provider.kind != "launcher") return provider.kind
    if (providerId.startsWith("api.")) return "api"
    if (purposeKind == "api" && provider?.source == "persona" && provider.api.orEmpty() in listOf("", "messages")) return "api"
    val launcher = providerId.removePrefix("launcher.")
    return provider?.agent?.takeIf(String::isNotBlank) ?: launcher.takeIf {
        providerId.startsWith("launcher.") && it in listOf("claude", "codex", "agy", "omp", "traex", "pi", "cursor")
    }
}

private fun supportsCodexEfforts(agent: String?, purposeKind: String?): Boolean =
    agent == "codex" || (agent == "traex" && purposeKind == "launcher")

private fun acceptsProfileEffort(effort: String, agent: String?, purposeKind: String? = null): Boolean = when {
    purposeKind == "api" && (effort == "off" || effort == "none") -> true
    agent == null || supportsCodexEfforts(agent, purposeKind) -> effort in ModelProfileRules.CODEX_EFFORT_LEVELS
    else -> effort in ModelProfileRules.EFFORT_LEVELS
}

internal fun profilePurposeKind(id: String, catalogPurpose: ModelPurpose?): String? = catalogPurpose?.kind ?: when (id) {
    "assistant", "agent.new" -> "launcher"
    "kb", "inbox.triage", "agent.delegate", "translate" -> "api"
    else -> null
}

internal fun profilePickerEffortLevels(
    providerId: String,
    providers: List<ModelProvider>,
    modelId: String?,
    models: List<AgentModel>,
    resolvedEfforts: List<String>?,
    currentEffort: String?,
    purposeKind: String? = null,
    effortRule: String? = null,
): List<String> {
    val agent = profileEffortAgent(providerId, providers, purposeKind)
    val fallback = if (supportsCodexEfforts(agent, purposeKind)) ModelProfileRules.CODEX_EFFORT_LEVELS else ModelProfileRules.EFFORT_LEVELS
    val levels = filteredEffortLevels(modelId, models, resolvedEfforts, fallback, currentEffort, effortRule)
    val matched = findAgentModel(modelId, models)
    if (matched?.effortOptions != null || effortRule != null) return levels
    return levels.filter { acceptsProfileEffort(it, agent, purposeKind) }
}

internal data class ModelProfilePurposeDraft(
    val included: Boolean = false,
    val provider: String = "",
    val model: String = "",
    val effort: String = "",
    val permissionMode: String = "",
    val orchestrator: OrchestratorConfig? = null,
)

internal data class ModelProfileTierDraft(
    val key: String,
    val originalName: String? = null,
    val originalModel: String? = null,
    val name: String = "",
    val launcher: String = "",
    val model: String = "",
    val effort: String = "",
    val permissionMode: String = "",
    val speed: String = "",
    val description: String = "",
    val orchestrator: OrchestratorConfig? = null,
)

internal data class ModelProfileDraft(
    val name: String = "",
    val description: String = "",
    val purposes: Map<String, ModelProfilePurposeDraft> = emptyMap(),
    val launchers: Map<String, ModelProfileLauncherModels> = emptyMap(),
    val tiers: List<ModelProfileTierDraft> = emptyList(),
)

internal fun categoryIdsForProfile(profile: ModelProfile, catalogPurposeIds: List<String> = emptyList()): List<String> {
    val ordered = ModelProfileRules.CATEGORY_IDS.toMutableList()
    for (id in catalogPurposeIds) {
        if (id in ModelProfileRules.CATEGORY_IDS && id !in ordered) ordered += id
    }
    for (id in profile.purposes.keys) {
        if (id !in ordered) ordered += id
    }
    return ordered
}

internal fun profileToDraft(profile: ModelProfile, catalogPurposeIds: List<String> = emptyList()): ModelProfileDraft {
    val purposes = LinkedHashMap<String, ModelProfilePurposeDraft>()
    for (id in categoryIdsForProfile(profile, catalogPurposeIds)) {
        val has = profile.purposes.containsKey(id)
        val b = profile.purposes[id]
        purposes[id] = ModelProfilePurposeDraft(
            included = has,
            provider = b?.provider.orEmpty(),
            model = b?.model.orEmpty(),
            effort = b?.effort.orEmpty(),
            permissionMode = b?.permissionMode.orEmpty(),
            orchestrator = b?.orchestrator?.normalized(),
        )
    }
    val tiers = profile.tiers.entries
        .sortedBy { it.key }
        .mapIndexed { index, (name, tier) ->
            ModelProfileTierDraft(
                key = "tier-$index-$name",
                originalName = name,
                originalModel = tier.model.orEmpty(),
                name = name,
                launcher = tier.launcher,
                model = tier.model.orEmpty(),
                effort = tier.effort.orEmpty(),
                permissionMode = tier.permissionMode.orEmpty(),
                speed = tier.speed.orEmpty(),
                description = tier.description.orEmpty(),
                orchestrator = tier.orchestrator?.normalized(),
            )
        }
    return ModelProfileDraft(
        name = profile.name,
        description = profile.description.orEmpty(),
        purposes = purposes,
        launchers = profile.launchers,
        tiers = tiers,
    )
}

private fun codePointCount(value: String): Int = value.codePointCount(0, value.length)

private fun isValidProfileValue(value: String): Boolean =
    value == value.trim() &&
        value.none { it == '\r' || it == '\n' || it == '\t' || it == '\u0000' } &&
        value.toByteArray(Charsets.UTF_8).size <= ModelProfileRules.MAX_PROFILE_VALUE_BYTES

internal fun profileDraftProblems(
    draft: ModelProfileDraft,
    providers: List<ModelProvider> = emptyList(),
    catalogPurposes: List<ModelPurpose> = emptyList(),
): List<ResText> {
    val problems = mutableListOf<ResText>()
    val name = draft.name.trim()
    if (name.isEmpty() || codePointCount(name) > ModelProfileRules.MAX_PROFILE_NAME ||
        name.any { it == '\r' || it == '\n' || it == '\u0000' }) {
        problems += ResText.of(R.string.settings_model_profiles_err_name, ModelProfileRules.MAX_PROFILE_NAME)
    }
    val desc = draft.description.trim()
    if (codePointCount(desc) > ModelProfileRules.MAX_PROFILE_DESCRIPTION || desc.contains('\u0000')) {
        problems += ResText.of(R.string.settings_model_profiles_err_description, ModelProfileRules.MAX_PROFILE_DESCRIPTION)
    }
    for ((id, entry) in draft.purposes) {
        if (!entry.included) continue
        for ((field, raw) in listOf("provider" to entry.provider, "model" to entry.model)) {
            val value = raw.trim()
            if (value.isNotEmpty() && !isValidProfileValue(value)) {
                problems += ResText.of(R.string.settings_model_profiles_err_value, id, field)
            }
        }
        val provider = entry.provider.trim()
        val model = entry.model.trim()
        val isOrchModel = OrchestratorModelLogic.isOrchestratorModelId(model)
        val isAgy = provider.isEmpty() || isAgyProviderId(provider, providers)
        val effort = entry.effort.trim()
        if (effort.isNotEmpty()) {
            val kind = profilePurposeKind(id, catalogPurposes.firstOrNull { it.id == id })
            if ((isOrchModel && isAgy) || !acceptsProfileEffort(effort, profileEffortAgent(provider, providers, kind), kind)) {
                problems += ResText.of(R.string.settings_model_profiles_err_effort, id, effort)
            }
        }
        val mode = entry.permissionMode.trim()
        if (mode.isNotEmpty() && (!isValidProfileValue(mode) || mode !in ModelProfileRules.VALID_PERMISSION_MODES)) {
            problems += ResText.of(R.string.settings_model_profiles_err_value, id, "permission_mode")
        }
        val orch = entry.orchestrator?.normalized()
        if (orch != null) {
            if ((provider.isNotEmpty() && !isAgy) || (model.isNotEmpty() && !isOrchModel)) {
                problems += ResText.of(R.string.settings_model_profiles_err_orchestrator_model, id)
            } else {
                listOfNotNull(orch.planner, orch.executor).forEach { roleId ->
                    if (!isValidProfileValue(roleId) || OrchestratorModelLogic.validateRole(roleId).problem != null) {
                        problems += ResText.of(R.string.settings_model_profiles_err_orchestrator_role, id, roleId)
                    }
                }
            }
        }
    }
    if (draft.tiers.size > ModelProfileRules.MAX_MODEL_TIERS) {
        problems += ResText.of(R.string.settings_model_profiles_err_tiers_limit, ModelProfileRules.MAX_MODEL_TIERS)
    }
    val seenTiers = mutableSetOf<String>()
    for (tier in draft.tiers) {
        val tierName = tier.name.trim()
        val label = tierName.ifEmpty { "?" }
        if (!ModelProfileRules.TIER_NAME_REGEX.matches(tierName)) {
            problems += ResText.of(R.string.settings_model_profiles_err_tier_name, label)
        } else if (!seenTiers.add(tierName)) {
            problems += ResText.of(R.string.settings_model_profiles_err_tier_duplicate, tierName)
        }
        val launcher = tier.launcher.trim()
        if (launcher.isEmpty()) {
            problems += ResText.of(R.string.settings_model_profiles_err_tier_launcher, label)
        } else if (!isValidProfileValue(launcher) || launcher.contains(' ')) {
            problems += ResText.of(R.string.settings_model_profiles_err_value, label, "launcher")
        }
        val model = tier.model.trim()
        if (model.isNotEmpty()) {
            val unchangedLegacy = tier.originalName == tierName && tier.originalModel == model
            if (!isValidProfileValue(model) || model.contains(' ') || (!unchangedLegacy && ModelPanel.typedModelId(model) == null)) {
                problems += ResText.of(R.string.settings_model_profiles_err_tier_model, label, model)
            }
        }
        val launcherIsAgy = launcher.isNotEmpty() && isAgyProviderId("launcher.$launcher", providers)
        val tierIsOrchModel = OrchestratorModelLogic.isOrchestratorModelId(model)
        val effort = tier.effort.trim()
        if (effort.isNotEmpty()) {
            if ((tierIsOrchModel && (launcher.isEmpty() || launcherIsAgy)) ||
                !acceptsProfileEffort(effort, profileEffortAgent("launcher.$launcher", providers, null))) {
                problems += ResText.of(R.string.settings_model_profiles_err_effort, label, effort)
            }
        }
        val mode = tier.permissionMode.trim()
        if (mode.isNotEmpty() && (!isValidProfileValue(mode) || mode !in ModelProfileRules.VALID_PERMISSION_MODES)) {
            problems += ResText.of(R.string.settings_model_profiles_err_value, label, "permission_mode")
        }
        val orch = tier.orchestrator?.normalized()
        if (orch != null) {
            if ((launcher.isNotEmpty() && !launcherIsAgy) || (model.isNotEmpty() && !tierIsOrchModel)) {
                problems += ResText.of(R.string.settings_model_profiles_err_orchestrator_model, label)
            } else {
                listOfNotNull(orch.planner, orch.executor).forEach { roleId ->
                    if (!isValidProfileValue(roleId) || OrchestratorModelLogic.validateRole(roleId).problem != null) {
                        problems += ResText.of(R.string.settings_model_profiles_err_orchestrator_role, label, roleId)
                    }
                }
            }
        }
        val speed = tier.speed.trim()
        if (speed !in ModelProfileRules.VALID_SPEEDS) {
            problems += ResText.of(R.string.settings_model_profiles_err_tier_speed, label, speed)
        }
        val tierDesc = tier.description.trim()
        if (codePointCount(tierDesc) > ModelProfileRules.MAX_TIER_DESCRIPTION ||
            tierDesc.any { it == '\r' || it == '\n' || it == '\u0000' }) {
            problems += ResText.of(R.string.settings_model_profiles_err_tier_description, label, ModelProfileRules.MAX_TIER_DESCRIPTION)
        }
    }
    return problems
}

internal fun draftToProfileInput(draft: ModelProfileDraft, revision: Long): ModelProfileSaveInput {
    val purposes = LinkedHashMap<String, ModelBinding>()
    for ((id, entry) in draft.purposes) {
        if (!entry.included) continue
        val modelId = entry.model.trim()
        val isOrchModel = OrchestratorModelLogic.isOrchestratorModelId(modelId)
        purposes[id] = ModelBinding(
            provider = entry.provider.trim().takeIf(String::isNotEmpty),
            model = modelId.takeIf(String::isNotEmpty),
            effort = if (isOrchModel) null else entry.effort.trim().takeIf(String::isNotEmpty),
            permissionMode = entry.permissionMode.trim().takeIf(String::isNotEmpty),
            orchestrator = if (modelId.isEmpty() || isOrchModel) entry.orchestrator?.normalized() else null,
        )
    }
    val launchers = draft.launchers.filterValues { !it.isEmpty() }
    val tiers = LinkedHashMap<String, ModelProfileTier>()
    for (entry in draft.tiers) {
        val tierName = entry.name.trim()
        if (tierName.isEmpty()) continue
        val modelId = entry.model.trim()
        val isOrchModel = OrchestratorModelLogic.isOrchestratorModelId(modelId)
        tiers[tierName] = ModelProfileTier(
            launcher = entry.launcher.trim(),
            model = modelId.takeIf(String::isNotEmpty),
            effort = if (isOrchModel) null else entry.effort.trim().takeIf(String::isNotEmpty),
            // Omit default/standard speed so older hubs using strict JSON decoding accept saves cleanly.
            speed = entry.speed.trim().takeIf { it.isNotEmpty() && it != "standard" },
            permissionMode = entry.permissionMode.trim().takeIf(String::isNotEmpty),
            description = entry.description.trim().takeIf(String::isNotEmpty),
            orchestrator = if (modelId.isEmpty() || isOrchModel) entry.orchestrator?.normalized() else null,
        )
    }
    return ModelProfileSaveInput(
        revision = revision,
        name = draft.name.trim(),
        description = draft.description.trim(),
        purposes = purposes.takeIf { it.isNotEmpty() },
        launchers = launchers.takeIf { it.isNotEmpty() },
        tiers = tiers.takeIf { it.isNotEmpty() },
    )
}

internal fun isProfileDraftDirty(draft: ModelProfileDraft, original: ModelProfileDraft): Boolean =
    draftToProfileInput(draft, 0).toJson() != draftToProfileInput(original, 0).toJson()

internal fun profilePurposeLabel(res: Resources, id: String, purposes: List<ModelPurpose> = emptyList()): String {
    purposes.firstOrNull { it.id == id }?.name?.takeIf(String::isNotBlank)?.let { return it }
    return when (id) {
        "assistant" -> res.getString(R.string.settings_model_profiles_cat_assistant)
        "agent.new" -> res.getString(R.string.settings_model_profiles_cat_agent_new)
        "kb" -> res.getString(R.string.settings_model_profiles_cat_kb)
        "inbox.triage" -> res.getString(R.string.settings_model_profiles_cat_inbox_triage)
        "agent.delegate" -> res.getString(R.string.settings_model_profiles_cat_agent_delegate)
        "translate" -> res.getString(R.string.settings_model_profiles_cat_translate)
        else -> id
    }
}

internal fun effortDisplayLabel(res: Resources, effort: String): String = when (effort) {
    "minimal" -> res.getString(R.string.settings_model_profiles_effort_minimal)
    "low" -> res.getString(R.string.settings_model_profiles_effort_low)
    "medium" -> res.getString(R.string.settings_model_profiles_effort_medium)
    "high" -> res.getString(R.string.settings_model_profiles_effort_high)
    "xhigh" -> res.getString(R.string.settings_model_profiles_effort_xhigh)
    "max" -> res.getString(R.string.settings_model_profiles_effort_max)
    "ultra" -> res.getString(R.string.settings_model_profiles_effort_ultra)
    else -> effort
}

internal fun permissionModeDisplayLabel(res: Resources, mode: String): String = when (mode) {
    "default" -> res.getString(R.string.settings_model_profiles_permission_default)
    "acceptEdits" -> res.getString(R.string.settings_model_profiles_permission_accept_edits)
    "plan" -> res.getString(R.string.settings_model_profiles_permission_plan)
    "auto" -> res.getString(R.string.settings_model_profiles_permission_auto)
    "bypassPermissions" -> res.getString(R.string.settings_model_profiles_permission_bypass)
    else -> mode
}

internal fun tierSpeedDisplayLabel(res: Resources, speed: String): String = when (speed) {
    "fast" -> res.getString(R.string.settings_model_profiles_tier_speed_fast)
    "ultrafast" -> res.getString(R.string.settings_model_profiles_tier_speed_ultrafast)
    else -> res.getString(R.string.settings_model_profiles_tier_speed_default)
}

internal fun launcherFieldDisplayLabel(res: Resources, field: String): String = when (field) {
    "model" -> res.getString(R.string.settings_model_profiles_field_model)
    "small_model" -> res.getString(R.string.settings_model_profiles_field_small_model)
    "subagent_model" -> res.getString(R.string.settings_model_profiles_field_subagent_model)
    "opus_model" -> res.getString(R.string.settings_model_profiles_field_opus_model)
    "sonnet_model" -> res.getString(R.string.settings_model_profiles_field_sonnet_model)
    "haiku_model" -> res.getString(R.string.settings_model_profiles_field_haiku_model)
    "fable_model" -> res.getString(R.string.settings_model_profiles_field_fable_model)
    "effort" -> res.getString(R.string.settings_model_profiles_field_effort)
    else -> field
}

internal fun launcherModelEntries(models: ModelProfileLauncherModels): List<Pair<String, String>> = listOfNotNull(
    models.model?.let { "model" to it },
    models.smallModel?.let { "small_model" to it },
    models.subagentModel?.let { "subagent_model" to it },
    models.opusModel?.let { "opus_model" to it },
    models.sonnetModel?.let { "sonnet_model" to it },
    models.haikuModel?.let { "haiku_model" to it },
    models.fableModel?.let { "fable_model" to it },
    models.effort?.let { "effort" to it },
)

internal fun ModelProfileLauncherModels.fieldValue(field: String): String? = when (field) {
    "model" -> model
    "small_model" -> smallModel
    "subagent_model" -> subagentModel
    "opus_model" -> opusModel
    "sonnet_model" -> sonnetModel
    "haiku_model" -> haikuModel
    "fable_model" -> fableModel
    "effort" -> effort
    else -> null
}

internal sealed interface ParsedProfileChange {
    data class Purpose(val id: String) : ParsedProfileChange
    data class Launcher(val launcher: String, val field: String) : ParsedProfileChange
    data class Other(val raw: String) : ParsedProfileChange
}

/** Parses a `changes` entry from `GET /api/v1/model-profiles` into a purpose ID or a `<launcher>.<field>` override. */
internal fun parseProfileChange(
    change: String,
    knownPurposeIds: Collection<String> = emptyList(),
): ParsedProfileChange {
    if (change in ModelProfileRules.CATEGORY_IDS || change in knownPurposeIds) {
        return ParsedProfileChange.Purpose(change)
    }
    val dot = change.lastIndexOf('.')
    if (dot > 0) {
        val field = change.substring(dot + 1)
        if (field in ModelProfileRules.LAUNCHER_MODEL_FIELDS) {
            return ParsedProfileChange.Launcher(change.substring(0, dot), field)
        }
    }
    return ParsedProfileChange.Other(change)
}

internal data class ProfileApplyDrift(
    val targetChanges: List<String>,
    val activeDrift: List<String>,
    val hasDrift: Boolean,
    val hasActiveDrift: Boolean,
    val canCaptureActiveFirst: Boolean,
)

/** Summarizes live-configuration drift relevant before applying [profile]. */
internal fun profileApplyDrift(profile: ModelProfile, activeProfile: ModelProfile?): ProfileApplyDrift {
    val targetChanges = profile.changes
    val switchingFromOther = activeProfile != null && activeProfile.id != profile.id
    val activeDrift = if (switchingFromOther) activeProfile.changes else emptyList()
    val hasActiveDrift = activeDrift.isNotEmpty()
    return ProfileApplyDrift(
        targetChanges = targetChanges,
        activeDrift = activeDrift,
        hasDrift = targetChanges.isNotEmpty() || hasActiveDrift,
        hasActiveDrift = hasActiveDrift,
        canCaptureActiveFirst = switchingFromOther,
    )
}

internal data class DescribedProfileChange(
    val key: String,
    val label: String,
    val target: String? = null,
)

internal fun describeProfileChange(
    res: Resources,
    change: String,
    profile: ModelProfile?,
    purposes: List<ModelPurpose> = emptyList(),
    providers: List<ModelProvider> = emptyList(),
): DescribedProfileChange {
    return when (val parsed = parseProfileChange(change, purposes.map { it.id })) {
        is ParsedProfileChange.Purpose -> {
            val label = profilePurposeLabel(res, parsed.id, purposes)
            val target = if (profile != null && profile.purposes.containsKey(parsed.id)) {
                val binding = profile.purposes.getValue(parsed.id)
                val providerLabel = binding.provider?.takeIf(String::isNotBlank)?.let { pid ->
                    providers.firstOrNull { it.id == pid }?.displayName ?: pid
                } ?: res.getString(R.string.settings_model_profiles_purpose_follow_default)
                val isOrch = isOrchestratorModelForProvider(binding.model, binding.provider, providers)
                val orchSummary = if (isOrch) {
                    OrchestratorModelLogic.formatSummary(
                        config = binding.orchestrator,
                        models = emptyList(),
                        plannerLabel = res.getString(R.string.settings_src_orch_planner_short),
                        executorLabel = res.getString(R.string.settings_src_orch_executor_short),
                    ).takeIf(String::isNotEmpty)
                } else null
                listOfNotNull(
                    providerLabel,
                    binding.model?.takeIf(String::isNotBlank),
                    orchSummary,
                    if (isOrch) null else binding.effort?.takeIf(String::isNotBlank)?.let { effortDisplayLabel(res, it) },
                    binding.permissionMode?.takeIf(String::isNotBlank)?.let { permissionModeDisplayLabel(res, it) },
                ).joinToString(" · ")
            } else {
                null
            }
            DescribedProfileChange(key = change, label = label, target = target)
        }
        is ParsedProfileChange.Launcher -> {
            val launcherLabel = providers.firstOrNull { it.id == "launcher.${parsed.launcher}" }?.displayName ?: parsed.launcher
            val label = "$launcherLabel · ${launcherFieldDisplayLabel(res, parsed.field)}"
            val raw = profile?.launchers?.get(parsed.launcher)?.fieldValue(parsed.field)
            val target = when {
                raw == null -> null
                raw.isEmpty() -> res.getString(R.string.settings_model_profiles_clear_on_switch)
                parsed.field == "effort" -> effortDisplayLabel(res, raw)
                else -> raw
            }
            DescribedProfileChange(key = change, label = label, target = target)
        }
        is ParsedProfileChange.Other -> DescribedProfileChange(key = change, label = parsed.raw)
    }
}

internal enum class ModelProfileBusyAction { Apply, Rollback, Save, SaveAndApply, Capture, CaptureAndApply, Create, Deactivate, Delete }

internal data class NewProfileValidation(
    val ok: Boolean,
    val id: String = "",
    val name: String = "",
    val description: String = "",
    val nameError: ResText? = null,
    val idError: ResText? = null,
    val descriptionError: ResText? = null,
)

internal fun suggestProfileId(name: String, existingIds: List<String>): String {
    val taken = existingIds.toSet() + ModelProfileRules.AUTO_AVOID_PROFILE_IDS
    val ascii = name.trim()
        .lowercase()
        .replace(Regex("[^a-z0-9_-]+"), "-")
        .replace(Regex("^[^a-z0-9]+"), "")
        .replace(Regex("-+"), "-")
        .replace(Regex("[-_]+$"), "")
    val base = ascii.take(ModelProfileRules.MAX_PROFILE_ID)
    if (base.isNotEmpty() && ModelProfileRules.PROFILE_ID_REGEX.matches(base) && base !in taken) {
        return base
    }
    val stem = base.ifEmpty { "profile" }
    val start = if (base.isEmpty()) 1 else 2
    for (i in start until 1000) {
        val suffix = "-$i"
        val candidate = "${stem.take((ModelProfileRules.MAX_PROFILE_ID - suffix.length).coerceAtLeast(1))}$suffix"
        if (ModelProfileRules.PROFILE_ID_REGEX.matches(candidate) && candidate !in taken) {
            return candidate
        }
    }
    return "profile-new"
}

internal fun validateNewProfile(
    rawName: String,
    rawId: String,
    rawDescription: String,
    existingIds: List<String>,
): NewProfileValidation {
    val name = rawName.trim()
    val id = rawId.trim()
    val description = rawDescription.trim()
    val nameError = if (name.isEmpty() || codePointCount(name) > ModelProfileRules.MAX_PROFILE_NAME ||
        name.any { it == '\r' || it == '\n' || it == '\u0000' }) {
        ResText.of(R.string.settings_model_profiles_err_name, ModelProfileRules.MAX_PROFILE_NAME)
    } else null
    val idError = when {
        !ModelProfileRules.PROFILE_ID_REGEX.matches(id) || id in ModelProfileRules.RESERVED_PROFILE_IDS ->
            ResText.of(R.string.settings_model_profiles_err_id)
        id in existingIds -> ResText.of(R.string.settings_model_profiles_err_id_duplicate, id)
        else -> null
    }
    val descriptionError = if (codePointCount(description) > ModelProfileRules.MAX_PROFILE_DESCRIPTION || description.contains('\u0000')) {
        ResText.of(R.string.settings_model_profiles_err_description, ModelProfileRules.MAX_PROFILE_DESCRIPTION)
    } else null
    val ok = nameError == null && idError == null && descriptionError == null
    return NewProfileValidation(
        ok = ok,
        id = id,
        name = name,
        description = description,
        nameError = nameError,
        idError = idError,
        descriptionError = descriptionError,
    )
}

internal sealed interface CaptureAndApplyResult {
    data object Applied : CaptureAndApplyResult
    data object CaptureFailed : CaptureAndApplyResult
    data object ApplyFailedAfterCapture : CaptureAndApplyResult
}

internal sealed interface SaveAndApplyResult {
    data object Applied : SaveAndApplyResult
    data object SaveFailed : SaveAndApplyResult
    data object ApplyFailedAfterSave : SaveAndApplyResult
}

internal data class ModelProfilesState(
    val view: ModelProfilesView? = null,
    val loading: Boolean = false,
    val busyAction: ModelProfileBusyAction? = null,
    val unsupported: Boolean = false,
    val error: ResText? = null,
    val actionError: ResText? = null,
    val conflict: Boolean = false,
) {
    val busy: Boolean get() = busyAction != null
}

internal class ModelProfilesModel(private val api: ModelConfiguration) {
    private val mutable = MutableStateFlow(ModelProfilesState())
    val state = mutable.asStateFlow()

    suspend fun load(): ModelProfilesView? {
        if (state.value.loading) return state.value.view
        mutable.update { it.copy(loading = true) }
        return try {
            val view = api.profiles()
            if (view == null) {
                mutable.update { it.copy(view = null, unsupported = true, error = null, conflict = false) }
            } else {
                mutable.update { it.copy(view = view, unsupported = false, error = null, conflict = false) }
            }
            view
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_src_read_failed, failureReasonText(error))) }
            null
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    suspend fun apply(id: String): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Apply, actionError = null, conflict = false) }
        return try {
            val view = api.applyProfile(id)
            mutable.update { it.copy(view = view, unsupported = false, error = null, actionError = null, conflict = false) }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun rollback(): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Rollback, actionError = null, conflict = false) }
        return try {
            val view = api.rollbackProfile()
            mutable.update { it.copy(view = view, unsupported = false, error = null, actionError = null, conflict = false) }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun save(id: String, input: ModelProfileSaveInput): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Save, actionError = null, conflict = false) }
        return try {
            when (val result = api.saveProfile(id, input)) {
                is ModelProfileSave.Saved -> {
                    mutable.update { it.copy(view = result.view, unsupported = false, error = null, actionError = null, conflict = false) }
                    true
                }
                ModelProfileSave.Conflict -> {
                    mutable.update { it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict)) }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun capture(profile: ModelProfile, revision: Long? = null): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Capture, actionError = null, conflict = false) }
        val rev = revision ?: state.value.view?.revision ?: 0L
        return try {
            val input = ModelProfileSaveInput.capture(
                revision = rev,
                name = profile.name,
                description = profile.description,
            )
            when (val result = api.saveProfile(profile.id, input)) {
                is ModelProfileSave.Saved -> {
                    mutable.update { it.copy(view = result.view, unsupported = false, error = null, actionError = null, conflict = false) }
                    true
                }
                ModelProfileSave.Conflict -> {
                    mutable.update {
                        it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict_capture))
                    }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun captureActiveAndApply(activeProfile: ModelProfile, targetProfile: ModelProfile): CaptureAndApplyResult {
        if (state.value.busy) return CaptureAndApplyResult.CaptureFailed
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.CaptureAndApply, actionError = null, conflict = false) }
        val rev = state.value.view?.revision ?: 0L
        return try {
            val input = ModelProfileSaveInput.capture(
                revision = rev,
                name = activeProfile.name,
                description = activeProfile.description,
            )
            val captured = try {
                api.saveProfile(activeProfile.id, input)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
                return CaptureAndApplyResult.CaptureFailed
            }
            when (captured) {
                ModelProfileSave.Conflict -> {
                    mutable.update {
                        it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict_capture))
                    }
                    return CaptureAndApplyResult.CaptureFailed
                }
                is ModelProfileSave.Saved -> {
                    mutable.update {
                        it.copy(view = captured.view, unsupported = false, error = null, actionError = null, conflict = false)
                    }
                }
            }
            try {
                val applied = api.applyProfile(targetProfile.id)
                mutable.update {
                    it.copy(view = applied, unsupported = false, error = null, actionError = null, conflict = false)
                }
                CaptureAndApplyResult.Applied
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                mutable.update {
                    it.copy(
                        actionError = ResText.of(
                            R.string.settings_model_profiles_apply_failed_after_capture,
                            activeProfile.displayName,
                            failureReasonText(error),
                        ),
                    )
                }
                CaptureAndApplyResult.ApplyFailedAfterCapture
            }
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun saveAndApply(id: String, input: ModelProfileSaveInput): SaveAndApplyResult {
        if (state.value.busy) return SaveAndApplyResult.SaveFailed
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.SaveAndApply, actionError = null, conflict = false) }
        return try {
            val saved = try {
                api.saveProfile(id, input)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
                return SaveAndApplyResult.SaveFailed
            }
            when (saved) {
                ModelProfileSave.Conflict -> {
                    mutable.update { it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict)) }
                    return SaveAndApplyResult.SaveFailed
                }
                is ModelProfileSave.Saved -> {
                    mutable.update { it.copy(view = saved.view, unsupported = false, error = null, actionError = null, conflict = false) }
                }
            }
            try {
                val applied = api.applyProfile(id)
                mutable.update { it.copy(view = applied, unsupported = false, error = null, actionError = null, conflict = false) }
                SaveAndApplyResult.Applied
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                mutable.update {
                    it.copy(
                        actionError = ResText.of(
                            R.string.settings_model_profiles_apply_failed_after_save,
                            failureReasonText(error),
                        ),
                    )
                }
                SaveAndApplyResult.ApplyFailedAfterSave
            }
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun create(id: String, name: String, description: String): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Create, actionError = null, conflict = false) }
        val rev = state.value.view?.revision ?: 0L
        return try {
            val input = ModelProfileSaveInput.capture(
                revision = rev,
                name = name.trim(),
                description = description.trim(),
            )
            when (val result = api.saveProfile(id, input)) {
                is ModelProfileSave.Saved -> {
                    mutable.update { it.copy(view = result.view, unsupported = false, error = null, actionError = null, conflict = false) }
                    true
                }
                ModelProfileSave.Conflict -> {
                    mutable.update { it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict)) }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(actionError = ResText.of(R.string.settings_src_not_saved, failureReasonText(error))) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun deactivate(): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Deactivate, actionError = null, conflict = false) }
        return try {
            val view = api.deactivateProfile()
            mutable.update { it.copy(view = view, unsupported = false, error = null, actionError = null, conflict = false) }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val status = (error as? HubFailure)?.status
            val unsupported = error is ModelConfigurationUnsupported || status == 404 || status == 405
            val err = if (unsupported) {
                ResText.of(R.string.settings_model_profiles_unsupported_deactivate)
            } else {
                ResText.of(R.string.settings_src_not_saved, failureReasonText(error))
            }
            mutable.update { it.copy(actionError = err) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    suspend fun delete(id: String, revision: Long? = null): Boolean {
        if (state.value.busy) return false
        mutable.update { it.copy(busyAction = ModelProfileBusyAction.Delete, actionError = null, conflict = false) }
        val rev = revision ?: state.value.view?.revision
        return try {
            when (val result = api.deleteProfile(id, rev)) {
                is ModelProfileSave.Saved -> {
                    mutable.update { it.copy(view = result.view, unsupported = false, error = null, actionError = null, conflict = false) }
                    true
                }
                ModelProfileSave.Conflict -> {
                    mutable.update {
                        it.copy(conflict = true, actionError = ResText.of(R.string.settings_model_profiles_conflict_delete))
                    }
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val status = (error as? HubFailure)?.status
            val unsupported = error is ModelConfigurationUnsupported || status == 404 || status == 405
            val err = if (unsupported) {
                ResText.of(R.string.settings_model_profiles_unsupported_delete)
            } else {
                ResText.of(R.string.settings_src_not_saved, failureReasonText(error))
            }
            mutable.update { it.copy(actionError = err) }
            false
        } finally {
            mutable.update { it.copy(busyAction = null) }
        }
    }

    fun clearErrors() {
        mutable.update { it.copy(error = null, actionError = null, conflict = false) }
    }
}
