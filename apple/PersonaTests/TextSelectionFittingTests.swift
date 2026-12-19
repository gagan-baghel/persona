import BeautifulUI
import Foundation
import SwiftUI
import Testing
@testable import Persona

struct TextSelectionFittingTests {
    @Test(arguments: ["", "short"])
    func dropsCaretFromLongerDraft(replacement: String) {
        let original = "a longer composer draft"
        let selection = TextSelection(insertionPoint: original.endIndex)
        #expect(selection.fitting(replacement) == nil)
    }

    @Test(arguments: ["", "message", "a👋\u{754C}e\u{0301}"])
    func keepsCaretAtEnd(text: String) throws {
        let selection = TextSelection(insertionPoint: text.endIndex)
        let kept = try #require(selection.fitting(text))
        #expect(kept == selection)
        #expect(nsRanges(kept, in: text) == [NSRange(location: text.utf16.count, length: 0)])
    }

    @Test func keepsMiddleRange() throws {
        let text = "a👋\u{754C}z"
        let selection = TextSelection(range: text.index(after: text.startIndex)..<text.index(before: text.endIndex))
        let kept = try #require(selection.fitting(text))
        #expect(kept == selection)
        #expect(nsRanges(kept, in: text) == [NSRange(location: 1, length: 3)])
    }

    @Test func keepsScalarBoundaryInsideCombiningCharacter() throws {
        let text = "e\u{0301}x"
        let scalars = text.unicodeScalars
        let selection = TextSelection(insertionPoint: scalars.index(after: scalars.startIndex))
        let kept = try #require(selection.fitting(text))
        #expect(kept == selection)
        #expect(nsRanges(kept, in: text) == [NSRange(location: 1, length: 0)])
    }

    @Test(arguments: ["a👋z", "a\u{754C}z", "e\u{0301}z"])
    func dropsStaleEndpointsInsideScalars(replacement: String) {
        let original = "ab"
        let selection = TextSelection(range: original.startIndex..<original.endIndex)
        #expect(selection.fitting(replacement) == nil)
    }

    @Test(arguments: ["👋", "\u{754C}", "e\u{0301}"])
    func dropsStaleCaretPastUnicodeText(replacement: String) {
        let original = "a longer composer draft"
        let selection = TextSelection(insertionPoint: original.endIndex)
        #expect(selection.fitting(replacement) == nil)
    }

    @Test func dropsCaretInsideEmojiSurrogatePair() {
        let text = "👋"
        let secondSurrogate = text.utf16.index(after: text.utf16.startIndex)
        #expect(TextSelection(insertionPoint: secondSurrogate).fitting(text) == nil)
    }

    @Test func dropsMultiSelectionWithOneStaleRange() {
        let original = "abcdef"
        let ranges = RangeSet([original.startIndex..<original.index(after: original.startIndex),
                               original.index(before: original.endIndex)..<original.endIndex])
        #expect(TextSelection(ranges: ranges).fitting("abcde") == nil)
    }

    @Test func keepsAllRangesInValidMultiSelection() throws {
        let text = "a👋z"
        let ranges = RangeSet([text.startIndex..<text.index(after: text.startIndex),
                               text.index(before: text.endIndex)..<text.endIndex])
        let selection = TextSelection(ranges: ranges)
        let kept = try #require(selection.fitting(text))
        #expect(kept == selection)
        #expect(nsRanges(kept, in: text) == [NSRange(location: 0, length: 1), NSRange(location: 3, length: 1)])
    }

    @MainActor @Test func insertedCaretFitsAfterNonASCIIText() throws {
        let text = "\u{754C}@abc"
        let selection = TextSelection.cursor(utf16: 2, in: text)
        let kept = try #require(selection.fitting(text))
        #expect(nsRanges(kept, in: text) == [NSRange(location: 2, length: 0)])
    }

    private func nsRanges(_ selection: TextSelection, in text: String) -> [NSRange] {
        switch selection.indices {
        case .selection(let range): return [NSRange(range, in: text)]
        case .multiSelection(let ranges): return ranges.ranges.map { NSRange($0, in: text) }
        @unknown default: return []
        }
    }
}
