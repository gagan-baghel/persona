import CoreGraphics
import Foundation
import Testing
@testable import Persona

/// One cost card for an Agent's turn and a Persona reply (#22903; the web's `turn-usage.test` and `ReplyBar.test` from
/// #22909): the same card but for what the value says, no token row the exchange did not report, each model's share
/// when there were several, the card without a price, and the bar's sliver for a kind with any token.
@MainActor
struct ReplyUsageCardTests {
    private let opusID = "claude-opus-5-5"
    private let sonnetID = "claude-sonnet-5-5"

    private var oneModel: UsageSummary {
        UsageSummary(models: [ModelTokens(model: opusID, input: 2, output: 3400, cacheRead: 1_200_000, cacheWrite: 9000)])
    }

    @Test func aPersonaReplyHasTheAgentsCardItsValueAnEstimateAtListPrices() {
        let cost = TurnCost(total: 0.35, models: [ModelShare(model: opusID, cost: 0.35)])
        let card = usageCard(oneModel, cost: cost, ms: 65_000)
        let persona = ReplyUsageDetail.make(oneModel, card: card, cost: cost, estimate: true)
        let agent = ReplyUsageDetail.make(oneModel, card: card, cost: cost, estimate: false)
        #expect(persona.estimate && !agent.estimate)
        var asAgent = persona
        asAgent.estimate = false
        #expect(asAgent == agent, "everything but the value's words is the same")
        #expect(persona.value == "$0.35")
        #expect(persona.shares.isEmpty)
        #expect(persona.tokens?.kinds.map(\.kind) == [.cacheRead, .cacheWrite, .input, .output])
        #expect(persona.tokens?.kinds.map(\.count) == [1_200_000, 9000, 2, 3400])
        #expect(persona.tokens?.total == card.total && persona.tokens?.rate == "99.3%")
        #expect(abs((persona.tokens?.hit ?? 0) - 1_200_000.0 / 1_209_002) < 1e-9)
        #expect(persona.duration == "1m 5s")
        #expect(persona.model == .one(replyModelName(opusID)))
        #expect(!persona.lowCache)

        // What VoiceOver reads: the same lines but the value's.
        let a = ReplyUsageText.lines(card, estimate: false, tokens: true)
        let p = ReplyUsageText.lines(card, estimate: true, tokens: true)
        #expect(a.first == String(localized: "Request details") && p.first == a.first)
        #expect(a[1] == String(localized: "Token value this turn: \("$0.35")"))
        #expect(p[1] == String(localized: "About \("$0.35") for this reply, estimated at list prices"))
        #expect(Array(a.dropFirst(2)) == Array(p.dropFirst(2)))
        #expect(a.contains(String(localized: "Tokens: \(card.total) total · input \(card.input) · output \(card.output)")))
    }

    @Test func anExchangeThatReportedNoTokensHasNoBarLegendOrCacheLine() {
        let usage = UsageSummary(models: [ModelTokens(model: opusID)])
        let cost = TurnCost(total: 0.02, models: [ModelShare(model: opusID, cost: 0.02)])
        let card = usageCard(usage, cost: cost)
        let detail = ReplyUsageDetail.make(usage, card: card, cost: cost, estimate: true)
        #expect(detail.tokens == nil)
        #expect(detail.value == "$0.02" && detail.model == .one(replyModelName(opusID)))
        let lines = ReplyUsageText.lines(card, estimate: true, tokens: detail.tokens != nil)
        #expect(lines == [String(localized: "Request details"),
                          String(localized: "About \("$0.02") for this reply, estimated at list prices"),
                          String(localized: "Model: \(replyModelName(opusID))")])
    }

    @Test func severalModelsShareTheValue() {
        let usage = UsageSummary(models: [ModelTokens(model: opusID, input: 100, output: 2000),
                                          ModelTokens(model: sonnetID, input: 50, output: 500)])
        let cost = TurnCost(total: 0.12, models: [ModelShare(model: opusID, cost: 0.09), ModelShare(model: sonnetID, cost: 0.03)])
        let detail = ReplyUsageDetail.make(usage, card: usageCard(usage, cost: cost), cost: cost, estimate: false)
        #expect(detail.shares.map(\.name) == [replyModelName(opusID), replyModelName(sonnetID)])
        #expect(detail.shares.map(\.cost) == ["$0.09", "$0.03"])
        #expect(abs(detail.shares.map(\.part).reduce(0, +) - 1) < 1e-9)
        #expect(detail.model == .several(2))
    }

    @Test func withoutAPriceTheCardSaysSoAndKeepsTheTokens() {
        let card = usageCard(oneModel, cost: nil)
        let detail = ReplyUsageDetail.make(oneModel, card: card, cost: nil, estimate: false)
        #expect(detail.value == nil && detail.tokens != nil)
        let lines = ReplyUsageText.lines(card, estimate: false, tokens: true)
        #expect(lines.first != String(localized: "Request details"))
        #expect(lines.last == String(localized: "Cost unavailable for this turn; showing usage only"))
    }

    @Test func aKindWithAnyTokenKeepsASliverAndTheBarStaysItsWidth() {
        // As before by default: each share its part of the width.
        #expect(SegmentedShareBar.widths([0.5, 0.25, 0.25], in: 200, least: 0) == [100, 50, 50])
        // Two input tokens beside 1.2 million cache reads: still 3 pt, the rest shared by their parts.
        let w = SegmentedShareBar.widths([0.99, 0.009, 0.000_001, 0.000_999], in: 300, least: 3)
        #expect(w[2] == 3 && w[3] == 3)
        #expect(w[0] > w[1] && w[1] >= 3)
        #expect(abs(w.reduce(0, +) - 300) < 0.001)
    }
}
