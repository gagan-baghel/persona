package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.onNodeWithContentDescription
import kotlinx.coroutines.flow.MutableStateFlow
import persona.feature.agents.agentPlacement
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction.*
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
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
import persona.core.contracts.api.PersonalTodoCalendar
import persona.core.contracts.api.PersonalTodoCalendarQuery
import persona.core.contracts.api.PersonalTodoCreate
import persona.core.contracts.api.PersonalTodoHandoffInput
import persona.core.contracts.api.PersonalTodoHandoffOffers
import persona.core.contracts.api.PersonalTodoHandoffReceipt
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodoPatch
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.api.PersonalTodoSession
import persona.core.contracts.api.PersonalTodoStep
import persona.core.contracts.api.PersonalTodoStepID
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.generated.CoreTaskIdle
import persona.core.contracts.generated.CoreTaskIdleReason
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.CoreTaskPrerequisite
import persona.core.contracts.generated.CoreTaskWait
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TaskWaitKind
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoBoardDueGroup
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoDecisionOptionID
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h840dp-xhdpi")
class TasksKernelScreensTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")

    private fun sampleCoreTasks(): List<TaskSummary> = listOf(
        TaskSummary(
            id = TaskID("task-1"),
            manager = managerId,
            title = TaskTitle("Ship Android Core Tasks UI"),
            phase = CoreTaskPhase.NeedsYou,
            updatedAt = "2026-12-09T09:30:00Z",
            wait = CoreTaskWait(
                kind = TaskWaitKind.Dependency,
                blockedBy = listOf(
                    CoreTaskPrerequisite(id = TaskID("task-raw-id-999"), title = "Finish API migration"),
                ),
            ),
        ),
        TaskSummary(
            id = TaskID("task-2"),
            manager = managerId,
            title = TaskTitle("Audit cross-client tracking matrix"),
            phase = CoreTaskPhase.Working,
            updatedAt = "2026-12-09T09:15:00Z",
        ),
        TaskSummary(
            id = TaskID("task-3"),
            manager = managerId,
            title = TaskTitle("Verify production health checks"),
            phase = CoreTaskPhase.Idle,
            updatedAt = "2026-12-09T08:45:00Z",
            idle = CoreTaskIdle(reason = CoreTaskIdleReason.Queued),
        ),
    )

    private fun sampleCoreDetail(): CoreTaskDetail = CoreTaskDetail(
        task = CoreTaskDetailRow(
            summary = sampleCoreTasks().first(),
            content = CoreTaskContent(
                notes = "Align Android Compose screens with Web, iOS, and Harmony task contracts.",
                createdAt = "2026-12-08T14:00:00Z",
                quiet = false,
                stage = "develop",
                ask = TodoAsk(
                    askedAt = "2026-12-09T09:20:00Z",
                    headline = "Approve navigation split rollout?",
                    detail = "Core Tasks becomes the default view without a legacy fallback.",
                    options = listOf(
                        TodoDecisionOption(id = TodoDecisionOptionID("approve"), label = "Ship now"),
                        TodoDecisionOption(id = TodoDecisionOptionID("hold"), label = "Hold"),
                    ),
                ),
            ),
        ),
        criteria = listOf(
            CoreTaskDetail.Criterion(
                criterion = "Blockers show task titles instead of raw IDs",
                state = CoreTaskDetail.Criterion.State.Met,
                evidence = "Verified in detail view",
            ),
        ),
        rounds = emptyList(),
        decisions = emptyList(),
        gates = listOf(
            CoreTaskGate(
                id = TodoBlockerID("gate-task"),
                kind = CoreTaskGate.Kind.TaskDone,
                target = "task-raw-id-999",
                targetTitle = "Finish API migration",
                targetStatus = CoreTaskGate.TargetStatus.Open,
                state = CoreTaskGate.State.Active,
            ),
            CoreTaskGate(
                id = TodoBlockerID("gate-deleted"),
                kind = CoreTaskGate.Kind.TaskDone,
                target = "task-deleted-id-777",
                targetTitle = null,
                state = CoreTaskGate.State.Active,
            ),
            CoreTaskGate(
                id = TodoBlockerID("gate-pr"),
                kind = CoreTaskGate.Kind.PullRequestMerged,
                target = "https://github.com/nwverse/persona/pull/27218",
                state = CoreTaskGate.State.Active,
            ),
            CoreTaskGate(
                id = TodoBlockerID("gate-manual"),
                kind = CoreTaskGate.Kind.Manual,
                target = "Wait for QA sign-off",
                state = CoreTaskGate.State.Active,
            ),
        ),
        blocks = listOf(
            CoreTaskPrerequisite(
                id = TaskID("task-dep-raw-888"),
                title = "Publish Android release notes",
            ),
        ),
    )

    private fun sampleTimeline(): CoreTaskTimeline = CoreTaskTimeline(
        id = TaskID("task-1"),
        manager = managerId,
        events = listOf(
            CoreTaskTimeline.Event(kind = CoreTaskTimeline.Kind.Created, at = "2026-12-08T14:00:00Z"),
            CoreTaskTimeline.Event(kind = CoreTaskTimeline.Kind.Started, at = "2026-12-08T14:15:00Z"),
            CoreTaskTimeline.Event(kind = CoreTaskTimeline.Kind.Delivered, at = "2026-12-09T09:10:00Z"),
        ),
    )

    private fun samplePersonalTodos(): PersonalTodoPage {
        val overdue = PersonalTodoItem(
            id = TodoID("pt-1"),
            title = "Renew driver license",
            notes = "Bring proof of address and old card.",
            createdAt = "2026-12-01T08:00:00Z",
            updatedAt = "2026-12-08T10:00:00Z",
            dueDate = "2026-12-08",
            priority = PersonalTodoPriority.High,
            section = "Errands",
            checklist = listOf(
                PersonalTodoStep(PersonalTodoStepID("s-1"), "Print address statement", done = true),
                PersonalTodoStep(PersonalTodoStepID("s-2"), "Book DMV appointment", done = false),
            ),
            linkedTasks = listOf(
                PersonalTodoItem.LinkedTask(
                    id = TaskID("task-1"),
                    title = TaskTitle("Ship Android Core Tasks UI"),
                    phase = CoreTaskPhase.Working,
                ),
            ),
        )
        val today = PersonalTodoItem(
            id = TodoID("pt-2"),
            title = "Review quarterly dentist insurance",
            createdAt = "2026-12-02T09:00:00Z",
            updatedAt = "2026-12-09T08:00:00Z",
            dueDate = "2026-12-09",
        )
        val unscheduled = PersonalTodoItem(
            id = TodoID("pt-3"),
            title = "Organize travel adapters",
            createdAt = "2026-12-03T09:00:00Z",
            updatedAt = "2026-12-09T07:00:00Z",
        )
        val someday = PersonalTodoItem(
            id = TodoID("pt-4"),
            title = "Plan autumn Kyoto trip",
            createdAt = "2026-12-03T09:00:00Z",
            updatedAt = "2026-12-04T07:00:00Z",
            somedayUntil = "2027-02-01T00:00:00Z",
        )
        return PersonalTodoPage(
            items = listOf(overdue, today, unscheduled, someday),
            due = TodoBoardDue(
                groups = listOf(
                    TodoBoardDueGroup(key = TodoBoardDueKey.Overdue, todoIds = listOf(TodoID("pt-1")), totalCount = 1),
                    TodoBoardDueGroup(key = TodoBoardDueKey.DueToday, todoIds = listOf(TodoID("pt-2")), totalCount = 1),
                ),
            ),
        )
    }

    private fun sampleCalendar(): PersonalTodoCalendar = PersonalTodoCalendar(
        timeZone = "UTC",
        entries = listOf(
            PersonalTodoCalendar.Entry(
                id = TodoID("pt-1"),
                title = "Renew driver license",
                day = "2026-12-08",
                allDay = true,
                done = false,
                reminding = true,
            ),
            PersonalTodoCalendar.Entry(
                id = TodoID("pt-2"),
                title = "Review quarterly dentist insurance",
                day = "2026-12-09",
                dueAt = "2026-12-09T14:00:00Z",
                allDay = false,
                done = false,
                reminding = false,
            ),
        ),
    )

    @Test
    fun coreTasksListShowsBlockingTitleAndSupportsCursorPaginationAndReadOnly() {
        val api = FakeCoreTasksApi(
            pages = mapOf(
                null to TaskList(
                    tasks = sampleCoreTasks(),
                    counts = TaskListCounts(open = 4, closed = 2, needsYou = 1),
                    nextCursor = TaskPageCursor("cursor-page-2"),
                ),
                "cursor-page-2" to TaskList(
                    tasks = listOf(
                        TaskSummary(
                            id = TaskID("task-4"),
                            manager = managerId,
                            title = TaskTitle("Archive obsolete migration notes"),
                            phase = CoreTaskPhase.Working,
                            updatedAt = "2026-12-08T18:00:00Z",
                        ),
                    ),
                    counts = TaskListCounts(open = 4, closed = 2, needsYou = 1),
                    nextCursor = null,
                ),
            ),
            detail = sampleCoreDetail(),
            timeline = sampleTimeline(),
        )
        val controller = CoreTasksController(managerId, api)
        var access by mutableStateOf(CoreTasksAccess.ReadWrite)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTasksScreen(
                    controller = controller,
                    access = access,
                    canSearchRemote = true,
                    onOpenTask = {},
                    onBack = {},
                    onOpenPersonalTodos = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Ship Android Core Tasks UI").assertIsDisplayed()
        rule.onNodeWithText("Blocked by Finish API migration").assertIsDisplayed()
        rule.onAllNodesWithText("task-raw-id-999", substring = true).assertCountEquals(0)
        rule.onNodeWithTag("core-tasks-add").assertIsDisplayed()

        // Cursor pagination loads page 2.
        rule.onNodeWithTag("core-tasks-load-more").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Archive obsolete migration notes").assertIsDisplayed()

        // Switching to ReadOnly shows banner and forbids writes.
        rule.runOnIdle { access = CoreTasksAccess.ReadOnly }
        rule.waitForIdle()
        rule.onNodeWithTag("core-tasks-readonly-banner").assertIsDisplayed()
        assertFalse(controller.canWrite)
    }

    @Test
    fun coreTasksControllerRefusesBlindWritesWhenReadOnly() = runTest {
        val api = FakeCoreTasksApi(
            pages = emptyMap(),
            detail = sampleCoreDetail(),
            timeline = sampleTimeline(),
        )
        val controller = CoreTasksController(managerId, api, canWrite = false)
        val result = controller.createTask("Should not post", "", "op-1")
        assertTrue(result.isFailure)
        assertEquals(0, api.createCalls)
    }

    @Test
    fun coreTaskDetailRendersBlockersByTitleNeverRawIdsAndExecutesActions() {
        val api = FakeCoreTasksApi(
            pages = mapOf(null to TaskList(tasks = sampleCoreTasks(), counts = TaskListCounts(3, 0, 1))),
            detail = sampleCoreDetail(),
            timeline = sampleTimeline(),
        )
        val controller = CoreTasksController(managerId, api, canWrite = true)
        val address = TaskAddress(managerId, TaskID("task-1"))

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollAction())
        // Trigger done-check at the top of the detail page.
        rule.onNodeWithTag("core-detail-done-check").performClick()
        rule.waitForIdle()
        assertEquals(1, api.doneCheckCalls)
        list.performScrollToNode(hasTestTag("core-detail-done-check-card"))
        rule.onNodeWithTag("core-detail-done-check-card").assertIsDisplayed()

        // Assert blockers and dependents display titles (never raw IDs).
        list.performScrollToNode(hasText("Finish API migration"))
        rule.onNodeWithText("Finish API migration").assertIsDisplayed()
        list.performScrollToNode(hasText("Deleted task"))
        rule.onNodeWithText("Deleted task").assertIsDisplayed()
        list.performScrollToNode(hasText("nwverse/persona#27218"))
        rule.onNodeWithText("nwverse/persona#27218").assertIsDisplayed()
        list.performScrollToNode(hasText("Wait for QA sign-off"))
        rule.onNodeWithText("Wait for QA sign-off").assertIsDisplayed()

        // Mark manual blocker done while it is scrolled into view (and verify only manual_wait offers Mark as done).
        rule.onNodeWithTag("core-detail-blocker-satisfy-gate-manual").assertIsDisplayed()
        rule.onNodeWithText("Mark as done").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-blocker-satisfy-gate-task").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-blocker-satisfy-gate-pr").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-blocker-satisfy-gate-manual").performClick()
        rule.waitForIdle()
        assertEquals(listOf("gate-manual"), api.satisfiedGates)

        // Dependent tasks and timeline further down.
        list.performScrollToNode(hasText("Publish Android release notes"))
        rule.onNodeWithText("Publish Android release notes").assertIsDisplayed()
        rule.onAllNodesWithText("task-raw-id-999", substring = true).assertCountEquals(0)
        rule.onAllNodesWithText("task-deleted-id-777", substring = true).assertCountEquals(0)
        rule.onAllNodesWithText("task-dep-raw-888", substring = true).assertCountEquals(0)

        list.performScrollToNode(hasTestTag("core-detail-timeline-header"))
        rule.onNodeWithTag("core-detail-timeline-header").assertIsDisplayed()
    }

    @Test
    fun personalTodosSupportsDueBucketsCalendarChecklistDelegateAndHandoff() {
        val api = FakePersonalTodosApi(samplePersonalTodos(), sampleCalendar())
        val controller = PersonalTodosController(managerId, api, canDelegateToCore = true)
        var delegatedTarget: TaskAddress? = null
        var openedSession: String? = null
        var showDetail by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                if (!showDetail) {
                    PersonalTodosScreen(
                        controller = controller,
                        canDelegateToCore = true,
                        onOpenTodo = { showDetail = true },
                        onOpenCoreTasks = {},
                        onOpenCoreTask = { delegatedTarget = it },
                        onOpenSession = { openedSession = it.sessionId },
                        onBack = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                } else {
                    PersonalTodoDetailScreen(
                        todoId = TodoID("pt-1"),
                        controller = controller,
                        canDelegateToCore = true,
                        onBack = { showDetail = false },
                        onOpenCoreTask = { delegatedTarget = it },
                        onOpenSession = { openedSession = it.sessionId },
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Overdue").assertIsDisplayed()
        rule.onNodeWithText("Renew driver license").assertIsDisplayed()
        rule.onNodeWithText("Due today").assertIsDisplayed()

        // Switch to Calendar view and confirm calendar entries load.
        rule.onNodeWithText("Calendar").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("personal-calendar-entry-pt-1").assertIsDisplayed()
        assertTrue(api.calendarQueries.isNotEmpty())

        // Open detail, toggle checklist step, delegate, and hand off to AI.
        rule.onNodeWithTag("personal-calendar-entry-pt-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("personal-todo-detail-screen").assertIsDisplayed()
        rule.onNodeWithTag("personal-detail-step-s-2").performScrollTo().performClick()
        rule.waitForIdle()
        assertTrue(api.patchCalls > 0)

        rule.onNodeWithTag("personal-detail-delegate").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(TaskAddress(managerId, TaskID("delegated-1")), delegatedTarget)

        rule.onNodeWithTag("personal-detail-handoff").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNode(hasSetTextAction()).performTextInput("Please prepare the form")
        rule.onNodeWithTag("personal-handoff-send").performClick()
        rule.waitForIdle()
        assertEquals("main-session", openedSession)
        assertEquals(1, api.handoffInputs.size)
    }

    @Test
    fun workspaceNeedsBothARouteAndAnExplicitPlacement() {
        val api = FakeCoreTasksApi(emptyMap(), sampleCoreDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api)
        var available by mutableStateOf(true)
        var opened = 0
        val placement = MutableStateFlow(UIPlacementEditorState())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalUIPlacementState provides placement) {
                    CoreTasksScreen(controller, CoreTasksAccess.ReadWrite, canSearchRemote = false,
                        onOpenTask = {}, onBack = {}, onOpenTaskWorkspace = if (available) ({ opened++ }) else null)
                }
            }
        }
        rule.onNodeWithTag("core-tasks-open-workspace").assertDoesNotExist()
        rule.onNodeWithTag("core-tasks-search").assertExists()
        rule.runOnIdle { placement.value = agentPlacement(TaskWorkspace) }
        rule.onNodeWithTag("core-tasks-open-workspace").performClick()
        assertEquals(1, opened)
        rule.runOnIdle { available = false }
        rule.onNodeWithTag("core-tasks-open-workspace").assertDoesNotExist()
        rule.runOnIdle {
            available = true
            placement.value = agentPlacement(TaskWorkspace, UIPlacementVisibility.More)
        }
        // Both visible choices share the single host row.
        rule.onNodeWithTag("core-tasks-open-workspace").performClick()
        assertEquals(2, opened)
    }

    @Test
    fun optionalDetailActionsMoveOrHideWhileBackAndConfirmationStayAvailable() {
        val api = FakeCoreTasksApi(emptyMap(), sampleCoreDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)
        val address = TaskAddress(managerId, TaskID("task-1"))
        val placement = MutableStateFlow(UIPlacementEditorState())
        val region = SecondaryPlacementRegion.TaskDetail
        val native = UIPlacementBucket(UIPlacementScope("global"), region.region.id, entries = region.actions.map { action ->
            UIPlacementEntry(action.id, UIPlacementBinding(hosts = listOf("android")), action.defaultVisibility)
        })
        var wentBack = false
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalUIPlacementState provides placement) {
                    CoreTaskDetailScreen(address, controller, canWrite = true, onBack = { wentBack = true },
                        onOpenTask = {}, onOpenSession = {})
                }
            }
        }
        rule.onNodeWithTag("core-detail-done-check").assertIsDisplayed()
        val changes = UIPlacementBucket(UIPlacementScope("android:compact"), region.region.id, entries = listOf(
            UIPlacementEntry(TaskDoneCheck.id, visibility = UIPlacementVisibility.More),
            UIPlacementEntry(TaskQuiet.id, visibility = UIPlacementVisibility.Hidden),
            UIPlacementEntry(TaskDelete.id, visibility = UIPlacementVisibility.Pinned),
        ))
        rule.runOnIdle {
            placement.value = UIPlacementEditorState(
                UIPlacementSnapshot(UIPlacementLayout(baseline = listOf(native), overrides = listOf(changes)),
                    UIPlacementRecommendation("task-layout", listOf(native))),
                UIPlacementAccess.Ready,
            )
        }
        rule.onNodeWithTag("core-detail-done-check").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-menu").performClick()
        rule.onNodeWithText("Mute notifications").assertDoesNotExist()
        rule.onNodeWithText("Check completion").performClick()
        assertEquals(1, api.doneCheckCalls)
        rule.onNodeWithText("Delete task").performClick()
        rule.onNodeWithText("This permanently removes the task and its blockers.").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.onNodeWithTag("core-detail-toggle-done").assertIsDisplayed()
        rule.onNodeWithContentDescription("Back").performClick()
        assertTrue(wentBack)
    }

    @Test
    fun upgradeNoticeAndCapabilityUnknownScreensAreReadOnly() {
        var mode by mutableStateOf(TasksKernelMode.UpgradeRequired)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                when (mode) {
                    TasksKernelMode.UpgradeRequired -> TasksUpgradeNoticeScreen(onBack = {})
                    else -> TasksCapabilityUnknownScreen(onBack = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("tasks-kernel-upgrade-required").assertIsDisplayed()
        rule.onNodeWithText("Update assistant to use Tasks").assertIsDisplayed()

        rule.runOnIdle { mode = TasksKernelMode.CapabilityUnknown }
        rule.waitForIdle()
        rule.onNodeWithTag("tasks-kernel-capability-unknown").assertIsDisplayed()
        rule.onNodeWithText("Checking assistant capabilities…").assertIsDisplayed()
    }

    @Test
    fun captureLightAndDarkScreenshotsWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_TASKS_KERNEL_SHOTS")
            ?: System.getProperty("persona.tasksKernel.shots"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).also { it.mkdirs() }
        val coreApi = FakeCoreTasksApi(
            pages = mapOf(
                null to TaskList(
                    tasks = sampleCoreTasks(),
                    counts = TaskListCounts(open = 3, closed = 2, needsYou = 1),
                ),
            ),
            detail = sampleCoreDetail(),
            timeline = sampleTimeline(),
        )
        val personalApi = FakePersonalTodosApi(samplePersonalTodos(), sampleCalendar())
        val coreController = CoreTasksController(managerId, coreApi, canWrite = true)
        val personalController = PersonalTodosController(managerId, personalApi, canDelegateToCore = true)

        var style by mutableStateOf(AppStyle.Glass)
        var screen by mutableStateOf("core-list")
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                when (screen) {
                    "core-list" -> CoreTasksScreen(
                        controller = coreController,
                        access = CoreTasksAccess.ReadWrite,
                        canSearchRemote = true,
                        onOpenTask = {},
                        onBack = null,
                        onOpenPersonalTodos = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                    "core-detail" -> CoreTaskDetailScreen(
                        address = TaskAddress(managerId, TaskID("task-1")),
                        controller = coreController,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                    else -> PersonalTodosScreen(
                        controller = personalController,
                        canDelegateToCore = true,
                        onOpenTodo = {},
                        onOpenCoreTasks = {},
                        onOpenCoreTask = {},
                        onOpenSession = {},
                        onBack = null,
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }

        for (target in listOf("core-list", "core-detail", "personal-list")) for (currentStyle in AppStyle.entries) {
            for (isDark in listOf(false, true)) {
                rule.runOnIdle {
                    style = currentStyle
                    screen = target
                    dark = isDark
                }
                rule.waitForIdle()
                val bitmap = rule.onRoot().captureToImage().asAndroidBitmap()
                val suffix = if (isDark) "dark" else "light"
                File(outDir, "$target-${currentStyle.name.lowercase()}-$suffix.png").outputStream().use { stream ->
                    assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, stream))
                }
            }
        }
    }
}

private class FakeCoreTasksApi(
    private val pages: Map<String?, TaskList>,
    private var detail: CoreTaskDetail,
    private val timeline: CoreTaskTimeline,
) : CoreTasksApi {
    var createCalls = 0
    var doneCheckCalls = 0
    val satisfiedGates = mutableListOf<String>()

    private fun written(manager: TaskManagerID, id: TaskID, title: String) = CoreTaskWrite(
        task = CoreTaskWritten(
            id = id,
            manager = manager,
            title = TaskTitle(title),
            notes = "",
            createdAt = "2026-12-09T10:00:00Z",
            updatedAt = "2026-12-09T10:00:00Z",
            quiet = false,
        ),
    )

    override suspend fun list(
        manager: TaskManagerID,
        query: CoreTaskQuery,
        cursor: TaskPageCursor?,
        ifNoneMatch: String?,
    ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
        value = pages[cursor?.raw] ?: TaskList(emptyList(), TaskListCounts(0, 0, 0)),
        validators = CoreTaskValidators(etag = "etag-1", revision = TaskRevision("rev-1")),
    )

    override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?): ConditionalTaskRead<TaskRevision> =
        ConditionalTaskRead.Updated(TaskRevision("rev-1"), CoreTaskValidators(null, TaskRevision("rev-1")))

    override suspend fun detail(address: TaskAddress): CoreTaskDetail = detail

    override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = timeline

    override suspend fun image(address: TaskAddress, imageId: String): ByteArray = ByteArray(0)

    override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite {
        createCalls++
        return written(manager, TaskID("created-$createCalls"), input.title)
    }

    override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite =
        written(address.manager, address.id, input.title ?: detail.task.summary.title.raw)

    override suspend fun delete(address: TaskAddress) = Unit

    override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite =
        written(address.manager, address.id, detail.task.summary.title.raw)

    override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite =
        written(address.manager, address.id, detail.task.summary.title.raw)

    override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance =
        CoreTaskAcceptance(ok = true)

    override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck {
        doneCheckCalls++
        return CoreTaskDoneCheck(
            verdict = CoreTaskDoneCheck.Verdict.Done,
            reason = "All done criteria are verified.",
            wouldClose = true,
            skip = "",
            replies = 0,
            applied = apply,
        )
    }

    override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
        Todo(id = address.id.raw, title = detail.task.summary.title.raw)

    override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = detail.gates

    override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate =
        CoreTaskGate(
            id = TodoBlockerID("gate-new"),
            kind = CoreTaskGate.Kind.Manual,
            target = "Added",
            state = CoreTaskGate.State.Active,
        )

    override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) {
        satisfiedGates.add(blockerId.raw)
    }

    override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
}

private class FakePersonalTodosApi(
    private var page: PersonalTodoPage,
    private val calendarData: PersonalTodoCalendar,
) : PersonalTodosApi {
    var patchCalls = 0
    val calendarQueries = mutableListOf<PersonalTodoCalendarQuery>()
    val handoffInputs = mutableListOf<PersonalTodoHandoffInput>()

    override suspend fun list(manager: TaskManagerID): PersonalTodoPage = page

    override suspend fun detail(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        page.items.first { it.id == id }

    override suspend fun create(manager: TaskManagerID, input: PersonalTodoCreate): PersonalTodoItem {
        val created = PersonalTodoItem(
            id = TodoID("pt-new"),
            title = input.title,
            notes = input.notes.orEmpty(),
            createdAt = "2026-12-09T10:00:00Z",
            updatedAt = "2026-12-09T10:00:00Z",
        )
        page = page.copy(items = listOf(created) + page.items)
        return created
    }

    override suspend fun patch(manager: TaskManagerID, id: TodoID, input: PersonalTodoPatch): PersonalTodoItem {
        patchCalls++
        val existing = detail(manager, id)
        val updated = existing.copy(
            title = input.title ?: existing.title,
            notes = input.notes ?: existing.notes,
            doneAt = when (input.done) {
                true -> "2026-12-09T11:00:00Z"
                false -> null
                null -> existing.doneAt
            },
            checklist = input.plan.checklist ?: existing.checklist,
        )
        page = page.copy(items = page.items.map { if (it.id == id) updated else it })
        return updated
    }

    override suspend fun delete(manager: TaskManagerID, id: TodoID) {
        page = page.copy(items = page.items.filterNot { it.id == id })
    }

    override suspend fun markSomeday(manager: TaskManagerID, id: TodoID, until: String?): PersonalTodoItem =
        detail(manager, id).copy(somedayUntil = until ?: "2027-01-01T00:00:00Z")

    override suspend fun clearSomeday(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        detail(manager, id).copy(somedayUntil = null)

    override suspend fun restore(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        detail(manager, id).copy(doneAt = null, somedayUntil = null)

    override suspend fun calendar(manager: TaskManagerID, query: PersonalTodoCalendarQuery): PersonalTodoCalendar {
        calendarQueries.add(query)
        return calendarData
    }

    override suspend fun delegate(manager: TaskManagerID, id: TodoID): TaskAddress =
        TaskAddress(manager, TaskID("delegated-1"))

    override suspend fun handoffOffers(
        manager: TaskManagerID,
        id: TodoID,
        allConversations: Boolean,
    ): PersonalTodoHandoffOffers = PersonalTodoHandoffOffers(
        main = PersonalTodoSession(MachineID("hub"), SessionID("main-session")),
        presets = listOf(PersonalTodoHandoffOffers.Preset("p1", "Handle this", "")),
        more = 0,
    )

    override suspend fun handoff(
        manager: TaskManagerID,
        id: TodoID,
        input: PersonalTodoHandoffInput,
    ): PersonalTodoHandoffReceipt {
        handoffInputs.add(input)
        return PersonalTodoHandoffReceipt(
            item = detail(manager, id),
            session = PersonalTodoSession(MachineID("hub"), SessionID("main-session")),
            reused = false,
        )
    }
}
