import Foundation
import PersonaWire

/// A primary or fallback execution choice. This is the same flat shape the hub uses for the role's primary choice.
nonisolated struct ModelExecutionCandidate: Codable, Hashable, Sendable {
    var launcher: String = ""
    var model: String = ""
    var effort: String = ""
    var speed: String = ""
    var permissionMode: String? = nil
    var runtime: String? = nil
    var channel: String? = nil
    var orchestrator: OrchestratorConfig? = nil

    enum CodingKeys: String, CodingKey {
        case launcher, model, effort, speed, runtime, channel, orchestrator
        case permissionMode = "permission_mode"
    }

    init(launcher: String = "", model: String = "", effort: String = "", speed: String = "",
         permissionMode: String? = nil, runtime: String? = nil, channel: String? = nil,
         orchestrator: OrchestratorConfig? = nil) {
        self.launcher = launcher
        self.model = model
        self.effort = effort
        self.speed = speed
        self.permissionMode = permissionMode
        self.runtime = runtime
        self.channel = channel
        self.orchestrator = orchestrator
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        launcher = try c.decodeIfPresent(String.self, forKey: .launcher) ?? ""
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        effort = try c.decodeIfPresent(String.self, forKey: .effort) ?? ""
        speed = try c.decodeIfPresent(String.self, forKey: .speed) ?? ""
        permissionMode = try c.decodeIfPresent(String.self, forKey: .permissionMode)
        runtime = try c.decodeIfPresent(String.self, forKey: .runtime)
        channel = try c.decodeIfPresent(String.self, forKey: .channel)
        orchestrator = try c.decodeIfPresent(OrchestratorConfig.self, forKey: .orchestrator)
    }
}

/// The role-level policy shared with Web (`candidate_policy`, `delegation_mode`, `readonly`). Stored values are
/// canonical: the default pace policy and the default prefer delegation mode are both `""`, while ordered and always
/// keep their words.
nonisolated enum ModelRolePolicy {
    enum FallbackPolicy: String, CaseIterable, Sendable {
        case pace, ordered
    }

    enum DelegationMode: String, CaseIterable, Sendable {
        case prefer, always
    }

    enum DiversityIssue: Equatable, Sendable {
        case source, model
    }

    static func fallbackPolicy(_ raw: String?) -> FallbackPolicy {
        raw?.trimmingCharacters(in: .whitespacesAndNewlines) == FallbackPolicy.ordered.rawValue ? .ordered : .pace
    }

    static func delegationMode(_ raw: String?) -> DelegationMode {
        raw?.trimmingCharacters(in: .whitespacesAndNewlines) == DelegationMode.always.rawValue ? .always : .prefer
    }

    /// What the editor sends: the server stores prefer as `""`.
    static func canonicalDelegation(_ mode: DelegationMode) -> String {
        mode == .always ? DelegationMode.always.rawValue : ""
    }

    /// The editor states its fallback choice explicitly: pace is sent as `"pace"` and stored as `""` by the server.
    static func canonicalCandidatePolicy(_ policy: FallbackPolicy) -> String {
        policy.rawValue
    }

    /// A read-only role may carry only Plan/read-only candidate permissions, or none.
    static func isReadonlyPermission(_ mode: String?) -> Bool {
        let trimmed = mode?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty || trimmed == "plan" || trimmed == "readonly"
    }

    /// Whether every fallback shares one point of failure. Advisory only; a shared-source chain can still be saved.
    static func fallbackDiversity(_ candidates: [ModelExecutionCandidate]) -> DiversityIssue? {
        let filled = candidates.filter {
            !$0.launcher.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !$0.model.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        guard filled.count >= 2 else { return nil }
        let launchers = Set(filled.map { $0.launcher.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty })
        if launchers.count == 1 { return .source }
        let models = filled.map { $0.model.trimmingCharacters(in: .whitespacesAndNewlines) }
        if models.allSatisfy({ !$0.isEmpty }), Set(models).count == 1 { return .model }
        return nil
    }
}

nonisolated struct ModelRole: Decodable, Hashable, Sendable {
    enum Kind: String, Hashable, Sendable {
        case worker, system, unknown
    }

    static let supervise = "supervise"
    static let customLimit = 12

    var displayName: String
    var description: String
    var prompt: String
    var primary: ModelExecutionCandidate
    var fallbacks: [ModelExecutionCandidate]
    var aliases: [String]
    var builtIn: Bool
    var roleKind: Kind?
    var inherited: Bool
    var effectiveResolved: ResolvedBinding?
    /// Role-level policy from the live `@roles` catalog. Older hubs leave all three at their defaults.
    var candidatePolicy: String?
    var delegationMode: String?
    var readonly: Bool

    var launcher: String { primary.launcher }
    var model: String { primary.model }
    var effort: String { primary.effort }
    var speed: String { primary.speed }
    var fallbackPolicy: ModelRolePolicy.FallbackPolicy { ModelRolePolicy.fallbackPolicy(candidatePolicy) }
    var delegation: ModelRolePolicy.DelegationMode { ModelRolePolicy.delegationMode(delegationMode) }

    enum CodingKeys: String, CodingKey {
        case description, prompt, candidates, aliases, inherited, readonly
        case displayName = "display_name"
        case builtIn = "built_in"
        case roleKind = "role_kind"
        case effectiveResolved = "effective_resolved"
        case candidatePolicy = "candidate_policy"
        case delegationMode = "delegation_mode"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        displayName = try c.decodeIfPresent(String.self, forKey: .displayName) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        prompt = try c.decodeIfPresent(String.self, forKey: .prompt) ?? ""
        let candidates = try c.decodeIfPresent([ModelExecutionCandidate].self, forKey: .candidates) ?? []
        primary = try candidates.first ?? ModelExecutionCandidate(from: decoder)
        fallbacks = Array(candidates.dropFirst())
        aliases = try c.decodeIfPresent([String].self, forKey: .aliases) ?? []
        builtIn = try c.decodeIfPresent(Bool.self, forKey: .builtIn) ?? false
        roleKind = try c.decodeIfPresent(String.self, forKey: .roleKind).map { Kind(rawValue: $0) ?? .unknown }
        inherited = try c.decodeIfPresent(Bool.self, forKey: .inherited) ?? false
        effectiveResolved = try c.decodeIfPresent(ResolvedBinding.self, forKey: .effectiveResolved)
        candidatePolicy = try c.decodeIfPresent(String.self, forKey: .candidatePolicy)
        delegationMode = try c.decodeIfPresent(String.self, forKey: .delegationMode)
        readonly = try c.decodeIfPresent(Bool.self, forKey: .readonly) ?? false
    }

    func isBuiltIn(id: String) -> Bool { builtIn || id == Self.supervise }

    /// Older hubs identify system roles through the built-in bit or the reserved supervision handle.
    func isSystem(id: String) -> Bool {
        switch roleKind {
        case .system: true
        case .worker: false
        case .unknown, nil: isBuiltIn(id: id)
        }
    }
}

nonisolated struct ModelRoles: Decodable, Hashable, Sendable {
    var revision: Int64
    var roles: [String: ModelRole]
    var defaultRole: String?
    var effectiveDefaultRole: String?

    enum CodingKeys: String, CodingKey {
        case revision, roles
        case defaultRole = "default_role"
        case effectiveDefaultRole = "effective_default_role"
    }

    // A supporting hub can publish an empty handle when there is no ordinary role.
    var supportsRoleDispatch: Bool { effectiveDefaultRole != nil }

    var canAdd: Bool {
        roles.filter { !$0.value.isSystem(id: $0.key) }.count < ModelRole.customLimit
    }
}

nonisolated struct ModelRoleUpdate: Encodable, Sendable {
    var revision: Int64
    var previousID: String? = nil
    var inherit = false
    var displayName: String
    var description: String
    var prompt: String
    var primary: ModelExecutionCandidate
    var fallbacks: [ModelExecutionCandidate]
    var makeDefault: Bool? = nil
    /// Role policy. Nil omits the field so an older client keeps the stored value.
    var candidatePolicy: String? = nil
    var delegationMode: String? = nil
    var readonly: Bool? = nil

    enum CodingKeys: String, CodingKey {
        case revision, inherit, description, prompt, candidates, readonly
        case makeDefault = "default"
        case previousID = "previous_id"
        case displayName = "display_name"
        case candidatePolicy = "candidate_policy"
        case delegationMode = "delegation_mode"
    }

    func encode(to encoder: any Encoder) throws {
        try primary.encode(to: encoder)
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(revision, forKey: .revision)
        try c.encodeIfPresent(previousID, forKey: .previousID)
        try c.encodeIfPresent(makeDefault, forKey: .makeDefault)
        if inherit { try c.encode(true, forKey: .inherit) }
        try c.encode(displayName, forKey: .displayName)
        try c.encode(description, forKey: .description)
        try c.encode(prompt, forKey: .prompt)
        try c.encodeIfPresent(candidatePolicy, forKey: .candidatePolicy)
        try c.encodeIfPresent(delegationMode, forKey: .delegationMode)
        try c.encodeIfPresent(readonly, forKey: .readonly)
        if !inherit, !fallbacks.isEmpty { try c.encode([primary] + fallbacks, forKey: .candidates) }
    }
}

extension APIClient {
    fileprivate static let modelRolesPath = "/api/v1/model-roles"

    func modelRoles() async throws -> ModelRoles {
        try await getDecodedOffMain(Self.modelRolesPath, as: ModelRoles.self)
    }

    func saveModelRole(_ id: String, input: ModelRoleUpdate) async throws -> ModelRoles {
        let data = try await request("PUT", Self.modelRolePath(id), body: input)
        return try JSON.decoder.decode(ModelRoles.self, from: data)
    }

    func deleteModelRole(_ id: String, revision: Int64) async throws -> ModelRoles {
        let data = try await request("DELETE", Self.modelRolePath(id), query: ["revision": String(revision)])
        return try JSON.decoder.decode(ModelRoles.self, from: data)
    }

    private static func modelRolePath(_ id: String) -> String {
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-_"))
        return modelRolesPath + "/" + (id.addingPercentEncoding(withAllowedCharacters: allowed) ?? id)
    }
}
