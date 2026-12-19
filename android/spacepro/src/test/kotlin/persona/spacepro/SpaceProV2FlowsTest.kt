package persona.spacepro

import com.sun.net.httpserver.HttpExchange
import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element
import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.PairingStage
import persona.core.hub.HttpAgentCreationService
import persona.core.hub.HubPairingClient
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.LocalHubProbeState
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.VoiceCaptureStatus
import persona.spacepro.state.VoiceOrbState
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.voice.VoiceRmsMath
import java.io.File
import java.net.InetSocketAddress
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.util.Base64
import java.util.UUID
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicReference
import javax.xml.parsers.DocumentBuilderFactory

class SpaceProV2FlowsTest {

    // -------------------------------------------------------------------------
    // 1. Loopback Auto-Pair Claim & Security Guards
    // -------------------------------------------------------------------------

    @Test
    fun loopbackAutoPairClaimExchangesTokenPrioritizesLoopbackAndRedactsSecrets() = runBlocking {
        val observedPaths = CopyOnWriteArrayList<String>()
        val observedAuthHeaders = CopyOnWriteArrayList<String>()
        val observedTokenRequestBodies = CopyOnWriteArrayList<String>()

        withLoopbackServer { server, port ->
            server.createContext("/api/v1/health") { ex ->
                observedPaths += ex.requestURI.path
                respondJson(ex, 200, """{"ok":true,"hub_id":"hub-mac-local","hub_name":"Studio Mac","version":"1.2.0"}""")
            }
            server.createContext("/api/v1/auth/tokens") { ex ->
                observedPaths += ex.requestURI.path
                observedAuthHeaders += ex.requestHeaders.getFirst("Authorization").orEmpty()
                val reqBody = ex.requestBody.readBytes().toString(StandardCharsets.UTF_8)
                observedTokenRequestBodies += reqBody
                respondJson(ex, 200, """{"id":"dev_spacepro_01","token":"jd_durable_spacepro_token"}""")
            }
            server.createContext("/api/v1/machines") { ex ->
                observedPaths += ex.requestURI.path
                observedAuthHeaders += ex.requestHeaders.getFirst("Authorization").orEmpty()
                respondJson(ex, 200, """{"machines":[{"id":"mac-studio","name":"Studio Mac","online":true}]}""")
            }
            server.createContext("/api/v1/endpoints") { ex ->
                observedPaths += ex.requestURI.path
                respondJson(
                    ex,
                    200,
                    """{"hub_id":"hub-mac-local","endpoints":[{"url":"https://hub.example.com:18662"}]}""",
                )
            }

            val lanHost = listOf(192, 168, 1, 50).joinToString(".")
            val originalLanPairUri =
                "persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=jp_ephemeral_claim_code&hub=hub-mac-local"
            val rewritten = PairingInputParser.rewriteToLoopback(
                rawPairUri = originalLanPairUri,
                httpPort = port,
                tlsPort = port,
            )
            assertNotNull("rewriteToLoopback should produce a valid loopback pair URI", rewritten)

            val parsed = PairingInputParser.parse(rewritten!!)
            assertNotNull(parsed)
            assertEquals("http://127.0.0.1:$port", parsed!!.url)
            assertEquals("jp_ephemeral_claim_code", parsed.token)
            assertEquals("hub-mac-local", parsed.hubId)
            assertTrue("http://$lanHost:18660" in parsed.alternates)
            assertFalse("ParsedPairingInput.toString must redact pairing token", parsed.toString().contains("jp_ephemeral_claim_code"))

            // Custom ephemeral loopback port requires explicitAutoPair=true; default ports 18660/18662 do not.
            assertFalse(PairingInputParser.isSilentAutoPairAllowed(parsed, explicitAutoPair = false))
            assertTrue(PairingInputParser.isSilentAutoPairAllowed(parsed, explicitAutoPair = true))

            val stages = mutableListOf<PairingStage>()
            val client = HubPairingClient(
                expectedHubId = parsed.hubId,
                fingerprint = parsed.fingerprint,
                addresses = listOf(parsed.url),
                version = "1.0.0-test",
                systemOrigins = parsed.systemOrigins,
            )
            val paired = try {
                client.pair(
                    token = parsed.token,
                    deviceName = "PICO Space Pro",
                    deviceId = parsed.deviceId,
                ) { progress ->
                    stages += progress.stage
                }
            } finally {
                client.close()
            }

            assertEquals("hub-mac-local", paired.hubId)
            assertEquals("jd_durable_spacepro_token", paired.token)
            assertEquals("dev_spacepro_01", paired.deviceId)
            assertEquals("http://127.0.0.1:$port", paired.address.trimEnd('/'))
            assertFalse("PairedHub.toString must redact durable token", paired.toString().contains("jd_durable_spacepro_token"))
            assertTrue(PairingStage.Probe in stages)
            assertTrue(PairingStage.VerifyIdentity in stages)
            assertTrue(PairingStage.ExchangeCredentials in stages)
            assertTrue(PairingStage.LoadMachines in stages)

            // Verify short-lived jp_ code was sent to /auth/tokens and durable jd_ token was used for /machines.
            assertTrue("Bearer jp_ephemeral_claim_code" in observedAuthHeaders)
            assertTrue("Bearer jd_durable_spacepro_token" in observedAuthHeaders)
            val tokenReqJson = JsonCodec.parseToJsonElement(observedTokenRequestBodies.single()).jsonObject
            assertEquals("PICO Space Pro", tokenReqJson["name"]?.jsonPrimitive?.contentOrNull)
            assertEquals("phone", tokenReqJson["kind"]?.jsonPrimitive?.contentOrNull)

            // Loopback endpoint stays prioritized ahead of discovered remote fallback, and WebView URLs carry no device token.
            val allowed = SpatialAppController.filterAllowedHubUrls(paired.address, paired.candidates + parsed.alternates)
            val prioritized = SpatialAppController.prioritizeLoopbackUrls(allowed)
            assertEquals("http://127.0.0.1:$port", prioritized.first())
            assertTrue("https://hub.example.com:18662" in prioritized)
            assertTrue("http://$lanHost:18660" in prioritized)

            val webAccess = SpatialAppController.resolveHubWebAccess(
                liveUrl = prioritized.first(),
                allAllowedUrls = prioritized,
                token = paired.token,
                fingerprint = paired.fingerprint,
                systemOrigins = paired.systemOrigins,
            )
            assertNotNull(webAccess)
            assertTrue(webAccess!!.loopbackPreferred)
            assertFalse(webAccess.toString().contains("jd_durable_spacepro_token"))
            val inboxUrl = SpatialAppController.buildAuthenticatedWebUrl(webAccess, HubWebDestination.Inbox.routePath)
            assertEquals("http://127.0.0.1:$port/inbox", inboxUrl)
            assertFalse(inboxUrl!!.contains("jd_durable_spacepro_token"))
        }
    }

    @Test
    fun loopbackSilentAutoPairGuardEnforcesStrictLoopbackAcrossIpv4Ipv6AndRewriteEdgeCases() {
        val validPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest("v2-loopback-spki".toByteArray()))
        val lanHost = listOf(192, 168, 1, 88).joinToString(".")
        val rfc1918Host = listOf(10, 0, 0, 12).joinToString(".")

        // Standard loopback variants on 18660/18662 auto-pair silently without EXTRA_AUTO_PAIR.
        val validLoopbackUris = listOf(
            "http://127.0.0.1:18660",
            "https://127.0.0.1:18662",
            "http://localhost:18660",
            "http://[::1]:18660",
            "https://[::1]:18662",
            "http://[::ffff:127.0.0.1]:18660",
        )
        for (url in validLoopbackUris) {
            val parsed = PairingInputParser.parse(url, "jp_tok_loop")
            assertNotNull("expected loopback URL to parse: $url", parsed)
            assertTrue("expected isLoopbackUrl=true for $url", PairingInputParser.isLoopbackUrl(url))
            assertTrue("expected isLoopbackPairing=true for $url", PairingInputParser.isLoopbackPairing(parsed!!))
            assertTrue("expected silent auto-pair allowed for $url", PairingInputParser.isSilentAutoPairAllowed(parsed, explicitAutoPair = false))
        }

        // Non-127.0.0.1 loopback-adjacent, LAN, ULA, and remote hosts must NEVER silently auto-pair even with explicitAutoPair=true.
        val rejectedForSilent = listOf(
            "https://127.0.0.2:18660",
            "https://$lanHost:18660",
            "https://$rfc1918Host:18660",
            "https://[fd00::1]:18660",
            "https://hub.example.com:18662",
            "https://localhost.example.com:18662",
        )
        for (url in rejectedForSilent) {
            val parsed = PairingInputParser.parse(url, "jp_tok_nonloop")
            assertNotNull("expected non-loopback URL to parse for manual/QR flow: $url", parsed)
            assertFalse("expected isLoopbackUrl=false for $url", PairingInputParser.isLoopbackUrl(url))
            assertFalse("expected isLoopbackPairing=false for $url", PairingInputParser.isLoopbackPairing(parsed!!))
            assertFalse(
                "non-loopback $url must NEVER allow silent auto-pair even when explicitAutoPair=true",
                PairingInputParser.isSilentAutoPairAllowed(parsed, explicitAutoPair = true),
            )
        }

        // Spoofed/octal loopback hosts are rejected outright by parser.
        assertNull(PairingInputParser.parse("http://0177.0.0.1:18660", "jp_octal"))
        assertNull(PairingInputParser.parse("http://127.0.0.1.example.com:18660", "jp_spoof"))
        assertFalse(PairingInputParser.isLoopbackUrl("http://0177.0.0.1:18660"))

        // rewriteToLoopback edge cases: invalid ports, missing token, duplicate loopback alts stripped, tls emitted iff fp present.
        assertNull(PairingInputParser.rewriteToLoopback("persona://pair?url=http%3A%2F%2F$lanHost%3A18660", 18660, 18662))
        assertNull(PairingInputParser.rewriteToLoopback("persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=jp_1", 0, 18662))
        assertNull(PairingInputParser.rewriteToLoopback("persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=jp_1", 18660, 70_000))

        val withFpAndAlts =
            "persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=jp_1&hub=h1&fp=$validPin&alt=http%3A%2F%2F127.0.0.1%3A18660&alt=https%3A%2F%2Fhub.example.com"
        val rewrittenWithFp = PairingInputParser.rewriteToLoopback(withFpAndAlts, 18660, 18662)
        assertNotNull(rewrittenWithFp)
        val parsedWithFp = PairingInputParser.parse(rewrittenWithFp!!)!!
        assertEquals("https://127.0.0.1:18662", parsedWithFp.url)
        assertEquals(18662, parsedWithFp.tlsPort)
        assertEquals(validPin, parsedWithFp.fingerprint)
        assertTrue("http://127.0.0.1:18660" in parsedWithFp.alternates)
        assertTrue("http://$lanHost:18660" in parsedWithFp.alternates)
        assertTrue("https://hub.example.com" in parsedWithFp.alternates)
        // Ensure no duplicate alternates.
        assertEquals(parsedWithFp.alternates.size, parsedWithFp.alternates.distinct().size)
    }

    // -------------------------------------------------------------------------
    // 2. LocalHubProbeState (Live Loopback Probe & Payload Parsing)
    // -------------------------------------------------------------------------

    @Test
    fun probeLocalMacHubPopulatesLocalHubProbeStateOverLiveLoopbackHttp() = runBlocking {
        val mode = AtomicReference("healthy")
        withLoopbackServer { server, port ->
            server.createContext("/api/v1/health") { ex ->
                when (mode.get()) {
                    "healthy" -> respondJson(
                        ex,
                        200,
                        """{"ok":true,"hub_id":"hub-studio","hub_name":"Studio Mac","version":"2.4.0","tls_port":18662,"fp":"testSpkiPin"}""",
                    )
                    "http_503" -> respondJson(ex, 503, """{"ok":false}""")
                    "invalid_json" -> respondText(ex, 200, "not-valid-json")
                    "unhealthy" -> respondJson(ex, 200, """{"ok":false,"hub_id":"hub-studio"}""")
                }
            }

            val endpoint = "http://127.0.0.1:$port"
            val controller = SpatialAppController()

            // Healthy Mac Hub response
            controller.probeLocalMacHub(endpoint)
            val healthy = awaitProbeComplete(controller)
            assertFalse(healthy.probing)
            assertTrue(healthy.detected)
            assertEquals(endpoint, healthy.endpoint)
            assertEquals("hub-studio", healthy.hubId)
            assertEquals("Studio Mac", healthy.hubName)
            assertEquals("2.4.0", healthy.version)
            assertEquals(18662, healthy.tlsPort)
            assertEquals("testSpkiPin", healthy.fingerprint)
            assertNull(healthy.lastError)

            // Non-loopback probe attempt must be ignored without mutating existing probe state.
            controller.probeLocalMacHub("https://hub.example.com")
            assertEquals(healthy, controller.state.value.localHubProbe)

            // HTTP 503 -> detected=false, lastError populated with sanitized human-readable message (no raw Java class names)
            mode.set("http_503")
            controller.probeLocalMacHub(endpoint)
            val failed503 = awaitProbeComplete(controller)
            assertFalse(failed503.detected)
            val err503 = failed503.lastError
            assertNotNull(err503)
            assertTrue(err503!!.isNotBlank())
            assertFalse("lastError must not expose raw Java exception class names", err503.contains("Exception"))

            // Invalid JSON -> detected=false, lastError=invalid_json
            mode.set("invalid_json")
            controller.probeLocalMacHub(endpoint)
            val failedJson = awaitProbeComplete(controller)
            assertFalse(failedJson.detected)
            assertEquals("invalid_json", failedJson.lastError)

            // Unhealthy ok=false -> detected=false, lastError=unhealthy
            mode.set("unhealthy")
            controller.probeLocalMacHub(endpoint)
            val unhealthy = awaitProbeComplete(controller)
            assertFalse(unhealthy.detected)
            assertEquals("unhealthy", unhealthy.lastError)

            // When already connected in WorkspaceMode.Live, probeLocalMacHub must be a strict no-op.
            mode.set("healthy")
            val sentinelProbe = LocalHubProbeState(probing = false, detected = true, hubId = "already-live")
            controller.seedTestStateForTest(
                SpatialUiState(
                    workspaceMode = WorkspaceMode.Live(endpoint, "already-live", ConnectionState.Online),
                    localHubProbe = sentinelProbe,
                ),
            )
            controller.probeLocalMacHub(endpoint)
            delay(100)
            assertEquals(sentinelProbe, controller.state.value.localHubProbe)
        }
    }

    @Test
    fun parseLocalHealthPayloadHandlesLegacyIdAndVersionOnlyResponses() {
        val withLegacyId = SpatialAppController.parseLocalHealthPayload(
            endpoint = "http://127.0.0.1:18660",
            bodyText = """{"id":"hub-legacy","version":"0.8.0"}""",
        )
        assertTrue(withLegacyId.detected)
        assertEquals("hub-legacy", withLegacyId.hubId)
        assertEquals("0.8.0", withLegacyId.version)
        assertNull(withLegacyId.lastError)

        val versionOnly = SpatialAppController.parseLocalHealthPayload(
            endpoint = "http://127.0.0.1:18660",
            bodyText = """{"ok":true,"version":"1.0.0"}""",
        )
        assertTrue(versionOnly.detected)
        assertNull(versionOnly.hubId)
        assertEquals("1.0.0", versionOnly.version)

        val emptyObject = SpatialAppController.parseLocalHealthPayload(
            endpoint = "http://127.0.0.1:18660",
            bodyText = "{}",
        )
        assertFalse(emptyObject.detected)
        assertEquals("unhealthy", emptyObject.lastError)
    }

    // -------------------------------------------------------------------------
    // 3. startQuickAgentSession (claude / codex / antigravity)
    // -------------------------------------------------------------------------

    @Test
    fun quickAgentNormalizationAndHttpCreationStartClaudeCodexAndAntigravitySessions() = runBlocking {
        // Normalization matrix covering aliases and whitespace.
        assertEquals("claude", SpatialAppController.normalizeQuickAgentId("claude"))
        assertEquals("claude", SpatialAppController.normalizeQuickAgentId("Claude-Code"))
        assertEquals("claude", SpatialAppController.normalizeQuickAgentId("   "))
        assertEquals("codex", SpatialAppController.normalizeQuickAgentId("codex"))
        assertEquals("codex", SpatialAppController.normalizeQuickAgentId("CODEX-CLI"))
        assertEquals("agy", SpatialAppController.normalizeQuickAgentId("antigravity"))
        assertEquals("agy", SpatialAppController.normalizeQuickAgentId("Antigravity-CLI"))
        assertEquals("agy", SpatialAppController.normalizeQuickAgentId("agy"))
        assertEquals("herdr", SpatialAppController.normalizeQuickAgentId("  Herdr "))

        val capturedStarts = CopyOnWriteArrayList<JsonObject>()
        withLoopbackServer { server, port ->
            server.createContext("/api/v1/machines/mac-1/launchers") { ex ->
                respondJson(
                    ex,
                    200,
                    """{
                        "launchers":[
                            {"name":"claude","agent_type":"claude"},
                            {"name":"codex","agent_type":"codex"},
                            {"name":"agy","agent_type":"agy"}
                        ]
                    }""",
                )
            }
            server.createContext("/api/v1/machines/mac-1/dirs") { ex ->
                respondJson(
                    ex,
                    200,
                    """{
                        "path":"/workspace",
                        "recent":[{"name":"persona","path":"/workspace/persona","is_git":true}],
                        "entries":[{"name":"persona","path":"/workspace/persona","is_git":true}]
                    }""",
                )
            }
            server.createContext("/api/v1/sessions") { ex ->
                val raw = ex.requestBody.readBytes().toString(StandardCharsets.UTF_8)
                val body = JsonCodec.parseToJsonElement(raw).jsonObject
                capturedStarts += body
                val requestedAgent = body["agent_type"]?.jsonPrimitive?.contentOrNull.orEmpty()
                if (requestedAgent == "blocked-agent") {
                    respondJson(
                        ex,
                        409,
                        """{"code":"launcher_out_of_scope","error":"Launcher disabled on this computer"}""",
                    )
                    return@createContext
                }
                respondJson(
                    ex,
                    200,
                    """{
                        "session":{
                            "machine_id":"mac-1",
                            "session_id":"sess-$requestedAgent-01",
                            "agent":"$requestedAgent",
                            "title":"Quick $requestedAgent",
                            "cwd":"/workspace/persona",
                            "repo_root":"/workspace/persona",
                            "worktree":"/workspace/persona",
                            "branch":"main",
                            "state":"working"
                        }
                    }""",
                )
            }

            val http = OkHttpClient()
            try {
                val creator = HttpAgentCreationService(
                    scope = "hub-mac-local",
                    baseUrl = "http://127.0.0.1:$port",
                    token = "jd_test_quick_agent",
                    client = http,
                )
                val launchers = creator.launchers("mac-1")
                assertEquals(listOf("claude", "codex", "agy"), launchers.map { it.agentType })

                val dirs = creator.directories("mac-1", "")
                val resolvedCwd = dirs.recent.first().path
                assertEquals("/workspace/persona", resolvedCwd)

                val createdSessions = mutableListOf<Session>()
                for (rawRuntime in listOf("claude", "codex", "antigravity")) {
                    val normalized = SpatialAppController.normalizeQuickAgentId(rawRuntime)
                    val matchedLauncher = launchers.first { it.agentType == normalized }.name
                    val result = creator.start(
                        request = AgentStartRequest(
                            machineId = "mac-1",
                            cwd = resolvedCwd,
                            launcher = matchedLauncher,
                            agentType = normalized,
                            async = true,
                        ),
                        operationId = UUID.randomUUID().toString(),
                    )
                    assertTrue("expected Created for $rawRuntime, got $result", result is AgentStartResult.Created)
                    val session = (result as AgentStartResult.Created).session
                    assertEquals("mac-1", session.machineId)
                    assertEquals("sess-$normalized-01", session.sessionId)
                    assertEquals(normalized, session.agent)
                    assertEquals(AgentState.Working, session.foldedState)
                    createdSessions += session
                }

                assertEquals(listOf("claude", "codex", "agy"), capturedStarts.map { it["agent_type"]?.jsonPrimitive?.contentOrNull })
                assertTrue(capturedStarts.all { it["async"]?.jsonPrimitive?.booleanOrNull == true })

                // All 3 live runtimes group cleanly under Machine -> Repo -> Worktree in SpatialUiState.agentTree.
                val uiState = SpatialUiState(
                    machines = listOf(Machine(id = "mac-1", name = "Studio Mac", online = true)),
                    sessions = createdSessions,
                )
                assertEquals(1, uiState.agentTree.size)
                val tree = uiState.agentTree.single()
                assertEquals(3, tree.totalSessions)
                assertEquals(3, tree.workingCount)
                assertEquals("persona", tree.repos.single().repoLabel)
                assertEquals("persona (main)", tree.repos.single().worktrees.single().worktreeLabel)
                assertEquals(setOf("claude", "codex", "agy"), tree.repos.single().worktrees.single().sessions.map { it.agent }.toSet())

                // Scope refusal (HTTP 409) maps cleanly to AgentStartResult.Rejected.
                val rejected = creator.start(
                    request = AgentStartRequest(
                        machineId = "mac-1",
                        cwd = resolvedCwd,
                        launcher = "blocked-agent",
                        agentType = "blocked-agent",
                        async = true,
                    ),
                    operationId = UUID.randomUUID().toString(),
                )
                assertTrue("expected Rejected for out-of-scope launcher, got $rejected", rejected is AgentStartResult.Rejected)
            } finally {
                http.dispatcher.executorService.shutdown()
                http.connectionPool.evictAll()
            }
        }
    }

    @Test
    fun disconnectedLiveSessionNeverCreatesDemoTerminalOutput() {
        val key = SessionKey("computer", "session")
        val controller = SpatialAppController()
        controller.seedTestStateForTest(SpatialUiState(
            workspaceMode = WorkspaceMode.Live("https://hub.example", "hub", ConnectionState.WaitingForNetwork),
        ))

        controller.openAgentInSubwindow(key, SubwindowTab.Terminal)
        controller.sendTerminalKeys(key, listOf("enter"), "example")

        assertFalse(key in controller.state.value.terminalSnapshots)
    }

    @Test
    fun startQuickAgentSessionUnpairedAndDemoFallbacksStaySafe() {
        // Unpaired with no sessions: no-op without leaving startingQuickAgent stuck true.
        val emptyController = SpatialAppController()
        emptyController.startQuickAgentSession(agent = "antigravity")
        assertFalse(emptyController.state.value.startingQuickAgent)
        assertEquals(SubwindowMode.None, emptyController.state.value.subwindowMode)

        // Demo / offline state with an existing agent session opens it in AgentInspector(Chat).
        val demoController = SpatialAppController()
        val demoAgent = Session(
            machineId = "demo-mac",
            sessionId = "demo-claude-1",
            assistant = false,
            agent = "claude",
            title = "Demo Session",
            cwd = "/workspace/demo",
            state = "working",
        )
        demoController.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                sessions = listOf(demoAgent),
            ),
        )
        demoController.startQuickAgentSession(agent = "codex")
        assertFalse(demoController.state.value.startingQuickAgent)
        assertEquals(
            SubwindowMode.AgentInspector(demoAgent.key, SubwindowTab.Chat),
            demoController.state.value.subwindowMode,
        )
    }

    // -------------------------------------------------------------------------
    // 4. Real Voice Orb RMS / VAD State Machine
    // -------------------------------------------------------------------------

    @Test
    fun voiceOrbRmsVadEnvelopeWaveformAndTranscriptStateMachine() {
        // Edge-case PCM inputs (empty, zero count, count > array length, floor & saturation).
        assertEquals(0f, VoiceRmsMath.computeNormalizedRms(ShortArray(0), 0), 0.0001f)
        assertEquals(0f, VoiceRmsMath.computeNormalizedRms(ShortArray(320) { 10_000 }, 0), 0.0001f)
        val smallPcm = ShortArray(8) { 16_000 }
        val clampedCountRms = VoiceRmsMath.computeNormalizedRms(smallPcm, 999)
        assertTrue(clampedCountRms in 0.8f..1f)

        val peakPcm = ShortArray(320) { idx -> if (idx % 2 == 0) Short.MAX_VALUE else Short.MIN_VALUE }
        assertEquals(1f, VoiceRmsMath.computeNormalizedRms(peakPcm, peakPcm.size), 0.0001f)

        val whisperFloor = ShortArray(320) { 2 }
        assertEquals(0f, VoiceRmsMath.computeNormalizedRms(whisperFloor, whisperFloor.size), 0.0001f)
        assertFalse(VoiceRmsMath.isSpeechEnergy(0f))

        // Monotonic PCM calibration curve across quiet -> conversational -> loud speech.
        val quietRms = VoiceRmsMath.computeNormalizedRms(ShortArray(320) { 600 }, 320)
        val mediumRms = VoiceRmsMath.computeNormalizedRms(ShortArray(320) { 3_200 }, 320)
        val loudRms = VoiceRmsMath.computeNormalizedRms(ShortArray(320) { 14_000 }, 320)
        assertTrue(quietRms < mediumRms && mediumRms < loudRms)
        assertTrue(VoiceRmsMath.isSpeechEnergy(quietRms))
        assertTrue(VoiceRmsMath.isSpeechEnergy(mediumRms))
        assertTrue(VoiceRmsMath.isSpeechEnergy(loudRms))

        // SpeechRecognizer fallback dB mapping clamps cleanly to [0, 1].
        assertEquals(0f, VoiceRmsMath.normalizeRecognizerRmsDb(-2f), 0.001f)
        assertEquals(0f, VoiceRmsMath.normalizeRecognizerRmsDb(-20f), 0.001f)
        assertEquals(0.5f, VoiceRmsMath.normalizeRecognizerRmsDb(4f), 0.001f)
        assertEquals(1f, VoiceRmsMath.normalizeRecognizerRmsDb(10f), 0.001f)
        assertEquals(1f, VoiceRmsMath.normalizeRecognizerRmsDb(30f), 0.001f)

        // Simulate full VAD utterance lifecycle: Silence -> Attack (speech) -> Release (silence).
        var envelope = 0f
        var bands = List(VoiceRmsMath.WAVEFORM_BAND_COUNT) { 0f }
        // 3 frames of silence stay non-speech.
        repeat(3) {
            envelope = VoiceRmsMath.smoothEnvelope(envelope, 0f)
            bands = VoiceRmsMath.pushWaveformBand(bands, envelope)
            assertFalse(VoiceRmsMath.isSpeechEnergy(envelope))
        }
        // Single onset frame of speech triggers VAD rapidly due to fast attack (0.55).
        envelope = VoiceRmsMath.smoothEnvelope(envelope, mediumRms)
        bands = VoiceRmsMath.pushWaveformBand(bands, envelope)
        assertTrue("expected fast attack to trigger VAD immediately, got $envelope", VoiceRmsMath.isSpeechEnergy(envelope))

        // Sustained speech climbs smoothly and stays clamped in [0, 1].
        repeat(4) {
            envelope = VoiceRmsMath.smoothEnvelope(envelope, loudRms)
            bands = VoiceRmsMath.pushWaveformBand(bands, envelope)
            assertTrue(envelope in 0f..1f)
            assertTrue(VoiceRmsMath.isSpeechEnergy(envelope))
        }
        val peakEnvelope = envelope

        // Silence release decays gradually (release=0.22) and drops back below VAD threshold within ~10 frames.
        var framesToSilence = 0
        while (VoiceRmsMath.isSpeechEnergy(envelope) && framesToSilence < 20) {
            envelope = VoiceRmsMath.smoothEnvelope(envelope, 0f)
            bands = VoiceRmsMath.pushWaveformBand(bands, envelope)
            framesToSilence++
        }
        assertTrue("expected gradual release (> 2 frames), took $framesToSilence", framesToSilence in 3..15)
        assertTrue(envelope < peakEnvelope)
        assertEquals(VoiceRmsMath.WAVEFORM_BAND_COUNT, bands.size)
        assertEquals(envelope, bands.last(), 0.0001f)

        // Out-of-range envelope and band inputs clamp strictly to [0, 1].
        assertEquals(1f, VoiceRmsMath.smoothEnvelope(0.5f, 99f, attack = 1f), 0.0001f)
        assertEquals(0f, VoiceRmsMath.smoothEnvelope(0.5f, -99f, release = 1f), 0.0001f)
        val clampedBands = VoiceRmsMath.pushWaveformBand(listOf(0.2f), 5f)
        assertEquals(VoiceRmsMath.WAVEFORM_BAND_COUNT, clampedBands.size)
        assertEquals(1f, clampedBands.last(), 0.0001f)

        // Active transcript joins final + partial and deduplicates trailing overlaps (CJK + English).
        val orb = VoiceOrbState(
            status = VoiceCaptureStatus.Listening,
            isListening = true,
            finalTranscript = "  检查构建状态 ",
            partialTranscript = "and run tests  ",
        )
        assertEquals("检查构建状态 and run tests", orb.activeTranscript)
        assertEquals("check build", VoiceRmsMath.appendTranscript("check build", "build"))
        assertEquals("check build", VoiceRmsMath.appendTranscript("check build", "   "))
        assertEquals("ship it", VoiceRmsMath.appendTranscript("", "  ship it "))
    }

    @Test
    fun controllerVoiceTransitionsEnforcePermissionGuardCancelClearAndSendDispatch() {
        val controller = SpatialAppController()
        val assistantSession = Session(
            machineId = "mac-1",
            sessionId = "assistant-main",
            assistant = true,
            title = "Main",
        )

        // Default voice state is Idle with 16 zero waveform bands.
        assertEquals(VoiceCaptureStatus.Idle, controller.state.value.voiceState.status)
        assertFalse(controller.state.value.voiceListening)
        assertEquals(VoiceRmsMath.WAVEFORM_BAND_COUNT, controller.state.value.voiceState.waveformBands.size)
        assertTrue(controller.state.value.voiceState.waveformBands.all { it == 0f })

        // Calling zero-arg toggleVoiceListening() without context/permission sets PermissionRequired (no stub).
        controller.toggleVoiceListening()
        assertEquals(VoiceCaptureStatus.PermissionRequired, controller.state.value.voiceState.status)
        assertTrue(controller.state.value.voiceState.permissionRequired)
        assertEquals("record_audio_permission_required", controller.state.value.voiceState.errorMessage)
        assertFalse(controller.state.value.voiceListening)

        // Stopping when idle stays safe and idle.
        controller.stopVoiceListening(autoSend = false)
        assertFalse(controller.state.value.voiceListening)

        // Cancelling resets live audio energy/VAD/partial transcript to Idle.
        controller.cancelVoiceListening()
        assertEquals(VoiceCaptureStatus.Idle, controller.state.value.voiceState.status)
        assertEquals(0f, controller.state.value.voiceState.rmsAmplitude, 0.0001f)
        assertFalse(controller.state.value.voiceState.isSpeechDetected)
        assertFalse(controller.state.value.voiceState.aecAttached)
        assertEquals("", controller.state.value.voiceState.partialTranscript)

        // Sending a populated voice transcript clears orb transcript and focuses Assistant destination.
        controller.seedTestStateForTest(
            SpatialUiState(
                primaryDestination = PrimaryDestination.Agents,
                activeWebDestination = HubWebDestination.Inbox,
                sessions = listOf(assistantSession),
                mainAssistantSessionId = assistantSession.sessionId,
                selectedAssistantSessionKey = assistantSession.key,
                voiceListening = true,
                voiceState = VoiceOrbState(
                    status = VoiceCaptureStatus.Listening,
                    isListening = true,
                    rmsAmplitude = 0.65f,
                    isSpeechDetected = true,
                    finalTranscript = "Summarize active PRs",
                    partialTranscript = "please",
                ),
            ),
        )
        controller.sendVoiceTranscript()
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertNull(controller.state.value.activeWebDestination)
        assertFalse(controller.state.value.voiceListening)
        assertEquals(VoiceCaptureStatus.Idle, controller.state.value.voiceState.status)
        assertEquals("", controller.state.value.voiceState.activeTranscript)

        // Clear transcript explicitly blanks any retained error or text.
        controller.clearVoiceTranscript()
        assertEquals("", controller.state.value.voiceState.finalTranscript)
        assertEquals("", controller.state.value.voiceState.partialTranscript)
        assertNull(controller.state.value.voiceState.errorMessage)
    }

    // -------------------------------------------------------------------------
    // 5. handleBackNavigation() Layered 6DoF Back Interception
    // -------------------------------------------------------------------------

    @Test
    fun handleBackNavigationUnwindsLayersInPriorityOrderAndPreservesDetachedWindowSubscriptions() {
        val controller = SpatialAppController()
        val inspectedKey = SessionKey("mac-1", "agent-inspect")
        val detachedKey = SessionKey("mac-1", "agent-detached")

        // Case 1: Full stack (AgentInspector subwindow + Settings + ActiveWebDestination) unwinds strictly in order.
        controller.seedTestStateForTest(
            state = SpatialUiState(
                subwindowMode = SubwindowMode.AgentInspector(inspectedKey, SubwindowTab.Terminal),
                settingsOpen = true,
                activeWebDestination = HubWebDestination.TokenUsage,
            ),
            subscribed = setOf(inspectedKey),
            activeTerminals = setOf(inspectedKey),
        )
        assertTrue("1st back closes subwindow", controller.handleBackNavigation())
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertFalse("closing AgentInspector drops unpinned subscription", inspectedKey in controller.subscribedSessionsSnapshot())
        assertFalse("closing AgentInspector drops terminal stream", inspectedKey in controller.activeTerminalSessionsSnapshot())
        assertTrue("settings stays open after 1st back", controller.state.value.settingsOpen)
        assertEquals(HubWebDestination.TokenUsage, controller.state.value.activeWebDestination)

        assertTrue("2nd back closes settings", controller.handleBackNavigation())
        assertFalse(controller.state.value.settingsOpen)
        assertEquals(HubWebDestination.TokenUsage, controller.state.value.activeWebDestination)

        assertTrue("3rd back closes embedded web destination", controller.handleBackNavigation())
        assertNull(controller.state.value.activeWebDestination)

        assertFalse("4th back returns false to hand off to OS", controller.handleBackNavigation())

        // Case 2: Closing AgentInspector via Back must NOT drop subscription if session is still open in DetachedAgentWindow.
        controller.seedTestStateForTest(
            state = SpatialUiState(
                subwindowMode = SubwindowMode.AgentInspector(detachedKey, SubwindowTab.Terminal),
            ),
            subscribed = setOf(detachedKey),
            activeTerminals = setOf(detachedKey),
        )
        controller.attachDetachedAgentWindow(detachedKey)
        assertTrue(controller.handleBackNavigation())
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertTrue("detached window keeps session subscribed", detachedKey in controller.subscribedSessionsSnapshot())
        assertTrue("detached window keeps terminal active", detachedKey in controller.activeTerminalSessionsSnapshot())
        controller.detachAgentWindow(detachedKey)
        assertFalse(detachedKey in controller.subscribedSessionsSnapshot())

        // Case 3: NeedsYouReviewer alone unwinds cleanly and unsubscribes reviewer session.
        val reviewerKey = SessionKey("mac-1", "agent-review")
        val interaction = Interaction(
            id = "ix-back-1",
            machineId = reviewerKey.machineId,
            sessionId = reviewerKey.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:00:00Z",
        )
        controller.seedTestStateForTest(
            state = SpatialUiState(
                pendingInteractions = listOf(interaction),
                subwindowMode = SubwindowMode.NeedsYouReviewer(interaction.id),
            ),
            subscribed = setOf(reviewerKey),
        )
        assertTrue(controller.handleBackNavigation())
        assertEquals(SubwindowMode.None, controller.state.value.subwindowMode)
        assertFalse(reviewerKey in controller.subscribedSessionsSnapshot())
        assertFalse(controller.handleBackNavigation())
    }

    // -------------------------------------------------------------------------
    // 6. Chinese / English / Japanese Resource Keys & 3-Layer Icon Parity
    // -------------------------------------------------------------------------

    @Test
    fun stringResourcesMaintainCompleteParityAcrossEnglishChineseAndJapanese() {
        val resDir = locateSpaceProResDir()
        val enEntries = parseStringResources(File(resDir, "values/strings.xml"))
        val zhEntries = parseStringResources(File(resDir, "values-zh/strings.xml"))
        val jaEntries = parseStringResources(File(resDir, "values-ja/strings.xml"))

        assertTrue("values/strings.xml must not be empty", enEntries.isNotEmpty())
        val cjkRegex = Regex("[\u3000-\u303F\u3040-\u30FF\u3400-\u4DBF\u4E00-\u9FFF\uFF00-\uFFEF]")
        val placeholderRegex = Regex("""%(?:\d+\$)?[-#+ 0,(]*\d*(?:\.\d+)?[sdfxXc%]""")

        // Every key must start with spacepro_ and values/ translatable text must be English (no CJK).
        for ((key, entry) in enEntries) {
            assertTrue("key '$key' must start with spacepro_", key.startsWith("spacepro_"))
            assertTrue("English value for '$key' must not be blank", entry.value.isNotBlank())
            if (entry.translatable) {
                assertFalse("English fallback '$key' must not contain CJK: ${entry.value}", cjkRegex.containsMatchIn(entry.value))
            }
        }

        val expectedTranslatableKeys = enEntries.filterValues { it.translatable }.keys
        assertEquals("values-zh/strings.xml key set mismatch", expectedTranslatableKeys, zhEntries.keys)
        assertEquals("values-ja/strings.xml key set mismatch", expectedTranslatableKeys, jaEntries.keys)

        // Format placeholder parity and non-blank translations across en / zh-Hans / ja.
        fun extractPlaceholders(text: String): List<String> =
            placeholderRegex.findAll(text).map { it.value }.filter { it != "%%" }.sorted().toList()

        for (key in expectedTranslatableKeys) {
            val enVal = enEntries.getValue(key).value
            val zhVal = zhEntries.getValue(key).value
            val jaVal = jaEntries.getValue(key).value
            assertTrue("zh-Hans value for '$key' must not be blank", zhVal.isNotBlank())
            assertTrue("ja value for '$key' must not be blank", jaVal.isNotBlank())
            assertEquals("placeholder mismatch in values-zh for '$key'", extractPlaceholders(enVal), extractPlaceholders(zhVal))
            assertEquals("placeholder mismatch in values-ja for '$key'", extractPlaceholders(enVal), extractPlaceholders(jaVal))
        }

        // Verify critical v2 keys exist and carry genuine Chinese localization in values-zh.
        val requiredV2TranslatableKeys = listOf(
            "spacepro_connecting_mac_hub_title",
            "spacepro_local_hub_detected_title",
            "spacepro_connect_mac_hub",
            "spacepro_checking_local_hub",
            "spacepro_password_login_button",
            "spacepro_needs_you_go",
            "spacepro_needs_you_summary",
            "spacepro_nav_assistant",
            "spacepro_nav_inbox",
            "spacepro_nav_todos",
            "spacepro_nav_knowledge",
            "spacepro_nav_usage",
            "spacepro_nav_machines_files",
            "spacepro_nav_extensions",
            "spacepro_nav_full_settings",
            "spacepro_new_agent_session",
            "spacepro_quick_start_prompt",
            "spacepro_starting_agent_session",
            "spacepro_voice_orb_listening_title",
            "spacepro_voice_orb_processing_title",
            "spacepro_voice_orb_ready_title",
            "spacepro_voice_orb_permission_title",
            "spacepro_voice_orb_grant_permission",
            "spacepro_voice_orb_send",
            "spacepro_voice_orb_interrupt",
            "spacepro_voice_orb_aec_active",
            "spacepro_voice_orb_mic_live",
        )
        for (key in requiredV2TranslatableKeys) {
            assertTrue("missing required v2 key in values/strings.xml: $key", key in enEntries)
            val zhText = zhEntries.getValue(key).value
            assertTrue("expected Chinese characters in values-zh for '$key', got '$zhText'", cjkRegex.containsMatchIn(zhText))
        }

        // Verify non-translatable brand & runtime labels exist in values/strings.xml only.
        val requiredBrandKeys = listOf(
            "spacepro_app_name",
            "spacepro_nav_agents",
            "spacepro_runtime_claude",
            "spacepro_runtime_codex",
            "spacepro_runtime_antigravity",
        )
        for (key in requiredBrandKeys) {
            val entry = enEntries[key]
            assertNotNull("missing brand/runtime key: $key", entry)
            assertFalse("brand/runtime key '$key' must be translatable=\"false\"", entry!!.translatable)
            assertFalse("non-translatable key '$key' must not be duplicated in values-zh", key in zhEntries)
            assertFalse("non-translatable key '$key' must not be duplicated in values-ja", key in jaEntries)
        }

        // Verify PXRC-Package-R1001 3-layer 3D launcher icon declarations exist in drawables_3d.xml.
        val iconArrays = parseStringArrays(File(resDir, "values/drawables_3d.xml"))
        assertEquals(
            listOf("@drawable/icon_3d_layer_2", "@drawable/icon_3d_layer_1", "@drawable/icon_3d_layer_0"),
            iconArrays["icon_3d_list"],
        )
        assertEquals(
            listOf("@drawable/icon_3d_sdf_2", "@drawable/icon_3d_sdf_1", "@drawable/icon_3d_sdf_0"),
            iconArrays["icon_sdf_list"],
        )
    }

    // -------------------------------------------------------------------------
    // Helpers
    // -------------------------------------------------------------------------

    private data class StringResourceEntry(val value: String, val translatable: Boolean)

    private fun locateSpaceProResDir(): File {
        val candidates = listOf(
            File("src/main/res"),
            File("spacepro/src/main/res"),
            File("android/spacepro/src/main/res"),
        )
        return candidates.firstOrNull { File(it, "values/strings.xml").isFile }
            ?: error("Could not locate spacepro res directory from working dir ${File(".").absolutePath}")
    }

    private fun parseStringResources(xmlFile: File): Map<String, StringResourceEntry> {
        assertTrue("Expected resource file to exist: ${xmlFile.path}", xmlFile.isFile)
        val doc = DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(xmlFile)
        val nodes = doc.getElementsByTagName("string")
        val result = linkedMapOf<String, StringResourceEntry>()
        for (i in 0 until nodes.length) {
            val el = nodes.item(i) as Element
            val name = el.getAttribute("name")
            assertFalse("duplicate string key '$name' in ${xmlFile.path}", name in result)
            val translatable = el.getAttribute("translatable") != "false"
            result[name] = StringResourceEntry(value = el.textContent, translatable = translatable)
        }
        return result
    }

    private fun parseStringArrays(xmlFile: File): Map<String, List<String>> {
        assertTrue("Expected array resource file to exist: ${xmlFile.path}", xmlFile.isFile)
        val doc = DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(xmlFile)
        val arrays = doc.getElementsByTagName("array")
        val result = linkedMapOf<String, List<String>>()
        for (i in 0 until arrays.length) {
            val el = arrays.item(i) as Element
            val name = el.getAttribute("name")
            val itemNodes = el.getElementsByTagName("item")
            val items = mutableListOf<String>()
            for (j in 0 until itemNodes.length) {
                items += itemNodes.item(j).textContent.trim()
            }
            result[name] = items
        }
        return result
    }

    private suspend fun awaitProbeComplete(
        controller: SpatialAppController,
        timeoutMs: Long = 3_000L,
    ): LocalHubProbeState {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            val current = controller.state.value.localHubProbe
            if (!current.probing) return current
            delay(20)
        }
        return controller.state.value.localHubProbe
    }

    private suspend fun withLoopbackServer(block: suspend (HttpServer, Int) -> Unit) {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val executor = Executors.newCachedThreadPool()
        server.executor = executor
        server.start()
        try {
            block(server, server.address.port)
        } finally {
            server.stop(0)
            executor.shutdownNow()
        }
    }

    private fun respondJson(ex: HttpExchange, status: Int, json: String) {
        val bytes = json.toByteArray(StandardCharsets.UTF_8)
        ex.responseHeaders.set("Content-Type", "application/json; charset=utf-8")
        ex.sendResponseHeaders(status, bytes.size.toLong())
        ex.responseBody.use { it.write(bytes) }
    }

    private fun respondText(ex: HttpExchange, status: Int, text: String) {
        val bytes = text.toByteArray(StandardCharsets.UTF_8)
        ex.responseHeaders.set("Content-Type", "text/plain; charset=utf-8")
        ex.sendResponseHeaders(status, bytes.size.toLong())
        ex.responseBody.use { it.write(bytes) }
    }
}
