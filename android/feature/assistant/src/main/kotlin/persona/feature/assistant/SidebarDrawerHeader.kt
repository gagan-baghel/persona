package persona.feature.assistant

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Session
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JBadge
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JSidebarFooterActions
import persona.core.designsystem.JSidebarNewChat
import persona.core.designsystem.JTag
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.LocalCompactSidebarHeader
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.foldToggle
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

/**
 * Single-line top bar for the narrow non-merged drawer across Glass, Brief, and Board, aligned with Web Mobile
 * (`Sidebar.tsx` narrow mode): compact assistant switcher on the left, search (`🔍`) and main conversation (`🏠`)
 * icon buttons on the right.
 */
@Composable
internal fun NarrowSidebarHead(
    assistantName: String,
    switcher: AssistantSwitcherSlot?,
    main: Session?,
    mainSelected: Boolean,
    searchActive: Boolean,
    onToggleSearch: () -> Unit,
    onMain: () -> Unit,
    onEndMain: (() -> Unit)?,
    onCopyMain: () -> Unit,
    onEditMainTags: (() -> Unit)?,
    onDiagnosticsMain: (() -> Unit)?,
    showMainShortcut: Boolean,
) {
    val headPadding = Modifier
        .padding(horizontal = Tokens.Space.s)
        .padding(top = Tokens.Space.s, bottom = Tokens.Space.xs)
    val trailing: @Composable () -> Unit = {
        NarrowSidebarHeaderTrailing(
            main = main,
            mainSelected = mainSelected,
            searchActive = searchActive,
            onToggleSearch = onToggleSearch,
            onMain = onMain,
            onEndMain = onEndMain,
            onCopyMain = onCopyMain,
            onEditMainTags = onEditMainTags,
            onDiagnosticsMain = onDiagnosticsMain,
            showMainShortcut = showMainShortcut,
        )
    }
    val plainHead: @Composable () -> Unit = {
        Row(
            Modifier.fillMaxWidth().then(headPadding),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = assistantName,
                modifier = Modifier.weight(1f),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.width(Tokens.Space.xs))
            trailing()
        }
    }
    CompositionLocalProvider(LocalCompactSidebarHeader provides true) {
        if (switcher != null) switcher(headPadding, trailing, plainHead) else plainHead()
    }
}

@Composable
private fun NarrowSidebarHeaderTrailing(
    main: Session?,
    mainSelected: Boolean,
    searchActive: Boolean,
    onToggleSearch: () -> Unit,
    onMain: () -> Unit,
    onEndMain: (() -> Unit)?,
    onCopyMain: () -> Unit,
    onEditMainTags: (() -> Unit)?,
    onDiagnosticsMain: (() -> Unit)?,
    showMainShortcut: Boolean,
) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        CompactSidebarIconButton(
            icon = PersonaIcons.search,
            contentDescription = stringResource(R.string.assistant_search_chats),
            selected = searchActive,
            onClick = onToggleSearch,
            modifier = Modifier.testTag("sidebar-header-search"),
        )
        if (showMainShortcut) NarrowMainChatButton(
            main = main,
            selected = mainSelected,
            onMain = onMain,
            onEnd = onEndMain,
            onCopy = onCopyMain,
            onEditTags = onEditMainTags,
            onDiagnostics = onDiagnosticsMain,
        )
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun NarrowMainChatButton(
    main: Session?,
    selected: Boolean,
    onMain: () -> Unit,
    onEnd: (() -> Unit)?,
    onCopy: () -> Unit,
    onEditTags: (() -> Unit)?,
    onDiagnostics: (() -> Unit)?,
) {
    var menu by remember { mutableStateOf(false) }
    val palette = PersonaTheme.palette
    val status = main?.conversationStatus()
    val pending = main?.pendingInteractions ?: 0
    val title = stringResource(R.string.assistant_main_conversation)
    val actionsLabel = stringResource(R.string.assistant_conversation_actions)
    val visualSize = Tokens.Space.xxl + Tokens.Space.xs
    Box(
        modifier = Modifier
            .testTag("sidebar-header-main")
            .defaultMinSize(minWidth = Tokens.MinTouch.android, minHeight = Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .combinedClickable(
                role = Role.Button,
                onClick = onMain,
                onLongClick = main?.let { { menu = true } },
            )
            .semantics {
                contentDescription = title
                this.selected = selected
                if (main != null) {
                    customActions = listOf(CustomAccessibilityAction(actionsLabel) { menu = true; true })
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(visualSize)
                .clip(PersonaTheme.shapes.controlShape)
                .then(if (selected) Modifier.background(palette.surfaceStrong) else Modifier),
            contentAlignment = Alignment.Center,
        ) {
            JIcon(
                icon = PersonaIcons.home,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = if (selected) palette.ink else palette.ink2,
            )
        }
        when {
            pending > 0 -> JBadge(pending, Modifier.align(Alignment.TopEnd))
            status == Status.Working || status == Status.NeedsYou || status == Status.Unread -> JStatusDot(
                status = status,
                modifier = Modifier.align(Alignment.TopEnd).padding(top = Tokens.Space.xs, end = Tokens.Space.xs),
                size = Tokens.Size.dotS,
                spinning = status == Status.Working,
                breathes = false,
            )
        }
    }
    if (menu && main != null) {
        JActionSheet(
            title = title,
            onDismiss = { menu = false },
            actions = conversationActions(
                resources = LocalResources.current,
                leader = false,
                live = main.isLive,
                onLeader = null,
                onCopy = onCopy,
                onEnd = onEnd,
                onEditTags = onEditTags,
                onDiagnostics = onDiagnostics,
                glass = true,
            ),
        )
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun CompactSidebarIconButton(
    icon: PhIcon,
    contentDescription: String,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val visualSize = Tokens.Space.xxl + Tokens.Space.xs
    Box(
        modifier = modifier
            .defaultMinSize(minWidth = Tokens.MinTouch.android, minHeight = Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .combinedClickable(role = Role.Button, onClick = onClick)
            .semantics {
                this.contentDescription = contentDescription
            },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(visualSize)
                .clip(PersonaTheme.shapes.controlShape)
                .then(if (selected) Modifier.background(palette.surfaceStrong) else Modifier),
            contentAlignment = Alignment.Center,
        ) {
            JIcon(
                icon = icon,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = if (selected) palette.ink else palette.ink2,
            )
        }
    }
}

/** Toggleable inline chat search field under the narrow drawer header; auto-focuses when opened by tapping search. */
@Composable
internal fun NarrowSidebarInlineSearch(
    query: String,
    onQuery: (String) -> Unit,
    requestFocus: Boolean,
    onClearAndHide: () -> Unit,
) {
    val focusRequester = remember { FocusRequester() }
    LaunchedEffect(requestFocus) {
        if (requestFocus) try { focusRequester.requestFocus() } catch (_: IllegalStateException) {}
    }
    JSearchField(
        query = query,
        onQueryChange = onQuery,
        placeholder = stringResource(R.string.assistant_search_chats),
        modifier = Modifier
            .fillMaxWidth()
            .padding(bottom = Tokens.Space.xs)
            .focusRequester(focusRequester)
            .testTag("sidebar-inline-search"),
        onClear = onClearAndHide,
    )
}

/**
 * Edge-triggered fold state for the narrow drawer's "Persona Chats" section (aligned with `web/src/lib/use-folded.ts`):
 * - Transitioning into an active non-main chat (`holdsActiveChat: false -> true`) temporarily holds the section open
 *   without overwriting persisted [chatsFolded].
 * - Leaving that chat or navigating to a place root (`shadeConversations == false`) clears `heldOpen` so the stored
 *   fold choice takes effect again.
 * - Tapping the header while not [forceOpen] toggles the currently visible state (`nextFolded = open`), clears
 *   `heldOpen`, and persists `nextFolded`, so users can collapse the section even while viewing a non-main chat.
 * - While [forceOpen] (arranging or inline search active), tapping the header is a no-op and never flips persisted state.
 */
internal class NarrowChatsFoldState(
    val open: Boolean,
    val toggle: () -> Unit,
)

@Composable
internal fun rememberNarrowChatsFoldState(
    chatsFolded: Boolean,
    onChatsFoldedChange: (Boolean) -> Unit,
    holdsActiveChat: Boolean,
    forceOpen: Boolean,
): NarrowChatsFoldState {
    var heldOpen by remember { mutableStateOf(holdsActiveChat) }
    var lastHoldsActive by remember { mutableStateOf(holdsActiveChat) }
    if (lastHoldsActive != holdsActiveChat) {
        lastHoldsActive = holdsActiveChat
        heldOpen = holdsActiveChat
    }
    val open = forceOpen || heldOpen || !chatsFolded
    return NarrowChatsFoldState(
        open = open,
        toggle = {
            if (!forceOpen) {
                val nextFolded = open
                heldOpen = false
                onChatsFoldedChange(nextFolded)
            }
        },
    )
}

/** Folded summary shown on the narrow "Persona Chats" header while collapsed (working, needs-you, unread). */
internal data class SidebarChatsFoldSummary(
    val working: Boolean = false,
    val needsYou: Int = 0,
    val unread: Int = 0,
) {
    val hasAny: Boolean get() = working || needsYou > 0 || unread > 0
}

internal fun sidebarChatsFoldSummary(groups: ConversationGroups): SidebarChatsFoldSummary {
    val grouped = groups.sidebarGroups.flatMap { it.items }
    val listed = (groups.directions + groups.pinned + grouped + groups.recent.ifEmpty { if (grouped.isEmpty()) groups.others else emptyList() })
        .filterNot { groups.main != null && it.key == groups.main.key }
        .distinctBy { it.key }
    val leaderNeedsYou = groups.directions.sumOf { groups.counts[it.sessionId]?.needsYou ?: 0 }
    val leaderWorking = groups.directions.any { groups.counts[it.sessionId]?.running == true }
    var working = leaderWorking
    var directNeedsYou = 0
    var unread = 0
    for (session in listed) {
        if (session.sessionId in groups.externalDirections) continue
        if (groups.conversationHome(session)?.running == true) working = true
        when (session.conversationStatus()) {
            Status.Working -> working = true
            Status.NeedsYou -> if ((groups.counts[session.sessionId]?.needsYou ?: 0) == 0) directNeedsYou++
            Status.Unread -> unread++
            else -> Unit
        }
    }
    return SidebarChatsFoldSummary(
        working = working,
        needsYou = leaderNeedsYou + directNeedsYou,
        unread = unread,
    )
}

/**
 * Hairline divider + collapsible "Persona Chats" section header with folded summary and trailing compose icon (`📝`),
 * replacing the narrow drawer bottom capsule footer (aligned with Web `Sidebar.tsx` + `SectionAdd`).
 */
@Composable
internal fun NarrowChatsSectionHeader(
    open: Boolean,
    summary: SidebarChatsFoldSummary,
    onToggle: () -> Unit,
    onNew: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(Modifier.fillMaxWidth()) {
        JDivider(Modifier.padding(vertical = Tokens.Space.xs))
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = Tokens.MinTouch.android)
                    .clip(PersonaTheme.shapes.controlShape)
                    .foldToggle(open = open, onToggle = onToggle)
                    .semantics { heading() }
                    .testTag("sidebar-chats-heading")
                    .padding(horizontal = Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = stringResource(R.string.assistant_sidebar_chats),
                    modifier = Modifier.weight(1f, fill = false),
                    style = PersonaTheme.type.headline,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                JIcon(
                    icon = if (open) PersonaIcons.expand else PersonaIcons.disclosure,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.ink3,
                    decorative = true,
                )
            }
            if (!open && summary.hasAny) {
                Row(
                    modifier = Modifier
                        .testTag("sidebar-chats-folded-summary")
                        .padding(end = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (summary.working) {
                        JStatusDot(Status.Working, size = Tokens.Size.dotS, spinning = true, breathes = false)
                    }
                    if (summary.needsYou > 0) {
                        JBadge(summary.needsYou)
                    }
                    if (summary.unread > 0) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                        ) {
                            JStatusDot(Status.Unread, size = Tokens.Size.dotS, breathes = false)
                            Text(
                                text = summary.unread.toString(),
                                style = PersonaTheme.type.micro,
                                color = palette.status(Status.Unread).text,
                                maxLines = 1,
                            )
                        }
                    }
                }
            }
            CompactSidebarIconButton(
                icon = PersonaIcons.compose,
                contentDescription = stringResource(R.string.assistant_new_conversation),
                selected = false,
                onClick = onNew,
                modifier = Modifier.testTag("sidebar-new-chat"),
            )
        }
    }
}

/** Non-narrow sidebar header (regular-window column and Merged sidebar), keeping existing full-search and fold controls. */
@Composable
internal fun WideSidebarHead(
    assistantName: String,
    switcher: AssistantSwitcherSlot?,
    drawer: Boolean,
    merged: Boolean,
    searchInHead: Boolean,
    onFullSearch: () -> Unit,
    onFoldColumn: (() -> Unit)?,
) {
    val headPadding = Modifier
        .padding(horizontal = if (drawer) Tokens.Space.l else Tokens.Space.xs)
        .padding(top = Tokens.Space.s)
    val headTrailing: (@Composable () -> Unit)? = if (searchInHead || onFoldColumn != null) ({
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            if (searchInHead) {
                JIconButton(
                    icon = PersonaIcons.search,
                    contentDescription = stringResource(R.string.assistant_search_chats),
                    onClick = onFullSearch,
                    raised = true,
                )
            }
            onFoldColumn?.let { onFold ->
                JIconButton(
                    icon = PersonaIcons.sidebar,
                    contentDescription = stringResource(R.string.assistant_hide_sidebar),
                    onClick = onFold,
                    raised = true,
                )
            }
        }
    }) else null
    val plainHead: @Composable () -> Unit = {
        if (headTrailing != null || merged) {
            Row(
                modifier = Modifier.fillMaxWidth().then(headPadding),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = assistantName,
                    style = PersonaTheme.type.largeTitle,
                    color = PersonaTheme.palette.ink,
                    modifier = Modifier.weight(1f),
                )
                headTrailing?.invoke()
            }
        }
    }
    if (switcher != null) switcher(headPadding, headTrailing, plainHead) else plainHead()
}

/** Bottom footer for Merged and wide-column sidebars (omitted in the narrow non-merged drawer). */
@Composable
internal fun SidebarDrawerFooter(
    drawer: Boolean,
    merged: MergedSidebarContent?,
    onNew: () -> Unit,
    onFullSearch: () -> Unit,
    onSettings: () -> Unit,
    settingsCount: Int,
    settingsDot: Boolean,
    settingsBadge: String?,
) {
    merged?.usage?.invoke()
    val footerPadding = Modifier
        .then(if (drawer) Modifier.padding(horizontal = Tokens.Space.l) else Modifier)
        .padding(vertical = if (drawer) Tokens.Space.m else Tokens.Space.s)
    val newChatLabel = stringResource(R.string.assistant_new_conversation)
    val settings: @Composable () -> Unit = {
        Box {
            JIconButton(
                icon = PersonaIcons.settings,
                contentDescription = stringResource(R.string.assistant_open_settings),
                onClick = onSettings,
                raised = drawer && merged == null,
            )
            when {
                settingsBadge != null -> JTag(settingsBadge, Modifier.align(Alignment.TopEnd))
                settingsCount > 0 -> JBadge(settingsCount, Modifier.align(Alignment.TopEnd))
                settingsDot -> JStatusDot(Status.NeedsYou, Modifier.align(Alignment.TopEnd), breathes = false)
            }
        }
    }
    if (merged != null) {
        JSidebarFooterActions(newChatLabel, onNew, footerPadding) {
            JIconButton(
                icon = PersonaIcons.search,
                contentDescription = stringResource(R.string.assistant_sidebar_search),
                onClick = onFullSearch,
                raised = false,
            )
            settings()
        }
    } else {
        Row(footerPadding, verticalAlignment = Alignment.CenterVertically) {
            JSidebarNewChat(newChatLabel, onNew, if (drawer) Modifier else Modifier.weight(1f))
            if (drawer) Spacer(Modifier.weight(1f))
            settings()
        }
    }
}

/** Dispatches the narrow Web-Mobile single-row head + toggleable inline search, or the wide/Merged head. */
@Composable
internal fun SidebarDrawerTopBar(
    narrowDrawer: Boolean,
    assistantName: String,
    switcher: AssistantSwitcherSlot?,
    drawer: Boolean,
    merged: Boolean,
    searchInHead: Boolean,
    arranging: Boolean,
    onExitArrange: () -> Unit,
    query: String,
    onQuery: (String) -> Unit,
    searchVisible: Boolean,
    onSearchVisibleChange: (Boolean) -> Unit,
    main: Session?,
    mainSelected: Boolean,
    onMain: () -> Unit,
    onEndMain: (() -> Unit)?,
    onCopyMain: () -> Unit,
    onEditMainTags: (() -> Unit)?,
    onDiagnosticsMain: (() -> Unit)?,
    onFullSearch: () -> Unit,
    onFoldColumn: (() -> Unit)?,
    showMainShortcut: Boolean = true,
) {
    LaunchedEffect(arranging) {
        if (arranging && searchVisible) onSearchVisibleChange(false)
    }
    if (narrowDrawer) {
        NarrowSidebarHead(
            assistantName = assistantName,
            switcher = switcher,
            main = main,
            mainSelected = mainSelected,
            searchActive = !arranging && (searchVisible || query.isNotBlank()),
            onToggleSearch = {
                if (!arranging && (searchVisible || query.isNotBlank())) {
                    onSearchVisibleChange(false)
                    if (query.isNotEmpty()) onQuery("")
                } else {
                    if (arranging) onExitArrange()
                    onSearchVisibleChange(true)
                }
            },
            onMain = onMain,
            onEndMain = onEndMain,
            onCopyMain = onCopyMain,
            onEditMainTags = onEditMainTags,
            onDiagnosticsMain = onDiagnosticsMain,
            showMainShortcut = showMainShortcut,
        )
        if (!arranging && (searchVisible || query.isNotBlank())) {
            NarrowSidebarInlineSearch(
                query = query,
                onQuery = onQuery,
                requestFocus = searchVisible,
                onClearAndHide = {
                    onQuery("")
                    onSearchVisibleChange(false)
                },
            )
        }
    } else {
        WideSidebarHead(
            assistantName = assistantName,
            switcher = switcher,
            drawer = drawer,
            merged = merged,
            searchInHead = searchInHead,
            onFullSearch = onFullSearch,
            onFoldColumn = onFoldColumn,
        )
    }
}
