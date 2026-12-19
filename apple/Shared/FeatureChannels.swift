import Foundation

/// Where a feature with a Labs discovery window is presented for the manager's projected calendar day
/// (`display_placement` on `GET /api/v1/assistant`, docs/architecture/feature-channels.md). Newer values decode as
/// `.unknown`; an older hub omits the field and clients keep the previous Labs behavior.
nonisolated enum FeatureDisplayPlacement: Equatable, Hashable, Sendable, Codable {
    case labs
    case advanced
    case unknown(String)

    var rawValue: String {
        switch self {
        case .labs: "labs"
        case .advanced: "advanced"
        case .unknown(let raw): raw
        }
    }

    init(rawValue: String) {
        switch rawValue {
        case "labs": self = .labs
        case "advanced": self = .advanced
        default: self = .unknown(rawValue)
        }
    }

    init(from decoder: Decoder) throws {
        self.init(rawValue: try decoder.singleValueContainer().decode(String.self))
    }

    func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(rawValue)
    }
}

/// One registered feature as the manager decides it (`feature_channels` projection on `GET /api/v1/assistant`).
/// `display_placement` and `settings_target` are additive optional fields: an older hub omits both and newer clients
/// keep the previous Labs behavior.
nonisolated struct FeatureDecision: Codable, Equatable, Hashable, Sendable {
    /// The feature's id in `spec/features.yaml`.
    var id: String
    /// `"dev"`, `"beta"`, `"stable"` or `"deprecated"`; nil from a partial payload.
    var stage: String?
    /// Whether the manager decided the feature is on. Display placement never changes this value.
    var effective: Bool?
    /// The rule that decided it: `"lock"`, `"dependency"`, `"override"`, `"file_default"`, `"kept_previous"` or `"channel"`.
    var source: String?
    /// `"model"` when turning the feature on makes model calls, else `"none"`; nil from an older hub.
    var cost: String?
    /// `"labs"` while the discovery window is open, `"advanced"` once it has ended; nil from an older hub or a feature
    /// with no window.
    var displayPlacement: FeatureDisplayPlacement?
    /// The dotted advanced settings destination, such as `"agents.highlights"`; nil with `displayPlacement`.
    var settingsTarget: String?

    init(id: String, stage: String? = nil, effective: Bool? = nil, source: String? = nil, cost: String? = nil,
         displayPlacement: FeatureDisplayPlacement? = nil, settingsTarget: String? = nil) {
        self.id = id
        self.stage = stage
        self.effective = effective
        self.source = source
        self.cost = cost
        self.displayPlacement = displayPlacement
        self.settingsTarget = settingsTarget
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decode(String.self, forKey: .id)) ?? ""
        stage = (try? c.decodeIfPresent(String.self, forKey: .stage)) ?? nil
        effective = (try? c.decodeIfPresent(Bool.self, forKey: .effective)) ?? nil
        source = (try? c.decodeIfPresent(String.self, forKey: .source)) ?? nil
        cost = (try? c.decodeIfPresent(String.self, forKey: .cost)) ?? nil
        displayPlacement = (try? c.decodeIfPresent(FeatureDisplayPlacement.self, forKey: .displayPlacement)) ?? nil
        settingsTarget = (try? c.decodeIfPresent(String.self, forKey: .settingsTarget)) ?? nil
    }

    enum CodingKeys: String, CodingKey {
        case id, stage, effective, source, cost
        case displayPlacement = "display_placement"
        case settingsTarget = "settings_target"
    }
}

/// How moving to one channel would change features (`feature_channel_changes` entries on `GET /api/v1/assistant`).
nonisolated struct FeatureChannelChange: Codable, Equatable, Hashable, Sendable {
    var on: [String]
    var off: [String]
}
