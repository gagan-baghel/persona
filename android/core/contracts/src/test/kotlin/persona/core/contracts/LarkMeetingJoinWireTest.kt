package persona.core.contracts

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.FeishuMeetingConfigureResponse
import persona.core.contracts.api.LARK_MEETING_JOIN_FEATURE
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingsNowResponse
import persona.core.contracts.generated.LarkCalendarAccess
import persona.core.contracts.generated.LarkCalendarEventID
import persona.core.contracts.generated.LarkCalendarGrant
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinError
import persona.core.contracts.generated.LarkMeetingJoinErrorCode
import persona.core.contracts.generated.LarkMeetingJoinReason
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkMeetingJoinState
import persona.core.contracts.generated.LarkUpcomingMeetings
import java.io.File

class LarkMeetingJoinWireTest {

    @Test fun allSharedSpecFixturesDecodeAndRoundTrip() {
        val root = File(System.getProperty("persona.repo.root"))
        val fixture = File(root, "spec/fixtures/lark-meeting-join/values.json")
        assertTrue("Expected fixture at ${fixture.path}", fixture.exists())
        val cases = Json.parseToJsonElement(fixture.readText()).jsonObject["cases"]!!.jsonArray
        assertTrue("Fixture must contain cases", cases.isNotEmpty())

        val seen = mutableSetOf<String>()
        for (element in cases) {
            val obj = element.jsonObject
            val name = obj["name"]!!.jsonPrimitive.content
            val expected = obj["expected"]!!.jsonObject
            val definition = expected["definition"]!!.jsonPrimitive.content
            val valueJson = expected["value"]!!.toString()
            seen += name

            when (definition) {
                "LarkMeetingJoinRequest" -> {
                    val decoded = JsonCodec.decodeFromString(LarkMeetingJoinRequest.serializer(), valueJson)
                    assertEquals(expected["value"]!!.jsonObject["meeting_no"]!!.jsonPrimitive.content, decoded.meetingNo)
                    val reencoded = JsonCodec.encodeToString(LarkMeetingJoinRequest.serializer(), decoded)
                    assertEquals(decoded, JsonCodec.decodeFromString(LarkMeetingJoinRequest.serializer(), reencoded))
                }
                "LarkMeetingJoin" -> {
                    val decoded = JsonCodec.decodeFromString(LarkMeetingJoin.serializer(), valueJson)
                    assertFalse("Fixture $name state must be known", decoded.state is LarkMeetingJoinState.Unknown)
                    val reencoded = JsonCodec.encodeToString(LarkMeetingJoin.serializer(), decoded)
                    assertEquals(decoded, JsonCodec.decodeFromString(LarkMeetingJoin.serializer(), reencoded))
                }
                "LarkUpcomingMeetings" -> {
                    val decoded = JsonCodec.decodeFromString(LarkUpcomingMeetings.serializer(), valueJson)
                    assertFalse("Fixture $name calendar must be known", decoded.calendar is LarkCalendarAccess.Unknown)
                    val reencoded = JsonCodec.encodeToString(LarkUpcomingMeetings.serializer(), decoded)
                    assertEquals(decoded, JsonCodec.decodeFromString(LarkUpcomingMeetings.serializer(), reencoded))
                }
                "LarkCalendarGrant" -> {
                    val decoded = JsonCodec.decodeFromString(LarkCalendarGrant.serializer(), valueJson)
                    assertTrue(decoded.link.startsWith("https://"))
                    val reencoded = JsonCodec.encodeToString(LarkCalendarGrant.serializer(), decoded)
                    assertEquals(decoded, JsonCodec.decodeFromString(LarkCalendarGrant.serializer(), reencoded))
                }
                "LarkMeetingJoinError" -> {
                    val decoded = JsonCodec.decodeFromString(LarkMeetingJoinError.serializer(), valueJson)
                    assertFalse("Fixture $name error code must be known", decoded.code is LarkMeetingJoinErrorCode.Unknown)
                    assertTrue(decoded.error.isNotBlank())
                    val reencoded = JsonCodec.encodeToString(LarkMeetingJoinError.serializer(), decoded)
                    assertEquals(decoded, JsonCodec.decodeFromString(LarkMeetingJoinError.serializer(), reencoded))
                }
                else -> throw AssertionError("Unexpected definition $definition in fixture $name")
            }
        }

        // Spot-check key cases from values.json
        assertTrue(seen.containsAll(listOf(
            "join_from_calendar",
            "join_pasted_link",
            "joined",
            "waiting",
            "failed_password",
            "failed_no_permission",
            "failed_not_found",
            "failed_agents_not_allowed",
            "cancelled",
            "upcoming",
            "upcoming_needs_grant",
            "upcoming_grant_pending",
            "calendar_grant",
            "error_off",
            "error_invalid_number",
        )))
    }

    @Test fun unknownFutureEnumValuesDecodeSafelyAndPreserveRawWireValue() {
        val join = JsonCodec.decodeFromString(
            LarkMeetingJoin.serializer(),
            """{"recording_id":"rec-1","state":"parked_v2","reason":"future_reason","action":"future_action","message":"Custom"}""",
        )
        assertEquals(LarkJoinRecordingID("rec-1"), join.recordingId)
        assertEquals(LarkMeetingJoinState.Unknown("parked_v2"), join.state)
        assertEquals(LarkMeetingJoinReason.Unknown("future_reason"), join.reason)
        assertEquals(LarkMeetingJoinAction.Unknown("future_action"), join.action)
        assertEquals("Custom", join.message)
        val reencodedJoin = Json.parseToJsonElement(JsonCodec.encodeToString(LarkMeetingJoin.serializer(), join)) as JsonObject
        assertEquals("parked_v2", reencodedJoin["state"]!!.jsonPrimitive.content)
        assertEquals("future_reason", reencodedJoin["reason"]!!.jsonPrimitive.content)
        assertEquals("future_action", reencodedJoin["action"]!!.jsonPrimitive.content)

        val upcoming = JsonCodec.decodeFromString(
            LarkUpcomingMeetings.serializer(),
            """{"calendar":"future_access","events":[]}""",
        )
        assertEquals(LarkCalendarAccess.Unknown("future_access"), upcoming.calendar)

        val err = JsonCodec.decodeFromString(
            LarkMeetingJoinError.serializer(),
            """{"error":"Wait a moment","code":"future_refusal"}""",
        )
        assertEquals(LarkMeetingJoinErrorCode.Unknown("future_refusal"), err.code)
        assertEquals("Wait a moment", err.error)
    }

    @Test fun valueIdsAndRecordingsNowAndConfigureContractsDecodeCleanly() {
        assertEquals("lark_meeting_join", LARK_MEETING_JOIN_FEATURE)

        val req = LarkMeetingJoinRequest(
            meetingNo = "123456789",
            password = null,
            eventId = LarkCalendarEventID("ev-123"),
        )
        val encoded = JsonCodec.encodeToString(LarkMeetingJoinRequest.serializer(), req)
        assertEquals("""{"meeting_no":"123456789","event_id":"ev-123"}""", encoded)
        assertNull(JsonCodec.decodeFromString(LarkMeetingJoinRequest.serializer(), encoded).password)

        val now = JsonCodec.decodeFromString(
            RecordingsNowResponse.serializer(),
            """{"now":[{"id":"rec-bot","name":"Weekly sync","device":"lark","started_at":"2026-12-15T08:00:00Z"},{"id":"rec-x","name":"Room","device":"future_dev","started_at":"2026-12-15T08:10:00Z"}]}""",
        )
        assertEquals(2, now.now.size)
        assertEquals(RecordingDevice.Lark, now.now[0].device)
        assertEquals(RecordingDevice.UNKNOWN, now.now[1].device)

        // Older hub without `now` field
        val oldHub = JsonCodec.decodeFromString(
            RecordingsNowResponse.serializer(),
            """{"days":14,"recordings":[],"deleted":[]}""",
        )
        assertTrue(oldHub.now.isEmpty())

        val cfg = JsonCodec.decodeFromString(
            FeishuMeetingConfigureResponse.serializer(),
            """{"ok":false,"configured":false,"published":false,"reason":"Apply scopes","apply_url":"https://open.example.com/apply"}""",
        )
        assertFalse(cfg.ok)
        assertEquals("Apply scopes", cfg.reason)
        assertEquals("https://open.example.com/apply", cfg.applyUrl)
    }
}
