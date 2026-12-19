import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Custom reordering for pinned Persona conversations (Directions, `leader_order`) and pinned Agent sessions
/// (`pins.sessions`) on Apple clients (#26887).
struct PinnedReorderTests {
    // MARK: - APIClient.AssistantConfigBody `leader_order`

    @Test func assistantConfigBodyEncodesLeaderOrderOnlyWhenPresent() throws {
        func body(_ value: APIClient.AssistantConfigBody) throws -> [String: Any] {
            try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(value)) as? [String: Any])
        }

        let ordered = try body(APIClient.AssistantConfigBody(leaderOrder: ["lead-b", "lead-a"]))
        #expect(ordered.count == 1)
        #expect(ordered["leader_order"] as? [String] == ["lead-b", "lead-a"])

        let empty = try body(APIClient.AssistantConfigBody(leaderOrder: []))
        #expect(empty.count == 1)
        #expect(empty["leader_order"] as? [String] == [])

        let omitted = try body(APIClient.AssistantConfigBody(timezone: "UTC"))
        #expect(omitted["leader_order"] == nil)
        #expect(omitted["timezone"] as? String == "UTC")

        let decoded = try JSON.decoder.decode(
            APIClient.AssistantState.self,
            from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/work","conversations":[],"leaders":["lead-b","lead-a"]}"#.utf8)
        )
        #expect(decoded.leaders == ["lead-b", "lead-a"])
    }

    // MARK: - Directions (`LeaderOrder`) pure logic

    @Test func leaderOrderDragAndStepRespectBoundsAndPreserveHiddenLeaders() throws {
        let shown = ["a", "b", "c"]
        let savedWithHidden = ["hidden-top", "a", "hidden-mid", "b", "c", "hidden-end"]

        // Drag "a" down past "b"
        let down = try #require(LeaderOrder.move(in: shown, from: [0], to: 2))
        #expect(down.from == "a" && down.to == "b")
        #expect(
            LeaderOrder.afterMove(shown, saved: savedWithHidden, from: down.from, to: down.to)
                == ["hidden-top", "b", "hidden-mid", "a", "c", "hidden-end"]
        )

        // Drag "c" up to top
        let up = try #require(LeaderOrder.move(in: shown, from: [2], to: 0))
        #expect(up.from == "c" && up.to == "a")
        #expect(
            LeaderOrder.afterMove(shown, saved: savedWithHidden, from: up.from, to: up.to)
                == ["hidden-top", "c", "hidden-mid", "a", "b", "hidden-end"]
        )

        // Menu steps preserve hidden leader slots
        #expect(
            LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "b", by: -1)
                == ["hidden-top", "b", "hidden-mid", "a", "c", "hidden-end"]
        )
        #expect(
            LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "b", by: 1)
                == ["hidden-top", "a", "hidden-mid", "c", "b", "hidden-end"]
        )

        // Boundaries, missing IDs, drop-in-place, and multi-offset drops are no-ops
        #expect(LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "a", by: -1) == nil)
        #expect(LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "c", by: 1) == nil)
        #expect(LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "gone", by: 1) == nil)
        #expect(LeaderOrder.afterStep(shown, saved: savedWithHidden, id: "b", by: 0) == nil)
        #expect(LeaderOrder.afterMove(shown, saved: savedWithHidden, from: "a", to: "a") == nil)
        #expect(LeaderOrder.afterMove(shown, saved: savedWithHidden, from: "gone", to: "a") == nil)
        #expect(LeaderOrder.move(in: shown, from: [1], to: 1) == nil)
        #expect(LeaderOrder.move(in: shown, from: [1], to: 2) == nil)
        #expect(LeaderOrder.move(in: shown, from: [0, 1], to: 3) == nil)
        #expect(LeaderOrder.move(in: shown, from: [9], to: 0) == nil)
    }

    @Test func leaderOrderMergeHiddenDeduplicatesAndIgnoresBlanks() {
        let merged = LeaderOrder.mergeHidden(
            visible: ["b", " ", "a", "b"],
            saved: ["a", "", "hidden-1", "b", "hidden-1", "hidden-2"]
        )
        #expect(merged == ["b", "hidden-1", "a", "hidden-2"])

        // Extra visible ID not yet in saved is still retained at the end
        let extra = LeaderOrder.mergeHidden(visible: ["c", "a"], saved: ["a", "hidden"])
        #expect(extra == ["c", "hidden", "a"])
    }

    @Test func sidebarDirectionsProjectionFollowsReorderedLeaders() throws {
        func makeSession(_ id: String) throws -> Session {
            let obj: [String: Any] = [
                "machine_id": "box", "session_id": id, "status": "idle", "state": "idle",
                "title": id, "assistant": true,
            ]
            return try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: obj))
        }
        let all = [try makeSession("main"), try makeSession("lead-a"), try makeSession("lead-b")]
        let main = all[0].key
        let ext = DirectionTree.Direction(id: "dir-ext", name: "External", external: true, machineID: "m", sessionID: "s")
        let initial = AssistantSidebarGroups.directions(
            all, leaders: ["lead-a", "hidden", "lead-b", "dir-ext"], main: main, outside: ["dir-ext": ext]
        )
        #expect(initial.map(\.id) == ["lead-a", "lead-b", "dir-ext"])

        let reordered = try #require(
            LeaderOrder.afterStep(initial.map(\.id), saved: ["lead-a", "hidden", "lead-b", "dir-ext"], id: "dir-ext", by: -1)
        )
        #expect(reordered == ["lead-a", "hidden", "dir-ext", "lead-b"])
        let after = AssistantSidebarGroups.directions(all, leaders: reordered, main: main, outside: ["dir-ext": ext])
        #expect(after.map(\.id) == ["lead-a", "dir-ext", "lead-b"])
    }

    // MARK: - PinsStore pure helpers & AgentListProjection ordering

    @Test func pinsStorePureHelpersPreserveHiddenPinsAndRejectInvalidMoves() {
        let full = ["m1/a", "m2/hidden", "m1/b", "m1/c"]
        let visible = ["m1/a", "m1/b", "m1/c"]

        #expect(PinsStore.moved(full, from: "m1/a", to: "m1/b") == ["m2/hidden", "m1/b", "m1/a", "m1/c"])
        #expect(PinsStore.moved(full, from: "m1/c", to: "m1/b") == ["m1/a", "m2/hidden", "m1/c", "m1/b"])
        #expect(PinsStore.moved(full, in: visible, from: [0], to: 3) == ["m2/hidden", "m1/b", "m1/c", "m1/a"])
        #expect(PinsStore.stepped(full, in: visible, key: "m1/b", by: -1) == ["m1/b", "m1/a", "m2/hidden", "m1/c"])
        #expect(PinsStore.stepped(full, in: visible, key: "m1/b", by: 1) == ["m1/a", "m2/hidden", "m1/c", "m1/b"])

        // No-ops / out-of-bounds
        #expect(PinsStore.moved(full, from: "m1/a", to: "m1/a") == nil)
        #expect(PinsStore.moved(full, from: "m1/missing", to: "m1/a") == nil)
        #expect(PinsStore.moved(full, from: "m1/a", to: "m1/missing") == nil)
        #expect(PinsStore.moved(full, in: visible, from: [1], to: 1) == nil)
        #expect(PinsStore.moved(full, in: visible, from: [1], to: 2) == nil)
        #expect(PinsStore.moved(full, in: visible, from: [0, 1], to: 2) == nil)
        #expect(PinsStore.moved(full, in: visible, from: [9], to: 0) == nil)
        #expect(PinsStore.stepped(full, in: visible, key: "m1/a", by: -1) == nil)
        #expect(PinsStore.stepped(full, in: visible, key: "m1/c", by: 1) == nil)
        #expect(PinsStore.stepped(full, in: visible, key: "m1/b", by: 0) == nil)
    }

    @Test func agentListProjectionPreservesReorderedPinnedAgents() throws {
        func makeAgent(_ id: String, updated: TimeInterval) throws -> Session {
            let obj: [String: Any] = [
                "machine_id": "m", "session_id": id, "status": "idle", "state": "idle",
                "title": id, "cwd": "/work/repo",
            ]
            var session = try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: obj))
            session.updatedAt = Date(timeIntervalSince1970: updated)
            return session
        }

        let sessions = [
            try makeAgent("s1", updated: 300),
            try makeAgent("s2", updated: 200),
            try makeAgent("s3", updated: 100),
            try makeAgent("unpinned", updated: 400),
        ]
        var settings = AgentListProjection.Settings()
        var initialPins = Pins()
        initialPins.sessions = ["m/s1", "m/s2", "m/s3"]
        settings.preferences[""] = .init(pins: initialPins, mutes: Pins())

        let before = AgentListProjection.build(.init(sessions: sessions, machines: [], settings: settings))
        #expect(before.pinnedAgents.map(\.sessionID) == ["s1", "s2", "s3"])
        #expect(before.unpinned.map(\.sessionID) == ["unpinned"])

        var reorderedPins = Pins()
        reorderedPins.sessions = ["m/s3", "m/s1", "m/s2"]
        settings.preferences[""] = .init(pins: reorderedPins, mutes: Pins())
        let after = AgentListProjection.build(.init(sessions: sessions, machines: [], settings: settings))
        #expect(after.pinnedAgents.map(\.sessionID) == ["s3", "s1", "s2"])
    }
}

/// Optimistic serialized persistence for Directions (`LeaderOrderArrange`, #26887).
@MainActor
struct LeaderOrderArrangeTests {
    @MainActor final class Hub {
        var asked: [[String]] = []
        var kept: [[String]] = []
        var saved: [String]
        private var answers: [CheckedContinuation<[String]?, Error>] = []

        init(saved: [String]) { self.saved = saved }

        func keep(_ order: [String]) {
            kept.append(order)
            saved = order
        }

        func put(_ order: [String]) async throws -> [String]? {
            asked.append(order)
            return try await withCheckedThrowingContinuation { answers.append($0) }
        }

        func answer(_ order: [String]?) { answers.removeFirst().resume(returning: order) }
        func fail() { answers.removeFirst().resume(throwing: URLError(.badServerResponse)) }
        var waiting: Int { answers.count }
    }

    private static let scope = "hub|"

    private func until(_ done: () -> Bool) async {
        for _ in 0..<1000 where !done() { await Task.yield() }
    }

    @Test func optimisticMoveShowsImmediatelyAndCalibratesWithHubAnswer() async throws {
        let arrange = LeaderOrderArrange()
        let hub = Hub(saved: ["a", "b"])
        let saving = Task {
            try await arrange.save(["b", "a"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { arrange.pending != nil }
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["b", "a"])
        #expect(arrange.shown(in: "other|", saved: ["x"]) == ["x"])
        await until { hub.waiting == 1 }
        // Hub returns authoritative leaders including a concurrently pinned "c"
        hub.answer(["b", "a", "c"])
        #expect(try await saving.value == .saved)
        #expect(hub.kept == [["b", "a", "c"]])
        #expect(arrange.pending == nil)
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["b", "a", "c"])
    }

    @Test func rapidMovesSerializeAndStaleAnswerNeverOverwritesNewerMove() async throws {
        let arrange = LeaderOrderArrange()
        let hub = Hub(saved: ["a", "b", "c"])
        let first = Task {
            try await arrange.save(["b", "a", "c"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { hub.waiting == 1 }
        let second = Task {
            try await arrange.save(["c", "b", "a"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { arrange.pending?.order == ["c", "b", "a"] }
        for _ in 0..<50 { await Task.yield() }
        #expect(hub.asked == [["b", "a", "c"]], "second write waits for the first")

        hub.answer(["b", "a", "c"])
        #expect(try await first.value == .saved)
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["c", "b", "a"], "newer optimistic move stays visible")

        await until { hub.waiting == 1 }
        #expect(hub.asked == [["b", "a", "c"], ["c", "b", "a"]])
        hub.answer(["c", "b", "a"])
        #expect(try await second.value == .saved)
        #expect(arrange.pending == nil)
        #expect(hub.saved == ["c", "b", "a"])
    }

    @Test func failedWriteRollsBackAndSupersededFailureDoesNotRollback() async throws {
        let arrange = LeaderOrderArrange()
        let hub = Hub(saved: ["a", "b", "c"])

        // Single failed write rolls back
        let single = Task {
            try await arrange.save(["b", "a", "c"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { hub.waiting == 1 }
        hub.fail()
        await #expect(throws: URLError.self) { try await single.value }
        #expect(arrange.pending == nil)
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["a", "b", "c"])

        // Older failed write superseded by newer move does not roll back or throw
        let first = Task {
            try await arrange.save(["b", "a", "c"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { hub.waiting == 1 }
        let second = Task {
            try await arrange.save(["c", "a", "b"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { arrange.pending?.order == ["c", "a", "b"] }
        hub.fail()
        #expect(try await first.value == .superseded)
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["c", "a", "b"])
        await until { hub.waiting == 1 }
        hub.answer(["c", "a", "b"])
        #expect(try await second.value == .saved)
        #expect(arrange.pending == nil)
    }

    @Test func olderHubIgnoringLeaderOrderRollsBackWithUnsupportedError() async {
        let arrange = LeaderOrderArrange()
        let hub = Hub(saved: ["a", "b"])

        // Case 1: older hub returns unchanged leaders
        let unchanged = Task {
            try await arrange.save(["b", "a"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { hub.waiting == 1 }
        hub.answer(["a", "b"])
        await #expect(throws: ConversationOrderUnsupported.self) { try await unchanged.value }
        #expect(arrange.pending == nil)
        #expect(arrange.shown(in: Self.scope, saved: hub.saved) == ["a", "b"])

        // Case 2: older hub omits leaders field completely
        let omitted = Task {
            try await arrange.save(["b", "a"], in: Self.scope, currentSaved: { hub.saved }, put: hub.put, keep: hub.keep)
        }
        await until { hub.waiting == 1 }
        hub.answer(nil)
        await #expect(throws: ConversationOrderUnsupported.self) { try await omitted.value }
        #expect(arrange.pending == nil)
    }
}

/// `PinsStore.movePin` / `stepPin`: optimistic update, bounds/no-op, failure rollback, and concurrency with `togglePin` (#26887).
@MainActor
struct PinsStoreReorderTests {
    private func store(_ hub: FakeHub, _ defaults: UserDefaults, errors: @escaping (Error) -> Void = { _ in }) -> PinsStore {
        PinsStore(deps: .init(api: { hub.client }, report: errors, defaults: defaults))
    }

    private func defaults() -> UserDefaults {
        let name = "PinsStoreReorderTests-\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    private func until(_ done: () -> Bool) async {
        for _ in 0..<100 where !done() { try? await Task.sleep(for: .milliseconds(10)) }
        try? await Task.sleep(for: .milliseconds(20))
    }

    nonisolated private static func sessions(_ req: LocalRequest) -> [String] {
        (req.body.flatMap { try? JSON.decoder.decode(Pins.self, from: $0) })?.sessions ?? []
    }

    @Test func movePinAndStepPinPersistOrderAndIgnoreOutOfBounds() async {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/pins", json: "{}")
        let d = defaults()
        let pins = store(hub, d)
        pins.togglePin(session: "m/c")
        pins.togglePin(session: "m/b")
        pins.togglePin(session: "m/a")
        #expect(pins.pins.sessions == ["m/a", "m/b", "m/c"])
        await until { hub.sent("PUT", "/api/v1/pins").count == 3 }

        // Out-of-bounds and unknown moves are no-ops and send no PUT
        #expect(!pins.movePin(session: "m/a", to: "m/a"))
        #expect(!pins.movePin(session: "m/missing", to: "m/a"))
        #expect(!pins.movePin(fromOffsets: [0], toOffset: 1))
        #expect(!pins.movePin(fromOffsets: [9], toOffset: 0))
        #expect(!pins.stepPin(session: "m/a", by: -1))
        #expect(!pins.stepPin(session: "m/c", by: 1))
        #expect(hub.sent("PUT", "/api/v1/pins").count == 3)

        // Drag m/a to the end
        #expect(pins.movePin(fromOffsets: [0], toOffset: 3))
        #expect(pins.pins.sessions == ["m/b", "m/c", "m/a"], "optimistic order applies immediately")
        await until { hub.sent("PUT", "/api/v1/pins").count == 4 }
        #expect(Self.sessions(hub.sent("PUT", "/api/v1/pins")[3]) == ["m/b", "m/c", "m/a"])
        #expect(store(hub, d).pins.sessions == ["m/b", "m/c", "m/a"], "persisted in UserDefaults cache")

        // Step m/a up one slot
        #expect(pins.stepPin(session: "m/a", by: -1))
        #expect(pins.pins.sessions == ["m/b", "m/a", "m/c"])
        await until { hub.sent("PUT", "/api/v1/pins").count == 5 }
        #expect(Self.sessions(hub.sent("PUT", "/api/v1/pins")[4]) == ["m/b", "m/a", "m/c"])
    }

    @Test func movePinRollsBackOnFailure() async {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/pins", json: "{}")
        let d = defaults()
        var errors: [Error] = []
        let pins = store(hub, d) { errors.append($0) }
        pins.togglePin(session: "m/b")
        pins.togglePin(session: "m/a")
        await until { hub.sent("PUT", "/api/v1/pins").count == 2 }
        #expect(pins.pins.sessions == ["m/a", "m/b"])

        hub.on("PUT", "/api/v1/pins") { _ in throw URLError(.timedOut) }
        #expect(pins.movePin(session: "m/a", to: "m/b"))
        #expect(pins.pins.sessions == ["m/b", "m/a"], "optimistic before failure")
        await until { !errors.isEmpty }
        #expect(pins.pins.sessions == ["m/a", "m/b"], "rolled back to last hub-accepted order")
        #expect(store(hub, d).pins.sessions == ["m/a", "m/b"], "cache rolled back too")
        #expect(errors.count == 1)
        #expect(errors.first is PinsStore.NotSaved)
    }

    @Test func movePinAndTogglePinSerializeSafelyWithoutRaces() async {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/pins", json: "{}")
        var errors: [Error] = []
        let pins = store(hub, defaults()) { errors.append($0) }
        pins.togglePin(session: "m/b")
        pins.togglePin(session: "m/a")
        await until { hub.sent("PUT", "/api/v1/pins").count == 2 }

        // Fire rapid move + toggle + move together: the wire order must strictly match invocation order,
        // and an earlier failure must not clobber a later succeeded write.
        hub.on("PUT", "/api/v1/pins") { req in
            if Self.sessions(req) == ["m/b", "m/a"] { throw APIError(status: 503, message: "busy") }
            return Data("{}".utf8)
        }
        #expect(pins.movePin(session: "m/a", to: "m/b")) // ["m/b", "m/a"] (fails 503)
        pins.togglePin(session: "m/c")                    // ["m/c", "m/b", "m/a"] (succeeds)
        #expect(pins.stepPin(session: "m/c", by: 1))      // ["m/b", "m/c", "m/a"] (succeeds)

        await until { hub.sent("PUT", "/api/v1/pins").count == 5 }
        let wireOrders = hub.sent("PUT", "/api/v1/pins").dropFirst(2).map(Self.sessions)
        #expect(wireOrders == [
            ["m/b", "m/a"],
            ["m/c", "m/b", "m/a"],
            ["m/b", "m/c", "m/a"],
        ])
        #expect(pins.pins.sessions == ["m/b", "m/c", "m/a"])
        #expect(errors.isEmpty, "later writes carried the full state and succeeded")
    }

    @Test func agentActionMenuEqualityTracksPinnedOrder() throws {
        let s = try JSON.decoder.decode(
            Session.self,
            from: Data(#"{"machine_id":"m","session_id":"s1","title":"Agent","cwd":"/work","status":"idle","state":"idle"}"#.utf8)
        )
        let handlers = AgentMenuHandlers()
        let facts = AgentActionFacts(session: s, pinned: true)
        let k1 = SessionKey(machineID: "m", sessionID: "s1")
        let k2 = SessionKey(machineID: "m", sessionID: "s2")
        let a = AgentActionMenu(facts: facts, pinnedOrder: [k1, k2], handlers: handlers)
        let b = AgentActionMenu(facts: facts, pinnedOrder: [k2, k1], handlers: handlers)
        let c = AgentActionMenu(facts: facts, pinnedOrder: [k1, k2], handlers: handlers)
        #expect(a == c)
        #expect(a != b)
    }
}
