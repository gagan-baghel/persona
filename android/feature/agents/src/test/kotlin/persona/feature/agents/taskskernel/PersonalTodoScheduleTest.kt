package persona.feature.agents.taskskernel

import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.ZoneId
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.FieldUpdate
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.generated.TodoID

class PersonalTodoScheduleTest {
    private val utc = ZoneId.of("UTC")
    private val shanghai = ZoneId.of("Asia/Shanghai")

    private fun item(
        dueDate: String? = null,
        dueAt: String? = null,
        remindAt: String? = null,
        somedayUntil: String? = null,
    ) = PersonalTodoItem(
        id = TodoID("pt-1"),
        title = "Book flight",
        createdAt = "2026-12-01T08:00:00Z",
        updatedAt = "2026-12-01T08:00:00Z",
        dueDate = dueDate,
        dueAt = dueAt,
        remindAt = remindAt,
        somedayUntil = somedayUntil,
    )

    @Test
    fun quickDueDatesFollowLocaleWeekStartAndMatchAllDayOnly() {
        // Monday 2026-12-14
        val monday = LocalDate.of(2026, 12, 14)
        val usChoices = PersonalTodoSchedule.quickDueDates(monday, Locale.US)
        assertEquals(LocalDate.of(2026, 12, 14), usChoices[PersonalQuickDuePreset.Today])
        assertEquals(LocalDate.of(2026, 12, 15), usChoices[PersonalQuickDuePreset.Tomorrow])
        // US week starts Sunday (Dec 13), so next week starts Sunday Dec 20.
        assertEquals(LocalDate.of(2026, 12, 20), usChoices[PersonalQuickDuePreset.NextWeek])

        val cnChoices = PersonalTodoSchedule.quickDueDates(monday, Locale.CHINA)
        // China week starts Monday (Dec 14), so next week starts Monday Dec 21.
        assertEquals(LocalDate.of(2026, 12, 21), cnChoices[PersonalQuickDuePreset.NextWeek])

        assertEquals(
            PersonalQuickDuePreset.Today,
            PersonalTodoSchedule.matchQuickDuePreset(PersonalTodoDueDraft(monday, null), monday, Locale.US),
        )
        assertEquals(
            PersonalQuickDuePreset.Tomorrow,
            PersonalTodoSchedule.matchQuickDuePreset(PersonalTodoDueDraft(monday.plusDays(1), null), monday, Locale.US),
        )
        // Timed due dates never match an all-day quick preset.
        assertNull(
            PersonalTodoSchedule.matchQuickDuePreset(
                PersonalTodoDueDraft(monday, LocalTime.of(14, 0)),
                monday,
                Locale.US,
            ),
        )
        assertNull(
            PersonalTodoSchedule.matchQuickDuePreset(PersonalTodoDueDraft(), monday, Locale.US),
        )
    }

    @Test
    fun splitDueFieldsParsesUtcOffsetsCivilDatesAndInitialDate() {
        val fromUtcDueAt = PersonalTodoSchedule.splitDueFields(
            existing = item(dueAt = "2026-12-15T10:30:00Z"),
            zone = shanghai,
        )
        assertEquals(LocalDate.of(2026, 12, 15), fromUtcDueAt.date)
        assertEquals(LocalTime.of(18, 30), fromUtcDueAt.time)

        val fromOffsetDueAt = PersonalTodoSchedule.splitDueFields(
            existing = item(dueAt = "2026-12-15T18:30:00+08:00"),
            zone = shanghai,
        )
        assertEquals(LocalDate.of(2026, 12, 15), fromOffsetDueAt.date)
        assertEquals(LocalTime.of(18, 30), fromOffsetDueAt.time)

        val fromCivil = PersonalTodoSchedule.splitDueFields(
            existing = item(dueDate = "2026-12-18"),
            zone = shanghai,
        )
        assertEquals(LocalDate.of(2026, 12, 18), fromCivil.date)
        assertNull(fromCivil.time)

        val fromInitial = PersonalTodoSchedule.splitDueFields(
            existing = null,
            initialDueDate = LocalDate.of(2026, 12, 20),
            zone = shanghai,
        )
        assertEquals(LocalDate.of(2026, 12, 20), fromInitial.date)
        assertNull(fromInitial.time)
    }

    @Test
    fun buildDuePlanUpdatesEnforcesMutualExclusionAndExplicitClear() {
        // Create all-day
        val createAllDay = PersonalTodoSchedule.buildDuePlanUpdates(
            initial = PersonalTodoDueDraft(),
            current = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), null),
            existing = null,
            zone = shanghai,
        )
        assertNull(createAllDay.dueAt)
        assertEquals(FieldUpdate.Set("2026-12-15"), createAllDay.dueDate)

        // Create timed (Asia/Shanghai 18:30 -> UTC 10:30)
        val createTimed = PersonalTodoSchedule.buildDuePlanUpdates(
            initial = PersonalTodoDueDraft(),
            current = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), LocalTime.of(18, 30)),
            existing = null,
            zone = shanghai,
        )
        assertEquals(FieldUpdate.Set("2026-12-15T10:30:00Z"), createTimed.dueAt)
        assertNull(createTimed.dueDate)

        // Edit unchanged omits both fields
        val existingTimed = item(dueAt = "2026-12-15T10:30:00Z")
        val initialTimed = PersonalTodoSchedule.splitDueFields(existingTimed, zone = shanghai)
        val unchanged = PersonalTodoSchedule.buildDuePlanUpdates(initialTimed, initialTimed, existingTimed, shanghai)
        assertNull(unchanged.dueAt)
        assertNull(unchanged.dueDate)

        // Edit timed -> all-day sends only due_date (server clears due_at)
        val toAllDay = PersonalTodoSchedule.buildDuePlanUpdates(
            initial = initialTimed,
            current = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), null),
            existing = existingTimed,
            zone = shanghai,
        )
        assertNull(toAllDay.dueAt)
        assertEquals(FieldUpdate.Set("2026-12-15"), toAllDay.dueDate)

        // Edit clear from timed sends explicit Clear
        val clearTimed = PersonalTodoSchedule.buildDuePlanUpdates(
            initial = initialTimed,
            current = PersonalTodoDueDraft(),
            existing = existingTimed,
            zone = shanghai,
        )
        assertEquals(FieldUpdate.Clear, clearTimed.dueAt)
        assertEquals(FieldUpdate.Clear, clearTimed.dueDate)

        // Edit all-day -> timed sends only due_at
        val existingCivil = item(dueDate = "2026-12-15")
        val initialCivil = PersonalTodoSchedule.splitDueFields(existingCivil, zone = utc)
        val toTimed = PersonalTodoSchedule.buildDuePlanUpdates(
            initial = initialCivil,
            current = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), LocalTime.of(9, 15)),
            existing = existingCivil,
            zone = utc,
        )
        assertEquals(FieldUpdate.Set("2026-12-15T09:15:00Z"), toTimed.dueAt)
        assertNull(toTimed.dueDate)
    }

    @Test
    fun reminderPresetsAndWireUpdatesConvertLocalTimeToRfc3339Utc() {
        val now = LocalDateTime.of(2026, 12, 14, 14, 20)
        val allDayDue = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), null)
        val timedDue = PersonalTodoDueDraft(LocalDate.of(2026, 12, 15), LocalTime.of(16, 0))

        assertNull(PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before30Minutes, allDayDue, now))
        assertNull(PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before1Hour, allDayDue, now))
        assertEquals(
            LocalDateTime.of(2026, 12, 15, 15, 30),
            PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before30Minutes, timedDue, now),
        )
        assertEquals(
            LocalDateTime.of(2026, 12, 15, 15, 0),
            PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before1Hour, timedDue, now),
        )
        assertEquals(
            LocalDateTime.of(2026, 12, 14, 15, 20),
            PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.In1Hour, allDayDue, now),
        )
        assertEquals(
            LocalDateTime.of(2026, 12, 15, 9, 0),
            PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.TomorrowMorning, allDayDue, now),
        )

        // Create with reminder
        val createdRemind = PersonalTodoSchedule.buildRemindPlanUpdate(
            initial = null,
            current = LocalDateTime.of(2026, 12, 15, 9, 0),
            existing = null,
            zone = shanghai,
        )
        assertEquals(FieldUpdate.Set("2026-12-15T01:00:00Z"), createdRemind)

        // Edit unchanged omits remind_at
        val existingWithRemind = item(remindAt = "2026-12-15T01:00:00Z")
        val initialRemind = PersonalTodoSchedule.initialRemindDateTime(existingWithRemind, shanghai)
        assertEquals(LocalDateTime.of(2026, 12, 15, 9, 0), initialRemind)
        assertNull(PersonalTodoSchedule.buildRemindPlanUpdate(initialRemind, initialRemind, existingWithRemind, shanghai))

        // Edit clear sends FieldUpdate.Clear
        assertEquals(
            FieldUpdate.Clear,
            PersonalTodoSchedule.buildRemindPlanUpdate(initialRemind, null, existingWithRemind, shanghai),
        )
    }

    @Test
    fun somedayUntilWireAndSentinelFormatting() {
        assertEquals(LocalDate.of(2026, 12, 15), PersonalTodoSchedule.earliestSomedayDate(LocalDate.of(2026, 12, 14)))
        // Local midnight in Asia/Shanghai (+08:00) -> previous day 16:00:00Z
        assertEquals(
            "2026-12-14T16:00:00Z",
            PersonalTodoSchedule.somedayUntilWire(LocalDate.of(2026, 12, 15), shanghai),
        )
        assertTrue(PersonalTodoSchedule.isSomedayNoDate("9999-12-31T00:00:00Z"))
        assertFalse(PersonalTodoSchedule.isSomedayNoDate("2026-12-20T00:00:00Z"))
        assertEquals(
            "No return date",
            PersonalTodoSchedule.formatSomedayUntil("9999-12-31T00:00:00Z", "No return date", utc, Locale.US),
        )
        val formattedFuture = PersonalTodoSchedule.formatSomedayUntil("2026-12-20T00:00:00Z", "No return date", utc, Locale.US)
        assertFalse(formattedFuture.contains("9999"))
        assertTrue(formattedFuture.contains("2026"))
    }
}
