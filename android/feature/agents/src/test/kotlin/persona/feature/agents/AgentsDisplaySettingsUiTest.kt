package persona.feature.agents

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.PersonaTheme
import persona.core.domain.sort.AgentGrouping
import persona.core.domain.sort.AgentListDisplay
import persona.core.domain.sort.AgentSort
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
class AgentsDisplaySettingsUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class MemoryStore : DataStore<Preferences> {
        override val data = MutableStateFlow<Preferences>(emptyPreferences())
        override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
            transform(data.value).also { data.value = it }
    }

    private class FakeApi(var setting: AgentsDisplaySettings) : AgentDisplayApi {
        val writes = mutableListOf<Pair<String, String>>()
        var failWith: Exception? = null
        override suspend fun read() = setting
        override suspend fun migrateHidden() = setting
        override suspend fun setGrouping(grouping: AgentsDisplayGrouping): AgentsDisplaySettings {
            writes += "grouping" to grouping.wire
            failWith?.let { throw it }
            setting = setting.copy(grouping = grouping, groupingSupported = true)
            return setting
        }
        override suspend fun setSort(sort: AgentsDisplaySort): AgentsDisplaySettings {
            writes += "sort" to sort.wire
            failWith?.let { throw it }
            setting = setting.copy(sort = sort, sortSupported = true, sortByActivity = sort == AgentsDisplaySort.Updated)
            return setting
        }
        override suspend fun setRowStyle(rowStyle: AgentsDisplayRowStyle): AgentsDisplaySettings {
            writes += "row_style" to rowStyle.wire
            failWith?.let { throw it }
            setting = setting.copy(rowStyle = rowStyle, rowStyleSupported = true)
            return setting
        }
    }

    private val sessions = listOf(
        Session(
            machineId = "mac", sessionId = "s-urgent", title = "Needs approval", state = "needs_you",
            spaceId = "sp-urgent", spaceName = "Alpha", spaceIndex = 1, slotId = "t1", slotIndex = 1,
            updatedAt = "2026-12-01T12:00:00Z",
        ),
        Session(
            machineId = "mac", sessionId = "s-work", title = "Running build", state = "working",
            spaceId = "sp-work", spaceName = "Beta", spaceIndex = 0, slotId = "t2", slotIndex = 0,
            updatedAt = "2026-12-01T10:00:00Z",
        ),
    )

    private object Nowhere : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    @Test fun agentsPageOffersThreeSortsFourRowStylesSyncsToHubAndAppliesSpaceOrder() {
        val store = MemoryStore()
        val api = FakeApi(
            AgentsDisplaySettings(
                showBotmux = true,
                configured = true,
                grouping = AgentsDisplayGrouping.Space,
                sort = AgentsDisplaySort.Priority,
                rowStyle = AgentsDisplayRowStyle.Avatar,
            ),
        )
        val hello = MutableStateFlow<SocketHello?>(SocketHello(1, Hello(protocol = 1, serverVersion = "new")))
        val status = MutableStateFlow(
            SessionListStatus(
                loaded = true,
                spaceOrder = listOf(SpaceOrderRef("mac", "sp-work"), SpaceOrderRef("mac", "sp-urgent")),
            ),
        )
        val repo = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("mac", "MacBook", online = true)))
            override val sessions = MutableStateFlow(this@AgentsDisplaySettingsUiTest.sessions)
            override val listStatus = status
            override suspend fun refresh() = Unit
        }
        val prefs = AgentsPreferences(
            store,
            object : HubPreferences {
                override val preferences = MutableStateFlow(HubPreferencesSnapshot())
                override suspend fun refresh() = Unit
                override suspend fun togglePin(path: String, space: Boolean) = Unit
                override suspend fun toggleMute(path: String, space: Boolean) = Unit
                override suspend fun markSeen(session: SessionKey, version: String) = Unit
            },
            AgentsDisplayHubs { flowOf(listOf(AgentsDisplayHub("hub-1", null, selected = true, hello, api))) },
        )
        val model = AgentsViewModel(
            repo,
            object : InteractionCenter {
                override val pending = MutableStateFlow<List<Interaction>>(emptyList())
                override suspend fun refresh() = Unit
                override suspend fun resolve(id: String, resolution: Resolution) = Unit
            },
            object : HubConnection {
                override val state = MutableStateFlow(ConnectionState.Online)
                override val events = MutableSharedFlow<ServerEvent>()
                override fun reconnect() = Unit
                override fun send(message: JsonObject) = true
            },
            object : MessageSender {
                override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
                override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
            },
            prefs,
        )

        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                CompositionLocalProvider(LocalHomeChrome provides agentsHomeChrome) {
                    AgentsScreen(model, Nowhere, AgentsMetadata())
                }
            }
        }
        rule.waitUntil(5_000) { model.page.value.loaded && model.page.value.preferences.grouping == AgentGrouping.MachineSpace }
        // Hub space_order puts sp-work (Beta) ahead of sp-urgent (Alpha) despite Alpha having needs_you.
        assertEquals(listOf("mac/sp-work", "mac/sp-urgent"), model.page.value.list.groups.map { it.id })

        // Open Glass List settings sheet and verify all 3 sorts + all 4 row styles are shown.
        rule.reselectAgentsTab()
        rule.waitForIdle()
        for (label in listOf(
            "Sort: Status first",
            "Sort: Recently updated",
            "Sort: Fixed order",
            "Avatar",
            "Two lines",
            "State cards",
            "Compact list",
        )) {
            assertEquals(label, 1, rule.onAllNodesWithText(label).fetchSemanticsNodes().size)
        }

        // Selecting Fixed order syncs PUT {"sort": "structural"}.
        rule.onNodeWithText("Sort: Fixed order").performClick()
        rule.waitUntil(5_000) { model.page.value.preferences.sort == AgentSort.Structural }
        assertTrue("sort" to "structural" in api.writes)

        // Selecting State cards syncs PUT {"row_style": "cards"} and renders in both light and dark themes.
        rule.reselectAgentsTab()
        rule.waitForIdle()
        rule.onNodeWithText("State cards").performClick()
        rule.waitUntil(5_000) { model.page.value.preferences.display == AgentListDisplay.Cards }
        assertTrue("row_style" to "cards" in api.writes)
        assertTrue(rule.onAllNodesWithText("Needs approval").fetchSemanticsNodes().isNotEmpty())

        // Verify dark theme renders cleanly without errors across Two lines and Compact list as well.
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        rule.reselectAgentsTab()
        rule.waitForIdle()
        rule.onNodeWithText("Two lines").performClick()
        rule.waitUntil(5_000) { model.page.value.preferences.display == AgentListDisplay.TwoLines }
        assertTrue("row_style" to "compact" in api.writes)

        rule.reselectAgentsTab()
        rule.waitForIdle()
        rule.onNodeWithText("Compact list").performClick()
        rule.waitUntil(5_000) { model.page.value.preferences.display == AgentListDisplay.CompactList }
        assertTrue("row_style" to "list" in api.writes)

        // Brief and Board styles also offer Fixed order sort and render cleanly in light/dark themes.
        for (otherStyle in listOf(AppStyle.Brief, AppStyle.Board)) {
            rule.runOnIdle { style = otherStyle; dark = false }
            rule.waitForIdle()
            assertTrue(rule.onAllNodesWithText("Needs approval").fetchSemanticsNodes().isNotEmpty())
            rule.reselectAgentsTab()
            rule.waitForIdle()
            assertEquals(1, rule.onAllNodesWithText("Sort: Fixed order").fetchSemanticsNodes().size)
            rule.onNodeWithText("Sort: Status first").performClick()
            rule.waitUntil(5_000) { model.page.value.preferences.sort == AgentSort.State }
        }
        rule.runOnIdle { style = AppStyle.Glass }
        rule.waitForIdle()

        // Read-only 403 refusal on a tap reverts cleanly without crashing.
        api.failWith = HubFailure(HubError.Server, status = 403)
        rule.runOnIdle { model.grouping(AgentGrouping.State) }
        rule.waitForIdle()
        rule.waitUntil(5_000) { model.page.value.settings.pendingGrouping == null }
        assertEquals(AgentGrouping.MachineSpace, model.page.value.preferences.grouping)
    }
}
