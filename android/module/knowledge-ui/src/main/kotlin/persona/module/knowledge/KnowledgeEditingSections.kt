package persona.module.knowledge

import androidx.annotation.StringRes
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import persona.core.contracts.api.*
import persona.core.contracts.parseTime
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.InboxItemRoute
import persona.core.navigation.Navigator
import java.time.LocalDate
import java.time.OffsetDateTime

private const val REL_LINKS_SHOWN = 4

// ── Search term highlighting ─────────────────────────────────────────────────

/** Highlights every occurrence of any query word using the theme's contrast-checked marker tokens. */
@Composable
internal fun highlightedText(text: String, query: String?): AnnotatedString {
    val q = query?.trim().orEmpty()
    val palette = PersonaTheme.palette
    val mark = SpanStyle(
        background = palette.marker,
        color = palette.onMarker,
        fontWeight = FontWeight.SemiBold,
    )
    return remember(text, q, mark) {
        if (q.isEmpty() || text.isEmpty()) return@remember AnnotatedString(text)
        val ranges = queryRanges(text, q)
        if (ranges.isEmpty()) return@remember AnnotatedString(text)
        buildAnnotatedString {
            var at = 0
            ranges.forEach { range ->
                append(text, at, range.first)
                withStyle(mark) { append(text, range.first, range.last + 1) }
                at = range.last + 1
            }
            append(text, at, text.length)
        }
    }
}

// ── Detail ?q= search matches section ────────────────────────────────────────

internal fun LazyListScope.searchMatchesSection(
    matches: List<KnowledgeMatch>,
    query: String,
    showAll: Boolean,
    onToggleAll: () -> Unit,
) {
    val countLabel = if (matches.size >= 40) "40+" else matches.size.toString()
    item("matches-header", contentType = "section") {
        JSectionHeader(
            title = stringResource(R.string.knowledge_ui_matches_title, query),
            trailing = countLabel,
        )
    }
    if (matches.isEmpty()) {
        item("matches-empty", contentType = "match") {
            JGroupItem(GroupPosition.Single) {
                Text(
                    stringResource(R.string.knowledge_ui_matches_in_name, query),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink2,
                    modifier = Modifier
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                        .testTag("knowledge-matches-in-name"),
                )
            }
        }
        return
    }
    val more = matches.size > MATCHES_SHOWN
    val shown = if (showAll) matches else matches.take(MATCHES_SHOWN)
    val rowCount = shown.size + if (more) 1 else 0
    itemsIndexed(shown, key = { idx, m -> "match/${m.path}#${m.n}#$idx" }, contentType = { _, _ -> "match" }) { index, match ->
        val view = remember(match) { matchView(match) }
        JGroupItem(GroupPosition.of(index, rowCount)) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                    .testTag("knowledge-match-$index"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    view.source.label(),
                    style = PersonaTheme.type.micro,
                    color = PersonaTheme.palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (!match.day.isNullOrBlank()) {
                    match.before?.lastOrNull()?.let { prev ->
                        Text(
                            formatMessageContextLine(prev),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    val parsed = remember(match.line) { parseMessageLine(match.line) }
                    val displayLine = if (parsed.sender.isNotEmpty()) {
                        stringResource(R.string.knowledge_ui_matches_message_line, parsed.sender, parsed.text)
                    } else parsed.text
                    Text(
                        highlightedText(displayLine, query),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink,
                        maxLines = 4,
                        overflow = TextOverflow.Ellipsis,
                    )
                    match.after?.firstOrNull()?.let { next ->
                        Text(
                            formatMessageContextLine(next),
                            style = PersonaTheme.type.caption,
                            color = PersonaTheme.palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                } else {
                    Text(
                        highlightedText(view.text, query),
                        style = PersonaTheme.type.body,
                        color = PersonaTheme.palette.ink2,
                        maxLines = 4,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
    if (more) {
        item("matches-more", contentType = "row") {
            JGroupItem(GroupPosition(first = false, last = true)) {
                JRow(
                    if (showAll) stringResource(R.string.knowledge_ui_collapse)
                    else pluralStringResource(R.plurals.knowledge_ui_matches_show_all, matches.size, matches.size),
                    onClick = onToggleAll,
                    chevron = false,
                )
            }
        }
    }
}

@Composable
private fun KnowledgeMatchSource.label(): String = when (this) {
    is KnowledgeMatchSource.ChatDay -> stringResource(R.string.knowledge_ui_matches_chat_day, formatDayHeading(day))
    KnowledgeMatchSource.Profile -> stringResource(R.string.knowledge_ui_profile)
    KnowledgeMatchSource.Timeline -> stringResource(R.string.knowledge_ui_timeline)
    KnowledgeMatchSource.Details -> stringResource(R.string.knowledge_ui_source_info)
    KnowledgeMatchSource.Transcript -> stringResource(R.string.knowledge_ui_recording_transcript)
    KnowledgeMatchSource.Minutes -> stringResource(R.string.knowledge_ui_matches_source_minutes)
    KnowledgeMatchSource.Recap -> stringResource(R.string.knowledge_ui_matches_source_recap)
    is KnowledgeMatchSource.File -> name
}

@Composable
private fun formatMessageContextLine(raw: String): String {
    val msg = remember(raw) { parseMessageLine(raw) }
    return if (msg.sender.isNotEmpty()) {
        stringResource(R.string.knowledge_ui_matches_message_line, msg.sender, msg.text)
    } else msg.text
}

// ── Chat In Inbox section ────────────────────────────────────────────────────

internal fun LazyListScope.chatInboxSection(
    items: List<KnowledgeChatInboxItem>,
    doneShown: Boolean,
    onToggleDone: () -> Unit,
    navigator: Navigator,
    owner: String?,
) {
    if (items.isEmpty()) return
    val open = items.filter { it.doneAt.isNullOrBlank() }
    val done = items.filter { !it.doneAt.isNullOrBlank() }
    val visible = if (doneShown) open + done else open
    val hasMore = done.isNotEmpty()
    val totalRows = visible.size + if (hasMore) 1 else 0
    item("chat-inbox-header", contentType = "section") {
        JSectionHeader(
            stringResource(R.string.knowledge_ui_inbox_title),
            count = open.size.takeIf { it > 0 },
        )
    }
    itemsIndexed(visible, key = { _, item -> "chat-inbox/${item.id}" }, contentType = { _, _ -> "chat-inbox" }) { index, item ->
        val isDone = !item.doneAt.isNullOrBlank()
        val tier = effectiveInboxTier(item)
        val subtitle = item.summary?.takeIf { it.isNotBlank() } ?: item.preview?.takeIf { it.isNotBlank() }
        val timeText = formatInboxShortTime(item.doneAt ?: item.updatedAt)
        val openLabel = stringResource(R.string.knowledge_ui_inbox_open_item, item.title)
        JGroupItem(GroupPosition.of(index, totalRows)) {
            JRow(
                title = item.title,
                modifier = Modifier
                    .testTag("knowledge-inbox-item-${item.id}")
                    .semantics { contentDescription = openLabel },
                subtitle = subtitle,
                subtitleLines = 1,
                leadingIcon = if (isDone) PersonaIcons.done else PersonaIcons.inbox,
                onClick = { navigator.navigate(InboxItemRoute(item.id, manager = owner)) },
                trailing = {
                    Column(
                        horizontalAlignment = Alignment.End,
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                    ) {
                        tier.labelRes()?.let { labelRes ->
                            JTag(
                                text = stringResource(labelRes),
                                status = if (tier == ChatInboxDisplayTier.Action && !isDone) Status.NeedsYou else null,
                            )
                        }
                        if (!timeText.isNullOrBlank()) {
                            Text(
                                timeText,
                                style = PersonaTheme.type.micro,
                                color = PersonaTheme.palette.ink3,
                                maxLines = 1,
                            )
                        }
                    }
                },
            )
        }
    }
    if (hasMore) {
        item("chat-inbox-done-toggle", contentType = "row") {
            JGroupItem(GroupPosition(first = visible.isEmpty(), last = true)) {
                JRow(
                    if (doneShown) stringResource(R.string.knowledge_ui_collapse)
                    else pluralStringResource(R.plurals.knowledge_ui_inbox_done, done.size, done.size),
                    modifier = Modifier.testTag("knowledge-inbox-done-toggle"),
                    onClick = onToggleDone,
                    chevron = false,
                )
            }
        }
    }
}

@StringRes
private fun ChatInboxDisplayTier.labelRes(): Int? = when (this) {
    ChatInboxDisplayTier.Action -> R.string.knowledge_ui_inbox_tier_action
    ChatInboxDisplayTier.Working -> R.string.knowledge_ui_inbox_tier_working
    ChatInboxDisplayTier.Fyi -> R.string.knowledge_ui_inbox_tier_fyi
    ChatInboxDisplayTier.Noise -> R.string.knowledge_ui_inbox_tier_noise
    ChatInboxDisplayTier.None -> null
}

@Composable
private fun formatInboxShortTime(raw: String?): String? {
    val locale = currentLocale
    return remember(raw, locale) {
        val instant = parseTime(raw) ?: return@remember null
        LocalizedFormats.format(instant, LocalizedFormats.MONTH_DAY_TIME, locale)
    }
}

/** Chat's recent messages (last 7 days), with rows held by Inbox items tappable to open `InboxItemRoute`. */
internal fun LazyListScope.chatRecentMessagesSection(
    recentText: String,
    inboxItems: List<KnowledgeChatInboxItem>,
    expanded: Boolean,
    onToggle: () -> Unit,
    query: String?,
    navigator: Navigator,
    owner: String?,
) {
    val days = parseRecent(recentText)
    val rowItems = inboxOfRows(inboxItems)
    val totalCount = days.sumOf { it.messages.size }
    item("recent-header", contentType = "section") {
        JSectionHeader(stringResource(R.string.knowledge_ui_chat_history), count = totalCount.takeIf { it > 0 })
    }
    item("recent-toggle", contentType = "row") {
        JGroupItem(GroupPosition(first = true, last = !expanded)) {
            JRow(
                stringResource(R.string.knowledge_ui_recent_messages),
                modifier = Modifier.testTag("knowledge-recent-toggle"),
                leadingIcon = PersonaIcons.channels,
                onClick = onToggle,
                chevron = false,
                trailing = {
                    JIcon(if (expanded) PersonaIcons.collapse else PersonaIcons.expand, null, tint = PersonaTheme.palette.ink3)
                },
            )
        }
    }
    if (!expanded) return
    if (days.isEmpty()) {
        item("recent-raw", contentType = "text") {
            JGroupItem(GroupPosition(first = false, last = true)) {
                SelectionContainer {
                    Text(
                        highlightedText(recentText, query),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink,
                        modifier = Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                    )
                }
            }
        }
        return
    }
    item("recent-days", contentType = "text") {
        JGroupItem(GroupPosition(first = false, last = true)) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.m),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                days.forEach { day ->
                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                        day.day?.let { heading ->
                            Text(
                                formatDayHeading(heading),
                                style = PersonaTheme.type.caption,
                                fontWeight = FontWeight.SemiBold,
                                color = PersonaTheme.palette.ink3,
                            )
                        }
                        day.messages.forEachIndexed { msgIndex, message ->
                            val linked = rowItems[messageRowKey(day.day, message)]
                            RecentMessageRow(
                                message = message,
                                linked = linked,
                                query = query,
                                onOpenInbox = linked?.let { item ->
                                    { navigator.navigate(InboxItemRoute(item.id, manager = owner)) }
                                },
                                modifier = Modifier.testTag("knowledge-recent-msg-${day.day ?: "none"}-$msgIndex"),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun RecentMessageRow(
    message: KnowledgeMessageLine,
    linked: KnowledgeChatInboxItem?,
    query: String?,
    onOpenInbox: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val openDescription = linked?.let { stringResource(R.string.knowledge_ui_inbox_open_item, it.title) }
    val clickableModifier = if (onOpenInbox != null) {
        modifier
            .fillMaxWidth()
            .clickable(role = Role.Button, onClick = onOpenInbox)
            .semantics { if (openDescription != null) contentDescription = openDescription }
            .padding(vertical = Tokens.Space.xs)
    } else {
        modifier.fillMaxWidth().padding(vertical = Tokens.Space.xxs)
    }
    Row(
        clickableModifier,
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            if (message.time.isNotEmpty() || message.sender.isNotEmpty()) {
                Text(
                    buildAnnotatedString {
                        if (message.sender.isNotEmpty()) {
                            withStyle(SpanStyle(color = palette.ink, fontWeight = FontWeight.SemiBold)) {
                                append(message.sender)
                            }
                        }
                        if (message.sender.isNotEmpty() && message.time.isNotEmpty()) append("  ")
                        if (message.time.isNotEmpty()) {
                            withStyle(SpanStyle(color = palette.ink3)) { append(message.time) }
                        }
                    },
                    style = PersonaTheme.type.micro,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Text(
                highlightedText(message.text, query),
                style = PersonaTheme.type.callout,
                color = palette.ink2,
            )
        }
        if (linked != null) {
            JIcon(
                PersonaIcons.inbox,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.accent,
                decorative = true,
            )
        }
    }
}

@Composable
private fun formatDayHeading(day: String): String {
    val locale = currentLocale
    return remember(day, locale) {
        val parsed = runCatching { LocalDate.parse(day) }.getOrNull() ?: return@remember day
        val skeleton = if (parsed.year == LocalDate.now().year) LocalizedFormats.MONTH_DAY else LocalizedFormats.DATE
        LocalizedFormats.formatter(skeleton, locale).format(parsed)
    }
}

// ── Confirmed facts section ──────────────────────────────────────────────────

internal fun LazyListScope.confirmedFactsSection(
    value: String,
    state: ConfirmedFactsState,
    query: String?,
    onStartEdit: () -> Unit,
    onDraftChange: (String) -> Unit,
    onSave: () -> Unit,
    onRetryRefresh: () -> Unit,
    onCancel: () -> Unit,
) {
    item("confirmed-facts-header", contentType = "section") {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.weight(1f)) {
                JSectionHeader(stringResource(R.string.knowledge_ui_confirmed_facts_title))
            }
            if (!state.editing) {
                JButton(
                    text = stringResource(
                        if (value.isNotBlank()) R.string.knowledge_ui_confirmed_facts_edit
                        else R.string.knowledge_ui_confirmed_facts_add,
                    ),
                    onClick = onStartEdit,
                    modifier = Modifier.testTag("knowledge-confirmed-facts-edit-button"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            }
        }
    }
    item("confirmed-facts-card", contentType = "confirmed-facts") {
        val palette = PersonaTheme.palette
        JGroupItem(GroupPosition.Single) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                    .testTag("knowledge-confirmed-facts-card"),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (state.editing) {
                    JTextField(
                        value = state.draft,
                        onValueChange = onDraftChange,
                        modifier = Modifier.testTag("knowledge-confirmed-facts-input"),
                        placeholder = stringResource(R.string.knowledge_ui_confirmed_facts_empty),
                        singleLine = false,
                        minLines = 4,
                        maxLines = 10,
                        enabled = state.phase == ConfirmedFactsPhase.Edit,
                        readingContent = true,
                    )
                    Text(
                        stringResource(R.string.knowledge_ui_confirmed_facts_edit_hint),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                    when (state.phase) {
                        ConfirmedFactsPhase.RefreshError -> {
                            state.error?.let { err ->
                                JNotice(
                                    stringResource(R.string.knowledge_ui_confirmed_facts_refresh_failed, err.text()),
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-refresh-error"),
                                    status = Status.NeedsYou,
                                )
                            }
                            Row(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                            ) {
                                JButton(
                                    stringResource(R.string.knowledge_ui_cancel),
                                    onCancel,
                                    kind = JButtonKind.Quiet,
                                    size = JButtonSize.Medium,
                                )
                                JButton(
                                    stringResource(R.string.knowledge_ui_confirmed_facts_retry_refresh),
                                    onRetryRefresh,
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-retry-refresh"),
                                    kind = JButtonKind.Secondary,
                                    size = JButtonSize.Medium,
                                )
                            }
                        }
                        else -> {
                            state.error?.let { err ->
                                JNotice(
                                    stringResource(R.string.knowledge_ui_confirmed_facts_save_failed, err.text()),
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-save-error"),
                                    status = Status.NeedsYou,
                                )
                            }
                            if (state.phase == ConfirmedFactsPhase.Refreshing) {
                                Text(
                                    stringResource(R.string.knowledge_ui_confirmed_facts_refreshing),
                                    style = PersonaTheme.type.caption,
                                    color = palette.ink2,
                                )
                            }
                            Row(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                            ) {
                                JButton(
                                    stringResource(R.string.knowledge_ui_cancel),
                                    onCancel,
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-cancel"),
                                    kind = JButtonKind.Quiet,
                                    size = JButtonSize.Medium,
                                    enabled = state.phase == ConfirmedFactsPhase.Edit,
                                )
                                JButton(
                                    text = stringResource(
                                        if (state.error != null) R.string.knowledge_ui_confirmed_facts_retry_save
                                        else R.string.knowledge_ui_save,
                                    ),
                                    onClick = onSave,
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-save"),
                                    kind = JButtonKind.Primary,
                                    size = JButtonSize.Medium,
                                    enabled = state.canSave,
                                    loading = state.busy,
                                    loadingText = stringResource(R.string.knowledge_ui_saving),
                                )
                            }
                        }
                    }
                } else {
                    if (value.isNotBlank()) {
                        SelectionContainer {
                            ReadingContent {
                                Text(
                                    highlightedText(value, query),
                                    style = PersonaTheme.type.body,
                                    color = palette.ink,
                                    modifier = Modifier.testTag("knowledge-confirmed-facts-value"),
                                )
                            }
                        }
                    } else {
                        Text(
                            stringResource(R.string.knowledge_ui_confirmed_facts_empty),
                            style = PersonaTheme.type.callout,
                            color = palette.ink2,
                        )
                    }
                    Text(
                        stringResource(R.string.knowledge_ui_confirmed_facts_hint),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                }
            }
        }
    }
}

// ── Relationships section (remove, lock, verify, allow again) ────────────────

internal fun LazyListScope.relationshipsSection(
    detail: KnowledgeDetail,
    entryName: String,
    openKinds: List<String>,
    onToggleKind: (String) -> Unit,
    removalState: RelationshipRemovalState?,
    confirmation: RelationshipConfirmation?,
    allowBusyKey: String?,
    allowFailure: RelationshipAllowFailure?,
    onStartRemove: (RelationshipRemoval) -> Unit,
    onReopenPending: () -> Unit,
    onAllowRemoved: (KnowledgeEntry, RelationshipAllowance) -> Unit,
    navigator: Navigator,
    owner: String?,
) {
    val groups = linkGroups(detail.links)
    val lockedFields = lockedRelationshipFields(detail)
    if (removalState != null && !removalState.dialogOpen) {
        item("rel-pending", contentType = "notice") {
            JGroupItem(GroupPosition.Single) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                        .testTag("knowledge-rel-pending"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        stringResource(
                            R.string.knowledge_ui_rel_pending,
                            removalState.intent.first.name,
                            removalState.intent.second.name,
                        ),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink2,
                    )
                    JButton(
                        stringResource(R.string.knowledge_ui_rel_review),
                        onReopenPending,
                        modifier = Modifier.testTag("knowledge-rel-review-button"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                    )
                }
            }
        }
    }
    groups.forEach { (kind, entries) ->
        val all = kind.wire in openKinds
        val more = entries.size > REL_LINKS_SHOWN
        val shown = if (all) entries else entries.take(REL_LINKS_SHOWN)
        val count = shown.size + if (more) 1 else 0
        val field = RelationshipListField.forLinkGroup(detail.kind, kind)
        val isLocked = field != null && field in lockedFields
        item("links-header/${kind.wire}", contentType = "section") {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.weight(1f)) {
                    JSectionHeader(stringResource(kind.linkedLabelRes()), count = entries.size)
                }
                if (isLocked) {
                    JTag(
                        stringResource(R.string.knowledge_ui_rel_list_locked),
                        modifier = Modifier.testTag("knowledge-rel-locked-${kind.wire}"),
                    )
                }
            }
        }
        itemsIndexed(shown, key = { _, linked -> "link/${kind.wire}/${linked.key}" }, contentType = { _, _ -> "link" }) { index, linked ->
            val removal = remember(detail, entryName, linked) { relationshipRemoval(detail, entryName, linked) }
            JGroupItem(GroupPosition.of(index, count)) {
                JRow(
                    title = linked.name,
                    subtitle = linked.oneLine?.takeIf { it.isNotBlank() },
                    subtitleLines = 1,
                    onClick = { navigator.open(linked, owner) },
                    trailing = {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            linked.importance?.takeIf { it.isNotBlank() }?.let {
                                JTag(it, status = importanceStatus(it))
                            }
                            if (removal != null) {
                                JIconButton(
                                    icon = PersonaIcons.close,
                                    contentDescription = stringResource(R.string.knowledge_ui_rel_action),
                                    onClick = { onStartRemove(removal) },
                                    modifier = Modifier.testTag("knowledge-rel-remove-${linked.kind}-${linked.id}"),
                                    enabled = removalState == null,
                                )
                            }
                        }
                    },
                )
            }
        }
        if (more) {
            item("links-more/${kind.wire}", contentType = "row") {
                JGroupItem(GroupPosition(first = false, last = true)) {
                    JRow(
                        if (all) stringResource(R.string.knowledge_ui_collapse)
                        else pluralStringResource(R.plurals.knowledge_ui_all_count, entries.size, entries.size),
                        onClick = { onToggleKind(kind.wire) },
                        chevron = false,
                    )
                }
            }
        }
    }
    confirmation?.let { confirmed ->
        item("rel-confirmed", contentType = "notice") {
            JNotice(
                stringResource(
                    if (confirmed == RelationshipConfirmation.Locked) R.string.knowledge_ui_rel_success
                    else R.string.knowledge_ui_rel_success_excluded,
                ),
                modifier = Modifier
                    .padding(vertical = Tokens.Space.xs)
                    .testTag("knowledge-rel-confirmed"),
            )
        }
    }
    val removedRows = detail.removed.orEmpty().mapNotNull { entry ->
        relationshipAllowance(detail, entry)?.let { entry to it }
    }
    if (removedRows.isNotEmpty()) {
        item("rel-removed-header", contentType = "section") {
            JSectionHeader(stringResource(R.string.knowledge_ui_rel_removed_title), count = removedRows.size)
        }
        item("rel-removed-hint", contentType = "note") {
            Note(stringResource(R.string.knowledge_ui_rel_removed_hint))
        }
        itemsIndexed(removedRows, key = { _, (entry, _) -> "removed/${entry.key}" }, contentType = { _, _ -> "removed" }) { index, (entry, allowance) ->
            val key = entry.key
            val busy = allowBusyKey == key
            val error = allowFailure?.takeIf { it.key == key }
            JGroupItem(GroupPosition.of(index, removedRows.size)) {
                Column(Modifier.fillMaxWidth()) {
                    JRow(
                        title = entry.name,
                        chevron = false,
                        trailing = {
                            val label = stringResource(R.string.knowledge_ui_rel_allow_label, entry.name)
                            JButton(
                                text = stringResource(R.string.knowledge_ui_rel_allow),
                                onClick = { onAllowRemoved(entry, allowance) },
                                modifier = Modifier
                                    .testTag("knowledge-rel-allow-${entry.kind}-${entry.id}")
                                    .semantics { contentDescription = label },
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Small,
                                enabled = allowBusyKey == null,
                                loading = busy,
                            )
                        },
                    )
                    error?.let { err ->
                        JNotice(
                            err.message.text(),
                            modifier = Modifier
                                .padding(horizontal = rowPadding)
                                .padding(bottom = Tokens.Space.s)
                                .testTag("knowledge-rel-allow-error-${entry.id}"),
                            status = Status.NeedsYou,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun RelationshipRemovalDialog(
    state: RelationshipRemovalState,
    onLockListsChange: (Boolean) -> Unit,
    onConfirmRemove: () -> Unit,
    onRetryRead: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val intent = state.intent
    val confirmAction: Pair<String, () -> Unit>? = when (state.phase) {
        RelationshipRemovalPhase.Confirm -> stringResource(R.string.knowledge_ui_rel_remove) to onConfirmRemove
        RelationshipRemovalPhase.RetryWrite -> stringResource(R.string.knowledge_ui_rel_retry_remove) to onConfirmRemove
        RelationshipRemovalPhase.ReadError, RelationshipRemovalPhase.Unconfirmed ->
            stringResource(R.string.knowledge_ui_rel_retry_read) to onRetryRead
        RelationshipRemovalPhase.Writing, RelationshipRemovalPhase.Reading ->
            stringResource(R.string.knowledge_ui_rel_remove) to {}
    }
    val dismissLabel = stringResource(
        if (state.phase == RelationshipRemovalPhase.Confirm) R.string.knowledge_ui_cancel
        else R.string.knowledge_ui_rel_close,
    )
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_rel_title),
        confirm = confirmAction,
        dismiss = dismissLabel to onDismiss,
        destructive = state.phase == RelationshipRemovalPhase.Confirm ||
            state.phase == RelationshipRemovalPhase.RetryWrite ||
            state.phase == RelationshipRemovalPhase.Writing,
        confirmEnabled = !state.working,
        confirmLoading = state.working,
        dismissEnabled = !state.working,
    ) {
        Column(
            Modifier.testTag("knowledge-rel-removal-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                stringResource(R.string.knowledge_ui_rel_confirm, intent.first.name, intent.second.name),
                style = PersonaTheme.type.body,
                color = palette.ink,
            )
            Text(
                stringResource(R.string.knowledge_ui_rel_keep),
                style = PersonaTheme.type.callout,
                color = palette.ink2,
            )
            JGroupItem(GroupPosition.Single) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        stringResource(R.string.knowledge_ui_rel_exclude_title),
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                    )
                    Text(
                        stringResource(R.string.knowledge_ui_rel_exclude, intent.first.name, intent.second.name),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                    JSwitchRow(
                        title = stringResource(R.string.knowledge_ui_rel_lock_option),
                        checked = state.lockLists,
                        onCheckedChange = onLockListsChange,
                        modifier = Modifier.testTag("knowledge-rel-lock-switch"),
                        enabled = state.phase == RelationshipRemovalPhase.Confirm,
                        titleLines = 2,
                    )
                    if (state.lockLists) {
                        intent.ends.forEach { end ->
                            Text(
                                stringResource(R.string.knowledge_ui_rel_lock, end.name, stringResource(end.field.labelRes)),
                                style = PersonaTheme.type.caption,
                                color = palette.ink2,
                            )
                        }
                        Text(
                            stringResource(R.string.knowledge_ui_rel_lock_hint),
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                        )
                    }
                }
            }
            when (state.phase) {
                RelationshipRemovalPhase.Writing -> Text(
                    stringResource(R.string.knowledge_ui_rel_removing),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                RelationshipRemovalPhase.Reading -> Text(
                    stringResource(R.string.knowledge_ui_rel_reading),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                RelationshipRemovalPhase.ReadError -> {
                    val readErr = state.readError?.text().orEmpty()
                    val msg = if (state.writeAccepted) {
                        stringResource(R.string.knowledge_ui_rel_accepted_read_error, readErr)
                    } else {
                        stringResource(
                            R.string.knowledge_ui_rel_rejected_read_error,
                            state.writeError?.text().orEmpty(),
                            readErr,
                        )
                    }
                    JNotice(msg, status = Status.NeedsYou)
                }
                RelationshipRemovalPhase.RetryWrite -> JNotice(
                    stringResource(R.string.knowledge_ui_rel_partial, state.writeError?.text().orEmpty()),
                    status = Status.NeedsYou,
                )
                RelationshipRemovalPhase.Unconfirmed -> JNotice(
                    stringResource(R.string.knowledge_ui_rel_unconfirmed),
                    status = Status.NeedsYou,
                )
                RelationshipRemovalPhase.Confirm -> Unit
            }
        }
    }
}

@StringRes
private fun KnowledgeKind.linkedLabelRes(): Int = when (this) {
    KnowledgeKind.Projects -> R.string.knowledge_ui_linked_projects
    KnowledgeKind.Topics -> R.string.knowledge_ui_linked_topics
    KnowledgeKind.Chats -> R.string.knowledge_ui_linked_chats
    KnowledgeKind.People -> R.string.knowledge_ui_linked_people
    KnowledgeKind.Docs -> R.string.knowledge_ui_linked_docs
    KnowledgeKind.Meetings -> R.string.knowledge_ui_linked_meetings
    KnowledgeKind.Events -> R.string.knowledge_ui_linked_events
    KnowledgeKind.Recordings -> R.string.knowledge_ui_linked_recordings
}

// ── Project lessons section & dialogs ────────────────────────────────────────

internal fun LazyListScope.projectLessonsSection(
    state: ProjectLessonsState,
    showAll: Boolean,
    onToggleAll: () -> Unit,
    onOpenEdit: (ProjectLesson) -> Unit,
    onOpenDelete: (ProjectLesson) -> Unit,
    onDismissNotice: () -> Unit,
) {
    val list = state.list
    val lessons = list?.lessons.orEmpty()
    if (!state.supported || lessons.isEmpty()) {
        state.notice?.let { notice ->
            item("project-lessons-notice-only", contentType = "notice") {
                JNotice(
                    notice.text(),
                    modifier = Modifier.padding(vertical = Tokens.Space.xs).testTag("knowledge-lessons-notice"),
                )
            }
        }
        return
    }
    val more = lessons.size > LESSONS_SHOWN
    val shown = if (showAll) lessons else lessons.take(LESSONS_SHOWN)
    val count = shown.size + if (more) 1 else 0
    item("project-lessons-header", contentType = "section") {
        JSectionHeader(stringResource(R.string.knowledge_ui_lessons_title), count = lessons.size)
    }
    state.notice?.let { notice ->
        item("project-lessons-notice", contentType = "notice") {
            JNotice(
                notice.text(),
                modifier = Modifier
                    .padding(bottom = Tokens.Space.xs)
                    .clickable(onClick = onDismissNotice)
                    .testTag("knowledge-lessons-notice"),
            )
        }
    }
    itemsIndexed(shown, key = { _, lesson -> "lesson/${lesson.id}" }, contentType = { _, _ -> "lesson" }) { index, lesson ->
        JGroupItem(GroupPosition.of(index, count)) {
            ProjectLessonRow(
                lesson = lesson,
                onEdit = { onOpenEdit(lesson) },
                onDelete = { onOpenDelete(lesson) },
            )
        }
    }
    if (more) {
        item("project-lessons-more", contentType = "row") {
            JGroupItem(GroupPosition(first = false, last = true)) {
                JRow(
                    if (showAll) stringResource(R.string.knowledge_ui_collapse)
                    else pluralStringResource(R.plurals.knowledge_ui_lessons_show_all, lessons.size, lessons.size),
                    onClick = onToggleAll,
                    chevron = false,
                )
            }
        }
    }
    item("project-lessons-footer", contentType = "note") {
        Note(
            stringResource(
                if (list?.enabled == true) R.string.knowledge_ui_lessons_footer_on
                else R.string.knowledge_ui_lessons_footer_off,
            ),
        )
    }
}

@Composable
private fun ProjectLessonRow(
    lesson: ProjectLesson,
    onEdit: () -> Unit,
    onDelete: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    val lastSeen = remember(lesson.lastSeenAt, locale) {
        lesson.lastSeenAt?.takeIf { it.isNotBlank() }?.let { raw ->
            runCatching { OffsetDateTime.parse(raw).toInstant() }.getOrNull()
                ?.let { LocalizedFormats.format(it, LocalizedFormats.MONTH_DAY_TIME, locale) }
        }
    }
    val metaParts = buildList {
        if (lesson.seen > 1) add(pluralStringResource(R.plurals.knowledge_ui_lessons_seen, lesson.seen, lesson.seen))
        lastSeen?.let { add(stringResource(R.string.knowledge_ui_lessons_last_seen, it)) }
        lesson.sources.firstOrNull()?.let { src ->
            val task = src.title?.takeIf { it.isNotBlank() } ?: stringResource(R.string.knowledge_ui_lessons_untitled_task)
            add(stringResource(R.string.knowledge_ui_lessons_from, task))
        }
        if (lesson.edited) add(stringResource(R.string.knowledge_ui_lessons_edited))
    }
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
            .testTag("knowledge-lesson-${lesson.id}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                stringResource(lesson.kind.labelRes()),
                style = PersonaTheme.type.caption,
                fontWeight = FontWeight.SemiBold,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (lesson.stale) {
                JTag(stringResource(R.string.knowledge_ui_lessons_stale))
            }
        }
        SelectionContainer {
            Text(lesson.text, style = PersonaTheme.type.body, color = palette.ink)
        }
        if (metaParts.isNotEmpty()) {
            Text(
                metaParts.joinToString(" · "),
                style = PersonaTheme.type.micro,
                color = palette.ink3,
            )
        }
        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        ) {
            JButton(
                stringResource(R.string.knowledge_ui_lessons_edit),
                onEdit,
                modifier = Modifier.testTag("knowledge-lesson-edit-${lesson.id}"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
            )
            JButton(
                stringResource(R.string.knowledge_ui_lessons_delete),
                onDelete,
                modifier = Modifier.testTag("knowledge-lesson-delete-${lesson.id}"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
            )
        }
    }
}

@StringRes
private fun ProjectLessonKind.labelRes(): Int = when (this) {
    ProjectLessonKind.RepeatedMistake -> R.string.knowledge_ui_lessons_kind_repeated_mistake
    ProjectLessonKind.MissingContext -> R.string.knowledge_ui_lessons_kind_missing_context
    ProjectLessonKind.WastedStep -> R.string.knowledge_ui_lessons_kind_wasted_step
    ProjectLessonKind.Improvement, ProjectLessonKind.Unknown -> R.string.knowledge_ui_lessons_kind_improvement
}

@Composable
internal fun EditProjectLessonSheet(
    state: ProjectLessonsState,
    onDraftChange: (String) -> Unit,
    onSave: () -> Unit,
    onDismiss: () -> Unit,
) {
    val lesson = state.editing ?: return
    val palette = PersonaTheme.palette
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_lessons_edit_title),
        dismissible = !state.editBusy,
        scrollable = true,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("knowledge-lesson-edit-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                stringResource(lesson.kind.labelRes()),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
            JTextField(
                value = state.editDraft,
                onValueChange = onDraftChange,
                modifier = Modifier.testTag("knowledge-lesson-edit-input"),
                singleLine = false,
                minLines = 3,
                maxLines = 6,
                enabled = !state.editBusy,
                isError = state.editOverLimit,
                supportingText = stringResource(
                    if (state.editOverLimit) R.string.knowledge_ui_lessons_too_long
                    else R.string.knowledge_ui_lessons_edit_hint,
                    LESSON_TEXT_MAX,
                ),
            )
            state.editError?.let { err ->
                JNotice(
                    err.text(),
                    modifier = Modifier.testTag("knowledge-lesson-edit-error"),
                    status = Status.NeedsYou,
                )
            }
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    stringResource(R.string.knowledge_ui_cancel),
                    onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !state.editBusy,
                )
                JButton(
                    stringResource(R.string.knowledge_ui_save),
                    onSave,
                    modifier = Modifier.testTag("knowledge-lesson-edit-save"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = state.canSaveEdit,
                    loading = state.editBusy,
                    loadingText = stringResource(R.string.knowledge_ui_saving),
                )
            }
        }
    }
}

@Composable
internal fun DeleteProjectLessonDialog(
    state: ProjectLessonsState,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    val lesson = state.deleting ?: return
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_lessons_delete_title),
        text = lesson.text,
        confirm = stringResource(R.string.knowledge_ui_lessons_delete) to onConfirm,
        dismiss = stringResource(R.string.knowledge_ui_cancel) to onDismiss,
        destructive = true,
        confirmEnabled = !state.deleteBusy,
        confirmLoading = state.deleteBusy,
        dismissEnabled = !state.deleteBusy,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                stringResource(R.string.knowledge_ui_lessons_delete_body),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
            )
            state.deleteError?.let { err ->
                JNotice(
                    err.text(),
                    modifier = Modifier.testTag("knowledge-lesson-delete-error"),
                    status = Status.NeedsYou,
                )
            }
        }
    }
}

// ── Project tree editing section & sheets ────────────────────────────────────

internal fun LazyListScope.projectTreeSection(
    tree: KnowledgeProjectTree,
    work: ProjectTreeWorkState,
    onOpenProject: (String, String) -> Unit,
    onOpenMoveSheet: () -> Unit,
    onOpenRenameDialog: () -> Unit,
    onMoveChildOut: (String, String) -> Unit,
    onAddMilestone: () -> Unit,
    onEditMilestone: (KnowledgeMilestone) -> Unit,
    onUndo: () -> Unit,
    onDismissUndo: () -> Unit,
    onDismissError: () -> Unit,
) {
    val ancestors = tree.ancestors.orEmpty()
    val children = tree.children.orEmpty()
    val milestones = tree.milestones.orEmpty()
    val depth = tree.depth ?: (ancestors.size + 1)

    item("project-tree-header", contentType = "section") {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Box(Modifier.weight(1f)) {
                JSectionHeader(stringResource(R.string.knowledge_ui_tree_title))
            }
            if (tree.parentLocked) {
                JTag(
                    stringResource(R.string.knowledge_ui_tree_locked),
                    modifier = Modifier.testTag("knowledge-tree-parent-locked"),
                )
            }
            JButton(
                stringResource(R.string.knowledge_ui_tree_rename),
                onOpenRenameDialog,
                modifier = Modifier.testTag("knowledge-tree-rename-button"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !work.busy,
            )
        }
    }

    work.undo?.let { banner ->
        item("project-tree-undo", contentType = "notice") {
            JGroupItem(GroupPosition.Single) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.s)
                        .testTag("knowledge-tree-undo-banner"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Text(
                        banner.message.text(),
                        style = PersonaTheme.type.callout,
                        color = PersonaTheme.palette.ink,
                        modifier = Modifier.weight(1f),
                    )
                    JButton(
                        stringResource(R.string.knowledge_ui_tree_undo),
                        onUndo,
                        modifier = Modifier.testTag("knowledge-tree-undo-button"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        enabled = !work.busy,
                    )
                    JIconButton(
                        PersonaIcons.close,
                        stringResource(R.string.knowledge_ui_rel_close),
                        onDismissUndo,
                        enabled = !work.busy,
                    )
                }
            }
        }
    }

    work.error?.let { err ->
        item("project-tree-error", contentType = "notice") {
            JNotice(
                err.text(),
                modifier = Modifier
                    .padding(vertical = Tokens.Space.xs)
                    .clickable(onClick = onDismissError)
                    .testTag("knowledge-tree-error"),
                status = Status.NeedsYou,
            )
        }
    }

    if (ancestors.isNotEmpty()) {
        item("project-tree-ancestors", contentType = "row") {
            Row(
                Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState())
                    .padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.xs)
                    .testTag("knowledge-tree-ancestors"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                ancestors.forEachIndexed { idx, ref ->
                    val label = ref.name?.takeIf { it.isNotBlank() } ?: ref.id
                    JChip(label, selected = false, onClick = { onOpenProject(ref.id, label) })
                    if (idx < ancestors.lastIndex) {
                        JIcon(PersonaIcons.disclosure, null, size = Tokens.Size.markXS, tint = PersonaTheme.palette.ink3, decorative = true)
                    }
                }
            }
        }
    }

    item("project-tree-parent", contentType = "row") {
        val parentRef = tree.parent
        val parentLabel = parentRef?.name?.takeIf { it.isNotBlank() }
            ?: parentRef?.id?.takeIf { it.isNotBlank() }
            ?: stringResource(R.string.knowledge_ui_tree_top_level)
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.knowledge_ui_tree_parent),
                subtitle = parentLabel,
                subtitleLines = 1,
                leadingIcon = PersonaIcons.knowledgeMap,
                onClick = parentRef?.let { ref ->
                    { onOpenProject(ref.id, ref.name?.takeIf { it.isNotBlank() } ?: ref.id) }
                },
                chevron = false,
                trailing = {
                    JButton(
                        stringResource(R.string.knowledge_ui_tree_change),
                        onOpenMoveSheet,
                        modifier = Modifier.testTag("knowledge-tree-change-parent"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        enabled = !work.busy,
                    )
                },
            )
        }
        if (depth > SUGGESTED_TREE_DEPTH) {
            Note(stringResource(R.string.knowledge_ui_tree_deep_hint, depth, SUGGESTED_TREE_DEPTH))
        }
    }

    item("project-tree-children-header", contentType = "section") {
        JSectionHeader(stringResource(R.string.knowledge_ui_tree_children), count = children.size)
    }
    if (children.isEmpty()) {
        item("project-tree-children-empty", contentType = "note") {
            Note(stringResource(R.string.knowledge_ui_tree_no_children))
        }
    } else {
        itemsIndexed(children, key = { _, child -> "tree-child/${child.id}" }, contentType = { _, _ -> "tree-child" }) { index, child ->
            val childName = child.name?.takeIf { it.isNotBlank() } ?: child.id
            JGroupItem(GroupPosition.of(index, children.size)) {
                JRow(
                    title = childName,
                    leadingIcon = PersonaIcons.folder,
                    onClick = { onOpenProject(child.id, childName) },
                    trailing = {
                        JButton(
                            stringResource(R.string.knowledge_ui_tree_move_out),
                            { onMoveChildOut(child.id, childName) },
                            modifier = Modifier.testTag("knowledge-tree-move-out-${child.id}"),
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            enabled = !work.busy,
                        )
                    },
                )
            }
        }
    }

    item("project-tree-milestones-header", contentType = "section") {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) {
                JSectionHeader(stringResource(R.string.knowledge_ui_tree_milestones), count = milestones.size)
            }
            JButton(
                stringResource(R.string.knowledge_ui_tree_add_milestone),
                onAddMilestone,
                modifier = Modifier.testTag("knowledge-tree-add-milestone"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                icon = PersonaIcons.add,
                enabled = !work.busy,
            )
        }
    }
    if (milestones.isEmpty()) {
        item("project-tree-milestones-empty", contentType = "note") {
            Note(stringResource(R.string.knowledge_ui_tree_no_milestones))
        }
    } else {
        itemsIndexed(milestones, key = { idx, ms -> "tree-ms/${ms.id ?: idx}" }, contentType = { _, _ -> "tree-ms" }) { index, ms ->
            val state = ms.state ?: KnowledgeMilestoneState.Open
            val targetText = ms.target?.takeIf { it.isNotBlank() }?.let { formatDayHeading(it) }
            JGroupItem(GroupPosition.of(index, milestones.size)) {
                JRow(
                    title = ms.title?.takeIf { it.isNotBlank() } ?: ms.id.orEmpty(),
                    modifier = Modifier.testTag("knowledge-tree-milestone-${ms.id ?: index}"),
                    subtitle = targetText,
                    subtitleLines = 1,
                    leadingIcon = PersonaIcons.highPriority,
                    onClick = { onEditMilestone(ms) },
                    trailing = {
                        when (state) {
                            KnowledgeMilestoneState.Accepted -> JTag(stringResource(state.labelRes()), hue = JHue.Green)
                            KnowledgeMilestoneState.NotAccepted -> JTag(stringResource(state.labelRes()), status = Status.NeedsYou)
                            KnowledgeMilestoneState.Open, KnowledgeMilestoneState.Unknown -> JTag(stringResource(state.labelRes()))
                        }
                    },
                )
            }
        }
    }
}

@StringRes
private fun KnowledgeMilestoneState.labelRes(): Int = when (this) {
    KnowledgeMilestoneState.Accepted -> R.string.knowledge_ui_tree_ms_state_accepted
    KnowledgeMilestoneState.NotAccepted -> R.string.knowledge_ui_tree_ms_state_not_accepted
    KnowledgeMilestoneState.Open, KnowledgeMilestoneState.Unknown -> R.string.knowledge_ui_tree_ms_state_open
}

private fun KnowledgeMilestoneState.tagStatus(): Status? = when (this) {
    KnowledgeMilestoneState.Accepted -> Status.Working
    KnowledgeMilestoneState.NotAccepted -> Status.NeedsYou
    KnowledgeMilestoneState.Open, KnowledgeMilestoneState.Unknown -> null
}

@Composable
internal fun MoveProjectSheet(
    projectId: String,
    work: ProjectTreeWorkState,
    onPickTarget: (String?, String) -> Unit,
    onRetryLoad: () -> Unit,
    onDismiss: () -> Unit,
) {
    val topLevel = stringResource(R.string.knowledge_ui_tree_top_level)
    val targets = remember(work.projects, projectId, topLevel) {
        orderedMoveTargets(work.projects, projectId, topLevel)
    }
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_tree_move_to),
        dismissible = !work.busy,
        scrollable = true,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .testTag("knowledge-tree-move-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            // The sheet clears the error when it opens and closes before a move runs, so an error here is the
            // project list failing to load: say so in the sheet (the page's banner sits under it) and offer a retry.
            val loadError = work.error.takeIf { !work.loadingTargets }
            if (loadError != null) {
                JNotice(
                    loadError.text(),
                    modifier = Modifier.testTag("knowledge-tree-move-load-error"),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.knowledge_ui_retry),
                    onAction = onRetryLoad,
                )
            }
            if (work.loadingTargets) {
                JLoading()
            } else if (loadError == null || work.projects.isNotEmpty()) {
                // Without the list only "top level" would remain, which reads as if there were nowhere else to go.
                targets.forEachIndexed { index, target ->
                    val detail = when {
                        target.verdict.why == TreeMoveRefusal.Self -> stringResource(R.string.knowledge_ui_tree_why_self)
                        target.verdict.why == TreeMoveRefusal.Below -> stringResource(R.string.knowledge_ui_tree_why_below)
                        target.verdict.why == TreeMoveRefusal.Here -> stringResource(R.string.knowledge_ui_tree_why_here)
                        target.verdict.warnDepth != null -> stringResource(
                            R.string.knowledge_ui_tree_warn_deep,
                            target.verdict.warnDepth,
                            SUGGESTED_TREE_DEPTH,
                        )
                        else -> null
                    }
                    val prefix = "\u2003".repeat(minOf(target.depth, 4))
                    JGroupItem(GroupPosition.of(index, targets.size)) {
                        JRow(
                            title = "$prefix${target.name}",
                            modifier = Modifier.testTag("knowledge-tree-move-target-${target.id ?: "top"}"),
                            subtitle = detail,
                            subtitleLines = 2,
                            chevron = false,
                            enabled = target.verdict.ok && !work.busy,
                            onClick = if (target.verdict.ok && !work.busy) {
                                { onPickTarget(target.id, target.name) }
                            } else null,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun RenameProjectDialog(
    initialName: String,
    busy: Boolean,
    error: UiText?,
    onSave: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    var draft by rememberSaveable(initialName) { mutableStateOf(initialName) }
    val trimmed = draft.trim()
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.knowledge_ui_tree_rename_title),
        confirm = stringResource(R.string.knowledge_ui_save) to { onSave(trimmed) },
        dismiss = stringResource(R.string.knowledge_ui_cancel) to onDismiss,
        confirmEnabled = trimmed.isNotEmpty() && trimmed != initialName && !busy,
        confirmLoading = busy,
        dismissEnabled = !busy,
    ) {
        Column(
            Modifier.testTag("knowledge-tree-rename-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JTextField(
                value = draft,
                onValueChange = { draft = it },
                modifier = Modifier.testTag("knowledge-tree-rename-input"),
                placeholder = stringResource(R.string.knowledge_ui_tree_rename_placeholder),
                singleLine = true,
                enabled = !busy,
            )
            error?.let { JNotice(it.text(), status = Status.NeedsYou) }
        }
    }
}

@Composable
internal fun MilestoneEditorSheet(
    initial: KnowledgeMilestone?,
    busy: Boolean,
    error: UiText?,
    onSave: (KnowledgeMilestoneEdit) -> Unit,
    onRemove: ((String) -> Unit)?,
    onDismiss: () -> Unit,
) {
    val editId = initial?.id?.takeIf { it.isNotBlank() }
    var title by rememberSaveable(editId) { mutableStateOf(initial?.title.orEmpty()) }
    var target by rememberSaveable(editId) { mutableStateOf(initial?.target.orEmpty()) }
    var state by rememberSaveable(editId) {
        mutableStateOf(
            when (val s = initial?.state) {
                KnowledgeMilestoneState.Accepted, KnowledgeMilestoneState.NotAccepted -> s
                else -> KnowledgeMilestoneState.Open
            },
        )
    }
    var pickingDate by remember { mutableStateOf(false) }
    val trimmedTitle = title.trim()

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(
            if (editId == null) R.string.knowledge_ui_tree_add_milestone
            else R.string.knowledge_ui_tree_edit_milestone,
        ),
        dismissible = !busy,
        scrollable = true,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("knowledge-tree-milestone-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JTextField(
                value = title,
                onValueChange = { title = it },
                modifier = Modifier.testTag("knowledge-tree-ms-title-input"),
                label = stringResource(R.string.knowledge_ui_tree_ms_title),
                placeholder = stringResource(R.string.knowledge_ui_tree_ms_title_placeholder),
                singleLine = true,
                enabled = !busy,
            )
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.knowledge_ui_tree_ms_target),
                    subtitle = target.takeIf { it.isNotBlank() }?.let { formatDayHeading(it) }
                        ?: stringResource(R.string.knowledge_ui_tree_ms_target_unset),
                    leadingIcon = PersonaIcons.calendarView,
                    onClick = if (!busy) ({ pickingDate = true }) else null,
                    trailing = if (target.isNotBlank()) ({
                        JButton(
                            stringResource(R.string.knowledge_ui_tree_ms_target_clear),
                            { target = "" },
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            enabled = !busy,
                        )
                    }) else null,
                )
            }
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                JSectionHeader(stringResource(R.string.knowledge_ui_tree_ms_state))
                Row(
                    Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    listOf(
                        KnowledgeMilestoneState.Open,
                        KnowledgeMilestoneState.Accepted,
                        KnowledgeMilestoneState.NotAccepted,
                    ).forEach { option ->
                        JChip(
                            text = stringResource(option.labelRes()),
                            selected = state == option,
                            onClick = { if (!busy) state = option },
                            modifier = Modifier.testTag("knowledge-tree-ms-state-${option.wire}"),
                            status = option.tagStatus(),
                        )
                    }
                }
            }
            error?.let { JNotice(it.text(), status = Status.NeedsYou) }
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (editId != null && onRemove != null) {
                    JButton(
                        stringResource(R.string.knowledge_ui_tree_remove),
                        { onRemove(editId) },
                        modifier = Modifier.testTag("knowledge-tree-ms-remove"),
                        kind = JButtonKind.Destructive,
                        size = JButtonSize.Medium,
                        enabled = !busy,
                    )
                }
                Spacer(Modifier.weight(1f))
                JButton(
                    stringResource(R.string.knowledge_ui_cancel),
                    onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !busy,
                )
                JButton(
                    stringResource(R.string.knowledge_ui_save),
                    {
                        onSave(
                            KnowledgeMilestoneEdit(
                                id = editId,
                                title = trimmedTitle,
                                target = target,
                                state = state,
                            ),
                        )
                    },
                    modifier = Modifier.testTag("knowledge-tree-ms-save"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = trimmedTitle.isNotEmpty() && !busy,
                    loading = busy,
                    loadingText = stringResource(R.string.knowledge_ui_saving),
                )
            }
        }
    }

    if (pickingDate) {
        val initialDate = remember(target) { runCatching { LocalDate.parse(target) }.getOrNull() }
        JDatePickerDialog(
            initial = initialDate,
            onPick = { picked ->
                target = picked.toString()
                pickingDate = false
            },
            onDismiss = { pickingDate = false },
        )
    }
}
