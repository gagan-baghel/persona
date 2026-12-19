package persona.core.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable
import persona.core.contracts.Hello
import persona.core.contracts.NavigationEvent
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationFetchResult
import persona.core.contracts.api.NavigationPreferencesApi
import persona.core.contracts.api.NavigationRecord
import persona.core.contracts.api.NavigationSaveResult
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.SidebarNavigationState
import persona.core.contracts.api.SidebarNavigationStore
import persona.core.contracts.api.SidebarPrefs
import persona.core.contracts.api.canEditSidebarVisibility
import persona.core.contracts.api.canOmitSidebarPage
import persona.core.contracts.api.canonicalSidebarPageKey
import java.util.concurrent.atomic.AtomicLong

@Serializable
private data class CachedSidebarNavigation(
    val prefs: SidebarPrefs = SidebarPrefs.Empty,
    val sidebarOmitted: List<String> = emptyList(),
    val pendingUpload: Boolean = false,
)

/**
 * Hub-backed and locally cached sidebar navigation preferences (`GET`/`PUT /api/v1/navigation` + live `navigation`
 * WebSocket events). Restores cached preferences immediately for offline/cold-start rendering, degrades gracefully on
 * older hubs (404/405 -> local-only) and read-only devices (403 -> clear read-only notice; reverts to hub state when
 * an authoritative hub record exists, or preserves local cached prefs when the hub has no record yet).
 */
class SidebarNavigationRepository(
    private val api: NavigationPreferencesApi?,
    private val connection: HubConnection?,
    scope: CoroutineScope,
    private val snapshots: ListSnapshotStore? = null,
    initialPrefs: SidebarPrefs = SidebarPrefs.Empty,
) : SidebarNavigationStore {
    private val mutableState = MutableStateFlow(
        SidebarNavigationState(
            prefs = initialPrefs,
            syncStatus = if (api == null) NavigationSyncStatus.LocalOnly else NavigationSyncStatus.Unknown,
        ),
    )
    override val state: StateFlow<SidebarNavigationState> = mutableState.asStateFlow()

    private val lock = Mutex()
    private val editSeq = AtomicLong(0L)
    private var authoritativeRemote: SidebarPrefs? = null
    private var pendingUpload: Boolean = false

    private val restored = scope.async {
        val cached = snapshots.restore<CachedSidebarNavigation>(SNAPSHOT_KEY) ?: return@async
        pendingUpload = cached.pendingUpload
        mutableState.update {
            it.copy(prefs = if (editSeq.get() == 0L) cached.prefs else it.prefs, sidebarOmitted = cached.sidebarOmitted)
        }
    }

    init {
        if (api != null) {
            scope.launch { quietly { refresh() } }
        }
        connection?.let { conn ->
            scope.launch {
                conn.currentHello.collect { session ->
                    val available = api != null && session?.hello?.canEditSidebarVisibility() == true
                    mutableState.update { it.copy(sidebarVisibilityAvailable = available) }
                }
            }
            scope.launch {
                conn.events.collect { event ->
                    when (event) {
                        is Hello -> if (event.resumed != true && api != null) quietly { refresh() }
                        is NavigationEvent -> quietly { adoptPush(event.record) }
                        else -> Unit
                    }
                }
            }
        }
    }

    override suspend fun refresh() = lock.withLock {
        restored.await()
        val remoteApi = api ?: run {
            mutableState.update { it.copy(syncStatus = NavigationSyncStatus.LocalOnly, errorMessage = null) }
            return@withLock
        }
        val seqAtStart = editSeq.get()
        val fetched = try {
            remoteApi.readNavigation()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            return@withLock
        }
        when (fetched) {
            NavigationFetchResult.Unsupported -> {
                authoritativeRemote = null
                pendingUpload = false
                saveCache(mutableState.value.prefs, pending = false)
                mutableState.update { it.copy(syncStatus = NavigationSyncStatus.LocalOnly, errorMessage = null) }
            }
            is NavigationFetchResult.Loaded -> {
                fetched.sidebarOmitted?.let { omitted -> mutableState.update { it.copy(sidebarOmitted = omitted) } }
                if (editSeq.get() != seqAtStart) return@withLock
                val remotePages = fetched.pages
                authoritativeRemote = remotePages
                // A 403 ReadOnly is this device's hub-granted role for the whole session: a later successful GET
                // (including the init refresh racing an explicit refresh, or a retry after the 403) must not downgrade
                // the status to Synced while the device still cannot write. Live pushes already keep ReadOnly sticky
                // (adoptPush); the fetch path must do the same. The hub's pages still update the shown prefs.
                val fetchStatus = if (mutableState.value.syncStatus == NavigationSyncStatus.ReadOnly) {
                    NavigationSyncStatus.ReadOnly
                } else {
                    NavigationSyncStatus.Synced
                }
                if (pendingUpload) {
                    pushLocked(remoteApi, mutableState.value.prefs, seqAtStart)
                } else if (remotePages != null) {
                    if (editSeq.get() != seqAtStart) return@withLock
                    pendingUpload = false
                    saveCache(remotePages, pending = false)
                    if (editSeq.get() != seqAtStart) return@withLock
                    mutableState.update {
                        it.copy(prefs = remotePages, syncStatus = fetchStatus, errorMessage = null)
                    }
                } else if (mutableState.value.prefs.isChosen) {
                    // Hand over local preferences once when the hub has no stored record yet (matching Web).
                    // authoritativeRemote stays null so a 403 ReadOnly keeps the device's cached prefs intact.
                    pushLocked(remoteApi, mutableState.value.prefs, seqAtStart)
                } else {
                    if (fetched.sidebarOmitted != null) saveCache(mutableState.value.prefs, pending = false)
                    mutableState.update {
                        it.copy(syncStatus = fetchStatus, errorMessage = null)
                    }
                }
            }
        }
    }

    override suspend fun update(prefs: SidebarPrefs): Boolean {
        val seq = editSeq.incrementAndGet()
        mutableState.update { it.copy(prefs = prefs, saving = true, errorMessage = null) }
        return lock.withLock {
            restored.await()
            val remoteApi = api
            if (remoteApi == null) {
                authoritativeRemote = null
                pendingUpload = false
                saveCache(prefs, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) prefs else it.prefs,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                return@withLock true
            }
            // If a newer edit is already queued behind us, persist locally and let the latest edit send.
            if (editSeq.get() != seq) {
                saveCache(mutableState.value.prefs, pending = true)
                return@withLock true
            }
            pushLocked(remoteApi, prefs, seq)
        }
    }

    override suspend fun setOmitted(page: String, omitted: Boolean): Boolean = lock.withLock {
        restored.await()
        val key = canonicalSidebarPageKey(page)
        if (api == null || !canOmitSidebarPage(key) || !state.value.canEditVisibility ||
            connection?.currentHello?.value?.hello?.canEditSidebarVisibility() != true) return@withLock false
        val result = try {
            api.patchSidebarVisibility(key, omitted)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            return@withLock false
        }
        when (result) {
            is NavigationSaveResult.Saved -> {
                val keys = result.sidebarOmitted ?: return@withLock false
                acceptOmissions(keys)
                (key in keys) == omitted
            }
            NavigationSaveResult.ReadOnly -> {
                mutableState.update { it.copy(syncStatus = NavigationSyncStatus.ReadOnly) }
                false
            }
            NavigationSaveResult.Unsupported -> {
                mutableState.update { it.copy(sidebarVisibilityAvailable = false) }
                false
            }
        }
    }

    private suspend fun acceptOmissions(keys: List<String>) {
        val current = state.value
        saveCache(current.prefs, pending = pendingUpload || current.saving, sidebarOmitted = keys)
        mutableState.update { it.copy(sidebarOmitted = keys) }
    }

    override fun clearError() {
        mutableState.update { it.copy(errorMessage = null) }
    }

    private suspend fun adoptPush(record: NavigationRecord) = lock.withLock {
        restored.await()
        val remotePrefs = record.pages
        val omitted = record.sidebarOmitted ?: mutableState.value.sidebarOmitted
        if (remotePrefs == null || pendingUpload || mutableState.value.saving) {
            record.sidebarOmitted?.let { acceptOmissions(it) }
            return@withLock
        }
        authoritativeRemote = remotePrefs
        saveCache(remotePrefs, pending = false, sidebarOmitted = omitted)
        mutableState.update {
            it.copy(
                prefs = remotePrefs,
                sidebarOmitted = omitted,
                syncStatus = if (it.syncStatus == NavigationSyncStatus.ReadOnly) {
                    NavigationSyncStatus.ReadOnly
                } else {
                    NavigationSyncStatus.Synced
                },
                errorMessage = null,
            )
        }
    }

    private suspend fun pushLocked(
        remoteApi: NavigationPreferencesApi,
        prefs: SidebarPrefs,
        seq: Long,
    ): Boolean {
        saveCache(prefs, pending = true)
        val result = try {
            remoteApi.putSidebarPages(prefs)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            pendingUpload = true
            saveCache(prefs, pending = true)
            mutableState.update {
                it.copy(
                    prefs = if (editSeq.get() == seq) prefs else it.prefs,
                    syncStatus = NavigationSyncStatus.Error,
                    saving = editSeq.get() != seq,
                    errorMessage = failure.message,
                )
            }
            return false
        }
        return when (result) {
            is NavigationSaveResult.Saved -> {
                val settled = result.pages ?: prefs
                val omitted = result.sidebarOmitted ?: mutableState.value.sidebarOmitted
                authoritativeRemote = settled
                pendingUpload = false
                saveCache(settled, pending = false, sidebarOmitted = omitted)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) settled else it.prefs,
                        sidebarOmitted = omitted,
                        syncStatus = NavigationSyncStatus.Synced,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                true
            }
            NavigationSaveResult.Unsupported -> {
                authoritativeRemote = null
                pendingUpload = false
                saveCache(prefs, pending = false)
                mutableState.update {
                    it.copy(
                        prefs = if (editSeq.get() == seq) prefs else it.prefs,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                true
            }
            NavigationSaveResult.ReadOnly -> {
                pendingUpload = false
                val authoritative = authoritativeRemote
                if (authoritative != null) {
                    saveCache(authoritative, pending = false)
                    mutableState.update {
                        it.copy(
                            prefs = authoritative,
                            syncStatus = NavigationSyncStatus.ReadOnly,
                            saving = false,
                            errorMessage = null,
                        )
                    }
                } else {
                    saveCache(prefs, pending = false)
                    mutableState.update {
                        it.copy(
                            prefs = if (editSeq.get() == seq) prefs else it.prefs,
                            syncStatus = NavigationSyncStatus.ReadOnly,
                            saving = editSeq.get() != seq,
                            errorMessage = null,
                        )
                    }
                }
                false
            }
        }
    }

    private suspend fun saveCache(
        prefs: SidebarPrefs,
        pending: Boolean,
        sidebarOmitted: List<String> = mutableState.value.sidebarOmitted,
    ) {
        snapshots.save(SNAPSHOT_KEY, CachedSidebarNavigation(prefs, sidebarOmitted, pending))
    }

    private companion object {
        const val SNAPSHOT_KEY = "sidebar-navigation"
    }
}
