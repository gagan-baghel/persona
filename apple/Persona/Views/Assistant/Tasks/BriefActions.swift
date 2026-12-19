import SwiftUI

/// The buttons of the `brief` cards (#2320): Accept / Got It / Take Recommendation on a to-do to verify, Handled on a
/// question that can wait. What each one came to is kept here by row, not in the card, so a card drawn again (scrolled away
/// and back, or another briefing listing the same round) still says what happened.
@MainActor @Observable final class BriefActions {
    /// What became of a button.
    enum Outcome: Equatable, Sendable {
        /// Its request is out: another tap does nothing.
        case busy
        /// The hub took the to-do: Accepted, Noted or Recommendation Taken.
        case taken(BriefBody.Row.Take)
        /// The task ended without delivering a recommendation or another agent turn.
        case completed
        /// The question left the queue.
        case marked
        /// 409: that round was over, or the question was not in the queue any more.
        case alreadyHandled
        /// 404: the hub has no such route (rolled back past the item's routes), so the button goes.
        case hubTooOld
    }

    static let shared = BriefActions()

    private(set) var outcomes: [String: Outcome] = [:]
    /// Transient local state after a 422 `todo_accept_delivery_changed` refusal while refreshing `acceptance_recheck`.
    /// Stores the `supervision.updatedAt` observed at request time so a newer server review clears stale local waits.
    private(set) var awaitingRecheck: [String: Date?] = [:]
    /// Inline per-card error messages for Pass failures so errors stay contextual instead of covering chat messages.
    private(set) var inlineErrors: [String: String] = [:]
    /// The hub of the conversation the card is in.
    @ObservationIgnored private let api: (String) -> APIClient?
    /// Says why a request failed; the button works again.
    @ObservationIgnored private let failed: (String) -> Void
    /// After a to-do was taken: its state changed on the hub.
    @ObservationIgnored private let taken: () -> Void
    /// Writes completion through the shared index so the pending tray updates as soon as the PATCH succeeds.
    @ObservationIgnored private let complete: (String, APIClient) async throws -> Void
    /// The manager a request about a to-do names (`TodoStore.named`): its own, whichever assistant is current.
    @ObservationIgnored private let named: (String) -> String?
    /// The manager a request about a question of a conversation's briefing names (`AppModel.feedManager`), by the
    /// conversation and its group.
    @ObservationIgnored private let feedManager: (String, String) -> String?

    init(api: @escaping (String) -> APIClient? = { AppModel.shared.api($0) },
         failed: @escaping (String) -> Void = { AppModel.shared.toast = Toast($0, style: .error) },
         taken: @escaping () -> Void = { TasksStore.shared.reloadTodos() },
         complete: @escaping (String, APIClient) async throws -> Void = { id, api in
             _ = try await TodoStore.shared.update(id: id, done: true, api: api)
         },
         named: @escaping (String) -> String? = { TodoStore.shared.named($0) },
         feedManager: @escaping (String, String) -> String? = { AppModel.shared.feedManager(of: $0, group: $1) }) {
        self.api = api
        self.failed = failed
        self.taken = taken
        self.complete = complete
        self.named = named
        self.feedManager = feedManager
    }

    /// A round of a to-do: the same round listed by two briefings is one button.
    private static func key(accepting row: BriefBody.Row, group: String) -> String { key(accepting: row.id, askedAt: row.askedAt, group: group) }
    private static func key(accepting id: String, askedAt: String?, group: String) -> String { "\(group)|accept|\(id)|\(askedAt ?? "")" }
    private static func key(marking row: BriefBody.Row, group: String) -> String { "\(group)|later|\(row.id)" }

    func outcome(accepting row: BriefBody.Row, group: String = "") -> Outcome? { outcomes[Self.key(accepting: row, group: group)] }
    /// The same, by the to-do and its round: a row that only reads it (`DecisionRow`) need not build a `BriefBody.Row`.
    func outcome(accepting id: String, askedAt: String?, group: String = "") -> Outcome? {
        outcomes[Self.key(accepting: id, askedAt: askedAt, group: group)]
    }
    func outcome(marking row: BriefBody.Row, group: String = "") -> Outcome? { outcomes[Self.key(marking: row, group: group)] }

    /// True after a 422 `todo_accept_delivery_changed` refusal while waiting for the refreshed `acceptance_recheck`.
    /// Automatically yields once the server advances `supervision.updatedAt`.
    func isAwaitingRecheck(accepting id: String, askedAt: String?, group: String = "", supervisionUpdatedAt: Date? = nil) -> Bool {
        let key = Self.key(accepting: id, askedAt: askedAt, group: group)
        guard let seenAt = awaitingRecheck[key] else { return false }
        if let current = supervisionUpdatedAt, let seen = seenAt, current > seen {
            return false
        }
        return true
    }

    func inlineError(accepting id: String, askedAt: String?, group: String = "") -> String? {
        inlineErrors[Self.key(accepting: id, askedAt: askedAt, group: group)]
    }

    func clearInlineError(accepting id: String, askedAt: String?, group: String = "") {
        inlineErrors[Self.key(accepting: id, askedAt: askedAt, group: group)] = nil
    }

    /// Accept, Got It or Take Recommendation (`POST /api/v1/todos/{id}/accept` with the row's round).
    func accept(_ row: BriefBody.Row, group: String, inlineError: Bool = false, supervisionUpdatedAt: Date? = nil) async {
        guard let take = row.take, let askedAt = row.askedAt, !askedAt.isEmpty else { return }
        await run(Self.key(accepting: row, group: group), group: group, done: .taken(take), took: taken,
                  failure: { String(localized: "Couldn't accept: \($0)") },
                  inlineError: inlineError, supervisionUpdatedAt: supervisionUpdatedAt) {
            // passed while its Agent still runs something (#25811): said, with View and Undo
            if let work = try await $0.manager(self.named(row.id)).acceptTodo(row.id, askedAt: askedAt) {
                StillRunningNotice.show(work, title: row.title, todoID: row.id, passed: true, group: group)
            }
        }
    }

    /// Single-tap Pass for a recovered or legacy `user_check` task whose `ask` payload is absent (`PATCH done=true`).
    func passDirectly(todoID: String, group: String, inlineError: Bool = false, supervisionUpdatedAt: Date? = nil) async {
        guard !todoID.isEmpty else { return }
        await run(Self.key(accepting: todoID, askedAt: nil, group: group), group: group, done: .taken(.accept), took: taken,
                  failure: { String(localized: "Couldn't accept: \($0)") }, terminalErrors: false,
                  inlineError: inlineError, supervisionUpdatedAt: supervisionUpdatedAt) { api in
            // a Pass: what still runs is said as passed (#25811)
            try await StillRunningContext.$passing.withValue(true) { try await self.complete(todoID, api) }
        }
    }

    /// End a decision task through PATCH done=true, never through /accept or interaction resolution.
    func completeDirectly(_ row: BriefBody.Row, group: String) async {
        guard row.isDecision, !row.id.isEmpty, row.askedAt?.isEmpty == false else { return }
        await run(Self.key(accepting: row, group: group), group: group, done: .completed, took: taken,
                  failure: { String(localized: "Couldn't complete the task: \($0)") }, terminalErrors: false) {
            try await self.complete(row.id, $0)
        }
    }

    /// Handled (`POST /api/v1/later/{id}/handled`).
    /// `conversation`: the one whose briefing has the question; the route names none, so its manager is named.
    func markHandled(_ row: BriefBody.Row, group: String, conversation: String = "") async {
        await run(Self.key(marking: row, group: group), group: group, done: .marked, took: {}, failure: { String(localized: "Couldn't mark it as handled: \($0)") }) {
            try await $0.manager(self.feedManager(conversation, group)).laterHandled(row.id)
        }
    }

    private func run(_ key: String, group: String, done: Outcome, took: () -> Void, failure: (String) -> String,
                     terminalErrors: Bool = true, inlineError: Bool = false, supervisionUpdatedAt: Date? = nil,
                     _ call: (APIClient) async throws -> Void) async {
        guard outcomes[key] == nil else { return }
        inlineErrors[key] = nil
        guard let api = api(group) else {
            let message = failure(String(localized: "Not connected to a hub [Todo Store 04f822]"))
            if inlineError { inlineErrors[key] = message } else { failed(message) }
            return
        }
        outcomes[key] = .busy
        do {
            try await call(api)
            outcomes[key] = done
            awaitingRecheck[key] = nil
            took()
        } catch let e as APIError where terminalErrors && e.status == 409 {
            outcomes[key] = .alreadyHandled
            awaitingRecheck[key] = nil
        } catch let e as APIError where terminalErrors && e.status == 404 {
            outcomes[key] = .hubTooOld
            awaitingRecheck[key] = nil
        } catch let e as APIError where e.status == 422 && e.code == "todo_accept_delivery_changed" {
            // The hub paused Pass and queued supervisor re-review; show the status inline on the card and refresh todos.
            outcomes[key] = nil
            awaitingRecheck[key] = supervisionUpdatedAt
            took()
        } catch {
            // A 502 (a decision's recommendation that didn't reach its Agent), a 503 or no answer: nothing was taken.
            outcomes[key] = nil
            let message = failure(error.localizedDescription)
            if inlineError {
                inlineErrors[key] = message
            } else {
                failed(message)
            }
        }
    }
}

/// Where a recommended-setup line's Open Settings goes (#5804): the Settings page its mechanism is turned on at.
@MainActor enum BriefSetupPages {
    /// The Settings pages to show, in order.
    static func path(_ page: BriefBody.Setup.Page) -> NavigationPath {
        var path = NavigationPath()
        switch page {
        case .triage:
            path.append(SettingsPage.triage)
        case .superviseModel:
            path.append(SettingsPage.modelConfiguration)
            path.append(ModelPurposeRoute(id: ModelConfigurationModel.supervise))
        case .standingAuthorizations:
            path.append(SettingsPage.assistant)
            path.append(SettingsPage.standingAuthorizations)
        }
        return path
    }

    static func open(_ page: BriefBody.Setup.Page, in model: AppModel = .shared) {
        model.settingsPath = path(page)
        model.showSettings()
    }
}
