import Foundation
import PersonaWire

nonisolated extension APIClient {
    private static let artifactsPath = "/api/v1/artifacts"
    private static let artifactDraftsPath = "/api/v1/artifact-drafts"

    /// Use the APIClient for the owning group (AppModel.api(group) in the app). Capability discovery is per hub.
    /// A missing route on an older Hub returns nil. A configured Hub may report enabled: false in its response.
    func artifactConfig() async throws -> WebPublishing.Config? {
        do {
            return try await getDecodedOffMain(Self.artifactsPath + "/config", as: WebPublishing.Config.self)
        } catch let error as APIError where error.status == 404 || error.webPublishingConflict == .disabled {
            return nil
        }
    }

    func listArtifacts() async throws -> WebPublishing.ArtifactList {
        try await getDecodedOffMain(Self.artifactsPath)
    }

    func artifact(_ id: WebPublishing.ArtifactID) async throws -> WebPublishing.Artifact {
        try await getDecodedOffMain(Self.artifactPath(id), as: ArtifactResponse.self).artifact
    }

    func artifactLink(_ id: WebPublishing.ArtifactID) async throws -> String {
        try await get(Self.artifactPath(id) + "/link", as: ArtifactLinkResponse.self).url
    }

    func listArtifactDrafts() async throws -> [WebPublishing.Draft] {
        try await getDecodedOffMain(Self.artifactDraftsPath, as: ArtifactDraftsResponse.self).drafts
    }

    func artifactDraft(_ id: WebPublishing.DraftID) async throws -> WebPublishing.DraftPreview {
        try await getDecodedOffMain(Self.artifactDraftPath(id))
    }

    /// Uploads the local file directly from disk. The Hub reads HTML or ZIP bytes with metadata in the query. With
    /// `options.draftID` the hub updates that pending draft in place instead of making another (#26812).
    @concurrent func createArtifactDraft(file: URL, options: WebPublishing.UploadOptions) async throws -> WebPublishing.DraftPreview {
        guard file.isFileURL else { throw WebPublishing.RequestError.unsupportedBundle }
        let contentType: String
        switch file.pathExtension.lowercased() {
        case "html", "htm": contentType = "text/html"
        case "zip": contentType = "application/zip"
        default: throw WebPublishing.RequestError.unsupportedBundle
        }
        let data = try await uploadBytes(file: file, path: Self.artifactDraftsPath, query: options.query, contentType: contentType)
        return try JSON.decoder.decode(WebPublishing.DraftPreview.self, from: data)
    }

    /// A draft from HTML the owner pasted (#26825): the hub's JSON form of the same request, `html` with the options.
    func createArtifactDraft(html: String, options: WebPublishing.UploadOptions) async throws -> WebPublishing.DraftPreview {
        try await post(Self.artifactDraftsPath, body: try ArtifactDraftHTMLRequest(html: html, options: options),
                       timeout: 60, as: WebPublishing.DraftPreview.self)
    }

    /// Pass the draft whose preview the owner reviewed, so the ID, revision, and digest stay bound together.
    func publishArtifactDraft(_ reviewedDraft: WebPublishing.Draft, lifetime: WebPublishing.Lifetime? = nil,
                              autoUpdate: Bool) async throws -> WebPublishing.Artifact {
        try await publishArtifactDraft(id: reviewedDraft.id, expectedRevision: reviewedDraft.revision,
                                       contentSHA256: reviewedDraft.contentSHA256, lifetime: lifetime, autoUpdate: autoUpdate)
    }

    func publishArtifactDraft(id: WebPublishing.DraftID, expectedRevision: Int64, contentSHA256: String,
                              lifetime: WebPublishing.Lifetime? = nil, autoUpdate: Bool) async throws -> WebPublishing.Artifact {
        let payload = PublishArtifactRequest(expectedRevision: expectedRevision, contentSHA256: contentSHA256,
                                             expiresInDays: lifetime, autoUpdate: autoUpdate)
        return try await post(Self.artifactDraftPath(id) + "/publish", body: payload, as: ArtifactResponse.self).artifact
    }

    func declineArtifactDraft(_ draft: WebPublishing.Draft) async throws -> WebPublishing.Draft {
        try await declineArtifactDraft(id: draft.id, expectedRevision: draft.revision)
    }

    func declineArtifactDraft(id: WebPublishing.DraftID, expectedRevision: Int64) async throws -> WebPublishing.Draft {
        try await post(Self.artifactDraftPath(id) + "/decline", body: ArtifactRevisionRequest(expectedRevision: expectedRevision),
                       as: ArtifactDraftResponse.self).draft
    }

    func updateArtifact(_ id: WebPublishing.ArtifactID, patch: WebPublishing.ArtifactPatch) async throws -> WebPublishing.Artifact {
        let data = try await request("PATCH", Self.artifactPath(id), body: patch)
        return try JSON.decoder.decode(ArtifactResponse.self, from: data).artifact
    }

    func artifactVersions(_ id: WebPublishing.ArtifactID) async throws -> [WebPublishing.Version] {
        try await getDecodedOffMain(Self.artifactPath(id) + "/versions", as: ArtifactVersionsResponse.self).versions
    }

    func restoreArtifact(_ id: WebPublishing.ArtifactID, version: Int, expectedRevision: Int64) async throws -> WebPublishing.Artifact {
        try await post(Self.artifactPath(id) + "/restore", body: RestoreArtifactRequest(version: version, expectedRevision: expectedRevision),
                       as: ArtifactResponse.self).artifact
    }

    func revokeArtifact(_ id: WebPublishing.ArtifactID, expectedRevision: Int64) async throws -> WebPublishing.Artifact {
        // The Hub accepts the revision in the query. This also works through intermediaries that drop DELETE bodies.
        let data = try await request("DELETE", Self.artifactPath(id), query: ["expected_revision": String(expectedRevision)])
        return try JSON.decoder.decode(ArtifactResponse.self, from: data).artifact
    }

    func permanentDeleteArtifact(_ id: WebPublishing.ArtifactID, expectedRevision: Int64) async throws -> WebPublishing.PermanentDeleteResult {
        try await post(
            Self.artifactPath(id) + "/permanent-delete",
            body: ArtifactRevisionRequest(expectedRevision: expectedRevision),
            as: WebPublishing.PermanentDeleteResult.self
        )
    }

    func republishArtifact(_ id: WebPublishing.ArtifactID, expectedRevision: Int64,
                           lifetime: WebPublishing.Lifetime? = nil) async throws -> WebPublishing.Artifact {
        try await post(Self.artifactPath(id) + "/republish",
                       body: RepublishArtifactRequest(expectedRevision: expectedRevision, expiresInDays: lifetime),
                       as: ArtifactResponse.self).artifact
    }

    func artifactPreviewToken(_ id: WebPublishing.ArtifactID) async throws -> WebPublishing.PreviewToken {
        try await post(Self.artifactPath(id) + "/preview-token")
    }

    /// Signs a browser in as the owner of an online page: the page's public link and a one-time claim link
    /// (docs/server/web-publishing.md "Owner sign-in"). By the page's ID when the owner opens it from the app.
    func mintOwnerSession(_ id: WebPublishing.ArtifactID) async throws -> WebPublishing.OwnerSession {
        try await post(Self.artifactsPath + "/owner-session", body: OwnerSessionRequest(artifactID: id.rawValue, returnTo: nil))
    }

    /// The same, for the path a page's own sign-in asked to come back to (`/s/<token>/…`).
    func mintOwnerSession(returnTo: String) async throws -> WebPublishing.OwnerSession {
        try await post(Self.artifactsPath + "/owner-session", body: OwnerSessionRequest(artifactID: nil, returnTo: returnTo))
    }

    /// Ends every page sign-in of the owner, in every browser; answers how many were ended.
    @discardableResult
    func revokeAllWebPageSessions() async throws -> Int {
        try await post(Self.artifactsPath + "/owner-sessions/revoke-all", as: RevokedResponse.self).revoked
    }

    /// One page of a page's data in one scope, with the page's usage, limits and lock. Without values, or with
    /// `includeValues` (the hub then sends at most 50 items and 512 KiB of values) each item's value as text for its
    /// row (`StateItem.entryText`).
    func listArtifactState(_ id: WebPublishing.ArtifactID, scope: WebPublishing.StateScope, prefix: String = "",
                           limit: Int = 50, cursor: String? = nil,
                           includeValues: Bool = false) async throws -> WebPublishing.StatePage {
        var query = ["scope": scope.rawValue, "limit": String(limit)]
        query["prefix"] = prefix.isEmpty ? nil : prefix
        query["cursor"] = cursor
        guard includeValues else { return try await getDecodedOffMain(Self.artifactPath(id) + "/state", query: query) }
        query["include_values"] = "1"
        let data = try await request("GET", Self.artifactPath(id) + "/state", query: query)
        return try await Task.detached(priority: .userInitiated) { try Self.statePageWithEntryTexts(data) }.value
    }

    /// A list answer with values: each item with its value as row text, read from the raw JSON so an object keeps the
    /// order the page wrote it in.
    private static func statePageWithEntryTexts(_ data: Data) throws -> WebPublishing.StatePage {
        var page = try JSON.decoder.decode(WebPublishing.StatePage.self, from: data)
        if let values = RawJSON.texts(of: "value", inEachElementAt: ["items"], in: data), values.count == page.items.count {
            for i in page.items.indices {
                page.items[i].entryText = values[i].map(WebPublishing.stateEntryText(rawJSON:))
            }
        }
        return page
    }

    /// One key with its value exactly as stored, formatted for reading.
    @concurrent func artifactStateItem(_ id: WebPublishing.ArtifactID, scope: WebPublishing.StateScope,
                                       key: String) async throws -> WebPublishing.StateValue {
        let data = try await request("GET", Self.artifactPath(id) + "/state/item", query: ["scope": scope.rawValue, "key": key])
        let item = try JSON.decoder.decode(ArtifactStateItemResponse.self, from: data).item
        let raw = RawJSON.text(at: ["item", "value"], in: data) ?? "null"
        return WebPublishing.StateValue(item: item, json: RawJSON.pretty(raw))
    }

    /// Deletes one key (also while the page's data is read-only); `ifMatch` deletes it only at that revision.
    @discardableResult
    func deleteArtifactStateItem(_ id: WebPublishing.ArtifactID, scope: WebPublishing.StateScope, key: String,
                                 ifMatch: Int64? = nil) async throws -> Bool {
        let headers = ifMatch.map { ["If-Match": "\"\($0)\""] } ?? [:]
        let data = try await request("DELETE", Self.artifactPath(id) + "/state/item",
                                     query: ["scope": scope.rawValue, "key": key], extraHeaders: headers)
        return try JSON.decoder.decode(DeletedFlagResponse.self, from: data).deleted
    }

    /// Deletes a page's data in one scope or both; answers how many keys went.
    @discardableResult
    func clearArtifactState(_ id: WebPublishing.ArtifactID, scope: WebPublishing.StateScopes) async throws -> Int {
        let data = try await request("DELETE", Self.artifactPath(id) + "/state", query: ["scope": scope.rawValue])
        return try JSON.decoder.decode(DeletedCountResponse.self, from: data).deleted
    }

    /// The page's data as the hub's export file (`persona.artifact.state.v1`): its title, version and values by scope,
    /// never a link, cookie or token.
    func exportArtifactState(_ id: WebPublishing.ArtifactID, scope: WebPublishing.StateScopes = .all) async throws -> Data {
        try await request("GET", Self.artifactPath(id) + "/state/export", query: ["scope": scope.rawValue], timeout: 60)
    }

    /// Turns the page's read-only lock on or off: while on, the page and the assistant cannot change its data.
    func setArtifactStateLocked(_ id: WebPublishing.ArtifactID, locked: Bool, expectedRevision: Int64) async throws -> WebPublishing.Artifact {
        try await updateArtifact(id, patch: .init(expectedRevision: expectedRevision, ownerStateLocked: locked))
    }

    private static func artifactPath(_ id: WebPublishing.ArtifactID) -> String {
        artifactsPath + "/" + artifactPathSegment(id.rawValue)
    }

    private static func artifactDraftPath(_ id: WebPublishing.DraftID) -> String {
        artifactDraftsPath + "/" + artifactPathSegment(id.rawValue)
    }

    private static func artifactPathSegment(_ value: String) -> String {
        let allowed = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_~")
        return value.addingPercentEncoding(withAllowedCharacters: allowed) ?? value
    }
}

nonisolated extension WebPublishing {
    struct UploadOptions: Sendable {
        var title: String
        var summary: String? = nil
        var networkLevel: NetworkLevel? = nil
        var allowDownloads: Bool? = nil
        /// Nil leaves it to the hub: a new page's default, or an update keeping its page's expiry.
        var lifetime: Lifetime? = nil
        var targetArtifactID: ArtifactID? = nil
        /// The pending draft to update in place, kept when the owner went back to edit.
        var draftID: DraftID? = nil

        fileprivate var query: [String: String] {
            get throws {
                var values = ["title": title]
                values["summary"] = summary
                values["network"] = try networkLevel?.wireValue
                values["allow_downloads"] = allowDownloads.map(String.init)
                values["expires_in_days"] = try lifetime.map { String(try $0.days) }
                values["target_artifact_id"] = targetArtifactID?.rawValue
                values["draft_id"] = draftID?.rawValue
                return values
            }
        }
    }

    struct ArtifactPatch: Encodable, Sendable {
        let expectedRevision: Int64
        var title: String? = nil
        var expiresInDays: Lifetime? = nil
        var autoUpdateEnabled: Bool? = nil
        var networkLevel: NetworkLevel? = nil
        var allowDownloads: Bool? = nil
        var expiryReminderMuted: Bool? = nil
        var ownerStateLocked: Bool? = nil

        enum CodingKeys: String, CodingKey {
            case title
            case expectedRevision = "expected_revision"
            case expiresInDays = "expires_in_days"
            case autoUpdateEnabled = "auto_update_enabled"
            case networkLevel = "network_level"
            case allowDownloads = "allow_downloads"
            case expiryReminderMuted = "expiry_reminder_muted"
            case ownerStateLocked = "owner_state_locked"
        }
    }

    enum Conflict: Equatable, Sendable {
        case draftChanged
        case revisionConflict
        case notRevoked
        /// The page was taken down or expired: it takes no new version and no restore.
        case notActive
        case disabled
        case linkKeyUnavailable
    }
}

nonisolated extension APIError {
    /// Typed conflicts preserve the original APIError and the Hub's localized message.
    var webPublishingConflict: WebPublishing.Conflict? {
        guard status == 409 else { return nil }
        switch code {
        case "draft_changed": return .draftChanged
        case "revision_conflict": return .revisionConflict
        case "not_revoked": return .notRevoked
        case "not_active": return .notActive
        case "disabled": return .disabled
        case "link_key_unavailable": return .linkKeyUnavailable
        default: return nil
        }
    }

    var isWebPublishingNotFound: Bool {
        status == 404 && code == "not_found"
    }
}

private nonisolated struct ArtifactResponse: Decodable, Sendable { let artifact: WebPublishing.Artifact }
private nonisolated struct ArtifactLinkResponse: Decodable, Sendable { let url: String }
private nonisolated struct ArtifactVersionsResponse: Decodable, Sendable { let versions: [WebPublishing.Version] }
private nonisolated struct ArtifactDraftResponse: Decodable, Sendable { let draft: WebPublishing.Draft }
private nonisolated struct ArtifactDraftsResponse: Decodable, Sendable { let drafts: [WebPublishing.Draft] }
private nonisolated struct RevokedResponse: Decodable, Sendable { let revoked: Int }
private nonisolated struct DeletedFlagResponse: Decodable, Sendable { let deleted: Bool }
private nonisolated struct DeletedCountResponse: Decodable, Sendable { let deleted: Int }
private nonisolated struct ArtifactStateItemResponse: Decodable, Sendable { let item: WebPublishing.StateItem }

private nonisolated struct OwnerSessionRequest: Encodable, Sendable {
    let artifactID: String?
    let returnTo: String?

    enum CodingKeys: String, CodingKey {
        case artifactID = "artifact_id"
        case returnTo = "return_to"
    }
}

private nonisolated struct PublishArtifactRequest: Encodable, Sendable {
    let expectedRevision: Int64
    let contentSHA256: String
    let expiresInDays: WebPublishing.Lifetime?
    let autoUpdate: Bool
    let confirmed = true

    enum CodingKeys: String, CodingKey {
        case confirmed
        case expectedRevision = "expected_revision"
        case contentSHA256 = "content_sha256"
        case expiresInDays = "expires_in_days"
        case autoUpdate = "auto_update"
    }
}

/// `POST /api/v1/artifact-drafts` as JSON: pasted HTML with the upload's options (nil fields are left out).
private nonisolated struct ArtifactDraftHTMLRequest: Encodable, Sendable {
    let html: String
    let title: String
    let summary: String?
    let networkLevel: String?
    let allowDownloads: Bool?
    let suggestedExpiryDays: Int?
    let targetArtifactID: String?
    let draftID: String?

    init(html: String, options: WebPublishing.UploadOptions) throws {
        self.html = html
        title = options.title
        summary = options.summary
        networkLevel = try options.networkLevel?.wireValue
        allowDownloads = options.allowDownloads
        suggestedExpiryDays = try options.lifetime.map { try $0.days }
        targetArtifactID = options.targetArtifactID?.rawValue
        draftID = options.draftID?.rawValue
    }

    enum CodingKeys: String, CodingKey {
        case html, title, summary
        case networkLevel = "network_level"
        case allowDownloads = "allow_downloads"
        case suggestedExpiryDays = "suggested_expiry_days"
        case targetArtifactID = "target_artifact_id"
        case draftID = "draft_id"
    }
}

private nonisolated struct ArtifactRevisionRequest: Encodable, Sendable {
    let expectedRevision: Int64
    enum CodingKeys: String, CodingKey { case expectedRevision = "expected_revision" }
}

private nonisolated struct RestoreArtifactRequest: Encodable, Sendable {
    let version: Int
    let expectedRevision: Int64

    enum CodingKeys: String, CodingKey {
        case version
        case expectedRevision = "expected_revision"
    }
}

private nonisolated struct RepublishArtifactRequest: Encodable, Sendable {
    let expectedRevision: Int64
    let expiresInDays: WebPublishing.Lifetime?

    enum CodingKeys: String, CodingKey {
        case expectedRevision = "expected_revision"
        case expiresInDays = "expires_in_days"
    }
}
