import Foundation
import PersonaWire

// The voice avatar on the app's side of the wire (docs/assistant/voice.md 5.13, #29298): what `start` offers,
// the `avatar` and `avatar_view` frames, the binary frames once the avatar is negotiated (the voice's Opus on `/ws`, the
// avatar's H.264 on `/avatar/ws`) and the Annex-B helpers the decoder needs. Pure data and parsing, as `VoiceWire`: no
// audio, no video, no hub, so the tests run anywhere and a frame this app does not know never breaks it.

/// What the app can take of an avatar (`start.avatar`): H.264 video and Opus audio, the codecs it decodes in hardware
/// or with the system's own decoder.
nonisolated struct VoiceAvatarOffer: Equatable, Sendable, Encodable {
    var video: [String] = [VoiceAvatarWire.h264]
    var audio: [String] = [VoiceAvatarWire.opus]
}

/// Where the extension's avatar is (`avatar` frame): coming up, showing, or off (never configured, it failed or gave
/// up; the call goes on as a voice call and the app shows its own picture).
nonisolated enum VoiceAvatarState: Equatable, Sendable {
    case starting, live, off
    case other(String)

    init(wire: String) {
        switch wire {
        case "starting": self = .starting
        case "live": self = .live
        case "off": self = .off
        default: self = .other(wire)
        }
    }
}

/// An `avatar` frame: the state and, when it went off, why (the extension's word, for the log only: `create_failed`,
/// `create_timeout`, `join_failed`, `no_video`, `lost`, `paused`); the poster's version while the extension has one, and
/// the video's expected size while it is known (5.13 "Poster", "Video size"). A change of either alone sends the frame
/// again with the state unchanged.
nonisolated struct VoiceAvatarStatus: Equatable, Sendable {
    var state: VoiceAvatarState
    var reason: String?
    var poster: String? = nil
    var video: VoiceAvatarVideoSize? = nil
}

/// `ready.avatar` on a call that negotiated it: the avatar's state and reason as they are when `ready` goes (usually
/// starting; off with its reason when the session failed before), the token that names the call's video socket, the
/// poster's version and the video's expected size when the extension knows them.
nonisolated struct VoiceAvatarReady: Equatable, Sendable {
    var state: VoiceAvatarState
    var reason: String? = nil
    var token: String
    var poster: String? = nil
    var video: VoiceAvatarVideoSize? = nil
}

/// The avatar video's size in pixels (`video: {"width", "height"}`, 5.13 "Video size"): what the extension says to
/// expect, or what a decoded picture has. Only its shape is laid out by.
nonisolated struct VoiceAvatarVideoSize: Equatable, Hashable, Sendable {
    var width: Int
    var height: Int

    /// Width over height.
    var aspect: Double { Double(width) / Double(height) }

    /// A side the wire may name: a whole number from 1 to 8192 (the web's bound); anything else is no size said.
    static func side(_ n: Double) -> Int? {
        guard n.isFinite, n >= 1, n <= 8192, n.rounded() == n else { return nil }
        return Int(n)
    }
}

/// The binary frames once the avatar is negotiated: one kind byte first, then for timed media the reply's generation
/// (4 bytes) and the presentation time on the avatar's timeline in microseconds (8 bytes), big-endian; a video frame
/// has a flags byte between the kind and the generation. Then the payload: PCM16, one Opus packet, or one H.264
/// access unit in Annex-B. Audio and video share one timeline (the hub's synchronizer), so the voice's playout
/// position says which picture belongs on the screen. Idle pictures between replies carry generation 0.
///
/// The kind bytes' values are the server's (docs/assistant/voice.md 5.13); they live only here, as named constants.
nonisolated enum VoiceAvatarWire {
    static let feature = "avatar"
    static let h264 = "h264"
    static let opus = "opus"

    /// A poster's version (5.13 "Poster": 16 hex digits today): up to 64 ASCII letters, digits, `_` and `-`, as the web
    /// takes it; anything else is no poster.
    static func posterVersion(_ text: String?) -> String? {
        guard let text, !text.isEmpty, text.unicodeScalars.count <= 64,
              text.unicodeScalars.allSatisfy({ ("0"..."9").contains($0) || ("a"..."z").contains($0) || ("A"..."Z").contains($0)
                  || $0 == "_" || $0 == "-" })
        else { return nil }
        return text
    }

    /// The first byte of a binary frame: on `/ws` PCM or Opus, on `/avatar/ws` H.264. Other values are reserved: a
    /// frame with one is skipped.
    enum Kind: UInt8, Sendable {
        /// PCM16LE at the output rate, as before the avatar: the model's speech when the avatar does not speak it (not
        /// live yet, off, or a reply it did not answer in time).
        case pcm = 0x01
        case opus = 0x02
        case h264 = 0x11
    }

    /// An Opus frame's header on `/ws`: kind, generation, presentation time.
    static let audioHeaderSize = 13
    /// A video frame's header on `/avatar/ws`: kind, flags, generation, presentation time.
    static let videoHeaderSize = 14
    /// Video flags bit 0: a keyframe (an IDR access unit that begins with its SPS and PPS).
    static let keyframeFlag: UInt8 = 0x01
    /// The generation of the idle pictures between replies: never cut by a `clear`.
    static let idleGeneration: UInt32 = 0

    /// One binary frame on `/ws` once the avatar is negotiated.
    enum Audio: Equatable, Sendable {
        case pcm(Data)
        case opus(VoiceOpusPacket)
        /// A kind this app does not know, or a frame too short for its header: dropped.
        case unknown
    }

    static func audio(_ frame: Data) -> Audio {
        guard let first = frame.first, let kind = Kind(rawValue: first) else { return .unknown }
        switch kind {
        case .pcm:
            return .pcm(Data(frame.dropFirst()))
        case .opus:
            guard frame.count > audioHeaderSize else { return .unknown }
            let base = frame.startIndex
            let stamp = VoiceMediaStamp(generation: UInt32(truncatingIfNeeded: number(frame, from: base + 1, count: 4)),
                                        micros: Int64(bitPattern: number(frame, from: base + 5, count: 8)))
            return .opus(VoiceOpusPacket(stamp: stamp, data: Data(frame.dropFirst(audioHeaderSize))))
        case .h264:
            return .unknown
        }
    }

    /// One frame on `/avatar/ws`: an access unit in Annex-B; nil for anything else.
    static func video(_ frame: Data) -> VoiceAvatarAccessUnit? {
        guard frame.count > videoHeaderSize, frame.first == Kind.h264.rawValue else { return nil }
        let base = frame.startIndex
        let stamp = VoiceMediaStamp(generation: UInt32(truncatingIfNeeded: number(frame, from: base + 2, count: 4)),
                                    micros: Int64(bitPattern: number(frame, from: base + 6, count: 8)))
        return VoiceAvatarAccessUnit(stamp: stamp, keyframe: frame[base + 1] & keyframeFlag != 0,
                                     annexB: Data(frame.dropFirst(videoHeaderSize)))
    }

    private static func number(_ frame: Data, from start: Int, count: Int) -> UInt64 {
        var n: UInt64 = 0
        for i in start..<start + count { n = n << 8 | UInt64(frame[i]) }
        return n
    }

    private static func bytes(_ n: UInt64, count: Int) -> [UInt8] {
        (0..<count).map { UInt8(truncatingIfNeeded: n >> UInt64(8 * (count - 1 - $0))) }
    }

    /// An Opus frame as the extension writes it (the tests' frames).
    static func opusFrame(_ packet: VoiceOpusPacket) -> Data {
        var out = Data([Kind.opus.rawValue])
        out.append(contentsOf: bytes(UInt64(packet.stamp.generation), count: 4))
        out.append(contentsOf: bytes(UInt64(bitPattern: packet.stamp.micros), count: 8))
        out.append(packet.data)
        return out
    }

    /// A video frame as the extension writes it (the tests' frames).
    static func videoFrame(_ unit: VoiceAvatarAccessUnit) -> Data {
        var out = Data([Kind.h264.rawValue, unit.keyframe ? keyframeFlag : 0])
        out.append(contentsOf: bytes(UInt64(unit.stamp.generation), count: 4))
        out.append(contentsOf: bytes(UInt64(bitPattern: unit.stamp.micros), count: 8))
        out.append(unit.annexB)
        return out
    }
}

/// Where a piece of the avatar's media sits: the reply it belongs to (the extension's TTS generation) and its
/// presentation time on the avatar's timeline, in microseconds.
nonisolated struct VoiceMediaStamp: Equatable, Hashable, Sendable {
    var generation: UInt32
    var micros: Int64

    /// The same reply, `seconds` later.
    func advanced(by seconds: TimeInterval) -> VoiceMediaStamp {
        VoiceMediaStamp(generation: generation, micros: micros + Int64((seconds * 1_000_000).rounded()))
    }
}

/// One Opus packet of the voice (20 ms at 48 kHz on the measured avatar).
nonisolated struct VoiceOpusPacket: Equatable, Sendable {
    var stamp: VoiceMediaStamp
    var data: Data
}

/// One picture of the avatar, still compressed: an H.264 access unit in Annex-B (start codes before each NAL unit).
nonisolated struct VoiceAvatarAccessUnit: Equatable, Sendable {
    var stamp: VoiceMediaStamp
    var keyframe: Bool
    var annexB: Data
}

/// What the app says about the avatar on `/ws` (a text frame).
nonisolated extension VoiceMessage {
    /// The call screen shows the avatar (`true`) or nobody sees it (`false`: minimised, covered, the app away, the
    /// switch off, Low Power Mode or Reduce Motion): the hub relays video only while it is on.
    static func avatarView(_ on: Bool) -> String {
        on ? #"{"on":true,"type":"avatar_view"}"# : #"{"on":false,"type":"avatar_view"}"#
    }
}

/// Where the avatar's video socket goes: the extension's `/avatar/ws` beside its `/ws`, the same way and with the same
/// headers (`VoiceEndpoint`), naming the call by the token its `ready` gave (`ready.avatar.token`).
nonisolated enum VoiceAvatarEndpoint {
    static func request(_ api: APIClient, extensionID: String, token: String) -> URLRequest {
        let path = api.extensionPath("/\(extensionID)/avatar/ws")
        let http = api.url(path)
        var comps = URLComponents(url: http, resolvingAgainstBaseURL: false)
        let secure = comps?.scheme?.lowercased() == "https"
        comps?.scheme = secure ? "wss" : "ws"
        let query = comps?.queryItems ?? []
        comps?.queryItems = query + [URLQueryItem(name: "call", value: token)]
        var req = URLRequest(url: comps?.url ?? http, timeoutInterval: 15)
        api.authorize(&req)
        for (name, value) in api.routing(path, [:]) { req.setValue(value, forHTTPHeaderField: name) }
        return req
    }
}

/// H.264 in Annex-B, as far as the decoder needs it: the NAL units between start codes, their types, the parameter
/// sets, and the same access unit with 4-byte lengths (AVCC) for a `CMSampleBuffer`.
nonisolated enum VoiceH264 {
    static let sps: UInt8 = 7
    static let pps: UInt8 = 8
    static let idr: UInt8 = 5
    static let aud: UInt8 = 9

    static func type(_ nal: Data) -> UInt8? { nal.first.map { $0 & 0x1F } }

    /// The NAL units of `annexB`, without their start codes (3 or 4 bytes; a trailing zero before a 4-byte one belongs
    /// to it). Bytes before the first start code are not a unit.
    static func units(_ annexB: Data) -> [Data] {
        let bytes = [UInt8](annexB)
        var starts: [(code: Int, body: Int)] = []
        var i = 0
        while i + 2 < bytes.count {
            if bytes[i] == 0, bytes[i + 1] == 0, bytes[i + 2] == 1 {
                let code = i > 0 && bytes[i - 1] == 0 ? i - 1 : i
                starts.append((code, i + 3))
                i += 3
            } else {
                i += 1
            }
        }
        var out: [Data] = []
        for (n, start) in starts.enumerated() {
            let end = n + 1 < starts.count ? starts[n + 1].code : bytes.count
            if end > start.body { out.append(Data(bytes[start.body..<end])) }
        }
        return out
    }

    /// The sequence and picture parameter sets in `units` (the last of each), when both are there.
    static func parameterSets(_ units: [Data]) -> (sps: Data, pps: Data)? {
        guard let sps = units.last(where: { type($0) == sps }), let pps = units.last(where: { type($0) == pps }) else { return nil }
        return (sps, pps)
    }

    /// The picture's NAL units with 4-byte big-endian lengths: parameter sets and delimiters stay out (they are in the
    /// format description, or mean nothing to the decoder).
    static func avcc(_ units: [Data]) -> Data {
        var out = Data()
        for unit in units {
            guard let t = type(unit), t != sps, t != pps, t != aud else { continue }
            let n = UInt32(unit.count)
            out.append(contentsOf: [UInt8(n >> 24), UInt8(n >> 16 & 0xFF), UInt8(n >> 8 & 0xFF), UInt8(n & 0xFF)])
            out.append(unit)
        }
        return out
    }

    /// Whether the unit carries an IDR slice (decodable on its own).
    static func hasIDR(_ units: [Data]) -> Bool { units.contains { type($0) == idr } }
}
