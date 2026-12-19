#if os(iOS)
import PersonaModuleAPI
import PersonaWire
import SwiftUI
import TasksKernel
import TaskWorkspace

/// Independent SwiftUI slice for Core Tasks (`CoreTasksStore`).
/// Consumes server-ordered rows, server-computed counts, cursor pagination (including `requiresRefresh`),
/// and opens details directly by `TaskAddress(manager:id:)`.
struct CoreTasksListView: View {
    let store: CoreTasksStore
    let session: TasksKernelSession
    let openDetail: (TaskAddress) -> Void
    @Binding var showCreate: Bool
    @Environment(AppModel.self) private var model
    /// The list's search (#24893): kept on this page only, never saved, gone when the page goes.
    @State private var query = ""
    @State private var searchPresented = false
    /// List vs Direction Board when the active manager announces `module.task-workspace` (#27130).
    /// Always defaults to `.list` so initial open never changes and never triggers an eager `/board` read.
    @State private var viewMode: CoreTasksViewMode = .list

    private var layout: SecondaryLayout<TaskBoardPlacement> { SecondaryLayout(model.hub) }
    private var activeQuery: String {
        if layout.shows(.find) || (layout.choice(.find) == .more && searchPresented) { return query }
        return ""
    }

    private var workspaceAvailable: Bool {
        TasksKernelRouting.showsWorkspaceBoard(
            workspaceAccess: session.workspaceAccess,
            hasWorkspaceStore: session.workspaceStore != nil
        )
    }

    private var effectiveViewMode: CoreTasksViewMode {
        TasksKernelRouting.effectiveCoreViewMode(viewMode, workspaceAvailable: workspaceAvailable)
    }

    private var showManagerBadge: Bool {
        if case .all = store.scope {
            return session.managerNames.count > 1
        }
        return false
    }

    var body: some View {
        VStack(spacing: Theme.Space.flush) {
            if workspaceAvailable {
                SegmentedChoice(
                    String(localized: "View"),
                    [
                        (value: CoreTasksViewMode.list, label: String(localized: "List")),
                        (value: CoreTasksViewMode.board, label: String(localized: "Board [Tasks Kernel]")),
                    ],
                    selection: $viewMode
                )
                .labelsHidden()
                .padding(.horizontal, Theme.Space.page)
                .padding(.top, Theme.Space.s)
                .accessibilityIdentifier("tasksKernel.core.viewMode")
            }

            if effectiveViewMode == .board, let workspaceStore = session.workspaceStore {
                TaskWorkspaceBoardView(
                    store: workspaceStore,
                    coreStore: store,
                    session: session,
                    openDetail: openDetail,
                    showCreate: $showCreate
                )
            } else {
                CoreTasksFilterStrip(store: store)
                    .padding(.horizontal, Theme.Space.page)
                    .padding(.vertical, Theme.Space.s)

                searchableContent
            }
        }
        .pageToolbar {
            if effectiveViewMode == .list, layout.choice(.find) == .more {
                ToolbarItem(placement: .primaryAction) {
                    LayoutMore {
                        Toggle(isOn: $searchPresented) {
                            Label("Find Tasks", systemImage: Theme.Icon.search)
                        }
                    }
                }
            }
        }
        .onChange(of: workspaceAvailable) { _, available in
            if !available && viewMode != .list {
                viewMode = .list
            }
        }
        // The managers search the whole list once typing pauses; "" (and a page opened again) reads it whole. A search
        // the hub refused stays on the loaded rows until the words are cleared.
        .task(id: effectiveViewMode == .list && session.coreSearches ? TodoSearch.words(activeQuery) : "") {
            guard effectiveViewMode == .list else { return }
            let words = session.coreSearches ? TodoSearch.words(activeQuery) : ""
            if words.isEmpty {
                if !store.search.isEmpty || store.searchRefused { await store.send(.setSearch("")) }
                return
            }
            guard !store.searchRefused, words != store.search else { return }
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            await store.send(.setSearch(words))
        }
        #if DEBUG
        // `-searchTasks <words>`: the list opens searched (screenshots).
        .onAppear { if let words = UserDefaults.standard.string(forKey: "searchTasks") { query = words } }
        #endif
        .sheet(isPresented: $showCreate) {
            CoreTaskComposerSheet(session: session) { createdAddress in
                openDetail(createdAddress)
            }
        }
    }

    @ViewBuilder
    private var searchableContent: some View {
        let prompt = String(localized: "Search Tasks [Tasks Kernel]")
        switch layout.choice(.find) {
        case .hidden: content
        case .more:
            // The field sits behind the toolbar command until requested.
            content
                .safeAreaInset(edge: .top, spacing: Theme.Space.flush) {
                    if searchPresented {
                        TextField(prompt, text: $query)
                            .textFieldStyle(.roundedBorder)
                            .padding(.horizontal, Theme.Space.page)
                    }
                }
        default:
            content.pageSearchable(text: $query, placement: TodoListView.searchPlacement, prompt: prompt)
        }
    }

    @ViewBuilder
    private var content: some View {
        switch store.list {
        case .idle:
            loadingView
        case .loading(let previous):
            if let previous {
                taskList(previous, error: nil, loadingMore: true)
            } else {
                loadingView
            }
        case .loaded(let list):
            taskList(list, error: nil, loadingMore: false)
        case .failed(let error, let previous):
            if let previous {
                taskList(previous, error: error, loadingMore: false)
            } else {
                errorEmptyView(error)
            }
        }
    }

    private var loadingView: some View {
        VStack(spacing: Theme.Space.m) {
            RowProgress()
            Text("Loading tasks… [Tasks Kernel]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .themedGroupedPage()
        .accessibilityIdentifier("tasksKernel.core.loading")
    }

    private func errorEmptyView(_ error: any Error) -> some View {
        ScrollView {
            VStack(spacing: Theme.Space.m) {
                EmptyStateView(
                    symbol: Theme.Icon.error,
                    title: String(localized: "Couldn't Load Tasks [Tasks Kernel]"),
                    message: TasksKernelFormat.errorMessage(error),
                    action: (title: String(localized: "Retry [Tasks Kernel]"), run: {
                        Task { await store.send(.refresh) }
                    }),
                    tint: Theme.caution
                )
            }
            .padding(Theme.Space.xl)
            .frame(maxWidth: .infinity)
        }
        .themedGroupedPage()
        .refreshable { await store.send(.refresh) }
        .accessibilityIdentifier("tasksKernel.core.error")
    }

    private func taskList(_ list: CoreTasksStore.List, error: (any Error)?, loadingMore: Bool) -> some View {
        // Searched on the managers, the rows are their answer; on an older hub, the titles of the rows loaded so far.
        let words = TodoSearch.words(activeQuery)
        let localSearch = !(session.coreSearches && !store.searchRefused) && !words.isEmpty
        let rows = localSearch ? list.rows.filter { $0.title.rawValue.localizedStandardContains(words) } : list.rows
        return List {
            if list.requiresRefresh {
                Section {
                    NoticeBanner(
                        text: String(localized: "Tasks updated while loading more pages. Refresh to see the latest order. [Tasks Kernel]"),
                        tone: .caution,
                        symbol: Theme.Icon.retry
                    ) {
                        Button(String(localized: "Refresh [Tasks Kernel]")) {
                            Haptics.tap()
                            Task { await store.send(.refresh) }
                        }
                        .accessibilityIdentifier("tasksKernel.core.requiresRefresh.action")
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("tasksKernel.core.requiresRefresh")
                }
            } else if let error {
                Section {
                    NoticeBanner(
                        text: TasksKernelFormat.errorMessage(error),
                        tone: .danger,
                        symbol: Theme.Icon.error
                    ) {
                        Button(String(localized: "Retry [Tasks Kernel]")) {
                            Haptics.tap()
                            Task {
                                if list.canLoadMore {
                                    await store.send(.loadNextPage)
                                } else {
                                    await store.send(.refresh)
                                }
                            }
                        }
                        .accessibilityIdentifier("tasksKernel.core.inlineError.retry")
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("tasksKernel.core.inlineError")
                }
            }

            if !session.coreAccess.canWrite {
                Section {
                    NoticeBanner(
                        text: String(localized: "This assistant currently provides read-only task access. [Tasks Kernel]"),
                        tone: .neutral,
                        symbol: Theme.Icon.info
                    )
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("tasksKernel.core.readOnlyBanner")
                }
            }

            if rows.isEmpty, !words.isEmpty {
                Section {
                    searchEmptyState(words: words, loaded: localSearch ? list.rows.count : nil, canLoadMore: list.canLoadMore)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, Theme.Space.xl)
                        .listRowBackground(Color.clear)
                        .accessibilityIdentifier("tasksKernel.core.searchEmpty")
                }
            } else if rows.isEmpty {
                Section {
                    EmptyStateView(
                        symbol: emptySymbol,
                        title: emptyTitle,
                        message: emptyMessage,
                        action: session.canWriteCore && store.filter != .closed
                            ? (title: String(localized: "New Task [Tasks Kernel]"), run: { showCreate = true })
                            : nil
                    )
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, Theme.Space.xl)
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("tasksKernel.core.empty")
                }
            } else {
                Section {
                    ForEach(rows, id: \.taskAddress) { row in
                        taskRow(row, placement: layout.choice(.openDetail) ?? .pinned)
                        .themedRow()
                        .accessibilityIdentifier("tasksKernel.core.row.\(row.id.rawValue)")
                    }
                } footer: {
                    if localSearch {
                        // This hub cannot search its managers: say what was searched (Load More below reads on).
                        Text("Only the titles of tasks loaded so far were searched (\(list.rows.count)). [Tasks Kernel]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .accessibilityIdentifier("tasksKernel.core.searchLoadedOnly")
                    }
                }

                if list.canLoadMore || loadingMore {
                    Section {
                        paginationFooter(canLoadMore: list.canLoadMore, loadingMore: loadingMore)
                            .listRowBackground(Color.clear)
                    }
                }
            }
        }
        .themedPage()
        .contentMargins(.top, Theme.Space.xs, for: .scrollContent)
        .refreshable { await store.send(.refresh) }
        .accessibilityIdentifier("tasksKernel.core.list")
    }

    @ViewBuilder
    private func taskRow(_ row: TaskSummary, placement: UIPlacementVisibility) -> some View {
        let label = CoreTaskRow(row: row, managerLabel: showManagerBadge ? session.displayName(for: row.manager) : nil,
                                showsDisclosure: placement == .pinned)
        let open = { Haptics.tap(); openDetail(row.taskAddress) }
        if placement == .more {
            HStack {
                Button(action: open) { label }.buttonStyle(.plain)
                LayoutMore {
                    Button(action: open) { Label("Open Task [Tasks Kernel]", systemImage: Theme.Icon.open) }
                }
                .buttonStyle(.borderless)
                .accessibilityIdentifier("tasksKernel.core.openDetail")
            }
        } else {
            Button(action: open) { label }.buttonStyle(.plain)
        }
    }

    @ViewBuilder
    private func paginationFooter(canLoadMore: Bool, loadingMore: Bool) -> some View {
        HStack {
            Spacer()
            if loadingMore {
                HStack(spacing: Theme.Space.s) {
                    RowProgress()
                    Text("Loading more… [Tasks Kernel]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            } else if canLoadMore {
                Button {
                    Task { await store.send(.loadNextPage) }
                } label: {
                    Label(String(localized: "Load More [Tasks Kernel]"), systemImage: Theme.Icon.down)
                        .font(Theme.Font.secondaryStrong)
                        .lineLimit(1)
                }
                .accessibilityIdentifier("tasksKernel.core.loadMore")
                .onAppear {
                    Task { await store.send(.loadNextPage) }
                }
            }
            Spacer()
        }
        .padding(.vertical, Theme.Space.s)
    }

    private func loadMore() {
        Task { await store.send(.loadNextPage) }
    }

    /// Nothing found: what was searched, then Clear Search; on an older hub, only the rows loaded so far (`loaded`),
    /// with Load More while there are more.
    private func searchEmptyState(words: String, loaded: Int?, canLoadMore: Bool) -> some View {
        let clear = (title: String(localized: "Clear Search"), run: { query = "" })
        let filter = TasksKernelFormat.filterTitle(store.filter)
        if let loaded {
            return EmptyStateView(
                symbol: Theme.Icon.search,
                title: String(localized: "No Results for “\(words)”"),
                message: String(localized: "Only the titles of tasks loaded so far in \(filter) were searched (\(loaded)). [Tasks Kernel]"),
                action: canLoadMore ? (title: String(localized: "Load More [Tasks Kernel]"), run: loadMore) : clear,
                secondaryAction: canLoadMore ? clear : nil
            )
        }
        return EmptyStateView(
            symbol: Theme.Icon.search,
            title: String(localized: "No Results for “\(words)”"),
            message: String(localized: "Searched the titles and notes of every task in \(filter). [Tasks Kernel]"),
            action: clear
        )
    }

    private var emptySymbol: String {
        switch store.filter {
        case .needsYou: Theme.Icon.success
        case .closed: Theme.Icon.todo
        case .active, .all: Theme.Icon.taskPlan
        }
    }

    private var emptyTitle: String {
        switch store.filter {
        case .needsYou: String(localized: "Nothing Needs You [Tasks Kernel]")
        case .closed: String(localized: "No Closed Tasks [Tasks Kernel]")
        case .active: String(localized: "No Active Tasks [Tasks Kernel]")
        case .all: String(localized: "No Tasks Yet [Tasks Kernel]")
        }
    }

    private var emptyMessage: String {
        switch store.filter {
        case .needsYou: String(localized: "Tasks waiting for your decision or review appear here. [Tasks Kernel]")
        case .closed: String(localized: "Completed and cancelled tasks appear here. [Tasks Kernel]")
        case .active, .all: String(localized: "Create a task or delegate a personal to-do to start tracking work with your assistant. [Tasks Kernel]")
        }
    }
}

/// Isolated filter strip reading only `CoreTasksStore.filter` and server `counts` (P5).
private struct CoreTasksFilterStrip: View {
    let store: CoreTasksStore

    private static let order: [CoreTaskFilter] = [.active, .needsYou, .closed, .all]

    private var items: [CapsuleFilterItemData] {
        let counts = store.list.value?.counts
        return Self.order.map { filter in
            let count: Int? = counts.map { c in
                switch filter {
                case .active: c.open
                case .needsYou: c.needsYou
                case .closed: c.closed
                case .all: c.open + c.closed
                }
            }
            let tone: StatusTone? = filter == .needsYou ? StatusPalette.needsYou : nil
            let look: CountBadge.Look? = filter == .needsYou ? .needs : nil
            return CapsuleFilterItemData(
                id: filter.filterID,
                title: TasksKernelFormat.filterTitle(filter),
                count: count,
                tone: tone,
                symbol: nil,
                countLook: look
            )
        }
    }

    var body: some View {
        CapsuleFilterBar(
            items: items,
            selection: store.filter.filterID,
            choose: { chosen in
                guard let next = Self.order.first(where: { $0.filterID == chosen }) else { return }
                Haptics.tap()
                TasksKernelFormat.rememberTaskFilter(next)
                Task { await store.send(.setFilter(next)) }
            },
            scrollID: "tasksKernel.core.filters",
            itemIDPrefix: "tasksKernel.core.filter.",
            revealsSelection: true,
            showsTrailing: false
        ) {
            EmptyView()
        }
    }
}

private extension CoreTaskFilter {
    var filterID: String {
        switch self {
        case .all: "all"
        case .active: "active"
        case .needsYou: "needs_you"
        case .closed: "closed"
        }
    }
}

/// Cheap, `Equatable` row for Core Tasks (P4, P6).
private struct CoreTaskRow: View, Equatable {
    let row: TaskSummary
    let managerLabel: String?
    let showsDisclosure: Bool

    var body: some View {
        let tone = TasksKernelFormat.phaseTone(row.phase)
        let waitText = TasksKernelFormat.waitSummary(row.wait)
        let updatedText = TasksKernelFormat.shortTimestamp(row.updatedAt)

        HStack(alignment: .top, spacing: Theme.Space.m) {
            ThemedIcon(TasksKernelFormat.phaseSymbol(row.phase))
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(tone.dot)
                .padding(.top, Theme.Space.xxs)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(row.title.rawValue)
                    .font(row.phase == .needsYou ? Theme.Font.bodyStrong : Theme.Font.body)
                    .foregroundStyle(TasksKernelFormat.isTerminal(row.phase) ? .secondary : .primary)
                    .lineLimit(2)

                if let waitText {
                    Text(waitText)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }

                HStack(spacing: Theme.Space.sm) {
                    Chip(
                        text: TasksKernelFormat.statusTitle(row),
                        look: .tone(tone),
                        compact: true
                    )
                    if let managerLabel, !managerLabel.isEmpty {
                        Chip(text: managerLabel, symbol: Theme.Icon.person, look: .neutral, compact: true)
                    }
                    Spacer(minLength: Theme.Space.xs)
                    if !updatedText.isEmpty {
                        Text(updatedText)
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }

            if showsDisclosure {
                ThemedIcon(Theme.Icon.disclosure)
                    .font(Theme.Font.label)
                    .foregroundStyle(.tertiary)
                    .padding(.top, Theme.Space.xs)
                    .accessibilityHidden(true)
            }
        }
        .padding(.vertical, Theme.Space.xs)
        .contentShape(.rect)
    }
}

/// Create Core Task sheet. Preserves the user's draft on failure and reuses one `operationID` across retries.
struct CoreTaskComposerSheet: View {
    let session: TasksKernelSession
    let onCreated: (TaskAddress) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var title = ""
    @State private var notes = ""
    @State private var operationID = ""
    @State private var submitting = false
    @State private var errorMessage: String? = nil

    private var trimmedTitle: String {
        title.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        NavigationStack {
            Form {
                if let errorMessage {
                    Section {
                        NoticeBanner(text: errorMessage, tone: .danger, symbol: Theme.Icon.error)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                            .accessibilityIdentifier("tasksKernel.core.create.error")
                    }
                }

                Section(String(localized: "Task [Tasks Kernel]")) {
                    TextField(String(localized: "Title [Tasks Kernel]"), text: $title)
                        .font(Theme.Font.body)
                        .accessibilityIdentifier("tasksKernel.core.create.title")
                    TextField(String(localized: "Notes (optional) [Tasks Kernel]"), text: $notes, axis: .vertical)
                        .font(Theme.Font.body)
                        .lineLimit(3...8)
                        .accessibilityIdentifier("tasksKernel.core.create.notes")
                }
            }
            .themedPage()
            .navigationTitle(String(localized: "New Task [Tasks Kernel]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(disabled: submitting) { dismiss() }
                ToolbarItem(placement: .confirmationAction) {
                    if submitting {
                        RowProgress()
                    } else {
                        Button(String(localized: "Create [Tasks Kernel]")) {
                            Task { await submit() }
                        }
                        .disabled(trimmedTitle.isEmpty)
                        .accessibilityIdentifier("tasksKernel.core.create.submit")
                    }
                }
            }
        }
    }

    private func submit() async {
        guard !trimmedTitle.isEmpty, !submitting else { return }
        if operationID.isEmpty { operationID = UUID().uuidString }
        submitting = true
        errorMessage = nil
        do {
            let created = try await session.createCoreTask(
                title: trimmedTitle,
                notes: notes,
                operationID: operationID
            )
            Haptics.tap()
            let address = TaskAddress(manager: created.manager, id: created.id)
            session.showToast(Toast(String(localized: "Task created [Tasks Kernel]"), style: .success))
            dismiss()
            onCreated(address)
        } catch {
            // Preserve draft and keep operationID intact for idempotent retry.
            submitting = false
            errorMessage = TasksKernelFormat.errorMessage(error)
        }
    }
}
#endif
