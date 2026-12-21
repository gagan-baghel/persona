package persona.core.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import persona.core.contracts.CoreText
import persona.core.contracts.GroupKeys
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.CollabCandidate
import persona.core.contracts.api.CollabCandidates
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SessionListExpired
import persona.core.contracts.api.SessionListFilter
import persona.core.contracts.api.SessionListsUnsupported
import persona.core.domain.sort.canSend
import persona.core.domain.sort.isSubtask
import persona.core.domain.tasks.shortSessionId

/** All sources belong to one pairing and use plain machine IDs. [conversations] reads this manager's chats. */
class RealCollabCandidates(
    private val managerId: String,
    private val transport: ChatTransport,
    private val conversations: suspend () -> List<Session>,
    private val machines: suspend () -> List<Machine> = transport::machines,
    private val features: () -> Set<String>,
    private val roster: () -> ManagerRoster? = { null },
    private val isCurrent: () -> Boolean,
) : CollabCandidates {
    init { require(managerId.isNotBlank()) }

    override suspend fun list(query: String): List<CollabCandidate> = withContext(Dispatchers.Default) {
        checkCurrent()
        val chats = withContext(RequestManager(managerId)) { conversations() }
        checkCurrent()
        val computers = machines().associateBy { it.id }
        checkCurrent()
        val scoped = "sessions_manager" in features()
        val singleOwner = roster()?.installed?.singleOrNull()?.id == managerId
        val text = query.trim()
        val chatKeys = chats.mapTo(hashSetOf()) { it.key }

        fun candidate(row: Session, persona: Boolean): CollabCandidate? {
            if (row.machineId.isBlank() || row.sessionId.isBlank() || GroupKeys.namespaceOf(row.machineId) != null) return null
            if (row.archived || row.deleted || row.hiddenByDirectory || row.isSpace || row.guest || row.origin == "aside") return null
            if (!row.manager.isNullOrBlank() && row.manager != managerId) return null
            val origin = computers[row.machineId]
            // A Persona chat may have failed over to a different computer without changing its key.
            val active = row.executionMachineId?.takeIf { persona && it.isNotBlank() } ?: row.machineId
            if (GroupKeys.namespaceOf(active) != null) return null
            val machine = computers[active]
            if (origin?.pending == true || machine?.pending == true) return null
            val machineOwner = origin?.manager
            if (!machineOwner.isNullOrBlank() && machineOwner != managerId) return null
            if (!machine?.manager.isNullOrBlank() && machine.manager != managerId) return null
            if (!persona) {
                if (row.assistant || row.key in chatKeys || row.isSubagent || row.isSubtask || !row.askingParentSessionId.isNullOrBlank()) return null
                // Older Hubs return every manager's sessions. Require a positive owner match in ambiguous rosters.
                if (!scoped && !singleOwner && row.manager != managerId && machineOwner != managerId) return null
            }
            val title = row.title.trim().ifEmpty { CoreText.of(CoreText.Key.DirectionUntitled).shown }
            val computer = machine?.displayName ?: CoreText.of(CoreText.Key.ComputerFallback).shown
            if (!title.contains(text, ignoreCase = true) && !computer.contains(text, ignoreCase = true)) return null
            // An idle Persona process can be released. A relay may resume the existing conversation.
            val available = machine?.online == true && (persona || row.isLive) && !row.starting && row.startError.isNullOrBlank() &&
                row.startErrorCode.isNullOrBlank() && row.canSend && row.capabilities?.send != false
            return CollabCandidate(row.key, title, computer, persona, available)
        }

        // The binding of a Persona chat carries only its conversation ID. Coding sessions need both IDs.
        val ambiguous = chatKeys.groupingBy { it.sessionId }.eachCount().filterValues { it > 1 }.keys
        val persona = chats.asSequence().filterNot { it.sessionId in ambiguous }
            .mapNotNull { candidate(it, true) }.distinctBy { it.key.sessionId }.toList()
        // The Hub's q matches titles but not computer names. Keep computer searches local, one summary page at a time.
        val localSearch = text.codePointCount(0, text.length) > MaxQueryCodePoints ||
            computers.values.any { it.displayName.contains(text, ignoreCase = true) }
        val filter = SessionListFilter(query = if (localSearch) "" else text, roots = false)
        val coding = withContext(RequestManager(if (scoped) managerId else "")) {
            readPages(filter) { candidate(it, false) }
        }
        checkCurrent()
        disambiguate(persona + coding)
    }

    /** Local labels only. Even both ends of two long addresses can match, and paging order can change. */
    private fun disambiguate(rows: List<CollabCandidate>): List<CollabCandidate> {
        val labels = mutableMapOf<SessionKey, String>()
        for (peers in rows.groupBy { Triple(it.persona, it.machineName, it.title) }.values) {
            if (peers.size < 2) continue
            val hints = peers.groupBy { "${shortSessionId(it.key.machineId)}/${shortSessionId(it.key.sessionId)}" }
            for ((hint, matches) in hints) {
                val ordered = matches.sortedWith(compareBy({ it.key.machineId }, { it.key.sessionId }))
                ordered.forEachIndexed { index, row ->
                    val suffix = if (matches.size == 1) hint else "$hint · ${index + 1}"
                    labels[row.key] = "${row.machineName} · $suffix"
                }
            }
        }
        return rows.map { row -> labels[row.key]?.let { row.copy(machineName = it) } ?: row }
    }

    /** Retain only projected rows across pages. A new snapshot must never include rows from an expired cursor. */
    private suspend fun readPages(
        filter: SessionListFilter,
        project: (Session) -> CollabCandidate?,
    ): Collection<CollabCandidate> {
        val results = linkedMapOf<SessionKey, CollabCandidate>()
        val cursors = hashSetOf<String>()
        var cursor: String? = null
        var restarted = false
        while (true) {
            checkCurrent()
            val page = try {
                transport.sessionPage(filter, cursor)
            } catch (expired: SessionListExpired) {
                if (cursor == null || restarted) throw expired
                restarted = true
                results.clear()
                cursors.clear()
                cursor = null
                continue
            } catch (unsupported: SessionListsUnsupported) {
                if (cursor != null) throw unsupported
                checkCurrent()
                val legacy = transport.sessions()
                checkCurrent()
                return legacy.asSequence().mapNotNull(project).distinctBy { it.key }.toList()
            }
            checkCurrent()
            for (session in page.sessions) {
                val row = project(session) ?: continue
                results.putIfAbsent(row.key, row)
            }
            if (!page.hasMore) return results.values
            val next = requireNotNull(page.nextCursor) { "Missing session page cursor" }
            require(next.isNotBlank() && cursors.add(next)) { "Invalid session page cursor" }
            cursor = next
        }
    }

    private suspend fun checkCurrent() {
        currentCoroutineContext().ensureActive()
        if (!isCurrent()) throw CancellationException("Collaboration scope changed")
    }
}

// The session list rejects longer q parameters (server/internal/sessionlist/params.go).
private const val MaxQueryCodePoints = 256
