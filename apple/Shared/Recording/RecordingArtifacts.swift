import Foundation
import PersonaWire

/// One shared online-meeting material returned by `GET /api/v1/recordings/{id}/artifacts` (magic-share documents and
/// in-meeting chat images, files, or links). When `hasImage` is true, `GET /api/v1/recordings/{id}/artifacts/{n}`
/// serves the stored image bytes.
nonisolated struct RecordingArtifact: Codable, Hashable, Identifiable, Sendable {
    /// Counts from 1 per recording, never reused.
    var n: Int
    /// Stable deduplication key (magic-share ID, canonical URL hash, or chat message resource key).
    var id: String
    /// `"doc"`, `"image"`, `"file"`, or `"link"`.
    var kind: String
    /// `"magic_share"` or `"chat"`.
    var source: String
    /// Seconds from the start of the recording.
    var at: Double
    /// RFC 3339 when the material was shared.
    var sharedAt: String?
    /// RFC 3339 when a Magic Share session ended.
    var endedAt: String?
    var sharer: String?
    var shareID: String?
    var title: String?
    var url: String?
    var content: String?
    var caption: String?
    var note: String?
    var unreadableReason: String?
    var hasImage: Bool
    var mime: String?
    var width: Int?
    var height: Int?
    var cited: Bool
    var addedAt: String?

    init(n: Int, id: String, kind: String = "doc", source: String = "magic_share", at: Double = 0,
         sharedAt: String? = nil, endedAt: String? = nil, sharer: String? = nil, shareID: String? = nil,
         title: String? = nil, url: String? = nil, content: String? = nil, caption: String? = nil, note: String? = nil,
         unreadableReason: String? = nil, hasImage: Bool = false, mime: String? = nil, width: Int? = nil,
         height: Int? = nil, cited: Bool = false, addedAt: String? = nil) {
        self.n = n
        self.id = id
        self.kind = kind
        self.source = source
        self.at = at
        self.sharedAt = sharedAt
        self.endedAt = endedAt
        self.sharer = sharer
        self.shareID = shareID
        self.title = title
        self.url = url
        self.content = content
        self.caption = caption
        self.note = note
        self.unreadableReason = unreadableReason
        self.hasImage = hasImage
        self.mime = mime
        self.width = width
        self.height = height
        self.cited = cited
        self.addedAt = addedAt
    }

    enum CodingKeys: String, CodingKey {
        case n, id, kind, source, at, sharer, title, url, content, caption, note, mime, width, height, cited
        case sharedAt = "shared_at"
        case endedAt = "ended_at"
        case shareID = "share_id"
        case unreadableReason = "unreadable_reason"
        case hasImage = "has_image"
        case addedAt = "added_at"
    }

    init(from decoder: Decoder) throws {
        guard let cleaned = Self.clean(try JSONValue(from: decoder)) else {
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "invalid artifact"))
        }
        self = cleaned
    }

    /// Validated `http` or `https` link, or nil when absent or unsafe.
    var safeURL: URL? { RecordingArtifactLink.safeURL(url) }

    /// Scroll-target row identifier shared with `ScrollViewProxy.scrollTo(_:)`.
    var anchorID: String { RecordingArtifactAnchor.id(n) }

    /// Display title: explicit title, else raw URL, else localized "Material N".
    var displayTitle: String { RecordingArtifactPresentation.displayTitle(n: n, title: title, url: url) }

    /// SF Symbol token from `Theme.Icon` for this artifact's kind.
    var iconSymbol: String { RecordingArtifactPresentation.iconSymbol(for: kind) }

    /// Localized source label ("Magic Share" or "Meeting chat").
    var sourceLabel: String { RecordingArtifactPresentation.sourceLabel(for: source) }

    /// Whether the row should show the unavailable-content reason (no extracted text and no downloaded image).
    var showsUnreadableReason: Bool { content == nil && !hasImage && unreadableReason != nil }

    /// Cleans one JSON object defensively: requires a positive integer `n` and a non-blank `id`.
    static func clean(_ value: JSONValue) -> RecordingArtifact? {
        guard case .object(let o) = value,
              let n = positiveInt(o["n"]),
              let id = nonBlank(o["id"]) else { return nil }
        let at: Double = if case .number(let seconds)? = o["at"], seconds.isFinite { max(0, seconds) } else { 0 }
        return RecordingArtifact(
            n: n,
            id: id,
            kind: nonBlank(o["kind"]) ?? "doc",
            source: nonBlank(o["source"]) ?? "magic_share",
            at: at,
            sharedAt: nonBlank(o["shared_at"]),
            endedAt: nonBlank(o["ended_at"]),
            sharer: nonBlank(o["sharer"]),
            shareID: nonBlank(o["share_id"]),
            title: nonBlank(o["title"]),
            url: nonBlank(o["url"]),
            content: nonBlank(o["content"]),
            caption: nonBlank(o["caption"]),
            note: nonBlank(o["note"]),
            unreadableReason: nonBlank(o["unreadable_reason"]),
            hasImage: o["has_image"] == .bool(true),
            mime: nonBlank(o["mime"]),
            width: positiveInt(o["width"]),
            height: positiveInt(o["height"]),
            cited: o["cited"] == .bool(true),
            addedAt: nonBlank(o["added_at"])
        )
    }

    /// Decodes `GET /api/v1/recordings/{id}/artifacts` (`{"artifacts": [...]}`) defensively, sorted oldest first by `n`.
    /// Malformed entries are skipped without dropping valid ones; returns nil if the outer response is not a valid list payload.
    static func decodeList(from data: Data) -> [RecordingArtifact]? {
        guard let root = try? JSON.decoder.decode(JSONValue.self, from: data),
              case .object(let o) = root else { return nil }
        guard let raw = o["artifacts"] else { return nil }
        if case .null = raw { return [] }
        guard case .array(let entries) = raw else { return nil }
        return entries.compactMap(Self.clean).sorted { $0.n < $1.n }
    }

    private static func nonBlank(_ value: JSONValue?) -> String? {
        guard case .string(let s)? = value else { return nil }
        let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func positiveInt(_ value: JSONValue?) -> Int? {
        guard case .number(let n)? = value, n.isFinite, n >= 1, n.rounded() == n, let whole = Int(exactly: n) else { return nil }
        return whole
    }
}

/// Safe `http(s)`-only URL validation for shared meeting artifacts and minutes references (mirrors Web `safeWebURL`).
nonisolated enum RecordingArtifactLink {
    /// Returns a URL only when `raw` is a syntactically valid `http://` or `https://` URL with a non-empty host,
    /// no ASCII control characters, no user/password credentials, and no `@` or `\` in its authority segment.
    static func safeURL(_ raw: String?) -> URL? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return nil }
        guard !trimmed.unicodeScalars.contains(where: { $0.value <= 0x1F || $0.value == 0x7F }) else { return nil }
        let lower = trimmed.lowercased()
        let prefixLength: Int
        if lower.hasPrefix("https://") {
            prefixLength = 8
        } else if lower.hasPrefix("http://") {
            prefixLength = 7
        } else {
            return nil
        }
        let afterScheme = trimmed.dropFirst(prefixLength)
        let authorityEnd = afterScheme.firstIndex(where: { $0 == "/" || $0 == "?" || $0 == "#" }) ?? afterScheme.endIndex
        let authority = afterScheme[..<authorityEnd]
        guard !authority.isEmpty, !authority.contains("@"), !authority.contains("\\") else { return nil }
        guard let components = URLComponents(string: trimmed),
              let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty,
              components.user == nil, components.password == nil,
              let url = components.url else { return nil }
        return url
    }
}

/// Scroll-target identifier shared by the Shared material list and inline minutes citations.
nonisolated enum RecordingArtifactAnchor {
    static func id(_ n: Int) -> String { "recording-artifact-\(n)" }
}

/// Shared pure presentation helpers for recording artifacts and minutes references.
nonisolated enum RecordingArtifactPresentation {
    /// SF Symbol token for an artifact's kind (`doc`, `image`, `file`, `link`).
    static func iconSymbol(for kind: String) -> String {
        switch kind {
        case "image": Theme.Icon.photo
        case "file": Theme.Icon.file
        case "link": Theme.Icon.web
        default: Theme.Icon.document
        }
    }

    /// Localized source label (`chat` -> Meeting chat; otherwise Magic Share).
    static func sourceLabel(for source: String) -> String {
        source == "chat"
            ? String(localized: "Meeting chat [Recording Artifact]")
            : String(localized: "Magic Share [Recording Artifact]")
    }

    /// Fallback display title when an artifact or reference has no explicit title.
    static func displayTitle(n: Int, title: String?, url: String?) -> String {
        if let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { return title }
        if let url = url?.trimmingCharacters(in: .whitespacesAndNewlines), !url.isEmpty { return url }
        return String(localized: "Material \(n) [Recording Artifact]")
    }
}

/// Localized display name for a recording's `meta.device` (`phone`, `watch`, `computer`, `lark`).
nonisolated enum RecordingDeviceLabel {
    static func title(for device: String) -> String {
        switch device {
        case "watch": String(localized: "Apple Watch [Meeting Device]")
        case "computer": String(localized: "Computer [Meeting Device]")
        case "lark": String(localized: "Feishu meeting bot [Meeting Device]")
        default: String(localized: "Phone [Meeting Device]")
        }
    }
}
