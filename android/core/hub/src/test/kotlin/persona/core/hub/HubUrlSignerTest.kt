package persona.core.hub

import java.net.InetAddress
import java.time.Instant
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec

class HubUrlSignerTest {
    private val sampleSig = "v1.eyJwIjoiL2FwaS92MSJ9.c2FtcGxlLW1hYy12YWx1ZQ"

    @Test
    fun signsUrlsWithSubPathPrefixCachesUntilHalfTtlAndRefreshesWhenFresh() = runBlocking {
        val requests = ConcurrentLinkedQueue<RecordedRequest>()
        val now = AtomicLong(1_700_000_000_000L)
        val expIso = Instant.ofEpochMilli(now.get() + 300_000L).toString()

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    requests += request
                    val body = request.body.readUtf8()
                    val urls = (JsonCodec.parseToJsonElement(body).jsonObject["urls"] as JsonArray)
                        .mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
                    val signed = urls.map { path ->
                        val sep = if ('?' in path) '&' else '?'
                        "$path${sep}sig=$sampleSig"
                    }
                    val json = """{"urls":[${signed.joinToString(",") { "\"$it\"" }}],"expires_at":"$expIso"}"""
                    return MockResponse().setBody(json)
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/persona").toString().trimEnd('/')
            val client = OkHttpClient()
            var token = "jd_sample_token"
            val signer = HubUrlSigner(
                features = { setOf(URL_SIGN_FEATURE) },
                activeBaseUrl = { baseUrl },
                credentialScope = { token },
                postSign = { path, body ->
                    val req = Request.Builder()
                        .url("$baseUrl$path")
                        .header("Authorization", "Bearer $token")
                        .post(body)
                        .build()
                    client.newCall(req).execute()
                },
                clockMillis = { now.get() },
            )

            assertTrue(signer.isAdvertised())
            val target = "/api/v1/machines/m1/file/download?path=report.pdf"
            val first = signer.sign(target) as SignedUrlResult.Signed
            assertEquals("$baseUrl$target&sig=$sampleSig", first.url)
            assertEquals("$target&sig=$sampleSig", first.apiPath)
            assertFalse(first.url.contains("jd_sample_token"))
            assertEquals(1, requests.size)
            assertEquals("/persona/api/v1/auth/url-sign", requests.peek()!!.path)
            assertEquals("Bearer jd_sample_token", requests.peek()!!.getHeader("Authorization"))

            // Warm cache hit before half-TTL (150 s).
            assertEquals(first.url, signer.peekSignedUrl(target))
            val second = signer.sign("$baseUrl$target") as SignedUrlResult.Signed
            assertEquals(first.url, second.url)
            assertEquals(1, requests.size)

            // Past half-TTL triggers a fresh sign call.
            now.addAndGet(151_000L)
            assertNull(signer.peekSignedUrl(target))
            val refreshed = signer.sign(target) as SignedUrlResult.Signed
            assertEquals(first.url, refreshed.url)
            assertEquals(2, requests.size)

            // fresh=true always bypasses the cache.
            val forced = signer.sign(target, fresh = true) as SignedUrlResult.Signed
            assertEquals(first.url, forced.url)
            assertEquals(3, requests.size)

            // Credential change invalidates the cache.
            token = "jd_rotated_token"
            assertNull(signer.peekSignedUrl(target))
            signer.sign(target)
            assertEquals(4, requests.size)
        }
    }

    @Test
    fun olderHubWithoutUrlSignFeatureOrReturning404ReturnsUnsupportedWithoutTokenFallback() = runBlocking {
        var calls = 0
        val noFeatureSigner = HubUrlSigner(
            features = { setOf("file_edit") },
            activeBaseUrl = { "https://hub.example.com" },
            credentialScope = { "jd_older" },
            postSign = { _, _ ->
                calls++
                error("must not call url-sign when hub features omit url_sign")
            },
        )
        assertFalse(noFeatureSigner.isAdvertised())
        assertEquals(SignedUrlResult.Unsupported, noFeatureSigner.sign("/api/v1/remote-image?url=https%3A%2F%2Fexample.com%2Fa.png"))
        assertNull(noFeatureSigner.signOrNull("/api/v1/remote-image?url=https%3A%2F%2Fexample.com%2Fa.png"))
        assertEquals(0, calls)

        // Unknown features (empty before hello) tries once, caches 404 as unsupported, never appends token.
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = MockResponse().setResponseCode(404)
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val probeSigner = HubUrlSigner(
                features = { emptySet() },
                activeBaseUrl = { baseUrl },
                credentialScope = { "jd_older" },
                postSign = { path, body ->
                    calls++
                    client.newCall(Request.Builder().url("$baseUrl$path").post(body).build()).execute()
                },
            )
            assertEquals(SignedUrlResult.Unsupported, probeSigner.sign("/api/v1/sessions/s1/image?name=a.png"))
            assertEquals(1, calls)
            // Subsequent call remembers unsupported for this hub+credential.
            assertEquals(SignedUrlResult.Unsupported, probeSigner.sign("/api/v1/sessions/s1/image?name=b.png"))
            assertEquals(1, calls)
        }
    }

    @Test
    fun batchSigningSplitsForbiddenTargetsAndRejectsUnsafeInputs() = runBlocking {
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val body = request.body.readUtf8()
                    val urls = (JsonCodec.parseToJsonElement(body).jsonObject["urls"] as JsonArray)
                        .mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
                    if (urls.any { "forbidden" in it }) {
                        return MockResponse().setResponseCode(403).setBody("""{"error":"forbidden"}""")
                    }
                    val signed = urls.map { "$it&sig=$sampleSig" }
                    return MockResponse().setBody("""{"urls":[${signed.joinToString(",") { "\"$it\"" }}]}""")
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val signer = HubUrlSigner(
                features = { setOf(URL_SIGN_FEATURE) },
                activeBaseUrl = { baseUrl },
                credentialScope = { "jd_scoped" },
                postSign = { path, body ->
                    client.newCall(Request.Builder().url("$baseUrl$path").post(body).build()).execute()
                },
            )

            val okPath = "/api/v1/sessions/s1/image?name=a.png"
            val deniedPath = "/api/v1/sessions/s1/image?name=forbidden.png"
            val crossOrigin = "https://evil.example.com/api/v1/sessions/s1/image?name=a.png"
            val out = signer.signBatch(listOf(okPath, deniedPath, crossOrigin))
            assertTrue(out[okPath] is SignedUrlResult.Signed)
            assertEquals(SignedUrlResult.InvalidTarget, out[deniedPath])
            assertEquals(SignedUrlResult.InvalidTarget, out[crossOrigin])
        }

        // Single-item retry loop short-circuits remaining targets to Unsupported once 404/405/501 is seen.
        var retryCalls = 0
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    retryCalls++
                    return if (retryCalls == 1) {
                        // First batch call returns 400 so signBatch falls back to per-item retries.
                        MockResponse().setResponseCode(400).setBody("""{"error":"bad batch"}""")
                    } else {
                        // First single-item retry discovers 404 (unsupported); remaining items must short-circuit.
                        MockResponse().setResponseCode(404)
                    }
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val signer = HubUrlSigner(
                features = { setOf(URL_SIGN_FEATURE) },
                activeBaseUrl = { baseUrl },
                credentialScope = { "jd_batch_404" },
                postSign = { path, body ->
                    client.newCall(Request.Builder().url("$baseUrl$path").post(body).build()).execute()
                },
            )
            val targets = listOf(
                "/api/v1/sessions/s1/image?name=1.png",
                "/api/v1/sessions/s1/image?name=2.png",
                "/api/v1/sessions/s1/image?name=3.png",
            )
            val out = signer.signBatch(targets)
            assertEquals(2, retryCalls)
            for (t in targets) {
                assertEquals(SignedUrlResult.Unsupported, out[t])
            }
        }

        // Input validation & stripping of existing token/sig.
        assertEquals(
            "/api/v1/machines/m1/file/download?path=a.pdf",
            HubUrlSigner.normalizeApiPath(
                "https://hub.example.com/persona/api/v1/machines/m1/file/download?path=a.pdf&token=jd_old&SIG=v1.a.b",
                "https://hub.example.com/persona",
            ),
        )
        val rejected = listOf(
            "/api/v1/auth/url-sign",
            "/api/v1/auth/tokens",
            "/api/v1/admin/status",
            "/api/v1/machines/../auth/tokens",
            "/api/v1/machines/m1%2f..%2fauth",
            "/api/v1/machines/m1/file?path=a#frag",
            "https://evil.example.com/api/v1/machines/m1/file",
            "https://user:pass@hub.example.com/api/v1/machines/m1/file",
            "//evil.example.com/api/v1/machines/m1/file",
            "/file?machine=m1&path=a",
        )
        for (bad in rejected) {
            assertNull("Must reject $bad", HubUrlSigner.normalizeApiPath(bad, "https://hub.example.com"))
        }
    }

    @Test
    fun websocketSigningPinsSameOriginAndRefusesTlsDowngrade() = runBlocking {
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val body = request.body.readUtf8()
                    val urls = (JsonCodec.parseToJsonElement(body).jsonObject["urls"] as JsonArray)
                        .mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
                    val signed = urls.map { "$it&sig=$sampleSig" }
                    return MockResponse().setBody("""{"urls":[${signed.joinToString(",") { "\"$it\"" }}]}""")
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val hostPort = "${server.hostName}:${server.port}"
            val httpsBase = "https://$hostPort"
            val httpBase = "http://$hostPort"
            val client = OkHttpClient()

            val httpsSigner = HubUrlSigner(
                features = { setOf(URL_SIGN_FEATURE) },
                activeBaseUrl = { httpsBase },
                credentialScope = { "jd_ws" },
                postSign = { path, body ->
                    client.newCall(Request.Builder().url("$httpBase$path").post(body).build()).execute()
                },
            )

            val signedWss = httpsSigner.signWebSocketOrNull("wss://$hostPort/api/v1/machines/m1/ports/5900/connect?pair=p1")
            assertNotNull(signedWss)
            assertEquals("wss://$hostPort/api/v1/machines/m1/ports/5900/connect?pair=p1&sig=$sampleSig", signedWss)

            // Refuse ws:// downgrade for an https:// hub and cross-origin sockets.
            assertNull(httpsSigner.signWebSocketOrNull("ws://$hostPort/api/v1/machines/m1/ports/5900/connect?pair=p1"))
            assertNull(httpsSigner.signWebSocketOrNull("wss://evil.example.com/api/v1/machines/m1/ports/5900/connect?pair=p1"))
            assertNull(httpsSigner.signWebSocketOrNull("wss://u:p@$hostPort/api/v1/machines/m1/ports/5900/connect?pair=p1"))
        }
    }
}
