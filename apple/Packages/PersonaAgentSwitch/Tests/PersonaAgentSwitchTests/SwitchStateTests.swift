import Foundation
import PersonaAgentSwitch
import PersonaWire
import Testing

struct SwitchStateTests {
    private let a = SessionID("a")
    private let b = SessionID("b")
    private let message = ClientMsgID("message-id")
    private let pending = AgentPendingSwitchFields(launcher: "codex", agent: .codex, at: "2026-01-02T00:00:02Z")
    private var running: SwitchSession { snapshot(a, .claude, "claude") }
    private var waiting: SwitchSession { snapshot(a, .claude, "claude", pending: pending) }
    private var successor: SwitchSession { snapshot(b, .codex, "codex", history: [leg(a, .claude, 10)]) }

    @Test func pickAcknowledgementSchedulesAndOnlyHistoryConfirmsImmediateApply() throws {
        let pick = try selection()
        var state = SwitchState(session: running, engineSwitchAdvertised: true)
        let operation = UUID()
        guard case .postModes(let command) = state.handle(.pick(pick, id: operation)) else {
            Issue.record("Expected a modes command")
            return
        }
        #expect(try encode(command.body) == ["launcher": "codex", "from": "claude"])
        #expect(state.viewState.phase == .pending(pick.target))
        #expect(state.planSend(origin: .ownerComposer, id: message) == .waitForSwitch)
        #expect(state.handle(.modesFinished(id: operation, result: .acknowledged(changed: true))) == .refresh(running.session))
        guard case .scheduled = state.viewState.phase else {
            Issue.record("Expected an acknowledged pick")
            return
        }
        #expect(state.planSend(origin: .ownerComposer, id: message) == .waitForSwitch)
        state.handle(.observe(waiting, revision: 1))
        let intent = try handoff(state)
        #expect(state.handle(.beginSend(intent)) == .postHandoff(intent))
        #expect(state.handle(.sendFinished(id: message, result: .accepted(queued: false, waitsOnComputer: false))) == .refresh(running.session))
        #expect(state.viewState.phase == .scheduled(intent.scheduled))
        #expect(state.handle(.observe(successor, revision: 2)) == .follow(successor.session))
        #expect(state.viewState.phase == .applied(pick.target, session: successor.session))
    }

    @Test func queuedSendLeavesPickArmedForLaterOwnerMessage() throws {
        var state = SwitchState(session: waiting, engineSwitchAdvertised: true)
        #expect(state.planSend(origin: .other, id: message) == .ordinary)
        let arming = try handoff(state)
        state.handle(.beginSend(arming))
        state.handle(.sendFinished(id: message, result: .accepted(queued: true, waitsOnComputer: false)))
        #expect(state.viewState.phase == .scheduled(arming.scheduled))
        #expect(state.viewState.sending == nil)
        let next = ClientMsgID("next")
        guard case .handoff(let intent) = state.planSend(origin: .ownerComposer, id: next) else {
            Issue.record("Expected the next composer send to carry the waiting switch")
            return
        }
        #expect(intent.clientMessageID == next)
        #expect(intent.scheduled == arming.scheduled)
    }

    @Test func cancelUsesCurrentLauncherAndInvalidatesStoredUndispatchedIntent() throws {
        var state = SwitchState(session: waiting, engineSwitchAdvertised: true)
        let intent = try handoff(state)
        let id = UUID()
        guard case .postModes(let command) = state.handle(.cancel(id: id)) else {
            Issue.record("Expected a cancel command")
            return
        }
        #expect(try encode(command.body) == ["launcher": "claude", "from": "claude"])
        #expect(state.viewState.isCancelling)
        #expect(state.handle(.beginSend(intent)) == nil)
        state.handle(.modesFinished(id: id, result: .acknowledged(changed: false)))
        #expect(state.viewState.phase == .cancelled(intent.scheduled.target))
        #expect(state.planSend(origin: .ownerComposer, id: message) == .ordinary)
        #expect(state.handle(.beginSend(intent)) == nil)
    }

    @Test func modeResponsesCannotOverwriteNewerAuthoritativePickOrNewOperation() throws {
        var state = SwitchState(session: running, engineSwitchAdvertised: true)
        let old = UUID()
        let pick = try selection()
        state.handle(.pick(pick, id: old))
        let newer = AgentPendingSwitchFields(launcher: "codex-alternate", agent: .codex, at: "2026-01-02T00:00:03Z")
        let observed = snapshot(a, .claude, "claude", pending: newer)
        state.handle(.observe(observed, revision: 2))
        state.handle(.modesFinished(id: old, result: .acknowledged(changed: true)))
        let scheduled = try #require(observed.scheduled)
        #expect(state.viewState.phase == .scheduled(scheduled))
        #expect(!pick.needsConfirmation(scheduled: scheduled, skipConfirmation: false))
        #expect(state.viewState.isReconciling)
        state.handle(.observe(observed, revision: 3))
        let cancel = UUID()
        state.handle(.cancel(id: cancel))
        #expect(state.handle(.modesFinished(id: old, result: .refused(.init(code: "switch_stale")))) == nil)
        #expect(state.handle(.observe(running, revision: 1)) == nil)
        #expect(state.viewState.isCancelling)
        state.handle(.modesFinished(id: cancel, result: .refused(.init(code: "switch_stale"))))
        #expect(state.viewState.phase == .scheduled(scheduled))
        #expect(state.viewState.failure?.code == "switch_stale")
    }

    @Test func cancelAckWithOverlappingSessionPushRequiresReconciliation() throws {
        let pick = try selection()
        var state = SwitchState(session: running, engineSwitchAdvertised: true)
        let pickID = UUID()
        state.handle(.pick(pick, id: pickID))
        state.handle(.modesFinished(id: pickID, result: .acknowledged(changed: true)))
        let cancelID = UUID()
        state.handle(.cancel(id: cancelID))
        state.handle(.observe(waiting, revision: 1))
        state.handle(.modesFinished(id: cancelID, result: .acknowledged(changed: true)))
        #expect(state.viewState.isReconciling)
        #expect(state.planSend(origin: .ownerComposer, id: message) == .waitForSwitch)
        state.handle(.observe(running, revision: 2))
        #expect(state.viewState.phase == .cancelled(pick.target))
        #expect(state.planSend(origin: .ownerComposer, id: message) == .ordinary)
    }

    @Test func startingRowAndParkedUpdateDoNotConsumeHandleBeforeResumedSuccessor() throws {
        let older = leg(b, .codex, 1)
        let session = snapshot(a, .claude, "claude", pending: pending, history: [older])
        var state = SwitchState(session: session, engineSwitchAdvertised: true)
        let intent = try handoff(state)
        state.handle(.beginSend(intent))
        state.handle(.observe(snapshot(a, .codex, "codex", pending: pending, history: [older], starting: true), revision: 1))
        #expect(state.viewState.phase == .scheduled(intent.scheduled))
        #expect(state.viewState.sending == message)
        state.handle(.observe(running, revision: 2)) // the outgoing row cleared its history
        let resumed = snapshot(b, .codex, "codex", history: [older, leg(a, .claude, 10)])
        #expect(state.handle(.observe(resumed, revision: 3)) == .follow(resumed.session))
        #expect(state.handle(.sendFinished(id: message, result: .refused(.init(code: "switch_failed"), restoreDraft: true))) == nil)
        #expect(state.viewState.phase == .applied(intent.scheduled.target, session: resumed.session))
    }

    @Test func ambiguousDeliveryHoldsTheAttemptAndDefiniteFailuresRespectPendingPick() throws {
        var state = SwitchState(session: waiting, engineSwitchAdvertised: true)
        let intent = try handoff(state)
        state.handle(.beginSend(intent))
        #expect(state.handle(.sendFinished(id: message, result: .uncertain)) == .refresh(waiting.session))
        #expect(state.viewState.sending == message)
        #expect(state.handle(.cancel(id: UUID())) == nil)
        #expect(state.handle(.sendFinished(id: .init("stale"), result: .accepted(queued: false, waitsOnComputer: false))) == nil)

        let photos = SwitchFailure(code: "switch_unsupported")
        state.handle(.sendFinished(id: message, result: .refused(photos, restoreDraft: true)))
        #expect(state.viewState.phase == .scheduled(intent.scheduled))
        #expect(state.viewState.failure == photos)
        let newID = ClientMsgID("next")
        let retry = try handoff(state, id: newID)
        state.handle(.beginSend(retry))
        let failure = SwitchFailure(code: "switch_failed")
        state.handle(.sendFinished(id: newID, result: .refused(failure, restoreDraft: true)))
        #expect(state.viewState.phase == .failed(intent.scheduled.target, failure))
        #expect(state.planSend(origin: .ownerComposer, id: message) == .ordinary)
    }

    @Test func uncertainModesRequiresFreshRowAndRejectsOldHubWrites() throws {
        let pick = try selection()
        var state = SwitchState(session: waiting, engineSwitchAdvertised: false)
        #expect(state.viewState.phase == .idle)
        #expect(state.planSend(origin: .ownerComposer, id: message) == .ordinary)
        #expect(state.handle(.pick(pick, id: UUID())) == nil)
        #expect(state.handle(.cancel(id: UUID())) == nil)
        state.engineSwitchAdvertised = true
        let cancel = UUID()
        state.handle(.cancel(id: cancel))
        state.handle(.modesFinished(id: cancel, result: .uncertain))
        #expect(state.viewState.isReconciling)
        #expect(state.planSend(origin: .ownerComposer, id: message) == .waitForSwitch)
        state.handle(.observe(running, revision: 1))
        #expect(!state.viewState.isReconciling)
        #expect(state.planSend(origin: .ownerComposer, id: message) == .ordinary)
    }

    @Test func outboxDecodesExistingBindingAndRejectsReplacementWithSameTarget() throws {
        let state = SwitchState(session: waiting, engineSwitchAdvertised: true)
        let intent = try handoff(state)
        let restored = try JSONDecoder().decode(SwitchSendIntent.self, from: JSONEncoder().encode(intent))
        #expect(restored == intent)
        var restoredState = SwitchState(session: waiting, engineSwitchAdvertised: true)
        #expect(restoredState.handle(.beginSend(restored)) == .postHandoff(intent))
        let replacement = AgentPendingSwitchFields(launcher: "codex", agent: .codex, at: "2026-01-02T00:00:03Z")
        var replaced = SwitchState(session: snapshot(a, .claude, "claude", pending: replacement), engineSwitchAdvertised: true)
        #expect(replaced.handle(.beginSend(restored)) == nil)
    }

    private func selection() throws -> SwitchPick {
        try SwitchPick.resolve(
            session: running, access: .init(hubFeatures: [SwitchAccess.feature], canSend: true, canChangeModel: nil, activity: .running),
            launcher: .init(name: "codex", engine: .codex), model: nil, effort: nil
        )
    }

    private func handoff(_ state: SwitchState, id: ClientMsgID? = nil) throws -> SwitchSendIntent {
        if case .handoff(let intent) = state.planSend(origin: .ownerComposer, id: id ?? message) { return intent }
        throw MissingIntent()
    }

    private func encode(_ body: AgentSwitchModesBody) throws -> [String: String] {
        try JSONDecoder().decode([String: String].self, from: JSONEncoder().encode(body))
    }

    private struct MissingIntent: Error {}
}
