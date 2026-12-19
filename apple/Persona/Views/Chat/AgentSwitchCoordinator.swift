import Foundation
import Observation
import PersonaWire
#if canImport(PersonaAgentSwitch)
import PersonaAgentSwitch
#endif

/// Pure adapters between the app's session/launcher models and `PersonaAgentSwitch`.
nonisolated enum AgentSwitchAdapter {
    /// Timeout for `POST …/modes` switch requests (Hub allows 90 s; 5 s buffer lets its own refusal arrive first).
    static let modesTimeout: TimeInterval = 95
    /// Timeout for `POST …/messages` carrying `apply_switch: true` (Hub eight-minute switch-send deadline plus buffer).
    static let switchSendTimeout: TimeInterval = 500

    #if canImport(PersonaAgentSwitch)
    static func session(_ row: Session) -> SwitchSession {
        SwitchSession(machineID: MachineID(row.machineID), fields: row.agentSwitchFields)
    }

    static func activity(for row: Session) -> SwitchAccess.Activity {
        switch row.status {
        case .offline: .offline
        case .unknown: .unknown
        case .idle, .working, .blocked, .done: .running
        }
    }

    static func access(for row: Session, hubFeatures: Set<String>) -> SwitchAccess {
        SwitchAccess(
            hubFeatures: hubFeatures,
            canSend: row.canSend,
            canChangeModel: row.capabilities?.model,
            activity: activity(for: row)
        )
    }

    static func isEligible(_ row: Session?, hubFeatures: Set<String>) -> Bool {
        guard let row else { return false }
        return access(for: row, hubFeatures: hubFeatures).ineligibility(for: session(row)) == nil
    }

    static func launcher(_ row: Launcher, models: LauncherModels?) -> SwitchLauncher {
        let providerEngine = row.runtimeAgent.flatMap { raw -> AgentSwitchEngine? in
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : AgentSwitchEngine(rawValue: trimmed)
        }
        let listEngine = models.flatMap { list -> AgentSwitchEngine? in
            let trimmed = list.agent.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? nil : AgentSwitchEngine(rawValue: trimmed)
        }
        let defaultRowID = models?.models.first(where: \.isDefault)?.id
        return SwitchLauncher(
            name: row.name,
            engine: providerEngine,
            modelListEngine: listEngine,
            defaultModelRowID: defaultRowID,
            locked: models?.locked != nil
        )
    }

    static func oppositeEngine(for engine: AgentSwitchEngine) -> AgentSwitchEngine? {
        switch engine {
        case .claude: .codex
        case .codex: .claude
        default: nil
        }
    }

    static func engineDisplayName(_ engine: AgentSwitchEngine) -> String {
        switch engine {
        case .claude: "Claude Code"
        case .codex: "Codex"
        case .agy: "Antigravity"
        case .unknown(let raw): raw.isEmpty ? "Agent" : raw
        }
    }

    static func targetSummary(_ target: SwitchTarget) -> String {
        let engine = engineDisplayName(target.engine)
        let model = target.model.flatMap { SessionModes.modelName($0) ?? $0 }
        let effort = target.effort.flatMap { SessionModes.effortLabel($0) ?? $0 }
        let parts = [engine, model, effort].compactMap { $0 }
        return parts.joined(separator: " · ")
    }

    static func encodeIntent(_ intent: SwitchSendIntent) -> Data? {
        try? JSONEncoder().encode(intent)
    }

    static func decodeIntent(_ data: Data?) -> SwitchSendIntent? {
        guard let data else { return nil }
        return try? JSONDecoder().decode(SwitchSendIntent.self, from: data)
    }

    static func activeSession(for requested: SessionKey, listed: [Session]) -> SessionKey? {
        let rows = listed.map { session($0) }
        let key = SwitchSessionKey(machineID: MachineID(requested.machineID), sessionID: SessionID(requested.sessionID))
        guard let active = EngineHistoryRoute.activeSession(for: key, listed: rows) else { return nil }
        return SessionKey(group: requested.group, machineID: active.machineID.rawValue, sessionID: active.sessionID.rawValue)
    }

    static func rejectionMessage(_ rejection: SwitchPick.Rejection) -> String {
        switch rejection {
        case .ineligible(.featureUnavailable):
            String(localized: "This hub doesn't support switching Agent engines yet.")
        case .ineligible(.unsupportedEngine):
            String(localized: "Switching engines is only available between Claude Code and Codex.")
        case .ineligible(.nonTerminal):
            String(localized: "Only running terminal Agents can switch engines.")
        case .ineligible(.unavailable):
            String(localized: "This Agent isn't available to switch right now.")
        case .ineligible(.modelControlUnavailable):
            String(localized: "This Agent can't change models or engines from here.")
        case .ineligible(.unknownLauncher):
            String(localized: "This Agent's launcher isn't known yet. Refresh and try again.")
        case .incompatibleLauncher:
            String(localized: "Choose a launcher for the other Agent engine.")
        case .invalidModel:
            String(localized: "Enter a valid model ID without spaces.")
        case .lockedModel:
            String(localized: "This launcher uses its own fixed model.")
        }
    }

    static func failureMessage(_ failure: SwitchFailure) -> String {
        if let message = failure.message?.trimmingCharacters(in: .whitespacesAndNewlines), !message.isEmpty {
            return message
        }
        if let detail = failure.detail?.trimmingCharacters(in: .whitespacesAndNewlines), !detail.isEmpty {
            return detail
        }
        return String(localized: "Couldn't complete the Agent switch.")
    }
    #endif
}

#if canImport(PersonaAgentSwitch)
/// Per-session observed view state cell so one conversation's switch updates never redraw any other chat (P5).
@MainActor
@Observable
final class AgentSwitchCell {
    var viewState: SwitchState.ViewState? = nil
    var followed: SessionKey? = nil
    var dismissedTerminal = false

    init() {}
}

/// Serial owner for `SwitchState` across conversations, kept separate per hub group and session.
/// Lives off `AppModel`'s main body; views read only their own `AgentSwitchCell`.
@MainActor
final class AgentSwitchStore {
    enum PickOutcome: Equatable {
        case acknowledged(changed: Bool)
        case refused(String)
        case uncertain
        case rejected(String)
    }

    private struct Entry {
        var state: SwitchState
        var revision: UInt64
        var writeEpoch: UInt64
        var hubGroup: String
    }

    private var entries: [SessionKey: Entry] = [:]
    private var cells: [SessionKey: AgentSwitchCell] = [:]

    init() {}

    func cell(for key: SessionKey) -> AgentSwitchCell {
        if let existing = cells[key] { return existing }
        let created = AgentSwitchCell()
        if let entry = entries[key] {
            created.viewState = entry.state.viewState
        }
        cells[key] = created
        return created
    }

    func viewState(for key: SessionKey) -> SwitchState.ViewState? {
        entries[key]?.state.viewState
    }

    func isBusy(for key: SessionKey) -> Bool {
        guard let vs = entries[key]?.state.viewState else { return false }
        if case .pending = vs.phase { return true }
        return vs.isCancelling || vs.isReconciling || vs.sending != nil
    }

    /// Blocks unrelated outbox messages while a switch mutation or handoff send is active,
    /// while letting the specific waiting handoff message that owns `sending` re-enter
    /// `sendSwitchHandoff` after an offline/timeout drop so receipt lookup can recover it.
    func blocksOutboxFlush(for key: SessionKey, firstWaitingID: UUID?) -> Bool {
        guard let vs = entries[key]?.state.viewState else { return false }
        if case .pending = vs.phase { return true }
        if vs.isCancelling || vs.isReconciling { return true }
        guard let sending = vs.sending else { return false }
        guard let firstWaitingID else { return true }
        return sending.rawValue.caseInsensitiveCompare(firstWaitingID.uuidString) != .orderedSame
    }

    /// True when the store still holds `sending` for this exact `intent` and the live session
    /// still matches the same scheduled switch, allowing an idempotent retry with the same opID
    /// after `opState` confirms the hub has no active or completed receipt for it.
    func isResumingSameSend(
        _ key: SessionKey,
        intent: SwitchSendIntent,
        session: Session?,
        hubFeatures: Set<String>
    ) -> Bool {
        guard hubFeatures.contains(SwitchAccess.feature),
              let session, session.isCompleteRow,
              let vs = entries[key]?.state.viewState,
              let sending = vs.sending,
              sending == intent.clientMessageID,
              case .scheduled(let scheduled) = vs.phase,
              scheduled == intent.scheduled,
              vs.session == intent.session else { return false }
        return AgentSwitchAdapter.session(session).scheduled == intent.scheduled
    }

    /// Clears a held uncertain `sending` slot when the user explicitly retries under a fresh message ID
    /// after `opState` confirms the previous attempt did not complete.
    func clearUncertainSending(_ key: SessionKey, id: UUID) {
        guard let vs = entries[key]?.state.viewState,
              vs.sending?.rawValue.caseInsensitiveCompare(id.uuidString) == .orderedSame else { return }
        _ = finishSend(key, id: id, result: .refused(SwitchFailure(), restoreDraft: false))
    }

    func hasActiveEntry(for key: SessionKey) -> Bool {
        entries[key] != nil
    }

    func currentEpoch(for key: SessionKey) -> UInt64 {
        entries[key]?.writeEpoch ?? 0
    }

    /// Recreates the reducer from the active complete row on reopening a chat unless a local write or unresolved send
    /// is still in flight. Returns `true` when the caller should request a complete session read.
    @discardableResult
    func reopen(_ key: SessionKey, session: Session?, hubFeatures: Set<String>) -> Bool {
        let advertised = hubFeatures.contains(SwitchAccess.feature)
        if var existing = entries[key] {
            existing.state.engineSwitchAdvertised = advertised
            if !isBusy(for: key), let session, session.isCompleteRow {
                existing.revision &+= 1
                existing.state = SwitchState(
                    session: AgentSwitchAdapter.session(session),
                    revision: existing.revision,
                    engineSwitchAdvertised: advertised
                )
                existing.writeEpoch &+= 1
            }
            entries[key] = existing
            publish(key, state: existing.state.viewState, clearDismissed: false)
            return session == nil || session?.isCompleteRow != true
        }
        guard let session else { return true }
        guard session.isCompleteRow else { return true }
        let state = SwitchState(
            session: AgentSwitchAdapter.session(session),
            revision: 1,
            engineSwitchAdvertised: advertised
        )
        entries[key] = Entry(state: state, revision: 1, writeEpoch: 1, hubGroup: key.group)
        publish(key, state: state.viewState, clearDismissed: true)
        return false
    }

    func updateHubFeatures(_ group: String, features: Set<String>) {
        let advertised = features.contains(SwitchAccess.feature)
        for key in Array(entries.keys) where entries[key]?.hubGroup == group {
            guard var entry = entries[key] else { continue }
            guard entry.state.engineSwitchAdvertised != advertised else { continue }
            entry.state.engineSwitchAdvertised = advertised
            entries[key] = entry
            publish(key, state: entry.state.viewState, clearDismissed: false)
        }
    }

    /// Feeds complete session pushes for a machine. Summary rows (`!row.isCompleteRow`) are ignored here and must be
    /// resolved via a full-row read before observation.
    func observeCompleteRows(
        _ rows: [Session],
        group: String,
        hubFeatures: Set<String>,
        onFollow: (SessionKey, SessionKey) -> Void
    ) {
        let advertised = hubFeatures.contains(SwitchAccess.feature)
        let complete = rows.filter(\.isCompleteRow)
        guard !complete.isEmpty else { return }

        // Ensure rows that already carry a pending switch get tracked when complete pushes arrive.
        for row in complete where row.pendingSwitch?.agent != nil {
            let key = row.key
            if entries[key] == nil {
                let state = SwitchState(
                    session: AgentSwitchAdapter.session(row),
                    revision: 1,
                    engineSwitchAdvertised: advertised
                )
                entries[key] = Entry(state: state, revision: 1, writeEpoch: 1, hubGroup: group)
                publish(key, state: state.viewState, clearDismissed: true)
            }
        }

        let byMachine = Dictionary(grouping: complete, by: \.machineRef)
        for key in Array(entries.keys) where entries[key]?.hubGroup == group {
            guard let machineRows = byMachine[key.machineRef], !machineRows.isEmpty else { continue }
            // Feed outgoing row first, then any candidate successor naming this session in earlierLegs.
            let outgoing = machineRows.first { $0.sessionID == key.sessionID }
            let successors = machineRows.filter { row in
                row.sessionID != key.sessionID && (row.engineHistory?.contains(where: { $0.sessionId.rawValue == key.sessionID }) == true)
            }
            if let outgoing {
                applyObservation(outgoing, to: key, advertised: advertised, onFollow: onFollow)
            }
            for successor in successors {
                if entries[key] != nil {
                    applyObservation(successor, to: key, advertised: advertised, onFollow: onFollow)
                }
            }
        }
    }

    /// Observes a single complete row from a detail read. Discards the read if a push or local write superseded it.
    func observeDetailRow(
        _ row: Session,
        for key: SessionKey,
        expectedEpoch: UInt64,
        hubFeatures: Set<String>,
        onFollow: (SessionKey, SessionKey) -> Void
    ) {
        guard row.isCompleteRow else { return }
        let advertised = hubFeatures.contains(SwitchAccess.feature)
        if let entry = entries[key] {
            guard entry.writeEpoch == expectedEpoch else { return }
            applyObservation(row, to: key, advertised: advertised, onFollow: onFollow)
        } else {
            let state = SwitchState(
                session: AgentSwitchAdapter.session(row),
                revision: 1,
                engineSwitchAdvertised: advertised
            )
            entries[key] = Entry(state: state, revision: 1, writeEpoch: 1, hubGroup: key.group)
            publish(key, state: state.viewState, clearDismissed: true)
        }
    }

    func dismissTerminal(for key: SessionKey) {
        let c = cell(for: key)
        c.dismissedTerminal = true
    }

    func consumeFollow(for key: SessionKey) -> SessionKey? {
        guard let c = cells[key], let next = c.followed else { return nil }
        c.followed = nil
        return next
    }

    func clearGroup(_ group: String) {
        for key in Array(entries.keys) where entries[key]?.hubGroup == group {
            entries.removeValue(forKey: key)
            cells[key]?.viewState = nil
            cells[key]?.followed = nil
        }
    }

    func planSend(
        _ key: SessionKey,
        origin: SwitchState.SendOrigin,
        id: UUID,
        session: Session?,
        hubFeatures: Set<String>
    ) -> SwitchState.SendPlan {
        guard origin == .ownerComposer else { return .ordinary }
        let advertised = hubFeatures.contains(SwitchAccess.feature)
        guard advertised else { return .ordinary }
        if entries[key] == nil, let session, session.isCompleteRow {
            let state = SwitchState(
                session: AgentSwitchAdapter.session(session),
                revision: 1,
                engineSwitchAdvertised: advertised
            )
            entries[key] = Entry(state: state, revision: 1, writeEpoch: 1, hubGroup: key.group)
            publish(key, state: state.viewState, clearDismissed: false)
        }
        guard var entry = entries[key] else {
            // If we only have a summary row with a pending switch, hold locally while the full row reconciles.
            if session?.pendingSwitch?.agent != nil { return .waitForSwitch }
            return .ordinary
        }
        entry.state.engineSwitchAdvertised = advertised
        entries[key] = entry
        return entry.state.planSend(origin: origin, id: ClientMsgID(id.uuidString))
    }

    func beginSend(
        _ key: SessionKey,
        intent: SwitchSendIntent,
        session: Session?,
        hubFeatures: Set<String>
    ) -> SwitchState.Effect? {
        ensureEntryIfComplete(key, session: session, hubFeatures: hubFeatures)
        guard var entry = entries[key] else { return nil }
        entry.state.engineSwitchAdvertised = hubFeatures.contains(SwitchAccess.feature)
        let effect = entry.state.handle(.beginSend(intent))
        if effect != nil { entry.writeEpoch &+= 1 }
        entries[key] = entry
        publish(key, state: entry.state.viewState, clearDismissed: false)
        return effect
    }

    @discardableResult
    func finishSend(_ key: SessionKey, id: UUID, result: SwitchSendResult) -> SwitchState.Effect? {
        guard var entry = entries[key] else { return nil }
        let effect = entry.state.handle(.sendFinished(id: ClientMsgID(id.uuidString), result: result))
        entry.writeEpoch &+= 1
        entries[key] = entry
        let shouldRevealTerminal: Bool = if case .refused(_, let restoreDraft) = result, restoreDraft { true } else { false }
        publish(key, state: entry.state.viewState, clearDismissed: shouldRevealTerminal)
        return effect
    }

    func noteSendEchoed(_ key: SessionKey, id: UUID) {
        let target = id.uuidString
        for entryKey in Array(entries.keys) where entryKey.group == key.group && entryKey.machineID == key.machineID {
            guard let entry = entries[entryKey],
                  entry.state.viewState.sending?.rawValue.caseInsensitiveCompare(target) == .orderedSame else { continue }
            _ = finishSend(entryKey, id: id, result: .accepted(queued: false, waitsOnComputer: false))
        }
    }

    func noteTranscriptClientMessageIDs(_ key: SessionKey, ids: [String]) {
        guard !ids.isEmpty else { return }
        let normalized = Set(ids.map { $0.lowercased() })
        for entryKey in Array(entries.keys) where entryKey.group == key.group && entryKey.machineID == key.machineID {
            guard let entry = entries[entryKey],
                  let sendingID = entry.state.viewState.sending?.rawValue,
                  normalized.contains(sendingID.lowercased()),
                  let uuid = UUID(uuidString: sendingID) else { continue }
            _ = finishSend(entryKey, id: uuid, result: .accepted(queued: false, waitsOnComputer: false))
        }
    }

    /// Resolves and posts a switch pick to `POST /api/v1/sessions/{mid}/{sid}/modes`, then reconciles the row.
    func pick(
        key: SessionKey,
        session: Session,
        hubFeatures: Set<String>,
        launcher: SwitchLauncher,
        model pickedModel: String?,
        effort: String?,
        api: APIClient,
        refreshRow: @escaping (SessionKey, UInt64) async -> Void
    ) async -> PickOutcome {
        let switchSession = AgentSwitchAdapter.session(session)
        let access = AgentSwitchAdapter.access(for: session, hubFeatures: hubFeatures)
        let resolved: SwitchPick
        do {
            resolved = try SwitchPick.resolve(
                session: switchSession,
                access: access,
                launcher: launcher,
                model: pickedModel,
                effort: effort
            )
        } catch {
            return .rejected(AgentSwitchAdapter.rejectionMessage(error))
        }
        return await dispatchPick(resolved, key: key, session: session, hubFeatures: hubFeatures, api: api, refreshRow: refreshRow)
    }

    func dispatchPick(
        _ pick: SwitchPick,
        key: SessionKey,
        session: Session,
        hubFeatures: Set<String>,
        api: APIClient,
        refreshRow: @escaping (SessionKey, UInt64) async -> Void
    ) async -> PickOutcome {
        ensureEntryIfComplete(key, session: session, hubFeatures: hubFeatures)
        guard var entry = entries[key] else {
            return .rejected(String(localized: "Refresh this conversation before switching Agents."))
        }
        entry.state.engineSwitchAdvertised = hubFeatures.contains(SwitchAccess.feature)
        let opID = UUID()
        guard let effect = entry.state.handle(.pick(pick, id: opID)),
              case .postModes(let command) = effect else {
            return .rejected(String(localized: "A switch operation is already in progress."))
        }
        entry.writeEpoch &+= 1
        entries[key] = entry
        publish(key, state: entry.state.viewState, clearDismissed: true)

        let result = await postModes(command, key: key, api: api)
        let refreshTarget = completeModes(key: key, id: opID, result: result)
        if let (targetKey, epoch) = refreshTarget {
            await refreshRow(targetKey, epoch)
        }
        switch result {
        case .acknowledged(let changed): return .acknowledged(changed: changed)
        case .refused(let failure): return .refused(AgentSwitchAdapter.failureMessage(failure))
        case .uncertain: return .uncertain
        }
    }

    @discardableResult
    func cancel(
        key: SessionKey,
        session: Session?,
        hubFeatures: Set<String>,
        api: APIClient,
        refreshRow: @escaping (SessionKey, UInt64) async -> Void
    ) async -> Bool {
        if let session { ensureEntryIfComplete(key, session: session, hubFeatures: hubFeatures) }
        guard var entry = entries[key] else { return false }
        entry.state.engineSwitchAdvertised = hubFeatures.contains(SwitchAccess.feature)
        let opID = UUID()
        guard let effect = entry.state.handle(.cancel(id: opID)),
              case .postModes(let command) = effect else { return false }
        entry.writeEpoch &+= 1
        entries[key] = entry
        publish(key, state: entry.state.viewState, clearDismissed: true)

        let result = await postModes(command, key: key, api: api)
        let refreshTarget = completeModes(key: key, id: opID, result: result)
        if let (targetKey, epoch) = refreshTarget {
            await refreshRow(targetKey, epoch)
        }
        if case .acknowledged = result { return true }
        return false
    }

    private func ensureEntryIfComplete(_ key: SessionKey, session: Session?, hubFeatures: Set<String>) {
        guard entries[key] == nil, let session, session.isCompleteRow else { return }
        let state = SwitchState(
            session: AgentSwitchAdapter.session(session),
            revision: 1,
            engineSwitchAdvertised: hubFeatures.contains(SwitchAccess.feature)
        )
        entries[key] = Entry(state: state, revision: 1, writeEpoch: 1, hubGroup: key.group)
        publish(key, state: state.viewState, clearDismissed: false)
    }

    private func postModes(_ command: SwitchState.ModesCommand, key: SessionKey, api: APIClient) async -> SwitchModesResult {
        let targetKey = SessionKey(group: key.group, machineID: command.session.machineID.rawValue, sessionID: command.session.sessionID.rawValue)
        do {
            let (status, data) = try await api.postRawStatus(
                api.sessionAPIPath(targetKey) + "/modes",
                body: command.body,
                timeout: AgentSwitchAdapter.modesTimeout
            )
            return SwitchModesResult(status: status, body: data)
        } catch {
            return .uncertain
        }
    }

    private func completeModes(key: SessionKey, id: UUID, result: SwitchModesResult) -> (SessionKey, UInt64)? {
        guard var entry = entries[key] else { return nil }
        let effect = entry.state.handle(.modesFinished(id: id, result: result))
        entry.writeEpoch &+= 1
        let epoch = entry.writeEpoch
        entries[key] = entry
        publish(key, state: entry.state.viewState, clearDismissed: true)
        if case .refresh(let sessionKey) = effect {
            let target = SessionKey(group: key.group, machineID: sessionKey.machineID.rawValue, sessionID: sessionKey.sessionID.rawValue)
            return (target, epoch)
        }
        return nil
    }

    private func applyObservation(
        _ row: Session,
        to key: SessionKey,
        advertised: Bool,
        onFollow: (SessionKey, SessionKey) -> Void
    ) {
        guard var entry = entries[key] else { return }
        let previousPhase = entry.state.viewState.phase
        entry.state.engineSwitchAdvertised = advertised
        let nextRevision = entry.revision &+ 1
        let effect = entry.state.handle(.observe(AgentSwitchAdapter.session(row), revision: nextRevision))
        entry.revision = nextRevision
        entry.writeEpoch &+= 1
        let nextViewState = entry.state.viewState
        let phaseChanged = nextViewState.phase != previousPhase

        if case .follow(let successor) = effect {
            let nextKey = SessionKey(group: key.group, machineID: successor.machineID.rawValue, sessionID: successor.sessionID.rawValue)
            entries.removeValue(forKey: key)
            entries[nextKey] = entry
            let oldCell = cell(for: key)
            oldCell.viewState = nextViewState
            oldCell.followed = nextKey
            oldCell.dismissedTerminal = false
            publish(nextKey, state: nextViewState, clearDismissed: true)
            onFollow(key, nextKey)
            return
        }

        entries[key] = entry
        publish(key, state: nextViewState, clearDismissed: phaseChanged)
    }

    private func publish(_ key: SessionKey, state: SwitchState.ViewState?, clearDismissed: Bool) {
        guard let c = cells[key] else { return }
        if c.viewState != state { c.viewState = state }
        if clearDismissed, c.dismissedTerminal { c.dismissedTerminal = false }
    }
}
#else
/// Stub store for targets that do not link `PersonaAgentSwitch` (e.g. visionOS).
@MainActor
final class AgentSwitchStore {
    init() {}
    func updateHubFeatures(_ group: String, features: Set<String>) {}
    func clearGroup(_ group: String) {}
    func isBusy(for key: SessionKey) -> Bool { false }
    func blocksOutboxFlush(for key: SessionKey, firstWaitingID: UUID?) -> Bool { false }
    func clearUncertainSending(_ key: SessionKey, id: UUID) {}
    func noteSendEchoed(_ key: SessionKey, id: UUID) {}
    func noteTranscriptClientMessageIDs(_ key: SessionKey, ids: [String]) {}
}
#endif
