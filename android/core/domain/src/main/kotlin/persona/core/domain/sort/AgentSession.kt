package persona.core.domain.sort

import persona.core.contracts.AgentState
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.WorkState
import persona.core.contracts.agentView
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonAsks
import persona.core.contracts.generated.ReasonBackground
import persona.core.contracts.generated.ReasonJustFinished
import persona.core.contracts.parseTime
import persona.core.contracts.waitsInBackgroundView
import java.time.Instant
import kotlinx.serialization.json.*

enum class AgentSeenPlace(val wire: String) { Unread("unread"), JustFinished("just_finished") }

/** Additional list fields are kept here until the wire model exposes them. */
data class AgentSession(
    val session: Session,
    val stateSince: String? = null,
    val hasRunningSubagent: Boolean = false,
    /** The open chat that was Unread when opened (iOS `AgentListOrder.held`), until its chat is left. */
    val heldInList: Boolean = false,
    /** The hub supplies the authoritative hierarchy; parent-id inference belongs only to older hubs. */
    val hierarchyKnown: Boolean = false,
    /** The open chat that was Just finished when opened ([heldAsFinished], #9786), until its chat is left: drawn seen. */
    val heldFinished: Boolean = false,
    /** The position of a row seen during this visit. A real new turn takes its usual position again. */
    val seenPlace: AgentSeenPlace? = null,
) {
    val id: String get() = session.key.path
    /**
     * The manager's view of this row (`Session.view`, docs/protocol/agent-states.md "Five phases"): its phase, reason,
     * whether Needs you counts it, and its rank. Every grouping, count and word of the list reads it.
     */
    val view: AgentView get() = session.agentView
    val phase: AgentPhase get() = view.phase
    /** The older host vocabulary, folded with its children: read receipts, the composer and terminal controls go by it. */
    val state: AgentState get() = session.foldedState
    val isLive: Boolean get() = state != AgentState.Offline
    val isQuiet: Boolean get() = state == AgentState.Idle || state == AgentState.Unknown
    val isWaiting: Boolean get() = isQuiet && (session.waiting
        ?: (session.loop != null || !session.background.isNullOrEmpty() || hasRunningSubagent || session.work?.hubWaits == true))
    /**
     * Awaiting Reply (#5096, D-A of docs/plans/plan-typed-core.md): Done, its reason the question nobody answered yet. Not
     * quiet: its space stays open and it stays out of the idle folds.
     */
    val asksYou: Boolean get() = view.reason is ReasonAsks
    /** Done, a turn the hub's triage found finished before anybody looked (#9751). */
    val justFinished: Boolean get() = view.reason is ReasonJustFinished
    /** Working, but all it still runs in the background only waits (#6045): the view's `background` reason, `waiting`. */
    val waitsInBackground: Boolean get() = session.waitsInBackgroundView
    /**
     * Working while its turn has ended, because background tasks or a workflow still run (#2935, #25145): its state is
     * written "Working (Background)" where a state is spelled out ([stateWord]). Assistant conversations honor the hub's
     * `background_working` / `view` (and legacy idle-turn `background` tasks), while Agent sessions keep their workflow
     * detection.
     */
    val isBackgroundWorking: Boolean get() {
        if (state != AgentState.Working || waitsInBackground) return false
        if (session.assistant) {
            val backgroundReason = (session.view?.reason as? ReasonBackground)?.let { it.waiting != true } == true
            val legacyBackgroundOnly = session.backgroundWorking == null &&
                session.view == null &&
                session.status != "working" &&
                !session.background.isNullOrEmpty()
            return session.backgroundWorking == true || backgroundReason || legacyBackgroundOnly
        }
        // a summary row's count also covers a run it sends no progress for (an older runtime's background entry, #5888)
        return session.runningWorkflows.isNotEmpty() || (session.waiting != null && (session.runningWorkflowsCount ?: 0) > 0)
    }
    /** The manager already weighed the mutes into a view it sent; an older manager's row is muted here, as before. */
    fun awaitsReply(mutes: AgentPreferences): Boolean = asksYou && (session.view != null || !mutes.mutes(this))
    fun justFinished(mutes: AgentPreferences): Boolean = justFinished && (session.view != null || !mutes.mutes(this))
    /** Held rows stay out of idle folds; quiet-space membership separately includes [AgentSpace.quiet]. */
    fun stays(mutes: AgentPreferences): Boolean = !isQuiet || heldInList || isWaiting || awaitsReply(mutes) || justFinished(mutes)
    val updatedAt: Instant? get() = parseTime(session.updatedAt)
    val sortDate: Instant? get() = if (state == AgentState.Working) parseTime(stateSince) ?: updatedAt else updatedAt
    val spacePreferenceKey: String? get() = session.spaceName?.let { "${session.machineId}/$it" }
    val todo get() = session.todo
    /**
     * The row says Just finished, in Unread's color (#9786): [justFinished], but not the open chat held in that place
     * ([heldFinished]), which this phone has seen.
     */
    val showsJustFinished: Boolean get() = justFinished && !heldFinished
    /**
     * Finished and nobody has seen it, muted or not: Unread, or Just finished (what Mark all as read marks, the web's
     * `unseen`). Seeing it on this phone takes it out at once (`listSession` in feature:agents).
     */
    val unseen: Boolean get() = state == AgentState.Unread || showsJustFinished

    fun placingSeenRow(place: AgentSeenPlace?, mutes: AgentPreferences): AgentSession {
        if (!isQuiet || unseen) return this
        return when (place) {
            AgentSeenPlace.Unread -> copy(heldInList = true, seenPlace = place)
            AgentSeenPlace.JustFinished -> if (state == AgentState.Idle && !mutes.mutes(this)) {
                heldAsFinished().copy(seenPlace = place)
            } else this
            null -> this
        }
    }

    /**
     * The open chat that was Just finished when opened (#9786), as the list keeps it until the chat is left: this phone's
     * seen, and then the hub's list, take the flag off, but it keeps Just finished's place, its rank and its space open
     * ([justFinished]), drawn seen ([showsJustFinished]), as [heldInList] keeps an Unread one in Unread's. The flag rides on
     * the session, so the shared core's DEBUG shadow reads the same row.
     */
    fun heldAsFinished(): AgentSession =
        copy(heldFinished = true, session = session.copy(work = (session.work ?: WorkState()).copy(justFinished = true),
            view = session.view?.copy(phase = AgentPhase.Done, reason = ReasonJustFinished(), rank = 22)))

    companion object {
        fun fromJson(value: JsonObject) = AgentSession(
            JsonCodec.decodeFromJsonElement(Session.serializer(), value),
            value["state_since"]?.jsonPrimitive?.contentOrNull,
            (value["subagents"] as? JsonArray).orEmpty().any {
                it.jsonObject["running"]?.jsonPrimitive?.booleanOrNull == true
            },
        )
    }
}

/** Hub derivation is deliberately separate from client decoding. */
fun deriveHubState(session: Session, seenAt: Instant?): AgentState {
    if (session.pendingInteractions > 0 || session.status == "blocked") return AgentState.NeedsYou
    if (session.status == "done") {
        val updated = parseTime(session.updatedAt)
        return if (seenAt != null && (updated == null || seenAt >= updated.minusSeconds(2))) {
            AgentState.Idle
        } else AgentState.Unread
    }
    return AgentState.of(null, session.status)
}

data class AgentPreferences(
    val spaces: List<String> = emptyList(),
    val sessions: List<String> = emptyList(),
    val allowed: Set<String> = emptySet(),
) {
    fun mutes(sessionId: String, spaceKey: String?): Boolean =
        sessionId in sessions || (sessionId !in allowed && spaceKey != null && spaceKey in spaces)

    fun mutes(session: AgentSession): Boolean = mutes(session.id, session.spacePreferenceKey)
}
