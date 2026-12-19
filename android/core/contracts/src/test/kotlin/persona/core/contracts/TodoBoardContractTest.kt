package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.generated.TodoBoardRead
import persona.core.contracts.generated.TodoBoardSectionKey

class TodoBoardContractTest {
    @Test
    fun decodesTodoBoardReadWithServerProjectionAndManagerBoards() {
        val raw = """
            {
              "board": {
                "status_groups": [
                  {
                    "key": "needs_you",
                    "total_count": 2,
                    "visible_count": 1,
                    "entries": [
                      {
                        "todo_id": "t-1",
                        "folded_child_ids": ["t-2"],
                        "child_summary": { "total": 2, "open": 1, "needs_you": 1, "working": 0, "done": 1 },
                        "parent_title": "Launch Wave 1"
                      }
                    ]
                  },
                  {
                    "key": "future_section",
                    "total_count": 1,
                    "visible_count": 1,
                    "entries": [{ "todo_id": "t-3" }]
                  }
                ],
                "direction_groups": [
                  {
                    "direction_id": "dir-1",
                    "label": "Core",
                    "counts": { "needs_you": 1, "in_progress": 0, "pending_review": 0, "waiting": 0, "done": 0, "total": 1 },
                    "todo_ids": ["t-1"]
                  }
                ],
                "project_groups": [
                  {
                    "key": "direction:dir-1/project:apollo",
                    "direction_id": "dir-1",
                    "project": "apollo",
                    "label": "Apollo",
                    "todo_ids": ["t-1"],
                    "counts": { "total": 1, "open": 1, "needs_you": 1 }
                  }
                ],
                "counts": {
                  "needs_you": 1,
                  "in_progress": 0,
                  "open_total": 2
                }
              },
              "boards_by_manager": {
                "mgr-2": {
                  "status_groups": [],
                  "counts": { "open_total": 0 }
                }
              }
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString(TodoBoardRead.serializer(), raw)
        val board = decoded.board
        assertNotNull(board)
        assertEquals(2, board!!.statusGroups.size)
        assertEquals(TodoBoardSectionKey.NeedsYou, board.statusGroups[0].key)
        assertEquals("t-1", board.statusGroups[0].entries[0].todoId.raw)
        assertEquals(listOf("t-2"), board.statusGroups[0].entries[0].foldedChildIds?.map { it.raw })
        assertEquals(2, board.statusGroups[0].entries[0].childSummary?.total)
        assertEquals(TodoBoardSectionKey.Unknown("future_section"), board.statusGroups[1].key)
        assertEquals(1, board.projectGroups?.size)
        assertEquals("Apollo", board.projectGroups?.first()?.label)
        assertEquals(2, board.counts.openTotal)
        assertTrue(decoded.boardsByManager?.containsKey("mgr-2") == true)
    }

    @Test
    fun decodesTodoBoardMetadataFieldsAndOlderHubDefaults() {
        val raw = """
            {
              "todos": [
                {
                  "id": "t-1",
                  "title": "Ship board",
                  "project": "apollo",
                  "responsible": { "kind": "person", "name": "Alex" },
                  "parent_title": "Wave 1",
                  "child_summary": { "total": 3, "open": 2, "needs_you": 1, "working": 1, "done": 1 }
                },
                {
                  "id": "t-legacy",
                  "title": "Old hub row"
                }
              ]
            }
        """.trimIndent()

        val page = JsonCodec.decodeFromString(TodosPageResponse.serializer(), raw)
        assertEquals(2, page.todos.size)
        val rich = page.todos[0]
        assertEquals("apollo", rich.project)
        assertEquals("Alex", rich.responsible?.name)
        assertEquals("person", rich.responsible?.kind)
        assertEquals("Wave 1", rich.parentTitle)
        assertEquals(3, rich.childSummary?.total)
        assertEquals(1, rich.childSummary?.needsYou)

        val legacy = page.todos[1]
        assertNull(legacy.project)
        assertNull(legacy.responsible)
        assertNull(legacy.parentTitle)
        assertNull(legacy.childSummary)
        assertNull(page.board)
    }

    @Test
    fun todoResponsibleKindAcceptsSessionAndPersonAndConvergesUnknownValues() {
        val raw = """
            {
              "todos": [
                {
                  "id": "t-session",
                  "title": "Session owner",
                  "responsible": { "kind": "session", "name": "Builder", "machine_id": "m1", "session_id": "s1" }
                },
                {
                  "id": "t-person",
                  "title": "Person owner",
                  "responsible": { "kind": "person", "name": "Alex" }
                },
                {
                  "id": "t-future",
                  "title": "Future owner",
                  "responsible": { "kind": "external_bot", "name": "Bot" }
                }
              ]
            }
        """.trimIndent()

        val page = JsonCodec.decodeFromString(TodosPageResponse.serializer(), raw)
        assertEquals("session", page.todos[0].responsible?.kind)
        assertEquals("person", page.todos[1].responsible?.kind)
        assertEquals("unknown", page.todos[2].responsible?.kind)
        assertEquals("Bot", page.todos[2].responsible?.name)
    }
}
