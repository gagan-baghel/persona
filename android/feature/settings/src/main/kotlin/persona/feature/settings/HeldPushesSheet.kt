package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.navigation3.runtime.NavKey
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JDisclosureButton
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.HeldPushDestination
import persona.core.domain.tasks.HeldPushItem
import persona.core.domain.tasks.HeldPushReasonKind
import persona.core.domain.tasks.heldPushDestination
import persona.core.domain.tasks.heldPushReasonKind
import persona.core.navigation.ChatRoute
import persona.core.navigation.TodoDetailRoute

/**
 * On-demand bottom sheet for Settings › Notifications › Held pushes, aligned with
 * `web/src/views/assistant/HeldPushes.tsx`: groups today's P1 (expanded) and P2 (folded by default),
 * shows folded `also` summaries, plain-language reasons, short localized timestamps, and typed navigation.
 */
@Composable
internal fun HeldPushesSheet(
    state: HeldPushesUiState,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onNavigate: ((NavKey) -> Unit)? = null,
) {
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.settings_push_grading_held_title),
        modifier = Modifier.testTag("held-pushes-sheet"),
    ) {
        HeldPushesContent(
            state = state,
            onRefresh = onRefresh,
            onDismiss = onDismiss,
            onNavigate = onNavigate,
        )
    }
}

@Composable
internal fun HeldPushesContent(
    state: HeldPushesUiState,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onNavigate: ((NavKey) -> Unit)? = null,
) {
    var showP2 by remember { mutableStateOf(false) }
    val groups = state.groups

    LazyColumn(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("held-pushes-list"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        item("held-header") {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(
                    text = stringResource(R.string.settings_push_grading_held_explanation),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.weight(1f),
                )
                JTextButton(
                    text = stringResource(R.string.settings_push_grading_refresh),
                    onClick = onRefresh,
                    icon = PersonaIcons.retry,
                    loading = state.loading,
                    modifier = Modifier.testTag("held-pushes-refresh"),
                )
            }
        }
        if (state.unsupported) {
            item("held-unsupported") {
                JNotice(
                    text = stringResource(R.string.settings_push_grading_held_unsupported),
                    icon = PersonaIcons.notifications,
                    modifier = Modifier.testTag("held-pushes-unsupported"),
                )
            }
        }
        if (state.failed) {
            item("held-error") {
                JNotice(
                    text = stringResource(R.string.settings_push_grading_held_load_failed),
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_push_grading_retry),
                    onAction = onRefresh,
                    modifier = Modifier.testTag("held-pushes-error"),
                )
            }
        }
        if (state.loading && groups.total == 0 && !state.failed && !state.unsupported) {
            item("held-loading") {
                JLoading(text = stringResource(R.string.settings_push_grading_held_loading))
            }
        } else if (!state.unsupported && groups.total == 0 && !state.failed) {
            item("held-empty") {
                JEmptyState(
                    title = stringResource(R.string.settings_push_grading_held_empty),
                    description = stringResource(R.string.settings_push_grading_held_empty_detail),
                    icon = PersonaIcons.notifications,
                    modifier = Modifier.testTag("held-pushes-empty"),
                )
            }
        }
        if (groups.p1.isNotEmpty()) {
            item("held-p1-header") {
                JSectionHeader(stringResource(R.string.settings_push_grading_held_p1_count, groups.p1.size))
            }
            itemsIndexed(groups.p1, key = { _, item -> "p1:${item.id}" }) { index, item ->
                HeldPushItemRow(
                    item = item,
                    position = GroupPosition.of(index, groups.p1.size),
                    knownTodoIds = state.knownTodoIds,
                    onDismiss = onDismiss,
                    onNavigate = onNavigate,
                )
            }
        }
        if (groups.p2.isNotEmpty()) {
            item("held-p2-header") {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JSectionHeader(
                        title = stringResource(R.string.settings_push_grading_held_p2_count, groups.p2.size),
                        modifier = Modifier.weight(1f),
                    )
                    JDisclosureButton(
                        open = showP2,
                        onToggle = { showP2 = !showP2 },
                        label = stringResource(R.string.settings_push_grading_held_p2_toggle),
                        modifier = Modifier.testTag("held-pushes-p2-toggle"),
                    )
                }
            }
            if (showP2) {
                itemsIndexed(groups.p2, key = { _, item -> "p2:${item.id}" }) { index, item ->
                    HeldPushItemRow(
                        item = item,
                        position = GroupPosition.of(index, groups.p2.size),
                        knownTodoIds = state.knownTodoIds,
                        onDismiss = onDismiss,
                        onNavigate = onNavigate,
                    )
                }
            }
        }
    }
}

@Composable
private fun HeldPushItemRow(
    item: HeldPushItem,
    position: GroupPosition,
    knownTodoIds: Set<String>,
    onDismiss: () -> Unit,
    onNavigate: ((NavKey) -> Unit)?,
) {
    val uriHandler = LocalUriHandler.current
    val locale = currentLocale
    val destination = remember(item.record, knownTodoIds) {
        heldPushDestination(item.record, knownTodoIds)
    }
    val action: (() -> Unit)? = when (destination) {
        is HeldPushDestination.Todo -> onNavigate?.let { navigate ->
            {
                onDismiss()
                navigate(TodoDetailRoute(destination.id))
            }
        }
        is HeldPushDestination.Session -> onNavigate?.let { navigate ->
            {
                onDismiss()
                navigate(ChatRoute(destination.machineId, destination.sessionId))
            }
        }
        is HeldPushDestination.Url -> ({ uriHandler.openUri(destination.url) })
        null -> null
    }
    val timeText = remember(item.date, locale) {
        LocalizedFormats.format(item.date, LocalizedFormats.TIME, locale)
    }
    val reasonText = heldPushReasonLabel(item.record.reason)
    val metaLine = remember(reasonText, item.record.manager) {
        listOfNotNull(reasonText, item.record.manager?.trim()?.takeIf(String::isNotEmpty)).joinToString(" · ")
    }
    val primary = item.summaries.firstOrNull()?.takeIf(String::isNotBlank)
        ?: stringResource(R.string.settings_push_grading_held_untitled)
    val folded = item.summaries.drop(1)

    JGroupItem(position) {
        JRow(
            modifier = Modifier.testTag("held-push-row-${item.id}"),
            onClick = action,
            trailing = {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    Text(
                        text = timeText,
                        style = PersonaTheme.type.micro,
                        color = PersonaTheme.palette.ink3,
                        maxLines = 1,
                    )
                    if (action != null) {
                        JIcon(
                            PersonaIcons.forward,
                            contentDescription = null,
                            decorative = true,
                            size = Tokens.Space.m,
                            tint = PersonaTheme.palette.ink3,
                        )
                    }
                }
            },
        ) {
            Column(
                modifier = Modifier
                    .weight(1f)
                    .padding(end = Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = primary,
                    style = PersonaTheme.type.body,
                    color = PersonaTheme.palette.ink,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
                folded.forEach { extra ->
                    Text(
                        text = extra,
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    text = metaLine,
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
internal fun heldPushReasonLabel(reason: String): String = when (heldPushReasonKind(reason)) {
    HeldPushReasonKind.Briefing -> stringResource(R.string.settings_push_grading_reason_briefing)
    HeldPushReasonKind.Silent -> stringResource(R.string.settings_push_grading_reason_silent)
    HeldPushReasonKind.Dedup12h -> stringResource(R.string.settings_push_grading_reason_dedup)
    HeldPushReasonKind.FragmentBatch -> stringResource(R.string.settings_push_grading_reason_fragment)
    HeldPushReasonKind.ImmersiveHeld -> stringResource(R.string.settings_push_grading_reason_immersive)
    HeldPushReasonKind.QuietHeld -> stringResource(R.string.settings_push_grading_reason_quiet)
    HeldPushReasonKind.DeepDeferred -> stringResource(R.string.settings_push_grading_reason_deep)
    HeldPushReasonKind.DecisionGateNotOwnerAction -> stringResource(R.string.settings_push_grading_reason_not_owner)
    HeldPushReasonKind.DecisionGateQuoteUnverified -> stringResource(R.string.settings_push_grading_reason_quote_unverified)
    HeldPushReasonKind.DecisionGateQuoteUsed -> stringResource(R.string.settings_push_grading_reason_quote_used)
}
