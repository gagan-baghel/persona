import Foundation

/// One dictation on the hub's socket (`HubDictationWire`), beside the device's recognizer (`Dictation`): it opens the
/// socket, holds the microphone's audio until the hub is ready, passes on what the hub hears, and at the stop waits a
/// bounded time for the last words. Anything that goes wrong (no answer, an error frame, a socket that closes, too slow)
/// only marks it `failed`: the caller keeps the device's words, and nothing waits on it any longer.
@MainActor
final class HubDictationSession {
    enum State: Equatable {
        /// The socket opens and the hub starts the service.
        case connecting
        /// The hub takes audio.
        case live
        /// Stopped; the last words are on their way.
        case stopping
        /// The hub said `done`: every word it heard is in.
        case finished
        /// Ended without finishing: cancelled, refused, gone or too slow.
        case failed
    }

    /// How long the hub may take to start the service before the device's words are used instead.
    static let readyWait: Duration = .seconds(5)
    /// How long a stop waits for the hub's last words (a Whisper-style service transcribes the last sentence only
    /// then); the device's words are already there if it takes longer.
    static let finalWait: Duration = .seconds(6)

    private(set) var state = State.connecting
    private(set) var transcript = HubDictationTranscript()
    /// Why it failed, for the log: an error frame's code, `closed`, `timeout` or `cancelled`.
    private(set) var failure: String?

    /// The hub is still working on this dictation (its words may still change).
    var isWorking: Bool { state == .connecting || state == .live || state == .stopping }
    var text: String { transcript.text }

    private let socket: VoiceSocket
    /// What the microphone's tap feeds, from the audio thread.
    nonisolated let uplink: HubDictationUplink
    /// Runs on the main actor whenever the hub's words or its state change.
    var changed: () -> Void
    private var waiters: [CheckedContinuation<Void, Never>] = []
    private var readyTimer: Task<Void, Never>?

    init(socket: VoiceSocket, changed: @escaping () -> Void = {}) {
        self.socket = socket
        self.changed = changed
        uplink = HubDictationUplink(send: { [socket] data in socket.send(data: data) })
    }

    func open(readyWait: Duration = HubDictationSession.readyWait) {
        socket.open { [weak self] event in self?.handle(event) }
        socket.send(text: HubDictationWire.start)
        readyTimer = Task { [weak self] in
            try? await Task.sleep(for: readyWait)
            guard !Task.isCancelled, let self, self.state == .connecting else { return }
            self.fail("timeout")
        }
    }

    /// No more audio: the hub gets what is left and `stop`, and this waits at most `wait` for its `done`. True when
    /// the hub finished; its words are then `text`.
    @discardableResult
    func stop(wait: Duration = HubDictationSession.finalWait) async -> Bool {
        switch state {
        case .live:
            uplink.close(drain: true)
            state = .stopping
            socket.send(text: HubDictationWire.stop)
        case .connecting:
            // The hub never got the audio: nothing to wait for.
            fail("stopped before ready")
            return false
        case .stopping:
            break
        case .finished:
            return true
        case .failed:
            return false
        }
        let timer = Task { [weak self] in
            try? await Task.sleep(for: wait)
            guard !Task.isCancelled, let self, self.state == .stopping else { return }
            self.fail("timeout")
        }
        await withCheckedContinuation { c in
            if state == .stopping { waiters.append(c) } else { c.resume() }
        }
        timer.cancel()
        return state == .finished
    }

    /// Ends it now: the hub drops the session, nothing more is taken.
    func cancel() {
        guard isWorking else { return }
        socket.send(text: HubDictationWire.cancel)
        fail("cancelled")
    }

    private func handle(_ event: VoiceSocketEvent) {
        guard isWorking else { return }
        switch event {
        case .text(let raw):
            take(HubDictationWire.event(raw))
        case .data:
            break
        case .closed:
            // A socket that closes once stopped without `done` (the hub's own wait ran out) ends with what came.
            fail("closed")
        }
    }

    private func take(_ event: HubDictationWire.Event) {
        switch event {
        case .ready:
            guard state == .connecting else { return }
            readyTimer?.cancel()
            state = .live
            uplink.open()
            changed()
        case .interim, .sentence:
            if transcript.take(event) { changed() }
        case .done:
            end(.finished)
        case .error(let code):
            fail(code)
        case .other:
            break
        }
    }

    private func fail(_ why: String) {
        guard isWorking else { return }
        failure = why
        end(.failed)
    }

    private func end(_ final: State) {
        readyTimer?.cancel()
        uplink.close(drain: false)
        state = final
        socket.close()
        let waiting = waiters
        waiters = []
        waiting.forEach { $0.resume() }
        changed()
    }
}
