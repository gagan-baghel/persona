package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.ModelPick
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChannelBinding
import persona.core.contracts.api.ChannelConfig
import persona.core.contracts.api.DiscoveredOptInUpdate
import persona.core.contracts.api.ExecutionChannelDelete
import persona.core.contracts.api.ExecutionChannelMutation
import persona.core.contracts.api.ExecutionChannelRollback
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.ModelProfileSave

class HttpExecutionConfigTest {
    private fun <T> withExecutionHub(block: suspend (MockWebServer, HttpExecutionConfig) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpExecutionConfig { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            })
        }
    }

    @Test
    fun catalogValidateAndOlderHub404Fallback() = withExecutionHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"runtimes":[{"runtime":"claude","protocols":["anthropic_messages"]}],"channels":[],"machines":[],"aliases":[]}"""))
        val catalog = api.catalog("mac-1")
        assertEquals(1, catalog?.runtimes?.size)
        assertEquals("/api/v1/execution/catalog?machine=mac-1", server.takeRequest().path)

        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
        assertNull(api.catalog())
        assertEquals("/api/v1/execution/catalog", server.takeRequest().path)

        server.enqueue(MockResponse().setBody("""{"spec":{"runtime":"claude","channel":"gw"},"level":"allowed","recommended":true,"launcher":"claude-gw"}"""))
        val verdict = api.validate(ExecutionSpec(runtime = "claude", channel = "gw"), "mac-1")
        assertEquals("allowed", verdict?.level)
        val validateReq = server.takeRequest()
        assertEquals("POST", validateReq.method)
        assertEquals("/api/v1/execution/validate", validateReq.path)
        val validateBody = JsonCodec.parseToJsonElement(validateReq.body.readUtf8()).jsonObject
        assertEquals("mac-1", validateBody["machine"]?.jsonPrimitive?.content)
        assertEquals("claude", validateBody["spec"]?.jsonObject?.get("runtime")?.jsonPrimitive?.content)
    }

    @Test
    fun channelsCrudRevision409AndRollback() = withExecutionHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"revision":3,"channels":[{"name":"gw","base_url":"https://gw.example","has_key":true,"endpoints":["anthropic_messages"],"bindings":[{"runtime":"claude","alias":"claude-gw"}]}],"rollbacks":[]}"""))
        val view = api.channels()
        assertEquals(3L, view?.revision)
        assertEquals(1, view?.channels?.size)
        assertEquals("/api/v1/execution/channels", server.takeRequest().path)

        server.enqueue(MockResponse().setBody("""{"ok":true,"revision":4,"channel":{"name":"gw","base_url":"https://gw.example","has_key":true,"endpoints":["anthropic_messages"],"bindings":[{"runtime":"claude","alias":"claude-gw"}]}}"""))
        val saved = api.saveChannel(
            ChannelConfig(
                name = "gw",
                baseUrl = "https://gw.example",
                hasKey = true,
                apiKey = "",
                endpoints = listOf("anthropic_messages"),
                bindings = listOf(ChannelBinding("claude", "claude-gw")),
            ),
            revision = 3L,
        )
        assertTrue(saved is ExecutionChannelMutation.Saved)
        assertEquals(4L, (saved as ExecutionChannelMutation.Saved).revision)
        val putReq = server.takeRequest()
        assertEquals("PUT", putReq.method)
        assertEquals("/api/v1/execution/channels/gw", putReq.path)
        val putBody = JsonCodec.parseToJsonElement(putReq.body.readUtf8()).jsonObject
        assertEquals("3", putBody["revision"]?.jsonPrimitive?.content)
        assertNull(putBody["api_key"])
        assertNull(putBody["has_key"])

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"conflict"}"""))
        assertEquals(
            ExecutionChannelMutation.Conflict,
            api.saveChannel(ChannelConfig(name = "gw", baseUrl = "https://gw.example"), revision = 2L),
        )
        server.takeRequest()

        server.enqueue(MockResponse().setBody("""{"ok":true,"revision":5}"""))
        val deleted = api.deleteChannel("gw", revision = 4L)
        assertEquals(ExecutionChannelDelete.Deleted(5L), deleted)
        val delReq = server.takeRequest()
        assertEquals("DELETE", delReq.method)
        assertEquals("/api/v1/execution/channels/gw?revision=4", delReq.path)

        server.enqueue(MockResponse().setBody("""{"ok":true,"revision":6}"""))
        val rolled = api.rollbackChannels(revision = 3L)
        assertEquals(ExecutionChannelRollback.RolledBack(6L), rolled)
        val rbReq = server.takeRequest()
        assertEquals("POST", rbReq.method)
        assertEquals("/api/v1/execution/channels/rollback", rbReq.path)
        assertEquals("3", JsonCodec.parseToJsonElement(rbReq.body.readUtf8()).jsonObject["revision"]?.jsonPrimitive?.content)
    }

    @Test
    fun assistantLastGoodRestoreAndModelPickDimensionsAndOptionalProfiles() = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val assistant = HttpAssistantManagement(server.url("/").toString(), "tok", http)

            server.enqueue(MockResponse().setBody("""{"model_pick":{"launcher":"claude-gw","model":"sonnet","effort":"high","runtime":"claude","channel":"gw"}}"""))
            val picked = assistant.setModelPick(
                SessionKey("m1", "s1"),
                ModelPick(launcher = "claude-gw", model = "sonnet", effort = "high", runtime = "claude", channel = "gw"),
            )
            assertEquals("claude", picked.runtime)
            assertEquals("gw", picked.channel)
            val pickBody = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
            assertEquals("claude", pickBody["runtime"]?.jsonPrimitive?.content)
            assertEquals("gw", pickBody["channel"]?.jsonPrimitive?.content)

            server.enqueue(MockResponse().setBody("""{"last_good":{"spec":{"runtime":"claude","channel":"gw","model":"sonnet"},"launcher":"claude-gw","machine":"m1","at":"2026-11-29T00:00:00Z"}}"""))
            val lastGood = assistant.lastGoodModel(SessionKey("m1", "s1"))
            assertEquals("claude-gw", lastGood?.launcher)
            assertEquals("/api/v1/assistant/conversations/s1/model/last-good", server.takeRequest().path)

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"none"}"""))
            assertNull(assistant.restoreLastGoodModel(SessionKey("m1", "s1")))
            assertEquals("/api/v1/assistant/conversations/s1/model/restore", server.takeRequest().path)

            val models = HttpModelConfiguration { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }
            server.enqueue(MockResponse().setBody("""{"revision":2,"profiles":[]}"""))
            assertEquals(2L, models.deactivateProfile().revision)
            assertEquals("/api/v1/model-profiles/deactivate", server.takeRequest().path)

            server.enqueue(MockResponse().setBody("""{"revision":3,"profiles":[]}"""))
            assertTrue(models.deleteProfile("work", revision = 2L) is ModelProfileSave.Saved)
            assertEquals("/api/v1/model-profiles/work?revision=2", server.takeRequest().path)

            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"conflict"}"""))
            assertEquals(ModelProfileSave.Conflict, models.clearProfiles(revision = 1L))
            assertEquals("/api/v1/model-profiles?revision=1", server.takeRequest().path)
        }
    }

    @Test
    fun discoveredToolsAndCursorDefaultPermissionModeWireContract() = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val exec = HttpExecutionConfig { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }
            server.enqueue(MockResponse().setBody("""{"version":1,"tools":[],"machines":[{"machine":"mac-1","name":"Mac","online":true,"tools":[{"key":"shell:zshrc:pi","machine":"mac-1","online":true,"launcher":"pi","display_name":"pi","agent":"pi","source":"zshrc","source_kind":"shell_path","enabled":false}]}],"entries":[]}"""))
            val view = exec.discovered()
            assertEquals(1, view?.machines?.size)
            assertEquals("pi", view?.machines?.first()?.tools?.first()?.launcher)
            assertEquals("/api/v1/execution/discovered", server.takeRequest().path)

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            assertNull(exec.discovered("mac-1"))
            assertEquals("/api/v1/execution/discovered?machine=mac-1", server.takeRequest().path)

            server.enqueue(MockResponse().setBody("""{"ok":true,"version":1,"tools":[],"machines":[{"machine":"mac-1","name":"Mac","online":true,"tools":[{"key":"shell:zshrc:pi","machine":"mac-1","online":true,"launcher":"pi","display_name":"pi","agent":"pi","source":"zshrc","source_kind":"shell_path","enabled":true}]}],"entries":[]}"""))
            val saved = exec.saveDiscovered(DiscoveredOptInUpdate(machine = "mac-1", source = "zshrc", launcher = "pi", enabled = true))
            assertTrue(saved.machines.first().tools.first().enabled)
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("/api/v1/execution/discovered", putReq.path)
            val putBody = JsonCodec.parseToJsonElement(putReq.body.readUtf8()).jsonObject
            assertEquals("mac-1", putBody["machine"]?.jsonPrimitive?.content)
            assertEquals("pi", putBody["launcher"]?.jsonPrimitive?.content)
            assertEquals("true", putBody["enabled"]?.jsonPrimitive?.content)

            val providers = HttpProviderSetup { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }
            server.enqueue(MockResponse().setBody("""{"launcher":{"name":"cursor","display_name":"Cursor","source":"zshrc","agent":"cursor","default_permission_mode":"acceptEdits"}}"""))
            val updated = providers.setDefaultPermissionMode("cursor", "acceptEdits")
            assertEquals("acceptEdits", updated.defaultPermissionMode)
            val permReq = server.takeRequest()
            assertEquals("PUT", permReq.method)
            assertEquals("/api/v1/launchers/cursor", permReq.path)
            val permBody = JsonCodec.parseToJsonElement(permReq.body.readUtf8()).jsonObject
            assertEquals("acceptEdits", permBody["default_permission_mode"]?.jsonPrimitive?.content)
        }
    }
}
