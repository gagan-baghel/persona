import SwiftUI

import UIKit

/// Corrects an offset past the end after a text field grows (#909), without overriding manual draft scrolling (#5650).
enum TextViewScroll {
    /// The offset to keep: the view's own, unless it is past the last position its content allows.
    nonisolated static func settled(offset: CGFloat, content: CGFloat, height: CGFloat, insetTop: CGFloat, insetBottom: CGFloat) -> CGFloat {
        let top = -insetTop
        let end = max(top, content + insetBottom - height)
        return min(offset, end)
    }

    @MainActor static func settle(_ view: UIScrollView) {
        guard !view.isTracking, !view.isDragging, !view.isDecelerating else { return }
        let inset = view.adjustedContentInset
        let y = settled(offset: view.contentOffset.y, content: view.contentSize.height, height: view.bounds.height,
                        insetTop: inset.top, insetBottom: inset.bottom)
        guard y < view.contentOffset.y - 0.5 else { return }
        view.setContentOffset(CGPoint(x: view.contentOffset.x, y: y), animated: false)
    }

    /// True when the text view can scroll past its visible bounds or is currently displaced from its resting origin.
    /// Single-line and short multi-line drafts resting at the top edge need neither a synchronous `layoutIfNeeded()`
    /// nor `scrollRangeToVisible(_:)` on every keystroke (#32101).
    nonisolated static func needsSettling(
        offsetY: CGFloat,
        contentHeight: CGFloat,
        boundsHeight: CGFloat,
        insetTop: CGFloat,
        insetBottom: CGFloat,
        exceedsMaxLines: Bool = false
    ) -> Bool {
        if exceedsMaxLines { return true }
        let top = -insetTop
        if abs(offsetY - top) > 0.5 { return true }
        guard boundsHeight > 0 else { return false }
        return contentHeight + insetTop + insetBottom > boundsHeight + 0.5
    }

    @MainActor static func needsSettling(_ view: UITextView, exceedsMaxLines: Bool = false) -> Bool {
        let inset = view.adjustedContentInset
        return needsSettling(
            offsetY: view.contentOffset.y,
            contentHeight: view.contentSize.height,
            boundsHeight: view.bounds.height,
            insetTop: inset.top,
            insetBottom: inset.bottom,
            exceedsMaxLines: exceedsMaxLines
        )
    }

    /// Only edits request caret following. Geometry changes just settle an out-of-range offset; UIKit already follows
    /// a cursor the person moves. Capture the original view, never a different responder that gained focus meanwhile.
    @MainActor static func settleFocused(revealCaret: Bool = false) {
        guard let view = FirstResponder.current as? UITextView else { return }
        scheduleSettling(view, revealCaret: revealCaret)
    }

    /// A later manual scroll or selection change wins over already queued edit work.
    @MainActor static func scheduleSettling(_ view: UITextView, revealCaret: Bool = false, exceedsMaxLines: Bool = false) {
        guard needsSettling(view, exceedsMaxLines: exceedsMaxLines) else { return }
        let offset = view.contentOffset
        let selection = view.selectedRange
        let text = view.text
        let focused = view.isFirstResponder
        DispatchQueue.main.async { [weak view] in
            guard let view, view.isFirstResponder == focused,
                  !view.isTracking, !view.isDragging, !view.isDecelerating else { return }
            guard needsSettling(view, exceedsMaxLines: exceedsMaxLines) else { return }
            let followsEdit = revealCaret && view.contentOffset == offset && view.selectedRange == selection && view.text == text
            // Avoid forcing synchronous layout while IME marked text is active on a non-overflowing draft;
            // UIKit tracks the active composition caret natively.
            let shouldRevealCaret = followsEdit && (exceedsMaxLines || view.markedTextRange == nil)
            if shouldRevealCaret { view.layoutIfNeeded() }
            settle(view)
            if shouldRevealCaret, selection.location != NSNotFound {
                view.scrollRangeToVisible(selection)
            }
        }
    }
}

/// Whatever UIKit says has focus: an action sent to no target goes to the first responder, which records itself.
enum FirstResponder {
    nonisolated(unsafe) fileprivate static weak var found: UIResponder?

    @MainActor static var current: UIResponder? {
        found = nil
        UIApplication.shared.sendAction(#selector(UIResponder.personaRecordFirstResponder(_:)), to: nil, from: nil, for: nil)
        defer { found = nil }
        return found
    }
}

extension UIResponder {
    @objc fileprivate func personaRecordFirstResponder(_ sender: Any?) { FirstResponder.found = self }
}
