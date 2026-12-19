package persona.spacepro

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancel
import persona.spacepro.state.PairingJobs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText
import persona.core.contracts.CoreTextException
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalEvent
import persona.spacepro.hooks.AppFunctionDispatcher
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.remote.HubScreenPage
import persona.spacepro.remote.HubTlsPin
import persona.core.contracts.api.UsageDay
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.PairedHub
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import persona.core.contracts.JsonCodec
import persona.spacepro.pairing.SpaceProPasswordLogin
import persona.spacepro.state.HubWebAccess
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.withPendingInteractions
import persona.spacepro.state.OptimisticMessage
import persona.spacepro.state.OptimisticStatus
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.SecureHubStore
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.VoiceCaptureStatus
import persona.spacepro.state.projectTranscriptRows
import persona.spacepro.ui.SpatialTokens
import persona.spacepro.voice.VoiceRmsMath
import java.net.ConnectException
import java.net.SocketTimeoutException
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.security.MessageDigest
import java.util.Base64

class SpaceProCoreLogicTest {
    @Test fun nativePairingCarriesSavedRoutesForwardOnlyForTheSameHub() {
        val primary = "https://hub.example.com"
        val lan = "http://studio.local:18660"
        val manual = "https://manual.example.com/persona"
        val paired = PairedHub("test-hub", "fixture", null, lan, null, listOf(primary, "$lan/"))
        val saved = SecureHubStore.StoredHub("test-hub", "https://HUB.example.com:443/", "old-fixture", null, null,
            candidates = listOf(manual))
        assertEquals(listOf(lan, primary, manual), SpatialAppController.pairedHubUrls(paired, saved, loopback = false))
        assertEquals(listOf(lan, primary),
            SpatialAppController.pairedHubUrls(paired, saved.copy(hubId = "other-hub"), loopback = false))
        assertFalse(HubScreenPage.isAllowedHubUrl(lan))
    }

    @Test
    fun localeResolverMatchesFirstPreferredLanguageOnly() {
        assertEquals("zh-Hans", SpatialLocale.resolveSystemTag("zh-TW"))
        assertEquals("zh-Hans", SpatialLocale.resolveSystemTag("zh_HK"))
        assertEquals("ja", SpatialLocale.resolveSystemTag("ja-JP"))
        assertEquals("en", SpatialLocale.resolveSystemTag("fr-FR"))
        assertEquals("en", SpatialLocale.resolveSystemTag(null))
        assertEquals("ja", SpatialLocale.resolveEffectiveTag("ja", "zh-CN"))
        assertEquals("zh-Hans", SpatialLocale.resolveEffectiveTag("", "zh-Hant"))
    }

    @Test
    fun pairingParserUsesTlsOutsideLoopbackAndPreservesPinnedQrUpgrade() {
        val lanAltHost = listOf(192, 168, 1, 10).joinToString(".")
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        val validPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest("test-hub-spki".toByteArray()))

        // HTTP LAN primary + fp + tls port upgrades to HTTPS on the TLS port first via HubPairingClient.addresses.
        val lanTlsQr = "persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=tok_demo_123&hub=hub1&fp=$validPin&tls=18661"
        val parsedLanTls = PairingInputParser.parse(lanTlsQr)
        assertNotNull(parsedLanTls)
        assertEquals("https://$lanHost:18661", parsedLanTls!!.url)
        assertEquals(18661, parsedLanTls.tlsPort)
        assertEquals(listOf("http://$lanHost:18660"), parsedLanTls.alternates)
        assertTrue(parsedLanTls.systemOrigins.isEmpty())

        // Reverse-proxied HTTPS hostname + fp + tls port records systemOrigins for public-CA trust.
        val proxyQr = "persona://pair?url=https%3A%2F%2Fhub.example.com&token=tok_demo_123&hub=hub1&fp=$validPin&tls=18661&alt=http%3A%2F%2F$lanAltHost%3A18660"
        val parsed = PairingInputParser.parse(proxyQr +
            "&alt=http%3A%2F%2Fstudio.local%3A18660&alt=http%3A%2F%2Fpublic.example.com%3A18660" +
            "&alt=http%3A%2F%2F127.0.0.1%3A18660")
        assertNotNull(parsed)
        assertEquals("https://hub.example.com:18661", parsed!!.url)
        assertEquals("tok_demo_123", parsed.token)
        assertEquals("hub1", parsed.hubId)
        assertEquals(validPin, parsed.fingerprint)
        assertEquals(listOf("https://hub.example.com", "http://$lanAltHost:18660", "http://studio.local:18660"), parsed.alternates)
        assertEquals(setOf("hub.example.com:443"), parsed.systemOrigins)

        assertNull(PairingInputParser.parse("http://$lanHost:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://studio.local:18660", "manual-tok"))
        assertEquals("http://127.0.0.1:18660", PairingInputParser.normalizeUrl("http://[::ffff:7f00:1]:18660"))
        assertEquals("http://[::1]:18660", PairingInputParser.normalizeUrl("http://[0:0:0:0:0:0:0:1]:18660"))
        assertNotNull(PairingInputParser.parse("https://$lanHost:18662", "manual-tok"))

        assertNull(PairingInputParser.parse("http://public.example.com:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$lanHost.attacker.com:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://127.0.0.1.nip.io:18660", "manual-tok"))
        // Leading-zero IPv4 octets are parsed as octal by Chromium/WHATWG URL and must be rejected.
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val octalRfc1918 = listOf("172", "016", "0", "1").joinToString(".")
        val octalCgnat = listOf("100", "077", "0", "1").joinToString(".")
        val octalLan = listOf("192", "168", "01", "50").joinToString(".")
        assertNull(PairingInputParser.parse("http://$octalTen:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalRfc1918:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalCgnat:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalLan:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[::ffff:$octalTen]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("https://192.0.2.010:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://$octalTen:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://[::ffff:192.0.2.010]:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://[::ffff:$octalTen]:18661", "manual-tok"))
        assertNotNull(PairingInputParser.parse("https://192.0.2.9:18661", "manual-tok"))
        assertNotNull(PairingInputParser.parse("https://[::ffff:192.0.2.9]:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[fd00::1]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[fe80::1]:18660", "manual-tok"))
        assertNotNull(PairingInputParser.parse("https://[fd00::1]:18662", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[2001:db8::1]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("https://hub.example.com", ""))
    }

    @Test
    fun hubScreenPageKeepsTheTokenOutOfTheUrlOnTheHubsOwnTransport() {
        val url = HubScreenPage.url(
            hubBaseUrl = "https://hub.example.com/",
            machineId = "mac-1",
            machineName = "Studio Mac",
        )
        assertEquals("https://hub.example.com/screen/mac-1#name=Studio+Mac&embed=1", url)
        assertFalse(url.contains("token="))
        assertFalse(url.contains("embedded="))
        assertFalse(url.contains("view_only="))

        val fakeSpki = "spki-public-key-bytes-for-test".toByteArray()
        val expectedPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest(fakeSpki))
        assertTrue(HubTlsPin.matchesSpki(fakeSpki, expectedPin))
        assertFalse(HubTlsPin.matchesSpki("other-key".toByteArray(), expectedPin))
        assertFalse(HubTlsPin.matchesSpki(fakeSpki, null))
        assertFalse(HubTlsPin.matchesSpki(fakeSpki, "not-a-valid-pin"))

        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        assertTrue(HubScreenPage.isAllowedHubUrl("https://hub.example.com"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$lanHost:18660"))
        assertTrue(HubScreenPage.isAllowedHubUrl("https://$lanHost:18662"))
        assertTrue(HubScreenPage.isAllowedHubUrl("http://127.0.0.1:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://[fd00::1]:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://public.example.com:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$lanHost.attacker.com:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://127.0.0.1.nip.io:18660"))
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val octalRfc1918 = listOf("172", "016", "0", "1").joinToString(".")
        val octalCgnat = listOf("100", "077", "0", "1").joinToString(".")
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$octalTen:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$octalRfc1918:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://$octalCgnat:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("http://[::ffff:$octalTen]:18660"))
        assertFalse(HubScreenPage.isAllowedHubUrl("https://192.0.2.010:18661"))
        assertFalse(HubScreenPage.isAllowedHubUrl("https://$octalTen:18661"))
        assertFalse(HubScreenPage.isAllowedHubUrl("https://[::ffff:192.0.2.010]:18661"))
        assertTrue(HubScreenPage.isAllowedHubUrl("https://192.0.2.9:18661"))
        assertTrue(HubScreenPage.isAllowedHubUrl("https://[::ffff:192.0.2.9]:18661"))
        assertTrue(HubScreenPage.isSameHubOrigin("https://hub.example.com/screen/m1", "https://hub.example.com:443"))
        assertTrue(
            HubScreenPage.isSameHubOrigin(
                "https://[2001:0db8:0000:0000:0000:0000:0000:0001]:443/screen/m1",
                "https://[2001:db8::1]",
            ),
        )
        assertFalse(HubScreenPage.isSameHubOrigin("https://evil.example.com/screen/m1", "https://hub.example.com"))
        assertFalse(HubScreenPage.isSameHubOrigin("http://hub.example.com/screen/m1", "https://hub.example.com"))
    }

    @Test
    fun transcriptProjectionCollapsesToolsByDefaultAndDeduplicatesEchoedOptimisticMessages() {
        val items = listOf(
            Item(id = "u1", seq = 1, role = "user", kind = "text", text = "Check build", clientMsgId = "cid-1"),
            Item(id = "t1", seq = 2, role = "assistant", kind = "thinking", text = "Planning"),
            Item(id = "t2", seq = 3, role = "assistant", kind = "tool_use", toolName = "Bash", text = "gradle test"),
            Item(id = "t3", seq = 4, role = "assistant", kind = "tool_result", toolName = "Bash", text = "OK"),
            Item(id = "a1", seq = 5, role = "assistant", kind = "text", text = "All tests passed."),
        )
        val optimistic = listOf(
            OptimisticMessage("cid-1", "Check build", OptimisticStatus.Delivered),
            OptimisticMessage("cid-2", "Ship it", OptimisticStatus.Processing),
        )
        val rows = projectTranscriptRows(items, optimistic)
        assertEquals(4, rows.size)
        assertTrue(rows[0] is TranscriptRow.MessageRow)
        val toolGroup = rows[1] as TranscriptRow.ToolGroupRow
        assertEquals(3, toolGroup.steps.size)
        assertEquals("All tests passed.", (rows[2] as TranscriptRow.MessageRow).text)
        val pendingRow = rows[3] as TranscriptRow.MessageRow
        assertEquals("Ship it", pendingRow.text)
        assertEquals(OptimisticStatus.Processing, pendingRow.optimisticStatus)
    }

    @Test
    fun transcriptProjectionStripsEchoedPhotoBlocks() {
        val path = "/Users/me/uploads/2026-12-03/photo-1.jpg"
        val items = listOf(
            Item(id = "u1", seq = 1, role = "user", kind = "text", clientMsgId = "cid-1",
                text = "What is this?\n\n<attached_images>\n$path\n</attached_images>"),
            Item(id = "u2", seq = 2, role = "user", kind = "text", clientMsgId = "cid-2",
                text = "Please look at the image\n\n<attached_images>\n$path\n</attached_images>"),
        )
        val optimistic = listOf(
            OptimisticMessage("cid-1", "What is this?", OptimisticStatus.Delivered, photoPaths = listOf(path)),
            OptimisticMessage("cid-3", "", OptimisticStatus.Processing, photoPaths = listOf(path)),
        )
        val rows = projectTranscriptRows(items, optimistic).map { it as TranscriptRow.MessageRow }
        assertEquals(listOf("u1", "u2", "opt-cid-3"), rows.map { it.stableId })
        assertEquals("What is this?", rows[0].text)
        assertEquals(1, rows[0].imageCount)
        assertEquals("Please look at the image", rows[1].text)
        assertTrue(rows.none { "attached_images" in it.text })
        assertEquals(1, rows[2].imageCount)
    }

    @Test
    fun needsYouOrderingSortsOldestFirstAndExcludesMirrorsAndSupervisorHeld() {
        val state = SpatialUiState(
            pendingInteractions = listOf(
                Interaction(id = "newer", kind = "permission", createdAt = "2026-12-03T02:10:00Z"),
                Interaction(id = "mirror", kind = "permission", createdAt = "2026-12-03T02:01:00Z", mirrorOf = "older"),
                Interaction(id = "held", kind = "permission", createdAt = "2026-12-03T02:02:00Z", delegating = true),
                Interaction(id = "older", kind = "plan", createdAt = "2026-12-03T02:05:00Z"),
            ),
        )
        assertEquals(2, state.needsYouCount)
        assertEquals(listOf("older", "newer"), state.actionableInteractions.map { it.id })
    }

    @Test
    fun immediateAndSupersededPairingCallbacksHonorTheRegisteredJob() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val pairing = PairingJobs(Any())
        val attempts = mutableListOf<Job>()
        val committed = mutableListOf<Int>()
        try {
            repeat(2) { index ->
                pairing.start(scope) { attempt ->
                    attempts += attempt
                    pairing.whileCurrent(attempt) { committed += index }
                    awaitCancellation()
                }
            }
            assertTrue(attempts.first().isCancelled)
            pairing.whileCurrent(attempts.first()) { committed += 10 }
            pairing.whileCurrent(attempts.last()) { committed += 2 }
            pairing.cancel()
            assertTrue(attempts.last().isCancelled)
            pairing.whileCurrent(attempts.last()) { committed += 20 }
            assertEquals(listOf(0, 1, 2), committed)
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun reviewerPreservesCurrentRequestThenAdvancesToOldestRemainingSession() {
        val first = Interaction(id = "first", machineId = "one", sessionId = "a", kind = "permission", createdAt = "2026-12-02T00:00:00Z")
        val second = first.copy(id = "second", sessionId = "b", createdAt = "2026-12-02T01:00:00Z")
        val state = SpatialUiState(
            pendingInteractions = listOf(second, first),
            selectedAgentSessionKey = second.sessionKey,
            subwindowMode = SubwindowMode.NeedsYouReviewer(second.id),
        )
        assertEquals(SubwindowMode.NeedsYouReviewer(second.id), state.withPendingInteractions(listOf(first, second)).subwindowMode)
        val advanced = state.withPendingInteractions(listOf(first))
        assertEquals(SubwindowMode.NeedsYouReviewer(first.id), advanced.subwindowMode)
        assertEquals(first.sessionKey, advanced.selectedAgentSessionKey)
        assertEquals(SubwindowMode.NeedsYouReviewer(null), advanced.withPendingInteractions(emptyList()).subwindowMode)
    }

    @Test
    fun picoOsHooksExposeOnlySafeNavigationAndLocalDemoFunctions() {
        val ids = PicoOsHooks.declaredFunctions.map { it.id }
        assertTrue("persona.open_assistant" in ids)
        assertTrue("persona.open_agent_window" in ids)
        assertTrue("persona.open_remote_screen" in ids)
        assertTrue("persona.start_qr_pairing" in ids)
        assertTrue(PicoOsHooks.declaredFunctions.all { it.safetyTier in setOf("navigation", "local_demo") })
        assertTrue(PicoOsHooks.declaredFunctions.all { it.methodName in AppFunctionDispatcher.methodNames.values })
    }

    @Test
    fun spatialErgonomicsTokensSatisfyVisionOsAndPicoOs6Minimums() {
        assertTrue(SpatialTokens.HitMin.value >= 60f)
        assertTrue(SpatialTokens.GapMin.value >= 16f)
        assertTrue(SpatialTokens.DestructiveGap.value >= 24f)
        assertTrue(SpatialTokens.BodyFontSize.value >= 17f)
        assertTrue(SpatialTokens.MetaFontSize.value >= 14f)
        assertEquals(SpatialTokens.WindowRadius.value - SpatialTokens.CardInset.value, SpatialTokens.CardRadius.value)
    }

    @Test
    fun liveTerminalEventsUpdateScrollbackSnapshotClampBoundsAndHandleStreamEnd() {
        val controller = SpatialAppController()
        val key = SessionKey("mac-1", "sess-live")
        val payload = Base64.getEncoder().encodeToString("$ echo ready\r\nready\r\n".toByteArray())
        controller.applyTerminalEvent(
            TerminalEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                full = true,
                cols = 999_999,
                rows = 999_999,
                data = payload,
            ),
        )
        val liveSnap = controller.state.value.terminalSnapshots[key]
        assertNotNull(liveSnap)
        assertTrue(liveSnap!!.isLive)
        assertEquals(1000, liveSnap.cols)
        assertEquals(1000, liveSnap.rows)
        assertTrue(liveSnap.lines.any { it.contains("ready") })

        controller.applyTerminalEvent(
            TerminalEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                error = "stream closed",
            ),
        )
        val endedSnap = controller.state.value.terminalSnapshots[key]
        assertNotNull(endedSnap)
        assertFalse(endedSnap!!.isLive)
        assertEquals("stream closed", controller.state.value.bannerNotice)
    }

    @Test
    fun remoteScreenTargetsIsolateMachinesIndependently() {
        val targetA = RemoteScreenTarget(machineId = "mac-a", machineName = "Studio A", viewOnly = true)
        val targetB = RemoteScreenTarget(machineId = "mac-b", machineName = "Studio B", viewOnly = false)
        val state = SpatialUiState(
            remoteScreenTargets = mapOf("mac-a" to targetA, "mac-b" to targetB),
            activeRemoteScreenMachineId = "mac-b",
        )
        assertEquals("mac-b", state.remoteScreenTarget?.machineId)
        assertEquals(true, state.remoteScreenTargets["mac-a"]?.viewOnly)
        assertEquals(false, state.remoteScreenTargets["mac-b"]?.viewOnly)
    }

    @Test
    fun needsYouTransitionsAndResolutionUnsubscribeTerminalsAndDepartedSessions() {
        val controller = SpatialAppController()
        val sessionA = SessionKey("mac-1", "agent-a")
        val sessionB = SessionKey("mac-1", "agent-b")
        val interactionA = Interaction(
            id = "int-a",
            machineId = sessionA.machineId,
            sessionId = sessionA.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:00:00Z",
        )
        val interactionB = Interaction(
            id = "int-b",
            machineId = sessionB.machineId,
            sessionId = sessionB.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:05:00Z",
        )
        controller.seedTestStateForTest(
            state = SpatialUiState(
                selectedAgentSessionKey = sessionA,
                subwindowMode = SubwindowMode.AgentInspector(sessionA, SubwindowTab.Terminal),
                pendingInteractions = listOf(interactionA, interactionB),
            ),
            subscribed = setOf(sessionA),
            activeTerminals = setOf(sessionA),
        )

        // Switching AgentInspector(sessionA) -> NeedsYouReviewer on the same sessionA must drop the terminal stream.
        controller.reviewNextNeedsYou()
        assertEquals(SubwindowMode.NeedsYouReviewer("int-a"), controller.state.value.subwindowMode)
        assertFalse(sessionA in controller.activeTerminalSessionsSnapshot())
        assertTrue(sessionA in controller.subscribedSessionsSnapshot())

        // Resolving int-a advances reviewer to int-b on sessionB and unsubscribes departed sessionA.
        controller.applyInteractionResolvedForTest("int-a")
        assertEquals(SubwindowMode.NeedsYouReviewer("int-b"), controller.state.value.subwindowMode)
        assertFalse(sessionA in controller.subscribedSessionsSnapshot())
        assertFalse(sessionA in controller.activeTerminalSessionsSnapshot())
        assertTrue(sessionB in controller.subscribedSessionsSnapshot())

        // Resolving the final interaction clears reviewer to null and unsubscribes sessionB cleanly.
        controller.applyInteractionResolvedForTest("int-b")
        assertEquals(SubwindowMode.NeedsYouReviewer(null), controller.state.value.subwindowMode)
        assertTrue(controller.subscribedSessionsSnapshot().isEmpty())
        assertTrue(controller.activeTerminalSessionsSnapshot().isEmpty())

        // Teardown via exitDemo bumps lifecycleGen monotonically.
        val beforeGen = controller.currentLifecycleGenForTest()
        controller.exitDemo()
        assertTrue(controller.currentLifecycleGenForTest() > beforeGen)
    }

    @Test
    fun reconnectKeepsCachedMainAssistantWhenInboxIsUnavailable() {
        val controller = SpatialAppController()
        val secondary = Session(machineId = "desktop", sessionId = "secondary", assistant = true)
        val main = secondary.copy(sessionId = "main")
        controller.reconcileLiveSnapshotForTest(mainAssistantId = main.sessionId)
        controller.reconcileLiveSnapshotForTest(sessions = listOf(secondary, main))
        assertEquals(main.key, controller.state.value.selectedAssistantSessionKey)
    }

    @Test
    fun failedInteractionsFetchPreservesReviewerWhileSuccessfulEmptyClearsAndHardeningHelpersHold() {
        val controller = SpatialAppController()
        val sessionA = SessionKey("mac-1", "agent-a")
        val interactionA = Interaction(
            id = "int-a",
            machineId = sessionA.machineId,
            sessionId = sessionA.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:00:00Z",
        )
        controller.seedTestStateForTest(
            state = SpatialUiState(
                selectedAgentSessionKey = sessionA,
                subwindowMode = SubwindowMode.NeedsYouReviewer("int-a"),
                pendingInteractions = listOf(interactionA),
            ),
            subscribed = setOf(sessionA),
            activeTerminals = emptySet(),
        )

        // Failed interactions() fetch (null) must NOT clear NeedsYouReviewer or drop its subscription.
        controller.reconcileLiveSnapshotForTest(machines = null, sessions = null, interactions = null)
        assertEquals(SubwindowMode.NeedsYouReviewer("int-a"), controller.state.value.subwindowMode)
        assertEquals(1, controller.state.value.pendingInteractions.size)
        assertTrue(sessionA in controller.subscribedSessionsSnapshot())

        // Successful empty interactions() fetch clears stale NeedsYouReviewer and prunes its subscription.
        controller.reconcileLiveSnapshotForTest(machines = null, sessions = null, interactions = emptyList())
        assertEquals(SubwindowMode.NeedsYouReviewer(null), controller.state.value.subwindowMode)
        assertTrue(controller.state.value.pendingInteractions.isEmpty())
        assertFalse(sessionA in controller.subscribedSessionsSnapshot())

        // Merging slow HTTP snapshot with newer WS items preserves both sorted by seq.
        val wsNewer = listOf(
            Item(id = "i2", seq = 2, role = "assistant", kind = "text", text = "live ws"),
            Item(id = "i3", seq = 3, role = "assistant", kind = "text", text = "newest ws"),
        )
        val httpOlder = listOf(
            Item(id = "i1", seq = 1, role = "user", kind = "text", text = "first"),
            Item(id = "i2", seq = 2, role = "assistant", kind = "text", text = "live ws"),
        )
        val merged = SpatialAppController.mergeSessionItems(wsNewer, httpOlder)
        assertEquals(listOf("i1", "i2", "i3"), merged.map { it.id })

        // Restored sessions keep usable LAN routes for the native connection.
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val filtered = SpatialAppController.filterAllowedHubUrls(
            address = "http://public.example.com:18660",
            candidates = listOf(
                "http://$octalTen:18660",
                "https://192.0.2.010:18661",
                "https://hub.example.com:18661",
                "http://$lanHost:18660",
                "http://localhost:18660",
            ),
        )
        assertEquals(listOf("https://hub.example.com:18661", "http://$lanHost:18660", "http://localhost:18660"), filtered)
    }

    @Test
    fun loopbackAutoPairingDetectionRewriteAndOpaqueAddressValidation() {
        val validPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest("loopback-spki".toByteArray()))
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")

        val loopbackTlsUri = "persona://pair?url=http%3A%2F%2F127.0.0.1%3A18660&token=jp_test_123&hub=hub-local&fp=$validPin&tls=18662"
        val parsedLoopback = PairingInputParser.parse(loopbackTlsUri)
        assertNotNull(parsedLoopback)
        assertTrue(PairingInputParser.isLoopbackPairing(parsedLoopback!!))
        assertEquals("https://127.0.0.1:18662", parsedLoopback.url)
        assertTrue("http://127.0.0.1:18660" in parsedLoopback.alternates)
        assertFalse(parsedLoopback.toString().contains("jp_test_123"))

        val loopbackHttpOnly = PairingInputParser.parse("http://127.0.0.1:18660", "jp_test_456")
        assertNotNull(loopbackHttpOnly)
        assertTrue(PairingInputParser.isLoopbackPairing(loopbackHttpOnly!!))

        val wrongPortLoopback = PairingInputParser.parse("http://127.0.0.1:9999", "jp_test_456")
        assertNotNull(wrongPortLoopback)
        assertFalse(PairingInputParser.isLoopbackPairing(wrongPortLoopback!!))
        assertFalse(PairingInputParser.isSilentAutoPairAllowed(wrongPortLoopback, explicitAutoPair = false))
        assertTrue(PairingInputParser.isSilentAutoPairAllowed(wrongPortLoopback, explicitAutoPair = true))

        val lanUri = "persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=jp_test_123&hub=hub-lan&fp=$validPin&tls=18662"
        val parsedLan = PairingInputParser.parse(lanUri)
        assertNotNull(parsedLan)
        assertFalse(PairingInputParser.isLoopbackPairing(parsedLan!!))
        // Non-loopback hubs must NEVER bypass confirmation even if an external intent sets EXTRA_AUTO_PAIR=true.
        assertFalse(PairingInputParser.isSilentAutoPairAllowed(parsedLan, explicitAutoPair = true))

        val remoteUri = "persona://pair?url=https%3A%2F%2Fhub.example.com%3A18662&token=jp_remote_123&hub=hub-rem&fp=$validPin"
        val parsedRemote = PairingInputParser.parse(remoteUri)
        assertNotNull(parsedRemote)
        assertFalse(PairingInputParser.isSilentAutoPairAllowed(parsedRemote!!, explicitAutoPair = true))
        assertTrue(PairingInputParser.isSilentAutoPairAllowed(parsedLoopback, explicitAutoPair = false))

        val stored = SecureHubStore.StoredHub(
            hubId = "hub-local",
            address = "http://127.0.0.1:18660",
            token = "jd_secret_device_token",
            fingerprint = validPin,
            deviceId = "dev_123",
        )
        assertFalse(stored.toString().contains("jd_secret_device_token"))

        val rewritten = PairingInputParser.rewriteToLoopback(lanUri)
        assertNotNull(rewritten)
        val parsedRewritten = PairingInputParser.parse(rewritten!!)
        assertNotNull(parsedRewritten)
        assertTrue(PairingInputParser.isLoopbackPairing(parsedRewritten!!))
        assertEquals("https://127.0.0.1:18662", parsedRewritten.url)
        assertTrue("http://127.0.0.1:18660" in parsedRewritten.alternates)
        assertTrue("https://$lanHost:18662" in parsedRewritten.alternates)
        assertTrue("http://$lanHost:18660" in parsedRewritten.alternates)
        assertNull(PairingInputParser.rewriteToLoopback("https://example.com/not-a-pair-uri"))

        // OPAQUE HTTPS hub address validation rejects cleartext HTTP, octal IPv4, and query/userinfo injection.
        assertNotNull(SpaceProPasswordLogin.normalizeHttpsHubAddress("https://hub.example.com"))
        assertNull(SpaceProPasswordLogin.normalizeHttpsHubAddress("http://127.0.0.1:18660"))
        assertNull(SpaceProPasswordLogin.normalizeHttpsHubAddress("https://010.0.0.1"))
        assertNull(SpaceProPasswordLogin.normalizeHttpsHubAddress("https://user:pass@hub.example.com"))
        assertNull(SpaceProPasswordLogin.normalizeHttpsHubAddress("https://hub.example.com?x=1"))
    }

    @Test
    fun voiceRmsMathComputesRealPcmEnvelopeAndControllerHasNoBooleanStub() {
        val silence = ShortArray(320) { 0 }
        assertEquals(0f, VoiceRmsMath.computeNormalizedRms(silence, silence.size), 0.001f)
        assertFalse(VoiceRmsMath.isSpeechEnergy(0f))

        val quietSpeech = ShortArray(320) { idx -> if (idx % 2 == 0) 900 else -900 }
        val quietRms = VoiceRmsMath.computeNormalizedRms(quietSpeech, quietSpeech.size)
        assertTrue("expected quiet speech in (0.2, 0.8), got $quietRms", quietRms in 0.2f..0.8f)
        assertTrue(VoiceRmsMath.isSpeechEnergy(quietRms))

        val loudSpeech = ShortArray(320) { idx -> if (idx % 2 == 0) 18_000 else -18_000 }
        val loudRms = VoiceRmsMath.computeNormalizedRms(loudSpeech, loudSpeech.size)
        assertTrue("expected loud speech > quiet speech ($loudRms vs $quietRms)", loudRms > quietRms)
        assertTrue(loudRms <= 1f)

        val attackStep = VoiceRmsMath.smoothEnvelope(0f, 1f)
        val releaseStep = VoiceRmsMath.smoothEnvelope(1f, 0f)
        assertTrue("attack should rise faster than release decays", attackStep > (1f - releaseStep))

        val bands = VoiceRmsMath.pushWaveformBand(emptyList(), 0.72f)
        assertEquals(VoiceRmsMath.WAVEFORM_BAND_COUNT, bands.size)
        assertEquals(0.72f, bands.last(), 0.001f)

        assertEquals("hello world", VoiceRmsMath.appendTranscript("hello", "world"))
        assertEquals("hello world", VoiceRmsMath.appendTranscript("hello world", "world"))

        // Calling toggleVoiceListening() without Android RECORD_AUDIO permission must NOT flip voiceListening to true.
        val controller = SpatialAppController()
        controller.toggleVoiceListening()
        assertFalse(controller.state.value.voiceListening)
        assertEquals(VoiceCaptureStatus.PermissionRequired, controller.state.value.voiceState.status)
        assertTrue(controller.state.value.voiceState.permissionRequired)
    }

    @Test
    fun hubWebAccessPrefersLoopbackHttpForWebViewAndRedactsBearerTokens() {
        val validPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest("web-spki".toByteArray()))
        val loopbackWeb = SpatialAppController.resolveHubWebAccess(
            liveUrl = "https://127.0.0.1:18662",
            allAllowedUrls = listOf("https://127.0.0.1:18662", "http://127.0.0.1:18660"),
            token = "jd_secret_live_token",
            fingerprint = validPin,
            systemOrigins = emptySet(),
        )
        assertNotNull(loopbackWeb)
        assertEquals("http://127.0.0.1:18660", loopbackWeb!!.hubUrl)
        assertTrue(loopbackWeb.loopbackPreferred)
        assertTrue(loopbackWeb.systemTrusted)
        assertFalse(loopbackWeb.toString().contains("jd_secret_live_token"))

        for (dest in HubWebDestination.entries) {
            val built = SpatialAppController.buildAuthenticatedWebUrl(loopbackWeb, dest.routePath)
            assertNotNull("destination ${dest.name} must build valid URL", built)
            assertEquals("http://127.0.0.1:18660${dest.routePath}", built)
            assertFalse(built!!.contains("token="))
            assertFalse(built.contains("jd_secret"))
        }
        assertNull(SpatialAppController.buildAuthenticatedWebUrl(loopbackWeb, "//evil.example.com/steal"))
        assertNull(SpatialAppController.buildAuthenticatedWebUrl(loopbackWeb, "https://evil.example.com"))

        val remoteWeb = SpatialAppController.resolveHubWebAccess(
            liveUrl = "https://hub.example.com:18662",
            allAllowedUrls = listOf("https://hub.example.com:18662"),
            token = "jd_remote_token",
            fingerprint = validPin,
            systemOrigins = emptySet(),
        )
        assertNotNull(remoteWeb)
        assertEquals("https://hub.example.com:18662", remoteWeb!!.hubUrl)
        assertEquals(validPin, remoteWeb.hubFingerprint)
        assertFalse(remoteWeb.systemTrusted)

        val prioritized = SpatialAppController.prioritizeLoopbackUrls(
            listOf("https://hub.example.com:18662", "http://127.0.0.1:18660", "https://127.0.0.1:18662"),
        )
        assertEquals(
            listOf("http://127.0.0.1:18660", "https://127.0.0.1:18662", "https://hub.example.com:18662"),
            prioritized,
        )
    }

    @Test
    fun hubParityParsersAndAgentTreeGroupByComputerRepoAndWorktree() {
        val health = SpatialAppController.parseLocalHealthPayload(
            endpoint = "http://127.0.0.1:18660",
            bodyText = """{"ok":true,"hub_id":"hub-mac","hub_name":"Studio Mac","version":"0.9.1","tls_port":18662}""",
        )
        assertTrue(health.detected)
        assertEquals("hub-mac", health.hubId)
        assertEquals("Studio Mac", health.hubName)
        assertEquals(18662, health.tlsPort)

        val inboxJson = JsonCodec.parseToJsonElement(
            """{"items":[{"id":"in1","title":"PR review","summary":"Check build","source":"lark","unread":true,"done":false},{"id":"in2","title":"Done note","done":true}]}""",
        ).jsonObject
        val inbox = SpatialAppController.parseInboxItems(inboxJson)
        assertEquals(2, inbox.size)
        assertEquals("PR review", inbox[0].title)
        assertFalse(inbox[0].done)
        assertTrue(inbox[1].done)

        val dirJson = JsonCodec.parseToJsonElement(
            """{"directions":[{"id":"d1","name":"Space Pro","running":true,"counts":{"needs_you":2,"working":3},"tasks":[{"id":"t1"},{"id":"t2"}]}]}""",
        ).jsonObject
        val dirs = SpatialAppController.parseDirectionSummaries(dirJson)
        assertEquals(1, dirs.size)
        assertEquals("Space Pro", dirs[0].name)
        assertEquals(2, dirs[0].needsYouCount)
        assertEquals(2, dirs[0].totalTasks)

        val usage = SpatialAppController.summarizeTokenUsage(
            days = listOf(
                UsageDay(date = "2026-12-01", input = 1_000, output = 500, requests = 4),
                UsageDay(date = "2026-12-02", input = 2_000, output = 1_000, requests = 6),
            ),
            activeWindowsCount = 2,
        )
        assertEquals(3_000L, usage.todayTokens)
        assertEquals(4_500L, usage.last7DaysTokens)
        assertEquals(6, usage.todayRequests)
        assertEquals(2, usage.activeWindowsCount)

        val machine = Machine(id = "mac-studio", name = "Studio Mac", online = true)
        val assistantSession = Session(machineId = "mac-studio", sessionId = "assist-1", assistant = true, title = "Main")
        val agentSession = Session(
            machineId = "mac-studio",
            sessionId = "claude-1",
            assistant = false,
            agent = "claude",
            title = "Fix auto-pair",
            cwd = "/workspace/persona",
            repoRoot = "/workspace/persona",
            worktree = "/workspace/persona",
            branch = "fix/spacepro-host-pairing-hardening",
            state = "needs_you",
        )
        val state = SpatialUiState(
            machines = listOf(machine),
            sessions = listOf(assistantSession, agentSession),
            pendingInteractions = listOf(
                Interaction(id = "ix-a", machineId = "mac-studio", sessionId = "assist-1", kind = "question", createdAt = "2026-12-03T01:00:00Z"),
                Interaction(id = "ix-b", machineId = "mac-studio", sessionId = "claude-1", kind = "permission", createdAt = "2026-12-03T01:05:00Z"),
            ),
        )
        assertEquals(1, state.assistantNeedsYouCount)
        assertEquals(1, state.agentNeedsYouCount)
        assertEquals(2, state.needsYouCount)
        assertEquals(1, state.agentTree.size)
        val tree = state.agentTree.first()
        assertEquals("Studio Mac", tree.machineName)
        assertEquals(1, tree.needsYouCount)
        assertEquals("persona", tree.repos.first().repoLabel)
        assertEquals("persona (fix/spacepro-host-pairing-hardening)", tree.repos.first().worktrees.first().worktreeLabel)
        assertEquals(listOf(agentSession), tree.repos.first().worktrees.first().sessions)

        assertEquals("agy", SpatialAppController.normalizeQuickAgentId("Antigravity"))
        assertEquals("codex", SpatialAppController.normalizeQuickAgentId("codex-cli"))
        assertEquals("claude", SpatialAppController.normalizeQuickAgentId("claude-code"))

        val backController = SpatialAppController()
        backController.seedTestStateForTest(
            SpatialUiState(
                settingsOpen = true,
                activeWebDestination = HubWebDestination.Knowledge,
                subwindowMode = SubwindowMode.PicoHooks,
            ),
        )
        assertTrue(backController.handleBackNavigation())
        assertEquals(SubwindowMode.None, backController.state.value.subwindowMode)
        assertTrue(backController.handleBackNavigation())
        assertFalse(backController.state.value.settingsOpen)
        assertTrue(backController.handleBackNavigation())
        assertNull(backController.state.value.activeWebDestination)
        assertFalse(backController.handleBackNavigation())
    }

    @Test
    fun localizedErrorAndCoreTextSanitizationNeverLeaksJavaClassNames() {
        assertEquals("core_err_start_rejected", SpatialAppController.formatCoreText(CoreText.of(CoreText.Key.StartRejected), "zh-Hans"))
        assertEquals("core_err_start_rejected", SpatialAppController.formatCoreText(CoreText.of(CoreText.Key.StartRejected), "ja"))
        assertEquals("core_err_start_rejected", SpatialAppController.formatCoreText(CoreText.of(CoreText.Key.StartRejected), "en"))
        assertEquals("Custom hub refusal", SpatialAppController.formatCoreText(CoreText.plain("Custom hub refusal"), "zh-Hans"))

        // Canonical pairing codes are preserved verbatim for UI localizedPairingError() lookup.
        assertEquals("password_login_disabled", SpatialAppController.formatPairingFailure(IllegalStateException("password_login_disabled"), "zh-Hans"))
        assertEquals("invalid_https_address", SpatialAppController.formatPairingFailure(IllegalStateException("invalid_https_address"), "ja"))

        // Raw network / JVM exceptions map to canonical hub_err_* / core_err_* codes resolved from strings.xml.
        val zhConnect = SpatialAppController.formatPairingFailure(ConnectException("failed to connect to /127.0.0.1:18660"), "zh-Hans")
        assertEquals("hub_err_connection_refused", zhConnect)
        assertFalse(zhConnect.contains("ConnectException"))

        assertEquals("hub_err_timeout", SpatialAppController.formatUserFacingError(SocketTimeoutException(), "zh-Hans"))
        assertEquals("hub_err_certificate_mismatch", SpatialAppController.formatUserFacingError(HubFailure(HubError.CertificateMismatch), "ja"))
        assertEquals("hub_err_pairing_expired", SpatialAppController.formatUserFacingError(HubFailure(HubError.PairingExpired), "zh-Hans"))

        // Hub-localized plain-language userMessage is passed through verbatim.
        val hubLocalized = SpatialAppController.formatUserFacingError(
            HubFailure(HubError.Server, userMessage = "Workstation offline — wake it to continue"),
            "zh-Hans",
        )
        assertEquals("Workstation offline — wake it to continue", hubLocalized)

        assertEquals("hub_err_transport", SpatialAppController.formatUserFacingError(RuntimeException(), "zh-Hans"))
        assertEquals("hub_err_server", SpatialAppController.formatUserFacingError(IllegalStateException("http_503"), "zh-Hans"))
        assertEquals(
            "core_err_api_rate_limited",
            SpatialAppController.formatUserFacingError(
                CoreTextException(CoreText.of(CoreText.Key.ApiRateLimited)),
                "zh-Hans",
            ),
        )

        // Non-5xx server-worded refusal codes pass through localized messages across all locales; 5xx/blank fall back.
        for ((code, message) in listOf(
            "busy" to "目标对话正忙，请稍后重试。",
            "conversation_busy" to "对话正在处理中，请稍后再试。",
            "compacting" to "会話の圧縮中です。しばらくしてから再試行してください。",
            "handoff_target_unavailable" to "目标会话已不可用，未转交。",
        )) {
            assertEquals(
                message,
                SpatialAppController.formatUserFacingError(
                    HubFailure(HubError.Server, message, status = 409, code = code, delivered = "none"),
                    "zh-Hans",
                ),
            )
            assertEquals(
                "hub_err_server",
                SpatialAppController.formatUserFacingError(
                    HubFailure(HubError.Server, "raw 5xx diagnostic", status = 502, code = code, delivered = "none"),
                    "zh-Hans",
                ),
            )
            assertEquals(
                "hub_err_server",
                SpatialAppController.formatUserFacingError(
                    HubFailure(HubError.Server, "   ", status = 409, code = code, delivered = "none"),
                    "zh-Hans",
                ),
            )
            assertEquals(
                "Studio is busy",
                SpatialAppController.formatUserFacingError(
                    HubFailure(HubError.Server, message, status = 409, code = code, delivered = "none", userMessage = "Studio is busy"),
                    "zh-Hans",
                ),
            )
        }

        // Dedicated node/delivery codes map cleanly without leaking raw 5xx diagnostics.
        assertEquals(
            "hub_err_computer_offline",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "rpc: closed", status = 503, code = "node_unreachable", delivered = "none"),
                "zh-Hans",
            ),
        )
        assertEquals(
            "hub_err_computer_reconnecting",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "reconnecting", status = 503, code = "node_reconnecting", delivered = "none"),
                "zh-Hans",
            ),
        )
        assertEquals(
            "hub_err_unknown",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "rpc: timeout", status = 502, code = "assistant_in_doubt", delivered = "unknown"),
                "en",
            ),
        )
        // assistant_in_doubt with omitted delivered still maps to hub_err_unknown.
        assertEquals(
            "hub_err_unknown",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "rpc: uncertain", status = 502, code = "assistant_in_doubt", delivered = null),
                "en",
            ),
        )
        // 409 busy with delivered == "unknown" prioritizes delivery uncertainty over server message.
        assertEquals(
            "hub_err_unknown",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "Conversation is busy", status = 409, code = "busy", delivered = "unknown"),
                "en",
            ),
        )
        // English locale must NEVER leak 5xx internal or 5xx busy raw diagnostics.
        assertEquals(
            "hub_err_server",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "Database pool exhausted", status = 500, code = "internal", delivered = "none"),
                "en",
            ),
        )
        assertEquals(
            "hub_err_server",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "Upstream worker crashed", status = 502, code = "internal", delivered = "none"),
                "en",
            ),
        )
        assertEquals(
            "hub_err_server",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.Server, "Node busy diagnostic", status = 502, code = "busy", delivered = "none"),
                "en",
            ),
        )
        assertEquals(
            "hub_err_pairing_expired",
            SpatialAppController.formatUserFacingError(
                HubFailure(HubError.PairingExpired, "expired", status = 401, code = "pairing_expired", delivered = "unknown"),
                "zh-Hans",
            ),
        )
    }
}
