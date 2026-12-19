import CoreGraphics
import Foundation

/// A streaming reply cut where a block has certainly ended: a blank line outside a code fence and a `$$` or `\[ … \]`
/// formula block, followed by a line that starts a new top-level block (not an indented line, a list item or a quote,
/// which continue the block above; nor a last line that may still become a list item, a "2" before its "."). A text
/// with reference definitions or HTML blocks stays one piece: its parts depend on each other. Everything before the
/// last cut stays the same as the text grows. The web's rules (`web/src/ui/stream/chunks.ts`), except that a line inside
/// a code fence or a formula is never a reference definition or an HTML block (the web looks at every line, so a
/// reply showing HTML code was never cut).
public nonisolated enum StreamChunks {
    public static func split(_ text: String) -> (done: [String], tail: String) {
        guard text.contains("\n\n") || text.contains("\r\n\r\n") else { return ([], text) }
        let lines = text.components(separatedBy: "\n")
        var done: [String] = []
        var start = 0
        var fence: MarkdownFence?
        var math = false
        for (i, line) in lines.enumerated() {
            let t = bare(line).trimmingCharacters(in: .whitespaces)
            if let f = fence {
                if f.isClosed(by: t) { fence = nil }
                continue
            }
            if let f = MarkdownFence.opening(t) { fence = f; continue }
            if t == "$$" { math.toggle(); continue }
            if t == "\\[" { math = true; continue } // made $$ … $$ by MathMarkdown only once its \] is there
            if t == "\\]" { math = false; continue }
            if !math, needsWholeDocument(bare(line)) { return ([], text) }
            guard !math, t.isEmpty, i > start, i + 1 < lines.count else { continue }
            let next = bare(lines[i + 1])
            guard !next.isEmpty, !continues(next), !(i + 2 == lines.count && mayBecomeListItem(next)) else { continue }
            done.append(lines[start..<i].joined(separator: "\n"))
            start = i + 1
        }
        return (done, lines[start...].joined(separator: "\n"))
    }

    /// The line without the "\r" of a CRLF line end.
    private static func bare(_ line: String) -> Substring {
        line.hasSuffix("\r") ? line.dropLast() : line[...]
    }

    /// A line that continues the block above it: indented, a list item (also one with no text yet) or a quote.
    static func continues(_ line: Substring) -> Bool {
        guard let first = line.first else { return false }
        if first == " " || first == "\t" || first == ">" { return true }
        let rest: Substring
        if "-+*".contains(first) {
            rest = line.dropFirst()
        } else {
            let digits = line.prefix(while: isDigit)
            guard (1...9).contains(digits.count), let mark = line.dropFirst(digits.count).first, mark == "." || mark == ")" else { return false }
            rest = line.dropFirst(digits.count + 1)
        }
        return rest.first.map { $0 == " " || $0 == "\t" } ?? true
    }

    /// A last line that may still become a list item: a marker alone, or digits with or without their "." or ")".
    static func mayBecomeListItem(_ line: Substring) -> Bool {
        if line.count == 1, let c = line.first, "-+*".contains(c) { return true }
        let digits = line.prefix(while: isDigit)
        guard (1...9).contains(digits.count) else { return false }
        let rest = line.dropFirst(digits.count)
        return rest.isEmpty || rest == "." || rest == ")"
    }

    private static func isDigit(_ c: Character) -> Bool { ("0"..."9").contains(c) }

    private static let referenceDefinition = try! NSRegularExpression(pattern: #"^\[(?:\\[^\r\n]|[^\]\\\r\n])+\]:"#)
    private static let htmlBlock = try! NSRegularExpression(pattern: #"^<(?:!--|\?|!\[CDATA\[|![A-Za-z]|/?[A-Za-z][A-Za-z0-9-]*(?:[\t />]|$))"#)

    /// A line that starts a reference definition (`[x]: url`, used above it) or an HTML block: cut apart, a piece would
    /// lose what it needs.
    static func needsWholeDocument(_ line: Substring) -> Bool {
        let spaces = line.prefix { $0 == " " }.count
        guard spaces <= 3, let c = line.dropFirst(spaces).first, c == "<" || c == "[" else { return false }
        let s = String(line.dropFirst(spaces))
        let pattern = c == "<" ? htmlBlock : referenceDefinition
        return pattern.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
    }

    /// The space MarkdownUI's theme puts between the last block of one piece and the first of the next (the larger
    /// of the two margins, `MarkdownUI.Theme.persona`).
    public static func gap(after prev: String, before next: String) -> CGFloat {
        let last = prev.split(separator: "\n").last.map { $0.trimmingCharacters(in: .whitespaces) } ?? ""
        let first = next.split(separator: "\n").first.map { $0.trimmingCharacters(in: .whitespaces) } ?? ""
        func top(_ l: String) -> CGFloat {
            if l.hasPrefix("# ") { return 16 }
            if l.hasPrefix("## ") { return 14 }
            if l.hasPrefix("### ") { return 12 }
            if l.hasPrefix("```") || l.hasPrefix("~~~") || l.hasPrefix("|") { return 4 }
            return 0
        }
        func bottom(_ l: String) -> CGFloat {
            if l.hasPrefix("```") || l.hasPrefix("~~~") || l.hasPrefix("|") { return 12 }
            if l.hasPrefix("# ") { return 8 }
            if l.hasPrefix("## ") { return 6 }
            if l.hasPrefix("### ") { return 4 }
            return 10
        }
        return max(top(first), bottom(last))
    }
}
