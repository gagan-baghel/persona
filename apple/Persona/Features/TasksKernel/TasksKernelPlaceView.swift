#if os(iOS)
import PersonaWire
import PersonalTodos
import SwiftUI
import TasksKernel

/// Top-level entry surface for Tasks and Personal To-dos on iOS (`tasks-kernel` GA, #31885).
/// Negotiates Core Tasks (`tasks_contracts_v1` / `tasks_write_routes_v1`) and Personal To-dos (`module.personal-todos`)
/// via `TasksDiscovery`:
/// - Uses Core Tasks directly on any selected Manager advertising `tasks_contracts_v1`.
/// - Exposes Personal To-dos when `module.personal-todos` is enabled on the selected Manager, collapsing single-home
///   to Core Tasks when off (except explicit calendar setup requests).
/// - Shows read-only upgrade guidance on older Hubs lacking `tasks_contracts_v1` and strictly forbids blind writes
///   while capabilities are unknown (no fallback to the retired legacy writable To-dos shell).
/// - Rebuilds transport and stores when Hub, credentials, or manager scope changes, and resets them on leave.
struct TasksKernelPlaceView: View {
    @State private var session = TasksKernelSession()
    @State private var showCreateCore = false
    @State private var showCreatePersonal = false
    @State private var pushedCoreTask: CoreTaskDetailRoute? = nil
    @State private var pushedPersonalTodo: PersonalTodoDetailRoute? = nil
    @State private var scopeSnapshot: HostScopeSnapshot? = nil
    @State private var visitToken = 0
    /// Which split side navigation or a deep link asked for (`TodosSplit`).
    @State private var requested = TodosSurfaceRequest.shared

    private var effectiveSurface: TasksKernelSurface {
        TasksKernelRouting.resolveSurface(
            requested: requested.surface,
            allowsPersonalSetup: requested.allowsPersonalSetup,
            coreAccess: session.coreAccess,
            hasPersonalStore: session.personalStore != nil
        )
    }

    private var navigationTitleText: String {
        effectiveSurface == .personal
            ? String(localized: "Personal To-dos [Tasks Kernel]")
            : String(localized: "Tasks [Tasks Kernel]")
    }

    var body: some View {
        Group {
            if !session.discoveryLoaded {
                discoveringView
            } else {
                switch session.state {
                case .active:
                    kernelWorkspace
                case .assistantOffline:
                    offlineView
                case .upgradeRequired:
                    upgradeRequiredView
                case .capabilityUnknown:
                    capabilityUnknownView
                }
            }
        }
        .background {
            TasksKernelScopeWatcher { snapshot in
                if scopeSnapshot != snapshot {
                    scopeSnapshot = snapshot
                }
            }
        }
        .task(id: "\(scopeSnapshot?.reloadToken ?? "none")|\(visitToken)") {
            guard let snapshot = scopeSnapshot else { return }
            configureLiveSession()
            await session.activate(
                scopeKey: snapshot.scopeKey,
                helloFeatures: snapshot.helloFeatures,
                managerDisplayNames: snapshot.managerNames,
                fallbackManagerID: snapshot.fallbackManagerID
            )
            #if DEBUG
            applyDebugLaunchTarget()
            #endif
        }
        .onTabVisibility(
            appear: {
                if !session.discoveryLoaded {
                    visitToken &+= 1
                }
            },
            disappear: {
                // Keep stores alive while a detail view is pushed on top of this stack;
                // reset and release retained data when truly leaving the page (P9, P11).
                guard pushedCoreTask == nil && pushedPersonalTodo == nil else { return }
                Task { await session.teardown() }
            }
        )
    }

    private var discoveringView: some View {
        VStack(spacing: Theme.Space.m) {
            RowProgress()
            Text("Checking task capabilities… [Tasks Kernel]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .themedGroupedPage()
        .detailTitle(String(localized: "Tasks [Tasks Kernel]"))
        .navigationBarTitleDisplayMode(.inline)
    }

    private var kernelWorkspace: some View {
        VStack(spacing: Theme.Space.flush) {
            if effectiveSurface == .personal, let personalStore = session.personalStore {
                PersonalTodosView(
                    store: personalStore,
                    session: session,
                    openDetail: { itemID in
                        pushedPersonalTodo = PersonalTodoDetailRoute(itemID: itemID)
                    },
                    showCoreTask: { address in
                        openDelegatedCoreTask(address)
                    },
                    showCreate: $showCreatePersonal
                )
            } else if effectiveSurface == .personal, requested.allowsPersonalSetup, session.coreAccess.canRead {
                // Explicit calendar link while Personal To-dos is off: offer module setup (#24893).
                PersonalTodosStartingView(moduleSwitch: session.personalModuleSwitch(), onUp: { visitToken &+= 1 })
            } else if let coreStore = session.coreStore {
                CoreTasksListView(
                    store: coreStore,
                    session: session,
                    openDetail: { address in
                        pushedCoreTask = CoreTaskDetailRoute(address: address)
                    },
                    showCreate: $showCreateCore
                )
            } else {
                upgradeRequiredContent
            }
        }
        .themedGroupedPage()
        .detailTitle(navigationTitleText)
        .navigationBarTitleDisplayMode(.inline)
        .pageToolbar {
            if effectiveSurface == .personal, session.personalStore != nil {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        Haptics.tap()
                        showCreatePersonal = true
                    } label: {
                        ThemedIcon(Theme.Icon.add)
                    }
                    .accessibilityLabel(String(localized: "New Personal To-Do [Tasks Kernel]"))
                    .accessibilityIdentifier("tasksKernel.personal.toolbar.add")
                }
            } else if effectiveSurface == .core, session.canWriteCore {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        Haptics.tap()
                        showCreateCore = true
                    } label: {
                        ThemedIcon(Theme.Icon.add)
                    }
                    .accessibilityLabel(String(localized: "New Task [Tasks Kernel]"))
                    .accessibilityIdentifier("tasksKernel.core.toolbar.add")
                }
            }
        }
        .navigationDestination(item: $pushedCoreTask) { route in
            CoreTaskDetailView(address: route.address, session: session)
        }
        .navigationDestination(item: $pushedPersonalTodo) { route in
            if let personalStore = session.personalStore {
                PersonalTodoDetailView(itemID: route.itemID, store: personalStore, session: session)
            }
        }
        // Push any requested to-do detail once discovery settles and its owning surface is ready.
        .task(id: detailReadiness) { pushRequestedDetail() }
        .accessibilityIdentifier("tasksKernel.workspace")
    }

    private var offlineView: some View {
        ScrollView {
            EmptyStateView(
                symbol: Theme.Icon.offline,
                title: String(localized: "Assistant Offline [Tasks Kernel]"),
                message: String(localized: "Reconnect this assistant to view and update tasks. [Tasks Kernel]"),
                action: (title: String(localized: "Retry [Tasks Kernel]"), run: retryActivation),
                tint: Theme.caution
            )
            .padding(Theme.Space.xl)
        }
        .themedGroupedPage()
        .detailTitle(String(localized: "Tasks [Tasks Kernel]"))
        .navigationBarTitleDisplayMode(.inline)
        .accessibilityIdentifier("tasksKernel.core.offline")
    }

    private var upgradeRequiredView: some View {
        upgradeRequiredContent
            .detailTitle(String(localized: "Tasks [Tasks Kernel]"))
            .navigationBarTitleDisplayMode(.inline)
    }

    private var upgradeRequiredContent: some View {
        ScrollView {
            EmptyStateView(
                symbol: Theme.Icon.info,
                title: String(localized: "Update Needed for Tasks [Tasks Kernel]"),
                message: String(localized: "This assistant runs an older version that doesn't support Tasks yet. Update the assistant to view and manage tasks here. [Tasks Kernel]"),
                action: (title: String(localized: "Retry [Tasks Kernel]"), run: retryActivation)
            )
            .padding(Theme.Space.xl)
        }
        .themedGroupedPage()
        .accessibilityIdentifier("tasksKernel.core.upgradeRequired")
    }

    private var capabilityUnknownView: some View {
        ScrollView {
            EmptyStateView(
                symbol: Theme.Icon.info,
                title: String(localized: "Checking Assistant Capabilities [Tasks Kernel]"),
                message: String(localized: "Task capabilities for this assistant couldn't be confirmed yet. Editing stays disabled until the assistant responds. [Tasks Kernel]"),
                action: (title: String(localized: "Retry [Tasks Kernel]"), run: retryActivation)
            )
            .padding(Theme.Space.xl)
        }
        .themedGroupedPage()
        .detailTitle(String(localized: "Tasks [Tasks Kernel]"))
        .navigationBarTitleDisplayMode(.inline)
        .accessibilityIdentifier("tasksKernel.core.capabilityUnknown")
    }

    private func retryActivation() {
        guard let snapshot = scopeSnapshot else {
            visitToken &+= 1
            return
        }
        Task {
            await session.activate(
                scopeKey: snapshot.scopeKey,
                helloFeatures: snapshot.helloFeatures,
                managerDisplayNames: snapshot.managerNames,
                fallbackManagerID: snapshot.fallbackManagerID
            )
        }
    }

    private var detailReadiness: TasksKernelRouting.DetailRoute? {
        guard session.state == .active, session.discoveryLoaded else { return nil }
        return TasksKernelRouting.detailRoute(
            for: requested, manager: session.resolvedManager,
            hasCoreStore: session.coreStore != nil, hasPersonalStore: session.personalStore != nil
        )
    }

    /// A to-do a link, the widget or Overview asked for (`TodosSurfaceRequest.detail`): pushed on its side from the
    /// workspace itself (its destinations are there), once the side can show it — Tasks once the place knows its
    /// assistant, Personal To-dos once its module is up. Taken only once pushed.
    private func pushRequestedDetail() {
        guard let route = detailReadiness else { return }
        switch route {
        case .core(let task): pushedCoreTask = task
        case .personal(let todo): pushedPersonalTodo = todo
        }
        requested.detail = nil
    }

    private func openDelegatedCoreTask(_ address: TaskAddress) {
        pushedCoreTask = CoreTaskDetailRoute(address: address)
    }

    private func configureLiveSession() {
        session.configure(.init(
            makeTransport: { _ in
                guard let api = AppModel.shared.api else { return nil }
                return TasksKernelTransportAdapter.make(api: api)
            },
            toast: { AppModel.shared.toast = $0 }
        ))
    }

    #if DEBUG
    private func applyDebugLaunchTarget() {
        let defaults = UserDefaults.standard
        if defaults.bool(forKey: "openPersonalTodos") {
            requested.surface = .personal
            requested.allowsPersonalSetup = defaults.bool(forKey: "openPersonalTodosSetup")
        }
        if let raw = defaults.string(forKey: "openCoreTask"), !raw.isEmpty {
            let parts = raw.split(separator: ":", maxSplits: 1).map(String.init)
            if parts.count == 2 {
                pushedCoreTask = CoreTaskDetailRoute(address: TaskAddress(manager: TaskManagerID(parts[0]), id: TaskID(parts[1])))
            } else if let manager = session.resolvedManager {
                pushedCoreTask = CoreTaskDetailRoute(address: TaskAddress(manager: manager, id: TaskID(raw)))
            }
        }
    }
    #endif
}

/// Narrow value snapshot of host connection, manager scope, hello features, and settings revision.
private nonisolated struct HostScopeSnapshot: Equatable, Sendable {
    let scopeKey: TasksKernelScopeKey
    let helloFeatures: Set<String>
    let managerNames: [TaskManagerID: String]
    let fallbackManagerID: TaskManagerID?
    let todosSplit: Bool
    let hasPersonalTodos: Bool
    let settingsRevision: Int
    let rosterSignature: String

    var reloadToken: String {
        "\(scopeKey.group)|\(scopeKey.hubURL)|\(scopeKey.tokenFingerprint)|\(scopeKey.scope)|\(helloFeatures.sorted().joined(separator: ","))|\(settingsRevision)|\(rosterSignature)|\(todosSplit)|\(hasPersonalTodos)"
    }
}

/// Dedicated zero-layout reader so `TasksKernelPlaceView` does not directly observe unrelated `AppModel` properties (P5).
private struct TasksKernelScopeWatcher: View {
    @Environment(AppModel.self) private var app
    let onChange: (HostScopeSnapshot?) -> Void

    private var snapshot: HostScopeSnapshot? {
        guard let hub = app.hub else { return nil }
        let roster = app.managerRoster
        let scope: TaskScope
        if let roster, roster.isMulti {
            scope = .manager(TaskManagerID(roster.owner(app.assistantManagerID)))
        } else if let current = app.currentAssistant?.id, !current.isEmpty {
            scope = .manager(TaskManagerID(current))
        } else {
            scope = .all
        }

        var names: [TaskManagerID: String] = [:]
        var signatureParts: [String] = []
        if let roster {
            for m in roster.installed {
                names[TaskManagerID(m.id)] = m.name
                signatureParts.append("\(m.id):\(m.online ? 1 : 0):\(m.isDefault ? 1 : 0)")
            }
        }
        let fallbackManager = (app.currentAssistant?.id ?? roster?.defaultID).map { TaskManagerID($0) }
        let features = app.hubFeatures
        return HostScopeSnapshot(
            scopeKey: TasksKernelScopeKey(group: hub.group, config: hub.config, scope: scope),
            helloFeatures: features,
            managerNames: names,
            fallbackManagerID: fallbackManager,
            todosSplit: TodosSplit.isOn(in: app),
            hasPersonalTodos: TodosSplit.hasPersonalTodos(in: app),
            settingsRevision: app.assistantSettingsRevision,
            rosterSignature: signatureParts.joined(separator: ";")
        )
    }

    var body: some View {
        Color.clear
            .onChange(of: snapshot, initial: true) { _, next in
                onChange(next)
            }
    }
}
#endif
