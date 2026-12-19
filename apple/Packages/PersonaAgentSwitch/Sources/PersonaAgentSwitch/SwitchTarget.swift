import Foundation
import PersonaWire

public struct SwitchSessionKey: Codable, Hashable, Sendable {
    public let machineID: MachineID
    public let sessionID: SessionID

    public init(machineID: MachineID, sessionID: SessionID) {
        self.machineID = machineID
        self.sessionID = sessionID
    }
}

public struct SwitchSession: Equatable, Sendable {
    public let session: SwitchSessionKey
    public let engine: AgentSwitchEngine
    public let launcher: String?
    public let isStarting: Bool
    public let earlierLegs: [AgentEngineLegFields]
    public let scheduled: ScheduledSwitch?
    let isNativeTerminal: Bool

    /// Adapt a complete row. The supplied machine ID scopes rows from endpoints that omit it.
    public init(machineID: MachineID, fields: AgentSwitchSessionFields) {
        session = SwitchSessionKey(machineID: fields.machineId ?? machineID, sessionID: fields.sessionId)
        engine = fields.agent == .unknown("") ? .claude : (fields.agent ?? .claude)
        launcher = fields.launcher?.nilIfEmpty
        isStarting = fields.starting == true
        earlierLegs = fields.engineHistory ?? []
        isNativeTerminal = fields.assistant != true && fields.sourceKind?.nilIfEmpty == nil
            && fields.agentSurface != "desktop" && fields.host != "botmux"
            && fields.paneId?.nilIfEmpty != nil && fields.paneId?.hasPrefix("botmux:") != true
        if let pending = fields.pendingSwitch, let to = pending.agent,
           engine.canSwitch(to: to), !pending.launcher.isEmpty, pending.launcher != launcher {
            scheduled = ScheduledSwitch(
                target: SwitchTarget(engine: to, launcher: pending.launcher,
                                     model: pending.model?.nilIfEmpty, effort: pending.effort?.nilIfEmpty),
                recordedAt: pending.at.nilIfEmpty
            )
        } else {
            scheduled = nil
        }
    }
}

public struct SwitchTarget: Codable, Equatable, Sendable {
    public let engine: AgentSwitchEngine
    public let launcher: String
    /// Absent for the provider's default, including a launcher with a fixed model.
    public let model: String?
    public let effort: String?
}

public struct ScheduledSwitch: Codable, Equatable, Sendable {
    public let target: SwitchTarget
    /// The server's original RFC3339 value. An acknowledged local pick may briefly precede its row.
    public let recordedAt: String?
}

public struct SwitchAccess: Sendable {
    public enum Activity: Sendable {
        case running, offline, unknown
    }

    public enum Ineligibility: Error, Equatable, Sendable {
        case featureUnavailable, unsupportedEngine, nonTerminal, unavailable, modelControlUnavailable, unknownLauncher
    }

    public static let feature = "engine_switch"

    public let hubFeatures: Set<String>
    public let canSend: Bool
    public let canChangeModel: Bool?
    public let activity: Activity

    /// Supply the existing row affordances. A missing model capability retains Claude's native terminal fallback.
    public init(
        hubFeatures: Set<String>, canSend: Bool,
        canChangeModel: Bool?, activity: Activity
    ) {
        self.hubFeatures = hubFeatures
        self.canSend = canSend
        self.canChangeModel = canChangeModel
        self.activity = activity
    }

    public func ineligibility(for session: SwitchSession) -> Ineligibility? {
        guard hubFeatures.contains(Self.feature) else { return .featureUnavailable }
        guard session.engine == .claude || session.engine == .codex else { return .unsupportedEngine }
        guard session.isNativeTerminal else { return .nonTerminal }
        guard canSend, activity != .offline else { return .unavailable }
        guard session.engine != .claude || canChangeModel != false else { return .modelControlUnavailable }
        guard session.launcher != nil else { return .unknownLauncher }
        return nil
    }
}

public struct SwitchLauncher: Sendable {
    public let name: String
    public let engine: AgentSwitchEngine?
    public let modelListEngine: AgentSwitchEngine?
    public let defaultModelRowID: String?
    public let locked: Bool

    public init(
        name: String, engine: AgentSwitchEngine?, modelListEngine: AgentSwitchEngine? = nil,
        defaultModelRowID: String? = nil, locked: Bool = false
    ) {
        self.name = name
        self.engine = engine
        self.modelListEngine = modelListEngine
        self.defaultModelRowID = defaultModelRowID
        self.locked = locked
    }
}

public struct SwitchPick: Equatable, Sendable {
    public enum Rejection: Error, Equatable, Sendable {
        case ineligible(SwitchAccess.Ineligibility)
        case incompatibleLauncher, invalidModel, lockedModel
    }

    public let session: SwitchSessionKey
    public let from: String
    public let target: SwitchTarget

    /// Use a launcher from this computer's catalog. Provider metadata wins over the model list's engine.
    /// A nil model selects the launcher's default. The default row's ID is also omitted, as on Web.
    public static func resolve(
        session: SwitchSession, access: SwitchAccess, launcher: SwitchLauncher, model: String?, effort: String?
    ) throws(Rejection) -> Self {
        if let reason = access.ineligibility(for: session) { throw .ineligible(reason) }
        guard let from = session.launcher, !launcher.name.isEmpty, launcher.name != from,
              let engine = launcher.engine ?? launcher.modelListEngine, session.engine.canSwitch(to: engine) else {
            throw .incompatibleLauncher
        }
        let requested = model == launcher.defaultModelRowID ? nil : model
        if let requested {
            guard ModelID.isValid(requested) else { throw .invalidModel }
            guard !launcher.locked else { throw .lockedModel }
        }
        let target = SwitchTarget(engine: engine, launcher: launcher.name, model: requested, effort: effort?.nilIfEmpty)
        return Self(session: session.session, from: from, target: target)
    }

    public func needsConfirmation(scheduled: ScheduledSwitch?, skipConfirmation: Bool) -> Bool {
        !skipConfirmation && target.engine != scheduled?.target.engine
    }
}

extension AgentSwitchEngine {
    func canSwitch(to target: Self) -> Bool {
        (self == .claude && target == .codex) || (self == .codex && target == .claude)
    }
}

extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
