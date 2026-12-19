import Foundation
import Testing
@testable import Persona
import PersonaWire

/// The user's own order of the Assistant's conversations on iPhone and iPad (#23285; the web's #12017 / #21215 rules in
/// `web/src/lib/conversation-order.test.ts` and `conversation-order-save.test.ts`): how the lists read it, what a drag
/// and a menu step save, and the one-at-a-time optimistic writer. Made-up ids.
struct ConversationOrderTests {
    private let rows = ["a", "b", "c", "d"]

    private func sorted(_ order: [String]) -> [String] {
        ConversationOrder.sorted(rows, by: order) { $0 }
    }

    @Test func noOrderLeavesTheActivityOrder() {
        #expect(sorted([]) == ["a", "b", "c", "d"])
    }

    /// The named ones first, in the order; the rest after them as they came; an id this device lacks changes nothing.
    @Test func namedRowsComeFirstAndTheRestKeepTheirOrder() {
        #expect(sorted(["c", "a", "not-loaded"]) == ["c", "a", "b", "d"])
        #expect(sorted(["d", "d", "b"]) == ["d", "b", "a", "c"]) // a repeated id counts once, at its first place
    }

    /// A drag moves within the whole list and keeps, at the end, the ids only another device lists.
    @Test func aMoveKeepsIdsAnotherDeviceListed() {
        let saved = ["c", "a", "elsewhere"]
        let listed = sorted(saved)
        #expect(ConversationOrder.afterMove(listed, saved: saved, from: "c", to: "d") == ["a", "b", "d", "c", "elsewhere"])
        #expect(ConversationOrder.afterMove(listed, saved: saved, from: "b", to: "c") == ["b", "c", "a", "d", "elsewhere"])
        // onto its own place, or a row that is gone: the order as listed, nothing dropped
        #expect(ConversationOrder.afterMove(listed, saved: saved, from: "a", to: "a") == ["c", "a", "b", "d", "elsewhere"])
        #expect(ConversationOrder.afterMove(listed, saved: saved, from: "gone", to: "a") == ["c", "a", "b", "d", "elsewhere"])
    }

    /// Move Up / Move Down: one place in the list the row is in, by the same rule; nothing at either end.
    @Test func menuStepsUseTheSameRule() {
        #expect(ConversationOrder.afterStep(rows, shown: rows, saved: [], id: "b", by: -1) == ["b", "a", "c", "d"])
        #expect(ConversationOrder.afterStep(rows, shown: rows, saved: ["elsewhere"], id: "a", by: 1)
                == ["b", "a", "c", "d", "elsewhere"])
        #expect(ConversationOrder.afterStep(rows, shown: rows, saved: [], id: "a", by: -1) == nil)
        #expect(ConversationOrder.afterStep(rows, shown: rows, saved: [], id: "d", by: 1) == nil)
        #expect(ConversationOrder.afterStep(rows, shown: rows, saved: [], id: "gone", by: 1) == nil)
    }

    /// A list that shows part of the conversations (All Chats with a filter): a step passes the row beside it there,
    /// and the rows the list does not show keep their places.
    @Test func aStepInAFilteredListKeepsTheHiddenRowsInPlace() {
        let shown = ["a", "c", "d"] // b is filtered out
        let order = ConversationOrder.afterStep(rows, shown: shown, saved: [], id: "a", by: 1)
        #expect(order == ["b", "c", "a", "d"])
        #expect(ConversationOrder.sorted(shown, by: order ?? []) { $0 } == ["c", "a", "d"])
        #expect(ConversationOrder.afterStep(rows, shown: shown, saved: [], id: "d", by: -1) == ["a", "b", "d", "c"])
    }

    /// `List.onMove`'s offsets: down lands after the row it was dropped under, up before the one it was dropped over.
    @Test func listOffsetsNameTheRowWhosePlaceItTakes() throws {
        let down = try #require(ConversationOrder.move(in: rows, from: [0], to: 3))
        #expect(down.from == "a" && down.to == "c")
        #expect(ConversationOrder.afterMove(rows, saved: [], from: down.from, to: down.to) == ["b", "c", "a", "d"])
        let last = try #require(ConversationOrder.move(in: rows, from: [1], to: 4))
        #expect(last.from == "b" && last.to == "d")
        let up = try #require(ConversationOrder.move(in: rows, from: [3], to: 1))
        #expect(up.from == "d" && up.to == "b")
        #expect(ConversationOrder.afterMove(rows, saved: [], from: up.from, to: up.to) == ["a", "d", "b", "c"])
        // dropped where it was (above or below itself), several rows, or offsets outside the list: no move
        #expect(ConversationOrder.move(in: rows, from: [1], to: 1) == nil)
        #expect(ConversationOrder.move(in: rows, from: [1], to: 2) == nil)
        #expect(ConversationOrder.move(in: rows, from: [0, 1], to: 3) == nil)
        #expect(ConversationOrder.move(in: rows, from: [7], to: 0) == nil)
    }

    /// The sidebar's Recent is the first five of the arranged list: a conversation the order names first is listed
    /// before newer ones; the main one, a direction and a task's chat stay out as before.
    @Test func recentFollowsTheOrder() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        func s(_ id: String, hoursAgo: Double, origin: String? = nil) throws -> Session {
            var o: [String: Any] = ["session_id": id, "machine_id": "hub", "status": "idle", "title": id, "assistant": true]
            if let origin { o["origin"] = origin }
            var x = try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: o))
            x.updatedAt = now.addingTimeInterval(-hoursAgo * 3600)
            return x
        }
        let all = [try s("main", hoursAgo: 0), try s("lead", hoursAgo: 0.5), try s("task", hoursAgo: 0.3, origin: "task"),
                   try s("n1", hoursAgo: 1), try s("n2", hoursAgo: 2), try s("n3", hoursAgo: 3), try s("n4", hoursAgo: 4),
                   try s("n5", hoursAgo: 5), try s("old", hoursAgo: 48)]
        let main = all[0].key
        func recent(_ order: [String]) -> [String] {
            AssistantSidebarGroups.recent(all, leaders: ["lead"], main: main, background: nil, order: order).map(\.sessionID)
        }
        #expect(recent([]) == ["n1", "n2", "n3", "n4", "n5"])
        #expect(recent(["old", "n3", "main", "lead", "task"]) == ["old", "n3", "n1", "n2", "n4"])
        // Ordinary pinned conversations leave Recent while keeping their slot in `conversation_order` when unpinned (#31269).
        let withPinned = AssistantSidebarGroups.recent(all, leaders: ["lead"], pinned: ["n3"], main: main, background: nil, order: ["old", "n3", "n1"]).map(\.sessionID)
        #expect(withPinned == ["old", "n1", "n2", "n4", "n5"])
    }

    /// GET /api/v1/assistant's `conversation_order` (left out when empty, and by a hub before it); PUT sends only the
    /// order, `[]` for activity time.
    @Test func theOrderDecodesAndWritesAlone() throws {
        func decode(_ json: String) throws -> APIClient.AssistantState {
            try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(json.utf8))
        }
        let none = try decode(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[]}"#)
        #expect(none.conversationOrder == nil)
        let some = try decode(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"conversation_order":["b","a"]}"#)
        #expect(some.conversationOrder == ["b", "a"])
        func body(_ b: APIClient.AssistantConfigBody) throws -> [String: Any] {
            try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(b)) as? [String: Any])
        }
        let move = try body(APIClient.AssistantConfigBody(conversationOrder: ["b", "a"]))
        #expect(move.count == 1 && move["conversation_order"] as? [String] == ["b", "a"])
        let reset = try body(APIClient.AssistantConfigBody(conversationOrder: []))
        #expect(reset.count == 1 && reset["conversation_order"] as? [String] == [])
        #expect(try body(APIClient.AssistantConfigBody(recentTaskChats: true))["conversation_order"] == nil)
    }
}

/// `ConversationArrange`: a move shows at once, writes go one at a time in the order asked, the newest move stays shown
/// until its own write settles, and a failed or unacknowledged write puts the hub's order back.
@MainActor
struct ConversationArrangeTests {
    /// A hub whose answers the test gives, one at a time, and what the writer kept of them.
    @MainActor final class Hub {
        var asked: [[String]] = []
        var kept: [[String]] = []
        private var answers: [CheckedContinuation<[String]?, Error>] = []

        func keep(_ order: [String]) { kept.append(order) }

        func put(_ order: [String]) async throws -> [String]? {
            asked.append(order)
            return try await withCheckedThrowingContinuation { answers.append($0) }
        }

        func answer(_ order: [String]?) { answers.removeFirst().resume(returning: order) }
        func fail() { answers.removeFirst().resume(throwing: URLError(.badServerResponse)) }
        var waiting: Int { answers.count }
    }

    private static let scope = "hub|"

    /// Lets the writes' tasks run until `done` holds (bounded).
    private func until(_ done: () -> Bool) async {
        for _ in 0..<1000 where !done() { await Task.yield() }
    }

    @Test func aMoveShowsAtOnceAndKeepsTheHubsAnswer() async throws {
        let arrange = ConversationArrange()
        let hub = Hub()
        let saving = Task { try await arrange.save([" b ", "a", "b"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { arrange.pending != nil } // the move is shown before the hub has answered
        #expect(arrange.shown(in: Self.scope, saved: ["a", "b"]) == [" b ", "a", "b"])
        #expect(arrange.shown(in: "other|", saved: ["x"]) == ["x"]) // another hub's or assistant's lists
        await until { hub.waiting == 1 }
        hub.answer(["b", "a"]) // the hub's normalized order
        #expect(try await saving.value == .saved)
        #expect(hub.kept == [["b", "a"]])
        #expect(arrange.pending == nil)
        #expect(arrange.shown(in: Self.scope, saved: ["b", "a"]) == ["b", "a"])
    }

    @Test func aFailedWriteShowsTheHubsOrderAgain() async {
        let arrange = ConversationArrange()
        let hub = Hub()
        let saving = Task { try await arrange.save(["b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { hub.waiting == 1 }
        hub.fail()
        await #expect(throws: URLError.self) { try await saving.value }
        #expect(hub.kept.isEmpty)
        #expect(arrange.shown(in: Self.scope, saved: ["a", "b"]) == ["a", "b"])
    }

    /// A hub before `conversation_order` answers without it: a move is not taken as saved; an empty order (activity
    /// time) is, since the hub leaves an empty one out.
    @Test func anAnswerWithoutTheOrderIsAnOldHub() async throws {
        let arrange = ConversationArrange()
        let hub = Hub()
        let move = Task { try await arrange.save(["b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { hub.waiting == 1 }
        hub.answer(nil)
        await #expect(throws: ConversationOrderUnsupported.self) { try await move.value }
        #expect(arrange.shown(in: Self.scope, saved: nil) == [])
        let reset = Task { try await arrange.save([], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { hub.waiting == 1 }
        hub.answer(nil)
        _ = try await reset.value
        #expect(hub.kept == [[]])
    }

    @Test func rapidMovesWriteOneAtATimeAndTheNewestStaysShown() async throws {
        let arrange = ConversationArrange()
        let hub = Hub()
        let first = Task { try await arrange.save(["b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { hub.waiting == 1 }
        let second = Task { try await arrange.save(["c", "b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { arrange.pending?.order == ["c", "b", "a"] }
        for _ in 0..<50 { await Task.yield() }
        #expect(hub.asked == [["b", "a"]]) // the second waits for the first's answer
        hub.answer(["b", "a"])
        _ = try await first.value
        // the older answer is kept as the hub's, but the newer move stays shown
        #expect(arrange.shown(in: Self.scope, saved: ["b", "a"]) == ["c", "b", "a"])
        await until { hub.waiting == 1 }
        #expect(hub.asked == [["b", "a"], ["c", "b", "a"]])
        hub.answer(["c", "b", "a"])
        _ = try await second.value
        #expect(hub.kept == [["b", "a"], ["c", "b", "a"]])
        #expect(arrange.pending == nil)
    }

    @Test func anOlderFailedWriteLeavesTheNewerMoveShown() async throws {
        let arrange = ConversationArrange()
        let hub = Hub()
        let first = Task { try await arrange.save(["b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { hub.waiting == 1 }
        let second = Task { try await arrange.save(["c", "b", "a"], in: Self.scope, put: hub.put, keep: hub.keep) }
        await until { arrange.pending?.order == ["c", "b", "a"] }
        hub.fail()
        #expect(try await first.value == .superseded) // nothing put back or said: the newer move writes the whole order
        #expect(arrange.shown(in: Self.scope, saved: ["a", "b"]) == ["c", "b", "a"])
        await until { hub.waiting == 1 }
        hub.answer(["c", "b", "a"])
        _ = try await second.value
        #expect(hub.kept == [["c", "b", "a"]])
        #expect(arrange.pending == nil)
    }
}
