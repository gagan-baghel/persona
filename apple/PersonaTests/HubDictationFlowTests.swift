import SwiftUI
import Testing
@testable import Persona

/// A held mic with the hub transcribing beside the device (`Dictation`, `ComposerHold`): the hub's words go into the
/// draft when it finishes; when the hub is not set up, fails or takes too long, the device's words do, and the draft is
/// never left waiting. The sample stands in for the device's recognizer (`-showDictationSample`), a fake socket for the
/// hub. Serialized: they share `RecordingMicrophone.shared`.
@MainActor @Suite(.serialized) struct HubDictationFlowTests {
    private static let mixed = "帮我 review 一下这个 PR" // i18n-ignore: what the hub hears in a mixed-language sentence

    @Test func aHeldMicKeepsTheHubsWords() async throws {
        let (dictation, socket) = Self.dictation(hub: true)
        defer { dictation.stop() }
        var text = "draft"
        let binding = Binding(get: { text }, set: { text = $0 })
        let hold = ComposerHold()
        hold.begin(dictation, text: binding, reduceMotion: true)
        let hub = try #require(socket)
        try await Self.waitUntil { hub.texts.first == HubDictationWire.start }
        hub.deliver(#"{"type":"ready"}"#)
        try await Self.waitUntil { hold.heard == "bang wo" } // the device's words until the hub has some
        hub.deliver(#"{"type":"interim","text":"帮我 review"}"#) // i18n-ignore
        try await Self.waitUntil { hold.heard == "帮我 review" } // i18n-ignore
        #expect(dictation.finishesOnHub)
        hold.finish(.keep, dictation, text: binding, reduceMotion: true)
        #expect(hold.transcribing && !hold.holding)
        #expect(text == "draft") // not yet: the last words are on their way
        try await Self.waitUntil { hub.texts.last == HubDictationWire.stop }
        hub.deliver(#"{"type":"sentence","text":"\#(Self.mixed)"}"#)
        hub.deliver(#"{"type":"done"}"#)
        try await Self.waitUntil { !hold.transcribing }
        #expect(text == "draft " + Self.mixed)
        #expect(!dictation.isListening)
    }

    /// The hub fails after it said something: the device's words go in, at once.
    @Test func aHubThatFailsLeavesTheDevicesWords() async throws {
        let (dictation, socket) = Self.dictation(hub: true)
        defer { dictation.stop() }
        var text = ""
        let binding = Binding(get: { text }, set: { text = $0 })
        let hold = ComposerHold()
        hold.begin(dictation, text: binding, reduceMotion: true)
        let hub = try #require(socket)
        try await Self.waitUntil { hub.texts.first == HubDictationWire.start }
        hub.deliver(#"{"type":"ready"}"#)
        hub.deliver(#"{"type":"interim","text":"帮我"}"#) // i18n-ignore
        try await Self.waitUntil { hold.heard == "帮我" } // i18n-ignore
        hub.deliver(#"{"type":"error","code":"upstream_unavailable"}"#)
        try await Self.waitUntil { hold.heard == "bang wo" }
        #expect(!dictation.finishesOnHub)
        hold.finish(.keep, dictation, text: binding, reduceMotion: true)
        #expect(!hold.transcribing)
        #expect(text == "bang wo")
    }

    /// The hub never finishes after the stop: the draft gets the device's words once the wait is over.
    @Test func aHubThatNeverFinishesIsNotWaitedForForever() async throws {
        let (dictation, socket) = Self.dictation(hub: true)
        defer { dictation.stop() }
        var text = ""
        let binding = Binding(get: { text }, set: { text = $0 })
        let hold = ComposerHold()
        hold.begin(dictation, text: binding, reduceMotion: true)
        let hub = try #require(socket)
        try await Self.waitUntil { hub.texts.first == HubDictationWire.start }
        hub.deliver(#"{"type":"ready"}"#)
        try await Self.waitUntil { hold.heard == "bang wo" }
        hold.finish(.keep, dictation, text: binding, reduceMotion: true)
        #expect(hold.transcribing)
        try await Self.waitUntil(seconds: HubDictationSession.finalWait + .seconds(2)) { !hold.transcribing }
        #expect(text == "bang wo")
        #expect(!dictation.isListening)
    }

    /// Slid away: nothing goes in, and the hub is told to drop it.
    @Test func aCancelledHoldTellsTheHub() async throws {
        let (dictation, socket) = Self.dictation(hub: true)
        defer { dictation.stop() }
        var text = "draft"
        let binding = Binding(get: { text }, set: { text = $0 })
        let hold = ComposerHold()
        hold.begin(dictation, text: binding, reduceMotion: true)
        let hub = try #require(socket)
        try await Self.waitUntil { hub.texts.first == HubDictationWire.start }
        hub.deliver(#"{"type":"ready"}"#)
        hub.deliver(#"{"type":"interim","text":"帮我"}"#) // i18n-ignore
        hold.finish(.cancel, dictation, text: binding, reduceMotion: true)
        #expect(text == "draft")
        #expect(hub.texts.last == HubDictationWire.cancel && hub.closed)
        #expect(!hold.transcribing && !dictation.isListening)
    }

    /// No hub dictation (not set up, kept on the device, an older hub): exactly as before, at once.
    @Test func withoutTheHubAHoldIsAsBefore() async throws {
        let (dictation, socket) = Self.dictation(hub: false)
        defer { dictation.stop() }
        #expect(socket == nil)
        var text = "draft"
        let binding = Binding(get: { text }, set: { text = $0 })
        let hold = ComposerHold()
        hold.begin(dictation, text: binding, reduceMotion: true)
        try await Self.waitUntil { hold.heard == "bang wo" }
        #expect(!dictation.finishesOnHub)
        hold.finish(.keep, dictation, text: binding, reduceMotion: true)
        #expect(text == "draft bang wo")
        #expect(!hold.transcribing)
    }

    /// The tapped mic's bar (■) waits for the hub's words too.
    @Test func theBarsStopKeepsTheHubsWords() async throws {
        let (dictation, socket) = Self.dictation(hub: true)
        defer { dictation.stop() }
        var heard = ""
        dictation.start(update: { heard = $0 }, failed: { _ in })
        let hub = try #require(socket)
        try await Self.waitUntil { hub.texts.first == HubDictationWire.start }
        hub.deliver(#"{"type":"ready"}"#)
        try await Self.waitUntil { heard == "bang wo" }
        let words = Task { await dictation.finish(settling: false) }
        try await Self.waitUntil { hub.texts.last == HubDictationWire.stop }
        hub.deliver(#"{"type":"sentence","text":"\#(Self.mixed)"}"#)
        hub.deliver(#"{"type":"done"}"#)
        #expect(await words.value == Self.mixed)
    }

    /// A dictation whose hub socket the test holds (`hub`), the sample "bang wo" standing in for the device's words.
    private static func dictation(hub: Bool) -> (Dictation, FakeVoiceSocket?) {
        let dictation = Dictation()
        dictation.sample = "bang wo"
        dictation.permission = { true }
        let socket = hub ? FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example/api/v1/assistant/dictation")!)) : nil
        var handed = false
        dictation.hubSocket = {
            defer { handed = true }
            return handed ? nil : socket
        }
        return (dictation, socket)
    }

    private static func waitUntil(seconds: Duration = .seconds(3), _ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + seconds
        while ContinuousClock.now < deadline {
            if condition() { return }
            try await Task.sleep(for: .milliseconds(10))
        }
        Issue.record("timed out")
        throw CancellationError()
    }
}
