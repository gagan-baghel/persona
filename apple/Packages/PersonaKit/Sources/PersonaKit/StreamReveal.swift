import Foundation

/// How much of a streamed reply to show at each frame (#6651). The text arrives in bursts: the model's output comes a
/// few dozen characters at a time about every 350 ms (up to 2 s apart), and drawing each burst as it came made the
/// reply jump. This reveals what has arrived at an even pace instead: a little slower than the stream's average so far
/// (`paceShare`, so the reveal is still going when the next burst comes), faster when more is waiting (characters
/// waiting drain at waiting / `maxLag` a second), and never slower than `minRate`. Replayed on recorded replies, it left
/// about a fifth of the pauses over 100 ms, each character shown about 0.5 s after it arrived (p95 1 s; #6651).
///
/// It never shows text that has not arrived, never skips or reorders characters, and `finish()` shows everything at
/// once. A text that does not continue what is shown (the stream was replaced) shows at once too.
///
/// What is shown ends between words (`StreamWords`), as the web's words fade in whole: a step that would end inside a
/// word goes on to its end. The word the arrived text ends in may still be growing, so it waits for its end, at most
/// `wordWait` (a pause in the stream never hides it). A reply longer than `revealUpTo` shows as it arrives.
public nonisolated struct StreamReveal: Sendable, Equatable {
    /// Characters a second at the least.
    public static let minRate = 20.0
    /// The share of the stream's average rate the reveal keeps to.
    public static let paceShare = 0.8
    /// The waiting characters drain at least at waiting / maxLag a second.
    public static let maxLag: TimeInterval = 0.6
    /// The average counts once the stream has run this long.
    public static let averageAfter: TimeInterval = 0.5
    /// A frame counts for at most this long: after a stall the reveal resumes at its pace instead of jumping.
    public static let maxStep: TimeInterval = 0.1
    /// A first text up to this long is revealed from its start; a longer one (a chat opened mid-stream) shows at once.
    public static let revealFirst = 80
    /// The word the arrived text ends in waits this long after the text last grew before it shows as it is: the next
    /// burst, about 350 ms away, usually finishes it first.
    public static let wordWait: TimeInterval = 1
    /// A reply longer than this (UTF-16 code units, the web's `text.length`) shows as it arrives. Each frame of the
    /// reveal draws the reply again and splits all of it into blocks (`StreamChunks`); past this length the web draws a
    /// streaming reply at most every 175 ms (`web/src/ui/stream/throttle.ts`), about as often as the hub's deltas
    /// arrive here (`DeltaPacer`, 200 ms).
    public static let revealUpTo = 32_000

    /// Everything that has arrived.
    public private(set) var text: String
    /// Where the shown part ends, in UTF-8 bytes of `text` (an offset stays valid when `text` grows).
    private var shownBytes: Int
    /// When the stream's first growth came, and the characters that came since.
    private var firstArrival: TimeInterval?
    private var arrived = 0
    private var lastFrame: TimeInterval?
    /// When the text last grew (the first frame's time for the first text): how long its last word has waited.
    private var lastArrival: TimeInterval?
    /// Characters owed to the next frames (fractions of one carry over).
    private var budget = 0.0

    public init(_ text: String = "") {
        self.text = text
        // utf8 first: a long reply is never counted (a view may build this at every redraw).
        let short = text.utf8.count <= Self.revealFirst * 4 && text.count <= Self.revealFirst
        shownBytes = text.utf8.count
        guard short, !text.isEmpty else { return }
        // Revealed from its first word; a text that is all one word still being written shows nothing yet.
        let limit = StreamWords.trailingWord(of: text) ?? text.endIndex
        let first = text.index(after: text.startIndex)
        let end = first <= limit ? StreamWords.end(of: text, from: first, limit: limit) : text.startIndex
        shownBytes = text.utf8.distance(from: text.startIndex, to: end)
    }

    private var shownEnd: String.Index { text.utf8.index(text.startIndex, offsetBy: shownBytes) }

    /// What to draw now.
    public var shown: Substring { text[..<shownEnd] }

    /// Everything that arrived is shown: no frames are needed until more comes.
    public var caughtUp: Bool { shownBytes >= text.utf8.count }

    /// The stream has a new text (the whole reply so far) at time `t` (seconds, the frames' clock).
    public mutating func receive(_ new: String, at t: TimeInterval) {
        guard new != text else { return }
        if caughtUp { lastFrame = t } // the frames were paused: the next one counts from now
        lastArrival = t
        defer { if Self.isLong(text) { finish() } }
        let shownPart = shown
        if new.hasPrefix(text) {
            if firstArrival == nil {
                firstArrival = t
            } else {
                arrived += new[new.utf8.index(new.startIndex, offsetBy: text.utf8.count)...].count
            }
            text = new
        } else if new.hasPrefix(shownPart) {
            text = new // what is shown stays; only what was still to come changed
        } else {
            text = new // not a continuation: no reveal of something already read
            finish()
        }
    }

    /// The frame at time `t`: moves the shown part on. True when what is shown changed.
    @discardableResult
    public mutating func advance(to t: TimeInterval, maxStep: TimeInterval = StreamReveal.maxStep) -> Bool {
        defer { lastFrame = t }
        guard !caughtUp else { budget = 0; return false }
        let dt = min(maxStep, max(0, t - (lastFrame ?? t)))
        let end = shownEnd
        let arrival = lastArrival ?? t
        lastArrival = arrival
        // The last word waits for its end while it may still grow.
        let limit = t - arrival < Self.wordWait ? StreamWords.trailingWord(of: text) ?? text.endIndex : text.endIndex
        guard end < limit else { budget = 0; return false }
        let waiting = text[end..<limit].count
        let pace = firstArrival.map { t - $0 > Self.averageAfter ? Double(arrived) / (t - $0) * Self.paceShare : 0 } ?? 0
        budget += max(Self.minRate, pace, Double(waiting) / Self.maxLag) * dt
        let n = min(Int(budget), waiting)
        guard n > 0 else { return false }
        let step = text.index(end, offsetBy: n)
        // A step that ends inside a word goes on to its end; the extra characters come off the next frames' budget.
        let next = StreamWords.end(of: text, from: step, limit: limit)
        budget -= Double(n + text[step..<next].count)
        shownBytes = text.utf8.distance(from: text.startIndex, to: next)
        if caughtUp { budget = 0 }
        return true
    }

    /// The stream is over: everything at once.
    public mutating func finish() {
        shownBytes = text.utf8.count
        budget = 0
    }

    /// Longer than `revealUpTo` (the UTF-8 count first: it is never smaller than the UTF-16 one, and costs nothing).
    static func isLong(_ text: String) -> Bool {
        text.utf8.count > revealUpTo && text.utf16.count > revealUpTo
    }
}
