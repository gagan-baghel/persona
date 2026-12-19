package persona.module.knowledge.recording

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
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
import persona.core.contracts.api.KnowledgeRepository
import persona.core.moduleapi.AudioBroker
import persona.core.moduleapi.AudioUse
import java.io.File
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class MeetingRecorderControllerTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun fullRecordingLifecycleAcquiresAudioFocusRotatesSegmentsAndStopsNonBlocking() = runTest {
        var nowMs = 1_765_800_000_000L
        val storage = RecordingStorage(temp.newFolder("ctrl-lifecycle"), nowMillis = { nowMs })
        val capture = FakeCaptureEngine()
        val broker = AudioBroker.withoutSystem()
        val repo = FakeRecordingRepository(hubId = "hub-main")
        var serviceStarted = 0
        var serviceStopped = 0
        val ioDisp = StandardTestDispatcher(testScheduler)

        val controller = MeetingRecorderController(
            storage = storage,
            captureEngine = capture,
            scope = backgroundScope,
            repositoryProvider = { repo },
            audioFocusProvider = { broker },
            assistantIdProvider = { "assistant-a" },
            ioDispatcher = ioDisp,
            nowMillis = { nowMs },
            uuidProvider = { "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" },
            startServiceCallback = { serviceStarted += 1 },
            stopServiceCallback = { serviceStopped += 1 },
        )

        assertTrue(controller.startRecording(languageTag = "en-US", defaultTitleFormat = { "Meeting · $it" }))
        assertEquals(MeetingRecordingPhase.Recording, controller.state.value.phase)
        assertEquals(1, serviceStarted)
        assertEquals("knowledge-ui" to AudioUse.Recording, broker.held)
        val savedStart = storage.read("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")!!
        assertEquals("hub-main", savedStart.hubId)
        assertEquals("assistant-a", savedStart.assistantId)

        // Emit segment 0 and add a bookmark
        nowMs += 30_000L
        capture.emitSegment(index = 0, startSeconds = 0.0, durationSeconds = 30.0)
        controller.addBookmark("Action")
        assertEquals(1, controller.state.value.finalizedSegmentCount)
        assertEquals(1, controller.state.value.bookmarkCount)

        // Stop recording -> immediately enters Finalizing without blocking caller; re-entrant stop is a no-op!
        nowMs += 12_000L
        capture.tailOnStop = LocalRecordingSegment(
            index = 1,
            startSeconds = 30.0,
            durationSeconds = 12.0,
            aacFileName = "seg-0001.m4a",
            pcmFileName = "seg-0001.pcm",
            finalized = true,
            sizeBytes = 6400L,
        )
        File(storage.recordingDir("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"), "seg-0001.pcm").writeBytes(ByteArray(6400))
        controller.stopRecording()
        assertEquals(MeetingRecordingPhase.Finalizing, controller.state.value.phase)
        assertEquals(0, capture.stopCalls) // did NOT block synchronously on caller thread!
        // Re-entrant stop while already Finalizing must be ignored
        controller.stopRecording()

        runCurrent()
        assertEquals(1, capture.stopCalls)
        assertEquals(MeetingRecordingPhase.Completed, controller.state.value.phase)
        assertEquals("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", controller.state.value.completedRecordingId)
        assertEquals(1, serviceStopped)
        assertNull(broker.held)
        assertTrue(controller.state.value.completedSynced)
        assertTrue(repo.putCalls.any { it.second.complete })
        assertEquals(listOf(0.0, 30.0), repo.audioCalls.map { it.second })

        // Switching scope hides completed banner from hub-main
        controller.onScopeChanged(RecordingScope("hub-other", "assistant-a"))
        assertEquals(MeetingRecordingPhase.Idle, controller.state.value.phase)
        assertNull(controller.state.value.completedRecordingId)
    }

    @Test fun offlineStartedRecordingClaimsAndUploadsOnHub1ReconnectWithoutLeakingToHub2() = runTest {
        var nowMs = 1_765_800_100_000L
        val storage = RecordingStorage(temp.newFolder("ctrl-offline-reconnect"), nowMillis = { nowMs })
        val capture = FakeCaptureEngine()
        var currentRepo: FakeRecordingRepository? = null
        val ioDisp = StandardTestDispatcher(testScheduler)
        val offlineId = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

        val controller = MeetingRecorderController(
            storage = storage,
            captureEngine = capture,
            scope = backgroundScope,
            repositoryProvider = { currentRepo },
            audioFocusProvider = { null },
            assistantIdProvider = { "assistant-a" },
            ioDispatcher = ioDisp,
            nowMillis = { nowMs },
            uuidProvider = { offlineId },
        )

        // 1. Start and finish a recording while completely offline (never connected yet -> hubId == "")
        assertTrue(controller.startRecording(languageTag = "en-US"))
        assertEquals("", storage.read(offlineId)!!.hubId)
        nowMs += 15_000L
        capture.emitSegment(index = 0, startSeconds = 0.0, durationSeconds = 15.0)
        controller.stopRecording()
        runCurrent()
        assertEquals(MeetingRecordingPhase.Completed, controller.state.value.phase)
        assertFalse(controller.state.value.completedSynced)
        assertTrue(controller.state.value.localPending.any { it.id == offlineId })

        // 2. Reconnect to hub-1 -> offline recording is claimed once onto (hub-1, assistant-a) and uploaded!
        val repoHub1 = FakeRecordingRepository(hubId = "hub-1")
        currentRepo = repoHub1
        controller.onScopeChanged(RecordingScope("hub-1", "assistant-a"))
        runCurrent()

        val claimed = storage.read(offlineId)!!
        assertEquals("hub-1", claimed.hubId)
        assertEquals("assistant-a", claimed.assistantId)
        assertTrue(repoHub1.putCalls.any { it.first == offlineId && it.second.complete })
        assertEquals(listOf(0.0), repoHub1.audioCalls.map { it.second })

        // 3. Switch to hub-2 -> already-owned hub-1 recording must NEVER upload to or be deleted/pruned by hub-2!
        val repoHub2 = FakeRecordingRepository(hubId = "hub-2")
        currentRepo = repoHub2
        controller.onScopeChanged(RecordingScope("hub-2", "assistant-a"))
        runCurrent()
        assertTrue(repoHub2.putCalls.isEmpty())
        assertTrue(repoHub2.audioCalls.isEmpty())
        assertTrue(repoHub2.deleteCalls.isEmpty())
        assertEquals("hub-1", storage.read(offlineId)!!.hubId)
    }

    @Test fun sameScopeConnectionUpdateResumesSyncImmediatelyAfterTransientFailure() = runTest {
        var nowMs = 1_765_800_200_000L
        val storage = RecordingStorage(temp.newFolder("ctrl-same-scope-reconnect"), nowMillis = { nowMs })
        val capture = FakeCaptureEngine()
        val recId = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
        val repo1 = FakeRecordingRepository(hubId = "hub-1").apply {
            putErrorForId[recId] = IOException("stale route")
        }
        val connectionFlow = MutableStateFlow<KnowledgeRepository?>(repo1)
        val ioDisp = StandardTestDispatcher(testScheduler)

        val controller = MeetingRecorderController(
            storage = storage,
            captureEngine = capture,
            scope = backgroundScope,
            repositoryProvider = { connectionFlow.value },
            audioFocusProvider = { null },
            assistantIdProvider = { "assistant-a" },
            ioDispatcher = ioDisp,
            nowMillis = { nowMs },
            uuidProvider = { recId },
        )

        val collectorJob = backgroundScope.launch {
            connectionFlow.collect { repo ->
                val nextScope = repo?.let { RecordingScope(it.scope.hubId, "assistant-a") }
                controller.onConnectionUpdated(nextScope)
            }
        }
        runCurrent()

        assertTrue(controller.startRecording(languageTag = "en-US"))
        nowMs += 10_000L
        capture.emitSegment(index = 0, startSeconds = 0.0, durationSeconds = 10.0)
        controller.stopRecording()
        runCurrent()

        assertEquals(MeetingRecordingPhase.Completed, controller.state.value.phase)
        assertFalse(controller.state.value.completedSynced)
        assertEquals(RecordingSyncStatus.WaitingRetry, controller.state.value.syncStatus)

        // Emit a new repository instance for the same (hub-1, assistant-a) scope before the 5 s backoff expires.
        advanceTimeBy(500L)
        val repo2 = FakeRecordingRepository(hubId = "hub-1")
        connectionFlow.value = repo2
        runCurrent()

        assertTrue(controller.state.value.completedSynced)
        assertEquals(RecordingSyncStatus.Synced, controller.state.value.syncStatus)
        assertTrue(controller.state.value.localPending.isEmpty())
        assertTrue(repo2.putCalls.any { it.first == recId && it.second.complete })
        assertEquals(listOf(0.0), repo2.audioCalls.map { it.second })
        collectorJob.cancel()
    }

    @Test fun audioFocusCollisionRefusesStartAndPreemptionStopsCleanly() = runTest {
        val storage = RecordingStorage(temp.newFolder("ctrl-focus"))
        val capture = FakeCaptureEngine()
        val broker = AudioBroker.withoutSystem()
        val controller = MeetingRecorderController(
            storage = storage,
            captureEngine = capture,
            scope = backgroundScope,
            repositoryProvider = { null },
            audioFocusProvider = { broker },
            ioDispatcher = StandardTestDispatcher(testScheduler),
        )

        val voiceGrant = broker.request("voice", AudioUse.Conversation) {}
        assertNotNull(voiceGrant)
        assertFalse(controller.startRecording())
        assertEquals(MeetingRecordingPhase.Idle, controller.state.value.phase)
        assertEquals(MeetingRecordingAlert.AudioFocusBusy, controller.state.value.alert)
        assertFalse(capture.started)

        voiceGrant!!.release()
        assertTrue(controller.startRecording())
        assertEquals(MeetingRecordingPhase.Recording, controller.state.value.phase)

        val callGrant = broker.request("call", AudioUse.Call) {}
        assertNotNull(callGrant)
        runCurrent()
        assertEquals(MeetingRecordingPhase.Completed, controller.state.value.phase)
        assertEquals(MeetingRecordingAlert.AudioFocusLost, controller.state.value.alert)
        callGrant!!.release()
    }

    @Test fun moduleOffRefusesStartWithoutOpeningMicrophone() = runTest {
        val storage = RecordingStorage(temp.newFolder("ctrl-modoff"))
        val capture = FakeCaptureEngine()
        val controller = MeetingRecorderController(
            storage = storage,
            captureEngine = capture,
            scope = backgroundScope,
            repositoryProvider = { null },
            audioFocusProvider = { null },
            ioDispatcher = StandardTestDispatcher(testScheduler),
        )

        assertFalse(controller.startRecording(recordingModuleEnabled = false))
        assertEquals(MeetingRecordingPhase.Idle, controller.state.value.phase)
        assertEquals(MeetingRecordingAlert.ModuleOff, controller.state.value.alert)
        assertFalse(capture.started)
    }

    @Test fun codecDrainGuardPreventsInfiniteLoopAndAsyncFinalizeFallsBackToPcm() {
        // 1) Stall poll limit triggers expiry
        val pollGuard = CodecDrainGuard(maxDurationNanos = Long.MAX_VALUE, maxStallPolls = 3, nanoTime = { 0L })
        assertTrue(pollGuard.noteNoProgress())
        assertTrue(pollGuard.noteNoProgress())
        assertFalse(pollGuard.noteNoProgress())
        assertTrue(pollGuard.isExpired())

        // 2) Wall-clock deadline triggers expiry even with progress
        var fakeNano = 0L
        val timeGuard = CodecDrainGuard(maxDurationNanos = 100L, maxStallPolls = 1000, nanoTime = { fakeNano })
        assertFalse(timeGuard.isExpired())
        fakeNano = 150L
        assertTrue(timeGuard.isExpired())

        // 3) Off-capture finalization falls back cleanly to PCM if AAC encoder fails or throws
        val dir = temp.newFolder("seg-fallback")
        val pcm = File(dir, "seg-0000.pcm").apply { writeBytes(ByteArray(3200) { 1 }) }
        val raw = RawPcmSegment(dir, 0, "seg-0000", 0.0, 1600L, pcm)
        val seg = AndroidSegmentedAudioRecorder.finalizeSegmentOffCaptureThread(raw) { _, _ ->
            throw IllegalStateException("codec stalled")
        }
        assertTrue(seg.finalized)
        assertEquals("seg-0000.pcm", seg.aacFileName)
        assertEquals("seg-0000.pcm", seg.pcmFileName)
        assertFalse(File(dir, "seg-0000.m4a.tmp").exists())
    }
}

private class FakeCaptureEngine : AudioCaptureEngine {
    var started = false
    var stopCalls = 0
    var tailOnStop: LocalRecordingSegment? = null
    private var outputDir: File? = null
    private var onSeg: ((LocalRecordingSegment) -> Unit)? = null

    override fun start(
        recordingId: String,
        outputDir: File,
        segmentDurationSeconds: () -> Int,
        onLevel: (Float) -> Unit,
        onSegmentFinalized: (LocalRecordingSegment) -> Unit,
        onError: (Throwable) -> Unit,
    ): Boolean {
        started = true
        this.outputDir = outputDir
        this.onSeg = onSegmentFinalized
        return true
    }

    fun emitSegment(index: Int, startSeconds: Double, durationSeconds: Double) {
        val dir = requireNotNull(outputDir)
        val aac = "seg-%04d.m4a".format(index)
        val pcm = "seg-%04d.pcm".format(index)
        File(dir, aac).writeBytes(byteArrayOf(1, 2, 3, 4))
        File(dir, pcm).writeBytes(ByteArray(3200) { 1 })
        onSeg?.invoke(
            LocalRecordingSegment(
                index = index,
                startSeconds = startSeconds,
                durationSeconds = durationSeconds,
                aacFileName = aac,
                pcmFileName = pcm,
                finalized = true,
                sizeBytes = 4L,
            ),
        )
    }

    override fun stop(): LocalRecordingSegment? {
        stopCalls += 1
        return tailOnStop
    }
}
