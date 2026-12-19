import PersonaWire

/// The controls the Apple conversation header can take from the placement contract. Module views and
/// protected host actions still come from their existing registrations and controllers.
public enum ConversationHeaderPlacement: String, CaseIterable, Sendable {
    case overview = "core/conversation.session-overview"
    case files = "core/conversation.files"
    case newChat = "core/conversation.new-chat"
    case share = "core/conversation.share"
    case knowledge = "core/conversation.knowledge"
    case rename = "core/conversation.rename"
    case terminal = "core/conversation.terminal"

    public static let region = UIPlacementRegion(
        id: UIPlacementRegionID("core/conversation.header"),
        entries: Set(allCases.map(\.id))
    )

    public var id: UIPlacementID { UIPlacementID(rawValue) }

    public func shows(in projection: UIPlacementProjection?) -> Bool { projection?.visibility(of: id) != .hidden }

    public static func actions(on scope: AppleUIPlacementScope) -> [Self] {
        allCases.filter { $0.isHosted(on: scope) }
    }

    public func isHosted(on scope: AppleUIPlacementScope) -> Bool {
        switch scope {
        case .iPhone: true
        case .iPad: self != .newChat
        case .mac: self == .terminal
        }
    }

    public func visibility(in projection: UIPlacementProjection?, on scope: AppleUIPlacementScope) -> UIPlacementVisibility {
        projection?.visibility(of: id) ?? defaultVisibility(on: scope)
    }

    /// The Phase 3 recommendations for these hosts, including the form-factor overrides.
    public func defaultVisibility(on scope: AppleUIPlacementScope) -> UIPlacementVisibility {
        guard isHosted(on: scope) else { return .hidden }
        switch self {
        case .overview, .newChat: return .pinned
        case .terminal: return scope == .mac ? .pinned : .more
        case .files, .share, .knowledge, .rename: return .more
        }
    }
}
