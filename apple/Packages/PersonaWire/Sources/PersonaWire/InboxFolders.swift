import Foundation

public nonisolated struct FolderNode: Equatable, Sendable {
    public let path: String
    public let name: String
    public fileprivate(set) var count: Int
    public fileprivate(set) var open: Int

    public init(path: String, name: String, count: Int, open: Int) {
        self.path = path
        self.name = name
        self.count = count
        self.open = open
    }
}

public nonisolated struct FolderCrumb: Equatable, Sendable {
    public let name: String
    public let path: String

    public init(name: String, path: String) {
        self.name = name
        self.path = path
    }
}

public nonisolated struct UnfiledSummary: Equatable, Sendable {
    public let count: Int
    public let open: Int

    public init(count: Int, open: Int) {
        self.count = count
        self.open = open
    }
}

/// Folder navigation and counts over the items in the client's current Inbox list.
public nonisolated enum InboxFolders {
    /// The filter for items in no folder. An empty filter includes every item.
    public static let unfiledFilter = "/"
    private static let slash = UInt8(ascii: "/")
    private static let maxSegmentScalars = 40
    private static let maxDepth = 6
    private static let maxPathBytes = 200

    /// Mirrors normalizeFolder in server/internal/assistant/inbox_folders.go.
    public static func normalizeFolder(_ path: String) -> String {
        var segments: [String] = []
        var byteCount = 0
        for raw in path.unicodeScalars.split(whereSeparator: { $0 == "/" || $0 == "\\" }) {
            // Go treats control runes as spaces before splitting on Unicode whitespace.
            let words = raw.split {
                $0.properties.isWhitespace || $0.properties.generalCategory == .control
            }
            let normalized = words.map(String.init).joined(separator: " ")
            guard !normalized.isEmpty, normalized != ".", normalized != ".." else { continue }

            let clipped = normalized.unicodeScalars.prefix(maxSegmentScalars)
            let segment = String(clipped.last == " " ? clipped.dropLast() : clipped)
            let segmentBytes = segment.utf8.count
            guard segments.count < maxDepth, byteCount + segmentBytes + segments.count <= maxPathBytes else { break }

            segments.append(segment)
            byteCount += segmentBytes
        }
        return segments.joined(separator: "/")
    }

    public static func inFolderFilter(folder: String?, filter: String) -> Bool {
        if filter.isEmpty { return true }
        let path = folder ?? ""
        if filter == unfiledFilter { return path.isEmpty }
        return path.utf8.elementsEqual(filter.utf8) || path.utf8.starts(with: (filter + "/").utf8)
    }

    public static func folderName(_ path: String) -> String {
        let bytes = path.utf8
        guard let separator = bytes.lastIndex(of: slash) else { return path }
        return String(decoding: bytes.suffix(from: bytes.index(after: separator)), as: UTF8.self)
    }

    public static func folderCrumbs(_ path: String) -> [FolderCrumb] {
        guard !path.isEmpty, path != unfiledFilter else { return [] }
        var crumbs: [FolderCrumb] = []
        var prefix = ""
        for segment in path.utf8.split(separator: slash, omittingEmptySubsequences: false) {
            let name = String(decoding: segment, as: UTF8.self)
            if !crumbs.isEmpty { prefix += "/" }
            prefix += name
            crumbs.append(FolderCrumb(name: name, path: prefix))
        }
        return crumbs
    }

    /// Direct children of parent, including items deeper in each child's branch. The root parent is "".
    public static func childFolders(items: [InboxFolderItemFields], parent: String, locale: Locale = .current) -> [FolderNode] {
        let prefix = parent.isEmpty ? "" : parent + "/"
        let prefixBytes = prefix.utf8
        // Use bytes for identity so canonically equivalent spellings remain distinct, as on the hub and Web.
        var indices: [[UInt8]: Int] = [:]
        var nodes: [FolderNode] = []
        for item in items {
            guard let path = item.folder, !path.isEmpty, path.utf8.starts(with: prefixBytes) else { continue }
            let child = Array(path.utf8.dropFirst(prefixBytes.count).prefix(while: { $0 != slash }))
            let index = indices[child, default: nodes.count]
            if index == nodes.count {
                let name = String(decoding: child, as: UTF8.self)
                indices[child] = index
                nodes.append(FolderNode(path: prefix + name, name: name, count: 0, open: 0))
            }
            nodes[index].count += 1
            if item.doneAt == nil { nodes[index].open += 1 }
        }
        return nodes.sorted { $0.name.compare($1.name, locale: locale) == .orderedAscending }
    }

    public static func unfiledCount(items: [InboxFolderItemFields]) -> UnfiledSummary {
        var count = 0
        var open = 0
        for item in items where (item.folder ?? "").isEmpty {
            count += 1
            if item.doneAt == nil { open += 1 }
        }
        return UnfiledSummary(count: count, open: open)
    }

    /// Paths suggested for a move, including implicit ancestors of listed items.
    public static func knownFolders(items: [InboxFolderItemFields], locale: Locale = .current) -> [String] {
        var seen: Set<[UInt8]> = []
        var paths: [String] = []
        for item in items {
            for crumb in folderCrumbs(item.folder ?? "") where seen.insert(Array(crumb.path.utf8)).inserted {
                paths.append(crumb.path)
            }
        }
        return paths.sorted { $0.compare($1, locale: locale) == .orderedAscending }
    }
}
