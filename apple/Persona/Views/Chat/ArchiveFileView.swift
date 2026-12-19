import PersonaModuleAPI
import SwiftUI

/// An archive's contents in the file viewer (#23801, docs/apple/ios.md "File viewer"): the listing the computer read,
/// as a tree to open folder by folder. It lives as long as the archive's page: going into a file and back keeps the open
/// folders, the filter and the place in the list (`FileViewer` parks it), with no second listing.
@MainActor @Observable
final class ArchiveBrowserModel {
    let ref: FileRef
    private(set) var listing: ArchiveListing?
    private(set) var tree: ArchiveTree?
    private(set) var problem: ArchiveProblem?
    /// The rows shown, indices into `tree.nodes`.
    private(set) var rows: [Int] = []
    private(set) var expanded: Set<String> = []
    var filter = "" {
        didSet { if filter != oldValue { refresh() } }
    }
    /// The row last opened, scrolled back to when the list shows again.
    var lastOpened: Int?

    init(ref: FileRef) {
        self.ref = ref
    }

    /// The listing in, as a tree built off the main actor (up to 10,000 entries sorted by name).
    func show(_ listing: ArchiveListing) async {
        let entries = listing.entries
        let built = await Task.detached(priority: .userInitiated) { ArchiveTree(entries: entries) }.value
        self.listing = listing
        tree = built
        problem = nil
        expanded = built.defaultExpanded
        refresh()
    }

    func fail(_ problem: ArchiveProblem) {
        self.problem = problem
    }

    var filtering: Bool { !filter.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    var hasFolders: Bool { (tree?.folders ?? 0) > 0 }
    var allOpen: Bool { hasFolders && expanded.count >= (tree?.folders ?? 0) }
    /// The filter is offered once the list is long enough to need one (the web's rule: more than 15 entries).
    var offersFilter: Bool { (listing?.entries.count ?? 0) > 15 }

    func isOpen(_ node: ArchiveTree.Node) -> Bool { node.isDir && (filtering || expanded.contains(node.path)) }

    func toggle(_ path: String) {
        if expanded.contains(path) { expanded.remove(path) } else { expanded.insert(path) }
        refresh()
    }

    /// Expand All / Collapse All (the ⋯ menu).
    func setAll(open: Bool) {
        expanded = open ? (tree?.folderPaths ?? []) : []
        refresh()
    }

    /// The file at row `index` as a file of its own, or nil for a folder or one that can't be opened.
    func entryRef(_ index: Int) -> FileRef? {
        guard let listing, let node = tree?.nodes[index], !node.isDir,
              ArchiveEntryBlock.of(node, maxEntryBytes: listing.maxEntryBytes) == nil else { return nil }
        var entry = ref
        entry.path = listing.path
        entry.line = nil
        entry.entry = ArchiveEntryRef(archive: listing.path, archiveName: listing.name, path: node.path, name: node.name,
                                      size: node.size, sizeKnown: node.sizeKnown, mime: node.mime, revision: listing.revision)
        return entry
    }

    private func refresh() {
        rows = tree?.rows(expanded: expanded, filter: filter) ?? []
    }
}

/// The archive page: what it holds in one line, then its folders and files. A folder opens in place; a file opens on
/// its own (`open`) with Back to the list; a long press saves or shares just that file.
struct ArchiveFileView: View {
    @Environment(AppModel.self) private var app
    @Bindable var model: ArchiveBrowserModel
    var open: (FileRef) -> Void
    var retry: () -> Void
    var downloadArchive: (() -> Void)?
    /// Saves or shares one file of the archive (the iPhone's Download; nil where there is none).
    var saveEntry: ((FileRef, String, Int64, ArchiveEntrySave) -> Void)?
    var showsFilter = true

    private var layout: SecondaryLayout<FilePreviewPlacement> { SecondaryLayout(app.link(model.ref.group)) }

    var body: some View {
        if let problem = model.problem {
            ArchiveProblemView(problem: problem, retry: retry, download: problem == .notFound ? nil : downloadArchive)
        } else if let tree = model.tree, let listing = model.listing {
            if tree.isEmpty {
                EmptyStateView(symbol: Theme.Icon.fileArchive, title: String(localized: "Empty Archive"),
                               message: listing.unsafeEntries > 0 ? Self.unsafeText(listing.unsafeEntries)
                                   : String(localized: "This archive contains no files or folders."),
                               action: downloadArchive.map { (String(localized: "Download Archive"), $0) })
                    .accessibilityIdentifier("archive-empty")
            } else {
                list(tree, listing)
            }
        } else {
            VStack(spacing: Theme.Space.m) {
                ProgressView()
                Text("Reading archive contents…").font(Theme.Font.secondary).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityIdentifier("archive-loading")
        }
    }

    @ViewBuilder private func list(_ tree: ArchiveTree, _ listing: ArchiveListing) -> some View {
        let pinsDownload = layout.choice(.archiveEntryDownload) == .pinned
        let content = ScrollViewReader { scroller in
            List {
                ArchiveSummary(listing: listing, files: tree.files, folders: tree.folders)
                    .listRowSeparator(.hidden, edges: .top)
                ForEach(model.rows, id: \.self) { i in // indices into a tree that never changes: stable, unique identities
                    let node = tree.nodes[i]
                    let block = ArchiveEntryBlock.of(node, maxEntryBytes: listing.maxEntryBytes)
                    entryRow(i, node, block: block, pinsDownload: pinsDownload)
                    .accessibilityValue(node.isDir ? (model.isOpen(node) ? String(localized: "Expanded") : String(localized: "Collapsed")) : "")
                    .accessibilityHint(block?.hint ?? "")
                    .accessibilityIdentifier("archive-row-" + node.path)
                    .contextMenu { menu(i, node) }
                    .accessibilityActions { accessibilityMenu(i, node) }
                    .id(i)
                }
            }
            .listStyle(.plain)
            .themedPage()
            .overlay {
                if model.rows.isEmpty, model.filtering {
                    EmptyStateView(symbol: Theme.Icon.search, title: String(localized: "No Matching Files"),
                                   message: String(localized: "Try a different search term or clear the filter."),
                                   action: (String(localized: "Clear Filter"), { model.filter = "" }))
                }
            }
            .onAppear {
                if let i = model.lastOpened { scroller.scrollTo(i, anchor: .center) }
            }
            .accessibilityIdentifier("archive-tree")
        }
        if model.offersFilter, showsFilter {
            content.pageSearchable(text: $model.filter, prompt: String(localized: "Filter files"))
        } else {
            content
        }
    }

    @ViewBuilder private func entryRow(_ index: Int, _ node: ArchiveTree.Node, block: ArchiveEntryBlock?, pinsDownload: Bool) -> some View {
        let openButton = Button { tap(index, node) } label: {
            ArchiveRow(node: node, open: model.isOpen(node), block: block)
                .equatable()
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        #if os(iOS)
        if pinsDownload, let saveEntry, let entry = model.entryRef(index) {
            HStack {
                openButton
                Button { saveEntry(entry, node.name, node.size, .files) } label: {
                    ThemedIcon(Theme.Icon.save).tapTargetFrame()
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Save to Files")
            }
        } else {
            openButton
        }
        #else
        openButton
        #endif
    }

    private func tap(_ index: Int, _ node: ArchiveTree.Node) {
        if node.isDir {
            guard !model.filtering else { return }
            // Hundreds of rows sliding in are slower than they are helpful: a big folder opens at once.
            if node.children.count <= 200 {
                withAnimation(Theme.Motion.standard) { model.toggle(node.path) }
            } else {
                model.toggle(node.path)
            }
        } else if let entry = model.entryRef(index) {
            Haptics.tap()
            model.lastOpened = index
            open(entry)
        } else if let block = ArchiveEntryBlock.of(node, maxEntryBytes: model.listing?.maxEntryBytes ?? 0) {
            app.toast = Toast(block.hint)
        }
    }

    @ViewBuilder private func menu(_ index: Int, _ node: ArchiveTree.Node) -> some View {
        if let entry = model.entryRef(index) {
            Button { model.lastOpened = index; open(entry) } label: { Label("Open", systemImage: Theme.Icon.file) }
            #if os(iOS)
            if let saveEntry, layout.choice(.archiveEntryDownload) != .hidden {
                if FileSaveKind.photosResource(node.name) != nil {
                    Button { saveEntry(entry, node.name, node.size, .photos) } label: { Label("Save to Photos", systemImage: Theme.Icon.photos) }
                }
                if layout.choice(.archiveEntryDownload) != .pinned {
                    Button { saveEntry(entry, node.name, node.size, .files) } label: { Label("Save to Files", systemImage: Theme.Icon.save) }
                }
                Button { saveEntry(entry, node.name, node.size, .share) } label: { Label("Share", systemImage: Theme.Icon.share) }
            }
            #endif
        }
        Button { UIPasteboard.general.string = node.path } label: { Label("Copy Path", systemImage: Theme.Icon.copy) }
    }

    @ViewBuilder private func accessibilityMenu(_ index: Int, _ node: ArchiveTree.Node) -> some View {
        if let entry = model.entryRef(index) {
            #if os(iOS)
            if let saveEntry, layout.choice(.archiveEntryDownload) != .hidden {
                if FileSaveKind.photosResource(node.name) != nil {
                    Button("Save to Photos") { saveEntry(entry, node.name, node.size, .photos) }
                }
                Button("Save to Files") { saveEntry(entry, node.name, node.size, .files) }
                Button("Share") { saveEntry(entry, node.name, node.size, .share) }
            }
            #endif
        }
        Button("Copy Path") { UIPasteboard.general.string = node.path }
    }

    static func unsafeText(_ n: Int) -> String {
        String(localized: "\(n) items with unsafe paths were hidden.")
    }
}

/// Where a file saved from the archive list goes (`FileSaveTarget` on the iPhone).
enum ArchiveEntrySave { case photos, files, share }

/// The line over the list: the format, how many files and folders, the archive's size, and what was left out.
private struct ArchiveSummary: View {
    let listing: ArchiveListing
    let files: Int
    let folders: Int

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(spacing: Theme.Space.sm) {
                Chip(text: listing.format.uppercased(), compact: true)
                Text(summary).lineLimit(1).minimumScaleFactor(0.8)
            }
            if listing.unsafeEntries > 0 {
                Text(ArchiveFileView.unsafeText(listing.unsafeEntries)).foregroundStyle(Theme.cautionText)
            }
        }
        .font(Theme.Font.label)
        .foregroundStyle(.secondary)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("archive-summary")
    }

    private var summary: String {
        var parts = [String(localized: "\(files) files")]
        if folders > 0 { parts.append(String(localized: "\(folders) folders")) }
        parts.append(listing.size.storageText)
        return parts.joined(separator: " · ")
    }
}

/// One row of the tree: indented by its depth, a folder's chevron, its icon, name and details, and why a file can't be
/// opened when it can't. Equatable: a toggle elsewhere redraws only the rows that change.
private struct ArchiveRow: View, Equatable {
    let node: ArchiveTree.Node
    let open: Bool
    let block: ArchiveEntryBlock?

    /// Deeper levels stop moving right, so a name keeps its room on a phone.
    private static let maxIndent = 6

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            Group {
                if node.isDir {
                    DisclosureChevron(open: open)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.tertiary)
                }
            }
            .scaledFrame(width: Theme.Size.markS)
            icon
                .font(Theme.Font.body)
                .scaledFrame(width: Theme.Size.icon)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(node.name)
                    .font(node.isDir ? Theme.Font.secondaryMedium : Theme.Font.secondary)
                    .foregroundStyle(block == nil ? Color.primary : Color.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Text(detail)
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
            Spacer(minLength: Theme.Space.s)
            if let badge {
                Chip(text: badge.text, look: badge.look, compact: true)
            }
        }
        .padding(.leading, CGFloat(min(node.depth, Self.maxIndent)) * Theme.Space.l)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var icon: some View {
        if node.isDir {
            ThemedIcon(Theme.Icon.folderFilled).foregroundStyle(Theme.accent)
        } else if node.encrypted {
            ThemedIcon(Theme.Icon.encrypted).foregroundStyle(Theme.caution)
        } else if node.symlink {
            ThemedIcon(Theme.Icon.symlink).foregroundStyle(.secondary)
        } else {
            ThemedIcon(FileViewer.symbol(for: node.name)).foregroundStyle(.secondary)
        }
    }

    private var detail: String {
        if node.isDir {
            let items = String(localized: "\(node.fileCount) items")
            return node.mtime.map { items + " · " + $0.formatted(date: .abbreviated, time: .shortened) } ?? items
        }
        if node.symlink {
            let link = node.linkTarget.map { String(localized: "Link → \($0)") } ?? String(localized: "Link")
            return node.mtime.map { link + " · " + $0.formatted(date: .abbreviated, time: .shortened) } ?? link
        }
        var parts: [String] = []
        if node.sizeKnown { parts.append(node.size.storageText) }
        if let t = node.mtime { parts.append(t.formatted(date: .abbreviated, time: .shortened)) }
        return parts.isEmpty ? " " : parts.joined(separator: " · ")
    }

    private var badge: (text: String, look: Chip.Look)? {
        switch block {
        case .encrypted: (String(localized: "Encrypted"), .tint(Theme.caution.opacity(0.14), text: Theme.cautionText))
        case .symlink: (String(localized: "Link"), .neutral)
        case .tooLarge: (String(localized: "Too Large"), .neutral)
        case nil: nil
        }
    }
}

/// An archive, or a file in one, that could not be opened: what happened in plain words, and what to do next.
struct ArchiveProblemView: View {
    let problem: ArchiveProblem
    var retry: (() -> Void)?
    var download: (() -> Void)?

    var body: some View {
        let again = retry.flatMap { run in
            problem.retryable ? (String(localized: "Retry"), run) : problem == .changed ? (String(localized: "Reload Archive"), run) : nil
        }
        let save = download.map { (String(localized: "Download Archive"), $0) }
        EmptyStateView(symbol: problem.symbol, title: problem.title, message: problem.message,
                       action: again ?? save, tint: problem == .encrypted ? Theme.caution : nil,
                       secondaryAction: again != nil ? save : nil)
            .padding(Theme.Space.l)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityIdentifier("archive-problem")
    }
}
