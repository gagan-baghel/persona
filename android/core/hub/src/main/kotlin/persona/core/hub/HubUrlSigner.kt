package persona.core.hub

import java.net.URI
import java.net.URLDecoder
import java.security.MessageDigest
import java.time.Instant
import java.util.Locale
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.putJsonArray
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec

/** Hub hello capability advertising `POST /api/v1/auth/url-sign` (`server/internal/proto/features_url_sign.go`). */
const val URL_SIGN_FEATURE = "url_sign"

/** Outcome of requesting a short-lived, single-resource signed hub URL (`?sig=v1.<claims>.<mac>`). */
sealed interface SignedUrlResult {
    /** Signed URL ready for components that cannot attach custom `Authorization` headers. */
    data class Signed(
        val url: String,
        val apiPath: String,
        val expiresAtMillis: Long,
    ) : SignedUrlResult

    /** The paired hub does not advertise or implement `POST /api/v1/auth/url-sign`. */
    data object Unsupported : SignedUrlResult

    /** The target is not a signable same-origin `/api/v1/...` resource. */
    data object InvalidTarget : SignedUrlResult
}

/**
 * Short-lived, single-resource URL signer (`POST /api/v1/auth/url-sign`, aligned with `web/src/lib/url-sign.ts`
 * and `server/internal/hub/url_sign.go`).
 *
 * Components that cannot attach custom `Authorization: Bearer` headers (such as embedded WebViews, external viewers,
 * or relayed WebSockets) request a short-lived `?sig=` URL instead of placing the long-lived device token in any URL.
 * When paired with an older hub that lacks `url_sign` or returns 404/405/501, callers receive [SignedUrlResult.Unsupported]
 * and fall back to authenticated native downloads without ever appending the device token to a URL.
 */
class HubUrlSigner internal constructor(
    private val features: () -> Set<String>,
    private val activeBaseUrl: () -> String?,
    private val credentialScope: () -> String,
    private val postSign: suspend (String, RequestBody) -> Response,
    private val clockMillis: () -> Long = System::currentTimeMillis,
) {
    constructor(
        connection: OkHttpHubConnection,
        clockMillis: () -> Long = System::currentTimeMillis,
    ) : this(
        features = { connection.serverFeatures.value },
        activeBaseUrl = { connection.route.value?.endpoint?.url },
        credentialScope = {
            val base = connection.route.value?.endpoint?.url.orEmpty()
            "$base\u0000${sha256Hex(connection.token)}"
        },
        postSign = { path, body -> connection.request(path, "POST", body) },
        clockMillis = clockMillis,
    )

    private data class CacheEntry(
        val signedApiPath: String,
        val resolvedUrl: String,
        val refreshAtMillis: Long,
        val expiresAtMillis: Long,
    )

    private enum class UrlSignCapability { Supported, Unsupported, Unknown }

    private val lock = Any()
    private var cacheOwner: String = ""
    private var unsupportedOwner: String = ""
    private val cache = LinkedHashMap<String, CacheEntry>(32, 0.75f, true)

    /** Whether the connected hub currently advertises `url_sign` (false for older hubs or before hello). */
    fun isAdvertised(): Boolean = URL_SIGN_FEATURE in features()

    /** Clears all cached signatures (for example after pairing switches or credential refresh). */
    fun clearCache() {
        synchronized(lock) {
            cacheOwner = ""
            unsupportedOwner = ""
            cache.clear()
        }
    }

    /** Returns a warm cached signed URL synchronously when available and before its half-TTL refresh point. */
    fun peekSignedUrl(target: String): String? {
        val baseUrl = activeBaseUrl()?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val apiPath = normalizeApiPath(target, baseUrl) ?: return null
        val owner = currentOwner(baseUrl)
        val now = clockMillis()
        synchronized(lock) {
            if (cacheOwner != owner) return null
            val entry = cache[apiPath] ?: return null
            if (now >= entry.refreshAtMillis) return null
            return entry.resolvedUrl
        }
    }

    /**
     * Mints (or returns a cached) short-lived signed URL for a hub `/api/v1/...` target path or same-origin hub URL.
     * Set [fresh] to true for one-shot downloads or external handoffs that should bypass the half-TTL cache.
     */
    suspend fun sign(target: String, fresh: Boolean = false): SignedUrlResult {
        val baseUrl = activeBaseUrl()?.trim()?.takeIf(String::isNotEmpty) ?: return SignedUrlResult.InvalidTarget
        val apiPath = normalizeApiPath(target, baseUrl) ?: return SignedUrlResult.InvalidTarget
        val owner = currentOwner(baseUrl)
        ensureOwner(owner)

        if (capabilityState(owner) == UrlSignCapability.Unsupported) {
            return SignedUrlResult.Unsupported
        }
        if (!fresh) {
            val now = clockMillis()
            synchronized(lock) {
                if (cacheOwner == owner) {
                    val hit = cache[apiPath]
                    if (hit != null && now < hit.refreshAtMillis) {
                        return SignedUrlResult.Signed(hit.resolvedUrl, hit.signedApiPath, hit.expiresAtMillis)
                    }
                }
            }
        }
        val batch = signBatch(listOf(target), fresh = fresh)
        return batch[target] ?: SignedUrlResult.InvalidTarget
    }

    /** Convenience wrapper returning only the signed URL string, or null when unsupported or invalid. */
    suspend fun signOrNull(target: String, fresh: Boolean = false): String? =
        (sign(target, fresh = fresh) as? SignedUrlResult.Signed)?.url

    /**
     * Mints short-lived signed URLs in batches of up to [MAX_BATCH] targets, matching `web/src/lib/url-sign.ts`.
     * If a multi-target batch fails with HTTP 400 or 403 (for instance one restricted target in a batch), each entry
     * is retried individually so valid targets still succeed.
     */
    suspend fun signBatch(targets: List<String>, fresh: Boolean = false): Map<String, SignedUrlResult> {
        if (targets.isEmpty()) return emptyMap()
        val baseUrl = activeBaseUrl()?.trim()?.takeIf(String::isNotEmpty)
            ?: return targets.associateWith { SignedUrlResult.InvalidTarget }
        val baseHttpUrl = baseUrl.toHttpUrlOrNull()
            ?: return targets.associateWith { SignedUrlResult.InvalidTarget }
        val owner = currentOwner(baseUrl)
        ensureOwner(owner)

        val results = LinkedHashMap<String, SignedUrlResult>(targets.size)
        val normalizedByTarget = LinkedHashMap<String, String>()
        for (target in targets) {
            val apiPath = normalizeApiPath(target, baseUrl)
            if (apiPath == null) {
                results[target] = SignedUrlResult.InvalidTarget
            } else {
                normalizedByTarget[target] = apiPath
            }
        }
        if (normalizedByTarget.isEmpty()) return results
        if (capabilityState(owner) == UrlSignCapability.Unsupported) {
            normalizedByTarget.keys.forEach { results[it] = SignedUrlResult.Unsupported }
            return results
        }

        val now = clockMillis()
        val missingPaths = LinkedHashSet<String>()
        for ((target, apiPath) in normalizedByTarget) {
            if (!fresh) {
                val cached = synchronized(lock) {
                    if (cacheOwner == owner) cache[apiPath]?.takeIf { now < it.refreshAtMillis } else null
                }
                if (cached != null) {
                    results[target] = SignedUrlResult.Signed(cached.resolvedUrl, cached.signedApiPath, cached.expiresAtMillis)
                    continue
                }
            }
            missingPaths += apiPath
        }
        if (missingPaths.isEmpty()) return results

        val signedByPath = LinkedHashMap<String, SignedUrlResult>(missingPaths.size)
        val chunks = missingPaths.toList().chunked(MAX_BATCH)
        for (chunk in chunks) {
            if (capabilityState(owner) == UrlSignCapability.Unsupported) {
                chunk.forEach { signedByPath[it] = SignedUrlResult.Unsupported }
                continue
            }
            val chunkOutcome = executeSignChunk(baseHttpUrl, owner, chunk)
            if (chunkOutcome != null) {
                signedByPath.putAll(chunkOutcome)
            } else if (chunk.size > 1) {
                // Retry each target alone when one bad/forbidden URL poisoned the batch.
                for (single in chunk) {
                    if (capabilityState(owner) == UrlSignCapability.Unsupported) {
                        signedByPath[single] = SignedUrlResult.Unsupported
                        continue
                    }
                    val singleOutcome = executeSignChunk(baseHttpUrl, owner, listOf(single))
                    if (singleOutcome != null) {
                        signedByPath.putAll(singleOutcome)
                    } else {
                        signedByPath[single] = SignedUrlResult.InvalidTarget
                    }
                }
            } else {
                signedByPath[chunk.first()] = SignedUrlResult.InvalidTarget
            }
        }

        for ((target, apiPath) in normalizedByTarget) {
            if (target !in results) {
                results[target] = signedByPath[apiPath] ?: SignedUrlResult.InvalidTarget
            }
        }
        return results
    }

    /**
     * Signs a same-origin `ws://` or `wss://` hub WebSocket URL with a fresh short-lived `?sig=` parameter.
     * Refuses cross-origin hosts, embedded credentials, and `ws://` downgrades when the paired hub uses `https://`.
     * Returns null when the hub does not support `url_sign` (never appends the long-lived device token).
     */
    suspend fun signWebSocketOrNull(wsUrl: String): String? {
        val baseUrl = activeBaseUrl()?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val baseHttp = baseUrl.toHttpUrlOrNull() ?: return null
        val trimmed = wsUrl.trim()
        val parsed = runCatching { URI(trimmed) }.getOrNull() ?: return null
        val scheme = parsed.scheme?.lowercase(Locale.ROOT) ?: return null
        if (scheme != "ws" && scheme != "wss") return null
        if (parsed.rawUserInfo != null || parsed.rawFragment != null) return null
        if (baseHttp.isHttps && scheme != "wss") return null

        val httpEquivalent = trimmed.replaceFirst(Regex("(?i)^wss?://"), if (scheme == "wss") "https://" else "http://")
        val targetHttp = httpEquivalent.toHttpUrlOrNull() ?: return null
        if (!targetHttp.host.equals(baseHttp.host, ignoreCase = true) || targetHttp.port != baseHttp.port) return null

        val signed = sign(httpEquivalent, fresh = true) as? SignedUrlResult.Signed ?: return null
        return signed.url.replaceFirst(Regex("(?i)^https?://"), "$scheme://")
    }

    private suspend fun executeSignChunk(
        baseHttpUrl: HttpUrl,
        owner: String,
        apiPaths: List<String>,
    ): Map<String, SignedUrlResult>? {
        val payload = buildJsonObject {
            putJsonArray("urls") { apiPaths.forEach(::add) }
        }.toString().toRequestBody(JSON_MEDIA_TYPE)

        val response = try {
            postSign(SIGN_ENDPOINT, payload)
        } catch (failure: HubFailure) {
            if (isUnsupportedStatus(failure.status)) {
                markUnsupported(owner)
                return apiPaths.associateWith { SignedUrlResult.Unsupported }
            }
            if (failure.status == 400 || failure.status == 403) return null
            throw failure
        }

        response.use { res ->
            if (isUnsupportedStatus(res.code)) {
                markUnsupported(owner)
                return apiPaths.associateWith { SignedUrlResult.Unsupported }
            }
            if (res.code == 400 || res.code == 403) return null
            if (!res.isSuccessful) throw HubFailure.from(res)

            val rawBody = res.body?.string().orEmpty()
            val obj = runCatching { JsonCodec.parseToJsonElement(rawBody).jsonObject }.getOrNull()
                ?: throw HubFailure(HubError.Protocol, retryable = false)
            val urls = (obj["urls"] as? JsonArray)?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
                ?: throw HubFailure(HubError.Protocol, retryable = false)
            if (urls.size != apiPaths.size) throw HubFailure(HubError.Protocol, retryable = false)

            val now = clockMillis()
            val expiresAtMillis = (obj["expires_at"] as? JsonPrimitive)?.contentOrNull
                ?.let { runCatching { Instant.parse(it).toEpochMilli() }.getOrNull() }
                ?.takeIf { it > now }
                ?: (now + FALLBACK_TTL_MS)

            val out = LinkedHashMap<String, SignedUrlResult>(apiPaths.size)
            for (i in apiPaths.indices) {
                val inputPath = apiPaths[i]
                val signedPath = urls[i]
                if (!signedPath.startsWith(API_PREFIX) || !HAS_SIG_PARAM.containsMatchIn(signedPath)) {
                    throw HubFailure(HubError.Protocol, retryable = false)
                }
                val resolved = baseHttpUrl.hubUrl(signedPath).toString()
                putCache(owner, inputPath, signedPath, resolved, expiresAtMillis, now)
                out[inputPath] = SignedUrlResult.Signed(resolved, signedPath, expiresAtMillis)
            }
            return out
        }
    }

    private fun currentOwner(baseUrl: String): String = "${endpointKey(baseUrl)}\u0000${credentialScope()}"

    private fun ensureOwner(owner: String) {
        synchronized(lock) {
            if (cacheOwner != owner) {
                cacheOwner = owner
                cache.clear()
                if (unsupportedOwner != owner) unsupportedOwner = ""
            }
        }
    }

    private fun capabilityState(owner: String): UrlSignCapability {
        if (synchronized(lock) { unsupportedOwner == owner }) {
            return UrlSignCapability.Unsupported
        }
        val currentFeatures = features()
        if (URL_SIGN_FEATURE in currentFeatures) {
            return UrlSignCapability.Supported
        }
        if (currentFeatures.isNotEmpty()) return UrlSignCapability.Unsupported
        return UrlSignCapability.Unknown
    }

    private fun markUnsupported(owner: String) {
        synchronized(lock) {
            if (cacheOwner == owner) unsupportedOwner = owner
        }
    }

    private fun putCache(
        owner: String,
        apiPath: String,
        signedApiPath: String,
        resolvedUrl: String,
        expiresAtMillis: Long,
        nowMillis: Long,
    ) {
        val ttl = (expiresAtMillis - nowMillis).coerceAtLeast(MIN_CACHE_MS)
        val refreshAt = nowMillis + (ttl / 2L).coerceAtLeast(MIN_CACHE_MS)
        synchronized(lock) {
            if (cacheOwner != owner) return
            if (cache.size >= MAX_CACHE_ENTRIES) {
                val iterator = cache.entries.iterator()
                while (iterator.hasNext()) {
                    if (nowMillis >= iterator.next().value.refreshAtMillis) iterator.remove()
                }
                if (cache.size >= MAX_CACHE_ENTRIES) cache.clear()
            }
            cache[apiPath] = CacheEntry(signedApiPath, resolvedUrl, refreshAt, expiresAtMillis)
        }
    }

    companion object {
        const val SIGN_ENDPOINT = "/api/v1/auth/url-sign"
        const val MAX_BATCH = 64
        const val MAX_URL_LENGTH = 4096
        private const val API_PREFIX = "/api/v1/"
        private const val FALLBACK_TTL_MS = 5 * 60_000L
        private const val MIN_CACHE_MS = 10_000L
        private const val MAX_CACHE_ENTRIES = 256
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
        private val HAS_SIG_PARAM = Regex("""[?&]sig=""")

        internal fun isUnsupportedStatus(status: Int?): Boolean = status == 404 || status == 405 || status == 501

        /** Full SHA-256 hex digest for credential-scoped cache partitioning (never 32-bit hashCode). */
        internal fun sha256Hex(secret: String): String =
            MessageDigest.getInstance("SHA-256")
                .digest(secret.toByteArray(Charsets.UTF_8))
                .joinToString("") { byte -> "%02x".format(byte) }

        /**
         * Normalizes a relative `/api/v1/...` path or same-origin hub URL (including any deployment sub-path prefix)
         * to a clean relative `/api/v1/...` path+query suitable for `POST /api/v1/auth/url-sign`.
         *
         * Rejects non-hub origins, userinfo, fragments, control characters, backslashes, dot-segments,
         * `/api/v1/auth*` and `/api/v1/admin*` routes, and strips any existing `sig` or `token` query parameters.
         */
        fun normalizeApiPath(rawTarget: String, hubBaseUrl: String? = null): String? {
            val trimmed = rawTarget.trim()
            if (trimmed.isEmpty() || trimmed.length > MAX_URL_LENGTH) return null
            if (trimmed.any { it.code < 0x20 || it.code == 0x7f || it == '\\' }) return null

            val relative = when {
                trimmed.startsWith("//") -> return null
                trimmed.startsWith("/") -> {
                    val basePrefix = hubBaseUrl?.toHttpUrlOrNull()?.encodedPath?.trimEnd('/').orEmpty()
                    when {
                        trimmed.startsWith(API_PREFIX) -> trimmed
                        basePrefix.isNotEmpty() && trimmed.startsWith("$basePrefix$API_PREFIX") -> trimmed.removePrefix(basePrefix)
                        else -> return null
                    }
                }
                else -> {
                    val base = hubBaseUrl?.toHttpUrlOrNull() ?: return null
                    val candidate = trimmed.toHttpUrlOrNull() ?: return null
                    if (candidate.username.isNotEmpty() || candidate.password.isNotEmpty()) return null
                    if (candidate.fragment != null) return null
                    if (!candidate.scheme.equals(base.scheme, ignoreCase = true) ||
                        !candidate.host.equals(base.host, ignoreCase = true) ||
                        candidate.port != base.port
                    ) return null
                    val hubPath = base.hubPath(candidate) ?: return null
                    val query = candidate.encodedQuery
                    if (query != null) "$hubPath?$query" else hubPath
                }
            }

            if ('#' in relative) return null
            val parsed = runCatching { URI(relative) }.getOrNull() ?: return null
            if (parsed.scheme != null || parsed.rawAuthority != null || parsed.rawFragment != null) return null

            val rawPath = parsed.rawPath ?: return null
            val decodedPath = parsed.path ?: return null
            if (!isValidSignedTargetPath(decodedPath, rawPath)) return null

            val cleanedQuery = stripCredentialParams(parsed.rawQuery) ?: return null
            val out = if (cleanedQuery.isEmpty()) rawPath else "$rawPath?$cleanedQuery"
            return out.takeIf { it.length <= MAX_URL_LENGTH }
        }

        private fun isValidSignedTargetPath(decodedPath: String, rawPath: String): Boolean {
            if (!decodedPath.startsWith(API_PREFIX)) return false
            if (decodedPath == "/api/v1/auth" || decodedPath.startsWith("/api/v1/auth/") ||
                decodedPath == "/api/v1/admin" || decodedPath.startsWith("/api/v1/admin/")
            ) return false
            if ("//" in decodedPath || '\\' in decodedPath) return false
            val lowerRaw = rawPath.lowercase(Locale.ROOT)
            if ("%2f" in lowerRaw || "%5c" in lowerRaw) return false
            return decodedPath.split('/').none { it == "." || it == ".." }
        }

        private fun stripCredentialParams(rawQuery: String?): String? {
            if (rawQuery.isNullOrEmpty()) return ""
            val kept = mutableListOf<String>()
            for (part in rawQuery.split('&')) {
                if (part.isEmpty()) continue
                val rawKey = part.substringBefore('=')
                val key = runCatching { URLDecoder.decode(rawKey, "UTF-8") }.getOrNull() ?: return null
                val lower = key.lowercase(Locale.ROOT)
                if (lower == "token" || lower == "sig") continue
                kept += part
            }
            return kept.joinToString("&")
        }
    }
}
