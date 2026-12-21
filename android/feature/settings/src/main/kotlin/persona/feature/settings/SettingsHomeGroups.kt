package persona.feature.settings

import androidx.annotation.StringRes
import androidx.navigation3.runtime.NavKey
import persona.core.designsystem.icons.PhIcon
import persona.core.navigation.*

/**
 * The four canonical Settings home groups shared with Web, iOS, and HarmonyOS (Settings v2 GA):
 * - [Preferences]: device-local preferences (General, Appearance, Avatar, Notifications, Default digital assistant).
 * - [Intelligence]: assistant-scoped identity, knowledge, automation, and permissions/safety.
 * - [Capabilities]: assistant-scoped models, coding agents, repositories, skills, saved prompts, and integrations.
 * - [System]: enabled module settings, paired devices & assistants, Hub connection/updates, storage, and Labs.
 */
internal enum class SettingsHomeGroup(
    val id: String,
    @StringRes val titleRes: Int,
    val assistantScoped: Boolean,
) {
    Preferences("preferences", R.string.settings_group_preferences, assistantScoped = false),
    Intelligence("intelligence", R.string.settings_group_intelligence, assistantScoped = true),
    Capabilities("capabilities", R.string.settings_group_capabilities, assistantScoped = true),
    System("system", R.string.settings_group_system, assistantScoped = false),
}

internal data class HomeEntry(
    val key: NavKey?,
    @StringRes val title: Int,
    val icon: PhIcon,
    @StringRes val subtitle: Int? = null,
    @StringRes val aliases: Int? = null,
    val value: String? = null,
    val itemKey: String = key.toString(),
    val onClick: (() -> Unit)? = null,
    val subtitleText: String? = null,
)

internal data class SettingsHomeSection(
    val group: SettingsHomeGroup,
    val homeRows: List<HomeEntry>,
    val searchOnlyRows: List<HomeEntry> = emptyList(),
)

/**
 * Exhaustive group ownership for every [SettingsPage]. Guarantees every destination has one canonical home group
 * without omissions or duplicates.
 */
internal fun settingsHomeGroupOf(page: SettingsPage): SettingsHomeGroup = when (page) {
    SettingsPage.General,
    SettingsPage.Language,
    SettingsPage.SidebarPages,
    SettingsPage.Translation,
    SettingsPage.About,
    SettingsPage.Appearance,
    SettingsPage.InterfaceLayout,
    SettingsPage.Persona,
    SettingsPage.NotificationBackground,
    SettingsPage.Notifications,
    SettingsPage.Readiness,
    SettingsPage.Capsule,
    SettingsPage.Desktops,
    SettingsPage.DigitalAssistant,
    -> SettingsHomeGroup.Preferences

    SettingsPage.KnowledgeSelection,
    SettingsPage.Triage,
    SettingsPage.StandingAuthorizations,
    SettingsPage.Sent,
    -> SettingsHomeGroup.Intelligence

    SettingsPage.ModelConfig,
    SettingsPage.Providers,
    SettingsPage.AgentSettings,
    SettingsPage.ClaudeCode,
    SettingsPage.Codex,
    SettingsPage.Agy,
    SettingsPage.Integrations,
    SettingsPage.Connectors,
    SettingsPage.Channels,
    SettingsPage.Extensions,
    SettingsPage.Mail,
    SettingsPage.Feishu,
    SettingsPage.FeishuBot,
    -> SettingsHomeGroup.Capabilities

    SettingsPage.Advanced,
    SettingsPage.Managers,
    SettingsPage.Devices,
    SettingsPage.Pairing,
    SettingsPage.PhoneData,
    SettingsPage.Diagnostics,
    SettingsPage.Hubs,
    SettingsPage.HubUpdate,
    SettingsPage.SharingLinks,
    SettingsPage.Storage,
    SettingsPage.Labs,
    -> SettingsHomeGroup.System
}

internal val generalChildPages = setOf(
    SettingsPage.Language,
    SettingsPage.SidebarPages,
    SettingsPage.Translation,
    SettingsPage.About,
)

internal val notificationsChildPages = setOf(
    SettingsPage.Notifications,
    SettingsPage.Readiness,
    SettingsPage.Capsule,
    SettingsPage.Desktops,
)

internal val modelsChildPages = setOf(
    SettingsPage.Providers,
)

internal val agentChildPages = setOf(
    SettingsPage.ClaudeCode,
    SettingsPage.Codex,
    SettingsPage.Agy,
)

internal val advancedChildPages = setOf(
    SettingsPage.Managers,
    SettingsPage.Devices,
)

internal val diagnosticsChildPages = setOf(
    SettingsPage.Pairing,
)

internal val integrationsChildPages = setOf(
    SettingsPage.Connectors,
    SettingsPage.Channels,
    SettingsPage.Extensions,
    SettingsPage.Mail,
    SettingsPage.Feishu,
    SettingsPage.FeishuBot,
    SettingsPage.PhoneData,
    SettingsPage.Sent,
)

/**
 * In two-pane mode without an active search query, child pages consolidated under a parent home row keep that parent
 * row highlighted on Settings home (aligned with Web SettingsNav).
 */
internal fun settingsHomeEntrySelected(rowKey: NavKey?, selected: NavKey?, searching: Boolean): Boolean {
    if (rowKey == null || selected == null) return false
    if (rowKey == selected) return true
    if (searching) return false
    if (rowKey == SettingsPageRoute(SettingsPage.Integrations)) {
        return when (selected) {
            is SettingsPageRoute -> selected.page in integrationsChildPages
            is ChannelRoute, is ConnectorRoute, is CapabilityDetailRoute, is ExtensionRoute, is ExtensionUiRoute,
            ExtensionMarketRoute, ExtensionMarketsRoute, is ExtensionCatalogRoute -> true
            else -> false
        }
    }
    if (rowKey == SettingsPageRoute(SettingsPage.ModelConfig)) {
        return when (selected) {
            is SettingsPageRoute -> selected.page in modelsChildPages
            is ModelPurposeRoute, is ModelProviderRoute -> true
            else -> false
        }
    }
    if (selected !is SettingsPageRoute) return false
    return (rowKey == SettingsPageRoute(SettingsPage.General) && selected.page in generalChildPages) ||
        (rowKey == SettingsPageRoute(SettingsPage.Appearance) && selected.page == SettingsPage.InterfaceLayout) ||
        (rowKey == SettingsPageRoute(SettingsPage.NotificationBackground) && selected.page in notificationsChildPages) ||
        (rowKey == SettingsPageRoute(SettingsPage.AgentSettings) && selected.page in agentChildPages) ||
        (rowKey == SettingsPageRoute(SettingsPage.Advanced) && selected.page in advancedChildPages) ||
        (rowKey == SettingsPageRoute(SettingsPage.Diagnostics) && selected.page in diagnosticsChildPages)
}
