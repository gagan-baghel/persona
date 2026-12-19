package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.HandoffDeliveryStatus
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.api.TodoHandoffBudget

class TodoHandoffsTest {
    @Test fun readsFlattenedMetadataAndDeliveryProvenance() {
        val record = JsonCodec.decodeFromString<TodoContextHandoff>("""
            {
              "id":"transfer",
              "summary":"Use the verified notes.",
              "source_model":"model-a",
              "source_tier":"collect",
              "target_model":"model-b",
              "target_tier":"review",
              "budget":{"limit_tokens":1000,"reserved_tokens":150,"kept_tokens":400,"omitted_items":3},
              "source_ranges":[{"machine_id":"computer","session_id":"chat","from_seq":4,"to_seq":6,
                  "item_count":3,"history":"revision","truncated":true,"omitted":true}],
              "delivery_status":"accepted",
              "delivered_at":"2026-12-09T12:00:00Z"
            }
        """.trimIndent())
        assertEquals("model-a", record.sourceModel)
        assertEquals("collect", record.sourceTier)
        assertEquals("model-b", record.targetModel)
        assertEquals("review", record.targetTier)
        assertEquals(TodoHandoffBudget(1000, 150, 400, 3), record.budget)
        val range = record.sourceRanges.single()
        assertEquals(SessionKey("computer", "chat"), SessionKey(range.machineId, range.sessionId))
        assertEquals(4..6, range.fromSeq..range.toSeq)
        assertEquals("revision", range.history)
        assertTrue(range.omitted)
        assertTrue(range.truncated)
        assertEquals(HandoffDeliveryStatus.Accepted, record.deliveryStatus)
        assertEquals("2026-12-09T12:00:00Z", record.deliveredAt)
    }

    @Test fun legacyRecordsAndUnrecognizedDeliveryStatusesDecode() {
        val legacy = JsonCodec.decodeFromString<TodoContextHandoff>(
            """{"id":"legacy","summary":"Earlier handoff","source_ranges":null}""",
        )
        assertEquals("Earlier handoff", legacy.summary)
        assertNull(legacy.sourceTier)
        assertNull(legacy.targetModel)
        assertNull(legacy.budget)
        assertNull(legacy.deliveryStatus)
        assertTrue(legacy.sourceRanges.isEmpty())
        for ((wire, expected) in mapOf("pending" to HandoffDeliveryStatus.Pending, "rejected" to HandoffDeliveryStatus.Rejected,
            "unknown" to HandoffDeliveryStatus.Unknown, "future" to HandoffDeliveryStatus.Unknown)) {
            val record = JsonCodec.decodeFromString<TodoContextHandoff>(
                """{"id":"one","delivery_status":"$wire","delivery_error":"Computer offline"}""",
            )
            assertEquals(expected, record.deliveryStatus)
            assertEquals("Computer offline", record.deliveryError)
        }
    }
}
