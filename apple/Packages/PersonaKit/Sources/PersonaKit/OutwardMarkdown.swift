import Foundation

/// The Markdown of a card that asks to approve something (#24269; the web's `outward` Markdown, #24195): words that will
/// be sent for others to read, or that say what will run, must not hide anything. Before it is drawn:
/// - a picture is never loaded (loading it tells its host who looked): it becomes a link reading `picture(host)`, its
///   alt text after it;
/// - a link shows where it really goes: its host after its words, unless its words already say it;
/// - `<` is escaped, so raw HTML and HTML comments stay literal text;
/// - a reference definition (`[ref]: address`) is made literal, so `![x][ref]` cannot load a picture either.
/// Code spans and code blocks (fenced or indented) are left as they are.
public nonisolated enum OutwardMarkdown {
    public static func apply(_ source: String, picture: (String) -> String) -> String {
        guard source.contains(where: { $0 == "[" || $0 == "<" }) else { return source }
        var out: [String] = []
        var fence: MarkdownFence?
        for line in source.split(separator: "\n", omittingEmptySubsequences: false).map(String.init) {
            let t = line.trimmingCharacters(in: .whitespaces)
            if let f = fence {
                if f.isClosed(by: t) { fence = nil }
                out.append(line)
            } else if let f = MarkdownFence.opening(t) {
                fence = f
                out.append(line)
            } else if line.hasPrefix("    ") || line.hasPrefix("\t") { // indented code (as `CodeCopyMarkdown`)
                out.append(line)
            } else {
                out.append(Self.line(line, picture: picture))
            }
        }
        return out.joined(separator: "\n")
    }

    /// Where an address really goes, in a few words: a web address's host, anything else as written.
    public static func place(_ address: String) -> String {
        guard let url = URL(string: address), let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https",
              let host = url.host, !host.isEmpty else { return address }
        return url.port.map { "\(host):\($0)" } ?? host
    }

    /// A reference definition: up to three spaces, `[label]:`, then the address.
    private static let definition = try! NSRegularExpression(pattern: #"^ {0,3}\[[^\]\n]+\]:"#)
    /// An inline link or picture: `[words](address "title")`, `!` first for a picture; the address may be in `<…>`.
    private static let link = try! NSRegularExpression(
        pattern: #"(!?)\[([^\]\n]*)\]\(\s*<?([^\s<>()]+)>?(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)"#)

    /// One line outside a code block.
    private static func line(_ line: String, picture: (String) -> String) -> String {
        let ns = line as NSString
        if definition.firstMatch(in: line, range: NSRange(location: 0, length: ns.length)) != nil {
            return "\\" + line.drop(while: { $0 == " " })
        }
        var out = ""
        var at = 0
        for code in PathMarkdown.codeSpans(Array(line.utf16)) {
            out += words(ns.substring(with: NSRange(location: at, length: code.whole.location - at)), picture: picture)
            out += ns.substring(with: code.whole)
            at = NSMaxRange(code.whole)
        }
        return out + words(ns.substring(from: at), picture: picture)
    }

    /// Words outside code: links and pictures rewritten, `<` escaped.
    private static func words(_ text: String, picture: (String) -> String) -> String {
        guard !text.isEmpty else { return text }
        let ns = text as NSString
        var out = ""
        var at = 0
        for m in link.matches(in: text, range: NSRange(location: 0, length: ns.length)) {
            out += escaped(ns.substring(with: NSRange(location: at, length: m.range.location - at)))
            let isPicture = m.range(at: 1).length > 0
            let words = ns.substring(with: m.range(at: 2))
            let address = ns.substring(with: m.range(at: 3))
            let host = place(address)
            if isPicture {
                let label = picture(host) + (words.trimmingCharacters(in: .whitespaces).isEmpty ? "" : " · " + words)
                out += "[" + escaped(label) + "](" + address + ")"
            } else {
                let said = words.trimmingCharacters(in: .whitespaces)
                out += "[" + escaped(words) + "](" + address + ")" + (said == address || said == host ? "" : " (" + escaped(host) + ")")
            }
            at = NSMaxRange(m.range)
        }
        return out + escaped(ns.substring(from: at))
    }

    /// `<` as literal text: no raw HTML, no HTML comment, no autolink hiding an address in brackets.
    private static func escaped(_ text: String) -> String {
        text.replacingOccurrences(of: "<", with: "\\<")
    }
}
