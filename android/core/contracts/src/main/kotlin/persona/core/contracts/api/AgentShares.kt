package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.SessionKey

/** The one codec for sharing bodies: unknown fields are ignored, absent optional fields are omitted rather than sent as null. */
val AgentShareJson: kotlinx.serialization.json.Json = kotlinx.serialization.json.Json {
    ignoreUnknownKeys = true; encodeDefaults = true; explicitNulls = false
}

/** Which conversation kind a share targets: an Agent session or a Persona assistant conversation. */
enum class ShareTargetKind(val wire: String) {
    Agent("agent"),
    Assistant("assistant");

    companion object {
        /** Authoritative wire parser: only `"assistant"` selects [Assistant]; empty, `"agent"`, or unknown fail safe to [Agent]. */
        fun fromWire(value: String?): ShareTargetKind =
            if (value?.trim() == Assistant.wire) Assistant else Agent
    }
}

/** Captures the pairing, route and explicit session manager before any sharing request suspends. */
fun interface AgentSharesProvider {
    fun forSession(session: SessionKey, manager: String): AgentShares
    fun forSession(session: SessionKey, manager: String, kind: ShareTargetKind): AgentShares = forSession(session, manager)
}

/** Tokenless management except for the one-time create/recover response. Never persist or log capability URLs. */
interface AgentShares {
    /** Whether this handle targets Agent sessions or Persona assistant conversations. */
    val targetKind: ShareTargetKind get() = ShareTargetKind.Agent
    /** Active connected URL of the hub this session belongs to, for private-network one-click setup. */
    val connectedHubUrl: String? get() = null
    suspend fun catalog(snapshotId: String? = null, cursor: String? = null): ShareCatalog
    suspend fun preview(request: SharePreviewRequest): SharePreview
    suspend fun previewPage(previewId: String, cursor: String): SharePreview
    suspend fun create(request: ShareCreateRequest): ShareCreated
    suspend fun list(): ShareList
    suspend fun get(shareId: String): ShareDetail
    suspend fun messages(shareId: String, cursor: String? = null): ShareMessages
    suspend fun update(shareId: String, request: ShareUpdateRequest): ShareResult
    suspend fun revoke(shareId: String, expectedRevision: Long): ShareRevoked
    /** `POST /api/v1/sessions/{mid}/{sid}/ownership-claim` (`{"confirmed":true}`): single-owner or candidate self-claim. */
    suspend fun claimConfirm(): ShareOwnershipClaim = throw AgentShareFailure("source_unsupported", 409)
    /** `POST /api/v1/{agent-shares|assistant-shares}/{share_id}/link`: recovers or issues a copyable link. */
    suspend fun issueLink(shareId: String): ShareCreated = throw AgentShareFailure("share_link_unrecoverable", 409)
    /** `GET /api/v1/sharing/site`; null when an older hub does not expose the route. */
    suspend fun site(): SharingSite? = null
    /** `PUT /api/v1/sharing/site`; empty string clears a custom address and restores the hub default. */
    suspend fun setSite(origin: String): SharingSite = throw AgentShareFailure("route_not_found", 404)
    /** Rejects stale UI actions, including copying a link after an authority change. */
    fun requireCurrent()
}

/** Hub-scoped sharing address API (`GET`/`PUT /api/v1/sharing/site`) for Settings › Hub › Sharing links. */
interface SharingSiteApi {
    /** Active connected URL of the hub this API targets (for detecting a public reverse-proxy address). */
    val connectedHubUrl: String? get() = null
    suspend fun site(): SharingSite
    suspend fun setSite(origin: String): SharingSite
}

/** `GET`/`PUT /api/v1/sharing/site` (#26752): the address conversation share links open at. */
@Serializable
data class SharingSite(
    val origin: String = "",
    @SerialName("default_origin") val defaultOrigin: String = "",
    val source: String = "",
    val ready: Boolean = false,
    val http: Boolean = false,
    @SerialName("private_network") val privateNetwork: Boolean = false,
    @SerialName("can_edit") val canEdit: Boolean = false,
    val reason: String = "",
) {
    companion object {
        const val SOURCE_DEFAULT = "default"
        const val SOURCE_SETTINGS = "settings"
        const val SOURCE_CONFIG = "config"
    }
}

@Serializable
data class SharingSiteUpdate(
    /** Empty string clears a custom sharing address and restores the hub's default address. */
    val origin: String,
)

@OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)
@kotlinx.serialization.json.JsonClassDiscriminator("mode")
@Serializable
sealed interface ShareSelection {
    @Serializable @SerialName("all") data object All : ShareSelection
    @Serializable @SerialName("from") data class From(@SerialName("from_message_id") val fromMessageId: String) : ShareSelection
    @Serializable @SerialName("individual") data class Individual(@SerialName("message_ids") val messageIds: List<String>) : ShareSelection
}

@OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)
@kotlinx.serialization.json.JsonClassDiscriminator("kind")
@Serializable
sealed interface ShareExecution {
    @Serializable @SerialName("text") data class Text(val text: String) : ShareExecution
    @Serializable @SerialName("tool") data class Tool(
        @SerialName("tool_id") val toolId: String, val name: String, val arguments: String,
        val results: List<ShareToolResult> = emptyList(),
    ) : ShareExecution
    @Serializable @SerialName("agent") data class Agent(@SerialName("tool_id") val toolId: String, val text: String) : ShareExecution
}
@Serializable data class ShareToolResult(val text: String)
@Serializable data class ShareMessage(
    @SerialName("message_id") val messageId: String, val role: String, val text: String,
    val execution: List<ShareExecution>? = null,
)
@Serializable data class ShareCatalogMessage(
    @SerialName("message_id") val messageId: String, val role: String, val text: String, val selectable: Boolean,
)
@Serializable data class ShareCatalog(
    @SerialName("can_share") val canShare: Boolean,
    val reason: String? = null,
    @SerialName("can_include_future") val canIncludeFuture: Boolean = false,
    @SerialName("can_claim") val canClaim: Boolean = false,
    @SerialName("claim_kind") val claimKind: String? = null,
    @SerialName("snapshot_id") val snapshotId: String? = null,
    @SerialName("snapshot_version") val snapshotVersion: String? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
    val complete: Boolean = false,
    @SerialName("total_messages") val totalMessages: Int = 0,
    @SerialName("omitted_messages") val omittedMessages: Int = 0,
    /** Structural reason codes (for example `unknown_provenance`), each listed once. */
    val omissions: List<String> = emptyList(),
    @SerialName("omission_counts") val omissionCounts: Map<String, Int> = emptyMap(),
    @SerialName("first_message_at") val firstMessageAt: String? = null,
    @SerialName("last_message_at") val lastMessageAt: String? = null,
    @SerialName("recent_messages") val recentMessages: List<ShareMessage> = emptyList(),
    /** Authoritative share kind when sent by the hub (`"assistant"` or `"agent"`); empty/absent normalizes to `"agent"`. */
    @SerialName("target_kind") val targetKind: String? = null,
    /** Frozen assistant display name for an assistant-conversation share (e.g. "Persona"); absent for Agent shares. */
    @SerialName("agent_label") val agentLabel: String? = null,
    @SerialName("automated_summary_warning") val automatedSummaryWarning: Boolean = false,
    @SerialName("requires_insecure_transport_ack") val requiresInsecureTransportAck: Boolean = false,
    @SerialName("transport_warning") val transportWarning: String? = null,
    val messages: List<ShareCatalogMessage> = emptyList(),
    @SerialName("next_cursor") val nextCursor: String? = null,
)
@Serializable data class ShareOwnershipClaim(
    @SerialName("owner_subject") val ownerSubject: String = "",
    @SerialName("owner_revision") val ownerRevision: Long = 0,
    val incarnation: String = "",
    @SerialName("audit_id") val auditId: String = "",
)
@Serializable data class ShareSelectionSummary(val mode: String, val count: Int)
@Serializable data class ShareMetadata(
    @SerialName("share_id") val shareId: String,
    val revision: Long,
    @SerialName("content_version") val contentVersion: Long,
    val selection: ShareSelectionSummary,
    @SerialName("include_future") val includeFuture: Boolean,
    @SerialName("show_tools") val showTools: Boolean,
    @SerialName("open_at") val openAt: String? = null,
    @SerialName("created_at") val createdAt: String,
    @SerialName("updated_at") val updatedAt: String,
    @SerialName("expires_at") val expiresAt: String,
    val status: String,
    @SerialName("publication_status") val publicationStatus: String,
    @SerialName("pause_reason") val pauseReason: String? = null,
    @SerialName("public_url") val publicUrl: String? = null,
    @SerialName("target_kind") val targetKind: String? = null,
    @SerialName("agent_label") val agentLabel: String? = null,
) {
    /** Never include [publicUrl] in string representations or logs. */
    override fun toString(): String =
        "ShareMetadata(shareId=$shareId, revision=$revision, status=$status, publicationStatus=$publicationStatus)"
}
@Serializable data class ShareAcknowledgement(
    @SerialName("sensitive_content") val sensitiveContent: Boolean? = true,
    @SerialName("policy_version") val policyVersion: Int? = null,
    @SerialName("preview_id") val previewId: String? = null,
    @SerialName("insecure_transport") val insecureTransport: Boolean = false,
) {
    companion object {
        /** Minimal HTTP transport acknowledgement sent on direct create/update without mandatory preview. */
        fun insecureTransportOnly() = ShareAcknowledgement(
            sensitiveContent = null,
            policyVersion = null,
            previewId = null,
            insecureTransport = true,
        )
    }
}
@Serializable data class SharePreviewRequest(
    val operation: String,
    @SerialName("snapshot_id") val snapshotId: String? = null,
    @SerialName("snapshot_version") val snapshotVersion: String? = null,
    val selection: ShareSelection? = null,
    @SerialName("include_future") val includeFuture: Boolean,
    @SerialName("show_tools") val showTools: Boolean,
    @SerialName("expires_in_days") val expiresInDays: Int? = null,
    @SerialName("share_id") val shareId: String? = null,
    @SerialName("expected_revision") val expectedRevision: Long? = null,
    @SerialName("expected_content_version") val expectedContentVersion: Long? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
)
@Serializable data class SharePreview(
    @SerialName("preview_id") val previewId: String,
    @SerialName("expires_at") val expiresAt: String,
    @SerialName("policy_version") val policyVersion: Int,
    @SerialName("can_create") val canCreate: Boolean? = null,
    val reason: String? = null,
    @SerialName("selected_count") val selectedCount: Int,
    @SerialName("omitted_count") val omittedCount: Int,
    val omissions: List<String> = emptyList(),
    @SerialName("omission_counts") val omissionCounts: Map<String, Int> = emptyMap(),
    @SerialName("automated_summary_warning") val automatedSummaryWarning: Boolean = false,
    @SerialName("target_kind") val targetKind: String? = null,
    /** Frozen assistant display name for an assistant-conversation preview; absent for Agent shares and older hubs. */
    @SerialName("agent_label") val agentLabel: String? = null,
    val messages: List<ShareMessage> = emptyList(),
    @SerialName("next_cursor") val nextCursor: String? = null,
    @SerialName("requires_insecure_transport_ack") val requiresInsecureTransportAck: Boolean = false,
    /** The hub's localized plain-text warning; present only when [requiresInsecureTransportAck]. */
    @SerialName("transport_warning") val transportWarning: String? = null,
)
@Serializable data class ShareCreateRequest(
    @SerialName("client_request_id") val clientRequestId: String,
    val machine: String,
    @SerialName("session_id") val sessionId: String,
    @SerialName("snapshot_id") val snapshotId: String,
    @SerialName("snapshot_version") val snapshotVersion: String,
    val selection: ShareSelection,
    @SerialName("include_future") val includeFuture: Boolean = false,
    @SerialName("show_tools") val showTools: Boolean = false,
    @SerialName("expires_in_days") val expiresInDays: Int = 3,
    val acknowledgement: ShareAcknowledgement? = null,
    val title: String? = null,
    @SerialName("open_at") val openAt: String? = null,
)
/** Not a data class: generated toString must never contain the capability. */
@Serializable class ShareCreated(val share: ShareMetadata, @SerialName("public_url") val publicUrl: String) {
    override fun toString(): String = "ShareCreated(redacted)"
}
@Serializable data class ShareList(val shares: List<ShareMetadata> = emptyList())
@Serializable data class ShareDetail(
    val share: ShareMetadata,
    @SerialName("can_widen") val canWiden: Boolean,
    val reason: String? = null,
    @SerialName("requires_insecure_transport_ack") val requiresInsecureTransportAck: Boolean = false,
    @SerialName("transport_warning") val transportWarning: String? = null,
    @SerialName("target_kind") val targetKind: String? = null,
    @SerialName("agent_label") val agentLabel: String? = null,
)
@Serializable data class ShareMessages(
    val revision: Long, @SerialName("content_version") val contentVersion: Long,
    val messages: List<ShareMessage> = emptyList(), @SerialName("next_cursor") val nextCursor: String? = null,
    @SerialName("target_kind") val targetKind: String? = null,
    /** Frozen assistant display name on a sealed assistant-conversation share; absent for Agent shares and older hubs. */
    @SerialName("agent_label") val agentLabel: String? = null,
)
@Serializable data class ShareUpdateRequest(
    @SerialName("expected_revision") val expectedRevision: Long,
    @SerialName("expected_content_version") val expectedContentVersion: Long? = null,
    @SerialName("remove_message_ids") val removeMessageIds: List<String>? = null,
    @SerialName("snapshot_id") val snapshotId: String? = null,
    @SerialName("snapshot_version") val snapshotVersion: String? = null,
    val selection: ShareSelection? = null,
    @SerialName("show_tools") val showTools: Boolean? = null,
    @SerialName("include_future") val includeFuture: Boolean? = null,
    @SerialName("open_at") val openAt: String? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
    val acknowledgement: ShareAcknowledgement? = null,
)
@Serializable data class ShareResult(val share: ShareMetadata)
@Serializable data class ShareRevokeRequest(@SerialName("expected_revision") val expectedRevision: Long)
@Serializable data class ShareRevoked(@SerialName("share_id") val shareId: String, val revision: Long, val status: String)

/** Safe structural codes only: no response body, URL, receipt or exception cause is retained. */
class AgentShareFailure(override val code: String, override val status: Int? = null) :
    Exception("Agent sharing request failed"), HubCodedFailure
