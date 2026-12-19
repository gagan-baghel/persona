import Foundation
import MarkdownUI
import PersonaKit
import PersonaWire
import SwiftUI

/// Safe read-only Markdown renderer for conversation sharing previews and selectable rows.
/// Reuses the app's `MarkdownUI` renderer and chat typography tokens while keeping previews strictly read-only:
/// only `http:`/`https:` links are tappable, remote images never load, raw HTML is never executed,
/// and fenced code blocks never promote to live views (`persona-view`, `mermaid`, `math`, `persona-pictures`).
struct AgentSharingMarkdown: View {
    let text: String
    var compact = false
    @Environment(\.openURL) private var openURL
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var fullHeight: CGFloat = 0

    private static let compactLines = 3
    private static let fullMemo = TextMemo<MarkdownContent>(limit: 256)
    private static let fullTheme = PerTextScale { makeShareTheme(compact: false) }
    private static let compactTheme = PerTextScale { makeShareTheme(compact: true) }

    var body: some View {
        if compact {
            let level = Theme.Level.secondary
            let lineHeight = level.size * level.lineHeight * Theme.textScale(typeSize)
            let cut = lineHeight * CGFloat(Self.compactLines)
            LineFoldClip(cut: cut, open: false) {
                markdown
                    .fixedSize(horizontal: false, vertical: true)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { fullHeight = $0 }
            }
            .clipped()
            .mask {
                if fullHeight > cut + LineFoldLayout.slack {
                    FoldFadeMask(line: lineHeight)
                } else {
                    Rectangle()
                }
            }
        } else {
            markdown
        }
    }

    private var markdown: some View {
        let content = Self.fullMemo(text) { MarkdownContent(Self.prepare($0)) }

        return Markdown(content)
            .markdownTheme(compact ? Self.compactTheme.value : Self.fullTheme.value)
            .markdownImageProvider(NoImages())
            .markdownInlineImageProvider(NoImages())
            .frame(maxWidth: .infinity, alignment: .leading)
            .environment(\.openURL, OpenURLAction { url in
                guard !compact, Self.isSafeLink(url) else { return .discarded }
                openURL(url)
                return .handled
            })
            .allowsHitTesting(!compact)
    }

    // MARK: - Safe Link & Markdown Sanitization

    /// Only `http:` and `https:` URLs with a non-empty host and no embedded credentials are allowed in share previews.
    nonisolated static func isSafeLink(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(),
              scheme == "https" || scheme == "http",
              let host = url.host, !host.isEmpty else {
            return false
        }
        return url.user == nil && url.password == nil
    }

    nonisolated static func isSafeLink(_ raw: String) -> Bool {
        var trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.hasPrefix("<"), trimmed.hasSuffix(">"), trimmed.count >= 2 {
            trimmed = String(trimmed.dropFirst().dropLast()).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        guard !trimmed.isEmpty, let url = URL(string: trimmed) else { return false }
        return isSafeLink(url)
    }

    /// Sanitizes unsafe Markdown links, reference link definitions, autolinks, and images outside code spans/fences,
    /// then applies the shared chat Markdown normalization helpers (minus live math/picture rewriting).
    nonisolated static func prepare(_ markdown: String) -> String {
        let safe = sanitize(markdown)
        let normalized = Links.markdown(CJKEmphasis.apply(InlineCodeGap.apply(ReplyBreaks.apply(safe))))
        return SingleTildeEscape.apply(normalized)
    }

    /// Strips unsafe link targets (non-http/https) to plain text and replaces images with bracketed alt text outside code.
    nonisolated static func sanitize(_ markdown: String) -> String {
        guard markdown.contains("[") || markdown.contains("<") else { return markdown }
        var out: [String] = []
        var fence: MarkdownFence?
        for line in markdown.split(separator: "\n", omittingEmptySubsequences: false).map(String.init) {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let current = fence {
                if current.isClosed(by: trimmed) { fence = nil }
                out.append(line)
                continue
            }
            if let opened = MarkdownFence.opening(trimmed) {
                fence = opened
                out.append(line)
                continue
            }
            if line.hasPrefix("    ") || line.hasPrefix("\t") {
                out.append(line)
                continue
            }
            if let neutralizedRef = sanitizeReferenceDefinition(line) {
                out.append(neutralizedRef)
                continue
            }
            out.append(sanitizeLine(line))
        }
        return out.joined(separator: "\n")
    }

    /// Collapses Markdown into a clean 1–2 line plain-prose snippet for the compact summary's latest messages list.
    nonisolated static func compactSnippet(_ text: String) -> String {
        var working = stripFencedCodeBlocks(text)
        working = stripInlineMarkdownSyntax(working)
        return working
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Shortens long multi-block messages for compact selectable rows while keeping safe inline Markdown formatting.
    /// Strips leading block prefixes (`#`, `>`, list markers) before joining lines so a heading on line 1
    /// does not turn the following paragraph bold.
    nonisolated static func compactExcerpt(_ text: String, maxChars: Int = 240) -> String {
        let withoutFences = stripFencedCodeBlocks(text)
        let lines = withoutFences
            .split(separator: "\n", omittingEmptySubsequences: true)
            .map { stripBlockPrefix($0) }
            .filter { !$0.isEmpty }
        let joined = lines.prefix(2).joined(separator: " ")
        guard joined.count > maxChars else { return joined }
        return String(joined.prefix(maxChars)).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
    }

    // MARK: - Line Scanners

    private nonisolated static func sanitizeReferenceDefinition(_ line: String) -> String? {
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        guard trimmed.hasPrefix("["),
              let closeBracket = trimmed.firstIndex(of: "]"),
              closeBracket > trimmed.index(after: trimmed.startIndex) else {
            return nil
        }
        let afterBracket = trimmed.index(after: closeBracket)
        guard afterBracket < trimmed.endIndex, trimmed[afterBracket] == ":" else { return nil }
        let rest = trimmed[trimmed.index(after: afterBracket)...].trimmingCharacters(in: .whitespaces)
        guard !rest.isEmpty else { return nil }
        let dest = extractDestination(from: rest)
        if isSafeLink(dest) { return nil }
        // Drop unsafe reference-style definitions (e.g. `[x]: javascript:alert(1)`) so cmark cannot link them.
        return ""
    }

    private nonisolated static func sanitizeLine(_ line: String) -> String {
        let chars = Array(line)
        let count = chars.count
        var out = ""
        out.reserveCapacity(count)
        var i = 0

        while i < count {
            // Preserve inline code spans verbatim.
            if chars[i] == "`" {
                var ticks = 0
                while i + ticks < count, chars[i + ticks] == "`" { ticks += 1 }
                var j = i + ticks
                var closed = false
                while j < count {
                    if chars[j] == "`" {
                        var closeTicks = 0
                        while j + closeTicks < count, chars[j + closeTicks] == "`" { closeTicks += 1 }
                        if closeTicks == ticks {
                            out.append(contentsOf: chars[i..<(j + closeTicks)])
                            i = j + closeTicks
                            closed = true
                            break
                        }
                        j += closeTicks
                    } else {
                        j += 1
                    }
                }
                if !closed {
                    out.append(contentsOf: chars[i..<(i + ticks)])
                    i += ticks
                }
                continue
            }

            // Markdown image `![alt](target)` -> never load remote/inline images; keep plain `[alt]` if non-empty.
            if chars[i] == "!", i + 1 < count, chars[i + 1] == "[",
               let match = parseInlineLink(chars, bracketIndex: i + 1) {
                let alt = match.label.trimmingCharacters(in: .whitespacesAndNewlines)
                if !alt.isEmpty {
                    out.append("[\(alt)]")
                }
                i = match.endIndex
                continue
            }

            // Markdown link `[label](target)` -> keep only when destination is safe http/https.
            if chars[i] == "[",
               let match = parseInlineLink(chars, bracketIndex: i) {
                let dest = extractDestination(from: match.rawTarget)
                if isSafeLink(dest) {
                    out.append(contentsOf: chars[i..<match.endIndex])
                } else {
                    out.append(sanitizeLine(match.label))
                }
                i = match.endIndex
                continue
            }

            // Autolink `<scheme:...>` -> keep safe http/https, neutralize any other URI scheme or email autolink.
            if chars[i] == "<", let close = findAutolinkEnd(chars, startIndex: i) {
                let inner = String(chars[(i + 1)..<close])
                if isSafeLink(inner) {
                    out.append(contentsOf: chars[i...close])
                } else if isPotentialAutolink(inner) {
                    out.append(inner)
                } else {
                    out.append(contentsOf: chars[i...close])
                }
                i = close + 1
                continue
            }

            out.append(chars[i])
            i += 1
        }

        return out
    }

    private nonisolated struct InlineLinkMatch {
        var label: String
        var rawTarget: String
        var endIndex: Int
    }

    private nonisolated static func parseInlineLink(_ chars: [Character], bracketIndex: Int) -> InlineLinkMatch? {
        let count = chars.count
        var j = bracketIndex + 1
        var bracketDepth = 1
        while j < count {
            if chars[j] == "\\", j + 1 < count {
                j += 2
                continue
            }
            if chars[j] == "[" {
                bracketDepth += 1
            } else if chars[j] == "]" {
                bracketDepth -= 1
                if bracketDepth == 0 { break }
            }
            j += 1
        }
        guard bracketDepth == 0, j + 1 < count, chars[j + 1] == "(" else { return nil }
        let label = String(chars[(bracketIndex + 1)..<j])
        var k = j + 2
        var parenDepth = 1
        while k < count {
            if chars[k] == "\\", k + 1 < count {
                k += 2
                continue
            }
            if chars[k] == "(" {
                parenDepth += 1
            } else if chars[k] == ")" {
                parenDepth -= 1
                if parenDepth == 0 { break }
            }
            k += 1
        }
        guard parenDepth == 0 else { return nil }
        let rawTarget = String(chars[(j + 2)..<k])
        return InlineLinkMatch(label: label, rawTarget: rawTarget, endIndex: k + 1)
    }

    private nonisolated static func extractDestination(from rawTarget: String) -> String {
        let trimmed = rawTarget.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        if trimmed.hasPrefix("<"), let endAngle = trimmed.firstIndex(of: ">") {
            return String(trimmed[trimmed.index(after: trimmed.startIndex)..<endAngle])
        }
        if let space = trimmed.firstIndex(where: \.isWhitespace) {
            return String(trimmed[..<space])
        }
        return trimmed
    }

    private nonisolated static func findAutolinkEnd(_ chars: [Character], startIndex: Int) -> Int? {
        var j = startIndex + 1
        while j < chars.count {
            let ch = chars[j]
            if ch == ">" { return j }
            if ch == "<" || ch.isWhitespace { return nil }
            j += 1
        }
        return nil
    }

    private nonisolated static func isPotentialAutolink(_ inner: String) -> Bool {
        if inner.contains(":") {
            guard let colon = inner.firstIndex(of: ":") else { return false }
            let scheme = inner[..<colon]
            guard let first = scheme.first, first.isASCII, first.isLetter else { return false }
            return scheme.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "+" || $0 == "." || $0 == "-") }
        }
        // Email autolink `<user@example.com>` -> cmark turns it into `mailto:`.
        return inner.contains("@") && !inner.hasPrefix("@") && !inner.hasSuffix("@")
    }

    private nonisolated static func stripFencedCodeBlocks(_ text: String) -> String {
        var out: [String] = []
        var fence: MarkdownFence?
        for line in text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init) {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if let current = fence {
                if current.isClosed(by: trimmed) { fence = nil }
                continue
            }
            if let opened = MarkdownFence.opening(trimmed) {
                fence = opened
                continue
            }
            out.append(line)
        }
        return out.joined(separator: "\n")
    }

    private nonisolated static func stripInlineMarkdownSyntax(_ text: String) -> String {
        var lines: [String] = []
        for rawLine in text.split(separator: "\n", omittingEmptySubsequences: false) {
            let line = stripBlockPrefix(rawLine)
            lines.append(stripImagesAndLinks(line))
        }
        let joined = lines.joined(separator: " ")
        return String(joined.filter { $0 != "*" && $0 != "_" && $0 != "`" && $0 != "~" })
    }

    private nonisolated static func stripBlockPrefix(_ rawLine: Substring) -> String {
        var line = String(rawLine).trimmingCharacters(in: .whitespaces)
        while line.hasPrefix("#") || line.hasPrefix(">") {
            line = String(line.dropFirst()).trimmingCharacters(in: .whitespaces)
        }
        if line.hasPrefix("- ") || line.hasPrefix("* ") || line.hasPrefix("+ ") {
            line = String(line.dropFirst(2))
        } else if let dot = line.firstIndex(of: "."),
                  dot > line.startIndex,
                  line[..<dot].allSatisfy(\.isNumber) {
            let next = line.index(after: dot)
            if next < line.endIndex, line[next] == " " {
                line = String(line[line.index(after: next)...])
            }
        }
        return line.trimmingCharacters(in: .whitespaces)
    }

    private nonisolated static func stripImagesAndLinks(_ line: String) -> String {
        let chars = Array(line)
        let count = chars.count
        var out = ""
        out.reserveCapacity(count)
        var i = 0
        while i < count {
            if chars[i] == "!", i + 1 < count, chars[i + 1] == "[",
               let match = parseInlineLink(chars, bracketIndex: i + 1) {
                out.append(match.label)
                i = match.endIndex
                continue
            }
            if chars[i] == "[",
               let match = parseInlineLink(chars, bracketIndex: i) {
                out.append(match.label)
                i = match.endIndex
                continue
            }
            out.append(chars[i])
            i += 1
        }
        return out
    }

    // MARK: - Safe MarkdownUI Theme & Image Blocking

    /// Never loads remote or inline images in sharing previews.
    private struct NoImages: ImageProvider, InlineImageProvider {
        func makeImage(url: URL?) -> some View { EmptyView() }
        func image(with url: URL, label: String) async throws -> Image { throw URLError(.unsupportedURL) }
    }

    @MainActor
    private static func makeShareTheme(compact: Bool) -> MarkdownUI.Theme {
        let baseSize = Theme.Level.secondary.size * Theme.Font.scale
        return MarkdownUI.Theme()
            .text {
                FontSize(baseSize)
                FontWeight(.regular)
            }
            .code {
                FontFamilyVariant(.monospaced)
                FontSize(.em(ReplyMetrics.inlineCode))
                InlineCodeInk()
            }
            .strong { FontWeight(.semibold) }
            .link { ForegroundColor(compact ? .primary : Theme.accent) }
            .paragraph { config in
                config.label
                    .runFonts()
                    .fixedSize(horizontal: false, vertical: true)
                    .relativeLineSpacing(.em(compact ? 0.12 : ReplyMetrics.lineSpacing))
                    .markdownMargin(top: 0, bottom: compact ? Theme.Space.flush : Theme.Space.s)
            }
            .heading1 { shareHeading($0, scale: compact ? 1.0 : 1.18, compact: compact) }
            .heading2 { shareHeading($0, scale: compact ? 1.0 : 1.1, compact: compact) }
            .heading3 { shareHeading($0, scale: 1.0, compact: compact) }
            .heading4 { shareHeading($0, scale: 1.0, compact: compact) }
            .heading5 { shareHeading($0, scale: 1.0, compact: compact) }
            .heading6 { shareHeading($0, scale: 1.0, compact: compact) }
            .listItem { config in
                config.label.markdownMargin(top: compact ? Theme.Space.flush : Theme.Space.xxs)
            }
            .blockquote { config in
                config.label
                    .runFonts()
                    .markdownTextStyle { ForegroundColor(.secondary) }
                    .padding(.leading, Theme.Space.s)
                    .overlay(alignment: .leading) {
                        Rectangle()
                            .fill(Theme.accent)
                            .frame(width: Theme.Size.rule)
                    }
                    .markdownMargin(top: Theme.Space.xxs, bottom: compact ? Theme.Space.flush : Theme.Space.s)
            }
            .codeBlock { config in
                MarkdownUI.Theme.plainCodeBlock(config)
                    .markdownMargin(top: Theme.Space.xs, bottom: Theme.Space.s)
            }
            .table { config in FittedTable(config: config) }
            .tableCell { config in FittedTableCell(config: config).runFonts() }
            .image { (_: BlockConfiguration) in EmptyView() }
    }

    @MainActor
    private static func shareHeading(_ config: BlockConfiguration, scale: CGFloat, compact: Bool) -> some View {
        config.label
            .runFonts()
            .markdownTextStyle {
                FontWeight(.semibold)
                FontSize(.em(scale))
            }
            .markdownMargin(top: compact ? Theme.Space.flush : Theme.Space.s, bottom: compact ? Theme.Space.flush : Theme.Space.xs)
    }
}
