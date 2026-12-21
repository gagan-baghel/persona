import Foundation

/// AgyPoolMode: how Agy schedules profiles across runs.
public nonisolated enum AgyPoolMode: Codable, Hashable, Sendable {
    case explicit
    case autoFallback
    case pooled
    case unknown(String)

    public static let all: [AgyPoolMode] = [.explicit, .autoFallback, .pooled]

    public init(rawValue: String) {
        switch rawValue {
        case "explicit": self = .explicit
        case "auto_fallback": self = .autoFallback
        case "pooled": self = .pooled
        default: self = .unknown(rawValue)
        }
    }

    public var rawValue: String {
        switch self {
        case .explicit: "explicit"
        case .autoFallback: "auto_fallback"
        case .pooled: "pooled"
        case .unknown(let raw): raw
        }
    }

    public init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self.init(rawValue: raw)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(rawValue)
    }

    /// Whether the mode allows automatic cross-account scheduling.
    public var crossAccount: Bool { self == .autoFallback || self == .pooled }
}

/// One Agy profile on a machine, mirrored from server's assistantwire.AgyProfileView.
public nonisolated struct AgyProfileView: Codable, Hashable, Sendable {
    public var id: String?
    public var displayName: String?
    public var launcher: String?
    public var enabled: Bool?
    public var signedIn: Bool?
    public var duplicateOf: String?
    public var activeSessions: Int?
    public var isolationMode: String?
    public var poolMode: AgyPoolMode?
    public var loginCommand: String?
    public var headlessLoginCommand: String?
    public var gemini5h: Double?
    public var claudeGPT5h: Double?

    public init(
        id: String? = nil, displayName: String? = nil, launcher: String? = nil,
        enabled: Bool? = nil, signedIn: Bool? = nil, duplicateOf: String? = nil,
        activeSessions: Int? = nil, isolationMode: String? = nil, poolMode: AgyPoolMode? = nil,
        loginCommand: String? = nil, headlessLoginCommand: String? = nil,
        gemini5h: Double? = nil, claudeGPT5h: Double? = nil
    ) {
        self.id = id
        self.displayName = displayName
        self.launcher = launcher
        self.enabled = enabled
        self.signedIn = signedIn
        self.duplicateOf = duplicateOf
        self.activeSessions = activeSessions
        self.isolationMode = isolationMode
        self.poolMode = poolMode
        self.loginCommand = loginCommand
        self.headlessLoginCommand = headlessLoginCommand
        self.gemini5h = gemini5h
        self.claudeGPT5h = claudeGPT5h
    }

    enum CodingKeys: String, CodingKey {
        case id
        case displayName = "display_name"
        case launcher
        case enabled
        case signedIn = "signed_in"
        case duplicateOf = "duplicate_of"
        case activeSessions = "active_sessions"
        case isolationMode = "isolation_mode"
        case poolMode = "pool_mode"
        case loginCommand = "login_command"
        case headlessLoginCommand = "headless_login_command"
        case gemini5h = "gemini_5h"
        case claudeGPT5h = "claude_gpt_5h"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.id = try? c.decodeIfPresent(String.self, forKey: .id)
        self.displayName = try? c.decodeIfPresent(String.self, forKey: .displayName)
        self.launcher = try? c.decodeIfPresent(String.self, forKey: .launcher)
        self.enabled = try? c.decodeIfPresent(Bool.self, forKey: .enabled)
        self.signedIn = try? c.decodeIfPresent(Bool.self, forKey: .signedIn)
        self.duplicateOf = try? c.decodeIfPresent(String.self, forKey: .duplicateOf)
        self.activeSessions = try? c.decodeIfPresent(Int.self, forKey: .activeSessions)
        self.isolationMode = try? c.decodeIfPresent(String.self, forKey: .isolationMode)
        self.poolMode = try? c.decodeIfPresent(AgyPoolMode.self, forKey: .poolMode)
        self.loginCommand = try? c.decodeIfPresent(String.self, forKey: .loginCommand)
        self.headlessLoginCommand = try? c.decodeIfPresent(String.self, forKey: .headlessLoginCommand)
        self.gemini5h = try? c.decodeIfPresent(Double.self, forKey: .gemini5h)
        self.claudeGPT5h = try? c.decodeIfPresent(Double.self, forKey: .claudeGPT5h)
    }

    /// What a person reads: display name → id.
    public var title: String {
        if let displayName, !displayName.isEmpty { return displayName }
        if let id, !id.isEmpty { return id }
        return String(localized: "Unnamed profile")
    }
}

/// All four profile operations return the complete list.
public nonisolated struct AgyProfilesList: Codable, Hashable, Sendable {
    public var profiles: [AgyProfileView]
    public var poolMode: AgyPoolMode?

    public init(profiles: [AgyProfileView] = [], poolMode: AgyPoolMode? = nil) {
        self.profiles = profiles
        self.poolMode = poolMode
    }

    enum CodingKeys: String, CodingKey {
        case profiles
        case poolMode = "pool_mode"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.profiles = (try? c.decodeIfPresent([AgyProfileView].self, forKey: .profiles)) ?? []
        self.poolMode = try? c.decodeIfPresent(AgyPoolMode.self, forKey: .poolMode)
    }
}

public nonisolated struct AgyProfileAddBody: Encodable, Hashable, Sendable {
    public let id: String
    public let displayName: String?

    public init(id: String, displayName: String? = nil) {
        self.id = id
        self.displayName = displayName
    }

    enum CodingKeys: String, CodingKey {
        case id
        case displayName = "display_name"
    }
}

/// PATCH changes either one profile or the computer's scheduling policy.
/// `confirmNonIsolated` must be `true` when the caller switches to any cross-account mode, or the server returns
/// confirmation_required.
public nonisolated struct AgyProfilesPatchBody: Encodable, Hashable, Sendable {
    public let id: String?
    public let displayName: String?
    public let enabled: Bool?
    public var poolMode: AgyPoolMode?
    public var confirmNonIsolated: Bool?

    public init(id: String, displayName: String? = nil, enabled: Bool? = nil) {
        self.id = id
        self.displayName = displayName
        self.enabled = enabled
    }

    public init(poolMode: AgyPoolMode? = nil, confirmNonIsolated: Bool? = nil) {
        id = nil
        displayName = nil
        enabled = nil
        self.poolMode = poolMode
        self.confirmNonIsolated = confirmNonIsolated
    }

    enum CodingKeys: String, CodingKey {
        case id, enabled
        case displayName = "display_name"
        case poolMode = "pool_mode"
        case confirmNonIsolated = "confirm_non_isolated"
    }

    /// True when the caller must surface a risk confirmation before sending.
    public func needsConfirmation() -> Bool {
        poolMode?.crossAccount == true
    }
}
