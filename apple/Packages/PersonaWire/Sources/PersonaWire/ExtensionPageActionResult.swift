import Foundation

/// The HTTP page boundary. Generated DTOs deliberately tolerate missing or malformed
/// fields for older views. Check the intent before that projection can lose a key,
/// a null, or a competing navigation instruction (including `pop: false`).
public nonisolated struct ExtensionPageActionResult: Decodable, Sendable {
    public let result: ExtensionActionResult

    public init(from decoder: Decoder) throws {
        let keys = try decoder.container(keyedBy: ExtensionActionResult.CodingKeys.self)
        if keys.contains(.conversation) {
            guard !keys.contains(.openUrl), !keys.contains(.push), !keys.contains(.pop) else {
                throw ExtensionStreamJSON.Failure.schema
            }
            // Only validate keys this client understands. A present known key must still be a string.
            let intent = try keys.nestedContainer(keyedBy: ExtensionConversationIntent.CodingKeys.self, forKey: .conversation)
            var fields: [String: ExtensionStreamJSON] = [:]
            for key in intent.allKeys {
                fields[key.stringValue] = .string(try intent.decode(String.self, forKey: key))
            }
            try ExtensionStreamSchema.check(.object(fields), definition: "ConversationIntent", file: "workspace.schema.json")
        }
        result = try ExtensionActionResult(from: decoder)
    }
}

public nonisolated extension ExtensionView {
    /// Used at disk boundaries. Walk the encoded view, including nested pages and action menus.
    var allowsPersistentCache: Bool {
        guard noCache != true, let data = try? JSONEncoder().encode(self),
              let payload = try? JSONDecoder().decode(JSONValue.self, from: data) else { return false }
        return !payload.containsPrivateExtensionContent
    }
}

nonisolated extension JSONValue {
    var containsPrivateExtensionContent: Bool {
        switch self {
        case .object(let object):
            return object["no_cache"] == .bool(true) || object["copy"]?["sensitive"] == .bool(true)
                || object.values.contains(where: \.containsPrivateExtensionContent)
        case .array(let array): return array.contains(where: \.containsPrivateExtensionContent)
        default: return false
        }
    }
}
