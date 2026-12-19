import Foundation
import PersonaWire

/// Manual mark as read (#7356, docs/protocol/agent-states.md "Seen"): the hub's switch, the same on every device
/// (GET/PUT /api/v1/read-settings and the `read_settings` event). Off, the default, opening a conversation or an Agent
/// marks it seen as always; on, only Mark as read does.
nonisolated struct ReadSettings: Decodable, Equatable, Sendable {
    var manual: Bool
    /// This device may change it (an answer-only device may not).
    var canWrite: Bool

    enum CodingKeys: String, CodingKey { case manual, canWrite = "can_write" }

    init(manual: Bool, canWrite: Bool) {
        self.manual = manual
        self.canWrite = canWrite
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        manual = (try? c.decodeIfPresent(Bool.self, forKey: .manual)) ?? false
        canWrite = (try? c.decodeIfPresent(Bool.self, forKey: .canWrite)) ?? false
    }
}

/// What Settings shows of the hub's answer: `supported` is false on a hub from before the switch.
nonisolated struct ReadSettingsState: Equatable, Sendable {
    var supported: Bool
    var canWrite: Bool
}

extension APIClient {
    /// The switch; nil from a hub from before it (404), where it is off and cannot be turned on.
    func readSettings() async throws -> ReadSettings? {
        do {
            return try await get("/api/v1/read-settings", as: ReadSettings.self)
        } catch let e as APIError where e.status == 404 {
            return nil
        }
    }

    func setManualRead(_ on: Bool) async throws -> ReadSettings {
        try JSON.decoder.decode(ReadSettings.self, from: try await request("PUT", "/api/v1/read-settings", body: ["manual": on]))
    }
}

/// Manual mark as read for every paired hub group (#7356): each hub keeps its own switch, so a session is gated by the
/// value of its own group. Reads, writes and pushes are ordered per group: a read that started while a write was out
/// may have read the hub before the write landed, so it is dropped and read again once the write settles; a response
/// older than the latest read, write or push of its group is dropped too.
nonisolated struct ReadSwitchSync: Equatable, Sendable {
    private(set) var values: [String: Bool]
    private var generation: [String: UInt64] = [:]
    private var writing: [String: Int] = [:]
    private var readAgain: Set<String> = []

    init(values: [String: Bool] = [:]) { self.values = values }

    func manual(in group: String) -> Bool { values[group] ?? false }

    private mutating func bump(_ group: String) -> UInt64 {
        let next = (generation[group] ?? 0) &+ 1
        generation[group] = next
        return next
    }

    /// A read is about to start; nil while a write of the group is out (it is read again when the write settles).
    mutating func startRead(_ group: String) -> UInt64? {
        guard (writing[group] ?? 0) == 0 else {
            readAgain.insert(group)
            return nil
        }
        return bump(group)
    }

    /// The hub answered a read; true when it was applied. `manual` nil: an old hub without the switch (off).
    @discardableResult mutating func finishRead(_ group: String, token: UInt64, manual: Bool?) -> Bool {
        guard token == generation[group], (writing[group] ?? 0) == 0 else { return false }
        values[group] = manual ?? false
        return true
    }

    /// The user flips the switch: shown at once. Returns the token its answer is matched against.
    mutating func startWrite(_ group: String, manual: Bool) -> UInt64 {
        writing[group, default: 0] += 1
        values[group] = manual
        return bump(group)
    }

    /// The write settled: `manual` is the hub's answer, or nil when it refused (then `before` is put back, unless a
    /// newer write or push came since). Returns whether the group should be read again now.
    mutating func finishWrite(_ group: String, token: UInt64, manual: Bool?, before: Bool) -> Bool {
        writing[group] = max((writing[group] ?? 1) - 1, 0)
        if token == generation[group] { values[group] = manual ?? before }
        guard writing[group] == 0, readAgain.contains(group) else { return false }
        readAgain.remove(group)
        return true
    }

    /// A `read_settings` push: the hub's value now, newer than any request on its way.
    mutating func pushed(_ group: String, manual: Bool) {
        _ = bump(group)
        values[group] = manual
    }

    /// A pairing forgotten: its value goes with it.
    mutating func forget(_ group: String) {
        values[group] = nil
        _ = bump(group)
        writing[group] = nil
        readAgain.remove(group)
    }
}
