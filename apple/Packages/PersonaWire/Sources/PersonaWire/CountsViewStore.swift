/// The surface table's IDs. Inbox IDs are reserved until the manager publishes them in the counts schema.
public nonisolated enum CountsID: CaseIterable, Hashable, Sendable {
    case agentsNeedsYou
    case todosNeedsYou
    case personaCards
    case inboxUnread
    case inboxAction

    public func count(in view: CountsView) -> CountsViewCount? {
        switch self {
        case .agentsNeedsYou: view.counts.agentsNeedsYou
        case .todosNeedsYou: view.counts.todosNeedsYou
        case .personaCards: view.counts.personaCards
        case .inboxUnread, .inboxAction: nil
        }
    }
}

public nonisolated enum CountsResolution: Equatable, Sendable {
    case authoritative(Int)
    case legacyHub
    case unavailable

    /// A legacy count supplies the entire surface and is evaluated only when every hub in scope is legacy.
    public func number(legacy fallback: () -> Int?) -> Int? {
        switch self {
        case .authoritative(let n): n
        case .legacyHub: fallback()
        case .unavailable: nil
        }
    }
}

/// Last manager views and their scope, keyed by the app's paired hub identity. Own this value on the same
/// serialized path as the socket and roster. Use a separate snapshot for each credential context.
public nonisolated struct CountsViewStore: Sendable {
    public enum Scope: Equatable, Sendable {
        case manager(String)
        case allManagers
    }

    public struct HubSnapshot: Codable, Equatable, Sendable {
        fileprivate var kept: [String: CountsViewPayload] = [:]
        fileprivate var roster: [String: CountsRosterEntry]?

        public var views: [String: CountsView] { kept.mapValues(\.view) }

        public func view(for manager: String) -> CountsView? { kept[manager]?.view }
    }

    public typealias Snapshot = [String: HubSnapshot]

    /// Only hubs that advertised counts have a snapshot. The cached roster allows a complete scope on cold start.
    public private(set) var snapshot: Snapshot
    private var legacyHubs: Set<String> = []

    /// Load the credential-scoped snapshot before feeding socket events. A late disk read must not replace live state.
    public init(snapshot: Snapshot = [:]) {
        self.snapshot = snapshot
    }

    /// Pass the features of an authenticated hello, including on reconnect. A dropped socket needs no update.
    public mutating func applyHello(features: [String], for hub: String) {
        if features.contains(CountsViewMessage.feature) {
            legacyHubs.remove(hub)
            if snapshot[hub] == nil { snapshot[hub] = HubSnapshot() }
        } else {
            legacyHubs.insert(hub)
            snapshot.removeValue(forKey: hub)
        }
    }

    /// Feed frames from the current socket in receive order. A null view or a duplicate rev leaves the snapshot intact.
    @discardableResult
    public mutating func receive(_ message: CountsViewMessage, from hub: String) -> Bool {
        guard snapshot[hub] != nil, let incoming = message.payload else { return false }
        if let kept = snapshot[hub]?.kept[message.manager]?.view,
           kept.epoch == incoming.view.epoch, kept.rev >= incoming.view.rev {
            return false
        }
        snapshot[hub]?.kept[message.manager] = incoming
        return true
    }

    /// Apply a successful, complete roster read. Connection errors and partial lists leave the last roster intact.
    public mutating func applyRoster(_ entries: [CountsRosterEntry], for hub: String) {
        guard var state = snapshot[hub] else { return }
        let installed = entries.filter { $0.installing == nil }
        let roster = Dictionary(installed.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        state.roster = roster
        state.kept = state.kept.filter { id, _ in
            guard let entry = roster[id] else { return false }
            return !entry.online || entry.countsView == true
        }
        snapshot[hub] = state
    }

    /// Forget the hub's roster and views. Persist the resulting snapshot (or remove the credential's cache).
    public mutating func signOut(of hub: String) {
        snapshot.removeValue(forKey: hub)
        legacyHubs.remove(hub)
    }

    /// Sum the requested IDs for every installed manager in scope. An uncovered ID, manager or hub makes the
    /// whole number unavailable. Zero is authoritative only when the views supply it.
    public func resolve(_ ids: Set<CountsID>, in scopes: [String: Scope]) -> CountsResolution {
        guard !ids.isEmpty, !scopes.isEmpty else { return .unavailable }
        if scopes.keys.allSatisfy(legacyHubs.contains) { return .legacyHub }

        var total = 0
        for (hub, scope) in scopes {
            guard let state = snapshot[hub], let roster = state.roster else { return .unavailable }
            let managers = switch scope {
            case .manager(let id): roster[id].map { [$0] } ?? []
            case .allManagers: Array(roster.values)
            }
            guard !managers.isEmpty else { return .unavailable }
            for manager in managers {
                guard !manager.online || manager.countsView == true,
                      let view = state.kept[manager.id]?.view else { return .unavailable }
                for id in ids {
                    guard let count = id.count(in: view) else { return .unavailable }
                    let sum = total.addingReportingOverflow(count.n)
                    guard !sum.overflow else { return .unavailable }
                    total = sum.partialValue
                }
            }
        }
        return .authoritative(total)
    }
}
