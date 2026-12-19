package persona.core.inbox

import kotlinx.coroutines.delay
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.CancellationException
import persona.core.hub.HubFailure
import kotlinx.serialization.json.*
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.domain.sort.*
import persona.core.hub.HttpInboxAssistantTransport
import java.time.Instant

enum class HandOffBlock { Archived, Stopped, ReadOnly, Unavailable }

data class HandOffRow(
    val target: HandOffTarget,
    val blocked: HandOffBlock? = null,
    val rank: Int = Int.MAX_VALUE,
    val active: Instant? = null,
    val session: Session? = null,
    val snippet: String? = null,
) {
    val pinned get() = rank != Int.MAX_VALUE
}

class HandOffUnavailable(val reason: HandOffBlock = HandOffBlock.Unavailable) : Exception()

class HandOffUnknown : Exception()

/** The queue can acknowledge a target before it has delivered anything. A retry after an
 * ambiguous result only reads this operation. It cannot submit a second start. */
internal suspend fun awaitHandOff(
    id: String, expected: SessionKey?, owner: String, timeout: Long = 240_000,
    submit: (suspend () -> JsonObject)?, read: suspend () -> JsonObject,
): SessionKey {
    return withTimeoutOrNull(timeout) {
        var receipt = try { submit?.invoke() ?: read() }
        catch (_: TimeoutCancellationException) { throw HandOffUnknown() }
        catch (e: CancellationException) { throw e }
        catch (e: HandOffUnavailable) { throw e }
        catch (e: HubFailure) {
            if (submit != null && (e.status ?: 0) in 400..499 && e.delivered != "unknown") throw e
            throw HandOffUnknown()
        } catch (_: Exception) { throw HandOffUnknown() }
        fun verified(name: String): SessionKey? {
            val value = receipt[name] ?: return null
            val row = value as? JsonObject ?: throw HandOffUnknown()
            val key = try { row.address() } catch (_: HandOffUnavailable) { throw HandOffUnknown() }
            if (expected != null && key != expected || name == "target" && expected == null ||
                row.field("manager")?.takeIf { it.isNotBlank() }?.let { it != owner } == true) throw HandOffUnknown()
            return key
        }
        var delivered: SessionKey? = null
        while (delivered == null) {
            try {
                if (receipt.field("operation_id") != id || receipt.field("manager")?.takeIf(String::isNotBlank)?.let { it != owner } == true) throw HandOffUnknown()
                verified("target")
                val session = verified("session")
                when (receipt.field("state")) {
                    "recording", "done" -> delivered = session ?: throw HandOffUnknown()
                    "queued", "running", "pending" -> {
                        delay(600)
                        receipt = read()
                    }
                    "failed" -> throw HandOffUnavailable()
                    else -> throw HandOffUnknown()
                }
            } catch (_: TimeoutCancellationException) { throw HandOffUnknown() }
            catch (e: CancellationException) { throw e }
            catch (e: HandOffUnavailable) { throw e }
            catch (_: Exception) { throw HandOffUnknown() }
        }
        delivered
    } ?: throw HandOffUnknown()
}

interface HandOffDirectory {
    suspend fun list(record: InboxRecord, agents: Boolean): List<HandOffRow>
    suspend fun search(record: InboxRecord, query: String): AssistantSearchAnswer
    suspend fun resolve(record: InboxRecord, stored: String): HandOffTarget
    suspend fun sendChat(record: InboxRecord, target: HandOffTarget, text: String, id: String, checkOnly: Boolean): SessionKey
}

private val order = compareBy<HandOffRow> { it.rank }.thenByDescending { it.active }.thenBy { it.target.key }

private fun JsonObject.field(name: String) = get(name)?.jsonPrimitive?.contentOrNull
private fun JsonObject.rows(name: String) = get(name)?.takeUnless { it is JsonNull }?.jsonArray.orEmpty().map { it.jsonObject }
private fun JsonObject.address(): SessionKey {
    val mid = field("machine_id").orEmpty()
    val sid = field("session_id").orEmpty()
    if (mid.isBlank() || sid.isBlank()) throw HandOffUnavailable()
    return SessionKey(mid, sid)
}

/** Like the Assistant sidebar, a pin follows a logical conversation. Its machine is a display
 * hint only. Delivery still needs an exact match in a fresh item offer. */
private fun sidebarPins(profile: JsonObject): List<ConversationPin> {
    val orthogonal = profile["conversation_pins_orthogonal"] == JsonPrimitive(true)
    val directions = if (orthogonal) emptyList() else
        (profile["leaders"] as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.let { id -> ConversationPin(id) } }
    val ordinary = (profile["pinned_conversations"] as? JsonArray).orEmpty().mapNotNull {
        if (it is JsonObject) JsonCodec.decodeFromJsonElement<ConversationPin>(it) else null
    }
    return (directions + ordinary).mapNotNull { it.normalized() }
        .filterNot { it.conversationId == profile.field("main") || it.conversationId == profile.field("background_supervisor") }
        .distinctBy { it.conversationId }
}

internal fun chatRows(page: JsonObject, owner: String, namespace: String?, profile: JsonObject? = null): List<HandOffRow> {
    val rows = mutableMapOf<SessionKey, HandOffRow>()
    fun add(chat: JsonObject, blocked: HandOffBlock?) {
        if (chat.field("manager")?.takeIf(String::isNotBlank)?.let { it != owner } == true) return
        val key = chat.address()
        val target = HandOffTarget(GroupKeys.machine(key.machineId, namespace), key.sessionId,
            chat.field("title").orEmpty(), key.machineId, HandOffKind.Conversation, owner)
        rows[key] = HandOffRow(target, blocked, active = chat.field("active_at")?.let(Instant::parse))
    }
    page["handoff"]?.jsonObject?.rows("conversations")?.forEach { add(it, null) }
    // A disabled row overrides a conflicting offer, even when the latter has a newer timestamp.
    page.rows("handoff_unavailable").forEach {
        add(it, when (it.field("reason")) {
            "archived" -> HandOffBlock.Archived
            "stopped" -> HandOffBlock.Stopped
            "read_only" -> HandOffBlock.ReadOnly
            else -> HandOffBlock.Unavailable
        })
    }
    if (profile == null) return rows.values.toList()
    val byId = rows.keys.groupBy { it.sessionId }
    for ((rank, pin) in sidebarPins(profile).withIndex()) {
        val matches = byId[pin.conversationId] ?: continue
        val key = matches.firstOrNull { it.machineId == pin.machineId } ?: matches.first()
        rows[key] = rows.getValue(key).copy(rank = rank)
    }
    return rows.values.sortedWith(order).distinctBy { it.target.sessionId }
}

internal fun agentRows(
    page: JsonObject, sessions: List<Session>, machines: List<Machine>, owner: String, default: String,
    namespace: String?, pins: List<String>,
): List<HandOffRow> {
    val offers = page["handoff"]?.jsonObject ?: throw HandOffUnavailable()
    val allowed = if ((offers.field("more")?.toIntOrNull() ?: 0) <= 0) offers.rows("targets").map { it.address() }.toSet() else null
    val hosts = machines.associateBy { it.id }
    val rows = mutableMapOf<SessionKey, HandOffRow>()
    for (s in sessions.sortedByDescending { it.updated }) {
        val host = hosts[s.machineId] ?: continue
        if ((host.manager?.ifBlank { null } ?: default) != owner || (s.manager?.ifBlank { null } ?: default) != owner ||
            s.sessionId.isBlank() || s.machineId.isBlank() || s.assistant || s.hiddenByDirectory || s.deleted ||
            !s.foldedUnder.isNullOrBlank() || s.isAgentIntroduced || !s.canRead || s.capabilities?.read == false) continue
        val reason = when {
            s.archived -> HandOffBlock.Archived
            s.capabilities?.stopCause in setOf("user", "exit", "resume_failed", "compact_failed") ||
                s.isStoppedAgent || s.turnErrorKind == "stopped" || s.readOnlyReason in setOf("stopped", "agent_stopped") ||
                s.readOnlyReason?.startsWith("Agent 已停止") == true -> HandOffBlock.Stopped // i18n-ignore: legacy node
            !s.readOnlyReason.isNullOrBlank() || !s.canSend || s.capabilities?.send == false -> HandOffBlock.ReadOnly
            !host.online || s.state == "offline" || s.status == "offline" || s.activity == "offline" -> continue
            allowed != null && s.key !in allowed -> continue
            else -> null
        }
        if (s.key in rows && (reason == null || rows[s.key]?.blocked != null)) continue
        val target = HandOffTarget(GroupKeys.machine(s.machineId, namespace), s.sessionId, s.displayTitle,
            host.displayName, manager = owner)
        rows[s.key] = HandOffRow(target, reason, pins.indexOf(s.key.path).takeIf { it >= 0 } ?: Int.MAX_VALUE, s.updated, s)
    }
    return rows.values.sortedWith(order)
}

fun InboxRecord.handOffOwner(): String = manager?.takeIf(String::isNotBlank) ?: InboxItemKey.managerOf(item.id)
    ?: AssistantManagerChoice.current.value.defaultId

/** One pairing's unfiltered sidebar transport. Never replace or advance the visible sidebar's page. */
class HubHandOffDirectory(
    private val inbox: HttpInboxAssistantTransport,
    private val chat: ChatTransport,
    private val namespace: String?,
    private val features: () -> Set<String>,
    private val agentPins: () -> List<String>,
) : HandOffDirectory {
    private suspend fun page(record: InboxRecord, owner: String): JsonObject {
        val page = inbox.handOffPage(record.hubItemId, owner)
        val stamped = page.field("manager")
        if (page.field("id") != record.hubItemId || !stamped.isNullOrBlank() && stamped != owner ||
            page["handoff"] !is JsonObject) throw HandOffUnavailable()
        return page
    }

    private suspend fun agents(record: InboxRecord, owner: String, exact: SessionKey?): List<HandOffRow> {
        val offers = page(record, owner)
        val flags = features()
        val sessions = when {
            exact != null && "sessions_lookup" in flags -> listOfNotNull(inbox.handOffAgent(exact, owner))
            "sessions_list" !in flags -> chat.sessions()
            else -> buildList {
                val seen = mutableSetOf<String>()
                var cursor: String? = null
                do {
                    val next = chat.sessionPage(SessionListFilter(requiresCompleteMembership = true), cursor)
                    addAll(next.sessions)
                    if (!next.hasMore) break
                    cursor = next.nextCursor
                    if (cursor.isNullOrBlank() || !seen.add(cursor)) throw HandOffUnavailable()
                } while (true)
            }
        }
        // Normal session pages omit archives. Only the picker reads the separate inventory.
        // An exact restore or send must still succeed against the live list alone.
        val rows = if (exact == null) sessions + inbox.archivedHandOffAgents(owner, flags) else sessions
        return agentRows(offers, rows, chat.machines(), owner, AssistantManagerChoice.current.value.defaultId, namespace, agentPins())
    }

    override suspend fun list(record: InboxRecord, agents: Boolean): List<HandOffRow> {
        val owner = record.handOffOwner()
        if (agents) return agents(record, owner, null)
        val page = page(record, owner)
        return chatRows(page, owner, namespace, inbox.assistantOf(owner))
    }

    override suspend fun search(record: InboxRecord, query: String): AssistantSearchAnswer {
        if ("assistant_search" !in features()) return AssistantSearchAnswer(partial = true)
        val answer = inbox.handOffSearch(query, record.handOffOwner())
        return answer.copy(results = answer.results.filterNot { it.main }.map { it.copy(machineId = GroupKeys.machine(it.machineId, namespace)) })
    }

    override suspend fun resolve(record: InboxRecord, stored: String): HandOffTarget {
        val owner = record.handOffOwner()
        val path = stored.substringAfter(':', "")
        val mid = path.substringBefore('/')
        val sid = path.substringAfter('/', "")
        if (mid.isBlank() || sid.isBlank() || GroupKeys.namespaceOf(mid) != namespace) throw HandOffUnavailable()
        val rows = when (stored.substringBefore(':')) {
            "agent" -> agents(record, owner, SessionKey(GroupKeys.raw(mid), sid))
            "conversation" -> chatRows(page(record, owner), owner, namespace)
            else -> throw HandOffUnavailable()
        }
        val row = rows.singleOrNull { it.target.stored == stored } ?: throw HandOffUnavailable()
        row.blocked?.let { throw HandOffUnavailable(it) }
        return row.target
    }

    override suspend fun sendChat(record: InboxRecord, target: HandOffTarget, text: String, id: String, checkOnly: Boolean): SessionKey {
        val owner = record.handOffOwner()
        val existing = target.kind == HandOffKind.Conversation
        if (target.manager != owner || target.kind == HandOffKind.Agent ||
            existing && GroupKeys.namespaceOf(target.machineId) != namespace) throw HandOffUnavailable()
        val expected = if (existing) GroupKeys.rawKey(SessionKey(target.machineId, target.sessionId)) else null
        val submit: (suspend () -> JsonObject)? = if (checkOnly) null else {
            val detail = page(record, owner)
            if (existing) {
                val row = chatRows(detail, owner, namespace).singleOrNull { it.target.stored == target.stored }
                    ?: throw HandOffUnavailable()
                row.blocked?.let { throw HandOffUnavailable(it) }
            }
            val body = buildJsonObject {
                put("text", text)
                put("client_id", id)
                (record.item.version ?: detail.field("version"))?.let { put("version", it) }
                if (existing) {
                    put("title", target.title)
                    putJsonObject("session") {
                        put("machine_id", GroupKeys.raw(target.machineId))
                        put("session_id", target.sessionId)
                    }
                }
            }
            suspend { inbox.queueHandOff(record.hubItemId, owner, body) }
        }
        val destination = awaitHandOff(id, expected, owner, submit = submit,
            read = { inbox.handOffReceipt(id, owner) })
        return GroupKeys.key(destination, namespace)
    }
}
