package persona.spatialcockpit.data.hub

import java.net.URI

/**
 * Where the cockpit reaches the Persona hub. Nothing here has a default: the address comes from the build property
 * `personaSpatialCockpitHubUrl` (see README) or a future pairing flow, and the hub token is fetched from
 * [credentials] at request time so it never sits in this object, a log line or the APK.
 */
class HubEndpointConfig(
    rawBaseUrl: String?,
    private val credentials: HubCredentials = HubCredentials.NONE,
    val pollIntervalMs: Long = DEFAULT_POLL_INTERVAL_MS
) {
    /** The validated address, or null with [problem] saying why. */
    val baseUrl: URI?
    val problem: Problem?

    init {
        val (uri, issue) = validate(rawBaseUrl)
        baseUrl = uri
        problem = issue
    }

    /** True when there is a usable address and a token to send with it. */
    val isConfigured: Boolean
        get() = baseUrl != null && !credentials.bearerToken().isNullOrBlank()

    /** Request headers, built at the moment of the request. Empty without a token. */
    fun authHeaders(): Map<String, String> =
        credentials.bearerToken()?.takeIf { it.isNotBlank() }?.let { mapOf("Authorization" to "Bearer $it") } ?: emptyMap()

    /** Safe to log: scheme, host and port only; never a path, query, user info or token. */
    fun redacted(): String = baseUrl?.let { u ->
        val port = if (u.port == -1) "" else ":${u.port}"
        "${u.scheme}://${u.host}$port"
    } ?: "<hub not configured>"

    override fun toString(): String = "HubEndpointConfig(${redacted()}, problem=$problem)"

    enum class Problem {
        MISSING,
        MALFORMED,
        /** Only https, or http to a loopback / private-network address (a hub on the same LAN). */
        INSECURE_SCHEME,
        /** `https://user:secret@host` would put a credential in the address. */
        CREDENTIALS_IN_URL,
        /** Query strings and fragments are not part of a hub address and often carry tokens. */
        QUERY_OR_FRAGMENT
    }

    companion object {
        const val DEFAULT_POLL_INTERVAL_MS = 2_000L

        fun validate(raw: String?): Pair<URI?, Problem?> {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null to Problem.MISSING
            val uri = runCatching { URI(trimmed) }.getOrNull()
            val host = uri?.host
            if (uri == null || uri.scheme == null || host.isNullOrBlank()) return null to Problem.MALFORMED
            if (uri.rawUserInfo != null) return null to Problem.CREDENTIALS_IN_URL
            if (uri.rawQuery != null || uri.rawFragment != null) return null to Problem.QUERY_OR_FRAGMENT
            return when (uri.scheme.lowercase()) {
                "https" -> uri to null
                "http" -> if (isLocalHost(host)) uri to null else null to Problem.INSECURE_SCHEME
                else -> null to Problem.INSECURE_SCHEME
            }
        }

        /** Loopback, RFC 1918, link-local, IPv6 unique-local, and `.local` mDNS names. No DNS lookups. */
        internal fun isLocalHost(host: String): Boolean {
            val h = host.lowercase().removePrefix("[").removeSuffix("]")
            if (h == "localhost" || h.endsWith(".local")) return true
            if (h == "::1" || h.startsWith("fe80:") || h.startsWith("fc") || h.startsWith("fd")) return h.contains(':')
            val parts = h.split('.').mapNotNull { it.toIntOrNull() }
            if (parts.size != 4 || parts.any { it !in 0..255 }) return false
            val (a, b) = parts[0] to parts[1]
            return a == 127 || a == 10 || (a == 172 && b in 16..31) || (a == 192 && b == 168) || (a == 169 && b == 254)
        }
    }
}

/** Supplies the hub token when a request is made. Implementations keep it in Android Keystore-backed storage. */
fun interface HubCredentials {
    fun bearerToken(): String?

    companion object {
        val NONE = HubCredentials { null }
    }
}
