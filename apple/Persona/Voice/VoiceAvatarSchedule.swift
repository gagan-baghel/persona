import Foundation

/// Which of the avatar's decoded pictures belongs on the screen now (#29298, docs/assistant/voice.md 5.13). Pure:
/// the pictures as they come, the voice's playout position (`VoiceAudio.playhead`) and the time go in; the picture to show
/// comes out. `Picture` is whatever the screen draws (a pixel buffer in the app, a number in the tests).
///
/// - **While the avatar's voice is heard**, the pictures follow it: the newest one whose time has come shows, one more
///   than `late` behind the voice is dropped (it would show the mouth after the sound), one ahead of it waits.
/// - **Between replies** nothing is heard, and the idle pictures show as they come: a clock of their own runs at real time
///   `idleLag` behind the newest picture (a little room for the socket's jitter) and catches up when it falls further
///   behind than `catchUp` (and starts again at the newest picture when they stopped and it ran on past them). A reply
///   whose voice came but is not heard yet (the jitter buffer gathers it) holds that clock
///   short of the voice's first moment, so its pictures never show before its sound.
/// - **A clear** drops every picture of a reply that is queued, and every one of the cut reply still on its way (by its
///   generation, `cut`); idle pictures (generation 0) show again at once.
nonisolated struct VoiceAvatarSchedule<Picture> {
    /// A picture more than this behind the voice is dropped.
    static var late: TimeInterval { 0.1 }
    /// How far the idle clock runs behind the newest picture.
    static var idleLag: TimeInterval { 0.12 }
    /// The idle clock catches up when it falls further behind the newest picture than this.
    static var catchUp: TimeInterval { 0.3 }
    /// The most of the avatar's timeline kept waiting, from the oldest picture to the newest: as far as its voice can be
    /// held back (the jitter buffer's longest lead, `VoicePlayout.raisedLeads`) and a little more, so a reply's first
    /// pictures are still there when a raised lead plays its voice; past it the oldest go. A bound in time, not in
    /// pictures: it holds whatever the avatar's frame rate, and no more than the voice can need.
    static var aheadMost: TimeInterval { (VoicePlayout<Int>.raisedLeads.last ?? 2) + 0.5 }
    /// A ceiling on the pictures kept waiting beside `aheadMost`. At 25 or 30 fps the time bound comes first (4 s is 100
    /// or 120 pictures); it binds only for a faster avatar (5.13 allows up to 60 fps), and only while a raised lead holds
    /// its voice back, so such an avatar's decoded buffers stay bounded.
    static var picturesMost: Int { 120 }

    struct Frame {
        var stamp: VoiceMediaStamp
        var picture: Picture
    }

    /// What the clock went by for a decision.
    enum Clock: Equatable, Sendable {
        /// The voice heard now, at this time of the avatar's timeline.
        case voice(VoiceMediaStamp)
        /// The idle clock at this time (microseconds on the avatar's timeline).
        case idle(Int64)
        /// No picture yet: nothing to go by.
        case none
    }

    struct Decision {
        /// The picture to show now; nil: keep the one shown.
        var show: Frame?
        /// Pictures dropped for being too late (or behind the one shown) at this step.
        var dropped: Int
        var clock: Clock
    }

    /// Waiting to show, by time.
    private(set) var queue: [Frame] = []
    /// The highest reply generation a clear cut: its pictures (and older replies') are dropped as they come.
    private(set) var cut: UInt32 = 0
    /// The newest reply generation seen in a picture or the voice: what a clear without a generation cuts.
    private(set) var newestGeneration: UInt32 = 0
    /// The first moment of a reply whose voice came but is not heard yet.
    private(set) var awaiting: VoiceMediaStamp?
    /// The idle clock: where it was and when (seconds, any monotonic epoch).
    private var idle: (micros: Int64, at: TimeInterval)?
    /// The newest picture's time.
    private var newest: Int64?
    /// The picture last shown.
    private(set) var shown: VoiceMediaStamp?

    /// A decoded picture came; false when it was dropped (a reply a clear cut).
    @discardableResult mutating func add(_ stamp: VoiceMediaStamp, _ picture: Picture) -> Bool {
        if stamp.generation != VoiceAvatarWire.idleGeneration {
            guard stamp.generation > cut else { return false }
            newestGeneration = max(newestGeneration, stamp.generation)
        }
        let frame = Frame(stamp: stamp, picture: picture)
        if let last = queue.last, last.stamp.micros > stamp.micros {
            queue.insert(frame, at: queue.firstIndex { $0.stamp.micros > stamp.micros } ?? queue.endIndex)
        } else {
            queue.append(frame)
        }
        let span = Int64(Self.aheadMost * 1_000_000)
        while let first = queue.first, let last = queue.last,
              last.stamp.micros - first.stamp.micros > span || queue.count > Self.picturesMost {
            queue.removeFirst()
        }
        newest = max(newest ?? stamp.micros, stamp.micros)
        return true
    }

    /// A piece of the avatar's voice came (before the jitter buffer), `now`: the first of a reply holds the idle clock
    /// short of it until it is heard, or for `holdAtMost` (a voice that never plays: on hold, the player gone).
    mutating func voiceArrived(_ stamp: VoiceMediaStamp, at now: TimeInterval) {
        guard stamp.generation > cut, stamp.generation != heard, awaiting == nil else { return }
        newestGeneration = max(newestGeneration, stamp.generation)
        awaiting = stamp
        awaitingSince = now
    }

    /// The longest a reply's voice holds the pictures back before it is heard.
    static var holdAtMost: TimeInterval { 2 }
    /// The reply whose voice was heard last: its later pieces hold nothing, they are heard as they come.
    private var heard: UInt32?
    private var awaitingSince: TimeInterval = 0

    /// The voice was cut off: `generation` (the extension's word; nil: the newest seen) and every older reply are
    /// dropped, queued or still to come. Idle pictures stay.
    mutating func clear(generation: UInt32?) {
        cut = max(cut, generation ?? newestGeneration)
        queue.removeAll { $0.stamp.generation != VoiceAvatarWire.idleGeneration }
        awaiting = nil
        heard = nil
    }

    /// Everything goes (the socket closed, the screen stopped looking): the next picture starts afresh. What a clear cut
    /// stays cut.
    mutating func reset() {
        queue = []
        awaiting = nil
        idle = nil
        newest = nil
        shown = nil
        heard = nil
    }

    /// The picture for now: `voice` is where the avatar's voice is heard (nil: none of it plays), `now` the time.
    mutating func next(voice: VoiceMediaStamp?, at now: TimeInterval) -> Decision {
        let position: Int64
        let clock: Clock
        if let voice, voice.generation > cut {
            position = voice.micros
            clock = .voice(voice)
            heard = voice.generation
            if awaiting?.generation == voice.generation { awaiting = nil }
            idle = (voice.micros, now)
        } else if let newest {
            let lag = Int64(Self.idleLag * 1_000_000)
            var at = idle.map { $0.micros + Int64(((now - $0.at) * 1_000_000).rounded()) } ?? newest - lag
            if newest - at > Int64(Self.catchUp * 1_000_000) { at = newest - lag }
            // Ahead of every picture (they stopped a while): the next one shows as it comes, not as late.
            if at - newest > Int64(Self.late * 1_000_000) { at = newest }
            if let held = awaiting, now - awaitingSince > Self.holdAtMost {
                awaiting = nil
                heard = held.generation
            }
            if let awaiting { at = min(at, awaiting.micros - 1) }
            idle = (at, now)
            position = at
            clock = .idle(at)
        } else {
            return Decision(show: nil, dropped: 0, clock: .none)
        }
        let tooLate = position - Int64(Self.late * 1_000_000)
        var dropped = 0
        var pick: Frame?
        while let first = queue.first, first.stamp.micros <= position {
            queue.removeFirst()
            // One passed over for a newer one that is due too was never shown.
            if pick != nil { dropped += 1 }
            if first.stamp.micros < tooLate {
                dropped += 1
                continue
            }
            pick = first
        }
        guard let pick else { return Decision(show: nil, dropped: dropped, clock: clock) }
        shown = pick.stamp
        return Decision(show: pick, dropped: dropped, clock: clock)
    }
}
