@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KSerializer
import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.longOrNull
import java.io.IOException

/** `Interaction.tool_name` identifying Web Publishing confirmation cards. */
const val WEB_PUBLISH_TOOL = "web_publish"

/** Sentinel `suggested_expiry_days` / `expires_in_days` preserving an existing page's expiry on update. */
const val ARTIFACT_EXPIRY_KEEP_CURRENT = -1

/** Supported lifetime choices in days (`0` = long-term). */
val ARTIFACT_EXPIRY_CHOICES: List<Int> = listOf(1, 7, 30, 0)

/** Network policy enforced in the published page's CSP (`offline`, `standard`, `open`). */
@Serializable(with = ArtifactNetworkLevelSerializer::class)
enum class ArtifactNetworkLevel(val wire: String) {
    Offline("offline"),
    Standard("standard"),
    Open("open"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactNetworkLevel {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactNetworkLevelSerializer : KSerializer<ArtifactNetworkLevel> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactNetworkLevel", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactNetworkLevel) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactNetworkLevel =
        ArtifactNetworkLevel.fromWire(decoder.decodeString())
}

/** Server lifecycle status of a published page (`active` or `revoked`). */
@Serializable(with = ArtifactStatusSerializer::class)
enum class ArtifactStatus(val wire: String) {
    Active("active"),
    Revoked("revoked"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactStatus {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactStatusSerializer : KSerializer<ArtifactStatus> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactStatus", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactStatus) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactStatus =
        ArtifactStatus.fromWire(decoder.decodeString())
}

/** Server lifecycle status of a web publishing draft. */
@Serializable(with = ArtifactDraftStatusSerializer::class)
enum class ArtifactDraftStatus(val wire: String) {
    Pending("pending"),
    Published("published"),
    Declined("declined"),
    Withdrawn("withdrawn"),
    Expired("expired"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactDraftStatus {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactDraftStatusSerializer : KSerializer<ArtifactDraftStatus> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactDraftStatus", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactDraftStatus) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactDraftStatus =
        ArtifactDraftStatus.fromWire(decoder.decodeString())
}

/** Origin provenance kind of a draft or published page. */
@Serializable(with = ArtifactSourceKindSerializer::class)
enum class ArtifactSourceKind(val wire: String) {
    OwnerUpload("owner_upload"),
    AssistantTool("assistant_tool"),
    AgentSession("agent_session"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactSourceKind {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactSourceKindSerializer : KSerializer<ArtifactSourceKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactSourceKind", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactSourceKind) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactSourceKind =
        ArtifactSourceKind.fromWire(decoder.decodeString())
}

/** Storage scope for per-page cloud data (`mine`, `public-read`, `guest-append`). */
@Serializable(with = ArtifactStateScopeSerializer::class)
enum class ArtifactStateScope(val wire: String) {
    Mine("mine"),
    PublicRead("public-read"),
    GuestAppend("guest-append"),
    Unknown("unknown");

    fun toTarget(): ArtifactStateScopeTarget = when (this) {
        Mine -> ArtifactStateScopeTarget.Mine
        PublicRead -> ArtifactStateScopeTarget.PublicRead
        GuestAppend -> ArtifactStateScopeTarget.GuestAppend
        Unknown -> ArtifactStateScopeTarget.Unknown
    }

    companion object {
        fun fromWire(raw: String?): ArtifactStateScope {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactStateScopeSerializer : KSerializer<ArtifactStateScope> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactStateScope", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactStateScope) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactStateScope =
        ArtifactStateScope.fromWire(decoder.decodeString())
}

/** Target scope selector for clear and export operations (`all` or one specific scope). */
@Serializable(with = ArtifactStateScopeTargetSerializer::class)
enum class ArtifactStateScopeTarget(val wire: String) {
    All("all"),
    Mine("mine"),
    PublicRead("public-read"),
    GuestAppend("guest-append"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactStateScopeTarget {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactStateScopeTargetSerializer : KSerializer<ArtifactStateScopeTarget> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactStateScopeTarget", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactStateScopeTarget) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactStateScopeTarget =
        ArtifactStateScopeTarget.fromWire(decoder.decodeString())
}

/** Last writer attribution for a page-data key (`owner_page`, `owner_app`, `assistant`, `guest`). */
@Serializable(with = ArtifactStateWriterSerializer::class)
enum class ArtifactStateWriter(val wire: String) {
    OwnerPage("owner_page"),
    OwnerApp("owner_app"),
    Assistant("assistant"),
    Guest("guest"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactStateWriter {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactStateWriterSerializer : KSerializer<ArtifactStateWriter> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactStateWriter", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactStateWriter) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactStateWriter =
        ArtifactStateWriter.fromWire(decoder.decodeString())
}

/** Server-verified author of a `guest-append` entry (`owner` or `guest`). */
@Serializable(with = ArtifactStateEntryAuthorSerializer::class)
enum class ArtifactStateEntryAuthor(val wire: String) {
    Owner("owner"),
    Guest("guest"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ArtifactStateEntryAuthor {
            val normalized = raw?.trim()?.lowercase().orEmpty()
            return entries.firstOrNull { it != Unknown && it.wire == normalized } ?: Unknown
        }
    }
}

object ArtifactStateEntryAuthorSerializer : KSerializer<ArtifactStateEntryAuthor> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ArtifactStateEntryAuthor", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ArtifactStateEntryAuthor) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ArtifactStateEntryAuthor =
        ArtifactStateEntryAuthor.fromWire(decoder.decodeString())
}

/** Warning attached to a web publishing draft (for example, suspected secret content). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactWarningSerializer::class)
data class ArtifactWarning(
    val kind: String = "",
    val rule: String? = null,
    val file: String? = null,
    val line: Int? = null,
    val snippet: String? = null,
    val message: String? = null,
)

object ArtifactWarningSerializer : WireSerializer<ArtifactWarning>(ArtifactWarning.generatedSerializer())

/** One file entry inside a published page or draft bundle manifest. */
@KeepGeneratedSerializer
@Serializable(with = ArtifactFileEntrySerializer::class)
data class ArtifactFileEntry(
    val path: String = "",
    val sha256: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0L,
    val mime: String = "",
)

object ArtifactFileEntrySerializer : WireSerializer<ArtifactFileEntry>(ArtifactFileEntry.generatedSerializer())

/** Hub-configured web publishing limits (`GET /api/v1/artifacts/config`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactLimitsSerializer::class)
data class ArtifactLimits(
    @SerialName("max_site_bytes") val maxSiteBytes: Long = 0L,
    @SerialName("max_file_bytes") val maxFileBytes: Long = 0L,
    @SerialName("max_files_per_site") val maxFilesPerSite: Int = 0,
    @SerialName("max_active_per_owner") val maxActivePerOwner: Int = 0,
    @SerialName("max_versions_per_site") val maxVersionsPerSite: Int = 0,
    @SerialName("max_pending_drafts_per_owner") val maxPendingDraftsPerOwner: Int = 0,
    @SerialName("max_total_hub_bytes") val maxTotalHubBytes: Long = 0L,
    @SerialName("max_state_value_bytes") val maxStateValueBytes: Int = 0,
    @SerialName("max_state_bytes_per_page") val maxStateBytesPerPage: Long = 0L,
    @SerialName("max_state_keys_per_page") val maxStateKeysPerPage: Int = 0,
    @SerialName("max_state_bytes_per_owner") val maxStateBytesPerOwner: Long = 0L,
    @SerialName("max_state_total_hub_bytes") val maxStateTotalHubBytes: Long = 0L,
)

object ArtifactLimitsSerializer : WireSerializer<ArtifactLimits>(ArtifactLimits.generatedSerializer())

/** Hub availability, publishing origin and defaults (`GET /api/v1/artifacts/config`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactConfigSerializer::class)
data class ArtifactConfig(
    val enabled: Boolean = false,
    @SerialName("public_origin") val publicOrigin: String = "",
    val mode: String = "path",
    @SerialName("default_network") val defaultNetwork: ArtifactNetworkLevel = ArtifactNetworkLevel.Standard,
    @SerialName("default_allow_downloads") val defaultAllowDownloads: Boolean = false,
    @SerialName("default_expiry_days") val defaultExpiryDays: Int = 7,
    @SerialName("globally_paused") val globallyPaused: Boolean = false,
    val limits: ArtifactLimits = ArtifactLimits(),
)

object ArtifactConfigSerializer : WireSerializer<ArtifactConfig>(ArtifactConfig.generatedSerializer())

/** A published web page or static site owned by the user (`GET /api/v1/artifacts`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactSerializer::class)
data class Artifact(
    @SerialName("artifact_id") val artifactId: String = "",
    val title: String = "",
    val summary: String? = null,
    val status: ArtifactStatus = ArtifactStatus.Unknown,
    val expired: Boolean = false,
    @SerialName("current_version") val currentVersion: Int = 1,
    val revision: Long = 0L,
    @SerialName("network_level") val networkLevel: ArtifactNetworkLevel = ArtifactNetworkLevel.Standard,
    @SerialName("allow_downloads") val allowDownloads: Boolean = false,
    @SerialName("entry_path") val entryPath: String = "index.html",
    @SerialName("content_sha256") val contentSha256: String = "",
    @SerialName("total_bytes") val totalBytes: Long = 0L,
    @SerialName("file_count") val fileCount: Int = 0,
    @SerialName("source_kind") val sourceKind: ArtifactSourceKind = ArtifactSourceKind.Unknown,
    @SerialName("source_machine_id") val sourceMachineId: String? = null,
    @SerialName("source_machine_name") val sourceMachineName: String? = null,
    @SerialName("source_session_id") val sourceSessionId: String? = null,
    @SerialName("source_session_title") val sourceSessionTitle: String? = null,
    @SerialName("source_todo_id") val sourceTodoId: String? = null,
    @SerialName("source_todo_title") val sourceTodoTitle: String? = null,
    @SerialName("auto_update_enabled") val autoUpdateEnabled: Boolean = false,
    @SerialName("auto_update_source_kind") val autoUpdateSourceKind: ArtifactSourceKind? = null,
    @SerialName("auto_update_machine_id") val autoUpdateMachineId: String? = null,
    @SerialName("auto_update_conversation") val autoUpdateConversation: String? = null,
    @SerialName("can_toggle_auto_update") val canToggleAutoUpdate: Boolean = false,
    @WireTime @SerialName("expires_at") val expiresAt: String? = null,
    @SerialName("expiry_reminder_muted") val expiryReminderMuted: Boolean = false,
    @SerialName("view_count") val viewCount: Long = 0L,
    @WireTime @SerialName("last_viewed_at") val lastViewedAt: String? = null,
    @WireTime @SerialName("revoked_at") val revokedAt: String? = null,
    @SerialName("revoked_by_kind") val revokedByKind: String? = null,
    @SerialName("revoked_reason") val revokedReason: String? = null,
    val url: String? = null,
    @SerialName("link_unavailable") val linkUnavailable: Boolean = false,
    val files: List<ArtifactFileEntry> = emptyList(),
    @WireTime @SerialName("created_at") val createdAt: String? = null,
    @WireTime @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("state_bytes") val stateBytes: Long = 0L,
    @SerialName("state_key_count") val stateKeyCount: Int = 0,
    @SerialName("owner_state_locked") val ownerStateLocked: Boolean = false,
    @SerialName("guest_append_enabled") val guestAppendEnabled: Boolean = false,
)

object ArtifactSerializer : WireSerializer<Artifact>(Artifact.generatedSerializer())

/** A pending or settled web publishing draft (`GET /api/v1/artifact-drafts/{draft_id}`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactDraftSerializer::class)
data class ArtifactDraft(
    @SerialName("draft_id") val draftId: String = "",
    @SerialName("source_kind") val sourceKind: ArtifactSourceKind = ArtifactSourceKind.Unknown,
    @SerialName("source_conversation") val sourceConversation: String? = null,
    @SerialName("source_machine_id") val sourceMachineId: String? = null,
    @SerialName("source_machine_name") val sourceMachineName: String? = null,
    @SerialName("source_session_id") val sourceSessionId: String? = null,
    @SerialName("source_session_title") val sourceSessionTitle: String? = null,
    @SerialName("source_todo_id") val sourceTodoId: String? = null,
    @SerialName("source_todo_title") val sourceTodoTitle: String? = null,
    @SerialName("allow_auto_update_opt_in") val allowAutoUpdateOptIn: Boolean = false,
    @SerialName("target_artifact_id") val targetArtifactId: String? = null,
    val status: ArtifactDraftStatus = ArtifactDraftStatus.Unknown,
    val title: String = "",
    val summary: String? = null,
    @SerialName("network_level") val networkLevel: ArtifactNetworkLevel = ArtifactNetworkLevel.Standard,
    @SerialName("allow_downloads") val allowDownloads: Boolean = false,
    @SerialName("entry_path") val entryPath: String = "index.html",
    @SerialName("content_sha256") val contentSha256: String = "",
    @SerialName("total_bytes") val totalBytes: Long = 0L,
    @SerialName("file_count") val fileCount: Int = 0,
    val warnings: List<ArtifactWarning> = emptyList(),
    @SerialName("suggested_expiry_days") val suggestedExpiryDays: Int = 7,
    @WireTime @SerialName("current_expires_at") val currentExpiresAt: String? = null,
    @SerialName("current_expiry_long_term") val currentExpiryLongTerm: Boolean = false,
    @SerialName("fallback_reason") val fallbackReason: String? = null,
    val revision: Long = 0L,
    @SerialName("published_artifact_id") val publishedArtifactId: String? = null,
    @SerialName("published_version") val publishedVersion: Int? = null,
    @SerialName("interaction_id") val interactionId: String? = null,
    val files: List<ArtifactFileEntry> = emptyList(),
    @WireTime @SerialName("expires_at") val expiresAt: String? = null,
    @WireTime @SerialName("created_at") val createdAt: String? = null,
    @WireTime @SerialName("updated_at") val updatedAt: String? = null,
)

object ArtifactDraftSerializer : WireSerializer<ArtifactDraft>(ArtifactDraft.generatedSerializer())

/** One recorded version entry of a published page (`GET /api/v1/artifacts/{id}/versions`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactVersionSerializer::class)
data class ArtifactVersion(
    val version: Int = 0,
    val title: String = "",
    @SerialName("network_level") val networkLevel: ArtifactNetworkLevel = ArtifactNetworkLevel.Standard,
    @SerialName("allow_downloads") val allowDownloads: Boolean = false,
    @SerialName("content_sha256") val contentSha256: String = "",
    @SerialName("total_bytes") val totalBytes: Long = 0L,
    @SerialName("file_count") val fileCount: Int = 0,
    @SerialName("by_kind") val byKind: String = "",
    @SerialName("by_actor") val byActor: String? = null,
    val note: String? = null,
    @WireTime @SerialName("created_at") val createdAt: String? = null,
)

object ArtifactVersionSerializer : WireSerializer<ArtifactVersion>(ArtifactVersion.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactListResponseSerializer::class)
data class ArtifactListResponse(
    val artifacts: List<Artifact> = emptyList(),
    @SerialName("globally_paused") val globallyPaused: Boolean = false,
)

object ArtifactListResponseSerializer : WireSerializer<ArtifactListResponse>(ArtifactListResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactSingleResponseSerializer::class)
data class ArtifactSingleResponse(
    val artifact: Artifact = Artifact(),
)

object ArtifactSingleResponseSerializer : WireSerializer<ArtifactSingleResponse>(ArtifactSingleResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactLinkResponseSerializer::class)
data class ArtifactLinkResponse(
    val url: String = "",
)

object ArtifactLinkResponseSerializer : WireSerializer<ArtifactLinkResponse>(ArtifactLinkResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactVersionsResponseSerializer::class)
data class ArtifactVersionsResponse(
    val versions: List<ArtifactVersion> = emptyList(),
)

object ArtifactVersionsResponseSerializer :
    WireSerializer<ArtifactVersionsResponse>(ArtifactVersionsResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactPreviewTokenResponseSerializer::class)
data class ArtifactPreviewTokenResponse(
    @SerialName("preview_url") val previewUrl: String = "",
    @WireTime @SerialName("expires_at") val expiresAt: String? = null,
)

object ArtifactPreviewTokenResponseSerializer :
    WireSerializer<ArtifactPreviewTokenResponse>(ArtifactPreviewTokenResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactDraftListResponseSerializer::class)
data class ArtifactDraftListResponse(
    val drafts: List<ArtifactDraft> = emptyList(),
)

object ArtifactDraftListResponseSerializer :
    WireSerializer<ArtifactDraftListResponse>(ArtifactDraftListResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactDraftDetailResponseSerializer::class)
data class ArtifactDraftDetailResponse(
    val draft: ArtifactDraft = ArtifactDraft(),
    @SerialName("preview_url") val previewUrl: String = "",
)

object ArtifactDraftDetailResponseSerializer :
    WireSerializer<ArtifactDraftDetailResponse>(ArtifactDraftDetailResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactDraftSingleResponseSerializer::class)
data class ArtifactDraftSingleResponse(
    val draft: ArtifactDraft = ArtifactDraft(),
)

object ArtifactDraftSingleResponseSerializer :
    WireSerializer<ArtifactDraftSingleResponse>(ArtifactDraftSingleResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = ArtifactOwnerSessionResponseSerializer::class)
data class ArtifactOwnerSessionResponse(
    @SerialName("public_url") val publicUrl: String = "",
    @SerialName("claim_url") val claimUrl: String = "",
    @WireTime @SerialName("claim_expires_at") val claimExpiresAt: String? = null,
) {
    /** Never expose the one-time `claim_url` credential in logs or stack traces. */
    override fun toString(): String =
        "ArtifactOwnerSessionResponse(publicUrl=$publicUrl, claimUrl=<redacted>, claimExpiresAt=$claimExpiresAt)"
}

object ArtifactOwnerSessionResponseSerializer :
    WireSerializer<ArtifactOwnerSessionResponse>(ArtifactOwnerSessionResponse.generatedSerializer())

/** Response body for `POST /api/v1/artifacts/owner-sessions/revoke-all`. */
@KeepGeneratedSerializer
@Serializable(with = ArtifactOwnerSessionsRevokeAllResponseSerializer::class)
data class ArtifactOwnerSessionsRevokeAllResponse(
    val revoked: Long = 0L,
)

object ArtifactOwnerSessionsRevokeAllResponseSerializer :
    WireSerializer<ArtifactOwnerSessionsRevokeAllResponse>(
        ArtifactOwnerSessionsRevokeAllResponse.generatedSerializer(),
    )

/** Response body for `POST /api/v1/artifacts/{id}/permanent-delete`. */
@KeepGeneratedSerializer
@Serializable(with = ArtifactPermanentDeleteResponseSerializer::class)
data class ArtifactPermanentDeleteResponse(
    @SerialName("artifact_id") val artifactId: String = "",
    val deleted: Boolean = false,
    @SerialName("audit_id") val auditId: String = "",
)

object ArtifactPermanentDeleteResponseSerializer :
    WireSerializer<ArtifactPermanentDeleteResponse>(ArtifactPermanentDeleteResponse.generatedSerializer())

/** Per-scope byte and key usage totals for one published page (`GET /api/v1/artifacts/{id}/state`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateUsageSerializer::class)
data class ArtifactStateUsage(
    @SerialName("mine_bytes") val mineBytes: Long = 0L,
    @SerialName("mine_keys") val mineKeys: Int = 0,
    @SerialName("public_read_bytes") val publicReadBytes: Long = 0L,
    @SerialName("public_read_keys") val publicReadKeys: Int = 0,
    @SerialName("guest_append_bytes") val guestAppendBytes: Long = 0L,
    @SerialName("guest_append_keys") val guestAppendKeys: Int = 0,
) {
    val ownerBytes: Long get() = mineBytes + publicReadBytes
    val ownerKeys: Int get() = mineKeys + publicReadKeys
    val totalBytes: Long get() = mineBytes + publicReadBytes + guestAppendBytes
    val totalKeys: Int get() = mineKeys + publicReadKeys + guestAppendKeys

    fun bytesFor(scope: ArtifactStateScope): Long = when (scope) {
        ArtifactStateScope.Mine -> mineBytes
        ArtifactStateScope.PublicRead -> publicReadBytes
        ArtifactStateScope.GuestAppend -> guestAppendBytes
        ArtifactStateScope.Unknown -> 0L
    }

    fun keysFor(scope: ArtifactStateScope): Int = when (scope) {
        ArtifactStateScope.Mine -> mineKeys
        ArtifactStateScope.PublicRead -> publicReadKeys
        ArtifactStateScope.GuestAppend -> guestAppendKeys
        ArtifactStateScope.Unknown -> 0
    }

    fun bytesFor(target: ArtifactStateScopeTarget): Long = when (target) {
        ArtifactStateScopeTarget.All -> totalBytes
        ArtifactStateScopeTarget.Mine -> mineBytes
        ArtifactStateScopeTarget.PublicRead -> publicReadBytes
        ArtifactStateScopeTarget.GuestAppend -> guestAppendBytes
        ArtifactStateScopeTarget.Unknown -> 0L
    }

    fun keysFor(target: ArtifactStateScopeTarget): Int = when (target) {
        ArtifactStateScopeTarget.All -> totalKeys
        ArtifactStateScopeTarget.Mine -> mineKeys
        ArtifactStateScopeTarget.PublicRead -> publicReadKeys
        ArtifactStateScopeTarget.GuestAppend -> guestAppendKeys
        ArtifactStateScopeTarget.Unknown -> 0
    }
}

object ArtifactStateUsageSerializer :
    WireSerializer<ArtifactStateUsage>(ArtifactStateUsage.generatedSerializer())

/** Storage quota limits returned with page-data listings (`GET /api/v1/artifacts/{id}/state`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateLimitsSerializer::class)
data class ArtifactStateLimits(
    @SerialName("max_value_bytes") val maxValueBytes: Int = 262_144,
    @SerialName("max_page_bytes") val maxPageBytes: Long = 10_485_760L,
    @SerialName("max_page_keys") val maxPageKeys: Int = 5_000,
    @SerialName("max_owner_bytes") val maxOwnerBytes: Long = 104_857_600L,
)

object ArtifactStateLimitsSerializer :
    WireSerializer<ArtifactStateLimits>(ArtifactStateLimits.generatedSerializer())

/** One stored key entry in a published page's cloud data (`GET /api/v1/artifacts/{id}/state[/item]`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateItemSerializer::class)
data class ArtifactStateItem(
    val key: String = "",
    val scope: ArtifactStateScope = ArtifactStateScope.Unknown,
    val value: JsonElement? = null,
    val rev: Long = 0L,
    val bytes: Int = 0,
    @WireTime @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("updated_by") val updatedBy: ArtifactStateWriter = ArtifactStateWriter.Unknown,
    val by: ArtifactStateEntryAuthor? = null,
)

object ArtifactStateItemSerializer :
    WireSerializer<ArtifactStateItem>(ArtifactStateItem.generatedSerializer())

/** Paginated list of saved page-data keys plus page/owner quota snapshots (`GET /api/v1/artifacts/{id}/state`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateListResponseSerializer::class)
data class ArtifactStateListResponse(
    val items: List<ArtifactStateItem> = emptyList(),
    @SerialName("next_cursor") val nextCursor: String? = null,
    val usage: ArtifactStateUsage = ArtifactStateUsage(),
    @SerialName("owner_bytes") val ownerBytes: Long = 0L,
    val limits: ArtifactStateLimits = ArtifactStateLimits(),
    val locked: Boolean = false,
)

object ArtifactStateListResponseSerializer :
    WireSerializer<ArtifactStateListResponse>(ArtifactStateListResponse.generatedSerializer())

/** Single-key lookup envelope (`GET /api/v1/artifacts/{id}/state/item`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateItemResponseSerializer::class)
data class ArtifactStateItemResponse(
    val item: ArtifactStateItem = ArtifactStateItem(),
)

object ArtifactStateItemResponseSerializer :
    WireSerializer<ArtifactStateItemResponse>(ArtifactStateItemResponse.generatedSerializer())

/** Single-key deletion response (`DELETE /api/v1/artifacts/{id}/state/item`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateDeleteItemResponseSerializer::class)
data class ArtifactStateDeleteItemResponse(
    val deleted: Boolean = false,
)

object ArtifactStateDeleteItemResponseSerializer :
    WireSerializer<ArtifactStateDeleteItemResponse>(ArtifactStateDeleteItemResponse.generatedSerializer())

/** Scope or full page-data clear response (`DELETE /api/v1/artifacts/{id}/state`). */
@KeepGeneratedSerializer
@Serializable(with = ArtifactStateClearResponseSerializer::class)
data class ArtifactStateClearResponse(
    val deleted: Int = 0,
)

object ArtifactStateClearResponseSerializer :
    WireSerializer<ArtifactStateClearResponse>(ArtifactStateClearResponse.generatedSerializer())

/** Downloaded JSON export payload for a published page (`GET /api/v1/artifacts/{id}/state/export`). */
class ArtifactStateExportResult(
    val bytes: ByteArray,
    val filename: String,
) {
    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is ArtifactStateExportResult) return false
        return filename == other.filename && bytes.contentEquals(other.bytes)
    }

    override fun hashCode(): Int = 31 * filename.hashCode() + bytes.contentHashCode()

    override fun toString(): String = "ArtifactStateExportResult(filename=$filename, bytes=${bytes.size})"
}

/** Request body for `PATCH /api/v1/artifacts/{id}`. */
@Serializable
data class ArtifactUpdateRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
    val title: String? = null,
    @SerialName("expires_in_days") val expiresInDays: Int? = null,
    @SerialName("auto_update_enabled") val autoUpdateEnabled: Boolean? = null,
    @SerialName("network_level") val networkLevel: ArtifactNetworkLevel? = null,
    @SerialName("allow_downloads") val allowDownloads: Boolean? = null,
    @SerialName("expiry_reminder_muted") val expiryReminderMuted: Boolean? = null,
    @SerialName("owner_state_locked") val ownerStateLocked: Boolean? = null,
    @SerialName("guest_append_enabled") val guestAppendEnabled: Boolean? = null,
)

/** Request body for `POST /api/v1/artifacts/{id}/restore`. */
@Serializable
data class ArtifactRestoreRequest(
    val version: Int,
    @SerialName("expected_revision") val expectedRevision: Long,
)

/** Request body for `DELETE /api/v1/artifacts/{id}`. */
@Serializable
data class ArtifactRevokeRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
)

/** Request body for `POST /api/v1/artifacts/{id}/republish`. */
@Serializable
data class ArtifactRepublishRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
    @kotlinx.serialization.EncodeDefault(kotlinx.serialization.EncodeDefault.Mode.ALWAYS)
    @SerialName("expires_in_days") val expiresInDays: Int = 7,
)

/** Request body for JSON-based `POST /api/v1/artifact-drafts`. */
@Serializable
data class ArtifactDraftJsonRequest(
    @SerialName("draft_id") val draftId: String? = null,
    val title: String,
    val summary: String? = null,
    @SerialName("network_level") val networkLevel: ArtifactNetworkLevel? = null,
    @SerialName("allow_downloads") val allowDownloads: Boolean? = null,
    @SerialName("target_artifact_id") val targetArtifactId: String? = null,
    @SerialName("suggested_expiry_days") val suggestedExpiryDays: Int? = null,
    val html: String,
)

/** Request body for `POST /api/v1/artifact-drafts/{draft_id}/publish`. */
@Serializable
data class ArtifactDraftPublishRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
    @SerialName("content_sha256") val contentSha256: String,
    @kotlinx.serialization.EncodeDefault(kotlinx.serialization.EncodeDefault.Mode.ALWAYS)
    val confirmed: Boolean = true,
    @SerialName("expires_in_days") val expiresInDays: Int? = null,
    @kotlinx.serialization.EncodeDefault(kotlinx.serialization.EncodeDefault.Mode.ALWAYS)
    @SerialName("auto_update") val autoUpdate: Boolean = false,
)

/** Request body for `POST /api/v1/artifact-drafts/{draft_id}/decline`. */
@Serializable
data class ArtifactDraftDeclineRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
)

/** Request body for `POST /api/v1/artifacts/owner-session`. */
@Serializable
data class ArtifactOwnerSessionRequest(
    @SerialName("artifact_id") val artifactId: String,
)

/** Request body for `POST /api/v1/artifacts/{id}/permanent-delete`. */
@Serializable
data class ArtifactPermanentDeleteRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
)

/** Parsed payload of a `web_publish` confirmation interaction card (`Interaction.toolInput`). */
data class ArtifactConfirmCardPayload(
    val draftId: String,
    val revision: Long,
    val contentSha256: String,
    val previewUrl: String,
    val title: String,
    val summary: String? = null,
    val targetArtifactId: String? = null,
    val networkLevel: ArtifactNetworkLevel = ArtifactNetworkLevel.Standard,
    val allowDownloads: Boolean = false,
    val suggestedExpiryDays: Int = 7,
    val currentExpiresAt: String? = null,
    val currentExpiryLongTerm: Boolean = false,
    val allowAutoUpdateOptIn: Boolean = false,
    val fileCount: Int = 1,
    val totalBytes: Long = 0L,
    val fallbackReason: String? = null,
    val warnings: List<ArtifactWarning> = emptyList(),
    val sourceKind: ArtifactSourceKind = ArtifactSourceKind.Unknown,
    val sourceMachineId: String? = null,
    val sourceMachineName: String? = null,
    val sourceSessionId: String? = null,
    val sourceSessionTitle: String? = null,
    val sourceTodoId: String? = null,
    val sourceTodoTitle: String? = null,
) {
    val isUpdate: Boolean get() = !targetArtifactId.isNullOrBlank()
}

/** Converts a refreshed [ArtifactDraftDetailResponse] back into an [ArtifactConfirmCardPayload]. */
fun ArtifactDraftDetailResponse.toConfirmCardPayload(): ArtifactConfirmCardPayload =
    ArtifactConfirmCardPayload(
        draftId = draft.draftId,
        revision = draft.revision,
        contentSha256 = draft.contentSha256,
        previewUrl = previewUrl,
        title = draft.title,
        summary = draft.summary,
        targetArtifactId = draft.targetArtifactId?.takeIf(String::isNotBlank),
        networkLevel = draft.networkLevel.takeIf { it != ArtifactNetworkLevel.Unknown } ?: ArtifactNetworkLevel.Standard,
        allowDownloads = draft.allowDownloads,
        suggestedExpiryDays = normalizeConfirmSuggestedExpiry(draft.suggestedExpiryDays, !draft.targetArtifactId.isNullOrBlank()),
        currentExpiresAt = draft.currentExpiresAt?.takeIf(String::isNotBlank),
        currentExpiryLongTerm = draft.currentExpiryLongTerm,
        allowAutoUpdateOptIn = draft.allowAutoUpdateOptIn,
        fileCount = draft.fileCount.coerceAtLeast(1),
        totalBytes = draft.totalBytes.coerceAtLeast(0L),
        fallbackReason = draft.fallbackReason?.takeIf(String::isNotBlank),
        warnings = draft.warnings,
        sourceKind = draft.sourceKind,
        sourceMachineId = draft.sourceMachineId?.takeIf(String::isNotBlank),
        sourceMachineName = draft.sourceMachineName?.takeIf(String::isNotBlank),
        sourceSessionId = draft.sourceSessionId?.takeIf(String::isNotBlank),
        sourceSessionTitle = draft.sourceSessionTitle?.takeIf(String::isNotBlank),
        sourceTodoId = draft.sourceTodoId?.takeIf(String::isNotBlank),
        sourceTodoTitle = draft.sourceTodoTitle?.takeIf(String::isNotBlank),
    )

/**
 * Parses `Interaction.toolInput` for a `web_publish` confirmation card, matching
 * `parseArtifactConfirmPayload` in `web/src/lib/artifacts.ts`.
 */
fun parseArtifactConfirmPayload(raw: JsonElement?): ArtifactConfirmCardPayload? {
    val obj = raw as? JsonObject ?: return null
    val draftId = obj.stringField("draft_id")?.takeIf(String::isNotEmpty) ?: return null
    val revision = obj.longField("revision")?.takeIf { it > 0L } ?: return null
    val contentSha256 = obj.stringField("content_sha256")?.takeIf(String::isNotEmpty) ?: return null
    val title = obj.stringField("title") ?: return null
    val targetArtifactId = obj.stringField("target_artifact_id")?.takeIf(String::isNotEmpty)
    val isUpdate = targetArtifactId != null
    val rawNetwork = ArtifactNetworkLevel.fromWire(obj.stringField("network_level"))
    val networkLevel = if (rawNetwork == ArtifactNetworkLevel.Unknown) ArtifactNetworkLevel.Standard else rawNetwork
    val warnings = (obj["warnings"] as? JsonArray)?.mapNotNull { entry ->
        val w = entry as? JsonObject ?: return@mapNotNull null
        val kind = w.stringField("kind")?.takeIf(String::isNotEmpty) ?: return@mapNotNull null
        ArtifactWarning(
            kind = kind,
            rule = w.stringField("rule"),
            file = w.stringField("file"),
            line = w.intField("line"),
            snippet = w.stringField("snippet"),
            message = w.stringField("message"),
        )
    }.orEmpty()
    return ArtifactConfirmCardPayload(
        draftId = draftId,
        revision = revision,
        contentSha256 = contentSha256,
        previewUrl = obj.stringField("preview_url").orEmpty(),
        title = title,
        summary = obj.stringField("summary"),
        targetArtifactId = targetArtifactId,
        networkLevel = networkLevel,
        allowDownloads = obj.booleanField("allow_downloads") == true,
        suggestedExpiryDays = normalizeConfirmSuggestedExpiry(obj.intField("suggested_expiry_days"), isUpdate),
        currentExpiresAt = obj.stringField("current_expires_at")?.takeIf(String::isNotEmpty),
        currentExpiryLongTerm = obj.booleanField("current_expiry_long_term") == true,
        allowAutoUpdateOptIn = obj.booleanField("allow_auto_update_opt_in") == true,
        fileCount = obj.intField("file_count")?.takeIf { it >= 0 } ?: 1,
        totalBytes = obj.longField("total_bytes")?.takeIf { it >= 0L } ?: 0L,
        fallbackReason = obj.stringField("fallback_reason")?.takeIf(String::isNotEmpty),
        warnings = warnings,
        sourceKind = ArtifactSourceKind.fromWire(obj.stringField("source_kind")),
        sourceMachineId = obj.stringField("source_machine_id")?.takeIf(String::isNotEmpty),
        sourceMachineName = obj.stringField("source_machine_name")?.takeIf(String::isNotEmpty),
        sourceSessionId = obj.stringField("source_session_id")?.takeIf(String::isNotEmpty),
        sourceSessionTitle = obj.stringField("source_session_title")?.takeIf(String::isNotEmpty),
        sourceTodoId = obj.stringField("source_todo_id")?.takeIf(String::isNotEmpty),
        sourceTodoTitle = obj.stringField("source_todo_title")?.takeIf(String::isNotEmpty),
    )
}

private fun normalizeConfirmSuggestedExpiry(days: Int?, isUpdate: Boolean): Int {
    if (isUpdate && days == ARTIFACT_EXPIRY_KEEP_CURRENT) return ARTIFACT_EXPIRY_KEEP_CURRENT
    return if (days != null && days in ARTIFACT_EXPIRY_CHOICES) days else 7
}

private fun JsonObject.stringField(name: String): String? =
    (this[name] as? JsonPrimitive)?.takeIf(JsonPrimitive::isString)?.contentOrNull

private fun JsonObject.booleanField(name: String): Boolean? =
    (this[name] as? JsonPrimitive)?.takeIf { !it.isString }?.booleanOrNull

private fun JsonObject.intField(name: String): Int? =
    (this[name] as? JsonPrimitive)?.takeIf { !it.isString }?.intOrNull

private fun JsonObject.longField(name: String): Long? =
    (this[name] as? JsonPrimitive)?.takeIf { !it.isString }?.longOrNull

/**
 * Top-level typed failure thrown by Web Publishing endpoints so callers can distinguish
 * `409 draft_changed`, `409 revision_conflict`, `409 link_key_unavailable`,
 * `403 owner_enrollment_required`, and old-Hub `404`/`405` responses.
 */
class ArtifactsApiException(
    val code: String?,
    val serverMessage: String?,
    val httpStatus: Int,
    cause: Throwable? = null,
) : IOException(serverMessage ?: code ?: "HTTP $httpStatus", cause) {
    val isDraftChanged: Boolean
        get() = code == CODE_DRAFT_CHANGED || code == CODE_REVISION_CONFLICT

    val isUnavailableEndpoint: Boolean
        get() = httpStatus == 404 || httpStatus == 405

    val isOwnerEnrollmentRequired: Boolean
        get() = code == CODE_OWNER_ENROLLMENT_REQUIRED

    val isLinkKeyUnavailable: Boolean
        get() = code == CODE_LINK_KEY_UNAVAILABLE

    val isNotActive: Boolean
        get() = code == CODE_NOT_ACTIVE

    val isNotFound: Boolean
        get() = code == CODE_NOT_FOUND || httpStatus == 404

    val isNotRevoked: Boolean
        get() = code == CODE_NOT_REVOKED

    val isRevisionConflict: Boolean
        get() = code == CODE_REVISION_CONFLICT

    val isInvalidRequest: Boolean
        get() = code == CODE_INVALID_REQUEST

    companion object {
        const val CODE_DRAFT_CHANGED = "draft_changed"
        const val CODE_REVISION_CONFLICT = "revision_conflict"
        const val CODE_OWNER_ENROLLMENT_REQUIRED = "owner_enrollment_required"
        const val CODE_LINK_KEY_UNAVAILABLE = "link_key_unavailable"
        const val CODE_NOT_ACTIVE = "not_active"
        const val CODE_NOT_FOUND = "not_found"
        const val CODE_NOT_REVOKED = "not_revoked"
        const val CODE_INVALID_REQUEST = "invalid_request"
        const val CODE_DISABLED = "disabled"
    }
}
