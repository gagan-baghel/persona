package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ToolOutcomeContractTest {
    @Test fun decodesKnownOutcomeStatusesAndIgnoresExtraServerFields() {
        val statuses = listOf("ok", "failed", "no_match", "denied", "blocked", "interrupted", "timed_out", "background")
        for (status in statuses) {
            val raw = """
                {
                  "id": "r1",
                  "seq": 2,
                  "role": "user",
                  "kind": "tool_result",
                  "tool_use_id": "toolu_1",
                  "is_error": true,
                  "text": "declined by policy",
                  "outcome": {
                    "status": "$status",
                    "exit_code": 1,
                    "duration_ms": 42,
                    "tail": "ignored tail",
                    "patch": "@@ -1 +1 @@"
                  }
                }
            """.trimIndent()
            val item = JsonCodec.decodeFromString<Item>(raw)
            assertEquals(status, item.outcome?.status)
            assertEquals(1, item.outcome?.exitCode)
            assertEquals(42L, item.outcome?.durationMs)
        }
    }

    @Test fun unknownFutureStatusDecodesToUnknownAndMalformedOutcomeFallsBackToNull() {
        val future = JsonCodec.decodeFromString<Item>(
            """{"id":"r2","seq":3,"role":"user","kind":"tool_result","outcome":{"status":"quarantined"}}""",
        )
        assertEquals("unknown", future.outcome?.status)

        val malformed = JsonCodec.decodeFromString<Item>(
            """{"id":"r3","seq":4,"role":"user","kind":"tool_result","text":"still readable","outcome":"bad-shape"}""",
        )
        assertEquals("r3", malformed.id)
        assertEquals("still readable", malformed.text)
        assertNull(malformed.outcome)

        val legacy = JsonCodec.decodeFromString<Item>(
            """{"id":"r4","seq":5,"role":"user","kind":"tool_result","text":"legacy hub"}""",
        )
        assertNull(legacy.outcome)
    }
}
