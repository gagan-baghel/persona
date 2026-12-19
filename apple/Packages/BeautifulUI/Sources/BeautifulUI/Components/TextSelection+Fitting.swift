import SwiftUI

extension TextSelection {
    /// Keeps the selection only while all of its endpoints can be used with the current text.
    public nonisolated func fitting(_ text: String) -> TextSelection? {
        let start = text.startIndex
        let end = text.endIndex
        let scalars = text.unicodeScalars

        // Bits 2 and 3 of the frozen String.Index ABI identify UTF-8 and UTF-16 storage.
        // Even the failable scalar conversion can trap when it transcodes an out-of-bounds index.
        let encodingMask: UInt64 = 0b1100
        let textEncoding = unsafeBitCast(end, to: UInt64.self) & encodingMask

        func fits(_ index: String.Index) -> Bool {
            guard start <= index, index <= end else { return false }
            let indexEncoding = unsafeBitCast(index, to: UInt64.self) & encodingMask
            guard indexEncoding == 0 || (indexEncoding & textEncoding) != 0 else { return false }
            return String.Index(index, within: scalars) != nil
        }

        func fitsRange(_ range: Range<String.Index>) -> Bool {
            fits(range.lowerBound) && fits(range.upperBound)
        }

        switch indices {
        case .selection(let range): return fitsRange(range) ? self : nil
        case .multiSelection(let ranges): return ranges.ranges.allSatisfy(fitsRange) ? self : nil
        @unknown default: return nil
        }
    }
}

extension Binding where Value == TextSelection? {
    /// SwiftUI may read the selection after the owner replaces the draft and before a new caret is reported.
    @MainActor public func fitting(_ text: Binding<String>) -> Self {
        Binding(
            get: { self.wrappedValue?.fitting(text.wrappedValue) },
            set: { value, transaction in self.transaction(transaction).wrappedValue = value }
        )
    }
}
