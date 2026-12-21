package persona.core.hub

import persona.core.contracts.api.*
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import org.junit.Assert.*
import org.junit.Test

class HttpTerminalPanesTest {
    private fun <T> withHub(
        timeouts: MutableList<Long?> = mutableListOf(),
        writable: Boolean = true,
        block: suspend (MockWebServer, HttpTerminalPanes) -> T,
    ): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpTerminalPanes(flowOf(true), writable = { writable }) { path, method, body, timeout ->
                timeouts += timeout
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            })
        }
    }

    // The mock hub's shape (scripts/mock/mock_hub.py mock_panes): an agent pane with its session, shells without.
    @Test fun panesReadTheMachinesHostsWorkspacesTabsAndPanes() = withHub { server, panes ->
        server.enqueue(MockResponse().setBody("""{"hosts":[{"kind":"herdr","stream":true,"control":true,"new_tab":true,"worktree":true,
            "workspaces":[{"id":"w1","label":"persona","number":1,"cwd":"/home/me/persona","branch":"main"}],
            "tabs":[{"id":"w1:t1","workspace_id":"w1","label":"agent-1","number":1}],
            "panes":[{"pane":"w1:p1","terminal":"pane:w1:p1","tab_id":"w1:t1","workspace_id":"w1","agent":"claude","status":"working","title":"Fix login","cwd":"/home/me/persona","session_id":"s-1"},
                     {"pane":"w1:p2","terminal":"pane:w1:p2","tab_id":"w1:t1","workspace_id":"w1","title":"zsh"}]}]}"""))
        val host = panes.panes("desk/a").hosts.single()
        assertEquals("/api/v1/machines/desk%2Fa/panes", server.takeRequest().let { assertEquals("GET", it.method); it.path })
        assertTrue(host.newTab && host.stream && host.control)
        assertEquals(PaneSpace("w1", "persona", 1, "/home/me/persona", "main"), host.workspaces.single())
        assertEquals(PaneTab("w1:t1", "w1", "agent-1", 1), host.tabs.single())
        assertEquals("s-1", host.panes[0].sessionId)
        assertEquals("claude", host.panes[0].agent)
        assertEquals(PaneItem("w1:p2", "pane:w1:p2", "w1:t1", "w1", title = "zsh"), host.panes[1])
    }

    @Test fun aNewTabPostsTheWorkspaceAndItsHostOnly() = withHub { server, panes ->
        server.enqueue(MockResponse().setBody("""{"pane":"w2:p4","terminal":"pane:w2:p4","tab_id":"w2:t4"}"""))
        assertEquals(NewPaneTab("w2:p4", "pane:w2:p4", "w2:t4"), panes.newTab("desk", "w2", "herdr"))
        server.takeRequest().let {
            assertEquals("POST", it.method)
            assertEquals("/api/v1/machines/desk/panes", it.path)
            assertEquals(Json.parseToJsonElement("""{"workspace_id":"w2","kind":"herdr"}"""), Json.parseToJsonElement(it.body.readUtf8()))
        }
        // No host named: the hub uses the machine's own.
        assertEquals(Json.parseToJsonElement("""{"workspace_id":"w2"}"""), newTabBody("w2", null, null))
    }

    @Test fun aHomeTerminalPostsTheHostAndHomeDirectory() = withHub { server, panes ->
        server.enqueue(MockResponse().setBody("""{"pane":"w1:p1","terminal":"pane:w1:p1","tab_id":"w1:t1"}"""))
        panes.newTab("desk", "", "herdr", cwd = "~")
        server.takeRequest().let {
            assertEquals("POST", it.method)
            assertEquals(Json.parseToJsonElement("""{"kind":"herdr","cwd":"~","new_space":true}"""), Json.parseToJsonElement(it.body.readUtf8()))
        }
        assertTrue(HttpTerminalPanes.offersNewSpace(emptySet()))
        assertTrue(HttpTerminalPanes.offersNewSpace(setOf(HttpTerminalPanes.NEW_SPACE)))
        assertFalse(HttpTerminalPanes.offersNewSpace(setOf(HttpTerminalPanes.TERMINAL_PANES)))
    }

    @Test fun aRefusedNewTabSaysTheHubsWords() = withHub { server, panes ->
        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"opening a terminal needs a full device"}"""))
        val failed = runCatching { panes.newTab("desk", "w1") }.exceptionOrNull() as HubFailure
        assertEquals(403, failed.status)
        assertTrue(failed.message.orEmpty().contains("full device"))
    }

    @Test fun finishedTerminalsArePreviewedThenClosedByExplicitPaneIds() = withHub { server, panes ->
        server.enqueue(MockResponse().setBody("""{"closed":[{"pane":"w1:p2","session_id":"s","tab_id":"t","workspace_id":"w1"}],"kept":[{"pane":"w1:p3","why":"program"}],"preview":true}"""))
        val preview = panes.closeFinished("desk/a", preview = true)
        assertEquals("s", preview.closed.single().sessionId)
        assertEquals("program", preview.kept.single().why)
        server.takeRequest().let {
            assertEquals("/api/v1/machines/desk%2Fa/panes/close_finished", it.path)
            assertEquals("POST", it.method)
            assertEquals("""{"preview":true}""", it.body.readUtf8())
        }
        server.enqueue(MockResponse().setBody("""{"closed":[],"kept":[{"pane":"w1:p2","why":"program"}]}"""))
        assertEquals(1, panes.closeFinished("desk", panes = preview.closed.map { it.pane }).kept.size)
        assertEquals("""{"panes":"w1:p2"}""", server.takeRequest().body.readUtf8())
        server.enqueue(MockResponse().setBody("{}"))
        panes.close("desk", "w1:p4")
        server.takeRequest().let {
            assertEquals("/api/v1/machines/desk/panes/close", it.path)
            assertEquals("""{"pane":"w1:p4"}""", it.body.readUtf8())
        }
        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"full device required"}"""))
        assertEquals(403, (runCatching { panes.closeFinished("desk", preview = true) }.exceptionOrNull() as HubFailure).status)
    }

    @Test fun finishedCleanupWaitsForTheNodesLongerDeadline() {
        val timeouts = mutableListOf<Long?>()
        withHub(timeouts) { server, panes ->
            server.enqueue(MockResponse().setBody("{}"))
            panes.closeFinished("desk", preview = true)
            server.enqueue(MockResponse().setBody("{}"))
            panes.closeFinished("desk", panes = listOf("w1:p1"))
            server.enqueue(MockResponse().setBody("{}"))
            panes.close("desk", "w1:p2")
        }
        assertEquals(listOf(70L, 70L, 35L), timeouts)
    }

    @Test fun splitAgentGitAndTabActionsMatchServerRoutesTimeoutsAndNormalizeMachineIds() {
        val timeouts = mutableListOf<Long?>()
        withHub(timeouts) { server, panes ->
            // 1. panes/split (right + down, secondary hub suffix stripped, path segment encoded)
            server.enqueue(MockResponse().setBody("""{"pane":"w1:p5","terminal":"pane:w1:p5"}"""))
            val split = panes.splitPane("desk/a~g01234567", "w1:p2", PaneSplitDirection.Right)
            assertEquals(PaneSplitResult("w1:p5", "pane:w1:p5"), split)
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk%2Fa/panes/split", it.path)
                assertEquals(Json.parseToJsonElement("""{"pane":"w1:p2","direction":"right"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            server.enqueue(MockResponse().setBody("""{"pane":"w1:p6","terminal":"pane:w1:p6"}"""))
            assertEquals("w1:p6", panes.splitPane("desk", "w1:p2", PaneSplitDirection.Down).pane)
            assertEquals(Json.parseToJsonElement("""{"pane":"w1:p2","direction":"down"}"""), Json.parseToJsonElement(server.takeRequest().body.readUtf8()))

            // 2. panes/agent (120s hub timeout -> 130s client timeout)
            server.enqueue(MockResponse().setBody("""{"session_id":"sess-9"}"""))
            assertEquals(PaneAgentResult("sess-9"), panes.runAgentInPane("desk~gdeadbeef", "w1:p2", "claude"))
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk/panes/agent", it.path)
                assertEquals(Json.parseToJsonElement("""{"pane":"w1:p2","launcher":"claude"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            // 3. panes/git (90s hub timeout -> 100s client timeout; pane target and workspace+kind target)
            server.enqueue(MockResponse().setBody("""{"op":"pull","outcome":"pulled","message":"Pulled","output":"Fast-forward"}"""))
            val pullRes = panes.gitPaneAction("desk~g01234567", PaneGitOp.Pull, pane = "w1:p2")
            assertEquals(PaneGitResult("pull", "pulled", "Pulled", "Fast-forward"), pullRes)
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk/panes/git", it.path)
                assertEquals(Json.parseToJsonElement("""{"op":"pull","pane":"w1:p2"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            server.enqueue(MockResponse().setBody("""{"op":"push","outcome":"pushed","message":"Pushed"}"""))
            val pushRes = panes.gitPaneAction("desk", PaneGitOp.Push, workspaceId = "w1", kind = "orca")
            assertEquals("pushed", pushRes.outcome)
            server.takeRequest().let {
                assertEquals("/api/v1/machines/desk/panes/git", it.path)
                assertEquals(Json.parseToJsonElement("""{"op":"push","workspace_id":"w1","kind":"orca"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            server.enqueue(MockResponse().setBody("""{"op":"fetch","outcome":"fetched","message":"Fetched"}"""))
            assertEquals("fetched", panes.gitPaneAction("desk", PaneGitOp.Fetch, pane = "w1:p2").outcome)
            server.takeRequest()

            // 4. tabs/close
            server.enqueue(MockResponse().setBody("{}"))
            panes.closeTab("desk/b~gabcdef01", "w1:t2", kind = "herdr")
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk%2Fb/tabs/close", it.path)
                assertEquals(Json.parseToJsonElement("""{"tab_id":"w1:t2","kind":"herdr"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            // 5. tabs/rename (collapses whitespace; omits kind when null)
            server.enqueue(MockResponse().setBody("{}"))
            panes.renameTab("desk~gabcdef01", "w1:t2", "  build \n logs  ")
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk/tabs/rename", it.path)
                assertEquals(Json.parseToJsonElement("""{"tab_id":"w1:t2","label":"build logs"}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }
        }
        assertEquals(listOf(35L, 35L, 130L, 100L, 100L, 100L, 35L, 35L), timeouts)
    }

    @Test fun nodeActionsPropagateHubErrorsAndValidateInputs() = withHub(writable = false) { server, panes ->
        assertFalse(panes.canWrite("desk"))

        // Validation guards never hit the network
        assertTrue(runCatching { panes.renameTab("desk", "w1:t1", "   \n ") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { panes.renameTab("desk", "w1:t1", "a".repeat(81)) }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { panes.gitPaneAction("desk", PaneGitOp.Fetch) }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { panes.splitPane("desk", " ", PaneSplitDirection.Right) }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { panes.runAgentInPane("desk", "w1:p1", " ") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { panes.closeTab("desk", " ") }.exceptionOrNull() is IllegalArgumentException)
        assertEquals(0, server.requestCount)

        // Error responses become HubFailure with status and message
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"pane is not at a shell prompt","code":"pane_not_at_prompt"}"""))
        val agentErr = runCatching { panes.runAgentInPane("desk", "w1:p2", "claude") }.exceptionOrNull() as HubFailure
        assertEquals(409, agentErr.status)
        assertEquals("pane_not_at_prompt", agentErr.code)

        server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"changing a computer's terminals needs a full device"}"""))
        val forbidden = runCatching { panes.splitPane("desk", "w1:p2", PaneSplitDirection.Right) }.exceptionOrNull() as HubFailure
        assertEquals(403, forbidden.status)

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"HEAD is detached","code":"detached_head"}"""))
        val gitErr = runCatching { panes.gitPaneAction("desk", PaneGitOp.Push, pane = "w1:p2") }.exceptionOrNull() as HubFailure
        assertEquals(409, gitErr.status)
        assertEquals("detached_head", gitErr.code)
    }

    @Test fun openInFolderPostsCwdWithoutNewSpaceAndPropagatesNodeOutdated() = withHub { server, panes ->
        assertTrue(panes.opensInFolder("desk"))
        assertTrue(runCatching { panes.openInFolder("desk", "   ") }.exceptionOrNull() is IllegalArgumentException)
        assertEquals(0, server.requestCount)

        server.enqueue(MockResponse().setBody("""{"pane":"w1:p9","terminal":"pane:w1:p9","tab_id":"w1:t3"}"""))
        val opened = panes.openInFolder("desk~g12345678", "/Users/me/proj/src", workspaceId = "w1")
        assertEquals("pane:w1:p9", opened.terminal)
        server.takeRequest().let {
            assertEquals("POST", it.method)
            assertEquals("/api/v1/machines/desk/panes", it.path)
            assertEquals(
                Json.parseToJsonElement("""{"cwd":"/Users/me/proj/src","workspace_id":"w1"}"""),
                Json.parseToJsonElement(it.body.readUtf8()),
            )
        }

        // Without workspace_id: still omits new_space so nodes advertising only pane_cwd work.
        server.enqueue(MockResponse().setBody("""{"pane":"w1:p10","terminal":"pane:w1:p10","tab_id":"w1:t4"}"""))
        panes.openInFolder("desk", "/Users/me/proj")
        server.takeRequest().let {
            assertEquals(
                Json.parseToJsonElement("""{"cwd":"/Users/me/proj"}"""),
                Json.parseToJsonElement(it.body.readUtf8()),
            )
        }

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"update node","code":"node_outdated"}"""))
        val outdated = runCatching { panes.openInFolder("desk", "/Users/me/proj") }.exceptionOrNull() as HubFailure
        assertEquals(409, outdated.status)
        assertEquals("node_outdated", outdated.code)
    }

    @Test fun openHomeShellPostsHomeAndReuseAndMapsOutdatedAndForbidden() = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val panes = HttpTerminalPanes(
                available = flowOf(true),
                homeSpaceAvailable = flowOf(true),
                writable = { true },
                paneHomeSpace = { true },
            ) { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }
            assertTrue(panes.supportsHomeSpace("desk"))

            // 1. reuse = true (default) with secondary hub namespace stripped
            server.enqueue(MockResponse().setBody("""{"pane":"w9:p1","terminal":"pane:w9:p1","tab_id":"w9:t1"}"""))
            val reused = panes.openHomeShell("desk~g01234567", reuse = true)
            assertEquals(NewPaneTab("w9:p1", "pane:w9:p1", "w9:t1"), reused)
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk/panes", it.path)
                val json = Json.parseToJsonElement(it.body.readUtf8())
                assertEquals(Json.parseToJsonElement("""{"home":true,"reuse":true}"""), json)
            }

            // 2. reuse = false ("+" new terminal)
            server.enqueue(MockResponse().setBody("""{"pane":"w9:p2","terminal":"pane:w9:p2","tab_id":"w9:t2"}"""))
            val created = panes.openHomeShell("desk", reuse = false)
            assertEquals("pane:w9:p2", created.terminal)
            server.takeRequest().let {
                assertEquals("POST", it.method)
                assertEquals("/api/v1/machines/desk/panes", it.path)
                assertEquals(Json.parseToJsonElement("""{"home":true,"reuse":false}"""), Json.parseToJsonElement(it.body.readUtf8()))
            }

            // 3. 409 node_outdated maps cleanly to HomeShellFailureKind.NodeOutdated
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"node too old","code":"node_outdated"}"""))
            val outdatedErr = runCatching { panes.openHomeShell("desk", reuse = true) }.exceptionOrNull() as HubFailure
            assertEquals(409, outdatedErr.status)
            assertEquals("node_outdated", outdatedErr.code)
            assertEquals(HomeShellFailureKind.NodeOutdated, HomeShellFailureKind.from(outdatedErr))

            // 4. 403 maps to HomeShellFailureKind.Forbidden
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"full device required","code":"read_only"}"""))
            val forbiddenErr = runCatching { panes.openHomeShell("desk", reuse = true) }.exceptionOrNull() as HubFailure
            assertEquals(403, forbiddenErr.status)
            assertEquals(HomeShellFailureKind.Forbidden, HomeShellFailureKind.from(forbiddenErr))
        }
    }
}
