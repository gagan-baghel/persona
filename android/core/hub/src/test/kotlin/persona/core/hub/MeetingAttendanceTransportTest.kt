package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.MeetingAttendanceRole
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/** GET /api/v1/recordings/{id}/live?parts=room and PUT /api/v1/recordings/{id}/attendance (#28521). */
class MeetingAttendanceTransportTest {
    @Test fun liveMeetingRoomEncodesPathAndDecodesRoomAndLegacyShapes() = runBlocking {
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
                    """{"room":{"state":"ready","machine_id":"m1","session_id":"s1"},"attendance":"listener","can_speak":true,"revs":{"room":4},"extra":true}""",
                ),
            )

            val live = repository.liveMeetingRoom("rec 1/a#b")
            assertEquals(MeetingAttendanceRole.Listener, live.role)
            assertEquals(true, live.canSpeak)
            assertEquals(false, live.roomEnded)
            assertEquals(4L, live.roomRev)
            val request = server.takeRequest()
            assertEquals("GET", request.method)
            assertEquals("/api/v1/recordings/rec%201%2Fa%23b/live?parts=room", request.path)
            assertEquals("Bearer fixture-token", request.getHeader("Authorization"))

            // Legacy hub omitting can_speak, room, and revs decodes cleanly without failing.
            server.enqueue(MockResponse().setBody("""{"attendance":"off","revs":{}}"""))
            val legacy = repository.liveMeetingRoom("rec-2")
            assertEquals("off", legacy.attendance)
            assertNull(legacy.role)
            assertNull(legacy.canSpeak)
            assertNull(legacy.roomEnded)
            assertNull(legacy.roomRev)
            server.takeRequest()

            assertTrue(runCatching { repository.liveMeetingRoom("") }.exceptionOrNull() is IllegalArgumentException)
            assertTrue(runCatching { repository.liveMeetingRoom("..") }.exceptionOrNull() is IllegalArgumentException)
            assertEquals(2, server.requestCount)
        }
    }

    @Test fun setMeetingAttendanceSendsPutBodyAndParsesResponseAndErrors() = runBlocking {
        MockWebServer().use { server ->
            var current = true
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { current },
            )
            server.enqueue(
                MockResponse().setBody("""{"attendance":"participant","can_speak":true}"""),
            )

            val updated = repository.setMeetingAttendance("rec 1/x", MeetingAttendanceRole.Participant)
            assertEquals(MeetingAttendanceRole.Participant, updated.role)
            assertEquals(true, updated.canSpeak)
            val put = server.takeRequest()
            assertEquals("PUT", put.method)
            assertEquals("/api/v1/recordings/rec%201%2Fx/attendance", put.path)
            assertEquals("Bearer fixture-token", put.getHeader("Authorization"))
            assertEquals("""{"attendance":"participant"}""", put.body.readUtf8())

            // Switch back to listener
            server.enqueue(
                MockResponse().setBody("""{"attendance":"listener","can_speak":false,"speak_unavailable":"voice_outdated"}"""),
            )
            val listener = repository.setMeetingAttendance("rec-1", MeetingAttendanceRole.Listener)
            assertEquals(MeetingAttendanceRole.Listener, listener.role)
            assertEquals(false, listener.canSpeak)
            assertEquals("voice_outdated", listener.speakUnavailable)
            assertEquals("""{"attendance":"listener"}""", server.takeRequest().body.readUtf8())

            // Error mapping: 409 meeting_ended preserves status, code, and hub's message.
            server.enqueue(
                MockResponse().setResponseCode(409)
                    .setBody("""{"code":"meeting_ended","error":"The meeting has ended."}"""),
            )
            val conflict = runCatching {
                repository.setMeetingAttendance("rec-1", MeetingAttendanceRole.Participant)
            }.exceptionOrNull() as HubFailure
            assertEquals(409, conflict.status)
            assertEquals("meeting_ended", conflict.code)
            assertEquals("The meeting has ended.", conflict.message)
            server.takeRequest()

            // 403 kb_read_only maps to HubError.Server (not PairingExpired) and non-retryable.
            server.enqueue(
                MockResponse().setResponseCode(403)
                    .setBody("""{"code":"kb_read_only","error":"Knowledge base is read-only"}"""),
            )
            val readOnly = runCatching {
                repository.setMeetingAttendance("rec-1", MeetingAttendanceRole.Participant)
            }.exceptionOrNull() as HubFailure
            assertEquals(403, readOnly.status)
            assertEquals("kb_read_only", readOnly.code)
            assertEquals(HubError.Server, readOnly.kind)
            assertFalse(readOnly.retryable)
            server.takeRequest()

            // Retired pairing sends nothing.
            current = false
            assertTrue(
                runCatching { repository.setMeetingAttendance("rec-1", MeetingAttendanceRole.Participant) }
                    .exceptionOrNull() is CancellationException,
            )
            assertEquals(4, server.requestCount)
        }
    }

    @Test fun meetingAttendanceRespectsPinnedManagerContext() = runBlocking {
        try {
            AssistantManagerChoice.choose("hub", null, "assistant")
            MockWebServer().use { server ->
                val repository = HttpKnowledgeRepository(
                    HubScope("demo", "generation"),
                    server.url("/").toString(),
                    "fixture-token",
                    OkHttpClient(),
                    { true },
                )
                val pins = ManagerPins.of(listOf(listOf("kb"), listOf("recordings")), "m-work", "hub")!!

                server.enqueue(MockResponse().setBody("""{"attendance":"listener","can_speak":true}"""))
                withContext(pins) { repository.liveMeetingRoom("rec-9") }
                assertEquals("/api/v1/recordings/rec-9/live?parts=room&manager=m-work", server.takeRequest().path)

                server.enqueue(MockResponse().setBody("""{"attendance":"participant","can_speak":true}"""))
                withContext(pins) { repository.setMeetingAttendance("rec-9", MeetingAttendanceRole.Participant) }
                assertEquals("/api/v1/recordings/rec-9/attendance?manager=m-work", server.takeRequest().path)
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }
}
