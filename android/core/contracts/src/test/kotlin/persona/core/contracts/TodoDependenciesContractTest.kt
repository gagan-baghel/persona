package persona.core.contracts

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.generated.CoreTaskPrerequisite
import persona.core.contracts.generated.CoreTaskWait
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskWaitKind
import persona.core.contracts.generated.TodoID

class TodoDependenciesContractTest {
    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun decodesTodoItemTypeAfterAndPrerequisites() {
        val raw = """
            {
              "id": "todo_ship",
              "title": "Ship release",
              "item_type": "task",
              "after": ["todo_migrate", "todo_verify"],
              "prerequisite_blockers": ["todo_migrate"],
              "prerequisites": [
                {"todo_id": "todo_migrate", "title": "Run DB migration", "done": false},
                {"todo_id": "todo_verify", "title": "Verify staging", "done": true}
              ]
            }
        """.trimIndent()
        val decoded = json.decodeFromString(Todo.serializer(), raw)
        assertEquals("task", decoded.itemType)
        assertEquals(listOf("todo_migrate", "todo_verify"), decoded.after)
        assertEquals(listOf("todo_migrate"), decoded.prerequisiteBlockers)
        assertEquals(
            listOf(
                TaskPrerequisite(todoId = TodoID("todo_migrate"), title = "Run DB migration", done = false),
                TaskPrerequisite(todoId = TodoID("todo_verify"), title = "Verify staging", done = true),
            ),
            decoded.prerequisites,
        )
    }

    @Test
    fun omitsItemTypeCleanlyForOlderHubs() {
        val decoded = json.decodeFromString(Todo.serializer(), """{"id":"todo_1","title":"Plain reminder"}""")
        assertNull(decoded.itemType)
        assertEquals(emptyList<String>(), decoded.after)
    }

    @Test
    fun decodesCoreTaskWaitBlockedByTitles() {
        val raw = """
            {
              "kind": "dependency",
              "blocked_by": [
                {"id": "todo_1", "title": "Migrate auth table"},
                {"id": "todo_2", "title": "Publish SDK"}
              ]
            }
        """.trimIndent()
        val wait = json.decodeFromString(CoreTaskWait.serializer(), raw)
        assertEquals(TaskWaitKind.Dependency, wait.kind)
        assertEquals(
            listOf(
                CoreTaskPrerequisite(id = TaskID("todo_1"), title = "Migrate auth table"),
                CoreTaskPrerequisite(id = TaskID("todo_2"), title = "Publish SDK"),
            ),
            wait.blockedBy,
        )
    }
}
