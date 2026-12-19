import MarkdownUI
import PersonaKit
import Photos
import SwiftUI
import UIKit

/// The chat's presentation stays above the lifecycle stages that change as the transcript streams.
struct ChatImagePresentation: ViewModifier {
    @Binding var viewing: ImageViewing?
    var zoom: Namespace.ID
    var attach: (UIImage) -> Void

    func body(content: Content) -> some View {
        content.fullScreenCover(item: $viewing) { viewing in
            Group {
                if let items = viewing.viewed {
                    ImageViewer(items: items, index: viewing.index, attach: attach)
                } else {
                    ImageViewer(images: viewing.images, index: viewing.index, conversation: viewing.conversation, attach: attach)
                }
            }
            .navigationTransition(.zoom(sourceID: viewing.source, in: zoom))
        }
    }
}

/// An image the viewer shows: its bytes, a picture file on a machine, or
/// a Feishu image (a hub path or a web URL, through `LarkMedia`). `title` / `detail` are the two lines of the top bar
/// (a name; where it came from, its size); Copy Path / Open in Files when it is a file.
struct ViewerImage: Identifiable, Hashable {
    var payload: ImagePayload?
    var file: FileRef?
    /// Bytes already held by a file preview.
    var bytes: Data?
    /// The thumbnail already drawn by the chat, while the selected file downloads.
    var placeholder: UIImage?
    /// A reply's machine-local image: read in full through ChatImageLoader, not a path-only FileThumbnails entry.
    var download: FileRef?
    var url: String?
    var title: String?
    var detail: String?
    var id: String {
        if let download { return "download:" + download.machineRef.path + ":" + (download.cwd ?? "") + ":" + download.path }
        return payload?.identity ?? file.map { "file:" + $0.id } ?? url.map { "url:" + $0 } ?? ""
    }

    /// Width × height in pixels when known before decoding.
    var pixelSize: String? {
        guard let w = payload?.width, let h = payload?.height else { return nil }
        return "\(w)×\(h)"
    }
}

/// The one full-screen image viewer of the app (docs/apple/ios.md「Information architecture」), as Photos shows a picture: a round back
/// button, the title in a capsule and a ⋯ menu on top; a strip of thumbnails when there are several, then Share · the
/// main actions in a capsule (Save, Markup, Info) · Copy at the bottom. The page's own color behind it; a tap hides the
/// bars and the backdrop turns black. Pinch / double-tap zoom, swipe between images, pull down to close (the picture
/// follows the finger and shrinks, the backdrop fades). Every place that opens a picture large opens this.
struct ImageViewer: View {
    var images: [ViewerImage]
    @State var index: Int
    private let closeID: String
    /// Where an edited image goes (the chat's composer); nil hides Markup.
    var attach: ((UIImage) -> Void)? = nil
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var presentation: ViewerPresentation?
    @State private var closeAfterEditing = false
    @State private var decoded: [Int: UIImage] = [:]
    /// Retain the selected original, with only previews kept for the other file-backed pages.
    @State private var original: (index: Int, image: UIImage)?
    /// Pages whose last load gave no picture: they say so, with Retry, instead of spinning on (#182). Not loaded again
    /// until Retry.
    @State private var failed: Set<Int> = []
    @State private var failureReasons: [Int: String] = [:]
    @State private var chrome = true
    /// How far a pull-down has gone, 0…1: the backdrop and the bars fade with it.
    @State private var pull: CGFloat = 0
    @State private var saving = false
    @State private var showInfo = false
    /// The pictures being decoded; not observed (nothing draws from it).
    @State private var loading = Loading()
    /// Where the bars and the page are, for a zoomed picture to scroll clear of the bars (#18225).
    @State private var cover = BarsCover()

    /// Opens at `tapped` within the whole conversation when it is there, else within `local`.
    init(images local: [ImagePayload], index: Int, conversation: [ImagePayload] = [], closeID: String = "viewer-close",
         attach: ((UIImage) -> Void)? = nil) {
        let tapped = local.indices.contains(index) ? local[index] : nil
        if let tapped, let at = conversation.firstIndex(where: { $0.identity == tapped.identity }) {
            images = conversation.map { ViewerImage(payload: $0) }
            _index = State(initialValue: at)
        } else {
            images = local.map { ViewerImage(payload: $0) }
            _index = State(initialValue: local.indices.contains(index) ? index : 0)
        }
        self.closeID = closeID
        self.attach = attach
    }

    /// These images (a turn's, `ViewedImagesRow`), with their titles and files.
    init(items: [ViewerImage], index: Int, closeID: String = "viewer-close", attach: ((UIImage) -> Void)? = nil) {
        images = items
        _index = State(initialValue: items.indices.contains(index) ? index : 0)
        if items.indices.contains(index), let placeholder = items[index].placeholder {
            _decoded = State(initialValue: [index: placeholder])
        }
        self.closeID = closeID
        self.attach = attach
    }

    /// Feishu images by URL (messages, cards, Moments, documents).
    init(urls: [String], index: Int) {
        self.init(items: urls.map { ViewerImage(url: $0) }, index: index)
    }

    private var current: ViewerImage? { images.indices.contains(index) ? images[index] : nil }
    private var currentImage: UIImage? { original?.index == index ? original?.image : decoded[index] }
    private var pixelSize: String? { currentImage.map(Self.pixels) ?? current?.pixelSize }
    private var pageImages: [Int: UIImage] {
        guard let original else { return decoded }
        return decoded.merging([original.index: original.image]) { _, full in full }
    }
    /// The bars and the page's own backdrop: on a page that did not load they stay, whatever a tap did, so its words
    /// read and Close is there (a failed page has no picture to pull down).
    private var showsChrome: Bool { chrome || failed.contains(index) }
    /// The bars: shown, and not while the picture is being pulled away.
    private var barsOpacity: Double { showsChrome ? Double(max(0, 1 - pull * 3)) : 0 }
    private var chromeInteractive: Bool { showsChrome && pull == 0 && presentation == nil }
    private var chromeMotion: Animation { reduceMotion ? Theme.Motion.tabFade : Theme.Motion.state }

    /// What covers the page's edges: the bars while they are shown (a little clear of them), else only the status bar
    /// and the Home indicator. A zoomed picture scrolls clear of it, so every edge of it can be brought into view; it
    /// used to stop at the screen's edges, its top under the status bar and the bars (#18225).
    private var obscured: ZoomInsets {
        let safe = cover.safeArea
        let side = max(safe.leading, safe.trailing)
        var insets = ZoomInsets(top: safe.top, left: side, bottom: safe.bottom, right: side)
        guard showsChrome, cover.page.height > 0 else { return insets }
        // The page draws past the safe area (`ignoresSafeArea`); its measured frame is the safe part of it.
        let top = cover.page.minY - safe.top, bottom = cover.page.maxY + safe.bottom
        if cover.topBarBottom > top { insets.top = max(insets.top, cover.topBarBottom - top + Theme.Space.s) }
        if cover.bottomBarsTop > top, cover.bottomBarsTop < bottom { insets.bottom = max(insets.bottom, bottom - cover.bottomBarsTop + Theme.Space.s) }
        return insets
    }

    var body: some View {
        ZStack {
            (showsChrome ? Theme.Viewer.canvas : Theme.Viewer.immersive)
                .opacity(Double(1 - pull))
                .ignoresSafeArea()
                .animation(chromeMotion, value: showsChrome)
                .sheet(item: fileSheet) { FileViewer(ref: $0) }
            pager
                .allowsHitTesting(presentation == nil)
                .accessibilityHidden(presentation != nil)
            chromeBars
                .opacity(barsOpacity)
                .allowsHitTesting(chromeInteractive)
                .accessibilityHidden(!chromeInteractive)
                .animation(chromeMotion, value: showsChrome)
        }
        .coordinateSpace(.named(BarsCover.space))
        .fullScreenCover(item: editorCover, onDismiss: {
            if closeAfterEditing { dismiss() }
        }) { target in
            ImageEditor(EditedImage(source: target.image), doneTitle: String(localized: "Add to Message")) { edited in
                attach?(edited.result)
                Haptics.success()
                AppModel.shared.toast = Toast(String(localized: "Added to the message. Add a few words and send."), style: .success)
                closeAfterEditing = true
            }
        }
        // The viewer's own pull-down closes it (the system's zoom-transition drag would fight the zoomed picture's pan).
        .interactiveDismissDisabled()
        .statusBarHidden(!showsChrome)
        .persistentSystemOverlays(showsChrome ? .automatic : .hidden)
        #if DEBUG
        // Screenshots: `-showViewerChromeHidden YES` opens with the bars hidden, `-showViewerInfo YES` with Info open.
        .task {
            if UserDefaults.standard.bool(forKey: "showViewerChromeHidden") { try? await Task.sleep(for: .seconds(1)); chrome = false }
            if UserDefaults.standard.bool(forKey: "showViewerInfo") { try? await Task.sleep(for: .seconds(1)); showInfo = true }
        }
        #endif
    }

    // Each presentation has a stable anchor and both are driven by one route.
    private var fileSheet: Binding<FileRef?> {
        Binding {
            if case .file(let ref) = presentation { return ref }
            return nil
        } set: { value in
            if value == nil, case .file = presentation { presentation = nil }
        }
    }

    private var editorCover: Binding<ViewerEditTarget?> {
        Binding {
            if case .editor(let image) = presentation { return ViewerEditTarget(image: image) }
            return nil
        } set: { value in
            if value == nil, case .editor = presentation { presentation = nil }
        }
    }

    // MARK: Pages

    @ViewBuilder private var pager: some View {
        // UIKit pages the pictures: a page-style TabView stopped between two pages now and then (#5678, ImagePager.swift).
        ImagePagerView(count: images.count, images: pageImages, index: $index,
                       onTap: toggleChrome,
                       onPull: { pull = $0 },
                       onPullEnd: { close in
                           if close { dismiss() } else { withAnimation(chromeMotion) { pull = 0 } }
                       },
                       onNeed: { i in Task { await load(i) } },
                       failed: failed,
                       // On the black backdrop (a neighbour seen mid-swipe while the bars are hidden) its words go light.
                       failure: { i in AnyView(notLoaded(i).environment(\.colorScheme, showsChrome ? colorScheme : .dark)) },
                       obscured: obscured,
                       barsHidden: !showsChrome,
                       presentsSheet: presentation != nil)
            .ignoresSafeArea()
            .onGeometryChange(for: BarsCover.Page.self) { BarsCover.Page(frame: $0.frame(in: .named(BarsCover.space)), safeArea: $0.safeAreaInsets) } action: {
                cover.page = $0.frame
                cover.safeArea = $0.safeArea
            }
            // The one it opens on and the ones either side, before a swipe brings them on.
            .task(id: index) {
                for i in [index, index + 1, index - 1] { await load(i) }
            }
            .task(id: index) { await loadOriginal(index) }
    }

    /// Decodes picture `i` once (a page asking again while it loads waits for nothing).
    private func load(_ i: Int) async {
        guard images.indices.contains(i), decoded[i] == nil, !failed.contains(i),
              !loading.missingPreviews.contains(i), !loading.ids.contains(i) else { return }
        loading.ids.insert(i)
        defer { loading.ids.remove(i) }
        await decode(i)
        #if DEBUG // `-openEditor YES`: straight into the editor (screenshots)
        if i == index, attach != nil, UserDefaults.standard.bool(forKey: "openEditor"), let image = currentImage {
            presentation = .editor(image)
        }
        #endif
    }

    /// A page whose picture did not come: said so, with Retry when loading again can bring it. One fetched from the hub
    /// or the web can; bytes already here that do not decode, or a file's thumbnail (`FileThumbnails` keeps its
    /// failures for the session), would only fail again. The bars stay while it is the page shown (`showsChrome`).
    private func notLoaded(_ i: Int) -> some View {
        let item = images[i]
        let again = item.download != nil || (item.payload.map { $0.ref != nil } ?? (item.url != nil))
        let retry: (title: String, run: () -> Void)? = again
            ? (title: String(localized: "Retry [Components b8784c]"), run: { self.retry(i) }) : nil
        let message = failureReasons[i] ?? (again ? String(localized: "Couldn't get this image. Tap Retry to try again.")
            : item.payload == nil && item.file != nil ? String(localized: "Couldn't get a preview of this image. Use Open in Files in the ⋯ menu.")
            : String(localized: "This image's data can't be opened"))
        return EmptyStateView(symbol: Theme.Icon.error, title: String(localized: "Image didn't load"), message: message, action: retry,
                              tint: Theme.caution)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityIdentifier("viewer-not-loaded-\(i)")
    }

    /// Retry on a page that did not load: its load runs again.
    private func retry(_ i: Int) {
        failed.remove(i)
        failureReasons[i] = nil
        loading.missingPreviews.remove(i)
        Task {
            await load(i)
            if index == i { await loadOriginal(i) }
        }
    }

    private func toggleChrome() {
        chrome.toggle()
    }

    // MARK: Bars

    private var chromeBars: some View {
        VStack(spacing: 0) {
            topBar
                .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named(BarsCover.space)).maxY } action: { cover.topBarBottom = $0 }
            Spacer(minLength: 0)
            VStack(spacing: Theme.Space.m) {
                if images.count > 1 { ViewerThumbStrip(images: images, index: $index) }
                bottomBar
            }
            .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named(BarsCover.space)).minY } action: { cover.bottomBarsTop = $0 }
        }
        .padding(.vertical, Theme.Space.s)
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge) // the bars must fit an iPhone SE's width
    }

    private var topBar: some View {
        ViewerTopBar {
            // ✕, as the share card's viewer and every presented page (#9653); ‹ is for a page that was pushed.
            Button { dismiss() } label: { ViewerIcon(symbol: Theme.Icon.close) }
                .viewerRound()
                .accessibilityLabel("Close")
                .accessibilityIdentifier(closeID)
                .keyboardShortcut(.cancelAction)
        } center: {
            titleCapsule
        } trailing: {
            moreMenu
        }
    }

    private var titleCapsule: some View {
        let title = current?.title ?? String(localized: "images")
        let detail = detailLine
        return VStack(spacing: 0) {
            Text(title).font(Theme.Font.secondaryStrong).lineLimit(1).truncationMode(.middle)
            if let detail {
                Text(detail).font(Theme.Font.label.monospacedDigit()).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
            }
        }
        .padding(.horizontal, Theme.Space.l)
        .scaledFrame(minHeight: Theme.Size.tapTarget)
        .chromeSurface(in: Capsule())
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("viewer-title")
    }

    /// 「9 / 20 · Studio」「480×300」: the position when there are several, and what the item says or its size.
    private var detailLine: String? {
        var parts: [String] = []
        if images.count > 1 { parts.append("\(index + 1) / \(images.count)") }
        if let d = current?.detail, current?.file == nil {
            parts.append(d)
        } else if let pixelSize {
            parts.append(pixelSize)
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private var moreMenu: some View {
        Menu {
            if let img = currentImage {
                Button { copy(img) } label: { Label("Copy Image", systemImage: Theme.Icon.copy) }
                if attach != nil {
                    Button { presentation = .editor(img) } label: { Label("Mark Up and Add to Message", systemImage: Theme.Icon.markup) }
                }
            }
            if let file = current?.file {
                Button {
                    UIPasteboard.general.string = file.path
                    Haptics.success()
                    AppModel.shared.toast = Toast(String(localized: "Path copied"), style: .success)
                } label: { Label("Copy Path", systemImage: Theme.Icon.copy) }
                Button { presentation = .file(file) } label: { Label("Open in Files", systemImage: Theme.Icon.folder) }
            }
            Button { showInfo = true } label: { Label("Messages [Image Viewer e70286]", systemImage: Theme.Icon.info) }
        } label: { ViewerIcon(symbol: Theme.Icon.more) }
            .labelOnlyMenu()
            .viewerRound()
            .accessibilityLabel("More")
            .accessibilityIdentifier("viewer-more")
    }

    private var bottomBar: some View {
        ViewerBottomBar {
            shareButton
        } actions: {
            Button { Task { await save() } } label: { ViewerIcon(symbol: Theme.Icon.save) }
                .disabled(saving || currentImage == nil)
                .accessibilityLabel(saving ? String(localized: "Saving [Image Viewer a1a172]") : String(localized: "Save"))
            if attach != nil {
                Button { if let currentImage { presentation = .editor(currentImage) } } label: { ViewerIcon(symbol: Theme.Icon.markup) }
                    .disabled(currentImage == nil)
                    .accessibilityLabel("Markup")
            }
            Button { showInfo = true } label: { ViewerIcon(symbol: Theme.Icon.info) }
                .accessibilityLabel("Messages [Image Viewer e70286]")
                .accessibilityIdentifier("viewer-info-button")
                .popover(isPresented: $showInfo) { info.presentationCompactAdaptation(.popover) }
        } trailing: {
            Button { if let img = currentImage { copy(img) } } label: { ViewerIcon(symbol: Theme.Icon.copy) }
                .disabled(currentImage == nil)
                .accessibilityLabel("Copy [Readiness Views d37380]")
        }
    }

    @ViewBuilder private var shareButton: some View {
        if let img = currentImage {
            ShareLink(item: Image(uiImage: img), preview: SharePreview(current?.title ?? String(localized: "images"), image: Image(uiImage: img))) {
                ViewerIcon(symbol: Theme.Icon.share)
            }
            .accessibilityLabel("Share")
        } else {
            ViewerIcon(symbol: Theme.Icon.share, enabled: false)
                .accessibilityLabel("Share")
                .accessibilityAddTraits(.isButton)
        }
    }

    /// Info: the picture's name, size and where it is.
    private var info: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text(current?.title ?? String(localized: "images")).font(Theme.Font.heading).lineLimit(2)
            if let pixelSize { infoRow(String(localized: "Size [Image Viewer 246df7]"), pixelSize) }
            if original?.index != index {
                if let bytes = current?.payload?.size { infoRow(String(localized: "Size [Image Viewer 50db74]"), Int64(bytes).storageText) }
                if let mime = current?.payload?.mime, !mime.isEmpty { infoRow(String(localized: "Format"), mime) }
            }
            if let d = current?.detail { infoRow(String(localized: "Source"), d) }
            if let f = current?.file { infoRow(String(localized: "Path"), f.path) }
        }
        .padding(Theme.Space.l)
        .scaledFrame(minWidth: Theme.Size.box240, alignment: .leading)
        .accessibilityIdentifier("viewer-info")
    }

    private func infoRow(_ key: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.m) {
            Text(key).font(Theme.Font.caption).foregroundStyle(.secondary)
            Spacer(minLength: Theme.Space.m)
            Text(value).font(Theme.Font.caption).multilineTextAlignment(.trailing).lineLimit(3).textSelection(.enabled)
        }
    }

    // MARK: Actions

    static func pixels(_ img: UIImage) -> String {
        "\(Int(img.size.width * img.scale))×\(Int(img.size.height * img.scale))"
    }

    private func copy(_ img: UIImage) {
        UIPasteboard.general.image = img
        Haptics.success()
        AppModel.shared.toast = Toast(String(localized: "Image copied"), style: .success)
    }

    private func decode(_ i: Int) async {
        guard decoded[i] == nil, images.indices.contains(i) else { return }
        #if DEBUG // `-showViewerDecodeDelay`: legacy stress; `-showViewerDecodeDuringPan`: an event-driven gate.
        let delay = UserDefaults.standard.double(forKey: "showViewerDecodeDelay")
        if delay > 0 { try? await Task.sleep(for: .seconds(delay)) }
        await ImagePagingProbe.shared.beforeDecode(i)
        #endif
        do {
            let image = try await ViewerLoader.preview(images[i], side: nil)
            guard !Task.isCancelled else { return }
            #if DEBUG && (os(iOS) || os(visionOS))
            ImagePagingProbe.shared.decoded(i, image: image)
            #endif
            if let image {
                decoded[i] = image
            } else if images[i].file != nil {
                loading.missingPreviews.insert(i)
                if loading.missingOriginals.contains(i) { failed.insert(i) }
            } else {
                failed.insert(i)
            }
        } catch {
            guard !Task.isCancelled else { return }
            failed.insert(i)
            failureReasons[i] = error.shown
        }
    }

    /// Only the selected page downloads its original. A failed download leaves the decoded preview in place.
    private func loadOriginal(_ i: Int) async {
        guard !Task.isCancelled, images.indices.contains(i), i == index, original?.index != i else { return }
        original = nil
        guard let file = images[i].file, images[i].download == nil else { return }
        let image = try? await ChatImageLoader.image(file, side: nil)
        guard !Task.isCancelled, i == index else { return }
        if let image {
            original = (i, image)
            failed.remove(i)
            loading.missingOriginals.remove(i)
        } else {
            loading.missingOriginals.insert(i)
            if loading.missingPreviews.contains(i) { failed.insert(i) }
        }
    }

    private func save() async {
        guard let img = currentImage else { return }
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
            try await PHPhotoLibrary.shared().performChanges { @Sendable in PHAssetChangeRequest.creationRequestForAsset(from: img) }
            Haptics.success()
            AppModel.shared.toast = Toast(String(localized: "Saved to Photos"), style: .success)
        } catch {
            Haptics.error()
            if !error.isCancellation { AppModel.shared.toast = Toast(String(localized: "Couldn't save: \(error.localizedDescription) [Image Viewer fcc6eb]"), style: .error) }
        }
    }
}

/// Loads the image already available or its thumbnail. The selected page upgrades machine files separately.
enum ViewerLoader {
    @MainActor static func preview(_ item: ViewerImage, side: CGFloat?) async throws -> UIImage? {
        if let bytes = item.bytes { return await ChatImageLoader.decode(bytes, side: side) }
        if let p = item.payload, let image = await ChatImageLoader.image(p, side: side) { return image }
        if let url = item.url {
            if let side { return await LarkMedia.shared.image(url, size: url.hasPrefix("/") ? larkThumbEdge(points: side / 3) : nil, maxPixel: side) }
            return await LarkMedia.shared.image(url, maxPixel: 4096)
        }
        if let f = item.download {
            // Reply-local files use the same complete download and cwd-aware cache as their thumbnails.
            return try await ChatImageLoader.image(f, side: side)
        }
        if let f = item.file, AppModel.shared.features(f.group).contains("file_thumb"), let api = AppModel.shared.api(f.group) {
            // The node's thumbnail also covers a missing or undecodable tool result.
            return await FileThumbnails.shared.thumbnail(f, size: 0, modified: nil, side: min(side ?? 1024, 1024), scale: 1, api: api)
        }
        return nil
    }
}

/// The thumbnails under a picture when there are several, as Photos has them: the current one wider, a tap moves to
/// it. Centered when they fit, otherwise a strip that scrolls sideways and follows the swipes.
private struct ViewerThumbStrip: View {
    var images: [ViewerImage]
    @Binding var index: Int
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var selectionMotion: Animation? { reduceMotion ? nil : Theme.Motion.state }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            thumbs.padding(.horizontal, Theme.Space.page)
            ScrollViewReader { proxy in
                ScrollView(.horizontal) { thumbs }
                    .scrollIndicators(.hidden)
                    .contentMargins(.horizontal, Theme.Space.page, for: .scrollContent)
                    .onAppear { proxy.scrollTo(index, anchor: .center) }
                    .onChange(of: index) { _, i in withAnimation(selectionMotion) { proxy.scrollTo(i, anchor: .center) } }
            }
        }
        .accessibilityIdentifier("viewer-thumbs")
    }

    private var thumbs: some View {
        HStack(spacing: Theme.Space.xxs) {
            ForEach(images.indices, id: \.self) { i in
                Button {
                    Haptics.tap()
                    withAnimation(selectionMotion) { index = i }
                } label: {
                    ViewerThumb(item: images[i])
                        .scaledFrame(width: i == index ? Theme.Size.avatarXL : Theme.Size.wellS, height: Theme.Size.wellXL)
                        .clipped()
                        .padding(.horizontal, i == index ? Theme.Space.xs : 0)
                }
                .buttonStyle(.plain)
                .id(i)
                .accessibilityLabel("Image \(i + 1) [Image Viewer 73d641]")
                .accessibilityAddTraits(i == index ? .isSelected : [])
            }
        }
        .animation(selectionMotion, value: index)
    }
}

private struct ViewerThumb: View {
    var item: ViewerImage
    @State private var picture: UIImage?

    var body: some View {
        Theme.Fill.chip
            .overlay {
                if let picture { Image(uiImage: picture).resizable().scaledToFill() }
            }
            .task(id: item.id) { picture = try? await ViewerLoader.preview(item, side: 120) }
    }
}

private final class Loading {
    var ids: Set<Int> = []
    var missingPreviews: Set<Int> = []
    var missingOriginals: Set<Int> = []
}

/// Where the viewer's bars and its page are, measured alike in the viewer's own coordinate space (`space`): the top
/// bar's bottom edge, the bottom bars' top edge (the thumbnails, else the bottom bar), the page as laid out (the safe
/// part of the screen; it draws past it), and the safe area at its edges.
nonisolated private struct BarsCover: Equatable, Sendable {
    static let space = "image-viewer"

    struct Page: Equatable, Sendable {
        var frame: CGRect
        var safeArea: EdgeInsets
    }

    var topBarBottom: CGFloat = 0
    var bottomBarsTop: CGFloat = 0
    var page: CGRect = .zero
    var safeArea = EdgeInsets()
}

private enum ViewerPresentation {
    case file(FileRef)
    case editor(UIImage)
}

private struct ViewerEditTarget: Identifiable {
    let image: UIImage
    var id: ObjectIdentifier { ObjectIdentifier(image) }
}
