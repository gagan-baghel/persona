package persona.feature.agents

import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.moduleapi.SecondaryAction.*
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.domain.sort.AgentGrouping
import persona.core.domain.sort.AgentListDisplay
import persona.core.domain.sort.AgentSort
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.designsystem.JAction
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.label
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

@Composable
internal fun AgentPlacementMore(
    actions: List<JAction>,
    label: String = stringResource(R.string.agents_action_list_settings),
    icon: PhIcon = PersonaIcons.moreMenu,
) {
    if (actions.isEmpty()) return
    var open by remember { mutableStateOf(false) }
    Box {
        JIconButton(icon, label, { open = true })
        JMenu(open, { open = false }, actions)
    }
}

@Composable
internal fun DirectoryToolbarActions(
    model: AgentsViewModel,
    page: AgentsPageState,
    navigator: persona.core.navigation.Navigator,
    terminalPanes: Boolean,
    onNew: (() -> Unit)?,
    onSearch: (() -> Unit)? = null,
    homeChrome: Boolean = false,
    optionsInSelectedTab: Boolean = false,
) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentsDirectory)
    val history = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentHistory)
    for (action in placement.order(listOf(DirectoryNew, DirectorySearch, DirectorySort, DirectoryStyle, DirectoryTerminalHistory)).filter(placement::pinned)) {
        when (action) {
            DirectoryNew -> if (onNew != null) JIconButton(if (homeChrome) PersonaIcons.compose else PersonaIcons.add,
                stringResource(R.string.agents_action_new_session), onNew, expandOnHomePress = optionsInSelectedTab)
            DirectorySearch -> if (onSearch != null) JIconButton(PersonaIcons.search, stringResource(R.string.agents_action_search), onSearch)
            DirectorySort -> AgentPlacementMore(directorySortActions(model, page),
                stringResource(R.string.agents_menu_sort, page.preferences.sort.label), page.preferences.sort.icon)
            DirectoryStyle -> AgentPlacementMore(directoryStyleActions(model, page),
                stringResource(R.string.agents_menu_display), PersonaIcons.options)
            DirectoryTerminalHistory -> if (terminalPanes) JIconButton(PersonaIcons.terminal, stringResource(R.string.agents_menu_terminals),
                { navigator.navigate(persona.core.navigation.TerminalPanesRoute) })
            else -> Unit
        }
    }
    if (history.pinned(HistoryCompare)) {
        val compare = persona.feature.agents.compareruns.LocalCompareRunsHost.current
        val first = compare?.store?.groups?.collectAsStateWithLifecycle()?.value?.firstOrNull()
        if (first != null) JIconButton(PersonaIcons.pullRequest, stringResource(R.string.agents_compare_menu_action),
            { navigator.navigate(persona.core.navigation.CompareRunsRoute(first.id)) })
    }
}

@Composable
internal fun directorySortActions(model: AgentsViewModel, page: AgentsPageState): List<JAction> {
    if (page.preferences.grouping in setOf(AgentGrouping.State, AgentGrouping.App, AgentGrouping.Recent, AgentGrouping.Direction)) return emptyList()
    return AgentSort.entries.mapIndexed { index, sort ->
        JAction(stringResource(R.string.agents_menu_sort, sort.label), icon = sort.icon,
            checked = page.preferences.sort == sort, separatorBefore = index == 0, onClick = { model.sort(sort) })
    }
}

@Composable
internal fun directoryStyleActions(model: AgentsViewModel, page: AgentsPageState): List<JAction> {
    val display = stringResource(R.string.agents_menu_display)
    return AgentListDisplay.entries.mapIndexed { index, choice ->
        JAction(choice.label, checked = page.preferences.display == choice, section = display.takeIf { index == 0 },
            onClick = { model.display(choice) })
    }
}
