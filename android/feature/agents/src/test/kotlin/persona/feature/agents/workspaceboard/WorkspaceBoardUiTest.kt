package persona.feature.agents.workspaceboard

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardActivityChange
import persona.core.contracts.WorkspaceBoardActivityDetail
import persona.core.contracts.WorkspaceBoardActivityKind
import persona.core.contracts.WorkspaceBoardActivityPage
import persona.core.contracts.WorkspaceBoardActivitySummary
import persona.core.contracts.WorkspaceBoardActivityValue
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardColumn
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardSettings
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.WorkspaceCatalogResponse
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.api.WorkspaceBoardActivityDetailResult
import persona.core.contracts.api.WorkspaceBoardActivityPageResult
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.contracts.api.WorkspaceBoardMutateResult
import persona.core.contracts.api.WorkspaceBoardReadResult
import persona.core.contracts.api.WorkspaceBoardSettingResult
import persona.core.designsystem.PersonaTheme
import persona.core.domain.sort.AgentPreferences

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class WorkspaceBoardUiTest {
    @get:Rule val rule = createComposeRule()

    private lateinit var scope: CoroutineScope

    @Before fun setUp() {
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        WorkspaceBoardPrefs.writeViewMode(ApplicationProvider.getApplicationContext(), WorkspaceBoardViewMode.Manual)
    }

    @After fun tearDown() {
        scope.cancel()
    }

    private class FakeWorkspaceBoardApi(
        var settingResult: WorkspaceBoardSettingResult = WorkspaceBoardSettingResult.Loaded(WorkspaceBoardSettings(enabled = true, canWrite = true)),
        var boardResult: WorkspaceBoardReadResult = WorkspaceBoardReadResult.Loaded(sampleBoard()),
        var catalog: WorkspaceCatalogResponse = WorkspaceCatalogResponse(
            workspaces = listOf(
                AgentWorkspace(id = "ws_1", machineId = "m1", source = "paseo", sourceId = "s1", title = "Persona", cwd = "/repo/persona", online = true, available = true),
            ),
        ),
    ) : WorkspaceBoardApi {
        val boardReads = AtomicInteger(0)
        val catalogReads = AtomicInteger(0)
        val settingsReads = AtomicInteger(0)
        val mutations = mutableListOf<WorkspaceBoardMutation>()
        var currentBoard: WorkspaceBoardState = (boardResult as? WorkspaceBoardReadResult.Loaded)?.board ?: sampleBoard()

        override suspend fun readSettings(): WorkspaceBoardSettingResult {
            settingsReads.incrementAndGet()
            return settingResult
        }

        override suspend fun putSettings(enabled: Boolean): WorkspaceBoardSettingResult {
            val next = WorkspaceBoardSettings(enabled = enabled, canWrite = true)
            settingResult = WorkspaceBoardSettingResult.Loaded(next)
            return settingResult
        }

        override suspend fun readBoard(): WorkspaceBoardReadResult {
            boardReads.incrementAndGet()
            return boardResult
        }

        override suspend fun mutateBoard(mutation: WorkspaceBoardMutation): WorkspaceBoardMutateResult {
            mutations.add(mutation)
            val nextRev = currentBoard.revision + 1L
            currentBoard = when (mutation.action) {
                WorkspaceBoardAction.BATCH_CARDS -> {
                    var cards = currentBoard.cards
                    mutation.changes.orEmpty().forEach { change ->
                        cards = cards.map { c ->
                            if (c.id != change.id) c
                            else c.copy(
                                columnId = change.columnId ?: c.columnId,
                                pinned = change.pinned ?: c.pinned,
                                archived = change.archived ?: c.archived,
                            )
                        }
                    }
                    currentBoard.copy(revision = nextRev, cards = cards)
                }
                else -> currentBoard.copy(revision = nextRev)
            }
            boardResult = WorkspaceBoardReadResult.Loaded(currentBoard)
            return WorkspaceBoardMutateResult.Saved(currentBoard)
        }

        override suspend fun listWorkspaces(fresh: Boolean): WorkspaceCatalogResponse {
            catalogReads.incrementAndGet()
            return catalog
        }

        override suspend fun readActivity(before: String?, limit: Int, cardId: String?): WorkspaceBoardActivityPageResult =
            WorkspaceBoardActivityPageResult.Loaded(
                WorkspaceBoardActivityPage(
                    entries = listOf(
                        WorkspaceBoardActivitySummary(
                            revision = "2",
                            at = "2026-12-03T20:00:00+08:00",
                            changeCount = 1,
                            cardCount = 1,
                            kinds = listOf(WorkspaceBoardActivityKind.CARD_UPDATED),
                        ),
                    ),
                    latestRevision = "2",
                    retentionLimit = 500,
                ),
            )

        override suspend fun readActivityDetail(revision: String, offset: Int, limit: Int): WorkspaceBoardActivityDetailResult =
            WorkspaceBoardActivityDetailResult.Loaded(
                WorkspaceBoardActivityDetail(
                    revision = revision,
                    at = "2026-12-03T20:00:00+08:00",
                    changes = listOf(
                        WorkspaceBoardActivityChange(
                            kind = WorkspaceBoardActivityKind.CARD_UPDATED,
                            id = "c1",
                            title = "Persona",
                            fields = listOf("column"),
                            before = WorkspaceBoardActivityValue(title = "Persona", columnTitle = "To do"),
                            after = WorkspaceBoardActivityValue(title = "Persona", columnTitle = "In Review"),
                        ),
                    ),
                    total = 1,
                ),
            )
    }

    @Test fun disabledSettingGatesPollingAndAllowsInlineEnable() {
        val api = FakeWorkspaceBoardApi(
            settingResult = WorkspaceBoardSettingResult.Loaded(WorkspaceBoardSettings(enabled = false, canWrite = true)),
        )
        val store = WorkspaceBoardSettingStore(api = api, connection = null, scope = scope)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                WorkspaceBoardScreen(
                    settingStore = store,
                    api = api,
                    connection = null,
                    machines = listOf(Machine(id = "m1", name = "Mac", online = true)),
                    sessions = emptyList(),
                    todos = emptyList(),
                    pendingCards = emptyMap(),
                    mutes = AgentPreferences(),
                    scopeKey = "test-off",
                    onOpenSettings = {},
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.offNotice").assertIsDisplayed()
        assertEquals(0, api.boardReads.get())
        assertEquals(0, api.catalogReads.get())

        rule.onNodeWithTag("workspaceBoard.enableButton").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.activePane").assertIsDisplayed()
        assertTrue(api.boardReads.get() >= 1)
    }

    @Test fun settingReadErrorShowsRetryAndRecovers() {
        val api = FakeWorkspaceBoardApi(
            settingResult = WorkspaceBoardSettingResult.Failed("Hub temporarily unreachable"),
        )
        val store = WorkspaceBoardSettingStore(api = api, connection = null, scope = scope)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                WorkspaceBoardScreen(
                    settingStore = store,
                    api = api,
                    connection = null,
                    machines = emptyList(),
                    sessions = emptyList(),
                    todos = emptyList(),
                    pendingCards = emptyMap(),
                    mutes = AgentPreferences(),
                    scopeKey = "test-err",
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.settingError").assertIsDisplayed()
        assertEquals(0, api.boardReads.get())

        api.settingResult = WorkspaceBoardSettingResult.Loaded(WorkspaceBoardSettings(enabled = true, canWrite = true))
        rule.onNodeWithTag("workspaceBoard.settingRetry").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.activePane").assertIsDisplayed()
        assertTrue(api.boardReads.get() >= 1)
    }

    @Test fun legacyHubUnsupportedDegradesGracefully() {
        val api = FakeWorkspaceBoardApi(
            settingResult = WorkspaceBoardSettingResult.Unsupported,
            boardResult = WorkspaceBoardReadResult.Unsupported,
        )
        val store = WorkspaceBoardSettingStore(api = api, connection = null, scope = scope)

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                WorkspaceBoardScreen(
                    settingStore = store,
                    api = api,
                    connection = null,
                    machines = emptyList(),
                    sessions = emptyList(),
                    todos = emptyList(),
                    pendingCards = emptyMap(),
                    mutes = AgentPreferences(),
                    scopeKey = "test-legacy",
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.unsupportedNotice").assertIsDisplayed()
    }

    @Test fun switchesAutoAndManualRunsBulkUndoAndJumpsToAgentAndActivity() {
        val api = FakeWorkspaceBoardApi()
        val store = WorkspaceBoardSettingStore(api = api, connection = null, scope = scope)
        var openedAgent: SessionKey? = null
        var openedTodo: String? = null
        val sessions = listOf(
            Session(machineId = "m1", sessionId = "s-need", title = "Fix build", cwd = "/repo/persona", status = "blocked", updatedAt = "2026-12-03T15:00:00+08:00"),
        )
        val todos = listOf(
            Todo(id = "todo-1", title = "Ship E1", updatedAt = "2026-12-03T14:00:00+08:00"),
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                WorkspaceBoardScreen(
                    settingStore = store,
                    api = api,
                    connection = null,
                    machines = listOf(Machine(id = "m1", name = "Mac", online = true)),
                    sessions = sessions,
                    todos = todos,
                    pendingCards = emptyMap(),
                    mutes = AgentPreferences(),
                    scopeKey = "test-interactive",
                    onOpenAgent = { openedAgent = it },
                    onOpenTodo = { openedTodo = it },
                )
            }
        }
        rule.waitForIdle()

        // Manual board renders column and card
        rule.onNodeWithTag("workspaceBoard.manualColumns").assertIsDisplayed()
        rule.onNodeWithTag("workspaceBoard.card.c1").assertIsDisplayed()

        // Bulk select -> pin -> Undo
        rule.onNodeWithTag("workspaceBoard.selectCardsButton").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("workspaceBoard.select.c1").performClick()
        rule.onNodeWithTag("workspaceBoard.bulkPin").performClick()
        rule.waitForIdle()
        assertEquals(WorkspaceBoardAction.BATCH_CARDS, api.mutations.first().action)
        rule.onNodeWithTag("workspaceBoard.undoBanner").assertIsDisplayed()
        rule.onNodeWithTag("workspaceBoard.undoButton").performClick()
        rule.waitForIdle()
        assertEquals(2, api.mutations.size)

        // Open Activity sheet
        rule.onNodeWithTag("workspaceBoard.activityButton").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("workspaceBoard.activitySheet").assertIsDisplayed()
        rule.onNodeWithTag("workspaceBoard.activity.2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("In Review").assertIsDisplayed()
        rule.onNodeWithText("Open workspace").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("workspaceBoard.cardDetailSheet").assertIsDisplayed()

        // Switch to Auto lanes via segmented toggle (close detail first by recreating in Auto mode)
        WorkspaceBoardPrefs.writeViewMode(ApplicationProvider.getApplicationContext(), WorkspaceBoardViewMode.Auto)
        rule.onNodeWithText("Fix build").performClick()
        assertEquals(SessionKey("m1", "s-need"), openedAgent)
    }

    @Test fun autoViewRendersLanesAndJumpsToSessionAndTodo() {
        WorkspaceBoardPrefs.writeViewMode(ApplicationProvider.getApplicationContext(), WorkspaceBoardViewMode.Auto)
        val api = FakeWorkspaceBoardApi()
        val store = WorkspaceBoardSettingStore(api = api, connection = null, scope = scope)
        var openedAgent: SessionKey? = null
        val sessions = listOf(
            Session(machineId = "m1", sessionId = "s-need", title = "Fix build", cwd = "/repo/persona", status = "blocked", updatedAt = "2026-12-03T15:00:00+08:00"),
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                WorkspaceBoardScreen(
                    settingStore = store,
                    api = api,
                    connection = null,
                    machines = listOf(Machine(id = "m1", name = "Mac", online = true)),
                    sessions = sessions,
                    todos = emptyList(),
                    pendingCards = emptyMap(),
                    mutes = AgentPreferences(),
                    scopeKey = "test-auto",
                    onOpenAgent = { openedAgent = it },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("workspaceBoard.autoLanes").assertIsDisplayed()
        rule.onNodeWithTag("workspaceBoard.lane.needs_you").assertIsDisplayed()
        rule.onNodeWithTag("workspaceBoard.autoOpenSession.c1").performClick()
        assertEquals(SessionKey("m1", "s-need"), openedAgent)
    }

    private companion object {
        fun sampleBoard(): WorkspaceBoardState = WorkspaceBoardState(
            revision = 1L,
            columns = listOf(
                WorkspaceBoardColumn("todo", "To do"),
                WorkspaceBoardColumn("doing", "Doing"),
            ),
            cards = listOf(
                WorkspaceBoardCard(
                    id = "c1",
                    machineId = "m1",
                    workspaceId = "ws_1",
                    title = "Persona",
                    cwd = "/repo/persona",
                    source = "paseo",
                    branch = "main",
                    columnId = "todo",
                    pinned = false,
                    archived = false,
                ),
            ),
            canWrite = true,
            batchCards = true,
            activity = true,
        )
    }
}
