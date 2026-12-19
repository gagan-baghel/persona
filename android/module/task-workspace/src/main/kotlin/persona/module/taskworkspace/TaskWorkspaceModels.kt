package persona.module.taskworkspace

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TodoBoardEntry
import persona.core.contracts.generated.TodoBoardProjection
import persona.core.contracts.generated.TodoBoardSectionKey
import java.util.Locale

const val UNCATEGORIZED_DIRECTION_KEY = "__uncategorized__"

enum class WorkspaceTab {
    Board,
    Decisions,
    Governance,
}

enum class WorkspaceGrouping(val storageKey: String) {
    Direction("direction"),
    Status("status"),
    Project("project");

    companion object {
        fun parse(raw: String?): WorkspaceGrouping =
            entries.firstOrNull { it.storageKey == raw } ?: Direction
    }
}

data class WorkspaceFilterOption(
    val id: String,
    val label: String,
    val count: Int? = null,
)

data class WorkspaceTaskCard(
    val id: String,
    val title: String,
    val hasResolvedTitle: Boolean,
    val bucket: TodoBoardSectionKey,
    val phase: CoreTaskPhase? = null,
    val directionId: String = "",
    val directionLabel: String? = null,
    val partOf: String? = null,
    val parentTitle: String? = null,
    val childDone: Int = 0,
    val childTotal: Int = 0,
    val childNeedsYou: Int = 0,
    val hasChildren: Boolean = false,
    val hasPendingDecision: Boolean = false,
    val repositories: List<WorkspaceFilterOption> = emptyList(),
    val updatedAt: String? = null,
) {
    val isNeedsYou: Boolean
        get() = phase == CoreTaskPhase.NeedsYou || bucket == TodoBoardSectionKey.NeedsYou
}

data class WorkspaceTreeNode(
    val task: WorkspaceTaskCard,
    val children: List<WorkspaceTreeNode> = emptyList(),
    val nested: Boolean = false,
)

data class WorkspaceBoardSection(
    val id: String,
    val title: String,
    val uncategorized: Boolean = false,
    val sectionKey: TodoBoardSectionKey? = null,
    val openCount: Int = 0,
    val needsYouCount: Int = 0,
    val roots: List<WorkspaceTreeNode> = emptyList(),
)

/**
 * Pure projection helpers for Task Workspace grouping, parent/child trees, filtering,
 * batch decision aggregation, and direction-scoped governance filtering.
 */
object TaskWorkspaceProjection {
    private val closedBuckets = setOf(TodoBoardSectionKey.Done, TodoBoardSectionKey.Cancelled)

    fun isClosedBucket(key: TodoBoardSectionKey): Boolean = key in closedBuckets

    fun buildOpenTaskCards(
        board: TodoBoardProjection,
        taskSummaries: Map<String, TaskSummary>,
        directions: List<WorkspaceDirectionItem> = emptyList(),
    ): LinkedHashMap<String, WorkspaceTaskCard> {
        val closedIds = buildSet {
            for (group in board.statusGroups) {
                if (!isClosedBucket(group.key)) continue
                for (entry in group.entries) {
                    add(entry.todoId.raw)
                    entry.foldedChildIds.orEmpty().forEach { add(it.raw) }
                }
            }
        }
        val directionLabelById = buildMap {
            for (dir in directions) {
                if (dir.id.isNotBlank()) put(dir.id.trim(), dir.displayName)
            }
            for (dg in board.directionGroups) {
                val id = dg.directionId.raw.trim()
                val label = dg.label?.trim().orEmpty()
                if (id.isNotEmpty() && label.isNotEmpty()) put(id, label)
            }
        }
        val taskDirection = HashMap<String, Pair<String, String?>>()
        for (dg in board.directionGroups) {
            val id = dg.directionId.raw.trim()
            val label = if (id.isEmpty()) null else dg.label?.trim()?.takeIf { it.isNotEmpty() } ?: directionLabelById[id] ?: id
            for (todoId in dg.todoIds) {
                taskDirection.putIfAbsent(todoId.raw, id to label)
            }
        }
        val taskRepos = HashMap<String, MutableList<WorkspaceFilterOption>>()
        for (pg in board.projectGroups.orEmpty()) {
            val repos = pg.repositories.orEmpty().mapNotNull { repo ->
                val id = repo.repoId.raw.trim()
                if (id.isEmpty()) null else WorkspaceFilterOption(id, repo.label.trim().ifEmpty { id })
            }
            if (repos.isEmpty()) continue
            for (todoId in pg.todoIds) {
                val list = taskRepos.getOrPut(todoId.raw) { mutableListOf() }
                for (r in repos) {
                    if (list.none { it.id == r.id }) list.add(r)
                }
            }
        }
        val pendingIds = board.pendingDecisions.orEmpty().map { it.todoId.raw }.toSet()
        val entryById = LinkedHashMap<String, Pair<TodoBoardSectionKey, TodoBoardEntry>>()
        for (group in board.statusGroups) {
            if (isClosedBucket(group.key)) continue
            for (entry in group.entries) {
                val id = entry.todoId.raw.trim()
                if (id.isEmpty() || id in closedIds) continue
                entryById.putIfAbsent(id, group.key to entry)
            }
        }
        // Surface open tasks referenced in direction groups even if omitted from status entries.
        for (dg in board.directionGroups) {
            for (todoId in dg.todoIds) {
                val id = todoId.raw.trim()
                if (id.isEmpty() || id in closedIds || id in entryById) continue
                val summary = taskSummaries[id]
                if (summary?.phase == CoreTaskPhase.Done || summary?.phase == CoreTaskPhase.Cancelled) continue
                entryById[id] = TodoBoardSectionKey.Todo to TodoBoardEntry(todoId = todoId)
            }
        }

        val out = LinkedHashMap<String, WorkspaceTaskCard>(entryById.size)
        for ((id, pair) in entryById) {
            val (bucket, entry) = pair
            val summary = taskSummaries[id]
            val resolvedTitle = summary?.title?.raw?.trim().orEmpty()
            val dir = taskDirection[id]
            val childSummary = entry.childSummary
            val childTotal = childSummary?.total ?: 0
            val childDone = childSummary?.done ?: 0
            val childNeedsYou = childSummary?.needsYou ?: 0
            val hasChildren = childTotal > 0 ||
                (entry.foldedCount ?: 0) > 0 ||
                !entry.foldedChildIds.isNullOrEmpty() ||
                !entry.surfacedChildIds.isNullOrEmpty()
            out[id] = WorkspaceTaskCard(
                id = id,
                title = resolvedTitle.ifEmpty { id },
                hasResolvedTitle = resolvedTitle.isNotEmpty(),
                bucket = bucket,
                phase = summary?.phase,
                directionId = dir?.first.orEmpty(),
                directionLabel = dir?.second,
                partOf = entry.partOf?.raw?.trim()?.takeIf { it.isNotEmpty() },
                parentTitle = entry.parentTitle?.trim()?.takeIf { it.isNotEmpty() },
                childDone = childDone,
                childTotal = childTotal,
                childNeedsYou = childNeedsYou,
                hasChildren = hasChildren,
                hasPendingDecision = id in pendingIds,
                repositories = taskRepos[id].orEmpty(),
                updatedAt = summary?.updatedAt?.takeIf { it.isNotBlank() },
            )
        }
        return out
    }

    fun matchesSearch(task: WorkspaceTaskCard, normalizedQuery: String): Boolean {
        if (normalizedQuery.isEmpty()) return true
        if (task.title.lowercase(Locale.ROOT).contains(normalizedQuery)) return true
        if (task.id.lowercase(Locale.ROOT).contains(normalizedQuery)) return true
        if (task.parentTitle?.lowercase(Locale.ROOT)?.contains(normalizedQuery) == true) return true
        if (task.directionLabel?.lowercase(Locale.ROOT)?.contains(normalizedQuery) == true) return true
        if (task.repositories.any { it.label.lowercase(Locale.ROOT).contains(normalizedQuery) }) return true
        return false
    }

    fun buildSectionTaskTree(tasks: List<WorkspaceTaskCard>): List<WorkspaceTreeNode> {
        if (tasks.isEmpty()) return emptyList()
        val byId = LinkedHashMap<String, WorkspaceTaskCard>(tasks.size)
        for (task in tasks) {
            byId.putIfAbsent(task.id, task)
        }
        val childrenMap = LinkedHashMap<String, MutableList<WorkspaceTaskCard>>()
        val roots = mutableListOf<WorkspaceTaskCard>()
        for (task in byId.values) {
            val parentId = task.partOf?.trim().orEmpty()
            if (parentId.isNotEmpty() && parentId != task.id && parentId in byId && !createsCycle(task.id, parentId, byId)) {
                childrenMap.getOrPut(parentId) { mutableListOf() }.add(task)
            } else {
                roots.add(task)
            }
        }
        fun buildNode(task: WorkspaceTaskCard, nested: Boolean): WorkspaceTreeNode {
            val kids = childrenMap[task.id].orEmpty().map { buildNode(it, nested = true) }
            val adjustedTask = if (kids.isNotEmpty()) {
                val openKidsNeedsYou = kids.sumOf { (if (it.task.isNeedsYou) 1 else 0) + it.task.childNeedsYou }
                val total = maxOf(task.childTotal, task.childDone + kids.size)
                val needsYou = maxOf(task.childNeedsYou, openKidsNeedsYou)
                task.copy(childTotal = total, childNeedsYou = needsYou, hasChildren = true)
            } else {
                task
            }
            return WorkspaceTreeNode(task = adjustedTask, children = kids, nested = nested)
        }
        return roots.map { buildNode(it, nested = false) }
    }

    private fun createsCycle(
        childId: String,
        parentId: String,
        byId: Map<String, WorkspaceTaskCard>,
    ): Boolean {
        val seen = HashSet<String>()
        seen.add(childId)
        var cursor: String? = parentId
        while (cursor != null) {
            if (!seen.add(cursor)) return true
            cursor = byId[cursor]?.partOf?.trim()?.takeIf { it.isNotEmpty() }
        }
        return false
    }

    fun filterTreeBySearch(
        roots: List<WorkspaceTreeNode>,
        normalizedQuery: String,
    ): List<WorkspaceTreeNode> {
        if (normalizedQuery.isEmpty()) return roots
        fun walk(node: WorkspaceTreeNode): WorkspaceTreeNode? {
            if (matchesSearch(node.task, normalizedQuery)) return node
            val matchedChildren = node.children.mapNotNull(::walk)
            if (matchedChildren.isEmpty()) return null
            return node.copy(children = matchedChildren)
        }
        return roots.mapNotNull(::walk)
    }

    fun collectTreeTaskIds(roots: List<WorkspaceTreeNode>): Set<String> {
        val ids = LinkedHashSet<String>()
        fun walk(nodes: List<WorkspaceTreeNode>) {
            for (node in nodes) {
                ids.add(node.task.id)
                if (node.children.isNotEmpty()) walk(node.children)
            }
        }
        walk(roots)
        return ids
    }

    fun flattenTree(roots: List<WorkspaceTreeNode>): List<WorkspaceTreeNode> {
        val out = mutableListOf<WorkspaceTreeNode>()
        fun walk(nodes: List<WorkspaceTreeNode>) {
            for (node in nodes) {
                out.add(node)
                if (node.children.isNotEmpty()) walk(node.children)
            }
        }
        walk(roots)
        return out
    }

    fun buildDirectionSections(
        board: TodoBoardProjection,
        openCardsById: Map<String, WorkspaceTaskCard>,
        directions: List<WorkspaceDirectionItem>,
        uncategorizedLabel: String,
        searchQuery: String = "",
        activeDirectionId: String? = null,
    ): List<WorkspaceBoardSection> {
        val normalizedQuery = searchQuery.trim().lowercase(Locale.ROOT)
        val directionLabelById = directions.associate { it.id.trim() to it.displayName }
        val namedSections = mutableListOf<WorkspaceBoardSection>()
        val assignedOpenIds = HashSet<String>()
        val uncategorizedTasks = mutableListOf<WorkspaceTaskCard>()
        val uncategorizedSeen = HashSet<String>()

        for (dg in board.directionGroups) {
            val rawId = dg.directionId.raw.trim()
            val groupTasks = mutableListOf<WorkspaceTaskCard>()
            val seen = HashSet<String>()
            for (tid in dg.todoIds) {
                val id = tid.raw
                if (!seen.add(id)) continue
                val task = openCardsById[id] ?: continue
                if (rawId.isEmpty()) {
                    if (uncategorizedSeen.add(id)) uncategorizedTasks.add(task)
                } else {
                    assignedOpenIds.add(id)
                    groupTasks.add(task)
                }
            }
            if (rawId.isEmpty()) continue
            val roots = filterTreeBySearch(buildSectionTaskTree(groupTasks), normalizedQuery)
            val visibleIds = collectTreeTaskIds(roots)
            if (visibleIds.isEmpty() && rawId != activeDirectionId?.trim()) continue
            if (normalizedQuery.isNotEmpty() && visibleIds.isEmpty()) continue
            val needsYou = visibleIds.count { openCardsById[it]?.isNeedsYou == true }
            namedSections.add(
                WorkspaceBoardSection(
                    id = rawId,
                    title = dg.label?.trim()?.takeIf { it.isNotEmpty() } ?: directionLabelById[rawId] ?: rawId,
                    uncategorized = false,
                    openCount = visibleIds.size,
                    needsYouCount = if (normalizedQuery.isNotEmpty()) needsYou else maxOf(needsYou, dg.counts.needsYou),
                    roots = roots,
                ),
            )
        }

        for ((id, task) in openCardsById) {
            if (id !in assignedOpenIds && uncategorizedSeen.add(id)) {
                uncategorizedTasks.add(task)
            }
        }

        val uncatRoots = filterTreeBySearch(buildSectionTaskTree(uncategorizedTasks), normalizedQuery)
        val uncatIds = collectTreeTaskIds(uncatRoots)
        val uncatSection = if (uncatIds.isNotEmpty()) {
            WorkspaceBoardSection(
                id = UNCATEGORIZED_DIRECTION_KEY,
                title = uncategorizedLabel,
                uncategorized = true,
                openCount = uncatIds.size,
                needsYouCount = uncatIds.count { openCardsById[it]?.isNeedsYou == true },
                roots = uncatRoots,
            )
        } else {
            null
        }
        return if (uncatSection != null) listOf(uncatSection) + namedSections else namedSections
    }

    fun buildStatusSections(
        board: TodoBoardProjection,
        openCardsById: Map<String, WorkspaceTaskCard>,
        searchQuery: String = "",
        sectionTitle: (TodoBoardSectionKey) -> String,
    ): List<WorkspaceBoardSection> {
        val normalizedQuery = searchQuery.trim().lowercase(Locale.ROOT)
        val sections = mutableListOf<WorkspaceBoardSection>()
        val placed = HashSet<String>()
        for (group in board.statusGroups) {
            if (isClosedBucket(group.key)) continue
            val tasks = mutableListOf<WorkspaceTaskCard>()
            for (entry in group.entries) {
                val task = openCardsById[entry.todoId.raw] ?: continue
                if (!placed.add(task.id)) continue
                if (!matchesSearch(task, normalizedQuery)) continue
                tasks.add(task)
            }
            if (tasks.isEmpty()) continue
            val roots = tasks.map { WorkspaceTreeNode(task = it) }
            sections.add(
                WorkspaceBoardSection(
                    id = "status:${group.key.raw}",
                    title = sectionTitle(group.key),
                    sectionKey = group.key,
                    openCount = tasks.size,
                    needsYouCount = tasks.count { it.isNeedsYou },
                    roots = roots,
                ),
            )
        }
        return sections
    }

    fun buildProjectSections(
        board: TodoBoardProjection,
        openCardsById: Map<String, WorkspaceTaskCard>,
        uncategorizedLabel: String,
        searchQuery: String = "",
    ): List<WorkspaceBoardSection> {
        val normalizedQuery = searchQuery.trim().lowercase(Locale.ROOT)
        val sections = mutableListOf<WorkspaceBoardSection>()
        val assigned = HashSet<String>()
        for (pg in board.projectGroups.orEmpty()) {
            val tasks = mutableListOf<WorkspaceTaskCard>()
            val seen = HashSet<String>()
            for (tid in pg.todoIds) {
                val id = tid.raw
                if (!seen.add(id)) continue
                val task = openCardsById[id] ?: continue
                assigned.add(id)
                tasks.add(task)
            }
            val roots = filterTreeBySearch(buildSectionTaskTree(tasks), normalizedQuery)
            val visibleIds = collectTreeTaskIds(roots)
            if (visibleIds.isEmpty()) continue
            val repoLabel = pg.repositories.orEmpty().firstOrNull()?.label?.trim().orEmpty()
            val label = pg.label?.trim()?.takeIf { it.isNotEmpty() }
                ?: pg.project?.trim()?.takeIf { it.isNotEmpty() }
                ?: repoLabel.takeIf { it.isNotEmpty() }
                ?: pg.key
            sections.add(
                WorkspaceBoardSection(
                    id = "project:${pg.key}",
                    title = label,
                    uncategorized = false,
                    openCount = visibleIds.size,
                    needsYouCount = visibleIds.count { openCardsById[it]?.isNeedsYou == true },
                    roots = roots,
                ),
            )
        }
        val remaining = openCardsById.values.filter { it.id !in assigned }
        val restRoots = filterTreeBySearch(buildSectionTaskTree(remaining), normalizedQuery)
        val restIds = collectTreeTaskIds(restRoots)
        if (restIds.isNotEmpty()) {
            sections.add(
                WorkspaceBoardSection(
                    id = "project:$UNCATEGORIZED_DIRECTION_KEY",
                    title = uncategorizedLabel,
                    uncategorized = true,
                    openCount = restIds.size,
                    needsYouCount = restIds.count { openCardsById[it]?.isNeedsYou == true },
                    roots = restRoots,
                ),
            )
        }
        return sections
    }

    fun buildDirectionOptions(
        board: TodoBoardProjection?,
        catalog: List<WorkspaceDirectionItem>,
    ): List<WorkspaceFilterOption> {
        val byId = LinkedHashMap<String, WorkspaceFilterOption>()
        for (dir in catalog) {
            val id = dir.id.trim()
            if (id.isEmpty() || dir.isEnded) continue
            byId[id] = WorkspaceFilterOption(id = id, label = dir.displayName)
        }
        for (dg in board?.directionGroups.orEmpty()) {
            val id = dg.directionId.raw.trim()
            if (id.isEmpty()) continue
            val prev = byId[id]
            val label = dg.label?.trim()?.takeIf { it.isNotEmpty() } ?: prev?.label ?: id
            byId[id] = WorkspaceFilterOption(id = id, label = label, count = dg.counts.total)
        }
        return byId.values.sortedBy { it.label.lowercase(Locale.ROOT) }
    }

    fun buildRepositoryOptions(
        board: TodoBoardProjection?,
        catalog: List<WorkspaceRepositoryItem>,
    ): List<WorkspaceFilterOption> {
        val byId = LinkedHashMap<String, WorkspaceFilterOption>()
        for (repo in catalog) {
            val id = repo.id.trim()
            if (id.isEmpty()) continue
            byId[id] = WorkspaceFilterOption(id = id, label = repo.displayName)
        }
        for (pg in board?.projectGroups.orEmpty()) {
            for (repo in pg.repositories.orEmpty()) {
                val id = repo.repoId.raw.trim()
                if (id.isEmpty()) continue
                val prev = byId[id]
                val label = repo.label.trim().ifEmpty { prev?.label ?: id }
                val count = (prev?.count ?: 0) + pg.counts.total
                byId[id] = WorkspaceFilterOption(id = id, label = label, count = count)
            }
        }
        return byId.values.sortedBy { it.label.lowercase(Locale.ROOT) }
    }

    fun collectDirectionScopedTaskIds(
        directionId: String?,
        board: TodoBoardProjection?,
    ): Set<String>? {
        val clean = directionId?.trim().orEmpty()
        if (clean.isEmpty()) return null
        val ids = LinkedHashSet<String>()
        for (dg in board?.directionGroups.orEmpty()) {
            if (dg.directionId.raw.trim() == clean) {
                dg.todoIds.forEach { ids.add(it.raw) }
            }
        }
        return ids
    }

    fun filterDecisionGroupsByTasks(
        data: WorkspaceDecisionGroups,
        scopedTaskIds: Set<String>?,
    ): WorkspaceDecisionGroups {
        if (scopedTaskIds == null) return data
        val filtered = mutableListOf<WorkspaceDecisionGroup>()
        var total = 0
        for (group in data.groups) {
            val items = group.items.filter { it.taskId in scopedTaskIds }
            if (items.isEmpty()) continue
            filtered.add(group.copy(items = items, count = items.size))
            total += items.size
        }
        return WorkspaceDecisionGroups(groups = filtered, totalPending = total)
    }

    fun sharedDecisionOptions(selectedItems: List<WorkspacePendingDecision>): List<String> {
        if (selectedItems.isEmpty()) return emptyList()
        val first = selectedItems.first().ask.options.orEmpty()
            .mapNotNull { it.label.trim().takeIf(String::isNotEmpty) }
            .distinct()
        if (first.isEmpty()) return emptyList()
        return first.filter { label ->
            selectedItems.all { item ->
                item.ask.options.orEmpty().any { opt -> opt.label.trim() == label }
            }
        }
    }

    fun buildDecisionBatchAnswers(
        selectedItems: List<WorkspacePendingDecision>,
        option: String?,
        reply: String?,
    ): List<WorkspaceDecisionAnswer> {
        val cleanOption = option?.trim()?.takeIf { it.isNotEmpty() }
        val cleanReply = reply?.trim()?.takeIf { it.isNotEmpty() }
        if (cleanOption == null && cleanReply == null) return emptyList()
        return selectedItems.map { item ->
            WorkspaceDecisionAnswer(
                taskId = item.taskId,
                expectedAskId = item.askId,
                expectedAskedAt = item.askedAt,
                option = cleanOption,
                reply = cleanReply,
            )
        }
    }

    fun filterWriteConflictsByTasks(
        conflicts: List<WorkspaceWriteConflict>,
        scopedTaskIds: Set<String>?,
    ): List<WorkspaceWriteConflict> {
        if (scopedTaskIds == null) return conflicts
        return conflicts.filter { it.taskA in scopedTaskIds || it.taskB in scopedTaskIds }
    }

    fun filterMergeTrainByTasks(
        snapshot: WorkspaceMergeTrainSnapshot,
        scopedTaskIds: Set<String>?,
    ): WorkspaceMergeTrainSnapshot {
        if (scopedTaskIds == null) return snapshot
        val repos = snapshot.repos.mapNotNull { repo ->
            val head = repo.head?.takeIf { it.todoId in scopedTaskIds }
            val queue = repo.queue.filter { it.todoId in scopedTaskIds }
            if (head == null && queue.isEmpty()) null else WorkspaceMergeTrainRepoQueue(repo.repoKey, head, queue)
        }
        val byTodo = snapshot.byTodo.filterKeys { it in scopedTaskIds }
        return WorkspaceMergeTrainSnapshot(repos = repos, byTodo = byTodo)
    }

    fun mergeTrainItemCount(snapshot: WorkspaceMergeTrainSnapshot): Int =
        snapshot.repos.sumOf { repo -> (if (repo.head != null) 1 else 0) + repo.queue.size }

    fun mergeHistoryItems(
        existing: List<WorkspaceHistoryItem>,
        incoming: List<WorkspaceHistoryItem>,
    ): List<WorkspaceHistoryItem> {
        if (incoming.isEmpty()) return existing
        val out = existing.toMutableList()
        val indexById = HashMap<String, Int>(out.size)
        out.forEachIndexed { idx, item ->
            if (item.id.isNotBlank()) indexById[item.id] = idx
        }
        for (item in incoming) {
            if (item.id.isBlank()) continue
            val existingIdx = indexById[item.id]
            if (existingIdx != null) {
                out[existingIdx] = item
            } else {
                indexById[item.id] = out.size
                out.add(item)
            }
        }
        return out
    }
}

data class TaskWorkspaceUiState(
    val tab: WorkspaceTab = WorkspaceTab.Board,
    val grouping: WorkspaceGrouping = WorkspaceGrouping.Direction,
    val searchQuery: String = "",
    val selectedDirectionId: String? = null,
    val selectedRepositoryIds: Set<String> = emptySet(),
    val staleOnly: Boolean = false,
    val boardLoading: Boolean = true,
    val boardRefreshing: Boolean = false,
    val boardOutcome: TaskWorkspaceOutcome<TodoBoardProjection>? = null,
    val lastBoard: TodoBoardProjection? = null,
    val directions: List<WorkspaceDirectionItem> = emptyList(),
    val repositories: List<WorkspaceRepositoryItem> = emptyList(),
    val profile: WorkspaceProfileResponse? = null,
    val taskSummaries: Map<String, TaskSummary> = emptyMap(),
    val historyExpanded: Boolean = false,
    val historyStatus: WorkspaceHistoryStatus = WorkspaceHistoryStatus.Done,
    val historyItems: List<WorkspaceHistoryItem> = emptyList(),
    val historyTotalCount: Int = 0,
    val historyNextCursor: String? = null,
    val historyLoading: Boolean = false,
    val historyError: String? = null,
    val decisionsLoading: Boolean = false,
    val decisionsOutcome: TaskWorkspaceOutcome<WorkspaceDecisionGroups>? = null,
    val selectedDecisionTaskIds: Set<String> = emptySet(),
    val decisionSubmitting: Boolean = false,
    val decisionReceipt: WorkspaceDecisionReceipt? = null,
    val decisionError: String? = null,
    val conflictsLoading: Boolean = false,
    val conflictsOutcome: TaskWorkspaceOutcome<WorkspaceWriteConflicts>? = null,
    val mergeTrainLoading: Boolean = false,
    val mergeTrainOutcome: TaskWorkspaceOutcome<WorkspaceMergeTrainSnapshot>? = null,
    val mutationBusy: Boolean = false,
    val mutationConflict: String? = null,
    val mutationError: String? = null,
    val activeHierarchy: WorkspaceHierarchy? = null,
    val hierarchyLoading: Boolean = false,
    val hierarchyError: String? = null,
) {
    val activeFilterCount: Int
        get() = (if (!selectedDirectionId.isNullOrBlank()) 1 else 0) +
            selectedRepositoryIds.size +
            (if (staleOnly) 1 else 0)

    val effectiveBoard: TodoBoardProjection?
        get() = (boardOutcome as? TaskWorkspaceOutcome.Loaded)?.value ?: lastBoard

    val scopedTaskIds: Set<String>?
        get() = TaskWorkspaceProjection.collectDirectionScopedTaskIds(selectedDirectionId, effectiveBoard)

    val scopedDecisions: WorkspaceDecisionGroups?
        get() = (decisionsOutcome as? TaskWorkspaceOutcome.Loaded)?.value?.let {
            TaskWorkspaceProjection.filterDecisionGroupsByTasks(it, scopedTaskIds)
        }

    val scopedConflicts: List<WorkspaceWriteConflict>
        get() = (conflictsOutcome as? TaskWorkspaceOutcome.Loaded)?.value?.conflicts?.let {
            TaskWorkspaceProjection.filterWriteConflictsByTasks(it, scopedTaskIds)
        }.orEmpty()

    val scopedMergeTrain: WorkspaceMergeTrainSnapshot?
        get() = (mergeTrainOutcome as? TaskWorkspaceOutcome.Loaded)?.value?.let {
            TaskWorkspaceProjection.filterMergeTrainByTasks(it, scopedTaskIds)
        }

    val pendingDecisionsBadge: Int
        get() = scopedDecisions?.totalPending ?: effectiveBoard?.pendingDecisions?.size ?: 0

    val governanceAlertBadge: Int
        get() = scopedConflicts.size

    fun resolveTaskTitle(taskId: String, fallback: String = taskId): String =
        taskSummaries[taskId]?.title?.raw?.trim()?.takeIf { it.isNotEmpty() } ?: fallback
}

/**
 * Stateful controller for [TaskWorkspaceScreen], keeping all network orchestration and
 * state reconciliation testable without Compose.
 */
class TaskWorkspaceModel(
    private val api: TaskWorkspaceApi,
    private val manager: String? = null,
    initialDirectionId: String? = null,
    initialGrouping: WorkspaceGrouping = WorkspaceGrouping.Direction,
    private val onPersistGrouping: (WorkspaceGrouping) -> Unit = {},
) {
    private val _state = MutableStateFlow(
        TaskWorkspaceUiState(
            grouping = initialGrouping,
            selectedDirectionId = initialDirectionId?.trim()?.takeIf { it.isNotEmpty() },
        ),
    )
    val state: StateFlow<TaskWorkspaceUiState> = _state.asStateFlow()

    fun selectTab(tab: WorkspaceTab) {
        _state.update { it.copy(tab = tab) }
    }

    fun selectGrouping(grouping: WorkspaceGrouping) {
        onPersistGrouping(grouping)
        _state.update { it.copy(grouping = grouping) }
    }

    fun updateSearch(query: String) {
        _state.update { it.copy(searchQuery = query) }
    }

    suspend fun selectDirection(directionId: String?) {
        val clean = directionId?.trim()?.takeIf { it.isNotEmpty() }
        _state.update { it.copy(selectedDirectionId = clean) }
        refreshBoardOnly()
        if (_state.value.historyExpanded) {
            loadHistory(reset = true)
        }
    }

    suspend fun toggleRepository(repoId: String) {
        val clean = repoId.trim()
        if (clean.isEmpty()) return
        _state.update { prev ->
            val next = if (clean in prev.selectedRepositoryIds) {
                prev.selectedRepositoryIds - clean
            } else {
                prev.selectedRepositoryIds + clean
            }
            prev.copy(selectedRepositoryIds = next)
        }
        refreshBoardOnly()
        if (_state.value.historyExpanded) {
            loadHistory(reset = true)
        }
    }

    suspend fun setStaleOnly(stale: Boolean) {
        _state.update { it.copy(staleOnly = stale) }
        refreshBoardOnly()
    }

    suspend fun clearFilters() {
        _state.update {
            it.copy(
                searchQuery = "",
                selectedDirectionId = null,
                selectedRepositoryIds = emptySet(),
                staleOnly = false,
            )
        }
        refreshBoardOnly()
        if (_state.value.historyExpanded) {
            loadHistory(reset = true)
        }
    }

    fun dismissMutationFeedback() {
        _state.update { it.copy(mutationConflict = null, mutationError = null, hierarchyError = null) }
    }

    fun dismissDecisionReceipt() {
        _state.update { it.copy(decisionReceipt = null, decisionError = null) }
    }

    suspend fun loadAll(active: Boolean) {
        if (!active) {
            _state.update {
                it.copy(
                    boardLoading = false,
                    boardRefreshing = false,
                    boardOutcome = TaskWorkspaceOutcome.Unavailable(),
                )
            }
            return
        }
        val hasPrevious = _state.value.effectiveBoard != null
        _state.update {
            it.copy(
                boardLoading = !hasPrevious,
                boardRefreshing = hasPrevious,
                decisionsLoading = it.decisionsOutcome == null,
                conflictsLoading = it.conflictsOutcome == null,
                mergeTrainLoading = it.mergeTrainOutcome == null,
                mutationConflict = null,
            )
        }
        val query = currentBoardQuery()
        coroutineScope {
            val boardDeferred = async { runWorkspaceCall { api.getBoard(query, manager) } }
            val directionsDeferred = async { runWorkspaceCall { api.getDirections(manager) } }
            val reposDeferred = async { runWorkspaceCall { api.getRepositories(manager) } }
            val profileDeferred = async { runWorkspaceCall { api.getWorkspaceProfile(manager) } }
            val tasksDeferred = async { runWorkspaceCall { api.getOpenTasks(limit = 200, manager = manager) } }
            val decisionsDeferred = async { runWorkspaceCall { api.getDecisionGroups(manager) } }
            val conflictsDeferred = async { runWorkspaceCall { api.getWriteConflicts(manager = manager) } }
            val mergeTrainDeferred = async { runWorkspaceCall { api.getMergeTrain(manager) } }

            val boardResult = boardDeferred.await()
            val directionsResult = directionsDeferred.await()
            val reposResult = reposDeferred.await()
            val profileResult = profileDeferred.await()
            val tasksResult = tasksDeferred.await()
            val decisionsResult = decisionsDeferred.await()
            val conflictsResult = conflictsDeferred.await()
            val mergeTrainResult = mergeTrainDeferred.await()

            _state.update { prev ->
                val loadedBoard = (boardResult as? TaskWorkspaceOutcome.Loaded)?.value
                val nextSummaries = if (tasksResult is TaskWorkspaceOutcome.Loaded) {
                    prev.taskSummaries + tasksResult.value.tasks.associateBy { it.id.raw }
                } else {
                    prev.taskSummaries
                }
                val liveDecisionIds = (decisionsResult as? TaskWorkspaceOutcome.Loaded)?.value
                    ?.groups?.flatMap { g -> g.items.map { it.taskId } }?.toSet()
                val keptSelection = if (liveDecisionIds != null) {
                    prev.selectedDecisionTaskIds.filterTo(LinkedHashSet()) { it in liveDecisionIds }
                } else {
                    prev.selectedDecisionTaskIds
                }
                prev.copy(
                    boardLoading = false,
                    boardRefreshing = false,
                    boardOutcome = boardResult,
                    lastBoard = loadedBoard ?: prev.lastBoard,
                    directions = (directionsResult as? TaskWorkspaceOutcome.Loaded)?.value?.directions ?: prev.directions,
                    repositories = (reposResult as? TaskWorkspaceOutcome.Loaded)?.value?.repositories ?: prev.repositories,
                    profile = (profileResult as? TaskWorkspaceOutcome.Loaded)?.value ?: prev.profile,
                    taskSummaries = nextSummaries,
                    decisionsLoading = false,
                    decisionsOutcome = decisionsResult,
                    selectedDecisionTaskIds = keptSelection,
                    conflictsLoading = false,
                    conflictsOutcome = conflictsResult,
                    mergeTrainLoading = false,
                    mergeTrainOutcome = mergeTrainResult,
                )
            }
        }
        if (_state.value.historyExpanded) {
            loadHistory(reset = true)
        }
    }

    suspend fun refreshBoardOnly() {
        val hasPrevious = _state.value.effectiveBoard != null
        _state.update { it.copy(boardLoading = !hasPrevious, boardRefreshing = hasPrevious) }
        val result = runWorkspaceCall { api.getBoard(currentBoardQuery(), manager) }
        _state.update { prev ->
            val loaded = (result as? TaskWorkspaceOutcome.Loaded)?.value
            prev.copy(
                boardLoading = false,
                boardRefreshing = false,
                boardOutcome = result,
                lastBoard = loaded ?: prev.lastBoard,
            )
        }
    }

    suspend fun toggleHistoryExpanded() {
        val opening = !_state.value.historyExpanded
        _state.update { it.copy(historyExpanded = opening) }
        if (opening) {
            loadHistory(reset = true)
        }
    }

    suspend fun selectHistoryStatus(status: WorkspaceHistoryStatus) {
        if (status == _state.value.historyStatus && _state.value.historyItems.isNotEmpty()) return
        _state.update {
            it.copy(
                historyStatus = status,
                historyItems = emptyList(),
                historyNextCursor = null,
                historyError = null,
            )
        }
        loadHistory(reset = true)
    }

    suspend fun loadHistory(reset: Boolean) {
        val current = _state.value
        val cursor = if (reset) null else current.historyNextCursor
        if (!reset && cursor.isNullOrBlank()) return
        _state.update { it.copy(historyLoading = true, historyError = null) }
        val query = WorkspaceHistoryQuery(
            status = current.historyStatus,
            direction = current.selectedDirectionId,
            repositories = current.selectedRepositoryIds.toList(),
            search = current.searchQuery.trim().takeIf { it.isNotEmpty() },
            limit = DEFAULT_HISTORY_LIMIT,
            cursor = cursor,
        )
        when (val result = runWorkspaceCall { api.getHistory(query, manager) }) {
            is TaskWorkspaceOutcome.Loaded -> {
                _state.update { prev ->
                    val merged = if (reset) {
                        result.value.items
                    } else {
                        TaskWorkspaceProjection.mergeHistoryItems(prev.historyItems, result.value.items)
                    }
                    prev.copy(
                        historyLoading = false,
                        historyItems = merged,
                        historyTotalCount = result.value.totalCount,
                        historyNextCursor = result.value.nextCursor?.takeIf { it.isNotBlank() },
                        historyError = null,
                    )
                }
            }
            is TaskWorkspaceOutcome.Unavailable -> _state.update {
                it.copy(historyLoading = false, historyError = result.message ?: "unavailable")
            }
            is TaskWorkspaceOutcome.Offline -> _state.update {
                it.copy(historyLoading = false, historyError = result.message ?: "offline")
            }
            is TaskWorkspaceOutcome.Conflict -> _state.update {
                it.copy(historyLoading = false, historyError = result.message ?: "conflict")
            }
            is TaskWorkspaceOutcome.Failed -> _state.update {
                it.copy(historyLoading = false, historyError = result.message ?: result.error.message ?: "error")
            }
        }
    }

    suspend fun loadHierarchy(taskId: String) {
        _state.update { it.copy(hierarchyLoading = true, hierarchyError = null, activeHierarchy = null) }
        when (val res = runWorkspaceCall { api.getHierarchy(taskId, manager) }) {
            is TaskWorkspaceOutcome.Loaded -> {
                _state.update { prev ->
                    val extra = buildMap {
                        res.value.parent?.let { put(it.id.raw, it) }
                        res.value.childItems.forEach { put(it.id.raw, it) }
                    }
                    prev.copy(
                        hierarchyLoading = false,
                        activeHierarchy = res.value,
                        taskSummaries = prev.taskSummaries + extra,
                    )
                }
            }
            is TaskWorkspaceOutcome.Conflict -> _state.update {
                it.copy(hierarchyLoading = false, mutationConflict = res.message ?: "")
            }
            is TaskWorkspaceOutcome.Unavailable -> _state.update {
                it.copy(hierarchyLoading = false, hierarchyError = res.message)
            }
            is TaskWorkspaceOutcome.Offline -> _state.update {
                it.copy(hierarchyLoading = false, hierarchyError = res.message)
            }
            is TaskWorkspaceOutcome.Failed -> _state.update {
                it.copy(hierarchyLoading = false, hierarchyError = res.message ?: res.error.message)
            }
        }
    }

    suspend fun reorganizeTask(
        taskId: String,
        directionId: String,
        includeChildren: Boolean = false,
    ): Boolean {
        _state.update { it.copy(mutationBusy = true, mutationConflict = null, mutationError = null) }
        val req = WorkspaceReorganizeRequest(
            ids = listOf(taskId),
            directionId = directionId,
            includeChildren = if (includeChildren) true else null,
        )
        return handleMutationOutcome(runWorkspaceCall { api.reorganize(req, manager) })
    }

    suspend fun setTaskParent(taskId: String, parentTaskId: String): Boolean {
        _state.update { it.copy(mutationBusy = true, mutationConflict = null, mutationError = null) }
        val ok = handleMutationOutcome(runWorkspaceCall { api.setParent(taskId, parentTaskId, manager) })
        if (ok) loadHierarchy(taskId)
        return ok
    }

    suspend fun detachTaskParent(taskId: String): Boolean {
        _state.update { it.copy(mutationBusy = true, mutationConflict = null, mutationError = null) }
        val ok = handleMutationOutcome(runWorkspaceCall { api.detachParent(taskId, manager) })
        if (ok) loadHierarchy(taskId)
        return ok
    }

    suspend fun splitTask(taskId: String, request: WorkspaceSplitRequest): Boolean {
        _state.update { it.copy(mutationBusy = true, mutationConflict = null, mutationError = null) }
        return handleMutationOutcome(runWorkspaceCall { api.splitTask(taskId, request, manager) })
    }

    suspend fun mergeTask(targetId: String, request: WorkspaceMergeRequest): Boolean {
        _state.update { it.copy(mutationBusy = true, mutationConflict = null, mutationError = null) }
        return handleMutationOutcome(runWorkspaceCall { api.mergeTasks(targetId, request, manager) })
    }

    fun toggleDecisionItem(taskId: String) {
        _state.update { prev ->
            val next = if (taskId in prev.selectedDecisionTaskIds) {
                prev.selectedDecisionTaskIds - taskId
            } else {
                prev.selectedDecisionTaskIds + taskId
            }
            prev.copy(selectedDecisionTaskIds = next, decisionError = null)
        }
    }

    fun toggleDecisionGroup(taskIds: List<String>) {
        _state.update { prev ->
            val allSelected = taskIds.isNotEmpty() && taskIds.all { it in prev.selectedDecisionTaskIds }
            val next = if (allSelected) {
                prev.selectedDecisionTaskIds - taskIds.toSet()
            } else {
                prev.selectedDecisionTaskIds + taskIds
            }
            prev.copy(selectedDecisionTaskIds = next, decisionError = null)
        }
    }

    suspend fun submitDecisionBatch(option: String?, reply: String?): WorkspaceDecisionReceipt? {
        val current = _state.value
        val itemsById = current.scopedDecisions?.groups.orEmpty()
            .flatMap { it.items }
            .associateBy { it.taskId }
        val selected = current.selectedDecisionTaskIds.mapNotNull { itemsById[it] }
        val answers = TaskWorkspaceProjection.buildDecisionBatchAnswers(selected, option, reply)
        if (answers.isEmpty()) return null
        return submitAnswers(answers)
    }

    suspend fun submitSingleDecisionOption(item: WorkspacePendingDecision, option: String): WorkspaceDecisionReceipt? =
        submitAnswers(
            listOf(
                WorkspaceDecisionAnswer(
                    taskId = item.taskId,
                    expectedAskId = item.askId,
                    expectedAskedAt = item.askedAt,
                    option = option,
                ),
            ),
        )

    private suspend fun submitAnswers(answers: List<WorkspaceDecisionAnswer>): WorkspaceDecisionReceipt? {
        if (answers.isEmpty() || answers.size > WORKSPACE_DECISION_BATCH_LIMIT) return null
        _state.update { it.copy(decisionSubmitting = true, decisionError = null, mutationConflict = null) }
        return when (val result = runWorkspaceCall { api.submitDecisionBatch(WorkspaceDecisionBatch(answers), manager) }) {
            is TaskWorkspaceOutcome.Loaded -> {
                _state.update {
                    it.copy(
                        decisionSubmitting = false,
                        decisionReceipt = result.value,
                        decisionError = null,
                    )
                }
                loadAll(active = true)
                result.value
            }
            is TaskWorkspaceOutcome.Conflict -> {
                _state.update {
                    it.copy(
                        decisionSubmitting = false,
                        mutationConflict = result.message ?: "",
                    )
                }
                null
            }
            is TaskWorkspaceOutcome.Unavailable -> {
                _state.update { it.copy(decisionSubmitting = false, decisionError = result.message) }
                null
            }
            is TaskWorkspaceOutcome.Offline -> {
                _state.update { it.copy(decisionSubmitting = false, decisionError = result.message) }
                null
            }
            is TaskWorkspaceOutcome.Failed -> {
                _state.update {
                    it.copy(decisionSubmitting = false, decisionError = result.message ?: result.error.message)
                }
                null
            }
        }
    }

    private suspend fun <T> handleMutationOutcome(outcome: TaskWorkspaceOutcome<T>): Boolean {
        return when (outcome) {
            is TaskWorkspaceOutcome.Loaded -> {
                _state.update { it.copy(mutationBusy = false, mutationConflict = null, mutationError = null) }
                loadAll(active = true)
                true
            }
            is TaskWorkspaceOutcome.Conflict -> {
                _state.update {
                    it.copy(
                        mutationBusy = false,
                        mutationConflict = outcome.message ?: "",
                    )
                }
                false
            }
            is TaskWorkspaceOutcome.Unavailable -> {
                _state.update { it.copy(mutationBusy = false, mutationError = outcome.message) }
                false
            }
            is TaskWorkspaceOutcome.Offline -> {
                _state.update { it.copy(mutationBusy = false, mutationError = outcome.message) }
                false
            }
            is TaskWorkspaceOutcome.Failed -> {
                _state.update {
                    it.copy(mutationBusy = false, mutationError = outcome.message ?: outcome.error.message)
                }
                false
            }
        }
    }

    private fun currentBoardQuery(): WorkspaceBoardQuery {
        val current = _state.value
        return WorkspaceBoardQuery(
            direction = current.selectedDirectionId,
            repositories = current.selectedRepositoryIds.toList(),
            includeOpenChildren = true,
            stale = current.staleOnly,
            staleHours = if (current.staleOnly) DEFAULT_STALE_HOURS.toDouble() else null,
        )
    }
}
