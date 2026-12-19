import Foundation
import PersonaWire
import UniformTypeIdentifiers

// Archive preview (#23801, docs/protocol/protocol.md "File preview", docs/apple/ios.md "File viewer"): when the hub
// announces `file_archive`, an archive on a computer opens as its directory tree (`GET …/file/archive`, the node's
// listing; nothing is extracted and the archive never comes to this device whole), and one file in it opens on its own
// (`GET …/file/archive/entry`) in the viewer's usual previewers. These are the pure parts: which names are archives, the
// wire types, the tree, and what a refusal says. The web's twin is web/src/views/session/files/archive.ts.

/// Which files open as archives. Matches the node's format detection by name and leaves Office / iWork documents (ZIP
/// containers too) to their own viewers.
nonisolated enum ArchiveFileType {
    /// The hub's hello feature for listing archives and streaming single entries.
    static let feature = "file_archive"
    static let compoundSuffixes = [".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"]
    static let extensions: Set<String> = ["zip", "tar", "tgz", "tbz2", "tbz", "txz", "tzst", "7z", "rar", "gz", "bz2", "xz", "zst"]
    /// ZIP-based documents: their viewers, not the archive browser.
    static let documents: Set<String> = ["docx", "docm", "dotx", "pptx", "pptm", "ppsx", "potx", "xlsx", "xlsm", "xlsb",
                                         "odt", "ods", "odp", "pages", "numbers", "key"]

    static func matches(_ name: String) -> Bool {
        let lower = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let ext = (lower as NSString).pathExtension
        if documents.contains(ext) { return false }
        if compoundSuffixes.contains(where: lower.hasSuffix) { return true }
        return extensions.contains(ext)
    }
}

/// One entry of an archive as the node lists it (`proto.ArchiveEntry`). `path` is for display and for asking for the
/// entry again; it is never written to this device's disk.
nonisolated struct ArchiveEntry: Decodable, Sendable, Equatable {
    var path: String
    var name: String
    var isDir: Bool
    var size: Int64
    var sizeKnown: Bool
    var compressedSize: Int64?
    var mtime: Date?
    var encrypted: Bool
    var symlink: Bool
    var linkTarget: String?
    var mime: String?

    init(path: String, name: String = "", isDir: Bool = false, size: Int64 = 0, sizeKnown: Bool = true, compressedSize: Int64? = nil,
         mtime: Date? = nil, encrypted: Bool = false, symlink: Bool = false, linkTarget: String? = nil, mime: String? = nil) {
        self.path = path
        self.name = name
        self.isDir = isDir
        self.size = size
        self.sizeKnown = sizeKnown
        self.compressedSize = compressedSize
        self.mtime = mtime
        self.encrypted = encrypted
        self.symlink = symlink
        self.linkTarget = linkTarget
        self.mime = mime
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decode(String.self, forKey: .path)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        isDir = try c.decodeIfPresent(Bool.self, forKey: .isDir) ?? false
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        sizeKnown = try c.decodeIfPresent(Bool.self, forKey: .sizeKnown) ?? false
        compressedSize = try c.decodeIfPresent(Int64.self, forKey: .compressedSize)
        // A zero time is left out on the wire (`omitzero`); an unreadable or year-0001 one reads as none.
        mtime = try c.decodeIfPresent(String.self, forKey: .mtime)
            .flatMap(JSON.parseDate)
            .flatMap { $0.timeIntervalSince1970 > -62_135_596_800 ? $0 : nil }
        encrypted = try c.decodeIfPresent(Bool.self, forKey: .encrypted) ?? false
        symlink = try c.decodeIfPresent(Bool.self, forKey: .symlink) ?? false
        linkTarget = try c.decodeIfPresent(String.self, forKey: .linkTarget)
        mime = try c.decodeIfPresent(String.self, forKey: .mime)
    }

    enum CodingKeys: String, CodingKey {
        case path, name, size, mtime, encrypted, symlink, mime
        case isDir = "is_dir"
        case sizeKnown = "size_known"
        case compressedSize = "compressed_size"
        case linkTarget = "link_target"
    }
}

/// `GET /api/v1/machines/{mid}/file/archive`'s answer (`proto.ArchiveListResponse`).
nonisolated struct ArchiveListing: Decodable, Sendable {
    /// The archive's path on the computer, as the node resolved it: entries are asked for under it.
    var path: String
    var name: String
    /// zip, tar, tar.gz, 7z, rar, gz…
    var format: String
    var size: Int64
    /// The archive as it was read; an entry asked for with it is refused once the archive changed (409 file_changed).
    var revision: String
    var entries: [ArchiveEntry]
    var totalEntries: Int
    /// Entries left out because their paths climb out of the archive or are absolute.
    var unsafeEntries: Int
    /// The largest single entry the node streams (50 MiB); a bigger one is marked and not opened.
    var maxEntryBytes: Int64

    init(path: String, name: String, format: String, size: Int64, revision: String, entries: [ArchiveEntry],
         unsafeEntries: Int = 0, maxEntryBytes: Int64 = 50 << 20) {
        self.path = path
        self.name = name
        self.format = format
        self.size = size
        self.revision = revision
        self.entries = entries
        self.totalEntries = entries.count
        self.unsafeEntries = unsafeEntries
        self.maxEntryBytes = maxEntryBytes
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decode(String.self, forKey: .path)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? (path as NSString).lastPathComponent
        format = try c.decodeIfPresent(String.self, forKey: .format) ?? ""
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        revision = try c.decodeIfPresent(String.self, forKey: .revision) ?? ""
        entries = try c.decodeIfPresent([ArchiveEntry].self, forKey: .entries) ?? []
        totalEntries = try c.decodeIfPresent(Int.self, forKey: .totalEntries) ?? entries.count
        unsafeEntries = try c.decodeIfPresent(Int.self, forKey: .unsafeEntries) ?? 0
        maxEntryBytes = try c.decodeIfPresent(Int64.self, forKey: .maxEntryBytes) ?? 0
    }

    enum CodingKeys: String, CodingKey {
        case path, name, format, size, revision, entries
        case totalEntries = "total_entries"
        case unsafeEntries = "unsafe_entries"
        case maxEntryBytes = "max_entry_bytes"
    }
}

/// One file inside an archive, opened on its own: carried on `FileRef.entry`, so the viewer's Back, Download, Share
/// and previewers treat it as a file of its own while its bytes come from `…/file/archive/entry`.
nonisolated struct ArchiveEntryRef: Hashable, Sendable {
    /// The archive's path on the computer (the listing's), and its name for the page's subtitle.
    var archive: String
    var archiveName: String
    /// The entry's path inside the archive, and its own name.
    var path: String
    var name: String
    var size: Int64
    var sizeKnown: Bool
    var mime: String?
    /// The listing's revision: the hub refuses the entry once the archive has changed.
    var revision: String

    /// The query of `…/file/archive/entry` for this entry.
    func query(cwd: String?) -> [String: String] {
        ["path": archive, "cwd": cwd ?? "", "entry": path, "revision": revision]
    }
}

nonisolated extension APIClient {
    /// An archive's entries (`file.archive_list` on the computer), decoded off the main actor: up to 10,000 of them.
    func archiveListing(machine: String, path: String, cwd: String?) async throws -> ArchiveListing {
        try await getDecodedOffMain("/api/v1/machines/\(machine)/file/archive", query: ["path": path, "cwd": cwd ?? ""])
    }

    static func archiveEntryPath(machine: String) -> String { "/api/v1/machines/\(machine)/file/archive/entry" }
}

/// What previewer an archive entry opens in. By its extension first, as the node names a type by extension too (a
/// `.ts` source is not a video), then by an image or PDF type the listing gave.
nonisolated enum ArchiveEntryKind: Equatable, Sendable {
    /// Office, iWork, RTF and video: downloaded whole into this preview's file, shown by Quick Look.
    case quickLook
    case audio
    case image
    case pdf
    /// Read up to `textPreviewMax`: text when it is UTF-8 without control bytes, else no preview.
    case textOrBinary

    static let images: Set<String> = ["png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "tif", "tiff"]
    /// The most of an entry read to see whether it is text (the web's ARCHIVE_TEXT_PREVIEW_MAX).
    static let textPreviewMax: Int64 = 4 << 20

    static func of(name: String, mime: String?) -> ArchiveEntryKind {
        let ext = (name as NSString).pathExtension.lowercased()
        if images.contains(ext) { return .image }
        if ext == "pdf" { return .pdf }
        let type = (mime ?? "").split(separator: ";", maxSplits: 1).first?.trimmingCharacters(in: .whitespaces).lowercased() ?? ""
        if ext == "key", type.hasPrefix("text/") { return .textOrBinary }
        if QuickLookFileType.extensions.contains(ext) || TableFileType.isWorkbook(name) || VideoFileType.extensions.contains(ext) { return .quickLook }
        if AudioFileType.extensions.contains(ext) { return .audio }
        if ext.isEmpty || UTType(filenameExtension: ext) == nil {
            if type.hasPrefix("image/"), type != "image/svg+xml" { return .image }
            if type == "application/pdf" { return .pdf }
        }
        return .textOrBinary
    }

    /// The MIME type the viewer draws an image or a PDF entry with.
    static func mime(name: String, listed: String?, kind: ArchiveEntryKind) -> String {
        let listed = (listed ?? "").split(separator: ";", maxSplits: 1).first?.trimmingCharacters(in: .whitespaces).lowercased() ?? ""
        switch kind {
        case .pdf: return "application/pdf"
        case .image:
            if listed.hasPrefix("image/") { return listed }
            return UTType(filenameExtension: (name as NSString).pathExtension)?.preferredMIMEType ?? "image/png"
        default:
            return listed.isEmpty ? "application/octet-stream" : listed
        }
    }
}

/// An archive's entries as a tree of folders (folders first, then names in Finder's order), with the parent folders
/// an archive leaves out made up. Built once off the main actor; expanding, collapsing and filtering only walk it.
nonisolated struct ArchiveTree: Sendable {
    struct Node: Sendable, Equatable {
        /// The path inside the archive, without leading or trailing slashes: the row's identity.
        var path: String
        var name: String
        var isDir: Bool
        var depth = 0
        var size: Int64 = 0
        var sizeKnown = true
        var mtime: Date?
        var encrypted = false
        var symlink = false
        var linkTarget: String?
        var mime: String?
        /// Files under a folder, at any depth.
        var fileCount = 0
        var children: [Int] = []
        /// The path in lower case, what the filter matches.
        var key = ""
    }

    private(set) var nodes: [Node] = []
    private(set) var roots: [Int] = []
    private(set) var files = 0
    private(set) var folders = 0

    init(entries: [ArchiveEntry]) {
        var nodes: [Node] = []
        var roots: [Int] = []
        var byPath: [String: Int] = [:]

        func add(_ node: Node, parent: String?) -> Int {
            let i = nodes.count
            nodes.append(node)
            byPath[node.path] = i
            if let parent {
                let p = folder(parent)
                nodes[p].children.append(i)
            } else {
                roots.append(i)
            }
            return i
        }
        func folder(_ path: String) -> Int {
            if let i = byPath[path] { return i }
            let slash = path.lastIndex(of: "/")
            let name = slash.map { String(path[path.index(after: $0)...]) } ?? path
            return add(Node(path: path, name: name, isDir: true), parent: slash.map { String(path[..<$0]) })
        }

        for raw in entries {
            let p = raw.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
            guard !p.isEmpty else { continue }
            let slash = p.lastIndex(of: "/")
            if raw.isDir && !raw.symlink {
                let d = folder(p)
                if let t = raw.mtime { nodes[d].mtime = t }
                continue
            }
            guard byPath[p] == nil else { continue }
            let name = raw.name.isEmpty ? (slash.map { String(p[p.index(after: $0)...]) } ?? p) : raw.name
            _ = add(Node(path: p, name: name, isDir: false, size: raw.size, sizeKnown: raw.sizeKnown, mtime: raw.mtime,
                         encrypted: raw.encrypted, symlink: raw.symlink, linkTarget: raw.linkTarget, mime: raw.mime),
                    parent: slash.map { String(p[..<$0]) })
        }

        var files = 0, folders = 0
        func finish(_ list: [Int], depth: Int) -> [Int] {
            let sorted = list.sorted { a, b in
                let x = nodes[a], y = nodes[b]
                if x.isDir != y.isDir { return x.isDir }
                let order = x.name.localizedStandardCompare(y.name)
                return order == .orderedSame ? x.path < y.path : order == .orderedAscending
            }
            for i in sorted {
                nodes[i].depth = depth
                nodes[i].key = nodes[i].path.precomposedStringWithCanonicalMapping.lowercased()
                if nodes[i].isDir {
                    folders += 1
                    let children = finish(nodes[i].children, depth: depth + 1)
                    nodes[i].children = children
                    nodes[i].fileCount = children.reduce(0) { $0 + (nodes[$1].isDir ? nodes[$1].fileCount : 1) }
                } else {
                    files += 1
                }
            }
            return sorted
        }
        roots = finish(roots, depth: 0)
        self.nodes = nodes
        self.roots = roots
        self.files = files
        self.folders = folders
    }

    var isEmpty: Bool { roots.isEmpty }

    /// Open at first: a lone top folder (a release tarball's), nothing else.
    var defaultExpanded: Set<String> {
        roots.count == 1 && nodes[roots[0]].isDir ? [nodes[roots[0]].path] : []
    }

    var folderPaths: Set<String> { Set(nodes.lazy.filter(\.isDir).map(\.path)) }

    /// The rows shown, in order (indices into `nodes`): open folders' children under them. With a filter, the entries
    /// whose path contains it and the folders above them, all open.
    func rows(expanded: Set<String>, filter: String = "") -> [Int] {
        let q = filter.trimmingCharacters(in: .whitespacesAndNewlines).precomposedStringWithCanonicalMapping.lowercased()
        var out: [Int] = []
        if q.isEmpty {
            func walkOpen(_ list: [Int]) {
                for i in list {
                    out.append(i)
                    if nodes[i].isDir, expanded.contains(nodes[i].path) { walkOpen(nodes[i].children) }
                }
            }
            walkOpen(roots)
            return out
        }
        func walkMatches(_ list: [Int]) -> Bool {
            var any = false
            for i in list {
                let hit = nodes[i].key.range(of: q, options: .literal) != nil
                guard nodes[i].isDir else {
                    if hit { out.append(i); any = true }
                    continue
                }
                let at = out.count
                out.append(i)
                if walkMatches(nodes[i].children) || hit { any = true } else { out.removeSubrange(at...) }
            }
            return any
        }
        _ = walkMatches(roots)
        return out
    }
}

/// Why a file in an archive can't be opened from the list, or nil when it can (or is a folder).
nonisolated enum ArchiveEntryBlock: Equatable, Sendable {
    case symlink(target: String?)
    case encrypted
    case tooLarge(max: Int64)

    static func of(_ node: ArchiveTree.Node, maxEntryBytes: Int64) -> ArchiveEntryBlock? {
        guard !node.isDir else { return nil }
        if node.symlink { return .symlink(target: node.linkTarget) }
        if node.encrypted { return .encrypted }
        if node.sizeKnown, maxEntryBytes > 0, node.size > maxEntryBytes { return .tooLarge(max: maxEntryBytes) }
        return nil
    }

    /// What a tap on the row says.
    var hint: String {
        switch self {
        case .symlink: String(localized: "Links inside archives can’t be opened.")
        case .encrypted: String(localized: "This file is encrypted and can’t be previewed.")
        case .tooLarge(let max): String(localized: "This file is larger than \(max.storageText). Download the archive to open it.")
        }
    }
}

/// What the page says when the hub or the computer refuses an archive or one of its entries: plain words, never the
/// hub's code or the node's method. Mirrors the web's `archiveErrorCopy`.
nonisolated enum ArchiveProblem: Equatable, Sendable {
    case encrypted
    case corrupt
    case unsupported
    /// The archive is past the node's limits (size scanned, number of entries).
    case archiveTooLarge
    /// One entry is past the per-entry limit.
    case entryTooLarge
    case symlink
    case invalidEntry
    case notFound
    /// The archive changed since it was listed: list it again.
    case changed
    /// Anything else (the computer offline, a time-out): the hub's own plain words when it has some.
    case failed(listing: Bool, detail: String?)

    /// nil when the hub or the computer cannot open archives at all (an older node, 409 `node_outdated`; an older hub
    /// without the route, a plain 404 to the listing): the viewer falls back to downloading the archive.
    static func of(_ error: any Error, listing: Bool) -> ArchiveProblem? {
        guard let api = error as? APIError else { return .failed(listing: listing, detail: plainDetail(error.shown)) }
        switch api.code {
        case "node_outdated": return listing ? nil : .failed(listing: false, detail: nil)
        case "archive_encrypted": return .encrypted
        case "archive_corrupt": return .corrupt
        case "archive_unsupported": return .unsupported
        case "archive_too_large": return listing ? .archiveTooLarge : .entryTooLarge
        case "archive_symlink": return .symlink
        case "archive_invalid_entry": return .invalidEntry
        case "not_found": return .notFound
        case "file_changed": return .changed
        case nil where listing && api.status == 404: return nil
        default:
            let raw = api.userMessage ?? (api.status >= 500 ? nil : api.shown)
            return .failed(listing: listing, detail: plainDetail(raw))
        }
    }

    /// Keeps plain-language explanations while hiding internal RPC method names, raw codes, or HTTP status suffixes.
    private static func plainDetail(_ raw: String?) -> String? {
        guard let text = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else { return nil }
        let lower = text.lowercased()
        let leaks = ["file.archive", "/file/archive", "/api/v1/", "archive_", "node_outdated", "file_changed", "http "]
        if leaks.contains(where: lower.contains) { return nil }
        return text
    }

    var title: String {
        switch self {
        case .encrypted: String(localized: "Password-Protected Archive")
        case .corrupt: String(localized: "Couldn’t Read This Archive")
        case .unsupported: String(localized: "Archive Format Not Supported")
        case .archiveTooLarge: String(localized: "Archive Is Too Large to Preview")
        case .entryTooLarge: String(localized: "File Is Too Large to Open Here")
        case .symlink: String(localized: "Can’t Open Link")
        case .invalidEntry: String(localized: "Can’t Open This Item")
        case .notFound: String(localized: "File Not Found")
        case .changed: String(localized: "Archive Changed")
        case .failed(let listing, _): listing ? String(localized: "Couldn’t Open Archive") : String(localized: "Couldn’t Open This File")
        }
    }

    var message: String {
        switch self {
        case .encrypted: String(localized: "This archive is encrypted, so its contents can’t be previewed. Download it to open it on your device.")
        case .corrupt: String(localized: "The archive seems to be damaged or incomplete.")
        case .unsupported: String(localized: "Preview isn’t available for this kind of archive yet. You can still download it.")
        case .archiveTooLarge: String(localized: "This archive is too big, or holds too many files, to preview here. Download it to open it on your device.")
        case .entryTooLarge: String(localized: "This file is bigger than preview allows. Download the archive to open it.")
        case .symlink: String(localized: "Links inside archives are shown for reference and can’t be opened.")
        case .invalidEntry: String(localized: "This item can’t be previewed from the archive.")
        case .notFound: String(localized: "The archive or this file is no longer there.")
        case .changed: String(localized: "The archive changed while it was being read. Reload it to see what’s in it now.")
        case .failed(_, let detail): detail ?? String(localized: "Try again in a moment.")
        }
    }

    var symbol: String {
        switch self {
        case .encrypted: Theme.Icon.encrypted
        case .notFound: Theme.Icon.missingFile
        case .unsupported: Theme.Icon.fileArchive
        default: Theme.Icon.error
        }
    }

    /// Worth trying again as it is: a failure that may pass.
    var retryable: Bool { if case .failed = self { true } else { false } }
}
