package persona.module.knowledge

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.MeetingLiveEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.DraftSnapshot
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeDetailResponse
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.MainConversationSender
import persona.core.contracts.api.MeetingAttendanceRole
import persona.core.contracts.api.MeetingLiveRoom
import persona.core.contracts.api.MeetingLiveRoomState
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.UiText
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@OptIn(ExperimentalCoroutinesApi::class)
class MeetingAttendanceTest {
    private val dispatcher = StandardTestDispatcher()

    @Before fun setUp() {
        Dispatchers.setMain(dispatcher)
    }

    @After fun tearDown() {
        Dispatchers.resetMain()
    }

    // ---- Pure state machine & RecordingFacts ----

    @Test fun switchOfferedOnlyWhileMeetingRunsAndBotCanSpeak() {
        val live = MeetingAttendanceState(hubRole = MeetingAttendanceRole.Listener, canSpeak = true)
        assertTrue(live.offersSwitch(recordingEnded = false, recordingWritable = true))
        assertFalse(live.offersSwitch(recordingEnded = true, recordingWritable = true))
        assertFalse(live.offersSwitch(recordingEnded = false, recordingWritable = false))
        assertFalse(live.copy(roomEnded = true).offersSwitch(recordingEnded = false))
        assertFalse(live.copy(canSpeak = false).offersSwitch(recordingEnded = false))
        assertFalse(MeetingAttendanceState().offersSwitch(recordingEnded = false))
    }

    @Test fun shownRolePrefersPendingThenHubThenFallback() {
        var state = MeetingAttendanceState()
        assertEquals(MeetingAttendanceRole.Listener, state.shown(MeetingAttendanceRole.Listener))
        assertNull(state.shown(null))
        state = state.copy(hubRole = MeetingAttendanceRole.Participant)
        assertEquals(MeetingAttendanceRole.Participant, state.shown(MeetingAttendanceRole.Listener))
        state = state.copy(pending = MeetingAttendanceRole.Listener)
        assertEquals(MeetingAttendanceRole.Listener, state.shown(MeetingAttendanceRole.Participant))
    }

    @Test fun recordingFactsReadsLarkDeviceAttendanceAndEndedFlags() {
        val running = RecordingFacts.of(
            buildJsonObject {
                put("device", "lark")
                put("attendance", " Listener ")
                put("complete", false)
            },
        )
        assertEquals(RecordingDevice.Lark, recordingDevice(running.device))
        assertEquals(MeetingAttendanceRole.Listener, running.attendance)
        assertFalse(running.ended)
        assertFalse(running.trimmed)

        // Meeting ended while still transcribing (complete=false, ended_at present).
        val transcribingAfterEnd = RecordingFacts.of(
            buildJsonObject {
                put("device", "lark")
                put("attendance", "participant")
                put("complete", false)
                put("ended_at", "2026-12-14T09:00:00Z")
            },
        )
        assertEquals(MeetingAttendanceRole.Participant, transcribingAfterEnd.attendance)
        assertTrue(transcribingAfterEnd.ended)

        // Complete or trimmed recording is read-only.
        val trimmed = RecordingFacts.of(
            buildJsonObject {
                put("complete", false)
                put("trimmed_at", "2026-12-14T10:00:00Z")
            },
            fallbackAttendance = "listener",
        )
        assertEquals(MeetingAttendanceRole.Listener, trimmed.attendance)
        assertTrue(trimmed.trimmed)

        // Non-speaking roles ("off", "notes") produce null attendance.
        val off = RecordingFacts.of(buildJsonObject { put("attendance", "off") })
        assertNull(off.attendance)
    }

    @Test fun staleReadCannotOverwritePendingOrSettledSwitch() {
        val initial = MeetingAttendanceState(hubRole = MeetingAttendanceRole.Listener, canSpeak = true)
        val epoch = initial.writes
        val (pending, started) = initial.begin(MeetingAttendanceRole.Participant, MeetingAttendanceRole.Listener)
        assertTrue(started)
        assertEquals(MeetingAttendanceRole.Participant, pending.shown(null))
        assertTrue(pending.busy)

        // Same-role or concurrent switch is ignored.
        assertFalse(pending.begin(MeetingAttendanceRole.Listener, MeetingAttendanceRole.Participant).second)
        assertFalse(initial.begin(MeetingAttendanceRole.Listener, MeetingAttendanceRole.Listener).second)

        // Stale read while switch is in flight is rejected.
        val (afterPendingRead, appliedPending) = pending.applyRead(
            MeetingLiveRoomState(attendance = "listener", canSpeak = true, revs = mapOf("room" to 2)),
            epoch = epoch,
        )
        assertFalse(appliedPending)
        assertEquals(MeetingAttendanceRole.Participant, afterPendingRead.shown(null))

        // Switch settles to Participant.
        val settled = pending.succeeded(MeetingLiveRoomState(attendance = "participant", canSpeak = true))
        assertEquals(MeetingAttendanceRole.Participant, settled.hubRole)
        assertFalse(settled.busy)

        // Late read started before the switch (epoch 0) is rejected after switch settled.
        val (afterLateRead, appliedLate) = settled.applyRead(
            MeetingLiveRoomState(attendance = "listener", canSpeak = true, revs = mapOf("room" to 2)),
            epoch = epoch,
        )
        assertFalse(appliedLate)
        assertEquals(MeetingAttendanceRole.Participant, afterLateRead.shown(null))

        // Fresh read started at the new epoch is accepted.
        val (afterFreshRead, appliedFresh) = settled.applyRead(
            MeetingLiveRoomState(attendance = "listener", canSpeak = true, revs = mapOf("room" to 3)),
            epoch = settled.writes,
        )
        assertTrue(appliedFresh)
        assertEquals(MeetingAttendanceRole.Listener, afterFreshRead.shown(null))
        assertEquals(3L, afterFreshRead.roomRev)
    }

    @Test fun wantsReadChecksRoomChangedAndStrictlyNewerRevision() {
        assertTrue(MeetingAttendanceState.wantsRead(listOf("room"), mapOf("room" to 4L), knownRoomRev = 3L))
        assertFalse(MeetingAttendanceState.wantsRead(listOf("room"), mapOf("room" to 3L), knownRoomRev = 3L))
        assertFalse(MeetingAttendanceState.wantsRead(listOf("room"), mapOf("room" to 2L), knownRoomRev = 3L))
        assertTrue(MeetingAttendanceState.wantsRead(listOf("room"), emptyMap(), knownRoomRev = 3L))
        assertTrue(MeetingAttendanceState.wantsRead(listOf("room"), mapOf("room" to 1L), knownRoomRev = null))
        assertFalse(MeetingAttendanceState.wantsRead(listOf("topics"), mapOf("room" to 9L), knownRoomRev = 1L))
    }

    // ---- ViewModel integration tests ----

    @Test fun optimisticSwitchSettlesAndFailedSwitchRollsBackWithInlineReason() = runTest(dispatcher) {
        val putGate = CompletableDeferred<MeetingLiveRoomState>()
        val repo = FakeAttendanceRepo(
            liveHandler = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
            putHandler = { putGate.await() },
        )
        val connection = FakeAttendanceConnection(repo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()

        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)
        assertTrue(model.meetingAttendance.value.offersSwitch(recordingEnded = false))

        // Tap Participant: immediately optimistic while PUT awaits response.
        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.shown(MeetingAttendanceRole.Listener))
        assertTrue(model.meetingAttendance.value.busy)

        putGate.complete(MeetingLiveRoomState(attendance = "participant", canSpeak = true))
        advanceUntilIdle()
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)
        assertFalse(model.meetingAttendance.value.busy)
        assertNull(model.meetingAttendance.value.problem)

        // Next switch fails with 409 from hub: rolls back to Participant and records hub's reason.
        repo.putHandler = {
            throw HubFailure(HubError.Server, message = "The meeting has ended.", status = 409, code = "meeting_ended")
        }
        model.setMeetingAttendance(MeetingAttendanceRole.Listener)
        advanceUntilIdle()
        val failed = model.meetingAttendance.value
        assertEquals(MeetingAttendanceRole.Participant, failed.shown(MeetingAttendanceRole.Listener))
        assertFalse(failed.busy)
        val problem = failed.problem as UiText.Res
        assertEquals(R.string.knowledge_ui_attendance_failed, problem.id)
        val reason = problem.args.single() as UiText.Plain
        assertEquals("The meeting has ended.", reason.text)

        // Subsequent successful switch clears the previous error.
        repo.putHandler = { MeetingLiveRoomState(attendance = "listener", canSpeak = true) }
        model.setMeetingAttendance(MeetingAttendanceRole.Listener)
        advanceUntilIdle()
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)
        assertNull(model.meetingAttendance.value.problem)
    }

    @Test fun slowReadStartedBeforeSwitchDoesNotRevertRoleAndReReadsAfterSwitch() = runTest(dispatcher) {
        val slowRead = CompletableDeferred<MeetingLiveRoomState>()
        var readCount = 0
        val repo = FakeAttendanceRepo(
            liveHandler = {
                readCount++
                when (readCount) {
                    1 -> MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1))
                    2 -> slowRead.await()
                    else -> MeetingLiveRoomState(attendance = "participant", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 2))
                }
            },
            putHandler = { MeetingLiveRoomState(attendance = "participant", canSpeak = true) },
        )
        val connection = FakeAttendanceConnection(repo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()
        assertEquals(1, readCount)

        // Start a refresh read (epoch 0), then switch to Participant before that read returns.
        model.refreshMeetingAttendance()
        advanceUntilIdle()
        assertEquals(2, readCount)

        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        advanceUntilIdle()
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)

        // Now the stale read started before the switch completes with old role "listener".
        slowRead.complete(MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)))
        advanceUntilIdle()

        // Must NOT revert to Listener, and triggers fresh read #3 under the new epoch.
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.shown(MeetingAttendanceRole.Listener))
        assertEquals(3, readCount)
    }

    @Test fun meetingLiveEventReconnectAndForegroundResumeRefreshAttendance() = runTest(dispatcher) {
        var response = MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 3))
        var reads = 0
        val repo = FakeAttendanceRepo(
            liveHandler = {
                reads++
                response
            },
        )
        val connection = FakeAttendanceConnection(repo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()
        assertEquals(1, reads)
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)

        // Unrelated event, stale room rev, or other recording are ignored.
        connection.events.emit(MeetingLiveEvent("rec-1", changed = listOf("topics"), revs = mapOf("topics" to 9)))
        connection.events.emit(MeetingLiveEvent("rec-1", changed = listOf("room"), revs = mapOf("room" to 3)))
        connection.events.emit(MeetingLiveEvent("other-rec", changed = listOf("room"), revs = mapOf("room" to 9)))
        advanceUntilIdle()
        assertEquals(1, reads)

        // Newer room revision (e.g. switched from Feishu card) triggers refresh.
        response = MeetingLiveRoomState(attendance = "participant", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 4))
        connection.events.emit(MeetingLiveEvent("rec-1", changed = listOf("room"), revs = mapOf("room" to 4)))
        advanceUntilIdle()
        assertEquals(2, reads)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)

        // WebSocket reconnect (Hello) refreshes attendance.
        response = MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 5))
        connection.events.emit(Hello(protocol = 1))
        advanceUntilIdle()
        assertEquals(3, reads)
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)

        // Foreground resume refreshes attendance (e.g. meeting ended while app was backgrounded).
        response = MeetingLiveRoomState(attendance = "listener", canSpeak = false, room = MeetingLiveRoom("ended"), revs = mapOf("room" to 6))
        model.onForegroundResume()
        advanceUntilIdle()
        assertEquals(4, reads)
        assertFalse(model.meetingAttendance.value.offersSwitch(recordingEnded = false))
        assertNotNull(model.meetingAttendance.value.hubRole)
    }

    @Test fun cancelPendingClearsInFlightSwitchAndUnsupportedWhileKeepingConfirmedState() {
        val (inFlight, started) = MeetingAttendanceState(
            hubRole = MeetingAttendanceRole.Listener,
            canSpeak = true,
            roomRev = 2L,
            unsupported = true,
        ).begin(MeetingAttendanceRole.Participant, MeetingAttendanceRole.Listener)
        assertTrue(started)
        assertTrue(inFlight.busy)

        val cleared = inFlight.cancelPending()
        assertNull(cleared.pending)
        assertFalse(cleared.busy)
        assertFalse(cleared.unsupported)
        assertEquals(MeetingAttendanceRole.Listener, cleared.hubRole)
        assertTrue(cleared.canSpeak)
        assertEquals(2L, cleared.roomRev)
        assertEquals(inFlight.writes, cleared.writes)

        // Fresh read started after cancelPending() applies cleanly.
        val (afterRead, applied) = cleared.applyRead(
            MeetingLiveRoomState(attendance = "participant", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 3L)),
            epoch = cleared.writes,
        )
        assertTrue(applied)
        assertEquals(MeetingAttendanceRole.Participant, afterRead.hubRole)
        assertEquals(3L, afterRead.roomRev)
    }

    @Test fun sameScopeReconnectCancelsInFlightSwitchAppliesFreshLiveReadAndAllowsNewSwitch() = runTest(dispatcher) {
        val putGate = CompletableDeferred<MeetingLiveRoomState>()
        var oldPutCancelled = false
        val firstRepo = FakeAttendanceRepo(
            liveHandler = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
            putHandler = {
                try {
                    putGate.await()
                } catch (cancelled: CancellationException) {
                    oldPutCancelled = true
                    throw cancelled
                }
            },
        )
        val connection = FakeAttendanceConnection(firstRepo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)

        // Start a switch on firstRepo and keep PUT in flight.
        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        advanceUntilIdle()
        assertTrue(model.meetingAttendance.value.busy)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.pending)

        // Emit a new repository instance with the SAME HubScope (simulating route reconnect).
        var secondReads = 0
        val secondPuts = mutableListOf<MeetingAttendanceRole>()
        val secondRepo = FakeAttendanceRepo(
            liveHandler = {
                secondReads++
                MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 2))
            },
            putHandler = { role ->
                secondPuts += role
                MeetingLiveRoomState(attendance = role.wire, canSpeak = true)
            },
        )
        assertEquals(firstRepo.scope, secondRepo.scope)
        connection.current.value = secondRepo
        advanceUntilIdle()

        // Old PUT cancelled, pending cleared, fresh live?parts=room read applied from secondRepo.
        assertTrue(oldPutCancelled)
        assertFalse(model.meetingAttendance.value.busy)
        assertNull(model.meetingAttendance.value.pending)
        assertEquals(1, secondReads)
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)
        assertEquals(2L, model.meetingAttendance.value.roomRev)

        // Subsequent switch on secondRepo succeeds cleanly.
        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        advanceUntilIdle()
        assertEquals(listOf(MeetingAttendanceRole.Participant), secondPuts)
        assertFalse(model.meetingAttendance.value.busy)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)
    }

    @Test fun sameScopeReconnectClearsUnsupportedAndReadsLiveRoomAgain() = runTest(dispatcher) {
        val olderRepo = FakeAttendanceRepo(
            liveHandler = { throw UnsupportedOperationException("not supported") },
        )
        val connection = FakeAttendanceConnection(olderRepo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()
        assertTrue(model.meetingAttendance.value.unsupported)
        assertFalse(model.meetingAttendance.value.canSpeak)

        // Reconnect on the same pairing scope to a hub/repository that now supports live room reads.
        val upgradedRepo = FakeAttendanceRepo(
            liveHandler = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
        )
        assertEquals(olderRepo.scope, upgradedRepo.scope)
        connection.current.value = upgradedRepo
        advanceUntilIdle()

        assertFalse(model.meetingAttendance.value.unsupported)
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.hubRole)
        assertTrue(model.meetingAttendance.value.canSpeak)
        assertTrue(model.meetingAttendance.value.offersSwitch(recordingEnded = false))
    }

    @Test fun cancelledSwitchOnSameRepositoryClearsPendingWithoutLockingControl() = runTest(dispatcher) {
        var cancelOnce = true
        val repo = FakeAttendanceRepo(
            liveHandler = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
            putHandler = { role ->
                if (cancelOnce) {
                    cancelOnce = false
                    throw CancellationException("Pairing changed")
                }
                MeetingLiveRoomState(attendance = role.wire, canSpeak = true)
            },
        )
        val connection = FakeAttendanceConnection(repo)
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-1", connection, AttendanceNoSender)
        advanceUntilIdle()

        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        advanceUntilIdle()
        assertFalse(model.meetingAttendance.value.busy)
        assertNull(model.meetingAttendance.value.pending)
        assertEquals(MeetingAttendanceRole.Listener, model.meetingAttendance.value.shown(MeetingAttendanceRole.Listener))

        // Control remains interactive for a retry.
        model.setMeetingAttendance(MeetingAttendanceRole.Participant)
        advanceUntilIdle()
        assertFalse(model.meetingAttendance.value.busy)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)
    }
}

private object AttendanceNoSender : MainConversationSender {
    override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
    override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
}

private class FakeAttendanceConnection(repo: KnowledgeRepository) : KnowledgeConnection {
    override val current = MutableStateFlow<KnowledgeRepository?>(repo)
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
}

private class FakeAttendanceRepo(
    var liveHandler: suspend () -> MeetingLiveRoomState = { MeetingLiveRoomState() },
    var putHandler: suspend (MeetingAttendanceRole) -> MeetingLiveRoomState = { MeetingLiveRoomState(attendance = it.wire, canSpeak = true) },
) : KnowledgeRepository {
    override val scope = HubScope("hub", "gen")
    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
    override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(
        kind = KnowledgeKind.Recordings.wire,
        id = id,
        path = "recordings/$id",
        meta = buildJsonObject {
            put("title", "Weekly Sync")
            put("device", "lark")
            put("attendance", "listener")
            put("complete", false)
            put("started_at", "2026-12-14T09:00:00Z")
        },
    )
    override suspend fun entry(kind: KnowledgeKind, id: String) = KnowledgeDetailResponse(detail(kind, id))
    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
    override suspend fun liveMeetingRoom(id: String): MeetingLiveRoomState = liveHandler()
    override suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole): MeetingLiveRoomState = putHandler(role)
}
