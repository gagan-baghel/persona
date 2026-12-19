import Foundation

/// The library holds prompt content. Private layouts contain only references to it.
public struct SavedPrompt: Codable, Identifiable, Hashable, Sendable {
    public let id: String
    public let name: String
    public let text: String
    public let created_at: String?
    public let updated_at: String?

    public init(id: String, name: String, text: String, created_at: String? = nil, updated_at: String? = nil) {
        self.id = id
        self.name = name
        self.text = text
        self.created_at = created_at
        self.updated_at = updated_at
    }
}

public enum SavedPromptPlacement {
    public static let libraryPath = "/api/v1/assistant/saved-prompts"
    private static let prefix = "saved-prompt/fill_draft/"
    public static let region = UIPlacementRegion(id: UIPlacementRegionID("core/composer.saved-prompts")) {
        promptID($0) != nil
    }

    public static func entry(_ promptID: String) -> UIPlacementID { UIPlacementID(prefix + promptID) }

    static func promptID(_ entry: UIPlacementID) -> String? {
        guard entry.rawValue.hasPrefix(prefix) else { return nil }
        let id = entry.rawValue.dropFirst(prefix.count)
        return id.isEmpty || id.contains("/") ? nil : String(id)
    }

    public static func visibility(_ promptID: String, in projection: UIPlacementProjection?) -> UIPlacementVisibility {
        projection?.visibility(of: entry(promptID)) ?? .more
    }

    /// Joins placement order to the current library. Missing prompts cannot become shortcuts.
    public static func pinned(in projection: UIPlacementProjection?, library: [SavedPrompt]) -> [SavedPrompt] {
        (projection?.entries ?? []).compactMap { entry in
            guard entry.visibility == .pinned, let id = promptID(entry.id) else { return nil }
            return library.first { $0.id == id }
        }
    }

    public struct Library: Decodable, Sendable {
        public let prompts: [SavedPrompt]
    }
}
