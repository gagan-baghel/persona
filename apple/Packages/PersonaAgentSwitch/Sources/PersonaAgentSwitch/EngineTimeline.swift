import Foundation
import PersonaWire

public enum HistorySourceState: Equatable, Sendable {
    case unloaded, loading, ready(hasMore: Bool), unavailable, failed
}

public struct HistorySource<Item: Sendable>: Sendable {
    public let items: [Item]
    public let state: HistorySourceState

    /// Pass the source transcript in its existing order, oldest first.
    public init(items: [Item], state: HistorySourceState) {
        self.items = items
        self.state = state
    }
}

public struct HistoryWindow: Equatable, Hashable, Sendable {
    public let index: Int
    public let session: SwitchSessionKey
    public let engine: AgentSwitchEngine
    public let after: Date?
    public let until: Date?
    public var isCurrent: Bool { until == nil }
}

public struct EngineHistorySection<Item: Sendable>: Sendable {
    public let window: HistoryWindow
    public let items: [Item]
    public let state: HistorySourceState
}

public struct EngineTimeline<Item: Sendable>: Sendable {
    /// All the windows, including empty ones, in the Hub's order.
    public let sections: [EngineHistorySection<Item>]
    /// The newest contiguous sections, including the current one and the first incomplete window.
    public let visibleSections: ArraySlice<EngineHistorySection<Item>>
    /// The next oldest page to load or retry, in the current or an earlier session.
    public let next: HistoryWindow?

    public static func stitch<ID: Hashable>(
        current: SwitchSession, sources: [SessionID: HistorySource<Item>],
        id: (Item) -> ID, timestamp: (Item) -> Date?
    ) -> Self {
        let windows = Self.windows(for: current)
        let bySession = Dictionary(grouping: windows, by: \.session.sessionID)
        var sections = windows.map { window in
            EngineHistorySection<Item>(window: window, items: [], state: sources[window.session.sessionID]?.state ?? .unloaded)
        }
        var incomplete = Set<Int>()
        for (sessionID, own) in bySession {
            let source = sources[sessionID] ?? HistorySource(items: [], state: .unloaded)
            let earliestTime = source.items.lazy.compactMap(timestamp).first
            var lastTime = earliestTime
            var seen = Set<ID>()
            var split: [Int: [Item]] = [:]
            for item in source.items where seen.insert(id(item)).inserted {
                lastTime = timestamp(item) ?? lastTime
                let home = own.last { window in
                    guard let after = window.after, let lastTime else { return window.index == own[0].index }
                    return lastTime > after
                } ?? own[0]
                split[home.index, default: []].append(item)
            }
            for window in own {
                sections[window.index] = EngineHistorySection(window: window, items: split[window.index] ?? [], state: source.state)
                if !complete(window, first: own[0], state: source.state, earliestTime: earliestTime) {
                    incomplete.insert(window.index)
                }
            }
        }
        let next = incomplete.max()
        return Self(sections: sections, visibleSections: sections[(next ?? 0)...], next: next.map { windows[$0] })
    }

    private static func complete(_ window: HistoryWindow, first: HistoryWindow, state: HistorySourceState, earliestTime: Date?) -> Bool {
        switch state {
        case .ready(hasMore: false), .unavailable: return true
        case .ready(hasMore: true):
            guard window.index != first.index, let after = window.after, let earliestTime else { return false }
            return earliestTime <= after
        case .unloaded, .loading, .failed: return false
        }
    }

    private static func windows(for current: SwitchSession) -> [HistoryWindow] {
        var result: [HistoryWindow] = []
        var after: Date?
        for leg in current.earlierLegs {
            guard !leg.sessionId.rawValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  let until = JSON.parseDate(leg.until), after.map({ $0 <= until }) ?? true else {
                result.removeAll()
                after = nil
                break
            }
            let session = SwitchSessionKey(machineID: current.session.machineID, sessionID: leg.sessionId)
            result.append(HistoryWindow(index: result.count, session: session, engine: leg.agent, after: after, until: until))
            after = until
        }
        result.append(HistoryWindow(index: result.count, session: current.session, engine: current.engine, after: after, until: nil))
        return result
    }
}

public enum EngineHistoryRoute {
    /// Input is the listed rows. An independently listed session keeps its own route.
    public static func activeSession(for requested: SwitchSessionKey, listed: [SwitchSession]) -> SwitchSessionKey? {
        guard !listed.contains(where: { $0.session == requested }) else { return nil }
        return listed.first { row in
            row.session.machineID == requested.machineID && row.earlierLegs.contains { $0.sessionId == requested.sessionID }
        }?.session
    }
}

public struct EngineHandoff: Equatable, Sendable {
    public struct CompactReference: Equatable, Sendable {
        public let handoffID: String
        public let todoID: String
        public let fromTier: String?
        public let toTier: String?
    }

    public let from: AgentSwitchEngine
    public let to: AgentSwitchEngine
    public let model: String?
    public let resumed: Bool
    public let text: String
    public let compact: CompactReference?

    /// Use the transcript parser's already unescaped context attributes and body.
    public init?(kind: String, attributes: [String: String], text: String) {
        guard kind == "engine-switch",
              let fromName = Self.value("from", in: attributes),
              let toName = Self.value("to", in: attributes) else { return nil }
        from = AgentSwitchEngine(rawValue: fromName)
        to = AgentSwitchEngine(rawValue: toName)
        if let handoffID = Self.value("handoff_id", in: attributes),
           let todoID = Self.value("todo_id", in: attributes) {
            compact = CompactReference(handoffID: handoffID, todoID: todoID,
                                       fromTier: Self.value("from_tier", in: attributes),
                                       toTier: Self.value("to_tier", in: attributes))
        } else {
            guard from != to, AgentSwitchEngine.all.contains(from), AgentSwitchEngine.all.contains(to) else { return nil }
            compact = nil
        }
        model = Self.value("model", in: attributes)
        resumed = compact == nil && attributes["resumed"] == "1"
        self.text = text
    }

    private static func value(_ key: String, in attributes: [String: String]) -> String? {
        attributes[key]?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty
    }
}
