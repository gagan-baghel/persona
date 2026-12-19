import SwiftUI

// MARK: - Long words folded to a few lines

/// Words drawn as Markdown, folded to `lines` lines of body text, with Expand / Collapse under them when there is more
/// (#2010: a long message from another session). `lineLimit` does not reach into Markdown's blocks, so the words are
/// cut at the height of that many body lines and fade out over the last one; words that fit are drawn as they are,
/// with no button. Open or not is kept by `id` (`OpenReports`, in the chat's scope), so a row the lazy list builds
/// again stays as it was left; `id` is also the key the row is pinned by (`chatPinned`), which keeps its top where it
/// is on screen while it opens or folds.
///
/// The fold height is seeded synchronously from body font metrics (`BubbleFoldRule.height(lines:size:)`) and applied
/// through `LineFoldClip` on the first layout pass so `LazyVStack` recycling never expands a long folded message to
/// its full height before collapsing it a frame later.
struct LineFold<Words: View>: View {
    var lines: Int
    var id: String
    @ViewBuilder var words: () -> Words
    /// The words' whole height, and the measured height of `lines` body lines.
    @State private var full: CGFloat = 0
    @State private var cut: CGFloat = 0
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.rowMemoScope) private var scope
    @Environment(\.chatPin) private var pin

    private var key: String { scope + "/" + id }
    /// Measured fold height once reported, or body font metrics synchronously on the first frame.
    private var effectiveCut: CGFloat {
        cut > 0 ? cut : BubbleFoldRule.height(lines: max(lines, 1), size: typeSize)
    }
    /// Something to open or fold: the words run past their lines.
    private var folds: Bool { effectiveCut > 0 && full > effectiveCut + LineFoldLayout.slack }

    var body: some View {
        let open = OpenReports.shared.isOpen(key)
        let cutHeight = effectiveCut
        let fade = folds && !open
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            LineFoldClip(cut: cutHeight, open: open) {
                measured
            }
            .clipped()
            // What is folded away takes no touches: the words run on past the fold, and the chat's upside-down list
            // draws this row over the one below it, whose taps they took (#6645: a work line there never opened).
            .contentShape(.rect)
            .mask { if fade { FoldFadeMask(line: cutHeight / CGFloat(max(lines, 1))) } else { Rectangle() } }
            .background(alignment: .top) {
                FoldLinesProbe(lines: lines, font: Theme.Font.body, level: .body) { h in
                    if abs(cut - h) >= 0.5 { cut = h }
                }
            }
            if folds { FoldToggle(open: open, prefix: "message", action: { flip(open) }) }
        }
    }

    /// The words at their own height, which is read.
    private var measured: some View {
        words()
            .fixedSize(horizontal: false, vertical: true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { h in
                if abs(full - h) >= 0.5 { full = h }
            }
    }

    private func flip(_ open: Bool) {
        Haptics.tap()
        toggleInPlace(pin, id, animation: Theme.Motion.state, closing: open) { OpenReports.shared.set(key, !open) }
    }
}

/// Pure layout height rule for `LineFoldClip`: keeps short content (within `cut + slack`) at its natural height while
/// capping overflowing folded content to `cut` on the very first layout pass.
nonisolated enum LineFoldLayout {
    static let slack: CGFloat = 1

    static func height(natural: CGFloat, cut: CGFloat, open: Bool) -> CGFloat {
        guard !open, cut > 0, natural > cut + slack else { return natural }
        return cut
    }
}

/// Caps folded words to `cut` synchronously during layout while measuring the child at its unconstrained height.
struct LineFoldClip: Layout {
    var cut: CGFloat
    var open: Bool

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let words = subviews.first else { return .zero }
        let size = words.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return CGSize(width: size.width, height: LineFoldLayout.height(natural: size.height, cut: cut, open: open))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading,
                              proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}

/// `lines` lines of the words' type, unseen and measured: the height a fold cuts its words at (`LineFold`, `CardFold`).
struct FoldLinesProbe: View {
    var lines: Int
    var font: Font
    /// The line height the words are drawn with (`lineHeight(_:)`); nil: the font's own (code).
    var level: Theme.Level?
    var measured: (CGFloat) -> Void

    var body: some View {
        spaced(Text(verbatim: Array(repeating: "X", count: max(lines, 1)).joined(separator: "\n")).font(font))
            .fixedSize(horizontal: false, vertical: true)
            .hidden()
            .accessibilityHidden(true)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { measured($0) }
    }

    @ViewBuilder private func spaced(_ text: some View) -> some View {
        if let level { text.lineHeight(level) } else { text }
    }
}

/// A fold's mask: opaque down to the last line shown, which fades out (`LineFold`, `CardFold`).
struct FoldFadeMask: View {
    /// One line's height: the fade.
    var line: CGFloat

    var body: some View {
        VStack(spacing: 0) {
            Rectangle()
            LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom).frame(height: line)
        }
    }
}
