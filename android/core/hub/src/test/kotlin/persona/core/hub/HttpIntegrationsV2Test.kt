package persona.core.hub

import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ChannelChange
import persona.core.contracts.api.ChannelSettingsMoved
import persona.core.contracts.api.ChannelTarget
import persona.core.contracts.api.ExtensionSettingsMoved
import persona.core.contracts.api.IntegrationsScopeUnverifiedException
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.forManager
import persona.core.contracts.api.pinned
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.TaskManagerID

class HttpIntegrationsV2Test {
    private val manager = TaskManagerID("work")

    @After
    fun resetChoice() {
        AssistantManagerChoice.reset()
    }

    @Test
    fun projectionApiSendsExplicitManagerScopeAndRejectsForeignOwner() = withHub { wire, connection ->
        val api = HttpIntegrationsProjectionApi(connection)

        wire.reply(
            """
            {
              "items": [
                {
                  "ref": {"manager": "work", "kind": "channel", "id": "feishu"},
                  "name": "Feishu",
                  "origin": "standalone_channel",
                  "capabilities": ["channels"],
                  "availability": {"state": "available"}
                }
              ],
              "counts": {"all": 1, "channels": 1, "data": 0, "tools": 0},
              "availability": [{"source": "channels", "availability": {"state": "available"}}]
            }
            """.trimIndent(),
        )
        val catalog = api.catalog(manager)
        assertEquals(1, catalog.counts.all)
        assertEquals("feishu", catalog.items.single().ref.id.raw)
        wire.request("GET", "/api/v1/assistant/integrations", expectHeader = true)

        wire.reply(
            """
            {
              "item": {
                "ref": {"manager": "work", "kind": "channel", "id": "feishu"},
                "name": "Feishu",
                "origin": "standalone_channel",
                "capabilities": ["channels"],
                "availability": {"state": "available"}
              },
              "sections": [
                {
                  "kind": "conversation_and_push",
                  "ref": {"manager": "work", "kind": "channel", "id": "feishu"},
                  "availability": {"state": "available"},
                  "edit": "settings"
                }
              ],
              "availability": []
            }
            """.trimIndent(),
        )
        val detail = api.detail(manager, IntegrationKind.Channel, "feishu")
        assertEquals("feishu", detail.item.ref.id.raw)
        wire.request("GET", "/api/v1/assistant/integrations/channel/feishu", expectHeader = true)

        // Foreign manager payload must fail scope verification.
        wire.reply(
            """
            {
              "items": [
                {
                  "ref": {"manager": "assistant", "kind": "channel", "id": "feishu"},
                  "name": "Feishu",
                  "origin": "standalone_channel",
                  "capabilities": ["channels"],
                  "availability": {"state": "available"}
                }
              ],
              "counts": {"all": 1, "channels": 1, "data": 0, "tools": 0},
              "availability": []
            }
            """.trimIndent(),
        )
        val foreign = runCatching { api.catalog(manager) }.exceptionOrNull()
        assertTrue(foreign is IntegrationsScopeUnverifiedException)
        wire.request("GET", "/api/v1/assistant/integrations", expectHeader = true)
    }

    @Test
    fun channelManagementScopesToSelectedManagerSendsExpectedRevisionAndDecodes409SettingsMoved() = withHub { wire, connection ->
        val scoped = HttpChannelManagement(connection, flowOf(true)).forManager("work")

        wire.reply(
            """{"id":"feishu","name":"Feishu","kind":"im","source":"builtin","installed":true,"enabled":true,"state":"connected","revision":"rev-ch-1"}""",
        )
        val read = scoped.channel("feishu")
        assertEquals("rev-ch-1", read.revision)
        wire.request("GET", "/api/v1/channels/feishu", expectHeader = false)

        // Revision-locked PUT sends expected_revision and targets ?manager=work.
        wire.reply(
            """{"id":"feishu","name":"Feishu","kind":"im","source":"builtin","installed":true,"enabled":false,"state":"disabled","revision":"rev-ch-2"}""",
        )
        val saved = scoped.update(
            "feishu",
            ChannelChange(enabled = false, target = ChannelTarget.New, expectedRevision = "rev-ch-1"),
        )
        assertEquals("rev-ch-2", saved.revision)
        val lockedReq = wire.request("PUT", "/api/v1/channels/feishu", expectHeader = false)
        assertEquals("""{"expected_revision":"rev-ch-1","enabled":false,"target":{"kind":"new"}}""", lockedReq.body.readUtf8())

        // Legacy hub without revision omits expected_revision completely.
        wire.reply(
            """{"id":"feishu","name":"Feishu","kind":"im","source":"builtin","installed":true,"enabled":true,"state":"connected"}""",
        )
        scoped.update("feishu", ChannelChange(enabled = true, expectedRevision = null))
        val legacyReq = wire.request("PUT", "/api/v1/channels/feishu", expectHeader = false)
        assertEquals("""{"enabled":true}""", legacyReq.body.readUtf8())

        // 409 settings_moved decodes into ChannelSettingsMoved with optional current.revision.
        wire.reply(
            """{"code":"settings_moved","error":"Settings changed elsewhere","current":{"revision":"rev-ch-9"}}""",
            status = 409,
        )
        val conflict = runCatching {
            scoped.update("feishu", ChannelChange(enabled = false, expectedRevision = "rev-ch-1"))
        }.exceptionOrNull() as ChannelSettingsMoved
        assertEquals("rev-ch-9", conflict.currentRevision)
        wire.request("PUT", "/api/v1/channels/feishu", expectHeader = false)
    }

    @Test
    fun extensionManagementScopesToSelectedManagerSendsExpectedRevisionAndDecodes409SettingsMoved() = withHub(ambientManager = null) { wire, connection ->
        AssistantManagerChoice.choose(connection.http.hubId, "work", "assistant")
        val pins = ManagerPins.of(listOf(listOf("extensions"), listOf("plugins")), "work", connection.http.hubId)
        val scoped = HttpExtensionManagement(connection, flowOf(true)).pinned(pins)

        wire.reply(
            """{"id":"demo","name":"Demo","kind":"api","status":"running","revision":"rev-ext-1","config":{"host":"a.example.com"}}""",
        )
        val read = scoped.extension("demo")
        assertEquals("rev-ext-1", read.revision)
        wire.request("GET", "/api/v1/extensions/demo/-/", expectHeader = false)

        // Revision-locked PUT sends expected_revision and targets ?manager=work.
        wire.reply(
            """{"id":"demo","name":"Demo","kind":"api","status":"running","revision":"rev-ext-2","config":{"host":"b.example.com"}}""",
        )
        val saved = scoped.setConfig("demo", JsonObject(mapOf("host" to JsonPrimitive("b.example.com"))), "rev-ext-1")
        assertEquals("rev-ext-2", saved.revision)
        val putReq = wire.request("PUT", "/api/v1/extensions/demo/-/config", expectHeader = false)
        assertEquals("""{"config":{"host":"b.example.com"},"expected_revision":"rev-ext-1"}""", putReq.body.readUtf8())

        // Immediate fixed-field save sends preserve_entries=1 AND expected_revision.
        wire.reply(
            """{"id":"demo","name":"Demo","kind":"api","status":"running","revision":"rev-ext-3","config":{"host":"b.example.com"}}""",
        )
        scoped.setConfigPreservingEntries("demo", JsonObject(mapOf("host" to JsonPrimitive("b.example.com"))), "rev-ext-2")
        val preserveReq = wire.request("PUT", "/api/v1/extensions/demo/-/config", expectHeader = false)
        assertEquals("1", preserveReq.requestUrl!!.queryParameter("preserve_entries"))
        assertEquals("""{"config":{"host":"b.example.com"},"expected_revision":"rev-ext-2"}""", preserveReq.body.readUtf8())

        // Legacy hub without revision omits expected_revision completely.
        wire.reply(
            """{"id":"demo","name":"Demo","kind":"api","status":"running","config":{"host":"c.example.com"}}""",
        )
        scoped.setConfig("demo", JsonObject(mapOf("host" to JsonPrimitive("c.example.com"))), expectedRevision = null)
        val legacyReq = wire.request("PUT", "/api/v1/extensions/demo/-/config", expectHeader = false)
        val legacyBody = legacyReq.body.readUtf8()
        assertFalse(legacyBody.contains("expected_revision"))
        assertEquals("""{"config":{"host":"c.example.com"}}""", legacyBody)

        // 409 settings_moved with current snapshot decodes config and revision.
        wire.reply(
            """{"code":"settings_moved","error":"Settings moved","current":{"revision":"rev-ext-8","config":{"host":"remote.example.com","port":8443}}}""",
            status = 409,
        )
        val conflict = runCatching {
            scoped.setConfig("demo", JsonObject(mapOf("host" to JsonPrimitive("mine.example.com"))), "rev-ext-1")
        }.exceptionOrNull() as ExtensionSettingsMoved
        assertEquals("rev-ext-8", conflict.currentRevision)
        assertEquals(
            JsonObject(mapOf("host" to JsonPrimitive("remote.example.com"), "port" to JsonPrimitive(8443))),
            conflict.currentConfig,
        )
        wire.request("PUT", "/api/v1/extensions/demo/-/config", expectHeader = false)

        // 409 settings_moved without current snapshot still decodes cleanly.
        wire.reply("""{"code":"settings_moved","error":"Settings moved"}""", status = 409)
        val bareConflict = runCatching {
            scoped.setConfig("demo", JsonObject(mapOf("host" to JsonPrimitive("mine.example.com"))), "rev-ext-1")
        }.exceptionOrNull() as ExtensionSettingsMoved
        assertNull(bareConflict.currentRevision)
        assertNull(bareConflict.currentConfig)
        wire.request("PUT", "/api/v1/extensions/demo/-/config", expectHeader = false)
    }

    private fun withHub(
        ambientManager: String? = "elsewhere",
        block: suspend (Wire, OkHttpHubConnection) -> Unit,
    ) = runBlocking {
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
                if (ambientManager != null) {
                    withContext(RequestManager(ambientManager)) { block(wire, connection) }
                } else {
                    block(wire, connection)
                }
            }
        }
    }

    private inner class Wire {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()

        fun reply(body: String = "", status: Int = 200) {
            responses.add(MockResponse().setResponseCode(status).setBody(body))
        }

        fun request(method: String, path: String, expectHeader: Boolean): RecordedRequest = requests.remove().also {
            assertEquals(method, it.method)
            assertEquals(path, it.requestUrl!!.encodedPath)
            assertEquals(manager.raw, it.requestUrl!!.queryParameter("manager"))
            if (expectHeader) assertEquals(manager.raw, it.getHeader(ManagerHeader))
            assertEquals("Bearer fixture-device", it.getHeader("Authorization"))
        }
    }
}
