import SwiftUI

/// A named advanced Settings destination an experiment can settle into once its Labs discovery window ends
/// (`labs_window.settings_target` in `spec/features.yaml`).
enum AdvancedSettingsTarget: String, Equatable, Hashable, Sendable {
    /// Agents › Highlights (`SettingsAgentView`).
    case agentsHighlights = "agents.highlights"
}

/// Where an experiment is presented for the manager's `display_placement` projection.
enum LabExperimentPlacement: Equatable, Hashable, Sendable {
    case labs
    case advanced(AdvancedSettingsTarget)
}

/// Assistant-scoped Labs toggles surfaced under **Settings › Advanced › Labs** (#18803, #18885).
/// Each experiment follows its own `GET/PUT /api/v1/assistant` contract.
enum LabExperiment: String, CaseIterable, Identifiable, Hashable {
    case agentsHighlights
    case worktreeBuildCache
    case collaborationRoles

    enum Area: String, CaseIterable, Identifiable, Hashable {
        case agents
        case assistant

        var id: String { rawValue }

        var title: String {
            switch self {
            case .agents: String(localized: "Agents [Settings Labs Area]")
            case .assistant: String(localized: "Assistant")
            }
        }
    }

    var id: String { rawValue }

    var area: Area {
        switch self {
        case .agentsHighlights, .worktreeBuildCache: .agents
        case .collaborationRoles: .assistant
        }
    }

    var title: String {
        switch self {
        case .agentsHighlights: String(localized: "Agents Highlights tab [Settings Labs]")
        case .worktreeBuildCache: String(localized: "Warm worktree build cache [Settings Labs]")
        case .collaborationRoles: String(localized: "Collaboration roles and handoffs [Settings Labs]")
        }
    }

    var detail: String {
        switch self {
        case .agentsHighlights:
            String(localized: "Off by default. Adds a Highlights tab to the Agents list ranked by what needs you, your recent opens and replies, pins, and active work. [Settings Labs]")
        case .worktreeBuildCache:
            String(localized: "Off by default. Shares copy-on-write checkouts and warm Cargo target/ and Node node_modules/ caches across new Git worktrees without altering your source tree. [Settings Labs]")
        case .collaborationRoles:
            String(localized: "Pass on task context when switching roles or engines. [Settings Labs]")
        }
    }

    var symbol: String {
        switch self {
        case .agentsHighlights: Theme.Icon.highlights
        case .worktreeBuildCache: "externaldrive.badge.checkmark"
        case .collaborationRoles: Theme.Icon.mention
        }
    }

    var scopeText: String {
        String(localized: "This assistant, across your devices. [Settings Labs]")
    }

    var activationText: String {
        switch self {
        case .agentsHighlights:
            String(localized: "Takes effect immediately. Turning this on adds the Highlights tab without switching you away from your current view. [Settings Labs]")
        case .worktreeBuildCache:
            String(localized: "Applies immediately to your connected computers. New worktrees start reusing warm caches right away. [Settings Labs]")
        case .collaborationRoles:
            String(localized: "After turning this on, edit roles in Settings › Models and use @ to find them in chat. [Settings Labs]")
        }
    }

    var rollbackText: String {
        switch self {
        case .agentsHighlights:
            String(localized: "Turn this off anytime to hide the Highlights tab and return to your previous view. Your sessions and history are kept. [Settings Labs]")
        case .worktreeBuildCache:
            String(localized: "Turn this off anytime to clear stored worktree caches and return new checkouts to standalone builds. Existing checkouts keep working and clean up safely. [Settings Labs]")
        case .collaborationRoles:
            String(localized: "Turn this off anytime to hide roles. Your saved roles and conversation history are kept. [Settings Labs]")
        }
    }

    var unsupportedText: String {
        String(localized: "Update this assistant to change this setting. [Settings Labs]")
    }

    var accessibilityID: String {
        switch self {
        case .agentsHighlights: "settings.labs.agentsHighlights"
        case .worktreeBuildCache: "settings.labs.worktreeBuildCache"
        case .collaborationRoles: "settings.labs.collaborationRoles"
        }
    }

    /// Reads the hub's value for this experiment; `nil` means the hub does not advertise it yet.
    func read(from state: APIClient.AssistantState) -> Bool? {
        switch self {
        case .agentsHighlights: state.agentsHighlights
        case .worktreeBuildCache: state.worktreeBuildCache
        case .collaborationRoles: state.collaborationRoles
        }
    }

    /// Builds a sparse `PUT /api/v1/assistant` body. Experiments using compare-and-swap send an expected value.
    func writeBody(value: Bool, expected: Bool) -> APIClient.AssistantConfigBody {
        var body = APIClient.AssistantConfigBody()
        switch self {
        case .agentsHighlights:
            body.agentsHighlights = value
            body.expectedAgentsHighlights = expected
        case .worktreeBuildCache:
            body.worktreeBuildCache = value
            body.expectedWorktreeBuildCache = expected
        case .collaborationRoles:
            body.collaborationRoles = value
            body.expectedCollaborationRoles = expected
        }
        return body
    }

    func apply(_ value: Bool, to state: inout APIClient.AssistantState) {
        switch self {
        case .agentsHighlights: state.agentsHighlights = value
        case .worktreeBuildCache: state.worktreeBuildCache = value
        case .collaborationRoles: state.collaborationRoles = value
        }
    }

    static func experiments(in area: Area) -> [LabExperiment] {
        byArea[area] ?? []
    }

    /// The feature's id in `spec/features.yaml`.
    var featureID: String {
        switch self {
        case .agentsHighlights: "agents_highlights"
        case .worktreeBuildCache: "worktree_build_cache"
        case .collaborationRoles: "collaboration_roles"
        }
    }

    /// The advanced Settings destination this app can host the experiment in after its Labs window. Experiments
    /// without a declared destination stay in Labs.
    var advancedSettingsTarget: AdvancedSettingsTarget? {
        switch self {
        case .agentsHighlights: .agentsHighlights
        case .worktreeBuildCache, .collaborationRoles: nil
        }
    }

    private static let byArea = Dictionary(grouping: allCases, by: \.area)
}

extension APIClient.AssistantState {
    /// Where `experiment` is presented for the manager's `display_placement` projection. A feature with no Labs
    /// window, an older hub that omits the projection, or an advanced target this app does not host keeps the
    /// previous Labs behavior.
    func placement(for experiment: LabExperiment) -> LabExperimentPlacement {
        guard let decision = featureDecision(experiment.featureID),
              decision.displayPlacement == .advanced,
              let target = decision.settingsTarget.flatMap(AdvancedSettingsTarget.init(rawValue:)),
              target == experiment.advancedSettingsTarget else {
            return .labs
        }
        return .advanced(target)
    }
}

/// View model for **Settings › Advanced › Labs** (MVVM, tested against `FakeHub`).
@Observable @MainActor final class LabsSettingsModel {
    struct Deps {
        var api: () -> APIClient?
        var held: () -> APIClient.AssistantState?
        var saved: (APIClient.AssistantState) -> Void
        var toast: (Toast) -> Void
        var publishRead: (() -> (APIClient.AssistantState) -> Bool)? = nil

        @MainActor static var live: Deps {
            let app = AppModel.shared
            let scope = AssistantSettingsRequestScope(app)
            return Deps(api: { scope.api(app) },
                        held: { AssistantSettingsRequestScope(app) == scope ? app.assistantConfig : nil },
                        saved: { state in if AssistantSettingsRequestScope(app) == scope { app.assistantSettingsSaved(state) } },
                        toast: { app.toast = $0 },
                        publishRead: {
                            let sequence = app.beginAssistantSettingsRead()
                            return { state in
                                AssistantSettingsRequestScope(app) == scope
                                    && app.assistantSettingsReadSaved(state, sequence: sequence)
                            }
                        })
        }
    }

    private(set) var state: APIClient.AssistantState? = nil
    private(set) var loading = false
    private(set) var error: String? = nil
    private(set) var conflictMessage: String? = nil
    private(set) var saving: Set<LabExperiment> = []

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var client: APIClient? = nil
    @ObservationIgnored private var reads = 0

    init(deps: Deps = .live) {
        self.deps = deps
        self.state = deps.held()
    }

    private var api: APIClient? {
        if client == nil { client = deps.api()?.currentAssistantSettings() }
        return client
    }

    /// Explicit manager routing required by `PUT /api/v1/assistant` for Labs flags (`explicitSettingsTarget`).
    private var writer: APIClient? {
        guard let api, let manager = state?.manager, !manager.isEmpty else { return nil }
        return api.manager(manager)
    }

    /// Whether the connected assistant supports changing `experiment`.
    func isSupported(_ experiment: LabExperiment) -> Bool {
        guard let state, let manager = state.manager, !manager.isEmpty else { return false }
        return experiment.read(from: state) != nil
    }

    func value(for experiment: LabExperiment) -> Bool {
        guard let state else { return false }
        return experiment.read(from: state) == true
    }

    /// Whether `experiment` is shown in Labs (its projection is Labs or absent).
    func showsInLabs(_ experiment: LabExperiment) -> Bool {
        guard let state else { return true }
        return state.placement(for: experiment) == .labs
    }

    /// Experiments in `area` that Labs still lists; one settled into an advanced target leaves Labs.
    func experiments(in area: LabExperiment.Area) -> [LabExperiment] {
        LabExperiment.experiments(in: area).filter(showsInLabs)
    }

    /// Experiments the manager projection settled into `target`, which the advanced Settings page hosts instead.
    func experiments(settledIn target: AdvancedSettingsTarget) -> [LabExperiment] {
        guard let state else { return [] }
        return LabExperiment.allCases.filter { state.placement(for: $0) == .advanced(target) }
    }

    /// Adopts settings already held by the app (a push or another page's save) while no write is in flight here.
    func adopt(_ state: APIClient.AssistantState?) {
        guard let state, saving.isEmpty, self.state != state else { return }
        reads += 1
        self.state = state
    }

    func clearConflict() {
        conflictMessage = nil
    }

    static func isConflict(_ error: Error) -> Bool {
        guard let apiError = error as? APIError else { return false }
        return apiError.status == 409 || apiError.code == "configuration_conflict"
    }

    static var conflictNoticeText: String {
        String(localized: "This setting changed on another device. Reloaded the latest value — please try again. [Settings Labs]")
    }

    func load() async {
        if state == nil { state = deps.held() }
        guard let api else {
            if state == nil { error = String(localized: "Not connected to the hub yet") }
            return
        }
        reads += 1
        let read = reads
        let publishRead = deps.publishRead?()
        if state == nil { loading = true }
        do {
            let confirmed = try await api.assistant()
            guard read == reads else { return }
            let latest = publishRead?(confirmed) == false ? deps.held() : confirmed
            guard var fresh = latest else { loading = false; return }
            if let shown = state {
                for experiment in saving {
                    if let pending = experiment.read(from: shown) {
                        experiment.apply(pending, to: &fresh)
                    }
                }
            }
            state = fresh
            error = nil
            loading = false
            if publishRead == nil { deps.saved(confirmed) }
        } catch {
            guard read == reads, !error.isCancellation else { return }
            loading = false
            let text = error.shown ?? String(localized: "Can't reach the hub")
            if state != nil {
                deps.toast(Toast(String(localized: "Didn't refresh: \(text)"), style: .error))
            } else {
                self.error = text
            }
        }
    }

    func set(_ experiment: LabExperiment, to value: Bool) async {
        // Each PUT returns the whole profile, so save one experiment at a time.
        guard var shown = state, saving.isEmpty else { return }
        guard let expected = experiment.read(from: shown), let api = writer else { return }
        guard expected != value else { return }

        let before = shown
        conflictMessage = nil
        experiment.apply(value, to: &shown)
        state = shown
        saving.insert(experiment)
        defer { saving.remove(experiment) }

        do {
            let answer = try await api.setAssistant(experiment.writeBody(value: value, expected: expected))
            let ownerMatches = (before.manager ?? "").isEmpty || answer.manager == before.manager
            guard ownerMatches, experiment.read(from: answer) == value else {
                throw APIError(status: 0, message: String(localized: "The assistant did not confirm this setting. Reload before trying again. [Settings Labs]"))
            }
            // An in-flight read may still hold the profile from before this write.
            reads += 1
            state = answer
            deps.saved(answer)
        } catch {
            if var now = state {
                experiment.apply(expected, to: &now)
                state = now
            }
            if Self.isConflict(error) {
                saving.remove(experiment)
                let notice = Self.conflictNoticeText
                conflictMessage = notice
                deps.toast(Toast(notice, style: .error))
                await load()
            } else {
                let text = error.shown ?? String(localized: "Can't reach the hub")
                deps.toast(Toast(String(localized: "Couldn't save: \(text) [Settings Labs]"), style: .error))
            }
        }
    }
}

/// **Settings › Advanced › Labs** (#18803, #18885).
struct LabsSettingsView: View {
    @Environment(AppModel.self) private var model
    @State private var page = LabsSettingsModel()

    var body: some View {
        SettingsForm {
            if let conflict = page.conflictMessage {
                Section {
                    NoticeBanner(text: conflict, tone: .caution, dismiss: {
                        page.clearConflict()
                    })
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("settings.labs.conflict")
                }
            }

            if page.state == nil && page.loading {
                Section {
                    HStack(spacing: Theme.Space.s) {
                        RowProgress()
                        Text("Loading…")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                    }
                }
            } else if page.state == nil, let error = page.error {
                Section {
                    LoadProblem(text: error)
                    Button { Task { await page.load() } } label: {
                        Label("Retry", systemImage: Theme.Icon.retry).lineLimit(1)
                    }
                }
            } else {
                ForEach(LabExperiment.Area.allCases) { area in
                    let items = page.experiments(in: area)
                    if !items.isEmpty {
                        Section {
                            ForEach(items) { experiment in
                                LabExperimentSettingRows(experiment: experiment, page: page)
                            }
                        } header: {
                            SettingsHeading(area.title)
                        } footer: {
                            Text("Try features that are still being finished. If something doesn't work well, come back here and turn it off. [Settings Labs]")
                        }
                    }
                }
            }
            #if os(iOS)
            DeviceLabsSection()
            #endif
        }
        .accessibilityIdentifier("settings-labs-list")
        .themedGroupedPage()
        .detailTitle(String(localized: "Labs [Settings Entry]"))
        .task { await page.load() }
        .onChange(of: model.assistantSettingsRevision) {
            Task { await page.load() }
        }
        .refreshable { await page.load() }
    }
}

/// One experiment's switch and notes, shared by Labs and the advanced Settings page an experiment settles into.
struct LabExperimentSettingRows: View {
    let experiment: LabExperiment
    let page: LabsSettingsModel

    var body: some View {
        let supported = page.isSupported(experiment)
        let saving = page.saving.contains(experiment)
        let binding = Binding<Bool>(
            get: { page.value(for: experiment) },
            set: { next in
                guard next != page.value(for: experiment) else { return }
                Haptics.tap()
                Task { await page.set(experiment, to: next) }
            }
        )
        SettingsSwitchRow(
            title: experiment.title,
            detail: experiment.detail,
            symbol: experiment.symbol,
            accessibilityID: experiment.accessibilityID,
            isOn: binding
        )
        .disabled(!supported || !page.saving.isEmpty)
        .trailingProgress(saving)

        if !supported {
            Label(experiment.unsupportedText, systemImage: Theme.Icon.info)
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier(experiment.accessibilityID + ".unsupported")
        }

        LabsSettingNotes(scope: experiment.scopeText, activation: experiment.activationText, rollback: experiment.rollbackText)
    }
}

#if os(iOS)
struct DeviceLabsSection: View {
    @StoredValue var terminalNativeVT: Bool

    init(defaults: UserDefaults = .standard) {
        _terminalNativeVT = StoredValue(wrappedValue: false, TerminalPrefs.nativeVT, store: defaults)
    }

    var body: some View {
        Section {
            SettingsSwitchRow(
                title: String(localized: "Native Terminal Rendering [Settings Labs]"),
                detail: String(localized: "Off by default. Try a new way to draw live terminals that updates only the rows that change when possible. [Settings Labs]"),
                symbol: Theme.Icon.terminal,
                accessibilityID: "settings.labs.terminalNativeVT",
                isOn: $terminalNativeVT
            )
            LabsSettingNotes(
                scope: String(localized: "This device only. [Settings Labs]"),
                activation: String(localized: "Starts when the live terminal receives its next complete screen, or when you reopen it. [Settings Labs]"),
                rollback: String(localized: "Turn this off anytime to switch back to the previous renderer. [Settings Labs]")
            )
        } header: {
            SettingsHeading(String(localized: "This Device [Settings Scope]"))
        }
    }
}
#endif

private struct LabsSettingNotes: View {
    let scope: String
    let activation: String
    let rollback: String

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            detailLine(label: String(localized: "Applies to [Settings Labs]"), value: scope)
            detailLine(label: String(localized: "Takes effect [Settings Labs]"), value: activation)
            detailLine(label: String(localized: "Going back [Settings Labs]"), value: rollback)
        }
        .padding(.vertical, Theme.Space.xxs)
    }

    private func detailLine(label: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Text(label)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
            Text(value)
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
