package persona.core.contracts

import java.util.Locale
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class InboxFoldersTest {
    private val enUs = Locale.US

    @Test fun normalizeFolderMirrorsServerAndWebRules() {
        val cases = listOf(
            "" to "",
            " \t/ . /../ " to "",
            " /Work// Alerts / " to "Work/Alerts",
            "../Work\\Build   Bot/./" to "Work/Build Bot",
            "A\u0000\u001F\u007F\u009FB/C\r\nD" to "A B/C D",
            "\u00A0A\u0085\u2003B\u202F/\u3000C\u2028" to "A B/C",
            "\uFEFFA/\u200DB" to "\uFEFFA/\u200DB",
            "A/\u0301B" to "A/\u0301B",
            "a/b//c/../d/./e/f/g" to "a/b/c/d/e/f",
            "工作/告警" to "工作/告警",
        )
        for ((input, expected) in cases) {
            val actual = InboxFolders.normalizeFolder(input)
            assertEquals("input=$input", expected, actual)
            assertEquals("idempotent=$expected", actual, InboxFolders.normalizeFolder(actual))
        }
    }

    @Test fun normalizeFolderClipsAtFortyCodePointsAndTwoHundredUtf8Bytes() {
        val cjk40 = "工".repeat(40)
        assertEquals("$cjk40/告警", InboxFolders.normalizeFolder("${cjk40}作/告警"))

        val almostFull = "x".repeat(39)
        assertEquals("$almostFull/Next", InboxFolders.normalizeFolder("$almostFull more/Next"))

        val atLimit = "$cjk40/${"作".repeat(26)}A"
        assertEquals(200, atLimit.toByteArray(Charsets.UTF_8).size)
        assertEquals(atLimit, InboxFolders.normalizeFolder(atLimit))
        assertEquals(atLimit, InboxFolders.normalizeFolder("$atLimit/x/y"))
        assertEquals(cjk40, InboxFolders.normalizeFolder("${atLimit}B/x"))
        assertEquals(cjk40, InboxFolders.normalizeFolder("$cjk40/$cjk40/fits"))
    }

    @Test fun inFolderFilterMatchesBranchAndUnfiledOnly() {
        assertEquals("/", InboxFolders.UNFILED_FILTER)
        assertTrue(InboxFolders.inFolderFilter(null, ""))
        assertTrue(InboxFolders.inFolderFilter("work", ""))
        assertTrue(InboxFolders.inFolderFilter(null, "/"))
        assertTrue(InboxFolders.inFolderFilter("", "/"))
        assertFalse(InboxFolders.inFolderFilter("work", "/"))
        assertFalse(InboxFolders.inFolderFilter(null, "work"))
        assertTrue(InboxFolders.inFolderFilter("work", "work"))
        assertTrue(InboxFolders.inFolderFilter("work/alerts", "work"))
        assertFalse(InboxFolders.inFolderFilter("workshop", "work"))
        assertFalse(InboxFolders.inFolderFilter("Work/alerts", "work"))
        assertFalse(InboxFolders.inFolderFilter("work", "work/alerts"))
        assertFalse(InboxFolders.inFolderFilter("e\u0301/alerts", "é"))
    }

    @Test fun folderNamesCrumbsChildrenUnfiledAndKnownFolders() {
        assertEquals("", InboxFolders.folderName(""))
        assertEquals("", InboxFolders.folderName("/"))
        assertEquals("Projects", InboxFolders.folderName("Projects"))
        assertEquals("Build", InboxFolders.folderName("Projects/Alerts/Build"))
        assertEquals(emptyList<FolderCrumb>(), InboxFolders.folderCrumbs(""))
        assertEquals(emptyList<FolderCrumb>(), InboxFolders.folderCrumbs("/"))
        assertEquals(
            listOf(
                FolderCrumb("Projects", "Projects"),
                FolderCrumb("Alerts", "Projects/Alerts"),
                FolderCrumb("Build", "Projects/Alerts/Build"),
            ),
            InboxFolders.folderCrumbs("Projects/Alerts/Build"),
        )

        val items = listOf(
            InboxFolderItemFields(folder = "work/alerts/engine"),
            InboxFolderItemFields(folder = "work/alerts/ci"),
            InboxFolderItemFields(folder = "work/alerts", doneAt = "2026-11-09T08:00:00Z"),
            InboxFolderItemFields(folder = "work"),
            InboxFolderItemFields(folder = "workshop/notes"),
            InboxFolderItemFields(folder = "Projects/notes"),
            InboxFolderItemFields(folderBy = InboxFolderBy.USER),
            InboxFolderItemFields(folder = "", doneAt = "2026-11-09T08:01:00Z"),
            InboxFolderItemFields(),
        )

        assertEquals(
            listOf(
                FolderNode(path = "Projects", name = "Projects", count = 1, open = 1),
                FolderNode(path = "work", name = "work", count = 4, open = 3),
                FolderNode(path = "workshop", name = "workshop", count = 1, open = 1),
            ),
            InboxFolders.childFolders(items, "", enUs),
        )
        assertEquals(
            listOf(FolderNode(path = "work/alerts", name = "alerts", count = 3, open = 2)),
            InboxFolders.childFolders(items, "work", enUs),
        )
        assertEquals(
            listOf("ci", "engine"),
            InboxFolders.childFolders(items, "work/alerts", enUs).map { it.name },
        )
        assertTrue(InboxFolders.childFolders(items, "work/alerts/ci", enUs).isEmpty())
        assertTrue(InboxFolders.childFolders(items, InboxFolders.UNFILED_FILTER, enUs).isEmpty())
        assertEquals(UnfiledSummary(count = 3, open = 2), InboxFolders.unfiledCount(items))
        assertEquals(UnfiledSummary(count = 0, open = 0), InboxFolders.unfiledCount(emptyList()))
        assertEquals(
            listOf("Projects", "Projects/notes", "work", "work/alerts", "work/alerts/ci", "work/alerts/engine", "workshop", "workshop/notes"),
            InboxFolders.knownFolders(items, locale = enUs),
        )
    }

    @Test fun decodesFolderAndFolderByWithOldHubCompatibility() {
        val modelObj = JsonCodec.parseToJsonElement("""{"id":"i1","folder":"work/alerts/engine","folder_by":"model"}""").jsonObject
        val modelFields = inboxEventFields(modelObj)
        assertEquals("work/alerts/engine", modelFields.folder)
        assertEquals(InboxFolderBy.MODEL, modelFields.folderBy)
        assertFalse(modelFields.present)

        val userUnfiled = JsonCodec.parseToJsonElement("""{"id":"i2","folder":"","folder_by":"user"}""").jsonObject
        val unfiledFields = inboxEventFields(userUnfiled)
        assertEquals("", unfiledFields.folder)
        assertEquals(InboxFolderBy.USER, unfiledFields.folderBy)

        val futureBy = JsonCodec.parseToJsonElement("""{"id":"i3","folder":"work/ci","folder_by":"rule"}""").jsonObject
        assertEquals("rule", inboxEventFields(futureBy).folderBy)

        val legacy = JsonCodec.parseToJsonElement("""{"id":"legacy"}""").jsonObject
        val legacyFields = inboxEventFields(legacy)
        assertNull(legacyFields.folder)
        assertNull(legacyFields.folderBy)

        val decoded = JsonCodec.decodeFromString(
            InboxFolderItemFields.serializer(),
            """{"folder":"work/builds","folder_by":"user","done_at":"2026-11-09T08:00:00Z"}""",
        )
        assertEquals(InboxFolderItemFields("work/builds", "user", "2026-11-09T08:00:00Z"), decoded)
        assertEquals(
            InboxFolderItemFields(),
            JsonCodec.decodeFromString(InboxFolderItemFields.serializer(), """{}"""),
        )
    }

    @Test fun serializesAllThreeFolderMoveIntentsIncludingExplicitJsonNull() {
        assertEquals(
            """{"folder":"work/alerts"}""",
            JsonCodec.encodeToString(InboxFolderMove.serializer(), InboxFolderMove.Set("work/alerts")),
        )
        assertEquals(
            """{"folder":""}""",
            JsonCodec.encodeToString(InboxFolderMove.serializer(), InboxFolderMove.Unfiled),
        )
        // JsonCodec has explicitNulls = false and encodeDefaults = false; LetAiDecide MUST still emit {"folder":null}.
        assertEquals(
            """{"folder":null}""",
            JsonCodec.encodeToString(InboxFolderMove.serializer(), InboxFolderMove.LetAiDecide),
        )
        assertEquals(JsonNull, InboxFolderMove.LetAiDecide.toWireJson()["folder"])
        assertEquals(JsonPrimitive(""), InboxFolderMove.Unfiled.toWireJson()["folder"])
        assertEquals(JsonPrimitive("work/ci"), InboxFolderMove.Set("work/ci").toWireJson()["folder"])
    }

    @Test fun settingsPatchOmitsNullFieldsAndKeepsExplicitFalseOrEmptyRules() {
        assertEquals(JsonObject(mapOf("enabled" to JsonPrimitive(true))), InboxFolderSettingsPatch(enabled = true).toWireJson())
        assertEquals(JsonObject(mapOf("rules" to JsonPrimitive("Keep alerts"))), InboxFolderSettingsPatch(rules = "Keep alerts").toWireJson())
        assertEquals(
            JsonObject(mapOf("enabled" to JsonPrimitive(false), "rules" to JsonPrimitive(""))),
            InboxFolderSettingsPatch(enabled = false, rules = "").toWireJson(),
        )
    }
}
