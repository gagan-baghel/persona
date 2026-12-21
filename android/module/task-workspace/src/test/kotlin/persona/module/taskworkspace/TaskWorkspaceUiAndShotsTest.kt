package persona.module.taskworkspace

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.generated.ConversationID
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBoardCounts
import persona.core.contracts.generated.TodoBoardDirectionCounts
import persona.core.contracts.generated.TodoBoardDirectionGroup
import persona.core.contracts.generated.TodoBoardEntry
import persona.core.contracts.generated.TodoBoardProjectCounts
import persona.core.contracts.generated.TodoBoardProjectGroup
import persona.core.contracts.generated.TodoBoardProjection
import persona.core.contracts.generated.TodoBoardRepository
import persona.core.contracts.generated.TodoBoardSectionKey
import persona.core.contracts.generated.TodoBoardStatusGroup
import persona.core.contracts.generated.TodoChildSummary
import persona.core.contracts.generated.TodoDecisionAsk
import persona.core.contracts.generated.TodoDecisionCauseKind
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoID
import persona.core.contracts.generated.TodoRepositoryID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme
import java.io.File

/**
 * Robolectric + Compose 360dp UI tests and visual screenshot captures for `:module:task-workspace`
 * across light/dark, Glass/Brief/Board styles, and en/zh/ja locales.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class TaskWorkspaceUiAndShotsTest {
    @get:Rule
    val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File =
        File(System.getProperty("persona.shots") ?: "build/task-workspace-shots").also { it.mkdirs() }

    private fun sampleState(
        tab: WorkspaceTab = WorkspaceTab.Board,
        grouping: WorkspaceGrouping = WorkspaceGrouping.Direction,
        selectedDecisionIds: Set<String> = emptySet(),
        conflict: String? = null,
        emptyGovernance: Boolean = false,
        historyExpanded: Boolean = false,
    ): TaskWorkspaceUiState {
        val board = TodoBoardProjection(
            statusGroups = listOf(
                TodoBoardStatusGroup(
                    key = TodoBoardSectionKey.NeedsYou,
                    totalCount = 1,
                    visibleCount = 1,
                    entries = listOf(
                        TodoBoardEntry(
                            todoId = TodoID("t_decision"),
                            partOf = TodoID("t_epic"),
                            parentTitle = "Android Task Workspace module",
                        ),
                    ),
                ),
                TodoBoardStatusGroup(
                    key = TodoBoardSectionKey.InProgress,
                    totalCount = 2,
                    visibleCount = 2,
                    entries = listOf(
                        TodoBoardEntry(
                            todoId = TodoID("t_epic"),
                            childSummary = TodoChildSummary(total = 4, open = 1, needsYou = 1, working = 1, done = 2),
                        ),
                        TodoBoardEntry(todoId = TodoID("t_triage")),
                    ),
                ),
            ),
            directionGroups = listOf(
                TodoBoardDirectionGroup(
                    directionId = ConversationID("dir_mobile"),
                    label = "Mobile Clients",
                    counts = TodoBoardDirectionCounts(needsYou = 1, inProgress = 1, done = 2, total = 4),
                    todoIds = listOf(TodoID("t_epic"), TodoID("t_decision")),
                ),
                TodoBoardDirectionGroup(
                    directionId = ConversationID(""),
                    label = "",
                    counts = TodoBoardDirectionCounts(inProgress = 1, total = 1),
                    todoIds = listOf(TodoID("t_triage")),
                ),
            ),
            projectGroups = listOf(
                TodoBoardProjectGroup(
                    key = "proj_android",
                    directionId = ConversationID("dir_mobile"),
                    project = "persona",
                    label = "Persona Android",
                    repositories = listOf(TodoBoardRepository(TodoRepositoryID("repo_persona"), "nwverse/persona")),
                    todoIds = listOf(TodoID("t_epic"), TodoID("t_decision")),
                    counts = TodoBoardProjectCounts(total = 2, open = 2, needsYou = 1),
                ),
            ),
            counts = TodoBoardCounts(needsYou = 1, inProgress = 2, done = 2, cancelled = 1, openTotal = 3),
        )
        val summaries = mapOf(
            "t_epic" to TaskSummary(
                TaskID("t_epic"), TaskManagerID("assistant"), TaskTitle("Android Task Workspace module"),
                CoreTaskPhase.Working, "2026-12-15T08:00:00Z",
            ),
            "t_decision" to TaskSummary(
                TaskID("t_decision"), TaskManagerID("assistant"), TaskTitle("Approve merge strategy for PR #412"),
                CoreTaskPhase.NeedsYou, "2026-12-15T08:05:00Z",
            ),
            "t_triage" to TaskSummary(
                TaskID("t_triage"), TaskManagerID("assistant"), TaskTitle("Audit stale background tasks"),
                CoreTaskPhase.Working, "2026-12-15T07:50:00Z",
            ),
        )
        val decisions = WorkspaceDecisionGroups(
            groups = listOf(
                WorkspaceDecisionGroup(
                    key = "pr_412",
                    causeKind = TodoDecisionCauseKind.SharedPr,
                    label = "Pull Request #412",
                    count = 2,
                    items = listOf(
                        WorkspacePendingDecision(
                            taskId = "t_decision",
                            askId = "ask_1",
                            askedAt = "2026-12-15T08:05:00Z",
                            ask = TodoDecisionAsk(
                                verdict = "approve",
                                headline = "Ready to squash-merge after CI passes?",
                                options = listOf(
                                    TodoDecisionOption(label = "Approve"),
                                    TodoDecisionOption(label = "Hold"),
                                ),
                            ),
                        ),
                        WorkspacePendingDecision(
                            taskId = "t_epic",
                            askId = "ask_2",
                            askedAt = "2026-12-15T08:06:00Z",
                            ask = TodoDecisionAsk(
                                verdict = "approve",
                                headline = "Enable optional module flag on staging?",
                                options = listOf(
                                    TodoDecisionOption(label = "Approve"),
                                    TodoDecisionOption(label = "Defer"),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
            totalPending = 2,
        )
        val conflicts = if (emptyGovernance) {
            WorkspaceWriteConflicts()
        } else {
            WorkspaceWriteConflicts(
                conflicts = listOf(
                    WorkspaceWriteConflict(
                        taskA = "t_epic",
                        taskB = "t_triage",
                        repoKey = "nwverse/persona",
                        rawLayer = "both",
                        rawAction = "serialize",
                        staticOverlaps = listOf("android/settings.gradle.kts"),
                        runtimeFiles = listOf("android/app/src/main/java/persona/android/Modules.kt"),
                    ),
                ),
            )
        }
        val train = if (emptyGovernance) {
            WorkspaceMergeTrainSnapshot()
        } else {
            WorkspaceMergeTrainSnapshot(
                repos = listOf(
                    WorkspaceMergeTrainRepoQueue(
                        repoKey = "nwverse/persona",
                        head = WorkspaceMergeTrainItem(
                            todoId = "t_epic",
                            prNumber = 412,
                            rawState = "active",
                            rawPolicy = "human_review_required",
                            approved = true,
                            position = 1,
                            conflicts = false,
                        ),
                        queue = listOf(
                            WorkspaceMergeTrainItem(
                                todoId = "t_decision",
                                prNumber = 415,
                                rawState = "awaiting_approval",
                                rawPolicy = "human_review_required",
                                approved = false,
                                position = 2,
                                conflicts = true,
                            ),
                        ),
                    ),
                ),
            )
        }
        return TaskWorkspaceUiState(
            tab = tab,
            grouping = grouping,
            boardLoading = false,
            boardOutcome = TaskWorkspaceOutcome.Loaded(board),
            lastBoard = board,
            directions = listOf(
                WorkspaceDirectionItem(id = "dir_mobile", name = "Mobile Clients"),
                WorkspaceDirectionItem(id = "dir_server", name = "Hub Core"),
            ),
            repositories = listOf(
                WorkspaceRepositoryItem(id = "repo_persona", name = "nwverse/persona"),
            ),
            taskSummaries = summaries,
            historyExpanded = historyExpanded,
            historyItems = if (historyExpanded) {
                listOf(
                    WorkspaceHistoryItem(
                        id = "t_old",
                        title = "Ship weekly review module",
                        rawPhase = "done",
                        directionId = "dir_mobile",
                        directionLabel = "Mobile Clients",
                    ),
                )
            } else {
                emptyList()
            },
            historyTotalCount = 3,
            historyNextCursor = "next_page_token",
            decisionsOutcome = TaskWorkspaceOutcome.Loaded(decisions),
            selectedDecisionTaskIds = selectedDecisionIds,
            conflictsOutcome = TaskWorkspaceOutcome.Loaded(conflicts),
            mergeTrainOutcome = TaskWorkspaceOutcome.Loaded(train),
            mutationConflict = conflict,
        )
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test
    fun interactiveBoardDecisionsGovernanceAndUnavailableFlows() {
        var state by mutableStateOf(sampleState())
        var active by mutableStateOf(true)
        val openedTasks = mutableListOf<String>()
        var submittedBatch: Pair<String?, String?>? = null
        var movedTo: Pair<String, String>? = null

        rule.setContent {
            val layers = remember { InWindowLayers() }
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    TaskWorkspaceContent(
                        state = state,
                        active = active,
                        onBack = {},
                        onRefresh = {},
                        onSelectTab = { state = state.copy(tab = it) },
                        onSelectGrouping = { state = state.copy(grouping = it) },
                        onUpdateSearch = { state = state.copy(searchQuery = it) },
                        onSelectDirection = { state = state.copy(selectedDirectionId = it) },
                        onToggleRepository = {},
                        onSetStaleOnly = { state = state.copy(staleOnly = it) },
                        onClearFilters = { state = state.copy(searchQuery = "", selectedDirectionId = null, staleOnly = false) },
                        onToggleHistory = { state = state.copy(historyExpanded = !state.historyExpanded) },
                        onSelectHistoryStatus = {},
                        onLoadMoreHistory = {},
                        onRetryHistory = {},
                        onOpenTask = { openedTasks += it },
                        onLoadHierarchy = {},
                        onReorganizeTask = { taskId, dirId, _, done ->
                            movedTo = taskId to dirId
                            done()
                        },
                        onSetParent = { _, _, done -> done() },
                        onDetachParent = { _, done -> done() },
                        onSplitTask = { _, _, done -> done() },
                        onMergeTask = { _, _, done -> done() },
                        onDismissMutationFeedback = { state = state.copy(mutationConflict = null, mutationError = null) },
                        onToggleDecisionItem = { id ->
                            val next = if (id in state.selectedDecisionTaskIds) {
                                state.selectedDecisionTaskIds - id
                            } else {
                                state.selectedDecisionTaskIds + id
                            }
                            state = state.copy(selectedDecisionTaskIds = next)
                        },
                        onToggleDecisionGroup = { ids ->
                            val all = ids.all { it in state.selectedDecisionTaskIds }
                            val next = if (all) state.selectedDecisionTaskIds - ids.toSet() else state.selectedDecisionTaskIds + ids
                            state = state.copy(selectedDecisionTaskIds = next)
                        },
                        onSubmitDecisionBatch = { opt, reply -> submittedBatch = opt to reply },
                        onQuickDecisionOption = { _, _ -> },
                        onDismissDecisionReceipt = {},
                    )
                    InWindowLayerHost(layers)
                }
                }
            }
        }

        // Board renders tasks and opens detail on tap.
        rule.onNodeWithTag("task-workspace-task-t_epic").assertIsDisplayed().performClick()
        assertEquals(listOf("t_epic"), openedTasks)

        // Organize button opens sheet and submits direction move.
        rule.onNodeWithTag("task-workspace-organize-t_triage").performClick()
        rule.onNodeWithTag("task-workspace-organize-sheet").assertIsDisplayed()
        rule.onNodeWithTag("task-workspace-move-dir-dir_mobile").performClick()
        rule.onNodeWithTag("task-workspace-move-submit").performClick()
        assertEquals("t_triage" to "dir_mobile", movedTo)

        // Switch to Decisions tab, select group, enter reply, and submit batch.
        state = state.copy(tab = WorkspaceTab.Decisions)
        rule.waitForIdle()
        rule.onNodeWithTag("task-workspace-decision-group-toggle-pr_412").performClick()
        rule.onNodeWithTag("task-workspace-batch-composer").assertIsDisplayed()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("task-workspace-batch-reply")))
            .performTextInput("Proceed with release")
        rule.onNodeWithTag("task-workspace-batch-submit").performClick()
        assertEquals(null to "Proceed with release", submittedBatch)

        // Switch to Governance tab: conflicts and merge train render.
        state = state.copy(tab = WorkspaceTab.Governance)
        rule.waitForIdle()
        rule.onNodeWithTag("task-workspace-conflict-row-t_epic-t_triage").assertIsDisplayed()
        rule.onNodeWithTag("task-workspace-mergetrain-row-t_epic").assertIsDisplayed()

        // Empty governance renders clean empty states.
        state = sampleState(tab = WorkspaceTab.Governance, emptyGovernance = true)
        rule.waitForIdle()
        rule.onNodeWithTag("task-workspace-conflicts-empty").assertIsDisplayed()
        rule.onNodeWithTag("task-workspace-mergetrain-empty").assertIsDisplayed()

        // Inactive module renders unavailable empty state.
        active = false
        rule.waitForIdle()
        rule.onNodeWithTag("task-workspace-unavailable").assertIsDisplayed()
        assertTrue(openedTasks.isNotEmpty())
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test
    fun captureEnglishAllStylesLightAndDark() {
        captureLocaleSuite(localeTag = "en")
    }

    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    @Test
    fun captureChineseSamples() {
        captureSingleLocaleSamples(localeTag = "zh")
    }

    @Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test
    fun captureJapaneseSamples() {
        captureSingleLocaleSamples(localeTag = "ja")
    }

    private fun captureLocaleSuite(localeTag: String) {
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var screen by mutableStateOf("board")

        val baseState = sampleState()
        val sampleTask = WorkspaceTaskCard(
            id = "t_epic",
            title = "Android Task Workspace module",
            hasResolvedTitle = true,
            bucket = TodoBoardSectionKey.InProgress,
            directionId = "dir_mobile",
            directionLabel = "Mobile Clients",
            hasChildren = true,
            childDone = 2,
            childTotal = 4,
        )

        rule.setContent {
            val layers = remember { InWindowLayers() }
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    val active = screen != "unavailable"
                    val uiState = when (screen) {
                        "decisions" -> sampleState(
                            tab = WorkspaceTab.Decisions,
                            selectedDecisionIds = setOf("t_decision", "t_epic"),
                        )
                        "governance" -> sampleState(tab = WorkspaceTab.Governance)
                        "organize-split" -> baseState.copy(mutationConflict = "Task updated on another device")
                        "unavailable" -> sampleState()
                        else -> sampleState(tab = WorkspaceTab.Board, historyExpanded = true)
                    }
                    TaskWorkspaceContent(
                        state = uiState,
                        active = active,
                        onBack = {},
                        onRefresh = {},
                        onSelectTab = {},
                        onSelectGrouping = {},
                        onUpdateSearch = {},
                        onSelectDirection = {},
                        onToggleRepository = {},
                        onSetStaleOnly = {},
                        onClearFilters = {},
                        onToggleHistory = {},
                        onSelectHistoryStatus = {},
                        onLoadMoreHistory = {},
                        onRetryHistory = {},
                        onOpenTask = {},
                        onLoadHierarchy = {},
                        onReorganizeTask = { _, _, _, _ -> },
                        onSetParent = { _, _, _ -> },
                        onDetachParent = { _, _ -> },
                        onSplitTask = { _, _, _ -> },
                        onMergeTask = { _, _, _ -> },
                        onDismissMutationFeedback = {},
                        onToggleDecisionItem = {},
                        onToggleDecisionGroup = {},
                        onSubmitDecisionBatch = { _, _ -> },
                        onQuickDecisionOption = { _, _ -> },
                        onDismissDecisionReceipt = {},
                        initialOrganizingTask = if (screen == "organize-split") sampleTask else null,
                        initialOrganizeTool = OrganizeTool.Split,
                    )
                    InWindowLayerHost(layers)
                }
                }
            }
        }

        // Capture Glass/Brief/Board x Light/Dark for Board, plus Glass Light/Dark for Decisions, Governance, Organize/Split, Unavailable.
        for (appStyle in listOf(AppStyle.Glass, AppStyle.Brief, AppStyle.Board)) {
            style = appStyle
            screen = "board"
            for (isDark in listOf(false, true)) {
                dark = isDark
                saveShot("tw-$localeTag-board-${appStyle.name.lowercase()}-${if (isDark) "dark" else "light"}.png")
            }
        }
        style = AppStyle.Glass
        for (target in listOf("decisions", "governance", "organize-split", "unavailable")) {
            screen = target
            for (isDark in listOf(false, true)) {
                dark = isDark
                saveShot("tw-$localeTag-$target-glass-${if (isDark) "dark" else "light"}.png")
            }
        }
    }

    private fun captureSingleLocaleSamples(localeTag: String) {
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var screen by mutableStateOf("board")

        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    val uiState = when (screen) {
                        "decisions" -> sampleState(
                            tab = WorkspaceTab.Decisions,
                            selectedDecisionIds = setOf("t_decision", "t_epic"),
                        )
                        "governance" -> sampleState(tab = WorkspaceTab.Governance)
                        else -> sampleState(tab = WorkspaceTab.Board)
                    }
                    TaskWorkspaceContent(
                        state = uiState,
                        active = true,
                        onBack = {},
                        onRefresh = {},
                        onSelectTab = {},
                        onSelectGrouping = {},
                        onUpdateSearch = {},
                        onSelectDirection = {},
                        onToggleRepository = {},
                        onSetStaleOnly = {},
                        onClearFilters = {},
                        onToggleHistory = {},
                        onSelectHistoryStatus = {},
                        onLoadMoreHistory = {},
                        onRetryHistory = {},
                        onOpenTask = {},
                        onLoadHierarchy = {},
                        onReorganizeTask = { _, _, _, _ -> },
                        onSetParent = { _, _, _ -> },
                        onDetachParent = { _, _ -> },
                        onSplitTask = { _, _, _ -> },
                        onMergeTask = { _, _, _ -> },
                        onDismissMutationFeedback = {},
                        onToggleDecisionItem = {},
                        onToggleDecisionGroup = {},
                        onSubmitDecisionBatch = { _, _ -> },
                        onQuickDecisionOption = { _, _ -> },
                        onDismissDecisionReceipt = {},
                    )
                }
            }
        }

        style = AppStyle.Brief
        screen = "board"
        dark = false
        saveShot("tw-$localeTag-board-brief-light.png")

        style = AppStyle.Board
        screen = "decisions"
        dark = true
        saveShot("tw-$localeTag-decisions-board-dark.png")

        style = AppStyle.Glass
        screen = "governance"
        dark = false
        saveShot("tw-$localeTag-governance-glass-light.png")
    }

    private fun saveShot(name: String) {
        rule.waitForIdle()
        File(outDir(), name).outputStream().use { stream ->
            rule.onNodeWithTag("shot")
                .captureToImage()
                .asAndroidBitmap()
                .compress(Bitmap.CompressFormat.PNG, 100, stream)
        }
    }
}
