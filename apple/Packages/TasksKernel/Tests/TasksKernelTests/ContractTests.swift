import Foundation
import PersonaWire
import PersonalTodos
import TasksKernel
import Testing

@Test func rosterDistinguishesReadOnlyFromSettingsAndOtherManagers() throws {
    let roster = try JSONDecoder().decode(TaskManagerRoster.self, from: Data("""
    {"default":"primary","managers":[
        {"id":"primary","online":true,"tasks_contracts_v1":true,"module_features":["modules"]},
        {"id":"secondary","online":true,"module_features":["modules","module.personal-todos"]},
        {"id":"away","online":false}
    ]}
    """.utf8))
    let discovery = TasksDiscovery(
        helloFeatures: ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.personal-todos"],
        roster: roster
    )

    #expect(discovery.core(for: .manager(TaskManagerID("primary"))) == .readOnly)
    #expect(discovery.core(for: .manager(TaskManagerID("secondary"))) == .unavailable)
    #expect(discovery.core(for: .manager(TaskManagerID("away"))) == .offline)
    #expect(discovery.core(for: .all) == .unavailable)
    #expect(discovery.personalTodos(for: TaskManagerID("primary")) == .unavailable)
    #expect(discovery.personalTodos(for: TaskManagerID("secondary")) == .available)
}

@Test func discoveryUsesHelloForFleetAndDefaultModuleFallbackOnly() throws {
    let empty = TasksDiscovery()
    #expect(empty.core(for: .all) == .unannounced)
    let features: Set<String> = ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.personal-todos"]
    let initial = TasksDiscovery(helloFeatures: features)
    #expect(initial.core(for: .all) == .readWrite)
    #expect(initial.core(for: .manager(primary)) == .unannounced)
    let roster = try JSONDecoder().decode(TaskManagerRoster.self, from: Data("""
    {"default":"primary","managers":[
        {"id":"primary","online":true,"tasks_contracts_v1":true,"tasks_write_routes_v1":true,"tasks_inbox_v1":true},
        {"id":"secondary","online":true,"tasks_contracts_v1":true},
        {"id":"away","online":false}
    ]}
    """.utf8))
    let live = TasksDiscovery(helloFeatures: features, roster: roster)
    #expect(live.core(for: .all) == .readOnly)
    #expect(live.supportsInbox(for: primary))
    #expect(!live.supportsInbox(for: secondary))
    #expect(live.personalTodos(for: primary) == .available)
    #expect(live.personalTodos(for: secondary) == .unannounced)
    #expect(live.personalTodos(for: TaskManagerID("away")) == .offline)
}

/// The managers' search (#24893) is the roster's to say, per manager and for a merged read every online one's; never
/// the hello's, which an older hub may fill from a newer default manager.
@Test func searchFollowsTheRosterEntriesNotTheHello() throws {
    let hello: Set<String> = ["tasks_contracts_v1", "tasks_search_v1"]
    #expect(!TasksDiscovery(helloFeatures: hello).searches(.all))
    let roster = try JSONDecoder().decode(TaskManagerRoster.self, from: Data("""
    {"default":"primary","managers":[
        {"id":"primary","online":true,"tasks_contracts_v1":true,"tasks_search_v1":true},
        {"id":"secondary","online":true,"tasks_contracts_v1":true},
        {"id":"away","online":false,"tasks_search_v1":true}
    ]}
    """.utf8))
    let mixed = TasksDiscovery(helloFeatures: hello, roster: roster)
    #expect(mixed.searches(.manager(primary)))
    #expect(!mixed.searches(.manager(secondary)))
    #expect(!mixed.searches(.manager(TaskManagerID("away"))))
    #expect(!mixed.searches(.all))
    let alone = try JSONDecoder().decode(TaskManagerRoster.self, from: Data("""
    {"default":"primary","managers":[{"id":"primary","online":true,"tasks_contracts_v1":true,"tasks_search_v1":true},
        {"id":"away","online":false}]}
    """.utf8))
    #expect(TasksDiscovery(roster: alone).searches(.all))
}

@Test func readsRosterAndManagerScopedLabsWithoutSendingUnsupportedCAS() async throws {
    let hub = StubHub([
        StubResponse(json: #"{"default":"primary","managers":[{"id":"primary","online":true}]}"#),
        StubResponse(json: #"{"tasks_kernel":false}"#),
        StubResponse(json: #"{"tasks_kernel":true}"#),
        StubResponse(json: "{}"),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    #expect(try await client.roster().defaultManager == primary)
    #expect(try await client.settings(for: primary).experiment == .disabled)
    #expect(try await client.setExperiment(enabled: true, for: primary).experiment == .enabled)
    #expect(try await client.settings(for: secondary).experiment == .unsupported)
    let requests = await hub.requests
    #expect(requests.map { $0.url?.path } == ["/api/v1/managers", "/api/v1/assistant", "/api/v1/assistant", "/api/v1/assistant"])
    #expect(requests.map { $0.value(forHTTPHeaderField: "X-Persona-Manager") } == [nil, "primary", "primary", "secondary"])
    #expect(requests[2].httpMethod == "PUT")
    #expect(try jsonBody(requests[2]) as? [String: Bool] == ["tasks_kernel": true])
}

@Test func pageCursorAndWeakETagAreOpaqueAndNotInterchanged() async throws {
    let etag = #"W/"page-1""#
    let revision = #"W/"revision-1""#
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "next+/=", revision: revision, etag: etag),
        StubResponse(status: 304, headers: ["X-Persona-Tasks-Revision": revision], json: "unused"),
        taskPage([], revision: revision, etag: "page-2"),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    let scope = TaskScope.manager(primary)
    let first = try await client.list(scope: scope, filter: .needsYou, limit: 20)
    guard case .updated(let page, let validators) = first else { Issue.record("Missing first page"); return }
    #expect(page.tasks.first?.phase == .needsYou)
    #expect(page.counts.open == 42)
    #expect(validators.etag == etag)
    #expect(validators.revision?.value == revision)
    let unchanged = try await client.list(scope: scope, filter: .needsYou, limit: 20, ifNoneMatch: etag)
    guard case .notModified(let retained) = unchanged else { Issue.record("Missing 304 result"); return }
    #expect(retained == validators)
    let next = try await client.list(scope: scope, filter: .needsYou, limit: 20, cursor: page.nextCursor)
    guard case .updated(let nextPage, _) = next else { Issue.record("Missing continuation"); return }
    #expect(nextPage.nextCursor == nil)
    let requests = await hub.requests
    #expect(try requestQuery(requests[0]) == ["filter": "needs_you", "limit": "20"])
    #expect(requests[1].value(forHTTPHeaderField: "If-None-Match") == etag)
    #expect(requests[2].value(forHTTPHeaderField: "If-None-Match") == nil)
    #expect(try requestQuery(requests[2]) == ["filter": "needs_you", "limit": "20", "cursor": "next+/="])
    #expect(requests[2].url?.absoluteString.contains("next%2B") == true)
}

@Test func revisionConflictStopsTheWriteAndAValidatedWriteUsesTheCorePayload() async throws {
    let hub = StubHub([
        revised("rev-1"),
        revised("rev-2"),
        StubResponse(status: 304, headers: ["ETag": "rev-2", "X-Persona-Tasks-Revision": "rev-2"]),
        StubResponse(json: """
        {"task":{"id":"item-1","manager":"primary","title":"Renamed","notes":"","quiet":false,
        "created_at":"\(stamp)","updated_at":"\(stamp)"}}
        """),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    let initial = try await client.revision(scope: .manager(primary))
    guard case .updated(let expected, _) = initial else { Issue.record("Missing revision"); return }
    let current: TaskRevision
    do {
        _ = try await client.edit(CoreTaskEdit(title: "Renamed"), at: coreAddress, expected: expected)
        Issue.record("An expired revision allowed a write")
        return
    } catch TaskRequestError.revisionConflict(let before, let after) {
        #expect(before == expected)
        #expect(after.value == "rev-2")
        current = after
    }
    #expect(await hub.requests.map(\.httpMethod) == ["GET", "GET"])
    let written = try await client.edit(CoreTaskEdit(title: "Renamed", done: false), at: coreAddress, expected: current)
    #expect(written.title.rawValue == "Renamed")
    let requests = await hub.requests
    #expect(requests.map(\.httpMethod) == ["GET", "GET", "GET", "PATCH"])
    #expect(requests[1].url?.path == "/api/v1/tasks/revision")
    #expect(requests[1].value(forHTTPHeaderField: "If-None-Match") == "rev-1")
    #expect(requests[2].value(forHTTPHeaderField: "If-None-Match") == "rev-2")
    #expect(requests[3].value(forHTTPHeaderField: "If-Match") == nil)
    #expect(requests[3].value(forHTTPHeaderField: "X-Persona-Manager") == "primary")
    #expect(try jsonBody(requests[3])["done"] as? Bool == false)
}

@Test func aggregateRevisionCannotAuthorizeAnIndividualWrite() async throws {
    let hub = StubHub([revised("aggregate")])
    let client = CoreTasksClient(transport: hub.transport)
    guard case .updated(let revision, _) = try await client.revision(scope: .all) else {
        Issue.record("Missing aggregate revision")
        return
    }
    await #expect(throws: TaskRequestError.invalidRevisionScope) {
        try await client.delete(coreAddress, expected: revision)
    }
    let requests = await hub.requests
    #expect(requests.count == 1)
    #expect(requests.first?.value(forHTTPHeaderField: "X-Persona-Manager") == nil)
}

@Test func codedTaskErrorsKeepTheirStatusAndMeaning() async throws {
    let hub = StubHub([
        StubResponse(status: 404, json: #"{"code":"task_not_found","error":"Task not found"}"#),
        StubResponse(status: 404, json: "Not found"),
        StubResponse(status: 409, json: #"{"code":"task_revision_unavailable","error":"Try again"}"#),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    for expected in [true, false] {
        do {
            _ = try await client.detail(coreAddress)
            Issue.record("Expected detail to fail")
        } catch let error as TaskRequestError {
            #expect(error.isTaskNotFound == expected)
        }
    }
    await #expect(throws: TaskRequestError.http(status: 409, code: "task_revision_unavailable", message: "Try again")) {
        try await client.revision(scope: .manager(primary))
    }
}

@Test func coreColdReadsUseOwnerScopedPathsAndPreserveFutureTimelineKinds() async throws {
    let hub = StubHub([
        taskDetail("older", manager: secondary),
        StubResponse(json: """
        {"id":"older","manager":"secondary","events":[{"kind":"future_kind","at":"\(stamp)",
        "cause_ref":{"kind":"task","id":"item-1"}}]}
        """),
        StubResponse(json: "image-bytes"),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    let address = TaskAddress(manager: secondary, id: TaskID("older"))
    let value = try await client.detail(address)
    #expect(value.task.summary.id == address.id)
    #expect(value.task.stageKind == "code")
    #expect(value.task.context.brief?["goal"]?.string == "Review the draft")
    let timeline = try await client.timeline(address)
    #expect(timeline.events.first?.kind == .unknown("future_kind"))
    #expect(timeline.events.first?.causeRef?.id == "item-1")
    #expect(try await client.image("image/one", in: address) == Data("image-bytes".utf8))
    let requests = await hub.requests
    #expect(requests.map { $0.value(forHTTPHeaderField: "X-Persona-Manager") } == ["secondary", "secondary", "secondary"])
    #expect(requests[2].url?.absoluteString.hasSuffix("/tasks/older/images/image%2Fone") == true)
}

@Test func concurrentCoreWritesToTheSameManagerCannotPassTheSamePreflight() async throws {
    let hub = PausedHub()
    let client = CoreTasksClient(transport: hub.transport)
    let read = Task { try await client.revision(scope: .manager(primary)) }
    _ = await hub.waitForRequest()
    try await hub.reply(revised("rev-1"))
    guard case .updated(let expected, _) = try await read.value else {
        Issue.record("Missing initial revision")
        return
    }

    let deletion = Task { try await client.delete(coreAddress, expected: expected) }
    let preflight = await hub.waitForRequest()
    #expect(preflight.url?.path == "/api/v1/tasks/revision")
    await #expect(throws: TaskRequestError.writeInProgress) {
        try await client.edit(CoreTaskEdit(title: "Late edit"), at: coreAddress, expected: expected)
    }
    try await hub.reply(StubResponse(status: 304, headers: ["X-Persona-Tasks-Revision": "rev-1"]))
    let request = await hub.waitForRequest()
    #expect(request.url?.path == "/api/v1/tasks/item-1")
    #expect(request.httpMethod == "DELETE")
    try await hub.reply(StubResponse(json: #"{"ok":true}"#))
    try await deletion.value
}

@Test func coreCreateUsesTheCallersStableOperationID() async throws {
    let hub = StubHub([
        StubResponse(status: 503, json: #"{"code":"assistant_offline"}"#),
        StubResponse(status: 201, json: """
        {"task":{"id":"item-1","manager":"primary","title":"Review the draft","notes":"","quiet":false,
        "created_at":"\(stamp)","updated_at":"\(stamp)"}}
        """),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    let input = CoreTaskCreate(title: "Review the draft")
    await #expect(throws: TaskRequestError.http(status: 503, code: "assistant_offline", message: nil)) {
        try await client.create(input, for: primary, operationID: "create-once")
    }
    #expect(try await client.create(input, for: primary, operationID: "create-once").id == coreAddress.id)
    let requests = await hub.requests
    #expect(requests.map { $0.value(forHTTPHeaderField: "X-Persona-Op-Id") } == ["create-once", "create-once"])
    #expect(try jsonBody(requests[1]) as? [String: String] == ["title": "Review the draft"])
}

/// Blockers (#26743): adding one posts its kind and target on the task's manager and reads back the hub's record with
/// the blocking task's title; marking one done and removing one go to that gate; the page's gates decode typed, an
/// unreadable one left out, with the tasks it blocks.
@Test func blockerWritesUseTheTasksGatesAndThePageReadsThemTyped() async throws {
    let hub = StubHub([
        StubResponse(json: """
        {"gate":{"id":"blk_1","kind":"todo_done","target":"item-0","state":"active","edge_epoch":1,
        "created_at":"\(stamp)","updated_at":"\(stamp)","target_title":"Organize the test data","target_status":"done"}}
        """),
        StubResponse(json: #"{"ok":true}"#),
        StubResponse(json: #"{"ok":true}"#),
        StubResponse(json: """
        {"task":{"id":"item-1","manager":"primary","title":"Review the draft","phase":"waiting","updated_at":"\(stamp)",
        "notes":"","created_at":"\(stamp)","quiet":false,"agents":[]},"criteria":[],"rounds":[],"decisions":[],
        "gates":[{"id":"blk_1","kind":"manual_wait","target":"Legal sign-off","state":"active"},{"id":"blk_2"}],
        "blocks":[{"id":"item-2","title":"Publish the draft"}]}
        """),
    ])
    let client = CoreTasksClient(transport: hub.transport)
    let gate = try await client.addGate(.task(TaskID("item-0")), to: coreAddress)
    #expect(gate.kind == .todoDone && gate.targetTitle == "Organize the test data" && gate.targetStatus == .done)
    try await client.finishGate("blk 1", done: true, at: coreAddress)
    try await client.finishGate("blk_1", done: false, at: coreAddress)
    let detail = try await client.detail(coreAddress)
    #expect(detail.activeGates.map(\.kind) == [.manual])
    #expect(detail.blocks?.map(\.title) == ["Publish the draft"])

    let requests = await hub.requests
    #expect(requests.map { $0.httpMethod } == ["POST", "POST", "DELETE", "GET"])
    #expect(requests.map { $0.url?.path } == ["/api/v1/tasks/item-1/gates", "/api/v1/tasks/item-1/gates/blk 1/satisfy",
                                              "/api/v1/tasks/item-1/gates/blk_1", "/api/v1/tasks/item-1"])
    #expect(requests[1].url?.absoluteString.hasSuffix("/gates/blk%201/satisfy") == true)
    #expect(requests.allSatisfy { $0.value(forHTTPHeaderField: "X-Persona-Manager") == "primary" })
    #expect(try jsonBody(requests[0]) as? [String: String] == ["kind": "todo_done", "target": "item-0"])
    #expect(CoreTaskGateInput.manual("  Legal sign-off ") == .manual("Legal sign-off"))
}
