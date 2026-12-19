import Foundation
import PersonaWire

public struct TaskAddress: Hashable, Sendable {
    public let manager: TaskManagerID
    public let id: TaskID

    public init(manager: TaskManagerID, id: TaskID) {
        self.manager = manager
        self.id = id
    }

    public init(_ row: TaskSummary) {
        self.init(manager: row.manager, id: row.id)
    }
}

public enum CoreTaskFilter: String, Sendable {
    case all = ""
    case active
    case needsYou = "needs_you"
    case closed
}

/// A revision describes the scoped list projection, including rows outside the current page.
public struct TaskRevision: Hashable, Sendable {
    public let scope: TaskScope
    public let value: String

    init(scope: TaskScope, value: String) {
        self.scope = scope
        self.value = value
    }
}

public struct TaskReadValidators: Equatable, Sendable {
    public let etag: String?
    public let revision: TaskRevision?
}

public enum ConditionalTaskRead<Value: Sendable>: Sendable {
    case updated(Value, TaskReadValidators)
    case notModified(TaskReadValidators)
}

/// The Core detail envelope uses the generated task summary and history records.
public struct CoreTaskDetail: Decodable, Sendable {
    public let task: Row
    public let criteria: [Criterion]
    public let rounds: [TodoRound]
    public let results: [TodoResult]?
    public let recap: TodoRecap?
    public let decisions: [JSONValue]
    public let links: [JSONValue]?
    /// What the task waits for and what it waited for before (#26743): active blockers first in the page's Blocked by.
    /// A record this build cannot read is left out rather than failing the page.
    public let gates: [Gate]?
    /// The open tasks waiting for this one to be done (#26743), the page's Blocks. Nil from a hub before it.
    public let blocks: [Dependent]?
    public let handoffs: [JSONValue]?

    private enum CodingKeys: String, CodingKey {
        case task, criteria, rounds, results, recap, decisions, links, gates, blocks, handoffs
    }

    public init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        task = try values.decode(Row.self, forKey: .task)
        criteria = try values.decode([Criterion].self, forKey: .criteria)
        rounds = try values.decode([TodoRound].self, forKey: .rounds)
        results = try values.decodeIfPresent([TodoResult].self, forKey: .results)
        recap = try values.decodeIfPresent(TodoRecap.self, forKey: .recap)
        decisions = try values.decode([JSONValue].self, forKey: .decisions)
        links = try values.decodeIfPresent([JSONValue].self, forKey: .links)
        gates = try values.decodeIfPresent([Lossy<Gate>].self, forKey: .gates)?.compactMap(\.value)
        blocks = try values.decodeIfPresent([Lossy<Dependent>].self, forKey: .blocks)?.compactMap(\.value)
        handoffs = try values.decodeIfPresent([JSONValue].self, forKey: .handoffs)
    }

    /// The blockers still in force, in the hub's order: the page's Blocked by.
    public var activeGates: [Gate] { (gates ?? []).filter { $0.state == .active } }

    /// One thing a task waits for before it starts (a `todo_done`, `pr_merged` or `manual_wait` gate, #26743): another
    /// task by its title, a pull request by its link, or something the owner marks done.
    public struct Gate: Decodable, Hashable, Identifiable, Sendable {
        public let id: String
        public let kind: Kind
        /// The task's id (`todoDone`), the pull request's link (`pullRequest`) or the owner's words (`manual`).
        public let target: String
        public let state: State
        /// A task blocker's task as the reader sees it; nil when it is gone or hidden (never shown as its id).
        public let targetTitle: String?
        public let targetStatus: TargetStatus?

        public enum Kind: Hashable, Sendable {
            case todoDone, pullRequest, manual
            case unknown(String)

            public init(rawValue: String) {
                self = switch rawValue {
                case "todo_done": .todoDone
                case "pr_merged": .pullRequest
                case "manual_wait": .manual
                default: .unknown(rawValue)
                }
            }

            public var rawValue: String {
                switch self {
                case .todoDone: "todo_done"
                case .pullRequest: "pr_merged"
                case .manual: "manual_wait"
                case .unknown(let raw): raw
                }
            }
        }

        public enum State: Hashable, Sendable {
            case active, satisfied, cancelled
            case unknown(String)

            init(rawValue: String) {
                self = switch rawValue {
                case "active": .active
                case "satisfied": .satisfied
                case "cancelled": .cancelled
                default: .unknown(rawValue)
                }
            }
        }

        /// Whether a task blocker's task is still open, done or cancelled.
        public enum TargetStatus: Hashable, Sendable {
            case open, done, cancelled
            case unknown(String)

            init(rawValue: String) {
                self = switch rawValue {
                case "open": .open
                case "done": .done
                case "cancelled": .cancelled
                default: .unknown(rawValue)
                }
            }
        }

        public init(id: String, kind: Kind, target: String, state: State = .active, targetTitle: String? = nil,
                    targetStatus: TargetStatus? = nil) {
            self.id = id
            self.kind = kind
            self.target = target
            self.state = state
            self.targetTitle = targetTitle
            self.targetStatus = targetStatus
        }

        private enum CodingKeys: String, CodingKey {
            case id, kind, target, state
            case targetTitle = "target_title"
            case targetStatus = "target_status"
        }

        public init(from decoder: Decoder) throws {
            let values = try decoder.container(keyedBy: CodingKeys.self)
            id = try values.decode(String.self, forKey: .id)
            kind = Kind(rawValue: try values.decode(String.self, forKey: .kind))
            target = try values.decode(String.self, forKey: .target)
            state = State(rawValue: try values.decode(String.self, forKey: .state))
            let title = try values.decodeIfPresent(String.self, forKey: .targetTitle)?.trimmingCharacters(in: .whitespacesAndNewlines)
            targetTitle = title?.isEmpty == false ? title : nil
            targetStatus = try values.decodeIfPresent(String.self, forKey: .targetStatus).map(TargetStatus.init(rawValue:))
        }
    }

    /// An open task waiting for this one to be done (#26743).
    public struct Dependent: Decodable, Hashable, Identifiable, Sendable {
        public let id: TaskID
        public let title: String

        public init(id: TaskID, title: String) {
            self.id = id
            self.title = title
        }
    }

    /// One array element that decodes, or nil for one this build cannot read.
    private struct Lossy<Value: Decodable>: Decodable {
        let value: Value?

        init(from decoder: Decoder) throws {
            value = try? Value(from: decoder)
        }
    }

    public struct Row: Decodable, Sendable {
        public let summary: TaskSummary
        public let notes: String
        public let createdAt: Date
        public let doneAt: Date?
        public let reopenedAt: Date?
        public let seenAt: Date?
        public let quiet: Bool
        public let stage: String?
        public let stageKind: String?
        public let externalRun: TaskExternalRun?
        public let agents: [Agent]
        public let images: [Image]?
        public let context: Context

        private enum CodingKeys: String, CodingKey {
            case notes, quiet, stage, agents, images
            case createdAt = "created_at"
            case doneAt = "done_at"
            case reopenedAt = "reopened_at"
            case seenAt = "seen_at"
            case stageKind = "stage_kind"
            case externalRun = "external_run"
        }

        public init(from decoder: Decoder) throws {
            let values = try decoder.container(keyedBy: CodingKeys.self)
            summary = try TaskSummary(from: decoder)
            notes = try values.decode(String.self, forKey: .notes)
            createdAt = try values.decode(Date.self, forKey: .createdAt)
            doneAt = try values.decodeIfPresent(Date.self, forKey: .doneAt)
            reopenedAt = try values.decodeIfPresent(Date.self, forKey: .reopenedAt)
            seenAt = try values.decodeIfPresent(Date.self, forKey: .seenAt)
            quiet = try values.decode(Bool.self, forKey: .quiet)
            stage = try values.decodeIfPresent(String.self, forKey: .stage)
            stageKind = try values.decodeIfPresent(String.self, forKey: .stageKind)
            externalRun = try values.decodeIfPresent(TaskExternalRun.self, forKey: .externalRun)
            agents = try values.decode([Agent].self, forKey: .agents)
            images = try values.decodeIfPresent([Image].self, forKey: .images)
            context = try Context(from: decoder)
        }
    }

    /// Detail fields supplied by the manager for execution and review.
    public struct Context: Decodable, Sendable {
        public let origin: String?
        public let planID: String?
        public let doneBy: String?
        public let doneReason: String?
        public let cancelledAt: Date?
        public let cancelledReason: String?
        public let startError: String?
        public let brief: JSONValue?
        public let supervision: JSONValue?
        public let ask: JSONValue?
        public let decisionReview: JSONValue?
        public let delivery: JSONValue?
        public let check: JSONValue?
        public let resultReport: JSONValue?
        public let runtimePhase: String?
        public let waitState: JSONValue?

        private enum CodingKeys: String, CodingKey {
            case origin, brief, supervision, ask, delivery, check
            case planID = "plan_id"
            case doneBy = "done_by"
            case doneReason = "done_reason"
            case cancelledAt = "cancelled_at"
            case cancelledReason = "cancelled_reason"
            case startError = "start_error"
            case decisionReview = "decision_review"
            case resultReport = "result_report"
            case runtimePhase = "runtime_phase"
            case waitState = "wait_state"
        }
    }

    public struct Criterion: Decodable, Sendable {
        public let criterion: String
        public let state: String
        public let evidence: String?
        public let change: String?
        public let changedAt: Date?

        private enum CodingKeys: String, CodingKey {
            case criterion, state, evidence, change
            case changedAt = "changed_at"
        }
    }

    public struct Agent: Decodable, Sendable {
        public let machineID: MachineID
        public let sessionID: SessionID
        public let title: String
        public let linkedAt: Date
        public let releasedAt: Date?

        private enum CodingKeys: String, CodingKey {
            case title
            case machineID = "machine_id"
            case sessionID = "session_id"
            case linkedAt = "linked_at"
            case releasedAt = "released_at"
        }
    }

    public struct Image: Decodable, Identifiable, Sendable {
        public let id: String
        public let mime: String
        public let width: Int
        public let height: Int
        public let name: String?
        public let size: Int?
    }
}

public struct CoreTaskTimeline: Decodable, Sendable {
    public let id: TaskID
    public let manager: TaskManagerID
    public let events: [Event]

    public struct Event: Decodable, Sendable {
        public let kind: Kind
        public let at: Date
        public let causeRef: Cause?

        private enum CodingKeys: String, CodingKey {
            case kind, at
            case causeRef = "cause_ref"
        }
    }

    public struct Cause: Decodable, Sendable {
        public let kind: String
        public let id: String
    }

    public enum Kind: Decodable, Sendable, Equatable {
        case created, started, delivered, closed, cancelled, reopened
        case unknown(String)

        public init(from decoder: Decoder) throws {
            let value = try decoder.singleValueContainer().decode(String.self)
            self = switch value {
            case "created": .created
            case "started": .started
            case "delivered": .delivered
            case "closed": .closed
            case "cancelled": .cancelled
            case "reopened": .reopened
            default: .unknown(value)
            }
        }
    }
}

public struct CoreTaskCreate: Encodable, Sendable {
    public let title: String
    public let notes: String?

    public init(title: String, notes: String? = nil) {
        self.title = title
        self.notes = notes
    }
}

public struct CoreTaskEdit: Encodable, Sendable {
    public let title: String?
    public let notes: String?
    public let done: Bool?

    public init(title: String? = nil, notes: String? = nil, done: Bool? = nil) {
        self.title = title
        self.notes = notes
        self.done = done
    }
}

/// A blocker to add to a task (#26743): wait for another task to be done, a pull request to merge, or something the
/// owner marks done.
public struct CoreTaskGateInput: Encodable, Hashable, Sendable {
    public let kind: String
    public let target: String

    public static func task(_ id: TaskID) -> CoreTaskGateInput { CoreTaskGateInput(kind: "todo_done", target: id.rawValue) }
    public static func pullRequest(_ url: String) -> CoreTaskGateInput { CoreTaskGateInput(kind: "pr_merged", target: url) }
    public static func manual(_ words: String) -> CoreTaskGateInput { CoreTaskGateInput(kind: "manual_wait", target: words) }

    private init(kind: String, target: String) {
        self.kind = kind
        self.target = target.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

public struct CoreTaskWritten: Decodable, Sendable {
    public let id: TaskID
    public let manager: TaskManagerID
    public let title: TaskTitle
    public let notes: String
    public let quiet: Bool
    public let createdAt: Date
    public let updatedAt: Date
    public let doneAt: Date?
    public let reopenedAt: Date?
    public let seenAt: Date?
    public let externalRun: TaskExternalRun?

    private enum CodingKeys: String, CodingKey {
        case id, manager, title, notes, quiet
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case doneAt = "done_at"
        case reopenedAt = "reopened_at"
        case seenAt = "seen_at"
        case externalRun = "external_run"
    }
}
