package persona.core.hub

import persona.core.contracts.CoreText.Key
import persona.core.contracts.CoreText
import persona.core.contracts.*
import persona.core.contracts.api.*
import java.io.OutputStream
import java.net.InetAddress
import java.security.MessageDigest
import java.time.Instant
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.json.*
import okhttp3.Dns
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener

/** A mesh member candidate parsed from `via=` and its optional aligned `via_fp=` SPKI pin. */
data class PairingViaCandidate(
    val url: String,
    val fingerprint: String? = null,
)

/** The answering mesh member route captured when pairing succeeds through a `via` candidate (#22445). */
data class PairedMemberRoute(
    val hubId: String,
    val name: String? = null,
    val url: String,
    val fingerprint: String? = null,
    val tlsPort: Int? = null,
    val systemOrigin: String? = null,
)

data class PairedHub(
    val hubId: String, val token: String, val deviceId: String?, val address: String,
    val fingerprint: String?, val candidates: List<String>,
    /** The link's proxied origins, checked with system trust ([HubHttpClient.systemOrigins], #2622). */
    val systemOrigins: Set<String> = emptySet(),
    /** Primary hub's name confirmed by authenticated `hello` when paired with `via` candidates (#22445). */
    val hubName: String? = null,
    /** Answering mesh member route to persist for cold-start fallback when paired through `via` (#22445). */
    val memberRoute: PairedMemberRoute? = null,
    /** Initial group mesh view (merged with [memberRoute]) for persistent routing (#22445). */
    val mesh: List<MeshHub>? = null,
) {
    override fun toString() = "PairedHub(<redacted>)"
}

/** Networking for pairing and settings. Credentials are persisted by the application. */
class HubPairingClient private constructor(
    private val expectedHubId: String?,
    val fingerprint: String?,
    addresses: List<String>,
    version: String,
    private val connection: OkHttpHubConnection?,
    /** The link's proxied origins ([systemTrustedOrigin], #2622). */
    private val systemOrigins: Set<String> = emptySet(),
    /** Tests: where system trust comes from. */
    systemTrust: () -> javax.net.ssl.X509TrustManager = ::systemTrustManager,
    dns: Dns = Dns.SYSTEM,
    appBuild: Long = 0L,
    /** Optional online mesh member candidates (`via` / `via_fp`, #22445). */
    viaCandidates: List<PairingViaCandidate> = emptyList(),
    /** Grace window giving the primary hub priority when a `via` member answers first. */
    private val centerGraceMillis: Long = HubRoute.CENTER_GRACE_MILLIS,
    /** Deadline for authenticated WebSocket `hello.hub_id` verification before persisting credentials. */
    private val helloTimeoutMillis: Long = HELLO_VERIFY_TIMEOUT_MILLIS,
) : AutoCloseable {
    /**
     * Pairing uses temporary credentials before a live connection exists. [access] is the Cloudflare Access service token
     * entered before pairing: sent to the pairing's HTTPS addresses (and those the hub lists) from the first probe on.
     * [systemOrigins]: the link's proxied `url`, checked with system trust ([systemTrustedOrigin]).
     */
    constructor(expectedHubId: String?, fingerprint: String?, addresses: List<String>, version: String, access: HubAccess? = null,
        systemOrigins: Set<String> = emptySet(), systemTrust: () -> javax.net.ssl.X509TrustManager = ::systemTrustManager,
        dns: Dns = Dns.SYSTEM, appBuild: Long = 0L, viaCandidates: List<PairingViaCandidate> = emptyList(),
        centerGraceMillis: Long = HubRoute.CENTER_GRACE_MILLIS, helloTimeoutMillis: Long = HELLO_VERIFY_TIMEOUT_MILLIS) :
        this(expectedHubId, fingerprint, addresses, version, connection = null, systemOrigins, systemTrust, dns, appBuild,
            viaCandidates, centerGraceMillis, helloTimeoutMillis) {
        if (access != null) http.access = { url -> access.takeIf { endpoints.any { it.url.toHttpUrl().sameOrigin(url) } } }
    }

    /** Settings and downloads share the running connection's route and credentials. */
    constructor(connection: OkHttpHubConnection) : this(connection.http.hubId, connection.http.fingerprint,
        connection.candidates().map { it.url }, "", connection)

    private data class ProbeTarget(
        val endpoint: Endpoint,
        val isCenter: Boolean,
        val viaFingerprint: String? = null,
        val viaSystemOrigin: String? = null,
    )

    private data class ProbeWinner(
        val target: ProbeTarget,
        val route: HubRoute,
    )

    private sealed interface ViaProbeSignal {
        data class Hit(val target: ProbeTarget, val route: HubRoute) : ViaProbeSignal
        data class Miss(val target: ProbeTarget, val failure: HubFailure) : ViaProbeSignal
        data object GraceOver : ViaProbeSignal
    }

    private var endpoints = addresses.distinctBy(::endpointKey).map(::endpoint)
    private val primaryKeys = endpoints.mapTo(HashSet()) { endpointKey(it.url) }
    private val normalizedVia: List<ProbeTarget> = if (expectedHubId.isNullOrBlank()) emptyList() else {
        viaCandidates.mapNotNull { raw ->
            val ep = runCatching { endpoint(raw.url) }.getOrNull() ?: return@mapNotNull null
            if (endpointKey(ep.url) in primaryKeys) return@mapNotNull null
            val pin = raw.fingerprint?.trim()?.takeIf(String::isNotBlank)
            val parsedUrl = ep.url.toHttpUrl()
            val viaOrigin = if (pin == null && isSystemTrustedVia(parsedUrl)) tlsKey(parsedUrl.host, parsedUrl.port) else null
            ProbeTarget(ep, isCenter = false, viaFingerprint = pin, viaSystemOrigin = viaOrigin)
        }.distinctBy { endpointKey(it.endpoint.url) }
    }
    private val usesViaPairing: Boolean = !expectedHubId.isNullOrBlank() && normalizedVia.isNotEmpty()
    private val memberPins: Set<String> = normalizedVia.mapNotNullTo(LinkedHashSet()) { it.viaFingerprint }
    private val effectiveSystemOrigins: Set<String> = buildSet {
        addAll(systemOrigins)
        normalizedVia.mapNotNullTo(this) { it.viaSystemOrigin }
    }

    // Keep the peer from the unauthenticated probe through credential exchange, including for plaintext mDNS.
    private val resolved = ConcurrentHashMap<String, List<InetAddress>>()
    val http = connection?.http ?: HubHttpClient(expectedHubId, fingerprint, version,
        dns = object : Dns {
            override fun lookup(hostname: String): List<InetAddress> = resolved.computeIfAbsent(hostname, dns::lookup)
        },
        pins = memberPins, systemTrust = systemTrust, systemOrigins = effectiveSystemOrigins, appBuild = appBuild).also { client ->
        if (usesViaPairing) {
            val expectedPins = LinkedHashMap<HttpUrl, String>()
            if (fingerprint != null) {
                endpoints.forEach { ep ->
                    val url = ep.url.toHttpUrl()
                    if (url.isHttps && tlsKey(url.host, url.port) !in systemOrigins) {
                        expectedPins[url] = fingerprint
                    }
                }
            }
            normalizedVia.forEach { target ->
                val pin = target.viaFingerprint ?: return@forEach
                val url = target.endpoint.url.toHttpUrl()
                if (url.isHttps) expectedPins[url] = pin
            }
            client.expectPins(expectedPins)
        }
    }
    private val selector = HubRouteSelector(http)
    private var pairedAddress: String = endpoints.first().url
    val address: String get() = connection?.activeRoute()?.endpoint?.url ?: pairedAddress
    private var candidates = allProbeEndpoints().map { ConnectionCandidate(it.url, it.kind, CoreText.of(Key.ProbeNotYet)) }
    private var lastFailure: String? = null

    private fun allProbeEndpoints(): List<Endpoint> =
        if (!usesViaPairing) endpoints else endpoints + normalizedVia.map { it.endpoint }

    suspend fun probe(progress: (PairingProgress) -> Unit = {}): HubRoute {
        if (connection != null) return connection.activeRoute()
        return probeTarget(progress).route
    }

    private suspend fun probeTarget(progress: (PairingProgress) -> Unit): ProbeWinner {
        if (usesViaPairing) return probeWithVia(progress)
        candidates = endpoints.map { ConnectionCandidate(it.url, it.kind, Probing) }
        progress(PairingProgress(PairingStage.Probe, candidates = candidates))
        try {
            val route = selector.select(orderEndpoints(endpoints)) { target, result ->
                candidates = candidates.map {
                    if (it.url != target.url) it else it.copy(
                        result = endpointResultLabel(result.exceptionOrNull()?.let { error -> HubFailure.from(error).kind }),
                        checkedAt = Instant.now().toString(),
                    )
                }
                progress(PairingProgress(PairingStage.Probe, candidates = candidates))
            }
            pairedAddress = route.endpoint.url
            candidates = candidates.map { if (it.result == Probing) it.copy(result = CoreText.of(Key.ProbeStopped)) else it }
            lastFailure = null
            return ProbeWinner(ProbeTarget(route.endpoint, isCenter = true), route)
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) {
            lastFailure = endpointResultLabel(HubFailure.from(error).kind).english()
            throw error
        }
    }

    private suspend fun probeWithVia(progress: (PairingProgress) -> Unit): ProbeWinner = coroutineScope {
        val targets = orderEndpoints(endpoints).map { ProbeTarget(it, isCenter = true) } + normalizedVia
        candidates = targets.map { ConnectionCandidate(it.endpoint.url, it.endpoint.kind, Probing) }
        progress(PairingProgress(PairingStage.Probe, candidates = candidates))

        val channel = Channel<ViaProbeSignal>(Channel.UNLIMITED)
        val failures = LinkedHashMap<Endpoint, HubFailure>()
        var centersLeft = targets.count { it.isCenter }
        var memberWinner: ProbeWinner? = null
        var graceJob: Job? = null

        val probeJobs = targets.map { target ->
            launch {
                val signal = try {
                    val health = probeOneTarget(target)
                    ViaProbeSignal.Hit(target, HubRoute(target.endpoint, health))
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    ViaProbeSignal.Miss(target, HubFailure.from(error))
                }
                channel.send(signal)
            }
        }

        fun updateCandidate(endpoint: Endpoint, failure: HubFailure?) {
            candidates = candidates.map {
                if (it.url != endpoint.url) it else it.copy(
                    result = endpointResultLabel(failure?.kind),
                    checkedAt = Instant.now().toString(),
                )
            }
            progress(PairingProgress(PairingStage.Probe, candidates = candidates))
        }

        try {
            var completed = 0
            var winner: ProbeWinner? = null
            while (completed < targets.size) {
                val signal = channel.receive()
                if (signal is ViaProbeSignal.GraceOver) {
                    if (memberWinner != null) {
                        winner = memberWinner
                        break
                    }
                    continue
                }
                completed++
                when (signal) {
                    is ViaProbeSignal.Hit -> {
                        updateCandidate(signal.target.endpoint, null)
                        val hit = ProbeWinner(signal.target, signal.route)
                        if (signal.target.isCenter || centersLeft == 0) {
                            winner = hit
                            break
                        }
                        if (memberWinner == null) {
                            memberWinner = hit
                            graceJob = launch {
                                delay(centerGraceMillis)
                                channel.send(ViaProbeSignal.GraceOver)
                            }
                        }
                    }
                    is ViaProbeSignal.Miss -> {
                        failures[signal.target.endpoint] = signal.failure
                        updateCandidate(signal.target.endpoint, signal.failure)
                        if (signal.target.isCenter) {
                            centersLeft--
                        }
                        if (centersLeft == 0 && memberWinner != null) {
                            winner = memberWinner
                            break
                        }
                    }
                    ViaProbeSignal.GraceOver -> Unit
                }
            }
            val chosen = winner ?: memberWinner
            if (chosen != null) {
                pairedAddress = chosen.route.endpoint.url
                candidates = candidates.map { if (it.result == Probing) it.copy(result = CoreText.of(Key.ProbeStopped)) else it }
                lastFailure = null
                return@coroutineScope chosen
            }
            val worstFailure = HubRouteSelector.worst(targets.mapNotNull { target ->
                failures[target.endpoint]?.let { target.endpoint to it }
            }) ?: HubFailure(HubError.Unreachable)
            lastFailure = endpointResultLabel(worstFailure.kind).english()
            throw worstFailure
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            lastFailure = endpointResultLabel(HubFailure.from(error).kind).english()
            throw error
        } finally {
            graceJob?.cancel()
            probeJobs.forEach { it.cancel() }
            channel.close()
        }
    }

    private suspend fun probeOneTarget(target: ProbeTarget): Health {
        val url = target.endpoint.baseUrl()
        if (!target.isCenter) {
            // Never weaken TLS verification or reuse the primary hub's fp for a mesh member:
            // a member must either carry its own via_fp pin or be a public reverse-proxied HTTPS hostname.
            if (url.isHttps && target.viaFingerprint == null && target.viaSystemOrigin == null) {
                throw HubFailure(HubError.CertificateMismatch, retryable = false)
            }
            return http.health(
                target.endpoint,
                expectedHubId = expectedHubId,
                expectedPin = target.viaFingerprint,
                allowCenterHubId = true,
            )
        }
        val expectedPin = if (url.isHttps && tlsKey(url.host, url.port) !in systemOrigins) fingerprint else null
        return http.health(
            target.endpoint,
            expectedHubId = expectedHubId,
            expectedPin = expectedPin,
            allowCenterHubId = true,
        )
    }

    suspend fun pair(
        token: String,
        deviceName: String,
        deviceId: String? = null,
        replaces: suspend (String) -> String? = { null },
        progress: (PairingProgress) -> Unit,
    ): PairedHub {
        check(connection == null) { "Pairing requires a new client" }
        val winner = probeTarget(progress)
        val route = winner.route
        progress(PairingProgress(PairingStage.VerifyIdentity, candidates = candidates))
        val hubId = if (usesViaPairing) {
            requireNotNull(expectedHubId)
        } else {
            route.health.hubId ?: expectedHubId ?: legacyHubId(address)
        }
        require(hubId.matches(Regex("[A-Za-z0-9_-]{1,128}")))
        progress(PairingProgress(PairingStage.ExchangeCredentials))
        val previous = if (deviceId == null) replaces(hubId)?.takeIf { it.isNotBlank() } else null
        val exchanged = if (deviceId != null) buildJsonObject { put("token", token); put("id", deviceId) } else try {
            json("/api/v1/auth/tokens", token, buildJsonObject {
                put("name", deviceName)
                put("kind", "phone")
                previous?.let { put("replaces", it) }
            })
        } catch (error: HubFailure) {
            if (error.status == 404) null else throw error
        }
        val deviceToken = exchanged?.get("token")?.jsonPrimitive?.contentOrNull
            ?.takeIf { it.isNotBlank() } ?: if (exchanged == null) token else throw HubFailure(HubError.Protocol)
        val verifiedHello = if (usesViaPairing) {
            verifyAuthenticatedHello(route.endpoint, deviceToken, hubId)
        } else null
        progress(PairingProgress(PairingStage.LoadMachines))
        val machines = json("/api/v1/machines", deviceToken)
        if (machines["machines"] !is JsonArray) throw HubFailure(HubError.Protocol)
        refreshEndpoints(deviceToken)

        val viaMember = usesViaPairing && (
            !winner.target.isCenter ||
                (route.health.hubId != hubId && route.health.center?.hubId == hubId)
            )
        val savedAddress = if (viaMember) endpoints.first().url else address
        val savedSystemOrigins = buildSet {
            addAll(systemOrigins)
            if (viaMember) winner.target.viaSystemOrigin?.let(::add)
        }
        val memberRoute = if (viaMember) {
            val memberHubId = route.health.hubId?.takeIf(String::isNotBlank)
                ?: ("via-" + legacyHubId(route.endpoint.url).removePrefix("legacy-"))
            PairedMemberRoute(
                hubId = memberHubId,
                name = route.health.hubName?.takeIf(String::isNotBlank),
                url = route.endpoint.url,
                fingerprint = winner.target.viaFingerprint,
                tlsPort = route.health.tlsPort,
                systemOrigin = winner.target.viaSystemOrigin,
            )
        } else null
        val hubName = verifiedHello?.hubName?.takeIf(String::isNotBlank)
            ?: route.health.hubName?.takeIf { !viaMember && it.isNotBlank() }
        val mesh = if (usesViaPairing) {
            mergePairingMesh(verifiedHello?.mesh?.hubs, hubId, hubName, memberRoute)
        } else null
        return PairedHub(
            hubId = hubId,
            token = deviceToken,
            deviceId = exchanged?.get("id")?.jsonPrimitive?.contentOrNull,
            address = savedAddress,
            fingerprint = fingerprint,
            candidates = endpoints.map { it.url },
            systemOrigins = savedSystemOrigins,
            hubName = hubName,
            memberRoute = memberRoute,
            mesh = mesh,
        )
    }

    /**
     * Opens an authenticated WebSocket to [endpoint] and requires the first frame to be a `hello`
     * confirming `hello.hub_id == expectedHubId` before credentials are persisted (#22445).
     */
    private suspend fun verifyAuthenticatedHello(endpoint: Endpoint, token: String, expectedHubId: String): Hello {
        val wsUrl = endpoint.baseUrl().hubUrl("/api/v1/ws")
        val reply = CompletableDeferred<Hello>()
        val ws = http.client.newWebSocket(
            authorized(wsUrl, token).build(),
            object : WebSocketListener() {
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (reply.isCompleted) return
                    val event = runCatching {
                        ServerEvent.decode(JsonCodec.parseToJsonElement(text).jsonObject)
                    }.getOrNull()
                    if (event !is Hello) {
                        reply.completeExceptionally(HubFailure(HubError.Protocol, retryable = false))
                    } else if (event.hubId != expectedHubId) {
                        reply.completeExceptionally(HubFailure(HubError.HubMismatch, retryable = false))
                    } else {
                        reply.complete(event)
                    }
                    webSocket.close(1000, "verified")
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    if (!reply.isCompleted) {
                        reply.completeExceptionally(HubFailure(HubError.Protocol, retryable = false))
                    }
                    webSocket.close(1000, null)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    if (!reply.isCompleted) {
                        reply.completeExceptionally(HubFailure(HubError.Protocol, retryable = false))
                    }
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    if (!reply.isCompleted) {
                        val failure = response?.let { HubFailure.from(it) } ?: HubFailure.from(t)
                        reply.completeExceptionally(failure)
                    }
                }
            },
        )
        return try {
            withTimeoutOrNull(helloTimeoutMillis) { reply.await() }
                ?: throw HubFailure(HubError.Timeout)
        } catch (cancelled: CancellationException) {
            ws.cancel()
            throw cancelled
        } catch (error: Exception) {
            ws.cancel()
            throw error
        }
    }

    suspend fun refreshEndpoints(token: String) {
        val response = try { json("/api/v1/endpoints", token) }
        catch (error: HubFailure) { if (error.status == 404) return else throw error }
        val metadata = JsonCodec.decodeFromJsonElement<EndpointsResponse>(response)
        if (expectedHubId != null && metadata.hubId != expectedHubId) throw HubFailure(HubError.HubMismatch)
        // The discovery response may add routes, but cannot replace the trusted pairing pin.
        if (fingerprint != null && !metadata.fp.isNullOrBlank() && metadata.fp != fingerprint) {
            throw HubFailure(HubError.CertificateMismatch)
        }
        // Without a pinned fingerprint, HTTPS candidates are checked against the system CAs (HubHttpClient.systemTrusted).
        val discovered = metadata.endpoints.mapNotNull { runCatching { endpoint(it.url) }.getOrNull() }
        endpoints = (endpoints + discovered).distinctBy { endpointKey(it.url) }
        candidates = allProbeEndpoints().map { item -> candidates.firstOrNull { it.url == item.url }
            ?: ConnectionCandidate(item.url, item.kind, CoreText.of(Key.ProbeNotYet)) }
    }

    suspend fun diagnostics(token: String, deviceId: String?): ConnectionDiagnostics {
        val snapshot = ConnectionDiagnostics(
            currentPath = "${endpoint(address).kind} · $address", candidates = candidates,
            fingerprint = fingerprint, lastDisconnectReason = lastFailure, legacyHub = fingerprint == null && !address.startsWith("https://"),
        )
        if (deviceId == null) return snapshot
        val path = "/api/v1/devices/${deviceId.encodeSegment()}/sessions"
        val rows = try { json(path, token)["sessions"] as? JsonArray }
        catch (error: HubFailure) { if (error.status == 404) return snapshot else throw error }
        return snapshot.copy(sessions = rows.orEmpty().map { row ->
            val obj = row.jsonObject
            DeviceConnectionSession(obj.text("connected_at").orEmpty(), obj.text("disconnected_at"), obj.text("reason"))
        })
    }

    suspend fun checkUpdate(token: String): AppUpdate? = (lookupUpdate(token) as? AppUpdateLookup.Published)?.update

    suspend fun lookupUpdate(token: String): AppUpdateLookup {
        val metadata = try {
            if (connection != null) {
                connection.recoveryRequest("/api/v1/app/android/latest").use { response ->
                    if (response.code == 204) throw HubFailure.from(response)
                    JsonCodec.parseToJsonElement(response.body!!.string()).jsonObject
                }
            } else {
                json("/api/v1/app/android/latest", token)
            }
        }
        catch (error: HubFailure) { if (error.status == 404 || error.status == 204) return AppUpdateLookup.NotPublished else throw error }
        val checksum = metadata.text("sha256")?.takeIf { it.matches(Regex("[A-Fa-f0-9]{64}")) }
            ?: throw HubFailure(HubError.Protocol)
        return AppUpdateLookup.Published(AppUpdate(
            metadata.getValue("version_code").jsonPrimitive.long,
            metadata.getValue("version_name").jsonPrimitive.content,
            metadata.text("download_url")?.takeIf { it.isNotBlank() } ?: "/api/v1/app/android/apk",
            checksum, metadata.text("notes") ?: metadata.text("release_notes").orEmpty(),
            metadata.text("package_name"), metadata.text("certificate_sha256"),
        ))
    }

    suspend fun download(token: String, update: AppUpdate, destination: OutputStream) = withContext(Dispatchers.IO) {
        val route = if (connection != null) connection.recoveryRoute() else probe()
        val base = route.endpoint.baseUrl()
        // Same origin and path prefix as the hub (hubResolve), never another host.
        val target = requireNotNull(base.hubResolve(update.downloadUrl)) { "Invalid APK origin" }
        val path = requireNotNull(base.hubPath(target)) { "Invalid APK origin" }
        val checksum = update.sha256?.takeIf { it.matches(Regex("[A-Fa-f0-9]{64}")) }
            ?: throw HubFailure(HubError.Protocol)
        val digest = MessageDigest.getInstance("SHA-256")
        val response = if (connection != null) connection.recoveryRequest(
            path + (target.encodedQuery?.let { "?$it" } ?: ""), buffered = false, expectedRoute = route,
        ) else http.client.newCall(authorized(target, token).build()).awaitResponse(buffered = false)
        response.use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body!!.byteStream().use { input ->
                val buffer = ByteArray(DEFAULT_BUFFER_SIZE)
                while (true) {
                    currentCoroutineContext().ensureActive()
                    val count = input.read(buffer)
                    if (count < 0) break
                    digest.update(buffer, 0, count)
                    destination.write(buffer, 0, count)
                }
            }
        }
        val actual = digest.digest().joinToString("") { "%02x".format(it) }
        if (!actual.equals(checksum, ignoreCase = true)) throw HubFailure(HubError.Protocol,
            message = "APK checksum mismatch", code = "apk_checksum_mismatch", retryable = false)
    }

    suspend fun json(path: String, token: String, body: JsonObject? = null, headers: Map<String, String> = emptyMap()): JsonObject {
        if (connection != null) {
            return connection.request(path, if (body == null) "GET" else "POST",
                body?.toString()?.toRequestBody("application/json".toMediaType()), headers).use { response ->
                if (response.code == 204) throw HubFailure.from(response)
                JsonCodec.parseToJsonElement(response.body!!.string()).jsonObject
            }
        }
        require(path.startsWith("/api/"))
        val base = address.toHttpUrl()
        val target = base.hubUrl(path)
        require(base.hubPath(target)?.startsWith("/api/") == true)
        val builder = authorized(target, token)
        headers.forEach { (name, value) -> builder.header(name, value) }
        if (body != null) builder.post(body.toString().toRequestBody("application/json".toMediaType()))
        http.client.newCall(builder.build()).awaitResponse().use { response ->
            if (!response.isSuccessful || response.code == 204) throw HubFailure.from(response)
            return JsonCodec.parseToJsonElement(response.body!!.string()).jsonObject
        }
    }

    private fun authorized(url: HttpUrl, token: String) = Request.Builder().url(url).header("Authorization", "Bearer $token")
    override fun close() { if (connection == null) http.close() }

    companion object {
        internal const val HELLO_VERIFY_TIMEOUT_MILLIS = 10_000L

        fun addresses(input: PairingRequest): List<String> {
            val request = HubPairingLink.validate(input)
            val primary = endpoint(request.url).url.toHttpUrl()
            val urls = buildList {
                request.tls?.let { port ->
                    if (request.fp != null) add(primary.newBuilder().scheme("https").port(port).build().toString())
                }
                if (primary.isHttps || HubPairingLink.isLocalHost(primary.host)) add(primary.toString())
                addAll(request.alt.map { endpoint(it).url })
            }.distinctBy(::endpointKey)
            // HTTPS without `fp` (a hub behind a reverse proxy with a public CA's certificate, `https://host/prefix`) is
            // checked against the system CAs and the host name instead of a pinned key; see SpkiTrustManager.
            return urls
        }

        /**
         * Online mesh member candidates (`via` / `via_fp`) for a linked-hub pairing link. Empty when `hub` is absent
         * (legacy links stay on the existing pairing path unchanged).
         */
        fun viaCandidates(input: PairingRequest): List<PairingViaCandidate> {
            val request = HubPairingLink.validate(input)
            if (request.hub.isNullOrBlank()) return emptyList()
            return request.via.mapIndexed { index, raw ->
                PairingViaCandidate(
                    url = endpoint(raw).url,
                    fingerprint = request.viaFp.getOrNull(index)?.takeIf(String::isNotBlank),
                )
            }
        }

        /**
         * Whether a `via` URL without `via_fp` qualifies for public-CA system trust: HTTPS on a public hostname
         * (never an IP literal or local host, matching [systemTrustedOrigin]).
         */
        fun isSystemTrustedVia(url: HttpUrl): Boolean =
            url.isHttps && !isIpLiteral(url.host) && !HubPairingLink.isLocalHost(url.host)

        /**
         * Merges the authenticated `hello.mesh` with the answering `via` member route so the member candidate
         * (including its `via_fp` pin when pinned) survives cold launches even if `hello.mesh` omitted it (#22445).
         */
        internal fun mergePairingMesh(
            helloMesh: List<MeshHub>?,
            centerId: String,
            centerName: String?,
            member: PairedMemberRoute?,
        ): List<MeshHub>? {
            val existing = helloMesh.orEmpty()
            if (member == null) return existing.takeIf { it.isNotEmpty() }
            val result = mutableListOf<MeshHub>()
            var sawCenter = false
            var sawMember = false
            for (hub in existing) {
                when (hub.hubId) {
                    centerId -> {
                        sawCenter = true
                        result += hub.copy(
                            name = hub.name.ifBlank { centerName.orEmpty() },
                            center = true,
                        )
                    }
                    member.hubId -> {
                        sawMember = true
                        val mergedEndpoints = (hub.endpoints + member.url).distinctBy(::endpointKey)
                        val mergedFp = member.fingerprint ?: hub.fp
                        result += hub.copy(
                            name = hub.name.ifBlank { member.name.orEmpty() },
                            endpoints = mergedEndpoints,
                            fp = mergedFp,
                            tlsPort = hub.tlsPort ?: member.tlsPort,
                            online = true,
                            center = false,
                        )
                    }
                    else -> result += hub
                }
            }
            if (!sawCenter) {
                result.add(0, MeshHub(hubId = centerId, name = centerName.orEmpty(), online = true, self = true, center = true))
            }
            if (!sawMember) {
                result += MeshHub(
                    hubId = member.hubId,
                    name = member.name.orEmpty(),
                    endpoints = listOf(member.url),
                    fp = member.fingerprint,
                    tlsPort = member.tlsPort,
                    online = true,
                    center = false,
                )
            }
            return result
        }

        /**
         * The origin ("host:port") of a link with `fp` whose `url` is served by a reverse proxy or tunnel with a public
         * CA's certificate (#2622, docs/operations/network.md "Reverse-proxy subpaths (Android)"): an HTTPS `url` on a
         * host name, not on the hub's own TLS port (`tls`), checked like any site (system CAs, host name) as the iOS app
         * and the web client do. Null for every other link: an IP literal, the `tls` port, no `fp` (all of its HTTPS is
         * system-trusted anyway) or no `tls` (then `url` is the hub's own listener). Decided from the link alone and kept
         * with the pairing: the hub's endpoint list never adds one.
         */
        fun systemTrustedOrigin(request: PairingRequest): String? {
            if (request.fp == null || request.tls == null) return null
            val url = runCatching { endpoint(request.url).url.toHttpUrl() }.getOrNull() ?: return null
            if (!url.isHttps || url.port == request.tls || isIpLiteral(url.host)) return null
            return tlsKey(url.host, url.port)
        }

        private fun isIpLiteral(host: String) = host.contains(':') || host.matches(Regex("""\d{1,3}(\.\d{1,3}){3}"""))

        fun legacyHubId(address: String): String = "legacy-" + MessageDigest.getInstance("SHA-256")
            .digest(endpoint(address).url.toByteArray()).take(16).joinToString("") { "%02x".format(it) }

        private fun endpoint(address: String): Endpoint {
            val normalized = address.trim().trimEnd('/').toHttpUrl()
            Endpoint(normalized.toString()).baseUrl()
            return Endpoint(normalized.toString(), endpointKind(normalized.toString()), normalized.port, normalized.scheme)
        }

        private fun String.encodeSegment() = "https://example.com/".toHttpUrl().newBuilder().addPathSegment(this).build().encodedPath.removePrefix("/")
        private fun JsonObject.text(key: String) = this[key]?.jsonPrimitive?.contentOrNull
    }
}

private val Probing = CoreText.of(Key.Probing)
