package persona.core.hub

import java.net.InetAddress
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import kotlinx.serialization.json.*
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.*
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*

class HttpAgentSharesTest {
    private val session = SessionKey("machine/one", "session?one")
    private val metadata = """{"share_id":"sealed","revision":2,"content_version":3,"selection":{"mode":"all","count":1},"include_future":false,"show_tools":false,"created_at":"2026-11-10T00:00:00Z","updated_at":"2026-11-10T00:00:00Z","expires_at":"2026-11-13T00:00:00Z","status":"active","publication_status":"frozen","pause_reason":null}"""
    private val catalog = """{"can_share":true,"can_include_future":true,"snapshot_id":"snapshot","snapshot_version":"v1","expires_at":"2099-01-01T00:00:00Z","complete":true,"total_messages":101,"omitted_messages":1,"omissions":["unknown_provenance"],"messages":[{"message_id":"old","role":"user","text":"Synthetic history","selectable":true}],"next_cursor":"older"}"""
    private val preview = """{"preview_id":"preview","expires_at":"2099-01-01T00:00:00Z","policy_version":1,"selected_count":1,"omitted_count":1,"messages":[{"message_id":"local","role":"assistant","text":"Synthetic result","execution":[{"kind":"tool","tool_id":"local-tool","name":"SyntheticTool","arguments":"{}","results":[{"text":"Synthetic output"}]}]}],"next_cursor":null}"""

    private class Server : AutoCloseable {
        val requests = ConcurrentLinkedQueue<RecordedRequest>()
        var result = "{}"
        var status = 200
        var socketPolicy: SocketPolicy? = null
        var block: (() -> Unit)? = null
        val server = MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    return when (request.requestUrl!!.encodedPath) {
                        "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"synthetic-hub"}""")
                        "/api/v1/ws" -> MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","hub_id":"synthetic-hub","features":[],"endpoints":[]}""")
                            }
                        })
                        else -> {
                            if (!request.requestUrl!!.encodedPath.startsWith("/api/v1/")) return MockResponse().setResponseCode(404)
                            requests += request; block?.invoke(); MockResponse().setResponseCode(status).setBody(result)
                                .apply { this@Server.socketPolicy?.let(::setSocketPolicy) }
                        }
                    }
                }
            }
            start(InetAddress.getLoopbackAddress(), 0)
        }
        fun connection() = OkHttpHubConnection(HubConnectionConfig("synthetic-hub", null, "synthetic-credential",
            listOf(Endpoint(server.url("/").toString(), "lan")), "test"), HubNetwork("network"))
        suspend fun ready(connection: OkHttpHubConnection) = withTimeout(8000) { connection.state.first { it == ConnectionState.Online } }
        fun last() = requests.last()
        override fun close() = server.close()
    }

    @Test fun fullFrozenContractUsesRealActiveRouteBearerAndExplicitManagerWithoutReceipts() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            server.result = catalog
            val page = api.catalog()
            assertEquals(101, page.totalMessages)
            assertEquals("unknown_provenance", page.omissions.single())
            assertEquals("/api/v1/sessions/machine%2Fone/session%3Fone/share-catalog?limit=100", server.last().path)
            api.catalog("snapshot", "older+opaque")
            assertEquals("older+opaque", server.last().requestUrl!!.queryParameter("cursor"))
            assertEquals("snapshot", server.last().requestUrl!!.queryParameter("snapshot_id"))
            server.result = preview
            val proposed = SharePreviewRequest("create", "snapshot", "v1", ShareSelection.From("old"), false, false, 3)
            val prepared = api.preview(proposed)
            assertTrue(prepared.messages.single().execution!!.single() is ShareExecution.Tool)
            val previewBody = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals(buildJsonObject { put("mode", "from"); put("from_message_id", "old") }, previewBody["selection"])
            assertFalse(previewBody.containsKey("share_id"))
            api.previewPage("preview", "second")
            assertEquals("/api/v1/sessions/machine%2Fone/session%3Fone/share-preview/preview", server.last().requestUrl!!.encodedPath)
            server.result = """{"share":$metadata,"public_url":"https://share.example.test/share/${"a".repeat(64)}"}"""
            val created = api.create(ShareCreateRequest("00000000-0000-4000-8000-000000000001", session.machineId, session.sessionId,
                "snapshot", "v1", ShareSelection.All, acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview")))
            assertFalse(created.toString().contains("https"))
            val body = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals(false, body["include_future"]!!.jsonPrimitive.boolean)
            assertEquals(false, body["show_tools"]!!.jsonPrimitive.boolean)
            assertEquals(3, body["expires_in_days"]!!.jsonPrimitive.int)
            assertEquals(buildJsonObject { put("mode", "all") }, body["selection"])
            assertFalse("Untitled create request must omit title", body.containsKey("title"))
            assertEquals("preview", body["acknowledgement"]!!.jsonObject["preview_id"]!!.jsonPrimitive.content)
            server.result = """{"shares":[$metadata]}"""; assertEquals("sealed", api.list().shares.single().shareId)
            assertEquals(session.machineId, server.last().requestUrl!!.queryParameter("machine"))
            assertEquals(session.sessionId, server.last().requestUrl!!.queryParameter("session_id"))
            server.result = """{"share":$metadata,"can_widen":false,"reason":"authority_unavailable"}"""; assertFalse(api.get("sealed").canWiden)
            server.result = """{"revision":2,"content_version":3,"messages":[],"next_cursor":"next"}"""; assertEquals("next", api.messages("sealed").nextCursor)
            server.result = """{"share":$metadata}"""
            api.update("sealed", ShareUpdateRequest(2, removeMessageIds = listOf("editor-id"), showTools = false, includeFuture = false))
            val patch = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals("PATCH", server.last().method)
            assertFalse(patch.containsKey("selection")); assertFalse(patch.containsKey("acknowledgement"))
            assertEquals(listOf("editor-id"), patch["remove_message_ids"]!!.jsonArray.map { it.jsonPrimitive.content })
            server.result = """{"share_id":"sealed","revision":3,"status":"revoked"}"""; api.revoke("sealed", 2)
            assertEquals("DELETE", server.last().method)
            assertEquals("""{"expected_revision":2}""", server.last().body.readUtf8())
            server.requests.forEach { request ->
                assertEquals("Bearer synthetic-credential", request.getHeader("Authorization"))
                assertEquals("manager-one", request.getHeader(ManagerHeader))
                assertEquals("no-store", request.getHeader("Cache-Control"))
                assertNull(request.getHeader("X-Persona-Operation-Id"))
                assertNull(request.getHeader("Cookie"))
                assertNull(request.requestUrl!!.queryParameter("token"))
            }
        } }
    }

    @Test fun httpTransportAcknowledgementAndIndividualUpdateAreSerializedWithoutNullSelectorFields() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            server.result = preview.replace("\"next_cursor\":null", "\"next_cursor\":null,\"requires_insecure_transport_ack\":true")
            val selected = ShareSelection.Individual(listOf("older-a", "older-b"))
            assertTrue(api.preview(SharePreviewRequest("create", "snapshot", "v1", selected, false, false, 3)).requiresInsecureTransportAck)
            server.result = """{"share":$metadata,"public_url":"http://share.example.test:8080/share/${"a".repeat(64)}"}"""
            api.create(ShareCreateRequest("id", session.machineId, session.sessionId, "snapshot", "v1", selected,
                acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview", insecureTransport = true)))
            val create = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertTrue(create["acknowledgement"]!!.jsonObject["insecure_transport"]!!.jsonPrimitive.boolean)
            assertEquals("individual", create["selection"]!!.jsonObject["mode"]!!.jsonPrimitive.content)
            server.result = """{"share":$metadata}"""
            api.update("sealed", ShareUpdateRequest(2, 3, showTools = true, includeFuture = true,
                expiresAt = "2026-12-01T00:00:00Z", acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview", insecureTransport = true)))
            val update = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals(3L, update["expected_content_version"]!!.jsonPrimitive.long)
            assertFalse(update.containsKey("selection")); assertFalse(update.containsKey("snapshot_id"))
            assertTrue(update["acknowledgement"]!!.jsonObject["insecure_transport"]!!.jsonPrimitive.boolean)
        } }
    }

    @Test fun sharingUsesCurrentAppLanguageAndRetainsServerTransportWarningOnEveryPreviewPage() = runBlocking {
        val original = persona.core.contracts.ClientLanguage.current
        try {
            Server().use { server -> server.connection().use { connection ->
                server.ready(connection)
                val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
                listOf(persona.core.contracts.AppLanguage.En, persona.core.contracts.AppLanguage.ZhHans,
                    persona.core.contracts.AppLanguage.Ja).forEach { language ->
                    persona.core.contracts.ClientLanguage.current = language
                    val warning = "Synthetic HTTP transport warning (${persona.core.contracts.ClientLanguage.tag})"
                    server.result = preview.replace("\"next_cursor\":null",
                        "\"next_cursor\":null,\"requires_insecure_transport_ack\":true,\"transport_warning\":\"$warning\"")
                    val prepared = api.preview(SharePreviewRequest("create", "snapshot", "v1", ShareSelection.All, false, false, 3))
                    assertEquals(persona.core.contracts.ClientLanguage.tag, server.last().getHeader("Accept-Language"))
                    assertEquals(warning, prepared.transportWarning); assertTrue(prepared.requiresInsecureTransportAck)
                    val continued = api.previewPage(prepared.previewId, "next")
                    assertEquals(persona.core.contracts.ClientLanguage.tag, server.last().getHeader("Accept-Language"))
                    assertEquals(warning, continued.transportWarning); assertTrue(continued.requiresInsecureTransportAck)
                }
            } }
        } finally { persona.core.contracts.ClientLanguage.current = original }
    }

    @Test fun aNewSheetCannotCaptureOldCredentialsAfterTheActiveMemberCredentialWasReplaced() = runBlocking {
        Server().use { server ->
            val member = HubMember("synthetic-hub", null, "member-credential", listOf(Endpoint(server.server.url("/").toString(), "lan")))
            OkHttpHubConnection(HubConnectionConfig("synthetic-unavailable-home", null, "home-credential", emptyList(), "test", members = listOf(member)),
                HubNetwork("network")).use { connection ->
                server.ready(connection)
                val provider = HttpAgentShares(connection) { true }
                val api = provider.forSession(session, "manager-one")
                connection.updateMembers(listOf(member.copy(token = "replacement-credential")))
                assertFailure("authority_changed") { api.list() }
                assertFailure("authority_changed") { provider.forSession(session, "manager-one") }
                assertTrue(server.requests.isEmpty())
            }
        }
    }

    @Test fun changingGroupCredentialInvalidatesPreviouslyCapturedSharingFence() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val member = HubMember("synthetic-member", null, "first-credential", emptyList())
            connection.updateMembers(listOf(member))
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            connection.updateMembers(listOf(member.copy(token = "rotated-credential")))
            assertFailure("authority_changed") { api.list() }
            assertTrue(server.requests.isEmpty())
        } }
    }

    @Test fun ambientRequestAndPagePinsCannotOverrideExplicitSessionManager() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection); server.result = catalog
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            assertFailure("manager_selector_conflict") { withContext(RequestManager("wrong")) { api.catalog() } }
            AssistantManagerChoice.atHub("synthetic-hub")
            val pins = ManagerPins.of(listOf(listOf("sessions")), "wrong", "synthetic-hub")!!
            assertFailure("manager_selector_conflict") { withContext(pins) { api.catalog() } }
            assertTrue(server.requests.isEmpty())
            withContext(RequestManager("manager-one")) { api.catalog() }
            assertEquals("manager-one", server.last().requestUrl!!.queryParameter(ManagerQuery))
            AssistantManagerChoice.reset()
        } }
    }

    @Test fun pairingGenerationAndCredentialRotationFenceBeforeSendingAndRejectABA() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection); server.result = catalog
            var current = true
            val api = HttpAgentShares(connection) { current }.forSession(session, "manager-one")
            current = false
            assertFailure("authority_changed") { api.catalog() }
            current = true
            connection.updateMembers(emptyList(), "center-b")
            connection.updateMembers(emptyList(), "center-a")
            assertFailure("authority_changed") { api.catalog() }
            assertTrue(server.requests.isEmpty())
        } }
    }

    @Test fun delayedSuccessAfterAuthorityChangeIsDiscardedIncludingOneTimeCreate() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val entered = CountDownLatch(1); val release = CountDownLatch(1)
            server.result = """{"share":$metadata,"public_url":"https://share.example.test/share/${"a".repeat(64)}"}"""
            server.block = { entered.countDown(); check(release.await(8, TimeUnit.SECONDS)) }
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            val request = async(Dispatchers.IO) {
                runCatching { api.create(ShareCreateRequest("id", session.machineId, session.sessionId, "snapshot", "v1", ShareSelection.All,
                    acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview"))) }
            }
            check(entered.await(8, TimeUnit.SECONDS)); connection.updateMembers(emptyList(), "new-center"); release.countDown()
            assertEquals("authority_changed", (request.await().exceptionOrNull() as AgentShareFailure).code)
            assertEquals(1, server.requests.size)
        } }
    }

    @Test fun duplicateCreateAndLostResponseExposeOnlyStructuralFailureAndNeverRetry() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection); server.status = 409
            server.result = """{"code":"creation_already_committed","error":"Synthetic refusal","share":$metadata}"""
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            assertFailure("creation_already_committed") { api.create(ShareCreateRequest("id", session.machineId, session.sessionId, "snapshot", "v1", ShareSelection.All,
                acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview"))) }
            assertEquals(1, server.requests.size)
            assertFailure("session_conflict") { api.create(ShareCreateRequest("id", "another", session.sessionId, "snapshot", "v1", ShareSelection.All,
                acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview"))) }
            assertEquals(1, server.requests.size)
        } }
    }

    @Test fun disconnectedCreateResponseIsNotAutomaticallyRetriedAndErrorBodiesNeverEscape() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            val creation = ShareCreateRequest("id", session.machineId, session.sessionId, "snapshot", "v1", ShareSelection.All,
                acknowledgement = ShareAcknowledgement(policyVersion = 1, previewId = "preview"))
            server.result = """{"share":$metadata,"public_url":"https://share.example.test/share/${"a".repeat(64)}"}"""
            server.socketPolicy = SocketPolicy.DISCONNECT_AFTER_REQUEST
            assertFailure("request_failed") { api.create(creation) }
            assertEquals(1, server.requests.size)
            server.socketPolicy = null; server.status = 409
            server.result = """{"code":"revision_conflict","error":"Bearer synthetic-secret http://share.example.test/share/${"a".repeat(64)}"}"""
            val failure = runCatching { api.update("sealed", ShareUpdateRequest(2)) }.exceptionOrNull() as AgentShareFailure
            assertEquals("revision_conflict", failure.code)
            assertFalse(failure.toString().contains("synthetic-secret")); assertFalse(failure.toString().contains("http"))
            assertNull(failure.cause); assertEquals(2, server.requests.size)
        } }
    }

    @Test fun oversizedResponsesAreBoundedAndRouteReplacementDoesNotFallBack() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val api = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            server.result = "x".repeat(512 * 1024 + 1)
            assertFailure("response_limit") { api.catalog() }
            connection.updateNetwork(HubNetwork("offline", available = false))
            eventually { connection.route.value == null }
            assertFailure("authority_changed") { api.catalog() }
            assertEquals(1, server.requests.size)
        } }
    }

    @Test fun sharingSiteUsesHubRouteWithoutManagerHeaderSupportsRevertAndDecodesSitePrivateAddress() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val bound = HttpAgentShares(connection) { true }.forSession(session, "manager-one")
            val settingsSite = HttpSharingSite(connection) { true }
            assertEquals(server.server.url("/").toString(), bound.connectedHubUrl)
            assertEquals(server.server.url("/").toString(), settingsSite.connectedHubUrl)

            // GET /api/v1/sharing/site decodes default_origin, private_network, and source="default" without X-Persona-Manager.
            server.result = """{"origin":"https://persona.example.test","default_origin":"https://persona.example.test","source":"default","ready":true,"http":false,"private_network":false,"can_edit":true,"reason":""}"""
            val loaded = withContext(RequestManager("other-manager")) { bound.site() }
            assertNotNull(loaded)
            assertEquals("https://persona.example.test", loaded!!.origin)
            assertEquals("https://persona.example.test", loaded.defaultOrigin)
            assertEquals(SharingSite.SOURCE_DEFAULT, loaded.source)
            assertTrue(loaded.ready)
            assertFalse(loaded.privateNetwork)
            assertTrue(loaded.canEdit)
            val getReq = server.last()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/sharing/site", getReq.path)
            assertNull(getReq.getHeader(ManagerHeader))
            assertNull(getReq.requestUrl!!.queryParameter(ManagerQuery))
            assertEquals("Bearer synthetic-credential", getReq.getHeader("Authorization"))
            assertEquals("no-store", getReq.getHeader("Cache-Control"))

            // PUT {"origin": ""} reverts custom domain to hub default.
            server.result = """{"origin":"https://persona.example.test","default_origin":"https://persona.example.test","source":"default","ready":true,"http":false,"private_network":false,"can_edit":true,"reason":""}"""
            val reverted = settingsSite.setSite("")
            assertEquals(SharingSite.SOURCE_DEFAULT, reverted.source)
            val putRevert = server.last()
            assertEquals("PUT", putRevert.method)
            assertEquals("/api/v1/sharing/site", putRevert.path)
            assertEquals("""{"origin":""}""", putRevert.body.readUtf8())
            assertNull(putRevert.getHeader(ManagerHeader))

            // HTTP 400 site_private_address is surfaced as structural AgentShareFailure without leaking raw body.
            val privateHost = listOf(192, 168, 1, 5).joinToString(".")
            server.status = 400
            server.result = """{"code":"site_private_address","error":"http://$privateHost is private"}"""
            val privErr = runCatching { settingsSite.setSite("http://$privateHost") }.exceptionOrNull() as? AgentShareFailure
            assertNotNull(privErr)
            assertEquals("site_private_address", privErr!!.code)
            assertEquals(400, privErr.status)
            assertFalse(privErr.toString().contains(privateHost))

            // Older hub HTTP 400 site_same_as_app stays preserved.
            server.result = """{"code":"site_same_as_app","error":"same origin"}"""
            val sameErr = runCatching { bound.setSite("https://persona.example.test") }.exceptionOrNull() as? AgentShareFailure
            assertEquals("site_same_as_app", sameErr?.code)

            // Older hub 404: BoundShares.site() returns null; HttpSharingSite.site() reports route_not_found.
            server.status = 404
            server.result = """{"error":"not found"}"""
            assertNull(bound.site())
            val missing = runCatching { settingsSite.site() }.exceptionOrNull() as? AgentShareFailure
            assertEquals("route_not_found", missing?.code)
            assertEquals(404, missing?.status)
        } }
    }

    @Test fun assistantSharesRouteToAssistantEndpointsAndSupportClaimAndLinkRecovery() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val provider = HttpAgentShares(connection) { true }
            val assistantApi = provider.forSession(session, "assistant", ShareTargetKind.Assistant)
            assertEquals(ShareTargetKind.Assistant, assistantApi.targetKind)

            server.result = catalog
            assistantApi.catalog()
            assertEquals("/api/v1/assistant-shares/conversations/machine%2Fone/session%3Fone/share-catalog?limit=100", server.last().path)

            server.result = preview
            assistantApi.preview(SharePreviewRequest("create", "snapshot", "v1", ShareSelection.All, false, true, 3))
            assertEquals("/api/v1/assistant-shares/conversations/machine%2Fone/session%3Fone/share-preview", server.last().requestUrl!!.encodedPath)
            val previewBody = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertTrue(previewBody["show_tools"]!!.jsonPrimitive.boolean)

            server.result = """{"share":$metadata,"public_url":"https://share.example.test/share/${"c".repeat(64)}"}"""
            assistantApi.create(ShareCreateRequest("req-asst", session.machineId, session.sessionId,
                "snapshot", "v1", ShareSelection.All, showTools = true, title = "My chat", openAt = "latest"))
            assertEquals("/api/v1/assistant-shares", server.last().requestUrl!!.encodedPath)
            val createBody = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals("My chat", createBody["title"]!!.jsonPrimitive.content)
            assertEquals("latest", createBody["open_at"]!!.jsonPrimitive.content)
            assertTrue(createBody["show_tools"]!!.jsonPrimitive.boolean)
            assertFalse(createBody.containsKey("acknowledgement"))

            server.result = """{"shares":[$metadata]}"""
            assistantApi.list()
            assertEquals("/api/v1/assistant-shares", server.last().requestUrl!!.encodedPath)

            server.result = """{"share":$metadata,"public_url":"https://share.example.test/share/${"d".repeat(64)}"}"""
            val recovered = assistantApi.issueLink("sealed")
            assertEquals("/api/v1/assistant-shares/sealed/link", server.last().requestUrl!!.encodedPath)
            assertEquals("POST", server.last().method)
            assertTrue(recovered.publicUrl.endsWith("d".repeat(64)))

            // Assistant conversations cannot run Agent session ownership-claim.
            assertFailure("source_unsupported") { assistantApi.claimConfirm() }

            // Agent sessions run POST /api/v1/sessions/{mid}/{sid}/ownership-claim with {"confirmed":true}.
            val agentApi = provider.forSession(session, "manager-one", ShareTargetKind.Agent)
            server.result = """{"owner_subject":"sub-1","owner_revision":1,"incarnation":"inc-1","audit_id":"aud-1"}"""
            val claimed = agentApi.claimConfirm()
            assertEquals("/api/v1/sessions/machine%2Fone/session%3Fone/ownership-claim", server.last().requestUrl!!.encodedPath)
            assertEquals("""{"confirmed":true}""", server.last().body.readUtf8())
            assertEquals("sub-1", claimed.ownerSubject)
        } }
    }

    @Test fun assistantSharesCarryFrozenAgentLabelAndRequireTargetVersionOnUpdatePreview() = runBlocking {
        Server().use { server -> server.connection().use { connection ->
            server.ready(connection)
            val assistantApi = HttpAgentShares(connection) { true }.forSession(session, "assistant", ShareTargetKind.Assistant)

            server.result = catalog.replace("\"next_cursor\":\"older\"", "\"next_cursor\":\"older\",\"target_kind\":\"assistant\",\"agent_label\":\"Today\"")
            val loadedCatalog = assistantApi.catalog()
            assertEquals("assistant", loadedCatalog.targetKind)
            assertEquals("Today", loadedCatalog.agentLabel)

            // Update preview carries share_id, expected_revision, and expected_content_version and receives the frozen name.
            server.result = preview.replace("\"next_cursor\":null", "\"next_cursor\":\"older-pv\",\"target_kind\":\"assistant\",\"agent_label\":\"Nova\"")
            val updatePreview = assistantApi.preview(
                SharePreviewRequest(
                    operation = "update",
                    includeFuture = false,
                    showTools = false,
                    shareId = "sealed",
                    expectedRevision = 2L,
                    expectedContentVersion = 3L,
                ),
            )
            val body = Json.parseToJsonElement(server.last().body.readUtf8()).jsonObject
            assertEquals("update", body["operation"]!!.jsonPrimitive.content)
            assertEquals("sealed", body["share_id"]!!.jsonPrimitive.content)
            assertEquals(2L, body["expected_revision"]!!.jsonPrimitive.long)
            assertEquals(3L, body["expected_content_version"]!!.jsonPrimitive.long)
            assertFalse(body.containsKey("snapshot_id"))
            assertEquals("assistant", updatePreview.targetKind)
            assertEquals("Nova", updatePreview.agentLabel)

            server.result = preview.replace("\"next_cursor\":null", "\"next_cursor\":null,\"agent_label\":\"Nova\"")
            assertEquals("Nova", assistantApi.previewPage(updatePreview.previewId, "older-pv").agentLabel)

            server.result = """{"revision":2,"content_version":3,"target_kind":"assistant","agent_label":"Nova","messages":[{"message_id":"m-1","role":"assistant","text":"Hi"}]}"""
            val sealedPage = assistantApi.messages("sealed")
            assertEquals("assistant", sealedPage.targetKind)
            assertEquals("Nova", sealedPage.agentLabel)

            // Missing target share version on an update preview fails fast before sending a network request.
            val beforeCount = server.requests.size
            assertFailure("invalid_request") {
                assistantApi.preview(SharePreviewRequest(operation = "update", includeFuture = false, showTools = false, shareId = "sealed", expectedRevision = 2L))
            }
            assertFailure("invalid_request") {
                assistantApi.preview(SharePreviewRequest(operation = "update", includeFuture = false, showTools = false))
            }
            assertEquals(beforeCount, server.requests.size)
        } }
    }

    private suspend fun assertFailure(code: String, block: suspend () -> Unit) {
        val failure = runCatching { block() }.exceptionOrNull() as? AgentShareFailure
        assertNotNull("Expected structural failure", failure)
        assertEquals(code, failure!!.code); assertNull(failure.cause)
    }
}
