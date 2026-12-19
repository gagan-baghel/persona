package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.injectedOf
import persona.core.domain.lines.ModelChanges
import persona.core.domain.tasks.BackgroundSummary
import persona.core.domain.tasks.SupervisionActivity
import persona.core.domain.tasks.SupervisionTask
import persona.core.domain.tasks.parseSupervisionPrompt
import persona.core.navigation.HubPage
import persona.core.navigation.TodoDetailRoute

private fun SupervisionActivity.originalText(): String =
    injectedOf(input)?.detail?.takeIf(String::isNotBlank) ?: input.text.orEmpty()

@Composable
internal fun SupervisionActivityHeader(
    activity: SupervisionActivity,
    summary: BackgroundSummary? = null,
    onToggle: () -> Unit,
) {
    val tasks = remember(activity.input) { parseSupervisionPrompt(activity.originalText()) }
    val title = when {
        tasks.isNullOrEmpty() -> summary?.text ?: stringResource(R.string.chat_supervision_activity_title)
        tasks.size > 1 -> pluralStringResource(R.plurals.chat_supervision_activity_tasks, tasks.size, tasks.size)
        else -> tasks.single().let { task ->
            if (task.signal == "review") stringResource(R.string.chat_supervision_activity_review, task.title)
            else task.title
        }
    }
    val name = stringResource(R.string.chat_supervision_activity_role)
    val status = stringResource(when {
        activity.live -> R.string.chat_supervision_activity_processing
        activity.failed -> R.string.chat_supervision_activity_stopped
        else -> R.string.chat_supervision_activity_handled
    })
    val model = activity.model?.let(ModelChanges::replyModelName)?.takeIf(String::isNotBlank)
    AssistantFoldLine(
        stringResource(R.string.chat_supervision_activity_label, name, title),
        activity.open,
        Modifier.heightIn(min = Tokens.MinTouch.android).testTag("supervision-activity-${activity.input.id}"),
        onToggle = onToggle,
        active = activity.live,
        supporting = if (model == null) status else stringResource(R.string.chat_supervision_activity_status_model, status, model),
    )
}

@Composable
internal fun SupervisionActivityInput(
    activity: SupervisionActivity,
    onToggle: () -> Unit,
    images: (@Composable () -> Unit)?,
) {
    Column(Modifier.fillMaxWidth()) {
        if (activity.promoted) SupervisionActivityHeader(activity, onToggle = onToggle)
        if (activity.open) SupervisionActivityDetails(activity, images)
    }
}

@Composable
private fun SupervisionActivityDetails(activity: SupervisionActivity, images: (@Composable () -> Unit)?) {
    val item = activity.input
    var whole by remember(item.id) { mutableStateOf<String?>(null) }
    val raw = whole ?: activity.originalText()
    val parsed = remember(raw, item.fullSize, whole) {
        if (item.fullSize == null || whole != null) parseSupervisionPrompt(raw) else null
    }
    val message = remember(raw, item.from) { messageModel(raw, item.from) }
    val uri = LocalUriHandler.current
    val appLink = LocalChatAppLinks.current
    val sourceId = activity.source.conversationId?.takeIf(String::isNotBlank)
    val host = LocalAssistantTaskHost.current
    val contexts = remember(message.contexts) {
        message.contexts.filterNot { it.kind == "message-source" || persona.core.domain.isRelaySourceContext(it) }
    }
    Column(
        Modifier.fillMaxWidth().padding(start = Tokens.Space.l, bottom = Tokens.Space.s)
            .testTag("supervision-activity-details-${item.id}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (parsed == null) {
            val text = message.plain.ifBlank { injectedOf(item)?.line.orEmpty() }
            if (text.isNotBlank()) ReplyMarkdown(keepLineBreaks(text), "supervision/${item.id}", ownReply = false, selectable = true)
        } else {
            SupervisionTasks(parsed, currentConversation = host?.conversation, id = item.id)
        }
        if (item.fullSize != null && whole == null) FullTextButton(item) { whole = it }
        if (sourceId != null && sourceId != host?.conversation && appLink != null) {
            JTextButton(stringResource(R.string.chat_supervision_source),
                { appLink(ChatAppLink.Page(HubPage.Conversation(sourceId, managerId = host?.manager))) },
                Modifier.heightIn(min = Tokens.MinTouch.android))
        }
        MessageForwardContexts(contexts, "source/${item.id}/contexts", uri::openUri, alignEnd = false)
        images?.invoke()
        if (message.images.isNotEmpty()) AttachedPhotoRow(message.images)
        AttachedFileCards(message.attached, alignEnd = false)
        FileChips(message.files, alignEnd = false)
    }
}

private val noSupervisionTodos = kotlinx.coroutines.flow.MutableStateFlow(emptyList<Todo>())

@Composable
private fun SupervisionTasks(tasks: List<SupervisionTask>, currentConversation: String?, id: String) {
    val host = LocalAssistantTaskHost.current
    val todos by (host?.tasks?.todos ?: noSupervisionTodos).collectAsStateWithLifecycle()
    val links = LocalChatAppLinks.current
    val uri = LocalUriHandler.current
    tasks.forEachIndexed { index, task ->
        val todo = todos.firstOrNull { it.id == task.id }
        val taskId = task.id
        val taskUrl = task.url
        val openTask: (() -> Unit)? = when {
            host != null && todo != null -> { { openTask(host, todo) } }
            taskUrl != null -> { { uri.openUri(taskUrl) } }
            links != null && taskId != null -> { { links(ChatAppLink.Page(HubPage.Screen(TodoDetailRoute(taskId)))) } }
            else -> null
        }
        val agent = remember(host, task, todo) { resolveSupervisionSession(host, task, todo) }
        val origin = task.origin?.takeUnless { it.id == currentConversation }
        val originUrl = origin?.url
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Text(task.title, style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
            Text(supervisionSignal(task), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                if (openTask != null) {
                    JTextButton(stringResource(R.string.chat_tasks_open_task), openTask, Modifier.heightIn(min = Tokens.MinTouch.android)
                        .testTag("supervision-task-$index"))
                }
                if (agent != null && host != null) {
                    JTextButton(stringResource(R.string.chat_supervision_open_session), { host.onOpen(agent) },
                        Modifier.heightIn(min = Tokens.MinTouch.android).testTag("supervision-session-$index"))
                }
                if (origin != null && (originUrl != null || links != null)) {
                    val label = origin.title?.trim()?.takeIf {
                        it.isNotEmpty() && it != origin.id && it != origin.id.take(8) &&
                            !it.equals("Agent System Context Initialization", ignoreCase = true)
                    }
                    JTextButton(label ?: stringResource(R.string.chat_supervision_source), {
                        if (originUrl != null) uri.openUri(originUrl)
                        else links?.invoke(ChatAppLink.Page(HubPage.Conversation(origin.id, managerId = host?.manager)))
                    }, Modifier.heightIn(min = Tokens.MinTouch.android))
                }
            }
            task.sections.forEachIndexed { sectionIndex, section ->
                if (sectionIndex > 0 || section.kind != SupervisionTask.SectionKind.Report) {
                    Text(stringResource(when (section.kind) {
                        SupervisionTask.SectionKind.Report -> R.string.chat_supervision_section_report
                        SupervisionTask.SectionKind.Latest -> R.string.chat_supervision_section_latest
                        SupervisionTask.SectionKind.Question -> R.string.chat_supervision_section_question
                        SupervisionTask.SectionKind.Evidence -> R.string.chat_supervision_section_evidence
                    }), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                }
                ReplyMarkdown(keepLineBreaks(section.text), "supervision/$id/$index/$sectionIndex", ownReply = false, selectable = true)
            }
        }
    }
}

private fun resolveSupervisionSession(host: AssistantTaskHost?, task: SupervisionTask, todo: Todo?): SessionKey? {
    if (host == null) return null
    val session = task.session ?: return null
    val machine = task.machine
    val machines = host.machines.filter { machine == it.id || machine == it.name || machine == it.displayName }
    val candidates = (todo?.agents.orEmpty().map { it.key } + host.sessions.map { it.key })
        .filter { it.sessionId == session || session.length >= 8 && it.sessionId.startsWith(session) }
        .filter { machines.isEmpty() || machines.any { machine -> machine.id == it.machineId } }
        .distinct()
    return candidates.singleOrNull()
        ?: machines.singleOrNull()?.let { SessionKey(it.id, session) }?.takeIf { candidates.isEmpty() }
}

@Composable
private fun supervisionSignal(task: SupervisionTask): String {
    val estimate = task.estimatedMinutes
    if (estimate != null) return stringResource(R.string.chat_supervision_estimate_due_minutes, estimate)
    return stringResource(when (task.signal) {
        "all_stopped" -> R.string.chat_supervision_signal_all_stopped
        "ask" -> R.string.chat_supervision_signal_ask
        "check" -> R.string.chat_supervision_signal_check
        "decision_reply" -> R.string.chat_supervision_signal_decision_reply
        "estimate_due" -> R.string.chat_supervision_signal_estimate_due
        "failed" -> R.string.chat_supervision_signal_failed
        "idle" -> R.string.chat_supervision_signal_idle
        "inbox" -> R.string.chat_supervision_signal_inbox
        "interrupted" -> R.string.chat_supervision_signal_interrupted
        "needs_you" -> R.string.chat_supervision_signal_needs_you
        "no_progress" -> R.string.chat_supervision_signal_no_progress
        "orphaned" -> R.string.chat_supervision_signal_orphaned
        "overdue" -> R.string.chat_supervision_signal_overdue
        "park_decided" -> R.string.chat_supervision_signal_park_decided
        "parked_due" -> R.string.chat_supervision_signal_parked_due
        "parked_summary" -> R.string.chat_supervision_signal_parked_summary
        "pr_conflict" -> R.string.chat_supervision_signal_pr_conflict
        "pr_event" -> R.string.chat_supervision_signal_pr_event
        "pr_merged" -> R.string.chat_supervision_signal_pr_merged
        "report" -> R.string.chat_supervision_signal_report
        "review" -> R.string.chat_supervision_signal_review
        "review_nudge" -> R.string.chat_supervision_signal_review_nudge
        "stalled" -> R.string.chat_supervision_signal_stalled
        "started" -> R.string.chat_supervision_signal_started
        "stuck" -> R.string.chat_supervision_signal_stuck
        "timed_out" -> R.string.chat_supervision_signal_timed_out
        "todo_ready" -> R.string.chat_supervision_signal_todo_ready
        "unjudged" -> R.string.chat_supervision_signal_unjudged
        else -> R.string.chat_supervision_signal_unknown
    })
}
