package persona.feature.agents.taskskernel

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertContentDescriptionContains
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDisplayed
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.dp
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.util.Locale
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskContent
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDetailRow
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTaskWritten
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBlockerID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.LocalReduceMotion
import persona.core.designsystem.LocalRootBack
import persona.core.designsystem.LocalRootLeading
import persona.core.designsystem.LocalSplitDetail
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SplitDetailContext
import persona.feature.agents.R
import persona.feature.chat.ChatScreen

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w1320dp-h840dp-mdpi")
class CoreTasksPanesUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val task1 = TaskAddress(managerId, TaskID("task-1"))
    private val task2 = TaskAddress(managerId, TaskID("task-2"))
    private val taskSubParent = TaskAddress(managerId, TaskID("task-parent"))
    private val taskLeafEmpty = TaskAddress(managerId, TaskID("task-empty"))
    private val subChild1 = TaskAddress(managerId, TaskID("sub-1"))

    private val agentNeeds = TodoAgent(
        machineId = "macbook",
        sessionId = "sess-needs",
        title = "Implement side-by-side panes",
        agent = "codex",
        linkedAt = "2026-12-10T09:00:00Z",
    )
    private val agentWorking = TodoAgent(
        machineId = "macbook",
        sessionId = "sess-work",
        title = "Verify tablet screenshots",
        agent = "claude",
        linkedAt = "2026-12-10T08:00:00Z",
    )
    private val agentTask2 = TodoAgent(
        machineId = "macbook",
        sessionId = "sess-task2",
        title = "Audit read receipts",
        agent = "codex",
        linkedAt = "2026-12-10T07:00:00Z",
    )

    private val machines = listOf(Machine("macbook", "Studio Mac", online = true))
    private val sessions = listOf(
        Session(
            machineId = "macbook",
            sessionId = "sess-needs",
            title = "Implement side-by-side panes",
            state = "needs_you",
            cwd = "/repo/persona",
            updatedAt = "2026-12-10T09:15:00Z",
        ),
        Session(
            machineId = "macbook",
            sessionId = "sess-work",
            title = "Verify tablet screenshots",
            state = "working",
            cwd = "/repo/persona",
            updatedAt = "2026-12-10T09:10:00Z",
        ),
        Session(
            machineId = "macbook",
            sessionId = "sess-task2",
            title = "Audit read receipts",
            state = "unread",
            cwd = "/repo/persona",
            updatedAt = "2026-12-10T08:50:00Z",
        ),
    )

    private val pendingInteractions = listOf(
        Interaction(
            id = "ix-needs",
            machineId = "macbook",
            sessionId = "sess-needs",
            kind = "question",
            delegating = false,
        ),
    )

    private val todos = listOf(
        Todo(id = "task-parent", title = "Coordinate Android tablet polish", manager = "assistant"),
        Todo(
            id = "sub-1",
            title = "Verify landscape breakpoint spacing",
            partOf = "task-parent",
            manager = "assistant",
            agents = listOf(agentWorking),
            updatedAt = "2026-12-10T09:00:00Z",
        ),
        Todo(
            id = "sub-2",
            title = "Check dark theme contrast",
            partOf = "task-parent",
            manager = "assistant",
            doneAt = "2026-12-10T08:00:00Z",
            updatedAt = "2026-12-10T08:00:00Z",
        ),
    )

    private fun buildApi(): CoreTasksApi {
        val summaries = listOf(
            TaskSummary(
                id = task1.id,
                manager = managerId,
                title = TaskTitle("Ship wide Tasks session pane"),
                phase = CoreTaskPhase.NeedsYou,
                updatedAt = "2026-12-10T09:15:00Z",
            ),
            TaskSummary(
                id = task2.id,
                manager = managerId,
                title = TaskTitle("Verify chat seen receipts"),
                phase = CoreTaskPhase.Working,
                updatedAt = "2026-12-10T08:50:00Z",
            ),
            TaskSummary(
                id = taskSubParent.id,
                manager = managerId,
                title = TaskTitle("Coordinate Android tablet polish"),
                phase = CoreTaskPhase.Working,
                updatedAt = "2026-12-10T08:30:00Z",
            ),
            TaskSummary(
                id = taskLeafEmpty.id,
                manager = managerId,
                title = TaskTitle("Draft release notes"),
                phase = CoreTaskPhase.Idle,
                updatedAt = "2026-12-10T08:00:00Z",
            ),
        )
        val details = mapOf(
            task1.id to CoreTaskDetail(
                task = CoreTaskDetailRow(
                    summary = summaries[0],
                    content = CoreTaskContent(
                        notes = "Show the selected task's primary Agent session beside task detail on tablets and foldables.",
                        createdAt = "2026-12-10T07:00:00Z",
                        quiet = false,
                        agents = listOf(agentWorking, agentNeeds),
                    ),
                ),
                criteria = emptyList(),
                rounds = emptyList(),
                decisions = emptyList(),
            ),
            task2.id to CoreTaskDetail(
                task = CoreTaskDetailRow(
                    summary = summaries[1],
                    content = CoreTaskContent(
                        notes = "Confirm showing a conversation in the pane marks it seen.",
                        createdAt = "2026-12-10T07:00:00Z",
                        quiet = false,
                        agents = listOf(agentTask2),
                    ),
                ),
                criteria = emptyList(),
                rounds = emptyList(),
                decisions = emptyList(),
            ),
            taskSubParent.id to CoreTaskDetail(
                task = CoreTaskDetailRow(
                    summary = summaries[2],
                    content = CoreTaskContent(
                        notes = "Parent task with subtasks and no direct Agent yet.",
                        createdAt = "2026-12-10T07:00:00Z",
                        quiet = false,
                        agents = emptyList(),
                    ),
                ),
                criteria = emptyList(),
                rounds = emptyList(),
                decisions = emptyList(),
            ),
            taskLeafEmpty.id to CoreTaskDetail(
                task = CoreTaskDetailRow(
                    summary = summaries[3],
                    content = CoreTaskContent(
                        notes = "Unassigned leaf task ready to hand to an Agent.",
                        createdAt = "2026-12-10T07:00:00Z",
                        quiet = false,
                        agents = emptyList(),
                    ),
                ),
                criteria = emptyList(),
                rounds = emptyList(),
                decisions = emptyList(),
            ),
            subChild1.id to CoreTaskDetail(
                task = CoreTaskDetailRow(
                    summary = TaskSummary(
                        id = subChild1.id,
                        manager = managerId,
                        title = TaskTitle("Verify landscape breakpoint spacing"),
                        phase = CoreTaskPhase.Working,
                        updatedAt = "2026-12-10T09:00:00Z",
                    ),
                    content = CoreTaskContent(
                        notes = "Subtask selected from the no-agent pane.",
                        createdAt = "2026-12-10T07:00:00Z",
                        quiet = false,
                        agents = listOf(agentWorking),
                    ),
                ),
                criteria = emptyList(),
                rounds = emptyList(),
                decisions = emptyList(),
            ),
        )
        return FakeCoreTasksPaneApi(summaries, details)
    }

    private fun buildEmbeddedChatRenderer(
        markedSeen: MutableList<Pair<SessionKey, String>>,
    ): @Composable (CoreTaskSessionPaneSlot) -> Unit {
        val sessionsRepo = object : SessionsRepository {
            override val machines = MutableStateFlow(this@CoreTasksPanesUiTest.machines)
            override val sessions = MutableStateFlow(this@CoreTasksPanesUiTest.sessions)
            override suspend fun refresh() = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(
                ChatSnapshot(
                    loading = false,
                    verified = true,
                    items = listOf(
                        Item(
                            id = "u-1",
                            seq = 1,
                            role = "user",
                            kind = "text",
                            text = "Please align the tablet Tasks layout with the design spec.",
                            ts = "2026-12-10T09:12:00Z",
                        ),
                        Item(
                            id = "a-${session.sessionId}",
                            seq = 2,
                            role = "assistant",
                            kind = "text",
                            text = when (session.sessionId) {
                                "sess-needs" -> "Ready to confirm the three-pane tablet width split before merging."
                                "sess-work" -> "Capturing light and dark Robolectric viewport screenshots now."
                                else -> "Read receipts fire automatically when the pane displays the session."
                            },
                            ts = "2026-12-10T09:14:00Z",
                        ),
                    ),
                ),
            )

            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override suspend fun markSeen(session: SessionKey, itemId: String) {
                markedSeen += session to itemId
            }
        }
        return { slot ->
            CompositionLocalProvider(
                LocalIsSidebarRoot provides true,
                LocalRootLeading provides {
                    TasksDetailPaneToggle(
                        folded = slot.detailFolded,
                        onToggle = slot.onToggleDetail,
                    )
                },
                LocalRootBack provides null,
                LocalHomeChrome provides null,
                LocalSplitDetail provides SplitDetailContext(
                    isFirstPage = true,
                    listHidden = false,
                    onShowList = slot.onToggleDetail,
                ),
            ) {
                ChatScreen(
                    sessionKey = slot.sessionKey,
                    repository = chats,
                    sender = sender,
                    interactions = interactions,
                    sessions = sessionsRepo,
                    onBack = {},
                )
            }
        }
    }

    @Test
    fun wide1280dp_showsThreePanes_switchesLinkedAgentInPlace_andMarksSessionSeen() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val markedSeen = mutableListOf<Pair<SessionKey, String>>()
        val shownCallbacks = mutableListOf<SessionKey>()
        var singlePaneOpens = 0
        var fullSessionOpens = 0
        val renderer = buildEmbeddedChatRenderer(markedSeen)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(1280.dp).height(800.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = { singlePaneOpens++ },
                            onOpenSession = { fullSessionOpens++ },
                            onBack = null,
                            initialSelectedTask = task1,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                            sessionRenderer = renderer,
                            onSessionShown = { shownCallbacks += it },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Three panes visible: list + detail + session.
        rule.onNodeWithTag("core-tasks-list-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-detail-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-session-pane").assertIsDisplayed()

        // Primary Agent (NeedsYou) auto-selected and marked as Showing in detail.
        assertEquals(listOf(agentNeeds.key), shownCallbacks)
        rule.onNodeWithText("Ready to confirm the three-pane tablet width split before merging.").assertIsDisplayed()
        rule.onNodeWithTag("core-task-detail-screen").performScrollToNode(hasTestTag("core-detail-agent-row-macbook-sess-needs"))
        rule.onNodeWithTag("core-detail-agent-shown-macbook-sess-needs", useUnmergedTree = true).assertIsDisplayed()

        // Real ChatScreen inside the embedded pane triggers ChatRepository.markSeen after debounce.
        rule.mainClock.advanceTimeBy(600)
        rule.waitForIdle()
        assertTrue(
            "Expected ChatRepository.markSeen for primary agent, got $markedSeen",
            markedSeen.any { it.first == agentNeeds.key && it.second == "a-sess-needs" },
        )

        // Clicking the second linked Agent switches the right session pane in place without navigating away.
        rule.onNodeWithTag("core-task-detail-screen").performScrollToNode(hasTestTag("core-detail-agent-row-macbook-sess-work"))
        rule.onNodeWithTag("core-detail-agent-row-macbook-sess-work").performClick()
        rule.waitForIdle()
        assertEquals(0, singlePaneOpens)
        assertEquals(0, fullSessionOpens)
        rule.onNodeWithText("Capturing light and dark Robolectric viewport screenshots now.").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-agent-shown-macbook-sess-work", useUnmergedTree = true).assertIsDisplayed()

        // Switching to another task in the list resets/refreshes the session pane to that task's primary Agent.
        rule.onNodeWithTag("core-task-row-task-2").performClick()
        val secondTaskMessage = rule.onNodeWithText("Read receipts fire automatically when the pane displays the session.")
        rule.waitUntil(5_000) { secondTaskMessage.isDisplayed() }
        assertEquals(agentTask2.key, shownCallbacks.last())
    }

    @Test
    fun medium900dp_startsWithDetail_andRestoresExplicitChoicesAcrossRecreationAndResize() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val renderer = buildEmbeddedChatRenderer(mutableListOf())
        var widthDp by mutableStateOf(900.dp)

        val shown = mutableListOf<SessionKey>()
        val restoration = StateRestorationTester(rule)
        restoration.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(widthDp).height(800.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = {},
                            onOpenSession = {},
                            onBack = null,
                            initialSelectedTask = task1,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                            sessionRenderer = renderer,
                            onSessionShown = { shown += it },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-tasks-list-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-detail-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-session-pane").assertDoesNotExist()
        rule.onNodeWithTag("tasks-toggle-session-dot").assertIsDisplayed()
        assertTrue(shown.isEmpty())

        // Resizing alone must never record a choice.
        rule.runOnIdle { widthDp = 1280.dp }
        rule.onNodeWithTag("core-tasks-detail-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-session-pane").assertIsDisplayed()
        rule.runOnIdle { widthDp = 900.dp }
        restoration.emulateSavedInstanceStateRestore()
        rule.onNodeWithTag("tasks-toggle-session").assertIsSelected().performClick()
        restoration.emulateSavedInstanceStateRestore()
        rule.onNodeWithTag("core-tasks-detail-pane").assertDoesNotExist()
        rule.onNodeWithTag("core-tasks-session-pane").assertIsDisplayed()
        rule.onNodeWithTag("tasks-toggle-detail").assertIsDisplayed().assertIsSelected()
        rule.onNodeWithTag("tasks-toggle-session").assertDoesNotExist()
        rule.onNodeWithTag("tasks-session-eyebrow").performClick()
        rule.onNodeWithTag("core-tasks-detail-pane").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-session-pane").assertDoesNotExist()

        // Explicitly hiding the session survives a wider window and restoration.
        rule.runOnIdle { widthDp = 1280.dp }
        restoration.emulateSavedInstanceStateRestore()
        rule.onNodeWithTag("core-tasks-session-pane").assertDoesNotExist()
        rule.onNodeWithTag("tasks-toggle-session").performClick()
        rule.onNodeWithTag("tasks-toggle-detail").performClick()
        restoration.emulateSavedInstanceStateRestore()
        rule.onNodeWithTag("core-tasks-detail-pane").assertDoesNotExist()
        rule.runOnIdle { widthDp = 900.dp }
        rule.onNodeWithTag("tasks-toggle-detail").performClick()
        rule.onNodeWithTag("core-tasks-detail-pane").assertIsDisplayed()

        // A linked Agent row opens its conversation even when only one right pane fits.
        val row = "core-detail-agent-row-macbook-sess-work"
        rule.onNodeWithTag("core-task-detail-screen").performScrollToNode(hasTestTag(row))
        rule.onNodeWithTag(row).performClick()
        rule.onNodeWithTag("core-tasks-detail-pane").assertDoesNotExist()
        rule.onNodeWithText("Capturing light and dark Robolectric viewport screenshots now.").assertIsDisplayed()
    }

    @Test
    fun foldedSessionToggle_showsStatusDotAndSpokenStatus_andLastPaneHasNoSelfFold() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val shownCallbacks = mutableListOf<SessionKey>()
        val renderer = buildEmbeddedChatRenderer(mutableListOf())

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(1280.dp).height(800.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = {},
                            onOpenSession = {},
                            onBack = null,
                            initialSelectedTask = task1,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                            sessionRenderer = renderer,
                            onSessionShown = { shownCallbacks += it },
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("tasks-toggle-session").assertIsNotSelected().performClick()
        rule.waitForIdle()

        // Session folded -> detail is the last open pane: no detail self-fold button, session toggle selected with Needs you dot & label.
        rule.onNodeWithTag("core-tasks-session-pane").assertDoesNotExist()
        rule.onNodeWithTag("tasks-toggle-detail").assertDoesNotExist()
        rule.onNodeWithTag("tasks-toggle-session")
            .assertIsSelected()
            .assertContentDescriptionContains("Show conversation", substring = true)
            .assertContentDescriptionContains("Needs you", substring = true)
        rule.onNodeWithTag("tasks-toggle-session-dot").assertIsDisplayed()

        // Selecting task-2 while session is folded does NOT fire onSessionShown until session is unfolded.
        val countBeforeSwitch = shownCallbacks.size
        rule.onNodeWithTag("core-task-row-task-2").performClick()
        rule.waitForIdle()
        assertEquals(countBeforeSwitch, shownCallbacks.size)
        rule.onNodeWithTag("tasks-toggle-session")
            .assertContentDescriptionContains("Unread", substring = true)
    }

    @Test
    fun noAgentTask_showsSubtasksAndEmptyHandoverStates() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val renderer = buildEmbeddedChatRenderer(mutableListOf())

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(1280.dp).height(800.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = {},
                            onOpenSession = {},
                            onBack = null,
                            initialSelectedTask = taskSubParent,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                            sessionRenderer = renderer,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Parent task with no direct Agent displays its subtasks in the right pane; tapping switches in place.
        rule.onNodeWithTag("tasks-session-empty-pane").assertIsDisplayed()
        rule.onNodeWithTag("tasks-session-subtask-sub-1").assertIsDisplayed().performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Capturing light and dark Robolectric viewport screenshots now.")
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        rule.onNodeWithText("Capturing light and dark Robolectric viewport screenshots now.").assertIsDisplayed()

        // Leaf task with no Agents and no subtasks displays empty state + Hand to agent button.
        rule.onNodeWithTag("core-task-row-task-empty").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("tasks-session-no-agent").assertIsDisplayed()
        rule.onNodeWithTag("tasks-session-hand-over").assertIsDisplayed()
    }

    @Test
    fun phone360dp_preservesSingleColumnFlowUnchanged() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val opened = mutableListOf<TaskAddress>()

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = { opened += it },
                            onOpenSession = {},
                            onBack = null,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-tasks-screen").assertIsDisplayed()
        rule.onNodeWithTag("core-tasks-wide-workspace").assertDoesNotExist()
        rule.onNodeWithTag("tasks-toggle-session").assertDoesNotExist()
        rule.onNodeWithTag("core-task-row-task-1").performClick()
        rule.waitForIdle()
        assertEquals(listOf(task1), opened)
    }

    @Test
    fun trilingualResources_existAndResolveNonBlankInEnZhJa() {
        val baseContext = ApplicationProvider.getApplicationContext<Context>()
        val resIds = listOf(
            R.string.agents_tasks_panes_show_session,
            R.string.agents_tasks_panes_hide_session,
            R.string.agents_tasks_panes_show_detail,
            R.string.agents_tasks_panes_hide_detail,
            R.string.agents_tasks_panes_toggle_with_status,
            R.string.agents_tasks_panes_session_label,
            R.string.agents_tasks_panes_subtasks,
            R.string.agents_tasks_panes_empty,
            R.string.agents_tasks_panes_empty_body,
            R.string.agents_tasks_panes_agent_show_here,
            R.string.agents_tasks_panes_showing_here,
            R.string.agents_tasks_panes_select_title,
            R.string.agents_tasks_panes_select_body,
        )
        val locales = listOf(Locale.ENGLISH, Locale.SIMPLIFIED_CHINESE, Locale.JAPANESE)
        val valuesByLocale = locales.associateWith { locale ->
            val config = Configuration(baseContext.resources.configuration).apply { setLocale(locale) }
            val localized = baseContext.createConfigurationContext(config)
            resIds.associateWith { id -> localized.getString(id).trim() }
        }
        for ((locale, map) in valuesByLocale) {
            for ((id, text) in map) {
                assertTrue("Blank string for $locale res $id", text.isNotEmpty())
            }
        }
        assertFalse(
            "zh-Hans should be localized, not identical to English",
            valuesByLocale.getValue(Locale.SIMPLIFIED_CHINESE)[R.string.agents_tasks_panes_show_session] ==
                valuesByLocale.getValue(Locale.ENGLISH)[R.string.agents_tasks_panes_show_session],
        )
        assertFalse(
            "ja should be localized, not identical to English",
            valuesByLocale.getValue(Locale.JAPANESE)[R.string.agents_tasks_panes_show_session] ==
                valuesByLocale.getValue(Locale.ENGLISH)[R.string.agents_tasks_panes_show_session],
        )
    }

    @Test
    fun eyebrowConsumesStatusBarInsetForSiblingSessionWithoutDoublePadding() {
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val renderer = buildEmbeddedChatRenderer(mutableListOf())
        var widthDp by mutableStateOf(900.dp)
        var rootView: android.view.View? = null

        rule.setContent {
            rootView = LocalView.current.rootView
            PersonaTheme(style = AppStyle.Glass, darkTheme = false) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(Modifier.width(widthDp).height(800.dp).background(PersonaTheme.palette.background)) {
                        CoreTasksWorkspace(
                            controller = controller,
                            access = CoreTasksAccess.ReadWrite,
                            canSearchRemote = false,
                            onOpenTaskSinglePane = {},
                            onOpenSession = {},
                            onBack = null,
                            initialSelectedTask = task1,
                            machines = machines,
                            sessions = sessions,
                            pendingInteractions = pendingInteractions,
                            todos = todos,
                            sessionRenderer = renderer,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("tasks-toggle-session").performClick()
        rule.waitForIdle()
        val statusBarPx = 48
        rule.runOnUiThread {
            val view = requireNotNull(rootView)
            ViewCompat.dispatchApplyWindowInsets(
                view,
                WindowInsetsCompat.Builder()
                    .setInsets(WindowInsetsCompat.Type.statusBars(), Insets.of(0, statusBarPx, 0, 0))
                    .build(),
            )
        }
        rule.waitForIdle()

        // 900dp with eyebrow: eyebrow absorbs statusBarsPadding once, sibling chat header does NOT add a second 48dp top gap.
        val eyebrowBounds = rule.onNodeWithTag("tasks-session-eyebrow").getUnclippedBoundsInRoot()
        val toggleWithEyebrow = rule.onNodeWithTag("tasks-toggle-detail").getUnclippedBoundsInRoot()
        val gapBelowEyebrow = (toggleWithEyebrow.top - eyebrowBounds.bottom).value
        assertTrue(
            "Eyebrow should include status bar height (>= 80dp), was ${eyebrowBounds.bottom.value}dp",
            eyebrowBounds.bottom.value >= 80f,
        )
        assertTrue(
            "Sibling chat header should not double-apply 48dp status bar padding (gap was ${gapBelowEyebrow}dp)",
            gapBelowEyebrow < 24f,
        )

        // Widening to 1280dp hides eyebrow; embedded chat header then clears the 48dp status bar itself.
        rule.runOnIdle { widthDp = 1280.dp }
        rule.waitForIdle()
        rule.onNodeWithTag("tasks-session-eyebrow").assertDoesNotExist()
        val toggleWithoutEyebrow = rule.onNodeWithTag("tasks-toggle-detail").getUnclippedBoundsInRoot()
        assertTrue(
            "Chat header without eyebrow should clear the 48dp status bar (top was ${toggleWithoutEyebrow.top.value}dp)",
            toggleWithoutEyebrow.top.value >= 48f,
        )
    }

    @Test
    fun renderMultiViewportLightAndDarkScreenshots() {
        val outDir = (System.getenv("PERSONA_TASKS_PANE_SHOTS_DIR") ?: System.getProperty("persona.tasksPaneShotsDir"))
            ?.takeIf(String::isNotBlank)
            ?.let(::File)
        val controller = CoreTasksController(managerId, buildApi(), canWrite = true)
        val renderer = buildEmbeddedChatRenderer(mutableListOf())

        var viewportWidth by mutableStateOf(1280.dp)
        var darkTheme by mutableStateOf(false)
        var scenarioKey by mutableStateOf("wide-light")
        var selectedInitial by mutableStateOf<TaskAddress?>(task1)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = darkTheme) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    Box(
                        Modifier
                            .width(viewportWidth)
                            .height(800.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("tasks-pane-shot-root"),
                    ) {
                        androidx.compose.runtime.key(scenarioKey) {
                            CoreTasksWorkspace(
                                controller = controller,
                                access = CoreTasksAccess.ReadWrite,
                                canSearchRemote = false,
                                onOpenTaskSinglePane = {},
                                onOpenSession = {},
                                onBack = null,
                                initialSelectedTask = selectedInitial,
                                machines = machines,
                                sessions = sessions,
                                pendingInteractions = pendingInteractions,
                                todos = todos,
                                sessionRenderer = renderer,
                            )
                        }
                    }
                }
            }
        }

        fun capture(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("tasks-pane-shot-root").captureToImage().asAndroidBitmap()
            assertTrue("Captured bitmap should be non-empty for $name", bmp.width > 0 && bmp.height > 0)
            if (outDir != null) {
                outDir.mkdirs()
                File(outDir, "$name.png").outputStream().use { out ->
                    bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
                }
            }
        }

        for (dark in listOf(false, true)) {
            val suffix = if (dark) "dark" else "light"

            // 1. Wide 1280dp 3-column (with linked Agent Showing tag visible after scroll).
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 1280.dp
                selectedInitial = task1
                scenarioKey = "wide-$suffix"
            }
            rule.waitForIdle()
            rule.onNodeWithTag("core-task-detail-screen").performScrollToNode(hasTestTag("core-detail-agent-row-macbook-sess-needs"))
            capture("wide_1280_$suffix")

            // 2. Medium 900dp starts with detail and opens the session on request.
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 900.dp
                selectedInitial = task1
                scenarioKey = "medium-$suffix"
            }
            capture("medium_900_$suffix")
            rule.onNodeWithTag("tasks-toggle-session").performClick()
            capture("medium_session_900_$suffix")

            // 3. Folded session state (detail header chat toggle with NeedsYou status dot).
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 1280.dp
                selectedInitial = task1
                scenarioKey = "folded-$suffix"
            }
            rule.waitForIdle()
            rule.onNodeWithTag("tasks-toggle-session").performClick()
            capture("folded_session_dot_$suffix")

            // 4. No-agent task with subtasks in right pane.
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 1280.dp
                selectedInitial = taskSubParent
                scenarioKey = "subtasks-$suffix"
            }
            capture("no_agent_subtasks_$suffix")

            // 5. No-agent leaf task with empty state + Hand to agent button.
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 1280.dp
                selectedInitial = taskLeafEmpty
                scenarioKey = "empty-$suffix"
            }
            capture("no_agent_empty_$suffix")

            // 6. Phone 360dp single-column flow.
            rule.runOnIdle {
                darkTheme = dark
                viewportWidth = 360.dp
                selectedInitial = null
                scenarioKey = "phone-$suffix"
            }
            capture("phone_360_$suffix")
        }
    }
}

private class FakeCoreTasksPaneApi(
    private val summaries: List<TaskSummary>,
    private val details: Map<TaskID, CoreTaskDetail>,
) : CoreTasksApi {
    private val validators = CoreTaskValidators(etag = "etag-1", revision = TaskRevision("rev-1"))

    override suspend fun list(
        manager: TaskManagerID,
        query: CoreTaskQuery,
        cursor: TaskPageCursor?,
        ifNoneMatch: String?,
    ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
        value = TaskList(
            tasks = summaries,
            counts = TaskListCounts(open = summaries.size, closed = 0, needsYou = 1),
            nextCursor = null,
        ),
        validators = validators,
    )

    override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?) =
        ConditionalTaskRead.Updated(TaskRevision("rev-1"), validators)

    override suspend fun detail(address: TaskAddress): CoreTaskDetail =
        details[address.id] ?: error("Unknown task ${address.id.raw}")

    override suspend fun timeline(address: TaskAddress) =
        CoreTaskTimeline(id = address.id, manager = address.manager, events = emptyList())

    override suspend fun image(address: TaskAddress, imageId: String) = ByteArray(0)
    override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String) =
        throw UnsupportedOperationException()

    override suspend fun patch(address: TaskAddress, input: CoreTaskPatch) =
        CoreTaskWrite(
            CoreTaskWritten(
                id = address.id,
                manager = address.manager,
                title = TaskTitle(input.title ?: "Updated"),
                notes = input.notes.orEmpty(),
                createdAt = "2026-12-10T07:00:00Z",
                updatedAt = "2026-12-10T09:00:00Z",
                quiet = false,
            ),
        )

    override suspend fun delete(address: TaskAddress) = Unit
    override suspend fun setSeen(address: TaskAddress, seen: Boolean) = throw UnsupportedOperationException()
    override suspend fun setQuiet(address: TaskAddress, quiet: Boolean) = throw UnsupportedOperationException()
    override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance =
        throw UnsupportedOperationException()

    override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
        throw UnsupportedOperationException()

    override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
        throw UnsupportedOperationException()

    override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = emptyList()
    override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate =
        throw UnsupportedOperationException()

    override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
    override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
}
