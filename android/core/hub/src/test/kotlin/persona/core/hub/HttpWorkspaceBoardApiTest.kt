package persona.core.hub

import java.net.InetAddress
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.JsonCodec
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardCardChange
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.api.WorkspaceBoardActivityDetailResult
import persona.core.contracts.api.WorkspaceBoardActivityPageResult
import persona.core.contracts.api.WorkspaceBoardMutateResult
import persona.core.contracts.api.WorkspaceBoardReadResult
import persona.core.contracts.api.WorkspaceBoardSettingResult

class HttpWorkspaceBoardApiTest {
    private val loopback = InetAddress.getLoopbackAddress().hostAddress!!

    private fun startHub(
        requests: Channel<RecordedRequest>,
        handler: (RecordedRequest) -> MockResponse,
    ): MockWebServer = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path!!.substringBefore('?')
                if (path == "/api/v1/health") return MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                if (path == "/api/v1/ws") return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send("""{"type":"hello","hub_id":"test-hub","features":["client_ops"]}""")
                    }
                })
                requests.trySend(request)
                return handler(request)
            }
        }
        start(InetAddress.getLoopbackAddress(), 0)
    }

    private fun connectionFor(server: MockWebServer): OkHttpHubConnection {
        val url = server.url("/").newBuilder().host(loopback).build().toString().trimEnd('/')
        return OkHttpHubConnection(
            HubConnectionConfig("test-hub", null, "wb-token", listOf(Endpoint(url, "name")), "test-device"),
            HubNetwork("online"),
        )
    }

    @Test fun readsWritesBoardSettingsCatalogAndActivity() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        startHub(requests) { req ->
            val path = req.path!!
            when {
                path == "/api/v1/workspace-board/settings" && req.method == "GET" ->
                    MockResponse().setBody("""{"enabled":false,"can_write":true}""")
                path == "/api/v1/workspace-board/settings" && req.method == "PUT" ->
                    MockResponse().setBody("""{"enabled":true,"can_write":true}""")
                path == "/api/v1/workspace-board" && req.method == "GET" ->
                    MockResponse().setBody("""{"revision":3,"columns":[{"id":"todo","title":"To do"}],"cards":[],"can_write":true,"batch_cards":true,"activity":true}""")
                path == "/api/v1/workspace-board" && req.method == "POST" -> {
                    val body = JsonCodec.parseToJsonElement(req.body.clone().readUtf8()) as JsonObject
                    assertEquals(setOf("revision", "action", "changes"), body.keys)
                    MockResponse().setBody("""{"revision":4,"columns":[{"id":"todo","title":"To do"}],"cards":[],"can_write":true,"batch_cards":true,"activity":true}""")
                }
                path == "/api/v1/workspaces?fresh=1" ->
                    MockResponse().setBody("""{"stale":false,"workspaces":[{"id":"ws_1","machine_id":"m1","source":"paseo","source_id":"s1","title":"App","cwd":"/repo/app","online":true,"available":true}],"errors":[]}""")
                path.startsWith("/api/v1/workspace-board/activity?") ->
                    MockResponse().setBody("""{"entries":[{"revision":"4","at":"2026-12-03T20:00:00+08:00","change_count":1,"card_count":1,"kinds":["card_updated"]}],"latest_revision":"4","retention_limit":500}""")
                path.startsWith("/api/v1/workspace-board/activity/4?") ->
                    MockResponse().setBody("""{"revision":"4","at":"2026-12-03T20:00:00+08:00","changes":[{"kind":"card_updated","id":"c1","title":"App","fields":["pinned"],"before":{"title":"App","pinned":false},"after":{"title":"App","pinned":true}}],"total":1}""")
                else -> MockResponse().setResponseCode(404)
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpWorkspaceBoardApi(conn)

                val initialSetting = api.readSettings() as WorkspaceBoardSettingResult.Loaded
                assertEquals(false, initialSetting.settings.enabled)
                assertTrue(initialSetting.settings.canWrite)

                val updatedSetting = api.putSettings(true) as WorkspaceBoardSettingResult.Loaded
                assertEquals(true, updatedSetting.settings.enabled)

                val board = api.readBoard() as WorkspaceBoardReadResult.Loaded
                assertEquals(3L, board.board.revision)

                val saved = api.mutateBoard(
                    WorkspaceBoardMutation(
                        revision = 3L,
                        action = WorkspaceBoardAction.BATCH_CARDS,
                        changes = listOf(WorkspaceBoardCardChange(id = "c1", pinned = true)),
                    ),
                ) as WorkspaceBoardMutateResult.Saved
                assertEquals(4L, saved.board.revision)

                val catalog = api.listWorkspaces(fresh = true)
                assertEquals(1, catalog.workspaces.size)
                assertEquals("ws_1", catalog.workspaces[0].id)

                val activity = api.readActivity(limit = 20) as WorkspaceBoardActivityPageResult.Loaded
                assertEquals(1, activity.page.entries.size)

                val detail = api.readActivityDetail("4", offset = 0, limit = 30) as WorkspaceBoardActivityDetailResult.Loaded
                assertEquals(1, detail.detail.changes.size)
            }
        }
    }

    @Test fun degradesGracefullyOnLegacy404AndConflict409() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        startHub(requests) { req ->
            when (req.path!!.substringBefore('?')) {
                "/api/v1/workspace-board/settings" -> MockResponse().setResponseCode(404).setBody("""{"error":"not found"}""")
                "/api/v1/workspace-board" -> if (req.method == "GET") {
                    MockResponse().setResponseCode(503).setBody("""{"code":"not_supported","error":"no board store"}""")
                } else {
                    MockResponse().setResponseCode(409).setBody("""{"code":"conflict","error":"stale revision"}""")
                }
                else -> MockResponse().setResponseCode(404)
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpWorkspaceBoardApi(conn)
                assertEquals(WorkspaceBoardSettingResult.Unsupported, api.readSettings())
                assertEquals(WorkspaceBoardReadResult.Unsupported, api.readBoard())
                val conflict = api.mutateBoard(
                    WorkspaceBoardMutation(revision = 1L, action = WorkspaceBoardAction.ADD_COLUMN, title = "Later"),
                )
                assertTrue(conflict is WorkspaceBoardMutateResult.Conflict)
            }
        }
    }
}
