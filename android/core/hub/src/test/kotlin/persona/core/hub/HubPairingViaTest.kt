package persona.core.hub

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.Dns
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.PairingRequest
import java.net.InetAddress
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/**
 * End-to-end networking, TLS pinning, identity verification, grace preference, and cold-start routing
 * tests for pairing through a mesh member hub (`via` / `via_fp`, #22445).
 */
class HubPairingViaTest {
    private val loopback = InetAddress.getLoopbackAddress()
    private val loopbackDns = object : Dns {
        override fun lookup(hostname: String): List<InetAddress> = listOf(loopback)
    }

    private fun heldCert(san: String? = null): HeldCertificate =
        HeldCertificate.Builder().apply {
            addSubjectAlternativeName(loopback.hostAddress!!)
            if (san != null) addSubjectAlternativeName(san)
        }.build()

    private fun startTlsServer(cert: HeldCertificate, dispatcher: Dispatcher): MockWebServer =
        MockWebServer().apply {
            useHttps(HandshakeCertificates.Builder().heldCertificate(cert).build().sslSocketFactory(), false)
            this.dispatcher = dispatcher
            start(loopback, 0)
        }

    private fun wsHelloResponse(helloJson: String): MockResponse =
        MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                webSocket.send(helloJson)
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(code, reason)
            }
        })

    @Test fun memberOnlyDirectTlsViaFpPairingSucceedsAndPersistsPrimaryPlusMemberRoute() = runBlocking {
        val primaryCert = heldCert("center.example.com")
        val memberCert = heldCert("member.example.com")
        val primaryFp = spkiFingerprint(primaryCert.certificate)
        val memberFp = spkiFingerprint(memberCert.certificate)
        val centerId = "center-hub-1"
        val memberId = "member-hub-1"
        val tokenRequests = AtomicInteger(0)

        val memberDispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path!!.substringBefore('?')
                return when (path) {
                    "/api/v1/health" -> {
                        assertNull(request.getHeader("Authorization"))
                        MockResponse().setBody(
                            """{"ok":true,"hub_id":"$memberId","hub_name":"Cloud Member","tls_port":18662,"center":{"hub_id":"$centerId"}}""",
                        )
                    }
                    "/api/v1/auth/tokens" -> {
                        tokenRequests.incrementAndGet()
                        assertEquals("Bearer jp_center_code", request.getHeader("Authorization"))
                        MockResponse().setBody("""{"id":"dev_center","token":"jd_center_secret","role":"full"}""")
                    }
                    "/api/v1/ws" -> {
                        assertEquals("Bearer jd_center_secret", request.getHeader("Authorization"))
                        wsHelloResponse(
                            """{"type":"hello","hub_id":"$centerId","hub_name":"Office Center","client_id":"c1","features":["endpoints"],"endpoints":[{"url":"https://center.internal:18662","kind":"lan"}]}""",
                        )
                    }
                    "/api/v1/machines" -> {
                        assertEquals("Bearer jd_center_secret", request.getHeader("Authorization"))
                        MockResponse().setBody("""{"machines":[]}""")
                    }
                    "/api/v1/endpoints" -> MockResponse().setResponseCode(404)
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }

        startTlsServer(memberCert, memberDispatcher).use { memberServer ->
            val unreachablePrimary = "https://127.0.0.1:1"
            val memberUrl = "https://member.example.com:${memberServer.port}"
            val req = HubPairingLink.parse(
                "persona://pair?url=$unreachablePrimary&token=jp_center_code&hub=$centerId&fp=$primaryFp&tls=18662" +
                    "&via=$memberUrl&via_fp=$memberFp",
            )
            val addresses = HubPairingClient.addresses(req)
            val viaCandidates = HubPairingClient.viaCandidates(req)
            HubPairingClient(
                expectedHubId = req.hub,
                fingerprint = req.fp,
                addresses = addresses,
                version = "test",
                dns = loopbackDns,
                viaCandidates = viaCandidates,
                centerGraceMillis = 200L,
            ).use { client ->
                val paired = client.pair(req.token, "Pixel") {}
                assertEquals(centerId, paired.hubId)
                assertEquals("jd_center_secret", paired.token)
                assertEquals("dev_center", paired.deviceId)
                // Primary URL and primary fp are saved (not replaced by the member's).
                assertEquals("https://127.0.0.1:18662", paired.address.trimEnd('/'))
                assertEquals(primaryFp, paired.fingerprint)
                assertEquals("Office Center", paired.hubName)
                assertTrue(paired.systemOrigins.isEmpty())
                // Answering member route + its via_fp pin are captured for cold-start fallback.
                val memberRoute = requireNotNull(paired.memberRoute)
                assertEquals(memberId, memberRoute.hubId)
                assertEquals(memberUrl, memberRoute.url.trimEnd('/'))
                assertEquals(memberFp, memberRoute.fingerprint)
                assertNull(memberRoute.systemOrigin)
                val mesh = requireNotNull(paired.mesh)
                assertTrue(mesh.any { it.hubId == centerId && it.center == true })
                val savedMember = mesh.single { it.hubId == memberId }
                assertEquals(listOf(memberUrl), savedMember.endpoints.map { it.trimEnd('/') })
                assertEquals(memberFp, savedMember.fp)
                assertEquals(1, tokenRequests.get())

                // Cold-start simulation: reconnect using saved primary credentials + saved member route while primary stays unreachable.
                val persistedMember = HubMember(
                    hubId = savedMember.hubId,
                    fingerprint = savedMember.fp,
                    token = null,
                    endpoints = savedMember.endpoints.map { Endpoint(it, endpointKind(it)) },
                    center = false,
                )
                val http = HubHttpClient(
                    hubId = paired.hubId,
                    fingerprint = paired.fingerprint,
                    version = "test",
                    dns = loopbackDns,
                    pins = setOfNotNull(savedMember.fp),
                    systemOrigins = paired.systemOrigins,
                )
                OkHttpHubConnection(
                    config = HubConnectionConfig(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        token = paired.token,
                        endpoints = paired.candidates.map { Endpoint(it, endpointKind(it)) },
                        version = "test",
                        systemOrigins = paired.systemOrigins,
                        members = listOf(persistedMember),
                        center = true,
                        centerHubId = paired.hubId,
                    ),
                    initialNetwork = HubNetwork("cellular", available = true, transport = HubNetworkTransport.Cellular),
                    http = http,
                    dispatcher = Dispatchers.IO,
                ).use { conn ->
                    withTimeout(10_000L) {
                        conn.state.first { it == ConnectionState.Online }
                    }
                    assertEquals(memberUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
                    assertEquals(centerId, conn.lastHello?.hubId)
                    // Center's hello.endpoints must NOT overwrite member's advertised endpoints.
                    assertTrue(conn.memberEndpoints.value[memberId].isNullOrEmpty())
                }
            }
        }
    }

    @Test fun memberOnlyReverseProxyViaUsesSystemCaAndPersistsSystemOrigin() = runBlocking {
        val primaryCert = heldCert("center.example.com")
        val proxyMemberCert = heldCert("proxy-member.example.com")
        val primaryFp = spkiFingerprint(primaryCert.certificate)
        val systemTrust = { HandshakeCertificates.Builder().addTrustedCertificate(proxyMemberCert.certificate).build().trustManager }
        val centerId = "center-hub-proxy"
        val memberId = "member-hub-proxy"

        val proxyDispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse().setBody(
                    """{"ok":true,"hub_id":"$memberId","hub_name":"Proxy Member","center":{"hub_id":"$centerId"}}""",
                )
                "/api/v1/auth/tokens" -> MockResponse().setBody("""{"id":"dev_proxy","token":"jd_proxy","role":"full"}""")
                "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"$centerId","hub_name":"Office","client_id":"c1","features":[]}""")
                "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                else -> MockResponse().setResponseCode(404)
            }
        }

        startTlsServer(proxyMemberCert, proxyDispatcher).use { proxyServer ->
            val memberUrl = "https://proxy-member.example.com:${proxyServer.port}"
            val req = HubPairingLink.parse(
                "persona://pair?url=https://127.0.0.1:1&token=jp_proxy&hub=$centerId&fp=$primaryFp&tls=18662" +
                    "&via=$memberUrl",
            )
            HubPairingClient(
                expectedHubId = req.hub,
                fingerprint = req.fp,
                addresses = HubPairingClient.addresses(req),
                version = "test",
                systemTrust = systemTrust,
                dns = loopbackDns,
                viaCandidates = HubPairingClient.viaCandidates(req),
                centerGraceMillis = 200L,
            ).use { client ->
                val paired = client.pair(req.token, "Pixel") {}
                val expectedOrigin = tlsKey("proxy-member.example.com", proxyServer.port)
                assertEquals(centerId, paired.hubId)
                assertEquals(setOf(expectedOrigin), paired.systemOrigins)
                assertNull(paired.memberRoute?.fingerprint)
                assertEquals(expectedOrigin, paired.memberRoute?.systemOrigin)

                // Cold-start through persisted reverse-proxied member (fp == null, authorized via systemOrigins).
                val savedMember = requireNotNull(paired.mesh).single { it.hubId == memberId }
                val member = HubMember(savedMember.hubId, null, null, savedMember.endpoints.map { Endpoint(it, "name") }, center = false)
                val http = HubHttpClient(
                    hubId = paired.hubId,
                    fingerprint = paired.fingerprint,
                    version = "test",
                    dns = loopbackDns,
                    systemTrust = systemTrust,
                    systemOrigins = paired.systemOrigins,
                )
                OkHttpHubConnection(
                    config = HubConnectionConfig(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        token = paired.token,
                        endpoints = paired.candidates.map { Endpoint(it, endpointKind(it)) },
                        version = "test",
                        systemOrigins = paired.systemOrigins,
                        members = listOf(member),
                        center = true,
                        centerHubId = paired.hubId,
                    ),
                    initialNetwork = HubNetwork("cellular", available = true, transport = HubNetworkTransport.Cellular),
                    http = http,
                    dispatcher = Dispatchers.IO,
                ).use { conn ->
                    withTimeout(10_000L) {
                        conn.state.first { it == ConnectionState.Online }
                    }
                    assertEquals(memberUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
                }
            }
        }
    }

    @Test fun securityRedlinesRejectWrongViaFpPrimaryFpReuseUnpinnedIpWrongHealthAndWrongHello() = runBlocking {
        val primaryCert = heldCert("center.example.com")
        val memberCert = heldCert("member.example.com")
        val strangerCert = heldCert("member.example.com")
        val primaryFp = spkiFingerprint(primaryCert.certificate)
        val memberFp = spkiFingerprint(memberCert.certificate)
        val strangerFp = spkiFingerprint(strangerCert.certificate)
        val centerId = "center-sec"

        // 1. Member presents primary's cert while pinned to memberFp -> must NEVER accept primaryFp for member, 0 tokens sent.
        val tokenCalls1 = AtomicInteger(0)
        startTlsServer(primaryCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.path!!.startsWith("/api/v1/auth/tokens")) tokenCalls1.incrementAndGet()
                return MockResponse().setBody("""{"ok":true,"hub_id":"m1","center":{"hub_id":"$centerId"}}""")
            }
        }).use { server ->
            val memberUrl = "https://member.example.com:${server.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate(memberUrl, memberFp)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.CertificateMismatch, error!!.kind)
            }
            assertEquals(0, tokenCalls1.get())
            assertEquals(0, server.requestCount)
        }

        // 2. Member presents stranger cert (wrong via_fp) -> CertificateMismatch, 0 tokens sent.
        startTlsServer(strangerCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse =
                MockResponse().setBody("""{"ok":true,"hub_id":"m1","center":{"hub_id":"$centerId"}}""")
        }).use { server ->
            val memberUrl = "https://member.example.com:${server.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate(memberUrl, memberFp)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.CertificateMismatch, error!!.kind)
            }
            assertEquals(0, server.requestCount)
        }

        // 3. Unpinned IP literal via (even when server presents primaryCert or CA cert) -> rejected before any request, 0 tokens sent.
        val caForPrimary = { HandshakeCertificates.Builder().addTrustedCertificate(primaryCert.certificate).build().trustManager }
        startTlsServer(primaryCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse =
                MockResponse().setBody("""{"ok":true,"hub_id":"m1","center":{"hub_id":"$centerId"}}""")
        }).use { server ->
            val ipMemberUrl = "https://${loopback.hostAddress}:${server.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                systemTrust = caForPrimary,
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate(ipMemberUrl, fingerprint = null)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.CertificateMismatch, error!!.kind)
            }
            assertEquals(0, server.requestCount)
        }

        // 4. Member returns wrong health.hub_id and wrong center.hub_id -> HubMismatch, 0 tokens sent.
        val tokenCalls4 = AtomicInteger(0)
        startTlsServer(memberCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.path!!.startsWith("/api/v1/auth/tokens")) tokenCalls4.incrementAndGet()
                return MockResponse().setBody("""{"ok":true,"hub_id":"stranger-hub","center":{"hub_id":"other-center"}}""")
            }
        }).use { server ->
            val memberUrl = "https://member.example.com:${server.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate(memberUrl, memberFp)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.HubMismatch, error!!.kind)
            }
            assertEquals(0, tokenCalls4.get())
        }

        // 5. Member spoofs health.center.hub_id, but authenticated WS hello.hub_id mismatches -> HubMismatch, pairing aborted (no PairedHub returned).
        startTlsServer(memberCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"spoof-member","center":{"hub_id":"$centerId"}}""")
                "/api/v1/auth/tokens" -> MockResponse().setBody("""{"id":"dev_1","token":"jd_spoof","role":"full"}""")
                "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"evil-center","client_id":"c1","features":[]}""")
                "/api/v1/machines" -> error("Must not proceed to /machines after hello.hub_id mismatch")
                else -> MockResponse().setResponseCode(404)
            }
        }).use { server ->
            val memberUrl = "https://member.example.com:${server.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate(memberUrl, memberFp)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.HubMismatch, error!!.kind)
            }
        }

        // 6. Reverse-proxied via origin in systemOrigins must NOT accept a pinned self-signed cert from another hub.
        startTlsServer(strangerCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse =
                MockResponse().setBody("""{"ok":true,"hub_id":"m1","center":{"hub_id":"$centerId"}}""")
        }).use { server ->
            val proxyUrl = "https://proxy.example.com:${server.port}"
            // Even if strangerFp is in pins (for another candidate), proxyUrl has no via_fp and must require system CA.
            val emptyCa = { HandshakeCertificates.Builder().addTrustedCertificate(heldCert("other.ca").certificate).build().trustManager }
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = primaryFp,
                addresses = listOf("https://127.0.0.1:1"),
                version = "test",
                systemTrust = emptyCa,
                dns = loopbackDns,
                viaCandidates = listOf(
                    PairingViaCandidate(proxyUrl, fingerprint = null),
                    PairingViaCandidate("https://other.example.com:1", fingerprint = strangerFp),
                ),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.CertificateMismatch, error!!.kind)
            }
            assertEquals(0, server.requestCount)
        }
    }

    @Test fun primaryWinsWithinCenterGraceWindowAndRecoversOverMember() = runBlocking {
        assertEquals(1500L, HubRoute.CENTER_GRACE_MILLIS)
        val primaryCert = heldCert("center.example.com")
        val memberCert = heldCert("member.example.com")
        val primaryFp = spkiFingerprint(primaryCert.certificate)
        val memberFp = spkiFingerprint(memberCert.certificate)
        val centerId = "center-grace"
        val memberId = "member-grace"
        val primaryTokens = AtomicInteger(0)
        val memberTokens = AtomicInteger(0)

        val primaryDispatcher = object : Dispatcher() {
            @Volatile var reachable = true
            @Volatile var healthDelayMs = 80L
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (!reachable) return MockResponse().setResponseCode(503)
                return when (request.path!!.substringBefore('?')) {
                    "/api/v1/health" -> MockResponse()
                        .setBodyDelay(healthDelayMs, TimeUnit.MILLISECONDS)
                        .setBody("""{"ok":true,"hub_id":"$centerId","hub_name":"Primary"}""")
                    "/api/v1/auth/tokens" -> {
                        primaryTokens.incrementAndGet()
                        MockResponse().setBody("""{"id":"dev_primary","token":"jd_primary","role":"full"}""")
                    }
                    "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"$centerId","hub_name":"Primary","client_id":"c1","features":[]}""")
                    "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }
        val memberDispatcher = object : Dispatcher() {
            @Volatile var healthDelayMs = 0L
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse()
                    .setBodyDelay(healthDelayMs, TimeUnit.MILLISECONDS)
                    .setBody("""{"ok":true,"hub_id":"$memberId","hub_name":"Member","center":{"hub_id":"$centerId"}}""")
                "/api/v1/auth/tokens" -> {
                    memberTokens.incrementAndGet()
                    MockResponse().setBody("""{"id":"dev_m","token":"jd_m","role":"full"}""")
                }
                "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"$centerId","hub_name":"Primary","client_id":"c2","features":[]}""")
                "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                else -> MockResponse().setResponseCode(404)
            }
        }

        startTlsServer(primaryCert, primaryDispatcher).use { primaryServer ->
            startTlsServer(memberCert, memberDispatcher).use { memberServer ->
                val primaryUrl = "https://center.example.com:${primaryServer.port}"
                val memberUrl = "https://member.example.com:${memberServer.port}"

                // 1. Member answers immediately (0ms), primary answers at 80ms within grace (600ms) -> primary wins!
                HubPairingClient(
                    expectedHubId = centerId,
                    fingerprint = primaryFp,
                    addresses = listOf(primaryUrl),
                    version = "test",
                    dns = loopbackDns,
                    viaCandidates = listOf(PairingViaCandidate(memberUrl, memberFp)),
                    centerGraceMillis = 600L,
                ).use { client ->
                    val paired = client.pair("jp_grace", "Pixel") {}
                    assertEquals(primaryUrl, paired.address.trimEnd('/'))
                    assertNull(paired.memberRoute)
                    assertEquals(1, primaryTokens.get())
                    assertEquals(0, memberTokens.get())
                }

                // 2. Live connection starts while primary is down -> connects through member; when primary recovers faster,
                // periodic recheck switches back to primary automatically.
                primaryDispatcher.reachable = false
                primaryDispatcher.healthDelayMs = 0L
                memberDispatcher.healthDelayMs = 120L

                val member = HubMember(memberId, memberFp, null, listOf(Endpoint(memberUrl, "name")), center = false)
                val http = HubHttpClient(
                    hubId = centerId,
                    fingerprint = primaryFp,
                    version = "test",
                    dns = loopbackDns,
                    pins = setOf(memberFp),
                )
                OkHttpHubConnection(
                    config = HubConnectionConfig(
                        hubId = centerId,
                        fingerprint = primaryFp,
                        token = "jd_primary",
                        endpoints = listOf(Endpoint(primaryUrl, "name")),
                        version = "test",
                        members = listOf(member),
                        center = true,
                        centerHubId = centerId,
                    ),
                    initialNetwork = HubNetwork("wifi", available = true, transport = HubNetworkTransport.Wifi),
                    http = http,
                    dispatcher = Dispatchers.IO,
                    recheckMillis = 80L,
                ).use { conn ->
                    withTimeout(10_000L) {
                        conn.state.first { it == ConnectionState.Online }
                    }
                    assertEquals(memberUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
                    assertTrue(conn.onMember())

                    // Primary recovers and responds faster than member -> connection promotes back to primary.
                    primaryDispatcher.reachable = true
                    withTimeout(10_000L) {
                        conn.route.first { it?.endpoint?.url?.trimEnd('/') == primaryUrl }
                    }
                    assertFalse(conn.onMember())
                }
            }
        }
    }

    @Test fun reverseProxiedViaMemberWithSelfSignedFpInHelloMeshReconnectsAndPinsDirectPort() = runBlocking {
        val primaryCert = heldCert("center.example.com")
        val proxyMemberCert = heldCert("proxy-member.example.com")
        val memberDirectCert = heldCert("member-direct.example.com")
        val wrongDirectCert = heldCert("member-direct.example.com")
        val primaryFp = spkiFingerprint(primaryCert.certificate)
        val memberDirectFp = spkiFingerprint(memberDirectCert.certificate)
        val systemTrust = { HandshakeCertificates.Builder().addTrustedCertificate(proxyMemberCert.certificate).build().trustManager }
        val centerId = "center-mixed-member"
        val memberId = "member-mixed"

        // Start a direct-TLS server with the member's real self-signed cert, plus a reverse-proxy server with CA cert.
        startTlsServer(memberDirectCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse().setBody(
                    """{"ok":true,"hub_id":"$memberId","hub_name":"Mixed Member","tls_port":18662,"center":{"hub_id":"$centerId"}}""",
                )
                "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"$centerId","hub_name":"Office","client_id":"c-direct","features":[]}""")
                else -> MockResponse().setResponseCode(404)
            }
        }).use { directServer ->
            val directMemberUrl = "https://member-direct.example.com:${directServer.port}"
            val proxyDispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                    "/api/v1/health" -> MockResponse().setBody(
                        """{"ok":true,"hub_id":"$memberId","hub_name":"Mixed Member","center":{"hub_id":"$centerId"}}""",
                    )
                    "/api/v1/auth/tokens" -> MockResponse().setBody("""{"id":"dev_mixed","token":"jd_mixed","role":"full"}""")
                    "/api/v1/ws" -> wsHelloResponse(
                        """{"type":"hello","hub_id":"$centerId","hub_name":"Office","client_id":"c-proxy","features":[],"mesh":{"hubs":[{"hub_id":"$centerId","name":"Office","online":true,"self":true,"center":true},{"hub_id":"$memberId","name":"Mixed Member","online":true,"center":false,"fp":"$memberDirectFp","tls_port":${directServer.port},"endpoints":["$directMemberUrl"]}]}}""",
                    )
                    "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                    else -> MockResponse().setResponseCode(404)
                }
            }

            startTlsServer(proxyMemberCert, proxyDispatcher).use { proxyServer ->
                val proxyMemberUrl = "https://proxy-member.example.com:${proxyServer.port}"
                val req = HubPairingLink.parse(
                    "persona://pair?url=https://127.0.0.1:1&token=jp_mixed&hub=$centerId&fp=$primaryFp&tls=18662" +
                        "&via=$proxyMemberUrl",
                )
                val paired = HubPairingClient(
                    expectedHubId = req.hub,
                    fingerprint = req.fp,
                    addresses = HubPairingClient.addresses(req),
                    version = "test",
                    systemTrust = systemTrust,
                    dns = loopbackDns,
                    viaCandidates = HubPairingClient.viaCandidates(req),
                    centerGraceMillis = 200L,
                ).use { it.pair(req.token, "Pixel") {} }

                val savedMember = requireNotNull(paired.mesh).single { it.hubId == memberId }
                // hello.mesh recorded the member's self-signed fp AND merged both direct + proxied endpoints.
                assertEquals(memberDirectFp, savedMember.fp)
                assertEquals(setOf(tlsKey("proxy-member.example.com", proxyServer.port)), paired.systemOrigins)

                // (a1) Cold start when only the reverse-proxied member URL is reachable: syncPins & probe exempt systemOrigins.
                val proxyOnlyMember = HubMember(
                    hubId = savedMember.hubId,
                    fingerprint = savedMember.fp,
                    token = null,
                    endpoints = listOf(Endpoint(proxyMemberUrl, "name")),
                    center = false,
                )
                OkHttpHubConnection(
                    config = HubConnectionConfig(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        token = paired.token,
                        endpoints = paired.candidates.map { Endpoint(it, endpointKind(it)) },
                        version = "test",
                        systemOrigins = paired.systemOrigins,
                        members = listOf(proxyOnlyMember),
                        center = true,
                        centerHubId = paired.hubId,
                    ),
                    initialNetwork = HubNetwork("cellular", available = true, transport = HubNetworkTransport.Cellular),
                    http = HubHttpClient(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        version = "test",
                        dns = loopbackDns,
                        pins = setOfNotNull(savedMember.fp),
                        systemTrust = systemTrust,
                        systemOrigins = paired.systemOrigins,
                    ),
                    dispatcher = Dispatchers.IO,
                ).use { conn ->
                    withTimeout(10_000L) {
                        conn.state.first { it == ConnectionState.Online }
                    }
                    assertEquals(proxyMemberUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
                }

                // (a2) Direct-TLS port of the same member stays strictly pinned to memberDirectFp (accepts memberDirectCert).
                val directMember = HubMember(
                    hubId = savedMember.hubId,
                    fingerprint = savedMember.fp,
                    token = null,
                    endpoints = listOf(Endpoint(directMemberUrl, "name")),
                    center = false,
                )
                OkHttpHubConnection(
                    config = HubConnectionConfig(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        token = paired.token,
                        endpoints = paired.candidates.map { Endpoint(it, endpointKind(it)) },
                        version = "test",
                        systemOrigins = paired.systemOrigins,
                        members = listOf(directMember),
                        center = true,
                        centerHubId = paired.hubId,
                    ),
                    initialNetwork = HubNetwork("cellular", available = true, transport = HubNetworkTransport.Cellular),
                    http = HubHttpClient(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        version = "test",
                        dns = loopbackDns,
                        pins = setOfNotNull(savedMember.fp),
                        systemTrust = systemTrust,
                        systemOrigins = paired.systemOrigins,
                    ),
                    dispatcher = Dispatchers.IO,
                ).use { conn ->
                    withTimeout(10_000L) {
                        conn.state.first { it == ConnectionState.Online }
                    }
                    assertEquals(directMemberUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
                }

                // (a3) Direct-TLS port presenting a wrong cert (even if CA-trusted) is still rejected with CertificateMismatch.
                startTlsServer(wrongDirectCert, object : Dispatcher() {
                    override fun dispatch(request: RecordedRequest): MockResponse =
                        MockResponse().setBody("""{"ok":true,"hub_id":"$memberId","center":{"hub_id":"$centerId"}}""")
                }).use { rogueDirectServer ->
                    val rogueDirectUrl = "https://member-direct.example.com:${rogueDirectServer.port}"
                    val trustWrongCa = {
                        HandshakeCertificates.Builder()
                            .addTrustedCertificate(proxyMemberCert.certificate)
                            .addTrustedCertificate(wrongDirectCert.certificate)
                            .build().trustManager
                    }
                    val rogueMember = HubMember(
                        hubId = savedMember.hubId,
                        fingerprint = savedMember.fp,
                        token = null,
                        endpoints = listOf(Endpoint(rogueDirectUrl, "name")),
                        center = false,
                    )
                    val http = HubHttpClient(
                        hubId = paired.hubId,
                        fingerprint = paired.fingerprint,
                        version = "test",
                        dns = loopbackDns,
                        pins = setOfNotNull(savedMember.fp),
                        systemTrust = trustWrongCa,
                        systemOrigins = paired.systemOrigins,
                    )
                    OkHttpHubConnection(
                        config = HubConnectionConfig(
                            hubId = paired.hubId,
                            fingerprint = paired.fingerprint,
                            token = paired.token,
                            endpoints = listOf(Endpoint("https://127.0.0.1:1", "ipv4")),
                            version = "test",
                            systemOrigins = paired.systemOrigins,
                            members = listOf(rogueMember),
                            center = true,
                            centerHubId = paired.hubId,
                        ),
                        initialNetwork = HubNetwork("cellular", available = true, transport = HubNetworkTransport.Cellular),
                        http = http,
                        dispatcher = Dispatchers.IO,
                    ).use { conn ->
                        val failure = withTimeout(10_000L) {
                            conn.failure.first { it != null }
                        }
                        assertEquals(HubError.CertificateMismatch, failure!!.kind)
                        assertEquals(0, rogueDirectServer.requestCount)
                    }
                }
            }
        }
    }

    @Test fun proxiedPrimaryWithFingerprintAndMeshMembersConnectsThroughPrimaryProxy() = runBlocking {
        val primarySelfCert = heldCert("center.example.com")
        val primaryProxyCert = heldCert("proxy-center.example.com")
        val memberCert = heldCert("member.example.com")
        val primaryFp = spkiFingerprint(primarySelfCert.certificate)
        val memberFp = spkiFingerprint(memberCert.certificate)
        val systemTrust = { HandshakeCertificates.Builder().addTrustedCertificate(primaryProxyCert.certificate).build().trustManager }
        val centerId = "center-proxied-group"
        val memberId = "member-offline"

        startTlsServer(primaryProxyCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"$centerId","hub_name":"Proxied Center"}""")
                "/api/v1/ws" -> wsHelloResponse("""{"type":"hello","hub_id":"$centerId","hub_name":"Proxied Center","client_id":"c1","features":[]}""")
                else -> MockResponse().setResponseCode(404)
            }
        }).use { proxyCenterServer ->
            val proxyCenterUrl = "https://proxy-center.example.com:${proxyCenterServer.port}"
            val systemOrigins = setOf(tlsKey("proxy-center.example.com", proxyCenterServer.port))
            val offlineMember = HubMember(
                hubId = memberId,
                fingerprint = memberFp,
                token = null,
                endpoints = listOf(Endpoint("https://member.example.com:1", "name")),
                center = false,
            )
            OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = centerId,
                    fingerprint = primaryFp,
                    token = "jd_center",
                    endpoints = listOf(Endpoint(proxyCenterUrl, "name")),
                    version = "test",
                    systemOrigins = systemOrigins,
                    members = listOf(offlineMember),
                    center = true,
                    centerHubId = centerId,
                ),
                initialNetwork = HubNetwork("wifi", available = true, transport = HubNetworkTransport.Wifi),
                http = HubHttpClient(
                    hubId = centerId,
                    fingerprint = primaryFp,
                    version = "test",
                    dns = loopbackDns,
                    pins = setOf(memberFp),
                    systemTrust = systemTrust,
                    systemOrigins = systemOrigins,
                ),
                dispatcher = Dispatchers.IO,
            ).use { conn ->
                withTimeout(10_000L) {
                    conn.state.first { it == ConnectionState.Online }
                }
                assertEquals(proxyCenterUrl, conn.route.value?.endpoint?.url?.trimEnd('/'))
            }
        }
    }

    @Test fun systemTrustedPrimaryWithMemberPinsRejectsReplayedMemberSelfSignedCert() = runBlocking {
        val memberCert = heldCert("member.example.com")
        val memberFp = spkiFingerprint(memberCert.certificate)
        val unrelatedCa = { HandshakeCertificates.Builder().addTrustedCertificate(heldCert("public.ca").certificate).build().trustManager }
        val centerId = "center-no-fp"
        val tokenCalls = AtomicInteger(0)

        // Attacker replays member's self-signed cert on the primary hub's HTTPS hostname while primary has fingerprint == null
        // (systemTrusted == true) and via_fp populated pins with memberFp.
        startTlsServer(memberCert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.path!!.startsWith("/api/v1/auth/tokens")) tokenCalls.incrementAndGet()
                return MockResponse().setBody("""{"ok":true,"hub_id":"$centerId"}""")
            }
        }).use { mitmPrimaryServer ->
            val primaryUrl = "https://center.example.com:${mitmPrimaryServer.port}"
            HubPairingClient(
                expectedHubId = centerId,
                fingerprint = null, // systemTrusted == true
                addresses = listOf(primaryUrl),
                version = "test",
                systemTrust = unrelatedCa,
                dns = loopbackDns,
                viaCandidates = listOf(PairingViaCandidate("https://member.example.com:1", memberFp)),
                centerGraceMillis = 100L,
            ).use { client ->
                val error = runCatching { client.pair("jp_secret", "Pixel") {} }.exceptionOrNull() as? HubFailure
                assertNotNull(error)
                assertEquals(HubError.CertificateMismatch, error!!.kind)
            }
            assertEquals(0, tokenCalls.get())
            assertEquals(0, mitmPrimaryServer.requestCount)
        }
    }

    @Test fun legacyLinkWithoutHubIgnoresViaAndKeepsLegacyBehavior() = runBlocking {
        val cert = heldCert("legacy.example.com")
        val fp = spkiFingerprint(cert.certificate)
        startTlsServer(cert, object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.path!!.substringBefore('?')) {
                "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"legacy-1"}""")
                "/api/v1/auth/tokens" -> MockResponse().setBody("""{"id":"dev_leg","token":"jd_leg","role":"full"}""")
                "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                "/api/v1/ws" -> error("Legacy pairing without hub must not require WS hello verification")
                else -> MockResponse().setResponseCode(404)
            }
        }).use { server ->
            val primaryUrl = "https://legacy.example.com:${server.port}"
            val req = PairingRequest(
                url = primaryUrl,
                token = "jp_legacy",
                hub = null,
                fp = fp,
                via = listOf("https://member.example.com:18662"),
            )
            assertTrue(HubPairingClient.viaCandidates(req).isEmpty())
            HubPairingClient(
                expectedHubId = req.hub,
                fingerprint = req.fp,
                addresses = HubPairingClient.addresses(req),
                version = "test",
                dns = loopbackDns,
                viaCandidates = HubPairingClient.viaCandidates(req),
            ).use { client ->
                val paired = client.pair(req.token, "Pixel") {}
                assertEquals("legacy-1", paired.hubId)
                assertEquals("jd_leg", paired.token)
                assertNull(paired.memberRoute)
                assertNull(paired.mesh)
            }
        }
    }
}
