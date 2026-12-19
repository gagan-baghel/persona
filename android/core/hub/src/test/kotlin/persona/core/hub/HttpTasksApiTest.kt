package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/** "Retry" and "Remove" on a task (#1396): the hub's routes, the todo it answers, and its refusal kept for the user. */
class HttpTasksApiTest {
    private fun api(server: MockWebServer, lookup: Boolean = false): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        // Use the 4-arg requestWithOptions constructor so the test double forwards
        // TasksRequestOptions.headers (e.g. X-Persona-Features from feed reads, #23057); the
        // legacy 3-arg bridge drops options and made the feed header assertions fail (#24404).
        return HttpTasksApi({ path, method, body, options ->
            val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
            val builder = Request.Builder().url(server.url(path)).method(method, rb)
            options.headers.forEach { (name, value) -> builder.header(name, value) }
            http.newCall(builder.build()).execute()
        }, kotlinx.coroutines.flow.MutableStateFlow(if (lookup) setOf("sessions_lookup") else emptySet()))
    }

    @Test fun lnModeAndInterceptsUseThePushRoutesAndSkipMalformedRows() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"enabled":true}"""))
            server.enqueue(MockResponse().setBody("""{"intercepts":[
                {"at":"2026-11-14T01:00:00.123456789Z","level":"P1","reason":"ln_p1_held","title":"One","future":true},
                {"at":17,"level":"P2","reason":"ln_p2_silent"},
                {"at":"2026-11-14T02:00:00Z","level":"P2","reason":"ln_p2_silent","body":"Two"}
            ]}"""))
            val api = api(server)
            assertEquals(true, api.lnMode().enabled)
            val rows = api.pushIntercepts().intercepts
            assertEquals(listOf("One", "Two"), rows.map { it.title ?: it.body })
            assertEquals("/api/v1/push/ln-mode", server.takeRequest().path)
            assertEquals("/api/v1/push/intercepts", server.takeRequest().path)
            assertEquals("2026-11-14T01:00:00.123456789Z", rows.first().at)
        }
    }
    @Test fun boundAgentLookupEscapesExactIdentityAndRejectsAnUnrelatedRow() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"sessions":[{"machine_id":"box","session_id":"original/1","state":"working"}]}"""))
            val api = api(server, lookup = true)
            val key = persona.core.contracts.SessionKey("box", "original/1")
            assertEquals(key, api.taskAgent(key)?.key)
            val request = server.takeRequest()
            assertEquals("original/1", request.requestUrl?.queryParameter("session_id"))
            assertEquals("box", request.requestUrl?.queryParameter("machine_id"))
            assertEquals("0", request.requestUrl?.queryParameter("summary"))
            server.enqueue(MockResponse().setBody("""{"sessions":[{"machine_id":"box","session_id":"other"}]}"""))
            assertNull(api.taskAgent(key))
        }
    }

    @Test fun anOlderHubUsesTheDurableBindingWithoutAnUnboundedListRequest() = runBlocking {
        MockWebServer().use { server ->
            assertNull(api(server).taskAgent(persona.core.contracts.SessionKey("box", "original")))
            assertEquals(0, server.requestCount)
        }
    }

    @Test fun compactHandoffPreviewAndConfirmationKeepTheSameOperationAndReadRefusedReceipt() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            server.enqueue(MockResponse().setBody("""{"handoffs":[{"id":"saved","summary":"Prior handoff"}]}"""))
            assertEquals("saved", api.todoHandoffs("todo/one").single().id)
            assertEquals("/api/v1/tasks/todo%2Fone/handoffs", server.takeRequest().path)
            val rerun = persona.core.contracts.api.TodoHandoffRequest("same-operation", tier = "review", rerun = true)
            server.enqueue(MockResponse().setBody("""{"handoff":{"id":"preview","summary":"Check the notes"}}"""))
            assertEquals("Check the notes", api.requestTodoHandoff("todo/one", rerun.copy(preview = true)).summary)
            val preview = server.takeRequest()
            assertEquals("POST", preview.method)
            assertEquals("/api/v1/tasks/todo%2Fone/handoffs", preview.path)
            assertEquals("""{"operation_id":"same-operation","tier":"review","rerun":true,"preview":true}""", preview.body.readUtf8())
            server.enqueue(MockResponse().setResponseCode(409).setBody(
                """{"error":"Refused","handoff":{"id":"saved","delivery_status":"rejected","delivery_error":"Computer offline"}}""",
            ))
            val refused = api.requestTodoHandoff("todo/one", rerun)
            assertEquals(persona.core.contracts.api.HandoffDeliveryStatus.Rejected, refused.deliveryStatus)
            assertEquals("Computer offline", refused.deliveryError)
            assertEquals("""{"operation_id":"same-operation","tier":"review","rerun":true}""", server.takeRequest().body.readUtf8())
        }
    }

    @Test fun aDecisionIsAnsweredThroughTheAcceptRouteWithItsOptionOrResponse() = runBlocking {
        MockWebServer().use { server ->
            val askedAt = "2026-11-01T09:00:00.123Z"
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).answerTask("todo/one", askedAt, persona.core.contracts.api.AskAnswer.Option("Ship it"))
            val option = server.takeRequest()
            assertEquals("POST", option.method)
            assertEquals("/api/v1/tasks/todo%2Fone/accept", option.path)
            assertEquals("""{"asked_at":"$askedAt","option":"Ship it"}""", option.body.readUtf8())
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).answerTask("todo/one", askedAt, persona.core.contracts.api.AskAnswer.Response("explain_first"))
            assertEquals("""{"asked_at":"$askedAt","response":"explain_first"}""", server.takeRequest().body.readUtf8())
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"Already handled"}"""))
            try { api(server).answerTask("todo/one", askedAt, persona.core.contracts.api.AskAnswer.Option("Ship it")); fail("a stale answer was not refused") }
            catch (error: HubFailure) { assertEquals(409, error.status) }
        }
    }

    @Test fun acceptanceCarriesTheCapturedRoundAndRetainsAStaleRefusal() = runBlocking {
        MockWebServer().use { server ->
            val askedAt = "2026-11-01T09:00:00.123Z"
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).acceptTask("todo/one", askedAt)
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals("/api/v1/tasks/todo%2Fone/accept", request.path)
            assertEquals("""{"asked_at":"$askedAt"}""", request.body.readUtf8())
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"Already handled"}"""))
            try { api(server).acceptTask("todo/one", askedAt); fail("stale acceptance was not refused") }
            catch (error: HubFailure) { assertEquals(409, error.status) }
        }
    }

    @Test fun laterHandlingEscapesTheExactQuestion() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).markLaterHandled("question/one")
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals("/api/v1/later/question%2Fone/handled", request.path)
            assertEquals("{}", request.body.readUtf8())
        }
    }

    /** #4929: Always and Not now name the suggestion as one escaped segment; what Always made comes back, a stale one is 404. */
    @Test fun aSuggestedRuleIsAnsweredOnItsTwoRoutes() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody(
                """{"ok":true,"kind":"standing_authorization","creates":"standing_authorization","authorization":{"id":"a1"},"revision":2}"""))
            val made = api(server).ruleAlways("rs_merge/one")
            val always = server.takeRequest()
            assertEquals("POST", always.method)
            assertEquals("/api/v1/assistant/rule-suggestions/rs_merge%2Fone/always", always.path)
            assertEquals("{}", always.body.readUtf8())
            assertEquals("standing_authorization", made.creates)
            assertEquals("standing_authorization", made.kind)
            server.enqueue(MockResponse().setBody("""{"ok":true,"kind":"delegate","creates":"","setting":"agents.delegate"}"""))
            val delegate = api(server).ruleAlways("rs_delegate")
            assertEquals("", delegate.creates)
            assertEquals("agents.delegate", delegate.setting)
            server.takeRequest()
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).ruleNotNow("rs_merge/one")
            val notNow = server.takeRequest()
            assertEquals("POST", notNow.method)
            assertEquals("/api/v1/assistant/rule-suggestions/rs_merge%2Fone/not-now", notNow.path)
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"This suggestion is no longer available."}"""))
            try { api(server).ruleAlways("rs_merge/one"); fail("a stale suggestion was not refused") }
            catch (error: HubFailure) { assertEquals(404, error.status) }
        }
    }

    @Test fun seenAndUndoUseTheExactTodoRouteAndAnswer() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/one","title":"Release notes","seen_at":"2026-11-05T09:31:00Z"}}"""))
            val seen = api(server).setTodoSeen("todo/one", true)
            val put = server.takeRequest()
            assertEquals("PUT", put.method)
            assertEquals("/api/v1/todos/todo%2Fone/seen", put.path)
            assertEquals("2026-11-05T09:31:00Z", seen.seenAt)
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/one","title":"Release notes"}}"""))
            val unseen = api(server).setTodoSeen("todo/one", false)
            val delete = server.takeRequest()
            assertEquals("DELETE", delete.method)
            assertEquals("/api/v1/todos/todo%2Fone/seen", delete.path)
            assertNull(unseen.seenAt)
        }
    }

    @Test fun retryPostsAndAnswersTheReopenedTodo() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo_1","title":"设置页按钮对齐","origin":"c","plan_id":"p","agents":[]}}"""))
            val todo = api(server).retryTask("todo_1")
            val req = server.takeRequest()
            assertEquals("POST", (req.method).zhAny())
            assertEquals("/api/v1/tasks/todo_1/retry", (req.path).zhAny())
            assertEquals("todo_1", (todo.id).zhAny())
            assertNull(todo.doneAt)
            assertNull(todo.startError)
        }
    }

    @Test fun retriesKeepTheEmptyBodyAndLauncherRetrySendsOnlyItsEscapedChoice() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            val id = "todo/start #1"
            val path = "/api/v1/tasks/todo%2Fstart%20%231/retry"
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/start #1","title":"Reopened","reopened_at":"2026-11-20T10:00:00Z"}}"""))
            val ordinary = api.retryTask(id)
            val plain = server.takeRequest()
            assertEquals("POST", plain.method)
            assertEquals(path, plain.path)
            assertEquals("{}", plain.body.readUtf8())
            assertEquals(id, ordinary.id)
            assertEquals("2026-11-20T10:00:00Z", ordinary.reopenedAt)

            val launcher = "codex \"review\"\nnext\\model"
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/start #1","title":"Reopened with another launcher"}}"""))
            val retried = api.retryTaskOnLauncher(id, launcher)
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals(path, request.path)
            // Exact bytes also rule out an extra model field.
            assertEquals("""{"launcher":"codex \"review\"\nnext\\model"}""", request.body.readUtf8())
            assertEquals("Reopened with another launcher", retried.title)
            assertEquals(2, server.requestCount)
        }
    }

    @Test fun taskStartAnswerUsesOnlySlowLaneAndRestoresItsListedManager() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        val id = "todo/start #1"
        try {
            choice.noteItem(listOf("todos", id), "assistant-two")
            MockWebServer().use { server ->
                val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
                val slow = mutableListOf<String>()
                val api = HttpTasksApi({ _, _, _ -> error("a task start answer must use slowRequest") }, null, { path, method, body ->
                    slow += path
                    val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
                    http.newCall(Request.Builder().url(server.url(path)).method(method, rb).build()).execute()
                })
                val answer = "Retry \"yes\"\nnow\\terminal"
                val path = "/api/v1/tasks/todo%2Fstart%20%231/start/answer"
                server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/start #1","title":"Started","reopened_at":"2026-11-20T10:01:00Z"}}"""))
                val answered = api.answerTaskStart(id, answer)
                val request = server.takeRequest()
                assertEquals("POST", request.method)
                assertEquals(path, request.path)
                assertEquals("""{"choice":"Retry \"yes\"\nnow\\terminal"}""", request.body.readUtf8())
                assertEquals(id, answered.id)
                assertEquals("Started", answered.title)
                assertEquals("2026-11-20T10:01:00Z", answered.reopenedAt)
                assertEquals("assistant-two", answered.manager)
                assertEquals(listOf(path), slow)

                server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"The start answer was refused","code":"start_answer_refused"}"""))
                val failure = runCatching { api.answerTaskStart(id, answer) }.exceptionOrNull() as HubFailure
                assertEquals(409, failure.status)
                assertEquals("start_answer_refused", failure.code)
                assertEquals("The start answer was refused", failure.message)
                server.takeRequest()
                assertEquals(listOf(path, path), slow)
                assertEquals(2, server.requestCount)
            }
        } finally {
            choice.reset()
            choice.forgetItems()
        }
    }

    @Test fun anOfflineMachineIsSaidInTheHubsWords() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"「公司 Mac」现在离线，等它连上再重试"}"""))
            try {
                api(server).retryTask("todo_1")
                fail("a refused retry answered")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertTrue(e.message.orEmpty(), e.message.orEmpty().contains("现在离线"))
            }
        }
    }

    @Test fun aCardsReplyNamesTheCard() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"id":"example:1","done_by":"replied"}"""))
            api(server).inboxReply("example:1", "修好了", "feed_1")
            val req = server.takeRequest()
            assertEquals("POST", (req.method).zhAny())
            assertTrue(req.path.orEmpty(), req.path.orEmpty().endsWith("/reply"))
            assertEquals("""{"text":"修好了","card":"feed_1"}""", (req.body.readUtf8()).zhAny())
        }
    }

    @Test fun dismissAndUndoCarryExactDraftAndTokenWithCapturedManager() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        choice.choose(null, "assistant-one", "assistant")
        choice.noteItem(listOf("assistant", "conversations", "conversation-one"), "assistant-one")
        try {
            MockWebServer().use { server ->
                val api = api(server)
                val original = "  Original draft\nNo edits  "
                val body = kotlinx.serialization.json.buildJsonObject { put("draft", kotlinx.serialization.json.JsonPrimitive(original)) }
                val item = persona.core.contracts.FeedItem("card/one", "conversation-one", kind = "message", ref = "inbox-one", body = body)
                val json = persona.core.contracts.JsonCodec.encodeToString(persona.core.contracts.FeedItem.serializer(), item)
                server.enqueue(MockResponse().setBody("{\"items\":[$json]}"))
                api.feed("conversation-one", null); server.takeRequest()
                choice.pick("assistant-two")
                val dismissed = item.copy(body = kotlinx.serialization.json.JsonObject(body + mapOf(
                    "dismissed_at" to kotlinx.serialization.json.JsonPrimitive("2026-11-11T10:00:00Z"),
                    "dismissal_id" to kotlinx.serialization.json.JsonPrimitive("receipt-one"))))
                val dismissedJson = persona.core.contracts.JsonCodec.encodeToString(persona.core.contracts.FeedItem.serializer(), dismissed)
                server.enqueue(MockResponse().setBody("{\"item\":$dismissedJson,\"dismissal_id\":\"receipt-one\"}"))
                val receipt = api.dismissMessage(item.id, original)
                assertEquals(dismissed, receipt.item)
                assertEquals("receipt-one", receipt.dismissalId)
                val request = server.takeRequest()
                assertEquals("POST", request.method)
                assertEquals("/api/v1/assistant/feed/card%2Fone/dismiss", request.requestUrl?.encodedPath)
                assertEquals("assistant-one", request.requestUrl?.queryParameter("manager"))
                assertEquals(kotlinx.serialization.json.buildJsonObject { put("draft", kotlinx.serialization.json.JsonPrimitive(original)) }.toString(), request.body.readUtf8())
                server.enqueue(MockResponse().setBody("{\"item\":$json}"))
                assertEquals(item, api.undoDismissMessage(item.id, receipt.dismissalId))
                val undo = server.takeRequest()
                assertEquals("POST", undo.method)
                assertEquals("/api/v1/assistant/feed/card%2Fone/undo-dismiss", undo.requestUrl?.encodedPath)
                assertEquals("assistant-one", undo.requestUrl?.queryParameter("manager"))
                assertEquals("{\"dismissal_id\":\"receipt-one\"}", undo.body.readUtf8())
            }
        } finally { choice.reset(); choice.forgetItems() }
    }

    @Test fun websocketOnlyDraftsPinExplicitAndBuiltInOwnersAcrossSelectionChanges() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        try {
            for (owner in listOf(null, "assistant-one")) MockWebServer().use { server ->
                choice.choose(null, "unrelated-assistant", "assistant")
                val api = api(server)
                val managerField = owner?.let { ",\"manager\":\"$it\"" }.orEmpty()
                val rawItem = """{"id":"live-card","conversation":"live-conversation","kind":"message","ref":"source","body":{"draft":"Live original"}}"""
                val event = persona.core.contracts.ServerEvent.decode("""{"type":"assistant_feed","conversation":"live-conversation"$managerField,"item":$rawItem}""")
                    as persona.core.contracts.AssistantFeedEvent
                assertEquals(owner, event.manager)
                api.noteFeedOwner(event.item, event.manager)
                choice.pick("another-assistant")
                server.enqueue(MockResponse().setBody("""{"item":$rawItem,"dismissal_id":"receipt-live"}"""))
                val receipt = api.dismissMessage("live-card", "Live original")
                assertEquals(persona.core.contracts.pushManager(owner), server.takeRequest().requestUrl?.queryParameter("manager"))
                choice.pick("yet-another-assistant")
                server.enqueue(MockResponse().setBody("""{"item":$rawItem}"""))
                api.undoDismissMessage("live-card", receipt.dismissalId)
                assertEquals(persona.core.contracts.pushManager(owner), server.takeRequest().requestUrl?.queryParameter("manager"))
                assertEquals(2, server.requestCount)
            }
        } finally { choice.reset(); choice.forgetItems() }
    }

    @Test fun paginatedFeedUsesOpaqueContinuationAndPinsBothDefaultAndExplicitOwners() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        try {
            for (owner in listOf(null, "assistant-one")) MockWebServer().use { server ->
                choice.choose(null, "shown-assistant", "assistant")
                val api = api(server)
                api.noteFeedOwner(persona.core.contracts.FeedItem("live", "conversation/one"), owner)
                val reader = api.feedPages("conversation/one")
                choice.pick("another-assistant")
                val since = "2026-11-11T08:00:00+09:00"
                val cursor = "opaque /+?&="
                server.enqueue(MockResponse().setBody("""{"items":[],"next_cursor":"$cursor"}"""))
                assertEquals(cursor, reader.read(since, null).nextCursor)
                val first = server.takeRequest()
                assertEquals("GET", first.method)
                assertEquals("/api/v1/assistant/conversations/conversation%2Fone/feed", first.requestUrl?.encodedPath)
                assertEquals("1", first.requestUrl?.queryParameter("paginate"))
                assertEquals(since, first.requestUrl?.queryParameter("since"))
                assertNull(first.requestUrl?.queryParameter("cursor"))
                assertNull(first.requestUrl?.queryParameter("snapshot"))
                assertEquals(persona.core.contracts.pushManager(owner), first.requestUrl?.queryParameter("manager"))
                // The app clips the feed itself, so it declares it and a cold read stays a full one (#23048).
                assertEquals(FeedFullFeature, first.getHeader("X-Persona-Features"))
                choice.choose(null, "third-assistant", "different-default")
                server.enqueue(MockResponse().setBody("""{"items":[],"next_cursor":""}"""))
                assertEquals("", reader.read(since, cursor).nextCursor)
                val next = server.takeRequest()
                assertEquals(cursor, next.requestUrl?.queryParameter("cursor"))
                assertEquals("0", next.requestUrl?.queryParameter("snapshot"))
                assertNull(next.requestUrl?.queryParameter("since"))
                assertNull(next.requestUrl?.queryParameter("paginate"))
                assertEquals(persona.core.contracts.pushManager(owner), next.requestUrl?.queryParameter("manager"))
                assertEquals(FeedFullFeature, next.getHeader("X-Persona-Features"))
            }
        } finally { choice.reset(); choice.forgetItems() }
    }

    @Test fun olderFeedResponsesRetainMissingCursorAndInvalidContinuationKeepsItsError() = runBlocking {
        MockWebServer().use { server ->
            val reader = api(server).feedPages("conversation")
            server.enqueue(MockResponse().setBody("""{"items":[]}"""))
            assertNull(reader.read(null, null).nextCursor)
            server.takeRequest()
            server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"Invalid cursor"}"""))
            try { reader.read("original-since", "invalid/cursor"); fail("invalid continuation was not refused") }
            catch (error: HubFailure) { assertEquals(400, error.status) }
            val request = server.takeRequest()
            assertEquals("invalid/cursor", request.requestUrl?.queryParameter("cursor"))
            assertNull(request.requestUrl?.queryParameter("since"))
        }
    }

    @Test fun draftDismissalAndUndoKeepConflictAndMissingErrors() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            for (status in listOf(409, 404)) {
                server.enqueue(MockResponse().setResponseCode(status).setBody("{\"error\":\"Draft unavailable\"}"))
                try { api.dismissMessage("card", "Original draft"); fail("dismissal was not refused") }
                catch (error: HubFailure) { assertEquals(status, error.status) }
                server.takeRequest()
                server.enqueue(MockResponse().setResponseCode(status).setBody("{\"error\":\"Draft unavailable\"}"))
                try { api.undoDismissMessage("card", "receipt"); fail("undo was not refused") }
                catch (error: HubFailure) { assertEquals(status, error.status) }
                server.takeRequest()
            }
        }
    }

    @Test fun aProjectGoesOnAndOffATodoByItsEscapedName() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true,"linked":2}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).linkTodoSpace("todo_1", "mac", "web/app")
            val put = server.takeRequest()
            assertEquals("PUT", (put.method).zhAny())
            assertEquals("/api/v1/tasks/todo_1/spaces/mac/web%2Fapp", (put.path).zhAny())
            api(server).unlinkTodoSpace("todo_1", "mac", "web/app")
            val delete = server.takeRequest()
            assertEquals("DELETE", (delete.method).zhAny())
            assertEquals("/api/v1/tasks/todo_1/spaces/mac/web%2Fapp", (delete.path).zhAny())
        }
    }

    @Test fun aSpaceLinkRetriesTheLegacyTodosRouteOnAnOlderHub() = runBlocking {
        MockWebServer().use { server ->
            // The Core /tasks twin is absent on an N-1 hub (404), so the client retries /todos once.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true,"linked":1}"""))
            api(server).linkTodoSpace("todo_1", "mac", "web/app")
            assertEquals("/api/v1/tasks/todo_1/spaces/mac/web%2Fapp", server.takeRequest().path)
            assertEquals("/api/v1/todos/todo_1/spaces/mac/web%2Fapp", server.takeRequest().path)

            // A real refusal on the registered /tasks twin (403 policy) must not re-execute on /todos.
            server.enqueue(
                MockResponse().setResponseCode(403).setBody(
                    """{"error":"forbidden","code":"forbidden","retryable":false}""",
                ),
            )
            try {
                api(server).unlinkTodoSpace("todo_1", "mac", "web/app")
                fail("a 403 policy refusal should propagate")
            } catch (failure: HubFailure) {
                assertEquals(403, failure.status)
            }
            val only = server.takeRequest()
            assertEquals("/api/v1/tasks/todo_1/spaces/mac/web%2Fapp", only.path)
            // Two requests for the fallback link (tasks + todos), then exactly one for the refused unlink.
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun startingAnEditedPlanSendsItsTasks() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"plan":{"id":"p","state":"started","tasks":[
                {"title":"Original","prompt":"Check the result","machine":"box","cwd":"/w/app",
                    "resolved":{"preset":"review","agent":"codex"},"dispatch":{"tier":"review","launcher":"default"}}
            ]}}"""))
            server.enqueue(MockResponse().setBody("""{"plan":{"id":"p","state":"started","tasks":[]}}"""))
            val task = api(server).startPlan("p", false).tasks.single()
            assertEquals("codex", task.resolved?.agent)
            assertEquals("review", task.resolved?.preset)
            assertEquals("default", task.dispatch?.launcher)
            assertEquals("""{"remember":false}""", (server.takeRequest().body.readUtf8()).zhAny())
            api(server).startPlan("p", true, listOf(task.copy(title = "Edited title")))
            assertEquals(
                """{"tasks":[{"title":"Edited title","prompt":"Check the result","machine":"box","cwd":"/w/app"}],"remember":true}""",
                server.takeRequest().body.readUtf8(),
            )
        }
    }

    @Test fun feedCarriesPlanAndDirectStartMetadataBeforeTheSessionsExist() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"items":[
                {"id":"f-plan","kind":"plan","ref":"p","body":{"plan":{"id":"p","state":"started","tasks":[
                    {"title":"Inspect the result","resolved":{"preset":"inspect","agent":"claude","channel":"launcher"}}
                ]}}},
                {"id":"f","kind":"task","ref":"todo","at":"2026-11-03T10:00:00Z","body":
                    {"preset":"review","preset_display_name":"Review","agent":"codex","runtime":"codex",
                     "launcher":"gateway"}}
            ]}"""))
            val items = api(server).feed("conversation", null).items
            val resolved = items[0].plan?.tasks?.single()?.resolved
            assertEquals("inspect", resolved?.preset)
            assertEquals("claude", resolved?.agent)

            val item = items[1]
            assertEquals("task", item.kind)
            assertEquals("todo", item.ref)
            assertEquals("2026-11-03T10:00:00Z", item.at)
            assertEquals("review", item.field("preset"))
            assertEquals("Review", item.field("preset_display_name"))
            assertEquals("codex", item.field("agent"))
            assertEquals("codex", item.field("runtime"))
            assertEquals("gateway", item.field("launcher"))
        }
    }

    @Test fun removeDeletesTheTodo() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).removeTask("todo_1")
            val req = server.takeRequest()
            assertEquals("DELETE", (req.method).zhAny())
            assertEquals("/api/v1/tasks/todo_1", (req.path).zhAny())
        }
    }

    // #2045: a moved to-do sends only the field it is due by; the hub clears the other.
    @Test fun movingADueDateSendsOnlyTheMomentOrTheDay() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"t1","title":"Book the flight","due_at":"2026-11-19T10:00:00Z"}}"""))
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"t1","title":"Book the flight","due_date":"2026-11-19"}}"""))
            val at = api(server).setTodoDue("t1", persona.core.contracts.TodoDue.At(java.time.Instant.parse("2026-11-19T10:00:00Z")))
            val atReq = server.takeRequest()
            assertEquals("PATCH", atReq.method)
            assertEquals("/api/v1/todos/t1", atReq.path)
            assertEquals("""{"due_at":"2026-11-19T10:00:00Z"}""", atReq.body.readUtf8())
            assertEquals("2026-11-19T10:00:00Z", at.dueAt)
            val day = api(server).setTodoDue("t1", persona.core.contracts.TodoDue.Day(java.time.LocalDate.parse("2026-11-19")))
            assertEquals("""{"due_date":"2026-11-19"}""", server.takeRequest().body.readUtf8())
            assertEquals("2026-11-19", day.dueDate)
            assertNull(day.dueAt)
        }
    }

    // #4200: a to-do made on the calendar is due where it was tapped, by the moment or the day; without one, neither is sent.
    @Test fun aNewTodoCarriesTheDueDateItWasMadeWith() = runBlocking {
        MockWebServer().use { server ->
            repeat(3) { server.enqueue(MockResponse().setBody("""{"todo":{"id":"t$it","title":"Call the bank"}}""")) }
            api(server).createTodo("Call the bank", due = persona.core.contracts.TodoDue.At(java.time.Instant.parse("2026-11-19T06:30:00Z")))
            val atReq = server.takeRequest()
            assertEquals("POST", atReq.method)
            assertEquals("/api/v1/todos", atReq.path)
            assertEquals("""{"title":"Call the bank","notes":"","due_at":"2026-11-19T06:30:00Z"}""", atReq.body.readUtf8())
            api(server).createTodo("Call the bank", due = persona.core.contracts.TodoDue.Day(java.time.LocalDate.parse("2026-11-19")))
            assertEquals("""{"title":"Call the bank","notes":"","due_date":"2026-11-19"}""", server.takeRequest().body.readUtf8())
            api(server).createTodo("Call the bank")
            assertEquals("""{"title":"Call the bank","notes":""}""", server.takeRequest().body.readUtf8())
        }
    }

    @Test fun directCompletionOnlyPatchesDoneAndDecodesTheUserCompletionReceipt() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo/one","title":"Review the sample release","done_at":"2026-11-04T10:00:00Z"}}"""))
            val completed = api(server).patchTodo("todo/one", done = true)
            val request = server.takeRequest()
            assertEquals("PATCH", request.method)
            assertEquals("/api/v1/todos/todo%2Fone", request.path)
            assertEquals("""{"done":true}""", request.body.readUtf8())
            assertEquals("todo/one", completed.id)
            assertTrue(completed.isDone)
            assertNull(completed.doneBy)
            assertNull(completed.doneReason)
            assertNull(completed.ask)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun createPatchDeleteAndLinkTodo() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo_new","title":"测试待办","notes":"说明","agents":[]}}"""))
            val created = api(server).createTodo("测试待办", "说明")
            val createReq = server.takeRequest()
            assertEquals("POST", (createReq.method).zhAny())
            assertEquals("/api/v1/todos", (createReq.path).zhAny())
            assertEquals("todo_new", (created.id).zhAny())
            assertEquals("测试待办", (created.title).zhAny())
            assertEquals("说明", (created.notes).zhAny())

            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo_new","title":"新标题","done_at":"2026-11-04T10:00:00Z","agents":[]}}"""))
            val patched = api(server).patchTodo("todo_new", title = "新标题", done = true)
            val patchReq = server.takeRequest()
            assertEquals("PATCH", (patchReq.method).zhAny())
            assertEquals("/api/v1/todos/todo_new", (patchReq.path).zhAny())
            assertEquals("新标题", (patched.title).zhAny())
            assertTrue(patched.isDone)

            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).linkTodoAgent("todo_new", "m1", "s1")
            val linkReq = server.takeRequest()
            assertEquals("PUT", (linkReq.method).zhAny())
            assertEquals("/api/v1/tasks/todo_new/agents/m1/s1", (linkReq.path).zhAny())

            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).unlinkTodoAgent("todo_new", "m1", "s1")
            val unlinkReq = server.takeRequest()
            assertEquals("DELETE", (unlinkReq.method).zhAny())
            assertEquals("/api/v1/tasks/todo_new/agents/m1/s1", (unlinkReq.path).zhAny())

            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            api(server).deleteTodo("todo_new")
            val deleteReq = server.takeRequest()
            assertEquals("DELETE", (deleteReq.method).zhAny())
            assertEquals("/api/v1/tasks/todo_new", (deleteReq.path).zhAny())
        }
    }

    // A to-do's decisions (#1618, #1853): every one with all=1 (the revised ones too); recording one sends what was typed, trimmed,
    // without a blank reason, and with the decision it revises when there is one.
    @Test fun decisionsAreReadWholeAndRecordedTrimmed() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"decisions":[{"id":"dec_1","todo_id":"todo_ask_1","question":"Merge now?","choice":"Wait",""" +
                """"source":"manual","superseded_by":"dec_2","created_at":"2026-11-09T05:00:00Z","extra":1},""" +
                """{"id":"dec_2","todo_id":"todo_ask_1","question":"Merge now?","choice":"Merge","supersedes_id":"dec_1","source":"manual"}]}"""))
            val list = api(server).todoDecisions("todo_ask_1")
            val read = server.takeRequest()
            assertEquals("GET", read.method)
            assertEquals("/api/v1/tasks/todo_ask_1/decisions?all=1", read.path)
            assertEquals(listOf("dec_1", "dec_2"), list.map { it.id })
            assertEquals(listOf(false, true), list.map { it.isCurrent })
            assertEquals("dec_1", list[1].supersedesId)

            server.enqueue(MockResponse().setBody("""{"decision":{"id":"dec_3","todo_id":"todo_ask_1","question":"Merge now?","choice":"Merge"}}"""))
            val added = api(server).addTodoDecision("todo_ask_1", "  Merge now? ", " Merge ", "  ")
            val first = server.takeRequest()
            assertEquals("POST", first.method)
            assertEquals("/api/v1/tasks/todo_ask_1/decisions", first.path)
            assertEquals("""{"question":"Merge now?","choice":"Merge"}""", first.body.readUtf8())
            assertEquals("dec_3", added.id)

            server.enqueue(MockResponse().setBody("""{"decision":{"id":"dec_4","question":"Merge now?","choice":"Wait"}}"""))
            api(server).addTodoDecision("todo_ask_1", "Merge now?", "Wait", "The review is not in", supersedesId = "dec_3")
            assertEquals("""{"question":"Merge now?","choice":"Wait","reason":"The review is not in","supersedes_id":"dec_3"}""",
                server.takeRequest().body.readUtf8())
        }
    }

    // A card's action (docs/assistant/assistant-views.md "Persistent submission"): the key is one escaped path segment, the version goes with it.
    @Test fun aCardsActionEscapesItsKeyAndSendsTheVersion() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"action":{"key":"uuid#0/2","action":"choose-b","client_msg_id":"m1","status":"pending","revision":1,"at":"2026-11-05T10:00:00Z"}}"""))
            val answer = api(server).viewAction("c 1", "uuid#0/2", persona.core.contracts.generated.ExtensionViewActionInput(
                "choose-b", null, null, "m1", confirmed = true, expectedVersion = 1))
            val req = server.takeRequest()
            assertEquals("/api/v1/assistant/conversations/c%201/views/uuid%230%2F2/actions", req.path)
            assertEquals("""{"action":"choose-b","client_msg_id":"m1","confirmed":true,"expected_version":1}""", req.body.readUtf8())
            assertEquals("pending", (answer as persona.core.contracts.api.AssistantViewAnswer.Recorded).action.status)
        }
    }

    @Test fun aCardsConflictsAreAnswersNotFailures() = runBlocking {
        MockWebServer().use { server ->
            // The shared example of schema/extension/examples/ViewChangedError.example.json, in short.
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"card changed; review it and confirm again","code":"view_changed","version":4,
                "view":{"id":"view_example","conversation":"c","version":4,"view":{"fallback":"已更新","sections":[]}}}"""))
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"card already answered","code":"already_answered",
                "action":{"key":"view_1","action":"b","client_msg_id":"other","status":"sent","revision":2,"at":"2026-11-05T10:00:00Z"}}"""))
            server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"confirm","code":"bad_request"}"""))
            val input = persona.core.contracts.generated.ExtensionViewActionInput("a", null, null, "m", expectedVersion = 2)
            val changed = api(server).viewAction("c", "view_1", input) as persona.core.contracts.api.AssistantViewAnswer.ViewChanged
            assertEquals(4L, changed.version)
            assertEquals(4L, changed.view?.version)
            val answered = api(server).viewAction("c", "view_1", input) as persona.core.contracts.api.AssistantViewAnswer.AlreadyAnswered
            assertEquals("other", answered.action?.clientMsgId)
            try {
                api(server).viewAction("c", "view_1", input)
                fail("a refusal answered")
            } catch (e: HubFailure) {
                assertEquals(400, e.status)
            }
        }
    }

    @Test fun progressCardSortAndUndoHandleOkPageAndServerErrors(): Unit = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            server.enqueue(MockResponse().setResponseCode(503).setBody(
                """{"error":"The items could not be handed to the main chat; try again in a moment.","code":"hand_off_failed"}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            server.enqueue(MockResponse().setResponseCode(409).setBody(
                """{"error":"Someone has started on this task, so it stays open: change it in the task.","code":"task_started"}"""))

            val tasksApi = api(server)
            val sortInput = persona.core.contracts.generated.ExtensionViewActionInput(
                action = "sort", clientMsgId = "m-sort", expectedVersion = 1)
            assertEquals(persona.core.contracts.api.AssistantViewAnswer.Handled,
                tasksApi.viewAction("c1", "view_progress_r1", sortInput))
            val sortReq = server.takeRequest()
            assertEquals("/api/v1/assistant/conversations/c1/views/view_progress_r1/actions", sortReq.path)
            assertEquals("""{"action":"sort","client_msg_id":"m-sort","expected_version":1}""", sortReq.body.readUtf8())

            val handOff = runCatching { tasksApi.viewAction("c1", "view_progress_r1", sortInput) }.exceptionOrNull() as HubFailure
            assertEquals(503, handOff.status)
            assertEquals("hand_off_failed", handOff.code)
            assertEquals("The items could not be handed to the main chat; try again in a moment.", handOff.message)
            server.takeRequest()

            val undoInput = persona.core.contracts.generated.ExtensionViewActionInput(
                action = "undo:r1", page = "sort_record", clientMsgId = "m-undo", confirmed = true, expectedVersion = 2)
            assertEquals(persona.core.contracts.api.AssistantViewAnswer.Handled,
                tasksApi.viewAction("c1", "view_progress_r1", undoInput))
            val undoReq = server.takeRequest()
            assertEquals("""{"action":"undo:r1","page":"sort_record","client_msg_id":"m-undo","confirmed":true,"expected_version":2}""",
                undoReq.body.readUtf8())

            val started = runCatching { tasksApi.viewAction("c1", "view_progress_r1", undoInput) }.exceptionOrNull() as HubFailure
            assertEquals(409, started.status)
            assertEquals("task_started", started.code)
            assertEquals("Someone has started on this task, so it stays open: change it in the task.", started.message)
            server.takeRequest()
        }
    }

    // A card refused for this device (read-only role, cards switched off) is that request's refusal, not the pairing's
    // end, and so is a credential not usable from this source (#4692); only a 401 ends it.
    @Test fun aRefusedCardKeepsThePairing() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"read-only role cannot reply from a card","code":"forbidden","retryable":false,"delivered":"none"}"""))
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"not granted","code":"permission_denied"}"""))
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"the master token is restricted to local networks","code":"master_token_local_only"}"""))
            server.enqueue(MockResponse().setResponseCode(401).setBody("""{"error":"invalid token","code":"invalid_token"}"""))
            val input = persona.core.contracts.generated.ExtensionViewActionInput("a", null, null, "m", expectedVersion = 1)
            val kinds = (1..4).map { runCatching { api(server).viewAction("c", "view_1", input) }.exceptionOrNull() as HubFailure }
            assertEquals(listOf(HubError.Server, HubError.Server, HubError.Server, HubError.PairingExpired), kinds.map { it.kind })
            assertTrue(kinds.take(3).none { it.retryable })
            assertEquals("read-only role cannot reply from a card", kinds[0].message)
        }
    }

    @Test fun anHtmlPagesOpenComesBackChecked() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"open":"https://example.com/a","version":4}"""))
            val answer = api(server).viewHtmlAction("c", "view_1", persona.core.contracts.generated.ExtensionAssistantHTMLActionInput(
                "open", "guide", null, 4, url = "https://example.com/a", clientMsgId = "m2", confirmed = true))
            val req = server.takeRequest()
            assertEquals("/api/v1/assistant/conversations/c/views/view_1/html-actions", req.path)
            assertEquals("""{"kind":"open","component_key":"guide","expected_version":4,"url":"https://example.com/a","client_msg_id":"m2","confirmed":true}""",
                req.body.readUtf8())
            assertEquals(persona.core.contracts.api.AssistantViewAnswer.Open("https://example.com/a", 4), answer)
        }
    }

    @Test fun todoRepositoryBindingsStrictNonNullJsonAndOlderHubFallback() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)

            // 404 without task_repositories_not_found falls back to null (older hub).
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            assertNull(tasksApi.todoRepositories("todo_1"))
            server.takeRequest()

            // 404 WITH code task_repositories_not_found rethrows as HubFailure.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"code":"task_repositories_not_found","error":"no such todo"}"""))
            val missing = runCatching { tasksApi.todoRepositories("todo_gone") }.exceptionOrNull() as HubFailure
            assertEquals("task_repositories_not_found", missing.code)
            server.takeRequest()

            // 200 GET decodes full TaskRepositorySet including requested_ref, snapshot, links, and link_kinds.
            server.enqueue(MockResponse().setBody("""{
                "schema_version":1,
                "manager":"work",
                "todo_id":"todo_1",
                "revision":3,
                "repositories":[{
                    "repo_id":"repo_1",
                    "directory_alias":"app",
                    "requested_ref":{"kind":"branch","value":"main"},
                    "source_snapshot":{
                        "identity":{"provider":"github","instance_url":"https://github.com","path":"acme/app","canonical_url":"https://github.com/acme/app"},
                        "clone_url":"https://github.com/acme/app.git",
                        "transport_origin":"https://github.com/acme/app.git",
                        "catalog_revision":7
                    },
                    "links":[{"kind":"pull_request","number":"12","canonical_url":"https://github.com/acme/app/pull/12","title":"Fix bug","role":"delivery"}],
                    "catalog_state":"present",
                    "provider_state":"available"
                }]
            }"""))
            val set = tasksApi.todoRepositories("todo_1")!!
            assertEquals(3L, set.revision)
            assertEquals("app", set.repositories.single().directoryAlias)
            assertEquals("branch", set.repositories.single().requestedRef.kind)
            assertEquals("Fix bug", set.repositories.single().links.single().title)
            server.takeRequest()

            // PUT /repositories emits strictly non-null JSON with dual CAS and exclusive url vs kind+number.
            server.enqueue(MockResponse().setBody("""{"schema_version":1,"manager":"work","todo_id":"todo_1","revision":4,"repositories":[]}"""))
            val updated = tasksApi.setTodoRepositories(
                todoId = "todo_1",
                expectedRevision = 3,
                expectedCatalogRevision = 7,
                repositories = listOf(
                    persona.core.contracts.api.TaskRepositoryInput(
                        repoId = "repo_1",
                        directoryAlias = null,
                        requestedRef = persona.core.contracts.api.RequestedRef(kind = "default", value = "ignored"),
                        links = listOf(
                            persona.core.contracts.api.RepositoryLinkInput(url = "https://github.com/acme/app/pull/12", kind = "pull_request", number = "12", role = "delivery"),
                            persona.core.contracts.api.RepositoryLinkInput(kind = "issue", number = "99", role = "reference"),
                        ),
                    ),
                ),
            )
            assertEquals(4L, updated.revision)
            val putReq = server.takeRequest()
            assertEquals("PUT", putReq.method)
            assertEquals("/api/v1/todos/todo_1/repositories", putReq.path)
            val putRaw = putReq.body.readUtf8()
            assertFalse("Payload must never contain JSON null: $putRaw", putRaw.contains("null"))
            val putObj = persona.core.contracts.JsonCodec.parseToJsonElement(putRaw) as kotlinx.serialization.json.JsonObject
            assertEquals("3", putObj["expected_revision"].toString())
            assertEquals("7", putObj["expected_catalog_revision"].toString())
            val repo0 = (putObj["repositories"] as kotlinx.serialization.json.JsonArray)[0] as kotlinx.serialization.json.JsonObject
            assertFalse(repo0.containsKey("directory_alias"))
            val refObj = repo0["requested_ref"] as kotlinx.serialization.json.JsonObject
            assertFalse(refObj.containsKey("value"))
            val links = repo0["links"] as kotlinx.serialization.json.JsonArray
            val link0 = links[0] as kotlinx.serialization.json.JsonObject
            assertTrue(link0.containsKey("url"))
            assertFalse(link0.containsKey("kind"))
            assertFalse(link0.containsKey("number"))
            val link1 = links[1] as kotlinx.serialization.json.JsonObject
            assertFalse(link1.containsKey("url"))
            assertEquals("\"issue\"", link1["kind"].toString())
            assertEquals("\"99\"", link1["number"].toString())

            // PUT /repositories/{repoId}/links sends expected_revision + non-null links.
            server.enqueue(MockResponse().setBody("""{"schema_version":1,"manager":"work","todo_id":"todo_1","revision":5,"repositories":[]}"""))
            assertEquals(5L, tasksApi.setTodoRepositoryLinks("todo_1", "repo_1", 4, listOf(
                persona.core.contracts.api.RepositoryLinkInput(kind = "pull_request", number = "12", role = "delivery"),
            )).revision)
            val linksReq = server.takeRequest()
            assertEquals("PUT", linksReq.method)
            assertEquals("/api/v1/todos/todo_1/repositories/repo_1/links", linksReq.path)
            assertFalse(linksReq.body.readUtf8().contains("null"))

            // TodoPRStatus decodes title alongside existing status fields.
            val pr = persona.core.contracts.JsonCodec.decodeFromString(
                persona.core.contracts.TodoPRStatus.serializer(),
                """{"url":"https://github.com/acme/app/pull/12","state":"open","draft":true,"conflicts":true,"title":"Add parity"}""",
            )
            assertEquals("Add parity", pr.title)
            assertTrue(pr.draft)
            assertTrue(pr.conflicts)
        }
    }

    @Test fun taskWatchCheckAndStopEchoParkAtAccept202And204AndPreserveServerRefusals() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val parkAt = "2026-12-13T10:15:30.123456Z"

            // checkTaskWatch sends POST /api/v1/tasks/{id}/watch/check with {"park_at":...} and accepts empty 202.
            server.enqueue(MockResponse().setResponseCode(202))
            tasksApi.checkTaskWatch("todo/one", parkAt)
            val checkReq = server.takeRequest()
            assertEquals("POST", checkReq.method)
            assertEquals("/api/v1/tasks/todo%2Fone/watch/check", checkReq.path)
            assertEquals("""{"park_at":"$parkAt"}""", checkReq.body.readUtf8())

            // stopTaskWatch sends POST /api/v1/tasks/{id}/watch/stop with {"park_at":...} and accepts empty 204.
            server.enqueue(MockResponse().setResponseCode(204))
            tasksApi.stopTaskWatch("todo/one", parkAt)
            val stopReq = server.takeRequest()
            assertEquals("POST", stopReq.method)
            assertEquals("/api/v1/tasks/todo%2Fone/watch/stop", stopReq.path)
            assertEquals("""{"park_at":"$parkAt"}""", stopReq.body.readUtf8())

            // An N-1 hub without the /tasks twin answers 404 on it; the client retries /todos and succeeds.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(MockResponse().setResponseCode(202))
            tasksApi.checkTaskWatch("todo/one", parkAt)
            assertEquals("/api/v1/tasks/todo%2Fone/watch/check", server.takeRequest().path)
            assertEquals("/api/v1/todos/todo%2Fone/watch/check", server.takeRequest().path)

            // 403 policy approval refusal (#31139) is preserved as HubError.Server with its localized server message.
            server.enqueue(
                MockResponse().setResponseCode(403).setBody(
                    """{"error":"This watch command requires approval under the current policy.","code":"forbidden","retryable":false,"delivered":"none"}""",
                ),
            )
            try {
                tasksApi.checkTaskWatch("todo/one", parkAt)
                fail("403 policy refusal should throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(HubError.Server, failure.kind)
                assertEquals(403, failure.status)
                assertEquals("forbidden", failure.code)
                assertEquals("This watch command requires approval under the current policy.", failure.message)
            }
            server.takeRequest()

            // 409 inactive watch refusal preserves server message.
            server.enqueue(
                MockResponse().setResponseCode(409).setBody(
                    """{"error":"This watch has expired or stopped.","code":"conflict"}""",
                ),
            )
            try {
                tasksApi.stopTaskWatch("todo/one", parkAt)
                fail("409 conflict should throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(409, failure.status)
                assertEquals("conflict", failure.code)
                assertEquals("This watch has expired or stopped.", failure.message)
            }
            server.takeRequest()

            // 503 storage unavailable preserves server message.
            server.enqueue(
                MockResponse().setResponseCode(503).setBody(
                    """{"error":"Watch storage is unavailable. Try again later.","code":"internal"}""",
                ),
            )
            try {
                tasksApi.checkTaskWatch("todo/one", parkAt)
                fail("503 unavailable should throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(503, failure.status)
                assertEquals("Watch storage is unavailable. Try again later.", failure.message)
            }
            server.takeRequest()

            // A router 404 on /tasks (no code, or the generic "not_found" signature) permits exactly one /todos retry;
            // when the legacy route is absent too, the result maps to TaskWatchUnsupportedException.
            for (body in listOf(
                """{"error":"not found"}""",
                """{"error":"Not Found","code":"not_found"}""",
            )) {
                server.enqueue(MockResponse().setResponseCode(404).setBody(body))
                server.enqueue(MockResponse().setResponseCode(404).setBody(body))
                try {
                    tasksApi.checkTaskWatch("todo/one", parkAt)
                    fail("router 404 on both prefixes should throw TaskWatchUnsupportedException")
                } catch (_: persona.core.contracts.api.TaskWatchUnsupportedException) {
                    // expected
                }
                assertEquals("/api/v1/tasks/todo%2Fone/watch/check", server.takeRequest().path)
                assertEquals("/api/v1/todos/todo%2Fone/watch/check", server.takeRequest().path)
            }

            // A structured/non-standard 405 (a handler refusal, not the router's standard status text) and 501 are
            // never replayed for a write: only the /tasks request is issued, then mapped unsupported.
            for ((status, code) in listOf(405 to "method_not_allowed", 501 to "not_implemented")) {
                val before = server.requestCount
                server.enqueue(
                    MockResponse().setResponseCode(status).setBody("""{"error":"${code}","code":"$code"}"""),
                )
                try {
                    tasksApi.checkTaskWatch("todo/one", parkAt)
                    fail("HTTP $status should throw TaskWatchUnsupportedException")
                } catch (_: persona.core.contracts.api.TaskWatchUnsupportedException) {
                    // expected
                }
                assertEquals("/api/v1/tasks/todo%2Fone/watch/check", server.takeRequest().path)
                assertEquals("HTTP $status must not replay to /todos", before + 1, server.requestCount)
            }
        }
    }

    @Test fun acceptVerificationsPostsPayloadAndMapsOlderHubFallback(): Unit = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val round = "2026-12-03T13:00:00.123Z"
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "results": [
                        {"todo_id": "t1", "result": "accepted"},
                        {"todo_id": "t2", "result": "skipped", "code": "active_work"}
                      ],
                      "accepted": 1,
                      "handled": 0,
                      "skipped": 1,
                      "failed": 0,
                      "unknown_future": true
                    }
                    """.trimIndent(),
                ),
            )
            val reply = tasksApi.acceptVerifications(
                conversation = "main",
                items = listOf(
                    persona.core.contracts.api.AcceptVerificationItem("t1", round),
                    persona.core.contracts.api.AcceptVerificationItem("t2", null),
                ),
            )
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals("/api/v1/tasks/accept-verifications", request.path)
            assertEquals(
                """{"conversation":"main","items":[{"todo_id":"t1","asked_at":"$round"},{"todo_id":"t2"}]}""",
                request.body.readUtf8(),
            )
            assertEquals(1, reply.accepted)
            assertEquals(0, reply.handled)
            assertEquals(1, reply.skipped)
            assertEquals(0, reply.failed)
            assertEquals(1, reply.activeWorkSkippedCount)
            assertEquals(2, reply.results.size)

            // An N-1 hub without the /tasks twin falls back to the identical /todos route and decodes the same reply.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(
                MockResponse().setBody(
                    """{"results":[{"todo_id":"t1","result":"accepted"}],"accepted":1,"handled":0,"skipped":0,"failed":0}""",
                ),
            )
            val fallback = tasksApi.acceptVerifications(
                conversation = "main",
                items = listOf(persona.core.contracts.api.AcceptVerificationItem("t1", round)),
            )
            assertEquals(1, fallback.accepted)
            assertEquals("/api/v1/tasks/accept-verifications", server.takeRequest().path)
            assertEquals("/api/v1/todos/accept-verifications", server.takeRequest().path)

            // A router 404 on /tasks falls back once to /todos; when both lack the route it maps unsupported.
            for (body in listOf(
                """{"error":"not found"}""",
                """{"error":"Not Found","code":"not_found"}""",
            )) {
                server.enqueue(MockResponse().setResponseCode(404).setBody(body))
                server.enqueue(MockResponse().setResponseCode(404).setBody(body))
                try {
                    tasksApi.acceptVerifications(
                        "main",
                        listOf(persona.core.contracts.api.AcceptVerificationItem("t1", round)),
                    )
                    fail("router 404 on both prefixes should throw AcceptVerificationsUnsupportedException")
                } catch (_: persona.core.contracts.api.AcceptVerificationsUnsupportedException) {
                    // expected
                }
                assertEquals("/api/v1/tasks/accept-verifications", server.takeRequest().path)
                assertEquals("/api/v1/todos/accept-verifications", server.takeRequest().path)
            }

            // A structured/non-standard 405 (handler refusal) and 501 are not replayed for this write either: one
            // /tasks request, then unsupported. The provable router 405 signature is covered separately below.
            for ((status, code) in listOf(405 to "method_not_allowed", 501 to "not_implemented")) {
                val before = server.requestCount
                server.enqueue(MockResponse().setResponseCode(status).setBody("""{"error":"$code","code":"$code"}"""))
                try {
                    tasksApi.acceptVerifications(
                        "main",
                        listOf(persona.core.contracts.api.AcceptVerificationItem("t1", round)),
                    )
                    fail("HTTP $status should throw AcceptVerificationsUnsupportedException")
                } catch (_: persona.core.contracts.api.AcceptVerificationsUnsupportedException) {
                    // expected
                }
                assertEquals("/api/v1/tasks/accept-verifications", server.takeRequest().path)
                assertEquals("HTTP $status must not replay to /todos", before + 1, server.requestCount)
            }

            // Non-main conversation rejection (403) preserves HubFailure code and status.
            server.enqueue(
                MockResponse().setResponseCode(403).setBody(
                    """{"error":"accept all is only for the main conversation","code":"not_main_conversation"}""",
                ),
            )
            try {
                tasksApi.acceptVerifications(
                    "side",
                    listOf(persona.core.contracts.api.AcceptVerificationItem("t1", round)),
                )
                fail("HTTP 403 should throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(403, failure.status)
                assertEquals("not_main_conversation", failure.code)
            }
            server.takeRequest()
        }
    }

    /**
     * ARK P2 (#34278): a handler-level business 404 (unknown task / missing ask) is a real refusal, not a missing route.
     * The write must never be re-issued at `/todos`; exactly one `/tasks` request is sent and the domain code propagates.
     */
    @Test fun handlerBusinessNotFoundOnTasksIsNeverReplayedToTodos() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val parkAt = "2026-12-13T10:15:30.123Z"
            val askedAt = "2026-12-03T13:00:00.123Z"
            data class Case(
                val method: String,
                val path: String,
                val code: String?,
                val error: String,
                val action: suspend () -> Unit,
            )

            val cases = listOf(
                // Explicit domain codes (asks / extension scope / kernel-adjacent misses).
                Case("PUT", "/api/v1/tasks/t_1/spaces/mac/web", "task_not_found", "the task is gone") {
                    tasksApi.linkTodoSpace("t_1", "mac", "web")
                },
                Case("DELETE", "/api/v1/tasks/t_1/spaces/mac/web", "space_not_found", "space is hidden") {
                    tasksApi.unlinkTodoSpace("t_1", "mac", "web")
                },
                Case("POST", "/api/v1/tasks/t_1/watch/check", "task_not_found", "the task is gone") {
                    tasksApi.checkTaskWatch("t_1", parkAt)
                },
                Case("POST", "/api/v1/tasks/t_1/watch/stop", "task_not_found", "the task is gone") {
                    tasksApi.stopTaskWatch("t_1", parkAt)
                },
                Case("POST", "/api/v1/tasks/t_1/retry", "task_not_found", "the task is gone") {
                    tasksApi.retryTask("t_1")
                },
                Case("POST", "/api/v1/tasks/t_1/retry", "task_not_found", "the task is gone") {
                    tasksApi.retryTaskOnLauncher("t_1", "codex")
                },
                Case("POST", "/api/v1/tasks/t_1/start/answer", "task_not_found", "the task is gone") {
                    tasksApi.answerTaskStart("t_1", "n")
                },
                Case("POST", "/api/v1/tasks/t_1/accept", "task_not_found", "the task is gone") {
                    tasksApi.acceptTask("t_1", askedAt)
                },
                Case("POST", "/api/v1/tasks/t_1/accept", "task_not_found", "the task is gone") {
                    tasksApi.answerTask("t_1", askedAt, persona.core.contracts.api.AskAnswer.Option("Ship it"))
                },
                Case("POST", "/api/v1/tasks/t_1/asks/ask_1/answer", "ask_not_found", "ask is gone") {
                    tasksApi.answerAsk(
                        "t_1",
                        "ask_1",
                        persona.core.contracts.generated.TodoAskAnswer(option = "Ship it"),
                        "op-1",
                    )
                },
                Case("POST", "/api/v1/tasks/accept-verifications", "task_not_found", "the task is gone") {
                    tasksApi.acceptVerifications(
                        "main",
                        listOf(persona.core.contracts.api.AcceptVerificationItem("t_1", askedAt)),
                    )
                },
                // The dangerous real-server shape: the SAME bare generic code the router uses, but a domain
                // sentence. These are the handler misses ARK P2 found being replayed (retry/space/start-answer).
                Case("PUT", "/api/v1/tasks/t_1/spaces/mac/web", "not_found", "todo not found") {
                    tasksApi.linkTodoSpace("t_1", "mac", "web")
                },
                Case("DELETE", "/api/v1/tasks/t_1/spaces/mac/web", "not_found", "todo not found") {
                    tasksApi.unlinkTodoSpace("t_1", "mac", "web")
                },
                Case("PUT", "/api/v1/tasks/t_1/spaces/mac/web", "not_found", "space not found") {
                    tasksApi.linkTodoSpace("t_1", "mac", "web")
                },
                Case("POST", "/api/v1/tasks/t_1/retry", "not_found", "todo not found") {
                    tasksApi.retryTask("t_1")
                },
                Case("POST", "/api/v1/tasks/t_1/retry", "not_found", "todo not found") {
                    tasksApi.retryTaskOnLauncher("t_1", "codex")
                },
                Case("POST", "/api/v1/tasks/t_1/start/answer", "not_found", "todo not found") {
                    tasksApi.answerTaskStart("t_1", "n")
                },
                Case("POST", "/api/v1/tasks/t_1/asks/ask_1/answer", "todo_not_found", "todo not found") {
                    tasksApi.answerAsk(
                        "t_1",
                        "ask_1",
                        persona.core.contracts.generated.TodoAskAnswer(option = "Ship it"),
                        "op-1",
                    )
                },
                // Batch 3 sub-resources / delete: a handler business miss must stay on /tasks and never replay.
                Case("DELETE", "/api/v1/tasks/t_1", "todo_not_found", "todo not found") {
                    tasksApi.deleteTodo("t_1")
                },
                Case("DELETE", "/api/v1/tasks/t_1", "not_found", "todo not found") {
                    tasksApi.deleteTodo("t_1")
                },
                Case("POST", "/api/v1/tasks/t_1/decisions", "todo_not_found", "todo not found") {
                    tasksApi.addTodoDecision("t_1", "Merge?", "Merge", "")
                },
                Case("PUT", "/api/v1/tasks/t_1/agents/m1/s1", "todo_not_found", "todo not found") {
                    tasksApi.linkTodoAgent("t_1", "m1", "s1")
                },
                Case("DELETE", "/api/v1/tasks/t_1/agents/m1/s1", "todo_not_found", "todo not found") {
                    tasksApi.unlinkTodoAgent("t_1", "m1", "s1")
                },
                Case("POST", "/api/v1/tasks/t_1/handoffs", "todo_not_found", "todo not found") {
                    tasksApi.requestTodoHandoff(
                        "t_1",
                        persona.core.contracts.api.TodoHandoffRequest("op-handoff"),
                    )
                },
            )

            for (c in cases) {
                val before = server.requestCount
                val codeField = c.code?.let { ",\"code\":\"$it\"" } ?: ""
                server.enqueue(
                    MockResponse().setResponseCode(404)
                        .setBody("{\"error\":\"${c.error}\"$codeField}"),
                )
                val failure = try {
                    c.action()
                    null
                } catch (f: HubFailure) {
                    f
                }
                assertNotNull("${c.path} [${c.error}] should throw HubFailure", failure)
                assertEquals(404, failure!!.status)
                assertEquals(c.code, failure.code)
                val request = server.takeRequest()
                assertEquals(c.method, request.method)
                assertEquals(c.path, request.path)
                assertTrue("must stay on /tasks, got ${request.path}", request.path!!.startsWith("/api/v1/tasks/"))
                assertEquals("${c.path} [${c.error}] must issue exactly one request (no /todos replay)", before + 1, server.requestCount)
            }
        }
    }

    /**
     * The provable router signatures do fall back exactly once: the unlocalized "Not Found", the en/zh-Hans/ja
     * localized standard status text Android sends, and a codeless plain-ServeMux 404. Each must replay at /todos.
     */
    @Test fun routerStandardNotFoundSignaturesFallbackOnceInEveryAppLanguage() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val routerBodies = listOf(
                """{"error":"Not Found","code":"not_found"}""",
                """{"error":"The requested resource was not found.","code":"not_found"}""",
                """{"error":"找不到请求的内容。","code":"not_found"}""", // i18n-ignore: hub router body
                """{"error":"要求された内容が見つかりません。","code":"not_found"}""", // i18n-ignore: hub router body
                """404 page not found""",
            )
            for (body in routerBodies) {
                val before = server.requestCount
                server.enqueue(MockResponse().setResponseCode(404).setBody(body))
                server.enqueue(MockResponse().setBody("""{"todo":{"id":"t_1","title":"Back","agents":[]}}"""))
                val todo = tasksApi.retryTask("t_1")
                assertEquals("t_1", todo.id)
                assertEquals("/api/v1/tasks/t_1/retry", server.takeRequest().path)
                assertEquals("/api/v1/todos/t_1/retry", server.takeRequest().path)
                assertEquals("$body must issue exactly two requests", before + 2, server.requestCount)
            }
        }
    }

    /** The recorded non-default owner selector is sent on the primary call and on the legacy fallback attempt. */
    @Test fun taskWritesCarryTheRecordedManagerSelectorOnBothPrefixes() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        try {
            choice.noteItem(listOf("todos", "todo_m"), "mgr-other")
            MockWebServer().use { server ->
                val tasksApi = api(server)

                server.enqueue(MockResponse().setBody("""{"ok":true}"""))
                tasksApi.linkTodoSpace("todo_m", "mac", "web")
                val primary = server.takeRequest()
                assertEquals("/api/v1/tasks/todo_m/spaces/mac/web", primary.path)
                assertEquals("mgr-other", primary.getHeader("X-Persona-Manager"))

                // Router 404 on /tasks -> one /todos retry; the selector must travel with it.
                server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"Not Found","code":"not_found"}"""))
                server.enqueue(MockResponse().setBody("""{"ok":true}"""))
                tasksApi.unlinkTodoSpace("todo_m", "mac", "web")
                assertEquals("/api/v1/tasks/todo_m/spaces/mac/web", server.takeRequest().path)
                val legacy = server.takeRequest()
                assertEquals("/api/v1/todos/todo_m/spaces/mac/web", legacy.path)
                assertEquals("mgr-other", legacy.getHeader("X-Persona-Manager"))

                // The chat accept write carries the same selector.
                server.enqueue(MockResponse().setBody("""{"delivered":"none"}"""))
                tasksApi.acceptTask("todo_m", "2026-12-03T13:00:00Z")
                val accept = server.takeRequest()
                assertEquals("/api/v1/tasks/todo_m/accept", accept.path)
                assertEquals("mgr-other", accept.getHeader("X-Persona-Manager"))
            }
        } finally {
            choice.reset()
            choice.forgetItems()
        }
    }

    /** The pre-handler kernel gate (409 tasks_contracts_unavailable) still permits the one legacy twin retry. */
    @Test fun kernelGateOnTasksFallsBackOnceToTodosWithoutReplayingAHandler() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val before = server.requestCount
            server.enqueue(
                MockResponse().setResponseCode(409)
                    .setBody("""{"error":"task contracts unavailable","code":"tasks_contracts_unavailable"}"""),
            )
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            tasksApi.linkTodoSpace("todo_1", "mac", "web")
            assertEquals("/api/v1/tasks/todo_1/spaces/mac/web", server.takeRequest().path)
            assertEquals("/api/v1/todos/todo_1/spaces/mac/web", server.takeRequest().path)
            assertEquals(before + 2, server.requestCount)
        }
    }

    /**
     * ARK P1 (#34278): on an N-1 hub the literal `POST /tasks/accept-verifications` collides with the method-specific
     * wildcard `GET/PATCH/DELETE /tasks/{id}` and ServeMux rejects it before any handler runs with 405. That provable
     * pre-handler signature must still twin to `/todos/accept-verifications`, or Accept all breaks during rolling
     * upgrade. Covers the raw plain-text fallback and the jsonRouteErrors JSON form in every app language.
     */
    @Test fun serveMuxPreHandler405OnAcceptVerificationsFallsBackToTodosOnce() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val round = "2026-12-03T13:00:00.123Z"
            val router405Bodies = listOf(
                "Method Not Allowed",
                """{"error":"Method Not Allowed","code":"method_not_allowed"}""",
                """{"error":"This operation is not supported.","code":"method_not_allowed"}""",
                """{"error":"当前操作不受支持。","code":"method_not_allowed"}""", // i18n-ignore: hub router body
                """{"error":"この操作はサポートされていません。","code":"method_not_allowed"}""", // i18n-ignore: hub router body
            )
            val ok = """{"results":[{"todo_id":"t_1","result":"accepted"}],"accepted":1,"handled":0,"skipped":0,"failed":0}"""
            for (body in router405Bodies) {
                val before = server.requestCount
                server.enqueue(MockResponse().setResponseCode(405).setBody(body))
                server.enqueue(MockResponse().setBody(ok))
                val reply = tasksApi.acceptVerifications(
                    conversation = "main",
                    items = listOf(persona.core.contracts.api.AcceptVerificationItem("t_1", round)),
                )
                assertEquals("${body.take(24)} must decode the legacy reply", 1, reply.accepted)
                val first = server.takeRequest()
                assertEquals("POST", first.method)
                assertEquals("/api/v1/tasks/accept-verifications", first.path)
                val second = server.takeRequest()
                assertEquals("POST", second.method)
                assertEquals("/api/v1/todos/accept-verifications", second.path)
                assertEquals("$body must issue exactly two requests", before + 2, server.requestCount)
            }
        }
    }

    /**
     * ARK P1 (#34278): a HANDLER-level structured 405 — a business code, or the generic `method_not_allowed` code with
     * a domain sentence rather than the router's exact standard text — is a real refusal. The write must be issued
     * exactly once on `/tasks` and never replayed to `/todos`.
     */
    @Test fun handlerLevel405IsNeverReplayedToTodos() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)
            val askedAt = "2026-12-03T13:00:00.123Z"
            data class Case(
                val path: String,
                val code: String,
                val error: String,
                val action: suspend () -> Unit,
            )
            val cases = listOf(
                // A handler business code on the exact P1 route.
                Case(
                    "/api/v1/tasks/accept-verifications",
                    "verifications_disabled",
                    "accept verifications are disabled for this manager",
                ) {
                    tasksApi.acceptVerifications(
                        "main",
                        listOf(persona.core.contracts.api.AcceptVerificationItem("t_1", askedAt)),
                    )
                },
                // The same generic code as the router, but a domain sentence: the message signature must reject it.
                Case(
                    "/api/v1/tasks/accept-verifications",
                    "method_not_allowed",
                    "accept verifications are disabled for this manager",
                ) {
                    tasksApi.acceptVerifications(
                        "main",
                        listOf(persona.core.contracts.api.AcceptVerificationItem("t_1", askedAt)),
                    )
                },
                Case("/api/v1/tasks/t_1/retry", "method_not_allowed", "retry is not allowed in this task state") {
                    tasksApi.retryTask("t_1")
                },
                Case("/api/v1/tasks/t_1/spaces/mac/web", "space_method_forbidden", "this space binding rejects the method") {
                    tasksApi.linkTodoSpace("t_1", "mac", "web")
                },
            )

            for (c in cases) {
                val before = server.requestCount
                server.enqueue(
                    MockResponse().setResponseCode(405)
                        .setBody("""{"error":"${c.error}","code":"${c.code}"}"""),
                )
                val thrown = try {
                    c.action()
                    null
                } catch (t: Exception) {
                    t
                }
                assertNotNull("${c.path} [${c.code}] should throw", thrown)
                val request = server.takeRequest()
                assertEquals(c.path, request.path)
                assertTrue("must stay on /tasks, got ${request.path}", request.path!!.startsWith("/api/v1/tasks/"))
                assertEquals(
                    "${c.path} [${c.code}] must issue exactly one request (no /todos replay)",
                    before + 1,
                    server.requestCount,
                )
            }
        }
    }

    /**
     * Batch 3 (#34278): the zero-gap sub-resource twins fall back exactly once to the legacy prefix on a provable
     * pre-handler router miss. The handoff POST deliberately maps the plural `/tasks/{id}/handoffs` collection to the
     * singular legacy `/todos/{id}/handoff`, and decisions keep `?all=1` on both attempts.
     */
    @Test fun batch3SubresourcesFallBackOnceToTheCorrectLegacyPaths() = runBlocking {
        MockWebServer().use { server ->
            val tasksApi = api(server)

            // GET handoffs: /tasks plural -> /todos plural.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"Not Found","code":"not_found"}"""))
            server.enqueue(MockResponse().setBody("""{"handoffs":[{"id":"h1","summary":"Saved"}]}"""))
            assertEquals("h1", tasksApi.todoHandoffs("t_1").single().id)
            assertEquals("/api/v1/tasks/t_1/handoffs", server.takeRequest().path)
            assertEquals("/api/v1/todos/t_1/handoffs", server.takeRequest().path)

            // POST handoff: plural /tasks collection -> singular legacy /todos/{id}/handoff.
            server.enqueue(MockResponse().setResponseCode(405).setBody("Method Not Allowed"))
            server.enqueue(MockResponse().setBody("""{"handoff":{"id":"h2","summary":"Preview"}}"""))
            val handoff = tasksApi.requestTodoHandoff(
                "t_1",
                persona.core.contracts.api.TodoHandoffRequest("op-1"),
            )
            assertEquals("h2", handoff.id)
            val handoffPrimary = server.takeRequest()
            assertEquals("POST", handoffPrimary.method)
            assertEquals("/api/v1/tasks/t_1/handoffs", handoffPrimary.path)
            val handoffLegacy = server.takeRequest()
            assertEquals("POST", handoffLegacy.method)
            assertEquals("/api/v1/todos/t_1/handoff", handoffLegacy.path)

            // GET decisions keeps all=1 on both prefixes.
            server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
            server.enqueue(MockResponse().setBody("""{"decisions":[{"id":"d1","todo_id":"t_1","question":"Q?","choice":"C","source":"manual"}]}"""))
            assertEquals("d1", tasksApi.todoDecisions("t_1").single().id)
            assertEquals("/api/v1/tasks/t_1/decisions?all=1", server.takeRequest().path)
            assertEquals("/api/v1/todos/t_1/decisions?all=1", server.takeRequest().path)

            // POST decisions.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"Not Found","code":"not_found"}"""))
            server.enqueue(MockResponse().setBody("""{"decision":{"id":"d2","todo_id":"t_1","question":"Q?","choice":"C"}}"""))
            assertEquals("d2", tasksApi.addTodoDecision("t_1", "Q?", "C", "").id)
            assertEquals("/api/v1/tasks/t_1/decisions", server.takeRequest().path)
            assertEquals("/api/v1/todos/t_1/decisions", server.takeRequest().path)

            // DELETE task.
            server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            tasksApi.deleteTodo("t_1")
            val deletePrimary = server.takeRequest()
            assertEquals("DELETE", deletePrimary.method)
            assertEquals("/api/v1/tasks/t_1", deletePrimary.path)
            val deleteLegacy = server.takeRequest()
            assertEquals("DELETE", deleteLegacy.method)
            assertEquals("/api/v1/todos/t_1", deleteLegacy.path)

            // Agent bind: router miss -> legacy twin.
            server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            tasksApi.linkTodoAgent("t_1", "m1", "s1")
            assertEquals("/api/v1/tasks/t_1/agents/m1/s1", server.takeRequest().path)
            assertEquals("/api/v1/todos/t_1/agents/m1/s1", server.takeRequest().path)

            // Agent unbind: pre-handler 405 -> legacy twin.
            server.enqueue(MockResponse().setResponseCode(405).setBody("Method Not Allowed"))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            tasksApi.unlinkTodoAgent("t_1", "m1", "s1")
            val unbindPrimary = server.takeRequest()
            assertEquals("DELETE", unbindPrimary.method)
            assertEquals("/api/v1/tasks/t_1/agents/m1/s1", unbindPrimary.path)
            val unbindLegacy = server.takeRequest()
            assertEquals("DELETE", unbindLegacy.method)
            assertEquals("/api/v1/todos/t_1/agents/m1/s1", unbindLegacy.path)
        }
    }

    /** Batch 3 sub-resource reads/writes carry the recorded owner selector on the primary and every twin retry. */
    @Test fun batch3SubresourceWritesCarryTheRecordedOwnerOnBothPrefixes() = runBlocking {
        val choice = persona.core.contracts.api.AssistantManagerChoice
        try {
            choice.noteItem(listOf("todos", "t_owner"), "mgr-owner")
            MockWebServer().use { server ->
                val tasksApi = api(server)

                server.enqueue(MockResponse().setBody("""{"ok":true}"""))
                tasksApi.deleteTodo("t_owner")
                val deleteReq = server.takeRequest()
                assertEquals("/api/v1/tasks/t_owner", deleteReq.path)
                assertEquals("mgr-owner", deleteReq.getHeader("X-Persona-Manager"))

                // A twin retry must carry the same selector.
                server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
                server.enqueue(MockResponse().setBody("""{"ok":true}"""))
                tasksApi.linkTodoAgent("t_owner", "m1", "s1")
                assertEquals("mgr-owner", server.takeRequest().getHeader("X-Persona-Manager"))
                val legacyAgent = server.takeRequest()
                assertEquals("/api/v1/todos/t_owner/agents/m1/s1", legacyAgent.path)
                assertEquals("mgr-owner", legacyAgent.getHeader("X-Persona-Manager"))

                server.enqueue(MockResponse().setBody("""{"decision":{"id":"d9","todo_id":"t_owner","question":"Q?","choice":"C"}}"""))
                tasksApi.addTodoDecision("t_owner", "Q?", "C", "")
                assertEquals("mgr-owner", server.takeRequest().getHeader("X-Persona-Manager"))

                server.enqueue(MockResponse().setBody("""{"handoff":{"id":"h9"}}"""))
                tasksApi.requestTodoHandoff(
                    "t_owner",
                    persona.core.contracts.api.TodoHandoffRequest("op-9"),
                )
                assertEquals("mgr-owner", server.takeRequest().getHeader("X-Persona-Manager"))

                server.enqueue(MockResponse().setBody("""{"decisions":[]}"""))
                tasksApi.todoDecisions("t_owner")
                assertEquals("mgr-owner", server.takeRequest().getHeader("X-Persona-Manager"))

                server.enqueue(MockResponse().setBody("""{"handoffs":[]}"""))
                tasksApi.todoHandoffs("t_owner")
                assertEquals("mgr-owner", server.takeRequest().getHeader("X-Persona-Manager"))
            }
        } finally {
            choice.reset()
            choice.forgetItems()
        }
    }
}
