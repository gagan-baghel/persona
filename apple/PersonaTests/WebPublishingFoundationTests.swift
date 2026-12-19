import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor
struct WebPublishingFoundationTests {
    @Test func readsHubConfigurationAndPublishedPages() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: Fixture.config())
        hub.on("GET", "/api/v1/artifacts", json: """
        {"artifacts":[\(Fixture.artifact),\(Fixture.revokedArtifact)],"globally_paused":true}
        """)
        hub.on("GET", "/api/v1/artifacts/art_1", json: Fixture.artifactResponse)
        hub.on("GET", "/api/v1/artifacts/art_1/link", json: #"{"url":"https://pages.example.com/s/fixture/"}"#)
        let api = hub.client
        let config = try #require(await api.artifactConfig())
        #expect(config.enabled)
        #expect(config.publicOrigin == "https://pages.example.com")
        #expect(config.mode == .path)
        #expect(config.defaultNetwork == .standard)
        #expect(config.defaultExpiryDays == .sevenDays)
        #expect(!config.defaultAllowDownloads)
        #expect(!config.globallyPaused)
        #expect(config.limits.maxTotalHubBytes == 5_368_709_120)
        #expect(config.limits.maxSiteBytes == 52_428_800)
        #expect(config.limits.maxFileBytes == 10_485_760)
        #expect(config.limits.maxFilesPerSite == 1000)
        #expect(config.limits.maxVersionsPerSite == 20)
        #expect(config.limits.maxActivePerOwner == 100)
        #expect(config.limits.maxPendingDraftsPerOwner == 20)
        #expect(config.limits.rateLimitIPPerMin == 120)
        #expect(config.limits.rateLimitTokenPerMin == 240)

        let response = try await api.listArtifacts()
        #expect(response.globallyPaused)
        let active = try #require(response.artifacts.first)
        #expect(active.id == WebPublishing.ArtifactID("art_1"))
        #expect(active.title == "Travel notes")
        #expect(active.summary == "A static site")
        #expect(active.status == .active)
        #expect(!active.expired)
        #expect(active.currentVersion == 3)
        #expect(active.revision == 4_294_967_300)
        #expect(active.viewCount == 4_294_967_301)
        #expect(active.expiresAt == JSON.parseDate("2027-01-07T08:00:00Z"))
        #expect(active.lastViewedAt == JSON.parseDate("2026-12-07T08:00:00.123456Z"))
        #expect(active.networkLevel == .open)
        #expect(active.allowDownloads)
        #expect(active.entryPath == "index.html")
        #expect(active.contentSHA256 == "published-digest")
        #expect(active.fileCount == 1)
        #expect(active.totalBytes == 35)
        #expect(active.autoUpdateEnabled && active.canToggleAutoUpdate)
        #expect(active.autoUpdateConversation == "conversation-1")
        #expect(active.expiryReminderMuted == true)
        #expect(active.url == "https://pages.example.com/s/fixture/")
        #expect(active.linkUnavailable == nil)
        let revoked = try #require(response.artifacts.last)
        #expect(revoked.status == .revoked)
        #expect(revoked.revokedAt == JSON.parseDate("2026-12-07T08:00:00Z"))
        #expect(revoked.revokedByKind == .admin)
        #expect(revoked.revokedReason == "fixture")
        #expect(revoked.url == nil && revoked.expiresAt == nil)
        #expect(revoked.files == nil)
        let detail = try await api.artifact(active.id)
        #expect(detail.files?.first?.contentType == "text/html")
        #expect(try await api.artifactLink(active.id) == active.url)
    }

    @Test func decodesDraftPreviewAndSettledDraft() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifact-drafts/draft%2Fid%3F%25", json: Fixture.draftPreview)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[\#(Fixture.draft)]}"#)
        hub.on("GET", "/api/v1/artifact-drafts/settled", json: """
        {"draft":\(Fixture.publishedDraft),"preview_url":""}
        """)
        let api = hub.client
        let preview = try await api.artifactDraft(.init("draft/id?%"))
        let draft = preview.draft
        #expect(draft.id == WebPublishing.DraftID("draft/id?%"))
        #expect(draft.sourceKind == .assistantTool)
        #expect(draft.sourceConversation == "conversation-1")
        #expect(draft.status == .pending)
        #expect(draft.title == "Travel notes")
        #expect(draft.summary == nil)
        #expect(draft.targetArtifactID == .init("art_1"))
        #expect(draft.allowAutoUpdateOptIn)
        #expect(draft.networkLevel == .offline)
        #expect(!draft.allowDownloads)
        #expect(draft.entryPath == "index.html")
        #expect(draft.contentSHA256 == "reviewed-digest")
        #expect(draft.totalBytes == 35 && draft.fileCount == 1)
        #expect(draft.suggestedExpiryDays == .longTerm)
        #expect(draft.revision == 4_294_967_310)
        #expect(draft.interactionID == "interaction-1")
        #expect(draft.fallbackReason == .secretWarning)
        #expect(draft.expiresAt == JSON.parseDate("2026-12-14T08:00:00Z"))
        let file = try #require(draft.files?.first)
        #expect(file.path == "index.html" && file.sha256 == "file-digest")
        #expect(file.contentType == "text/html" && file.sizeBytes == 35)
        let warning = try #require(draft.warnings.first)
        #expect(warning.kind == .secretSuspected)
        #expect(warning.file == "index.html" && warning.line == 7 && warning.rule == "fixture-rule")
        #expect(warning.snippet == "fixture snippet" && warning.message == nil)
        #expect(draft.warnings.last?.kind == .unknown)
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config().utf8))
        #expect(preview.validatedURL(config: config, appURL: Fixture.appURL)?.absoluteString == Fixture.previewURL)
        #expect(try await api.listArtifactDrafts().map(\.id) == [draft.id])

        let settled = try await api.artifactDraft(.init("settled"))
        #expect(settled.draft.status == .published)
        #expect(settled.draft.publishedArtifactID == .init("art_1"))
        #expect(settled.draft.publishedVersion == 3)
        #expect(settled.validatedURL(config: config, appURL: Fixture.appURL) == nil)
    }

    @Test func bindsPublishAndDeclineToTheReviewedDraft() async throws {
        let hub = FakeHub()
        let path = "/api/v1/artifact-drafts/draft%2Fid%3F%25"
        hub.on("GET", path, json: Fixture.draftPreview)
        hub.on("POST", path + "/publish", json: Fixture.artifactResponse)
        hub.on("POST", path + "/decline", json: """
        {"draft":\(Fixture.draft.replacingOccurrences(of: #""pending""#, with: #""declined""#))}
        """)
        let api = hub.client
        let reviewed = try await api.artifactDraft(.init("draft/id?%")).draft
        #expect(try await api.publishArtifactDraft(reviewed, lifetime: .longTerm, autoUpdate: true).currentVersion == 3)
        #expect(try body(hub, "POST", path + "/publish") == [
            "expected_revision": .number(4_294_967_310), "content_sha256": .string("reviewed-digest"),
            "confirmed": .bool(true), "expires_in_days": .number(0), "auto_update": .bool(true),
        ])
        #expect(try await api.declineArtifactDraft(reviewed).status == .declined)
        #expect(try body(hub, "POST", path + "/decline") == ["expected_revision": .number(4_294_967_310)])
    }

    @Test func managesExpiryAutoUpdateHistoryRevocationAndRepublish() async throws {
        let hub = FakeHub()
        let path = "/api/v1/artifacts/art_1"
        hub.on("PATCH", path, json: Fixture.artifactResponse)
        hub.on("GET", path + "/versions", json: """
        {"versions":[{"version":2,"title":"Travel notes","network_level":"standard","allow_downloads":false,
        "content_sha256":"earlier-digest","total_bytes":12,"file_count":2,"by_kind":"restore",
        "by_actor":"credential-1","note":"Fixture","created_at":"2026-12-06T08:00:00Z"}]}
        """)
        hub.on("POST", path + "/restore", json: Fixture.artifactResponse)
        hub.on("DELETE", path, json: #"{"artifact":\#(Fixture.revokedArtifact)}"#)
        hub.on("POST", path + "/republish", json: Fixture.artifactResponse)
        hub.on("POST", path + "/preview-token", json: """
        {"preview_url":"\(Fixture.previewURL)","expires_at":"2026-12-07T08:05:00Z"}
        """)
        let id = WebPublishing.ArtifactID("art_1")
        let api = hub.client
        let updated = try await api.updateArtifact(id, patch: .init(expectedRevision: 5, expiresInDays: .thirtyDays, autoUpdateEnabled: false))
        #expect(updated.revision == 4_294_967_300)
        #expect(try body(hub, "PATCH", path) == ["expected_revision": .number(5), "expires_in_days": .number(30), "auto_update_enabled": .bool(false)])
        let versions = try await api.artifactVersions(id)
        let old = try #require(versions.first)
        #expect(old.version == 2 && old.title == "Travel notes" && old.networkLevel == .standard)
        #expect(!old.allowDownloads && old.contentSHA256 == "earlier-digest")
        #expect(old.totalBytes == 12 && old.fileCount == 2)
        #expect(old.byKind == .restore && old.byActor == "credential-1" && old.note == "Fixture")
        #expect(old.createdAt == JSON.parseDate("2026-12-06T08:00:00Z"))
        #expect(try await api.restoreArtifact(id, version: old.version, expectedRevision: 6).id == id)
        #expect(try body(hub, "POST", path + "/restore") == ["version": .number(2), "expected_revision": .number(6)])
        #expect(try await api.revokeArtifact(id, expectedRevision: 7).status == .revoked)
        let revoke = try #require(hub.sent("DELETE", path).first)
        #expect(revoke.query == ["expected_revision": "7"])
        #expect(revoke.body == nil)
        #expect(try await api.republishArtifact(id, expectedRevision: 8, lifetime: .oneDay).url != nil)
        #expect(try body(hub, "POST", path + "/republish") == ["expected_revision": .number(8), "expires_in_days": .number(1)])
        let preview = try await api.artifactPreviewToken(id)
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config().utf8))
        #expect(preview.expiresAt == JSON.parseDate("2026-12-07T08:05:00Z"))
        #expect(preview.validatedURL(config: config, appURL: Fixture.appURL)?.absoluteString == Fixture.previewURL)
    }

    @Test(arguments: ["html": "text/html", "ZIP": "application/zip"])
    func uploadsRawBundleBytes(extensionAndType: (key: String, value: String)) async throws {
        let hub = FakeHub()
        let path = "/api/v1/artifact-drafts"
        hub.on("POST", path, json: Fixture.draftPreview)
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).\(extensionAndType.key)")
        defer { try? FileManager.default.removeItem(at: file) }
        let contents = Data([0x50, 0x4b, 0x00, 0xff])
        try contents.write(to: file)
        var api = hub.client
        let resolvedHub = api.config
        api.requestRoute = { resolvedHub }
        let uploaded = try await api.createArtifactDraft(file: file, options: .init(title: "Travel & notes", summary: "A static site",
            networkLevel: .offline, allowDownloads: false, lifetime: .longTerm, targetArtifactID: .init("art_1")))
        #expect(uploaded.draft.id == .init("draft/id?%"))
        let request = try #require(hub.sent("POST", path).first)
        #expect(request.headers["Content-Type"] == extensionAndType.value)
        #expect(request.body == contents)
        #expect(request.query == ["title": "Travel & notes", "summary": "A static site", "network": "offline",
                                  "allow_downloads": "false", "expires_in_days": "0", "target_artifact_id": "art_1"])
        await #expect(throws: WebPublishing.RequestError.unsupportedBundle) {
            try await api.createArtifactDraft(file: file.appendingPathExtension("txt"), options: .init(title: "Travel notes"))
        }
        #expect(hub.sent("POST", path).count == 1)

        let routedAPI = httpClient(host: "second.example.com")
        defer { routedAPI.session.invalidateAndCancel() }
        let created = try await routedAPI.createArtifactDraft(file: file, options: .init(title: "C++ & notes"))
        #expect(created.draft.sourceKind == .ownerUpload)
    }

    @Test func olderHubsAndDisabledHubsAreHandledWithoutHidingOtherFailures() async throws {
        // Each client resolves its own hub address and credential before the request.
        let legacy = httpClient(host: "legacy.example.com")
        let disabled = httpClient(host: "disabled.example.com")
        let active = httpClient(host: "second.example.com")
        let forbidden = httpClient(host: "forbidden.example.com")
        defer { [legacy, disabled, active, forbidden].forEach { $0.session.invalidateAndCancel() } }
        #expect(try await legacy.artifactConfig() == nil)
        let disabledConfig = try #require(await disabled.artifactConfig())
        #expect(!disabledConfig.enabled && disabledConfig.publicOrigin.isEmpty)
        let activeConfig = try #require(await active.artifactConfig())
        #expect(activeConfig.enabled && activeConfig.publicOrigin == "https://second-pages.example.com")
        await #expect(throws: APIError.self) { try await active.artifactDraft(.init("missing")) }
        await #expect(throws: APIError.self) { try await forbidden.artifactConfig() }
    }

    @Test func decodesHTTPDraftChangedConflict() async throws {
        let api = httpClient(host: "second.example.com")
        defer { api.session.invalidateAndCancel() }
        let reviewed = try await api.artifactDraft(.init("draft_a")).draft
        do {
            _ = try await api.publishArtifactDraft(reviewed, lifetime: .sevenDays, autoUpdate: false)
            Issue.record("Expected the Hub to reject the stale confirmation")
        } catch let refusal as APIError {
            #expect(refusal.status == 409 && refusal.webPublishingConflict == .draftChanged)
            #expect(refusal.requestPath == "/api/v1/artifact-drafts/draft_a/publish")
        }
        #expect(APIError(status: 400, message: "", fields: ["code": "draft_changed"]).webPublishingConflict == nil)
        #expect(APIError(status: 409, message: "", fields: ["code": "revision_conflict"]).webPublishingConflict == .revisionConflict)
        #expect(APIError(status: 409, message: "", fields: ["code": "not_revoked"]).webPublishingConflict == .notRevoked)
        #expect(APIError(status: 409, message: "", fields: ["code": "disabled"]).webPublishingConflict == .disabled)
        #expect(APIError(status: 404, message: "", fields: ["code": "not_found"]).isWebPublishingNotFound)
        #expect(!APIError(status: 404, message: "Not Found").isWebPublishingNotFound)
        #expect(!APIError(status: 409, message: "", fields: ["code": "not_found"]).isWebPublishingNotFound)
    }

    @Test func encodesPermanentDeleteRequestAndDecodesResultAndErrors() async throws {
        let hub = FakeHub()
        let encodedPath = "/api/v1/artifacts/art%2Fid%3F%25/permanent-delete"
        hub.on("POST", encodedPath, json: #"{"artifact_id":"art/id?%","deleted":true,"audit_id":"42"}"#)

        let id = WebPublishing.ArtifactID("art/id?%")
        let result = try await hub.client.permanentDeleteArtifact(id, expectedRevision: 4_294_967_320)
        #expect(result == WebPublishing.PermanentDeleteResult(artifactID: id, deleted: true, auditID: "42"))
        #expect(try body(hub, "POST", encodedPath) == ["expected_revision": .number(4_294_967_320)])

        let api = httpClient(host: "second.example.com")
        defer { api.session.invalidateAndCancel() }
        for (artifactID, expectedStatus, expectedConflict, expectedNotFound) in [
            ("conflict_rev", 409, WebPublishing.Conflict.revisionConflict, false),
            ("conflict_live", 409, WebPublishing.Conflict.notRevoked, false),
            ("gone_page", 404, nil, true),
        ] as [(String, Int, WebPublishing.Conflict?, Bool)] {
            do {
                _ = try await api.permanentDeleteArtifact(.init(artifactID), expectedRevision: 3)
                Issue.record("Expected Hub error for \(artifactID)")
            } catch let refusal as APIError {
                #expect(refusal.status == expectedStatus)
                #expect(refusal.webPublishingConflict == expectedConflict)
                #expect(refusal.isWebPublishingNotFound == expectedNotFound)
                #expect(refusal.requestPath == "/api/v1/artifacts/\(artifactID)/permanent-delete")
            }
        }
    }

    @Test func permanentDeleteVisibilityRuleAllowsOnlyRevokedPages() throws {
        let active = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(Fixture.artifact.utf8))
        #expect(active.effectiveStatus == .active)
        #expect(!active.canPermanentDelete)

        let expiredJSON = Fixture.artifact.replacingOccurrences(of: #""expired":false"#, with: #""expired":true"#)
        let expired = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(expiredJSON.utf8))
        #expect(expired.effectiveStatus == .expired)
        #expect(!expired.canPermanentDelete)

        let revokedAdmin = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(Fixture.revokedArtifact.utf8))
        #expect(revokedAdmin.effectiveStatus == .revoked)
        #expect(revokedAdmin.canPermanentDelete)

        let revokedOwnerJSON = Fixture.revokedArtifact.replacingOccurrences(of: #""revoked_by_kind":"admin""#, with: #""revoked_by_kind":"owner""#)
        let revokedOwner = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(revokedOwnerJSON.utf8))
        #expect(revokedOwner.canPermanentDelete)

        let revokedAssistantJSON = Fixture.revokedArtifact.replacingOccurrences(of: #""revoked_by_kind":"admin""#, with: #""revoked_by_kind":"assistant""#)
        let revokedAssistant = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(revokedAssistantJSON.utf8))
        #expect(revokedAssistant.canPermanentDelete)

        let unknownStatusJSON = Fixture.revokedArtifact.replacingOccurrences(of: #""status":"revoked""#, with: #""status":"archived""#)
        let unknownStatus = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(unknownStatusJSON.utf8))
        #expect(unknownStatus.status == .unknown)
        #expect(!unknownStatus.canPermanentDelete)
    }

    @Test func decodesAgentOriginFieldsOnArtifactsDraftsAndVersions() throws {
        let agentArtifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(Fixture.agentArtifact.utf8))
        #expect(agentArtifact.sourceKind == .agentSession)
        #expect(agentArtifact.sourceMachineID == "machine-1")
        #expect(agentArtifact.sourceMachineName == "Work Laptop")
        #expect(agentArtifact.sourceSessionID == "session-42")
        #expect(agentArtifact.sourceSessionTitle == "Build release dashboard")
        #expect(agentArtifact.sourceTodoID == "todo-9")
        #expect(agentArtifact.sourceTodoTitle == "Publish release status")
        #expect(agentArtifact.autoUpdateSourceKind == .agentSession)
        #expect(agentArtifact.autoUpdateMachineID == "machine-1")
        #expect(agentArtifact.origin.isAgentSession)
        #expect(agentArtifact.origin.agentSessionKey(group: "team") == SessionKey(group: "team", machineID: "machine-1", sessionID: "session-42"))

        // Older hubs omit source_* fields; decoding remains backward-compatible and hides Agent origin UI.
        let legacyArtifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(Fixture.artifact.utf8))
        #expect(legacyArtifact.sourceKind == nil)
        #expect(legacyArtifact.autoUpdateSourceKind == nil)
        #expect(legacyArtifact.autoUpdateMachineID == nil)
        #expect(!legacyArtifact.origin.isAgentSession)
        #expect(legacyArtifact.origin.agentSessionKey() == nil)

        // Assistant-published pages do not expose an Agent session origin even if machine/session fields exist.
        let assistantArtifactJSON = Fixture.agentArtifact.replacingOccurrences(of: #""source_kind":"agent_session""#, with: #""source_kind":"assistant_tool""#)
        let assistantArtifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(assistantArtifactJSON.utf8))
        #expect(assistantArtifact.sourceKind == .assistantTool)
        #expect(!assistantArtifact.origin.isAgentSession)
        #expect(assistantArtifact.origin.agentSessionKey() == nil)

        // Agent-originated draft decodes full provenance and forwards it into ConfirmCardPayload.
        let agentDraftPreview = try JSON.decoder.decode(WebPublishing.DraftPreview.self, from: Data(Fixture.agentDraftPreview.utf8))
        let draft = agentDraftPreview.draft
        #expect(draft.sourceKind == .agentSession)
        #expect(draft.sourceMachineID == "machine-1")
        #expect(draft.sourceMachineName == "Work Laptop")
        #expect(draft.sourceSessionID == "session-42")
        #expect(draft.sourceSessionTitle == "Build release dashboard")
        #expect(draft.sourceTodoID == "todo-9")
        #expect(draft.sourceTodoTitle == "Publish release status")
        #expect(draft.origin.isAgentSession)
        #expect(draft.origin.agentSessionKey() == SessionKey(machineID: "machine-1", sessionID: "session-42"))

        let confirmPayload = agentDraftPreview.confirmCardPayload
        #expect(confirmPayload.origin == draft.origin)
        #expect(confirmPayload.origin.agentSessionKey(group: "team") == SessionKey(group: "team", machineID: "machine-1", sessionID: "session-42"))

        // Blank machine or session IDs never produce a navigable SessionKey.
        let incompleteOrigin = WebPublishing.Origin(
            sourceKind: .agentSession,
            machineID: "   ",
            machineName: "Work Laptop",
            sessionID: "session-42",
            sessionTitle: "Build release dashboard",
            todoID: nil,
            todoTitle: nil
        )
        #expect(incompleteOrigin.isAgentSession)
        #expect(incompleteOrigin.agentSessionKey() == nil)

        // Future unknown source_kind values decode safely as .unknown.
        let unknownDraftJSON = Fixture.agentDraft.replacingOccurrences(of: #""source_kind":"agent_session""#, with: #""source_kind":"future_kind""#)
        let unknownDraft = try JSON.decoder.decode(WebPublishing.Draft.self, from: Data(unknownDraftJSON.utf8))
        #expect(unknownDraft.sourceKind == .unknown)
        #expect(!unknownDraft.origin.isAgentSession)

        // Agent version history kinds decode cleanly.
        let versionsJSON = """
        [
            {"version":2,"title":"Release status","network_level":"standard","allow_downloads":false,
             "content_sha256":"sha-2","total_bytes":120,"file_count":2,"by_kind":"agent_auto","created_at":"2026-12-07T09:00:00Z"},
            {"version":1,"title":"Release status","network_level":"standard","allow_downloads":false,
             "content_sha256":"sha-1","total_bytes":100,"file_count":1,"by_kind":"agent_confirmed","created_at":"2026-12-07T08:00:00Z"}
        ]
        """
        let versions = try JSON.decoder.decode([WebPublishing.Version].self, from: Data(versionsJSON.utf8))
        #expect(versions.map(\.byKind) == [.agentAuto, .agentConfirmed])
    }

    @Test func wireLifetimePresetsAndUnknownValues() throws {
        for (preset, days) in zip(WebPublishing.Lifetime.presets, ["1", "7", "30", "0"]) {
            #expect(try JSON.decoder.decode(WebPublishing.Lifetime.self, from: Data(days.utf8)) == preset)
            #expect(try JSON.encoder.encode(preset) == Data(days.utf8))
        }
        let future = try JSON.decoder.decode(WebPublishing.Lifetime.self, from: Data("90".utf8))
        #expect(future == .unknown)
        #expect(throws: WebPublishing.RequestError.unknownLifetime) { try JSON.encoder.encode(future) }
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data("""
        {"enabled":true,"public_origin":"https://pages.example.com","mode":"future","default_network":"future",
        "default_allow_downloads":true,"default_expiry_days":90,"globally_paused":true,"limits":{}}
        """.utf8))
        #expect(config.mode == .unknown && config.defaultNetwork == .unknown && config.defaultExpiryDays == .unknown)
        #expect(config.defaultAllowDownloads && config.globallyPaused)
        #expect(config.limits.maxSiteBytes == nil)
        #expect(throws: WebPublishing.RequestError.unknownNetworkLevel) { try JSON.encoder.encode(config.defaultNetwork) }
    }

    @Test(arguments: [
        "", "/p/token/", "//pages.example.com/p/token/", "https://app.example.com/p/token/",
        "https://pages.example.com.evil.example/p/token/", "https://elsewhere.example.com/p/token/",
        "http://pages.example.com/p/token/", "https://pages.example.com:444/p/token/",
        "javascript:alert(1)", "data:text/html,example", "blob:https://pages.example.com/p/token/",
        "https://pages.example.com@elsewhere.example.com/p/token/", "https://user@pages.example.com/p/token/",
        "https://pages.example.com/s/token/", "https://pages.example.com/p//", "https://pages.example.com/p/token",
        "https://pages.example.com/p/token/../", "https://pages.example.com/%70/token/",
        "https://pages.example.com/p/%2Ftoken/", "https://pages.example.com\\@elsewhere.example.com/p/token/",
        "https://pages.example.com/p/token/?q=1", "https://pages.example.com/p/token/#anchor",
        "https://pages.example.com./p/token/", "https://%70ages.example.com/p/token/",
    ])
    func rejectsInvalidPreviewOriginsAndPaths(_ candidate: String) throws {
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config().utf8))
        #expect(WebPublishing.validatedPreviewURL(candidate, config: config, appURL: Fixture.appURL) == nil)
    }

    @Test func validatesConfiguredOriginAndRejectsMisconfiguredAppOrigin() throws {
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config().utf8))
        #expect(WebPublishing.validatedPreviewURL("https://PAGES.EXAMPLE.COM:443/p/token/", config: config, appURL: Fixture.appURL) != nil)
        let loopback = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(origin: "http://pages.localhost:18660").utf8))
        #expect(WebPublishing.validatedPreviewURL("http://pages.localhost:18660/p/token/", config: loopback, appURL: Fixture.appURL) != nil)
        #expect(WebPublishing.validatedPreviewURL("http://pages.localhost/p/token/", config: loopback, appURL: Fixture.appURL) == nil)
        let ipv6 = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(origin: "http://[::1]:18660").utf8))
        #expect(WebPublishing.validatedPreviewURL("http://[::1]:18660/p/token/", config: ipv6, appURL: Fixture.appURL) != nil)
        let idnOrigin = "https://xn--bcher-kva.example"
        let idn = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(origin: idnOrigin).utf8))
        #expect(WebPublishing.validatedPreviewURL(idnOrigin + "/p/token/", config: idn, appURL: Fixture.appURL) != nil)
        #expect(WebPublishing.validatedPreviewURL(idnOrigin + "/p/token/", config: idn, appURL: URL(string: "https://bücher.example")!) == nil)
        let app = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(origin: "https://app.example.com:444").utf8))
        #expect(WebPublishing.validatedPreviewURL("https://app.example.com:444/p/token/", config: app, appURL: Fixture.appURL) == nil)
        let malformed = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(origin: "https://pages.example.com/path").utf8))
        #expect(WebPublishing.validatedPreviewURL(Fixture.previewURL, config: malformed, appURL: Fixture.appURL) == nil)
        let disabled = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config(enabled: false).utf8))
        #expect(WebPublishing.validatedPreviewURL(Fixture.previewURL, config: disabled, appURL: Fixture.appURL) == nil)
    }

    private func body(_ hub: FakeHub, _ method: String, _ path: String) throws -> [String: JSONValue] {
        let sent = hub.sent(method, path)
        #expect(sent.count == 1)
        let bytes = try #require(sent.first?.body)
        return try JSON.decoder.decode([String: JSONValue].self, from: bytes)
    }

    // MARK: Page sign-in and page data (#26631)

    @Test func decodesPageStorageTotalsAndOlderHubsWithout() throws {
        let withData = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(StateFixture.artifact(keys: 3, bytes: 2048, locked: true).utf8))
        #expect(withData.supportsPageStorage)
        #expect(withData.hasStoredData)
        #expect(withData.stateKeyCount == 3 && withData.stateBytes == 2048)
        #expect(withData.ownerStateLocked == true)
        let empty = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(StateFixture.artifact(keys: 0, bytes: 0, locked: false).utf8))
        #expect(empty.supportsPageStorage && !empty.hasStoredData)
        // A hub from before page storage sends none of the fields: no sign-in, no data panel.
        let older = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(Fixture.artifact.utf8))
        #expect(!older.supportsPageStorage && !older.hasStoredData)
        #expect(older.stateBytes == nil && older.ownerStateLocked == nil && older.guestAppendEnabled == nil)
        // Whether the page takes visitors' entries (#28536).
        let takesEntries = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(StateFixture.artifact(keys: 3, bytes: 2048, locked: false, guestAppend: true).utf8))
        #expect(takesEntries.guestAppendEnabled == true)
    }

    @Test func ownerSessionKeepsTheClaimLinkApartFromThePublicLink() throws {
        let config = try JSON.decoder.decode(WebPublishing.Config.self, from: Data(Fixture.config().utf8))
        func launch(_ publicURL: String, _ claimURL: String) throws -> WebPublishing.OwnerLaunch? {
            let json = #"{"public_url":"\#(publicURL)","claim_url":"\#(claimURL)","claim_expires_at":"2026-12-09T09:01:00Z"}"#
            return try JSON.decoder.decode(WebPublishing.OwnerSession.self, from: Data(json.utf8))
                .validatedLaunch(config: config, appURL: Fixture.appURL)
        }
        let ok = try #require(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/claim?c=code_1"))
        #expect(ok.publicURL.absoluteString == "https://pages.example.com/s/live_1/")
        #expect(ok.claimURL.absoluteString == "https://pages.example.com/s/live_1/__persona/claim?c=code_1")
        // The public link, the only one shared, never carries the code or the sign-in route.
        #expect(!ok.publicURL.absoluteString.contains("__persona") && ok.publicURL.query() == nil)

        // Every link must be on the publishing origin, for the same page, with nothing but the code.
        #expect(try launch("https://pages.example.com/s/live_1/", "https://app.example.com/s/live_1/__persona/claim?c=x") == nil)
        #expect(try launch("https://app.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/claim?c=x") == nil)
        #expect(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/other/__persona/claim?c=x") == nil)
        #expect(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/claim?c=x&next=y") == nil)
        #expect(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/claim?c=") == nil)
        #expect(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/login?c=x") == nil)
        #expect(try launch("https://pages.example.com/s/live_1/", "https://pages.example.com/s/live_1/__persona/claim?c=x#f") == nil)
        #expect(try launch("https://pages.example.com/p/live_1/", "https://pages.example.com/p/live_1/__persona/claim?c=x") == nil)
    }

    @Test func recognizesThePagesOwnSignInAndItsReturnPath() {
        let page = URL(string: "https://pages.example.com/s/live_1/__persona/claim?c=x")!
        typealias Request = WebPublishing.OwnerSignInRequest
        // The page's sign-in on the publishing origin, and the web app's sign-in it redirects to.
        #expect(Request(URL(string: "https://pages.example.com/s/live_1/__persona/login?return_to=%2Fs%2Flive_1%2Fday-2"), publishingOrigin: page)
                == .signIn(returnTo: "/s/live_1/day-2"))
        #expect(Request(URL(string: "https://app.example.com/artifacts/sign-in?return_to=%2Fs%2Flive_1%2F"), publishingOrigin: page)
                == .signIn(returnTo: "/s/live_1/"))
        // A return path that is not a page's falls back to the page's home (nil).
        #expect(Request(URL(string: "https://app.example.com/artifacts/sign-in?return_to=https%3A%2F%2Fevil.example"), publishingOrigin: page)
                == .signIn(returnTo: nil))
        #expect(Request(URL(string: "https://pages.example.com/s/live_1/__persona/login"), publishingOrigin: page) == .signIn(returnTo: nil))
        // Anything else is an ordinary navigation.
        #expect(Request(URL(string: "https://pages.example.com/s/live_1/about.html"), publishingOrigin: page) == .none)
        #expect(Request(URL(string: "https://pages.example.com/artifacts/sign-in"), publishingOrigin: page) == .none)
        #expect(Request(URL(string: "https://evil.example/s/x/__persona/login"), publishingOrigin: page) == .none)
        #expect(Request(nil, publishingOrigin: page) == .none)
    }

    @Test func sendsOwnerSessionAndPageDataRequests() async throws {
        let hub = FakeHub()
        let session = #"{"public_url":"https://pages.example.com/s/live_1/","claim_url":"https://pages.example.com/s/live_1/__persona/claim?c=a","claim_expires_at":"2026-12-09T09:01:00Z"}"#
        hub.on("POST", "/api/v1/artifacts/owner-session", json: session)
        hub.on("POST", "/api/v1/artifacts/owner-sessions/revoke-all", json: #"{"revoked":3}"#)
        hub.on("GET", "/api/v1/artifacts/art_1/state", json: StateFixture.page(keys: ["progress:1", "todos"], next: "dG9kb3M"))
        hub.on("GET", "/api/v1/artifacts/art_1/state/item", json: StateFixture.itemResponse)
        hub.on("DELETE", "/api/v1/artifacts/art_1/state/item", json: #"{"deleted":true}"#)
        hub.on("DELETE", "/api/v1/artifacts/art_1/state", json: #"{"deleted":4}"#)
        hub.on("GET", "/api/v1/artifacts/art_1/state/export", json: #"{"format":"persona.artifact.state.v1","scopes":{}}"#)
        hub.on("PATCH", "/api/v1/artifacts/art_1", json: #"{"artifact":\#(StateFixture.artifact(keys: 2, bytes: 90, locked: true))}"#)
        let api = hub.client
        let id = WebPublishing.ArtifactID("art_1")

        _ = try await api.mintOwnerSession(id)
        _ = try await api.mintOwnerSession(returnTo: "/s/live_1/day-2")
        let bodies = try hub.sent("POST", "/api/v1/artifacts/owner-session").map {
            try JSON.decoder.decode([String: JSONValue].self, from: try #require($0.body))
        }
        // Exactly one of the two, as the hub requires.
        #expect(bodies == [["artifact_id": .string("art_1")], ["return_to": .string("/s/live_1/day-2")]])
        #expect(try await api.revokeAllWebPageSessions() == 3)

        let page = try await api.listArtifactState(id, scope: .publicRead, prefix: "prog", cursor: "abc")
        // A hub without visitors' entries sends no guest usage: they count as none.
        #expect(page.usage.guestAppendKeys == 0 && page.usage.guestAppendBytes == 0)
        #expect(page.items.allSatisfy { $0.entryText == nil && $0.by == nil })
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "public-read", "prefix": "prog", "limit": "50", "cursor": "abc"])
        #expect(page.items.map(\.key) == ["progress:1", "todos"])
        #expect(page.items.first?.updatedBy == .assistant)
        #expect(page.nextCursor == "dG9kb3M")
        #expect(page.usage.bytes == 300 && page.usage.keys == 5 && page.usage.keys(in: .publicRead) == 1)
        #expect(page.limits.maxPageBytes == 10_485_760 && page.ownerBytes == 4096 && !page.locked)
        _ = try await api.listArtifactState(id, scope: .mine)
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "mine", "limit": "50"])

        let value = try await api.artifactStateItem(id, scope: .mine, key: "todos")
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state/item").last?.query == ["scope": "mine", "key": "todos"])
        #expect(value.item.rev == 7 && value.item.updatedBy == .ownerPage)
        // The value as the page wrote it: its own member order, formatted.
        #expect(value.json == "{\n  \"zeta\": 1,\n  \"alpha\": [\n    \"a, b\",\n    {}\n  ]\n}")

        #expect(try await api.deleteArtifactStateItem(id, scope: .mine, key: "todos", ifMatch: 7))
        let delete = try #require(hub.sent("DELETE", "/api/v1/artifacts/art_1/state/item").last)
        #expect(delete.query == ["scope": "mine", "key": "todos"])
        #expect(delete.headers["If-Match"] == "\"7\"")
        #expect(try await api.clearArtifactState(id, scope: .publicRead) == 4)
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "public-read"])
        #expect(try await api.clearArtifactState(id, scope: .guestAppend) == 4)
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "guest-append"])
        let export = try await api.exportArtifactState(id)
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state/export").last?.query == ["scope": "all"])
        #expect(String(decoding: export, as: UTF8.self).contains("persona.artifact.state.v1"))

        let locked = try await api.setArtifactStateLocked(id, locked: true, expectedRevision: 9)
        #expect(locked.ownerStateLocked == true)
        let patch = try JSON.decoder.decode([String: JSONValue].self, from: try #require(hub.sent("PATCH", "/api/v1/artifacts/art_1").last?.body))
        #expect(patch == ["expected_revision": .number(9), "owner_state_locked": .bool(true)])
    }

    @Test func listsVisitorsEntriesWithTheirValuesAsPlainText() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/art_1/state", json: StateFixture.guestPage(next: "dm90ZXM"))
        let page = try await hub.client.listArtifactState(.init("art_1"), scope: .guestAppend, cursor: "abc", includeValues: true)
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query
                == ["scope": "guest-append", "limit": "50", "cursor": "abc", "include_values": "1"])
        #expect(page.items.map(\.by) == [.guest, .owner, .guest])
        #expect(page.items.map(\.isVisitorEntry) == [true, false, true])
        #expect(page.items.first?.updatedBy == .guest)
        // The page's own order; HTML and a Markdown link stay as the characters a visitor typed.
        #expect(page.items.map(\.entryText) == [
            "text: Count me in <b>twice</b> [link](https://evil.example) · name: Ana",
            "Thanks for coming!",
            #"{"choice":"Saturday","extra":{"note":"x"}}"#,
        ])
        #expect(page.usage.guestAppendKeys == 3 && page.usage.guestAppendBytes == 178)
        #expect(page.usage.keys == 8 && page.usage.bytes == 478)
        #expect(page.usage.keys(in: .guestAppend) == 3 && page.usage.bytes(in: .guestAppend) == 178)
        #expect(page.usage.bytes(in: .mine) == 200 && page.usage.bytes(in: .publicRead) == 100)
        #expect(page.nextCursor == "dm90ZXM")
        #expect(WebPublishing.StateScopes(.guestAppend) == .guestAppend)
    }

    @Test func entryTextIsOneLineOfTheValueInItsOwnOrder() {
        func text(_ raw: String) -> String { WebPublishing.stateEntryText(rawJSON: raw) }
        #expect(text(#""Line one\nline \"two\"""#) == "Line one\nline \"two\"")
        #expect(text("42") == "42" && text("true") == "true" && text("null") == "null")
        #expect(text(#" { "zeta" : "z" , "alpha" : 1, "ok": false, "none": null } "#) == "zeta: z · alpha: 1 · ok: false · none: null")
        #expect(text(#"{"name":"Bo","tags":["a","b"]}"#) == #"{"name":"Bo","tags":["a","b"]}"#)
        #expect(text(#"[ 1, "two words" ]"#) == #"[1,"two words"]"#)
        #expect(text("{}") == "{}")
        let long = text("\"" + String(repeating: "a", count: 600) + "\"")
        #expect(long.count == WebPublishing.stateEntryTextLimit + 1 && long.hasSuffix("…"))
        #expect(RawJSON.members(of: "[1]") == nil && RawJSON.scalarText("{}") == nil)
        #expect(RawJSON.texts(of: "value", inEachElementAt: ["items"], in: Data(#"{"items":[{"value":1},{"key":"k"},{"value":{"a":"]"}}]}"#.utf8))
                == ["1", nil, #"{"a":"]"}"#])
        #expect(RawJSON.texts(of: "value", inEachElementAt: ["items"], in: Data(#"{"items":{}}"#.utf8)) == nil)
    }

    @Test func rawJSONReadsAValueAsWrittenAndFormatsIt() {
        let data = Data(#"{"item":{"key":"k","value":{"b":"}\"]","a":[1,2.5e3,true,null]},"rev":1},"next":[]}"#.utf8)
        #expect(RawJSON.text(at: ["item", "value"], in: data) == #"{"b":"}\"]","a":[1,2.5e3,true,null]}"#)
        #expect(RawJSON.text(at: ["item", "rev"], in: data) == "1")
        #expect(RawJSON.text(at: ["next"], in: data) == "[]")
        #expect(RawJSON.text(at: ["item", "missing"], in: data) == nil)
        #expect(RawJSON.text(at: ["item"], in: Data("[1]".utf8)) == nil)
        #expect(RawJSON.pretty(#"{"b":"}\"]","a":[1,{}]}"#) == "{\n  \"b\": \"}\\\"]\",\n  \"a\": [\n    1,\n    {}\n  ]\n}")
        #expect(RawJSON.pretty(#""a, b""#) == #""a, b""#)
        #expect(RawJSON.pretty("42") == "42")
        #expect(WebPublishing.isValidStatePrefix("progress:day-1/a_b.c"))
        #expect(!WebPublishing.isValidStatePrefix("a b") && !WebPublishing.isValidStatePrefix("a..b") && !WebPublishing.isValidStatePrefix("日"))
    }
}

private nonisolated enum Fixture {
    static let appURL = URL(string: "https://app.example.com")!
    static let previewURL = "https://pages.example.com/p/fixture/"
    static let file = #"{"path":"index.html","sha256":"file-digest","size_bytes":35,"content_type":"text/html"}"#
    static let artifact = """
    {"artifact_id":"art_1","title":"Travel notes","summary":"A static site","status":"active","expired":false,
    "current_version":3,"revision":4294967300,"network_level":"open","allow_downloads":true,"entry_path":"index.html",
    "content_sha256":"published-digest","total_bytes":35,"file_count":1,"auto_update_enabled":true,"can_toggle_auto_update":true,
    "auto_update_conversation":"conversation-1","expiry_reminder_muted":true,"view_count":4294967301,
    "url":"https://pages.example.com/s/fixture/","expires_at":"2027-01-07T08:00:00Z",
    "last_viewed_at":"2026-12-07T08:00:00.123456Z","created_at":"2026-12-06T08:00:00Z","updated_at":"2026-12-07T08:00:00Z",
    "files":[\(file)]}
    """
    static let revokedArtifact = """
    {"artifact_id":"art_2","title":"Travel notes","status":"revoked","expired":false,"current_version":1,"revision":2,
    "network_level":"offline","allow_downloads":false,"entry_path":"index.html","content_sha256":"archived-digest",
    "total_bytes":12,"file_count":1,"auto_update_enabled":false,"can_toggle_auto_update":false,"view_count":0,
        "revoked_by_kind":"admin","revoked_reason":"fixture","revoked_at":"2026-12-07T08:00:00Z",
    "created_at":"2026-12-06T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """
    static let artifactResponse = #"{"artifact":\#(artifact)}"#
    static let draft = """
    {"draft_id":"draft/id?%","source_kind":"assistant_tool","source_conversation":"conversation-1",
    "allow_auto_update_opt_in":true,"target_artifact_id":"art_1","status":"pending","title":"Travel notes",
    "network_level":"offline","allow_downloads":false,"entry_path":"index.html","content_sha256":"reviewed-digest",
    "total_bytes":35,"file_count":1,"revision":4294967310,"suggested_expiry_days":0,"fallback_reason":"secret_warning",
    "warnings":[{"kind":"secret_suspected","rule":"fixture-rule","file":"index.html","line":7,"snippet":"fixture snippet"},
    {"kind":"future_warning"}],"interaction_id":"interaction-1","expires_at":"2026-12-14T08:00:00Z",
    "created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z","files":[\(file)]}
    """
    static let publishedDraft = draft.replacingOccurrences(of: #""status":"pending""#,
        with: #""status":"published","published_artifact_id":"art_1","published_version":3"#)
    static let draftPreview = #"{"draft":\#(draft),"preview_url":"\#(previewURL)"}"#
    static let agentArtifact = """
    {"artifact_id":"art_agent","title":"Release status","summary":"Agent build report","status":"active","expired":false,
    "current_version":2,"revision":5,"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
    "content_sha256":"agent-digest","total_bytes":128,"file_count":2,"source_kind":"agent_session",
    "source_machine_id":"machine-1","source_machine_name":"Work Laptop","source_session_id":"session-42",
    "source_session_title":"Build release dashboard","source_todo_id":"todo-9","source_todo_title":"Publish release status",
    "auto_update_enabled":true,"auto_update_source_kind":"agent_session","auto_update_machine_id":"machine-1",
    "auto_update_conversation":"session-42","can_toggle_auto_update":true,"view_count":7,
    "url":"https://pages.example.com/s/agent_fixture/","expires_at":"2027-01-07T08:00:00Z",
    "created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T09:00:00Z"}
    """
    static let agentDraft = """
    {"draft_id":"draft_agent","source_kind":"agent_session","source_conversation":"session-42",
    "source_machine_id":"machine-1","source_machine_name":"Work Laptop","source_session_id":"session-42",
    "source_session_title":"Build release dashboard","source_todo_id":"todo-9","source_todo_title":"Publish release status",
    "allow_auto_update_opt_in":true,"status":"pending","title":"Release status","summary":"Agent build report",
    "network_level":"standard","allow_downloads":false,"entry_path":"index.html","content_sha256":"agent-draft-digest",
    "total_bytes":128,"file_count":2,"revision":3,"suggested_expiry_days":7,"warnings":[],
    "expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """
    static let agentDraftPreview = #"{"draft":\#(agentDraft),"preview_url":"\#(previewURL)"}"#

    static func config(origin: String = "https://pages.example.com", enabled: Bool = true) -> String {
        """
        {"enabled":\(enabled),"public_origin":"\(origin)","mode":"path","default_network":"standard",
        "default_allow_downloads":false,"default_expiry_days":7,"globally_paused":false,"limits":{
        "max_site_bytes":52428800,"max_file_bytes":10485760,"max_files_per_site":1000,"max_total_hub_bytes":5368709120,
        "max_active_per_owner":100,"max_pending_drafts_per_owner":20,"max_versions_per_site":20,
        "rate_limit_ip_per_min":120,"rate_limit_token_per_min":240}}
        """
    }
}

private func httpClient(host: String) -> APIClient {
    let sessionConfig = URLSessionConfiguration.ephemeral
    sessionConfig.protocolClasses = [PublishingHTTPFixture.self]
    let routed = ServerConfig(url: URL(string: "https://\(host)")!, token: host)
    var api = APIClient(config: .init(url: Fixture.appURL, token: "initial"), session: URLSession(configuration: sessionConfig), group: host)
    api.requestRoute = { routed }
    return api
}

private nonisolated final class PublishingHTTPFixture: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url, let host = url.host(), request.value(forHTTPHeaderField: "Authorization") == "Bearer \(host)" else {
            client?.urlProtocol(self, didFailWithError: URLError(.userAuthenticationRequired))
            return
        }
        let (status, body): (Int, String)
        switch (host, request.httpMethod, url.path()) {
        case ("legacy.example.com", "GET", "/api/v1/artifacts/config"):
            (status, body) = (404, "404 page not found")
        case ("disabled.example.com", "GET", "/api/v1/artifacts/config"):
            (status, body) = (200, Fixture.config(origin: "", enabled: false))
        case ("second.example.com", "GET", "/api/v1/artifacts/config"):
            (status, body) = (200, Fixture.config(origin: "https://second-pages.example.com"))
        case ("second.example.com", "POST", "/api/v1/artifact-drafts")
            where ["text/html", "application/zip"].contains(request.value(forHTTPHeaderField: "Content-Type")) &&
                  URLComponents(url: url, resolvingAgainstBaseURL: false)?.percentEncodedQuery == "title=C%2B%2B%20%26%20notes":
            (status, body) = (201, Fixture.draftPreview.replacingOccurrences(of: "assistant_tool", with: "owner_upload"))
        case ("second.example.com", "GET", "/api/v1/artifact-drafts/draft_a"):
            (status, body) = (200, Fixture.draftPreview.replacingOccurrences(of: "draft/id?%", with: "draft_a"))
        case ("second.example.com", "POST", "/api/v1/artifact-drafts/draft_a/publish"):
            (status, body) = (409, #"{"code":"draft_changed","error":"Draft changed"}"#)
        case ("second.example.com", "GET", "/api/v1/artifact-drafts/missing"):
            (status, body) = (404, #"{"code":"not_found","error":"Draft not found"}"#)
        case ("second.example.com", "POST", "/api/v1/artifacts/conflict_rev/permanent-delete"):
            (status, body) = (409, #"{"code":"revision_conflict","error":"This page changed elsewhere. Refresh and try again."}"#)
        case ("second.example.com", "POST", "/api/v1/artifacts/conflict_live/permanent-delete"):
            (status, body) = (409, #"{"code":"not_revoked","error":"Take this published page offline before deleting it permanently."}"#)
        case ("second.example.com", "POST", "/api/v1/artifacts/gone_page/permanent-delete"):
            (status, body) = (404, #"{"code":"not_found","error":"This published page or draft was not found."}"#)
        default:
            (status, body) = (403, #"{"code":"human_owner_required","error":"Owner required"}"#)
        }
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

/// Page storage fixtures (#26631): the hub's owner API shapes (docs/server/web-publishing.md "Owner API").
nonisolated enum StateFixture {
    static func artifact(keys: Int, bytes: Int64, locked: Bool, id: String = "art_1", status: String = "active",
                         revision: Int64 = 9, guestAppend: Bool? = nil) -> String {
        """
        {"artifact_id":"\(id)","title":"Trip checklist","status":"\(status)","expired":false,"current_version":3,
        "revision":\(revision),"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
        "content_sha256":"sha","total_bytes":1024,"file_count":2,"auto_update_enabled":false,"can_toggle_auto_update":true,
        "view_count":3,"url":\(status == "active" ? "\"https://pages.example.com/s/live_1/\"" : "null"),
        "created_at":"2026-12-06T08:00:00Z","updated_at":"2026-12-07T08:00:00Z",\(guestAppend.map { #""guest_append_enabled":\#($0),"# } ?? "")
        "state_bytes":\(bytes),"state_key_count":\(keys),"owner_state_locked":\(locked)}
        """
    }

    static func page(keys: [String], next: String? = nil, locked: Bool = false, mineKeys: Int = 4) -> String {
        let items = keys.enumerated().map { i, key in
            #"{"key":"\#(key)","scope":"mine","rev":\#(i + 1),"bytes":\#(10 * (i + 1)),"updated_at":"2026-12-09T08:00:00Z","updated_by":"\#(i == 0 ? "assistant" : "owner_page")"}"#
        }
        return """
        {"items":[\(items.joined(separator: ","))],"next_cursor":\(next.map { "\"\($0)\"" } ?? "null"),
        "usage":{"mine_bytes":200,"mine_keys":\(mineKeys),"public_read_bytes":100,"public_read_keys":1},"owner_bytes":4096,
        "limits":{"max_value_bytes":262144,"max_page_bytes":10485760,"max_page_keys":5000,"max_owner_bytes":104857600},
        "locked":\(locked)}
        """
    }

    static let itemResponse = #"{"item":{"key":"todos","scope":"mine","value":{"zeta":1,"alpha":["a, b",{}]},"rev":7,"bytes":30,"updated_at":"2026-12-09T08:00:00Z","updated_by":"owner_page"}}"#

    /// Visitors' entries as the owner's list sends them with `include_values`: a visitor's comment whose text holds
    /// HTML and a Markdown link, the owner's own entry (a string), and a vote with a nested object.
    static let guestItems = [
        #"{"key":"thread-1/1765357200000-0a1b2c3d4e5f","scope":"guest-append","value":{"text":"Count me in <b>twice</b> [link](https://evil.example)","name":"Ana"},"rev":1,"bytes":84,"updated_at":"2026-12-09T08:00:00Z","updated_by":"guest","by":"guest"}"#,
        #"{"key":"thread-1/1765357300000-1a2b3c4d5e6f","scope":"guest-append","value":"Thanks for coming!","rev":1,"bytes":20,"updated_at":"2026-12-09T09:00:00Z","updated_by":"owner_page","by":"owner"}"#,
        #"{"key":"votes/1765357400000-2b3c4d5e6f70","scope":"guest-append","value":{"choice":"Saturday","extra":{"note":"x"}},"rev":1,"bytes":74,"updated_at":"2026-12-09T10:00:00Z","updated_by":"guest","by":"guest"}"#,
    ]

    /// One page of visitors' entries (`guest-append`) with the page's usage in all three scopes.
    static func guestPage(entries: [String] = guestItems, next: String? = nil, guestKeys: Int = 3, guestBytes: Int64 = 178) -> String {
        """
        {"items":[\(entries.joined(separator: ","))],"next_cursor":\(next.map { "\"\($0)\"" } ?? "null"),
        "usage":{"mine_bytes":200,"mine_keys":4,"public_read_bytes":100,"public_read_keys":1,
        "guest_append_bytes":\(guestBytes),"guest_append_keys":\(guestKeys)},"owner_bytes":4096,
        "limits":{"max_value_bytes":262144,"max_page_bytes":10485760,"max_page_keys":5000,"max_owner_bytes":104857600},
        "locked":false}
        """
    }
}
