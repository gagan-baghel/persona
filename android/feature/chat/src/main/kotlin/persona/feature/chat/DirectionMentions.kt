package persona.feature.chat

import android.content.res.Resources
import androidx.compose.runtime.Immutable
import java.text.Normalizer
import java.util.Locale
import persona.core.contracts.GroupKeys
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.domain.MessageContext

/**
 * A direction target offered in the Assistant composer's `@` and `+` pickers (#29051, aligned with Web #29064
 * and iOS #29161). Keeps its own [id] alongside its linked [target] so an outside direction and an ordinary
 * Agent session pointing at the same address never overwrite each other.
 */
@Immutable
data class DirectionMention(
    val id: String,
    val name: String,
    val title: String,
    val target: SessionKey,
    val conversationId: String? = null,
    val manager: String? = null,
    val lastText: String? = null,
) {
    /** Secondary label shown beside [name] only when the underlying conversation title adds distinct context. */
    val detail: String get() = title.takeIf { it.isNotEmpty() && it != name }.orEmpty()
}

private const val DIRECTION_MENTION_LIMIT = 8
private const val DIRECTION_EXCERPT_LIMIT = 600
private val combiningMarks = Regex("\\p{Mn}+")
private val inlineDirectionAnchor = Regex("""(?:^|\r?\n\r?\n)<!-- persona-inline-v1 \[[^\r\n]*""", RegexOption.MULTILINE)

internal fun foldDirectionSearch(value: String): String {
    if (value.isEmpty()) return ""
    val normalized = Normalizer.normalize(value, Normalizer.Form.NFKC)
    return combiningMarks.replace(normalized, "").lowercase(Locale.ROOT)
}

private fun sameSessionTarget(a: SessionKey, b: SessionKey): Boolean =
    a == b || (GroupKeys.raw(a.machineId) == GroupKeys.raw(b.machineId) && a.sessionId == b.sessionId)

private fun sameDirectionManager(sessionManager: String?, snapshotManager: String?, snapshotManagerId: String): Boolean {
    val owner = sessionManager?.takeIf(String::isNotBlank)
    return owner == null || owner == snapshotManagerId || (snapshotManager != null && owner == snapshotManager)
}

/**
 * Projects mentionable Assistant directions from an already-loaded [AssistantSnapshot] without issuing any new
 * backend request. Excludes the main conversation, the built-in background supervisor, archived/deleted chats,
 * unlinked external directions, and the [current] conversation/direction.
 */
fun AssistantSnapshot.directionMentions(
    liveSessions: List<Session> = emptyList(),
    current: SessionKey? = null,
    untitled: String = "",
    expectedManager: String? = null,
): List<DirectionMention> {
    if (leaders.isEmpty()) return emptyList()
    val expected = expectedManager?.takeIf(String::isNotBlank)
    if (expected != null && expected != managerId) return emptyList()

    val mainId = mainSession?.sessionId
    val background = backgroundSupervisor?.takeIf(String::isNotBlank)
    val liveById = LinkedHashMap<String, Session>()
    for (session in liveSessions) {
        if (!session.assistant || !session.space.isNullOrBlank()) continue
        if (!sameDirectionManager(session.manager, manager, managerId)) continue
        liveById.putIfAbsent(session.sessionId, session)
    }

    val knownConversationIds = HashSet<String>()
    val openById = LinkedHashMap<String, Session>()
    for (conversation in conversations) {
        knownConversationIds += conversation.sessionId
        if (conversation.deleted || conversation.origin == "aside") continue
        val pushed = liveById[conversation.sessionId]
        if (pushed != null) {
            if (pushed.deleted || pushed.archived) continue
            val merged = if (conversation.archived) pushed.copy(archived = false) else conversation.copy(
                title = pushed.title.ifBlank { conversation.title },
                lastText = pushed.lastText?.takeIf(String::isNotBlank) ?: conversation.lastText,
            )
            openById.putIfAbsent(conversation.sessionId, merged)
        } else if (!conversation.archived) {
            openById.putIfAbsent(conversation.sessionId, conversation)
        }
    }
    for ((id, live) in liveById) {
        if (id in knownConversationIds || live.deleted || live.archived || live.origin == "aside") continue
        openById.putIfAbsent(id, live)
    }

    val seen = HashSet<String>()
    val effectiveManager = manager?.takeIf(String::isNotBlank)
    return leaders.mapNotNull { id ->
        if (id.isBlank() || !seen.add(id) || id == mainId || id == background) return@mapNotNull null
        val conversation = openById[id]
        val external = when {
            conversation != null -> null
            // A known conversation that is archived or deleted never falls back to external metadata.
            id in knownConversationIds -> return@mapNotNull null
            else -> externalDirection(id)
        }
        val target = conversation?.key ?: external?.target ?: return@mapNotNull null
        if (target.machineId.isBlank() || target.sessionId.isBlank()) return@mapNotNull null
        if (current != null && (sameSessionTarget(target, current) || id == current.sessionId)) return@mapNotNull null

        val rawTitle = conversation?.title?.trim().orEmpty()
        val shownTitle = rawTitle.takeUnless { it == "Claude Code" || it == "assistant" }.orEmpty()
        val treeName = directionTree?.direction(id)?.name?.trim()?.takeIf(String::isNotEmpty)
        val friendlyName = directionNames[id]?.trim()?.takeIf(String::isNotEmpty)
            ?: treeName
            ?: shownTitle.ifEmpty { untitled.ifBlank { id } }
        val liveSummary = liveSessions.firstOrNull { sameSessionTarget(it.key, target) }?.lastText?.takeIf(String::isNotBlank)
        DirectionMention(
            id = id,
            name = friendlyName,
            title = shownTitle,
            target = target,
            conversationId = conversation?.sessionId,
            manager = effectiveManager,
            lastText = liveSummary ?: conversation?.lastText?.takeIf(String::isNotBlank),
        )
    }
}

/**
 * Resolves mentionable directions for an open Assistant chat only after the chat's owner and the active request
 * agree with this loaded [AssistantSnapshot], keeping Agent chats and other managers' chats isolated.
 */
fun AssistantSnapshot.directionMentionsForChat(
    chat: SessionKey,
    sessionManager: String?,
    machineManager: String?,
    requestManager: String?,
    liveSessions: List<Session> = emptyList(),
    untitled: String = "",
): List<DirectionMention> {
    if (leaders.isEmpty()) return emptyList()
    val requested = requestManager?.takeIf(String::isNotBlank)
    if (requested != null && requested != managerId) return emptyList()
    val sessionOwner = sessionManager?.takeIf(String::isNotBlank)
    val machineOwner = machineManager?.takeIf(String::isNotBlank)
    if (sessionOwner != null && machineOwner != null && sessionOwner != machineOwner) return emptyList()
    val owner = sessionOwner ?: machineOwner
    val belongs = if (owner == null) chat == mainSession || conversations.any { it.key == chat } else owner == managerId
    if (!belongs) return emptyList()
    return directionMentions(liveSessions = liveSessions, current = chat, untitled = untitled, expectedManager = managerId)
}

/** Filters directions case- and width-insensitively by friendly name, title, direction id, or session/conversation id. */
internal fun directionMentionRows(directions: List<DirectionMention>, query: String): List<MentionRow.Direction> {
    if (directions.isEmpty()) return emptyList()
    val q = foldDirectionSearch(query.trim())
    if (q.isEmpty()) return directions.take(DIRECTION_MENTION_LIMIT).map { MentionRow.Direction(it) }
    val hits = directions.filter { direction ->
        listOfNotNull(direction.name, direction.title, direction.id, direction.target.sessionId, direction.conversationId)
            .any { foldDirectionSearch(it).contains(q) }
    }
    val (prefix, rest) = hits.partition { foldDirectionSearch(it.name).startsWith(q) }
    return (prefix + rest).take(DIRECTION_MENTION_LIMIT).map { MentionRow.Direction(it) }
}

private fun String.takeCodePoints(limit: Int): String =
    if (codePointCount(0, length) <= limit) this else substring(0, offsetByCodePoints(0, limit))

/**
 * Builds the `<persona-context>` reference for a picked direction, matching `docs/protocol/protocol.md`,
 * Web #29064, and iOS #29161.
 */
internal fun directionQuote(
    direction: DirectionMention,
    resources: Resources,
    liveLastText: String? = null,
): ChatLinkContext {
    val extra = buildMap {
        put("direction_id", direction.id)
        put("machine_id", GroupKeys.raw(direction.target.machineId))
        put("session_id", direction.target.sessionId)
        direction.conversationId?.takeIf(String::isNotBlank)?.let { put("conversation_id", it) }
        direction.manager?.takeIf(String::isNotBlank)?.let { put("manager", it) }
    }
    val excerpt = (liveLastText?.trim()?.takeIf(String::isNotEmpty)
        ?: direction.lastText?.trim()?.takeIf(String::isNotEmpty))
        ?.takeCodePoints(DIRECTION_EXCERPT_LIMIT)
    val lines = buildList {
        add(resources.getString(R.string.chat_mention_direction_context, direction.name))
        if (excerpt != null) add(resources.getString(R.string.chat_mention_direction_last, excerpt))
    }
    return ChatLinkContext(
        kind = "context",
        title = direction.name,
        url = ForwardMessage.url(direction.target, ""),
        text = lines.joinToString("\n"),
        extra = extra,
    )
}

internal fun MessageContext.isDirectionContext(): Boolean =
    kind == "context" && !url.isNullOrBlank() && !attributes["direction_id"].isNullOrBlank()

/** Strips Web's display-only inline anchor trailer when paired with a parsed direction context. */
internal fun stripInlineDirectionAnchors(text: String, hasDirection: Boolean): String =
    if (hasDirection && text.contains("<!-- persona-inline-v1 ")) inlineDirectionAnchor.replace(text, "").trim()
    else text
