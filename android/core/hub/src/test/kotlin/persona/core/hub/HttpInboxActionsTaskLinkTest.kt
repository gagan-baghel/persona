package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.InboxCreateTaskRequest
import persona.core.contracts.api.InboxEntityBindingRequest
import persona.core.contracts.api.InboxPersonalTodoRequest
import persona.core.contracts.api.InboxTaskLinkRequest
import persona.core.contracts.api.RequestManager
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpInboxActionsTaskLinkTest {
    private fun transportFor(server: MockWebServer, hubId: String = "hub-test"): HttpInboxActionsTransport {
        val hubHttp = HubHttpClient(
            fingerprint = null,
            version = "test",
            localAddressPolicy = LocalAddressPolicy { true },
            hubId = hubId,
        )
        return HttpInboxActionsTransport(
            client = hubHttp.client,
            endpoint = { server.url("/") },
            token = "dev-token",
            isCurrent = { true },
        )
    }

    @Test fun taskInboxGovernanceRoutesEncodeSegmentsAndIsolateManagers() = runBlocking {
        try {
            AssistantManagerChoice.choose("hub-test", "mgr-secondary", "assistant")
            MockWebServer().use { server ->
                val transport = transportFor(server, hubId = "hub-test")
                repeat(5) { server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}""")) }

                withContext(RequestManager("mgr-outer")) {
                    // Default manager (manager == null): MUST NOT send X-Persona-Manager or ?manager=.
                    transport.confirmInboxTaskLink("task/1", "lark:c 1", manager = null)
                    val confirmReq = server.takeRequest()
                    assertEquals("POST", confirmReq.method)
                    assertEquals("/api/v1/tasks/task%2F1/inbox-items/lark:c%201/confirm", confirmReq.path)
                    assertNull(confirmReq.getHeader(ManagerHeader))
                    assertNull(confirmReq.requestUrl?.queryParameter(ManagerQuery))

                    // Explicit manager: MUST send X-Persona-Manager and NO ?manager=.
                    transport.unlinkInboxTaskLink("task-2", "mail:a/b", manager = "mgr-work")
                    val unlinkReq = server.takeRequest()
                    assertEquals("DELETE", unlinkReq.method)
                    assertEquals("/api/v1/tasks/task-2/inbox-items/mail:a%2Fb", unlinkReq.path)
                    assertEquals("mgr-work", unlinkReq.getHeader(ManagerHeader))
                    assertNull(unlinkReq.requestUrl?.queryParameter(ManagerQuery))

                    transport.rebindInboxTaskLink("task-1", "item-1", "task-9", manager = "mgr-work")
                    val rebindReq = server.takeRequest()
                    assertEquals("POST", rebindReq.method)
                    assertEquals("/api/v1/tasks/task-1/inbox-items/item-1/rebind", rebindReq.path)
                    assertEquals("""{"to_task_id":"task-9"}""", rebindReq.body.readUtf8())
                    assertEquals("mgr-work", rebindReq.getHeader(ManagerHeader))
                    assertNull(rebindReq.requestUrl?.queryParameter(ManagerQuery))

                    transport.deleteExternalBinding("bind/42", manager = null)
                    val deleteBindingReq = server.takeRequest()
                    assertEquals("DELETE", deleteBindingReq.method)
                    assertEquals("/api/v1/assistant/external-source-bindings/bind%2F42", deleteBindingReq.path)
                    assertNull(deleteBindingReq.getHeader(ManagerHeader))
                    assertNull(deleteBindingReq.requestUrl?.queryParameter(ManagerQuery))

                    transport.deleteExternalBinding("bind-99", manager = "mgr-work")
                    val deleteBindingWorkReq = server.takeRequest()
                    assertEquals("DELETE", deleteBindingWorkReq.method)
                    assertEquals("/api/v1/assistant/external-source-bindings/bind-99", deleteBindingWorkReq.path)
                    assertEquals("mgr-work", deleteBindingWorkReq.getHeader(ManagerHeader))
                }
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test fun preserves401PairingExpiredAndTaskLinkRefusalCodesAndViewerRole() = runBlocking {
        MockWebServer().use { server ->
            val transport = transportFor(server)

            // 401 with structured JSON error code MUST remain PairingExpired.
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized","error":"token revoked"}"""))
            try {
                transport.confirmInboxTaskLink("t1", "i1")
                fail("Expected PairingExpired")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
                assertEquals(401, err.status)
            }

            // 404/409 refusal codes and server messages remain verbatim.
            val refusals = listOf(
                Triple(404, "task_not_found", "Task was deleted"),
                Triple(404, "inbox_item_not_found", "Inbox item missing"),
                Triple(409, "inbox_item_changed", "Item link state changed"),
                Triple(409, "tasks_contracts_unavailable", "Tasks kernel disabled"),
            )
            for ((status, code, msg) in refusals) {
                server.enqueue(MockResponse().setResponseCode(status).setBody("""{"code":"$code","error":"$msg"}"""))
                try {
                    transport.unlinkInboxTaskLink("t1", "i1")
                    fail("Expected HubFailure for $code")
                } catch (err: HubFailure) {
                    assertEquals(status, err.status)
                    assertEquals(code, err.code)
                    assertEquals(msg, err.message)
                }
            }

            // viewerRole probes /api/v1/auth/tokens across all real Go hub role shapes:
            // 1. full device token + master token ("")
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"current":"dev-1","tokens":[{"id":"dev-1","role":"full"}]}"""))
            assertEquals("full", transport.viewerRole())

            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"current":"","tokens":[]}"""))
            assertEquals("full", transport.viewerRole())

            // 2. answer-only credential returns HTTP 403 WITHOUT a `code` field (server/internal/hub/http.go:328-336).
            // Must resolve to "answer" (fail-closed) and NEVER throw PairingExpired!
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"this device can only read and answer"}"""))
            assertEquals("answer", transport.viewerRole())

            // 3. readonly credentials return coded 403 (`readonly_forbidden` / `readonly_sessions_disabled`).
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"code":"readonly_forbidden","error":"read-only"}"""))
            assertEquals("readonly", transport.viewerRole())

            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"code":"readonly_sessions_disabled","error":"disabled"}"""))
            assertEquals("readonly", transport.viewerRole())

            // 4. scoped / other coded 403 resolves to "restricted" (distinct from readonly, still fail-closed).
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"code":"permission_denied","error":"scope missing"}"""))
            assertEquals("restricted", transport.viewerRole())

            // 5. transient 503 returns null (eligible for bounded retry).
            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"temporarily unavailable"}"""))
            assertNull(transport.viewerRole())

            // 6. real HTTP 401 MUST propagate PairingExpired unconditionally.
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized"}"""))
            try {
                transport.viewerRole()
                fail("Expected PairingExpired from viewerRole 401")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
                assertEquals(401, err.status)
            }
        }
    }

    @Test fun rejectsInvalidPathSegments() = runBlocking {
        MockWebServer().use { server ->
            val transport = transportFor(server)
            for (bad in listOf("", "  ", ".", "..", "a\nb", "a\u007Fb")) {
                try {
                    transport.confirmInboxTaskLink(bad, "item-1")
                    fail("Expected IllegalArgumentException for '$bad'")
                } catch (_: IllegalArgumentException) {
                }
            }
        }
    }

    @Test fun inboxTaskWorkflowEndpointsMatchServerContractAndIsolateManagers() = runBlocking {
        try {
            AssistantManagerChoice.choose("hub-test", "mgr-secondary", "assistant")
            MockWebServer().use { server ->
                val transport = transportFor(server, hubId = "hub-test")
                server.enqueue(
                    MockResponse().setResponseCode(200).setBody(
                        """{"tasks":[{"id":"t-1","title":"Ship v2","phase":"working"},{"id":"t-2","title":"Review docs","phase":"needs_you"}]}""",
                    ),
                )
                server.enqueue(MockResponse().setResponseCode(201).setBody("""{"binding":{"id":"b-1"},"link":{"id":"l-1"}}"""))
                server.enqueue(MockResponse().setResponseCode(200).setBody("""{"links":[{"id":"l-2"}]}"""))
                server.enqueue(
                    MockResponse().setResponseCode(201).setBody(
                        """{"task":{"id":"todo_new1","title":"Prepare release"},"links":[]}""",
                    ),
                )
                server.enqueue(
                    MockResponse().setResponseCode(200).setBody(
                        """{"changed":[],"todos":[{"item":{"id":"item-1"},"todo":{"id":"pt_1","title":"Call vendor"}}]}""",
                    ),
                )
                server.enqueue(
                    MockResponse().setResponseCode(200).setBody(
                        """{"items":[{"id":"pt_1","section":"Errands"},{"id":"pt_2","section":"Work"},{"id":"pt_3","section":"Errands"}]}""",
                    ),
                )

                withContext(RequestManager("mgr-outer")) {
                    val active = transport.listActiveTasks(manager = "mgr-work", limit = 50)
                    assertEquals(2, active.size)
                    assertEquals("t-1", active[0].id)
                    assertEquals("Ship v2", active[0].title)
                    assertEquals("working", active[0].phase)
                    val listReq = server.takeRequest()
                    assertEquals("GET", listReq.method)
                    assertEquals("/api/v1/tasks?filter=active&limit=50", listReq.path)
                    assertEquals("mgr-work", listReq.getHeader(ManagerHeader))
                    assertNull(listReq.requestUrl?.queryParameter(ManagerQuery))

                    val ref = ExternalRef(
                        provider = "github",
                        container = ExternalNode("repository", "org/repo"),
                        item = ExternalNode("pull_request", "42"),
                    )
                    transport.bindInboxEntityToTask(
                        taskId = "t-1",
                        request = InboxEntityBindingRequest(externalRef = ref, label = "PR #42", detail = "org/repo"),
                        manager = null,
                    )
                    val bindReq = server.takeRequest()
                    assertEquals("POST", bindReq.method)
                    assertEquals("/api/v1/tasks/t-1/inbox-entity-binding", bindReq.path)
                    assertEquals(
                        """{"external_ref":{"provider":"github","container":{"kind":"repository","id":"org/repo"},"item":{"kind":"pull_request","id":"42"}},"label":"PR #42","detail":"org/repo"}""",
                        bindReq.body.readUtf8(),
                    )
                    assertNull(bindReq.getHeader(ManagerHeader))

                    transport.linkInboxItemToTask(
                        taskId = "t-1",
                        request = InboxTaskLinkRequest(itemId = "item-1", version = "v3", markDone = true, forwardOnce = true),
                        manager = "mgr-work",
                    )
                    val linkReq = server.takeRequest()
                    assertEquals("POST", linkReq.method)
                    assertEquals("/api/v1/tasks/t-1/inbox-items", linkReq.path)
                    assertEquals(
                        """{"items":[{"id":"item-1","version":"v3"}],"mark_done":true,"forward_once":true}""",
                        linkReq.body.readUtf8(),
                    )
                    assertEquals("mgr-work", linkReq.getHeader(ManagerHeader))

                    val created = transport.createTaskFromInbox(
                        request = InboxCreateTaskRequest(
                            itemId = "item-1",
                            version = "v3",
                            title = "Prepare release",
                            notes = "From inbox summary",
                            markDone = true,
                            bindEntity = ref,
                        ),
                        manager = "mgr-work",
                    )
                    assertEquals("todo_new1", created.id)
                    assertEquals("Prepare release", created.title)
                    val createReq = server.takeRequest()
                    assertEquals("POST", createReq.method)
                    assertEquals("/api/v1/tasks/from-inbox", createReq.path)
                    assertEquals(
                        """{"items":[{"id":"item-1","version":"v3"}],"title":"Prepare release","notes":"From inbox summary","mark_done":true,"bind_entity":{"provider":"github","container":{"kind":"repository","id":"org/repo"},"item":{"kind":"pull_request","id":"42"}}}""",
                        createReq.body.readUtf8(),
                    )
                    assertEquals("mgr-work", createReq.getHeader(ManagerHeader))

                    val todo = transport.createPersonalTodoFromInbox(
                        request = InboxPersonalTodoRequest(
                            itemId = "item-1",
                            version = "v3",
                            title = "Call vendor",
                            dueDate = "2026-12-14",
                            section = "Errands",
                        ),
                        manager = null,
                    )
                    assertEquals("pt_1", todo?.todoId)
                    assertEquals("Call vendor", todo?.title)
                    val todoReq = server.takeRequest()
                    assertEquals("POST", todoReq.method)
                    assertEquals("/api/v1/inbox/todo", todoReq.path)
                    assertEquals(
                        """{"items":[{"id":"item-1","version":"v3","title":"Call vendor"}],"due_date":"2026-12-14","section":"Errands"}""",
                        todoReq.body.readUtf8(),
                    )
                    assertNull(todoReq.getHeader(ManagerHeader))

                    val sections = transport.listPersonalTodoSections(manager = "mgr-work")
                    assertEquals(listOf("Errands", "Work"), sections)
                    val secReq = server.takeRequest()
                    assertEquals("GET", secReq.method)
                    assertEquals("/api/v1/modules/personal-todos/items", secReq.path)
                    assertEquals("mgr-work", secReq.getHeader(ManagerHeader))
                }
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test fun listPersonalTodoSectionsDegradesGracefullyOnOlderHubsAndPropagates401() = runBlocking {
        MockWebServer().use { server ->
            val transport = transportFor(server)
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            assertEquals(emptyList<String>(), transport.listPersonalTodoSections())

            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"code":"unauthorized"}"""))
            try {
                transport.listPersonalTodoSections()
                fail("Expected PairingExpired on 401")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
                assertEquals(401, err.status)
            }
        }
    }
}
