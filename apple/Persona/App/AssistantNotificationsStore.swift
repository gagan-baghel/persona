#if os(iOS)
import Foundation
import Observation
import PersonaWire

/// In-app assistant notifications backed by `GET /api/v1/assistant/notifications`, live `assistant_notifications`
/// and `push_grading` WebSocket invalidations, and (when Low-Distraction Mode is enabled) today's hub-intercepted pushes
/// from `GET /api/v1/push/intercepts`.
///
/// Pre-computes the History list's lines on every change (P4) and retains existing entries during reloads so the list
/// never flickers empty.
@MainActor @Observable final class AssistantNotificationsStore {
    static let shared = AssistantNotificationsStore(deps: .live)

    enum LoadState: Equatable { case idle, loading, ready, unsupported, failed }

    private(set) var group: String?
    private(set) var state = LoadState.idle
    /// The hub's push grading switch as last read. The hub turns it on unless the owner saved off (#22449), so before it
    /// answers (and after a read without an answer) this is on, never a made-up off; 404 / 405 (a hub without it) is off.
    private(set) var lowDistractionEnabled = true
    private(set) var entries: [AssistantNotificationEntry] = []
    /// The History list's lines (#23228): `entries`, with a scheduled task's successes in a row on one day folded into
    /// one. History shows no handled state and counts nothing: a count of what needs you comes from the hub.
    private(set) var items: [InboxHistoryItem] = []
    /// `items` of the kind picked, by day, newest first, under the day's heading ("Today", "Dec 4"). Grouped again when
    /// the day turns (`regroup`).
    private(set) var days: [InboxHistoryDay] = []
    /// The kind of line History shows (its "All ⌄" menu); every kind until one is picked.
    private(set) var kind = InboxHistoryKind.all
    private(set) var isRefreshing = false
    private(set) var errorMessage: String?

    @ObservationIgnored private let deps: AssistantDeps
    @ObservationIgnored private let knownTodoIDs: @MainActor () -> Set<String>
    /// The to-dos, for the decisions already made (#23025); watched once History has loaded.
    @ObservationIgnored private let currentTodos: @MainActor () -> [TodoItem]
    @ObservationIgnored private let now: () -> Date
    @ObservationIgnored private let calendar: Calendar
    @ObservationIgnored private var records: [AssistantNotification] = []
    @ObservationIgnored private var intercepts: [PushIntercept] = []
    /// The cards that ended (`GET /api/v1/interactions/history`, #23025), as last read.
    @ObservationIgnored private var answered: [InteractionRecord] = []
    /// The cards still waiting (the page tells: `setPending`): Needs you's, never listed here.
    @ObservationIgnored private var pending: Set<String> = []
    @ObservationIgnored private var watchingTodos = false
    @ObservationIgnored private var manager: String?
    @ObservationIgnored private var defaultManager: String?
    @ObservationIgnored private var defaultMachineID: String?
    @ObservationIgnored private var authority: APIClient?
    @ObservationIgnored private(set) var scope = 0
    @ObservationIgnored private var readID = 0
    @ObservationIgnored private var inFlight = false
    @ObservationIgnored private var pendingReload = false

    init(deps: AssistantDeps,
         knownTodoIDs: @escaping @MainActor () -> Set<String> = { Set(TasksStore.shared.todos.keys) },
         todos: @escaping @MainActor () -> [TodoItem] = { Array(TasksStore.shared.todos.values) },
         now: @escaping () -> Date = { AppClock.now },
         calendar: Calendar = .autoupdatingCurrent) {
        self.deps = deps
        self.knownTodoIDs = knownTodoIDs
        self.currentTodos = todos
        self.now = now
        self.calendar = calendar
    }

    @discardableResult
    func configure(group: String?, manager: String? = nil, defaultManager: String? = nil,
                   defaultMachineID: String? = nil, reset: Bool = false) -> Bool {
        let clientManager = Self.clientManager(manager: manager, defaultManager: defaultManager)
        let next = currentClient(manager: clientManager)
        let resolvedDefault = !reset
            && group == self.group
            && self.manager == nil
            && manager != nil
            && manager == defaultManager
        let sameAuthority = next?.sameSettingsScope(as: authority) ?? (authority == nil)
        let changed = reset || group != self.group || (!resolvedDefault && manager != self.manager) || !sameAuthority
        let machineChanged = defaultMachineID != self.defaultMachineID
        self.defaultMachineID = defaultMachineID
        self.group = group
        self.manager = manager
        self.defaultManager = defaultManager
        authority = next
        if changed {
            scope += 1
            readID += 1
            inFlight = false
            pendingReload = false
            records = []
            intercepts = []
            answered = []
            lowDistractionEnabled = true // another hub's switch: its default until it answers
            errorMessage = nil
            isRefreshing = false
            applyRecords()
            state = .idle
        } else if machineChanged, (!records.isEmpty || !intercepts.isEmpty) {
            applyRecords()
        }
        return changed
    }

    /// Refreshes when `assistant_notifications` arrives for the shown manager (or the default manager when omitted).
    func invalidate(manager: String?) {
        guard concerns(eventManager: manager) else { return }
        Task { await invalidateAndWait(manager: manager) }
    }

    func invalidateAndWait(manager: String?) async {
        guard concerns(eventManager: manager) else { return }
        if inFlight {
            pendingReload = true
            return
        }
        await load()
    }

    /// Reacts to `push_grading` WebSocket events and Settings › Notifications › Low-Distraction Mode toggles. Nil (an
    /// event without the switch) changes nothing here and reads the hub's switch again.
    func handlePushGradingChanged(enabled: Bool?) {
        Task { await handlePushGradingChangedAndWait(enabled: enabled) }
    }

    func handlePushGradingChangedAndWait(enabled: Bool?) async {
        if let enabled, lowDistractionEnabled != enabled {
            lowDistractionEnabled = enabled
            if !enabled {
                intercepts = []
                applyRecords()
            }
        }
        if inFlight {
            pendingReload = true
            return
        }
        await load()
    }

    /// Re-resolves typed to-do destinations once `TasksStore` finishes loading to-dos.
    func refreshDestinations() {
        guard lowDistractionEnabled, !intercepts.isEmpty else { return }
        applyRecords()
    }

    /// Keeps hub-only intercepted pushes (e.g. finished agents) fresh while Low-Distraction Mode is on and the
    /// assistant tab is visible, matching the previous `PushInterceptsModel` cadence without polling when off.
    func pollWhileLowDistraction() async {
        while !Task.isCancelled && lowDistractionEnabled {
            try? await Task.sleep(for: .seconds(30))
            guard !Task.isCancelled, lowDistractionEnabled else { break }
            await load()
        }
    }

    func refresh() {
        Task { await load() }
    }

    /// The cards still waiting, from the page (`AppModel.aggregatePendingInteractions`): left out of History. A card
    /// that stopped waiting is read again, so it comes in as answered.
    func setPending(_ ids: Set<String>) {
        guard ids != pending else { return }
        let ended = !pending.subtracting(ids).isEmpty
        pending = ids
        applyRecords()
        if ended { Task { await invalidateAndWait(manager: manager ?? defaultManager) } }
    }

    /// The cards answered as many as the web reads (`InboxHistory.tsx`).
    private static let answeredLimit = 100

    /// Decisions come and go with the to-dos: once History has loaded, a change to them rebuilds the lines.
    private func watchTodos() {
        guard !watchingTodos else { return }
        watchingTodos = true
        withObservationTracking {
            _ = currentTodos()
        } onChange: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.watchingTodos = false
                self.applyRecords()
                self.watchTodos()
            }
        }
    }

    func load(limit: Int = 150) async {
        guard let api = scopedClient else { return }
        readID += 1
        let ticket = readID
        let owner = scope
        inFlight = true
        isRefreshing = true
        if entries.isEmpty && state == .idle { state = .loading }
        defer {
            if owner == scope, ticket == readID {
                inFlight = false
                isRefreshing = false
                if pendingReload {
                    pendingReload = false
                    Task { await self.load(limit: limit) }
                }
            }
        }

        async let notificationsResult: Result<AssistantNotificationsResponse, Error> = {
            do { return .success(try await api.assistantNotifications(limit: limit)) } catch { return .failure(error) }
        }()
        async let lnModeResult: Result<LnModeResponse, Error> = {
            do { return .success(try await api.pushLnMode()) } catch { return .failure(error) }
        }()
        async let historyResult: Result<[InteractionRecord], Error> = {
            do { return .success(try await api.interactionHistory(limit: Self.answeredLimit)) } catch { return .failure(error) }
        }()

        let (notifRes, modeRes, historyRes) = await (notificationsResult, lnModeResult, historyResult)
        guard current(owner, api), ticket == readID else { return }
        watchTodos()
        switch historyRes {
        case .success(let rows): answered = rows
        case .failure(let error):
            // A hub without the history keeps none; a failed read keeps what was read before.
            if isUnsupportedHub(error) { answered = [] }
        }

        var nextLnEnabled = lowDistractionEnabled
        switch modeRes {
        case .success(let mode):
            nextLnEnabled = mode.enabled
        case .failure(let error):
            if error is CancellationError { return }
            if isUnsupportedHub(error) { nextLnEnabled = false }
        }

        var nextIntercepts: [PushIntercept] = nextLnEnabled ? intercepts : []
        if nextLnEnabled {
            do {
                let response = try await api.pushIntercepts()
                guard current(owner, api), ticket == readID else { return }
                nextIntercepts = response.intercepts
            } catch is CancellationError {
                return
            } catch {
                guard current(owner, api), ticket == readID else { return }
                if isUnsupportedHub(error) {
                    nextLnEnabled = false
                    nextIntercepts = []
                }
                // Transient intercept read failure retains previous intercepts so the unread count does not flicker.
            }
        }

        lowDistractionEnabled = nextLnEnabled
        intercepts = nextIntercepts

        switch notifRes {
        case .success(let response):
            records = response.notifications
            applyRecords()
            errorMessage = nil
            state = .ready
        case .failure(let error):
            if error is CancellationError { return }
            if isUnsupportedHub(error) {
                records = []
                applyRecords()
                errorMessage = nil
                state = nextLnEnabled ? .ready : .unsupported
            } else {
                applyRecords()
                errorMessage = error.localizedDescription
                if state != .ready { state = .failed }
            }
        }
    }

    private func concerns(eventManager: String?) -> Bool {
        let shown = manager ?? defaultManager
        let target = eventManager ?? defaultManager
        return shown == target
    }

    private static func clientManager(manager: String?, defaultManager: String?) -> String? {
        guard let manager, !manager.isEmpty else { return nil }
        return manager == defaultManager ? nil : manager
    }

    private var scopedClient: APIClient? {
        let target = Self.clientManager(manager: manager, defaultManager: defaultManager)
        guard let current = currentClient(manager: target), current.sameSettingsScope(as: authority) else { return nil }
        return current
    }

    private func currentClient(manager: String?) -> APIClient? {
        guard let api = deps.api() else { return nil }
        return manager.map { api.manager($0) } ?? api
    }

    private func current(_ owner: Int, _ client: APIClient) -> Bool {
        let target = Self.clientManager(manager: manager, defaultManager: defaultManager)
        return owner == scope && client.sameSettingsScope(as: currentClient(manager: target))
    }

    private func isUnsupportedHub(_ error: Error) -> Bool {
        guard let apiError = error as? APIError else { return false }
        return apiError.status == 404 || apiError.status == 405
    }

    private func applyRecords() {
        let built = AssistantNotificationsLogic.merge(
            notifications: records,
            intercepts: intercepts,
            includeIntercepts: lowDistractionEnabled,
            now: now(),
            calendar: calendar,
            defaultMachineID: defaultMachineID,
            knownTodoIDs: knownTodoIDs(),
            shownManager: manager,
            defaultManager: defaultManager
        )
        let answers = InboxHistoryAnswered.answers(answered, pending: pending)
        let decisions = InboxHistoryAnswered.decisions(currentTodos())
        let lines = InboxHistoryRows.items(built, answers: answers, decisions: decisions, calendar: calendar)
        if entries != built { entries = built }
        if items != lines {
            items = lines
            regroup()
        }
    }

    /// Groups the lines by day again: after they change, and when the day turns (midnight, a new time zone), so
    /// yesterday's lines leave Today.
    func regroup() {
        let shown = kind == .all ? items : items.filter(kind.shows)
        let grouped = InboxHistoryRows.days(shown, now: now(), calendar: calendar)
        if days != grouped { days = grouped }
    }

    /// Shows only lines of `kind` (every line for `.all`).
    func show(_ kind: InboxHistoryKind) {
        guard kind != self.kind else { return }
        self.kind = kind
        regroup()
    }
}

extension AppModel {
    func refreshAssistantNotifications(reset: Bool = false, force: Bool = true) {
        let store = AssistantNotificationsStore.shared
        guard let hub, !hub.isDemo else {
            store.configure(group: nil, reset: true)
            return
        }
        let roster = rosterAsked ? managerRoster : nil
        let ownerManager = roster?.owner(assistantManagerID) ?? assistantManagerID
        let machineID = assistantMachineID(nil)
        let changed = store.configure(
            group: hub.group,
            manager: ownerManager,
            defaultManager: roster?.defaultID,
            defaultMachineID: machineID.isEmpty ? nil : machineID,
            reset: reset
        )
        if changed || force { store.refresh() }
    }
}
#endif
