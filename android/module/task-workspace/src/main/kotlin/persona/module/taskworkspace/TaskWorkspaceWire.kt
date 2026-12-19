package persona.module.taskworkspace

import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TodoDecisionAsk
import persona.core.contracts.generated.TodoDecisionCauseKind

/**
 * Wire types for the Task Workspace module (`/api/v1/modules/task-workspace/`, Refs #19908).
 * Matches `server/internal/modules/task-workspace/` and `server/internal/assistantwire/` exactly.
 * All closed enums preserve an `Unknown` fallback so newer hubs remain forward-compatible.
 */
@OptIn(ExperimentalSerializationApi::class)
internal val TaskWorkspaceJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = false
    coerceInputValues = true
}

const val WORKSPACE_DECISION_BATCH_LIMIT = 50
const val DEFAULT_STALE_HOURS = 72
const val DEFAULT_HISTORY_LIMIT = 20

enum class WorkspaceHistoryStatus(val wire: String) {
    Done("done"),
    Cancelled("cancelled"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceHistoryStatus =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceConflictLayer(val wire: String) {
    Static("static"),
    Runtime("runtime"),
    Both("both"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceConflictLayer =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceConflictAction(val wire: String) {
    Serialize("serialize"),
    WarnOverridden("warn_overridden"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceConflictAction =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceMergeTrainState(val wire: String) {
    Queued("queued"),
    Active("active"),
    AwaitingApproval("awaiting_approval"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceMergeTrainState =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceMergeTrainReviewPolicy(val wire: String) {
    HumanReviewRequired("human_review_required"),
    AutoMerge("auto_merge"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceMergeTrainReviewPolicy =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceDecisionErrorCode(val wire: String) {
    AskFenceRequired("ask_fence_required"),
    AskStale("ask_stale"),
    SendInDoubt("send_in_doubt"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceDecisionErrorCode =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WorkspaceSplitPriority(val wire: String) {
    High("high"),
    Normal("normal"),
    Low("low"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WorkspaceSplitPriority =
            entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

data class WorkspaceBoardQuery(
    val direction: String? = null,
    val repositories: List<String> = emptyList(),
    val includeOpenChildren: Boolean = true,
    val stale: Boolean = false,
    val staleHours: Double? = null,
)

data class WorkspaceHistoryQuery(
    val status: WorkspaceHistoryStatus = WorkspaceHistoryStatus.Done,
    val direction: String? = null,
    val repositories: List<String> = emptyList(),
    val search: String? = null,
    val limit: Int = DEFAULT_HISTORY_LIMIT,
    val cursor: String? = null,
)

@Serializable
data class WorkspaceHistoryItem(
    val id: String = "",
    val title: String = "",
    @SerialName("phase") val rawPhase: String = "",
    @SerialName("updated_at") val updatedAt: String = "",
    @SerialName("direction_id") val directionId: String = "",
    @SerialName("direction_label") val directionLabel: String = "",
    @SerialName("part_of") val partOf: String = "",
    @SerialName("parent_title") val parentTitle: String = "",
) {
    val phase: WorkspaceHistoryStatus get() = WorkspaceHistoryStatus.parse(rawPhase)
}

@Serializable
data class WorkspaceHistoryPage(
    val items: List<WorkspaceHistoryItem> = emptyList(),
    @SerialName("total_count") val totalCount: Int = 0,
    @SerialName("next_cursor") val nextCursor: String? = null,
)

@Serializable
data class WorkspaceDirectionItem(
    val id: String = "",
    val name: String = "",
    val title: String = "",
    val project: String = "",
    val at: String? = null,
    @SerialName("ended_at") val endedAt: String? = null,
    val external: Boolean = false,
    val notes: String? = null,
    @SerialName("notes_at") val notesAt: String? = null,
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
) {
    val displayName: String
        get() = name.trim().ifEmpty { title.trim().ifEmpty { id } }

    val isEnded: Boolean
        get() = !endedAt.isNullOrBlank()
}

@Serializable
data class WorkspaceDirectionsResponse(
    val manager: String = "",
    val directions: List<WorkspaceDirectionItem> = emptyList(),
)

@Serializable
data class WorkspaceRulesWire(
    @SerialName("base_directory") val baseDirectory: String? = null,
    @SerialName("task_directory_template") val taskDirectoryTemplate: String? = null,
    @SerialName("branch_template") val branchTemplate: String? = null,
)

@Serializable
data class WorkspaceProfileResponse(
    val manager: String = "",
    @SerialName("workspace_rules") val rules: WorkspaceRulesWire = WorkspaceRulesWire(),
    @SerialName("effective_workspace_rules") val effectiveRules: WorkspaceRulesWire = WorkspaceRulesWire(),
    @SerialName("system_defaults") val systemDefaults: WorkspaceRulesWire = WorkspaceRulesWire(),
    @SerialName("workspace_naming_version") val namingVersion: String = "",
    @SerialName("task_workspace_preference") val preference: String = "",
)

@Serializable
data class WorkspaceRepositoryItem(
    val id: String = "",
    val name: String? = null,
    val path: String? = null,
    @SerialName("canonical_url") val canonicalUrl: String? = null,
    val provider: String? = null,
    @SerialName("provider_name") val providerName: String? = null,
) {
    val displayName: String
        get() = name?.trim()?.takeIf { it.isNotEmpty() }
            ?: path?.trim()?.takeIf { it.isNotEmpty() }
            ?: canonicalUrl?.trim()?.takeIf { it.isNotEmpty() }
            ?: id
}

@Serializable
data class WorkspaceRepositoriesResponse(
    val repositories: List<WorkspaceRepositoryItem> = emptyList(),
)

@Serializable
data class WorkspaceHierarchyLink(
    @SerialName("task_id") val taskId: String = "",
    @SerialName("part_of") val partOf: String = "",
)

@Serializable
data class WorkspaceHierarchy(
    @SerialName("task_id") val taskId: String = "",
    @SerialName("part_of") val partOf: String = "",
    val children: List<String> = emptyList(),
    val parent: TaskSummary? = null,
    @SerialName("child_items") val childItems: List<TaskSummary> = emptyList(),
)

@Serializable
internal data class WorkspaceHierarchySetBody(
    @SerialName("part_of") val partOf: String,
)

@Serializable
data class WorkspaceReorganizeRequest(
    val ids: List<String>,
    @SerialName("part_of") val partOf: String? = null,
    @SerialName("direction_id") val directionId: String? = null,
    @SerialName("include_children") val includeChildren: Boolean? = null,
    @SerialName("transfer_supervision") val transferSupervision: Boolean? = null,
)

@Serializable
data class WorkspaceReorganizedTask(
    val id: String = "",
    val title: String = "",
    @SerialName("part_of") val partOf: String = "",
    @SerialName("direction_id") val directionId: String = "",
)

@Serializable
data class WorkspaceReorganizeResult(
    val updated: List<WorkspaceReorganizedTask> = emptyList(),
    @SerialName("transferred_ids") val transferredIds: List<String> = emptyList(),
)

@Serializable
data class WorkspaceSplitChild(
    val title: String,
    val notes: String? = null,
    val priority: String? = null,
    @SerialName("after_indices") val afterIndices: List<Int>? = null,
    val after: List<String>? = null,
    @SerialName("move_blocker_ids") val moveBlockerIds: List<String>? = null,
    @SerialName("copy_repo_links") val copyRepoLinks: Boolean? = null,
)

@Serializable
data class WorkspaceSplitRequest(
    val children: List<WorkspaceSplitChild>,
)

@Serializable
data class WorkspaceSplitChildResult(
    val id: String = "",
    val title: String = "",
    val after: List<String> = emptyList(),
)

@Serializable
data class WorkspaceSplitResult(
    @SerialName("source_id") val sourceId: String = "",
    val children: List<WorkspaceSplitChildResult> = emptyList(),
    @SerialName("moved_blockers") val movedBlockers: Int = 0,
)

@Serializable
data class WorkspaceMergeRequest(
    @SerialName("source_id") val sourceId: String,
    @SerialName("force_with_active_agent") val forceWithActiveAgent: Boolean? = null,
)

@Serializable
data class WorkspaceMergeResult(
    @SerialName("target_id") val targetId: String = "",
    @SerialName("source_id") val sourceId: String = "",
    @SerialName("reparented_children") val reparentedChildren: List<String> = emptyList(),
    @SerialName("transferred_blockers") val transferredBlockers: Int = 0,
    @SerialName("transferred_links") val transferredLinks: Int = 0,
)

@Serializable
data class WorkspacePendingDecision(
    @SerialName("task_id") val taskId: String = "",
    @SerialName("ask_id") val askId: String = "",
    @SerialName("asked_at") val askedAt: String = "",
    val ask: TodoDecisionAsk = TodoDecisionAsk(),
)

@Serializable
data class WorkspaceDecisionGroup(
    val key: String = "",
    @SerialName("cause_kind") val causeKind: TodoDecisionCauseKind = TodoDecisionCauseKind.Unknown(""),
    val label: String = "",
    val url: String? = null,
    val items: List<WorkspacePendingDecision> = emptyList(),
    val count: Int = 0,
)

@Serializable
data class WorkspaceDecisionGroups(
    val groups: List<WorkspaceDecisionGroup> = emptyList(),
    @SerialName("total_pending") val totalPending: Int = 0,
)

@Serializable
data class WorkspaceDecisionAnswer(
    @SerialName("task_id") val taskId: String,
    @SerialName("expected_ask_id") val expectedAskId: String,
    @SerialName("expected_asked_at") val expectedAskedAt: String,
    val option: String? = null,
    val reply: String? = null,
)

@Serializable
data class WorkspaceDecisionBatch(
    val items: List<WorkspaceDecisionAnswer>,
)

@Serializable
data class WorkspaceDecisionFailure(
    val status: Int = 0,
    @SerialName("code") val rawCode: String? = null,
    val message: String = "",
) {
    val code: WorkspaceDecisionErrorCode get() = WorkspaceDecisionErrorCode.parse(rawCode)
}

@Serializable
data class WorkspaceDecisionResult(
    @SerialName("task_id") val taskId: String = "",
    val ok: Boolean = false,
    val error: WorkspaceDecisionFailure? = null,
)

@Serializable
data class WorkspaceDecisionReceipt(
    val results: List<WorkspaceDecisionResult> = emptyList(),
    val succeeded: Int = 0,
    val failed: Int = 0,
)

@Serializable
data class WorkspaceWriteConflict(
    @SerialName("task_a") val taskA: String = "",
    @SerialName("task_b") val taskB: String = "",
    @SerialName("repo_key") val repoKey: String = "",
    @SerialName("layer") val rawLayer: String = "",
    @SerialName("action") val rawAction: String = "",
    @SerialName("static_overlaps") val staticOverlaps: List<String> = emptyList(),
    @SerialName("runtime_files") val runtimeFiles: List<String> = emptyList(),
) {
    val layer: WorkspaceConflictLayer get() = WorkspaceConflictLayer.parse(rawLayer)
    val action: WorkspaceConflictAction get() = WorkspaceConflictAction.parse(rawAction)
}

@Serializable
data class WorkspaceWriteConflicts(
    val conflicts: List<WorkspaceWriteConflict> = emptyList(),
)

@Serializable
data class WorkspaceMergeTrainItem(
    @SerialName("todo_id") val todoId: String = "",
    @SerialName("pr_number") val prNumber: Int? = null,
    @SerialName("pr_url") val prUrl: String? = null,
    @SerialName("state") val rawState: String = "",
    @SerialName("policy") val rawPolicy: String = "",
    val approved: Boolean = false,
    val position: Int = 0,
    val conflicts: Boolean = false,
    @SerialName("head_oid") val headOid: String? = null,
    @SerialName("checked_at") val checkedAt: String? = null,
) {
    val state: WorkspaceMergeTrainState get() = WorkspaceMergeTrainState.parse(rawState)
    val policy: WorkspaceMergeTrainReviewPolicy get() = WorkspaceMergeTrainReviewPolicy.parse(rawPolicy)
}

@Serializable
data class WorkspaceMergeTrainRepoQueue(
    @SerialName("repo_key") val repoKey: String = "",
    val head: WorkspaceMergeTrainItem? = null,
    val queue: List<WorkspaceMergeTrainItem> = emptyList(),
)

@Serializable
data class WorkspaceMergeTrainTodoBadge(
    @SerialName("repo_key") val repoKey: String = "",
    val position: Int = 0,
    @SerialName("ahead_pr_url") val aheadPrUrl: String? = null,
    @SerialName("state") val rawState: String = "",
) {
    val state: WorkspaceMergeTrainState get() = WorkspaceMergeTrainState.parse(rawState)
}

@Serializable
data class WorkspaceMergeTrainSnapshot(
    val repos: List<WorkspaceMergeTrainRepoQueue> = emptyList(),
    @SerialName("by_todo") val byTodo: Map<String, WorkspaceMergeTrainTodoBadge> = emptyMap(),
)
