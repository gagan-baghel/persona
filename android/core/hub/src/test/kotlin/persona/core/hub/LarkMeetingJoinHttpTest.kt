package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.util.concurrent.TimeUnit
import persona.core.contracts.HubScope
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingStopState
import persona.core.contracts.generated.LarkCalendarAccess
import persona.core.contracts.generated.LarkCalendarEventID
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinReason
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkMeetingJoinState
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class LarkMeetingJoinHttpTest {

    @Test fun fourLarkRoutesStopNowAndConfigureFollowWireContract() = runBlocking {
        MockWebServer().use { server ->
            var current = true
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { current },
            )

            // 1) GET /api/v1/meetings/lark/upcoming
            server.enqueue(
                MockResponse().setBody(
                    """{"calendar":"ready","events":[{"event_id":"ev-1","title":"Weekly sync","start":"2026-12-15T08:00:00Z","end":"2026-12-15T09:00:00Z","meeting_no":"123456789","is_organizer":false,"organizer_name":"Alex Doe","in_progress":true,"private":false}]}""",
                ),
            )
            val upcoming = repository.larkUpcomingMeetings()
            assertEquals(LarkCalendarAccess.Ready, upcoming.calendar)
            assertEquals(1, upcoming.events.size)
            assertEquals(LarkCalendarEventID("ev-1"), upcoming.events[0].eventId)
            assertEquals("Alex Doe", upcoming.events[0].organizerName)
            assertTrue(upcoming.events[0].inProgress)
            val upReq = server.takeRequest()
            assertEquals("GET", upReq.method)
            assertEquals("/api/v1/meetings/lark/upcoming", upReq.path)
            assertEquals("Bearer fixture-token", upReq.getHeader("Authorization"))

            // 2) POST /api/v1/meetings/lark/calendar-grant
            server.enqueue(
                MockResponse().setBody("""{"link":"https://accounts.example.com/oauth/v1/device/verify?user_code=ABCD"}"""),
            )
            val grant = repository.larkCalendarGrant()
            assertEquals("https://accounts.example.com/oauth/v1/device/verify?user_code=ABCD", grant.link)
            val grantReq = server.takeRequest()
            assertEquals("POST", grantReq.method)
            assertEquals("/api/v1/meetings/lark/calendar-grant", grantReq.path)

            // 3) POST /api/v1/meetings/lark/join
            server.enqueue(
                MockResponse().setBody(
                    """{"recording_id":"rec-wait","state":"waiting","reason":"not_started","message":"The meeting hasn't started.","give_up_at":"2026-12-15T10:00:00Z"}""",
                ),
            )
            val joined = repository.joinLarkMeeting(
                LarkMeetingJoinRequest(
                    meetingNo = "123 456 789",
                    password = "2468",
                    eventId = LarkCalendarEventID("ev-1"),
                ),
            )
            assertEquals(LarkJoinRecordingID("rec-wait"), joined.recordingId)
            assertEquals(LarkMeetingJoinState.Waiting, joined.state)
            assertEquals(LarkMeetingJoinReason.NotStarted, joined.reason)
            val joinReq = server.takeRequest()
            assertEquals("POST", joinReq.method)
            assertEquals("/api/v1/meetings/lark/join", joinReq.path)
            val joinBody = joinReq.body.readUtf8()
            assertTrue(joinBody.contains(""""meeting_no":"123 456 789""""))
            assertTrue(joinBody.contains(""""password":"2468""""))
            assertTrue(joinBody.contains(""""event_id":"ev-1""""))

            // 4) GET /api/v1/meetings/lark/join/{recording_id}
            server.enqueue(
                MockResponse().setBody("""{"recording_id":"rec-wait","state":"joined"}"""),
            )
            val status = repository.larkMeetingJoinStatus(LarkJoinRecordingID("rec-wait"))
            assertEquals(LarkMeetingJoinState.Joined, status.state)
            assertEquals(LarkJoinRecordingID("rec-wait"), status.recordingId)
            val pollReq = server.takeRequest()
            assertEquals("GET", pollReq.method)
            assertEquals("/api/v1/meetings/lark/join/rec-wait", pollReq.path)

            // 5) POST /api/v1/recordings/{recording_id}/stop
            server.enqueue(MockResponse().setBody("""{"state":"ended"}"""))
            val stopped = repository.stopRecording("rec-wait")
            assertEquals(RecordingStopState.Ended, stopped.state)
            val stopReq = server.takeRequest()
            assertEquals("POST", stopReq.method)
            assertEquals("/api/v1/recordings/rec-wait/stop", stopReq.path)

            // 6) GET /api/v1/recordings?now=1
            server.enqueue(
                MockResponse().setBody(
                    """{"now":[{"id":"rec-bot","name":"Design Review","device":"lark","started_at":"2026-12-15T08:00:00Z"}]}""",
                ),
            )
            val now = repository.recordingsNow()
            assertEquals(1, now.now.size)
            assertEquals(RecordingDevice.Lark, now.now[0].device)
            assertEquals("Design Review", now.now[0].name)
            val nowReq = server.takeRequest()
            assertEquals("GET", nowReq.method)
            assertEquals("/api/v1/recordings?now=1", nowReq.path)

            // 7) POST /api/v1/bots/feishu/meetings/configure
            server.enqueue(
                MockResponse().setBody(
                    """{"ok":false,"configured":false,"published":false,"reason":"Apply scopes","apply_url":"https://open.example.com/apply"}""",
                ),
            )
            val cfg = repository.configureFeishuMeetingPermissions()
            assertFalse(cfg.ok)
            assertEquals("https://open.example.com/apply", cfg.applyUrl)
            val cfgReq = server.takeRequest()
            assertEquals("POST", cfgReq.method)
            assertEquals("/api/v1/bots/feishu/meetings/configure", cfgReq.path)

            // Reject invalid path segment before hitting network
            val countBefore = server.requestCount
            try {
                repository.larkMeetingJoinStatus(LarkJoinRecordingID(".."))
                fail("Expected invalid recording id to fail")
            } catch (_: IllegalArgumentException) {
            }
            assertEquals(countBefore, server.requestCount)

            // Retired pairing throws CancellationException before hitting network
            current = false
            try {
                repository.larkUpcomingMeetings()
                fail("Expected retired pairing to throw CancellationException")
            } catch (_: CancellationException) {
            }
            assertEquals(countBefore, server.requestCount)
        }
    }

    @Test fun refusals400InvalidMeetingNo403Forbidden409Off404And503DecodeErrorBody() = runBlocking {
        MockWebServer().use { server ->
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                OkHttpClient(),
                { true },
            )

            // 400 invalid_meeting_no
            server.enqueue(
                MockResponse().setResponseCode(400)
                    .setBody("""{"error":"Enter the 9-digit meeting number, or paste the meeting link.","code":"invalid_meeting_no"}"""),
            )
            val invalid = runCatching { repository.joinLarkMeeting(LarkMeetingJoinRequest(meetingNo = "nope")) }.exceptionOrNull() as? HubFailure
            assertNotNull(invalid)
            assertEquals(400, invalid!!.status)
            assertEquals("invalid_meeting_no", invalid.code)
            assertEquals("Enter the 9-digit meeting number, or paste the meeting link.", invalid.message)
            assertTrue(invalid.rawBody.orEmpty().contains("invalid_meeting_no"))

            // 403 forbidden (coded 403 must NOT revoke pairing)
            server.enqueue(
                MockResponse().setResponseCode(403)
                    .setBody("""{"error":"Only your own signed-in devices can send Persona into a meeting.","code":"forbidden"}"""),
            )
            val forbidden = runCatching { repository.larkUpcomingMeetings() }.exceptionOrNull() as? HubFailure
            assertNotNull(forbidden)
            assertEquals(403, forbidden!!.status)
            assertEquals("forbidden", forbidden.code)
            assertEquals(HubError.Server, forbidden.kind)

            // 409 lark_meeting_join_off
            server.enqueue(
                MockResponse().setResponseCode(409)
                    .setBody("""{"error":"Persona can't join Feishu meetings on this server now.","code":"lark_meeting_join_off"}"""),
            )
            val off = runCatching { repository.joinLarkMeeting(LarkMeetingJoinRequest(meetingNo = "123456789")) }.exceptionOrNull() as? HubFailure
            assertNotNull(off)
            assertEquals(409, off!!.status)
            assertEquals("lark_meeting_join_off", off.code)

            // 404 join_not_found
            server.enqueue(
                MockResponse().setResponseCode(404)
                    .setBody("""{"error":"Join not found","code":"join_not_found"}"""),
            )
            val missing = runCatching { repository.larkMeetingJoinStatus(LarkJoinRecordingID("rec-gone")) }.exceptionOrNull() as? HubFailure
            assertNotNull(missing)
            assertEquals(404, missing!!.status)
            assertEquals("join_not_found", missing.code)

            // 503 lark_calendar_grant_unavailable
            server.enqueue(
                MockResponse().setResponseCode(503)
                    .setBody("""{"error":"Calendar authorization is not available here.","code":"lark_calendar_grant_unavailable"}"""),
            )
            val grantOff = runCatching { repository.larkCalendarGrant() }.exceptionOrNull() as? HubFailure
            assertNotNull(grantOff)
            assertEquals(503, grantOff!!.status)
            assertEquals("lark_calendar_grant_unavailable", grantOff.code)

            // 200 failed join with action + retryable + verbatim message
            server.enqueue(
                MockResponse().setBody(
                    """{"state":"failed","reason":"password_required","message":"This meeting needs a password.","retryable":true,"action":"password"}""",
                ),
            )
            val failed = repository.joinLarkMeeting(LarkMeetingJoinRequest(meetingNo = "123456789"))
            assertEquals(LarkMeetingJoinState.Failed, failed.state)
            assertEquals(LarkMeetingJoinReason.PasswordRequired, failed.reason)
            assertEquals(LarkMeetingJoinAction.Password, failed.action)
            assertEquals(true, failed.retryable)
            assertEquals("This meeting needs a password.", failed.message)
        }
    }

    @Test fun feishuBackedRoutesUse50SecondReadTimeout() = runBlocking {
        MockWebServer().use { server ->
            val recordedTimeouts = mutableListOf<Pair<String, Int>>()
            val baseClient = OkHttpClient.Builder()
                .readTimeout(15, TimeUnit.SECONDS)
                .addInterceptor { chain ->
                    val req = chain.request()
                    recordedTimeouts += req.url.encodedPath to chain.readTimeoutMillis()
                    chain.proceed(req)
                }
                .build()
            val repository = HttpKnowledgeRepository(
                HubScope("demo", "generation"),
                server.url("/").toString(),
                "fixture-token",
                baseClient,
                { true },
            )

            server.enqueue(MockResponse().setBody("""{"calendar":"ready","events":[]}"""))
            repository.larkUpcomingMeetings()

            server.enqueue(MockResponse().setBody("""{"link":"https://accounts.example.com/grant"}"""))
            repository.larkCalendarGrant()

            server.enqueue(MockResponse().setBody("""{"recording_id":"rec-1","state":"joined"}"""))
            repository.joinLarkMeeting(LarkMeetingJoinRequest(meetingNo = "123456789"))

            server.enqueue(MockResponse().setBody("""{"recording_id":"rec-1","state":"waiting"}"""))
            repository.larkMeetingJoinStatus(LarkJoinRecordingID("rec-1"))

            assertEquals(
                listOf(
                    "/api/v1/meetings/lark/upcoming" to (LARK_MEETING_TIMEOUT_SECONDS * 1000L).toInt(),
                    "/api/v1/meetings/lark/calendar-grant" to (LARK_MEETING_TIMEOUT_SECONDS * 1000L).toInt(),
                    "/api/v1/meetings/lark/join" to (LARK_MEETING_TIMEOUT_SECONDS * 1000L).toInt(),
                    "/api/v1/meetings/lark/join/rec-1" to 15_000,
                ),
                recordedTimeouts,
            )
        }
    }
}
