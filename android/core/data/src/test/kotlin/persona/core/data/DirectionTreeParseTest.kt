package persona.core.data

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DirectionCounts
import persona.core.contracts.DirectionTaskState
import persona.core.contracts.ExternalDirection
import persona.core.contracts.SessionKey

// GET /api/v1/assistant/directions/tree (#4352): read as the hub built it, nothing regrouped or recounted.
class DirectionTreeParseTest {
    private fun json(text: String): JsonObject = Json.parseToJsonElement(text).jsonObject

    @Test fun readsDirectionsTasksAgentsAndChildren() {
        val tree = directionTreeOf(json("""{"directions": [
            {"id": "lead", "name": " Product ", "counts": {"working": 2, "needs_you": 1, "stuck": 0, "review": 3}, "running": true,
             "tasks": [{"id": "t1", "title": "Ship", "state": "needs_you", "agents": [
                {"machine_id": "m", "session_id": "s1", "title": "Claude", "agent": "claude", "state": "working",
                 "children": [{"machine_id": "m", "session_id": "s1@x", "title": "Search", "state": "working"}]}
             ]}, {"id": "t2", "title": "Later", "state": "something_new", "agents": []}]},
            {"id": "main", "name": "", "secretary": true, "counts": {"working": 0, "needs_you": 0, "stuck": 0, "review": 0}, "tasks": []}
        ]}"""))!!
        assertEquals(listOf("lead", "main"), tree.directions.map { it.id })
        val lead = tree.directions.first()
        assertEquals("Product", lead.name)
        assertFalse(lead.secretary)
        assertEquals(DirectionCounts(working = 2, needsYou = 1, stuck = 0, review = 3), lead.counts)
        assertEquals(DirectionTaskState.NeedsYou, lead.tasks[0].state)
        assertEquals(DirectionTaskState.Working, lead.tasks[1].state)
        val agent = lead.tasks[0].agents.single()
        assertEquals("claude", agent.agent)
        assertEquals("s1@x", agent.children.single().sessionId)
        assertTrue(tree.directions.last().secretary)
        assertEquals("main", tree.secretary?.id)
        assertTrue(tree.conversations.isEmpty())
    }

    @Test fun aPlannedPieceReadsAsNotStartedAndItsCountIsKept() {
        // #5860: a leader's piece no Agent has ever worked on is "planned"; an older hub omits the count, which reads 0.
        val tree = directionTreeOf(json("""{"directions": [
            {"id": "lead", "name": "Product", "counts": {"working": 1, "needs_you": 0, "stuck": 0, "review": 0, "planned": 2},
             "tasks": [{"id": "t1", "title": "Ship", "state": "working"},
                       {"id": "t2", "title": "Piece", "state": "planned"}]}
        ]}"""))!!
        val lead = tree.directions.single()
        assertEquals(2, lead.counts.planned)
        assertEquals(DirectionTaskState.Planned, lead.tasks[1].state)
        assertEquals(persona.core.contracts.CoreText.Key.DirectionPlanned, lead.tasks[1].state.label)
    }

    @Test fun runningIsTheHubsAndAnOlderHubReadsTheWorkingCount() {
        // #6626: as the hub sent it, whatever the counts; a hub without it spins on a working task, as the rows did before
        fun running(direction: String) = directionTreeOf(json("""{"directions": [$direction]}"""))!!.directions.single().running
        assertFalse(running("""{"id": "a", "counts": {"working": 3}, "running": false}"""))
        assertTrue(running("""{"id": "a", "counts": {"needs_you": 1}, "running": true}"""))
        assertTrue(running("""{"id": "a", "counts": {"working": 1}}"""))
        assertFalse(running("""{"id": "a", "counts": {"needs_you": 1}}"""))
        assertFalse(running("""{"id": "a"}"""))
    }

    @Test fun outsideDirectionsRequireTheMarkerAndKeepIncompleteTargetsVisible() {
        val tree = directionTreeOf(json("""{"directions": [
            {"id": "bound", "name": "Outside work", "external": true, "machine_id": "work", "session_id": "agent"},
            {"id": "targetless", "name": "Watching", "external": true},
            {"id": "partial", "external": true, "machine_id": "work"},
            {"id": "not-outside", "external": false, "machine_id": "work", "session_id": "agent"},
            {"id": "old", "machine_id": "work", "session_id": "agent"},
            {"id": "main", "secretary": true, "external": true, "machine_id": "work", "session_id": "agent"}
        ]}"""))!!
        assertEquals(ExternalDirection("work", "agent"), tree.direction("bound")?.external)
        assertEquals(SessionKey("work", "agent"), tree.direction("bound")?.external?.target)
        assertEquals(ExternalDirection(), tree.direction("targetless")?.external)
        assertNull(tree.direction("targetless")?.external?.target)
        assertEquals(ExternalDirection(machineId = "work"), tree.direction("partial")?.external)
        assertNull(tree.direction("partial")?.external?.target)
        assertNull(tree.direction("not-outside")?.external)
        assertNull(tree.direction("old")?.external)
        assertNull(tree.secretary?.external)
    }

    @Test fun anOlderHubsEmptyAnswerIsNoTree() {
        assertNull(directionTreeOf(json("{}")))
        assertEquals(0, directionTreeOf(json("""{"directions": []}"""))!!.directions.size)
    }

    @Test fun rowsWithoutIdsAndMissingCountsAreTolerated() {
        val tree = directionTreeOf(json("""{"directions": [
            {"id": "", "name": "Nobody"},
            {"id": "lead", "tasks": [{"id": "", "title": "x"}, {"id": "t", "agents": [{"machine_id": "", "session_id": "s"}]}]}
        ]}"""))!!
        val lead = tree.directions.single()
        assertEquals(DirectionCounts(), lead.counts)
        assertEquals(listOf("t"), lead.tasks.map { it.id })
        assertTrue(lead.tasks.single().agents.isEmpty())
    }

    @Test fun theSecretaryGroupKeepsItsTasksWithoutAMainConversation() {
        // A hub with no main conversation yet sends the secretary group with an empty id.
        val tree = directionTreeOf(json("""{"directions": [{"id": "", "secretary": true, "tasks": [{"id": "t"}]}]}"""))!!
        val secretary = tree.secretary!!
        assertEquals("", secretary.id)
        assertEquals(listOf("t"), secretary.tasks.map { it.id })
    }

    @Test fun readsEachTaskHomeAndFiledSessionFromAnOptInTree() {
        val tree = directionTreeOf(json("""{
            "directions": [
                {"id":"pin","tasks":[{"id":"pin-task"}]},
                {"id":"main","secretary":true,"running":true,"counts":{"needs_you":1,"review":2,"user_check":1},
                 "tasks":[{"id":"main-task"}],
                 "sessions":[{"machine_id":"assistant","session_id":"side","assistant":true,"agent":"codex","state":"working"}]}
            ],
            "conversations": [
                {"id":"chat","name":"Chat","running":true,
                 "tasks":[{"id":"chat-task","agents":[{"machine_id":"node","session_id":"agent"}]}],
                 "sessions":[{"machine_id":"node","session_id":"filed","title":"Filed agent"}, {"session_id":"bad"}]},
                {"id":"pin","tasks":[{"id":"unexpected-copy"}]},
                {"id":"outside","external":true}
            ]
        }"""))!!
        assertEquals(listOf("pin"), tree.ids)
        assertEquals(listOf("pin-task", "main-task", "chat-task"), tree.homes.flatMap { it.tasks }.map { it.id })
        assertEquals(DirectionCounts(needsYou = 1, review = 2, userCheck = 1), tree.secretary?.counts)
        assertTrue(tree.secretary!!.running)
        assertTrue(tree.secretary!!.sessions.single().assistant)
        assertEquals("codex", tree.secretary!!.sessions.single().agent)
        assertTrue(tree.conversation("chat")!!.running)
        val mapped = tree.mapMachines { "scope-$it" }
        assertEquals(SessionKey("scope-assistant", "side"), mapped.secretary?.sessions?.single()?.openKey)
        assertEquals(SessionKey("scope-node", "filed"), mapped.conversation("chat")?.sessions?.single()?.openKey)
        assertEquals(SessionKey("scope-node", "agent"), mapped.conversation("chat")?.tasks?.single()?.agents?.single()?.openKey)
    }
}
