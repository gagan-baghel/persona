package persona.core.domain.tasks

import java.time.Clock
import java.time.Duration
import java.time.Instant
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.contracts.parseTime

/**
 * Pure, thread-safe state machine tracking recorded owner answers by `(todoId, round)` and `X-Persona-Op-Id`
 * (`spec/fixtures/todo-writes/outcomes.json`, #25289 / #25446).
 *
 * Rules:
 * - Recording is not delivery: `delivered: "pending"` stays [TodoAnswerDeliveryStatus.Pending] while
 *   `todo_send_state` emits `processing` or `unknown`.
 * - Settled later, once: a trusted `todo_send_state` event (`hello.todoSendState == 1` on the current socket
 *   generation) transitions a pending op once to [TodoAnswerDeliveryStatus.Delivered] (on `"delivered"`) or
 *   [TodoAnswerDeliveryStatus.RecordedRefused] (on `"failed"`). Subsequent events for the same op id change nothing.
 * - Older hubs without `todo_send_state: 1` never block or trust forged frames; pending states resolve via reload.
 */
class TodoAnswerDeliveryTracker(
    private val clock: Clock = Clock.systemUTC(),
) : TodoSendReceiptSource {
    private data class EarlySettlement(
        val todoId: String,
        val status: TodoAnswerDeliveryStatus,
    )

    private val byRound = LinkedHashMap<String, TodoAnswerDeliveryRecord>()
    private val opToRound = LinkedHashMap<String, String>()
    private val settledOps = LinkedHashSet<String>()
    private val earlySettlements = LinkedHashMap<String, EarlySettlement>()
    private val mutable = MutableStateFlow<Map<String, TodoAnswerDeliveryRecord>>(emptyMap())

    override val todoAnswerDeliveries: StateFlow<Map<String, TodoAnswerDeliveryRecord>> = mutable.asStateFlow()

    @Synchronized
    fun deliveryFor(todoId: String, round: String): TodoAnswerDeliveryRecord? =
        byRound[TodoAnswerDeliveryRecord.roundKeyOf(todoId, round)]

    /**
     * Registers a `200`/`202` `delivered: "pending"` answer under [operationId].
     * If a trusted final `todo_send_state` for [operationId] already arrived before the HTTP reply returned,
     * the record settles immediately and the settled record is returned.
     */
    @Synchronized
    fun trackPending(
        todoId: String,
        round: String,
        operationId: String,
        chosen: String? = null,
        deliveryRef: String? = null,
    ): TodoAnswerDeliveryRecord {
        val roundKey = TodoAnswerDeliveryRecord.roundKeyOf(todoId, round)
        val normalizedOp = operationId.trim().lowercase()
        val now = clock.instant()
        detachPreviousOp(roundKey)

        val early = if (normalizedOp.isNotEmpty()) earlySettlements.remove(normalizedOp) else null
        val record = if (early != null && early.todoId == todoId.trim()) {
            settledOps += normalizedOp
            TodoAnswerDeliveryRecord(
                todoId = todoId.trim(),
                round = round.trim(),
                operationId = normalizedOp,
                status = early.status,
                chosen = chosen?.takeIf(String::isNotBlank),
                deliveryRef = deliveryRef?.takeIf(String::isNotBlank),
                updatedAt = now,
            )
        } else {
            if (normalizedOp.isNotEmpty()) {
                opToRound[normalizedOp] = roundKey
            }
            TodoAnswerDeliveryRecord(
                todoId = todoId.trim(),
                round = round.trim(),
                operationId = normalizedOp,
                status = TodoAnswerDeliveryStatus.Pending,
                chosen = chosen?.takeIf(String::isNotBlank),
                deliveryRef = deliveryRef?.takeIf(String::isNotBlank),
                updatedAt = now,
            )
        }
        byRound[roundKey] = record
        trimAndPublish(now)
        return record
    }

    /** Records an immediate HTTP `423`/`409` `recorded: true` refusal so the round stays recorded and retryable. */
    @Synchronized
    fun recordRefused(
        todoId: String,
        round: String,
        operationId: String = "",
        chosen: String? = null,
        reason: String? = null,
        dialog: String? = null,
        terminal: SessionKey? = null,
    ): TodoAnswerDeliveryRecord {
        val roundKey = TodoAnswerDeliveryRecord.roundKeyOf(todoId, round)
        val normalizedOp = operationId.trim().lowercase()
        val now = clock.instant()
        detachPreviousOp(roundKey)
        if (normalizedOp.isNotEmpty()) {
            settledOps += normalizedOp
            earlySettlements.remove(normalizedOp)
        }
        val record = TodoAnswerDeliveryRecord(
            todoId = todoId.trim(),
            round = round.trim(),
            operationId = normalizedOp,
            status = TodoAnswerDeliveryStatus.RecordedRefused,
            chosen = chosen?.takeIf(String::isNotBlank),
            reason = reason?.trim()?.takeIf(String::isNotEmpty),
            dialog = dialog?.trim()?.takeIf(String::isNotEmpty),
            terminal = terminal,
            updatedAt = now,
        )
        byRound[roundKey] = record
        trimAndPublish(now)
        return record
    }

    /** Records an immediate HTTP settlement (`Delivered` or `RecordedForSupervisor`) for a round. */
    @Synchronized
    fun recordSettled(
        todoId: String,
        round: String,
        status: TodoAnswerDeliveryStatus,
        operationId: String = "",
        chosen: String? = null,
    ): TodoAnswerDeliveryRecord {
        val roundKey = TodoAnswerDeliveryRecord.roundKeyOf(todoId, round)
        val normalizedOp = operationId.trim().lowercase()
        val now = clock.instant()
        detachPreviousOp(roundKey)
        if (normalizedOp.isNotEmpty()) {
            settledOps += normalizedOp
            earlySettlements.remove(normalizedOp)
        }
        val record = TodoAnswerDeliveryRecord(
            todoId = todoId.trim(),
            round = round.trim(),
            operationId = normalizedOp,
            status = status,
            chosen = chosen?.takeIf(String::isNotBlank),
            updatedAt = now,
        )
        byRound[roundKey] = record
        trimAndPublish(now)
        return record
    }

    /**
     * Applies one incoming `todo_send_state` event if and only if [trustedHello] authorizes `todo_send_state: 1`
     * on the same authenticated socket generation.
     *
     * Returns the newly settled [TodoAnswerDeliveryRecord] when a tracked [TodoAnswerDeliveryStatus.Pending] op
     * transitions to its terminal state ([TodoAnswerDeliveryStatus.Delivered] or [TodoAnswerDeliveryStatus.RecordedRefused]),
     * or null for `processing`, `unknown`, untrusted frames, unknown ops, or already-settled ops.
     */
    @Synchronized
    fun onEvent(event: TodoSendStateEvent, trustedHello: SocketHello?): TodoAnswerDeliveryRecord? {
        if (trustedHello == null || trustedHello.hello.todoSendState != 1) return null
        if (event.socketGeneration != trustedHello.generation) return null
        if (parseTime(event.at) == null) return null
        val opId = event.clientOpId.trim().lowercase()
        val todoId = event.todoId.trim()
        if (opId.isEmpty() || todoId.isEmpty()) return null

        val targetStatus = when (event.state) {
            "delivered" -> TodoAnswerDeliveryStatus.Delivered
            "failed" -> TodoAnswerDeliveryStatus.RecordedRefused
            // processing and unknown keep the pending answer waiting for its final settlement (#25289).
            "processing", "unknown" -> return null
            else -> return null
        }

        if (opId in settledOps) return null

        val roundKey = opToRound[opId]
        if (roundKey == null) {
            // WS settlement can beat the HTTP 200/202 response; buffer once until trackPending() registers this op.
            earlySettlements.putIfAbsent(opId, EarlySettlement(todoId = todoId, status = targetStatus))
            trimEarlySettlements()
            return null
        }

        val current = byRound[roundKey] ?: return null
        if (current.todoId != todoId || current.status != TodoAnswerDeliveryStatus.Pending) {
            opToRound.remove(opId)
            settledOps += opId
            return null
        }

        opToRound.remove(opId)
        settledOps += opId
        // Stamp retention time with the local clock so hub/device clock skew never evicts a fresh settlement.
        val now = clock.instant()
        val settled = current.copy(status = targetStatus, updatedAt = now)
        byRound[roundKey] = settled
        trimAndPublish(now)
        return settled
    }

    /**
     * Reconciles currently tracked [TodoAnswerDeliveryStatus.Pending] records against an authoritative server
     * `todos` snapshot from `GET /api/v1/todos`.
     *
     * Because the server records `AcceptedAt` as soon as an answer enters `delivery: "pending"`, `GET /api/v1/todos`
     * omits `todo.ask` (`ask == null`) throughout the pending window and only re-exposes the round if delivery fails
     * (`delivery: "blocked"`). Therefore, an open task (`!isDone && cancelledAt == null`) with `ask == null` or the
     * same non-blocked round MUST stay [TodoAnswerDeliveryStatus.Pending] regardless of `operationId` or
     * [hasTodoSendState]:
     * - If the snapshot marks the same round `blocked` on `todo.ask` or `todo.view.asks`, settles to
     *   [TodoAnswerDeliveryStatus.RecordedRefused] (enriching `chosen` and `terminal` from the blocked ask).
     * - If the task is gone from the snapshot (`todo == null`), closed (`isDone || cancelledAt != null`), or has
     *   advanced to a different non-empty own ask round, settles to [TodoAnswerDeliveryStatus.Delivered].
     * - Otherwise keeps [TodoAnswerDeliveryStatus.Pending].
     *
     * Returns the newly settled records in map iteration order.
     */
    @Synchronized
    fun reconcileWithTodos(
        todos: List<Todo>,
        @Suppress("UNUSED_PARAMETER") hasTodoSendState: Boolean = true,
    ): List<TodoAnswerDeliveryRecord> {
        if (byRound.isEmpty()) return emptyList()
        val todosById = todos.associateBy { it.id }
        val now = clock.instant()
        val settled = mutableListOf<TodoAnswerDeliveryRecord>()

        for ((roundKey, record) in byRound.entries.toList()) {
            if (record.status != TodoAnswerDeliveryStatus.Pending) continue
            val round = record.round.trim()
            val todo = todosById[record.todoId]
            val blockedTopAsk = todo?.ask?.takeIf {
                it.delivery == ASK_DELIVERY_BLOCKED && it.askedAt.trim() == round
            }
            val blockedViewAsk = todo?.view?.asks?.firstOrNull {
                it.delivery == ASK_DELIVERY_BLOCKED && it.round?.trim() == round
            }
            val isRoundBlocked = todo != null && (blockedTopAsk != null || blockedViewAsk != null)
            val isClosed = todo != null && (todo.isDone || todo.cancelledAt != null)
            val hasDifferentRound = todo != null && hasDifferentOwnAskRound(todo, round)

            val targetStatus: TodoAnswerDeliveryStatus? = when {
                isRoundBlocked -> TodoAnswerDeliveryStatus.RecordedRefused
                todo == null || isClosed || hasDifferentRound -> TodoAnswerDeliveryStatus.Delivered
                else -> null
            }

            if (targetStatus == null) continue

            detachPreviousOp(roundKey)
            if (record.operationId.isNotEmpty()) {
                settledOps += record.operationId
                earlySettlements.remove(record.operationId)
            }
            val updated = if (targetStatus == TodoAnswerDeliveryStatus.RecordedRefused) {
                val chosen = record.chosen?.takeIf(String::isNotBlank)
                    ?: blockedTopAsk?.chosen?.takeIf(String::isNotBlank)
                    ?: blockedViewAsk?.chosen?.takeIf(String::isNotBlank)
                val terminal = record.terminal
                    ?: blockedTopAsk?.resumeTerminal
                        ?.takeIf { it.machineId.raw.isNotBlank() && it.sessionId.raw.isNotBlank() }
                        ?.let { SessionKey(it.machineId.raw, it.sessionId.raw) }
                    ?: blockedViewAsk?.run
                        ?.takeIf { it.machineId.raw.isNotBlank() && it.sessionId.raw.isNotBlank() }
                        ?.let { SessionKey(it.machineId.raw, it.sessionId.raw) }
                    ?: todo?.blockedDecisionTerminal()
                record.copy(
                    status = TodoAnswerDeliveryStatus.RecordedRefused,
                    chosen = chosen,
                    terminal = terminal,
                    updatedAt = now,
                )
            } else {
                record.copy(
                    status = targetStatus,
                    updatedAt = now,
                )
            }
            byRound[roundKey] = updated
            settled += updated
        }

        if (settled.isNotEmpty()) {
            trimAndPublish(now)
        }
        return settled
    }

    private fun hasDifferentOwnAskRound(todo: Todo, round: String): Boolean {
        val topRound = todo.ask?.askedAt?.trim().orEmpty()
        if (topRound.isNotEmpty() && topRound != round) return true
        return todo.view?.asks?.any { ask ->
            !ask.id.trim().startsWith("step:") &&
                ask.round?.trim()?.let { it.isNotEmpty() && it != round } == true
        } == true
    }

    @Synchronized
    fun clearRound(todoId: String, round: String) {
        val roundKey = TodoAnswerDeliveryRecord.roundKeyOf(todoId, round)
        detachPreviousOp(roundKey)
        if (byRound.remove(roundKey) != null) {
            mutable.value = LinkedHashMap(byRound)
        }
    }

    private fun detachPreviousOp(roundKey: String) {
        val previous = byRound[roundKey] ?: return
        if (previous.operationId.isNotEmpty() && opToRound[previous.operationId] == roundKey) {
            opToRound.remove(previous.operationId)
        }
    }

    private fun trimAndPublish(now: Instant) {
        val cutoff = now.minus(Lifetime)
        val expired = byRound.entries.filter { it.value.updatedAt.isBefore(cutoff) }.map { it.key }
        expired.forEach { key ->
            detachPreviousOp(key)
            byRound.remove(key)
        }
        while (byRound.size > MaxRecords) {
            val oldestKey = byRound.keys.first()
            detachPreviousOp(oldestKey)
            byRound.remove(oldestKey)
        }
        while (settledOps.size > MaxSettledOps) {
            settledOps.remove(settledOps.first())
        }
        trimEarlySettlements()
        mutable.value = LinkedHashMap(byRound)
    }

    private fun trimEarlySettlements() {
        while (earlySettlements.size > MaxRecords) {
            earlySettlements.remove(earlySettlements.keys.first())
        }
    }

    private companion object {
        const val MaxRecords = 128
        const val MaxSettledOps = 256
        val Lifetime: Duration = Duration.ofMinutes(15)
    }
}
