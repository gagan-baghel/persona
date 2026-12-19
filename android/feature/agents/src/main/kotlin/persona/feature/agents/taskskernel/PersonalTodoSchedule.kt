package persona.feature.agents.taskskernel

import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.temporal.ChronoUnit
import java.util.Locale
import persona.core.contracts.api.FieldUpdate
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.parseTime

/** Quick due-date capsules aligned with Web `PersonalTodoDrawer.tsx`. */
enum class PersonalQuickDuePreset {
    Today,
    Tomorrow,
    NextWeek,
}

/** Quick reminder presets offered in the Personal To-do editor. */
enum class PersonalReminderPreset {
    Before30Minutes,
    Before1Hour,
    In1Hour,
    TomorrowMorning,
}

/** Local civil date + optional time-of-day draft for a Personal To-do's due schedule. */
data class PersonalTodoDueDraft(
    val date: LocalDate? = null,
    val time: LocalTime? = null,
) {
    val hasDue: Boolean get() = date != null
}

/** Wire updates produced by [PersonalTodoSchedule.buildDuePlanUpdates] (never both non-null Sets). */
data class PersonalTodoDueWireUpdate(
    val dueAt: FieldUpdate<String>? = null,
    val dueDate: FieldUpdate<String>? = null,
)

/** Pure, zone- and clock-injectable schedule calculations for Personal To-dos. */
object PersonalTodoSchedule {
    val QuickDueTimes: List<LocalTime> = listOf(
        LocalTime.of(9, 0),
        LocalTime.of(12, 0),
        LocalTime.of(18, 0),
    )

    val DefaultDueTime: LocalTime = LocalTime.of(18, 0)
    val TomorrowMorningTime: LocalTime = LocalTime.of(9, 0)

    /** Latest civil date guaranteed to serialize at or before the server's `SomedayNoDate` (`9999-12-31T00:00:00Z`) in any time zone. */
    val LatestSomedayDate: LocalDate = LocalDate.of(9999, 12, 30)

    private const val SOMEDAY_NO_DATE_YEAR = 9999

    /** Civil-date choices for Today, Tomorrow, and the first day of next week in [locale]. */
    fun quickDueDates(today: LocalDate, locale: Locale = Locale.getDefault()): Map<PersonalQuickDuePreset, LocalDate> = mapOf(
        PersonalQuickDuePreset.Today to today,
        PersonalQuickDuePreset.Tomorrow to today.plusDays(1),
        PersonalQuickDuePreset.NextWeek to TasksKernelFormat.startOfWeek(today, locale).plusDays(7),
    )

    /** Matches an all-day due draft against one of the quick capsules, or null when timed/custom/unset. */
    fun matchQuickDuePreset(
        draft: PersonalTodoDueDraft,
        today: LocalDate,
        locale: Locale = Locale.getDefault(),
    ): PersonalQuickDuePreset? {
        if (draft.time != null || draft.date == null) return null
        val choices = quickDueDates(today, locale)
        return choices.entries.firstOrNull { (_, candidate) -> candidate == draft.date }?.key
    }

    /** Extracts a local [PersonalTodoDueDraft] from an existing item or an initial calendar date. */
    fun splitDueFields(
        existing: PersonalTodoItem?,
        initialDueDate: LocalDate? = null,
        zone: ZoneId = ZoneId.systemDefault(),
    ): PersonalTodoDueDraft {
        val dueAt = existing?.dueAt?.let(::parseTime)
        if (dueAt != null) {
            val local = dueAt.atZone(zone)
            return PersonalTodoDueDraft(
                date = local.toLocalDate(),
                time = local.toLocalTime().truncatedTo(ChronoUnit.MINUTES),
            )
        }
        val dueDate = existing?.dueDate?.trim()?.takeIf(String::isNotEmpty)?.let { raw ->
            runCatching { LocalDate.parse(raw) }.getOrNull()
        }
        if (dueDate != null) {
            return PersonalTodoDueDraft(date = dueDate, time = null)
        }
        if (existing == null && initialDueDate != null) {
            return PersonalTodoDueDraft(date = initialDueDate, time = null)
        }
        return PersonalTodoDueDraft()
    }

    /**
     * Converts [current] due draft into mutually exclusive `due_at` / `due_date` wire fields for
     * `/api/v1/modules/personal-todos/items` (omits unchanged values on edit; sends explicit null on clear).
     */
    fun buildDuePlanUpdates(
        initial: PersonalTodoDueDraft,
        current: PersonalTodoDueDraft,
        existing: PersonalTodoItem?,
        zone: ZoneId = ZoneId.systemDefault(),
    ): PersonalTodoDueWireUpdate {
        if (existing == null) {
            val date = current.date ?: return PersonalTodoDueWireUpdate()
            val time = current.time
            return if (time != null) {
                PersonalTodoDueWireUpdate(dueAt = FieldUpdate.Set(toRfc3339Utc(date, time, zone)))
            } else {
                PersonalTodoDueWireUpdate(dueDate = FieldUpdate.Set(date.toString()))
            }
        }
        if (current == initial) return PersonalTodoDueWireUpdate()
        val hadDue = !existing.dueDate.isNullOrBlank() || !existing.dueAt.isNullOrBlank()
        val date = current.date
        if (date == null) {
            if (!hadDue) return PersonalTodoDueWireUpdate()
            return PersonalTodoDueWireUpdate(
                dueAt = if (!existing.dueAt.isNullOrBlank()) FieldUpdate.Clear else null,
                dueDate = FieldUpdate.Clear,
            )
        }
        val time = current.time
        return if (time != null) {
            PersonalTodoDueWireUpdate(dueAt = FieldUpdate.Set(toRfc3339Utc(date, time, zone)))
        } else {
            PersonalTodoDueWireUpdate(dueDate = FieldUpdate.Set(date.toString()))
        }
    }

    /** Extracts the local reminder date/time from [existing], truncated to minutes. */
    fun initialRemindDateTime(
        existing: PersonalTodoItem?,
        zone: ZoneId = ZoneId.systemDefault(),
    ): LocalDateTime? = existing?.remindAt?.let(::parseTime)
        ?.atZone(zone)
        ?.toLocalDateTime()
        ?.truncatedTo(ChronoUnit.MINUTES)

    /**
     * Converts [current] reminder draft into a `remind_at` wire update (RFC3339 UTC on set,
     * explicit JSON null on clear, omitted when unchanged).
     */
    fun buildRemindPlanUpdate(
        initial: LocalDateTime?,
        current: LocalDateTime?,
        existing: PersonalTodoItem?,
        zone: ZoneId = ZoneId.systemDefault(),
    ): FieldUpdate<String>? {
        if (existing == null) {
            return current?.let { FieldUpdate.Set(toRfc3339Utc(it, zone)) }
        }
        if (current == initial) return null
        val hadRemind = !existing.remindAt.isNullOrBlank()
        if (current == null) {
            return if (hadRemind) FieldUpdate.Clear else null
        }
        return FieldUpdate.Set(toRfc3339Utc(current, zone))
    }

    /** Resolves a quick reminder preset relative to [due] (when timed) or [now]. */
    fun resolveReminderPreset(
        preset: PersonalReminderPreset,
        due: PersonalTodoDueDraft,
        now: LocalDateTime,
    ): LocalDateTime? = when (preset) {
        PersonalReminderPreset.Before30Minutes -> {
            val d = due.date
            val t = due.time
            if (d != null && t != null) d.atTime(t).minusMinutes(30).truncatedTo(ChronoUnit.MINUTES) else null
        }
        PersonalReminderPreset.Before1Hour -> {
            val d = due.date
            val t = due.time
            if (d != null && t != null) d.atTime(t).minusHours(1).truncatedTo(ChronoUnit.MINUTES) else null
        }
        PersonalReminderPreset.In1Hour -> now.plusHours(1).truncatedTo(ChronoUnit.MINUTES)
        PersonalReminderPreset.TomorrowMorning -> now.toLocalDate().plusDays(1).atTime(TomorrowMorningTime)
    }

    /** Earliest valid Someday return date (strictly in the future so the server accepts start-of-day in [zone]). */
    fun earliestSomedayDate(today: LocalDate): LocalDate = today.plusDays(1)

    /** Formats a chosen future Someday return [date] as an RFC3339 UTC instant at local start-of-day. */
    fun somedayUntilWire(date: LocalDate, zone: ZoneId = ZoneId.systemDefault()): String =
        date.atStartOfDay(zone).toInstant().toString()

    /** True when [raw] represents the server's dateless Someday sentinel (`9999-12-31T00:00:00Z`). */
    fun isSomedayNoDate(raw: String?): Boolean {
        val instant = parseTime(raw) ?: return false
        return instant.atZone(ZoneId.of("UTC")).year >= SOMEDAY_NO_DATE_YEAR
    }

    fun toRfc3339Utc(date: LocalDate, time: LocalTime, zone: ZoneId = ZoneId.systemDefault()): String =
        toRfc3339Utc(date.atTime(time), zone)

    fun toRfc3339Utc(localDateTime: LocalDateTime, zone: ZoneId = ZoneId.systemDefault()): String =
        localDateTime.truncatedTo(ChronoUnit.MINUTES).atZone(zone).toInstant().toString()

    fun formatShortDate(date: LocalDate, locale: Locale = Locale.getDefault()): String =
        DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).format(date)

    fun formatTime(time: LocalTime, locale: Locale = Locale.getDefault()): String =
        DateTimeFormatter.ofPattern("HH:mm", locale).format(time.truncatedTo(ChronoUnit.MINUTES))

    fun formatLocalDateTime(dt: LocalDateTime, locale: Locale = Locale.getDefault()): String =
        DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT).withLocale(locale).format(dt.truncatedTo(ChronoUnit.MINUTES))

    /** Formats a Someday `someday_until` wire instant, returning [noDateLabel] for the year-9999 sentinel. */
    fun formatSomedayUntil(
        raw: String?,
        noDateLabel: String,
        zone: ZoneId = ZoneId.systemDefault(),
        locale: Locale = Locale.getDefault(),
    ): String {
        if (raw.isNullOrBlank()) return noDateLabel
        if (isSomedayNoDate(raw)) return noDateLabel
        val instant = parseTime(raw) ?: return raw
        val zoned = instant.atZone(zone)
        return if (zoned.hour == 0 && zoned.minute == 0 && zoned.second == 0) {
            DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale).format(zoned.toLocalDate())
        } else {
            DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT).withLocale(locale).format(zoned)
        }
    }
}
