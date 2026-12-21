import Observation
import SwiftUI

/// One takeover flow for the iOS chat notice and the Agents row menu (iPhone and iPad), aligned with
/// the unified `TakeoverCapability` contract (`DriverTakeoverKind`, `w7-f5`).
@MainActor @Observable
final class CodexTakeoverCoordinator {
    enum Pending {
        case takeover(Session, APIClient.CodexTakeoverInfo)
        case continuation(Session, APIClient.CodexTakeoverInfo)
        case claudeTakeover(Session, APIClient.ClaudeTakeoverInfo)
    }

    var pending: Pending?
    var error: String?
    private(set) var isBusy = false

    var needsTakeoverConfirmation: Bool {
        switch pending {
        case .takeover, .claudeTakeover: true
        case .continuation, nil: false
        }
    }

    var needsContinuationConfirmation: Bool {
        if case .continuation = pending { return true }
        return false
    }

    static func continuationOnlyInfo(for error: Error, original: APIClient.CodexTakeoverInfo) -> APIClient.CodexTakeoverInfo? {
        guard (error as? APIError)?.code == "codex_takeover_continue_only" else { return nil }
        var info = original
        info.canResume = false
        info.reason = "encrypted_context"
        return info
    }

    func takeOver(_ session: Session, model: AppModel) async -> Session? {
        guard !isBusy else { return nil }
        guard let capability = session.takeoverCapability, capability.isExecutable else { return nil }
        guard let api = model.api(session.key.group) else { return fail(String(localized: "Can't reach this computer's hub. Try again later.")) }
        isBusy = true
        defer { isBusy = false }
        do {
            switch capability.kind {
            case .codex:
                let info = try await api.codexTakeoverInfo(machine: session.machineID, session: session.sessionID)
                guard info.canResume else {
                    pending = .continuation(session, info)
                    return nil
                }
                guard info.running else { return try await executeTakeover(session, info: info, confirmStop: false, api: api) }
                pending = .takeover(session, info)
                return nil
            case .claude:
                let info = try await api.claudeTakeoverInfo(machine: session.machineID, session: session.sessionID)
                guard info.canResume, let token = info.token, !token.isEmpty else {
                    return fail(String(localized: "This session cannot be safely resumed. Continue in a new session instead."))
                }
                pending = .claudeTakeover(session, info)
                return nil
            case .driver, .unknown:
                return nil
            }
        } catch { return fail(error.localizedDescription) }
    }

    func continueInNewSession(_ session: Session, model: AppModel) async -> Session? {
        guard !isBusy else { return nil }
        guard let capability = session.takeoverCapability, capability.isExecutable, capability.supportsContinuation else { return nil }
        guard let api = model.api(session.key.group) else { return fail(String(localized: "Can't reach this computer's hub. Try again later.")) }
        isBusy = true
        defer { isBusy = false }
        do {
            let info = try await api.codexTakeoverInfo(machine: session.machineID, session: session.sessionID)
            if !info.canResume {
                pending = .continuation(session, info)
                return nil
            }
            return try await executeContinuation(session, info: info, api: api)
        } catch { return fail(error.localizedDescription) }
    }

    func confirm(model: AppModel) async -> Session? {
        guard !isBusy else { return nil }
        guard let pending else { return nil }
        self.pending = nil
        let session: Session
        switch pending {
        case let .takeover(s, _), let .continuation(s, _), let .claudeTakeover(s, _):
            session = s
        }
        guard let api = model.api(session.key.group) else { return fail(String(localized: "Can't reach this computer's hub. Try again later.")) }
        isBusy = true
        defer { isBusy = false }
        do {
            switch pending {
            case let .takeover(_, info):
                return try await executeTakeover(session, info: info, confirmStop: true, api: api)
            case let .continuation(_, info):
                return try await executeContinuation(session, info: info, api: api)
            case let .claudeTakeover(_, info):
                guard let token = info.token, !token.isEmpty else {
                    return fail(String(localized: "This session cannot be safely resumed. Continue in a new session instead."))
                }
                return try await api.claudeTakeover(machine: session.machineID, session: session.sessionID, token: token, confirmStop: true)
            }
        } catch { return fail(error.localizedDescription) }
    }

    private func executeTakeover(_ session: Session, info: APIClient.CodexTakeoverInfo, confirmStop: Bool, api: APIClient) async throws -> Session? {
        do {
            return try await api.codexTakeover(machine: session.machineID, session: session.sessionID, token: info.token, confirmStop: confirmStop)
        } catch {
            guard let continuation = Self.continuationOnlyInfo(for: error, original: info) else { throw error }
            pending = .continuation(session, continuation)
            return nil
        }
    }

    private func executeContinuation(_ session: Session, info: APIClient.CodexTakeoverInfo, api: APIClient) async throws -> Session {
        try await api.start(.init(machineID: session.machineID, cwd: info.cwd, launcher: "codex",
                                  prompt: info.continuationPrompt, async: false, todoID: session.todo?.id))
    }

    private func fail(_ message: String) -> Session? { error = message; return nil }
}

struct CodexTakeoverControl: View {
    @Environment(AppModel.self) private var model
    var session: Session
    var coordinator: CodexTakeoverCoordinator
    var onSession: (Session) -> Void

    var body: some View {
        #if os(iOS)
        if let capability = session.takeoverCapability, capability.isExecutable {
            HStack(spacing: Theme.Space.s) {
                if capability.canResume {
                    Button(role: .destructive) { run { await coordinator.takeOver(session, model: model) } } label: {
                        Text("Take over").lineLimit(1)
                    }
                    .themedButton()
                }
                if capability.supportsContinuation {
                    Button { run { await coordinator.continueInNewSession(session, model: model) } } label: {
                        Text("Continue in a new session").lineLimit(1)
                    }
                    .themedButton()
                }
            }
        }
        #else
        EmptyView()
        #endif
    }

    private func run(_ operation: @escaping () async -> Session?) {
        Task { if let result = await operation() { onSession(result) } }
    }
}

struct CodexTakeoverDialogs: ViewModifier {
    @Environment(AppModel.self) private var model
    var coordinator: CodexTakeoverCoordinator
    var onSession: (Session) -> Void

    func body(content: Content) -> some View {
        #if os(iOS)
        content
            .accessibleConfirmationDialog(takeoverTitle, isPresented: Binding(
                get: { coordinator.needsTakeoverConfirmation }, set: { if !$0 { coordinator.pending = nil } }
            ), titleVisibility: .visible, hasCancel: true) {
                Button("Take over", role: .destructive) { confirm() }
                Button("Cancel", role: .cancel) { coordinator.pending = nil }
            } message: { Text(takeoverMessage) }
            .accessibleConfirmationDialog("Continue in a new session?", isPresented: Binding(
                get: { coordinator.needsContinuationConfirmation }, set: { if !$0 { coordinator.pending = nil } }
            ), titleVisibility: .visible, hasCancel: true) {
                Button("Continue in a new session") { confirm() }
                Button("Cancel", role: .cancel) { coordinator.pending = nil }
            } message: { Text(continuationMessage) }
            .alert("Session note", isPresented: Binding(
                get: { coordinator.error != nil }, set: { if !$0 { coordinator.error = nil } }
            )) {
                Button("OK", role: .cancel) { coordinator.error = nil }
            } message: { Text(coordinator.error ?? "") }
        #else
        content
        #endif
    }

    private func confirm() {
        Task { if let result = await coordinator.confirm(model: model) { onSession(result) } }
    }

    private var takeoverTitle: String {
        if case .claudeTakeover = coordinator.pending {
            return String(localized: "Take over this Claude session?")
        }
        return String(localized: "Take over this Codex session?")
    }

    private var takeoverMessage: String {
        if case let .claudeTakeover(_, info) = coordinator.pending, !info.running {
            return String(localized: "Resume this Claude session directly in Persona.")
        }
        return String(localized: "This will end the turn currently running in the terminal.")
    }

    private var continuationMessage: String {
        guard case let .continuation(_, info) = coordinator.pending,
              info.reason == "encrypted_context" else {
            return String(localized: "This session cannot be safely resumed. Continue in a new session instead.")
        }
        return String(localized: "This conversation's context is sealed. Continue in a new session instead.")
    }
}

extension View {
    func codexTakeoverDialogs(coordinator: CodexTakeoverCoordinator, onSession: @escaping (Session) -> Void) -> some View {
        modifier(CodexTakeoverDialogs(coordinator: coordinator, onSession: onSession))
    }
}
