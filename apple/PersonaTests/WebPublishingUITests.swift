import Foundation
import PersonaWire
import Testing
import WebKit
@testable import Persona

@MainActor
@Suite(.serialized)
struct WebPublishingUITests {
    @Test func confirmationCardParsesMetadataWarningsAndOriginGating() async throws {
        let interaction = makeWebPublishInteraction(
            previewURL: UIFixture.previewURL,
            targetArtifactID: "art_1",
            warnings: [
                .object([
                    "kind": .string("secret_suspected"),
                    "rule": .string("api-key"),
                    "file": .string("app.js"),
                    "line": .number(42),
                    "snippet": .string("sk-redacted"),
                ]),
            ],
            fallbackReason: "secret_warning"
        )
        #expect(interaction.isWebPublish)
        #expect(interaction.symbol == Theme.Icon.web)
        #expect(interaction.title == String(localized: "Update Published Page [Web Publishing]"))

        let payload = try #require(interaction.webPublishPayload)
        #expect(payload.draftID == WebPublishing.DraftID("draft_1"))
        #expect(payload.revision == 7)
        #expect(payload.contentSHA256 == "sha-v1")
        #expect(payload.title == "Trip itinerary")
        #expect(payload.summary == "Interactive guide")
        #expect(payload.fileCount == 3)
        #expect(payload.totalBytes == 2048)
        #expect(payload.networkLevel == .open)
        #expect(payload.allowDownloads)
        #expect(payload.allowAutoUpdateOptIn)
        #expect(payload.suggestedExpiryDays == .thirtyDays)
        #expect(payload.fallbackReason == .secretWarning)
        #expect(payload.warnings.count == 1)
        #expect(payload.warnings.first?.kind == .secretSuspected)

        let config = try decodeConfig()
        let validModel = WebPublishConfirmModel(
            payload: payload,
            config: config,
            deps: .init(api: { nil }, appURL: { UIFixture.appURL })
        )
        #expect(validModel.hasSecretWarnings)
        #expect(validModel.selectedLifetime == .thirtyDays)
        #expect(validModel.previewAvailability == .ready(URL(string: UIFixture.previewURL)!))

        // App-origin preview URL MUST be refused by UI gating.
        let unsafeInteraction = makeWebPublishInteraction(previewURL: "https://app.example.com/p/hijack/")
        let unsafePayload = try #require(unsafeInteraction.webPublishPayload)
        let unsafeModel = WebPublishConfirmModel(
            payload: unsafePayload,
            config: config,
            deps: .init(api: { nil }, appURL: { UIFixture.appURL })
        )
        #expect(unsafeModel.previewAvailability == .unsafeOrigin)

        // Disabled Hub config gates preview cleanly.
        let disabledConfig = try decodeConfig(enabled: false, origin: "")
        let disabledModel = WebPublishConfirmModel(
            payload: payload,
            config: disabledConfig,
            deps: .init(api: { nil }, appURL: { UIFixture.appURL })
        )
        #expect(disabledModel.previewAvailability == .disabled)

        // Empty preview URL reports unavailable rather than unsafe.
        let emptyInteraction = makeWebPublishInteraction(previewURL: "")
        let emptyPayload = try #require(emptyInteraction.webPublishPayload)
        let emptyModel = WebPublishConfirmModel(
            payload: emptyPayload,
            config: config,
            deps: .init(api: { nil }, appURL: { UIFixture.appURL })
        )
        #expect(emptyModel.previewAvailability == .unavailable)

        // Main-frame WKWebView navigation guard allows only the validated publishing origin.
        let allowed = URL(string: UIFixture.previewURL)!
        #expect(PublishingWebNavigationGuard.allowsMainFrameNavigation(to: URL(string: "https://pages.example.com/p/fixture/about.html"), allowedOriginOf: allowed))
        #expect(!PublishingWebNavigationGuard.allowsMainFrameNavigation(to: URL(string: "https://app.example.com/api/v1/artifacts"), allowedOriginOf: allowed))
        #expect(!PublishingWebNavigationGuard.allowsMainFrameNavigation(to: URL(string: "https://evil.example/"), allowedOriginOf: allowed))
        #expect(!PublishingWebNavigationGuard.allowsMainFrameNavigation(to: URL(string: "javascript:alert(1)"), allowedOriginOf: allowed))

        // Published live URLs validate /s/<token>/ strictly on publishing origin.
        #expect(WebPublishing.validatedPublishedURL("https://pages.example.com/s/live_token/", config: config, appURL: UIFixture.appURL) != nil)
        #expect(WebPublishing.validatedPublishedURL("https://app.example.com/s/live_token/", config: config, appURL: UIFixture.appURL) == nil)
        #expect(WebPublishing.validatedPublishedURL("https://pages.example.com/p/live_token/", config: config, appURL: UIFixture.appURL) == nil)
    }

    @Test func draftChanged409ReloadsLatestDraftAndRequiresReconfirmation() async throws {
        let hub = FakeHub()
        var publishAttempts = 0
        hub.on("POST", "/api/v1/artifact-drafts/draft_1/publish") { req in
            publishAttempts += 1
            if publishAttempts == 1 {
                throw APIError(status: 409, message: "Draft changed", fields: ["code": "draft_changed"])
            }
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            #expect(body["expected_revision"] == .number(8))
            #expect(body["content_sha256"] == .string("sha-v2"))
            #expect(body["confirmed"] == .bool(true))
            #expect(body["expires_in_days"] == .number(7))
            #expect(body["auto_update"] == .bool(false))
            return Data(UIFixture.artifactResponse().utf8)
        }
        hub.on("GET", "/api/v1/artifact-drafts/draft_1", json: UIFixture.reloadedDraftPreview)

        let interaction = makeWebPublishInteraction(previewURL: UIFixture.previewURL)
        let initialPayload = try #require(interaction.webPublishPayload)
        let config = try decodeConfig()
        let model = WebPublishConfirmModel(
            payload: initialPayload,
            config: config,
            deps: .init(api: { hub.client }, appURL: { UIFixture.appURL })
        )
        model.selectedLifetime = .sevenDays
        model.autoUpdate = true

        // First publish fails closed with 409 draft_changed -> reloads latest draft, clears autoUpdate (now disallowed), asks user to re-confirm.
        let firstResult = await model.publish()
        #expect(firstResult == nil)
        #expect(model.draftChangedNotice)
        #expect(model.phase == .pending)
        #expect(model.payload.revision == 8)
        #expect(model.payload.contentSHA256 == "sha-v2")
        #expect(model.payload.title == "Trip itinerary (updated)")
        #expect(!model.payload.allowAutoUpdateOptIn)
        #expect(!model.autoUpdate)

        // Second publish confirms with the reloaded revision & digest.
        let published = try #require(await model.publish())
        #expect(published.id == WebPublishing.ArtifactID("art_1"))
        #expect(!model.draftChangedNotice)
        #expect(model.phase == .published(published))
        #expect(model.validatedPublishedURL?.absoluteString == "https://pages.example.com/s/live_token/")
    }

    @Test func confirmationCardDeclineFlowSettlesDraft() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts/draft_1/decline") { req in
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            #expect(body["expected_revision"] == .number(7))
            return Data(#"{"draft":\#(UIFixture.declinedDraftJSON)}"#.utf8)
        }
        let interaction = makeWebPublishInteraction(previewURL: UIFixture.previewURL)
        let payload = try #require(interaction.webPublishPayload)
        let model = WebPublishConfirmModel(
            payload: payload,
            config: try decodeConfig(),
            deps: .init(api: { hub.client }, appURL: { UIFixture.appURL })
        )

        #expect(await model.decline())
        #expect(model.phase == .declined)
        #expect(hub.sent("POST", "/api/v1/artifact-drafts/draft_1/decline").count == 1)
    }

    @Test func publishedPagesGatesOlderAndDisabledHubsGracefully() async {
        // Older Hub returning 404 on /api/v1/artifacts/config -> unsupported
        let legacyHub = FakeHub()
        legacyHub.on("GET", "/api/v1/artifacts/config") { _ in
            throw APIError(status: 404, message: "Not Found")
        }
        let legacyModel = PublishedPagesModel(deps: .init(
            api: { legacyHub.client },
            appURL: { UIFixture.appURL },
            group: { "legacy" },
            onConfigResolved: { _, _ in }
        ))
        await legacyModel.load()
        #expect(legacyModel.loadState == .unsupported)
        #expect(legacyModel.artifacts.isEmpty)

        // Configured Hub with enabled: false -> disabled
        let disabledHub = FakeHub()
        disabledHub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: false, origin: ""))
        let disabledModel = PublishedPagesModel(deps: .init(
            api: { disabledHub.client },
            appURL: { UIFixture.appURL },
            group: { "disabled" },
            onConfigResolved: { _, _ in }
        ))
        await disabledModel.load()
        #expect(disabledModel.loadState == .disabled)
        #expect(disabledHub.sent("GET", "/api/v1/artifacts").isEmpty)
    }

    @Test func publishedPagesManagesLifecycleActionsAndOriginSafety() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
        hub.on("GET", "/api/v1/artifacts", json: """
        {"artifacts":[\(UIFixture.activeArtifactJSON),\(UIFixture.revokedArtifactJSON)],"globally_paused":true}
        """)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[\#(UIFixture.pendingDraftJSON)]}"#)

        let model = PublishedPagesModel(deps: .init(
            api: { hub.client },
            appURL: { UIFixture.appURL },
            group: { "" },
            onConfigResolved: { _, _ in }
        ))
        await model.load()
        #expect(model.loadState == .ready)
        #expect(model.globallyPaused)
        #expect(model.artifacts.count == 2)
        #expect(model.pendingDrafts.count == 1)
        #expect(model.statusCounts == .init(all: 2, active: 1, expired: 0, revoked: 1))

        // Filtering by status & search query
        model.statusFilter = .revoked
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_2")])
        model.statusFilter = .all
        model.searchQuery = "Travel"
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_1")])
        model.searchQuery = ""

        let active = try #require(model.artifacts.first { $0.id == .init("art_1") })

        // Copy owner-decrypted link & handle 409 link_key_unavailable
        hub.on("GET", "/api/v1/artifacts/art_1/link", json: #"{"url":"https://pages.example.com/s/live_token/"}"#)
        #expect(await model.fetchOwnerLink(for: active.id) == "https://pages.example.com/s/live_token/")

        hub.on("GET", "/api/v1/artifacts/art_1/link") { _ in
            throw APIError(status: 409, message: "Key unavailable", fields: ["code": "link_key_unavailable"])
        }
        #expect(await model.fetchOwnerLink(for: active.id) == nil)
        #expect(model.errorByArtifact[active.id] == WebPublishingText.linkKeyUnavailableMessage)

        // Preview token validation: valid origin passes, App origin is refused
        hub.on("POST", "/api/v1/artifacts/art_1/preview-token", json: """
        {"preview_url":"\(UIFixture.previewURL)","expires_at":"2026-12-07T08:05:00Z"}
        """)
        let validPreview = await model.mintValidatedPreviewURL(for: active.id)
        #expect(validPreview == .success(URL(string: UIFixture.previewURL)!))

        hub.on("POST", "/api/v1/artifacts/art_1/preview-token", json: """
        {"preview_url":"https://app.example.com/p/bad/","expires_at":"2026-12-07T08:05:00Z"}
        """)
        let refusedPreview = await model.mintValidatedPreviewURL(for: active.id)
        #expect(refusedPreview == .failure(.unsafeOrigin))

        // Extend expiry and disable auto-update
        hub.on("PATCH", "/api/v1/artifacts/art_1", json: UIFixture.artifactResponse(revision: 11, autoUpdate: false))
        let extended = try #require(await model.extendExpiry(of: active, to: .longTerm))
        #expect(extended.revision == 11)
        let disabledAuto = try #require(await model.disableAutoUpdate(of: extended))
        #expect(!disabledAuto.autoUpdateEnabled)

        // Load versions and restore version 1
        hub.on("GET", "/api/v1/artifacts/art_1/versions", json: UIFixture.versionsJSON)
        hub.on("POST", "/api/v1/artifacts/art_1/restore", json: UIFixture.artifactResponse(revision: 12, version: 4, autoUpdate: false))
        await model.loadVersions(for: active.id)
        #expect(model.versionsByArtifact[active.id]?.count == 2)
        let restored = try #require(await model.restoreVersion(1, of: disabledAuto))
        #expect(restored.currentVersion == 4)

        // Revoke immediately
        hub.on("DELETE", "/api/v1/artifacts/art_1", json: #"{"artifact":\#(UIFixture.revokedArtifactJSON.replacingOccurrences(of: "art_2", with: "art_1"))}"#)
        let revoked = try #require(await model.revoke(restored))
        #expect(revoked.effectiveStatus == .revoked)

        // Republish revoked page with a new link
        hub.on("POST", "/api/v1/artifacts/art_1/republish", json: UIFixture.artifactResponse(revision: 13, url: "https://pages.example.com/s/brand_new/"))
        let republished = try #require(await model.republish(revoked, lifetime: .thirtyDays))
        #expect(republished.effectiveStatus == .active)
        #expect(model.republishedURLByArtifact[active.id] == "https://pages.example.com/s/brand_new/")

        // Upload local HTML bundle as new pending draft (the upload sheet's model reports it to this list)
        hub.on("POST", "/api/v1/artifact-drafts", json: UIFixture.reloadedDraftPreview)
        let fileURL = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).html")
        defer { try? FileManager.default.removeItem(at: fileURL) }
        try Data("<!doctype html><html><body>Hi</body></html>".utf8).write(to: fileURL)
        let upload = UploadArtifactModel(config: try #require(model.config), deps: model.uploadDeps())
        upload.adoptPickedFile(fileURL)
        upload.title = "Uploaded page"
        await upload.preview()
        #expect(upload.draft?.id == .init("draft_1"))
        #expect(model.pendingDrafts.contains { $0.id == .init("draft_1") })
    }

    @Test func permanentDeleteRemovesRevokedRowAndTargetingDrafts() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
        hub.on("GET", "/api/v1/artifacts", json: """
        {"artifacts":[\(UIFixture.activeArtifactJSON),\(UIFixture.expiredArtifactJSON),\(UIFixture.revokedArtifactJSON)],"globally_paused":false}
        """)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[\#(UIFixture.pendingDraftJSON),\#(UIFixture.targetingRevokedDraftJSON)]}"#)
        hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { req in
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            #expect(body == ["expected_revision": .number(3)])
            return Data(#"{"artifact_id":"art_2","deleted":true,"audit_id":"77"}"#.utf8)
        }

        let model = PublishedPagesModel(deps: .init(
            api: { hub.client },
            appURL: { UIFixture.appURL },
            group: { "" },
            onConfigResolved: { _, _ in }
        ))
        await model.load()
        #expect(model.artifacts.count == 3)
        #expect(model.statusCounts == .init(all: 3, active: 1, expired: 1, revoked: 1))
        #expect(model.pendingDrafts.count == 2)

        // Visibility rule: only taken-down (revoked) pages expose permanent delete.
        let active = try #require(model.artifacts.first { $0.id == .init("art_1") })
        let expired = try #require(model.artifacts.first { $0.id == .init("art_3") })
        let revoked = try #require(model.artifacts.first { $0.id == .init("art_2") })
        #expect(!active.canPermanentDelete)
        #expect(!expired.canPermanentDelete)
        #expect(revoked.canPermanentDelete)

        // Confirmation message includes page title (or untitled fallback) and irreversibility warning.
        let confirmMessage = WebPublishingText.permanentDeleteDialogMessage(title: revoked.title)
        #expect(confirmMessage.contains(revoked.title))
        let untitledMessage = WebPublishingText.permanentDeleteDialogMessage(title: "")
        #expect(untitledMessage.contains(String(localized: "Untitled Page [Web Publishing]")))

        let outcome = await model.permanentDelete(revoked)
        #expect(outcome == .deleted(.init(artifactID: .init("art_2"), deleted: true, auditID: "77")))
        #expect(hub.sent("POST", "/api/v1/artifacts/art_2/permanent-delete").count == 1)
        #expect(model.artifacts.map(\.id) == [.init("art_1"), .init("art_3")])
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_1"), .init("art_3")])
        #expect(model.statusCounts == .init(all: 2, active: 1, expired: 1, revoked: 0))
        // Pending draft targeting art_2 is removed; unrelated draft remains.
        #expect(model.pendingDrafts.map(\.id) == [.init("draft_pending")])
        #expect(model.bannerError == nil)
        #expect(model.busyActionByArtifact[.init("art_2")] == nil)
    }

    @Test func permanentDeleteConflictAndNotFoundShowClearMessageAndRefresh() async throws {
        // 1. 409 revision_conflict (page republished elsewhere) -> clear message + refresh shows republished live status.
        do {
            let hub = FakeHub()
            var listCalls = 0
            hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
            hub.on("GET", "/api/v1/artifacts") { _ in
                listCalls += 1
                if listCalls == 1 {
                    return Data(#"{"artifacts":[\#(UIFixture.revokedArtifactJSON)],"globally_paused":false}"#.utf8)
                }
                return Data(#"{"artifacts":[\#(UIFixture.republishedArt2JSON)],"globally_paused":false}"#.utf8)
            }
            hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
            hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { req in
                let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
                #expect(body == ["expected_revision": .number(3)])
                throw APIError(status: 409, message: "Stale revision", fields: ["code": "revision_conflict"])
            }

            let model = PublishedPagesModel(deps: .init(
                api: { hub.client },
                appURL: { UIFixture.appURL },
                group: { "" },
                onConfigResolved: { _, _ in }
            ))
            await model.load()
            let staleRevoked = try #require(model.artifacts.first)
            let outcome = await model.permanentDelete(staleRevoked)
            #expect(outcome == .conflictRefreshed(.revisionConflict, WebPublishingText.permanentDeleteRevisionConflictMessage))
            #expect(listCalls == 2)
            #expect(model.bannerError == WebPublishingText.permanentDeleteRevisionConflictMessage)
            let refreshed = try #require(model.artifacts.first)
            #expect(refreshed.revision == 4)
            #expect(refreshed.effectiveStatus == .active)
            #expect(!refreshed.canPermanentDelete)

            model.dismissBannerError()
            #expect(model.bannerError == nil)
        }

        // 2. 409 not_revoked (page is not taken down) -> clear message + refresh.
        do {
            let hub = FakeHub()
            var listCalls = 0
            hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
            hub.on("GET", "/api/v1/artifacts") { _ in
                listCalls += 1
                let json = listCalls == 1 ? UIFixture.revokedArtifactJSON : UIFixture.republishedArt2JSON
                return Data(#"{"artifacts":[\#(json)],"globally_paused":false}"#.utf8)
            }
            hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
            hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { _ in
                throw APIError(status: 409, message: "Not revoked", fields: ["code": "not_revoked"])
            }

            let model = PublishedPagesModel(deps: .init(
                api: { hub.client },
                appURL: { UIFixture.appURL },
                group: { "" },
                onConfigResolved: { _, _ in }
            ))
            await model.load()
            let target = try #require(model.artifacts.first)
            let outcome = await model.permanentDelete(target)
            #expect(outcome == .conflictRefreshed(.notRevoked, WebPublishingText.permanentDeleteNotRevokedMessage))
            #expect(listCalls == 2)
            #expect(model.bannerError == WebPublishingText.permanentDeleteNotRevokedMessage)
            #expect(model.artifacts.first?.effectiveStatus == .active)
        }

        // 3. 404 not_found (already deleted on another device) -> removes row, refreshes, shows clear 404 message.
        do {
            let hub = FakeHub()
            var listCalls = 0
            hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
            hub.on("GET", "/api/v1/artifacts") { _ in
                listCalls += 1
                if listCalls == 1 {
                    return Data(#"{"artifacts":[\#(UIFixture.activeArtifactJSON),\#(UIFixture.revokedArtifactJSON)],"globally_paused":false}"#.utf8)
                }
                return Data(#"{"artifacts":[\#(UIFixture.activeArtifactJSON)],"globally_paused":false}"#.utf8)
            }
            hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
            hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { _ in
                throw APIError(status: 404, message: "Not found", fields: ["code": "not_found"])
            }

            let model = PublishedPagesModel(deps: .init(
                api: { hub.client },
                appURL: { UIFixture.appURL },
                group: { "" },
                onConfigResolved: { _, _ in }
            ))
            await model.load()
            let gone = try #require(model.artifacts.first { $0.id == .init("art_2") })
            let outcome = await model.permanentDelete(gone)
            #expect(outcome == .notFoundRefreshed(WebPublishingText.permanentDeleteNotFoundMessage))
            #expect(listCalls == 2)
            #expect(model.artifacts.map(\.id) == [.init("art_1")])
            #expect(model.bannerError == WebPublishingText.permanentDeleteNotFoundMessage)
        }

        // 4. Plain 404 without code on an older Hub that still lists the artifact -> keeps row and explains hub needs update.
        do {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
            hub.on("GET", "/api/v1/artifacts", json: #"{"artifacts":[\#(UIFixture.revokedArtifactJSON)],"globally_paused":false}"#)
            hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
            hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { _ in
                throw APIError(status: 404, message: "404 page not found")
            }

            let model = PublishedPagesModel(deps: .init(
                api: { hub.client },
                appURL: { UIFixture.appURL },
                group: { "" },
                onConfigResolved: { _, _ in }
            ))
            await model.load()
            let target = try #require(model.artifacts.first)
            let outcome = await model.permanentDelete(target)
            #expect(outcome == .notFoundRefreshed(WebPublishingText.permanentDeleteUnsupportedOnHubMessage))
            #expect(model.artifacts.map(\.id) == [.init("art_2")])
            #expect(model.bannerError == WebPublishingText.permanentDeleteUnsupportedOnHubMessage)
        }

        // 5. 403 human_owner_required -> does not remove row, surfaces row error.
        do {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
            hub.on("GET", "/api/v1/artifacts", json: #"{"artifacts":[\#(UIFixture.revokedArtifactJSON)],"globally_paused":false}"#)
            hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
            hub.on("POST", "/api/v1/artifacts/art_2/permanent-delete") { _ in
                throw APIError(status: 403, message: "Interactive owner credential required", fields: ["code": "human_owner_required"])
            }

            let model = PublishedPagesModel(deps: .init(
                api: { hub.client },
                appURL: { UIFixture.appURL },
                group: { "" },
                onConfigResolved: { _, _ in }
            ))
            await model.load()
            let target = try #require(model.artifacts.first)
            let outcome = await model.permanentDelete(target)
            #expect(outcome == .failed("Interactive owner credential required"))
            #expect(model.artifacts.map(\.id) == [.init("art_2")])
            #expect(model.errorByArtifact[.init("art_2")] == "Interactive owner credential required")
        }
    }

    @Test func availabilityGatesSettingsEntriesAndDropsStaleResponses() async throws {
        defer { WebPublishingAvailability.shared.reset() }

        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
        let app = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "web-pub-settings-" + UUID().uuidString))
        app.linkHooksForTests = (transport: try #require(hub.client.transport), socket: { SyncSocket() })
        app.connectOnly(ServerConfig(url: hub.url, token: "synthetic"))

        let entry = try #require(SettingsCatalog.entries.first { $0.id == "published-pages" })
        // Hidden before capability discovery confirms enablement
        WebPublishingAvailability.shared.reset()
        #expect(!entry.shows(in: app))

        // Visible once Hub reports enabled: true
        await WebPublishingAvailability.shared.refresh(api: hub.client, group: "").value
        #expect(WebPublishingAvailability.shared.isEnabled)
        #expect(entry.shows(in: app))
        #expect(SettingsCatalog.rows(.advanced, in: .hub, app).contains { $0.id == "published-pages" })
        #if os(iOS)
        #expect(SettingsV2Registry.entries(in: .devices, for: app).contains { $0.id == "published-pages" })
        #endif

        // Hidden again when switching to an older Hub returning 404
        let olderHub = FakeHub()
        olderHub.on("GET", "/api/v1/artifacts/config") { _ in throw APIError(status: 404, message: "Not Found") }
        await WebPublishingAvailability.shared.refresh(api: olderHub.client, group: "older").value
        #expect(!WebPublishingAvailability.shared.isEnabled)
        #expect(!entry.shows(in: app))

        // Stale response from hub A cannot overwrite hub B's state
        let probe = WebPublishingAvailability()
        let gate = ReadGate()
        let slowHub = FakeHub()
        slowHub.onAsync("GET", "/api/v1/artifacts/config") { _ in await gate.hold() }
        let fastDisabledHub = FakeHub()
        fastDisabledHub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: false, origin: ""))

        let slowTask = probe.refresh(api: slowHub.client, group: "hub-a")
        await gate.arrival()
        await probe.refresh(api: fastDisabledHub.client, group: "hub-b").value
        #expect(probe.state == .disabled)
        gate.release(Data(UIFixture.configJSON(enabled: true, origin: "https://pages.example.com").utf8))
        await slowTask.value
        #expect(probe.state == .disabled)
    }

    @Test func confirmationCardDecodesAgentOriginAndPreservesAcrossReload() async throws {
        let agentInteraction = makeWebPublishInteraction(
            previewURL: UIFixture.previewURL,
            group: "work",
            sourceKind: "agent_session",
            sourceMachineID: "machine-1",
            sourceMachineName: "Studio Mac",
            sourceSessionID: "sess-99",
            sourceSessionTitle: "Landing page polish",
            sourceTodoID: "todo-5",
            sourceTodoTitle: "Ship launch microsite"
        )
        let payload = try #require(agentInteraction.webPublishPayload)
        #expect(payload.sourceKind == .agentSession)
        #expect(payload.sourceMachineID == "machine-1")
        #expect(payload.sourceMachineName == "Studio Mac")
        #expect(payload.sourceSessionID == "sess-99")
        #expect(payload.sourceSessionTitle == "Landing page polish")
        #expect(payload.sourceTodoID == "todo-5")
        #expect(payload.sourceTodoTitle == "Ship launch microsite")
        #expect(payload.origin.isAgentSession)
        #expect(payload.origin.agentSessionKey(group: agentInteraction.group) == SessionKey(group: "work", machineID: "machine-1", sessionID: "sess-99"))

        // Reloading after 409 draft_changed keeps Agent origin metadata intact.
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts/draft_1/publish") { _ in
            throw APIError(status: 409, message: "Draft changed", fields: ["code": "draft_changed"])
        }
        hub.on("GET", "/api/v1/artifact-drafts/draft_1", json: UIFixture.reloadedAgentDraftPreview)

        let model = WebPublishConfirmModel(
            payload: payload,
            config: try decodeConfig(),
            deps: .init(api: { hub.client }, appURL: { UIFixture.appURL })
        )
        #expect(await model.publish() == nil)
        #expect(model.draftChangedNotice)
        #expect(model.payload.revision == 9)
        #expect(model.payload.origin.isAgentSession)
        #expect(model.payload.sourceSessionTitle == "Landing page polish v2")
        #expect(model.payload.sourceMachineName == "Studio Mac")
        #expect(model.payload.origin.agentSessionKey(group: "work") == SessionKey(group: "work", machineID: "machine-1", sessionID: "sess-99"))

        // Assistant-originated confirmation cards hide Agent provenance.
        let assistantInteraction = makeWebPublishInteraction(previewURL: UIFixture.previewURL, sourceKind: "assistant_tool")
        let assistantPayload = try #require(assistantInteraction.webPublishPayload)
        #expect(!assistantPayload.origin.isAgentSession)
        #expect(WebPublishingText.originLine(for: assistantPayload.origin, context: .draft) == nil)
        #expect(WebPublishingText.originTaskLine(for: assistantPayload.origin) == nil)
    }

    @Test func originDisplayLogicFormatsAgentProvenanceAndHidesNonAgent() {
        let full = WebPublishing.Origin(
            sourceKind: .agentSession,
            machineID: "m1",
            machineName: "Studio Mac",
            sessionID: "s1",
            sessionTitle: "Landing page polish",
            todoID: "t1",
            todoTitle: "Ship launch microsite"
        )
        let draftFull = WebPublishingText.originLine(for: full, context: .draft)
        let publishedFull = WebPublishingText.originLine(for: full, context: .published)
        #expect(draftFull != nil)
        #expect(publishedFull != nil)
        #expect(draftFull != publishedFull)
        #expect(draftFull?.contains("Landing page polish") == true)
        #expect(draftFull?.contains("Studio Mac") == true)
        #expect(publishedFull?.contains("Landing page polish") == true)
        #expect(publishedFull?.contains("Studio Mac") == true)
        #expect(WebPublishingText.originTaskLine(for: full)?.contains("Ship launch microsite") == true)

        let titleOnly = WebPublishing.Origin(
            sourceKind: .agentSession,
            machineID: "m1",
            machineName: "   ",
            sessionID: "s1",
            sessionTitle: "Landing page polish",
            todoID: nil,
            todoTitle: "  "
        )
        let draftTitleOnly = WebPublishingText.originLine(for: titleOnly, context: .draft)
        let publishedTitleOnly = WebPublishingText.originLine(for: titleOnly, context: .published)
        #expect(draftTitleOnly?.contains("Landing page polish") == true)
        #expect(publishedTitleOnly?.contains("Landing page polish") == true)
        #expect(draftTitleOnly != draftFull)
        #expect(WebPublishingText.originTaskLine(for: titleOnly) == nil)

        let machineOnly = WebPublishing.Origin(
            sourceKind: .agentSession,
            machineID: "m1",
            machineName: "Studio Mac",
            sessionID: "s1",
            sessionTitle: "",
            todoID: nil,
            todoTitle: nil
        )
        #expect(WebPublishingText.originLine(for: machineOnly, context: .draft)?.contains("Studio Mac") == true)
        #expect(WebPublishingText.originLine(for: machineOnly, context: .published)?.contains("Studio Mac") == true)

        let generic = WebPublishing.Origin(
            sourceKind: .agentSession,
            machineID: nil,
            machineName: nil,
            sessionID: nil,
            sessionTitle: nil,
            todoID: nil,
            todoTitle: nil
        )
        let draftGeneric = WebPublishingText.originLine(for: generic, context: .draft)
        let publishedGeneric = WebPublishingText.originLine(for: generic, context: .published)
        #expect(draftGeneric != nil && !draftGeneric!.isEmpty)
        #expect(publishedGeneric != nil && !publishedGeneric!.isEmpty)
        #expect(draftGeneric != publishedGeneric)
        #expect(generic.agentSessionKey() == nil)

        // Assistant, owner upload, unknown, and nil origins never render an Agent provenance row.
        for kind in [WebPublishing.SourceKind.assistantTool, .ownerUpload, .unknown, nil] {
            let nonAgent = WebPublishing.Origin(
                sourceKind: kind,
                machineID: "m1",
                machineName: "Studio Mac",
                sessionID: "s1",
                sessionTitle: "Assistant chat",
                todoID: "t1",
                todoTitle: "Task"
            )
            #expect(!nonAgent.isAgentSession)
            #expect(WebPublishingText.originLine(for: nonAgent, context: .draft) == nil)
            #expect(WebPublishingText.originLine(for: nonAgent, context: .published) == nil)
            #expect(WebPublishingText.originTaskLine(for: nonAgent) == nil)
            #expect(nonAgent.agentSessionKey() == nil)
        }

        // Auto-update opt-in copy and version kind labels distinguish Agent sessions from Assistant conversations.
        let assistantOrigin = WebPublishing.Origin(
            sourceKind: .assistantTool,
            machineID: nil,
            machineName: nil,
            sessionID: nil,
            sessionTitle: nil,
            todoID: nil,
            todoTitle: nil
        )
        #expect(WebPublishingText.autoUpdateOptInTitle(for: full) != WebPublishingText.autoUpdateOptInTitle(for: assistantOrigin))
        #expect(WebPublishingText.autoUpdateOptInHint(for: full) != WebPublishingText.autoUpdateOptInHint(for: assistantOrigin))
        #expect(WebPublishingText.versionKindLabel(.agentConfirmed) != WebPublishingText.versionKindLabel(.owner))
        #expect(WebPublishingText.versionKindLabel(.agentAuto) != WebPublishingText.versionKindLabel(.assistantAuto))
    }

    @Test func publishedPagesSearchMatchesAgentSessionTitleComputerAndTask() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
        hub.on("GET", "/api/v1/artifacts", json: """
        {"artifacts":[\(UIFixture.agentArtifactJSON),\(UIFixture.activeArtifactJSON)],"globally_paused":false}
        """)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[\#(UIFixture.agentPendingDraftJSON)]}"#)

        let model = PublishedPagesModel(deps: .init(
            api: { hub.client },
            appURL: { UIFixture.appURL },
            group: { "" },
            onConfigResolved: { _, _ in }
        ))
        await model.load()
        #expect(model.artifacts.count == 2)
        #expect(model.pendingDrafts.first?.origin.isAgentSession == true)

        model.searchQuery = "Landing page polish"
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_agent")])

        model.searchQuery = "Studio Mac"
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_agent")])

        model.searchQuery = "Ship launch microsite"
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_agent")])

        model.searchQuery = "Travel"
        #expect(model.filteredArtifacts.map(\.id) == [.init("art_1")])
    }

    private func decodeConfig(enabled: Bool = true, origin: String = "https://pages.example.com") throws -> WebPublishing.Config {
        try JSON.decoder.decode(WebPublishing.Config.self, from: Data(UIFixture.configJSON(enabled: enabled, origin: origin).utf8))
    }

    private func makeWebPublishInteraction(
        previewURL: String,
        group: String = "",
        targetArtifactID: String? = nil,
        warnings: [JSONValue] = [],
        fallbackReason: String? = nil,
        sourceKind: String? = nil,
        sourceMachineID: String? = nil,
        sourceMachineName: String? = nil,
        sourceSessionID: String? = nil,
        sourceSessionTitle: String? = nil,
        sourceTodoID: String? = nil,
        sourceTodoTitle: String? = nil
    ) -> Interaction {
        var input: [String: JSONValue] = [
            "draft_id": .string("draft_1"),
            "revision": .number(7),
            "content_sha256": .string("sha-v1"),
            "preview_url": .string(previewURL),
            "title": .string("Trip itinerary"),
            "summary": .string("Interactive guide"),
            "network_level": .string("open"),
            "allow_downloads": .bool(true),
            "suggested_expiry_days": .number(30),
            "allow_auto_update_opt_in": .bool(true),
            "file_count": .number(3),
            "total_bytes": .number(2048),
            "warnings": .array(warnings),
        ]
        if let targetArtifactID { input["target_artifact_id"] = .string(targetArtifactID) }
        if let fallbackReason { input["fallback_reason"] = .string(fallbackReason) }
        if let sourceKind { input["source_kind"] = .string(sourceKind) }
        if let sourceMachineID { input["source_machine_id"] = .string(sourceMachineID) }
        if let sourceMachineName { input["source_machine_name"] = .string(sourceMachineName) }
        if let sourceSessionID { input["source_session_id"] = .string(sourceSessionID) }
        if let sourceSessionTitle { input["source_session_title"] = .string(sourceSessionTitle) }
        if let sourceTodoID { input["source_todo_id"] = .string(sourceTodoID) }
        if let sourceTodoTitle { input["source_todo_title"] = .string(sourceTodoTitle) }
        var interaction = Interaction(
            id: "ix-web-pub",
            machineID: sourceMachineID ?? "hub",
            sessionID: sourceSessionID ?? "conv-1",
            kind: .question,
            toolName: WebPublishing.toolName,
            toolInput: .object(input)
        )
        interaction.group = group
        return interaction
    }

    // MARK: Page sign-in and page data (#26631)

    private func storageModel(_ hub: FakeHub, artifacts: [String], cleared: (() -> Void)? = nil) -> PublishedPagesModel {
        hub.on("GET", "/api/v1/artifacts/config", json: UIFixture.configJSON(enabled: true, origin: "https://pages.example.com"))
        hub.on("GET", "/api/v1/artifacts", json: #"{"artifacts":[\#(artifacts.joined(separator: ","))],"globally_paused":false}"#)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
        return PublishedPagesModel(deps: .init(
            api: { hub.client },
            appURL: { UIFixture.appURL },
            group: { "" },
            onConfigResolved: { _, _ in },
            clearLiveWebData: { cleared?() }
        ))
    }

    private static let ownerSessionJSON = #"{"public_url":"https://pages.example.com/s/live_1/","claim_url":"https://pages.example.com/s/live_1/__persona/claim?c=one_time","claim_expires_at":"2026-12-09T09:01:00Z"}"#

    @Test func openingALivePageSignsInAsTheOwnerAndSharesOnlyThePublicLink() async throws {
        let hub = FakeHub()
        let model = storageModel(hub, artifacts: [StateFixture.artifact(keys: 2, bytes: 90, locked: false),
                                                 UIFixture.activeArtifactJSON.replacingOccurrences(of: "\"art_1\"", with: "\"art_older\"")])
        hub.on("POST", "/api/v1/artifacts/owner-session", json: Self.ownerSessionJSON)
        await model.load()
        #expect(model.supportsPageStorage)
        let page = try #require(model.artifacts.first { $0.id == .init("art_1") && $0.supportsPageStorage })

        let target = try #require(await model.liveTarget(for: page))
        #expect(target.isLivePage)
        // It opens through the one-time claim link, which signs the in-app store in as the owner...
        #expect(target.initialURL.absoluteString == "https://pages.example.com/s/live_1/__persona/claim?c=one_time")
        #expect(target.claimURL == target.initialURL)
        // ...and shares, copies and reloads only the public link, which carries no code.
        #expect(target.publicURL.absoluteString == "https://pages.example.com/s/live_1/")
        #expect(target.shareURL == target.publicURL)
        #expect(target.shareURL?.absoluteString.contains("__persona") == false && target.shareURL?.query() == nil)
        // Live pages keep sign-in and browser data in the persistent store; previews never do.
        #expect(target.dataStore == .live)
        #expect(target.ownerSignIn != nil)
        let preview = WebPublishingPreviewTarget.preview(title: "Draft", url: URL(string: UIFixture.previewURL)!)
        #expect(preview.dataStore == .ephemeral && preview.shareURL == nil && preview.claimURL == nil && preview.ownerSignIn == nil)
        let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(hub.sent("POST", "/api/v1/artifacts/owner-session").last?.body))
        #expect(body == ["artifact_id": .string("art_1")])

        // Safari gets a fresh claim link every time (a claim works once).
        #expect(try #require(await model.ownerSafariURL(for: page)).absoluteString.contains("__persona/claim?c="))
        #expect(hub.sent("POST", "/api/v1/artifacts/owner-session").count == 2)

        // The page's own sign-in, caught in the view, asks for its return path.
        let signIn = try #require(target.ownerSignIn)
        #expect(await signIn("/s/live_1/day-2")?.claimURL.absoluteString.contains("__persona/claim") == true)
        let again = try JSON.decoder.decode([String: JSONValue].self, from: try #require(hub.sent("POST", "/api/v1/artifacts/owner-session").last?.body))
        #expect(again == ["return_to": .string("/s/live_1/day-2")])

        // A claim link off the publishing origin is refused, and nothing opens.
        hub.on("POST", "/api/v1/artifacts/owner-session", json: Self.ownerSessionJSON.replacingOccurrences(of: "https://pages.example.com/s/live_1/__persona", with: "https://app.example.com/s/live_1/__persona"))
        #expect(await model.liveTarget(for: page) == nil)
        #expect(model.errorByArtifact[page.id] != nil)

        // A hub without page sign-in opens the public link as before, without asking for a session.
        let sessions = hub.sent("POST", "/api/v1/artifacts/owner-session").count
        let older = try #require(model.artifacts.first { !$0.supportsPageStorage })
        let plain = try #require(await model.liveTarget(for: older))
        #expect(plain.claimURL == nil && plain.ownerSignIn == nil && plain.dataStore == .live)
        #expect(plain.publicURL.absoluteString == "https://pages.example.com/s/live_token/")
        #expect(hub.sent("POST", "/api/v1/artifacts/owner-session").count == sessions)
    }

    @Test func publishedConfirmationCardOpensThePageAsItsOwner() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts/draft_1/publish", json: #"{"artifact":\#(StateFixture.artifact(keys: 0, bytes: 0, locked: false))}"#)
        hub.on("POST", "/api/v1/artifacts/owner-session", json: Self.ownerSessionJSON)
        let payload = try #require(makeWebPublishInteraction(previewURL: UIFixture.previewURL).webPublishPayload)
        let model = WebPublishConfirmModel(payload: payload, config: try decodeConfig(),
                                           deps: .init(api: { hub.client }, appURL: { UIFixture.appURL }))
        _ = try #require(await model.publish())
        let publicURL = try #require(model.validatedPublishedURL)
        let target = await model.liveTarget(publicURL: publicURL)
        #expect(target.claimURL?.absoluteString == "https://pages.example.com/s/live_1/__persona/claim?c=one_time")
        #expect(target.shareURL == publicURL && target.dataStore == .live && target.ownerSignIn != nil)
    }

    @Test func liveStoreIsPersistentWithOneFixedIdentityAndSignOutClearsIt() async throws {
        let store = PublishingWebDataStore.live.make()
        #expect(store.isPersistent)
        #expect(store.identifier == WebPublishing.liveWebDataStoreID)
        #expect(PublishingWebDataStore.live.make().identifier == store.identifier)
        #expect(!PublishingWebDataStore.ephemeral.make().isPersistent)

        let cookie = try #require(HTTPCookie(properties: [.name: "persona_owner_dev", .value: "sid", .domain: "pages.example.invalid", .path: "/"]))
        await store.httpCookieStore.setCookie(cookie)
        #expect(await store.httpCookieStore.allCookies().contains { $0.domain == "pages.example.invalid" })
        await PublishingWebDataStore.clearLive()
        #expect(await PublishingWebDataStore.live.make().httpCookieStore.allCookies().isEmpty)
    }

    @Test func signOutOfAllPagesEndsEverySessionThenClearsTheInAppStore() async throws {
        let hub = FakeHub()
        var cleared = 0
        let model = storageModel(hub, artifacts: [StateFixture.artifact(keys: 0, bytes: 0, locked: false)]) { cleared += 1 }
        await model.load()
        hub.on("POST", "/api/v1/artifacts/owner-sessions/revoke-all", json: #"{"revoked":2}"#)
        #expect(await model.signOutOfAllPages())
        #expect(hub.sent("POST", "/api/v1/artifacts/owner-sessions/revoke-all").count == 1)
        #expect(cleared == 1 && !model.isSigningOutAll)

        // When the hub cannot end the sessions, the in-app store is kept and the failure shown.
        hub.on("POST", "/api/v1/artifacts/owner-sessions/revoke-all") { _ in throw APIError(status: 503, message: "Unavailable") }
        #expect(!(await model.signOutOfAllPages()))
        #expect(cleared == 1)
        #expect(model.bannerError == "Unavailable")
    }

    @Test func pageDataPanelLoadsSearchesPagesAndShowsWhoChangedEachItem() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/art_1/state") { req in
            switch (req.query["scope"], req.query["prefix"], req.query["cursor"]) {
            case ("mine"?, nil, nil): Data(StateFixture.page(keys: ["progress:1", "todos"], next: "dG9kb3M").utf8)
            case ("mine"?, nil, "dG9kb3M"?): Data(StateFixture.page(keys: ["zz"]).utf8)
            case ("public-read"?, "prog"?, nil): Data(StateFixture.page(keys: ["progress:2"], locked: true).utf8)
            default: Data(StateFixture.page(keys: []).utf8)
            }
        }
        let artifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(StateFixture.artifact(keys: 5, bytes: 300, locked: false).utf8))
        let model = ArtifactStateModel(artifact: artifact, deps: .init(api: { hub.client }))
        await model.load()
        #expect(model.loadState == .ready)
        #expect(model.items.map(\.key) == ["progress:1", "todos"])
        #expect(WebPublishingText.stateWriterLabel(model.items[0].updatedBy) == String(localized: "Changed by the assistant [Web Publishing]"))
        #expect(WebPublishingText.stateWriterLabel(model.items[1].updatedBy) == String(localized: "Changed by the page [Web Publishing]"))
        #expect(WebPublishingText.stateWriterLabel(.ownerApp) == String(localized: "Changed by you in Persona [Web Publishing]"))
        #expect(model.scopeKeyCount == 4)
        #expect(abs(model.pageFraction - 300.0 / 10_485_760) < 1e-12)
        #expect(abs(model.ownerFraction - 4096.0 / 104_857_600) < 1e-12)

        await model.loadMore()
        #expect(model.items.map(\.key) == ["progress:1", "todos", "zz"])
        #expect(model.nextCursor == nil)

        model.scope = .publicRead
        model.prefix = " prog "
        await model.load()
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "public-read", "prefix": "prog", "limit": "50"])
        #expect(model.items.map(\.key) == ["progress:2"])
        #expect(model.locked)

        // A start no key can have asks nothing and shows nothing.
        let asked = hub.sent("GET", "/api/v1/artifacts/art_1/state").count
        model.prefix = "a b"
        await model.load()
        #expect(!model.prefixIsValid && model.items.isEmpty)
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").count == asked)
    }

    @Test func pageDataPanelDeletesClearsLocksAndExports() async throws {
        let hub = FakeHub()
        var listed = ["progress:1", "todos"]
        hub.on("GET", "/api/v1/artifacts/art_1/state") { _ in Data(StateFixture.page(keys: listed).utf8) }
        hub.on("GET", "/api/v1/artifacts/art_1/state/item", json: StateFixture.itemResponse)
        hub.on("DELETE", "/api/v1/artifacts/art_1/state/item", json: #"{"deleted":true}"#)
        hub.on("DELETE", "/api/v1/artifacts/art_1/state") { _ in
            listed = []
            return Data(#"{"deleted":2}"#.utf8)
        }
        hub.on("GET", "/api/v1/artifacts/art_1/state/export", json: #"{"format":"persona.artifact.state.v1","title":"Trip checklist","scopes":{"mine":{}}}"#)
        let artifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(StateFixture.artifact(keys: 2, bytes: 30, locked: false, revision: 9).utf8))
        var updated: [WebPublishing.Artifact] = []
        let model = ArtifactStateModel(artifact: artifact, deps: .init(api: { hub.client }, onArtifactUpdated: { updated.append($0) }))
        await model.load()

        // A value as the page wrote it.
        guard case .success(let value) = await model.value(of: model.items[1]) else { Issue.record("no value"); return }
        #expect(value.json.hasPrefix("{\n  \"zeta\": 1,"))

        // Delete one item at the revision shown.
        let first = model.items[0]
        #expect(await model.delete(first))
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state/item").last?.headers["If-Match"] == "\"1\"")
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state/item").last?.query == ["scope": "mine", "key": "progress:1"])
        #expect(!model.items.contains { $0.key == "progress:1" })

        // Changed meanwhile: nothing is deleted, the list is read again and the reason shown.
        hub.on("DELETE", "/api/v1/artifacts/art_1/state/item") { _ in
            throw APIError(status: 409, message: "Changed", fields: ["code": "revision_conflict"])
        }
        #expect(!(await model.delete(model.items[0])))
        #expect(model.errorMessage == String(localized: "This item changed since it was shown. Check its new value and try again. [Web Publishing]"))

        // Clear the scope shown.
        #expect(await model.clear() == 2)
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "mine"])
        #expect(model.items.isEmpty)

        // The read-only lock, tried again at the page's new revision when it changed meanwhile.
        var patches = 0
        hub.on("PATCH", "/api/v1/artifacts/art_1") { req in
            patches += 1
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            if body["expected_revision"] == .number(9) {
                throw APIError(status: 409, message: "Changed", fields: ["code": "revision_conflict"])
            }
            #expect(body == ["expected_revision": .number(12), "owner_state_locked": .bool(true)])
            return Data(#"{"artifact":\#(StateFixture.artifact(keys: 0, bytes: 0, locked: true, revision: 13))}"#.utf8)
        }
        hub.on("GET", "/api/v1/artifacts/art_1", json: #"{"artifact":\#(StateFixture.artifact(keys: 0, bytes: 0, locked: false, revision: 12))}"#)
        await model.setLocked(true)
        #expect(patches == 2)
        #expect(model.locked && model.errorMessage == nil)
        #expect(updated.map(\.revision) == [13])

        // Export to a file the share sheet hands on.
        let file = try #require(await model.export())
        #expect(file.lastPathComponent == "page-data-art_1.json")
        #expect(try String(contentsOf: file, encoding: .utf8).contains("persona.artifact.state.v1"))
        try? FileManager.default.removeItem(at: file.deletingLastPathComponent())
    }

    @Test func pageDataPanelOffersVisitorsEntriesOnlyWhereThePageTakesOrHoldsThem() async throws {
        func model(guestAppend: Bool?, guestKeys: Int) async throws -> ArtifactStateModel {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/artifacts/art_1/state", json: guestKeys > 0
                   ? StateFixture.guestPage(entries: [], guestKeys: guestKeys)
                   : StateFixture.page(keys: ["todos"]))
            let artifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(
                StateFixture.artifact(keys: 5, bytes: 300, locked: false, guestAppend: guestAppend).utf8))
            let model = ArtifactStateModel(artifact: artifact, deps: .init(api: { hub.client }))
            await model.load()
            return model
        }
        // A page that neither takes nor holds visitors' entries (or a hub without them) keeps its two scopes.
        for plain in [try await model(guestAppend: nil, guestKeys: 0), try await model(guestAppend: false, guestKeys: 0)] {
            #expect(!plain.showsGuestEntries && plain.scopes == [.mine, .publicRead])
        }
        // Taking entries, or holding some after it stopped: three scopes.
        let open = try await model(guestAppend: true, guestKeys: 0)
        #expect(open.takesGuestEntries && open.showsGuestEntries && open.scopes == [.mine, .publicRead, .guestAppend])
        let closed = try await model(guestAppend: false, guestKeys: 2)
        #expect(!closed.takesGuestEntries && closed.showsGuestEntries && closed.scopes == WebPublishing.StateScope.allCases)
        #expect(WebPublishingText.stateScopeHint(.guestAppend, takesGuestEntries: false)
                != WebPublishingText.stateScopeHint(.guestAppend, takesGuestEntries: true))
    }

    @Test func pageDataPanelListsDeletesAndClearsVisitorsEntries() async throws {
        let hub = FakeHub()
        var guestEntries = StateFixture.guestItems
        hub.on("GET", "/api/v1/artifacts/art_1/state") { req in
            switch (req.query["scope"], req.query["cursor"]) {
            case ("guest-append"?, nil):
                Data(StateFixture.guestPage(entries: guestEntries, next: guestEntries.count == 3 ? "dm90ZXM" : nil,
                                            guestKeys: guestEntries.count).utf8)
            case ("guest-append"?, "dm90ZXM"?):
                Data(StateFixture.guestPage(entries: [], guestKeys: guestEntries.count).utf8)
            default:
                Data(StateFixture.guestPage(entries: [], guestKeys: guestEntries.count).utf8)
            }
        }
        hub.on("DELETE", "/api/v1/artifacts/art_1/state/item") { _ in
            guestEntries.removeFirst()
            return Data(#"{"deleted":true}"#.utf8)
        }
        hub.on("DELETE", "/api/v1/artifacts/art_1/state") { _ in
            let n = guestEntries.count
            guestEntries = []
            return Data(#"{"deleted":\#(n)}"#.utf8)
        }
        let artifact = try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(
            StateFixture.artifact(keys: 8, bytes: 478, locked: false, guestAppend: true).utf8))
        let model = ArtifactStateModel(artifact: artifact, deps: .init(api: { hub.client }))
        await model.load()
        // This Page counts every scope, visitors' entries included.
        #expect(model.usage?.bytes == 478 && model.usage?.keys == 8)
        #expect(abs(model.pageFraction - 478.0 / 10_485_760) < 1e-12)
        let breakdown = WebPublishingText.stateUsageBreakdown(try #require(model.usage))
        #expect(breakdown.contains(WebPublishingText.formattedQuotaBytes(178)) && breakdown.contains(WebPublishingText.formattedQuotaBytes(200)))
        // The other scopes are listed without values, as before.
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query["include_values"] == nil)

        model.scope = .guestAppend
        await model.load()
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query
                == ["scope": "guest-append", "limit": "50", "include_values": "1"])
        #expect(model.scopeKeyCount == 3)
        #expect(model.items.map(\.entryText) == [
            "text: Count me in <b>twice</b> [link](https://evil.example) · name: Ana",
            "Thanks for coming!",
            #"{"choice":"Saturday","extra":{"note":"x"}}"#,
        ])
        #expect(model.items.map(WebPublishingText.stateItemAuthorLabel) == [
            String(localized: "Added by a visitor [Web Publishing]"),
            String(localized: "Added by you [Web Publishing]"),
            String(localized: "Added by a visitor [Web Publishing]"),
        ])
        await model.loadMore()
        #expect(hub.sent("GET", "/api/v1/artifacts/art_1/state").last?.query
                == ["scope": "guest-append", "limit": "50", "cursor": "dm90ZXM", "include_values": "1"])

        // Delete one entry at the revision shown.
        #expect(await model.delete(model.items[0]))
        let delete = try #require(hub.sent("DELETE", "/api/v1/artifacts/art_1/state/item").last)
        #expect(delete.query == ["scope": "guest-append", "key": "thread-1/1765357200000-0a1b2c3d4e5f"])
        #expect(delete.headers["If-Match"] == "\"1\"")
        #expect(model.items.count == 2 && model.scopeKeyCount == 2)

        // Clear them all with the confirmation's words for this scope.
        #expect(WebPublishingText.stateClearTitle(.guestAppend) == String(localized: "Clear Entries… [Web Publishing]"))
        #expect(WebPublishingText.stateClearMessage(scope: .guestAppend, keys: 2).contains("2"))
        #expect(WebPublishingText.stateClearMessage(scope: .guestAppend, keys: 1)
                != WebPublishingText.stateClearMessage(scope: .guestAppend, keys: 2))
        #expect(await model.clear() == 2)
        #expect(hub.sent("DELETE", "/api/v1/artifacts/art_1/state").last?.query == ["scope": "guest-append"])
        #expect(model.items.isEmpty && model.scopeKeyCount == 0)
        // The scope stays offered while it is the one shown.
        #expect(model.showsGuestEntries)
    }

    @Test func permanentDeleteWarnsAboutSavedDataAndExportsItFirst() async throws {
        let hub = FakeHub()
        let model = storageModel(hub, artifacts: [StateFixture.artifact(keys: 3, bytes: 2048, locked: false, id: "art_2", status: "revoked")])
        hub.on("GET", "/api/v1/artifacts/art_2/state/export", json: #"{"format":"persona.artifact.state.v1","scopes":{}}"#)
        await model.load()
        let revoked = try #require(model.artifacts.first)
        #expect(revoked.canPermanentDelete && revoked.hasStoredData)
        let warning = WebPublishingText.permanentDeleteDataWarning(keys: 3, bytes: 2048)
        #expect(warning.contains("3") && warning.contains(WebPublishingText.formattedBytes(2048)))
        #expect(WebPublishingText.permanentDeleteDataWarning(keys: 1, bytes: 10) != WebPublishingText.permanentDeleteDataWarning(keys: 2, bytes: 10))

        let file = try #require(await model.exportData(of: revoked))
        #expect(hub.sent("GET", "/api/v1/artifacts/art_2/state/export").last?.query == ["scope": "all"])
        #expect(FileManager.default.fileExists(atPath: file.path))
        #expect(hub.sent("POST", "/api/v1/artifacts/art_2/permanent-delete").isEmpty)
        try? FileManager.default.removeItem(at: file.deletingLastPathComponent())
    }
}

private nonisolated enum UIFixture {
    static let appURL = URL(string: "https://app.example.com")!
    static let previewURL = "https://pages.example.com/p/fixture/"

    static func configJSON(enabled: Bool, origin: String) -> String {
        """
        {"enabled":\(enabled),"public_origin":"\(origin)","mode":"path","default_network":"standard",
        "default_allow_downloads":false,"default_expiry_days":7,"globally_paused":false,"limits":{
        "max_site_bytes":52428800,"max_file_bytes":10485760,"max_files_per_site":1000}}
        """
    }

    static let activeArtifactJSON = """
    {"artifact_id":"art_1","title":"Travel notes","summary":"Static site","status":"active","expired":false,
    "current_version":2,"revision":10,"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
    "content_sha256":"sha-live","total_bytes":1024,"file_count":2,"auto_update_enabled":true,"can_toggle_auto_update":true,
    "view_count":15,"url":"https://pages.example.com/s/live_token/","expires_at":"2027-01-07T08:00:00Z",
    "created_at":"2026-12-06T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static let revokedArtifactJSON = """
    {"artifact_id":"art_2","title":"Old report","status":"revoked","expired":false,"current_version":1,"revision":3,
    "network_level":"offline","allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-old",
    "total_bytes":512,"file_count":1,"auto_update_enabled":false,"can_toggle_auto_update":false,"view_count":0,
    "revoked_by_kind":"owner","revoked_at":"2026-12-07T08:00:00Z",
    "created_at":"2026-12-05T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static let expiredArtifactJSON = """
    {"artifact_id":"art_3","title":"Expired guide","status":"active","expired":true,"current_version":1,"revision":5,
    "network_level":"standard","allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-expired",
    "total_bytes":768,"file_count":1,"auto_update_enabled":false,"can_toggle_auto_update":false,"view_count":4,
    "expires_at":"2026-12-01T08:00:00Z",
    "created_at":"2026-11-24T08:00:00Z","updated_at":"2026-12-01T08:00:00Z"}
    """

    static let republishedArt2JSON = """
    {"artifact_id":"art_2","title":"Old report","status":"active","expired":false,"current_version":1,"revision":4,
    "network_level":"offline","allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-old",
    "total_bytes":512,"file_count":1,"auto_update_enabled":false,"can_toggle_auto_update":false,"view_count":0,
    "url":"https://pages.example.com/s/republished_token/","expires_at":"2026-12-14T08:00:00Z",
    "created_at":"2026-12-05T08:00:00Z","updated_at":"2026-12-07T09:00:00Z"}
    """

    static let targetingRevokedDraftJSON = """
    {"draft_id":"draft_for_art_2","source_kind":"assistant_tool","target_artifact_id":"art_2",
    "allow_auto_update_opt_in":false,"status":"pending","title":"Old report v2","network_level":"offline",
    "allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-draft-art-2","total_bytes":512,
    "file_count":1,"warnings":[],"suggested_expiry_days":7,"revision":1,
    "expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static func artifactResponse(
        revision: Int64 = 10,
        version: Int = 2,
        autoUpdate: Bool = true,
        url: String = "https://pages.example.com/s/live_token/"
    ) -> String {
        """
        {"artifact":{"artifact_id":"art_1","title":"Travel notes","summary":"Static site","status":"active","expired":false,
        "current_version":\(version),"revision":\(revision),"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
        "content_sha256":"sha-live","total_bytes":1024,"file_count":2,"auto_update_enabled":\(autoUpdate),"can_toggle_auto_update":true,
        "view_count":15,"url":"\(url)","expires_at":"2027-01-07T08:00:00Z",
        "created_at":"2026-12-06T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}}
        """
    }

    static let pendingDraftJSON = """
    {"draft_id":"draft_pending","source_kind":"assistant_tool","allow_auto_update_opt_in":true,"status":"pending",
    "title":"Pending demo","network_level":"standard","allow_downloads":false,"entry_path":"index.html",
    "content_sha256":"sha-pending","total_bytes":256,"file_count":1,"warnings":[],"suggested_expiry_days":7,
    "revision":1,"expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static let reloadedDraftPreview = """
    {"draft":{"draft_id":"draft_1","source_kind":"assistant_tool","allow_auto_update_opt_in":false,"status":"pending",
    "title":"Trip itinerary (updated)","summary":"Updated guide","network_level":"standard","allow_downloads":false,
    "entry_path":"index.html","content_sha256":"sha-v2","total_bytes":4096,"file_count":4,"warnings":[],
    "suggested_expiry_days":7,"revision":8,"expires_at":"2026-12-14T08:00:00Z",
    "created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"},
    "preview_url":"https://pages.example.com/p/fixture_v2/"}
    """

    static let declinedDraftJSON = """
    {"draft_id":"draft_1","source_kind":"assistant_tool","allow_auto_update_opt_in":false,"status":"declined",
    "title":"Trip itinerary","network_level":"open","allow_downloads":true,"entry_path":"index.html",
    "content_sha256":"sha-v1","total_bytes":2048,"file_count":3,"warnings":[],"suggested_expiry_days":30,
    "revision":8,"expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static let versionsJSON = """
    {"versions":[
        {"version":2,"title":"Travel notes","network_level":"standard","allow_downloads":false,"content_sha256":"sha-2",
         "total_bytes":1024,"file_count":2,"by_kind":"assistant_auto","created_at":"2026-12-07T08:00:00Z"},
        {"version":1,"title":"Travel notes","network_level":"standard","allow_downloads":false,"content_sha256":"sha-1",
         "total_bytes":512,"file_count":1,"by_kind":"owner","note":"Initial release","created_at":"2026-12-06T08:00:00Z"}
    ]}
    """

    static let agentArtifactJSON = """
    {"artifact_id":"art_agent","title":"Launch status","summary":"Build metrics","status":"active","expired":false,
    "current_version":1,"revision":2,"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
    "content_sha256":"sha-agent","total_bytes":1536,"file_count":3,"source_kind":"agent_session",
    "source_machine_id":"machine-1","source_machine_name":"Studio Mac","source_session_id":"sess-99",
    "source_session_title":"Landing page polish","source_todo_id":"todo-5","source_todo_title":"Ship launch microsite",
    "auto_update_enabled":true,"auto_update_source_kind":"agent_session","auto_update_machine_id":"machine-1",
    "auto_update_conversation":"sess-99","can_toggle_auto_update":true,"view_count":9,
    "url":"https://pages.example.com/s/agent_token/","expires_at":"2027-01-07T08:00:00Z",
    "created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T09:00:00Z"}
    """

    static let agentPendingDraftJSON = """
    {"draft_id":"draft_agent","source_kind":"agent_session","source_conversation":"sess-99",
    "source_machine_id":"machine-1","source_machine_name":"Studio Mac","source_session_id":"sess-99",
    "source_session_title":"Landing page polish","source_todo_id":"todo-5","source_todo_title":"Ship launch microsite",
    "allow_auto_update_opt_in":true,"status":"pending","title":"Launch status draft","network_level":"standard",
    "allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-agent-draft","total_bytes":512,
    "file_count":2,"warnings":[],"suggested_expiry_days":7,"revision":1,
    "expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T08:00:00Z"}
    """

    static let reloadedAgentDraftPreview = """
    {"draft":{"draft_id":"draft_1","source_kind":"agent_session","source_conversation":"sess-99",
    "source_machine_id":"machine-1","source_machine_name":"Studio Mac","source_session_id":"sess-99",
    "source_session_title":"Landing page polish v2","source_todo_id":"todo-5","source_todo_title":"Ship launch microsite",
    "allow_auto_update_opt_in":true,"status":"pending","title":"Trip itinerary (updated)","summary":"Updated guide",
    "network_level":"standard","allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-v2",
    "total_bytes":4096,"file_count":4,"warnings":[],"suggested_expiry_days":7,"revision":9,
    "expires_at":"2026-12-14T08:00:00Z","created_at":"2026-12-07T08:00:00Z","updated_at":"2026-12-07T09:00:00Z"},
    "preview_url":"https://pages.example.com/p/fixture_v2/"}
    """
}

@MainActor
private final class ReadGate {
    private var response: CheckedContinuation<Data, Never>?
    private var awaitingArrival: CheckedContinuation<Void, Never>?

    func hold() async -> Data {
        await withCheckedContinuation { continuation in
            response = continuation
            awaitingArrival?.resume()
            awaitingArrival = nil
        }
    }

    func arrival() async {
        if response == nil { await withCheckedContinuation { awaitingArrival = $0 } }
    }

    func release(_ data: Data) {
        response?.resume(returning: data)
        response = nil
    }
}
