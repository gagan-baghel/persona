package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.ZoneId
import java.time.temporal.ChronoUnit
import java.util.Locale
import java.util.UUID
import kotlinx.coroutines.launch
import persona.core.contracts.api.PersonalTodoCreate
import persona.core.contracts.api.PersonalTodoHandoffInput
import persona.core.contracts.api.PersonalTodoHandoffOffers
import persona.core.contracts.api.PersonalTodoHandoffReceipt
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPatch
import persona.core.contracts.api.PersonalTodoPlan
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.api.PersonalTodoStep
import persona.core.contracts.api.PersonalTodoStepID
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDatePickerDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.JTimePickerDialog
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.agents.R
import persona.feature.chat.DictationMic
import persona.feature.chat.rememberDictation
import persona.feature.chat.withDictation

private val PriorityOrder = listOf(
    PersonalTodoPriority.Normal,
    PersonalTodoPriority.High,
    PersonalTodoPriority.Low,
)

private enum class EditorPickerDialog {
    DueDate,
    DueTime,
    RemindDate,
    RemindCustomDate,
    RemindTime,
}

/**
 * Create or edit bottom sheet for Personal To-dos; supports quick due dates, exact `due_at` time,
 * `remind_at` reminders, priority, section, checklist steps, and notes dictation.
 */
@Composable
internal fun PersonalTodoEditorSheet(
    controller: PersonalTodosController,
    existing: PersonalTodoItem? = null,
    initialDueDate: LocalDate? = null,
    onDismiss: () -> Unit,
    onSaved: (PersonalTodoItem) -> Unit,
    zone: ZoneId = ZoneId.systemDefault(),
    today: LocalDate = LocalDate.now(zone),
    now: LocalDateTime = LocalDateTime.now(zone),
) {
    val scheduleOnly = existing?.scheduleOnly == true
    val initialDue = remember(existing?.id?.raw, existing?.dueAt, existing?.dueDate, initialDueDate, zone) {
        PersonalTodoSchedule.splitDueFields(existing, initialDueDate, zone)
    }
    val initialRemind = remember(existing?.id?.raw, existing?.remindAt, zone) {
        PersonalTodoSchedule.initialRemindDateTime(existing, zone)
    }
    var title by rememberSaveable(existing?.id?.raw) { mutableStateOf(existing?.title.orEmpty()) }
    var notes by rememberSaveable(existing?.id?.raw) { mutableStateOf(existing?.notes.orEmpty()) }
    var section by rememberSaveable(existing?.id?.raw) { mutableStateOf(existing?.section.orEmpty()) }
    var priority by remember(existing?.id?.raw) {
        mutableStateOf(
            if (existing?.priority in PriorityOrder) existing!!.priority else PersonalTodoPriority.Normal,
        )
    }
    var dueDateText by rememberSaveable(existing?.id?.raw, initialDueDate?.toString()) {
        mutableStateOf(initialDue.date?.toString().orEmpty())
    }
    var dueTimeText by rememberSaveable(existing?.id?.raw, initialDueDate?.toString()) {
        mutableStateOf(initialDue.time?.toString().orEmpty())
    }
    var remindText by rememberSaveable(existing?.id?.raw) {
        mutableStateOf(initialRemind?.toString().orEmpty())
    }
    var activePicker by remember { mutableStateOf<EditorPickerDialog?>(null) }
    val steps = remember(existing?.id?.raw) {
        mutableStateListOf<PersonalTodoStep>().apply { addAll(existing?.checklist.orEmpty()) }
    }
    var newStepTitle by rememberSaveable(existing?.id?.raw) { mutableStateOf("") }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)
    val dictate = if (!scheduleOnly) {
        key(existing?.id?.raw ?: "new") {
            rememberDictation(
                onHeard = { heard -> notes = withDictation(notes, heard) },
                onError = { message -> errorText = message },
                prompt = stringResource(R.string.agents_todo_notes_dictation_prompt),
            )
        }
    } else null

    val dueDraft = PersonalTodoDueDraft(
        date = dueDateText.takeIf(String::isNotBlank)?.let { runCatching { LocalDate.parse(it) }.getOrNull() },
        time = dueTimeText.takeIf(String::isNotBlank)?.let { runCatching { LocalTime.parse(it) }.getOrNull() },
    )
    val remindDraft = remindText.takeIf(String::isNotBlank)?.let { runCatching { LocalDateTime.parse(it) }.getOrNull() }
    val locale = LocalConfiguration.current.locales[0] ?: Locale.getDefault()

    JSheet(
        onDismiss = {
            dictate?.cancel()
            onDismiss()
        },
        title = stringResource(
            if (existing == null) R.string.agents_tasks_kernel_personal_new
            else R.string.agents_tasks_kernel_personal_edit,
        ),
        dismissible = !saving,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().imePadding().testTag("personal-editor-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            if (scheduleOnly) {
                JNotice(
                    text = stringResource(R.string.agents_tasks_kernel_schedule_only_notice),
                    status = Status.Idle,
                    icon = PersonaIcons.info,
                )
            }
            errorText?.let { JNotice(text = it, status = Status.NeedsYou, icon = PersonaIcons.error) }
            if (!scheduleOnly) {
                JTextField(
                    value = title,
                    onValueChange = { title = it },
                    label = stringResource(R.string.agents_tasks_kernel_field_title),
                    placeholder = stringResource(R.string.agents_tasks_kernel_personal_title_placeholder),
                    singleLine = true,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth().testTag("personal-editor-title"),
                )
                JTextField(
                    value = notes,
                    onValueChange = { notes = it },
                    label = stringResource(R.string.agents_tasks_kernel_field_notes),
                    placeholder = stringResource(R.string.agents_tasks_kernel_field_notes_placeholder),
                    minLines = 2,
                    maxLines = 6,
                    enabled = !saving,
                    readingContent = true,
                    supportingText = dictate?.heard?.takeIf(String::isNotBlank),
                    trailing = dictate?.let { d ->
                        {
                            DictationMic(
                                control = d,
                                label = stringResource(R.string.agents_todo_notes_dictate),
                                enabled = !saving,
                            )
                        }
                    },
                    modifier = Modifier.fillMaxWidth().testTag("personal-editor-notes"),
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_priority_label),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )
                JSegmented(
                    options = PriorityOrder.map { p -> JSegment(stringResource(TasksKernelFormat.priorityLabelRes(p))) },
                    selected = PriorityOrder.indexOf(priority).coerceAtLeast(0),
                    onSelect = { idx -> priority = PriorityOrder[idx] },
                    compact = true,
                    modifier = Modifier.fillMaxWidth().testTag("personal-editor-priority"),
                )
            }
            JDivider()
            PersonalTodoDueSection(
                due = dueDraft,
                today = today,
                locale = locale,
                enabled = !saving,
                onSelectQuickDue = { preset ->
                    val currentPreset = PersonalTodoSchedule.matchQuickDuePreset(dueDraft, today, locale)
                    if (currentPreset == preset) {
                        dueDateText = ""
                        dueTimeText = ""
                    } else {
                        val picked = PersonalTodoSchedule.quickDueDates(today, locale).getValue(preset)
                        dueDateText = picked.toString()
                        dueTimeText = ""
                    }
                },
                onPickDate = { activePicker = EditorPickerDialog.DueDate },
                onSelectTime = { time -> dueTimeText = time?.toString().orEmpty() },
                onPickTime = { activePicker = EditorPickerDialog.DueTime },
                onClearDue = {
                    dueDateText = ""
                    dueTimeText = ""
                },
            )
            JDivider()
            PersonalTodoReminderSection(
                due = dueDraft,
                remind = remindDraft,
                alreadyReminded = existing?.doneAt == null &&
                    !existing?.remindedAt.isNullOrBlank() &&
                    remindDraft != null &&
                    remindDraft == initialRemind,
                now = now,
                locale = locale,
                enabled = !saving,
                onSelectPreset = { preset ->
                    val resolved = PersonalTodoSchedule.resolveReminderPreset(preset, dueDraft, now)
                    if (resolved != null) remindText = resolved.toString()
                },
                onPickCustom = { activePicker = EditorPickerDialog.RemindCustomDate },
                onPickRemindDate = { activePicker = EditorPickerDialog.RemindDate },
                onPickRemindTime = { activePicker = EditorPickerDialog.RemindTime },
                onClearRemind = { remindText = "" },
            )
            if (!scheduleOnly) {
                JDivider()
                JTextField(
                    value = section,
                    onValueChange = { section = it },
                    label = stringResource(R.string.agents_tasks_kernel_section_label),
                    placeholder = stringResource(R.string.agents_tasks_kernel_section_placeholder),
                    singleLine = true,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth().testTag("personal-editor-section"),
                )
                PersonalChecklistEditor(
                    steps = steps,
                    draft = newStepTitle,
                    onDraftChange = { newStepTitle = it },
                    onAddStep = {
                        val trimmed = newStepTitle.trim()
                        if (trimmed.isNotEmpty()) {
                            steps.add(PersonalTodoStep(PersonalTodoStepID("step-${UUID.randomUUID()}"), trimmed, false))
                            newStepTitle = ""
                        }
                    },
                    onRemoveStep = { idx -> if (idx in steps.indices) steps.removeAt(idx) },
                    enabled = !saving,
                )
            }
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = {
                        dictate?.cancel()
                        onDismiss()
                    },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                )
                JButton(
                    text = stringResource(
                        if (existing == null) R.string.agents_tasks_kernel_create
                        else R.string.agents_tasks_kernel_save_action,
                    ),
                    onClick = {
                        if ((!scheduleOnly && title.isBlank()) || saving || dictate?.active == true) return@JButton
                        saving = true
                        errorText = null
                        val dueWire = PersonalTodoSchedule.buildDuePlanUpdates(initialDue, dueDraft, existing, zone)
                        val remindWire = PersonalTodoSchedule.buildRemindPlanUpdate(initialRemind, remindDraft, existing, zone)
                        val trimmedSection = section.trim()
                        val sectionUpdate = when {
                            scheduleOnly -> null
                            existing == null -> trimmedSection.takeIf(String::isNotEmpty)
                            trimmedSection != existing.section.orEmpty() -> trimmedSection
                            else -> null
                        }
                        val plan = PersonalTodoPlan(
                            dueAt = dueWire.dueAt,
                            dueDate = dueWire.dueDate,
                            remindAt = remindWire,
                            priority = priority,
                            section = sectionUpdate,
                            checklist = if (!scheduleOnly) steps.toList() else null,
                        )
                        scope.launch {
                            val result = if (existing == null) {
                                controller.create(
                                    PersonalTodoCreate(
                                        title = title.trim(),
                                        notes = notes.takeIf(String::isNotBlank),
                                        plan = plan,
                                    ),
                                )
                            } else {
                                controller.patch(
                                    existing.id,
                                    PersonalTodoPatch(
                                        title = if (scheduleOnly) null else title.trim(),
                                        notes = if (scheduleOnly) null else notes,
                                        plan = plan,
                                    ),
                                )
                            }
                            saving = false
                            result.onSuccess(onSaved).onFailure { error ->
                                errorText = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = (scheduleOnly || title.isNotBlank()) && !saving && dictate?.active != true,
                    loading = saving,
                    modifier = Modifier.testTag("personal-editor-submit"),
                )
            }
        }
    }

    when (activePicker) {
        EditorPickerDialog.DueDate -> JDatePickerDialog(
            initial = dueDraft.date ?: today,
            onPick = { picked -> dueDateText = picked.toString() },
            onDismiss = { activePicker = null },
        )
        EditorPickerDialog.DueTime -> JTimePickerDialog(
            initial = dueDraft.time ?: PersonalTodoSchedule.DefaultDueTime,
            onPick = { picked -> dueTimeText = picked.truncatedTo(ChronoUnit.MINUTES).toString() },
            onDismiss = { activePicker = null },
            title = stringResource(R.string.agents_tasks_kernel_due_pick_time_title),
        )
        EditorPickerDialog.RemindDate -> JDatePickerDialog(
            initial = remindDraft?.toLocalDate() ?: dueDraft.date ?: today,
            onPick = { picked ->
                val keptTime = remindDraft?.toLocalTime()
                    ?: dueDraft.time
                    ?: now.truncatedTo(ChronoUnit.HOURS).plusHours(1).toLocalTime()
                remindText = picked.atTime(keptTime.truncatedTo(ChronoUnit.MINUTES)).toString()
            },
            onDismiss = { activePicker = null },
        )
        EditorPickerDialog.RemindCustomDate -> JDatePickerDialog(
            initial = remindDraft?.toLocalDate() ?: dueDraft.date ?: today,
            onPick = { picked ->
                val defaultTime = remindDraft?.toLocalTime()
                    ?: dueDraft.time
                    ?: now.truncatedTo(ChronoUnit.HOURS).plusHours(1).toLocalTime()
                remindText = picked.atTime(defaultTime.truncatedTo(ChronoUnit.MINUTES)).toString()
                activePicker = EditorPickerDialog.RemindTime
            },
            onDismiss = {
                if (activePicker == EditorPickerDialog.RemindCustomDate) activePicker = null
            },
        )
        EditorPickerDialog.RemindTime -> JTimePickerDialog(
            initial = remindDraft?.toLocalTime() ?: now.truncatedTo(ChronoUnit.HOURS).plusHours(1).toLocalTime(),
            onPick = { picked ->
                val date = remindDraft?.toLocalDate() ?: dueDraft.date ?: today
                remindText = date.atTime(picked.truncatedTo(ChronoUnit.MINUTES)).toString()
            },
            onDismiss = { activePicker = null },
            title = stringResource(R.string.agents_tasks_kernel_remind_pick_time_title),
        )
        null -> Unit
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PersonalTodoDueSection(
    due: PersonalTodoDueDraft,
    today: LocalDate,
    locale: Locale,
    enabled: Boolean,
    onSelectQuickDue: (PersonalQuickDuePreset) -> Unit,
    onPickDate: () -> Unit,
    onSelectTime: (LocalTime?) -> Unit,
    onPickTime: () -> Unit,
    onClearDue: () -> Unit,
) {
    val activePreset = PersonalTodoSchedule.matchQuickDuePreset(due, today, locale)
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_due_date_label),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.weight(1f),
            )
            if (due.hasDue) {
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_clear_due),
                    onClick = onClearDue,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    enabled = enabled,
                    modifier = Modifier.testTag("personal-editor-clear-due"),
                )
            }
        }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_due_quick_today),
                selected = activePreset == PersonalQuickDuePreset.Today,
                onClick = if (enabled) ({ onSelectQuickDue(PersonalQuickDuePreset.Today) }) else null,
                modifier = Modifier.testTag("personal-editor-due-today"),
            )
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_due_quick_tomorrow),
                selected = activePreset == PersonalQuickDuePreset.Tomorrow,
                onClick = if (enabled) ({ onSelectQuickDue(PersonalQuickDuePreset.Tomorrow) }) else null,
                modifier = Modifier.testTag("personal-editor-due-tomorrow"),
            )
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_due_quick_next_week),
                selected = activePreset == PersonalQuickDuePreset.NextWeek,
                onClick = if (enabled) ({ onSelectQuickDue(PersonalQuickDuePreset.NextWeek) }) else null,
                modifier = Modifier.testTag("personal-editor-due-next-week"),
            )
            val customDateLabel = if (due.date != null && activePreset == null) {
                PersonalTodoSchedule.formatShortDate(due.date, locale)
            } else {
                stringResource(R.string.agents_tasks_kernel_due_pick_date)
            }
            JChip(
                text = customDateLabel,
                selected = due.date != null && activePreset == null,
                icon = PersonaIcons.calendarView,
                onClick = if (enabled) onPickDate else null,
                modifier = Modifier.testTag("personal-editor-pick-due"),
            )
        }
        if (due.date != null) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_due_time_label),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
            )
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JChip(
                    text = stringResource(R.string.agents_tasks_kernel_due_clear_time),
                    selected = due.time == null,
                    onClick = if (enabled) ({ onSelectTime(null) }) else null,
                    modifier = Modifier.testTag("personal-editor-due-all-day"),
                )
                PersonalTodoSchedule.QuickDueTimes.forEach { presetTime ->
                    val label = PersonalTodoSchedule.formatTime(presetTime, locale)
                    JChip(
                        text = label,
                        selected = due.time == presetTime,
                        onClick = if (enabled) ({ onSelectTime(presetTime) }) else null,
                        modifier = Modifier.testTag("personal-editor-due-time-${presetTime.hour}"),
                    )
                }
                val customTime = due.time?.takeUnless { it in PersonalTodoSchedule.QuickDueTimes }
                JChip(
                    text = if (customTime != null) {
                        PersonalTodoSchedule.formatTime(customTime, locale)
                    } else {
                        stringResource(R.string.agents_tasks_kernel_due_pick_time)
                    },
                    selected = customTime != null,
                    icon = PersonaIcons.time,
                    onClick = if (enabled) onPickTime else null,
                    modifier = Modifier.testTag("personal-editor-pick-due-time"),
                )
            }
            val summary = if (due.time != null) {
                PersonalTodoSchedule.formatLocalDateTime(due.date.atTime(due.time), locale)
            } else {
                stringResource(
                    R.string.agents_tasks_kernel_due_summary_all_day,
                    PersonalTodoSchedule.formatShortDate(due.date, locale),
                )
            }
            Text(
                text = summary,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.testTag("personal-editor-due-summary"),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PersonalTodoReminderSection(
    due: PersonalTodoDueDraft,
    remind: LocalDateTime?,
    alreadyReminded: Boolean,
    now: LocalDateTime,
    locale: Locale,
    enabled: Boolean,
    onSelectPreset: (PersonalReminderPreset) -> Unit,
    onPickCustom: () -> Unit,
    onPickRemindDate: () -> Unit,
    onPickRemindTime: () -> Unit,
    onClearRemind: () -> Unit,
) {
    val before30 = PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before30Minutes, due, now)
    val before1h = PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.Before1Hour, due, now)
    val in1h = PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.In1Hour, due, now)
    val tomorrowMorning = PersonalTodoSchedule.resolveReminderPreset(PersonalReminderPreset.TomorrowMorning, due, now)

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_remind_label),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.weight(1f),
            )
            if (remind != null) {
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_clear_reminder),
                    onClick = onClearRemind,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    enabled = enabled,
                    modifier = Modifier.testTag("personal-editor-clear-remind"),
                )
            }
        }
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (before30 != null) {
                JChip(
                    text = stringResource(R.string.agents_tasks_kernel_remind_before_30m),
                    selected = remind == before30,
                    onClick = if (enabled) ({ onSelectPreset(PersonalReminderPreset.Before30Minutes) }) else null,
                    modifier = Modifier.testTag("personal-editor-remind-30m-before"),
                )
            }
            if (before1h != null) {
                JChip(
                    text = stringResource(R.string.agents_tasks_kernel_remind_before_1h),
                    selected = remind == before1h,
                    onClick = if (enabled) ({ onSelectPreset(PersonalReminderPreset.Before1Hour) }) else null,
                    modifier = Modifier.testTag("personal-editor-remind-1h-before"),
                )
            }
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_remind_in_1h),
                selected = remind != null && remind == in1h,
                onClick = if (enabled) ({ onSelectPreset(PersonalReminderPreset.In1Hour) }) else null,
                modifier = Modifier.testTag("personal-editor-remind-in-1h"),
            )
            JChip(
                text = stringResource(R.string.agents_tasks_kernel_remind_tomorrow_morning),
                selected = remind != null && remind == tomorrowMorning,
                onClick = if (enabled) ({ onSelectPreset(PersonalReminderPreset.TomorrowMorning) }) else null,
                modifier = Modifier.testTag("personal-editor-remind-tomorrow"),
            )
            if (remind == null) {
                JChip(
                    text = stringResource(R.string.agents_tasks_kernel_remind_custom),
                    selected = false,
                    icon = PersonaIcons.reminder,
                    onClick = if (enabled) onPickCustom else null,
                    modifier = Modifier.testTag("personal-editor-remind-custom"),
                )
            }
        }
        if (remind != null) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JChip(
                    text = PersonalTodoSchedule.formatShortDate(remind.toLocalDate(), locale),
                    selected = true,
                    icon = PersonaIcons.calendarView,
                    onClick = if (enabled) onPickRemindDate else null,
                    modifier = Modifier.testTag("personal-editor-remind-date"),
                )
                JChip(
                    text = PersonalTodoSchedule.formatTime(remind.toLocalTime(), locale),
                    selected = true,
                    icon = PersonaIcons.time,
                    onClick = if (enabled) onPickRemindTime else null,
                    modifier = Modifier.testTag("personal-editor-remind-time"),
                )
            }
            if (alreadyReminded) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_reminded_tag),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
        }
    }
}

/**
 * Bottom sheet for moving a Personal To-do to Someday with a one-tap dateless default
 * or an optional future return date (`until`).
 */
@Composable
internal fun PersonalTodoSomedaySheet(
    item: PersonalTodoItem,
    controller: PersonalTodosController,
    onDismiss: () -> Unit,
    onSaved: (PersonalTodoItem) -> Unit,
    zone: ZoneId = ZoneId.systemDefault(),
    today: LocalDate = LocalDate.now(zone),
) {
    var submitting by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    var datePickerOpen by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)
    val locale = LocalConfiguration.current.locales[0] ?: Locale.getDefault()
    val earliest = PersonalTodoSchedule.earliestSomedayDate(today)
    val nextWeek = TasksKernelFormat.startOfWeek(today, locale).plusDays(7)
    val nextMonth = today.plusMonths(1)

    fun submit(untilDate: LocalDate?) {
        if (submitting) return
        submitting = true
        errorText = null
        val wireUntil = untilDate?.let { PersonalTodoSchedule.somedayUntilWire(it, zone) }
        scope.launch {
            val result = controller.setSomeday(item.id, someday = true, until = wireUntil)
            submitting = false
            result.onSuccess(onSaved).onFailure { error ->
                errorText = error.message?.takeIf(String::isNotBlank) ?: fallbackError
            }
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_someday_sheet_title),
        dismissible = !submitting,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().imePadding().testTag("personal-someday-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            errorText?.let { JNotice(text = it, status = Status.NeedsYou, icon = PersonaIcons.error) }
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.agents_tasks_kernel_someday_no_date),
                    subtitle = stringResource(R.string.agents_tasks_kernel_someday_no_date_hint),
                    leadingIcon = PersonaIcons.someday,
                    onClick = { submit(null) },
                    enabled = !submitting,
                    modifier = Modifier.testTag("personal-someday-no-date"),
                )
            }
            JDivider()
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_someday_until_heading),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )
                val quickChoices = listOf(
                    Triple(
                        stringResource(R.string.agents_tasks_kernel_due_quick_tomorrow),
                        earliest,
                        "personal-someday-tomorrow",
                    ),
                    Triple(
                        stringResource(R.string.agents_tasks_kernel_due_quick_next_week),
                        nextWeek,
                        "personal-someday-next-week",
                    ),
                    Triple(
                        stringResource(R.string.agents_tasks_kernel_someday_next_month),
                        nextMonth,
                        "personal-someday-next-month",
                    ),
                )
                val totalRows = quickChoices.size + 1
                Column(Modifier.fillMaxWidth()) {
                    quickChoices.forEachIndexed { idx, (label, date, tag) ->
                        JGroupItem(GroupPosition.of(idx, totalRows)) {
                            JRow(
                                title = label,
                                value = PersonalTodoSchedule.formatShortDate(date, locale),
                                leadingIcon = PersonaIcons.calendarView,
                                onClick = { submit(date) },
                                enabled = !submitting,
                                modifier = Modifier.testTag(tag),
                            )
                        }
                    }
                    JGroupItem(GroupPosition.of(totalRows - 1, totalRows)) {
                        JRow(
                            title = stringResource(R.string.agents_tasks_kernel_someday_pick_date),
                            leadingIcon = PersonaIcons.calendarView,
                            chevron = true,
                            onClick = { datePickerOpen = true },
                            enabled = !submitting,
                            modifier = Modifier.testTag("personal-someday-pick-date"),
                        )
                    }
                }
            }
            Spacer(Modifier.height(Tokens.Space.xs))
        }
    }

    if (datePickerOpen) {
        JDatePickerDialog(
            initial = earliest,
            earliest = earliest,
            latest = PersonalTodoSchedule.LatestSomedayDate,
            onPick = { picked -> submit(picked) },
            onDismiss = { datePickerOpen = false },
        )
    }
}

@Composable
private fun PersonalChecklistEditor(
    steps: List<PersonalTodoStep>,
    draft: String,
    onDraftChange: (String) -> Unit,
    onAddStep: () -> Unit,
    onRemoveStep: (Int) -> Unit,
    enabled: Boolean,
) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(
            text = stringResource(R.string.agents_tasks_kernel_checklist_title),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        steps.forEachIndexed { index, step ->
            JGroupItem(GroupPosition.of(index, steps.size)) {
                JRow(
                    title = step.title,
                    trailing = {
                        JIconButton(
                            icon = PersonaIcons.close,
                            contentDescription = stringResource(R.string.agents_tasks_kernel_remove_step),
                            onClick = { onRemoveStep(index) },
                            enabled = enabled,
                        )
                    },
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JTextField(
                value = draft,
                onValueChange = onDraftChange,
                placeholder = stringResource(R.string.agents_tasks_kernel_add_step_placeholder),
                singleLine = true,
                enabled = enabled,
                modifier = Modifier.weight(1f).testTag("personal-editor-step-input"),
            )
            JButton(
                text = stringResource(R.string.agents_tasks_kernel_add_step_action),
                onClick = onAddStep,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = enabled && draft.isNotBlank(),
                modifier = Modifier.testTag("personal-editor-step-add"),
            )
        }
    }
}

/** Bottom sheet for handing a personal to-do to the Assistant main chat, a conversation, or an active agent. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PersonalTodoHandoffSheet(
    item: PersonalTodoItem,
    controller: PersonalTodosController,
    onDismiss: () -> Unit,
    onCompleted: (PersonalTodoHandoffReceipt) -> Unit,
) {
    var offers by remember { mutableStateOf<PersonalTodoHandoffOffers?>(null) }
    var loading by remember { mutableStateOf(true) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var message by rememberSaveable(item.id.raw) { mutableStateOf("") }
    var clientId by rememberSaveable(item.id.raw) { mutableStateOf(UUID.randomUUID().toString()) }
    var submitting by remember { mutableStateOf(false) }
    var submitError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    LaunchedEffect(item.id, controller) {
        loading = true
        loadError = null
        controller.loadHandoffOffers(item.id).onSuccess { loaded ->
            offers = loaded
            if (message.isBlank() && loaded.presets.isNotEmpty()) {
                message = loaded.presets.first().ask
            }
            loading = false
        }.onFailure { error ->
            loadError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
            loading = false
        }
    }

    fun submit(input: PersonalTodoHandoffInput) {
        if (submitting) return
        submitting = true
        submitError = null
        scope.launch {
            val result = controller.handoff(item.id, input)
            submitting = false
            result.onSuccess(onCompleted).onFailure { error ->
                submitError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
            }
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_handoff_title),
        dismissible = !submitting,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().imePadding(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            submitError?.let { JNotice(text = it, status = Status.NeedsYou, icon = PersonaIcons.error) }
            when {
                loading -> JLoading(text = stringResource(R.string.agents_tasks_kernel_handoff_loading))
                loadError != null -> JNotice(text = loadError.orEmpty(), status = Status.NeedsYou, icon = PersonaIcons.error)
                offers != null -> {
                    val current = offers!!
                    if (current.main != null) {
                        Text(
                            text = stringResource(R.string.agents_tasks_kernel_handoff_main_title),
                            style = PersonaTheme.type.headline,
                            color = PersonaTheme.palette.ink,
                        )
                        if (current.presets.isNotEmpty()) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            ) {
                                current.presets.forEach { preset ->
                                    JChip(
                                        text = preset.title,
                                        selected = message == preset.ask,
                                        onClick = { message = preset.ask },
                                    )
                                }
                            }
                        }
                        JTextField(
                            value = message,
                            onValueChange = { message = it },
                            label = stringResource(R.string.agents_tasks_kernel_handoff_prompt_label),
                            placeholder = stringResource(R.string.agents_tasks_kernel_handoff_prompt_placeholder),
                            minLines = 2,
                            maxLines = 5,
                            enabled = !submitting,
                            readingContent = true,
                            modifier = Modifier.fillMaxWidth().testTag("personal-handoff-message"),
                        )
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_handoff_send_main),
                            onClick = { submit(PersonalTodoHandoffInput.SendToMain(message.trim(), clientId)) },
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.handToAI,
                            enabled = message.isNotBlank() && !submitting,
                            loading = submitting,
                            modifier = Modifier.fillMaxWidth().testTag("personal-handoff-send"),
                        )
                    }
                    if (current.conversations.isNotEmpty()) {
                        JSectionHeader(stringResource(R.string.agents_tasks_kernel_handoff_conversations))
                        current.conversations.forEachIndexed { idx, target ->
                            JGroupItem(GroupPosition.of(idx, current.conversations.size)) {
                                JRow(
                                    title = target.title,
                                    subtitle = TasksKernelFormat.formatTimestamp(target.activeAt).takeIf(String::isNotEmpty),
                                    leadingIcon = PersonaIcons.conversation,
                                    onClick = {
                                        submit(
                                            PersonalTodoHandoffInput.Record(
                                                session = target.session,
                                                kind = PersonalTodoHandoffInput.Record.Kind.Conversation,
                                                title = target.title,
                                                clientId = clientId,
                                            ),
                                        )
                                    },
                                    enabled = !submitting,
                                )
                            }
                        }
                    }
                    if (current.targets.isNotEmpty()) {
                        JSectionHeader(stringResource(R.string.agents_tasks_kernel_handoff_agents))
                        current.targets.forEachIndexed { idx, target ->
                            JGroupItem(GroupPosition.of(idx, current.targets.size)) {
                                JRow(
                                    title = target.title,
                                    subtitle = target.machine?.takeIf(String::isNotBlank),
                                    leadingIcon = PersonaIcons.agents,
                                    onClick = {
                                        submit(
                                            PersonalTodoHandoffInput.Record(
                                                session = target.session,
                                                kind = PersonalTodoHandoffInput.Record.Kind.Agent,
                                                title = target.title,
                                                clientId = clientId,
                                            ),
                                        )
                                    },
                                    enabled = !submitting,
                                )
                            }
                        }
                    }
                    if (current.main == null && current.conversations.isEmpty() && current.targets.isEmpty()) {
                        JNotice(
                            text = stringResource(R.string.agents_tasks_kernel_handoff_empty),
                            status = Status.Idle,
                            icon = PersonaIcons.info,
                        )
                    }
                }
            }
            Spacer(Modifier.height(Tokens.Space.xs))
        }
    }
}
