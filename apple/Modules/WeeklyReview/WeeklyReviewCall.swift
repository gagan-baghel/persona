import Foundation
import Observation
import PersonaWire
import SwiftUI

/// What the owner says in a pause between a review's pages on its meeting call (#19127): turn the page, hear it again,
/// stop, or a question for Persona. Plain text in, so the tests read it without a call. A command is a short phrase: a
/// longer one that has a command's word in it ("what's first up next week?") is a question.
nonisolated enum WeeklyReviewCallCommand: Equatable, Sendable {
    case next
    case back
    case again
    case stop
    case question(String)

    static func of(_ said: String) -> WeeklyReviewCallCommand {
        let text = said.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isShort(text) else { return .question(text) }
        if UrgentCallReply.says(text, stopWords) { return .stop }
        if UrgentCallReply.says(text, againWords) { return .again }
        if UrgentCallReply.says(text, backWords) { return .back }
        if UrgentCallReply.says(text, nextWords) { return .next }
        return .question(text)
    }

    /// Few enough words to be a command: four in Latin letters, eight characters otherwise.
    static func isShort(_ text: String) -> Bool {
        if text.unicodeScalars.allSatisfy({ $0.isASCII }) {
            return text.split(whereSeparator: { $0.isWhitespace }).count <= 4
        }
        return UrgentCallReply.normalized(text).count <= 8
    }

    // The words, i18n-ignore: they are matched against what the speech recognizer heard, not shown.
    static let nextWords = ["下一页", "下一个", "继续", "跳过", "往下", "next", "skip", "go on", "continue", "move on", "次", "スキップ", "続けて"] // i18n-ignore
    static let backWords = ["上一页", "前一页", "返回", "回去", "back", "previous", "go back", "前のページ", "戻って", "戻る"] // i18n-ignore
    static let againWords = ["再讲一遍", "再说一遍", "重复", "没听清", "again", "repeat", "say that again", "もう一度", "繰り返して"] // i18n-ignore
    static let stopWords = ["先到这", "就到这", "到这里", "结束", "挂断", "挂了", "不用了", "stop", "that's enough", "hang up", "bye", "that's all",
                            "ここまで", "終わり", "切って", "以上"] // i18n-ignore
}

#if os(iOS)
/// One review meeting call's walk through its review (docs/assistant/weekly-review.md "The call"): Persona reads each
/// page's script with the call's voice and pauses; the owner may turn the page, hear it again, stop, or ask. A question
/// goes to the call's conversation, which the hub started with the review, and its answer is read out. Taps on the call's
/// page turn it too, cutting what is being said. The page shows `index`, so it follows the voice.
@MainActor @Observable final class WeeklyReviewCallWalk {
    /// The conversation's answer to a question, read after the message the walk sent (nil: none in time).
    typealias Answer = @MainActor (_ call: UrgentCallSession, _ question: String) async -> String?

    let callID: String
    private(set) var review: WeeklyReview?
    /// The page Persona is on (and the call's page shows).
    private(set) var index = 0

    /// A page the owner turned to on the call's page, for the walk to take up once what it was saying is cut.
    @ObservationIgnored private var turned: Int?
    @ObservationIgnored private let answer: Answer

    /// How long a pause between pages waits for the owner to start speaking before the next page.
    static let pause: TimeInterval = 3
    /// How long the conversation has to answer a question before the walk goes on without it.
    static let answerWait: Duration = .seconds(45)

    init(callID: String, answer: @escaping Answer = WeeklyReviewCallWalk.conversationAnswer) {
        self.callID = callID
        self.answer = answer
    }

    var pages: [WeeklyReviewPage] { review?.pages ?? [] }

    /// The owner turned to `page` on the call's page: shown at once, and the walk goes there (what is being said stops).
    func turn(to page: Int, on call: UrgentCallSession) {
        guard pages.indices.contains(page), page != index else { return }
        index = page
        turned = page
        call.interrupt()
    }

    /// Reads review `id` and walks it on `call`; false when it could not be read (or has no pages).
    func run(_ id: WeeklyReviewID, on call: UrgentCallSession, read: @MainActor (WeeklyReviewID) async -> WeeklyReview?) async -> Bool {
        guard let r = await read(id), r.state == .ready, let pages = r.pages, !pages.isEmpty else { return false }
        review = r
        index = 0
        await walk(r, pages: pages, on: call)
        return true
    }

    private func walk(_ r: WeeklyReview, pages: [WeeklyReviewPage], on call: UrgentCallSession) async {
        await call.say(String(localized: "This is Persona, for your weekly review meeting: \(r.title). I'll go a page at a time and pause after each. Say “next”, “back”, “again” or “stop”, or just ask me something.",
                              comment: "Weekly review meeting call: the first thing Persona says; the review's title"))
        var i = takeTurn() ?? 0
        pages: while i < pages.count {
            guard going(call) else { return }
            index = i
            await call.say(Self.line(pages[i]))
            if let t = takeTurn() {
                i = t
                continue
            }
            while going(call) {
                let heard = await call.hearOwner(within: Self.pause)
                if let t = takeTurn() {
                    i = t
                    continue pages
                }
                guard going(call) else { return }
                guard let heard else {
                    i += 1
                    continue pages
                }
                call.add(.owner, heard)
                switch WeeklyReviewCallCommand.of(heard) {
                case .next:
                    i += 1
                    continue pages
                case .back:
                    i = max(0, i - 1)
                    continue pages
                case .again:
                    continue pages
                case .stop:
                    await call.say(String(localized: "Okay, we'll stop here. The review stays in Settings › Weekly Review. Goodbye."))
                    return
                case .question(let q):
                    await ask(q, on: call)
                }
            }
            return
        }
        await finish(on: call)
    }

    /// The last page is done: one more chance to ask, then goodbye.
    private func finish(on call: UrgentCallSession) async {
        await call.say(String(localized: "That's the week. Anything you'd like to ask before we finish?"))
        for _ in 0..<3 where going(call) {
            guard let heard = await call.hearOwner(within: Self.pause * 2), going(call) else { break }
            call.add(.owner, heard)
            guard case .question(let q) = WeeklyReviewCallCommand.of(heard) else { break }
            await ask(q, on: call)
            await call.say(String(localized: "Anything else?"))
        }
        guard going(call) else { return }
        await call.say(String(localized: "Thanks, that's the review. Talk next week. Goodbye."))
    }

    /// Passes the question to the call's conversation and reads its answer out, or says where it will be.
    private func ask(_ question: String, on call: UrgentCallSession) async {
        await call.say(String(localized: "Let me check."))
        guard going(call) else { return }
        if let reply = await answer(call, question), !reply.isEmpty {
            guard going(call) else { return }
            await call.say(reply)
        } else if going(call) {
            await call.say(String(localized: "That's taking a while. The answer will be in the meeting's conversation; let's go on."))
        }
    }

    private func going(_ call: UrgentCallSession) -> Bool { !Task.isCancelled && call.phase != .ended }

    private func takeTurn() -> Int? {
        defer { turned = nil }
        return turned
    }

    /// What Persona says for a page: its script (#19381), else its title and lead.
    static func line(_ page: WeeklyReviewPage) -> String {
        if let script = page.script?.trimmingCharacters(in: .whitespacesAndNewlines), !script.isEmpty { return script }
        let language = DictationLanguage.language(of: LanguageStore.shared.launched)
        let spaced = !(language.hasPrefix("zh") || language == "ja")
        return [page.title, page.lead ?? ""].map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
            .map { UrgentCallSession.sentence($0, spaced: spaced) }.joined(separator: spaced ? " " : "")
    }

    /// The longest answer read out; the rest is in the conversation.
    static let answerMax = 600

    /// The conversation's answer: its assistant's words after the question, once they stop growing.
    static func conversationAnswer(_ call: UrgentCallSession, _ question: String) async -> String? {
        guard let key = call.conversation, let api = AppModel.shared.api(key.group) else { return nil }
        let latest = try? await api.items(key, beforeSeq: nil, turns: 1)
        let since = latest?.toSeq ?? latest?.items.map(\.seq).max() ?? 0
        guard await call.tell(question) else { return nil }
        let deadline = ContinuousClock.now + answerWait
        var last = ""
        while ContinuousClock.now < deadline, !Task.isCancelled, call.phase != .ended {
            try? await Task.sleep(for: .seconds(1.5))
            guard let newer = try? await api.items(key, afterSeq: since) else { continue }
            let said = replyText(newer.items)
            if !said.isEmpty, said == last { return String(said.prefix(answerMax)) }
            last = said
        }
        return last.isEmpty ? nil : String(last.prefix(answerMax))
    }

    /// The assistant's words among `items`, in order.
    nonisolated static func replyText(_ items: [Item]) -> String {
        items.filter { $0.role == "assistant" && $0.kind == .text && $0.narration != true }
            .compactMap { $0.text?.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
            .joined(separator: "\n")
    }
}

/// The weekly-review module's side of a review meeting's call (`ReviewMeetingCall`): one walk at a time, the one the
/// call page shows.
@MainActor @Observable final class WeeklyReviewCalls: ReviewMeetingCall {
    static let shared = WeeklyReviewCalls()

    private(set) var current: WeeklyReviewCallWalk?

    func walk(_ review: String, on call: UrgentCallSession) async -> Bool {
        let walk = WeeklyReviewCallWalk(callID: call.id)
        current = walk
        let group = call.ring.group
        let ok = await walk.run(WeeklyReviewID(rawValue: review), on: call) { id in
            try? await AppModel.shared.api(group)?.weeklyReview(id)
        }
        if !ok, current === walk { current = nil }
        return ok
    }

    func page(_ call: UrgentCallSession) -> AnyView? {
        guard let walk = current, walk.callID == call.id, walk.review != nil else { return nil }
        return AnyView(WeeklyReviewCallView(call: call, walk: walk))
    }

    #if DEBUG
    /// `-showReviewCallSample YES` (with `-showWeeklyReviewSample YES`): the call page a little into the sample review's
    /// meeting, on page `-weeklyReviewPage <n>`, with no ring or audio.
    func showSample() {
        guard let sample = WeeklyReviewSample.current, let pages = sample.review.pages, !pages.isEmpty else { return }
        let page = min(WeeklyReviewSample.startPage, pages.count - 1)
        let ring = UrgentCallRing(id: "call_review_sample", title: String(localized: "Weekly Review Meeting"), manager: "",
                                  conversationID: "", attempt: 1, group: AppModel.shared.hub?.group ?? "", kind: UrgentCallRing.review)
        let session = UrgentCallSession(ring: ring, reviewCall: { nil }) { _ in UrgentCallPresenter.shared.session = nil }
        let walk = WeeklyReviewCallWalk(callID: ring.id)
        walk.sample(sample.review, page: page)
        current = walk
        session.sampleReview(saying: WeeklyReviewCallWalk.line(pages[page]))
        UrgentCallPresenter.shared.session = session
    }
    #endif
}

#if DEBUG
extension WeeklyReviewCallWalk {
    /// The sample's review, on `page`.
    func sample(_ r: WeeklyReview, page: Int) {
        review = r
        index = page
    }
}
#endif
#endif
