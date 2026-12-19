import Foundation
import PersonaWire
import PushKit
import SwiftUI
import Testing
@testable import Persona

/// The weekly review meeting's call on the phone (#19127, docs/assistant/weekly-review.md "The call"): the ring and the
/// call's matter say it is a review's, the call is named for the meeting, the voice walks the review a page at a time
/// (turned by words or taps), a question goes to the call's conversation and its answer is read out, and the call ends
/// when its time is up. Fixtures are synthetic.
@MainActor
struct WeeklyReviewCallTests {
    // MARK: What the owner says

    @Test func shortPhrasesTurnThePageLongerOnesAreQuestions() {
        #expect(WeeklyReviewCallCommand.of("下一页") == .next)
        #expect(WeeklyReviewCallCommand.of("Next") == .next)
        #expect(WeeklyReviewCallCommand.of("skip it") == .next)
        #expect(WeeklyReviewCallCommand.of("上一页") == .back)
        #expect(WeeklyReviewCallCommand.of("go back") == .back)
        #expect(WeeklyReviewCallCommand.of("再讲一遍") == .again)
        #expect(WeeklyReviewCallCommand.of("say that again") == .again)
        #expect(WeeklyReviewCallCommand.of("先到这吧") == .stop)
        #expect(WeeklyReviewCallCommand.of("ここまで") == .stop)
        #expect(WeeklyReviewCallCommand.of("What's first up next week?") == .question("What's first up next week?"))
        #expect(WeeklyReviewCallCommand.of("账单方案为什么卡住了，是在等谁？") == .question("账单方案为什么卡住了，是在等谁？"))
    }

    // MARK: The ring and the call

    @Test func aReviewRingAndItsMatter() throws {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let info: [AnyHashable: Any] = ["urgent_call": ["id": "call_r", "title": "周回顾会议", "conversation_id": "conv", "attempt": 1,
                                                        "kind": "review"],
                                        "iat": now.timeIntervalSince1970, PushCrypto.groupKey: "home"]
        let ring = try #require(UrgentCallRing(info: info, now: now))
        #expect(ring.isReview)
        var urgent = info
        urgent["urgent_call"] = ["id": "call_u", "title": "云账单扣费失控"]
        #expect(UrgentCallRing(info: urgent, now: now)?.isReview == false) // a hub from before names no kind

        let raw = #"{"id":"call_r","title":"周回顾会议","body":"第 49 周回顾会议","why":"review","state":"ringing","kind":"review","review":"2026-W49","max_seconds":600}"#
        let matter = try JSONDecoder().decode(UrgentCallInfo.self, from: Data(raw.utf8))
        #expect(matter.kind == "review" && matter.review == "2026-W49" && matter.maxSeconds == 600)
    }

    @Test func aReviewCallIsNamedForTheMeetingNeverUrgent() {
        #expect(UrgentCallCenter.callName(title: "周回顾会议", details: true, review: true) == "周回顾会议")
        let hidden = UrgentCallCenter.callName(title: "周回顾会议", details: false, review: true)
        #expect(hidden == String(localized: "Weekly Review Meeting"))
        #expect(hidden != UrgentCallCenter.callName(title: nil, details: false)) // not "Persona Urgent Call"
    }

    // MARK: The walk

    /// Pages turned by silence and words, a question answered from the conversation, then the end of the week and goodbye.
    @Test func theWalkReadsEachPageAndTurnsAsTheOwnerSays() async {
        let voice = Scripted([nil, "上一页", "下一页", nil, "账单方案为什么卡住了，是在等谁？", nil, nil])
        var asked: [String] = []
        let walker = TestWalker(review: Self.review) { _, q in
            asked.append(q)
            return "在等设计师的反馈。"
        }
        let session = Self.session(voice: voice, walker: walker)
        await Self.run(session)

        #expect(walker.last?.callID == session.id)
        let pages = voice.said.filter { ["A 页。", "B 页。", "C 页。"].contains($0) }
        #expect(pages == ["A 页。", "B 页。", "A 页。", "B 页。", "C 页。"])
        #expect(asked == ["账单方案为什么卡住了，是在等谁？"])
        #expect(voice.said.contains("在等设计师的反馈。"))
        #expect(voice.said.last == String(localized: "Thanks, that's the review. Talk next week. Goodbye."))
        #expect(session.phase == .ended)
        #expect(session.lines.contains { $0.who == .owner && $0.text == "上一页" })
    }

    @Test func stopEndsTheCallWherever() async {
        let voice = Scripted(["先到这"])
        let walker = TestWalker(review: Self.review) { _, _ in nil }
        let session = Self.session(voice: voice, walker: walker)
        await Self.run(session)
        #expect(voice.said.filter { $0.hasSuffix("页。") } == ["A 页。"])
        #expect(voice.said.last == String(localized: "Okay, we'll stop here. The review stays in Settings › Weekly Review. Goodbye."))
    }

    @Test func aReviewNotReadTalksAsAnUrgentCall() async {
        let voice = Scripted(["挂断"])
        let walker = TestWalker(review: nil) { _, _ in nil }
        let session = Self.session(voice: voice, walker: walker)
        await Self.run(session)
        #expect(voice.said.first == session.introduction())
        #expect(!voice.said.contains("A 页。"))
    }

    /// A tap on the call's page cuts what Persona is saying and goes there.
    @Test func aTapTurnsThePageAndCutsTheLine() async {
        let voice = Held()
        let walker = TestWalker(review: Self.review) { _, _ in nil }
        let session = Self.session(voice: voice, walker: walker)
        session.start()
        await Self.waitUntil { voice.said.count == 1 } // the opening
        voice.endLine()
        await Self.waitUntil { voice.said.last == "A 页。" }
        let walk = walker.last
        #expect(walk != nil)
        walk?.turn(to: 2, on: session)
        #expect(walk?.index == 2)
        await Self.waitUntil { voice.said.last == "C 页。" }
        #expect(voice.said.filter { $0.hasSuffix("页。") } == ["A 页。", "C 页。"])
        #expect(voice.stops >= 1)
        session.hangUp()
    }

    /// The meeting's time is up: Persona stops wherever it is, says so, and the call ends.
    @Test func theCallEndsWhenItsTimeIsUp() async {
        let voice = Held()
        let walker = TestWalker(review: Self.review) { _, _ in nil }
        var ended = false
        let session = UrgentCallSession(ring: Self.ring, voice: voice, info: Self.matter, reviewCall: { walker }) { _ in ended = true }
        session.start()
        await Self.waitUntil { voice.said.count == 1 } // the opening
        voice.endLine()
        await Self.waitUntil { voice.said.last == "A 页。" }
        let closing = String(localized: "That's our time, so I'll stop here. Goodbye.")
        Task { await session.timeUp() }
        await Self.waitUntil { voice.said.last == closing }
        voice.endLine()
        await Self.waitUntil { ended }
        #expect(ended && session.phase == .ended)
        #expect(voice.said.last == closing) // the walk said nothing after
    }

    // MARK: Taking calls

    /// A booked meeting keeps the phone registered for calls with urgent calls off, and at launch.
    @Test func aBookedMeetingKeepsThePhoneTakingCalls() throws {
        let suite = "review-call-" + UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(true, forKey: UrgentCallPush.reviewKey) // a meeting booked when the app last ran
        var registries: [PKPushRegistry] = []
        let push = UrgentCallPush(isiOSAppOnMac: false, defaults: defaults, makeRegistry: {
            let registry = PKPushRegistry(queue: nil)
            registries.append(registry)
            return registry
        })
        defer {
            for registry in registries {
                registry.delegate = nil
                registry.desiredPushTypes = []
            }
        }
        push.start()
        push.set(on: false) // urgent calls off: the meeting still wants calls
        let registry = try #require(registries.count == 1 ? registries.first : nil)
        #expect(registry.desiredPushTypes == Set([PKPushType.voIP]))
        #expect(!defaults.bool(forKey: UrgentCallPush.onKey) && defaults.bool(forKey: UrgentCallPush.reviewKey))
    }

    // MARK: Helpers

    private static let ring = UrgentCallRing(id: "call_review", title: "周回顾会议", manager: "", conversationID: "conv", attempt: 1,
                                             group: "review-call-test", kind: UrgentCallRing.review)
    private static let matter: UrgentCallInfo = {
        let raw = #"{"id":"call_review","title":"周回顾会议","body":"第 49 周回顾会议","why":"review","state":"answered","kind":"review","review":"2026-W49"}"#
        return try! JSONDecoder().decode(UrgentCallInfo.self, from: Data(raw.utf8))
    }()

    private static let review: WeeklyReview = {
        WeeklyReview(id: WeeklyReviewID(rawValue: "2026-W49"), state: .ready, from: "2026-11-28T00:00:00+08:00",
                     to: "2026-12-04T17:00:00+08:00", version: 1, title: "第 49 周回顾", updatedAt: "2026-12-04T17:00:00+08:00",
                     pages: ["A", "B", "C"].map { WeeklyReviewPage(kind: .highlights, title: $0, script: "\($0) 页。") })
    }()

    private static func session(voice: any UrgentCallSpeech, walker: TestWalker) -> UrgentCallSession {
        UrgentCallSession(ring: ring, voice: voice, info: matter, reviewCall: { walker }) { _ in }
    }

    /// Starts the call and returns once it ended.
    private static func run(_ session: UrgentCallSession) async {
        session.start()
        await waitUntil { session.phase == .ended }
    }

    private static func waitUntil(_ condition: () -> Bool) async {
        let deadline = Date.now.addingTimeInterval(3)
        while !condition(), Date.now < deadline { try? await Task.sleep(for: .milliseconds(5)) }
    }

    /// Walks `review` as the module does, with the test's answers; nil review: it could not be read.
    final class TestWalker: ReviewMeetingCall {
        let review: WeeklyReview?
        let answer: WeeklyReviewCallWalk.Answer
        private(set) var last: WeeklyReviewCallWalk?

        init(review: WeeklyReview?, answer: @escaping WeeklyReviewCallWalk.Answer) {
            self.review = review
            self.answer = answer
        }

        func walk(_ review: String, on call: UrgentCallSession) async -> Bool {
            let walk = WeeklyReviewCallWalk(callID: call.id, answer: answer)
            last = walk
            let r = self.review
            return await walk.run(WeeklyReviewID(rawValue: review), on: call) { _ in r }
        }

        func page(_ call: UrgentCallSession) -> AnyView? { nil }
    }

    /// A voice that says at once and hears the owner's lines in order (nil: silence).
    final class Scripted: UrgentCallSpeech {
        var lines: [String?]
        private(set) var said: [String] = []
        init(_ lines: [String?]) { self.lines = lines }
        func say(_ text: String) async { said.append(text) }
        func listen() async -> String? { lines.isEmpty ? nil : lines.removeFirst() }
        func stop() {}
        func stopListening() {}
        var canHear: Bool { true }
    }

    /// A voice whose lines last until `endLine` or `stop`, and which hears nothing until stopped.
    final class Held: UrgentCallSpeech {
        private(set) var said: [String] = []
        private(set) var stops = 0
        private var saying: CheckedContinuation<Void, Never>?
        private var hearing: CheckedContinuation<String?, Never>?

        func say(_ text: String) async {
            said.append(text)
            await withCheckedContinuation { saying = $0 }
        }

        func listen() async -> String? { await withCheckedContinuation { hearing = $0 } }

        func stop() {
            stops += 1
            endLine()
            let hearing = hearing
            self.hearing = nil
            hearing?.resume(returning: nil)
        }

        func stopListening() {
            let hearing = hearing
            self.hearing = nil
            hearing?.resume(returning: nil)
        }

        var canHear: Bool { true }

        func endLine() {
            let saying = saying
            self.saying = nil
            saying?.resume()
        }
    }
}
