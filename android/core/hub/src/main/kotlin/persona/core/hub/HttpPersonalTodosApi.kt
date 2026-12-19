package persona.core.hub

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.PersonalTodoCalendar
import persona.core.contracts.api.PersonalTodoCalendarQuery
import persona.core.contracts.api.PersonalTodoCreate
import persona.core.contracts.api.PersonalTodoHandoffInput
import persona.core.contracts.api.PersonalTodoHandoffOffers
import persona.core.contracts.api.PersonalTodoHandoffReceipt
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodoPatch
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.api.PersonalTodosModule
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID

class HttpPersonalTodosApi(connection: OkHttpHubConnection) : PersonalTodosApi {
    private val http = ManagerTaskHttp(connection)

    override suspend fun list(manager: TaskManagerID): PersonalTodoPage =
        http.request(manager, Items) { it.decodeTaskBody<PersonalTodoPage>() }

    override suspend fun detail(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        item(manager, id)

    override suspend fun create(manager: TaskManagerID, input: PersonalTodoCreate): PersonalTodoItem =
        item(manager, method = "POST", body = buildJsonObject {
            JsonCodec.encodeToJsonElement(input.plan).jsonObject.forEach { (key, value) -> put(key, value) }
            put("title", input.title)
            input.notes?.let { put("notes", it) }
        })

    override suspend fun patch(manager: TaskManagerID, id: TodoID, input: PersonalTodoPatch): PersonalTodoItem =
        item(manager, id, "PATCH", body = buildJsonObject {
            JsonCodec.encodeToJsonElement(input.plan).jsonObject.forEach { (key, value) -> put(key, value) }
            input.title?.let { put("title", it) }
            input.notes?.let { put("notes", it) }
            input.done?.let { put("done", it) }
        })

    override suspend fun delete(manager: TaskManagerID, id: TodoID) {
        http.request(manager, Items + id.raw, "DELETE") { Unit }
    }

    override suspend fun markSomeday(manager: TaskManagerID, id: TodoID, until: String?): PersonalTodoItem =
        item(manager, id, "PUT", "someday", body = until?.let { buildJsonObject { put("until", it) } })

    override suspend fun clearSomeday(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        item(manager, id, "DELETE", "someday")

    override suspend fun restore(manager: TaskManagerID, id: TodoID): PersonalTodoItem =
        item(manager, id, "PUT", "restored")

    override suspend fun calendar(manager: TaskManagerID, query: PersonalTodoCalendarQuery): PersonalTodoCalendar {
        val params = buildMap {
            put("from", query.from.toString())
            put("to", query.to.toString())
            if (query.showDone) put("show_done", "true")
        }
        return http.request(manager, Module + "calendar", query = params) { it.decodeTaskBody<PersonalTodoCalendar>() }
    }

    override suspend fun delegate(manager: TaskManagerID, id: TodoID): TaskAddress =
        http.request(manager, Items + id.raw + "delegate", "POST") {
            TaskAddress(manager, it.decodeTaskField<TaskID>("task_id"))
        }

    override suspend fun handoffOffers(manager: TaskManagerID, id: TodoID, allConversations: Boolean): PersonalTodoHandoffOffers {
        val query = if (allConversations) mapOf("handoff_conversations" to "all") else emptyMap()
        return http.request(manager, Items + id.raw + "handoff", query = query) { it.decodeTaskBody<PersonalTodoHandoffOffers>() }
    }

    override suspend fun handoff(manager: TaskManagerID, id: TodoID, input: PersonalTodoHandoffInput): PersonalTodoHandoffReceipt {
        val body = buildJsonObject {
            put("client_id", input.clientId)
            when (input) {
                is PersonalTodoHandoffInput.SendToMain -> put("text", input.text)
                is PersonalTodoHandoffInput.Record -> {
                    put("session", JsonCodec.encodeToJsonElement(input.session))
                    put("kind", input.kind.wire)
                    input.title?.let { put("title", it) }
                }
            }
        }
        return http.request(manager, Items + id.raw + "handoff", "POST", body = body, readTimeoutSeconds = 120) {
            it.decodeTaskBody<PersonalTodoHandoffReceipt>().also { receipt ->
                if (receipt.item.id != id) throw HubFailure(HubError.Protocol)
            }
        }
    }

    private suspend fun item(
        manager: TaskManagerID, id: TodoID? = null, method: String = "GET", vararg suffix: String, body: JsonObject? = null,
    ): PersonalTodoItem {
        val path = if (id == null) Items else Items + id.raw + suffix
        return http.request(manager, path, method, body = body) {
            val item = it.decodeTaskField<PersonalTodoItem>("item")
            if (id != null && item.id != id) throw HubFailure(HubError.Protocol)
            item
        }
    }

    private companion object {
        val Module = listOf("modules", PersonalTodosModule.ID)
        val Items = Module + "items"
    }
}
