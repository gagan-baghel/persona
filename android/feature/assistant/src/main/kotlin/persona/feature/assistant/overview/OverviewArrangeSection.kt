package persona.feature.assistant.overview

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewNavigationState
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSwitch
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.navigation.ArrangedOverviewItem
import persona.core.domain.navigation.OverviewSectionId
import persona.feature.assistant.R

@Composable
internal fun overviewSectionTitle(section: OverviewSectionId): String = when (section) {
    OverviewSectionId.NeedsYou -> stringResource(R.string.assistant_overview_section_needs_you)
    OverviewSectionId.Unread -> stringResource(R.string.assistant_overview_section_unread)
    OverviewSectionId.Active -> stringResource(R.string.assistant_overview_section_active)
}

/** Header banner displayed while arranging Overview (`EditHead` in `web/src/views/extensions/OverviewArrange.tsx`). */
@Composable
internal fun OverviewArrangeHeader(
    navState: OverviewNavigationState,
    canUndoReset: Boolean,
    onReset: () -> Unit,
    onUndoReset: () -> Unit,
    onDone: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val statusText = when {
        navState.syncStatus == NavigationSyncStatus.ReadOnly ->
            stringResource(R.string.assistant_overview_arrange_read_only)
        navState.syncStatus == NavigationSyncStatus.Error ->
            stringResource(R.string.assistant_overview_arrange_error)
        navState.syncStatus == NavigationSyncStatus.LocalOnly ->
            stringResource(R.string.assistant_overview_arrange_local_only)
        navState.sectionsLocalOnly ->
            stringResource(R.string.assistant_overview_arrange_sections_local)
        else ->
            stringResource(R.string.assistant_overview_arrange_synced)
    }

    JCard(modifier = modifier.testTag("overview-arrange-header")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(stringResource(R.string.assistant_overview_arrange_title), style = type.headline, color = palette.ink)
                    Text(stringResource(R.string.assistant_overview_arrange_hint), style = type.caption, color = palette.ink2)
                }
            }
            Text(statusText, style = type.caption, color = palette.ink3)
            if (canUndoReset) {
                JInlineStatus(
                    text = stringResource(R.string.assistant_overview_arrange_reset_done),
                    tone = InlineTone.Done,
                    action = {
                        JButton(
                            text = stringResource(R.string.assistant_overview_arrange_undo),
                            onClick = onUndoReset,
                            modifier = Modifier.testTag("overview-arrange-undo"),
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                        )
                    },
                )
            }
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (navState.entries.isNotEmpty()) {
                    JButton(
                        text = stringResource(R.string.assistant_overview_arrange_reset),
                        onClick = onReset,
                        modifier = Modifier.testTag("overview-arrange-reset"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = navState.syncStatus != NavigationSyncStatus.ReadOnly,
                    )
                }
                JButton(
                    text = stringResource(R.string.assistant_overview_arrange_done),
                    onClick = onDone,
                    modifier = Modifier.testTag("overview-arrange-done"),
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                )
            }
        }
    }
}

/** One built-in section's edit bar in Arrange mode (`SectionBar` in `OverviewArrange.tsx`). */
@Composable
internal fun OverviewArrangeSectionBar(
    item: ArrangedOverviewItem.Section,
    index: Int,
    totalCount: Int,
    readOnly: Boolean,
    onMove: (delta: Int) -> Unit,
    onToggleVisible: (visible: Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val title = overviewSectionTitle(item.section)
    val alwaysShown = item.section in OverviewSectionId.alwaysShown
    val subtitle = when {
        alwaysShown -> stringResource(R.string.assistant_overview_arrange_always_shown)
        item.hidden -> stringResource(R.string.assistant_overview_arrange_section_hidden)
        else -> null
    }
    val showLabel = stringResource(R.string.assistant_overview_arrange_show, title)

    JCard(modifier = modifier.testTag("overview-arrange-section-${item.section.wire}")) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = title,
                    style = type.bodyStrong,
                    color = if (item.hidden) palette.ink3 else palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (subtitle != null) {
                    Text(subtitle, style = type.caption, color = palette.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            JIconButton(
                icon = PersonaIcons.queueUp,
                contentDescription = stringResource(R.string.assistant_overview_arrange_earlier, title),
                onClick = { onMove(-1) },
                modifier = Modifier.testTag("overview-move-up-${item.section.wire}"),
                enabled = !readOnly && index > 0,
                raised = false,
            )
            JIconButton(
                icon = PersonaIcons.queueDown,
                contentDescription = stringResource(R.string.assistant_overview_arrange_later, title),
                onClick = { onMove(1) },
                modifier = Modifier.testTag("overview-move-down-${item.section.wire}"),
                enabled = !readOnly && index < totalCount - 1,
                raised = false,
            )
            if (!alwaysShown) {
                JSwitch(
                    checked = !item.hidden,
                    onCheckedChange = { onToggleVisible(it) },
                    modifier = Modifier
                        .testTag("overview-toggle-${item.section.wire}")
                        .semantics { contentDescription = showLabel },
                    enabled = !readOnly,
                )
            }
        }
    }
}

/** One extension `overview_card`'s edit bar in Arrange mode (`EditBar` in `OverviewArrange.tsx`). */
@Composable
internal fun OverviewArrangeCardBar(
    item: ArrangedOverviewItem.Card<ExtensionUiPlace>,
    index: Int,
    totalCount: Int,
    readOnly: Boolean,
    onMove: (delta: Int) -> Unit,
    onToggleVisible: (visible: Boolean) -> Unit,
    onSpanChange: (OverviewCardSpan) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val place = item.card
    val title = place.title.ifBlank { place.id }
    val subtitle = if (item.hidden) {
        stringResource(R.string.assistant_overview_arrange_card_hidden)
    } else {
        overviewExtensionSubtitle(place.extensionName, title)
    }
    val showLabel = stringResource(R.string.assistant_overview_arrange_show, title)

    JCard(modifier = modifier.testTag("overview-arrange-card-${place.extension}-${place.id}")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Text(
                        text = title,
                        style = type.bodyStrong,
                        color = if (item.hidden) palette.ink3 else palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (subtitle != null) {
                        Text(subtitle, style = type.caption, color = palette.ink3, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
                JIconButton(
                    icon = PersonaIcons.queueUp,
                    contentDescription = stringResource(R.string.assistant_overview_arrange_earlier, title),
                    onClick = { onMove(-1) },
                    modifier = Modifier.testTag("overview-move-up-${place.extension}-${place.id}"),
                    enabled = !readOnly && index > 0,
                    raised = false,
                )
                JIconButton(
                    icon = PersonaIcons.queueDown,
                    contentDescription = stringResource(R.string.assistant_overview_arrange_later, title),
                    onClick = { onMove(1) },
                    modifier = Modifier.testTag("overview-move-down-${place.extension}-${place.id}"),
                    enabled = !readOnly && index < totalCount - 1,
                    raised = false,
                )
                JSwitch(
                    checked = !item.hidden,
                    onCheckedChange = { onToggleVisible(it) },
                    modifier = Modifier
                        .testTag("overview-toggle-${place.extension}-${place.id}")
                        .semantics { contentDescription = showLabel },
                    enabled = !readOnly,
                )
            }
            if (!readOnly) {
                JSegmented(
                    options = listOf(
                        JSegment(stringResource(R.string.assistant_overview_arrange_span_half)),
                        JSegment(stringResource(R.string.assistant_overview_arrange_span_full)),
                    ),
                    selected = if (item.span == OverviewCardSpan.Full) 1 else 0,
                    onSelect = { idx -> onSpanChange(if (idx == 1) OverviewCardSpan.Full else OverviewCardSpan.Half) },
                    modifier = Modifier.testTag("overview-span-${place.extension}-${place.id}"),
                    compact = true,
                )
            }
        }
    }
}
