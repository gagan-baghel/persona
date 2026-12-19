import SwiftUI

#if os(iOS)
/// One choice of the strip: what its chip draws.
struct CapsuleFilterItemData: Identifiable {
    var id: String
    var title: String
    var count: Int?
    var tone: StatusTone?
    var symbol: String?
    /// The count drawn as a `CountBadge` of this look (zero hides it, 99+ caps it, and the spoken name says "Title, n"),
    /// as the Inbox's section bar draws it (#9053); nil keeps the plain number the Agents filters show.
    var countLook: CountBadge.Look? = nil
}

/// One list-control surface: choices scroll, while its trailing menu stays in reach. Every choice shows its whole name,
/// at every text size and in every language (#9121); a strip that does not fit scrolls, and an edge with more past it
/// fades (`.edgeFade()`).
struct CapsuleFilterBar<Trailing: View>: View {
    var items: [CapsuleFilterItemData]
    var selection: String
    var choose: (String) -> Void
    /// The strip's identifier and its choices' prefix (`<prefix><id>`): the Agents list's by default.
    var scrollID = "agents.filters.scroll"
    var itemIDPrefix = "agents.filter."
    /// The strip scrolls the chosen item into sight whenever the choice changes, by a tap or by the page (a search
    /// showing All, a landing), when it appears, and when the items change (counts arriving widen the chips and can push
    /// the chosen one out, #21821); by the least it can, so the first items stay in sight as far as they fit, and clear
    /// of the edge's fade, whose outermost points draw nothing (the Inbox's section bar, #9053). Off: a tap centres its
    /// item, as the Agents filters do.
    var revealsSelection = false
    /// The hairline and the trailing menu; off while the menu has nothing to offer (the Inbox's grouping under In
    /// Progress and Done, #9053).
    var showsTrailing = true
    @ViewBuilder var trailing: Trailing
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Revealing: where the strip is scrolled to, and what it measured (not observed: scrolling redraws nothing).
    @State private var position = ScrollPosition()
    @State private var geometry = CapsuleStripGeometry()
    /// Revealing: the chips run past the strip, which then scrolls a fade's width past its last chip, so the leading
    /// edge can stop between two chips when a chip near the end is revealed (#21821: without it the strip's end left
    /// half of a chip's name at its start).
    @State private var overflows = false

    var body: some View {
        HStack(spacing: Theme.Space.flush) {
            ScrollViewReader { proxy in
                ScrollView(.horizontal) {
                    HStack(spacing: Theme.Space.xs) {
                        ForEach(items) { item in
                            CapsuleFilterItem(item: item, selected: item.id == selection, idPrefix: itemIDPrefix) {
                                choose(item.id)
                                // revealing, the choice's change scrolls (below), from the layout it makes
                                guard !revealsSelection else { return }
                                withAnimation(reduceMotion ? nil : Theme.Motion.standard) {
                                    proxy.scrollTo(item.id, anchor: .center)
                                }
                            }
                            .id(item.id)
                            .modifier(CapsuleStripFrame(on: revealsSelection, id: item.id, geometry: geometry))
                        }
                    }
                    .padding(.leading, Theme.Space.xs)
                    .padding(.trailing, Theme.Space.xs + slack)
                    .coordinateSpace(.named(CapsuleStripGeometry.space))
                }
                // A horizontal strip must never inherit the navigation bar's vertical content inset.
                .contentMargins(.vertical, 0, for: .scrollContent)
                .scrollIndicators(.hidden)
                .scaledFrame(height: Theme.Size.tapTarget)
                .frame(minHeight: Theme.Size.tapTarget)
                .accessibilityIdentifier(scrollID)
                // The trailing edge fades while more lies past it, the leading edge once the strip has left its start.
                .edgeFade(clear: revealsSelection ? Self.clearEdge : 0)
                .modifier(CapsuleStripScroll(on: revealsSelection, position: $position, geometry: geometry, slack: slack, overflows: $overflows))
                .onAppear { if revealsSelection { reveal(selection, animated: false) } }
                .onChange(of: selection) { _, chosen in
                    if revealsSelection { reveal(chosen, animated: true) }
                }
                .onChange(of: items.map { "\($0.id) \($0.count ?? -1)" }) {
                    if revealsSelection { reveal(selection, animated: false, settling: true) }
                }
            }
            if showsTrailing {
                Rectangle().fill(Theme.cardStroke)
                    .frame(width: Theme.Size.hairline)
                    .scaledFrame(height: Theme.FilterCapsule.separatorHeight)
                    .accessibilityHidden(true)
                trailing
            }
        }
        .background(Theme.card, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline))
        .clipShape(Capsule())
    }

    /// A revealing strip's fading ends draw nothing over their outermost points (`edgeFade(clear:)`): half the fade.
    private static var clearEdge: CGFloat { Theme.Space.m }

    /// The room a revealing strip that runs past its width scrolls past its last chip (`overflows`).
    private var slack: CGFloat { revealsSelection && overflows ? Theme.Size.fadeEdge : 0 }

    /// Scrolls `id` wholly into view with the chip beside it, clear of the edges' fade, the leading edge between two chips
    /// (`CapsuleReveal`). After this update is laid out: on the strip's first appearance, or a choice the page made as
    /// it appeared, nothing is measured yet. `settling`: the items changed, so the chips' new widths and the content's
    /// new length are measured a moment later (read at once, the old scroll range held the chip where it first showed).
    private func reveal(_ id: String, animated: Bool, settling: Bool = false) {
        let order = items.map(\.id)
        Task { @MainActor in
            if settling { try? await Task.sleep(for: .milliseconds(150)) }
            for _ in 0..<5 where !geometry.measured(id) { try? await Task.sleep(for: .milliseconds(100)) }
            guard let x = geometry.offset(revealing: id, order: order, clear: Self.clearEdge) else { return }
            withAnimation(animated && !reduceMotion ? Theme.Motion.standard : nil) { position.scrollTo(x: x) }
        }
    }
}

/// What a revealing strip measured: its chips' frames in its content and the part of the content in view. Not
/// observable, so neither a scroll nor a chip's layout redraws the page around the strip (P7).
final class CapsuleStripGeometry {
    static let space = "capsuleStrip"
    var frames: [String: CGRect] = [:]
    var visible: CapsuleReveal.Visible?
    init() {}

    func measured(_ id: String) -> Bool { frames[id] != nil && visible != nil }

    /// The offset that reveals `id` among the chips in `order` (`CapsuleReveal.offset`); nil while one is unmeasured.
    func offset(revealing id: String, order: [String], clear: CGFloat) -> CGFloat? {
        guard let visible, let index = order.firstIndex(of: id) else { return nil }
        let chips = order.compactMap { frames[$0].map { $0.minX...$0.maxX } }
        guard chips.count == order.count else { return nil }
        return CapsuleReveal.offset(revealing: index, of: chips, in: visible, fade: Theme.Size.fadeEdge, clear: clear)
    }
}

/// Where a strip scrolls so a chip is wholly in view and clear of the edges' fade (`.edgeFade()`), with the chip beside it
/// on the side it comes in from, and the leading edge between two chips (#21821: a strip that stopped where it first
/// showed the chip left half a word, "n Progress", at its start).
nonisolated enum CapsuleReveal {
    /// The content in view: its offset, the width shown, and how far the content scrolls.
    struct Visible: Equatable {
        var offset: CGFloat
        var width: CGFloat
        var minOffset: CGFloat
        var maxOffset: CGFloat
    }

    /// The offset that shows `chips[index]` (each chip's span in the content, in order) clear of the fade at both edges,
    /// with the chip beside it on the side it comes in from when that fits, held to the content's ends (an end has no
    /// fade); nil when it already is. The leading edge stops only between two chips: at the content's start, or with a
    /// chip's end at its `clear` points' end, where nothing is drawn, so no part of a chip's name shows there. A chip cut
    /// at the trailing edge fades out there, as more to scroll to.
    static func offset(revealing index: Int, of chips: [ClosedRange<CGFloat>], in visible: Visible, fade: CGFloat, clear: CGFloat = 0) -> CGFloat? {
        guard visible.width > 0, chips.indices.contains(index) else { return nil }
        // as `.edgeFade()` draws it: never more than a quarter of a narrow strip, its clear points within that
        let margin = min(fade, visible.width / 4)
        let clear = min(clear, margin)
        let start = visible.minOffset, end = max(visible.minOffset, visible.maxOffset)
        let now = visible.offset
        let chip = chips[index]
        // a span clear of both fades at offset `y` (each only off the content's own end)
        func clearOf(_ span: ClosedRange<CGFloat>, at y: CGFloat) -> Bool {
            (y >= end - 0.5 || span.upperBound + margin <= y + visible.width + 0.5) && (y <= start + 0.5 || span.lowerBound - margin >= y - 0.5)
        }
        if clearOf(chip, at: now) { return nil }
        // the chip and the one beside it on the side it comes in from
        let fromEnd = chip.upperBound + margin > now + visible.width
        let side = fromEnd ? chips[min(index + 1, chips.count - 1)] : chips[max(index - 1, 0)]
        let pair = min(chip.lowerBound, side.lowerBound)...max(chip.upperBound, side.upperBound)
        // the offsets that leave the leading edge between two chips: none crossing the end of its clear points
        func between(_ y: CGFloat) -> Bool {
            y <= start + 0.5 || !chips.contains { $0.lowerBound < y + clear - 0.5 && $0.upperBound > y + clear + 0.5 }
        }
        let stops = ([start, end] + chips.map { $0.upperBound - clear }).filter { $0 >= start - 0.5 && $0 <= end + 0.5 && between($0) }
        let nearest = { (ys: [CGFloat]) in ys.min { abs($0 - now) < abs($1 - now) } }
        if let y = nearest(stops.filter { clearOf(pair, at: $0) }) ?? nearest(stops.filter { clearOf(chip, at: $0) }) {
            return abs(y - now) < 0.5 ? nil : y
        }
        // a strip too narrow for that: the chip clear by the least scroll
        var x = now
        if chip.upperBound + margin > x + visible.width { x = chip.upperBound + margin - visible.width }
        if chip.lowerBound - margin < x { x = chip.lowerBound - margin }
        x = min(max(x, start), end)
        return abs(x - now) < 0.5 ? nil : x
    }
}

/// A revealing strip's chip records its frame in the strip's content; others do nothing.
private struct CapsuleStripFrame: ViewModifier {
    var on: Bool
    var id: String
    var geometry: CapsuleStripGeometry

    func body(content: Content) -> some View {
        if on {
            content.onGeometryChange(for: CGRect.self) { $0.frame(in: .named(CapsuleStripGeometry.space)) } action: {
                geometry.frames[id] = $0
            }
        } else {
            content
        }
    }
}

/// A revealing strip takes its scroll position from `position` and records what is in view; others are left as they are.
private struct CapsuleStripScroll: ViewModifier {
    var on: Bool
    @Binding var position: ScrollPosition
    var geometry: CapsuleStripGeometry
    /// The room the content has past its last chip now, and whether its chips alone run past the strip.
    var slack: CGFloat = 0
    @Binding var overflows: Bool

    func body(content: Content) -> some View {
        if on {
            content
                .scrollPosition($position)
                .onScrollGeometryChange(for: CapsuleReveal.Visible.self) { g in
                    CapsuleReveal.Visible(offset: g.contentOffset.x, width: g.containerSize.width,
                                          minOffset: -g.contentInsets.leading,
                                          maxOffset: g.contentSize.width + g.contentInsets.trailing - g.containerSize.width)
                } action: { _, visible in geometry.visible = visible }
                .onScrollGeometryChange(for: Bool.self) { g in
                    g.contentSize.width - slack > g.containerSize.width + 0.5
                } action: { _, runsPast in
                    if overflows != runsPast { overflows = runsPast }
                }
        } else {
            content
        }
    }
}

/// One choice: its dot or mark, its whole name on one line and its count. Its width is the name's, whether it is chosen or not.
struct CapsuleFilterItem: View {
    var item: CapsuleFilterItemData
    var selected: Bool
    var idPrefix = "agents.filter."
    var action: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var ink: Color { selected ? Theme.accent : .primary }

    var body: some View {
        Button(action: action) {
            HStack(spacing: Theme.Space.xs) {
                if let tone = item.tone {
                    if let symbol = item.symbol {
                        ThemedIcon(symbol).font(Theme.Font.label).foregroundStyle(tone.dot)
                    } else {
                        Circle().fill(tone.dot).scaledFrame(width: Theme.Size.dotS, height: Theme.Size.dotS)
                    }
                } else if let symbol = item.symbol {
                    ThemedIcon(symbol).font(Theme.Font.label).foregroundStyle(selected ? ink : .secondary)
                }
                Text(item.title)
                    .lineLimit(1)
                    .fixedSize()
                if let count = item.count {
                    if let look = item.countLook {
                        CountBadge(count: count, look: look)
                    } else {
                        Text("\(count)").monospacedDigit()
                            .foregroundStyle(selected ? ink : .secondary)
                            .contentTransition(.numericText(value: Double(count)))
                            .fixedSize()
                    }
                }
            }
            .font(Theme.Font.secondaryMedium)
            .foregroundStyle(ink)
            .padding(.horizontal, Theme.Space.s)
            .padding(.vertical, Theme.Space.xs)
            .background(selected ? Theme.FilterCapsule.selection : .clear, in: Capsule())
            .padding(.vertical, Theme.Space.xs)
            .scaledFrame(minWidth: Theme.Size.tapTarget, minHeight: Theme.Size.tapTarget)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .animation(reduceMotion ? nil : Theme.Motion.standard, value: selected)
        .accessibilityIdentifier(idPrefix + item.id)
        .accessibilityLabel(spokenName)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    /// The title with its count: a badge's only while it shows one, the exact number past 99 too.
    private var spokenName: String {
        guard let count = item.count else { return item.title }
        guard item.countLook != nil else { return "\(item.title) \(count)" }
        return count > 0 ? item.title + String(localized: ", ") + String(count) : item.title
    }
}
#endif
