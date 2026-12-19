package persona.feature.settings

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.JsonCodec
import persona.core.domain.views.AssistantCards
import persona.core.domain.views.AssistantOpen

/**
 * SEP-1865 MCP Apps JSON-RPC 2.0 host bridge adapter over Android's isolated WebView
 * (`MULTI_PROFILE` + `SandboxClient` + `personaBridge`).
 *
 * Every user-facing action (`ui/message`, `ui/open-link`) is funneled through the exact same
 * [HtmlBridgePolicy] and native confirmation dialog flow as `window.persona.reply` / `open`.
 */
internal sealed interface Sep1865HostEvent {
    /** Host sends a JSON-RPC 2.0 response back to the guest page immediately. */
    data class ReplyJsonRpc(val payload: JsonObject) : Sep1865HostEvent

    /** Guest requested a height update (`ui/size-changed`), already validated & clamped. */
    data class Resize(val heightDp: Int, val response: JsonObject? = null) : Sep1865HostEvent

    /** Guest requested a display mode transition (`inline` / `fullscreen`). */
    data class DisplayMode(val fullscreen: Boolean, val response: JsonObject? = null) : Sep1865HostEvent

    /** Guest requested a confirmation-gated action (`ui/message` or `ui/open-link`). */
    data class ConfirmAction(
        val request: HtmlBridgeRequest,
        val rpcId: JsonElement?,
    ) : Sep1865HostEvent
}

/** Snapshot of host context sent on `ui/initialize` and `ui/notifications/host-context-changed`. */
internal data class Sep1865HostContext(
    val theme: HtmlThemeTokens?,
    val locale: String,
    val displayMode: String,
    val containerWidthDp: Int,
) {
    fun toJsonObject(): JsonObject = buildJsonObject {
        theme?.let { put("theme", it.toJsonObject()) }
        put("locale", locale)
        put("displayMode", displayMode)
        put(
            "containerDimensions",
            buildJsonObject {
                put("width", containerWidthDp)
                put("minHeight", AssistantHtmlSandbox.MinHeightDp)
                put("maxHeight", AssistantHtmlSandbox.MaxHeightDp)
            },
        )
    }
}

internal object Sep1865BridgeAdapter {
    const val ProtocolVersion = "2026-01-26"
    const val HostBridgeVersion = "1.1"
    const val MaxRpcBytes = 64 * 1024

    const val MethodInitialize = "ui/initialize"
    const val MethodSizeChanged = "ui/size-changed"
    const val MethodMessage = "ui/message"
    const val MethodOpenLink = "ui/open-link"
    const val MethodRequestDisplayMode = "ui/request-display-mode"

    const val NotifyToolInput = "ui/notifications/tool-input"
    const val NotifyToolInputPartial = "ui/notifications/tool-input-partial"
    const val NotifyHostContextChanged = "ui/notifications/host-context-changed"

    const val ErrInvalidRequest = -32600
    const val ErrMethodNotFound = -32601
    const val ErrInvalidParams = -32602
    const val ErrUserDeclined = -32001

    /**
     * Handle one inbound JSON-RPC 2.0 message from the sandboxed guest (`{ kind: "mcp_rpc", payload: {...} }`).
     * Returns null if not a valid main-frame current-instance SEP-1865 RPC envelope.
     */
    fun handleInbound(
        rawMessage: String?,
        mainFrame: Boolean,
        instance: Int,
        current: Int,
        policy: HtmlBridgePolicy,
        context: Sep1865HostContext,
        streamingLocked: Boolean = false,
    ): Sep1865HostEvent? {
        if (!mainFrame || instance != current || rawMessage == null || rawMessage.length > MaxRpcBytes) return null
        val envelope = runCatching { JsonCodec.parseToJsonElement(rawMessage) }.getOrNull() as? JsonObject ?: return null
        val kind = (envelope["kind"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        if (kind != "mcp_rpc") return null
        val rpc = envelope["payload"] as? JsonObject ?: return null
        val version = (rpc["jsonrpc"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        val id = rpc["id"]
        if (version != "2.0") {
            return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidRequest, "jsonrpc must be 2.0")) }
        }
        val method = (rpc["method"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
            ?: return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidRequest, "method required")) }
        val params = rpc["params"] as? JsonObject ?: JsonObject(emptyMap())

        return when (method) {
            MethodInitialize -> {
                val result = buildJsonObject {
                    put("protocolVersion", ProtocolVersion)
                    put(
                        "hostInfo",
                        buildJsonObject {
                            put("name", "Persona Android")
                            put("version", HostBridgeVersion)
                        },
                    )
                    put(
                        "hostCapabilities",
                        buildJsonObject {
                            put("network", false)
                            put("tier", "tier1")
                            put("mcpAppsReady", true)
                            put("displayModes", JsonArray(listOf(JsonPrimitive("inline"), JsonPrimitive("fullscreen"))))
                        },
                    )
                    put("hostContext", context.toJsonObject())
                }
                id?.let { Sep1865HostEvent.ReplyJsonRpc(successResponse(it, result)) }
            }

            MethodSizeChanged -> {
                val rawHeight = (params["height"] as? JsonPrimitive)?.takeIf { !it.isString }?.doubleOrNull
                val clamped = AssistantHtmlSandbox.clampMeasuredHeight(rawHeight)
                    ?: return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidParams, "invalid height")) }
                val ack = id?.let {
                    successResponse(it, buildJsonObject { put("height", clamped) })
                }
                Sep1865HostEvent.Resize(clamped, ack)
            }

            MethodRequestDisplayMode -> {
                val requested = (params["mode"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
                val fullscreen = when (requested) {
                    "fullscreen", "side_panel", "pip" -> true
                    "inline" -> false
                    else -> return id?.let {
                        Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidParams, "unsupported display mode"))
                    }
                }
                val effective = if (fullscreen) "fullscreen" else "inline"
                val ack = id?.let {
                    successResponse(it, buildJsonObject { put("mode", effective) })
                }
                Sep1865HostEvent.DisplayMode(fullscreen, ack)
            }

            MethodMessage -> {
                if (streamingLocked) {
                    return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrUserDeclined, "actions locked while streaming")) }
                }
                val text = extractMessageText(params)
                if (text.isNullOrBlank() || text.codePointCount(0, text.length) > AssistantCards.ReplyMost) {
                    return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidParams, "invalid message text")) }
                }
                val request = policy.accept(HtmlBridgeRequest.Reply(text), mainFrame = true, instance = instance, current = current)
                    ?: return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrUserDeclined, "request blocked by policy")) }
                Sep1865HostEvent.ConfirmAction(request, id)
            }

            MethodOpenLink -> {
                if (streamingLocked) {
                    return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrUserDeclined, "actions locked while streaming")) }
                }
                val url = (params["url"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
                if (url.isNullOrBlank() || url.length > 2048 || AssistantOpen.target(url) == null) {
                    return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrInvalidParams, "disallowed url")) }
                }
                val request = policy.accept(HtmlBridgeRequest.Open(url), mainFrame = true, instance = instance, current = current)
                    ?: return id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrUserDeclined, "request blocked by policy")) }
                Sep1865HostEvent.ConfirmAction(request, id)
            }

            else -> id?.let { Sep1865HostEvent.ReplyJsonRpc(errorResponse(it, ErrMethodNotFound, "unknown method: $method")) }
        }
    }

    /** Extract plain text from SEP-1865 `ui/message` params (`text` or `content` array of `{type:"text",text:...}`). */
    private fun extractMessageText(params: JsonObject): String? {
        (params["text"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.let { return it }
        val content = params["content"] as? JsonArray ?: return null
        val parts = content.mapNotNull { elem ->
            val obj = elem as? JsonObject ?: return@mapNotNull null
            val type = (obj["type"] as? JsonPrimitive)?.contentOrNull
            if (type == "text") (obj["text"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull else null
        }
        return parts.joinToString("\n").takeIf { it.isNotBlank() }
    }

    fun successResponse(id: JsonElement, result: JsonElement = buildJsonObject { put("ok", true) }): JsonObject = buildJsonObject {
        put("jsonrpc", "2.0")
        put("id", id)
        put("result", result)
    }

    fun errorResponse(id: JsonElement, code: Int, message: String): JsonObject = buildJsonObject {
        put("jsonrpc", "2.0")
        put("id", id)
        put(
            "error",
            buildJsonObject {
                put("code", code)
                put("message", message)
            },
        )
    }

    fun hostContextChangedNotification(context: Sep1865HostContext): JsonObject = notification(
        NotifyHostContextChanged,
        context.toJsonObject(),
    )

    fun toolInputNotification(arguments: JsonObject, partial: Boolean = false): JsonObject = notification(
        if (partial) NotifyToolInputPartial else NotifyToolInput,
        buildJsonObject { put("arguments", sanitizeToolInput(arguments)) },
    )

    private fun notification(method: String, params: JsonObject): JsonObject = buildJsonObject {
        put("jsonrpc", "2.0")
        put("method", method)
        put("params", params)
    }

    /** Strip any credential-like top-level keys before passing tool input into a sandboxed guest. */
    internal fun sanitizeToolInput(input: JsonObject): JsonObject {
        val forbidden = setOf("cookie", "authorization", "hub_token", "device_token", "session_token", "access_token", "secret")
        return JsonObject(input.filterKeys { it.lowercase() !in forbidden })
    }

    /** Build JS snippet that delivers a JSON-RPC 2.0 message to the guest via `window.__personaReceiveRpc`. */
    fun deliveryScript(message: JsonObject): String {
        val raw = message.toString()
        val escaped = raw
            .replace("\\", "\\\\")
            .replace("'", "\\'")
            .replace("\n", "\\n")
            .replace("\r", "\\r")
            .replace("<", "\\u003c")
            .replace(">", "\\u003e")
        return "(function(){if(typeof window.__personaReceiveRpc==='function'){window.__personaReceiveRpc(JSON.parse('$escaped'));}})();"
    }
}
