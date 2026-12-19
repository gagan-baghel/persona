import BeautifulUI
import Foundation
import Observation
import SwiftUI
import Testing
import UIKit

@MainActor @Suite(.serialized) struct ComposerSelectionHostingTests {
    @MainActor @Observable final class Draft {
        var text = ""
        var selection: TextSelection?
    }

    private struct Composer: View {
        @Bindable var model: Draft

        var body: some View {
            // To reproduce #26842, replace the selection argument with $model.selection.
            TextField("", text: $model.text, selection: $model.selection.fitting($model.text), axis: .vertical)
        }
    }

    @Test(arguments: ["a composer draft", "你好👋🏽"])
    func clearingFocusedDraftWithEndCaret(draft: String) throws {
        let model = Draft()
        let host = UIHostingController(rootView: Composer(model: model))
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let scene = try #require(scenes.first { $0.activationState == .foregroundActive } ?? scenes.first)
        let previousKeyWindow = scene.keyWindow
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: 320, height: 480)
        window.rootViewController = host
        window.makeKeyAndVisible()
        defer {
            let wasKey = window.isKeyWindow
            window.isHidden = true
            window.rootViewController = nil
            if wasKey { previousKeyWindow?.makeKey() }
        }

        try #require(settle(window, until: { window.isKeyWindow && textInput(in: host.view) != nil }),
                     "The hosted text field did not appear in the key window")
        let field = try #require(textInput(in: host.view))
        defer { field.resignFirstResponder() }
        try #require(field.becomeFirstResponder(), "The hosted text field did not take focus")

        model.text = draft
        try #require(settle(window, until: {
            guard let range = field.textRange(from: field.beginningOfDocument, to: field.endOfDocument) else {
                return false
            }
            return field.text(in: range) == draft
        }), "UIKit did not receive the draft text")

        let caret = TextSelection(insertionPoint: model.text.endIndex)
        model.selection = caret
        try #require(settle(window, until: {
            guard field.isFirstResponder, let range = field.selectedTextRange else { return false }
            return range.isEmpty && field.compare(range.start, to: field.endOfDocument) == .orderedSame
                && model.selection?.indices == caret.indices
        }), "The focused field and its binding did not hold the end caret")

        // Send empties the draft while the old caret still refers to its previous contents.
        model.text = ""
        #expect(settle(window, until: { textInput(in: host.view)?.hasText == false && model.text.isEmpty }),
                "The hosted field did not clear")
    }

    private func textInput(in view: UIView) -> (UIView & UITextInput)? {
        if let field = view as? (UIView & UITextInput) { return field }
        for subview in view.subviews {
            if let field = textInput(in: subview) { return field }
        }
        return nil
    }

    private func settle(_ window: UIWindow, until condition: () -> Bool) -> Bool {
        let deadline = Date.now.addingTimeInterval(1)
        repeat {
            window.layoutIfNeeded()
            RunLoop.main.run(mode: .default, before: min(deadline, Date.now.addingTimeInterval(0.01)))
            if condition() { return true }
        } while Date.now < deadline
        return false
    }
}
