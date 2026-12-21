package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SessionListFilter
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class AgentDefaultsAndHiddenSessionsHubTest {
    @Test
    fun launcherListDecodesDefaultPermissionModeAndMachineDefaultAndHandlesOlderHubs() = runBlocking {
        MockWebServer().use { server ->
            val service = HttpAgentCreationService("hub/pairing", server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(
                MockResponse().setBody(
                    """{
                      "launchers":[
                        {"name":"claude","agent":"claude","default_permission_mode":"auto"},
                        {"name":"codex","agent":"codex"}
                      ],
                      "default":{"provider":"launcher.claude","model":"claude-sonnet-4-6","permission_mode":"acceptEdits"}
                    }""",
                ),
            )
            val modern = service.launcherList("mac")
            assertEquals("auto", modern.launchers.first { it.name == "claude" }.defaultPermissionMode)
            assertNull(modern.launchers.first { it.name == "codex" }.defaultPermissionMode)
            assertEquals("acceptEdits", modern.default?.permissionMode)
            assertEquals("launcher.claude", modern.default?.provider)

            server.enqueue(MockResponse().setBody("""{"launchers":[{"name":"claude","agent":"claude"}]}"""))
            val older = service.launcherList("mac")
            assertNull(older.launchers.single().defaultPermissionMode)
            assertNull(older.default)
        }
    }

    @Test
    fun sessionPageIncludesHiddenFlagOnlyWhenRequested() = runBlocking {
        val paths = mutableListOf<String>()
        val transport = HubChatTransport(send = { path, _, _, _ ->
            paths += path
            Response.Builder()
                .request(Request.Builder().url("http://localhost$path").build())
                .protocol(Protocol.HTTP_1_1)
                .code(200)
                .message("OK")
                .body("""{"revision":"1","sessions":[],"has_more":false,"total":0}""".toResponseBody("application/json".toMediaType()))
                .build()
        })
        transport.sessionPage(SessionListFilter(includeHidden = false))
        transport.sessionPage(SessionListFilter(includeHidden = true))
        assertEquals(2, paths.size)
        assertFalse("include_hidden" in paths[0])
        assertTrue("include_hidden=1" in paths[1])
    }
}
