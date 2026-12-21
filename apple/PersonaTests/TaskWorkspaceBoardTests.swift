import Foundation
import PersonaWire
import TasksKernel
import TaskWorkspace
import Testing
@testable import Persona

/// Unit tests for the iOS Task Workspace direction board integration (#27130, Refs #19908):
/// per-manager `module.task-workspace` progressive disclosure, lazy `/board` loading,
/// direction & status column projection, optimistic move overrides, rollback on error,
/// receipt retention, and legacy/offline hiding.
@MainActor
struct TaskWorkspaceBoardTests {
    private actor MockHTTP {
        struct Captured: Sendable {
            let method: String
            let url: URL
            let managerHeader: String?
            let body: Data?
        }

        private(set) var requests: [Captured] = []
        private var handlers: [String: @Sendable (URLRequest) throws -> (Int, [String: String], Data)] = [:]

        func on(_ method: String, _ path: String, status: Int = 200, headers: [String: String] = [:], json: String) {
            let data = Data(json.utf8)
            handlers["\(method) \(path)"] = { _ in (status, headers, data) }
        }

        func on(_ method: String, _ path: String, handler: @escaping @Sendable (URLRequest) throws -> (Int, [String: String], Data)) {
            handlers["\(method) \(path)"] = handler
        }

        func handle(_ request: URLRequest) throws -> (Data, HTTPURLResponse) {
            let method = request.httpMethod ?? "GET"
            let url = request.url ?? URL(string: "https://hub.example")!
            requests.append(Captured(
                method: method,
                url: url,
                managerHeader: request.value(forHTTPHeaderField: "X-Persona-Manager"),
                body: request.httpBody
            ))
            guard let handler = handlers["\(method) \(url.path)"] else {
                let response = HTTPURLResponse(url: url, statusCode: 404, httpVersion: nil, headerFields: nil)!
                return (Data(#"{"code":"not_found","error":"unhandled route"}"#.utf8), response)
            }
            let (status, headers, data) = try handler(request)
            let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: headers)!
            return (data, response)
        }

        nonisolated func makeTransport() -> TaskTransport {
            TaskTransport(baseURL: URL(string: "https://hub.example")!) { req in
                try await self.handle(req)
            }
        }
    }

    private static let mixedRosterJSON = #"""
    {
      "default": "assistant",
      "managers": [
        {
          "id": "assistant",
          "online": true,
          "tasks_contracts_v1": true,
          "tasks_write_routes_v1": true,
          "module_features": ["modules", "module.personal-todos", "module.task-workspace"]
        },
        {
          "id": "basic",
          "online": true,
          "tasks_contracts_v1": true,
          "tasks_write_routes_v1": true,
          "module_features": ["modules", "module.personal-todos"]
        },
        {
          "id": "away",
          "online": false,
          "tasks_contracts_v1": true,
          "tasks_write_routes_v1": true,
          "module_features": ["modules", "module.task-workspace"]
        }
      ]
    }
    """#

    private static let legacyRosterJSON = #"""
    {
      "default": "assistant",
      "managers": [
        {
          "id": "assistant",
          "online": true
        }
      ]
    }
    """#

    nonisolated private static let coreListJSON = #"""
    {
      "tasks": [
        {
          "id": "task_1",
          "manager": "assistant",
          "title": "Ship direction board UI",
          "phase": "needs_you",
          "updated_at": "2026-12-09T10:00:00Z",
          "wait": { "kind": "user", "reason": "Approve card density" }
        },
        {
          "id": "task_2",
          "manager": "assistant",
          "title": "Verify dark mode contrast",
          "phase": "working",
          "updated_at": "2026-12-09T09:30:00Z"
        },
        {
          "id": "task_done",
          "manager": "assistant",
          "title": "Completed foundation PR",
          "phase": "done",
          "updated_at": "2026-12-08T12:00:00Z"
        }
      ],
      "counts": { "open": 2, "closed": 1, "needs_you": 1 }
    }
    """#

    nonisolated private static let boardJSON = #"""
    {
      "status_groups": [
        {
          "key": "needs_you",
          "total_count": 1,
          "visible_count": 1,
          "entries": [
            {
              "todo_id": "task_1",
              "parent_title": "iOS Task Workspace",
              "child_summary": { "total": 3, "open": 1, "needs_you": 1, "working": 0, "done": 2 }
            }
          ]
        },
        {
          "key": "in_progress",
          "total_count": 1,
          "visible_count": 1,
          "entries": [
            { "todo_id": "task_2" }
          ]
        },
        {
          "key": "done",
          "total_count": 1,
          "visible_count": 1,
          "entries": [
            { "todo_id": "task_done" }
          ]
        }
      ],
      "direction_groups": [
        {
          "direction_id": "dir_ios",
          "label": "iOS Experience",
          "counts": { "needs_you": 1, "in_progress": 0, "pending_review": 0, "waiting": 0, "done": 1, "total": 2 },
          "todo_ids": ["task_1", "task_done"]
        },
        {
          "direction_id": "dir_qa",
          "label": "Release Quality",
          "counts": { "needs_you": 0, "in_progress": 1, "pending_review": 0, "waiting": 0, "done": 0, "total": 1 },
          "todo_ids": ["task_2"]
        }
      ],
      "pending_decisions": [
        { "todo_id": "task_1", "ask_id": "ask_1", "asked_at": "2026-12-09T10:00:00Z", "ask": {} }
      ],
      "sidebar_tree": [],
      "counts": { "needs_you": 1, "in_progress": 1, "done": 1, "open_total": 2 }
    }
    """#

    @Test func sessionMountsWorkspaceLazilyAndHidesWhenDisabledOfflineOrLegacy() async {
        let mock = MockHTTP()
        await mock.on("GET", "/api/v1/managers", json: Self.mixedRosterJSON)
        await mock.on("GET", "/api/v1/tasks", headers: ["X-Persona-Tasks-Revision": "rev-1"], json: Self.coreListJSON)
        await mock.on("GET", "/api/v1/modules/personal-todos/items", json: #"{"items":[]}"#)
        await mock.on("GET", "/api/v1/modules/task-workspace/board", json: Self.boardJSON)

        let session = TasksKernelSession()
        session.configure(.init(makeTransport: { _ in mock.makeTransport() }, toast: { _ in }))

        // 1. Manager announcing module.task-workspace mounts TaskWorkspaceStore without eager /board fetch.
        let enabledScope = TasksKernelScopeKey(
            group: "",
            hubURL: "https://hub.example",
            tokenFingerprint: "tok-1",
            scope: .manager(TaskManagerID("assistant"))
        )
        await session.activate(
            scopeKey: enabledScope,
            helloFeatures: ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.task-workspace"]
        )

        #expect(session.workspaceAccess == .available)
        #expect(session.workspaceStore?.manager == TaskManagerID("assistant"))
        #expect(TasksKernelRouting.showsWorkspaceBoard(
            workspaceAccess: session.workspaceAccess,
            hasWorkspaceStore: session.workspaceStore != nil
        ))
        #expect(TasksKernelRouting.effectiveCoreViewMode(.board, workspaceAvailable: true) == .board)
        let initialBoardCalls = await mock.requests.filter { $0.url.path == "/api/v1/modules/task-workspace/board" }
        #expect(initialBoardCalls.isEmpty)

        // 2. Switching to a manager without module.task-workspace tears down workspaceStore and hides Board mode.
        let disabledScope = TasksKernelScopeKey(
            group: "",
            hubURL: "https://hub.example",
            tokenFingerprint: "tok-1",
            scope: .manager(TaskManagerID("basic"))
        )
        await session.activate(
            scopeKey: disabledScope,
            helloFeatures: ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.task-workspace"]
        )

        #expect(session.workspaceAccess == .unavailable)
        #expect(session.workspaceStore == nil)
        #expect(!TasksKernelRouting.showsWorkspaceBoard(
            workspaceAccess: session.workspaceAccess,
            hasWorkspaceStore: session.workspaceStore != nil
        ))
        #expect(TasksKernelRouting.effectiveCoreViewMode(.board, workspaceAvailable: false) == .list)

        // 3. Offline manager hides workspace controls cleanly.
        let offlineScope = TasksKernelScopeKey(
            group: "",
            hubURL: "https://hub.example",
            tokenFingerprint: "tok-1",
            scope: .manager(TaskManagerID("away"))
        )
        await session.activate(scopeKey: offlineScope, helloFeatures: ["tasks_contracts_v1", "modules"])
        #expect(session.workspaceAccess == .offline)
        #expect(session.workspaceStore == nil)

        // 4. Legacy Hub without tasks_contracts_v1 shows read-only upgrade guidance with workspace hidden.
        let legacyMock = MockHTTP()
        await legacyMock.on("GET", "/api/v1/managers", json: Self.legacyRosterJSON)
        session.configure(.init(makeTransport: { _ in legacyMock.makeTransport() }, toast: { _ in }))
        let legacyScope = TasksKernelScopeKey(
            group: "legacy",
            hubURL: "https://old.example",
            tokenFingerprint: "tok-old",
            scope: .manager(TaskManagerID("assistant"))
        )
        await session.activate(scopeKey: legacyScope, helloFeatures: [])
        #expect(session.state == .upgradeRequired)
        #expect(session.workspaceAccess == .unannounced)
        #expect(session.workspaceStore == nil)
        #expect(!session.canWriteCore)
    }

    @Test func boardOnDemandLoadReorganizeMoveRollbackAndTeardown() async throws {
        let mock = MockHTTP()
        await mock.on("GET", "/api/v1/managers", json: Self.mixedRosterJSON)
        await mock.on("GET", "/api/v1/tasks", headers: ["X-Persona-Tasks-Revision": "rev-1"], json: Self.coreListJSON)
        await mock.on("GET", "/api/v1/modules/personal-todos/items", json: #"{"items":[]}"#)

        let boardState = MutableBoardState(initial: Self.boardJSON)
        await mock.on("GET", "/api/v1/modules/task-workspace/board") { _ in
            (200, ["Content-Type": "application/json"], Data(boardState.json.utf8))
        }
        await mock.on("POST", "/api/v1/modules/task-workspace/reorganize") { req in
            let payload = try JSONSerialization.jsonObject(with: try #require(req.httpBody)) as? [String: Any]
            let target = payload?["direction_id"] as? String ?? ""
            if target == "dir_fail" {
                return (409, ["Content-Type": "application/json"], Data(#"{"code":"conflict","error":"Direction conflict"}"#.utf8))
            }
            boardState.set(Self.boardJSON.replacingOccurrences(
                of: #""todo_ids": ["task_1", "task_done"]"#,
                with: #""todo_ids": ["task_done"]"#
            ).replacingOccurrences(
                of: #""todo_ids": ["task_2"]"#,
                with: #""todo_ids": ["task_2", "task_1"]"#
            ))
            return (200, ["Content-Type": "application/json"], Data("""
            {"updated":[{"id":"task_1","title":"Ship direction board UI","part_of":"","direction_id":"\(target)"}]}
            """.utf8))
        }

        let session = TasksKernelSession()
        session.configure(.init(makeTransport: { _ in mock.makeTransport() }, toast: { _ in }))

        let scope = TasksKernelScopeKey(
            group: "",
            hubURL: "https://hub.example",
            tokenFingerprint: "tok-1",
            scope: .manager(TaskManagerID("assistant"))
        )
        await session.activate(
            scopeKey: scope,
            helloFeatures: ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.task-workspace"]
        )

        let store = try #require(session.workspaceStore)
        await store.send(.refresh)
        let loaded = try #require(store.board.value)
        #expect(loaded.directionGroups.count == 2)

        // Failed move rolls back direction override and reports error.
        await store.send(.reorganize(TaskWorkspaceReorganizeRequest(
            ids: [TaskID("task_1")],
            directionID: ConversationID("dir_fail")
        )))
        #expect(store.directionOverride(for: TaskID("task_1")) == nil)
        guard case .failed = store.reorganization else {
            Issue.record("Expected failed reorganization state after 409 response")
            return
        }

        // Successful move posts POST /api/v1/modules/task-workspace/reorganize, refreshes board, and clears override.
        await store.send(.reorganize(TaskWorkspaceReorganizeRequest(
            ids: [TaskID("task_1")],
            directionID: ConversationID("dir_qa")
        )))
        guard case .loaded(let receipt) = store.reorganization else {
            Issue.record("Expected loaded reorganization receipt")
            return
        }
        #expect(receipt.updated.map(\.directionID) == [ConversationID("dir_qa")])
        #expect(store.directionOverride(for: TaskID("task_1")) == nil)
        #expect(store.board.value?.directionGroups.last?.todoIds == [TodoID("task_2"), TodoID("task_1")])

        let postCalls = await mock.requests.filter {
            $0.method == "POST" && $0.url.path == "/api/v1/modules/task-workspace/reorganize"
        }
        #expect(postCalls.count == 2)
        #expect(postCalls.allSatisfy { $0.managerHeader == "assistant" })

        // Teardown releases workspaceStore and resets workspaceAccess.
        await session.teardown()
        #expect(session.workspaceStore == nil)
        #expect(session.workspaceAccess == .unannounced)
        #expect(session.workspaceTaskSummaries.isEmpty)
    }

    @Test func boardProjectionBuildsDirectionAndStatusColumnsWithOptimisticOverrides() throws {
        let board = try JSONDecoder().decode(TodoBoardProjection.self, from: Data(Self.boardJSON.utf8))
        let taskList = try JSONDecoder().decode(TaskList.self, from: Data(Self.coreListJSON.utf8))
        let lookup = Dictionary(uniqueKeysWithValues: taskList.tasks.map { ($0.id, $0) })
        let manager = TaskManagerID("assistant")

        // Closed task (task_done) is excluded from open direction columns.
        let columns = TaskWorkspaceBoardProjection.buildDirectionColumns(
            board: board,
            manager: manager,
            taskLookup: lookup,
            managerLabel: nil,
            directionOverride: { _ in nil },
            isReorganizing: false
        )
        #expect(columns.map(\.directionID) == [ConversationID("dir_ios"), ConversationID("dir_qa")])
        #expect(columns[0].cards.map(\.id) == [TaskID("task_1")])
        #expect(columns[0].cards[0].title == "Ship direction board UI")
        #expect(columns[0].cards[0].waitSummary == "Approve card density")
        #expect(columns[0].cards[0].parentTitle == "iOS Task Workspace")
        #expect(columns[0].cards[0].childProgressText == "2/3")
        #expect(columns[0].cards[0].hasChildren)
        #expect(columns[0].needsYouCount == 1)
        #expect(columns[1].cards.map(\.id) == [TaskID("task_2")])

        // Destinations always append "No Direction" so a task can be cleared.
        let destinations = TaskWorkspaceBoardProjection.destinations(for: board)
        #expect(destinations.map(\.id) == [ConversationID("dir_ios"), ConversationID("dir_qa"), ConversationID("")])
        #expect(destinations.last?.isUnassigned == true)

        // Optimistic move to "No Direction" synthesizes the unassigned column immediately and flags moving state.
        let movedColumns = TaskWorkspaceBoardProjection.buildDirectionColumns(
            board: board,
            manager: manager,
            taskLookup: lookup,
            managerLabel: nil,
            directionOverride: { $0 == TaskID("task_1") ? ConversationID("") : nil },
            isReorganizing: true
        )
        #expect(movedColumns.map(\.directionID) == [ConversationID("dir_qa"), ConversationID("")])
        let movedCard = try #require(movedColumns.last?.cards.first)
        #expect(movedCard.id == TaskID("task_1"))
        #expect(movedCard.isOptimisticMove)
        #expect(movedCard.isMoving)
        #expect(movedCard.isUnassignedDirection)

        // Status grouping preserves open server sections and filters cleanly by direction.
        let statusColumns = TaskWorkspaceBoardProjection.buildStatusColumns(
            board: board,
            from: columns,
            selectedDirection: ConversationID("dir_qa")
        )
        #expect(statusColumns.map(\.sectionKey) == [.inProgress])
        #expect(statusColumns[0].cards.map(\.id) == [TaskID("task_2")])
        #expect(statusColumns[0].cards[0].directionLabel == "Release Quality")

        // Missing TaskSummary never leaks raw task IDs as titles.
        let fallbackColumns = TaskWorkspaceBoardProjection.buildDirectionColumns(
            board: board,
            manager: manager,
            taskLookup: [:],
            managerLabel: nil,
            directionOverride: { _ in nil },
            isReorganizing: false
        )
        #expect(fallbackColumns[0].cards[0].title == String(localized: "Untitled Task [Tasks Kernel]"))
        #expect(!fallbackColumns[0].cards[0].title.contains("task_1"))
    }

    @Test func workspaceHydratesOpenTaskSummariesWhenCoreListDoesNotContainThem() async throws {
        let mock = MockHTTP()
        await mock.on("GET", "/api/v1/managers", json: Self.mixedRosterJSON)
        await mock.on("GET", "/api/v1/modules/personal-todos/items", json: #"{"items":[]}"#)
        await mock.on("GET", "/api/v1/modules/task-workspace/board", json: Self.boardJSON)
        await mock.on("GET", "/api/v1/tasks") { req in
            let items = URLComponents(url: req.url!, resolvingAgainstBaseURL: false)?.queryItems ?? []
            if items.contains(URLQueryItem(name: "limit", value: "200")) {
                return (200, ["Content-Type": "application/json", "X-Persona-Tasks-Revision": "rev-1"], Data(Self.coreListJSON.utf8))
            }
            let empty = #"{"tasks":[],"counts":{"open":2,"closed":1,"needs_you":1}}"#
            return (200, ["Content-Type": "application/json", "X-Persona-Tasks-Revision": "rev-1"], Data(empty.utf8))
        }

        let session = TasksKernelSession()
        session.configure(.init(makeTransport: { _ in mock.makeTransport() }, toast: { _ in }))

        let scope = TasksKernelScopeKey(
            group: "",
            hubURL: "https://hub.example",
            tokenFingerprint: "tok-1",
            scope: .manager(TaskManagerID("assistant"))
        )
        await session.activate(
            scopeKey: scope,
            helloFeatures: ["tasks_contracts_v1", "tasks_write_routes_v1", "modules", "module.task-workspace"]
        )

        let store = try #require(session.workspaceStore)
        await store.send(.refresh)
        let board = try #require(store.board.value)
        await session.hydrateWorkspaceTasksIfNeeded(for: board, manager: TaskManagerID("assistant"))

        #expect(session.workspaceTaskSummaries[TaskID("task_1")]?.title == TaskTitle("Ship direction board UI"))
        #expect(session.workspaceTaskSummaries[TaskID("task_2")]?.title == TaskTitle("Verify dark mode contrast"))
    }

    private final class MutableBoardState: @unchecked Sendable {
        private let lock = NSLock()
        private var value: String

        init(initial: String) {
            self.value = initial
        }

        var json: String { lock.withLock { value } }

        func set(_ next: String) {
            lock.withLock { value = next }
        }
    }
}
