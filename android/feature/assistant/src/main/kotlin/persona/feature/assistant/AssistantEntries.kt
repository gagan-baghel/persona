package persona.feature.assistant

import androidx.compose.runtime.Composable
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import persona.core.navigation.AssistantRepositoriesRoute
import persona.core.navigation.AssistantRoute
import persona.core.navigation.AssistantSettingsRoute
import persona.core.navigation.AssistantSkillsRoute
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import persona.core.navigation.SavedPromptsRoute
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute
import persona.core.navigation.StarredMessagesRoute
import persona.core.navigation.UsageCalendarRoute
import persona.feature.assistant.settings.AssistantSettingsScreen
import persona.feature.assistant.settings.AssistantSettingsStart
import persona.feature.assistant.settings.LocalSavedPromptsStore
import persona.feature.assistant.settings.SavedPromptsPage

fun EntryProviderScope<NavKey>.assistantEntries(
    navigator: Navigator,
    content: @Composable () -> Unit = { ConnectedAssistant(navigator) },
) {
    entry<AssistantRoute> { AssistantAppHost(navigator) { content() } }
    entry<StarredMessagesRoute> { AssistantAppHost(navigator) { StarredMessagesDestination(navigator) } }
    entry<UsageCalendarRoute> { AssistantAppHost(navigator) { UsageCalendarDestination(navigator) } }
    // Settings › AI › Assistant: the same page the Persona tab opens in place, as a page of its own.
    entry<AssistantSettingsRoute> { AssistantAppHost(navigator) { AssistantSettingsPage(navigator) } }
    // Settings › Repositories: the current assistant's bound repositories, opened directly from Settings home.
    entry<AssistantRepositoriesRoute> { AssistantAppHost(navigator) { AssistantSettingsPage(navigator, AssistantSettingsStart.Repositories) } }
    // Settings › Skills: the skills available on the current assistant's machine, opened directly from Settings home.
    entry<AssistantSkillsRoute> { AssistantAppHost(navigator) { AssistantSettingsPage(navigator, AssistantSettingsStart.Skills) } }
    // Settings › Saved Prompts: the current assistant's reusable `/` prompts, opened directly from Settings home.
    entry<SavedPromptsRoute> { AssistantAppHost(navigator) { SavedPromptsDestination(navigator) } }
}

@Composable
private fun AssistantSettingsPage(
    navigator: Navigator,
    initialStart: AssistantSettingsStart = AssistantSettingsStart.Home,
) {
    val host = LocalAssistantHost.current
    val management = host?.management
    if (management == null) {
        val titleRes = when (initialStart) {
            AssistantSettingsStart.Home -> R.string.assistant_settings_title
            AssistantSettingsStart.Repositories -> R.string.assistant_governance_repositories_title
            AssistantSettingsStart.Skills -> R.string.assistant_settings_skills
        }
        persona.core.designsystem.JListPage(title = androidx.compose.ui.res.stringResource(titleRes), onBack = navigator::back) {
            item { persona.core.designsystem.JEmptyState(androidx.compose.ui.res.stringResource(R.string.assistant_settings_unavailable),
                androidx.compose.ui.res.stringResource(R.string.assistant_settings_unavailable_detail)) }
        }
        return
    }
    AssistantSettingsScreen(management, host.machines, onBack = navigator::back, conversations = host.conversations,
        onOpenConversation = { navigator.navigate(ChatRoute(it.machineId, it.sessionId, ConversationKind.Assistant)) },
        onModelConfiguration = { purpose, owner -> navigator.navigate(persona.core.navigation.ModelPurposeRoute(purpose, owner)) },
        onStandingAuthorizations = { navigator.navigate(SettingsPageRoute(SettingsPage.StandingAuthorizations)) },
        initialStart = initialStart)
}

@Composable
private fun SavedPromptsDestination(navigator: Navigator) {
    val store = LocalSavedPromptsStore.current
    if (store == null) {
        persona.core.designsystem.JListPage(title = androidx.compose.ui.res.stringResource(R.string.assistant_saved_prompts_title), onBack = navigator::back) {
            item {
                persona.core.designsystem.JEmptyState(
                    androidx.compose.ui.res.stringResource(R.string.assistant_saved_prompts_unavailable),
                    androidx.compose.ui.res.stringResource(R.string.assistant_saved_prompts_unavailable_detail),
                )
            }
        }
        return
    }
    androidx.compose.runtime.key(store) { SavedPromptsPage(store, onBack = navigator::back) }
}
