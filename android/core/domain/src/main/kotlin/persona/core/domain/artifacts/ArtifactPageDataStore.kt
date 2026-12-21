package persona.core.domain.artifacts

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateItem
import persona.core.contracts.ArtifactStateLimits
import persona.core.contracts.ArtifactStateScope
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactStateUsage
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.api.ArtifactsApi

private const val PAGE_DATA_PAGE_LIMIT = 50

/** Headless UI state for the per-page cloud data management screen (`PublishedPageDataSheet`). */
data class ArtifactPageDataState(
    val artifact: Artifact,
    val scope: ArtifactStateScope = ArtifactStateScope.Mine,
    val prefixInput: String = "",
    val appliedPrefix: String = "",
    val prefixValid: Boolean = true,
    val items: List<ArtifactStateItem> = emptyList(),
    val nextCursor: String? = null,
    val usage: ArtifactStateUsage = ArtifactStateUsage(),
    val ownerBytes: Long = 0L,
    val limits: ArtifactStateLimits = ArtifactStateLimits(),
    val locked: Boolean = artifact.ownerStateLocked,
    val loading: Boolean = true,
    val loadingMore: Boolean = false,
    val error: String? = null,
    val loadError: Throwable? = null,
    val selectedItemKey: String? = null,
    val selectedItemDetail: ArtifactStateItem? = null,
    val detailLoading: Boolean = false,
    val detailError: String? = null,
    val detailLoadError: Throwable? = null,
    val deletingKey: String? = null,
    val lockBusy: Boolean = false,
    val clearBusy: Boolean = false,
    val exportBusy: Boolean = false,
) {
    val pageBytes: Long get() = usage.totalBytes
    val pageKeys: Int get() = usage.totalKeys
    val currentScopeKeys: Int get() = usage.keysFor(scope)
    val guestShown: Boolean
        get() = artifact.guestAppendEnabled || usage.guestAppendKeys > 0 || scope == ArtifactStateScope.GuestAppend

    val visibleScopes: List<ArtifactStateScope>
        get() = if (guestShown) {
            listOf(ArtifactStateScope.Mine, ArtifactStateScope.PublicRead, ArtifactStateScope.GuestAppend)
        } else {
            listOf(ArtifactStateScope.Mine, ArtifactStateScope.PublicRead)
        }

    val clearChoiceShown: Boolean
        get() = currentScopeKeys > 0 && pageKeys > currentScopeKeys
}

/**
 * Headless state holder and mutation coordinator for a single published page's stored cloud data.
 *
 * Works for active, expired, and revoked pages alike; synchronizes usage totals and lock state back
 * to the parent Published Pages list via callbacks.
 */
class ArtifactPageDataStore(
    private val api: ArtifactsApi,
    initialArtifact: Artifact,
    private val onArtifactUpdated: (Artifact) -> Unit = {},
    private val onUsageChanged: (artifactId: String, stateBytes: Long, stateKeyCount: Int, locked: Boolean) -> Unit = { _, _, _, _ -> },
    private val onRevisionConflict: suspend () -> Unit = {},
) {
    private val mutableState = MutableStateFlow(ArtifactPageDataState(artifact = initialArtifact))
    val state: StateFlow<ArtifactPageDataState> = mutableState.asStateFlow()

    private val detailCache = LinkedHashMap<String, ArtifactStateItem>()
    private var loadGen: Long = 0L
    private var detailGen: Long = 0L

    fun syncArtifact(artifact: Artifact) {
        mutableState.update { current ->
            current.copy(
                artifact = artifact,
                locked = artifact.ownerStateLocked,
            )
        }
    }

    suspend fun load(append: Boolean = false) {
        val current = mutableState.value
        val cursor = if (append) current.nextCursor else null
        if (append && cursor.isNullOrEmpty()) return
        val gen = ++loadGen
        mutableState.update {
            it.copy(
                loading = !append,
                loadingMore = append,
                error = null,
                loadError = null,
            )
        }
        try {
            val res = api.listArtifactState(
                id = current.artifact.artifactId,
                scope = current.scope,
                prefix = current.appliedPrefix.takeIf(String::isNotEmpty),
                limit = PAGE_DATA_PAGE_LIMIT,
                cursor = cursor,
                includeValues = current.scope == ArtifactStateScope.GuestAppend,
            )
            if (gen != loadGen) return
            val mergedItems = if (!append) {
                res.items
            } else {
                val seen = current.items.mapTo(HashSet(current.items.size)) { it.key }
                current.items + res.items.filter { it.key !in seen }
            }
            mutableState.update { state ->
                val selectedKey = state.selectedItemKey
                val stillPresent = selectedKey != null && mergedItems.any { it.key == selectedKey }
                state.copy(
                    items = mergedItems,
                    nextCursor = res.nextCursor?.takeIf(String::isNotEmpty),
                    usage = res.usage,
                    ownerBytes = res.ownerBytes,
                    limits = res.limits,
                    locked = res.locked,
                    loading = false,
                    loadingMore = false,
                    error = null,
                    loadError = null,
                    selectedItemKey = if (stillPresent) selectedKey else null,
                    selectedItemDetail = if (stillPresent) state.selectedItemDetail else null,
                )
            }
            onUsageChanged(
                current.artifact.artifactId,
                res.usage.totalBytes,
                res.usage.totalKeys,
                res.locked,
            )
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (gen != loadGen) return
            mutableState.update {
                it.copy(
                    loading = false,
                    loadingMore = false,
                    error = error.message ?: error::class.simpleName,
                    loadError = error,
                )
            }
        }
    }

    suspend fun selectScope(scope: ArtifactStateScope) {
        if (scope == ArtifactStateScope.Unknown || scope == mutableState.value.scope) return
        detailGen++
        mutableState.update {
            it.copy(
                scope = scope,
                items = emptyList(),
                nextCursor = null,
                selectedItemKey = null,
                selectedItemDetail = null,
                detailLoading = false,
                detailError = null,
                detailLoadError = null,
                error = null,
                loadError = null,
            )
        }
        load(append = false)
    }

    fun updatePrefixInput(raw: String): Boolean {
        val trimmed = raw.trim()
        val valid = isValidArtifactStatePrefix(trimmed)
        mutableState.update {
            it.copy(
                prefixInput = raw,
                prefixValid = valid,
            )
        }
        return valid
    }

    suspend fun applyPrefix(raw: String) {
        val trimmed = raw.trim()
        if (!isValidArtifactStatePrefix(trimmed)) {
            mutableState.update { it.copy(prefixInput = raw, prefixValid = false) }
            return
        }
        if (trimmed == mutableState.value.appliedPrefix && !mutableState.value.loading) {
            mutableState.update { it.copy(prefixInput = raw, prefixValid = true) }
            return
        }
        detailGen++
        mutableState.update {
            it.copy(
                prefixInput = raw,
                appliedPrefix = trimmed,
                prefixValid = true,
                selectedItemKey = null,
                selectedItemDetail = null,
                detailLoading = false,
                detailError = null,
                detailLoadError = null,
            )
        }
        load(append = false)
    }

    suspend fun inspectItem(item: ArtifactStateItem, forceRefresh: Boolean = false) {
        val gen = ++detailGen
        val scope = mutableState.value.scope
        val cacheKey = cacheKey(scope, item.key, item.rev)
        if (!forceRefresh && item.value != null) {
            detailCache[cacheKey] = item
            mutableState.update {
                it.copy(
                    selectedItemKey = item.key,
                    selectedItemDetail = item,
                    detailLoading = false,
                    detailError = null,
                    detailLoadError = null,
                )
            }
            return
        }
        if (!forceRefresh) {
            detailCache[cacheKey]?.let { cached ->
                mutableState.update {
                    it.copy(
                        selectedItemKey = item.key,
                        selectedItemDetail = cached,
                        detailLoading = false,
                        detailError = null,
                        detailLoadError = null,
                    )
                }
                return
            }
        }
        mutableState.update {
            it.copy(
                selectedItemKey = item.key,
                selectedItemDetail = item,
                detailLoading = true,
                detailError = null,
                detailLoadError = null,
            )
        }
        try {
            val loaded = api.getArtifactStateItem(
                id = mutableState.value.artifact.artifactId,
                scope = scope,
                key = item.key,
            )
            if (gen != detailGen || mutableState.value.selectedItemKey != item.key) return
            detailCache[cacheKey] = loaded
            detailCache[cacheKey(scope, loaded.key, loaded.rev)] = loaded
            mutableState.update {
                it.copy(
                    selectedItemDetail = loaded,
                    detailLoading = false,
                    detailError = null,
                    detailLoadError = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (gen != detailGen || mutableState.value.selectedItemKey != item.key) return
            mutableState.update {
                it.copy(
                    detailLoading = false,
                    detailError = error.message ?: error::class.simpleName,
                    detailLoadError = error,
                )
            }
        }
    }

    suspend fun retryInspect() {
        val current = mutableState.value
        val key = current.selectedItemKey ?: return
        val item = current.items.firstOrNull { it.key == key }
            ?: current.selectedItemDetail
            ?: return
        inspectItem(item, forceRefresh = true)
    }

    fun dismissInspector() {
        detailGen++
        mutableState.update {
            it.copy(
                selectedItemKey = null,
                selectedItemDetail = null,
                detailLoading = false,
                detailError = null,
                detailLoadError = null,
            )
        }
    }

    suspend fun deleteItem(item: ArtifactStateItem): Boolean {
        if (mutableState.value.deletingKey != null) return false
        val current = mutableState.value
        mutableState.update { it.copy(deletingKey = item.key, error = null) }
        return try {
            val deleted = api.deleteArtifactStateItem(
                id = current.artifact.artifactId,
                scope = current.scope,
                key = item.key,
                ifMatchRevision = item.rev,
            )
            detailCache.remove(cacheKey(current.scope, item.key, item.rev))
            if (mutableState.value.selectedItemKey == item.key) {
                dismissInspector()
            }
            load(append = false)
            deleted
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ArtifactsApiException) {
            if (error.isRevisionConflict) {
                load(append = false)
            }
            throw error
        } finally {
            mutableState.update { if (it.deletingKey == item.key) it.copy(deletingKey = null) else it }
        }
    }

    suspend fun clearData(target: ArtifactStateScopeTarget): Int {
        if (mutableState.value.clearBusy) return 0
        val artifactId = mutableState.value.artifact.artifactId
        mutableState.update { it.copy(clearBusy = true, error = null) }
        return try {
            val deletedCount = api.clearArtifactState(artifactId, target)
            detailCache.clear()
            dismissInspector()
            load(append = false)
            deletedCount
        } catch (cancelled: CancellationException) {
            throw cancelled
        } finally {
            mutableState.update { it.copy(clearBusy = false) }
        }
    }

    suspend fun toggleLock(nextLocked: Boolean): Artifact {
        val current = mutableState.value
        mutableState.update { it.copy(lockBusy = true, error = null) }
        return try {
            val updated = api.updateArtifact(
                id = current.artifact.artifactId,
                patch = ArtifactUpdateRequest(
                    expectedRevision = current.artifact.revision,
                    ownerStateLocked = nextLocked,
                ),
            )
            mutableState.update {
                it.copy(
                    artifact = updated,
                    locked = updated.ownerStateLocked,
                    lockBusy = false,
                )
            }
            onArtifactUpdated(updated)
            onUsageChanged(
                updated.artifactId,
                mutableState.value.usage.totalBytes,
                mutableState.value.usage.totalKeys,
                updated.ownerStateLocked,
            )
            updated
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: ArtifactsApiException) {
            mutableState.update { it.copy(lockBusy = false) }
            if (error.isRevisionConflict) {
                load(append = false)
                onRevisionConflict()
            }
            throw error
        } catch (error: Exception) {
            mutableState.update { it.copy(lockBusy = false) }
            throw error
        }
    }

    suspend fun exportData(
        target: ArtifactStateScopeTarget = ArtifactStateScopeTarget.All,
    ): ArtifactStateExportResult {
        val artifactId = mutableState.value.artifact.artifactId
        mutableState.update { it.copy(exportBusy = true, error = null) }
        return try {
            api.exportArtifactState(artifactId, target)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } finally {
            mutableState.update { it.copy(exportBusy = false) }
        }
    }

    private fun cacheKey(scope: ArtifactStateScope, key: String, rev: Long): String =
        "${scope.wire}:$key:$rev"
}
