package persona.core.hub

import java.net.InetAddress
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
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

class HubWebViewAuthTest {
    @Test
    fun mintsDedicatedWebTokenViaShortLivedPairCodeCachesAndReplacesOnRefresh() = runBlocking {
        val pairCalls = AtomicInteger(0)
        val tokenCalls = AtomicInteger(0)
        val seenReplaces = mutableListOf<String?>()
        val seenPairAuth = mutableListOf<String?>()

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    return when (request.path) {
                        "/api/v1/auth/pair-codes" -> {
                            assertEquals("Bearer jd_durable_device", request.getHeader("Authorization"))
                            val n = pairCalls.incrementAndGet()
                            MockResponse().setBody("""{"token":"jp_once_$n","expires_at":"2026-12-15T12:00:00Z"}""")
                        }
                        "/api/v1/auth/tokens" -> {
                            seenPairAuth += request.getHeader("Authorization")
                            val obj = JsonCodec.parseToJsonElement(request.body.readUtf8()).jsonObject
                            assertEquals("web", obj["kind"]?.jsonPrimitive?.contentOrNull)
                            seenReplaces += obj["replaces"]?.jsonPrimitive?.contentOrNull
                            val n = tokenCalls.incrementAndGet()
                            MockResponse().setBody("""{"id":"dev_web_$n","token":"jd_web_$n","role":"full"}""")
                        }
                        else -> MockResponse().setResponseCode(404)
                    }
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val auth = HubWebViewAuth(
                postPairCode = { body ->
                    val req = Request.Builder()
                        .url("$baseUrl/api/v1/auth/pair-codes")
                        .header("Authorization", "Bearer jd_durable_device")
                        .post(body)
                        .build()
                    client.newCall(req).execute()
                },
                exchangePairCode = { base, pairToken, body ->
                    val req = Request.Builder()
                        .url("$base/api/v1/auth/tokens")
                        .header("Authorization", "Bearer $pairToken")
                        .post(body)
                        .build()
                    client.newCall(req).execute()
                },
            )

            val first = auth.prepareSession(baseUrl, "jd_durable_device")
            assertNotNull(first)
            assertTrue(first!!.isDedicatedWebToken)
            assertEquals("jd_web_1", first.token)
            assertEquals("dev_web_1", first.tokenId)
            assertFalse(first.toString().contains("jd_web_1"))
            assertEquals(1, pairCalls.get())
            assertEquals(1, tokenCalls.get())
            assertEquals(listOf("Bearer jp_once_1"), seenPairAuth)
            assertEquals(listOf<String?>(null), seenReplaces)

            // Cached reuse avoids redundant pair-code / device-token creation.
            val reused = auth.prepareSession(baseUrl, "jd_durable_device")
            assertEquals(first, reused)
            assertEquals(1, pairCalls.get())
            assertEquals(1, tokenCalls.get())

            // Forced refresh (reconnect) mints a new web credential and replaces the previous web token id.
            val refreshed = auth.prepareSession(baseUrl, "jd_durable_device", forceRefresh = true)
            assertNotNull(refreshed)
            assertEquals("jd_web_2", refreshed!!.token)
            assertEquals("dev_web_2", refreshed.tokenId)
            assertEquals(listOf("Bearer jp_once_1", "Bearer jp_once_2"), seenPairAuth)
            assertEquals(listOf(null, "dev_web_1"), seenReplaces)
        }
    }

    @Test
    fun olderOrNoDatabaseHubFallsBackCleanlyWithoutPuttingTokenInUrls() = runBlocking {
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse = MockResponse().setResponseCode(503)
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val auth = HubWebViewAuth(
                postPairCode = { body ->
                    client.newCall(Request.Builder().url("$baseUrl/api/v1/auth/pair-codes").post(body).build()).execute()
                },
                exchangePairCode = { _, _, _ -> error("should not exchange when pair-codes returns 503") },
            )

            val fallback = auth.prepareSession(baseUrl, "jd_legacy_device")
            assertNotNull(fallback)
            assertFalse(fallback!!.isDedicatedWebToken)
            assertEquals("jd_legacy_device", fallback.token)
            assertNull(fallback.tokenId)
        }
    }

    @Test
    fun transient500DoesNotPoisonCacheAndNextCallMintsDedicatedWebToken() = runBlocking {
        val pairCalls = AtomicInteger(0)
        val tokenCalls = AtomicInteger(0)

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    return when (request.path) {
                        "/api/v1/auth/pair-codes" -> {
                            val n = pairCalls.incrementAndGet()
                            if (n == 1) {
                                MockResponse().setResponseCode(500).setBody("""{"error":"temporary"}""")
                            } else {
                                MockResponse().setBody("""{"token":"jp_recovered_$n","expires_at":"2026-12-15T12:00:00Z"}""")
                            }
                        }
                        "/api/v1/auth/tokens" -> {
                            val n = tokenCalls.incrementAndGet()
                            MockResponse().setBody("""{"id":"dev_web_rec_$n","token":"jd_web_rec_$n","role":"full"}""")
                        }
                        else -> MockResponse().setResponseCode(404)
                    }
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val auth = HubWebViewAuth(
                postPairCode = { body ->
                    client.newCall(Request.Builder().url("$baseUrl/api/v1/auth/pair-codes").post(body).build()).execute()
                },
                exchangePairCode = { base, pairToken, body ->
                    client.newCall(
                        Request.Builder()
                            .url("$base/api/v1/auth/tokens")
                            .header("Authorization", "Bearer $pairToken")
                            .post(body)
                            .build(),
                    ).execute()
                },
            )

            val first = auth.prepareSession(baseUrl, "jd_durable_device")
            assertNotNull(first)
            assertFalse(first!!.isDedicatedWebToken)
            assertEquals("jd_durable_device", first.token)
            assertNull(first.tokenId)
            assertEquals(1, pairCalls.get())
            assertEquals(0, tokenCalls.get())

            // Next call without forceRefresh must retry minting and succeed with a dedicated web token.
            val recovered = auth.prepareSession(baseUrl, "jd_durable_device")
            assertNotNull(recovered)
            assertTrue(recovered!!.isDedicatedWebToken)
            assertEquals("jd_web_rec_1", recovered.token)
            assertEquals("dev_web_rec_1", recovered.tokenId)
            assertEquals(2, pairCalls.get())
            assertEquals(1, tokenCalls.get())

            // Once dedicated web token is minted, subsequent calls reuse the cache.
            val cached = auth.prepareSession(baseUrl, "jd_durable_device")
            assertEquals(recovered, cached)
            assertEquals(2, pairCalls.get())
            assertEquals(1, tokenCalls.get())
        }
    }

    @Test
    fun rethrowsCancellationExceptionDuringPairCodeAndExchange() = runBlocking {
        val cancelledAtPair = HubWebViewAuth(
            postPairCode = { throw CancellationException("cancelled at pair-codes") },
            exchangePairCode = { _, _, _ -> error("unreachable") },
        )
        var pairCancelled = false
        try {
            cancelledAtPair.prepareSession("https://hub.example.com", "jd_durable_device")
        } catch (_: CancellationException) {
            pairCancelled = true
        }
        assertTrue("CancellationException from postPairCode must be rethrown", pairCancelled)

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse =
                    MockResponse().setBody("""{"token":"jp_once","expires_at":"2026-12-15T12:00:00Z"}""")
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = OkHttpClient()
            val cancelledAtExchange = HubWebViewAuth(
                postPairCode = { body ->
                    client.newCall(Request.Builder().url("$baseUrl/api/v1/auth/pair-codes").post(body).build()).execute()
                },
                exchangePairCode = { _, _, _ -> throw CancellationException("cancelled at tokens") },
            )
            var exchangeCancelled = false
            try {
                cancelledAtExchange.prepareSession(baseUrl, "jd_durable_device")
            } catch (_: CancellationException) {
                exchangeCancelled = true
            }
            assertTrue("CancellationException from exchangePairCode must be rethrown", exchangeCancelled)
        }
    }

    @Test
    fun bootstrapHtmlSeedsCanonicalAndLegacyStorageKeysAndEscapesScriptClosers() {
        val session = HubWebViewAuth.WebViewAuthSession(
            token = "jd_web_safe</script><img src=x>",
            tokenId = "dev_web_9",
            isDedicatedWebToken = true,
        )
        val html = HubWebViewAuth.buildBootstrapHtml(
            targetUrl = "https://hub.example.com/screen/mac-1#name=Studio+Mac&embed=1",
            session = session,
        )
        assertTrue(html.contains("""localStorage.setItem("persona.token","""))
        assertTrue(html.contains("""localStorage.setItem("jarvis.token","""))
        assertTrue(html.contains("""localStorage.setItem("persona.tokenId","dev_web_9")"""))
        assertTrue(html.contains("""localStorage.setItem("jarvis.tokenId","dev_web_9")"""))
        assertTrue(html.contains("""window.location.replace("https://hub.example.com/screen/mac-1#name=Studio+Mac\u0026embed=1")"""))
        // Must never contain an unescaped </script> inside the JSON literal.
        assertEquals(1, Regex("</script>").findAll(html).count())
        assertTrue(html.contains("""\u003c/script\u003e"""))
    }
}
