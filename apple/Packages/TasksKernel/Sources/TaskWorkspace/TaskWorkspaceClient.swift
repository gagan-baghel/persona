import Foundation
import PersonaWire
import TasksKernel

public actor TaskWorkspaceClient {
    public nonisolated let manager: TaskManagerID
    private let transport: TaskTransport
    private let prefix = ["modules", "task-workspace"]

    public init(transport: TaskTransport, manager: TaskManagerID) {
        self.transport = transport
        self.manager = manager
    }

    public func board(query: TaskWorkspaceBoardQuery = .init()) async throws -> TodoBoardProjection {
        try await transport.request(prefix + ["board"], manager: manager, query: query.queryItems)
            .decode(TodoBoardProjection.self)
    }

    public func reorganize(_ input: TaskWorkspaceReorganizeRequest) async throws -> TaskWorkspaceReorganizeResult {
        let body = try JSONEncoder().encode(input)
        return try await transport.request(prefix + ["reorganize"], method: "POST", manager: manager, body: body)
            .decode(TaskWorkspaceReorganizeResult.self)
    }
}
