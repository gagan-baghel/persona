#if os(iOS)
import SafariServices
import SwiftUI
import UIKit

extension EnvironmentValues {
    /// Full-credential hub API scoped to the recording detail currently on screen (no `X-Persona-Manager` header,
    /// matching `/api/v1/kb/recordings/{id}`), used by nested artifact and photo views on read-only recording pages.
    @Entry var recordingMediaAPI: APIClient? = nil
}

/// Safe `http`/`https` URL wrapper for `.sheet(item:)` presenting `SFSafariViewController`.
struct ArtifactSafariTarget: Identifiable, Hashable {
    let url: URL
    var id: String { url.absoluteString }

    init?(url: URL) {
        guard let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https" else { return nil }
        self.url = url
    }
}

/// In-app Safari sheet for opening validated `http`/`https` shared material links.
struct ArtifactSafariSheet: UIViewControllerRepresentable {
    var url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController {
        let controller = SFSafariViewController(url: url)
        controller.dismissButtonStyle = .done
        controller.preferredControlTintColor = UIColor(Theme.accent)
        return controller
    }

    func updateUIViewController(_ uiViewController: SFSafariViewController, context: Context) {}
}

/// Thumbnail for a shared material image (`has_image == true`), downsampled off the main actor and cached in
/// `MeetingArtifacts`. Only becomes tappable to open the full-screen image viewer once the image has downloaded.
struct MeetingArtifactThumb: View {
    var recording: UUID
    var artifact: RecordingArtifact
    var api: APIClient? = nil
    var onOpen: (RecordingArtifact) -> Void

    private enum LoadState { case loading, loaded, failed }

    @Environment(\.recordingMediaAPI) private var envAPI
    @Environment(\.displayScale) private var scale
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var image: UIImage?
    @State private var loadState = LoadState.loading

    var body: some View {
        let side = Int((Theme.Recording.photoThumbSide * Theme.sizeScale(typeSize) * scale).rounded(.up))
        Group {
            if let image {
                Button { onOpen(artifact) } label: {
                    box {
                        Image(uiImage: image).resizable().scaledToFit()
                    }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(String(localized: "View shared image \(artifact.n) [Recording Artifact]"))
                .accessibilityAddTraits(.isImage)
                .accessibilityIdentifier("recording-artifact-image-\(artifact.n)")
            } else {
                box {
                    switch loadState {
                    case .loading:
                        ProgressView()
                    case .loaded, .failed:
                        ThemedIcon(Theme.Icon.brokenImage).font(Theme.Font.heading).foregroundStyle(.secondary)
                    }
                }
                .accessibilityHidden(true)
            }
        }
        .task(id: "\(recording.uuidString)|\(artifact.n)|\(side)") {
            loadState = .loading
            let loaded = await MeetingArtifacts.shared.thumbnail(recording, n: artifact.n, side: side, api: api ?? envAPI)
            image = loaded
            loadState = loaded != nil ? .loaded : .failed
        }
    }

    private func box<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        ZStack { content() }
            .scaledFrame(width: Theme.Recording.photoThumbSide, height: Theme.Recording.photoThumbSide)
            .background(Theme.Fill.well)
            .clipShape(.rect(cornerRadius: Theme.Radius.control, style: .continuous))
            .contentShape(.rect(cornerRadius: Theme.Radius.control, style: .continuous))
    }
}

/// Full-screen image viewer for a shared meeting artifact image, mirroring `MeetingPhotoViewer` and reusing `ImageViewer`.
struct MeetingArtifactViewer: View {
    var recording: UUID
    var artifact: RecordingArtifact
    var api: APIClient? = nil

    @Environment(\.dismiss) private var dismiss
    @Environment(\.recordingMediaAPI) private var envAPI
    @State private var image: ViewerImage?
    @State private var failed = false

    var body: some View {
        Group {
            if let image {
                ImageViewer(items: [image], index: 0)
            } else {
                Group {
                    if failed {
                        EmptyStateView(symbol: Theme.Icon.error, title: String(localized: "Image didn't load"),
                                       message: String(localized: "Couldn't get this image. Tap Retry to try again."),
                                       action: (title: String(localized: "Retry"), run: { failed = false }), tint: Theme.caution)
                    } else {
                        ProgressView()
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .themedGroupedPage()
                .overlay(alignment: .topLeading) {
                    RecordingCornerButton(kind: .close, identifier: "recording-artifact-viewer-done") { dismiss() }
                        .padding(.horizontal, Theme.Space.page)
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("recording-artifact-viewer")
        .task(id: failed) {
            guard !failed, image == nil else { return }
            await load()
        }
    }

    private func load() async {
        guard let data = await MeetingArtifacts.shared.data(recording, n: artifact.n, api: api ?? envAPI) else {
            failed = true
            return
        }
        let encoded = await Task.detached(priority: .userInitiated) { data.base64EncodedString() }.value
        let clock = RecordingFormat.clock(artifact.at)
        let mime = artifact.mime ?? MeetingPhotoPipeline.mime
        image = ViewerImage(payload: ImagePayload(mime: mime, data: encoded), title: artifact.displayTitle, detail: clock)
    }
}

/// One shared material row: leading thumbnail (when `hasImage`) or kind icon, title with a safe `http`/`https` link,
/// timestamp, sharer, source, cited badge, optional caption/note, unavailable reason, and collapsible text excerpt.
struct MeetingArtifactRow: View {
    var recording: UUID
    var artifact: RecordingArtifact
    var api: APIClient? = nil
    var onOpenURL: (URL) -> Void
    var onOpenImage: (RecordingArtifact) -> Void

    @State private var excerptExpanded = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.m) {
            leading
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                titleRow
                metaRow
                if let caption = artifact.caption {
                    Text(caption)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let note = artifact.note {
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.persona)
                            .foregroundStyle(Theme.ai)
                            .accessibilityHidden(true)
                        Text(note)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityElement(children: .combine)
                }
                if artifact.showsUnreadableReason, let reason = artifact.unreadableReason {
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.error)
                            .foregroundStyle(Theme.cautionText)
                            .accessibilityHidden(true)
                        Text(String(localized: "Content unavailable: \(reason) [Recording Artifact]"))
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.cautionText)
                    .accessibilityElement(children: .combine)
                    .accessibilityIdentifier("recording-artifact-unreadable-\(artifact.n)")
                }
                if let content = artifact.content {
                    excerptSection(content)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, Theme.Space.xxs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("recording-artifact-\(artifact.n)")
    }

    @ViewBuilder private var leading: some View {
        if artifact.hasImage {
            MeetingArtifactThumb(recording: recording, artifact: artifact, api: api, onOpen: onOpenImage)
        } else {
            ThemedIcon(artifact.iconSymbol)
                .font(Theme.Font.heading)
                .foregroundStyle(Theme.accent)
                .scaledFrame(width: Theme.Size.wellL, height: Theme.Size.wellL)
                .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                .accessibilityHidden(true)
        }
    }

    @ViewBuilder private var titleRow: some View {
        if let safeURL = artifact.safeURL {
            Button { onOpenURL(safeURL) } label: {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                    Text(artifact.displayTitle)
                        .font(Theme.Font.bodyStrong)
                        .foregroundStyle(Theme.accent)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                    ThemedIcon(Theme.Icon.open)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.accent)
                        .accessibilityHidden(true)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("recording-artifact-link-\(artifact.n)")
        } else {
            Text(artifact.displayTitle)
                .font(Theme.Font.bodyStrong)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var metaRow: some View {
        LarkFlowLayout(spacing: Theme.Space.s, lineSpacing: Theme.Space.xs) {
            Text(RecordingFormat.clock(artifact.at))
                .font(Theme.Font.caption.monospacedDigit())
                .foregroundStyle(.secondary)
            if let sharer = artifact.sharer {
                Text(sharer)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Chip(text: artifact.sourceLabel, look: .neutral, compact: true)
            if artifact.cited {
                Chip(text: String(localized: "Cited in the minutes [Recording Artifact]"), look: .tint(Theme.accent), compact: true)
                    .accessibilityIdentifier("recording-artifact-cited-\(artifact.n)")
            }
        }
    }

    @ViewBuilder private func excerptSection(_ content: String) -> some View {
        Button {
            withAnimation(reduceMotion ? nil : (excerptExpanded ? Theme.Motion.conceal : Theme.Motion.reveal)) {
                excerptExpanded.toggle()
            }
        } label: {
            HStack(spacing: Theme.Space.xs) {
                Text("Document excerpt [Recording Artifact]")
                    .font(Theme.Font.captionStrong)
                DisclosureChevron(open: excerptExpanded)
                    .font(Theme.Font.labelStrong)
                    .accessibilityHidden(true)
            }
            .foregroundStyle(Theme.accent)
            .tapTargetOutset()
        }
        .buttonStyle(.plain)
        .accessibilityValue(excerptExpanded ? Text("Expanded") : Text("Collapsed"))
        .accessibilityIdentifier("recording-artifact-excerpt-toggle-\(artifact.n)")
        if excerptExpanded {
            Text(content)
                .readingContent()
                .font(Theme.Font.secondary)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .padding(Theme.Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                .transition(.opacity)
                .accessibilityIdentifier("recording-artifact-excerpt-\(artifact.n)")
        }
    }
}

/// Shared material section for `List`-based recording details (`RecordingDetailView` and `KnowledgeDetailView`),
/// reading only this recording's `MeetingArtifacts.Shelf` (P5).
struct RecordingArtifactsListSection: View {
    var recording: UUID
    var highlightedArtifact: Int? = nil
    var trimmed = false
    var api: APIClient? = nil
    var onOpenURL: (URL) -> Void
    var onOpenImage: (RecordingArtifact) -> Void

    private var shelf: MeetingArtifacts.Shelf { MeetingArtifacts.shared.shelf(recording) }

    var body: some View {
        let items = shelf.items
        if !items.isEmpty {
            Section {
                ForEach(items, id: \.anchorID) { artifact in
                    MeetingArtifactRow(recording: recording, artifact: artifact, api: api, onOpenURL: onOpenURL, onOpenImage: onOpenImage)
                        .id(artifact.anchorID)
                        .listRowBackground(highlightedArtifact == artifact.n ? Theme.accentTint : nil)
                }
            } header: {
                HStack(spacing: Theme.Space.sm) {
                    Text("Shared material [Recording Artifact]")
                    CountBadge(count: items.count)
                }
                .accessibilityIdentifier("recording-artifacts-heading")
            } footer: {
                if trimmed {
                    Text("The transcript has expired. Only the shared materials kept with the minutes remain. [Recording Artifact]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// Photos section for `List`-based recording details (`RecordingDetailView` and `KnowledgeDetailView`), placed right
/// next to `RecordingArtifactsListSection`. Reads only this recording's `MeetingPhotos.Album` (P5).
struct RecordingPhotosListSection: View {
    var recording: UUID
    var api: APIClient? = nil
    var onOpenPhoto: (MeetingPhotoItem) -> Void

    @Environment(\.recordingMediaAPI) private var envAPI
    private var album: MeetingPhotos.Album { MeetingPhotos.shared.album(recording) }

    var body: some View {
        let items = album.items.values.sorted { ($0.at ?? 0, $0.photoID) < ($1.at ?? 0, $1.photoID) }
        if !items.isEmpty {
            Section {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: Theme.Recording.photoThumbSide), spacing: Theme.Space.s)],
                          alignment: .leading, spacing: Theme.Space.s) {
                    ForEach(items) { item in
                        Button { onOpenPhoto(item) } label: {
                            MeetingPhotoThumb(recording: recording, photoID: item.photoID, n: item.n,
                                              ready: item.hasImage, api: api ?? envAPI)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(Text([String(localized: "Photo"), item.at.map { RecordingFormat.clock($0) }]
                            .compactMap { $0 }.joined(separator: ", ")))
                        .accessibilityAddTraits(.isImage)
                        .accessibilityIdentifier("recording-detail-photo")
                    }
                }
                .padding(.vertical, Theme.Space.xs)
            } header: {
                HStack(spacing: Theme.Space.sm) {
                    Text("Photos [Meeting After]")
                    CountBadge(count: items.count)
                }
                .accessibilityIdentifier("recording-photos-heading")
            }
        }
    }
}

/// Shared material part for `MeetingPage` after mode (next to `MeetingAfterPhotos`).
struct MeetingAfterMaterials: View {
    var recording: UUID
    var highlightedArtifact: Int? = nil
    var trimmed = false
    var onOpenURL: (URL) -> Void

    @State private var viewing: RecordingArtifact?
    private var shelf: MeetingArtifacts.Shelf { MeetingArtifacts.shared.shelf(recording) }

    var body: some View {
        let items = shelf.items
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            if items.isEmpty {
                Text(shelf.loaded ? String(localized: "No shared material in this meeting. [Recording Artifact]")
                     : String(localized: "Loading shared material… [Recording Artifact]"))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                ForEach(items, id: \.anchorID) { artifact in
                    MeetingArtifactRow(recording: recording, artifact: artifact, onOpenURL: onOpenURL) { viewing = $0 }
                        .padding(Theme.Space.m)
                        .background(highlightedArtifact == artifact.n ? Theme.accentTint : Color.clear,
                                    in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
                        .surface(in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
                        .id(artifact.anchorID)
                }
                if trimmed {
                    Text("The transcript has expired. Only the shared materials kept with the minutes remain. [Recording Artifact]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .task(id: recording) {
            if !shelf.loaded { _ = await MeetingArtifacts.shared.refresh(recording) }
        }
        .fullScreenCover(item: $viewing) { artifact in
            MeetingArtifactViewer(recording: recording, artifact: artifact)
        }
    }
}

/// Inline citation badge placed beside minutes conclusions, bullets, points, decisions, actions, and open items.
/// Reads only this recording's `MeetingArtifacts.Shelf` (P5). Tapping scrolls to the matching artifact when listed,
/// or opens its validated `http`/`https` link in `SFSafariViewController`.
struct MinutesArtifactBadge: View {
    var recording: UUID
    var n: Int
    var reference: RecordingMinutes.Reference? = nil
    /// True when placed inside the Core Conclusions AI-tinted well so contrast stays >= 4.5:1.
    var onAITint = false
    var onJump: ((Int) -> Void)? = nil
    var onOpenURL: ((URL) -> Void)? = nil

    @Environment(\.recordingMediaAPI) private var envAPI
    private var shelf: MeetingArtifacts.Shelf { MeetingArtifacts.shared.shelf(recording) }

    var body: some View {
        let artifact = shelf.byNumber[n]
        let title = artifact?.displayTitle ?? reference?.displayTitle ?? String(localized: "Material \(n) [Recording Artifact]")
        let symbol = artifact?.iconSymbol ?? reference?.iconSymbol ?? Theme.Icon.document
        let safeURL = artifact?.safeURL ?? reference?.safeURL
        let canJump = artifact != nil && onJump != nil
        let canOpen = !canJump && safeURL != nil && onOpenURL != nil

        Group {
            if canJump, let onJump {
                Button { onJump(n) } label: { pill(symbol: symbol, title: title, interactive: true) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(String(localized: "Go to referenced material: \(title) [Recording Artifact]"))
            } else if canOpen, let safeURL, let onOpenURL {
                Button { onOpenURL(safeURL) } label: { pill(symbol: symbol, title: title, interactive: true) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(String(localized: "Go to referenced material: \(title) [Recording Artifact]"))
            } else {
                pill(symbol: symbol, title: title, interactive: false)
                    .accessibilityLabel(Text(title))
            }
        }
        .accessibilityIdentifier("minutes-artifact-\(n)")
        .task(id: recording) {
            if !shelf.loaded { _ = await MeetingArtifacts.shared.refresh(recording, api: envAPI) }
        }
    }

    private func pill(symbol: String, title: String, interactive: Bool) -> some View {
        let foreground: Color = if !interactive {
            .secondary
        } else if onAITint {
            .primary
        } else {
            Theme.accent
        }
        let background: Color = if !interactive {
            Theme.Fill.chip
        } else if onAITint {
            Theme.aiTint
        } else {
            Theme.accentTint
        }
        return HStack(spacing: Theme.Space.xs) {
            ThemedIcon(symbol)
                .font(Theme.Font.labelStrong)
                .accessibilityHidden(true)
            Text(title)
                .font(Theme.Font.labelMedium)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .foregroundStyle(foreground)
        .padding(.horizontal, Theme.Space.sm)
        .padding(.vertical, Theme.Space.xs)
        .background(Capsule().fill(background))
        .tapTargetOutset()
    }
}

/// "Referenced material" card at the end of meeting minutes (both summary-card and legacy layouts): lists each
/// reference with its `[M<n>]` marker, safe `http`/`https` link (or jump to Shared material), sharer, and unavailable reason.
struct MinutesReferencesCard: View {
    var recording: UUID
    var references: [RecordingMinutes.Reference]
    var onJump: ((Int) -> Void)? = nil
    var onOpenURL: ((URL) -> Void)? = nil

    private var shelf: MeetingArtifacts.Shelf { MeetingArtifacts.shared.shelf(recording) }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            header
            ForEach(references) { ref in
                if ref.id != references.first?.id { Divider() }
                row(ref)
            }
        }
        .minutesCard()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("minutes-card-references")
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.document)
                .font(Theme.Font.heading)
                .foregroundStyle(Theme.accent)
                .accessibilityHidden(true)
            Text("Referenced material [Recording Minutes]")
                .font(Theme.Font.heading)
            Spacer(minLength: Theme.Space.s)
            Chip(text: references.count.formatted(), look: .neutral)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    private func row(_ ref: RecordingMinutes.Reference) -> some View {
        let listed = shelf.byNumber[ref.n] != nil
        let safeURL = ref.safeURL
        return HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            marker(ref, listed: listed)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                title(ref, safeURL: safeURL, listed: listed)
                if let sharer = ref.sharer {
                    Text(sharer)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
                if let reason = ref.unreadableReason {
                    Text(String(localized: "Content unavailable: \(reason) [Recording Artifact]"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.cautionText)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("minutes-reference-\(ref.n)")
    }

    @ViewBuilder private func marker(_ ref: RecordingMinutes.Reference, listed: Bool) -> some View {
        let badge = Text(verbatim: "[M\(ref.n)]")
            .font(Theme.Font.captionStrong.monospacedDigit())
            .foregroundStyle(listed && onJump != nil ? Theme.accent : .secondary)
        if listed, let onJump {
            Button { onJump(ref.n) } label: { badge.tapTargetOutset() }
                .buttonStyle(.plain)
                .accessibilityLabel(String(localized: "Go to referenced material: \(ref.displayTitle) [Recording Artifact]"))
        } else {
            badge
        }
    }

    @ViewBuilder private func title(_ ref: RecordingMinutes.Reference, safeURL: URL?, listed: Bool) -> some View {
        if let safeURL, let onOpenURL {
            Button { onOpenURL(safeURL) } label: {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                    Text(ref.displayTitle)
                        .font(Theme.Font.body)
                        .foregroundStyle(Theme.accent)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                    ThemedIcon(Theme.Icon.open)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.accent)
                        .accessibilityHidden(true)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
        } else if listed, let onJump {
            Button { onJump(ref.n) } label: {
                Text(ref.displayTitle)
                    .font(Theme.Font.body)
                    .foregroundStyle(Theme.accent)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .buttonStyle(.plain)
        } else {
            Text(ref.displayTitle)
                .font(Theme.Font.body)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
#endif
