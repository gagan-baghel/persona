@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.WireSerializer

/**
 * Model profiles (`GET/PUT /api/v1/model-profiles`, `POST .../apply`, `POST .../rollback`;
 * docs/assistant/model-profiles.md): named bundles of purpose bindings, managed launcher overrides,
 * and Agent presets (`tiers`) switched atomically in one step.
 */
@KeepGeneratedSerializer
@Serializable(with = ModelProfileLauncherModelsSerializer::class)
data class ModelProfileLauncherModels(
    @SerialName("model") val model: String? = null,
    @SerialName("small_model") val smallModel: String? = null,
    @SerialName("subagent_model") val subagentModel: String? = null,
    @SerialName("opus_model") val opusModel: String? = null,
    @SerialName("sonnet_model") val sonnetModel: String? = null,
    @SerialName("haiku_model") val haikuModel: String? = null,
    @SerialName("fable_model") val fableModel: String? = null,
    @SerialName("effort") val effort: String? = null,
) {
    /** Emits only non-null fields; an empty string explicitly clears the field on switch. */
    fun toJson(): JsonObject = buildJsonObject {
        model?.let { put("model", it) }
        smallModel?.let { put("small_model", it) }
        subagentModel?.let { put("subagent_model", it) }
        opusModel?.let { put("opus_model", it) }
        sonnetModel?.let { put("sonnet_model", it) }
        haikuModel?.let { put("haiku_model", it) }
        fableModel?.let { put("fable_model", it) }
        effort?.let { put("effort", it) }
    }

    fun isEmpty(): Boolean =
        model == null && smallModel == null && subagentModel == null && opusModel == null &&
            sonnetModel == null && haikuModel == null && fableModel == null && effort == null
}

@KeepGeneratedSerializer
@Serializable(with = ModelProfileTierSerializer::class)
data class ModelProfileTier(
    @SerialName("launcher") val launcher: String = "",
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
    @SerialName("runtime") val runtime: String? = null,
    @SerialName("channel") val channel: String? = null,
    @SerialName("speed") val speed: String? = null,
    @SerialName("permission_mode") val permissionMode: String? = null,
    @SerialName("description") val description: String? = null,
    @SerialName("orchestrator") val orchestrator: OrchestratorConfig? = null,
    @SerialName("display_name") val displayName: String? = null,
    @SerialName("prompt") val prompt: String? = null,
    @SerialName("candidates") val candidates: List<ModelProfileTierCandidate> = emptyList(),
    @SerialName("aliases") val aliases: List<String> = emptyList(),
    @SerialName("host") val host: String? = null,
    @SerialName("candidate_policy") val candidatePolicy: String? = null,
    /** "always" when the assistant must hand this role's work to an Agent; the default "prefer" is stored as "". */
    @SerialName("delegation_mode") val delegationMode: String? = null,
    /** A hard role constraint: every dispatch on this role runs read-only (absent or false: unchanged). */
    @SerialName("readonly") val readonly: Boolean? = null,
) {
    fun firstCandidate() = ModelProfileTierCandidate(launcher, model, effort, runtime, channel, speed, permissionMode, orchestrator)

    /**
     * [roleContract]: a role save always names `candidate_policy`, `delegation_mode` and `readonly`, including their
     * default spellings ("" / "" / false), so clearing an opt-in on the hub is possible. A profile save only names the
     * values it sets, leaving an omitted field as the hub stored it (docs/assistant/model-profiles.md).
     */
    fun toJson(roleContract: Boolean = false): JsonObject = buildJsonObject {
        firstCandidate().toJson().forEach { (name, value) -> put(name, value) }
        description?.let { put("description", it) }
        displayName?.let { put("display_name", it) }
        prompt?.let { put("prompt", it) }
        if (candidates.isNotEmpty()) put("candidates", JsonArray(candidates.map { it.toJson() }))
        if (aliases.isNotEmpty()) put("aliases", JsonArray(aliases.map(::JsonPrimitive)))
        host?.let { put("host", it) }
        if (roleContract) {
            put("candidate_policy", if (candidatePolicy == "ordered") "ordered" else "")
            put("delegation_mode", if (delegationMode == "always") "always" else "")
            put("readonly", readonly == true)
        } else {
            candidatePolicy?.takeIf(String::isNotBlank)?.let { put("candidate_policy", it) }
            delegationMode?.takeIf(String::isNotBlank)?.let { put("delegation_mode", it) }
            if (readonly == true) put("readonly", true)
        }
    }
}

@KeepGeneratedSerializer
@Serializable(with = ModelProfileTierCandidateSerializer::class)
data class ModelProfileTierCandidate(
    @SerialName("launcher") val launcher: String = "",
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
    @SerialName("runtime") val runtime: String? = null,
    @SerialName("channel") val channel: String? = null,
    @SerialName("speed") val speed: String? = null,
    @SerialName("permission_mode") val permissionMode: String? = null,
    @SerialName("orchestrator") val orchestrator: OrchestratorConfig? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("launcher", launcher)
        model?.takeIf(String::isNotBlank)?.let { put("model", it) }
        effort?.takeIf(String::isNotBlank)?.let { put("effort", it) }
        runtime?.takeIf(String::isNotBlank)?.let { put("runtime", it) }
        channel?.takeIf(String::isNotBlank)?.let { put("channel", it) }
        speed?.trim()?.takeIf { it.isNotEmpty() && it != "standard" }?.let { put("speed", it) }
        permissionMode?.takeIf(String::isNotBlank)?.let { put("permission_mode", it) }
        orchestrator?.normalized()?.let { put("orchestrator", it.toJson()) }
    }
}

@KeepGeneratedSerializer
@Serializable(with = ProfileActorSerializer::class)
data class ProfileActor(
    @SerialName("kind") val kind: String = "",
    @SerialName("name") val name: String? = null,
)

@KeepGeneratedSerializer
@Serializable(with = ModelProfileEventSerializer::class)
data class ModelProfileEvent(
    @SerialName("at") val at: String = "",
    @SerialName("action") val action: String = "",
    @SerialName("from") val from: String? = null,
    @SerialName("to") val to: String? = null,
    @SerialName("by") val by: ProfileActor = ProfileActor(),
    @SerialName("changed") val changed: List<String> = emptyList(),
)

@KeepGeneratedSerializer
@Serializable(with = ModelProfileSerializer::class)
data class ModelProfile(
    @SerialName("id") val id: String,
    @SerialName("name") val name: String = "",
    @SerialName("description") val description: String? = null,
    @SerialName("purposes") val purposes: Map<String, ModelBinding> = emptyMap(),
    @SerialName("launchers") val launchers: Map<String, ModelProfileLauncherModels> = emptyMap(),
    @SerialName("tiers") val tiers: Map<String, ModelProfileTier> = emptyMap(),
    @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("active") val active: Boolean = false,
    @SerialName("changes") val changes: List<String> = emptyList(),
    @SerialName("purposes_resolved") val purposesResolved: Map<String, ResolvedBinding> = emptyMap(),
    @SerialName("tiers_resolved") val tiersResolved: Map<String, ResolvedBinding> = emptyMap(),
) {
    val displayName: String get() = name.ifBlank { id }
}

@KeepGeneratedSerializer
@Serializable(with = ModelProfileUndoSerializer::class)
data class ModelProfileUndo(
    @SerialName("to") val to: String? = null,
    @SerialName("at") val at: String? = null,
    @SerialName("changes") val changes: List<String> = emptyList(),
)

@KeepGeneratedSerializer
@Serializable(with = ModelProfilesViewSerializer::class)
data class ModelProfilesView(
    @SerialName("revision") val revision: Long = 0,
    @SerialName("active") val active: String? = null,
    @SerialName("at") val at: String? = null,
    @SerialName("by") val by: ProfileActor? = null,
    @SerialName("rollback") val rollback: ModelProfileUndo? = null,
    @SerialName("profiles") val profiles: List<ModelProfile> = emptyList(),
    @SerialName("events") val events: List<ModelProfileEvent> = emptyList(),
)

/**
 * Payload for `PUT /api/v1/model-profiles/{id}`. Strictly matches the server's `modelProfileInput`
 * (`DisallowUnknownFields`) and never emits credentials or `config_dir`.
 */
data class ModelProfileSaveInput(
    val revision: Long,
    val name: String,
    val description: String = "",
    val purposes: Map<String, ModelBinding>? = null,
    val launchers: Map<String, ModelProfileLauncherModels>? = null,
    val tiers: Map<String, ModelProfileTier>? = null,
    val capture: Boolean = false,
    val pinResolved: Boolean = false,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("revision", revision)
        put("name", name)
        description.takeIf(String::isNotEmpty)?.let { put("description", it) }
        purposes?.takeIf { it.isNotEmpty() }?.let { map ->
            put("purposes", buildJsonObject {
                map.forEach { (id, binding) ->
                    put(id, buildJsonObject {
                        binding.provider?.takeIf(String::isNotBlank)?.let { put("provider", it) }
                        binding.model?.takeIf(String::isNotBlank)?.let { put("model", it) }
                        binding.effort?.takeIf(String::isNotBlank)?.let { put("effort", it) }
                        binding.permissionMode?.takeIf(String::isNotBlank)?.let { put("permission_mode", it) }
                        binding.orchestrator?.normalized()?.let { put("orchestrator", it.toJson()) }
                    })
                }
            })
        }
        launchers?.filterValues { !it.isEmpty() }?.takeIf { it.isNotEmpty() }?.let { map ->
            put("launchers", buildJsonObject {
                map.forEach { (name, models) -> put(name, models.toJson()) }
            })
        }
        tiers?.takeIf { it.isNotEmpty() }?.let { map ->
            put("tiers", buildJsonObject {
                map.forEach { (name, tier) -> put(name, tier.toJson()) }
            })
        }
        if (capture) put("capture", true)
        if (pinResolved) put("pin_resolved", true)
    }

    companion object {
        /**
         * Minimal `PUT /api/v1/model-profiles/{id}` body with `capture: true`: replaces purpose bindings and
         * managed launcher overrides with the hub's live configuration while preserving [name], optional
         * [description], and existing Agent presets.
         */
        fun capture(revision: Long, name: String, description: String? = null): ModelProfileSaveInput =
            ModelProfileSaveInput(
                revision = revision,
                name = name.trim(),
                description = description?.trim().orEmpty(),
                capture = true,
                pinResolved = true,
            )
    }
}

sealed interface ModelProfileSave {
    data class Saved(val view: ModelProfilesView) : ModelProfileSave
    /** The revision moved on (another device saved first); nothing was written. */
    data object Conflict : ModelProfileSave
}

object ModelProfileLauncherModelsSerializer : WireSerializer<ModelProfileLauncherModels>(ModelProfileLauncherModels.generatedSerializer())
object ModelProfileTierSerializer : WireSerializer<ModelProfileTier>(ModelProfileTier.generatedSerializer())
object ModelProfileTierCandidateSerializer : WireSerializer<ModelProfileTierCandidate>(ModelProfileTierCandidate.generatedSerializer())
object ProfileActorSerializer : WireSerializer<ProfileActor>(ProfileActor.generatedSerializer())
object ModelProfileEventSerializer : WireSerializer<ModelProfileEvent>(ModelProfileEvent.generatedSerializer())
object ModelProfileSerializer : WireSerializer<ModelProfile>(ModelProfile.generatedSerializer())
object ModelProfileUndoSerializer : WireSerializer<ModelProfileUndo>(ModelProfileUndo.generatedSerializer())
object ModelProfilesViewSerializer : WireSerializer<ModelProfilesView>(ModelProfilesView.generatedSerializer())
