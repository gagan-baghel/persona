package persona.module.knowledge.recording

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingPutStatus
import persona.core.contracts.api.RecordingTranscriptionMode
import persona.core.contracts.api.RecordingTranscriptionProblem
import persona.core.contracts.api.RecordingUploadRequest
import java.io.IOException
import java.time.Instant

internal data class RecordingSyncSnapshot(
    val status: RecordingSyncStatus = RecordingSyncStatus.Idle,
    val pauseReason: RecordingSyncPauseReason? = null,
    val uploadingId: String? = null,
    val audioRetentionDays: Int = 14,
    val textRetentionDays: Int = 0,
    val pendingDeleteCount: Int = 0,
)

/**
 * Durable, scope-isolated synchronization and sequential audio segment upload queue for phone meeting recordings
 * (`docs/apple/recording.md` "Synchronization", `docs/assistant/meeting-minutes.md` "Phase 5: hub transcription").
 *
 * - Strictly isolates uploads, reconciliation, pending deletes, and retention pruning by [RecordingScope] (`hubId`, `assistantId`).
 * - Uploads recording metadata via `PUT /api/v1/recordings/{id}` (`kind = "meeting"`, `transcription = "hub"`).
 * - Uploads each finalized audio segment sequentially via `PUT /api/v1/recordings/{id}/audio?at=<seconds>`.
 * - Tracks `syncedCompleteIds` separately from partial revisions so an intervening `reconcile()` returning `complete = false`
 *   never blocks the final `PUT complete = true` submission.
 * - Treats `PUT` `status == "expired"` and `410 recording_deleted` as terminal.
 * - Guards all mutable worker/backoff state under [stateLock] and serializes passes under [syncMutex]; manual retries,
 *   foreground returns, scope switches, and new segments immediately interrupt any in-flight exponential backoff sleep.
 */
internal class RecordingSyncEngine(
    private val storage: RecordingStorage,
    private val scope: CoroutineScope,
    private val repositoryProvider: () -> KnowledgeRepository?,
    private val assistantIdProvider: () -> String = { "" },
    private val onHubRequestedStop: (String) -> Unit = {},
    private val onRecordsChanged: () -> Unit = {},
    private val nowMillis: () -> Long = System::currentTimeMillis,
    private val baseBackoffMillis: Long = 5_000L,
    private val maxBackoffMillis: Long = 600_000L,
    private val reconcileIntervalMillis: Long = 600_000L,
) {
    private val _snapshot = MutableStateFlow(RecordingSyncSnapshot())
    val snapshot: StateFlow<RecordingSyncSnapshot> = _snapshot.asStateFlow()

    private val stateLock = Any()
    private val syncMutex = Mutex()
    private var worker: Job? = null
    private var backoffWake: CompletableDeferred<Unit>? = null
    private var rerunRequested = false
    private var forceReconcileNext = false
    private var failures = 0
    private var lastReconcileAtMs: Long? = null
    private var automaticRetryPaused = false
    private var activeScope: RecordingScope? = null

    fun currentScope(): RecordingScope? {
        val repo = repositoryProvider() ?: return null
        return RecordingScope(hubId = repo.scope.hubId, assistantId = assistantIdProvider())
    }

    /** Called whenever paired hub or selected assistant changes: resets per-scope transient state and cancels old-scope work. */
    fun onScopeChanged(newScope: RecordingScope?) {
        applyScopeUpdate(newScope, retriggerOnSameScope = false)
    }

    /**
     * Called when [persona.core.contracts.api.KnowledgeConnection] emits a repository update, including same-scope
     * reconnects or route switches that construct a new [KnowledgeRepository] instance for the same `(hubId, assistantId)`.
     */
    fun onConnectionUpdated(newScope: RecordingScope?) {
        applyScopeUpdate(newScope, retriggerOnSameScope = true)
    }

    private fun applyScopeUpdate(newScope: RecordingScope?, retriggerOnSameScope: Boolean) {
        val oldWorker: Job?
        val wake: CompletableDeferred<Unit>?
        var shouldRetriggerSameScope = false
        synchronized(stateLock) {
            if (activeScope == newScope) {
                if (!retriggerOnSameScope || newScope == null) return
                failures = 0
                shouldRetriggerSameScope = true
                oldWorker = null
                wake = null
            } else {
                activeScope = newScope
                lastReconcileAtMs = null
                automaticRetryPaused = false
                failures = 0
                rerunRequested = false
                forceReconcileNext = false
                wake = backoffWake
                backoffWake = null
                oldWorker = worker
                worker = null
            }
        }
        if (shouldRetriggerSameScope) {
            scheduleSync(manual = false)
            return
        }
        wake?.complete(Unit)
        oldWorker?.cancel()
        if (newScope != null && newScope.hubId.isNotBlank()) {
            storage.migrateLegacySyncState(newScope)
            storage.claimUnscopedRecordings(newScope)
        }
        val store = newScope?.let { storage.readSyncState(it) } ?: RecordingSyncStoreState()
        _snapshot.value = RecordingSyncSnapshot(
            status = RecordingSyncStatus.Idle,
            pauseReason = null,
            uploadingId = null,
            audioRetentionDays = store.effectiveAudioDays,
            textRetentionDays = store.effectiveTextDays,
            pendingDeleteCount = store.pendingDeletes.size,
        )
        if (newScope != null) {
            scheduleSync(manual = false)
        }
    }

    /** Schedules a sync pass (coalesced). Immediately wakes any active backoff sleep. */
    fun scheduleSync(manual: Boolean = false) {
        val wakeToComplete: CompletableDeferred<Unit>?
        val shouldLaunch: Boolean
        synchronized(stateLock) {
            if (manual) {
                automaticRetryPaused = false
                failures = 0
                forceReconcileNext = true
                _snapshot.update { it.copy(pauseReason = null) }
            }
            if (automaticRetryPaused && !manual) return
            wakeToComplete = backoffWake
            if (worker?.isActive == true) {
                rerunRequested = true
                shouldLaunch = false
            } else {
                shouldLaunch = true
            }
        }
        wakeToComplete?.complete(Unit)
        if (shouldLaunch) {
            val job = scope.launch { runLoop() }
            synchronized(stateLock) {
                if (worker?.isActive != true) {
                    worker = job
                } else {
                    job.cancel()
                }
            }
        }
    }

    /** Called when app returns to foreground: clears pause/backoff, wakes backoff immediately, and reconciles if interval elapsed. */
    fun onForeground() {
        val wakeToComplete: CompletableDeferred<Unit>?
        val shouldLaunch: Boolean
        synchronized(stateLock) {
            automaticRetryPaused = false
            failures = 0
            val elapsed = lastReconcileAtMs?.let { nowMillis() - it } ?: Long.MAX_VALUE
            if (elapsed >= reconcileIntervalMillis) {
                forceReconcileNext = true
            }
            wakeToComplete = backoffWake
            if (worker?.isActive == true) {
                rerunRequested = true
                shouldLaunch = false
            } else {
                shouldLaunch = true
            }
        }
        _snapshot.update { it.copy(pauseReason = null) }
        wakeToComplete?.complete(Unit)
        if (shouldLaunch) {
            val job = scope.launch { runLoop() }
            synchronized(stateLock) {
                if (worker?.isActive != true) {
                    worker = job
                } else {
                    job.cancel()
                }
            }
        }
    }

    /**
     * Deletes a local recording and queues `DELETE /api/v1/recordings/{id}` strictly in the recording's own
     * [RecordingScope] if it was ever synced to that scope.
     */
    fun deleteLocalAndRemote(id: String) {
        val existing = storage.read(id)
        val ownerScope = existing?.scope?.takeIf { it.hubId.isNotBlank() } ?: currentScope() ?: run {
            storage.deleteRecording(id)
            onRecordsChanged()
            return
        }
        val store = storage.readSyncState(ownerScope)
        val wasSynced = id in store.syncedRevisions
        storage.deleteRecording(id)
        val next = store.copy(
            syncedRevisions = store.syncedRevisions - id,
            syncedCompleteIds = store.syncedCompleteIds - id,
            expiredIds = store.expiredIds - id,
            rejectedRevisions = store.rejectedRevisions - id,
            pendingDeletes = if (wasSynced) store.pendingDeletes + id else store.pendingDeletes,
        )
        storage.saveSyncState(ownerScope, next)
        if (currentScope() == ownerScope) {
            _snapshot.update { it.copy(pendingDeleteCount = next.pendingDeletes.size) }
        }
        onRecordsChanged()
        if (wasSynced && currentScope() == ownerScope) {
            scheduleSync(manual = true)
        }
    }

    /** Executes one immediate synchronization pass synchronously under [syncMutex]. */
    suspend fun syncOnce(forceReconcile: Boolean = false): Boolean = syncMutex.withLock {
        val repository = repositoryProvider()
        val targetScope = repository?.let { RecordingScope(it.scope.hubId, assistantIdProvider()) }
        if (repository == null || targetScope == null) {
            _snapshot.update { it.copy(status = RecordingSyncStatus.WaitingRetry, uploadingId = null) }
            return@withLock false
        }

        val scopeChanged = synchronized(stateLock) {
            if (activeScope != targetScope) {
                activeScope = targetScope
                lastReconcileAtMs = null
                automaticRetryPaused = false
                failures = 0
                true
            } else false
        }

        if (!isSameContext(repository, targetScope)) return@withLock false
        if (targetScope.hubId.isNotBlank()) {
            storage.migrateLegacySyncState(targetScope)
            storage.claimUnscopedRecordings(targetScope)
        }

        // 1. Flush pending deletes for targetScope only (per docs/apple/recording.md: 404 keeps pending).
        if (!flushPendingDeletes(repository, targetScope)) return@withLock false
        if (!isSameContext(repository, targetScope)) return@withLock false

        // 2. Reconcile if due, forced, or just switched scope.
        val now = nowMillis()
        val lastRec = synchronized(stateLock) { lastReconcileAtMs }
        val needsReconcile = forceReconcile || scopeChanged || lastRec == null || (now - lastRec >= reconcileIntervalMillis)
        if (needsReconcile) {
            if (!reconcile(repository, targetScope)) return@withLock false
            synchronized(stateLock) { lastReconcileAtMs = nowMillis() }
        }
        if (!isSameContext(repository, targetScope)) return@withLock false

        // 3. Upload active and completed unsynced recordings & finalized audio segments belonging strictly to targetScope.
        val records = storage.listRecordings(targetScope)
        var hadTransientFailure = false
        var sawHubUnavailable = false

        for (record in records) {
            if (!isSameContext(repository, targetScope)) return@withLock false
            when (syncRecord(repository, targetScope, record)) {
                SyncRecordResult.Done -> Unit
                SyncRecordResult.HubUnavailable -> sawHubUnavailable = true
                SyncRecordResult.TransientFailure -> {
                    hadTransientFailure = true
                    break
                }
                SyncRecordResult.Paused -> return@withLock false
            }
        }

        if (!isSameContext(repository, targetScope)) return@withLock false

        val currentStore = storage.readSyncState(targetScope)
        if (currentStore.daysKnown) {
            val pruned = storage.pruneExpired(targetScope, currentStore.effectiveAudioDays, Instant.ofEpochMilli(nowMillis()))
            if (pruned.isNotEmpty()) onRecordsChanged()
        }

        val paused = synchronized(stateLock) { automaticRetryPaused }
        val remainingPending = storage.listRecordings(targetScope).any { needsUpload(it, storage.readSyncState(targetScope)) }
        val finalStatus = when {
            paused -> RecordingSyncStatus.Paused
            hadTransientFailure -> RecordingSyncStatus.WaitingRetry
            sawHubUnavailable -> RecordingSyncStatus.HubTranscriptionUnavailable
            remainingPending -> RecordingSyncStatus.WaitingRetry
            else -> RecordingSyncStatus.Synced
        }
        _snapshot.update {
            it.copy(
                status = finalStatus,
                uploadingId = null,
                audioRetentionDays = currentStore.effectiveAudioDays,
                textRetentionDays = currentStore.effectiveTextDays,
                pendingDeleteCount = currentStore.pendingDeletes.size,
            )
        }
        onRecordsChanged()
        !hadTransientFailure && !paused
    }

    private fun isSameContext(repository: KnowledgeRepository, targetScope: RecordingScope): Boolean {
        val currentRepo = repositoryProvider() ?: return false
        if (currentRepo !== repository) return false
        return RecordingScope(currentRepo.scope.hubId, assistantIdProvider()) == targetScope
    }

    private suspend fun runLoop() {
        try {
            while (true) {
                val forceRec = synchronized(stateLock) {
                    rerunRequested = false
                    val f = forceReconcileNext
                    forceReconcileNext = false
                    f
                }
                val ok = syncOnce(forceReconcile = forceRec)
                if (ok) {
                    val runAgain = synchronized(stateLock) {
                        failures = 0
                        rerunRequested
                    }
                    if (!runAgain) break
                    continue
                }
                var shouldBreak = false
                var rerunNow = false
                var backoff = 0L
                var wake: CompletableDeferred<Unit>? = null
                synchronized(stateLock) {
                    when {
                        automaticRetryPaused || repositoryProvider() == null -> shouldBreak = true
                        rerunRequested -> rerunNow = true
                        else -> {
                            failures += 1
                            backoff = computeBackoffMillis(failures)
                            wake = CompletableDeferred<Unit>().also { backoffWake = it }
                        }
                    }
                }
                if (shouldBreak) break
                if (rerunNow) continue
                val wakeSignal = wake ?: continue
                _snapshot.update { it.copy(status = RecordingSyncStatus.WaitingRetry, uploadingId = null) }
                // Wakes immediately if scheduleSync() / onForeground() / onScopeChanged() / onConnectionUpdated() completes `wakeSignal`.
                withTimeoutOrNull(backoff) { wakeSignal.await() }
                synchronized(stateLock) {
                    if (backoffWake === wakeSignal) backoffWake = null
                }
            }
        } finally {
            synchronized(stateLock) {
                backoffWake = null
            }
        }
    }

    internal fun computeBackoffMillis(attempt: Int): Long {
        val shift = (attempt - 1).coerceIn(0, 10)
        return (baseBackoffMillis shl shift).coerceAtMost(maxBackoffMillis)
    }

    private suspend fun flushPendingDeletes(repository: KnowledgeRepository, targetScope: RecordingScope): Boolean {
        val store = storage.readSyncState(targetScope)
        if (store.pendingDeletes.isEmpty()) return true
        var updated = store
        for (id in store.pendingDeletes.toList()) {
            if (!isSameContext(repository, targetScope)) return false
            try {
                repository.deleteRecording(id)
                updated = updated.copy(pendingDeletes = updated.pendingDeletes - id)
                storage.saveSyncState(targetScope, updated)
                _snapshot.update { it.copy(pendingDeleteCount = updated.pendingDeletes.size) }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!isSameContext(repository, targetScope)) return false
                val failure = error as? HubCodedFailure
                if (failure?.status == 404) {
                    // Per docs/apple/recording.md: DELETE 404 does not confirm deletion; keep pending.
                    continue
                }
                val pause = classifyPause(error)
                if (pause != null) {
                    enterPause(pause)
                    return false
                }
                return false
            }
        }
        return true
    }

    private suspend fun reconcile(repository: KnowledgeRepository, targetScope: RecordingScope): Boolean {
        val remote = try {
            repository.recordingStates()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (!isSameContext(repository, targetScope)) return false
            val pause = classifyPause(error)
            if (pause != null) {
                enterPause(pause)
            }
            return false
        }

        if (!isSameContext(repository, targetScope)) return false

        val currentStore = storage.readSyncState(targetScope)
        val deletedSet = remote.deleted.map { it.lowercase() }.toSet()
        val synced = currentStore.syncedRevisions.toMutableMap()
        val syncedComplete = currentStore.syncedCompleteIds.toMutableSet()
        val expired = currentStore.expiredIds.toMutableSet()
        val rejected = currentStore.rejectedRevisions.toMutableMap()

        // Remove any recording tombstoned on the hub (strictly within targetScope).
        for (local in storage.listRecordings(targetScope)) {
            if (local.id.lowercase() in deletedSet) {
                storage.deleteRecording(local.id)
                synced.remove(local.id)
                syncedComplete.remove(local.id)
                expired.remove(local.id)
                rejected.remove(local.id)
            }
        }

        // Apply remote hubName without bumping revision; preserve pending complete=true uploads!
        for (entry in remote.recordings) {
            val id = entry.id
            val local = storage.read(id)?.takeIf { it.belongsTo(targetScope) }
            val existingSynced = synced[id] ?: 0L
            if (entry.trimmedAt != null) {
                expired += id
                synced[id] = maxOf(existingSynced, entry.revision)
                syncedComplete += id
            } else if (entry.complete) {
                synced[id] = maxOf(existingSynced, entry.revision)
                syncedComplete += id
            } else {
                // Critical: if local is already complete=true while hub only holds complete=false,
                // never mark synced[id] >= local.revision or syncedComplete, so final complete=true PUT still goes!
                if (local == null || !local.complete) {
                    synced[id] = maxOf(existingSynced, entry.revision)
                } else {
                    synced[id] = maxOf(existingSynced, minOf(entry.revision, local.revision - 1L).coerceAtLeast(0L))
                }
                syncedComplete.remove(id)
            }
            if (local != null && !entry.name.isNullOrBlank() && entry.name != local.hubName) {
                storage.save(local.copy(hubName = entry.name))
            }
        }

        val nextStore = currentStore.copy(
            syncedRevisions = synced,
            syncedCompleteIds = syncedComplete,
            expiredIds = expired,
            rejectedRevisions = rejected,
            days = remote.days,
            audioDays = remote.audioDays,
            textDays = remote.textDays,
            daysKnown = true,
        )
        storage.saveSyncState(targetScope, nextStore)
        _snapshot.update {
            it.copy(
                audioRetentionDays = nextStore.effectiveAudioDays,
                textRetentionDays = nextStore.effectiveTextDays,
            )
        }
        return true
    }

    private enum class SyncRecordResult {
        Done,
        HubUnavailable,
        TransientFailure,
        Paused,
    }

    private suspend fun syncRecord(
        repository: KnowledgeRepository,
        targetScope: RecordingScope,
        initialRecord: LocalRecordingRecord,
    ): SyncRecordResult {
        var record = initialRecord
        if (!record.belongsTo(targetScope)) return SyncRecordResult.Done
        val store = storage.readSyncState(targetScope)
        if (!needsUpload(record, store)) return SyncRecordResult.Done

        _snapshot.update { it.copy(status = RecordingSyncStatus.Uploading, uploadingId = record.id) }

        val neverRegistered = record.id !in store.syncedRevisions
        val needsPartialPut = !record.complete && (store.syncedRevisions[record.id] ?: -1L) < record.revision
        if (neverRegistered || needsPartialPut) {
            val completeFlag = record.complete && record.pendingAudioSegments.isEmpty()
            val putOutcome = uploadMetadata(repository, targetScope, record, completeOverride = completeFlag)
            when (putOutcome) {
                is PutOutcome.Updated -> {
                    record = putOutcome.record
                    if (putOutcome.hubStopped && record.active) {
                        onHubRequestedStop(record.id)
                    }
                    if (putOutcome.hubTranscriptionUnavailable) {
                        return SyncRecordResult.HubUnavailable
                    }
                }
                PutOutcome.Tombstoned, PutOutcome.Expired, PutOutcome.Rejected -> return SyncRecordResult.Done
                PutOutcome.Paused -> return SyncRecordResult.Paused
                PutOutcome.Transient -> return SyncRecordResult.TransientFailure
            }
        }

        // Sequentially upload finalized audio segments when hub transcription is active.
        when (record.transcriptionMode) {
            RecordingTranscriptionMode.Hub -> {
                val pendingSegments = record.pendingAudioSegments.sortedBy { it.index }
                for (seg in pendingSegments) {
                    if (!isSameContext(repository, targetScope)) return SyncRecordResult.TransientFailure
                    val pcmName = seg.pcmFileName ?: continue
                    val pcmFile = storage.segmentFile(record.id, pcmName)
                    if (!pcmFile.exists() || pcmFile.length() == 0L) {
                        record = markSegmentUploaded(record.id, seg.index) ?: record
                        continue
                    }
                    val bytes = try {
                        pcmFile.readBytes()
                    } catch (_: IOException) {
                        return SyncRecordResult.TransientFailure
                    }
                    if (bytes.isEmpty() || bytes.size % 2 != 0) {
                        record = markSegmentUploaded(record.id, seg.index) ?: record
                        continue
                    }
                    try {
                        repository.putRecordingAudio(record.id, seg.startSeconds, bytes)
                        storage.deletePcmAfterUpload(record.id, pcmName)
                        record = markSegmentUploaded(record.id, seg.index) ?: record
                        onRecordsChanged()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        if (!isSameContext(repository, targetScope)) return SyncRecordResult.TransientFailure
                        val failure = error as? HubCodedFailure
                        when {
                            failure?.status == 410 || failure?.code == "recording_deleted" -> {
                                handleTombstone(targetScope, record.id)
                                return SyncRecordResult.Done
                            }
                            failure?.status == 409 && failure.code in setOf("not_hub", "transcription_final", "transcript_expired", "recording_stopped") -> {
                                record = storage.update(record.id) { current ->
                                    current.copy(
                                        transcriptionMode = if (failure.code == "not_hub") RecordingTranscriptionMode.Device else current.transcriptionMode,
                                        segments = current.segments.map { it.copy(audioUploaded = true) },
                                    )
                                } ?: record
                                storage.deletePcmAfterUpload(record.id, pcmName)
                                if (failure.code == "transcript_expired") {
                                    markExpired(targetScope, record.id)
                                    return SyncRecordResult.Done
                                }
                                if (failure.code == "recording_stopped" && record.active) {
                                    onHubRequestedStop(record.id)
                                }
                                break
                            }
                            else -> {
                                val pause = classifyPause(error)
                                if (pause != null) {
                                    enterPause(pause)
                                    return SyncRecordResult.Paused
                                }
                                return SyncRecordResult.TransientFailure
                            }
                        }
                    }
                }
            }
            RecordingTranscriptionMode.Device, RecordingTranscriptionMode.UNKNOWN -> Unit
        }

        // Once all pending audio segments have been uploaded and recording is complete, send final complete=true PUT.
        var refreshed = storage.read(record.id) ?: return SyncRecordResult.Done
        val currentStore = storage.readSyncState(targetScope)
        if (refreshed.id in currentStore.expiredIds) return SyncRecordResult.Done
        val syncedRev = currentStore.syncedRevisions[refreshed.id] ?: -1L
        val needsFinalCompletePut = refreshed.complete &&
            refreshed.pendingAudioSegments.isEmpty() &&
            (syncedRev < refreshed.revision || refreshed.id !in currentStore.syncedCompleteIds)

        if (needsFinalCompletePut) {
            // Ensure final complete=true PUT carries a revision strictly higher than any partial revision stored on the hub.
            if (refreshed.revision <= syncedRev) {
                refreshed = storage.update(refreshed.id) { current ->
                    current.copy(revision = maxOf(current.revision + 1L, syncedRev + 1L, nowMillis()))
                } ?: refreshed
            }
            return when (val putOutcome = uploadMetadata(repository, targetScope, refreshed, completeOverride = true)) {
                is PutOutcome.Updated -> {
                    if (putOutcome.hubStopped && refreshed.active) onHubRequestedStop(refreshed.id)
                    if (putOutcome.hubTranscriptionUnavailable) SyncRecordResult.HubUnavailable else SyncRecordResult.Done
                }
                PutOutcome.Tombstoned, PutOutcome.Expired, PutOutcome.Rejected -> SyncRecordResult.Done
                PutOutcome.Paused -> SyncRecordResult.Paused
                PutOutcome.Transient -> SyncRecordResult.TransientFailure
            }
        }

        return SyncRecordResult.Done
    }

    private sealed interface PutOutcome {
        data class Updated(
            val record: LocalRecordingRecord,
            val hubStopped: Boolean,
            val hubTranscriptionUnavailable: Boolean,
        ) : PutOutcome
        data object Tombstoned : PutOutcome
        data object Expired : PutOutcome
        data object Rejected : PutOutcome
        data object Paused : PutOutcome
        data object Transient : PutOutcome
    }

    private suspend fun uploadMetadata(
        repository: KnowledgeRepository,
        targetScope: RecordingScope,
        record: LocalRecordingRecord,
        completeOverride: Boolean,
    ): PutOutcome {
        if (!isSameContext(repository, targetScope)) return PutOutcome.Transient
        // When registering a locally-complete recording before its PCM segments finish uploading,
        // send revision - 1 (at least 1) so the final complete=true PUT at `record.revision` is strictly newer.
        val wireRevision = if (!completeOverride && record.complete && record.revision > 1L) {
            record.revision - 1L
        } else {
            record.revision
        }
        val request = RecordingUploadRequest(
            revision = wireRevision,
            startedAt = record.startedAtIso,
            endedAt = if (completeOverride) record.endedAtIso else null,
            duration = record.durationSeconds,
            language = record.language,
            device = RecordingDevice.Phone,
            title = record.title,
            kind = record.kind,
            bookmarks = record.bookmarks,
            segments = emptyList(),
            complete = completeOverride,
            transcription = record.transcriptionMode,
        )
        return try {
            val response = repository.putRecording(record.id, request)
            if (!isSameContext(repository, targetScope)) return PutOutcome.Transient
            when (response.status) {
                RecordingPutStatus.Expired -> {
                    markExpired(targetScope, record.id)
                    return PutOutcome.Expired
                }
                RecordingPutStatus.UNKNOWN -> return PutOutcome.Transient
                RecordingPutStatus.Stored, RecordingPutStatus.Stale -> Unit
            }
            val settledMode = when (val mode = response.transcription) {
                RecordingTranscriptionMode.Hub -> RecordingTranscriptionMode.Hub
                RecordingTranscriptionMode.Device -> RecordingTranscriptionMode.Device
                RecordingTranscriptionMode.UNKNOWN -> RecordingTranscriptionMode.UNKNOWN
                null -> RecordingTranscriptionMode.Device
            }
            val updated = storage.update(record.id) { current ->
                current.copy(
                    transcriptionMode = settledMode,
                    hubName = response.name?.takeIf { it.isNotBlank() } ?: current.hubName,
                )
            } ?: record.copy(transcriptionMode = settledMode)

            val currentStore = storage.readSyncState(targetScope)
            if (completeOverride) {
                storage.saveSyncState(
                    targetScope,
                    currentStore.copy(
                        syncedRevisions = currentStore.syncedRevisions + (record.id to maxOf(wireRevision, response.revision)),
                        syncedCompleteIds = currentStore.syncedCompleteIds + record.id,
                        rejectedRevisions = currentStore.rejectedRevisions - record.id,
                    ),
                )
            } else {
                // Partial registration: track revision stored on hub, never mark syncedCompleteIds.
                storage.saveSyncState(
                    targetScope,
                    currentStore.copy(
                        syncedRevisions = currentStore.syncedRevisions + (record.id to maxOf(0L, wireRevision)),
                        syncedCompleteIds = currentStore.syncedCompleteIds - record.id,
                        rejectedRevisions = currentStore.rejectedRevisions - record.id,
                    ),
                )
            }
            val hubUnavailable = when (response.transcriptionProblem) {
                RecordingTranscriptionProblem.Unavailable -> true
                RecordingTranscriptionProblem.NotMeeting,
                RecordingTranscriptionProblem.UNKNOWN,
                null,
                -> record.transcriptionMode == RecordingTranscriptionMode.Hub && settledMode != RecordingTranscriptionMode.Hub
            }
            PutOutcome.Updated(
                record = updated,
                hubStopped = response.stop,
                hubTranscriptionUnavailable = hubUnavailable,
            )
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (!isSameContext(repository, targetScope)) return PutOutcome.Transient
            val failure = error as? HubCodedFailure
            when {
                failure?.status == 410 || failure?.code == "recording_deleted" -> {
                    handleTombstone(targetScope, record.id)
                    PutOutcome.Tombstoned
                }
                failure?.status == 400 -> {
                    val currentStore = storage.readSyncState(targetScope)
                    storage.saveSyncState(
                        targetScope,
                        currentStore.copy(rejectedRevisions = currentStore.rejectedRevisions + (record.id to record.revision)),
                    )
                    PutOutcome.Rejected
                }
                else -> {
                    val pause = classifyPause(error)
                    if (pause != null) {
                        enterPause(pause)
                        PutOutcome.Paused
                    } else {
                        PutOutcome.Transient
                    }
                }
            }
        }
    }

    private fun markSegmentUploaded(recordingId: String, segmentIndex: Int): LocalRecordingRecord? =
        storage.update(recordingId) { current ->
            current.copy(
                segments = current.segments.map { seg ->
                    if (seg.index == segmentIndex) seg.copy(audioUploaded = true, pcmFileName = null) else seg
                },
            )
        }

    private fun markExpired(targetScope: RecordingScope, recordingId: String) {
        storage.read(recordingId)?.let { rec ->
            rec.segments.forEach { seg -> storage.deletePcmAfterUpload(recordingId, seg.pcmFileName) }
            storage.save(rec.copy(segments = rec.segments.map { it.copy(audioUploaded = true, pcmFileName = null) }))
        }
        val currentStore = storage.readSyncState(targetScope)
        storage.saveSyncState(
            targetScope,
            currentStore.copy(
                expiredIds = currentStore.expiredIds + recordingId,
                syncedCompleteIds = currentStore.syncedCompleteIds + recordingId,
                rejectedRevisions = currentStore.rejectedRevisions - recordingId,
            ),
        )
        onRecordsChanged()
    }

    private fun handleTombstone(targetScope: RecordingScope, recordingId: String) {
        storage.deleteRecording(recordingId)
        val currentStore = storage.readSyncState(targetScope)
        storage.saveSyncState(
            targetScope,
            currentStore.copy(
                syncedRevisions = currentStore.syncedRevisions - recordingId,
                syncedCompleteIds = currentStore.syncedCompleteIds - recordingId,
                expiredIds = currentStore.expiredIds - recordingId,
                rejectedRevisions = currentStore.rejectedRevisions - recordingId,
                pendingDeletes = currentStore.pendingDeletes - recordingId,
            ),
        )
        onRecordsChanged()
    }

    private fun needsUpload(record: LocalRecordingRecord, store: RecordingSyncStoreState): Boolean {
        if (record.id in store.expiredIds) return false
        if (store.rejectedRevisions[record.id] == record.revision) return false
        val syncedRev = store.syncedRevisions[record.id] ?: -1L
        val hasPendingAudio = when (record.transcriptionMode) {
            RecordingTranscriptionMode.Hub -> record.pendingAudioSegments.isNotEmpty()
            RecordingTranscriptionMode.Device, RecordingTranscriptionMode.UNKNOWN -> false
        }
        val needsComplete = record.complete && record.id !in store.syncedCompleteIds
        return syncedRev < record.revision || hasPendingAudio || needsComplete
    }

    private fun classifyPause(error: Exception): RecordingSyncPauseReason? {
        if (error is UnsupportedOperationException) return RecordingSyncPauseReason.UnsupportedRoute
        val failure = error as? HubCodedFailure ?: return null
        return when {
            failure.code == "kb_disabled" -> RecordingSyncPauseReason.KbDisabled
            failure.code == "kb_read_only" -> RecordingSyncPauseReason.KbReadOnly
            failure.status == 401 || (failure.status == 403 && failure.code != "kb_read_only") -> RecordingSyncPauseReason.AuthRequired
            failure.status == 404 && failure.code == null -> RecordingSyncPauseReason.UnsupportedRoute
            else -> null
        }
    }

    private fun enterPause(reason: RecordingSyncPauseReason) {
        synchronized(stateLock) {
            automaticRetryPaused = true
        }
        _snapshot.update { it.copy(status = RecordingSyncStatus.Paused, pauseReason = reason, uploadingId = null) }
    }
}
