import Foundation
import Testing

@testable import PersonaWire

@Suite struct QuestionReadsReporterTests {
    private typealias Conversation = QuestionReadsReporter.Conversation
    private let chat = Conversation(session: AgentRef(machine: MachineID("mac"), session: SessionID("main")))

    @Test func mergesHubReadsAndKeepsNewMarksWhileThePostIsInFlight() async throws {
        let hub = Hub()
        let reporter = QuestionReadsReporter(client: hub.client)
        let post = Gate()
        await hub.enqueue(.reads(["old", "old"]), for: .get)
        await hub.hold(post, for: .post)

        await reporter.open(chat, isActive: true)
        await reporter.waitForIdle(chat.session)
        let ids = readIDs(["old", "new", "new"])
        await reporter.markRead(ids, in: chat)
        await post.waitUntilStarted()
        let snapshot = try #require(await reporter.snapshot(for: chat.session))
        #expect(snapshot.ids == Set(ids))
        #expect(snapshot.since == JSON.parseDate("2026-11-01T09:00:00.123456Z"))
        await reporter.markRead(ids, in: chat)
        await post.complete(with: .ok)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts() == [["new"]])
    }

    @Test func waitsForTheGetAndDropsPendingIDsAlreadyOnTheHub() async {
        let hub = Hub()
        let load = Gate()
        await hub.hold(load, for: .get)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await load.waitUntilStarted()
        await reporter.markRead(readIDs(["exists", "new"]), in: chat)
        #expect(await reporter.snapshot(for: chat.session)?.ids == Set(readIDs(["exists", "new"])))
        #expect(await hub.posts().isEmpty)
        await load.complete(with: .reads(["exists"]))
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts() == [["new"]])
    }

    @Test func sendsAtMost200IDsPerBatchAndRetriesOnlyUnacknowledgedBatches() async throws {
        let hub = Hub()
        await hub.enqueue(.ok, for: .post)
        await hub.enqueue(.offline, for: .post)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        let ids = readIDs((0..<405).map { "q\($0)" })
        await reporter.markRead(ids, in: chat)
        await reporter.waitForIdle(chat.session)
        let first = await hub.posts()
        #expect(first.map(\.count) == [200, 200])
        #expect(await reporter.snapshot(for: chat.session)?.ids == Set(ids))

        // Even a repeated read is enough to retry the pending IDs.
        await reporter.markRead(Array(ids.prefix(1)), in: chat)
        await reporter.waitForIdle(chat.session)
        let all = await hub.posts()
        #expect(all.map(\.count) == [200, 200, 200, 5])
        let delivered = try #require(all.first) + Array(all.dropFirst(2).joined())
        #expect(Set(delivered) == Set(ids.map(\.rawValue)))
    }

    @Test func failedGetKeepsMarksForAFreshGetAndPostOnReopen() async {
        let hub = Hub()
        let load = Gate()
        await hub.hold(load, for: .get)
        await hub.enqueue(.status(503), for: .get)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await load.waitUntilStarted()
        await reporter.markRead(readIDs(["retained"]), in: chat)
        await load.complete(with: .offline)
        await reporter.waitForIdle(chat.session)

        await reporter.close(chat)
        let reopened = Conversation(session: chat.session)
        await reporter.open(reopened, isActive: true)
        await reporter.waitForIdle(chat.session)

        #expect(await hub.posts() == [["retained"]])
        #expect(await hub.calls.map(\.method) == [.get, .get, .get, .post])
    }

    @Test func reopenDropsReadsFromALostAcknowledgementAndRetriesTheRest() async {
        let hub = Hub()
        await hub.enqueue(.offline, for: .post)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await reporter.waitForIdle(chat.session)
        await reporter.markRead(readIDs(["delivered", "retained"]), in: chat)
        await reporter.waitForIdle(chat.session)

        await hub.enqueue(.reads(["delivered", "another-device"]), for: .get)
        await reporter.close(chat)
        await reporter.open(Conversation(session: chat.session), isActive: true)
        await reporter.waitForIdle(chat.session)

        #expect(await hub.posts().map(Set.init) == [["delivered", "retained"], ["retained"]])
        #expect(await reporter.snapshot(for: chat.session)?.ids == Set(readIDs(["delivered", "retained", "another-device"])))
    }

    @Test func workRequestedDuringAFailedPostGetsOneRetry() async {
        let hub = Hub()
        let post = Gate()
        await hub.hold(post, for: .post)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await reporter.markRead(readIDs(["first"]), in: chat)
        await post.waitUntilStarted()
        await reporter.markRead(readIDs(["later"]), in: chat)
        #expect(await hub.posts() == [["first"]])
        await post.complete(with: .offline)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts().map(Set.init) == [["first"], ["first", "later"]])
    }

    @Test func concurrentObservationsShareOnePostAndNeverSendAnIDASecondTime() async {
        let hub = Hub()
        let post = Gate()
        await hub.hold(post, for: .post)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await reporter.markRead(readIDs(["first"]), in: chat)
        await post.waitUntilStarted()
        await withTaskGroup(of: Void.self) { tasks in
            for index in 0..<40 {
                tasks.addTask {
                    await reporter.markRead(readIDs(["first", "next\(index % 10)"]), in: chat)
                }
            }
        }
        #expect(await hub.posts() == [["first"]])
        await post.complete(with: .ok)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts().map(\.count) == [1, 10])
        #expect(await Set(hub.posts().joined()) == Set(["first"] + (0..<10).map { "next\($0)" }))
    }

    @Test func sessionSwitchAndReopenFenceStaleViewEventsAndNetworkResults() async {
        let first = Conversation(session: AgentRef(machine: MachineID("one/two"), session: SessionID("three")))
        let second = Conversation(session: AgentRef(machine: MachineID("one"), session: SessionID("two/three")))
        let hub = Hub()
        let load = Gate()
        await hub.hold(load, for: .get)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(first, isActive: true)
        await load.waitUntilStarted()
        await reporter.markRead(readIDs(["first"]), in: first)

        await reporter.open(second, isActive: true)
        await reporter.markRead(readIDs(["stale"]), in: first)
        await reporter.markRead(readIDs(["second"]), in: second)
        await reporter.waitForIdle(second.session)
        await load.complete(with: .reads(["remote-first"]))
        await reporter.waitForIdle(first.session)
        #expect(await reporter.snapshot(for: second.session)?.ids == Set(readIDs(["second"])))
        #expect(await hub.posts() == [["second"]])

        let reopened = Conversation(session: first.session)
        await reporter.open(reopened, isActive: true)
        await reporter.close(first)
        await reporter.setConversationActive(false, for: first)
        await reporter.markRead(readIDs(["stale"]), in: first)
        await reporter.waitForIdle(first.session)
        #expect(await reporter.snapshot(for: first.session)?.ids == Set(readIDs(["first", "remote-first"])))
        let requests = await hub.calls.filter { $0.method == .post }
        #expect(requests.map(\.percentEncodedPath) == [
            "/api/v1/sessions/one/two%2Fthree/question-reads", "/api/v1/sessions/one%2Ftwo/three/question-reads",
        ])
        #expect(requests.compactMap(\.body?.ids) == [["second"], ["first"]])
    }

    @Test func inactiveChatRejectsNewMarksAndPausesTheRemainingBatches() async {
        let hub = Hub()
        let post = Gate()
        await hub.hold(post, for: .post)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: false)
        await reporter.markRead(readIDs(["background"]), in: chat)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.calls.isEmpty)

        await reporter.setConversationActive(true, for: chat)
        let ids = readIDs((0..<201).map { "q\($0)" })
        await reporter.markRead(ids, in: chat)
        await post.waitUntilStarted()
        await reporter.setConversationActive(false, for: chat)
        await reporter.markRead(readIDs(["background"]), in: chat)
        await post.complete(with: .ok)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts().map(\.count) == [200])
        #expect(await reporter.snapshot(for: chat.session)?.ids == Set(ids))

        await reporter.setConversationActive(true, for: chat)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.posts().map(\.count) == [200, 1])
    }

    @Test(arguments: [404, 405], [QuestionReadsClient.Method.get, .post])
    func unsupportedRouteBecomesLocalOnlyAcrossMarksAndReopens(status: Int, method: QuestionReadsClient.Method) async {
        let hub = Hub()
        await hub.enqueue(.status(status), for: method)
        let reporter = QuestionReadsReporter(client: hub.client)
        await reporter.open(chat, isActive: true)
        await reporter.markRead(readIDs(["local"]), in: chat)
        await reporter.waitForIdle(chat.session)
        let before = await hub.calls.map(\.method)
        #expect(before == (method == .get ? [.get] : [.get, .post]))
        #expect(await reporter.snapshot(for: chat.session)?.since != nil)
        #expect(await reporter.snapshot(for: chat.session)?.isLocalOnly == true)

        let reopened = Conversation(session: chat.session)
        await reporter.close(chat)
        await reporter.open(reopened, isActive: true)
        await reporter.markRead(readIDs(["still-local"]), in: reopened)
        await reporter.waitForIdle(chat.session)
        #expect(await hub.calls.map(\.method) == before)
        #expect(await reporter.snapshot(for: chat.session)?.ids == Set(readIDs(["local", "still-local"])))

        let other = Conversation(session: AgentRef(machine: MachineID("other"), session: SessionID("main")))
        await reporter.open(other, isActive: true)
        await reporter.markRead(readIDs(["syncs"]), in: other)
        await reporter.waitForIdle(other.session)
        #expect(await hub.posts().last == ["syncs"])
    }
}

private func readIDs(_ ids: [String]) -> [QuestionReadID] {
    ids.compactMap(QuestionReadID.init)
}

private enum Reply: Sendable {
    case reads([String]), ok, offline, status(Int)

    func data() throws -> Data {
        switch self {
        case .reads(let ids):
            return try JSONSerialization.data(withJSONObject: ["since": "2026-11-01T09:00:00.123456Z", "ids": ids])
        case .ok:
            return Data(#"{"ok":true}"#.utf8)
        case .offline:
            throw URLError(.notConnectedToInternet)
        case .status(let status):
            throw QuestionReadsClient.HTTPFailure(status: status)
        }
    }
}

private actor Hub {
    private enum Plan {
        case reply(Reply), hold(Gate)
    }

    private var plans: [QuestionReadsClient.Method: [Plan]] = [:]
    private(set) var calls: [QuestionReadsClient.Request] = []

    nonisolated var client: QuestionReadsClient {
        QuestionReadsClient { try await self.send($0) }
    }

    func enqueue(_ reply: Reply, for method: QuestionReadsClient.Method) {
        plans[method, default: []].append(.reply(reply))
    }

    func hold(_ gate: Gate, for method: QuestionReadsClient.Method) {
        plans[method, default: []].append(.hold(gate))
    }

    func posts() -> [[String]] {
        calls.compactMap(\.body?.ids)
    }

    private func send(_ request: QuestionReadsClient.Request) async throws -> Data {
        calls.append(request)
        guard plans[request.method]?.isEmpty == false else {
            return try (request.method == .get ? Reply.reads([]) : .ok).data()
        }
        switch plans[request.method]?.removeFirst() {
        case .reply(let reply): return try reply.data()
        case .hold(let gate): return try await gate.suspend().data()
        case nil: preconditionFailure("A queued response disappeared")
        }
    }
}

/// Lets a test interleave actor calls while the network is suspended, without wall-clock sleeps.
private actor Gate {
    private var start: CheckedContinuation<Void, Never>?
    private var finish: CheckedContinuation<Reply, Never>?

    func waitUntilStarted() async {
        guard finish == nil else { return }
        await withCheckedContinuation { start = $0 }
    }

    func suspend() async -> Reply {
        await withCheckedContinuation {
            finish = $0
            start?.resume()
            start = nil
        }
    }

    func complete(with reply: Reply) {
        finish?.resume(returning: reply)
        finish = nil
    }
}
