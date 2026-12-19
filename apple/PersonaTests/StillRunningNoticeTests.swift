import Foundation
import PersonaWire
import Testing
@testable import Persona

/// What a closed task's Agent still runs (#25811): the hub's `still_running` read leniently, and the toast's words, as
/// the web says them (#25895).
struct StillRunningNoticeTests {
    private static func work(_ json: String) throws -> StillRunningWork {
        try JSON.decoder.decode(StillRunningWork.self, from: Data(json.utf8))
    }

    private static let utc: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }()

    /// All its fields, in the hub's order; a kind this app does not know and a repeated one are left out, never failing it.
    @Test func readsTheHubsFieldsLeniently() throws {
        let w = try Self.work(#"{"machine_id":"m","session_id":"s","agent":"Widget","kinds":["loop","teleport","monitor","loop","wake"],"#
            + #""wake_at":"2026-12-08T18:30:00Z"}"#)
        #expect(w.machineID == "m" && w.sessionID == "s" && w.agent == "Widget")
        #expect(w.kinds == [.loop, .monitor, .wake])
        #expect(w.wakeAt == JSON.parseDate("2026-12-08T18:30:00Z"))
        #expect(w.isSaid)
    }

    /// Nothing worth saying: no kind it knows, or no Agent to open.
    @Test func nothingToSayWithoutAKindOrAnAgent() throws {
        #expect(try !Self.work(#"{"machine_id":"m","session_id":"s","agent":"A","kinds":["teleport"]}"#).isSaid)
        #expect(try !Self.work(#"{"machine_id":"m","agent":"A","kinds":["loop"]}"#).isSaid)
        #expect(try !Self.work(#"{"machine_id":"m","session_id":"s","agent":"A","kinds":null,"wake_at":7}"#).isSaid)
    }

    /// A to-do write's answer carries it; one from a hub before it has none.
    @MainActor @Test func aWriteAnswerCarriesIt() throws {
        let with = try JSON.decoder.decode(APIClient.TodoResponse.self, from: Data((#"{"todo":{"id":"a","title":"T"},"#
            + #""still_running":{"machine_id":"m","session_id":"s","agent":"A","kinds":["background"]}}"#).utf8))
        #expect(with.stillRunning?.kinds == [.background])
        let without = try JSON.decoder.decode(APIClient.TodoResponse.self, from: Data(#"{"todo":{"id":"a","title":"T"}}"#.utf8))
        #expect(without.stillRunning == nil)
    }

    private static let said = #"{"machine_id":"m","session_id":"s","agent":"Widget","kinds":["monitor","wake"],"wake_at":"2026-12-08T18:30:00Z"}"#

    /// The two routes the hub says it on (#25811): the tick's PATCH and the accept route's plain press; a reply without
    /// it (a hub before it, or nothing running) says nothing.
    @MainActor @Test func readFromTheRoutesThatCloseATask() async throws {
        let hub = FakeHub()
        hub.on("PATCH", "/api/v1/todos/a", json: #"{"todo":{"id":"a","title":"T"},"still_running":"# + Self.said + "}")
        hub.on("POST", "/api/v1/todos/a/accept", json: #"{"ok":true,"still_running":"# + Self.said + "}")
        hub.on("PATCH", "/api/v1/todos/b", json: #"{"todo":{"id":"b","title":"T"}}"#)
        hub.on("POST", "/api/v1/todos/b/accept", json: #"{"ok":true}"#)
        let ticked = try await hub.client.setTodoDoneReply(id: "a", done: true, opID: UUID())
        #expect(ticked.stillRunning?.kinds == [.monitor, .wake] && ticked.stillRunning?.agent == "Widget")
        let passed = try await hub.client.acceptTodo("a", askedAt: "2026-12-08T10:00:00Z")
        #expect(passed?.sessionID == "s" && passed?.wakeAt == JSON.parseDate("2026-12-08T18:30:00Z"))
        #expect(try await hub.client.setTodoDoneReply(id: "b", done: true, opID: UUID()).stillRunning == nil)
        #expect(try await hub.client.acceptTodo("b", askedAt: "2026-12-08T10:00:00Z") == nil)
    }

    /// Names the task and its Agent and every kind in order, the wake's time with it; Passed and Done differ.
    @Test func saysTheTaskTheAgentAndWhatRuns() {
        let wake = Self.utc.date(from: DateComponents(year: 2026, month: 12, day: 8, hour: 18, minute: 30))!
        let all = StillRunningWork(machineID: "m", sessionID: "s", agent: "Widget", kinds: [.loop, .background, .monitor, .wake],
                                   wakeAt: wake)
        let done = StillRunningNotice.message(all, title: "Fix the widget", passed: false, calendar: Self.utc,
                                              locale: Locale(identifier: "en_GB"))
        let passed = StillRunningNotice.message(all, title: "Fix the widget", passed: true, calendar: Self.utc,
                                                locale: Locale(identifier: "en_GB"))
        #expect(done != passed)
        for text in [done, passed] {
            #expect(text.contains("Fix the widget") && text.contains("Widget") && text.contains("18:30"))
        }
        let one = { (kind: StillRunningWork.Kind) in
            StillRunningNotice.message(.init(machineID: "m", sessionID: "s", agent: "Widget", kinds: [kind]), title: "T", passed: false)
        }
        #expect(Set([one(.loop), one(.background), one(.monitor), one(.wake)]).count == 4, "each kind in its own words")
    }

    /// An Agent carrying the task's own title (or none) is "its Agent", not the same name twice.
    @Test func anAgentNamedAsItsTaskIsItsAgent() {
        let own = StillRunningNotice.message(.init(machineID: "m", sessionID: "s", agent: " Fix the widget ", kinds: [.monitor]),
                                             title: "Fix the widget", passed: false)
        #expect(own.components(separatedBy: "Fix the widget").count == 2, "the title once")
        let unnamed = StillRunningNotice.message(.init(machineID: "m", sessionID: "s", agent: "", kinds: [.monitor]),
                                                 title: "Fix the widget", passed: false)
        #expect(unnamed == own)
    }
}
