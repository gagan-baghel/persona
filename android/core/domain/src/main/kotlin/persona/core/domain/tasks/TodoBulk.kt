package persona.core.domain.tasks

import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.TemporalAdjusters
import persona.core.contracts.Todo
import persona.core.contracts.TodoDue
import persona.core.contracts.parseTime

/**
 * Pure domain helpers and action types for bulk operations on multiple to-dos
 * (aligned with Web `web/src/features/todos/list/bulk-store.ts` and `useTodoBulk.ts`).
 */
sealed interface TodoBulkAction {
    data object Complete : TodoBulkAction
    /** Moves each selected to-do's due date to [day], preserving any existing time-of-day, or clears it when null. */
    data class SetDue(val day: LocalDate?) : TodoBulkAction
    /** Sets each selected to-do's priority (`"high"`, `""` normal, or `"low"`). */
    data class SetPriority(val priority: String) : TodoBulkAction
    data object Delete : TodoBulkAction
}

/** Progress of an in-flight bulk batch (`done` out of `total`). */
data class TodoBulkProgress(val done: Int, val total: Int)

/**
 * Reversible batch completion record: each entry stores `(todoId, savedDoneAt)` so Undo only reopens
 * to-dos that remain in the exact completed state left by this batch (mirroring Web `useTodoBulk.ts`).
 */
data class TodoBulkUndo(
    val count: Int,
    val completed: List<Pair<String, String?>>,
)

/** Quick due-date presets matching Web `dueChoices`: today, tomorrow, and the start of next week. */
data class BulkDuePresets(
    val today: LocalDate,
    val tomorrow: LocalDate,
    val nextWeek: LocalDate,
)

fun bulkDuePresets(now: Instant, zone: ZoneId, firstDayOfWeek: DayOfWeek): BulkDuePresets {
    val today = now.atZone(zone).toLocalDate()
    return BulkDuePresets(
        today = today,
        tomorrow = today.plusDays(1),
        nextWeek = today.with(TemporalAdjusters.next(firstDayOfWeek)),
    )
}

/**
 * Computes the [TodoDue] for moving this to-do onto [day] (Web `duePatch`):
 * if it currently carries a timed `due_at`, its local wall-clock hour/minute is preserved on [day];
 * otherwise it becomes an all-day `due_date`.
 */
fun Todo.dueForDay(day: LocalDate, zone: ZoneId): TodoDue {
    val existing = parseTime(dueAt)?.atZone(zone)?.toLocalTime()
    return if (existing != null) {
        TodoDue.At(day.atTime(existing).atZone(zone).toInstant())
    } else {
        TodoDue.Day(day)
    }
}

/** Narrow write seam used by the bulk selection state machine; backed by [TasksStore] in production and fakes in tests. */
interface TodoBulkExecutor {
    suspend fun completeTodo(todo: Todo): Todo
    suspend fun reopenTodo(todo: Todo): Todo
    suspend fun setTodoDue(id: String, due: TodoDue): Todo
    suspend fun clearTodoDue(id: String): Todo
    suspend fun setTodoPriority(id: String, priority: String): Todo
    suspend fun deleteTodo(id: String)
    fun reloadTodos()
}
