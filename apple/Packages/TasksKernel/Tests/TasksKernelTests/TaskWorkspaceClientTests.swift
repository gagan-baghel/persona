import Foundation
import PersonaWire
import TasksKernel
import TaskWorkspace
import Testing

@Test func workspaceDiscoveryUsesTheSelectedManagersPublication() throws {
    let roster = try JSONDecoder().decode(TaskManagerRoster.self, from: Data("""
    {"default":"primary","managers":[
        {"id":"primary","online":true,"module_features":["modules","module.personal-todos"]},
        {"id":"secondary","online":true,"module_features":["modules","module.task-workspace"]},
        {"id":"away","online":false,"module_features":["modules","module.task-workspace"]},
        {"id":"older","online":true}
    ]}
    """.utf8))
    let hello: Set<String> = ["modules", "module.task-workspace"]
    let discovery = TasksDiscovery(helloFeatures: hello, roster: roster)

    #expect(discovery.taskWorkspace(for: primary) == .unavailable)
    #expect(discovery.taskWorkspace(for: secondary) == .available)
    #expect(discovery.taskWorkspace(for: TaskManagerID("away")) == .offline)
    #expect(discovery.taskWorkspace(for: TaskManagerID("older")) == .unannounced)
    #expect(discovery.taskWorkspace(for: TaskManagerID("missing")) == .unavailable)
    #expect(TasksDiscovery(helloFeatures: hello).taskWorkspace(for: primary) == .unannounced)
    #expect(try workspaceDiscovery().taskWorkspace(for: primary) == .available)
}

@Test func workspaceBoardSendsFiltersAndDecodesTheServerProjection() async throws {
    let hub = StubHub([workspaceBoard(), workspaceBoard()])
    let client = TaskWorkspaceClient(transport: hub.transport, manager: secondary)
    let board = try await client.board(query: TaskWorkspaceBoardQuery(
        direction: ConversationID("release+review"),
        repositories: [TodoRepositoryID("repo+api"), TodoRepositoryID("repo&web")],
        includeOpenChildren: false,
        stale: true,
        staleHours: 12.5
    ))
    _ = try await client.board()

    #expect(board.statusGroups.map(\.key) == [.needsYou, .unknown("future_section")])
    #expect(board.statusGroups.first?.totalCount == 8)
    #expect(board.statusGroups.first?.entries.first?.foldedChildIds == [TodoID("child-1")])
    #expect(board.directionGroups.map(\.directionId) == [ConversationID("release"), ConversationID("")])
    #expect(board.directionGroups.first?.todoIds == [TodoID("task-1")])
    #expect(board.projectGroups?.first?.repositories?.first?.repoId == TodoRepositoryID("repo-api"))
    #expect(board.pendingDecisions == [])
    #expect(board.sidebarTree.first?.todoId == TodoID("task-1"))
    #expect(board.counts.openTotal == 42)

    let requests = await hub.requests
    #expect(requests.map(\.httpMethod) == ["GET", "GET"])
    #expect(requests.map { $0.url?.path } == Array(repeating: "/api/v1/modules/task-workspace/board", count: 2))
    #expect(requests.map { $0.value(forHTTPHeaderField: "X-Persona-Manager") } == ["secondary", "secondary"])
    #expect(requests[0].httpBody == nil)
    let url = try #require(requests[0].url)
    let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
    #expect(query == [
        URLQueryItem(name: "direction", value: "release+review"),
        URLQueryItem(name: "repository", value: "repo+api"),
        URLQueryItem(name: "repository", value: "repo&web"),
        URLQueryItem(name: "include_open_children", value: "false"),
        URLQueryItem(name: "stale", value: "true"),
        URLQueryItem(name: "stale_hours", value: "12.5"),
    ])
    #expect(url.absoluteString.contains("release%2Breview"))
    #expect(requests[1].url?.query == nil)
}

@Test func workspaceReorganizeDistinguishesOmittedAndClearedDestinations() async throws {
    let hub = StubHub([
        StubResponse(json: """
        {"updated":[{"id":"task-1","title":"Publish the draft","part_of":"","direction_id":"release"},
                    {"id":"child-1","title":"Review","part_of":"task-1","direction_id":"release"}],
         "transferred_ids":["task-1"]}
        """),
        StubResponse(json: #"{"updated":[{"id":"task-1","title":"Publish the draft","part_of":"","direction_id":""}]}"#),
    ])
    let client = TaskWorkspaceClient(transport: hub.transport, manager: secondary)
    let task = TaskID("task-1")
    let result = try await client.reorganize(TaskWorkspaceReorganizeRequest(
        ids: [task], partOf: TaskID(""), directionID: ConversationID("release"),
        includeChildren: true, transferSupervision: true
    ))
    let cleared = try await client.reorganize(TaskWorkspaceReorganizeRequest(ids: [task], directionID: ConversationID("")))

    #expect(result.updated.map(\.id) == [task, TaskID("child-1")])
    #expect(result.updated.map(\.title.rawValue) == ["Publish the draft", "Review"])
    #expect(result.updated.map(\.partOf) == [TaskID(""), task])
    #expect(result.updated.map(\.directionID) == [ConversationID("release"), ConversationID("release")])
    #expect(result.transferredIDs == [task])
    #expect(cleared.updated.first?.directionID == ConversationID(""))
    #expect(cleared.transferredIDs == nil)

    let requests = await hub.requests
    #expect(requests.map(\.httpMethod) == ["POST", "POST"])
    #expect(requests.map { $0.url?.path } == Array(repeating: "/api/v1/modules/task-workspace/reorganize", count: 2))
    #expect(requests.map { $0.value(forHTTPHeaderField: "X-Persona-Manager") } == ["secondary", "secondary"])
    #expect(requests.map { $0.value(forHTTPHeaderField: "Content-Type") } == ["application/json", "application/json"])
    let move = try jsonBody(requests[0])
    #expect(Set(move.keys) == ["ids", "part_of", "direction_id", "include_children", "transfer_supervision"])
    #expect(move["ids"] as? [String] == ["task-1"])
    #expect(move["part_of"] as? String == "")
    #expect(move["direction_id"] as? String == "release")
    #expect(move["include_children"] as? Bool == true)
    #expect(move["transfer_supervision"] as? Bool == true)
    let clear = try jsonBody(requests[1])
    #expect(Set(clear.keys) == ["ids", "direction_id"])
    #expect(clear["direction_id"] as? String == "")
}

@Test func workspaceClientPreservesHTTPFailuresAndRejectsInvalidReplies() async {
    let hub = StubHub([
        StubResponse(status: 400, json: "Bad Request"),
        StubResponse(status: 404, json: "404 page not found"),
        StubResponse(status: 503, json: #"{"code":"assistant_offline","error":"Manager is offline"}"#),
        StubResponse(json: "[]"),
        StubResponse(json: #"{"updated":[{"id":"task-1","title":"Publish the draft","part_of":""}]}"#),
    ])
    let client = TaskWorkspaceClient(transport: hub.transport, manager: primary)
    let move = TaskWorkspaceReorganizeRequest(ids: [TaskID("task-1")], directionID: ConversationID("release"))

    await #expect(throws: TaskRequestError.http(status: 400, code: nil, message: nil)) {
        try await client.board(query: TaskWorkspaceBoardQuery(staleHours: -1))
    }
    await #expect(throws: TaskRequestError.http(status: 404, code: nil, message: nil)) {
        try await client.board()
    }
    await #expect(throws: TaskRequestError.http(status: 503, code: "assistant_offline", message: "Manager is offline")) {
        try await client.reorganize(move)
    }
    await #expect(throws: DecodingError.self) { try await client.board() }
    await #expect(throws: DecodingError.self) { try await client.reorganize(move) }
}

func workspaceDiscovery(enabled: Bool = true) throws -> TasksDiscovery {
    let publication = enabled ? "" : #","module_features":["modules"]"#
    let json = #"{"default":"primary","managers":[{"id":"primary","online":true\#(publication)}]}"#
    let roster = try JSONDecoder().decode(TaskManagerRoster.self, from: Data(json.utf8))
    return TasksDiscovery(helloFeatures: ["modules", "module.task-workspace"], roster: roster)
}

func workspaceBoard(direction: String = "release") -> StubResponse {
    StubResponse(json: """
    {"status_groups":[{"key":"needs_you","total_count":8,"visible_count":1,
                       "entries":[{"todo_id":"task-1","folded_child_ids":["child-1"],"folded_count":1}]},
                      {"key":"future_section","total_count":0,"visible_count":0,"entries":[]}],
     "direction_groups":[{"direction_id":"\(direction)","label":"Release","counts":{"total":8},"todo_ids":["task-1"]},
                         {"direction_id":"","counts":{"total":0},"todo_ids":[]}],
     "project_groups":[{"key":"project-api","direction_id":"\(direction)",
                        "repositories":[{"repo_id":"repo-api","label":"API"}],"todo_ids":["task-1"],"counts":{"open":8}}],
     "pending_decisions":[],"sidebar_tree":[{"todo_id":"task-1","section":"needs_you","item_type":"task"}],
     "counts":{"needs_you":8,"open_total":42}}
    """)
}
