package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ComputerApp

class HttpMachineComputerTest {
    private fun <T> withHub(block: suspend (MockWebServer, HttpMachineManagement, List<Long?>) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val timeouts = mutableListOf<Long?>()
            val management = HttpMachineManagement { path, method, body, headers, timeout ->
                timeouts += timeout
                val builder = Request.Builder().url(server.url(path)).method(method, body)
                headers.forEach { (k, v) -> builder.header(k, v) }
                http.newCall(builder.build()).execute()
            }
            block(server, management, timeouts)
        }
    }

    @Test fun computerGetPutAndJobActionsDecodeAndCheckErrors() = withHub { server, machines, timeouts ->
        server.enqueue(
            MockResponse().setBody(
                """{"enabled":true,"installed":true,"version":"0.38.0","daemon":true,"accessibility":"granted","screen_recording":"granted","desktop":"active","screen_sharing":true,"backend":"cua","ready":true}"""
            )
        )
        val status = machines.computer("mac/one")
        server.takeRequest().let {
            assertEquals("GET", it.method)
            assertEquals("/api/v1/machines/mac%2Fone/computer", it.path)
        }
        assertTrue(status.enabled)
        assertTrue(status.ready)
        assertEquals("0.38.0", status.version)
        assertTrue(requireNotNull(timeouts[0]) > 30)

        server.enqueue(MockResponse().setBody("""{"enabled":false,"backend":"lcu"}"""))
        val toggled = machines.setComputer("mac", false)
        server.takeRequest().let {
            assertEquals("PUT", it.method)
            assertEquals("/api/v1/machines/mac/computer", it.path)
            assertEquals("""{"enabled":false}""", it.body.readUtf8())
        }
        assertFalse(toggled.enabled)
        assertEquals("lcu", toggled.backend)

        for (action in listOf("install", "grant", "cancel")) {
            server.enqueue(
                MockResponse().setBody("""{"enabled":true,"installed":false,"job":{"kind":"$action","state":"running","step":"Working"}}""")
            )
            val result = machines.computerJob("mac", action)
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/mac/computer/$action", it.path)
                assertEquals("{}", it.body.readUtf8())
            }
            assertEquals(action, result.job?.kind)
            assertEquals("running", result.job?.state)
        }

        // Unsupported action is rejected client-side without hitting the server.
        assertTrue(runCatching { machines.computerJob("mac", "reboot") }.exceptionOrNull() is IllegalArgumentException)

        // 404, 409, and 500 map cleanly to HubFailure with status and message.
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"extension off"}"""))
        val notFound = runCatching { machines.computer("mac") }.exceptionOrNull() as HubFailure
        assertEquals(404, notFound.status)
        assertEquals("extension off", notFound.message)
        server.takeRequest()

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"machine is offline"}"""))
        val conflict = runCatching { machines.computerJob("mac", "install") }.exceptionOrNull() as HubFailure
        assertEquals(409, conflict.status)
        assertEquals("machine is offline", conflict.message)
        server.takeRequest()

        server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":"internal error"}"""))
        val serverErr = runCatching { machines.setComputer("mac", true) }.exceptionOrNull() as HubFailure
        assertEquals(500, serverErr.status)
        assertEquals("internal error", serverErr.message)
    }

    @Test fun computerAppsReadAndRevokeVerifyOwnerAndEncodeBundleIds() = withHub { server, machines, _ ->
        server.enqueue(
            MockResponse()
                .addHeader(HttpMachineManagement.COMPUTER_APPS_OWNER_HEADER, "assistant")
                .setBody(
                    """{"apps":[{"bundle_id":"com.apple.calculator","name":"Calculator","at":"2026-12-14T01:02:00Z"},{"bundle_id":"screen","name":"Whole screen"}],"manager":"assistant"}"""
                )
        )
        val listed = machines.computerApps("mac", expectedManager = "assistant")
        server.takeRequest().let {
            assertEquals("GET", it.method)
            assertEquals("/api/v1/machines/mac/computer/apps?expected_manager=assistant", it.path)
            assertEquals("assistant", it.getHeader(ManagerHeader))
        }
        assertTrue(listed.ownerVerified)
        assertEquals("assistant", listed.manager)
        assertEquals(
            listOf(
                ComputerApp("com.apple.calculator", "Calculator", "2026-12-14T01:02:00Z"),
                ComputerApp("screen", "Whole screen", null),
            ),
            listed.apps,
        )

        // Revoke with special characters in bundle_id uses guarded /revoke/ alias and preserves owner proof.
        val specialId = "name:design / notes + draft%?#"
        server.enqueue(
            MockResponse()
                .addHeader(HttpMachineManagement.COMPUTER_APPS_OWNER_HEADER, "assistant")
                .setBody("""{"apps":[{"bundle_id":"screen","name":"Whole screen"}],"manager":"assistant"}""")
        )
        val afterRevoke = machines.revokeComputerApp("mac", specialId, expectedManager = "assistant")
        server.takeRequest().let {
            assertEquals("DELETE", it.method)
            assertEquals(
                "/api/v1/machines/mac/computer/apps/revoke/name:design%20%2F%20notes%20+%20draft%25%3F%23?expected_manager=assistant",
                it.path,
            )
            assertEquals("assistant", it.getHeader(ManagerHeader))
        }
        assertTrue(afterRevoke.ownerVerified)
        assertEquals(listOf(ComputerApp("screen", "Whole screen", null)), afterRevoke.apps)

        // Legacy server without X-Persona-Computer-Apps-Owner marks ownerVerified = false.
        server.enqueue(MockResponse().setBody("""{"apps":[{"bundle_id":"screen","name":"Whole screen"}],"manager":"assistant"}"""))
        val unverified = machines.computerApps("mac", expectedManager = "assistant")
        assertFalse(unverified.ownerVerified)
        server.takeRequest()

        // Without expectedManager, revoke uses the un-aliased DELETE endpoint and omits X-Persona-Manager.
        server.enqueue(MockResponse().setBody("""{"apps":[]}"""))
        val legacyRevoke = machines.revokeComputerApp("mac", "com.apple.calculator", expectedManager = null)
        server.takeRequest().let {
            assertEquals("DELETE", it.method)
            assertEquals("/api/v1/machines/mac/computer/apps/com.apple.calculator", it.path)
            assertNull(it.getHeader(ManagerHeader))
        }
        assertTrue(legacyRevoke.ownerVerified)
        assertTrue(legacyRevoke.apps.isEmpty())
    }

    @Test fun computerAppsRejectsOwnerMismatchMalformedPayloadsAndHttpErrors() = withHub { server, machines, _ ->
        // Mismatched body manager throws 409 machine_owner_changed.
        server.enqueue(
            MockResponse()
                .addHeader(HttpMachineManagement.COMPUTER_APPS_OWNER_HEADER, "assistant")
                .setBody("""{"apps":[],"manager":"other-manager"}""")
        )
        val ownerMismatch = runCatching { machines.computerApps("mac", "assistant") }.exceptionOrNull() as HubFailure
        assertEquals(409, ownerMismatch.status)
        assertEquals("machine_owner_changed", ownerMismatch.code)
        server.takeRequest()

        // Server-returned 409 machine_owner_changed preserves code.
        server.enqueue(
            MockResponse().setResponseCode(409).setBody("""{"error":"owner changed","code":"machine_owner_changed"}""")
        )
        val conflict = runCatching { machines.revokeComputerApp("mac", "screen", "assistant") }.exceptionOrNull() as HubFailure
        assertEquals(409, conflict.status)
        assertEquals("machine_owner_changed", conflict.code)
        server.takeRequest()

        // 403 and 404 preserve status.
        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"forbidden"}"""))
        assertEquals(403, (runCatching { machines.computerApps("mac", "assistant") }.exceptionOrNull() as HubFailure).status)
        server.takeRequest()

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        assertEquals(404, (runCatching { machines.computerApps("mac", "assistant") }.exceptionOrNull() as HubFailure).status)
        server.takeRequest()

        // Malformed payload throws protocol failure with invalid_computer_apps_response code.
        server.enqueue(MockResponse().setBody("""{"apps":[{"bundle_id":"ok"}]}"""))
        val badItem = runCatching { machines.computerApps("mac", "assistant") }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, badItem.kind)
        assertEquals("invalid_computer_apps_response", badItem.code)
        server.takeRequest()

        server.enqueue(MockResponse().setBody("""{"manager":"assistant"}"""))
        val missingApps = runCatching { machines.computerApps("mac", "assistant") }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, missingApps.kind)
        assertEquals("invalid_computer_apps_response", missingApps.code)
    }
}
