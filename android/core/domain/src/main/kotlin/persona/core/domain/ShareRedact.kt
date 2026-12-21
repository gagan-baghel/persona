package persona.core.domain

import java.net.URI
import java.net.URLDecoder
import java.util.Locale
import persona.core.contracts.ProtocolCompatibility

/**
 * Local credential redaction and URL sanitization for shared text, copied links, and exports.
 *
 * Aligns with `web/src/lib/share-redact.ts` and Apple `ShareRedact.swift` (#28021): masks or strips both legacy
 * `token` and short-lived `sig` (as well as other sensitive query parameters) across absolute URLs (`https://`,
 * `wss://`, etc.), relative hub links (`/file?...`, `/api/v1/...?...`), and Markdown link targets, while keeping
 * one-time pairing/login protocol inputs (`persona://pair?...`, `persona://link?...`) intact when requested.
 */
object ShareRedact {
    const val HIDDEN_VALUE = "••••"

    data class Options(
        /** Preserve one-time pairing/link protocol inputs (`persona://pair`, `persona://link` and legacy aliases). */
        val preservePairingLinks: Boolean = true,
    )

    data class Match(
        val start: Int,
        val end: Int,
        val key: String,
        val replacement: String = HIDDEN_VALUE,
    )

    private val PAIRING_HOSTS = setOf("pair", "link")

    private val SENSITIVE_QUERY_KEYS = setOf(
        "apikey", "api_key", "api-key",
        "token", "access_token", "access-token", "refresh_token", "refresh-token",
        "id_token", "id-token", "session_token", "session-token",
        "key", "secret", "client_secret", "client-secret",
        "sig", "signature", "auth", "password", "ticket",
    )

    private val HUB_CREDENTIAL_QUERY_KEYS = setOf("token", "sig")

    // Matches absolute URLs (http/https/ws/wss/ftp/ssh/file/custom scheme://), www., or relative hub paths with query
    // such as `/file?...` and `/api/v1/...?...` including inside Markdown links `[label](/file?...)`.
    private val URL_PATTERN = Regex(
        """(?:(?<![A-Za-z0-9_+.-])(?:([A-Za-z][A-Za-z0-9+.-]*://)|www\.)|(?<![A-Za-z0-9_/])/[A-Za-z0-9_.~%-][^\s<>"'`()?#]*\?)[^\s<>"'`()]+""",
        RegexOption.IGNORE_CASE,
    )

    /** Finds all sensitive query parameter values (and URL userinfo credentials) in [text]. */
    fun findUrlCredentialMatches(text: String, options: Options = Options()): List<Match> {
        if (text.isEmpty()) return emptyList()
        val matches = mutableListOf<Match>()
        for (hit in URL_PATTERN.findAll(text)) {
            val url = hit.value
            if (options.preservePairingLinks && isPairingProtocolUrl(url)) continue
            val urlStart = hit.range.first
            val schemeEnd = hit.groups[1]?.range?.last?.let { it - urlStart + 1 } ?: 0
            if (schemeEnd > 0) {
                val authorityEnd = url.indexOfAny(charArrayOf('/', '?', '#'), startIndex = schemeEnd)
                    .let { if (it < 0) url.length else it }
                val authority = url.substring(schemeEnd, authorityEnd)
                val at = authority.lastIndexOf('@')
                if (at > 0 && ':' in authority.substring(0, at)) {
                    matches += Match(
                        start = urlStart + schemeEnd,
                        end = urlStart + schemeEnd + at,
                        key = "userinfo",
                        replacement = HIDDEN_VALUE,
                    )
                }
            }
            val fragment = url.indexOf('#')
            val head = if (fragment >= 0) url.substring(0, fragment) else url
            val question = head.indexOf('?')
            if (question < 0 || question + 1 >= head.length) continue

            var cursor = question + 1
            while (cursor <= head.length) {
                val amp = head.indexOf('&', cursor).let { if (it < 0) head.length else it }
                val eq = head.indexOf('=', cursor)
                if (eq in cursor until amp) {
                    val rawKey = head.substring(cursor, eq)
                    val decodedKey = decodeQueryKey(rawKey)
                    val valueStart = eq + 1
                    if (decodedKey != null && decodedKey in SENSITIVE_QUERY_KEYS && valueStart < amp) {
                        matches += Match(
                            start = urlStart + valueStart,
                            end = urlStart + amp,
                            key = decodedKey,
                            replacement = HIDDEN_VALUE,
                        )
                    }
                }
                if (amp == head.length) break
                cursor = amp + 1
            }
        }
        return matches
    }

    /**
     * Masks sensitive query parameter values (`token`, `sig`, `SIG`, `%73ig`, etc.) in URLs inside [text]
     * using [HIDDEN_VALUE], leaving parameter names and surrounding link text readable.
     */
    fun redactPlainText(text: String, options: Options = Options()): String {
        val matches = findUrlCredentialMatches(text, options)
        if (matches.isEmpty()) return text
        val out = StringBuilder(text.length)
        var cursor = 0
        for (match in matches) {
            if (match.start < cursor) continue
            out.append(text, cursor, match.start)
            out.append(match.replacement)
            cursor = match.end
        }
        out.append(text, cursor, text.length)
        return out.toString()
    }

    /**
     * Strips `token` and `sig` query/fragment parameters (case-insensitive and percent-encoded key names) from a
     * single URL while preserving all non-credential query parameters, path, and ordinary fragment anchors.
     * Preserves one-time pairing protocol links (`persona://pair?...`, `persona://link?...`) when
     * [options.preservePairingLinks] is true.
     */
    fun stripHubUrlCredentials(url: String, options: Options = Options()): String {
        if (url.isEmpty()) return url
        if (options.preservePairingLinks && isPairingProtocolUrl(url)) return url
        val fragmentIndex = url.indexOf('#')
        val head = if (fragmentIndex >= 0) url.substring(0, fragmentIndex) else url
        val rawFragment = if (fragmentIndex >= 0) url.substring(fragmentIndex + 1) else null
        var changed = false

        val questionIndex = head.indexOf('?')
        val cleanedHead = if (questionIndex >= 0) {
            val base = head.substring(0, questionIndex)
            val rawQuery = head.substring(questionIndex + 1)
            val kept = mutableListOf<String>()
            var queryChanged = false
            for (part in rawQuery.split('&')) {
                if (part.isEmpty()) continue
                val eq = part.indexOf('=')
                val rawKey = if (eq >= 0) part.substring(0, eq) else part
                val key = decodeQueryKey(rawKey)
                if (key != null && key in HUB_CREDENTIAL_QUERY_KEYS) {
                    queryChanged = true
                    continue
                }
                kept += part
            }
            if (queryChanged) {
                changed = true
                if (kept.isEmpty()) base else "$base?${kept.joinToString("&")}"
            } else {
                head
            }
        } else {
            head
        }

        val cleanedFragment = if (rawFragment != null && '=' in rawFragment) {
            val kept = mutableListOf<String>()
            var fragmentChanged = false
            for (part in rawFragment.split('&')) {
                if (part.isEmpty()) continue
                val eq = part.indexOf('=')
                if (eq > 0) {
                    val key = decodeQueryKey(part.substring(0, eq))
                    if (key != null && key in HUB_CREDENTIAL_QUERY_KEYS) {
                        fragmentChanged = true
                        continue
                    }
                }
                kept += part
            }
            if (fragmentChanged) {
                changed = true
                if (kept.isEmpty()) "" else "#${kept.joinToString("&")}"
            } else {
                "#$rawFragment"
            }
        } else if (rawFragment != null) {
            "#$rawFragment"
        } else {
            ""
        }

        if (!changed) return url
        return "$cleanedHead$cleanedFragment"
    }

    /**
     * Strips `token` and `sig` query parameters from every URL (absolute, relative `/file?...`, `/api/v1/...`, or
     * Markdown links) occurring in [text], preserving one-time pairing protocol links when [options.preservePairingLinks]
     * is true.
     */
    fun stripHubCredentialsInText(text: String, options: Options = Options()): String {
        if (text.isEmpty()) return text
        var changed = false
        val out = StringBuilder(text.length)
        var cursor = 0
        for (hit in URL_PATTERN.findAll(text)) {
            val rawUrl = hit.value
            val cleaned = stripHubUrlCredentials(rawUrl, options)
            if (cleaned != rawUrl) {
                changed = true
                out.append(text, cursor, hit.range.first)
                out.append(cleaned)
                cursor = hit.range.last + 1
            }
        }
        if (!changed) return text
        out.append(text, cursor, text.length)
        return out.toString()
    }

    /** Returns true for one-time pairing or computer-link protocol URLs (`persona://pair`, `persona://link`, and legacy aliases). */
    fun isPairingProtocolUrl(raw: String): Boolean {
        val trimmed = raw.trim()
        val scheme = trimmed.substringBefore("://", "").lowercase(Locale.ROOT)
        if (scheme !in ProtocolCompatibility.appSchemes) return false
        val uri = runCatching { URI(trimmed) }.getOrNull() ?: return false
        return uri.host?.lowercase(Locale.ROOT) in PAIRING_HOSTS
    }

    private fun decodeQueryKey(rawKey: String): String? {
        if (rawKey.isEmpty()) return null
        val decoded = runCatching { URLDecoder.decode(rawKey, "UTF-8") }.getOrNull() ?: return null
        return decoded.trim().lowercase(Locale.ROOT).takeIf(String::isNotEmpty)
    }
}
