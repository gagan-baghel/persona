import Foundation
import PersonaWire

nonisolated struct CollaborationRoleDraft {
    static let maxFallbacks = 5 // Six candidates including the primary.
    private static let maxDisplayName = 80
    private static let maxDescription = 500
    private static let maxPrompt = 2_000

    struct Fallback: Identifiable {
        let id = UUID()
        var candidate: ModelExecutionCandidate
    }

    enum Problem: Equatable {
        case handle, taken, displayName, description, prompt, runtime, readonlyPermission, model(ModelID.Problem)

        var text: String {
            switch self {
            case .handle: String(localized: "Use 1 to 24 characters. Handles can contain a–z, 0–9, _ or -.")
            case .taken: String(localized: "A role already uses this handle.")
            case .displayName: String(localized: "Use one line of up to \(CollaborationRoleDraft.maxDisplayName) characters for the display name.")
            case .description: String(localized: "Use one line of up to \(CollaborationRoleDraft.maxDescription) characters for the description.")
            case .prompt: String(localized: "Use at most \(CollaborationRoleDraft.maxPrompt) characters for the instructions.")
            case .runtime: String(localized: "Choose an Agent and a source for the role and each fallback.")
            case .readonlyPermission: String(localized: "A read-only role can only use Plan or read-only permissions.")
            case .model(let problem): problem.text
            }
        }
    }

    var handle: String
    var displayName: String
    var description: String
    var prompt: String
    var inherit: Bool
    var primary: ModelExecutionCandidate
    var fallbacks: [Fallback]
    var candidatePolicy: ModelRolePolicy.FallbackPolicy
    var delegationMode: ModelRolePolicy.DelegationMode
    var readonly: Bool

    init(id: String?, role: ModelRole?) {
        handle = id.map { "@\($0)" } ?? ""
        displayName = role?.displayName ?? ""
        description = role?.description ?? ""
        prompt = role?.prompt ?? ""
        inherit = role?.inherited ?? false
        primary = role?.primary ?? ModelExecutionCandidate()
        fallbacks = role?.fallbacks.map { Fallback(candidate: $0) } ?? []
        candidatePolicy = role?.fallbackPolicy ?? .pace
        delegationMode = role?.delegation ?? .prefer
        readonly = role?.readonly ?? false
        if readonly {
            // Open a read-only role in the state its runtime enforces, never with a stale write mode the picker
            // cannot show.
            primary.permissionMode = ModelRolePolicy.isReadonlyPermission(primary.permissionMode) ? primary.permissionMode : nil
            fallbacks = fallbacks.map { fallback in
                var fallback = fallback
                fallback.candidate.permissionMode = ModelRolePolicy.isReadonlyPermission(fallback.candidate.permissionMode)
                    ? fallback.candidate.permissionMode : nil
                return fallback
            }
        }
    }

    var candidates: [ModelExecutionCandidate] { [primary] + fallbacks.map(\.candidate) }

    /// The advisory, non-blocking fallback-diversity hint.
    var diversityIssue: ModelRolePolicy.DiversityIssue? {
        fallbacks.isEmpty ? nil : ModelRolePolicy.fallbackDiversity(candidates)
    }

    var cleanedHandle: String {
        let cleaned = Self.trim(handle)
        return cleaned.hasPrefix("@") ? String(cleaned.dropFirst()) : cleaned
    }

    func validate(originalID: String?, role: ModelRole?, reservedHandles: Set<String>) -> Problem? {
        let handle = cleanedHandle
        guard ModelRolesModel.validID(handle) else { return .handle }
        if handle != originalID, handle == ModelRole.supervise || reservedHandles.contains(handle) { return .taken }
        let name = Self.trim(displayName)
        if name.unicodeScalars.count > Self.maxDisplayName || Self.containsAny(name, of: "\r\n\t\0") { return .displayName }
        let about = Self.trim(description)
        if about.unicodeScalars.count > Self.maxDescription || Self.containsAny(about, of: "\r\n\0") { return .description }
        let instruction = Self.trim(prompt)
        if instruction.unicodeScalars.count > Self.maxPrompt || instruction.contains("\0") { return .prompt }
        guard !inherit else { return nil }

        let originalBindings = role.map { [$0.primary] + $0.fallbacks } ?? []
        let bindings = [primary] + fallbacks.map(\.candidate)
        for (index, binding) in bindings.enumerated() {
            if binding.launcher.isEmpty, binding.runtime?.isEmpty != false, binding.channel?.isEmpty != false { return .runtime }
            let modelID = Self.trim(binding.model)
            if !modelID.isEmpty, !originalBindings.indices.contains(index) || originalBindings[index].model != modelID,
               let problem = ModelID.problem(modelID) {
                return .model(problem)
            }
        }
        if readonly, bindings.contains(where: { !ModelRolePolicy.isReadonlyPermission($0.permissionMode) }) {
            return .readonlyPermission
        }
        return nil
    }

    /// `readonlyPermission`: the read-only mode the primary setup offers (`"plan"`, or `""` when its backend has no
    /// permission modes). `system`: the built-in supervision role cannot be read-only or always hand off.
    func update(revision: Int64, originalID: String?, makeDefault: Bool? = nil,
                readonlyPermission: String = "plan", system: Bool = false) -> ModelRoleUpdate {
        var primary = Self.cleaned(self.primary)
        var fallbacks = self.fallbacks.map { Self.cleaned($0.candidate) }
        if readonly {
            // The role is the hard boundary: keep only read-only candidate permissions and lock the primary to the
            // read-only mode the runtime enforces (the server refuses a write mode on a read-only role).
            primary.permissionMode = Self.cleanedPermission(readonlyPermission)
            fallbacks = fallbacks.map { candidate in
                var candidate = candidate
                candidate.permissionMode = ModelRolePolicy.isReadonlyPermission(candidate.permissionMode)
                    ? Self.cleanedPermission(candidate.permissionMode) : nil
                return candidate
            }
        }
        let sendsPolicy = !inherit && !system
        return ModelRoleUpdate(
            revision: revision,
            previousID: originalID == cleanedHandle ? nil : originalID,
            inherit: inherit,
            displayName: Self.trim(displayName),
            description: Self.trim(description),
            prompt: Self.trim(prompt),
            primary: primary,
            fallbacks: fallbacks,
            makeDefault: makeDefault,
            candidatePolicy: sendsPolicy && !fallbacks.isEmpty ? ModelRolePolicy.canonicalCandidatePolicy(candidatePolicy) : nil,
            delegationMode: sendsPolicy ? ModelRolePolicy.canonicalDelegation(delegationMode) : nil,
            readonly: sendsPolicy ? readonly : nil
        )
    }

    mutating func moveFallback(_ id: UUID, by offset: Int) {
        guard let index = fallbacks.firstIndex(where: { $0.id == id }), fallbacks.indices.contains(index + offset) else { return }
        fallbacks.swapAt(index, index + offset)
    }

    private static func cleaned(_ value: ModelExecutionCandidate) -> ModelExecutionCandidate {
        var candidate = value
        candidate.model = trim(candidate.model)
        if candidate.speed == "standard" { candidate.speed = "" }
        return candidate
    }

    private static func cleanedPermission(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else { return nil }
        return trimmed
    }

    private static func containsAny(_ text: String, of forbidden: String) -> Bool {
        text.rangeOfCharacter(from: CharacterSet(charactersIn: forbidden)) != nil
    }

    private static func trim(_ value: String) -> String {
        value.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}
