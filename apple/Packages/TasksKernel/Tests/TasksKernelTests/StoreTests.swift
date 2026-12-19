import PersonaWire
import PersonalTodos
import TasksKernel
import Testing

@MainActor
@Test func coreStoreContinuesEmptyPagesAndKeepsServerTotalsAndCompositeIdentity() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "page-2"),
        taskPage([], cursor: "page-3"),
        taskPage([coreRow("item-1", manager: secondary), coreRow("item-1"), coreRow("item-3")], openCount: 1),
        StubResponse(status: 304, headers: ["ETag": "page-1", "X-Persona-Tasks-Revision": "rev-1"]),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .all, filter: .needsYou)

    await store.send(.refresh)
    await store.send(.loadNextPage)
    #expect(store.list.value?.rows.count == 1)
    #expect(store.list.value?.canLoadMore == true)
    await store.send(.loadNextPage)
    await store.send(.refresh)
    let list = try #require(store.list.value)
    #expect(list.rows.map(TaskAddress.init) == [
        coreAddress, TaskAddress(manager: secondary, id: coreAddress.id), TaskAddress(manager: primary, id: TaskID("item-3")),
    ])
    #expect(list.counts.open == 42)
    #expect(list.canLoadMore == false)
    let requests = await hub.requests
    #expect(try requests.map(requestQuery) == [
        ["filter": "needs_you", "limit": "50"],
        ["filter": "needs_you", "limit": "50", "cursor": "page-2"],
        ["filter": "needs_you", "limit": "50", "cursor": "page-3"],
        ["filter": "needs_you", "limit": "50"],
    ])
    #expect(requests[3].value(forHTTPHeaderField: "If-None-Match") == "page-1")
}

@MainActor
@Test func unchangedFirstPageWithChangedRevisionDropsOldContinuations() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "next"),
        taskPage([coreRow("old")], etag: "other"),
        StubResponse(status: 304, headers: ["ETag": "page-1", "X-Persona-Tasks-Revision": "rev-2"]),
        taskPage([coreRow("new")], revision: "rev-2"),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary))
    await store.send(.refresh)
    await store.send(.loadNextPage)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["item-1", "old"])
    await store.send(.refresh)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["item-1"])
    #expect(store.list.value?.revision?.value == "rev-2")
    await store.send(.loadNextPage)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["item-1", "new"])
}

@MainActor
@Test(arguments: ["rev-2", nil] as [String?])
func inconsistentContinuationPreservesVisibleDataAndRequiresFreshFirstPage(continuationRevision: String?) async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "next"),
        taskPage([coreRow("unstable")], revision: continuationRevision),
        taskPage([coreRow("new-first")], revision: "rev-2"),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary))
    await store.send(.refresh)
    await store.send(.loadNextPage)
    guard case .failed(let error as TaskRequestError, let previous) = store.list else {
        Issue.record("An unverified continuation entered the list")
        return
    }
    if let continuationRevision {
        guard case .revisionConflict(let expected, let current) = error else {
            Issue.record("Expected revision conflict")
            return
        }
        #expect(expected.value == "rev-1")
        #expect(current.value == continuationRevision)
    } else {
        #expect(error == .revisionUnavailable)
    }
    #expect(previous?.rows.map(\.id.rawValue) == ["item-1"])
    #expect(previous?.requiresRefresh == true)
    await store.send(.loadNextPage)
    #expect(await hub.requests.count == 2)
    await store.send(.refresh)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["new-first"])
    #expect(await hub.requests[2].value(forHTTPHeaderField: "If-None-Match") == nil)
}

@MainActor
@Test func changingFilterStartsWithoutOldCursorAndETag() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "next"),
        taskPage([coreRow("closed")], cursor: nil),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary))
    await store.send(.refresh)
    await store.send(.setFilter(.closed))
    let second = try #require(await hub.requests.last)
    #expect(try requestQuery(second) == ["filter": "closed", "limit": "50"])
    #expect(second.value(forHTTPHeaderField: "If-None-Match") == nil)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["closed"])
}

/// The managers' search (#24893): the first page read again with `q` and no validator, the next pages with the same
/// words, and "" reading the list whole again.
@MainActor
@Test func searchReadsTheListAgainAndPagesWithTheSameWords() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: "next"),
        taskPage([coreRow("found")], cursor: "found-2"),
        taskPage([coreRow("found-more")], cursor: nil),
        taskPage([coreRow("item-1")], cursor: nil),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary), filter: .active)
    await store.send(.refresh)
    await store.send(.setSearch("  release "))
    await store.send(.setSearch("release"))
    await store.send(.loadNextPage)
    #expect(store.search == "release")
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["found", "found-more"])
    #expect(store.list.value?.counts.open == 42)
    await store.send(.setSearch(""))
    let requests = await hub.requests
    #expect(try requests.map(requestQuery) == [
        ["filter": "active", "limit": "50"],
        ["filter": "active", "limit": "50", "q": "release"],
        ["filter": "active", "limit": "50", "cursor": "found-2", "q": "release"],
        ["filter": "active", "limit": "50"],
    ])
    #expect(requests[1].value(forHTTPHeaderField: "If-None-Match") == nil)
    #expect(requests[3].value(forHTTPHeaderField: "If-None-Match") == nil)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["item-1"])
}

/// A search the hub refused (409 task_search_unavailable, a manager that cannot search): the list read whole again,
/// the search marked refused until the words are cleared.
@MainActor
@Test func refusedSearchReadsTheListWholeAndWaitsForTheWordsToClear() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")], cursor: nil),
        StubResponse(status: 409, json: #"{"code":"task_search_unavailable","error":"…"}"#),
        taskPage([coreRow("item-1"), coreRow("item-2")], cursor: nil),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .all, filter: .active)
    await store.send(.refresh)
    await store.send(.setSearch("release"))
    #expect(store.searchRefused)
    #expect(store.search.isEmpty)
    #expect(store.list.value?.rows.map(\.id.rawValue) == ["item-1", "item-2"])
    await store.send(.setSearch(""))
    #expect(!store.searchRefused)
    #expect(try await hub.requests.map(requestQuery) == [
        ["filter": "active", "limit": "50"],
        ["filter": "active", "limit": "50", "q": "release"],
        ["filter": "active", "limit": "50"],
    ])
}

@MainActor
@Test func closingCoreDetailAndResettingPersonalListDiscardLateReplies() async throws {
    let coreHub = PausedHub()
    let personalHub = PausedHub()
    let core = CoreTasksStore(client: CoreTasksClient(transport: coreHub.transport), scope: .manager(primary))
    let personal = PersonalTodosStore(client: PersonalTodosClient(transport: personalHub.transport, manager: primary))
    let detail = Task { await core.send(.openDetail(coreAddress)) }
    let list = Task { await personal.send(.refresh) }
    let coreRequest = await coreHub.waitForRequest()
    let personalRequest = await personalHub.waitForRequest()
    #expect(coreRequest.url?.path == "/api/v1/tasks/item-1")
    #expect(personalRequest.url?.path == "/api/v1/modules/personal-todos/items")
    #expect(core.detail.isLoading)
    #expect(personal.list.isLoading)
    await core.send(.closeDetail)
    await personal.send(.reset)
    try await coreHub.reply(taskDetail())
    try await personalHub.reply(StubResponse(json: #"{"items":[\#(personalRow())]}"#))
    await detail.value
    await list.value
    #expect(core.selectedTask == nil)
    #expect(core.detail.value == nil)
    #expect(personal.list.value == nil)
    #expect(!core.detail.isLoading && !personal.list.isLoading)
}

@MainActor
@Test func coreAndPersonalStoresNeverShareSameSpelledIDsOrMutateEachOthersState() async throws {
    let hub = StubHub([
        taskPage([coreRow("item-1")]),
        StubResponse(json: #"{"items":[\#(personalRow())]}"#),
        taskDetail(),
        StubResponse(json: #"{"item":\#(personalRow())}"#),
        StubResponse(status: 503, json: "Offline"),
        StubResponse(json: #"{"items":[]}"#),
    ])
    let core = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary))
    let personal = PersonalTodosStore(client: PersonalTodosClient(transport: hub.transport, manager: secondary))
    await core.send(.refresh)
    await personal.send(.refresh)
    await core.send(.openDetail(coreAddress))
    await personal.send(.openDetail(personalID))
    #expect(core.detail.value?.task.summary.title.rawValue == "Review the draft")
    #expect(personal.detail.value?.title == "Buy a notebook")
    #expect(personal.detail.value?.dueDate == "2026-01-13")
    #expect(personal.detail.value?.checklist?.first?.done == false)
    await personal.send(.refresh)
    guard case .failed(_, let previous) = personal.list else { Issue.record("Missing failure state"); return }
    #expect(previous?.first?.id == personalID)
    await core.send(.reset)
    #expect(core.list.value == nil)
    #expect(personal.detail.value?.id == personalID)
    await personal.send(.refresh)
    #expect(personal.list.value?.isEmpty == true)
    let owners = await hub.requests.map { $0.value(forHTTPHeaderField: "X-Persona-Manager") }
    #expect(owners == ["primary", "secondary", "primary", "secondary", "secondary", "secondary"])
}

@MainActor
@Test func offlineCoreDetailRetainsPreviousValueUntilAuthoritativeNotFound() async throws {
    let hub = StubHub([
        taskDetail(),
        StubResponse(status: 503, json: #"{"code":"assistant_offline"}"#),
        StubResponse(status: 404, json: #"{"code":"task_not_found"}"#),
    ])
    let store = CoreTasksStore(client: CoreTasksClient(transport: hub.transport), scope: .manager(primary))
    await store.send(.openDetail(coreAddress))
    await store.send(.openDetail(coreAddress))
    #expect(store.detail.value?.task.summary.id == coreAddress.id)
    await store.send(.openDetail(coreAddress))
    guard case .failed(let error as TaskRequestError, let previous) = store.detail else {
        Issue.record("Missing authoritative not found state")
        return
    }
    #expect(error.isTaskNotFound)
    #expect(previous == nil)
}
