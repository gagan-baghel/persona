package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.STARRED_MESSAGES_FEATURE
import persona.core.contracts.api.StarredConversation
import persona.core.contracts.api.StarredMessagesApi
import persona.core.contracts.api.StarredSnapshot
import persona.core.contracts.api.StarredSource
import persona.core.demo.DemoHub
import persona.core.hub.HttpStarredMessages
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.OkHttpHubConnection
import persona.spacepro.photo.PhotoMessage
import java.time.Instant
import java.util.UUID

/** Pure Kotlin helpers and Demo seeding for Wave 13 Native Starred Messages. */
object SpatialStarredMessagesModel {

    /**
     * Resolves a verified [StarredSource] for [row] inside [session], matching `StarredMessagesStore.kt`:
     * rejects optimistic, non-text, attachment-only without text/fullSize, injected/wake/narration,
     * realtime-synthetic, and unverified positional items.
     */
    fun sourceForRow(session: Session, row: TranscriptRow.MessageRow): StarredSource? {
        if (!row.starEligible) return null
        if (row.fullSize == null && row.text.isBlank()) return null
        val itemId = row.itemId?.trim()?.takeIf(String::isNotEmpty) ?: return null
        if (itemId.startsWith("realtime-")) return null
        val conversation = if (session.assistant) StarredConversation.Assistant else StarredConversation.Agent
        val source = StarredSource(
            machineId = session.machineId,
            sessionId = session.sessionId,
            itemId = itemId,
            conversation = conversation,
            sourceFingerprint = row.sourceFingerprint,
        )
        return source.takeIf { it.isVerified }
    }

    /** Builds a bounded [StarredSnapshot] payload for starring [row] from [session]. */
    fun draftForRow(
        session: Session,
        row: TranscriptRow.MessageRow,
        speakerFallback: String,
    ): StarredSnapshot? {
        val source = sourceForRow(session, row) ?: return null
        val role = row.itemRole ?: if (row.isUser) "user" else "assistant"
        if (role !in setOf("user", "assistant")) return null
        val speaker = row.senderName?.takeIf(String::isNotBlank) ?: if (row.isUser) "" else speakerFallback
        return StarredSnapshot(
            machineId = source.machineId,
            sessionId = source.sessionId,
            itemId = source.itemId,
            conversation = source.conversation,
            sourceFingerprint = source.sourceFingerprint,
            role = role,
            title = session.displayTitle,
            speaker = speaker,
            sourceManager = SpatialServerEventProjection.normalizeManager(session.manager),
            writtenAt = row.timestamp,
            text = row.text,
        )
    }

    /** Formats a hydrated `/full` item body for starring, stripping user-message photo/context markup. */
    fun formatFullItemText(item: Item, isUser: Boolean): String {
        val raw = item.text.orEmpty()
        val display = if (isUser && item.kind == "text") PhotoMessage.shown(raw).text else raw
        return display.trim()
    }

    /** Preserves localized server 4xx messages across all locales before falling back to generic hub codes. */
    internal fun formatStarredError(err: Throwable, languageTag: String): String {
        if (err is HubFailure && err.status in setOf(400, 403, 404, 409, 410) && err.kind == HubError.Server) {
            val serverMessage = err.detail?.trim()?.takeIf { it.isNotEmpty() && !it.startsWith("HTTP ") }
                ?: err.message.trim().takeIf { it.isNotEmpty() && !it.startsWith("HTTP ") }
            if (serverMessage != null) return serverMessage
        }
        return SpatialErrorFormatting.formatUserFacingError(err, languageTag)
    }

    /** Seeds one real starred message from Demo assistant items so Demo users can immediately test recall and unstarring. */
    fun seedDemoState(
        session: Session?,
        items: List<Item>,
        speakerFallback: String = "Persona",
    ): SpatialStarredMessagesState {
        if (session == null) {
            return SpatialStarredMessagesState(supported = true, canWrite = true)
        }
        val rows = projectTranscriptRows(items, emptyList())
            .filterIsInstance<TranscriptRow.MessageRow>()
        val candidate = rows.firstOrNull { !it.isUser && it.starEligible && it.text.isNotBlank() }
            ?: rows.firstOrNull { it.starEligible && it.text.isNotBlank() }
        val draft = candidate?.let { draftForRow(session, it, speakerFallback) }
            ?: return SpatialStarredMessagesState(supported = true, canWrite = true)
        val starId = "demo-star-1"
        val snapshot = draft.bounded().copy(id = starId, starredAt = Instant.now().toString())
        return SpatialStarredMessagesState(
            activeManager = SpatialServerEventProjection.normalizeManager(session.manager),
            supported = true,
            canWrite = true,
            count = 1,
            refs = mapOf(snapshot.source to starId),
            snapshots = listOf(snapshot),
        )
    }
}

/**
 * Coordinates manager-scoped Hub Starred Messages (`/api/v1/assistant/starred`) index, snapshots,
 * per-source star/unstar mutations, original-message verification + merge before jump,
 * `STARRED_MESSAGES_FEATURE` gating, `404` graceful degradation, and live `StarredMessagesEvent` sync.
 */
internal class SpatialStarredMessagesCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeDemoHubLocked: () -> DemoHub?,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val onNavigateToVerifiedMessage: (StarredSnapshot, Long) -> Unit,
    private val onItemsMergedLocked: (SessionKey, List<Item>) -> Unit = { _, _ -> },
) {
    internal var apiOverride: StarredMessagesApi? = null
    internal var apiFactoryOverride: ((manager: String?) -> StarredMessagesApi?)? = null

    private var indexJob: Job? = null
    private var indexSeq: Long = 0L
    private var listJob: Job? = null
    private var listSeq: Long = 0L
    private var openJob: Job? = null
    private var openSeq: Long = 0L
    private var mutationEpoch: Long = 0L
    private var listLoadedForManager: Boolean = false
    private var pendingIndexRefresh: Boolean = false
    private var pendingListRefresh: Boolean = false
    private var lastFailedMutation: (() -> Unit)? = null

    /** Cancels in-flight reads/opens and advances mutation epoch on hub teardown; caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        indexJob?.cancel()
        indexJob = null
        indexSeq += 1L
        listJob?.cancel()
        listJob = null
        listSeq += 1L
        openJob?.cancel()
        openJob = null
        openSeq += 1L
        mutationEpoch += 1L
        listLoadedForManager = false
        pendingIndexRefresh = false
        pendingListRefresh = false
        lastFailedMutation = null
    }

    private fun currentManagerLocked(ui: SpatialUiState): String? =
        SpatialServerEventProjection.normalizeManager(ui.activeAssistantSession?.manager)

    private fun isDemoModeLocked(): Boolean =
        activeDemoHubLocked() != null &&
            activeLiveConnectionLocked() == null &&
            apiOverride == null &&
            apiFactoryOverride == null

    private fun isFeatureOfferedLocked(ui: SpatialUiState): Boolean =
        isDemoModeLocked() ||
            apiOverride != null ||
            apiFactoryOverride != null ||
            STARRED_MESSAGES_FEATURE in ui.hubFeatures

    private fun activeApiLocked(manager: String?): StarredMessagesApi? {
        apiFactoryOverride?.let { return it(manager) }
        apiOverride?.let { return it }
        val conn = activeLiveConnectionLocked() ?: return null
        return HttpStarredMessages(conn, manager = manager)
    }

    /** Called when `hubFeatures` updates on a live connection; invalidates in-flight loads when withdrawn. */
    fun onHubFeaturesChanged() {
        val shouldRefresh = synchronized(hubStorageLock) {
            if (isDemoModeLocked()) return
            val ui = state.value
            val offered = isFeatureOfferedLocked(ui)
            if (!offered) {
                clearLocked()
                state.update {
                    it.copy(
                        starredMessages = SpatialStarredMessagesState(
                            activeManager = currentManagerLocked(it),
                            supported = false,
                        ),
                    )
                }
                false
            } else {
                !ui.starredMessages.supported && !ui.starredMessages.loadingIndex
            }
        }
        if (shouldRefresh) refreshStarredIndex()
    }

    /** Called when the active assistant session or its authoritative manager changes. */
    fun onActiveAssistantChanged() {
        val shouldRefresh = synchronized(hubStorageLock) {
            val nextManager = currentManagerLocked(state.value)
            if (nextManager == state.value.starredMessages.activeManager) {
                false
            } else {
                clearLocked()
                val offered = isFeatureOfferedLocked(state.value)
                state.update { current ->
                    current.copy(
                        starredMessages = SpatialStarredMessagesState(
                            activeManager = nextManager,
                            supported = offered && isDemoModeLocked(),
                            canWrite = isDemoModeLocked(),
                        ),
                    )
                }
                offered && !isDemoModeLocked()
            }
        }
        if (shouldRefresh) refreshStarredIndex()
    }

    /** Handles live `assistant_starred` server events for the active assistant manager. */
    fun onStarredMessagesEvent(eventManager: String?, expectedHubGen: Long) {
        var refreshIndex = false
        var refreshList = false
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(expectedHubGen)) return
            val ui = state.value
            if (!isFeatureOfferedLocked(ui) || isDemoModeLocked()) return
            val activeManager = currentManagerLocked(ui)
            if (!SpatialServerEventProjection.matchesActiveManager(eventManager, activeManager)) return
            val needsListSync = ui.starredMessages.snapshots.isNotEmpty() ||
                ui.starredMessages.loadingList ||
                listLoadedForManager ||
                ui.quickSwitcherOpen
            if (ui.starredMessages.pendingSources.isNotEmpty()) {
                pendingIndexRefresh = true
                if (needsListSync) pendingListRefresh = true
            } else {
                refreshIndex = true
                refreshList = needsListSync
            }
        }
        if (refreshIndex) refreshStarredIndex()
        if (refreshList) refreshStarredList()
    }

    /** Refreshes index and, if snapshots were loaded or Quick Switcher is open, reloads snapshots on reconnect. */
    fun refreshStarredOnReconnect() {
        val shouldRefreshList = synchronized(hubStorageLock) {
            val ui = state.value
            !isDemoModeLocked() && isFeatureOfferedLocked(ui) &&
                (listLoadedForManager || ui.starredMessages.snapshots.isNotEmpty() || ui.quickSwitcherOpen)
        }
        refreshStarredIndex()
        if (shouldRefreshList) refreshStarredList()
    }

    /** Retries the last failed star/unstar mutation if one is recorded, otherwise refreshes the list. */
    fun retryFailedMutationOrRefresh(expectedHubGen: Long? = null) {
        val retryOp = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            lastFailedMutation
        }
        if (retryOp != null) {
            retryOp()
        } else {
            refreshStarredList(clearMutationError = true, expectedHubGen = expectedHubGen)
        }
    }

    fun refreshStarredIndex(expectedHubGen: Long? = null) {
        val hubGen: Long
        val manager: String?
        val api: StarredMessagesApi?
        val activeScope: CoroutineScope
        val seq: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isDemoModeLocked()) return
            val ui = state.value
            hubGen = currentGenLocked()
            manager = currentManagerLocked(ui)
            if (!isFeatureOfferedLocked(ui)) {
                clearLocked()
                state.update { it.copy(starredMessages = SpatialStarredMessagesState(activeManager = manager, supported = false)) }
                return
            }
            val managerSwitched = manager != ui.starredMessages.activeManager
            if (!managerSwitched && ui.starredMessages.pendingSources.isNotEmpty()) {
                pendingIndexRefresh = true
                return
            }
            api = activeApiLocked(manager) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            if (managerSwitched) {
                clearLocked()
            } else {
                indexJob?.cancel()
                indexJob = null
                indexSeq += 1L
            }
            seq = indexSeq
            state.update { current ->
                val base = if (managerSwitched) {
                    SpatialStarredMessagesState(activeManager = manager, supported = true)
                } else {
                    current.starredMessages
                }
                current.copy(
                    starredMessages = base.copy(
                        activeManager = manager,
                        loadingIndex = true,
                        error = null,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.index() }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            synchronized(hubStorageLock) {
                val uiNow = state.value
                if (!isCurrentHubGen(hubGen) ||
                    indexSeq != seq ||
                    currentManagerLocked(uiNow) != manager ||
                    !isFeatureOfferedLocked(uiNow)
                ) {
                    return@launch
                }
                indexJob = null
                state.update { current ->
                    if (result.isSuccess) {
                        val idx = result.getOrThrow()
                        if (idx == null) {
                            current.copy(
                                starredMessages = SpatialStarredMessagesState(
                                    activeManager = manager,
                                    supported = false,
                                ),
                            )
                        } else {
                            val verifiedRefs = buildMap {
                                for (ref in idx.refs) {
                                    if (ref.source.isVerified) put(ref.source, ref.id)
                                }
                            }
                            current.copy(
                                starredMessages = current.starredMessages.copy(
                                    activeManager = manager,
                                    supported = true,
                                    canWrite = idx.canWrite,
                                    count = idx.refs.size,
                                    refs = verifiedRefs,
                                    loadingIndex = false,
                                    error = null,
                                ),
                            )
                        }
                    } else {
                        val is404 = (err as? HubFailure)?.status == 404
                        if (is404) {
                            current.copy(
                                starredMessages = SpatialStarredMessagesState(
                                    activeManager = manager,
                                    supported = false,
                                ),
                            )
                        } else {
                            current.copy(
                                starredMessages = current.starredMessages.copy(
                                    activeManager = manager,
                                    supported = true,
                                    loadingIndex = false,
                                    error = SpatialStarredMessagesModel.formatStarredError(err!!, current.selectedLanguageTag),
                                ),
                            )
                        }
                    }
                }
            }
        }
        synchronized(hubStorageLock) {
            val uiNow = state.value
            if (isCurrentHubGen(hubGen) && indexSeq == seq && currentManagerLocked(uiNow) == manager && isFeatureOfferedLocked(uiNow)) {
                indexJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun refreshStarredList(clearMutationError: Boolean = false, expectedHubGen: Long? = null) {
        val hubGen: Long
        val manager: String?
        val api: StarredMessagesApi?
        val activeScope: CoroutineScope
        val seq: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isDemoModeLocked()) {
                if (clearMutationError && state.value.starredMessages.mutationError != null) {
                    state.update { it.copy(starredMessages = it.starredMessages.copy(mutationError = null)) }
                }
                return
            }
            val ui = state.value
            hubGen = currentGenLocked()
            manager = currentManagerLocked(ui)
            if (!isFeatureOfferedLocked(ui)) return
            val managerSwitched = manager != ui.starredMessages.activeManager
            if (!managerSwitched && ui.starredMessages.pendingSources.isNotEmpty()) {
                pendingListRefresh = true
                return
            }
            api = activeApiLocked(manager) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            if (managerSwitched) {
                clearLocked()
            } else {
                listJob?.cancel()
                listJob = null
                listSeq += 1L
            }
            seq = listSeq
            state.update { current ->
                val base = if (managerSwitched) {
                    SpatialStarredMessagesState(activeManager = manager, supported = true)
                } else {
                    current.starredMessages
                }
                current.copy(
                    starredMessages = base.copy(
                        activeManager = manager,
                        loadingList = true,
                        error = null,
                        mutationError = if (clearMutationError || managerSwitched) null else base.mutationError,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.list() }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            synchronized(hubStorageLock) {
                val uiNow = state.value
                if (!isCurrentHubGen(hubGen) ||
                    listSeq != seq ||
                    currentManagerLocked(uiNow) != manager ||
                    !isFeatureOfferedLocked(uiNow)
                ) {
                    return@launch
                }
                listJob = null
                state.update { current ->
                    if (result.isSuccess) {
                        val page = result.getOrThrow()
                        if (page == null) {
                            listLoadedForManager = false
                            current.copy(
                                starredMessages = SpatialStarredMessagesState(
                                    activeManager = manager,
                                    supported = false,
                                ),
                            )
                        } else {
                            listLoadedForManager = true
                            val valid = page.stars.filter { !it.id.isNullOrBlank() }
                            val verifiedRefs = buildMap {
                                for (star in valid) {
                                    val id = star.id ?: continue
                                    if (star.source.isVerified) put(star.source, id)
                                }
                            }
                            current.copy(
                                starredMessages = current.starredMessages.copy(
                                    activeManager = manager,
                                    supported = true,
                                    canWrite = page.canWrite,
                                    count = valid.size,
                                    refs = verifiedRefs,
                                    snapshots = valid,
                                    loadingList = false,
                                    error = null,
                                ),
                            )
                        }
                    } else {
                        val is404 = (err as? HubFailure)?.status == 404
                        if (is404) {
                            listLoadedForManager = false
                            current.copy(
                                starredMessages = SpatialStarredMessagesState(
                                    activeManager = manager,
                                    supported = false,
                                ),
                            )
                        } else {
                            current.copy(
                                starredMessages = current.starredMessages.copy(
                                    activeManager = manager,
                                    loadingList = false,
                                    error = SpatialStarredMessagesModel.formatStarredError(err!!, current.selectedLanguageTag),
                                ),
                            )
                        }
                    }
                }
            }
        }
        synchronized(hubStorageLock) {
            val uiNow = state.value
            if (isCurrentHubGen(hubGen) && listSeq == seq && currentManagerLocked(uiNow) == manager && isFeatureOfferedLocked(uiNow)) {
                listJob = job
            } else {
                job.cancel()
            }
        }
    }

    fun toggleStar(
        session: Session,
        row: TranscriptRow.MessageRow,
        speakerFallback: String,
        expectedHubGen: Long? = null,
    ) {
        val source = SpatialStarredMessagesModel.sourceForRow(session, row) ?: return
        val existingId = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            state.value.starredMessages.refs[source]
        }
        if (existingId != null) {
            unstarSource(source, existingId, expectedHubGen = expectedHubGen)
        } else {
            val draft = SpatialStarredMessagesModel.draftForRow(session, row, speakerFallback) ?: return
            starDraft(draft, needsFullText = row.fullSize != null, expectedHubGen = expectedHubGen)
        }
    }

    fun unstarSnapshot(snapshot: StarredSnapshot, expectedHubGen: Long? = null) {
        val id = snapshot.id?.takeIf(String::isNotBlank) ?: return
        unstarSource(snapshot.source, id, expectedHubGen = expectedHubGen)
    }

    private fun starDraft(
        draft: StarredSnapshot,
        needsFullText: Boolean,
        expectedHubGen: Long? = null,
    ) {
        val source = draft.source
        if (!source.isVerified) return
        val hubGen: Long
        val manager: String?
        val api: StarredMessagesApi?
        val isDemo: Boolean
        val activeScope: CoroutineScope
        val epoch: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val ui = state.value
            val starred = ui.starredMessages
            if (!starred.supported || !starred.canWrite || source in starred.pendingSources) return
            hubGen = currentGenLocked()
            manager = currentManagerLocked(ui)
            isDemo = isDemoModeLocked()
            if (isDemo) {
                if (source in starred.refs) return
                val id = "demo-star-${UUID.randomUUID()}"
                val saved = draft.bounded().copy(id = id, starredAt = Instant.now().toString())
                state.update { current ->
                    val prev = current.starredMessages
                    val nextRefs = prev.refs + (source to id)
                    current.copy(
                        starredMessages = prev.copy(
                            refs = nextRefs,
                            count = nextRefs.size,
                            snapshots = listOf(saved) + prev.snapshots.filterNot { it.id == id },
                            mutationError = null,
                        ),
                    )
                }
                return
            }
            api = activeApiLocked(manager) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            if (indexJob != null || starred.loadingIndex) pendingIndexRefresh = true
            if (listJob != null || starred.loadingList) pendingListRefresh = true
            indexJob?.cancel()
            indexJob = null
            indexSeq += 1L
            listJob?.cancel()
            listJob = null
            listSeq += 1L
            epoch = mutationEpoch
            state.update { current ->
                current.copy(
                    starredMessages = current.starredMessages.copy(
                        pendingSources = current.starredMessages.pendingSources + source,
                        loadingIndex = false,
                        loadingList = false,
                        mutationError = null,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        activeScope.launch {
            val result = runCatching {
                val resolvedDraft = if (needsFullText) {
                    val full = liveApi.fullItem(source.sessionKey, source.itemId)
                    if (!source.matches(full)) {
                        throw IllegalStateException("starred_original_unavailable")
                    }
                    val fullText = SpatialStarredMessagesModel.formatFullItemText(full, isUser = draft.role == "user")
                    if (fullText.isBlank()) draft else draft.copy(text = fullText)
                } else {
                    draft
                }
                liveApi.add(resolvedDraft.bounded())
            }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            settleMutation(
                hubGen = hubGen,
                manager = manager,
                epoch = epoch,
                source = source,
                onSuccess = { current ->
                    val saved = result.getOrThrow()
                    val savedId = saved.id?.takeIf(String::isNotBlank)
                        ?: return@settleMutation current.copy(
                            starredMessages = current.starredMessages.copy(
                                pendingSources = current.starredMessages.pendingSources - source,
                                mutationError = "hub_err_protocol",
                            ),
                        )
                    val prev = current.starredMessages
                    val existed = saved.source in prev.refs
                    val nextRefs = if (saved.source.isVerified) prev.refs + (saved.source to savedId) else prev.refs
                    val nextCount = if (saved.source.isVerified && !existed) prev.count + 1 else prev.count
                    val nextSnapshots = if (prev.snapshots.isNotEmpty() || listLoadedForManager || prev.count == 0) {
                        listOf(saved) + prev.snapshots.filterNot { it.id == savedId }
                    } else {
                        prev.snapshots
                    }
                    current.copy(
                        starredMessages = prev.copy(
                            refs = nextRefs,
                            count = nextCount,
                            snapshots = nextSnapshots,
                            pendingSources = prev.pendingSources - source,
                            mutationError = null,
                        ),
                    )
                },
                onFailure = { current ->
                    if (result.isSuccess) {
                        lastFailedMutation = null
                    } else {
                        lastFailedMutation = { starDraft(draft, needsFullText, expectedHubGen = hubGen) }
                    }
                    val message = if (err?.message == "starred_original_unavailable") {
                        "starred_original_unavailable"
                    } else {
                        SpatialStarredMessagesModel.formatStarredError(err!!, current.selectedLanguageTag)
                    }
                    current.copy(
                        starredMessages = current.starredMessages.copy(
                            pendingSources = current.starredMessages.pendingSources - source,
                            mutationError = message,
                        ),
                    )
                },
                succeeded = result.isSuccess,
            )
        }
    }

    private fun unstarSource(
        source: StarredSource,
        targetId: String,
        expectedHubGen: Long? = null,
    ) {
        val hubGen: Long
        val manager: String?
        val api: StarredMessagesApi?
        val isDemo: Boolean
        val activeScope: CoroutineScope
        val epoch: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val ui = state.value
            val starred = ui.starredMessages
            if (!starred.supported || !starred.canWrite || source in starred.pendingSources) return
            hubGen = currentGenLocked()
            manager = currentManagerLocked(ui)
            isDemo = isDemoModeLocked()
            if (isDemo) {
                state.update { current ->
                    val prev = current.starredMessages
                    val removedRef = prev.refs[source] == targetId
                    val removedSnap = prev.snapshots.any { it.id == targetId || it.source == source }
                    val nextRefs = prev.refs - source
                    val nextSnapshots = prev.snapshots.filterNot { it.id == targetId || it.source == source }
                    val nextCount = if (removedRef || removedSnap) (prev.count - 1).coerceAtLeast(0) else prev.count
                    current.copy(
                        starredMessages = prev.copy(
                            refs = nextRefs,
                            count = nextCount,
                            snapshots = nextSnapshots,
                            mutationError = null,
                        ),
                    )
                }
                return
            }
            api = activeApiLocked(manager) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            if (indexJob != null || starred.loadingIndex) pendingIndexRefresh = true
            if (listJob != null || starred.loadingList) pendingListRefresh = true
            indexJob?.cancel()
            indexJob = null
            indexSeq += 1L
            listJob?.cancel()
            listJob = null
            listSeq += 1L
            epoch = mutationEpoch
            state.update { current ->
                current.copy(
                    starredMessages = current.starredMessages.copy(
                        pendingSources = current.starredMessages.pendingSources + source,
                        loadingIndex = false,
                        loadingList = false,
                        mutationError = null,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        activeScope.launch {
            val result = runCatching { liveApi.remove(targetId) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            settleMutation(
                hubGen = hubGen,
                manager = manager,
                epoch = epoch,
                source = source,
                onSuccess = { current ->
                    val prev = current.starredMessages
                    val removedRef = prev.refs[source] == targetId
                    val removedSnap = prev.snapshots.any { it.id == targetId }
                    val nextRefs = if (removedRef) prev.refs - source else prev.refs
                    val nextSnapshots = prev.snapshots.filterNot { it.id == targetId }
                    val nextCount = if (removedRef || removedSnap) (prev.count - 1).coerceAtLeast(0) else prev.count
                    current.copy(
                        starredMessages = prev.copy(
                            refs = nextRefs,
                            count = nextCount,
                            snapshots = nextSnapshots,
                            pendingSources = prev.pendingSources - source,
                            mutationError = null,
                        ),
                    )
                },
                onFailure = { current ->
                    lastFailedMutation = { unstarSource(source, targetId, expectedHubGen = hubGen) }
                    current.copy(
                        starredMessages = current.starredMessages.copy(
                            pendingSources = current.starredMessages.pendingSources - source,
                            mutationError = SpatialStarredMessagesModel.formatStarredError(err!!, current.selectedLanguageTag),
                        ),
                    )
                },
                succeeded = result.isSuccess,
            )
        }
    }

    private fun settleMutation(
        hubGen: Long,
        manager: String?,
        epoch: Long,
        source: StarredSource,
        onSuccess: (SpatialUiState) -> SpatialUiState,
        onFailure: (SpatialUiState) -> SpatialUiState,
        succeeded: Boolean,
    ) {
        var triggerIndex = false
        var triggerList = false
        var managerDrifted = false
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(hubGen) || mutationEpoch != epoch) return
            if (currentManagerLocked(state.value) != manager) {
                state.update {
                    it.copy(starredMessages = it.starredMessages.copy(pendingSources = it.starredMessages.pendingSources - source))
                }
                managerDrifted = true
            } else {
                if (succeeded) lastFailedMutation = null
                state.update { current -> if (succeeded) onSuccess(current) else onFailure(current) }
                if (state.value.starredMessages.pendingSources.isEmpty()) {
                    if (pendingIndexRefresh) {
                        pendingIndexRefresh = false
                        triggerIndex = true
                    }
                    if (pendingListRefresh) {
                        pendingListRefresh = false
                        triggerList = true
                    }
                }
            }
        }
        when {
            managerDrifted -> onActiveAssistantChanged()
            else -> {
                if (triggerIndex) refreshStarredIndex(expectedHubGen = hubGen)
                if (triggerList) refreshStarredList(expectedHubGen = hubGen)
            }
        }
    }

    /**
     * Verifies the original transcript item before jumping from Starred recall, merges the verified
     * item into `itemsBySession` so stars outside the recent tail window can be scrolled to immediately,
     * and cancels stale concurrent jump requests cleanly.
     */
    fun openStarredSnapshot(snapshot: StarredSnapshot, expectedHubGen: Long? = null) {
        val source = snapshot.source
        val hubGen: Long
        val manager: String?
        val api: StarredMessagesApi?
        val isDemo: Boolean
        val activeScope: CoroutineScope
        val seq: Long
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val ui = state.value
            hubGen = currentGenLocked()
            manager = currentManagerLocked(ui)
            isDemo = isDemoModeLocked()
            openJob?.cancel()
            openJob = null
            openSeq += 1L
            seq = openSeq
            if (!source.isVerified) {
                state.update { it.copy(bannerNotice = "starred_original_unavailable") }
                return
            }
            if (isDemo) {
                val items = ui.itemsBySession[source.sessionKey].orEmpty()
                val verified = items.any { source.matches(it) } || ui.sessions.any { it.key == source.sessionKey }
                if (!verified) {
                    state.update { it.copy(bannerNotice = "starred_original_unavailable") }
                    return
                }
                state.update {
                    it.copy(
                        highlightedMessageTarget = HighlightedMessageTarget(
                            sessionKey = source.sessionKey,
                            itemId = source.itemId,
                            sourceFingerprint = source.sourceFingerprint,
                        ),
                    )
                }
                onNavigateToVerifiedMessage(snapshot, hubGen)
                return
            }
            api = activeApiLocked(manager) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.fullItem(source.sessionKey, source.itemId) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var verified = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || openSeq != seq || currentManagerLocked(state.value) != manager) {
                    return@launch
                }
                openJob = null
                val fullItem = result.getOrNull()
                if (fullItem != null && source.matches(fullItem)) {
                    verified = true
                    state.update { current ->
                        val existing = current.itemsBySession[source.sessionKey].orEmpty()
                        val merged = SpatialParityCodecs.mergeSessionItems(existing, listOf(fullItem))
                        current.copy(
                            itemsBySession = current.itemsBySession + (source.sessionKey to merged),
                            highlightedMessageTarget = HighlightedMessageTarget(
                                sessionKey = source.sessionKey,
                                itemId = source.itemId,
                                sourceFingerprint = source.sourceFingerprint,
                            ),
                        )
                    }
                    onItemsMergedLocked(source.sessionKey, listOf(fullItem))
                } else {
                    val failure = err as? HubFailure
                    val unavailable = fullItem != null ||
                        failure?.status == 404 ||
                        (failure?.status == 410 && failure.code == "conversation_deleted")
                    val notice = if (unavailable) {
                        "starred_original_unavailable"
                    } else {
                        SpatialStarredMessagesModel.formatStarredError(err!!, state.value.selectedLanguageTag)
                    }
                    state.update { it.copy(bannerNotice = notice) }
                }
            }
            if (verified && isCurrentHubGen(hubGen)) {
                onNavigateToVerifiedMessage(snapshot, hubGen)
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && openSeq == seq && currentManagerLocked(state.value) == manager) {
                openJob = job
            } else {
                job.cancel()
            }
        }
    }
}
