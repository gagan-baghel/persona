import MarkdownUI
import PersonaKit
import SwiftUI
#if os(iOS)
import UIKit
import UIKit.UIGestureRecognizerSubclass
#endif

// MARK: - A long press on a link shows where it really goes (#26211)

// A long press on a web link in a reply or in your own message dims the chat as the message lift does and lifts the
// link's real address where the link was: its host first and whole, then the rest (`LinkAddress`), with a caution line
// when the link's words name another site (`LinkLookalike`), and Open / Open in Safari / Copy Link / Share under it.
// A long press anywhere else on the message lifts the message as before; a tap on a link still opens it in the app.
//
// Where a link is comes from the chat's own layout, as word lookup's taps do (#10977, `TextLookupViews.swift`): each
// block of a message that has a web link reads where its `Text` laid out its glyphs (`Text.LayoutKey`), and a touch on
// one maps to a character of the block's plain text, and so to a link of its Markdown. Nothing is read in a message
// without a web link, and a block's press fails as the finger goes down anywhere but on a link, so the message's own
// long press is never kept waiting.

extension EnvironmentValues {
    /// Set by a chat message that has a web link (`AssistantText`, its parts, `UserBubble`): its blocks' links lift
    /// their address on a long press (`pressableLinks`). False everywhere else, where the blocks add nothing.
    @Entry var pressesLinks = false
}

extension View {
    /// A Markdown block's words (`MarkdownUI.Theme.persona`'s paragraphs and headings): a long press on a web link in
    /// them lifts its address, in a message that sets `pressesLinks`; otherwise as they were.
    func pressableLinks(_ content: MarkdownContent) -> some View { modifier(PressableLinks(words: .markdown(content))) }

    /// A plain `Text`'s words, given as the string it draws, its web links where `Links` finds them (`PathText`).
    func pressableLinks(plain text: String) -> some View { modifier(PressableLinks(words: .plain(text))) }
}

/// A pressed link: what the layer over the chat shows and does (`MessageMenu.link`).
struct LinkLift {
    var url: URL
    /// How it is shown (nil only for an address `LinkAddress` cannot read, shown whole).
    var address: LinkAddress?
    /// The site its words name and the one it opens, when those differ (K4).
    var mismatch: (said: String, opens: String)?
    /// Its first line where it was, global.
    var rect: CGRect
    /// Opens it as a tap does: the chat's `openURL`, taken where it was pressed.
    var open: () -> Void

    init(url: URL, words: String, rect: CGRect, open: @escaping () -> Void) {
        self.url = url
        address = LinkAddress(url)
        mismatch = LinkLookalike.mismatch(words: words, url: url)
        self.rect = rect
        self.open = open
    }
}

extension LookupSource {
    /// The block's web links (`http`, `https`; a `www.` one is written as an http link), in the plain text's UTF-16
    /// offsets, one range a link even where code or emphasis splits its words. nil when that cannot be told for sure
    /// (the parsed words are not the block's characters): then no link is guessed.
    func webLinks(in plain: String) -> [(range: NSRange, url: URL)]? {
        switch self {
        case .plain(let text):
            guard text.utf16.count == plain.utf16.count else { return nil }
            return Links.scan(text).map { ($0.range, $0.url) }
        case .markdown(let content):
            let markdown = content.renderMarkdown()
            guard markdown.contains("http") || markdown.contains("www.") else { return [] }
            guard let parsed = try? AttributedString(markdown: SingleTildeEscape.apply(markdown), options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)),
                  String(parsed.characters).utf16.count == plain.utf16.count else { return nil }
            var out: [(range: NSRange, url: URL)] = []
            for (link, range) in parsed.runs[\.link] {
                guard let url = link, LinkAddress(url) != nil else { continue }
                let r = NSRange(range, in: parsed)
                if let last = out.last, last.url == url, NSMaxRange(last.range) == r.location {
                    out[out.count - 1].range.length += r.length
                } else {
                    out.append((r, url))
                }
            }
            return out
        }
    }
}

private struct PressableLinks: ViewModifier {
    @Environment(\.pressesLinks) private var on
    @Environment(\.liftCopy) private var lifted
    @Environment(MessageMenu.self) private var menu: MessageMenu?
    let words: LookupSource

    func body(content: Content) -> some View {
        #if os(iOS)
        if on, !lifted, let menu {
            content.modifier(LinkPressReader(menu: menu, words: words))
        } else {
            content
        }
        #else
        content
        #endif
    }
}

#if os(iOS)
/// The link under a finger in one block: its URL, its words and the boxes of its lines (in the block).
struct LinkPressHit {
    var url: URL
    var words: String
    var rects: [CGRect]

    /// The link at `point` (in the block), if a glyph of one is there or within a fingertip's reach of it. None when
    /// the block's layout and its plain text are not the same characters (a picture in the line).
    static func find(at point: CGPoint, in placed: [(origin: CGPoint, layout: Text.Layout)], words source: LookupSource) -> LinkPressHit? {
        guard !placed.isEmpty, let index = characterIndex(near: point, in: placed, reach: Theme.Space.xs) else { return nil }
        let text = source.plainText
        let length = (text as NSString).length
        guard index < length, LookupGeometry.lastIndex(in: placed).map({ $0 < length }) ?? false,
              let link = source.webLinks(in: text)?.first(where: { NSLocationInRange(index, $0.range) }) else { return nil }
        return LinkPressHit(url: link.url, words: (text as NSString).substring(with: link.range),
                            rects: LookupGeometry.lineRects(for: link.range, in: placed))
    }

    /// The character under `point`, or the nearest one whose glyph is within `reach` of it on a line it is near.
    static func characterIndex(near point: CGPoint, in placed: [(origin: CGPoint, layout: Text.Layout)], reach: CGFloat) -> Int? {
        if let i = LookupGeometry.characterIndex(at: point, in: placed) { return i }
        var best: (index: Int, distance: CGFloat)?
        for (origin, layout) in placed {
            for line in layout {
                let box = line.typographicBounds.rect.offsetBy(dx: origin.x, dy: origin.y)
                guard point.y >= box.minY - reach, point.y <= box.maxY + reach else { continue }
                let dy = max(box.minY - point.y, 0, point.y - box.maxY)
                for run in line {
                    for i in run.indices {
                        let glyph = run[i]
                        let r = glyph.typographicBounds.rect.offsetBy(dx: origin.x, dy: origin.y)
                        let d = hypot(max(r.minX - point.x, 0, point.x - r.maxX), dy)
                        if d <= reach, best.map({ d < $0.distance }) ?? true, let c = glyph.characterIndices.first {
                            best = (LookupGeometry.offset(c), d)
                        }
                    }
                }
            }
        }
        return best?.index
    }
}

/// One block's links, pressable: where its glyphs are (read as word lookup reads them, local positions only, so
/// scrolling does not run it again), and a long press that takes only a touch that lands on a link.
private struct LinkPressReader: ViewModifier {
    let menu: MessageMenu
    let words: LookupSource
    @State private var glyphs = LookupGlyphs()
    @Environment(\.openURL) private var openURL

    func body(content: Content) -> some View {
        content
            .backgroundPreferenceValue(Text.LayoutKey.self) { layouts in
                GeometryReader { geo in
                    let placed = PlacedLayouts(layouts.map { (geo[$0.origin], $0.layout) })
                    Color.clear.onChange(of: placed, initial: true) { _, new in glyphs.placed = new.items }
                }
            }
            .gesture(LinkLongPress(hit: { [glyphs, words] in LinkPressHit.find(at: $0, in: glyphs.placed, words: words) },
                                   pressed: pressed, changed: menu.pressChanged))
    }

    /// Lifts the address: `offset` takes the block's points to the window's.
    private func pressed(_ hit: LinkPressHit, offset: CGVector) {
        Haptics.tap()
        let open = openURL, url = hit.url
        let first = (hit.rects.first ?? .zero).offsetBy(dx: offset.dx, dy: offset.dy)
        withAnimation(Theme.Motion.state) {
            menu.link = LinkLift(url: url, words: hit.words, rect: first) { open(url) }
        }
    }
}

/// A long press on a link of a block. It fails as soon as the finger lands anywhere but on a link, so nothing waits
/// for it there; on a link, the message's long press (and any other around it) waits for it, and it takes the press.
private struct LinkLongPress: UIGestureRecognizerRepresentable {
    var hit: (CGPoint) -> LinkPressHit?
    var pressed: (LinkPressHit, CGVector) -> Void
    var changed: (UIGestureRecognizer.State) -> Void

    final class Recognizer: UILongPressGestureRecognizer {
        /// Whether a touch at this point (in the window) is on a link.
        var onLink: (CGPoint) -> Bool = { _ in false }

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
            super.touchesBegan(touches, with: event)
            guard state == .possible else { return }
            guard touches.count == 1, let touch = touches.first, onLink(touch.location(in: nil)) else {
                state = .failed
                return
            }
        }

        // The message's long press, the lifted copy's and the list's wait for this one: off a link it has failed already.
        override func shouldBeRequiredToFail(by other: UIGestureRecognizer) -> Bool {
            (other is UILongPressGestureRecognizer && !(other is Recognizer)) || super.shouldBeRequiredToFail(by: other)
        }
    }

    final class Coordinator {
        let converter: UIGestureRecognizerRepresentableCoordinateSpaceConverter
        var hit: (CGPoint) -> LinkPressHit? = { _ in nil }
        init(converter: UIGestureRecognizerRepresentableCoordinateSpaceConverter) { self.converter = converter }
        func onLink(_ global: CGPoint) -> Bool { hit(converter.convert(globalPoint: global)) != nil }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator(converter: converter) }

    func makeUIGestureRecognizer(context: Context) -> Recognizer {
        let g = Recognizer()
        g.minimumPressDuration = LongPressAt.duration
        context.coordinator.hit = hit
        g.onLink = { [weak coordinator = context.coordinator] in coordinator?.onLink($0) ?? false }
        return g
    }

    func updateUIGestureRecognizer(_ recognizer: Recognizer, context: Context) {
        context.coordinator.hit = hit
    }

    func handleUIGestureRecognizerAction(_ recognizer: Recognizer, context: Context) {
        changed(recognizer.state)
        guard recognizer.state == .began else { return }
        let local = context.converter.localLocation
        guard let found = hit(local) else { return }
        let global = context.converter.location(in: .global)
        pressed(found, CGVector(dx: global.x - local.x, dy: global.y - local.y))
    }
}

/// The pressed link's layer (#26211): the dimmed chat, the address lifted where the link was, its actions under it.
struct LinkLiftView: View {
    var link: LinkLift
    var menu: MessageMenu
    /// The layer's frame, global.
    var space: CGRect

    var body: some View {
        ZStack(alignment: .topLeading) {
            LiftBackdrop(tap: { menu.close() }, close: { menu.close() })
            LinkLiftPlacement(link: link.rect.offsetBy(dx: -space.minX, dy: -space.minY), bounds: LiftBackdrop.safeBounds(in: space)) {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    address
                    actions
                }
                // Interface, not reading content: capped as menus are (DESIGN_SYSTEM.md 6.2).
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .transition(.scale(scale: 0.9, anchor: .topLeading).combined(with: .opacity))
            }
        }
        .accessibilityAddTraits(.isModal)
        .accessibilityAction(.escape) { menu.close() }
    }

    private var address: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let m = link.mismatch {
                Label {
                    Text("The text says \(m.said), but this opens \(m.opens).")
                } icon: {
                    ThemedIcon(Theme.Icon.error)
                }
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(Theme.cautionText)
                .padding(Theme.Space.s)
                .background(Theme.Lift.linkCautionWash, in: .rect(cornerRadius: Theme.Radius.badge, style: .continuous))
            }
            Text(addressText)
                .font(Theme.Font.body)
                .lineLimit(Theme.Lift.linkAddressLines)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.s)
        .liftBarSurface()
        // One element: the caution, then the address, read as they show.
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("link-press-address")
    }

    /// The host in the words' own ink and bold, before and after it the quieter ink; the host first, so the line limit
    /// only ever cuts the end (K3).
    private var addressText: AttributedString {
        guard let a = link.address else { return AttributedString(link.url.absoluteString) }
        var scheme = AttributedString(a.scheme)
        scheme.foregroundColor = .secondary
        var host = AttributedString(a.host)
        host.font = Theme.Font.bodyStrong
        host.foregroundColor = .primary
        var rest = AttributedString(a.rest)
        rest.foregroundColor = .secondary
        return scheme + host + rest
    }

    private var actions: some View {
        // A computer's localhost page means nothing to Safari or another app (the link card hides them too).
        let local = PortLinks.link(link.url) != nil
        return VStack(spacing: Theme.Space.flush) {
            row(String(localized: "Open"), Theme.Icon.open, id: "link-press-open") { link.open() }
            if !local {
                Divider()
                row(String(localized: "Open in Safari"), Theme.Icon.safari, id: "link-press-safari") { UIApplication.shared.open(link.url) }
            }
            Divider()
            row(String(localized: "Copy Link"), Theme.Icon.link, id: "link-press-copy") {
                UIPasteboard.general.url = link.url
                Haptics.success()
            }
            if !local {
                Divider()
                row(String(localized: "Share"), Theme.Icon.share, id: "link-press-share") { [url = link.url, rect = link.rect] in
                    LinkShare.present(url, from: rect)
                }
            }
        }
        .frame(width: Theme.Lift.linkMenuWidth)
        .liftBarSurface()
    }

    private func row(_ title: String, _ symbol: String, id: String, perform: @escaping () -> Void) -> some View {
        Button {
            menu.close()
            perform()
        } label: {
            HStack(spacing: Theme.Space.s) {
                Text(title).font(Theme.Font.body).lineLimit(1).minimumScaleFactor(0.8)
                Spacer(minLength: Theme.Space.flush)
                ThemedIcon(symbol).font(Theme.Font.body).scaledFrame(width: Theme.Size.iconS, height: Theme.Size.iconS)
            }
            .padding(.horizontal, Theme.Space.l)
            .frame(minHeight: Theme.Size.tapTarget)
            .foregroundStyle(.primary)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityShowsLargeContentViewer { ThemedIcon(symbol); Text(title) }
        .accessibilityIdentifier(id)
    }
}

/// Puts the address and its menu where the link was: the address's words over the link's, inside the screen's safe
/// area, moved up as far as the menu needs to fit under it.
private struct LinkLiftPlacement: Layout {
    var link: CGRect
    var bounds: CGRect

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        proposal.replacingUnspecifiedDimensions()
    }

    func placeSubviews(in rect: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let s = subviews.first else { return }
        let margin = Theme.Space.s
        let size = s.sizeThatFits(ProposedViewSize(width: max(bounds.width - 2 * margin, 0), height: nil))
        let x = min(max(link.minX - Theme.Space.m, bounds.minX + margin), bounds.maxX - margin - size.width)
        let y = max(min(link.minY - Theme.Space.s, bounds.maxY - margin - size.height), bounds.minY + margin)
        s.place(at: CGPoint(x: rect.minX + x, y: rect.minY + y), anchor: .topLeading, proposal: ProposedViewSize(size))
    }
}

/// Share for a pressed link: the system's share sheet over the page, from where the link was (an iPad's popover).
enum LinkShare {
    @MainActor static func present(_ url: URL, from rect: CGRect) {
        guard let window = TextLookupMenu.pageWindow(), var top = window.rootViewController else { return }
        while let shown = top.presentedViewController, !shown.isBeingDismissed { top = shown }
        let sheet = UIActivityViewController(activityItems: [url], applicationActivities: nil)
        sheet.popoverPresentationController?.sourceView = window
        sheet.popoverPresentationController?.sourceRect = rect
        top.present(sheet, animated: true)
    }
}
#endif
