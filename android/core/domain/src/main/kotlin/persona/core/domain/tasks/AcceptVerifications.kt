package persona.core.domain.tasks

import persona.core.contracts.Todo
import persona.core.contracts.api.AcceptVerificationItem
import persona.core.contracts.api.AcceptVerificationResult
import persona.core.contracts.api.AcceptVerificationsResponse
import persona.core.contracts.api.AcceptVerificationsUnsupportedException
import persona.core.contracts.api.hubCodedFailure

/** Minimum number of plain verifications required before showing "Accept all N". */
const val ACCEPT_ALL_VERIFICATIONS_MIN = 2

/** Maximum number of items accepted in one batch request (matches the hub limit). */
const val ACCEPT_ALL_VERIFICATIONS_MAX = 50

/** Batch payload ready to send to `POST /api/v1/todos/accept-verifications` for the main conversation. */
data class AcceptVerificationsBatch(
    val conversation: String,
    val items: List<AcceptVerificationItem>,
) {
    val count: Int get() = items.size
}

/** Visual severity for batch verification feedback. */
enum class AcceptVerificationsTone { Success, Info, Error }

/** Pure domain outcome of a batch verification call, ready for localized presentation. */
sealed interface AcceptVerificationsFeedback {
    val tone: AcceptVerificationsTone

    /** Every submitted verification was accepted or already handled. */
    data class AllVerified(val verified: Int) : AcceptVerificationsFeedback {
        override val tone: AcceptVerificationsTone get() = AcceptVerificationsTone.Success
    }

    /** Remaining items were all skipped because an Agent is still running (`active_work`). */
    data class PartialActiveWork(val verified: Int, val remaining: Int) : AcceptVerificationsFeedback {
        override val tone: AcceptVerificationsTone get() = AcceptVerificationsTone.Info
    }

    /** Partial completion or zero items accepted while some remain for one-by-one review. */
    data class PartialOrNone(val verified: Int, val remaining: Int) : AcceptVerificationsFeedback {
        override val tone: AcceptVerificationsTone
            get() = if (verified > 0) AcceptVerificationsTone.Info else AcceptVerificationsTone.Error
    }

    /** Older hub returned 404 / 405 / 501 without the batch verification route. */
    data object UnsupportedHub : AcceptVerificationsFeedback {
        override val tone: AcceptVerificationsTone get() = AcceptVerificationsTone.Info
    }

    /** Transport, authorization, or server failure prevented batch verification. */
    data class RequestFailed(val error: Throwable) : AcceptVerificationsFeedback {
        override val tone: AcceptVerificationsTone get() = AcceptVerificationsTone.Error
    }
}

/**
 * Returns the batch item for [todo] if it waits solely on optional owner verification (`user_check`), or `null` when
 * the task is closed, cancelled, has pending agent asks, awaits an owner decision/approval, failed to start, was
 * dismissed for this round, or awaits a supervisor acceptance recheck.
 */
fun acceptVerificationItem(
    todo: Todo,
    asks: Int = 0,
    awaitingRecheck: Boolean = false,
): AcceptVerificationItem? {
    val id = todo.id.trim()
    if (id.isEmpty()) return null
    if (todo.isDone || todo.isCancelled || !todo.startError.isNullOrBlank()) return null
    if (asks > 0 || awaitingRecheck) return null
    if (todo.reviewState != "user_check") return null
    if (todo.decisionDismissed()) return null
    if (todo.hold?.unblock == HoldUnblock.User) return null
    if (todo.supervision?.acceptanceRecheck != null) return null

    val ask = todo.ask
    if (ask != null) {
        val outcome = ask.outcome.orEmpty().trim()
        if (outcome.isNotEmpty() && outcome != "done") return null
        if (!ask.question.isNullOrBlank() || !ask.options.isNullOrEmpty()) return null
        val round = ask.askedAt.trim().takeIf(String::isNotEmpty)
        return AcceptVerificationItem(todoId = id, askedAt = round)
    }
    return AcceptVerificationItem(todoId = id, askedAt = null)
}

/**
 * Builds the batch verification request from the displayed tray [rows] in tray order.
 * Returns `null` outside the main conversation or when fewer than [ACCEPT_ALL_VERIFICATIONS_MIN] plain verifications
 * are eligible. Deduplicates by `todo_id` and caps at [ACCEPT_ALL_VERIFICATIONS_MAX].
 */
fun acceptAllVerificationsBatch(
    conversation: String,
    main: String?,
    rows: List<TrayNeedsYouRow>,
    awaitingRecheckIds: Set<String> = emptySet(),
): AcceptVerificationsBatch? {
    val cleanConversation = conversation.trim()
    val cleanMain = main?.trim().orEmpty()
    if (cleanConversation.isEmpty() || cleanMain.isEmpty() || cleanConversation != cleanMain) return null
    val out = ArrayList<AcceptVerificationItem>()
    val seen = HashSet<String>()
    for (row in rows) {
        val taskRow = row as? TrayNeedsYouRow.Task ?: continue
        val entry = taskRow.entry
        if (entry.status == TriageStatus.Failed || entry.status == TriageStatus.Interrupted) continue
        val item = acceptVerificationItem(
            todo = entry.todo,
            asks = entry.asks.size,
            awaitingRecheck = entry.todo.id in awaitingRecheckIds,
        ) ?: continue
        if (seen.add(item.todoId)) {
            out += item
            if (out.size >= ACCEPT_ALL_VERIFICATIONS_MAX) break
        }
    }
    if (out.size < ACCEPT_ALL_VERIFICATIONS_MIN) return null
    return AcceptVerificationsBatch(conversation = cleanConversation, items = out)
}

/** Summarizes a server response from `POST /api/v1/todos/accept-verifications` into user-facing feedback state. */
fun summarizeAcceptVerifications(response: AcceptVerificationsResponse): AcceptVerificationsFeedback {
    val hasExplicitCounts = response.accepted > 0 || response.handled > 0 || response.skipped > 0 || response.failed > 0
    val verified = if (hasExplicitCounts) {
        response.verifiedCount
    } else {
        response.results.count {
            it.result == AcceptVerificationResult.RESULT_ACCEPTED ||
                it.result == AcceptVerificationResult.RESULT_HANDLED
        }
    }
    val remaining = if (hasExplicitCounts) {
        response.remainingCount
    } else {
        response.results.count {
            it.result == AcceptVerificationResult.RESULT_SKIPPED ||
                it.result == AcceptVerificationResult.RESULT_FAILED
        }
    }
    val activeWorkSkipped = response.activeWorkSkippedCount
    return when {
        remaining == 0 && verified > 0 -> AcceptVerificationsFeedback.AllVerified(verified)
        remaining > 0 && activeWorkSkipped == remaining ->
            AcceptVerificationsFeedback.PartialActiveWork(verified, remaining)
        else -> AcceptVerificationsFeedback.PartialOrNone(verified, remaining)
    }
}

/** Maps a batch verification throwable into unsupported-hub fallback or generic failure feedback. */
fun summarizeAcceptVerificationsFailure(error: Throwable): AcceptVerificationsFeedback {
    if (error is AcceptVerificationsUnsupportedException) return AcceptVerificationsFeedback.UnsupportedHub
    val status = hubCodedFailure(error)?.status
    if (status == 404 || status == 405 || status == 501) return AcceptVerificationsFeedback.UnsupportedHub
    return AcceptVerificationsFeedback.RequestFailed(error)
}
