package persona.core.hub

import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.security.MessageDigest
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.api.AppUpdateLookup
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCompat

class HubClientAdmissionTest {
    private fun sha256Hex(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    @Test
    fun wsRejectionPreservesAppTooOldStopsAutoReconnectAndKeepsApkRecoveryWorking() = runBlocking {
        val apkBytes = "mock-android-apk-bytes".toByteArray()
        val apkSha = sha256Hex(apkBytes)
        val wsRequests = CopyOnWriteArrayList<RecordedRequest>()
        val httpRequests = CopyOnWriteArrayList<RecordedRequest>()
        val onReadyCalls = AtomicInteger(0)

        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        httpRequests += request
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":3}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        wsRequests += request
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send(
                                    """{"type":"hello","server_version":"0.18.0","build":180,"protocol":1,"min_client_protocol":3,"min_app_build":0}""",
                                )
                                webSocket.send("""{"type":"error","code":"app_too_old","error":"Update your Android app"}""")
                                webSocket.close(1008, "app_too_old")
                            }
                        })
                    }
                    if (path.startsWith("/api/v1/app/android/latest")) {
                        httpRequests += request
                        return MockResponse().setBody(
                            """{"version_code":200,"version_name":"0.18.0","sha256":"$apkSha","download_url":"/api/v1/app/android/apk?sha256=$apkSha","notes":"Protocol 3 release"}""",
                        )
                    }
                    if (path.startsWith("/api/v1/app/android/apk")) {
                        httpRequests += request
                        return MockResponse().setBody(okio.Buffer().write(apkBytes))
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val base = server.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-1",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(base, "lan")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-1", available = true),
                onReady = { onReadyCalls.incrementAndGet() },
            )
            try {
                withTimeout(5_000) {
                    connection.compatibility.first { it == HubCompat.AppTooOld }
                }
                // Wait briefly and simulate a network change: must NOT auto-reconnect after app_too_old.
                delay(300)
                connection.updateNetwork(HubNetwork("wifi-2", available = true))
                delay(300)

                assertEquals(1, wsRequests.size)
                assertEquals(0, onReadyCalls.get())
                assertEquals(ConnectionState.AppTooOld, connection.state.value)
                assertNotEquals(ConnectionState.Connecting, connection.state.value)
                assertNotEquals(ConnectionState.Online, connection.state.value)
                assertNotEquals(ConnectionState.CertificateMismatch, connection.state.value)
                assertEquals(HubCompat.AppTooOld, connection.compatibility.value)
                assertEquals(3, connection.lastHello?.minClientProtocol)

                // Losing network switches to WaitingForNetwork; regaining network restores AppTooOld without WS reconnect.
                connection.updateNetwork(HubNetwork("offline-1", available = false))
                assertEquals(ConnectionState.WaitingForNetwork, connection.state.value)
                connection.updateNetwork(HubNetwork("cellular-1", available = true))
                delay(200)
                assertEquals(ConnectionState.AppTooOld, connection.state.value)
                assertEquals(1, wsRequests.size)

                // Verify WS upgrade & HTTP requests carried PR 04 protocol declaration headers.
                val wsReq = wsRequests.single()
                assertEquals("2", wsReq.getHeader(HubCompat.ClientProtocolHeader))
                assertEquals("1", wsReq.getHeader(HubCompat.MinHubProtocolHeader))
                assertEquals("170", wsReq.getHeader(HubCompat.AppBuildHeader))
                val healthReq = httpRequests.first { it.path?.startsWith("/api/v1/health") == true }
                assertEquals("2", healthReq.getHeader(HubCompat.ClientProtocolHeader))
                assertEquals("1", healthReq.getHeader(HubCompat.MinHubProtocolHeader))
                assertEquals("170", healthReq.getHeader(HubCompat.AppBuildHeader))

                // Verify APK recovery channel remains reachable after WS app_too_old disconnect.
                val pairingClient = HubPairingClient(connection)
                val lookup = pairingClient.lookupUpdate("dev-token")
                assertTrue(lookup is AppUpdateLookup.Published)
                val update = (lookup as AppUpdateLookup.Published).update!!
                assertEquals(200L, update.versionCode)
                assertEquals("0.18.0", update.versionName)
                val downloaded = ByteArrayOutputStream()
                pairingClient.download("dev-token", update, downloaded)
                assertArrayEquals(apkBytes, downloaded.toByteArray())
            } finally {
                connection.close()
            }
        }
    }

    @Test
    fun wsRejectionWithHubTooOldPersistsAndStopsReconnecting() = runBlocking {
        val wsCount = AtomicInteger(0)
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-old"}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        wsCount.incrementAndGet()
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","server_version":"0.10.0","build":10,"protocol":0,"min_client_protocol":0,"min_app_build":0}""")
                                webSocket.send("""{"type":"error","code":"hub_too_old","error":"Hub is too old"}""")
                                webSocket.close(1008, "hub_too_old")
                            }
                        })
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val base = server.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-old",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(base, "lan")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-1", available = true),
            )
            try {
                withTimeout(5_000) {
                    connection.compatibility.first { it == HubCompat.HubTooOld }
                }
                delay(300)
                assertEquals(1, wsCount.get())
                assertEquals(HubCompat.HubTooOld, connection.compatibility.value)
                assertEquals(ConnectionState.HubTooOld, connection.state.value)
                assertNotEquals(ConnectionState.Connecting, connection.state.value)
                assertNotEquals(ConnectionState.Online, connection.state.value)
            } finally {
                connection.close()
            }
        }
    }

    @Test
    fun http409AppTooOldAndHubTooOldRecordIncompatibilityAndStopConnection() = runBlocking {
        MockWebServer().use { server ->
            var codeToReturn = "app_too_old"
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1"}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","hub_id":"hub-1","client_id":"c1","server_version":"0.17.0","protocol":1,"features":[]}""")
                            }
                        })
                    }
                    if (path.startsWith("/api/v1/machines")) {
                        return MockResponse().setResponseCode(409)
                            .setBody("""{"code":"$codeToReturn","error":"Incompatible client"}""")
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val base = server.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-1",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(base, "lan")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-1", available = true),
            )
            try {
                withTimeout(5_000) { connection.state.first { it == ConnectionState.Online } }
                val failure = try {
                    connection.request("/api/v1/machines")
                    fail("Expected 409 app_too_old")
                    error("unreachable")
                } catch (e: HubFailure) {
                    e
                }
                assertEquals(HubError.Incompatible, failure.kind)
                assertEquals(409, failure.status)
                assertEquals("app_too_old", failure.code)
                assertFalse(failure.retryable)
                assertEquals(HubCompat.AppTooOld, connection.compatibility.value)
                assertEquals(ConnectionState.AppTooOld, connection.state.value)
                assertNotEquals(ConnectionState.Connecting, connection.state.value)
                assertNotEquals(ConnectionState.Online, connection.state.value)

                // Explicit reconnect clears state and allows testing hub_too_old too.
                codeToReturn = "hub_too_old"
                connection.reconnect()
                withTimeout(5_000) { connection.state.first { it == ConnectionState.Online } }
                val hubOldFailure = try {
                    connection.request("/api/v1/machines")
                    fail("Expected 409 hub_too_old")
                    error("unreachable")
                } catch (e: HubFailure) {
                    e
                }
                assertEquals(HubError.Incompatible, hubOldFailure.kind)
                assertEquals("hub_too_old", hubOldFailure.code)
                assertFalse(hubOldFailure.retryable)
                assertEquals(HubCompat.HubTooOld, connection.compatibility.value)
                assertEquals(ConnectionState.HubTooOld, connection.state.value)
                assertNotEquals(ConnectionState.Connecting, connection.state.value)
            } finally {
                connection.close()
            }
        }
    }

    @Test
    fun networkSwitchAfterAppTooOldClearsRecoveryTargetAndReroutesApkDownload() = runBlocking {
        val apkBytes = "rerouted-apk-after-network-switch".toByteArray()
        val apkSha = sha256Hex(apkBytes)
        val wsCount = AtomicInteger(0)
        val newServerHealthCount = AtomicInteger(0)
        val newServerApkCount = AtomicInteger(0)
        val newServerHealthy = AtomicBoolean(false)

        val oldServer = MockWebServer()
        val newServer = MockWebServer()
        try {
            oldServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        wsCount.incrementAndGet()
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","server_version":"0.18.0","build":180,"protocol":1,"min_client_protocol":2,"min_app_build":0}""")
                                webSocket.send("""{"type":"error","code":"app_too_old","error":"Update your Android app"}""")
                                webSocket.close(1008, "app_too_old")
                            }
                        })
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            newServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        newServerHealthCount.incrementAndGet()
                        return if (newServerHealthy.get()) {
                            MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                        } else {
                            MockResponse().setResponseCode(503)
                        }
                    }
                    if (path.startsWith("/api/v1/app/android/latest")) {
                        return MockResponse().setBody(
                            """{"version_code":201,"version_name":"0.18.1","sha256":"$apkSha","download_url":"/api/v1/app/android/apk?sha256=$apkSha"}""",
                        )
                    }
                    if (path.startsWith("/api/v1/app/android/apk")) {
                        newServerApkCount.incrementAndGet()
                        return MockResponse().setBody(okio.Buffer().write(apkBytes))
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            oldServer.start(InetAddress.getLoopbackAddress(), 0)
            newServer.start(InetAddress.getLoopbackAddress(), 0)
            val oldBase = oldServer.url("/").toString().trimEnd('/')
            val newBase = newServer.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-1",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(oldBase, "lan"), Endpoint(newBase, "name")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-home", available = true),
            )
            try {
                withTimeout(5_000) { connection.state.first { it == ConnectionState.AppTooOld } }
                assertEquals(HubCompat.AppTooOld, connection.compatibility.value)
                assertEquals(1, wsCount.get())

                // Simulate leaving LAN Wi-Fi onto cellular: old LAN route dies and public route becomes reachable.
                oldServer.shutdown()
                newServerHealthy.set(true)
                connection.updateNetwork(HubNetwork("cellular-5g", available = true))
                delay(250)

                // Must remain stopped in AppTooOld without re-opening WS, while APK escape hatch re-selects newServer.
                assertEquals(1, wsCount.get())
                assertEquals(ConnectionState.AppTooOld, connection.state.value)
                val pairingClient = HubPairingClient(connection)
                val lookup = pairingClient.lookupUpdate("dev-token")
                assertTrue(lookup is AppUpdateLookup.Published)
                val update = (lookup as AppUpdateLookup.Published).update!!
                assertEquals(201L, update.versionCode)
                val downloaded = ByteArrayOutputStream()
                pairingClient.download("dev-token", update, downloaded)
                assertArrayEquals(apkBytes, downloaded.toByteArray())
                assertTrue(newServerHealthCount.get() >= 1)
                assertEquals(1, newServerApkCount.get())
            } finally {
                connection.close()
            }
        } finally {
            try { oldServer.shutdown() } catch (_: Exception) {}
            try { newServer.shutdown() } catch (_: Exception) {}
        }
    }

    @Test
    fun recoveryRequestTransportFailureClearsStaleTargetWhileHttp409KeepsTarget() = runBlocking {
        val apkBytes = "rerouted-after-transport-failure".toByteArray()
        val apkSha = sha256Hex(apkBytes)
        val newServerHealthy = AtomicBoolean(false)
        val oldHealthCalls = AtomicInteger(0)

        val oldServer = MockWebServer()
        val newServer = MockWebServer()
        try {
            oldServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        oldHealthCalls.incrementAndGet()
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","server_version":"0.18.0","build":180,"protocol":1,"min_client_protocol":2,"min_app_build":0}""")
                                webSocket.send("""{"type":"error","code":"app_too_old","error":"Update your Android app"}""")
                                webSocket.close(1008, "app_too_old")
                            }
                        })
                    }
                    if (path.startsWith("/api/v1/app/android/latest")) {
                        return MockResponse().setResponseCode(409)
                            .setBody("""{"code":"app_too_old","error":"Update required"}""")
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            newServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        return if (newServerHealthy.get()) {
                            MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                        } else {
                            MockResponse().setResponseCode(503)
                        }
                    }
                    if (path.startsWith("/api/v1/app/android/latest")) {
                        return MockResponse().setBody(
                            """{"version_code":202,"version_name":"0.18.2","sha256":"$apkSha","download_url":"/api/v1/app/android/apk?sha256=$apkSha"}""",
                        )
                    }
                    if (path.startsWith("/api/v1/app/android/apk")) {
                        return MockResponse().setBody(okio.Buffer().write(apkBytes))
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            oldServer.start(InetAddress.getLoopbackAddress(), 0)
            newServer.start(InetAddress.getLoopbackAddress(), 0)
            val oldBase = oldServer.url("/").toString().trimEnd('/')
            val newBase = newServer.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-1",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(oldBase, "lan"), Endpoint(newBase, "name")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-1", available = true),
            )
            try {
                withTimeout(5_000) { connection.state.first { it == ConnectionState.AppTooOld } }
                val healthAfterConnect = oldHealthCalls.get()

                // 1) HTTP 409 must NOT clear recoveryTarget (next recoveryRoute reuses oldServer without re-probing).
                val conflict = try {
                    connection.recoveryRequest("/api/v1/app/android/latest")
                    fail("Expected 409")
                    error("unreachable")
                } catch (e: HubFailure) {
                    e
                }
                assertEquals(409, conflict.status)
                assertEquals(oldBase, connection.recoveryRoute().endpoint.url)
                assertEquals(healthAfterConnect, oldHealthCalls.get())

                // 2) Transport failure on oldServer (without updateNetwork) MUST clear recoveryTarget so next call re-selects newServer.
                oldServer.shutdown()
                newServerHealthy.set(true)
                val transportError = try {
                    connection.recoveryRequest("/api/v1/app/android/latest")
                    fail("Expected transport failure on closed route")
                    error("unreachable")
                } catch (e: HubFailure) {
                    e
                }
                assertNull(transportError.status)

                val pairingClient = HubPairingClient(connection)
                val lookup = pairingClient.lookupUpdate("dev-token")
                assertTrue(lookup is AppUpdateLookup.Published)
                val update = (lookup as AppUpdateLookup.Published).update!!
                assertEquals(202L, update.versionCode)
                val downloaded = ByteArrayOutputStream()
                pairingClient.download("dev-token", update, downloaded)
                assertArrayEquals(apkBytes, downloaded.toByteArray())
            } finally {
                connection.close()
            }
        } finally {
            try { oldServer.shutdown() } catch (_: Exception) {}
            try { newServer.shutdown() } catch (_: Exception) {}
        }
    }

    @Test
    fun updateEndpointsAndUpdateTunnelsClearStaleRecoveryTarget() = runBlocking {
        val apkBytes = "rerouted-after-endpoints-or-tunnels-update".toByteArray()
        val apkSha = sha256Hex(apkBytes)
        val firstHealthCalls = AtomicInteger(0)
        val secondApkCalls = AtomicInteger(0)

        val firstServer = MockWebServer()
        val secondServer = MockWebServer()
        try {
            firstServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        firstHealthCalls.incrementAndGet()
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","server_version":"0.18.0","build":180,"protocol":1,"min_client_protocol":2,"min_app_build":0}""")
                                webSocket.send("""{"type":"error","code":"app_too_old","error":"Update your Android app"}""")
                                webSocket.close(1008, "app_too_old")
                            }
                        })
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            secondServer.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path.startsWith("/api/v1/health")) {
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub-1","protocol":1,"min_client_protocol":2}""")
                    }
                    if (path.startsWith("/api/v1/ws")) {
                        return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","server_version":"0.18.0","build":180,"protocol":1,"min_client_protocol":2,"min_app_build":0}""")
                                webSocket.send("""{"type":"error","code":"app_too_old","error":"Update your Android app"}""")
                                webSocket.close(1008, "app_too_old")
                            }
                        })
                    }
                    if (path.startsWith("/api/v1/app/android/latest")) {
                        return MockResponse().setBody(
                            """{"version_code":203,"version_name":"0.18.3","sha256":"$apkSha","download_url":"/api/v1/app/android/apk?sha256=$apkSha"}""",
                        )
                    }
                    if (path.startsWith("/api/v1/app/android/apk")) {
                        secondApkCalls.incrementAndGet()
                        return MockResponse().setBody(okio.Buffer().write(apkBytes))
                    }
                    return MockResponse().setResponseCode(404)
                }
            }
            firstServer.start(InetAddress.getLoopbackAddress(), 0)
            secondServer.start(InetAddress.getLoopbackAddress(), 0)
            val firstBase = firstServer.url("/").toString().trimEnd('/')
            val secondBase = secondServer.url("/").toString().trimEnd('/')
            val connection = OkHttpHubConnection(
                config = HubConnectionConfig(
                    hubId = "hub-1",
                    fingerprint = null,
                    token = "dev-token",
                    endpoints = listOf(Endpoint(firstBase, "lan")),
                    version = "0.17.0",
                    build = JsonPrimitive(170L),
                ),
                initialNetwork = HubNetwork("wifi-1", available = true),
            )
            try {
                withTimeout(5_000) { connection.state.first { it == ConnectionState.AppTooOld } }
                val healthAfterConnect = firstHealthCalls.get()

                // updateTunnels clears recoveryTarget so recoveryRoute must re-probe instead of returning cached target.
                connection.updateTunnels(
                    listOf(
                        persona.core.hub.tunnel.HubTunnel(
                            hubId = "hub-1",
                            hubAddress = firstBase,
                            proxy = persona.core.contracts.api.LocalProxyRoute(port = 18080, always = false),
                        ),
                    ),
                )
                assertEquals(firstBase, connection.recoveryRoute().endpoint.url)
                assertTrue("Expected recoveryRoute to re-probe after updateTunnels", firstHealthCalls.get() > healthAfterConnect)

                // updateEndpoints clears stale recoveryTarget and routes APK recovery to secondServer.
                firstServer.shutdown()
                connection.updateEndpoints(listOf(Endpoint(secondBase, "name")))
                withTimeout(5_000) { connection.state.first { it == ConnectionState.AppTooOld } }
                val pairingClient = HubPairingClient(connection)
                val lookup = pairingClient.lookupUpdate("dev-token")
                assertTrue(lookup is AppUpdateLookup.Published)
                val update = (lookup as AppUpdateLookup.Published).update!!
                assertEquals(203L, update.versionCode)
                val downloaded = ByteArrayOutputStream()
                pairingClient.download("dev-token", update, downloaded)
                assertArrayEquals(apkBytes, downloaded.toByteArray())
                assertEquals(1, secondApkCalls.get())
            } finally {
                connection.close()
            }
        } finally {
            try { firstServer.shutdown() } catch (_: Exception) {}
            try { secondServer.shutdown() } catch (_: Exception) {}
        }
    }
}
