import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Watching for You (#21594): the hub's plain-language watches (`/api/v1/assistant/watches`), the page's model against a
/// FakeHub (one-tap pause and resume, delete, the assistant the requests name) and the words a row shows.
@MainActor
struct AssistantWatchesTests {
    private static let listPath = "/api/v1/assistant/watches"

    /// Two watches as the hub lists them: an active standing one with filters and a space, a paused one-time one.
    private static let list = #"""
        {"watches":[
          {"id":"watch_1a2b3c4d","title":"Mail from Alice","source":"mail","source_label":"Mail · Inbox","source_detail":"Inbox",
           "senders":["alice@example.com"],"keywords":["invoice"],"match_summary":"Mail · Inbox · From alice@example.com · Keywords: invoice",
           "on_match":"notify","on_match_label":"Notify me directly","one_shot":false,"lifecycle_label":"Always on until turned off",
           "status":"active","status_label":"Watching","trigger_count":3,"last_triggered_at":"2026-12-04T08:30:00.123456789Z",
           "created_at":"2026-12-01T09:00:00Z","updated_at":"2026-12-04T08:30:00Z","space":"health","space_label":"Health"},
          {"id":"watch_5e6f7a8b","title":"Billing in the team chat","source":"lark","source_label":"Lark chat",
           "mentions":["@billing"],"match_summary":"Lark chat · Mentions @billing","on_match":"wake",
           "on_match_label":"Ask Persona to read and follow up","instruction":"Summarize it and tell me who asked",
           "one_shot":true,"lifecycle_label":"Once","status":"paused","status_label":"Paused","trigger_count":0,
           "created_at":"2026-12-02T09:00:00Z","updated_at":"2026-12-03T09:00:00Z"}
        ],"counts":{"active":1,"paused":1,"completed":0,"total":2}}
        """#

    private final class Sink {
        var toasts: [String] = []
    }

    private func make(_ client: @escaping () -> APIClient?, _ sink: Sink = Sink()) -> AssistantWatchesModel {
        AssistantWatchesModel(deps: .init(api: client, report: { _ in }, toast: { sink.toasts.append($0.message) }, open: { _ in }))
    }

    private func hub() -> FakeHub {
        let hub = FakeHub()
        hub.on("GET", Self.listPath, json: Self.list)
        return hub
    }

    /// A watch as `pause` / `resume` answer it: `{"watch":{…}}`.
    private static func answer(_ id: String, status: String, label: String) -> Data {
        Data(#"""
            {"watch":{"id":"\#(id)","title":"t","source":"mail","source_label":"Mail","match_summary":"Mail · Any new update",
             "on_match":"notify","on_match_label":"Notify me directly","one_shot":false,"lifecycle_label":"Always on until turned off",
             "status":"\#(status)","status_label":"\#(label)","trigger_count":3,"created_at":"2026-12-01T09:00:00Z","updated_at":"2026-12-04T10:00:00Z"}}
            """#.utf8)
    }

    // MARK: Decoding

    @Test func decodesThePlainLanguageFieldsAndCounts() throws {
        let decoded = try JSON.decoder.decode(AssistantWatchList.self, from: Data(Self.list.utf8))
        #expect(decoded.counts == AssistantWatchCounts(active: 1, paused: 1, completed: 0, total: 2))
        let first = try #require(decoded.watches.first)
        #expect(first.id == "watch_1a2b3c4d" && first.title == "Mail from Alice")
        #expect(first.source == "mail" && first.sourceLabel == "Mail · Inbox" && first.sourceDetail == "Inbox")
        #expect(first.senders == ["alice@example.com"] && first.keywords == ["invoice"] && first.mentions.isEmpty)
        #expect(first.matchSummary == "Mail · Inbox · From alice@example.com · Keywords: invoice")
        #expect(first.onMatch == "notify" && first.onMatchLabel == "Notify me directly")
        #expect(!first.oneShot && first.lifecycleLabel == "Always on until turned off")
        #expect(first.status == .active && first.statusLabel == "Watching")
        #expect(first.triggerCount == 3)
        #expect(first.lastTriggeredAt == JSON.parseDate("2026-12-04T08:30:00.123Z"), "Go's nanoseconds")
        #expect(first.space == "health" && first.spaceLabel == "Health")
        let second = decoded.watches[1]
        #expect(second.status == .paused && second.oneShot && second.onMatch == "wake")
        #expect(second.instruction == "Summarize it and tell me who asked")
        #expect(second.lastTriggeredAt == nil, "never matched: omitted")
        #expect(second.space == nil && second.spaceLabel == nil)
    }

    /// An older or partial answer: missing labels, an unknown status and no counts still list the watch.
    @Test func decodesLeniently() throws {
        let raw = #"{"watches":[{"id":"w1","title":"x","source":"rss","status":"snoozed"},{"title":"no id"}]}"#
        let decoded = try JSON.decoder.decode(AssistantWatchList.self, from: Data(raw.utf8))
        #expect(decoded.watches.map(\.id) == ["w1"], "a watch without an id can't be paused or deleted")
        let w = decoded.watches[0]
        #expect(w.status == .other("snoozed") && w.sourceLabel == "" && w.matchSummary == "" && w.triggerCount == 0)
        #expect(decoded.counts == nil)
    }

    // MARK: Requests

    @Test func requestsUseTheWatchRoutesAndMethods() async throws {
        let hub = hub()
        hub.on("POST", "/api/v1/assistant/watches/watch_1/pause") { _ in Self.answer("watch_1", status: "paused", label: "Paused") }
        hub.on("POST", "/api/v1/assistant/watches/watch_1/resume") { _ in Self.answer("watch_1", status: "active", label: "Watching") }
        hub.on("DELETE", "/api/v1/assistant/watches/watch_1") { _ in Data() }
        let api = hub.client
        let list = try await api.assistantWatches()
        #expect(list.watches.count == 2)
        #expect(try await api.pauseAssistantWatch("watch_1").status == .paused)
        #expect(try await api.resumeAssistantWatch("watch_1").status == .active)
        try await api.deleteAssistantWatch("watch_1")
        #expect(hub.requests.map { "\($0.method) \($0.path)" } == [
            "GET /api/v1/assistant/watches",
            "POST /api/v1/assistant/watches/watch_1/pause",
            "POST /api/v1/assistant/watches/watch_1/resume",
            "DELETE /api/v1/assistant/watches/watch_1",
        ])
        #expect(hub.requests.allSatisfy { $0.query["status"] == nil && $0.query["space"] == nil }, "every space, every status")
    }

    @Test func anIdIsEscapedAsOnePathSegment() async throws {
        let hub = FakeHub()
        hub.on("DELETE", "/api/v1/assistant/watches/a%2Fb%20c") { _ in Data() }
        try await hub.client.deleteAssistantWatch("a/b c")
        #expect(hub.sent("DELETE", "/api/v1/assistant/watches/a%2Fb%20c").count == 1)
    }

    // MARK: The assistant the requests name

    /// The page reads the shown assistant's watches, and what it changes goes to that assistant even after another one
    /// became current; `restart` moves it to the one current then (the default names none).
    @Test func requestsNameTheAssistantTheListWasReadFrom() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.listPath) { req in
            let id = req.headers[APIClient.managerHeader] ?? "default"
            return Data(#"{"watches":[{"id":"w-\#(id)","title":"\#(id)","source":"mail","status":"active"}],"counts":{"active":1,"paused":0,"completed":0,"total":1}}"#.utf8)
        }
        hub.on("POST", "/api/v1/assistant/watches/w-m-1/pause") { _ in Self.answer("w-m-1", status: "paused", label: "Paused") }
        hub.on("DELETE", "/api/v1/assistant/watches/w-m-1") { _ in Data() }
        var client = hub.client.showing("m-1")
        let page = make({ client })
        await page.load()
        #expect(page.watches?.map(\.id) == ["w-m-1"])

        client = hub.client.showing(nil) // the default is current now
        let watch = try #require(page.watches?.first)
        await page.setWatching(watch, on: false)
        await page.delete(watch)
        func named(_ method: String, _ path: String) -> [String?] { hub.sent(method, path).map { $0.headers[APIClient.managerHeader] } }
        #expect(named("POST", "/api/v1/assistant/watches/w-m-1/pause") == ["m-1"])
        #expect(named("DELETE", "/api/v1/assistant/watches/w-m-1") == ["m-1"])

        await page.restart()
        #expect(page.watches?.map(\.id) == ["w-default"], "the page starts over on the one current now")
        #expect(named("GET", Self.listPath) == ["m-1", nil])
    }

    /// `assistant_watches` carries `manager` only for another manager's change: the page reloads for its own only.
    @Test func reloadsOnlyForItsOwnAssistantsChanges() async {
        let hub = hub()
        let shown = make({ hub.client.showing("m-1") })
        await shown.load()
        await shown.changed(manager: nil)
        await shown.changed(manager: "m-2")
        #expect(hub.sent("GET", Self.listPath).count == 1, "the default's and another's changes are not this page's")
        await shown.changed(manager: "m-1")
        #expect(hub.sent("GET", Self.listPath).count == 2)

        let defaultPage = make({ hub.client })
        await defaultPage.load()
        await defaultPage.changed(manager: "m-1")
        #expect(hub.sent("GET", Self.listPath).count == 3)
        await defaultPage.changed(manager: nil)
        await defaultPage.changed(manager: "")
        #expect(hub.sent("GET", Self.listPath).count == 5)
    }

    @Test func decodesTheLiveEvent() {
        guard case .assistantWatches(let manager) = ServerEvent.decode(Data(#"{"type":"assistant_watches","manager":"m-2"}"#.utf8)) else {
            Issue.record("expected .assistantWatches")
            return
        }
        #expect(manager == "m-2")
        guard case .assistantWatches(let none) = ServerEvent.decode(Data(#"{"type":"assistant_watches"}"#.utf8)) else {
            Issue.record("expected .assistantWatches")
            return
        }
        #expect(none == nil)
    }

    // MARK: The list after a change

    @Test func pausingAndResumingUpdateTheRowAndTheCounts() async throws {
        let hub = hub()
        hub.on("POST", "/api/v1/assistant/watches/watch_1a2b3c4d/pause") { _ in Self.answer("watch_1a2b3c4d", status: "paused", label: "Paused") }
        hub.on("POST", "/api/v1/assistant/watches/watch_5e6f7a8b/resume") { _ in Self.answer("watch_5e6f7a8b", status: "active", label: "Watching") }
        let page = make({ hub.client })
        await page.load()
        #expect(page.counts == AssistantWatchCounts(active: 1, paused: 1, completed: 0, total: 2))

        await page.setWatching(try #require(page.watches?.first), on: false)
        #expect(page.watches?.map(\.status) == [.paused, .paused])
        #expect(page.watches?.first?.statusLabel == "Paused", "the hub's answer replaces the row")
        #expect(page.counts == AssistantWatchCounts(active: 0, paused: 2, completed: 0, total: 2))

        await page.setWatching(try #require(page.watches?.last), on: true)
        #expect(page.watches?.map(\.id) == ["watch_1a2b3c4d", "watch_5e6f7a8b"], "rows keep their place")
        #expect(page.watches?.map(\.status) == [.paused, .active])
        #expect(page.counts == AssistantWatchCounts(active: 1, paused: 1, completed: 0, total: 2))
        #expect(page.busy.isEmpty)
        #expect(hub.sent("POST", "/api/v1/assistant/watches/watch_1a2b3c4d/pause").count == 1)
        #expect(hub.sent("POST", "/api/v1/assistant/watches/watch_5e6f7a8b/resume").count == 1)
    }

    /// The row changes at once; while the hub answers, a read that lands meanwhile doesn't put the old state back.
    @Test func aToggleShowsAtOnceAndSurvivesAReadMeanwhile() async throws {
        let hub = hub()
        var release: CheckedContinuation<Void, Never>?
        hub.onAsync("POST", "/api/v1/assistant/watches/watch_1a2b3c4d/pause") { _ in
            await withCheckedContinuation { release = $0 }
            return Self.answer("watch_1a2b3c4d", status: "paused", label: "Paused")
        }
        let page = make({ hub.client })
        await page.load()
        let watch = try #require(page.watches?.first)
        let pausing = Task { await page.setWatching(watch, on: false) }
        while release == nil { await Task.yield() }
        #expect(page.watches?.first?.status == .paused && page.busy == ["watch_1a2b3c4d"])
        await page.load() // the hub still lists it as active
        #expect(page.watches?.first?.status == .paused)
        release?.resume()
        await pausing.value
        #expect(page.watches?.first?.status == .paused && page.busy.isEmpty)
    }

    @Test func aRefusedPauseGoesBackAndSaysWhy() async throws {
        let hub = hub()
        hub.on("POST", "/api/v1/assistant/watches/watch_1a2b3c4d/pause") { _ in
            throw APIError(status: 409, message: "watch_already_completed", fields: ["code": "watch_already_completed"])
        }
        let sink = Sink()
        let page = make({ hub.client }, sink)
        await page.load()
        await page.setWatching(try #require(page.watches?.first), on: false)
        #expect(page.watches?.first?.status == .active, "rolled back")
        #expect(page.counts?.active == 1)
        #expect(sink.toasts == [AssistantWatchText.alreadyTriggered])
        #expect(page.busy.isEmpty)
    }

    @Test func deletingRemovesTheRowAndAFailurePutsItBack() async throws {
        let hub = hub()
        hub.on("DELETE", "/api/v1/assistant/watches/watch_1a2b3c4d") { _ in Data() }
        hub.on("DELETE", "/api/v1/assistant/watches/watch_5e6f7a8b") { _ in throw APIError(status: 503, message: "down") }
        let sink = Sink()
        let page = make({ hub.client }, sink)
        await page.load()
        let first = try #require(page.watches?.first), second = try #require(page.watches?.last)

        await page.delete(first)
        #expect(page.watches?.map(\.id) == ["watch_5e6f7a8b"])
        #expect(page.counts == AssistantWatchCounts(active: 0, paused: 1, completed: 0, total: 1))
        #expect(sink.toasts.last == AssistantWatchText.removed(first))

        await page.load() // a read the hub answered before the delete landed lists it still: it stays gone
        #expect(page.watches?.map(\.id) == ["watch_5e6f7a8b"])

        await page.delete(second)
        #expect(page.watches?.map(\.id) == ["watch_5e6f7a8b"], "put back where it was")
        #expect(page.counts?.paused == 1)
        #expect(sink.toasts.count == 2)
    }

    @Test func emptyForbiddenAndOlderHubs() async {
        let empty = FakeHub()
        empty.on("GET", Self.listPath, json: #"{"watches":[],"counts":{"active":0,"paused":0,"completed":0,"total":0}}"#)
        let page = make({ empty.client })
        await page.load()
        #expect(page.watches == [] && page.failure == nil)

        let forbidden = FakeHub()
        forbidden.on("GET", Self.listPath) { _ in throw APIError(status: 403, message: "forbidden") }
        let limited = make({ forbidden.client })
        await limited.load()
        #expect(limited.watches == nil && limited.failure == .forbidden)

        let older = FakeHub() // no route: 404, as a hub from before the watches API answers
        let old = make({ older.client })
        await old.load()
        #expect(old.watches == nil && old.failure == .unsupported)
    }

    // MARK: Words

    /// What a row says comes from the hub's plain-language labels; nothing shows an id or the rule's internals.
    @Test func rowWordsArePlainLanguage() throws {
        let decoded = try JSON.decoder.decode(AssistantWatchList.self, from: Data(Self.list.utf8))
        let now = try #require(JSON.parseDate("2026-12-04T10:30:00Z"))
        for watch in decoded.watches {
            let lines = AssistantWatchText.lines(watch, now: now)
            #expect(!lines.isEmpty)
            for line in lines {
                #expect(!line.contains(watch.id))
                for term in ["external_ref", "binding", "pre_filter", "watch_"] { #expect(!line.contains(term)) }
            }
        }
        let first = decoded.watches[0]
        #expect(AssistantWatchText.match(first) == first.matchSummary)
        #expect(AssistantWatchText.onMatch(first) == "Notify me directly")
        #expect(AssistantWatchText.lifecycle(first) == "Always on until turned off")
        #expect(AssistantWatchText.status(first) == "Watching")
    }

    /// A hub that sent no labels: the app's own words, the filters joined after the source.
    @Test func fallsBackToTheAppsOwnWords() throws {
        let raw = #"""
            {"watches":[{"id":"w1","title":"x","source":"github","senders":["octo"],"keywords":["deploy","release"],
                         "mentions":["ops"],"on_match":"wake","one_shot":true,"status":"completed"},
                        {"id":"w2","title":"y","source":"subscription","on_match":"notify","status":"active"}]}
            """#
        let decoded = try JSON.decoder.decode(AssistantWatchList.self, from: Data(raw.utf8))
        let github = decoded.watches[0], feed = decoded.watches[1]
        #expect(AssistantWatchText.status(github) == String(localized: "Triggered [Watching for You]"))
        #expect(AssistantWatchText.onMatch(github) == String(localized: "Ask Persona to read and follow up [Watching for You]"))
        #expect(AssistantWatchText.lifecycle(github) == String(localized: "Once [Watching for You]"))
        let match = AssistantWatchText.match(github)
        #expect(match.hasPrefix("GitHub · "))
        #expect(match.contains("octo") && match.contains("deploy") && match.contains("@ops"))
        #expect(AssistantWatchText.match(feed) == String(localized: "Subscription [Watching for You]") + " · "
                + String(localized: "Any new update [Watching for You]"))
        #expect(AssistantWatchText.status(feed) == String(localized: "Watching [Watching for You status]"))
        #expect(AssistantWatchText.lifecycle(feed) == String(localized: "Always on until turned off [Watching for You]"))
    }

    @Test func lastMatchedSaysWhenAndHowOften() throws {
        let decoded = try JSON.decoder.decode(AssistantWatchList.self, from: Data(Self.list.utf8))
        let now = try #require(JSON.parseDate("2026-12-04T10:30:00Z"))
        #expect(AssistantWatchText.lastMatched(decoded.watches[1], now: now) == String(localized: "Not matched yet [Watching for You]"))
        let matched = AssistantWatchText.lastMatched(decoded.watches[0], now: now)
        #expect(matched != String(localized: "Not matched yet [Watching for You]"))
        #expect(matched.contains("3"), "three matches")
    }

    @Test func countsLine() {
        #expect(AssistantWatchText.counts(AssistantWatchCounts(active: 0, paused: 0, completed: 0, total: 0)) == nil)
        let both = AssistantWatchText.counts(AssistantWatchCounts(active: 2, paused: 1, completed: 4, total: 7))
        #expect(both?.contains("2") == true && both?.contains("1") == true)
    }

    // MARK: The way in

    @Test func settingsRouteOpensTheWatchesPage() {
        #expect(AssistantProfileRoute(debugPage: "watches") == .watches)
        #expect(AssistantProfileRoute(debugPage: "watchDelete") == .watches)
        #expect(AssistantProfileRoute.watches.navigationPage == nil, "not hidden with Scheduled Tasks")
    }

    @Test func demoHubListsNoWatches() async throws {
        DemoHub.install()
        DemoHub.shared.reset()
        let list = try await APIClient(config: .demo).assistantWatches()
        #expect(list.watches.isEmpty && list.counts?.total == 0)
    }
}
