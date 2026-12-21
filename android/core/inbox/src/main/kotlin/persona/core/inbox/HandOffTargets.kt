package persona.core.inbox

import persona.core.contracts.Session
import persona.core.domain.sort.canSend
import java.time.Instant

enum class HandOffKind { Agent, Conversation, New }

data class HandOffTarget(val machineId: String, val sessionId: String, val title: String, val machine: String,
    val kind: HandOffKind = HandOffKind.Agent,
    val manager: String? = null,
) {
    val stored: String get() = when (kind) {
        HandOffKind.New -> "new"
        HandOffKind.Conversation -> "conversation:$key"
        HandOffKind.Agent -> "agent:$key"
    }
    val key: String get() = "$machineId/$sessionId"
}

/**
 * Live, non-assistant sessions, newest first, at most [limit]. Sessions that cannot take a message (read-only ones
 * from other runtimes) drop out once sessions say so; until then being live is the test.
 */
fun handOffTargets(sessions: List<Session>, machines: Map<String, String> = emptyMap(), limit: Int = 8): List<HandOffTarget> =
    // Only agents that take messages: a read-only session (Codex history, an attached source without send) is left out.
    sessions.filter { !it.assistant && it.isLive && it.canSend }
        .sortedWith(compareByDescending<Session> { it.updated ?: Instant.EPOCH }.thenBy { it.key.path })
        .take(limit)
        .map { HandOffTarget(it.machineId, it.sessionId, it.displayTitle, machines[it.machineId]?.takeIf { name -> name.isNotBlank() } ?: it.machineId) }
