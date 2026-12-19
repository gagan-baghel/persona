import Foundation
import Observation

/// Logic model for the Published Pages management screen.
/// Owns capability gating (`/api/v1/artifacts/config`), filtering, owner-link decryption,
/// preview token validation, expiry/auto-update updates, version history & rollback,
/// revocation and republishing. Uploads run in `UploadArtifactModel`, which reports its drafts here.
@MainActor
@Observable
final class PublishedPagesModel {
    struct Deps {
        var api: @MainActor () -> APIClient?
        var appURL: @MainActor () -> URL?
        var group: @MainActor () -> String
        var onConfigResolved: @MainActor (WebPublishing.Config?, String) -> Void = { config, group in
            WebPublishingAvailability.shared.adopt(config: config, group: group)
        }
        /// Clears the in-app store live pages keep their sign-in and browser data in (signing out of all pages).
        var clearLiveWebData: @MainActor () async -> Void = { await PublishingWebDataStore.clearLive() }
    }

    enum LoadState: Equatable {
        case idle
        case loading
        case ready
        case disabled
        case unsupported
        case failed(String)
    }

    enum StatusFilter: String, CaseIterable, Identifiable, Sendable {
        case all, active, expired, revoked
        var id: String { rawValue }
    }

    struct StatusCounts: Equatable {
        var all = 0
        var active = 0
        var expired = 0
        var revoked = 0

        subscript(_ filter: StatusFilter) -> Int {
            switch filter {
            case .all: return all
            case .active: return active
            case .expired: return expired
            case .revoked: return revoked
            }
        }
    }

    enum PreviewFailure: Error, Equatable {
        case unavailable
        case unsafeOrigin
        case message(String)
    }

    enum PermanentDeleteOutcome: Equatable {
        case deleted(WebPublishing.PermanentDeleteResult)
        case conflictRefreshed(WebPublishing.Conflict, String)
        case notFoundRefreshed(String)
        case failed(String)
    }

    private(set) var loadState: LoadState = .idle
    private(set) var isRefreshing = false
    private(set) var config: WebPublishing.Config?
    private(set) var globallyPaused = false
    private(set) var artifacts: [WebPublishing.Artifact] = []
    private(set) var pendingDrafts: [WebPublishing.Draft] = []
    private(set) var filteredArtifacts: [WebPublishing.Artifact] = []
    private(set) var statusCounts = StatusCounts()
    var statusFilter: StatusFilter = .all {
        didSet { recomputeFiltered() }
    }
    var searchQuery: String = "" {
        didSet { recomputeFiltered() }
    }

    private(set) var versionsByArtifact: [WebPublishing.ArtifactID: [WebPublishing.Version]] = [:]
    private(set) var loadingVersions: Set<WebPublishing.ArtifactID> = []
    private(set) var busyActionByArtifact: [WebPublishing.ArtifactID: String] = [:]
    private(set) var republishedURLByArtifact: [WebPublishing.ArtifactID: String] = [:]
    private(set) var errorByArtifact: [WebPublishing.ArtifactID: String] = [:]
    private(set) var bannerError: String?
    private(set) var isSigningOutAll = false

    /// The hub keeps page data and page sign-in (#26565): its pages report their data totals.
    var supportsPageStorage: Bool {
        artifacts.contains(where: \.supportsPageStorage)
    }

    @ObservationIgnored private var deps: Deps?

    init(deps: Deps? = nil) {
        self.deps = deps
    }

    func attach(deps: Deps) {
        self.deps = deps
    }

    func load(isRefresh: Bool = false) async {
        guard let api = deps?.api() else {
            loadState = .unsupported
            artifacts = []
            pendingDrafts = []
            recomputeFiltered()
            return
        }
        if api.config.isDemo {
            loadState = .unsupported
            artifacts = []
            pendingDrafts = []
            recomputeFiltered()
            return
        }

        if isRefresh {
            isRefreshing = true
        } else if loadState == .idle || loadState != .ready {
            loadState = .loading
        }
        bannerError = nil

        let currentGroup = deps?.group() ?? ""
        do {
            let cfg = try await api.artifactConfig()
            deps?.onConfigResolved(cfg, currentGroup)
            config = cfg
            guard let cfg else {
                globallyPaused = false
                artifacts = []
                pendingDrafts = []
                loadState = .unsupported
                recomputeFiltered()
                isRefreshing = false
                return
            }
            globallyPaused = cfg.globallyPaused
            guard cfg.enabled else {
                artifacts = []
                pendingDrafts = []
                loadState = .disabled
                recomputeFiltered()
                isRefreshing = false
                return
            }

            async let listTask = api.listArtifacts()
            async let draftsTask = api.listArtifactDrafts()
            let (listResponse, draftsResponse) = try await (listTask, draftsTask)
            artifacts = listResponse.artifacts
            globallyPaused = listResponse.globallyPaused || cfg.globallyPaused
            pendingDrafts = draftsResponse.filter { $0.status == .pending }
            loadState = .ready
            recomputeFiltered()
        } catch {
            if loadState == .ready {
                bannerError = error.localizedDescription
            } else {
                loadState = .failed(error.localizedDescription)
            }
        }
        isRefreshing = false
    }

    func replaceArtifact(_ updated: WebPublishing.Artifact) {
        if let index = artifacts.firstIndex(where: { $0.id == updated.id }) {
            artifacts[index] = updated
        } else {
            artifacts.insert(updated, at: 0)
        }
        recomputeFiltered()
    }

    func removePendingDraft(_ id: WebPublishing.DraftID) {
        pendingDrafts.removeAll { $0.id == id }
    }

    func dismissBannerError() {
        bannerError = nil
    }

    func fetchOwnerLink(for artifactID: WebPublishing.ArtifactID) async -> String? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifactID] = "link"
        errorByArtifact[artifactID] = nil
        defer { busyActionByArtifact[artifactID] = nil }
        do {
            return try await api.artifactLink(artifactID)
        } catch let apiError as APIError where apiError.webPublishingConflict == .linkKeyUnavailable {
            errorByArtifact[artifactID] = WebPublishingText.linkKeyUnavailableMessage
            return nil
        } catch {
            errorByArtifact[artifactID] = error.localizedDescription
            return nil
        }
    }

    func mintValidatedPreviewURL(for artifactID: WebPublishing.ArtifactID) async -> Result<URL, PreviewFailure> {
        guard let api = deps?.api(), let config, config.enabled, let appURL = deps?.appURL() else {
            return .failure(.unavailable)
        }
        busyActionByArtifact[artifactID] = "preview"
        errorByArtifact[artifactID] = nil
        defer { busyActionByArtifact[artifactID] = nil }
        do {
            let token = try await api.artifactPreviewToken(artifactID)
            guard let validURL = token.validatedURL(config: config, appURL: appURL) else {
                let message = String(localized: "Refused to load preview because its URL is not on a separate publishing origin. [Web Publishing]")
                errorByArtifact[artifactID] = message
                return .failure(.unsafeOrigin)
            }
            return .success(validURL)
        } catch {
            errorByArtifact[artifactID] = error.localizedDescription
            return .failure(.message(error.localizedDescription))
        }
    }

    func validatedLiveURL(_ rawURL: String) -> URL? {
        guard let config, let appURL = deps?.appURL() else { return nil }
        return WebPublishing.validatedPublishedURL(rawURL, config: config, appURL: appURL)
    }

    /// The in-app view of a live page, signed in as its owner (#26631): it loads a fresh one-time claim link and keeps
    /// the public link for sharing and reloading. A hub without page sign-in opens the page as visitors see it.
    func liveTarget(for artifact: WebPublishing.Artifact) async -> WebPublishingPreviewTarget? {
        guard artifact.supportsPageStorage else {
            let raw: String?
            if let url = artifact.url, !url.isEmpty { raw = url } else { raw = await fetchOwnerLink(for: artifact.id) }
            guard let raw, let url = validatedLiveURL(raw) else {
                if errorByArtifact[artifact.id] == nil { errorByArtifact[artifact.id] = Self.unsafeOriginMessage }
                return nil
            }
            return .live(title: artifact.title, publicURL: url, claimURL: nil, ownerSignIn: nil)
        }
        guard let launch = await ownerLaunch(for: artifact.id, busy: "open") else { return nil }
        return .live(title: artifact.title, publicURL: launch.publicURL, claimURL: launch.claimURL,
                     ownerSignIn: ownerSignIn(for: artifact.id))
    }

    /// A fresh claim link for Safari, so the page opens there as the owner too.
    func ownerSafariURL(for artifact: WebPublishing.Artifact) async -> URL? {
        guard artifact.supportsPageStorage else {
            return await liveTarget(for: artifact)?.publicURL
        }
        return await ownerLaunch(for: artifact.id, busy: "safari")?.claimURL
    }

    /// How an open live page signs itself in again (its own sign-in, Safari).
    func ownerSignIn(for artifactID: WebPublishing.ArtifactID) -> WebPublishingOwnerSignIn {
        WebPublishingOwnerAccess.signIn(
            api: { [weak self] in self?.deps?.api() },
            config: { [weak self] in self?.config },
            appURL: { [weak self] in self?.deps?.appURL() },
            artifactID: artifactID
        )
    }

    private func ownerLaunch(for artifactID: WebPublishing.ArtifactID, busy: String) async -> WebPublishing.OwnerLaunch? {
        busyActionByArtifact[artifactID] = busy
        errorByArtifact[artifactID] = nil
        defer { busyActionByArtifact[artifactID] = nil }
        switch await WebPublishingOwnerAccess.launch(api: deps?.api(), config: config, appURL: deps?.appURL(), artifactID: artifactID) {
        case .success(let launch):
            return launch
        case .failure(.unsafeOrigin):
            errorByArtifact[artifactID] = Self.unsafeOriginMessage
        case .failure(.unavailable):
            errorByArtifact[artifactID] = String(localized: "Not Connected")
        case .failure(.message(let message)):
            errorByArtifact[artifactID] = message
        }
        return nil
    }

    private static var unsafeOriginMessage: String {
        String(localized: "Refused to load preview because its URL is not on a separate publishing origin. [Web Publishing]")
    }

    /// Ends the owner's sign-in on every page in every browser, then clears the in-app store so pages opened here are
    /// signed out too (and forget their browser data).
    @discardableResult
    func signOutOfAllPages() async -> Bool {
        guard let api = deps?.api(), !isSigningOutAll else { return false }
        isSigningOutAll = true
        bannerError = nil
        defer { isSigningOutAll = false }
        do {
            try await api.revokeAllWebPageSessions()
        } catch {
            bannerError = error.localizedDescription
            return false
        }
        await deps?.clearLiveWebData()
        return true
    }

    /// Writes the page's data (both scopes) to a temporary file for the share sheet, before a permanent deletion.
    func exportData(of artifact: WebPublishing.Artifact) async -> URL? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifact.id] = "export"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            return try await WebPublishingStateExport.file(api: api, artifactID: artifact.id)
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func extendExpiry(of artifact: WebPublishing.Artifact, to lifetime: WebPublishing.Lifetime) async -> WebPublishing.Artifact? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifact.id] = "extend"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let updated = try await api.updateArtifact(
                artifact.id,
                patch: .init(expectedRevision: artifact.revision, expiresInDays: lifetime)
            )
            replaceArtifact(updated)
            return updated
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func disableAutoUpdate(of artifact: WebPublishing.Artifact) async -> WebPublishing.Artifact? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifact.id] = "auto-off"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let updated = try await api.updateArtifact(
                artifact.id,
                patch: .init(expectedRevision: artifact.revision, autoUpdateEnabled: false)
            )
            replaceArtifact(updated)
            return updated
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    func loadVersions(for artifactID: WebPublishing.ArtifactID) async {
        guard let api = deps?.api() else { return }
        loadingVersions.insert(artifactID)
        errorByArtifact[artifactID] = nil
        defer { loadingVersions.remove(artifactID) }
        do {
            versionsByArtifact[artifactID] = try await api.artifactVersions(artifactID)
        } catch {
            errorByArtifact[artifactID] = error.localizedDescription
        }
    }

    /// Makes a new version from an old one, at the same link. Only a page that is online takes it (the hub answers
    /// `409 not_active` otherwise): the list is read again so the page shows its state, and the reason stays on its row.
    @discardableResult
    func restoreVersion(_ version: Int, of artifact: WebPublishing.Artifact) async -> WebPublishing.Artifact? {
        guard let api = deps?.api(), artifact.acceptsNewVersions else { return nil }
        busyActionByArtifact[artifact.id] = "restore-\(version)"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let updated = try await api.restoreArtifact(artifact.id, version: version, expectedRevision: artifact.revision)
            replaceArtifact(updated)
            await loadVersions(for: artifact.id)
            return updated
        } catch let apiError as APIError where apiError.webPublishingConflict == .notActive {
            await load(isRefresh: true)
            errorByArtifact[artifact.id] = WebPublishingText.pageNotActiveMessage
            return nil
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func revoke(_ artifact: WebPublishing.Artifact) async -> WebPublishing.Artifact? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifact.id] = "revoke"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let updated = try await api.revokeArtifact(artifact.id, expectedRevision: artifact.revision)
            replaceArtifact(updated)
            republishedURLByArtifact[artifact.id] = nil
            return updated
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func republish(_ artifact: WebPublishing.Artifact, lifetime: WebPublishing.Lifetime = .sevenDays) async -> WebPublishing.Artifact? {
        guard let api = deps?.api() else { return nil }
        busyActionByArtifact[artifact.id] = "republish"
        errorByArtifact[artifact.id] = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let updated = try await api.republishArtifact(artifact.id, expectedRevision: artifact.revision, lifetime: lifetime)
            replaceArtifact(updated)
            if let url = updated.url, !url.isEmpty {
                republishedURLByArtifact[artifact.id] = url
            }
            return updated
        } catch {
            errorByArtifact[artifact.id] = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func permanentDelete(_ artifact: WebPublishing.Artifact) async -> PermanentDeleteOutcome? {
        guard let api = deps?.api() else {
            let message = String(localized: "Not Connected")
            errorByArtifact[artifact.id] = message
            return .failed(message)
        }
        guard busyActionByArtifact[artifact.id] == nil else {
            return nil
        }
        busyActionByArtifact[artifact.id] = "permanent-delete"
        errorByArtifact[artifact.id] = nil
        bannerError = nil
        defer { busyActionByArtifact[artifact.id] = nil }
        do {
            let result = try await api.permanentDeleteArtifact(artifact.id, expectedRevision: artifact.revision)
            removeArtifactLocally(artifact.id)
            return .deleted(result)
        } catch let apiError as APIError where apiError.webPublishingConflict == .revisionConflict {
            let message = WebPublishingText.permanentDeleteRevisionConflictMessage
            await load(isRefresh: true)
            bannerError = message
            return .conflictRefreshed(.revisionConflict, message)
        } catch let apiError as APIError where apiError.webPublishingConflict == .notRevoked {
            let message = WebPublishingText.permanentDeleteNotRevokedMessage
            await load(isRefresh: true)
            bannerError = message
            return .conflictRefreshed(.notRevoked, message)
        } catch let apiError as APIError where apiError.status == 404 {
            let hadExplicitNotFound = apiError.isWebPublishingNotFound
            if hadExplicitNotFound {
                removeArtifactLocally(artifact.id)
            }
            await load(isRefresh: true)
            let message: String
            if !hadExplicitNotFound && artifacts.contains(where: { $0.id == artifact.id }) {
                message = WebPublishingText.permanentDeleteUnsupportedOnHubMessage
            } else {
                message = WebPublishingText.permanentDeleteNotFoundMessage
            }
            bannerError = message
            return .notFoundRefreshed(message)
        } catch {
            let message = error.localizedDescription
            errorByArtifact[artifact.id] = message
            return .failed(message)
        }
    }

    private func removeArtifactLocally(_ id: WebPublishing.ArtifactID) {
        artifacts.removeAll { $0.id == id }
        pendingDrafts.removeAll { $0.targetArtifactID == id }
        versionsByArtifact[id] = nil
        republishedURLByArtifact[id] = nil
        errorByArtifact[id] = nil
        recomputeFiltered()
    }

    func openPendingDraft(_ draftID: WebPublishing.DraftID) async -> WebPublishing.DraftPreview? {
        guard let api = deps?.api() else { return nil }
        bannerError = nil
        do {
            return try await api.artifactDraft(draftID)
        } catch {
            bannerError = error.localizedDescription
            return nil
        }
    }

    @discardableResult
    func declinePendingDraft(_ draft: WebPublishing.Draft) async -> Bool {
        guard let api = deps?.api() else { return false }
        bannerError = nil
        do {
            _ = try await api.declineArtifactDraft(draft)
            removePendingDraft(draft.id)
            return true
        } catch {
            bannerError = error.localizedDescription
            return false
        }
    }

    /// A draft the upload sheet saved: listed with the pending drafts (once, in front) while it is pending.
    func notePendingDraft(_ draft: WebPublishing.Draft) {
        pendingDrafts.removeAll { $0.id == draft.id }
        if draft.status == .pending {
            pendingDrafts.insert(draft, at: 0)
        }
    }

    /// The upload sheet's dependencies: this hub's API, and its drafts kept in this list.
    func uploadDeps() -> UploadArtifactModel.Deps {
        UploadArtifactModel.Deps(
            api: { [weak self] in self?.deps?.api() },
            appURL: { [weak self] in self?.deps?.appURL() },
            onDraftSaved: { [weak self] draft in self?.notePendingDraft(draft) },
            onDraftGone: { [weak self] id in self?.removePendingDraft(id) },
            onPublished: { [weak self] artifact in self?.replaceArtifact(artifact) }
        )
    }

    private func recomputeFiltered() {
        var counts = StatusCounts()
        counts.all = artifacts.count
        for artifact in artifacts {
            switch artifact.effectiveStatus {
            case .active: counts.active += 1
            case .expired: counts.expired += 1
            case .revoked: counts.revoked += 1
            }
        }
        statusCounts = counts

        let terms = searchQuery.split(whereSeparator: \.isWhitespace).map(String.init)
        filteredArtifacts = artifacts.filter { artifact in
            switch statusFilter {
            case .all: break
            case .active: if artifact.effectiveStatus != .active { return false }
            case .expired: if artifact.effectiveStatus != .expired { return false }
            case .revoked: if artifact.effectiveStatus != .revoked { return false }
            }
            guard !terms.isEmpty else { return true }
            let fields = [
                artifact.title,
                artifact.summary ?? "",
                artifact.sourceSessionTitle ?? "",
                artifact.sourceMachineName ?? "",
                artifact.sourceTodoTitle ?? "",
                artifact.id.rawValue,
            ]
            return terms.allSatisfy { term in
                fields.contains { $0.localizedStandardContains(term) }
            }
        }
    }
}
