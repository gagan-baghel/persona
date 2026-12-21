package persona.feature.assistant

import androidx.annotation.StringRes
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.CONVERSATION_GROUP_NAME_MAX_CODE_POINTS
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupColors
import persona.core.contracts.api.LeaderCounts
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDivider
import persona.core.designsystem.JHue
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.hue
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.ConversationGroupNameProblem
import persona.core.domain.ConversationGroupSection
import persona.core.domain.countOtherUngroupedChatsJoining
import persona.core.domain.nextConversationGroupColor
import persona.core.domain.ungroupedTagsInUse
import persona.core.domain.validateConversationGroupName

/** Callbacks for sidebar conversation group actions; supplied by [SidebarConversationGroupController] or tests. */
@Stable
internal class SidebarGroupActions(
    val pending: Boolean = false,
    val onMoveChat: (session: Session, destination: String, color: String?) -> Unit = { _, _, _ -> },
    val onRename: (from: String, to: String) -> Unit = { _, _ -> },
    val onRecolor: (tag: String, color: String) -> Unit = { _, _ -> },
    val onMove: (tag: String, targetIndex: Int) -> Unit = { _, _ -> },
    val onUngroup: (tag: String) -> Unit = {},
)

/** Capsule fill strength over the sidebar, matching DESIGN_SYSTEM.md (`--hue-*` at 18%). */
private const val GroupCapsuleFillAlpha = 0.18f

/** Maps the wire group color name to its semantic [JHue] token. Unknown values fall back to [JHue.Gray]. */
internal fun conversationGroupHue(color: String?): JHue = when (color?.lowercase()) {
    "gray" -> JHue.Gray
    "blue" -> JHue.Blue
    "green" -> JHue.Green
    "amber" -> JHue.Amber
    "orange" -> JHue.Orange
    "pink" -> JHue.Pink
    "purple" -> JHue.Purple
    "teal" -> JHue.Teal
    else -> JHue.Gray
}

@StringRes
internal fun conversationGroupColorLabelRes(color: String): Int = when (color.lowercase()) {
    "gray" -> R.string.assistant_group_color_gray
    "blue" -> R.string.assistant_group_color_blue
    "green" -> R.string.assistant_group_color_green
    "amber" -> R.string.assistant_group_color_amber
    "orange" -> R.string.assistant_group_color_orange
    "pink" -> R.string.assistant_group_color_pink
    "purple" -> R.string.assistant_group_color_purple
    "teal" -> R.string.assistant_group_color_teal
    else -> R.string.assistant_group_color_gray
}

/**
 * Per-group fold state backed by [SidebarFoldStore] with pure, side-effect-free active-chat reveal:
 * - Never mutates snapshot state during composition.
 * - Both selecting a chat inside a folded group AND moving the currently selected chat into a folded group
 *   temporarily reveal that group on the same frame without overwriting the saved fold preference (#25988).
 * - Tapping the capsule while it holds the active chat explicitly collapses it for that `(active, group)` pair
 *   and persists the choice; navigating away or switching chats restores normal reveal behavior.
 */
@Stable
internal class SidebarTagGroupsFoldState(
    private val store: SidebarFoldStore,
) {
    private val overrides = mutableStateMapOf<String, Boolean>()
    private var manuallyCollapsedLocation by mutableStateOf<Pair<SessionKey?, String?>?>(null)

    fun isFolded(tag: String, active: SessionKey? = null, activeGroupTag: String? = null): Boolean {
        val heldHere = active != null && tag == activeGroupTag &&
            manuallyCollapsedLocation != (active to activeGroupTag)
        if (heldHere) return false
        return overrides[tag] ?: store.isTagGroupFolded(tag)
    }

    fun toggle(tag: String, active: SessionKey? = null, activeGroupTag: String? = null) {
        val nextFolded = !isFolded(tag, active, activeGroupTag)
        overrides[tag] = nextFolded
        store.setTagGroupFolded(tag, nextFolded)
        manuallyCollapsedLocation = when {
            nextFolded && active != null && tag == activeGroupTag -> active to activeGroupTag
            !nextFolded && manuallyCollapsedLocation?.second == tag -> null
            else -> manuallyCollapsedLocation
        }
    }

    fun onRenamed(from: String, to: String) {
        store.renameTagGroupFold(from, to)
        val was = overrides.remove(from)
        if (was != null) overrides[to] = was
        val collapsed = manuallyCollapsedLocation
        if (collapsed != null && collapsed.second == from) {
            manuallyCollapsedLocation = collapsed.first to to
        }
    }
}

@Composable
internal fun rememberTagGroupsFoldState(
    store: SidebarFoldStore,
): SidebarTagGroupsFoldState = remember(store) { SidebarTagGroupsFoldState(store) }

/**
 * Draws a seamless 2dp vertical group-colored rail beside expanded group rows without altering row measure passes.
 * Rounds only the outer top/bottom caps ([isFirst] / [isLast]) and overlaps internal edges by 0.5px so adjacent
 * LazyColumn rows never show a 1px seam or corner notch.
 */
internal fun Modifier.conversationGroupSideBar(
    barColor: Color,
    narrowDrawer: Boolean,
    isFirst: Boolean = true,
    isLast: Boolean = true,
): Modifier = this
    .padding(start = if (narrowDrawer) Tokens.Space.s else Tokens.Space.xs)
    .drawBehind {
        val barWidth = Tokens.Space.xxs.toPx()
        val left = Tokens.Space.xs.toPx()
        val top = if (isFirst) Tokens.Space.xs.toPx() else -0.5f
        val bottom = if (isLast) size.height - Tokens.Space.xs.toPx() else size.height + 0.5f
        if (bottom > top) {
            val cap = CornerRadius(barWidth / 2f, barWidth / 2f)
            val topRadius = if (isFirst) cap else CornerRadius.Zero
            val bottomRadius = if (isLast) cap else CornerRadius.Zero
            val path = Path().apply {
                addRoundRect(
                    RoundRect(
                        left = left,
                        top = top,
                        right = left + barWidth,
                        bottom = bottom,
                        topLeftCornerRadius = topRadius,
                        topRightCornerRadius = topRadius,
                        bottomRightCornerRadius = bottomRadius,
                        bottomLeftCornerRadius = bottomRadius,
                    ),
                )
            }
            drawPath(path = path, color = barColor)
        }
    }
    .padding(start = Tokens.Space.s)

/** Renders all browser-style sidebar conversation groups into [LazyListScope]. */
internal fun LazyListScope.sidebarTagGroupsSection(
    sections: List<ConversationGroupSection<Session>>,
    foldState: SidebarTagGroupsFoldState,
    active: SessionKey?,
    shadeConversations: Boolean,
    counts: Map<String, LeaderCounts>,
    narrowDrawer: Boolean,
    editable: Boolean,
    pinnedKeys: Set<SessionKey>,
    conversationHome: (Session) -> persona.core.contracts.Direction?,
    onEditGroup: (ConversationGroup) -> Unit,
    onGroupMenu: (ConversationGroup) -> Unit,
    row: @Composable (Session, GroupPosition, Boolean, String) -> Unit,
) {
    val visibleActive = if (shadeConversations) active else null
    val activeGroupTag = visibleActive?.let { key ->
        sections.firstOrNull { section -> section.items.any { it.key == key } }?.group?.tag
    }
    sections.forEach { section ->
        val group = section.group
        val folded = foldState.isFolded(group.tag, visibleActive, activeGroupTag)
        val tally = if (folded) directionFoldedCounts(section.items, counts) else null
        val hasDisclosure = section.items.any { conversationHome(it).hasSidebarChildren(hiddenFiledKeys = pinnedKeys) }
        item(key = "tag-group-head:${group.tag}") {
            SidebarConversationGroupCapsuleRow(
                group = group,
                count = section.items.size,
                folded = folded,
                tally = tally,
                editable = editable,
                narrowDrawer = narrowDrawer,
                highlighted = false,
                onToggle = { foldState.toggle(group.tag, visibleActive, activeGroupTag) },
                onLongPress = if (editable) ({ onGroupMenu(group) }) else null,
                onEdit = if (editable) ({ onEditGroup(group) }) else null,
            )
        }
        if (!folded) {
            if (section.items.isEmpty()) {
                item(key = "tag-group-empty:${group.tag}") {
                    SidebarConversationGroupEmptyRow(
                        group = group,
                        narrowDrawer = narrowDrawer,
                        highlighted = false,
                    )
                }
            } else {
                itemsIndexed(
                    items = section.items,
                    key = { _, session -> "tag-group:${group.tag}:${session.key.path}" },
                ) { index, session ->
                    val barColor = PersonaTheme.palette.hue(conversationGroupHue(group.color)).dot
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .conversationGroupSideBar(
                                barColor = barColor,
                                narrowDrawer = narrowDrawer,
                                isFirst = index == 0,
                                isLast = index == section.items.lastIndex,
                            )
                            .testTag("sidebar-group-row-${group.tag}-${session.sessionId}"),
                    ) {
                        row(session, GroupPosition.of(index, section.items.size), hasDisclosure, group.tag)
                    }
                }
            }
        }
    }
}

/**
 * Tinted, foldable capsule heading for one conversation group (`DESIGN_SYSTEM.md`: rounded-full, `--hue-*` at 18%
 * over the sidebar, semibold `--ink` label, fold chevron, optional folded [DirectionsStateTally], count, and ✎ edit).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun SidebarConversationGroupCapsuleRow(
    group: ConversationGroup,
    count: Int,
    folded: Boolean,
    tally: DirectionFoldedCounts?,
    editable: Boolean,
    narrowDrawer: Boolean,
    highlighted: Boolean,
    onToggle: () -> Unit,
    onLongPress: (() -> Unit)?,
    onEdit: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val hueColors = palette.hue(conversationGroupHue(group.color))
    val capsuleFill = hueColors.dot.copy(alpha = GroupCapsuleFillAlpha)
    val stateLabel = stringResource(
        if (folded) persona.core.designsystem.R.string.designsystem_collapsed
        else persona.core.designsystem.R.string.designsystem_expanded,
    )
    val countLabel = pluralStringResource(R.plurals.assistant_group_count, count, group.tag, count)
    val rowStart = if (narrowDrawer) Tokens.Space.m else Tokens.Space.s
    Row(
        modifier = modifier
            .fillMaxWidth()
            .padding(start = rowStart, end = Tokens.Space.xs, top = Tokens.Space.xs)
            .then(
                if (highlighted) {
                    Modifier
                        .clip(PersonaTheme.shapes.controlShape)
                        .border(Tokens.Space.xxs, palette.accent, PersonaTheme.shapes.controlShape)
                } else {
                    Modifier
                },
            )
            .testTag("sidebar-group-header-${group.tag}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Box(
            modifier = Modifier
                .weight(1f)
                .heightIn(min = Tokens.MinTouch.android)
                .semantics {
                    heading()
                    stateDescription = stateLabel
                }
                .combinedClickable(
                    role = Role.Button,
                    onClick = onToggle,
                    onLongClick = onLongPress,
                )
                .testTag("sidebar-group-capsule-${group.tag}"),
            contentAlignment = Alignment.CenterStart,
        ) {
            Row(
                modifier = Modifier
                    .clip(CircleShape)
                    .background(capsuleFill)
                    .padding(
                        start = Tokens.Space.s,
                        end = Tokens.Space.sm,
                        top = Tokens.Space.xs,
                        bottom = Tokens.Space.xs,
                    ),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = group.tag,
                    modifier = Modifier.weight(1f, fill = false),
                    style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.SemiBold),
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                JIcon(
                    icon = if (folded) PersonaIcons.disclosure else PersonaIcons.expand,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.ink2,
                    decorative = true,
                )
            }
        }
        if (folded && tally != null && tally.hasAny) {
            DirectionsStateTally(
                counts = tally,
                modifier = Modifier.testTag("sidebar-group-folded-tally-${group.tag}"),
            )
        }
        if (count != 1) {
            Text(
                text = count.toString(),
                modifier = Modifier
                    .semantics { contentDescription = countLabel }
                    .padding(horizontal = Tokens.Space.xxs)
                    .testTag("sidebar-group-count-${group.tag}"),
                style = PersonaTheme.type.micro,
                color = palette.ink3,
                maxLines = 1,
                softWrap = false,
            )
        }
        if (editable && onEdit != null) {
            val editLabel = stringResource(R.string.assistant_group_edit_named, group.tag)
            Box(
                modifier = Modifier
                    .size(Tokens.MinTouch.android)
                    .clip(CircleShape)
                    .clickable(role = Role.Button, onClick = onEdit)
                    .semantics { contentDescription = editLabel }
                    .testTag("sidebar-group-edit-${group.tag}"),
                contentAlignment = Alignment.Center,
            ) {
                JIcon(
                    icon = PersonaIcons.edit,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = palette.ink3,
                    decorative = true,
                )
            }
        }
    }
}

/** Empty group hint ("Drag chats here") drawn beside the group's 2dp vertical color bar. */
@Composable
internal fun SidebarConversationGroupEmptyRow(
    group: ConversationGroup,
    narrowDrawer: Boolean,
    highlighted: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val barColor = palette.hue(conversationGroupHue(group.color)).dot
    Box(
        modifier = modifier
            .fillMaxWidth()
            .conversationGroupSideBar(barColor = barColor, narrowDrawer = narrowDrawer)
            .then(
                if (highlighted) {
                    Modifier
                        .clip(PersonaTheme.shapes.controlShape)
                        .border(Tokens.Space.xxs, palette.accent, PersonaTheme.shapes.controlShape)
                } else {
                    Modifier
                },
            )
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .testTag("sidebar-group-empty-${group.tag}"),
    ) {
        Text(
            text = stringResource(R.string.assistant_group_drop_here),
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** Long-press menu for a conversation group capsule: Edit group…, Move up, Move down, Ungroup. */
@Composable
internal fun ConversationGroupMenuSheet(
    group: ConversationGroup,
    groups: List<ConversationGroup>,
    onDismiss: () -> Unit,
    onEdit: () -> Unit,
    onMoveUp: () -> Unit,
    onMoveDown: () -> Unit,
    onUngroup: () -> Unit,
) {
    val index = groups.indexOfFirst { it.tag == group.tag }
    JActionSheet(
        title = group.tag,
        onDismiss = onDismiss,
        actions = listOf(
            JAction(
                label = stringResource(R.string.assistant_group_edit),
                icon = PersonaIcons.edit,
                onClick = onEdit,
            ),
            JAction(
                label = stringResource(R.string.assistant_group_move_up),
                icon = PersonaIcons.queueUp,
                enabled = index > 0,
                separatorBefore = true,
                onClick = onMoveUp,
            ),
            JAction(
                label = stringResource(R.string.assistant_group_move_down),
                icon = PersonaIcons.queueDown,
                enabled = index in 0 until groups.lastIndex,
                onClick = onMoveDown,
            ),
            JAction(
                label = stringResource(R.string.assistant_group_ungroup),
                icon = PersonaIcons.close,
                separatorBefore = true,
                onClick = onUngroup,
            ),
        ),
    )
}

/** Bottom sheet listing all groups with their color dots, checkmark on current group, and New group… at the bottom. */
@Composable
internal fun MoveToConversationGroupSheet(
    sessionTitle: String,
    groups: List<ConversationGroup>,
    currentGroupTag: String?,
    onDismiss: () -> Unit,
    onSelectGroup: (String) -> Unit,
    onNewGroup: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.assistant_group_move_to),
        scrollable = true,
    ) {
        Text(
            text = sessionTitle,
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(bottom = Tokens.Space.s),
        )
        groups.forEach { group ->
            val checked = group.tag == currentGroupTag
            val dotColor = palette.hue(conversationGroupHue(group.color)).dot
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = Tokens.MinTouch.android)
                    .clip(PersonaTheme.shapes.controlShape)
                    .clickable {
                        onDismiss()
                        if (!checked) onSelectGroup(group.tag)
                    }
                    .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                    .testTag("move-to-group-option-${group.tag}"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                Box(
                    modifier = Modifier
                        .size(Tokens.Size.dotL)
                        .clip(CircleShape)
                        .background(dotColor),
                )
                Text(
                    text = group.tag,
                    modifier = Modifier.weight(1f),
                    style = PersonaTheme.type.body,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (checked) {
                    JIcon(
                        icon = PersonaIcons.done,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = palette.accent,
                        decorative = true,
                    )
                }
            }
        }
        JDivider(Modifier.padding(vertical = Tokens.Space.xs))
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clip(PersonaTheme.shapes.controlShape)
                .clickable {
                    onDismiss()
                    onNewGroup()
                }
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                .testTag("move-to-group-new"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JIcon(
                icon = PersonaIcons.add,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = palette.ink2,
                decorative = true,
            )
            Text(
                text = stringResource(R.string.assistant_group_new),
                modifier = Modifier.weight(1f),
                style = PersonaTheme.type.body,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/** Target state for [ConversationGroupEditorSheet]: creating a new group for a chat or editing an existing group. */
internal sealed interface ConversationGroupEditorTarget {
    data class New(val chat: Session) : ConversationGroupEditorTarget
    data class Edit(val groupTag: String) : ConversationGroupEditorTarget
}

/**
 * Bottom sheet for creating or editing a sidebar conversation group (`DESIGN_SYSTEM.md` "New group / Edit group"):
 * - Name field with live max-length (32 code points) and duplicate-name checks.
 * - One-tap in-use ungrouped tag suggestions when creating a new group.
 * - 8-color semantic radio picker (applies immediately in Edit mode).
 * - Info hint when other ungrouped chats carrying that tag will join too.
 * - Move up / Move down / Ungroup actions in Edit mode.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ConversationGroupEditorSheet(
    target: ConversationGroupEditorTarget,
    groups: List<ConversationGroup>,
    conversations: List<Session>,
    pending: Boolean,
    onDismiss: () -> Unit,
    onCreate: (chat: Session, name: String, color: String) -> Unit,
    onRename: (from: String, to: String) -> Unit,
    onRecolor: (tag: String, color: String) -> Unit,
    onMove: (tag: String, targetIndex: Int) -> Unit,
    onUngroup: (tag: String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val editingTarget = target as? ConversationGroupEditorTarget.Edit
    val editingGroup = editingTarget?.let { t -> groups.firstOrNull { it.tag == t.groupTag } }
    if (editingTarget != null && editingGroup == null) {
        onDismiss()
        return
    }
    val editing = editingGroup != null
    var name by remember(target) { mutableStateOf(editingGroup?.tag.orEmpty()) }
    var color by remember(target, editingGroup?.color) {
        mutableStateOf(editingGroup?.color?.takeIf(String::isNotBlank) ?: nextConversationGroupColor(groups))
    }
    val trimmed = name.trim()
    val nameProblem = validateConversationGroupName(name, groups, editingTag = editingGroup?.tag)
    val errorText = when (nameProblem) {
        ConversationGroupNameProblem.TooLong ->
            stringResource(R.string.assistant_group_too_long, CONVERSATION_GROUP_NAME_MAX_CODE_POINTS)
        ConversationGroupNameProblem.Taken ->
            stringResource(R.string.assistant_group_name_taken)
        ConversationGroupNameProblem.Empty, null -> null
    }
    val suggestions = remember(editing, conversations, groups) {
        if (editing) emptyList() else ungroupedTagsInUse(conversations, groups, Session::tags)
    }
    val joiningCount = if (!editing && trimmed.isNotEmpty() && nameProblem == null) {
        countOtherUngroupedChatsJoining(
            conversations = conversations,
            targetId = (target as ConversationGroupEditorTarget.New).chat.sessionId,
            groups = groups,
            tag = trimmed,
            idOf = Session::sessionId,
            tagsOf = Session::tags,
        )
    } else 0
    val canSubmit = !pending && trimmed.isNotEmpty() && errorText == null

    fun submit() {
        if (!canSubmit) return
        when (target) {
            is ConversationGroupEditorTarget.New -> onCreate(target.chat, trimmed, color)
            is ConversationGroupEditorTarget.Edit -> {
                if (trimmed != target.groupTag) onRename(target.groupTag, trimmed)
            }
        }
        onDismiss()
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(if (editing) R.string.assistant_group_edit_title else R.string.assistant_group_new_title),
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .testTag(if (editing) "conversation-group-editor-edit" else "conversation-group-editor-new"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JTextField(
                value = name,
                onValueChange = { name = it },
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("conversation-group-name-field"),
                placeholder = stringResource(R.string.assistant_group_name_placeholder),
                singleLine = true,
                enabled = !pending,
                isError = errorText != null,
                supportingText = errorText,
                leading = PersonaIcons.filter,
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { submit() }),
                autofill = false,
            )

            if (!editing && trimmed.isEmpty() && suggestions.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    modifier = Modifier.testTag("conversation-group-suggestions"),
                ) {
                    suggestions.forEach { tag ->
                        Row(
                            modifier = Modifier
                                .heightIn(min = Tokens.MinTouch.android)
                                .clip(CircleShape)
                                .background(palette.surfaceStrong)
                                .clickable(enabled = !pending) { name = tag }
                                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
                                .testTag("conversation-group-suggestion-$tag"),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            Text(
                                text = tag,
                                style = PersonaTheme.type.caption,
                                color = palette.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(
                    text = stringResource(R.string.assistant_group_color),
                    style = PersonaTheme.type.caption.copy(fontWeight = FontWeight.SemiBold),
                    color = palette.ink2,
                )
                Column(
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    modifier = Modifier.fillMaxWidth().testTag("conversation-group-color-picker"),
                ) {
                    ConversationGroupColors.chunked(4).forEach { colorRow ->
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            colorRow.forEach { candidate ->
                                val isSelected = candidate == color
                                val hueColors = palette.hue(conversationGroupHue(candidate))
                                val label = stringResource(conversationGroupColorLabelRes(candidate))
                                Box(
                                    modifier = Modifier
                                        .size(Tokens.MinTouch.android)
                                        .clip(CircleShape)
                                        .semantics {
                                            contentDescription = label
                                            selected = isSelected
                                        }
                                        .clickable(enabled = !pending, role = Role.RadioButton) {
                                            color = candidate
                                            if (editing && editingGroup != null && candidate != editingGroup.color) {
                                                onRecolor(editingGroup.tag, candidate)
                                            }
                                        }
                                        .testTag("conversation-group-swatch-$candidate"),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(Tokens.Size.icon)
                                            .then(
                                                if (isSelected) {
                                                    Modifier
                                                        .border(Tokens.Space.xxs, hueColors.dot, CircleShape)
                                                        .padding(Tokens.Space.xs)
                                                } else {
                                                    Modifier
                                                },
                                            )
                                            .clip(CircleShape)
                                            .background(hueColors.dot),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        if (isSelected) {
                                            JIcon(
                                                icon = PersonaIcons.done,
                                                contentDescription = null,
                                                size = Tokens.Size.markXS,
                                                tint = hueColors.onDot,
                                                decorative = true,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (joiningCount > 0) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    modifier = Modifier.testTag("conversation-group-joining-hint"),
                ) {
                    JIcon(
                        icon = PersonaIcons.info,
                        contentDescription = null,
                        size = Tokens.Size.markXS,
                        tint = palette.ink3,
                        decorative = true,
                    )
                    Text(
                        text = pluralStringResource(R.plurals.assistant_group_others_join, joiningCount, joiningCount, trimmed),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
            }

            if (editing && editingGroup != null) {
                val index = groups.indexOfFirst { it.tag == editingGroup.tag }
                JDivider()
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    GroupEditorActionRow(
                        label = stringResource(R.string.assistant_group_move_up),
                        icon = PersonaIcons.queueUp,
                        enabled = !pending && index > 0,
                        testTag = "conversation-group-editor-move-up",
                        onClick = { onMove(editingGroup.tag, index - 1) },
                    )
                    GroupEditorActionRow(
                        label = stringResource(R.string.assistant_group_move_down),
                        icon = PersonaIcons.queueDown,
                        enabled = !pending && index in 0 until groups.lastIndex,
                        testTag = "conversation-group-editor-move-down",
                        onClick = { onMove(editingGroup.tag, index + 1) },
                    )
                    GroupEditorActionRow(
                        label = stringResource(R.string.assistant_group_ungroup),
                        icon = PersonaIcons.close,
                        enabled = !pending,
                        testTag = "conversation-group-editor-ungroup",
                        onClick = {
                            onUngroup(editingGroup.tag)
                            onDismiss()
                        },
                    )
                }
            }

            Spacer(Modifier.height(Tokens.Space.xs))
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(R.string.assistant_group_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("conversation-group-editor-cancel"),
                )
                JButton(
                    text = stringResource(if (editing) R.string.assistant_group_done else R.string.assistant_group_create),
                    onClick = ::submit,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = canSubmit,
                    modifier = Modifier.testTag("conversation-group-editor-submit"),
                )
            }
        }
    }
}

@Composable
private fun GroupEditorActionRow(
    label: String,
    icon: persona.core.designsystem.icons.PhIcon,
    enabled: Boolean,
    testTag: String,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .clickable(enabled = enabled, onClick = onClick)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .testTag(testTag),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        JIcon(
            icon = icon,
            contentDescription = null,
            size = Tokens.Size.iconXS,
            tint = if (enabled) palette.ink2 else palette.ink3,
            decorative = true,
        )
        Text(
            text = label,
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.body,
            color = if (enabled) palette.ink else palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
