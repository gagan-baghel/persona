import Foundation
import Observation
import PersonaWire

// The assistant catalog contract in server/internal/assistant/repositories.go.
nonisolated struct RepositoryIdentity: Codable, Equatable, Sendable {
    let provider: String
    let instanceURL: String
    let path: String
    let canonicalURL: String

    enum CodingKeys: String, CodingKey {
        case provider, path, instanceURL = "instance_url", canonicalURL = "canonical_url"
    }
}

/// The hub embeds the identity fields at the top level of each catalog row.
nonisolated struct RepositoryCatalogEntry: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let provider: String
    let instanceURL: String
    let path: String
    let canonicalURL: String
    let name: String?
    let aliases: [String]?
    let purpose: String?
    let cloneURL: String?
    let providerName: String?
    let taskWorkflow: String?
    let agentCheckURL: String?
    let verificationStatus: String?
    let verifiedAt: Date?

    var title: String { name.flatMap { $0.isEmpty ? nil : $0 } ?? path }

    enum CodingKeys: String, CodingKey {
        case id, provider, path, name, aliases, purpose
        case instanceURL = "instance_url", canonicalURL = "canonical_url", cloneURL = "clone_url"
        case providerName = "provider_name", taskWorkflow = "task_workflow", agentCheckURL = "agent_check_url"
        case verificationStatus = "verification_status", verifiedAt = "verified_at"
    }
}

nonisolated private protocol RepositoryScopedReply: Decodable, Sendable {
    var manager: String { get }
}

nonisolated struct RepositoryCatalog: Codable, Sendable, RepositoryScopedReply {
    let manager: String
    let catalogRevision: Int64
    let repositories: [RepositoryCatalogEntry]
    /// Absent on hubs that predate unverified references.
    let supportsRepositoryReferences: Bool?

    enum CodingKeys: String, CodingKey {
        case manager, repositories, catalogRevision = "catalog_revision"
        case supportsRepositoryReferences = "supports_repository_references"
    }
}

nonisolated struct RepositoryProvider: Codable, Equatable, Sendable, Identifiable {
    nonisolated struct LinkLabel: Codable, Equatable, Sendable {
        let kind: String
        let label: String
    }

    let id: String
    let name: String
    let builtin: Bool
    let hosts: [String]?
    let state: String
    let linkKinds: [LinkLabel]?
    let capabilities: [String]?
    let sourceKind: String?
    let machines: [String]?

    enum CodingKeys: String, CodingKey {
        case id, name, builtin, hosts, state, capabilities, machines
        case linkKinds = "link_kinds", sourceKind = "source_kind"
    }
}

nonisolated struct RepositoryProviders: Codable, Sendable, RepositoryScopedReply {
    let manager: String
    let providers: [RepositoryProvider]
}

nonisolated struct RepositorySaveInput: Codable, Sendable {
    enum TaskWorkflow: String, Codable, Sendable {
        case isolated
        case sharedBranch = "shared_branch"
    }

    enum SaveMode: String, Codable, Sendable {
        case reference
    }

    var url: String
    var provider: String? = nil
    var name: String? = nil
    var aliases: [String]? = nil
    var purpose: String? = nil
    var cloneURL: String? = nil
    var taskWorkflow: TaskWorkflow? = nil
    var agentCheckURL: String? = nil
    var saveMode: SaveMode? = nil

    enum CodingKeys: String, CodingKey {
        case url, provider, name, aliases, purpose, cloneURL = "clone_url"
        case taskWorkflow = "task_workflow", agentCheckURL = "agent_check_url", saveMode = "save_mode"
    }
}

nonisolated struct RepositoryPreview: Codable, Sendable, RepositoryScopedReply {
    let manager: String
    let identity: RepositoryIdentity
    let providerName: String?
    let name: String?
    let agentCheckURL: String?

    enum CodingKeys: String, CodingKey {
        case manager, identity, name, providerName = "provider_name", agentCheckURL = "agent_check_url"
    }
}

nonisolated struct RepositoryRemovalReceipt: Codable, Equatable, Sendable, RepositoryScopedReply {
    let manager: String
    let receipt: String
}

nonisolated private struct RepositorySaveReply: Codable, Sendable, RepositoryScopedReply {
    let manager: String
    let repository: RepositoryCatalogEntry
}

nonisolated enum RepositoryCatalogError: LocalizedError, Equatable {
    case notConnected, busy, unexpectedReply

    var errorDescription: String? {
        switch self {
        case .notConnected: String(localized: "Not connected to the hub yet")
        case .busy: String(localized: "Try again in a moment.")
        case .unexpectedReply: String(localized: "Something Went Wrong")
        }
    }
}

nonisolated extension APIClient {
    private static let repositoriesPath = "/api/v1/assistant/repositories"

    func repositoryCatalog(includeReferences: Bool = true) async throws -> RepositoryCatalog {
        let api = currentAssistantSettings()
        let query = includeReferences ? ["include_references": "true"] : [:]
        let result = try await api.getDecodedOffMain(Self.repositoriesPath, query: query, as: RepositoryCatalog.self)
        return try api.checkedRepositoryReply(result)
    }

    func repositoryProviders() async throws -> RepositoryProviders {
        try await repositoryRequest("GET", Self.repositoriesPath + "/providers")
    }

    func previewRepository(_ input: RepositorySaveInput) async throws -> RepositoryPreview {
        try await repositoryRequest("POST", Self.repositoriesPath + "/preview", body: input)
    }

    func createRepository(_ input: RepositorySaveInput) async throws -> RepositoryCatalogEntry {
        let reply: RepositorySaveReply = try await repositoryRequest("POST", Self.repositoriesPath, body: input)
        return reply.repository
    }

    func updateRepository(id: String, input: RepositorySaveInput) async throws -> RepositoryCatalogEntry {
        let reply: RepositorySaveReply = try await repositoryRequest("PUT", Self.repositoryPath(id), body: input)
        guard reply.repository.id == id else { throw RepositoryCatalogError.unexpectedReply }
        return reply.repository
    }

    func deleteRepository(id: String) async throws -> RepositoryRemovalReceipt {
        let reply: RepositoryRemovalReceipt = try await repositoryRequest("DELETE", Self.repositoryPath(id))
        guard !reply.receipt.isEmpty else { throw RepositoryCatalogError.unexpectedReply }
        return reply
    }

    func restoreRepository(id: String, removal: RepositoryRemovalReceipt) async throws -> RepositoryCatalogEntry {
        let api = currentAssistantSettings()
        _ = try api.checkedRepositoryReply(removal)
        let reply: RepositorySaveReply = try await api.manager(removal.manager).repositoryRequest(
            "POST", Self.repositoryPath(id) + "/restore", body: ["receipt": removal.receipt]
        )
        guard reply.repository.id == id else { throw RepositoryCatalogError.unexpectedReply }
        return reply.repository
    }

    private static func repositoryPath(_ id: String) -> String {
        repositoriesPath + "/" + TodosLogic.pathComponent(id)
    }

    private func repositoryRequest<Reply: RepositoryScopedReply>(
        _ method: String, _ path: String, body: (any Encodable)? = nil
    ) async throws -> Reply {
        let api = currentAssistantSettings()
        let data = try await api.request(method, path, body: body)
        return try api.checkedRepositoryReply(JSON.decoder.decode(Reply.self, from: data))
    }

    private func checkedRepositoryReply<Reply: RepositoryScopedReply>(_ reply: Reply) throws -> Reply {
        guard !reply.manager.isEmpty, managerID == nil || managerID == reply.manager else {
            throw RepositoryCatalogError.unexpectedReply
        }
        return reply
    }
}

/// Owns the catalog's display state for one Settings page. Writes update the list from the hub's reply.
@Observable @MainActor final class RepositoriesModel {
    struct Deps {
        var api: () -> APIClient?

        static var live: Deps { Deps(api: { AppModel.shared.api }) }
    }

    private(set) var repositories: [RepositoryCatalogEntry]?
    private(set) var supportsReferences = false
    private(set) var isLoading = false
    private(set) var isSaving = false
    private(set) var loadError: String?

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var client: APIClient?

    init(deps: Deps = .live) { self.deps = deps }

    func load() async {
        guard !isLoading, !isSaving else { return }
        isLoading = true
        loadError = nil
        defer { isLoading = false }
        do {
            let api = try pageClient()
            let catalog = try await api.repositoryCatalog()
            try Task.checkCancellation()
            // Pin even the default assistant once the hub names the owner of the list.
            client = api.manager(catalog.manager)
            repositories = catalog.repositories
            supportsReferences = catalog.supportsRepositoryReferences == true
        } catch {
            if !error.isCancellation, !Task.isCancelled {
                loadError = error.shown ?? error.localizedDescription
            }
        }
    }

    /// Providers and previews run independently of the list. Their callers own retries and preview cancellation.
    func loadProviders() async throws -> [RepositoryProvider] {
        try await pageClient().repositoryProviders().providers
    }

    func preview(_ input: RepositorySaveInput) async throws -> RepositoryPreview {
        try await pageClient().previewRepository(input)
    }

    @discardableResult
    func create(_ input: RepositorySaveInput) async throws -> RepositoryCatalogEntry {
        try await write { api in
            let repository = try await api.createRepository(input)
            keep(repository)
            return repository
        }
    }

    @discardableResult
    func update(id: String, input: RepositorySaveInput) async throws -> RepositoryCatalogEntry {
        try await write { api in
            let repository = try await api.updateRepository(id: id, input: input)
            keep(repository)
            return repository
        }
    }

    func remove(id: String) async throws -> RepositoryRemovalReceipt {
        try await write { api in
            let removal = try await api.deleteRepository(id: id)
            repositories?.removeAll { $0.id == id }
            return removal
        }
    }

    @discardableResult
    func restore(id: String, removal: RepositoryRemovalReceipt) async throws -> RepositoryCatalogEntry {
        try await write { api in
            let repository = try await api.restoreRepository(id: id, removal: removal)
            keep(repository)
            return repository
        }
    }

    private func pageClient() throws -> APIClient {
        if client == nil { client = deps.api()?.currentAssistantSettings() }
        guard let client else { throw RepositoryCatalogError.notConnected }
        return client
    }

    private func write<Value>(_ operation: (APIClient) async throws -> Value) async throws -> Value {
        guard !isLoading, !isSaving else { throw RepositoryCatalogError.busy }
        isSaving = true
        defer { isSaving = false }
        return try await operation(pageClient())
    }

    private func keep(_ repository: RepositoryCatalogEntry) {
        if let index = repositories?.firstIndex(where: { $0.id == repository.id }) {
            repositories?[index] = repository
        } else {
            repositories?.append(repository)
        }
    }
}
