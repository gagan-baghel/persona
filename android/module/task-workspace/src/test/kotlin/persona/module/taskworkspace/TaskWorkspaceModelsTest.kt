package persona.module.taskworkspace

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.generated.ConversationID
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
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
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class TaskWorkspaceModelsTest {
    private fun summary(id: String, title: String, phase: CoreTaskPhase = CoreTaskPhase.Working) = TaskSummary(
        id = TaskID(id),
        manager = TaskManagerID("assistant"),
        title = TaskTitle(title),
        phase = phase,
        updatedAt = "2026-12-15T08:00:00Z",
    )

    private fun sampleBoard(): TodoBoardProjection = TodoBoardProjection(
        statusGroups = listOf(
            TodoBoardStatusGroup(
                key = TodoBoardSectionKey.NeedsYou,
                totalCount = 1,
                visibleCount = 1,
                entries = listOf(
                    TodoBoardEntry(
                        todoId = TodoID("t_child"),
                        partOf = TodoID("t_parent"),
                        parentTitle = "Build workspace",
                    ),
                ),
            ),
            TodoBoardStatusGroup(
                key = TodoBoardSectionKey.InProgress,
                totalCount = 2,
                visibleCount = 2,
                entries = listOf(
                    TodoBoardEntry(
                        todoId = TodoID("t_parent"),
                        childSummary = TodoChildSummary(total = 3, open = 1, needsYou = 1, working = 0, done = 2),
                    ),
                    TodoBoardEntry(todoId = TodoID("t_loose")),
                ),
            ),
            TodoBoardStatusGroup(
                key = TodoBoardSectionKey.Done,
                totalCount = 1,
                visibleCount = 1,
                entries = listOf(TodoBoardEntry(todoId = TodoID("t_done"))),
            ),
        ),
        directionGroups = listOf(
            TodoBoardDirectionGroup(
                directionId = ConversationID("dir_android"),
                label = "Android Client",
                counts = TodoBoardDirectionCounts(needsYou = 1, inProgress = 1, done = 1, total = 3),
                todoIds = listOf(TodoID("t_parent"), TodoID("t_child"), TodoID("t_done")),
            ),
            TodoBoardDirectionGroup(
                directionId = ConversationID(""),
                label = "",
                counts = TodoBoardDirectionCounts(inProgress = 1, total = 1),
                todoIds = listOf(TodoID("t_loose")),
            ),
        ),
        projectGroups = listOf(
            TodoBoardProjectGroup(
                key = "proj_persona",
                directionId = ConversationID("dir_android"),
                project = "persona",
                label = "Persona App",
                repositories = listOf(TodoBoardRepository(TodoRepositoryID("repo_1"), "nwverse/persona")),
                todoIds = listOf(TodoID("t_parent"), TodoID("t_child")),
                counts = TodoBoardProjectCounts(total = 2, open = 2, needsYou = 1),
            ),
        ),
        counts = TodoBoardCounts(needsYou = 1, inProgress = 2, done = 1, openTotal = 3),
    )

    @Test
    fun directionStatusAndProjectGroupingRespectHierarchySearchAndUncategorizedPinning() {
        val board = sampleBoard()
        val summaries = mapOf(
            "t_parent" to summary("t_parent", "Build workspace", CoreTaskPhase.Working),
            "t_child" to summary("t_child", "Wire batch decisions", CoreTaskPhase.NeedsYou),
            "t_loose" to summary("t_loose", "Triage loose task", CoreTaskPhase.Working),
        )
        val cards = TaskWorkspaceProjection.buildOpenTaskCards(board, summaries)
        assertEquals(setOf("t_parent", "t_child", "t_loose"), cards.keys)

        // Direction grouping pins Uncategorized first and nests t_child under t_parent.
        val dirSections = TaskWorkspaceProjection.buildDirectionSections(
            board = board,
            openCardsById = cards,
            directions = emptyList(),
            uncategorizedLabel = "Uncategorized",
        )
        assertEquals(2, dirSections.size)
        assertTrue(dirSections[0].uncategorized)
        assertEquals("Uncategorized", dirSections[0].title)
        assertEquals("dir_android", dirSections[1].id)
        assertEquals(1, dirSections[1].roots.size)
        assertEquals("t_parent", dirSections[1].roots[0].task.id)
        assertEquals(listOf("t_child"), dirSections[1].roots[0].children.map { it.task.id })
        assertTrue(dirSections[1].roots[0].children.single().nested)

        // Search matching a child preserves its parent context in the tree.
        val searchedDirs = TaskWorkspaceProjection.buildDirectionSections(
            board = board,
            openCardsById = cards,
            directions = emptyList(),
            uncategorizedLabel = "Uncategorized",
            searchQuery = "batch decisions",
        )
        assertEquals(1, searchedDirs.size)
        assertEquals("t_parent", searchedDirs[0].roots.single().task.id)
        assertEquals("t_child", searchedDirs[0].roots.single().children.single().task.id)

        // Status grouping separates open buckets and omits Done.
        val statusSections = TaskWorkspaceProjection.buildStatusSections(
            board = board,
            openCardsById = cards,
            sectionTitle = { it.raw },
        )
        assertEquals(listOf("needs_you", "in_progress"), statusSections.map { it.title })

        // Project grouping places unassigned tasks in trailing Uncategorized bucket.
        val projectSections = TaskWorkspaceProjection.buildProjectSections(
            board = board,
            openCardsById = cards,
            uncategorizedLabel = "Uncategorized",
        )
        assertEquals(listOf("Persona App", "Uncategorized"), projectSections.map { it.title })
        assertEquals(2, projectSections[0].openCount)
        assertEquals(1, projectSections[1].openCount)
    }

    @Test
    fun treeBuilderGuardsAgainstCycles() {
        val a = WorkspaceTaskCard("a", "Task A", true, TodoBoardSectionKey.Todo, partOf = "b")
        val b = WorkspaceTaskCard("b", "Task B", true, TodoBoardSectionKey.Todo, partOf = "a")
        val roots = TaskWorkspaceProjection.buildSectionTaskTree(listOf(a, b))
        assertEquals(setOf("a", "b"), TaskWorkspaceProjection.collectTreeTaskIds(roots))
    }

    @Test
    fun batchDecisionsSharedOptionsAndDirectionScopedGovernanceFiltering() {
        val item1 = WorkspacePendingDecision(
            taskId = "t_parent",
            askId = "ask_1",
            askedAt = "2026-12-15T07:00:00Z",
            ask = TodoDecisionAsk(
                verdict = "proceed",
                options = listOf(TodoDecisionOption(label = "Approve"), TodoDecisionOption(label = "Defer")),
            ),
        )
        val item2 = WorkspacePendingDecision(
            taskId = "t_child",
            askId = "ask_2",
            askedAt = "2026-12-15T07:05:00Z",
            ask = TodoDecisionAsk(
                verdict = "proceed",
                options = listOf(TodoDecisionOption(label = "Approve"), TodoDecisionOption(label = "Reject")),
            ),
        )
        val itemLoose = WorkspacePendingDecision(
            taskId = "t_loose",
            askId = "ask_3",
            askedAt = "2026-12-15T07:10:00Z",
            ask = TodoDecisionAsk(verdict = "check"),
        )
        assertEquals(listOf("Approve"), TaskWorkspaceProjection.sharedDecisionOptions(listOf(item1, item2)))
        val answers = TaskWorkspaceProjection.buildDecisionBatchAnswers(listOf(item1, item2), "Approve", "Ship it")
        assertEquals(2, answers.size)
        assertEquals("ask_1", answers[0].expectedAskId)
        assertEquals("Ship it", answers[0].reply)

        val scopedIds = TaskWorkspaceProjection.collectDirectionScopedTaskIds("dir_android", sampleBoard())
        assertEquals(setOf("t_parent", "t_child", "t_done"), scopedIds)

        val groups = WorkspaceDecisionGroups(
            groups = listOf(
                WorkspaceDecisionGroup("g1", TodoDecisionCauseKind.SharedParent, "Android", items = listOf(item1, itemLoose), count = 2),
            ),
            totalPending = 2,
        )
        val filteredGroups = TaskWorkspaceProjection.filterDecisionGroupsByTasks(groups, scopedIds)
        assertEquals(1, filteredGroups.totalPending)
        assertEquals(listOf("t_parent"), filteredGroups.groups.single().items.map { it.taskId })

        val conflicts = listOf(
            WorkspaceWriteConflict("t_parent", "t_other", "org/repo", "static", "serialize"),
            WorkspaceWriteConflict("t_loose", "t_other", "org/repo", "runtime", "warn_overridden"),
        )
        assertEquals(1, TaskWorkspaceProjection.filterWriteConflictsByTasks(conflicts, scopedIds).size)

        val train = WorkspaceMergeTrainSnapshot(
            repos = listOf(
                WorkspaceMergeTrainRepoQueue(
                    repoKey = "org/repo",
                    head = WorkspaceMergeTrainItem(todoId = "t_parent", rawState = "active", position = 1),
                    queue = listOf(WorkspaceMergeTrainItem(todoId = "t_loose", rawState = "queued", position = 2)),
                ),
            ),
            byTodo = mapOf(
                "t_parent" to WorkspaceMergeTrainTodoBadge("org/repo", 1, rawState = "active"),
                "t_loose" to WorkspaceMergeTrainTodoBadge("org/repo", 2, rawState = "queued"),
            ),
        )
        val filteredTrain = TaskWorkspaceProjection.filterMergeTrainByTasks(train, scopedIds)
        assertEquals(1, TaskWorkspaceProjection.mergeTrainItemCount(filteredTrain))
        assertEquals(setOf("t_parent"), filteredTrain.byTodo.keys)
    }

    @Test
    fun modelHandlesLoadConflictAndBatchSelection() = runTest {
        val fake = FakeTaskWorkspaceApi(board = sampleBoard())
        var persisted: WorkspaceGrouping? = null
        val model = TaskWorkspaceModel(
            api = fake,
            onPersistGrouping = { persisted = it },
        )
        model.loadAll(active = true)
        assertNotNull(model.state.value.effectiveBoard)
        assertEquals(WorkspaceGrouping.Direction, model.state.value.grouping)

        model.selectGrouping(WorkspaceGrouping.Project)
        assertEquals(WorkspaceGrouping.Project, persisted)

        // Simulate 409 conflict on reorganize.
        fake.reorganizeError = HubFailure(HubError.Server, message = "Revision mismatch", status = 409, code = "conflict")
        val moved = model.reorganizeTask("t_loose", "dir_android")
        assertFalse(moved)
        assertEquals("Revision mismatch", model.state.value.mutationConflict)

        // Clearing conflict and succeeding triggers refresh.
        fake.reorganizeError = null
        val movedOk = model.reorganizeTask("t_loose", "dir_android")
        assertTrue(movedOk)
        assertNull(model.state.value.mutationConflict)

        // Toggle group selection selects and deselects cleanly.
        model.toggleDecisionGroup(listOf("t_parent", "t_child"))
        assertEquals(setOf("t_parent", "t_child"), model.state.value.selectedDecisionTaskIds)
        model.toggleDecisionGroup(listOf("t_parent", "t_child"))
        assertTrue(model.state.value.selectedDecisionTaskIds.isEmpty())

        // Inactive module marks unavailable.
        model.loadAll(active = false)
        assertTrue(model.state.value.boardOutcome is TaskWorkspaceOutcome.Unavailable)
    }

    @Test
    fun modelPropagatesCancellationException() = runTest {
        val fake = FakeTaskWorkspaceApi(board = sampleBoard())
        fake.boardError = CancellationException("cancelled")
        val model = TaskWorkspaceModel(api = fake)
        var caught = false
        try {
            model.refreshBoardOnly()
        } catch (_: CancellationException) {
            caught = true
        }
        assertTrue(caught)
    }

    @Test
    fun moduleManifestMatchesServerIdFeatureAndPlaces() {
        assertEquals("task-workspace", TaskWorkspaceModule.id)
        assertEquals("module.task-workspace", TaskWorkspaceModule.feature)
        assertEquals(setOf(persona.core.navigation.TaskWorkspaceRoute::class), TaskWorkspaceModule.places)
        assertEquals(
            persona.core.navigation.TaskWorkspaceRoute(),
            TaskWorkspaceModule.debugPages()["task-workspace"],
        )
    }
}

internal class FakeTaskWorkspaceApi(
    var board: TodoBoardProjection = TodoBoardProjection(),
    var boardError: Throwable? = null,
    var reorganizeError: Throwable? = null,
) : TaskWorkspaceApi {
    override suspend fun getBoard(query: WorkspaceBoardQuery, manager: String?): TodoBoardProjection {
        boardError?.let { throw it }
        return board
    }

    override suspend fun getHistory(query: WorkspaceHistoryQuery, manager: String?): WorkspaceHistoryPage =
        WorkspaceHistoryPage()

    override suspend fun getDirections(manager: String?): WorkspaceDirectionsResponse =
        WorkspaceDirectionsResponse()

    override suspend fun getWorkspaceProfile(manager: String?): WorkspaceProfileResponse =
        WorkspaceProfileResponse()

    override suspend fun getRepositories(manager: String?): WorkspaceRepositoriesResponse =
        WorkspaceRepositoriesResponse()

    override suspend fun getOpenTasks(limit: Int, manager: String?): TaskList =
        TaskList(tasks = emptyList(), counts = TaskListCounts(open = 0, closed = 0, needsYou = 0))

    override suspend fun reorganize(request: WorkspaceReorganizeRequest, manager: String?): WorkspaceReorganizeResult {
        reorganizeError?.let { throw it }
        return WorkspaceReorganizeResult(updated = request.ids.map { WorkspaceReorganizedTask(id = it) })
    }

    override suspend fun getHierarchy(taskId: String, manager: String?): WorkspaceHierarchy =
        WorkspaceHierarchy(taskId = taskId)

    override suspend fun setParent(taskId: String, partOf: String, manager: String?): WorkspaceHierarchyLink =
        WorkspaceHierarchyLink(taskId = taskId, partOf = partOf)

    override suspend fun detachParent(taskId: String, manager: String?): WorkspaceHierarchyLink =
        WorkspaceHierarchyLink(taskId = taskId, partOf = "")

    override suspend fun splitTask(taskId: String, request: WorkspaceSplitRequest, manager: String?): WorkspaceSplitResult =
        WorkspaceSplitResult(sourceId = taskId)

    override suspend fun mergeTasks(targetId: String, request: WorkspaceMergeRequest, manager: String?): WorkspaceMergeResult =
        WorkspaceMergeResult(targetId = targetId, sourceId = request.sourceId)

    override suspend fun getDecisionGroups(manager: String?): WorkspaceDecisionGroups =
        WorkspaceDecisionGroups()

    override suspend fun submitDecisionBatch(batch: WorkspaceDecisionBatch, manager: String?): WorkspaceDecisionReceipt =
        WorkspaceDecisionReceipt(succeeded = batch.items.size)

    override suspend fun getWriteConflicts(taskId: String?, manager: String?): WorkspaceWriteConflicts =
        WorkspaceWriteConflicts()

    override suspend fun getMergeTrain(manager: String?): WorkspaceMergeTrainSnapshot =
        WorkspaceMergeTrainSnapshot()
}
