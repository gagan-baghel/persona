@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

/** Schema version for [DriverDescriptorWire], matching `agentexec.DescriptorVersion`. */
const val DRIVER_DESCRIPTOR_VERSION = 1

/**
 * Closed set of canonical core driver families carried on the descriptor wire (`proto.DriverFamily`).
 * A family from a newer peer or an extension this build does not know decodes to [Unknown] with its raw wire
 * token intact, never to a built-in family such as [Claude].
 */
@Serializable(with = DriverFamilySerializer::class)
sealed interface DriverFamily {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Claude : DriverFamily { override val raw: String = "claude" }
    data object Codex : DriverFamily { override val raw: String = "codex" }
    data object Agy : DriverFamily { override val raw: String = "agy" }
    data object Traex : DriverFamily { override val raw: String = "traex" }

    /** A family this build does not recognize (including empty/absent). */
    data class Unknown(override val raw: String) : DriverFamily

    companion object {
        val BUILTIN: List<DriverFamily> = listOf(Claude, Codex, Agy, Traex)

        fun of(raw: String?): DriverFamily = when (raw) {
            "claude" -> Claude
            "codex" -> Codex
            "agy" -> Agy
            "traex" -> Traex
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverFamilySerializer : KSerializer<DriverFamily> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverFamily", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverFamily = DriverFamily.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverFamily) = encoder.encodeString(value.raw)
}

/**
 * Closed set of driver mechanisms (`proto.DriverProtocol`), distinct from LLM API wire protocols in
 * [DriverRuntimeWire.wireProtocols].
 */
@Serializable(with = DriverProtocolSerializer::class)
sealed interface DriverProtocol {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Cli : DriverProtocol { override val raw: String = "cli" }
    data object AppServer : DriverProtocol { override val raw: String = "app-server" }
    data object Acp : DriverProtocol { override val raw: String = "acp" }
    data class Unknown(override val raw: String) : DriverProtocol

    companion object {
        val ALL: List<DriverProtocol> = listOf(Cli, AppServer, Acp)

        fun of(raw: String?): DriverProtocol = when (raw) {
            "cli" -> Cli
            "app-server" -> AppServer
            "acp" -> Acp
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverProtocolSerializer : KSerializer<DriverProtocol> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverProtocol", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverProtocol = DriverProtocol.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverProtocol) = encoder.encodeString(value.raw)
}

/**
 * Closed Persona permission-mode vocabulary on the descriptor wire (`proto.DriverPermissionMode`).
 * Unknown tokens decode to [Unknown] and must not be offered as known modes.
 */
@Serializable(with = DriverPermissionModeSerializer::class)
sealed interface DriverPermissionMode {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Default : DriverPermissionMode { override val raw: String = "default" }
    data object AcceptEdits : DriverPermissionMode { override val raw: String = "acceptEdits" }
    data object Plan : DriverPermissionMode { override val raw: String = "plan" }
    data object Auto : DriverPermissionMode { override val raw: String = "auto" }
    data object BypassPermissions : DriverPermissionMode { override val raw: String = "bypassPermissions" }
    data class Unknown(override val raw: String) : DriverPermissionMode

    companion object {
        val ALL: List<DriverPermissionMode> = listOf(Default, AcceptEdits, Plan, Auto, BypassPermissions)

        fun of(raw: String?): DriverPermissionMode = when (raw) {
            "default" -> Default
            "acceptEdits" -> AcceptEdits
            "plan" -> Plan
            "auto" -> Auto
            "bypassPermissions" -> BypassPermissions
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverPermissionModeSerializer : KSerializer<DriverPermissionMode> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverPermissionMode", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverPermissionMode = DriverPermissionMode.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverPermissionMode) = encoder.encodeString(value.raw)
}

/**
 * Closed union of reasoning-effort ids across built-in drivers (`proto.DriverEffortLevel`).
 * Unknown tokens decode to [Unknown].
 */
@Serializable(with = DriverEffortLevelSerializer::class)
sealed interface DriverEffortLevel {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Minimal : DriverEffortLevel { override val raw: String = "minimal" }
    data object Low : DriverEffortLevel { override val raw: String = "low" }
    data object Medium : DriverEffortLevel { override val raw: String = "medium" }
    data object High : DriverEffortLevel { override val raw: String = "high" }
    data object XHigh : DriverEffortLevel { override val raw: String = "xhigh" }
    data object Max : DriverEffortLevel { override val raw: String = "max" }
    data object Ultra : DriverEffortLevel { override val raw: String = "ultra" }
    data class Unknown(override val raw: String) : DriverEffortLevel

    companion object {
        // Build lazily: these lists reference the nested singleton levels. Eager construction in the companion's
        // <clinit> can run re-entrantly while a level touched first (e.g. Low) is still initializing, capturing its
        // INSTANCE as null in the list. Lazy defers the build until the type is fully initialized.
        val CLAUDE_DEFAULTS: List<DriverEffortLevel> by lazy { listOf(Low, Medium, High, XHigh, Max) }
        val CODEX_DEFAULTS: List<DriverEffortLevel> by lazy { listOf(Minimal, Low, Medium, High, XHigh, Max, Ultra) }

        fun of(raw: String?): DriverEffortLevel = when (raw) {
            "minimal" -> Minimal
            "low" -> Low
            "medium" -> Medium
            "high" -> High
            "xhigh" -> XHigh
            "max" -> Max
            "ultra" -> Ultra
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverEffortLevelSerializer : KSerializer<DriverEffortLevel> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverEffortLevel", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverEffortLevel = DriverEffortLevel.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverEffortLevel) = encoder.encodeString(value.raw)
}

/** Selects how [DriverIconWire] resolves (`proto.DriverIconKind`). */
@Serializable(with = DriverIconKindSerializer::class)
sealed interface DriverIconKind {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Builtin : DriverIconKind { override val raw: String = "builtin" }
    data object Extension : DriverIconKind { override val raw: String = "extension" }
    data object Url : DriverIconKind { override val raw: String = "url" }
    data class Unknown(override val raw: String) : DriverIconKind

    companion object {
        fun of(raw: String?): DriverIconKind = when (raw) {
            "builtin" -> Builtin
            "extension" -> Extension
            "url" -> Url
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverIconKindSerializer : KSerializer<DriverIconKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverIconKind", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverIconKind = DriverIconKind.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverIconKind) = encoder.encodeString(value.raw)
}

/** Unified takeover mechanism a driver supports (`proto.DriverTakeoverKind`, w7-f5). */
@Serializable(with = DriverTakeoverKindSerializer::class)
sealed interface DriverTakeoverKind {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Claude : DriverTakeoverKind { override val raw: String = "claude" }
    data object Codex : DriverTakeoverKind { override val raw: String = "codex" }
    data object Driver : DriverTakeoverKind { override val raw: String = "driver" }
    data class Unknown(override val raw: String) : DriverTakeoverKind

    companion object {
        val ALL: List<DriverTakeoverKind> = listOf(Claude, Codex, Driver)

        fun of(raw: String?): DriverTakeoverKind = when (raw) {
            "claude" -> Claude
            "codex" -> Codex
            "driver" -> Driver
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverTakeoverKindSerializer : KSerializer<DriverTakeoverKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverTakeoverKind", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverTakeoverKind = DriverTakeoverKind.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverTakeoverKind) = encoder.encodeString(value.raw)
}

/** Origin/policy attestation mechanism (`proto.DriverAttestation`). */
@Serializable(with = DriverAttestationSerializer::class)
sealed interface DriverAttestation {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object None : DriverAttestation { override val raw: String = "none" }
    data object PidLineage : DriverAttestation { override val raw: String = "pid-lineage" }
    data object VerifiedCompanion : DriverAttestation { override val raw: String = "verified-companion" }
    data object SandboxRelay : DriverAttestation { override val raw: String = "sandbox-relay" }
    data class Unknown(override val raw: String) : DriverAttestation

    companion object {
        fun of(raw: String?): DriverAttestation = when (raw) {
            "none" -> None
            "pid-lineage" -> PidLineage
            "verified-companion" -> VerifiedCompanion
            "sandbox-relay" -> SandboxRelay
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverAttestationSerializer : KSerializer<DriverAttestation> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverAttestation", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverAttestation = DriverAttestation.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverAttestation) = encoder.encodeString(value.raw)
}

/** Package reference source (`proto.DriverPackageKind`). */
@Serializable(with = DriverPackageKindSerializer::class)
sealed interface DriverPackageKind {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object Builtin : DriverPackageKind { override val raw: String = "builtin" }
    data object Extension : DriverPackageKind { override val raw: String = "extension" }
    data class Unknown(override val raw: String) : DriverPackageKind

    companion object {
        fun of(raw: String?): DriverPackageKind = when (raw) {
            "builtin" -> Builtin
            "extension" -> Extension
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverPackageKindSerializer : KSerializer<DriverPackageKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverPackageKind", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverPackageKind = DriverPackageKind.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverPackageKind) = encoder.encodeString(value.raw)
}

/** How a runtime accepts a thinking effort (`proto.EffortVia`). */
@Serializable(with = DriverEffortViaSerializer::class)
sealed interface DriverEffortVia {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object CliFlag : DriverEffortVia { override val raw: String = "cli_flag" }
    data object Env : DriverEffortVia { override val raw: String = "env" }
    data object AcpConfig : DriverEffortVia { override val raw: String = "acp_config" }
    data object ModelSuffix : DriverEffortVia { override val raw: String = "model_suffix" }
    data object None : DriverEffortVia { override val raw: String = "none" }
    data class Unknown(override val raw: String) : DriverEffortVia

    companion object {
        fun of(raw: String?): DriverEffortVia = when (raw) {
            "cli_flag" -> CliFlag
            "env" -> Env
            "acp_config" -> AcpConfig
            "model_suffix" -> ModelSuffix
            "none" -> None
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverEffortViaSerializer : KSerializer<DriverEffortVia> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverEffortVia", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverEffortVia = DriverEffortVia.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverEffortVia) = encoder.encodeString(value.raw)
}

/** Transcript store identifier (`proto.DriverTranscriptKind` / `agentexec.TranscriptKind`). */
@Serializable(with = DriverTranscriptKindSerializer::class)
sealed interface DriverTranscriptKind {
    val raw: String
    val known: Boolean get() = this !is Unknown

    data object ClaudeJsonl : DriverTranscriptKind { override val raw: String = "claude-jsonl" }
    data object CodexRollout : DriverTranscriptKind { override val raw: String = "codex-rollout" }
    data object CodexSqlite : DriverTranscriptKind { override val raw: String = "codex-sqlite" }
    data object AgyJson : DriverTranscriptKind { override val raw: String = "agy-json" }
    data object RuntimeItems : DriverTranscriptKind { override val raw: String = "runtime-items" }
    data object None : DriverTranscriptKind { override val raw: String = "none" }
    data class Unknown(override val raw: String) : DriverTranscriptKind

    companion object {
        fun of(raw: String?): DriverTranscriptKind = when (raw) {
            "claude-jsonl" -> ClaudeJsonl
            "codex-rollout" -> CodexRollout
            "codex-sqlite" -> CodexSqlite
            "agy-json" -> AgyJson
            "runtime-items" -> RuntimeItems
            "none" -> None
            else -> Unknown(raw.orEmpty())
        }
    }
}

object DriverTranscriptKindSerializer : KSerializer<DriverTranscriptKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.DriverTranscriptKind", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): DriverTranscriptKind = DriverTranscriptKind.of(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: DriverTranscriptKind) = encoder.encodeString(value.raw)
}

/** Points at a built-in brand key, extension asset or signed URL (`proto.DriverIconWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverIconWireSerializer::class)
data class DriverIconWire(
    val kind: DriverIconKind = DriverIconKind.Unknown(""),
    val key: String? = null,
    val path: String? = null,
)

object DriverIconWireSerializer : WireSerializer<DriverIconWire>(DriverIconWire.generatedSerializer())

/** Optional brand color/glyph token references (`proto.DriverBrandWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverBrandWireSerializer::class)
data class DriverBrandWire(
    val accent: String? = null,
    val glyph: String? = null,
)

object DriverBrandWireSerializer : WireSerializer<DriverBrandWire>(DriverBrandWire.generatedSerializer())

/** Maps canonical Persona mode/effort ids to native driver values (`proto.DriverModeMappingWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverModeMappingWireSerializer::class)
data class DriverModeMappingWire(
    val permission: Map<DriverPermissionMode, String> = emptyMap(),
    val effort: Map<DriverEffortLevel, String> = emptyMap(),
)

object DriverModeMappingWireSerializer : WireSerializer<DriverModeMappingWire>(DriverModeMappingWire.generatedSerializer())

/** Entry-point affordance matrix (`proto.DriverUsesWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverUsesWireSerializer::class)
data class DriverUsesWire(
    @SerialName("interactive_session") val interactiveSession: Boolean = false,
    @SerialName("hosted_assistant") val hostedAssistant: Boolean = false,
    @SerialName("model_invocation") val modelInvocation: Boolean = false,
    @SerialName("model_discovery") val modelDiscovery: Boolean = false,
    @SerialName("health_probe") val healthProbe: Boolean = false,
    @SerialName("terminal_pane") val terminalPane: Boolean = false,
    @SerialName("resume_session") val resumeSession: Boolean = false,
)

object DriverUsesWireSerializer : WireSerializer<DriverUsesWire>(DriverUsesWire.generatedSerializer())

/** Inbox/review/headless dispatch matrix (`proto.DriverDispatchWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverDispatchWireSerializer::class)
data class DriverDispatchWire(
    @SerialName("native_inbox") val nativeInbox: Boolean = false,
    @SerialName("native_review") val nativeReview: Boolean = false,
    val companion: Boolean = false,
    val headless: Boolean = false,
    @SerialName("needs_assistant_backend") val needsAssistantBackend: Boolean = false,
    @SerialName("chat_modes") val chatModes: Boolean = false,
)

object DriverDispatchWireSerializer : WireSerializer<DriverDispatchWire>(DriverDispatchWire.generatedSerializer())

/** Execution-spec declaration subset (`proto.DriverRuntimeWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverRuntimeWireSerializer::class)
data class DriverRuntimeWire(
    @SerialName("wire_protocols") val wireProtocols: List<String> = emptyList(),
    @SerialName("effort_via") val effortVia: DriverEffortVia? = null,
    @SerialName("live_switch") val liveSwitch: List<String> = emptyList(),
    @SerialName("resume_across_channel") val resumeAcrossChannel: Boolean = false,
    @SerialName("model_families") val modelFamilies: List<String> = emptyList(),
    val managed: Boolean = false,
)

object DriverRuntimeWireSerializer : WireSerializer<DriverRuntimeWire>(DriverRuntimeWire.generatedSerializer())

/** Client-rendered session behavior subset (`proto.DriverBehaviorsWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverBehaviorsWireSerializer::class)
data class DriverBehaviorsWire(
    @SerialName("first_message_direct_start") val firstMessageDirectStart: Boolean = false,
    val rewind: Boolean = false,
    val fork: Boolean = false,
    @SerialName("run_here") val runHere: Boolean = false,
    @SerialName("terminal_claim") val terminalClaim: Boolean = false,
    @SerialName("transcript_kinds") val transcriptKinds: List<DriverTranscriptKind> = emptyList(),
    val history: Boolean = false,
    val checkpoint: Boolean = false,
    val assistant: Boolean = false,
    @SerialName("model_run") val modelRun: Boolean = false,
    @SerialName("model_catalog") val modelCatalog: Boolean = false,
    @SerialName("usage_reader") val usageReader: Boolean = false,
    @SerialName("hook_install") val hookInstall: Boolean = false,
)

object DriverBehaviorsWireSerializer : WireSerializer<DriverBehaviorsWire>(DriverBehaviorsWire.generatedSerializer())

/** Driver-level takeover affordance (`proto.DriverTakeoverWire`, w7-f5). */
@KeepGeneratedSerializer
@Serializable(with = DriverTakeoverWireSerializer::class)
data class DriverTakeoverWire(
    val supported: Boolean = false,
    val kind: DriverTakeoverKind? = null,
)

object DriverTakeoverWireSerializer : WireSerializer<DriverTakeoverWire>(DriverTakeoverWire.generatedSerializer())

/** Security/policy attestation block (`proto.DriverOriginWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverOriginWireSerializer::class)
data class DriverOriginWire(
    @SerialName("inbox_policy") val inboxPolicy: Boolean = false,
    val attestation: DriverAttestation? = null,
)

object DriverOriginWireSerializer : WireSerializer<DriverOriginWire>(DriverOriginWire.generatedSerializer())

/** Package identity mirroring runtime hello (`proto.DriverPackageWire`). */
@KeepGeneratedSerializer
@Serializable(with = DriverPackageWireSerializer::class)
data class DriverPackageWire(
    val kind: DriverPackageKind? = null,
    val name: String? = null,
    val version: String? = null,
    val path: String? = null,
)

object DriverPackageWireSerializer : WireSerializer<DriverPackageWire>(DriverPackageWire.generatedSerializer())

/**
 * Unified takeover capability (w7-f5) reconciling driver-level takeover affordance ([DriverTakeoverWire])
 * with per-session eligibility (`capabilities.takeover` for Codex / driver takeover or
 * `capabilities.claude_takeover` for Claude).
 */
data class TakeoverCapability(
    val supported: Boolean,
    val kind: DriverTakeoverKind,
    val running: Boolean = false,
    val canResume: Boolean = false,
    val reason: String? = null,
) {
    /** True when the takeover mechanism is both supported and recognized by this build. */
    val available: Boolean get() = supported && kind.known
}

/**
 * Optional wire projection of an agent driver's capability descriptor (`proto.DriverDescriptorWire`).
 * Every field is optional and additive for rolling-upgrade compatibility; unknown JSON keys are ignored
 * and unknown enum tokens decode to explicit `Unknown(raw)` cases.
 */
@KeepGeneratedSerializer
@Serializable(with = DriverDescriptorWireSerializer::class)
data class DriverDescriptorWire(
    val version: Int = 0,
    val family: DriverFamily = DriverFamily.Unknown(""),
    val protocol: DriverProtocol = DriverProtocol.Unknown(""),
    @SerialName("ext_id") val extId: String? = null,
    @SerialName("runtime_id") val runtimeId: String? = null,
    @SerialName("display_name") val displayName: String? = null,
    val aliases: List<String> = emptyList(),
    val icon: DriverIconWire? = null,
    val brand: DriverBrandWire? = null,
    @SerialName("search_terms") val searchTerms: List<String> = emptyList(),
    @SerialName("permission_modes") val permissionModes: List<DriverPermissionMode> = emptyList(),
    @SerialName("refuses_start_permission_modes") val refusesStartPermissionModes: Boolean = false,
    @SerialName("chat_permission_modes") val chatPermissionModes: List<DriverPermissionMode> = emptyList(),
    @SerialName("inbox_permission_modes") val inboxPermissionModes: List<DriverPermissionMode> = emptyList(),
    @SerialName("effort_levels") val effortLevels: List<DriverEffortLevel> = emptyList(),
    @SerialName("default_effort") val defaultEffort: DriverEffortLevel? = null,
    @SerialName("allow_auto_effort") val allowAutoEffort: Boolean = false,
    @SerialName("mode_mapping") val modeMapping: DriverModeMappingWire? = null,
    val uses: DriverUsesWire? = null,
    val dispatch: DriverDispatchWire? = null,
    val runtime: DriverRuntimeWire? = null,
    val behaviors: DriverBehaviorsWire? = null,
    val takeover: DriverTakeoverWire? = null,
    @SerialName("origin_attestation") val originAttestation: DriverOriginWire? = null,
    @SerialName("guest_isolation") val guestIsolation: Boolean = false,
    @SerialName("package") val packageRef: DriverPackageWire? = null,
) {
    /** Driver-level unified takeover affordance derived from [takeover]. */
    val takeoverCapability: TakeoverCapability
        get() = TakeoverCapability(
            supported = takeover?.supported == true,
            kind = takeover?.kind ?: DriverTakeoverKind.Unknown(""),
        )

    /** Known permission modes advertised for session start, filtering out unrecognized future tokens. */
    val knownPermissionModes: List<DriverPermissionMode>
        get() = permissionModes.filter { it.known }

    /** Known permission modes advertised for chat/app-server sessions, filtering out unrecognized future tokens. */
    val knownChatPermissionModes: List<DriverPermissionMode>
        get() = chatPermissionModes.filter { it.known }

    /** Known effort levels advertised by this driver, filtering out unrecognized future tokens. */
    val knownEffortLevels: List<DriverEffortLevel>
        get() = effortLevels.filter { it.known }

    /** Reports whether [name] identifies this driver by canonical family, runtime id or folded alias. */
    fun matchesIdentity(name: String?): Boolean {
        val want = normalizeDriverId(name)
        if (want.isEmpty()) return false
        if (normalizeDriverId(family.raw) == want) return true
        if (normalizeDriverId(runtimeId) == want) return true
        return aliases.any { normalizeDriverId(it) == want }
    }
}

object DriverDescriptorWireSerializer : WireSerializer<DriverDescriptorWire>(DriverDescriptorWire.generatedSerializer())

/**
 * Folds case and separators (`_`, `-`, `.`, whitespace) for driver family/alias matching, matching Go's
 * `agentexec.normalizeFamilyID`. Used for identification only; session ids and historical agent strings are
 * never rewritten.
 */
fun normalizeDriverId(id: String?): String {
    if (id.isNullOrBlank()) return ""
    val lower = id.trim().lowercase()
    return buildString(lower.length) {
        for (ch in lower) {
            if (ch == '_' || ch == '-' || ch == '.' || ch.isWhitespace()) continue
            append(ch)
        }
    }
}

/**
 * Read-only built-in descriptors matching `server/internal/agentexec/builtin/descriptors.go` for the four
 * core agent families: Claude Code, Codex, Antigravity (agy) and TRAE CLI (traex). Used as fallback when an
 * older hub or node omits the wire `driver` block.
 */
object BuiltinDrivers {
    private val inboxModesAgent: List<DriverPermissionMode> = listOf(
        DriverPermissionMode.Default,
        DriverPermissionMode.AcceptEdits,
        DriverPermissionMode.Auto,
        DriverPermissionMode.BypassPermissions,
    )

    val Claude: DriverDescriptorWire = DriverDescriptorWire(
        version = DRIVER_DESCRIPTOR_VERSION,
        family = DriverFamily.Claude,
        protocol = DriverProtocol.Cli,
        displayName = "Claude Code",
        aliases = listOf("claude-code", "claudecode"),
        icon = DriverIconWire(kind = DriverIconKind.Builtin, key = "claude"),
        permissionModes = DriverPermissionMode.ALL,
        inboxPermissionModes = inboxModesAgent,
        effortLevels = DriverEffortLevel.CLAUDE_DEFAULTS,
        allowAutoEffort = true,
        uses = DriverUsesWire(
            interactiveSession = true,
            hostedAssistant = true,
            modelInvocation = true,
            modelDiscovery = true,
            healthProbe = true,
            terminalPane = true,
            resumeSession = true,
        ),
        dispatch = DriverDispatchWire(
            nativeInbox = true,
            nativeReview = true,
            headless = true,
        ),
        runtime = DriverRuntimeWire(
            wireProtocols = listOf("anthropic_messages"),
            effortVia = DriverEffortVia.CliFlag,
            liveSwitch = listOf("model", "effort"),
            resumeAcrossChannel = true,
            modelFamilies = listOf("claude"),
            managed = true,
        ),
        behaviors = DriverBehaviorsWire(
            runHere = true,
            history = true,
            assistant = true,
            modelRun = true,
            modelCatalog = true,
            transcriptKinds = listOf(DriverTranscriptKind.ClaudeJsonl),
        ),
        takeover = DriverTakeoverWire(supported = true, kind = DriverTakeoverKind.Claude),
    )

    val Codex: DriverDescriptorWire = DriverDescriptorWire(
        version = DRIVER_DESCRIPTOR_VERSION,
        family = DriverFamily.Codex,
        protocol = DriverProtocol.AppServer,
        displayName = "Codex",
        aliases = listOf("codex-cli", "codexcli"),
        icon = DriverIconWire(kind = DriverIconKind.Builtin, key = "codex"),
        permissionModes = DriverPermissionMode.ALL,
        inboxPermissionModes = inboxModesAgent,
        effortLevels = DriverEffortLevel.CODEX_DEFAULTS,
        allowAutoEffort = true,
        uses = DriverUsesWire(
            interactiveSession = true,
            hostedAssistant = true,
            modelInvocation = true,
            modelDiscovery = true,
            healthProbe = true,
            terminalPane = true,
            resumeSession = true,
        ),
        dispatch = DriverDispatchWire(
            nativeInbox = true,
            nativeReview = true,
            headless = true,
        ),
        runtime = DriverRuntimeWire(
            wireProtocols = listOf("openai_responses"),
            effortVia = DriverEffortVia.CliFlag,
            liveSwitch = listOf("model", "effort"),
            resumeAcrossChannel = true,
            modelFamilies = listOf("gpt"),
            managed = true,
        ),
        behaviors = DriverBehaviorsWire(
            firstMessageDirectStart = true,
            runHere = true,
            history = true,
            assistant = true,
            modelRun = true,
            modelCatalog = true,
            transcriptKinds = listOf(
                DriverTranscriptKind.CodexRollout,
                DriverTranscriptKind.CodexSqlite,
            ),
        ),
        takeover = DriverTakeoverWire(supported = true, kind = DriverTakeoverKind.Codex),
    )

    val Agy: DriverDescriptorWire = DriverDescriptorWire(
        version = DRIVER_DESCRIPTOR_VERSION,
        family = DriverFamily.Agy,
        protocol = DriverProtocol.Acp,
        displayName = "Antigravity",
        aliases = listOf("antigravity"),
        icon = DriverIconWire(kind = DriverIconKind.Builtin, key = "agy"),
        permissionModes = DriverPermissionMode.ALL,
        inboxPermissionModes = listOf(
            DriverPermissionMode.Default,
            DriverPermissionMode.AcceptEdits,
            DriverPermissionMode.BypassPermissions,
        ),
        effortLevels = DriverEffortLevel.CLAUDE_DEFAULTS,
        allowAutoEffort = false,
        uses = DriverUsesWire(
            interactiveSession = true,
            hostedAssistant = true,
            modelInvocation = true,
            modelDiscovery = true,
            healthProbe = true,
            terminalPane = true,
            resumeSession = true,
        ),
        dispatch = DriverDispatchWire(
            companion = true,
            headless = true,
            needsAssistantBackend = true,
        ),
        runtime = DriverRuntimeWire(
            wireProtocols = listOf("gemini_native"),
            effortVia = DriverEffortVia.AcpConfig,
            liveSwitch = listOf("model"),
            resumeAcrossChannel = true,
            modelFamilies = listOf("gemini"),
            managed = true,
        ),
        behaviors = DriverBehaviorsWire(
            history = true,
            assistant = true,
            modelRun = true,
            modelCatalog = true,
            transcriptKinds = listOf(DriverTranscriptKind.AgyJson),
        ),
    )

    val Traex: DriverDescriptorWire = DriverDescriptorWire(
        version = DRIVER_DESCRIPTOR_VERSION,
        family = DriverFamily.Traex,
        protocol = DriverProtocol.Cli,
        displayName = TraeCliDisplayName,
        aliases = listOf("traecli", "trae-cli", "trae_cli"),
        icon = DriverIconWire(kind = DriverIconKind.Builtin, key = "traex"),
        permissionModes = emptyList(),
        refusesStartPermissionModes = true,
        chatPermissionModes = DriverPermissionMode.ALL,
        inboxPermissionModes = inboxModesAgent,
        effortLevels = DriverEffortLevel.CODEX_DEFAULTS,
        allowAutoEffort = false,
        uses = DriverUsesWire(
            interactiveSession = true,
            hostedAssistant = true,
            modelInvocation = false,
            modelDiscovery = true,
            healthProbe = true,
            terminalPane = true,
            resumeSession = true,
        ),
        dispatch = DriverDispatchWire(
            nativeInbox = true,
            chatModes = true,
        ),
        behaviors = DriverBehaviorsWire(
            history = true,
            assistant = true,
            modelRun = false,
            modelCatalog = true,
            transcriptKinds = listOf(DriverTranscriptKind.CodexRollout),
        ),
    )

    /** The four core built-in descriptors in canonical family order. */
    val ALL: List<DriverDescriptorWire> = listOf(Claude, Codex, Agy, Traex)

    fun byFamily(family: DriverFamily): DriverDescriptorWire? = when (family) {
        DriverFamily.Claude -> Claude
        DriverFamily.Codex -> Codex
        DriverFamily.Agy -> Agy
        DriverFamily.Traex -> Traex
        is DriverFamily.Unknown -> null
    }

    /** Resolves a canonical family id or any folded alias to its built-in descriptor, or null when unrecognized. */
    fun byFamilyOrAlias(id: String?): DriverDescriptorWire? {
        val want = normalizeDriverId(id)
        if (want.isEmpty()) return null
        return ALL.firstOrNull { it.matchesIdentity(want) }
    }
}

/**
 * Unified descriptor-first driver resolver:
 * 1. If the hub/node supplied [descriptor], returns it directly (unknown families remain [DriverFamily.Unknown]
 *    and are never reclassified as Claude).
 * 2. Otherwise falls back to legacy identity resolution: Codex `source_kind` (`codex_app_server` /
 *    `codex_history`), then built-in family/alias lookup for [agent].
 * 3. When both [descriptor] and [agent] are absent (older hub), returns [BuiltinDrivers.Claude] only if
 *    [defaultToClaudeWhenAbsent] is true, else null.
 */
fun resolveDriver(
    descriptor: DriverDescriptorWire?,
    agent: String? = null,
    sourceKind: String? = null,
    defaultToClaudeWhenAbsent: Boolean = false,
): DriverDescriptorWire? {
    if (descriptor != null) return descriptor
    if (sourceKind == "codex_app_server" || sourceKind == "codex_history") return BuiltinDrivers.Codex
    if (!agent.isNullOrBlank()) return BuiltinDrivers.byFamilyOrAlias(agent)
    return if (defaultToClaudeWhenAbsent) BuiltinDrivers.Claude else null
}
