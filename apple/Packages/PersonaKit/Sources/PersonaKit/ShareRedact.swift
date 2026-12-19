import Foundation

public nonisolated struct ShareRedactMatch: Equatable, Identifiable, Sendable {
    public let category: ShareRedact.Category
    /// Character boundaries in the original text snapshot.
    public let range: Range<String.Index>
    /// Half-open offsets in the original text, in the same units as NSRange.
    public let utf16Range: Range<Int>
    public let replacement: String

    /// Identifies this occurrence within a snapshot from its category and offsets.
    public var id: String { "\(category.rawValue)-\(utf16Range.lowerBound)-\(utf16Range.upperBound)" }
}

public nonisolated struct ShareRedactSummary: Equatable, Sendable {
    /// Detected occurrences, deduplicated within each category, even when the category or mode is off.
    public let totalByCategory: [ShareRedact.Category: Int]
    /// Effective spans after applying the options and merging overlaps across categories.
    public let activeByCategory: [ShareRedact.Category: Int]
    public var total: Int { totalByCategory.values.reduce(0, +) }
    public var active: Int { activeByCategory.values.reduce(0, +) }
}

/// Local text redaction for conversation image exports. See web/src/lib/share-redact.ts for the shared detection rules.
public nonisolated enum ShareRedact {
    public enum Category: String, CaseIterable, Sendable {
        case secrets, pii, networkPaths, custom

        fileprivate var priority: Int {
            switch self {
            case .custom: 3
            case .secrets: 2
            case .pii: 1
            case .networkPaths: 0
            }
        }
    }

    public enum Mode: String, CaseIterable, Sendable {
        case off, semantic, solidMask, mosaicMask
    }

    public enum Placeholder: Sendable {
        case token, openAIKey, secretValue, email, phone, card, id, ip, home, homeDirectory, custom

        fileprivate var category: Category {
            switch self {
            case .token, .openAIKey, .secretValue: .secrets
            case .email, .phone, .card, .id: .pii
            case .ip, .home, .homeDirectory: .networkPaths
            case .custom: .custom
            }
        }

        fileprivate var text: String {
            switch self {
            case .token: "<token>"
            case .openAIKey: "sk-••••"
            case .secretValue: "••••"
            case .email: "[email]"
            case .phone: "[phone]"
            case .card: "[card]"
            case .id: "[ID]"
            case .ip: "[IP]"
            case .home: "~"
            case .homeDirectory: "~/"
            case .custom: "[redacted]"
            }
        }
    }

    public struct Options: Sendable {
        public var mode: Mode
        public var enabledCategories: Set<Category>
        public var customTerms: [String]
        /// Trusted, localized replacements supplied by the caller.
        public var placeholders: [Placeholder: String]

        public init(
            mode: Mode = .semantic,
            enabledCategories: Set<Category> = Set(Category.allCases),
            customTerms: [String] = [],
            placeholders: [Placeholder: String] = [:]
        ) {
            self.mode = mode
            self.enabledCategories = enabledCategories
            self.customTerms = customTerms
            self.placeholders = placeholders
        }
    }

    public enum Slice: Equatable, Sendable {
        case text(String)
        case redacted(ShareRedactMatch)
    }

    public struct Analysis: Equatable, Sendable {
        public let mode: Mode
        /// Effective matches as disjoint spans in source order.
        public let matches: [ShareRedactMatch]
        public let summary: ShareRedactSummary

        /// Pass the original snapshot. Redacted slices carry only range metadata and the replacement for rendering.
        public func slices(in text: String) -> [Slice] {
            var slices: [Slice] = []
            var cursor = text.startIndex
            for match in matches {
                if cursor < match.range.lowerBound {
                    slices.append(.text(String(text[cursor..<match.range.lowerBound])))
                }
                slices.append(.redacted(match))
                cursor = match.range.upperBound
            }
            if cursor < text.endIndex {
                slices.append(.text(String(text[cursor...])))
            }
            return slices
        }
    }

    public enum SenderRole: Sendable { case user, assistant }

    public enum ScanError: Error { case deadlineExceeded }

    /// Detects sensitive spans and counts for the selected mode. An incomplete scan throws.
    public static func analyze(
        _ text: String, options: Options = Options(), until deadline: ContinuousClock.Instant = BoundedRegex.deadline()
    ) throws -> Analysis {
        let candidates = try detect(in: text, customTerms: options.customTerms, until: deadline)
            .sorted { $0.range.location < $1.range.location }
        let active = options.mode == .off ? [] : candidates.filter {
            options.enabledCategories.contains($0.placeholder.category)
        }
        let matches = merge(active, in: text, placeholders: options.placeholders)
        return Analysis(mode: options.mode, matches: matches, summary: summarize(candidates, matches: matches))
    }

    /// Uses semantic replacements in each active mode so plain-text exports can use the same options as image exports.
    public static func redactPlainText(_ text: String, options: Options = Options()) throws -> String {
        guard options.mode != .off, !options.enabledCategories.isEmpty else { return text }
        return try analyze(text, options: options).slices(in: text).map { slice in
            switch slice {
            case .text(let visible): visible
            case .redacted(let match): match.replacement
            }
        }.joined()
    }

    /// Pass a localized role label as the fallback when displaying a sender.
    public static func anonymizeSender(
        role: SenderRole, name: String? = nil, anonymous: Bool, fallback: String? = nil
    ) -> String {
        let label = fallback ?? (role == .assistant ? "Persona" : "User")
        guard !anonymous, let trimmed = name?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty else { return label }
        return trimmed
    }

    private struct Candidate {
        let range: NSRange
        let placeholder: Placeholder

        func takesPriority(over other: Candidate) -> Bool {
            let priority = placeholder.category.priority
            let otherPriority = other.placeholder.category.priority
            if priority != otherPriority { return priority > otherPriority }
            return range.length > other.range.length
        }
    }

    private static func merge(
        _ candidates: [Candidate], in text: String, placeholders: [Placeholder: String]
    ) -> [ShareRedactMatch] {
        var matches: [ShareRedactMatch] = []
        var index = text.startIndex
        var offset = 0
        var next = 0

        func advance(to target: Int, roundingUp: Bool) {
            while offset < target {
                let boundary = text.index(after: index)
                let distance = text.utf16.distance(from: index, to: boundary)
                if !roundingUp && offset + distance > target { break }
                index = boundary
                offset += distance
            }
        }

        while next < candidates.count {
            var winner = candidates[next]
            next += 1
            // A pattern may start or end inside a grapheme. Mask the whole Character.
            advance(to: winner.range.location, roundingUp: false)
            let start = index
            let startOffset = offset
            advance(to: NSMaxRange(winner.range), roundingUp: true)
            // Extend the full covered interval even if its label comes from a smaller overlapping hit.
            while next < candidates.count && candidates[next].range.location < offset {
                let candidate = candidates[next]
                next += 1
                advance(to: NSMaxRange(candidate.range), roundingUp: true)
                if candidate.takesPriority(over: winner) { winner = candidate }
            }
            matches.append(ShareRedactMatch(
                category: winner.placeholder.category, range: start..<index, utf16Range: startOffset..<offset,
                replacement: placeholders[winner.placeholder] ?? winner.placeholder.text
            ))
        }
        return matches
    }

    private static func summarize(_ candidates: [Candidate], matches: [ShareRedactMatch]) -> ShareRedactSummary {
        let zeros = Dictionary(uniqueKeysWithValues: Category.allCases.map { ($0, 0) })
        var totals = zeros
        var active = zeros
        var ends: [Category: Int] = [:]
        for candidate in candidates {
            let category = candidate.placeholder.category
            let end = ends[category, default: 0]
            if candidate.range.location >= end { totals[category, default: 0] += 1 }
            ends[category] = max(end, NSMaxRange(candidate.range))
        }
        for match in matches { active[match.category, default: 0] += 1 }
        return ShareRedactSummary(totalByCategory: totals, activeByCategory: active)
    }

    private static func detect(
        in text: String, customTerms: [String], until deadline: ContinuousClock.Instant
    ) throws -> [Candidate] {
        guard !text.isEmpty else { return [] }
        let source = text as NSString
        let extent = NSRange(location: 0, length: source.length)
        var candidates: [Candidate] = []

        func matches(_ pattern: NSRegularExpression) throws -> [NSTextCheckingResult] {
            let result = BoundedRegex.matches(pattern, in: text, range: extent, until: deadline)
            guard result.finished else { throw ScanError.deadlineExceeded }
            return result.matches
        }

        func add(_ range: NSRange, as placeholder: Placeholder) {
            candidates.append(Candidate(range: range, placeholder: placeholder))
        }

        func scan(
            _ pattern: NSRegularExpression, as placeholder: Placeholder, group: Int = 0,
            accepting accept: ((String) -> Bool)? = nil
        ) throws {
            for hit in try matches(pattern) {
                let range = hit.range(at: group)
                if let accept, !accept(source.substring(with: range)) { continue }
                add(range, as: placeholder)
            }
        }

        try scan(Pattern.cookie, as: .secretValue, group: 1)
        for hit in try matches(Pattern.secretPair) {
            let values = ["double", "single", "bare"].map { hit.range(withName: $0) }
            guard let value = values.first(where: { $0.location != NSNotFound }) else { continue }
            let key = source.substring(with: hit.range(withName: "key"))
            var range = value
            if key.lowercased() == "authorization" {
                let credential = source.substring(with: value)
                if let space = credential.firstIndex(where: { $0 == " " || $0 == "\t" }),
                   ["bearer", "basic", "token"].contains(credential[..<space].lowercased()) {
                    let payload = credential[space...].drop(while: { $0 == " " || $0 == "\t" })
                    if !payload.isEmpty {
                        let length = payload.utf16.count
                        range = NSRange(location: NSMaxRange(value) - length, length: length)
                    }
                }
            }
            add(range, as: .secretValue)
        }
        try scan(Pattern.bearer, as: .secretValue, group: 1) { value in
            value.contains { "0123456789_.~+/=-".contains($0) }
                || zip(value, value.dropFirst()).contains { $0.isLowercase && $1.isUppercase }
        }
        for hit in try matches(Pattern.apiKey) {
            add(hit.range, as: hit.range(at: 1).location == NSNotFound ? .token : .openAIKey)
        }
        try scan(Pattern.jwt, as: .secretValue)
        try scan(Pattern.privateKey, as: .secretValue)

        let urls = try matches(Pattern.url)
        var userInfoEnds: Set<Int> = []
        for hit in urls {
            let url = source.substring(with: hit.range)
            let credentials = urlCredentials(in: url, schemeLength: hit.range(at: 1).length)
            if let end = credentials.userInfoEnd { userInfoEnds.insert(hit.range.location + end) }
            for value in credentials.values {
                add(NSRange(location: hit.range.location + value.location, length: value.length), as: .secretValue)
            }
        }
        var urlIndex = 0
        for hit in try matches(Pattern.opaqueToken) {
            while urlIndex < urls.count && NSMaxRange(urls[urlIndex].range) <= hit.range.location {
                urlIndex += 1
            }
            if urlIndex < urls.count && urls[urlIndex].range.location < NSMaxRange(hit.range) { continue }
            if isOpaqueToken(source.substring(with: hit.range)) { add(hit.range, as: .token) }
        }

        // The @ between a URL's user info and host is an authority delimiter.
        for hit in try matches(Pattern.email) where !userInfoEnds.contains(NSMaxRange(hit.range(at: 1))) {
            add(hit.range, as: .email)
        }
        try scan(Pattern.chinesePhone, as: .phone)
        try scan(Pattern.internationalPhone, as: .phone) { (8...15).contains($0.filter(\.isNumber).count) }
        try scan(Pattern.northAmericanPhone, as: .phone)
        try scan(Pattern.card, as: .card, accepting: isCardNumber)
        try scan(Pattern.chineseID, as: .id)
        try scan(Pattern.usSocialSecurityNumber, as: .id)

        try scan(Pattern.ipv4, as: .ip) { isIPv4Address($0[...]) }
        for hit in try matches(Pattern.ipv6) {
            let start = hit.range.location
            let end = NSMaxRange(hit.range)
            let bracketed = start > 0 && end < source.length
                && source.character(at: start - 1) == 0x5B && source.character(at: end) == 0x5D
            let address = source.substring(with: hit.range).prefix(while: { $0 != "%" })
            guard bracketed || address != "::", isIPv6Address(address) else { continue }
            add(bracketed ? NSRange(location: start - 1, length: hit.range.length + 2) : hit.range, as: .ip)
        }
        for hit in try matches(Pattern.home) {
            let last = source.character(at: NSMaxRange(hit.range) - 1)
            add(hit.range, as: last == 0x2F || last == 0x5C ? .homeDirectory : .home)
        }

        for input in customTerms {
            let term = input.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !term.isEmpty else { continue }
            let literal = NSRegularExpression.escapedPattern(for: term)
            // A zero-width lookahead also sees overlapping occurrences of the same literal.
            let pattern = try NSRegularExpression(pattern: "(?=(\(literal)))", options: .caseInsensitive)
            try scan(pattern, as: .custom, group: 1)
        }
        return candidates
    }

    private static func urlCredentials(in url: String, schemeLength: Int) -> (values: [NSRange], userInfoEnd: Int?) {
        var ranges: [NSRange] = []
        var userInfoEnd: Int?
        let scalars = url.unicodeScalars
        if schemeLength > 0 {
            let start = String.Index(utf16Offset: schemeLength, in: url)
            let authority = scalars[start...].prefix { !"/?#".unicodeScalars.contains($0) }
            if let at = authority.lastIndex(of: "@") {
                let length = url.utf16.distance(from: start, to: at)
                userInfoEnd = schemeLength + length
                if authority[..<at].contains(":") { ranges.append(NSRange(location: schemeLength, length: length)) }
            }
        }
        let head = scalars.prefix { $0 != "#" }
        guard let question = head.firstIndex(of: "?") else { return (ranges, userInfoEnd) }
        let queryStart = head.index(after: question)
        var offset = url.utf16.distance(from: url.startIndex, to: queryStart)
        for param in head[queryStart...].split(separator: "&", omittingEmptySubsequences: false) {
            let length = url.utf16.distance(from: param.startIndex, to: param.endIndex)
            defer { offset += length + 1 }
            guard let equals = param.firstIndex(of: "="),
                  let key = String(param[..<equals]).removingPercentEncoding,
                  sensitiveQueryKeys.contains(key.lowercased()) else { continue }
            let valueStart = url.utf16.distance(from: param.startIndex, to: param.index(after: equals))
            if valueStart < length {
                ranges.append(NSRange(location: offset + valueStart, length: length - valueStart))
            }
        }
        return (ranges, userInfoEnd)
    }

    private static let sensitiveQueryKeys: Set<String> = [
        "apikey", "api_key", "api-key", "token", "access_token", "access-token", "refresh_token", "refresh-token",
        "id_token", "id-token", "session_token", "session-token", "key", "secret", "client_secret", "client-secret",
        "sig", "signature", "auth", "password", "ticket",
    ]

    private static func isOpaqueToken(_ value: String) -> Bool {
        guard let digit = value.firstIndex(where: \.isNumber), value.contains(where: \.isLowercase),
              value.contains(where: \.isUppercase), value[value.index(after: digit)...].contains(where: \.isLetter)
        else { return false }
        // Mixed case and a digit inside the word leave ordinary names alone. Entropy rejects repeated fragments.
        var counts = [Int](repeating: 0, count: 128)
        for byte in value.utf8 { counts[Int(byte)] += 1 }
        let length = Double(value.utf8.count)
        let entropy = counts.reduce(0.0) { sum, count in
            guard count > 0 else { return sum }
            let frequency = Double(count) / length
            return sum - frequency * log2(frequency)
        }
        return entropy >= 3.6
    }

    private static func isCardNumber(_ value: String) -> Bool {
        let digits = value.compactMap(\.wholeNumberValue)
        guard digits.count >= 13, Set(digits).count > 1 else { return false }
        let sum = digits.reversed().enumerated().reduce(0) { sum, entry in
            let digit = entry.offset.isMultiple(of: 2) ? entry.element : entry.element * 2
            return sum + (digit > 9 ? digit - 9 : digit)
        }
        return sum.isMultiple(of: 10)
    }

    private static func isIPv4Address(_ value: Substring) -> Bool {
        value.split(separator: ".").allSatisfy { Int($0).map { $0 <= 255 } == true }
    }

    private static func isIPv6Address(_ value: Substring) -> Bool {
        // The pattern checks each group's shape. The address needs eight groups or one compression of missing groups.
        let halves = value.components(separatedBy: "::")
        guard halves.count <= 2 else { return false }
        let groups = halves.flatMap { $0.isEmpty ? [] : $0.split(separator: ":", omittingEmptySubsequences: false) }
        guard groups.allSatisfy({ !$0.isEmpty }) else { return false }
        var count = groups.count
        if let tail = groups.last, tail.contains(".") {
            guard isIPv4Address(tail) else { return false }
            count += 1
        }
        return halves.count == 2 ? count < 8 : count == 8
    }

    private enum Pattern {
        private static func regex(_ pattern: String, options: NSRegularExpression.Options = []) -> NSRegularExpression {
            try! NSRegularExpression(pattern: pattern, options: options)
        }

        // ASCII token boundaries keep detections next to CJK prose consistent with the web.
        static let cookie = regex(#"(?<![A-Za-z0-9_-])(?:set-)?cookie:[ \t]*([A-Za-z0-9_-]+=[^\r\n"'<>()\x60]*)"#,
                                  options: .caseInsensitive)
        static let secretPair = regex(
            #"(?<![A-Za-z0-9_./#&?%-])["']?(?<key>(?:[a-z][a-z0-9]*[_-])*"#
            + #"(?:api[_-]?key|(?:(?:access|refresh|id|session)[_-])?token|(?:client[_-])?secret|password|passwd|pwd|(?:set-)?cookie|authorization))"#
            + #"["']?[ \t]*[:=][ \t]*(?:"(?<double>(?:\\[^\r\n]|[^"\\\r\n])+)"|'(?<single>(?:\\[^\r\n]|[^'\\\r\n])+)'|"#
            + #"(?<bare>(?:(?:bearer|basic|token)[ \t]+)?[^\s"'\x60<>(){}\[\],;&]+))"#,
            options: .caseInsensitive
        )
        static let bearer = regex(
            #"(?<![A-Za-z0-9_])(?:bearer|basic|token)[ \t]+([a-z0-9_~+/-][a-z0-9_.~+/-]{4,}[a-z0-9_~+/-]={0,2})"#
            + #"(?![a-z0-9_+/=-]|\.[a-z0-9_.])"#, options: .caseInsensitive
        )
        static let apiKey = regex(
            #"(?<![A-Za-z0-9_-])(?:(sk-[A-Za-z0-9_-]{12,})|gh[pours]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}"#
            + #"|(?:AKIA|ASIA)[A-Z0-9]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[A-Za-z0-9_-]{35})(?![A-Za-z0-9_-])"#
        )
        static let jwt = regex(#"(?<![A-Za-z0-9_-])eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+(?![A-Za-z0-9_-])"#)
        static let privateKey = regex(#"-----BEGIN ((?:[A-Z0-9]+ )*PRIVATE KEY)-----[\s\S]*?-----END \1-----"#)
        static let url = regex(
            #"(?:(?<![a-z0-9_+.-])(?:([a-z][a-z0-9+.-]*+://)|www\.)|(?<![a-z0-9_/])/[a-z0-9_.~%-][^\s<>"'\x60()?#]*\?)"#
            + #"[^\s<>"'\x60()]+"#, options: .caseInsensitive
        )
        static let opaqueToken = regex(#"(?<![A-Za-z0-9_+/-])[A-Za-z0-9_+-]{28,}={0,2}(?![A-Za-z0-9_+/=-])"#)
        static let email = regex(
            #"(?<![a-z0-9_.+%-])([a-z0-9_+%-]+(?:\.[a-z0-9_+%-]+)*)@[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,63}(?![a-z0-9_-])"#,
            options: .caseInsensitive
        )
        static let chinesePhone = regex(
            #"(?<![A-Za-z0-9_+])(?:\+86[ -]?)?1[3-9][0-9](?:[0-9]{8}|[ -][0-9]{4}[ -][0-9]{4})(?![A-Za-z0-9_]|[.-][0-9])"#
        )
        static let internationalPhone = regex(
            #"(?<![A-Za-z0-9_])\+[1-9](?:[0-9]{7,14}|[0-9]{0,2}[ -]?(?:\([0-9]{1,4}\)|[0-9]{1,4})"#
            + #"(?:[ -][0-9]{2,4}){1,3})(?![A-Za-z0-9_]|[.-][0-9])"#
        )
        static let northAmericanPhone = regex(
            #"(?<![A-Za-z0-9_+-])(?:\([2-9][0-9]{2}\)[ -]?|[2-9][0-9]{2}[ -])[2-9][0-9]{2}[ -][0-9]{4}(?![A-Za-z0-9_]|[.-][0-9])"#
        )
        static let card = regex(
            #"(?<![A-Za-z0-9_-])[2-6](?:[0-9]{12,18}|[0-9]{3}[ -][0-9]{6}[ -][0-9]{5}"#
            + #"|[0-9]{3}(?:[ -][0-9]{4}){2,3}(?:[ -][0-9]{1,3})?)(?![A-Za-z0-9_-])"#
        )
        static let chineseID = regex(
            #"(?<![a-z0-9_])[1-9][0-9]{5}(?:19|20)[0-9]{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9x](?![a-z0-9_])"#,
            options: .caseInsensitive
        )
        static let usSocialSecurityNumber = regex(
            #"(?<![A-Za-z0-9_-])(?!000|666|9[0-9]{2})[0-9]{3}-(?!00)[0-9]{2}-(?!0000)[0-9]{4}(?![A-Za-z0-9_-])"#
        )
        static let ipv4 = regex(#"(?<![A-Za-z0-9_.])(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?![A-Za-z0-9_]|\.[A-Za-z0-9_.])"#)
        static let ipv6 = regex(
            #"(?<![a-z0-9_:.])(?:[0-9a-f]{0,4}:){2,8}(?:[0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9a-f]{0,4})"#
            + #"(?:%[a-z0-9_-]+)?(?![a-z0-9_:]|\.[a-z0-9_.])"#, options: .caseInsensitive
        )
        static let home = regex(
            #"(?<![a-z0-9_/.-])(?:/(?:Users|(?:data00/)?home)/[^/\s\\"'\x60<>()\[\],;:?#&]+/?"#
            + #"|[a-z]:\\Users\\(?:[^\\/\r\n"'\x60<>()\[\],;:]+(?:\\|(?=["'\x60]))|[^\\/\s"'\x60<>()\[\],;:]+))"#,
            options: .caseInsensitive
        )
    }
}
