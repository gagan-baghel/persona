package persona.android.ui

import java.lang.reflect.Method
import java.lang.reflect.Modifier
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.Health
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import persona.core.contracts.generated.*
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.HubRoute

class KnowledgeRouteTest {
    private val lan = HubRoute(Endpoint("https://hub.example.com:8443", "lan"), Health(ok = true))
    private val public = HubRoute(Endpoint("https://hub.example.net", "name"), Health(ok = true))

    @Test fun aReconnectKeepsTheLastRepositoryAndANewRouteBuildsAnother() = runTest(UnconfinedTestDispatcher()) {
        val route = MutableStateFlow<HubRoute?>(lan)
        val built = mutableListOf<String>()
        val job = launch { route.followingLastRoute { "repo:${it.endpoint.url}" }.toList(built) }
        route.value = null
        assertEquals(listOf("repo:https://hub.example.com:8443"), built)
        route.value = public
        assertEquals(listOf("repo:https://hub.example.com:8443", "repo:https://hub.example.net"), built)
        job.cancel()
    }

    @Test fun withoutARouteTheKeptRepositorySendsNothingAndFailsAsUnreachable() = runTest {
        val calls = mutableListOf<String>()
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList { calls += "list"; return KnowledgeList() }
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> { calls += "search"; return emptyList() }
            override suspend fun handOff(id: String, request: MeetingHandoffRequest): MeetingHandoff {
                calls += "handOff ${request.machineId}"
                return MeetingHandoff("h1", "2026-11-19T12:00:00Z", request.machineId, request.sessionId, state = "sent")
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }
        assertEquals(inner.scope, kept.scope)
        val failure = runCatching { kept.list(KnowledgeKind.entries.first()) }.exceptionOrNull()
        assertEquals(HubError.NoNetwork, (failure as HubFailure).kind)
        assertTrue(runCatching { kept.search("x") }.isFailure)
        assertEquals(emptyList<String>(), calls)
        route = true
        kept.list(KnowledgeKind.entries.first())
        val request = MeetingHandoffRequest("mac", "site", "Website redesign", "", false)
        route = false
        assertTrue(runCatching { kept.handOff("r1", request) }.isFailure)
        route = true
        kept.handOff("r1", request)
        assertEquals(listOf("list", "handOff mac"), calls)
    }

    @Test fun onlyWithRouteForwardsTopicsCurationAndFailsWithNoNetworkWhenOffline() = runTest {
        val calls = mutableListOf<String>()
        var curation = true
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun topicsCurationEnabled(): Boolean {
                calls += "get"
                return curation
            }
            override suspend fun setTopicsCurationEnabled(enabled: Boolean): Boolean {
                calls += "set:$enabled"
                curation = enabled
                return enabled
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }

        val getErr = runCatching { kept.topicsCurationEnabled() }.exceptionOrNull()
        assertTrue(getErr is HubFailure)
        assertEquals(HubError.NoNetwork, (getErr as HubFailure).kind)
        val setErr = runCatching { kept.setTopicsCurationEnabled(false) }.exceptionOrNull()
        assertTrue(setErr is HubFailure)
        assertEquals(HubError.NoNetwork, (setErr as HubFailure).kind)
        assertEquals(emptyList<String>(), calls)

        route = true
        assertTrue(kept.topicsCurationEnabled())
        assertFalse(kept.setTopicsCurationEnabled(false))
        assertFalse(kept.topicsCurationEnabled())
        assertTrue(kept.setTopicsCurationEnabled(true))
        assertEquals(listOf("get", "set:false", "get", "set:true"), calls)
    }

    @Test fun onlyWithRouteForwardsMeetingAttendanceAndFailsWithNoNetworkWhenOffline() = runTest {
        val calls = mutableListOf<String>()
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun liveMeetingRoom(id: String): MeetingLiveRoomState {
                calls += "live:$id"
                return MeetingLiveRoomState(attendance = "listener", canSpeak = true)
            }
            override suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole): MeetingLiveRoomState {
                calls += "set:$id:${role.wire}"
                return MeetingLiveRoomState(attendance = role.wire, canSpeak = true)
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }

        val liveErr = runCatching { kept.liveMeetingRoom("r1") }.exceptionOrNull() as HubFailure
        assertEquals(HubError.NoNetwork, liveErr.kind)
        val setErr = runCatching { kept.setMeetingAttendance("r1", MeetingAttendanceRole.Participant) }.exceptionOrNull() as HubFailure
        assertEquals(HubError.NoNetwork, setErr.kind)
        assertEquals(emptyList<String>(), calls)

        route = true
        val live = kept.liveMeetingRoom("r1")
        assertEquals(MeetingAttendanceRole.Listener, live.role)
        assertEquals(true, live.canSpeak)
        val updated = kept.setMeetingAttendance("r1", MeetingAttendanceRole.Participant)
        assertEquals(MeetingAttendanceRole.Participant, updated.role)
        assertEquals(listOf("live:r1", "set:r1:participant"), calls)
    }

    @Test fun onlyWithRouteForwardsLarkMeetingJoinStopAndRecordingsNowAndFailsWithNoNetworkWhenOffline() = runTest {
        val calls = mutableListOf<String>()
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun stopRecording(id: String): RecordingStopResponse {
                calls += "stop:$id"
                return RecordingStopResponse(RecordingStopState.Ended)
            }
            override suspend fun recordingsNow(): RecordingsNowResponse {
                calls += "now"
                return RecordingsNowResponse(
                    now = listOf(RecordingNowWire(id = "rec-bot", name = "Sync", device = RecordingDevice.Lark)),
                )
            }
            override suspend fun larkUpcomingMeetings(): LarkUpcomingMeetings {
                calls += "upcoming"
                return LarkUpcomingMeetings(calendar = LarkCalendarAccess.Ready, events = emptyList())
            }
            override suspend fun larkCalendarGrant(): LarkCalendarGrant {
                calls += "grant"
                return LarkCalendarGrant(link = "https://accounts.example.com/verify")
            }
            override suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest): LarkMeetingJoin {
                calls += "join:${request.meetingNo}"
                return LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-wait"),
                    state = LarkMeetingJoinState.Waiting,
                )
            }
            override suspend fun larkMeetingJoinStatus(recordingId: LarkJoinRecordingID): LarkMeetingJoin {
                calls += "status:${recordingId.raw}"
                return LarkMeetingJoin(
                    recordingId = recordingId,
                    state = LarkMeetingJoinState.Joined,
                )
            }
            override suspend fun configureFeishuMeetingPermissions(): FeishuMeetingConfigureResponse {
                calls += "configure"
                return FeishuMeetingConfigureResponse(ok = true)
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }
        val joinReq = LarkMeetingJoinRequest(meetingNo = "123456789")
        val recId = LarkJoinRecordingID("rec-wait")

        assertEquals(HubError.NoNetwork, (runCatching { kept.stopRecording("rec-wait") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.recordingsNow() }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.larkUpcomingMeetings() }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.larkCalendarGrant() }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.joinLarkMeeting(joinReq) }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.larkMeetingJoinStatus(recId) }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.configureFeishuMeetingPermissions() }.exceptionOrNull() as HubFailure).kind)
        assertEquals(emptyList<String>(), calls)

        route = true
        assertEquals(RecordingStopState.Ended, kept.stopRecording("rec-wait").state)
        assertEquals(RecordingDevice.Lark, kept.recordingsNow().now.single().device)
        assertEquals(LarkCalendarAccess.Ready, kept.larkUpcomingMeetings().calendar)
        assertEquals("https://accounts.example.com/verify", kept.larkCalendarGrant().link)
        assertEquals(LarkMeetingJoinState.Waiting, kept.joinLarkMeeting(joinReq).state)
        assertEquals(LarkMeetingJoinState.Joined, kept.larkMeetingJoinStatus(recId).state)
        assertTrue(kept.configureFeishuMeetingPermissions().ok)
        assertEquals(
            listOf("stop:rec-wait", "now", "upcoming", "grant", "join:123456789", "status:rec-wait", "configure"),
            calls,
        )
    }

    @Test fun onlyWithRouteForwardsMinutesAndRecordingApisAndFailsWithNoNetworkWhenOffline() = runTest {
        val calls = mutableListOf<String>()
        var receivedAudio: ByteArray? = null
        val expectedPut = RecordingPutResponse(
            id = "rec-42",
            revision = 3L,
            status = RecordingPutStatus.Stored,
            name = "Weekly sync",
        )
        val expectedAudio = RecordingAudioPutResponse(gaps = listOf(listOf(4.0, 8.5)))
        val expectedAppend = RecordingSegmentsAppendResponse(
            id = "rec-42",
            revision = 4L,
            next = 2,
            status = RecordingPutStatus.Stored,
        )
        val expectedStates = RecordingSyncStateResponse(
            days = 14,
            audioDays = 7,
            textDays = 30,
            recordings = listOf(RecordingRemoteState(id = "rec-42", revision = 4L, complete = true)),
            deleted = listOf("rec-old"),
        )
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun makeMinutes(id: String) {
                calls += "makeMinutes:$id"
            }
            override suspend fun addMinutesTodos(id: String, version: Int, actions: List<String>) {
                calls += "addMinutesTodos:$id:$version:${actions.joinToString(",")}"
            }
            override suspend fun putRecording(id: String, upload: RecordingUploadRequest): RecordingPutResponse {
                calls += "putRecording:$id:${upload.revision}:${upload.title}"
                return expectedPut
            }
            override suspend fun putRecordingAudio(id: String, atSeconds: Double, pcm16Bytes: ByteArray): RecordingAudioPutResponse {
                receivedAudio = pcm16Bytes.copyOf()
                calls += "putRecordingAudio:$id:$atSeconds:${pcm16Bytes.size}"
                return expectedAudio
            }
            override suspend fun appendRecordingSegments(
                id: String,
                append: RecordingSegmentsAppendRequest,
            ): RecordingSegmentsAppendResponse {
                calls += "appendRecordingSegments:$id:${append.base}:${append.revision}:${append.from}:${append.segments.size}"
                return expectedAppend
            }
            override suspend fun recordingStates(): RecordingSyncStateResponse {
                calls += "recordingStates"
                return expectedStates
            }
            override suspend fun deleteRecording(id: String): Boolean {
                calls += "deleteRecording:$id"
                return true
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }
        val upload = RecordingUploadRequest(
            revision = 3L,
            startedAt = "2026-12-15T10:00:00Z",
            duration = 12.5,
            language = "en",
            title = "Weekly sync",
        )
        val audioBytes = byteArrayOf(0x01, 0x02, 0x7F, -0x80)
        val append = RecordingSegmentsAppendRequest(
            base = 3L,
            revision = 4L,
            from = 1,
            segments = listOf(RecordingSegmentWire(start = 1.0, end = 2.5, text = "Hello")),
            duration = 12.5,
            complete = true,
        )

        assertEquals(HubError.NoNetwork, (runCatching { kept.makeMinutes("rec-42") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(
            HubError.NoNetwork,
            (runCatching { kept.addMinutesTodos("rec-42", 2, listOf("a1", "a2")) }.exceptionOrNull() as HubFailure).kind,
        )
        assertEquals(HubError.NoNetwork, (runCatching { kept.putRecording("rec-42", upload) }.exceptionOrNull() as HubFailure).kind)
        assertEquals(
            HubError.NoNetwork,
            (runCatching { kept.putRecordingAudio("rec-42", 1.5, audioBytes) }.exceptionOrNull() as HubFailure).kind,
        )
        assertEquals(
            HubError.NoNetwork,
            (runCatching { kept.appendRecordingSegments("rec-42", append) }.exceptionOrNull() as HubFailure).kind,
        )
        assertEquals(HubError.NoNetwork, (runCatching { kept.recordingStates() }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.deleteRecording("rec-42") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(emptyList<String>(), calls)
        assertNull(receivedAudio)

        route = true
        kept.makeMinutes("rec-42")
        kept.addMinutesTodos("rec-42", 2, listOf("a1", "a2"))
        assertEquals(expectedPut, kept.putRecording("rec-42", upload))
        assertEquals(expectedAudio, kept.putRecordingAudio("rec-42", 1.5, audioBytes))
        assertArrayEquals(audioBytes, receivedAudio)
        assertEquals(expectedAppend, kept.appendRecordingSegments("rec-42", append))
        assertEquals(expectedStates, kept.recordingStates())
        assertTrue(kept.deleteRecording("rec-42"))
        assertEquals(
            listOf(
                "makeMinutes:rec-42",
                "addMinutesTodos:rec-42:2:a1,a2",
                "putRecording:rec-42:3:Weekly sync",
                "putRecordingAudio:rec-42:1.5:4",
                "appendRecordingSegments:rec-42:3:4:1:1",
                "recordingStates",
                "deleteRecording:rec-42",
            ),
            calls,
        )
    }

    @Test fun onlyWithRouteForwardsDeepEditingAndLessonsAndFailsWithNoNetworkWhenOffline() = runTest {
        val calls = mutableListOf<String>()
        val lessonsList = ProjectLessonsList(
            enabled = true,
            lessons = listOf(ProjectLesson(id = "l1", kind = ProjectLessonKind.Improvement, text = "Check 360dp")),
        )
        val inner = object : KnowledgeRepository {
            override val scope = HubScope("hub1", "gen1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = error("unused")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?): KnowledgeDetailResponse {
                calls += "entryWithQuery:${kind.wire}:$id:$query"
                return KnowledgeDetailResponse(KnowledgeDetail(kind.wire, id, "data/${kind.wire}/$id"))
            }
            override suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): KnowledgeUpdateResponse {
                calls += "updateEntry:${kind.wire}:$id:${update.pinned}"
                return KnowledgeUpdateResponse(id = id)
            }
            override suspend fun projectLessons(projectId: String): ProjectLessonsList {
                calls += "projectLessons:$projectId"
                return lessonsList
            }
            override suspend fun editProjectLesson(projectId: String, lessonId: String, text: String): ProjectLessonMutationResult {
                calls += "editProjectLesson:$projectId:$lessonId:$text"
                return ProjectLessonMutationResult.Updated(lessonsList)
            }
            override suspend fun deleteProjectLesson(projectId: String, lessonId: String): ProjectLessonMutationResult {
                calls += "deleteProjectLesson:$projectId:$lessonId"
                return ProjectLessonMutationResult.Updated(ProjectLessonsList(enabled = true))
            }
        }
        var route = false
        val kept = OnlyWithRoute(inner) { route }

        assertEquals(HubError.NoNetwork, (runCatching { kept.entryWithQuery(KnowledgeKind.Projects, "w", "q") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.updateEntry(KnowledgeKind.Projects, "w", KnowledgeUpdate(pinned = "x")) }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.projectLessons("w") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.editProjectLesson("w", "l1", "next") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(HubError.NoNetwork, (runCatching { kept.deleteProjectLesson("w", "l1") }.exceptionOrNull() as HubFailure).kind)
        assertEquals(emptyList<String>(), calls)

        route = true
        assertEquals("w", kept.entryWithQuery(KnowledgeKind.Projects, "w", "q").detail.id)
        assertEquals("w", kept.updateEntry(KnowledgeKind.Projects, "w", KnowledgeUpdate(pinned = "fact")).id)
        assertEquals(lessonsList, kept.projectLessons("w"))
        assertEquals(ProjectLessonMutationResult.Updated(lessonsList), kept.editProjectLesson("w", "l1", "next"))
        assertTrue(kept.deleteProjectLesson("w", "l1").list.lessons.isEmpty())
        assertEquals(
            listOf(
                "entryWithQuery:projects:w:q",
                "updateEntry:projects:w:fact",
                "projectLessons:w",
                "editProjectLesson:w:l1:next",
                "deleteProjectLesson:w:l1",
            ),
            calls,
        )
    }

    @Test fun onlyWithRouteExplicitlyOverridesEveryKnowledgeRepositoryMethod() {
        val interfaceMethods = KnowledgeRepository::class.java.declaredMethods
            .filter { !it.isSynthetic && !Modifier.isStatic(it.modifiers) && '$' !in it.name }
            .map { it.signature() }
            .toSortedSet()
        val declaredOverrides = OnlyWithRoute::class.java.declaredMethods
            .filter { !it.isSynthetic && !Modifier.isStatic(it.modifiers) && '$' !in it.name }
            .map { it.signature() }
            .toSet()
        val missing = interfaceMethods - declaredOverrides
        assertEquals(
            "OnlyWithRoute must explicitly override every KnowledgeRepository method so defaults never leak in production",
            emptySet<String>(),
            missing,
        )
    }

    private fun Method.signature(): String =
        "$name(${parameterTypes.joinToString(",") { it.name }})"
}
