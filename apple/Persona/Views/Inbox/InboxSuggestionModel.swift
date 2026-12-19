import Foundation
import Observation

/// The suggestion card's logic (docs/assistant/inbox.md): confirm / edit then confirm / reject / say a word, each one request with the
/// version the card shows, so a suggestion the manager replaced meanwhile is never run: the hub answers 409
/// `suggestion_stale` with the item as it is, the card says 「建议已更新」 and draws the new one.
@MainActor @Observable
final class InboxSuggestionModel {
    /// The request in flight (the card disables its buttons, the pressed one spins).
    private(set) var busy: String?
    /// 「建议已更新」 after a stale answer, until the next action.
    private(set) var notice: String?
    /// Why the last action failed.
    private(set) var error: String?

    private let itemID: String
    private let senderScope: () -> String
    private let send: (String, InboxSuggestionBody) async throws -> InboxItem
    private let retrying: ((String) async throws -> InboxItem)?
    private let apply: (InboxItem) -> Void

    /// `send` posts to the hub (`APIClient.inboxSuggestion`); `retry` asks it to retry failed handling
    /// (`APIClient.retryInbox`; nil: Try Again says "Please try again." through `send`); `apply` puts the item it answers
    /// into the list.
    init(itemID: String, senderScope: @escaping () -> String = { "" },
         send: @escaping (String, InboxSuggestionBody) async throws -> InboxItem,
         retry: ((String) async throws -> InboxItem)? = nil, apply: @escaping (InboxItem) -> Void) {
        self.itemID = itemID
        self.senderScope = senderScope
        self.send = send
        self.retrying = retry
        self.apply = apply
    }

    /// The app's own: the hub of the moment and the inbox store.
    /// `manager`: the item's (its list's stamp), whose suggestion it is.
    static func live(_ itemID: String, manager: String? = nil) -> InboxSuggestionModel {
        let api = { () throws -> APIClient in
            guard let api = AppModel.shared.api?.manager(AppModel.shared.itemManager(manager)) else { throw APIError(status: 0, message: String(localized: "Not connected to the hub [Inbox Suggestion Model e21521]")) }
            return api
        }
        return InboxSuggestionModel(itemID: itemID,
                                    senderScope: { (try? api().outboundSenderScope) ?? "" },
                                    send: { id, body in try await api().inboxSuggestion(id, body) },
                                    retry: { id in try await api().retryInbox(id) },
                                    apply: { InboxStore.shared.put($0, manager: manager) })
    }

    /// send / start / got it / confirm, with `text` when the user changed the words (edit).
    @discardableResult
    func confirm(_ s: InboxItem.Suggestion, text: String? = nil, due: String? = nil, selectedSender: String? = nil) async -> InboxSuggestionOutcome? {
        let t = text?.trimmingCharacters(in: .whitespacesAndNewlines)
        return await run("confirm", s, text: t == nil || t == s.text ? nil : t, due: due, selectedSender: selectedSender)
    }

    @discardableResult
    func reject(_ s: InboxItem.Suggestion) async -> InboxSuggestionOutcome? { await run("reject", s, text: nil) }

    /// say a word: the words go back to the processing conversation, which suggests again. Empty words do nothing.
    @discardableResult
    func instruct(_ s: InboxItem.Suggestion, _ words: String) async -> InboxSuggestionOutcome? {
        let w = words.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !w.isEmpty else { return nil }
        return await run("instruct", s, text: w)
    }

    /// Try Again on handling that failed (docs/assistant/inbox.md "Retry failed handling"), as the web's: the item's
    /// manager retries the handling itself (`POST /api/v1/inbox/{id}/retry`) and the item it answers, handling again,
    /// replaces the failed one. Turned down, the item as the hub has it comes in its place, with the hub's words: as a
    /// notice when the item moved on meanwhile, as the error when settings or policy keep the AI twin off it. A hub from
    /// before the route (404 / 405; it announces none) gets the request it had then: "Please try again." said to the
    /// processing conversation, as the bulk Done falls back to one item at a time (`InboxStore.fileDone`).
    @discardableResult
    func retry() async -> InboxSuggestionOutcome? {
        guard let retrying else { return await instruct(.withoutSuggestion, InboxEventText.retryInstruction) }
        guard busy == nil else { return nil }
        busy = "retry"
        notice = nil
        error = nil
        let outcome: InboxSuggestionOutcome
        var said: String?
        do {
            outcome = .done(try await retrying(itemID))
        } catch let e as APIError where e.status == 404 || e.status == 405 {
            busy = nil
            return await instruct(.withoutSuggestion, InboxEventText.retryInstruction)
        } catch {
            outcome = InboxSuggestionOutcome.retried(error, expectedItemID: itemID)
            said = (error as? APIError).map(InboxSuggestionOutcome.message(for:)) // as `of` words them
        }
        busy = nil
        switch outcome {
        case .done(let item):
            apply(item)
        case .stale(let item):
            if let item { apply(item) }
            notice = said
        case .failed(let words, let item):
            if let item { apply(item) }
            error = words
        }
        return outcome
    }

    private func run(_ action: String, _ s: InboxItem.Suggestion, text: String?, due: String? = nil, selectedSender: String? = nil) async -> InboxSuggestionOutcome? {
        guard busy == nil else { return nil }
        busy = action
        notice = nil
        error = nil
        defer { busy = nil }
        let sender = action == "confirm" ? selectedSender?.trimmingCharacters(in: .whitespacesAndNewlines) : nil
        let body = InboxSuggestionBody(version: s.version, action: action, text: text, due: due,
                                       selectedSender: sender?.isEmpty == false ? sender : nil,
                                       clientID: UUID().uuidString)
        let outcome: InboxSuggestionOutcome
        do {
            outcome = .done(try await send(itemID, body))
        } catch {
            if OutboundSenderError.isSenderInvalidationError(error) {
                OutboundSendersCache.shared.invalidateInbox(scope: senderScope(), itemID: itemID)
            }
            outcome = InboxSuggestionOutcome.of(error, expectedItemID: itemID)
        }
        switch outcome {
        case .done(let item):
            apply(item)
        case .stale(let item):
            if let item { apply(item) }
            notice = String(localized: "Suggestion updated")
        case .failed(let words, let item):
            if let item { apply(item) }
            error = words
        }
        return outcome
    }
}
