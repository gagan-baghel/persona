import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// Whether the clipboard holds unconsumed content the composer can offer inline: queried solely with prompt-free
/// metadata (`hasImages`, `hasStrings`, `hasURLs`, `changeCount`) off the main actor so iOS never shows an "Allow
/// Paste" alert passively. A copy made while the app is in the background is seen when it comes back.
@MainActor @Observable final class PasteboardImages {
    nonisolated enum Offer: Equatable, Sendable {
        case image
        case text
    }

    nonisolated struct Snapshot: Sendable {
        var hasImages: Bool
        var hasText: Bool = false
        var changeCount: Int?
        var retry = false

        var offer: Offer? {
            if hasImages { return .image }
            if hasText { return .text }
            return nil
        }
    }
    typealias Reader = @Sendable () -> Snapshot
    typealias ChangeCountReader = @Sendable () -> Int

    static let shared = PasteboardImages(center: .default, read: PasteboardImages.readSnapshot)

    private(set) var offer: Offer?
    var offered: Bool { offer != nil }
    /// The clipboard's `changeCount` taken or dismissed: the same copy is offered once.
    @ObservationIgnored private var handled = -1
    /// The copy which produced the current offer.
    private(set) var offerCount: Int?
    @ObservationIgnored private var observers: [NSObjectProtocol] = []
    @ObservationIgnored private let reader: Reader
    @ObservationIgnored private let changeCountReader: ChangeCountReader
    /// One read at a time. A notification while it runs requests exactly one trailing read.
    @ObservationIgnored private var readTask: Task<Void, Never>?
    @ObservationIgnored private var dirty = false

    init(center: NotificationCenter, read: @escaping Reader,
         changeCount: @escaping ChangeCountReader = { UIPasteboard.general.changeCount }) {
        reader = read
        changeCountReader = changeCount
        for name in [UIPasteboard.changedNotification, UIApplication.didBecomeActiveNotification] {
            observers.append(center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.refresh() }
            })
        }
        refresh()
    }

    func refresh() {
        if readTask != nil {
            dirty = true
            return
        }
        startRead()
    }

    /// The system paste control already handed over the current copy. Keep the synchronous metadata read on this
    /// explicit paste action so a delayed observer read cannot consume a newer copy that arrived afterwards.
    func take() {
        handled = changeCountReader()
        offer = nil
        offerCount = nil
        refresh()
    }

    /// Dismisses a specific presented offer without consuming a newer copy that arrived before the action ran.
    func dismiss(_ presentedCount: Int? = nil) {
        guard let presentedCount = presentedCount ?? offerCount, presentedCount == offerCount else { return }
        handled = presentedCount
        offer = nil
        offerCount = nil
        refresh()
    }

    #if DEBUG
    /// Tests await the current read and any trailing read requested while it was in flight.
    func idle() async {
        while let readTask { await readTask.value }
    }
    #endif

    /// Loads an image from a consent-bearing `NSItemProvider` handed over by `PasteButton`.
    nonisolated static func image(_ provider: NSItemProvider) async -> UIImage? {
        guard provider.canLoadObject(ofClass: UIImage.self) else { return nil }
        return await withCheckedContinuation { c in
            _ = provider.loadObject(ofClass: UIImage.self) { @Sendable object, _ in
                c.resume(returning: object as? UIImage)
            }
        }
    }

    /// Loads text or a URL string from consent-bearing `NSItemProvider`s handed over by `PasteButton`.
    nonisolated static func text(_ providers: [NSItemProvider]) async -> String? {
        for p in providers where p.canLoadObject(ofClass: String.self) {
            let value: String? = await withCheckedContinuation { c in
                _ = p.loadObject(ofClass: String.self) { @Sendable object, _ in
                    c.resume(returning: object as? String)
                }
            }
            if let value, !value.isEmpty { return value }
        }
        for p in providers where p.hasItemConformingToTypeIdentifier(UTType.url.identifier) {
            let value: String? = await withCheckedContinuation { c in
                _ = p.loadDataRepresentation(for: .url) { @Sendable data, _ in
                    c.resume(returning: data.flatMap { URL(dataRepresentation: $0, relativeTo: nil)?.absoluteString })
                }
            }
            if let value, !value.isEmpty { return value }
        }
        return nil
    }

    private func startRead() {
        dirty = false
        let reader = reader
        readTask = Task { @MainActor [weak self] in
            let snapshot = await Task.detached { reader() }.value
            self?.finishRead(snapshot)
        }
    }

    private func finishRead(_ snapshot: Snapshot) {
        readTask = nil
        if snapshot.retry || dirty {
            startRead()
            return
        }
        if let kind = snapshot.offer, let changeCount = snapshot.changeCount, changeCount != handled {
            offer = kind
            offerCount = changeCount
        } else {
            offer = nil
            offerCount = nil
        }
    }

    nonisolated static func readSnapshot() -> Snapshot {
        let board = UIPasteboard.general
        // A single count before and after metadata calls keeps a concurrent replacement from becoming a stale offer.
        // Only prompt-free metadata is queried here; content is never read until the system paste control delivers it.
        for _ in 0..<3 {
            let before = board.changeCount
            let hasImages = board.hasImages
            let hasText = !hasImages && (board.hasStrings || board.hasURLs)
            let after = board.changeCount
            if before == after {
                let hasOffer = hasImages || hasText
                return Snapshot(hasImages: hasImages, hasText: hasText, changeCount: hasOffer ? after : nil)
            }
        }
        return Snapshot(hasImages: false, hasText: false, changeCount: nil, retry: true)
    }
}

/// Inline placeholder for an empty composer text field: always draws the ordinary placeholder at the leading edge
/// (never colliding with the blinking insertion caret), and while focused with unconsumed clipboard content places a
/// compact capsule system `PasteButton` at the trailing edge so tapping counts as OS paste consent with no "Allow
/// Paste?" alert. Disappears immediately on typing or after pasting.
struct ComposerPastePlaceholder: View {
    var placeholder: String
    var focused: Bool
    var pasteText: (String) -> Void
    var pasteImage: ((UIImage) -> Void)?
    @State private var board = PasteboardImages.shared
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var activeOffer: PasteboardImages.Offer? {
        Self.activeOffer(focused: focused, offer: board.offer, supportsImage: pasteImage != nil)
    }

    var body: some View {
        HStack(alignment: .center, spacing: Theme.Space.s) {
            Text(placeholder)
                .font(Theme.Font.body)
                .foregroundStyle(.tertiary)
                .lineLimit(1)
                .minimumScaleFactor(0.5)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            if let offer = activeOffer {
                Spacer(minLength: Theme.Space.xs)
                pasteControl(offer)
                    .transition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .animation(reduceMotion ? nil : Theme.Motion.state, value: activeOffer)
    }

    @ViewBuilder private func pasteControl(_ offer: PasteboardImages.Offer) -> some View {
        HStack(alignment: .center, spacing: Theme.Space.xs) {
            if offer == .image {
                ThemedIcon(Theme.Icon.photo)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(Theme.accent)
                    .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                    .background(Theme.accentTint, in: .circle)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
            pasteButton(offer)
        }
        .fixedSize()
    }

    @ViewBuilder private func pasteButton(_ offer: PasteboardImages.Offer) -> some View {
        let button = PasteButton(supportedContentTypes: Self.supportedContentTypes(for: offer)) { providers in
            handlePaste(offer, providers: providers)
        }
        .controlSize(.small)
        .buttonBorderShape(.capsule)
        .tint(Theme.accent)
        .lineLimit(1)
        .accessibilityIdentifier(Self.accessibilityIdentifier(for: offer))
        .fixedSize()
        .id(offer)
        if offer == .image {
            button.labelStyle(.titleOnly)
        } else {
            button.labelStyle(.titleAndIcon)
        }
    }

    private func handlePaste(_ offer: PasteboardImages.Offer, providers: [NSItemProvider]) {
        Haptics.tap()
        // The system PasteButton already authorized and handed over the current copy.
        board.take()
        switch offer {
        case .text:
            Task { @MainActor in
                if let pasted = await PasteboardImages.text(providers) {
                    pasteText(pasted)
                }
            }
        case .image:
            guard let pasteImage else { return }
            let limit = ImageLimits.standard.perMessage + FileAttachments.most
            Task { @MainActor in
                for p in providers.prefix(limit) {
                    if let img = await PasteboardImages.image(p) { pasteImage(img) }
                }
            }
        }
    }
}

extension ComposerPastePlaceholder {
    /// Whether the inline paste capsule should be shown for the current focus, clipboard offer, and image handler.
    static func activeOffer(focused: Bool, offer: PasteboardImages.Offer?, supportsImage: Bool) -> PasteboardImages.Offer? {
        guard focused, let offer else { return nil }
        if offer == .image, !supportsImage { return nil }
        return offer
    }

    /// Stable accessibility identifier for UI tests (`PasteImageTests`).
    static func accessibilityIdentifier(for offer: PasteboardImages.Offer) -> String {
        offer == .image ? "composer-paste-image" : "composer-paste-text"
    }

    /// Content types requested from `PasteButton` for the active clipboard offer.
    static func supportedContentTypes(for offer: PasteboardImages.Offer) -> [UTType] {
        offer == .image ? [.image] : [.plainText, .url]
    }
}
