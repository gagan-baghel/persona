package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.Density
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import androidx.compose.ui.test.hasContentDescription
import persona.core.contracts.Machine
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.UIPlacementEdit
import persona.core.contracts.UIPlacementEditor
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.AppUpdate
import persona.core.contracts.api.AppUpdates
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.PairingRequest
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.SidebarNavigationState
import persona.core.contracts.api.SidebarNavigationStore
import persona.core.contracts.api.SidebarPageGroup
import persona.core.contracts.api.SidebarPrefs
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.SettingsPage
import java.io.File

// Robolectric's own screen size: under custom w/h qualifiers a Compose dialog with a text field never idles.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-xhdpi")
class SidebarPagesSettingsPageTest {
    @get:Rule val rule = createComposeRule()

    private class FakeStore(
        initial: SidebarNavigationState = SidebarNavigationState(syncStatus = NavigationSyncStatus.Synced),
    ) : SidebarNavigationStore {
        private val mutable = MutableStateFlow(initial)
        override val state: StateFlow<SidebarNavigationState> = mutable.asStateFlow()
        val updates = mutableListOf<SidebarPrefs>()
        val visibilityEdits = mutableListOf<Pair<String, Boolean>>()
        override suspend fun setOmitted(page: String, omitted: Boolean): Boolean {
            visibilityEdits += page to omitted
            val keys = mutable.value.sidebarOmitted
            mutable.value = mutable.value.copy(sidebarOmitted = if (omitted) keys + page else keys - page)
            return true
        }
        var refreshes = 0
        override suspend fun refresh() { refreshes++ }
        override suspend fun update(prefs: SidebarPrefs): Boolean {
            updates += prefs
            mutable.value = mutable.value.copy(prefs = prefs)
            return true
        }
        override fun clearError() {
            mutable.value = mutable.value.copy(errorMessage = null)
        }
    }

    private fun samplePages() = listOf(
        SidebarOrganizerPage("inbox", "Inbox", PersonaIcons.inbox),
        SidebarOrganizerPage("todos", "To-dos", PersonaIcons.todo),
        SidebarOrganizerPage("routines", "Scheduled tasks", PersonaIcons.schedule),
        SidebarOrganizerPage("p:ext/ungrouped", "Quick Notes", PersonaIcons.skills),
        SidebarOrganizerPage("p:fin/budget", "Budget", PersonaIcons.skills, group = SidebarPageGroup("finance", "Finance")),
        SidebarOrganizerPage("settings", "Settings", PersonaIcons.settings),
    )

    @Test fun hiddenEntriesCanBeRestoredWithoutChangingMoreOrTheGroupOrder() {
        val prefs = SidebarPrefs(order = listOf("todos", "inbox"), hidden = listOf("inbox"))
        val store = FakeStore(SidebarNavigationState(prefs, listOf("inbox", "settings", "p:fin/budget", "unavailable"),
            NavigationSyncStatus.Synced, sidebarVisibilityAvailable = true))
        rule.setContent {
            PersonaTheme(reduceMotion = true) { SidebarPagesSettingsPage(store, samplePages(), {}) }
        }
        rule.onNodeWithText("Hidden sidebar entries").assertExists()
        rule.onNodeWithContentDescription("Restore Budget to its previous location").assertIsEnabled()
        rule.onNodeWithContentDescription("Restore Settings to its previous location").assertDoesNotExist()
        rule.onNodeWithText("unavailable").assertDoesNotExist()
        rule.onNodeWithContentDescription("Restore Inbox to its previous location").performClick()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-inbox"))
        rule.onNodeWithTag("sidebar-organizer-toggle-inbox").assertIsOff().assert(SemanticsMatcher.expectValue(
            SemanticsProperties.StateDescription, "Under More"))
        rule.onNodeWithContentDescription("Hide Inbox from the sidebar and More").performScrollTo().assertIsDisplayed().performClick()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-settings"))
        rule.onNodeWithContentDescription("Hide Settings from the sidebar and More").assertDoesNotExist()
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").assertIsEnabled()
        assertEquals(listOf("inbox" to false, "inbox" to true), store.visibilityEdits)
        assertEquals(prefs, store.state.value.prefs)
        assertTrue(store.updates.isEmpty())
    }

    @Test fun restoringPublishedPagesRecordsAChoiceWithoutReordering() {
        val prefs = SidebarPrefs(order = listOf("todos", "published", "inbox"))
        val store = FakeStore(SidebarNavigationState(prefs, syncStatus = NavigationSyncStatus.Synced,
            sidebarVisibilityAvailable = true))
        val pages = samplePages() + SidebarOrganizerPage("published", "Published pages", PersonaIcons.servedPage)
        rule.setContent {
            PersonaTheme(reduceMotion = true) { SidebarPagesSettingsPage(store, pages, {}) }
        }
        val restore = "Restore Published pages to its previous location"
        rule.onNodeWithContentDescription(restore).performClick()
        rule.waitForIdle()
        assertEquals(listOf("published"), store.state.value.prefs.shown)
        assertEquals(prefs.order, store.state.value.prefs.order)
        assertTrue(store.visibilityEdits.isEmpty())
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-published"))
        rule.onNodeWithContentDescription("Hide Published pages from the sidebar and More").performScrollTo().performClick()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasContentDescription(restore))
        rule.onNodeWithContentDescription(restore).performClick()
        rule.waitForIdle()
        assertEquals(listOf("published" to true, "published" to false), store.visibilityEdits)
        assertEquals(1, store.updates.size)
    }

    @Test fun oldHubShowsCachedOmissionsWithoutOfferingVisibilityWrites() {
        val store = FakeStore(SidebarNavigationState(sidebarOmitted = listOf("inbox"), syncStatus = NavigationSyncStatus.Synced))
        rule.setContent {
            PersonaTheme(reduceMotion = true) { SidebarPagesSettingsPage(store, samplePages(), {}) }
        }
        rule.onNodeWithText("Hidden sidebar entries").assertExists()
        rule.onNodeWithText("Inbox").assertExists()
        rule.onNodeWithText("Restore").assertDoesNotExist()
        rule.onNodeWithTag("sidebar-organizer-toggle-todos").assertIsEnabled()
        rule.onNodeWithText("Hide").assertDoesNotExist()
        assertTrue(store.visibilityEdits.isEmpty())
    }

    @Test fun defaultSwitchesMatchWebAndSettingsCanToggleGroupAndReset() {
        val store = FakeStore()
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SidebarPagesSettingsPage(store = store, availablePages = samplePages(), onBack = {})
            }
        }
        rule.waitForIdle()
        assertEquals(1, store.refreshes)

        // Fresh default parity with Web #19696: Inbox, To-dos, and grouped extension Budget start ON;
        // Scheduled tasks, ungrouped Quick Notes, and Settings start OFF ("Under More").
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-inbox"))
        rule.onNodeWithTag("sidebar-organizer-toggle-inbox").assertIsOn()
        rule.onNodeWithTag("sidebar-organizer-toggle-todos").assertIsOn()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-routines"))
        rule.onNodeWithTag("sidebar-organizer-toggle-routines").assertIsOff()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-p:ext/ungrouped"))
        rule.onNodeWithTag("sidebar-organizer-toggle-p:ext/ungrouped").assertIsOff()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-p:fin/budget"))
        rule.onNodeWithTag("sidebar-organizer-toggle-p:fin/budget").assertIsOn()

        // Settings is no longer locked: starts OFF ("Under More"), switch is enabled, and group picker is available.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-settings"))
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").assertIsEnabled().assertIsOff()
        rule.onNodeWithTag("sidebar-organizer-group-settings").assertExists()

        // Toggle Settings ON -> persisted in shown and reflected immediately.
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").performClick()
        rule.waitForIdle()
        assertEquals(listOf("settings"), store.state.value.prefs.shown)
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").assertIsOn()

        // Move To-dos up -> swaps with Inbox.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-todos"))
        rule.onNodeWithTag("sidebar-organizer-up-todos").performClick()
        rule.waitForIdle()
        assertEquals(
            listOf("todos", "inbox", "routines", "p:ext/ungrouped", "p:fin/budget", "settings"),
            store.state.value.prefs.order,
        )

        // Create a custom group and move Settings into it.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-new-group"))
        rule.onNodeWithTag("sidebar-organizer-new-group").performClick()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("sidebar-organizer-group-name-input")))
            .performTextReplacement("Work")
        rule.onNodeWithText("Save").performClick()
        rule.waitForIdle()
        val workGroup = store.state.value.prefs.groups.first { it.id.startsWith("u:") && it.title == "Work" }

        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-settings"))
        rule.onNodeWithTag("sidebar-organizer-group-settings").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("Work") and hasClickAction()).performClick()
        rule.waitForIdle()
        assertEquals(workGroup.id, store.state.value.prefs.assign["settings"])

        // Reset restores defaults (Settings returns OFF / Under More).
        rule.onNodeWithTag("sidebar-organizer-reset").performClick()
        rule.waitForIdle()
        assertEquals(SidebarPrefs.Empty, store.state.value.prefs)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-settings"))
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").assertIsOff()
    }

    @Test fun organizerReorderKeepsThePositionOfARestoredPage() {
        val prefs = SidebarPrefs(order = listOf("inbox", "health", "todos", "routines", "settings"))
        val store = FakeStore(SidebarNavigationState(prefs = prefs, syncStatus = NavigationSyncStatus.Synced))
        val original = samplePages().filter { it.key in setOf("inbox", "todos", "routines", "settings") }
        val available = mutableStateOf(original)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SidebarPagesSettingsPage(store = store, availablePages = available.value, onBack = {})
            }
        }
        rule.onAllNodesWithTag("sidebar-organizer-row-health").assertCountEquals(0)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-todos"))
        rule.onNodeWithTag("sidebar-organizer-up-todos").performClick()
        rule.waitForIdle()
        assertEquals(
            prefs.copy(order = listOf("todos", "health", "inbox", "routines", "settings")),
            store.updates.single(),
        )

        rule.runOnIdle {
            available.value = original.toMutableList().apply {
                add(3, SidebarOrganizerPage("health", "Health", PersonaIcons.skills))
            }
        }
        val restored = rule.onNodeWithTag("sidebar-organizer-row-health")
        val inbox = rule.onNodeWithTag("sidebar-organizer-row-inbox")
        assertTrue(restored.fetchSemanticsNode().boundsInRoot.top < inbox.fetchSemanticsNode().boundsInRoot.top)
    }

    @Test fun legacyAssignAndMovingHiddenPageIntoGroupMatchWeb() {
        val store = FakeStore(
            SidebarNavigationState(
                prefs = SidebarPrefs(
                    order = listOf("inbox", "health", "todos", "routines", "settings"),
                    hidden = listOf("routines"),
                    groups = listOf(SidebarPageGroup("", null), SidebarPageGroup("u:daily", "Daily")),
                    assign = mapOf("settings" to ""),
                ),
                syncStatus = NavigationSyncStatus.Synced,
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SidebarPagesSettingsPage(store = store, availablePages = samplePages(), onBack = {})
            }
        }
        rule.waitForIdle()
        // Legacy `assign: { settings: "" }` keeps Settings switched ON.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-settings"))
        rule.onNodeWithTag("sidebar-organizer-toggle-settings").assertIsOn()

        // Moving previously hidden Scheduled tasks into Daily clears hidden and turns it ON.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-routines"))
        rule.onNodeWithTag("sidebar-organizer-toggle-routines").assertIsOff()
        rule.onNodeWithTag("sidebar-organizer-group-routines").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("Daily") and hasClickAction()).performClick()
        rule.waitForIdle()
        val moved = store.updates.single()
        assertFalse("routines" in moved.hidden)
        assertEquals("u:daily", moved.assign["routines"])
        assertEquals(listOf("inbox", "health", "todos", "routines", "settings"), moved.order)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-row-routines"))
        rule.onNodeWithTag("sidebar-organizer-toggle-routines").assertIsOn().performClick()
        rule.waitForIdle()
        val folded = store.updates[1]
        assertEquals(2, store.updates.size)
        assertTrue("routines" in folded.hidden)
        assertEquals(moved.order, folded.order)
        rule.onNodeWithTag("sidebar-organizer-toggle-routines").assertIsOff()
    }

    @Test fun readOnlyDeviceShowsNoticeAndDisablesEdits() {
        val store = FakeStore(
            SidebarNavigationState(
                prefs = SidebarPrefs(hidden = listOf("routines")),
                syncStatus = NavigationSyncStatus.ReadOnly,
                sidebarVisibilityAvailable = true,
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SidebarPagesSettingsPage(store = store, availablePages = samplePages(), onBack = {})
            }
        }
        rule.onNodeWithTag("sidebar-organizer-readonly").assertExists()
        rule.onNodeWithText("Hide").assertDoesNotExist()
        rule.onNodeWithText("Read-only device").assertExists()
        rule.onNodeWithTag("sidebar-organizer-toggle-inbox").assertIsNotEnabled()
        rule.onAllNodesWithTag("sidebar-organizer-reset").assertCountEquals(0)
        rule.onAllNodesWithTag("sidebar-organizer-new-group").assertCountEquals(0)
    }

    @Test fun localOnlyHubShowsLocalOnlyCaption() {
        val store = FakeStore(SidebarNavigationState(syncStatus = NavigationSyncStatus.LocalOnly))
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SidebarPagesSettingsPage(store = store, availablePages = samplePages(), onBack = {})
            }
        }
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("sidebar-organizer-sync-note"))
        rule.onNodeWithText("Saved on this device only. Update your Hub to sync across devices.").assertExists()
    }

    private fun services(store: FakeStore) = SettingsServices(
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
            sidebarNavigation = store,
            sidebarOrganizerPages = samplePages(),
        )

    @Test fun settingsHomeShowsOrganizeSidebarEntryAndOpensIt() {
        val opened = mutableListOf<SettingsPage>()
        val services = services(FakeStore())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SettingsHomePage(
                    services = services, query = "sidebar", onQuery = {},
                    extensionsAvailable = false, inboxSources = false, extensionSummary = null,
                    channelsAvailable = false, channelList = null, knowledgeSelectionAvailable = false,
                    connection = ConnectionState.Online, translationValue = null, hubUpdateStatus = null, updateValue = null,
                    selected = null, onOpen = { opened += it }, onNavigate = null, onClose = null,
                    onDemo = null, onExitDemo = null, footer = {},
                )
            }
        }
        rule.onNodeWithText("Organize sidebar").assertExists().performClick()
        assertEquals(listOf(SettingsPage.SidebarPages), opened)
    }

    @Config(qualifiers = "en-w360dp-h960dp-xhdpi")
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test fun interfaceLayoutGroupsChatAndOtherPagesByWindowAndRestoresSharedEntries() = layoutFlow(1f)

    @Config(qualifiers = "en-w360dp-h960dp-xhdpi", fontScale = 2f)
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test fun interfaceLayoutAndSidebarAtLargeText() = layoutFlow(2f)

    private fun layoutFlow(scale: Float) {
        val store = FakeStore(SidebarNavigationState(sidebarOmitted = listOf("inbox"), syncStatus = NavigationSyncStatus.Synced,
            sidebarVisibilityAvailable = true))
        val services = services(store).copy(uiPlacements = object : UIPlacementEditor {
            override val state = MutableStateFlow(UIPlacementEditorState())
            override fun refresh() = Unit
            override suspend fun edit(preview: UIPlacementSnapshot, change: UIPlacementEdit) = error("Unexpected placement edit")
        })
        val dark = mutableStateOf(false)
        rule.setContent {
            val context = LocalContext.current
            val styles = remember { AppStyleStore(context) }
            CompositionLocalProvider(LocalAppStyleStore provides styles, LocalDensity provides Density(LocalDensity.current.density, scale)) {
                PersonaTheme(reduceMotion = true, darkTheme = dark.value) { SettingsScreen(services, initialPage = "style") }
            }
        }
        fun capture(page: String) {
            val folder = System.getenv("PERSONA_PLACEMENT_SHOTS")?.let { File(it, "layout").apply { mkdirs() } } ?: return
            for (theme in listOf("light", "dark")) {
                rule.runOnIdle { dark.value = theme == "dark" }
                val image = rule.onRoot().captureToImage().asAndroidBitmap()
                File(folder, "$page-$scale-$theme.png").outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
            }
        }
        capture("appearance")
        rule.onNodeWithText("Interface layout").performClick()
        rule.onNodeWithText("Chat").assertExists()
        rule.onNodeWithText("Composer tools").assertExists()
        rule.onNodeWithText("Sidebar").assertExists()
        capture("layout")
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Other pages"))
        rule.onNodeWithText("Other pages").assertExists()
        rule.onNodeWithContentDescription("Restore Inbox to its previous location").performClick()
        rule.onNodeWithText("No entries are hidden.").assertExists()
        assertEquals(listOf("inbox" to false), store.visibilityEdits)
        rule.mainClock.advanceTimeBy(5000)
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Terminal"))
        rule.onNodeWithText("Terminal").performClick()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Saved command shortcuts"))
        for (label in listOf("Find", "Line input", "Saved command shortcuts")) {
            rule.onNode(hasText(label) and hasText("Hide")).assertExists()
        }
        capture("terminal")
        for ((section, actions) in listOf(
            "To-do calendar menu" to listOf("Show phone calendar events"),
            "Published page cards" to listOf("Manage page data", "Delete page permanently"),
            "Message delivery shortcuts" to listOf("Stop background tasks and send"),
        )) {
            rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText(section))
            rule.onNodeWithText(section).performClick()
            for (label in actions) {
                rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText(label))
                rule.onNode(hasText(label) and hasText("Hide")).assertExists()
            }
        }
        capture("optional")
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasText("Organize sidebar"))
        rule.onNodeWithText("Organize sidebar").performClick()
        rule.onNodeWithContentDescription("Hide Inbox from the sidebar and More").performClick()
        rule.onNodeWithContentDescription("Restore Inbox to its previous location").assertExists()
        rule.mainClock.advanceTimeBy(5000)
        capture("sidebar")
        assertTrue(store.updates.isEmpty())
    }
}
