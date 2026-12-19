#if os(iOS)
import Foundation

/// What a permission card is about, in the owner's words (#23884, the History redesign's P5): "Add an event to your
/// calendar" instead of `ol POST /calendar/events '{"summary":"…"}'`. History serves everyone using the Inbox, not only
/// people who read shell commands.
///
/// A client-side stopgap, from the table every client shares (`spec/fixtures/permission-title/cases.json`, its README
/// says the rules; the web's `web/src/lib/permission-title.ts` reads the same one): a card should arrive from the hub with
/// one sentence saying what it asks for (#20160). Until then, Persona's own few actions are named by what they do, and
/// anything else falls back to the command, which is true of anything: nothing here guesses. The words themselves are
/// this client's, in en / zh-Hans / ja, worded as the web's.
nonisolated enum PermissionTitle {
    /// Which of the table's keys a card's title comes from, and the command (or tool) its fallback names. `key` is
    /// empty when the card names neither a tool nor a command.
    struct Pick: Equatable, Sendable {
        var key: String
        var what: String?
    }

    /// Persona's own tools, by what they do for the owner.
    private static let tools: [String: String] = [
        "personal_todo_complete": "permission_todo_complete",
        "todo_complete": "permission_todo_complete",
        "personal_todo_create": "permission_todo_create",
        "todo_create": "permission_todo_create",
        "personal_todo_update": "permission_todo_update",
        "todo_update": "permission_todo_update",
        "mail_send": "permission_mail_send",
        "message_send": "permission_message_send",
        "conversation_send": "permission_message_send",
        "schedule_followup": "permission_reminder_set",
        "schedule_routine": "permission_routine_set",
        "kb_update": "permission_knowledge_write",
    ]

    /// The same actions as they arrive from a shell, `ol <METHOD> <path>`: the path's segments, `*` for any one (an id).
    private static let paths: [(method: String, segments: [String], key: String)] = [
        ("POST", ["calendar", "events"], "permission_calendar_event_add"),
        ("PATCH", ["todos", "*"], "permission_todo_update"),
        ("POST", ["todos"], "permission_todo_create"),
        ("POST", ["conversations", "*", "messages"], "permission_message_send"),
    ]

    private static let methods: Set<String> = ["GET", "POST", "PATCH", "PUT", "DELETE"]

    static func pick(toolName: String?, command: String?) -> Pick {
        let tool = toolName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let command = command?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if let key = tools[tool] { return Pick(key: key) }
        if let key = olKey(command) { return Pick(key: key) }
        // One line: a command that runs over several would push everything else off the row.
        let firstLine = command.split(separator: "\n", omittingEmptySubsequences: false).first
            .map { $0.trimmingCharacters(in: .whitespaces) } ?? ""
        let what = firstLine.isEmpty ? tool : firstLine
        return what.isEmpty ? Pick(key: "") : Pick(key: "permission_run_fallback", what: what)
    }

    /// `ol <METHOD> <path> …` named in the table, by its method and path (a trailing slash allowed).
    private static func olKey(_ command: String) -> String? {
        let words = command.split(whereSeparator: \.isWhitespace).prefix(3).map(String.init)
        guard words.count == 3, words[0] == "ol", methods.contains(words[1]), words[2].hasPrefix("/") else { return nil }
        let segments = words[2].split(separator: "/").map(String.init)
        return paths.first { entry in
            entry.method == words[1] && entry.segments.count == segments.count
                && zip(entry.segments, segments).allSatisfy { $0 == "*" || $0 == $1 }
        }?.key
    }

    /// A permission card's title in the owner's words; nil when the card names neither a tool nor a command.
    static func text(toolName: String?, command: String?) -> String? {
        text(pick(toolName: toolName, command: command))
    }

    static func text(_ pick: Pick) -> String? {
        switch pick.key {
        case "permission_todo_complete": String(localized: "Mark a to-do done [Permission Title]")
        case "permission_todo_create": String(localized: "Add a to-do for you [Permission Title]")
        case "permission_todo_update": String(localized: "Change one of your to-dos [Permission Title]")
        case "permission_mail_send": String(localized: "Send an email for you [Permission Title]")
        case "permission_message_send": String(localized: "Send a message for you [Permission Title]")
        case "permission_reminder_set": String(localized: "Set a reminder for you [Permission Title]")
        case "permission_routine_set": String(localized: "Set up a scheduled task [Permission Title]")
        case "permission_knowledge_write": String(localized: "Write to your knowledge base [Permission Title]")
        case "permission_calendar_event_add": String(localized: "Add an event to your calendar [Permission Title]")
        case "permission_run_fallback":
            pick.what.map { String(localized: "Allow the Agent to run \($0) [Permission Title]") }
        default: nil
        }
    }
}
#endif
