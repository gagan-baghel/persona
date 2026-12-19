import Foundation
import PersonaWire

nonisolated struct WorkspaceManifest: Codable, Sendable {
    let version: Int
    let revision: UInt64
    let defaultTab: String
    let tabs: [WorkspaceTab]
    let routes: [String: [WorkspaceBlock]]

    enum CodingKeys: String, CodingKey {
        case version, revision, tabs, routes
        case defaultTab = "default_tab"
    }

    var orderedTabs: [WorkspaceTab] {
        tabs.sorted { ($0.order, $0.key) < ($1.order, $1.key) }
    }

    func blocks(for tab: WorkspaceTab) -> [WorkspaceBlock] {
        let route = WorkspaceRoute(tab.path).flatMap { route -> String? in
            if case .tab(let key) = route.destination { return key }
            return nil
        }
        return (routes[tab.key] ?? route.flatMap { routes[$0] } ?? []).sorted {
            ($0.order, $0.key) < ($1.order, $1.key)
        }
    }

    static func merge(_ entries: [(prefix: String, manifest: WorkspaceManifest)]) -> WorkspaceManifest? {
        guard let first = entries.first?.manifest else { return nil }
        guard entries.count > 1 else { return first }
        var tabs = first.tabs
        var routes = first.routes
        var tabKeys = Set(tabs.map(\.key))
        var nextOrder = (tabs.map(\.order).max() ?? 0) + 10
        for (prefix, extra) in entries.dropFirst() {
            for tab in extra.orderedTabs {
                let key = tabKeys.contains(tab.key) ? "\(prefix):\(tab.key)" : tab.key
                let routeKey = routes[key] != nil ? "\(prefix):\(tab.key)" : key
                tabKeys.insert(key)
                let path = key == tab.key ? tab.path : "/w/\(routeKey)"
                tabs.append(WorkspaceTab(key: key, title: tab.title, path: path, enabled: tab.enabled, order: nextOrder))
                nextOrder += 10
                if let blocks = extra.routes[tab.key] {
                    routes[routeKey] = blocks
                }
            }
        }
        return WorkspaceManifest(version: first.version, revision: first.revision, defaultTab: first.defaultTab, tabs: tabs, routes: routes)
    }
}

nonisolated struct WorkspaceTab: Codable, Sendable, Identifiable {
    let key: String
    let title: String
    let path: String
    let enabled: Bool
    let order: Int
    var id: String { key }
}

nonisolated struct WorkspaceBlock: Codable, Sendable, Identifiable {
    let key: String
    let title: String
    let source: String
    let topics: [String]?
    let enabled: Bool
    let order: Int
    var id: String { key }
}

nonisolated struct WorkspaceLayoutUpdate: Codable, Sendable {
    let version: Int
    let revision: UInt64
    var tabs: [Item]
    var routes: [String: [Item]]

    struct Item: Codable, Sendable, Identifiable {
        let key: String
        var enabled: Bool
        var order: Int
        var id: String { key }
    }

    init(_ manifest: WorkspaceManifest) {
        version = manifest.version
        revision = manifest.revision
        tabs = manifest.orderedTabs.map { Item(key: $0.key, enabled: $0.enabled, order: $0.order) }
        routes = manifest.routes.mapValues { blocks in
            blocks.sorted { ($0.order, $0.key) < ($1.order, $1.key) }
                .map { Item(key: $0.key, enabled: $0.enabled, order: $0.order) }
        }
    }

    mutating func updateOrder() {
        for index in tabs.indices { tabs[index].order = index }
        for route in Array(routes.keys) {
            for index in routes[route, default: []].indices { routes[route]?[index].order = index }
        }
    }
}

nonisolated struct WorkspaceBlockView: Codable, Sendable, Hashable {
    let version: Int
    let title: String
    let subtitle: String?
    let sections: [WorkspaceSection]

    enum CodingKeys: String, CodingKey { case version, title, subtitle, sections }
    private enum BridgeKeys: String, CodingKey { case key, primitives }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = try c.decode(String.self, forKey: .title)
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle)
        if c.contains(.sections) {
            version = try c.decode(Int.self, forKey: .version)
            sections = try c.decode([WorkspaceSection].self, forKey: .sections)
        } else {
            // M2-A's capbridge emits a flat list of primitives.
            let bridge = try decoder.container(keyedBy: BridgeKeys.self)
            version = 1
            sections = [WorkspaceSection(key: try bridge.decode(String.self, forKey: .key), title: nil,
                                         items: try bridge.decode([WorkspaceItem].self, forKey: .primitives))]
        }
    }

    func options(named key: String) -> [WorkspaceOption] {
        sections.lazy.flatMap(\.items).first { $0.fields.kind == .options && $0.fields.key == key }?.fields.options ?? []
    }
}

nonisolated struct WorkspaceSection: Codable, Sendable, Hashable, Identifiable {
    let key: String
    let title: String?
    let items: [WorkspaceItem]
    var id: String { key }
}

nonisolated struct WorkspaceItem: Codable, Sendable, Hashable {
    enum Kind: String, Sendable {
        case statGrid, progress, row, metric, markdown, breadcrumb, fileTree, diff, button, empty
        case disclosureList, sheet, picker, toggle, filterChips, swipeActions, card, list, actions, options
    }

    struct Fields: Codable, Sendable, Hashable {
        let type: String
        let key: String?
        let id: String?
        let title: String?
        let label: String?
        let subtitle: String?
        let description: String?
        let badge: String?
        let statusLabel: String?
        let tone: String?
        let value: JSONValue?
        let max: Double?
        let delta: String?
        let text: String?
        let stats: [WorkspaceStat]?
        let options: [WorkspaceOption]?
        let action: WorkspaceAction?
        let trailingActions: [WorkspaceTrailingAction]?
        let swipeActions: [WorkspaceTrailingAction]?
        let valueKey: String?
        let disabled: Bool?
        let diff: WorkspaceDiffSummary?
        let primitives: [WorkspaceItem]?
        let sections: [WorkspaceSection]?

        var kind: Kind? { Kind(rawValue: type) }

        enum CodingKeys: String, CodingKey {
            case type, key, id, title, label, subtitle, description, badge, tone, value, max, delta, text, stats
            case options, action, disabled, diff, primitives, sections
            case statusLabel = "status_label", trailingActions = "trailing_actions", swipeActions = "swipe_actions"
            case valueKey = "value_key"
        }
    }

    let fields: Fields
    let disclosure: [DisclosureNode]?
    let crumbs: [WorkspaceCrumb]?
    let files: [WorkspaceFile]?
    let actions: [WorkspaceAction]?

    private enum Keys: String, CodingKey { case nodes, items, parts, files, actions }

    init(from decoder: Decoder) throws {
        fields = try Fields(from: decoder)
        let c = try decoder.container(keyedBy: Keys.self)
        switch fields.kind {
        case .disclosureList, .list:
            disclosure = try c.decodeIfPresent([DisclosureNode].self, forKey: .nodes) ??
                c.decodeIfPresent([DisclosureNode].self, forKey: .items)
        default:
            disclosure = nil
        }
        crumbs = fields.kind == .breadcrumb
            ? try c.decodeIfPresent([WorkspaceCrumb].self, forKey: .parts) ?? c.decodeIfPresent([WorkspaceCrumb].self, forKey: .items)
            : nil
        files = fields.kind == .fileTree
            ? try c.decodeIfPresent([WorkspaceFile].self, forKey: .nodes) ?? c.decodeIfPresent([WorkspaceFile].self, forKey: .files)
            : nil
        actions = fields.kind == .actions || fields.kind == .swipeActions
            ? try c.decodeIfPresent([WorkspaceAction].self, forKey: .actions) ?? c.decodeIfPresent([WorkspaceAction].self, forKey: .items)
            : nil
    }

    func encode(to encoder: Encoder) throws {
        try fields.encode(to: encoder)
        var c = encoder.container(keyedBy: Keys.self)
        try c.encodeIfPresent(disclosure, forKey: .nodes)
        try c.encodeIfPresent(crumbs, forKey: .parts)
        try c.encodeIfPresent(files, forKey: .nodes)
        try c.encodeIfPresent(actions, forKey: .actions)
    }

    var identity: String {
        fields.type + "/" + (fields.key ?? fields.id ?? fields.title ?? fields.label ?? "")
    }
}

nonisolated struct WorkspaceStat: Codable, Sendable, Hashable {
    let label: String
    let value: JSONValue
    let tone: String?
}

nonisolated struct WorkspaceOption: Codable, Sendable, Hashable, Identifiable {
    let value: String
    let label: String
    let source: String?
    var id: String { value }
}

nonisolated struct WorkspaceCrumb: Codable, Sendable, Hashable {
    let label: String?
    let title: String?
    let action: WorkspaceAction?
}

nonisolated struct WorkspaceFile: Codable, Sendable, Hashable, Identifiable {
    let path: String
    let status: String?
    let index: String?
    let worktree: String?
    let added: Int?
    let deleted: Int?
    var id: String { path }
    var displayStatus: String {
        status ?? [index, worktree].compactMap { $0?.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }.joined(separator: " ")
    }
}

nonisolated struct WorkspaceDiffSummary: Codable, Sendable, Hashable {
    let added: Int
    let deleted: Int
    let summary: String?
}

nonisolated struct DisclosureNode: Codable, Sendable, Hashable, Identifiable {
    let key: String
    let parentID: String?
    let title: String
    var subtitle: String? = nil
    var badge: String? = nil
    var status: String? = nil
    var statusLabel: String? = nil
    var defaultExpanded: Bool? = nil
    var action: WorkspaceAction? = nil
    var trailingActions: [WorkspaceTrailingAction]? = nil
    var swipeActions: [WorkspaceTrailingAction]? = nil
    var actions: [WorkspaceAction]? = nil
    var diff: WorkspaceDiffSummary? = nil
    var id: String { key }

    enum CodingKeys: String, CodingKey {
        case key, title, subtitle, badge, status, action, actions, diff
        case parentID = "parent_id", statusLabel = "status_label", defaultExpanded = "default_expanded"
        case trailingActions = "trailing_actions", swipeActions = "swipe_actions"
    }
    private enum BridgeKeys: String, CodingKey { case id }

    init(key: String, parentID: String? = nil, title: String) {
        self.key = key
        self.parentID = parentID
        self.title = title
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decodeIfPresent(String.self, forKey: .key) ??
            decoder.container(keyedBy: BridgeKeys.self).decode(String.self, forKey: .id)
        parentID = try c.decodeIfPresent(String.self, forKey: .parentID)
        title = try c.decode(String.self, forKey: .title)
        subtitle = try c.decodeIfPresent(String.self, forKey: .subtitle)
        badge = try c.decodeIfPresent(String.self, forKey: .badge)
        status = try c.decodeIfPresent(String.self, forKey: .status)
        statusLabel = try c.decodeIfPresent(String.self, forKey: .statusLabel)
        defaultExpanded = try c.decodeIfPresent(Bool.self, forKey: .defaultExpanded)
        action = try c.decodeIfPresent(WorkspaceAction.self, forKey: .action)
        trailingActions = try c.decodeIfPresent([WorkspaceTrailingAction].self, forKey: .trailingActions)
        swipeActions = try c.decodeIfPresent([WorkspaceTrailingAction].self, forKey: .swipeActions)
        actions = try c.decodeIfPresent([WorkspaceAction].self, forKey: .actions)
        diff = try c.decodeIfPresent(WorkspaceDiffSummary.self, forKey: .diff)
    }
}

nonisolated struct WorkspaceTrailingAction: Codable, Sendable, Hashable {
    let label: String
    let action: WorkspaceAction
}

nonisolated struct WorkspaceAction: Codable, Sendable, Hashable {
    enum Kind: String, Sendable {
        case http, post, openRoute = "open_route", openAgentSession = "open_session", openWeb = "open_web", openSheet = "open_sheet"
    }

    let kind: String?
    let type: String?
    let label: String?
    let path: String?
    let route: String?
    let source: String?
    let url: String?
    let machineID: String?
    let sessionID: String?
    let method: String?
    let body: JSONValue?
    let payload: JSONValue?
    let confirm: String?
    let destructive: Bool?
    let refresh: [String]?
    let inputs: [Input]?

    struct Input: Codable, Sendable, Hashable, Identifiable {
        let key: String
        let label: String
        let type: String
        let source: String?
        let options: [WorkspaceOption]?
        var id: String { key }
    }

    enum CodingKeys: String, CodingKey {
        case kind, type, label, path, route, source, url, method, body, payload, confirm, destructive, refresh, inputs
        case machineID = "machine_id", sessionID = "session_id"
    }

    var destination: Kind? { (kind ?? type).flatMap(Kind.init(rawValue:)) }
}
