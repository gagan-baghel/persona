package persona.feature.agents.taskskernel

import androidx.annotation.StringRes
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskFilter
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.PersonalTodoCalendarQuery
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.generated.CoreTaskIdleReason
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.CoreTaskWait
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskWaitKind
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.parseTime
import persona.core.designsystem.Status
import persona.core.designsystem.UiText
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.domain.tasks.CalendarMode
import persona.core.domain.tasks.weekStart
import persona.feature.agents.R
import java.net.URI
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.temporal.TemporalAdjusters
import java.util.Locale

private val PullRequestUrlRegex =
    Regex("""^https?://[^/]+/([^/]+/[^/]+)/(?:pull|pulls|merge_requests|-/merge_requests)/(\d+)""")

/** Filter tabs for Personal To-dos list view. */
enum class PersonalTodoFilter {
    Active,
    Someday,
    Done,
}

/** View mode for Personal To-dos surface. */
enum class PersonalTodosViewMode {
    List,
    Calendar,
}

/** Counts across Personal To-dos buckets. */
data class PersonalTodoCounts(
    val active: Int,
    val someday: Int,
    val done: Int,
)

/** One server-ordered due bucket rendered in the Personal To-dos Active list. */
data class PersonalTodoDueSection(
    val key: TodoBoardDueKey,
    val items: List<PersonalTodoItem>,
    val count: Int,
)

/** Blocker creation mode in Add Blocker sheet. */
enum class CoreTaskBlockerKind {
    Task,
    PullRequest,
    Manual,
}

/** Pure formatting, filtering, and dependency-display helpers for Core Tasks & Personal To-dos. */
object TasksKernelFormat {
    const val BLOCKER_PICKER_LIMIT = 50

    fun isTerminal(phase: CoreTaskPhase): Boolean =
        phase == CoreTaskPhase.Done || phase == CoreTaskPhase.Cancelled

    fun phaseStatus(phase: CoreTaskPhase): Status = when (phase) {
        CoreTaskPhase.NeedsYou -> Status.NeedsYou
        CoreTaskPhase.Working -> Status.Working
        CoreTaskPhase.Waiting -> Status.Waiting
        CoreTaskPhase.PendingReview -> Status.Unread
        CoreTaskPhase.Done -> Status.Idle
        CoreTaskPhase.Cancelled -> Status.Offline
        CoreTaskPhase.Idle, is CoreTaskPhase.Unknown -> Status.Idle
    }

    fun phaseIcon(phase: CoreTaskPhase): PhIcon = when (phase) {
        CoreTaskPhase.NeedsYou -> PersonaIcons.waitsForYou
        CoreTaskPhase.Working -> PersonaIcons.inProgress
        CoreTaskPhase.Waiting -> PersonaIcons.time
        CoreTaskPhase.PendingReview -> PersonaIcons.view
        CoreTaskPhase.Done -> PersonaIcons.successFilled
        CoreTaskPhase.Cancelled -> PersonaIcons.end
        CoreTaskPhase.Idle, is CoreTaskPhase.Unknown -> PersonaIcons.todo
    }

    @StringRes
    fun phaseLabelRes(phase: CoreTaskPhase): Int = when (phase) {
        CoreTaskPhase.NeedsYou -> R.string.agents_tasks_kernel_phase_needs_you
        CoreTaskPhase.Working -> R.string.agents_tasks_kernel_phase_working
        CoreTaskPhase.Waiting -> R.string.agents_tasks_kernel_phase_waiting
        CoreTaskPhase.PendingReview -> R.string.agents_tasks_kernel_phase_pending_review
        CoreTaskPhase.Done -> R.string.agents_tasks_kernel_phase_done
        CoreTaskPhase.Cancelled -> R.string.agents_tasks_kernel_phase_cancelled
        CoreTaskPhase.Idle, is CoreTaskPhase.Unknown -> R.string.agents_tasks_kernel_phase_idle
    }

    @StringRes
    fun idleReasonLabelRes(reason: CoreTaskIdleReason): Int? = when (reason) {
        CoreTaskIdleReason.NotStarted -> R.string.agents_tasks_kernel_idle_not_started
        CoreTaskIdleReason.Queued -> R.string.agents_tasks_kernel_idle_queued
        CoreTaskIdleReason.StartFailed -> R.string.agents_tasks_kernel_idle_start_failed
        CoreTaskIdleReason.Finished -> R.string.agents_tasks_kernel_idle_finished
        CoreTaskIdleReason.Stopped -> R.string.agents_tasks_kernel_idle_stopped
        CoreTaskIdleReason.ComputerOffline -> R.string.agents_tasks_kernel_idle_computer_offline
        is CoreTaskIdleReason.Unknown -> null
    }

    /** Status pill text for a Core Task row: prefers specific idle reason when idle, otherwise phase label. */
    fun statusText(row: TaskSummary): UiText {
        if (row.phase == CoreTaskPhase.Idle) {
            val idleRes = row.idle?.reason?.let(::idleReasonLabelRes)
            if (idleRes != null) return UiText.Res(idleRes)
        }
        return UiText.Res(phaseLabelRes(row.phase))
    }

    @StringRes
    fun filterLabelRes(filter: CoreTaskFilter): Int = when (filter) {
        CoreTaskFilter.Active -> R.string.agents_tasks_kernel_filter_active
        CoreTaskFilter.NeedsYou -> R.string.agents_tasks_kernel_filter_needs_you
        CoreTaskFilter.Closed -> R.string.agents_tasks_kernel_filter_closed
        CoreTaskFilter.All -> R.string.agents_tasks_kernel_filter_all
    }

    /**
     * Human-readable wait summary for list rows and detail headers.
     * Strictly uses blocking task titles (`wait.blockedBy`), never raw task IDs.
     */
    fun waitSummary(wait: CoreTaskWait?): UiText? {
        if (wait == null) return null
        val blockers = wait.blockedBy.orEmpty().filter { it.title.isNotBlank() }
        if (blockers.isNotEmpty()) {
            val firstTitle = blockers.first().title.trim()
            val extra = blockers.size - 1
            return if (extra > 0) {
                UiText.Res(R.string.agents_tasks_kernel_blocked_by_more, listOf(firstTitle, extra))
            } else {
                UiText.Res(R.string.agents_tasks_kernel_blocked_by_single, listOf(firstTitle))
            }
        }
        val reason = wait.reason?.raw?.trim().orEmpty()
        if (reason.isNotEmpty()) return UiText.Plain(reason)
        return when (wait.kind) {
            TaskWaitKind.User -> UiText.Res(R.string.agents_tasks_kernel_wait_user)
            TaskWaitKind.Dependency -> UiText.Res(R.string.agents_tasks_kernel_wait_dependency)
            TaskWaitKind.Date -> UiText.Res(R.string.agents_tasks_kernel_wait_date)
            TaskWaitKind.External -> UiText.Res(R.string.agents_tasks_kernel_wait_external)
            TaskWaitKind.Agent -> UiText.Res(R.string.agents_tasks_kernel_wait_agent)
            TaskWaitKind.UsageLimit -> UiText.Res(R.string.agents_tasks_kernel_wait_usage_limit)
            TaskWaitKind.Parked -> UiText.Res(R.string.agents_tasks_kernel_wait_parked)
            is TaskWaitKind.Unknown -> null
        }
    }

    /** Human-readable pull request label (`owner/repo#N` for GitHub/GitLab URLs, else trimmed link). */
    fun pullRequestLabel(link: String): String {
        val trimmed = link.trim()
        val match = PullRequestUrlRegex.find(trimmed) ?: return trimmed
        return "${match.groupValues[1]}#${match.groupValues[2]}"
    }

    /** Validates an http/https pull request URL. */
    fun validPullRequestUrl(input: String): String? {
        val trimmed = input.trim()
        if (trimmed.isEmpty()) return null
        val uri = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase(Locale.ROOT)
        if (scheme != "http" && scheme != "https") return null
        if (uri.host.isNullOrBlank()) return null
        return trimmed
    }

    /** Title displayed for a `TaskDone` blocker gate; returns null when the target was deleted so UI shows plain fallback. */
    fun blockerTaskTitle(gate: CoreTaskGate): String? =
        gate.targetTitle?.trim()?.takeIf(String::isNotEmpty)

    @StringRes
    fun blockerTargetStatusLabelRes(status: CoreTaskGate.TargetStatus): Int = when (status) {
        CoreTaskGate.TargetStatus.Done -> R.string.agents_tasks_kernel_phase_done
        CoreTaskGate.TargetStatus.Cancelled -> R.string.agents_tasks_kernel_phase_cancelled
        CoreTaskGate.TargetStatus.Open, CoreTaskGate.TargetStatus.Unknown -> R.string.agents_tasks_kernel_blocker_status_open
    }

    /**
     * Filters open tasks eligible as new blockers by title (never requiring raw task IDs).
     * Excludes terminal tasks, [excluding] (self and existing task blockers), and duplicates.
     */
    fun blockerCandidates(
        loaded: List<TaskSummary>,
        found: List<TaskSummary> = emptyList(),
        query: String,
        excluding: Set<TaskID>,
        limit: Int = BLOCKER_PICKER_LIMIT,
    ): List<TaskSummary> {
        val words = query.trim().lowercase(Locale.ROOT)
        val seen = excluding.toMutableSet()
        val local = loaded.filter { row ->
            !isTerminal(row.phase) && (words.isEmpty() || row.title.raw.lowercase(Locale.ROOT).contains(words))
        }
        val remote = found.filterNot { isTerminal(it.phase) }
        return (local + remote).filter { seen.add(it.id) }.take(limit)
    }

    fun timelineIcon(kind: CoreTaskTimeline.Kind): PhIcon = when (kind) {
        CoreTaskTimeline.Kind.Created -> PersonaIcons.add
        CoreTaskTimeline.Kind.Started -> PersonaIcons.playMedia
        CoreTaskTimeline.Kind.Delivered -> PersonaIcons.handToAI
        CoreTaskTimeline.Kind.Closed -> PersonaIcons.successFilled
        CoreTaskTimeline.Kind.Cancelled -> PersonaIcons.end
        CoreTaskTimeline.Kind.Reopened -> PersonaIcons.retry
        CoreTaskTimeline.Kind.Unknown -> PersonaIcons.info
    }

    @StringRes
    fun timelineLabelRes(kind: CoreTaskTimeline.Kind): Int = when (kind) {
        CoreTaskTimeline.Kind.Created -> R.string.agents_tasks_kernel_timeline_created
        CoreTaskTimeline.Kind.Started -> R.string.agents_tasks_kernel_timeline_started
        CoreTaskTimeline.Kind.Delivered -> R.string.agents_tasks_kernel_timeline_delivered
        CoreTaskTimeline.Kind.Closed -> R.string.agents_tasks_kernel_timeline_closed
        CoreTaskTimeline.Kind.Cancelled -> R.string.agents_tasks_kernel_timeline_cancelled
        CoreTaskTimeline.Kind.Reopened -> R.string.agents_tasks_kernel_timeline_reopened
        CoreTaskTimeline.Kind.Unknown -> R.string.agents_tasks_kernel_timeline_event
    }

    @StringRes
    fun doneCheckVerdictLabelRes(verdict: CoreTaskDoneCheck.Verdict): Int = when (verdict) {
        CoreTaskDoneCheck.Verdict.Done -> R.string.agents_tasks_kernel_done_check_done
        CoreTaskDoneCheck.Verdict.NotDone -> R.string.agents_tasks_kernel_done_check_not_done
        CoreTaskDoneCheck.Verdict.Waiting -> R.string.agents_tasks_kernel_done_check_waiting
        CoreTaskDoneCheck.Verdict.NeedsUser -> R.string.agents_tasks_kernel_done_check_needs_user
        CoreTaskDoneCheck.Verdict.Unsure -> R.string.agents_tasks_kernel_done_check_unsure
        CoreTaskDoneCheck.Verdict.Undelivered -> R.string.agents_tasks_kernel_done_check_undelivered
        CoreTaskDoneCheck.Verdict.Unknown -> R.string.agents_tasks_kernel_done_check_unsure
    }

    fun doneCheckVerdictStatus(verdict: CoreTaskDoneCheck.Verdict): Status = when (verdict) {
        CoreTaskDoneCheck.Verdict.Done -> Status.Unread
        CoreTaskDoneCheck.Verdict.NeedsUser -> Status.NeedsYou
        CoreTaskDoneCheck.Verdict.Waiting -> Status.Waiting
        CoreTaskDoneCheck.Verdict.NotDone, CoreTaskDoneCheck.Verdict.Undelivered -> Status.Working
        CoreTaskDoneCheck.Verdict.Unsure, CoreTaskDoneCheck.Verdict.Unknown -> Status.Idle
    }

    fun isPersonalSomeday(item: PersonalTodoItem): Boolean =
        item.doneAt == null && !item.somedayUntil.isNullOrBlank()

    fun personalCounts(items: List<PersonalTodoItem>): PersonalTodoCounts {
        var active = 0
        var someday = 0
        var done = 0
        for (item in items) {
            when {
                item.doneAt != null -> done++
                isPersonalSomeday(item) -> someday++
                else -> active++
            }
        }
        return PersonalTodoCounts(active = active, someday = someday, done = done)
    }

    fun filteredPersonalItems(items: List<PersonalTodoItem>, filter: PersonalTodoFilter): List<PersonalTodoItem> =
        when (filter) {
            PersonalTodoFilter.Active -> items.filter { it.doneAt == null && !isPersonalSomeday(it) }
            PersonalTodoFilter.Someday -> items.filter { isPersonalSomeday(it) }
            PersonalTodoFilter.Done -> items.filter { it.doneAt != null }
        }

    fun personalItemMatches(item: PersonalTodoItem, query: String): Boolean {
        val words = query.trim().lowercase(Locale.ROOT)
        if (words.isEmpty()) return true
        return item.title.lowercase(Locale.ROOT).contains(words) ||
            item.notes.lowercase(Locale.ROOT).contains(words) ||
            item.section.orEmpty().lowercase(Locale.ROOT).contains(words) ||
            item.checklist.any { it.title.lowercase(Locale.ROOT).contains(words) }
    }

    /** Groups active [visible] personal to-dos by server-ordered due buckets when [page] supplies `due`. */
    fun personalDueSections(
        page: PersonalTodoPage,
        visible: List<PersonalTodoItem>,
        narrowed: Boolean,
    ): List<PersonalTodoDueSection> {
        val due = page.due ?: return emptyList()
        val byId = visible.associateBy { it.id }
        val sections = due.groups.mapNotNull { group ->
            val items = group.todoIds.mapNotNull { byId[it] }
            if (items.isEmpty()) null
            else PersonalTodoDueSection(
                key = group.key,
                items = items,
                count = if (narrowed) items.size else group.totalCount.coerceAtLeast(items.size),
            )
        }
        return sections
    }

    @StringRes
    fun dueSectionLabelRes(key: TodoBoardDueKey): Int = when (key) {
        TodoBoardDueKey.Overdue -> R.string.agents_tasks_kernel_due_overdue
        TodoBoardDueKey.DueToday -> R.string.agents_tasks_kernel_due_today
        TodoBoardDueKey.Later, is TodoBoardDueKey.Unknown -> R.string.agents_tasks_kernel_due_later
    }

    @StringRes
    fun personalFilterLabelRes(filter: PersonalTodoFilter): Int = when (filter) {
        PersonalTodoFilter.Active -> R.string.agents_tasks_kernel_filter_active
        PersonalTodoFilter.Someday -> R.string.agents_tasks_kernel_filter_someday
        PersonalTodoFilter.Done -> R.string.agents_tasks_kernel_filter_done
    }

    @StringRes
    fun priorityLabelRes(priority: PersonalTodoPriority): Int = when (priority) {
        PersonalTodoPriority.High -> R.string.agents_tasks_kernel_priority_high
        PersonalTodoPriority.Low -> R.string.agents_tasks_kernel_priority_low
        PersonalTodoPriority.Normal, PersonalTodoPriority.Unknown -> R.string.agents_tasks_kernel_priority_normal
    }

    /** First civil date of the week containing [anchor] for [locale]. */
    fun startOfWeek(anchor: LocalDate, locale: Locale = Locale.getDefault()): LocalDate =
        anchor.with(TemporalAdjusters.previousOrSame(weekStart(locale)))

    /** Computes the server calendar query range `[from, to)` for [mode] and [anchor]. */
    fun calendarQuery(mode: CalendarMode, anchor: LocalDate, showDone: Boolean, locale: Locale = Locale.getDefault()): PersonalTodoCalendarQuery =
        when (mode) {
            CalendarMode.Day -> PersonalTodoCalendarQuery(anchor, anchor.plusDays(1), showDone)
            CalendarMode.Week -> {
                val start = startOfWeek(anchor, locale)
                PersonalTodoCalendarQuery(start, start.plusDays(7), showDone)
            }
            CalendarMode.Month -> {
                val first = anchor.withDayOfMonth(1)
                PersonalTodoCalendarQuery(first, first.plusMonths(1), showDone)
            }
        }

    /** Short display text for an ISO-8601 timestamp in the local zone. */
    fun formatTimestamp(raw: String?, zone: ZoneId = ZoneId.systemDefault(), locale: Locale = Locale.getDefault()): String {
        if (raw.isNullOrBlank()) return ""
        val instant = parseTime(raw) ?: runCatching { Instant.parse(raw) }.getOrNull() ?: return raw
        val dt = instant.atZone(zone)
        return DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT).withLocale(locale).format(dt)
    }

    /** Short due badge text for a personal to-do (civil date or instant). */
    fun personalDueBadge(item: PersonalTodoItem, zone: ZoneId = ZoneId.systemDefault(), locale: Locale = Locale.getDefault()): String? {
        item.dueDate?.trim()?.takeIf(String::isNotEmpty)?.let { civil ->
            val date = runCatching { LocalDate.parse(civil) }.getOrNull() ?: return civil
            return DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).format(date)
        }
        item.dueAt?.trim()?.takeIf(String::isNotEmpty)?.let { ts ->
            return formatTimestamp(ts, zone, locale)
        }
        return null
    }
}
