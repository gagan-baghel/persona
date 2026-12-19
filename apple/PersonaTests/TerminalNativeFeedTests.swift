import Foundation
import PersonaTerminalVT
import Testing
@testable import Persona

@MainActor
struct TerminalNativeFeedTests {
    private let key = SessionKey(machineID: "m", sessionID: "s")
    private let esc = "\u{1B}"

    @Test func preferenceIsLocalAndOffUnlessOptedIn() throws {
        let suite = "terminal-native-tests-\(UUID())"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let preference = StoredValue(wrappedValue: false, TerminalPrefs.nativeVT, store: defaults)

        #expect(!TerminalPrefs.nativeVTRequested(stored: preference.wrappedValue, arguments: []))
        #expect(TerminalPrefs.nativeVTRequested(stored: preference.wrappedValue, arguments: ["--terminal-vt-native"]))
        #expect(!TerminalPrefs.nativeVTRequested(stored: preference.wrappedValue, arguments: ["--terminal-vt-shadow"]))
        preference.wrappedValue = true
        #expect(defaults.bool(forKey: TerminalPrefs.nativeVT))
        #expect(TerminalPrefs.nativeVTRequested(stored: preference.wrappedValue, arguments: []))
    }

    @Test func engineChangesOnlyOnFullFramesAndLegacyStillRunsShadow() {
        var nativeCreations = 0
        var shadowCreations = 0
        let feed = TerminalFeed(key: key, makeNativeEngine: { cols, rows in
            nativeCreations += 1
            return try TerminalVT(cols: cols, rows: rows)
        }, shadowEnabled: true, makeShadowEngine: { cols, rows in
            shadowCreations += 1
            return try TerminalVT(cols: cols, rows: rows)
        }, emitShadowMetrics: { _ in })

        #expect(apply("legacy", to: feed, seq: 1, full: true) == .applied)
        #expect(feed.content.liveDamage == nil)
        feed.wantsNativeVT = true
        #expect(apply(" still", to: feed, seq: 2, full: false) == .applied)
        #expect(nativeCreations == 0 && shadowCreations == 1)
        #expect(text(feed)[0] == "legacy still")

        #expect(apply("native", to: feed, seq: 3, full: true) == .applied)
        #expect(feed.content.liveDamage?.rows == .full)
        feed.wantsNativeVT = false
        #expect(apply(" ok", to: feed, seq: 4, full: false) == .applied)
        #expect(nativeCreations == 1 && shadowCreations == 1)
        #expect(text(feed)[0] == "native ok")

        #expect(apply("back", to: feed, seq: 5, full: true) == .applied)
        #expect(nativeCreations == 1 && shadowCreations == 2)
        #expect(feed.content.liveDamage == nil)
        #expect(text(feed)[0] == "back")
    }

    @Test(arguments: [Failure.create, .feed, .snapshot])
    func wholeFrameFailureReplaysTheOriginalBytesOnLegacy(_ failure: Failure) {
        var failures = 0
        var creations = 0
        let feed = TerminalFeed(key: key, nativeVTEnabled: true, makeNativeEngine: { cols, rows in
            creations += 1
            if failure == .create { throw failure }
            let engine = try FailingEngine(cols: cols, rows: rows)
            engine.failure = failure
            return engine
        }, recordNativeFailure: { failures += 1 }, shadowEnabled: false)

        #expect(apply("whole", to: feed, seq: 1, full: true) == .applied)
        #expect(text(feed)[0] == "whole" && feed.content.liveDamage == nil)
        #expect(apply(" frame", to: feed, seq: 2, full: false) == .applied)
        #expect(text(feed)[0] == "whole frame")
        #expect(apply("fresh", to: feed, seq: 3, full: true) == .applied)
        #expect(failures == 1 && creations == 1)
    }

    @Test(arguments: [Failure.feed, .snapshot, .resize])
    func liveFailureDropsTheHandleAndRequiresAFullLegacyFrame(_ failure: Failure) throws {
        var failures = 0
        var creations = 0
        weak var created: FailingEngine?
        let feed = TerminalFeed(key: key, nativeVTEnabled: true, makeNativeEngine: { cols, rows in
            creations += 1
            let engine = try FailingEngine(cols: cols, rows: rows)
            created = engine
            return engine
        }, recordNativeFailure: { failures += 1 }, shadowEnabled: false)

        #expect(apply("native", to: feed, seq: 1, full: true) == .applied)
        let previous = feed.content
        try #require(created != nil)
        created?.failure = failure
        let cols = failure == .resize ? 18 : 12
        #expect(apply("dropped", to: feed, seq: 2, full: false, cols: cols) == .gap)
        #expect(created == nil && failures == 1)
        #expect(feed.content == previous)
        #expect(apply("stale", to: feed, seq: 3, full: false) == .gap)
        #expect(apply("recovered", to: feed, seq: 4, full: true) == .applied)
        #expect(text(feed)[0] == "recovered" && feed.content.liveDamage == nil)
        #expect(failures == 1 && creations == 1)
    }

    @Test func altScreenRedrawsNeverEnterScrollback() {
        let feed = TerminalFeed(key: key, nativeVTEnabled: true)
        feed.setGrid(TerminalGridSize(cols: 12, rows: 4), nil)
        feed.controlChanged("active", why: nil)
        #expect(apply("one\r\ntwo\r\nthree\r\nfour", to: feed, seq: 1, full: true) == .applied)
        let beforeEnter = feed.screen
        #expect(apply("\(esc)[?1049h\(esc)[1;1Htwo\r\nthree\r\nfour\r\nfive", to: feed, seq: 2, full: false) == .applied)
        #expect(TerminalGrid.scrolled(from: beforeEnter, to: feed.screen) == 1)
        #expect(feed.isAltScreen && feed.scrollback.isEmpty)
        #expect(feed.content.liveDamage?.rows == .full)

        let beforeAltRedraw = feed.screen
        #expect(apply("\(esc)[1;1Hthree\(esc)[2;1Hfour \(esc)[3;1Hfive\(esc)[4;1Hsix ",
                      to: feed, seq: 3, full: false) == .applied)
        #expect(TerminalGrid.scrolled(from: beforeAltRedraw, to: feed.screen) == 1)
        #expect(feed.isAltScreen && feed.scrollback.isEmpty)
        #expect(feed.content.liveDamage?.rows == .full)

        #expect(apply("\(esc)[?1049l", to: feed, seq: 4, full: false) == .applied)
        #expect(!feed.isAltScreen && feed.scrollback.isEmpty)
        #expect(feed.content.liveDamage?.rows == .full)
        #expect(text(feed) == ["one", "two", "three", "four"])
        #expect(apply("\r\nfive", to: feed, seq: 5, full: false) == .applied)
        #expect(feed.scrollback.map(TerminalGrid.plain) == ["one"])
    }

    @Test func partialSnapshotsKeepLinksAndAdvanceGenerationForCursorOnlyFrames() throws {
        let feed = TerminalFeed(key: key, nativeVTEnabled: true)
        let url = "https://example.com/docs"
        #expect(apply("\(esc)]8;;\(url)\(esc)\\中\(esc)]8;;\(esc)\\ ok", to: feed, seq: 1, full: true) == .applied)
        let first = try #require(feed.content.liveDamage)
        #expect(first.rows == .full)
        #expect(feed.screen[0][0].style.link == url && feed.screen[0][0].width == 2)
        #expect(feed.screen[0][1].width == 0 && feed.screen[0][3].style.link == nil)

        #expect(apply("\(esc)[2;1Hsecond", to: feed, seq: 2, full: false) == .applied)
        let second = try #require(feed.content.liveDamage)
        #expect(second.generation == first.generation + 1 && second.rows == .partial([0, 1]))
        #expect(feed.screen[0][0].style.link == url)

        #expect(apply("\(esc)[2;2H", to: feed, seq: 3, full: false) == .applied)
        let third = try #require(feed.content.liveDamage)
        #expect(third.generation == second.generation + 1 && third.rows == TerminalRowDamage.none)
        #expect(feed.cursor?.row == 1 && feed.cursor?.col == 1)
    }

    @Test func aLiveResizePublishesWholeDamageAndContinuesInOrder() {
        let feed = TerminalFeed(key: key, nativeVTEnabled: true)
        #expect(apply("first", to: feed, seq: 1, full: true) == .applied)
        #expect(apply("\(esc)[2;1Hsecond", to: feed, seq: 2, full: false, cols: 18, rows: 5) == .applied)
        #expect(feed.cols == 18 && feed.screen.count == 5)
        #expect(feed.content.liveDamage?.rows == .full)
        #expect(text(feed).prefix(2).elementsEqual(["first", "second"]))
        #expect(apply("ignored", to: feed, seq: 2, full: false, cols: 18, rows: 5) == .duplicate)
        #expect(apply("late", to: feed, seq: 4, full: false, cols: 18, rows: 5) == .gap)
        #expect(apply("fresh", to: feed, seq: 5, full: true, cols: 18, rows: 5) == .applied)
        #expect(feed.content.liveDamage?.rows == .full)
        #expect(text(feed)[0] == "fresh")
    }

    private func apply(_ text: String, to feed: TerminalFeed, seq: Int, full: Bool, cols: Int = 12, rows: Int = 4) -> TerminalFeed.FrameResult {
        feed.apply(epoch: "e", seq: seq, full: full, cols: cols, rows: rows, data: Data(text.utf8))
    }

    private func text(_ feed: TerminalFeed) -> [String] { feed.screen.map(TerminalGrid.plain) }

    enum Failure: Error { case create, feed, snapshot, resize }

    private final class FailingEngine: TerminalNativeEngine {
        var failure: Failure?
        private let terminal: TerminalVT

        init(cols: Int, rows: Int) throws { terminal = try TerminalVT(cols: cols, rows: rows) }

        func feed(_ data: Data) throws {
            if failure == .feed { throw Failure.feed }
            try terminal.feed(data)
        }

        func resize(cols: Int, rows: Int) throws {
            if failure == .resize { throw Failure.resize }
            try terminal.resize(cols: cols, rows: rows)
        }

        func snapshot(ackClean: Bool) throws -> TerminalVTSnapshot {
            if failure == .snapshot { throw Failure.snapshot }
            return try terminal.snapshot(ackClean: ackClean)
        }
    }
}
