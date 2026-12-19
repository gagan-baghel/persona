package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.RecordingAttendance
import persona.core.contracts.api.RecordingBookmarkWire
import persona.core.contracts.api.RecordingCalendarHintWire
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingKind
import persona.core.contracts.api.RecordingMinutesState
import persona.core.contracts.api.RecordingNameSource
import persona.core.contracts.api.RecordingPutStatus
import persona.core.contracts.api.RecordingSegmentWire
import persona.core.contracts.api.RecordingSegmentsAppendRequest
import persona.core.contracts.api.RecordingStopState
import persona.core.contracts.api.RecordingTranscriptionMode
import persona.core.contracts.api.RecordingUploadRequest
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class RecordingSyncHttpTest {

    @Test fun putRecordingSendsFullMeetingPayloadEncodesIdAndSupportsManagerPin() = runBlocking {
        try {
            AssistantManagerChoice.choose("hub-1", null, "assistant")
            MockWebServer().use { server ->
                val repository = HttpKnowledgeRepository(
                    HubScope("demo", "generation"),
                    server.url("/").toString(),
                    "fixture-token",
                    OkHttpClient(),
                    { true },
                )
                val pins = ManagerPins.of(listOf(listOf("recordings")), "m-work", "hub-1")!!
                server.enqueue(
                    MockResponse().setBody(
                        """{"id":"rec-1","revision":1734220000100,"status":"stored","attendance":"off","transcription":"hub","name":"Weekly Sync","name_source":"calendar","stop":false}""",
                    ),
                )
                val upload = RecordingUploadRequest(
                    revision = 1734220000100L,
                    startedAt = "2026-12-15T09:00:00Z",
                    duration = 32.5,
                    language = "en-US",
                    device = RecordingDevice.Phone,
                    title = "Weekly Sync",
                    kind = RecordingKind.Meeting,
                    bookmarks = listOf(RecordingBookmarkWire(at = 12.0, label = "Decision")),
                    segments = listOf(RecordingSegmentWire(start = 0.0, end = 4.5, text = "Hello team")),
                    complete = false,
                    calendar = RecordingCalendarHintWire(title = "Weekly Sync", attendees = listOf("Ada"), location = "Room A"),
                    transcription = RecordingTranscriptionMode.Hub,
                )
                val answer = withContext(pins) { repository.putRecording("rec/1#id", upload) }
                assertEquals(RecordingPutStatus.Stored, answer.status)
                assertEquals(RecordingAttendance.Off, answer.attendance)
                assertEquals(RecordingTranscriptionMode.Hub, answer.transcription)
                assertEquals("Weekly Sync", answer.name)
                assertEquals(RecordingNameSource.Calendar, answer.nameSource)
                assertFalse(answer.stop)

                val request = server.takeRequest()
                assertEquals("PUT", request.method)
                assertEquals("/api/v1/recordings/rec%2F1%23id?manager=m-work", request.path)
                assertEquals("Bearer fixture-token", request.getHeader("Authorization"))
                val body = request.body.readUtf8()
                assertTrue(body.contains(""""kind":"meeting""""))
                assertTrue(body.contains(""""transcription":"hub""""))
                assertTrue(body.contains(""""revision":1734220000100"""))
                assertTrue(body.contains(""""device":"phone""""))
                assertTrue(body.contains(""""complete":false"""))
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test fun putRecordingAudioUploadsBinaryPcm16AndParsesGapsAndErrors() = runBlocking {
        MockWebServer().use { server ->
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { true },
            )
            val pcm = byteArrayOf(0x01, 0x02, 0x03, 0x04, 0x05, 0x06)
            server.enqueue(MockResponse().setBody("""{"gaps":[[30.0,60.0]]}"""))
            val res = repository.putRecordingAudio("11111111-1111-4111-8111-111111111111", 0.0001, pcm)
            assertEquals(listOf(listOf(30.0, 60.0)), res.gaps)

            val req = server.takeRequest()
            assertEquals("PUT", req.method)
            assertEquals("/api/v1/recordings/11111111-1111-4111-8111-111111111111/audio?at=0.0001", req.path)
            assertTrue(req.getHeader("Content-Type").orEmpty().startsWith("application/octet-stream"))
            assertArrayEquals(pcm, req.body.readByteArray())

            // 409 not_hub
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"not_hub","error":"not hub mode"}"""))
            val notHub = runCatching { repository.putRecordingAudio("rec-1", 30.0, pcm) }.exceptionOrNull() as HubFailure
            assertEquals(409, notHub.status)
            assertEquals("not_hub", notHub.code)

            // 410 recording_deleted
            server.enqueue(MockResponse().setResponseCode(410).setBody("""{"code":"recording_deleted","error":"deleted"}"""))
            val gone = runCatching { repository.putRecordingAudio("rec-1", 30.0, pcm) }.exceptionOrNull() as HubFailure
            assertEquals(410, gone.status)
            assertEquals("recording_deleted", gone.code)

            // 503 kb_disabled (non-retryable)
            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"code":"kb_disabled","error":"disabled"}"""))
            val disabled = runCatching { repository.putRecordingAudio("rec-1", 30.0, pcm) }.exceptionOrNull() as HubFailure
            assertEquals(503, disabled.status)
            assertEquals("kb_disabled", disabled.code)
            assertFalse(disabled.retryable)

            // Client-side validation rejects odd-length PCM and negative offsets before issuing requests
            val countBefore = server.requestCount
            try {
                repository.putRecordingAudio("rec-1", 0.0, byteArrayOf(1, 2, 3))
                fail("Expected odd PCM16 length to fail")
            } catch (_: IllegalArgumentException) {
            }
            try {
                repository.putRecordingAudio("rec-1", -1.0, pcm)
                fail("Expected negative audio offset to fail")
            } catch (_: IllegalArgumentException) {
            }
            assertEquals(countBefore, server.requestCount)
        }
    }

    @Test fun appendSegmentsReconcileDeleteStopAndMinutesFollowContract() = runBlocking {
        MockWebServer().use { server ->
            var current = true
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { current },
            )
            // POST /api/v1/recordings/{id}/segments
            server.enqueue(MockResponse().setBody("""{"id":"rec-day","revision":102,"next":2,"status":"stored"}"""))
            val appended = repository.appendRecordingSegments(
                "rec-day",
                RecordingSegmentsAppendRequest(
                    base = 100L,
                    revision = 102L,
                    from = 0,
                    segments = listOf(
                        RecordingSegmentWire(0.0, 5.0, "first"),
                        RecordingSegmentWire(5.0, 10.0, "second"),
                    ),
                    duration = 10.0,
                    complete = false,
                ),
            )
            assertEquals(2, appended.next)
            assertEquals(RecordingPutStatus.Stored, appended.status)
            val appendReq = server.takeRequest()
            assertEquals("POST", appendReq.method)
            assertEquals("/api/v1/recordings/rec-day/segments", appendReq.path)

            // 409 segments_gap on segments append
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"segments_gap","error":"gap","next":1}"""))
            val gap = runCatching {
                repository.appendRecordingSegments(
                    "rec-day",
                    RecordingSegmentsAppendRequest(base = 100L, revision = 103L, from = 5, segments = emptyList()),
                )
            }.exceptionOrNull() as HubFailure
            assertEquals(409, gap.status)
            assertEquals("segments_gap", gap.code)
            server.takeRequest()

            // GET /api/v1/recordings reconciliation
            server.enqueue(
                MockResponse().setBody(
                    """{"days":30,"audio_days":14,"text_days":0,"recordings":[{"id":"rec-1","revision":55,"complete":true,"started_at":"2026-12-15T08:00:00Z","minutes_state":"ready","name":"Standup","name_source":"model"}],"deleted":["rec-old"]}""",
                ),
            )
            val syncState = repository.recordingStates()
            assertEquals(14, syncState.effectiveAudioDays)
            assertEquals(0, syncState.effectiveTextDays)
            assertEquals(1, syncState.recordings.size)
            assertEquals(RecordingMinutesState.Ready, syncState.recordings.single().minutesState)
            assertEquals(RecordingNameSource.Model, syncState.recordings.single().nameSource)
            assertEquals(listOf("rec-old"), syncState.deleted)
            assertEquals("/api/v1/recordings", server.takeRequest().path)

            // DELETE /api/v1/recordings/{id}
            server.enqueue(MockResponse().setBody("""{"deleted":true}"""))
            assertTrue(repository.deleteRecording("rec-1"))
            val delReq = server.takeRequest()
            assertEquals("DELETE", delReq.method)
            assertEquals("/api/v1/recordings/rec-1", delReq.path)

            // POST /api/v1/recordings/{id}/stop
            server.enqueue(MockResponse().setBody("""{"state":"ended"}"""))
            assertEquals(RecordingStopState.Ended, repository.stopRecording("rec-1").state)
            val stopReq = server.takeRequest()
            assertEquals("POST", stopReq.method)
            assertEquals("/api/v1/recordings/rec-1/stop", stopReq.path)

            // POST /api/v1/recordings/{id}/minutes (202 Accepted)
            server.enqueue(MockResponse().setResponseCode(202).setBody("""{"state":"pending"}"""))
            repository.makeMinutes("rec-1")
            val minutesReq = server.takeRequest()
            assertEquals("POST", minutesReq.method)
            assertEquals("/api/v1/recordings/rec-1/minutes", minutesReq.path)

            // Retired pairing must cancel before issuing any request
            current = false
            try {
                repository.recordingStates()
                fail("Expected retired pairing to throw CancellationException")
            } catch (_: CancellationException) {
            }
        }
    }

    @Test fun unknownFutureWireEnumValuesDecodeCleanlyThroughHttpClient() = runBlocking {
        MockWebServer().use { server ->
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { true },
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"id":"rec-x","revision":7,"status":"future_status","attendance":"moderator","transcription":"neural_v3","name_source":"smart_rule"}""",
                ),
            )
            val put = repository.putRecording(
                "rec-x",
                RecordingUploadRequest(revision = 7L, startedAt = "2026-12-15T09:00:00Z", duration = 12.0, language = "en-US"),
            )
            assertEquals(RecordingPutStatus.UNKNOWN, put.status)
            assertEquals(RecordingAttendance.UNKNOWN, put.attendance)
            assertEquals(RecordingTranscriptionMode.UNKNOWN, put.transcription)
            assertEquals(RecordingNameSource.UNKNOWN, put.nameSource)

            server.enqueue(MockResponse().setBody("""{"state":"pausing_v2"}"""))
            assertEquals(RecordingStopState.UNKNOWN, repository.stopRecording("rec-x").state)
        }
    }

    @Test fun formatAudioOffsetAvoidsScientificNotation() {
        assertEquals("0", formatAudioOffset(0.0))
        assertEquals("30", formatAudioOffset(30.0))
        assertEquals("12.5", formatAudioOffset(12.5))
        assertEquals("0.0001", formatAudioOffset(0.0001))
    }
}
