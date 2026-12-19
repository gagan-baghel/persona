package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonEncoder
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import persona.core.contracts.DecisionReview
import persona.core.contracts.Supervision
import persona.core.contracts.TaskBrief
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoCheck
import persona.core.contracts.TodoDecision
import persona.core.contracts.TodoDelivery
import persona.core.contracts.TodoImage
import persona.core.contracts.generated.CoreTaskPrerequisite
import persona.core.contracts.generated.TaskExternalRun
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoRecap
import persona.core.contracts.generated.TodoResult
import persona.core.contracts.generated.TodoRound

@Serializable
data class CoreTaskDetail(
    val task: CoreTaskDetailRow,
    val criteria: List<Criterion>,
    val rounds: List<TodoRound>,
    val decisions: List<TodoDecision>,
    val results: List<TodoResult> = emptyList(),
    val recap: TodoRecap? = null,
    val links: List<CoreTaskLink> = emptyList(),
    val gates: List<CoreTaskGate> = emptyList(),
    /** The open tasks waiting on this one. The server sends the current titles. */
    val blocks: List<CoreTaskPrerequisite> = emptyList(),
    val handoffs: List<TodoContextHandoff> = emptyList(),
) {
    @Serializable
    data class Criterion(
        val criterion: String,
        val state: State = State.Unknown,
        val evidence: String? = null,
        val change: String? = null,
        @SerialName("changed_at") val changedAt: String? = null,
    ) {
        @Serializable
        enum class State {
            @SerialName("met") Met,
            @SerialName("not_met") NotMet,
            @SerialName("unchecked") Unchecked,
            @SerialName("dropped") Dropped,
            Unknown,
        }
    }
}

@Serializable(with = CoreTaskDetailRowSerializer::class)
data class CoreTaskDetailRow(val summary: TaskSummary, val content: CoreTaskContent) {
    val address: TaskAddress get() = TaskAddress(summary)
}

/** Detail fields alongside the flat generated summary on the wire. */
@Serializable
data class CoreTaskContent(
    val notes: String,
    @SerialName("created_at") val createdAt: String,
    @SerialName("done_at") val doneAt: String? = null,
    @SerialName("done_by") val doneBy: String? = null,
    @SerialName("done_reason") val doneReason: String? = null,
    @SerialName("cancelled_at") val cancelledAt: String? = null,
    @SerialName("cancelled_reason") val cancelledReason: String? = null,
    @SerialName("reopened_at") val reopenedAt: String? = null,
    @SerialName("seen_at") val seenAt: String? = null,
    val quiet: Boolean,
    val agents: List<TodoAgent> = emptyList(),
    val images: List<TodoImage> = emptyList(),
    val brief: TaskBrief? = null,
    val supervision: Supervision? = null,
    val ask: TodoAsk? = null,
    @SerialName("decision_review") val decisionReview: DecisionReview? = null,
    val delivery: TodoDelivery? = null,
    val check: TodoCheck? = null,
    val stage: String? = null,
    @SerialName("stage_kind") val stageKind: String? = null,
    @SerialName("plan_id") val planId: String? = null,
    val origin: String? = null,
    @SerialName("external_run") val externalRun: TaskExternalRun? = null,
    @SerialName("start_error") val startError: String? = null,
    @SerialName("start_failure") val startFailure: CoreTaskStartFailure? = null,
    @SerialName("retry_with") val retryWith: List<String> = emptyList(),
)

internal object CoreTaskDetailRowSerializer : KSerializer<CoreTaskDetailRow> {
    override val descriptor = JsonObject.serializer().descriptor

    override fun deserialize(decoder: Decoder): CoreTaskDetailRow {
        val input = decoder as JsonDecoder
        val row = input.decodeJsonElement()
        return CoreTaskDetailRow(
            input.json.decodeFromJsonElement(TaskSummary.serializer(), row),
            input.json.decodeFromJsonElement(CoreTaskContent.serializer(), row),
        )
    }

    override fun serialize(encoder: Encoder, value: CoreTaskDetailRow) {
        val output = encoder as JsonEncoder
        val summary = output.json.encodeToJsonElement(TaskSummary.serializer(), value.summary).jsonObject
        val content = output.json.encodeToJsonElement(CoreTaskContent.serializer(), value.content).jsonObject
        output.encodeJsonElement(JsonObject(summary + content))
    }
}

@Serializable
data class CoreTaskStartFailure(
    val code: String? = null,
    val args: Map<String, String> = emptyMap(),
    val machine: String? = null,
    val retry: Boolean,
)

@Serializable
data class CoreTaskLink(
    val id: String,
    val kind: String,
    val role: String,
    val label: String? = null,
    val url: String? = null,
    @SerialName("external_ref") val externalRef: String? = null,
    @SerialName("delivery_state") val deliveryState: String? = null,
)

@Serializable
data class CoreTaskGate(
    val id: TodoBlockerID,
    val kind: Kind = Kind.Unknown,
    val target: String,
    val state: State = State.Unknown,
    @SerialName("target_title") val targetTitle: String? = null,
    @SerialName("target_status") val targetStatus: TargetStatus = TargetStatus.Unknown,
) {
    @Serializable
    enum class Kind {
        @SerialName("todo_done") TaskDone,
        @SerialName("pr_merged") PullRequestMerged,
        @SerialName("manual_wait") Manual,
        Unknown,
    }

    @Serializable
    enum class State {
        @SerialName("active") Active,
        @SerialName("satisfied") Satisfied,
        @SerialName("cancelled") Cancelled,
        Unknown,
    }

    @Serializable
    enum class TargetStatus {
        @SerialName("open") Open,
        @SerialName("done") Done,
        @SerialName("cancelled") Cancelled,
        Unknown,
    }
}

/** Create a blocker without mixing a task ID, pull request URL, and the owner's note. */
sealed interface CoreTaskBlocker {
    data class Task(val id: TaskID) : CoreTaskBlocker
    data class PullRequest(val url: String) : CoreTaskBlocker
    data class Manual(val note: String) : CoreTaskBlocker
}

@Serializable
data class CoreTaskTimeline(val id: TaskID, val manager: TaskManagerID, val events: List<Event>) {
    val address: TaskAddress get() = TaskAddress(manager, id)

    @Serializable
    data class Event(
        val kind: Kind = Kind.Unknown,
        val at: String,
        @SerialName("cause_ref") val cause: Cause? = null,
    )

    @Serializable
    enum class Kind {
        @SerialName("created") Created,
        @SerialName("started") Started,
        @SerialName("delivered") Delivered,
        @SerialName("closed") Closed,
        @SerialName("cancelled") Cancelled,
        @SerialName("reopened") Reopened,
        Unknown,
    }

    @Serializable
    data class Cause(val kind: Kind = Kind.Unknown, val id: String) {
        @Serializable
        enum class Kind {
            @SerialName("task") Task,
            @SerialName("decision") Decision,
            @SerialName("gate") Gate,
            @SerialName("external_run") ExternalRun,
            Unknown,
        }
    }
}
