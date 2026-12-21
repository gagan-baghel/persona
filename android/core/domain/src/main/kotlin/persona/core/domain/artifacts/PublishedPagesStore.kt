package persona.core.domain.artifacts

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactDraftJsonRequest
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactDraftStatus
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactPermanentDeleteResponse
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactVersion
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.api.ArtifactsApi
import persona.core.contracts.api.HubCodedFailure

/** Headless UI state for the Published Pages management screen. */
data class PublishedPagesState(
    val loading: Boolean = true,
    val refreshing: Boolean = false,
    val unsupportedHub: Boolean = false,
    val needsApproval: Boolean = false,
    val error: String? = null,
    val config: ArtifactConfig? = null,
    val globallyPaused: Boolean = false,
    val artifacts: List<Artifact> = emptyList(),
    val pendingDrafts: List<ArtifactDraft> = emptyList(),
    val query: String = "",
    val filter: ArtifactFilter = ArtifactFilter.All,
    val busyArtifactId: String? = null,
    val republishedLinks: Map<String, String> = emptyMap(),
) {
    val enabled: Boolean
        get() = config?.enabled == true && ArtifactOriginSecurity.normalizeOrigin(config.publicOrigin) != null

    val counts: ArtifactStatusCounts
        get() = countArtifactsByStatus(artifacts)

    val filteredArtifacts: List<Artifact>
        get() = filterArtifacts(artifacts, filter, query)
}

/**
 * Ephemeral target resolved for "Open page as owner".
 *
 * Never persist or log [url]: when [isClaimUrl] is true it carries a one-time short-lived owner claim token.
 */
class OwnerOpenTarget(
    val url: String,
    val isClaimUrl: Boolean,
) {
    override fun toString(): String = "OwnerOpenTarget(isClaimUrl=$isClaimUrl, url=<redacted>)"

    override fun equals(other: Any?): Boolean =
        other is OwnerOpenTarget && url == other.url && isClaimUrl == other.isClaimUrl

    override fun hashCode(): Int = 31 * url.hashCode() + isClaimUrl.hashCode()
}

/** Result of a single draft publish attempt, distinguishing `409 draft_changed` from generic errors. */
sealed interface DraftPublishOutcome {
    data class Published(val artifact: Artifact) : DraftPublishOutcome
    data class DraftChanged(val refreshed: ArtifactDraftDetailResponse?) : DraftPublishOutcome
    data class Failed(val error: Throwable) : DraftPublishOutcome
}

/**
 * Headless state holder and mutation coordinator for Published Pages management.
 */
class PublishedPagesStore(
    private val api: ArtifactsApi,
) {
    private val mutableState = MutableStateFlow(PublishedPagesState())
    val state: StateFlow<PublishedPagesState> = mutableState.asStateFlow()

    suspend fun load(isRefresh: Boolean = false) {
        mutableState.update {
            it.copy(
                loading = !isRefresh && it.config == null,
                refreshing = isRefresh,
                error = null,
                unsupportedHub = false,
            )
        }
        try {
            val cfg = api.getConfig()
            val hasValidOrigin = ArtifactOriginSecurity.normalizeOrigin(cfg.publicOrigin) != null
            if (!cfg.enabled || !hasValidOrigin) {
                mutableState.update {
                    it.copy(
                        loading = false,
                        refreshing = false,
                        needsApproval = false,
                        unsupportedHub = false,
                        config = cfg,
                        globallyPaused = cfg.globallyPaused,
                        artifacts = emptyList(),
                        pendingDrafts = emptyList(),
                    )
                }
                return
            }
            val (listRes, drafts) = coroutineScope {
                val listDeferred = async { api.listArtifacts() }
                val draftsDeferred = async {
                    try {
                        api.listDrafts()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        if (error is HubCodedFailure && error.status == 401) throw error
                        emptyList()
                    }
                }
                listDeferred.await() to draftsDeferred.await()
            }
            mutableState.update {
                it.copy(
                    loading = false,
                    refreshing = false,
                    needsApproval = false,
                    unsupportedHub = false,
                    error = null,
                    config = cfg,
                    globallyPaused = listRes.globallyPaused || cfg.globallyPaused,
                    artifacts = listRes.artifacts,
                    pendingDrafts = drafts.filter { d -> d.status == ArtifactDraftStatus.Pending },
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val unsupported = isUnsupportedWebPublishingHub(error)
            val needsApproval = error is ArtifactsApiException && error.isOwnerEnrollmentRequired
            mutableState.update {
                it.copy(
                    loading = false,
                    refreshing = false,
                    unsupportedHub = unsupported,
                    needsApproval = needsApproval,
                    error = if (unsupported || needsApproval) null else (error.message ?: error::class.simpleName),
                )
            }
        }
    }

    fun setQuery(query: String) {
        mutableState.update { it.copy(query = query) }
    }

    fun setFilter(filter: ArtifactFilter) {
        mutableState.update { it.copy(filter = filter) }
    }

    suspend fun fetchShareLink(artifactId: String): String =
        withBusy(artifactId) { api.getArtifactLink(artifactId).url }

    suspend fun fetchPreviewUrl(artifactId: String): String =
        withBusy(artifactId) { api.mintPreviewToken(artifactId).previewUrl }

    /**
     * Resolves an ephemeral browser URL to open [artifact] as its owner.
     *
     * Prefers `POST /api/v1/artifacts/owner-session` (`claim_url`); falls back to the public link
     * only on older Hubs that answer `404`/`405` for the owner-session endpoint.
     */
    suspend fun fetchOwnerOpenTarget(artifact: Artifact): OwnerOpenTarget = withBusy(artifact.artifactId) {
        val claimUrl = try {
            api.mintOwnerSession(artifact.artifactId).claimUrl
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ArtifactsApiException) {
            if (error.isUnavailableEndpoint) null else throw error
        }
        val cleanClaim = claimUrl?.takeIf(String::isNotBlank)
        if (cleanClaim != null) {
            OwnerOpenTarget(url = cleanClaim, isClaimUrl = true)
        } else {
            OwnerOpenTarget(url = api.getArtifactLink(artifact.artifactId).url, isClaimUrl = false)
        }
    }

    suspend fun fetchOwnerOpenUrl(artifact: Artifact): String = fetchOwnerOpenTarget(artifact).url

    suspend fun revokeAllOwnerSessions(): Long = api.revokeAllOwnerSessions().revoked

    suspend fun permanentDelete(artifact: Artifact): ArtifactPermanentDeleteResponse = withBusy(artifact.artifactId) {
        val result = api.permanentDeleteArtifact(artifact.artifactId, artifact.revision)
        mutableState.update { state ->
            state.copy(
                artifacts = state.artifacts.filterNot { it.artifactId == artifact.artifactId },
                pendingDrafts = state.pendingDrafts.filterNot { it.targetArtifactId == artifact.artifactId },
                republishedLinks = state.republishedLinks - artifact.artifactId,
            )
        }
        result
    }

    suspend fun setOwnerStateLocked(artifact: Artifact, locked: Boolean): Artifact = withBusy(artifact.artifactId) {
        val updated = api.updateArtifact(
            id = artifact.artifactId,
            patch = ArtifactUpdateRequest(
                expectedRevision = artifact.revision,
                ownerStateLocked = locked,
            ),
        )
        replaceArtifact(updated)
        updated
    }

    suspend fun exportState(
        artifactId: String,
        scope: ArtifactStateScopeTarget = ArtifactStateScopeTarget.All,
    ): ArtifactStateExportResult = api.exportArtifactState(artifactId, scope)

    fun syncArtifact(updated: Artifact) {
        replaceArtifact(updated)
    }

    fun updateArtifactStateSummary(
        artifactId: String,
        stateBytes: Long,
        stateKeyCount: Int,
        locked: Boolean,
    ) {
        mutableState.update { state ->
            state.copy(
                artifacts = state.artifacts.map { artifact ->
                    if (artifact.artifactId == artifactId) {
                        artifact.copy(
                            stateBytes = stateBytes,
                            stateKeyCount = stateKeyCount,
                            ownerStateLocked = locked,
                        )
                    } else {
                        artifact
                    }
                },
            )
        }
    }

    suspend fun extendExpiry(artifact: Artifact, days: Int): Artifact = withBusy(artifact.artifactId) {
        val updated = api.updateArtifact(
            id = artifact.artifactId,
            patch = ArtifactUpdateRequest(
                expectedRevision = artifact.revision,
                expiresInDays = normalizeExpiryDays(days),
            ),
        )
        replaceArtifact(updated)
        updated
    }

    suspend fun disableAutoUpdate(artifact: Artifact): Artifact = withBusy(artifact.artifactId) {
        val updated = api.updateArtifact(
            id = artifact.artifactId,
            patch = ArtifactUpdateRequest(
                expectedRevision = artifact.revision,
                autoUpdateEnabled = false,
            ),
        )
        replaceArtifact(updated)
        updated
    }

    suspend fun loadVersions(artifactId: String): List<ArtifactVersion> =
        api.listVersions(artifactId)

    suspend fun restoreVersion(artifact: Artifact, version: Int): Artifact = withBusy(artifact.artifactId) {
        val updated = api.restoreVersion(
            id = artifact.artifactId,
            version = version,
            expectedRevision = artifact.revision,
        )
        replaceArtifact(updated)
        updated
    }

    suspend fun revoke(artifact: Artifact): Artifact = withBusy(artifact.artifactId) {
        val updated = api.revokeArtifact(artifact.artifactId, artifact.revision)
        replaceArtifact(updated)
        mutableState.update { it.copy(republishedLinks = it.republishedLinks - artifact.artifactId) }
        updated
    }

    suspend fun republish(artifact: Artifact, expiresInDays: Int = 7): Artifact = withBusy(artifact.artifactId) {
        val updated = api.republishArtifact(
            id = artifact.artifactId,
            expectedRevision = artifact.revision,
            expiresInDays = normalizeExpiryDays(expiresInDays),
        )
        replaceArtifact(updated)
        val newUrl = updated.url?.takeIf(String::isNotBlank)
        if (newUrl != null) {
            mutableState.update { it.copy(republishedLinks = it.republishedLinks + (updated.artifactId to newUrl)) }
        }
        updated
    }

    suspend fun loadDraftDetail(draftId: String): ArtifactDraftDetailResponse =
        api.getDraft(draftId)

    suspend fun createUploadDraft(
        bytes: ByteArray,
        contentType: String,
        title: String,
        summary: String?,
        networkLevel: ArtifactNetworkLevel,
        allowDownloads: Boolean,
        expiresInDays: Int?,
        targetArtifactId: String? = null,
        draftId: String? = null,
    ): ArtifactDraftDetailResponse {
        val isUpdate = !targetArtifactId.isNullOrBlank()
        val effectiveSummary = if (isUpdate) summary?.trim() else summary?.trim()?.takeIf(String::isNotEmpty)
        val created = saveDraftReusingExisting(draftId) { reuseId ->
            api.createDraftUpload(
                bytes = bytes,
                contentType = contentType,
                title = title,
                summary = effectiveSummary,
                networkLevel = networkLevel,
                allowDownloads = allowDownloads,
                expiresInDays = expiresInDays,
                targetArtifactId = targetArtifactId?.takeIf(String::isNotBlank),
                draftId = reuseId,
            )
        }
        upsertPendingDraft(created.draft)
        return created
    }

    suspend fun createJsonDraft(
        html: String,
        title: String,
        summary: String?,
        networkLevel: ArtifactNetworkLevel,
        allowDownloads: Boolean,
        suggestedExpiryDays: Int?,
        targetArtifactId: String? = null,
        draftId: String? = null,
    ): ArtifactDraftDetailResponse {
        val isUpdate = !targetArtifactId.isNullOrBlank()
        val effectiveSummary = if (isUpdate) summary?.trim() else summary?.trim()?.takeIf(String::isNotEmpty)
        val created = saveDraftReusingExisting(draftId) { reuseId ->
            api.createDraftJson(
                ArtifactDraftJsonRequest(
                    draftId = reuseId,
                    title = title,
                    summary = effectiveSummary,
                    networkLevel = networkLevel,
                    allowDownloads = allowDownloads,
                    targetArtifactId = targetArtifactId?.takeIf(String::isNotBlank),
                    suggestedExpiryDays = suggestedExpiryDays,
                    html = html,
                ),
            )
        }
        upsertPendingDraft(created.draft)
        return created
    }

    /**
     * Best-effort cleanup of an uncommitted `owner_upload` draft when the user cancels or closes the
     * upload flow without publishing. Always propagates [CancellationException].
     */
    suspend fun discardOwnerDraft(draftId: String, expectedRevision: Long) {
        if (draftId.isBlank()) return
        try {
            api.declineDraft(draftId, expectedRevision)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Silent best-effort cleanup when closing an uncommitted upload draft.
        } finally {
            removePendingDraft(draftId)
        }
    }

    suspend fun publishDraft(
        draft: ArtifactDraft,
        expiryChoice: Int?,
        autoUpdate: Boolean,
    ): DraftPublishOutcome {
        return try {
            val published = api.publishDraft(
                draftId = draft.draftId,
                request = ArtifactDraftPublishRequest(
                    expectedRevision = draft.revision,
                    contentSha256 = draft.contentSha256,
                    confirmed = true,
                    expiresInDays = expiryChoice,
                    autoUpdate = draft.allowAutoUpdateOptIn && autoUpdate,
                ),
            )
            replaceArtifact(published)
            removePendingDraft(draft.draftId)
            DraftPublishOutcome.Published(published)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ArtifactsApiException) {
            if (error.isDraftChanged) {
                val refreshed = try {
                    api.getDraft(draft.draftId)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: ArtifactsApiException) {
                    null
                }
                if (refreshed != null) {
                    mutableState.update { state ->
                        state.copy(
                            pendingDrafts = state.pendingDrafts.map {
                                if (it.draftId == refreshed.draft.draftId) refreshed.draft else it
                            },
                        )
                    }
                }
                DraftPublishOutcome.DraftChanged(refreshed)
            } else {
                DraftPublishOutcome.Failed(error)
            }
        } catch (error: Exception) {
            DraftPublishOutcome.Failed(error)
        }
    }

    suspend fun declineDraft(draft: ArtifactDraft) {
        api.declineDraft(draft.draftId, draft.revision)
        removePendingDraft(draft.draftId)
    }

    private suspend fun saveDraftReusingExisting(
        existingDraftId: String?,
        save: suspend (reuseDraftId: String?) -> ArtifactDraftDetailResponse,
    ): ArtifactDraftDetailResponse {
        val reuseId = existingDraftId?.takeIf(String::isNotBlank) ?: return save(null)
        return try {
            save(reuseId)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ArtifactsApiException) {
            if (error.isDraftChanged || error.isNotFound) {
                removePendingDraft(reuseId)
                save(null)
            } else {
                throw error
            }
        }
    }

    private fun upsertPendingDraft(draft: ArtifactDraft) {
        mutableState.update { state ->
            val without = state.pendingDrafts.filterNot { it.draftId == draft.draftId }
            state.copy(pendingDrafts = listOf(draft) + without)
        }
    }

    private fun replaceArtifact(updated: Artifact) {
        mutableState.update { state ->
            val exists = state.artifacts.any { it.artifactId == updated.artifactId }
            val next = if (exists) {
                state.artifacts.map { if (it.artifactId == updated.artifactId) updated else it }
            } else {
                listOf(updated) + state.artifacts
            }
            state.copy(artifacts = next)
        }
    }

    private fun removePendingDraft(draftId: String) {
        mutableState.update { state ->
            state.copy(pendingDrafts = state.pendingDrafts.filterNot { it.draftId == draftId })
        }
    }

    private suspend inline fun <T> withBusy(artifactId: String, block: suspend () -> T): T {
        mutableState.update { it.copy(busyArtifactId = artifactId) }
        return try {
            block()
        } finally {
            mutableState.update { if (it.busyArtifactId == artifactId) it.copy(busyArtifactId = null) else it }
        }
    }
}
