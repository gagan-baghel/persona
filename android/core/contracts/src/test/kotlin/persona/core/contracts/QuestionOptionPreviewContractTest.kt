package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class QuestionOptionPreviewContractTest {
    @Test fun decodesAndRoundTripsOptionPreviewsWhilePreservingLegacyCompatibility() {
        val raw = """{
          "id":"q_preview",
          "kind":"question",
          "tool_name":"AskUserQuestion",
          "questions":[
            {
              "question":"Which layout should we use?",
              "header":"Layout",
              "multi_select":false,
              "options":[
                {
                  "label":"Compact list",
                  "description":"Dense rows with inline status",
                  "preview":"  +------------------+\n  | [x] Build  done  |\n  | [ ] Tests  wait  |\n  +------------------+",
                  "unknown_future_field":true
                },
                {
                  "label":"Null preview",
                  "description":"Explicit null from hub",
                  "preview":null
                },
                {
                  "label":"Legacy option",
                  "description":"No preview field"
                }
              ]
            }
          ]
        }"""

        val card = JsonCodec.decodeFromString<Interaction>(raw)
        val options = checkNotNull(card.questions).single().options
        assertEquals(3, options.size)
        assertEquals(
            "  +------------------+\n  | [x] Build  done  |\n  | [ ] Tests  wait  |\n  +------------------+",
            options[0].preview,
        )
        assertNull(options[1].preview)
        assertNull(options[2].preview)

        val encoded = JsonCodec.encodeToString(card)
        assertEquals(card, JsonCodec.decodeFromString<Interaction>(encoded))

        val legacyEncoded = JsonCodec.encodeToString(QuestionOption(label = "Legacy option", description = "No preview"))
        assertFalse("legacy option without preview omits preview key", legacyEncoded.contains("\"preview\""))

        val withPreviewEncoded = JsonCodec.encodeToString(
            QuestionOption(label = "Snippet", preview = "```kt\nval x = 1\n```"),
        )
        assertTrue(withPreviewEncoded.contains("\"preview\""))
        assertEquals(
            QuestionOption(label = "Snippet", preview = "```kt\nval x = 1\n```"),
            JsonCodec.decodeFromString<QuestionOption>(withPreviewEncoded),
        )
    }
}
