package persona.feature.chat

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import persona.core.contracts.AgentState
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.generated.AgentPhase
import persona.core.domain.lines.ApiErrorInfo
import persona.core.domain.lines.CompactedNotice

internal const val COMPACTION_WAIT_TIMEOUT_MS = 5L * 60_000L
internal const val TERMINAL_COMPACTION_SETTLE_MS = 1_500L

internal enum class CompactionOutcome {
    Done,
    Failed,
    TimedOut,
    Cancelled,
}

internal data class CompactionResult(
    val outcome: CompactionOutcome,
    val error: String? = null,
)

internal data class TerminalCompactionSnapshot(
    /** Highest `seq` present before `/compact` was sent; older paged/replayed items have `seq <= afterSeq`. */
    val afterSeq: Int,
    /** Item IDs already present before `/compact` was sent. */
    val knownIds: Set<String>,
    /** `client_msg_id` of the `/compact` command sent by this recovery flow. */
    val commandMsgId: String,
)

private fun isCompactionBoundaryItem(item: Item): Boolean =
    item.kind == "notice" && (
        item.compact != null ||
            (item.task == null && item.wake != true && item.text.orEmpty().trim() == CompactedNotice)
    )

/** Captures the transcript watermark right before sending `/compact`. */
internal fun snapshotTerminalCompaction(items: List<Item>, commandMsgId: String): TerminalCompactionSnapshot {
    var afterSeq = 0
    val knownIds = HashSet<String>(items.size)
    for (item in items) {
        knownIds += item.id
        if (item.seq > afterSeq) afterSeq = item.seq
    }
    return TerminalCompactionSnapshot(afterSeq, knownIds, commandMsgId)
}

private fun postCommandItems(items: List<Item>, snapshot: TerminalCompactionSnapshot): List<Item> =
    items.filter { it.id !in snapshot.knownIds && it.seq > snapshot.afterSeq }

/** Whether a new compaction boundary was written strictly after the pre-command watermark (and command item, if present). */
internal fun hasPostCommandBoundary(items: List<Item>, snapshot: TerminalCompactionSnapshot): Boolean {
    val post = postCommandItems(items, snapshot)
    // Claude records `/compact` as a user item; Antigravity maps it to a system notice carrying the same client_msg_id.
    val cmdItem = post.firstOrNull { it.clientMsgId == snapshot.commandMsgId && (it.role == "user" || it.role == "system") }
    val minSeq = cmdItem?.seq ?: snapshot.afterSeq
    return post.any { item ->
        isCompactionBoundaryItem(item) && (if (cmdItem != null) item.seq >= minSeq else item.seq > snapshot.afterSeq)
    }
}

/** Whether any API error or error notice appeared strictly after the pre-command watermark. */
internal fun hasPostCommandError(items: List<Item>, snapshot: TerminalCompactionSnapshot): Boolean {
    for (item in postCommandItems(items, snapshot)) {
        if ((item.role == "assistant" && item.kind == "text") || item.kind == "notice") {
            if (item.isError == true || ApiErrorInfo.parse(item.text) != null) return true
        }
    }
    return false
}

private fun compactionSig(compaction: SessionCompaction?): String =
    compaction?.let { "${it.startedAt.orEmpty()}|${it.state}|${it.finishedAt.orEmpty()}" }.orEmpty()

/**
 * Waits for an assistant conversation's `session.compaction` to settle to a new `"done"` or `"failed"` state.
 * Mirrors Web `waitForAssistantCompaction`.
 */
internal suspend fun waitForAssistantCompaction(
    sessionFlow: Flow<Session?>,
    before: SessionCompaction?,
    timeoutMs: Long = COMPACTION_WAIT_TIMEOUT_MS,
): CompactionResult {
    val prevSig = compactionSig(before)
    val prevStart = before?.startedAt.orEmpty()
    val prevFinish = before?.finishedAt.orEmpty()
    var sawRunning = false
    val result = withTimeoutOrNull(timeoutMs) {
        val outcome = CompletableDeferred<CompactionResult>()
        val collector = launch {
            sessionFlow.collect { session ->
                val c = session?.compaction ?: return@collect
                if (c.running) {
                    sawRunning = true
                    return@collect
                }
                val fresh = sawRunning ||
                    compactionSig(c) != prevSig ||
                    c.startedAt.orEmpty() != prevStart ||
                    c.finishedAt.orEmpty() != prevFinish
                if (!fresh) return@collect
                when {
                    c.done -> outcome.complete(CompactionResult(CompactionOutcome.Done))
                    c.failed -> outcome.complete(CompactionResult(CompactionOutcome.Failed, c.error?.takeIf(String::isNotBlank)))
                }
            }
        }
        try {
            outcome.await()
        } finally {
            collector.cancel()
        }
    }
    return result ?: CompactionResult(CompactionOutcome.TimedOut)
}

/**
 * Starts watching for a terminal `/compact` BEFORE `/compact` is sent, avoiding a race if the terminal
 * transitions `idle -> working -> idle` while the send HTTP request is still in flight.
 *
 * Requires ALL of:
 * 1. The terminal transitioned through `"working"` after watching began (`sawWorking`).
 * 2. The terminal returned to idle (not offline / needs_you).
 * 3. A new compaction boundary appeared strictly after `snapshot.afterSeq` (and not in `snapshot.knownIds`).
 * 4. No post-command API error or error notice appeared (checked unconditionally, even if a boundary also appeared).
 */
internal class TerminalCompactionWatcher(
    private val scope: CoroutineScope,
    private val snapshot: TerminalCompactionSnapshot,
    private val sessionFlow: StateFlow<Session?>,
    private val itemsFlow: StateFlow<List<Item>>,
    private val timeoutMs: Long = COMPACTION_WAIT_TIMEOUT_MS,
    private val settleMs: Long = TERMINAL_COMPACTION_SETTLE_MS,
) {
    private val lock = Any()
    private val deferred = CompletableDeferred<CompactionOutcome>()
    private var delivered = false
    private var sawWorking = false
    private var settleJob: Job? = null
    private val watcherJob: Job

    init {
        watcherJob = scope.launch {
            val sessionCollector = launch { sessionFlow.collect { check() } }
            val itemsCollector = launch { itemsFlow.collect { check() } }
            val timeoutJob = launch {
                delay(timeoutMs)
                finish(CompactionOutcome.TimedOut)
            }
            try {
                deferred.await()
            } finally {
                synchronized(lock) {
                    settleJob?.cancel()
                    settleJob = null
                }
                sessionCollector.cancel()
                itemsCollector.cancel()
                timeoutJob.cancel()
            }
        }
        check()
    }

    fun markDelivered() {
        synchronized(lock) { delivered = true }
        check()
    }

    fun cancel() {
        finish(CompactionOutcome.Cancelled)
    }

    suspend fun await(): CompactionOutcome = deferred.await()

    private fun finish(outcome: CompactionOutcome) {
        synchronized(lock) {
            settleJob?.cancel()
            settleJob = null
        }
        deferred.complete(outcome)
        watcherJob.cancel()
    }

    private fun check() {
        if (deferred.isCompleted) return
        val items = itemsFlow.value
        if (hasPostCommandError(items, snapshot)) {
            finish(CompactionOutcome.Failed)
            return
        }
        val session = sessionFlow.value ?: return
        val isWorking = session.status == "working" ||
            session.agentState == AgentState.Working ||
            session.view?.phase == AgentPhase.Working
        if (isWorking) {
            synchronized(lock) {
                sawWorking = true
                settleJob?.cancel()
                settleJob = null
            }
            return
        }
        val isOffline = session.status == "offline" || session.agentState == AgentState.Offline
        if (isOffline || session.needsYou()) {
            finish(CompactionOutcome.Failed)
            return
        }
        val ready = synchronized(lock) { delivered && sawWorking }
        if (!ready) return
        if (hasPostCommandBoundary(items, snapshot)) {
            finish(CompactionOutcome.Done)
            return
        }
        synchronized(lock) {
            if (settleJob == null && !deferred.isCompleted) {
                settleJob = scope.launch {
                    delay(settleMs)
                    val latest = itemsFlow.value
                    if (!hasPostCommandError(latest, snapshot) && hasPostCommandBoundary(latest, snapshot)) {
                        finish(CompactionOutcome.Done)
                    } else {
                        finish(CompactionOutcome.Failed)
                    }
                }
            }
        }
    }
}
