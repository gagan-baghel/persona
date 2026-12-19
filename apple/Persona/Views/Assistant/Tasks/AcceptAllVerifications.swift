import Foundation

/// Selects the displayed verification rounds. The hub rechecks each round before accepting it.
nonisolated enum AcceptAllVerifications {
    struct Request: Equatable, Sendable {
        let conversation: String
        let items: [AcceptVerificationItem]
    }

    static let minimum = 2
    static let maximum = 50

    static func request(conversation: String, main: String?, group: String, rows: [ActionTrayContent.Row],
                        todos: [String: TodoItem], interactions: [Interaction]) -> Request? {
        guard !conversation.isEmpty, conversation == main, rows.count >= minimum else { return nil }
        let asking = Set(interactions.map(\.sessionKey))
        var items: [AcceptVerificationItem] = []
        for row in rows {
            guard case .entry(.task(let id, _, _)) = row, let todo = todos[id],
                  todo.doneAt == nil, !todo.isCancelled, todo.reviewState == .userCheck, !todo.decisionDismissed,
                  todo.delivery?.waitsForOwner != true else { continue }
            if let ask = todo.ask {
                guard (ask.outcome ?? "").isEmpty || ask.outcome == "done" else { continue }
                guard (ask.question ?? "").isEmpty, (ask.options ?? []).isEmpty else { continue }
            }
            guard !todo.activeAgents.contains(where: {
                asking.contains(SessionKey(group: group, machineID: $0.machineID, sessionID: $0.sessionID))
            }) else { continue }
            items.append(AcceptVerificationItem(todoID: id, askedAt: todo.openAsk?.askedAt))
            if items.count == maximum { break }
        }
        guard items.count >= minimum else { return nil }
        return Request(conversation: conversation, items: items)
    }
}
