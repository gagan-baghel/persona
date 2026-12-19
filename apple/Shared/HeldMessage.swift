import Foundation

/// A message Claude Code held on the computer (#25941, #25971): a terminal dialog whose `held` is set, shown as its own
/// card (`HeldMessageForm`), as the web's `HeldMessageCard` does. It says who wrote the message and shows it, why the
/// session held it, and offers only the dialog's own Deliver and Don't Deliver: never Claude Code's "always deliver",
/// and never a typed answer (the hub refuses any other answer).
nonisolated struct HeldMessage: Hashable, Sendable {
    var held: ScreenDialog.Held
    /// The dialog's own words for the message, when the node did not send the whole text.
    var detail: String?

    /// Nil for any card but a terminal dialog the hub read as a held message.
    init?(_ ix: Interaction) {
        guard ix.kind == .screen, let held = ix.dialog?.held else { return nil }
        self.init(held: held, detail: ix.dialog?.detail)
    }

    init(held: ScreenDialog.Held, detail: String?) {
        self.held = held
        self.detail = detail
    }

    /// Who wrote it, as the manager named them; nil when the node did not send it.
    var sender: String? { Self.words(held.from) }
    /// The sender's runtime ("Antigravity"), shown beside its name.
    var runtime: String? { Self.words(held.fromRuntime) }
    /// The message: its whole text, else the dialog's words for it.
    var text: String { Self.words(held.text) ?? Self.words(detail) ?? "" }
    /// Deliver and Don't Deliver can be pressed here: the hub worked out both keys. Otherwise a line sends the owner
    /// to the computer.
    var pressable: Bool { held.deliver?.isEmpty == false && held.deny?.isEmpty == false }

    static var kicker: String { String(localized: "Waiting for Your Review [Held Message]") }

    var title: String {
        if let sender { return String(localized: "\(sender) sent a message, and the Claude on the computer held it") }
        return String(localized: "The Claude on the computer held a message")
    }

    /// The grey line: why the session held it, naming the sender when known; nil for a cause this build does not know.
    var why: String? {
        switch held.cause {
        case "no_mode":
            if let sender { return String(localized: "This session runs without permission prompts, and \(sender) didn't say what permissions it has, so you look first.") }
            return String(localized: "This session runs without permission prompts, and the sender didn't say what permissions it has, so you look first.")
        case "mismatch":
            if let sender { return String(localized: "\(sender) runs with other permissions than this session, so you look first.") }
            return String(localized: "The sender runs with other permissions than this session, so you look first.")
        case "setting":
            return String(localized: "This session's settings hold messages from other sessions until you look.")
        default:
            return nil
        }
    }

    /// What an answer did, in place of the option's own words: Delivered or Not Delivered. Nil for any other answer.
    func receipt(_ r: Resolution) -> String? {
        guard let option = r.option, !option.isEmpty else { return nil }
        if option == held.deliver { return String(localized: "Delivered [Held Message]") }
        if option == held.deny { return String(localized: "Not delivered [Held Message]") }
        return nil
    }

    private static func words(_ s: String?) -> String? {
        let t = s?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return t.isEmpty ? nil : t
    }
}

extension Interaction {
    /// The held message this card is about (#25971); nil for any other card.
    nonisolated var heldMessage: HeldMessage? { HeldMessage(self) }
}
