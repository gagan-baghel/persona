package persona.feature.assistant.overview

import android.content.Context
import androidx.compose.runtime.staticCompositionLocalOf
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import persona.core.contracts.Hello
import persona.core.contracts.NavigationEvent
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewFetchResult
import persona.core.contracts.api.OverviewNavigationApi
import persona.core.contracts.api.OverviewNavigationState
import persona.core.contracts.api.OverviewNavigationStore
import persona.core.contracts.api.OverviewNavigationWire
import persona.core.contracts.api.OverviewSaveResult
import persona.core.domain.navigation.keepOverviewSections

/** Snapshot of locally cached Overview preferences for one hub scope. */
data class CachedOverviewNavigation(
    val entries: List<OverviewEntry> = emptyList(),
    val sectionsLocalOnly: Boolean = false,
    val pendingUpload: Boolean = false,
)

/** Local persistence backend for [OverviewNavigationRepository], scoped per hub identity. */
interface OverviewNavigationCache {
    fun read(): CachedOverviewNavigation
    fun write(cached: CachedOverviewNavigation)
}

/** SharedPreferences-backed per-hub cache for Overview arrangement, surviving process death. */
class SharedPrefsOverviewNavigationCache(
    context: Context,
    scopeKey: String,
) : OverviewNavigationCache {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val prefix = "${scopeKey.ifBlank { "default" }}:"

    override fun read(): CachedOverviewNavigation = CachedOverviewNavigation(
        entries = OverviewNavigationWire.parseEntries(prefs.getString("${prefix}entries", null)),
        sectionsLocalOnly = prefs.getBoolean("${prefix}sections_local", false),
        pendingUpload = prefs.getBoolean("${prefix}pending", false),
    )

    override fun write(cached: CachedOverviewNavigation) {
        prefs.edit().apply {
            if (cached.entries.isEmpty()) remove("${prefix}entries")
            else putString("${prefix}entries", OverviewNavigationWire.encodeEntries(cached.entries))
            putBoolean("${prefix}sections_local", cached.sectionsLocalOnly)
            putBoolean("${prefix}pending", cached.pendingUpload)
        }.apply()
    }

    companion object {
        const val PREFS_NAME = "assistant-overview-navigation"
    }
}

/**
 * Hub-backed and locally cached Overview arrangement store (`GET`/`PUT /api/v1/navigation` `overview` field
 * + live `navigation` WebSocket events), mirroring `web/src/lib/overview-cards.ts` and `web/src/lib/start-page.ts`:
 * - Restores cached arrangement immediately on cold start.
 * - Hands over a local arrangement once when the hub has no stored `overview` yet.
 * - Degrades cleanly on older hubs (404/405 or pre-overview 400 -> LocalOnly), pre-sections hubs (#9745 400 ->
 *   sends cards only while keeping section order local via [keepOverviewSections]), and read-only devices (403).
 */
class OverviewNavigationRepository(
    private val api: OverviewNavigationApi?,
    private val connection: HubConnection?,
    scope: CoroutineScope,
    private val cache: OverviewNavigationCache? = null,
    initialEntries: List<OverviewEntry> = emptyList(),
) : OverviewNavigationStore {
    private val cachedInit = cache?.read()
    private val startEntries = cachedInit?.entries?.takeIf { it.isNotEmpty() } ?: initialEntries
    private val mutableState = MutableStateFlow(
        OverviewNavigationState(
            entries = startEntries,
            syncStatus = if (api == null) NavigationSyncStatus.LocalOnly else NavigationSyncStatus.Unknown,
            sectionsLocalOnly = cachedInit?.sectionsLocalOnly == true,
        ),
    )
    override val state: StateFlow<OverviewNavigationState> = mutableState.asStateFlow()

    private val lock = Mutex()
    private val editSeq = AtomicLong(0L)
    private var authoritativeRemote: List<OverviewEntry>? = null
    private var pendingUpload: Boolean = cachedInit?.pendingUpload == true
    private var sectionsLocalOnly: Boolean = cachedInit?.sectionsLocalOnly == true

    init {
        if (api != null) {
            scope.launch { quietly { refresh() } }
        }
        connection?.let { conn ->
            scope.launch {
                conn.events.collect { event ->
                    when (event) {
                        is Hello -> if (event.resumed != true && api != null) quietly { refresh() }
                        is NavigationEvent -> OverviewNavigationWire.decodeArrayOrNull(event.overview)?.let { remote ->
                            quietly { adoptPush(remote) }
                        }
                        else -> Unit
                    }
                }
            }
        }
    }

    override suspend fun refresh() = lock.withLock {
        val remoteApi = api ?: run {
            mutableState.update { it.copy(syncStatus = NavigationSyncStatus.LocalOnly, errorMessage = null) }
            return@withLock
        }
        val seqAtStart = editSeq.get()
        val fetched = try {
            remoteApi.readOverviewNavigation()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            return@withLock
        }
        when (fetched) {
            OverviewFetchResult.Unsupported -> {
                authoritativeRemote = null
                pendingUpload = false
                persist(mutableState.value.entries, sectionsLocal = false, pending = false)
                mutableState.update {
                    it.copy(syncStatus = NavigationSyncStatus.LocalOnly, sectionsLocalOnly = false, errorMessage = null)
                }
            }
            is OverviewFetchResult.Loaded -> {
                if (editSeq.get() != seqAtStart) return@withLock
                val remote = fetched.entries
                authoritativeRemote = remote
                if (pendingUpload) {
                    pushLocked(remoteApi, mutableState.value.entries, seqAtStart)
                } else if (remote != null) {
                    val hubSupportsSections = remote.any { it is OverviewEntry.Section }
                    if (hubSupportsSections) sectionsLocalOnly = false
                    val merged = if (sectionsLocalOnly) keepOverviewSections(mutableState.value.entries, remote) else remote
                    pendingUpload = false
                    persist(merged, sectionsLocal = sectionsLocalOnly, pending = false)
                    mutableState.update {
                        it.copy(
                            entries = merged,
                            syncStatus = NavigationSyncStatus.Synced,
                            sectionsLocalOnly = sectionsLocalOnly,
                            errorMessage = null,
                            revision = if (it.entries != merged) it.revision + 1 else it.revision,
                        )
                    }
                    // If an older manager previously rejected sections, retry once on hello in case it upgraded.
                    if (sectionsLocalOnly && merged.any { it is OverviewEntry.Section }) {
                        pushLocked(remoteApi, merged, seqAtStart)
                    }
                } else if (mutableState.value.entries.isNotEmpty()) {
                    pushLocked(remoteApi, mutableState.value.entries, seqAtStart)
                } else {
                    mutableState.update { it.copy(syncStatus = NavigationSyncStatus.Synced, errorMessage = null) }
                }
            }
        }
    }

    override suspend fun update(entries: List<OverviewEntry>): Boolean {
        val clean = OverviewNavigationWire.sanitize(entries)
        val seq = editSeq.incrementAndGet()
        mutableState.update {
            it.copy(entries = clean, saving = true, errorMessage = null, revision = it.revision + 1)
        }
        return lock.withLock {
            val remoteApi = api
            if (remoteApi == null) {
                authoritativeRemote = null
                pendingUpload = false
                persist(clean, sectionsLocal = false, pending = false)
                mutableState.update {
                    it.copy(
                        entries = if (editSeq.get() == seq) clean else it.entries,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        sectionsLocalOnly = false,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                return@withLock true
            }
            if (editSeq.get() != seq) {
                persist(mutableState.value.entries, sectionsLocal = sectionsLocalOnly, pending = true)
                return@withLock true
            }
            pushLocked(remoteApi, clean, seq)
        }
    }

    override fun clearError() {
        mutableState.update { it.copy(errorMessage = null) }
    }

    private suspend fun adoptPush(remote: List<OverviewEntry>) = lock.withLock {
        if (pendingUpload || mutableState.value.saving) return@withLock
        authoritativeRemote = remote
        if (remote.any { it is OverviewEntry.Section }) sectionsLocalOnly = false
        val merged = if (sectionsLocalOnly) keepOverviewSections(mutableState.value.entries, remote) else remote
        persist(merged, sectionsLocal = sectionsLocalOnly, pending = false)
        mutableState.update {
            it.copy(
                entries = merged,
                syncStatus = if (it.syncStatus == NavigationSyncStatus.ReadOnly) {
                    NavigationSyncStatus.ReadOnly
                } else {
                    NavigationSyncStatus.Synced
                },
                sectionsLocalOnly = sectionsLocalOnly,
                errorMessage = null,
                revision = it.revision + 1,
            )
        }
    }

    private suspend fun pushLocked(
        remoteApi: OverviewNavigationApi,
        entries: List<OverviewEntry>,
        seq: Long,
        cardsOnlyRetry: Boolean = false,
    ): Boolean {
        val payload = if (cardsOnlyRetry) entries.filterIsInstance<OverviewEntry.Card>() else entries
        persist(entries, sectionsLocal = sectionsLocalOnly, pending = true)
        val result = try {
            remoteApi.putOverview(payload)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            pendingUpload = true
            persist(entries, sectionsLocal = sectionsLocalOnly, pending = true)
            mutableState.update {
                it.copy(
                    entries = if (editSeq.get() == seq) entries else it.entries,
                    syncStatus = NavigationSyncStatus.Error,
                    saving = editSeq.get() != seq,
                    errorMessage = failure.message,
                )
            }
            return false
        }
        return when (result) {
            is OverviewSaveResult.Saved -> {
                val returned = result.entries
                if (returned == null) {
                    // Hub answered 200 without an overview field: manager from before overview support.
                    authoritativeRemote = null
                    pendingUpload = false
                    sectionsLocalOnly = false
                    persist(entries, sectionsLocal = false, pending = false)
                    mutableState.update {
                        it.copy(
                            entries = if (editSeq.get() == seq) entries else it.entries,
                            syncStatus = NavigationSyncStatus.LocalOnly,
                            sectionsLocalOnly = false,
                            saving = editSeq.get() != seq,
                            errorMessage = null,
                        )
                    }
                    true
                } else {
                    authoritativeRemote = returned
                    pendingUpload = false
                    if (!cardsOnlyRetry && (returned.any { it is OverviewEntry.Section } || entries.isEmpty())) {
                        sectionsLocalOnly = false
                    }
                    val settled = if (sectionsLocalOnly) keepOverviewSections(entries, returned) else returned
                    persist(settled, sectionsLocal = sectionsLocalOnly, pending = false)
                    mutableState.update {
                        it.copy(
                            entries = if (editSeq.get() == seq) settled else it.entries,
                            syncStatus = NavigationSyncStatus.Synced,
                            sectionsLocalOnly = sectionsLocalOnly,
                            saving = editSeq.get() != seq,
                            errorMessage = null,
                        )
                    }
                    true
                }
            }
            OverviewSaveResult.SectionsUnsupported -> {
                sectionsLocalOnly = true
                if (!cardsOnlyRetry && entries.any { it is OverviewEntry.Section }) {
                    pushLocked(remoteApi, entries, seq, cardsOnlyRetry = true)
                } else {
                    pendingUpload = false
                    persist(entries, sectionsLocal = true, pending = false)
                    mutableState.update {
                        it.copy(
                            entries = if (editSeq.get() == seq) entries else it.entries,
                            syncStatus = NavigationSyncStatus.LocalOnly,
                            sectionsLocalOnly = true,
                            saving = editSeq.get() != seq,
                            errorMessage = null,
                        )
                    }
                    true
                }
            }
            OverviewSaveResult.Unsupported -> {
                authoritativeRemote = null
                pendingUpload = false
                sectionsLocalOnly = false
                persist(entries, sectionsLocal = false, pending = false)
                mutableState.update {
                    it.copy(
                        entries = if (editSeq.get() == seq) entries else it.entries,
                        syncStatus = NavigationSyncStatus.LocalOnly,
                        sectionsLocalOnly = false,
                        saving = editSeq.get() != seq,
                        errorMessage = null,
                    )
                }
                true
            }
            OverviewSaveResult.ReadOnly -> {
                pendingUpload = false
                val authoritative = authoritativeRemote
                val shown = authoritative ?: entries
                persist(shown, sectionsLocal = sectionsLocalOnly, pending = false)
                mutableState.update {
                    it.copy(
                        entries = if (authoritative != null || editSeq.get() == seq) shown else it.entries,
                        syncStatus = NavigationSyncStatus.ReadOnly,
                        saving = false,
                        errorMessage = null,
                        revision = if (authoritative != null && it.entries != authoritative) it.revision + 1 else it.revision,
                    )
                }
                false
            }
        }
    }

    private fun persist(entries: List<OverviewEntry>, sectionsLocal: Boolean, pending: Boolean) {
        cache?.write(CachedOverviewNavigation(entries = entries, sectionsLocalOnly = sectionsLocal, pendingUpload = pending))
    }

    private suspend inline fun quietly(block: suspend () -> Unit) {
        try {
            block()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Keep last known state on background refresh failures.
        }
    }
}

val LocalOverviewNavigationStore = staticCompositionLocalOf<OverviewNavigationStore?> { null }
