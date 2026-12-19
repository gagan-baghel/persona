import Foundation

/// The message a pending question card is about, in its chat's loaded items (#9392): the card's View in Chat goes there.
///
/// The card's call is the tool call that asked it: by its tool use id where the card has one (an Agent's
/// AskUserQuestion), else the newest `ask_user` call asking the card's first question (the assistant's own cards carry
/// no tool use id). The message is the agent's last words before that call in the same turn, or, where it wrote none,
/// the message that started the turn. No call found (an older page, a card raised without one): nil, and the card has no
/// View in Chat.
nonisolated enum CardSource {
    static func item(for ix: Interaction, in items: [Item]) -> String? {
        if ix.isConversationReplyFallback { return proseMessage(for: ix, in: items) }
        guard ix.kind == .question, let call = callIndex(ix, items) else { return nil }
        return message(before: call, in: items)
    }

    /// The message a task's card is about, for its View in Chat from the assistant's pager into its Agent's chat (#12625):
    /// the call that asked it by its tool use id, whatever its kind (a question, a tool approval); a card without one (a
    /// question read off a terminal) goes to the chat's newest question call. Nil: no call in the loaded items, and the
    /// chat opens at its newest message.
    static func source(for ix: Interaction, in items: [Item]) -> String? {
        if ix.isConversationReplyFallback { return proseMessage(for: ix, in: items) }
        let floor = max(items.count - lookBack, 0)
        let call: Int?
        if let id = ix.toolUseID, !id.isEmpty {
            call = items[floor...].lastIndex { $0.kind == .toolUse && $0.toolUseID == id }
        } else {
            call = items[floor...].lastIndex(where: isQuestionCall)
        }
        return call.flatMap { message(before: $0, in: items) }
    }

    /// The assistant message that raised a prose-only fallback card: matches a normalized snippet of the card's
    /// question body in recent assistant replies, falling back to the newest non-empty assistant text item.
    private static func proseMessage(for ix: Interaction, in items: [Item]) -> String? {
        guard !items.isEmpty else { return nil }
        let floor = max(items.count - lookBack, 0)
        let excerpt = proseExcerpt(from: ix.questions?.first?.question)
        var fallback: String?
        for it in items[floor...].reversed() {
            guard it.role == "assistant", it.kind == .text, let text = it.text,
                  !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { continue }
            if fallback == nil { fallback = it.id }
            if !excerpt.isEmpty, normalizeProse(text).contains(excerpt) { return it.id }
        }
        return fallback
    }

    private static func proseExcerpt(from question: String?) -> String {
        guard let question else { return "" }
        let lines = question.split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        guard !lines.isEmpty else { return "" }
        let body: String
        if lines.count > 1, lines[0].hasSuffix(":") || lines[0].hasSuffix("：") { // i18n-ignore: matching CJK punctuation
            body = lines[1]
        } else {
            body = lines[0]
        }
        let cleaned = stripListPrefix(body)
        return String(normalizeProse(cleaned).prefix(40))
    }

    private static func stripListPrefix(_ line: String) -> String {
        for prefix in ["- ", "* ", "+ "] where line.hasPrefix(prefix) {
            return String(line.dropFirst(prefix.count)).trimmingCharacters(in: .whitespaces)
        }
        var idx = line.startIndex
        while idx < line.endIndex, line[idx].isASCII, line[idx].isNumber {
            idx = line.index(after: idx)
        }
        if idx > line.startIndex, idx < line.endIndex {
            let rest = line[idx...]
            for marker in [". ", ") ", "、"] where rest.hasPrefix(marker) { // i18n-ignore: matching CJK punctuation
                return String(rest.dropFirst(marker.count)).trimmingCharacters(in: .whitespaces)
            }
        }
        return line
    }

    private static func normalizeProse(_ text: String) -> String {
        text.replacingOccurrences(of: "**", with: "")
            .replacingOccurrences(of: "__", with: "")
            .split(whereSeparator: \.isWhitespace)
            .joined(separator: " ")
    }

    /// A tool call that asks the owner a question: Claude Code's AskUserQuestion, Persona's `ask_user`, Codex's
    /// `request_user_input`.
    private static func isQuestionCall(_ use: Item) -> Bool {
        guard use.kind == .toolUse, let name = use.toolName else { return false }
        return name == "AskUserQuestion" || name == "request_user_input" ||
            Supervision.tool(name, input: use.toolInput) == "ask_user"
    }

    /// The agent's last words before the call at `call` in its turn, or the message that started the turn.
    private static func message(before call: Int, in items: [Item]) -> String? {
        var i = call - 1
        while i >= 0 {
            let it = items[i]
            if it.role == "user", it.kind == .text, it.toolUseID == nil { return it.id }
            if it.role == "assistant", it.kind == .text, !(it.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return it.id
            }
            i -= 1
        }
        return nil
    }

    /// How far back from the newest item a card's call is looked for: a card asks about the latest turns.
    static let lookBack = 400

    private static func callIndex(_ ix: Interaction, _ items: [Item]) -> Int? {
        let floor = max(items.count - lookBack, 0)
        if let id = ix.toolUseID, !id.isEmpty {
            return items[floor...].lastIndex { $0.kind == .toolUse && $0.toolUseID == id }
        }
        guard let first = ix.questions?.first?.question, !first.isEmpty else { return nil }
        return items[floor...].lastIndex { it in
            guard it.kind == .toolUse, let call = Supervision.call(it.toolName, input: it.toolInput), call.name == "ask_user",
                  case .array(let qs)? = call.input?["questions"], let q = qs.first?["question"]?.string else { return false }
            return q == first
        }
    }
}

/// What the chat looks for the cards' messages again on (#9392): another card, or the loaded chat grown or changed at its end.
nonisolated struct CardSourceInputs: Equatable {
    var cards: [String]
    var count: Int
    var last: String?
}
