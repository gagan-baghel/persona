package persona.core.contracts

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AgentLauncher
import java.io.File
import java.net.URLClassLoader

/**
 * Contract tests for [DriverDescriptorWire], [BuiltinDrivers], [resolveDriver], [TakeoverCapability],
 * and descriptor-first extensions on [Session] and [AgentLauncher].
 */
class DriverDescriptorTest {
    @Test fun launcherWithoutDriverDecodesAsNilAndPreservesLegacyFields() {
        val oldLauncherWire = """
            {
              "name": "claude",
              "base_url": "",
              "model": "",
              "agent": "claude",
              "prompt_optional": false,
              "run_here": true,
              "permission_modes": ["default","acceptEdits","plan","auto","bypassPermissions"],
              "assistant": true,
              "auto_accept": false,
              "display_name": "Claude Code",
              "model_run": true,
              "inbox_policy": true,
              "guest_isolation": false
            }
        """.trimIndent()
        val launcher = JsonCodec.decodeFromString<AgentLauncher>(oldLauncherWire)
        assertNull(launcher.driver)
        assertEquals("claude", launcher.name)
        assertEquals("claude", launcher.agentType)
        // An explicit false is retained as false (distinct from an absent field), and true decodes non-null.
        assertEquals(false, launcher.promptOptional)
        assertTrue(launcher.runHere == true)
        assertTrue(launcher.assistant)
        assertEquals(5, launcher.permissionModes?.size)
        assertTrue(launcher.canRunHere)
        assertEquals("Claude Code", launcher.title)

        // Re-encoding must not invent a "driver" key.
        val encoded = JsonCodec.encodeToString(launcher)
        assertFalse(encoded, encoded.contains("\"driver\""))
    }

    @Test fun futureDescriptorToleratesUnknownFieldsAndCollapsesUnknownEnums() {
        val futureDriverWire = """
            {
              "version": 2,
              "family": "future-driver",
              "protocol": "runtime-sock",
              "ext_id": "acme.future",
              "runtime_id": "rt-future",
              "display_name": "Future Agent",
              "aliases": ["future", "future-cli"],
              "icon": {"kind": "builtin", "key": "future"},
              "brand": {"accent": "accent-teal", "glyph": "F"},
              "search_terms": ["future", "quantum"],
              "permission_modes": ["default", "plan", "future-mode"],
              "chat_permission_modes": ["acceptEdits", "future-chat-mode"],
              "effort_levels": ["low", "high", "future-effort"],
              "default_effort": "future-effort",
              "mode_mapping": {
                "permission": {"plan": "read-only", "future-mode": "future-argv"},
                "effort": {"high": "HIGH", "future-effort": "FUTURE"}
              },
              "uses": {"interactive_session": true, "model_invocation": true},
              "takeover": {"supported": true, "kind": "driver"},
              "origin_attestation": {"inbox_policy": true, "attestation": "future-attestation"},
              "guest_isolation": true,
              "package": {"kind": "extension", "name": "future-pkg", "version": "1.2.3"},
              "unknown_future_capability": {"quantum": true},
              "extension_only_field": 42
            }
        """.trimIndent()

        val d = JsonCodec.decodeFromString<DriverDescriptorWire>(futureDriverWire)
        assertEquals(2, d.version)
        assertEquals(DriverFamily.Unknown("future-driver"), d.family)
        assertFalse(d.family.known)
        assertEquals(DriverProtocol.Unknown("runtime-sock"), d.protocol)
        assertFalse(d.protocol.known)
        assertEquals("acme.future", d.extId)
        assertEquals("rt-future", d.runtimeId)
        assertEquals(DriverEffortLevel.Unknown("future-effort"), d.defaultEffort)
        assertFalse(d.defaultEffort!!.known)

        // Known vocabulary survives; unknown tokens decode to explicit Unknown(raw) and are excluded from known* views.
        assertEquals(
            listOf(DriverPermissionMode.Default, DriverPermissionMode.Plan, DriverPermissionMode.Unknown("future-mode")),
            d.permissionModes,
        )
        assertEquals(listOf(DriverPermissionMode.Default, DriverPermissionMode.Plan), d.knownPermissionModes)
        assertEquals(
            listOf(DriverPermissionMode.AcceptEdits, DriverPermissionMode.Unknown("future-chat-mode")),
            d.chatPermissionModes,
        )
        assertEquals(listOf(DriverPermissionMode.AcceptEdits), d.knownChatPermissionModes)
        assertEquals(
            listOf(DriverEffortLevel.Low, DriverEffortLevel.High, DriverEffortLevel.Unknown("future-effort")),
            d.effortLevels,
        )
        assertEquals(listOf(DriverEffortLevel.Low, DriverEffortLevel.High), d.knownEffortLevels)

        // Mode mapping keeps typed known keys and preserves unknown keys as Unknown(raw).
        assertEquals("read-only", d.modeMapping?.permission?.get(DriverPermissionMode.Plan))
        assertEquals("future-argv", d.modeMapping?.permission?.get(DriverPermissionMode.Unknown("future-mode")))
        assertEquals("HIGH", d.modeMapping?.effort?.get(DriverEffortLevel.High))
        assertEquals("FUTURE", d.modeMapping?.effort?.get(DriverEffortLevel.Unknown("future-effort")))

        // Presentation, uses, takeover, attestation and package remain intact.
        assertEquals("Future Agent", d.displayName)
        assertEquals(listOf("future", "future-cli"), d.aliases)
        assertEquals(DriverIconKind.Builtin, d.icon?.kind)
        assertEquals("future", d.icon?.key)
        assertEquals("F", d.brand?.glyph)
        assertEquals(true, d.uses?.interactiveSession)
        assertEquals(true, d.uses?.modelInvocation)
        assertEquals(TakeoverCapability(supported = true, kind = DriverTakeoverKind.Driver), d.takeoverCapability)
        assertTrue(d.takeoverCapability.available)
        assertEquals(DriverAttestation.Unknown("future-attestation"), d.originAttestation?.attestation)
        assertTrue(d.guestIsolation)
        assertEquals(DriverPackageKind.Extension, d.packageRef?.kind)
        assertEquals("future-pkg", d.packageRef?.name)
    }

    @Test fun knownEnumsRoundTripAndZeroDescriptorSerializesEmpty() {
        val raw = """{"family":"traex","protocol":"cli","permission_modes":["default","plan","bypassPermissions"],""" +
            """"effort_levels":["minimal","ultra"],"default_effort":"high"}"""
        val d = JsonCodec.decodeFromString<DriverDescriptorWire>(raw)
        assertEquals(DriverFamily.Traex, d.family)
        assertTrue(d.family.known)
        assertEquals(DriverProtocol.Cli, d.protocol)
        assertEquals(DriverEffortLevel.High, d.defaultEffort)
        assertEquals(d, JsonCodec.decodeFromString<DriverDescriptorWire>(JsonCodec.encodeToString(d)))

        assertEquals("{}", JsonCodec.encodeToString(DriverDescriptorWire()))
    }

    @Test fun fourBuiltinDescriptorsAlignWithServerTruthTable() {
        assertEquals(listOf(DriverFamily.Claude, DriverFamily.Codex, DriverFamily.Agy, DriverFamily.Traex), BuiltinDrivers.ALL.map { it.family })

        // Claude
        val claude = BuiltinDrivers.Claude
        assertEquals(DRIVER_DESCRIPTOR_VERSION, claude.version)
        assertEquals(DriverProtocol.Cli, claude.protocol)
        assertEquals("Claude Code", claude.displayName)
        assertEquals(listOf("claude-code", "claudecode"), claude.aliases)
        assertEquals(DriverIconWire(DriverIconKind.Builtin, key = "claude"), claude.icon)
        assertEquals(DriverPermissionMode.ALL, claude.permissionModes)
        assertFalse(claude.refusesStartPermissionModes)
        assertEquals(listOf(DriverPermissionMode.Default, DriverPermissionMode.AcceptEdits, DriverPermissionMode.Auto, DriverPermissionMode.BypassPermissions), claude.inboxPermissionModes)
        assertEquals(DriverEffortLevel.CLAUDE_DEFAULTS, claude.effortLevels)
        assertTrue(claude.allowAutoEffort)
        assertEquals(true, claude.behaviors?.runHere)
        assertEquals(listOf(DriverTranscriptKind.ClaudeJsonl), claude.behaviors?.transcriptKinds)
        assertEquals(TakeoverCapability(supported = true, kind = DriverTakeoverKind.Claude), claude.takeoverCapability)

        // Codex
        val codex = BuiltinDrivers.Codex
        assertEquals(DriverProtocol.AppServer, codex.protocol)
        assertEquals("Codex", codex.displayName)
        assertEquals(listOf("codex-cli", "codexcli"), codex.aliases)
        assertEquals(DriverIconWire(DriverIconKind.Builtin, key = "codex"), codex.icon)
        assertEquals(DriverEffortLevel.CODEX_DEFAULTS, codex.effortLevels)
        assertTrue(codex.allowAutoEffort)
        assertEquals(true, codex.behaviors?.firstMessageDirectStart)
        assertEquals(true, codex.behaviors?.runHere)
        assertEquals(listOf(DriverTranscriptKind.CodexRollout, DriverTranscriptKind.CodexSqlite), codex.behaviors?.transcriptKinds)
        assertEquals(TakeoverCapability(supported = true, kind = DriverTakeoverKind.Codex), codex.takeoverCapability)

        // AGY
        val agy = BuiltinDrivers.Agy
        assertEquals(DriverProtocol.Acp, agy.protocol)
        assertEquals("Antigravity", agy.displayName)
        assertEquals(listOf("antigravity"), agy.aliases)
        assertEquals(DriverIconWire(DriverIconKind.Builtin, key = "agy"), agy.icon)
        assertFalse(agy.allowAutoEffort)
        assertEquals(listOf(DriverPermissionMode.Default, DriverPermissionMode.AcceptEdits, DriverPermissionMode.BypassPermissions), agy.inboxPermissionModes)
        assertEquals(true, agy.dispatch?.companion)
        assertEquals(true, agy.dispatch?.needsAssistantBackend)
        assertEquals(DriverEffortVia.AcpConfig, agy.runtime?.effortVia)
        assertFalse(agy.takeoverCapability.available)

        // TraeX
        val traex = BuiltinDrivers.Traex
        assertEquals(DriverProtocol.Cli, traex.protocol)
        assertEquals(TraeCliDisplayName, traex.displayName)
        assertEquals(listOf("traecli", "trae-cli", "trae_cli"), traex.aliases)
        assertEquals(DriverIconWire(DriverIconKind.Builtin, key = "traex"), traex.icon)
        assertTrue(traex.permissionModes.isEmpty())
        assertTrue(traex.refusesStartPermissionModes)
        assertEquals(DriverPermissionMode.ALL, traex.chatPermissionModes)
        assertEquals(DriverEffortLevel.CODEX_DEFAULTS, traex.effortLevels)
        assertFalse(traex.allowAutoEffort)
        assertEquals(false, traex.uses?.modelInvocation)
        assertEquals(false, traex.behaviors?.modelRun)
        assertEquals(true, traex.dispatch?.chatModes)
        assertFalse(traex.takeoverCapability.available)
    }

    // The default lists live in the sealed interface's companion and reference its nested singleton levels. When a
    // level such as Low is the first type touched, eager companion <clinit> can read that level's INSTANCE re-entrantly
    // before it is assigned, leaving a null element in CODEX_DEFAULTS. A fresh loader forces that first-touch order.
    @Test fun defaultEffortListsDoNotCaptureNullWhenANestedLevelIsTouchedFirst() {
        val urls = System.getProperty("java.class.path")
            .split(File.pathSeparatorChar)
            .filter { it.isNotBlank() }
            .map { File(it).absoluteFile.toURI().toURL() }
            .toTypedArray()
        val loader = URLClassLoader(urls, ClassLoader.getPlatformClassLoader())
        try {
            val level = loader.loadClass("persona.core.contracts.DriverEffortLevel")
            val low = loader.loadClass("persona.core.contracts.DriverEffortLevel\$Low")
            low.getField("INSTANCE").get(null)
            val companion = level.getField("Companion").get(null)
            val defaults = companion.javaClass.getMethod("getCODEX_DEFAULTS").invoke(companion) as List<*>
            assertTrue(defaults.isNotEmpty())
            assertTrue("default effort list must contain no null level: $defaults", defaults.none { it == null })
            val raws = defaults.map { it!!.javaClass.getMethod("getRaw").invoke(it) }
            assertEquals(listOf("minimal", "low", "medium", "high", "xhigh", "max", "ultra"), raws)
        } finally {
            loader.close()
        }
    }

    @Test fun aliasFoldingAndResolveDriverHandlePresentAbsentAndUnknownStates() {
        assertEquals("traecli", normalizeDriverId(" Trae-CLI "))
        assertEquals("traecli", normalizeDriverId("trae_cli"))
        assertEquals("claudecode", normalizeDriverId("Claude.Code"))

        assertEquals(BuiltinDrivers.Traex, BuiltinDrivers.byFamilyOrAlias("trae-cli"))
        assertEquals(BuiltinDrivers.Traex, BuiltinDrivers.byFamilyOrAlias("TRAE_CLI"))
        assertEquals(BuiltinDrivers.Claude, BuiltinDrivers.byFamilyOrAlias("claude-code"))
        assertEquals(BuiltinDrivers.Codex, BuiltinDrivers.byFamilyOrAlias("codex_cli"))
        assertEquals(BuiltinDrivers.Agy, BuiltinDrivers.byFamilyOrAlias("Antigravity"))
        assertNull(BuiltinDrivers.byFamilyOrAlias("future-driver"))

        // 1. Descriptor supplied wins even if agent/sourceKind differ or family is unknown.
        val future = DriverDescriptorWire(family = DriverFamily.Unknown("future-driver"), displayName = "Future")
        assertEquals(future, resolveDriver(future, agent = "claude", defaultToClaudeWhenAbsent = true))
        assertEquals(BuiltinDrivers.Traex, resolveDriver(BuiltinDrivers.Traex, agent = "claude"))

        // 2. Descriptor absent falls back to Codex source_kind, then built-in family/alias, then optional Claude default.
        assertEquals(BuiltinDrivers.Codex, resolveDriver(null, agent = "claude", sourceKind = "codex_history"))
        assertEquals(BuiltinDrivers.Codex, resolveDriver(null, agent = null, sourceKind = "codex_app_server"))
        assertEquals(BuiltinDrivers.Traex, resolveDriver(null, agent = "trae_cli"))
        assertNull(resolveDriver(null, agent = "future-driver", defaultToClaudeWhenAbsent = true))
        assertEquals(BuiltinDrivers.Claude, resolveDriver(null, agent = null, defaultToClaudeWhenAbsent = true))
        assertNull(resolveDriver(null, agent = null, defaultToClaudeWhenAbsent = false))
    }

    @Test fun unifiedTakeoverCapabilityDegradesSafelyForUnknownOrUnsupportedKinds() {
        val unknown = DriverDescriptorWire(takeover = DriverTakeoverWire(supported = true, kind = DriverTakeoverKind.Unknown("future")))
        assertTrue(unknown.takeoverCapability.supported)
        assertFalse(unknown.takeoverCapability.available)

        val unsupported = DriverDescriptorWire(takeover = DriverTakeoverWire(supported = false, kind = DriverTakeoverKind.Codex))
        assertFalse(unsupported.takeoverCapability.available)

        val claude = BuiltinDrivers.Claude.takeoverCapability
        assertTrue(claude.available)
        assertEquals(DriverTakeoverKind.Claude, claude.kind)
    }

    @Test fun sessionPredicatesAndLabelsPreferDescriptorAndNeverMisclassifyUnknownAsClaude() {
        val futureDescriptor = DriverDescriptorWire(
            family = DriverFamily.Unknown("future-driver"),
            runtimeId = "future-rt",
            displayName = "Future Agent",
        )
        // Unknown descriptor with empty agent MUST NOT default to Claude.
        val futureSession = Session(sessionId = "s-future", agent = null, driver = futureDescriptor)
        assertFalse(futureSession.isClaude)
        assertFalse(futureSession.isCodex)
        assertEquals("future-rt", futureSession.effectiveLauncher)
        assertEquals("Future Agent", futureSession.agentLabel)

        // Known descriptor overrides raw agent alias.
        val traexSession = Session(sessionId = "s-traex", agent = "trae_cli", driver = BuiltinDrivers.Traex)
        assertFalse(traexSession.isClaude)
        assertFalse(traexSession.isCodex)
        assertEquals("traex", traexSession.effectiveLauncher)
        assertEquals("TRAE CLI", traexSession.agentLabel)

        // Legacy session without descriptor preserves 100% existing behavior.
        val legacyClaude = Session(sessionId = "s-old")
        assertTrue(legacyClaude.isClaude)
        assertFalse(legacyClaude.isCodex)
        assertEquals("claude", legacyClaude.effectiveLauncher)
        assertEquals("Claude", legacyClaude.agentLabel)

        // Malformed driver JSON on Session drops only driver (D5), keeping sibling fields.
        val malformed = JsonCodec.decodeFromString<Session>("""{"session_id":"s-bad","agent":"codex","driver":"oops"}""")
        assertNull(malformed.driver)
        assertTrue(malformed.isCodex)

        // SessionCapabilities.claude_takeover decodes and round-trips cleanly.
        val caps = JsonCodec.decodeFromString<SessionCapabilities>(
            """{"read":true,"send":false,"claude_takeover":{"running":true,"can_resume":false,"reason":"desktop"}}""",
        )
        assertEquals(ClaudeTakeoverCapability(running = true, canResume = false, reason = "desktop"), caps.claudeTakeover)
        assertEquals(caps, JsonCodec.decodeFromString<SessionCapabilities>(JsonCodec.encodeToString(caps)))
    }

    @Test fun agentLauncherDriverRoundTripsAndDrivesCanRunHereAndTitle() {
        val futureJson = """
            {
              "name": "future-cli",
              "driver": {
                "version": 1,
                "family": "future-driver",
                "display_name": "Future Agent",
                "aliases": ["future", "future-cli"],
                "behaviors": {"run_here": true}
              }
            }
        """.trimIndent()
        val future = JsonCodec.decodeFromString<AgentLauncher>(futureJson)
        assertNotNull(future.driver)
        assertEquals("future-driver", future.agentType)
        assertEquals("Future Agent", future.title)
        assertTrue(future.canRunHere)

        // Unknown driver with run_here=false does NOT inherit legacy Claude canRunHere=true.
        val noRunHere = future.copy(driver = future.driver!!.copy(behaviors = DriverBehaviorsWire(runHere = false)))
        assertFalse(noRunHere.canRunHere)
        val sparseUnknown = future.copy(driver = DriverDescriptorWire(family = DriverFamily.Unknown("future-driver"), displayName = "Future Agent"))
        assertFalse(sparseUnknown.canRunHere)

        // Custom wrapper launcher keeps its own name rather than replacing with driver displayName.
        val customClaude = AgentLauncher(name = "claude-work", agentType = "claude", driver = BuiltinDrivers.Claude)
        assertEquals("claude-work", customClaude.title)
        assertTrue(customClaude.canRunHere)

        // Desktop sources remain non-run-here even if descriptor says run_here=true.
        val desktop = AgentLauncher(name = "claude-desktop", agentType = "claude", source = "claude_desktop", driver = BuiltinDrivers.Claude)
        assertEquals("Claude Desktop", desktop.title)
        assertFalse(desktop.canRunHere)

        // Malformed driver field is dropped without losing the launcher.
        val malformed = JsonCodec.decodeFromString<AgentLauncher>("""{"name":"codex","agent":"codex","driver":"not-an-object"}""")
        assertNull(malformed.driver)
        assertEquals("codex", malformed.agentType)
        assertEquals("Codex", malformed.title)
        assertFalse(malformed.canRunHere)
    }

    // #33387 review P2: an explicit per-launcher run_here=false is a per-launcher/host capability and must not be
    // flipped to true by the family descriptor's global behaviors.run_here=true.
    @Test fun explicitRunHereFalseWinsOverDescriptorRunHereTrue() {
        val launcher = AgentLauncher(
            name = "codex",
            agentType = "codex",
            runHere = false,
            driver = BuiltinDrivers.Codex,
        )
        assertFalse(launcher.canRunHere)

        // An explicit true still opens Run Agent Here even if the descriptor omits the behavior.
        val explicitHere = AgentLauncher(
            name = "codex",
            agentType = "codex",
            runHere = true,
            driver = DriverDescriptorWire(family = DriverFamily.Codex),
        )
        assertTrue(explicitHere.canRunHere)

        // An absent run_here still defers to the descriptor family default.
        val descriptorDefault = AgentLauncher(name = "codex", agentType = "codex", driver = BuiltinDrivers.Codex)
        assertTrue(descriptorDefault.canRunHere)

        // Explicit false survives JSON round-tripping (present false decodes to false, not null).
        val decoded = JsonCodec.decodeFromString<AgentLauncher>(
            """{"name":"codex","agent":"codex","run_here":false,"driver":{"family":"codex","behaviors":{"run_here":true}}}""",
        )
        assertEquals(false, decoded.runHere)
        assertFalse(decoded.canRunHere)
    }
}
