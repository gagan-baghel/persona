import AVFoundation
import Foundation
import os
import Testing
@testable import Persona

/// Hanging up takes the voice's audio graph down off the main actor (#28858): `AVAudioPlayerNode.stop()` waits on the
/// engine's own timer queue, and on the main actor that wait held the main thread at the end of every call.
@MainActor struct PhoneVoiceAudioStopTests {
    @Test func hangingUpStopsThePlayerAndTheEngineOffTheMainThread() async throws {
        let audio = PhoneVoiceAudio(session: .system)
        let engine = StopWitness.Engine()
        let player = StopWitness.Player()
        audio.adoptForTesting(engine: engine, player: player)

        audio.stop()
        try await waitUntil { engine.stopped.value != nil && player.stopped.value != nil }

        #expect(player.stopped.value == .background, "the player node was stopped on the main thread")
        #expect(engine.stopped.value == .background, "the engine was stopped on the main thread")
    }

    @Test func aStartAfterAHangUpComesUpOnlyOnceTheOldGraphIsDown() async throws {
        let first = PhoneVoiceAudio(session: .system)
        let engine = StopWitness.Engine()
        let player = StopWitness.Player(delay: 0.2)
        first.adoptForTesting(engine: engine, player: player)
        first.stop()

        // The next call's teardown queue turn (`stop(waiting:)`, which `start` runs first) waits for the old graph.
        VoiceAudioTeardown.queue.sync {}
        #expect(player.stopped.value == .background)
        #expect(engine.stopped.value == .background)
    }

    /// Interrupt Voice and the extension's `clear` stop the player off the main actor too (#29298): a stop that waits on
    /// the engine's timer queue held the main thread for seconds, the call screen and the avatar's video frozen on the
    /// cut reply. The clear returns at once and the node is stopped on the teardown queue.
    @Test func aClearStopsThePlayerOffTheMainThread() async throws {
        let audio = PhoneVoiceAudio(session: .system)
        let engine = StopWitness.Engine()
        let player = StopWitness.Player(delay: 0.5)
        audio.adoptForTesting(engine: engine, player: player)

        let began = ContinuousClock.now
        audio.clear()
        #expect(ContinuousClock.now - began < .milliseconds(200), "the clear waited for the player to stop")
        #expect(player.volume == 0, "silent at once")
        try await waitUntil { player.stopped.value != nil }
        #expect(player.stopped.value == .background, "the player node was stopped on the main thread")
        audio.stop()
        VoiceAudioTeardown.queue.sync {}
    }

    /// The voice that comes while a clear still stops the player (off the main actor) waits, and plays once the player
    /// is down, at full volume again: the clear's mute does not outlast it.
    @Test func voiceDuringAClearPlaysOnceThePlayerIsDown() async throws {
        let audio = PhoneVoiceAudio(session: .system)
        let engine = StopWitness.Engine(running: true)
        let player = StopWitness.Player(delay: 0.3)
        let format = try #require(AVAudioFormat(standardFormatWithSampleRate: 24000, channels: 1))
        audio.adoptForTesting(engine: engine, player: player, format: format)
        audio.clear()
        #expect(player.volume == 0)
        audio.play(.pcm(4800)) // 200 ms: the jitter buffer's lead, so it goes to the player at once
        #expect(player.scheduled.value == 0, "nothing goes to a player while it stops")
        try await waitUntil { player.scheduled.value > 0 }
        #expect(player.stopped.value == .background)
        #expect(player.scheduled.value == 1, "the voice that came meanwhile")
        #expect(player.volume == 1, "at full volume again")
        #expect(player.isPlaying)
        audio.stop()
        VoiceAudioTeardown.queue.sync {}
    }

    /// New rates (and audio back after an interruption, through the same `stopForRewire`) stop the engine to wire it
    /// again: a clear's stop still running on the teardown queue finishes first, so the engine never stops under it.
    @Test func newRatesWaitForAClearsStopBeforeTheEngineStops() async throws {
        let audio = PhoneVoiceAudio(session: .system)
        let engine = StopWitness.Engine(running: true)
        let player = StopWitness.Player(delay: 0.3)
        engine.player = player
        let format = try #require(AVAudioFormat(standardFormatWithSampleRate: 24000, channels: 1))
        audio.adoptForTesting(engine: engine, player: player, format: format)
        audio.clear()
        #expect(player.stopped.value == nil, "the clear's stop still runs")
        // Rewired with no microphone set up here, it throws after the engine stopped: only the order counts.
        try? audio.reconfigure(VoiceAudioFormat(inputRate: 16000, outputRate: 48000))
        let first = try #require(engine.firstStop.value)
        #expect(first.place == .main)
        #expect(first.playerDown, "the engine stopped while the clear still stopped its player")
        audio.stop()
        VoiceAudioTeardown.queue.sync {}
    }

    private func waitUntil(_ done: () -> Bool) async throws {
        let deadline = Date.now.addingTimeInterval(5)
        while !done(), Date.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        #expect(done(), "the graph was never taken down")
    }
}

/// Audio nodes that note on which thread they were stopped, without touching the hardware.
private enum StopWitness {
    enum Place: Sendable, Equatable { case main, background }

    static func here() -> Place { Thread.isMainThread ? .main : .background }

    final class Engine: AVAudioEngine, @unchecked Sendable {
        let stopped = OSAllocatedUnfairLock<Place?>(initialState: nil)
        private let runs: Bool

        /// `running`: says it runs, so the voice is scheduled on its player.
        init(running: Bool = false) {
            runs = running
            super.init()
        }

        /// The player its first stop looked at, and what it found: where it ran, and whether that player was down.
        weak var player: Player?
        let firstStop = OSAllocatedUnfairLock<Stop?>(initialState: nil)
        struct Stop: Sendable {
            var place: Place
            var playerDown: Bool
        }

        override var isRunning: Bool { runs }
        override func stop() {
            let down = player?.stopped.value != nil
            firstStop.withLock { if $0 == nil { $0 = Stop(place: StopWitness.here(), playerDown: down) } }
            stopped.withLock { $0 = StopWitness.here() }
        }
        /// Its nodes were never attached: nothing to take off.
        override func detach(_ node: AVAudioNode) {}
    }

    final class Player: AVAudioPlayerNode, @unchecked Sendable {
        let stopped = OSAllocatedUnfairLock<Place?>(initialState: nil)
        private let delay: TimeInterval

        init(delay: TimeInterval = 0) {
            self.delay = delay
            super.init()
        }

        /// `delay`: as long as the engine's timer queue keeps a real player waiting.
        override func stop() {
            if delay > 0 { Thread.sleep(forTimeInterval: delay) }
            stopped.withLock { $0 = StopWitness.here() }
            plays.withLock { $0 = false }
        }

        /// The buffers scheduled on it, and whether it was told to play, without touching the hardware.
        let scheduled = OSAllocatedUnfairLock(initialState: 0)
        private let plays = OSAllocatedUnfairLock(initialState: false)
        override var isPlaying: Bool { plays.value }
        /// Nothing rendered yet (a real node asks its engine, which this one has none of).
        override var lastRenderTime: AVAudioTime? { nil }
        override func play() { plays.withLock { $0 = true } }
        override func scheduleBuffer(_ buffer: AVAudioPCMBuffer, completionCallbackType callbackType: AVAudioPlayerNodeCompletionCallbackType,
                                     completionHandler: AVAudioPlayerNodeCompletionHandler? = nil) {
            scheduled.withLock { $0 += 1 }
        }
    }
}

private extension OSAllocatedUnfairLock where State: Sendable {
    var value: State { withLock { $0 } }
}
