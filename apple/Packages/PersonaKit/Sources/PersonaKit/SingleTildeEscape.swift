import Foundation

/// Escapes standalone single-tilde runs (`~`) outside code, math, HTML, link destinations, and bare URLs so
/// `cmark-gfm` and `AttributedString(markdown:)` only treat double tildes (`~~...~~`) as strikethrough (#23667).
public nonisolated enum SingleTildeEscape {
    public static func apply(_ text: String) -> String {
        guard text.utf8.contains(UInt8(ascii: "~")) else { return text }

        let lines = splitLinesPreservingCRLF(text)
        var out: [Substring] = []
        out.reserveCapacity(lines.count)
        var changed = false

        /// Active fenced code block opener and blockquote depth (`CJKEmphasis`'s fence rule).
        var fence: (opener: MarkdownFence, quotes: Int)?
        /// Closing marker (`$$` or `\]`) of a multi-line display math block.
        var mathEnd: String?
        var inList = false
        var inCode = false
        var afterBlank = true
        var afterText = false

        for line in lines {
            let trimmed = trimBlockLine(line)

            if let open = fence {
                let (depth, inner) = unquoted(trimmed, upTo: open.quotes)
                if depth == open.quotes {
                    if open.opener.isClosed(by: inner) { fence = nil }
                    out.append(line)
                    continue
                }
                fence = nil
            }

            if let end = mathEnd {
                if trimmed == end { mathEnd = nil }
                out.append(line)
                continue
            }

            if trimmed.isEmpty {
                afterBlank = true
                afterText = false
                out.append(line)
                continue
            }

            let indent = leadingIndent(line)
            if indent >= 4, !inList, inCode || !afterText {
                inCode = true
                afterBlank = false
                out.append(line)
                continue
            }
            inCode = false

            let wasBlank = afterBlank
            afterBlank = false
            afterText = false
            if listContent(trimmed) != nil {
                inList = true
            } else if wasBlank, indent == 0 {
                inList = false
            }

            let (quotes, quoted) = unquoted(trimmed)
            if indent < 4 || inList || quotes > 0, let open = MarkdownFence.opening(listContent(quoted) ?? quoted) {
                fence = (open, quotes)
                out.append(line)
                continue
            }

            if trimmed == "$$" || trimmed == "\\[" {
                mathEnd = trimmed == "$$" ? "$$" : "\\]"
                out.append(line)
                continue
            }

            if trimmed.hasPrefix("$$") || trimmed.hasPrefix("\\["), MathMarkdown.display(trimmed) != nil {
                out.append(line)
                continue
            }

            if isLinkReferenceDefinition(quoted, indent: quotes > 0 ? 0 : indent) {
                out.append(line)
                continue
            }

            afterText = !trimmed.hasPrefix("#")

            if let escaped = escapeLine(line) {
                out.append(Substring(escaped))
                changed = true
            } else {
                out.append(line)
            }
        }

        return changed ? out.joined(separator: "\n") : text
    }

    // MARK: - Line Escaping

    private static func escapeLine(_ line: Substring) -> String? {
        guard line.utf8.contains(UInt8(ascii: "~")) else { return nil }

        let c = Array(line)
        var skip = [Bool](repeating: false, count: c.count)
        for span in MathMarkdown.inlineSpans(c) {
            for k in span.range where k < c.count { skip[k] = true }
        }

        var out: [Character] = []
        var copiedUntil = 0
        var i = 0

        func flushAndEscapeTilde(at pos: Int) {
            if out.isEmpty { out.reserveCapacity(c.count + 4) }
            if copiedUntil < pos { out.append(contentsOf: c[copiedUntil..<pos]) }
            out.append("\\")
            out.append("~")
            copiedUntil = pos + 1
        }

        while i < c.count {
            if skip[i] {
                i += 1
                continue
            }

            switch c[i] {
            case "\\":
                i = min(i + 2, c.count)

            case "`":
                let n = unskippedRun(of: "`", in: c, at: i, skip: skip)
                if let close = closingBacktickRun(count: n, in: c, from: i + n) {
                    i = close + n
                } else {
                    i += n
                }

            case "<":
                if let end = htmlOrAutolinkEnd(in: c, at: i) {
                    i = end
                } else {
                    i += 1
                }

            case "]":
                if i + 1 < c.count, c[i + 1] == "(", let end = inlineLinkDestinationEnd(in: c, openParen: i + 1) {
                    i = end
                } else {
                    i += 1
                }

            case "h", "H":
                if let end = urlEnd(in: c, at: i) {
                    i = end
                } else {
                    i += 1
                }

            case "~":
                let n = unskippedRun(of: "~", in: c, at: i, skip: skip)
                if n == 1 {
                    flushAndEscapeTilde(at: i)
                }
                i += n

            default:
                i += 1
            }
        }

        guard !out.isEmpty else { return nil }
        if copiedUntil < c.count { out.append(contentsOf: c[copiedUntil..<c.count]) }
        return String(out)
    }

    // MARK: - Inline Scanners

    private static func unskippedRun(of target: Character, in c: [Character], at start: Int, skip: [Bool]) -> Int {
        var j = start
        while j < c.count, c[j] == target, !skip[j] { j += 1 }
        return j - start
    }

    private static func closingBacktickRun(count: Int, in c: [Character], from start: Int) -> Int? {
        var j = start
        while j < c.count {
            guard c[j] == "`" else {
                j += 1
                continue
            }
            var n = 0
            while j + n < c.count, c[j + n] == "`" { n += 1 }
            if n == count { return j }
            j += n
        }
        return nil
    }

    private static func htmlOrAutolinkEnd(in c: [Character], at start: Int) -> Int? {
        let count = c.count
        guard start + 2 < count else { return nil }

        // HTML comment: `<!-- ... -->`
        if start + 6 < count, c[start + 1] == "!", c[start + 2] == "-", c[start + 3] == "-" {
            var k = start + 4
            while k + 2 < count {
                if c[k] == "-", c[k + 1] == "-", c[k + 2] == ">" { return k + 3 }
                k += 1
            }
        }

        // Autolink (`<scheme:...>` or `<user@domain>`): no whitespace or `<` before `>`.
        var k = start + 1
        var sawColon = false
        var sawAt = false
        var validAutolink = true
        while k < count, c[k] != ">" {
            let ch = c[k]
            if ch.isWhitespace || ch == "<" {
                validAutolink = false
                break
            }
            if ch == ":" { sawColon = true }
            if ch == "@" { sawAt = true }
            k += 1
        }
        if validAutolink, k < count, c[k] == ">", k > start + 2 {
            let inner = c[(start + 1)..<k]
            if sawColon, isURISchemeAutolink(inner) { return k + 1 }
            if sawAt, isEmailAutolink(inner) { return k + 1 }
        }

        // HTML open tag (`<tag ...>`) or close tag (`</tag>`).
        let isClose = c[start + 1] == "/"
        var p = isClose ? start + 2 : start + 1
        guard p < count, isASCIILetter(c[p]) else { return nil }
        p += 1
        while p < count, isASCIILetter(c[p]) || isASCIIDigit(c[p]) || c[p] == "-" { p += 1 }
        guard p < count else { return nil }

        if isClose {
            while p < count, c[p] == " " || c[p] == "\t" { p += 1 }
            return p < count && c[p] == ">" ? p + 1 : nil
        }

        guard c[p] == ">" || c[p] == "/" || c[p] == " " || c[p] == "\t" else { return nil }
        var quote: Character?
        while p < count {
            let ch = c[p]
            if let q = quote {
                if ch == q { quote = nil }
            } else if ch == "\"" || ch == "'" {
                quote = ch
            } else if ch == ">" {
                return p + 1
            } else if ch == "<" {
                return nil
            }
            p += 1
        }
        return nil
    }

    private static func isURISchemeAutolink(_ inner: ArraySlice<Character>) -> Bool {
        guard let first = inner.first, isASCIILetter(first),
              let colon = inner.firstIndex(of: ":")
        else { return false }
        let schemeLen = inner.distance(from: inner.startIndex, to: colon)
        guard (2...32).contains(schemeLen) else { return false }
        return inner[inner.startIndex..<colon].allSatisfy {
            isASCIILetter($0) || isASCIIDigit($0) || $0 == "+" || $0 == "." || $0 == "-"
        }
    }

    private static func isEmailAutolink(_ inner: ArraySlice<Character>) -> Bool {
        guard let at = inner.firstIndex(of: "@"), at > inner.startIndex else { return false }
        let afterAt = inner.index(after: at)
        guard afterAt < inner.endIndex else { return false }
        let local = inner[..<at]
        let domain = inner[afterAt...]
        let localValid = local.allSatisfy {
            isASCIILetter($0) || isASCIIDigit($0) || "!#$%&'*+/=?^_`{|}~.-".contains($0)
        }
        guard localValid, let first = domain.first, let last = domain.last,
              isASCIILetter(first) || isASCIIDigit(first),
              isASCIILetter(last) || isASCIIDigit(last)
        else { return false }
        return domain.allSatisfy { isASCIILetter($0) || isASCIIDigit($0) || $0 == "-" || $0 == "." }
    }

    private static func inlineLinkDestinationEnd(in c: [Character], openParen: Int) -> Int? {
        var k = openParen + 1
        while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
        guard k < c.count else { return nil }

        if c[k] == "<" {
            k += 1
            while k < c.count {
                if c[k] == "\\", k + 1 < c.count {
                    k += 2
                } else if c[k] == ">" {
                    k += 1
                    break
                } else if c[k] == "<" {
                    return nil
                } else {
                    k += 1
                }
            }
            guard k <= c.count, k > openParen + 2, c[k - 1] == ">" else { return nil }
            return finishOptionalLinkTitleAndClose(in: c, from: k)
        }

        var depth = 1
        while k < c.count {
            let ch = c[k]
            if ch == "\\", k + 1 < c.count {
                k += 2
            } else if ch == "(" {
                depth += 1
                k += 1
            } else if ch == ")" {
                depth -= 1
                if depth == 0 { return k + 1 }
                k += 1
            } else if ch == " " || ch == "\t" {
                guard depth == 1 else { return nil }
                return finishOptionalLinkTitleAndClose(in: c, from: k)
            } else {
                k += 1
            }
        }
        return nil
    }

    private static func finishOptionalLinkTitleAndClose(in c: [Character], from start: Int) -> Int? {
        var k = start
        while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
        guard k < c.count else { return nil }
        if c[k] == ")" { return k + 1 }

        let opener = c[k]
        guard opener == "\"" || opener == "'" || opener == "(" else { return nil }
        let closer: Character = opener == "(" ? ")" : opener
        k += 1
        while k < c.count {
            if c[k] == "\\", k + 1 < c.count {
                k += 2
            } else if c[k] == closer {
                k += 1
                while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
                return k < c.count && c[k] == ")" ? k + 1 : nil
            } else if opener == "(", c[k] == "(" {
                return nil
            } else {
                k += 1
            }
        }
        return nil
    }

    private static func urlEnd(in c: [Character], at i: Int) -> Int? {
        guard i == 0 || !(c[i - 1].isASCII && (c[i - 1].isLetter || c[i - 1].isNumber)) else { return nil }
        let head = String(c[i..<min(c.count, i + 8)]).lowercased()
        let scheme = head.hasPrefix("https://") ? 8 : head.hasPrefix("http://") ? 7 : 0
        guard scheme > 0 else { return nil }
        var j = i + scheme
        while j < c.count, c[j].isASCII, !c[j].isWhitespace, !"<>]`".contains(c[j]) { j += 1 }
        return j
    }

    // MARK: - Block Helpers

    /// Splits `text` at LF (`0x0A`) bytes instead of Swift `Character` so trailing CR (`\r`) in `\r\n` stays with its line.
    private static func splitLinesPreservingCRLF(_ text: String) -> [Substring] {
        let utf8 = text.utf8
        var lines: [Substring] = []
        var lineStart = utf8.startIndex
        var idx = lineStart
        while idx < utf8.endIndex {
            if utf8[idx] == 0x0A {
                lines.append(text[lineStart..<idx])
                idx = utf8.index(after: idx)
                lineStart = idx
            } else {
                idx = utf8.index(after: idx)
            }
        }
        lines.append(text[lineStart..<utf8.endIndex])
        return lines
    }

    private static func trimBlockLine(_ line: Substring) -> String {
        var slice = line
        while let first = slice.first, first == " " || first == "\t" || first == "\r" {
            slice = slice.dropFirst()
        }
        while let last = slice.last, last == " " || last == "\t" || last == "\r" {
            slice = slice.dropLast()
        }
        return String(slice)
    }

    private static func leadingIndent(_ line: Substring) -> Int {
        var n = 0
        for scalar in line.unicodeScalars {
            if scalar == " " {
                n += 1
            } else if scalar == "\t" {
                n += 4
            } else {
                break
            }
        }
        return n
    }

    private static func isLinkReferenceDefinition(_ trimmed: String, indent: Int) -> Bool {
        guard indent < 4, trimmed.first == "[" else { return false }
        let c = Array(trimmed)
        var i = 1
        var hasNonSpace = false
        while i < c.count {
            if c[i] == "\\", i + 1 < c.count {
                hasNonSpace = true
                i += 2
            } else if c[i] == "[" {
                return false
            } else if c[i] == "]" {
                guard hasNonSpace, i + 1 < c.count, c[i + 1] == ":" else { return false }
                var k = i + 2
                while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
                if k == c.count { return true }
                if c[k] == "<" {
                    k += 1
                    while k < c.count {
                        if c[k] == "\\", k + 1 < c.count { k += 2 }
                        else if c[k] == ">" { k += 1; break }
                        else if c[k] == "<" { return false }
                        else { k += 1 }
                    }
                    guard k <= c.count, c[k - 1] == ">" else { return false }
                } else {
                    while k < c.count, c[k] != " ", c[k] != "\t" { k += 1 }
                }
                while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
                if k == c.count { return true }
                let opener = c[k]
                guard opener == "\"" || opener == "'" || opener == "(" else { return false }
                let closer: Character = opener == "(" ? ")" : opener
                k += 1
                while k < c.count {
                    if c[k] == "\\", k + 1 < c.count { k += 2 }
                    else if c[k] == closer {
                        k += 1
                        while k < c.count, c[k] == " " || c[k] == "\t" { k += 1 }
                        return k == c.count
                    } else if opener == "(", c[k] == "(" {
                        return false
                    } else {
                        k += 1
                    }
                }
                return false
            } else {
                if !c[i].isWhitespace { hasNonSpace = true }
                i += 1
            }
        }
        return false
    }

    private static func listContent(_ trimmed: String) -> String? {
        var rest = Substring(trimmed)
        if let first = rest.first, "-*+".contains(first) {
            rest = rest.dropFirst()
        } else {
            let digits = rest.prefix { $0.isASCII && $0.isNumber }
            guard (1...9).contains(digits.count) else { return nil }
            rest = rest.dropFirst(digits.count)
            guard let mark = rest.first, mark == "." || mark == ")" else { return nil }
            rest = rest.dropFirst()
            if rest.isEmpty { return "" }
        }
        guard let next = rest.first, next == " " || next == "\t" else { return nil }
        return rest.trimmingCharacters(in: .whitespaces)
    }

    private static func unquoted(_ trimmed: String, upTo limit: Int = .max) -> (Int, String) {
        var depth = 0
        var rest = Substring(trimmed)
        while depth < limit, rest.first == ">" {
            rest = rest.dropFirst().drop { $0 == " " || $0 == "\t" }
            depth += 1
        }
        return (depth, String(rest))
    }

    private static func isASCIILetter(_ ch: Character) -> Bool {
        ch.isASCII && ch.isLetter
    }

    private static func isASCIIDigit(_ ch: Character) -> Bool {
        ch.isASCII && ch.isNumber
    }
}
