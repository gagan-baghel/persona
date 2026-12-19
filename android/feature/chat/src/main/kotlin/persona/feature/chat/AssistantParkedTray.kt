package persona.feature.chat

import android.content.res.Resources
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.indication
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Constraints
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.net.URI
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import kotlin.math.abs
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.Todo
import persona.core.contracts.api.TaskWatchUnsupportedException
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchObservation
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger
import persona.core.contracts.parseTime
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCodeBlock
import persona.core.designsystem.JDivider
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.naturalWaitBlockerSummary
import persona.core.designsystem.naturalWaitKindLabel
import persona.core.designsystem.naturalWaitSummary
import persona.core.designsystem.operationFeedback
import persona.core.domain.tasks.ParkedTaskGroup
import persona.core.domain.tasks.RunningEntry
import persona.core.domain.tasks.TasksStore
import persona.core.domain.tasks.groupParkedTasks
import persona.core.domain.tasks.openMergePRs
import persona.core.domain.tasks.parkedWaitStartMs
import persona.core.domain.tasks.parseAndFormatWaitDateTarget

private const val ParkedWaitSeparator = " · "

@Stable
internal class ParkedTrayUiState {
    var expandedSubtaskGroupIds by mutableStateOf(emptySet<String>())
        private set
    var expandedWaitDetailIds by mutableStateOf(emptySet<String>())
        private set
    var expandedWatchCommandIds by mutableStateOf(emptySet<String>())
        private set

    fun toggleSubtasks(todoId: String) {
        expandedSubtaskGroupIds = if (todoId in expandedSubtaskGroupIds) {
            expandedSubtaskGroupIds - todoId
        } else {
            expandedSubtaskGroupIds + todoId
        }
    }

    fun toggleWaitDetails(todoId: String) {
        expandedWaitDetailIds = if (todoId in expandedWaitDetailIds) {
            expandedWaitDetailIds - todoId
        } else {
            expandedWaitDetailIds + todoId
        }
    }

    fun toggleWatchCommand(todoId: String) {
        expandedWatchCommandIds = if (todoId in expandedWatchCommandIds) {
            expandedWatchCommandIds - todoId
        } else {
            expandedWatchCommandIds + todoId
        }
    }
}

internal fun LazyListScope.parkedTrayItems(
    parked: List<RunningEntry>,
    allTodos: List<Todo>,
    nowMs: Long,
    host: AssistantTaskHost,
    uiState: ParkedTrayUiState,
) {
    if (parked.isEmpty()) {
        item(key = "parked:empty") {
            JEmptyState(
                stringResource(R.string.chat_tray_parked_empty),
                "",
                icon = PersonaIcons.backgroundWaiting,
            )
        }
        return
    }
    val groups = groupParkedTasks(parked, allTodos, nowMs)
    val todoById = allTodos.associateBy { it.id }
    items(groups, key = { "parked:${it.item.key}" }) { group ->
        val parentId = group.item.todo.id
        ParkedTaskGroupCard(
            group = group,
            todoById = todoById,
            nowMs = nowMs,
            host = host,
            subtasksExpanded = parentId in uiState.expandedSubtaskGroupIds,
            onToggleSubtasks = { uiState.toggleSubtasks(parentId) },
            expandedWaitDetailIds = uiState.expandedWaitDetailIds,
            onToggleWaitDetails = uiState::toggleWaitDetails,
            expandedWatchCommandIds = uiState.expandedWatchCommandIds,
            onToggleWatchCommand = uiState::toggleWatchCommand,
        )
    }
}

@Composable
private fun ParkedTaskGroupCard(
    group: ParkedTaskGroup,
    todoById: Map<String, Todo>,
    nowMs: Long,
    host: AssistantTaskHost,
    subtasksExpanded: Boolean,
    onToggleSubtasks: () -> Unit,
    expandedWaitDetailIds: Set<String>,
    onToggleWaitDetails: (String) -> Unit,
    expandedWatchCommandIds: Set<String>,
    onToggleWatchCommand: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val parentTodo = group.item.todo
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("assistant-parked-group-${parentTodo.id}"),
    ) {
        ParkedTaskRow(
            todo = parentTodo,
            todoById = todoById,
            nowMs = nowMs,
            host = host,
            subtaskCount = group.subtasks.size,
            subtasksExpanded = subtasksExpanded,
            onToggleSubtasks = if (group.subtasks.isNotEmpty()) onToggleSubtasks else null,
            waitDetailsExpanded = parentTodo.id in expandedWaitDetailIds,
            onToggleWaitDetails = { onToggleWaitDetails(parentTodo.id) },
            watchCommandExpanded = parentTodo.id in expandedWatchCommandIds,
            onToggleWatchCommand = { onToggleWatchCommand(parentTodo.id) },
        )
        if (subtasksExpanded && group.subtasks.isNotEmpty()) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(if (palette.dark) palette.sunken.copy(alpha = 0.45f) else palette.sunken)
                    .padding(start = Tokens.Space.l)
                    .testTag("assistant-parked-subtasks-${parentTodo.id}"),
            ) {
                for (child in group.subtasks) {
                    JDivider(Modifier.padding(horizontal = Tokens.Space.m))
                    ParkedTaskRow(
                        todo = child.todo,
                        todoById = todoById,
                        nowMs = nowMs,
                        host = host,
                        subtaskCount = 0,
                        subtasksExpanded = false,
                        onToggleSubtasks = null,
                        waitDetailsExpanded = child.todo.id in expandedWaitDetailIds,
                        onToggleWaitDetails = { onToggleWaitDetails(child.todo.id) },
                        watchCommandExpanded = child.todo.id in expandedWatchCommandIds,
                        onToggleWatchCommand = { onToggleWatchCommand(child.todo.id) },
                    )
                }
            }
        }
        JDivider(Modifier.padding(horizontal = Tokens.Space.m))
    }
}

@Composable
private fun ParkedTaskRow(
    todo: Todo,
    todoById: Map<String, Todo>,
    nowMs: Long,
    host: AssistantTaskHost,
    subtaskCount: Int,
    subtasksExpanded: Boolean,
    onToggleSubtasks: (() -> Unit)?,
    waitDetailsExpanded: Boolean,
    onToggleWaitDetails: () -> Unit,
    watchCommandExpanded: Boolean,
    onToggleWatchCommand: () -> Unit,
) {
    val nowInstant = Instant.ofEpochMilli(nowMs)
    val zone = ZoneId.systemDefault()
    val locale = LocalConfiguration.current.locales[0]
    val wait = todo.wait
    val openPrs = if (wait == null) todo.openMergePRs(nowMs) else emptyList()
    val isPr = wait?.kind == TodoWaitKind.PrMerge || wait?.kind == TodoWaitKind.MergeReview || openPrs.isNotEmpty()
    val prReference = wait?.url?.takeIf { trayPullRequestNumber(it) != null }
        ?: openPrs.firstOrNull()?.url?.takeIf { trayPullRequestNumber(it) != null }
        ?: todo.prUrl?.takeIf { trayPullRequestNumber(it) != null }
    val prNumber = prReference?.let(::trayPullRequestNumber)
    val untilInstant = parseTime(wait?.until)
    val overdue = untilInstant != null && !untilInstant.isAfter(nowInstant)
    val summaryText = parkedWaitSummaryText(todo, wait, prNumber, nowInstant, zone, locale)
    val ageText = parkedWaitStartMs(todo, nowMs)?.let { startMs ->
        formatParkedWaitAge(startMs, nowMs)
    }
    val hasDetails = hasParkedWaitDetails(wait, summaryText)
    val onOpenTask = { openTask(host, todo) }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("assistant-parked-row-${todo.id}")
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        ParkedTaskTitleRow(
            todo = todo,
            isPr = isPr,
            prNumber = prNumber,
            overdue = overdue,
            subtaskCount = subtaskCount,
            subtasksExpanded = subtasksExpanded,
            onOpenTask = onOpenTask,
            onToggleSubtasks = onToggleSubtasks,
        )
        ParkedTaskSummaryRow(
            todoId = todo.id,
            summaryText = summaryText,
            ageText = ageText,
            overdue = overdue,
            hasDetails = hasDetails,
            waitDetailsExpanded = waitDetailsExpanded,
            onOpenTask = onOpenTask,
            onToggleWaitDetails = onToggleWaitDetails,
        )
        if (waitDetailsExpanded && wait != null && hasDetails) {
            ParkedWaitDetailsBlock(
                todo = todo,
                wait = wait,
                summaryText = summaryText,
                todoById = todoById,
                nowInstant = nowInstant,
                zone = zone,
                locale = locale,
                host = host,
                watchCommandExpanded = watchCommandExpanded,
                onToggleWatchCommand = onToggleWatchCommand,
            )
        }
    }
}

@Composable
private fun ParkedTaskTitleRow(
    todo: Todo,
    isPr: Boolean,
    prNumber: String?,
    overdue: Boolean,
    subtaskCount: Int,
    subtasksExpanded: Boolean,
    onOpenTask: () -> Unit,
    onToggleSubtasks: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier
                .weight(1f)
                .clip(PersonaTheme.shapes.controlShape)
                .clickable(role = Role.Button, onClick = onOpenTask)
                .padding(vertical = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Box(Modifier.size(Tokens.Size.iconXS), contentAlignment = Alignment.Center) {
                JIcon(
                    if (isPr) PersonaIcons.gitBranch else PersonaIcons.backgroundWaiting,
                    decorative = true,
                    size = Tokens.Size.markS,
                    tint = if (overdue) palette.cautionText else palette.ink3,
                )
            }
            Text(
                text = todo.title,
                modifier = Modifier.weight(1f, fill = false),
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (prNumber != null) {
                Text(
                    text = stringResource(R.string.chat_tray_pr_number, prNumber),
                    modifier = Modifier.testTag("assistant-parked-pr-${todo.id}"),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    softWrap = false,
                )
            }
        }
        if (subtaskCount > 0 && onToggleSubtasks != null) {
            ParkedSubtasksToggleChip(
                todoId = todo.id,
                subtaskCount = subtaskCount,
                expanded = subtasksExpanded,
                onClick = onToggleSubtasks,
            )
        }
    }
}

@Composable
private fun ParkedTaskSummaryRow(
    todoId: String,
    summaryText: String,
    ageText: String?,
    overdue: Boolean,
    hasDetails: Boolean,
    waitDetailsExpanded: Boolean,
    onOpenTask: () -> Unit,
    onToggleWaitDetails: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val suffixParts = buildList {
        if (ageText != null) add(ageText)
        if (overdue) add(stringResource(R.string.chat_tray_parked_follow_up_due))
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = Tokens.Size.wellXS),
        verticalAlignment = if (waitDetailsExpanded) Alignment.Top else Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (waitDetailsExpanded) {
            val suffixColor = if (overdue) palette.cautionText else palette.ink3
            val expandedText = buildAnnotatedString {
                append(summaryText)
                if (suffixParts.isNotEmpty()) {
                    withStyle(SpanStyle(color = suffixColor)) {
                        append(ParkedWaitSeparator)
                        append(suffixParts.joinToString(ParkedWaitSeparator))
                    }
                }
            }
            Text(
                text = expandedText,
                modifier = Modifier
                    .weight(1f)
                    .clip(PersonaTheme.shapes.controlShape)
                    .clickable(role = Role.Button, onClick = onOpenTask)
                    .padding(vertical = Tokens.Space.xxs)
                    .testTag("assistant-parked-summary-$todoId"),
                style = PersonaTheme.type.caption,
                color = if (overdue) palette.cautionText else palette.ink2,
                maxLines = 4,
                overflow = TextOverflow.Ellipsis,
            )
        } else {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .clip(PersonaTheme.shapes.controlShape)
                    .clickable(role = Role.Button, onClick = onOpenTask)
                    .padding(vertical = Tokens.Space.xxs)
                    .testTag("assistant-parked-summary-$todoId"),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = summaryText,
                    modifier = Modifier.weight(1f, fill = false),
                    style = PersonaTheme.type.caption,
                    color = if (overdue) palette.cautionText else palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (suffixParts.isNotEmpty()) {
                    Text(
                        text = ParkedWaitSeparator + suffixParts.joinToString(ParkedWaitSeparator),
                        modifier = Modifier.testTag("assistant-parked-age-$todoId"),
                        style = PersonaTheme.type.caption,
                        color = if (overdue) palette.cautionText else palette.ink3,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        }
        if (hasDetails) {
            ParkedWaitDetailsToggle(
                todoId = todoId,
                expanded = waitDetailsExpanded,
                onClick = onToggleWaitDetails,
            )
        }
    }
}

@Composable
private fun ParkedSubtasksToggleChip(
    todoId: String,
    subtaskCount: Int,
    expanded: Boolean,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val stateDesc = stringResource(if (expanded) R.string.chat_tray_expanded else R.string.chat_tray_collapsed)
    val shape = RoundedCornerShape(PersonaTheme.shapes.chip)
    val interactionSource = remember { MutableInteractionSource() }
    Box(
        modifier = Modifier
            .heightIn(min = Tokens.MinTouch.android)
            .clickable(
                interactionSource = interactionSource,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { stateDescription = stateDesc }
            .testTag("assistant-parked-subtasks-toggle-$todoId"),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            modifier = Modifier
                .clip(shape)
                .background(palette.sunken)
                .indication(interactionSource, LocalIndication.current)
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = pluralStringResource(R.plurals.chat_tray_parked_subtasks, subtaskCount, subtaskCount),
                style = PersonaTheme.type.micro.copy(fontWeight = FontWeight.Medium),
                color = palette.ink2,
                maxLines = 1,
                softWrap = false,
            )
            JIcon(
                if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                null,
                size = Tokens.Size.markXS,
                tint = palette.ink3,
            )
        }
    }
}

@Composable
private fun ParkedWaitDetailsToggle(
    todoId: String,
    expanded: Boolean,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val stateDesc = stringResource(if (expanded) R.string.chat_tray_expanded else R.string.chat_tray_collapsed)
    val interactionSource = remember { MutableInteractionSource() }
    Box(
        modifier = Modifier
            .heightIn(min = Tokens.Size.wellXS + Tokens.Space.xs)
            .clickable(
                interactionSource = interactionSource,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { stateDescription = stateDesc }
            .testTag("assistant-parked-wait-toggle-$todoId"),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            modifier = Modifier
                .clip(PersonaTheme.shapes.controlShape)
                .indication(interactionSource, LocalIndication.current)
                .padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = stringResource(if (expanded) R.string.chat_tray_parked_hide_details else R.string.chat_tray_parked_details),
                style = PersonaTheme.type.micro,
                color = palette.ink3,
                maxLines = 1,
                softWrap = false,
            )
            JIcon(
                if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                null,
                size = Tokens.Size.markXS,
                tint = palette.ink3,
            )
        }
    }
}

@Composable
private fun ParkedWaitDetailsBlock(
    todo: Todo,
    wait: TodoWait,
    summaryText: String,
    todoById: Map<String, Todo>,
    nowInstant: Instant,
    zone: ZoneId,
    locale: Locale,
    host: AssistantTaskHost,
    watchCommandExpanded: Boolean,
    onToggleWatchCommand: () -> Unit,
) {
    val todoId = todo.id
    val palette = PersonaTheme.palette
    val links = LocalUriHandler.current
    val blockers = naturalWaitBlockerSummary(wait.prBlockers)
    val wakeAt = wait.wakeAt?.trim()?.takeIf(String::isNotEmpty)?.let { raw ->
        parseAndFormatWaitDateTarget(raw, nowInstant, zone, locale) ?: raw
    }
    val wakeAtInstant = parseTime(wait.wakeAt)
    val untilInstant = parseTime(wait.until)
    val untilDistinct = untilInstant != null && (wakeAtInstant == null || abs(untilInstant.epochSecond - wakeAtInstant.epochSecond) >= 1)
    val untilText = if (untilDistinct) {
        wait.until?.trim()?.takeIf(String::isNotEmpty)?.let { raw ->
            parseAndFormatWaitDateTarget(raw, nowInstant, zone, locale) ?: raw
        }
    } else null
    val untilDue = untilInstant != null && !untilInstant.isAfter(nowInstant)
    val contact = wait.contact
    val contactUrl = safeHttpUrl(contact?.url)
    val sourceUrl = safeHttpUrl(wait.url)?.takeUnless { it == contactUrl }
    val isPr = wait.kind == TodoWaitKind.PrMerge || wait.kind == TodoWaitKind.MergeReview
    val reason = wait.reason?.trim()?.takeIf { it.isNotEmpty() && it != summaryText }
    val wakeCondition = wait.wakeCondition?.trim()?.takeIf(String::isNotEmpty)
    val step = wait.step?.trim()?.takeIf(String::isNotEmpty)
    val handoffId = wait.handoffTodoId?.raw?.trim()?.takeIf(String::isNotEmpty)
    val handoffTodo = handoffId?.let { todoById[it] }
    val watch = wait.watch
    val watchCondition = watch?.let { parkedWatchConditionText(it) }
    val displayWake = wakeCondition ?: watchCondition

    val detailsFill = if (palette.dark) palette.sunken.copy(alpha = 0.55f) else palette.sunken
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = Tokens.Size.wellXS, top = Tokens.Space.xxs, bottom = Tokens.Space.xxs)
            .clip(PersonaTheme.shapes.controlShape)
            .background(detailsFill)
            .height(IntrinsicSize.Min)
            .testTag("assistant-parked-wait-details-$todoId"),
    ) {
        Box(
            modifier = Modifier
                .width(Tokens.Size.bar)
                .fillMaxHeight()
                .background(palette.line),
        )
        Column(
            modifier = Modifier
                .weight(1f)
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            step?.let {
                Text(
                    text = stringResource(R.string.chat_tray_parked_from_step, it),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
            blockers?.let {
                Text(
                    text = it,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            displayWake?.let {
                Text(
                    text = stringResource(R.string.chat_tray_parked_wake_when, it),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            wakeAt?.let {
                val resId = if (wait.kind == TodoWaitKind.UsageLimit) R.string.chat_tray_parked_resets else R.string.chat_tray_parked_recheck
                Text(
                    text = stringResource(resId, it),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            reason?.let {
                Text(
                    text = it,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            untilText?.let {
                Text(
                    text = stringResource(if (untilDue) R.string.chat_tray_parked_check_in_due else R.string.chat_tray_parked_deadline, it),
                    style = PersonaTheme.type.caption,
                    color = if (untilDue) palette.cautionText else palette.ink3,
                )
            }
            watch?.let { w ->
                ParkedWatchSection(
                    todo = todo,
                    watch = w,
                    watchCondition = watchCondition,
                    nowInstant = nowInstant,
                    zone = zone,
                    locale = locale,
                    host = host,
                    commandExpanded = watchCommandExpanded,
                    onToggleCommand = onToggleWatchCommand,
                )
            }
            contact?.channel?.trim()?.takeIf(String::isNotEmpty)?.let { channel ->
                val sentTime = contact.sentAt?.trim()?.takeIf(String::isNotEmpty)?.let { raw ->
                    parseAndFormatWaitDateTarget(raw, nowInstant, zone, locale) ?: raw
                }
                val meta = listOfNotNull(contact.sender?.trim()?.takeIf(String::isNotEmpty), sentTime)
                    .joinToString(ParkedWaitSeparator)
                Text(
                    text = if (meta.isEmpty()) stringResource(R.string.chat_tray_parked_sent_via, channel)
                    else stringResource(R.string.chat_tray_parked_sent_via_meta, channel, meta),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
                contact.request?.trim()?.takeIf(String::isNotEmpty)?.let { req ->
                    Text(
                        text = req,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
                contactUrl?.let { url ->
                    JTextButton(
                        stringResource(R.string.chat_tray_parked_open_message),
                        { val _ = runCatching { links.openUri(url) } },
                        icon = PersonaIcons.openDocument,
                    )
                }
            }
            handoffTodo?.let { targetTodo ->
                JTextButton(
                    targetTodo.title.ifBlank { targetTodo.id },
                    { openTask(host, targetTodo) },
                    icon = PersonaIcons.openDocument,
                )
            }
            sourceUrl?.let { url ->
                JTextButton(
                    stringResource(if (isPr) R.string.chat_tray_parked_view_pr else R.string.chat_tray_parked_open_source),
                    { val _ = runCatching { links.openUri(url) } },
                    icon = PersonaIcons.openDocument,
                )
            }
        }
    }
}

@Composable
private fun parkedWaitSummaryText(
    todo: Todo,
    wait: TodoWait?,
    prNumber: String?,
    nowInstant: Instant,
    zone: ZoneId,
    locale: Locale,
): String {
    if (wait != null) {
        return naturalWaitSummary(wait, nowInstant, zone, locale)
    }
    if (prNumber != null) {
        val label = stringResource(R.string.chat_tray_pr_number, prNumber)
        return LocalResources.current.getString(
            persona.core.designsystem.R.string.designsystem_wait_summary_pr_merge,
            label,
        )
    }
    if (todo.openMergePRs(nowInstant.toEpochMilli()).isNotEmpty()) {
        return naturalWaitKindLabel(TodoWaitKind.PrMerge)
    }
    return naturalWaitKindLabel(TodoWaitKind.Parked)
}

@Composable
private fun formatParkedWaitAge(startMs: Long, nowMs: Long): String {
    val minutes = ((nowMs - startMs).coerceAtLeast(0L) / 60_000L).toInt()
    val age = when {
        minutes < 1 -> stringResource(R.string.chat_tray_parked_age_just_now)
        minutes < 60 -> pluralStringResource(R.plurals.chat_tray_parked_age_minutes, minutes, minutes)
        minutes < 1440 -> {
            val hours = minutes / 60
            pluralStringResource(R.plurals.chat_tray_parked_age_hours, hours, hours)
        }
        else -> {
            val days = minutes / 1440
            pluralStringResource(R.plurals.chat_tray_parked_age_days, days, days)
        }
    }
    return stringResource(R.string.chat_tray_parked_waiting_age, age)
}

private fun hasParkedWaitDetails(wait: TodoWait?, summaryText: String): Boolean {
    if (wait == null) return false
    if (!wait.wakeCondition.isNullOrBlank()) return true
    if (!wait.wakeAt.isNullOrBlank() || !wait.until.isNullOrBlank()) return true
    if (!wait.prBlockers.isNullOrEmpty()) return true
    if (!wait.step.isNullOrBlank()) return true
    if (wait.contact?.channel?.isNotBlank() == true) return true
    if (safeHttpUrl(wait.url) != null) return true
    if (wait.watch != null) return true
    if (wait.handoffTodoId?.raw?.isNotBlank() == true) return true
    val reason = wait.reason?.trim()
    return !reason.isNullOrEmpty() && reason != summaryText
}

private fun safeHttpUrl(raw: String?): String? {
    val text = raw?.trim()?.takeIf(String::isNotEmpty) ?: return null
    val uri = runCatching { URI(text) }.getOrNull() ?: return null
    if (uri.scheme?.lowercase() !in setOf("http", "https")) return null
    return uri.toString()
}

private enum class ParkedWatchAction { Check, Stop }

@Composable
private fun parkedWatchConditionText(watch: TodoWaitWatch): String? = when (val trigger = watch.trigger) {
    TodoWaitWatchTrigger.ExitCode -> stringResource(R.string.chat_tray_parked_watch_exit, watch.exitCode)
    TodoWaitWatchTrigger.Changed -> stringResource(R.string.chat_tray_parked_watch_changed)
    TodoWaitWatchTrigger.Match -> stringResource(R.string.chat_tray_parked_watch_match, watch.match.orEmpty())
    is TodoWaitWatchTrigger.Unknown -> trigger.raw.trim().takeIf(String::isNotEmpty)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ParkedWatchSection(
    todo: Todo,
    watch: TodoWaitWatch,
    watchCondition: String?,
    nowInstant: Instant,
    zone: ZoneId,
    locale: Locale,
    host: AssistantTaskHost,
    commandExpanded: Boolean,
    onToggleCommand: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val resources = LocalResources.current
    val scope = rememberCoroutineScope()
    val storeBusyKeys by host.tasks.busy.collectAsStateWithLifecycle()
    val storeBusy = TasksStore.watchControlKey(todo.id) in storeBusyKeys

    var busyAction by remember(todo.id, watch.parkAt) { mutableStateOf<ParkedWatchAction?>(null) }
    var watchError by remember(todo.id, watch.parkAt) { mutableStateOf<String?>(null) }
    var watchNotice by remember(todo.id, watch.parkAt) { mutableStateOf<String?>(null) }
    var stoppedLocally by remember(todo.id, watch.parkAt) { mutableStateOf(false) }

    val watchStopped = watch.stopped == true || stoppedLocally
    val machine = watch.machine.trim()
    val hasParkAt = watch.parkAt.isNotBlank()
    val actionsEnabled = busyAction == null && !storeBusy && hasParkAt

    fun triggerAction(action: ParkedWatchAction) {
        if (!actionsEnabled || watchStopped) return
        busyAction = action
        watchError = null
        watchNotice = null
        scope.launch {
            try {
                val executed = when (action) {
                    ParkedWatchAction.Check -> host.tasks.checkTaskWatch(todo, watch.parkAt)
                    ParkedWatchAction.Stop -> host.tasks.stopTaskWatch(todo, watch.parkAt)
                }
                if (executed) {
                    if (action == ParkedWatchAction.Stop) {
                        stoppedLocally = true
                    } else {
                        watchNotice = resources.getString(R.string.chat_tray_parked_watch_queued)
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Throwable) {
                watchError = formatParkedWatchError(error, resources)
            } finally {
                busyAction = null
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("assistant-parked-watch-summary-${todo.id}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            if (machine.isNotEmpty() && watch.intervalS > 0) {
                Text(
                    text = stringResource(R.string.chat_tray_parked_watch_machine, machine, watch.intervalS),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
            ParkedWatchRiskBadge(todoId = todo.id, risk = watch.risk)
        }
        ParkedWatchObservationText(
            todoId = todo.id,
            observation = watch.observation,
            nowInstant = nowInstant,
            zone = zone,
            locale = locale,
        )
        if (watchStopped) {
            Text(
                text = stringResource(R.string.chat_tray_parked_watch_stopped),
                modifier = Modifier.testTag("assistant-parked-watch-stopped-${todo.id}"),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        } else {
            ParkedWatchActionRow(
                todoId = todo.id,
                modifier = Modifier.padding(top = Tokens.Space.xxs),
                checkButton = { modifier ->
                    JButton(
                        text = stringResource(R.string.chat_tray_parked_watch_check),
                        onClick = { triggerAction(ParkedWatchAction.Check) },
                        modifier = modifier.testTag("assistant-parked-watch-check-${todo.id}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.retry,
                        enabled = actionsEnabled,
                        loading = busyAction == ParkedWatchAction.Check,
                        loadingText = stringResource(R.string.chat_tray_parked_watch_checking),
                    )
                },
                stopButton = { modifier ->
                    JButton(
                        text = stringResource(R.string.chat_tray_parked_watch_stop),
                        onClick = { triggerAction(ParkedWatchAction.Stop) },
                        modifier = modifier.testTag("assistant-parked-watch-stop-${todo.id}"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.stopLoop,
                        enabled = actionsEnabled,
                        loading = busyAction == ParkedWatchAction.Stop,
                        loadingText = stringResource(R.string.chat_tray_parked_watch_stopping),
                    )
                },
            )
        }
        watchError?.let { errorText ->
            Text(
                text = errorText,
                modifier = Modifier.testTag("assistant-parked-watch-error-${todo.id}"),
                style = PersonaTheme.type.caption,
                color = palette.danger.text,
            )
        }
        if (!watchStopped) {
            watchNotice?.let { noticeText ->
                Text(
                    text = noticeText,
                    modifier = Modifier.testTag("assistant-parked-watch-notice-${todo.id}"),
                    style = PersonaTheme.type.caption,
                    color = palette.positive,
                )
            }
        }
        ParkedWatchCommandDisclosure(
            todoId = todo.id,
            watch = watch,
            watchCondition = watchCondition,
            expanded = commandExpanded,
            onToggle = onToggleCommand,
        )
    }
}

@Composable
private fun ParkedWatchRiskBadge(todoId: String, risk: TodoWaitWatchRisk) {
    val palette = PersonaTheme.palette
    val riskLabel = when (risk) {
        TodoWaitWatchRisk.Low -> stringResource(R.string.chat_tray_parked_watch_risk_low)
        TodoWaitWatchRisk.High -> stringResource(R.string.chat_tray_parked_watch_risk_high)
        TodoWaitWatchRisk.Forbidden -> stringResource(R.string.chat_tray_parked_watch_risk_forbidden)
        is TodoWaitWatchRisk.Unknown -> risk.raw.trim().ifEmpty { stringResource(R.string.chat_tray_parked_watch_risk_low) }
    }
    val (bg, fg) = when (risk) {
        TodoWaitWatchRisk.High -> palette.statusSurface to palette.cautionText
        TodoWaitWatchRisk.Forbidden -> palette.statusSurface to palette.danger.text
        TodoWaitWatchRisk.Low, is TodoWaitWatchRisk.Unknown -> palette.surfaceStrong to palette.ink2
    }
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(PersonaTheme.shapes.chip))
            .background(bg)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs)
            .testTag("assistant-parked-watch-risk-$todoId"),
    ) {
        Text(
            text = stringResource(R.string.chat_tray_parked_watch_risk, riskLabel),
            style = PersonaTheme.type.micro.copy(fontWeight = FontWeight.Medium),
            color = fg,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun ParkedWatchObservationText(
    todoId: String,
    observation: TodoWaitWatchObservation?,
    nowInstant: Instant,
    zone: ZoneId,
    locale: Locale,
) {
    val palette = PersonaTheme.palette
    val checkedRaw = observation?.checkedAt?.trim()?.takeIf(String::isNotEmpty)
    val failureMessage = observation?.failure?.message?.trim()?.takeIf(String::isNotEmpty)
    val summaryMessage = observation?.result?.summary?.trim()?.takeIf(String::isNotEmpty)
    val tagModifier = Modifier.testTag("assistant-parked-watch-observation-$todoId")

    if (checkedRaw != null) {
        val checkedTime = parseAndFormatWaitDateTarget(checkedRaw, nowInstant, zone, locale) ?: checkedRaw
        val checkedPrefix = stringResource(R.string.chat_tray_parked_watch_checked, checkedTime)
        val noSummary = stringResource(R.string.chat_tray_parked_watch_no_summary)
        val hitLabel = stringResource(R.string.chat_tray_parked_watch_hit)
        val text = buildAnnotatedString {
            withStyle(SpanStyle(color = palette.ink3)) {
                append(checkedPrefix)
                append(ParkedWaitSeparator)
            }
            when {
                failureMessage != null -> withStyle(SpanStyle(color = palette.cautionText)) { append(failureMessage) }
                summaryMessage != null -> withStyle(SpanStyle(color = palette.ink2)) { append(summaryMessage) }
                else -> withStyle(SpanStyle(color = palette.ink3)) { append(noSummary) }
            }
            if (observation.hit == true) {
                withStyle(SpanStyle(color = palette.ink3)) { append(ParkedWaitSeparator) }
                withStyle(SpanStyle(color = palette.positive, fontWeight = FontWeight.Medium)) { append(hitLabel) }
            }
        }
        Text(
            text = text,
            modifier = tagModifier,
            style = PersonaTheme.type.caption,
        )
    } else if (failureMessage != null) {
        Text(
            text = failureMessage,
            modifier = tagModifier,
            style = PersonaTheme.type.caption,
            color = palette.cautionText,
        )
    } else {
        Text(
            text = stringResource(R.string.chat_tray_parked_watch_pending),
            modifier = tagModifier,
            style = PersonaTheme.type.caption,
            color = palette.ink3,
        )
    }
}

/**
 * Places Check now and Stop watching side by side while both single-line labels fit comfortably,
 * and stacks them full-width on narrow viewports or large text scales (DESIGN_SYSTEM.md §1.2 Rule 3).
 */
@Composable
private fun ParkedWatchActionRow(
    todoId: String,
    modifier: Modifier = Modifier,
    checkButton: @Composable (Modifier) -> Unit,
    stopButton: @Composable (Modifier) -> Unit,
) {
    val gap = Tokens.Space.s
    Layout(
        content = {
            checkButton(Modifier)
            stopButton(Modifier)
        },
        modifier = modifier
            .fillMaxWidth()
            .testTag("assistant-parked-watch-actions-$todoId"),
    ) { measurables, constraints ->
        val maxW = constraints.maxWidth
        val gapPx = gap.roundToPx()
        val w1 = measurables[0].maxIntrinsicWidth(Constraints.Infinity)
        val w2 = measurables[1].maxIntrinsicWidth(Constraints.Infinity)
        val fitsRow = maxW != Constraints.Infinity && w1 + gapPx + w2 <= maxW
        if (fitsRow) {
            val first = measurables[0].measure(Constraints.fixedWidth(w1))
            val second = measurables[1].measure(Constraints.fixedWidth(w2))
            val h = maxOf(first.height, second.height)
            layout(maxW, h) {
                first.placeRelative(0, (h - first.height) / 2)
                second.placeRelative(w1 + gapPx, (h - second.height) / 2)
            }
        } else {
            val widthConstraint = if (maxW == Constraints.Infinity) Constraints() else Constraints.fixedWidth(maxW)
            val first = measurables[0].measure(widthConstraint)
            val second = measurables[1].measure(widthConstraint)
            val w = if (maxW == Constraints.Infinity) maxOf(first.width, second.width) else maxW
            layout(w, first.height + gapPx + second.height) {
                first.placeRelative(0, 0)
                second.placeRelative(0, first.height + gapPx)
            }
        }
    }
}

@Composable
private fun ParkedWatchCommandDisclosure(
    todoId: String,
    watch: TodoWaitWatch,
    watchCondition: String?,
    expanded: Boolean,
    onToggle: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val stateDesc = stringResource(if (expanded) R.string.chat_tray_expanded else R.string.chat_tray_collapsed)
    val interactionSource = remember { MutableInteractionSource() }
    Column(
        modifier = Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Box(
            modifier = Modifier
                .heightIn(min = Tokens.Size.wellXS + Tokens.Space.xs)
                .clickable(
                    interactionSource = interactionSource,
                    indication = null,
                    role = Role.Button,
                    onClick = onToggle,
                )
                .semantics { stateDescription = stateDesc }
                .testTag("assistant-parked-watch-command-toggle-$todoId"),
            contentAlignment = Alignment.CenterStart,
        ) {
            Row(
                modifier = Modifier
                    .clip(PersonaTheme.shapes.controlShape)
                    .indication(interactionSource, LocalIndication.current)
                    .padding(end = Tokens.Space.xs, top = Tokens.Space.xxs, bottom = Tokens.Space.xxs),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(
                        if (expanded) R.string.chat_tray_parked_watch_hide_command
                        else R.string.chat_tray_parked_watch_command_details,
                    ),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    softWrap = false,
                )
                JIcon(
                    if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                    decorative = true,
                    size = Tokens.Size.markXS,
                    tint = palette.ink3,
                )
            }
        }
        if (expanded) {
            val observation = watch.observation
            val result = observation?.result
            val failures = observation?.failures ?: 0
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("assistant-parked-watch-command-details-$todoId"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                watchCondition?.let { condition ->
                    Text(
                        text = condition,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
                if (watch.timeoutS > 0) {
                    Text(
                        text = stringResource(R.string.chat_tray_parked_watch_timeout, watch.timeoutS),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                }
                result?.let { r ->
                    Text(
                        text = stringResource(R.string.chat_tray_parked_watch_exit, r.exitCode),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                    r.outputHash?.trim()?.takeIf(String::isNotEmpty)?.let { hash ->
                        Text(
                            text = stringResource(R.string.chat_tray_parked_watch_hash, hash),
                            style = PersonaTheme.type.codeSmall,
                            color = palette.ink3,
                        )
                    }
                }
                if (failures > 0) {
                    Text(
                        text = stringResource(R.string.chat_tray_parked_watch_failures, failures),
                        style = PersonaTheme.type.caption,
                        color = palette.cautionText,
                    )
                }
                if (watch.command.isNotBlank()) {
                    JCodeBlock(
                        code = watch.command,
                        modifier = Modifier.testTag("assistant-parked-watch-command-$todoId"),
                        small = true,
                    )
                }
            }
        }
    }
}

internal fun formatParkedWatchError(error: Throwable, res: Resources): String {
    if (error is TaskWatchUnsupportedException) {
        return res.getString(R.string.chat_tray_parked_watch_unsupported)
    }
    val coded = hubCodedFailure(error)
    val status = coded?.status
    if (status == 401 || (status == 403 && coded.code == null)) {
        return operationFeedback(error).text.resolve(res)
    }
    if (status != null) {
        hubReason(error)?.let { return it }
        val rawBody = coded.rawBody?.trim()?.takeIf { body ->
            status in 400..499 &&
                body.isNotEmpty() &&
                !body.startsWith("{") &&
                !body.startsWith("<")
        }
        if (rawBody != null) return rawBody
    }
    return operationFeedback(error).text.resolve(res)
}
