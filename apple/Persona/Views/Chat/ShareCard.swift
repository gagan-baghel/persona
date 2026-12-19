import MarkdownUI
import PersonaKit
import Photos
import SwiftUI
import PersonaWire

/// A message to share as a picture (Share in the long-press bar).
struct ShareMessage: Identifiable {
    var text: String
    var isUser: Bool
    var source: String
    var date: Date?
    /// Who answers, as the chat names its agent (`Session.agentLabel`): its mark is the one that name has
    /// (`AgentKind.brand(named:)`), else its first letter.
    var agent = "Claude"
    /// The built-in TRAE CLI terminal keeps the share-card mark it already uses.
    var showsTerminalMark = false
    /// Keeps the session's letter mark when its display name would pick a different logo.
    var prefersLetterMark = false
    var id: String { text }
}

/// The message laid out as a card: who said it, where, the words, and a quiet Persona mark — drawn into an image.
/// `width`: the card's, chosen for its content (`ShareCardWidth`, #2216).
struct MessageShareCard: View {
    var message: ShareMessage
    var dark: Bool
    var width = ShareCardWidth.base
    /// Its words and the cards the chat draws in them, as the picture draws them (#7261): read once for every pass the
    /// renderer makes.
    let parts: [ShareCardPart]

    init(message: ShareMessage, dark: Bool, width: CGFloat = ShareCardWidth.base, parts: [ShareCardPart]? = nil) {
        self.message = message
        self.dark = dark
        self.width = width
        self.parts = parts ?? ShareCardParts.of(message.text)
    }

    /// Very long answers are cut: a picture of ten screens helps nobody (`ShareCardParts`, never inside a card).
    static let maxChars = ShareCardParts.maxChars

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.l) {
            HStack(spacing: 10) {
                avatar
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(message.isUser ? String(localized: "Me") : message.agent).font(.system(size: 15, weight: .semibold))
                    if !message.source.isEmpty {
                        Text(message.source).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                if let d = message.date, d.isMeaningful {
                    Text(d.formatted(.dateTime.month().day().hour().minute())).font(.system(size: 12)).foregroundStyle(.secondary)
                }
            }
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                ForEach(Array(parts.enumerated()), id: \.offset) { _, part in ShareCardPartView(part: part) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: 6) {
                ThemedIcon(Theme.Icon.ai).font(.system(size: 11, weight: .semibold))
                Text("Persona").font(.system(size: 12, weight: .semibold))
                Spacer()
            }
            .foregroundStyle(.tertiary)
            .padding(.top, 2)
        }
        .padding(22)
        .background(dark ? Color(white: 0.11) : .white, in: .rect(cornerRadius: Theme.Radius.panel, style: .continuous))
        .shadow(color: .black.opacity(dark ? 0.4 : 0.08), radius: 16, y: 6)
        .padding(24)
        // The gradient fills the whole image: the renderer can size it a little taller than the card is laid out
        // (a table measures itself in two passes), which left a transparent band above and below it.
        .frame(width: width)
        .frame(maxHeight: .infinity)
        .background(LinearGradient(colors: dark ? [Color(hex: 0x1C2440), Color(hex: 0x2B1D3F)] : [Color(hex: 0xDCE8FF), Color(hex: 0xF1E4FF)],
                                   startPoint: .topLeading, endPoint: .bottomTrailing))
        .environment(\.colorScheme, dark ? .dark : .light)
        // A card's components read the app (an empty state, a control's row); offscreen there is no environment above.
        .environment(AppModel.shared)
    }

    /// Who wrote it: the user, or the agent's own mark (Claude's, OpenAI's for Codex, TRAE's), else the first letter of
    /// its name on the same disc, as its row's mark draws it (`AgentKind`): a Paseo provider such as Grok is never drawn
    /// as Claude (#8144). The built-in TRAE CLI terminal keeps its green terminal mark.
    @ViewBuilder private var avatar: some View {
        if message.isUser {
            ThemedIcon(Theme.Icon.user).font(.system(size: 15, weight: .semibold)).foregroundStyle(.white)
                .frame(width: 32, height: 32).background(Color.gray, in: .circle)
        } else if message.showsTerminalMark {
            ThemedIcon(Theme.Icon.terminalFilled).font(.system(size: 15, weight: .semibold)).foregroundStyle(.white)
                .frame(width: 32, height: 32)
                .background(LinearGradient(colors: [Color(hex: 0x2FD38F), Color(hex: 0x12935E)], startPoint: .top, endPoint: .bottom), in: .circle)
        } else if !message.prefersLetterMark, let mark = AgentKind.brand(named: message.agent) {
            Image(mark)
                .resizable().scaledToFit().foregroundStyle(.primary)
                .padding(7)
                .frame(width: 32, height: 32)
                .background(Color(.secondarySystemBackground), in: .circle)
        } else {
            Text(AgentKind(brand: nil, name: message.agent, surface: nil).letter)
                .font(.system(size: 15, weight: .semibold)).foregroundStyle(.secondary)
                .frame(width: 32, height: 32)
                .background(Color(.secondarySystemBackground), in: .circle)
        }
    }

    /// Drawn as wide as its tables and code need, or a little wider when it would be a thin strip (`ShareCardWidth`).
    @MainActor static func render(_ message: ShareMessage, dark: Bool) -> UIImage? {
        let card = MessageShareCard(message: message, dark: dark)
        let width = ShareCardWidth.width(natural: ShareCardWidth.natural(card.parts), height: size(card, width: ShareCardWidth.base).height)
        let r = ImageRenderer(content: MessageShareCard(message: message, dark: dark, width: width, parts: card.parts))
        r.proposedSize = ProposedViewSize(width: width, height: nil) // measured at the width it is drawn at
        r.scale = 3
        return r.uiImage
    }

    /// The card's size at `width`, in points.
    @MainActor private static func size(_ card: MessageShareCard, width: CGFloat) -> CGSize {
        let r = ImageRenderer(content: card)
        r.proposedSize = ProposedViewSize(width: width, height: nil)
        r.scale = 1
        return r.uiImage?.size ?? .zero
    }
}

extension MarkdownUI.Theme {
    /// The chat's theme with code blocks that wrap instead of scrolling (an image can't scroll; the renderer
    /// draws no scroll views at all).
    @MainActor static let card = MarkdownUI.Theme.persona
        .text { FontSize(15) }
        .paragraph { config in
            config.label
                .fixedSize(horizontal: false, vertical: true)
                .relativeLineSpacing(.em(0.26))
                .markdownMargin(top: 0, bottom: 10)
        }
        .codeBlock { config in
            if AssistantCardBlock.handles(config.language) {
                // A card inside the words (a ```persona-card): drawn as the chat draws it, never as its JSON (#7261).
                ShareCardPartView(part: ShareCardParts.picture(language: config.language, config.content))
                    .markdownMargin(top: 4, bottom: 12)
            } else {
                config.label
                    .relativeLineSpacing(.em(0.2))
                    .markdownTextStyle { FontFamilyVariant(.monospaced); FontSize(.em(0.8)) }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Theme.codeBackground, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .markdownMargin(top: 4, bottom: 12)
            }
        }
        .table { config in
            config.label
                .markdownTableBorderStyle(.init(color: Color.primary.opacity(0.12)))
                .markdownTableBackgroundStyle(.alternatingRows(Color.clear, Color.primary.opacity(0.03)))
                .markdownMargin(top: 4, bottom: 12)
        }

    /// Several messages exported as a picture (#9468, `ChatExportRenderer`): the card's theme, with ```math and
    /// ```mermaid drawn from the pictures the export had drawn first (an offscreen picture never waits for them).
    @MainActor static let export = MarkdownUI.Theme.card
        .codeBlock { config in
            if let kind = RenderedFence.kind(config.language) {
                ExportRenderedFence(kind: kind, source: config.content)
                    .markdownMargin(top: 4, bottom: 12)
            } else if AssistantCardBlock.handles(config.language) {
                ShareCardPartView(part: ShareCardParts.picture(language: config.language, config.content))
                    .markdownMargin(top: 4, bottom: 12)
            } else {
                config.label
                    .relativeLineSpacing(.em(0.2))
                    .markdownTextStyle { FontFamilyVariant(.monospaced); FontSize(.em(0.8)) }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Theme.codeBackground, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .markdownMargin(top: 4, bottom: 12)
            }
        }
}

/// A formula or a diagram in an exported picture (#9468): the picture `ChatExportRenderer` drew first, as large as it
/// was drawn or the column, whichever is smaller; its source as code when it could not be drawn.
struct ExportRenderedFence: View {
    let kind: MarkdownRenderer.Kind
    let source: String
    @Environment(\.colorScheme) private var scheme

    /// The picture's text size, the card theme's, which formulas are drawn at; diagrams a step smaller, as the chat's.
    static let textPoints: CGFloat = 15
    static func points(_ kind: MarkdownRenderer.Kind) -> CGFloat { kind == .mermaid ? 13 : textPoints }
    /// Formulas are drawn black and tinted; diagrams in their own light or dark theme.
    static func dark(_ kind: MarkdownRenderer.Kind, _ scheme: ColorScheme) -> Bool { kind == .mermaid && scheme == .dark }

    var body: some View {
        if let image = MarkdownRenderer.shared.cached(kind, source, dark: Self.dark(kind, scheme), points: Self.points(kind)) {
            if kind == .mermaid {
                Image(uiImage: image).resizable().scaledToFit().frame(maxWidth: image.size.width)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                Image(uiImage: image).renderingMode(.template).resizable().scaledToFit().frame(maxWidth: image.size.width)
                    .foregroundStyle(Color.primary)
                    .frame(maxWidth: .infinity)
            }
        } else {
            Text(verbatim: source)
                .font(.system(size: 12, design: .monospaced))
                .fixedSize(horizontal: false, vertical: true)
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.codeBackground, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        }
    }
}

/// One piece of the picture (`ShareCardParts`): words in the picture's Markdown theme, a card as the chat draws it, a
/// ```persona-card in words, or a card's fallback in the chat's fallback box (`AssistantRichMarkdown`).
struct ShareCardPartView: View {
    var part: ShareCardPart

    var body: some View {
        switch part {
        case .markdown(let words):
            Markdown(SingleTildeEscape.apply(Links.markdown(words)))
                .markdownTheme(.card)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        case .card(let view):
            ShareCardViewCard(view: view)
        case .cardWords(let words):
            AssistantCardWords(title: words.title, lines: words.lines)
        case .words(let words):
            Text(words)
                .font(Theme.Font.body)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .card(padding: Theme.Space.m)
        }
    }
}

/// A card in the picture as the assistant chat draws it (`InteractiveAssistantViewCard`): its title, then its first page
/// with the extensions' renderer in picture mode (`extensionPicture`): buttons, fields and controls drawn as they look,
/// nothing to use, tables wrapped instead of scrolling.
struct ShareCardViewCard: View {
    var view: ExtensionView
    var liveModel: ExtensionDataModel? = nil

    private var hasV14Editorial: Bool {
        if view.model != nil || liveModel != nil { return true }
        return view.sections.flatMap(\.items).contains { item in
            switch item {
            case .cellStrip, .matrixGrid, .diagram, .formula, .controlBar: return true
            default: return false
            }
        }
    }

    var body: some View {
        let resolved = ShareCardParts.snapshot(view: view, liveModel: liveModel)
        let runtime = ExtensionV14Runtime(view: resolved, readOnly: true)
        let editorial = hasV14Editorial
        VStack(alignment: .leading, spacing: editorial ? EditorialV35.sectionGap : Theme.Space.m) {
            if let title = resolved.title, !title.isEmpty {
                Text(title)
                    .font(editorial ? EditorialV35.cardTitleFont : Theme.Font.heading)
                    .foregroundStyle(editorial ? EditorialV35.ink : Color.primary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            ExtensionViewStack(view: resolved, model: nil, cards: false, titles: true, link: .constant(nil))
                .environment(\.pluginUICompact, true)
                .environment(\.extensionV14Runtime, editorial ? runtime : nil)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(ShareCardSurface(editorial: editorial))
        .environment(\.extensionPicture, true)
        .accessibilityElement(children: .combine)
    }
}

private struct ShareCardSurface: ViewModifier {
    var editorial: Bool

    func body(content: Content) -> some View {
        if editorial {
            content.editorialCard()
        } else {
            content.card(padding: Theme.Space.m)
        }
    }
}

/// How wide a message's card is drawn (#2216). Plain text keeps a phone's width; tables, code blocks and their long lines
/// widen it to their own width, up to `cap`, past which a table wraps its cells instead. A card that would still be a
/// thin strip, taller than `tallest` times its width, widens too, also up to `cap`: about 28 Chinese characters a line
/// at 15 pt, still a comfortable line to read, and filling a phone's screen the words are about three quarters as big.
nonisolated enum ShareCardWidth {
    static let base: CGFloat = 390
    static let cap: CGFloat = 520
    static let tallest: CGFloat = 2.6
    /// Around the words: the 24 pt margin and the 22 pt padding on each side.
    static let chrome: CGFloat = 2 * (24 + 22)

    /// natural: the widest table or code block at its own width (0 for none); height: the card's height at `base`.
    static func width(natural: CGFloat, height: CGFloat) -> CGFloat {
        var width = base
        if natural > 0 { width = max(width, natural + chrome) }
        if height > tallest * base {
            // The words keep about the same area as they widen: height × width of the text ≈ the same.
            let area = height * (base - chrome)
            let fit = (tallest * chrome + (tallest * tallest * chrome * chrome + 4 * tallest * area).squareRoot()) / (2 * tallest)
            width = max(width, fit)
        }
        return min(width.rounded(), cap)
    }

    /// The widest table or code block in the picture's words (cards fit the width they get).
    @MainActor static func natural(_ parts: [ShareCardPart]) -> CGFloat {
        natural(parts.compactMap { part -> String? in
            if case .markdown(let s) = part { return s }
            return nil
        }.joined(separator: "\n\n"))
    }

    /// The widest of the text's tables and code blocks drawn at their own width, as the card draws them.
    @MainActor static func natural(_ text: String) -> CGFloat {
        ShareCardBlocks.wide(text).map { block in
            let r = ImageRenderer(content: Markdown(SingleTildeEscape.apply(block)).markdownTheme(.card).fixedSize())
            r.proposedSize = .unspecified
            r.scale = 1
            return r.uiImage?.size.width ?? 0
        }.max() ?? 0
    }
}

/// The parts of a message that want width: its fenced code blocks and its tables (a row of pipes over a delimiter row),
/// each as the Markdown that draws it alone. A card's fence (```persona-view, ```persona-card) is drawn as a card, as
/// wide as the picture, so its JSON never widens it (#7261).
nonisolated enum ShareCardBlocks {
    static func wide(_ text: String) -> [String] {
        let lines = text.components(separatedBy: "\n")
        var out: [String] = [], i = 0
        while i < lines.count {
            let trimmed = lines[i].trimmingCharacters(in: .whitespaces)
            if let fence = MarkdownFence.opening(trimmed) {
                var j = i + 1
                while j < lines.count, !fence.isClosed(by: lines[j].trimmingCharacters(in: .whitespaces)) { j += 1 }
                if !isCard(trimmed) { out.append(lines[i...min(j, lines.count - 1)].joined(separator: "\n")) }
                i = j + 1
            } else if trimmed.contains("|"), i + 1 < lines.count, isDelimiter(lines[i + 1]) {
                var j = i + 2
                while j < lines.count, lines[j].contains("|"), !lines[j].trimmingCharacters(in: .whitespaces).isEmpty { j += 1 }
                out.append(lines[i..<j].joined(separator: "\n"))
                i = j
            } else {
                i += 1
            }
        }
        return out
    }

    /// A fence line that opens a card: its language, the info string's first word, is persona-view or persona-card.
    static func isCard(_ fenceLine: String) -> Bool {
        let info = fenceLine.drop { $0 == "`" || $0 == "~" }.trimmingCharacters(in: .whitespaces)
        let language = info.split(whereSeparator: { $0 == " " || $0 == "\t" }).first.map { $0.lowercased() } ?? ""
        return language == AssistantCardText.view || language == AssistantCardText.card
    }

    /// `| --- | :-: |`, `---|---`: a table's second line (with a pipe: a lone `---` is a rule).
    static func isDelimiter(_ line: String) -> Bool {
        let cells = line.trimmingCharacters(in: .whitespaces).split(separator: "|", omittingEmptySubsequences: true)
            .map { $0.trimmingCharacters(in: .whitespaces) }
        guard line.contains("|"), !cells.isEmpty else { return false } // a lone "---" is a rule
        return cells.allSatisfy { c in
            let core = c.drop { $0 == ":" }.reversed().drop { $0 == ":" }
            return !core.isEmpty && core.allSatisfy { $0 == "-" }
        }
    }
}

/// Preview of the card, light or dark, with the image viewer's bars (#4714, `ViewerTopBar` / `ViewerBottomBar`): a round
/// close button and Light / Dark in a glass capsule on top; Share (the image) · Save and Copy in a capsule · Share Text (the
/// plain text) at the bottom. The card scrolls under the bars.
struct MessageShareSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme
    var message: ShareMessage
    @State private var dark: Bool?
    @State private var image: UIImage?
    @State private var saving = false

    private var isDark: Bool { dark ?? (scheme == .dark) }

    var body: some View {
        ScrollView {
            Group {
                if let image {
                    Image(uiImage: image)
                        .resizable()
                        .scaledToFit()
                        .clipShape(.rect(cornerRadius: Theme.Radius.card, style: .continuous))
                        .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
                        .accessibilityLabel("Message card")
                } else {
                    ProgressView().frame(maxWidth: .infinity, minHeight: 240)
                }
            }
            .padding(.horizontal, Theme.Space.xl)
            .padding(.vertical, Theme.Space.l)
        }
        .scrollIndicators(.hidden)
        .background(Color(.systemGroupedBackground))
        .safeAreaInset(edge: .top, spacing: 0) { topBar.padding(.vertical, Theme.Space.s) }
        .safeAreaInset(edge: .bottom, spacing: 0) { bottomBar.padding(.vertical, Theme.Space.s) }
        .task(id: isDark) { image = MessageShareCard.render(message, dark: isDark) }
        .presentationDetents([.large])
    }

    private var topBar: some View {
        ViewerTopBar {
            Button { dismiss() } label: { ViewerIcon(symbol: Theme.Icon.close) }
                .viewerRound()
                .accessibilityLabel("Done [Extension System Presentation c0b3fb]")
                .accessibilityIdentifier("share-card-close")
                .keyboardShortcut(.cancelAction)
        } center: {
            Picker("Style", selection: Binding(get: { isDark }, set: { dark = $0 })) {
                Text("Light").tag(false)
                Text("Dark").tag(true)
            }
            .pickerStyle(.segmented)
            .fixedSize()
            .accessibilityIdentifier("share-card-style")
            .padding(Theme.Space.xs)
            .surface(in: Capsule()) // not interactive glass: that would take the segments' taps
        } trailing: {
            ViewerBarSpacer()
        }
    }

    private var bottomBar: some View {
        ViewerBottomBar {
            if let image {
                ShareLink(item: Image(uiImage: image), preview: SharePreview(String(localized: "Message card"), image: Image(uiImage: image))) {
                    ViewerIcon(symbol: Theme.Icon.share)
                }
                .accessibilityLabel("Share")
            } else {
                ViewerIcon(symbol: Theme.Icon.share, enabled: false)
                    .accessibilityLabel("Share")
                    .accessibilityAddTraits(.isButton)
            }
        } actions: {
            Button { Task { await save() } } label: { ViewerIcon(symbol: Theme.Icon.save) }
                .disabled(image == nil || saving)
                .accessibilityLabel(saving ? String(localized: "Saving [Image Viewer a1a172]") : String(localized: "Save"))
            Button { copyImage() } label: { ViewerIcon(symbol: Theme.Icon.copy) }
                .disabled(image == nil)
                .accessibilityLabel("Copy [Readiness Views d37380]")
        } trailing: {
            ShareLink(item: message.text) { ViewerIcon(symbol: Theme.Icon.text) }
                .accessibilityLabel("Share Text")
        }
    }

    private func copyImage() {
        guard let image else { return }
        UIPasteboard.general.image = image
        Haptics.success()
        AppModel.shared.toast = Toast(String(localized: "Image copied"), style: .success)
    }

    private func save() async {
        guard let image else { return }
        saving = true
        defer { saving = false }
        let status = await PHPhotoLibrary.requestAuthorization(for: .addOnly)
        guard status == .authorized || status == .limited else {
            Haptics.error()
            AppModel.shared.toast = Toast(String(localized: "No access to Photos. In Settings › Persona › Photos, allow “Add Photos Only”."), style: .error)
            return
        }
        do {
            // `@Sendable`: Photos runs the block on its own queue, where main-actor code is a crash (test_apple_background_callbacks.py).
            try await PHPhotoLibrary.shared().performChanges { @Sendable in PHAssetChangeRequest.creationRequestForAsset(from: image) }
            Haptics.success()
            AppModel.shared.toast = Toast(String(localized: "Saved to Photos"), style: .success)
        } catch {
            Haptics.error()
            if !error.isCancellation { AppModel.shared.toast = Toast(String(localized: "Couldn't save: \(error.localizedDescription) [Image Viewer fcc6eb]"), style: .error) }
        }
    }
}
