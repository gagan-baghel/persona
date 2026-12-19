package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.SpaceCloseErrorKind
import persona.core.contracts.api.SpaceCloseException
import persona.core.contracts.api.SpaceClosePreviewRequest

class HttpSpaceCloseTest {
    private fun withServer(block: suspend (MockWebServer, HttpAgentOperations) -> Unit) = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val api = HttpAgentOperations("hub/scope", server.url("/").toString(), "test-token", OkHttpClient())
            block(server, api)
        }
    }

    @Test fun previewConfirmAndUndoFollowProtocolContract() = withServer { server, api ->
        server.enqueue(
            MockResponse().setBody(
                """{"ready":true,"token":"tok-1","agents":[{"session_id":"s1","title":"Main","outcome":"close"}],"workspace":{"workspace_id":"ws-1","kind":"herdr","action":"close","dirty":2}}""",
            ),
        )
        val preview = api.previewSpaceClose(
            "mac",
            SpaceClosePreviewRequest(sessions = listOf("s1", "s2"), workspaceId = "ws-1", kind = "herdr"),
        )
        assertTrue(preview.ready)
        assertEquals("tok-1", preview.token)
        assertEquals(2, preview.workspace?.dirty)

        val previewReq = server.takeRequest()
        assertEquals("POST", previewReq.method)
        assertEquals("/api/v1/machines/mac/spaces/close", previewReq.path)
        assertEquals("Bearer test-token", previewReq.getHeader("Authorization"))
        val previewBody = JsonCodec.parseToJsonElement(previewReq.body.readUtf8()).jsonObject
        assertEquals("true", previewBody["preview"]?.jsonPrimitive?.content)
        assertEquals(listOf("s1", "s2"), previewBody["sessions"]?.jsonArray?.map { it.jsonPrimitive.content })
        assertEquals("ws-1", previewBody["workspace_id"]?.jsonPrimitive?.content)
        assertEquals("herdr", previewBody["kind"]?.jsonPrimitive?.content)

        server.enqueue(
            MockResponse().setBody(
                """{"agents":[{"session_id":"s1","title":"Main","outcome":"closed","archived":true}],"workspace":{"workspace_id":"ws-1","kind":"herdr","action":"closed"},"undo_token":"undo-1","undo_expires_at":"2026-12-14T10:20:00Z"}""",
            ),
        )
        val done = api.confirmSpaceClose("mac", "tok-1")
        assertEquals("undo-1", done.undoToken)
        assertEquals("closed", done.workspace?.action)
        val confirmReq = server.takeRequest()
        assertEquals("/api/v1/machines/mac/spaces/close", confirmReq.path)
        val confirmBody = JsonCodec.parseToJsonElement(confirmReq.body.readUtf8()).jsonObject
        assertEquals("tok-1", confirmBody["token"]?.jsonPrimitive?.content)
        assertNull(confirmBody["preview"])

        server.enqueue(MockResponse().setBody("""{"restored":["s1"]}"""))
        val undone = api.undoSpaceClose("mac", "undo-1")
        assertEquals(listOf("s1"), undone.restored)
        assertTrue(undone.failed.isEmpty())
        val undoReq = server.takeRequest()
        assertEquals("/api/v1/machines/mac/spaces/close", undoReq.path)
        val undoBody = JsonCodec.parseToJsonElement(undoReq.body.readUtf8()).jsonObject
        assertEquals("undo-1", undoBody["undo_token"]?.jsonPrimitive?.content)
    }

    @Test fun omitsOptionalWorkspaceFieldsWhenAbsent() = withServer { server, api ->
        server.enqueue(MockResponse().setBody("""{"ready":true,"token":"tok-2","agents":[]}"""))
        api.previewSpaceClose("mac", SpaceClosePreviewRequest(sessions = listOf("s1"), workspaceId = null, kind = " "))
        val body = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertFalse("workspace_id" in body)
        assertFalse("kind" in body)
    }

    @Test fun mapsConflictExpiredAndLegacyErrorsPrecisely() = withServer { server, api ->
        val cases = listOf(
            Triple(409, """{"error":"An agent is busy","code":"agent_busy"}""", SpaceCloseErrorKind.AgentBusy),
            Triple(409, """{"error":"Space changed","code":"space_changed"}""", SpaceCloseErrorKind.SpaceChanged),
            Triple(410, """{"error":"Preview expired","code":"preview_expired"}""", SpaceCloseErrorKind.PreviewExpired),
            Triple(410, """{"error":"Undo expired","code":"undo_expired"}""", SpaceCloseErrorKind.UndoExpired),
            Triple(403, """{"error":"Forbidden","code":"forbidden"}""", SpaceCloseErrorKind.Forbidden),
            Triple(404, """{"error":"Not found"}""", SpaceCloseErrorKind.Unsupported),
            Triple(405, "", SpaceCloseErrorKind.Unsupported),
            Triple(501, """{"error":"Not implemented"}""", SpaceCloseErrorKind.Unsupported),
        )
        for ((status, body, expected) in cases) {
            server.enqueue(MockResponse().setResponseCode(status).setBody(body))
            try {
                api.confirmSpaceClose("mac", "tok")
                fail("Expected SpaceCloseException for HTTP $status")
            } catch (error: SpaceCloseException) {
                assertEquals("HTTP $status", expected, error.kind)
                assertEquals(status, error.status)
            }
        }
    }

    @Test fun fullDeviceAccessChecksAuthTokensRole() = withServer { server, api ->
        server.enqueue(MockResponse().setBody("""{"current":"dev-1","tokens":[{"id":"dev-1","role":"full"}]}"""))
        assertTrue(api.fullDeviceAccess("mac"))
        assertEquals("/api/v1/auth/tokens", server.takeRequest().path)

        server.enqueue(MockResponse().setBody("""{"current":"","tokens":[]}"""))
        assertTrue(api.fullDeviceAccess("mac"))

        server.enqueue(MockResponse().setBody("""{"current":"dev-ro","tokens":[{"id":"dev-ro","role":"answer"}]}"""))
        assertFalse(api.fullDeviceAccess("mac"))

        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"Forbidden","code":"forbidden"}"""))
        assertFalse(api.fullDeviceAccess("mac"))
    }
}
