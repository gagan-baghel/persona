package persona.core.domain.tasks

import java.time.Instant
import java.time.ZoneOffset
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.TaskReview
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoPRStatus
import persona.core.contracts.generated.TodoID
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger

class ParkedTasksTest {
    private val nowInstant = Instant.parse("2026-12-03T09:00:00Z")
    private val nowMs = nowInstant.toEpochMilli()
    private val recent = "2026-12-03T08:00:00Z"
    private val stale = "2026-11-28T08:00:00Z"

    private fun entry(todo: Todo) = RunningEntry.Task(todo, TriageStatus.NotStarted)

    @Test
    fun `assistantEntries splits parked waits and open PRs out of running without losing stale parks`() {
        val activeWorker = Session("box", "s-work", title = "Worker", state = "working", status = "working", updatedAt = recent)
        val parkedWorker = Session("box", "s-parked", title = "Parked agent", state = "idle", status = "idle", updatedAt = stale)
        val active = Todo(
            id = "t-active",
            title = "Build feature",
            origin = "main",
            agents = listOf(TodoAgent("box", "s-work", linkedAt = recent)),
            createdAt = recent,
            updatedAt = recent,
        )
        val staleParked = Todo(
            id = "t-parked-stale",
            title = "Wait on partner",
            origin = "main",
            agents = listOf(TodoAgent("box", "s-parked", linkedAt = stale)),
            supervision = Supervision(supervisor = "main", state = "parked", updatedAt = stale),
            createdAt = stale,
            updatedAt = stale,
        )
        val waitDate = Todo(
            id = "t-wait-date",
            title = "Recheck rollout",
            origin = "main",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08 00:06"),
            createdAt = recent,
            updatedAt = recent,
        )
        val openPr = Todo(
            id = "t-open-pr",
            title = "Merge upstream PR",
            origin = "main",
            prUrl = "https://github.com/org/repo/pull/123",
            prStatus = TodoPRStatus(url = "https://github.com/org/repo/pull/123", state = "open", review = "required", checkedAt = "2026-12-03T08:55:00Z"),
            createdAt = recent,
            updatedAt = recent,
        )
        val personalNotStarted = Todo(
            id = "t-personal",
            title = "Buy groceries",
            createdAt = recent,
            updatedAt = recent,
        )
        val todos = listOf(active, staleParked, waitDate, openPr, personalNotStarted)
        val entries = assistantEntries(
            conversation = "main",
            main = "main",
            todos = todos,
            sessions = listOf(activeWorker, parkedWorker),
            interactions = emptyList(),
            plans = emptyList(),
            feed = emptyList(),
            now = nowMs,
        )

        assertEquals(listOf("task:t-active", "task:t-personal"), entries.running.map { it.key })
        assertEquals(1, entries.runningCount)
        assertEquals(setOf("task:t-parked-stale", "task:t-wait-date", "task:t-open-pr"), entries.parked.map { it.key }.toSet())
        assertTrue(entries.shelved.isEmpty())
        // Parked task's active agent must stay folded (not duplicated as a standalone agent in running)
        assertTrue(entries.running.none { it is RunningEntry.Agent && it.session.sessionId == "s-parked" })

        val overview = buildRunningOverview(entries.running, todos, { if (it == activeWorker.key) activeWorker else null }, nowMs)
        val details = partitionRunningDetails(entries.running, todos, { if (it == activeWorker.key) activeWorker else null }, nowMs)
        assertEquals(listOf("t-active"), overview.activeItems.map { it.id })
        assertEquals(listOf("t-personal"), overview.notStarted.map { it.todo.id })
        assertEquals(listOf("task:t-active"), details.active.map { it.key })
        assertEquals(listOf("t-personal"), details.notStarted.map { it.todo.id })
    }

    @Test
    fun `live working agent and pending review outrank parked state`() {
        val worker = Session("box", "s-live", title = "Live", state = "working", status = "working", updatedAt = recent)
        val resumedParked = Todo(
            id = "t-resumed",
            title = "Resumed parked task",
            origin = "main",
            agents = listOf(TodoAgent("box", "s-live", linkedAt = recent)),
            supervision = Supervision(supervisor = "main", state = "parked", updatedAt = recent),
            createdAt = recent,
            updatedAt = recent,
        )
        val reviewWithPr = Todo(
            id = "t-review-pr",
            title = "Under fresh review",
            origin = "main",
            prUrl = "https://github.com/org/repo/pull/55",
            prStatus = TodoPRStatus(url = "https://github.com/org/repo/pull/55", state = "open", review = "required", checkedAt = recent),
            supervision = Supervision(supervisor = "main", state = "pending_review", pendingSince = "2026-12-03T08:30:00Z"),
            createdAt = recent,
            updatedAt = recent,
        )

        val entries = assistantEntries(
            conversation = "main",
            main = "main",
            todos = listOf(resumedParked, reviewWithPr),
            sessions = listOf(worker),
            interactions = emptyList(),
            plans = emptyList(),
            feed = emptyList(),
            now = nowMs,
        )

        assertEquals(setOf("task:t-resumed", "task:t-review-pr"), entries.running.map { it.key }.toSet())
        assertTrue(entries.parked.isEmpty())
    }

    @Test
    fun `groupParkedTasks folds direct and multi-level descendants across non-parked intermediates and preserves wait-age order`() {
        val grandparent = Todo(
            id = "gp",
            title = "Grandparent",
            wait = TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "CI", since = "2026-12-01T08:00:00Z"),
        )
        val middleNotParked = Todo(id = "mid", title = "Active middle", partOf = "gp")
        val childOlder = Todo(
            id = "c-older",
            title = "Older child",
            partOf = "gp",
            wait = TodoWait(kind = TodoWaitKind.PersonReply, waitingOn = "Alex", since = "2026-12-02T08:00:00Z"),
        )
        val grandchildNewer = Todo(
            id = "gc-newer",
            title = "Grandchild through non-parked mid",
            partOf = "mid",
            wait = TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08", since = "2026-12-03T08:00:00Z"),
        )
        val orphanSubtask = Todo(
            id = "orphan-child",
            title = "Orphan subtask",
            partOf = "missing-or-running-parent",
            wait = TodoWait(kind = TodoWaitKind.PrMerge, waitingOn = "PR #9", since = "2026-12-01T10:00:00Z"),
        )
        val unknownAge = Todo(
            id = "z-unknown",
            title = "Unknown start",
            supervision = Supervision(state = "parked"),
        )

        val parked = listOf(entry(unknownAge), entry(grandchildNewer), entry(orphanSubtask), entry(childOlder), entry(grandparent))
        val groups = groupParkedTasks(parked, listOf(grandparent, middleNotParked, childOlder, grandchildNewer, orphanSubtask, unknownAge), nowMs)

        assertEquals(listOf("gp", "orphan-child", "z-unknown"), groups.map { it.item.todo.id })
        assertEquals(listOf("c-older", "gc-newer"), groups[0].subtasks.map { it.todo.id })
        assertTrue(groups[1].subtasks.isEmpty())
        assertTrue(groups[2].subtasks.isEmpty())
        // Total represented parked tasks equals original count (no items dropped)
        assertEquals(parked.size, groups.sumOf { 1 + it.subtasks.size })
    }

    @Test
    fun `groupParkedTasks guards against self-reference, 2-node cycle, and tail into cycle without dropping tasks`() {
        val self = Todo(id = "self", title = "Self", partOf = "self", wait = TodoWait(kind = TodoWaitKind.Parked, since = "2026-12-01T01:00:00Z"))
        val cycleA = Todo(id = "cyc-a", title = "Cycle A", partOf = "cyc-b", wait = TodoWait(kind = TodoWaitKind.Parked, since = "2026-12-01T02:00:00Z"))
        val cycleB = Todo(id = "cyc-b", title = "Cycle B", partOf = "cyc-a", wait = TodoWait(kind = TodoWaitKind.Parked, since = "2026-12-01T03:00:00Z"))
        val tail = Todo(id = "tail", title = "Tail into cycle", partOf = "cyc-a", wait = TodoWait(kind = TodoWaitKind.Parked, since = "2026-12-01T04:00:00Z"))

        val nonParkedCyc1 = Todo(id = "np-1", title = "NP 1", partOf = "np-2")
        val nonParkedCyc2 = Todo(id = "np-2", title = "NP 2", partOf = "np-1")
        val tailIntoNonParkedCycle = Todo(id = "tail-np", title = "Tail into non-parked cycle", partOf = "np-1", wait = TodoWait(kind = TodoWaitKind.Parked, since = "2026-12-01T05:00:00Z"))

        val parked = listOf(entry(self), entry(cycleA), entry(cycleB), entry(tail), entry(tailIntoNonParkedCycle))
        val all = listOf(self, cycleA, cycleB, tail, nonParkedCyc1, nonParkedCyc2, tailIntoNonParkedCycle)

        val groups = groupParkedTasks(parked, all, nowMs)
        assertEquals(listOf("self", "cyc-a", "cyc-b", "tail-np"), groups.map { it.item.todo.id })
        assertEquals(listOf("tail"), groups.first { it.item.todo.id == "cyc-a" }.subtasks.map { it.todo.id })
        assertEquals(parked.size, groups.sumOf { 1 + it.subtasks.size })
    }

    @Test
    fun `parkedWaitStartMs reads earliest uninterrupted parked review when wait is null`() {
        val todo = Todo(
            id = "legacy-park",
            title = "Legacy park",
            supervision = Supervision(
                state = "parked",
                reviews = listOf(
                    TaskReview(at = "2026-11-30T08:00:00Z", verdict = "parked"),
                    TaskReview(at = "2026-12-01T08:00:00Z", verdict = "rework"),
                    TaskReview(at = "2026-12-02T08:00:00Z", verdict = "parked"),
                    TaskReview(at = "2026-12-03T07:00:00Z", verdict = "parked"),
                ),
            ),
        )
        assertEquals(Instant.parse("2026-12-02T08:00:00Z").toEpochMilli(), parkedWaitStartMs(todo, nowMs))
    }

    @Test
    fun `parseAndFormatWaitDateTarget formats date-only, local datetime, and ISO timestamps across locales and rejects invalid dates`() {
        assertEquals("Dec 8", parseAndFormatWaitDateTarget("2026-12-08", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
        assertEquals("Jan 5, 2027", parseAndFormatWaitDateTarget("2027-01-05", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
        assertEquals("Dec 8, 00:06", parseAndFormatWaitDateTarget("2026-12-08 00:06", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
        assertEquals("Dec 8, 00:06", parseAndFormatWaitDateTarget("2026-12-08T00:06:00Z", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))

        assertEquals("12\u67088\u65e5 00:06", parseAndFormatWaitDateTarget("2026-12-08 00:06", nowInstant, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE))
        assertEquals("2027\u5e741\u67085\u65e5", parseAndFormatWaitDateTarget("2027-01-05", nowInstant, ZoneOffset.UTC, Locale.SIMPLIFIED_CHINESE))
        assertEquals("12\u67088\u65e5 00:06", parseAndFormatWaitDateTarget("2026-12-08T00:06:00Z", nowInstant, ZoneOffset.UTC, Locale.JAPANESE))

        // Invalid calendar dates & non-date prose return null
        assertNull(parseAndFormatWaitDateTarget("2026-02-30", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
        assertNull(parseAndFormatWaitDateTarget("2026-13-01 25:99", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
        assertNull(parseAndFormatWaitDateTarget("Launch day", nowInstant, ZoneOffset.UTC, Locale.ENGLISH))
    }

    @Test
    fun `resolveNaturalWaitSummary handles date fallbacks, doubled-verb suppression, and watch fallback`() {
        assertEquals(
            WaitSummarySpec.DateTime("Dec 8, 00:06"),
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "2026-12-08 00:06"), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            WaitSummarySpec.DateTime("Dec 8, 00:06"),
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, wakeAt = "2026-12-08T00:06:00Z"), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            WaitSummarySpec.DateTarget("Launch day"),
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.Date, waitingOn = "Launch day"), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            WaitSummarySpec.DirectText("Waiting for CI green"),
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, waitingOn = "Waiting for CI green"), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertTrue(hasExistingWaitVerb("Awaiting partner approval"))
        assertTrue(hasExistingWaitVerb("\u7b49\u5f85\u5bf9\u65b9\u786e\u8ba4"))
        assertTrue(hasExistingWaitVerb("\u78ba\u8a8d\u5f85\u3061"))
        assertFalse(hasExistingWaitVerb("Alex"))

        val watch = TodoWaitWatch(
            parkAt = recent,
            machine = "build-1",
            command = "gh pr view 123",
            intervalS = 60,
            timeoutS = 10,
            trigger = TodoWaitWatchTrigger.ExitCode,
            exitCode = 0,
            risk = TodoWaitWatchRisk.Low,
        )
        assertEquals(
            WaitSummarySpec.WatchFallback,
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent, watch = watch), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
        assertEquals(
            WaitSummarySpec.KindFallback(TodoWaitKind.ExternalEvent),
            resolveNaturalWaitSummary(TodoWait(kind = TodoWaitKind.ExternalEvent), nowInstant, ZoneOffset.UTC, Locale.ENGLISH),
        )
    }
}
