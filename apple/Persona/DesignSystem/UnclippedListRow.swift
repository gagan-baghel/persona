import SwiftUI
import UIKit

extension View {
    /// Leaves this List row's cell unclipped. An inset-grouped list rounds its cells (a 26 pt corner configuration) and
    /// clips them, so a row that draws up to the cell's edge loses whatever falls outside those corners: the Knowledge
    /// page's first kind pills lost a corner (#7735, docs/lessons/ios.md). Only for a row with a clear background
    /// (`listRowBackground(Color.clear)`): a row with one would show its cell's square corners.
    func unclippedListRow() -> some View {
        background(UnclippedListCell())
    }
}

/// Keeps an enclosing `UICollectionViewCell` unclipped across UIKit cell reconfigurations via layer KVO,
/// restoring `clipsToBounds` when the probe leaves the cell.
@MainActor
final class ListCellUnclipper {
    private weak var cell: UICollectionViewCell?
    private var clipping: NSKeyValueObservation?

    func unclip(from view: UIView) {
        if cell == nil {
            var current = view.superview
            while let candidate = current, !(candidate is UICollectionViewCell) { current = candidate.superview }
            cell = current as? UICollectionViewCell
        }
        guard let cell else { return }
        if cell.clipsToBounds { cell.clipsToBounds = false }
        if clipping == nil {
            clipping = cell.layer.observe(\.masksToBounds, options: [.new]) { layer, _ in
                if layer.masksToBounds { layer.masksToBounds = false } // UIKit sets this on the main thread when reconfiguring
            }
        }
    }

    func restore() {
        clipping = nil
        cell?.clipsToBounds = true
        cell = nil
    }
}

/// Finds the collection-view cell it sits in and turns the cell's clipping off, keeping it off when the list sets it
/// again (it does when it configures the cell), and turns it back on once it leaves the cell (the cell is reused).
/// The Agents header's search field does the same for its own row (`AgentsHeader.Holder`).
private struct UnclippedListCell: UIViewRepresentable {
    func makeUIView(context: Context) -> Probe { Probe(frame: .zero) }

    func updateUIView(_ view: Probe, context: Context) {}

    final class Probe: UIView {
        private let unclipper = ListCellUnclipper()

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            isAccessibilityElement = false
        }

        required init?(coder: NSCoder) { nil }

        override func layoutSubviews() {
            super.layoutSubviews()
            unclipper.unclip(from: self)
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if window == nil {
                unclipper.restore()
            } else {
                unclipper.unclip(from: self)
            }
        }
    }
}
