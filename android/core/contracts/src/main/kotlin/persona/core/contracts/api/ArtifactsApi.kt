package persona.core.contracts.api

import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactDraftJsonRequest
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactLinkResponse
import persona.core.contracts.ArtifactListResponse
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactOwnerSessionResponse
import persona.core.contracts.ArtifactOwnerSessionsRevokeAllResponse
import persona.core.contracts.ArtifactPermanentDeleteResponse
import persona.core.contracts.ArtifactPreviewTokenResponse
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateItem
import persona.core.contracts.ArtifactStateListResponse
import persona.core.contracts.ArtifactStateScope
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactVersion
import persona.core.contracts.ArtifactsApiException

/**
 * Hub HTTP contract for Web Publishing (`/api/v1/artifacts*` and `/api/v1/artifact-drafts*`).
 *
 * Every endpoint is owner-scoped on the Hub; older Hubs without Web Publishing answer `404`/`405`
 * and callers degrade cleanly to hidden/unavailable without crashing.
 */
interface ArtifactsApi {
    suspend fun getConfig(): ArtifactConfig

    suspend fun listArtifacts(): ArtifactListResponse

    suspend fun getArtifactLink(id: String): ArtifactLinkResponse

    suspend fun mintPreviewToken(id: String): ArtifactPreviewTokenResponse

    suspend fun updateArtifact(id: String, patch: ArtifactUpdateRequest): Artifact

    suspend fun listVersions(id: String): List<ArtifactVersion>

    suspend fun restoreVersion(id: String, version: Int, expectedRevision: Long): Artifact

    suspend fun revokeArtifact(id: String, expectedRevision: Long): Artifact

    suspend fun republishArtifact(id: String, expectedRevision: Long, expiresInDays: Int = 7): Artifact

    suspend fun listDrafts(): List<ArtifactDraft>

    suspend fun getDraft(draftId: String): ArtifactDraftDetailResponse

    suspend fun createDraftJson(request: ArtifactDraftJsonRequest): ArtifactDraftDetailResponse

    suspend fun createDraftUpload(
        bytes: ByteArray,
        contentType: String,
        title: String,
        summary: String? = null,
        networkLevel: ArtifactNetworkLevel? = null,
        allowDownloads: Boolean? = null,
        expiresInDays: Int? = null,
        targetArtifactId: String? = null,
        draftId: String? = null,
    ): ArtifactDraftDetailResponse

    suspend fun publishDraft(draftId: String, request: ArtifactDraftPublishRequest): Artifact

    suspend fun declineDraft(draftId: String, expectedRevision: Long): ArtifactDraft

    suspend fun mintOwnerSession(artifactId: String): ArtifactOwnerSessionResponse

    suspend fun revokeAllOwnerSessions(): ArtifactOwnerSessionsRevokeAllResponse =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun permanentDeleteArtifact(id: String, expectedRevision: Long): ArtifactPermanentDeleteResponse =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun listArtifactState(
        id: String,
        scope: ArtifactStateScope = ArtifactStateScope.Mine,
        prefix: String? = null,
        limit: Int? = null,
        cursor: String? = null,
        includeValues: Boolean = false,
    ): ArtifactStateListResponse =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun getArtifactStateItem(
        id: String,
        scope: ArtifactStateScope,
        key: String,
    ): ArtifactStateItem =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun deleteArtifactStateItem(
        id: String,
        scope: ArtifactStateScope,
        key: String,
        ifMatchRevision: Long? = null,
    ): Boolean =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun clearArtifactState(
        id: String,
        scope: ArtifactStateScopeTarget = ArtifactStateScopeTarget.All,
    ): Int =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)

    suspend fun exportArtifactState(
        id: String,
        scope: ArtifactStateScopeTarget = ArtifactStateScopeTarget.All,
    ): ArtifactStateExportResult =
        throw ArtifactsApiException(ArtifactsApiException.CODE_NOT_FOUND, "Not supported", 404)
}
