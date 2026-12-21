package persona.core.hub

import java.io.File
import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelOverrideResetOutcome
import persona.core.contracts.api.ModelRestoreOutcome
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.contracts.generated.ModelInheritanceRoot
import persona.core.contracts.generated.ModelInheritanceState
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideRestoreRequest
import persona.core.contracts.generated.ModelOverrideRestoreResult
import persona.core.contracts.generated.ModelOverrideScope
import persona.core.contracts.generated.ModelOverrideScopeKind
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelPurposeID
import persona.core.contracts.generated.ModelResetReason

/**
 * Verifies the real [HttpModelConfiguration] HTTP client against the shared cross-client fixtures
 * (`spec/fixtures/model-inheritance/catalogs.json` and `commands.json`), including older-hub fallback,
 * atomic reset/restore encoding & decoding, Manager header forwarding, and 409/410/422 error handling.
 */
class HttpModelInheritanceTest {
    private val catalogsFixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/catalogs.json").readText(),
    ).jsonObject

    private val commandsFixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/commands.json").readText(),
    ).jsonObject

    private data class CapturedCall(val method: String, val path: String, val body: String?)

    private fun api(
        handler: (CapturedCall) -> Pair<Int, String>,
        seen: MutableList<CapturedCall> = mutableListOf(),
    ): HttpModelConfiguration = HttpModelConfiguration { path, method, body, _ ->
        val rawBody = body?.let { b -> Buffer().also { b.writeTo(it) }.readUtf8() }
        val captured = CapturedCall(method, path, rawBody)
        seen += captured
        val (code, responseBody) = handler(captured)
        Response.Builder()
            .request(Request.Builder().url("https://example.com$path").build())
            .protocol(Protocol.HTTP_1_1)
            .code(code)
            .message("status-$code")
            .body(responseBody.toResponseBody("application/json".toMediaType()))
            .build()
    }

    @Test fun inheritanceCatalogDecodesSharedFixtureAndDetail() = runBlocking {
        val seen = mutableListOf<CapturedCall>()
        val inheritanceJson = catalogsFixture.getValue("inheritance").toString()
        val detailJson = catalogsFixture.getValue("detail").toString()
        val client = api({ call ->
            when (call.path) {
                "/api/v1/model-config?view=inheritance" -> 200 to inheritanceJson
                "/api/v1/model-config/purposes/inbox.judge" -> 200 to detailJson
                else -> 404 to """{"error":"not found"}"""
            }
        }, seen)

        val catalog = client.inheritanceCatalog()
        assertTrue(catalog.hasInheritanceLayout)
        assertEquals(1, catalog.layoutVersion)
        assertEquals("fixture-revision", catalog.overridesRevision)
        assertEquals(11, catalog.counts?.total)
        assertEquals(mapOf("assistant" to 5, "agent.new" to 1, "kb" to 5), catalog.counts?.byRoot)
        assertEquals(1, catalog.counts?.plugins)

        val byId = catalog.purposes.associateBy { it.id }
        assertEquals(ModelInheritanceKind.Root, byId.getValue("assistant").inheritance?.kind)
        assertEquals(ModelInheritanceRoot.Assistant, byId.getValue("lark.agent").inheritance?.rootId)
        assertEquals(ModelInheritanceRoot.AgentNew, byId.getValue("inbox.agent").inheritance?.rootId)
        assertNull(byId.getValue("inbox.agent").inheritance?.reset?.compatible)
        assertEquals(ModelResetReason.CapabilityUnknown, byId.getValue("inbox.agent").inheritance?.reset?.reasonCode)
        assertEquals(false, byId.getValue("meeting.room").inheritance?.reset?.compatible)
        assertEquals(ModelResetReason.MeetingGuestIsolationRequired, byId.getValue("meeting.room").inheritance?.reset?.reasonCode)
        assertEquals(true, byId.getValue("translate").inheritance?.reset?.compatible)
        assertEquals("claude-haiku-custom", byId.getValue("translate").inheritance?.reset?.effectiveResolved?.model)
        assertEquals(ModelInheritanceKind.Independent, byId.getValue("review.plan").inheritance?.kind)
        assertEquals(ModelInheritanceState.Disabled, byId.getValue("review.plan").inheritance?.modelState)
        assertEquals("task.morning", byId.getValue("task.morning").id)

        val detail = client.purpose("inbox.judge")
        assertEquals(ModelInheritanceKind.ReadOnly, detail.purpose.inheritance?.kind)
        assertEquals(ModelPurposeID("inbox.triage"), detail.purpose.inheritance?.parentId)
        assertEquals(
            listOf("GET /api/v1/model-config?view=inheritance", "GET /api/v1/model-config/purposes/inbox.judge"),
            seen.map { "${it.method} ${it.path}" },
        )
    }

    @Test fun inheritanceCatalogFallsBackCleanlyOnOlderHubs() = runBlocking {
        val legacyJson = catalogsFixture.getValue("legacy").toString()

        // Case 1: older Manager ignores `?view=inheritance` and returns the legacy catalog directly.
        val ignoredQuery = api({ 200 to legacyJson }).inheritanceCatalog()
        assertFalse(ignoredQuery.hasInheritanceLayout)
        assertNull(ignoredQuery.layoutVersion)
        assertNull(ignoredQuery.counts)
        assertEquals(16, ignoredQuery.purposes.size)

        // Case 2: intermediary rejects `?view=inheritance` with 400/405/501 -> falls back to plain GET.
        for (status in listOf(400, 405, 501)) {
            val seen = mutableListOf<CapturedCall>()
            val fallback = api({ call ->
                if (call.path.contains("view=inheritance")) status to """{"error":"unsupported view"}"""
                else 200 to legacyJson
            }, seen).inheritanceCatalog()
            assertFalse("status=$status", fallback.hasInheritanceLayout)
            assertEquals(16, fallback.purposes.size)
            assertTrue(seen.any { it.path == "/api/v1/model-config" })
        }

        // Case 3: ancient hub without /api/v1/model-config returns 404 -> ModelConfigurationUnsupported.
        val unsupported = runCatching {
            api({ 404 to "404 page not found" }).inheritanceCatalog()
        }.exceptionOrNull()
        assertTrue(unsupported is ModelConfigurationUnsupported)
    }

    @Test fun resetAndRestoreCommandsMatchSharedFixtureAndStatusCodes() = runBlocking {
        val requests = commandsFixture.getValue("ModelOverrideResetRequest").jsonArray
            .map { JsonCodec.decodeFromJsonElement<ModelOverrideResetRequest>(it) }
        val expectedResultJson = commandsFixture.getValue("ModelOverrideResetResult").jsonArray.single().toString()
        val restoreReq = JsonCodec.decodeFromJsonElement<ModelOverrideRestoreRequest>(
            commandsFixture.getValue("ModelOverrideRestoreRequest").jsonArray.single(),
        )
        val restoreResultJson = commandsFixture.getValue("ModelOverrideRestoreResult").jsonArray.single().toString()
        val decodedRestore = JsonCodec.decodeFromString<ModelOverrideRestoreResult>(restoreResultJson)
        assertEquals("catalog-restored", decodedRestore.revision)

        val seen = mutableListOf<CapturedCall>()
        val client = api({ call ->
            when (call.path) {
                "/api/v1/model-config/overrides/reset" -> 200 to expectedResultJson
                "/api/v1/model-config/overrides/restore" -> 200 to restoreResultJson
                else -> 404 to """{"error":"not found"}"""
            }
        }, seen)

        for (req in requests) {
            val outcome = client.resetOverrides(req)
            assertTrue(outcome is ModelOverrideResetOutcome.Done)
            val result = (outcome as ModelOverrideResetOutcome.Done).result
            assertEquals("catalog-after", result.revision)
            assertEquals(1, result.applied.size)
            assertEquals(1, result.skipped.size)
            assertEquals(ModelResetReason.MeetingGuestIsolationRequired, result.skipped.single().code)
            assertEquals("opaque-receipt", result.undoReceipt?.raw)
        }
        assertEquals(4, seen.size)
        for ((idx, req) in requests.withIndex()) {
            assertEquals("POST", seen[idx].method)
            assertEquals("/api/v1/model-config/overrides/reset", seen[idx].path)
            val parsedBody = JsonCodec.decodeFromString<ModelOverrideResetRequest>(requireNotNull(seen[idx].body))
            assertEquals(req, parsedBody)
        }

        // Restore with signed receipt
        assertEquals(ModelRestoreOutcome.Restored, client.restoreOverrides(restoreReq.undoReceipt))
        val restoreCall = seen.last()
        assertEquals("POST", restoreCall.method)
        assertEquals("/api/v1/model-config/overrides/restore", restoreCall.path)
        assertEquals(restoreReq, JsonCodec.decodeFromString<ModelOverrideRestoreRequest>(requireNotNull(restoreCall.body)))

        // 409 Conflict on reset and restore, 410 Expired on restore, 422 validation error rethrows HubFailure
        val conflictReset = api({ 409 to """{"code":"conflict","error":"stale revision"}""" })
            .resetOverrides(requests[1])
        assertEquals(ModelOverrideResetOutcome.Conflict, conflictReset)

        val unprocessable = runCatching {
            api({ 422 to """{"code":"triage_model_in_use","error":"Screening is required by an enabled plugin."}""" })
                .resetOverrides(requests[1])
        }.exceptionOrNull() as? HubFailure
        assertNotNull(unprocessable)
        assertEquals(422, unprocessable?.status)
        assertEquals("Screening is required by an enabled plugin.", unprocessable?.message)

        assertEquals(
            ModelRestoreOutcome.Conflict,
            api({ 409 to """{"code":"conflict","error":"changed"}""" }).restoreOverrides(ModelOverrideUndoReceipt("r")),
        )
        assertEquals(
            ModelRestoreOutcome.Expired,
            api({ 410 to """{"code":"expired","error":"expired"}""" }).restoreOverrides(ModelOverrideUndoReceipt("r")),
        )
    }

    @Test fun scopedResetAndRestoreCarryManagerHeaderOverLoopbackHub() = runBlocking {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()
        val resultJson = commandsFixture.getValue("ModelOverrideResetResult").jsonArray.single().toString()
        val restoreJson = commandsFixture.getValue("ModelOverrideRestoreResult").jsonArray.single().toString()

        LoopbackHub(api = { req -> requests.add(req); responses.remove() }).use { hub ->
            OkHttpHubConnection(
                HubConnectionConfig(hub.hubId, null, "fixture-device", listOf(hub.endpoint("lan")), "test"),
                HubNetwork("loopback"),
            ).use { connection ->
                withTimeout(8_000) { connection.currentHello.first { it != null } }
                val scoped = HttpModelConfiguration(connection).forManager("assistant")

                responses.add(MockResponse().setBody(resultJson))
                val reset = scoped.resetOverrides(
                    ModelOverrideResetRequest(
                        scope = ModelOverrideScope(ModelOverrideScopeKind.Root, ModelPurposeID("assistant")),
                        expectedRevision = "catalog-before",
                        dryRun = false,
                    ),
                )
                assertTrue(reset is ModelOverrideResetOutcome.Done)

                responses.add(MockResponse().setBody(restoreJson))
                assertEquals(ModelRestoreOutcome.Restored, scoped.restoreOverrides(ModelOverrideUndoReceipt("opaque-receipt")))

                val recorded = List(2) { requests.remove() }
                assertEquals(
                    listOf(
                        "POST /api/v1/model-config/overrides/reset assistant",
                        "POST /api/v1/model-config/overrides/restore assistant",
                    ),
                    recorded.map { "${it.method} ${it.requestUrl?.encodedPath} ${it.getHeader(ManagerHeader)}" },
                )
            }
        }
    }
}
