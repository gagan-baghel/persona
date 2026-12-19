package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.QuietRelayDeliveryResult
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class QuietRelayDeliveryHttpTest {
    @Test fun postsEmptyBodyToEncodedConversationRouteWithManagerAndIgnoresUnknownFields() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .setBody("""{"queued_count":2,"future_field":"keep-forward-compatible"}"""),
            )
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
                .forManager("work")

            val result = api.deliverQuietRelays(SessionKey("box", "conv/1"))

            assertEquals(QuietRelayDeliveryResult.Admitted(2), result)
            val req = server.takeRequest()
            assertEquals("POST", req.method)
            assertEquals("/api/v1/assistant/conversations/conv%2F1/relays/deliver?manager=work", req.path)
            assertEquals("Bearer test-token", req.getHeader("Authorization"))
            assertEquals("work", req.getHeader(ManagerHeader))
            assertEquals("", req.body.readUtf8())
        }
    }

    @Test fun decodesZeroQueuedCountAsNoneWaiting() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"queued_count":0}"""))
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            assertEquals(
                QuietRelayDeliveryResult.NoneWaiting,
                api.deliverQuietRelays(SessionKey("box", "conv-1")),
            )
        }
    }

    @Test fun mapsOlderHub404RouteMissing405And501ToUnsupported() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found\n"))
            server.enqueue(MockResponse().setResponseCode(405).setBody("Method Not Allowed"))
            server.enqueue(MockResponse().setResponseCode(501).setBody("""{"error":"not implemented"}"""))
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            assertEquals(QuietRelayDeliveryResult.Unsupported, api.deliverQuietRelays(SessionKey("box", "conv-1")))
            assertEquals(QuietRelayDeliveryResult.Unsupported, api.deliverQuietRelays(SessionKey("box", "conv-1")))
            assertEquals(QuietRelayDeliveryResult.Unsupported, api.deliverQuietRelays(SessionKey("box", "conv-1")))
        }
    }

    @Test fun maps403ToForbiddenAnd409ToAlreadyDelivering() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(403)
                    .setBody("""{"code":"full_access_required","error":"full access is required to deliver kept relays"}"""),
            )
            server.enqueue(
                MockResponse()
                    .setResponseCode(409)
                    .setBody("""{"code":"conflict","error":"relay delivery is already in flight; retry after it completes"}"""),
            )
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            val forbidden = api.deliverQuietRelays(SessionKey("box", "conv-1"))
            assertTrue(forbidden is QuietRelayDeliveryResult.Forbidden)
            assertEquals("full_access_required", (forbidden as QuietRelayDeliveryResult.Forbidden).code)

            val conflict = api.deliverQuietRelays(SessionKey("box", "conv-1"))
            assertTrue(conflict is QuietRelayDeliveryResult.AlreadyDelivering)
            assertEquals("conflict", (conflict as QuietRelayDeliveryResult.AlreadyDelivering).code)
        }
    }

    @Test fun throwsOnTargetNotFound404ServerErrorsAndInvalidPayloads() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(404)
                    .setBody("""{"code":"not_found","error":"conversation not found"}"""),
            )
            server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":"internal error"}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"queued_count":-1}"""))
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            val notFound = runCatching { api.deliverQuietRelays(SessionKey("box", "missing")) }.exceptionOrNull() as HubFailure
            assertEquals(404, notFound.status)
            assertEquals("not_found", notFound.code)

            val serverErr = runCatching { api.deliverQuietRelays(SessionKey("box", "conv-1")) }.exceptionOrNull() as HubFailure
            assertEquals(500, serverErr.status)

            val missingField = runCatching { api.deliverQuietRelays(SessionKey("box", "conv-1")) }.exceptionOrNull() as HubFailure
            assertEquals(HubError.Protocol, missingField.kind)

            val negative = runCatching { api.deliverQuietRelays(SessionKey("box", "conv-1")) }.exceptionOrNull() as HubFailure
            assertEquals(HubError.Protocol, negative.kind)
        }
    }
}
