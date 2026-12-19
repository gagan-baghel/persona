package persona.feature.assistant

import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import persona.core.contracts.AgentState
import persona.core.contracts.Direction
import persona.core.contracts.DirectionAgent
import persona.core.contracts.DirectionTask
import persona.core.contracts.DirectionTaskState
import persona.core.contracts.SessionKey
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JDirectionStateLabel
import persona.core.designsystem.JDirectionTreeGuide
import persona.core.designsystem.JDirectionTreeRow
import persona.core.designsystem.JDisclosureButton
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.LocalHomeDrawer
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.StatusLabel
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowTitleStart
import persona.core.domain.tasks.directionAgentFoldKey
import persona.core.domain.tasks.directionFoldKey
import persona.core.domain.tasks.directionTaskFoldKey

// A 常驻 lead's rows from the hub's direction tree (#4352, docs/android/android.md): the lead row itself stays the
// drawer's (AssistantScreen.kt's ConversationRow, its look and its 「在做 N · 等你 N」 from the same tree) and only gains a
// caret. Folded (the default, kept on this phone per lead) nothing else changes; open, its to-dos follow it, each with
// its state word and, at the row's end like the lead's, a caret folding it open to its Agents, an Agent with Agents under it folding open to those. A to-do opens
// its card, an Agent its session. The secretary group (书记官) has no row here: the main conversation's row is it.

/**
 * Which tree rows are open, kept on this phone (every row starts folded). One copy for the whole app, so every lead's
 * rows read and write the same set.
 */
private class DirectionFolds(context: Context) {
    private val preferences = context.getSharedPreferences("persona-assistant", Context.MODE_PRIVATE)

    var open: Set<String> by mutableStateOf(preferences.getStringSet(OPEN, null)?.toSet().orEmpty())
        private set

    fun toggle(key: String) {
        open = if (key in open) open - key else open + key
        preferences.edit().putStringSet(OPEN, open).apply()
    }

    companion object {
        private const val OPEN = "direction_rows_open"
        private var shared: DirectionFolds? = null

        fun of(context: Context): DirectionFolds =
            shared ?: DirectionFolds(context.applicationContext).also { shared = it }
    }
}

/** One line under an open lead, in the tree's order, carrying its active vertical guide spines. */
internal sealed interface DirectionLine {
    val key: String
    val guides: List<JDirectionTreeGuide>

    fun withOuterGuide(guide: JDirectionTreeGuide): DirectionLine

    data class Task(
        val direction: String,
        val task: DirectionTask,
        val open: Boolean,
        override val guides: List<JDirectionTreeGuide> = emptyList(),
    ) : DirectionLine {
        override val key get() = "task/$direction/${task.id}"
        override fun withOuterGuide(guide: JDirectionTreeGuide): DirectionLine =
            copy(guides = listOf(guide) + guides)
    }

    data class Agent(
        val task: String,
        val agent: DirectionAgent,
        val depth: Int,
        val open: Boolean,
        override val guides: List<JDirectionTreeGuide> = emptyList(),
        val backingTask: DirectionTask? = null,
    ) : DirectionLine {
        override val key get() = "agent/$task/${agent.key.path}"
        override fun withOuterGuide(guide: JDirectionTreeGuide): DirectionLine =
            copy(guides = listOf(guide) + guides)
    }
}

private fun List<DirectionLine>.spannedAt(level: Int): List<DirectionLine> =
    mapIndexed { index, line ->
        line.withOuterGuide(JDirectionTreeGuide(level = level, first = index == 0, last = index == lastIndex))
    }

internal enum class SidebarTreeMode { Pinned, Main, Conversation }

internal fun Direction?.hasSidebarChildren(
    mode: SidebarTreeMode = SidebarTreeMode.Conversation,
    hiddenFiledKeys: Set<SessionKey> = emptySet(),
): Boolean = this != null && (tasks.isNotEmpty() || (mode != SidebarTreeMode.Pinned && sessions.any { it.key !in hiddenFiledKeys }))

/** The visible lines for an expanded home, using the task and agent order the hub supplied. */
internal fun directionLines(
    direction: Direction,
    open: Set<String>,
    mode: SidebarTreeMode = SidebarTreeMode.Pinned,
    hiddenFiledKeys: Set<SessionKey> = emptySet(),
): List<DirectionLine> {
    fun agents(task: String, list: List<DirectionAgent>, depth: Int, backingTask: DirectionTask? = null): List<DirectionLine> = buildList {
        for (agent in list) {
            val opened = directionAgentFoldKey(task, agent.key) in open
            add(DirectionLine.Agent(task, agent, depth, opened, backingTask = backingTask))
            if (opened && agent.children.isNotEmpty()) {
                addAll(agents(task, agent.children, depth + 1).spannedAt(level = 2 + depth))
            }
        }
    }
    return buildList {
        for (task in direction.tasks) {
            val shortcut = task.agents.singleOrNull()?.takeIf { root ->
                root.flatten().count { !it.isSubagent } == 1
            }
            if (mode == SidebarTreeMode.Conversation && shortcut != null) {
                addAll(agents(task.id, listOf(shortcut), depth = -1, backingTask = task))
            } else {
                val opened = directionTaskFoldKey(direction.id, task.id) in open
                add(DirectionLine.Task(direction.id, task, opened))
                if (opened && task.agents.isNotEmpty()) {
                    addAll(agents(task.id, task.agents, 0).spannedAt(level = 1))
                }
            }
        }
        if (mode != SidebarTreeMode.Pinned) {
            val taskAgents = direction.tasks.flatMap { it.agents }.flatMap { it.flatten() }.mapTo(HashSet()) { it.key }
            val filed = direction.sessions.distinctBy { it.key }.filterNot { it.key in taskAgents || it.key in hiddenFiledKeys }
            addAll(agents(direction.id, filed, depth = -1))
        }
    }.spannedAt(level = 0)
}

/**
 * A 常驻 lead's row ([row], drawn by the caller as before) and, while it is open, the rows of its to-dos from the tree's
 * [direction]. [row] gets the position its group item takes (the wide list's corners: open, the lead is no longer its
 * group's last row) and the caret to put on it; null (no tree from an older hub, or nothing open under it) leaves the
 * row exactly as it was. [title] is the lead's name, for the caret's TalkBack label ("To-dos of …"). Without
 * [onOpenTodo] / [onOpenAgent] a to-do's or Agent's row only folds.
 * [shadedPlace] selects the visible Agent's exact row; a sub-Agent still opens its parent without selecting both rows.
 */
@Composable
internal fun DirectionLeadRows(
    direction: Direction?, title: String, position: GroupPosition,
    onOpenTodo: ((String) -> Unit)?, onOpenAgent: ((SessionKey) -> Unit)?,
    shadedPlace: String?,
    compact: Boolean = false,
    mode: SidebarTreeMode = SidebarTreeMode.Pinned,
    onOpenConversation: ((SessionKey) -> Unit)? = null,
    hiddenFiledKeys: Set<SessionKey> = emptySet(),
    row: @Composable (position: GroupPosition, disclosure: (@Composable () -> Unit)?) -> Unit,
) {
    if (direction == null || !direction.hasSidebarChildren(mode, hiddenFiledKeys)) {
        row(position, null)
        return
    }
    val context = LocalContext.current
    val folds = remember(context) { DirectionFolds.of(context) }
    val foldKey = directionFoldKey(direction.id)
    val open = foldKey in folds.open
    val lines = if (open) directionLines(direction, folds.open, mode, hiddenFiledKeys) else emptyList()
    val drawer = LocalHomeDrawer.current
    val untitled = conversationWords().untitled
    Column {
        row(if (lines.isEmpty()) position else GroupPosition(first = position.first, last = false)) {
            val label = stringResource(R.string.assistant_direction_todos_of, title)
            if (compact) CompactTreeDisclosureButton(open, { folds.toggle(foldKey) }, label)
            else JDisclosureButton(open, { folds.toggle(foldKey) }, label)
        }
        lines.forEachIndexed { index, line ->
            val content: @Composable () -> Unit = {
                when (line) {
                    is DirectionLine.Task -> {
                        val onToggle = { folds.toggle(directionTaskFoldKey(line.direction, line.task.id)) }
                        val onOpen = onOpenTodo?.let { openTodo -> { openTodo(line.task.id) } }
                        if (compact) CompactDirectionTaskRow(line.task, line.open, line.guides, onToggle, onOpen)
                        else TaskRow(line.task, line.open, line.guides, onToggle, onOpen)
                    }
                    is DirectionLine.Agent -> {
                        val onToggle = { folds.toggle(directionAgentFoldKey(line.task, line.agent.key)) }
                        val navigate = if (line.agent.assistant) onOpenConversation else onOpenAgent
                        val onOpen = navigate?.let { openAgent -> { openAgent(line.agent.openKey) } }
                        val isSelected = shadedPlace == AssistantSidebarShade.agent(line.agent.key)
                        val backing = line.backingTask?.let { task ->
                            onOpenTodo?.let { openTodo ->
                                @Composable {
                                    JIconButton(PersonaIcons.todo, stringResource(R.string.assistant_sidebar_tree_open_task, task.title),
                                        { openTodo(task.id) }, raised = false)
                                }
                            }
                        }
                        val waiting = line.backingTask?.state == DirectionTaskState.NeedsYou
                        if (compact) CompactDirectionAgentRow(line.agent, line.depth, line.open, line.guides, onToggle, onOpen, untitled, isSelected, waiting, backing)
                        else AgentRow(line.agent, line.depth, line.open, line.guides, onToggle, onOpen, untitled, isSelected, waiting, backing)
                    }
                }
            }
            // Narrow compact rows and home-drawer rows stand alone; the wide list's continue the lead's group with an inset task rule.
            if (compact || drawer) content()
            else JGroupItem(
                position = GroupPosition(first = false, last = position.last && index == lines.lastIndex),
                dividerInset = rowTitleStart,
                showTopDivider = line is DirectionLine.Task,
            ) { content() }
        }
    }
}

/**
 * A child row's end: its state (if any), then its caret at the row's end as on the lead row, or the same width of
 * nothing when it has nothing to fold, so the state words line up.
 */
@Composable
private fun RowEnd(foldable: Boolean, open: Boolean, onToggle: () -> Unit, label: String, state: (@Composable () -> Unit)?) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        state?.invoke()
        if (foldable) JDisclosureButton(open, onToggle, label, compact = true) else Spacer(Modifier.width(Tokens.MinTouch.android))
    }
}

/** An open to-do of a lead: its checklist mark, title and state word; it opens the to-do's card, its caret lists its Agents. */
@Composable
private fun TaskRow(
    task: DirectionTask,
    open: Boolean,
    guides: List<JDirectionTreeGuide>,
    onToggle: () -> Unit,
    onOpen: (() -> Unit)?,
) {
    JDirectionTreeRow(
        title = task.title,
        icon = PersonaIcons.todo,
        depth = 0,
        guides = guides,
        onClick = onOpen ?: onToggle.takeIf { task.agents.isNotEmpty() },
    ) {
        RowEnd(task.agents.isNotEmpty(), open, onToggle, stringResource(R.string.assistant_direction_agents_of, task.title)) {
            JDirectionStateLabel(task.state)
        }
    }
}

/** An Agent on a to-do (or one it started, a level further in): its terminal/branch mark, name and active state word. */
@Composable
private fun AgentRow(
    agent: DirectionAgent,
    depth: Int,
    open: Boolean,
    guides: List<JDirectionTreeGuide>,
    onToggle: () -> Unit,
    onOpen: (() -> Unit)?,
    untitled: String,
    selected: Boolean,
    waiting: Boolean,
    backing: (@Composable () -> Unit)?,
) {
    val title = agent.title.ifBlank { agent.agent.ifBlank { untitled } }
    val status = if (waiting) Status.NeedsYou else AgentState.of(agent.state.ifEmpty { null }, null).drawerStatus
    JDirectionTreeRow(
        title = title,
        icon = if (depth <= 0) PersonaIcons.terminal else PersonaIcons.forkChat,
        depth = 1 + depth,
        guides = guides,
        onClick = onOpen ?: onToggle.takeIf { agent.children.isNotEmpty() },
        selected = selected,
        isAgent = true,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            backing?.invoke()
            RowEnd(
                foldable = agent.children.isNotEmpty(),
                open = open,
                onToggle = onToggle,
                label = stringResource(R.string.assistant_direction_agents_of, title),
                state = if (status != null) ({ StatusLabel(status) }) else null,
            )
        }
    }
}

/** The states an Agent row names (as the compact history marks them): the rest say nothing. */
private val AgentState.drawerStatus: Status? get() = when (this) {
    AgentState.NeedsYou -> Status.NeedsYou
    AgentState.Working -> Status.Working
    AgentState.Unread -> Status.Unread
    else -> null
}

/** Draws 1dp vertical tree guide spines beneath ancestor disclosure chevrons on narrow compact direction-tree rows. */
private fun Modifier.compactTreeGuides(
    guides: List<JDirectionTreeGuide>,
    slotWidth: Dp,
    leadStart: Dp,
    taskStart: Dp,
    levelStep: Dp,
    palette: PersonaPalette,
): Modifier = if (guides.isEmpty()) this else drawWithContent {
    drawContent()
    val cap = Tokens.Space.Standard.xs.toPx()
    val stroke = Tokens.Size.line.toPx()
    for (guide in guides) {
        val x = when (guide.level) {
            0 -> (leadStart + slotWidth / 2).toPx()
            1 -> (taskStart + slotWidth / 2).toPx()
            else -> (taskStart + levelStep * (guide.level - 1) + slotWidth / 2).toPx()
        }
        val yStart = if (guide.first) cap else Tokens.Space.Standard.flush.toPx()
        val yEnd = if (guide.last) (size.height - cap).coerceAtLeast(yStart) else size.height
        val color = if (guide.level == 0) palette.idle.dot else palette.offline.dot
        drawLine(color, Offset(x, yStart), Offset(x, yEnd), stroke)
    }
}

/** Flat indented task child row under an expanded narrow Pinned direction lead (`SidebarTree.tsx:TreeTodoRows`). */
@Composable
private fun CompactDirectionTaskRow(
    task: DirectionTask,
    open: Boolean,
    guides: List<JDirectionTreeGuide>,
    onToggle: () -> Unit,
    onOpen: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val slotWidth = compactDisclosureSlotWidth()
    val click = onOpen ?: onToggle.takeIf { task.agents.isNotEmpty() }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .compactTreeGuides(guides, slotWidth, Tokens.Space.xs, Tokens.Space.xl, Tokens.Space.l, palette)
            .padding(start = Tokens.Space.xl),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(slotWidth).heightIn(min = Tokens.MinTouch.android), contentAlignment = Alignment.Center) {
            if (task.agents.isNotEmpty()) {
                CompactTreeDisclosureButton(open, onToggle, stringResource(R.string.assistant_direction_agents_of, task.title))
            }
        }
        Row(
            modifier = Modifier.weight(1f).heightIn(min = Tokens.MinTouch.android)
                .clip(PersonaTheme.shapes.controlShape)
                .then(if (click != null) Modifier.clickable(role = Role.Button, onClick = click) else Modifier)
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Box(Modifier.size(Tokens.Size.markS), contentAlignment = Alignment.Center) {
                JIcon(PersonaIcons.todo, null, size = Tokens.Size.markS, tint = palette.ink3, decorative = true)
            }
            Text(task.title, Modifier.weight(1f), style = PersonaTheme.type.body, color = palette.ink,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            JDirectionStateLabel(task.state)
        }
    }
}

/** Flat indented Agent child row under an expanded narrow Pinned task or parent Agent. */
@Composable
private fun CompactDirectionAgentRow(
    agent: DirectionAgent,
    depth: Int,
    open: Boolean,
    guides: List<JDirectionTreeGuide>,
    onToggle: () -> Unit,
    onOpen: (() -> Unit)?,
    untitled: String,
    selected: Boolean,
    waiting: Boolean,
    backing: (@Composable () -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val slotWidth = compactDisclosureSlotWidth()
    val title = agent.title.ifBlank { agent.agent.ifBlank { untitled } }
    val status = if (waiting) Status.NeedsYou else AgentState.of(agent.state.ifEmpty { null }, null).drawerStatus
    val click = onOpen ?: onToggle.takeIf { agent.children.isNotEmpty() }
    val indent = Tokens.Space.xl + Tokens.Space.l * (1 + depth)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .compactTreeGuides(guides, slotWidth, Tokens.Space.xs, Tokens.Space.xl, Tokens.Space.l, palette)
            .padding(start = indent),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(slotWidth).heightIn(min = Tokens.MinTouch.android), contentAlignment = Alignment.Center) {
            if (agent.children.isNotEmpty()) {
                CompactTreeDisclosureButton(open, onToggle, stringResource(R.string.assistant_direction_agents_of, title))
            }
        }
        Row(
            modifier = Modifier.weight(1f).heightIn(min = Tokens.MinTouch.android)
                .clip(PersonaTheme.shapes.controlShape)
                .then(if (selected) Modifier.background(palette.surfaceStrong) else Modifier)
                .then(if (selected) Modifier.semantics(mergeDescendants = click == null) { this.selected = true } else Modifier)
                .then(if (click != null) Modifier.clickable(role = Role.Button, onClick = click) else Modifier)
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Box(Modifier.size(Tokens.Size.markS), contentAlignment = Alignment.Center) {
                JStatusDot(status ?: Status.Idle, size = Tokens.Size.dotS, spinning = status == Status.Working, breathes = false)
            }
            Text(title, Modifier.weight(1f),
                style = PersonaTheme.type.body.copy(fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal),
                color = if (selected) palette.ink else palette.ink2,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        backing?.invoke()
    }
}
