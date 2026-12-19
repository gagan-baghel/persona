#if os(iOS)
import Foundation
import Observation
import PersonaWire
import PersonalTodos
import TasksKernel
import TaskWorkspace

/// Page-scoped coordinator for TasksKernel (Core Tasks) and PersonalTodos.
/// Owns capability discovery, transport scoping, store lifecycle (rebuild on scope change, reset on leave),
/// and write commands. Keeps Core and Personal stores strictly isolated with zero shared item state.
///
/// P3 compliance: all stored property defaults and `init()` are trivial (no calls or side effects).
@Observable
@MainActor
final class TasksKernelSession {
    struct Deps {
        var makeTransport: (TasksKernelScopeKey) -> TaskTransport?
        var toast: (Toast) -> Void
    }

    private(set) var discovery: TasksDiscovery? = nil
    private(set) var coreAccess: TaskReadAccess = .unannounced
    private(set) var personalAccess: TaskModuleAccess = .unannounced
    private(set) var workspaceAccess: TaskModuleAccess = .unannounced
    private(set) var resolvedManager: TaskManagerID? = nil
    private(set) var activeScope: TaskScope = .all
    private(set) var managerNames: [TaskManagerID: String] = [:]
    private(set) var discoveryLoaded = false
    private(set) var state: TasksKernelState = .capabilityUnknown

    private(set) var coreStore: CoreTasksStore? = nil
    /// Whether the Tasks list is searched on the managers (#24893, `TasksDiscovery.searches`); otherwise the page searches
    /// the rows it has loaded.
    var coreSearches: Bool { discovery?.searches(activeScope) ?? false }
    private(set) var personalStore: PersonalTodosStore? = nil
    private(set) var workspaceStore: TaskWorkspaceStore? = nil
    private(set) var workspaceTaskSummaries: [TaskID: TaskSummary] = [:]

    private(set) var coreTimeline: TaskLoadState<CoreTaskTimeline> = .idle
    private(set) var personalCalendar: TaskLoadState<PersonalTodoCalendar> = .idle

    private(set) var coreWriteBusy = false
    private(set) var personalWriteBusy = false

    @ObservationIgnored private var deps: Deps? = nil
    @ObservationIgnored private var currentScopeKey: TasksKernelScopeKey? = nil
    @ObservationIgnored private var transport: TaskTransport? = nil
    @ObservationIgnored private var coreClient: CoreTasksClient? = nil
    @ObservationIgnored private var personalClient: PersonalTodosClient? = nil
    @ObservationIgnored private var activationGeneration = 0
    @ObservationIgnored private var timelineGeneration = 0
    @ObservationIgnored private var calendarGeneration = 0
    @ObservationIgnored private var workspaceHydrateGeneration = 0

    init() {}

    func configure(_ deps: Deps) {
        self.deps = deps
    }

    /// Reconciles the active Hub/credential/manager scope, runs `TasksDiscovery`, and refreshes stores.
    func activate(
        scopeKey: TasksKernelScopeKey,
        helloFeatures: Set<String>,
        managerDisplayNames: [TaskManagerID: String] = [:],
        fallbackManagerID: TaskManagerID? = nil
    ) async {
        activationGeneration &+= 1
        let generation = activationGeneration

        let scopeChanged = currentScopeKey != scopeKey
        if scopeChanged {
            await teardownStoresOnly()
            transport = nil
            coreClient = nil
            discovery = nil
            resolvedManager = nil
            currentScopeKey = scopeKey
            activeScope = scopeKey.scope
            discoveryLoaded = false
            state = .capabilityUnknown
            coreAccess = .unannounced
            personalAccess = .unannounced
            workspaceAccess = .unannounced
        }

        if managerNames != managerDisplayNames {
            managerNames = managerDisplayNames
        }

        guard let transport = ensureTransport(for: scopeKey) else {
            discovery = nil
            resolvedManager = nil
            coreAccess = .unavailable
            personalAccess = .unavailable
            workspaceAccess = .unavailable
            state = .upgradeRequired
            discoveryLoaded = true
            await teardownStoresOnly()
            return
        }

        let client = ensureCoreClient(transport: transport)

        // Read GET /api/v1/managers; older Hubs without roster fall back to hello features cleanly.
        let roster: TaskManagerRoster?
        do {
            roster = try await client.roster()
        } catch {
            if Task.isCancelled || error is CancellationError { return }
            roster = nil
        }
        guard generation == activationGeneration, currentScopeKey == scopeKey else { return }

        let announcedHello = helloFeatures.isEmpty ? nil : helloFeatures
        let nextDiscovery = TasksDiscovery(helloFeatures: announcedHello, roster: roster)
        let effectiveManager: TaskManagerID? = switch scopeKey.scope {
        case .manager(let id): id
        case .all: roster?.defaultManager ?? fallbackManagerID
        }
        let missingScopedManager: Bool = {
            guard case .manager(let id) = scopeKey.scope, let roster else { return false }
            return !roster.managers.contains(where: { $0.id == id })
        }()
        let nextCoreAccess: TaskReadAccess = missingScopedManager ? .unannounced : nextDiscovery.core(for: scopeKey.scope)
        let nextPersonalAccess: TaskModuleAccess = missingScopedManager
            ? .unannounced
            : (effectiveManager.map { nextDiscovery.personalTodos(for: $0) } ?? .unannounced)
        let nextWorkspaceAccess: TaskModuleAccess = missingScopedManager
            ? .unannounced
            : (effectiveManager.map { nextDiscovery.taskWorkspace(for: $0) } ?? .unannounced)
        let nextState = TasksKernelRouting.resolveState(
            hasTransport: true,
            core: nextCoreAccess,
            personal: nextPersonalAccess
        )

        discovery = nextDiscovery
        resolvedManager = effectiveManager
        coreAccess = nextCoreAccess
        personalAccess = nextPersonalAccess
        workspaceAccess = nextWorkspaceAccess
        state = nextState
        discoveryLoaded = true

        if nextState != .active {
            await teardownStoresOnly()
            return
        }

        // Core Tasks store lifecycle (isolated from Personal To-dos).
        if nextCoreAccess.canRead {
            if coreStore == nil || coreStore?.scope != scopeKey.scope {
                await coreStore?.send(.reset)
                coreStore = CoreTasksStore(client: client, scope: scopeKey.scope, filter: TasksKernelFormat.rememberedTaskFilter)
            }
            if scopeChanged || coreStore?.list.value == nil {
                await coreStore?.send(.refresh)
            }
        } else if coreStore != nil {
            await coreStore?.send(.reset)
            coreStore = nil
        }

        guard generation == activationGeneration, currentScopeKey == scopeKey else { return }

        // Personal To-dos store lifecycle (isolated from Core Tasks).
        if nextPersonalAccess == .available, let manager = effectiveManager {
            if personalStore == nil || personalStore?.manager != manager {
                await personalStore?.send(.reset)
                let pClient = PersonalTodosClient(transport: transport, manager: manager)
                personalClient = pClient
                personalStore = PersonalTodosStore(client: pClient)
            }
            if scopeChanged || personalStore?.list.value == nil {
                await personalStore?.send(.refresh)
            }
        } else if personalStore != nil {
            await personalStore?.send(.reset)
            personalStore = nil
            personalClient = nil
            personalCalendar = .idle
        }

        guard generation == activationGeneration, currentScopeKey == scopeKey else { return }

        // Task Workspace store lifecycle (isolated from Core Tasks and Personal To-dos).
        // Mounted without an initial /board fetch; the Board view refreshes on demand.
        if nextWorkspaceAccess == .available, let manager = effectiveManager {
            if let existing = workspaceStore, existing.manager == manager {
                await existing.send(.setDiscovery(nextDiscovery))
            } else {
                await workspaceStore?.send(.reset)
                workspaceTaskSummaries = [:]
                let wClient = TaskWorkspaceClient(transport: transport, manager: manager)
                workspaceStore = TaskWorkspaceStore(client: wClient, discovery: nextDiscovery)
            }
        } else if workspaceStore != nil {
            await workspaceStore?.send(.reset)
            workspaceStore = nil
            workspaceTaskSummaries = [:]
        }
    }

    /// Resets and releases all retained store data when leaving the page (P9, P11).
    func teardown() async {
        activationGeneration &+= 1
        await teardownStoresOnly()
        currentScopeKey = nil
        transport = nil
        coreClient = nil
        discovery = nil
        resolvedManager = nil
        coreAccess = .unannounced
        personalAccess = .unannounced
        workspaceAccess = .unannounced
        state = .capabilityUnknown
        discoveryLoaded = false
    }

    private func teardownStoresOnly() async {
        timelineGeneration &+= 1
        calendarGeneration &+= 1
        workspaceHydrateGeneration &+= 1
        await coreStore?.send(.reset)
        await personalStore?.send(.reset)
        await workspaceStore?.send(.reset)
        coreStore = nil
        personalStore = nil
        personalClient = nil
        workspaceStore = nil
        workspaceTaskSummaries = [:]
        coreTimeline = .idle
        personalCalendar = .idle
    }

    private func ensureTransport(for scopeKey: TasksKernelScopeKey) -> TaskTransport? {
        if let transport, currentScopeKey == scopeKey { return transport }
        let created = deps?.makeTransport(scopeKey)
        self.transport = created
        return created
    }

    private func ensureCoreClient(transport: TaskTransport) -> CoreTasksClient {
        if let coreClient { return coreClient }
        let created = CoreTasksClient(transport: transport)
        self.coreClient = created
        return created
    }

    // MARK: - Core Tasks Commands & Cold Reads

    var canWriteCore: Bool {
        discoveryLoaded && state == .active && coreAccess.canWrite && resolvedManager != nil
    }

    func canWriteCoreTask(at address: TaskAddress) -> Bool {
        guard discoveryLoaded, state == .active, let discovery else { return false }
        return discovery.core(for: .manager(address.manager)).canWrite
    }

    func canWriteWorkspace(for manager: TaskManagerID) -> Bool {
        guard discoveryLoaded, state == .active, workspaceAccess == .available, let discovery else { return false }
        return discovery.core(for: .manager(manager)).canWrite
    }

    /// Hydrates open Core `TaskSummary` rows for tasks referenced by the Task Workspace board when the active
    /// `CoreTasksStore` window does not already include them (for example when the list is filtered to Closed).
    func hydrateWorkspaceTasksIfNeeded(for board: TodoBoardProjection, manager: TaskManagerID) async {
        guard let client = coreClient else { return }
        let openIDs = TaskWorkspaceBoardProjection.openTaskIDs(in: board)
        guard !openIDs.isEmpty else { return }

        var known = Set(workspaceTaskSummaries.keys)
        if let rows = coreStore?.list.value?.rows {
            for row in rows where row.manager == manager {
                known.insert(row.id)
            }
        }
        guard !openIDs.isSubset(of: known) else { return }

        workspaceHydrateGeneration &+= 1
        let gen = workspaceHydrateGeneration
        do {
            let read = try await client.list(scope: .manager(manager), filter: .active, limit: 200)
            guard gen == workspaceHydrateGeneration, workspaceStore?.manager == manager else { return }
            if case .updated(let page, _) = read {
                var merged = workspaceTaskSummaries
                for task in page.tasks where task.manager == manager {
                    merged[task.id] = task
                }
                workspaceTaskSummaries = merged
            }
        } catch {
            // Board cards remain navigable and degrade cleanly if hydration is cancelled or unavailable.
        }
    }

    private func refreshWorkspaceIfLoaded() async {
        guard let store = workspaceStore, store.board.value != nil else { return }
        await store.send(.refresh)
    }

    func displayName(for manager: TaskManagerID) -> String {
        managerNames[manager] ?? manager.rawValue
    }

    func openCoreDetail(_ address: TaskAddress) async {
        guard let store = coreStore else { return }
        await store.send(.openDetail(address))
    }

    func closeCoreDetail() async {
        timelineGeneration &+= 1
        coreTimeline = .idle
        await coreStore?.send(.closeDetail)
    }

    func loadCoreTimeline(for address: TaskAddress) async {
        guard let client = coreClient else { return }
        timelineGeneration &+= 1
        let gen = timelineGeneration
        let previous = coreTimeline.value?.id == address.id && coreTimeline.value?.manager == address.manager
            ? coreTimeline.value : nil
        coreTimeline = .loading(previous: previous)
        do {
            let timeline = try await client.timeline(address)
            guard gen == timelineGeneration else { return }
            coreTimeline = .loaded(timeline)
        } catch {
            guard gen == timelineGeneration else { return }
            if Task.isCancelled || error is CancellationError {
                coreTimeline = previous.map(TaskLoadState.loaded) ?? .idle
            } else {
                coreTimeline = .failed(error, previous: previous)
            }
        }
    }

    func captureManagerRevision(for manager: TaskManagerID) async throws -> TaskRevision {
        guard let client = coreClient else { throw TaskRequestError.revisionUnavailable }
        switch try await client.revision(scope: .manager(manager)) {
        case .updated(let revision, _):
            return revision
        case .notModified(let validators):
            guard let revision = validators.revision else { throw TaskRequestError.revisionUnavailable }
            return revision
        }
    }

    /// Creates a Core Task with a caller-owned `operationID` (reused across retries to guarantee idempotency).
    /// Throws on failure so the composer preserves the user's draft.
    func createCoreTask(title: String, notes: String?, operationID: String) async throws -> CoreTaskWritten {
        guard canWriteCore, let client = coreClient, let manager = resolvedManager else {
            throw TaskRequestError.invalidRevisionScope
        }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        let trimmedNotes = notes?.trimmingCharacters(in: .whitespacesAndNewlines)
        let input = CoreTaskCreate(
            title: title.trimmingCharacters(in: .whitespacesAndNewlines),
            notes: trimmedNotes?.isEmpty == false ? trimmedNotes : nil
        )
        let written = try await client.create(input, for: manager, operationID: operationID)
        await coreStore?.send(.refresh)
        await refreshWorkspaceIfLoaded()
        return written
    }

    /// Edits a Core Task against its owning manager's captured revision snapshot.
    /// Throws on conflict/error so the editor preserves the user's draft.
    func editCoreTask(
        _ input: CoreTaskEdit,
        at address: TaskAddress,
        expectedRevision: TaskRevision
    ) async throws -> CoreTaskWritten {
        guard canWriteCoreTask(at: address) else { throw TaskRequestError.invalidRevisionScope }
        guard let client = coreClient else { throw TaskRequestError.revisionUnavailable }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        let written = try await client.edit(input, at: address, expected: expectedRevision)
        await coreStore?.send(.openDetail(address))
        await coreStore?.send(.refresh)
        await refreshWorkspaceIfLoaded()
        return written
    }

    func markCoreTaskSeen(_ seen: Bool, at address: TaskAddress) async throws -> CoreTaskWritten {
        guard canWriteCoreTask(at: address), let client = coreClient else { throw TaskRequestError.invalidRevisionScope }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        let written = try await client.markSeen(seen, at: address)
        await coreStore?.send(.openDetail(address))
        await coreStore?.send(.refresh)
        return written
    }

    func setCoreTaskQuiet(_ quiet: Bool, at address: TaskAddress) async throws -> CoreTaskWritten {
        guard canWriteCoreTask(at: address), let client = coreClient else { throw TaskRequestError.invalidRevisionScope }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        let written = try await client.setQuiet(quiet, at: address)
        await coreStore?.send(.openDetail(address))
        await coreStore?.send(.refresh)
        return written
    }

    func deleteCoreTask(_ address: TaskAddress, expectedRevision: TaskRevision) async throws {
        guard canWriteCoreTask(at: address) else { throw TaskRequestError.invalidRevisionScope }
        guard let client = coreClient else { throw TaskRequestError.revisionUnavailable }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        try await client.delete(address, expected: expectedRevision)
        await closeCoreDetail()
        await coreStore?.send(.refresh)
        await refreshWorkspaceIfLoaded()
    }

    /// Makes the task at `address` wait for `input` (#26743), then reads its page and the list again (both say what
    /// blocks it). Throws so Add Blocker keeps what the owner typed.
    func addCoreTaskBlocker(_ input: CoreTaskGateInput, to address: TaskAddress) async throws {
        guard canWriteCoreTask(at: address), let client = coreClient else { throw TaskRequestError.invalidRevisionScope }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        _ = try await client.addGate(input, to: address)
        await coreStore?.send(.openDetail(address))
        await coreStore?.send(.refresh)
    }

    /// Marks a blocker the owner waits on as done (`done`), or removes one, then reads the page and the list again.
    func finishCoreTaskBlocker(_ gateID: String, done: Bool, at address: TaskAddress) async throws {
        guard canWriteCoreTask(at: address), let client = coreClient else { throw TaskRequestError.invalidRevisionScope }
        coreWriteBusy = true
        defer { coreWriteBusy = false }
        try await client.finishGate(gateID, done: done, at: address)
        await coreStore?.send(.openDetail(address))
        await coreStore?.send(.refresh)
    }

    /// The open tasks Add Blocker offers on `manager` (#26743): with no words, the newest ones (`more`: the hub has more
    /// than one read holds); with words, the hub's own search, where the manager searches (nil otherwise: the picker
    /// keeps filtering what it has).
    func blockerCandidates(on manager: TaskManagerID, search: String = "") async throws -> (tasks: [TaskSummary], more: Bool)? {
        guard let client = coreClient else { throw TaskRequestError.invalidResponse }
        let words = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let scope = TaskScope.manager(manager)
        if !words.isEmpty, discovery?.searches(scope) != true { return nil }
        let read = try await client.list(scope: scope, filter: .active, limit: words.isEmpty ? 200 : 20, search: words)
        guard case .updated(let page, _) = read else { return nil }
        return (page.tasks, page.nextCursor != nil)
    }

    /// The Personal To-dos module's switch on the assistant this place shows, for its page while the module is not up
    /// (#24893, `PersonalTodosStartingView`); nil before discovery picked an assistant.
    func personalModuleSwitch() -> PersonalTodosModuleSwitch? {
        guard let transport, let manager = resolvedManager else { return nil }
        return PersonalTodosModuleSwitch(transport: transport, manager: manager)
    }

    // MARK: - Personal To-dos Commands, Calendar & Delegation

    func loadPersonalCalendar(from: String, to: String, showDone: Bool) async {
        guard let client = personalClient else { return }
        calendarGeneration &+= 1
        let gen = calendarGeneration
        let previous = personalCalendar.value
        personalCalendar = .loading(previous: previous)
        do {
            let calendar = try await client.calendar(from: from, to: to, showDone: showDone)
            guard gen == calendarGeneration else { return }
            personalCalendar = .loaded(calendar)
        } catch {
            guard gen == calendarGeneration else { return }
            if Task.isCancelled || error is CancellationError {
                personalCalendar = previous.map(TaskLoadState.loaded) ?? .idle
            } else {
                personalCalendar = .failed(error, previous: previous)
            }
        }
    }

    func createPersonalTodo(_ input: PersonalTodoCreate) async throws -> PersonalTodoItem {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let created = try await client.create(input)
        await personalStore?.send(.refresh)
        return created
    }

    func editPersonalTodo(_ id: PersonalTodoID, _ input: PersonalTodoEdit) async throws -> PersonalTodoItem {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let saved = try await client.edit(id, input)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.openDetail(id))
        }
        await personalStore?.send(.refresh)
        return saved
    }

    func togglePersonalTodoDone(_ item: PersonalTodoItem) async throws -> PersonalTodoItem {
        try await editPersonalTodo(item.id, PersonalTodoEdit(done: item.doneAt == nil))
    }

    func setPersonalTodoSomeday(_ id: PersonalTodoID, someday: Bool, until: String? = nil) async throws -> PersonalTodoItem {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let saved = someday ? try await client.markSomeday(id, until: until) : try await client.clearSomeday(id)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.openDetail(id))
        }
        await personalStore?.send(.refresh)
        return saved
    }

    func restorePersonalTodo(_ id: PersonalTodoID) async throws -> PersonalTodoItem {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let saved = try await client.restore(id)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.openDetail(id))
        }
        await personalStore?.send(.refresh)
        return saved
    }

    func deletePersonalTodo(_ id: PersonalTodoID) async throws {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        try await client.delete(id)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.closeDetail)
        }
        await personalStore?.send(.refresh)
    }

    /// Delegates a Personal To-do to the Assistant, returning the explicit Core `TaskAddress(manager:id:)`.
    /// Refreshes both isolated stores and opens the new Core Task detail.
    func delegatePersonalTodo(_ id: PersonalTodoID) async throws -> TaskAddress {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let address = try await client.delegate(id)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.openDetail(id))
        }
        await personalStore?.send(.refresh)
        await coreStore?.send(.refresh)
        return address
    }

    func sendPersonalTodoToMain(_ id: PersonalTodoID, text: String, clientID: String) async throws -> PersonalTodoHandoffResult {
        guard let client = personalClient else { throw TaskRequestError.invalidResponse }
        personalWriteBusy = true
        defer { personalWriteBusy = false }
        let result = try await client.sendToMain(id, text: text, clientID: clientID)
        if personalStore?.selectedItem == id {
            await personalStore?.send(.openDetail(id))
        }
        await personalStore?.send(.refresh)
        return result
    }

    func showToast(_ toast: Toast) {
        deps?.toast(toast)
    }
}
#endif
