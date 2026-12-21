package persona.feature.assistant.proactive

import androidx.annotation.StringRes
import persona.core.contracts.SessionKey
import persona.core.contracts.parseTime
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.CronPreview
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduleSkipConflictException
import persona.core.contracts.api.ScheduleSkipUnsupportedException
import persona.core.contracts.api.ScheduleTagProblem
import persona.core.contracts.api.ScheduleTags
import persona.core.contracts.api.ScheduledRunPhase
import persona.core.contracts.api.ScheduledTask
import persona.feature.assistant.R
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.time.Instant
import java.time.ZoneId
import java.time.temporal.ChronoUnit

/**
 * What "Proactive" needs from the hub (docs/protocol/protocol.md, the assistant's tasks and runs). A seam of its own, so the page
 * and its tests do not follow every change of the wider [AssistantManagement].
 */
internal interface ProactiveApi {
    suspend fun tasks(): List<ScheduledTask>
    /** POST for a new one (no id), PUT for an existing one; the hub keeps its own fields. */
    suspend fun saveTask(task: ScheduledTask): ScheduledTask
    suspend fun deleteTask(id: String)
    suspend fun runTask(id: String): SessionKey
    suspend fun freshTask(id: String): ScheduledTask
    /** Newest first, every task; one task's history is filtered by `ref_id`. */
    suspend fun runs(): List<Run>
    /** Where assistant conversations run, for a task's last run (tasks do not say which machine). */
    suspend fun assistantMachine(): String
    /** Assistant hub time zone used to evaluate cron schedules, when known. */
    suspend fun assistantTimezone(): String? = null
    suspend fun previewCron(expression: String): CronPreview = throw UnsupportedOperationException("Cron preview unavailable")
    suspend fun revokeTaskStartGrant(id: String, kind: String? = null): ScheduledTask =
        throw UnsupportedOperationException("Start grant unavailable")
    suspend fun skipNextTask(id: String, at: String): ScheduledTask =
        throw ScheduleSkipUnsupportedException()
    suspend fun clearSkipNextTask(id: String, at: String, token: String): ScheduledTask =
        throw ScheduleSkipUnsupportedException()
    /** Scheduled-task launcher catalog and computer-scoped default for [machineId]. */
    suspend fun taskLaunchers(machineId: String, refresh: Boolean = false): AssistantLaunchers = AssistantLaunchers()
    /** Available models for [launcher] on [machineId]; null when the hub has no list. */
    suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean = false): LauncherModels? = null
}

internal fun AssistantManagement.proactive(): ProactiveApi = object : ProactiveApi {
    val api = this@proactive
    override suspend fun tasks() = api.tasks()
    override suspend fun saveTask(task: ScheduledTask) = api.saveTask(task)
    override suspend fun deleteTask(id: String) = api.deleteTask(id)
    override suspend fun runTask(id: String) = api.runTask(id)
    override suspend fun freshTask(id: String) = api.freshTask(id)
    override suspend fun runs() = api.runs()
    override suspend fun assistantMachine() = api.notes().machineId
    override suspend fun assistantTimezone(): String? = try {
        api.config().timezone?.takeIf(String::isNotBlank)
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        null
    }
    override suspend fun previewCron(expression: String) = api.previewCron(expression)
    override suspend fun revokeTaskStartGrant(id: String, kind: String?) = api.revokeTaskStartGrant(id, kind)
    override suspend fun skipNextTask(id: String, at: String) = api.skipNextTask(id, at)
    override suspend fun clearSkipNextTask(id: String, at: String, token: String) = api.clearSkipNextTask(id, at, token)
    override suspend fun taskLaunchers(machineId: String, refresh: Boolean) = api.taskLauncherList(machineId, refresh)
    override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean) =
        api.launcherModels(machineId, launcher, refresh)
}


internal val Workdays = listOf(1, 2, 3, 4, 5)
private val TimePattern = Regex("^([01]\\d|2[0-3]):[0-5]\\d$")
private val ShortHour = Regex("^\\d:[0-5]\\d$")

/** "HH:MM" as the editor writes it. */
internal fun validTime(time: String) = TimePattern.matches(time)

/** The hub also takes "9:00" (Persona writes those); the editor shows and writes "09:00". */
internal fun normalizeTime(time: String) = time.trim().let { if (ShortHour.matches(it)) "0$it" else it }

/** Days 1 = Monday … 7 = Sunday in order; all seven are written as none, which the hub reads as every day. */
internal fun normalizeDays(days: List<Int>): List<Int> =
    days.filter { it in 1..7 }.distinct().sorted().takeUnless { it.size == 7 }.orEmpty()

/** How a task repeats (the hub's `repeat`). */
internal enum class TaskRepeat(val wire: String) {
    Once(ScheduledTask.ONCE), Daily(ScheduledTask.DAILY), Interval(ScheduledTask.INTERVAL), Cron(ScheduledTask.CRON);
    companion object { fun of(wire: String?) = entries.firstOrNull { it.wire == wire } ?: Once }
}

/** The intervals the editor offers, in minutes (iOS AssistantScheduleText.intervals); the hub takes 5 minutes to 7 days. */
internal val TaskIntervals = listOf(5, 10, 15, 20, 30, 45, 60, 90, 120, 180, 240, 360, 480, 720, 1440)
internal const val DefaultInterval = 30
internal val IntervalRange = 5..7 * 24 * 60

/** Claude Code's permission modes a task can run with; "" is the assistant's default (iOS SessionModes). */
internal const val BypassMode = "bypassPermissions"
internal val TaskPermissionModes = listOf("", "acceptEdits", "plan", "auto", BypassMode)

/** Default "Push when done" for a newly created task: recurring tasks notify only on alert, one-offs push every run. */
internal fun defaultNewTaskPush(repeat: TaskRepeat): String =
    if (repeat == TaskRepeat.Once) "" else ScheduledTask.PUSH_ASKED

/**
 * The fields a person edits (iOS AssistantTaskEditor). Everything else on a task belongs to the hub and is never
 * changed here. [continues] is "Continue the original chat": runs go into the conversation the task came from. [push] is "Push when done"
 * ("" every run, [ScheduledTask.PUSH_ASKED] only what a run sends); such a task always runs in its own conversation.
 */
internal data class TaskDraft(
    val title: String = "",
    val prompt: String = "",
    val repeat: TaskRepeat = TaskRepeat.Daily,
    val at: Instant? = null,
    val time: String = "09:00",
    val weekdays: List<Int> = Workdays,
    val everyMinutes: Int = DefaultInterval,
    val enabled: Boolean = true,
    val continues: Boolean = false,
    val permissionMode: String = "",
    val push: String = defaultNewTaskPush(repeat),
    val inbox: String = "",
    val cron: String = "",
    val executionMachineId: String = "",
    val launcher: String = "",
    val model: String = "",
    val effort: String = "",
    val cwd: String = "",
    val freshEachRun: Boolean = false,
    val stateNote: String = "",
    val tags: List<String> = emptyList(),
) {
    val pushesOnlyAsked: Boolean get() = push == ScheduledTask.PUSH_ASKED
    /** True when a repeating task starts a fresh conversation for every run. */
    val startsFreshEachRun: Boolean get() = repeat != TaskRepeat.Once && freshEachRun
    /** UTF-8 byte length of [stateNote] (server limit is [ScheduledTask.STATE_NOTE_MAX_BYTES]). */
    val stateNoteBytes: Int get() = stateNote.toByteArray(Charsets.UTF_8).size
    /** True when [stateNote] fits within the server byte limit (or task is a one-off). */
    val stateNoteValid: Boolean get() = repeat == TaskRepeat.Once || stateNoteBytes <= ScheduledTask.STATE_NOTE_MAX_BYTES
    /** Validation failure for [tags], or null when acceptable to the hub. */
    val tagsProblem: ScheduleTagProblem? get() = ScheduleTags.problem(tags)
    /** True when [tags] pass the server's count and length limits. */
    val tagsValid: Boolean get() = tagsProblem == null
    /** True when any per-task execution override is explicitly set. */
    val hasExecutionOverrides: Boolean
        get() = executionMachineId.isNotBlank() || launcher.isNotBlank() || model.isNotBlank() ||
            effort.isNotBlank() || cwd.isNotEmpty()
    /** Clears every per-task execution override back to inheritance. */
    fun clearExecution() = copy(executionMachineId = "", launcher = "", model = "", effort = "", cwd = "")
    /** "Push when done" set to [value]: only its alerts leaves "Continue the original chat" (the hub runs such a task in its own conversation). */
    fun pushing(value: String) = copy(push = value, continues = continues && value != ScheduledTask.PUSH_ASKED)

    /** A one-off may go without a title (its prompt names it); a repeating one needs one. */
    val titled: Boolean get() = repeat == TaskRepeat.Once || title.isNotBlank()
    val timed: Boolean get() = when (repeat) {
        TaskRepeat.Once -> at != null
        TaskRepeat.Daily -> validTime(normalizeTime(time))
        TaskRepeat.Interval -> everyMinutes in IntervalRange
        TaskRepeat.Cron -> isValidCronExpression(cron)
    }
    val valid: Boolean get() = titled && prompt.isNotBlank() && timed && stateNoteValid && tagsValid
    fun normalized() = copy(
        title = title.trim(),
        prompt = prompt.trim(),
        time = normalizeTime(time),
        weekdays = normalizeDays(weekdays),
        cron = cron.trim(),
        executionMachineId = executionMachineId.trim(),
        launcher = launcher.trim(),
        model = model.trim(),
        effort = effort.trim(),
        cwd = cwd,
        tags = ScheduleTags.normalize(tags),
    )
    /** Only what the rule uses counts: another rule's leftover fields do not make a change. */
    private fun key() = normalized().let {
        it.copy(
            at = it.at.takeIf { _ -> repeat == TaskRepeat.Once },
            time = it.time.takeIf { _ -> repeat == TaskRepeat.Daily } ?: "",
            weekdays = it.weekdays.takeIf { _ -> repeat == TaskRepeat.Daily }.orEmpty(),
            everyMinutes = it.everyMinutes.takeIf { _ -> repeat == TaskRepeat.Interval } ?: 0,
            cron = it.cron.takeIf { _ -> repeat == TaskRepeat.Cron } ?: "",
            freshEachRun = it.freshEachRun && repeat != TaskRepeat.Once,
            stateNote = if (repeat == TaskRepeat.Once) "" else it.stateNote,
        )
    }
    /** Same schedule and words, ignoring surrounding spaces, "9:00" against "09:00" and how "every day" is spelled. */
    fun sameAs(other: TaskDraft) = key() == other.key()

    /**
     * Switching to "Once" picks the next full hour an hour from now; to "Every", half an hour; to "Cron", weekdays at 09:00.
     * When [followPushDefault] is true (a new task whose push choice hasn't been touched yet), push tracks [defaultNewTaskPush].
     */
    fun repeating(next: TaskRepeat, now: Instant, zone: ZoneId, followPushDefault: Boolean = false): TaskDraft = copy(
        repeat = next,
        at = if (next == TaskRepeat.Once && (at == null || at.isBefore(now))) nextHour(now, zone) else at,
        everyMinutes = if (next == TaskRepeat.Interval && everyMinutes !in IntervalRange) DefaultInterval else everyMinutes,
        cron = if (next == TaskRepeat.Cron && cron.isBlank()) DefaultCronExpression else cron,
    ).let { if (followPushDefault) it.pushing(defaultNewTaskPush(next)) else it }
}

/** The start of the hour an hour from [now]. */
internal fun nextHour(now: Instant, zone: ZoneId): Instant =
    now.plusSeconds(3600).atZone(zone).truncatedTo(ChronoUnit.HOURS).toInstant()

internal val ScheduledTask.repeat: TaskRepeat get() = TaskRepeat.of(repeats)
/** The conversation it came from, which its runs continue ("Continue the original chat"). */
internal val ScheduledTask.origin: SessionKey? get() {
    val session = sessionId?.takeIf { it.isNotBlank() } ?: return null
    val machine = machineId?.takeIf { it.isNotBlank() } ?: return null
    return SessionKey(machine, session)
}
/** The task's own conversation, which the next run continues; null = the next run starts one. */
internal val ScheduledTask.ownConversation: SessionKey? get() {
    val session = runSessionId?.takeIf { it.isNotBlank() } ?: return null
    val machine = runMachineId?.takeIf { it.isNotBlank() } ?: return null
    return SessionKey(machine, session)
}

/** Actionable target for skipping or restoring one scheduled occurrence (`routines.ts:skipNextTarget`). */
internal sealed interface SkipNextTarget {
    val at: String
    val time: Instant
    data class Skip(override val at: String, override val time: Instant) : SkipNextTarget
    data class Cancel(override val at: String, override val time: Instant, val token: String) : SkipNextTarget
}

/**
 * Returns the exact skip/cancel target for [task], preserving the hub's raw RFC3339 timestamp verbatim for
 * compare-and-write requests. Returns null for disabled tasks, one-offs, older hubs, or read-only viewers.
 */
internal fun skipNextTarget(task: ScheduledTask): SkipNextTarget? {
    if (!task.enabled || task.repeat == TaskRepeat.Once) return null
    val skippedAt = task.skipNextAt?.takeIf(String::isNotBlank)
    if (skippedAt != null) {
        val time = parseTime(skippedAt) ?: return null
        val token = task.skipNextToken?.takeIf(String::isNotBlank) ?: return null
        return SkipNextTarget.Cancel(at = skippedAt, time = time, token = token)
    }
    if (!task.canSkipNext) return null
    val nextAt = task.nextRun?.takeIf(String::isNotBlank) ?: return null
    val time = parseTime(nextAt) ?: return null
    return SkipNextTarget.Skip(at = nextAt, time = time)
}

/**
 * Source chats retain their own context, including legacy tasks whose saved launcher/effort were inert.
 * Matches web `taskExecutionNeedsOwnChat` and server `schedule_execution.go`.
 */
internal fun taskExecutionNeedsOwnChat(draft: TaskDraft, baseline: TaskDraft?): Boolean {
    if (!draft.continues || draft.startsFreshEachRun) return false
    val current = draft.normalized()
    val saved = baseline?.normalized()
    val legacy = saved != null && saved.continues && !saved.startsFreshEachRun &&
        saved.model.isEmpty() && saved.cwd.isEmpty() && saved.executionMachineId.isEmpty() &&
        current.launcher == saved.launcher && current.effort == saved.effort
    return current.model.isNotEmpty() || current.executionMachineId.isNotEmpty() || current.cwd.isNotEmpty() ||
        (!legacy && (current.launcher.isNotEmpty() || current.effort.isNotEmpty()))
}

internal fun ScheduledTask.draft() = TaskDraft(
    title = title, prompt = prompt, repeat = repeat, at = parseTime(at),
    time = normalizeTime(time?.takeIf { it.isNotBlank() } ?: "09:00"), weekdays = weekdays,
    everyMinutes = everyMinutes.takeIf { it > 0 } ?: DefaultInterval, enabled = enabled,
    continues = !sessionId.isNullOrBlank(), permissionMode = permissionMode.orEmpty(), push = push.orEmpty(), inbox = inbox.orEmpty(),
    cron = cron.orEmpty(),
    executionMachineId = executionMachineId.orEmpty(),
    launcher = launcher.orEmpty(),
    model = model.orEmpty(),
    effort = effort.orEmpty(),
    cwd = cwd.orEmpty(),
    freshEachRun = startsFreshEachRun,
    stateNote = stateNote?.text.orEmpty(),
    tags = ScheduleTags.normalize(tags),
)

/**
 * [draft] written onto the task; turning "Continue the original chat" off clears the conversation (the hub only lets it be cleared).
 * On creation (`id.isBlank()`), recurring tasks always send `push` (including explicit `""` so Every Run overrides the hub's
 * `"asked"` default), while one-offs omit `""`. On an existing task that never had "Push when done", `push` stays unset while it
 * pushes every run, so a hub without `task_push` is never sent one.
 * Per-task execution overrides, `fresh_each_run`, and `state_text` are sparse: omitted when unset/unchanged so older hubs never
 * receive unknown keys.
 */
internal fun ScheduledTask.applying(draft: TaskDraft): ScheduledTask = draft.normalized().let {
    val execMachine = it.executionMachineId.takeIf { v -> if (id.isBlank()) v.isNotEmpty() else v.isNotEmpty() || executionMachineId != null }
    val execLauncher = it.launcher.takeIf { v -> if (id.isBlank()) v.isNotEmpty() else v.isNotEmpty() || launcher != null }
    val execModel = it.model.takeIf { v -> if (id.isBlank()) v.isNotEmpty() else v.isNotEmpty() || model != null }
    val execEffort = it.effort.takeIf { v -> if (id.isBlank()) v.isNotEmpty() else v.isNotEmpty() || effort != null }
    val execCwd = it.cwd.takeIf { v -> if (id.isBlank()) v.isNotEmpty() else v.isNotEmpty() || cwd != null }
    val hasExecutionPatch = execMachine != null || execLauncher != null || execModel != null || execEffort != null || execCwd != null
    val writeFresh = when {
        it.repeat == TaskRepeat.Once -> null
        id.isBlank() -> it.freshEachRun.takeIf { on -> on }
        else -> it.freshEachRun.takeIf { on -> on != (freshEachRun == true) }
    }
    val writeStateText = when {
        it.repeat == TaskRepeat.Once -> null
        id.isBlank() -> it.stateNote.takeIf(String::isNotEmpty)
        else -> it.stateNote.takeIf { text -> text != stateNote?.text.orEmpty() }
    }
    val writeStateRevision = if (writeStateText != null && id.isNotBlank()) (stateNote?.revision ?: 0L) else null
    val writeTags = when {
        id.isBlank() -> it.tags.takeIf { list -> list.isNotEmpty() }
        else -> it.tags.takeIf { list -> list != ScheduleTags.normalize(tags) }
    }
    copy(
        title = it.title, prompt = it.prompt, tags = it.tags, tagsPatch = writeTags, repeats = it.repeat.wire,
        at = when (it.repeat) { TaskRepeat.Once -> it.at?.toString(); TaskRepeat.Interval -> at; TaskRepeat.Daily, TaskRepeat.Cron -> null },
        time = it.time.takeIf { _ -> it.repeat == TaskRepeat.Daily }, weekdays = if (it.repeat == TaskRepeat.Daily) it.weekdays else emptyList(),
        everyMinutes = if (it.repeat == TaskRepeat.Interval) it.everyMinutes else 0, enabled = it.enabled,
        sessionId = sessionId.takeIf { _ -> it.continues && !it.pushesOnlyAsked }, permissionMode = it.permissionMode.ifBlank { null },
        push = it.push.takeIf { p ->
            if (id.isBlank()) it.repeat != TaskRepeat.Once || p.isNotEmpty()
            else p.isNotEmpty() || push != null
        },
        inbox = it.inbox.takeIf { p -> p.isNotEmpty() || inbox != null },
        cron = when {
            it.repeat == TaskRepeat.Cron -> it.cron
            repeats == ScheduledTask.CRON || cron != null -> ""
            else -> null
        },
        executionMachineId = execMachine,
        launcher = execLauncher,
        model = execModel,
        effort = execEffort,
        cwd = execCwd,
        modelRevision = if (hasExecutionPatch) (modelRevision ?: 0L) else null,
        freshEachRun = writeFresh,
        stateText = writeStateText,
        stateRevision = writeStateRevision,
    )
}

/** Only what the person changed between [from] and [to]; fields changed on the hub meanwhile (by Persona) stay. */
internal fun ScheduledTask.patched(from: TaskDraft, to: TaskDraft, fromStateRevision: Long? = null): ScheduledTask {
    val before = from.normalized()
    val after = to.normalized()
    val mine = draft().normalized()
    fun <T> pick(get: (TaskDraft) -> T): T = if (get(before) != get(after)) get(after) else get(mine)
    val ruleChanged = before.repeat != after.repeat
    val patched = applying(TaskDraft(
        title = pick { it.title }, prompt = pick { it.prompt },
        repeat = pick { it.repeat },
        at = if (ruleChanged) after.at else pick { it.at },
        time = if (ruleChanged) after.time else pick { it.time },
        weekdays = if (ruleChanged) after.weekdays else pick { it.weekdays },
        everyMinutes = if (ruleChanged) after.everyMinutes else pick { it.everyMinutes },
        enabled = pick { it.enabled }, continues = pick { it.continues }, permissionMode = pick { it.permissionMode }, push = pick { it.push },
        inbox = pick { it.inbox },
        cron = if (ruleChanged) after.cron else pick { it.cron },
        executionMachineId = pick { it.executionMachineId },
        launcher = pick { it.launcher },
        model = pick { it.model },
        effort = pick { it.effort },
        cwd = pick { it.cwd },
        freshEachRun = pick { it.freshEachRun },
        stateNote = pick { it.stateNote },
        tags = pick { it.tags },
    ))
    val execMachineChanged = before.executionMachineId != after.executionMachineId
    val launcherChanged = before.launcher != after.launcher
    val modelChanged = before.model != after.model
    val effortChanged = before.effort != after.effort
    val cwdChanged = before.cwd != after.cwd
    val anyExecutionChanged = execMachineChanged || launcherChanged || modelChanged || effortChanged || cwdChanged
    val freshChanged = after.repeat != TaskRepeat.Once && before.startsFreshEachRun != after.startsFreshEachRun
    val beforeState = if (before.repeat == TaskRepeat.Once) "" else before.stateNote
    val afterState = if (after.repeat == TaskRepeat.Once) "" else after.stateNote
    val stateNoteChanged = after.repeat != TaskRepeat.Once && beforeState != afterState
    val tagsChanged = before.tags != after.tags
    // Unlike the other task fields, the hub's contract is to send push, inbox, continuity, tags, and execution overrides only when this edit changed them.
    return patched.copy(
        push = after.push.takeIf { before.push != after.push },
        inbox = patched.inbox.takeIf { before.inbox != after.inbox },
        executionMachineId = after.executionMachineId.takeIf { execMachineChanged },
        launcher = after.launcher.takeIf { launcherChanged },
        model = after.model.takeIf { modelChanged },
        effort = after.effort.takeIf { effortChanged },
        cwd = after.cwd.takeIf { cwdChanged },
        modelRevision = if (anyExecutionChanged) (modelRevision ?: 0L) else null,
        freshEachRun = after.freshEachRun.takeIf { freshChanged },
        stateText = after.stateNote.takeIf { stateNoteChanged },
        stateRevision = if (stateNoteChanged) (fromStateRevision ?: stateNote?.revision ?: 0L) else null,
        tagsPatch = after.tags.takeIf { tagsChanged },
    )
}

/** One edit to a task, written with its own request. */
internal sealed interface TaskChange {
    /** The task it edits; "" for a new one. */
    val id: String
    /** Whether [tasks] already shows this change, so a lost response is not reported as a failure. */
    fun satisfiedBy(tasks: List<ScheduledTask>): Boolean

    data class Toggle(override val id: String, val enabled: Boolean) : TaskChange {
        override fun satisfiedBy(tasks: List<ScheduledTask>) = tasks.firstOrNull { it.id == id }?.enabled == enabled
    }

    /** [from] is the task as the editor opened it, [to] what is on screen now. */
    data class Edit(
        override val id: String,
        val from: TaskDraft,
        val to: TaskDraft,
        val stateRevision: Long? = null,
    ) : TaskChange {
        override fun satisfiedBy(tasks: List<ScheduledTask>) = tasks.firstOrNull { it.id == id }?.let { current ->
            val wanted = current.patched(from, to, stateRevision)
            val expected = wanted.draft()
            val actual = current.draft()
            // Null omits an unchanged push/inbox/execution/continuity field in the request, so the value the hub kept cannot contradict this edit.
            expected.copy(
                push = actual.push.takeIf { wanted.push == null } ?: expected.push,
                inbox = actual.inbox.takeIf { wanted.inbox == null } ?: expected.inbox,
                executionMachineId = actual.executionMachineId.takeIf { wanted.executionMachineId == null } ?: expected.executionMachineId,
                launcher = actual.launcher.takeIf { wanted.launcher == null } ?: expected.launcher,
                model = actual.model.takeIf { wanted.model == null } ?: expected.model,
                effort = actual.effort.takeIf { wanted.effort == null } ?: expected.effort,
                cwd = actual.cwd.takeIf { wanted.cwd == null } ?: expected.cwd,
                freshEachRun = actual.freshEachRun.takeIf { wanted.freshEachRun == null } ?: expected.freshEachRun,
                stateNote = actual.stateNote.takeIf { wanted.stateText == null } ?: (wanted.stateText ?: expected.stateNote),
                tags = actual.tags.takeIf { wanted.tagsPatch == null } ?: (wanted.tagsPatch ?: expected.tags),
            ).sameAs(actual)
        } == true
    }

    data class Add(val draft: TaskDraft) : TaskChange {
        override val id: String get() = ""
        // A new task's id is the hub's: a lost answer cannot be told from a failure, so it is reported.
        override fun satisfiedBy(tasks: List<ScheduledTask>) = false
    }

    data class Delete(override val id: String) : TaskChange {
        override fun satisfiedBy(tasks: List<ScheduledTask>) = tasks.none { it.id == id }
    }
}

/** A list read from the hub: the last good value stays on screen when a refresh fails. */
internal data class Loadable<T>(val value: T? = null, val error: String? = null) {
    fun failed(message: String) = copy(error = message)
}

internal data class PendingChange(val token: Long, val change: TaskChange.Toggle)

/** A task's last run, from the history when there is one (the hub's "Run now" does not move `last_run`). */
internal data class LastRun(
    val at: Instant?,
    val phase: ScheduledRunPhase,
    val error: String?,
    val chatTarget: RunChatTarget?,
    val manual: Boolean = false,
    val quiet: Boolean = false,
    val ownerSkipped: Boolean = false,
    val summary: String? = null,
) {
    val conversation: SessionKey? get() = chatTarget?.session
    val isSourceChat: Boolean get() = chatTarget?.isSource == true
    val failed: Boolean get() = phase.isDefiniteFailure
}

internal data class ProactiveState(
    val tasks: Loadable<List<ScheduledTask>> = Loadable(),
    val runs: Loadable<List<Run>> = Loadable(),
    /** Switches flipped on screen whose write has not come back yet. */
    val pending: List<PendingChange> = emptyList(),
    /** Actions in flight: `task:<id>` (a write), `run:<id>` ("Run now"), `fresh:<id>` ("New chat next time"). */
    val busy: Set<String> = emptySet(),
    val refreshing: Boolean = false,
    val assistantMachine: String? = null,
    val hubTimezone: String? = null,
    /** When the tasks were last read: what is due after this is worth reading again for. */
    val readAt: Instant? = null,
    /** Active exact tag filter on the overview list; null shows all tasks. */
    val selectedTag: String? = null,
) {
    /** The hub's tasks with the switches still in flight already flipped. */
    val shownTasks: List<ScheduledTask>? get() = tasks.value?.let { list ->
        pending.fold(list) { tasks, pending -> tasks.map { if (it.id == pending.change.id) it.copy(enabled = pending.change.enabled) else it } }
    }
    /** Sorted distinct tags present across loaded tasks. */
    val availableTags: List<String> get() = ScheduleTags.collectTags(shownTasks.orEmpty())
    /** Disclosed only when at least one task carries a tag or a tag filter is currently active. */
    val hasTagFilterBar: Boolean get() = availableTags.isNotEmpty() || !selectedTag.isNullOrBlank()
    /** Tags displayed in the filter bar, keeping an active selection visible even if its last matching task disappeared. */
    val filterTags: List<String> get() {
        val active = selectedTag?.let(ScheduleTags::trim)?.takeIf(String::isNotEmpty)
        return if (active != null && active !in availableTags) listOf(active) + availableTags else availableTags
    }
    /** Loaded tasks narrowed by [selectedTag] (all tasks when null). */
    val filteredTasks: List<ScheduledTask>? get() = shownTasks?.let { ScheduleTags.filterTasks(it, selectedTag) }
    /** Scheduled tasks: daily, interval and cron ones, in the hub's order. */
    val repeating: List<ScheduledTask>? get() = shownTasks?.filter { it.repeat != TaskRepeat.Once }
    /** Scheduled tasks narrowed by [selectedTag]. */
    val filteredRepeating: List<ScheduledTask>? get() = filteredTasks?.filter { it.repeat != TaskRepeat.Once }
    /** One-off follow-ups: soonest first. */
    val oneOff: List<ScheduledTask>? get() = shownTasks?.filter { it.repeat == TaskRepeat.Once }
        ?.sortedWith(compareBy<ScheduledTask> { parseTime(it.at) }.thenBy { it.id })
    /** One-off follow-ups narrowed by [selectedTag]. */
    val filteredOneOff: List<ScheduledTask>? get() = filteredTasks?.filter { it.repeat == TaskRepeat.Once }
        ?.sortedWith(compareBy<ScheduledTask> { parseTime(it.at) }.thenBy { it.id })
    val runList: List<Run>? get() = runs.value?.sortedWith(compareByDescending<Run> { parseTime(it.at) })
    fun runsOf(ref: String): List<Run>? = runList?.filter { it.refId == ref }
    fun task(id: String) = shownTasks?.firstOrNull { it.id == id }
    fun running(id: String) = "run:$id" in busy
    fun skipping(id: String) = "skip:$id" in busy
    fun busy(id: String) = "task:$id" in busy || running(id) || skipping(id)
    fun freshening(id: String) = "fresh:$id" in busy
    fun revokingGrant(id: String, kind: String) = "grant:$id:$kind" in busy
    /** True once something has been read, so the page can tell "nothing scheduled" from "not loaded yet". */
    val loaded: Boolean get() = tasks.value != null

    fun lastRunOf(task: ScheduledTask): LastRun? {
        runsOf(task.id)?.firstOrNull()?.let { run ->
            return LastRun(
                at = parseTime(run.at),
                phase = run.resolvedPhase,
                error = run.error,
                chatTarget = run.chatTarget(assistantMachine),
                manual = run.manual,
                quiet = run.quiet,
                ownerSkipped = run.ownerSkipped,
                summary = run.summary,
            )
        }
        val at = parseTime(task.lastPhaseAt) ?: parseTime(task.lastRun) ?: return null
        val phase = task.resolvedLastPhase
        val execTarget = task.lastSessionId?.takeIf { it.isNotBlank() }?.let { sid ->
            val machine = (if (sid == task.sessionId) task.machineId else task.runMachineId)
                ?.takeIf { it.isNotBlank() }
                ?: assistantMachine?.takeIf { it.isNotBlank() }
            machine?.let { RunChatTarget(SessionKey(it, sid), isSource = false) }
        }
        val target = execTarget ?: task.origin?.takeIf { phase.isUnresolved }?.let { RunChatTarget(it, isSource = true) }
        return LastRun(
            at = at,
            phase = phase,
            error = task.lastError,
            chatTarget = target,
        )
    }
}

/** The task was deleted meanwhile; [failureReason] says so in the page's language. */
internal class TaskGoneException : Exception("task is gone")

/**
 * The page's state and every hub call it makes. Writes go one at a time, and a write that has started finishes even
 * when the page goes away. A failed write is checked against a fresh read and only reported when the hub really does
 * not show it. [scope] should outlive the page (the pairing's).
 */
internal class ProactiveStore(
    private val api: ProactiveApi,
    private val scope: CoroutineScope,
    /** Says failures in the page's language. */
    private val say: ProactiveText,
    private val clock: () -> Instant = Instant::now,
    /** Where a message goes when no page is listening to [messages] (a write that failed after the page was left). */
    private val unheard: (String) -> Unit = {},
) {
    private val mutable = MutableStateFlow(ProactiveState())
    val state: StateFlow<ProactiveState> = mutable.asStateFlow()
    private val notices = MutableSharedFlow<String>(extraBufferCapacity = 4, onBufferOverflow = BufferOverflow.DROP_OLDEST)
    /** Failures and confirmations worth telling the user about, in words for this page. */
    val messages: SharedFlow<String> = notices.asSharedFlow()
    private val started = MutableSharedFlow<SessionKey>(extraBufferCapacity = 1, onBufferOverflow = BufferOverflow.DROP_OLDEST)
    /**
     * The conversation a "Run now" started, for the page to open. Without replay: a run that finishes after the page
     * was left is not kept for later, so nothing pulls the user away from where they went (it is in the history).
     */
    val runsToOpen: SharedFlow<SessionKey> = started.asSharedFlow()
    private val writes = Mutex()
    private var tokens = 0L

    /** Work that should not stop when the page does (a run the user asked for, a delete, a toggle). */
    fun launch(block: suspend ProactiveStore.() -> Unit): Job = scope.launch { block() }

    suspend fun refresh() {
        mutable.update { it.copy(refreshing = true) }
        try {
            coroutineScope {
                launch { loadTasks() }
                launch { loadRuns() }
                launch { loadMachine() }
            }
        } finally {
            mutable.update { it.copy(refreshing = false) }
        }
    }

    /** Waits for a write in flight, so a slow read cannot put back what that write replaced. */
    suspend fun loadTasks() = writes.withLock { readTasks() }

    private suspend fun readTasks(): List<ScheduledTask>? {
        val result = attempt { api.tasks() }
        result.onSuccess { list -> mutable.update { it.copy(tasks = Loadable(list), readAt = clock()) } }
            .onFailure { error -> mutable.update { it.copy(tasks = it.tasks.failed(loadFailure(say, error))) } }
        return result.getOrNull()
    }

    suspend fun loadRuns() {
        attempt { api.runs() }
            .onSuccess { list -> mutable.update { it.copy(runs = Loadable(list)) } }
            .onFailure { error -> mutable.update { it.copy(runs = it.runs.failed(loadFailure(say, error))) } }
    }

    private suspend fun loadMachine() {
        attempt { api.assistantMachine() }.onSuccess { id -> mutable.update { it.copy(assistantMachine = id.ifBlank { null }) } }
        attempt { api.assistantTimezone() }.onSuccess { tz -> mutable.update { it.copy(hubTimezone = tz?.takeIf(String::isNotBlank)) } }
    }

    /** Validates and previews a cron expression via the hub (`GET /api/v1/assistant/tasks/cron`). */
    suspend fun previewCron(expression: String): Result<CronPreview> = attempt { api.previewCron(expression) }

    /** Reads task-eligible launchers and computer-scoped defaults for [machineId]. */
    suspend fun taskLaunchers(machineId: String, refresh: Boolean = false): Result<AssistantLaunchers> =
        attempt { api.taskLaunchers(machineId, refresh) }

    /** Reads selectable models for [launcher] on [machineId]; null when the hub has no list. */
    suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean = false): Result<LauncherModels?> =
        attempt { api.launcherModels(machineId, launcher, refresh) }

    /** Revokes one pre-authorized start-grant kind; updates only the saved task so unsaved editor changes stay intact. */
    suspend fun revokeStartGrant(id: String, kind: String): Result<ScheduledTask> {
        val key = "grant:$id:$kind"
        mutable.update { it.copy(busy = it.busy + key) }
        val result = try {
            withContext(NonCancellable) {
                writes.withLock { attempt { api.revokeTaskStartGrant(id, kind) } }
            }
        } finally {
            mutable.update { it.copy(busy = it.busy - key) }
        }
        result.onSuccess(::put).onFailure { report(R.string.assistant_proactive_not_saved, it) }
        return result
    }

    /** Sets or clears the active exact tag filter on the overview list. */
    fun selectTag(tag: String?) {
        val normalized = tag?.let(ScheduleTags::trim)?.takeIf(String::isNotEmpty)
        mutable.update { it.copy(selectedTag = normalized) }
    }

    /** The switch moves at once; the write follows, and a failure puts back what the hub has. */
    fun toggle(id: String, enabled: Boolean) {
        val pending = PendingChange(++tokens, TaskChange.Toggle(id, enabled))
        mutable.update { it.copy(pending = it.pending + pending) }
        scope.launch {
            try {
                commit(pending.change).onFailure { error -> report(R.string.assistant_proactive_not_saved, error) }
            } finally {
                mutable.update { it.copy(pending = it.pending - pending) }
            }
        }
    }

    /** For the editor, which stays open until the hub has the change; the task as the hub has it (null once deleted). */
    suspend fun save(change: TaskChange): Result<ScheduledTask?> {
        val busy = "task:${change.id}"
        mutable.update { it.copy(busy = it.busy + busy) }
        try {
            return commit(change).onFailure { error -> report(if (change is TaskChange.Delete) R.string.assistant_proactive_not_deleted else R.string.assistant_proactive_not_saved, error) }
        } finally {
            mutable.update { it.copy(busy = it.busy - busy) }
        }
    }

    private fun put(task: ScheduledTask) = mutable.update { state ->
        val list = state.tasks.value.orEmpty()
        val next = if (list.any { it.id == task.id }) list.map { if (it.id == task.id) task else it } else list + task
        state.copy(tasks = state.tasks.copy(value = next))
    }

    private fun drop(id: String) = mutable.update { state ->
        state.copy(tasks = state.tasks.copy(value = state.tasks.value?.filterNot { it.id == id }))
    }

    /** One write under the lock; once started it is not cancelled halfway. */
    private suspend fun commit(change: TaskChange): Result<ScheduledTask?> = withContext(NonCancellable) {
        writes.withLock {
            val written: Result<ScheduledTask?> = attempt {
                when (change) {
                    is TaskChange.Add -> api.saveTask(ScheduledTask().applying(change.draft)).also(::put)
                    is TaskChange.Delete -> { api.deleteTask(change.id); drop(change.id); null }
                    is TaskChange.Toggle, is TaskChange.Edit -> {
                        // The latest the hub has (the page hears nothing of changes made elsewhere), so only this
                        // change is written over it; what the page loaded only when that read fails (quietly: the
                        // save that follows says how it went).
                        val latest = attempt { api.tasks() }.getOrNull()
                            ?.also { list -> mutable.update { it.copy(tasks = Loadable(list), readAt = clock()) } }
                        val base = (latest ?: mutable.value.tasks.value)?.firstOrNull { it.id == change.id } ?: throw TaskGoneException()
                        val next = if (change is TaskChange.Toggle) {
                            base.copy(
                                enabled = change.enabled,
                                push = null,
                                inbox = null,
                                executionMachineId = null,
                                launcher = null,
                                model = null,
                                effort = null,
                                cwd = null,
                                modelRevision = null,
                                freshEachRun = null,
                                stateText = null,
                                stateRevision = null,
                                tagsPatch = null,
                            )
                        } else (change as TaskChange.Edit).let { base.patched(it.from, it.to, it.stateRevision) }
                        api.saveTask(next).also(::put)
                    }
                }
            }
            if (written.isSuccess) return@withLock written
            // The answer may have been lost on the way back: believe a fresh read over the error.
            val fresh = readTasks()
            if (fresh != null && written.exceptionOrNull() !is TaskGoneException && change.satisfiedBy(fresh))
                Result.success(fresh.firstOrNull { it.id == change.id })
            else written
        }
    }

    suspend fun run(id: String): Result<SessionKey> {
        mutable.update { it.copy(busy = it.busy + "run:$id") }
        val result = try { attempt { api.runTask(id) } } finally { mutable.update { it.copy(busy = it.busy - "run:$id") } }
        result.onFailure { report(R.string.assistant_proactive_run_failed, it) }
        // A run, failed or not, changes the task's last run, its own conversation and the history (a one-off is done).
        scope.launch { loadTasks(); loadRuns() }
        return result
    }

    /** "Run now" from the page: the run goes on after the page is left, but only a page still collecting [runsToOpen] opens it. */
    fun runNow(id: String): Job = scope.launch { run(id).onSuccess { key -> started.tryEmit(key) } }

    /** "New chat next time": the hub forgets the task's own conversation, so the next run starts one. */
    suspend fun fresh(id: String): Result<ScheduledTask> {
        mutable.update { it.copy(busy = it.busy + "fresh:$id") }
        val result = try { attempt { api.freshTask(id) } } finally { mutable.update { it.copy(busy = it.busy - "fresh:$id") } }
        result.onSuccess { task ->
            put(task)
            tell(say.string(R.string.assistant_proactive_fresh_done))
        }.onFailure { report(R.string.assistant_proactive_not_saved, it) }
        return result
    }

    /** Skips or restores the next scheduled occurrence; guards against double-taps and reconciles with hub state. */
    suspend fun changeSkip(id: String, target: SkipNextTarget): Result<ScheduledTask> {
        val key = "skip:$id"
        if (key in mutable.value.busy) {
            return Result.failure(IllegalStateException("skip already in flight"))
        }
        val currentTarget = mutable.value.tasks.value?.firstOrNull { it.id == id }?.let(::skipNextTarget)
        if (currentTarget != target) {
            tell(say.string(R.string.assistant_proactive_skip_conflict))
            scope.launch { loadTasks() }
            return Result.failure(ScheduleSkipConflictException())
        }
        mutable.update { it.copy(busy = it.busy + key) }
        val result = try {
            withContext(NonCancellable) {
                writes.withLock {
                    attempt {
                        when (target) {
                            is SkipNextTarget.Skip -> api.skipNextTask(id, target.at)
                            is SkipNextTarget.Cancel -> api.clearSkipNextTask(id, target.at, target.token)
                        }
                    }
                }
            }
        } finally {
            mutable.update { it.copy(busy = it.busy - key) }
        }
        result.onSuccess { updated ->
            put(updated)
            tell(
                say.string(
                    when (target) {
                        is SkipNextTarget.Skip -> R.string.assistant_proactive_skip_done
                        is SkipNextTarget.Cancel -> R.string.assistant_proactive_cancel_skip_done
                    },
                ),
            )
        }.onFailure { error ->
            when (error) {
                is ScheduleSkipConflictException -> tell(say.string(R.string.assistant_proactive_skip_conflict))
                is ScheduleSkipUnsupportedException -> tell(say.string(R.string.assistant_proactive_skip_unsupported))
                else -> report(R.string.assistant_proactive_skip_failed, error)
            }
        }
        scope.launch { loadTasks() }
        return result
    }

    /** [what] is a sentence with the reason as `%1$s` ("Couldn't save: %1$s"). */
    private fun report(@StringRes what: Int, error: Throwable) {
        tell(say.string(what, failureReason(say, error)))
    }

    /** To the page when it is listening; otherwise (it was left while a write went on) to [unheard], not dropped. */
    private fun tell(message: String) {
        if (notices.subscriptionCount.value == 0 || !notices.tryEmit(message)) unheard(message)
    }
}

/**
 * Failures become results. Cancellation of the caller still propagates; the transport's own cancellation (the pairing
 * or route changed under a request) is a failure of this call, so the caller can clear its spinner and say so.
 */
internal suspend inline fun <T> attempt(block: () -> T): Result<T> = try {
    Result.success(block())
} catch (cancelled: CancellationException) {
    currentCoroutineContext().ensureActive()
    Result.failure(cancelled)
} catch (error: Exception) {
    Result.failure(error)
}
