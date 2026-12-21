package persona.core.domain.artifacts

import java.net.URI
import java.net.URLDecoder
import java.nio.charset.StandardCharsets

/**
 * Security checks for Web Publishing preview and public/claim URLs, mirroring
 * `isSafePreviewUrl` and `isSafeArtifactClaimUrl` in `web/src/lib/artifacts.ts`.
 *
 * Previews and published sites must ALWAYS open on the Hub's dedicated publishing origin
 * (never same-origin with the Hub/App origin, never `javascript:`, `data:`, `blob:`, or `file:`).
 */
object ArtifactOriginSecurity {

    /**
     * Extracts normalized `scheme://host[:non-default-port]` in lowercase, or `null` if invalid.
     */
    fun normalizeOrigin(rawUrl: String?): String? {
        val trimmed = rawUrl?.trim().orEmpty()
        if (trimmed.isEmpty() || hasAsciiControl(trimmed)) return null
        val parsed = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = parsed.scheme?.lowercase() ?: return null
        if (scheme != "https" && scheme != "http") return null
        val host = parsed.host?.lowercase()?.trimEnd('.')?.takeIf(String::isNotEmpty) ?: return null
        val port = parsed.port
        val defaultPort = if (scheme == "https") 443 else 80
        val renderedHost = if (':' in host && !host.startsWith("[")) "[$host]" else host
        return if (port <= 0 || port == defaultPort) {
            "$scheme://$renderedHost"
        } else {
            "$scheme://$renderedHost:$port"
        }
    }

    /**
     * Verifies that [rawUrl] is an `http(s)` URL targeting `/p/<token>/...` or `/s/<token>/...`
     * on a separate publishing origin:
     * - rejects non-http(s) schemes, userinfo, control chars, backslashes, and `.` / `..` segments;
     * - rejects URLs matching [hubOrigin] (the Hub/App origin);
     * - when [allowedPublishingOrigin] is non-blank, requires exact origin match.
     */
    fun isSafePreviewUrl(
        rawUrl: String?,
        hubOrigin: String = "",
        allowedPublishingOrigin: String = "",
        hubOrigins: Collection<String> = emptyList(),
    ): Boolean {
        val parsed = parseSafeExternalOriginUrl(rawUrl, hubOrigin, allowedPublishingOrigin, hubOrigins) ?: return false
        val path = parsed.rawPath.orEmpty()
        val parts = path.split("/")
        if (parts.size < 3) return false
        val prefix = parts[1]
        if (prefix != "p" && prefix != "s") return false
        return hasNonBlankTokenSegment(parts)
    }

    /**
     * Verifies that an owner-session `claim_url` is an `http(s)` URL on a separate publishing origin
     * targeting `/s/<token>/__persona/claim` with a non-blank `c=` query code.
     */
    fun isSafeClaimUrl(
        rawUrl: String?,
        hubOrigin: String = "",
        allowedPublishingOrigin: String = "",
        hubOrigins: Collection<String> = emptyList(),
    ): Boolean {
        val parsed = parseSafeExternalOriginUrl(rawUrl, hubOrigin, allowedPublishingOrigin, hubOrigins) ?: return false
        val path = parsed.rawPath.orEmpty()
        val parts = path.split("/")
        if (parts.size != 5 || parts[1] != "s" || parts[3] != "__persona" || parts[4] != "claim") return false
        if (!hasNonBlankTokenSegment(parts)) return false
        val code = queryParam(parsed.rawQuery, "c") ?: return false
        return code.trim().isNotEmpty() && !hasAsciiControl(code)
    }

    private fun parseSafeExternalOriginUrl(
        rawUrl: String?,
        hubOrigin: String,
        allowedPublishingOrigin: String,
        hubOrigins: Collection<String>,
    ): URI? {
        val raw = rawUrl ?: return null
        if (raw.isEmpty() || hasAsciiControl(raw)) return null
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null
        val schemeEnd = trimmed.indexOf("://")
        if (schemeEnd < 0) return null
        val afterScheme = trimmed.substring(schemeEnd + 3)
        val pathStart = afterScheme.indexOfAny(charArrayOf('/', '?', '#'))
        val rawAuthority = if (pathStart < 0) afterScheme else afterScheme.substring(0, pathStart)
        if (rawAuthority.isEmpty() || '@' in rawAuthority || '\\' in rawAuthority) return null
        val rest = if (pathStart < 0) "" else afterScheme.substring(pathStart)
        val rawPath = rest.substringBefore('?').substringBefore('#')
        if (!rawPath.startsWith("/") || '\\' in rawPath) return null
        val parsed = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = parsed.scheme?.lowercase() ?: return null
        if (scheme != "https" && scheme != "http") return null
        if (!parsed.rawUserInfo.isNullOrEmpty()) return null
        val candidateOrigin = normalizeOrigin(trimmed) ?: return null
        val forbiddenHubOrigins = buildSet {
            normalizeOrigin(hubOrigin)?.let(::add)
            for (origin in hubOrigins) {
                normalizeOrigin(origin)?.let(::add)
            }
        }
        if (candidateOrigin in forbiddenHubOrigins) return null
        val expectedOrigin = normalizeOrigin(allowedPublishingOrigin)
        if (allowedPublishingOrigin.isNotBlank() && (expectedOrigin == null || candidateOrigin != expectedOrigin)) {
            return null
        }
        val parsedRawPath = parsed.rawPath.orEmpty()
        if (!hasSafePathSegments(rawPath) || !hasSafePathSegments(parsedRawPath)) return null
        return parsed
    }

    private fun hasAsciiControl(value: String): Boolean {
        for (i in value.indices) {
            val code = value[i].code
            if (code <= 0x1f || code == 0x7f) return true
        }
        return false
    }

    private fun hasSafePathSegments(pathname: String): Boolean {
        for (seg in pathname.split('/')) {
            if (seg.isEmpty()) continue
            val decoded = decodePercentStrict(seg) ?: return false
            if (decoded == "." || decoded == ".." || '/' in decoded || '\\' in decoded || hasAsciiControl(decoded)) {
                return false
            }
        }
        return true
    }

    private fun hasNonBlankTokenSegment(parts: List<String>): Boolean {
        val seg = parts.getOrNull(2)?.takeIf(String::isNotEmpty) ?: return false
        val decoded = decodePercentStrict(seg) ?: return false
        return decoded.trim().isNotEmpty()
    }

    private fun decodePercentStrict(segment: String): String? = runCatching {
        // Preserve '+' literally (path segments are not form-encoded).
        URLDecoder.decode(segment.replace("+", "%2B"), StandardCharsets.UTF_8.name())
    }.getOrNull()

    private fun queryParam(rawQuery: String?, key: String): String? {
        if (rawQuery.isNullOrEmpty()) return null
        for (pair in rawQuery.split('&')) {
            val idx = pair.indexOf('=')
            val k = if (idx < 0) pair else pair.substring(0, idx)
            if (k == key) {
                val rawValue = if (idx < 0) "" else pair.substring(idx + 1)
                return runCatching { URLDecoder.decode(rawValue, StandardCharsets.UTF_8.name()) }.getOrNull()
            }
        }
        return null
    }
}
