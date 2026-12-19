package persona.core.domain.views

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.JsonCodec

class QuestionContextViewTest {
    @Test fun keepsStaticEvidenceWithoutTheRootModelOrPageControls() {
        val raw = JsonCodec.parseToJsonElement("""{
            "fallback":"The first option is faster.","model":{"count":3},"display_mode":"fullscreen",
            "tabs":{"items":[{"value":"review"}]},"pages":{"more":{}},
            "sections":[{"items":[{"type":"text","text":"First option: 3 seconds"}]}]
        }""")
        val evidence = requireNotNull(AssistantCards.parseQuestionContext(raw))
        val view = requireNotNull(evidence.view)
        assertEquals("The first option is faster.", evidence.fallback)
        assertEquals("First option: 3 seconds", view.sections.single().items.single().text)
        assertNull(view.model)
        assertNull(view.tabs)
        assertNull(view.displayMode)
        assertEquals(QuestionContextView(evidence.fallback, null), AssistantCards.parseQuestionContext(raw, includeView = false))
    }

    @Test fun malformedSectionsAndBoundValuesKeepOnlyThePlainFallback() {
        for (sections in listOf("false", "[false]", """[{"items":[true]}]""",
            """[{"items":[{"type":"text","text":{"${'$'}expr":["get","count"]}}]}]""")) {
            val raw = JsonCodec.parseToJsonElement("""{"fallback":"Evidence summary","sections":$sections}""")
            assertEquals(QuestionContextView("Evidence summary", null), AssistantCards.parseQuestionContext(raw))
        }
        for (raw in listOf("null", "true", "[]", """"broken JSON"""", """{"fallback":42}""", """{"fallback":" "}""")) {
            assertNull(AssistantCards.parseQuestionContext(JsonCodec.parseToJsonElement(raw)))
        }
    }
}
