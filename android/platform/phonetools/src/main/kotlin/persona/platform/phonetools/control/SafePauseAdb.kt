package persona.platform.phonetools.control

import kotlinx.coroutines.delay
import java.net.InetSocketAddress
import java.net.Socket

/**
 * Verifies whether ADB over TCP (`adb tcpip <port>`, how a computer reaches this phone) comes back after a restore
 * turns USB debugging back on. `adbd` normally listens on the same port again by itself because `service.adb.tcp.port`
 * persists until reboot; when it does not, callers can notify the user to run `adb tcpip <port>` over USB.
 */
class TcpAdbRestorer internal constructor(
    private val isListening: (Int) -> Boolean,
    private val attempts: Int = DEFAULT_ATTEMPTS,
    private val pollMs: Long = DEFAULT_POLL_MS,
) {
    suspend fun restore(port: Int): TcpAdbRestoreOutcome {
        if (port !in 1..65535) return TcpAdbRestoreOutcome.NotNeeded
        return if (awaitListening(port)) TcpAdbRestoreOutcome.Restored else TcpAdbRestoreOutcome.ManualRequired
    }

    private suspend fun awaitListening(port: Int): Boolean {
        repeat(attempts) { attempt ->
            if (runCatching { isListening(port) }.getOrDefault(false)) return true
            if (attempt < attempts - 1 && pollMs > 0) delay(pollMs)
        }
        return false
    }

    companion object {
        private const val LOCALHOST = "127.0.0.1"
        private const val DEFAULT_TCP_PORT = 5555
        private const val PROBE_TIMEOUT_MS = 300
        private const val TCP_PORT_PROPERTY = "service.adb.tcp.port"
        internal const val DEFAULT_ATTEMPTS = 20
        internal const val DEFAULT_POLL_MS = 500L

        /** The TCP port adbd listens on for a computer right now, or 0. Opens a socket: never call on the main thread. */
        fun listeningPort(): Int {
            val port = parseValidPort(readTcpPortProperty()) ?: DEFAULT_TCP_PORT
            return if (isListening(port)) port else 0
        }

        fun isListening(port: Int): Boolean = port in 1..65535 && runCatching {
            Socket().use { it.connect(InetSocketAddress(LOCALHOST, port), PROBE_TIMEOUT_MS) }
            true
        }.getOrDefault(false)

        internal fun parseValidPort(raw: String?): Int? =
            raw?.trim()?.toIntOrNull()?.takeIf { it in 1..65535 }

        private fun readTcpPortProperty(): String? = runCatching {
            val process = ProcessBuilder("getprop", TCP_PORT_PROPERTY)
                .redirectErrorStream(true)
                .start()
            val out = process.inputStream.bufferedReader().use { it.readText() }
            val _ = process.waitFor()
            out.trim()
        }.getOrNull()

        fun create(): TcpAdbRestorer = TcpAdbRestorer(isListening = ::isListening)
    }
}
