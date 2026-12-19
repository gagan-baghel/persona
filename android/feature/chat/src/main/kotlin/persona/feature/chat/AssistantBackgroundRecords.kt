package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import coil3.ImageLoader
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.FeedItem
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.designsystem.DayLine
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.domain.lines.ChatLine
import persona.core.domain.tasks.AssistantExtra
import persona.core.domain.tasks.AssistantLines
import persona.core.domain.tasks.interrupting

/** Explicit inspection uses the original renderer, including nested work and lazy server-fold loading. */
@Composable
internal fun AssistantBackgroundRecords(
    lines: List<ChatLine>, session: SessionKey, loader: ImageLoader,
    onToggle: (String) -> Unit, onFold: (Item) -> Unit,
    folding: Set<String>, foldErrors: Map<String, String>, onFullText: (Item) -> Unit,
    onDismiss: () -> Unit,
    hideTaskPrompts: Boolean = false,
    zone: ZoneId = ZoneId.systemDefault(),
) {
    val taskHost = LocalAssistantTaskHost.current
    val todos by (taskHost?.tasks?.todos ?: remember { MutableStateFlow(emptyList()) }).collectAsStateWithLifecycle()
    val plans by (taskHost?.tasks?.plans ?: remember { MutableStateFlow(emptyMap()) }).collectAsStateWithLifecycle()
    val todosById = remember(todos) { todos.associateBy { it.id } }
    val machineName: (String) -> String = remember(taskHost) { { id -> taskHost?.machineName(id) ?: id } }
    val displayLines = remember(lines) { uniqueBackgroundDisplayLines(lines) }
    JSheet(onDismiss = onDismiss, title = stringResource(R.string.chat_assistant_background_records)) {
        LazyColumn(contentPadding = PaddingValues(Tokens.Space.m), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            items(displayLines, key = { it.first }) { (_, line) ->
                when (val extra = (line as? ChatLine.Extra)?.payload) {
                    is AssistantExtra.Day -> DayLine(extra.date)
                    is AssistantExtra.Feed -> {
                        // Task events are immutable audit data here, never a second actionable task card.
                        BackgroundAuditCard(extra.item, plans, todosById, machineName, zone)
                    }
                    else -> {
                        ChatLineContent(line, session, loader, null, onToggle, onFold, folding, foldErrors,
                            onFullText = onFullText, hideTaskPrompts = hideTaskPrompts)
                        if (line is ChatLine.Work && line.open) line.steps.forEachIndexed { index, step ->
                            ChatLineContent(ChatLine.Step(line.id, step, index == 0), session, loader, null,
                                onToggle, onFold, folding, foldErrors, onFullText = onFullText,
                                workRunning = line.live, lastWorkStep = index == line.steps.lastIndex, showToolViews = false)
                        }
                    }
                }
            }
        }
    }
}

private val AuditTimeFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("HH:mm", Locale.ROOT)

internal fun uniqueBackgroundDisplayLines(lines: List<ChatLine>): List<Pair<String, ChatLine>> {
    val seen = HashMap<String, Int>(lines.size)
    return lines.asSequence()
        .filterNot { it is ChatLine.Step || it is ChatLine.End }
        .map { line ->
            val count = seen.merge(line.id, 1, Int::plus) ?: 1
            val key = if (count == 1) line.id else "${line.id}#$count"
            key to line
        }
        .toList()
}

internal fun formatAuditTime(iso: String?, zone: ZoneId): String? =
    AssistantLines.time(iso)?.atZone(zone)?.format(AuditTimeFormatter)

internal fun fallbackAuditSummary(item: FeedItem): List<String> {
    val obj = item.body as? JsonObject ?: return emptyList()
    return listOf("title", "summary", "text", "message", "reason", "status", "state")
        .mapNotNull { key ->
            (obj[key] as? JsonPrimitive)
                ?.takeIf { it.isString }
                ?.contentOrNull
                ?.trim()
                ?.takeIf { it.isNotEmpty() }
        }
        .distinct()
        .take(3)
}

private data class AuditTag(val label: String, val tone: Tone = Tone.Neutral, val status: Status? = null)

@Composable
private fun BackgroundAuditCard(
    item: FeedItem,
    plans: Map<String, TaskPlan>,
    todosById: Map<String, Todo>,
    machineName: (String) -> String,
    zone: ZoneId,
) {
    when (item.kind) {
        "plan" -> PlanAuditCard(item, plans, machineName, zone)
        "task" -> TaskAuditCard(item, todosById, zone)
        "notice" -> NoticeAuditCard(item, zone)
        "message" -> MessageAuditCard(item, zone)
        "routed" -> RoutedAuditCard(item, todosById, zone)
        else -> FallbackAuditCard(item, zone)
    }
}

@Composable
private fun AuditCardShell(
    itemId: String,
    icon: PhIcon,
    iconTint: Color,
    title: String,
    timeText: String?,
    statusTag: AuditTag? = null,
    body: @Composable (() -> Unit)? = null,
) {
    JCard(Modifier.testTag("background-audit-card-$itemId"), padding = Tokens.Space.l) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth().semantics(mergeDescendants = true) {},
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Row(
                    Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JIcon(icon, decorative = true, size = Tokens.Size.badge, tint = iconTint)
                    Text(
                        title,
                        Modifier.weight(1f, fill = false),
                        style = PersonaTheme.type.bodyStrong,
                        color = PersonaTheme.palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    statusTag?.let { tag ->
                        if (tag.status != null) JTag(tag.label, status = tag.status)
                        else JTag(tag.label, tone = tag.tone)
                    }
                }
                timeText?.let {
                    Text(it, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3, maxLines = 1)
                }
            }
            body?.invoke()
        }
    }
}

@Composable
private fun PlanAuditCard(
    item: FeedItem,
    plans: Map<String, TaskPlan>,
    machineName: (String) -> String,
    zone: ZoneId,
) {
    val palette = PersonaTheme.palette
    val plan = remember(item, plans) { item.plan ?: item.ref?.let(plans::get) }
    val statusTag = when (plan?.state) {
        "started" -> AuditTag(stringResource(R.string.chat_audit_plan_started), tone = Tone.Positive)
        "open" -> AuditTag(stringResource(R.string.chat_audit_plan_open), tone = Tone.Caution)
        "dismissed" -> AuditTag(stringResource(R.string.chat_audit_plan_dismissed))
        else -> null
    }
    AuditCardShell(
        itemId = item.id,
        icon = PersonaIcons.taskPlan,
        iconTint = palette.accent,
        title = stringResource(R.string.chat_audit_kind_plan),
        timeText = formatAuditTime(item.at ?: plan?.createdAt, zone),
        statusTag = statusTag,
        body = if (plan != null && plan.tasks.isNotEmpty()) {
            {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Text(
                        pluralStringResource(R.plurals.chat_audit_plan_task_count, plan.tasks.size, plan.tasks.size),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                    )
                    HorizontalDivider(color = palette.line)
                    plan.tasks.forEachIndexed { index, task ->
                        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                            val rawTitle = task.title.trim().ifEmpty { stringResource(R.string.chat_audit_untitled_task) }
                            val label = if (plan.tasks.size > 1) "${index + 1}. $rawTitle" else rawTitle
                            Text(
                                label,
                                style = PersonaTheme.type.callout,
                                color = palette.ink,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                            val targetMachine = task.machine.trim().takeIf(String::isNotEmpty)?.let(machineName)
                            val readOnly = task.readonly == true
                            if (targetMachine != null || readOnly) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                                ) {
                                    if (targetMachine != null) {
                                        JIcon(PersonaIcons.laptop, decorative = true, size = Tokens.Size.markS, tint = palette.ink3)
                                        Text(
                                            targetMachine,
                                            Modifier.weight(1f, fill = false),
                                            style = PersonaTheme.type.caption,
                                            color = palette.ink2,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    if (readOnly) {
                                        JTag(stringResource(R.string.chat_audit_read_only))
                                    }
                                }
                            }
                            task.error?.trim()?.takeIf(String::isNotEmpty)?.let { reason ->
                                Text(
                                    stringResource(R.string.chat_tasks_now_failed, reason),
                                    style = PersonaTheme.type.caption,
                                    color = palette.danger.text,
                                    maxLines = 3,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
            }
        } else null,
    )
}

@Composable
private fun TaskAuditCard(item: FeedItem, todosById: Map<String, Todo>, zone: ZoneId) {
    val palette = PersonaTheme.palette
    val wake = item.field("wake")?.trim()
    val reason = item.field("reason")?.trim()
    val statusTag = when {
        reason == "handover" -> AuditTag(stringResource(R.string.chat_audit_task_handover))
        wake == "active" -> AuditTag(stringResource(R.string.chat_handoff_wake_active), status = Status.Working)
        wake == "resumed" -> AuditTag(stringResource(R.string.chat_handoff_wake_resumed), tone = Tone.Positive)
        else -> AuditTag(stringResource(R.string.chat_audit_task_new))
    }
    val taskTitle = item.field("title")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.ref?.let { todosById[it]?.title?.trim()?.takeIf(String::isNotEmpty) }
    val fallbackRef = item.ref?.trim()?.takeIf(String::isNotEmpty)
    AuditCardShell(
        itemId = item.id,
        icon = PersonaIcons.backgroundTask,
        iconTint = palette.ink2,
        title = stringResource(R.string.chat_audit_kind_task),
        timeText = formatAuditTime(item.at, zone),
        statusTag = statusTag,
        body = when {
            taskTitle != null -> {
                {
                    Text(
                        taskTitle,
                        style = PersonaTheme.type.callout,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            fallbackRef != null -> {
                {
                    Text(
                        fallbackRef,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            else -> null
        },
    )
}

@Composable
private fun NoticeAuditCard(item: FeedItem, zone: ZoneId) {
    val palette = PersonaTheme.palette
    val text = item.field("text")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("summary")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("title")?.trim()?.takeIf(String::isNotEmpty)
    AuditCardShell(
        itemId = item.id,
        icon = PersonaIcons.info,
        iconTint = palette.ink2,
        title = stringResource(R.string.chat_audit_kind_notice),
        timeText = formatAuditTime(item.at, zone),
        body = text?.let { bodyText ->
            {
                Text(
                    bodyText,
                    style = PersonaTheme.type.callout,
                    color = palette.ink,
                    maxLines = 4,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        },
    )
}

@Composable
private fun MessageAuditCard(item: FeedItem, zone: ZoneId) {
    val palette = PersonaTheme.palette
    val statusTag = when {
        item.sent != null -> AuditTag(stringResource(R.string.chat_audit_message_sent), tone = Tone.Positive)
        item.filedAt != null -> AuditTag(stringResource(R.string.chat_audit_message_filed))
        item.dismissedAt != null -> AuditTag(stringResource(R.string.chat_audit_message_dismissed))
        else -> AuditTag(stringResource(R.string.chat_audit_message_draft))
    }
    val context = listOfNotNull(item.field("sender"), item.field("chat"))
        .map(String::trim)
        .filter(String::isNotEmpty)
        .joinToString(" · ")
    val summary = item.sent?.text?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("draft")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("text")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("summary")?.trim()?.takeIf(String::isNotEmpty)
    AuditCardShell(
        itemId = item.id,
        icon = if (item.field("source") == "mail") PersonaIcons.mail else PersonaIcons.message,
        iconTint = palette.ink2,
        title = stringResource(R.string.chat_audit_kind_message),
        timeText = formatAuditTime(item.at, zone),
        statusTag = statusTag,
        body = if (context.isNotEmpty() || summary != null) {
            {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    if (context.isNotEmpty()) {
                        Text(
                            context,
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (summary != null) {
                        Text(
                            summary,
                            style = PersonaTheme.type.callout,
                            color = palette.ink,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        } else null,
    )
}

@Composable
private fun RoutedAuditCard(item: FeedItem, todosById: Map<String, Todo>, zone: ZoneId) {
    val palette = PersonaTheme.palette
    val statusTag = if (item.interrupting) {
        AuditTag(stringResource(R.string.chat_exchange_interrupted), tone = Tone.Caution)
    } else null
    val targetTitle = item.ref?.let { todosById[it]?.title?.trim()?.takeIf(String::isNotEmpty) }
        ?: item.field("title")?.trim()?.takeIf(String::isNotEmpty)
    val summary = (if (item.relayedAnswer) item.relayedAnswerSummary() else null)
        ?: item.field("text")?.trim()?.takeIf(String::isNotEmpty)
        ?: item.field("summary")?.trim()?.takeIf(String::isNotEmpty)
    AuditCardShell(
        itemId = item.id,
        icon = PersonaIcons.forwardMessage,
        iconTint = palette.ink2,
        title = stringResource(R.string.chat_audit_kind_routed),
        timeText = formatAuditTime(item.at, zone),
        statusTag = statusTag,
        body = if (targetTitle != null || summary != null) {
            {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    if (targetTitle != null) {
                        Text(
                            targetTitle,
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (summary != null) {
                        Text(
                            summary,
                            style = PersonaTheme.type.callout,
                            color = palette.ink,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        } else null,
    )
}

@Composable
private fun FallbackAuditCard(item: FeedItem, zone: ZoneId) {
    val palette = PersonaTheme.palette
    val kindTag = item.kind.trim().takeIf { it.isNotEmpty() && it != "unknown" }?.let(::AuditTag)
    val lines = remember(item) { fallbackAuditSummary(item) }
    AuditCardShell(
        itemId = item.id,
        icon = PersonaIcons.info,
        iconTint = palette.ink3,
        title = stringResource(R.string.chat_audit_kind_event),
        timeText = formatAuditTime(item.at, zone),
        statusTag = kindTag,
        body = if (lines.isNotEmpty()) {
            {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    lines.forEachIndexed { index, text ->
                        Text(
                            text,
                            style = if (index == 0) PersonaTheme.type.callout else PersonaTheme.type.caption,
                            color = if (index == 0) palette.ink else palette.ink2,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        } else null,
    )
}
