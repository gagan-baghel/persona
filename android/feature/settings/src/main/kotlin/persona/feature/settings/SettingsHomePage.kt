package persona.feature.settings

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.navigation3.runtime.NavKey
import persona.core.contracts.api.*
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.navigation.*

/** The active modules' Settings pages (#13847), at the start of System; each opens its module's page. */
private fun moduleEntries(pages: List<persona.core.moduleapi.ModuleSettingsPage>): List<HomeEntry> =
    pages.map { HomeEntry(it.route, it.title, it.icon) }

private fun pageEntry(page: SettingsPage, title: Int, icon: PhIcon, subtitle: Int? = null, aliases: Int? = null, value: String? = null) =
    HomeEntry(SettingsPageRoute(page), title, icon, subtitle, aliases, value)

/** Native 4-group Settings home (Preferences, Intelligence, Capabilities, System) with cross-category search. */
@Composable
internal fun SettingsHomePage(
    services: SettingsServices, query: String, onQuery: (String) -> Unit,
    extensionsAvailable: Boolean, inboxSources: Boolean, extensionSummary: String?, channelsAvailable: Boolean, channelList: List<HubChannel>?,
    knowledgeSelectionAvailable: Boolean,
    connection: ConnectionState, translationValue: String?, hubUpdateStatus: HubUpdateStatus?, updateValue: String?,
    selected: NavKey?, onOpen: (SettingsPage) -> Unit, onNavigate: ((NavKey) -> Unit)?, onClose: (() -> Unit)?,
    onDemo: (() -> Unit)?, onExitDemo: (() -> Unit)?,
    footer: @Composable () -> Unit,
) {
    val context = LocalContext.current
    val resources = context.resources
    val assistant = currentAssistant()
    var defaultDigitalAssistant by remember(context) { mutableStateOf(DigitalAssistantSettings.isDefaultAssistant(context)) }
    val digitalAssistantChoice = services.digitalAssistantModel?.choice?.collectAsState()?.value
    val digitalAssistantSubtitle = digitalAssistantChoice?.takeUnless { it.isDefault }?.fullLabel
        ?.takeIf(String::isNotBlank)
        ?.let { stringResource(R.string.settings_digital_assistant_model_summary, it) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        defaultDigitalAssistant = DigitalAssistantSettings.isDefaultAssistant(context)
    }

    val preferencesHomeRows = listOf(
        pageEntry(SettingsPage.General, R.string.settings_home_general, PersonaIcons.settings, R.string.settings_home_general_detail, R.string.settings_search_general_aliases, updateValue),
        pageEntry(SettingsPage.Appearance, R.string.settings_style_title, PersonaIcons.lightMode, aliases = R.string.settings_search_appearance_aliases, value = PersonaTheme.style.label),
        pageEntry(SettingsPage.Persona, R.string.settings_avatar_title, PersonaIcons.persona,
            value = if (LocalPersonaPack.current != null) LocalPersonaName.current else LocalPersonaDesign.current.title),
        pageEntry(SettingsPage.NotificationBackground, R.string.settings_notification_background_title, PersonaIcons.notifications,
            R.string.settings_home_notifications_detail, R.string.settings_search_notifications_aliases),
        HomeEntry(
            key = SettingsPageRoute(SettingsPage.DigitalAssistant),
            title = R.string.settings_digital_assistant_title,
            icon = PersonaIcons.ai,
            subtitle = R.string.settings_digital_assistant_detail,
            aliases = R.string.settings_search_digital_assistant_aliases,
            value = stringResource(
                if (defaultDigitalAssistant) R.string.settings_digital_assistant_active
                else R.string.settings_digital_assistant_inactive,
            ),
            itemKey = "device-digital-assistant",
            subtitleText = digitalAssistantSubtitle,
        ),
    )
    val preferencesSearchRows = listOfNotNull(
        if (services.hasInterfaceLayout()) pageEntry(SettingsPage.InterfaceLayout, R.string.settings_layout_title,
            PersonaIcons.options, R.string.settings_layout_detail) else null,
        pageEntry(SettingsPage.Language, R.string.settings_language_title, PersonaIcons.servedPage),
        services.sidebarNavigation?.let {
            pageEntry(
                SettingsPage.SidebarPages,
                R.string.settings_sidebar_pages_title,
                PersonaIcons.sidebar,
                R.string.settings_sidebar_pages_detail,
                R.string.settings_sidebar_pages_search_aliases,
            )
        },
        pageEntry(SettingsPage.Translation, R.string.settings_translation_title, PersonaIcons.translate, R.string.settings_row_translation_subtitle, value = translationValue),
        pageEntry(SettingsPage.About, R.string.settings_home_about, PersonaIcons.info, R.string.settings_home_about_detail, R.string.settings_search_about_aliases, updateValue),
        pageEntry(SettingsPage.Capsule, R.string.settings_capsule_title, PersonaIcons.notifications),
        pageEntry(SettingsPage.Desktops, R.string.settings_desktops_title, PersonaIcons.laptop),
    )

    val intelligenceHomeRows = listOfNotNull(
        onNavigate?.let {
            HomeEntry(AssistantSettingsRoute, R.string.settings_row_assistant, PersonaIcons.ai,
                R.string.settings_row_assistant_subtitle, R.string.settings_search_assistant_aliases)
        },
        if (!knowledgeSelectionAvailable) null else pageEntry(
            SettingsPage.KnowledgeSelection, R.string.settings_knowledge_selection_title, PersonaIcons.knowledge,
            R.string.settings_knowledge_selection_subtitle, R.string.settings_knowledge_selection_search_aliases,
        ),
        pageEntry(SettingsPage.Triage, R.string.settings_home_automation, PersonaIcons.schedule,
            R.string.settings_home_automation_detail, R.string.settings_search_automation_aliases),
        pageEntry(SettingsPage.StandingAuthorizations, R.string.settings_standing_title, PersonaIcons.privacy,
            R.string.settings_home_permissions_detail, R.string.settings_standing_search_aliases),
    )
    val intelligenceSearchRows = listOfNotNull(
        services.sent?.takeUnless { services.demo }?.let {
            pageEntry(SettingsPage.Sent, R.string.settings_sent_title, PersonaIcons.sentAsYou,
                R.string.settings_sent_subtitle, R.string.settings_search_sent_aliases)
        },
    )

    val capabilitiesHomeRows = listOfNotNull(
        pageEntry(SettingsPage.ModelConfig, R.string.settings_home_models, PersonaIcons.memory, R.string.settings_home_models_detail, R.string.settings_search_models_aliases),
        pageEntry(SettingsPage.AgentSettings, R.string.settings_home_agents, PersonaIcons.agents, R.string.settings_home_agents_detail, R.string.settings_search_agents_aliases),
        onNavigate?.takeUnless { services.demo }?.let {
            HomeEntry(AssistantRepositoriesRoute, R.string.settings_home_repositories, PersonaIcons.gitBranch,
                R.string.settings_home_repositories_detail, R.string.settings_search_repositories_aliases)
        },
        onNavigate?.takeUnless { services.demo }?.let {
            HomeEntry(AssistantSkillsRoute, R.string.settings_home_skills, PersonaIcons.skills,
                R.string.settings_home_skills_detail, R.string.settings_search_skills_aliases)
        },
        onNavigate?.takeUnless { services.demo }?.let {
            HomeEntry(SavedPromptsRoute, R.string.settings_home_prompts, PersonaIcons.document,
                R.string.settings_home_prompts_detail, R.string.settings_search_prompts_aliases)
        },
        pageEntry(
            SettingsPage.Integrations,
            R.string.settings_home_integrations,
            PersonaIcons.plugins,
            R.string.settings_home_integrations_detail,
            R.string.settings_search_integrations_aliases,
            value = ChannelText.listSummary(resources, channelList).takeIf { ChannelText.hasProblem(channelList) } ?: extensionSummary,
        ),
    )
    val capabilitiesSearchRows = listOfNotNull(
        pageEntry(SettingsPage.Providers, R.string.settings_providers_title, PersonaIcons.model),
        pageEntry(SettingsPage.ClaudeCode, R.string.settings_row_claude, PersonaIcons.agents, R.string.settings_row_claude_subtitle),
        pageEntry(SettingsPage.Codex, R.string.settings_row_codex, PersonaIcons.agents, R.string.settings_row_codex_subtitle),
        pageEntry(SettingsPage.Agy, R.string.settings_row_agy, PersonaIcons.agents, R.string.settings_row_agy_subtitle),
        pageEntry(SettingsPage.Connectors, R.string.settings_section_connectors, PersonaIcons.link, R.string.settings_home_connectors_detail, R.string.settings_search_connectors_aliases),
        // Inbox Sources (#5308): the same pages as the Inbox menu, every source, once the hub reports inbox_sources.
        if (!inboxSources) null else HomeEntry(
            ExtensionUiRoute(SUBSCRIPTIONS_UI, "pages", stringResource(R.string.settings_inbox_sources)),
            R.string.settings_inbox_sources, PersonaIcons.inProgress, R.string.settings_inbox_sources_detail,
            R.string.settings_search_inbox_sources_aliases,
        ),
        if (!extensionsAvailable) null else pageEntry(SettingsPage.Extensions, R.string.settings_section_extensions, PersonaIcons.skills, R.string.settings_home_extensions_detail, R.string.settings_search_extensions_aliases, extensionSummary),
        if (!channelsAvailable) null else pageEntry(SettingsPage.Channels, R.string.settings_src_channels_title, PersonaIcons.channels, R.string.settings_home_channels_detail),
        if (!extensionsAvailable || onNavigate == null) null else HomeEntry(
            ExtensionMarketRoute,
            R.string.settings_ext_market,
            PersonaIcons.skills,
            R.string.settings_ext_market_subtitle,
            R.string.settings_search_extensions_aliases,
        ),
    )

    val systemHomeRows = moduleEntries(persona.core.moduleapi.LocalModuleSettingsPages.current.takeIf { onNavigate != null }.orEmpty()) + listOfNotNull(
        pageEntry(SettingsPage.Advanced, R.string.settings_home_advanced, PersonaIcons.options, R.string.settings_home_advanced_detail, R.string.settings_search_advanced_aliases),
        pageEntry(SettingsPage.Diagnostics, R.string.settings_home_connection, PersonaIcons.link, R.string.settings_home_connection_detail, R.string.settings_search_connection_aliases,
            if (services.demo) stringResource(R.string.settings_demo_mode) else connection.label()),
        services.hubs?.let { pageEntry(SettingsPage.Hubs, R.string.settings_row_hubs, PersonaIcons.server, R.string.settings_row_hubs_subtitle) },
        services.hubUpdates?.takeUnless { services.demo }?.let {
            pageEntry(SettingsPage.HubUpdate, R.string.settings_row_hub_update, PersonaIcons.retry,
                R.string.settings_row_hub_update_subtitle, value = HubUpdateText.summary(hubUpdateStatus))
        },
        services.sharingSite?.takeUnless { services.demo }?.let {
            pageEntry(SettingsPage.SharingLinks, R.string.settings_sharing_links_title, PersonaIcons.link,
                R.string.settings_sharing_links_subtitle, R.string.settings_search_sharing_links_aliases)
        },
        pageEntry(SettingsPage.Storage, R.string.settings_storage_title, PersonaIcons.archive),
        pageEntry(SettingsPage.Labs, R.string.settings_home_labs, PersonaIcons.ai, R.string.settings_home_labs_detail, R.string.settings_search_labs_aliases),
    )
    val systemSearchRows = listOfNotNull(
        services.managers?.takeUnless { services.demo }?.let { pageEntry(SettingsPage.Managers, R.string.settings_managers_title, PersonaIcons.person, R.string.settings_managers_hint) },
        pageEntry(SettingsPage.Devices, R.string.settings_devices_title, PersonaIcons.thisDevice, R.string.settings_row_devices_subtitle),
        pageEntry(SettingsPage.Pairing, R.string.settings_row_pairing, PersonaIcons.scanCode, R.string.settings_row_pairing_subtitle),
        pageEntry(SettingsPage.PhoneData, R.string.settings_phone_data_title, PersonaIcons.phone, R.string.settings_row_phone_subtitle),
    )

    val sections = listOf(
        SettingsHomeSection(SettingsHomeGroup.Preferences, preferencesHomeRows, preferencesSearchRows),
        SettingsHomeSection(SettingsHomeGroup.Intelligence, intelligenceHomeRows, intelligenceSearchRows),
        SettingsHomeSection(SettingsHomeGroup.Capabilities, capabilitiesHomeRows, capabilitiesSearchRows),
        SettingsHomeSection(SettingsHomeGroup.System, systemHomeRows, systemSearchRows),
    )
    val searching = query.isNotBlank()
    val visibleSections = sections.mapNotNull { section ->
        val groupLabel = resources.getString(section.group.titleRes)
        val rows = if (!searching) section.homeRows else (section.homeRows + section.searchOnlyRows).filter { entry ->
            val former = (entry.key as? SettingsPageRoute)?.page?.let { page -> settingsFormerEntryAliases(resources, page) }.orEmpty()
            settingsSearchMatches(
                query = query,
                title = resources.getString(entry.title),
                subtitle = entry.subtitle?.let(resources::getString),
                aliases = listOf(groupLabel, entry.aliases?.let(resources::getString).orEmpty(), former).joinToString(" "),
            )
        }
        rows.takeIf { it.isNotEmpty() }?.let { section.group to it }
    }
    val firstAssistantGroup = visibleSections.firstOrNull { it.first.assistantScoped }?.first
    val lastAssistantGroup = visibleSections.lastOrNull { it.first.assistantScoped }?.first
    val hasAssistantSwitcher = services.managers != null && !services.demo && assistant.roster?.installed?.isNotEmpty() == true

    JListPage(title = stringResource(R.string.settings_title), actions = {
        onClose?.let { JIconButton(PersonaIcons.close, stringResource(persona.core.designsystem.R.string.designsystem_close), it, raised = true) }
    }) {
        item("settings-search") { JSearchField(query, onQuery, stringResource(R.string.settings_search_placeholder), Modifier.fillMaxWidth().testTag("settings-search")) }
        if (services.demo && !searching) {
            item("settings-demo-notice") { JNotice(stringResource(R.string.settings_demo_notice), title = stringResource(R.string.settings_demo_mode)) }
            onExitDemo?.let { exit -> item("settings-demo-exit") { JButton(stringResource(R.string.settings_demo_connect), exit, Modifier.fillMaxWidth().padding(top = Tokens.Space.m)) } }
        }
        fun groupRows(rows: List<HomeEntry>) = rows.forEachIndexed { index, row ->
            item(row.itemKey) {
                if (row.key == SettingsPageRoute(SettingsPage.Channels)) ChannelsSettingsRow(channelList, GroupPosition.of(index, rows.size),
                    settingsHomeEntrySelected(row.key, selected, searching), onClick = { onOpen(SettingsPage.Channels) })
                else if (row.key == SettingsPageRoute(SettingsPage.Integrations) && ChannelText.hasProblem(channelList)) {
                    val problemSummary = ChannelText.listSummary(resources, channelList)
                    JGroupItem(GroupPosition.of(index, rows.size)) {
                        JRow(
                            title = stringResource(row.title),
                            leadingIcon = row.icon,
                            subtitle = row.subtitle?.let { stringResource(it) },
                            trailing = problemSummary?.let { text -> { JStateLabel(text, Status.NeedsYou, problem = true) } },
                            chevron = true,
                            selected = settingsHomeEntrySelected(row.key, selected, searching),
                            titleLines = 2,
                            onClick = { onOpen(SettingsPage.Integrations) },
                        )
                    }
                } else JGroupItem(GroupPosition.of(index, rows.size)) {
                    JRow(
                        title = stringResource(row.title),
                        leadingIcon = row.icon,
                        subtitle = row.subtitleText ?: row.subtitle?.let { stringResource(it) },
                        value = row.value,
                        selected = settingsHomeEntrySelected(row.key, selected, searching),
                        titleLines = 2,
                        onClick = {
                            when {
                                row.onClick != null -> row.onClick.invoke()
                                row.key is SettingsPageRoute -> onOpen(row.key.page)
                                row.key != null -> onNavigate?.invoke(row.key)
                            }
                        },
                    )
                }
            }
        }
        visibleSections.forEach { (group, rows) ->
            if (group == firstAssistantGroup && hasAssistantSwitcher) {
                item("assistant-head") {
                    val switchLabel = stringResource(R.string.settings_group_assistant_switch)
                    AssistantSwitcher(
                        services.managers.takeUnless { services.demo },
                        LocalAssistantWaiting.current,
                        hubOnline = connection in setOf(ConnectionState.Online, ConnectionState.Updating),
                        onManage = { onOpen(SettingsPage.Managers) },
                        fallback = {},
                        head = { current, isDefault, _, toggle ->
                            JAssistantSettingsHeader(
                                stringResource(R.string.settings_group_assistant, current.shownName),
                                current,
                                isDefault,
                                switchLabel,
                                onSwitch = toggle,
                                modifier = Modifier.testTag("settings-assistant-head"),
                            )
                        },
                    )
                }
            }
            item("group-head-${group.id}") {
                JSectionHeader(
                    stringResource(group.titleRes),
                    modifier = Modifier.testTag("settings-group-${group.id}"),
                )
            }
            groupRows(rows)
            if (group == lastAssistantGroup && !searching) {
                val named = assistant.manager?.takeIf { services.managers != null && !services.demo && assistant.roster?.installed?.isNotEmpty() == true }
                if (named != null) item("assistant-footer") {
                    SettingsCaption(
                        stringResource(R.string.settings_group_assistant_footer, named.shownName),
                        Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                    )
                }
            }
            if (group == SettingsHomeGroup.System && !searching) {
                item("system-footer") {
                    SettingsCaption(
                        stringResource(R.string.settings_group_system_footer),
                        Modifier.padding(horizontal = rowPadding, vertical = Tokens.Space.s),
                    )
                }
            }
        }
        if (visibleSections.isEmpty()) item("settings-search-empty") {
            JEmptyState(stringResource(R.string.settings_search_empty), stringResource(R.string.settings_search_empty_detail), icon = PersonaIcons.search)
        }
        if (!searching) item("settings-footer") { footer() }
    }
}
