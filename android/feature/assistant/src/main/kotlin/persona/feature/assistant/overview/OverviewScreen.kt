package persona.feature.assistant.overview

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.launch
import persona.core.contracts.ExtensionUiEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ExtensionUi
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewNavigationState
import persona.core.contracts.api.OverviewNavigationStore
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.designsystem.Ambience
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalWindowLayout
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.ExtensionUiRoute
import persona.core.domain.navigation.ArrangedOverviewItem
import persona.core.domain.navigation.OverviewRun
import persona.core.domain.navigation.OverviewSectionId
import persona.core.domain.navigation.arrangeOverview
import persona.core.domain.navigation.changeOverviewEntry
import persona.core.domain.navigation.entriesOf
import persona.core.domain.navigation.halvesPaired
import persona.core.domain.navigation.moveOverviewEntry
import persona.core.domain.navigation.overviewRuns
import persona.core.domain.navigation.writtenOverviewPrefs
import persona.core.domain.tasks.OverviewActiveItem
import persona.core.domain.tasks.OverviewGreetingBucket
import persona.core.domain.tasks.OverviewSnapshot
import persona.core.domain.tasks.OverviewUnreadItem
import persona.core.domain.tasks.overviewGreetingBucket
import persona.feature.assistant.NeedsYouLine
import persona.feature.assistant.R

/** Navigation callbacks invoked when tapping items inside [OverviewScreen]. */
data class OverviewActions(
    val onOpenMainChat: () -> Unit = {},
    val onOpenTodo: (String) -> Unit = {},
    val onOpenTodos: () -> Unit = {},
    val onOpenAgent: (SessionKey) -> Unit = {},
    val onOpenAgents: () -> Unit = {},
    val onOpenInboxItem: (String) -> Unit = {},
    val onOpenInbox: () -> Unit = {},
    val onOpenNeedsYouLine: (NeedsYouLine) -> Unit = {},
    val onOpenExtensionRoute: (ExtensionUiRoute) -> Unit = {},
    val onAnswerDecision: OverviewDecisionSubmitter? = null,
    val onDeclineBlockedDecision: OverviewBlockedDecliner? = null,
    val onOpenTerminal: ((SessionKey) -> Unit)? = null,
    val sendReceipts: TodoSendReceiptSource? = null,
)

/**
 * Android Global Overview Home screen aligned with Web (`Home.tsx`, `OverviewBody.tsx`,
 * `OverviewNeedsYouDecisions.tsx`, `OverviewArrange.tsx`, `overview-cards.ts`).
 */
@Composable
fun OverviewScreen(
    snapshot: OverviewSnapshot,
    needsYouLines: List<NeedsYouLine>,
    extensionCards: List<ExtensionUiPlace>,
    extensionUi: ExtensionUi?,
    actions: OverviewActions,
    modifier: Modifier = Modifier,
    extensionInvalidations: Flow<ExtensionUiEvent> = emptyFlow(),
    navigationStore: OverviewNavigationStore? = LocalOverviewNavigationStore.current,
    foldStore: OverviewFoldStateStore? = null,
    scopeKey: String = "default",
    onBack: (() -> Unit)? = null,
    now: ZonedDateTime = ZonedDateTime.now(),
) {
    val context = LocalContext.current
    val resolvedFoldStore = foldStore ?: remember(context, scopeKey) { SharedPrefsOverviewFoldStore(context, scopeKey) }
    val navState by (navigationStore?.state ?: remember { kotlinx.coroutines.flow.MutableStateFlow(OverviewNavigationState()) })
        .collectAsState()
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val undoStaleText = stringResource(R.string.assistant_overview_arrange_undo_stale)

    var arranging by rememberSaveable { mutableStateOf(false) }
    var resetBackup by remember { mutableStateOf<Pair<Long, List<OverviewEntry>>?>(null) }

    val sectionFolded = remember(resolvedFoldStore) {
        mutableStateMapOf<OverviewSectionId, Boolean>().apply {
            OverviewSectionId.entries.forEach { put(it, resolvedFoldStore.isSectionFolded(it)) }
        }
    }
    var cardsFolded by remember(resolvedFoldStore) { mutableStateOf(resolvedFoldStore.isCardsFolded()) }

    LaunchedEffect(navState.revision) {
        val backup = resetBackup
        if (backup != null && navState.revision != backup.first) {
            resetBackup = null
        }
    }

    val arranged = remember(extensionCards, navState.entries) {
        arrangeOverview(
            cards = extensionCards,
            prefs = navState.entries,
            extensionOf = { it.extension },
            idOf = { it.id },
            isExtensionSlot = { it.placement == "overview_card" },
        )
    }
    val runs = remember(arranged) { overviewRuns(arranged) }

    val needsCount = snapshot.decisions.size + needsYouLines.size
    val unreadCount = snapshot.unread.size
    val activeCount = snapshot.active.size
    val ambience = when {
        needsCount > 0 -> Ambience.NeedsYou
        activeCount > 0 -> Ambience.Working
        else -> Ambience.Calm
    }
    val wide = LocalWindowLayout.current.regular

    fun commitEdit(transform: (List<OverviewEntry>) -> List<OverviewEntry>) {
        val base = entriesOf(arranged)
        val edited = transform(base)
        val next = writtenOverviewPrefs(arranged, edited, navState.entries)
        resetBackup = null
        scope.launch { navigationStore?.update(next) }
    }

    fun handleReset() {
        val prior = navState.entries
        scope.launch {
            navigationStore?.reset()
            val afterRevision = navigationStore?.state?.value?.revision ?: navState.revision
            resetBackup = afterRevision to prior
        }
    }

    fun handleUndoReset() {
        val backup = resetBackup ?: return
        val currentRev = navigationStore?.state?.value?.revision ?: navState.revision
        if (currentRev != backup.first) {
            resetBackup = null
            feedback?.notice(undoStaleText, FeedbackStyle.Error)
            return
        }
        resetBackup = null
        scope.launch { navigationStore?.update(backup.second) }
    }

    val anyVisibleSectionHasContent = runs.any { run ->
        when (run) {
            is OverviewRun.Section -> !run.hidden && when (run.section) {
                OverviewSectionId.NeedsYou -> needsCount > 0
                OverviewSectionId.Unread -> unreadCount > 0
                OverviewSectionId.Active -> activeCount > 0
            }
            is OverviewRun.Cards -> run.cards.any { !it.hidden }
        }
    }

    JListPage(
        title = stringResource(R.string.assistant_overview_title),
        modifier = modifier.testTag("overview-screen"),
        onBack = onBack,
        ambience = ambience,
        largeTitle = false,
        actions = {
            JIconButton(
                icon = PersonaIcons.options,
                contentDescription = stringResource(R.string.assistant_overview_arrange_title),
                onClick = { arranging = !arranging },
                modifier = Modifier.testTag("overview-arrange-button"),
                selected = arranging,
            )
        },
    ) {
        item(key = "overview-greeting") {
            OverviewGreetingHeader(
                now = now,
                needsCount = needsCount,
                unreadCount = unreadCount,
                activeCount = activeCount,
                onOpenMainChat = actions.onOpenMainChat,
            )
        }

        if (arranging) {
            item(key = "overview-arrange-head") {
                OverviewArrangeHeader(
                    navState = navState,
                    canUndoReset = resetBackup != null,
                    onReset = ::handleReset,
                    onUndoReset = ::handleUndoReset,
                    onDone = { arranging = false },
                )
            }
            overviewArrangeItems(
                arranged = arranged,
                readOnly = navState.syncStatus == NavigationSyncStatus.ReadOnly,
                onMove = { key, delta -> commitEdit { moveOverviewEntry(it, key, delta) } },
                onToggleVisible = { key, visible -> commitEdit { changeOverviewEntry(it, key, hidden = !visible) } },
                onSpanChange = { key, span -> commitEdit { changeOverviewEntry(it, key, span = span) } },
            )
        } else {
            runs.forEach { run ->
                when (run) {
                    is OverviewRun.Section -> if (!run.hidden) {
                        val isOpen = sectionFolded[run.section] != true
                        val toggleFold = {
                            val nextFolded = isOpen
                            sectionFolded[run.section] = nextFolded
                            resolvedFoldStore.setSectionFolded(run.section, nextFolded)
                        }
                        when (run.section) {
                            OverviewSectionId.NeedsYou -> overviewNeedsYouSection(
                                decisions = snapshot.decisions,
                                lines = needsYouLines,
                                open = isOpen,
                                onToggle = toggleFold,
                                actions = actions,
                            )
                            OverviewSectionId.Unread -> overviewUnreadSection(
                                items = snapshot.unread,
                                open = isOpen,
                                onToggle = toggleFold,
                                actions = actions,
                            )
                            OverviewSectionId.Active -> overviewActiveSection(
                                items = snapshot.active,
                                open = isOpen,
                                onToggle = toggleFold,
                                actions = actions,
                            )
                        }
                    }
                    is OverviewRun.Cards -> {
                        val visibleCards = run.cards.filterNot { it.hidden }
                        if (visibleCards.isNotEmpty() && extensionUi != null) {
                            overviewExtensionCardsRun(
                                runKey = run.key,
                                cards = visibleCards,
                                wide = wide,
                                open = !cardsFolded,
                                onToggle = {
                                    cardsFolded = !cardsFolded
                                    resolvedFoldStore.setCardsFolded(cardsFolded)
                                },
                                extensionUi = extensionUi,
                                invalidations = extensionInvalidations,
                                onOpenRoute = actions.onOpenExtensionRoute,
                            )
                        }
                    }
                }
            }

            if (!anyVisibleSectionHasContent) {
                item(key = "overview-empty") {
                    JEmptyState(
                        title = stringResource(R.string.assistant_overview_empty_title),
                        description = stringResource(R.string.assistant_overview_empty_detail),
                        icon = PersonaIcons.home,
                        modifier = Modifier.testTag("overview-empty-state"),
                        action = {
                            JButton(
                                text = stringResource(R.string.assistant_overview_open_main_chat),
                                onClick = actions.onOpenMainChat,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                            )
                        },
                    )
                }
            }
        }
    }
}

@Composable
private fun OverviewGreetingHeader(
    now: ZonedDateTime,
    needsCount: Int,
    unreadCount: Int,
    activeCount: Int,
    onOpenMainChat: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val greetingRes = when (overviewGreetingBucket(now.hour)) {
        OverviewGreetingBucket.LateNight -> R.string.assistant_overview_greeting_late
        OverviewGreetingBucket.Morning -> R.string.assistant_overview_greeting_morning
        OverviewGreetingBucket.Noon -> R.string.assistant_overview_greeting_noon
        OverviewGreetingBucket.Afternoon -> R.string.assistant_overview_greeting_afternoon
        OverviewGreetingBucket.Evening -> R.string.assistant_overview_greeting_evening
    }
    val dateText = remember(now.toLocalDate()) {
        DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(Locale.getDefault()).format(now)
    }
    val parts = buildList {
        if (needsCount > 0) add(pluralStringResource(R.plurals.assistant_overview_summary_needs_you, needsCount, needsCount))
        if (unreadCount > 0) add(pluralStringResource(R.plurals.assistant_overview_summary_unread, unreadCount, unreadCount))
        if (activeCount > 0) add(pluralStringResource(R.plurals.assistant_overview_summary_active, activeCount, activeCount))
    }
    val separator = stringResource(R.string.assistant_overview_summary_separator)
    val headline = if (parts.isEmpty()) {
        stringResource(R.string.assistant_overview_headline_quiet)
    } else {
        parts.joinToString(separator)
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("overview-greeting-header"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Text(
            text = "${stringResource(greetingRes)} · $dateText",
            style = type.caption,
            color = palette.ink3,
        )
        Text(
            text = headline,
            style = type.title,
            color = palette.ink,
        )
        if (needsCount > 0) {
            JTextButton(
                text = stringResource(R.string.assistant_overview_open_main_chat),
                onClick = onOpenMainChat,
                icon = PersonaIcons.conversation,
            )
        }
    }
}

private fun LazyListScope.overviewArrangeItems(
    arranged: List<ArrangedOverviewItem<ExtensionUiPlace>>,
    readOnly: Boolean,
    onMove: (key: String, delta: Int) -> Unit,
    onToggleVisible: (key: String, visible: Boolean) -> Unit,
    onSpanChange: (key: String, span: OverviewCardSpan) -> Unit,
) {
    arranged.forEachIndexed { index, item ->
        item(key = "arrange-${item.key}") {
            when (item) {
                is ArrangedOverviewItem.Section -> OverviewArrangeSectionBar(
                    item = item,
                    index = index,
                    totalCount = arranged.size,
                    readOnly = readOnly,
                    onMove = { delta -> onMove(item.key, delta) },
                    onToggleVisible = { visible -> onToggleVisible(item.key, visible) },
                )
                is ArrangedOverviewItem.Card -> OverviewArrangeCardBar(
                    item = item,
                    index = index,
                    totalCount = arranged.size,
                    readOnly = readOnly,
                    onMove = { delta -> onMove(item.key, delta) },
                    onToggleVisible = { visible -> onToggleVisible(item.key, visible) },
                    onSpanChange = { span -> onSpanChange(item.key, span) },
                )
            }
        }
    }
}

private fun LazyListScope.overviewUnreadSection(
    items: List<OverviewUnreadItem>,
    open: Boolean,
    onToggle: () -> Unit,
    actions: OverviewActions,
) {
    if (items.isEmpty()) return
    item(key = "overview-header-unread") {
        JSectionHeader(
            title = stringResource(R.string.assistant_overview_section_unread),
            modifier = Modifier.testTag("overview-section-header-unread"),
            count = items.size,
            status = Status.Unread,
            countTone = Status.Unread,
            open = open,
            onClick = onToggle,
        ) {
            JTextButton(stringResource(R.string.assistant_overview_see_all), actions.onOpenInbox)
        }
    }
    if (!open) return
    items.forEachIndexed { index, item ->
        item(key = item.key) {
            JGroupItem(GroupPosition.of(index, items.size)) {
                OverviewUnreadRow(item, actions)
            }
        }
    }
}

@Composable
private fun OverviewUnreadRow(item: OverviewUnreadItem, actions: OverviewActions) {
    val palette = PersonaTheme.palette
    when (item) {
        is OverviewUnreadItem.Agent -> {
            val title = item.session.title.takeIf { it.isNotBlank() }
                ?: item.session.cwd.trimEnd('/').substringAfterLast('/').takeIf { it.isNotBlank() }
                ?: stringResource(R.string.assistant_needs_you_agent)
            val baseSub = if (item.unreadSides > 0) {
                pluralStringResource(R.plurals.assistant_overview_unread_sides, item.unreadSides, item.unreadSides)
            } else {
                stringResource(R.string.assistant_overview_unread_agent_subtitle)
            }
            val subtitle = listOfNotNull(item.machineName?.takeIf { it.isNotBlank() }, baseSub).joinToString(" · ")
            JRow(
                title = title,
                subtitle = subtitle,
                subtitleLines = 1,
                modifier = Modifier.testTag("overview-unread-agent-${item.session.sessionId}"),
                onClick = { actions.onOpenAgent(item.session.key) },
                leading = { JIcon(PersonaIcons.agents, null, tint = palette.status(Status.Unread).dot) },
                trailing = { JStatusDot(Status.Unread, breathes = false) },
            )
        }
        is OverviewUnreadItem.Inbox -> {
            val title = item.item.title.ifBlank {
                item.item.sender?.takeIf { it.isNotBlank() }
                    ?: stringResource(if (item.lark) R.string.assistant_source_lark else R.string.assistant_source_mail)
            }
            val subtitle = item.item.summary?.takeIf { it.isNotBlank() } ?: item.item.preview.ifBlank { null }
            val icon = when {
                item.item.kind == "doc" -> PersonaIcons.document
                item.lark -> PersonaIcons.feishuChats
                else -> PersonaIcons.mail
            }
            JRow(
                title = title,
                subtitle = subtitle,
                subtitleLines = 1,
                modifier = Modifier.testTag("overview-unread-inbox-${item.item.id}"),
                onClick = { actions.onOpenInboxItem(item.item.id) },
                leading = { JIcon(icon, null, tint = palette.ink2) },
            )
        }
        is OverviewUnreadItem.TodoFinished -> {
            JRow(
                title = item.todo.title,
                subtitle = stringResource(R.string.assistant_overview_unread_todo_subtitle),
                subtitleLines = 1,
                modifier = Modifier.testTag("overview-unread-todo-${item.todo.id}"),
                onClick = { actions.onOpenTodo(item.todo.id) },
                leading = { JIcon(PersonaIcons.done, null, tint = palette.done.dot) },
            )
        }
    }
}

private fun LazyListScope.overviewActiveSection(
    items: List<OverviewActiveItem>,
    open: Boolean,
    onToggle: () -> Unit,
    actions: OverviewActions,
) {
    if (items.isEmpty()) return
    item(key = "overview-header-active") {
        JSectionHeader(
            title = stringResource(R.string.assistant_overview_section_active),
            modifier = Modifier.testTag("overview-section-header-working"),
            count = items.size,
            status = Status.Working,
            countTone = Status.Working,
            open = open,
            onClick = onToggle,
        ) {
            JTextButton(stringResource(R.string.assistant_overview_see_all), actions.onOpenAgents)
        }
    }
    if (!open) return
    items.forEachIndexed { index, item ->
        item(key = item.key) {
            JGroupItem(GroupPosition.of(index, items.size)) {
                OverviewActiveRow(item, actions)
            }
        }
    }
}

@Composable
private fun OverviewActiveRow(item: OverviewActiveItem, actions: OverviewActions) {
    val palette = PersonaTheme.palette
    when (item) {
        is OverviewActiveItem.Agent -> {
            val title = item.session.title.takeIf { it.isNotBlank() }
                ?: item.session.cwd.trimEnd('/').substringAfterLast('/').takeIf { it.isNotBlank() }
                ?: stringResource(R.string.assistant_needs_you_agent)
            val subtitle = listOfNotNull(
                item.machineName?.takeIf { it.isNotBlank() },
                stringResource(R.string.assistant_overview_active_agent_subtitle),
            ).joinToString(" · ")
            JRow(
                title = title,
                subtitle = subtitle,
                subtitleLines = 1,
                modifier = Modifier.testTag("overview-active-agent-${item.session.sessionId}"),
                onClick = { actions.onOpenAgent(item.session.key) },
                leading = { JIcon(PersonaIcons.working, null, tint = palette.working.dot) },
                trailing = { JStatusDot(Status.Working) },
            )
        }
        is OverviewActiveItem.TodoActive -> {
            val subtitle = if (item.stepsTotal > 0) {
                stringResource(R.string.assistant_overview_active_todo_steps, item.stepsDone, item.stepsTotal)
            } else {
                item.agentTitle ?: stringResource(R.string.assistant_overview_active_todo_running)
            }
            JRow(
                title = item.todo.title,
                subtitle = subtitle,
                subtitleLines = 1,
                modifier = Modifier.testTag("overview-active-todo-${item.todo.id}"),
                onClick = { actions.onOpenTodo(item.todo.id) },
                leading = { JIcon(PersonaIcons.inProgress, null, tint = palette.working.dot) },
                trailing = { JStatusDot(Status.Working) },
            )
        }
    }
}

private fun LazyListScope.overviewExtensionCardsRun(
    runKey: String,
    cards: List<ArrangedOverviewItem.Card<ExtensionUiPlace>>,
    wide: Boolean,
    open: Boolean,
    onToggle: () -> Unit,
    extensionUi: ExtensionUi,
    invalidations: Flow<ExtensionUiEvent>,
    onOpenRoute: (ExtensionUiRoute) -> Unit,
) {
    item(key = "$runKey-header") {
        JSectionHeader(
            title = stringResource(R.string.assistant_overview_section_extensions),
            modifier = Modifier.testTag("overview-section-header-extensions-$runKey"),
            count = cards.size,
            open = open,
            onClick = onToggle,
        )
    }
    if (!open) return

    val pairHalves = wide && halvesPaired(cards)
    if (!pairHalves) {
        cards.forEach { cardItem ->
            item(key = "overview-card-${cardItem.key}") {
                OverviewExtensionCard(
                    api = extensionUi,
                    place = cardItem.card,
                    onOpenRoute = onOpenRoute,
                    invalidations = invalidations,
                )
            }
        }
        return
    }

    // Wide/tablet layout: pair consecutive half-width cards side by side; full-width cards span the row.
    val rows = buildCardRows(cards)
    rows.forEachIndexed { rowIdx, row ->
        item(key = "$runKey-row-$rowIdx-${row.joinToString("-") { it.key }}") {
            if (row.size == 1) {
                OverviewExtensionCard(
                    api = extensionUi,
                    place = row.single().card,
                    onOpenRoute = onOpenRoute,
                    invalidations = invalidations,
                )
            } else {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                    verticalAlignment = Alignment.Top,
                ) {
                    row.forEach { cardItem ->
                        Box(Modifier.weight(1f)) {
                            OverviewExtensionCard(
                                api = extensionUi,
                                place = cardItem.card,
                                onOpenRoute = onOpenRoute,
                                invalidations = invalidations,
                            )
                        }
                    }
                    if (row.size == 1) Spacer(Modifier.weight(1f))
                }
            }
        }
    }
}

internal fun <T> buildCardRows(cards: List<ArrangedOverviewItem.Card<T>>): List<List<ArrangedOverviewItem.Card<T>>> {
    val rows = mutableListOf<List<ArrangedOverviewItem.Card<T>>>()
    var pendingHalf: ArrangedOverviewItem.Card<T>? = null
    for (card in cards) {
        if (card.span == OverviewCardSpan.Full) {
            pendingHalf?.let { rows += listOf(it); pendingHalf = null }
            rows += listOf(card)
        } else {
            val first = pendingHalf
            if (first == null) {
                pendingHalf = card
            } else {
                rows += listOf(first, card)
                pendingHalf = null
            }
        }
    }
    pendingHalf?.let { rows += listOf(it) }
    return rows
}
