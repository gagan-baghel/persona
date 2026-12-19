import Foundation
import PersonaWire
import SwiftUI
import Testing
@testable import Persona

/// Published pages on the iPhone after #26812 (#26825): a new version of a live page (a file, a ZIP or pasted HTML at the
/// same link), an update that keeps the page's expiry unless the owner picks another and says what changes, a draft
/// kept across Back and discarded on close, Restore only on a live page, the card's short line in lists, a preview
/// failure that offers the browser, and a share preview without an empty Results block (#26757).
@MainActor
@Suite(.serialized)
struct WebPublishingUploadTests {
    // MARK: Wire

    @Test func keepCurrentIsMinusOneAndOnlyAnUpdateKeepsIt() throws {
        #expect(try JSON.decoder.decode(WebPublishing.Lifetime.self, from: Data("-1".utf8)) == .keepCurrent)
        #expect(try JSON.encoder.encode(WebPublishing.Lifetime.keepCurrent) == Data("-1".utf8))
        #expect(try JSON.decoder.decode(WebPublishing.Lifetime.self, from: Data("90".utf8)) == .unknown)

        #expect(WebPublishing.Lifetime.normalized(.keepCurrent, isUpdate: true) == .keepCurrent)
        #expect(WebPublishing.Lifetime.normalized(nil, isUpdate: true) == .keepCurrent)
        #expect(WebPublishing.Lifetime.normalized(.thirtyDays, isUpdate: true) == .thirtyDays)
        #expect(WebPublishing.Lifetime.normalized(.keepCurrent, isUpdate: false) == .sevenDays)
        #expect(WebPublishing.Lifetime.normalized(.unknown, isUpdate: false) == .sevenDays)
        #expect(WebPublishing.Lifetime.normalized(.longTerm, isUpdate: false) == .longTerm)

        #expect(WebPublishing.Lifetime.keepCurrent.publishedLifetime == nil)
        #expect(WebPublishing.Lifetime.oneDay.publishedLifetime == .oneDay)
        #expect(WebPublishing.Lifetime.updateChoices == [.keepCurrent, .oneDay, .sevenDays, .thirtyDays, .longTerm])
    }

    @Test func updateCardKeepsTheExpiryAndReadsTheCurrentOne() throws {
        let update = try #require(card(target: "art_1", suggested: -1, currentExpiresAt: "2027-01-07T08:00:00Z"))
        #expect(update.isUpdate)
        #expect(update.suggestedExpiryDays == .keepCurrent)
        #expect(update.normalizedLifetime == .keepCurrent)
        #expect(update.lifetimeChoices.first == .keepCurrent)
        #expect(update.currentExpiry == .on(try #require(JSON.parseDate("2027-01-07T08:00:00Z"))))

        // An older hub sends no suggestion for an update: it keeps the page's expiry too.
        let older = try #require(card(target: "art_1", suggested: nil))
        #expect(older.normalizedLifetime == .keepCurrent)
        #expect(older.currentExpiry == .unknown)

        let longTerm = try #require(card(target: "art_1", suggested: 7, longTerm: true))
        #expect(longTerm.suggestedExpiryDays == .sevenDays)
        #expect(longTerm.currentExpiry == .never)

        // A new page never keeps anything: -1 there is the old default.
        let newPage = try #require(card(target: nil, suggested: -1, currentExpiresAt: "2027-01-07T08:00:00Z"))
        #expect(!newPage.isUpdate)
        #expect(newPage.suggestedExpiryDays == .sevenDays)
        #expect(newPage.lifetimeChoices == WebPublishing.Lifetime.presets)
        #expect(newPage.currentExpiry == .unknown)
    }

    @Test func draftDecodesTheTargetsCurrentExpiry() throws {
        let preview = try JSON.decoder.decode(WebPublishing.DraftPreview.self, from: Data(Fixture.updateDraftPreview().utf8))
        #expect(preview.draft.suggestedExpiryDays == .keepCurrent)
        #expect(preview.draft.currentExpiresAt == JSON.parseDate("2027-01-07T08:00:00Z"))
        #expect(preview.confirmCardPayload.normalizedLifetime == .keepCurrent)
        #expect(preview.confirmCardPayload.currentExpiry == .on(try #require(JSON.parseDate("2027-01-07T08:00:00Z"))))
    }

    @Test func notActiveIsATypedConflict() {
        let error = APIError(status: 409, message: "This published page is not active.", fields: ["code": "not_active"])
        #expect(error.webPublishingConflict == .notActive)
    }

    // MARK: The expiry line

    @Test func expiryLineSaysWhetherItStaysOrWhatItChangesFromAndTo() throws {
        let now = try #require(JSON.parseDate("2026-12-09T08:00:00Z"))
        let current = try #require(JSON.parseDate("2026-12-29T08:00:00Z"))
        let day = { (date: Date) in WebPublishingText.expiryDate(date) }

        #expect(WebPublishingText.expiryNote(isUpdate: false, choice: .sevenDays, current: .unknown, now: now) == nil)

        let keeps = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .keepCurrent, current: .on(current), now: now))
        #expect(!keeps.changes)
        #expect(keeps.text.contains(day(current)))
        #expect(try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .keepCurrent, current: .never, now: now)).changes == false)
        #expect(try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .keepCurrent, current: .unknown, now: now)).changes == false)
        // Long-term on a long-term page changes nothing.
        #expect(try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .longTerm, current: .never, now: now)).changes == false)

        // Both sides as dates.
        let shorter = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .sevenDays, current: .on(current), now: now))
        #expect(shorter.changes)
        #expect(shorter.text.contains(day(current)))
        #expect(shorter.text.contains(day(now.addingTimeInterval(7 * 86_400))))

        // Two dates of one day show their times, so the line never reads "from X to X".
        let sameDay = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .oneDay, current: .on(now.addingTimeInterval(86_400 + 3_600)), now: now))
        #expect(sameDay.text.contains(WebPublishingText.expiryDate(now.addingTimeInterval(86_400), time: .shortened)))
        #expect(!day(current).contains(" ")) // a date never breaks across lines

        let toLongTerm = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .longTerm, current: .on(current), now: now))
        #expect(toLongTerm.changes && toLongTerm.text.contains(day(current)))
        let fromLongTerm = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .thirtyDays, current: .never, now: now))
        #expect(fromLongTerm.changes && fromLongTerm.text.contains(day(now.addingTimeInterval(30 * 86_400))))
        let unknown = try #require(WebPublishingText.expiryNote(isUpdate: true, choice: .oneDay, current: .unknown, now: now))
        #expect(unknown.changes && unknown.text.contains(day(now.addingTimeInterval(86_400))))
    }

    // MARK: The confirmation card

    @Test func cardKeepsTheExpiryByLeavingItOutAndSendsAChosenOne() async throws {
        let hub = FakeHub()
        var bodies: [[String: JSONValue]] = []
        hub.on("POST", "/api/v1/artifact-drafts/draft_1/publish") { req in
            bodies.append(try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body)))
            return Data(Fixture.artifactResponse().utf8)
        }
        let payload = try #require(card(target: "art_1", suggested: -1, currentExpiresAt: "2027-01-07T08:00:00Z"))
        let keeping = WebPublishConfirmModel(payload: payload, config: try Fixture.config(), deps: .init(api: { hub.client }, appURL: { Fixture.appURL }))
        #expect(keeping.selectedLifetime == .keepCurrent)
        #expect(keeping.expiryNote()?.changes == false)
        _ = try #require(await keeping.publish())
        #expect(bodies.first?["expires_in_days"] == nil)

        let changing = WebPublishConfirmModel(payload: payload, config: try Fixture.config(), deps: .init(api: { hub.client }, appURL: { Fixture.appURL }))
        changing.selectedLifetime = .oneDay
        #expect(changing.expiryNote()?.changes == true)
        _ = try #require(await changing.publish())
        #expect(bodies.last?["expires_in_days"] == .number(1))
    }

    // MARK: Uploading (one sheet for a new page and a new version)

    @Test func newPageFromAFileKeepsItsDraftAcrossBackAndPublishesWithTheLifetimePickedInTheForm() async throws {
        let hub = FakeHub()
        var saves = 0
        hub.on("POST", "/api/v1/artifact-drafts") { _ in
            saves += 1
            return Data(Fixture.newDraftPreview(revision: Int64(saves)).utf8)
        }
        var published: [WebPublishing.Artifact] = []
        var gone: [WebPublishing.DraftID] = []
        var saved: [WebPublishing.DraftID] = []
        let scratch = FileManager.default.temporaryDirectory.appendingPathComponent("upload-tests-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: scratch) }
        let model = UploadArtifactModel(config: try Fixture.config(), deps: .init(
            api: { hub.client }, appURL: { Fixture.appURL },
            onDraftSaved: { saved.append($0.id) }, onDraftGone: { gone.append($0) }, onPublished: { published.append($0) },
            scratchDirectory: { scratch }
        ))
        #expect(!model.isUpdate && model.lifetime == .sevenDays && model.lifetimeChoices == WebPublishing.Lifetime.presets)
        #expect(!model.canSubmit) // nothing to publish yet

        let file = try Fixture.htmlFile(named: "Travel notes.html")
        defer { try? FileManager.default.removeItem(at: file) }
        model.adoptPickedFile(file)
        #expect(model.title == "Travel notes")
        #expect(model.file?.name == "Travel notes.html")
        #expect(model.canSubmit)

        await model.preview()
        #expect(model.step == .review)
        let first = try #require(hub.sent("POST", "/api/v1/artifact-drafts").last)
        #expect(first.query["title"] == "Travel notes")
        #expect(first.query["expires_in_days"] == "7")
        #expect(first.query["draft_id"] == nil)

        // Back to edit, then Publish: the same draft is updated in place, with the lifetime picked meanwhile.
        model.backToForm()
        #expect(model.step == .form && model.draft?.id == .init("draft_up1"))
        model.lifetime = .thirtyDays
        hub.on("POST", "/api/v1/artifact-drafts/draft_up1/publish") { req in
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            #expect(body["expires_in_days"] == .number(30))
            #expect(body["expected_revision"] == .number(2))
            return Data(Fixture.artifactResponse().utf8)
        }
        await model.publish()
        let second = try #require(hub.sent("POST", "/api/v1/artifact-drafts").last)
        #expect(second.query["draft_id"] == "draft_up1")
        #expect(second.query["expires_in_days"] == "30")
        #expect(saves == 2)
        #expect(model.isPublished && model.step == .review)
        #expect(published.map(\.id) == [.init("art_1")])
        #expect(saved == [.init("draft_up1"), .init("draft_up1")])
        #expect(gone == [.init("draft_up1")])

        // Closing the sheet after publishing declines nothing.
        model.discardUnpublished()
        try await Task.sleep(for: .milliseconds(50))
        #expect(hub.sent("POST", "/api/v1/artifact-drafts/draft_up1/decline").isEmpty)
    }

    @Test func newVersionFromPastedHTMLKeepsTheExpiryTitleAndSummary() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts", json: Fixture.updateDraftPreview())
        hub.on("POST", "/api/v1/artifact-drafts/draft_v3/publish") { req in
            let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(req.body))
            #expect(body["expires_in_days"] == nil) // kept
            return Data(Fixture.artifactResponse(version: 3).utf8)
        }
        let target = try Fixture.activeArtifact()
        let model = UploadArtifactModel(config: try Fixture.config(), target: target, deps: .init(api: { hub.client }, appURL: { Fixture.appURL }))
        #expect(model.isUpdate)
        #expect(model.title == "Travel notes" && model.summary == "Static site")
        #expect(model.lifetime == .keepCurrent)
        #expect(model.lifetimeChoices.first == .keepCurrent)
        #expect(model.expiryNote()?.changes == false)

        model.source = .paste
        #expect(!model.canSubmit)
        model.pastedHTML = "<!doctype html><h1>v3</h1>"
        await model.publish()

        let sent = try #require(hub.sent("POST", "/api/v1/artifact-drafts").last)
        let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(sent.body))
        #expect(body["html"] == .string("<!doctype html><h1>v3</h1>"))
        #expect(body["target_artifact_id"] == .string("art_1"))
        #expect(body["title"] == .string("Travel notes"))
        #expect(body["summary"] == .string("Static site"))
        #expect(body["suggested_expiry_days"] == nil)
        #expect(body["draft_id"] == nil)
        #expect(model.isPublished)
    }

    @Test func aDraftWithWarningsStopsAtReviewAndClosingDeclinesIt() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts", json: Fixture.newDraftPreview(revision: 1, warned: true))
        hub.on("POST", "/api/v1/artifact-drafts/draft_up1/decline", json: #"{"draft":\#(Fixture.newDraft(revision: 1, status: "declined"))}"#)
        var gone: [WebPublishing.DraftID] = []
        let model = UploadArtifactModel(config: try Fixture.config(), deps: .init(
            api: { hub.client }, appURL: { Fixture.appURL }, onDraftGone: { gone.append($0) }))
        model.source = .paste
        model.pastedHTML = "<p>sk-example</p>"
        await model.publish()
        #expect(model.step == .review)
        #expect(!model.isPublished)
        #expect(hub.sent("POST", "/api/v1/artifact-drafts/draft_up1/publish").isEmpty)
        #expect(model.confirm?.payload.warnings.isEmpty == false)

        model.discardUnpublished()
        try await Task.sleep(for: .milliseconds(100))
        let decline = try #require(hub.sent("POST", "/api/v1/artifact-drafts/draft_up1/decline").first)
        let body = try JSON.decoder.decode([String: JSONValue].self, from: try #require(decline.body))
        #expect(body["expected_revision"] == .number(1))
        #expect(gone == [.init("draft_up1")])
    }

    @Test func aKeptDraftThatSettledMeanwhileIsReplacedByANewOne() async throws {
        let hub = FakeHub()
        var saves = 0
        hub.on("POST", "/api/v1/artifact-drafts") { req in
            saves += 1
            if req.body.flatMap({ try? JSON.decoder.decode([String: JSONValue].self, from: $0) })?["draft_id"] != nil {
                throw APIError(status: 409, message: "Draft changed", fields: ["code": "draft_changed"])
            }
            return Data(Fixture.newDraftPreview(revision: 1).utf8)
        }
        let model = UploadArtifactModel(config: try Fixture.config(), deps: .init(api: { hub.client }, appURL: { Fixture.appURL }))
        model.source = .paste
        model.pastedHTML = "<p>one</p>"
        await model.preview()
        model.backToForm()
        await model.preview()
        #expect(saves == 3) // the kept draft, refused, then a new one
        #expect(model.step == .review && model.errorMessage == nil)
    }

    @Test func aPageThatWentOfflineSaysSo() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/artifact-drafts") { _ in
            throw APIError(status: 409, message: "This published page is not active.", fields: ["code": "not_active"])
        }
        let model = UploadArtifactModel(config: try Fixture.config(), target: try Fixture.activeArtifact(),
                                        deps: .init(api: { hub.client }, appURL: { Fixture.appURL }))
        model.source = .paste
        model.pastedHTML = "<p>v3</p>"
        await model.publish()
        #expect(model.step == .form)
        #expect(model.errorMessage == WebPublishingText.pageNotActiveMessage)
    }

    // MARK: Restore

    @Test func restoreIsOnlyForALivePageAndANotActiveAnswerRefreshesTheList() async throws {
        #expect(try Fixture.activeArtifact().acceptsNewVersions)
        #expect(!(try Fixture.revokedArtifact().acceptsNewVersions))

        let hub = FakeHub()
        hub.on("GET", "/api/v1/artifacts/config", json: Fixture.configJSON)
        hub.on("GET", "/api/v1/artifacts", json: #"{"artifacts":[\#(Fixture.activeArtifactJSON),\#(Fixture.revokedArtifactJSON)],"globally_paused":false}"#)
        hub.on("GET", "/api/v1/artifact-drafts", json: #"{"drafts":[]}"#)
        let model = PublishedPagesModel(deps: .init(api: { hub.client }, appURL: { Fixture.appURL }, group: { "" },
                                                    onConfigResolved: { _, _ in }))
        await model.load()

        // A page that was taken down: nothing is sent.
        #expect(await model.restoreVersion(1, of: try Fixture.revokedArtifact()) == nil)
        #expect(hub.sent("POST", "/api/v1/artifacts/art_2/restore").isEmpty)

        // A page that went offline meanwhile: the hub refuses, the list is read again and the row says why.
        hub.on("POST", "/api/v1/artifacts/art_1/restore") { _ in
            throw APIError(status: 409, message: "This published page is not active.", fields: ["code": "not_active"])
        }
        let lists = hub.sent("GET", "/api/v1/artifacts").count
        #expect(await model.restoreVersion(1, of: try Fixture.activeArtifact()) == nil)
        #expect(hub.sent("GET", "/api/v1/artifacts").count == lists + 1)
        #expect(model.errorByArtifact[.init("art_1")] == WebPublishingText.pageNotActiveMessage)

        let message = WebPublishingText.restoreConfirmMessage(version: 1, of: try Fixture.activeArtifact())
        #expect(message.contains("v3") && message.contains("v1"))
    }

    // MARK: The card's line in lists, the preview's failure, the share preview

    @Test func aWebPublishCardsLineIsItsSummaryNotItsMarkdown() {
        let markdown = "**Trip checklist**\n\nPacking and day plans\n\n- Files: 3 (21.0 KB)"
        let card = Interaction(
            id: "ix_web_publish", machineID: "server", sessionID: "conv", sessionTitle: "Persona", cwd: nil, kind: .question,
            createdAt: nil, expiresAt: nil, toolName: WebPublishing.toolName, toolUseID: nil,
            questions: [Question(question: markdown, header: "Publish page", multiSelect: false, options: [])], plan: nil,
            toolInput: .object(["draft_id": .string("d"), "revision": .number(1), "content_sha256": .string("s"),
                                "title": .string("Trip checklist")]),
            summary: "Review and publish: Trip checklist", screen: nil, dialog: nil
        )
        #expect(card.askLine(includeToolName: true) == "Review and publish: Trip checklist")
        #expect(card.askPreview == "Review and publish: Trip checklist")

        var untitled = card
        untitled.summary = nil
        #expect(untitled.askLine(includeToolName: false) == "Trip checklist")
    }

    @Test func anErrorDocumentIsAFailedPreview() {
        #expect(!PublishingWebNavigationGuard.isFailedDocument(statusCode: 200))
        #expect(!PublishingWebNavigationGuard.isFailedDocument(statusCode: 304))
        #expect(PublishingWebNavigationGuard.isFailedDocument(statusCode: 404))
        #expect(PublishingWebNavigationGuard.isFailedDocument(statusCode: 502))
    }

    @Test func aToolCallThatEndedWithoutTextShowsNoResults() throws {
        let decoded = try JSON.decoder.decode(AgentShareExecution.self, from: Data(#"{"kind":"tool","tool_id":"t1","name":"Read","arguments":"{}","results":[{"text":""},{"text":"  \n"}]}"#.utf8))
        guard case .tool(_, _, _, let results) = decoded else { Issue.record("not a tool"); return }
        #expect(results.count == 2)
        #expect(AgentShareToolResult.shown(results).isEmpty)
        #expect(AgentShareToolResult.shown([.init(text: "42 lines"), .init(text: "")]) == [.init(text: "42 lines")])

        // Drawn, the row with only empty results is as tall as one with none (no heading, no empty line), and a real
        // result makes it taller.
        let none = rowHeight(.tool(toolID: "t1", name: "Read", arguments: "", results: []))
        let empty = rowHeight(.tool(toolID: "t1", name: "Read", arguments: "", results: results))
        let real = rowHeight(.tool(toolID: "t1", name: "Read", arguments: "", results: [.init(text: "42 lines")]))
        #expect(none > 0)
        #expect(empty == none)
        #expect(real > none)
        saveShot(.tool(toolID: "t1", name: "Read", arguments: #"{"path":"notes.md"}"#, results: results), name: "share-row-empty-result")
    }

    // MARK: Helpers

    private func card(target: String?, suggested: Int?, currentExpiresAt: String? = nil, longTerm: Bool = false) -> WebPublishing.ConfirmCardPayload? {
        var input: [String: JSONValue] = [
            "draft_id": .string("draft_1"), "revision": .number(1), "content_sha256": .string("sha-1"),
            "preview_url": .string("https://pages.example.com/p/fixture/"), "title": .string("Travel notes"),
            "summary": .string("Static site"), "network_level": .string("standard"), "allow_downloads": .bool(false),
            "file_count": .number(1), "total_bytes": .number(100),
        ]
        if let target { input["target_artifact_id"] = .string(target) }
        if let suggested { input["suggested_expiry_days"] = .number(Double(suggested)) }
        if let currentExpiresAt { input["current_expires_at"] = .string(currentExpiresAt) }
        if longTerm { input["current_expiry_long_term"] = .bool(true) }
        return WebPublishing.ConfirmCardPayload(toolInput: .object(input))
    }

    private func rowView(_ item: AgentShareExecution) -> some View {
        AgentSharingExecutionRow(item: item).frame(width: 320)
    }

    private func rowHeight(_ item: AgentShareExecution) -> CGFloat {
        let renderer = ImageRenderer(content: rowView(item))
        return renderer.uiImage?.size.height ?? 0
    }

    /// `TEST_RUNNER_PERSONA_SHOTS=<directory>`: the row drawn light and dark, for the PR's screenshots.
    private func saveShot(_ item: AgentShareExecution, name: String) {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"], !dir.isEmpty else { return }
        for scheme in [ColorScheme.light, .dark] {
            let view = rowView(item).padding().background(scheme == .dark ? Color.black : Color.white).environment(\.colorScheme, scheme)
            let renderer = ImageRenderer(content: view)
            renderer.scale = 3
            if let data = renderer.uiImage?.pngData() {
                try? data.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)-\(scheme == .dark ? "dark" : "light").png"))
            }
        }
    }
}

private nonisolated enum Fixture {
    static let appURL = URL(string: "https://app.example.com")!

    static let configJSON = """
    {"enabled":true,"public_origin":"https://pages.example.com","mode":"path","default_network":"standard",
    "default_allow_downloads":false,"default_expiry_days":7,"globally_paused":false,"limits":{}}
    """

    static func config() throws -> WebPublishing.Config {
        try JSON.decoder.decode(WebPublishing.Config.self, from: Data(configJSON.utf8))
    }

    static let activeArtifactJSON = """
    {"artifact_id":"art_1","title":"Travel notes","summary":"Static site","status":"active","expired":false,
    "current_version":2,"revision":10,"network_level":"standard","allow_downloads":false,"entry_path":"index.html",
    "content_sha256":"sha-live","total_bytes":1024,"file_count":2,"auto_update_enabled":false,"can_toggle_auto_update":true,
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

    static func activeArtifact() throws -> WebPublishing.Artifact {
        try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(activeArtifactJSON.utf8))
    }

    static func revokedArtifact() throws -> WebPublishing.Artifact {
        try JSON.decoder.decode(WebPublishing.Artifact.self, from: Data(revokedArtifactJSON.utf8))
    }

    static func artifactResponse(version: Int = 2) -> String {
        #"{"artifact":\#(activeArtifactJSON.replacingOccurrences(of: #""current_version":2"#, with: #""current_version":\#(version)"#))}"#
    }

    static func newDraft(revision: Int64, status: String = "pending", warned: Bool = false) -> String {
        let warnings = warned
            ? #"[{"kind":"secret_suspected","rule":"api-key","file":"index.html","line":1,"snippet":"sk-…"}]"#
            : "[]"
        return """
        {"draft_id":"draft_up1","source_kind":"owner_upload","allow_auto_update_opt_in":false,"status":"\(status)",
        "title":"Travel notes","network_level":"standard","allow_downloads":false,"entry_path":"index.html",
        "content_sha256":"sha-up","total_bytes":256,"file_count":1,"warnings":\(warnings),"suggested_expiry_days":7,
        "revision":\(revision),"expires_at":"2026-12-10T08:00:00Z","created_at":"2026-12-09T08:00:00Z",
        "updated_at":"2026-12-09T08:00:00Z"}
        """
    }

    static func newDraftPreview(revision: Int64, warned: Bool = false) -> String {
        #"{"draft":\#(newDraft(revision: revision, warned: warned)),"preview_url":"https://pages.example.com/p/up1/"}"#
    }

    static func updateDraftPreview() -> String {
        """
        {"draft":{"draft_id":"draft_v3","source_kind":"owner_upload","allow_auto_update_opt_in":false,"status":"pending",
        "target_artifact_id":"art_1","title":"Travel notes","summary":"Static site","network_level":"standard",
        "allow_downloads":false,"entry_path":"index.html","content_sha256":"sha-v3","total_bytes":256,"file_count":1,
        "warnings":[],"suggested_expiry_days":-1,"current_expires_at":"2027-01-07T08:00:00Z","revision":1,
        "expires_at":"2026-12-10T08:00:00Z","created_at":"2026-12-09T08:00:00Z","updated_at":"2026-12-09T08:00:00Z"},
        "preview_url":"https://pages.example.com/p/v3/"}
        """
    }

    static func htmlFile(named name: String) throws -> URL {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let url = directory.appendingPathComponent(name)
        try Data("<!doctype html><html><body>Hi</body></html>".utf8).write(to: url)
        return url
    }
}
