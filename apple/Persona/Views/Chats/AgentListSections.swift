import Foundation

/// Forward To's Agents (#28723): the Agents list's agents in the list's order and under its headings, so an Agent is
/// where the user knows it from. Pinned, then the grouping's sections as `ChatsView` lays them out, each walked by
/// `AgentListRows` with every fold open (`searching`): a folded section's, a closed "N more idle"'s and the idle spaces'
/// or repositories' agents are listed in their place. The Needs You cards are not: their agents have rows in their
/// sections. Built from the list's own projection (`AgentListProjection.build`) with the list's own settings
/// (`AgentListSettings`), as the list is kept: no quick filter, no search.
enum AgentListSections {
    struct Section: Equatable, Sendable {
        var id: String
        var title: String
        var sessions: [Session]
    }

    /// The Agents list's sections now, for `model`'s hubs.
    @MainActor static func now(_ model: AppModel) -> [Section] {
        let settings = AgentListSettings.projection(model)
        let machines = model.scopedMachines()
        let projection = AgentListProjection.build(.init(sessions: model.sessionLists.sessions, machines: machines, settings: settings,
                                                          workspaces: WorkspaceCatalog.latest))
        let grouping = AgentListSettings.grouping()
        let live = projection.unpinned.filter { $0.state.isLive }
        var directions: (layout: DirectionAgentSections, title: (DirectionTree.Direction) -> String)?
        if grouping == .direction, let tree = model.directionTree {
            let layout = DirectionAgentSections.build(tree, shown: live, known: Set(model.sessionsNow.map(\.key)),
                                                      group: model.hub?.group ?? "", isMuted: model.isMuted)
            directions = (layout, { model.directionTitle($0) })
        }
        return build(projection, grouping: grouping, order: settings.order, machines: machines,
                     latestFirst: AgentListSettings.sort(model) == .updated, namesMachine: settings.machine.isEmpty,
                     todoGroups: grouping == .todo || (grouping == .direction && directions == nil)
                        ? TodosLogic.buildTodoAgentGroups(sessions: live, todos: TodoStore.shared.todos, isMuted: model.isMuted, keepEmpty: false) : [],
                     directions: directions)
    }

    /// The sections of `p` (the list's projection) for `grouping`: what `ChatsView`'s body draws, in its order.
    /// `latestFirst`: Recently Updated's machine order; `namesMachine`: a space's heading names its machine (no machine
    /// menu); `todoGroups`: By To-do's sections (`TodosLogic.buildTodoAgentGroups`); `directions`: By Pinned's layout.
    static func build(_ p: AgentListProjection, grouping: DevGrouping, order: AgentListOrder, machines: [Machine],
                      latestFirst: Bool = false, namesMachine: Bool = true, todoGroups: [TodoAgentGroup] = [],
                      directions: (layout: DirectionAgentSections, title: (DirectionTree.Direction) -> String)? = nil) -> [Section] {
        let rows = AgentListRows(order: order, grouping: grouping, searching: true, isFolded: { _ in false })
        let machineTitle = { (ref: MachineRef) in machines.first { $0.ref == ref }?.title ?? ref.id }
        let live = p.unpinned.filter { $0.state.isLive }
        var out: [Section] = []
        if !p.pinnedAgents.isEmpty {
            out.append(Section(id: "pinned", title: String(localized: "section.pinned", defaultValue: "Pinned"), sessions: p.pinnedAgents))
        }
        switch grouping {
        case .recent:
            out.append(Section(id: "recent", title: String(localized: "Recently Used"), sessions: AgentListOrder.recent(p.unpinned)))
        case .todo:
            out += todoGroups.map { Section(id: $0.key, title: $0.name, sessions: rows.todos([$0], isFolded: { _ in false })) }
        case .direction:
            if let directions {
                out += directions.layout.entries.map { e in
                    Section(id: e.key, title: directions.title(e.direction), sessions: e.tasks.flatMap { $0.lines.compactMap(\.session) })
                }
                out += directions.layout.others.map { Section(id: $0.key, title: $0.name, sessions: rows.todos([$0], isFolded: { _ in false })) }
            } else {
                // without a tree (it is being read), By To-do, as the list draws it then
                out += todoGroups.map { Section(id: $0.key, title: $0.name, sessions: rows.todos([$0], isFolded: { _ in false })) }
            }
        case .state:
            let byRank = Dictionary(grouping: live, by: order.section)
            out += AgentPhaseSection.allCases.map { phase in
                Section(id: "state/" + phase.key, title: phase.title, sessions: order.ordered(byRank[phase.rawValue] ?? []))
            }
        case .machine:
            out += AgentListOrder.machines(machines, live: live, latestFirst: latestFirst).map { m in
                Section(id: "machine/" + m.ref.path, title: m.title, sessions: rows.machines(live, order: [m.ref]))
            }
        case .app:
            out += p.apps.map { Section(id: $0.id, title: $0.title, sessions: rows.apps([$0])) }
        case .repo:
            for host in p.tree {
                let named = { (name: String) in p.byHost ? "\(name) · \(machineTitle(host.ref))" : name }
                let quiet = host.repos.filter(rows.isQuiet)
                out += host.repos.filter { !rows.isQuiet($0) }.map { r in
                    Section(id: r.id, title: named(r.name), sessions: rows.repos([RepoTree.Host(ref: host.ref, repos: [r])], byHost: false))
                }
                if !quiet.isEmpty {
                    out.append(Section(id: "quiet:" + host.id, title: named(String(localized: "Idle Repositories")),
                                       sessions: rows.repos([RepoTree.Host(ref: host.ref, repos: quiet)], byHost: false)))
                }
            }
        case .space:
            let hosts: [MachineRef?] = p.byHost ? RepoTree.hostOrder(Set((p.active + p.quiet).map(\.machineRef)), machines: machines.map(\.ref)) : [nil]
            for host in hosts {
                let active = p.active.filter { host == nil || $0.machineRef == host }
                let quiet = p.quiet.filter { host == nil || $0.machineRef == host }
                out += active.map { g in
                    Section(id: g.id, title: namesMachine || host != nil ? "\(g.name) · \(machineTitle(g.machineRef))" : g.name,
                            sessions: rows.spaces(active: [g], quiet: [], hosts: nil))
                }
                if !quiet.isEmpty {
                    let title = String(localized: "Idle Spaces")
                    out.append(Section(id: "quiet:" + (host?.path ?? ""), title: host.map { "\(title) · \(machineTitle($0))" } ?? title,
                                       sessions: rows.spaces(active: [], quiet: quiet, hosts: nil)))
                }
            }
        }
        return out.filter { !$0.sessions.isEmpty }
    }
}
