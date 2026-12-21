package persona.core.contracts

import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.CapabilityBudgetClient
import persona.core.contracts.api.CapabilityBudgetSource
import persona.core.contracts.api.CapabilityBudgetUnit
import persona.core.contracts.api.CapabilityLoadingReason
import persona.core.contracts.api.CapabilityLoadingState
import persona.core.contracts.api.CapabilityPin
import persona.core.contracts.api.CapabilityPinMode
import persona.core.contracts.api.CapabilityPinScene
import persona.core.contracts.api.CapabilityPinUpdate
import persona.core.contracts.api.CapabilityRecommendation
import persona.core.contracts.api.CapabilityScene
import persona.core.contracts.api.CapabilitySource
import persona.core.contracts.api.CapabilityUsageKind
import persona.core.contracts.api.CapabilityVisibility
import persona.core.contracts.api.CapabilityWindow
import persona.core.contracts.api.CustomMcpEnvEntry
import persona.core.contracts.api.CustomMcpFormInput
import persona.core.contracts.api.ManagedMcpServer
import persona.core.contracts.api.McpServerEnablement
import persona.core.contracts.api.McpServerSource
import persona.core.contracts.api.McpServerUpdate
import persona.core.contracts.api.McpTransport
import persona.core.contracts.api.ToolSurfaceMode
import persona.core.contracts.api.ToolSurfaceSource
import persona.core.contracts.api.ToolVisibilityPolicies
import persona.core.contracts.api.ToolVisibilityRole
import persona.core.contracts.api.ToolVisibilityRule
import persona.core.contracts.api.applyToolVisibilityToggle
import persona.core.contracts.api.buildCustomMcpServerUpdate
import persona.core.contracts.api.buildPinUpdatePayload
import persona.core.contracts.api.decodeCapabilityPinning
import persona.core.contracts.api.decodeCapabilityUsage
import persona.core.contracts.api.decodeManagedMcpServers
import persona.core.contracts.api.decodeToolSurfaceStatus
import persona.core.contracts.api.decodeToolVisibilityEnvelope
import persona.core.contracts.api.encodeToolVisibilityEnvelope
import persona.core.contracts.api.isValidMcpEnvKey
import persona.core.contracts.api.isValidMcpHttpUrl
import persona.core.contracts.api.isValidMcpServerName
import persona.core.contracts.api.parseMcpArgs

class CapabilitiesManagementContractsTest {
    @Test fun unknownClosedEnumValuesFallbackToUnknown() {
        assertEquals(CapabilityUsageKind.UNKNOWN, CapabilityUsageKind.fromWire("future_kind"))
        assertEquals(CapabilityPinMode.UNKNOWN, CapabilityPinMode.fromWire("future_pin"))
        assertEquals(CapabilityPinScene.UNKNOWN, CapabilityPinScene.fromWire("future_scene"))
        assertEquals(CapabilityPinScene.WILDCARD, CapabilityPinScene.fromWire(null))
        assertEquals(CapabilityPinScene.WILDCARD, CapabilityPinScene.fromWire("*"))
        assertEquals(CapabilityLoadingState.UNKNOWN, CapabilityLoadingState.fromWire("future_state"))
        assertEquals(CapabilityVisibility.UNKNOWN, CapabilityVisibility.fromWire("future_vis"))
        assertEquals(CapabilityRecommendation.UNKNOWN, CapabilityRecommendation.fromWire("future_rec"))
        assertEquals(CapabilityWindow.UNKNOWN, CapabilityWindow.fromWire("90d"))
        assertEquals(CapabilityScene.UNKNOWN, CapabilityScene.fromWire("unknown_scene"))
        assertEquals(CapabilityLoadingReason.UNKNOWN, CapabilityLoadingReason.fromWire("future_reason"))
        assertEquals(CapabilitySource.UNKNOWN, CapabilitySource.fromWire("third_party"))
        assertEquals(CapabilityBudgetSource.UNKNOWN, CapabilityBudgetSource.fromWire("custom"))
        assertEquals(CapabilityBudgetUnit.UNKNOWN, CapabilityBudgetUnit.fromWire("tokens"))
        assertEquals(CapabilityBudgetClient.UNKNOWN, CapabilityBudgetClient.fromWire("other_cli"))
        assertEquals(ToolSurfaceMode.UNKNOWN, ToolSurfaceMode.fromWire("v3"))
        assertEquals(ToolSurfaceSource.UNKNOWN, ToolSurfaceSource.fromWire("env_override"))
        assertEquals(ToolVisibilityRole.UNKNOWN, ToolVisibilityRole.fromWire("guest"))
        assertEquals(McpServerSource.UNKNOWN, McpServerSource.fromWire("builtin"))
        assertEquals(McpTransport.UNKNOWN, McpTransport.fromWire("grpc"))
        assertEquals(McpServerEnablement.UNKNOWN, McpServerEnablement.fromWire("paused"))

        // Kotlinx serialization round-trip with unknown wire string
        assertEquals(
            CapabilityPinMode.UNKNOWN,
            JsonCodec.decodeFromString(CapabilityPinMode.serializer(), "\"future_mode\""),
        )
        assertEquals(
            McpServerEnablement.UNKNOWN,
            JsonCodec.decodeFromString(McpServerEnablement.serializer(), "\"maybe\""),
        )
    }

    @Test fun decodesUsageReportWithBudgetProjectionAndLegacyVisibility() {
        val raw = """
            {
              "window": "7d",
              "start_day": "2026-12-08",
              "end_day": "2026-12-14",
              "scene": "main",
              "loading_scene": "main",
              "eager_context_bytes": 18200,
              "recommended_budget_bytes": 16384,
              "totals": {
                "calls_total": 42,
                "calls_direct": 30,
                "calls_folded": 12,
                "calls_error": 2,
                "fold_rate": 0.285,
                "error_rate": 0.047,
                "avg_duration_ms": 145.5
              },
              "budget_projection": {
                "source": "session",
                "unit": "weighted_bytes",
                "profiles": [
                  {
                    "client": "antigravity",
                    "startup_budget_bytes": 24000,
                    "discovery_budget_bytes": 12000,
                    "eager_context_bytes": 18200,
                    "discovery_spare_bytes": 5800,
                    "last_advertised": {
                      "revision": "rev-9",
                      "used_bytes": 18500,
                      "promoted_count": 3,
                      "remaining_bytes": 5500
                    }
                  },
                  {
                    "client": "new_future_client",
                    "startup_budget_bytes": 16000,
                    "discovery_budget_bytes": 8000,
                    "eager_context_bytes": 14000,
                    "discovery_spare_bytes": 2000
                  }
                ]
              },
              "items": [
                {
                  "name": "todo_list",
                  "kind": "tool",
                  "source": "persona",
                  "calls_total": 25,
                  "calls_direct": 20,
                  "calls_folded": 5,
                  "calls_error": 0,
                  "fold_rate": 0.2,
                  "error_rate": 0.0,
                  "avg_duration_ms": 80.0,
                  "schema_bytes": 1240,
                  "effective_state": "eager",
                  "default_state": "folded",
                  "pin_override": "pinned",
                  "sensitive_locked": false,
                  "recommendation": "none",
                  "loading_reason": "pinned",
                  "visibility": "allowed",
                  "description": "List tasks"
                },
                {
                  "name": "legacy_tool",
                  "kind": "tool",
                  "source": "extension",
                  "calls_total": 10,
                  "calls_direct": 0,
                  "calls_folded": 10,
                  "calls_error": 1,
                  "fold_rate": 1.0,
                  "error_rate": 0.1,
                  "avg_duration_ms": 210.0,
                  "schema_bytes": 960,
                  "effective_state": "folded",
                  "default_state": "folded",
                  "pin_override": "default",
                  "sensitive_locked": true,
                  "recommendation": "pin",
                  "visibility_disabled": true
                }
              ]
            }
        """.trimIndent()
        val usage = decodeCapabilityUsage(JsonCodec.parseToJsonElement(raw).jsonObject)
        assertEquals(CapabilityWindow.DAYS_7, usage.window)
        assertEquals(CapabilityScene.MAIN, usage.scene)
        assertEquals(18200, usage.eagerContextBytes)
        assertEquals(16384, usage.recommendedBudgetBytes)
        assertEquals(42L, usage.totals.callsTotal)
        assertNotNull(usage.budgetProjection)
        assertEquals(CapabilityBudgetSource.SESSION, usage.budgetProjection?.source)
        assertEquals(CapabilityBudgetUnit.WEIGHTED_BYTES, usage.budgetProjection?.unit)
        assertEquals(2, usage.budgetProjection?.profiles?.size)
        assertEquals(CapabilityBudgetClient.ANTIGRAVITY, usage.budgetProjection?.profiles?.get(0)?.client)
        assertEquals(3, usage.budgetProjection?.profiles?.get(0)?.lastAdvertised?.promotedCount)
        assertEquals(CapabilityBudgetClient.UNKNOWN, usage.budgetProjection?.profiles?.get(1)?.client)

        assertEquals(2, usage.items.size)
        val first = usage.items[0]
        assertEquals(CapabilityUsageKind.TOOL, first.kind)
        assertEquals(CapabilitySource.PERSONA, first.source)
        assertEquals(CapabilityLoadingState.EAGER, first.effectiveState)
        assertEquals(CapabilityPinMode.PINNED, first.pinOverride)
        assertEquals(CapabilityLoadingReason.PINNED, first.loadingReason)
        assertEquals(CapabilityVisibility.ALLOWED, first.visibility)

        val second = usage.items[1]
        assertTrue(second.sensitiveLocked)
        assertEquals(CapabilityRecommendation.PIN, second.recommendation)
        assertEquals(CapabilityVisibility.DISABLED, second.visibility)
    }

    @Test fun mcpServerUpdateSerializesStringEnumEnabledAndNullEnvDeletion() {
        val update = McpServerUpdate(
            name = "github-mcp",
            source = McpServerSource.CUSTOM,
            transport = McpTransport.STDIO,
            command = "npx",
            args = listOf("-y", "@modelcontextprotocol/server-github"),
            env = linkedMapOf("OLD_TOKEN" to null, "NEW_TOKEN" to "secret-value"),
            enabled = McpServerEnablement.DISABLED,
            pinMode = CapabilityPinMode.PINNED,
        )
        val json = update.toJson()
        val enabledPrim = json["enabled"] as JsonPrimitive
        assertTrue("enabled must be a JSON string enum, never a boolean", enabledPrim.isString)
        assertEquals("disabled", enabledPrim.contentOrNull)
        assertNull(enabledPrim.booleanOrNull)

        val envObj = json["env"]!!.jsonObject
        assertEquals(JsonNull, envObj["OLD_TOKEN"])
        assertEquals("secret-value", (envObj["NEW_TOKEN"] as JsonPrimitive).contentOrNull)

        val deleteJson = McpServerUpdate(
            name = "github-mcp",
            source = McpServerSource.CUSTOM,
            transport = McpTransport.STDIO,
            enabled = McpServerEnablement.ENABLED,
            delete = true,
        ).toJson()
        assertEquals(setOf("name", "source", "delete"), deleteJson.keys)
    }

    @Test fun buildCustomMcpServerUpdatePreservesSecretsAndClearsOpposingTransportFields() {
        val existing = ManagedMcpServer(
            name = "docs",
            source = McpServerSource.CUSTOM,
            transport = McpTransport.STDIO,
            command = "npx",
            enabled = true,
            pinMode = CapabilityPinMode.DEFAULT,
            envKeys = listOf("API_KEY", "KEEP_ME"),
            hasSecrets = true,
        )
        val editStdio = buildCustomMcpServerUpdate(
            input = CustomMcpFormInput(
                name = "docs",
                transport = McpTransport.STDIO,
                command = "",
                argsText = "",
                enabled = true,
                pinMode = CapabilityPinMode.PINNED,
                envEntries = listOf(CustomMcpEnvEntry("KEEP_ME", ""), CustomMcpEnvEntry("EXTRA", "v2")),
                removedEnvKeys = listOf("API_KEY"),
            ),
            existing = existing,
        )
        assertNull(editStdio.command)
        assertNull(editStdio.enabled)
        assertEquals(mapOf("API_KEY" to null, "EXTRA" to "v2"), editStdio.env)

        val switchedHttp = buildCustomMcpServerUpdate(
            input = CustomMcpFormInput(
                name = "docs",
                transport = McpTransport.HTTP,
                url = "https://mcp.example.com/sse",
                enabled = false,
                pinMode = CapabilityPinMode.FOLDED,
            ),
            existing = existing,
        )
        assertEquals(McpTransport.HTTP, switchedHttp.transport)
        assertEquals("https://mcp.example.com/sse", switchedHttp.url)
        assertEquals("", switchedHttp.command)
        assertEquals(emptyList<String>(), switchedHttp.args)
        assertEquals(mapOf("API_KEY" to null, "KEEP_ME" to null), switchedHttp.env)
        assertEquals(McpServerEnablement.DISABLED, switchedHttp.enabled)
    }

    @Test fun validationHelpersMatchServerContract() {
        assertTrue(isValidMcpServerName("my-server_1.test"))
        assertFalse(isValidMcpServerName(""))
        assertFalse(isValidMcpServerName("persona"))
        assertFalse(isValidMcpServerName(" persona "))
        assertFalse(isValidMcpServerName("persona-desktop"))
        val legacyReserved = "jar" + "vis"
        assertTrue(legacyReserved in ProtocolCompatibility.personaServers)
        for (reserved in ProtocolCompatibility.personaServers) {
            assertFalse("reserved server name '$reserved' must be rejected", isValidMcpServerName(reserved))
            assertFalse("padded reserved server name '$reserved' must be rejected", isValidMcpServerName("  $reserved  "))
        }
        assertTrue(isValidMcpServerName("my-persona-tools"))
        assertTrue(isValidMcpServerName("custom-$legacyReserved-bridge"))
        assertFalse(isValidMcpServerName("bad__name"))
        assertFalse(isValidMcpServerName("."))
        assertFalse(isValidMcpServerName(".."))

        assertTrue(isValidMcpEnvKey("API_TOKEN_1"))
        assertFalse(isValidMcpEnvKey("1BAD"))
        assertFalse(isValidMcpEnvKey("BAD-KEY"))

        assertTrue(isValidMcpHttpUrl("https://mcp.example.com/sse"))
        assertTrue(isValidMcpHttpUrl("http://127.0.0.1:8080/mcp"))
        assertFalse(isValidMcpHttpUrl("https://user:pass@mcp.example.com/sse"))
        assertFalse(isValidMcpHttpUrl("ftp://mcp.example.com"))
        assertFalse(isValidMcpHttpUrl("not a url"))

        assertEquals(listOf("-y", "@scope/pkg"), parseMcpArgs(" -y \n\n  @scope/pkg \r\n"))
    }

    @Test fun buildPinUpdatePayloadClearsWildcardAndSceneOverrides() {
        val overrides = listOf(
            CapabilityPin(CapabilityUsageKind.TOOL, "search", CapabilityPinScene.MAIN, CapabilityPinMode.PINNED),
            CapabilityPin(CapabilityUsageKind.TOOL, "search", CapabilityPinScene.WILDCARD, CapabilityPinMode.FOLDED),
        )
        val clearBoth = buildPinUpdatePayload(
            CapabilityUsageKind.TOOL,
            "search",
            CapabilityScene.MAIN,
            CapabilityPinMode.DEFAULT,
            overrides,
        )
        assertTrue(clearBoth is CapabilityPinUpdate.Batch)
        val batch = clearBoth as CapabilityPinUpdate.Batch
        assertEquals(2, batch.updates.size)
        assertEquals(CapabilityPinScene.MAIN, batch.updates[0].scene)
        assertEquals(CapabilityPinScene.WILDCARD, batch.updates[1].scene)
        assertEquals(2, clearBoth.toJson()["updates"]!!.jsonArray.size)
    }

    @Test fun toolVisibilityTogglePreservesOtherRolesUnknownRolesAndSessions() {
        val rawSession = buildJsonObject { put("session_id", "s-1") }
        val unknownRole = buildJsonObject { put("denylist", kotlinx.serialization.json.JsonArray(listOf(JsonPrimitive("x")))) }
        val initial = ToolVisibilityPolicies(
            roles = mapOf(
                ToolVisibilityRole.MAIN to ToolVisibilityRule(allowlist = listOf("a", "b"), denylist = emptyList()),
                ToolVisibilityRole.LEADER to ToolVisibilityRule(denylist = listOf("c")),
            ),
            unknownRoles = mapOf("future_role" to unknownRole),
            rawSessions = listOf(rawSession),
        )
        val disabled = applyToolVisibilityToggle(initial, ToolVisibilityRole.MAIN, "a", enabled = false)
        assertEquals(listOf("b"), disabled.roles[ToolVisibilityRole.MAIN]?.allowlist)
        assertEquals(listOf("a"), disabled.roles[ToolVisibilityRole.MAIN]?.denylist)
        assertEquals(listOf("c"), disabled.roles[ToolVisibilityRole.LEADER]?.denylist)
        assertEquals(unknownRole, disabled.unknownRoles["future_role"])
        assertEquals(listOf(rawSession), disabled.rawSessions)

        val roundTripped = decodeToolVisibilityEnvelope(encodeToolVisibilityEnvelope(disabled))
        assertEquals(disabled, roundTripped)
    }

    @Test fun decodesToolSurfacePinningAndManagedMcpServers() {
        val surface = decodeToolSurfaceStatus(
            JsonCodec.parseToJsonElement(
                """{"configured_mode":"compact","effective_mode":"legacy","source":"load_all_tools","includes_directions":true}""",
            ).jsonObject,
        )
        assertEquals(ToolSurfaceMode.COMPACT, surface.configuredMode)
        assertEquals(ToolSurfaceMode.LEGACY, surface.effectiveMode)
        assertEquals(ToolSurfaceSource.LOAD_ALL_TOOLS, surface.source)
        assertTrue(surface.includesDirections)
        assertFalse(surface.isLockedByFile)

        val pinning = decodeCapabilityPinning(
            JsonCodec.parseToJsonElement(
                """{"overrides":[{"kind":"tool","name":"ask_user","scene":"main","mode":"folded"}]}""",
            ).jsonObject,
        )
        assertEquals(1, pinning.overrides.size)
        assertEquals(CapabilityPinScene.MAIN, pinning.overrides[0].scene)

        val servers = decodeManagedMcpServers(
            JsonCodec.parseToJsonElement(
                """{"extensions_available":false,"mcp_servers":[{"name":"fs","source":"custom","transport":"stdio","command":"npx","enabled":true,"pin_mode":"default","pin_override":"pinned","env_keys":["TOKEN"],"has_secrets":true}]}""",
            ).jsonObject,
        )
        assertFalse(servers.extensionsAvailable)
        assertEquals(1, servers.servers.size)
        assertEquals(CapabilityPinMode.PINNED, servers.servers[0].effectivePinMode)
        assertEquals(listOf("TOKEN"), servers.servers[0].envKeys)
    }
}
