package persona.core.domain.tasks

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Test

/** Replays spec/fixtures/handoff-todo-sync/cases.json through the Android decision. */
class HandoffTodoSyncFixtureTest {
    private val root = System.getProperty("persona.repo.root")?.let(::File)
        ?: generateSequence(File(".").canonicalFile) { it.parentFile }
            .first { File(it, "spec/fixtures/handoff-todo-sync").isDirectory }

    @Test fun sharedCases() {
        val fixture = Json.parseToJsonElement(File(root, "spec/fixtures/handoff-todo-sync/cases.json").readText()).jsonObject
        assertEquals(HANDOFF_TODO_LEGACY_GRACE_MS, fixture.getValue("grace_ms").jsonPrimitive.long)
        for (entry in fixture.getValue("cases").jsonArray) {
            val case = entry.jsonObject
            val name = case.getValue("name").jsonPrimitive.content
            val input = case.getValue("input").jsonObject
            fun longOrNull(key: String): Long? = input[key]?.takeUnless { it is JsonNull }?.jsonPrimitive?.long
            val actual = missingTodoState(
                todoId = input.getValue("todo_id").jsonPrimitive.content,
                entryWriteSeq = longOrNull("entry_write_seq"),
                placementWait = input["placement_wait"]?.takeUnless { it is JsonNull }?.jsonPrimitive?.content,
                sync = HandoffTodoSync(
                    loaded = input.getValue("loaded").jsonPrimitive.boolean,
                    syncedWriteSeq = input.getValue("synced_write_seq").jsonPrimitive.long,
                    refreshPending = input.getValue("refresh_pending").jsonPrimitive.boolean,
                    legacyRefetchDone = input.getValue("legacy_refetch_done").jsonPrimitive.boolean,
                    legacyElapsedMs = input.getValue("legacy_elapsed_ms").jsonPrimitive.long,
                ),
            )
            val expectedName = case.getValue("expected").jsonObject.getValue("state").jsonPrimitive.content
            val expected = when (expectedName) {
                "gone" -> MissingTodoState.Gone
                "placement_wait" -> MissingTodoState.PlacementWait
                else -> MissingTodoState.Starting
            }
            assertEquals(name, expected, actual)
            assertEquals(name, expected == MissingTodoState.Gone,
                case.getValue("expected").jsonObject.getValue("gone").jsonPrimitive.boolean)
        }
    }
}
