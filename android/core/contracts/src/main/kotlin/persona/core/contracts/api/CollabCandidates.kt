package persona.core.contracts.api

import persona.core.contracts.SessionKey

/** A seat target on the selected manager. The machine in [key] is the single Hub's wire ID. */
data class CollabCandidate(
    val key: SessionKey,
    val title: String,
    val machineName: String,
    val persona: Boolean,
    /** Locally known availability only. The manager authorizes and dispatches each turn. */
    val available: Boolean,
)

/** Reads the seat picker independently of the visible Agents list and its filters. */
interface CollabCandidates {
    suspend fun list(query: String): List<CollabCandidate>
}
