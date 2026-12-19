package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveEventContractTest {
    @Test fun decodesLiveEventWithFullSessionLivePayloadAndRoundTrips() {
        val raw = """
            {
              "type": "live",
              "machine_id": "box-1",
              "session_id": "sess-42",
              "live": {
                "verb": "Generating",
                "elapsed_s": 12,
                "tokens_down": 540,
                "thinking": true,
                "thought_s": 3,
                "paused": false,
                "retry_error": "overloaded",
                "retry_attempt": 1,
                "retry_max": 3,
                "at": "2026-12-12T03:00:12.450Z",
                "future_field": "ignored"
              }
            }
        """.trimIndent()
        val decoded = ServerEvent.decode(raw)
        assertTrue("Expected LiveEvent, got $decoded", decoded is LiveEvent)
        val event = decoded as LiveEvent
        assertEquals(SessionKey("box-1", "sess-42"), event.sessionKey)
        val live = event.live!!
        assertEquals("Generating", live.verb)
        assertEquals(12, live.elapsedSeconds)
        assertEquals(540, live.tokensDown)
        assertTrue(live.thinking)
        assertEquals(3, live.thoughtSeconds)
        assertEquals(false, live.paused)
        assertEquals("overloaded", live.retryError)
        assertEquals(1, live.retryAttempt)
        assertEquals(3, live.retryMax)
        assertEquals("2026-12-12T03:00:12.450Z", live.at)

        val encoded = JsonCodec.encodeToString<ServerEvent>(event)
        val roundTripped = ServerEvent.decode(encoded) as LiveEvent
        assertEquals(event, roundTripped)
    }

    @Test fun decodesNullLiveAndToleratesInvalidWireTimeAndRejectsMissingSessionIdentity() {
        val ended = ServerEvent.decode("""{"type":"live","machine_id":"box-1","session_id":"sess-42","live":null}""") as LiveEvent
        assertEquals("box-1", ended.machineId)
        assertEquals("sess-42", ended.sessionId)
        assertNull(ended.live)

        val badTimestamp = ServerEvent.decode(
            """{"type":"live","machine_id":"box-1","session_id":"sess-42","live":{"tokens_down":200,"at":"not-a-date"}}""",
        ) as LiveEvent
        assertEquals(200, badTimestamp.live?.tokensDown)
        assertNull(badTimestamp.live?.at)

        assertNull(ServerEvent.decode("""{"type":"live","machine_id":"","session_id":"sess-42"}"""))
        assertNull(ServerEvent.decode("""{"type":"live","machine_id":"box-1","session_id":"  "}"""))
    }
}
