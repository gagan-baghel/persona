import SwiftUI
import UIKit

// The files an answer names that are there on the computer (#25541; the web's `ReplyFileList` draws the same): its
// pictures as thumbnails in a row that wraps, every other file as its chip or document card, two or more of those
// folded into one "N Files" chip that opens them in place.

/// Which of an answer's files show how (`ReplyFileRows`): a plain function of the paths that are there, so
/// `ReplyFileSplitTests` checks it. Pictures first (a thumbnail each); the rest as chips and document cards, as many as
/// `FileChips` and `DocumentCards` draw.
nonisolated struct ReplyFileSplit: Equatable {
    /// Most thumbnails under one answer (the web takes eight paths from an answer).
    static let mostPictures = 8
    /// Most chips, and most document cards (`FileChips`, `DocumentCards`).
    static let mostEach = 6

    let pictures: [String]
    let chips: [String]
    let documents: [String]

    /// `chips`: the answer's chips that are there (`AssistantRowText.chips`); `documents`: its documents that are there;
    /// `failed`: pictures whose thumbnail did not come, chips again.
    init(chips: [String], documents: [String], failed: Set<String> = []) {
        let pictures = Array(chips.filter { FilePaths.isPicture($0) && !failed.contains($0) }.prefix(Self.mostPictures))
        self.pictures = pictures
        self.chips = Array(chips.filter { !pictures.contains($0) }.prefix(Self.mostEach))
        self.documents = Array(documents.prefix(Self.mostEach))
    }

    /// The files other than the thumbnails: what the fold counts and opens.
    var count: Int { chips.count + documents.count }
    /// Two or more of them fold into one row; one alone shows as it is.
    var folds: Bool { count > 1 }
    var isEmpty: Bool { pictures.isEmpty && count == 0 }
    func showsFiles(unfolded: Bool) -> Bool { count == 1 || (count > 1 && unfolded) }
}

/// The files an answer names, under its words (`AssistantText`, the last part of `AssistantTextPart`): pictures as the
/// composer's picture tiles (`box56`, `Radius.control`, the hairline `cardStroke`: `ViewedImageThumb`) in a row that
/// wraps (`FlowLayoutRow`), a tap opening the file as its chip did and a long press showing it larger with its name;
/// every other file as its chip (`FileChips`) or card (`DocumentCards`), two or more of them behind one "N Files" chip
/// that opens them in place, a header that names what it holds with the shared fold's chevron (3.10.1). A picture whose thumbnail does not come (the computer cannot draw it, an older hub) is a
/// chip again. No name under a thumbnail.
struct ReplyFileRows: View {
    @Environment(AppModel.self) private var model
    @Environment(\.fileScope) private var scope
    var chips: [String]
    var documents: [String]
    var open: (String) -> Void
    @State private var unfolded = false
    @State private var failed: Set<String> = []

    var body: some View {
        if let scope {
            let there = { (path: String) in model.filePresence.linkable(path, in: scope) }
            let split = ReplyFileSplit(chips: chips.filter(there), documents: documents.filter(there), failed: failed)
            if !split.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.sm) {
                    if !split.pictures.isEmpty {
                        FlowLayoutRow(spacing: Theme.Space.s) {
                            ForEach(split.pictures, id: \.self) { path in picture(path, scope: scope) }
                        }
                    }
                    if split.folds { fold(split.count) }
                    if split.showsFiles(unfolded: unfolded) {
                        FileChips(paths: split.chips, open: open)
                        DocumentCards(paths: split.documents, open: open)
                    }
                }
            }
        }
    }

    private func picture(_ path: String, scope: FileScope) -> some View {
        let image = ViewedImage(id: path, payload: nil, path: path, source: .read, tool: "")
        return Button { open(path) } label: {
            ViewedImageThumb(image: image, height: Theme.Size.box56, square: true) { failed.insert(path) }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(verbatim: DocumentCards.name(path)))
        .accessibilityHint(Text("View full size"))
        .accessibilityIdentifier("reply-picture-" + path)
        .contextMenu {
            Button { UIPasteboard.general.string = path } label: { Label("Copy Path", systemImage: Theme.Icon.copy) }
        } preview: {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                ViewedImageThumb(image: image, height: Theme.Size.box240)
                Text(verbatim: DocumentCards.name(path)).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            .padding(Theme.Space.m)
            // The preview is drawn in the context menu's own host, which the app's environment does not reach (#1490).
            .environment(model)
            .environment(\.fileScope, scope)
        }
    }

    private func fold(_ count: Int) -> some View {
        Button {
            withAnimation(Theme.Motion.state) { unfolded.toggle() }
        } label: {
            LinkBadge(symbol: Theme.Icon.file, text: String(localized: "\(count) Files [Reply Files]"), disclosure: unfolded)
        }
        .buttonStyle(.plain)
        .accessibilityValue(unfolded ? Text("Expanded") : Text("Collapsed"))
        .accessibilityIdentifier("reply-files-fold")
    }
}
