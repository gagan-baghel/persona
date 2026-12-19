package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.ProtocolCompatibility
import java.net.URI

/**
 * Thrown when the connected hub does not expose the capabilities management endpoints yet
 * (HTTP 404 / 405 / 501). Callers degrade gracefully while keeping the local skills list usable.
 */
class CapabilityUnsupportedException(
    message: String = "Capabilities management is not supported by this server",
) : Exception(message)

/** Thrown when the current pairing lacks owner/full access to manage capabilities (HTTP 403). */
class CapabilityForbiddenException(
    message: String = "Only full-access devices can manage capabilities",
) : Exception(message)

/** Thrown when pinning a high-sensitivity tool as eager is refused by the server (HTTP 422). */
class CapabilitySensitiveLockedException(
    message: String = "High-sensitivity tools stay on demand and cannot be pinned",
) : Exception(message)

/**
 * Thrown when `PUT /api/v1/assistant/capabilities/tool-surface` returns HTTP 409 because another
 * client changed the configured mode (`tool_surface_changed`) or `manager.json` overrides it
 * (`tool_surface_file_override`).
 */
class ToolSurfaceConflictException(
    val code: String? = null,
    message: String = "Tool surface setting changed elsewhere",
) : Exception(message) {
    val isFileOverride: Boolean get() = code == CODE_FILE_OVERRIDE

    companion object {
        const val CODE_CHANGED = "tool_surface_changed"
        const val CODE_FILE_OVERRIDE = "tool_surface_file_override"
    }
}

private fun <E : Enum<E>> closedWireSerializer(
    serialName: String,
    wireOf: (E) -> String,
    fromWire: (String?) -> E,
): KSerializer<E> = object : KSerializer<E> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor(serialName, PrimitiveKind.STRING)
    override fun serialize(encoder: Encoder, value: E) = encoder.encodeString(wireOf(value))
    override fun deserialize(decoder: Decoder): E = fromWire(decoder.decodeString())
}

/** Unit counted or pinned by the Manager (`server/internal/assistantwire/capabilities.go`). */
@Serializable(with = CapabilityUsageKindSerializer::class)
enum class CapabilityUsageKind(val wire: String) {
    TOOL("tool"),
    MCP_SERVER("mcp_server"),
    SKILL("skill"),
    CLI_TOOL("cli_tool"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityUsageKind {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityUsageKindSerializer : KSerializer<CapabilityUsageKind> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityUsageKind",
    CapabilityUsageKind::wire,
    CapabilityUsageKind::fromWire,
)

/** Owner's explicit loading override for a capability (`default`, `pinned`, `folded`). */
@Serializable(with = CapabilityPinModeSerializer::class)
enum class CapabilityPinMode(val wire: String) {
    DEFAULT("default"),
    PINNED("pinned"),
    FOLDED("folded"),
    UNKNOWN("unknown");

    companion object {
        val CHOICES: List<CapabilityPinMode> = listOf(DEFAULT, PINNED, FOLDED)

        fun fromWire(raw: String?): CapabilityPinMode {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityPinModeSerializer : KSerializer<CapabilityPinMode> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityPinMode",
    CapabilityPinMode::wire,
    CapabilityPinMode::fromWire,
)

/** Scene scope stored on a pin override (`main`, `leader`, `ordinary`, `space`, or `*` wildcard). */
@Serializable(with = CapabilityPinSceneSerializer::class)
enum class CapabilityPinScene(val wire: String) {
    MAIN("main"),
    LEADER("leader"),
    ORDINARY("ordinary"),
    SPACE("space"),
    WILDCARD("*"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityPinScene {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            if (normalized.isEmpty() || normalized == "*") return WILDCARD
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }

        fun fromScene(scene: CapabilityScene): CapabilityPinScene = when (scene) {
            CapabilityScene.MAIN -> MAIN
            CapabilityScene.LEADER -> LEADER
            CapabilityScene.ORDINARY -> ORDINARY
            CapabilityScene.SPACE -> SPACE
            CapabilityScene.ALL -> WILDCARD
            CapabilityScene.UNKNOWN -> UNKNOWN
        }
    }
}

object CapabilityPinSceneSerializer : KSerializer<CapabilityPinScene> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityPinScene",
    CapabilityPinScene::wire,
    CapabilityPinScene::fromWire,
)

/** Effective or default loading state of a capability (`eager`, `folded`, `excluded`, `aggregate`). */
@Serializable(with = CapabilityLoadingStateSerializer::class)
enum class CapabilityLoadingState(val wire: String) {
    EAGER("eager"),
    FOLDED("folded"),
    EXCLUDED("excluded"),
    AGGREGATE("aggregate"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityLoadingState {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityLoadingStateSerializer : KSerializer<CapabilityLoadingState> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityLoadingState",
    CapabilityLoadingState::wire,
    CapabilityLoadingState::fromWire,
)

/** Owner's role visibility decision (`allowed`, `disabled`). */
@Serializable(with = CapabilityVisibilitySerializer::class)
enum class CapabilityVisibility(val wire: String) {
    ALLOWED("allowed"),
    DISABLED("disabled"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityVisibility {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityVisibilitySerializer : KSerializer<CapabilityVisibility> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityVisibility",
    CapabilityVisibility::wire,
    CapabilityVisibility::fromWire,
)

/** Usage-driven loading recommendation (`pin`, `fold`, `none`). */
@Serializable(with = CapabilityRecommendationSerializer::class)
enum class CapabilityRecommendation(val wire: String) {
    PIN("pin"),
    FOLD("fold"),
    NONE("none"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityRecommendation {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityRecommendationSerializer : KSerializer<CapabilityRecommendation> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityRecommendation",
    CapabilityRecommendation::wire,
    CapabilityRecommendation::fromWire,
)

/** Analytics window for capability usage (`7d`, `30d`). */
@Serializable(with = CapabilityWindowSerializer::class)
enum class CapabilityWindow(val wire: String) {
    DAYS_7("7d"),
    DAYS_30("30d"),
    UNKNOWN("unknown");

    companion object {
        val CHOICES: List<CapabilityWindow> = listOf(DAYS_7, DAYS_30)

        fun fromWire(raw: String?): CapabilityWindow {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityWindowSerializer : KSerializer<CapabilityWindow> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityWindow",
    CapabilityWindow::wire,
    CapabilityWindow::fromWire,
)

/**
 * Capability report scene (`main`, `leader`, `ordinary`, `space`, `all`).
 * Editable scenes come first; [ALL] is the read-only cross-scene overview.
 */
@Serializable(with = CapabilitySceneSerializer::class)
enum class CapabilityScene(val wire: String) {
    MAIN("main"),
    LEADER("leader"),
    ORDINARY("ordinary"),
    SPACE("space"),
    ALL("all"),
    UNKNOWN("unknown");

    val isReadOnly: Boolean get() = this == ALL || this == UNKNOWN

    /** Maps an editable scene to the backend `ToolVisibilityRole`, or null for read-only scenes. */
    fun toVisibilityRole(): ToolVisibilityRole? = when (this) {
        MAIN -> ToolVisibilityRole.MAIN
        LEADER -> ToolVisibilityRole.LEADER
        ORDINARY, SPACE -> ToolVisibilityRole.ORDINARY
        ALL, UNKNOWN -> null
    }

    companion object {
        val CHOICES: List<CapabilityScene> = listOf(MAIN, LEADER, ORDINARY, SPACE, ALL)

        fun fromWire(raw: String?): CapabilityScene {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilitySceneSerializer : KSerializer<CapabilityScene> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityScene",
    CapabilityScene::wire,
    CapabilityScene::fromWire,
)

/** Why a tool landed in its effective loading state on compact surfaces. */
@Serializable(with = CapabilityLoadingReasonSerializer::class)
enum class CapabilityLoadingReason(val wire: String) {
    DEFAULT("default"),
    REQUIRED("required"),
    PINNED("pinned"),
    FOLDED("folded"),
    BUDGET("budget"),
    LOCKED("locked"),
    VISIBILITY("visibility"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityLoadingReason {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityLoadingReasonSerializer : KSerializer<CapabilityLoadingReason> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityLoadingReason",
    CapabilityLoadingReason::wire,
    CapabilityLoadingReason::fromWire,
)

/** Origin category reported on a capability usage entry. */
@Serializable(with = CapabilitySourceSerializer::class)
enum class CapabilitySource(val wire: String) {
    PERSONA("persona"),
    EXTENSION("extension"),
    PHONE("phone"),
    EXTERNAL_MCP("external_mcp"),
    SKILL("skill"),
    CLI("cli"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilitySource {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilitySourceSerializer : KSerializer<CapabilitySource> by closedWireSerializer(
    "persona.core.contracts.api.CapabilitySource",
    CapabilitySource::wire,
    CapabilitySource::fromWire,
)

/** Whether a budget projection reflects reference defaults or an active client session. */
@Serializable(with = CapabilityBudgetSourceSerializer::class)
enum class CapabilityBudgetSource(val wire: String) {
    REFERENCE("reference"),
    SESSION("session"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityBudgetSource {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityBudgetSourceSerializer : KSerializer<CapabilityBudgetSource> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityBudgetSource",
    CapabilityBudgetSource::wire,
    CapabilityBudgetSource::fromWire,
)

/** Measurement unit of a budget projection (`weighted_bytes`). */
@Serializable(with = CapabilityBudgetUnitSerializer::class)
enum class CapabilityBudgetUnit(val wire: String) {
    WEIGHTED_BYTES("weighted_bytes"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityBudgetUnit {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityBudgetUnitSerializer : KSerializer<CapabilityBudgetUnit> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityBudgetUnit",
    CapabilityBudgetUnit::wire,
    CapabilityBudgetUnit::fromWire,
)

/** Client runtime profile in a startup budget projection. */
@Serializable(with = CapabilityBudgetClientSerializer::class)
enum class CapabilityBudgetClient(val wire: String) {
    ANTIGRAVITY("antigravity"),
    CLAUDE_CODE("claude_code"),
    CODEX("codex"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): CapabilityBudgetClient {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object CapabilityBudgetClientSerializer : KSerializer<CapabilityBudgetClient> by closedWireSerializer(
    "persona.core.contracts.api.CapabilityBudgetClient",
    CapabilityBudgetClient::wire,
    CapabilityBudgetClient::fromWire,
)

/** Tool surface mode (`legacy` vs `compact`). */
@Serializable(with = ToolSurfaceModeSerializer::class)
enum class ToolSurfaceMode(val wire: String) {
    LEGACY("legacy"),
    COMPACT("compact"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): ToolSurfaceMode {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object ToolSurfaceModeSerializer : KSerializer<ToolSurfaceMode> by closedWireSerializer(
    "persona.core.contracts.api.ToolSurfaceMode",
    ToolSurfaceMode::wire,
    ToolSurfaceMode::fromWire,
)

/** Where the effective tool surface setting comes from. */
@Serializable(with = ToolSurfaceSourceSerializer::class)
enum class ToolSurfaceSource(val wire: String) {
    DEFAULT("default"),
    SETTINGS("settings"),
    MANAGER_FILE("manager_file"),
    LOAD_ALL_TOOLS("load_all_tools"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): ToolSurfaceSource {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object ToolSurfaceSourceSerializer : KSerializer<ToolSurfaceSource> by closedWireSerializer(
    "persona.core.contracts.api.ToolSurfaceSource",
    ToolSurfaceSource::wire,
    ToolSurfaceSource::fromWire,
)

/** Role key in `ToolVisibilityPolicies` (`main`, `leader`, `background`, `ordinary`). */
@Serializable(with = ToolVisibilityRoleSerializer::class)
enum class ToolVisibilityRole(val wire: String) {
    MAIN("main"),
    LEADER("leader"),
    BACKGROUND("background"),
    ORDINARY("ordinary"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): ToolVisibilityRole {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object ToolVisibilityRoleSerializer : KSerializer<ToolVisibilityRole> by closedWireSerializer(
    "persona.core.contracts.api.ToolVisibilityRole",
    ToolVisibilityRole::wire,
    ToolVisibilityRole::fromWire,
)

/** Origin of a managed MCP server (`custom` vs `extension`). */
@Serializable(with = McpServerSourceSerializer::class)
enum class McpServerSource(val wire: String) {
    CUSTOM("custom"),
    EXTENSION("extension"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): McpServerSource {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object McpServerSourceSerializer : KSerializer<McpServerSource> by closedWireSerializer(
    "persona.core.contracts.api.McpServerSource",
    McpServerSource::wire,
    McpServerSource::fromWire,
)

/** Transport protocol of a managed MCP server (`stdio` vs `http`). */
@Serializable(with = McpTransportSerializer::class)
enum class McpTransport(val wire: String) {
    STDIO("stdio"),
    HTTP("http"),
    UNKNOWN("unknown");

    companion object {
        val CHOICES: List<McpTransport> = listOf(STDIO, HTTP)

        fun fromWire(raw: String?): McpTransport {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object McpTransportSerializer : KSerializer<McpTransport> by closedWireSerializer(
    "persona.core.contracts.api.McpTransport",
    McpTransport::wire,
    McpTransport::fromWire,
)

/**
 * Closed string enum required by `PUT /api/v1/assistant/capabilities/mcp-servers` for the `enabled`
 * field. Never send booleans on the wire.
 */
@Serializable(with = McpServerEnablementSerializer::class)
enum class McpServerEnablement(val wire: String) {
    ENABLED("enabled"),
    DISABLED("disabled"),
    UNKNOWN("unknown");

    companion object {
        fun fromBoolean(enabled: Boolean): McpServerEnablement = if (enabled) ENABLED else DISABLED

        fun fromWire(raw: String?): McpServerEnablement {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

object McpServerEnablementSerializer : KSerializer<McpServerEnablement> by closedWireSerializer(
    "persona.core.contracts.api.McpServerEnablement",
    McpServerEnablement::wire,
    McpServerEnablement::fromWire,
)

data class CapabilityUsageCounts(
    val callsTotal: Long = 0L,
    val callsDirect: Long = 0L,
    val callsFolded: Long = 0L,
    val callsError: Long = 0L,
    val callsDiscovered: Long? = null,
    val foldRate: Double = 0.0,
    val errorRate: Double = 0.0,
    val avgDurationMs: Double = 0.0,
    val lastUsedAt: String? = null,
)

data class CapabilityUsageEntry(
    val name: String,
    val kind: CapabilityUsageKind,
    val source: CapabilitySource,
    val counts: CapabilityUsageCounts = CapabilityUsageCounts(),
    val schemaBytes: Int = 0,
    val effectiveState: CapabilityLoadingState = CapabilityLoadingState.UNKNOWN,
    val defaultState: CapabilityLoadingState = CapabilityLoadingState.UNKNOWN,
    val pinOverride: CapabilityPinMode = CapabilityPinMode.DEFAULT,
    val sensitiveLocked: Boolean = false,
    val recommendation: CapabilityRecommendation = CapabilityRecommendation.NONE,
    val loadingReason: CapabilityLoadingReason? = null,
    val description: String? = null,
    val visibility: CapabilityVisibility? = null,
)

data class CapabilityBudgetAdvertisement(
    val revision: String = "",
    val usedBytes: Int = 0,
    val promotedCount: Int = 0,
    val remainingBytes: Int = 0,
)

data class CapabilityBudgetProfile(
    val client: CapabilityBudgetClient,
    val startupBudgetBytes: Int = 0,
    val discoveryBudgetBytes: Int = 0,
    val eagerContextBytes: Int = 0,
    val discoverySpareBytes: Int = 0,
    val lastAdvertised: CapabilityBudgetAdvertisement? = null,
)

data class CapabilityBudgetProjection(
    val source: CapabilityBudgetSource,
    val unit: CapabilityBudgetUnit,
    val profiles: List<CapabilityBudgetProfile> = emptyList(),
)

data class CapabilityUsage(
    val window: CapabilityWindow,
    val startDay: String = "",
    val endDay: String = "",
    val scene: CapabilityScene,
    val loadingScene: CapabilityScene,
    val eagerContextBytes: Int = 0,
    val recommendedBudgetBytes: Int = 0,
    val totals: CapabilityUsageCounts = CapabilityUsageCounts(),
    val items: List<CapabilityUsageEntry> = emptyList(),
    val budgetProjection: CapabilityBudgetProjection? = null,
)

data class CapabilityPin(
    val kind: CapabilityUsageKind,
    val name: String,
    val scene: CapabilityPinScene = CapabilityPinScene.WILDCARD,
    val mode: CapabilityPinMode,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("kind", kind.wire)
        put("name", name)
        if (scene != CapabilityPinScene.WILDCARD && scene != CapabilityPinScene.UNKNOWN) {
            put("scene", scene.wire)
        } else if (scene == CapabilityPinScene.WILDCARD) {
            put("scene", "*")
        }
        put("mode", mode.wire)
    }
}

data class CapabilityPinning(
    val overrides: List<CapabilityPin> = emptyList(),
)

/**
 * Valid mutually-exclusive payloads for `PUT /api/v1/assistant/capabilities/pinning`.
 * Server rejects payloads mixing single, batch, and reset_all fields (`DisallowUnknownFields`).
 */
sealed class CapabilityPinUpdate {
    data object ResetAll : CapabilityPinUpdate()
    data class Single(val pin: CapabilityPin) : CapabilityPinUpdate()
    data class Batch(val updates: List<CapabilityPin>) : CapabilityPinUpdate()

    fun toJson(): JsonObject = when (this) {
        ResetAll -> buildJsonObject { put("reset_all", true) }
        is Single -> pin.toJson()
        is Batch -> buildJsonObject {
            put("updates", JsonArray(updates.map(CapabilityPin::toJson)))
        }
    }
}

/**
 * Per-role visibility filter (`server/internal/assistantwire/tool_visibility.go`).
 * A `null` [allowlist] leaves all tools eligible; an explicit empty [allowlist] allows none.
 */
data class ToolVisibilityRule(
    val allowlist: List<String>? = null,
    val denylist: List<String> = emptyList(),
    val expiresAt: String? = null,
) {
    fun toJson(): JsonObject = buildJsonObject {
        allowlist?.let { list -> put("allowlist", JsonArray(list.map(::JsonPrimitive))) }
        if (denylist.isNotEmpty()) put("denylist", JsonArray(denylist.map(::JsonPrimitive)))
        expiresAt?.takeIf(String::isNotBlank)?.let { put("expires_at", it) }
    }
}

/**
 * Owner's tool-visibility document (`GET`/`PUT /api/v1/assistant/tool-visibility`).
 * Preserves unknown role rules and session rules intact across role updates.
 */
data class ToolVisibilityPolicies(
    val roles: Map<ToolVisibilityRole, ToolVisibilityRule> = emptyMap(),
    val unknownRoles: Map<String, JsonElement> = emptyMap(),
    val rawSessions: List<JsonObject> = emptyList(),
) {
    fun toJson(): JsonObject = buildJsonObject {
        if (roles.isNotEmpty() || unknownRoles.isNotEmpty()) {
            put(
                "roles",
                buildJsonObject {
                    roles.forEach { (role, rule) ->
                        if (role != ToolVisibilityRole.UNKNOWN) put(role.wire, rule.toJson())
                    }
                    unknownRoles.forEach { (rawKey, rawRule) ->
                        put(rawKey, rawRule)
                    }
                },
            )
        }
        if (rawSessions.isNotEmpty()) {
            put("sessions", JsonArray(rawSessions))
        }
    }
}

data class ToolSurfaceStatus(
    val configuredMode: ToolSurfaceMode,
    val effectiveMode: ToolSurfaceMode,
    val source: ToolSurfaceSource,
    val fileMode: ToolSurfaceMode? = null,
    val includesDirections: Boolean = false,
) {
    val isLockedByFile: Boolean
        get() = source == ToolSurfaceSource.MANAGER_FILE ||
            (fileMode != null && fileMode != ToolSurfaceMode.UNKNOWN)

    val isKnownModes: Boolean
        get() = configuredMode != ToolSurfaceMode.UNKNOWN && effectiveMode != ToolSurfaceMode.UNKNOWN

    val displayMode: ToolSurfaceMode
        get() = fileMode?.takeIf { it != ToolSurfaceMode.UNKNOWN } ?: configuredMode
}

data class ToolSurfaceUpdate(
    val mode: ToolSurfaceMode,
    val expectedMode: ToolSurfaceMode,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("mode", mode.wire)
        put("expected_mode", expectedMode.wire)
    }
}

data class ManagedMcpServer(
    val name: String,
    val source: McpServerSource,
    val extensionId: String? = null,
    val transport: McpTransport,
    val command: String? = null,
    val urlHost: String? = null,
    val enabled: Boolean = true,
    val pinMode: CapabilityPinMode = CapabilityPinMode.DEFAULT,
    val pinOverride: CapabilityPinMode? = null,
    val envKeys: List<String> = emptyList(),
    val hasSecrets: Boolean = false,
) {
    val effectivePinMode: CapabilityPinMode
        get() = pinOverride?.takeIf { it != CapabilityPinMode.UNKNOWN } ?: pinMode
}

data class ManagedMcpServers(
    val servers: List<ManagedMcpServer> = emptyList(),
    val extensionsAvailable: Boolean = true,
)

/**
 * Patch payload for `PUT /api/v1/assistant/capabilities/mcp-servers`.
 * - [enabled] always serializes as `"enabled"` or `"disabled"` (never a boolean).
 * - [env] entries with `null` values serialize as explicit JSON `null` to delete those saved keys.
 * - When [delete] is true, only `name`, `source`, and `delete` are emitted (server rejects extra fields).
 */
data class McpServerUpdate(
    val name: String,
    val source: McpServerSource,
    val extensionId: String? = null,
    val transport: McpTransport? = null,
    val command: String? = null,
    val args: List<String>? = null,
    val url: String? = null,
    val env: Map<String, String?>? = null,
    val enabled: McpServerEnablement? = null,
    val pinMode: CapabilityPinMode? = null,
    val delete: Boolean = false,
) {
    fun toJson(): JsonObject = buildJsonObject {
        put("name", name)
        put("source", source.wire)
        extensionId?.takeIf(String::isNotBlank)?.let { put("extension_id", it) }
        if (delete) {
            put("delete", true)
            return@buildJsonObject
        }
        transport?.takeIf { it != McpTransport.UNKNOWN }?.let { put("transport", it.wire) }
        command?.let { put("command", it) }
        args?.let { list -> put("args", JsonArray(list.map(::JsonPrimitive))) }
        url?.let { put("url", it) }
        env?.takeIf(Map<String, String?>::isNotEmpty)?.let { entries ->
            put(
                "env",
                buildJsonObject {
                    entries.forEach { (key, value) ->
                        if (value == null) put(key, JsonNull) else put(key, value)
                    }
                },
            )
        }
        enabled?.takeIf { it != McpServerEnablement.UNKNOWN }?.let { put("enabled", it.wire) }
        pinMode?.takeIf { it != CapabilityPinMode.UNKNOWN }?.let { put("pin_mode", it.wire) }
    }
}

data class CustomMcpEnvEntry(
    val key: String,
    val value: String,
)

data class CustomMcpFormInput(
    val name: String,
    val transport: McpTransport,
    val command: String = "",
    val argsText: String = "",
    val url: String = "",
    val enabled: Boolean = true,
    val pinMode: CapabilityPinMode = CapabilityPinMode.DEFAULT,
    val envEntries: List<CustomMcpEnvEntry> = emptyList(),
    val removedEnvKeys: List<String> = emptyList(),
)

private val MCP_ENV_KEY_REGEX = Regex("^[A-Za-z_][A-Za-z0-9_]*$")
private val MCP_SERVER_NAME_REGEX = Regex("^[A-Za-z0-9][A-Za-z0-9._-]*$")

/** Matches server `assistantwire.MCPEnvKey` and Web `isValidMCPEnvKey`. */
fun isValidMcpEnvKey(key: String): Boolean =
    key.isNotEmpty() && key.length <= 255 && MCP_ENV_KEY_REGEX.matches(key)

/** Matches server `tooltelemetry.validMCPUpdate` (`compat.IsMCPServer` + `persona-desktop`). */
fun isValidMcpServerName(name: String): Boolean {
    val trimmed = name.trim()
    if (trimmed.isEmpty() || trimmed.length > 128) return false
    if (trimmed == "." || trimmed == ".." || trimmed.contains("__")) return false
    if (trimmed in ProtocolCompatibility.personaServers || trimmed == "persona-desktop") return false
    return MCP_SERVER_NAME_REGEX.matches(trimmed)
}

/** Validates an HTTP(S) MCP server URL without embedded credentials (userinfo). */
fun isValidMcpHttpUrl(raw: String): Boolean {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return false
    val uri = try {
        URI(trimmed)
    } catch (_: Exception) {
        return false
    }
    val scheme = uri.scheme?.lowercase()
    if (scheme != "http" && scheme != "https") return false
    if (uri.host.isNullOrBlank()) return false
    if (!uri.rawUserInfo.isNullOrEmpty()) return false
    return true
}

fun parseMcpArgs(raw: String): List<String> =
    raw.lineSequence().map(String::trim).filter(String::isNotEmpty).toList()

/**
 * Builds a wire-safe [McpServerUpdate] for creating or editing a custom MCP server:
 * - Emits closed string enum `"enabled"` / `"disabled"`, never booleans.
 * - Emits `null` only for explicitly removed env keys and never echoes unchanged secrets.
 * - Clears opposing transport fields when switching between `stdio` and `http`.
 */
fun buildCustomMcpServerUpdate(
    input: CustomMcpFormInput,
    existing: ManagedMcpServer? = null,
): McpServerUpdate {
    val isEdit = existing != null
    val transportChanged = existing != null && existing.transport != input.transport
    val targetName = (existing?.name ?: input.name).trim()
    val enabledChoice = if (!isEdit || existing.enabled != input.enabled) {
        McpServerEnablement.fromBoolean(input.enabled)
    } else {
        null
    }

    if (input.transport == McpTransport.STDIO) {
        val cmd = input.command.trim().takeIf(String::isNotEmpty)
        val parsedArgs = parseMcpArgs(input.argsText)
        val argsToSend = if (parsedArgs.isNotEmpty() || transportChanged) parsedArgs else null
        val urlToSend = if (transportChanged) "" else null
        val envPatch = LinkedHashMap<String, String?>()
        for (removed in input.removedEnvKeys) {
            val k = removed.trim()
            if (k.isNotEmpty()) envPatch[k] = null
        }
        for (entry in input.envEntries) {
            val k = entry.key.trim()
            if (k.isEmpty() || entry.value.isEmpty()) continue
            envPatch[k] = entry.value
        }
        return McpServerUpdate(
            name = targetName,
            source = McpServerSource.CUSTOM,
            transport = McpTransport.STDIO,
            command = cmd,
            args = argsToSend,
            url = urlToSend,
            env = envPatch.takeIf { it.isNotEmpty() },
            enabled = enabledChoice,
            pinMode = input.pinMode,
        )
    } else {
        val urlToSend = input.url.trim().takeIf(String::isNotEmpty)
        val cmdToSend = if (transportChanged) "" else null
        val argsToSend = if (transportChanged) emptyList<String>() else null
        val envToSend = if (transportChanged && existing.envKeys.isNotEmpty()) {
            existing.envKeys.associateWith<String, String?> { null }
        } else {
            null
        }
        return McpServerUpdate(
            name = targetName,
            source = McpServerSource.CUSTOM,
            transport = McpTransport.HTTP,
            command = cmdToSend,
            args = argsToSend,
            url = urlToSend,
            env = envToSend,
            enabled = enabledChoice,
            pinMode = input.pinMode,
        )
    }
}

/**
 * Pure helper mirroring Web `buildPinUpdatePayload`: cleanly clears inherited wildcard (`*`)
 * overrides when restoring [CapabilityPinMode.DEFAULT] in a specific scene.
 */
fun buildPinUpdatePayload(
    kind: CapabilityUsageKind,
    name: String,
    scene: CapabilityScene,
    mode: CapabilityPinMode,
    overrides: List<CapabilityPin>,
): CapabilityPinUpdate {
    val targetPinScene = CapabilityPinScene.fromScene(scene)
    if (mode != CapabilityPinMode.DEFAULT) {
        return CapabilityPinUpdate.Single(CapabilityPin(kind = kind, name = name, scene = targetPinScene, mode = mode))
    }
    if (scene == CapabilityScene.ALL) {
        val matching = overrides.filter { it.kind == kind && it.name == name }
        return when {
            matching.size > 1 -> CapabilityPinUpdate.Batch(
                matching.map { CapabilityPin(kind = kind, name = name, scene = it.scene, mode = CapabilityPinMode.DEFAULT) },
            )
            matching.size == 1 -> CapabilityPinUpdate.Single(
                CapabilityPin(kind = kind, name = name, scene = matching.first().scene, mode = CapabilityPinMode.DEFAULT),
            )
            else -> CapabilityPinUpdate.Single(
                CapabilityPin(kind = kind, name = name, scene = CapabilityPinScene.WILDCARD, mode = CapabilityPinMode.DEFAULT),
            )
        }
    }
    val hasSceneOverride = overrides.any { it.kind == kind && it.name == name && it.scene == targetPinScene }
    val hasWildcardOverride = overrides.any { it.kind == kind && it.name == name && it.scene == CapabilityPinScene.WILDCARD }
    return when {
        hasSceneOverride && hasWildcardOverride -> CapabilityPinUpdate.Batch(
            listOf(
                CapabilityPin(kind = kind, name = name, scene = targetPinScene, mode = CapabilityPinMode.DEFAULT),
                CapabilityPin(kind = kind, name = name, scene = CapabilityPinScene.WILDCARD, mode = CapabilityPinMode.DEFAULT),
            ),
        )
        !hasSceneOverride && hasWildcardOverride -> CapabilityPinUpdate.Single(
            CapabilityPin(kind = kind, name = name, scene = CapabilityPinScene.WILDCARD, mode = CapabilityPinMode.DEFAULT),
        )
        else -> CapabilityPinUpdate.Single(
            CapabilityPin(kind = kind, name = name, scene = targetPinScene, mode = CapabilityPinMode.DEFAULT),
        )
    }
}

/**
 * Pure helper mirroring Web `applyToolVisibilityToggle`: enables or disables one Persona tool for
 * [role] while preserving all other roles, unknown roles, and session rules.
 */
fun applyToolVisibilityToggle(
    policies: ToolVisibilityPolicies?,
    role: ToolVisibilityRole,
    toolName: String,
    enabled: Boolean,
): ToolVisibilityPolicies {
    val base = policies ?: ToolVisibilityPolicies()
    val currentRule = base.roles[role] ?: ToolVisibilityRule()
    val denylist = currentRule.denylist.toMutableSet()
    val allowlist = currentRule.allowlist?.toMutableSet()

    if (enabled) {
        denylist.remove(toolName)
        allowlist?.add(toolName)
    } else {
        denylist.add(toolName)
        allowlist?.remove(toolName)
    }

    val nextRule = ToolVisibilityRule(
        allowlist = allowlist?.sorted(),
        denylist = denylist.sorted(),
        expiresAt = currentRule.expiresAt?.takeIf(String::isNotBlank),
    )

    val nextRoles = base.roles.toMutableMap()
    if (nextRule.allowlist != null || nextRule.denylist.isNotEmpty() || nextRule.expiresAt != null) {
        nextRoles[role] = nextRule
    } else {
        nextRoles.remove(role)
    }

    return ToolVisibilityPolicies(
        roles = nextRoles,
        unknownRoles = base.unknownRoles,
        rawSessions = base.rawSessions,
    )
}

// --- JSON wire decoders / encoders ------------------------------------------------------------

private fun JsonObject.str(key: String): String? =
    (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

private fun JsonObject.int(key: String, default: Int = 0): Int =
    (this[key] as? JsonPrimitive)?.intOrNull ?: default

private fun JsonObject.long(key: String, default: Long = 0L): Long =
    (this[key] as? JsonPrimitive)?.longOrNull ?: default

private fun JsonObject.dbl(key: String, default: Double = 0.0): Double =
    (this[key] as? JsonPrimitive)?.doubleOrNull ?: default

private fun JsonObject.bool(key: String): Boolean? =
    (this[key] as? JsonPrimitive)?.booleanOrNull

private fun decodeUsageCounts(obj: JsonObject?): CapabilityUsageCounts {
    if (obj == null) return CapabilityUsageCounts()
    return CapabilityUsageCounts(
        callsTotal = obj.long("calls_total"),
        callsDirect = obj.long("calls_direct"),
        callsFolded = obj.long("calls_folded"),
        callsError = obj.long("calls_error"),
        callsDiscovered = (obj["calls_discovered"] as? JsonPrimitive)?.longOrNull,
        foldRate = obj.dbl("fold_rate"),
        errorRate = obj.dbl("error_rate"),
        avgDurationMs = obj.dbl("avg_duration_ms"),
        lastUsedAt = obj.str("last_used_at")?.takeIf(String::isNotBlank),
    )
}

fun decodeCapabilityUsage(obj: JsonObject): CapabilityUsage {
    val rawProjection = obj["budget_projection"] as? JsonObject
    val projection = rawProjection?.let { proj ->
        val source = CapabilityBudgetSource.fromWire(proj.str("source"))
        val unit = CapabilityBudgetUnit.fromWire(proj.str("unit"))
        val profiles = (proj["profiles"] as? JsonArray).orEmpty().mapNotNull { el ->
            val p = el as? JsonObject ?: return@mapNotNull null
            val lastAdv = (p["last_advertised"] as? JsonObject)?.let { adv ->
                CapabilityBudgetAdvertisement(
                    revision = adv.str("revision").orEmpty(),
                    usedBytes = adv.int("used_bytes"),
                    promotedCount = adv.int("promoted_count"),
                    remainingBytes = adv.int("remaining_bytes"),
                )
            }
            CapabilityBudgetProfile(
                client = CapabilityBudgetClient.fromWire(p.str("client")),
                startupBudgetBytes = p.int("startup_budget_bytes"),
                discoveryBudgetBytes = p.int("discovery_budget_bytes"),
                eagerContextBytes = p.int("eager_context_bytes"),
                discoverySpareBytes = p.int("discovery_spare_bytes"),
                lastAdvertised = lastAdv,
            )
        }
        CapabilityBudgetProjection(source = source, unit = unit, profiles = profiles)
    }

    val items = (obj["items"] as? JsonArray).orEmpty().mapNotNull { el ->
        val entry = el as? JsonObject ?: return@mapNotNull null
        val name = entry.str("name")?.takeIf(String::isNotBlank) ?: return@mapNotNull null
        val visibility = when {
            "visibility" in entry && entry["visibility"] !is JsonNull ->
                entry.str("visibility")?.takeIf(String::isNotBlank)?.let(CapabilityVisibility::fromWire)
            "visibility_disabled" in entry && entry["visibility_disabled"] !is JsonNull ->
                entry.bool("visibility_disabled")?.let { disabled ->
                    if (disabled) CapabilityVisibility.DISABLED else CapabilityVisibility.ALLOWED
                }
            else -> null
        }
        val loadingReason = entry.str("loading_reason")
            ?.takeIf(String::isNotBlank)
            ?.let(CapabilityLoadingReason::fromWire)
        CapabilityUsageEntry(
            name = name,
            kind = CapabilityUsageKind.fromWire(entry.str("kind")),
            source = CapabilitySource.fromWire(entry.str("source")),
            counts = decodeUsageCounts(entry),
            schemaBytes = entry.int("schema_bytes"),
            effectiveState = CapabilityLoadingState.fromWire(entry.str("effective_state")),
            defaultState = CapabilityLoadingState.fromWire(entry.str("default_state")),
            pinOverride = entry.str("pin_override")?.let(CapabilityPinMode::fromWire) ?: CapabilityPinMode.DEFAULT,
            sensitiveLocked = entry.bool("sensitive_locked") == true,
            recommendation = entry.str("recommendation")?.let(CapabilityRecommendation::fromWire)
                ?: CapabilityRecommendation.NONE,
            loadingReason = loadingReason,
            description = entry.str("description")?.takeIf(String::isNotBlank),
            visibility = visibility,
        )
    }

    return CapabilityUsage(
        window = CapabilityWindow.fromWire(obj.str("window")),
        startDay = obj.str("start_day").orEmpty(),
        endDay = obj.str("end_day").orEmpty(),
        scene = CapabilityScene.fromWire(obj.str("scene")),
        loadingScene = CapabilityScene.fromWire(obj.str("loading_scene")),
        eagerContextBytes = obj.int("eager_context_bytes"),
        recommendedBudgetBytes = obj.int("recommended_budget_bytes"),
        totals = decodeUsageCounts(obj["totals"] as? JsonObject),
        items = items,
        budgetProjection = projection,
    )
}

fun decodeCapabilityPinning(obj: JsonObject): CapabilityPinning {
    val overrides = (obj["overrides"] as? JsonArray).orEmpty().mapNotNull { el ->
        val item = el as? JsonObject ?: return@mapNotNull null
        val name = item.str("name")?.takeIf(String::isNotBlank) ?: return@mapNotNull null
        CapabilityPin(
            kind = CapabilityUsageKind.fromWire(item.str("kind")),
            name = name,
            scene = CapabilityPinScene.fromWire(item.str("scene")),
            mode = CapabilityPinMode.fromWire(item.str("mode")),
        )
    }
    return CapabilityPinning(overrides = overrides)
}

fun decodeToolVisibilityEnvelope(obj: JsonObject): ToolVisibilityPolicies {
    val doc = obj["tool_visibility"] as? JsonObject ?: return ToolVisibilityPolicies()
    val roles = LinkedHashMap<ToolVisibilityRole, ToolVisibilityRule>()
    val unknownRoles = LinkedHashMap<String, JsonElement>()
    (doc["roles"] as? JsonObject)?.forEach { (rawRole, rawRule) ->
        val role = ToolVisibilityRole.fromWire(rawRole)
        val ruleObj = rawRule as? JsonObject
        if (role == ToolVisibilityRole.UNKNOWN || ruleObj == null) {
            unknownRoles[rawRole] = rawRule
        } else {
            val allowlist = if ("allowlist" in ruleObj && ruleObj["allowlist"] !is JsonNull) {
                (ruleObj["allowlist"] as? JsonArray)?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
            } else {
                null
            }
            val denylist = (ruleObj["denylist"] as? JsonArray).orEmpty()
                .mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
            roles[role] = ToolVisibilityRule(
                allowlist = allowlist,
                denylist = denylist,
                expiresAt = ruleObj.str("expires_at")?.takeIf(String::isNotBlank),
            )
        }
    }
    val sessions = (doc["sessions"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }
    return ToolVisibilityPolicies(roles = roles, unknownRoles = unknownRoles, rawSessions = sessions)
}

fun encodeToolVisibilityEnvelope(policies: ToolVisibilityPolicies): JsonObject = buildJsonObject {
    put("tool_visibility", policies.toJson())
}

fun decodeToolSurfaceStatus(obj: JsonObject): ToolSurfaceStatus = ToolSurfaceStatus(
    configuredMode = ToolSurfaceMode.fromWire(obj.str("configured_mode")),
    effectiveMode = ToolSurfaceMode.fromWire(obj.str("effective_mode")),
    source = ToolSurfaceSource.fromWire(obj.str("source")),
    fileMode = obj.str("file_mode")?.takeIf(String::isNotBlank)?.let(ToolSurfaceMode::fromWire),
    includesDirections = obj.bool("includes_directions") == true,
)

fun decodeManagedMcpServers(obj: JsonObject): ManagedMcpServers {
    val servers = (obj["mcp_servers"] as? JsonArray).orEmpty().mapNotNull { el ->
        val item = el as? JsonObject ?: return@mapNotNull null
        val name = item.str("name")?.takeIf(String::isNotBlank) ?: return@mapNotNull null
        val envKeys = (item["env_keys"] as? JsonArray).orEmpty()
            .mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank) }
        ManagedMcpServer(
            name = name,
            source = McpServerSource.fromWire(item.str("source")),
            extensionId = item.str("extension_id")?.takeIf(String::isNotBlank),
            transport = McpTransport.fromWire(item.str("transport")),
            command = item.str("command")?.takeIf(String::isNotBlank),
            urlHost = item.str("url_host")?.takeIf(String::isNotBlank),
            enabled = item.bool("enabled") != false,
            pinMode = item.str("pin_mode")?.let(CapabilityPinMode::fromWire) ?: CapabilityPinMode.DEFAULT,
            pinOverride = item.str("pin_override")?.takeIf(String::isNotBlank)?.let(CapabilityPinMode::fromWire),
            envKeys = envKeys,
            hasSecrets = item.bool("has_secrets") == true,
        )
    }
    return ManagedMcpServers(
        servers = servers,
        extensionsAvailable = obj.bool("extensions_available") == true,
    )
}
