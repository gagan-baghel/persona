package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import persona.core.contracts.api.PersonalTodoCalendar
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.CalendarMode
import persona.core.domain.tasks.TaskLoadState
import persona.feature.agents.R

private val PersonalCalendarModes = listOf(CalendarMode.Day, CalendarMode.Week, CalendarMode.Month)

internal fun shiftCalendarAnchor(anchor: LocalDate, mode: CalendarMode, delta: Long): LocalDate = when (mode) {
    CalendarMode.Day -> anchor.plusDays(delta)
    CalendarMode.Week -> anchor.plusWeeks(delta)
    CalendarMode.Month -> anchor.plusMonths(delta)
}

internal fun formatCalendarRangeTitle(
    mode: CalendarMode,
    anchor: LocalDate,
    locale: Locale = Locale.getDefault(),
): String = when (mode) {
    CalendarMode.Day -> DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).format(anchor)
    CalendarMode.Week -> {
        val start = TasksKernelFormat.startOfWeek(anchor, locale)
        val end = start.plusDays(6)
        val fmt = DateTimeFormatter.ofPattern("MMM d", locale)
        "${fmt.format(start)} – ${fmt.format(end)}"
    }
    CalendarMode.Month -> DateTimeFormatter.ofPattern("MMMM yyyy", locale).format(anchor)
}

@Composable
internal fun PersonalTodosCalendarControls(
    mode: CalendarMode,
    anchor: LocalDate,
    showDone: Boolean,
    onModeChange: (CalendarMode) -> Unit,
    onAnchorChange: (LocalDate) -> Unit,
    onToggleShowDone: () -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSegmented(
            options = PersonalCalendarModes.map { option ->
                val labelRes = when (option) {
                    CalendarMode.Day -> R.string.agents_tasks_kernel_calendar_day
                    CalendarMode.Week -> R.string.agents_tasks_kernel_calendar_week
                    CalendarMode.Month -> R.string.agents_tasks_kernel_calendar_month
                }
                JSegment(label = stringResource(labelRes))
            },
            selected = PersonalCalendarModes.indexOf(mode).coerceAtLeast(0),
            onSelect = { idx -> onModeChange(PersonalCalendarModes[idx]) },
            compact = true,
            modifier = Modifier.fillMaxWidth().testTag("personal-calendar-mode"),
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIconButton(
                icon = PersonaIcons.back,
                contentDescription = stringResource(R.string.agents_tasks_kernel_calendar_previous),
                onClick = { onAnchorChange(shiftCalendarAnchor(anchor, mode, -1)) },
                modifier = Modifier.testTag("personal-calendar-prev"),
            )
            Text(
                text = formatCalendarRangeTitle(mode, anchor),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f).testTag("personal-calendar-range"),
            )
            JButton(
                text = stringResource(R.string.agents_tasks_kernel_calendar_today),
                onClick = { onAnchorChange(LocalDate.now()) },
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                modifier = Modifier.testTag("personal-calendar-today"),
            )
            JIconButton(
                icon = PersonaIcons.forward,
                contentDescription = stringResource(R.string.agents_tasks_kernel_calendar_next),
                onClick = { onAnchorChange(shiftCalendarAnchor(anchor, mode, 1)) },
                modifier = Modifier.testTag("personal-calendar-next"),
            )
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_calendar_show_done),
                selected = showDone,
                onClick = onToggleShowDone,
                modifier = Modifier.testTag("personal-calendar-show-done"),
            )
        }
    }
}

internal fun LazyListScope.personalTodosCalendarBody(
    load: TaskLoadState<PersonalTodoCalendar>,
    anchor: LocalDate,
    onOpenTodo: (TodoID) -> Unit,
    onRetry: () -> Unit,
    onCreateForDate: (LocalDate) -> Unit,
) {
    val calendar = load.value
    if (calendar == null) {
        when (load) {
            TaskLoadState.Idle, is TaskLoadState.Loading -> item(key = "personal-calendar-loading") {
                JLoading(text = stringResource(R.string.agents_tasks_kernel_loading))
            }
            is TaskLoadState.Failed -> item(key = "personal-calendar-error") {
                Spacer(Modifier.height(Tokens.Space.m))
                JNotice(
                    title = stringResource(R.string.agents_tasks_kernel_load_failed_title),
                    text = load.error.message?.takeIf(String::isNotBlank)
                        ?: stringResource(R.string.agents_tasks_kernel_load_failed_body),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                    onAction = onRetry,
                )
            }
            is TaskLoadState.Loaded -> Unit
        }
        return
    }
    if (calendar.entries.isEmpty()) {
        item(key = "personal-calendar-empty") {
            JEmptyState(
                title = stringResource(R.string.agents_tasks_kernel_calendar_empty_title),
                description = stringResource(R.string.agents_tasks_kernel_calendar_empty_body),
                icon = PersonaIcons.calendarView,
                action = {
                    JButton(
                        text = stringResource(R.string.agents_tasks_kernel_personal_new),
                        onClick = { onCreateForDate(anchor) },
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                    )
                },
            )
        }
        return
    }
    val grouped = calendar.entries.groupBy { it.day }.toSortedMap()
    grouped.forEach { (day, entries) ->
        item(key = "personal-cal-day-$day") {
            val formattedDay = runCatching {
                DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).format(LocalDate.parse(day))
            }.getOrDefault(day)
            JSectionHeader(title = formattedDay, count = entries.size)
        }
        entries.forEachIndexed { index, entry ->
            item(key = "personal-cal-entry-$day-${entry.id.raw}-$index") {
                JGroupItem(GroupPosition.of(index, entries.size)) {
                    PersonalCalendarEntryRow(entry = entry, onClick = { onOpenTodo(entry.id) })
                }
            }
        }
    }
}

@Composable
private fun PersonalCalendarEntryRow(
    entry: PersonalTodoCalendar.Entry,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val timeLabel = if (entry.allDay) {
        stringResource(R.string.agents_tasks_kernel_calendar_all_day)
    } else {
        TasksKernelFormat.formatTimestamp(entry.dueAt)
    }
    JRow(
        onClick = onClick,
        chevron = true,
        modifier = Modifier.testTag("personal-calendar-entry-${entry.id.raw}"),
    ) {
        Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
            JIcon(
                icon = if (entry.done) PersonaIcons.successFilled else PersonaIcons.calendarView,
                contentDescription = null,
                tint = if (entry.done) palette.ink3 else palette.accent,
            )
            Spacer(Modifier.width(Tokens.Space.m))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = entry.title,
                    style = PersonaTheme.type.body.copy(
                        textDecoration = if (entry.done) TextDecoration.LineThrough else TextDecoration.None,
                    ),
                    color = if (entry.done) palette.ink3 else palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (timeLabel.isNotBlank()) {
                        JTag(text = timeLabel)
                    }
                    if (entry.reminding) {
                        JTag(text = stringResource(R.string.agents_tasks_kernel_calendar_reminder), status = Status.Waiting)
                    }
                    if (entry.scheduleOnly) {
                        JTag(text = stringResource(R.string.agents_tasks_kernel_schedule_only_tag))
                    }
                }
            }
        }
    }
}
