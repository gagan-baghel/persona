package persona.core.hub

import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.ProtocolCompatibility

/**
 * Mints an isolated, revocable web credential for embedded WebViews via the hub's short-lived pairing code flow
 * (`POST /api/v1/auth/pair-codes` -> `POST /api/v1/auth/tokens`, `kind: "web"`) and renders a same-origin,
 * one-shot HTML bootstrap document so neither the device token nor any credential ever appears in WebView URLs
 * or navigation history.
 *
 * When paired with an older hub or a no-database hub where `pair-codes` / `tokens` returns 404/405/501/503,
 * [prepareSession] degrades gracefully to [WebViewAuthSession] carrying [isDedicatedWebToken] = false so the
 * WebView still authenticates through the same-origin in-memory bootstrap without placing tokens in URLs.
 */
class HubWebViewAuth internal constructor(
    private val deviceName: String = DEFAULT_WEBVIEW_DEVICE_NAME,
    private val postPairCode: suspend (RequestBody) -> Response,
    private val exchangePairCode: suspend (baseUrl: String, pairToken: String, body: RequestBody) -> Response,
) {
    constructor(
        connection: OkHttpHubConnection,
        deviceName: String = DEFAULT_WEBVIEW_DEVICE_NAME,
    ) : this(
        deviceName = deviceName,
        postPairCode = { body -> connection.request("/api/v1/auth/pair-codes", "POST", body) },
        exchangePairCode = { baseUrl, pairToken, body ->
            val base = requireNotNull(baseUrl.toHttpUrlOrNull()) { "Invalid hub base URL" }
            val url = base.hubUrl("/api/v1/auth/tokens")
            val request = Request.Builder()
                .url(url)
                .header("Authorization", "Bearer $pairToken")
                .post(body)
                .build()
            val client: OkHttpClient = connection.http.client.newBuilder()
                .followRedirects(false)
                .followSslRedirects(false)
                .build()
            client.newCall(request).awaitResponse()
        },
    )

    /** Credential handed into a same-origin embedded WebView via in-memory bootstrap (never via URL). */
    data class WebViewAuthSession(
        val token: String,
        val tokenId: String?,
        val isDedicatedWebToken: Boolean,
    ) {
        override fun toString(): String =
            "WebViewAuthSession(tokenId=$tokenId, isDedicatedWebToken=$isDedicatedWebToken, token=<redacted>)"
    }

    private sealed interface MintResult {
        data class Dedicated(val session: WebViewAuthSession) : MintResult
        data object Unsupported : MintResult
        data object TransientFailure : MintResult
    }

    private val mutex = Mutex()
    private var cachedOwner: String = ""
    private var cachedSession: WebViewAuthSession? = null
    private var lastWebTokenId: String? = null

    /** Clears cached WebView session state (e.g. on hub switch or sign-out). */
    suspend fun clear() {
        mutex.withLock {
            cachedOwner = ""
            cachedSession = null
            lastWebTokenId = null
        }
    }

    /**
     * Returns an authenticated WebView session for [hubBaseUrl].
     *
     * Prefers minting a dedicated, revocable `web` credential by first requesting a short-lived one-time
     * `jp_` pairing code (`POST /api/v1/auth/pair-codes`) and redeeming it via `POST /api/v1/auth/tokens`
     * with `replaces` pointing at any previous WebView credential ID. If the hub does not support pairing
     * codes or token exchange (403/404/405/501/503), caches a fallback session delivered strictly through
     * the same-origin in-memory bootstrap (never placed in any URL). Transient failures (500/502/504/429
     * or network timeouts) return an uncached fallback so subsequent opens retry minting a dedicated web token.
     */
    suspend fun prepareSession(
        hubBaseUrl: String,
        fallbackDeviceToken: String,
        forceRefresh: Boolean = false,
    ): WebViewAuthSession? {
        val base = hubBaseUrl.trim().takeIf(String::isNotEmpty) ?: return null
        val fallback = fallbackDeviceToken.trim().takeIf(String::isNotEmpty) ?: return null
        val owner = "${endpointKey(base)}\u0000${HubUrlSigner.sha256Hex(fallback)}"

        return mutex.withLock {
            if (cachedOwner != owner) {
                cachedOwner = owner
                cachedSession = null
                lastWebTokenId = null
            }
            if (!forceRefresh) {
                cachedSession?.let { return@withLock it }
            }

            when (val result = tryMintDedicatedWebToken(base, lastWebTokenId)) {
                is MintResult.Dedicated -> {
                    cachedSession = result.session
                    if (result.session.tokenId != null) {
                        lastWebTokenId = result.session.tokenId
                    }
                    result.session
                }
                MintResult.Unsupported -> {
                    val fallbackSession = WebViewAuthSession(
                        token = fallback,
                        tokenId = null,
                        isDedicatedWebToken = false,
                    )
                    cachedSession = fallbackSession
                    fallbackSession
                }
                MintResult.TransientFailure -> {
                    // Never poison the cache with the durable device token on transient 5xx/network hiccups.
                    WebViewAuthSession(
                        token = fallback,
                        tokenId = null,
                        isDedicatedWebToken = false,
                    )
                }
            }
        }
    }

    private suspend fun tryMintDedicatedWebToken(
        hubBaseUrl: String,
        replaces: String?,
    ): MintResult {
        val pairCode = try {
            postPairCode("{}".toRequestBody(JSON_MEDIA_TYPE)).use { res ->
                if (isUnsupportedStatus(res.code)) return MintResult.Unsupported
                if (!res.isSuccessful) return MintResult.TransientFailure
                val body = res.body?.string().orEmpty()
                val obj = runCatching { JsonCodec.parseToJsonElement(body).jsonObject }.getOrNull()
                    ?: return MintResult.TransientFailure
                obj.nonBlankText("token") ?: return MintResult.TransientFailure
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            return if (isUnsupportedStatus(failure.status)) MintResult.Unsupported else MintResult.TransientFailure
        } catch (_: Exception) {
            return MintResult.TransientFailure
        }

        val exchangeBody = buildJsonObject {
            put("name", deviceName)
            put("kind", "web")
            replaces?.takeIf(String::isNotBlank)?.let { put("replaces", it) }
        }.toString().toRequestBody(JSON_MEDIA_TYPE)

        return try {
            exchangePairCode(hubBaseUrl, pairCode, exchangeBody).use { res ->
                if (isUnsupportedStatus(res.code)) return MintResult.Unsupported
                if (!res.isSuccessful) return MintResult.TransientFailure
                val body = res.body?.string().orEmpty()
                val obj = runCatching { JsonCodec.parseToJsonElement(body).jsonObject }.getOrNull()
                    ?: return MintResult.TransientFailure
                val token = obj.nonBlankText("token") ?: return MintResult.TransientFailure
                val tokenId = obj.nonBlankText("id")
                MintResult.Dedicated(WebViewAuthSession(token = token, tokenId = tokenId, isDedicatedWebToken = true))
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (isUnsupportedStatus(failure.status)) MintResult.Unsupported else MintResult.TransientFailure
        } catch (_: Exception) {
            MintResult.TransientFailure
        }
    }

    private fun JsonObject.nonBlankText(key: String): String? =
        (this[key] as? JsonPrimitive)?.contentOrNull?.trim()?.takeIf(String::isNotEmpty)

    companion object {
        const val DEFAULT_WEBVIEW_DEVICE_NAME = "Persona Space Pro WebView"
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        private fun isUnsupportedStatus(status: Int?): Boolean =
            status == 403 || status == 404 || status == 405 || status == 501 || status == 503

        /**
         * Builds a minimal same-origin HTML bootstrap document intercepted in-memory by `WebViewClient`.
         *
         * Writes the WebView session into same-origin `localStorage` (both canonical `persona.*` and the legacy
         * keys for rolling-upgrade compatibility with older hubs, matching `web/src/lib/compatibility.ts`),
         * then calls `window.location.replace(targetUrl)` so the token never appears in any URL or WebView history.
         */
        fun buildBootstrapHtml(
            targetUrl: String,
            session: WebViewAuthSession,
        ): String {
            require(targetUrl.isNotBlank()) { "targetUrl must not be blank" }
            require(session.token.isNotBlank()) { "session token must not be blank" }
            val tokenLiteral = jsSafeJsonString(session.token)
            val tokenIdLiteral = session.tokenId?.takeIf(String::isNotBlank)?.let(::jsSafeJsonString)
            val targetLiteral = jsSafeJsonString(targetUrl)
            val tokenIdScript = if (tokenIdLiteral != null) {
                "localStorage.setItem(\"persona.tokenId\",$tokenIdLiteral);" +
                    "localStorage.setItem(\"${ProtocolCompatibility.LEGACY_WEB_TOKEN_ID_KEY}\",$tokenIdLiteral);"
            } else {
                "localStorage.removeItem(\"persona.tokenId\");" +
                    "localStorage.removeItem(\"${ProtocolCompatibility.LEGACY_WEB_TOKEN_ID_KEY}\");"
            }
            return "<!doctype html><meta charset=\"utf-8\"><script>" +
                "try{" +
                "localStorage.setItem(\"persona.token\",$tokenLiteral);" +
                "localStorage.setItem(\"${ProtocolCompatibility.LEGACY_WEB_TOKEN_KEY}\",$tokenLiteral);" +
                tokenIdScript +
                "}catch(_e){}" +
                "window.location.replace($targetLiteral);" +
                "</script>"
        }

        /** Encodes [value] as a JSON string literal with HTML-script-breaking characters escaped. */
        internal fun jsSafeJsonString(value: String): String {
            val encoded = JsonPrimitive(value).toString()
            return buildString(encoded.length) {
                for (ch in encoded) {
                    when (ch) {
                        '<' -> append("\\u003c")
                        '>' -> append("\\u003e")
                        '&' -> append("\\u0026")
                        '\u2028' -> append("\\u2028")
                        '\u2029' -> append("\\u2029")
                        else -> append(ch)
                    }
                }
            }
        }

        /** Normalizes a scheme/host/port check helper for bootstrap interception. */
        internal fun isHttpOrHttps(url: String): Boolean {
            val scheme = url.substringBefore("://", "").lowercase(Locale.ROOT)
            return scheme == "http" || scheme == "https"
        }
    }
}
