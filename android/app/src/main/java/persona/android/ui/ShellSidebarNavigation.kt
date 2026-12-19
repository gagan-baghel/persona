package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.NavKey
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.SidebarPageGroup
import persona.core.designsystem.NavItem
import persona.core.designsystem.icons.PersonaIcons
import persona.core.contracts.api.canonicalSidebarPageKey
import persona.core.domain.navigation.SIDEBAR_SETTINGS_PAGE
import persona.core.navigation.CoreTasksRoute
import persona.core.navigation.PersonalTodosRoute
import persona.feature.agents.taskskernel.resolveTasksKernelRouting
import persona.feature.assistant.SidebarTasksSplit
import persona.feature.chat.chatWiringSource
import persona.feature.settings.ExtensionSlots
import persona.feature.settings.SettingsServices
import persona.feature.settings.SidebarOrganizerPage

internal fun shellTasksRouting(
    currentAssistant: CurrentAssistant,
    hubFeatures: Set<String>,
    session: ShellSession,
) = resolveTasksKernelRouting(
    current = currentAssistant,
    hubFeatures = hubFeatures,
    hasCoreApi = session.coreTasksApi != null,
    hasPersonalApi = session.personalTodosApi != null,
)

internal fun shellTasksSidebarSplit(
    currentAssistant: CurrentAssistant,
    hubFeatures: Set<String>,
    session: ShellSession,
    onDestination: (NavKey) -> Unit,
): SidebarTasksSplit {
    val routing = shellTasksRouting(currentAssistant, hubFeatures, session)
    return SidebarTasksSplit(
        onCoreTasks = { onDestination(CoreTasksRoute) },
        onPersonalTodos = if (routing.personalTodosAvailable) ({ onDestination(PersonalTodosRoute) }) else null,
    )
}

@Composable
internal fun rememberShellSettingsServices(
    shellServices: SettingsServices,
    extensionSlots: ExtensionSlots?,
    session: ShellSession,
): SettingsServices {
    val wiring by chatWiringSource().current.collectAsStateWithLifecycle()
    val agentsWiring by session.agentsWiring.state.collectAsStateWithLifecycle()
    val placements = wiring?.takeIf { it.scope.path == session.identity && !shellServices.demo }?.uiPlacements
    return remember(
        shellServices, extensionSlots, session.preferences, session.sidebarNavigation, session.assistant,
        session.assistantManagement, session.capabilitiesCatalogApi, session.integrationsProjectionApi,
        session.assistantModulesApi, session.panes, placements, agentsWiring.creation,
    ) {
        shellServices.copy(
            extensionSlots = extensionSlots,
            agentsDisplay = session.preferences,
            sidebarNavigation = session.sidebarNavigation,
            assistant = session.assistant.takeUnless { shellServices.demo },
            assistantManagement = session.assistantManagement.takeUnless { shellServices.demo },
            capabilitiesCatalog = session.capabilitiesCatalogApi.takeUnless { shellServices.demo },
            integrationsProjection = session.integrationsProjectionApi.takeUnless { shellServices.demo },
            assistantModules = session.assistantModulesApi.takeUnless { shellServices.demo },
            uiPlacements = placements,
            homeTerminalAvailable = session.panes?.homeSpaceAvailable?.takeUnless { shellServices.demo },
            agentCreation = agentsWiring.creation.takeUnless { shellServices.demo },
        )
    }
}

internal fun SettingsServices.withSidebarOrganizerPages(pages: List<SidebarOrganizerPage>): SettingsServices =
    copy(sidebarOrganizerPages = pages)

/**
 * Builds the sidebar page list shown in Settings › Organize sidebar, mirroring the sidebar's own destinations
 * using canonical `/api/v1/navigation` page keys, matching Web's single source of truth.
 */
@Composable
internal fun shellSidebarOrganizerPages(
    sidebarPages: List<NavItem>,
    showTodos: Boolean,
    showSchedule: Boolean,
    showKnowledge: Boolean,
    showHealth: Boolean,
    tasksSplit: Boolean = false,
    showPersonalTodos: Boolean = false,
    showHomeTerminal: Boolean = false,
    showPublishedPages: Boolean = false,
): List<SidebarOrganizerPage> = buildList {
    add(SidebarOrganizerPage(
        key = "home",
        label = stringResource(persona.feature.assistant.R.string.assistant_overview_title),
        icon = PersonaIcons.home,
    ))
    add(SidebarOrganizerPage(
        key = "inbox",
        label = stringResource(persona.feature.assistant.R.string.assistant_origin_inbox),
        icon = PersonaIcons.inbox,
    ))
    if (tasksSplit) {
        add(SidebarOrganizerPage(
            key = "tasks",
            label = stringResource(persona.feature.assistant.R.string.assistant_tasks),
            icon = PersonaIcons.goal,
        ))
        if (showPersonalTodos) {
            add(SidebarOrganizerPage(
                key = "todos",
                label = stringResource(persona.feature.assistant.R.string.assistant_personal_todos),
                icon = PersonaIcons.todo,
            ))
        }
    } else if (showTodos) {
        add(SidebarOrganizerPage(
            key = "todos",
            label = stringResource(persona.feature.assistant.R.string.assistant_todos),
            icon = PersonaIcons.todo,
        ))
    }
    if (showSchedule) {
        add(SidebarOrganizerPage(
            key = "routines",
            label = stringResource(persona.feature.assistant.R.string.assistant_info_schedule),
            icon = PersonaIcons.schedule,
        ))
    }
    if (showKnowledge) {
        add(SidebarOrganizerPage(
            key = "kb",
            label = stringResource(persona.feature.assistant.R.string.assistant_info_knowledge),
            icon = PersonaIcons.knowledge,
        ))
    }
    if (showHealth) {
        add(SidebarOrganizerPage(
            key = "health",
            label = stringResource(persona.feature.assistant.R.string.assistant_health),
            icon = PersonaIcons.health,
        ))
    }
    if (showHomeTerminal) {
        add(SidebarOrganizerPage(
            key = "terminal",
            label = stringResource(persona.feature.assistant.R.string.assistant_terminal),
            icon = PersonaIcons.terminal,
        ))
    }
    if (showPublishedPages) {
        add(SidebarOrganizerPage(
            key = "published",
            label = stringResource(persona.core.designsystem.R.string.designsystem_web_publishing_page_title),
            icon = PersonaIcons.servedPage,
        ))
    }
    sidebarPages.forEach { page ->
        val group = page.groupId?.takeIf(String::isNotEmpty)?.let { id ->
            SidebarPageGroup(id = id, title = page.groupTitle?.takeIf(String::isNotEmpty))
        }
        add(SidebarOrganizerPage(
            key = canonicalSidebarPageKey(page.key),
            label = page.label,
            icon = page.icon,
            group = group,
        ))
    }
    add(SidebarOrganizerPage(
        key = SIDEBAR_SETTINGS_PAGE,
        label = stringResource(persona.feature.settings.R.string.settings_title),
        icon = PersonaIcons.settings,
    ))
}
