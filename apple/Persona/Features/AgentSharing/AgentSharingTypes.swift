import Foundation
import PersonaWire

// Frozen HTTP DTOs for Agent and Assistant conversation sharing (`docs/server/agent-sharing.md`, `docs/server/assistant-sharing.md`, `spec/fixtures/agent-sharing.json`).

/// Distinguishes computer Agent sessions from Persona assistant conversations so routes never mix.
nonisolated enum AgentShareTargetKind: String, Codable, Equatable, Sendable {
    case agent
    case assistant
}

/// Where the public share page opens for readers (`start` | `latest`, default `start`).
nonisolated enum AgentShareOpenAt: String, CaseIterable, Identifiable, Codable, Equatable, Sendable {
    case start
    case latest
    var id: String { rawValue }
}

/// Mutually exclusive message selection shapes sent to preview, create, and update endpoints.
nonisolated enum AgentShareSelection: Codable, Equatable, Sendable {
    case all
    case from(String)
    case individual([String])

    enum Mode: String, Codable, CaseIterable, Identifiable, Sendable {
        case all
        case from
        case individual
        var id: String { rawValue }
    }

    var mode: Mode {
        switch self {
        case .all: .all
        case .from: .from
        case .individual: .individual
        }
    }

    private enum CodingKeys: String, CodingKey {
        case mode
        case fromMessageID = "from_message_id"
        case messageIDs = "message_ids"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let mode = try c.decode(Mode.self, forKey: .mode)
        switch mode {
        case .all:
            self = .all
        case .from:
            self = .from(try c.decode(String.self, forKey: .fromMessageID))
        case .individual:
            self = .individual(try c.decode([String].self, forKey: .messageIDs))
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(mode, forKey: .mode)
        switch self {
        case .all:
            break
        case .from(let id):
            try c.encode(id, forKey: .fromMessageID)
        case .individual(let ids):
            try c.encode(ids, forKey: .messageIDs)
        }
    }
}

nonisolated struct AgentShareToolResult: Codable, Equatable, Sendable {
    var text: String

    /// The results a preview shows: a tool call that ended with nothing to publish is encoded as one result with empty
    /// text (`{"results":[{"text":""}]}`, #26757), which shows no Results heading and no empty row. A call with no result
    /// at all (`[]`, still running or interrupted) shows none either.
    static func shown(_ results: [Self]) -> [Self] {
        results.filter { !$0.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }
}

/// Tagged execution item attached to an assistant message when `show_tools` is enabled.
nonisolated enum AgentShareExecution: Codable, Equatable, Sendable {
    case text(String)
    case tool(toolID: String, name: String, arguments: String, results: [AgentShareToolResult])
    case agent(toolID: String, text: String)

    private enum CodingKeys: String, CodingKey {
        case kind, text, name, arguments, results
        case toolID = "tool_id"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let kind = try c.decode(String.self, forKey: .kind)
        switch kind {
        case "text":
            self = .text(try c.decodeIfPresent(String.self, forKey: .text) ?? "")
        case "tool":
            self = .tool(
                toolID: try c.decodeIfPresent(String.self, forKey: .toolID) ?? "",
                name: try c.decodeIfPresent(String.self, forKey: .name) ?? "",
                arguments: try c.decodeIfPresent(String.self, forKey: .arguments) ?? "",
                results: try c.decodeIfPresent([AgentShareToolResult].self, forKey: .results) ?? []
            )
        case "agent":
            self = .agent(
                toolID: try c.decodeIfPresent(String.self, forKey: .toolID) ?? "",
                text: try c.decodeIfPresent(String.self, forKey: .text) ?? ""
            )
        default:
            throw DecodingError.dataCorruptedError(forKey: .kind, in: c, debugDescription: "Unknown share execution kind")
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .text(let text):
            try c.encode("text", forKey: .kind)
            try c.encode(text, forKey: .text)
        case .tool(let toolID, let name, let arguments, let results):
            try c.encode("tool", forKey: .kind)
            try c.encode(toolID, forKey: .toolID)
            try c.encode(name, forKey: .name)
            try c.encode(arguments, forKey: .arguments)
            try c.encode(results, forKey: .results)
        case .agent(let toolID, let text):
            try c.encode("agent", forKey: .kind)
            try c.encode(toolID, forKey: .toolID)
            try c.encode(text, forKey: .text)
        }
    }
}

nonisolated struct AgentSharePublicMessage: Codable, Equatable, Identifiable, Sendable {
    var messageID: String
    var role: String
    var text: String
    var execution: [AgentShareExecution]?
    var id: String { messageID }

    enum CodingKeys: String, CodingKey {
        case messageID = "message_id"
        case role, text, execution
    }
}

nonisolated struct AgentShareCatalogMessage: Codable, Equatable, Identifiable, Sendable {
    var messageID: String
    var role: String
    var text: String
    var selectable: Bool
    var id: String { messageID }

    enum CodingKeys: String, CodingKey {
        case messageID = "message_id"
        case role, text, selectable
    }
}

nonisolated struct AgentShareCatalog: Codable, Equatable, Sendable {
    var canShare: Bool
    var reason: String?
    var canIncludeFuture: Bool
    var canClaim: Bool
    var claimKind: String?
    var snapshotID: String?
    var snapshotVersion: String?
    var expiresAt: String?
    var complete: Bool
    var totalMessages: Int
    var omittedMessages: Int
    var omissions: [String]
    var omissionCounts: [String: Int]
    var firstMessageAt: String?
    var lastMessageAt: String?
    var recentMessages: [AgentSharePublicMessage]?
    var automatedSummaryWarning: Bool
    var requiresInsecureTransportAck: Bool
    var transportWarning: String?
    var messages: [AgentShareCatalogMessage]
    var nextCursor: String?
    /// The assistant's name frozen on an assistant-conversation snapshot (#27354); nil for an Agent session and from
    /// older hubs. The sheet names the assistant's messages with it (`AgentSharingCopy.role`).
    var agentLabel: String?

    enum CodingKeys: String, CodingKey {
        case canShare = "can_share"
        case reason
        case canIncludeFuture = "can_include_future"
        case canClaim = "can_claim"
        case claimKind = "claim_kind"
        case snapshotID = "snapshot_id"
        case snapshotVersion = "snapshot_version"
        case expiresAt = "expires_at"
        case complete
        case totalMessages = "total_messages"
        case omittedMessages = "omitted_messages"
        case omissions
        case omissionCounts = "omission_counts"
        case firstMessageAt = "first_message_at"
        case lastMessageAt = "last_message_at"
        case recentMessages = "recent_messages"
        case automatedSummaryWarning = "automated_summary_warning"
        case requiresInsecureTransportAck = "requires_insecure_transport_ack"
        case transportWarning = "transport_warning"
        case messages
        case nextCursor = "next_cursor"
        case agentLabel = "agent_label"
    }

    init(canShare: Bool, reason: String? = nil, canIncludeFuture: Bool = false, canClaim: Bool = false,
         claimKind: String? = nil, snapshotID: String? = nil,
         snapshotVersion: String? = nil, expiresAt: String? = nil, complete: Bool = false,
         totalMessages: Int = 0, omittedMessages: Int = 0, omissions: [String] = [],
         omissionCounts: [String: Int] = [:], firstMessageAt: String? = nil, lastMessageAt: String? = nil,
         recentMessages: [AgentSharePublicMessage]? = nil, automatedSummaryWarning: Bool = false,
         requiresInsecureTransportAck: Bool = false, transportWarning: String? = nil,
         messages: [AgentShareCatalogMessage] = [], nextCursor: String? = nil, agentLabel: String? = nil) {
        self.canShare = canShare
        self.reason = reason
        self.canIncludeFuture = canIncludeFuture
        self.canClaim = canClaim
        self.claimKind = claimKind
        self.snapshotID = snapshotID
        self.snapshotVersion = snapshotVersion
        self.expiresAt = expiresAt
        self.complete = complete
        self.totalMessages = totalMessages
        self.omittedMessages = omittedMessages
        self.omissions = omissions
        self.omissionCounts = omissionCounts
        self.firstMessageAt = firstMessageAt
        self.lastMessageAt = lastMessageAt
        self.recentMessages = recentMessages
        self.automatedSummaryWarning = automatedSummaryWarning
        self.requiresInsecureTransportAck = requiresInsecureTransportAck
        self.transportWarning = transportWarning
        self.messages = messages
        self.nextCursor = nextCursor
        self.agentLabel = agentLabel
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        canShare = try c.decode(Bool.self, forKey: .canShare)
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        canIncludeFuture = try c.decodeIfPresent(Bool.self, forKey: .canIncludeFuture) ?? false
        canClaim = try c.decodeIfPresent(Bool.self, forKey: .canClaim) ?? false
        claimKind = try c.decodeIfPresent(String.self, forKey: .claimKind)
        snapshotID = try c.decodeIfPresent(String.self, forKey: .snapshotID)
        snapshotVersion = try c.decodeIfPresent(String.self, forKey: .snapshotVersion)
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt)
        complete = try c.decodeIfPresent(Bool.self, forKey: .complete) ?? false
        totalMessages = try c.decodeIfPresent(Int.self, forKey: .totalMessages) ?? 0
        omittedMessages = try c.decodeIfPresent(Int.self, forKey: .omittedMessages) ?? 0
        omissions = try c.decodeIfPresent([String].self, forKey: .omissions) ?? []
        omissionCounts = try c.decodeIfPresent([String: Int].self, forKey: .omissionCounts) ?? [:]
        firstMessageAt = try c.decodeIfPresent(String.self, forKey: .firstMessageAt)
        lastMessageAt = try c.decodeIfPresent(String.self, forKey: .lastMessageAt)
        recentMessages = try c.decodeIfPresent([AgentSharePublicMessage].self, forKey: .recentMessages)
        automatedSummaryWarning = try c.decodeIfPresent(Bool.self, forKey: .automatedSummaryWarning) ?? false
        requiresInsecureTransportAck = try c.decodeIfPresent(Bool.self, forKey: .requiresInsecureTransportAck) ?? false
        transportWarning = try c.decodeIfPresent(String.self, forKey: .transportWarning)
        messages = try c.decodeIfPresent([AgentShareCatalogMessage].self, forKey: .messages) ?? []
        nextCursor = try c.decodeIfPresent(String.self, forKey: .nextCursor)
        agentLabel = try c.decodeIfPresent(String.self, forKey: .agentLabel)
    }
}

/// Ownership confirmation result returned by `POST /api/v1/sessions/{mid}/{sid}/ownership-claim`.
nonisolated struct AgentShareOwnershipClaimResult: Codable, Equatable, Sendable {
    var ownerSubject: String
    var ownerRevision: Int64
    var incarnation: String
    var auditID: String

    enum CodingKeys: String, CodingKey {
        case ownerSubject = "owner_subject"
        case ownerRevision = "owner_revision"
        case incarnation
        case auditID = "audit_id"
    }
}

nonisolated struct AgentShareSelectionSummary: Codable, Equatable, Sendable {
    var mode: AgentShareSelection.Mode
    var count: Int
}

/// Metadata for a conversation share. Never emits `publicURL` in `description` / `debugDescription`.
nonisolated struct AgentShareMetadata: Codable, Equatable, Identifiable, Sendable, CustomStringConvertible, CustomDebugStringConvertible {
    enum Status: String, Codable, Equatable, Sendable { case active, revoked, expired }
    enum PublicationStatus: String, Codable, Equatable, Sendable { case frozen, live, paused }

    var shareID: String
    var revision: Int64
    var contentVersion: Int64
    var selection: AgentShareSelectionSummary
    var includeFuture: Bool
    var showTools: Bool
    var openAt: AgentShareOpenAt?
    var createdAt: String
    var updatedAt: String
    var expiresAt: String
    var status: Status
    var publicationStatus: PublicationStatus
    var pauseReason: String?
    var publicURL: String?
    var id: String { shareID }

    var effectiveOpenAt: AgentShareOpenAt { openAt ?? .start }

    var description: String {
        "AgentShareMetadata(shareID: \(shareID), status: \(status.rawValue), revision: \(revision))"
    }
    var debugDescription: String { description }

    enum CodingKeys: String, CodingKey {
        case shareID = "share_id"
        case revision
        case contentVersion = "content_version"
        case selection
        case includeFuture = "include_future"
        case showTools = "show_tools"
        case openAt = "open_at"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case expiresAt = "expires_at"
        case status
        case publicationStatus = "publication_status"
        case pauseReason = "pause_reason"
        case publicURL = "public_url"
    }

    init(
        shareID: String,
        revision: Int64,
        contentVersion: Int64,
        selection: AgentShareSelectionSummary,
        includeFuture: Bool,
        showTools: Bool,
        openAt: AgentShareOpenAt? = nil,
        createdAt: String,
        updatedAt: String,
        expiresAt: String,
        status: Status,
        publicationStatus: PublicationStatus,
        pauseReason: String? = nil,
        publicURL: String? = nil
    ) {
        self.shareID = shareID
        self.revision = revision
        self.contentVersion = contentVersion
        self.selection = selection
        self.includeFuture = includeFuture
        self.showTools = showTools
        self.openAt = openAt
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.expiresAt = expiresAt
        self.status = status
        self.publicationStatus = publicationStatus
        self.pauseReason = pauseReason
        self.publicURL = publicURL
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        shareID = try c.decode(String.self, forKey: .shareID)
        revision = try c.decode(Int64.self, forKey: .revision)
        contentVersion = try c.decode(Int64.self, forKey: .contentVersion)
        selection = try c.decode(AgentShareSelectionSummary.self, forKey: .selection)
        includeFuture = try c.decode(Bool.self, forKey: .includeFuture)
        showTools = try c.decode(Bool.self, forKey: .showTools)
        if let rawOpenAt = try c.decodeIfPresent(String.self, forKey: .openAt) {
            openAt = AgentShareOpenAt(rawValue: rawOpenAt)
        } else {
            openAt = nil
        }
        createdAt = try c.decode(String.self, forKey: .createdAt)
        updatedAt = try c.decode(String.self, forKey: .updatedAt)
        expiresAt = try c.decode(String.self, forKey: .expiresAt)
        status = try c.decode(Status.self, forKey: .status)
        publicationStatus = try c.decode(PublicationStatus.self, forKey: .publicationStatus)
        pauseReason = try c.decodeIfPresent(String.self, forKey: .pauseReason)
        publicURL = try c.decodeIfPresent(String.self, forKey: .publicURL)
    }
}

nonisolated enum AgentShareLifetime: Int, CaseIterable, Identifiable, Codable, Sendable {
    case oneDay = 1
    case threeDays = 3
    case sevenDays = 7
    case thirtyDays = 30
    var id: Int { rawValue }
}

nonisolated struct AgentShareCreatePolicy: Encodable, Equatable, Sendable {
    var snapshotID: String
    var snapshotVersion: String
    var selection: AgentShareSelection
    var includeFuture: Bool
    var showTools: Bool
    var openAt: AgentShareOpenAt = .start
    var expiresInDays: AgentShareLifetime

    enum CodingKeys: String, CodingKey {
        case snapshotID = "snapshot_id"
        case snapshotVersion = "snapshot_version"
        case selection
        case includeFuture = "include_future"
        case showTools = "show_tools"
        case openAt = "open_at"
        case expiresInDays = "expires_in_days"
    }
}

nonisolated struct AgentShareUpdatePolicy: Encodable, Equatable, Sendable {
    var expectedRevision: Int64
    var expectedContentVersion: Int64?
    var snapshotID: String?
    var snapshotVersion: String?
    var selection: AgentShareSelection?
    var removeMessageIDs: [String]?
    var includeFuture: Bool?
    var showTools: Bool?
    var openAt: AgentShareOpenAt?
    var expiresAt: String?

    enum CodingKeys: String, CodingKey {
        case expectedRevision = "expected_revision"
        case expectedContentVersion = "expected_content_version"
        case snapshotID = "snapshot_id"
        case snapshotVersion = "snapshot_version"
        case selection
        case removeMessageIDs = "remove_message_ids"
        case includeFuture = "include_future"
        case showTools = "show_tools"
        case openAt = "open_at"
        case expiresAt = "expires_at"
    }
}

nonisolated struct AgentShareAcknowledgement: Codable, Equatable, Sendable {
    var sensitiveContent: Bool?
    var policyVersion: Int?
    var previewID: String?
    var insecureTransport: Bool?

    init(
        sensitiveContent: Bool? = nil,
        policyVersion: Int? = nil,
        previewID: String? = nil,
        insecureTransport: Bool? = nil
    ) {
        self.sensitiveContent = sensitiveContent
        self.policyVersion = policyVersion
        self.previewID = previewID
        self.insecureTransport = insecureTransport
    }

    enum CodingKeys: String, CodingKey {
        case sensitiveContent = "sensitive_content"
        case policyVersion = "policy_version"
        case previewID = "preview_id"
        case insecureTransport = "insecure_transport"
    }
}

nonisolated struct AgentSharePreview: Codable, Equatable, Sendable {
    var previewID: String
    var expiresAt: String
    var policyVersion: Int
    var canCreate: Bool
    var reason: String?
    var selectedCount: Int
    var omittedCount: Int
    var omissions: [String]
    var omissionCounts: [String: Int]
    var automatedSummaryWarning: Bool
    var messages: [AgentSharePublicMessage]
    var nextCursor: String?
    var requiresInsecureTransportAck: Bool
    var transportWarning: String?
    /// The assistant's name frozen on the share an assistant-conversation preview would make or update (#27354); nil
    /// for an Agent session and from older hubs.
    var agentLabel: String?

    enum CodingKeys: String, CodingKey {
        case previewID = "preview_id"
        case expiresAt = "expires_at"
        case policyVersion = "policy_version"
        case canCreate = "can_create"
        case reason
        case selectedCount = "selected_count"
        case omittedCount = "omitted_count"
        case omissions
        case omissionCounts = "omission_counts"
        case automatedSummaryWarning = "automated_summary_warning"
        case messages
        case nextCursor = "next_cursor"
        case requiresInsecureTransportAck = "requires_insecure_transport_ack"
        case transportWarning = "transport_warning"
        case agentLabel = "agent_label"
    }

    init(previewID: String, expiresAt: String, policyVersion: Int, canCreate: Bool = true, reason: String? = nil,
         selectedCount: Int, omittedCount: Int, omissions: [String] = [], omissionCounts: [String: Int] = [:],
         automatedSummaryWarning: Bool = false, messages: [AgentSharePublicMessage], nextCursor: String? = nil,
         requiresInsecureTransportAck: Bool = false, transportWarning: String? = nil, agentLabel: String? = nil) {
        self.previewID = previewID
        self.expiresAt = expiresAt
        self.policyVersion = policyVersion
        self.canCreate = canCreate
        self.reason = reason
        self.selectedCount = selectedCount
        self.omittedCount = omittedCount
        self.omissions = omissions
        self.omissionCounts = omissionCounts
        self.automatedSummaryWarning = automatedSummaryWarning
        self.messages = messages
        self.nextCursor = nextCursor
        self.requiresInsecureTransportAck = requiresInsecureTransportAck
        self.transportWarning = transportWarning
        self.agentLabel = agentLabel
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        previewID = try c.decodeIfPresent(String.self, forKey: .previewID) ?? ""
        expiresAt = try c.decode(String.self, forKey: .expiresAt)
        policyVersion = try c.decode(Int.self, forKey: .policyVersion)
        canCreate = try c.decodeIfPresent(Bool.self, forKey: .canCreate) ?? true
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        selectedCount = try c.decode(Int.self, forKey: .selectedCount)
        omittedCount = try c.decode(Int.self, forKey: .omittedCount)
        omissions = try c.decodeIfPresent([String].self, forKey: .omissions) ?? []
        omissionCounts = try c.decodeIfPresent([String: Int].self, forKey: .omissionCounts) ?? [:]
        automatedSummaryWarning = try c.decodeIfPresent(Bool.self, forKey: .automatedSummaryWarning) ?? false
        messages = try c.decodeIfPresent([AgentSharePublicMessage].self, forKey: .messages) ?? []
        nextCursor = try c.decodeIfPresent(String.self, forKey: .nextCursor)
        requiresInsecureTransportAck = try c.decodeIfPresent(Bool.self, forKey: .requiresInsecureTransportAck) ?? false
        transportWarning = try c.decodeIfPresent(String.self, forKey: .transportWarning)
        agentLabel = try c.decodeIfPresent(String.self, forKey: .agentLabel)
    }
}

/// Never emit the bearer link or token in `description` / `debugDescription`.
nonisolated struct AgentShareCreateResponse: Codable, Equatable, Sendable, CustomStringConvertible, CustomDebugStringConvertible {
    var share: AgentShareMetadata
    var publicURL: String

    enum CodingKeys: String, CodingKey {
        case share
        case publicURL = "public_url"
    }

    var description: String { "AgentShareCreateResponse(redacted)" }
    var debugDescription: String { "AgentShareCreateResponse(redacted)" }
}

/// Returned by `POST .../{share_id}/link` when issuing a recoverable copyable link for a legacy hash-only share.
/// Never emits the bearer link or token in `description` / `debugDescription`.
nonisolated struct AgentShareIssueLinkResponse: Codable, Equatable, Sendable, CustomStringConvertible, CustomDebugStringConvertible {
    var share: AgentShareMetadata
    var publicURL: String
    var preservedPrevious: Bool?

    enum CodingKeys: String, CodingKey {
        case share
        case publicURL = "public_url"
        case preservedPrevious = "preserved_previous"
    }

    var description: String { "AgentShareIssueLinkResponse(redacted)" }
    var debugDescription: String { "AgentShareIssueLinkResponse(redacted)" }
}

nonisolated struct AgentShareListResponse: Codable, Equatable, Sendable {
    var shares: [AgentShareMetadata]

    init(shares: [AgentShareMetadata] = []) { self.shares = shares }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        shares = try c.decodeIfPresent([AgentShareMetadata].self, forKey: .shares) ?? []
    }

    enum CodingKeys: String, CodingKey { case shares }
}

nonisolated struct AgentShareDetailResponse: Codable, Equatable, Sendable {
    var share: AgentShareMetadata
    var canWiden: Bool
    var reason: String?
    var requiresInsecureTransportAck: Bool
    var transportWarning: String?

    enum CodingKeys: String, CodingKey {
        case share
        case canWiden = "can_widen"
        case reason
        case requiresInsecureTransportAck = "requires_insecure_transport_ack"
        case transportWarning = "transport_warning"
    }

    init(
        share: AgentShareMetadata,
        canWiden: Bool,
        reason: String? = nil,
        requiresInsecureTransportAck: Bool = false,
        transportWarning: String? = nil
    ) {
        self.share = share
        self.canWiden = canWiden
        self.reason = reason
        self.requiresInsecureTransportAck = requiresInsecureTransportAck
        self.transportWarning = transportWarning
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        share = try c.decode(AgentShareMetadata.self, forKey: .share)
        canWiden = try c.decode(Bool.self, forKey: .canWiden)
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        requiresInsecureTransportAck = try c.decodeIfPresent(Bool.self, forKey: .requiresInsecureTransportAck) ?? false
        transportWarning = try c.decodeIfPresent(String.self, forKey: .transportWarning)
    }
}

nonisolated struct AgentShareMessagePage: Codable, Equatable, Sendable {
    var revision: Int64
    var contentVersion: Int64
    var messages: [AgentSharePublicMessage]
    var nextCursor: String?
    /// The assistant's name frozen on a sealed assistant-conversation share (#27354); nil for an Agent session and
    /// from older hubs.
    var agentLabel: String?

    enum CodingKeys: String, CodingKey {
        case revision
        case contentVersion = "content_version"
        case messages
        case nextCursor = "next_cursor"
        case agentLabel = "agent_label"
    }

    init(revision: Int64, contentVersion: Int64, messages: [AgentSharePublicMessage] = [], nextCursor: String? = nil,
         agentLabel: String? = nil) {
        self.revision = revision
        self.contentVersion = contentVersion
        self.messages = messages
        self.nextCursor = nextCursor
        self.agentLabel = agentLabel
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        revision = try c.decode(Int64.self, forKey: .revision)
        contentVersion = try c.decode(Int64.self, forKey: .contentVersion)
        messages = try c.decodeIfPresent([AgentSharePublicMessage].self, forKey: .messages) ?? []
        nextCursor = try c.decodeIfPresent(String.self, forKey: .nextCursor)
        agentLabel = try c.decodeIfPresent(String.self, forKey: .agentLabel)
    }
}

nonisolated struct AgentShareUpdateResponse: Codable, Equatable, Sendable {
    var share: AgentShareMetadata
}

nonisolated struct AgentShareRevokeResponse: Codable, Equatable, Sendable {
    var shareID: String
    var revision: Int64
    var status: AgentShareMetadata.Status

    enum CodingKeys: String, CodingKey {
        case shareID = "share_id"
        case revision, status
    }
}

/// The hub's effective sharing address and the caller's ability to change it.
nonisolated struct AgentSharingSite: Decodable, Equatable, Sendable {
    enum Source: String, Decodable, Equatable, Sendable {
        case config, settings
        case hubDefault = "default"
        case unset = ""
        case unknown

        init(from decoder: Decoder) throws {
            let raw = try decoder.singleValueContainer().decode(String.self)
            self = Self(rawValue: raw) ?? .unknown
        }
    }

    let origin: String
    let defaultOrigin: String?
    let source: Source
    let ready: Bool
    let http: Bool
    let privateNetwork: Bool?
    let canEdit: Bool
    let reason: String?

    enum CodingKeys: String, CodingKey {
        case origin, source, ready, http, reason
        case defaultOrigin = "default_origin"
        case privateNetwork = "private_network"
        case canEdit = "can_edit"
    }
}

nonisolated struct AgentSharingSiteUpdate: Encodable, Sendable {
    /// An empty origin clears the override and lets the hub choose its default.
    let origin: String
}

nonisolated enum AgentSharingSiteErrorCode: String, Equatable, Sendable {
    case invalid = "site_invalid"
    case privateAddress = "site_private_address"
    case sameAsApp = "site_same_as_app"
    case conflict = "site_conflict"
    case privateNetwork = "site_private_network"
    case config = "site_config"
    case memberHub = "site_member_hub"
    case needsAdmin = "site_needs_admin"
    case unavailable = "site_unavailable"
}

/// Structural sharing failure carrying only an allowlisted code and optional HTTP status—never raw bodies, tokens, or URLs.
nonisolated struct AgentShareError: Error, Equatable, Sendable, CustomStringConvertible {
    var code: String
    var status: Int?

    init(code: String, status: Int? = nil) {
        self.code = code
        self.status = status
    }

    var description: String { "AgentShareError(\(code))" }
}

/// Validates returned public share URLs before presenting them to the user.
nonisolated enum AgentSharePublicURLValidator {
    private static let tokenPathRegex = try! NSRegularExpression(pattern: #"\A/share/[A-Za-z0-9_-]{64}\z"#)

    static func isValid(_ raw: String, insecureTransportAcknowledged: Bool) -> Bool {
        guard let components = URLComponents(string: raw),
              let scheme = components.scheme?.lowercased(),
              scheme == "https" || (scheme == "http" && insecureTransportAcknowledged),
              let host = components.host, !host.isEmpty,
              components.user == nil, components.password == nil,
              components.query == nil, components.fragment == nil else {
            return false
        }
        if let port = components.port, !(1...65535).contains(port) { return false }
        let path = components.percentEncodedPath
        let range = NSRange(path.startIndex..., in: path)
        return tokenPathRegex.firstMatch(in: path, range: range) != nil
    }
}

/// Expiry choices shown when editing an active link (same durations as create, plus Keep).
nonisolated enum AgentShareEditExpiry: String, CaseIterable, Identifiable, Equatable, Sendable {
    case keep
    case oneDay = "1"
    case threeDays = "3"
    case sevenDays = "7"
    case thirtyDays = "30"

    var id: String { rawValue }

    var days: Int? {
        switch self {
        case .keep: nil
        case .oneDay: 1
        case .threeDays: 3
        case .sevenDays: 7
        case .thirtyDays: 30
        }
    }
}

/// Detects whether a connected hub URL is an internet-reachable public origin (e.g. a reverse proxy),
/// matching Web's `publicBrowserOrigin()` (#26752).
nonisolated enum AgentSharingSiteOrigin {
    private static let privateHostSuffixes = [
        ".localhost", ".local", ".home.arpa", ".internal", ".lan", ".localdomain", ".invalid",
    ]

    static func publicOrigin(from url: URL?) -> String? {
        guard let url else { return nil }
        return publicOrigin(from: url.absoluteString)
    }

    static func publicOrigin(from raw: String?) -> String? {
        guard let raw, !raw.isEmpty,
              let components = URLComponents(string: raw),
              let scheme = components.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              components.user == nil, components.password == nil,
              let rawHost = components.host, !rawHost.isEmpty else {
            return nil
        }
        let host = rawHost
            .trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
            .trimmingCharacters(in: CharacterSet(charactersIn: "."))
            .lowercased()
        guard !host.isEmpty else { return nil }
        if host.contains(":") {
            guard !isPrivateIPv6(host) else { return nil }
        } else if isIPv4Literal(host) {
            guard !isPrivateIPv4(host) else { return nil }
        } else {
            guard host != "localhost",
                  host.contains("."),
                  !host.hasPrefix("."),
                  !host.contains(".."),
                  !privateHostSuffixes.contains(where: { host.hasSuffix($0) }) else {
                return nil
            }
        }
        let defaultPort = scheme == "https" ? 443 : 80
        let hostText = host.contains(":") ? "[\(host)]" : host
        if let port = components.port, port != defaultPort {
            guard (1...65535).contains(port) else { return nil }
            return "\(scheme)://\(hostText):\(port)"
        }
        return "\(scheme)://\(hostText)"
    }

    private static func isIPv4Literal(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        return parts.count == 4 && parts.allSatisfy { !$0.isEmpty && $0.allSatisfy(\.isASCII) && $0.allSatisfy(\.isNumber) }
    }

    private static func isPrivateIPv4(_ host: String) -> Bool {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return true }
        let nums = parts.compactMap { Int($0) }
        guard nums.count == 4, nums.allSatisfy({ (0...255).contains($0) }) else { return true }
        let (a, b) = (nums[0], nums[1])
        return a == 0
            || a == 10
            || (a == 100 && (64...127).contains(b))
            || a == 127
            || (a == 169 && b == 254)
            || (a == 172 && (16...31).contains(b))
            || (a == 192 && b == 168)
            || a >= 224
    }

    private static func isPrivateIPv6(_ host: String) -> Bool {
        let ip = host.lowercased()
        if ip == "::" || ip == "::1" { return true }
        if ip.hasPrefix("::ffff:") {
            let tail = String(ip.dropFirst("::ffff:".count))
            if isIPv4Literal(tail) { return isPrivateIPv4(tail) }
            let hexParts = tail.split(separator: ":", omittingEmptySubsequences: false)
            if hexParts.count == 2,
               let hi = UInt16(hexParts[0], radix: 16),
               let lo = UInt16(hexParts[1], radix: 16) {
                return isPrivateIPv4("\(hi >> 8).\(hi & 0xFF).\(lo >> 8).\(lo & 0xFF)")
            }
        }
        let first = ip.split(separator: ":", omittingEmptySubsequences: false).first.map(String.init) ?? "0"
        guard let head = UInt16(first.isEmpty ? "0" : first, radix: 16) else { return true }
        return (head & 0xFE00) == 0xFC00 || (head & 0xFFC0) == 0xFE80 || (head & 0xFF00) == 0xFF00
    }
}

/// RFC3339 date parsing and cached display formatting off `body`.
nonisolated enum AgentShareDates {
    private static let isoFractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
    private static let isoStandard = Date.ISO8601FormatStyle(includingFractionalSeconds: false)

    static func parseISO(_ raw: String) -> Date? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if let parsed = try? isoFractional.parse(trimmed) { return parsed }
        return try? isoStandard.parse(trimmed)
    }

    static func formatISO(_ date: Date) -> String {
        isoStandard.format(date)
    }

    static func displayTime(_ iso: String) -> String {
        guard let date = parseISO(iso) else { return "—" }
        return date.formatted(date: .abbreviated, time: .shortened)
    }

    static func displayTimeRange(first: String?, last: String?) -> String? {
        let firstDate = first.flatMap(parseISO)
        let lastDate = last.flatMap(parseISO)
        guard firstDate != nil || lastDate != nil else { return nil }
        guard let startDate = firstDate, let endDate = lastDate else {
            let single = (firstDate ?? lastDate)!
            return single.formatted(date: .abbreviated, time: .shortened)
        }
        if Calendar.current.isDate(startDate, inSameDayAs: endDate) {
            let start = startDate.formatted(date: .abbreviated, time: .shortened)
            let end = endDate.formatted(date: .omitted, time: .shortened)
            if start.isEmpty || end.isEmpty || start.hasSuffix(end) {
                return start.isEmpty ? end : start
            }
            return String(localized: "\(start) – \(end) [Agent Sharing]")
        }
        let start = startDate.formatted(date: .abbreviated, time: .omitted)
        let end = endDate.formatted(date: .abbreviated, time: .omitted)
        if start.isEmpty || end.isEmpty || start == end {
            return start.isEmpty ? end : start
        }
        return String(localized: "\(start) – \(end) [Agent Sharing]")
    }
}
