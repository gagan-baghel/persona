import Foundation
import Observation

/// Logic model for a published page's data panel (#26631, docs/server/web-publishing.md "Owner API"): one scope at a
/// time with a key-prefix search and paging, a key's value, deleting a key, clearing a scope, export, the read-only lock,
/// and the page's usage against its own limit and the owner's total. Works for online, expired and offline pages.
/// Visitors' entries (`guest-append`, #28536) are a third scope, offered while the page takes or holds them.
@MainActor
@Observable
final class ArtifactStateModel {
    struct Deps {
        var api: @MainActor () -> APIClient?
        /// The page after a lock change, for the Published Pages list.
        var onArtifactUpdated: @MainActor (WebPublishing.Artifact) -> Void = { _ in }
    }

    enum LoadState: Equatable {
        case idle
        case loading
        case ready
        case failed(String)
    }

    static let pageSize = 50

    private(set) var artifact: WebPublishing.Artifact
    var scope: WebPublishing.StateScope = .mine
    var prefix = ""
    private(set) var loadState: LoadState = .idle
    private(set) var items: [WebPublishing.StateItem] = []
    private(set) var nextCursor: String?
    private(set) var isLoadingMore = false
    private(set) var usage: WebPublishing.StateUsage?
    private(set) var ownerBytes: Int64 = 0
    private(set) var limits: WebPublishing.StateLimits?
    private(set) var locked: Bool
    private(set) var isUpdatingLock = false
    private(set) var deletingKeys: Set<String> = []
    private(set) var isClearing = false
    private(set) var isExporting = false
    /// The last action's failure, shown above the list.
    private(set) var errorMessage: String?

    @ObservationIgnored private let deps: Deps
    /// Answers for an older scope or prefix are dropped.
    @ObservationIgnored private var generation = 0

    init(artifact: WebPublishing.Artifact, deps: Deps) {
        self.artifact = artifact
        self.locked = artifact.ownerStateLocked ?? false
        self.deps = deps
    }

    /// The prefix holds only characters a key can have; anything else matches nothing and is not sent.
    var prefixIsValid: Bool {
        WebPublishing.isValidStatePrefix(trimmedPrefix)
    }

    private var trimmedPrefix: String {
        prefix.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The page's data (every scope) against its own limit, 0…1.
    var pageFraction: Double {
        guard let usage, let limits, limits.maxPageBytes > 0 else { return 0 }
        return min(1, Double(usage.bytes) / Double(limits.maxPageBytes))
    }

    /// Every page's data of the owner against the owner's limit, 0…1.
    var ownerFraction: Double {
        guard let limits, limits.maxOwnerBytes > 0 else { return 0 }
        return min(1, Double(ownerBytes) / Double(limits.maxOwnerBytes))
    }

    /// Keys stored in the scope shown, whatever the search.
    var scopeKeyCount: Int {
        usage?.keys(in: scope) ?? 0
    }

    /// The page takes visitors' entries now (the owner turned `guest-append` on).
    var takesGuestEntries: Bool {
        artifact.guestAppendEnabled ?? false
    }

    /// Visitors' entries are offered while the page takes them, holds some, or they are the scope shown (so the
    /// choice does not vanish under the owner after clearing them).
    var showsGuestEntries: Bool {
        takesGuestEntries || (usage?.guestAppendKeys ?? 0) > 0 || scope == .guestAppend
    }

    /// The scopes to choose from.
    var scopes: [WebPublishing.StateScope] {
        showsGuestEntries ? WebPublishing.StateScope.allCases : [.mine, .publicRead]
    }

    /// Visitors' entries are at most 4 KiB each, so their list carries the values the rows show.
    private var listsValues: Bool {
        scope == .guestAppend
    }

    func load() async {
        generation += 1
        let mine = generation
        errorMessage = nil
        guard prefixIsValid else {
            items = []
            nextCursor = nil
            loadState = .ready
            return
        }
        guard let api = deps.api() else {
            loadState = .failed(String(localized: "Not Connected"))
            return
        }
        if loadState != .ready { loadState = .loading }
        do {
            let page = try await api.listArtifactState(artifact.id, scope: scope, prefix: trimmedPrefix, limit: Self.pageSize,
                                                       includeValues: listsValues)
            guard mine == generation else { return }
            adopt(page)
            items = page.items
            loadState = .ready
        } catch {
            guard mine == generation else { return }
            if loadState == .ready {
                errorMessage = error.localizedDescription
            } else {
                loadState = .failed(error.localizedDescription)
            }
        }
    }

    func loadMore() async {
        guard let cursor = nextCursor, !isLoadingMore, let api = deps.api() else { return }
        let mine = generation
        isLoadingMore = true
        defer { isLoadingMore = false }
        do {
            let page = try await api.listArtifactState(artifact.id, scope: scope, prefix: trimmedPrefix,
                                                       limit: Self.pageSize, cursor: cursor, includeValues: listsValues)
            guard mine == generation else { return }
            adopt(page)
            let known = Set(items.map(\.key))
            items += page.items.filter { !known.contains($0.key) }
        } catch {
            guard mine == generation else { return }
            errorMessage = error.localizedDescription
        }
    }

    /// One key's value as stored, formatted for reading.
    func value(of item: WebPublishing.StateItem) async -> Result<WebPublishing.StateValue, LoadFailure> {
        guard let api = deps.api() else { return .failure(LoadFailure(message: String(localized: "Not Connected"))) }
        do {
            return .success(try await api.artifactStateItem(artifact.id, scope: scope, key: item.key))
        } catch let error as APIError where error.status == 404 {
            return .failure(LoadFailure(message: String(localized: "This item no longer exists. [Web Publishing]")))
        } catch {
            return .failure(LoadFailure(message: error.localizedDescription))
        }
    }

    struct LoadFailure: Error, Equatable {
        let message: String
    }

    /// Deletes one key at the revision shown, so a newer value written meanwhile is not lost unseen.
    @discardableResult
    func delete(_ item: WebPublishing.StateItem) async -> Bool {
        guard let api = deps.api(), !deletingKeys.contains(item.key) else { return false }
        deletingKeys.insert(item.key)
        errorMessage = nil
        defer { deletingKeys.remove(item.key) }
        do {
            try await api.deleteArtifactStateItem(artifact.id, scope: scope, key: item.key, ifMatch: item.rev)
            items.removeAll { $0.key == item.key }
            await refreshUsage()
            return true
        } catch let error as APIError where error.status == 409 {
            await load()
            errorMessage = String(localized: "This item changed since it was shown. Check its new value and try again. [Web Publishing]")
            return false
        } catch {
            errorMessage = error.localizedDescription
            return false
        }
    }

    /// Deletes every key of the scope shown; answers how many went.
    @discardableResult
    func clear() async -> Int? {
        guard let api = deps.api(), !isClearing else { return nil }
        isClearing = true
        errorMessage = nil
        defer { isClearing = false }
        do {
            let deleted = try await api.clearArtifactState(artifact.id, scope: WebPublishing.StateScopes(scope))
            await load()
            return deleted
        } catch {
            errorMessage = error.localizedDescription
            return nil
        }
    }

    /// Turns the read-only lock on or off. A page that changed meanwhile (a new version, a renewal) is read again and
    /// the change tried once more at its new revision.
    func setLocked(_ on: Bool) async {
        guard let api = deps.api(), !isUpdatingLock, on != locked else { return }
        isUpdatingLock = true
        errorMessage = nil
        defer { isUpdatingLock = false }
        do {
            let updated: WebPublishing.Artifact
            do {
                updated = try await api.setArtifactStateLocked(artifact.id, locked: on, expectedRevision: artifact.revision)
            } catch let error as APIError where error.webPublishingConflict == .revisionConflict {
                let latest = try await api.artifact(artifact.id)
                updated = try await api.setArtifactStateLocked(artifact.id, locked: on, expectedRevision: latest.revision)
            }
            artifact = updated
            locked = updated.ownerStateLocked ?? on
            deps.onArtifactUpdated(updated)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    /// Every scope in the hub's export file, written to a temporary file for the share sheet.
    func export() async -> URL? {
        guard let api = deps.api(), !isExporting else { return nil }
        isExporting = true
        errorMessage = nil
        defer { isExporting = false }
        do {
            return try await WebPublishingStateExport.file(api: api, artifactID: artifact.id)
        } catch {
            errorMessage = error.localizedDescription
            return nil
        }
    }

    func dismissError() {
        errorMessage = nil
    }

    private func refreshUsage() async {
        guard let api = deps.api() else { return }
        let mine = generation
        if let page = try? await api.listArtifactState(artifact.id, scope: scope, prefix: trimmedPrefix, limit: 1),
           mine == generation {
            usage = page.usage
            ownerBytes = page.ownerBytes
            limits = page.limits
        }
    }

    private func adopt(_ page: WebPublishing.StatePage) {
        nextCursor = page.nextCursor
        usage = page.usage
        ownerBytes = page.ownerBytes
        limits = page.limits
        if !isUpdatingLock { locked = page.locked }
    }
}
