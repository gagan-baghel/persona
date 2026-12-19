import PersonaWire
import TasksKernel
import TaskWorkspace
import Testing

@MainActor
@Test func workspaceStoreRequestsOnlyWhenTheManagerAnnouncesTheModule() async throws {
    let hub = StubHub([workspaceBoard()])
    let store = TaskWorkspaceStore(client: TaskWorkspaceClient(transport: hub.transport, manager: primary))
    let move = TaskWorkspaceReorganizeRequest(ids: [TaskID("task-1")], directionID: ConversationID("review"))

    #expect(store.access == .unannounced)
    await store.send(.refresh)
    await store.send(.reorganize(move))
    #expect(await hub.requests.isEmpty)

    await store.send(.setDiscovery(try workspaceDiscovery()))
    #expect(store.access == .available)
    await store.send(.refresh)
    #expect(store.board.value?.counts.openTotal == 42)

    await store.send(.setDiscovery(try workspaceDiscovery(enabled: false)))
    #expect(store.access == .unavailable)
    await store.send(.refresh)
    await store.send(.reorganize(move))
    #expect(await hub.requests.count == 1)
    guard case .idle = store.board, case .idle = store.reorganization else {
        Issue.record("The disabled module kept active state")
        return
    }
}

@MainActor
@Test func workspaceStoreKeepsOnlyThePreviousBoardForTheSameQuery() async throws {
    let unavailable = StubResponse(status: 503, json: "Service Unavailable")
    let hub = StubHub([workspaceBoard(), unavailable, workspaceBoard(direction: "review"), unavailable])
    let store = TaskWorkspaceStore(
        client: TaskWorkspaceClient(transport: hub.transport, manager: primary), discovery: try workspaceDiscovery()
    )

    await store.send(.refresh)
    let query = TaskWorkspaceBoardQuery(direction: ConversationID("review"))
    await store.send(.setQuery(query))
    guard case .failed(let error as TaskRequestError, let previous) = store.board else {
        Issue.record("The failed filter request was not surfaced")
        return
    }
    #expect(error == .http(status: 503, code: nil, message: nil))
    #expect(previous == nil)
    await store.send(.refresh)
    await store.send(.setQuery(query))
    await store.send(.refresh)
    guard case .failed(_, let sameQueryBoard) = store.board else {
        Issue.record("The failed refresh was not surfaced")
        return
    }
    #expect(sameQueryBoard?.directionGroups.first?.directionId == ConversationID("review"))
    let requests = await hub.requests
    let queries = try requests.map(requestQuery)
    #expect(queries == [[:], ["direction": "review"], ["direction": "review"], ["direction": "review"]])
}

@MainActor
@Test(arguments: [false, true])
func workspaceStoreRollsBackAnOptimisticMoveWhenRejectedOrCancelled(cancel: Bool) async throws {
    let hub = PausedHub()
    let store = TaskWorkspaceStore(
        client: TaskWorkspaceClient(transport: hub.transport, manager: primary), discovery: try workspaceDiscovery()
    )
    let read = Task { await store.send(.refresh) }
    _ = await hub.waitForRequest()
    try await hub.reply(workspaceBoard())
    await read.value

    let taskID = TaskID("task-1")
    let move = TaskWorkspaceReorganizeRequest(ids: [taskID], directionID: ConversationID(""))
    let write = Task { await store.send(.reorganize(move)) }
    let request = await hub.waitForRequest()
    #expect(request.httpMethod == "POST")
    #expect(store.reorganization.isLoading)
    #expect(store.directionOverride(for: taskID) == ConversationID(""))
    #expect(store.board.value?.directionGroups.first?.directionId == ConversationID("release"))

    if cancel { write.cancel() }
    try await hub.reply(StubResponse(status: 409, json: #"{"code":"conflict","error":"Task changed while being moved"}"#))
    await write.value
    #expect(store.directionOverride(for: taskID) == nil)
    #expect(store.board.value?.counts.openTotal == 42)
    if cancel {
        guard case .idle = store.reorganization else { Issue.record("A canceled move left a result"); return }
    } else {
        guard case .failed(let error as TaskRequestError, _) = store.reorganization else {
            Issue.record("The rejected move did not report its error")
            return
        }
        #expect(error == .http(status: 409, code: "conflict", message: "Task changed while being moved"))
    }
}

@MainActor
@Test func workspaceStoreKeepsTheWriteReceiptIfTheBoardRefreshFails() async throws {
    let hub = StubHub([
        workspaceBoard(),
        StubResponse(json: """
        {"updated":[{"id":"task-1","title":"Publish the draft","part_of":"","direction_id":"review"},
                    {"id":"child-1","title":"Review","part_of":"task-1","direction_id":"review"}]}
        """),
        StubResponse(status: 503, json: "Service Unavailable"),
        StubResponse(status: 404, json: #"{"code":"not_found","error":"Task not found"}"#),
        workspaceBoard(direction: "review"),
    ])
    let store = TaskWorkspaceStore(
        client: TaskWorkspaceClient(transport: hub.transport, manager: primary), discovery: try workspaceDiscovery()
    )
    let taskID = TaskID("task-1")
    let childID = TaskID("child-1")
    await store.send(.refresh)
    await store.send(.reorganize(TaskWorkspaceReorganizeRequest(
        ids: [taskID], directionID: ConversationID(" review "), includeChildren: true
    )))

    #expect(store.reorganization.value?.updated.map(\.id) == [taskID, childID])
    #expect(store.directionOverride(for: taskID) == ConversationID("review"))
    #expect(store.directionOverride(for: childID) == ConversationID("review"))
    guard case .failed(_, let previous) = store.board else { Issue.record("The refresh error was lost"); return }
    #expect(previous?.directionGroups.first?.directionId == ConversationID("release"))

    await store.send(.reorganize(TaskWorkspaceReorganizeRequest(ids: [taskID], directionID: ConversationID(""))))
    #expect(store.directionOverride(for: taskID) == ConversationID("review"))
    await store.send(.refresh)
    #expect(store.board.value?.directionGroups.first?.directionId == ConversationID("review"))
    #expect(store.directionOverride(for: taskID) == nil)
    #expect(store.directionOverride(for: childID) == nil)
    #expect(await hub.requests.map(\.httpMethod) == ["GET", "POST", "GET", "POST", "GET"])
}

@MainActor
@Test func workspaceStoreDiscardsRepliesAfterResetOrDisable() async throws {
    let hub = PausedHub()
    let store = TaskWorkspaceStore(
        client: TaskWorkspaceClient(transport: hub.transport, manager: primary), discovery: try workspaceDiscovery()
    )
    let read = Task { await store.send(.refresh) }
    _ = await hub.waitForRequest()
    await store.send(.reset)
    try await hub.reply(workspaceBoard())
    await read.value
    guard case .idle = store.board else { Issue.record("The reset left a stale board"); return }

    let taskID = TaskID("task-1")
    let move = TaskWorkspaceReorganizeRequest(ids: [taskID], directionID: ConversationID("review"))
    let write = Task { await store.send(.reorganize(move)) }
    _ = await hub.waitForRequest()
    await store.send(.setDiscovery(try workspaceDiscovery(enabled: false)))
    try await hub.reply(StubResponse(json: #"{"updated":[{"id":"task-1","title":"Draft","part_of":"","direction_id":"review"}]}"#))
    await write.value
    #expect(store.directionOverride(for: taskID) == nil)
    guard case .idle = store.board, case .idle = store.reorganization else {
        Issue.record("A late receipt entered the disabled module")
        return
    }
}
