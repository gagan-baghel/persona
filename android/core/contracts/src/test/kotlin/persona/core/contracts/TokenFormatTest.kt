package persona.core.contracts

import java.io.File
import java.util.Locale
import kotlinx.serialization.json.*
import org.junit.Assert.assertEquals
import org.junit.Test

class TokenFormatTest {
    @Test fun sharedCasesInEveryLanguage() {
        val root = File(System.getProperty("persona.repo.root"))
        val cases = Json.parseToJsonElement(File(root, "spec/fixtures/token-count/cases.json").readText())
            .jsonObject.getValue("cases").jsonArray
        val before = Locale.getDefault()
        try {
            for (locale in listOf(Locale.ENGLISH, Locale.SIMPLIFIED_CHINESE, Locale.JAPANESE)) {
                Locale.setDefault(locale)
                for (case in cases) {
                    val obj = case.jsonObject
                    val count = obj.getValue("input").jsonObject.getValue("tokens").jsonPrimitive.long
                    val expected = obj.getValue("expected").jsonObject.getValue("text").jsonPrimitive.content
                    assertEquals("${obj.getValue("name").jsonPrimitive.content} ($locale)", expected, TokenFormat.count(count))
                }
            }
        } finally {
            Locale.setDefault(before)
        }
    }

    @Test fun handlesTheFullLongRange() {
        assertEquals("9220000T", TokenFormat.count(Long.MAX_VALUE))
        assertEquals("-9220000T", TokenFormat.count(Long.MIN_VALUE))
    }
}
