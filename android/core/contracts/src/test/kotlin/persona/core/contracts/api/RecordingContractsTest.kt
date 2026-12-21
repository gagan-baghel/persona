package persona.core.contracts.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec

class RecordingContractsTest {

    @Test fun allClosedSetsRoundTripKnownWireValues() {
        val upload = RecordingUploadRequest(
            revision = 42L,
            startedAt = "2026-12-15T09:00:00Z",
            duration = 60.0,
            language = "en-US",
            device = RecordingDevice.Phone,
            kind = RecordingKind.Meeting,
            room = RecordingRoomUploadWire(attendance = RecordingAttendance.Listener),
            transcription = RecordingTranscriptionMode.Hub,
        )
        val encoded = JsonCodec.encodeToString(RecordingUploadRequest.serializer(), upload)
        assertTrue(encoded.contains(""""device":"phone""""))
        assertTrue(encoded.contains(""""kind":"meeting""""))
        assertTrue(encoded.contains(""""attendance":"listener""""))
        assertTrue(encoded.contains(""""transcription":"hub""""))
        assertEquals(upload, JsonCodec.decodeFromString(RecordingUploadRequest.serializer(), encoded))

        val putResp = JsonCodec.decodeFromString(
            RecordingPutResponse.serializer(),
            """{"id":"r1","revision":42,"status":"stored","attendance":"participant","attendance_problem":"bad_session","name":"Standup","name_source":"calendar","transcription":"device","transcription_problem":"unavailable","stop":false}""",
        )
        assertEquals(RecordingPutStatus.Stored, putResp.status)
        assertEquals(RecordingAttendance.Participant, putResp.attendance)
        assertEquals(RecordingAttendanceProblem.BadSession, putResp.attendanceProblem)
        assertEquals(RecordingNameSource.Calendar, putResp.nameSource)
        assertEquals(RecordingTranscriptionMode.Device, putResp.transcription)
        assertEquals(RecordingTranscriptionProblem.Unavailable, putResp.transcriptionProblem)

        val remote = JsonCodec.decodeFromString(
            RecordingRemoteState.serializer(),
            """{"id":"r1","revision":42,"complete":true,"started_at":"2026-12-15T09:00:00Z","minutes_state":"ready","name_source":"model","kind":"day"}""",
        )
        assertEquals(RecordingMinutesState.Ready, remote.minutesState)
        assertEquals(RecordingNameSource.Model, remote.nameSource)
        assertEquals(RecordingKind.Day, remote.kind)

        val stop = JsonCodec.decodeFromString(RecordingStopResponse.serializer(), """{"state":"stopping"}""")
        assertEquals(RecordingStopState.Stopping, stop.state)
    }

    @Test fun unknownFuturePeerValuesDecodeToExplicitUnknownWithoutThrowing() {
        val putResp = JsonCodec.decodeFromString(
            RecordingPutResponse.serializer(),
            """{"id":"r2","revision":99,"status":"queued_future","attendance":"cohost_v2","attendance_problem":"quota_limit","name_source":"ai_summary_v3","transcription":"edge_gpu","transcription_problem":"region_blocked"}""",
        )
        assertEquals(RecordingPutStatus.UNKNOWN, putResp.status)
        assertEquals(RecordingAttendance.UNKNOWN, putResp.attendance)
        assertEquals(RecordingAttendanceProblem.UNKNOWN, putResp.attendanceProblem)
        assertEquals(RecordingNameSource.UNKNOWN, putResp.nameSource)
        assertEquals(RecordingTranscriptionMode.UNKNOWN, putResp.transcription)
        assertEquals(RecordingTranscriptionProblem.UNKNOWN, putResp.transcriptionProblem)

        val uploadDecoded = JsonCodec.decodeFromString(
            RecordingUploadRequest.serializer(),
            """{"revision":1,"started_at":"2026-12-15T09:00:00Z","duration":5.0,"language":"en-US","device":"smart_glasses","kind":"podcast","transcription":"hybrid_v2"}""",
        )
        assertEquals(RecordingDevice.UNKNOWN, uploadDecoded.device)
        assertEquals(RecordingKind.UNKNOWN, uploadDecoded.kind)
        assertEquals(RecordingTranscriptionMode.UNKNOWN, uploadDecoded.transcription)

        val remote = JsonCodec.decodeFromString(
            RecordingRemoteState.serializer(),
            """{"id":"r2","revision":99,"complete":true,"started_at":"2026-12-15T09:00:00Z","minutes_state":"revising","name_source":"imported","kind":"workshop"}""",
        )
        assertEquals(RecordingMinutesState.UNKNOWN, remote.minutesState)
        assertEquals(RecordingNameSource.UNKNOWN, remote.nameSource)
        assertEquals(RecordingKind.UNKNOWN, remote.kind)

        val append = JsonCodec.decodeFromString(
            RecordingSegmentsAppendResponse.serializer(),
            """{"id":"r2","revision":100,"next":5,"status":"compacted"}""",
        )
        assertEquals(RecordingPutStatus.UNKNOWN, append.status)

        val stop = JsonCodec.decodeFromString(RecordingStopResponse.serializer(), """{"state":"draining"}""")
        assertEquals(RecordingStopState.UNKNOWN, stop.state)
    }
}
