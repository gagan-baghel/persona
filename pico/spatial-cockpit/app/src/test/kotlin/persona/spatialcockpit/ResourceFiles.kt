package persona.spatialcockpit

import java.io.File
import javax.xml.parsers.DocumentBuilderFactory
import org.w3c.dom.Element

/** Reads app/src/main from a plain JVM test (Gradle sets `cockpit.mainDir`; the fallback is the module directory). */
internal object ResourceFiles {
    val mainDir: File = File(System.getProperty("cockpit.mainDir") ?: "src/main")

    /** The languages every user-visible string ships in: English (fallback), Simplified Chinese, Japanese. */
    val LANGUAGE_DIRS = listOf("values", "values-zh", "values-ja")

    fun xml(relative: String): Element {
        val file = File(mainDir, relative)
        check(file.isFile) { "Missing $file" }
        return DocumentBuilderFactory.newInstance().apply { isNamespaceAware = true }
            .newDocumentBuilder().parse(file).documentElement
    }

    /** name -> raw text of every <string> in res/<dir>/<file>. */
    fun strings(dir: String, file: String): Map<String, String> {
        val root = xml("res/$dir/$file")
        val nodes = root.getElementsByTagName("string")
        return (0 until nodes.length).associate { i ->
            val e = nodes.item(i) as Element
            e.getAttribute("name") to e.textContent
        }
    }

    private val PLACEHOLDER = Regex("%(\\d+\\$)?[-#+ 0,(]*\\d*(\\.\\d+)?[sdfxXc]")

    fun placeholders(text: String): List<String> = PLACEHOLDER.findAll(text).map { it.value }.sorted().toList()

    val CJK = Regex("[\\u3040-\\u30ff\\u3400-\\u4dbf\\u4e00-\\u9fff\\uff00-\\uffef]")
}
