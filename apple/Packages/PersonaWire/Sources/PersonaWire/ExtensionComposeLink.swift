import Foundation

/// An extension action's quick prompt. The hub checks that both fields match the extension's declaration.
public enum ExtensionComposeLink {
    /// Decode the original wire string before Foundation can repair an invalid escape or raw space.
    public static func text(_ raw: String, acceptsScheme: (String?) -> Bool) -> String? {
        guard let url = URL(string: raw, encodingInvalidCharacters: false), let scheme = url.scheme,
              acceptsScheme(scheme), let queryStart = raw.firstIndex(of: "?"), !raw.contains("#") else { return nil }
        // Check the raw authority too: URL parsing can treat an empty port as an absent one.
        let base = scheme.lowercased() + "://compose"
        let target = raw[..<queryStart].lowercased()
        guard target == base || target == base + "/" else { return nil }

        let query = raw[raw.index(after: queryStart)...]
        let pairs = query.split(separator: "&", maxSplits: 2, omittingEmptySubsequences: false)
        guard pairs.count == 2 else { return nil }
        var prompt: String?
        var text: String?
        for pair in pairs {
            let field = pair.split(separator: "=", maxSplits: 1, omittingEmptySubsequences: false)
            guard field.count == 2, let name = decode(field[0]), let value = decode(field[1]) else { return nil }
            switch name {
            case "prompt" where prompt == nil: prompt = value
            case "text" where text == nil: text = value
            default: return nil
            }
        }
        guard let prompt, !prompt.isEmpty, prompt.unicodeScalars.count <= 64,
              !prompt.unicodeScalars.contains(where: { $0.properties.isWhitespace }),
              let text, text.unicodeScalars.count <= 8_000,
              text.unicodeScalars.contains(where: { !$0.properties.isWhitespace }) else { return nil }
        return text
    }

    /// The hub uses form query encoding. Decode `+` before percent escapes so `%2B` stays a plus.
    private static func decode(_ field: Substring) -> String? {
        field.replacingOccurrences(of: "+", with: " ").removingPercentEncoding
    }
}
