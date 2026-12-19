import Foundation

/// Who last filed an Inbox item. Older hubs and untouched items may omit folder_by.
public nonisolated enum FolderBy: Codable, Hashable, Sendable {
    case model
    case user
    case unknown(String)

    public init(from decoder: Decoder) throws {
        switch try decoder.singleValueContainer().decode(String.self) {
        case "model": self = .model
        case "user": self = .user
        case let raw: self = .unknown(raw)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .model: try container.encode("model")
        case .user: try container.encode("user")
        case .unknown(let raw): try container.encode(raw)
        }
    }
}

/// Folder projection of a listed Inbox item, including the item returned by a move.
public nonisolated struct InboxFolderItemFields: Codable, Hashable, Sendable {
    public let folder: String?
    public let folderBy: FolderBy?
    public let doneAt: Date?

    public init(folder: String? = nil, folderBy: FolderBy? = nil, doneAt: Date? = nil) {
        self.folder = folder
        self.folderBy = folderBy
        self.doneAt = doneAt
    }

    private enum CodingKeys: String, CodingKey {
        case folder
        case folderBy = "folder_by"
        case doneAt = "done_at"
    }
}

/// The hub's count for items filed at this exact path, including recent done items.
public nonisolated struct InboxFolder: Codable, Hashable, Sendable {
    public let path: String
    public let count: Int
    public let open: Int

    public init(path: String, count: Int, open: Int) {
        self.path = path
        self.count = count
        self.open = open
    }
}

/// Response to GET and PUT /api/v1/inbox/folders. The hub orders folders by usage.
public nonisolated struct InboxFolderState: Codable, Hashable, Sendable {
    public let enabled: Bool
    public let rules: String
    public let folders: [InboxFolder]

    public init(enabled: Bool, rules: String, folders: [InboxFolder]) {
        self.enabled = enabled
        self.rules = rules
        self.folders = folders
    }
}

/// Only supplied settings change. An empty rules string clears the rules.
public nonisolated struct InboxFolderSettingsPatch: Encodable, Sendable {
    public let enabled: Bool?
    public let rules: String?

    public init(enabled: Bool? = nil, rules: String? = nil) {
        self.enabled = enabled
        self.rules = rules
    }
}

/// The body of PUT /api/v1/inbox/{id}/folder.
public nonisolated enum InboxFolderMove: Encodable, Sendable {
    case path(String)
    case unfiled
    case letAIDecide

    private enum CodingKeys: String, CodingKey { case folder }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .path(let path): try container.encode(path, forKey: .folder)
        case .unfiled: try container.encode("", forKey: .folder)
        case .letAIDecide: try container.encodeNil(forKey: .folder)
        }
    }
}

/// Request components for the app's authenticated Inbox transport.
public nonisolated struct InboxFolderRequest: Sendable {
    public enum Method: String, Sendable {
        case get = "GET"
        case put = "PUT"
    }

    public enum Sources: String, Sendable {
        case all
    }

    public let method: Method
    public let percentEncodedPath: String
    public let query: [String: String]
    public let body: (any Encodable & Sendable)?

    private static let foldersPath = "/api/v1/inbox/folders"

    /// Returns InboxFolderState.
    public static func get(sources: Sources? = nil) -> Self {
        Self(method: .get, percentEncodedPath: foldersPath, query: sourceQuery(sources), body: nil)
    }

    /// Returns the updated InboxFolderState.
    public static func updateSettings(_ patch: InboxFolderSettingsPatch, sources: Sources? = nil) -> Self {
        Self(method: .put, percentEncodedPath: foldersPath, query: sourceQuery(sources), body: patch)
    }

    /// Returns the full listed item. InboxFolderItemFields can decode its folder fields.
    public static func move(_ item: InboxItemID, to folder: InboxFolderMove) -> Self {
        let id = HubPath.segment(item.rawValue)
        return Self(method: .put, percentEncodedPath: "/api/v1/inbox/\(id)/folder", query: [:], body: folder)
    }

    private static func sourceQuery(_ sources: Sources?) -> [String: String] {
        sources.map { ["sources": $0.rawValue] } ?? [:]
    }
}
