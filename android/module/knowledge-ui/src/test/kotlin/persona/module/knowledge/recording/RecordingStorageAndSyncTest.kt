package persona.module.knowledge.recording

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import persona.core.contracts.HubScope
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.RecordingAudioPutResponse
import persona.core.contracts.api.RecordingNameSource
import persona.core.contracts.api.RecordingPutResponse
import persona.core.contracts.api.RecordingPutStatus
import persona.core.contracts.api.RecordingRemoteState
import persona.core.contracts.api.RecordingSyncStateResponse
import persona.core.contracts.api.RecordingTranscriptionMode
import persona.core.contracts.api.RecordingUploadRequest
import java.io.File
import java.io.IOException
import java.time.Instant

@OptIn(ExperimentalCoroutinesApi::class)
class RecordingStorageAndSyncTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun recoverInterruptedKeepsFinalizedSegmentsDropsUnfinishedTailAndPreservesScope() {
        var clockMs = 1_765_800_000_000L
        val storage = RecordingStorage(temp.newFolder("recordings"), nowMillis = { clockMs })
        val id = "11111111-1111-4111-8111-111111111111"
        val dir = storage.recordingDir(id)

        File(dir, "seg-0000.m4a").writeBytes(byteArrayOf(1, 2, 3, 4))
        File(dir, "seg-0000.pcm").writeBytes(ByteArray(3200))
        File(dir, "seg-0001.m4a").writeBytes(byteArrayOf(9, 9))
        File(dir, "seg-0001.pcm.tmp").writeBytes(byteArrayOf(7, 7, 7))

        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "hub-a",
                assistantId = "assistant-work",
                title = "Standup",
                startedAtIso = "2026-12-15T09:00:00Z",
                durationSeconds = 45.0,
                revision = 100L,
                active = true,
                complete = false,
                segments = listOf(
                    LocalRecordingSegment(0, 0.0, 30.0, "seg-0000.m4a", "seg-0000.pcm", finalized = true, sizeBytes = 4L),
                    LocalRecordingSegment(1, 30.0, 15.0, "seg-0001.m4a", "seg-0001.pcm", finalized = false, sizeBytes = 2L),
                ),
            ),
        )

        clockMs += 5_000L
        val recovered = storage.recoverInterrupted()
        assertEquals(1, recovered.size)
        val rec = storage.read(id)!!
        assertEquals("hub-a", rec.hubId)
        assertEquals("assistant-work", rec.assistantId)
        assertFalse(rec.active)
        assertTrue(rec.complete)
        assertTrue(rec.recovered)
        assertEquals(1, rec.segments.size)
        assertEquals(30.0, rec.durationSeconds, 0.01)
        assertNotNull(rec.endedAtIso)
        assertTrue(rec.revision > 100L)
        assertTrue(File(dir, "seg-0000.m4a").exists())
        assertTrue(File(dir, "seg-0000.pcm").exists())
        assertFalse(File(dir, "seg-0001.m4a").exists())
        assertFalse(File(dir, "seg-0001.pcm.tmp").exists())
    }

    @Test fun pruneExpiredRespectsScopeAudioDaysZeroForeverAndSkipsActiveRecording() {
        val storage = RecordingStorage(temp.newFolder("recordings-prune"))
        val scopeA = RecordingScope("hub-a", "a1")
        val scopeB = RecordingScope("hub-b", "a1")
        val oldIdA = "22222222-2222-4222-8222-222222222222"
        val oldIdB = "22222222-2222-4222-8222-222222222223"
        val activeOldId = "33333333-3333-4333-8333-333333333333"
        storage.save(LocalRecordingRecord(id = oldIdA, hubId = "hub-a", assistantId = "a1", startedAtIso = "2026-11-01T09:00:00Z", active = false, complete = true))
        storage.save(LocalRecordingRecord(id = oldIdB, hubId = "hub-b", assistantId = "a1", startedAtIso = "2026-11-01T09:00:00Z", active = false, complete = true))
        storage.save(LocalRecordingRecord(id = activeOldId, hubId = "hub-a", assistantId = "a1", startedAtIso = "2026-11-01T09:00:00Z", active = true, complete = false))

        val now = Instant.parse("2026-12-15T09:00:00Z")
        // 0 means forever -> deletes nothing
        assertTrue(storage.pruneExpired(scopeA, 0, now).isEmpty())
        assertNotNull(storage.read(oldIdA))
        // 14 days on scopeA -> deletes inactive old recording in scopeA only; leaves scopeB and active recording untouched
        assertEquals(listOf(oldIdA), storage.pruneExpired(scopeA, 14, now))
        assertNull(storage.read(oldIdA))
        assertNotNull(storage.read(oldIdB))
        assertNotNull(storage.read(activeOldId))
        // Pruning scopeB with 1 day only affects scopeB
        assertEquals(listOf(oldIdB), storage.pruneExpired(scopeB, 1, now))
        assertNull(storage.read(oldIdB))
    }

    @Test fun multiHubAndMultiAssistantScopesNeverLeakUploadsDeletesOrPruning() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-isolation"))
        val recHubA1 = "10000000-0000-4000-8000-000000000001"
        val recHubA2 = "10000000-0000-4000-8000-000000000002"
        val recHubB1 = "10000000-0000-4000-8000-000000000003"

        storage.save(LocalRecordingRecord(id = recHubA1, hubId = "hub-a", assistantId = "a1", startedAtIso = "2026-10-01T09:00:00Z", active = false, complete = true, revision = 10L))
        storage.save(LocalRecordingRecord(id = recHubA2, hubId = "hub-a", assistantId = "a2", startedAtIso = "2026-10-01T09:00:00Z", active = false, complete = true, revision = 10L))
        storage.save(LocalRecordingRecord(id = recHubB1, hubId = "hub-b", assistantId = "a1", startedAtIso = "2026-12-15T09:00:00Z", active = false, complete = true, revision = 10L))

        val repoA = FakeRecordingRepository(hubId = "hub-a").apply {
            reconcileResponse = RecordingSyncStateResponse(days = 14, audioDays = 14)
        }
        val repoB = FakeRecordingRepository(hubId = "hub-b").apply {
            // Hub B tries to advertise a 1-day retention AND a tombstone containing Hub A's recording ID!
            reconcileResponse = RecordingSyncStateResponse(
                days = 1,
                audioDays = 1,
                deleted = listOf(recHubA1, recHubA2),
            )
        }

        var activeRepo: KnowledgeRepository = repoB
        var activeAssistant = "a1"
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { activeRepo },
            assistantIdProvider = { activeAssistant },
        )

        // Syncing on (hub-b, a1): ONLY uploads recHubB1; NEVER uploads or deletes Hub A's recordings!
        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(listOf(recHubB1), repoB.putCalls.map { it.first })
        assertNotNull(storage.read(recHubA1))
        assertNotNull(storage.read(recHubA2))

        // Switch to (hub-a, a2): ONLY uploads recHubA2; never touches recHubA1 or recHubB1
        activeRepo = repoA
        activeAssistant = "a2"
        engine.onScopeChanged(RecordingScope("hub-a", "a2"))
        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(listOf(recHubA2), repoA.putCalls.map { it.first })
        assertTrue(repoB.deleteCalls.isEmpty())

        // Delete recHubA2 locally -> pending delete stays strictly inside (hub-a, a2), never sent to hub-b
        engine.deleteLocalAndRemote(recHubA2)
        activeRepo = repoB
        activeAssistant = "a1"
        engine.onScopeChanged(RecordingScope("hub-b", "a1"))
        assertTrue(engine.syncOnce(forceReconcile = true))
        assertTrue(repoB.deleteCalls.isEmpty())
    }

    @Test fun syncEngineUploadsMetadataAudioSegmentsSequentiallyAndFinalComplete() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-happy"))
        val id = "44444444-4444-4444-8444-444444444444"
        val dir = storage.recordingDir(id)
        File(dir, "seg-0000.m4a").writeBytes(byteArrayOf(1, 2, 3, 4))
        File(dir, "seg-0000.pcm").writeBytes(ByteArray(6400) { 1 })
        File(dir, "seg-0001.m4a").writeBytes(byteArrayOf(5, 6, 7, 8))
        File(dir, "seg-0001.pcm").writeBytes(ByteArray(6400) { 2 })

        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "test",
                assistantId = "",
                title = "Design Review",
                startedAtIso = "2026-12-15T10:00:00Z",
                endedAtIso = "2026-12-15T10:01:00Z",
                durationSeconds = 60.0,
                revision = 500L,
                transcriptionMode = RecordingTranscriptionMode.Hub,
                active = false,
                complete = true,
                segments = listOf(
                    LocalRecordingSegment(0, 0.0, 30.0, "seg-0000.m4a", "seg-0000.pcm", finalized = true),
                    LocalRecordingSegment(1, 30.0, 30.0, "seg-0001.m4a", "seg-0001.pcm", finalized = true),
                ),
            ),
        )

        val repo = FakeRecordingRepository()
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
        )

        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(2, repo.putCalls.size)
        assertFalse(repo.putCalls[0].second.complete)
        assertTrue(repo.putCalls[1].second.complete)
        assertTrue(repo.putCalls[1].second.revision > repo.putCalls[0].second.revision)
        assertEquals(listOf(0.0, 30.0), repo.audioCalls.map { it.second })

        val updated = storage.read(id)!!
        assertTrue(updated.segments.all { it.audioUploaded })
        assertFalse(File(dir, "seg-0000.pcm").exists())
        assertTrue(File(dir, "seg-0000.m4a").exists())
        assertEquals(RecordingSyncStatus.Synced, engine.snapshot.value.status)
    }

    @Test fun reconcileReturningIncompleteAtSameRevisionNeverBlocksFinalCompletePut() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-reconcile-complete"))
        val id = "45454545-4545-4545-8545-454545454545"
        val dir = storage.recordingDir(id)
        File(dir, "seg-0000.m4a").writeBytes(byteArrayOf(1, 2, 3, 4))
        File(dir, "seg-0000.pcm").writeBytes(ByteArray(3200) { 3 })

        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "test",
                assistantId = "",
                title = "Offline Ended Meeting",
                startedAtIso = "2026-12-15T10:00:00Z",
                endedAtIso = "2026-12-15T10:00:30Z",
                durationSeconds = 30.0,
                revision = 500L,
                transcriptionMode = RecordingTranscriptionMode.Hub,
                active = false,
                complete = true,
                segments = listOf(
                    LocalRecordingSegment(0, 0.0, 30.0, "seg-0000.m4a", "seg-0000.pcm", finalized = true),
                ),
            ),
        )

        val repo = FakeRecordingRepository().apply {
            // Fail audio upload once so pass 1 only registers initial PUT (complete=false)
            failAudioAttemptsRemaining = 1
        }
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
        )

        // Pass 1: initial PUT (complete=false), then audio fails transiently
        assertFalse(engine.syncOnce(forceReconcile = true))
        assertEquals(1, repo.putCalls.size)
        assertFalse(repo.putCalls[0].second.complete)

        // Now hub reconciliation reports revision=500 with complete=false!
        repo.reconcileResponse = RecordingSyncStateResponse(
            recordings = listOf(
                RecordingRemoteState(
                    id = id,
                    revision = 500L,
                    complete = false,
                    startedAt = "2026-12-15T10:00:00Z",
                ),
            ),
        )

        // Pass 2: reconcile runs, audio succeeds, and engine MUST send final PUT complete=true with revision >= 500
        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(1, repo.audioCalls.size)
        assertTrue("Final complete=true PUT must be sent after reconcile saw complete=false", repo.putCalls.any { it.second.complete })
        val finalPut = repo.putCalls.last().second
        assertTrue(finalPut.complete)
        assertTrue(finalPut.revision >= 500L)
    }

    @Test fun putStatusExpiredIsTerminalAndStopsAllRetries() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-expired"))
        val id = "46464646-4646-4646-8646-464646464646"
        val dir = storage.recordingDir(id)
        File(dir, "seg-0000.m4a").writeBytes(byteArrayOf(1, 2))
        File(dir, "seg-0000.pcm").writeBytes(ByteArray(3200) { 1 })
        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "test",
                assistantId = "",
                startedAtIso = "2026-10-01T09:00:00Z",
                durationSeconds = 30.0,
                revision = 100L,
                active = false,
                complete = true,
                segments = listOf(LocalRecordingSegment(0, 0.0, 30.0, "seg-0000.m4a", "seg-0000.pcm", finalized = true)),
            ),
        )

        val repo = FakeRecordingRepository().apply { putStatusOverride = RecordingPutStatus.Expired }
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
        )

        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(1, repo.putCalls.size)
        assertEquals(0, repo.audioCalls.size)
        assertFalse(File(dir, "seg-0000.pcm").exists())

        // Second sync must issue ZERO further PUTs for expired recording
        assertTrue(engine.syncOnce(forceReconcile = true))
        assertEquals(1, repo.putCalls.size)
    }

    @Test fun unknownPutStatusDoesNotMarkSyncedOrExpired() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-unknown-status"))
        val id = "48484848-4848-4848-8848-484848484848"
        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "test",
                assistantId = "",
                startedAtIso = "2026-12-15T10:00:00Z",
                durationSeconds = 12.0,
                revision = 10L,
                active = false,
                complete = true,
            ),
        )
        val repo = FakeRecordingRepository().apply { putStatusOverride = RecordingPutStatus.UNKNOWN }
        val engine = RecordingSyncEngine(storage = storage, scope = backgroundScope, repositoryProvider = { repo })

        assertFalse(engine.syncOnce(forceReconcile = true))
        val state = storage.readSyncState(RecordingScope("test", ""))
        assertFalse(id in state.syncedCompleteIds)
        assertFalse(id in state.expiredIds)
    }

    @Test fun backoffWaitIsInterruptedImmediatelyByManualRetryOrForeground() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-wakeup"))
        val id = "47474747-4747-4747-8747-474747474747"
        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "test",
                assistantId = "",
                startedAtIso = "2026-12-15T10:00:00Z",
                durationSeconds = 10.0,
                revision = 10L,
                active = false,
                complete = true,
            ),
        )

        val repo = FakeRecordingRepository().apply {
            putErrorForId[id] = IOException("temporary offline")
        }
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
            baseBackoffMillis = 60_000L,
            maxBackoffMillis = 600_000L,
        )

        engine.scheduleSync(manual = true)
        runCurrent()
        assertEquals(RecordingSyncStatus.WaitingRetry, engine.snapshot.value.status)

        // Network returns after only 1 second (well before the 60 s backoff!); manual retry wakes immediately
        repo.putErrorForId.clear()
        advanceTimeBy(1_000L)
        engine.scheduleSync(manual = true)
        runCurrent()
        assertEquals(RecordingSyncStatus.Synced, engine.snapshot.value.status)
        assertTrue(repo.putCalls.any { it.first == id && it.second.complete })
    }

    @Test fun syncEngineHandles410TombstoneAndKbDisabledReadOnlyPause() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-errors"))
        val goneId = "55555555-5555-4555-8555-555555555555"
        val keptId = "66666666-6666-4666-8666-666666666666"
        storage.save(LocalRecordingRecord(id = goneId, hubId = "test", assistantId = "", startedAtIso = "2026-12-15T10:10:00Z", active = false, complete = true, revision = 10L))
        storage.save(LocalRecordingRecord(id = keptId, hubId = "test", assistantId = "", startedAtIso = "2026-12-15T10:05:00Z", active = false, complete = true, revision = 20L))

        val repo = FakeRecordingRepository().apply {
            putErrorForId[goneId] = codedFailure(410, "recording_deleted")
            putErrorForId[keptId] = codedFailure(503, "kb_disabled")
        }
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
        )

        assertFalse(engine.syncOnce(forceReconcile = true))
        assertNull(storage.read(goneId))
        assertNotNull(storage.read(keptId))
        assertEquals(RecordingSyncStatus.Paused, engine.snapshot.value.status)
        assertEquals(RecordingSyncPauseReason.KbDisabled, engine.snapshot.value.pauseReason)

        repo.putErrorForId[keptId] = codedFailure(403, "kb_read_only")
        assertFalse(engine.syncOnce(forceReconcile = false))
        assertEquals(RecordingSyncPauseReason.KbReadOnly, engine.snapshot.value.pauseReason)
        assertNotNull(storage.read(keptId))
    }

    @Test fun syncEngineReconcilesHubDeletesUpdatesHubNameAndComputesBackoff() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-reconcile"))
        val deletedElsewhere = "77777777-7777-4777-8777-777777777777"
        val renamedOnHub = "88888888-8888-4888-8888-888888888888"
        storage.save(LocalRecordingRecord(id = deletedElsewhere, hubId = "test", assistantId = "", startedAtIso = "2026-12-15T09:00:00Z", active = false, complete = true, revision = 10L))
        storage.save(LocalRecordingRecord(id = renamedOnHub, hubId = "test", assistantId = "", startedAtIso = "2026-12-15T09:30:00Z", active = false, complete = true, revision = 15L))

        val repo = FakeRecordingRepository().apply {
            reconcileResponse = RecordingSyncStateResponse(
                days = 30,
                audioDays = 21,
                textDays = 0,
                recordings = listOf(
                    RecordingRemoteState(
                        id = renamedOnHub,
                        revision = 15L,
                        complete = true,
                        startedAt = "2026-12-15T09:30:00Z",
                        name = "Q4 Planning",
                        nameSource = RecordingNameSource.Model,
                    ),
                ),
                deleted = listOf(deletedElsewhere),
            )
        }
        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { repo },
        )

        assertTrue(engine.syncOnce(forceReconcile = true))
        assertNull(storage.read(deletedElsewhere))
        val updated = storage.read(renamedOnHub)!!
        assertEquals("Q4 Planning", updated.hubName)
        assertEquals(15L, updated.revision)
        assertEquals(21, engine.snapshot.value.audioRetentionDays)
        assertEquals(0, engine.snapshot.value.textRetentionDays)

        assertEquals(5_000L, engine.computeBackoffMillis(1))
        assertEquals(10_000L, engine.computeBackoffMillis(2))
        assertEquals(20_000L, engine.computeBackoffMillis(3))
        assertEquals(600_000L, engine.computeBackoffMillis(10))
    }

    @Test fun sameScopeReconnectWakesBackoffAndRespectsManualPauseSemantics() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-same-scope-backoff"))
        val id = "91919191-9191-4919-8919-919191919191"
        val scopeA = RecordingScope("hub-a", "a1")
        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "hub-a",
                assistantId = "a1",
                startedAtIso = "2026-12-15T10:00:00Z",
                durationSeconds = 20.0,
                revision = 10L,
                active = false,
                complete = true,
            ),
        )

        val repo1 = FakeRecordingRepository(hubId = "hub-a").apply {
            putErrorForId[id] = IOException("route down")
        }
        val repo2 = FakeRecordingRepository(hubId = "hub-a")
        var activeRepo: KnowledgeRepository = repo1

        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { activeRepo },
            assistantIdProvider = { "a1" },
            baseBackoffMillis = 60_000L,
            maxBackoffMillis = 600_000L,
        )

        engine.onConnectionUpdated(scopeA)
        runCurrent()
        assertEquals(RecordingSyncStatus.WaitingRetry, engine.snapshot.value.status)
        assertTrue(repo1.putCalls.isEmpty())

        // Only 1 second later (far earlier than the 60 s backoff), connection rebuilds a fresh repo for the same scope.
        advanceTimeBy(1_000L)
        activeRepo = repo2
        engine.onConnectionUpdated(scopeA)
        runCurrent()
        assertEquals(RecordingSyncStatus.Synced, engine.snapshot.value.status)
        assertTrue(repo2.putCalls.any { it.first == id && it.second.complete })

        // Same-scope non-manual reconnect must keep automaticRetryPaused intact when paused for a persistent reason.
        val pausedId = "92929292-9292-4929-8929-929292929292"
        storage.save(
            LocalRecordingRecord(
                id = pausedId,
                hubId = "hub-a",
                assistantId = "a1",
                startedAtIso = "2026-12-15T10:05:00Z",
                durationSeconds = 10.0,
                revision = 10L,
                active = false,
                complete = true,
            ),
        )
        repo2.putErrorForId[pausedId] = codedFailure(403, "kb_read_only")
        engine.scheduleSync(manual = true)
        runCurrent()
        assertEquals(RecordingSyncStatus.Paused, engine.snapshot.value.status)
        assertEquals(RecordingSyncPauseReason.KbReadOnly, engine.snapshot.value.pauseReason)

        val repo3 = FakeRecordingRepository(hubId = "hub-a")
        activeRepo = repo3
        engine.onConnectionUpdated(scopeA)
        runCurrent()
        assertEquals(RecordingSyncStatus.Paused, engine.snapshot.value.status)
        assertTrue(repo3.putCalls.isEmpty())
    }

    @Test fun sameScopeReconnectDuringInFlightPassRetriesImmediatelyWithoutBackoff() = runTest {
        val storage = RecordingStorage(temp.newFolder("sync-inflight-abort"))
        val id = "93939393-9393-4939-8939-939393939393"
        val scopeA = RecordingScope("hub-a", "a1")
        storage.save(
            LocalRecordingRecord(
                id = id,
                hubId = "hub-a",
                assistantId = "a1",
                startedAtIso = "2026-12-15T10:00:00Z",
                durationSeconds = 15.0,
                revision = 10L,
                active = false,
                complete = true,
            ),
        )

        val putEntered = CompletableDeferred<Unit>()
        val putRelease = CompletableDeferred<Unit>()
        val repo1 = FakeRecordingRepository(hubId = "hub-a").apply {
            onPutEnter = {
                putEntered.complete(Unit)
                putRelease.await()
            }
        }
        val repo2 = FakeRecordingRepository(hubId = "hub-a")
        var activeRepo: KnowledgeRepository = repo1

        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { activeRepo },
            assistantIdProvider = { "a1" },
            baseBackoffMillis = 60_000L,
            maxBackoffMillis = 600_000L,
        )

        engine.onConnectionUpdated(scopeA)
        runCurrent()
        assertTrue("repo1 putRecording should be suspended in flight", putEntered.isCompleted)

        // Replace repo1 with a new repo2 for the same scope while repo1 is still suspended in flight.
        activeRepo = repo2
        engine.onConnectionUpdated(scopeA)

        // Release repo1 -> isSameContext aborts the stale pass, and runLoop immediately retries on repo2 with zero backoff.
        putRelease.complete(Unit)
        runCurrent()
        assertEquals(0L, testScheduler.currentTime)
        assertEquals(RecordingSyncStatus.Synced, engine.snapshot.value.status)
        assertTrue(repo2.putCalls.any { it.first == id && it.second.complete })
    }

    @Test fun legacyGlobalSyncJsonMigratesPendingDeletesOnceIdempotentlyAndHandlesCorruptJson() = runTest {
        val rootDir = temp.newFolder("sync-legacy-migration")
        val storage = RecordingStorage(rootDir)
        val scopeA = RecordingScope("hub-a", "a1")
        val scopeB = RecordingScope("hub-b", "a1")
        val legacyFile = File(rootDir, "sync.json")

        // Pre-seed scoped state on scopeA to verify migration merges without overwriting existing fields.
        storage.saveSyncState(
            scopeA,
            RecordingSyncStoreState(
                syncedRevisions = mapOf("rec-existing" to 42L),
                syncedCompleteIds = setOf("rec-existing"),
                pendingDeletes = setOf("rec-existing-del"),
            ),
        )
        // Pre-seed legacy global recordings/sync.json with pendingDeletes.
        legacyFile.writeText(
            JsonCodec.encodeToString(
                RecordingSyncStoreState.serializer(),
                RecordingSyncStoreState(
                    syncedRevisions = mapOf("rec-legacy-stale" to 99L),
                    pendingDeletes = setOf("rec-legacy-1", "rec-existing-del"),
                ),
            ),
        )

        // Reading a blank hubId scope must NOT migrate or remove the legacy file.
        assertTrue(storage.readSyncState(RecordingScope("", "")).pendingDeletes.isEmpty())
        assertTrue(legacyFile.exists())

        val repoA = FakeRecordingRepository(hubId = "hub-a")
        val repoB = FakeRecordingRepository(hubId = "hub-b")
        var activeRepo: KnowledgeRepository = repoA

        val engine = RecordingSyncEngine(
            storage = storage,
            scope = backgroundScope,
            repositoryProvider = { activeRepo },
            assistantIdProvider = { "a1" },
        )

        // First valid scope migrates pendingDeletes, deletes legacy sync.json, preserves existing state, and issues DELETE.
        engine.onConnectionUpdated(scopeA)
        runCurrent()
        assertFalse("Legacy sync.json must be deleted after migration", legacyFile.exists())
        assertTrue(repoA.deleteCalls.containsAll(listOf("rec-legacy-1", "rec-existing-del")))
        assertEquals(2, repoA.deleteCalls.size)

        val afterA = storage.readSyncState(scopeA)
        assertEquals(42L, afterA.syncedRevisions["rec-existing"])
        assertTrue("rec-existing" in afterA.syncedCompleteIds)
        assertNull(afterA.syncedRevisions["rec-legacy-stale"])
        assertTrue(afterA.pendingDeletes.isEmpty())

        // Switching to a second scope must NOT re-migrate or send any legacy delete to hub-b.
        activeRepo = repoB
        engine.onConnectionUpdated(scopeB)
        runCurrent()
        assertTrue(repoB.deleteCalls.isEmpty())
        assertTrue(storage.readSyncState(scopeB).pendingDeletes.isEmpty())

        // Corrupt legacy sync.json must be cleaned up safely without crashing or clobbering existing scoped state.
        legacyFile.writeText("{not-valid-json")
        assertFalse(storage.migrateLegacySyncState(scopeA))
        assertFalse("Corrupt legacy sync.json should be removed", legacyFile.exists())
        val afterCorrupt = storage.readSyncState(scopeA)
        assertEquals(42L, afterCorrupt.syncedRevisions["rec-existing"])
        assertTrue("rec-existing" in afterCorrupt.syncedCompleteIds)
    }

    private fun codedFailure(statusCode: Int, errorCode: String): IOException =
        object : IOException("HTTP $statusCode $errorCode"), HubCodedFailure {
            override val status: Int = statusCode
            override val code: String = errorCode
        }
}

internal class FakeRecordingRepository(hubId: String = "test") : KnowledgeRepository {
    override val scope = HubScope(hubId, "gen-1")
    val putCalls = mutableListOf<Pair<String, RecordingUploadRequest>>()
    val audioCalls = mutableListOf<Triple<String, Double, ByteArray>>()
    val deleteCalls = mutableListOf<String>()
    val putErrorForId = mutableMapOf<String, Exception>()
    var putTranscriptionMode: RecordingTranscriptionMode = RecordingTranscriptionMode.Hub
    var putStatusOverride: RecordingPutStatus = RecordingPutStatus.Stored
    var hubStopNext: Boolean = false
    var failAudioAttemptsRemaining: Int = 0
    var reconcileResponse = RecordingSyncStateResponse()
    var onPutEnter: (suspend () -> Unit)? = null

    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
    override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(kind.wire, id, "data/$id")
    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()

    override suspend fun putRecording(id: String, upload: RecordingUploadRequest): RecordingPutResponse {
        onPutEnter?.invoke()
        putErrorForId[id]?.let { throw it }
        putCalls += id to upload
        return RecordingPutResponse(
            id = id,
            revision = upload.revision,
            status = putStatusOverride,
            transcription = putTranscriptionMode,
            stop = hubStopNext,
        )
    }

    override suspend fun putRecordingAudio(id: String, atSeconds: Double, pcm16Bytes: ByteArray): RecordingAudioPutResponse {
        if (failAudioAttemptsRemaining > 0) {
            failAudioAttemptsRemaining -= 1
            throw IOException("transient audio upload error")
        }
        audioCalls += Triple(id, atSeconds, pcm16Bytes)
        return RecordingAudioPutResponse(gaps = emptyList())
    }

    override suspend fun recordingStates(): RecordingSyncStateResponse = reconcileResponse

    override suspend fun deleteRecording(id: String): Boolean {
        deleteCalls += id
        return true
    }
}
