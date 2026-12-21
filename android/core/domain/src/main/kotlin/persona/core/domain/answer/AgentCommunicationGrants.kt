package persona.core.domain.answer

import java.time.Instant
import persona.core.contracts.GroupKeys
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.parseTime

/**
 * Pure domain filtering and structured scope projection for owner-confirmed Agent communication grants
 * (`#22464`, `#22499`). Zero Android or Compose dependencies.
 */
object AgentCommunicationGrants {
    /** Structured, complete presentation model of one Agent communication grant; never collapses scope details. */
    data class ScopeSummary(
        val grantId: String,
        val channel: String,
        val identity: String,
        val topic: String,
        val recipients: List<String>,
        val machineId: String,
        val machineLabel: String,
        val sessionId: String,
        val todoId: String?,
        val canSend: Boolean,
        val canReadNewMessages: Boolean,
        val actions: List<String>,
        val allowGroups: Boolean,
        val allowEveryone: Boolean,
        val expiresAt: String?,
        val expired: Boolean,
        val untilTaskDone: Boolean,
        val grantedAt: String?,
        val source: String,
        val quote: String,
    )

    /** Returns every standing authorization that carries an Agent communication delegation scope. */
    fun all(grants: List<StandingAuthorization>): List<StandingAuthorization> =
        grants.filter { it.messages?.delegation != null }

    /**
     * Returns Agent communication grants bound to exact task [todoId].
     * Grants without a `delegation` or without an exact matching `todo_id` are never returned.
     */
    fun forTask(
        grants: List<StandingAuthorization>,
        todoId: String,
        includeExpired: Boolean = true,
        now: Instant = Instant.now(),
    ): List<StandingAuthorization> {
        val wantTask = todoId.trim()
        if (wantTask.isEmpty()) return emptyList()
        return grants.filter { grant ->
            val scope = grant.messages?.delegation ?: return@filter false
            if (scope.todoId?.trim() != wantTask) return@filter false
            includeExpired || !isExpired(grant, now)
        }
    }

    /**
     * Returns Agent communication grants bound to exact [machineId] + [sessionId].
     * Strips multi-hub group namespace suffixes (`~g<hex8>`) before comparing raw machine IDs, while still
     * refusing cross-hub matches when both sides carry distinct namespaces.
     */
    fun forSession(
        grants: List<StandingAuthorization>,
        machineId: String,
        sessionId: String,
        includeExpired: Boolean = true,
        now: Instant = Instant.now(),
    ): List<StandingAuthorization> {
        val cleanMachine = machineId.trim()
        val cleanSession = sessionId.trim()
        val wantRawMachine = GroupKeys.raw(cleanMachine).trim()
        val wantNamespace = GroupKeys.namespaceOf(cleanMachine)
        if (wantRawMachine.isEmpty() || cleanSession.isEmpty()) return emptyList()

        return grants.filter { grant ->
            val scope = grant.messages?.delegation ?: return@filter false
            val grantMachine = scope.machineId.trim()
            val grantRawMachine = GroupKeys.raw(grantMachine).trim()
            val grantNamespace = GroupKeys.namespaceOf(grantMachine)
            val grantSession = scope.sessionId.trim()
            if (grantRawMachine.isEmpty() || grantSession.isEmpty()) return@filter false
            if (grantNamespace != null && wantNamespace != null && grantNamespace != wantNamespace) {
                return@filter false
            }
            if (grantRawMachine != wantRawMachine || grantSession != cleanSession) return@filter false
            includeExpired || !isExpired(grant, now)
        }
    }

    /** True when the grant's deadline (`expires_at`) is parseable and at or before [now]. */
    fun isExpired(grant: StandingAuthorization, now: Instant = Instant.now()): Boolean {
        val raw = grant.messages?.delegation?.expiresAt?.trim()?.takeIf(String::isNotEmpty) ?: return false
        val deadline = parseTime(raw) ?: return false
        return !deadline.isAfter(now)
    }

    /**
     * Extracts the complete, lossless scope fields for UI rendering and revocation confirmation.
     * Returns null when [grant] is not an Agent communication delegation grant.
     */
    fun summarize(
        grant: StandingAuthorization,
        machineDisplayName: String? = null,
        now: Instant = Instant.now(),
    ): ScopeSummary? {
        val messages = grant.messages ?: return null
        val delegation = messages.delegation ?: return null
        val machineLabel = machineDisplayName?.trim()?.takeIf(String::isNotEmpty)
            ?: GroupKeys.raw(delegation.machineId).ifBlank { delegation.machineId }
        val normalizedActions = grant.actions.map(String::trim).filter(String::isNotEmpty).distinct()
        return ScopeSummary(
            grantId = grant.id,
            channel = messages.channel.trim(),
            identity = if (messages.identity.trim() == "user") "user" else "bot",
            topic = delegation.topic.trim(),
            recipients = delegation.recipients.map(String::trim).filter(String::isNotEmpty).distinct(),
            machineId = delegation.machineId.trim(),
            machineLabel = machineLabel,
            sessionId = delegation.sessionId.trim(),
            todoId = delegation.todoId?.trim()?.takeIf(String::isNotEmpty),
            canSend = normalizedActions.isEmpty() || "send" in normalizedActions,
            canReadNewMessages = true,
            actions = normalizedActions,
            allowGroups = delegation.allowGroups,
            allowEveryone = delegation.allowEveryone,
            expiresAt = delegation.expiresAt?.trim()?.takeIf(String::isNotEmpty),
            expired = isExpired(grant, now),
            untilTaskDone = !delegation.todoId.isNullOrBlank(),
            grantedAt = grant.grantedAt?.trim()?.takeIf(String::isNotEmpty),
            source = grant.source.trim(),
            quote = grant.quote.trim(),
        )
    }
}
