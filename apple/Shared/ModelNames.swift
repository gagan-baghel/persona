import Foundation

/// A model id the way people read it (#26534), as `web/src/lib/model-display.ts` and `server/internal/modelname` write it;
/// all clients are pinned by `spec/fixtures/model-names/names.json`. "claude-opus-5-5" is "Opus 5.5",
/// "seed-ultrafast[1m]" is "Seed Ultrafast", "openai/gpt-5.5" is "GPT-5.5"; where a model runs and its context window
/// are not part of its name, and a name with capitals of its own ("GLM-4.6") is kept as written.
/// Display only: requests always carry the raw id.
nonisolated enum ModelNames {
    /// `id` as people read it; "" for an empty id or a placeholder such as "<synthetic>". A name a confirmation or a list
    /// gave instead of an id ("`Opus 5.5`", "seed Lite") is read the same way, without its wrapping (`cleanRef`).
    static func displayName(_ id: String?) -> String {
        let s = cleanRef(id)
        if s.isEmpty || placeholder(s) { return "" }
        let base = core(s)
        if base.isEmpty {
            let t = s.trimmingCharacters(in: slashSet)
            return !t.isEmpty && t != s ? displayName(t) : ""
        }
        if let named = claude(base) ?? gpt(base) { return named }
        // A name, not an id (ids have no spaces): its lower-case words as a name's ("seed Lite" → "Seed Lite").
        if base.contains(where: \.isWhitespace) {
            return base.split(whereSeparator: \.isWhitespace).map { sub in
                let w = String(sub)
                return isLowerWord(w) ? word(w) : w
            }.joined(separator: " ")
        }
        if base.lowercased() != base { return base }
        return base.split(whereSeparator: { "-_:".contains($0) }).map { word(String($0)) }.joined(separator: " ")
    }

    /// The context window a trailing size marker names, in capitals ("[1m]" → "1M", "(1M context)" → "1M"); "" when none.
    static func contextSize(_ id: String?) -> String { cutWindow(cleanRef(id)).size }

    /// A model as a confirmation or a list wrote it, without terminal styling, Markdown marks or quotes around it, or
    /// what Claude Code says after it ("`Opus 5.5` and saved as your default for new sessions").
    static func cleanRef(_ id: String?) -> String {
        var s = withoutANSI(id ?? "")
        let lower = s.lowercased()
        if let saved = lower.range(of: " and saved as "), saved.lowerBound > lower.startIndex {
            s = String(s.prefix(lower.distance(from: lower.startIndex, to: saved.lowerBound)))
        }
        while true {
            let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
                .trimmingCharacters(in: wrapMarks)
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if t == s { return s }
            s = t
        }
    }

    /// Whether `answered` (what the transcript or gateway reports wrote a reply) is the model `picked`: the same model
    /// once where it runs, its window and its snapshot date are left out, in any case and with any separators ("seed Lite"
    /// for "seed-lite"), by id or by the name an id reads as ("Opus 5.5" for "claude-opus-5-5"), a Claude tier alias and
    /// that tier's model, or a gateway's longer spelling of the same model. `false` when either names no model.
    static func same(_ picked: String?, _ answered: String?) -> Bool {
        let p = key(picked)
        let a = key(answered)
        guard !p.isEmpty, !a.isEmpty else { return false }
        let n = named(picked)
        return p == a || tierOf(p, a) || tierOf(a, p) || (!n.isEmpty && n == named(answered)) || longer(p, a) || longer(a, p)
    }

    /// A name a list gives, without a trailing context-window qualifier ("Opus 5.5 (1M context)", "Opus [1m]"), and
    /// the size it named ("1M"; "" when none). Another qualifier ("Default (recommended)") stays.
    static func withoutContextQualifier(_ name: String) -> (name: String, size: String) {
        guard let m = captureGroups(name, regex: qualifierRegex),
              let head = m[1]?.trimmingCharacters(in: .whitespaces), !head.isEmpty,
              let inner = m[2]?.trimmingCharacters(in: .whitespaces),
              let size = captureGroups(inner, regex: sizeRegex),
              let digits = size[1], let unit = size[2] else { return (name, "") }
        return (head, digits + unit.uppercased())
    }

    /// Whether a model id names the Gemini orchestrator (matching `web/src/lib/orchestrator-model-id.ts`).
    static func isOrchestrator(_ id: String?) -> Bool {
        let s = cleanRef(id)
        guard !s.isEmpty else { return false }
        return matches(s, regex: orchestratorRegex)
    }

    /// Splits a concrete Antigravity effort-variant model ID (preserving any trailing `[1m]` window marker) into its base,
    /// effort suffix, and window marker. Returns nil for non-variant and Orchestrator IDs.
    static func splitAgyEffortVariant(_ id: String?) -> (base: String, effort: String, window: String)? {
        guard let trimmed = id?.trimmingCharacters(in: .whitespacesAndNewlines),
              !trimmed.isEmpty, !isOrchestrator(trimmed) else { return nil }
        let window: String
        let coreStr: String
        if let range = trimmed.range(of: "[1m]", options: [.caseInsensitive, .backwards]), range.upperBound == trimmed.endIndex {
            window = String(trimmed[range])
            coreStr = String(trimmed[..<range.lowerBound])
        } else {
            window = ""
            coreStr = trimmed
        }
        guard let dash = coreStr.lastIndex(of: "-"), dash > coreStr.startIndex else { return nil }
        let effort = coreStr[coreStr.index(after: dash)...].lowercased()
        guard agyEffortLevels.contains(effort) else { return nil }
        return (String(coreStr[..<dash]), effort, window)
    }

    /// Resolves an effort-suffixed Antigravity model ID (e.g. `gemini-4-neon-medium`) plus an explicit effort level
    /// (`xhigh`) to the concrete sibling variant ID (`gemini-4-neon-xhigh`), preserving any `[1m]` window marker.
    static func resolveAgyEffortVariant(_ model: String?, effort: String?) -> String? {
        guard let eff = effort?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !eff.isEmpty, agyEffortLevels.contains(eff),
              let parts = splitAgyEffortVariant(model) else { return nil }
        return "\(parts.base)-\(eff)\(parts.window)"
    }

    /// Effective requested model for reply-model mismatch detection (matching `web/src/lib/model-change.ts`
    /// `effectiveRequestedModel`): folds a persisted `model_pick.effort` into a legacy misaligned Antigravity variant
    /// pick or a canonical folded base pick when the session answers with a suffixed variant of that base. Never reads
    /// `session.effort` on its own, so genuine downgrades from `xhigh` to `medium` still warn.
    static func effectiveRequestedModel(
        agent: String?,
        launcher: String?,
        model: String?,
        requestedModel: String?,
        modelPick: ModelPick?
    ) -> String? {
        guard let requested = requestedModel, !requested.isEmpty else { return requestedModel }
        guard let pick = modelPick,
              let pickModel = pick.model, !pickModel.isEmpty,
              let effort = pick.effort?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              !effort.isEmpty, agyEffortLevels.contains(effort),
              same(requested, pickModel) else { return requested }
        let isAgy = agent == "agy" || launcher == "agy" || pick.runtime == "agy" || pick.launcher == "agy"
        if isAgy, let resolved = resolveAgyEffortVariant(requested, effort: effort) {
            return resolved
        }
        if let actualParts = splitAgyEffortVariant(model), same(requested, actualParts.base) {
            let trimmed = requested.trimmingCharacters(in: .whitespacesAndNewlines)
            let window: String
            if let range = trimmed.range(of: "[1m]", options: [.caseInsensitive, .backwards]), range.upperBound == trimmed.endIndex {
                window = String(trimmed[range])
            } else {
                window = ""
            }
            return "\(actualParts.base)-\(effort)\(window)"
        }
        return requested
    }

    /// Convenience overload reading directly from a `Session`.
    static func effectiveRequestedModel(session: Session?) -> String? {
        guard let session else { return nil }
        return effectiveRequestedModel(
            agent: session.agent,
            launcher: session.launcher,
            model: session.model,
            requestedModel: session.requestedModel,
            modelPick: session.modelPick
        )
    }

    // MARK: Internal helpers

    private static let tiers: Set<String> = ["opus", "sonnet", "haiku", "fable"]
    private static let agyEffortLevels: Set<String> = ["low", "medium", "high", "xhigh", "max"]
    private static let brands = ["deepseek": "DeepSeek", "minimax": "MiniMax", "openai": "OpenAI"]
    private static let slashSet = CharacterSet(charactersIn: "/")
    private static let wrapMarks = CharacterSet(charactersIn: "`*\"'")

    // Compiled once (P4: never compile NSRegularExpression per call).
    private static let qualifierRegex = try! NSRegularExpression(pattern: "^(.*?)\\s*[(（\\[]([^()（）\\[\\]]*)[)）\\]]\\s*$") // i18n-ignore
    private static let sizeRegex = try! NSRegularExpression(pattern: "^(\\d+(?:\\.\\d+)?)\\s*([km])(?:\\s*(?:context|ctx|tokens?|上下文|コンテキスト))?$", options: [.caseInsensitive]) // i18n-ignore
    private static let orchestratorRegex = try! NSRegularExpression(pattern: "^gemini-(?:pro-)?orchestrator(?:-[a-z0-9-]+)?$", options: [.caseInsensitive])

    private static func key(_ id: String?) -> String {
        let s = cleanRef(id)
        if s.isEmpty || placeholder(s) { return "" }
        return joined(core(s).lowercased(), includeHyphen: false)
    }

    private static func named(_ id: String?) -> String {
        joined(displayName(id).lowercased(), includeHyphen: true)
    }

    private static func joined(_ s: String, includeHyphen: Bool) -> String {
        s.split(whereSeparator: { ch in
            ch.isWhitespace || ch == "_" || (includeHyphen && ch == "-")
        }).joined(separator: "-")
    }

    private static func core(_ id: String) -> String {
        var s = cutWindow(id).name
        if let slash = s.lastIndex(of: "/") { s = String(s[s.index(after: slash)...]) }
        if s.hasPrefix("~") { s.removeFirst() }
        let lower = s.lowercased()
        if let r = lower.range(of: "anthropic.") {
            let at = lower.distance(from: lower.startIndex, to: r.lowerBound)
            if at == 0 {
                s = String(s.dropFirst("anthropic.".count))
            } else if at > 1, at <= 9 {
                let chars = Array(s)
                if chars[at - 1] == ".", isASCIIAlpha(chars[0..<(at - 1)]) {
                    s = String(s.dropFirst(at + "anthropic.".count))
                }
            }
        }
        if let vertex = s.lastIndex(of: "@"), vertex > s.startIndex { s = String(s[..<vertex]) }
        s = cutBedrockVersion(s)
        return cutDate(s)
    }

    private static func cutWindow(_ s: String) -> (name: String, size: String) {
        if let qualifier = cutContextQualifier(s) { return qualifier }
        guard s.hasSuffix("]"), let open = s.lastIndex(of: "["), open > s.startIndex else { return (s, "") }
        let inner = s[s.index(after: open)..<s.index(before: s.endIndex)].lowercased()
        guard inner.count >= 2, let unit = inner.last, unit == "k" || unit == "m" else { return (s, "") }
        let num = String(inner.dropLast())
        guard isNumber(num) else { return (s, "") }
        let base = s[..<open].trimmingCharacters(in: .whitespaces)
        guard !base.isEmpty else { return (s, "") }
        return (base, num + unit.uppercased())
    }

    private static func cutContextQualifier(_ s: String) -> (name: String, size: String)? {
        guard s.hasSuffix(")") else { return nil }
        let withoutClose = s[..<s.index(before: s.endIndex)]
        guard let open = withoutClose.lastIndex(of: "("), open > withoutClose.startIndex else { return nil }
        let inner = withoutClose[withoutClose.index(after: open)...].trimmingCharacters(in: .whitespaces).lowercased()
        guard inner.hasSuffix(" context") else { return nil }
        let size = inner.dropLast(" context".count).trimmingCharacters(in: .whitespaces)
        guard size.count >= 2, let unit = size.last, unit == "k" || unit == "m" else { return nil }
        let num = String(size.dropLast())
        guard isNumber(num) else { return nil }
        let base = withoutClose[..<open].trimmingCharacters(in: .whitespaces)
        guard !base.isEmpty else { return nil }
        return (base, num + unit.uppercased())
    }

    private static func cutBedrockVersion(_ s: String) -> String {
        guard let colon = s.lastIndex(of: ":") else { return s }
        let afterColon = s[s.index(after: colon)...]
        guard isASCIIDigits(afterColon) else { return s }
        let beforeColon = s[..<colon]
        guard let vRange = beforeColon.range(of: "-v", options: .backwards) else { return s }
        let between = beforeColon[vRange.upperBound...]
        guard isASCIIDigits(between) else { return s }
        return String(s[..<vRange.lowerBound])
    }

    private static func cutDate(_ s: String) -> String {
        if let lastDash = s.lastIndex(of: "-"), lastDash > s.startIndex {
            let tail = s[s.index(after: lastDash)...]
            if tail.count <= 2, isASCIIDigits(tail) {
                let prefix = s[..<lastDash]
                if let prevDash = prefix.lastIndex(of: "-"), prevDash > prefix.startIndex {
                    let datePart = prefix[prefix.index(after: prevDash)...]
                    if datePart.count == 8, isASCIIDigits(datePart) {
                        return String(prefix[..<prevDash])
                    }
                }
            }
            if tail.count == 8, isASCIIDigits(tail) {
                return String(s[..<lastDash])
            }
        }
        return s
    }

    private static func withoutANSI(_ s: String) -> String {
        guard s.contains("\u{1b}[") else { return s }
        let bytes = Array(s.utf8)
        var out: [UInt8] = []
        out.reserveCapacity(bytes.count)
        var i = 0
        while i < bytes.count {
            if bytes[i] == 0x1b, i + 1 < bytes.count, bytes[i + 1] == UInt8(ascii: "[") {
                var j = i + 2
                while j < bytes.count, (bytes[j] >= UInt8(ascii: "0") && bytes[j] <= UInt8(ascii: "9")) || bytes[j] == UInt8(ascii: ";") {
                    j += 1
                }
                if j < bytes.count, bytes[j] >= UInt8(ascii: "@"), bytes[j] <= UInt8(ascii: "~") {
                    i = j + 1
                    continue
                }
            }
            out.append(bytes[i])
            i += 1
        }
        return String(decoding: out, as: UTF8.self)
    }

    private static func cap(_ s: String) -> String { s.isEmpty ? s : s.prefix(1).uppercased() + s.dropFirst() }

    private static func claude(_ s: String) -> String? {
        let l = s.lowercased()
        if tiers.contains(l) { return cap(l) }
        guard l.hasPrefix("claude-") else { return nil }
        let parts = l.dropFirst("claude-".count).split(separator: "-", omittingEmptySubsequences: false).map(String.init)
        let isVersionParts: (ArraySlice<String>) -> Bool = { xs in
            xs.allSatisfy { !$0.isEmpty && $0.count <= 2 && isASCIIDigits($0) }
        }
        if let first = parts.first, tiers.contains(first), isVersionParts(parts.dropFirst()) {
            return [cap(first), parts.dropFirst().joined(separator: ".")].filter { !$0.isEmpty }.joined(separator: " ")
        }
        if parts.count > 1, let last = parts.last, tiers.contains(last), isVersionParts(parts.dropLast()) {
            return "\(cap(last)) \(parts.dropLast().joined(separator: "."))"
        }
        return nil
    }

    private static func gpt(_ s: String) -> String? {
        let l = s.lowercased()
        guard l.hasPrefix("gpt-") else { return nil }
        let parts = l.dropFirst(4).split(separator: "-", omittingEmptySubsequences: false).map(String.init)
        guard !parts.isEmpty, !parts.contains(where: \.isEmpty) else { return nil }
        return "GPT-" + parts.enumerated().map { $0.offset == 0 ? $0.element : cap($0.element) }.joined(separator: " ")
    }

    private static func word(_ w: String) -> String {
        if let brand = brands[w] { return brand }
        if isVersionToken(w) || isOSeries(w) { return w }
        if w.count <= 4, isASCIILowerLetters(w), !w.contains(where: { "aeiouy".contains($0) }) { return w.uppercased() }
        if isSizeToken(w) { return w.uppercased() }
        return cap(w)
    }

    private static func tierOf(_ tier: String, _ model: String) -> Bool {
        tiers.contains(tier) && (claude(model)?.lowercased().hasPrefix(tier) ?? false)
    }

    private static func longer(_ long: String, _ short: String) -> Bool {
        short.contains("-") && long.hasSuffix("-" + short)
    }

    private static func placeholder(_ s: String) -> Bool { s.hasPrefix("<") && s.hasSuffix(">") }

    private static func isASCIIDigits<S: StringProtocol>(_ s: S) -> Bool {
        !s.isEmpty && s.utf8.allSatisfy { $0 >= UInt8(ascii: "0") && $0 <= UInt8(ascii: "9") }
    }

    private static func isASCIILowerLetters(_ s: String) -> Bool {
        !s.isEmpty && s.utf8.allSatisfy { $0 >= UInt8(ascii: "a") && $0 <= UInt8(ascii: "z") }
    }

    private static func isASCIIAlpha(_ chars: ArraySlice<Character>) -> Bool {
        !chars.isEmpty && chars.allSatisfy { ch in
            guard let ascii = ch.asciiValue else { return false }
            return (ascii >= UInt8(ascii: "a") && ascii <= UInt8(ascii: "z"))
                || (ascii >= UInt8(ascii: "A") && ascii <= UInt8(ascii: "Z"))
        }
    }

    private static func isLowerWord(_ s: String) -> Bool {
        !s.isEmpty && s.utf8.allSatisfy { b in
            (b >= UInt8(ascii: "a") && b <= UInt8(ascii: "z"))
                || (b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9"))
                || b == UInt8(ascii: ".")
        }
    }

    private static func isVersionToken(_ s: String) -> Bool {
        guard let first = s.utf8.first, first >= UInt8(ascii: "0"), first <= UInt8(ascii: "9") else { return false }
        return s.utf8.allSatisfy { ($0 >= UInt8(ascii: "0") && $0 <= UInt8(ascii: "9")) || $0 == UInt8(ascii: ".") }
    }

    private static func isOSeries(_ s: String) -> Bool {
        s.count >= 2 && s.hasPrefix("o") && isASCIIDigits(s.dropFirst())
    }

    private static func isSizeToken(_ s: String) -> Bool {
        guard s.count >= 2, let last = s.last, "bkm".contains(last) else { return false }
        return isASCIIDigits(s.dropLast())
    }

    private static func isNumber(_ s: String) -> Bool {
        guard !s.isEmpty else { return false }
        let bytes = Array(s.utf8)
        var dot = false
        for (i, b) in bytes.enumerated() {
            if b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9") { continue }
            if b == UInt8(ascii: "."), !dot, i > 0, i < bytes.count - 1 { dot = true; continue }
            return false
        }
        return true
    }

    private static func matches(_ s: String, regex: NSRegularExpression) -> Bool {
        regex.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
    }

    private static func captureGroups(_ s: String, regex: NSRegularExpression) -> [String?]? {
        guard let m = regex.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) else { return nil }
        return (0..<m.numberOfRanges).map { i in Range(m.range(at: i), in: s).map { String(s[$0]) } }
    }
}
