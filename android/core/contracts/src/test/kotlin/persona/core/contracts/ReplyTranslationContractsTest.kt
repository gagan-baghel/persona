package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.MailTranslation
import persona.core.contracts.api.ReplyTranslationAnswer
import persona.core.contracts.api.ReplyTranslationMode
import persona.core.contracts.api.TranslationTransport

class ReplyTranslationContractsTest {
    @Test
    fun itemTextLangDecodesAndDefaultsNullForOlderHubs() {
        val withLang = JsonCodec.decodeFromString<Item>(
            """{"id":"1#0","seq":1,"role":"assistant","kind":"text","text":"Hello world","text_lang":"en","future_field":true}""",
        )
        assertEquals("en", withLang.textLang)

        val withoutLang = JsonCodec.decodeFromString<Item>(
            """{"id":"2#0","seq":2,"role":"assistant","kind":"text","text":"Old hub reply"}""",
        )
        assertNull(withoutLang.textLang)

        val encodedWithoutLang = JsonCodec.encodeToString(Item.serializer(), withoutLang)
        assertFalse("encodeDefaults=false should omit null text_lang", encodedWithoutLang.contains("text_lang"))
    }

    @Test
    fun replyTranslationAnswerDecodesStreamAndLegacyResponses() {
        val stream = JsonCodec.decodeFromString(
            ReplyTranslationAnswer.serializer(),
            """
            {
              "id": "job-1",
              "next": 3,
              "events": [
                {
                  "type": "start",
                  "target": "zh-Hans",
                  "blocks": [{"id": "b1", "kind": "paragraph", "prefix": "", "source": "Hello world", "cont": "> "}],
                  "suffix": ""
                },
                {"type": "delta", "id": "b1", "text": "你好"},
                {"type": "end", "id": "b1", "text": "你好世界", "kept": false},
                {"type": "wait", "code": "model_busy", "error": "Busy", "retry_after": 5},
                {"type": "done"}
              ]
            }
            """.trimIndent(),
        )
        assertEquals("job-1", stream.id)
        assertEquals(3, stream.next)
        assertEquals(5, stream.events.size)
        assertEquals("b1", stream.events[0].blocks?.single()?.id)
        assertEquals("> ", stream.events[0].blocks?.single()?.cont)
        assertEquals(5, stream.events[3].retryAfter)

        val legacy = JsonCodec.decodeFromString(
            ReplyTranslationAnswer.serializer(),
            """{"text":"整段译文"}""",
        )
        assertNull(legacy.id)
        assertEquals("整段译文", legacy.text)
        assertTrue(legacy.events.isEmpty())
    }

    @Test
    fun translationTransportDefaultReplyMethodsThrowUnsupportedForExistingFakes() = runBlocking {
        val legacyFake = object : TranslationTransport {
            override suspend fun translate(texts: List<String>, target: String) = texts
            override suspend fun translateMail(account: String, uid: Long, mailbox: String, target: String) =
                MailTranslation("", "")
        }
        try {
            legacyFake.startReplyTranslation("hi", "zh-Hans")
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) { }
        try {
            legacyFake.pollReplyTranslation("id", 0)
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) { }
        try {
            legacyFake.cancelReplyTranslation("id")
            fail("Expected UnsupportedOperationException")
        } catch (_: UnsupportedOperationException) { }
    }

    @Test
    fun replyTranslationModeWireRoundTrip() {
        assertEquals(ReplyTranslationMode.Bilingual, ReplyTranslationMode.fromWire(null))
        assertEquals(ReplyTranslationMode.Bilingual, ReplyTranslationMode.fromWire("bilingual"))
        assertEquals(ReplyTranslationMode.Bilingual, ReplyTranslationMode.fromWire("unknown"))
        assertEquals(ReplyTranslationMode.Translation, ReplyTranslationMode.fromWire("translation"))
    }
}
