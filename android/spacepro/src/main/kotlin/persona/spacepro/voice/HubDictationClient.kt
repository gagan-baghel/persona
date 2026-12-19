package persona.spacepro.voice

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

/** Connection parameters for Persona Hub streaming dictation (`GET /api/v1/assistant/dictation`). */
data class HubDictationConfig(
    val hubBaseUrl: String,
    val bearerToken: String,
    val httpClient: OkHttpClient,
) {
    override fun toString(): String = "HubDictationConfig(hubBaseUrl=$hubBaseUrl, token=<redacted>)"
}

/** Parsed server frame from `/api/v1/assistant/dictation` (`docs/protocol/protocol.md`). */
sealed interface HubDictationFrame {
    data object Ready : HubDictationFrame
    data class Interim(val text: String) : HubDictationFrame
    data class Sentence(val text: String) : HubDictationFrame
    data object Done : HubDictationFrame
    data class Error(val code: String) : HubDictationFrame
}

/**
 * Pure protocol helpers for Persona Hub streaming dictation (`GET /api/v1/assistant/dictation`),
 * kept free of Android dependencies for deterministic JVM unit tests.
 */
object HubDictationProtocol {
    const val DICTATION_PATH = "/api/v1/assistant/dictation"
    const val MAX_FRAME_BYTES = 64 * 1024
    const val MAX_SESSION_BYTES = 5L * 60L * 16_000L * 2L // 5 min @ 16 kHz mono PCM16 LE

    private val json = Json { ignoreUnknownKeys = true }

    /** Converts an http(s) hub base URL into its ws(s) dictation WebSocket URL; null if unsupported. */
    fun buildDictationWsUrl(hubBaseUrl: String): String? {
        val trimmed = hubBaseUrl.trim().trimEnd('/')
        val wsBase = when {
            trimmed.startsWith("https://", ignoreCase = true) -> "wss://" + trimmed.substring("https://".length)
            trimmed.startsWith("http://", ignoreCase = true) -> "ws://" + trimmed.substring("http://".length)
            else -> return null
        }
        return wsBase + DICTATION_PATH
    }

    fun encodeStartFrame(languageTag: String): String = buildJsonObject {
        put("type", "start")
        if (languageTag.isNotBlank()) {
            put("lang", languageTag)
        }
    }.toString()

    fun encodeControlFrame(type: String): String = buildJsonObject {
        put("type", type)
    }.toString()

    fun parseServerFrame(raw: String): HubDictationFrame? {
        val obj = runCatching { json.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
        val type = (obj["type"] as? JsonPrimitive)?.takeIf(JsonPrimitive::isString)?.contentOrNull?.trim().orEmpty()
        val textEl = obj["text"]
        if (textEl != null && (textEl !is JsonPrimitive || !textEl.isString)) return null
        val codeEl = obj["code"]
        if (codeEl != null && (codeEl !is JsonPrimitive || !codeEl.isString)) return null
        val text = textEl?.contentOrNull.orEmpty()
        val code = codeEl?.contentOrNull.orEmpty()
        return when (type) {
            "ready" -> HubDictationFrame.Ready
            "interim" -> HubDictationFrame.Interim(text)
            "sentence" -> HubDictationFrame.Sentence(text)
            "done" -> HubDictationFrame.Done
            "error" -> HubDictationFrame.Error(code.ifBlank { "upstream_failed" })
            else -> null
        }
    }
}

/**
 * OkHttp WebSocket client streaming 16 kHz mono PCM16 LE microphone frames to Persona Hub's
 * `/api/v1/assistant/dictation` bridge using the paired Hub's pinned TLS client and bearer token.
 */
class HubDictationSession(
    private val config: HubDictationConfig,
    private val languageTag: String,
    private val onReady: () -> Unit,
    private val onInterim: (String) -> Unit,
    private val onSentence: (String) -> Unit,
    private val onDone: () -> Unit,
    private val onUnavailable: (String) -> Unit,
) {
    private val ready = AtomicBoolean(false)
    private val closed = AtomicBoolean(false)
    private val bytesSent = AtomicLong(0L)
    @Volatile
    private var socket: WebSocket? = null

    fun start(): Boolean {
        val wsUrl = HubDictationProtocol.buildDictationWsUrl(config.hubBaseUrl) ?: return false
        val request = Request.Builder()
            .url(wsUrl)
            .header("Authorization", "Bearer ${config.bearerToken}")
            .build()
        socket = config.httpClient.newWebSocket(
            request,
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    if (closed.get()) {
                        webSocket.close(1000, "cancelled")
                        return
                    }
                    webSocket.send(HubDictationProtocol.encodeStartFrame(languageTag))
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (closed.get()) return
                    when (val frame = HubDictationProtocol.parseServerFrame(text)) {
                        HubDictationFrame.Ready -> {
                            if (ready.compareAndSet(false, true)) {
                                onReady()
                            }
                        }
                        is HubDictationFrame.Interim -> onInterim(frame.text)
                        is HubDictationFrame.Sentence -> onSentence(frame.text)
                        HubDictationFrame.Done -> {
                            if (closed.compareAndSet(false, true)) {
                                socket = null
                                onDone()
                            }
                        }
                        is HubDictationFrame.Error -> {
                            if (closed.compareAndSet(false, true)) {
                                socket = null
                                webSocket.close(1000, frame.code)
                                onUnavailable(frame.code)
                            }
                        }
                        null -> Unit
                    }
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    if (closed.compareAndSet(false, true)) {
                        socket = null
                        val code = response?.code?.let { "http_$it" } ?: "transport_error"
                        onUnavailable(code)
                    }
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, reason)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    if (closed.compareAndSet(false, true)) {
                        socket = null
                        if (ready.get()) onDone() else onUnavailable("closed_$code")
                    }
                }
            },
        )
        return true
    }

    /** Sends a little-endian 16 kHz mono PCM16 chunk once the server has confirmed `ready`. */
    fun sendPcm(bytes: ByteArray, length: Int, onLimitReached: (() -> Unit)? = null): Boolean {
        if (!ready.get() || closed.get() || length <= 0 || length > HubDictationProtocol.MAX_FRAME_BYTES) {
            return false
        }
        val nextTotal = bytesSent.addAndGet(length.toLong())
        if (nextTotal > HubDictationProtocol.MAX_SESSION_BYTES) {
            stop()
            onLimitReached?.invoke()
            return false
        }
        val ws = socket ?: return false
        val payload: ByteString = bytes.toByteString(0, length)
        return ws.send(payload)
    }

    /** Signals end-of-speech so the Hub drains any final recognized sentences before `done`. */
    fun stop() {
        val ws = socket ?: return
        if (!closed.get() && ready.get()) {
            ws.send(HubDictationProtocol.encodeControlFrame("stop"))
        } else {
            cancel()
        }
    }

    /** Immediately terminates the dictation WebSocket without waiting for final text. */
    fun cancel() {
        if (closed.compareAndSet(false, true)) {
            val ws = socket
            socket = null
            if (ws != null) {
                val _ = runCatching { ws.send(HubDictationProtocol.encodeControlFrame("cancel")) }
                val _ = runCatching { ws.close(1000, "cancel") }
            }
        }
    }

    val isReady: Boolean get() = ready.get() && !closed.get()
}
