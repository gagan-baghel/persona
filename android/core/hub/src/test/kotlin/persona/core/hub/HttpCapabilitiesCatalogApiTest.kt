package persona.core.hub

import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.CapabilityScopeUnverifiedException
import persona.core.contracts.api.RequestManager
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityState
import persona.core.contracts.generated.TaskManagerID

class HttpCapabilitiesCatalogApiTest {
    private val manager = TaskManagerID("work")

    @Test
    fun catalogAndDetailSendExplicitManagerAndLangAndVerifyScope() = withHub { wire, connection ->
        val api = HttpCapabilitiesCatalogApi(connection)

        wire.reply(
            """
            {
              "categories": [
                {"id": "models_engines", "label": "モデルとエンジン", "order": 5, "count": 1, "icon": "model"},
                {"id": "channels", "label": "チャンネル", "order": 0, "count": 0, "icon": "channels"}
              ],
              "items": [
                {
                  "ref": {"manager": "work", "kind": "builtin_module", "id": "execution-pools"},
                  "name": "Execution pools",
                  "origin": "builtin_module",
                  "categories": ["models_engines"],
                  "tier": "advanced",
                  "availability": {"state": "module_off"},
                  "module_lifecycle": {
                    "module_id": "execution-pools",
                    "enabled": false,
                    "loaded": false,
                    "compiled": true,
                    "restart_required": false,
                    "hot_reload": false
                  }
                }
              ],
              "total": 1
            }
            """.trimIndent(),
        )
        val catalog = api.catalog(manager, lang = "ja")
        assertEquals(listOf("channels", "models_engines"), catalog.categories.map { it.id.raw })
        assertEquals(CapabilityState.ModuleOff, catalog.items.single().availability.state)
        val catalogReq = wire.request("GET", "/api/v1/assistant/capabilities")
        assertEquals("ja", catalogReq.requestUrl!!.queryParameter("lang"))

        wire.reply(
            """
            {
              "item": {
                "ref": {"manager": "work", "kind": "builtin_module", "id": "execution-pools"},
                "name": "Execution pools",
                "origin": "builtin_module",
                "categories": ["models_engines"],
                "tier": "advanced",
                "availability": {"state": "module_off"},
                "module_lifecycle": {
                  "module_id": "execution-pools",
                  "enabled": false,
                  "loaded": false,
                  "compiled": true,
                  "restart_required": false,
                  "hot_reload": false,
                  "reason": "Off on work"
                }
              },
              "sections": []
            }
            """.trimIndent(),
        )
        val detail = api.detail(manager, "builtin_module", "execution-pools", lang = "zh-Hans")
        assertEquals(CapabilityKind.BuiltinModule, detail.item.ref.kind)
        assertEquals("Off on work", detail.item.moduleLifecycle?.reason?.raw)
        val detailReq = wire.request("GET", "/api/v1/assistant/capabilities/builtin_module/execution-pools")
        assertEquals("zh-Hans", detailReq.requestUrl!!.queryParameter("lang"))
    }

    @Test
    fun propagates403404503AndForeignManagerErrorsWithoutFallback() = withHub { wire, connection ->
        val api = HttpCapabilitiesCatalogApi(connection)

        for (status in listOf(403, 404, 503)) {
            wire.reply("""{"code":"denied_$status","error":"Status $status"}""", status = status)
            val err = runCatching { api.catalog(manager, lang = "en") }.exceptionOrNull() as HubFailure
            assertEquals(status, err.status)
            assertEquals("denied_$status", err.code)
            wire.request("GET", "/api/v1/assistant/capabilities")
        }

        // Foreign manager in payload must fail scope verification.
        wire.reply(
            """
            {
              "categories": [],
              "items": [
                {
                  "ref": {"manager": "assistant", "kind": "builtin_module", "id": "briefing"},
                  "name": "Briefing",
                  "origin": "builtin_module",
                  "categories": ["apps"],
                  "tier": "featured",
                  "availability": {"state": "available"}
                }
              ],
              "total": 1
            }
            """.trimIndent(),
        )
        val foreign = runCatching { api.catalog(manager, lang = "en") }.exceptionOrNull()
        assertTrue(foreign is CapabilityScopeUnverifiedException)
        wire.request("GET", "/api/v1/assistant/capabilities")
    }

    @Test
    fun hubManagersRestartTargetsExactManagerAndPropagatesRefusals() = withHub { wire, connection ->
        val managersApi = HttpHubManagers(connection)
        wire.reply("""{"ok":true,"manager":"work","mode":"service"}""")
        val ok = managersApi.restart("work")
        assertTrue(ok.ok)
        assertEquals("work", ok.manager)
        assertEquals("service", ok.mode)
        val restartReq = wire.requests.remove()
        assertEquals("POST", restartReq.method)
        assertEquals("/api/v1/managers/work/restart", restartReq.requestUrl!!.encodedPath)

        wire.reply("""{"code":"not_supervised","error":"Not managed by supervisor"}""", status = 409)
        val refused = runCatching { managersApi.restart("work") }.exceptionOrNull() as HubFailure
        assertEquals(409, refused.status)
        assertEquals("not_supervised", refused.code)
        assertFalse(refused.retryable)
        wire.requests.remove()
    }

    private fun withHub(block: suspend (Wire, OkHttpHubConnection) -> Unit) = runBlocking {
        val wire = Wire()
        LoopbackHub(api = { request ->
            wire.requests.add(request)
            wire.responses.remove()
        }).use { hub ->
            OkHttpHubConnection(
                HubConnectionConfig(hub.hubId, null, "fixture-device", listOf(hub.endpoint("lan")), "test"),
                HubNetwork("loopback"),
            ).use { connection ->
                withTimeout(8_000) { connection.currentHello.first { it != null } }
                withContext(RequestManager("elsewhere")) { block(wire, connection) }
            }
        }
    }

    private inner class Wire {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()

        fun reply(body: String = "", status: Int = 200) {
            responses.add(MockResponse().setResponseCode(status).setBody(body))
        }

        fun request(method: String, path: String): RecordedRequest = requests.remove().also {
            assertEquals(method, it.method)
            assertEquals(path, it.requestUrl!!.encodedPath)
            assertEquals(manager.raw, it.getHeader(ManagerHeader))
            assertEquals(manager.raw, it.requestUrl!!.queryParameter("manager"))
            assertEquals("Bearer fixture-device", it.getHeader("Authorization"))
        }
    }
}
