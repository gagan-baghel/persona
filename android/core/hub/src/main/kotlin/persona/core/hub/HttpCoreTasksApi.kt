package persona.core.hub

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import okhttp3.Response
import persona.core.contracts.DecisionReview
import persona.core.contracts.GroupKeys
import persona.core.contracts.JsonCodec
import persona.core.contracts.Todo
import persona.core.contracts.TodoDecision
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDecisionInput
import persona.core.contracts.api.CoreTaskDecisionWrite
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskFilter
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskHandoffInput
import persona.core.contracts.api.CoreTaskLink
import persona.core.contracts.api.CoreTaskLinkInput
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.safeCausalTraceUrl

class HttpCoreTasksApi(connection: OkHttpHubConnection) : CoreTasksApi {
    private val http = ManagerTaskHttp(connection)

    override suspend fun list(
        manager: TaskManagerID, query: CoreTaskQuery, cursor: TaskPageCursor?, ifNoneMatch: String?,
    ): ConditionalTaskRead<TaskList> {
        val params = buildMap {
            if (query.filter != CoreTaskFilter.All) put("filter", query.filter.wire)
            query.search?.takeIf { it.isNotBlank() }?.let { put("q", it) }
            query.limit?.let { put("limit", it.toString()) }
            cursor?.let { put("cursor", it.raw) }
        }
        return http.request(manager, Tasks, query = params, ifNoneMatch = ifNoneMatch) { response ->
            val validators = response.validators()
            if (response.code == 304) {
                ConditionalTaskRead.NotModified(validators.copy(etag = validators.etag ?: ifNoneMatch))
            } else {
                val page = response.decodeTaskBody<TaskList>()
                if (page.tasks.any { it.manager != manager }) throw HubFailure(HubError.Protocol)
                ConditionalTaskRead.Updated(page, validators)
            }
        }
    }

    override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?): ConditionalTaskRead<TaskRevision> =
        http.request(manager, Tasks + "revision", ifNoneMatch = ifNoneMatch?.raw) { response ->
            val validators = response.validators()
            if (response.code == 304) {
                ConditionalTaskRead.NotModified(
                    CoreTaskValidators(validators.etag ?: ifNoneMatch?.raw, validators.revision ?: ifNoneMatch),
                )
            } else {
                val revision = TaskRevision(response.decodeTaskField<String>("revision"))
                if (revision.raw.isBlank() || (validators.revision != null && validators.revision != revision)) {
                    throw HubFailure(HubError.Protocol)
                }
                ConditionalTaskRead.Updated(revision, validators.copy(revision = revision))
            }
        }

    override suspend fun detail(address: TaskAddress): CoreTaskDetail = read<CoreTaskDetail>(address).also {
        if (it.task.address != address) throw HubFailure(HubError.Protocol)
    }

    override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = read<CoreTaskTimeline>(address, "timeline").also {
        if (it.address != address) throw HubFailure(HubError.Protocol)
    }

    override suspend fun image(address: TaskAddress, imageId: String): ByteArray =
        http.request(address.manager, path(address, "images", imageId)) {
            it.body?.bytes() ?: throw HubFailure(HubError.Protocol)
        }

    override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite =
        http.request(manager, Tasks, "POST", body = encode(input), operationId = operationId) { response ->
            response.decodeTaskBody<CoreTaskWrite>().also {
                if (it.task.manager != manager) throw HubFailure(HubError.Protocol)
            }
        }

    override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite =
        change(address, "PATCH", body = encode(input))

    override suspend fun delete(address: TaskAddress) {
        http.request(address.manager, path(address), "DELETE", consume = ::checkOK)
    }

    override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite =
        change(address, if (seen) "PUT" else "DELETE", "seen")

    override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite =
        change(address, "PUT", "quiet", body = buildJsonObject { put("quiet", quiet) })

    override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance =
        http.request(address.manager, path(address, "accept"), "POST", body = encode(input), readTimeoutSeconds = 30) {
            it.decodeTaskBody<CoreTaskAcceptance>()
        }

    override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
        http.request(
            address.manager, path(address, "done-check"), "POST",
            body = buildJsonObject { put("apply", apply) }, readTimeoutSeconds = 100,
        ) { it.decodeTaskBody<CoreTaskDoneCheck>() }

    override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
        http.request(address.manager, path(address, "retry"), "POST", body = encode(input), readTimeoutSeconds = 30) {
            val todo = it.decodeTaskField<Todo>("todo")
            if (todo.id != address.id.raw) throw HubFailure(HubError.Protocol)
            todo.copy(manager = address.manager.raw)
        }

    override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> =
        http.request(address.manager, path(address, "gates")) { it.decodeTaskField("gates") }

    override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate {
        val (kind, target) = when (blocker) {
            is CoreTaskBlocker.Task -> "todo_done" to blocker.id.raw
            is CoreTaskBlocker.PullRequest -> "pr_merged" to blocker.url
            is CoreTaskBlocker.Manual -> "manual_wait" to blocker.note
        }
        val body = buildJsonObject {
            put("kind", kind)
            put("target", target)
        }
        return http.request(address.manager, path(address, "gates"), "POST", body = body) {
            it.decodeTaskField("gate")
        }
    }

    override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) {
        http.request(address.manager, path(address, "gates", blockerId.raw, "satisfy"), "POST", consume = ::checkOK)
    }

    override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) {
        http.request(address.manager, path(address, "gates", blockerId.raw), "DELETE", consume = ::checkOK)
    }

    override suspend fun answerAsk(
        address: TaskAddress,
        askId: String,
        input: TodoAskAnswer,
        operationId: String,
    ): TodoAskAnswered {
        require(askId.isNotBlank())
        require(operationId.isNotBlank())
        return http.request(
            address.manager,
            path(address, "asks", askId, "answer"),
            "POST",
            body = encode(input),
            operationId = operationId,
            readTimeoutSeconds = 30,
        ) { it.decodeTaskBody<TodoAskAnswered>() }
    }

    override suspend fun recordDecision(address: TaskAddress, input: CoreTaskDecisionInput): CoreTaskDecisionWrite {
        val question = input.question.trim()
        val choice = input.choice.trim()
        require(question.isNotEmpty() && choice.isNotEmpty())
        val body = buildJsonObject {
            put("question", question)
            put("choice", choice)
            input.reason?.trim()?.takeIf(String::isNotEmpty)?.let { put("reason", it) }
            input.supersedesId?.trim()?.takeIf(String::isNotEmpty)?.let { put("supersedes_id", it) }
            input.source?.trim()?.takeIf(String::isNotEmpty)?.let { put("source", it) }
        }
        return http.request(address.manager, path(address, "decisions"), "POST", body = body) {
            it.decodeTaskBody<CoreTaskDecisionWrite>()
        }
    }

    override suspend fun editDecisionSupersedes(
        address: TaskAddress,
        decisionId: String,
        supersedesId: String,
    ): TodoDecision {
        require(decisionId.isNotBlank())
        val body = buildJsonObject { put("supersedes_id", supersedesId.trim()) }
        return http.request(address.manager, path(address, "decisions", decisionId), "PATCH", body = body) {
            it.decodeTaskField<TodoDecision>("decision")
        }
    }

    override suspend fun addLink(address: TaskAddress, input: CoreTaskLinkInput): CoreTaskLink {
        val kind = input.kind.trim()
        val externalRef = input.externalRef.trim()
        require(kind.isNotEmpty() && externalRef.isNotEmpty())
        val safeUrl = input.url?.trim()?.takeIf(String::isNotEmpty)?.let { raw ->
            safeCausalTraceUrl(raw) ?: throw IllegalArgumentException("Link URL must be a valid HTTP(S) URL")
        }
        val body = buildJsonObject {
            put("kind", kind)
            put("external_ref", externalRef)
            put("role", input.role.wire)
            input.label?.trim()?.takeIf(String::isNotEmpty)?.let { put("label", it) }
            safeUrl?.let { put("url", it) }
        }
        return http.request(address.manager, path(address, "links"), "POST", body = body) {
            it.decodeTaskField<CoreTaskLink>("link")
        }
    }

    override suspend fun removeLink(address: TaskAddress, linkId: String) {
        val trimmed = linkId.trim()
        require(trimmed.isNotEmpty())
        http.request(
            address.manager,
            path(address, "links"),
            "DELETE",
            query = mapOf("id" to trimmed),
            consume = ::checkOK,
        )
    }

    override suspend fun dismissDecision(address: TaskAddress, reviewAt: String): DecisionReview {
        val trimmed = reviewAt.trim()
        require(trimmed.isNotEmpty())
        val body = buildJsonObject { put("review_at", trimmed) }
        return http.request(address.manager, path(address, "decision-dismiss"), "POST", body = body) {
            it.decodeTaskBody<DecisionReview>()
        }
    }

    override suspend fun undoDismissDecision(
        address: TaskAddress,
        reviewAt: String,
        dismissalId: String,
    ): DecisionReview {
        val trimmedReviewAt = reviewAt.trim()
        val trimmedDismissalId = dismissalId.trim()
        require(trimmedReviewAt.isNotEmpty() && trimmedDismissalId.isNotEmpty())
        val body = buildJsonObject {
            put("review_at", trimmedReviewAt)
            put("dismissal_id", trimmedDismissalId)
        }
        return http.request(address.manager, path(address, "decision-undo-dismiss"), "POST", body = body) {
            it.decodeTaskBody<DecisionReview>()
        }
    }

    override suspend fun handoff(address: TaskAddress, input: CoreTaskHandoffInput): TodoContextHandoff {
        val opId = input.operationId.trim()
        require(opId.isNotEmpty() && opId.length <= 128) { "operation_id must be 1..128 characters" }
        val machine = input.machine?.trim()?.takeIf(String::isNotEmpty)?.let { rawInput ->
            GroupKeys.raw(rawInput).trim().also { normalized ->
                require(normalized.isNotEmpty() && !normalized.startsWith(GroupKeys.SEPARATOR)) {
                    "machine must not be blank"
                }
            }
        }
        val launcher = input.launcher?.trim()?.takeIf(String::isNotEmpty)
        val tier = input.tier?.trim()?.takeIf(String::isNotEmpty)
        val model = input.model?.trim()?.takeIf(String::isNotEmpty)
        val effort = input.effort?.trim()?.takeIf(String::isNotEmpty)
        val speed = input.speed?.trim()?.takeIf(String::isNotEmpty)
        val prompt = input.prompt?.trim()?.takeIf(String::isNotEmpty)
        val permission = input.permission?.trim()?.takeIf(String::isNotEmpty)
        if (input.rerun) {
            require(
                tier != null &&
                    launcher == null &&
                    prompt == null &&
                    !input.regenerate &&
                    !input.deferOnMissingSources,
            ) { "rerun requires tier and forbids launcher, prompt, regenerate, and defer_on_missing_sources" }
        }
        require(launcher != null || tier != null) { "launcher or tier is required" }
        val body = buildJsonObject {
            put("operation_id", opId)
            machine?.let { put("machine", it) }
            launcher?.let { put("launcher", it) }
            tier?.let { put("tier", it) }
            model?.let { put("model", it) }
            effort?.let { put("effort", it) }
            speed?.let { put("speed", it) }
            prompt?.let { put("prompt", it) }
            permission?.let { put("permission", it) }
            if (input.preview) put("preview", true)
            if (input.rerun) put("rerun", true)
            if (input.regenerate) put("regenerate", true)
            if (input.deferOnMissingSources) put("defer_on_missing_sources", true)
        }
        return http.request(
            address.manager,
            path(address, "handoffs"),
            "POST",
            body = body,
            readTimeoutSeconds = 100,
        ) { it.decodeTaskField<TodoContextHandoff>("handoff") }
    }

    override suspend fun bindAgent(address: TaskAddress, machineId: String, sessionId: String) {
        val mid = GroupKeys.raw(machineId.trim()).trim()
        val sid = sessionId.trim()
        require(mid.isNotEmpty() && !mid.startsWith(GroupKeys.SEPARATOR) && sid.isNotEmpty()) {
            "machineId and sessionId must not be blank"
        }
        http.request(address.manager, path(address, "agents", mid, sid), "PUT", consume = ::checkOK)
    }

    override suspend fun unbindAgent(address: TaskAddress, machineId: String, sessionId: String) {
        val mid = GroupKeys.raw(machineId.trim()).trim()
        val sid = sessionId.trim()
        require(mid.isNotEmpty() && !mid.startsWith(GroupKeys.SEPARATOR) && sid.isNotEmpty()) {
            "machineId and sessionId must not be blank"
        }
        http.request(address.manager, path(address, "agents", mid, sid), "DELETE", consume = ::checkOK)
    }

    private suspend inline fun <reified T> read(address: TaskAddress, vararg suffix: String): T =
        http.request(address.manager, path(address, *suffix)) { it.decodeTaskBody<T>() }

    private suspend fun change(
        address: TaskAddress, method: String, vararg suffix: String, body: JsonObject? = null,
    ): CoreTaskWrite =
        http.request(address.manager, path(address, *suffix), method, body = body) { response ->
            response.decodeTaskBody<CoreTaskWrite>().also {
                if (it.task.address != address) throw HubFailure(HubError.Protocol)
            }
        }

    private fun checkOK(response: Response) {
        if (!response.decodeTaskField<Boolean>("ok")) throw HubFailure(HubError.Protocol)
    }

    private fun Response.validators() = CoreTaskValidators(
        header("ETag"), header("X-Persona-Tasks-Revision")?.let(::TaskRevision),
    )

    private fun path(address: TaskAddress, vararg suffix: String) = Tasks + address.id.raw + suffix

    private inline fun <reified T> encode(value: T) = JsonCodec.encodeToJsonElement(value).jsonObject

    private companion object {
        val Tasks = listOf("tasks")
    }
}
