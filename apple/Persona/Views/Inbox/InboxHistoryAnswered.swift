#if os(iOS)
import Foundation
import PersonaWire

/// A card answered, for the Inbox History list (#23025, as the web's `notifications-timeline.ts` builds it): what it
/// asked, how it ended and where it was answered. Only cards that ended: one still waiting is Needs you's.
nonisolated struct InboxHistoryAnswer: Identifiable, Equatable, Sendable {
    /// How it ended: the status word its line starts with.
    enum Outcome: Equatable, Sendable {
        case answered, answeredByAssistant, allowed, declined, resolved, expired, cancelled, dismissed
    }

    /// One question and its answer, for the details (several questions: each, in the questions' order).
    struct Pair: Equatable, Sendable {
        /// The question, after its header when it has one ("Library · Which library?").
        var question: String
        var answer: String
    }

    /// Where it was answered, when the hub recorded something worth saying (a named device, an extension, a channel).
    enum Via: Equatable, Sendable {
        case device(String)
        case extensionNamed(String)
        case channel(String)
        case lark
    }

    var interactionID: String
    var date: Date?
    var title: String
    var summary: String?
    var isQuestion: Bool
    var outcome: Outcome
    /// The answer given, after the status word ("Benchmark: Hand it over · Merge train: Not now" for several questions).
    var answer: String?
    /// Each question with its answer, for the details; empty for a permission.
    var pairs: [Pair] = []
    /// A permission's call as it was made (the tool's name over its input), for the details' Original.
    var raw: String?
    var via: Via?
    var destination: AssistantNotificationDestination?
    /// Its session's title as the hub recorded it, for the details' From when the app has no better name.
    var sessionTitle: String?

    var id: String { "ix:\(interactionID)" }
}

/// A to-do decision already made (#23025): a to-do whose supervisor asked the owner (`needs_user`) and that has moved
/// on since. One still waiting is Needs you's.
nonisolated struct InboxHistoryDecision: Identifiable, Equatable, Sendable {
    enum Outcome: Equatable, Sendable { case accepted, rework, done, cancelled, dismissed, ongoing, resolved }

    var todoID: String
    var date: Date?
    var title: String
    var summary: String?
    var outcome: Outcome

    var id: String { "todo:\(todoID)" }
}

nonisolated enum InboxHistoryAnswered {
    /// The answered cards among `records`, newest first as given: a card still pending (by its status or because it
    /// is among `pending`) is left out, and so is a second row of the same card.
    static func answers(_ records: [InteractionRecord], pending: Set<String>) -> [InboxHistoryAnswer] {
        var seen: Set<String> = []
        var out: [InboxHistoryAnswer] = []
        for record in records {
            let ix = record.interaction
            let status = record.status.lowercased()
            guard !ix.id.isEmpty, status != "pending", !pending.contains(ix.id), seen.insert(ix.id).inserted else { continue }
            let (title, summary) = Self.text(ix)
            let (outcome, answer) = Self.outcome(record)
            out.append(InboxHistoryAnswer(
                interactionID: ix.id,
                date: record.resolvedAt ?? ix.createdAt,
                title: title,
                summary: summary,
                isQuestion: ix.kind == .question,
                outcome: outcome,
                answer: answer,
                pairs: pairs(ix, record.resolution),
                raw: raw(ix),
                via: via(record.answeredVia),
                destination: destination(ix),
                sessionTitle: ix.sessionTitle?.trimmingCharacters(in: .whitespacesAndNewlines)
            ))
        }
        return out
    }

    /// What a card asked. A card of several questions is titled by all of them, listed ("Benchmark, Merge train and
    /// Tests"), with no summary: each answer names its question (#23282). One question: its header over its text.
    static func text(_ ix: Interaction) -> (title: String, summary: String?) {
        let questions = ix.questions ?? []
        if questions.count > 1 {
            let names = questions.map { name($0) }.filter { !$0.isEmpty }
            return (names.formatted(.list(type: .and)), nil)
        }
        if let q = questions.first {
            let question = q.question.trimmingCharacters(in: .whitespacesAndNewlines)
            let header = name(q)
            return (header, question.isEmpty || question == header ? nil : question)
        }
        // A permission: words written for the card win (the hub's sentence, #20160); else the shared table's, in the
        // owner's words (#23884: Persona's own actions by what they do, anything else "Allow the Agent to run …");
        // else what it acts on (a path, an address), and the tool's name last.
        if let summary = ix.summary?.trimmingCharacters(in: .whitespacesAndNewlines), !summary.isEmpty {
            return (summary, nil)
        }
        if let title = PermissionTitle.text(toolName: ix.toolName, command: ix.toolInput?.object?["command"]?.string) {
            return (title, nil)
        }
        if let target = ix.permissionTarget?.trimmingCharacters(in: .whitespacesAndNewlines), !target.isEmpty {
            return (target, nil)
        }
        return (ix.askLine(includeToolName: false) ?? ix.toolName ?? "", nil)
    }

    /// A question's name: its header, else its text.
    private static func name(_ q: Question) -> String {
        let header = q.header?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return header.isEmpty ? q.question.trimmingCharacters(in: .whitespacesAndNewlines) : header
    }

    /// How a card ended and, when it was answered, the answer (as the web's `interactionOutcome`).
    static func outcome(_ record: InteractionRecord) -> (InboxHistoryAnswer.Outcome, String?) {
        let status = record.status.lowercased()
        if status == "expired" { return (.expired, nil) }
        if status == "cancelled" || status == "canceled" { return (.cancelled, nil) }
        let r = record.resolution
        if r?.dismiss == true {
            let reason = r?.reason?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return (.dismissed, reason.isEmpty ? nil : reason)
        }
        if let answer = answer(record.interaction, r) {
            return (r?.answeredBy == AssistantAnswer.assistant ? .answeredByAssistant : .answered, answer)
        }
        if let allow = r?.allow, r?.answeredBy == nil { return (allow ? .allowed : .declined, nil) }
        return (.resolved, nil)
    }

    /// The answer in words: the option picked; else the answers, each after its question's name in the questions'
    /// order when there are several (an answer whose question is gone comes last); else the reason given.
    static func answer(_ ix: Interaction, _ r: Resolution?) -> String? {
        guard let r else { return nil }
        if let receipt = ix.heldMessage?.receipt(r) { return receipt } // a held message: Delivered / Not delivered (#25971)
        if let option = r.option?.trimmingCharacters(in: .whitespacesAndNewlines), !option.isEmpty { return option }
        let answers = (r.answers ?? [:]).filter { !$0.value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        if !answers.isEmpty {
            let questions = ix.questions ?? []
            if questions.count > 1 {
                var left = answers
                var parts: [String] = []
                for q in questions {
                    let header = q.header?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                    guard let key = [q.question, header].first(where: { !$0.isEmpty && left[$0] != nil }),
                          let value = left.removeValue(forKey: key) else { continue }
                    parts.append(String(localized: "\(name(q)): \(value.trimmingCharacters(in: .whitespacesAndNewlines)) [History]"))
                }
                parts += left.keys.sorted().compactMap { left[$0]?.trimmingCharacters(in: .whitespacesAndNewlines) }
                return parts.joined(separator: " · ")
            }
            return answers.keys.sorted().compactMap { answers[$0]?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .joined(separator: ", ")
        }
        if let reason = r.reason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty { return reason }
        return nil
    }

    /// Each question and its answer, in the questions' order (matched by the question's text, else its header); an
    /// answer whose question is gone comes last, under the words it was keyed by. A single option or reason for a
    /// question card pairs with its one question.
    static func pairs(_ ix: Interaction, _ r: Resolution?) -> [InboxHistoryAnswer.Pair] {
        guard let r, ix.kind == .question else { return [] }
        let questions = ix.questions ?? []
        func label(_ q: Question) -> String {
            let header = q.header?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let text = q.question.trimmingCharacters(in: .whitespacesAndNewlines)
            return header.isEmpty || header == text ? text : "\(header) · \(text)"
        }
        var left = (r.answers ?? [:]).compactMapValues { v -> String? in
            let t = v.trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : t
        }
        if left.isEmpty, let one = answer(ix, r), let q = questions.first, questions.count == 1 {
            return [.init(question: label(q), answer: one)]
        }
        var out: [InboxHistoryAnswer.Pair] = []
        for q in questions {
            let header = q.header?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard let key = [q.question, header].first(where: { !$0.isEmpty && left[$0] != nil }),
                  let value = left.removeValue(forKey: key) else { continue }
            out.append(.init(question: label(q), answer: value))
        }
        out += left.keys.sorted().compactMap { k in left[k].map { .init(question: k, answer: $0) } }
        return out
    }

    /// A permission's call as made: the tool's name, then its input as compact JSON (sorted keys).
    static func raw(_ ix: Interaction) -> String? {
        guard ix.kind == .permission else { return nil }
        let tool = ix.toolName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        var input: String?
        if let value = ix.toolInput {
            let enc = JSONEncoder()
            enc.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
            input = (try? enc.encode(value)).map { String(decoding: $0, as: UTF8.self) }
        }
        let parts = [tool.isEmpty ? nil : tool, input].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: "\n")
    }

    /// Where it was answered, only when that says something: a named device, an extension, a channel. A device with
    /// no name and the hub token say nothing worth a line, so they draw none.
    static func via(_ v: InteractionAnsweredVia?) -> InboxHistoryAnswer.Via? {
        guard let v else { return nil }
        func clean(_ s: String?) -> String? {
            let t = s?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return t.isEmpty ? nil : t
        }
        switch v.kind {
        case "device": return clean(v.device).map { .device($0) }
        case "extension": return clean(v.extensionName).map { .extensionNamed($0) }
        case "channel":
            guard let channel = clean(v.channel) else { return nil }
            return channel == "lark" || channel == "feishu" ? .lark : .channel(channel)
        default: return nil
        }
    }

    /// Its conversation: the Persona one opens as Persona's, an Agent's on its page (`InboxHistoryRow.open`).
    private static func destination(_ ix: Interaction) -> AssistantNotificationDestination? {
        guard !ix.machineID.isEmpty, !ix.sessionID.isEmpty else { return nil }
        return .conversation(machineID: ix.machineID, sessionID: ix.sessionID)
    }

    /// The to-do decisions already made, as the web's History lists them: a to-do whose supervisor asked the owner
    /// (a `needs_user` review, or a decision the owner put away) and that has moved on (done, cancelled, put away, or a
    /// review since). One that still waits for the owner is Needs you's and is left out.
    static func decisions(_ todos: [TodoItem]) -> [InboxHistoryDecision] {
        todos.compactMap { todo in
            guard !todo.waitsForOwner else { return nil }
            let reviews = todo.supervision?.reviews ?? []
            let asked = reviews.last(where: { $0.verdict == "needs_user" })
            guard asked != nil || !(todo.decisionReview?.dismissalID ?? "").isEmpty else { return nil }
            let moved = todo.doneAt != nil || todo.isCancelled || todo.decisionDismissed
                || (todo.reviewState != .needsUser && !reviews.isEmpty)
            guard moved else { return nil }
            let latest = todo.supervision?.latestReview
            let note = [asked?.note, latest?.note].compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }
                .first { !$0.isEmpty }
            return InboxHistoryDecision(
                todoID: todo.id,
                date: latest?.at ?? todo.doneAt ?? todo.cancelledAt ?? todo.updatedAt ?? todo.createdAt,
                title: todo.title,
                summary: note,
                outcome: outcome(todo)
            )
        }
    }

    static func outcome(_ todo: TodoItem) -> InboxHistoryDecision.Outcome {
        if todo.isCancelled { return .cancelled }
        if todo.decisionDismissed { return .dismissed }
        switch todo.supervision?.latestReview?.verdict {
        case "accepted": return .accepted
        case "rework": return .rework
        default: break
        }
        if todo.doneAt != nil { return .done }
        switch todo.supervision?.state {
        case "pending_review", "user_check", "parked": return .ongoing
        default: return .resolved
        }
    }
}
#endif
