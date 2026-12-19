package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.longOrNull

/**
 * Scoped Agent communication delegation bound to one exact Agent session (and optionally narrowed by a task).
 * Every field defaults safely so older or partial payloads decode without throwing.
 */
data class AgentCommunicationScope(
    val machineId: String = "",
    val sessionId: String = "",
    val todoId: String? = null,
    val recipients: List<String> = emptyList(),
    val topic: String = "",
    val expiresAt: String? = null,
    val allowGroups: Boolean = false,
    val allowEveryone: Boolean = false,
)

/**
 * Explicit outward-message scope attached to a [StandingAuthorization].
 * When [delegation] is non-null, the grant authorizes one exact Agent session to send and read new
 * delegated messages within that bounded scope.
 */
data class MessageAuthorization(
    val channel: String = "",
    val target: String = "",
    val scenario: String = "",
    val identity: String = "bot",
    val delegation: AgentCommunicationScope? = null,
)

/**
 * One standing authorization as `GET /api/v1/assistant/standing-authorizations` lists it
 * (docs/assistant/unified-entry.md "Standing authorizations"). Every field may be missing or the wrong type;
 * a row without an id is left out, because it cannot be revoked.
 */
data class StandingAuthorization(
    val id: String,
    val machineId: String = "",
    val directory: String = "",
    val actions: List<String> = emptyList(),
    val conditions: List<String> = emptyList(),
    val quote: String = "",
    val source: String = "",
    val grantedAt: String? = null,
    val reversible: Boolean = false,
    val messages: MessageAuthorization? = null,
) {
    /** True when this grant is an owner-confirmed scoped Agent communication grant. */
    val isAgentCommunication: Boolean
        get() = messages?.delegation != null

    /** The folder by its name ("weather"). The detail page shows [directory]. */
    val folderName: String
        get() {
            val name = directory.trimEnd('/').substringAfterLast('/')
            return name.ifEmpty { directory }
        }
}

/** The list, including [revision] after every grant is gone. */
data class StandingAuthorizationList(
    val revision: Long = 0,
    val authorizations: List<StandingAuthorization> = emptyList(),
)

/**
 * Reads a standing-authorization list. A missing or odd field becomes the default; a row that is not an object,
 * or whose id is missing or blank, is dropped. Anything that is not an object is an empty list.
 */
fun decodeStandingAuthorizations(element: JsonElement): StandingAuthorizationList {
    val body = element as? JsonObject ?: return StandingAuthorizationList()
    val revision = (body["revision"] as? JsonPrimitive)?.let { it.longOrNull ?: it.doubleOrNull?.toLong() } ?: 0L
    val rows = (body["authorizations"] as? JsonArray).orEmpty().mapNotNull(::standingAuthorization)
    return StandingAuthorizationList(revision, rows)
}

private fun standingAuthorization(element: JsonElement): StandingAuthorization? {
    val body = element as? JsonObject ?: return null
    val id = body.text("id").takeIf(String::isNotBlank) ?: return null
    return StandingAuthorization(
        id = id,
        machineId = body.text("machine_id"),
        directory = body.text("directory"),
        actions = body.texts("actions"),
        conditions = body.texts("conditions"),
        quote = body.text("quote"),
        source = body.text("source"),
        grantedAt = body.text("granted_at").takeIf(String::isNotBlank),
        reversible = (body["reversible"] as? JsonPrimitive)?.booleanOrNull == true,
        messages = (body["messages"] as? JsonObject)?.let(::messageAuthorization),
    )
}

private fun messageAuthorization(body: JsonObject): MessageAuthorization {
    val identity = body.text("identity").trim().takeIf { it == "user" || it == "bot" } ?: "bot"
    return MessageAuthorization(
        channel = body.text("channel").trim(),
        target = body.text("target").trim(),
        scenario = body.text("scenario").trim(),
        identity = identity,
        delegation = (body["delegation"] as? JsonObject)?.let(::agentCommunicationScope),
    )
}

private fun agentCommunicationScope(body: JsonObject): AgentCommunicationScope? {
    val machineId = body.text("machine_id").trim()
    val sessionId = body.text("session_id").trim()
    val todoId = body.text("todo_id").trim().takeIf(String::isNotEmpty)
    val recipients = body.texts("recipients").map(String::trim).filter(String::isNotEmpty).distinct()
    val topic = body.text("topic").trim()
    val expiresAt = body.text("expires_at").trim().takeIf(String::isNotEmpty)
    if (machineId.isEmpty() && sessionId.isEmpty() && todoId == null && recipients.isEmpty() && topic.isEmpty() && expiresAt == null) {
        return null
    }
    return AgentCommunicationScope(
        machineId = machineId,
        sessionId = sessionId,
        todoId = todoId,
        recipients = recipients,
        topic = topic,
        expiresAt = expiresAt,
        allowGroups = (body["allow_groups"] as? JsonPrimitive)?.booleanOrNull == true,
        allowEveryone = (body["allow_everyone"] as? JsonPrimitive)?.booleanOrNull == true,
    )
}

private fun JsonObject.text(name: String): String =
    (this[name] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull.orEmpty()

private fun JsonObject.texts(name: String): List<String> =
    (this[name] as? JsonArray)?.mapNotNull { (it as? JsonPrimitive)?.takeIf { item -> item.isString }?.contentOrNull }
        ?: emptyList()
