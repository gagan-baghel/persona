package persona.core.navigation

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import java.util.concurrent.atomic.AtomicLong

/**
 * A one-shot shell command carried in memory from a chat code block's "Put in terminal" button to the native
 * Home Terminal screen (aligned with Web `web/src/lib/pending-paste.ts`, docs/integrations/terminal.md "Put in terminal").
 *
 * Never persisted to disk; at most one command waits at a time (a newer tap replaces an earlier one). If nobody
 * consumes it within [PASTE_WAIT_MS], [onExpired] fires so the caller can copy it to the clipboard instead and
 * inform the user — a command is never silently dropped.
 */
data class PendingPaste(
    val machineId: String,
    /** Terminal stream address (`pane:<pane>`). */
    val terminalId: String,
    val text: String,
    val lines: Int,
    /** Display name of the target computer, used in user-facing notices. */
    val computerName: String,
    /** True when this tap opened a brand-new home-space tab (`reuse = false`). */
    val fresh: Boolean,
    /** Monotonic expiry timestamp in milliseconds. */
    val expiresAtMs: Long = System.currentTimeMillis() + PASTE_WAIT_MS,
    val id: Long = nextPasteId.incrementAndGet(),
) {
    companion object {
        /** How long a command waits for its terminal before falling back to clipboard copy. */
        const val PASTE_WAIT_MS: Long = 15_000L
        private val nextPasteId = AtomicLong(0L)
    }
}

/** Injectable timeout scheduler so unit tests can drive expiration deterministically without sleeping. */
fun interface PendingPasteScheduler {
    fun schedule(delayMs: Long, action: () -> Unit): () -> Unit
}

object PendingTerminalPaste {
    private val defaultScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val defaultScheduler = PendingPasteScheduler { delayMs, action ->
        val job: Job = defaultScope.launch {
            delay(delayMs)
            action()
        }
        return@PendingPasteScheduler { job.cancel() }
    }

    private val lock = Any()
    private val _current = MutableStateFlow<PendingPaste?>(null)
    val current: StateFlow<PendingPaste?> = _current.asStateFlow()

    @Volatile
    private var cancelTimeout: (() -> Unit)? = null

    @Volatile
    private var scheduler: PendingPasteScheduler = defaultScheduler

    @Volatile
    private var clockMs: () -> Long = { System.currentTimeMillis() }

    /** Stores [paste] as the single active pending command and arms its expiry fallback. */
    fun set(paste: PendingPaste, onExpired: ((PendingPaste) -> Unit)? = null) {
        val delayMs = (paste.expiresAtMs - clockMs()).coerceAtLeast(0L)
        synchronized(lock) {
            cancelTimeout?.invoke()
            cancelTimeout = null
            _current.value = paste
            if (onExpired != null) {
                cancelTimeout = scheduler.schedule(delayMs) {
                    if (take(paste)) onExpired(paste)
                }
            }
        }
    }

    /** Returns the active pending paste when it targets [machineId] and [terminalId], otherwise null. */
    fun pendingFor(machineId: String?, terminalId: String?): PendingPaste? {
        if (machineId.isNullOrEmpty() || terminalId.isNullOrEmpty()) return null
        val active = _current.value ?: return null
        return active.takeIf { it.machineId == machineId && it.terminalId == terminalId }
    }

    /**
     * Atomically claims [paste] so it is typed or copied at most once. Returns true only for the one caller that
     * successfully claimed it.
     */
    fun take(paste: PendingPaste): Boolean = synchronized(lock) {
        if (_current.value?.id != paste.id) return@synchronized false
        _current.value = null
        cancelTimeout?.invoke()
        cancelTimeout = null
        true
    }

    /** Clears any waiting command and cancels its timeout (for tests or sign-out). */
    fun clear() = synchronized(lock) {
        _current.value = null
        cancelTimeout?.invoke()
        cancelTimeout = null
    }

    /** Installs a custom clock and timeout scheduler for deterministic unit tests. */
    fun setTestHooks(
        scheduler: PendingPasteScheduler = defaultScheduler,
        clockMs: () -> Long = { System.currentTimeMillis() },
    ) = synchronized(lock) {
        clear()
        this.scheduler = scheduler
        this.clockMs = clockMs
    }

    fun resetTestHooks() = setTestHooks()
}
