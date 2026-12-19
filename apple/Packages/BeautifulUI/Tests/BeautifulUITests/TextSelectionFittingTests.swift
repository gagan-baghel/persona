import CoreFoundation
import Foundation
import SwiftUI
import Testing
@testable import BeautifulUI

struct TextSelectionFittingTests {
    @Test func rejectsStaleIndexFromUTF16Storage() throws {
        let units = Array(repeating: UniChar(0x754C), count: 32)
        let bridged = units.withUnsafeBufferPointer { buffer in
            CFStringCreateWithCharacters(nil, buffer.baseAddress, buffer.count)! as String
        }
        try #require(!bridged.isContiguousUTF8)
        let cursor = TextSelection(insertionPoint: bridged.endIndex)
        let kept = try #require(cursor.fitting(bridged))
        guard case .selection(let range) = kept.indices else {
            Issue.record("Expected an insertion point")
            return
        }
        #expect(kept == cursor)
        #expect(NSRange(range, in: bridged) == NSRange(location: 32, length: 0))

        // The offset fits the replacement's UTF-8 storage but exceeds its UTF-16 length.
        let replacement = String(repeating: "\u{754C}", count: 16)
        #expect(cursor.fitting(replacement) == nil)
    }

    @MainActor @Test func bindingReadsCurrentDraftAndStoresSelectionUnchanged() throws {
        let draft = Draft()
        let text = Binding(get: { draft.text }, set: { draft.text = $0 })
        let selection = Binding(get: { draft.selection }, set: { draft.selection = $0 }).fitting(text)
        let original = draft.text
        let cursor = TextSelection(insertionPoint: original.endIndex)
        selection.wrappedValue = cursor
        draft.text = ""
        #expect(selection.wrappedValue == nil)
        selection.wrappedValue = cursor
        #expect(draft.selection == cursor)
        text.wrappedValue = original
        let kept = try #require(selection.wrappedValue)
        guard case .selection(let range) = kept.indices else {
            Issue.record("Expected an insertion point")
            return
        }
        #expect(kept == cursor)
        #expect(NSRange(range, in: original) == NSRange(location: original.utf16.count, length: 0))
    }

    @MainActor private final class Draft {
        var text = "Composer 👋"
        var selection: TextSelection?
    }
}
