import Foundation
import PersonaWire

public enum TaskScope: Hashable, Sendable {
    case all
    case manager(TaskManagerID)
}

public enum TaskReadAccess: Equatable, Sendable {
    case unannounced
    case offline
    case unavailable
    case readOnly
    case readWrite

    public var canRead: Bool { self == .readOnly || self == .readWrite }
    public var canWrite: Bool { self == .readWrite }
}

public enum TaskModuleAccess: Equatable, Sendable {
    case unannounced
    case offline
    case unavailable
    case available
}

/// Projection of GET /api/v1/managers. Capability booleans are omitted when false.
public struct TaskManagerRoster: Decodable, Sendable {
    public struct Manager: Decodable, Sendable {
        public let id: TaskManagerID
        public let online: Bool?
        public let tasksContracts: Bool?
        public let tasksWriteRoutes: Bool?
        public let tasksInbox: Bool?
        /// Its Task list takes `q` (#24893).
        public let tasksSearch: Bool?
        public let moduleFeatures: [String]?

        private enum CodingKeys: String, CodingKey {
            case id, online
            case tasksContracts = "tasks_contracts_v1"
            case tasksWriteRoutes = "tasks_write_routes_v1"
            case tasksInbox = "tasks_inbox_v1"
            case tasksSearch = "tasks_search_v1"
            case moduleFeatures = "module_features"
        }

        fileprivate var access: TaskReadAccess {
            guard online == true else { return .offline }
            guard tasksContracts == true else { return .unavailable }
            return tasksWriteRoutes == true ? .readWrite : .readOnly
        }
    }

    public let defaultManager: TaskManagerID
    public let managers: [Manager]

    private enum CodingKeys: String, CodingKey {
        case defaultManager = "default"
        case managers
    }
}

/// The manager-scoped Labs preference from GET /api/v1/assistant.
public struct TaskKernelSettings: Decodable, Sendable {
    public enum Experiment: Equatable, Sendable {
        case unsupported
        case disabled
        case enabled
    }

    public let experiment: Experiment

    private enum CodingKeys: String, CodingKey {
        case tasksKernel = "tasks_kernel"
    }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        switch try container.decodeIfPresent(Bool.self, forKey: .tasksKernel) {
        case true?: self.experiment = .enabled
        case false?: self.experiment = .disabled
        case nil: self.experiment = .unsupported
        }
    }
}

/// Resolves active routes from the live roster and the Hub hello's features.
public struct TasksDiscovery: Sendable {
    public let helloFeatures: Set<String>?
    public let roster: TaskManagerRoster?

    public init(helloFeatures: Set<String>? = nil, roster: TaskManagerRoster? = nil) {
        self.helloFeatures = helloFeatures
        self.roster = roster
    }

    public func core(for scope: TaskScope) -> TaskReadAccess {
        switch scope {
        case .manager(let id):
            if let roster {
                return roster.managers.first(where: { $0.id == id })?.access ?? .unavailable
            }
            // Without a roster we cannot bind this explicit ID to the hello's participants.
            return .unannounced
        case .all:
            if let roster {
                let online = roster.managers.filter { $0.online == true }
                guard !online.isEmpty else { return .offline }
                guard online.allSatisfy({ $0.access.canRead }) else { return .unavailable }
                return online.allSatisfy({ $0.access.canWrite }) ? .readWrite : .readOnly
            }
            guard let helloFeatures else { return .unannounced }
            guard helloFeatures.contains("tasks_contracts_v1") else { return .unavailable }
            return helloFeatures.contains("tasks_write_routes_v1") ? .readWrite : .readOnly
        }
    }

    /// Whether `GET /api/v1/tasks` takes `q` for `scope` (#24893, `tasks_search_v1`): the roster entry of the manager
    /// read, or of every online manager a merged read asks. Never without a roster: an older hub's has no such field, and
    /// its hello may name the feature from a newer default manager alone.
    public func searches(_ scope: TaskScope) -> Bool {
        guard let roster else { return false }
        switch scope {
        case .manager(let id):
            return roster.managers.first(where: { $0.id == id }).map { $0.online == true && $0.tasksSearch == true } ?? false
        case .all:
            let online = roster.managers.filter { $0.online == true }
            return !online.isEmpty && online.allSatisfy { $0.tasksSearch == true }
        }
    }

    public func supportsInbox(for manager: TaskManagerID) -> Bool {
        guard let entry = roster?.managers.first(where: { $0.id == manager }) else { return false }
        return entry.access.canWrite && entry.tasksInbox == true
    }

    public func module(_ feature: String, for manager: TaskManagerID) -> TaskModuleAccess {
        guard let roster else { return .unannounced }
        guard let entry = roster.managers.first(where: { $0.id == manager }) else { return .unavailable }
        guard entry.online == true else { return .offline }
        if let flags = entry.moduleFeatures, flags.contains("modules") {
            return flags.contains(feature) ? .available : .unavailable
        }
        // Hello's module flags describe the default manager.
        if manager == roster.defaultManager, let helloFeatures, helloFeatures.contains("modules") {
            return helloFeatures.contains(feature) ? .available : .unavailable
        }
        return .unannounced
    }
}
