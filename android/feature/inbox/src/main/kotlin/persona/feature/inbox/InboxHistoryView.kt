package persona.feature.inbox

import androidx.annotation.StringRes
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsPropertyKey
import androidx.compose.ui.semantics.SemanticsPropertyReceiver
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import persona.core.navigation.TodoDetailRoute

internal val HistoryRowFocusedKey = SemanticsPropertyKey<Boolean>("HistoryRowFocused")
internal var SemanticsPropertyReceiver.historyRowFocused by HistoryRowFocusedKey

@StringRes
internal fun HistoryHeldReason.stringRes(): Int = when (this) {
    HistoryHeldReason.NotOwnerAction -> R.string.inbox_history_held_not_owner_action
    HistoryHeldReason.QuoteUnverified -> R.string.inbox_history_held_quote_unverified
    HistoryHeldReason.QuoteUsed -> R.string.inbox_history_held_quote_used
    HistoryHeldReason.Briefing -> R.string.inbox_history_held_briefing
    HistoryHeldReason.Silent -> R.string.inbox_history_held_silent
    HistoryHeldReason.Dedup12h -> R.string.inbox_history_held_dedup_12h
    HistoryHeldReason.FragmentBatch -> R.string.inbox_history_held_fragment_batch
    HistoryHeldReason.Immersive -> R.string.inbox_history_held_immersive
    HistoryHeldReason.Quiet -> R.string.inbox_history_held_quiet
    HistoryHeldReason.DeepDeferred -> R.string.inbox_history_held_deep_deferred
    HistoryHeldReason.Generic -> R.string.inbox_history_held_generic
}

@StringRes
private fun InboxHistoryFilter.labelRes(): Int = when (this) {
    InboxHistoryFilter.All -> R.string.inbox_history_filter_all
    InboxHistoryFilter.Unhandled -> R.string.inbox_history_filter_unhandled
    InboxHistoryFilter.Handled -> R.string.inbox_history_filter_handled
}

@StringRes
private fun InboxHistoryDestination.labelRes(): Int = when (this) {
    is InboxHistoryDestination.Conversation,
    is InboxHistoryDestination.SourceConversation,
    is InboxHistoryDestination.Session,
    -> R.string.inbox_history_open_chat
    is InboxHistoryDestination.Todo -> R.string.inbox_history_open_todo
    is InboxHistoryDestination.Url -> R.string.inbox_history_open_link
}

/**
 * Lazy list body for the Inbox History tab (#23024).
 * Replaces the Inbox list, search field, and Inbox-specific actions completely.
 */
internal fun LazyListScope.inboxHistoryItems(
    controller: InboxHistoryController,
    focusedEntryId: String?,
    navigator: Navigator,
    openUrl: (String) -> Unit,
) {
    val shown = controller.visibleEntries

    item("history-filters", contentType = "history-filters") {
        InboxHistoryFilterBar(
            selected = controller.filter,
            onSelect = controller::selectFilter,
        )
    }

    if (controller.ackError) {
        item("history-ack-error", contentType = "history-notice") {
            Spacer(Modifier.height(Tokens.Space.s))
            JNotice(
                text = stringResource(R.string.inbox_history_ack_failed),
                status = Status.Error,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.inbox_close),
                onAction = controller::clearAckError,
                inlineAction = true,
            )
        }
    }

    val errorText = controller.loadError
    if (errorText != null && shown.isNotEmpty()) {
        item("history-load-error", contentType = "history-notice") {
            Spacer(Modifier.height(Tokens.Space.s))
            JNotice(
                text = errorText.ifBlank { stringResource(R.string.inbox_history_failed_title) },
                status = Status.Error,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.inbox_retry),
                onAction = { controller.refresh() },
                inlineAction = true,
            )
        }
    }

    if (shown.isEmpty()) {
        item("history-empty", contentType = "history-empty") {
            Spacer(Modifier.height(Tokens.Space.s))
            InboxHistoryEmptyState(
                loadState = controller.loadState,
                filter = controller.filter,
                onRetry = { controller.refresh() },
            )
        }
    } else {
        items(shown, key = { "history:${it.id}" }, contentType = { "history-row" }) { entry ->
            Spacer(Modifier.height(Tokens.Space.s))
            InboxHistoryRowCard(
                entry = entry,
                busy = entry.id in controller.busyIds,
                focused = entry.id == focusedEntryId,
                onOpen = { destination -> openHistoryDestination(destination, navigator, openUrl) },
                onToggleAck = { controller.toggleAck(entry) },
            )
        }
    }
}

/** `All · Unhandled · Handled` filter strip — All first, strictly no numeric counts. */
@Composable
internal fun InboxHistoryFilterBar(
    selected: InboxHistoryFilter,
    onSelect: (InboxHistoryFilter) -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier
            .testTag("inbox-history-filters")
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .padding(vertical = Tokens.Space.xs),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        InboxHistoryFilter.entries.forEach { option ->
            val isSelected = option == selected
            JChip(
                text = stringResource(option.labelRes()),
                selected = isSelected,
                onClick = { onSelect(option) },
                role = Role.Tab,
                modifier = Modifier
                    .testTag("inbox-history-filter-${option.name.lowercase()}")
                    .semantics { this.selected = isSelected },
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun InboxHistoryRowCard(
    entry: InboxHistoryEntry,
    busy: Boolean,
    focused: Boolean,
    onOpen: (InboxHistoryDestination) -> Unit,
    onToggleAck: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val res = LocalResources.current
    val clock = LocalInboxClock.current
    val zone = LocalInboxZone.current
    val locale = currentLocale
    val timeText = entry.at?.let { displayTime(it.toString(), locale, res, zone, clock()) }
    val sourceText = entry.sourceLabel
        ?: if (entry.isRoutine) stringResource(R.string.inbox_history_scheduled_tasks) else null
    val titleText = entry.title.ifBlank { stringResource(R.string.inbox_history_untitled) }
    val destination = entry.destination
    val focusModifier = if (focused) {
        Modifier.border(Tokens.Size.lineMedium, palette.accent, PersonaTheme.shapes.cardShape)
    } else {
        Modifier
    }

    JCard(
        modifier = modifier
            .testTag("inbox-history-row-${entry.id}")
            .semantics { historyRowFocused = focused }
            .then(focusModifier),
        onClick = destination?.let { target -> { onOpen(target) } },
        padding = Tokens.Space.m,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JIcon(
                    icon = if (entry.isRoutine) PersonaIcons.schedule else PersonaIcons.notification,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = palette.ink2,
                    decorative = true,
                )
                if (sourceText != null) {
                    Text(
                        text = sourceText,
                        style = type.labelSmall,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                } else {
                    Spacer(Modifier.weight(1f))
                }
                if (timeText != null) {
                    Text(
                        text = timeText,
                        style = type.caption,
                        color = palette.ink3,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }

            Text(
                text = titleText,
                style = type.headline,
                color = palette.ink,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )

            entry.summary?.let { body ->
                Text(
                    text = body,
                    style = type.callout,
                    color = palette.ink2,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            entry.extraLines.forEach { line ->
                Text(
                    text = line,
                    style = type.caption,
                    color = palette.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            entry.heldReason?.let { reason ->
                Row(
                    modifier = Modifier
                        .testTag("inbox-history-held-reason-${entry.id}")
                        .clip(RoundedCornerShape(Tokens.Radius.badge))
                        .background(palette.surfaceStrong)
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JIcon(
                        icon = PersonaIcons.muted,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = palette.ink2,
                        decorative = true,
                    )
                    Text(
                        text = stringResource(reason.stringRes()),
                        style = type.caption,
                        color = palette.ink2,
                    )
                }
            }

            if (destination != null || entry.canAck) {
                Spacer(Modifier.height(Tokens.Space.xxs))
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (destination != null) {
                        JButton(
                            text = stringResource(destination.labelRes()),
                            onClick = { onOpen(destination) },
                            modifier = Modifier.testTag("inbox-history-open-${entry.id}"),
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.open,
                        )
                    }
                    if (entry.canAck) {
                        JButton(
                            text = stringResource(
                                if (entry.isHandled) R.string.inbox_history_reopen
                                else R.string.inbox_history_mark_handled,
                            ),
                            onClick = onToggleAck,
                            modifier = Modifier.testTag("inbox-history-ack-${entry.id}"),
                            kind = if (entry.isHandled) JButtonKind.Quiet else JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            enabled = !busy,
                            loading = busy,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun InboxHistoryEmptyState(
    loadState: InboxHistoryLoadState,
    filter: InboxHistoryFilter,
    onRetry: () -> Unit,
) {
    when (loadState) {
        InboxHistoryLoadState.Idle, InboxHistoryLoadState.Loading -> Box(
            Modifier.testTag("inbox-history-loading").fillMaxWidth(),
        ) {
            JLoading(text = stringResource(R.string.inbox_history_loading))
        }
        InboxHistoryLoadState.Unsupported -> JEmptyState(
            title = stringResource(R.string.inbox_history_unsupported_title),
            description = stringResource(R.string.inbox_history_unsupported_body),
            modifier = Modifier.testTag("inbox-history-unsupported"),
            icon = PersonaIcons.notification,
        )
        InboxHistoryLoadState.Failed -> JEmptyState(
            title = stringResource(R.string.inbox_history_failed_title),
            description = stringResource(R.string.inbox_history_failed_body),
            modifier = Modifier.testTag("inbox-history-failed"),
            icon = PersonaIcons.error,
            action = {
                JButton(
                    text = stringResource(R.string.inbox_history_try_again),
                    onClick = onRetry,
                    kind = JButtonKind.Secondary,
                )
            },
        )
        InboxHistoryLoadState.Ready -> when (filter) {
            InboxHistoryFilter.All -> JEmptyState(
                title = stringResource(R.string.inbox_history_empty_all_title),
                description = stringResource(R.string.inbox_history_empty_all_body),
                modifier = Modifier.testTag("inbox-history-empty-all"),
                icon = PersonaIcons.notification,
            )
            InboxHistoryFilter.Unhandled -> JEmptyState(
                title = stringResource(R.string.inbox_history_empty_unhandled_title),
                description = stringResource(R.string.inbox_history_empty_unhandled_body),
                modifier = Modifier.testTag("inbox-history-empty-unhandled"),
                icon = PersonaIcons.notification,
            )
            InboxHistoryFilter.Handled -> JEmptyState(
                title = stringResource(R.string.inbox_history_empty_handled_title),
                description = stringResource(R.string.inbox_history_empty_handled_body),
                modifier = Modifier.testTag("inbox-history-empty-handled"),
                icon = PersonaIcons.success,
            )
        }
    }
}

private fun openHistoryDestination(
    destination: InboxHistoryDestination,
    navigator: Navigator,
    openUrl: (String) -> Unit,
) {
    when (destination) {
        is InboxHistoryDestination.Conversation ->
            navigator.navigate(ChatRoute(destination.machineId, destination.sessionId, ConversationKind.Assistant))
        is InboxHistoryDestination.SourceConversation ->
            navigator.navigate(ChatRoute(destination.machineId, destination.sessionId, ConversationKind.Assistant))
        is InboxHistoryDestination.Session ->
            navigator.navigate(ChatRoute(destination.machineId, destination.sessionId))
        is InboxHistoryDestination.Todo ->
            navigator.navigate(TodoDetailRoute(destination.todoId))
        is InboxHistoryDestination.Url -> openUrl(destination.url)
    }
}

@Composable
internal fun rememberHistoryUrlOpener(): (String) -> Unit {
    val uriHandler = LocalUriHandler.current
    return { url ->
        try {
            uriHandler.openUri(url)
        } catch (_: Exception) {
            // Ignore malformed or unhandled external links.
        }
    }
}
