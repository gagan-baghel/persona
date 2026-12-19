import Foundation
import PersonaWire

/// What a closed task's Agent still has running (#25811): the hub closes a task the owner marks done or passes in the
/// app at once, without the main chat's confirmation card, and says in its answer what the task's Agent keeps running
/// (`still_running`, the generated `TodoStillRunning`, #25875), so the app can say so and offer its background work and
/// Undo. Absent when nothing runs, and from a hub before it. This is the app's reading of it: the kinds it knows, in the
/// hub's order, and the wake as a date.
nonisolated struct StillRunningWork: Decodable, Equatable, Sendable {
    /// What keeps running, in the hub's order (loop, background, monitor, wake).
    enum Kind: String, Sendable { case loop, background, monitor, wake }

    var machineID: String
    var sessionID: String
    /// The Agent's title.
    var agent: String
    var kinds: [Kind]
    /// When a wake-up is due (with `wake`).
    var wakeAt: Date?

    init(machineID: String, sessionID: String, agent: String, kinds: [Kind], wakeAt: Date? = nil) {
        self.machineID = machineID
        self.sessionID = sessionID
        self.agent = agent
        self.kinds = kinds
        self.wakeAt = wakeAt
    }

    /// The hub's `TodoStillRunning`: a kind this app does not know, or one said twice, is left out.
    init(_ wire: TodoStillRunning) {
        var seen = Set<Kind>()
        self.init(machineID: wire.machineId.rawValue, sessionID: wire.sessionId.rawValue, agent: wire.agent,
                  kinds: wire.kinds.compactMap(Kind.init(rawValue:)).filter { seen.insert($0).inserted },
                  wakeAt: wire.wakeAt.flatMap(JSON.parseDate))
    }

    /// Read as the generated `TodoStillRunning` reads it (odd fields never fail the answer they came in).
    init(from decoder: Decoder) throws {
        self.init(try TodoStillRunning(from: decoder))
    }

    /// Worth saying: an Agent and at least one thing it keeps running.
    var isSaid: Bool { !sessionID.isEmpty && !kinds.isEmpty }
}

/// A to-do write's answer: the to-do, and what its Agent still runs once the write closed it.
nonisolated struct TodoWriteReply: Sendable {
    var todo: TodoItem
    var stillRunning: StillRunningWork?
}
