import Foundation
import PersonaWire
import TasksKernel

public typealias PersonalTodoID = TodoID

extension TasksDiscovery {
    public func personalTodos(for manager: TaskManagerID) -> TaskModuleAccess {
        module("module.personal-todos", for: manager)
    }
}

/// Dates without a time are civil dates (YYYY-MM-DD). Timestamp fields are RFC 3339 instants.
public struct PersonalTodoItem: Decodable, Identifiable, Sendable {
    public let id: PersonalTodoID
    public let title: String
    public let notes: String?
    public let createdAt: Date
    public let updatedAt: Date
    public let doneAt: Date?
    public let dueAt: Date?
    public let dueDate: String?
    public let remindAt: Date?
    public let remindedAt: Date?
    public let priority: String?
    public let somedayUntil: Date?
    public let restoredAt: Date?
    public let scheduleOnly: Bool?
    public let section: String?
    public let checklist: [PersonalTodoStep]?
    public let handoffs: [PersonalTodoHandoff]?
    public let linkedTasks: [LinkedTask]?

    private enum CodingKeys: String, CodingKey {
        case id, title, notes, priority, section, checklist, handoffs
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case doneAt = "done_at"
        case dueAt = "due_at"
        case dueDate = "due_date"
        case remindAt = "remind_at"
        case remindedAt = "reminded_at"
        case somedayUntil = "someday_until"
        case restoredAt = "restored_at"
        case scheduleOnly = "schedule_only"
        case linkedTasks = "linked_tasks"
    }

    public struct LinkedTask: Decodable, Sendable {
        public let id: TaskID
        public let title: TaskTitle
        public let phase: CoreTaskPhase

        public func address(in manager: TaskManagerID) -> TaskAddress {
            TaskAddress(manager: manager, id: id)
        }
    }
}

public struct PersonalTodoStep: Codable, Identifiable, Sendable {
    public let id: String
    public let title: String
    public let done: Bool

    public init(id: String, title: String, done: Bool = false) {
        self.id = id
        self.title = title
        self.done = done
    }
}

public enum PersonalTodoDateChange: Sendable {
    case unchanged
    case clear
    case set(String)
}

public struct PersonalTodoPlan: Encodable, Sendable {
    public enum Priority: String, Sendable {
        case normal = ""
        case high, low
    }

    public var dueAt: PersonalTodoDateChange
    public var dueDate: PersonalTodoDateChange
    public var remindAt: PersonalTodoDateChange
    public var priority: Priority?
    public var section: String?
    public var checklist: [PersonalTodoStep]?

    public init(
        dueAt: PersonalTodoDateChange = .unchanged,
        dueDate: PersonalTodoDateChange = .unchanged,
        remindAt: PersonalTodoDateChange = .unchanged,
        priority: Priority? = nil,
        section: String? = nil,
        checklist: [PersonalTodoStep]? = nil
    ) {
        self.dueAt = dueAt
        self.dueDate = dueDate
        self.remindAt = remindAt
        self.priority = priority
        self.section = section
        self.checklist = checklist
    }

    private enum CodingKeys: String, CodingKey {
        case priority, section, checklist
        case dueAt = "due_at"
        case dueDate = "due_date"
        case remindAt = "remind_at"
    }

    public func encode(to encoder: Encoder) throws {
        var values = encoder.container(keyedBy: CodingKeys.self)
        try values.encodeChange(dueAt, forKey: .dueAt)
        try values.encodeChange(dueDate, forKey: .dueDate)
        try values.encodeChange(remindAt, forKey: .remindAt)
        try values.encodeIfPresent(priority?.rawValue, forKey: .priority)
        try values.encodeIfPresent(section, forKey: .section)
        try values.encodeIfPresent(checklist, forKey: .checklist)
    }
}

private extension KeyedEncodingContainer {
    mutating func encodeChange(_ change: PersonalTodoDateChange, forKey key: Key) throws {
        switch change {
        case .unchanged: break
        case .clear: try encodeNil(forKey: key)
        case .set(let value): try encode(value, forKey: key)
        }
    }
}

public struct PersonalTodoCreate: Encodable, Sendable {
    public let title: String
    public let notes: String?
    public let plan: PersonalTodoPlan

    public init(title: String, notes: String? = nil, plan: PersonalTodoPlan = .init()) {
        self.title = title
        self.notes = notes
        self.plan = plan
    }

    private enum CodingKeys: String, CodingKey { case title, notes }

    public func encode(to encoder: Encoder) throws {
        try plan.encode(to: encoder)
        var values = encoder.container(keyedBy: CodingKeys.self)
        try values.encode(title, forKey: .title)
        try values.encodeIfPresent(notes, forKey: .notes)
    }
}

public struct PersonalTodoEdit: Encodable, Sendable {
    public let title: String?
    public let notes: String?
    public let done: Bool?
    public let plan: PersonalTodoPlan

    public init(title: String? = nil, notes: String? = nil, done: Bool? = nil, plan: PersonalTodoPlan = .init()) {
        self.title = title
        self.notes = notes
        self.done = done
        self.plan = plan
    }

    private enum CodingKeys: String, CodingKey { case title, notes, done }

    public func encode(to encoder: Encoder) throws {
        try plan.encode(to: encoder)
        var values = encoder.container(keyedBy: CodingKeys.self)
        try values.encodeIfPresent(title, forKey: .title)
        try values.encodeIfPresent(notes, forKey: .notes)
        try values.encodeIfPresent(done, forKey: .done)
    }
}

public struct PersonalTodoCalendar: Decodable, Sendable {
    public let timeZone: String
    public let entries: [Entry]

    private enum CodingKeys: String, CodingKey {
        case timeZone = "time_zone"
        case entries
    }

    public struct Entry: Decodable, Identifiable, Sendable {
        public let id: PersonalTodoID
        public let title: String
        public let day: String
        public let dueAt: Date?
        public let allDay: Bool
        public let done: Bool
        public let reminding: Bool
        public let scheduleOnly: Bool?

        private enum CodingKeys: String, CodingKey {
            case id, title, day, done, reminding
            case dueAt = "due_at"
            case allDay = "all_day"
            case scheduleOnly = "schedule_only"
        }
    }
}

public struct PersonalReminderImport: Encodable, Sendable {
    public let externalID: String
    public let title: String
    public let notes: String?
    public let dueAt: String?
    public let dueDate: String?

    public init(externalID: String, title: String, notes: String? = nil, dueAt: String? = nil, dueDate: String? = nil) {
        self.externalID = externalID
        self.title = title
        self.notes = notes
        self.dueAt = dueAt
        self.dueDate = dueDate
    }

    private enum CodingKeys: String, CodingKey {
        case title, notes
        case externalID = "external_id"
        case dueAt = "due_at"
        case dueDate = "due_date"
    }
}

public struct PersonalReminderImportResult: Decodable, Sendable {
    public let created: Int
    public let updated: Int
    public let unchanged: Int
    public let skipped: Int
}

public struct PersonalTodoSession: Codable, Sendable {
    public let machineID: MachineID
    public let sessionID: SessionID

    public init(machineID: MachineID, sessionID: SessionID) {
        self.machineID = machineID
        self.sessionID = sessionID
    }

    private enum CodingKeys: String, CodingKey {
        case machineID = "machine_id"
        case sessionID = "session_id"
    }
}

public struct PersonalTodoHandoff: Decodable, Sendable {
    public let session: PersonalTodoSession
    public let kind: Kind
    public let title: String?
    public let at: Date

    public enum Kind: Equatable, Sendable {
        case main, conversation, agent
        case unknown(String)
    }

    private enum CodingKeys: String, CodingKey { case kind, title, at }

    public init(from decoder: Decoder) throws {
        session = try PersonalTodoSession(from: decoder)
        let values = try decoder.container(keyedBy: CodingKeys.self)
        title = try values.decodeIfPresent(String.self, forKey: .title)
        at = try values.decode(Date.self, forKey: .at)
        let raw = try values.decode(String.self, forKey: .kind)
        kind = switch raw {
        case "main": .main
        case "conversation": .conversation
        case "agent": .agent
        default: .unknown(raw)
        }
    }
}

public struct PersonalTodoHandoffOffers: Decodable, Sendable {
    public let main: PersonalTodoSession?
    public let presets: [Preset]
    public let targets: [Target]
    public let more: Int
    public let conversations: [Target]?
    public let moreConversations: Int?

    private enum CodingKeys: String, CodingKey {
        case main, presets, targets, more, conversations
        case moreConversations = "more_conversations"
    }

    public struct Preset: Decodable, Identifiable, Sendable {
        public let id: String
        public let title: String
        public let ask: String
    }

    public struct Target: Decodable, Sendable {
        public let session: PersonalTodoSession
        public let title: String
        public let machine: String?
        public let activeAt: Date

        private enum CodingKeys: String, CodingKey {
            case title, machine
            case activeAt = "active_at"
        }

        public init(from decoder: Decoder) throws {
            session = try PersonalTodoSession(from: decoder)
            let values = try decoder.container(keyedBy: CodingKeys.self)
            title = try values.decode(String.self, forKey: .title)
            machine = try values.decodeIfPresent(String.self, forKey: .machine)
            activeAt = try values.decode(Date.self, forKey: .activeAt)
        }
    }
}

public struct PersonalTodoHandoffResult: Decodable, Sendable {
    public let item: PersonalTodoItem
    public let session: PersonalTodoSession
    public let reused: Bool
}
