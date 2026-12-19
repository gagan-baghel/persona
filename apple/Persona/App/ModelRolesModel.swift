import Foundation
import Observation

/// The shown assistant's role catalog, loaded only by a surface that needs it.
@MainActor @Observable final class ModelRolesModel {
    private(set) var catalog: ModelRoles?
    private(set) var error: String?
    private(set) var writeError: String?
    private(set) var isLoading = false
    private(set) var isWriting = false

    @ObservationIgnored private let api: () -> APIClient?
    @ObservationIgnored private var requestVersion = 0
    @ObservationIgnored private var refreshPending = false

    init(api: @escaping () -> APIClient?) { self.api = api }

    var canAdd: Bool { catalog?.canAdd == true && !isWriting }

    func reset() {
        requestVersion &+= 1
        refreshPending = false
        catalog = nil
        error = nil
        writeError = nil
        isLoading = false
        isWriting = false
    }

    func clearWriteError() { writeError = nil }

    func load(force: Bool = false) async {
        guard let client = api(), !Task.isCancelled, !isWriting else { return }
        guard force || (!isLoading && catalog == nil) else { return }
        requestVersion &+= 1
        let version = requestVersion
        isLoading = true
        error = nil
        defer { if version == requestVersion { isLoading = false } }
        do {
            let result = try await client.modelRoles()
            guard isCurrent(client, version), !Task.isCancelled else { return }
            catalog = result
        } catch {
            guard isCurrent(client, version), !error.isCancellation else { return }
            self.error = error.shown ?? String(localized: "Can't reach the hub")
        }
    }

    func refreshIfLoaded() async {
        guard catalog != nil || isLoading else { return }
        if isWriting {
            refreshPending = true
        } else {
            await load(force: true)
        }
    }

    func save(id: String, input: ModelRoleUpdate) async -> Bool {
        guard let catalog, Self.validID(id) else { return false }
        if input.makeDefault != nil {
            guard catalog.supportsRoleDispatch, id != ModelRole.supervise,
                  catalog.roles[id]?.isSystem(id: id) != true else { return false }
        }
        if let previousID = input.previousID, previousID != id {
            guard let previous = catalog.roles[previousID], !previous.isBuiltIn(id: previousID), !previous.isSystem(id: previousID),
                  id != ModelRole.supervise, catalog.roles[id] == nil else { return false }
        } else if catalog.roles[id] == nil {
            guard id != ModelRole.supervise, catalog.canAdd else { return false }
        }
        return await write(revision: input.revision) { try await $0.saveModelRole(id, input: input) }
    }

    func delete(id: String, revision: Int64) async -> Bool {
        guard Self.validID(id), let role = catalog?.roles[id], !role.isBuiltIn(id: id), !role.isSystem(id: id) else { return false }
        return await write(revision: revision) { try await $0.deleteModelRole(id, revision: revision) }
    }

    nonisolated static func validID(_ id: String) -> Bool {
        (1...24).contains(id.utf8.count) && id.utf8.allSatisfy {
            (97...122).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95
        }
    }

    private func write(revision: Int64, change: (APIClient) async throws -> ModelRoles) async -> Bool {
        guard let client = api(), !Task.isCancelled, !isWriting else { return false }
        guard catalog?.revision == revision else {
            writeError = Self.conflictMessage
            return false
        }
        requestVersion &+= 1
        let version = requestVersion
        isLoading = false
        isWriting = true
        writeError = nil
        defer { if version == requestVersion, isWriting { isWriting = false } }
        var saved = false
        do {
            let result = try await change(client)
            guard isCurrent(client, version) else { return false }
            catalog = result
            saved = true
        } catch {
            guard isCurrent(client, version) else { return false }
            if (error as? APIError)?.status == 409 {
                writeError = Self.conflictMessage
                refreshPending = true
            } else if !error.isCancellation {
                writeError = error.shown ?? String(localized: "Can't reach the hub")
            }
        }
        isWriting = false
        if refreshPending {
            refreshPending = false
            await load(force: true)
        }
        return saved
    }

    private func isCurrent(_ client: APIClient, _ version: Int) -> Bool {
        version == requestVersion && client.sameSettingsScope(as: api())
    }

    static var conflictMessage: String {
        String(localized: "Roles changed. Reopen the editor to use the latest settings.")
    }
}
