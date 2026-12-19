import Foundation
import PersonaWire

/// Bound to one hub and one credential context. The transport supplies authentication to this request.
public actor IntegrationsClient {
    public typealias Transport = @Sendable (URLRequest) async throws -> (Data, HTTPURLResponse)

    private static let managerHeader = "X-Persona-Manager"
    private static let builtInManager = IntegrationManagerID("assistant")
    private let baseURL: URL
    private let extensionRoot: String
    private let language: @Sendable () -> String?
    private let transport: Transport

    /// Pass false when the hub hello does not advertise the renamed extension routes.
    public init(
        baseURL: URL,
        usesExtensionRoutes: Bool,
        language: @escaping @Sendable () -> String? = { nil },
        transport: @escaping Transport
    ) {
        self.baseURL = baseURL
        self.extensionRoot = usesExtensionRoutes ? "extensions" : "plugins"
        self.language = language
        self.transport = transport
    }

    /// The roster is a hub-level read. A bare 404 is the pre-roster hub response.
    public func roster() async throws(IntegrationFailure) -> IntegrationRoster? {
        do throws(IntegrationFailure) {
            let result: IntegrationRoster = try await get(["managers"], manager: nil)
            let ids = result.managers.map(\.id)
            guard Self.validManager(result.defaultManager), ids.allSatisfy(Self.validManager),
                  Set(ids).count == ids.count else { throw .invalidResponse }
            return result
        } catch .http(status: 404, code: nil, message: _) {
            return nil
        }
    }

    public func catalog(for manager: IntegrationManagerID) async throws(IntegrationFailure) -> IntegrationCatalogSource {
        guard Self.validManager(manager) else { throw .unknownManager }
        if let roster = try await roster() {
            guard let entry = roster.managers.first(where: { $0.id == manager }) else { throw .unknownManager }
            guard entry.online else { throw .offline }
            if entry.capabilitiesCatalogV1 == true {
                let catalog: CapabilityCatalog = try await get(["assistant", "capabilities"], query: langQuery(), manager: manager)
                try validate(catalog, manager: manager)
                return .capabilities(catalog)
            }
            if entry.integrationsProjectionV1 == true {
                let catalog: IntegrationCatalog = try await get(["assistant", "integrations"], manager: manager)
                try validate(catalog.availability, manager: manager)
                for item in catalog.items { try validate(item, manager: manager) }
                let counts = catalog.counts
                guard min(counts.all, counts.channels, counts.data, counts.tools) >= 0 else { throw .invalidResponse }
                return .projection(catalog)
            }
        } else if manager != Self.builtInManager {
            throw .unknownManager
        }
        return .legacy(await legacyCatalog(for: manager))
    }

    /// Reads one canonical capability detail from `GET /api/v1/assistant/capabilities/{kind}/{id}`.
    /// Accepts any non-empty `kind` (including `builtin_module` and `.unknown(raw)`) for forward compatibility.
    public func capabilityDetail(for ref: CapabilityRef) async throws(IntegrationFailure) -> CapabilityDetail {
        let manager = IntegrationManagerID(ref.manager.rawValue)
        guard Self.validManager(manager) else { throw .unknownManager }
        guard !ref.id.rawValue.isEmpty, !ref.kind.rawValue.isEmpty else { throw .unsupportedResource }
        let detail: CapabilityDetail = try await get(
            ["assistant", "capabilities", ref.kind.rawValue, ref.id.rawValue],
            query: langQuery(),
            manager: manager
        )
        try validate(detail.item, manager: manager)
        for section in detail.sections { try validate(section.ref, manager: manager) }
        guard detail.item.ref == ref || detail.sections.contains(where: { $0.ref == ref }) else { throw .scopeMismatch }
        return detail
    }

    /// Persists one built-in module switch on the target manager via `PUT /api/v1/assistant/modules`.
    public func setModuleEnabled(
        _ moduleID: CapabilityModuleID,
        enabled: Bool,
        for manager: IntegrationManagerID
    ) async throws(IntegrationFailure) -> ModuleSwitchView {
        guard Self.validManager(manager) else { throw .unknownManager }
        guard !moduleID.rawValue.isEmpty else { throw .unsupportedResource }
        let body: Data
        do {
            body = try JSONEncoder().encode(ModuleSwitchUpdate(module: moduleID.rawValue, state: enabled ? .enabled : .disabled))
        } catch {
            throw .invalidDraft
        }
        return try await request(["assistant", "modules"], method: "PUT", query: [], manager: manager, body: body)
    }

    /// Requests a hub-managed restart for the target manager via `POST /api/v1/managers/{id}/restart`.
    public func restartManager(_ manager: IntegrationManagerID) async throws(IntegrationFailure) -> ManagerRestartReceipt {
        guard Self.validManager(manager) else { throw .unknownManager }
        let receipt: ManagerRestartReceipt = try await request(["managers", manager.rawValue, "restart"], method: "POST", query: [], manager: nil, body: nil)
        if let owner = receipt.manager, !owner.isEmpty, owner != manager.rawValue {
            throw .scopeMismatch
        }
        return receipt
    }

    public func detail(for ref: IntegrationRef) async throws(IntegrationFailure) -> IntegrationDetail {
        guard !ref.id.rawValue.isEmpty, IntegrationKind.all.contains(ref.kind) else { throw .unsupportedResource }
        let detail: IntegrationDetail = try await get(["assistant", "integrations", ref.kind.rawValue, ref.id.rawValue], manager: ref.manager)
        try validate(detail.item, manager: ref.manager)
        try validate(detail.availability, manager: ref.manager)
        for section in detail.sections { try validate(section.ref, manager: ref.manager) }
        // A legacy link can resolve to its owning integration. Its resource still appears among the sections.
        guard detail.item.ref == ref || detail.sections.contains(where: { $0.ref == ref }) else { throw .scopeMismatch }
        return detail
    }

    public func settings(for ref: IntegrationRef) async throws(IntegrationFailure) -> IntegrationSettings {
        let route = try settingsRoute(ref, writing: false)
        let fields: [String: JSONValue] = try await get(route.path, query: route.query, manager: ref.manager)
        return try settings(fields, for: ref)
    }

    func save(_ draft: IntegrationDraft, replacing base: IntegrationSettings) async throws(IntegrationFailure) -> IntegrationSettings {
        let ref = base.ref
        guard draft.matches(ref.kind) else { throw .unsupportedResource }
        let route = try settingsRoute(ref, writing: true)
        let body: Data
        do {
            body = try JSONEncoder().encode(SettingsUpdate(draft: draft, expectedRevision: base.revision))
        } catch {
            throw .invalidDraft
        }
        let fields: [String: JSONValue] = try await request(route.path, method: "PUT", query: route.query, manager: ref.manager, body: body)
        let saved = try settings(fields, for: ref)
        guard base.revision == nil || saved.revision != nil else { throw .invalidResponse }
        return saved
    }

    private func legacyCatalog(for manager: IntegrationManagerID) async -> LegacyIntegrationsCatalog {
        await withTaskGroup(of: (LegacyIntegrationDomain, IntegrationLoad<[LegacyIntegrationRow]>).self) { group in
            for domain in LegacyIntegrationDomain.allCases {
                group.addTask {
                    do throws(IntegrationFailure) {
                        return (domain, .loaded(try await self.legacyRows(domain, manager: manager)))
                    } catch {
                        return (domain, .failed(error))
                    }
                }
            }
            var collections: [LegacyIntegrationDomain: IntegrationLoad<[LegacyIntegrationRow]>] = [:]
            for await (domain, value) in group { collections[domain] = value }
        if case .loaded(let extensions) = collections[.extensions],
           case .loaded(let connectors) = collections[.connectors] {
            let installed = Set(extensions.map(\.id.rawValue))
            collections[.connectors] = .loaded(connectors.filter { row in
                !installed.contains(ConnectorOwnership.hostingExtensionID(row.extensionID, connectorID: row.id.rawValue))
            })
        }
            return LegacyIntegrationsCatalog(manager: manager, collections: collections)
        }
    }

    private func legacyRows(_ domain: LegacyIntegrationDomain, manager: IntegrationManagerID) async throws(IntegrationFailure) -> [LegacyIntegrationRow] {
        let key: String
        switch domain {
        case .extensions: key = extensionRoot
        case .channels: key = "channels"
        case .connectors: key = "connectors"
        case .subscriptions: key = "subscriptions"
        }
        let body: [String: JSONValue] = try await get([key], manager: manager)
        let collection = domain == .extensions ? body["extensions"] ?? body["plugins"] : body[key]
        if collection == .null { return [] } // Older Go lists can marshal a nil slice.
        guard let rows = collection?.array else { throw .invalidResponse }
        var result: [LegacyIntegrationRow] = []
        for row in rows {
            guard let fields = row.object, case .string(let id) = fields["id"], !id.isEmpty else { throw .invalidResponse }
            try validateOwner(fields, manager: manager)
            result.append(LegacyIntegrationRow(id: IntegrationResourceID(id), fields: fields))
        }
        return result
    }

    private func settingsRoute(_ ref: IntegrationRef, writing: Bool) throws(IntegrationFailure) -> (path: [String], query: [URLQueryItem]) {
        guard !ref.id.rawValue.isEmpty else { throw .unsupportedResource }
        switch ref.kind {
        case .channel:
            return (["channels", ref.id.rawValue], [])
        case .extension:
            return ([extensionRoot, ref.id.rawValue, "-", writing ? "config" : ""], [URLQueryItem(name: "entry_lists", value: "1")])
        default:
            throw .unsupportedResource
        }
    }

    private func settings(_ fields: [String: JSONValue], for ref: IntegrationRef) throws(IntegrationFailure) -> IntegrationSettings {
        try validateOwner(fields, manager: ref.manager)
        guard case .string(let id) = fields["id"], !id.isEmpty else { throw .invalidResponse }
        guard id == ref.id.rawValue else { throw .scopeMismatch }
        let revision: String?
        switch fields["revision"] {
        case nil, .null: revision = nil
        case .string(let value): revision = value.isEmpty ? nil : value
        default: throw .invalidResponse
        }
        let readOnly: Bool
        switch fields["read_only"] {
        case nil, .null: readOnly = false
        case .bool(let value): readOnly = value
        default: throw .invalidResponse
        }
        return IntegrationSettings(ref: ref, revision: revision, readOnly: readOnly, fields: fields)
    }

    private func validateOwner(_ fields: [String: JSONValue], manager: IntegrationManagerID) throws(IntegrationFailure) {
        guard let owner = fields["manager"] else { return }
        guard case .string(let id) = owner, !id.isEmpty else { throw .invalidResponse }
        guard id == manager.rawValue else { throw .scopeMismatch }
    }

    private func validate(_ catalog: CapabilityCatalog, manager: IntegrationManagerID) throws(IntegrationFailure) {
        guard catalog.total >= 0 else { throw .invalidResponse }
        for category in catalog.categories {
            guard !category.id.rawValue.isEmpty, category.count >= 0 else { throw .invalidResponse }
        }
        for item in catalog.items {
            try validate(item, manager: manager)
        }
    }

    private func validate(_ item: CapabilityCatalogItem, manager: IntegrationManagerID) throws(IntegrationFailure) {
        try validate(item.ref, manager: manager)
    }

    private func validate(_ ref: CapabilityRef, manager: IntegrationManagerID) throws(IntegrationFailure) {
        guard !ref.id.rawValue.isEmpty, !ref.kind.rawValue.isEmpty else { throw .invalidResponse }
        guard ref.manager.rawValue == manager.rawValue else { throw .scopeMismatch }
    }

    private func langQuery() -> [URLQueryItem] {
        guard let raw = language()?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return [] }
        return [URLQueryItem(name: "lang", value: raw)]
    }

    private func validate(_ availability: [IntegrationSourceAvailability], manager: IntegrationManagerID) throws(IntegrationFailure) {
        for source in availability {
            if let ref = source.ref { try validate(ref, manager: manager) }
        }
    }

    private func validate(_ item: IntegrationCatalogItem, manager: IntegrationManagerID) throws(IntegrationFailure) {
        try validate(item.ref, manager: manager)
        if let alert = item.subscriptionAlert, alert.count < 1 { throw .invalidResponse }
    }

    private func validate(_ ref: IntegrationRef, manager: IntegrationManagerID) throws(IntegrationFailure) {
        guard !ref.id.rawValue.isEmpty else { throw .invalidResponse }
        guard ref.manager == manager else { throw .scopeMismatch }
    }

    private static func validManager(_ manager: IntegrationManagerID) -> Bool {
        let bytes = manager.rawValue.utf8
        guard bytes.count <= 32, let first = bytes.first, (97...122).contains(first) else { return false }
        return bytes.allSatisfy { (97...122).contains($0) || (48...57).contains($0) || $0 == 45 }
    }

    private static func urlsMatch(_ lhs: URL, _ rhs: URL) -> Bool {
        guard let lhs = URLComponents(url: lhs, resolvingAgainstBaseURL: false),
              let rhs = URLComponents(url: rhs, resolvingAgainstBaseURL: false),
              let scheme = lhs.scheme?.lowercased(), scheme == rhs.scheme?.lowercased(),
              let host = lhs.host?.lowercased(), host == rhs.host?.lowercased() else { return false }
        let defaultPort = scheme == "https" ? 443 : 80
        func normalizedPath(_ path: String) -> String { path.isEmpty ? "/" : path }
        return (lhs.port ?? defaultPort) == (rhs.port ?? defaultPort)
            && normalizedPath(lhs.percentEncodedPath) == normalizedPath(rhs.percentEncodedPath)
            && lhs.percentEncodedQuery == rhs.percentEncodedQuery
    }

    private func get<T: Decodable>(
        _ path: [String], query: [URLQueryItem] = [], manager: IntegrationManagerID?
    ) async throws(IntegrationFailure) -> T {
        try await request(path, method: "GET", query: query, manager: manager, body: nil)
    }

    private func request<T: Decodable>(
        _ path: [String], method: String, query: [URLQueryItem], manager: IntegrationManagerID?, body: Data?
    ) async throws(IntegrationFailure) -> T {
        if let manager, !Self.validManager(manager) { throw .unknownManager }
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false),
              let scheme = components.scheme?.lowercased(), ["http", "https"].contains(scheme), components.host != nil,
              components.user == nil, components.password == nil, components.query == nil, components.fragment == nil else {
            throw .invalidHubURL
        }
        components.scheme = scheme
        let prefix = components.percentEncodedPath
        let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_~")
        let segments = path.compactMap { $0.addingPercentEncoding(withAllowedCharacters: allowed) }
        guard segments.count == path.count else { throw .unsupportedResource }
        components.percentEncodedPath = (prefix.hasSuffix("/") ? String(prefix.dropLast()) : prefix) + "/api/v1/" + segments.joined(separator: "/")
        components.queryItems = query.isEmpty ? nil : query
        guard let url = components.url else { throw .invalidHubURL }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let manager { request.setValue(manager.rawValue, forHTTPHeaderField: Self.managerHeader) }
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }

        let response: HTTPURLResponse
        let data: Data
        do {
            (data, response) = try await transport(request)
        } catch {
            throw .transport
        }
        guard let responseURL = response.url, Self.urlsMatch(responseURL, url) else { throw .invalidResponse }
        if let manager, let owner = response.value(forHTTPHeaderField: Self.managerHeader) {
            guard !owner.isEmpty else { throw .invalidResponse }
            guard owner == manager.rawValue else { throw .scopeMismatch }
        }
        let decoder = JSONDecoder()
        guard (200..<300).contains(response.statusCode) else {
            let problem = try? decoder.decode(Problem.self, from: data)
            throw .http(status: response.statusCode, code: problem?.code, message: problem?.error)
        }
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw .invalidResponse
        }
    }

    private struct ModuleSwitchUpdate: Encodable {
        let module: String
        let state: ModuleSwitchState
    }

    private struct Problem: Decodable {
        let code: String?
        let error: String?
    }
}
