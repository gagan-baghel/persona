import Foundation
import Testing
@testable import Persona

@MainActor struct ChatReadingCheckpointTests {
    private let session = SessionKey(machineID: "example", sessionID: "test")
    private var scope: ChatReadingCheckpoint.Scope { .init(session: session, history: "current", clearFloor: 8) }
    private let first = ChatLine.row(.user(RebuildTests.item(10, "user", .text, text: "First")))
    private let second = ChatLine.row(.user(RebuildTests.item(11, "user", .text, text: "Second")))

    @Test func visibleIDsAndCommittedOrderBothUpdateTheAnchor() throws {
        var reading = ChatReadingCheckpoint()
        let day = ChatLine.day(.distantPast)
        let feed = ChatLine.feed(FeedItem(id: "card", conversation: "test", at: .distantPast, kind: .task, ref: nil, body: nil))
        var call = RebuildTests.item(5, "assistant", .toolUse, tool: "call")
        call.toolName = "phone_calendar_create_event"
        let result = RebuildTests.item(6, "user", .toolResult, text: #"{"id":"event"}"#)
        let quick = try ChatLine.quick(#require(QuickResult(ToolCall(use: call, result: result))))
        let visible = [quick.id, second.id, "failed-bubble", day.id, feed.id, first.id]
        reading.commit([day, feed, quick, first, second], scope: scope, style: .assistant, visible: visible)
        #expect(reading.top == first.id)
        reading.updateVisible([second.id, day.id])
        #expect(reading.top == second.id)
        reading.commit([second, first], scope: scope, style: .assistant, visible: visible)
        #expect(reading.top == second.id)
        reading.updateVisible(["failed-bubble"])
        #expect(reading.top == nil)
    }

    @Test func repeatedDeparturesAndLoadingWindowsPreserveTheCheckpoint() {
        var reading = ChatReadingCheckpoint()
        reading.commit([first], scope: scope, style: .dev, visible: [first.id])
        reading.beginVisit()
        #expect(reading.leave(scope: scope, nearNewest: false, landing: false) == .line(first.id, history: scope.history))
        #expect(reading.leave(scope: scope, nearNewest: true, landing: false) == nil)
        reading.beginVisit()
        #expect(reading.leave(scope: scope, nearNewest: true, landing: true) == nil)
        reading.beginVisit()
        #expect(reading.leave(scope: nil, nearNewest: true, landing: false) == nil)
        reading.beginVisit()
        let cleared = ChatReadingCheckpoint.Scope(session: session, history: "new", clearFloor: 20)
        #expect(reading.leave(scope: cleared, nearNewest: false, landing: false) == nil)
        reading.commit([first], scope: nil, style: .assistant, visible: [first.id])
        reading.beginVisit()
        #expect(reading.leave(scope: scope, nearNewest: false, landing: false) == nil)
    }

    @Test func hidingPreClearHistoryWaitsForTheNewBlocks() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let store = ChatStore(key: session, cacheFolder: folder)
        let span = ItemSpan(history: "current", from: nil, to: 10, clearFloorSeq: 8)
        store.apply([RebuildTests.item(10, "user", .text, text: "After")], span: span, backlog: true, hasMore: false)
        while store.isRebuilding { try await Task.sleep(for: .milliseconds(10)) }
        #expect(ChatReadingCheckpoint.Scope.current(in: store) == scope)
        let older = RebuildTests.item(4, "user", .text, text: "Before")
        store.appendEarlierHistory(.init(items: [older], hasMore: false, history: "current", clearFloorSeq: 8), requestedBefore: 9)
        while store.isRebuilding { try await Task.sleep(for: .milliseconds(10)) }
        #expect(ChatReadingCheckpoint.Scope.current(in: store) == nil)
        store.hideEarlierHistory()
        #expect(!store.showingEarlierHistory && store.blocksWindow.firstSequence == 4)
        #expect(ChatReadingCheckpoint.Scope.current(in: store) == nil)
        while store.isRebuilding { try await Task.sleep(for: .milliseconds(10)) }
        #expect(ChatReadingCheckpoint.Scope.current(in: store) == scope)
    }

    @Test func legacyPositionsBelongOnlyToTheDefaultGroup() throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let legacy = "chat.read.example/test"
        let other = SessionKey(group: "other", machineID: session.machineID, sessionID: session.sessionID)
        let scoped = ChatReadingCheckpoint.storageKey(other)
        #expect(ChatReadingCheckpoint.storageKey(session) == legacy)
        defaults.set(first.id, forKey: legacy)
        #expect(defaults.string(forKey: scoped) == nil)
        ChatReadingCheckpoint.Position.line(second.id, history: "current").save(to: defaults, key: scoped)
        #expect(defaults.string(forKey: legacy) == first.id)
        #expect(defaults.dictionary(forKey: scoped)?["line"] as? String == second.id)
        ChatReadingCheckpoint.Position.newest.save(to: defaults, key: scoped)
        #expect(defaults.string(forKey: legacy) == first.id)
        defaults.set(["history": "current", "line": first.id], forKey: legacy)
        #expect(defaults.dictionary(forKey: scoped) == nil)
    }

    @Test func newestRemovesTheSavedLineAndColdReadersKeepBothFormats() throws {
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let key = "chat.read.example/test"
        var reading = ChatReadingCheckpoint()
        let original = ChatReadingCheckpoint.Scope(session: session, history: "current", clearFloor: nil)
        for window in [original, scope] {
            reading.commit([first, second], scope: window, style: .assistant, visible: [second.id])
            reading.beginVisit()
            let position = reading.leave(scope: window, nearNewest: false, landing: false)
            try #require(position).save(to: defaults, key: key)
            if window == original { #expect(UserDefaults(suiteName: suite)?.string(forKey: key) == second.id) }
        }
        let saved = UserDefaults(suiteName: suite)?.dictionary(forKey: key) as? [String: String]
        #expect(ChatStore.restoreReadingLine(history: scope.history, savedHistory: saved?["history"], line: saved?["line"]) == second.id)
        #expect(ChatStore.restoreReadingLine(history: "retired", savedHistory: saved?["history"], line: saved?["line"]) == nil)
        reading.beginVisit()
        let latest = reading.leave(scope: scope, nearNewest: true, landing: false)
        try #require(latest).save(to: defaults, key: key)
        #expect(defaults.object(forKey: key) == nil)
    }
}
