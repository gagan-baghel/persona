import Foundation
import Observation
import PersonaWire

nonisolated struct WorkspaceComponentList: Codable, Sendable {
    struct Entry: Codable, Sendable {
        let id: String
        let prefixes: [String]?
        let capabilities: [String]?
    }
    let components: [Entry]
}

nonisolated struct WorkspaceEndpoint: Sendable {
    static let defaultPrefix = "cap-workspace"
    static let prefix = "/api/v1/cap-workspace/"
    let path: String
    let query: [URLQueryItem]

    init?(_ source: String, allowedPrefixes: [String] = [Self.defaultPrefix]) {
        let path = String(source.prefix { $0 != "?" && $0 != "#" })
        let validPrefixes = allowedPrefixes.filter(Self.isValidComponentPrefix)
        let matched = validPrefixes.contains { p in
            let base = "/api/v1/\(p)/"
            return path.hasPrefix(base) && path.count > base.count
        }
        guard matched, !source.contains("#"), !source.contains(".."),
              let parts = URLComponents(string: source), parts.scheme == nil, parts.host == nil,
              Self.safePath(path), Self.safePath(parts.percentEncodedPath) else { return nil }
        self.path = parts.percentEncodedPath
        query = parts.queryItems ?? []
    }

    static func isValidComponentPrefix(_ prefix: String) -> Bool {
        guard !prefix.isEmpty, prefix.count <= 64 else { return false }
        return prefix.unicodeScalars.allSatisfy { s in
            (s.value >= 0x61 && s.value <= 0x7a) || (s.value >= 0x30 && s.value <= 0x39) || s == "-" || s == "_"
        }
    }

    static func discoverPrefixes(api: APIClient) async -> [String] {
        do {
            let data = try await api.request("GET", "/api/v1/components", followRedirects: false)
            let list = try await decode(WorkspaceComponentList.self, data: data)
            var found: [String] = []
            for c in list.components where c.capabilities?.contains("workspace_sdui_v1") == true {
                for p in c.prefixes ?? [] where isValidComponentPrefix(p) && !found.contains(p) {
                    found.append(p)
                }
            }
            guard !found.isEmpty else { return [defaultPrefix] }
            found.sort { a, b in
                if a == defaultPrefix { return true }
                if b == defaultPrefix { return false }
                return a < b
            }
            return found
        } catch {
            return [defaultPrefix]
        }
    }

    private static func safePath(_ path: String) -> Bool {
        var layer = path
        while true {
            guard WorkspaceRoute.isLocalPath(layer),
                  !layer.split(separator: "/").contains("."),
                  !layer.contains("?"), !layer.contains("#") else { return false }
            guard layer.contains("%") else { return true }
            guard let decoded = layer.removingPercentEncoding else { return false }
            layer = decoded
        }
    }

    static func nodeSource(_ id: String) -> String? {
        let unreserved = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")
        return id.addingPercentEncoding(withAllowedCharacters: unreserved).map { prefix + "ui/tree-node/" + $0 }
    }

    func fetchBlock(api: APIClient) async throws -> WorkspaceBlockPayload {
        var params = query
        if !params.contains(where: { $0.name == "ui" }) {
            params.append(URLQueryItem(name: "ui", value: "wire"))
        }
        let data = try await api.request("GET", path, repeated: params, followRedirects: false)
        return try await Task.detached(priority: .userInitiated) {
            try WorkspaceBlockPayload.decode(from: data)
        }.value
    }

    func fetch<T: Decodable & Sendable>(_ type: T.Type, api: APIClient) async throws -> T {
        let data = try await api.request("GET", path, repeated: query, followRedirects: false)
        return try await Self.decode(type, data: data)
    }

    static func decode<T: Decodable & Sendable>(_ type: T.Type, data: Data) async throws -> T {
        try await Task.detached(priority: .userInitiated) { try JSONDecoder().decode(type, from: data) }.value
    }
}

@MainActor @Observable final class WorkspaceStore {
    static let shared = WorkspaceStore()

    struct Presentation: Identifiable {
        let id = UUID()
        let group: String
    }

    struct Detail: Identifiable {
        let id: UUID
        let source: String
    }

    struct SourceContent {
        var view: WorkspaceBlockView? = nil
        var extensionView: ExtensionView? = nil
        var error: String? = nil
    }

    struct ActionRequest {
        let presentationID: UUID
        let endpoint: WorkspaceEndpoint
        let method: String
        let body: JSONValue?
        let refresh: [String]?
    }

    nonisolated enum Failure: LocalizedError {
        case unavailable, unsupported, invalidSource, action
        var errorDescription: String? {
            switch self {
            case .unavailable: String(localized: "Workspace Unavailable")
            case .unsupported: String(localized: "This workspace requires a newer version of Persona.")
            case .invalidSource: String(localized: "This workspace content can't be opened.")
            case .action: String(localized: "This workspace action can't be completed.")
            }
        }
    }

    nonisolated static let manifestSource = WorkspaceEndpoint.prefix + "manifest"
    private static let layoutSource = WorkspaceEndpoint.prefix + "layout"
    private static let layoutTopic = "cap.workspace.changed"
    private static let treeTopic = "cap.tree.changed"

    private(set) var presentation: Presentation?
    private(set) var pendingRoute: WorkspaceRoute?
    private(set) var manifest: WorkspaceManifest?
    private(set) var tabs: [WorkspaceTab] = []
    private(set) var selectedTab: WorkspaceTab?
    private(set) var blocks: [WorkspaceBlock] = []
    private(set) var detail: Detail?
    private(set) var contents: [String: SourceContent] = [:]
    private(set) var isWriting = false
    private(set) var manifestError: String?
    private(set) var actionError: String?
    private(set) var filters: [String: String] = [:]

    @ObservationIgnored private var api: (() -> APIClient)?
    @ObservationIgnored private weak var live: LiveConnection?
    @ObservationIgnored private var manifestTask: Task<Void, Never>?
    @ObservationIgnored private var loads: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var dirtySources: Set<String> = []
    @ObservationIgnored private var deferredPush: (WorkspaceRoute, WaterReminderOrigin)?
    @ObservationIgnored private var allowedPrefixes: [String] = [WorkspaceEndpoint.defaultPrefix]
    @ObservationIgnored private var primaryPrefix: String = WorkspaceEndpoint.defaultPrefix
    @ObservationIgnored private var primaryManifest: WorkspaceManifest?
    @ObservationIgnored private var extraManifests: [(prefix: String, manifest: WorkspaceManifest)] = []
    @ObservationIgnored private var extensionControllers: [String: WorkspaceExtensionBlockController] = [:]

    nonisolated static func safeSource(_ source: String, allowedPrefixes: [String] = [WorkspaceEndpoint.defaultPrefix]) -> String? {
        WorkspaceEndpoint(source, allowedPrefixes: allowedPrefixes) == nil ? nil : source
    }

    func open(_ group: String) {
        close()
        presentation = Presentation(group: group)
    }

    func openRoute(_ route: WorkspaceRoute, group: String) {
        if presentation?.group != group { open(group) }
        deferredPush = nil
        pendingRoute = route
        if manifest != nil { applyRoute() }
    }

    func openNotification(_ route: WorkspaceRoute, origin: WaterReminderOrigin, model: AppModel) {
        if let group = origin.group(model) {
            openRoute(route, group: group)
        } else if model.groupIDs.isEmpty {
            deferredPush = (route, origin)
        }
    }

    func pairedGroupsChanged(_ model: AppModel) {
        guard let (route, origin) = deferredPush, !model.groupIDs.isEmpty else { return }
        deferredPush = nil
        openNotification(route, origin: origin, model: model)
    }

    func attach(_ link: HubLink?, to id: UUID) {
        guard id == presentation?.id, link == nil || presentation?.group == link?.group else { return }
        let hadConnection = live != nil
        live?.onUnhandledTopic = nil
        live = nil
        api = nil
        cancelReads()
        guard let link else {
            if hadConnection { manifestError = Failure.unavailable.localizedDescription }
            return
        }
        api = { link.api }
        live = link.live
        live?.onUnhandledTopic = { [weak self] topic in self?.invalidate(topic) }
        refresh()
    }

    private func cancelReads() {
        manifestTask?.cancel()
        manifestTask = nil
        for task in loads.values { task.cancel() }
        loads = [:]
        dirtySources = []
    }

    func close() {
        live?.onUnhandledTopic = nil
        live = nil
        api = nil
        cancelReads()
        presentation = nil
        pendingRoute = nil
        deferredPush = nil
        manifest = nil
        tabs = []
        selectedTab = nil
        blocks = []
        detail = nil
        contents = [:]
        filters = [:]
        isWriting = false
        manifestError = nil
        actionError = nil
        allowedPrefixes = [WorkspaceEndpoint.defaultPrefix]
        primaryPrefix = WorkspaceEndpoint.defaultPrefix
        primaryManifest = nil
        extraManifests = []
        extensionControllers = [:]
    }

    @discardableResult
    func refresh() -> Task<Void, Never>? {
        guard let id = presentation?.id, let api = api?() else { return nil }
        if let manifestTask { return manifestTask }
        let task = Task {
            defer {
                if presentation?.id == id, !Task.isCancelled {
                    manifestTask = nil
                }
            }
            do {
                let prefixes = await WorkspaceEndpoint.discoverPrefixes(api: api)
                try Task.checkCancellation()
                guard presentation?.id == id else { return }
                var fetched: [(prefix: String, manifest: WorkspaceManifest)] = []
                var firstError: Error?
                for prefix in prefixes {
                    guard let endpoint = WorkspaceEndpoint("/api/v1/\(prefix)/manifest", allowedPrefixes: prefixes) else { continue }
                    do {
                        let m = try await endpoint.fetch(WorkspaceManifest.self, api: api)
                        if m.version == 1, !m.tabs.isEmpty { fetched.append((prefix, m)) }
                    } catch {
                        if firstError == nil { firstError = error }
                    }
                }
                try Task.checkCancellation()
                guard presentation?.id == id else { return }
                guard let merged = WorkspaceManifest.merge(fetched), let first = fetched.first else {
                    throw firstError ?? Failure.unavailable
                }
                allowedPrefixes = prefixes
                primaryPrefix = first.prefix
                primaryManifest = first.manifest
                extraManifests = Array(fetched.dropFirst())
                let existing = visibleSources
                try apply(merged)
                for source in visibleSources.intersection(existing) { load(source, refresh: true) }
            } catch {
                guard !Task.isCancelled, presentation?.id == id else { return }
                manifestError = (error as? APIError)?.status == 404 ? Failure.unavailable.localizedDescription : error.localizedDescription
            }
        }
        manifestTask = task
        manifestError = nil
        return task
    }

    private func apply(_ next: WorkspaceManifest) throws {
        guard next.version == 1 else { throw Failure.unsupported }
        if let manifest, manifest.revision > next.revision { return }
        manifest = next
        tabs = next.orderedTabs.filter(\.enabled)
        applyRoute()
    }

    private func applyRoute() {
        let fallback = tabs.first { $0.key == manifest?.defaultTab } ?? tabs.first
        let current = tabs.first { $0.key == selectedTab?.key } ?? fallback
        guard let route = pendingRoute else {
            setTab(current)
            return
        }
        pendingRoute = nil
        switch route.destination {
        case .tab(let requested):
            let direct = tabs.first { $0.key == requested || WorkspaceRoute($0.path) == route }
            let alias = switch requested {
            case "pools": "exec_pools"
            case "tree", "trees": "session_trees"
            default: requested
            }
            let target = direct ?? tabs.first { $0.key == alias }
            setTab(target ?? current)
            dismissDetail()
            if target == nil { actionError = String(localized: "This workspace page is unavailable.") }
        case .node(let node):
            setTab(tabs.first { $0.key == "session_trees" } ?? current)
            if let source = WorkspaceEndpoint.nodeSource(node) { showDetail(source) }
        }
    }

    func select(_ key: String) {
        guard let tab = tabs.first(where: { $0.key == key }) else { return }
        setTab(tab)
        dismissDetail()
        actionError = nil
    }

    private func setTab(_ tab: WorkspaceTab?) {
        if tab?.key != selectedTab?.key { filters = [:] }
        selectedTab = tab
        blocks = tab.flatMap { manifest?.blocks(for: $0).filter(\.enabled) } ?? []
        reconcile()
    }

    func source(for block: WorkspaceBlock) -> String { filters[block.source] ?? block.source }

    func selectFilter(_ source: String, for blockSource: String) {
        guard blocks.contains(where: { $0.source == blockSource }),
              Self.safeSource(source, allowedPrefixes: allowedPrefixes) != nil else { return }
        filters[blockSource] = source == blockSource ? nil : source
        reconcile()
    }

    func showDetail(_ source: String) {
        guard Self.safeSource(source, allowedPrefixes: allowedPrefixes) != nil else {
            actionError = Failure.invalidSource.localizedDescription
            return
        }
        detail = Detail(id: detail?.id ?? UUID(), source: source)
        reconcile()
    }

    func dismissDetail() {
        detail = nil
        reconcile()
    }

    private var visibleSources: Set<String> {
        var sources = Set(blocks.map { source(for: $0) })
        if let detail { sources.insert(detail.source) }
        return sources
    }

    private func reconcile() {
        let visible = visibleSources
        for source in Array(loads.keys) where !visible.contains(source) {
            loads.removeValue(forKey: source)?.cancel()
        }
        dirtySources.formIntersection(visible)
        contents = contents.filter { visible.contains($0.key) }
        extensionControllers = extensionControllers.filter { entry in
            visible.contains(entry.key) || blocks.contains(where: { $0.source == entry.key })
        }
        for source in visible { load(source) }
    }

    func extensionController(for source: String, baseSource: String? = nil) -> WorkspaceExtensionBlockController {
        let key = baseSource ?? source
        if let existing = extensionControllers[key] {
            existing.activeSource = source
            return existing
        }
        let controller = WorkspaceExtensionBlockController(baseSource: key, activeSource: source, store: self)
        extensionControllers[key] = controller
        return controller
    }

    func selectExtensionQuery(name: String, value: String, for baseSource: String) {
        guard var parts = URLComponents(string: baseSource) else { return }
        var items = (parts.queryItems ?? []).filter { $0.name != name }
        if !value.isEmpty {
            items.append(URLQueryItem(name: name, value: value))
        }
        parts.queryItems = items.isEmpty ? nil : items
        guard let next = parts.string else { return }
        if blocks.contains(where: { $0.source == baseSource }) {
            selectFilter(next, for: baseSource)
        } else if detail?.source == baseSource || detail != nil {
            showDetail(next)
        }
    }

    func applyExtensionView(_ view: ExtensionView, for source: String) {
        contents[source] = SourceContent(extensionView: view)
    }

    func performExtensionAction(_ payload: WorkspaceExtensionActionRequest, for source: String) async throws -> ExtensionActionResult {
        guard let api = api?(), let id = presentation?.id, !isWriting else { throw Failure.unavailable }
        guard let path = WorkspaceExtensionBlockController.actionPath(for: source),
              let endpoint = WorkspaceEndpoint(path, allowedPrefixes: allowedPrefixes) else {
            throw Failure.invalidSource
        }
        isWriting = true
        defer { if presentation?.id == id { isWriting = false } }
        let data = try await api.request("POST", endpoint.path, body: payload, followRedirects: false)
        return try await WorkspaceEndpoint.decode(ExtensionPageActionResult.self, data: data).result
    }

    func load(_ source: String, refresh: Bool = false) {
        guard let id = presentation?.id, let api = api?() else { return }
        if loads[source] != nil {
            if refresh { dirtySources.insert(source) }
            return
        }
        guard refresh || contents[source] == nil else { return }
        guard let endpoint = WorkspaceEndpoint(source, allowedPrefixes: allowedPrefixes) else {
            contents[source] = SourceContent(error: Failure.invalidSource.localizedDescription)
            return
        }
        loads[source] = Task {
            do {
                let payload = try await endpoint.fetchBlock(api: api)
                try Task.checkCancellation()
                guard presentation?.id == id else { return }
                switch payload {
                case .extensionView(let extView):
                    contents[source] = SourceContent(extensionView: extView)
                case .legacy(let view):
                    contents[source] = SourceContent(view: view)
                }
            } catch {
                guard !Task.isCancelled, presentation?.id == id else { return }
                contents[source] = SourceContent(
                    view: contents[source]?.view,
                    extensionView: contents[source]?.extensionView,
                    error: error.localizedDescription
                )
            }
            loads[source] = nil
            if dirtySources.remove(source) != nil { load(source, refresh: true) }
        }
    }

    func invalidate(_ topic: String) {
        guard presentation != nil else { return }
        if topic == Self.layoutTopic { refresh() }
        for block in blocks where block.topics?.contains(topic) == true {
            load(source(for: block), refresh: true)
        }
        if let detail, topic == Self.treeTopic { load(detail.source, refresh: true) }
    }

    func save(_ update: WorkspaceLayoutUpdate, for id: UUID) async throws {
        guard presentation?.id == id, let api = api?(), !isWriting else { throw Failure.unavailable }
        isWriting = true
        defer { if presentation?.id == id { isWriting = false } }
        var scoped = update
        if let primary = primaryManifest {
            let validTabs = Set(primary.tabs.map(\.key))
            scoped.tabs = scoped.tabs.filter { validTabs.contains($0.key) }
            scoped.routes = scoped.routes.filter { primary.routes[$0.key] != nil }
        }
        do {
            let data = try await api.request("PUT", "/api/v1/\(primaryPrefix)/layout", body: scoped, followRedirects: false)
            let canonical = try await WorkspaceEndpoint.decode(WorkspaceManifest.self, data: data)
            guard presentation?.id == id else { return }
            primaryManifest = canonical
            let combined = WorkspaceManifest.merge([(primaryPrefix, canonical)] + extraManifests) ?? canonical
            try apply(combined)
        } catch let error as APIError where error.status == 409 {
            _ = await manifestTask?.value
            if presentation?.id == id { _ = await refresh()?.value }
            throw error
        }
    }

    func options(for input: WorkspaceAction.Input, presentationID: UUID) async throws -> [WorkspaceOption] {
        guard presentation?.id == presentationID else { throw Failure.unavailable }
        if let options = input.options { return options }
        guard let source = input.source, let api = api?() else { throw Failure.invalidSource }
        let parts = source.split(separator: "#", maxSplits: 1).map(String.init)
        guard parts.count == 2, let endpoint = WorkspaceEndpoint(parts[0], allowedPrefixes: allowedPrefixes) else { throw Failure.invalidSource }
        let view = try await endpoint.fetch(WorkspaceBlockView.self, api: api)
        try Task.checkCancellation()
        guard presentation?.id == presentationID else { throw Failure.unavailable }
        guard view.version == 1 else { throw Failure.unsupported }
        return view.options(named: parts[1])
    }

    func prepare(_ action: WorkspaceAction, values: [String: JSONValue]) -> ActionRequest? {
        guard let id = presentation?.id,
              action.destination == .post || action.destination == .http,
              let source = action.url ?? action.path,
              let endpoint = WorkspaceEndpoint(source, allowedPrefixes: allowedPrefixes) else { return nil }
        let method = action.destination == .post ? "POST" : (action.method ?? "POST").uppercased()
        guard ["GET", "POST", "PUT", "PATCH", "DELETE"].contains(method) else { return nil }
        var body = action.body ?? action.payload
        if !values.isEmpty {
            guard body == nil || body?.object != nil else { return nil }
            body = .object((body?.object ?? [:]).merging(values) { _, input in input })
        }
        guard method != "GET" || body == nil else { return nil }
        return ActionRequest(presentationID: id, endpoint: endpoint, method: method, body: body, refresh: action.refresh)
    }

    func performConfirmed(_ confirmed: ActionRequest) async throws {
        guard let api = api?(), let id = presentation?.id, id == confirmed.presentationID, !isWriting else { throw Failure.unavailable }
        isWriting = true
        defer { if presentation?.id == id { isWriting = false } }
        do {
            _ = try await api.request(confirmed.method, confirmed.endpoint.path, repeated: confirmed.endpoint.query,
                                      body: confirmed.body, followRedirects: false)
        } catch {
            if presentation?.id == id { refreshAfterAction(confirmed) }
            throw error
        }
        if presentation?.id == id { refreshAfterAction(confirmed) }
    }

    private func refreshAfterAction(_ confirmed: ActionRequest) {
        let targets = Set(confirmed.refresh ?? [])
        if targets.contains(Self.manifestSource) || targets.contains(Self.layoutTopic) { refresh() }
        for source in visibleSources { load(source, refresh: true) }
    }

    func showError(_ error: Error) { actionError = error.localizedDescription }
    func clearError() { actionError = nil }
}
