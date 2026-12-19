import Foundation
import Observation

/// Settings › Notifications › Low-Distraction Mode (#8157): the hub's push grading switch, read and written through
/// `GET` / `PUT /api/v1/push/ln-mode` (docs/server/server.md "Push grading"). The hub turns it on unless the owner saved
/// off (#22449), so the page never makes a value up: nothing is shown until the hub answers, and a hub with no answer (a
/// failed read, an older hub without the route, an answer without the switch) shows no switch rather than an off one.
/// A change shows at once; the hub's answer then stands, and a refusal puts the switch back.
@Observable final class LowDistractionModel {
    struct Deps {
        var read: () async throws -> LnModeResponse
        var write: (Bool) async throws -> LnModeResponse = { LnModeResponse(enabled: $0) }
        /// The hub kept a change: the switch as it answered.
        var saved: (Bool) -> Void = { _ in }
        /// A change that did not go through: the switch is back, the error is for the person.
        var failed: (Error) -> Void = { _ in }
    }

    /// What the switch shows: the hub's last answer, or a change waiting for it. Nil until the hub has answered.
    private(set) var enabled: Bool?
    /// The latest change: an answer to an earlier read or change does not undo a later one.
    @ObservationIgnored private var latest = 0
    @ObservationIgnored private let deps: Deps

    init(deps: Deps) { self.deps = deps }

    /// Reads the switch. A read without an answer leaves what is shown: nothing before the first answer, else that answer.
    func load() async {
        let request = latest
        guard let answer = try? await deps.read().enabled, request == latest else { return }
        enabled = answer
    }

    /// Shows `on` at once and saves it. Nothing before the hub answered: there is no switch to change then. Returns the
    /// saving under way, for tests.
    @discardableResult
    func set(_ on: Bool) -> Task<Void, Never>? {
        guard let before = enabled, before != on else { return nil }
        enabled = on
        latest += 1
        let request = latest
        return Task {
            do {
                let saved = try await deps.write(on).enabled
                guard request == latest else { return }
                enabled = saved
                deps.saved(saved)
            } catch {
                guard request == latest else { return }
                enabled = before
                deps.failed(error)
            }
        }
    }
}
