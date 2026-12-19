import Foundation
import Observation
import PersonaKit
import UIKit

// A reply's translation, block by block as the model writes it (#20662; the hub's side is #20453, docs/protocol/protocol.md
// the `/api/v1/translate/message` `stream` row; the web's is web/src/lib/reply-translation-stream.ts). Translate under a
// finished reply sends `{text, target, stream: true}`; the hub's manager splits the reply into blocks (paragraphs,
// headings, list items, quotes, table cells; code and math stay as they are) and answers at once with them. This then
// asks the same route for what came since its cursor (a poll the manager holds for at most 1.5 s) until it is done.
// An older hub ignores `stream` and answers the whole translation, `{text}`: it shows in place of the reply, as one.
//
// Two ways to show it (`ReplyTranslationMode`): each block's translation under it (Original and translation), or the
// reply's own Markdown with each block's words replaced (Translation only). Switching never asks the hub again.
//
// A translation runs only while something shows it: its last view going away (the chat closed, the reply scrolled far
// out of the list, another page pushed over it), hiding it, or the app going to the background cancels it on the hub at
// once; shown again, it goes on from what the hub kept (each block's translation is cached there). The target is the
// interface language, as on the web. Nothing of a reply is stored on the device.

/// How a reply's translation shows (Settings › Translation › Show Translation As, the menu beside Translate).
nonisolated enum ReplyTranslationMode: String, CaseIterable, Sendable {
    /// Each block's translation under it, the reply drawn as always.
    case bilingual
    /// The reply's Markdown with each block's words replaced by their translation.
    case translation

    var title: String {
        switch self {
        case .bilingual: String(localized: "Original and Translation")
        case .translation: String(localized: "Translation Only")
        }
    }
}

// MARK: - The wire

/// One block of the reply as the hub split it: `prefix + source` of every block, then the suffix, give the reply back.
nonisolated struct ReplyTranslationBlock: Codable, Equatable, Sendable {
    var id: String
    /// heading, paragraph, item, quote or cell.
    var kind: String
    var prefix: String
    var source: String
    /// What a translation's later lines start with when it takes the source's place (a quote's `> `, an item's indent).
    var cont: String?
}

/// One event of a translation, in order.
nonisolated struct ReplyTranslationEvent: Codable, Equatable, Sendable {
    /// start, delta, end, wait, error or done.
    var type: String
    var id: String?
    var text: String?
    var kept: Bool?
    var target: String?
    var blocks: [ReplyTranslationBlock]?
    var suffix: String?
    var code: String?
    var error: String?
    var retryAfter: Int?

    enum CodingKeys: String, CodingKey {
        case type, id, text, kept, target, blocks, suffix, code, error
        case retryAfter = "retry_after"
    }
}

/// The route's answer: a running translation's id, its events since the cursor and the next cursor; or an older hub's
/// whole translation (`text`, no id).
nonisolated struct ReplyTranslationAnswer: Codable, Equatable, Sendable {
    var id: String?
    var events: [ReplyTranslationEvent]?
    var next: Int?
    var text: String?
}

/// How a translation reaches the hub: the requests, and the waits between them (tests run them at once).
nonisolated struct ReplyTranslationClient: Sendable {
    var start: @Sendable (_ text: String, _ target: String) async throws -> ReplyTranslationAnswer
    var poll: @Sendable (_ id: String, _ after: Int) async throws -> ReplyTranslationAnswer
    var cancel: @Sendable (_ id: String) async -> Void
    var sleep: @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }
}

extension ReplyTranslationClient {
    /// The hub behind `api`.
    static func hub(_ api: APIClient) -> Self {
        .init(start: { try await api.translateReply($0, to: $1) },
              poll: { try await api.pollReplyTranslation($0, after: $1) },
              cancel: { try? await api.cancelReplyTranslation($0) })
    }
}

// MARK: - The reply, put together

/// What the hub said of one block so far.
nonisolated struct ReplyTranslationBlockState: Equatable, Sendable {
    /// The deltas so far, or the whole translation once ended.
    var text = ""
    var ended = false
    /// Ended without a translation of its own: the source stays.
    var kept = false
}

/// The texts a translation shows and copies, from the hub's blocks and what came for each. Pure, so tests read them.
nonisolated enum ReplyTranslationText {
    /// The scheme of the empty link marking where a block's translation goes in Original and Translation: drawn as
    /// nothing, found again in the block's Markdown by the reply's theme (`ReplyTranslationSlotBlock`).
    static let slotScheme = "persona-tr"

    /// The mark at the end of block `id`. A space first: a bare web address at a block's end would take it in.
    static func slot(_ id: String) -> String { " [](\(slotScheme):\(id))" }

    /// The block a block's Markdown (as MarkdownUI renders it back) ends with the mark of, nil for none.
    static func slotID(in markdown: String) -> String? {
        guard let open = markdown.range(of: "](\(slotScheme):", options: .backwards) else { return nil }
        let rest = markdown[open.upperBound...]
        guard let close = rest.firstIndex(of: ")") else { return nil }
        let id = String(rest[..<close])
        return id.isEmpty ? nil : id
    }

    /// The blocks put back together give the reply exactly (the hub's promise); a layout that does not is not used.
    static func layoutMatches(_ text: String, blocks: [ReplyTranslationBlock], suffix: String) -> Bool {
        blocks.map { $0.prefix + $0.source }.joined() + suffix == text
    }

    /// A block's translation in its source's place: its later lines continue the block's quote or list item.
    static func inPlace(_ block: ReplyTranslationBlock, _ text: String) -> String {
        guard let cont = block.cont, !cont.isEmpty else { return text }
        return text.replacingOccurrences(of: "\n", with: "\n" + cont)
    }

    /// What one block is drawn as.
    enum Shown {
        /// This, then go on.
        case text(String)
        /// This (after its prefix), and nothing after it.
        case last(String)
        /// Nothing more: not this block's prefix, nor anything after it.
        case stop
    }

    /// A piece of the reply put back together, on the line of the original it starts on.
    struct Piece: Equatable {
        var text: String
        var line: Int
    }

    /// The reply in pieces, each block as `shown` says, every piece on its line of the original (a part of a long
    /// answer takes the pieces on its lines, `part`).
    static func pieces(_ blocks: [ReplyTranslationBlock], suffix: String, shown: (ReplyTranslationBlock) -> Shown) -> [Piece] {
        var out: [Piece] = []
        var line = 0
        func verbatim(_ s: String) {
            var start = s.startIndex
            while let nl = s[start...].firstIndex(of: "\n") {
                out.append(Piece(text: String(s[start...nl]), line: line))
                line += 1
                start = s.index(after: nl)
            }
            if start < s.endIndex { out.append(Piece(text: String(s[start...]), line: line)) }
        }
        for block in blocks {
            let shownAs = shown(block)
            if case .stop = shownAs { return out }
            verbatim(block.prefix)
            switch shownAs {
            case .text(let s):
                out.append(Piece(text: s, line: line))
                line += block.source.reduce(0) { $1 == "\n" ? $0 + 1 : $0 }
            case .last(let s):
                out.append(Piece(text: s, line: line))
                return out
            case .stop:
                return out
            }
        }
        verbatim(suffix)
        return out
    }

    /// Original and Translation: the reply with a mark at the end of each block, where its translation goes. Lines
    /// stay where they were, so a long answer's parts cut it where they cut the original.
    static func bilingualPieces(_ blocks: [ReplyTranslationBlock], suffix: String) -> [Piece] {
        pieces(blocks, suffix: suffix) { .text($0.source + slot($0.id)) }
    }

    /// Translation Only: each block's translation in place of its source. While it runs, it grows as a streamed reply
    /// does: the blocks in order up to the first not translated yet (with what came of it); settled (done, failed,
    /// stopped), a block without a translation keeps its source.
    static func translatedPieces(_ blocks: [ReplyTranslationBlock], suffix: String, running: Bool,
                                 state: (String) -> ReplyTranslationBlockState) -> [Piece] {
        pieces(blocks, suffix: suffix) { block in
            let s = state(block.id)
            if s.ended { return .text(s.kept || s.text.isEmpty ? block.source : inPlace(block, s.text)) }
            if !running { return .text(block.source) }
            return s.text.isEmpty ? .stop : .last(inPlace(block, s.text))
        }
    }

    /// What Copy copies in Original and Translation: the original with each finished translation after its block, on
    /// the next line (after a line break in a table cell, so the row stays one line).
    static func copiedBilingual(_ blocks: [ReplyTranslationBlock], suffix: String, state: (String) -> ReplyTranslationBlockState) -> String {
        var out = ""
        for block in blocks {
            out += block.prefix + block.source
            let s = state(block.id)
            guard s.ended, !s.kept, !s.text.isEmpty else { continue }
            out += block.kind == "cell" ? "<br>" + s.text : "\n" + (block.cont ?? "") + inPlace(block, s.text)
        }
        return out + suffix
    }

    /// What starts a line of a block's translation in `selectableBilingual` (`ReplyText` lays it out in the translation's
    /// size and ink, under its block): a private-use character, in no reply. A heading's has its own; a mark with no words
    /// after it is the room of a translation still to come.
    static let translationLine: Character = "\u{E001}"
    static let headingTranslationLine: Character = "\u{E002}"

    /// Original and Translation as Select Text lays it out over the reply (#21598): the reply with each block's mark (the
    /// space it draws before it, as the chat's), then the lines of the block's translation as its slot shows them
    /// (`ReplyTranslationSlotView`): what came so far, the room of one still to come while it runs, nothing for a block
    /// that keeps its source. A table cell's after a line break in the cell (its table is a picture there, copied as its
    /// Markdown, as Copy has it). Each piece on its line of the original, as `bilingualPieces`.
    static func selectableBilingual(_ blocks: [ReplyTranslationBlock], suffix: String, running: Bool,
                                    state: (String) -> ReplyTranslationBlockState) -> [Piece] {
        pieces(blocks, suffix: suffix) { block in
            let s = state(block.id)
            let shows = !s.kept && !s.text.isEmpty
            if block.kind == "cell" { return .text(shows ? block.source + "<br>" + s.text : block.source) }
            guard shows || (running && !s.kept) else { return .text(block.source + slot(block.id)) }
            let mark = String(block.kind == "heading" ? headingTranslationLine : translationLine)
            let lines = shows ? s.text.components(separatedBy: "\n").filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty } : [""]
            return .text(block.source + slot(block.id) + lines.map { "\n" + mark + $0 }.joined())
        }
    }

    /// The reply as Select Text lays it out: all of `pieces`, or for an answer drawn in parts (`parts`: the lines of the
    /// original they start on) each part's pieces cut as the chat cuts them, a blank line between two, with the lines of
    /// that text its parts start on (a part with nothing to show starts past the part before it).
    static func selectable(_ pieces: [Piece], parts: [Int]) -> (text: String, parts: [Int]) {
        guard !parts.isEmpty else { return (joined(pieces), []) }
        var text = "", starts: [Int] = [], line = 0
        for (n, start) in parts.enumerated() {
            let shown = part(pieces, lines: start..<(n + 1 < parts.count ? parts[n + 1] : Int.max))
            guard !shown.isEmpty else {
                starts.append(text.isEmpty ? line : line + 1)
                continue
            }
            if !text.isEmpty {
                text += "\n\n"
                line += 2
            }
            starts.append(line)
            text += shown
            line += shown.reduce(0) { $1 == "\n" ? $0 + 1 : $0 }
        }
        return (text, starts)
    }

    static func joined(_ pieces: [Piece]) -> String { pieces.map(\.text).joined() }

    /// The pieces on lines `lines` of the original, as `AnswerParts` cuts a long answer: trailing blank lines dropped.
    static func part(_ pieces: [Piece], lines: Range<Int>) -> String {
        let text = pieces.filter { lines.contains($0.line) }.map(\.text).joined()
        var rows = text.components(separatedBy: "\n")
        while let last = rows.last, last.trimmingCharacters(in: .whitespaces).isEmpty { rows.removeLast() }
        return rows.joined(separator: "\n")
    }

    /// Part `index` of `parts` (the original's, `AnswerPartMemo.parts`) cut from `pieces`, with what the part carries
    /// after its lines (the answer's link definitions).
    static func part(_ pieces: [Piece], of parts: [AnswerParts.Part], index: Int, original: [Piece]) -> String {
        let lines = parts[index].line..<(index + 1 < parts.count ? parts[index + 1].line : Int.max)
        let source = part(original, lines: lines)
        let tail = parts[index].text.hasPrefix(source) ? String(parts[index].text.dropFirst(source.count)) : ""
        let text = part(pieces, lines: lines)
        return text.isEmpty ? "" : text + tail
    }
}

// MARK: - One translation

/// Where a translation is.
nonisolated enum ReplyTranslationPhase: Sendable {
    case idle, starting, streaming, done, failed, stopped
}

/// One block's translation as it comes: each slot under its block reads its own, so a piece redraws one slot.
@MainActor @Observable
final class ReplyTranslationSlot {
    fileprivate(set) var state = ReplyTranslationBlockState()
}

/// One reply's translation into one language: the hub's blocks and what came for each, how it shows, and the requests
/// that bring it (one run at a time).
@MainActor @Observable
final class ReplyTranslationEntry {
    let text: String
    let target: String
    @ObservationIgnored private let client: ReplyTranslationClient

    private(set) var phase: ReplyTranslationPhase = .idle
    /// The hub's blocks; nil before the start, and for an older hub's whole translation.
    private(set) var blocks: [ReplyTranslationBlock]?
    private(set) var suffix = ""
    /// An older hub's whole translation (no blocks).
    private(set) var whole: String?
    /// Why it failed (shown under the reply, the original still there).
    private(set) var error: String?
    /// The hub's words while the model is busy (it goes on by itself).
    private(set) var notice: String?
    /// On screen (Translate pressed), and how.
    private(set) var shown = false
    private(set) var mode: ReplyTranslationMode = .bilingual

    @ObservationIgnored private var slots: [String: ReplyTranslationSlot] = [:]
    @ObservationIgnored private var everShown = false
    @ObservationIgnored private var run: Run?
    @ObservationIgnored private var views = 0
    @ObservationIgnored private var stopping: Task<Void, Never>?
    /// Stopped because nothing showed it (or the app left): shown again, it goes on.
    @ObservationIgnored private var resumable = false
    @ObservationIgnored private var busyRetried = false
    /// The default way it shows the first time (Settings › Translation), read then.
    @ObservationIgnored var defaultMode: () -> ReplyTranslationMode = { TranslationPrefs.replyMode }

    /// The longest busy pause (Retry-After, seconds) a translation waits out before asking once more (#20110).
    static let busyRetryMost = 60
    /// Polls that may fail in a row (a dropped connection) before the translation fails.
    static let pollRetries = 3
    /// How long after its last view goes a running translation is stopped: a view drawn again at once keeps it.
    @ObservationIgnored var detachGrace: Duration = .milliseconds(300)

    @MainActor private final class Run {
        var id: String?
        var cancelled = false
        var task: Task<Void, Never>?
    }

    init(text: String, target: String, client: ReplyTranslationClient) {
        self.text = text
        self.target = target
        self.client = client
    }

    /// Running on the hub, or about to.
    var running: Bool { phase == .starting || phase == .streaming }

    /// Something of the translation the reader can already see.
    var hasText: Bool {
        whole != nil || slots.values.contains { !$0.state.text.isEmpty } || (blocks != nil && phase == .done)
    }

    /// On screen: shown, unless it failed before anything came.
    var visible: Bool { shown && (blocks != nil || whole != nil) && !(phase == .failed && !hasText) }

    /// Translation Only's text, an older hub's whole one, or a reply whose blocks do not give it back: shown in place of
    /// the reply rather than under its blocks.
    var inPlace: Bool {
        guard blocks != nil || whole != nil else { return false }
        return whole != nil || mode == .translation || !layoutMatches
    }

    /// Whether the blocks give the reply back exactly.
    var layoutMatches: Bool {
        guard let blocks else { return false }
        return ReplyTranslationText.layoutMatches(text, blocks: blocks, suffix: suffix)
    }

    /// The hub found nothing to translate: the reply is already in the target language.
    var nothingToTranslate: Bool { blocks?.isEmpty == true && phase == .done }

    /// Both ways to show it make sense (there are blocks to show under).
    var switchable: Bool { whole == nil && blocks?.isEmpty == false && layoutMatches }

    /// Block `id`'s translation as it comes (a view reads its own).
    func slot(_ id: String) -> ReplyTranslationSlot {
        if let s = slots[id] { return s }
        let s = ReplyTranslationSlot()
        slots[id] = s
        return s
    }

    func state(_ id: String) -> ReplyTranslationBlockState { slots[id]?.state ?? .init() }

    /// Original and Translation: the reply with each block's mark (the same every time).
    func bilingualPieces() -> [ReplyTranslationText.Piece] {
        ReplyTranslationText.bilingualPieces(blocks ?? [], suffix: suffix)
    }

    /// Translation Only (or an older hub's whole translation): reads every block it shows.
    func translatedPieces() -> [ReplyTranslationText.Piece] {
        if let whole { return [.init(text: whole, line: 0)] }
        return ReplyTranslationText.translatedPieces(blocks ?? [], suffix: suffix, running: running) { state($0) }
    }

    /// What Copy copies while it shows: what is on screen.
    func copied() -> String {
        if let whole { return whole }
        guard let blocks else { return text }
        if inPlace { return ReplyTranslationText.joined(translatedPieces()) }
        return ReplyTranslationText.copiedBilingual(blocks, suffix: suffix) { state($0) }
    }

    /// What Select Text lays out over the reply while this shows (#21598): the words as drawn, in place or under each
    /// block. parts: the lines of the original an answer drawn in parts starts each part on (empty: drawn whole);
    /// returned, the lines of this text they start on.
    func selectable(parts: [Int]) -> (text: String, parts: [Int]) {
        if let whole { return (whole, parts.isEmpty ? [] : [0]) } // an older hub's: all of it in the first part
        let pieces = inPlace ? translatedPieces()
            : ReplyTranslationText.selectableBilingual(blocks ?? [], suffix: suffix, running: running) { state($0) }
        return ReplyTranslationText.selectable(pieces, parts: parts)
    }

    /// Switches how this reply's translation shows (bilingual or in place): display only, nothing to do with audio.
    func setDisplayMode(_ next: ReplyTranslationMode) {
        guard next != mode else { return }
        mode = next
    }

    /// Show it: ask the hub when nothing is running or done yet. The first time it takes the default way.
    func show() {
        if !everShown { mode = defaultMode() }
        everShown = true
        shown = true
        error = nil
        if phase != .done && !running { start() }
    }

    /// Back to the original. A running translation stops: nobody reads it.
    func hide() {
        shown = false
        resumable = false
        if running { stop() }
    }

    /// A view of it is on screen; the returned function says it went away. The last one going stops a running
    /// translation a moment later; drawn again, a translation stopped so goes on.
    func attach() -> @MainActor () -> Void {
        views += 1
        stopping?.cancel()
        stopping = nil
        if views == 1, shown, resumable, phase == .stopped { start() }
        let attachment = Attachment()
        return { [weak self] in
            guard attachment.on, let self else { return }
            attachment.on = false
            self.views -= 1
            guard self.views == 0, self.running else { return }
            let grace = self.detachGrace
            self.stopping = Task { @MainActor [weak self] in
                try? await Task.sleep(for: grace)
                guard let self, !Task.isCancelled, self.views == 0, self.running else { return }
                self.stop(resumable: true)
            }
        }
    }

    /// One view's hold on the translation, let go once.
    @MainActor private final class Attachment {
        var on = true
    }

    /// The app went to the background: no polls there; back in front with a view on screen, it goes on.
    func pause() {
        if running { stop(resumable: true) }
    }

    func resume() {
        if views > 0, shown, resumable, phase == .stopped { start() }
    }

    /// Cancels the translation on the hub and stops asking. What came stays for the next start.
    func stop(resumable: Bool = false) {
        let current = run
        run = nil
        if let current {
            current.cancelled = true
            current.task?.cancel()
            if let id = current.id { Task { await client.cancel(id) } }
        }
        dropPartial()
        if running { phase = .stopped }
        self.resumable = resumable
        notice = nil
    }

    /// A block's deltas without its end: not shown once the translation stops or fails.
    private func dropPartial() {
        for slot in slots.values where !slot.state.ended && !slot.state.text.isEmpty { slot.state.text = "" }
    }

    private func start(busyRetried: Bool = false) {
        run?.cancelled = true
        run?.task?.cancel()
        let current = Run()
        run = current
        dropPartial() // the hub sends each block again from its start
        phase = .starting
        error = nil
        notice = nil
        resumable = false
        self.busyRetried = busyRetried
        current.task = Task { [weak self] in await self?.drive(current) }
    }

    private func live(_ current: Run) -> Bool { run === current && !current.cancelled }

    private func drive(_ current: Run) async {
        do {
            // The start is not cancelled: one stopped meanwhile is cancelled on the hub as soon as its id is known.
            var answer = try await client.start(text, target)
            guard live(current) else {
                if let id = answer.id { await client.cancel(id) }
                return
            }
            guard let id = answer.id else { // an older hub: the whole translation at once
                guard let whole = answer.text, !whole.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                    throw APIError(status: 502, message: String(localized: "Translation failed. Try again."))
                }
                self.whole = whole
                finish(current)
                return
            }
            current.id = id
            var cursor = 0
            var failures = 0
            while true {
                cursor = answer.next ?? cursor
                if let end = apply(answer.events ?? []) {
                    if end.type == "done" { return finish(current) }
                    return await failed(current, end)
                }
                do {
                    answer = try await client.poll(id, cursor)
                    failures = 0
                } catch {
                    guard live(current) else { return }
                    if let e = error as? APIError {
                        if e.code == "translation_gone" { return restart(current) } // the hub let it go (or restarted)
                        throw e
                    }
                    failures += 1
                    if failures > Self.pollRetries { throw error }
                    try? await client.sleep(.milliseconds(300 * failures))
                    answer = .init(id: id, events: [], next: cursor)
                }
                guard live(current) else { return }
            }
        } catch {
            guard live(current) else { return }
            let api = error as? APIError
            await failed(current, .init(type: "error", code: api?.code, error: error.shown))
        }
    }

    /// Takes a poll's events; the last one when it ended the translation.
    private func apply(_ events: [ReplyTranslationEvent]) -> ReplyTranslationEvent? {
        var end: ReplyTranslationEvent?
        for ev in events {
            switch ev.type {
            case "start":
                blocks = ev.blocks ?? []
                suffix = ev.suffix ?? ""
                phase = .streaming
            case "delta":
                guard let id = ev.id else { break }
                let s = slot(id)
                if !s.state.ended { s.state.text += ev.text ?? "" }
                notice = nil
            case "end":
                guard let id = ev.id else { break }
                let kept = ev.kept == true
                slot(id).state = .init(text: kept ? "" : ev.text ?? "", ended: true, kept: kept)
                notice = nil
            case "wait":
                notice = ev.error
            case "done", "error":
                end = ev
            default:
                break
            }
        }
        return end
    }

    private func finish(_ current: Run) {
        if run === current { run = nil }
        phase = .done
        notice = nil
    }

    /// A failure: a busy model is waited out once (Retry-After, at most `busyRetryMost` seconds), the hub's words
    /// shown meanwhile; anything else ends the translation with its words, what came kept for an explicit retry.
    private func failed(_ current: Run, _ ev: ReplyTranslationEvent) async {
        if ev.code == "cancelled" { return }
        dropPartial()
        if ev.code == "model_busy", let wait = ev.retryAfter, wait <= Self.busyRetryMost, !busyRetried {
            busyRetried = true
            notice = ev.error
            phase = .starting
            do { try await client.sleep(.seconds(wait)) } catch { return }
            guard live(current) else { return }
            return restart(current, busyRetried: true)
        }
        if run === current { run = nil }
        phase = .failed
        notice = nil
        let words = ev.error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        error = words.isEmpty ? String(localized: "Translation failed. Try again.") : words
    }

    /// Asks again: the hub sends at once what it translated before.
    private func restart(_ current: Run, busyRetried: Bool = false) {
        guard live(current) else { return }
        start(busyRetried: busyRetried)
    }

    #if DEBUG
    /// Tests and screenshots: the events as if the hub sent them, without asking it.
    func receiveForTesting(_ events: [ReplyTranslationEvent], shown: Bool = true, mode: ReplyTranslationMode? = nil) {
        self.shown = shown
        everShown = true
        if let mode { self.mode = mode }
        if phase == .idle { phase = .starting }
        if let end = apply(events) {
            phase = end.type == "done" ? .done : .failed
            if end.type == "error" { error = end.error }
        }
    }
    #endif
}

// MARK: - The app's translations

/// What a reply row shows: the translation pressed on it (nil: the original). Each row reads its own, so a translation
/// shown on one reply redraws only that reply.
@MainActor @Observable
final class ReplyTranslationRow {
    /// The row's `RowMemo.renderKey`.
    let key: String
    fileprivate(set) var entry: ReplyTranslationEntry?

    init(key: String) { self.key = key }

    /// Its translation of `text` while that shows instead of the words (`ReplyTranslationSwitch`), and what Select Text
    /// lays out then (`selectableInLift`); nil: the words show.
    func shown(for text: String) -> ReplyTranslationEntry? {
        guard let entry, entry.visible, entry.target == ReplyTranslations.target, entry.text == text else { return nil }
        return entry
    }
}

/// The app's reply translations: one per hub, target and exact text (showing, hiding, switching how it shows or opening
/// the reply again never asks again), and which one each reply row shows.
@MainActor
final class ReplyTranslations {
    static let shared = ReplyTranslations()

    private var entries: [String: ReplyTranslationEntry] = [:]
    private var order: [String] = []
    private var rows: [String: ReplyTranslationRow] = [:]
    /// Translations kept at once; the oldest that is not running goes first.
    static let kept = 200
    static let rowsKept = 2_000

    /// The hub client for a group ("" the default one); replaced by tests.
    var client: @MainActor (String) -> ReplyTranslationClient? = { group in AppModel.shared.api(group).map(ReplyTranslationClient.hub) }

    init(observesApp: Bool = true) {
        guard observesApp else { return }
        // No polls in the background: the hub stops a translation nobody asks for after 10 s anyway; this tells it now.
        NotificationCenter.default.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { @Sendable _ in
            MainActor.assumeIsolated { ReplyTranslations.shared.entries.values.forEach { $0.pause() } }
        }
        NotificationCenter.default.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { @Sendable _ in
            MainActor.assumeIsolated { ReplyTranslations.shared.entries.values.forEach { $0.resume() } }
        }
    }

    /// The target of a reply's translation: the interface language, as the web's.
    static var target: String { LanguageStore.shared.launched }

    /// Reply row `key`'s (`RowMemo.renderKey`): what it shows.
    func row(_ key: String) -> ReplyTranslationRow {
        if let r = rows[key] { return r }
        if rows.count >= Self.rowsKept {
            for (k, r) in rows where r.entry == nil { rows[k] = nil }
        }
        let r = ReplyTranslationRow(key: key)
        rows[key] = r
        return r
    }

    /// The translation of `text` into `target` on group `group`'s hub (made, not started, when there is none).
    func entry(text: String, target: String, group: String) -> ReplyTranslationEntry? {
        let key = [group, target, text].joined(separator: "\u{0}")
        if let e = entries[key] {
            order.removeAll { $0 == key }
            order.append(key)
            return e
        }
        guard let client = client(group) else { return nil }
        let e = ReplyTranslationEntry(text: text, target: target, client: client)
        entries[key] = e
        order.append(key)
        var i = 0
        while entries.count > Self.kept, i < order.count {
            let old = order[i]
            if let o = entries[old], !o.running, !rows.values.contains(where: { $0.entry === o }) {
                entries[old] = nil
                order.remove(at: i)
            } else {
                i += 1
            }
        }
        return e
    }

    /// Translate on row `key`: shows it, or hides it when it shows; stops it while it runs.
    func toggle(row key: String, text: String, group: String) {
        let r = row(key)
        if let e = r.entry, e.target == Self.target {
            if e.running { e.hide() } else if e.visible { e.hide() } else { e.show() }
            return
        }
        guard let e = entry(text: text, target: Self.target, group: group) else { return }
        r.entry = e
        e.show()
    }

    /// Identical replies on other rows or hubs can have different translations showing.
    func copied(row key: String, text: String) -> String {
        guard let entry = rows[key]?.entry, entry.text == text, entry.visible else { return text }
        return entry.copied()
    }

    #if DEBUG
    /// Screenshots and tests: row `key` shows `entry`.
    func show(_ entry: ReplyTranslationEntry, row key: String) { row(key).entry = entry }

    /// `-showReplyTranslation bilingual|translation` (screenshots): a reply in another language than the interface's
    /// is translated as its footer appears, shown that way (the setting is not changed).
    func showForScreenshots(row key: String, text: String, group: String) {
        guard let raw = UserDefaults.standard.string(forKey: "showReplyTranslation"), let mode = ReplyTranslationMode(rawValue: raw),
              row(key).entry == nil, TranslationPrefs.isForeign(text, target: Self.target),
              let e = entry(text: text, target: Self.target, group: group) else { return }
        e.defaultMode = { mode }
        row(key).entry = e
        e.show()
    }
    #endif
}
