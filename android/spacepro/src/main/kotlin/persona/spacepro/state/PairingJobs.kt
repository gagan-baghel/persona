package persona.spacepro.state

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.job
import kotlinx.coroutines.launch

/** Serialize a pairing attempt's local writes with disconnect and workspace switches. */
internal class PairingJobs(private val lifecycleLock: Any) {
    private var current: Job? = null

    val hasAttempt: Boolean
        get() = synchronized(lifecycleLock) { current != null }

    fun start(scope: CoroutineScope, handshake: suspend (Job) -> Unit) {
        val job = scope.launch(start = CoroutineStart.LAZY) {
            val attempt = coroutineContext.job
            try {
                handshake(attempt)
            } finally {
                synchronized(lifecycleLock) { if (current === attempt) current = null }
            }
        }
        synchronized(lifecycleLock) {
            current?.cancel()
            current = job
        }
        job.start()
    }

    fun <T> whileCurrent(attempt: Job, action: () -> T): T? = synchronized(lifecycleLock) {
        if (current === attempt && attempt.isActive) action() else null
    }

    fun cancel() {
        synchronized(lifecycleLock) {
            current?.cancel()
            current = null
        }
    }
}
