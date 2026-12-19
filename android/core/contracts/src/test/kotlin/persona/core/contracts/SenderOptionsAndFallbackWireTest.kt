package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import persona.core.contracts.generated.VoiceAutoFixCode
import persona.core.contracts.generated.VoiceLintEditReason
import persona.core.contracts.generated.VoiceLintHardBlockCode
import persona.core.contracts.generated.VoiceLintLang
import persona.core.contracts.generated.VoiceLintSoftHintCode
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SenderOptionsAndFallbackWireTest {
    @Test
    fun interactionDecodesSenderOptionsDefaultSenderAndEditableText() {
        val raw = """
            {
              "id": "ix-1",
              "machine_id": "m1",
              "session_id": "s1",
              "kind": "permission",
              "tool_name": "lark_send",
              "editable_text": "Original draft text",
              "default_sender": "bot:main",
              "sender_options": [
                {
                  "key": "bot:main",
                  "label": "Assistant Bot",
                  "detail": "Group bot",
                  "connector": "larkcli",
                  "identity": "bot",
                  "chat_scope": "group",
                  "disabled": false
                },
                {
                  "key": "user:self",
                  "label": "Personal Account",
                  "detail": "Sends as you",
                  "connector": "lark",
                  "identity": "user",
                  "chat_scope": "owner_dm",
                  "disabled": true,
                  "unavailable_reason": "Signed out on hub",
                  "hint": "This will send as you."
                }
              ]
            }
        """.trimIndent()
        val ix = JsonCodec.decodeFromString<Interaction>(raw)
        assertEquals("Original draft text", ix.editableText)
        assertEquals("bot:main", ix.defaultSender)
        val options = ix.senderOptions!!
        assertEquals(2, options.size)
        assertEquals("bot:main", options[0].key)
        assertEquals("Assistant Bot", options[0].label)
        assertEquals("larkcli", options[0].connector)
        assertEquals("bot", options[0].identity)
        assertEquals("group", options[0].chatScope)
        assertFalse(options[0].disabled)
        assertTrue(options[0].available)
        assertTrue(options[0].isBotIdentity)
        assertFalse(options[0].isUserIdentity)

        assertEquals("user:self", options[1].key)
        assertTrue(options[1].disabled)
        assertFalse(options[1].available)
        assertTrue(options[1].isUserIdentity)
        assertEquals("Signed out on hub", options[1].unavailableReason)
        assertEquals("This will send as you.", options[1].hint)
    }

    @Test
    fun resolutionEncodesSelectedSenderAndEditedTextOnlyWhenPresent() {
        val allow = Resolution(allow = true, selectedSender = "user:self", editedText = "Updated text")
        val allowJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(allow)).jsonObject
        assertEquals("user:self", allowJson["selected_sender"]?.jsonPrimitive?.content)
        assertEquals("Updated text", allowJson["edited_text"]?.jsonPrimitive?.content)

        val deny = Resolution(allow = false, message = "Not now")
        val denyJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(deny)).jsonObject
        assertNull(denyJson["selected_sender"])
        assertNull(denyJson["edited_text"])
        assertEquals("Not now", denyJson["message"]?.jsonPrimitive?.content)
    }

    @Test
    fun itemsResponseAndItemsEventDecodeFallbackFlag() {
        val fallbackPage = JsonCodec.decodeFromString<ItemsResponse>("""{"items":[],"has_more":true,"fallback":true}""")
        assertTrue(fallbackPage.fallback)
        assertTrue(fallbackPage.hasMore)

        val normalPage = JsonCodec.decodeFromString<ItemsResponse>("""{"items":[],"has_more":false}""")
        assertFalse(normalPage.fallback)

        val fallbackEvent = ServerEvent.decode("""{"type":"items","machine_id":"m1","session_id":"s1","items":[],"backlog":true,"fallback":true}""") as ItemsEvent
        assertTrue(fallbackEvent.fallback)
        assertTrue(fallbackEvent.backlog)

        val normalEvent = ServerEvent.decode("""{"type":"items","machine_id":"m1","session_id":"s1","items":[]}""") as ItemsEvent
        assertFalse(normalEvent.fallback)
    }

    @Test
    fun outboundSendersResponseAndMessagingOutboundRequestRoundTrip() {
        val raw = """{"options":[{"key":"bot:1","label":"Bot","connector":"larkcli","identity":"bot","disabled":false}],"default_sender":"bot:1"}"""
        val parsed = JsonCodec.decodeFromString<OutboundSendersResponse>(raw)
        assertEquals("bot:1", parsed.defaultSender)
        assertEquals(1, parsed.options.size)

        val req = MessagingOutboundRequest(
            selectedSender = "bot:1",
            text = "Hello",
            clientId = "cid-1",
            replyTo = "msg-9",
            thread = true,
            mentions = listOf(OutboundMention(ref = "u1", name = "Alice")),
        )
        val encoded = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(req)).jsonObject
        assertEquals("bot:1", encoded["selected_sender"]?.jsonPrimitive?.content)
        assertEquals("cid-1", encoded["client_id"]?.jsonPrimitive?.content)
        assertEquals("msg-9", encoded["reply_to"]?.jsonPrimitive?.content)
    }

    @Test
    fun interactionDecodesVoiceLintReportAndDraftSha256Leniently() {
        val raw = """
            {
              "id": "ix-voice-1",
              "machine_id": "m1",
              "session_id": "s1",
              "kind": "permission",
              "tool_name": "lark_send",
              "editable_text": "Ship now",
              "draft_sha256": "a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d",
              "lint_report": {
                "lang": "en",
                "hard_blocks": [
                  {
                    "code": "POLARITY_FLIP",
                    "msg": "Draft reverses the source meaning",
                    "source_clause": "Not ready yet",
                    "out_clause": "Ready to ship"
                  }
                ],
                "soft_hints": [
                  {
                    "code": "EN_MSG_FILLER",
                    "msg": "Remove filler phrasing"
                  }
                ],
                "auto_fixes": ["cjk_latin_space", "future_fix"]
              }
            }
        """.trimIndent()
        val ix = JsonCodec.decodeFromString<Interaction>(raw)
        assertEquals("a7173d6f2f27a86bc92ace6e12ededf9407587403158f09a72c81ddfb7aa0c5d", ix.draftSha256)
        val report = ix.lintReport!!
        assertEquals(VoiceLintLang.En, report.lang)
        assertEquals(1, report.hardBlocks?.size)
        assertEquals(VoiceLintHardBlockCode.POLARITYFLIP, report.hardBlocks?.single()?.code)
        assertEquals("Not ready yet", report.hardBlocks?.single()?.sourceClause)
        assertEquals("Ready to ship", report.hardBlocks?.single()?.outClause)
        assertEquals(VoiceLintSoftHintCode.ENMSGFILLER, report.softHints?.single()?.code)
        assertEquals(
            listOf(VoiceAutoFixCode.CjkLatinSpace, VoiceAutoFixCode.Unknown("future_fix")),
            report.autoFixes,
        )

        // Malformed optional lint_report must not discard the Interaction itself (D5).
        val malformed = """{"id":"ix-voice-2","kind":"permission","lint_report":"invalid","draft_sha256":42}"""
        val fallbackIx = JsonCodec.decodeFromString<Interaction>(malformed)
        assertEquals("ix-voice-2", fallbackIx.id)
        assertNull(fallbackIx.lintReport)
        assertNull(fallbackIx.draftSha256)
    }

    @Test
    fun resolutionEncodesVoiceGateFieldsOnlyWhenPresent() {
        val allow = Resolution(
            allow = true,
            ackHardBlocks = true,
            approvedTextSha256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
            editReason = VoiceLintEditReason.FactError,
        )
        val allowJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(allow)).jsonObject
        assertEquals("true", allowJson["ack_hard_blocks"]?.jsonPrimitive?.content)
        assertEquals(
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
            allowJson["approved_text_sha256"]?.jsonPrimitive?.content,
        )
        assertEquals("fact_error", allowJson["edit_reason"]?.jsonPrimitive?.content)

        val plain = Resolution(allow = true)
        val plainJson = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(plain)).jsonObject
        assertNull(plainJson["ack_hard_blocks"])
        assertNull(plainJson["approved_text_sha256"])
        assertNull(plainJson["edit_reason"])
    }
}
