package persona.core.hub

import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.take
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.AppLanguage
import persona.core.contracts.ClientLanguage
import persona.core.contracts.Hello
import persona.core.contracts.PersonaSessionFilterEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionsListEvent
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.contracts.api.MachinePersonaSessionFilterScope
import persona.core.contracts.api.MachinePersonaSessionFilterSource
import persona.core.contracts.api.PersonaSessionFilterSignal
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import java.net.InetAddress
import java.security.MessageDigest
import java.util.Base64

class HttpMachinePersonaSessionFilterTest {
    private fun withHub(
        events: kotlinx.coroutines.flow.Flow<ServerEvent> = kotlinx.coroutines.flow.emptyFlow(),
        block: suspend (MockWebServer, HttpMachineManagement) -> Unit,
    ): Unit = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val management = HttpMachineManagement(
                requestWithHeaders = { path, method, body, headers, _ ->
                    val req = Request.Builder().url(server.url(path)).method(method, body).apply {
                        headers.forEach { (k, v) -> header(k, v) }
                    }.build()
                    http.newCall(req).execute()
                },
                events = events,
            )
            block(server, management)
        }
    }

    @Test fun getsAndPutsMachinePersonaSessionFilterWithUrlEncodingAndOptionalCounts() = withHub { server, machines ->
        server.enqueue(MockResponse().setBody("""{"on":true,"source":"machine","hidden_count":3,"total_count":7,"extra":true}"""))
        val loaded = machines.personaSessionFilter("desk/name")
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Machine,
                hiddenCount = 3,
                totalCount = 7,
            ),
            loaded,
        )
        server.takeRequest().let {
            assertEquals("GET", it.method)
            assertEquals("/api/v1/machines/desk%2Fname/persona-session-filter", it.path)
        }

        // Older node omits hidden_count / total_count.
        server.enqueue(MockResponse().setBody("""{"on":true,"source":"default"}"""))
        val withoutCounts = machines.personaSessionFilter("desk/name")
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Default,
                hiddenCount = null,
                totalCount = null,
            ),
            withoutCounts,
        )
        server.takeRequest()

        server.enqueue(MockResponse().setBody("""{"on":false,"source":"machine"}"""))
        val saved = machines.setPersonaSessionFilter("desk/name", on = false)
        assertEquals(
            MachinePersonaSessionFilter(
                on = false,
                scope = MachinePersonaSessionFilterScope.Machine,
                source = MachinePersonaSessionFilterSource.Machine,
            ),
            saved,
        )
        server.takeRequest().let {
            assertEquals("PUT", it.method)
            assertEquals("/api/v1/machines/desk%2Fname/persona-session-filter", it.path)
            assertEquals(false, Json.parseToJsonElement(it.body.readUtf8()).jsonObject["on"]?.jsonPrimitive?.boolean)
        }
    }

    @Test fun fallsBackToLegacyRouteOn404Or405AndDegradesSafelyWhenBothMissing() = withHub { server, machines ->
        // 404 on machine route -> falls back to legacy route with manager query.
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        server.enqueue(MockResponse().setBody("""{"on":true,"configured":true}"""))
        val legacy = machines.personaSessionFilter("desk", manager = "m-work")
        assertEquals(
            MachinePersonaSessionFilter(
                on = true,
                scope = MachinePersonaSessionFilterScope.Hub,
                configured = true,
            ),
            legacy,
        )
        assertEquals("/api/v1/machines/desk/persona-session-filter", server.takeRequest().path)
        assertEquals("/api/v1/machines/persona-session-filter?manager=m-work", server.takeRequest().path)

        // Legacy scope PUT writes directly to the legacy route.
        server.enqueue(MockResponse().setBody("""{"on":false,"configured":true}"""))
        val legacySaved = machines.setPersonaSessionFilter("desk", on = false, scope = MachinePersonaSessionFilterScope.Hub, manager = "m-work")
        assertEquals(false, legacySaved.on)
        assertEquals(MachinePersonaSessionFilterScope.Hub, legacySaved.scope)
        server.takeRequest().let {
            assertEquals("PUT", it.method)
            assertEquals("/api/v1/machines/persona-session-filter?manager=m-work", it.path)
            assertEquals(false, Json.parseToJsonElement(it.body.readUtf8()).jsonObject["on"]?.jsonPrimitive?.boolean)
        }

        // 405 on machine PUT also falls back to legacy PUT.
        server.enqueue(MockResponse().setResponseCode(405))
        server.enqueue(MockResponse().setBody("""{"on":false,"configured":true}"""))
        val fallbackPut = machines.setPersonaSessionFilter("desk", on = false)
        assertEquals(MachinePersonaSessionFilterScope.Hub, fallbackPut.scope)
        assertEquals("/api/v1/machines/desk/persona-session-filter", server.takeRequest().path)
        assertEquals("/api/v1/machines/persona-session-filter", server.takeRequest().path)

        // Both routes 404/405 -> returns null safely.
        server.enqueue(MockResponse().setResponseCode(404))
        server.enqueue(MockResponse().setResponseCode(405))
        assertNull(machines.personaSessionFilter("desk"))
        server.takeRequest()
        server.takeRequest()
    }

    @Test fun surfacesNon404ErrorsAndProtocolFailures() = withHub { server, machines ->
        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"read-only device"}"""))
        val forbidden = runCatching { machines.setPersonaSessionFilter("desk", on = false) }.exceptionOrNull() as HubFailure
        assertEquals(403, forbidden.status)

        server.enqueue(MockResponse().setBody("""{"source":"machine"}"""))
        val protocol = runCatching { machines.personaSessionFilter("desk") }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, protocol.kind)
    }

    @Test fun filtersPushEventsByMachineAndManager() = runBlocking {
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        val management = HttpMachineManagement(
            requestWithHeaders = { _, _, _, _, _ -> error("no HTTP expected") },
            events = events,
        )
        val collected = mutableListOf<PersonaSessionFilterSignal>()
        val job = launch {
            management.personaSessionFilterChanges("mac-1", manager = "m-work").take(4).toList(collected)
        }
        // Wait for collector to subscribe by yielding.
        kotlinx.coroutines.yield()
        events.emit(PersonaSessionFilterEvent(machineId = "mac-other", manager = "m-work")) // ignored
        events.emit(PersonaSessionFilterEvent(machineId = null, manager = "assistant")) // ignored
        events.emit(PersonaSessionFilterEvent(machineId = "mac-1", manager = "m-work")) // 1: FilterChanged
        events.emit(PersonaSessionFilterEvent(machineId = null, manager = "m-work")) // 2: FilterChanged
        events.emit(Hello()) // 3: Reconnected
        events.emit(SessionsListEvent("rev-2")) // 4: SessionsChanged
        job.join()
        assertEquals(
            listOf(
                PersonaSessionFilterSignal.FilterChanged,
                PersonaSessionFilterSignal.FilterChanged,
                PersonaSessionFilterSignal.Reconnected,
                PersonaSessionFilterSignal.SessionsChanged,
            ),
            collected,
        )
    }

    /**
     * G19 verification (#26745 / #26762): HubHttpClient sends Accept-Language matching ClientLanguage.tag on
     * machine persona-session-filter, /api/v1/managers, and /api/v1/extensions, and preserves the server-localized
     * built-in extension names/descriptions and untouched default assistant name verbatim.
     */
    @Test fun sendsAcceptLanguageAndPreservesLocalizedBuiltinNamesAcrossApiCalls() = runBlocking {
        val original = ClientLanguage.current
        val certificate = HeldCertificate.Builder().commonName("example.com").build()
        val tls = HandshakeCertificates.Builder().heldCertificate(certificate).build()
        MockWebServer().use { server ->
            server.useHttps(tls.sslSocketFactory(), false)
            server.start(InetAddress.getLoopbackAddress(), 0)
            val pin = Base64.getUrlEncoder().withoutPadding()
                .encodeToString(MessageDigest.getInstance("SHA-256").digest(certificate.certificate.publicKey.encoded))
            val baseUrl = server.url("/").newBuilder().host(InetAddress.getLoopbackAddress().hostAddress!!).build()
            HubHttpClient("test-hub", pin, "test").use { hubClient ->
                val machines = HttpMachineManagement { path, method, body, _ ->
                    hubClient.client.newCall(Request.Builder().url(baseUrl.hubUrl(path)).method(method, body).build()).execute()
                }
                val managers = HttpHubManagers { path, method, body ->
                    hubClient.client.newCall(Request.Builder().url(baseUrl.hubUrl(path)).method(method, body).build()).execute()
                }
                val extensions = HttpExtensionManagement(
                    request = { path, method, body, _ ->
                        hubClient.client.newCall(Request.Builder().url(baseUrl.hubUrl(path)).method(method, body).build()).execute()
                    },
                    available = flowOf(true),
                    legacy = false,
                )
                try {
                    for (lang in listOf(AppLanguage.En, AppLanguage.ZhHans, AppLanguage.Ja)) {
                        ClientLanguage.current = lang
                        val tag = lang.tag!!
                        server.enqueue(MockResponse().setBody("""{"on":true,"source":"machine","hidden_count":2,"total_count":5}"""))
                        machines.personaSessionFilter("mac-1")
                        assertEquals(tag, server.takeRequest().getHeader("Accept-Language"))

                        val managerName = when (lang) {
                            AppLanguage.En -> "Assistant"
                            AppLanguage.ZhHans -> "小助手"
                            AppLanguage.Ja -> "アシスタント"
                            else -> "Assistant"
                        }
                        server.enqueue(MockResponse().setBody("""{"default":"assistant","managers":[{"id":"assistant","name":"$managerName","builtin":true,"default":true,"online":true}]}"""))
                        val roster = managers.roster()
                        assertEquals(managerName, roster.managers.single().name)
                        assertEquals(tag, server.takeRequest().getHeader("Accept-Language"))

                        val voiceName = when (lang) {
                            AppLanguage.En -> "Real-time voice"
                            AppLanguage.ZhHans -> "实时语音"
                            AppLanguage.Ja -> "リアルタイム音声"
                            else -> "Real-time voice"
                        }
                        server.enqueue(MockResponse().setBody("""{"extensions":[
                            {"id":"voice","name":"$voiceName","kind":"voice","status":"running","source":"builtin","description":"$voiceName desc"},
                            {"id":"imessage","name":"Messages (iMessage)","kind":"connectors","status":"running","source":"builtin"},
                            {"id":"cua","name":"Computer control (Cua)","kind":"computer","status":"running","source":"builtin"},
                            {"id":"ego","name":"Browser (ego lite)","kind":"browser","status":"running","source":"builtin"},
                            {"id":"iphone","name":"iPhone","kind":"iphone","status":"running","source":"builtin"},
                            {"id":"volc","name":"Volcengine Speech","kind":"voice","status":"running","source":"builtin"}
                        ]}"""))
                        val list = extensions.extensions()
                        assertEquals(voiceName, list.first { it.id == "voice" }.name)
                        assertEquals("Messages (iMessage)", list.first { it.id == "imessage" }.name)
                        assertEquals("Computer control (Cua)", list.first { it.id == "cua" }.name)
                        assertEquals("Browser (ego lite)", list.first { it.id == "ego" }.name)
                        assertEquals("iPhone", list.first { it.id == "iphone" }.name)
                        assertEquals("Volcengine Speech", list.first { it.id == "volc" }.name)
                        assertEquals(tag, server.takeRequest().getHeader("Accept-Language"))
                    }
                } finally {
                    ClientLanguage.current = original
                }
            }
        }
    }
}
