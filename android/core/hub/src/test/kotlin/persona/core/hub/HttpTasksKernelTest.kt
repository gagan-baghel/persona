package persona.core.hub

import java.time.LocalDate
import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoID
import persona.core.contracts.generated.TodoBoardDueKey

class HttpTasksKernelTest {
    private val manager = TaskManagerID("work")
    private val address = TaskAddress(manager, TaskID("task/a?"))
    private val tasks = "/api/v1/tasks"
    private val task = "$tasks/task%2Fa%3F"
    private val items = "/api/v1/modules/personal-todos/items"
    private val itemId = TodoID("todo/a?")
    private val item = "$items/todo%2Fa%3F"
    private val date = "2026-12-08T04:00:00Z"
    private val summary = """{"id":"task/a?","manager":"work","title":"Ship changes","phase":"waiting","updated_at":"$date",
        "wait":{"kind":"dependency","blocked_by":[{"id":"prerequisite","title":"Review changes"}]}}"""
    private val gate = """{"id":"gate/a","kind":"todo_done","target":"prerequisite","state":"active",
        "target_title":"Review changes","target_status":"open"}"""
    private val written = """{"task":{"id":"task/a?","manager":"work","title":"Ship changes","notes":"","quiet":true,
        "created_at":"$date","updated_at":"$date"},"still_running":{"agent":"Build","kinds":["monitor"]}}"""
    private val personal = """{"id":"todo/a?","title":"Book tickets","created_at":"$date","updated_at":"$date",
        "linked_tasks":[{"id":"prepare","title":"Prepare notes","phase":"working"}]}"""
    private val personalReply = """{"item":$personal}"""

    @Test fun taskPagingCarriesSearchCursorAndSeparateValidators() = withHub { wire, connection, _ ->
        val api = HttpCoreTasksApi(connection)
        val query = CoreTaskQuery(CoreTaskFilter.NeedsYou, search = "C++ & notes", limit = 25)
        val pageTag = "W/\"page-1\""
        val revision = TaskRevision("W/\"snapshot-1\"")
        wire.reply("""{"tasks":[$summary],"counts":{"open":24,"closed":10,"needs_you":7},"next_cursor":"next/+"}""",
            etag = pageTag, revision = revision.raw)
        val page = api.list(manager, query) as ConditionalTaskRead.Updated
        assertEquals(7, page.value.counts.needsYou)
        assertEquals(TaskPageCursor("next/+"), page.value.nextCursor)
        assertEquals(CoreTaskValidators(pageTag, revision), page.validators)
        assertEquals("Review changes", page.value.tasks.single().wait?.blockedBy?.single()?.title)
        val first = wire.request("GET", tasks)
        assertEquals("C++ & notes", first.requestUrl!!.queryParameter("q"))
        assertEquals("needs_you", first.requestUrl!!.queryParameter("filter"))
        assertEquals("25", first.requestUrl!!.queryParameter("limit"))

        wire.reply(status = 304, etag = pageTag, revision = revision.raw)
        assertEquals(ConditionalTaskRead.NotModified(page.validators), api.list(manager, query, page.value.nextCursor, pageTag))
        val conditional = wire.request("GET", tasks)
        assertEquals(pageTag, conditional.getHeader("If-None-Match"))
        assertEquals("next/+", conditional.requestUrl!!.queryParameter("cursor"))

        wire.reply(JsonCodec.encodeToString(mapOf("revision" to revision.raw)), etag = revision.raw, revision = revision.raw)
        assertEquals(revision, (api.revision(manager) as ConditionalTaskRead.Updated).value)
        wire.request("GET", "$tasks/revision")
        wire.reply(status = 304, etag = revision.raw, revision = revision.raw)
        assertEquals(revision, api.revision(manager, revision).validators.revision)
        assertEquals(revision.raw, wire.request("GET", "$tasks/revision").getHeader("If-None-Match"))

        wire.reply("""{"code":"task_search_unavailable","error":"Search unavailable"}""", status = 409)
        val error = runCatching { api.list(manager, query) }.exceptionOrNull() as HubFailure
        assertEquals("task_search_unavailable", error.code)
        wire.request("GET", tasks)
    }

    @Test fun taskDetailsAndCommandsPreserveTheirOwnWireShapes() = withHub { wire, connection, _ ->
        val api = HttpCoreTasksApi(connection)
        val fullRow = summary.dropLast(1) + ""","notes":"","created_at":"$date","quiet":false,"agents":[]}"""
        wire.reply("""{"task":$fullRow,"criteria":[],"rounds":[],"decisions":[],"gates":[$gate],
            "blocks":[{"id":"dependent","title":"Release to users"}]}""")
        val detail = api.detail(address)
        assertEquals(address, detail.task.address)
        assertEquals("Review changes", detail.task.summary.wait?.blockedBy?.single()?.title)
        assertEquals("Review changes", detail.gates.single().targetTitle)
        assertEquals(CoreTaskGate.TargetStatus.Open, detail.gates.single().targetStatus)
        assertEquals("Release to users", detail.blocks.single().title)
        wire.request("GET", task)

        wire.reply("""{"id":"task/a?","manager":"work","events":[{"kind":"reopened","at":"$date","cause_ref":{"kind":"gate","id":"gate/a"}},
            {"kind":"future_event","at":"$date"}]}""")
        val timeline = api.timeline(address)
        assertEquals(CoreTaskTimeline.Cause.Kind.Gate, timeline.events.first().cause?.kind)
        assertEquals(CoreTaskTimeline.Kind.Unknown, timeline.events.last().kind)
        wire.request("GET", "$task/timeline")

        wire.reply(written, status = 201)
        assertEquals(address, api.create(manager, CoreTaskCreate("Ship changes"), "same-create").task.address)
        assertEquals("same-create", wire.request("POST", tasks).getHeader("X-Persona-Op-Id"))
        wire.reply(written)
        assertEquals(listOf("monitor"), api.patch(address, CoreTaskPatch(done = true)).stillRunning?.kinds)
        assertEquals(JsonPrimitive(true), wire.request("PATCH", task).json()["done"])
        wire.reply(written)
        api.setSeen(address, true)
        wire.request("PUT", "$task/seen")
        wire.reply(written)
        api.setSeen(address, false)
        wire.request("DELETE", "$task/seen")
        wire.reply(written)
        api.setQuiet(address, false)
        assertEquals(JsonPrimitive(false), wire.request("PUT", "$task/quiet").json()["quiet"])

        wire.reply("""{"ok":true,"delivered":"pending"}""", status = 202)
        assertEquals(CoreTaskAcceptance.Delivery.Pending, api.accept(address, CoreTaskAccept(date, option = "Proceed")).delivered)
        assertEquals(JsonPrimitive(date), wire.request("POST", "$task/accept").json()["asked_at"])
        wire.reply("""{"verdict":"needs_user","reason":"Review","would_close":false,"skip":"","replies":1,"applied":false}""")
        assertEquals(CoreTaskDoneCheck.Verdict.NeedsUser, api.doneCheck(address, apply = true).verdict)
        assertEquals(JsonPrimitive(true), wire.request("POST", "$task/done-check").json()["apply"])
        wire.reply("""{"todo":{"id":"task/a?","title":"Ship changes"}}""")
        assertEquals(manager.raw, api.retry(address, CoreTaskRetry(launcher = "codex")).manager)
        assertEquals(JsonPrimitive("codex"), wire.request("POST", "$task/retry").json()["launcher"])

        wire.reply("""{"gates":[$gate]}""")
        assertEquals("Review changes", api.blockers(address).single().targetTitle)
        wire.request("GET", "$task/gates")
        wire.reply("""{"gate":$gate}""")
        val blocker = api.addBlocker(address, CoreTaskBlocker.Task(TaskID("prerequisite")))
        assertEquals(TodoBlockerID("gate/a"), blocker.id)
        assertEquals(JsonPrimitive("todo_done"), wire.request("POST", "$task/gates").json()["kind"])
        wire.reply("""{"ok":true}""")
        api.satisfyBlocker(address, blocker.id)
        wire.request("POST", "$task/gates/gate%2Fa/satisfy")
        wire.reply("""{"ok":true}""")
        api.removeBlocker(address, blocker.id)
        wire.request("DELETE", "$task/gates/gate%2Fa")
        wire.reply("""{"ok":true}""")
        api.delete(address)
        wire.request("DELETE", task)
    }

    @Test fun taskDetailWriteRoutesPreserveExactPathsPayloadsAndErrors() = withHub { wire, connection, _ ->
        val api = HttpCoreTasksApi(connection)
        val askId = "step:s1/todo:decision@$date"
        val encodedAskPath = "$task/asks/step:s1%2Ftodo:decision@$date/answer"

        // 1. Ask answer: free text, option, decline, undo, and 409 ask_stale error
        wire.reply("""{"ask":"$askId","outcome":"answered","delivered":"pending"}""")
        val textReply = api.answerAsk(address, askId, TodoAskAnswer(text = "Proceed with rollout"), "op-text-1")
        assertEquals("answered", textReply.outcome)
        assertEquals("pending", textReply.delivered)
        val textReq = wire.request("POST", encodedAskPath)
        assertEquals("op-text-1", textReq.getHeader("X-Persona-Op-Id"))
        val textJson = textReq.json()
        assertEquals(JsonPrimitive("Proceed with rollout"), textJson["text"])
        assertEquals(setOf("text"), textJson.keys)

        wire.reply("""{"ask":"$askId","outcome":"answered"}""")
        api.answerAsk(address, askId, TodoAskAnswer(option = "Option A"), "op-opt-1")
        val optJson = wire.request("POST", encodedAskPath).json()
        assertEquals(JsonPrimitive("Option A"), optJson["option"])
        assertEquals(setOf("option"), optJson.keys)

        wire.reply("""{"ask":"$askId","outcome":"declined","receipt":"dismiss_xyz"}""")
        val declineReply = api.answerAsk(address, askId, TodoAskAnswer(outcome = TodoAskAnswerOutcome.DECLINE), "op-dec-1")
        assertEquals("declined", declineReply.outcome)
        assertEquals("dismiss_xyz", declineReply.receipt)
        assertEquals(JsonPrimitive("decline"), wire.request("POST", encodedAskPath).json()["outcome"])

        wire.reply("""{"ask":"$askId","outcome":"undone"}""")
        val undoDecline = api.answerAsk(
            address,
            askId,
            TodoAskAnswer(outcome = TodoAskAnswerOutcome.UNDO, receipt = "dismiss_xyz"),
            "op-undo-1",
        )
        assertEquals("undone", undoDecline.outcome)
        val undoReqJson = wire.request("POST", encodedAskPath).json()
        assertEquals(JsonPrimitive("undo"), undoReqJson["outcome"])
        assertEquals(JsonPrimitive("dismiss_xyz"), undoReqJson["receipt"])

        wire.reply("""{"code":"ask_stale","error":"Already handled"}""", status = 409)
        val staleErr = runCatching {
            api.answerAsk(address, askId, TodoAskAnswer(text = "Late reply"), "op-late-1")
        }.exceptionOrNull() as HubFailure
        assertEquals(409, staleErr.status)
        assertEquals("ask_stale", staleErr.code)
        wire.request("POST", encodedAskPath)

        // 2. Decisions: POST record / revise & PATCH supersedes_id (including explicit empty clear)
        wire.reply("""{"decision":{"id":"dec_1","todo_id":"task/a?","question":"Ship now?","choice":"Yes","reason":"Green CI","source":"manual"},"inserted":true}""")
        val createdDecision = api.recordDecision(
            address,
            CoreTaskDecisionInput(question = "Ship now?", choice = "Yes", reason = "Green CI"),
        )
        assertEquals("dec_1", createdDecision.decision.id)
        assertTrue(createdDecision.inserted)
        val createDecJson = wire.request("POST", "$task/decisions").json()
        assertEquals(JsonPrimitive("Ship now?"), createDecJson["question"])
        assertEquals(JsonPrimitive("Yes"), createDecJson["choice"])
        assertEquals(JsonPrimitive("Green CI"), createDecJson["reason"])
        assertFalse("supersedes_id" in createDecJson)

        wire.reply("""{"decision":{"id":"dec_2","todo_id":"task/a?","question":"Ship now?","choice":"Wait","supersedes_id":"dec_1","source":"manual"},"inserted":true}""")
        val revised = api.recordDecision(
            address,
            CoreTaskDecisionInput(question = "Ship now?", choice = "Wait", supersedesId = "dec_1"),
        )
        assertEquals("dec_1", revised.decision.supersedesId)
        assertEquals(JsonPrimitive("dec_1"), wire.request("POST", "$task/decisions").json()["supersedes_id"])

        wire.reply("""{"decision":{"id":"dec/2","todo_id":"task/a?","question":"Ship now?","choice":"Wait","supersedes_id":"","source":"manual"}}""")
        val unlinked = api.editDecisionSupersedes(address, "dec/2", "")
        assertEquals("", unlinked.supersedesId)
        val patchDecJson = wire.request("PATCH", "$task/decisions/dec%2F2").json()
        assertTrue("supersedes_id" in patchDecJson)
        assertEquals(JsonPrimitive(""), patchDecJson["supersedes_id"])

        // 3. Links: POST addLink, unsafe URL rejected before network, DELETE ?id=...
        assertTrue(
            runCatching {
                api.addLink(address, CoreTaskLinkInput(kind = "web", externalRef = "bad", url = "javascript:alert(1)"))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(wire.requests.isEmpty())

        wire.reply("""{"link":{"id":"link/1?","kind":"github_pr","role":"delivery","label":"PR 31403","url":"https://github.com/nwverse/persona/pull/31403","external_ref":"nwverse/persona#31403"}}""")
        val addedLink = api.addLink(
            address,
            CoreTaskLinkInput(
                kind = "github_pr",
                externalRef = "nwverse/persona#31403",
                role = CoreTaskLinkRole.Delivery,
                label = "PR 31403",
                url = "https://github.com/nwverse/persona/pull/31403",
            ),
        )
        assertEquals("link/1?", addedLink.id)
        val linkJson = wire.request("POST", "$task/links").json()
        assertEquals(JsonPrimitive("github_pr"), linkJson["kind"])
        assertEquals(JsonPrimitive("nwverse/persona#31403"), linkJson["external_ref"])
        assertEquals(JsonPrimitive("delivery"), linkJson["role"])
        assertEquals(JsonPrimitive("PR 31403"), linkJson["label"])
        assertEquals(JsonPrimitive("https://github.com/nwverse/persona/pull/31403"), linkJson["url"])

        wire.reply("""{"ok":true}""")
        api.removeLink(address, "link/1?")
        val removeReq = wire.request("DELETE", "$task/links")
        assertEquals("link/1?", removeReq.requestUrl!!.queryParameter("id"))

        // 4. Decision dismiss / undo dismiss + older Hub 501
        wire.reply("""{"review_at":"$date","dismissal_id":"dismiss_123"}""")
        val dismissed = api.dismissDecision(address, date)
        assertEquals("dismiss_123", dismissed.dismissalId)
        assertEquals(JsonPrimitive(date), wire.request("POST", "$task/decision-dismiss").json()["review_at"])

        wire.reply("""{"review_at":"$date"}""")
        val restored = api.undoDismissDecision(address, date, "dismiss_123")
        assertEquals(date, restored.reviewAt)
        val undoDismissJson = wire.request("POST", "$task/decision-undo-dismiss").json()
        assertEquals(JsonPrimitive(date), undoDismissJson["review_at"])
        assertEquals(JsonPrimitive("dismiss_123"), undoDismissJson["dismissal_id"])

        wire.reply("""{"error":"not implemented"}""", status = 501)
        val oldHubErr = runCatching { api.dismissDecision(address, date) }.exceptionOrNull() as HubFailure
        assertEquals(501, oldHubErr.status)
        assertNull(oldHubErr.code)
        wire.request("POST", "$task/decision-dismiss")
    }

    @Test fun taskHandoffAndAgentBindingsPreserveWirePathsPayloadsAndErrors() = withHub { wire, connection, _ ->
        val api = HttpCoreTasksApi(connection)

        // 1. Local validation rejects invalid handoff/agent arguments before hitting the wire.
        assertTrue(
            runCatching {
                api.handoff(address, CoreTaskHandoffInput(operationId = " ", launcher = "claude"))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(
            runCatching {
                api.handoff(address, CoreTaskHandoffInput(operationId = "op-1"))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(
            runCatching {
                api.handoff(address, CoreTaskHandoffInput(operationId = "op-1", tier = "review", launcher = "claude", rerun = true))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(runCatching { api.bindAgent(address, " ", "sess-1") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { api.bindAgent(address, "studio", " ") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { api.unbindAgent(address, "", "sess-1") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(wire.requests.isEmpty())

        // 2. POST /api/v1/tasks/{id}/handoffs: 200 accepted with strict payload keys only.
        wire.reply(
            """{"handoff":{"id":"ho_1","summary":"Handed to Codex","target_machine":"studio","target_model":"gpt-5.4","delivery_status":"accepted","delivered_at":"$date"}}""",
        )
        val accepted = api.handoff(
            address,
            CoreTaskHandoffInput(
                operationId = "op-handoff-1",
                machine = "studio",
                launcher = "codex",
                prompt = "Finish Android tests",
                regenerate = true,
                deferOnMissingSources = true,
            ),
        )
        assertEquals("ho_1", accepted.id)
        assertEquals(HandoffDeliveryStatus.Accepted, accepted.deliveryStatus)
        val handoffReq = wire.request("POST", "$task/handoffs").json()
        assertEquals(
            setOf("operation_id", "machine", "launcher", "prompt", "regenerate", "defer_on_missing_sources"),
            handoffReq.keys,
        )
        assertEquals(JsonPrimitive("op-handoff-1"), handoffReq["operation_id"])
        assertEquals(JsonPrimitive("studio"), handoffReq["machine"])
        assertEquals(JsonPrimitive("codex"), handoffReq["launcher"])
        assertEquals(JsonPrimitive("Finish Android tests"), handoffReq["prompt"])
        assertEquals(JsonPrimitive(true), handoffReq["regenerate"])
        assertEquals(JsonPrimitive(true), handoffReq["defer_on_missing_sources"])

        // 3. POST /api/v1/tasks/{id}/handoffs: 202 delivery_unknown decodes cleanly.
        wire.reply(
            """{"handoff":{"id":"ho_2","summary":"Launch unconfirmed","delivery_status":"unknown"},"code":"delivery_unknown"}""",
            status = 202,
        )
        val unconfirmed = api.handoff(
            address,
            CoreTaskHandoffInput(operationId = "op-handoff-2", launcher = "claude"),
        )
        assertEquals("ho_2", unconfirmed.id)
        assertEquals(HandoffDeliveryStatus.Unknown, unconfirmed.deliveryStatus)
        val minimalJson = wire.request("POST", "$task/handoffs").json()
        assertEquals(setOf("operation_id", "launcher"), minimalJson.keys)

        // 4. Handoff error status/code propagation (400, 403, 404, 409 with embedded handoff, 423, 502).
        for ((status, code, body) in listOf(
            Triple(400, "invalid_request", """{"code":"invalid_request","error":"launcher or tier is required"}"""),
            Triple(403, "read_only", """{"code":"read_only","error":"full credentials required to hand off a to-do"}"""),
            Triple(404, "todo_not_found", """{"code":"todo_not_found","error":"task not found"}"""),
            Triple(409, "missing_sources", """{"code":"missing_sources","error":"handoff deferred","handoff":{"id":"ho_3","summary":"partial"}}"""),
            Triple(423, "task_locked", """{"code":"task_locked","error":"task locked"}"""),
            Triple(502, "assistant_in_doubt", """{"code":"assistant_in_doubt","error":"gateway lost"}"""),
        )) {
            wire.reply(body, status = status)
            val err = runCatching {
                api.handoff(address, CoreTaskHandoffInput(operationId = "op-err-$status", launcher = "claude"))
            }.exceptionOrNull() as HubFailure
            assertEquals(status, err.status)
            assertEquals(code, err.code)
            wire.request("POST", "$task/handoffs")
        }

        // 5. PUT /api/v1/tasks/{id}/agents/{mid}/{sid}: exact segment encoding & 409 error.
        val mid = "studio/a?"
        val sid = "sess/1#2"
        val encodedAgentPath = "$task/agents/studio%2Fa%3F/sess%2F1%232"
        wire.reply("""{"ok":true}""")
        api.bindAgent(address, mid, sid)
        wire.request("PUT", encodedAgentPath)

        wire.reply("""{"ok":false}""")
        val badBind = runCatching { api.bindAgent(address, mid, sid) }.exceptionOrNull() as HubFailure
        assertEquals(HubError.Protocol, badBind.kind)
        wire.request("PUT", encodedAgentPath)

        wire.reply("""{"code":"agent_not_listed","error":"agent not listed"}""", status = 409)
        val notListed = runCatching { api.bindAgent(address, mid, sid) }.exceptionOrNull() as HubFailure
        assertEquals(409, notListed.status)
        assertEquals("agent_not_listed", notListed.code)
        wire.request("PUT", encodedAgentPath)

        // 6. DELETE /api/v1/tasks/{id}/agents/{mid}/{sid}: exact segment encoding & 404/403 errors.
        wire.reply("""{"ok":true}""")
        api.unbindAgent(address, mid, sid)
        wire.request("DELETE", encodedAgentPath)

        wire.reply("""{"error":"agent link not found"}""", status = 404)
        val missingLink = runCatching { api.unbindAgent(address, mid, sid) }.exceptionOrNull() as HubFailure
        assertEquals(404, missingLink.status)
        wire.request("DELETE", encodedAgentPath)

        // 7. Multi-hub secondary group suffixes (~g<8hex>) are stripped to raw machine IDs before sending.
        val namespacedMachine = "studio~g1234abcd"
        wire.reply("""{"handoff":{"id":"ho_ns","summary":"Secondary hub handoff","delivery_status":"accepted"}}""")
        api.handoff(
            address,
            CoreTaskHandoffInput(operationId = "op-ns-1", machine = namespacedMachine, launcher = "codex"),
        )
        val nsHandoffJson = wire.request("POST", "$task/handoffs").json()
        assertEquals(JsonPrimitive("studio"), nsHandoffJson["machine"])

        wire.reply("""{"ok":true}""")
        api.bindAgent(address, namespacedMachine, "sess-ns")
        wire.request("PUT", "$task/agents/studio/sess-ns")

        wire.reply("""{"ok":true}""")
        api.unbindAgent(address, namespacedMachine, "sess-ns")
        wire.request("DELETE", "$task/agents/studio/sess-ns")

        assertTrue(
            runCatching {
                api.handoff(address, CoreTaskHandoffInput(operationId = "op-ns-bad", machine = "~g1234abcd", launcher = "codex"))
            }.exceptionOrNull() is IllegalArgumentException,
        )
        assertTrue(runCatching { api.bindAgent(address, "~g1234abcd", "sess-ns") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(runCatching { api.unbindAgent(address, "~g1234abcd", "sess-ns") }.exceptionOrNull() is IllegalArgumentException)
        assertTrue(wire.requests.isEmpty())
    }

    @Test fun personalTodosUseCanonicalBucketsAndKeepExplicitClearsAndHandoffReceipts() = withHub { wire, connection, _ ->
        val api = HttpPersonalTodosApi(connection)
        wire.reply("""{"items":[$personal],"due":{"groups":[{"key":"due_today","total_count":1,"visible_count":1,"todo_ids":["todo/a?"]}]}}""")
        val page = api.list(manager)
        assertEquals(itemId, page.items.single().id)
        assertEquals(TodoBoardDueKey.DueToday, page.due?.groups?.single()?.key)
        wire.request("GET", items)
        wire.reply(personalReply)
        assertEquals(TaskAddress(manager, TaskID("prepare")), api.detail(manager, itemId).linkedTasks.single().address(manager))
        wire.request("GET", item)
        wire.reply(personalReply, status = 201)
        api.create(manager, PersonalTodoCreate("Book tickets", plan = PersonalTodoPlan(priority = PersonalTodoPriority.High)))
        val create = wire.request("POST", items).json()
        assertEquals(JsonPrimitive("Book tickets"), create["title"])
        assertEquals(JsonPrimitive("high"), create["priority"])
        wire.reply(personalReply)
        api.patch(manager, itemId, PersonalTodoPatch(done = false, plan = PersonalTodoPlan(
            dueDate = FieldUpdate.Clear, remindAt = FieldUpdate.Clear, checklist = emptyList(),
        )))
        val patch = wire.request("PATCH", item).json()
        assertEquals(JsonNull, patch["due_date"])
        assertEquals(JsonNull, patch["remind_at"])
        assertFalse("due_at" in patch)
        assertTrue(patch.getValue("checklist").jsonArray.isEmpty())
        assertEquals(JsonPrimitive(false), patch["done"])

        wire.reply(personalReply)
        api.markSomeday(manager, itemId, date)
        assertEquals(JsonPrimitive(date), wire.request("PUT", "$item/someday").json()["until"])
        wire.reply(personalReply)
        api.clearSomeday(manager, itemId)
        wire.request("DELETE", "$item/someday")
        wire.reply(personalReply)
        api.restore(manager, itemId)
        wire.request("PUT", "$item/restored")

        wire.reply("""{"time_zone":"Asia/Tokyo","entries":[{"id":"todo/a?","title":"Book tickets","day":"2026-12-08",
            "all_day":true,"done":false,"reminding":false,"schedule_only":true}]}""")
        val calendar = api.calendar(manager, PersonalTodoCalendarQuery(LocalDate.parse("2026-12-08"), LocalDate.parse("2026-12-09"), true))
        assertTrue(calendar.entries.single().scheduleOnly)
        val params = wire.request("GET", "/api/v1/modules/personal-todos/calendar").requestUrl!!
        assertEquals("2026-12-08", params.queryParameter("from"))
        assertEquals("2026-12-09", params.queryParameter("to"))
        assertEquals("true", params.queryParameter("show_done"))

        wire.reply("""{"task_id":"prepare"}""")
        assertEquals(TaskAddress(manager, TaskID("prepare")), api.delegate(manager, itemId))
        wire.request("POST", "$item/delegate")
        wire.reply("""{"main":null,"targets":[],"presets":[{"id":"handle","title":"Handle","ask":"Please handle this"}],"more":0}""")
        assertEquals("Handle", api.handoffOffers(manager, itemId, allConversations = true).presets.single().title)
        assertEquals("all", wire.request("GET", "$item/handoff").requestUrl!!.queryParameter("handoff_conversations"))
        val session = PersonalTodoSession(MachineID("computer"), SessionID("chat"))
        val receipt = """{"item":$personal,"session":{"machine_id":"computer","session_id":"chat"},"reused":true}"""
        wire.reply(receipt)
        assertTrue(api.handoff(manager, itemId, PersonalTodoHandoffInput.SendToMain("Please handle this", "handoff-one")).reused)
        val send = wire.request("POST", "$item/handoff").json()
        assertEquals(JsonPrimitive("handoff-one"), send["client_id"])
        assertEquals(JsonPrimitive("Please handle this"), send["text"])
        wire.reply(receipt)
        val record = PersonalTodoHandoffInput.Record(session, PersonalTodoHandoffInput.Record.Kind.Agent, "Work", "handoff-two")
        assertEquals(session, api.handoff(manager, itemId, record).session)
        val registered = wire.request("POST", "$item/handoff").json()
        assertEquals(JsonPrimitive("agent"), registered["kind"])
        assertEquals(JsonPrimitive("chat"), registered.getValue("session").jsonObject["session_id"])
        assertFalse("text" in registered)

        wire.reply(status = 204)
        api.delete(manager, itemId)
        wire.request("DELETE", item)
    }

    @Test fun personalTodosEncodeDueAtRemindAtClearAndSomedayUntil() = withHub { wire, connection, _ ->
        val api = HttpPersonalTodosApi(connection)
        wire.reply(personalReply, status = 201)
        api.create(
            manager,
            PersonalTodoCreate(
                title = "Renew passport",
                plan = PersonalTodoPlan(
                    dueAt = FieldUpdate.Set("2026-12-15T10:30:00Z"),
                    remindAt = FieldUpdate.Set("2026-12-15T09:30:00Z"),
                ),
            ),
        )
        val create = wire.request("POST", items).json()
        assertEquals(JsonPrimitive("2026-12-15T10:30:00Z"), create["due_at"])
        assertEquals(JsonPrimitive("2026-12-15T09:30:00Z"), create["remind_at"])
        assertFalse("due_date" in create)

        wire.reply(personalReply)
        api.patch(
            manager,
            itemId,
            PersonalTodoPatch(
                plan = PersonalTodoPlan(
                    dueDate = FieldUpdate.Set("2026-12-16"),
                    remindAt = FieldUpdate.Clear,
                ),
            ),
        )
        val toAllDay = wire.request("PATCH", item).json()
        assertEquals(JsonPrimitive("2026-12-16"), toAllDay["due_date"])
        assertFalse("due_at" in toAllDay)
        assertEquals(JsonNull, toAllDay["remind_at"])

        wire.reply(personalReply)
        api.markSomeday(manager, itemId, until = null)
        assertFalse("until" in wire.request("PUT", "$item/someday").json())

        wire.reply(personalReply)
        api.markSomeday(manager, itemId, until = "2026-12-20T00:00:00Z")
        assertEquals(JsonPrimitive("2026-12-20T00:00:00Z"), wire.request("PUT", "$item/someday").json()["until"])
    }

    @Test fun moduleSwitchKeepsSavedAndRunningStateSeparate() = withHub { wire, connection, _ ->
        val api = HttpAssistantModulesApi(connection)
        val path = "/api/v1/assistant/modules"
        wire.reply("""{"enabled":[],"disabled":["personal-todos"],"loaded":[],"opt_in":["personal-todos"],"restart_required":false}""")
        assertFalse(api.modules(manager).isOn(PersonalTodosModule.ID))
        wire.request("GET", path)
        wire.reply("""{"enabled":["personal-todos"],"disabled":[],"loaded":[],"opt_in":["personal-todos"],"restart_required":true}""")
        val pending = api.setModuleEnabled(manager, PersonalTodosModule.ID, enabled = true)
        assertTrue(pending.isOn(PersonalTodosModule.ID))
        assertTrue(pending.restartRequired)
        assertFalse(PersonalTodosModule.ID in pending.loaded)
        val enable = wire.request("PUT", path).json()
        assertEquals(JsonPrimitive("personal-todos"), enable["module"])
        assertEquals(JsonPrimitive("enabled"), enable["state"])
        wire.reply("""{"enabled":[],"disabled":["personal-todos"],"loaded":["personal-todos"],"restart_required":true}""")
        val disabled = api.setModuleEnabled(manager, PersonalTodosModule.ID, enabled = false)
        assertFalse(disabled.isOn(PersonalTodosModule.ID))
        assertTrue(PersonalTodosModule.ID in disabled.loaded)
        assertEquals(JsonPrimitive("disabled"), wire.request("PUT", path).json()["state"])
    }

    @Test fun scopedProfileWritesCarryFalseAndExplicitNull() = withHub { wire, connection, hub ->
        val management = HttpAssistantManagement(hub.endpoint("lan").url, "fixture-device", connection.http.client)
            .forManager(manager.raw)
        val path = "/api/v1/assistant"
        wire.reply("""{"manager":"work","tasks_kernel":false}""")
        assertFalse(management.config().tasksKernelEnabled)
        wire.request("GET", path)
        wire.reply("""{"manager":"work","tasks_kernel":true}""")
        assertTrue(management.updateConfig(AssistantConfigUpdate(tasksKernel = FieldUpdate.Clear, expectedTasksKernel = false)).tasksKernelEnabled)
        val reset = wire.request("PUT", path).json()
        assertEquals(JsonNull, reset["tasks_kernel"])
        assertEquals(JsonPrimitive(false), reset["expected_tasks_kernel"])
        wire.reply("""{"code":"configuration_conflict","error":"Setting changed"}""", status = 409)
        val update = AssistantConfigUpdate(tasksKernel = FieldUpdate.Set(false), expectedTasksKernel = true)
        val error = runCatching { management.updateConfig(update) }.exceptionOrNull()
        assertNotNull(error)
        assertTrue(isAssistantConfigurationConflict(checkNotNull(error)))
        val off = wire.request("PUT", path).json()
        assertEquals(JsonPrimitive(false), off["tasks_kernel"])
        assertEquals(JsonPrimitive(true), off["expected_tasks_kernel"])
    }

    private fun RecordedRequest.json() = JsonCodec.parseToJsonElement(body.readUtf8()).jsonObject

    private fun withHub(block: suspend (Wire, OkHttpHubConnection, LoopbackHub) -> Unit) = runBlocking {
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
                withContext(RequestManager("elsewhere")) { block(wire, connection, hub) }
            }
        }
    }

    private inner class Wire {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()

        fun reply(body: String = "", status: Int = 200, etag: String? = null, revision: String? = null) {
            responses.add(MockResponse().setResponseCode(status).setBody(body).apply {
                etag?.let { setHeader("ETag", it) }
                revision?.let { setHeader("X-Persona-Tasks-Revision", it) }
            })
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
