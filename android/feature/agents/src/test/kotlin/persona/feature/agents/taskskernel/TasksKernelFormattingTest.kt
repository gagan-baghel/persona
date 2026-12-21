package persona.feature.agents.taskskernel

import java.time.LocalDate
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.CoreTaskPrerequisite
import persona.core.contracts.generated.CoreTaskWait
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TaskWaitKind
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoBoardDueGroup
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.UiText
import persona.core.domain.tasks.CalendarMode
import persona.feature.agents.R

class TasksKernelFormattingTest {
    private fun summary(id: String, title: String, phase: CoreTaskPhase = CoreTaskPhase.Working) = TaskSummary(
        id = TaskID(id),
        manager = TaskManagerID("assistant"),
        title = TaskTitle(title),
        phase = phase,
        updatedAt = "2026-12-09T10:00:00Z",
    )

    @Test
    fun waitSummaryUsesBlockingTaskTitleNeverRawId() {
        val singleWait = CoreTaskWait(
            kind = TaskWaitKind.Dependency,
            blockedBy = listOf(CoreTaskPrerequisite(id = TaskID("task-secret-id-1"), title = "Deploy auth service")),
        )
        val single = TasksKernelFormat.waitSummary(singleWait) as UiText.Res
        assertEquals(R.string.agents_tasks_kernel_blocked_by_single, single.id)
        assertEquals(listOf("Deploy auth service"), single.args)

        val multiWait = CoreTaskWait(
            kind = TaskWaitKind.Dependency,
            blockedBy = listOf(
                CoreTaskPrerequisite(id = TaskID("task-secret-id-1"), title = "Deploy auth service"),
                CoreTaskPrerequisite(id = TaskID("task-secret-id-2"), title = "Run smoke tests"),
            ),
        )
        val multi = TasksKernelFormat.waitSummary(multiWait) as UiText.Res
        assertEquals(R.string.agents_tasks_kernel_blocked_by_more, multi.id)
        assertEquals(listOf("Deploy auth service", 1), multi.args)

        val crossKindWait = CoreTaskWait(
            kind = TaskWaitKind.Parked,
            blockedBy = listOf(CoreTaskPrerequisite(id = TaskID("task-secret-id-3"), title = "Approve budget")),
        )
        val cross = TasksKernelFormat.waitSummary(crossKindWait) as UiText.Res
        assertEquals(R.string.agents_tasks_kernel_blocked_by_single, cross.id)
        assertEquals(listOf("Approve budget"), cross.args)
    }

    @Test
    fun deletedTaskBlockerReturnsNullTitleInsteadOfRawTargetId() {
        val gate = CoreTaskGate(
            id = TodoBlockerID("g-1"),
            kind = CoreTaskGate.Kind.TaskDone,
            target = "raw-deleted-task-id",
            targetTitle = null,
            state = CoreTaskGate.State.Active,
        )
        assertNull(TasksKernelFormat.blockerTaskTitle(gate))
    }

    @Test
    fun pullRequestLabelAndUrlValidation() {
        assertEquals(
            "nwverse/persona#27128",
            TasksKernelFormat.pullRequestLabel("https://github.com/nwverse/persona/pull/27128"),
        )
        assertEquals(
            "group/project#42",
            TasksKernelFormat.pullRequestLabel("https://gitlab.example.com/group/project/-/merge_requests/42"),
        )
        assertEquals(
            "https://github.com/nwverse/persona/pull/27128",
            TasksKernelFormat.validPullRequestUrl("  https://github.com/nwverse/persona/pull/27128  "),
        )
        assertNull(TasksKernelFormat.validPullRequestUrl("javascript:alert(1)"))
        assertNull(TasksKernelFormat.validPullRequestUrl("not a url"))
    }

    @Test
    fun blockerCandidatesExcludeSelfExistingAndTerminalTasks() {
        val loaded = listOf(
            summary("self", "Current task"),
            summary("existing", "Already blocking"),
            summary("done", "Finished task", CoreTaskPhase.Done),
            summary("open-1", "Prepare release checklist"),
            summary("open-2", "Verify billing webhook"),
        )
        val found = listOf(
            summary("open-1", "Prepare release checklist"),
            summary("open-3", "Prepare release announcement"),
        )
        val candidates = TasksKernelFormat.blockerCandidates(
            loaded = loaded,
            found = found,
            query = "release",
            excluding = setOf(TaskID("self"), TaskID("existing")),
        )
        assertEquals(listOf("open-1", "open-3"), candidates.map { it.id.raw })
    }

    @Test
    fun personalTodosCountsFilteringAndDueBuckets() {
        val overdue = PersonalTodoItem(
            id = TodoID("p-1"),
            title = "Renew passport",
            createdAt = "2026-12-01T08:00:00Z",
            updatedAt = "2026-12-01T08:00:00Z",
            dueDate = "2026-12-08",
        )
        val someday = PersonalTodoItem(
            id = TodoID("p-2"),
            title = "Learn Japanese calligraphy",
            createdAt = "2026-12-01T08:00:00Z",
            updatedAt = "2026-12-01T08:00:00Z",
            somedayUntil = "2027-01-01T00:00:00Z",
        )
        val done = PersonalTodoItem(
            id = TodoID("p-3"),
            title = "Pay electricity bill",
            createdAt = "2026-12-01T08:00:00Z",
            updatedAt = "2026-12-01T08:00:00Z",
            doneAt = "2026-12-05T12:00:00Z",
        )
        val all = listOf(overdue, someday, done)
        val counts = TasksKernelFormat.personalCounts(all)
        assertEquals(PersonalTodoCounts(active = 1, someday = 1, done = 1), counts)
        assertEquals(listOf(overdue), TasksKernelFormat.filteredPersonalItems(all, PersonalTodoFilter.Active))
        assertEquals(listOf(someday), TasksKernelFormat.filteredPersonalItems(all, PersonalTodoFilter.Someday))
        assertEquals(listOf(done), TasksKernelFormat.filteredPersonalItems(all, PersonalTodoFilter.Done))

        val page = PersonalTodoPage(
            items = all,
            due = TodoBoardDue(
                groups = listOf(
                    TodoBoardDueGroup(key = TodoBoardDueKey.Overdue, todoIds = listOf(TodoID("p-1")), totalCount = 1),
                ),
            ),
        )
        val sections = TasksKernelFormat.personalDueSections(page, listOf(overdue), narrowed = false)
        assertEquals(1, sections.size)
        assertEquals(TodoBoardDueKey.Overdue, sections.first().key)
        assertEquals(listOf(overdue), sections.first().items)
    }

    @Test
    fun calendarQueryComputesExpectedExclusiveBounds() {
        val anchor = LocalDate.of(2026, 12, 9)
        val day = TasksKernelFormat.calendarQuery(CalendarMode.Day, anchor, showDone = false, locale = Locale.US)
        assertEquals(LocalDate.of(2026, 12, 9), day.from)
        assertEquals(LocalDate.of(2026, 12, 10), day.to)

        val month = TasksKernelFormat.calendarQuery(CalendarMode.Month, anchor, showDone = true, locale = Locale.US)
        assertEquals(LocalDate.of(2026, 12, 1), month.from)
        assertEquals(LocalDate.of(2027, 1, 1), month.to)
        assertTrue(month.showDone)

        assertEquals(LocalDate.of(2026, 12, 16), shiftCalendarAnchor(anchor, CalendarMode.Week, 1))
    }
}
