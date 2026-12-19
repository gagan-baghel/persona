import Foundation
import PersonaWire
import TasksKernel

extension TasksDiscovery {
    public func taskWorkspace(for manager: TaskManagerID) -> TaskModuleAccess {
        module("module.task-workspace", for: manager)
    }
}

public struct TaskWorkspaceBoardQuery: Equatable, Sendable {
    public let direction: ConversationID?
    public let repositories: [TodoRepositoryID]
    public let includeOpenChildren: Bool?
    public let stale: Bool?
    public let staleHours: Double?

    public init(
        direction: ConversationID? = nil,
        repositories: [TodoRepositoryID] = [],
        includeOpenChildren: Bool? = nil,
        stale: Bool? = nil,
        staleHours: Double? = nil
    ) {
        self.direction = direction
        self.repositories = repositories
        self.includeOpenChildren = includeOpenChildren
        self.stale = stale
        self.staleHours = staleHours
    }

    var queryItems: [URLQueryItem] {
        var items: [URLQueryItem] = []
        if let direction { items.append(URLQueryItem(name: "direction", value: direction.rawValue)) }
        items.append(contentsOf: repositories.map { URLQueryItem(name: "repository", value: $0.rawValue) })
        if let includeOpenChildren {
            items.append(URLQueryItem(name: "include_open_children", value: String(includeOpenChildren)))
        }
        if let stale { items.append(URLQueryItem(name: "stale", value: String(stale))) }
        if let staleHours { items.append(URLQueryItem(name: "stale_hours", value: String(staleHours))) }
        return items
    }
}

/// Omit a destination to keep its value. An empty ID clears the destination.
public struct TaskWorkspaceReorganizeRequest: Encodable, Sendable {
    public let ids: [TaskID]
    public let partOf: TaskID?
    public let directionID: ConversationID?
    public let includeChildren: Bool?
    public let transferSupervision: Bool?

    public init(
        ids: [TaskID],
        partOf: TaskID? = nil,
        directionID: ConversationID? = nil,
        includeChildren: Bool? = nil,
        transferSupervision: Bool? = nil
    ) {
        self.ids = ids
        self.partOf = partOf
        self.directionID = directionID
        self.includeChildren = includeChildren
        self.transferSupervision = transferSupervision
    }

    private enum CodingKeys: String, CodingKey {
        case ids
        case partOf = "part_of"
        case directionID = "direction_id"
        case includeChildren = "include_children"
        case transferSupervision = "transfer_supervision"
    }
}

public struct TaskWorkspaceReorganizeResult: Decodable, Sendable {
    public let updated: [UpdatedTask]
    public let transferredIDs: [TaskID]?

    private enum CodingKeys: String, CodingKey {
        case updated
        case transferredIDs = "transferred_ids"
    }

    public struct UpdatedTask: Decodable, Sendable {
        public let id: TaskID
        public let title: TaskTitle
        public let partOf: TaskID
        public let directionID: ConversationID

        private enum CodingKeys: String, CodingKey {
            case id, title
            case partOf = "part_of"
            case directionID = "direction_id"
        }
    }
}
