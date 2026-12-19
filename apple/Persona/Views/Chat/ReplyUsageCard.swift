import SwiftUI

// A reply's cost card (#22903; the web's `TurnUsageDetails.tsx`, #22909): one card for an Agent's turn and a Persona
// reply, the same look in both (the owner, 2026-12-05: "one component, the same look"). The title, the value large and
// what it is (a Persona reply's is estimated at list prices, an Agent's is the turn's token value), each model's share
// when there were several, the tokens as one stacked bar with the cache hits as a ring and the four kinds' counts, then
// the time and the model, and the low-cache suggestion. A row the exchange did not report is not drawn: with no tokens
// there is no bar, legend or cache line. It opens on demand from the cost under the reply (`ReplyUsageFooter`), so a
// Persona conversation's footer itself stays plain (super rules 0 and 4).

/// The four kinds of tokens, in the bar's order (the web's `KINDS`).
enum ReplyTokenKind: CaseIterable {
    case cacheRead, cacheWrite, input, output
}

extension ReplyTokenKind {
    /// Its color on the bar and the legend (the web's `--green`, `--orange`, `--accent`, `--ai`).
    var color: Color {
        switch self {
        case .cacheRead: Theme.Hue.green
        case .cacheWrite: Theme.Hue.orange
        case .input: Theme.accent
        case .output: Theme.ai
        }
    }

    var title: Text {
        switch self {
        case .cacheRead: Text("Cache reads")
        case .cacheWrite: Text("Cache writes")
        case .input: Text("Input [Reply Usage]")
        case .output: Text("Output [Reply Usage]")
        }
    }
}

/// What the card draws: built with the footer's label (`ReplyUsageText.views`), never in a body.
struct ReplyUsageDetail: Equatable {
    /// The value ("$0.12"); nil when the exchange has no price, and the card says why.
    var value: String?
    /// A Persona reply: its value is an estimate at list prices, and says so; an Agent's is the turn's token value.
    var estimate: Bool
    /// Each model's name, cost and part of the value (0…1), when there were two or more.
    var shares: [Share]
    /// The tokens; nil when the exchange reported none.
    var tokens: Tokens?
    /// How long the turn took ("1m 5s").
    var duration: String?
    /// Its model's name, or how many models there were.
    var model: Model?
    var lowCache: Bool

    struct Share: Equatable {
        var name: String
        var cost: String
        var part: Double
    }

    struct Tokens: Equatable {
        /// "1.21M".
        var total: String
        /// The cache hits' share of all input ("99.3%"), when there was input.
        var rate: String?
        var hit: Double
        /// Every kind, in the bar's order: its count and how it reads.
        var kinds: [Kind]
    }

    struct Kind: Equatable {
        var kind: ReplyTokenKind
        var count: Int64
        var text: String
    }

    enum Model: Equatable {
        case one(String)
        case several(Int)
    }

    /// The card for an exchange's `usage`, priced at `cost` when there is one, `card` its numbers in words.
    static func make(_ usage: UsageSummary, card: ReplyUsageCard, cost: TurnCost?, estimate: Bool) -> ReplyUsageDetail {
        let totals = usageTotals(usage.models)
        let priced = cost.flatMap { $0.total > 0 ? $0 : nil }
        let shares = priced.map { p in
            p.models.count >= 2 ? p.models.map { Share(name: replyModelName($0.model), cost: formatCost($0.cost), part: $0.cost / p.total) } : []
        } ?? []
        let kinds = [
            Kind(kind: .cacheRead, count: totals.cacheRead, text: card.cacheRead),
            Kind(kind: .cacheWrite, count: totals.cacheWrite, text: card.cacheWrite),
            Kind(kind: .input, count: totals.input, text: card.input),
            Kind(kind: .output, count: totals.output, text: card.output),
        ]
        var names: [String] = []
        for m in usage.models where !m.model.isEmpty {
            let name = replyModelName(m.model)
            if !names.contains(name) { names.append(name) }
        }
        return ReplyUsageDetail(
            value: card.cost, estimate: estimate, shares: shares,
            tokens: totals.total > 0 ? Tokens(total: card.total, rate: card.rate, hit: totals.hit ?? 0, kinds: kinds) : nil,
            duration: card.duration,
            model: names.isEmpty ? nil : names.count == 1 ? .one(names[0]) : .several(names.count),
            lowCache: card.lowCache)
    }
}

/// The card, drawn from a `ReplyUsageDetail`. VoiceOver reads it as one element: its lines (`ReplyUsageText.lines`),
/// the web's screen-reader copy.
struct ReplyUsageCardView: View {
    var detail: ReplyUsageDetail
    var lines: [String]

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            header
            if !detail.shares.isEmpty { shares }
            if let tokens = detail.tokens {
                Divider()
                ReplyUsageTokens(tokens: tokens)
            }
            if detail.duration != nil || detail.model != nil {
                Divider()
                facts
            }
            if detail.lowCache {
                Label { Text("Cache hit rate is low; more context was billed again this turn") } icon: { ThemedIcon(Theme.Icon.info) }
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.cautionText)
            }
        }
        .padding(Theme.Space.l)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.groupedCard, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: lines.joined(separator: "\n")))
        .accessibilityIdentifier("reply-usage-card")
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text("Request details")
                .font(Theme.Font.captionMedium)
                .foregroundStyle(.secondary)
            if let value = detail.value {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                    Text(verbatim: value)
                        .font(Theme.Font.title.monospacedDigit())
                        .foregroundStyle(Theme.primaryText)
                        .lineLimit(1)
                    Text(detail.estimate ? "Estimated at list prices" : "token value this turn")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                Text("Cost unavailable for this turn; showing usage only")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// Each model's name and cost over a bar as long as its part.
    private var shares: some View {
        VStack(alignment: .leading, spacing: Theme.Space.sm) {
            ForEach(detail.shares, id: \.name) { share in
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                        Text(verbatim: share.name).foregroundStyle(.secondary).lineLimit(1)
                        Spacer(minLength: Theme.Space.s)
                        Text(verbatim: share.cost).monospacedDigit().foregroundStyle(Theme.primaryText)
                    }
                    .font(Theme.Font.caption)
                    SegmentedShareBar(shares: [SegmentedShareBar.Share(id: 0, color: Theme.accent, ratio: share.part),
                                               SegmentedShareBar.Share(id: 1, color: Theme.Fill.well, ratio: 1 - share.part)],
                                      least: Theme.Size.bar)
                }
            }
        }
    }

    /// The time and the model, each with its mark.
    private var facts: some View {
        HStack(spacing: Theme.Space.m) {
            if let duration = detail.duration {
                Label { Text("Time \(duration)").monospacedDigit() } icon: { ThemedIcon(Theme.Icon.time).foregroundStyle(.tertiary) }
            }
            switch detail.model {
            case .one(let name):
                Label { Text(verbatim: name) } icon: { ThemedIcon(Theme.Icon.model).foregroundStyle(.tertiary) }
            case .several(let n):
                Label { Text("\(n) models") } icon: { ThemedIcon(Theme.Icon.model).foregroundStyle(.tertiary) }
            case nil:
                EmptyView()
            }
        }
        .labelStyle(ReplyUsageFactStyle())
        .font(Theme.Font.caption)
        .foregroundStyle(.secondary)
        .lineLimit(1)
    }
}

/// A fact's mark close to its words.
private struct ReplyUsageFactStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: Theme.Space.xs) {
            configuration.icon
            configuration.title
        }
    }
}

/// The tokens: their total and the cache hits as a ring, one stacked bar of the four kinds (a kind with any token keeps
/// a sliver, however small its part), and its legend with the counts.
private struct ReplyUsageTokens: View {
    var tokens: ReplyUsageDetail.Tokens

    var body: some View {
        let total = max(1, tokens.kinds.reduce(Int64(0)) { $0 + $1.count })
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            // The total and the cache hits side by side while both fit whole, else one under the other (the largest
            // text sizes): never cut short or made smaller (as `StackingButtonRow` stacks its buttons).
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Theme.Space.s) {
                    totalText.lineLimit(1)
                    Spacer(minLength: Theme.Space.s)
                    hits.lineLimit(1)
                }
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    totalText
                    hits
                }
            }
            .font(Theme.Font.caption)
            .foregroundStyle(.secondary)
            SegmentedShareBar(shares: tokens.kinds.enumerated().map { i, k in
                SegmentedShareBar.Share(id: i, color: k.kind.color, ratio: Double(k.count) / Double(total))
            }, least: Theme.Size.bar)
            LazyVGrid(columns: [GridItem(.flexible(), spacing: Theme.Space.l), GridItem(.flexible())], alignment: .leading,
                      spacing: Theme.Space.xs) {
                ForEach(tokens.kinds, id: \.kind) { k in
                    HStack(spacing: Theme.Space.sm) {
                        Circle().fill(k.kind.color).scaledFrame(width: Theme.Size.dot, height: Theme.Size.dot)
                        k.kind.title.foregroundStyle(.secondary).lineLimit(1)
                        Spacer(minLength: Theme.Space.xs)
                        Text(verbatim: k.text).monospacedDigit().foregroundStyle(Theme.primaryText)
                    }
                    .font(Theme.Font.caption)
                }
            }
        }
    }
}

extension ReplyUsageTokens {
    private var totalText: some View { Text("Tokens · \(tokens.total)").monospacedDigit() }

    /// The ring and "99.3% cache hits", when there was input.
    @ViewBuilder private var hits: some View {
        if let rate = tokens.rate {
            HStack(spacing: Theme.Space.xs) {
                CacheHitRing(share: tokens.hit)
                Text("\(rate) cache hits").monospacedDigit()
            }
        }
    }
}

/// The cache hits' share of all input as a small ring.
private struct CacheHitRing: View {
    var share: Double

    var body: some View {
        let part = min(1, max(0, share))
        ZStack {
            Circle().stroke(Theme.Fill.well, lineWidth: Theme.Size.bar)
            Circle()
                .trim(from: 0, to: part)
                .stroke(Theme.Hue.green, style: StrokeStyle(lineWidth: Theme.Size.bar, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .padding(Theme.Size.bar / 2)
        .scaledFrame(width: Theme.Size.markM, height: Theme.Size.markM)
        .accessibilityHidden(true)
    }
}
