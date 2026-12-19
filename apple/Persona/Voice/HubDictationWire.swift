import Foundation

// The app's side of the hub's dictation socket (docs/protocol/protocol.md "Dictation"; the web composer's
// `dictation-hub.ts` speaks the same): `GET /api/v1/assistant/dictation` upgraded to a WebSocket, `start`, 16 kHz mono
// PCM16 little-endian in binary frames, then `stop` or `cancel`; the hub answers `ready`, `interim`, `sentence`, `error`
// and `done`. The hub runs it on the transcription service the owner chose (an OpenAI-compatible Whisper server,
// Volcengine…), which hears mixed languages in one sentence where on-device recognition hears only the one it is set
// to (`DictationLanguage`). Pure data and decisions: no audio, no socket, so its tests need neither.

/// The socket's frames, limits and the hub's readiness.
nonisolated enum HubDictationWire {
    static let path = "/api/v1/assistant/dictation"
    /// The audio the hub takes: 16 kHz mono PCM16.
    static let sampleRate = 16_000
    /// One frame while listening: a tenth of a second.
    static let frameBytes = sampleRate / 10 * 2
    /// The most one frame may carry (the hub's 64 KiB).
    static let frameMost = 64 << 10
    /// The most one session may send: five minutes, as the hub allows.
    static let sessionMost = 5 * 60 * sampleRate * 2
    /// Audio held while the hub starts the service (its `ready`), so the first words are not lost: past this much the
    /// rest waits for nothing and is dropped (the device's recognizer still hears it).
    static let backlogMost = 10 * sampleRate * 2

    /// Whether dictation should go to the hub, from `GET /api/v1/assistant`: the owner did not keep dictation on the
    /// device, and the chosen service can transcribe now. A hub without the setting (nil mode) never does.
    static func available(mode: String?, ready: Bool?) -> Bool {
        guard let mode, mode != "device" else { return false }
        return ready == true
    }

    /// The first frame. No `lang`: the service detects the language itself, so a sentence that mixes Chinese and
    /// English stays as it was said (the hub passes a language on only as a hint, and the services keep it as one).
    static let start = #"{"type":"start"}"#
    /// Ends the audio; the hub sends the last words, then `done`.
    static let stop = #"{"type":"stop"}"#
    /// Ends the session at once; nothing more comes.
    static let cancel = #"{"type":"cancel"}"#

    enum Event: Equatable, Sendable {
        case ready
        /// The words of the sentence being spoken so far, replacing the last interim.
        case interim(String)
        /// A finished sentence.
        case sentence(String)
        case done
        /// Why the session ended (`no_upstream`, `upstream_busy`…).
        case error(String)
        /// A frame this app does not know: ignored, so a newer hub never breaks it.
        case other
    }

    static func event(_ text: String) -> Event {
        struct Frame: Decodable {
            var type: String?
            var text: String?
            var code: String?
        }
        guard let data = text.data(using: .utf8), let f = try? JSONDecoder().decode(Frame.self, from: data) else { return .other }
        switch f.type {
        case "ready": return .ready
        case "interim": return .interim(f.text ?? "")
        case "sentence": return .sentence(f.text ?? "")
        case "done": return .done
        case "error": return .error(f.code ?? "upstream_failed")
        default: return .other
        }
    }

    /// Two pieces of a transcript as one: a space between two words of a script that spaces them ("review" "PR"),
    /// nothing between Chinese or Japanese (as the web's `joinTranscript`).
    static func joined(_ a: String, _ b: String) -> String {
        guard !a.isEmpty else { return b }
        guard !b.isEmpty else { return a }
        let spaced = { (c: Character?) in c.map { $0.isASCII && ($0.isLetter || $0.isNumber) } ?? false }
        return a + (spaced(a.last) && spaced(b.first) ? " " : "") + b
    }
}

/// What the hub has heard so far: its finished sentences, then the sentence still being spoken.
nonisolated struct HubDictationTranscript: Equatable, Sendable {
    private(set) var committed = ""
    private(set) var interim = ""

    var text: String { HubDictationWire.joined(committed, interim) }

    /// Takes a text event; true when the text changed.
    @discardableResult
    mutating func take(_ event: HubDictationWire.Event) -> Bool {
        let before = text
        switch event {
        case .interim(let words):
            interim = words.trimmingCharacters(in: .whitespacesAndNewlines)
        case .sentence(let words):
            let words = words.trimmingCharacters(in: .whitespacesAndNewlines)
            if !words.isEmpty { committed = HubDictationWire.joined(committed, words) }
            interim = ""
        default:
            return false
        }
        return text != before
    }
}

/// Which words a dictation shows and keeps when the hub and the device's recognizer both listened (`Dictation`). The
/// device's always run beside the hub's, from the same microphone, so whatever happens to the hub (not set up,
/// offline, busy, failed, too slow) the words the device heard are there at once.
nonisolated enum HubDictationChoice {
    /// While listening: the hub's words once it has any and is still working, else the device's.
    static func shown(hub: String, hubWorking: Bool, device: String) -> String {
        hubWorking && !hub.isEmpty ? hub : device
    }

    /// Once stopped: the hub's words when it finished (`done`) with some; otherwise the device's, unless the device
    /// heard nothing and the hub had something before it stopped answering.
    static func kept(hub: String, hubFinished: Bool, device: String) -> String {
        let hub = hub.trimmingCharacters(in: .whitespacesAndNewlines)
        if hubFinished, !hub.isEmpty { return hub }
        return device.isEmpty ? hub : device
    }
}

/// The audio on its way to the hub, cut into frames: held until the hub is `ready` (at most `backlogMost`), then sent
/// in one go as few large frames as fit (the hub queues only a few frames while it forwards them), then a frame every
/// tenth of a second. Never more than `sessionMost` in all. Not thread-safe: `HubDictationUplink` guards it.
nonisolated struct HubDictationFrames: Sendable {
    private var pending = Data()
    private(set) var isOpen = false
    /// Bytes handed out so far.
    private(set) var sent = 0

    /// Takes PCM16 audio; the frames to send now.
    mutating func take(_ pcm: Data) -> [Data] {
        guard !pcm.isEmpty else { return [] }
        if !isOpen {
            let room = HubDictationWire.backlogMost - pending.count
            if room > 0 { pending.append(pcm.prefix(room)) }
            return []
        }
        pending.append(pcm)
        return cut(HubDictationWire.frameBytes, all: false)
    }

    /// The hub is ready: what was held, in frames as large as the hub takes.
    mutating func open() -> [Data] {
        guard !isOpen else { return [] }
        isOpen = true
        return cut(HubDictationWire.frameMost, all: true)
    }

    /// What is left at the stop (less than a frame), so the last syllable goes too.
    mutating func drain() -> [Data] {
        guard isOpen else { return [] }
        return cut(HubDictationWire.frameBytes, all: true)
    }

    private mutating func cut(_ size: Int, all: Bool) -> [Data] {
        var out: [Data] = []
        while pending.count >= (all ? 2 : size) {
            let room = HubDictationWire.sessionMost - sent
            guard room >= 2 else {
                pending.removeAll()
                break
            }
            var n = min(size, pending.count, room)
            n -= n % 2 // whole samples only: the hub refuses an odd frame
            let frame = Data(pending.prefix(n))
            pending.removeFirst(n)
            sent += n
            out.append(frame)
        }
        return out
    }
}

/// The audio thread's way to the hub: the microphone's tap hands it PCM16 from the audio thread, the main actor opens
/// and closes it; frames go out on `send` in order.
nonisolated final class HubDictationUplink: @unchecked Sendable {
    private let lock = NSLock()
    private var frames = HubDictationFrames()
    private var closed = false
    private let send: @Sendable (Data) -> Void

    init(send: @escaping @Sendable (Data) -> Void) {
        self.send = send
    }

    /// From the audio thread.
    func push(_ pcm: Data) {
        lock.withLock {
            guard !closed else { return }
            frames.take(pcm).forEach(send)
        }
    }

    func open() {
        lock.withLock {
            guard !closed else { return }
            frames.open().forEach(send)
        }
    }

    /// No more audio: what is left goes when `drain`, else it is dropped.
    func close(drain: Bool) {
        lock.withLock {
            guard !closed else { return }
            closed = true
            if drain { frames.drain().forEach(send) }
        }
    }

    var sent: Int { lock.withLock { frames.sent } }
}
