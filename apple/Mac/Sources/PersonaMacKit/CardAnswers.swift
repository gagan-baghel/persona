import Foundation

/// Which cards a one-tap Allow / Deny may answer (a notification's buttons), the same rule as the web's quick paths
/// (web/src/lib/quick-answers.ts `needsFieldValues`, lib/supervisor-held.ts `supervisorHeld`, used by
/// lib/notification-answer.ts `planClick`). Every other card is answered in its session.
public enum CardAnswers {
    /// Permission cards answered only with what is typed or picked on the card itself: a password run, a secret
    /// hand-off, a command waiting for a line (web/src/lib/tool-detail.ts).
    public static let cardOnlyTools: Set<String> = ["secret_run", "secret_handoff", "command_input"]

    /// A card a task's supervisor holds (`delegating`, any kind but a question, whose `delegating` is the assistant's
    /// own look): not the user's until the supervisor passes it up, so it is left out of Needs you and notifications
    /// (web/src/lib/supervisor-held.ts `supervisorHeld`).
    public static func supervisorHeld(_ card: [String: Any]) -> Bool {
        card["delegating"] as? Bool == true && card["kind"] as? String != "question"
    }

    /// Whether a card (the hub's interaction JSON) may be answered with a bare `{"allow": true|false}`: a permission
    /// card that asks for no field values, offers no sender choice, carries no editable outbound text or voice-lint
    /// hard blocks, is not a card-only tool, and that no task supervisor holds (`delegating`).
    public static func quickPermission(_ card: [String: Any]) -> Bool {
        guard card["kind"] as? String == "permission" else { return false }
        if supervisorHeld(card) { return false }
        if let fields = card["fields"] as? [Any], !fields.isEmpty { return false }
        if let senders = card["sender_options"] as? [Any], !senders.isEmpty { return false }
        if let editable = card["editable_text"], !(editable is NSNull) { return false }
        if let lint = card["lint_report"] as? [String: Any],
           let blocks = lint["hard_blocks"] as? [Any],
           !blocks.isEmpty {
            return false
        }
        if let tool = card["tool_name"] as? String, cardOnlyTools.contains(tool) { return false }
        return true
    }
}
