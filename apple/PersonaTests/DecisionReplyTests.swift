import Foundation
import Testing
@testable import Persona

/// A task decision answered in the owner's own words (#24485, the web's `DecisionReply`): where it goes, what the card
/// says after, and that an answer nobody can say arrived is never sent again from here.
@MainActor
struct DecisionReplyTests {
    private final class Sent {
        var calls: [(todo: String, round: String, target: DecisionReplies.Target, text: String)] = []
        var taken = 0
    }

    private func replies(_ sent: Sent, _ result: @escaping () throws -> Bool) -> DecisionReplies {
        DecisionReplies(send: { todo, round, target, text, _ in
            sent.calls.append((todo, round, target, text))
            return try result()
        }, taken: { sent.taken += 1 })
    }

    @Test func itGoesWhereTheWebSendsIt() {
        #expect(DecisionReplies.target(viewAsk: "decision@1", origin: "conv", round: "r", asks: false) == .ask("decision@1"))
        #expect(DecisionReplies.target(viewAsk: "step:s1/decision@1", origin: "conv", round: "r", asks: true) == .conversation("conv"))
        #expect(DecisionReplies.target(viewAsk: "", origin: "conv", round: "r", asks: true) == .conversation("conv"))
        #expect(DecisionReplies.target(viewAsk: "", origin: nil, round: "2026-12-01T10:00:00Z", asks: true)
            == .ask("todo:decision@2026-12-01T10:00:00Z"))
        #expect(DecisionReplies.target(viewAsk: "", origin: "", round: "r", asks: false) == nil, "nowhere: Other… opens the task")
        #expect(DecisionReplies.target(viewAsk: "", origin: nil, round: " ", asks: true) == nil)
    }

    @Test func aTakenAnswerSaysSoAndLeavesNoDraft() async {
        let sent = Sent()
        let model = replies(sent) { true }
        model.open("k")
        model.setDraft("  Merge it after the review  ", for: "k")
        #expect(model.canSend("k"))
        await model.submit(key: "k", todo: "t1", round: "r1", target: .conversation("conv"))
        #expect(sent.calls.count == 1)
        #expect(sent.calls.first?.text == "Merge it after the review", "sent trimmed")
        #expect(sent.calls.first?.round == "r1")
        #expect(model.state("k") == .done(String(localized: "Answer recorded.")))
        #expect(model.draft("k").isEmpty)
        #expect(!model.canSend("k"), "the round is answered")
        #expect(sent.taken == 1)
    }

    @Test func anAnswerNoAgentReceivedIsRecordedForTheSupervisor() async {
        let sent = Sent()
        let model = replies(sent) { false }
        model.setDraft("Wait", for: "k")
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        #expect(model.state("k") == .done(String(localized: "Recorded. It couldn't reach the Agent, so the supervisor will pass it on")))
    }

    @Test func aRoundAnsweredMeanwhileSaysAlreadyHandled() async {
        let sent = Sent()
        let model = replies(sent) { throw APIError(status: 409, message: "stale", fields: ["code": "ask_stale"]) }
        model.setDraft("Wait", for: "k")
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        #expect(model.state("k") == .done(String(localized: "Already handled")))
        #expect(sent.taken == 1)
    }

    @Test func aRefusalKeepsTheWordsAndCanBeSentAgain() async {
        let sent = Sent()
        let model = replies(sent) { throw APIError(status: 400, message: "too long", fields: ["code": "text_too_long"]) }
        model.setDraft("Wait", for: "k")
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        guard case .failed? = model.state("k") else { Issue.record("not failed: \(String(describing: model.state("k")))"); return }
        #expect(model.draft("k") == "Wait")
        #expect(model.canSend("k"))
        #expect(sent.taken == 0)
    }

    @Test(arguments: [true, false])
    func anAnswerNobodyCanSayArrivedIsNeverSentAgain(_ network: Bool) async {
        let sent = Sent()
        let model = replies(sent) {
            if network { throw URLError(.timedOut) }
            throw APIError(status: 409, message: "The answer may not have reached the Agent", fields: ["code": "send_in_doubt"])
        }
        model.setDraft("Wait", for: "k")
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        guard case .unsure? = model.state("k") else { Issue.record("not unsure: \(String(describing: model.state("k")))"); return }
        #expect(!model.canSend("k"))
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        #expect(sent.calls.count == 1, "sent again")
    }

    @Test func a502ThatIsTheHubsOwnAnswerIsARefusal() {
        #expect(DecisionReplies.unconfirmed(APIError(status: 502, message: "")))
        #expect(!DecisionReplies.unconfirmed(APIError(status: 502, message: "", fields: ["code": "machine_offline"])))
        #expect(!DecisionReplies.unconfirmed(APIError(status: 502, message: "", fields: ["delivered": "none"])))
        #expect(!DecisionReplies.unconfirmed(APIError(status: 400, message: "")))
    }

    /// What Escape and a lost focus do (the field calls `close` for both; the UI test of Escape needs a hardware
    /// keyboard): an empty field goes away, anything typed or sent keeps it.
    @Test func anEmptyFieldGoesAwayAndAnythingTypedStays() {
        let model = replies(Sent()) { true }
        model.open("k")
        #expect(model.shows("k"))
        #expect(model.takesFocus("k"))
        #expect(!model.takesFocus("k"), "the focus once, not each time it is drawn")
        model.setDraft("Wa", for: "k")
        model.close("k")
        #expect(model.shows("k"), "typed words keep it")
        model.setDraft("", for: "k")
        model.close("k")
        #expect(!model.shows("k"))
    }

    @Test func aFieldWithAnOutcomeStaysWhenItLosesTheFocus() async {
        let model = replies(Sent()) { throw APIError(status: 400, message: "too long") }
        model.open("k")
        model.setDraft("Wait", for: "k")
        await model.submit(key: "k", todo: "t1", round: "r1", target: .ask("a1"))
        model.setDraft("", for: "k")
        model.close("k")
        #expect(model.shows("k"), "why it did not go stays in view")
    }
}
