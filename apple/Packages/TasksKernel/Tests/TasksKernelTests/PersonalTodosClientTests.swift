import Foundation
import PersonaWire
import PersonalTodos
import TasksKernel
import Testing

@Test func personalCRUDAndSchedulingPreserveClearVersusOmission() async throws {
    let item = StubResponse(json: #"{"item":\#(personalRow())}"#)
    let hub = StubHub([item, item, item, item, item, StubResponse(status: 204)])
    let client = PersonalTodosClient(transport: hub.transport, manager: secondary)
    _ = try await client.create(PersonalTodoCreate(title: "Buy a notebook", plan: .init(dueDate: .set("2026-01-13"))))
    _ = try await client.edit(personalID, PersonalTodoEdit(
        done: false, plan: .init(dueAt: .clear, remindAt: .set(stamp), priority: .normal, section: "", checklist: [])
    ))
    _ = try await client.markSomeday(personalID, until: stamp)
    _ = try await client.clearSomeday(personalID)
    _ = try await client.restore(personalID)
    try await client.delete(personalID)

    let requests = await hub.requests
    let prefix = "/api/v1/modules/personal-todos/items"
    #expect(requests.map(\.httpMethod) == ["POST", "PATCH", "PUT", "DELETE", "PUT", "DELETE"])
    #expect(requests.map { $0.url?.path } == [
        prefix, prefix + "/item-1", prefix + "/item-1/someday", prefix + "/item-1/someday",
        prefix + "/item-1/restored", prefix + "/item-1",
    ])
    #expect(requests.allSatisfy { $0.value(forHTTPHeaderField: "X-Persona-Manager") == "secondary" })
    let create = try jsonBody(requests[0])
    #expect(create["title"] as? String == "Buy a notebook")
    #expect(create["due_date"] as? String == "2026-01-13")
    let edit = try jsonBody(requests[1])
    #expect(edit["done"] as? Bool == false)
    #expect(edit["due_at"] is NSNull)
    #expect(edit["due_date"] == nil)
    #expect(edit["remind_at"] as? String == stamp)
    #expect(edit["priority"] as? String == "")
    #expect(edit["section"] as? String == "")
    #expect((edit["checklist"] as? [Any])?.isEmpty == true)
    #expect(try jsonBody(requests[2])["until"] as? String == stamp)
}

@Test func personalCalendarImportAndDelegationUseModuleContracts() async throws {
    let hub = StubHub([
        StubResponse(json: """
        {"time_zone":"UTC","entries":[{"id":"item-1","title":"Buy a notebook","day":"2026-01-13","all_day":true,
        "done":false,"reminding":true}]}
        """),
        StubResponse(json: #"{"created":1,"updated":0,"unchanged":0,"skipped":0}"#),
        StubResponse(json: #"{"task_id":"task-2"}"#),
    ])
    let client = PersonalTodosClient(transport: hub.transport, manager: secondary)
    let calendar = try await client.calendar(from: "2026-01-12", to: "2026-01-14", showDone: true)
    #expect(calendar.entries.first?.day == "2026-01-13")
    #expect(calendar.entries.first?.allDay == true)
    #expect(try await client.importReminders([PersonalReminderImport(externalID: "reminder-1", title: "Buy a notebook")]).created == 1)
    let address = try await client.delegate(personalID)
    #expect(address == TaskAddress(manager: secondary, id: TaskID("task-2")))
    let requests = await hub.requests
    #expect(try requestQuery(requests[0]) == ["from": "2026-01-12", "to": "2026-01-14", "show_done": "true"])
    #expect(requests[1].url?.path == "/api/v1/modules/personal-todos/import/reminders")
    #expect((try jsonBody(requests[1])["items"] as? [[String: String]])?.first?["external_id"] == "reminder-1")
    #expect(requests[2].url?.path == "/api/v1/modules/personal-todos/items/item-1/delegate")
}

@Test func personalHandoffDistinguishesSendingFromRecordingAndPreservesOperationIDs() async throws {
    let session = #"{"machine_id":"machine-1","session_id":"session-1"}"#
    let result = StubResponse(json: #"{"item":\#(personalRow()),"session":\#(session),"reused":true}"#)
    let hub = StubHub([
        StubResponse(json: #"{"main":null,"presets":[{"id":"handle","title":"Help","ask":"Help with this"}],"targets":[],"more":0}"#),
        result,
        result,
    ])
    let client = PersonalTodosClient(transport: hub.transport, manager: primary)
    let offers = try await client.handoffOffers(personalID, allConversations: true)
    #expect(offers.main == nil)
    #expect(offers.presets.first?.ask == "Help with this")
    let sent = try await client.sendToMain(personalID, text: "Help with this", clientID: "op-1")
    #expect(sent.reused)
    _ = try await client.recordHandoff(personalID, to: sent.session, kind: .agent, title: "Draft", clientID: "op-2")
    let requests = await hub.requests
    #expect(try requestQuery(requests[0]) == ["handoff_conversations": "all"])
    #expect(requests.map(\.httpMethod) == ["GET", "POST", "POST"])
    #expect(try jsonBody(requests[1]) as? [String: String] == ["client_id": "op-1", "text": "Help with this"])
    let recorded = try jsonBody(requests[2])
    #expect(recorded["text"] == nil)
    #expect(recorded["client_id"] as? String == "op-2")
    #expect(recorded["kind"] as? String == "agent")
    #expect((recorded["session"] as? [String: String])?["session_id"] == "session-1")
}

/// The list's `due` (#24893): the module's buckets in the To-dos board's shape, read beside the items; a module
/// without it leaves it nil, and the store keeps the pair from one read.
@MainActor
@Test func personalListReadsDueBesideTheItems() async throws {
    let due = #"{"groups":[{"key":"overdue","total_count":1,"visible_count":1,"todo_ids":["item-1"]},{"key":"due_today","total_count":0,"visible_count":0,"todo_ids":[]},{"key":"later","total_count":0,"visible_count":0,"todo_ids":[]}],"next_boundary":"2026-12-08T18:00:00+08:00","zone":"Asia/Shanghai"}"#
    let hub = StubHub([
        StubResponse(json: #"{"items":[\#(personalRow())],"due":\#(due)}"#),
        StubResponse(json: #"{"items":[\#(personalRow())]}"#),
    ])
    let client = PersonalTodosClient(transport: hub.transport, manager: secondary)
    let page = try await client.page()
    #expect(page.items.count == 1)
    #expect(page.due?.groups.map(\.key) == TodoBoardDueKey.all)
    #expect(page.due?.groups.first?.todoIds.map(\.rawValue) == ["item-1"])
    #expect(page.due?.nextBoundary == "2026-12-08T18:00:00+08:00")
    let store = PersonalTodosStore(client: client)
    await store.send(.refresh)
    #expect(store.due == nil)
    #expect(store.list.value?.count == 1)
}
