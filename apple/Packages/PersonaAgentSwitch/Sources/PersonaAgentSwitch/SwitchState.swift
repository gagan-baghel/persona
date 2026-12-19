import Foundation
import PersonaWire

/// Stored with the original outbox payload, under its existing client message and operation ID.
public struct SwitchSendIntent: Codable, Equatable, Sendable {
    public let session: SwitchSessionKey
    public let clientMessageID: ClientMsgID
    public let scheduled: ScheduledSwitch

    public init(session: SwitchSessionKey, clientMessageID: ClientMsgID, scheduled: ScheduledSwitch) {
        self.session = session
        self.clientMessageID = clientMessageID
        self.scheduled = scheduled
    }

    public func rebinding(clientMessageID: ClientMsgID) -> SwitchSendIntent {
        SwitchSendIntent(session: session, clientMessageID: clientMessageID, scheduled: scheduled)
    }
}

public struct SwitchState: Sendable {
    public enum Phase: Equatable, Sendable {
        case idle
        case pending(SwitchTarget)
        case scheduled(ScheduledSwitch)
        case applied(SwitchTarget, session: SwitchSessionKey)
        case cancelled(SwitchTarget)
        case failed(SwitchTarget, SwitchFailure)
    }

    public struct ViewState: Equatable, Sendable {
        public let session: SwitchSessionKey
        public let phase: Phase
        public let canCancel: Bool
        public let isCancelling: Bool
        public let isReconciling: Bool
        public let sending: ClientMsgID?
        public let failure: SwitchFailure?
    }

    public enum SendOrigin: Sendable {
        case ownerComposer
        case other
    }

    public enum SendPlan: Equatable, Sendable {
        case ordinary
        case waitForSwitch
        case handoff(SwitchSendIntent)
    }

    public struct ModesCommand: Equatable, Sendable {
        public let id: UUID
        public let session: SwitchSessionKey
        public let body: AgentSwitchModesBody
    }

    public enum Action: Sendable {
        case pick(SwitchPick, id: UUID)
        case cancel(id: UUID)
        case modesFinished(id: UUID, result: SwitchModesResult)
        case beginSend(SwitchSendIntent)
        case sendFinished(id: ClientMsgID, result: SwitchSendResult)
        case observe(SwitchSession, revision: UInt64)
    }

    public enum Effect: Equatable, Sendable {
        case postModes(ModesCommand)
        case postHandoff(SwitchSendIntent)
        case refresh(SwitchSessionKey)
        case follow(SwitchSessionKey)
    }

    private enum Mutation {
        case pick
        case cancel
    }

    private struct InFlightModes {
        let command: ModesCommand
        let mutation: Mutation
        let target: SwitchTarget
        let baseline: ScheduledSwitch?
    }

    /// Set this from the same Hub feature list that gates the picker.
    public var engineSwitchAdvertised: Bool

    private var row: SwitchSession
    private var revision: UInt64
    // A parked row may arrive with cleared history before its successor arrives.
    private var lineage: [AgentEngineLegFields]
    private var starting: Bool
    private var waiting: ScheduledSwitch?
    private var lastTarget: SwitchTarget?
    private var terminal: Phase = .idle
    private var failure: SwitchFailure?
    private var modes: InFlightModes?
    private var sending: SwitchSendIntent?
    private var awaitsModesRefresh = false

    public init(session: SwitchSession, revision: UInt64 = 0, engineSwitchAdvertised: Bool) {
        row = session
        self.revision = revision
        self.engineSwitchAdvertised = engineSwitchAdvertised
        lineage = session.earlierLegs
        starting = session.isStarting
        waiting = session.scheduled
        lastTarget = waiting?.target
    }

    public var viewState: ViewState {
        let phase: Phase
        if !engineSwitchAdvertised {
            phase = .idle
        } else if let modes, modes.mutation == .pick {
            phase = .pending(modes.target)
        } else if let waiting {
            phase = .scheduled(waiting)
        } else {
            phase = terminal
        }
        return ViewState(
            session: row.session, phase: phase, canCancel: canWrite && waiting != nil,
            isCancelling: modes?.mutation == .cancel, isReconciling: awaitsModesRefresh,
            sending: sending?.clientMessageID, failure: failure
        )
    }

    /// Capture intent when creating a composer outbox entry. A nil server timestamp requires a complete session read.
    public func planSend(origin: SendOrigin, id: ClientMsgID) -> SendPlan {
        guard origin == .ownerComposer, engineSwitchAdvertised, row.isNativeTerminal else { return .ordinary }
        guard modes == nil, sending == nil, !awaitsModesRefresh else { return .waitForSwitch }
        guard let waiting else { return .ordinary }
        guard !starting, waiting.recordedAt != nil else { return .waitForSwitch }
        return .handoff(SwitchSendIntent(session: row.session, clientMessageID: id, scheduled: waiting))
    }

    @discardableResult
    public mutating func handle(_ action: Action) -> Effect? {
        switch action {
        case .pick(let pick, let id):
            guard canWrite, pick.session == row.session, pick.from == row.launcher,
                  row.engine.canSwitch(to: pick.target.engine), pick.target != waiting?.target else { return nil }
            let target = pick.target
            let body = AgentSwitchModesBody(launcher: target.launcher, from: pick.from, model: target.model, effort: target.effort)
            return startModes(.pick, id: id, body: body, target: target)
        case .cancel(let id):
            guard canWrite, let waiting, let launcher = row.launcher else { return nil }
            let body = AgentSwitchModesBody(launcher: launcher, from: launcher)
            return startModes(.cancel, id: id, body: body, target: waiting.target)
        case .modesFinished(let id, let result):
            return finishModes(id, result: result)
        case .beginSend(let intent):
            guard canWrite, intent.session == row.session, intent.scheduled == waiting,
                  intent.scheduled.recordedAt != nil else { return nil }
            sending = intent
            return .postHandoff(intent)
        case .sendFinished(let id, let result):
            guard let sending, sending.clientMessageID == id else { return nil }
            if case .uncertain = result { return .refresh(row.session) }
            self.sending = nil
            if case .refused(let reason, let restoreDraft) = result, restoreDraft,
               waiting == nil || waiting == sending.scheduled {
                failure = reason
                if waiting == nil || reason.droppedPick {
                    waiting = nil
                    terminal = .failed(sending.scheduled.target, reason)
                }
            }
            return .refresh(row.session)
        case .observe(let session, let revision):
            return observe(session, revision: revision)
        }
    }

    private var canWrite: Bool {
        engineSwitchAdvertised && row.isNativeTerminal && !starting && !awaitsModesRefresh
            && modes == nil && sending == nil && row.launcher != nil
    }

    private mutating func startModes(
        _ mutation: Mutation, id: UUID, body: AgentSwitchModesBody, target: SwitchTarget
    ) -> Effect {
        let command = ModesCommand(id: id, session: row.session, body: body)
        modes = InFlightModes(command: command, mutation: mutation, target: target, baseline: row.scheduled)
        failure = nil
        terminal = .idle
        return .postModes(command)
    }

    private mutating func finishModes(_ id: UUID, result: SwitchModesResult) -> Effect? {
        guard let modes, modes.command.id == id else { return nil }
        self.modes = nil
        let target = modes.target
        switch result {
        case .acknowledged(let changed):
            // Retain a complete observation if it reported a different pending pick while the request was running.
            if row.scheduled == modes.baseline {
                switch modes.mutation {
                case .pick where changed: waiting = ScheduledSwitch(target: target, recordedAt: nil)
                case .cancel: waiting = nil
                case .pick: break
                }
            }
            switch modes.mutation {
            case .cancel:
                terminal = .cancelled(target)
                awaitsModesRefresh = waiting != nil
            case .pick:
                if waiting?.target == target { lastTarget = target }
                awaitsModesRefresh = waiting?.target != target
            }
        case .refused(let reason):
            failure = reason
            if waiting == nil { terminal = .failed(target, reason) }
        case .uncertain:
            awaitsModesRefresh = true
        }
        return .refresh(row.session)
    }

    private mutating func observe(_ incoming: SwitchSession, revision: UInt64) -> Effect? {
        guard revision > self.revision, incoming.session.machineID == row.session.machineID else { return nil }
        let directSuccessor = !incoming.isStarting && incoming.earlierLegs.count == lineage.count + 1
            && incoming.earlierLegs.starts(with: lineage)
            && incoming.earlierLegs.last?.sessionId == row.session.sessionID
            && incoming.earlierLegs.last?.agent == row.engine
            && incoming.engine != row.engine
        guard directSuccessor || incoming.session == row.session else { return nil }
        self.revision = revision
        starting = incoming.isStarting
        guard !starting else { return nil } // A starting row temporarily names the target on the outgoing ID.

        if directSuccessor {
            if let target = waiting?.target ?? lastTarget,
               target.engine == incoming.engine, target.launcher == incoming.launcher {
                terminal = .applied(target, session: incoming.session)
            } else {
                terminal = .idle
            }
            modes = nil
            sending = nil
            failure = nil
            lastTarget = nil
        } else if incoming.launcher != row.launcher || incoming.engine != row.engine {
            modes = nil
            sending = nil
            terminal = .idle
            failure = nil
            lastTarget = nil
        }
        awaitsModesRefresh = false
        row = incoming
        if directSuccessor || incoming.earlierLegs.count >= lineage.count { lineage = incoming.earlierLegs }
        waiting = incoming.scheduled
        if let waiting {
            lastTarget = waiting.target
            terminal = .idle
        }
        return directSuccessor ? .follow(incoming.session) : nil
    }
}
