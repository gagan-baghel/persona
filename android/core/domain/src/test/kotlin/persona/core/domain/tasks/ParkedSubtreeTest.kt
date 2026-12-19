package persona.core.domain.tasks

import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind

/**
 * A parked task's open subtasks wait with it: one with nothing at work, not waiting on the owner and not under its
 * supervisor's review is filed under Parked (folded under the parked ancestor) instead of In progress, and the running
 * overview never pulls the parked tree back into In progress. Web: `assistant-entries.test.ts` "a parked task's subtree".
 */
class ParkedSubtreeTest {
    private val now = Instant.parse("2026-12-03T09:00:00Z").toEpochMilli()
    private val at = "2026-12-03T08:00:00Z"

    private val parent = Todo(
        id = "t-parent", title = "Ship the partner integration", origin = "main",
        wait = TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "the partner's API keys", since = at),
        createdAt = "2026-12-03T07:00:00Z", updatedAt = at,
    )
    private val first = Todo(id = "t-first", title = "Wire the client", origin = "main", partOf = "t-parent",
        createdAt = "2026-12-03T07:10:00Z", updatedAt = at)
    private val second = Todo(id = "t-second", title = "Write the docs", origin = "main", partOf = "t-parent",
        after = listOf("t-first"), createdAt = "2026-12-03T07:20:00Z", updatedAt = at)
    private val nested = Todo(id = "t-nested", title = "Screenshots for the docs", origin = "main", partOf = "t-second",
        createdAt = "2026-12-03T07:30:00Z", updatedAt = at)

    private fun working(id: String) = Session("box", id, title = id, state = "working", status = "working", updatedAt = at)
    private fun Todo.on(session: Session) = copy(agents = listOf(TodoAgent(session.machineId, session.sessionId, linkedAt = at)))

    private fun entries(todos: List<Todo>, sessions: List<Session> = emptyList()) = assistantEntries(
        conversation = "main", main = "main", todos = todos, sessions = sessions, interactions = emptyList(),
        plans = emptyList(), feed = emptyList(), now = now,
    )

    @Test
    fun `idle after subtasks of a parked parent fold under it in Parked, out of In progress and its count`() {
        val todos = listOf(parent, first, second)
        val got = entries(todos)

        assertTrue(got.running.isEmpty())
        assertEquals(0, got.runningCount)
        assertEquals(setOf("task:t-parent", "task:t-first", "task:t-second"), got.parked.map { it.key }.toSet())
        // one parked tree: one row and one in Parked's count
        assertEquals(1, got.parkedCount)
        val groups = groupParkedTasks(got.parked, todos, now)
        assertEquals(listOf("t-parent"), groups.map { it.item.todo.id })
        assertEquals(setOf("t-first", "t-second"), groups.single().subtasks.map { it.todo.id }.toSet())
        assertTrue(buildRunningOverview(got.running, todos, { null }, now, parked = got.parked).isEmpty)
    }

    @Test
    fun `subtasks fold through every level under a parked ancestor`() {
        val todos = listOf(parent, first, second, nested)
        val got = entries(todos)

        assertTrue(got.running.isEmpty())
        assertEquals(setOf("task:t-parent", "task:t-first", "task:t-second", "task:t-nested"), got.parked.map { it.key }.toSet())
        assertEquals(1, got.parkedCount)
        assertEquals(3, groupParkedTasks(got.parked, todos, now).single().subtasks.size)
    }

    @Test
    fun `a subtask whose Agent starts work is In progress again, and so is its tree`() {
        val agent = working("s-first")
        val todos = listOf(parent, first.on(agent), second)
        val lookup = { key: persona.core.contracts.SessionKey -> agent.takeIf { it.key == key } }
        val got = entries(todos, listOf(agent))

        assertEquals(listOf("task:t-first"), got.running.map { it.key })
        assertEquals(1, got.runningCount)
        assertEquals(setOf("task:t-parent", "task:t-second"), got.parked.map { it.key }.toSet())
        assertEquals(1, got.parkedCount)
        val overview = buildRunningOverview(got.running, todos, lookup, now, parked = got.parked)
        assertEquals(listOf("t-parent"), overview.activeItems.map { it.id })
        assertTrue(overview.externalItems.isEmpty() && overview.queuedItems.isEmpty())
    }

    @Test
    fun `a subtask stays In progress while anything below it works`() {
        val agent = working("s-nested")
        val got = entries(listOf(parent, first, second, nested.on(agent)), listOf(agent))

        assertEquals(setOf("task:t-second", "task:t-nested"), got.running.map { it.key }.toSet())
        assertEquals(setOf("task:t-parent", "task:t-first"), got.parked.map { it.key }.toSet())
    }

    @Test
    fun `a subtask under its supervisor's review or waiting on the owner does not fold`() {
        val reviewing = first.copy(supervision = Supervision(supervisor = "main", state = "pending_review", pendingSince = "2026-12-03T08:50:00Z"))
        val deciding = second.copy(supervision = Supervision(supervisor = "main", state = "needs_user"))
        val got = entries(listOf(parent, reviewing, deciding))

        assertEquals(listOf("task:t-first"), got.running.map { it.key })
        assertEquals(listOf("task:t-second"), got.needsYou.map { it.key })
        assertEquals(listOf("task:t-parent"), got.parked.map { it.key })
    }

    @Test
    fun `the running overview does not pull a parked tree back into In progress`() {
        val todos = listOf(parent, first, second)
        val leaked = listOf(RunningEntry.Task(second, TriageStatus.NotStarted))
        val parked = listOf(RunningEntry.Task(parent, TriageStatus.NotStarted))

        // without knowing what is parked the subtask drags its parked parent in as a waiting item
        val unguarded = buildRunningOverview(leaked, todos, { null }, now)
        assertEquals(listOf("t-parent"), (unguarded.externalItems + unguarded.queuedItems).map { it.id })
        assertTrue(buildRunningOverview(leaked, todos, { null }, now, parked = parked).isEmpty)
    }

    @Test
    fun `an unrelated open task stays In progress next to a parked tree`() {
        val other = Todo(id = "t-other", title = "Unrelated", origin = "main", createdAt = at, updatedAt = at)
        val got = entries(listOf(parent, first, other))

        assertEquals(listOf("task:t-other"), got.running.map { it.key })
        assertEquals(setOf("task:t-parent", "task:t-first"), got.parked.map { it.key }.toSet())
    }
}
