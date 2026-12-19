import Foundation
import PersonaWire

/// What the notch island and the Dock badge show, from the hub's counts views (`{"type":"counts"}` events, one view per
/// manager, decoded with PersonaWire's generated `CountsView`): the same categories and order as the desktop shell's
/// island (desktop/src/island-model.ts): Needs you, then Working, then Unread. Counts are the managers' own; the Mac adds
/// them up over managers and never counts on its own (docs/protocol/counts.md).
public struct IslandModel: Equatable, Sendable {
    public struct Side: Equatable, Sendable {
        public var category: String
        public var count: Int
        public var symbol: String
    }

    public var left: Side?
    public var right: Side?
    public var badge: Int

    public static let empty = IslandModel(left: nil, right: nil, badge: 0)

    public var isHidden: Bool { left == nil }

    public static func make(needsYou: Int, working: Int, unread: Int) -> IslandModel {
        let sides = [
            Side(category: "needs_you", count: needsYou, symbol: "exclamationmark.circle.fill"),
            Side(category: "working", count: working, symbol: "circle.dotted"),
            Side(category: "unread", count: unread, symbol: "circle.fill"),
        ].filter { $0.count > 0 }
        return IslandModel(left: sides.first, right: sides.dropFirst().first, badge: needsYou)
    }
}

/// Keeps the latest view per manager (a new epoch replaces, a higher rev wins within one) and adds them up.
public struct CountsBook: Sendable {
    public private(set) var views: [String: CountsView] = [:]

    public init() {}

    /// Takes one `counts` event; returns whether anything changed.
    @discardableResult
    public mutating func take(event json: Data) -> Bool {
        struct Event: Decodable {
            let manager: String?
            let view: CountsView
        }
        guard let event = try? JSONDecoder().decode(Event.self, from: json) else { return false }
        let manager = event.manager ?? ""
        if let kept = views[manager], kept.epoch == event.view.epoch, kept.rev >= event.view.rev { return false }
        views[manager] = event.view
        return true
    }

    public var needsYou: Int { views.values.reduce(0) { $0 + ($1.counts.agentsNeedsYou?.n ?? 0) + ($1.counts.todosNeedsYou?.n ?? 0) } }

    public var personaCards: Int { views.values.reduce(0) { $0 + ($1.counts.personaCards?.n ?? 0) } }
}
