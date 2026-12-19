package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.CapabilityBudgetClient
import persona.core.contracts.api.CapabilityForbiddenException
import persona.core.contracts.api.CapabilityPin
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityPinScene
import persona.core.contracts.api.CapabilityPinUpdate
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySensitiveLockedException
import persona.core.contracts.api.CapabilityUnsupportedException
import persona.core.contracts.api.CapabilityUsageKind
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.McpServerEnablement
import persona.core.contracts.api.McpServerSource
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceConflictException
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolVisibilityPolicies
import persona.core.contracts.api.ToolVisibilityRole
import persona.core.contracts.api.ToolVisibilityRule

class HttpAssistantCapabilitiesTest {
    private lateinit var server: MockWebServer

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
    }

    @After fun tearDown() {
        server.shutdown()
    }

    private fun client(manager: String = "work") =
        HttpAssistantManagement(server.url("/").toString(), "tok", OkHttpClient()).forManager(manager)

    @Test fun usageEndpointSendsManagerHeaderAndQueryParamsAndDecodesProjection() = runBlocking {
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "window": "30d",
                  "start_day": "2026-11-15",
                  "end_day": "2026-12-14",
                  "scene": "leader",
                  "loading_scene": "leader",
                  "eager_context_bytes": 9200,
                  "recommended_budget_bytes": 16384,
                  "totals": {"calls_total": 12, "calls_direct": 8, "calls_folded": 4, "calls_error": 0, "fold_rate": 0.33, "error_rate": 0.0, "avg_duration_ms": 50.0},
                  "budget_projection": {
                    "source": "reference",
                    "unit": "weighted_bytes",
                    "profiles": [{"client": "codex", "startup_budget_bytes": 16000, "discovery_budget_bytes": 8000, "eager_context_bytes": 9200, "discovery_spare_bytes": 6800}]
                  },
                  "items": []
                }
                """.trimIndent(),
            ),
        )

        val report = client("work").capabilityUsage(CapabilityWindow.DAYS_30, CapabilityScene.LEADER)
        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/assistant/capabilities/usage", req.requestUrl?.encodedPath)
        assertEquals("30d", req.requestUrl?.queryParameter("window"))
        assertEquals("leader", req.requestUrl?.queryParameter("scene"))
        assertEquals("work", req.getHeader(ManagerHeader))
        assertEquals(9200, report.eagerContextBytes)
        assertEquals(CapabilityBudgetClient.CODEX, report.budgetProjection?.profiles?.single()?.client)
    }

    @Test fun pinningEndpointsHandleSingleResetAndSensitiveLocked422() = runBlocking {
        server.enqueue(MockResponse().setBody("""{"overrides":[{"kind":"tool","name":"search","scene":"main","mode":"pinned"}]}"""))
        server.enqueue(MockResponse().setBody("""{"overrides":[]}"""))
        server.enqueue(
            MockResponse()
                .setResponseCode(422)
                .setBody("""{"error":"high sensitivity tool","code":"sensitive_tool_locked"}"""),
        )

        val api = client("assistant")
        val initial = api.capabilityPinning()
        assertEquals(1, initial.overrides.size)
        val getReq = server.takeRequest()
        assertEquals("/api/v1/assistant/capabilities/pinning", getReq.requestUrl?.encodedPath)
        assertEquals("assistant", getReq.getHeader(ManagerHeader))

        val reset = api.updateCapabilityPinning(CapabilityPinUpdate.ResetAll)
        assertTrue(reset.overrides.isEmpty())
        val putResetReq = server.takeRequest()
        assertEquals("PUT", putResetReq.method)
        assertEquals("assistant", putResetReq.getHeader(ManagerHeader))
        assertEquals("""{"reset_all":true}""", putResetReq.body.readUtf8())

        val error = runCatching {
            api.updateCapabilityPinning(
                CapabilityPinUpdate.Single(
                    CapabilityPin(CapabilityUsageKind.TOOL, "dangerous_exec", CapabilityPinScene.MAIN, CapabilityPinMode.PINNED),
                ),
            )
        }.exceptionOrNull()
        assertTrue("expected CapabilitySensitiveLockedException, got $error", error is CapabilitySensitiveLockedException)
    }

    @Test fun toolVisibilityUsesExactRouteAndEnvelope() = runBlocking {
        server.enqueue(
            MockResponse().setBody(
                """{"tool_visibility":{"roles":{"main":{"denylist":["bash"]}}}}""",
            ),
        )
        server.enqueue(
            MockResponse().setBody(
                """{"tool_visibility":{"roles":{"main":{"denylist":["bash","web"]}}}}""",
            ),
        )

        val api = client("research")
        val current = api.toolVisibility()
        assertEquals(listOf("bash"), current.roles[ToolVisibilityRole.MAIN]?.denylist)
        val getReq = server.takeRequest()
        assertEquals("/api/v1/assistant/tool-visibility", getReq.requestUrl?.encodedPath)
        assertEquals("research", getReq.getHeader(ManagerHeader))

        val updated = api.updateToolVisibility(
            ToolVisibilityPolicies(
                roles = mapOf(ToolVisibilityRole.MAIN to ToolVisibilityRule(denylist = listOf("bash", "web"))),
            ),
        )
        assertEquals(listOf("bash", "web"), updated.roles[ToolVisibilityRole.MAIN]?.denylist)
        val putReq = server.takeRequest()
        assertEquals("PUT", putReq.method)
        assertEquals("/api/v1/assistant/tool-visibility", putReq.requestUrl?.encodedPath)
        assertEquals("research", putReq.getHeader(ManagerHeader))
        val bodyObj = JsonCodec.parseToJsonElement(putReq.body.readUtf8()).jsonObject
        assertNotNull(bodyObj["tool_visibility"])
    }

    @Test fun toolSurfaceSendsExpectedModeAndMaps409Conflict() = runBlocking {
        server.enqueue(
            MockResponse().setBody(
                """{"configured_mode":"legacy","effective_mode":"legacy","source":"default","includes_directions":true}""",
            ),
        )
        server.enqueue(
            MockResponse()
                .setResponseCode(409)
                .setBody("""{"error":"changed elsewhere","code":"tool_surface_changed"}"""),
        )

        val api = client("work")
        val status = api.toolSurface()
        assertEquals(ToolSurfaceMode.LEGACY, status.configuredMode)
        val getReq = server.takeRequest()
        assertEquals("/api/v1/assistant/capabilities/tool-surface", getReq.requestUrl?.encodedPath)
        assertEquals("work", getReq.getHeader(ManagerHeader))

        val err = runCatching {
            api.updateToolSurface(ToolSurfaceMode.COMPACT, ToolSurfaceMode.LEGACY)
        }.exceptionOrNull()
        assertTrue(err is ToolSurfaceConflictException)
        assertEquals(ToolSurfaceConflictException.CODE_CHANGED, (err as ToolSurfaceConflictException).code)
        assertFalse(err.isFileOverride)

        val putReq = server.takeRequest()
        assertEquals("PUT", putReq.method)
        assertEquals("work", putReq.getHeader(ManagerHeader))
        val body = JsonCodec.parseToJsonElement(putReq.body.readUtf8()).jsonObject
        assertEquals("compact", (body["mode"] as JsonPrimitive).contentOrNull)
        assertEquals("legacy", (body["expected_mode"] as JsonPrimitive).contentOrNull)
    }

    @Test fun managedMcpServersSendsStringEnabledEnumAndNullEnvDeletion() = runBlocking {
        server.enqueue(
            MockResponse().setBody(
                """{"mcp_servers":[{"name":"fs","source":"custom","transport":"stdio","command":"npx","enabled":true,"pin_mode":"default","env_keys":["API_KEY"],"has_secrets":true}],"extensions_available":true}""",
            ),
        )
        server.enqueue(
            MockResponse().setBody(
                """{"mcp_servers":[{"name":"fs","source":"custom","transport":"stdio","command":"npx","enabled":false,"pin_mode":"pinned","env_keys":["NEW_KEY"],"has_secrets":true}],"extensions_available":true}""",
            ),
        )

        val api = client("ops")
        val list = api.managedMcpServers()
        assertEquals(1, list.servers.size)
        val getReq = server.takeRequest()
        assertEquals("/api/v1/assistant/capabilities/mcp-servers", getReq.requestUrl?.encodedPath)
        assertEquals("ops", getReq.getHeader(ManagerHeader))

        val updated = api.updateManagedMcpServer(
            McpServerUpdate(
                name = "fs",
                source = McpServerSource.CUSTOM,
                transport = McpTransport.STDIO,
                env = linkedMapOf("API_KEY" to null, "NEW_KEY" to "fresh-secret"),
                enabled = McpServerEnablement.DISABLED,
                pinMode = CapabilityPinMode.PINNED,
            ),
        )
        assertFalse(updated.servers.single().enabled)

        val putReq = server.takeRequest()
        assertEquals("PUT", putReq.method)
        assertEquals("ops", putReq.getHeader(ManagerHeader))
        val body = JsonCodec.parseToJsonElement(putReq.body.readUtf8()).jsonObject
        val enabledField = body["enabled"] as JsonPrimitive
        assertTrue("enabled must be encoded as string enum", enabledField.isString)
        assertEquals("disabled", enabledField.contentOrNull)
        val envObj = body["env"]!!.jsonObject
        assertEquals(JsonNull, envObj["API_KEY"])
        assertEquals("fresh-secret", (envObj["NEW_KEY"] as JsonPrimitive).contentOrNull)
    }

    @Test fun legacyHub404And501DegradeToUnsupportedAnd403MapsToForbidden() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        server.enqueue(MockResponse().setResponseCode(501).setBody("""{"error":"not implemented"}"""))
        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"owner only","code":"forbidden"}"""))

        val api = client("assistant")
        assertTrue(runCatching { api.capabilityUsage() }.exceptionOrNull() is CapabilityUnsupportedException)
        assertTrue(runCatching { api.managedMcpServers() }.exceptionOrNull() is CapabilityUnsupportedException)
        assertTrue(runCatching { api.toolSurface() }.exceptionOrNull() is CapabilityForbiddenException)
    }
}
