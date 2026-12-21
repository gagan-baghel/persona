package persona.core.domain

import persona.core.contracts.AgentState
import persona.core.contracts.Session
import persona.core.contracts.UndeliveredReason
import persona.core.domain.sort.isBackgroundOnly
import persona.core.domain.sort.ownQueued

/** Predicted delivery mode for a follow-up message sent from the chat composer. */
enum class FollowUpDeliveryMode { Send, Immediate, Queue }

/** Explicit per-message delivery override (e.g. hardware shortcut). */
enum class FollowUpOverride { Immediate, Queue }

/** Pending turn option overrides chosen in the composer for the next Assistant message. */
data class FollowUpTurnOptions(
    val launcher: String? = null,
    val model: String? = null,
    val effort: String? = null,
    val permissionMode: String? = null,
)

/** Inputs describing the active session context and unified `interject_background` preference. */
data class FollowUpDeliveryOptions(
    val assistant: Boolean,
    val interject: Boolean,
    val interjectAvailable: Boolean = true,
    val backgroundEnded: Boolean = false,
    val heldBackground: Boolean = false,
    val cardWaits: Boolean = false,
    val next: FollowUpTurnOptions? = null,
)

/** Resolved optimistic queueing state and explicit `steer` wire field (`null` omits it). */
data class FollowUpSendPlan(
    val queueing: Boolean,
    val steer: Boolean? = null,
)

/**
 * Unified Queue vs Steer follow-up delivery rules shared by Assistant and coding Agent chats (#32511).
 * Mirrors `web/src/views/chat/follow-up-delivery.ts` and `server/internal/proto/session.go` (`BlocksSteer`).
 */
object FollowUpDelivery {
    fun hasNativeQueue(session: Session): Boolean = session.ownQueued > 0

    /** Whether an Agent session queues follow-up messages while a foreground turn is running. */
    fun agentQueuesFollowUp(session: Session): Boolean =
        hasNativeQueue(session) ||
            session.capabilities?.queueEdit == true ||
            session.capabilities?.queueSendNow == true ||
            session.spaceKind == "codex_app" ||
            session.agent == "agy" ||
            (session.sourceKind != "runtime" && (session.agent.isNullOrEmpty() || session.agent == "claude"))

    private fun canonicalLauncher(launcher: String?): String? =
        launcher?.trim()?.lowercase()?.takeIf(String::isNotEmpty)

    private fun sessionActualLauncher(session: Session): String? =
        canonicalLauncher(session.launcher) ?: canonicalLauncher(session.agent)

    private fun changesTurnOptions(session: Session, next: FollowUpTurnOptions?): Boolean {
        if (next == null) return false
        val currentLauncher = sessionActualLauncher(session)
        val nextLauncher = canonicalLauncher(next.launcher)
        val nextModel = next.model?.trim()?.takeIf(String::isNotEmpty)
        val nextEffort = next.effort?.trim()?.takeIf(String::isNotEmpty)
        val nextPerm = next.permissionMode?.trim()?.takeIf(String::isNotEmpty)
        val currentPerm = session.permissionMode?.trim()?.takeIf(String::isNotEmpty)
        return (nextLauncher != null && currentLauncher != null && nextLauncher != currentLauncher) ||
            (nextModel != null && nextModel != session.model && nextModel != session.requestedModel) ||
            (nextEffort != null && nextEffort != session.effort) ||
            (nextPerm != null && currentPerm != null && nextPerm != currentPerm)
    }

    /** Older hubs can flag an idle row as `needs_you` solely for expired receipts. Those inputs left the queue. */
    private fun onlyExpiredReceipts(session: Session): Boolean {
        val undelivered = session.undelivered
        return (session.status == "idle" || session.status == "done") &&
            !session.starting &&
            session.state != "working" &&
            session.backgroundWorking != true &&
            !session.backgroundWaiting &&
            session.pendingInteractions <= 0 &&
            session.view?.reason?.kind != "cards" &&
            session.attentionReason.isNullOrEmpty() &&
            session.pendingSwitch == null &&
            !session.switching &&
            !session.bypassPending &&
            !session.pendingInput &&
            session.queued.isNullOrEmpty() &&
            !undelivered.isNullOrEmpty() &&
            undelivered.all { it.state == "failed" && it.reason == UndeliveredReason.RECEIPT_EXPIRED }
    }

    /**
     * Strict safety guard: returns true while a busy session is waiting on user attention,
     * compaction, launcher/permission switch, or held background tasks, where follow-ups MUST
     * stay queued and NEVER send `steer: true`.
     */
    fun isSafetyGuarded(
        session: Session?,
        heldBackground: Boolean = false,
        cardWaits: Boolean = false,
    ): Boolean {
        if (session == null) return false
        val state = session.agentState
        if (session.compaction?.running == true || (cardWaits && state != AgentState.Offline)) return true
        if (session.status == "blocked") return true
        if (state == AgentState.NeedsYou) return !(!heldBackground && onlyExpiredReceipts(session))
        if (state == AgentState.Working && heldBackground) return true
        return session.pendingInteractions > 0 || session.pendingSwitch != null || session.bypassPending
    }

    /** Whether a busy follow-up in this session may steer the active turn via the single `steer` wire field. */
    fun canSteer(session: Session?, options: FollowUpDeliveryOptions): Boolean {
        if (session == null) return false
        if (isSafetyGuarded(session, options.heldBackground, options.cardWaits)) return false
        if (session.agentState != AgentState.Working || options.backgroundEnded || session.isBackgroundOnly()) return false
        if (hasNativeQueue(session)) return false
        if (options.assistant && (session.guest || session.origin == "inbox" || changesTurnOptions(session, options.next))) {
            return false
        }
        return true
    }

    /** Pre-send UI prediction from the visible session row and unified `interject_background` preference. */
    fun deliveryMode(session: Session?, options: FollowUpDeliveryOptions): FollowUpDeliveryMode {
        if (session == null) return FollowUpDeliveryMode.Send
        val state = session.agentState
        if (session.compaction?.running == true || (options.cardWaits && state != AgentState.Offline)) {
            return FollowUpDeliveryMode.Queue
        }
        if (session.status == "blocked") return FollowUpDeliveryMode.Queue
        if (state == AgentState.NeedsYou) {
            return if (!options.heldBackground && onlyExpiredReceipts(session)) {
                FollowUpDeliveryMode.Send
            } else {
                FollowUpDeliveryMode.Queue
            }
        }
        if (state != AgentState.Working) return FollowUpDeliveryMode.Send
        if (options.heldBackground) return FollowUpDeliveryMode.Queue
        if (options.backgroundEnded || session.isBackgroundOnly()) return FollowUpDeliveryMode.Send
        if (session.pendingInteractions > 0 || session.pendingSwitch != null || session.bypassPending) {
            return FollowUpDeliveryMode.Queue
        }
        if (options.interject && canSteer(session, options)) return FollowUpDeliveryMode.Immediate
        if (!options.assistant) {
            if (agentQueuesFollowUp(session)) return FollowUpDeliveryMode.Queue
            return if (session.agent == "codex") FollowUpDeliveryMode.Immediate else FollowUpDeliveryMode.Send
        }
        return FollowUpDeliveryMode.Queue
    }

    /**
     * Resolves optimistic queueing state and the single `steer` wire field for `POST .../messages`.
     * Never sets `steer = true` when safety guards or turn constraints disallow steering, and
     * omits `steer` (`null`) on older hubs that do not expose `interject_background`.
     */
    fun sendPlan(
        session: Session?,
        options: FollowUpDeliveryOptions,
        override: FollowUpOverride? = null,
        sendNow: Boolean = false,
        controlOrEdit: Boolean = false,
    ): FollowUpSendPlan {
        if (controlOrEdit) return FollowUpSendPlan(queueing = false)
        val mode = deliveryMode(session, options)
        val steerable = canSteer(session, options)
        if (!steerable) {
            return FollowUpSendPlan(queueing = mode == FollowUpDeliveryMode.Queue && !sendNow)
        }
        if (override == FollowUpOverride.Immediate) {
            return FollowUpSendPlan(queueing = false, steer = true)
        }
        if (override == FollowUpOverride.Queue) {
            return FollowUpSendPlan(queueing = true, steer = false)
        }
        if (!options.interjectAvailable) {
            return FollowUpSendPlan(queueing = mode == FollowUpDeliveryMode.Queue && !sendNow)
        }
        if (options.interject && mode == FollowUpDeliveryMode.Immediate) {
            return FollowUpSendPlan(queueing = false, steer = true)
        }
        if (!options.interject && mode == FollowUpDeliveryMode.Queue) {
            return FollowUpSendPlan(queueing = true, steer = false)
        }
        return FollowUpSendPlan(queueing = mode == FollowUpDeliveryMode.Queue && !sendNow)
    }

    /**
     * Whether the compact Queue / Steer toggle should appear in the composer.
     * Hidden when idle, safety-guarded, read-only, blocked, on older hubs omitting `interject_background`,
     * or on direct unqueued sessions that do not switch between Queue and Steer.
     */
    fun showsModeToggle(
        session: Session?,
        options: FollowUpDeliveryOptions,
        readOnly: Boolean = false,
        enabled: Boolean = true,
        blocked: Boolean = false,
    ): Boolean = session != null &&
        options.interjectAvailable &&
        !readOnly &&
        enabled &&
        !blocked &&
        canSteer(session, options) &&
        (options.assistant || agentQueuesFollowUp(session))
}
