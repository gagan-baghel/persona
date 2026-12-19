import Foundation
import Observation

public struct IntegrationsViewState: Equatable, Sendable {
    public let manager: IntegrationManagerID?
    public let catalog: IntegrationLoad<IntegrationCatalogSource>
    public let detail: IntegrationDetailState?
    public let capabilityDetail: CapabilityDetailState?
    public let moduleAction: ModuleLifecycleActionState?
    public let editor: IntegrationEditorState?
}

public struct IntegrationDetailState: Equatable, Sendable {
    public let ref: IntegrationRef
    public let content: IntegrationLoad<IntegrationDetail>
}

public struct CapabilityDetailState: Equatable, Sendable {
    public let ref: CapabilityRef
    public let content: IntegrationLoad<CapabilityDetail>
}

public struct ModuleLifecycleActionState: Equatable, Sendable {
    public let manager: IntegrationManagerID
    public let moduleID: CapabilityModuleID
    public let phase: Phase
    public let lastReceipt: ModuleSwitchView?
    public let failure: IntegrationFailure?

    public enum Phase: Equatable, Sendable {
        case idle
        case saving
        case savedLive(enabled: Bool)
        case restarting
        case restarted
    }

    public init(
        manager: IntegrationManagerID,
        moduleID: CapabilityModuleID,
        phase: Phase,
        lastReceipt: ModuleSwitchView? = nil,
        failure: IntegrationFailure? = nil
    ) {
        self.manager = manager
        self.moduleID = moduleID
        self.phase = phase
        self.lastReceipt = lastReceipt
        self.failure = failure
    }
}

public struct IntegrationEditorState: Equatable, Sendable {
    public internal(set) var base: IntegrationSettings?
    public internal(set) var draft: IntegrationDraft?
    public internal(set) var activity: Activity = .idle
    public internal(set) var conflict: IntegrationConflict?
    public internal(set) var failure: IntegrationFailure?
    public let ref: IntegrationRef

    public enum Activity: Equatable, Sendable {
        case idle, reading, saving
    }

    public var canSave: Bool {
        activity == .idle && conflict == nil && draft != nil && base?.readOnly == false
    }
}

public struct IntegrationConflict: Equatable, Sendable {
    /// Populated by an explicit refresh. The original base and draft remain in the editor.
    public let latest: IntegrationSettings?
}

public enum IntegrationConflictResolution: Equatable, Sendable {
    case useLatest
    case merge(IntegrationDraft)
}

public enum IntegrationsAction: Sendable {
    case selectManager(IntegrationManagerID)
    case refreshCatalog(IntegrationManagerID)
    case openDetail(IntegrationRef)
    case closeDetail(IntegrationRef)
    case openCapabilityDetail(CapabilityRef)
    case closeCapabilityDetail(CapabilityRef)
    case toggleBuiltInModule(moduleID: CapabilityModuleID, enabled: Bool, targetRef: CapabilityRef?)
    case restartSelectedManager(moduleID: CapabilityModuleID, targetRef: CapabilityRef?)
    case clearModuleAction
    case showEditor(IntegrationRef)
    case closeEditor(IntegrationRef)
    case edit(IntegrationRef, IntegrationDraft)
    case discardDraft(IntegrationRef)
    case refreshEditor(IntegrationRef)
    case resolveConflict(IntegrationRef, IntegrationConflictResolution)
    case save(IntegrationRef)
}

/// A Settings surface owns one store for the lifetime of its hub credential.
@MainActor @Observable
public final class IntegrationsStore {
    private let client: IntegrationsClient
    private let restartPollInterval: Duration
    private let restartTimeout: Duration
    private var manager: IntegrationManagerID?
    private var catalog: IntegrationLoad<IntegrationCatalogSource> = .idle
    private var detail: IntegrationDetailState?
    private var capabilityDetail: CapabilityDetailState?
    private var moduleAction: ModuleLifecycleActionState?
    private var editor: IntegrationRef?
    // Only the visible editor and user drafts are retained. A clean editor is released on close.
    private var editors: [IntegrationRef: EditorSession] = [:]
    @ObservationIgnored private var catalogRequest = UUID()
    @ObservationIgnored private var detailRequest = UUID()
    @ObservationIgnored private var capabilityDetailRequest = UUID()
    @ObservationIgnored private var moduleActionRequest = UUID()

    private struct EditorSession {
        let id = UUID()
        var state: IntegrationEditorState
    }

    public init(
        client: IntegrationsClient,
        restartPollInterval: Duration = .milliseconds(1500),
        restartTimeout: Duration = .seconds(60)
    ) {
        self.client = client
        self.restartPollInterval = restartPollInterval
        self.restartTimeout = restartTimeout
    }

    public var viewState: IntegrationsViewState {
        IntegrationsViewState(
            manager: manager,
            catalog: catalog,
            detail: detail,
            capabilityDetail: capabilityDetail,
            moduleAction: moduleAction,
            editor: editor.flatMap { editors[$0]?.state }
        )
    }

    public func send(_ action: IntegrationsAction) async {
        switch action {
        case .selectManager(let selected):
            guard selected != manager else { return }
            closeEditor()
            detailRequest = UUID()
            detail = nil
            capabilityDetailRequest = UUID()
            capabilityDetail = nil
            moduleActionRequest = UUID()
            moduleAction = nil
            manager = selected
            catalog = .idle
            await loadCatalog(selected)
        case .refreshCatalog(let selected):
            guard selected == manager else { return }
            await loadCatalog(selected)
        case .openDetail(let ref):
            guard ref.manager == manager, case .loaded(.projection) = catalog else { return }
            if detail?.ref != ref { closeEditor() }
            await loadDetail(ref)
        case .closeDetail(let ref):
            guard detail?.ref == ref else { return }
            closeEditor()
            detailRequest = UUID()
            detail = nil
        case .openCapabilityDetail(let ref):
            guard let activeManager = manager, ref.manager.rawValue == activeManager.rawValue,
                  case .loaded(.capabilities) = catalog else { return }
            if capabilityDetail?.ref != ref {
                closeEditor()
                if moduleAction?.manager != activeManager {
                    moduleActionRequest = UUID()
                    moduleAction = nil
                }
            }
            await loadCapabilityDetail(ref)
        case .closeCapabilityDetail(let ref):
            guard capabilityDetail?.ref == ref else { return }
            closeEditor()
            capabilityDetailRequest = UUID()
            capabilityDetail = nil
            if moduleAction?.phase != .restarting {
                moduleAction = nil
            }
        case let .toggleBuiltInModule(moduleID, enabled, targetRef):
            await toggleBuiltInModule(moduleID: moduleID, enabled: enabled, targetRef: targetRef)
        case let .restartSelectedManager(moduleID, targetRef):
            await restartSelectedManager(moduleID: moduleID, targetRef: targetRef)
        case .clearModuleAction:
            if moduleAction?.phase != .saving && moduleAction?.phase != .restarting {
                moduleAction = nil
            }
        case .showEditor(let ref):
            guard ref.manager == manager, case .loaded = catalog, [.channel, .extension].contains(ref.kind) else { return }
            if editor != ref { closeEditor() }
            editor = ref
            if editors[ref] == nil {
                editors[ref] = EditorSession(state: IntegrationEditorState(ref: ref))
                await loadEditor(ref)
            }
        case .closeEditor(let ref):
            guard editor == ref else { return }
            closeEditor()
        case .edit(let ref, let draft):
            guard var state = idleEditor(ref), state.base?.readOnly == false, state.conflict == nil,
                  draft.matches(ref.kind) else { return }
            state.draft = draft
            state.failure = nil
            editors[ref]?.state = state
        case .discardDraft(let ref):
            guard var state = idleEditor(ref), state.conflict == nil else { return }
            state.draft = nil
            state.failure = nil
            editors[ref]?.state = state
        case .refreshEditor(let ref):
            guard idleEditor(ref) != nil else { return }
            await loadEditor(ref)
        case .resolveConflict(let ref, let resolution):
            resolveConflict(ref, resolution)
        case .save(let ref):
            guard let state = idleEditor(ref), state.canSave, let base = state.base, let draft = state.draft else { return }
            await save(ref, base: base, draft: draft)
        }
    }

    private func loadCatalog(_ selected: IntegrationManagerID, silent: Bool = false) async {
        let request = UUID()
        catalogRequest = request
        let previous = catalog
        if !silent {
            catalog = .loading
        }
        let content = await load { () async throws(IntegrationFailure) in
            try await client.catalog(for: selected)
        }
        guard catalogRequest == request, manager == selected else { return }
        if Task.isCancelled {
            catalog = previous == .loading ? .idle : previous
            return
        }
        if silent, case .failed = content, case .loaded = previous {
            catalog = previous
            return
        }
        catalog = content
        if case .loaded(.legacy) = catalog, detail != nil || capabilityDetail != nil {
            closeEditor()
            detailRequest = UUID()
            detail = nil
            capabilityDetailRequest = UUID()
            capabilityDetail = nil
        }
        if case .loaded(.projection) = catalog, capabilityDetail != nil {
            closeEditor()
            capabilityDetailRequest = UUID()
            capabilityDetail = nil
        }
        if case .loaded(.capabilities) = catalog, detail != nil {
            closeEditor()
            detailRequest = UUID()
            detail = nil
        }
    }

    private func loadDetail(_ ref: IntegrationRef) async {
        let request = UUID()
        detailRequest = request
        let previous = detail?.ref == ref ? detail?.content : nil
        detail = IntegrationDetailState(ref: ref, content: .loading)
        let content = await load { () async throws(IntegrationFailure) in
            try await client.detail(for: ref)
        }
        guard detailRequest == request, manager == ref.manager else { return }
        let restored = previous == .loading ? .idle : previous ?? .idle
        detail = IntegrationDetailState(ref: ref, content: Task.isCancelled ? restored : content)
    }

    private func loadCapabilityDetail(_ ref: CapabilityRef, silent: Bool = false) async {
        let request = UUID()
        capabilityDetailRequest = request
        let previous = capabilityDetail?.ref == ref ? capabilityDetail?.content : nil
        if !silent {
            capabilityDetail = CapabilityDetailState(ref: ref, content: .loading)
        }
        let content = await load { () async throws(IntegrationFailure) in
            try await client.capabilityDetail(for: ref)
        }
        guard capabilityDetailRequest == request, manager?.rawValue == ref.manager.rawValue else { return }
        if Task.isCancelled {
            let restored = previous == .loading ? .idle : previous ?? .idle
            capabilityDetail = CapabilityDetailState(ref: ref, content: restored)
            return
        }
        if silent, case .failed = content, case .loaded = previous {
            return
        }
        capabilityDetail = CapabilityDetailState(ref: ref, content: content)
    }

    private func toggleBuiltInModule(
        moduleID: CapabilityModuleID,
        enabled: Bool,
        targetRef: CapabilityRef?
    ) async {
        guard let activeManager = manager else { return }
        if let targetRef, targetRef.manager.rawValue != activeManager.rawValue { return }
        if let current = moduleAction, current.phase == .saving || current.phase == .restarting { return }
        let request = UUID()
        moduleActionRequest = request
        moduleAction = ModuleLifecycleActionState(
            manager: activeManager,
            moduleID: moduleID,
            phase: .saving
        )
        do throws(IntegrationFailure) {
            let receipt = try await client.setModuleEnabled(moduleID, enabled: enabled, for: activeManager)
            guard moduleActionRequest == request, manager == activeManager else { return }
            let loadedNow = receipt.loaded.contains(moduleID.rawValue)
            let phase: ModuleLifecycleActionState.Phase = loadedNow == enabled ? .savedLive(enabled: enabled) : .idle
            moduleAction = ModuleLifecycleActionState(
                manager: activeManager,
                moduleID: moduleID,
                phase: phase,
                lastReceipt: receipt
            )
            await loadCatalog(activeManager, silent: true)
            if let targetRef, capabilityDetail?.ref == targetRef, manager == activeManager {
                await loadCapabilityDetail(targetRef, silent: true)
            }
        } catch {
            guard moduleActionRequest == request, manager == activeManager else { return }
            moduleAction = ModuleLifecycleActionState(
                manager: activeManager,
                moduleID: moduleID,
                phase: .idle,
                failure: error
            )
            if case .http(status: 409, code: _, message: _) = error {
                await loadCatalog(activeManager, silent: true)
                if let targetRef, capabilityDetail?.ref == targetRef, manager == activeManager {
                    await loadCapabilityDetail(targetRef, silent: true)
                }
            }
        }
    }

    private func restartSelectedManager(
        moduleID: CapabilityModuleID,
        targetRef: CapabilityRef?
    ) async {
        guard let activeManager = manager else { return }
        if let targetRef, targetRef.manager.rawValue != activeManager.rawValue { return }
        if let current = moduleAction, current.phase == .saving || current.phase == .restarting { return }
        let request = UUID()
        moduleActionRequest = request
        let previousReceipt = moduleAction?.lastReceipt
        moduleAction = ModuleLifecycleActionState(
            manager: activeManager,
            moduleID: moduleID,
            phase: .restarting,
            lastReceipt: previousReceipt
        )
        do throws(IntegrationFailure) {
            let receipt = try await client.restartManager(activeManager)
            guard moduleActionRequest == request, manager == activeManager else { return }
            guard receipt.ok else {
                moduleAction = ModuleLifecycleActionState(
                    manager: activeManager,
                    moduleID: moduleID,
                    phase: .idle,
                    lastReceipt: previousReceipt,
                    failure: .http(status: 409, code: "restart_unsupported", message: nil)
                )
                return
            }
        } catch {
            guard moduleActionRequest == request, manager == activeManager else { return }
            moduleAction = ModuleLifecycleActionState(
                manager: activeManager,
                moduleID: moduleID,
                phase: .idle,
                lastReceipt: previousReceipt,
                failure: error
            )
            return
        }

        let deadline = ContinuousClock.now + restartTimeout
        var sawOffline = false
        var onlineChecks = 0
        while ContinuousClock.now < deadline {
            try? await Task.sleep(for: restartPollInterval)
            guard !Task.isCancelled, moduleActionRequest == request, manager == activeManager else { return }
            do throws(IntegrationFailure) {
                let refreshedCatalog = try await client.catalog(for: activeManager)
                guard moduleActionRequest == request, manager == activeManager else { return }
                var refreshedDetail: CapabilityDetail?
                if let targetRef, capabilityDetail?.ref == targetRef, case .capabilities = refreshedCatalog {
                    refreshedDetail = try await client.capabilityDetail(for: targetRef)
                    guard moduleActionRequest == request, manager == activeManager else { return }
                }
                onlineChecks += 1
                let settled = refreshedDetail?.item.moduleLifecycle?.restartRequired == false
                if settled || sawOffline || onlineChecks >= 2 {
                    catalog = .loaded(refreshedCatalog)
                    if let targetRef, let refreshedDetail, capabilityDetail?.ref == targetRef {
                        capabilityDetail = CapabilityDetailState(ref: targetRef, content: .loaded(refreshedDetail))
                    }
                    moduleAction = ModuleLifecycleActionState(
                        manager: activeManager,
                        moduleID: moduleID,
                        phase: .restarted,
                        lastReceipt: previousReceipt
                    )
                    return
                }
            } catch .offline, .transport {
                sawOffline = true
            } catch .http(status: 503, code: _, message: _) {
                sawOffline = true
            } catch {
                guard moduleActionRequest == request, manager == activeManager else { return }
                moduleAction = ModuleLifecycleActionState(
                    manager: activeManager,
                    moduleID: moduleID,
                    phase: .idle,
                    lastReceipt: previousReceipt,
                    failure: error
                )
                return
            }
        }
        guard moduleActionRequest == request, manager == activeManager else { return }
        moduleAction = ModuleLifecycleActionState(
            manager: activeManager,
            moduleID: moduleID,
            phase: .idle,
            lastReceipt: previousReceipt,
            failure: .offline
        )
    }

    private func closeEditor() {
        if let editor, editors[editor]?.state.draft == nil { editors[editor] = nil }
        editor = nil
    }

    private func idleEditor(_ ref: IntegrationRef) -> IntegrationEditorState? {
        guard editor == ref, let state = editors[ref]?.state, state.activity == .idle else { return nil }
        return state
    }

    private func loadEditor(_ ref: IntegrationRef) async {
        guard var session = editors[ref] else { return }
        session.state.activity = .reading
        session.state.failure = nil
        editors[ref] = session
        do {
            let latest = try await client.settings(for: ref)
            if !Task.isCancelled {
                if session.state.conflict != nil || (session.state.draft != nil && session.state.base?.revision != latest.revision) {
                    session.state.conflict = IntegrationConflict(latest: latest)
                } else {
                    session.state.base = latest
                }
            }
        } catch {
            if !Task.isCancelled { session.state.failure = error }
        }
        finish(session, for: ref)
    }

    private func resolveConflict(_ ref: IntegrationRef, _ resolution: IntegrationConflictResolution) {
        guard var state = idleEditor(ref), let latest = state.conflict?.latest else { return }
        switch resolution {
        case .useLatest:
            state.draft = nil
        case .merge(let draft):
            guard !latest.readOnly, draft.matches(ref.kind) else { return }
            state.draft = draft
        }
        state.base = latest
        state.conflict = nil
        state.failure = nil
        editors[ref]?.state = state
    }

    private func save(_ ref: IntegrationRef, base: IntegrationSettings, draft: IntegrationDraft) async {
        guard var session = editors[ref] else { return }
        session.state.activity = .saving
        session.state.failure = nil
        editors[ref] = session
        do {
            let saved = try await client.save(draft, replacing: base)
            session.state.base = saved
            session.state.draft = nil
        } catch .http(status: 409, code: "settings_moved", message: _) {
            session.state.conflict = IntegrationConflict(latest: nil)
        } catch {
            // Cancellation or a lost reply can leave the save outcome unknown. Keep the user's draft.
            session.state.failure = error
        }
        finish(session, for: ref)
    }

    private func finish(_ session: EditorSession, for ref: IntegrationRef) {
        guard editors[ref]?.id == session.id else { return }
        var session = session
        session.state.activity = .idle
        editors[ref] = editor == ref || session.state.draft != nil ? session : nil
    }

    private func load<Value>(_ request: () async throws(IntegrationFailure) -> Value) async -> IntegrationLoad<Value> {
        do { return .loaded(try await request()) }
        catch { return .failed(error) }
    }
}
