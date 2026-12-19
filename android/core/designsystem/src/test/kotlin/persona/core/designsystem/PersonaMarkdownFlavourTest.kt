package persona.core.designsystem

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.intellij.markdown.html.HtmlGenerator
import org.intellij.markdown.html.entities.EntityConverter
import org.intellij.markdown.parser.MarkdownParser
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class PersonaMarkdownFlavourTest {
    private val flavour = PersonaGfmFlavourDescriptor()
    private val parser = MarkdownParser(flavour)

    @Test fun sharedStrikethroughFixtures() {
        val root = File(System.getProperty("persona.repo.root"))
        val fixtureFile = File(root, "spec/fixtures/markdown/strikethrough.json")
        val cases = Json.parseToJsonElement(fixtureFile.readText())
            .jsonObject.getValue("cases").jsonArray
        assertTrue(cases.isNotEmpty())

        for (element in cases) {
            val obj = element.jsonObject
            val name = obj.getValue("name").jsonPrimitive.content
            val markdown = obj.getValue("input").jsonObject.getValue("markdown").jsonPrimitive.content
            val expected = obj.getValue("expected").jsonObject
            val expectedStruck = expected.getValue("struck").jsonArray.map { it.jsonPrimitive.content }
            val expectedText = expected.getValue("text").jsonPrimitive.content

            val tree = parser.buildMarkdownTreeFromString(markdown)
            val html = HtmlGenerator(markdown, tree, flavour).generateHtml()
            val struck = Regex("<span class=\"user-del\">(.*?)</span>")
                .findAll(html)
                .map { stripTagsAndDecode(it.groupValues[1]) }
                .toList()
            val struckNodes = collectStruckNodes(markdown, tree)
            val text = stripTagsAndDecode(html).trim()

            assertEquals("$name ast struck (html=$html)", expectedStruck, struckNodes)
            assertEquals("$name struck (html=$html)", expectedStruck, struck)
            assertEquals("$name text (html=$html)", expectedText, text)
            if (name == "tilde_in_link_label_and_url") {
                assertTrue("missing expected href in $html", html.contains("href=\"https://example.com/~user/a~b\""))
            }
        }
    }

    private fun collectStruckNodes(source: String, node: org.intellij.markdown.ast.ASTNode): List<String> {
        val out = mutableListOf<String>()
        fun walk(n: org.intellij.markdown.ast.ASTNode) {
            if (n.type == org.intellij.markdown.flavours.gfm.GFMElementTypes.STRIKETHROUGH) {
                val raw = source.substring(n.startOffset, n.endOffset)
                out += raw.removePrefix("~~").removeSuffix("~~")
                return
            }
            for (c in n.children) walk(c)
        }
        walk(node)
        return out
    }

    private fun stripTagsAndDecode(html: String): String {
        val plain = Regex("<[^>]+>").replace(html, "")
        return EntityConverter.replaceEntities(plain, processEntities = true, processEscapes = false)
    }
}
