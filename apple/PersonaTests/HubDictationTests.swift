import Foundation
import Testing
@testable import Persona

/// The hub's dictation socket on the app's side (`HubDictationWire`, `HubDictationSession`): when it is used, what it
/// sends, how its audio is cut, and that whatever the hub does, a dictation ends in bounded time with words to keep.
@MainActor struct HubDictationTests {
    // MARK: Readiness

    @Test func goesToTheHubOnlyWhenTheHubSaysItIsReady() {
        #expect(HubDictationWire.available(mode: "auto", ready: true))
        #expect(HubDictationWire.available(mode: "hub", ready: true))
        #expect(!HubDictationWire.available(mode: "device", ready: true)) // the owner keeps it on the device
        #expect(!HubDictationWire.available(mode: "auto", ready: false)) // no speech service set up, or failing
        #expect(!HubDictationWire.available(mode: "auto", ready: nil))
        #expect(!HubDictationWire.available(mode: nil, ready: true)) // a hub from before hub dictation
    }

    @Test func readsTheHubsDictationSettings() throws {
        let json = #"{"machine_id":"m","launcher":"claude","cwd":"/","conversations":[],"dictation_transcription_mode":"auto","dictation_transcription_extension":"openai-speech/openai","dictation_transcription_ready":true}"#
        let state = try JSONDecoder().decode(APIClient.AssistantState.self, from: Data(json.utf8))
        #expect(state.dictationTranscriptionMode == "auto")
        #expect(state.dictationTranscriptionExtension == "openai-speech/openai")
        #expect(state.dictationTranscriptionReady == true)
        let older = try JSONDecoder().decode(APIClient.AssistantState.self,
                                             from: Data(#"{"machine_id":"m","launcher":"claude","cwd":"/","conversations":[]}"#.utf8))
        #expect(older.dictationTranscriptionMode == nil && older.dictationTranscriptionReady == nil)
    }

    // MARK: Frames

    /// No language: the service detects it, so Chinese and English in one sentence stay as said.
    @Test func startsWithoutALanguage() throws {
        let start = try #require(try JSONSerialization.jsonObject(with: Data(HubDictationWire.start.utf8)) as? [String: Any])
        #expect(start["type"] as? String == "start")
        #expect(start["lang"] == nil)
    }

    @Test func readsTheHubsFrames() {
        #expect(HubDictationWire.event(#"{"type":"ready"}"#) == .ready)
        #expect(HubDictationWire.event(#"{"type":"interim","text":"帮我"}"#) == .interim("帮我")) // i18n-ignore
        #expect(HubDictationWire.event(#"{"type":"sentence","text":"review PR"}"#) == .sentence("review PR"))
        #expect(HubDictationWire.event(#"{"type":"done"}"#) == .done)
        #expect(HubDictationWire.event(#"{"type":"error","code":"upstream_busy"}"#) == .error("upstream_busy"))
        #expect(HubDictationWire.event(#"{"type":"error"}"#) == .error("upstream_failed"))
        #expect(HubDictationWire.event(#"{"type":"usage","seconds":3}"#) == .other)
        #expect(HubDictationWire.event("not json") == .other)
    }

    @Test func joinsSentencesAsTheyAreWritten() {
        #expect(HubDictationWire.joined("Open the", "README") == "Open the README")
        #expect(HubDictationWire.joined("帮我看看", "README") == "帮我看看README") // i18n-ignore
        #expect(HubDictationWire.joined("好的。", "继续") == "好的。继续") // i18n-ignore
        #expect(HubDictationWire.joined("", "a") == "a")
        #expect(HubDictationWire.joined("a", "") == "a")
    }

    @Test func aTranscriptIsItsSentencesThenTheOneBeingSpoken() {
        var t = HubDictationTranscript()
        #expect(t.take(.interim("帮我 review")) == true) // i18n-ignore
        #expect(t.text == "帮我 review") // i18n-ignore
        #expect(t.take(.sentence("帮我 review 一下这个 PR。")) == true) // i18n-ignore
        #expect(t.take(.interim("然后 merge")) == true) // i18n-ignore
        #expect(t.text == "帮我 review 一下这个 PR。然后 merge") // i18n-ignore
        #expect(t.take(.sentence("  ")) == true) // an empty sentence only ends the interim
        #expect(t.text == "帮我 review 一下这个 PR。") // i18n-ignore
        #expect(t.take(.ready) == false)
    }

    // MARK: Audio

    /// Held until ready, then sent in as few frames as the hub takes; then a tenth of a second at a time.
    @Test func holdsTheAudioUntilReadyThenStreamsIt() {
        var f = HubDictationFrames()
        #expect(f.take(Data(count: 100_000)).isEmpty)
        let backlog = f.open()
        #expect(backlog.map(\.count) == [HubDictationWire.frameMost, 100_000 - HubDictationWire.frameMost])
        #expect(f.take(Data(count: 3000)).isEmpty)
        #expect(f.take(Data(count: 3000)).map(\.count) == [HubDictationWire.frameBytes])
        #expect(f.drain().map(\.count) == [2800])
        #expect(f.sent == 100_000 + 6000)
        #expect(f.drain().isEmpty)
    }

    /// The hub refuses an odd frame, a frame over 64 KiB and more than five minutes: none is ever sent.
    @Test func neverSendsWhatTheHubRefuses() {
        var f = HubDictationFrames()
        #expect(f.take(Data(count: HubDictationWire.backlogMost + 5000)).isEmpty) // the rest of a slow start is dropped
        let backlog = f.open()
        #expect(backlog.reduce(0) { $0 + $1.count } == HubDictationWire.backlogMost)
        var all = backlog
        for _ in 0..<1000 { all += f.take(Data(count: 64_001)) }
        all += f.drain()
        #expect(all.allSatisfy { $0.count % 2 == 0 && $0.count <= HubDictationWire.frameMost && !$0.isEmpty })
        #expect(f.sent == HubDictationWire.sessionMost)
        #expect(all.reduce(0) { $0 + $1.count } == HubDictationWire.sessionMost)
    }

    // MARK: Which words

    @Test func showsTheHubsWordsOnceItHasSome() {
        #expect(HubDictationChoice.shown(hub: "", hubWorking: true, device: "bang wo") == "bang wo")
        #expect(HubDictationChoice.shown(hub: "帮我 review", hubWorking: true, device: "bang wo") == "帮我 review") // i18n-ignore
        #expect(HubDictationChoice.shown(hub: "帮我 review", hubWorking: false, device: "bang wo") == "bang wo") // i18n-ignore
    }

    @Test func keepsTheHubsWordsOnlyWhenItFinished() {
        let hub = "帮我 review 一下这个 PR" // i18n-ignore
        #expect(HubDictationChoice.kept(hub: hub, hubFinished: true, device: "bang wo") == hub)
        #expect(HubDictationChoice.kept(hub: hub, hubFinished: false, device: "bang wo") == "bang wo") // failed or too slow
        #expect(HubDictationChoice.kept(hub: "", hubFinished: true, device: "bang wo") == "bang wo") // the hub heard nothing
        #expect(HubDictationChoice.kept(hub: hub, hubFinished: false, device: "") == hub) // better than nothing
    }

    // MARK: Session

    @Test func aSessionStreamsAndFinishesWithTheHubsWords() async throws {
        let socket = FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example/api/v1/assistant/dictation")!))
        var changes = 0
        let session = HubDictationSession(socket: socket) { changes += 1 }
        session.open()
        #expect(socket.texts == [HubDictationWire.start])
        session.uplink.push(Data(count: 6400)) // spoken before the hub was ready: held
        #expect(socket.audio.isEmpty)
        socket.deliver(#"{"type":"ready"}"#)
        #expect(session.state == .live)
        #expect(socket.audio.map(\.count) == [6400])
        socket.deliver(#"{"type":"sentence","text":"帮我 review 一下这个 PR"}"#) // i18n-ignore
        #expect(session.text == "帮我 review 一下这个 PR") // i18n-ignore
        session.uplink.push(Data(count: 1000))
        let stopped = Task { await session.stop() }
        try await Self.waitUntil { socket.texts.last == HubDictationWire.stop }
        #expect(socket.audio.map(\.count) == [6400, 1000]) // the last syllable before the stop
        socket.deliver(#"{"type":"sentence","text":"谢谢"}"#) // i18n-ignore
        socket.deliver(#"{"type":"done"}"#)
        #expect(await stopped.value)
        #expect(session.state == .finished)
        #expect(session.text == "帮我 review 一下这个 PR谢谢") // i18n-ignore
        #expect(socket.closed)
        #expect(changes >= 3)
    }

    /// The hub does not answer: the session gives up after its wait, so the device's words are used.
    @Test func aHubThatNeverGetsReadyFails() async throws {
        let socket = FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example")!))
        let session = HubDictationSession(socket: socket)
        session.open(readyWait: .milliseconds(50))
        try await Self.waitUntil { session.state == .failed }
        #expect(session.failure == "timeout")
        #expect(socket.closed)
        #expect(await session.stop() == false)
    }

    @Test func anErrorOrADroppedSocketFailsAtOnce() async throws {
        for how in ["error", "drop"] {
            let socket = FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example")!))
            let session = HubDictationSession(socket: socket)
            session.open()
            socket.deliver(#"{"type":"ready"}"#)
            if how == "error" { socket.deliver(#"{"type":"error","code":"upstream_busy"}"#) } else { socket.drop() }
            #expect(session.state == .failed)
            #expect(session.failure == (how == "error" ? "upstream_busy" : "closed"))
            #expect(await session.stop() == false)
        }
    }

    /// A stop the hub never finishes comes back after the wait with what the hub sent so far.
    @Test func aStopThatTakesTooLongComesBack() async throws {
        let socket = FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example")!))
        let session = HubDictationSession(socket: socket)
        session.open()
        socket.deliver(#"{"type":"ready"}"#)
        socket.deliver(#"{"type":"interim","text":"partial"}"#)
        let start = ContinuousClock.now
        #expect(await session.stop(wait: .milliseconds(80)) == false)
        #expect(ContinuousClock.now - start < .seconds(2))
        #expect(session.failure == "timeout")
        #expect(session.text == "partial")
    }

    @Test func aCancelTellsTheHubAndTakesNothingMore() {
        let socket = FakeVoiceSocket(URLRequest(url: URL(string: "wss://hub.example")!))
        let session = HubDictationSession(socket: socket)
        session.open()
        socket.deliver(#"{"type":"ready"}"#)
        session.cancel()
        #expect(socket.texts.last == HubDictationWire.cancel)
        #expect(session.state == .failed && socket.closed)
        session.uplink.push(Data(count: 3200))
        #expect(socket.audio.isEmpty)
    }

    private static func waitUntil(_ condition: () -> Bool) async throws {
        for _ in 0..<300 {
            if condition() { return }
            try await Task.sleep(for: .milliseconds(10))
        }
        Issue.record("timed out")
        throw CancellationError()
    }
}
