package persona.spacepro.remote

import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import persona.spacepro.pairing.PairingInputParser
import java.net.URI
import java.net.URLEncoder
import java.nio.charset.StandardCharsets

/**
 * The hub-served `/screen/<machine-id>` page the Remote Screen window loads in a WebView, and the
 * origin rules that keep its authenticated session strictly on the paired hub without placing
 * long-lived device tokens in WebView URLs. The page itself speaks RFB to the machine through the
 * hub (noVNC in `web/src/modules/screen-share`); this module never does.
 */
object HubScreenPage {
    const val BOOTSTRAP_PATH_PREFIX = "/__persona_webview_auth/"
    private val NONCE_PATTERN = Regex("^[A-Za-z0-9_-]{8,128}$")

    /**
     * Builds the tokenless hub-served `/screen/<machine-id>` URL.
     * Emits only non-secret display/embed parameters consumed by `web/src/modules/screen-share/screen.ts`
     * (`name`, `embed`); authentication is delivered through the same-origin in-memory WebView bootstrap
     * (`HubWebViewAuth`) instead of embedding a long-lived device token in the URL.
     * Interactive vs. view-only control is toggled live via `window.personaScreen?.setControl(...)`.
     *
     * [reload] above 0 (Reconnect) adds `?reload=<n>`: the loaded page strips its fragment from the address, so a URL
     * that differed only by its fragment would be a same-document jump and never open a new connection.
     */
    fun url(
        hubBaseUrl: String,
        machineId: String,
        machineName: String,
        reload: Int = 0,
    ): String {
        val base = hubBaseUrl.trim().trimEnd('/')
        val encodedMachine = encodePathSegment(machineId)
        val encodedName = URLEncoder.encode(machineName, StandardCharsets.UTF_8.name())
        val query = if (reload > 0) "?reload=$reload" else ""
        return "$base/screen/$encodedMachine$query#name=$encodedName&embed=1"
    }

    /**
     * Builds a same-origin one-shot bootstrap URL intercepted strictly in-memory by `WebViewClient`
     * (`shouldInterceptRequest`) to seed same-origin `localStorage` and redirect via `location.replace(...)`.
     * Never hits the network and never carries any credential in the URL.
     */
    fun bootstrapUrl(hubBaseUrl: String, nonce: String): String? {
        val trimmed = hubBaseUrl.trim()
        if (!isAllowedHubUrl(trimmed) || !NONCE_PATTERN.matches(nonce)) return null
        val parsed = runCatching { URI(trimmed) }.getOrNull() ?: return null
        if (parsed.rawQuery != null || parsed.rawFragment != null) return null
        val base = trimmed.trimEnd('/')
        val candidate = "$base$BOOTSTRAP_PATH_PREFIX$nonce"
        return candidate.takeIf { isSameHubOrigin(it, base) }
    }

    /** Formats a URL's `"host:port"` origin key matching `HubPairingClient.systemTrustedOrigin`, canonicalizing IPv6 literals. */
    fun originKey(rawUrl: String): String? {
        val url = rawUrl.trim().toHttpUrlOrNull() ?: return null
        val host = if (':' in url.host) "[${url.host}]" else url.host
        return "$host:${url.port}"
    }

    /**
     * Accepts HTTPS and explicit loopback tunnels for authenticated embedded WebViews.
     */
    fun isAllowedHubUrl(rawUrl: String): Boolean {
        val uri = runCatching { URI(rawUrl.trim()) }.getOrNull() ?: return false
        return PairingInputParser.normalizedHubTransport(uri) != null
    }

    /** Restricts WebView navigations strictly to the same scheme + host:port origin as [allowedHubUrl]. */
    fun isSameHubOrigin(candidateUrl: String?, allowedHubUrl: String): Boolean {
        val candidate = candidateUrl?.trim()?.takeIf(String::isNotEmpty) ?: return false
        val candUri = runCatching { URI(candidate) }.getOrNull() ?: return false
        val allowedUri = runCatching { URI(allowedHubUrl.trim()) }.getOrNull() ?: return false
        val candScheme = candUri.scheme?.lowercase() ?: return false
        val allowedScheme = allowedUri.scheme?.lowercase() ?: return false
        if (candScheme != allowedScheme) return false
        val candOrigin = originKey(candidate) ?: return false
        val allowedOrigin = originKey(allowedHubUrl) ?: return false
        return candOrigin == allowedOrigin
    }

    private fun encodePathSegment(segment: String): String =
        URLEncoder.encode(segment, StandardCharsets.UTF_8.name()).replace("+", "%20")
}
