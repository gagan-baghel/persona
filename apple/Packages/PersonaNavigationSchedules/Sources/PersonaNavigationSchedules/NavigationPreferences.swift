import Foundation
import PersonaWire

/// The whole navigation document. Edits sent to the hub still patch only the field that changed.
public struct NavigationPreferences: Codable, Sendable {
    public var pages: NavigationArrangement?
    public let sidebarOmitted: [NavigationPageID]?
    let isVisibilityOnly: Bool
    private let extra: [String: JSONValue]

    private enum CodingKeys: String, CodingKey {
        case pages
        case sidebarOmitted = "sidebar_omitted"
    }

    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        pages = try fields.decodeIfPresent(NavigationArrangement.self, forKey: .pages)
        if pages != nil {
            let pageFields = try fields.nestedContainer(keyedBy: NavigationArrangement.CodingKeys.self, forKey: .pages)
            isVisibilityOnly = pageFields.contains(.hidden) && pageFields.allKeys.count == 1
        } else {
            isVisibilityOnly = false
        }
        let keys = try fields.decodeIfPresent([String].self, forKey: .sidebarOmitted)
        var seen = Set<NavigationPageID>()
        sidebarOmitted = keys?.compactMap { key in
            // Accept the older cross-client spellings while preserving extension and future keys.
            let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, trimmed != "settings" else { return nil }
            let canonical = switch trimmed {
            case "knowledge": "kb"
            case "schedules": "routines"
            case "token_usage": "machines"
            default: trimmed
            }
            let id = NavigationPageID(rawValue: canonical)
            return seen.insert(id).inserted ? id : nil
        }
        extra = try decoder.otherFields(excluding: CodingKeys.self)
    }

    public func encode(to encoder: any Encoder) throws {
        try extra.encode(to: encoder)
        var fields = encoder.container(keyedBy: CodingKeys.self)
        try fields.encodeIfPresent(pages, forKey: .pages)
        try fields.encodeIfPresent(sidebarOmitted, forKey: .sidebarOmitted)
    }
}

private struct Field: CodingKey {
    let stringValue: String
    var intValue: Int? { nil }
    init(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}

extension Decoder {
    /// Retain fields owned by newer clients without decoding the known values a second time.
    func otherFields<Key: CodingKey>(excluding: Key.Type) throws -> [String: JSONValue] {
        let fields = try container(keyedBy: Field.self)
        var extra: [String: JSONValue] = [:]
        for key in fields.allKeys where Key(stringValue: key.stringValue) == nil {
            extra[key.stringValue] = try fields.decode(JSONValue.self, forKey: key)
        }
        return extra
    }
}
