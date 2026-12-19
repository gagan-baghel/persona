package persona.core.contracts

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class WorkspaceBoardContractTest {
    @Test fun decodesBoardStateAndCoercesClosedWireEnums() {
        val raw = """
            {
              "revision": 7,
              "columns": [{"id":"todo","title":"To do"},{"id":"doing","title":"Doing"}],
              "cards": [
                {
                  "id":"card_1","machine_id":"m1","workspace_id":"ws_1","title":"Persona",
                  "cwd":"/home/dev/persona","source":"paseo","source_id":"src_1","branch":"main",
                  "column_id":"doing","pinned":true,"archived":false
                }
              ],
              "can_write": true,
              "batch_cards": true,
              "activity": true
            }
        """.trimIndent()
        val board = JsonCodec.decodeFromString<WorkspaceBoardState>(raw)
        assertEquals(7L, board.revision)
        assertEquals(2, board.columns.size)
        assertEquals(1, board.cards.size)
        assertTrue(board.canWrite)
        assertTrue(board.batchCards)
        assertTrue(board.activity)
        assertTrue(board.cards[0].pinned)
        assertEquals("main", board.cards[0].branch)

        val unknownMutation = JsonCodec.decodeFromString<WorkspaceBoardMutation>(
            """{"revision":1,"action":"future_action","desktop_app":"future_app"}""",
        )
        assertEquals("unknown", unknownMutation.action)
        assertEquals("unknown", unknownMutation.desktopApp)

        val unknownChange = JsonCodec.decodeFromString<WorkspaceBoardActivityChange>(
            """{"kind":"future_kind","title":"X"}""",
        )
        assertEquals(WorkspaceBoardActivityKind.UNKNOWN, unknownChange.kind)
    }

    @Test fun parsesOffsetActivityTimestampsViaParseTime() {
        val raw = """
            {
              "entries": [
                {"revision":"42","at":"2026-12-03T23:45:00+08:00","change_count":2,"card_count":1,"kinds":["card_updated"]}
              ],
              "latest_revision":"42",
              "oldest_revision":"1",
              "retention_limit":500
            }
        """.trimIndent()
        val page = JsonCodec.decodeFromString<WorkspaceBoardActivityPage>(raw)
        assertEquals(1, page.entries.size)
        assertEquals("42", page.latestRevision)
        assertEquals(parseTime("2026-12-03T15:45:00Z")!!.toEpochMilli(), page.entries[0].atEpochMillis())
    }

    @Test fun encodesBatchCardsWithStrictKeysOnly() {
        val mutation = WorkspaceBoardMutation(
            revision = 12L,
            action = WorkspaceBoardAction.BATCH_CARDS,
            id = "ignored_id",
            changes = listOf(
                WorkspaceBoardCardChange(id = "c1", columnId = "done", pinned = true),
            ),
        )
        val obj = JsonCodec.parseToJsonElement(WorkspaceBoardWire.encodeMutation(mutation)) as JsonObject
        assertEquals(setOf("revision", "action", "changes"), obj.keys)
        assertEquals(12L, obj["revision"]!!.jsonPrimitive.content.toLong())
        assertEquals("batch_cards", obj["action"]!!.jsonPrimitive.content)
        val firstChange = obj["changes"]!!.jsonArray[0].jsonObject
        assertEquals(setOf("id", "column_id", "pinned"), firstChange.keys)
        assertFalse("archived" in firstChange)
    }

    @Test fun decodesAndRoundTripsWorkspaceBoardServerEvents() {
        val boardEvent = ServerEvent.decode("""{"type":"workspace_board","revision":99,"manager":"assistant"}""") as WorkspaceBoardEvent
        assertEquals(99L, boardEvent.revision)
        assertEquals("assistant", boardEvent.manager)

        val settingsEvent = ServerEvent.decode("""{"type":"workspace_board_settings","enabled":true}""") as WorkspaceBoardSettingsEvent
        assertEquals(true, settingsEvent.enabled)
        assertNull(settingsEvent.manager)

        val reencoded = JsonCodec.encodeToString(ServerEvent.serializer(), settingsEvent)
        val roundTripped = ServerEvent.decode(reencoded) as WorkspaceBoardSettingsEvent
        assertEquals(true, roundTripped.enabled)
    }
}
