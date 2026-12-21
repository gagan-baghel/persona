package persona.module.voice

import java.io.File
import java.nio.file.Files
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice

/** The picked voices live in the pairing's own directory and go with it. */
class VoicePrefsTest {
    private val root: File = Files.createTempDirectory("voice-prefs").toFile()

    @After fun clean() {
        AssistantManagerChoice.reset()
        root.deleteRecursively()
    }

    @Test fun eachExtensionKeepsItsVoiceInThePairingsDirectory() {
        File(root, "hub-data/hub-1/gen-1").mkdirs()
        val prefs = VoicePrefs.of(root, "hub-1/gen-1")
        assertNull(prefs.voice("voice"))
        prefs.setVoice("voice", "soft")
        prefs.setVoice("radio", "calm")
        prefs.setVoice("voice", "bright")
        assertEquals("bright", prefs.voice("voice"))
        assertEquals("calm", VoicePrefs.of(root, "hub-1/gen-1").voice("radio"))
        assertEquals("Another pairing has its own", null, VoicePrefs.of(root, "hub-1/gen-2").voice("voice"))
        assertFalse("No temporary file left", File(root, "hub-data/hub-1/gen-1/voice.json.tmp").exists())
    }

    @Test fun anErasedPairingIsNeverRecreated() {
        val prefs = VoicePrefs.of(root, "hub-1/gone")
        prefs.setVoice("voice", "soft")
        assertFalse(File(root, "hub-data/hub-1/gone").exists())
        assertNull(prefs.voice("voice"))
    }

    @Test fun aDamagedFileReadsAsNothingPicked() {
        val directory = File(root, "hub-data/hub-1/gen-1").apply { mkdirs() }
        File(directory, "voice.json").writeText("{not json")
        val prefs = VoicePrefs.of(root, "hub-1/gen-1")
        assertNull(prefs.voice("voice"))
        prefs.setVoice("voice", "soft")
        assertEquals("soft", prefs.voice("voice"))
        File(directory, "voice.json").writeText("""{"voice":7,"other":null,"radio":"calm"}""")
        assertEquals("7", prefs.voice("voice"))
        assertNull(prefs.voice("other"))
        assertEquals("calm", prefs.voice("radio"))
    }

    @Test fun preferenceKeysKeepDefaultUnchangedAndScopeNonDefaultByManager() {
        assertEquals("voice", VoicePrefs.key("voice", manager = null, defaultManagerId = null))
        assertEquals("voice", VoicePrefs.key("voice", manager = "", defaultManagerId = null))
        assertEquals("voice", VoicePrefs.key("voice", manager = "assistant", defaultManagerId = null))
        assertEquals("voice", VoicePrefs.key("voice", manager = "assistant", defaultManagerId = "assistant"))
        assertEquals("voice@m-2", VoicePrefs.key("voice", manager = "m-2", defaultManagerId = null))
        assertEquals("voice@m-2", VoicePrefs.key("voice", manager = "m-2", defaultManagerId = "assistant"))
        assertEquals("voice", VoicePrefs.key("voice", manager = "m-1", defaultManagerId = "m-1"))
        assertEquals("voice@assistant", VoicePrefs.key("voice", manager = "assistant", defaultManagerId = "m-1"))
    }

    @Test fun twoManagersKeepSeparateVoicesAndDefaultReadsLegacyKey() {
        val directory = File(root, "hub-data/hub-1/gen-1").apply { mkdirs() }
        // Legacy preference saved before multi-manager support under plain extension id.
        File(directory, "voice.json").writeText("""{"voice":"cedar"}""")
        val prefs = VoicePrefs.of(root, "hub-1/gen-1") { "assistant" }

        assertEquals("cedar", prefs.voice("voice"))
        assertEquals("cedar", prefs.voice("voice", manager = "assistant"))
        assertNull("Non-default manager does not inherit default manager's picked voice", prefs.voice("voice", manager = "m-2"))

        prefs.setVoice("voice", "marin", manager = "m-2")
        prefs.setVoice("voice", "breeze", manager = "m-3")
        assertEquals("cedar", prefs.voice("voice"))
        assertEquals("cedar", prefs.voice("voice", manager = "assistant"))
        assertEquals("marin", prefs.voice("voice", manager = "m-2"))
        assertEquals("breeze", prefs.voice("voice", manager = "m-3"))

        // Verify persisted JSON keeps plain key for default and `<id>@<manager>` for non-default managers.
        val raw = File(directory, "voice.json").readText()
        assertEquals(true, raw.contains("\"voice\":\"cedar\""))
        assertEquals(true, raw.contains("\"voice@m-2\":\"marin\""))
        assertEquals(true, raw.contains("\"voice@m-3\":\"breeze\""))
    }
}
