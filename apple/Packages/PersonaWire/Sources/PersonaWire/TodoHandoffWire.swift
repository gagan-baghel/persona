import Foundation

/// Estimated usage for the context sent with a to-do continuation.
public nonisolated struct TodoHandoffBudget: Decodable, Hashable, Sendable {
    public let limitTokens: Int
    public let reservedTokens: Int?
    public let keptTokens: Int
    public let omittedItems: Int

    enum CodingKeys: String, CodingKey {
        case limitTokens = "limit_tokens", reservedTokens = "reserved_tokens"
        case keptTokens = "kept_tokens", omittedItems = "omitted_items"
    }
}

/// A contribution to the handoff from an exact range of a source transcript.
public nonisolated struct HandoffSourceRange: Decodable, Hashable, Sendable {
    public let machineID: String
    public let sessionID: String
    public let agent: String?
    public let fromSeq: Int
    public let toSeq: Int
    public let itemCount: Int?
    public let truncated: Bool?
    public let history: String?
    public let omitted: Bool?

    enum CodingKeys: String, CodingKey {
        case machineID = "machine_id", sessionID = "session_id"
        case fromSeq = "from_seq", toSeq = "to_seq", itemCount = "item_count"
        case agent, truncated, history, omitted
    }
}

/// Additive fields embedded at the top level of a handoff record.
public nonisolated struct TodoHandoffMetadata: Decodable, Hashable, Sendable {
    public let sourceModel: String?
    public let sourceTier: String?
    public let targetModel: String?
    public let targetTier: String?
    public let budget: TodoHandoffBudget?

    enum CodingKeys: String, CodingKey {
        case sourceModel = "source_model", sourceTier = "source_tier"
        case targetModel = "target_model", targetTier = "target_tier"
        case budget
    }
}

public nonisolated enum TodoHandoffDeliveryStatus: String, Decodable, Hashable, Sendable {
    case pending, accepted, rejected, unknown

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = Self(rawValue: raw) ?? .unknown
    }
}

public nonisolated struct TodoContextHandoff: Decodable, Hashable, Sendable, Identifiable {
    public let id: String
    public let operationID: String?
    public let summary: String
    public let targetMachine: String?
    public let targetSession: String?
    public let sourceRanges: [HandoffSourceRange]
    public let deliveryStatus: TodoHandoffDeliveryStatus?
    public let deliveryError: String?
    public let deliveredAt: Date?
    public let metadata: TodoHandoffMetadata

    enum CodingKeys: String, CodingKey {
        case id, summary, operationID = "operation_id"
        case targetMachine = "target_machine", targetSession = "target_session"
        case sourceRanges = "source_ranges", deliveryStatus = "delivery_status"
        case deliveryError = "delivery_error", deliveredAt = "delivered_at"
    }

    public init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        id = try fields.decode(String.self, forKey: .id)
        operationID = try fields.decodeIfPresent(String.self, forKey: .operationID)
        summary = try fields.decode(String.self, forKey: .summary)
        targetMachine = try fields.decodeIfPresent(String.self, forKey: .targetMachine)
        targetSession = try fields.decodeIfPresent(String.self, forKey: .targetSession)
        sourceRanges = try fields.decodeIfPresent([HandoffSourceRange].self, forKey: .sourceRanges) ?? []
        deliveryStatus = try fields.decodeIfPresent(TodoHandoffDeliveryStatus.self, forKey: .deliveryStatus)
        deliveryError = try fields.decodeIfPresent(String.self, forKey: .deliveryError)
        deliveredAt = try fields.decodeIfPresent(Date.self, forKey: .deliveredAt)
        metadata = try TodoHandoffMetadata(from: decoder)
    }
}

/// Preview and launch describe the same operation. An uncertain reply can be retried with its original ID.
public nonisolated struct TodoHandoffRequest: Encodable, Sendable {
    public enum Target: Equatable, Sendable {
        case role(String, rerun: Bool)
        case engine(String, machine: String)
    }

    public let operationID: UUID
    public let target: Target
    public let preview: Bool

    public init(operationID: UUID, target: Target, preview: Bool) {
        self.operationID = operationID
        self.target = target
        self.preview = preview
    }

    enum CodingKeys: String, CodingKey {
        case operationID = "operation_id"
        case machine, launcher, tier, preview, rerun
    }

    public func encode(to encoder: Encoder) throws {
        var fields = encoder.container(keyedBy: CodingKeys.self)
        try fields.encode(operationID, forKey: .operationID)
        if preview { try fields.encode(true, forKey: .preview) }
        switch target {
        case .role(let tier, let rerun):
            try fields.encode(tier, forKey: .tier)
            if rerun { try fields.encode(true, forKey: .rerun) }
        case .engine(let launcher, let machine):
            try fields.encode(launcher, forKey: .launcher)
            try fields.encode(machine, forKey: .machine)
        }
    }
}
