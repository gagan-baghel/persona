package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class InteractionContextViewTest {
    @Test fun evidenceRoundTripsWithTheOriginalQuestion() {
        val raw = """{"fallback":"The first option is faster.","sections":[{"items":[{"type":"text","text":"First option: 3 seconds"}]}]}"""
        val card = JsonCodec.decodeFromString<Interaction>("""{"id":"request","kind":"question","context_view":$raw}""")
        assertEquals(JsonCodec.parseToJsonElement(raw), card.contextView)
        val encoded = JsonCodec.encodeToString(card)
        assertTrue(encoded.contains("\"context_view\":"))
        assertEquals(card, JsonCodec.decodeFromString<Interaction>(encoded))
    }

    @Test fun missingAndMalformedEvidenceCannotDiscardTheQuestionOrItsChoices() {
        val question = """{"id":"request","kind":"question","questions":[{"question":"Which option?","options":[{"label":"First"}]}]"""
        val older = JsonCodec.decodeFromString<Interaction>("$question}")
        assertNull(older.contextView)
        for (bad in listOf("false", "[]", "null", "\"broken JSON\"", """{"sections":false,"fallback":42}""")) {
            val card = JsonCodec.decodeFromString<Interaction>("""$question,"context_view":$bad}""")
            assertEquals(older, card.copy(contextView = null))
            assertEquals("First", card.questions!!.single().options.single().label)
        }
    }
}
