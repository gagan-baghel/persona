import Foundation

/// Where a streaming reply may stop while it is revealed, so a word never shows in half (as the web's words fade in
/// whole, `web/src/ui/stream/wordFade.ts`). A run of letters and digits is one word, also across an apostrophe or a dot
/// with letters on both sides ("don't", "e.g") or a dot or comma between digits ("3.14", "1,000"), and across `_`
/// ("snake_case"). Each Chinese or Japanese character is a word on its own, and so is every other character:
/// punctuation, an emoji, a space.
public nonisolated enum StreamWords {
    /// A word longer than this (a URL's path, a hash) may be cut: it would hold the reveal too long.
    public static let longest = 32

    private enum Kind: Equatable { case letter, digit, alone }

    private static func kind(_ c: Character) -> Kind {
        guard let s = c.unicodeScalars.first else { return .alone }
        let p = s.properties
        switch p.generalCategory {
        case .decimalNumber:
            return .digit
        case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter, .letterNumber,
             .nonspacingMark, .spacingMark, .enclosingMark, .connectorPunctuation:
            // Chinese and Japanese are read a character at a time.
            if p.isIdeographic || (0x3040...0x30FF).contains(s.value) || (0x31F0...0x31FF).contains(s.value)
                || (0xFF66...0xFF9F).contains(s.value) {
                return .alone
            }
            return .letter
        default:
            return .alone
        }
    }

    /// Whether `mid` keeps the characters either side of it in one word.
    private static func joins(_ mid: Character, _ before: Kind, _ after: Kind) -> Bool {
        guard before == after, before != .alone else { return false }
        switch mid {
        case ".", "'", "\u{2019}": return true
        case ",": return before == .digit
        default: return false
        }
    }

    /// Whether `a` and `b`, next to each other, are in one word (`z` the character before `a`, `c` the one after `b`).
    private static func together(_ z: Character?, _ a: Character, _ b: Character, _ c: Character?) -> Bool {
        let ka = kind(a), kb = kind(b)
        if ka != .alone, kb != .alone { return true }
        if ka != .alone, let c { return joins(b, ka, kind(c)) }
        if kb != .alone, let z { return joins(a, kind(z), kb) }
        return false
    }

    /// Whether showing `text` up to `i` would end outside a word. Its ends always are.
    public static func isBoundary(_ text: String, at i: String.Index) -> Bool {
        guard i > text.startIndex, i < text.endIndex else { return true }
        let a = text.index(before: i)
        let z = a > text.startIndex ? text[text.index(before: a)] : nil
        let c = text.index(after: i) < text.endIndex ? text[text.index(after: i)] : nil
        return !together(z, text[a], text[i], c)
    }

    /// `i` moved on to the end of the word it is inside and the whitespace after it (which goes with the word before
    /// it, as in the web's `splitWords`), no further than `limit` (a boundary). Inside a word longer than `longest`, `i`.
    public static func end(of text: String, from i: String.Index, limit: String.Index) -> String.Index {
        var j = i
        var n = 0
        while j < limit, !isBoundary(text, at: j) {
            j = text.index(after: j)
            n += 1
            if n > longest { return i }
        }
        while j < limit, text[j].isWhitespace { j = text.index(after: j) }
        return j
    }

    /// Where the word the text ends in starts, when it ends inside one that may still grow (its last character is a
    /// letter or a digit). Nil when it ends outside a word, or in one longer than `longest`.
    public static func trailingWord(of text: String) -> String.Index? {
        guard let last = text.last, kind(last) != .alone else { return nil }
        var j = text.index(before: text.endIndex)
        var n = 1
        while !isBoundary(text, at: j) {
            j = text.index(before: j)
            n += 1
            if n > longest { return nil }
        }
        return j
    }
}
