package persona.spatialcockpit

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.resourceName

/** Every user-visible string exists in English, Simplified Chinese and Japanese with the same placeholders. */
class CockpitStringsTest {
    @Test
    fun everyTextKeyHasAStringInEveryLanguage() {
        for (dir in ResourceFiles.LANGUAGE_DIRS) {
            val strings = ResourceFiles.strings(dir, "strings_cockpit.xml")
            val missing = TextKey.entries.map { it.resourceName }.filterNot { it in strings }
            assertTrue("$dir/strings_cockpit.xml is missing $missing", missing.isEmpty())
            val unused = strings.keys - TextKey.entries.map { it.resourceName }.toSet()
            assertTrue("$dir/strings_cockpit.xml has keys without a TextKey: $unused", unused.isEmpty())
        }
    }

    @Test
    fun languagesHaveTheSameKeysAndPlaceholders() {
        for (file in listOf("strings_cockpit.xml", "strings.xml")) {
            val english = ResourceFiles.strings("values", file)
            for (dir in ResourceFiles.LANGUAGE_DIRS.drop(1)) {
                val other = ResourceFiles.strings(dir, file)
                assertEquals("$dir/$file keys", english.keys, other.keys)
                for ((name, text) in english) {
                    assertEquals(
                        "$dir/$file $name placeholders",
                        ResourceFiles.placeholders(text),
                        ResourceFiles.placeholders(other.getValue(name))
                    )
                }
            }
        }
    }

    @Test
    fun englishFallbackHasNoChineseOrJapanese() {
        for (file in listOf("strings_cockpit.xml", "strings.xml")) {
            val leaked = ResourceFiles.strings("values", file).filterValues { ResourceFiles.CJK.containsMatchIn(it) }
            assertTrue("values/$file: $leaked", leaked.isEmpty())
        }
    }

    @Test
    fun noStringIsBlank() {
        for (dir in ResourceFiles.LANGUAGE_DIRS) for (file in listOf("strings_cockpit.xml", "strings.xml")) {
            val blank = ResourceFiles.strings(dir, file).filterValues { it.isBlank() }.keys
            assertTrue("$dir/$file blank: $blank", blank.isEmpty())
        }
    }

    @Test
    fun kotlinSourcesCarryNoHardCodedChineseOrJapanese() {
        // Spoken-command word lists are recognition data, not display text.
        val allowed = setOf("VoiceIntent.kt")
        val offenders = File(ResourceFiles.mainDir, "kotlin").walkTopDown()
            .filter { it.isFile && it.extension == "kt" && it.name !in allowed }
            .filter { ResourceFiles.CJK.containsMatchIn(it.readText()) }
            .map { it.name }
            .toList()
        assertTrue("Move these strings to res/values*/: $offenders", offenders.isEmpty())
    }

    @Test
    fun appNameIsLocalized() {
        val names = ResourceFiles.LANGUAGE_DIRS.map { ResourceFiles.strings(it, "strings.xml").getValue("app_name") }
        assertTrue(names.all { it.startsWith("Persona") })
        assertFalse(names[0] == names[1])
    }
}
