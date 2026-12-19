import Foundation

/// A counts relay from the hub, live or replayed at connect. An explicit null ends the manager's stream.
public nonisolated struct CountsViewMessage: Decodable, Sendable {
    public static let feature = "counts_view"
    public static let messageType = "counts"

    public let manager: String
    public var view: CountsView? { payload?.view }
    let payload: CountsViewPayload?

    private enum CodingKeys: String, CodingKey { case type, manager, view }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        guard try c.decode(String.self, forKey: .type) == Self.messageType else {
            throw DecodingError.dataCorruptedError(forKey: .type, in: c, debugDescription: "Expected a counts message")
        }
        manager = try c.decode(String.self, forKey: .manager)
        guard !manager.isEmpty else {
            throw DecodingError.dataCorruptedError(forKey: .manager, in: c, debugDescription: "Missing counts manager")
        }
        // decodeNil throws on a missing key, which is distinct from a disconnect.
        payload = try c.decodeNil(forKey: .view) ? nil : c.decode(CountsViewPayload.self, forKey: .view)
    }
}

/// The fields used for ordering and projection must be present on the wire and in saved views.
/// The generated decoder remains tolerant of additions to the rows and optional fields.
nonisolated struct CountsViewPayload: Codable, Equatable, Sendable {
    let view: CountsView

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CountsView.CodingKeys.self)
        guard try !c.decode(CountsEpoch.self, forKey: .epoch).rawValue.isEmpty else {
            throw DecodingError.dataCorruptedError(forKey: .epoch, in: c, debugDescription: "Empty counts epoch")
        }
        guard try c.decode(Int.self, forKey: .rev) >= 0 else {
            throw DecodingError.dataCorruptedError(forKey: .rev, in: c, debugDescription: "Negative counts revision")
        }
        _ = try c.decode(Int64.self, forKey: .asOf)
        _ = try c.decode(String.self, forKey: .build)
        let counts = try c.nestedContainer(keyedBy: CountsViewCounts.CodingKeys.self, forKey: .counts)
        for id in counts.allKeys {
            let count = try counts.nestedContainer(keyedBy: CountsViewCount.CodingKeys.self, forKey: id)
            guard try count.decode(Int.self, forKey: .n) >= 0 else {
                throw DecodingError.dataCorruptedError(forKey: .n, in: count, debugDescription: "Negative count")
            }
        }
        view = try CountsView(from: decoder)
    }

    func encode(to encoder: Encoder) throws { try view.encode(to: encoder) }
}

/// The counts fields of one GET /api/v1/managers entry. An installation has an expiry and is outside the scope.
public nonisolated struct CountsRosterEntry: Codable, Equatable, Sendable {
    public let id: String
    public let online: Bool
    public let countsView: Bool?
    public let installing: String?

    public init(id: String, online: Bool, countsView: Bool? = nil, installing: String? = nil) {
        self.id = id
        self.online = online
        self.countsView = countsView
        self.installing = installing
    }

    private enum CodingKeys: String, CodingKey {
        case id, online, installing
        case countsView = "counts_view"
    }
}
