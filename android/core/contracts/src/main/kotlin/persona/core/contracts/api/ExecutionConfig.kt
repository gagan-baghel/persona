@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.coroutines.withContext
import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.ModelPick
import persona.core.contracts.WireSerializer

/**
 * Four-dimension execution contract (`GET /api/v1/execution/catalog`, `POST /api/v1/execution/validate`,
 * `GET/PUT/DELETE /api/v1/execution/channels`, `POST /api/v1/execution/channels/rollback`;
 * docs/assistant/execution-spec.md). Older hubs without these routes answer 404, which read methods surface as null.
 */
interface ExecutionConfig {
    /** Pin every subsequent request to [manager] via [RequestManager]. */
    fun forManager(manager: String): ExecutionConfig {
        require(manager.isNotBlank())
        val source = this
        val owner = RequestManager(manager)
        return object : ExecutionConfig {
            override fun forManager(manager: String) = source.forManager(manager)
            override suspend fun catalog(machine: String?) = withContext(owner) { source.catalog(machine) }
            override suspend fun validate(spec: ExecutionSpec, machine: String?) =
                withContext(owner) { source.validate(spec, machine) }
            override suspend fun channels() = withContext(owner) { source.channels() }
            override suspend fun saveChannel(config: ChannelConfig, revision: Long?) =
                withContext(owner) { source.saveChannel(config, revision) }
            override suspend fun deleteChannel(name: String, revision: Long?) =
                withContext(owner) { source.deleteChannel(name, revision) }
            override suspend fun rollbackChannels(revision: Long?) =
                withContext(owner) { source.rollbackChannels(revision) }
            override suspend fun discovered(machine: String?) =
                withContext(owner) { source.discovered(machine) }
            override suspend fun saveDiscovered(update: DiscoveredOptInUpdate) =
                withContext(owner) { source.saveDiscovered(update) }
        }
    }

    /** `GET /api/v1/execution/catalog` (`?machine=` adds per-alias verdicts); null on 404 (older hub). */
    suspend fun catalog(machine: String? = null): ExecutionCatalog?

    /** `POST /api/v1/execution/validate`; null on 404 (older hub). */
    suspend fun validate(spec: ExecutionSpec, machine: String? = null): CombinationVerdict?

    /** `GET /api/v1/execution/channels`; null on 404 (older hub). */
    suspend fun channels(): ChannelCatalogView?

    /** `PUT /api/v1/execution/channels/{name}` with optional [revision]; 409 returns [ExecutionChannelMutation.Conflict]. */
    suspend fun saveChannel(config: ChannelConfig, revision: Long? = null): ExecutionChannelMutation

    /** `DELETE /api/v1/execution/channels/{name}` with optional [revision]; 409 returns [ExecutionChannelDelete.Conflict]. */
    suspend fun deleteChannel(name: String, revision: Long? = null): ExecutionChannelDelete

    /** `POST /api/v1/execution/channels/rollback` (null [revision] restores the newest point); 409 returns Conflict. */
    suspend fun rollbackChannels(revision: Long? = null): ExecutionChannelRollback

    /** `GET /api/v1/execution/discovered`: auto-scanned external local tools per computer; null on 404 (older hub). */
    suspend fun discovered(machine: String? = null): DiscoveredToolsResponse? = null

    /** `PUT /api/v1/execution/discovered`: enable or disable one discovered external local tool. */
    suspend fun saveDiscovered(update: DiscoveredOptInUpdate): DiscoveredToolsResponse = throw UnsupportedOperationException()
}

/** Four-dimension execution spec (`proto.ExecutionSpec`); blank dimensions are inherited by the hub. */
@KeepGeneratedSerializer
@Serializable(with = ExecutionSpecSerializer::class)
data class ExecutionSpec(
    @SerialName("runtime") val runtime: String? = null,
    @SerialName("channel") val channel: String? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
) {
    fun cleaned(): ExecutionSpec = ExecutionSpec(
        runtime = runtime?.trim()?.takeIf(String::isNotEmpty),
        channel = channel?.trim()?.takeIf(String::isNotEmpty),
        model = model?.trim()?.takeIf(String::isNotEmpty),
        effort = effort?.trim()?.takeIf(String::isNotEmpty),
    )

    fun isEmpty(): Boolean =
        runtime.isNullOrBlank() && channel.isNullOrBlank() && model.isNullOrBlank() && effort.isNullOrBlank()

    fun toJson(): JsonObject = buildJsonObject {
        runtime?.trim()?.takeIf(String::isNotEmpty)?.let { put("runtime", it) }
        channel?.trim()?.takeIf(String::isNotEmpty)?.let { put("channel", it) }
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
    }
}

/** One runtime's declared capabilities (`proto.RuntimeCapability`). */
@KeepGeneratedSerializer
@Serializable(with = RuntimeCapabilitySerializer::class)
data class RuntimeCapability(
    @SerialName("runtime") val runtime: String = "",
    @SerialName("protocols") val protocols: List<String> = emptyList(),
    @SerialName("effort_via") val effortVia: String? = null,
    @SerialName("efforts") val efforts: List<String> = emptyList(),
    @SerialName("live_switch") val liveSwitch: List<String> = emptyList(),
    @SerialName("managed") val managed: Boolean = false,
)

/** One protocol edge a channel serves a model over (`proto.ChannelEdge`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelEdgeSerializer::class)
data class ChannelEdge(
    @SerialName("protocol") val protocol: String = "",
    @SerialName("tier") val tier: String = "",
    @SerialName("wire_model") val wireModel: String? = null,
    @SerialName("effort_via") val effortVia: String? = null,
    @SerialName("warnings") val warnings: List<String> = emptyList(),
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("protocol", protocol)
        put("tier", tier)
        wireModel?.takeIf(String::isNotBlank)?.let { put("wire_model", it) }
        effortVia?.takeIf(String::isNotBlank)?.let { put("effort_via", it) }
        if (warnings.isNotEmpty()) put("warnings", JsonArray(warnings.map(::JsonPrimitive)))
    }
}

/** One model a channel lists (`proto.ChannelModel`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelModelSerializer::class)
data class ChannelModel(
    @SerialName("canonical") val canonical: String = "",
    @SerialName("name") val name: String? = null,
    @SerialName("efforts") val efforts: List<String> = emptyList(),
    @SerialName("default_effort") val defaultEffort: String? = null,
    @SerialName("context_window") val contextWindow: Int = 0,
    @SerialName("max_output_tokens") val maxOutputTokens: Int = 0,
    @SerialName("quota_pool") val quotaPool: String? = null,
    @SerialName("edges") val edges: List<ChannelEdge> = emptyList(),
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("canonical", canonical)
        name?.takeIf(String::isNotBlank)?.let { put("name", it) }
        if (efforts.isNotEmpty()) put("efforts", JsonArray(efforts.map(::JsonPrimitive)))
        defaultEffort?.takeIf(String::isNotBlank)?.let { put("default_effort", it) }
        if (contextWindow > 0) put("context_window", contextWindow)
        if (maxOutputTokens > 0) put("max_output_tokens", maxOutputTokens)
        quotaPool?.takeIf(String::isNotBlank)?.let { put("quota_pool", it) }
        if (edges.isNotEmpty()) put("edges", buildJsonArray { edges.forEach { add(it.toJson()) } })
    }
}

/** Usage quota pool declared on a channel (`proto.ChannelQuota`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelQuotaSerializer::class)
data class ChannelQuota(
    @SerialName("source") val source: String = "",
    @SerialName("provider") val provider: String = "",
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("source", source)
        put("provider", provider)
    }
}

/** Channel supply entry in `ExecutionCatalog` (`proto.ChannelSupply`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelSupplySerializer::class)
data class ChannelSupply(
    @SerialName("name") val name: String = "",
    @SerialName("display_name") val displayName: String? = null,
    @SerialName("kind") val kind: String = "",
    @SerialName("runtimes") val runtimes: List<String> = emptyList(),
    @SerialName("endpoints") val endpoints: List<String> = emptyList(),
    @SerialName("models") val models: List<ChannelModel> = emptyList(),
    @SerialName("quota") val quota: ChannelQuota? = null,
    @SerialName("aliases") val aliases: List<String> = emptyList(),
    @SerialName("rev") val rev: String? = null,
)

/** Per-computer runtime and channel readiness (`proto.MachineReadiness`). */
@KeepGeneratedSerializer
@Serializable(with = MachineReadinessSerializer::class)
data class MachineReadiness(
    @SerialName("machine") val machine: String = "",
    @SerialName("name") val name: String? = null,
    @SerialName("online") val online: Boolean = false,
    @SerialName("known") val known: Boolean = false,
    @SerialName("runtimes") val runtimes: List<String> = emptyList(),
    @SerialName("channels") val channels: List<String> = emptyList(),
)

/** One localized reason returned in a combination verdict (`proto.CombinationReason`). */
@KeepGeneratedSerializer
@Serializable(with = CombinationReasonSerializer::class)
data class CombinationReason(
    @SerialName("code") val code: String = "",
    @SerialName("dimension") val dimension: String? = null,
    @SerialName("text") val text: String = "",
)

/** Hub judgement for one execution combination (`proto.CombinationVerdict`). */
@KeepGeneratedSerializer
@Serializable(with = CombinationVerdictSerializer::class)
data class CombinationVerdict(
    @SerialName("spec") val spec: ExecutionSpec = ExecutionSpec(),
    @SerialName("level") val level: String = "",
    @SerialName("tier") val tier: String? = null,
    @SerialName("protocol") val protocol: String? = null,
    @SerialName("wire_model") val wireModel: String? = null,
    @SerialName("wire_effort") val wireEffort: String? = null,
    @SerialName("launcher") val launcher: String? = null,
    @SerialName("recommended") val recommended: Boolean = false,
    @SerialName("reasons") val reasons: List<CombinationReason> = emptyList(),
    @SerialName("alternatives") val alternatives: List<ExecutionSpec> = emptyList(),
) {
    val isBlocked: Boolean get() = level == LEVEL_BLOCKED
    val isAllowed: Boolean get() = level == LEVEL_ALLOWED
    val isNotice: Boolean get() = level == LEVEL_NOTICE
    val isBridgedExperimental: Boolean
        get() = tier == TIER_BRIDGED_EXPERIMENTAL || reasons.any { it.code == REASON_BRIDGED_EXPERIMENTAL }

    companion object {
        const val LEVEL_ALLOWED = "allowed"
        const val LEVEL_NOTICE = "notice"
        const val LEVEL_BLOCKED = "blocked"
        const val TIER_NATIVE = "native"
        const val TIER_BRIDGED_STABLE = "bridged_stable"
        const val TIER_BRIDGED_EXPERIMENTAL = "bridged_experimental"
        const val REASON_BRIDGED_EXPERIMENTAL = "bridged_experimental"
    }
}

/** Launcher alias mapping (`proto.LauncherAlias`). */
@KeepGeneratedSerializer
@Serializable(with = LauncherAliasSerializer::class)
data class LauncherAlias(
    @SerialName("launcher") val launcher: String = "",
    @SerialName("spec") val spec: ExecutionSpec = ExecutionSpec(),
)

/** `GET /api/v1/execution/catalog` response (`proto.ExecutionCatalog`). */
@KeepGeneratedSerializer
@Serializable(with = ExecutionCatalogSerializer::class)
data class ExecutionCatalog(
    @SerialName("runtimes") val runtimes: List<RuntimeCapability> = emptyList(),
    @SerialName("channels") val channels: List<ChannelSupply> = emptyList(),
    @SerialName("machines") val machines: List<MachineReadiness> = emptyList(),
    @SerialName("aliases") val aliases: List<LauncherAlias> = emptyList(),
    @SerialName("combinations") val combinations: List<CombinationVerdict> = emptyList(),
)

/** Runtime-to-launcher binding on a managed channel (`proto.ChannelBinding`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelBindingSerializer::class)
data class ChannelBinding(
    @SerialName("runtime") val runtime: String = "",
    @SerialName("alias") val alias: String = "",
    @SerialName("api") val api: String? = null,
    @SerialName("base_url") val baseUrl: String? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("effort") val effort: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("runtime", runtime.trim())
        put("alias", alias.trim())
        api?.trim()?.takeIf(String::isNotEmpty)?.let { put("api", it) }
        baseUrl?.trim()?.takeIf(String::isNotEmpty)?.let { put("base_url", it) }
        model?.trim()?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        effort?.trim()?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
    }
}

/**
 * Managed channel view and edit payload (`proto.ChannelConfig`).
 * `apiKey` and `headers` are write-only; read views expose only `hasKey` / `hasHeaders` and key metadata.
 */
@KeepGeneratedSerializer
@Serializable(with = ChannelConfigSerializer::class)
data class ChannelConfig(
    @SerialName("name") val name: String = "",
    @SerialName("display_name") val displayName: String? = null,
    @SerialName("base_url") val baseUrl: String = "",
    @SerialName("api_key") val apiKey: String? = null,
    @SerialName("api_key_reference") val apiKeyReference: String? = null,
    @SerialName("has_key") val hasKey: Boolean = false,
    @SerialName("key_source") val keySource: String? = null,
    @SerialName("key_provider") val keyProvider: String? = null,
    @SerialName("key_fp_short") val keyFpShort: String? = null,
    @SerialName("key_rotated_at") val keyRotatedAt: String? = null,
    @SerialName("headers") val headers: String? = null,
    @SerialName("has_headers") val hasHeaders: Boolean = false,
    @SerialName("auth") val auth: String? = null,
    @SerialName("proxy") val proxy: String? = null,
    @SerialName("no_proxy") val noProxy: String? = null,
    @SerialName("share") val share: String? = null,
    @SerialName("scope_machines") val scopeMachines: List<String> = emptyList(),
    @SerialName("delivery") val delivery: String? = null,
    @SerialName("endpoints") val endpoints: List<String> = emptyList(),
    @SerialName("models") val models: List<ChannelModel> = emptyList(),
    @SerialName("quota") val quota: ChannelQuota? = null,
    @SerialName("bindings") val bindings: List<ChannelBinding> = emptyList(),
    @SerialName("replace_launchers") val replaceLaunchers: List<String> = emptyList(),
    @SerialName("rev") val rev: String? = null,
    @SerialName("updated") val updated: String? = null,
) {
    /**
     * Serializable PUT body: omits read-only metadata (`has_key`, `has_headers`, `key_*`, `rev`, `updated`) and
     * omits blank `api_key`, `api_key_reference`, and `headers` so stored secrets are preserved untouched.
     */
    fun toWriteJson(revision: Long? = null): JsonObject = buildJsonObject {
        put("name", name.trim())
        displayName?.trim()?.takeIf(String::isNotEmpty)?.let { put("display_name", it) }
        put("base_url", baseUrl.trim())
        apiKey?.trim()?.takeIf(String::isNotEmpty)?.let { put("api_key", it) }
        apiKeyReference?.trim()?.takeIf(String::isNotEmpty)?.let { put("api_key_reference", it) }
        headers?.trim()?.takeIf(String::isNotEmpty)?.let { put("headers", it) }
        auth?.trim()?.takeIf(String::isNotEmpty)?.let { put("auth", it) }
        proxy?.trim()?.takeIf(String::isNotEmpty)?.let { put("proxy", it) }
        noProxy?.trim()?.takeIf(String::isNotEmpty)?.let { put("no_proxy", it) }
        share?.trim()?.takeIf(String::isNotEmpty)?.let { put("share", it) }
        if (scopeMachines.isNotEmpty()) put("scope_machines", JsonArray(scopeMachines.map(::JsonPrimitive)))
        delivery?.trim()?.takeIf(String::isNotEmpty)?.let { put("delivery", it) }
        put("endpoints", JsonArray(endpoints.map(::JsonPrimitive)))
        if (models.isNotEmpty()) put("models", buildJsonArray { models.forEach { add(it.toJson()) } })
        quota?.let { put("quota", it.toJson()) }
        put("bindings", buildJsonArray { bindings.forEach { add(it.toJson()) } })
        if (replaceLaunchers.isNotEmpty()) put("replace_launchers", JsonArray(replaceLaunchers.map(::JsonPrimitive)))
        revision?.let { put("revision", it) }
    }
}

/** One channel ledger rollback point (`proto.ChannelRevision`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelRevisionSerializer::class)
data class ChannelRevision(
    @SerialName("revision") val revision: Long = 0L,
    @SerialName("at") val at: String = "",
    @SerialName("action") val action: String = "",
    @SerialName("channel") val channel: String? = null,
    @SerialName("channels") val channels: List<String> = emptyList(),
)

/** `GET /api/v1/execution/channels` response (`proto.ChannelCatalogView`). */
@KeepGeneratedSerializer
@Serializable(with = ChannelCatalogViewSerializer::class)
data class ChannelCatalogView(
    @SerialName("revision") val revision: Long = 0L,
    @SerialName("channels") val channels: List<ChannelConfig> = emptyList(),
    @SerialName("rollbacks") val rollbacks: List<ChannelRevision> = emptyList(),
)

/** A conversation's last turn that completed without error (`proto.LastGoodSpec`). */
@KeepGeneratedSerializer
@Serializable(with = LastGoodSpecSerializer::class)
data class LastGoodSpec(
    @SerialName("spec") val spec: ExecutionSpec = ExecutionSpec(),
    @SerialName("launcher") val launcher: String = "",
    @SerialName("machine") val machine: String = "",
    @SerialName("at") val at: String = "",
)

/** Response of `POST /api/v1/assistant/conversations/{id}/model/restore`. */
@KeepGeneratedSerializer
@Serializable(with = LastGoodRestoreSerializer::class)
data class LastGoodRestore(
    @SerialName("ok") val ok: Boolean = false,
    @SerialName("model_pick") val modelPick: ModelPick? = null,
    @SerialName("last_good") val lastGood: LastGoodSpec? = null,
)

/** Result of `PUT /api/v1/execution/channels/{name}`. */
sealed interface ExecutionChannelMutation {
    data class Saved(val revision: Long, val channel: ChannelConfig? = null) : ExecutionChannelMutation
    data object Conflict : ExecutionChannelMutation
}

/** Result of `DELETE /api/v1/execution/channels/{name}`. */
sealed interface ExecutionChannelDelete {
    data class Deleted(val revision: Long) : ExecutionChannelDelete
    data object Conflict : ExecutionChannelDelete
}

/** Result of `POST /api/v1/execution/channels/rollback`. */
sealed interface ExecutionChannelRollback {
    data class RolledBack(val revision: Long) : ExecutionChannelRollback
    data object Conflict : ExecutionChannelRollback
}

/** Stored opt-in entry for a discovered external tool (`proto.DiscoveredOptInEntry`). */
@KeepGeneratedSerializer
@Serializable(with = DiscoveredOptInEntrySerializer::class)
data class DiscoveredOptInEntry(
    @SerialName("key") val key: String? = null,
    @SerialName("machine") val machine: String = "",
    @SerialName("source") val source: String? = null,
    @SerialName("launcher") val launcher: String? = null,
    @SerialName("enabled") val enabled: Boolean = false,
    @SerialName("auto_grandfathered") val autoGrandfathered: Boolean = false,
    @SerialName("reason") val reason: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
)

/** One discovered external local tool on a computer (`proto.DiscoveredToolView`). */
@KeepGeneratedSerializer
@Serializable(with = DiscoveredToolViewSerializer::class)
data class DiscoveredToolView(
    @SerialName("key") val key: String = "",
    @SerialName("machine") val machine: String = "",
    @SerialName("machine_name") val machineName: String? = null,
    @SerialName("online") val online: Boolean = false,
    @SerialName("launcher") val launcher: String = "",
    @SerialName("display_name") val displayName: String? = null,
    @SerialName("agent") val agent: String? = null,
    @SerialName("source") val source: String = "",
    @SerialName("source_kind") val sourceKind: String = "shell_path",
    @SerialName("enabled") val enabled: Boolean = false,
    @SerialName("hidden") val hidden: Boolean = false,
    @SerialName("auto_grandfathered") val autoGrandfathered: Boolean = false,
    @SerialName("reason") val reason: String? = null,
    @SerialName("references") val references: List<String> = emptyList(),
    @SerialName("updated_at") val updatedAt: String? = null,
) {
    val rowKey: String get() = "$machine\u0000$source\u0000$launcher"
    val title: String get() = displayName?.takeIf(String::isNotBlank) ?: launcher
}

/** One computer's discovered external tools (`proto.DiscoveredMachineView`). */
@KeepGeneratedSerializer
@Serializable(with = DiscoveredMachineViewSerializer::class)
data class DiscoveredMachineView(
    @SerialName("machine") val machine: String = "",
    @SerialName("name") val name: String? = null,
    @SerialName("online") val online: Boolean = false,
    @SerialName("tools") val tools: List<DiscoveredToolView> = emptyList(),
)

/** Response of `GET` / `PUT /api/v1/execution/discovered`. */
@KeepGeneratedSerializer
@Serializable(with = DiscoveredToolsResponseSerializer::class)
data class DiscoveredToolsResponse(
    @SerialName("ok") val ok: Boolean = true,
    @SerialName("version") val version: Int = 1,
    @SerialName("tools") val tools: List<DiscoveredToolView> = emptyList(),
    @SerialName("machines") val machines: List<DiscoveredMachineView> = emptyList(),
    @SerialName("entries") val entries: List<DiscoveredOptInEntry> = emptyList(),
)

/** Single toggle payload for `PUT /api/v1/execution/discovered`. */
data class DiscoveredOptInUpdate(
    val machine: String,
    val source: String? = null,
    val launcher: String? = null,
    val enabled: Boolean,
    val reason: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("machine", machine)
        source?.takeIf(String::isNotBlank)?.let { put("source", it) }
        launcher?.takeIf(String::isNotBlank)?.let { put("launcher", it) }
        put("enabled", enabled)
        reason?.takeIf(String::isNotBlank)?.let { put("reason", it) }
    }
}

object ExecutionSpecSerializer : WireSerializer<ExecutionSpec>(ExecutionSpec.generatedSerializer())
object RuntimeCapabilitySerializer : WireSerializer<RuntimeCapability>(RuntimeCapability.generatedSerializer())
object ChannelEdgeSerializer : WireSerializer<ChannelEdge>(ChannelEdge.generatedSerializer())
object ChannelModelSerializer : WireSerializer<ChannelModel>(ChannelModel.generatedSerializer())
object ChannelQuotaSerializer : WireSerializer<ChannelQuota>(ChannelQuota.generatedSerializer())
object ChannelSupplySerializer : WireSerializer<ChannelSupply>(ChannelSupply.generatedSerializer())
object MachineReadinessSerializer : WireSerializer<MachineReadiness>(MachineReadiness.generatedSerializer())
object CombinationReasonSerializer : WireSerializer<CombinationReason>(CombinationReason.generatedSerializer())
object CombinationVerdictSerializer : WireSerializer<CombinationVerdict>(CombinationVerdict.generatedSerializer())
object LauncherAliasSerializer : WireSerializer<LauncherAlias>(LauncherAlias.generatedSerializer())
object ExecutionCatalogSerializer : WireSerializer<ExecutionCatalog>(ExecutionCatalog.generatedSerializer())
object ChannelBindingSerializer : WireSerializer<ChannelBinding>(ChannelBinding.generatedSerializer())
object ChannelConfigSerializer : WireSerializer<ChannelConfig>(ChannelConfig.generatedSerializer())
object ChannelRevisionSerializer : WireSerializer<ChannelRevision>(ChannelRevision.generatedSerializer())
object ChannelCatalogViewSerializer : WireSerializer<ChannelCatalogView>(ChannelCatalogView.generatedSerializer())
object LastGoodSpecSerializer : WireSerializer<LastGoodSpec>(LastGoodSpec.generatedSerializer())
object LastGoodRestoreSerializer : WireSerializer<LastGoodRestore>(LastGoodRestore.generatedSerializer())
object DiscoveredOptInEntrySerializer : WireSerializer<DiscoveredOptInEntry>(DiscoveredOptInEntry.generatedSerializer())
object DiscoveredToolViewSerializer : WireSerializer<DiscoveredToolView>(DiscoveredToolView.generatedSerializer())
object DiscoveredMachineViewSerializer : WireSerializer<DiscoveredMachineView>(DiscoveredMachineView.generatedSerializer())
object DiscoveredToolsResponseSerializer : WireSerializer<DiscoveredToolsResponse>(DiscoveredToolsResponse.generatedSerializer())
