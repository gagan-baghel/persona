package persona.core.hub

import java.net.URI
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.api.PairingException
import persona.core.contracts.api.PairingFailure
import persona.core.contracts.api.PairingRequest
import persona.core.domain.Pairing

/** Pairing-link validation shared by the phone and headset. */
object HubPairingLink {
    /** Client-side bound on `via` member candidates (mirroring Apple #19754). */
    const val MAX_VIA_CANDIDATES = 8

    fun parse(link: String): PairingRequest = parse(link, allowLoopbackHttpVia = false)

    internal fun parse(link: String, allowLoopbackHttpVia: Boolean): PairingRequest {
        val uri = runCatching { URI(link.trim()) }.getOrNull()
        if (uri?.scheme !in ProtocolCompatibility.appSchemes || uri?.rawAuthority != "pair") invalid()
        val keys = uri.rawQuery.orEmpty().split('&').map { it.substringBefore('=') }
        if (keys.filter { it != "alt" && it != "via" && it != "via_fp" }.groupingBy { it }.eachCount().any { it.value > 1 }) invalid()
        val parsed = Pairing.parse(link) ?: invalid()
        if ("tls" in keys && parsed.tls == null) invalid()
        return validate(
            PairingRequest(parsed.url, parsed.token, parsed.hub, parsed.fp, parsed.tls, parsed.alt, parsed.via, parsed.viaFp),
            allowLoopbackHttpVia = allowLoopbackHttpVia,
        )
    }

    fun validate(request: PairingRequest): PairingRequest = validate(request, allowLoopbackHttpVia = false)

    internal fun validate(request: PairingRequest, allowLoopbackHttpVia: Boolean): PairingRequest {
        if (request.token.isBlank() || request.tls?.let { it !in 1..65535 } == true) invalid()
        if (request.hub?.matches(Regex("[A-Za-z0-9_-]{1,128}")) == false) invalid()
        if (request.fp != null && runCatching { SpkiTrustManager(request.fp) }.isFailure) invalid()
        if (request.viaFp.isNotEmpty() && request.viaFp.size != request.via.size) invalid()
        val primary = baseUrl(request.url) ?: invalid()
        if (!primary.isHttps && !isLocalHost(primary.host) && (request.fp == null || request.tls == null)) {
            throw PairingException(PairingFailure.TlsRequired)
        }
        val primaryKey = endpointKey(primary.toString())
        val alternates = request.alt.mapNotNull { raw ->
            val url = baseUrl(raw) ?: return@mapNotNull null
            val host = url.host.removeSuffix(".")
            val literal = literalAddress(host)
            if (host == "localhost" || host.endsWith(".localhost") ||
                literal?.let { it.isLoopbackAddress || it.isLinkLocalAddress || it.isAnyLocalAddress } == true ||
                (!url.isHttps && !isLanHost(url.host))
            ) return@mapNotNull null
            url.toString().trimEnd('/').takeUnless { endpointKey(it) == primaryKey }
        }.distinctBy(::endpointKey)
        val primaryAndAltKeys = buildSet {
            add(primaryKey)
            alternates.forEach { add(endpointKey(it)) }
        }
        val viaUrls = mutableListOf<String>()
        val viaPins = mutableListOf<String>()
        val seenVia = LinkedHashMap<String, String>()
        request.via.forEachIndexed { index, raw ->
            val url = baseUrl(raw) ?: invalid()
            val host = url.host.removeSuffix(".")
            val literal = literalAddress(host)
            val isLoopback = host == "localhost" || literal?.isLoopbackAddress == true
            if (!url.isHttps && !(allowLoopbackHttpVia && isLoopback)) invalid()
            val pin = request.viaFp.getOrNull(index)?.trim().orEmpty()
            if (pin.isNotEmpty() && runCatching { SpkiTrustManager(pin) }.isFailure) invalid()
            val normalized = url.toString().trimEnd('/')
            val key = endpointKey(normalized)
            if (key in primaryAndAltKeys) {
                if (pin.isNotEmpty() && pin != request.fp) invalid()
                return@forEachIndexed
            }
            val existingPin = seenVia[key]
            if (existingPin != null) {
                if (existingPin != pin) invalid()
                return@forEachIndexed
            }
            if (viaUrls.size >= MAX_VIA_CANDIDATES) return@forEachIndexed
            seenVia[key] = pin
            viaUrls += normalized
            viaPins += pin
        }
        val normalizedViaFp = if (viaPins.any { it.isNotEmpty() }) viaPins else emptyList()
        return request.copy(alt = alternates, via = viaUrls, viaFp = normalizedViaFp)
    }

    /** Cleartext alternates in app pairing links may name an mDNS host or a private IPv4 literal. */
    fun isLanHost(host: String): Boolean =
        host.removeSuffix(".").endsWith(".local") || (':' !in host && literalAddress(host)?.isSiteLocalAddress == true)

    /** A primary address can also be an explicitly selected loopback tunnel or a legacy local address. */
    fun isLocalHost(host: String): Boolean =
        host == "localhost" || isLanHost(host) || literalAddress(host)?.let(LocalAddressPolicy()::allows) == true

    private fun baseUrl(raw: String): HttpUrl? {
        val address = raw.trim()
        val uri = runCatching { URI(address) }.getOrNull() ?: return null
        val host = uri.host?.removeSurrounding("[", "]")?.removeSuffix(".") ?: return null
        if (uri.rawUserInfo != null || uri.rawQuery != null || uri.rawFragment != null ||
            uri.port < -1 || uri.port == 0 || uri.port > 65535 || uri.rawAuthority.endsWith(':')
        ) return null
        val numeric = host.substringAfterLast(':').split('.').all { numericLabel.matches(it) }
        if ('%' in host || (numeric && literalAddress(host) == null)) return null
        return address.trimEnd('/').toHttpUrlOrNull()
    }

    private val numericLabel = Regex("(?i)(?:[0-9]+|0x[0-9a-f]+)")

    private fun invalid(): Nothing = throw PairingException(PairingFailure.InvalidCode)
}
