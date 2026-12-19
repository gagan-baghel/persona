import Foundation

/// The optional evidence attached to an Assistant question. Keep its fallback readable independently of its layout.
public nonisolated struct InteractionContextView: Codable, Hashable, Sendable {
    public let fallback: String
    public let view: ExtensionView?

    public var textOnly: Self { Self(fallback: fallback, view: nil) }

    private init(fallback: String, view: ExtensionView?) {
        self.fallback = fallback
        self.view = view
    }

    private enum CodingKeys: String, CodingKey { case fallback, title, sections, layout }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let fallback = try container.decode(String.self, forKey: .fallback)
        guard !fallback.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw DecodingError.dataCorruptedError(forKey: .fallback, in: container, debugDescription: "Expected plain-text evidence.")
        }
        self.fallback = fallback
        #if os(watchOS)
        view = nil
        #else
        let sections = (try? container.decode([ExtensionSection].self, forKey: .sections)) ?? []
        view = sections.allSatisfy(\.items.isEmpty) ? nil : ExtensionView(
            title: try? container.decodeIfPresent(String.self, forKey: .title),
            sections: sections,
            layout: try? container.decodeIfPresent(String.self, forKey: .layout),
            fallback: fallback
        )
        #endif
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(fallback, forKey: .fallback)
        try container.encodeIfPresent(view?.title, forKey: .title)
        try container.encodeIfPresent(view?.sections, forKey: .sections)
        try container.encodeIfPresent(view?.layout, forKey: .layout)
    }
}
