import Foundation
import PersonaWire

/// A message as the watch shows it: plain text without the markup the phone and Claude Code put into messages
/// (`<persona-context>` blocks fold into one mark, 「〔title〕」 or 「〔上下文 N 项〕」, ahead of what the user wrote, the note listing attached photos and Claude's `[Image #n]`
/// placeholders become one 「图片」 mark, sent videos 「视频」, pasted-content tags go) and without Markdown's marks (`##`, `**`, backticks,
/// fences, quotes, link targets; list dashes become •): the watch draws plain text, and the marks were shown as typed.
nonisolated enum WatchText {
    /// The hub's mid-turn interject note title (server/internal/prompts/assistant/interject.md, pinned by
    /// assistant_interject_test.go): model instructions, never a context mark on the watch (#6595).
    private static let interjectTitle = "插话" // i18n-ignore: canonical hub prompt title
    private static let titleAttr = try! NSRegularExpression(pattern: #"\btitle="([^"]*)""#)
    /// The marks a phone shows for what the watch cannot draw, in the interface language.
    private static var rules: [(String, String)] {
        let image = String(localized: "[Photo]", comment: "Watch: stands in for an image in a message")
        let video = String(localized: "[Video] [Watch Text ec48e4]", comment: "Watch: stands in for a video in a message")
        let file = String(localized: "[File] [Watch Text f29940]", comment: "Watch: stands in for a file in a message")
        return [
            // The node's view feedback before an assistant message is the model's, not the user's words (#4335).
            (#"\s*<persona-view-errors\b[^>]*>[\s\S]*?</persona-view-errors>\s*"#, ""),
            (#"\s*<attached_images>[\s\S]*?</attached_images>\s*"#, "\n" + image + "\n"),
            // Videos sent as files (<persona-file kind="video" …/>, VideoAttach.swift).
            (#"\s*<"# + HubNaming.filePattern + #"\b[^>]*?kind="video"[^>]*>(?:\s*</"# + HubNaming.filePattern + #">)?\s*"#, "\n" + video + "\n"),
            (#"\s*<"# + HubNaming.filePattern + #"\b[^>]*>(?:\s*</"# + HubNaming.filePattern + #">)?\s*"#, "\n" + file + "\n"),
            ("(" + NSRegularExpression.escapedPattern(for: video) + #"\s*)+"#, video + " "),
            (#"\[Image #\d+\]\s*"#, image),
            (#"</?pasted_content[^>]*>"#, ""),
            ("(" + NSRegularExpression.escapedPattern(for: image) + #"\s*)+"#, image + " "),
            // Markdown, line by line (?m): fences, headings, quotes, rules, then list dashes; inline marks after.
            (#"(?m)^[ \t]*```.*\n?"#, ""),
            (#"(?m)^#{1,6}[ \t]+"#, ""),
            (#"(?m)^[ \t]*>[ \t]?"#, ""),
            (#"(?m)^[ \t]*([-*_][ \t]*){3,}$"#, ""),
            (#"(?m)^([ \t]*)[-*+][ \t]+"#, "$1• "),
            (#"\*\*([^*\n]+)\*\*"#, "$1"),
            (#"__([^_\n]+)__"#, "$1"),
            (#"(?<![*A-Za-z0-9_])\*([^*\s][^*\n]*?)\*(?![*A-Za-z0-9_])"#, "$1"), // *italic*, also between CJK; not 2 * 3 or a*b*c
            (#"`([^`\n]+)`"#, "$1"),
            (#"\[([^\]\n]+)\]\([^)\s]+\)"#, "$1"),
            (#"\n{3,}"#, "\n\n"),
        ]
    }

    static func shown(_ raw: String) -> String {
        // The assistant's cards first: their words, not their JSON (the fence rule below would leave the JSON).
        let text = AssistantCardText.replacingCards(AssistantActionSource.stripping(MessageSource.strippingMetadata(raw)))
        let blocks = HubNaming.findContextBlocks(text)
        var t = HubNaming.stripContextBlocks(text, replacement: "", trimTrailingWhitespace: true)
        // The hub's interject note (prompts/assistant/interject.md) is model instructions, not a context the owner
        // picked: it is stripped above like every context block but never becomes a mark (#6595).
        let shownBlocks: [String] = blocks.compactMap { block in
            let attrNS = block.attributes as NSString
            let title: String
            if let m = titleAttr.firstMatch(in: block.attributes, range: NSRange(location: 0, length: attrNS.length)) {
                title = attrNS.substring(with: m.range(at: 1))
            } else {
                title = ""
            }
            return title == interjectTitle ? nil : title
        }
        if let title = shownBlocks.first {
            t = (shownBlocks.count == 1 && !title.isEmpty ? "〔\(title)〕\n" : String(localized: "[\(shownBlocks.count) context items]") + "\n") + t
        }
        for (pattern, with) in rules {
            t = t.replacingOccurrences(of: pattern, with: with, options: .regularExpression)
        }
        return t.replacingOccurrences(of: "&quot;", with: "\"").replacingOccurrences(of: "&lt;", with: "<")
            .replacingOccurrences(of: "&gt;", with: ">").replacingOccurrences(of: "&amp;", with: "&")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

/// A message on the watch's session page, read once when the page loads: what its bubble draws, not the hub's item.
/// The page kept a whole page of items and read every one on each reload, enough for watchOS to kill the app in the
/// background (#6256).
nonisolated struct WatchMessage: Identifiable, Equatable, Sendable {
    /// How many the page shows, the newest.
    static let limit = 6

    var id: String
    var ts: Date?
    var role: String
    /// The words as the watch shows them (`WatchText.shown`).
    var text: String
    var from: String?
    var clientMsgID: String?
    /// Persona's message for the model (`Injected.of`): drawn as its line.
    var injected: Injected?
    /// Sent from a card's button (`AssistantActionSource`).
    var fromCard: Bool
    /// Model-role user messages with external provenance never become the watch user's bubble.
    var source: MessageSource? = nil

    /// The newest messages of a page that have words to show, oldest first; the agent's work is left out, and so is a
    /// message Claude took back unanswered (`Item.withdrawn`, #24231).
    static func latest(_ page: [Item]) -> [WatchMessage] {
        var out: [WatchMessage] = []
        for item in page.reversed() where item.kind == .text && !item.isWithdrawn {
            let raw = item.text ?? ""
            let source = MessageSource.of(item)
            let text = WatchText.shown(source == nil ? raw : MessageSource.body(item))
            guard !text.isEmpty else { continue }
            out.append(WatchMessage(id: item.id, ts: item.ts, role: item.role, text: text, from: item.from,
                                    clientMsgID: item.clientMsgID, injected: Injected.of(item),
                                    fromCard: item.role == "user" && AssistantActionSource.parse(raw) != nil, source: source))
            if out.count == limit { break }
        }
        return out.reversed()
    }
}
