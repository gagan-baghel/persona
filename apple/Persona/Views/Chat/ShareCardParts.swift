import Foundation
import PersonaWire

/// One piece of a message drawn into its picture (Share as Image, #7261): words as Markdown, or a card the assistant drew.
nonisolated enum ShareCardPart: Equatable, Sendable {
    /// The message's own words, drawn with the picture's Markdown theme (`MarkdownUI.Theme.card`).
    case markdown(String)
    /// A card drawn as the chat draws it, with nothing to use (`ShareCardViewCard`).
    case card(ExtensionView)
    /// An older ```persona-card the app cannot draw, in words, as the chat shows it (`AssistantCardWords`).
    case cardWords(CardWords)
    /// A card the picture cannot draw: its `fallback`, or a placeholder, never its source.
    case words(String)
}

/// What a shared message's picture is made of (#7261, docs/assistant/assistant-views.md「Sharing a reply as a picture」):
/// what you see is what you share. The chat draws each ```persona-view block as a card (`AssistantRichMarkdown`), so the
/// picture splits the message by the same fence rules (`AssistantViewBlocks`) and decides for each card whether it can
/// be drawn offscreen; one that cannot (an HTML page, pictures loaded from the network) is its fallback. Very long
/// messages are cut at `maxChars` of words, and never inside a card.
enum ShareCardParts {
    /// Very long answers are cut: a picture of ten screens helps nobody.
    static let maxChars = 3000

    /// `limit`: the most words drawn (several messages exported at once take each one's whole, up to a forward's limit).
    /// `liveModels`: optional live UI v14 `View.model` snapshots keyed by card location (`itemID/ordinal` or `String(ordinal)`)
    /// so static image exports reflect the user's current interactive state without degrading to `fallback`.
    static func of(
        _ message: String,
        limit: Int = maxChars,
        liveModels: [String: ExtensionDataModel] = [:],
        itemID: String? = nil
    ) -> [ShareCardPart] {
        let text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        var parts: [ShareCardPart] = []
        var budget = limit
        var position = text.startIndex
        /// Adds words; false when they had to be cut, which ends the picture.
        func words(_ s: Substring) -> Bool {
            guard !s.allSatisfy(\.isWhitespace) else { return true }
            if s.count <= budget {
                parts.append(.markdown(String(s)))
                budget -= s.count
                return true
            }
            parts.append(.markdown(String(s.prefix(budget)) + "\n\n…"))
            budget = 0
            return false
        }
        for block in AssistantViewBlocks.parse(text) {
            guard words(text[position..<block.range.lowerBound]) else { return parts }
            let liveModel = itemID.flatMap { liveModels["\($0)/\(block.ordinal)"] } ?? liveModels[String(block.ordinal)]
            let part = picture(block, source: String(text[block.range]), liveModel: liveModel)
            // A card counts as many characters as its words: a reply of a few cards stays whole.
            guard part.length <= budget else {
                parts.append(.markdown("…"))
                return parts
            }
            parts.append(part)
            budget -= part.length
            position = block.range.upperBound
        }
        _ = words(text[position...])
        return parts
    }

    /// A ```persona-view block as the assistant chat reads it (`AssistantRichMarkdown.card`): a closed block among the
    /// first three, within the size limit, with its fallback, is a card; anything else is its fallback words.
    static func picture(
        _ block: AssistantViewBlocks.Block,
        source: String,
        liveModel: ExtensionDataModel? = nil
    ) -> ShareCardPart {
        if block.closed, block.ordinal < AssistantViewBlocks.maxBlocks, block.content.utf8.count <= AssistantViewBlocks.maxContentBytes {
            if let view = AssistantRichMarkdown.decode(block.content) {
                let resolved = snapshot(view: view, liveModel: liveModel)
                return drawable(resolved) ? .card(resolved) : .words(view.fallback ?? AssistantCardText.mark)
            }
            // A card from before every card carried a fallback keeps its read-only drawing (`AssistantCardBlock`).
            if !block.content.contains("\"fallback\""),
               let view = AssistantCardBlock.parse(language: AssistantCardBlock.viewLanguage, block.content), drawable(view) {
                return .card(snapshot(view: view, liveModel: liveModel))
            }
        }
        return .words(AssistantCardText.replacingCards(source).trimmingCharacters(in: .whitespacesAndNewlines))
    }

    /// Produces a static export snapshot of a UI v14 `ExtensionView` with the live `View.model` baked in and
    /// preserves its extracted `$expr` bindings in `ExtensionV14BindingCache`.
    static func snapshot(view: ExtensionView, liveModel: ExtensionDataModel?) -> ExtensionView {
        guard let liveModel, !liveModel.additionalProperties.isEmpty else { return view }
        let existingBindings = ExtensionV14BindingCache.shared.bindings(for: view)
        var copy = view
        copy.model = liveModel
        if !existingBindings.isEmpty {
            ExtensionV14BindingCache.shared.store(existingBindings, for: copy)
        }
        return copy
    }

    /// A card fence inside the words (a ```persona-card, or a ```persona-view the fence rules leave to Markdown), as the
    /// chat's Markdown theme draws it: a card, a ```persona-card in words, else its fallback or a placeholder.
    static func picture(language: String?, _ content: String) -> ShareCardPart {
        if let view = AssistantCardBlock.parse(language: language, content), drawable(view) { return .card(view) }
        if let words = AssistantCardBlock.words(language: language, content) { return .cardWords(words) }
        return .words(AssistantCardText.words(language?.lowercased() ?? "", json: content))
    }

    /// Whether a picture can draw `view` as the chat does: something on its first page to draw, and nothing that only
    /// draws live (an HTML page runs in a web view) or loads later (pictures, tiles and carousels with their images,
    /// a row's thumbnail or avatar picture). UI v14 native primitives (`cell_strip`, `matrix_grid`, `diagram`,
    /// `formula`, `control_bar`) are purely declarative and export cleanly with their live `View.model` snapshot.
    static func drawable(_ view: ExtensionView) -> Bool {
        var something = false
        for item in view.sections.flatMap(\.items) {
            switch item {
            case .html, .image, .grid, .carousel: return false
            case .row(let row) where row.thumbnail != nil || row.avatar.map({ $0.url != nil || $0.path != nil || $0.ref != nil }) == true:
                return false
            case .unknown, .divider: continue
            case .cellStrip, .matrixGrid, .diagram, .formula, .controlBar:
                something = true
            default: something = true
            }
        }
        return something
    }
}

nonisolated extension ShareCardPart {
    /// How much of the picture's `ShareCardParts.maxChars` it takes: its words, a card its fallback's.
    var length: Int {
        switch self {
        case .markdown(let s), .words(let s): s.count
        case .card(let view): max(view.fallback?.count ?? 0, 1)
        case .cardWords(let w): (w.title?.count ?? 0) + w.lines.reduce(0) { $0 + $1.count }
        }
    }
}
