package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.api.*
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.LocalModuleSettingsPages
import persona.core.moduleapi.ModuleSettingsPage
import persona.core.navigation.*
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h3600dp-xhdpi")
class SettingsHomeGroupsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private data object FakeModuleSettingsRoute : NavKey

    private class FakeSidebarStore : SidebarNavigationStore {
        override val state: StateFlow<SidebarNavigationState> = MutableStateFlow(SidebarNavigationState())
        override suspend fun refresh() = Unit
        override suspend fun update(prefs: SidebarPrefs): Boolean = true
        override suspend fun setOmitted(page: String, omitted: Boolean) = error("Unexpected sidebar edit")
        override suspend fun reset(): Boolean = true
        override fun clearError() = Unit
    }

    private class FakeSent : HubSent {
        override suspend fun page(before: Long?, limit: Int?, connector: String?): SentPage = SentPage(emptyList(), null)
        override suspend fun recall(id: Long): SentItem? = null
    }

    private fun services(demo: Boolean = false, sent: HubSent? = FakeSent()) = SettingsServices(
        pairing = object : PairingService {
            override val isPaired = MutableStateFlow(true)
            override suspend fun pair(request: PairingRequest) = Unit
            override suspend fun unpair() = Unit
        },
        connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.Online)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = false
        },
        sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(emptyList<Machine>())
            override val sessions = MutableStateFlow(emptyList<Session>())
            override suspend fun refresh() = Unit
        },
        updates = object : AppUpdates { override suspend fun check(): AppUpdate? = null },
        demo = demo,
        hubs = HubGroups.None,
        managers = FakeManagers(),
        sidebarNavigation = FakeSidebarStore(),
        sent = sent,
    )

    private fun top(text: String) = rule.onAllNodesWithText(text)[0].fetchSemanticsNode().boundsInRoot.top

    @Test fun everySettingsPageMapsToExactlyOneCanonicalGroupWithoutOverlap() {
        val grouped = SettingsPage.entries.groupBy(::settingsHomeGroupOf)
        assertEquals(SettingsHomeGroup.entries.toSet(), grouped.keys)
        SettingsHomeGroup.entries.forEach { group ->
            assertTrue("$group must own at least one SettingsPage", grouped.getValue(group).isNotEmpty())
        }
        assertEquals(SettingsPage.entries.size, grouped.values.sumOf { it.size })
        // Assistant-scoped groups match Web / iOS / Harmony Settings v2.
        assertFalse(SettingsHomeGroup.Preferences.assistantScoped)
        assertTrue(SettingsHomeGroup.Intelligence.assistantScoped)
        assertTrue(SettingsHomeGroup.Capabilities.assistantScoped)
        assertFalse(SettingsHomeGroup.System.assistantScoped)
        // Consolidated child sets must be pairwise disjoint so two-pane mode never highlights two parent rows.
        val childSets = listOf(
            "general" to generalChildPages,
            "notifications" to notificationsChildPages,
            "models" to modelsChildPages,
            "agent" to agentChildPages,
            "advanced" to advancedChildPages,
            "diagnostics" to diagnosticsChildPages,
            "integrations" to integrationsChildPages,
        )
        for (i in childSets.indices) {
            for (j in i + 1 until childSets.size) {
                val overlap = childSets[i].second.intersect(childSets[j].second)
                assertTrue("Overlap between ${childSets[i].first} and ${childSets[j].first}: $overlap", overlap.isEmpty())
            }
        }
    }

    @Test fun homeGroupsFollowFourCanonicalGroupsWithRepositoriesSkillsAndModules() {
        val store = AppStyleStore(rule.activity)
        val navigated = mutableListOf<NavKey>()
        val opened = mutableListOf<SettingsPage>()
        val sampleModule = ModuleSettingsPage(
            id = "sample-module",
            title = R.string.settings_ext_market,
            icon = PersonaIcons.options,
            route = FakeModuleSettingsRoute,
        )
        rule.setContent {
            CompositionLocalProvider(
                LocalAppStyleStore provides store,
                LocalModuleSettingsPages provides listOf(sampleModule),
            ) {
                PersonaTheme(reduceMotion = true) {
                    SettingsHomePage(
                        services = services(), query = "", onQuery = {},
                        extensionsAvailable = false, inboxSources = false, extensionSummary = null,
                        channelsAvailable = false, channelList = null, knowledgeSelectionAvailable = true,
                        connection = ConnectionState.Online, translationValue = null, hubUpdateStatus = null,
                        updateValue = null, selected = null,
                        onOpen = { opened += it }, onNavigate = { navigated += it },
                        onClose = null, onDemo = null, onExitDemo = null, footer = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        // 1. Preferences
        val preferencesOrder = listOf(
            "Preferences",
            "General",
            "Appearance",
            "Avatar",
            "Notifications and background",
            "Default digital assistant",
        )
        preferencesOrder.zipWithNext().forEach { (a, b) -> assertTrue("$a before $b", top(a) < top(b)) }
        // 2. Intelligence
        val intelligenceOrder = listOf(
            "Intelligence",
            "Assistant profile",
            "Knowledge selection",
            "Automation",
            "Standing Authorizations",
        )
        assertTrue(top("Default digital assistant") < top("Intelligence"))
        intelligenceOrder.zipWithNext().forEach { (a, b) -> assertTrue("$a before $b", top(a) < top(b)) }
        // 3. Capabilities
        val capabilitiesOrder = listOf(
            "Capabilities",
            "Models",
            "Agents",
            "Repositories",
            "Skills & Tools",
            "Saved Prompts",
            "Integrations & Extensions",
        )
        assertTrue(top("Standing Authorizations") < top("Capabilities"))
        capabilitiesOrder.zipWithNext().forEach { (a, b) -> assertTrue("$a before $b", top(a) < top(b)) }
        // 4. System (enabled module pages first, then Advanced, Connection, Hubs, Storage, Labs)
        val systemOrder = listOf(
            "System",
            "Extension market",
            "Advanced",
            "Connection",
            "Hubs",
            "Storage",
            "Labs",
        )
        assertTrue(top("Integrations & Extensions") < top("System"))
        systemOrder.zipWithNext().forEach { (a, b) -> assertTrue("$a before $b", top(a) < top(b)) }

        // Consolidated items and temporary native chats toggle stay off Settings home.
        listOf("Language", "Organize sidebar", "Translation", "About and updates", "Assistants", "Devices", "Open native chats by default")
            .forEach { label -> assertEquals("Expected $label off Settings home", 0, rule.onAllNodesWithText(label).fetchSemanticsNodes().size) }

        rule.onNodeWithText("Repositories").performClick()
        rule.onNodeWithText("Skills & Tools").performClick()
        rule.onNodeWithText("Saved Prompts").performClick()
        rule.onNodeWithText("Extension market").performClick()
        assertEquals(
            listOf<NavKey>(AssistantRepositoriesRoute, AssistantSkillsRoute, SavedPromptsRoute, FakeModuleSettingsRoute),
            navigated,
        )
        rule.onNodeWithText("Automation").performClick()
        rule.onNodeWithText("General").performClick()
        rule.onNodeWithText("Advanced").performClick()
        rule.onNodeWithText("Labs").performClick()
        assertEquals(listOf(SettingsPage.Triage, SettingsPage.General, SettingsPage.Advanced, SettingsPage.Labs), opened)
    }

    @Test fun demoAndOfflineStatesPreserveFourGroupsAndHideHubOnlyCapabilityEntries() {
        var page by mutableStateOf("settings")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SettingsScreen(services(demo = true), initialPage = page, onNavigate = {})
            }
        }
        rule.waitForIdle()
        listOf("Preferences", "Intelligence", "Capabilities", "System").forEach { group ->
            rule.onNodeWithText(group).assertExists()
        }
        assertEquals(0, rule.onAllNodesWithText("Repositories").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Skills").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithText("Saved Prompts").fetchSemanticsNodes().size)
        assertEquals(1, rule.onAllNodesWithText("Advanced").fetchSemanticsNodes().size)
        page = "advanced"
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Assistants").fetchSemanticsNodes().size)
        rule.onNodeWithText("Devices").assertExists()
    }

    @Test fun offlineConnectionStateRendersAllFourGroupsCleanly() {
        val store = AppStyleStore(rule.activity)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    SettingsHomePage(
                        services = services(), query = "", onQuery = {},
                        extensionsAvailable = false, inboxSources = false, extensionSummary = null,
                        channelsAvailable = false, channelList = null, knowledgeSelectionAvailable = false,
                        connection = ConnectionState.WaitingForNetwork, translationValue = null, hubUpdateStatus = null,
                        updateValue = null, selected = null,
                        onOpen = {}, onNavigate = {}, onClose = null, onDemo = null, onExitDemo = null, footer = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        listOf("Preferences", "Intelligence", "Capabilities", "System", "Connection").forEach {
            rule.onNodeWithText(it).assertExists()
        }
    }

    @Test fun generalAndAdvancedPagesNavigateAndSurviveBack() {
        val store = AppStyleStore(rule.activity)
        store.setNativeInboxChats(true)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    SettingsScreen(services())
                }
            }
        }
        rule.waitForIdle()
        // General -> Language -> Back -> General -> Back -> Settings home.
        rule.onNodeWithText("General").performClick()
        rule.onNodeWithText("Language").assertExists()
        rule.onNodeWithText("Organize sidebar").assertExists()
        rule.onNodeWithText("Translation").assertExists()
        rule.onNodeWithText("About and updates").assertExists()
        rule.onNodeWithText("Language").performClick()
        rule.runOnIdle { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.onNodeWithText("Organize sidebar").assertExists()
        rule.runOnIdle { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.onNodeWithText("Appearance").assertExists()

        // Advanced -> Assistants / Devices only (native inbox chats moved to Labs).
        rule.onNodeWithText("Advanced").performClick()
        rule.onNodeWithText("Assistants").assertExists()
        rule.onNodeWithText("Devices").assertExists()
        assertEquals(0, rule.onAllNodesWithText("Open native chats by default").fetchSemanticsNodes().size)
        rule.onNodeWithText("Devices").performClick()
        rule.runOnIdle { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.onNodeWithText("Assistants").assertExists()
        rule.runOnIdle { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.onNodeWithText("Appearance").assertExists()

        // Labs -> hosts consolidated native inbox chats toggle and returns cleanly on back.
        rule.onNodeWithText("Labs").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Open native chats by default").performClick()
        rule.waitForIdle()
        assertFalse(store.nativeInboxChats.value)
        rule.runOnIdle { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.onNodeWithText("Appearance").assertExists()
    }

    @Test fun twoPaneSelectionHighlightsParentGroupOnlyWhenNotSearching() {
        val general = SettingsPageRoute(SettingsPage.General)
        val appearance = SettingsPageRoute(SettingsPage.Appearance)
        val layout = SettingsPageRoute(SettingsPage.InterfaceLayout)
        val notifications = SettingsPageRoute(SettingsPage.NotificationBackground)
        val models = SettingsPageRoute(SettingsPage.ModelConfig)
        val agent = SettingsPageRoute(SettingsPage.AgentSettings)
        val advanced = SettingsPageRoute(SettingsPage.Advanced)
        val diagnostics = SettingsPageRoute(SettingsPage.Diagnostics)

        assertTrue(settingsHomeEntrySelected(appearance, layout, searching = false))
        assertFalse(settingsHomeEntrySelected(appearance, layout, searching = true))
        for (child in listOf(SettingsPage.Language, SettingsPage.SidebarPages, SettingsPage.Translation, SettingsPage.About)) {
            assertTrue(settingsHomeEntrySelected(general, SettingsPageRoute(child), searching = false))
            assertFalse(settingsHomeEntrySelected(general, SettingsPageRoute(child), searching = true))
            assertTrue(settingsHomeEntrySelected(SettingsPageRoute(child), SettingsPageRoute(child), searching = true))
        }
        for (child in listOf(SettingsPage.Notifications, SettingsPage.Readiness, SettingsPage.Capsule, SettingsPage.Desktops)) {
            assertTrue(settingsHomeEntrySelected(notifications, SettingsPageRoute(child), searching = false))
            assertFalse(settingsHomeEntrySelected(notifications, SettingsPageRoute(child), searching = true))
        }
        for (child in listOf<NavKey>(SettingsPageRoute(SettingsPage.Providers), ModelPurposeRoute("chat"), ModelProviderRoute("team"))) {
            assertTrue(settingsHomeEntrySelected(models, child, searching = false))
            assertFalse(settingsHomeEntrySelected(models, child, searching = true))
        }
        for (child in listOf(SettingsPage.ClaudeCode, SettingsPage.Codex, SettingsPage.Agy)) {
            assertTrue(settingsHomeEntrySelected(agent, SettingsPageRoute(child), searching = false))
            assertFalse(settingsHomeEntrySelected(agent, SettingsPageRoute(child), searching = true))
        }
        // Automation (Triage) has its own top-level row in Intelligence, so it does not double-highlight Agent.
        assertFalse(settingsHomeEntrySelected(agent, SettingsPageRoute(SettingsPage.Triage), searching = false))
        assertTrue(settingsHomeEntrySelected(SettingsPageRoute(SettingsPage.Triage), SettingsPageRoute(SettingsPage.Triage), searching = false))

        for (child in listOf(SettingsPage.Managers, SettingsPage.Devices)) {
            assertTrue(settingsHomeEntrySelected(advanced, SettingsPageRoute(child), searching = false))
            assertFalse(settingsHomeEntrySelected(advanced, SettingsPageRoute(child), searching = true))
            assertTrue(settingsHomeEntrySelected(SettingsPageRoute(child), SettingsPageRoute(child), searching = true))
        }
        assertTrue(settingsHomeEntrySelected(diagnostics, SettingsPageRoute(SettingsPage.Pairing), searching = false))
        assertFalse(settingsHomeEntrySelected(diagnostics, SettingsPageRoute(SettingsPage.Pairing), searching = true))

        assertTrue(settingsHomeEntrySelected(AssistantRepositoriesRoute, AssistantRepositoriesRoute, searching = false))
        assertTrue(settingsHomeEntrySelected(AssistantSkillsRoute, AssistantSkillsRoute, searching = false))
        assertTrue(settingsHomeEntrySelected(SavedPromptsRoute, SavedPromptsRoute, searching = false))
        assertTrue(settingsHomeEntrySelected(SettingsPageRoute(SettingsPage.Labs), SettingsPageRoute(SettingsPage.Labs), searching = false))
        assertFalse(settingsHomeEntrySelected(SettingsPageRoute(SettingsPage.Advanced), SettingsPageRoute(SettingsPage.Labs), searching = false))
        assertFalse(settingsHomeEntrySelected(AssistantSettingsRoute, SavedPromptsRoute, searching = false))
    }

    @Test fun searchFindsCrossCategoryAndConsolidatedEntriesAcrossAllThreeLocales() {
        val store = AppStyleStore(rule.activity)
        var query by mutableStateOf("")
        val opened = mutableListOf<SettingsPage>()
        val navigated = mutableListOf<NavKey>()
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(reduceMotion = true) {
                    SettingsHomePage(
                        services = services(), query = query, onQuery = { query = it },
                        extensionsAvailable = false, inboxSources = false, extensionSummary = null,
                        channelsAvailable = false, channelList = null, knowledgeSelectionAvailable = false,
                        connection = ConnectionState.Online, translationValue = null, hubUpdateStatus = null,
                        updateValue = null, selected = null,
                        onOpen = { opened += it }, onNavigate = { navigated += it },
                        onClose = null, onDemo = null, onExitDemo = null, footer = {},
                    )
                }
            }
        }
        for ((term, expectedLabel) in listOf(
            "git" to "Repositories",
            "skills" to "Skills & Tools",
            "slash" to "Saved Prompts",
            "triage" to "Automation",
            "sent as you" to "Records sent as you",
            "language" to "Language",
            "interface layout" to "Interface layout",
            "sidebar" to "Organize sidebar",
            "hidden" to "Organize sidebar",
            "translation" to "Translation",
            "update" to "About and updates",
            "assistants" to "Assistants",
            "devices" to "Devices",
            "pairing" to "Pairing",
            "native chats" to "Labs",
            "labs" to "Labs",
            "capabilities" to "Models",
            "intelligence" to "Automation",
        )) {
            rule.runOnIdle { query = term }
            rule.waitForIdle()
            rule.onNodeWithText(expectedLabel).assertExists()
        }
        rule.runOnIdle { query = "native chats" }
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Open native chats by default").fetchSemanticsNodes().size)
        rule.onNodeWithText("Labs").performClick()
        assertEquals(listOf(SettingsPage.Labs), opened)

        opened.clear()
        rule.runOnIdle { query = "devices" }
        rule.waitForIdle()
        rule.onNodeWithText("Devices").performClick()
        assertEquals(listOf(SettingsPage.Devices), opened)

        opened.clear()
        rule.runOnIdle { query = "sent as you" }
        rule.waitForIdle()
        rule.onNodeWithText("Records sent as you").performClick()
        assertEquals(listOf(SettingsPage.Sent), opened)

        rule.runOnIdle { query = "git" }
        rule.waitForIdle()
        rule.onNodeWithText("Repositories").performClick()
        rule.runOnIdle { query = "skills" }
        rule.waitForIdle()
        rule.onNodeWithText("Skills & Tools").performClick()
        rule.runOnIdle { query = "slash" }
        rule.waitForIdle()
        rule.onNodeWithText("Saved Prompts").performClick()
        assertEquals(listOf<NavKey>(AssistantRepositoriesRoute, AssistantSkillsRoute, SavedPromptsRoute), navigated)

        // Verify all 4 group headings and new category strings & aliases exist cleanly in en, zh-CN, and ja.
        val context: Context = rule.activity
        for (lang in listOf("en", "zh-CN", "ja")) {
            val cfg = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(lang)) }
            val res = context.createConfigurationContext(cfg).resources
            for (group in SettingsHomeGroup.entries) {
                assertTrue("$lang group ${group.id} non-blank", res.getString(group.titleRes).isNotBlank())
            }
            assertTrue("$lang system footer non-blank", res.getString(R.string.settings_group_system_footer).isNotBlank())
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_automation), res.getString(R.string.settings_home_automation),
                res.getString(R.string.settings_home_automation_detail), res.getString(R.string.settings_search_automation_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_repositories), res.getString(R.string.settings_home_repositories),
                res.getString(R.string.settings_home_repositories_detail), res.getString(R.string.settings_search_repositories_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_skills), res.getString(R.string.settings_home_skills),
                res.getString(R.string.settings_home_skills_detail), res.getString(R.string.settings_search_skills_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_prompts), res.getString(R.string.settings_home_prompts),
                res.getString(R.string.settings_home_prompts_detail), res.getString(R.string.settings_search_prompts_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_general), res.getString(R.string.settings_home_general),
                res.getString(R.string.settings_home_general_detail), res.getString(R.string.settings_search_general_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_advanced), res.getString(R.string.settings_home_advanced),
                res.getString(R.string.settings_home_advanced_detail), res.getString(R.string.settings_search_advanced_aliases)))
            assertTrue(settingsSearchMatches(res.getString(R.string.settings_home_labs), res.getString(R.string.settings_home_labs),
                res.getString(R.string.settings_home_labs_detail), res.getString(R.string.settings_search_labs_aliases)))
        }
    }
}
