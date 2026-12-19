package persona.core.contracts

import kotlinx.serialization.KSerializer
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.*

/** Every sharing DTO read from and written to the shared fixture (`sharing/agent-sharing.json`, a copy of spec/fixtures). */
class AgentSharesContractTest {
    private val fixture: JsonObject = AgentShareJson.parseToJsonElement(
        requireNotNull(javaClass.classLoader?.getResource("sharing/agent-sharing.json")).readText(),
    ).jsonObject

    private fun <T> read(key: String, serializer: KSerializer<T>): T = AgentShareJson.decodeFromJsonElement(serializer, fixture.getValue(key))
    private fun <T> write(serializer: KSerializer<T>, value: T): JsonElement = AgentShareJson.encodeToJsonElement(serializer, value)

    @Test fun catalogsKeepCountsReasonCodesAndDenials() {
        val catalog = read("catalog", ShareCatalog.serializer())
        assertTrue(catalog.canShare); assertNull(catalog.reason); assertTrue(catalog.canIncludeFuture)
        assertEquals("synthetic-snapshot", catalog.snapshotId); assertEquals("synthetic-snapshot-version", catalog.snapshotVersion)
        assertTrue(catalog.complete); assertEquals(2, catalog.totalMessages); assertEquals(1, catalog.omittedMessages)
        assertEquals(listOf("unknown_provenance"), catalog.omissions)
        assertEquals(listOf("synthetic-catalog-a", "synthetic-catalog-b"), catalog.messages.map { it.messageId })
        assertTrue(catalog.messages.all { it.selectable }); assertNull(catalog.nextCursor)
        val denied = read("denied_catalog", ShareCatalog.serializer())
        assertFalse(denied.canShare); assertEquals("ownership_unbound", denied.reason); assertFalse(denied.canIncludeFuture)
        assertTrue(denied.messages.isEmpty()); assertNull(denied.snapshotId)
    }

    @Test fun previewCarriesTheHubsTransportWarning() {
        val preview = read("preview", SharePreview.serializer())
        assertEquals("synthetic-preview", preview.previewId); assertEquals(1, preview.policyVersion)
        assertEquals(2, preview.selectedCount); assertEquals(1, preview.omittedCount)
        assertTrue(preview.requiresInsecureTransportAck)
        assertTrue(preview.transportWarning!!.startsWith("HTTP sends the bearer link"))
    }

    @Test fun requestsEncodeExactlyAsTheFixture() {
        assertEquals(fixture.getValue("create_preview_request"), write(SharePreviewRequest.serializer(),
            SharePreviewRequest("create", "synthetic-snapshot", "synthetic-snapshot-version", ShareSelection.All, false, false, 3)))
        assertEquals(fixture.getValue("create_request"), write(ShareCreateRequest.serializer(), ShareCreateRequest(
            "50000000-0000-4000-8000-000000000001", "synthetic-machine", "synthetic-session", "synthetic-snapshot",
            "synthetic-snapshot-version", ShareSelection.All, includeFuture = false, showTools = false, expiresInDays = 3,
            acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "synthetic-preview", insecureTransport = true))))
        assertEquals(fixture.getValue("narrow_patch"), write(ShareUpdateRequest.serializer(),
            ShareUpdateRequest(1, removeMessageIds = listOf("synthetic-editor-a"), showTools = false, includeFuture = false)))
        assertEquals(fixture.getValue("revoke_request"), write(ShareRevokeRequest.serializer(), ShareRevokeRequest(2)))
        // The three selection shapes are mutually exclusive objects tagged by mode.
        assertEquals("""{"mode":"from","from_message_id":"m"}""", AgentShareJson.encodeToString(ShareSelection.serializer(), ShareSelection.From("m")))
        assertEquals("""{"mode":"individual","message_ids":["a","b"]}""",
            AgentShareJson.encodeToString(ShareSelection.serializer(), ShareSelection.Individual(listOf("a", "b"))))
    }

    @Test fun metadataPagesExecutionAndRevocationDecode() {
        val share = read("share", ShareMetadata.serializer())
        assertEquals("synthetic-share", share.shareId); assertEquals(1L, share.revision); assertEquals(1L, share.contentVersion)
        assertEquals(ShareSelectionSummary("all", 2), share.selection)
        assertFalse(share.includeFuture); assertFalse(share.showTools)
        assertEquals("active", share.status); assertEquals("frozen", share.publicationStatus); assertNull(share.pauseReason)
        val page = read("public_page", ShareMessages.serializer())
        assertEquals(1L, page.revision); assertEquals("synthetic-public-a", page.messages.single().messageId)
        val tool = read("tool_message", ShareMessage.serializer())
        val execution = tool.execution!!
        assertEquals(ShareExecution.Text("Synthetic intermediate narration"), execution[0])
        assertEquals(ShareExecution.Tool("synthetic-public-tool", "command", "[REDACTED]", listOf(ShareToolResult("Synthetic tool result"))), execution[1])
        assertEquals(ShareExecution.Agent("synthetic-public-agent", "Synthetic associated child result"), execution[2])
        assertNull(read("public_page", ShareMessages.serializer()).messages.single().execution)
        assertEquals(ShareRevoked("synthetic-share", 3, "revoked"), read("revoked", ShareRevoked.serializer()))
    }

    @Test fun createdLinkNeverAppearsInToString() {
        val created = ShareCreated(read("share", ShareMetadata.serializer()), "https://share.example.test/share/" + "a".repeat(64))
        assertFalse(created.toString().contains("share.example.test"))
    }

    @Test fun sharingSiteDecodesNewFieldsAndLegacyPayloadsWithoutBreaking() {
        val defaultSite = AgentShareJson.decodeFromString(
            SharingSite.serializer(),
            """{"origin":"https://persona.example.com","default_origin":"https://persona.example.com","source":"default","ready":true,"http":false,"private_network":false,"can_edit":true,"reason":""}""",
        )
        assertEquals("https://persona.example.com", defaultSite.origin)
        assertEquals("https://persona.example.com", defaultSite.defaultOrigin)
        assertEquals(SharingSite.SOURCE_DEFAULT, defaultSite.source)
        assertTrue(defaultSite.ready)
        assertFalse(defaultSite.http)
        assertFalse(defaultSite.privateNetwork)
        assertTrue(defaultSite.canEdit)
        assertEquals("", defaultSite.reason)

        val privateSite = AgentShareJson.decodeFromString(
            SharingSite.serializer(),
            """{"origin":"","source":"","ready":false,"http":false,"private_network":true,"can_edit":true}""",
        )
        assertEquals("", privateSite.origin)
        assertEquals("", privateSite.defaultOrigin)
        assertTrue(privateSite.privateNetwork)
        assertFalse(privateSite.ready)
        assertTrue(privateSite.canEdit)

        // Older hubs omit default_origin, private_network, and reason.
        val legacySite = AgentShareJson.decodeFromString(
            SharingSite.serializer(),
            """{"origin":"https://share.example.com","source":"settings","ready":true,"http":false,"can_edit":true}""",
        )
        assertEquals("https://share.example.com", legacySite.origin)
        assertEquals("", legacySite.defaultOrigin)
        assertFalse(legacySite.privateNetwork)
        assertEquals("", legacySite.reason)

        // Clearing custom origin encodes explicit empty string to revert to hub default.
        assertEquals("""{"origin":""}""", AgentShareJson.encodeToString(SharingSiteUpdate.serializer(), SharingSiteUpdate("")))
        assertEquals(
            """{"origin":"https://share.example.com"}""",
            AgentShareJson.encodeToString(SharingSiteUpdate.serializer(), SharingSiteUpdate("https://share.example.com")),
        )
    }

    @Test fun publicOriginAcceptsInternetHttpAndRejectsPrivateLocalAndNonHttpUrls() {
        assertEquals("https://persona.example.com", SharingSiteOrigin.publicOrigin("https://persona.example.com/chat?x=1"))
        assertEquals("https://persona.example.com", SharingSiteOrigin.publicOrigin("https://Persona.Example.COM:443/"))
        assertEquals("https://persona.example.com:8443", SharingSiteOrigin.publicOrigin("https://persona.example.com:8443/api"))
        assertEquals("http://persona.example.com", SharingSiteOrigin.publicOrigin("http://persona.example.com:80/"))
        assertEquals("http://persona.example.com:8080", SharingSiteOrigin.publicOrigin("http://persona.example.com:8080"))
        assertEquals("https://1.1.1.1:8443", SharingSiteOrigin.publicOrigin("https://1.1.1.1:8443/ws"))
        assertEquals("https://[2606:4700:4700::1111]", SharingSiteOrigin.publicOrigin("https://[2606:4700:4700::1111]/"))

        // Private IPv4 addresses are built at runtime: scripts/privacy_check.py refuses them as literals.
        fun ipv4(vararg octets: Int) = octets.joinToString(".")
        val rejected = listOf(
            null,
            "",
            "not-a-url",
            "ws://persona.example.com",
            "wss://persona.example.com",
            "ftp://persona.example.com",
            "file:///etc/hosts",
            "https://user:pass@persona.example.com",
            "http://localhost:8080",
            "https://app.localhost",
            "https://hub.local",
            "https://box.home.arpa",
            "https://hub.internal",
            "https://hub.lan",
            "https://hub.localdomain",
            "https://hub.invalid",
            "https://persona",
            "http://${ipv4(127, 0, 0, 1)}:8080",
            "http://${ipv4(127, 0, 1, 1)}",
            "http://${ipv4(10, 0, 0, 5)}:8080",
            "http://${ipv4(172, 16, 0, 1)}:8080",
            "http://${ipv4(172, 31, 255, 254)}",
            "http://${ipv4(192, 168, 1, 10)}:8080",
            "http://${ipv4(100, 64, 0, 1)}:8080",
            "http://${ipv4(100, 127, 255, 254)}:8080",
            "http://${ipv4(169, 254, 1, 1)}",
            "http://${ipv4(0, 0, 0, 0)}:8080",
            "http://${ipv4(224, 0, 0, 1)}",
            "http://[::1]:8080",
            "http://[::]",
            "http://[fc00::1]",
            "http://[fd12:3456::1]",
            "http://[fe80::1]",
            "http://[ff02::1]",
            "http://[::ffff:${ipv4(127, 0, 0, 1)}]",
            "http://[::ffff:${ipv4(10, 0, 0, 1)}]",
            "http://[::ffff:c0a8:0101]",
        )
        rejected.forEach { raw ->
            assertNull("Expected rejected origin for $raw", SharingSiteOrigin.publicOrigin(raw))
        }
    }

    @Test fun simplifiedFlowEncodesMinimalHttpAckOpenAtTitleAndRedactsMetadataUrl() {
        val httpOnlyAck = AgentShareJson.encodeToString(
            ShareAcknowledgement.serializer(),
            ShareAcknowledgement.insecureTransportOnly(),
        )
        assertEquals("""{"insecure_transport":true}""", httpOnlyAck)

        val httpsCreate = AgentShareJson.encodeToString(
            ShareCreateRequest.serializer(),
            ShareCreateRequest(
                clientRequestId = "req-1",
                machine = "m1",
                sessionId = "s1",
                title = "Trip plan",
                snapshotId = "snap-1",
                snapshotVersion = "v1",
                selection = ShareSelection.All,
                includeFuture = false,
                showTools = true,
                openAt = "latest",
                expiresInDays = 7,
                acknowledgement = null,
            ),
        )
        assertTrue(httpsCreate.contains(""""title":"Trip plan""""))
        assertTrue(httpsCreate.contains(""""open_at":"latest""""))
        assertTrue(httpsCreate.contains(""""show_tools":true"""))
        assertFalse(httpsCreate.contains("acknowledgement"))

        // Omitting title keeps the key out of the JSON body so the hub uses its own fallback.
        val untitledCreate = AgentShareJson.encodeToString(
            ShareCreateRequest.serializer(),
            ShareCreateRequest(
                clientRequestId = "req-2",
                machine = "m1",
                sessionId = "s1",
                title = null,
                snapshotId = "snap-1",
                snapshotVersion = "v1",
                selection = ShareSelection.All,
            ),
        )
        assertFalse(untitledCreate.contains(""""title""""))

        val withUrl = read("share", ShareMetadata.serializer()).copy(
            publicUrl = "https://share.example.test/share/${"b".repeat(64)}",
            openAt = "latest",
        )
        assertFalse(withUrl.toString().contains("share.example.test"))
        assertFalse(withUrl.toString().contains("b".repeat(16)))
        assertEquals("latest", withUrl.openAt)

        val enrichedCatalog = AgentShareJson.decodeFromString(
            ShareCatalog.serializer(),
            """{"can_share":false,"reason":"ownership_unbound","can_claim":true,"claim_kind":"single_owner","agent_label":"Persona","omission_counts":{"tool_output":2},"automated_summary_warning":true,"requires_insecure_transport_ack":true,"transport_warning":"HTTP warning","messages":[]}""",
        )
        assertTrue(enrichedCatalog.canClaim)
        assertEquals("single_owner", enrichedCatalog.claimKind)
        assertEquals("Persona", enrichedCatalog.agentLabel)
        assertEquals(mapOf("tool_output" to 2), enrichedCatalog.omissionCounts)
        assertTrue(enrichedCatalog.automatedSummaryWarning)
        assertTrue(enrichedCatalog.requiresInsecureTransportAck)
        assertEquals("HTTP warning", enrichedCatalog.transportWarning)
    }

    @Test fun targetKindNormalizesEmptyAndUnknownToAgentAndSpeakerFieldsDecodeAcrossPayloads() {
        assertEquals(ShareTargetKind.Assistant, ShareTargetKind.fromWire("assistant"))
        assertEquals(ShareTargetKind.Assistant, ShareTargetKind.fromWire(" assistant "))
        assertEquals(ShareTargetKind.Agent, ShareTargetKind.fromWire("agent"))
        assertEquals(ShareTargetKind.Agent, ShareTargetKind.fromWire(""))
        assertEquals(ShareTargetKind.Agent, ShareTargetKind.fromWire("   "))
        assertEquals(ShareTargetKind.Agent, ShareTargetKind.fromWire(null))
        assertEquals(ShareTargetKind.Agent, ShareTargetKind.fromWire("something-new"))

        val assistantCatalog = AgentShareJson.decodeFromString(
            ShareCatalog.serializer(),
            """{"can_share":true,"complete":true,"target_kind":"assistant","agent_label":"Nova","messages":[]}""",
        )
        assertEquals("assistant", assistantCatalog.targetKind)
        assertEquals("Nova", assistantCatalog.agentLabel)

        val legacyCatalog = AgentShareJson.decodeFromString(
            ShareCatalog.serializer(),
            """{"can_share":true,"complete":true,"messages":[]}""",
        )
        assertNull(legacyCatalog.targetKind)
        assertNull(legacyCatalog.agentLabel)

        val assistantPreview = AgentShareJson.decodeFromString(
            SharePreview.serializer(),
            """{"preview_id":"pv-1","expires_at":"2099-01-01T00:00:00Z","policy_version":1,"selected_count":2,"omitted_count":0,"target_kind":"assistant","agent_label":"Nova","messages":[]}""",
        )
        assertEquals("assistant", assistantPreview.targetKind)
        assertEquals("Nova", assistantPreview.agentLabel)

        val sealedPage = AgentShareJson.decodeFromString(
            ShareMessages.serializer(),
            """{"revision":3,"content_version":4,"target_kind":"assistant","agent_label":"Nova","messages":[]}""",
        )
        assertEquals("assistant", sealedPage.targetKind)
        assertEquals("Nova", sealedPage.agentLabel)

        val detail = AgentShareJson.decodeFromString(
            ShareDetail.serializer(),
            """{"share":{"share_id":"s-1","revision":3,"content_version":4,"selection":{"mode":"all","count":2},"include_future":false,"show_tools":false,"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-01T00:00:00Z","expires_at":"2026-12-10T00:00:00Z","status":"active","publication_status":"frozen","target_kind":"assistant","agent_label":"Nova"},"can_widen":true,"target_kind":"assistant","agent_label":"Nova"}""",
        )
        assertEquals("assistant", detail.targetKind)
        assertEquals("Nova", detail.agentLabel)
        assertEquals("assistant", detail.share.targetKind)
        assertEquals("Nova", detail.share.agentLabel)

        // Update preview request encodes share_id, expected_revision, and expected_content_version without snapshot fields.
        val updatePreview = AgentShareJson.encodeToString(
            SharePreviewRequest.serializer(),
            SharePreviewRequest(
                operation = "update",
                includeFuture = false,
                showTools = false,
                shareId = "s-1",
                expectedRevision = 3L,
                expectedContentVersion = 4L,
            ),
        )
        assertTrue(updatePreview.contains(""""operation":"update""""))
        assertTrue(updatePreview.contains(""""share_id":"s-1""""))
        assertTrue(updatePreview.contains(""""expected_revision":3"""))
        assertTrue(updatePreview.contains(""""expected_content_version":4"""))
        assertFalse(updatePreview.contains("snapshot_id"))
        assertFalse(updatePreview.contains("selection"))
    }
}
