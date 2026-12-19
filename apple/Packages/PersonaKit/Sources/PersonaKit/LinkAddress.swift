import Foundation

/// A web link's real address as a long press on it shows it (docs/apple/ios.md "Pressing a link"): the host first and
/// whole, then the rest. What it is for is seeing where a link really goes, so nothing in it can push the host aside:
/// `https://` is left out (the usual case), `http://` is shown (the page is not encrypted), and a user name before the
/// host (`https://example.com@other.example/`, a phishing trick) is not shown at all. Copy and Share still give the
/// whole URL.
public nonisolated struct LinkAddress: Equatable, Sendable {
    /// `http://` when the link is not encrypted; empty for `https://`.
    public var scheme: String
    /// The host, with its port when it has one: never shortened.
    public var host: String
    /// The path, query and fragment, percent escapes decoded where they decode to text.
    public var rest: String

    public init?(_ url: URL) {
        guard let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let comps = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let host = comps.percentEncodedHost, !host.isEmpty else { return nil }
        self.scheme = scheme == "http" ? "http://" : ""
        self.host = host.lowercased() + (comps.port.map { ":\($0)" } ?? "")
        var rest = comps.percentEncodedPath
        if let q = comps.percentEncodedQuery { rest += "?" + q }
        if let f = comps.percentEncodedFragment { rest += "#" + f }
        if rest == "/" { rest = "" }
        // Decoded only where the result has no line breaks or other controls: those would hide what follows them.
        if let decoded = rest.removingPercentEncoding, !decoded.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) {
            rest = decoded
        }
        self.rest = rest
    }
}

/// Link words that read as one web address while the link goes to another site (K4 of the link long press): the words
/// `example.com/account` on a link to `account-example.example.net`. Ordinary words (「官方文档」, "the docs") are not
/// an address and never warn, nor do words naming the same site (`example.com` on a link to `docs.example.com`).
public nonisolated enum LinkLookalike {
    /// The site the words name and the one the link opens, when they are not the same; nil otherwise.
    public static func mismatch(words: String, url: URL) -> (said: String, opens: String)? {
        guard let actualHost = url.host()?.lowercased(), let said = claimedHost(words) else { return nil }
        let a = site(of: said), b = site(of: actualHost)
        return a == b ? nil : (a, b)
    }

    /// The host the words name, when the words are one web address: with `http(s)://` or `www.`, or a bare
    /// `name.tld[/…]` whose last label is a common web suffix (so `README.md`, `main.go` and `app.py`, file names in a
    /// coding chat, are not addresses).
    static func claimedHost(_ words: String) -> String? {
        let w = words.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !w.isEmpty, !w.contains(where: \.isWhitespace) else { return nil }
        let lower = w.lowercased()
        if lower.hasPrefix("http://") || lower.hasPrefix("https://") {
            return URL(string: w)?.host()?.lowercased()
        }
        let hostPart = String(lower.prefix { $0 != "/" && $0 != "?" && $0 != "#" })
        let labels = hostPart.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
        guard labels.count >= 2, labels.allSatisfy(isLabel) else { return nil }
        if labels[0] == "www" { return hostPart }
        guard let tld = labels.last, webSuffixes.contains(tld) else { return nil }
        return hostPart
    }

    /// The registrable part of a host: its last two labels, or three under a country's second level (`example.com.cn`,
    /// `example.co.uk`). No public suffix list: close enough to tell one site from another in link words.
    static func site(of host: String) -> String {
        var labels = host.lowercased().split(separator: ".").map(String.init)
        if labels.first == "www" { labels.removeFirst() }
        guard labels.count > 2 else { return labels.joined(separator: ".") }
        let n = labels.count
        let take = labels[n - 1].count == 2 && secondLevels.contains(labels[n - 2]) ? 3 : 2
        return labels.suffix(take).joined(separator: ".")
    }

    private static func isLabel(_ s: String) -> Bool {
        !s.isEmpty && s.count <= 63 && !s.hasPrefix("-") && !s.hasSuffix("-")
            && s.unicodeScalars.allSatisfy { ($0.value >= 0x61 && $0.value <= 0x7A) || ($0.value >= 0x30 && $0.value <= 0x39) || $0 == "-" }
    }

    /// Suffixes that read as a web address in words; file extensions that are also country codes (`md`, `rs`, `sh`,
    /// `py`…) are left out on purpose.
    static let webSuffixes: Set<String> = [
        "com", "net", "org", "edu", "gov", "int", "mil", "info", "biz", "io", "co", "me", "dev", "app", "cloud", "xyz", "top",
        "site", "online", "store", "shop", "tech", "cn", "hk", "tw", "jp", "kr", "uk", "us", "de", "fr", "ru", "in", "ca", "au",
    ]

    /// Second-level labels a country's registry sells names under.
    static let secondLevels: Set<String> = ["com", "net", "org", "edu", "gov", "co", "ac", "ne", "or", "go"]
}
