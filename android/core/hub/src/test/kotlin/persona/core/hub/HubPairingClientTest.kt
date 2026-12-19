package persona.core.hub

import persona.core.contracts.Endpoint
import persona.core.contracts.api.*
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.security.MessageDigest
import java.util.Base64
import kotlinx.coroutines.runBlocking
import okhttp3.Dns
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.*
import org.junit.Test

class HubPairingClientTest {
    @Test fun singleHubLinkFallsBackToAnAlternateAndNeverSendsCredentialsToAMismatchedHub() = runBlocking {
        val certificate = HeldCertificate.Builder().build()
        MockWebServer().use { server ->
            val loopback = InetAddress.getLoopbackAddress()
            server.useHttps(HandshakeCertificates.Builder().heldCertificate(certificate).build().sslSocketFactory(), false)
            server.start(loopback, 0)
            val primary = "https://primary.example.com:${server.port}/primary"
            val alternate = "https://alternate.example.com:${server.port}/alternate"
            val lan = "http://studio.local:18660"
            val pin = spkiFingerprint(certificate.certificate)
            val request = HubPairingLink.parse("persona://pair?url=$primary&token=jp_fixture&hub=test-hub&fp=$pin&alt=$alternate&alt=$lan")
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                    "/primary/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"other-hub"}""")
                    "/alternate/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                    "/alternate/api/v1/auth/tokens" -> MockResponse().setBody("""{"id":"dev_fixture","token":"jd_fixture"}""")
                    "/alternate/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                    else -> MockResponse().setResponseCode(404)
                }
            }
            val addresses = HubPairingClient.addresses(request)
            val dns = object : Dns {
                override fun lookup(hostname: String) = listOf(loopback)
            }
            HubPairingClient(request.hub, request.fp, addresses, "test", dns = dns).use { client ->
                val paired = client.pair(request.token, "Phone") {}
                assertEquals(alternate, paired.address)
                assertEquals(listOf(primary, alternate, "$lan/"), paired.candidates)
            }
            val requests = List(server.requestCount) { server.takeRequest() }
            assertEquals(listOf("/primary/api/v1/health"), requests.filter { it.path!!.startsWith("/primary/") }.map { it.path })
            assertTrue(requests.filter { it.path!!.endsWith("/health") }.all { it.getHeader("Authorization") == null })
            assertEquals("/alternate/api/v1/auth/tokens", requests.single { it.getHeader("Authorization") == "Bearer jp_fixture" }.path)

            val count = server.requestCount
            val wrongPin = spkiFingerprint(HeldCertificate.Builder().build().certificate)
            HubPairingClient(request.hub, wrongPin, addresses.take(2), "test", dns = dns).use { client ->
                val failure = runCatching { client.pair(request.token, "Phone") {} }.exceptionOrNull() as HubFailure
                assertEquals(HubError.CertificateMismatch, failure.kind)
            }
            assertEquals(count, server.requestCount)
        }
    }

    @Test fun cleartextMdnsAlternateCannotResolveToAnUnauthorizedPeer() = runBlocking<Unit> {
        MockWebServer().use { server ->
            val loopback = InetAddress.getLoopbackAddress()
            server.start(loopback, 0)
            val target = Endpoint("http://studio.local:${server.port}")
            val disallowed = listOf(loopback, InetAddress.getByName("192.0.2.1"),
                InetAddress.getByAddress(byteArrayOf(169.toByte(), 254.toByte(), 1, 2)))
            val dns = object : Dns {
                override fun lookup(hostname: String) = disallowed
            }
            HubHttpClient("test-hub", null, "test", dns = dns).use { client ->
                val failure = runCatching { client.health(target) }.exceptionOrNull() as HubFailure
                assertEquals(HubError.TlsRequired, failure.kind)
            }
            assertEquals(0, server.requestCount)
        }
    }

    @Test fun passwordCredentialReusesIssuedDeviceWithoutAnotherExchange() = runBlocking {
        MockWebServer().use { server ->
            server.start(InetAddress.getLoopbackAddress(), 0)
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                    "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                    "/api/v1/machines" -> {
                        assertEquals("Bearer jd_password-device", request.getHeader("Authorization"))
                        MockResponse().setBody("""{"machines":[]}""")
                    }
                    "/api/v1/auth/tokens" -> error("Password login must reuse the credential already issued")
                    else -> MockResponse().setResponseCode(404)
                }
            }
            HubPairingClient("test-hub", null, listOf(server.url("/").toString()), "test").use { client ->
                val paired = client.pair("jd_password-device", "Phone", "dev_password-device") {}
                assertEquals("jd_password-device", paired.token)
                assertEquals("dev_password-device", paired.deviceId)
                assertEquals("test-hub", paired.hubId)
            }
        }
    }

    @Test fun pairingSendsReplacesResolvedFromVerifiedHubId() = runBlocking {
        MockWebServer().use { server ->
            server.start(InetAddress.getLoopbackAddress(), 0)
            var exchangeBody = ""
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                    "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                    "/api/v1/auth/tokens" -> {
                        exchangeBody = request.body.readUtf8()
                        MockResponse().setBody("""{"id":"dev_new","token":"jd_new"}""")
                    }
                    "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                    else -> MockResponse().setResponseCode(404)
                }
            }
            HubPairingClient(null, null, listOf(server.url("/").toString()), "test").use { client ->
                val paired = client.pair("jp_code", "Phone", replaces = { hubId ->
                    if (hubId == "test-hub") "dev_old" else null
                }) {}
                assertEquals("dev_new", paired.deviceId)
                assertTrue(exchangeBody.contains(""""replaces":"dev_old""""))
            }
        }
    }

    @Test fun pinnedPairingExchangesCredentialsAndDownloadsVerifiedApk() = runBlocking {
        val certificate = HeldCertificate.Builder().commonName("example.com").build()
        val fingerprint = Base64.getUrlEncoder().withoutPadding().encodeToString(
            MessageDigest.getInstance("SHA-256").digest(certificate.certificate.publicKey.encoded))
        val apk = "test apk".toByteArray()
        val checksum = MessageDigest.getInstance("SHA-256").digest(apk).joinToString("") { "%02x".format(it) }
        var published = true
        MockWebServer().use { server ->
            server.useHttps(HandshakeCertificates.Builder().heldCertificate(certificate).build().sslSocketFactory(), false)
            server.start(InetAddress.getLoopbackAddress(), 0)
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = when (request.path) {
                    "/api/v1/health" -> {
                        assertNull(request.getHeader("Authorization"))
                        MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                    }
                    "/api/v1/auth/tokens" -> {
                        assertEquals("Bearer pairing-code", (request.getHeader("Authorization")).zhAny())
                        assertTrue(request.body.readUtf8().contains("phone"))
                        MockResponse().setBody("""{"id":"device-id","token":"device-token"}""")
                    }
                    "/api/v1/machines" -> {
                        assertEquals("Bearer device-token", (request.getHeader("Authorization")).zhAny())
                        MockResponse().setBody("""{"machines":[]}""")
                    }
                    "/api/v1/app/android/latest" -> if (!published) MockResponse().setResponseCode(404) else MockResponse().setBody(
                        """{"version_code":2,"version_name":"test","sha256":"$checksum","download_url":"/api/v1/app/android/apk?sha256=$checksum","package_name":"app.example","certificate_sha256":"${"c".repeat(64)}"}""")
                    "/api/v1/app/android/apk?sha256=$checksum" -> {
                        assertEquals("Bearer device-token", (request.getHeader("Authorization")).zhAny())
                        MockResponse().setBody(String(apk))
                    }
                    else -> MockResponse().setResponseCode(404)
                }
            }
            val address = server.url("/").toString()
            val stages = mutableListOf<PairingStage>()
            HubPairingClient("test-hub", fingerprint, listOf(address), "test").use { client ->
                val paired = client.pair("pairing-code", "Test device") { stages += it.stage }
                assertEquals("device-token", (paired.token).zhAny())
                assertEquals("device-id", (paired.deviceId).zhAny())
                assertEquals("test-hub", (paired.hubId).zhAny())
                assertTrue(stages.indexOf(PairingStage.VerifyIdentity) < stages.indexOf(PairingStage.ExchangeCredentials))
                assertTrue(client.diagnostics(paired.token, paired.deviceId).candidates.any { it.result.zh() == "已通过身份校验" })
                val update = requireNotNull(client.checkUpdate(paired.token))
                assertEquals("app.example", update.packageName)
                assertEquals("c".repeat(64), update.certificateSha256)
                val destination = ByteArrayOutputStream()
                client.download(paired.token, update, destination)
                assertArrayEquals(apk, destination.toByteArray())
                try {
                    client.download(paired.token, update.copy(sha256 = "0".repeat(64)), ByteArrayOutputStream())
                    fail("Checksum mismatch must fail")
                } catch (error: HubFailure) {
                    assertEquals("apk_checksum_mismatch", error.code)
                    assertFalse(error.retryable)
                }
                try {
                    client.download(paired.token, update.copy(downloadUrl = "https://example.com/apk"), ByteArrayOutputStream())
                    fail("Cross-origin download must fail")
                } catch (_: IllegalArgumentException) { }
                published = false
                assertEquals(AppUpdateLookup.NotPublished, client.lookupUpdate(paired.token))
            }
            val requestsBeforeMismatch = server.requestCount
            HubPairingClient("test-hub", "A".repeat(43), listOf(address), "test").use { client ->
                try { client.pair("pairing-code", "Test device") {}; fail("Invalid pin must fail") }
                catch (error: HubFailure) { assertEquals(HubError.CertificateMismatch, error.kind) }
            }
            assertEquals(requestsBeforeMismatch, server.requestCount)
        }
    }

    @Test fun legacyFallbackOnlyAcceptsMissingExchangeEndpointAndBlocksPublicPlaintext() = runBlocking {
        MockWebServer().use { server ->
            server.start(InetAddress.getLoopbackAddress(), 0)
            var exchangeStatus = 404
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest) = when (request.path) {
                    "/api/v1/health" -> MockResponse().setBody("""{"ok":true}""")
                    "/api/v1/auth/tokens" -> MockResponse().setResponseCode(exchangeStatus)
                    "/api/v1/machines" -> MockResponse().setBody("""{"machines":[]}""")
                    else -> MockResponse().setResponseCode(404)
                }
            }
            HubPairingClient(null, null, listOf(server.url("/").toString()), "test").use { client ->
                val paired = client.pair("legacy-token", "Test device") {}
                assertEquals("legacy-token", (paired.token).zhAny())
                assertTrue(paired.hubId.startsWith("legacy-"))
                exchangeStatus = 401
                try { client.pair("expired-code", "Test device") {}; fail("Expired codes must fail") }
                catch (error: HubFailure) { assertEquals(HubError.PairingExpired, error.kind) }
            }
        }
        HubPairingClient(null, null, listOf("http://192.0.2.1/"), "test").use { client ->
            try { client.pair("must-not-leak", "Test device") {}; fail("Public HTTP must fail") }
            catch (error: HubFailure) { assertEquals(HubError.TlsRequired, error.kind) }
        }
    }
}
