package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.MeetingAttendanceRole
import persona.core.contracts.api.MeetingLiveRoomState

class MeetingAttendanceContractTest {
    @Test fun attendanceRoleParsesKnownRolesAndIgnoresUnknownValues() {
        assertEquals(MeetingAttendanceRole.Participant, MeetingAttendanceRole.fromWire("participant"))
        assertEquals(MeetingAttendanceRole.Participant, MeetingAttendanceRole.fromWire(" Participant "))
        assertEquals(MeetingAttendanceRole.Listener, MeetingAttendanceRole.fromWire("listener"))
        assertEquals(MeetingAttendanceRole.Listener, MeetingAttendanceRole.fromWire("LISTENER"))
        assertNull(MeetingAttendanceRole.fromWire("off"))
        assertNull(MeetingAttendanceRole.fromWire("notes"))
        assertNull(MeetingAttendanceRole.fromWire("future_role"))
        assertNull(MeetingAttendanceRole.fromWire(""))
        assertNull(MeetingAttendanceRole.fromWire(null))
    }

    @Test fun liveRoomStateDecodesFullAndLegacyPayloads() {
        val full = JsonCodec.decodeFromString<MeetingLiveRoomState>(
            """{"attendance":"participant","can_speak":true,"speak_unavailable":"realtime_refused","room":{"state":"ready","machine_id":"m1","session_id":"s1"},"revs":{"room":7},"future_field":123}""",
        )
        assertEquals(MeetingAttendanceRole.Participant, full.role)
        assertEquals(true, full.canSpeak)
        assertEquals("realtime_refused", full.speakUnavailable)
        assertEquals(false, full.roomEnded)
        assertEquals(7L, full.roomRev)

        val ended = JsonCodec.decodeFromString<MeetingLiveRoomState>(
            """{"attendance":"listener","can_speak":false,"room":{"state":"ended"},"revs":{"room":9}}""",
        )
        assertEquals(MeetingAttendanceRole.Listener, ended.role)
        assertEquals(false, ended.canSpeak)
        assertEquals(true, ended.roomEnded)
        assertEquals(9L, ended.roomRev)

        val legacy = JsonCodec.decodeFromString<MeetingLiveRoomState>("""{}""")
        assertNull(legacy.attendance)
        assertNull(legacy.role)
        assertNull(legacy.canSpeak)
        assertNull(legacy.room)
        assertNull(legacy.roomEnded)
        assertNull(legacy.roomRev)

        val unknown = JsonCodec.decodeFromString<MeetingLiveRoomState>(
            """{"attendance":"off","room":{"state":"future_state"}}""",
        )
        assertNull(unknown.role)
        assertEquals(false, unknown.roomEnded)
    }

    @Test fun knowledgeDetailDecodesWithAndWithoutAttendance() {
        val legacy = JsonCodec.decodeFromString<KnowledgeDetail>(
            """{"kind":"recordings","id":"r1","path":"recordings/r1"}""",
        )
        assertNull(legacy.attendance)

        val direct = JsonCodec.decodeFromString<KnowledgeDetail>(
            """{"kind":"recordings","id":"r1","path":"recordings/r1","attendance":"listener"}""",
        )
        assertEquals("listener", direct.attendance)
    }

    @Test fun meetingLiveEventDecodesLenientlyAndRoundTrips() {
        val full = ServerEvent.decode(
            """{"type":"meeting_live","recording_id":"rec-1","changed":["room","topics"],"revs":{"room":4,"topics":2},"manager":"m-work"}""",
        ) as MeetingLiveEvent
        assertEquals("rec-1", full.recordingId)
        assertEquals(listOf("room", "topics"), full.changed)
        assertEquals(mapOf("room" to 4L, "topics" to 2L), full.revs)
        assertEquals("m-work", full.manager)

        val withoutRevs = ServerEvent.decode(
            """{"type":"meeting_live","recording_id":"rec-2","changed":["room"]}""",
        ) as MeetingLiveEvent
        assertEquals("rec-2", withoutRevs.recordingId)
        assertEquals(listOf("room"), withoutRevs.changed)
        assertTrue(withoutRevs.revs.isEmpty())
        assertNull(withoutRevs.manager)

        val withFloatRev = ServerEvent.decode(
            """{"type":"meeting_live","recording_id":"rec-3","changed":["room"],"revs":{"room":5.0,"bad":"x"}}""",
        ) as MeetingLiveEvent
        assertEquals(mapOf("room" to 5L), withFloatRev.revs)

        val encoded = JsonCodec.encodeToString(ServerEvent.serializer(), full)
        val roundTripped = ServerEvent.decode(encoded) as MeetingLiveEvent
        assertEquals(full, roundTripped)
        assertFalse(encoded.isBlank())
    }
}
