package persona.feature.agents

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.runtime.LaunchedEffect
import persona.core.moduleapi.SecondaryPlacementActions
import persona.core.moduleapi.SecondaryAction.DirectoryIncludeHidden
import persona.core.moduleapi.SecondaryPlacement
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.sort.AgentQuickFilter
import persona.core.domain.sort.isNestedSubtask

@Composable
internal fun rememberDirectoryPlacement(
    model: AgentsViewModel,
    includeHidden: Boolean,
    sidebar: Boolean,
): SecondaryPlacement {
    val directory = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentsDirectory)
    // The merged sidebar shares the list model but never offers the toggle.
    if (includeHidden && (sidebar || !directory.shown(DirectoryIncludeHidden))) {
        LaunchedEffect(model) { model.setIncludeHidden(false) }
    }
    return directory
}

internal fun LazyListScope.agentsDirectoryBarItem(
    sidebar: Boolean,
    page: AgentsPageState,
    placement: SecondaryPlacement,
    onToggleIncludeHidden: () -> Unit,
) {
    if (sidebar || !page.loaded) return
    val count = if (page.pagination.paged && page.settings.quick == AgentQuickFilter.All &&
        page.settings.query.isEmpty() && page.settings.machineFilter.isEmpty()
    ) {
        page.allCount
    } else {
        page.list.groups.sumOf { g -> g.rows.count { !it.isNestedSubtask } }
    }
    item("directory-bar") {
        AgentsDirectoryBar(
            sessionCount = count,
            includeHidden = page.includeHidden,
            placement = placement,
            toggleIncludeHidden = onToggleIncludeHidden,
        )
    }
}

/**
 * Directory bar above the Agents session list (#26541, #26611):
 * displays a properly pluralized session count ("1 session" vs "N sessions") and styles
 * "Include hidden sessions" as a proper secondary button control.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun AgentsDirectoryBar(
    sessionCount: Int,
    includeHidden: Boolean,
    placement: SecondaryPlacement,
    toggleIncludeHidden: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.xs)
            .testTag("agents-directory-bar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = pluralStringResource(R.plurals.agents_count_sessions, sessionCount, sessionCount),
                modifier = Modifier.testTag("agents-session-count"),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
            SecondaryPlacementActions(placement, listOf(DirectoryIncludeHidden), Modifier.testTag("agents-directory-more")) { _, dismiss ->
                val onToggleIncludeHidden = {
                    dismiss()
                    toggleIncludeHidden()
                }
                JButton(
                    text = stringResource(
                        if (includeHidden) R.string.agents_showing_hidden_sessions
                        else R.string.agents_include_hidden_sessions,
                    ),
                    onClick = onToggleIncludeHidden,
                    modifier = Modifier.testTag("agents-include-hidden"),
                    kind = if (includeHidden) JButtonKind.Primary else JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.folder,
                )
            }
        }
        if (includeHidden) {
            Text(
                text = stringResource(R.string.agents_hidden_temporary_note),
                modifier = Modifier.testTag("agents-hidden-note"),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        }
    }
}
