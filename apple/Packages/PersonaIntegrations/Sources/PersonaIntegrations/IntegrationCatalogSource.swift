import PersonaWire

public struct IntegrationRoster: Decodable, Equatable, Sendable {
    public let managers: [IntegrationManager]
    public let defaultManager: IntegrationManagerID

    private enum CodingKeys: String, CodingKey {
        case managers, defaultManager = "default"
    }
}

public struct IntegrationManager: Decodable, Equatable, Sendable {
    public let id: IntegrationManagerID
    public let name: String
    public let online: Bool
    public let integrationsProjectionV1: Bool?
    public let capabilitiesCatalogV1: Bool?

    private enum CodingKeys: String, CodingKey {
        case id, name, online
        case integrationsProjectionV1 = "integrations_projection_v1"
        case capabilitiesCatalogV1 = "capabilities_catalog_v1"
    }
}

public enum IntegrationCatalogSource: Equatable, Sendable {
    case capabilities(CapabilityCatalog)
    case projection(IntegrationCatalog)
    case legacy(LegacyIntegrationsCatalog)
}

public extension CapabilityRef {
    /// Converts a canonical capability reference into a legacy domain reference for settings editors.
    var integrationRef: IntegrationRef {
        IntegrationRef(
            manager: IntegrationManagerID(manager.rawValue),
            kind: IntegrationKind(rawValue: kind.rawValue),
            id: IntegrationResourceID(id.rawValue)
        )
    }
}

/// Requested state for `PUT /api/v1/assistant/modules`.
public enum ModuleSwitchState: String, Codable, Equatable, Sendable {
    case enabled
    case disabled
}

/// Response from `GET` / `PUT /api/v1/assistant/modules`, scoped to one manager.
public struct ModuleSwitchView: Decodable, Equatable, Sendable {
    public let enabled: [String]
    public let disabled: [String]
    public let optIn: [String]
    public let loaded: [String]
    public let restartRequired: Bool

    public init(
        enabled: [String] = [],
        disabled: [String] = [],
        optIn: [String] = [],
        loaded: [String] = [],
        restartRequired: Bool = false
    ) {
        self.enabled = enabled
        self.disabled = disabled
        self.optIn = optIn
        self.loaded = loaded
        self.restartRequired = restartRequired
    }

    private enum CodingKeys: String, CodingKey {
        case enabled, disabled, loaded
        case optIn = "opt_in"
        case restartRequired = "restart_required"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.decodeIfPresent([String].self, forKey: .enabled) ?? []
        disabled = try c.decodeIfPresent([String].self, forKey: .disabled) ?? []
        optIn = try c.decodeIfPresent([String].self, forKey: .optIn) ?? []
        loaded = try c.decodeIfPresent([String].self, forKey: .loaded) ?? []
        restartRequired = try c.decodeIfPresent(Bool.self, forKey: .restartRequired) ?? false
    }
}

/// Response from `POST /api/v1/managers/{id}/restart`.
public struct ManagerRestartReceipt: Decodable, Equatable, Sendable {
    public let ok: Bool
    public let manager: String?
    public let mode: String?

    public init(ok: Bool, manager: String? = nil, mode: String? = nil) {
        self.ok = ok
        self.manager = manager
        self.mode = mode
    }
}

/// Older assistants expose their domain collections independently.
public struct LegacyIntegrationsCatalog: Equatable, Sendable {
    public let manager: IntegrationManagerID
    public let collections: [LegacyIntegrationDomain: IntegrationLoad<[LegacyIntegrationRow]>]
}

public enum LegacyIntegrationDomain: CaseIterable, Hashable, Sendable {
    case extensions, channels, connectors, subscriptions
}

public struct LegacyIntegrationRow: Equatable, Sendable {
    public let id: IntegrationResourceID
    public let fields: [String: JSONValue]

    /// Present on connector rows when the hub knows the hosting extension.
    public var extensionID: String? { fields["extension_id"]?.string }
}

public enum ConnectorOwnership {
    /// Older hubs omit the hosting extension, so try the connector's own ID.
    public static func hostingExtensionID(_ extensionID: String?, connectorID: String) -> String {
        guard let extensionID, !extensionID.isEmpty else { return connectorID }
        return extensionID
    }
}

public enum IntegrationLoad<Value: Equatable & Sendable>: Equatable, Sendable {
    case idle
    case loading
    case loaded(Value)
    case failed(IntegrationFailure)
}

public enum IntegrationFailure: Error, Equatable, Sendable {
    case unknownManager
    case offline
    case scopeMismatch
    case unsupportedResource
    case invalidHubURL
    case invalidDraft
    case invalidResponse
    case transport
    case http(status: Int, code: String?, message: String?)
}
