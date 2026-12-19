package persona.core.domain.lines

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ModelRole
import persona.core.contracts.canonicalMcpToolName
import persona.core.contracts.stripToolResultTimestampHeaders
import persona.core.domain.isPersonaTool

/**
 * Persona dispatches (the web's `lib/collaboration-roles.ts` and `lib/work-groups.ts`): a successful `task_spawn` is
 * its launched child's own row, while `task_plan` and `agent_start` attempts — retries and failures included — stay
 * with the turn's execution trace (web #29768).
 */
object CollaborationCalls {
    private val handlePattern = Regex("^[a-z0-9_-]+$")
    private val dispatchTools = setOf("task_spawn", "agent_start", "task_plan")

    /** The Persona dispatch tool this call is, or null for any other call. */
    fun name(call: ToolCall): String? {
        val name = canonicalMcpToolName(call.name)
        val bare = if (isPersonaTool(name)) name.substringAfterLast("__") else name
        return bare.takeIf(dispatchTools::contains)
    }

    /**
     * The role a dispatch names: the call's `tier` or `role` (a single-task plan's own), normalized; empty when the
     * call named none. Null when this is not a single-task dispatch (a multi-task plan stays ordinary work).
     */
    fun role(call: ToolCall): String? {
        val tool = name(call) ?: return null
        val input = call.use.item.toolInput as? JsonObject ?: if (tool == "task_plan") return null else JsonObject(emptyMap())
        val args = if (tool == "task_plan") {
            (input["tasks"] as? JsonArray)?.singleOrNull() as? JsonObject ?: return null
        } else input
        return normalizeHandle(args.string("tier") ?: args.string("role")) ?: ""
    }

    /**
     * A successful spawn stands for its launched child; it keeps one standalone card. Every other dispatch attempt
     * stays under the work summary, including one that failed and was retried.
     */
    fun standalone(call: ToolCall): Boolean =
        name(call) == "task_spawn" && call.result != null && call.result.item.isError != true

    /** A role handle as stored: trimmed, without `@`, lower case; null when it is not a valid handle. */
    fun normalizeHandle(value: String?): String? =
        value?.trim()?.removePrefix("@")?.lowercase()?.takeIf(handlePattern::matches)

    /** What a dispatch recorded about the role it named, before any catalog lookup. */
    data class RoleIdentity(val handle: String?, val displayName: String?, val engine: String?, val builtInName: String? = null)

    data class ResolvedRole(val handle: String?, val name: String?, val engine: String?)

    /**
     * The name a role card shows: the recorded display name, then the owning Assistant's live catalog (key or alias),
     * then the handle for an unknown role. An attempt with no role identity has no name: its card says "Collaborator".
     */
    fun resolveRole(identity: RoleIdentity, catalog: Map<String, ModelRole>?): ResolvedRole {
        val handle = normalizeHandle(identity.handle)
        val entry = handle?.let { key ->
            catalog?.entries?.firstOrNull { normalizeHandle(it.key) == key }
                ?: catalog?.entries?.firstOrNull { (_, role) -> role.tier.aliases.any { normalizeHandle(it) == key } }
        }?.value
        val name = identity.displayName?.trim()?.takeIf(String::isNotEmpty)
            ?: entry?.tier?.displayName?.trim()?.takeIf(String::isNotEmpty)
            ?: identity.builtInName?.takeIf(String::isNotBlank)
            ?: handle?.let { "@$it" }
        val engine = identity.engine?.takeIf(String::isNotBlank)
            ?: entry?.tier?.let { it.runtime?.takeIf(String::isNotBlank) ?: it.launcher.takeIf(String::isNotBlank) }
        return ResolvedRole(handle, name, engine)
    }

    /** What a launch receipt recorded: its child session, role snapshot, model and speed. */
    data class Receipt(
        val sessionId: String?,
        val machineId: String?,
        val todoId: String?,
        val role: RoleIdentity,
        val model: String?,
        val speed: String?,
    )

    /**
     * A role snapshot may be in a launch receipt or the resolved task in a single-task plan (the web's
     * `collaborationReceipt`). Null when the text is not such a receipt.
     */
    fun receipt(item: LineItem?): Receipt? {
        val text = stripToolResultTimestampHeaders(item?.text.orEmpty()).trim()
        if (!text.startsWith('{')) return null
        val body = runCatching { JsonCodec.parseToJsonElement(text) as? JsonObject }.getOrNull() ?: return null
        val planTasks = (body["plan"] as? JsonObject)?.get("tasks") ?: body["tasks"]
        val task = (planTasks as? JsonArray)?.singleOrNull() as? JsonObject
        val launch = body["launch"] as? JsonObject ?: task?.get("resolved") as? JsonObject ?: body
        val sessionId = body.string("session_id")?.takeIf(String::isNotBlank)
        val handle = launch.string("preset")
        val displayName = launch.string("preset_display_name")
        if (sessionId == null && handle == null && displayName == null) return null
        return Receipt(
            sessionId = sessionId,
            machineId = body.string("machine_id"),
            todoId = body.string("todo_id"),
            role = RoleIdentity(
                handle = handle,
                displayName = displayName,
                engine = launch.string("agent") ?: launch.string("runtime") ?: launch.string("legacy_launcher"),
            ),
            model = launch.string("actual_model")?.takeIf(String::isNotBlank) ?: launch.string("model"),
            speed = launch.string("speed"),
        )
    }

    private fun JsonObject?.string(key: String): String? =
        (this?.get(key) as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
}
