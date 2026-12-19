package persona.core.inbox

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.LarkFeatures

/** A hub that reads Feishu documents through its own lark-cli (`lark_docs`, #22873), and the tree it answers with. */
class LarkDocsFeatureTest {
    private val docsOnly = LarkFeatures.of(setOf("client_ops", "lark_docs"))

    @Test fun documentsOpenInTheReaderOnAHubWithLarkDocs() {
        assertEquals(LarkNativeLink.Document("https://example.feishu.cn/docx/token"),
            larkNativeLink("https://example.feishu.cn/docx/token", docsOnly))
        // The feed is still the extension's.
        assertNull(larkNativeLink("https://example.feishu.cn/minutes/obcn123", docsOnly))
        assertNull(larkNativeLink("https://example.feishu.cn/docx/token", LarkFeatures.of(setOf("client_ops"))))
    }

    @Test fun aTableKeepsItsRowsAndCells() {
        val tree = Json.parseToJsonElement("""
            {"title":"T","content":{"type":"doc","content":[{"type":"table","content":[
              {"type":"tableRow","content":[{"type":"tableHeader","content":[{"type":"paragraph","content":[{"type":"text","text":"Head"}]}]}]},
              {"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Cell"}]}]}]}
            ]}]}}
        """) as JsonObject
        val table = parseLarkDocument(tree).blocks.single()
        assertEquals("table", table.kind)
        assertEquals(listOf(listOf("tableHeader"), listOf("tableCell")), table.children.map { row -> row.children.map { it.kind } })
        assertEquals("Cell", table.children[1].children[0].children.single().text)
    }

    // What the hub's lark-cli read answers for a callout, a quote, people, a document reference and marks (iOS FeishuDocsInline).
    @Test fun aDocumentKeepsItsMarksMentionsAndContainers() {
        val tree = Json.parseToJsonElement("""
            {"title":"T","content":{"type":"doc","content":[
              {"type":"callout","attrs":{"emoji":"📀","backgroundColor":"#fff5eb"},"content":[
                {"type":"paragraph","content":[{"type":"text","text":"Author: ","marks":[{"type":"bold"}]},
                  {"type":"mention","attrs":{"kind":"user","label":"Example Person","userId":"ou_1"},"marks":[{"type":"bold"}]}]},
                {"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"quoted"}]}]}
              ]},
              {"type":"paragraph","content":[
                {"type":"text","text":"see ","marks":[{"type":"italic"},{"type":"strike"}]},
                {"type":"text","text":"here","marks":[{"type":"link","attrs":{"href":"https://example.feishu.cn/docx/A1"}}]},
                {"type":"text","text":" x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}},{"type":"code"}]},
                {"type":"mention","attrs":{"kind":"doc","label":"Other doc","href":"https://example.feishu.cn/docx/D1"}}
              ]},
              {"type":"image","attrs":{"caption":"","alt":"A chart of sales"}}
            ]}}
        """) as JsonObject
        val (callout, paragraph, image) = parseLarkDocument(tree).blocks
        assertEquals("callout", callout.kind)
        assertEquals("📀", callout.emoji)
        assertEquals("#fff5eb", callout.background)
        val author = callout.children[0]
        assertEquals("Author: @Example Person", author.text)
        assertEquals(LarkDocumentSpan("@Example Person", setOf("bold"), mention = "user"), author.spans[1])
        assertEquals("blockquote", callout.children[1].kind)
        assertEquals("quoted", callout.children[1].children.single().text)
        assertEquals(listOf(
            LarkDocumentSpan("see ", setOf("italic", "strike")),
            LarkDocumentSpan("here", href = "https://example.feishu.cn/docx/A1"),
            // A link that is not http(s) keeps its text and loses the link.
            LarkDocumentSpan(" x", setOf("code")),
            LarkDocumentSpan("📄 Other doc", href = "https://example.feishu.cn/docx/D1", mention = "doc"),
        ), paragraph.spans)
        // A picture lark-cli cannot give: its description for the placeholder.
        assertEquals(LarkDocumentBlock("image", "A chart of sales"), image)
    }
}
