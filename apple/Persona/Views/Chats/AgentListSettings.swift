import SwiftUI

/// What the Agents list keeps (#28723): its grouping, its order and its filters, kept on this device (and the order on
/// the hub), read the same way by the list (`AgentsList`) and by what lists the Agents as the list does while it is not
/// on screen: Forward To (`AgentListSections`). The list adds what only it holds while it is open (`Live`): a quick
/// filter, a search, the rows a quick filter keeps.
@MainActor
enum AgentListSettings {
    nonisolated static let groupingKey = "dev.grouping"
    nonisolated static let sortKey = "dev.sort"
    nonisolated static let machineKey = "dev.machineFilter"
    nonisolated static let harnessKey = "dev.harnessFilter"
    nonisolated static let projectKey = "dev.projectFilter"
    nonisolated static let modelKey = "dev.modelFilter"
    nonisolated static let pinnedOnlyKey = "dev.pinnedOnly"
    nonisolated static let searchAsCodeKey = "dev.searchAsCode"
    nonisolated static let showEmptyWorkspacesKey = "dev.showEmptyWorkspaces"

    /// What the open list holds on top of what it keeps; none of it: the list as it is kept.
    struct Live: Equatable {
        /// The native Agent console (#17129): by machine, its terminal agents.
        var console = false
        var quick = AgentFilter.all
        var query = ""
        var scope = AgentSearchScope.all
        var kept = Set<SessionKey>()
        var includeHidden = false
        var revealAgentIntroducedUnread = false
    }

    private static func stored(_ key: String) -> String { StoredValue(wrappedValue: "", key).wrappedValue }
    private static func stored(_ key: String) -> Bool { StoredValue(wrappedValue: false, key).wrappedValue }

    /// The grouping in use (`DevGrouping.resolved`); the console's is by machine.
    static func grouping(console: Bool = false) -> DevGrouping {
        console ? .machine : DevGrouping.resolvedNow(StoredValue(wrappedValue: DevGrouping.standard, groupingKey).wrappedValue)
    }

    /// The order in use: the hub's where it keeps one (#21953), else this device's.
    static func sort(_ model: AppModel) -> AgentSort {
        let own = StoredValue(wrappedValue: AgentSort.state, sortKey).wrappedValue
        return model.isDemo ? own : model.hub?.agentsDisplay.sort ?? own
    }

    /// The group of hubs the list is narrowed to (`HubFilter.shown`, #11657).
    static func hubFilter(_ model: AppModel) -> String { HubFilter.shown(stored(HubFilter.key), current: model.hub?.group) }

    /// The hub the machine menu or the hub filter picked, if any.
    static func selectedHub(_ model: AppModel) -> String? {
        let machine: String = stored(machineKey)
        if !machine.isEmpty { return MachineRef(path: machine).group }
        let hub = hubFilter(model)
        return hub.isEmpty ? nil : String(hub.dropFirst())
    }

    /// What the list asks its hubs for.
    static func listQuery(_ model: AppModel, live: Live = .init()) -> SessionListQuery {
        var q = SessionListQuery(state: live.quick.state?.rawValue ?? "", text: live.query)
        q.includeHidden = live.includeHidden
        let machine: String = stored(machineKey)
        if !machine.isEmpty { q.machine = MachineRef(path: machine).id }
        let hub = selectedHub(model)
        let links = model.links.filter { hub == nil || $0.group == hub }
        let pins = links.contains { !$0.pins.pins.sessions.isEmpty || !$0.pins.pins.spaces.isEmpty }
        let mutes = links.contains { !$0.pins.mutes.sessions.isEmpty || !$0.pins.mutes.spaces.isEmpty }
        q.legacy = AgentListLoadingPolicy.runtime(grouping: grouping(console: live.console), filter: live.quick, query: live.query,
                                                  hasPins: pins, hasMutes: mutes)
        return q
    }

    /// The rows seen during this visit that keep their place (#12514): none when seen rows leave with their chat.
    static func heldSeen(_ model: AppModel) -> [SessionKey: AgentListOrder.Held] {
        model.seenRows == .stay ? model.seenThisVisit : [:]
    }

    /// The projection's settings: small value inputs, not a fingerprint of the inventory.
    static func projection(_ model: AppModel, live: Live = .init()) -> AgentListProjection.Settings {
        var preferences: [String: AgentListProjection.Preferences] = [:]
        for link in model.links { preferences[link.group] = .init(pins: link.pins.pins, mutes: link.pins.mutes) }
        return .init(grouping: grouping(console: live.console).rawValue, sort: sort(model).rawValue, filter: live.quick,
                     runningTerminalOnly: live.console, query: live.query,
                     searchScope: live.scope,
                     searchAsCode: stored(searchAsCodeKey),
                     machine: stored(machineKey), harness: stored(harnessKey), project: stored(projectKey), model: stored(modelKey),
                     pinnedOnly: stored(pinnedOnlyKey), showEmptyWorkspaces: stored(showEmptyWorkspacesKey), hub: hubFilter(model),
                     multiHub: model.isMultiHub, kept: live.kept,
                     held: model.heldInList, heldJustFinished: model.heldJustFinished, heldSeen: heldSeen(model), preferences: preferences,
                     pagedGroups: Set(model.sessionLists.lists.filter { $0.value.paged }.keys),
                     listQuery: listQuery(model, live: live), sideFold: model.sideFoldGroups, spaceOrders: model.sessionLists.spaceOrders,
                     hideAgentIntroducedUnreadGroups: model.hideAgentIntroducedUnreadGroups,
                     revealAgentIntroducedUnread: live.revealAgentIntroducedUnread)
    }
}
