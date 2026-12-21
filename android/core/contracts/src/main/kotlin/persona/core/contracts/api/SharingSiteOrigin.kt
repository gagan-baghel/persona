package persona.core.contracts.api

import java.net.URI
import java.util.Locale

/**
 * Detects whether a connected hub URL is an internet-reachable HTTP(S) origin (for example behind a reverse proxy),
 * matching Web's `publicBrowserOrigin()` and iOS's `AgentSharingSiteOrigin.publicOrigin(from:)` (#26752).
 */
object SharingSiteOrigin {
    private val privateHostSuffixes = listOf(
        ".localhost",
        ".local",
        ".home.arpa",
        ".internal",
        ".lan",
        ".localdomain",
        ".invalid",
    )

    private val ipv4Literal = Regex("""^\d+(?:\.\d+){3}$""")
    private val ipv4MappedDecimal = Regex("""^::ffff:(\d+\.\d+\.\d+\.\d+)$""")
    private val ipv4MappedHex = Regex("""^::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})$""")

    fun publicOrigin(raw: String?): String? {
        val source = raw?.trim().orEmpty()
        if (source.isEmpty()) return null
        val uri = runCatching { URI(source) }.getOrNull() ?: return null
        val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (uri.rawUserInfo != null) return null
        val rawHost = uri.host ?: return null
        if (rawHost.isEmpty()) return null
        val host = rawHost
            .trim('[', ']')
            .trimEnd('.')
            .lowercase(Locale.ROOT)
        if (host.isEmpty()) return null
        if (host.contains(':')) {
            if (isPrivateIPv6(host)) return null
        } else if (ipv4Literal.matches(host)) {
            if (isPrivateIPv4(host)) return null
        } else {
            if (host == "localhost" ||
                !host.contains('.') ||
                host.startsWith('.') ||
                host.contains("..") ||
                privateHostSuffixes.any { host.endsWith(it) }
            ) {
                return null
            }
        }
        val port = uri.port
        if (port != -1 && port !in 1..65535) return null
        val defaultPort = if (scheme == "https") 443 else 80
        val hostText = if (host.contains(':')) "[$host]" else host
        return if (port != -1 && port != defaultPort) {
            "$scheme://$hostText:$port"
        } else {
            "$scheme://$hostText"
        }
    }

    private fun isPrivateIPv4(host: String): Boolean {
        val parts = host.split('.')
        if (parts.size != 4) return true
        val nums = parts.map { it.toIntOrNull() ?: return true }
        if (nums.any { it !in 0..255 }) return true
        val a = nums[0]
        val b = nums[1]
        return a == 0 ||
            a == 10 ||
            (a == 100 && b in 64..127) ||
            a == 127 ||
            (a == 169 && b == 254) ||
            (a == 172 && b in 16..31) ||
            (a == 192 && b == 168) ||
            a >= 224
    }

    private fun isPrivateIPv6(host: String): Boolean {
        val ip = host.lowercase(Locale.ROOT)
        if (ip.contains('%')) return true
        if (ip == "::" || ip == "::1") return true
        ipv4MappedDecimal.matchEntire(ip)?.let { match ->
            return isPrivateIPv4(match.groupValues[1])
        }
        ipv4MappedHex.matchEntire(ip)?.let { match ->
            val hi = match.groupValues[1].toIntOrNull(16) ?: return true
            val lo = match.groupValues[2].toIntOrNull(16) ?: return true
            return isPrivateIPv4("${hi shr 8}.${hi and 0xff}.${lo shr 8}.${lo and 0xff}")
        }
        val groups = ip.split(':')
        if (groups.size == 8 && groups.all { it.isNotEmpty() }) {
            val values = groups.map { it.toIntOrNull(16) ?: return true }
            if (values.dropLast(1).all { it == 0 } && (values.last() == 0 || values.last() == 1)) {
                return true
            }
        }
        val first = groups.firstOrNull().orEmpty().ifEmpty { "0" }
        val head = first.toIntOrNull(16) ?: return true
        // Unique local fc00::/7, link-local fe80::/10, multicast ff00::/8.
        return (head and 0xfe00) == 0xfc00 ||
            (head and 0xffc0) == 0xfe80 ||
            (head and 0xff00) == 0xff00
    }
}
