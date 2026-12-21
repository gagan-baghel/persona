package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ScheduleTagProblem
import persona.core.contracts.api.ScheduleTags
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.ScheduledTaskPatch

class ScheduleTagsContractTest {
    @Test fun normalizationMirrorsServerWhitespaceDedupAndCaseRules() {
        assertEquals(emptyList<String>(), ScheduleTags.normalize(emptyList()))
        assertEquals(
            listOf("work", "巡检", "Work", "two\nlines", "x", "\uFEFFx"),
            ScheduleTags.normalize(
                listOf(" work ", "", "  ", "巡检", "work", "Work", "two\nlines", "\u0085x\u3000", "\uFEFFx"),
            ),
        )
    }

    @Test fun validationEnforcesCodePointLengthAndPostDedupCountLimits() {
        val exact64Cjk = "巡".repeat(ScheduleTags.MAX_LENGTH)
        val tooLong65Cjk = "巡".repeat(ScheduleTags.MAX_LENGTH + 1)
        val exact64Emoji = "\uD83C\uDF17".repeat(ScheduleTags.MAX_LENGTH)
        val tooLong65Emoji = "\uD83C\uDF17".repeat(ScheduleTags.MAX_LENGTH + 1)

        assertNull(ScheduleTags.problem(listOf(exact64Cjk)))
        assertEquals(ScheduleTagProblem.TooLong, ScheduleTags.problem(listOf(tooLong65Cjk)))
        assertNull(ScheduleTags.problem(listOf(exact64Emoji)))
        assertEquals(ScheduleTagProblem.TooLong, ScheduleTags.problem(listOf(tooLong65Emoji)))

        val sixteen = (1..ScheduleTags.MAX_COUNT).map { "tag-$it" }
        assertNull(ScheduleTags.problem(sixteen))
        // Duplicates and blank entries after normalization do not count toward the 16-tag cap.
        assertNull(ScheduleTags.problem(sixteen + listOf(" tag-1 ", "tag-16", "   ")))
        assertEquals(ScheduleTagProblem.TooMany, ScheduleTags.problem(sixteen + "tag-17"))
        assertEquals(ScheduleTagProblem.TooMany, ScheduleTags.addProblem(sixteen, "tag-17"))
        assertNull(ScheduleTags.addProblem(sixteen, " tag-4 "))
    }

    @Test fun exactFilterAndDeterministicCollectionMatchServerBehavior() {
        val tasks = listOf(
            ScheduledTask(id = "legacy", title = "Legacy"),
            ScheduledTask(id = "upper", title = "Upper", tags = listOf("Work", "daily")),
            ScheduledTask(id = "lower", title = "Lower", tags = listOf("work", "daily")),
        )

        assertEquals(listOf("Work", "daily", "work"), ScheduleTags.collectTags(tasks))
        assertEquals(listOf("legacy", "upper", "lower"), ScheduleTags.filterTasks(tasks, null).map { it.id })
        assertEquals(listOf("legacy", "upper", "lower"), ScheduleTags.filterTasks(tasks, "   ").map { it.id })
        assertEquals(listOf("upper"), ScheduleTags.filterTasks(tasks, "Work").map { it.id })
        assertEquals(listOf("lower"), ScheduleTags.filterTasks(tasks, " work ").map { it.id })
        assertEquals(listOf("upper", "lower"), ScheduleTags.filterTasks(tasks, "daily").map { it.id })
        assertTrue(ScheduleTags.filterTasks(tasks, "missing").isEmpty())
    }

    @Test fun scheduledTaskDecodesLegacyMissingAndNullTagsAndEmitsSparseOrExplicitClear() {
        val legacy = JsonCodec.decodeFromString<ScheduledTask>("""{"id":"t1","title":"Morning","repeat":"daily"}""")
        val nullTags = JsonCodec.decodeFromString<ScheduledTask>("""{"id":"t2","title":"Null","tags":null}""")
        val tagged = JsonCodec.decodeFromString<ScheduledTask>("""{"id":"t3","title":"Tagged","tags":["work","巡检"]}""")

        assertEquals(emptyList<String>(), legacy.tags)
        assertEquals(emptyList<String>(), nullTags.tags)
        assertEquals(listOf("work", "巡检"), tagged.tags)

        // Existing task edit without tagsPatch omits "tags" so hub keeps existing tags.
        val untouchedEdit = tagged.copy(title = "Renamed").editable()
        assertFalse(untouchedEdit.containsKey("tags"))

        // Existing task with explicit empty tagsPatch emits "tags":[] (never stripped by encodeDefaults=false).
        val clearedEdit = tagged.copy(tags = emptyList(), tagsPatch = emptyList()).editable()
        assertEquals(JsonArray(emptyList()), clearedEdit["tags"])

        // Existing task with updated tagsPatch emits the new array.
        val replacedEdit = tagged.copy(tags = listOf("ops"), tagsPatch = listOf("ops")).editable()
        assertEquals(JsonArray(listOf(JsonPrimitive("ops"))), replacedEdit["tags"])

        // New task without tags omits "tags" for older-hub compatibility; with tags emits them.
        val newUntagged = ScheduledTask(title = "New", prompt = "Do it").editable()
        assertFalse(newUntagged.containsKey("tags"))
        val newTagged = ScheduledTask(title = "New", prompt = "Do it", tags = listOf("daily")).editable()
        assertEquals(JsonArray(listOf(JsonPrimitive("daily"))), newTagged["tags"])

        // ScheduledTaskPatch with emptyList() emits "tags":[] both via toJson() and JsonCodec.encodeToString().
        val clearPatch = ScheduledTaskPatch(tags = emptyList())
        assertEquals("""{"tags":[]}""", clearPatch.toJson().toString())
        val encodedClear = JsonCodec.parseToJsonElement(JsonCodec.encodeToString(clearPatch)).jsonObject
        assertEquals(JsonArray(emptyList()), encodedClear["tags"])

        val renamePatch = ScheduledTaskPatch(title = "Changed")
        assertFalse(renamePatch.toJson().containsKey("tags"))
        assertFalse(JsonCodec.parseToJsonElement(JsonCodec.encodeToString(renamePatch)).jsonObject.containsKey("tags"))
    }
}
