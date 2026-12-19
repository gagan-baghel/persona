package persona.feature.assistant.overview

import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.ZoneOffset
import java.time.ZonedDateTime
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.ExtensionUi
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewNavigationState
import persona.core.contracts.api.OverviewNavigationStore
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.designsystem.PersonaTheme
import persona.core.domain.inbox.InboxItem
import persona.core.domain.navigation.OverviewSectionId
import persona.core.domain.tasks.OverviewActiveItem
import persona.core.domain.tasks.OverviewDecisionItem
import persona.core.domain.tasks.OverviewSnapshot
import persona.core.domain.tasks.OverviewUnreadItem
import persona.core.domain.tasks.TriageStatus
import persona.feature.assistant.NeedsYouLine

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class OverviewScreenTest {
    @get:Rule val rule = createComposeRule()

    private class FakeNavStore(initial: List<OverviewEntry> = emptyList()) : OverviewNavigationStore {
        private val mutable = MutableStateFlow(
            OverviewNavigationState(entries = initial, syncStatus = NavigationSyncStatus.Synced, revision = 1L),
        )
        override val state: StateFlow<OverviewNavigationState> = mutable.asStateFlow()
        override suspend fun refresh() = Unit
        override suspend fun update(entries: List<OverviewEntry>): Boolean {
            mutable.update { it.copy(entries = entries, revision = it.revision + 1L) }
            return true
        }
        override fun clearError() = Unit
    }

    private val fakeExtUi = object : ExtensionUi {
        override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?): List<ExtensionUiPlace> = emptyList()
        override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView =
            ExtensionView(
                title = "Colab Pool",
                sections = listOf(ExtensionViewSection(items = listOf(ExtensionViewItem(type = "text", text = "2 / 5 slots active")))),
            )
        override suspend fun uiAction(
            extension: String, ui: String, action: String, context: ExtensionUiContext?, state: String?, values: Map<String, String>?,
        ): ExtensionUiResult = ExtensionUiResult()
    }

    @Test fun rendersNeedsYouUnreadActiveExtensionCardsAndHandlesInteractionsAndFolds() {
        var openedTodo: String? = null
        var openedAgent: SessionKey? = null
        var openedInbox: String? = null
        var answeredDecision: Pair<String, String>? = null
        val foldStore = MemoryOverviewFoldStore()
        val navStore = FakeNavStore()

        val quickTodo = Todo(
            id = "t-dec-1",
            title = "Pick cache backend",
            ask = TodoAsk(outcome = "decide", verdict = "needs_user", askedAt = "2026-12-03T08:00:00Z"),
        )
        val snapshot = OverviewSnapshot(
            decisions = listOf(
                OverviewDecisionItem(
                    todo = quickTodo,
                    directionName = "Backend",
                    detail = "Redis or SQLite?",
                    askedAt = "2026-12-03T08:00:00Z",
                    options = listOf(TodoDecisionOption(label = "SQLite"), TodoDecisionOption(label = "Redis")),
                    recommend = "SQLite",
                    canQuickPick = true,
                    waitingSinceMs = 100L,
                ),
            ),
            unread = listOf(
                OverviewUnreadItem.Agent(
                    session = Session(machineId = "m1", sessionId = "s-unread", title = "Audit PR", state = "unread"),
                    machineName = "Mac Studio",
                    unreadSides = 0,
                    sortTimeMs = 200L,
                ),
                OverviewUnreadItem.Inbox(
                    item = InboxItem(id = "mail-1", title = "Weekly digest", status = "fyi"),
                    lark = false,
                    sortTimeMs = 150L,
                ),
            ),
            active = listOf(
                OverviewActiveItem.TodoActive(
                    todo = Todo(id = "t-run", title = "Build Overview UI"),
                    stepsDone = 2,
                    stepsTotal = 4,
                    agentKey = SessionKey("m1", "s-run"),
                    agentTitle = "Builder",
                    status = TriageStatus.Working,
                    sortTimeMs = 300L,
                ),
            ),
        )
        val extCard = ExtensionUiPlace(extension = "colab-pool", id = "status", title = "Colab Pool", placement = "overview_card")
        val evidence = JsonCodec.parseToJsonElement("""{"fallback":"The rehearsal finished successfully.","sections":[]}""")

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                OverviewScreen(
                    snapshot = snapshot,
                    needsYouLines = listOf(
                        NeedsYouLine.Agent(SessionKey("m1", "s-wait"), "req-1", "question", "ask_user", "Deploy Bot", "When should it run?",
                            contextView = evidence),
                    ),
                    extensionCards = listOf(extCard),
                    extensionUi = fakeExtUi,
                    actions = OverviewActions(
                        onOpenTodo = { openedTodo = it },
                        onOpenAgent = { openedAgent = it },
                        onOpenInboxItem = { openedInbox = it },
                        onAnswerDecision = { todo, opt, onDone, _ ->
                            answeredDecision = todo.id to opt
                            onDone(OverviewDecisionAnswerResult.Taken)
                        },
                    ),
                    navigationStore = navStore,
                    foldStore = foldStore,
                    now = ZonedDateTime.of(2026, 12, 3, 9, 30, 0, 0, ZoneOffset.UTC),
                )
            }
        }
        rule.waitForIdle()

        // Greeting + all three core sections + extension card render.
        rule.onNodeWithText("Good morning", substring = true).assertExists()
        rule.onNodeWithText("Pick cache backend").assertExists()
        rule.onNodeWithText("Deploy Bot").assertExists()
        rule.onNodeWithText("The rehearsal finished successfully.").assertExists()
        rule.onNodeWithText("Audit PR").assertExists()
        rule.onNodeWithText("Weekly digest").assertExists()
        rule.onNodeWithText("Build Overview UI").assertExists()
        rule.onNodeWithText("2 / 5 slots active").assertExists()

        // Quick-picking a decision invokes onAnswerDecision and marks it chosen.
        rule.onNodeWithTag("overview-decision-opt-t-dec-1-SQLite").performClick()
        rule.waitForIdle()
        assertEquals("t-dec-1" to "SQLite", answeredDecision)
        rule.onNodeWithText("Chosen: SQLite").assertExists()

        // Tapping Unread agent, Inbox item, and Active todo fires navigation callbacks.
        rule.onNodeWithTag("overview-unread-agent-s-unread").performClick()
        assertEquals(SessionKey("m1", "s-unread"), openedAgent)
        rule.onNodeWithTag("overview-unread-inbox-mail-1").performClick()
        assertEquals("mail-1", openedInbox)
        rule.onNodeWithTag("overview-active-todo-t-run").performClick()
        assertEquals("t-run", openedTodo)

        // Folding Unread persists to foldStore and hides rows until reopened.
        rule.onNodeWithTag("overview-section-header-unread").performClick()
        rule.waitForIdle()
        assertTrue(foldStore.isSectionFolded(OverviewSectionId.Unread))
        rule.onAllNodesWithText("Audit PR").assertCountEquals(0)

        rule.onNodeWithTag("overview-section-header-unread").performClick()
        rule.waitForIdle()
        assertFalse(foldStore.isSectionFolded(OverviewSectionId.Unread))
        rule.onNodeWithText("Audit PR").assertExists()
    }

    @Test fun arrangeModeReordersHidesResetsAndUndoesViaSyncedStore() {
        val navStore = FakeNavStore()
        val extCard = ExtensionUiPlace(extension = "colab-pool", id = "status", title = "Colab Pool", placement = "overview_card")

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                OverviewScreen(
                    snapshot = OverviewSnapshot(
                        unread = listOf(
                            OverviewUnreadItem.TodoFinished(Todo(id = "t1", title = "Finished job"), sortTimeMs = 10L),
                        ),
                    ),
                    needsYouLines = emptyList(),
                    extensionCards = listOf(extCard),
                    extensionUi = fakeExtUi,
                    actions = OverviewActions(),
                    navigationStore = navStore,
                    foldStore = MemoryOverviewFoldStore(),
                )
            }
        }
        rule.waitForIdle()

        // Enter Arrange mode.
        rule.onNodeWithTag("overview-arrange-button").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("overview-arrange-header").assertExists()
        // Needs you has no hide switch (always shown), while Unread and extension cards do.
        rule.onAllNodesWithTag("overview-toggle-needs_you").assertCountEquals(0)
        rule.onNodeWithTag("overview-toggle-unread").assertExists()

        // Hide Unread and move Colab Pool earlier.
        rule.onNodeWithTag("overview-toggle-unread").performClick()
        rule.waitForIdle()
        assertTrue(navStore.state.value.entries.any { it == OverviewEntry.Section("unread", hidden = true) })

        rule.onNodeWithTag("overview-move-up-colab-pool-status").performClick()
        rule.waitForIdle()
        val entriesAfterMove = navStore.state.value.entries
        assertTrue(entriesAfterMove.indexOfFirst { it.key == "colab-pool/status" } < entriesAfterMove.indexOfFirst { it.key == "section:working" })

        // Reset clears entries and reveals Undo; Undo restores the exact pre-reset arrangement.
        rule.onNodeWithTag("overview-arrange-reset").performClick()
        rule.waitForIdle()
        assertEquals(emptyList<OverviewEntry>(), navStore.state.value.entries)

        rule.onNodeWithTag("overview-arrange-undo").performClick()
        rule.waitForIdle()
        assertEquals(entriesAfterMove, navStore.state.value.entries)

        // Exit Arrange mode: hidden Unread section is no longer drawn.
        rule.onNodeWithTag("overview-arrange-done").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Finished job").assertCountEquals(0)
    }

    @Test fun emptyOverviewDisplaysCalmStateAndMainChatAction() {
        var openedMain = false
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                OverviewScreen(
                    snapshot = OverviewSnapshot(),
                    needsYouLines = emptyList(),
                    extensionCards = emptyList(),
                    extensionUi = null,
                    actions = OverviewActions(onOpenMainChat = { openedMain = true }),
                    navigationStore = FakeNavStore(),
                    foldStore = MemoryOverviewFoldStore(),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("overview-empty-state").assertExists()
        rule.onNodeWithText("All caught up").assertExists()
        rule.onNodeWithText("Open main chat").performClick()
        assertTrue(openedMain)
    }
}
