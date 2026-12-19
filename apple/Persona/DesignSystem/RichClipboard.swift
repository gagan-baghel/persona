import Foundation
import MarkdownUI
import PersonaKit
import UIKit
import UniformTypeIdentifiers

/// Writes one pasteboard item so an editor can choose between the original text and its formatted representation.
@MainActor
enum RichClipboard {
    static func copyMarkdown(_ markdown: String, to board: UIPasteboard = .general) {
        copy(markdown, html: markdownHTML(markdown), to: board)
    }

    static func copy(_ text: String, html: String, to board: UIPasteboard = .general) {
        guard !html.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            board.string = text
            return
        }
        let document = "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>\(html)</body></html>"
        write(text, format: .html, data: Data(document.utf8), to: board)
    }

    static func copy(_ text: String, formatted: NSAttributedString?, to board: UIPasteboard = .general) {
        guard let formatted else {
            board.string = text
            return
        }
        let copy = NSMutableAttributedString(attributedString: formatted)
        let range = NSRange(location: 0, length: copy.length)
        // Selection overlays use transparent ink. The destination supplies its own colors.
        for key: NSAttributedString.Key in [.foregroundColor, .backgroundColor, .underlineColor, .strikethroughColor] {
            copy.removeAttribute(key, range: range)
        }
        formatted.enumerateAttribute(.link, in: range) { value, span, _ in
            guard let value else { return }
            let target = (value as? URL)?.absoluteString ?? (value as? String) ?? ""
            copy.removeAttribute(.link, range: span)
            if let safe = safeLink(target), let url = URL(string: safe) {
                copy.addAttribute(.link, value: url, range: span)
            }
        }
        let data = try? copy.data(from: range, documentAttributes: [.documentType: NSAttributedString.DocumentType.rtf])
        write(text, format: .rtf, data: data, to: board)
    }

    private static func write(_ text: String, format: UTType, data: Data?, to board: UIPasteboard) {
        guard let data else {
            board.string = text
            return
        }
        board.items = [[UTType.utf8PlainText.identifier: text, format.identifier: data]]
    }

    static func markdownHTML(_ markdown: String) -> String {
        let source = SingleTildeEscape.apply(Links.markdown(CJKEmphasis.apply(ReplyBreaks.apply(markdown))))
        // MarkdownUI's renderer omits raw HTML and escapes text. Keep image labels and task markers without
        // adding remote loads or controls to the pasted content.
        let html = MarkdownContent(source).renderHTML().replacing(/<!-- raw HTML omitted -->|<img\b[^>]*>|<input\b[^>]*>/) { match in
            let tag = match.output
            if let alt = tag.firstMatch(of: /\balt="([^"]*)"/)?.1 { return String(alt) }
            if tag.hasPrefix("<input") { return tag.contains("checked") ? "☑ " : "☐ " }
            return ""
        }
        return html.replacing(#/<a href="([^"]*)"[^>]*>([\s\S]*?)</a>/#) { match in
            let (_, href, label) = match.output
            let target = href.replacingOccurrences(of: "&amp;", with: "&")
            guard let safe = safeLink(target) else { return String(label) }
            let address = escapeHTML(safe)
            return "<a href=\"\(address)\">\(href == label ? address : String(label))</a>"
        }
    }

    static func escapeHTML(_ text: String) -> String {
        text.replacingOccurrences(of: "&", with: "&amp;")
            .replacingOccurrences(of: "<", with: "&lt;")
            .replacingOccurrences(of: ">", with: "&gt;")
            .replacingOccurrences(of: "\"", with: "&quot;")
    }

    /// Match the Web clipboard policy for links and temporary query credentials.
    private static func safeLink(_ address: String) -> String? {
        guard var url = URLComponents(string: address), let scheme = url.scheme?.lowercased(),
              url.user == nil, url.password == nil else { return nil }
        switch scheme {
        case "http", "https":
            guard let host = url.host, !host.isEmpty else { return nil }
        case "mailto", "tel": break
        default: return nil
        }
        if let items = url.queryItems {
            let safe = items.filter { !["token", "sig"].contains($0.name.lowercased()) }
            if safe.count != items.count { url.queryItems = safe.isEmpty ? nil : safe }
        }
        return url.string
    }
}
