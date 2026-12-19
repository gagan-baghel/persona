package persona.core.contracts

import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionSetter
import persona.core.contracts.api.AttentionState
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.TodosV2AttentionPrefsPolicy
import persona.core.contracts.api.TodosV2AttentionPrefsWire
import persona.core.contracts.api.TodosV2AutoSeen
import persona.core.contracts.api.WorkspaceAttentionPrefsResponse

class PushGradingContractTest {
    @Test fun pushInterceptNormalizesClosedLevelEnumAndIgnoresUnknownFields() {
        val valid = JsonCodec.decodeFromString<PushIntercept>(
            """{"at":"2026-11-14T09:30:00+08:00","level":"P1","reason":"attn_fragment_batch","title":"Task","also":["Merged"],"future_key":123}""",
        )
        assertEquals("2026-11-14T09:30:00+08:00", valid.at)
        assertEquals("P1", valid.level)
        assertEquals("attn_fragment_batch", valid.reason)
        assertEquals(listOf("Merged"), valid.also)

        val unknownLevel = JsonCodec.decodeFromString<PushIntercept>(
            """{"at":"2026-11-14T01:00:00Z","level":"P9","reason":"ln_p1_held"}""",
        )
        assertEquals("unknown", unknownLevel.level)

        try {
            val decoded = JsonCodec.decodeFromString<PushIntercept>("""{"level":"P1","reason":"ln_p1_held"}""")
            fail("Missing required 'at' must fail decoding, got $decoded")
        } catch (_: SerializationException) {
            // expected
        }
    }

    @Test fun lnModeAndInterceptsResponsesDefaultSafelyOnEmptyPayloads() {
        assertFalse(JsonCodec.decodeFromString<LnModeResponse>("{}").enabled)
        assertTrue(JsonCodec.decodeFromString<PushInterceptsResponse>("{}").intercepts.isEmpty())
    }

    @Test fun attentionStatusDecodesClosedEnumsOffsetTimesAndOlderHubDefaults() {
        val full = JsonCodec.decodeFromString<AttentionStatusResponse>(
            """{"attention":{"mode":"immersive","until":"2026-12-04T09:30:00+08:00","set_by":"user","set_at":"2026-12-04T08:30:00+08:00","focus":{"track":"ops","machine_id":"m1","session_id":"s1"}},"modes":["normal","fragment","immersive","quiet"],"can_write":true,"max_minutes":720,"extra":"ignored"}""",
        )
        assertEquals(AttentionMode.IMMERSIVE, full.attention.mode)
        assertTrue(full.attention.isActive)
        assertEquals(AttentionSetter.USER, full.attention.setBy)
        assertEquals("2026-12-04T01:30:00Z", full.attention.until)
        assertEquals("ops", full.attention.focus?.track)
        assertTrue(full.canWrite)
        assertEquals(720, full.maxMinutes)

        val futureEnum = JsonCodec.decodeFromString<AttentionState>(
            """{"mode":"zen_future","set_by":"policy_bot","until":"not-a-time"}""",
        )
        assertEquals(AttentionMode.UNKNOWN, futureEnum.mode)
        assertFalse(futureEnum.isActive)
        assertEquals(AttentionSetter.UNKNOWN, futureEnum.setBy)
        assertNull(futureEnum.until)

        val older = JsonCodec.decodeFromString<AttentionStatusResponse>("{}")
        assertEquals(AttentionMode.NORMAL, older.attention.mode)
        assertFalse(older.canWrite)
        assertEquals(1440, older.maxMinutes)

        val encoded = JsonCodec.encodeToString(
            AttentionUpdateRequest.serializer(),
            AttentionUpdateRequest(mode = AttentionMode.QUIET, minutes = 90),
        )
        val obj = JsonCodec.parseToJsonElement(encoded).jsonObject
        assertEquals("quiet", obj.getValue("mode").jsonPrimitive.content)
        assertEquals(90, obj.getValue("minutes").jsonPrimitive.int)
        assertFalse("focus" in obj)
    }

    @Test fun todosV2AttentionPrefsWireAndPolicyValidateQuietHoursAndDefaults() {
        val unknownWire = JsonCodec.decodeFromString<TodosV2AttentionPrefsWire>(
            """{"todos_v2_auto_seen":"future_value","todos_v2_pending_review_sla_hours":12}""",
        )
        assertEquals(TodosV2AutoSeen.UNKNOWN, unknownWire.todosV2AutoSeen)
        assertEquals(12, unknownWire.todosV2PendingReviewSlaHours)

        assertTrue(TodosV2AttentionPrefsPolicy.isValidQuietHours(""))
        assertTrue(TodosV2AttentionPrefsPolicy.isValidQuietHours("23:00-07:00"))
        assertTrue(TodosV2AttentionPrefsPolicy.isValidQuietHours("09:15-17:45"))
        assertFalse(TodosV2AttentionPrefsPolicy.isValidQuietHours("09:00-09:00"))
        assertFalse(TodosV2AttentionPrefsPolicy.isValidQuietHours("25:00-07:00"))
        assertFalse(TodosV2AttentionPrefsPolicy.isValidQuietHours("9:00-10:00"))
        assertEquals("23:00" to "07:00", TodosV2AttentionPrefsPolicy.parseQuietHours("23:00-07:00"))
        assertNull(TodosV2AttentionPrefsPolicy.parseQuietHours(""))
        assertNull(TodosV2AttentionPrefsPolicy.parseQuietHours("10:00-10:00"))

        val config = JsonCodec.decodeFromString<AssistantConfig>(
            """{"todos_v2":true,"todos_v2_auto_seen":"subtasks","todos_v2_pending_review_sla_hours":12,"todos_v2_can_wait_sla_hours":72,"todos_v2_fold_children":false,"todos_v2_quiet_hours":"22:30-06:30","todos_v2_digest_window_minutes":30}""",
        )
        val resolved = TodosV2AttentionPrefsPolicy.resolve(config, workspaceDigestWindowMinutes = 120)
        assertEquals(TodosV2AutoSeen.SUBTASKS, resolved.autoSeen)
        assertEquals(12, resolved.pendingReviewSlaHours)
        assertEquals(72, resolved.canWaitSlaHours)
        assertFalse(resolved.foldChildren)
        assertEquals("22:30-06:30", resolved.quietHours)
        assertEquals(120, resolved.digestWindowMinutes)

        val fallback = TodosV2AttentionPrefsPolicy.resolve(
            AssistantConfig(
                todosV2AutoSeen = "bad",
                todosV2PendingReviewSlaHours = 99,
                todosV2CanWaitSlaHours = 99,
                todosV2QuietHours = "11:00-11:00",
                todosV2DigestWindowMinutes = 15,
            ),
        )
        assertEquals(TodosV2AttentionPrefsPolicy.DEFAULT, fallback)

        val updateObj = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate.serializer(),
            AssistantConfigUpdate(todosV2AutoSeen = TodosV2AutoSeen.OFF, todosV2FoldChildren = false),
        ) as JsonObject
        assertEquals(setOf("todos_v2_auto_seen", "todos_v2_fold_children"), updateObj.keys)
        assertEquals("off", updateObj.getValue("todos_v2_auto_seen").jsonPrimitive.content)
        assertEquals(false, updateObj.getValue("todos_v2_fold_children").jsonPrimitive.boolean)

        val ws = JsonCodec.decodeFromString<WorkspaceAttentionPrefsResponse>(
            """{"manager":"mgr_2","digest_window_minutes":60,"unknown":true}""",
        )
        assertEquals("mgr_2", ws.manager)
        assertEquals(60, ws.digestWindowMinutes)
    }
}
