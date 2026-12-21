package persona.feature.assistant.proactive

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ScheduleTagProblem
import persona.core.contracts.api.ScheduleTags
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.parseTime
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import persona.feature.assistant.R
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId

/** Survives rotation and process death; null until the person changes something. */
private val DraftSaver = Saver<TaskDraft?, Any>(
    save = { draft ->
        draft?.let {
            arrayListOf<Any>(it.title, it.prompt, it.repeat.name, it.at?.toEpochMilli() ?: -1L, it.time, it.weekdays.joinToString(","),
                it.everyMinutes, it.enabled, it.continues, it.permissionMode, it.push, it.inbox, it.cron,
                it.executionMachineId, it.launcher, it.model, it.effort, it.cwd, it.freshEachRun, it.stateNote,
                ArrayList(it.tags))
        }
    },
    restore = { saved ->
        (saved as? List<*>)?.let { values ->
            TaskDraft(
                values[0] as String, values[1] as String, TaskRepeat.valueOf(values[2] as String),
                (values[3] as Long).takeIf { it >= 0 }?.let(Instant::ofEpochMilli), values[4] as String,
                (values[5] as String).split(",").mapNotNull { it.toIntOrNull() }, values[6] as Int, values[7] as Boolean,
                values[8] as Boolean, values[9] as String, values.getOrNull(10) as? String ?: "",
                values.getOrNull(11) as? String ?: "", values.getOrNull(12) as? String ?: "",
                values.getOrNull(13) as? String ?: "", values.getOrNull(14) as? String ?: "",
                values.getOrNull(15) as? String ?: "", values.getOrNull(16) as? String ?: "",
                values.getOrNull(17) as? String ?: "",
                values.getOrNull(18) as? Boolean ?: false,
                values.getOrNull(19) as? String ?: "",
                (values.getOrNull(20) as? List<*>)?.filterIsInstance<String>().orEmpty(),
            )
        }
    },
)

private const val HistoryShown = 5
private const val LargeTextScale = 1.3f

/**
 * One scheduled task (iOS AssistantTaskEditor): name, on / off, when ("Once" / "Daily" / "Every"), what to do, "Run with" (model and
 * permission mode, "Allow all" asks first), "Chat" ("Continue the original chat", the task's own conversation, "New chat next time"), and for an
 * existing one "Run now", its last result, its history and "Delete". Nothing reaches the hub until "Save" / "Add"; leaving with
 * changes asks first.
 */
@Composable
internal fun TaskEditorPage(
    id: String?,
    template: TaskDraft?,
    state: ProactiveState,
    store: ProactiveStore,
    now: Instant,
    zone: ZoneId,
    onClose: () -> Unit,
    onOpenConversation: (SessionKey) -> Unit,
    onAllRuns: (String) -> Unit,
    /** Starts a run on the screen's scope: it carries on, and opens the conversation, even if this page is left. */
    onRunNow: (String) -> Unit,
    onModelConfiguration: ((String) -> Unit)? = null,
    machines: List<Machine> = emptyList(),
) {
    val isNew = id == null
    val features = LocalHubFeatures.current
    val found = id?.let(state::task)
    var known by remember { mutableStateOf<ScheduledTask?>(null) }
    LaunchedEffect(found) { if (found != null) known = found }
    var closing by remember { mutableStateOf(false) }
    // After "Delete" the page slides away showing what it showed, not "already gone".
    val task = found ?: known.takeIf { closing }
    val baseline = task?.draft() ?: template ?: BlankTask
    var edited by rememberSaveable(stateSaver = DraftSaver) { mutableStateOf<TaskDraft?>(null) }
    // The task as it was when the person started changing it: only their changes are written, so what Persona
    // changed meanwhile (it can edit tasks from a conversation) stays.
    var editedFrom by rememberSaveable(stateSaver = DraftSaver) { mutableStateOf<TaskDraft?>(null) }
    var editedStateRevision by rememberSaveable { mutableStateOf<Long?>(null) }
    var continuityExpanded by rememberSaveable { mutableStateOf(false) }
    var pushTouched by rememberSaveable { mutableStateOf(false) }
    // Keep tag draft state independent of background task-list refreshes so typing is never wiped mid-edit.
    var tagInput by rememberSaveable { mutableStateOf("") }
    var tagProblem by remember { mutableStateOf<ScheduleTagProblem?>(null) }
    val draft = edited ?: baseline
    val trimmedTagInput = ScheduleTags.trim(tagInput)
    val effectiveTagProblem = tagProblem ?: if (trimmedTagInput.isNotEmpty()) {
        ScheduleTags.addProblem(draft.tags, trimmedTagInput)
    } else {
        draft.tagsProblem
    }
    val effectiveDraft = if (trimmedTagInput.isNotEmpty() && effectiveTagProblem == null) {
        draft.copy(tags = ScheduleTags.normalize(draft.tags + trimmedTagInput))
    } else {
        draft
    }
    val dirty = edited?.let { !effectiveDraft.sameAs(editedFrom ?: baseline) }
        ?: (trimmedTagInput.isNotEmpty() && !effectiveDraft.sameAs(baseline))
    var saving by remember { mutableStateOf(false) }
    var askDiscard by remember { mutableStateOf(false) }
    var askDelete by remember { mutableStateOf(false) }
    var askBypass by remember { mutableStateOf(false) }
    var choosingMode by remember { mutableStateOf(false) }
    var cronHubError by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(draft.repeat) {
        if (draft.repeat != TaskRepeat.Cron) cronHubError = null
    }
    val scope = rememberCoroutineScope()
    val running = id != null && state.running(id)
    val skipping = id != null && state.skipping(id)
    val busy = saving || running || skipping
    val hasExecution = ScheduledTask.EXECUTION_FEATURE in features || task?.hasTaskExecution == true || draft.hasExecutionOverrides
    val incompatibleOrigin = taskExecutionNeedsOwnChat(draft, editedFrom ?: baseline)
    // A one-off has to be in the future (the hub refuses one that is already due); one left from before stays savable.
    val inTime = draft.repeat != TaskRepeat.Once || draft.at?.isAfter(now) == true || (task != null && draft.at == baseline.at)
    val canSave = effectiveDraft.valid && effectiveTagProblem == null && inTime &&
        (draft.repeat != TaskRepeat.Cron || cronHubError == null) && !incompatibleOrigin
    fun edit(next: TaskDraft) {
        if (edited == null) {
            editedFrom = baseline
            editedStateRevision = task?.stateNote?.revision ?: 0L
        }
        edited = next
    }
    fun forget() {
        edited = null
        editedFrom = null
        editedStateRevision = null
        pushTouched = false
        tagInput = ""
        tagProblem = null
    }
    fun close() { closing = true; onClose() }
    fun back() { if (!saving) { if (dirty) askDiscard = true else close() } }
    BackHandler(enabled = dirty || saving) { back() }

    fun save() {
        if (busy || !canSave) return
        val toSave = effectiveDraft
        saving = true
        scope.launch {
            try {
                val change = if (id == null) TaskChange.Add(toSave) else TaskChange.Edit(
                    id = id,
                    from = editedFrom ?: baseline,
                    to = toSave,
                    stateRevision = editedStateRevision ?: (task?.stateNote?.revision ?: 0L),
                )
                if (store.save(change).isSuccess) { forget(); close() }
            } finally {
                saving = false
            }
        }
    }
    fun runNow() {
        if (busy || !canSave) return
        val toSave = effectiveDraft
        // A new task is added first, then run, and the page gives way to its conversation (iOS runNow).
        if (isNew) {
            saving = true
            scope.launch {
                try {
                    store.save(TaskChange.Add(toSave)).getOrNull()?.let { added -> forget(); close(); onRunNow(added.id) }
                } finally {
                    saving = false
                }
            }
            return
        }
        val target = task ?: return
        if (!dirty) return onRunNow(target.id)
        // Changes go first, so the run uses what is on screen.
        saving = true
        scope.launch {
            try {
                if (store.save(
                        TaskChange.Edit(
                            id = target.id,
                            from = editedFrom ?: baseline,
                            to = toSave,
                            stateRevision = editedStateRevision ?: (target.stateNote?.revision ?: 0L),
                        ),
                    ).isSuccess
                ) { forget(); onRunNow(target.id) }
            } finally {
                saving = false
            }
        }
    }

    val say = rememberProactiveText()
    val executionController = rememberTaskExecutionController(
        enabled = hasExecution,
        draft = draft,
        task = task,
        assistantMachine = state.assistantMachine,
        store = store,
        say = say,
    )
    val title = when {
        isNew -> stringResource(R.string.assistant_proactive_new_routine)
        else -> task?.displayTitle(say) ?: stringResource(R.string.assistant_proactive_routine)
    }
    val showBar = task != null || isNew
    JListPage(
        title = title, modifier = Modifier.imePadding(), onBack = ::back,
        bottomBar = if (showBar && (isNew || dirty || effectiveTagProblem != null)) ({
            JBottomBar {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    if (!canSave) Text(
                        when {
                            incompatibleOrigin -> stringResource(R.string.assistant_proactive_execution_own_chat)
                            effectiveTagProblem == ScheduleTagProblem.TooLong -> stringResource(
                                R.string.assistant_proactive_tags_too_long,
                                ScheduleTags.MAX_LENGTH,
                            )
                            effectiveTagProblem == ScheduleTagProblem.TooMany -> stringResource(
                                R.string.assistant_proactive_tags_too_many,
                                ScheduleTags.MAX_COUNT,
                            )
                            !draft.stateNoteValid -> stringResource(
                                R.string.assistant_proactive_state_note_too_long,
                                draft.stateNoteBytes,
                                ScheduledTask.STATE_NOTE_MAX_BYTES,
                            )
                            !inTime -> stringResource(R.string.assistant_proactive_pick_time)
                            !draft.timed && draft.repeat == TaskRepeat.Daily -> stringResource(R.string.assistant_proactive_time_format)
                            !draft.timed && draft.repeat == TaskRepeat.Cron -> stringResource(cronValidationMessage(validateCronExpression(draft.cron)))
                            draft.repeat == TaskRepeat.Cron && cronHubError != null -> cronHubError.orEmpty()
                            !draft.timed -> stringResource(R.string.assistant_proactive_pick_time)
                            draft.repeat == TaskRepeat.Once -> stringResource(R.string.assistant_proactive_fill_in_prompt)
                            else -> stringResource(R.string.assistant_proactive_fill_in)
                        },
                        style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2,
                    )
                    JButton(if (isNew) stringResource(R.string.assistant_proactive_add) else stringResource(R.string.assistant_proactive_save), ::save, Modifier.fillMaxWidth(), enabled = canSave && !running,
                        loading = saving, loadingText = stringResource(R.string.assistant_proactive_saving))
                }
            }
        }) else null,
    ) {
        if (!isNew && task == null) {
            when {
                state.tasks.value == null && state.tasks.error != null -> item("error") {
                    JNotice(state.tasks.error, title = stringResource(R.string.assistant_proactive_routine_read_failed), status = Status.NeedsYou, icon = PhIcons.WarningCircle,
                        actionLabel = stringResource(R.string.assistant_proactive_retry), onAction = { scope.launch { store.loadTasks() } })
                }
                state.tasks.value == null -> item("loading") { JLoading() }
                else -> item("gone") {
                    JEmptyState(stringResource(R.string.assistant_proactive_error_no_routine), stringResource(R.string.assistant_proactive_gone_body), icon = PhIcons.Clock,
                        action = { JButton(stringResource(R.string.assistant_proactive_back), ::close, kind = JButtonKind.Secondary) })
                }
            }
            return@JListPage
        }
        if (task?.byAssistant == true) item("by-assistant") {
            JNotice(stringResource(R.string.assistant_proactive_by_assistant_notice), icon = PhIcons.Sparkle)
        }
        item("name") {
            JTextField(draft.title, { edit(draft.copy(title = it)) }, Modifier.padding(top = Tokens.Space.s), label = stringResource(R.string.assistant_proactive_name),
                placeholder = stringResource(if (draft.repeat == TaskRepeat.Once) R.string.assistant_proactive_name_optional else R.string.assistant_proactive_name_placeholder),
                singleLine = true, enabled = !busy)
        }
        item("enabled") {
            Spacer(Modifier.height(Tokens.Space.m))
            JGroupItem(GroupPosition.Single) {
                JSwitchRow(stringResource(R.string.assistant_proactive_enabled), draft.enabled, { edit(draft.copy(enabled = it)) },
                    subtitle = if (draft.enabled) stringResource(R.string.assistant_proactive_enabled_on) else stringResource(R.string.assistant_proactive_enabled_off), enabled = !busy)
            }
        }
        item("when-header") { JSectionHeader(stringResource(R.string.assistant_proactive_when)) }
        item("when") {
            val hasCron = ScheduledTask.CRON_FEATURE in features || task?.repeat == TaskRepeat.Cron || draft.repeat == TaskRepeat.Cron
            val repeats = if (hasCron) TaskRepeat.entries else listOf(TaskRepeat.Once, TaskRepeat.Daily, TaskRepeat.Interval)
            JCard {
                JSegmented(
                    repeats.map { repeat -> JSegment(stringResource(repeatLabel(repeat))) },
                    repeats.indexOf(draft.repeat).coerceAtLeast(0),
                    { if (!busy) edit(draft.repeating(repeats[it], now, zone, followPushDefault = isNew && !pushTouched)) },
                    Modifier.fillMaxWidth(),
                    compact = repeats.size > 3,
                )
                Spacer(Modifier.height(Tokens.Space.l))
                when (draft.repeat) {
                    TaskRepeat.Once -> OncePicker(draft.at, now, zone, { edit(draft.copy(at = it)) })
                    TaskRepeat.Daily -> {
                        TimeWheel(draft.time, { edit(draft.copy(time = it)) })
                        Spacer(Modifier.height(Tokens.Space.l))
                        WeekdayPicker(draft.weekdays, { edit(draft.copy(weekdays = it)) })
                    }
                    TaskRepeat.Interval -> IntervalPicker(draft.everyMinutes, { edit(draft.copy(everyMinutes = it)) })
                    TaskRepeat.Cron -> CronScheduleSection(
                        cron = draft.cron,
                        enabled = !busy,
                        say = say,
                        onCronChange = { edit(draft.copy(cron = it)) },
                        zone = zone,
                        hubTimezone = state.hubTimezone,
                        previewCron = store::previewCron,
                        onHubValidationError = { cronHubError = it },
                    )
                }
            }
            val skipped = parseTime(task?.skipNextAt)?.takeIf { !dirty && draft.enabled && task?.enabled == true }
            val next = parseTime(task?.nextRun)?.takeIf { !dirty && draft.enabled && task?.enabled == true }
            SectionNote(skipped?.let { stringResource(R.string.assistant_proactive_skip_next_pending, say.moment(it, now, zone)) }
                ?: next?.let { stringResource(R.string.assistant_proactive_next_run, say.moment(it, now, zone), say.until(it, now, zone)) }
                ?: when (draft.repeat) {
                    TaskRepeat.Once -> stringResource(R.string.assistant_proactive_once_note)
                    TaskRepeat.Daily -> stringResource(R.string.assistant_proactive_rule_note, say.sentence(draft.time, draft.weekdays))
                    TaskRepeat.Interval -> stringResource(R.string.assistant_proactive_interval_note, say.every(draft.everyMinutes))
                    TaskRepeat.Cron -> state.hubTimezone?.let { tz ->
                        stringResource(R.string.assistant_proactive_cron_note_named, tz)
                    } ?: stringResource(R.string.assistant_proactive_cron_note)
                })
        }
        if (hasExecution) {
            taskExecutionSection(
                draft = draft,
                task = task,
                machines = machines,
                busy = busy,
                incompatibleOrigin = incompatibleOrigin,
                say = say,
                controller = executionController,
                onCwdChange = { edit(draft.copy(cwd = it)) },
                onRestoreDefaults = { edit(draft.clearExecution()) },
            )
        }
        item("prompt-header") { JSectionHeader(stringResource(R.string.assistant_proactive_what)) }
        item("prompt") {
            JTextField(draft.prompt, { edit(draft.copy(prompt = it)) }, Modifier.fillMaxWidth(),
                placeholder = stringResource(R.string.assistant_proactive_prompt_placeholder), minLines = 6, maxLines = Int.MAX_VALUE, enabled = !busy,
                supportingText = stringResource(R.string.assistant_proactive_prompt_note))
        }
        runsWithSection(draft, isNew, task, busy, onModelConfiguration.takeUnless { hasExecution }, onChooseMode = { choosingMode = true })
        if (task != null) {
            val grants = parseStartGrantKinds(task.startGrant?.kinds.orEmpty())
            if (grants.isNotEmpty()) {
                startGrantSection(
                    taskId = task.id,
                    grants = grants,
                    machines = machines,
                    busy = busy,
                    state = state,
                    onRevoke = { rawKind -> scope.launch { val _ = store.revokeStartGrant(task.id, rawKind) } },
                )
            }
        }
        // A hub without "Push when done" would not keep it; one already set on the task still shows, to be turned back.
        if (ScheduledTask.PUSH_FEATURE in features || task?.pushesOnlyAsked == true) {
            pushSection(draft, busy, onPush = { pushTouched = true; edit(draft.pushing(it)) })
        }
        // The Inbox choice is independent of push; a task with an existing value can still turn it off on an older hub.
        if (ScheduledTask.INBOX_FEATURE in features || task?.inbox?.isNotEmpty() == true) {
            inboxSection(draft, busy, onInbox = { edit(draft.copy(inbox = it)) })
        }
        taskTagsSection(
            tags = draft.tags,
            tagInput = tagInput,
            problem = effectiveTagProblem,
            suggestions = state.availableTags,
            busy = busy,
            onTagInputChange = { tagInput = it; tagProblem = null },
            onAddInput = {
                val candidate = ScheduleTags.trim(tagInput)
                if (candidate.isNotEmpty()) {
                    val problem = ScheduleTags.addProblem(draft.tags, candidate)
                    if (problem != null) tagProblem = problem else {
                        edit(draft.copy(tags = ScheduleTags.normalize(draft.tags + candidate)))
                        tagInput = ""
                        tagProblem = null
                    }
                }
            },
            onAddSuggestion = { suggestion ->
                val problem = ScheduleTags.addProblem(draft.tags, suggestion)
                if (problem != null) tagProblem = problem else {
                    edit(draft.copy(tags = ScheduleTags.normalize(draft.tags + suggestion)))
                    tagProblem = null
                }
            },
            onRemoveTag = { tag -> edit(draft.copy(tags = draft.tags.filterNot { it == tag })); tagProblem = null },
            onClearAll = { edit(draft.copy(tags = emptyList())); tagProblem = null },
        )
        conversationSection(
            draft = draft,
            task = task,
            busy = busy,
            state = state,
            store = store,
            continuityExpanded = continuityExpanded,
            onToggleContinuity = { continuityExpanded = !continuityExpanded },
            onFreshEachRunChange = { edit(draft.copy(freshEachRun = it)) },
            onStateNoteChange = { edit(draft.copy(stateNote = it)) },
            onOpenConversation = onOpenConversation,
            onContinues = { edit(draft.copy(continues = it)) },
        )
        if (task == null && !isNew) return@JListPage
        val runs = task?.let { state.runsOf(it.id) }.orEmpty()
        runSection(
            isNew = isNew,
            task = task,
            dirty = dirty,
            busy = busy,
            canSave = canSave,
            running = running,
            skipping = skipping,
            state = state,
            store = store,
            say = say,
            now = now,
            zone = zone,
            onRunNow = ::runNow,
            onOpenConversation = onOpenConversation,
        )
        if (task == null) return@JListPage
        if (runs.isNotEmpty()) {
            item("history-header") { JSectionHeader(stringResource(R.string.assistant_proactive_history), count = runs.size) }
            val shown = runs.take(HistoryShown)
            val more = runs.size > HistoryShown
            itemsIndexed(shown, key = { index, run -> "history-$index-${run.id}" }) { index, run ->
                RunRow(run, parseTime(run.at)?.let { say.moment(it, now, zone) } ?: run.displayTitle(say), "",
                    GroupPosition(first = index == 0, last = index == shown.lastIndex && !more), run.chatTarget(state.assistantMachine), say, onOpenConversation)
            }
            if (more) item("history-more") { MoreRow(pluralStringResource(R.plurals.assistant_proactive_all_times, runs.size, runs.size), GroupPosition(first = false, last = true)) { onAllRuns(task.id) } }
        }
        item("delete") {
            Spacer(Modifier.height(Tokens.Space.xl))
            JGroupItem(GroupPosition.Single) {
                JRow(stringResource(R.string.assistant_proactive_delete_routine), leadingIcon = PhIcons.Trash, destructive = true, onClick = { askDelete = true }, enabled = !busy, chevron = false)
            }
        }
    }
    if (hasExecution) {
        TaskExecutionSheets(
            draft = draft,
            machines = machines,
            say = say,
            controller = executionController,
            onChange = ::edit,
        )
    }
    TaskEditorDialogs(
        draft = draft,
        task = task,
        say = say,
        saving = saving,
        choosingMode = choosingMode,
        askBypass = askBypass,
        askDiscard = askDiscard,
        askDelete = askDelete,
        onDismissChooseMode = { choosingMode = false },
        onSelectMode = { mode ->
            if (mode == BypassMode && draft.permissionMode != mode) askBypass = true else edit(draft.copy(permissionMode = mode))
        },
        onDismissBypass = { askBypass = false },
        onConfirmBypass = { askBypass = false; edit(draft.copy(permissionMode = BypassMode)) },
        onDismissDiscard = { askDiscard = false },
        onConfirmDiscard = { askDiscard = false; forget(); close() },
        onDismissDelete = { if (!saving) askDelete = false },
        onConfirmDelete = {
            val target = task ?: return@TaskEditorDialogs
            saving = true
            scope.launch {
                try {
                    if (store.save(TaskChange.Delete(target.id)).isSuccess) close()
                } finally {
                    saving = false
                    askDelete = false
                }
            }
        },
    )
}

@Composable
private fun TaskEditorDialogs(
    draft: TaskDraft,
    task: ScheduledTask?,
    say: ProactiveText,
    saving: Boolean,
    choosingMode: Boolean,
    askBypass: Boolean,
    askDiscard: Boolean,
    askDelete: Boolean,
    onDismissChooseMode: () -> Unit,
    onSelectMode: (String) -> Unit,
    onDismissBypass: () -> Unit,
    onConfirmBypass: () -> Unit,
    onDismissDiscard: () -> Unit,
    onConfirmDiscard: () -> Unit,
    onDismissDelete: () -> Unit,
    onConfirmDelete: () -> Unit,
) {
    if (choosingMode) JActionSheet(
        title = stringResource(R.string.assistant_proactive_permission_mode), onDismiss = onDismissChooseMode,
        actions = TaskPermissionModes.map { mode ->
            JAction(stringResource(permissionModeTitle(mode)), if (mode == BypassMode) PhIcons.ShieldWarning else null,
                destructive = mode == BypassMode, checked = draft.permissionMode == mode) { onSelectMode(mode) }
        },
    )
    if (askBypass) JDialog(
        onDismiss = onDismissBypass, title = stringResource(R.string.assistant_proactive_bypass_title), text = stringResource(R.string.assistant_proactive_bypass_body),
        destructive = true, confirm = stringResource(R.string.assistant_proactive_mode_bypass) to onConfirmBypass,
        dismiss = stringResource(R.string.assistant_proactive_cancel) to onDismissBypass,
    )
    if (askDiscard) JDialog(
        onDismiss = onDismissDiscard, title = stringResource(R.string.assistant_proactive_discard_title), text = stringResource(R.string.assistant_proactive_discard_body),
        destructive = true, confirm = stringResource(R.string.assistant_proactive_discard) to onConfirmDiscard,
        dismiss = stringResource(R.string.assistant_proactive_keep_editing) to onDismissDiscard,
    )
    if (askDelete && task != null) JDialog(
        onDismiss = onDismissDelete, title = stringResource(R.string.assistant_proactive_delete_title, task.displayTitle(say)),
        text = stringResource(R.string.assistant_proactive_delete_body), destructive = true, confirmEnabled = !saving,
        confirm = stringResource(R.string.assistant_proactive_delete) to onConfirmDelete,
        dismiss = stringResource(R.string.assistant_proactive_cancel) to onDismissDelete,
    )
}

/** "Run with": the task's model (Settings › Models, when the app can open it) and its permission mode. */
private fun androidx.compose.foundation.lazy.LazyListScope.runsWithSection(
    draft: TaskDraft, isNew: Boolean, task: ScheduledTask?, busy: Boolean, onModelConfiguration: ((String) -> Unit)?, onChooseMode: () -> Unit,
) {
    val purpose = task?.id?.let { "task.$it" } ?: "schedule"
    val rows = 1 + if (onModelConfiguration != null) 1 else 0
    item("runs-with-header") { JSectionHeader(stringResource(R.string.assistant_proactive_runs_with)) }
    if (onModelConfiguration != null) item("model") {
        JGroupItem(GroupPosition.of(0, rows)) {
            JRow(stringResource(if (isNew) R.string.assistant_proactive_default_model else R.string.assistant_proactive_task_model),
                leadingIcon = PhIcons.Cpu, onClick = { onModelConfiguration(purpose) }, enabled = !busy)
        }
    }
    item("mode") {
        val bypass = draft.permissionMode == BypassMode
        JGroupItem(GroupPosition.of(rows - 1, rows)) {
            JRow(stringResource(R.string.assistant_proactive_permission_mode), subtitle = stringResource(permissionModeDetail(draft.permissionMode)),
                leadingIcon = if (bypass) PhIcons.ShieldWarning else PhIcons.ShieldCheck, value = stringResource(permissionModeTitle(draft.permissionMode)),
                destructive = bypass, onClick = onChooseMode, enabled = !busy)
        }
        SectionNote(when {
            draft.permissionMode == BypassMode -> stringResource(R.string.assistant_proactive_bypass_note)
            draft.continues && !draft.startsFreshEachRun -> stringResource(R.string.assistant_proactive_runs_with_note) + stringResource(R.string.assistant_proactive_runs_with_note_continues)
            else -> stringResource(R.string.assistant_proactive_runs_with_note)
        })
    }
}

/**
 * "Push when done" (docs/assistant/assistant.md "Push after running", iOS pushSection): every run, or only what a run sends with notify_user. Only its
 * alerts runs the task in its own conversation, so "Continue the original chat" goes.
 */
private fun androidx.compose.foundation.lazy.LazyListScope.pushSection(draft: TaskDraft, busy: Boolean, onPush: (String) -> Unit) {
    val choices = listOf("", ScheduledTask.PUSH_ASKED)
    item("push-header") { JSectionHeader(stringResource(R.string.assistant_proactive_push)) }
    item("push") {
        JCard {
            JSegmented(
                listOf(JSegment(stringResource(R.string.assistant_proactive_push_every)), JSegment(stringResource(R.string.assistant_proactive_push_asked))),
                if (draft.pushesOnlyAsked) 1 else 0, { if (!busy) onPush(choices[it]) }, Modifier.fillMaxWidth(),
            )
        }
        SectionNote(stringResource(if (draft.pushesOnlyAsked) R.string.assistant_proactive_push_asked_note else R.string.assistant_proactive_push_every_note))
    }
}

/** Nothing, only a result worth a look, or a row after every answered run. This never changes the push choice. */
private fun androidx.compose.foundation.lazy.LazyListScope.inboxSection(draft: TaskDraft, busy: Boolean, onInbox: (String) -> Unit) {
    val choices = listOf("", ScheduledTask.INBOX_WORTHY, ScheduledTask.INBOX_EVERY)
    item("inbox-header") {
        JSectionHeader(stringResource(if (LocalDensity.current.fontScale >= LargeTextScale)
            R.string.assistant_proactive_inbox_compact else R.string.assistant_proactive_inbox))
    }
    item("inbox") {
        val selected = choices.indexOf(draft.inbox).coerceAtLeast(0)
        val labels = listOf(stringResource(R.string.assistant_proactive_inbox_off),
            stringResource(R.string.assistant_proactive_inbox_worthy),
            stringResource(R.string.assistant_proactive_inbox_every))
        if (LocalDensity.current.fontScale >= LargeTextScale) {
            Column {
                labels.forEachIndexed { index, label ->
                    JGroupItem(GroupPosition.of(index, labels.size)) {
                        JRow(enabled = !busy, selected = index == selected, chevron = false, role = Role.RadioButton,
                            onClick = { onInbox(choices[index]) }) {
                            JRadio(index == selected, null, enabled = !busy)
                            Spacer(Modifier.width(Tokens.Space.s))
                            Text(label, Modifier.weight(1f), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                        }
                    }
                }
            }
        } else JCard {
            JSegmented(labels.map(::JSegment), selected, { if (!busy) onInbox(choices[it]) }, Modifier.fillMaxWidth())
        }
        SectionNote(stringResource(when (draft.inbox) {
            ScheduledTask.INBOX_WORTHY -> R.string.assistant_proactive_inbox_worthy_note
            ScheduledTask.INBOX_EVERY -> R.string.assistant_proactive_inbox_every_note
            else -> R.string.assistant_proactive_inbox_off_note
        }))
    }
}

/**
 * "Chat" (docs/assistant/assistant.md "Scheduled tasks"): the conversation it came from ("Continue the original chat"), else the task's own one, which
 * the first run starts and the next ones continue; "New chat next time" lets the next run start over.
 */
private fun androidx.compose.foundation.lazy.LazyListScope.conversationSection(
    draft: TaskDraft,
    task: ScheduledTask?,
    busy: Boolean,
    state: ProactiveState,
    store: ProactiveStore,
    continuityExpanded: Boolean,
    onToggleContinuity: () -> Unit,
    onFreshEachRunChange: (Boolean) -> Unit,
    onStateNoteChange: (String) -> Unit,
    onOpenConversation: (SessionKey) -> Unit,
    onContinues: (Boolean) -> Unit,
) {
    val origin = task?.origin
    val own = task?.ownConversation
    val freshEachRun = draft.startsFreshEachRun
    val rows = buildList {
        if (freshEachRun) {
            if (own != null) add("view-last") else add("fresh-only")
        } else {
            if (origin != null && !draft.pushesOnlyAsked) add("continue")
            if (!draft.continues) { add("own"); if (own != null) add("fresh") }
        }
    }
    item("conversation-header") { JSectionHeader(stringResource(R.string.assistant_proactive_conversation)) }
    rows.forEachIndexed { index, row ->
        item("conversation-$row") {
            JGroupItem(GroupPosition.of(index, rows.size)) {
                when (row) {
                    "view-last" -> JRow(
                        title = stringResource(R.string.assistant_proactive_view_last_chat),
                        leadingIcon = PersonaIcons.conversation,
                        onClick = own?.let { key -> { onOpenConversation(key) } },
                    )
                    "fresh-only" -> JRow(
                        title = stringResource(R.string.assistant_proactive_fresh_each_run),
                        leadingIcon = PersonaIcons.newConversation,
                        chevron = false,
                    )
                    "continue" -> JSwitchRow(stringResource(R.string.assistant_proactive_continues), draft.continues, onContinues,
                        leadingIcon = PhIcons.ArrowBendUpLeft, enabled = !busy)
                    "own" -> JRow(stringResource(R.string.assistant_proactive_same_conversation), leadingIcon = PhIcons.ChatCircle,
                        onClick = own?.let { key -> { onOpenConversation(key) } })
                    else -> {
                        val freshening = task != null && state.freshening(task.id)
                        JRow(stringResource(R.string.assistant_proactive_fresh), leadingIcon = PhIcons.ChatCircleDots, chevron = false,
                            enabled = !busy && !freshening, onClick = { task?.let { t -> store.launch { fresh(t.id) } } },
                            trailing = if (freshening) ({ JSpinner(Modifier.size(Tokens.Space.Standard.xl)) }) else null)
                    }
                }
            }
        }
    }
    item("conversation-note") {
        Column(Modifier.fillMaxWidth()) {
            SectionNote(stringResource(when {
                freshEachRun -> R.string.assistant_proactive_conversation_fresh_each_run_note
                draft.continues -> R.string.assistant_proactive_conversation_continues_note
                own != null -> R.string.assistant_proactive_conversation_own_note
                else -> R.string.assistant_proactive_conversation_first_note
            }))
            if (draft.repeat != TaskRepeat.Once) {
                val summary = stringResource(
                    when {
                        draft.freshEachRun && draft.stateNote.isNotEmpty() -> R.string.assistant_proactive_continuity_summary_both
                        draft.freshEachRun -> R.string.assistant_proactive_continuity_summary_fresh
                        draft.stateNote.isNotEmpty() -> R.string.assistant_proactive_continuity_summary_note
                        else -> R.string.assistant_proactive_continuity_summary
                    },
                )
                Spacer(Modifier.height(Tokens.Space.m))
                JGroupItem(if (continuityExpanded) GroupPosition.of(0, 2) else GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.assistant_proactive_continuity),
                        modifier = Modifier.testTag("task-continuity-toggle"),
                        subtitle = summary,
                        subtitleLines = 2,
                        leadingIcon = PersonaIcons.inProgress,
                        chevron = false,
                        onClick = onToggleContinuity,
                        trailing = {
                            JIcon(
                                icon = if (continuityExpanded) PersonaIcons.collapse else PersonaIcons.expand,
                                contentDescription = null,
                                size = Tokens.Space.l,
                                tint = PersonaTheme.palette.ink3,
                                decorative = true,
                            )
                        },
                    )
                }
            }
        }
    }
    if (draft.repeat != TaskRepeat.Once && continuityExpanded) {
        item("continuity-fresh") {
            JGroupItem(GroupPosition.of(1, 2)) {
                JSwitchRow(
                    title = stringResource(R.string.assistant_proactive_fresh_each_run),
                    checked = draft.freshEachRun,
                    onCheckedChange = onFreshEachRunChange,
                    modifier = Modifier.testTag("task-continuity-fresh"),
                    subtitle = stringResource(R.string.assistant_proactive_fresh_each_run_subtitle),
                    leadingIcon = PersonaIcons.newConversation,
                    enabled = !busy,
                    subtitleLines = Int.MAX_VALUE,
                )
            }
        }
        item("continuity-state-note") {
            Column(Modifier.fillMaxWidth().padding(top = Tokens.Space.m)) {
                JTextField(
                    value = draft.stateNote,
                    onValueChange = onStateNoteChange,
                    modifier = Modifier.fillMaxWidth().testTag("task-continuity-state-note"),
                    label = stringResource(R.string.assistant_proactive_state_note),
                    placeholder = stringResource(R.string.assistant_proactive_state_note_placeholder),
                    supportingText = if (!draft.stateNoteValid) {
                        stringResource(
                            R.string.assistant_proactive_state_note_too_long,
                            draft.stateNoteBytes,
                            ScheduledTask.STATE_NOTE_MAX_BYTES,
                        )
                    } else {
                        stringResource(R.string.assistant_proactive_state_note_hint)
                    },
                    minLines = 3,
                    maxLines = 8,
                    enabled = !busy,
                    isError = !draft.stateNoteValid,
                )
                if (draft.stateNote.isNotEmpty()) {
                    Spacer(Modifier.height(Tokens.Space.xs))
                    JButton(
                        text = stringResource(R.string.assistant_proactive_state_note_clear),
                        onClick = { onStateNoteChange("") },
                        modifier = Modifier.testTag("task-continuity-clear-note"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.clear,
                        enabled = !busy,
                    )
                }
            }
        }
    }
}

private fun repeatLabel(repeat: TaskRepeat): Int = when (repeat) {
    TaskRepeat.Once -> R.string.assistant_proactive_repeat_once
    TaskRepeat.Daily -> R.string.assistant_proactive_every_day
    TaskRepeat.Interval -> R.string.assistant_proactive_repeat_interval
    TaskRepeat.Cron -> R.string.assistant_proactive_repeat_cron
}

private fun androidx.compose.foundation.lazy.LazyListScope.runSection(
    isNew: Boolean,
    task: ScheduledTask?,
    dirty: Boolean,
    busy: Boolean,
    canSave: Boolean,
    running: Boolean,
    skipping: Boolean,
    state: ProactiveState,
    store: ProactiveStore,
    say: ProactiveText,
    now: Instant,
    zone: ZoneId,
    onRunNow: () -> Unit,
    onOpenConversation: (SessionKey) -> Unit,
) {
    val last = task?.let(state::lastRunOf)
    val ownConversation = task?.ownConversation
    val lastTarget = last?.chatTarget?.takeIf { target ->
        target.isSource || last.phase.isUnresolved || target.session != ownConversation
    }
    val lastLine = last?.line(say, now, zone)
    val skipTarget = task?.takeIf { !dirty }?.let(::skipNextTarget)
    val runRows = 1 + (if (skipTarget != null) 1 else 0) + (if (lastLine != null) 1 else 0)
    var runRowIndex = 0
    item("run-header") { JSectionHeader(stringResource(R.string.assistant_proactive_run)) }
    val runNowIndex = runRowIndex++
    item("run-now") {
        JGroupItem(GroupPosition.of(runNowIndex, runRows)) {
            JRow(
                stringResource(R.string.assistant_proactive_run_now),
                subtitle = stringResource(when {
                    isNew -> R.string.assistant_proactive_run_now_new
                    dirty -> R.string.assistant_proactive_run_now_dirty
                    else -> R.string.assistant_proactive_run_now_body
                }),
                leadingIcon = PhIcons.Play,
                onClick = onRunNow,
                enabled = !busy && canSave,
                chevron = false,
                trailing = if (running) ({ JSpinner(Modifier.size(Tokens.Space.Standard.xl)) }) else null,
            )
        }
    }
    if (skipTarget != null) {
        val skipTaskId = checkNotNull(task).id
        val skipIndex = runRowIndex++
        item("skip-next") {
            val cancel = skipTarget is SkipNextTarget.Cancel
            JGroupItem(GroupPosition.of(skipIndex, runRows)) {
                JRow(
                    title = stringResource(if (cancel) R.string.assistant_proactive_cancel_skip else R.string.assistant_proactive_skip_next),
                    modifier = Modifier.testTag("task-editor-skip-next"),
                    subtitle = say.moment(skipTarget.time, now, zone),
                    leadingIcon = if (cancel) PersonaIcons.undo else PersonaIcons.notChecked,
                    onClick = { store.launch { changeSkip(skipTaskId, skipTarget) } },
                    enabled = !busy,
                    chevron = false,
                    trailing = if (skipping) ({ JSpinner(Modifier.size(Tokens.Space.Standard.xl)) }) else null,
                )
            }
        }
    }
    if (last != null && lastLine != null) {
        val lastIndex = runRowIndex
        item("last") {
            val palette = PersonaTheme.palette
            val visual = runPhaseVisual(last.phase, palette)
            val statusWord = phaseStatusWord(say, last.phase, quiet = last.quiet, ownerSkipped = last.ownerSkipped)
            val rowTitle = when {
                lastTarget?.isSource == true -> stringResource(R.string.assistant_proactive_open_source_chat)
                lastTarget != null && last.phase.isUnresolved -> stringResource(R.string.assistant_proactive_open_run_chat)
                lastTarget != null -> stringResource(R.string.assistant_proactive_last_result)
                else -> stringResource(R.string.assistant_proactive_last_run_title)
            }
            JGroupItem(GroupPosition.of(lastIndex, runRows)) {
                JRow(
                    title = rowTitle,
                    modifier = Modifier.testTag("task-editor-last-run"),
                    subtitle = lastLine,
                    subtitleLines = 3,
                    leading = { JIcon(visual.icon, statusWord, size = Tokens.Space.xl, tint = visual.tint, selected = true) },
                    onClick = lastTarget?.session?.let { key -> { onOpenConversation(key) } },
                )
            }
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.startGrantSection(
    taskId: String,
    grants: List<ParsedStartGrant>,
    machines: List<Machine>,
    busy: Boolean,
    state: ProactiveState,
    onRevoke: (String) -> Unit,
) {
    item("start-grant-header") { JSectionHeader(stringResource(R.string.assistant_proactive_start_grant_title)) }
    grants.forEachIndexed { index, grant ->
        item("start-grant-$index-${grant.raw}") {
            val revoking = state.revokingGrant(taskId, grant.raw)
            JGroupItem(GroupPosition.of(index, grants.size)) {
                JRow(
                    title = grantPlace(grant, machines),
                    subtitle = stringResource(
                        if (grant.readonly) R.string.assistant_proactive_start_grant_readonly
                        else R.string.assistant_proactive_start_grant_edit,
                    ),
                    leadingIcon = PersonaIcons.folder,
                    chevron = false,
                    trailing = {
                        if (revoking) {
                            JSpinner(Modifier.size(Tokens.Space.Standard.xl))
                        } else {
                            JButton(
                                text = stringResource(R.string.assistant_proactive_start_grant_remove),
                                onClick = { onRevoke(grant.raw) },
                                modifier = Modifier.testTag("start-grant-revoke-$index"),
                                kind = JButtonKind.Destructive,
                                size = JButtonSize.Small,
                                enabled = !busy,
                            )
                        }
                    },
                )
            }
        }
    }
    item("start-grant-note") {
        SectionNote(stringResource(R.string.assistant_proactive_start_grant_note))
    }
}
