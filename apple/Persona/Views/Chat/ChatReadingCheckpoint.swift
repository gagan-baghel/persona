import Foundation

/// The order belongs to one published transcript. Scrolling consults only the visible IDs.
struct ChatReadingCheckpoint {
    /// SessionKey.path keeps the original machine/session spelling only for the default group.
    static func storageKey(_ session: SessionKey) -> String { "chat.read." + session.path }

    struct Scope: Equatable {
        let session: SessionKey
        let history: String?
        let clearFloor: Int?

        static func current(in store: ChatStore) -> Self? {
            let window = store.blocksWindow
            guard !store.showingEarlierHistory, store.history == window.history else { return nil }
            // The earlier items disappear before their replacement blocks are published.
            if let floor = store.clearFloorSeq, let first = window.firstSequence, first <= floor { return nil }
            return Self(session: store.key, history: window.history, clearFloor: store.clearFloorSeq)
        }
    }

    enum Position: Equatable {
        case newest
        case line(String, history: String?)

        func save(to defaults: UserDefaults, key: String) {
            switch self {
            case .newest: defaults.removeObject(forKey: key)
            case .line(let line, let history):
                if let history { defaults.set(["history": history, "line": line], forKey: key) }
                else { defaults.set(line, forKey: key) }
            }
        }
    }

    private(set) var scope: Scope?
    private var order: [String: Int] = [:]
    private(set) var top: String?
    private var pending = false

    mutating func commit(_ lines: [ChatLine], scope: Scope?, style: ChatStyle, visible: [String]) {
        self.scope = scope
        order.removeAll(keepingCapacity: true)
        if scope != nil {
            for (rank, line) in lines.enumerated() {
                if style == .assistant {
                    switch line.content {
                    case .day, .feed, .quick: continue
                    default: break
                    }
                }
                order[line.id] = rank
            }
        }
        updateVisible(visible)
    }

    mutating func updateVisible(_ ids: [String]) {
        var first = Int.max
        top = nil
        for id in ids {
            if let rank = order[id], rank < first {
                first = rank
                top = id
            }
        }
    }

    mutating func beginVisit() { pending = true }

    /// Background, termination and tab departure can all end the same visit.
    mutating func leave(scope: Scope?, nearNewest: Bool, landing: Bool) -> Position? {
        guard pending else { return nil }
        pending = false
        guard let scope, scope == self.scope, !landing else { return nil }
        if nearNewest { return .newest }
        return top.map { .line($0, history: scope.clearFloor == nil ? nil : scope.history) }
    }
}
