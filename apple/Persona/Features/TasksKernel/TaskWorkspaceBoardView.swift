#if os(iOS)
import PersonaModuleAPI
import PersonaWire
import SwiftUI
import TasksKernel
import TaskWorkspace

/// Grouping mode for the iOS Task Workspace board (#27130, Refs #19908).
nonisolated enum TaskWorkspaceBoardGrouping: String, CaseIterable, Hashable, Sendable {
    case direction
    case status

    var title: String {
        switch self {
        case .direction: String(localized: "By Direction [Tasks Kernel]")
        case .status: String(localized: "By Status [Tasks Kernel]")
        }
    }

    var symbol: String {
        switch self {
        case .direction: Theme.Icon.directions
        case .status: Theme.Icon.byState
        }
    }
}

/// Destination choice shown in the Move to Direction sheet.
nonisolated struct TaskWorkspaceBoardDestination: Hashable, Identifiable, Sendable {
    let id: ConversationID
    let title: String
    let isUnassigned: Bool
}

/// Pure, `Equatable` card view-model derived from `TodoBoardProjection` + Core `TaskSummary` (P4, P6).
nonisolated struct TaskWorkspaceBoardCardModel: Hashable, Identifiable, Sendable {
    let id: TaskID
    let manager: TaskManagerID
    let title: String
    let phase: CoreTaskPhase?
    let sectionKey: TodoBoardSectionKey
    let statusTitle: String
    let statusSymbol: String
    let waitSummary: String?
    let parentTitle: String?
    let childProgressText: String?
    let hasChildren: Bool
    let hasPendingDecision: Bool
    let updatedText: String
    let managerLabel: String?
    let directionID: ConversationID
    let directionLabel: String
    let isUnassignedDirection: Bool
    let isOptimisticMove: Bool
    let isMoving: Bool

    var address: TaskAddress { TaskAddress(manager: manager, id: id) }

    var isNeedsYou: Bool {
        phase == .needsYou || sectionKey == .needsYou
    }

    var statusTone: StatusTone {
        if let phase { return TasksKernelFormat.phaseTone(phase) }
        return TasksKernelFormat.boardSectionTone(sectionKey)
    }
}

/// Pure, `Equatable` board column derived from the server projection and active overrides.
nonisolated struct TaskWorkspaceBoardColumnModel: Hashable, Identifiable, Sendable {
    let id: String
    let directionID: ConversationID?
    let sectionKey: TodoBoardSectionKey?
    let title: String
    let symbol: String
    let isUnassigned: Bool
    let openCount: Int
    let needsYouCount: Int
    let inProgressCount: Int
    let cards: [TaskWorkspaceBoardCardModel]
}

/// Pure, deterministic projection helpers for `TaskWorkspaceBoardView` (P4: no sorting/grouping logic in view bodies).
nonisolated enum TaskWorkspaceBoardProjection {
    static let allDirectionsFilterID = "__all_directions__"
    static let unassignedDirectionFilterID = "__no_direction__"

    /// Every open task ID referenced by `board` (excluding `.done` and `.cancelled` status groups).
    static func openTaskIDs(in board: TodoBoardProjection) -> Set<TaskID> {
        let closedIDs = closedTaskIDs(in: board)
        var open: Set<TaskID> = []
        for group in board.directionGroups {
            for todoID in group.todoIds {
                let taskID = TaskID(todoID.rawValue)
                if !closedIDs.contains(taskID) {
                    open.insert(taskID)
                }
            }
        }
        for group in board.statusGroups where !TasksKernelFormat.isClosedBoardSection(group.key) {
            for entry in group.entries {
                let taskID = TaskID(entry.todoId.rawValue)
                if !closedIDs.contains(taskID) {
                    open.insert(taskID)
                }
            }
        }
        return open
    }

    /// Available move destinations in server direction order, always ending with "No Direction" so a task can be cleared.
    static func destinations(for board: TodoBoardProjection) -> [TaskWorkspaceBoardDestination] {
        var seen: Set<ConversationID> = []
        var items: [TaskWorkspaceBoardDestination] = []
        for group in board.directionGroups {
            guard !group.directionId.rawValue.isEmpty, seen.insert(group.directionId).inserted else { continue }
            items.append(TaskWorkspaceBoardDestination(
                id: group.directionId,
                title: directionDisplayTitle(id: group.directionId, label: group.label),
                isUnassigned: false
            ))
        }
        items.append(TaskWorkspaceBoardDestination(
            id: ConversationID(""),
            title: unassignedTitle,
            isUnassigned: true
        ))
        return items
    }

    /// Builds direction filter strip items from the projected direction columns.
    @MainActor static func directionFilterItems(from columns: [TaskWorkspaceBoardColumnModel]) -> [CapsuleFilterItemData] {
        let totalOpen = columns.reduce(0) { $0 + $1.openCount }
        var items: [CapsuleFilterItemData] = [
            CapsuleFilterItemData(
                id: allDirectionsFilterID,
                title: String(localized: "All Directions [Tasks Kernel]"),
                count: totalOpen,
                tone: nil,
                symbol: nil,
                countLook: nil
            )
        ]
        for column in columns {
            let filterID = filterID(for: column.directionID ?? ConversationID(""))
            items.append(CapsuleFilterItemData(
                id: filterID,
                title: column.title,
                count: column.openCount,
                tone: column.needsYouCount > 0 ? StatusPalette.needsYou : nil,
                symbol: nil,
                countLook: column.needsYouCount > 0 ? .needs : nil
            ))
        }
        return items
    }

    static func filterID(for directionID: ConversationID?) -> String {
        guard let directionID else { return allDirectionsFilterID }
        return directionID.rawValue.isEmpty ? unassignedDirectionFilterID : directionID.rawValue
    }

    static func directionID(from filterID: String) -> ConversationID? {
        if filterID == allDirectionsFilterID { return nil }
        if filterID == unassignedDirectionFilterID { return ConversationID("") }
        return ConversationID(filterID)
    }

    /// Projects open tasks into server-ordered direction columns, applying any optimistic/confirmed direction overrides.
    static func buildDirectionColumns(
        board: TodoBoardProjection,
        manager: TaskManagerID,
        taskLookup: [TaskID: TaskSummary],
        managerLabel: String?,
        directionOverride: (TaskID) -> ConversationID?,
        isReorganizing: Bool,
        selectedDirection: ConversationID? = nil
    ) -> [TaskWorkspaceBoardColumnModel] {
        let index = makeIndex(board: board)
        var labelByDirection: [ConversationID: String] = [:]
        var orderedDirections: [ConversationID] = []
        var seenDirections: Set<ConversationID> = []

        for group in board.directionGroups {
            if seenDirections.insert(group.directionId).inserted {
                orderedDirections.append(group.directionId)
                labelByDirection[group.directionId] = directionDisplayTitle(id: group.directionId, label: group.label)
            }
        }

        var cardsByDirection: [ConversationID: [TaskWorkspaceBoardCardModel]] = [:]
        var placedTasks: Set<TaskID> = []

        func place(taskID: TaskID, serverDirection: ConversationID) {
            guard placedTasks.insert(taskID).inserted else { return }
            guard !isClosed(taskID: taskID, index: index, taskLookup: taskLookup) else { return }

            let overrideDir = directionOverride(taskID)
            let effectiveDirection = overrideDir ?? serverDirection
            let isOptimistic = overrideDir != nil && overrideDir != serverDirection
            let isMoving = isReorganizing && overrideDir != nil

            let resolvedDirectionLabel = labelByDirection[effectiveDirection]
                ?? directionDisplayTitle(id: effectiveDirection, label: nil)
            if seenDirections.insert(effectiveDirection).inserted {
                orderedDirections.append(effectiveDirection)
                labelByDirection[effectiveDirection] = resolvedDirectionLabel
            }

            let card = makeCard(
                taskID: taskID,
                manager: manager,
                index: index,
                taskLookup: taskLookup,
                managerLabel: managerLabel,
                directionID: effectiveDirection,
                directionLabel: resolvedDirectionLabel,
                isOptimisticMove: isOptimistic,
                isMoving: isMoving
            )
            cardsByDirection[effectiveDirection, default: []].append(card)
        }

        for group in board.directionGroups {
            for todoID in group.todoIds {
                place(taskID: TaskID(todoID.rawValue), serverDirection: group.directionId)
            }
        }
        // Surface any open task present in status_groups that was omitted from direction_groups under No Direction.
        for group in board.statusGroups where !TasksKernelFormat.isClosedBoardSection(group.key) {
            for entry in group.entries {
                place(taskID: TaskID(entry.todoId.rawValue), serverDirection: ConversationID(""))
            }
        }

        var columns: [TaskWorkspaceBoardColumnModel] = []
        for dirID in orderedDirections {
            if let selectedDirection, selectedDirection != dirID { continue }
            let cards = cardsByDirection[dirID] ?? []
            if cards.isEmpty && selectedDirection != dirID { continue }

            let title = labelByDirection[dirID] ?? directionDisplayTitle(id: dirID, label: nil)
            let isUnassigned = dirID.rawValue.isEmpty
            let needsYou = cards.reduce(0) { $0 + ($1.isNeedsYou ? 1 : 0) }
            let inProgress = cards.reduce(0) { $0 + ($1.phase == .working || $1.sectionKey == .inProgress ? 1 : 0) }

            columns.append(TaskWorkspaceBoardColumnModel(
                id: "direction:\(filterID(for: dirID))",
                directionID: dirID,
                sectionKey: nil,
                title: title,
                symbol: isUnassigned ? Theme.Icon.folder : Theme.Icon.directions,
                isUnassigned: isUnassigned,
                openCount: cards.count,
                needsYouCount: needsYou,
                inProgressCount: inProgress,
                cards: cards
            ))
        }
        return columns
    }

    /// Projects open tasks into server-ordered status columns while preserving active direction overrides and filtering.
    static func buildStatusColumns(
        board: TodoBoardProjection,
        from directionColumns: [TaskWorkspaceBoardColumnModel],
        selectedDirection: ConversationID? = nil
    ) -> [TaskWorkspaceBoardColumnModel] {
        let filteredColumns = selectedDirection == nil
            ? directionColumns
            : directionColumns.filter { $0.directionID == selectedDirection }
        let cardsInScope = filteredColumns.flatMap(\.cards)
        let cardByID = Dictionary(
            cardsInScope.map { ($0.id, $0) },
            uniquingKeysWith: { first, _ in first }
        )

        var columns: [TaskWorkspaceBoardColumnModel] = []
        var placed: Set<TaskID> = []
        for group in board.statusGroups where !TasksKernelFormat.isClosedBoardSection(group.key) {
            var cards: [TaskWorkspaceBoardCardModel] = []
            for entry in group.entries {
                let id = TaskID(entry.todoId.rawValue)
                guard let card = cardByID[id], placed.insert(id).inserted else { continue }
                cards.append(card)
            }
            guard !cards.isEmpty else { continue }
            let needsYou = cards.reduce(0) { $0 + ($1.isNeedsYou ? 1 : 0) }
            let inProgress = cards.reduce(0) { $0 + ($1.phase == .working || $1.sectionKey == .inProgress ? 1 : 0) }
            columns.append(TaskWorkspaceBoardColumnModel(
                id: "status:\(group.key.rawValue)",
                directionID: nil,
                sectionKey: group.key,
                title: TasksKernelFormat.boardSectionTitle(group.key),
                symbol: TasksKernelFormat.boardSectionSymbol(group.key),
                isUnassigned: false,
                openCount: cards.count,
                needsYouCount: needsYou,
                inProgressCount: inProgress,
                cards: cards
            ))
        }

        // Preserve any open cards that were not placed into status_groups.
        let remaining = cardsInScope.filter { !placed.contains($0.id) }
        if !remaining.isEmpty {
            let needsYou = remaining.reduce(0) { $0 + ($1.isNeedsYou ? 1 : 0) }
            let inProgress = remaining.reduce(0) { $0 + ($1.phase == .working || $1.sectionKey == .inProgress ? 1 : 0) }
            columns.append(TaskWorkspaceBoardColumnModel(
                id: "status:other",
                directionID: nil,
                sectionKey: .todo,
                title: TasksKernelFormat.boardSectionTitle(.todo),
                symbol: TasksKernelFormat.boardSectionSymbol(.todo),
                isUnassigned: false,
                openCount: remaining.count,
                needsYouCount: needsYou,
                inProgressCount: inProgress,
                cards: remaining
            ))
        }
        return columns
    }

    static var unassignedTitle: String {
        String(localized: "No Direction [Tasks Kernel]")
    }

    static func directionDisplayTitle(id: ConversationID, label: String?) -> String {
        if id.rawValue.isEmpty { return unassignedTitle }
        let trimmed = label?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? String(localized: "Direction [Tasks Kernel]") : trimmed
    }

    private struct BoardIndex {
        let closedIDs: Set<TaskID>
        let entryByID: [TaskID: (section: TodoBoardSectionKey, entry: TodoBoardEntry)]
        let pendingDecisionIDs: Set<TaskID>
    }

    private static func closedTaskIDs(in board: TodoBoardProjection) -> Set<TaskID> {
        var closed: Set<TaskID> = []
        for group in board.statusGroups where TasksKernelFormat.isClosedBoardSection(group.key) {
            for entry in group.entries {
                closed.insert(TaskID(entry.todoId.rawValue))
                for child in entry.foldedChildIds ?? [] {
                    closed.insert(TaskID(child.rawValue))
                }
            }
        }
        return closed
    }

    private static func makeIndex(board: TodoBoardProjection) -> BoardIndex {
        let closed = closedTaskIDs(in: board)
        var entryByID: [TaskID: (section: TodoBoardSectionKey, entry: TodoBoardEntry)] = [:]
        for group in board.statusGroups {
            for entry in group.entries {
                let id = TaskID(entry.todoId.rawValue)
                if entryByID[id] == nil {
                    entryByID[id] = (group.key, entry)
                }
            }
        }
        let pending = Set((board.pendingDecisions ?? []).map { TaskID($0.todoId.rawValue) })
        return BoardIndex(closedIDs: closed, entryByID: entryByID, pendingDecisionIDs: pending)
    }

    private static func isClosed(taskID: TaskID, index: BoardIndex, taskLookup: [TaskID: TaskSummary]) -> Bool {
        if index.closedIDs.contains(taskID) { return true }
        if let summary = taskLookup[taskID], TasksKernelFormat.isTerminal(summary.phase) { return true }
        return false
    }

    private static func makeCard(
        taskID: TaskID,
        manager: TaskManagerID,
        index: BoardIndex,
        taskLookup: [TaskID: TaskSummary],
        managerLabel: String?,
        directionID: ConversationID,
        directionLabel: String,
        isOptimisticMove: Bool,
        isMoving: Bool
    ) -> TaskWorkspaceBoardCardModel {
        let summary = taskLookup[taskID]
        let indexed = index.entryByID[taskID]
        let section = indexed?.section ?? .todo
        let entry = indexed?.entry

        let rawTitle = summary?.title.rawValue.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let title = rawTitle.isEmpty ? String(localized: "Untitled Task [Tasks Kernel]") : rawTitle

        let statusTitle: String
        let statusSymbol: String
        if let summary {
            statusTitle = TasksKernelFormat.statusTitle(summary)
            statusSymbol = TasksKernelFormat.phaseSymbol(summary.phase)
        } else {
            statusTitle = TasksKernelFormat.boardSectionTitle(section)
            statusSymbol = TasksKernelFormat.boardSectionSymbol(section)
        }

        let waitSummary = summary.flatMap { TasksKernelFormat.waitSummary($0.wait) }
        let rawParent = entry?.parentTitle?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let parentTitle = rawParent.isEmpty ? nil : rawParent

        let childProgressText: String?
        let hasChildren: Bool
        if let childSummary = entry?.childSummary, childSummary.total > 0 {
            childProgressText = "\(childSummary.done)/\(childSummary.total)"
            hasChildren = true
        } else {
            childProgressText = nil
            hasChildren = (entry?.foldedCount ?? 0) > 0
                || !(entry?.foldedChildIds ?? []).isEmpty
                || !(entry?.surfacedChildIds ?? []).isEmpty
        }

        let updatedText = summary.map { TasksKernelFormat.shortTimestamp($0.updatedAt) } ?? ""
        return TaskWorkspaceBoardCardModel(
            id: taskID,
            manager: manager,
            title: title,
            phase: summary?.phase,
            sectionKey: section,
            statusTitle: statusTitle,
            statusSymbol: statusSymbol,
            waitSummary: waitSummary,
            parentTitle: parentTitle,
            childProgressText: childProgressText,
            hasChildren: hasChildren,
            hasPendingDecision: index.pendingDecisionIDs.contains(taskID),
            updatedText: updatedText,
            managerLabel: managerLabel,
            directionID: directionID,
            directionLabel: directionLabel,
            isUnassignedDirection: directionID.rawValue.isEmpty,
            isOptimisticMove: isOptimisticMove,
            isMoving: isMoving
        )
    }
}

/// Direction board UI for the optional `module.task-workspace` module (#27130, Refs #19908).
/// Mounted on demand when the user switches Core Tasks to Board mode; stays strictly scoped to the active manager.
struct TaskWorkspaceBoardView: View {
    let store: TaskWorkspaceStore
    let coreStore: CoreTasksStore
    let session: TasksKernelSession
    let openDetail: (TaskAddress) -> Void
    @Binding var showCreate: Bool
    @Environment(AppModel.self) private var model

    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @State private var grouping: TaskWorkspaceBoardGrouping = .direction
    @State private var selectedDirection: ConversationID? = nil
    @State private var movingCard: TaskWorkspaceBoardCardModel? = nil
    @State private var dismissedReorgError = false

    private var canWrite: Bool {
        session.canWriteWorkspace(for: store.manager)
    }

    private var managerLabel: String? {
        guard session.managerNames.count > 1 else { return nil }
        return session.displayName(for: store.manager)
    }

    private var taskLookup: [TaskID: TaskSummary] {
        var lookup = session.workspaceTaskSummaries
        if let rows = coreStore.list.value?.rows {
            for row in rows where row.manager == store.manager {
                lookup[row.id] = row
            }
        }
        return lookup
    }

    var body: some View {
        content
            .task(id: store.manager) {
                if case .idle = store.board {
                    await refreshBoard()
                } else if let board = store.board.value {
                    await session.hydrateWorkspaceTasksIfNeeded(for: board, manager: store.manager)
                }
            }
            .onChange(of: store.manager) { _, _ in
                selectedDirection = nil
                movingCard = nil
                dismissedReorgError = false
            }
            .sheet(item: $movingCard) { card in
                if let board = store.board.value {
                    TaskWorkspaceDirectionPickerSheet(
                        card: card,
                        destinations: TaskWorkspaceBoardProjection.destinations(for: board),
                        onSelect: { destinationID, includeChildren in
                            Task { await moveTask(card, to: destinationID, includeChildren: includeChildren) }
                        }
                    )
                }
            }
            .accessibilityIdentifier("tasksKernel.workspace.board")
    }

    @ViewBuilder
    private var content: some View {
        switch store.board {
        case .idle:
            loadingView
        case .loading(let previous):
            if let previous {
                boardContent(previous, refreshError: nil, refreshing: true)
            } else {
                loadingView
            }
        case .loaded(let board):
            boardContent(board, refreshError: nil, refreshing: false)
        case .failed(let error, let previous):
            if let previous {
                boardContent(previous, refreshError: error, refreshing: false)
            } else {
                errorEmptyView(error)
            }
        }
    }

    private var loadingView: some View {
        VStack(spacing: Theme.Space.m) {
            RowProgress()
            Text("Loading board… [Tasks Kernel]")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .themedGroupedPage()
        .accessibilityIdentifier("tasksKernel.workspace.board.loading")
    }

    private func errorEmptyView(_ error: any Error) -> some View {
        ScrollView {
            VStack(spacing: Theme.Space.m) {
                EmptyStateView(
                    symbol: Theme.Icon.error,
                    title: String(localized: "Couldn't Load Board [Tasks Kernel]"),
                    message: TasksKernelFormat.errorMessage(error),
                    action: (title: String(localized: "Retry [Tasks Kernel]"), run: {
                        Task { await refreshBoard() }
                    }),
                    tint: Theme.caution
                )
            }
            .padding(Theme.Space.xl)
            .frame(maxWidth: .infinity)
        }
        .themedGroupedPage()
        .refreshable { await refreshBoard() }
        .accessibilityIdentifier("tasksKernel.workspace.board.error")
    }

    private func boardContent(
        _ board: TodoBoardProjection,
        refreshError: (any Error)?,
        refreshing: Bool
    ) -> some View {
        let lookup = taskLookup
        let isReorganizing = store.reorganization.isLoading
        let allDirectionColumns = TaskWorkspaceBoardProjection.buildDirectionColumns(
            board: board,
            manager: store.manager,
            taskLookup: lookup,
            managerLabel: managerLabel,
            directionOverride: { store.directionOverride(for: $0) },
            isReorganizing: isReorganizing,
            selectedDirection: nil
        )
        let columns: [TaskWorkspaceBoardColumnModel] = switch grouping {
        case .direction:
            selectedDirection == nil
                ? allDirectionColumns
                : allDirectionColumns.filter { $0.directionID == selectedDirection }
        case .status:
            TaskWorkspaceBoardProjection.buildStatusColumns(
                board: board,
                from: allDirectionColumns,
                selectedDirection: selectedDirection
            )
        }
        let filterItems = TaskWorkspaceBoardProjection.directionFilterItems(from: allDirectionColumns)

        return VStack(spacing: Theme.Space.flush) {
            TaskWorkspaceBoardFilterBar(
                items: filterItems,
                selectedDirection: $selectedDirection,
                grouping: $grouping
            )
            .padding(.horizontal, Theme.Space.page)
            .padding(.vertical, Theme.Space.s)

            ScrollView {
                VStack(alignment: .leading, spacing: Theme.Space.m) {
                    if !dismissedReorgError, case .failed(let reorgError, _) = store.reorganization {
                        NoticeBanner(
                            text: TasksKernelFormat.errorMessage(reorgError),
                            tone: .danger,
                            symbol: Theme.Icon.error,
                            dismiss: { dismissedReorgError = true }
                        )
                        .accessibilityIdentifier("tasksKernel.workspace.board.reorgError")
                    }

                    if let refreshError {
                        NoticeBanner(
                            text: TasksKernelFormat.errorMessage(refreshError),
                            tone: .caution,
                            symbol: Theme.Icon.error
                        ) {
                            Button(String(localized: "Retry [Tasks Kernel]")) {
                                Haptics.tap()
                                Task { await refreshBoard() }
                            }
                            .accessibilityIdentifier("tasksKernel.workspace.board.refreshRetry")
                        }
                        .accessibilityIdentifier("tasksKernel.workspace.board.inlineError")
                    }

                    if !canWrite {
                        NoticeBanner(
                            text: String(localized: "This assistant currently provides read-only task access. [Tasks Kernel]"),
                            tone: .neutral,
                            symbol: Theme.Icon.info
                        )
                        .accessibilityIdentifier("tasksKernel.workspace.board.readOnlyBanner")
                    }

                    if refreshing {
                        HStack(spacing: Theme.Space.s) {
                            RowProgress()
                            Text("Updating board… [Tasks Kernel]")
                                .font(Theme.Font.caption)
                                .foregroundStyle(.secondary)
                        }
                        .accessibilityIdentifier("tasksKernel.workspace.board.refreshing")
                    }

                    if columns.isEmpty {
                        emptyBoardView
                    } else if horizontalSizeClass == .compact {
                        LazyVStack(alignment: .leading, spacing: Theme.Space.l) {
                            ForEach(columns) { column in
                                columnSection(column)
                            }
                        }
                    } else {
                        LazyVGrid(
                            columns: [GridItem(.adaptive(minimum: Theme.Size.cardColumn), spacing: Theme.Space.m, alignment: .top)],
                            alignment: .leading,
                            spacing: Theme.Space.m
                        ) {
                            ForEach(columns) { column in
                                columnSection(column)
                            }
                        }
                    }
                }
                .padding(.horizontal, Theme.Space.page)
                .padding(.top, Theme.Space.xs)
                .padding(.bottom, Theme.Space.xl)
            }
            .themedGroupedPage()
            .refreshable { await refreshBoard() }
        }
    }

    private var emptyBoardView: some View {
        Group {
            if selectedDirection != nil {
                EmptyStateView(
                    symbol: Theme.Icon.directions,
                    title: String(localized: "No Open Tasks in Direction [Tasks Kernel]"),
                    message: String(localized: "Switch back to all directions or move a task here. [Tasks Kernel]"),
                    action: (title: String(localized: "Show All Directions [Tasks Kernel]"), run: {
                        selectedDirection = nil
                    })
                )
            } else {
                EmptyStateView(
                    symbol: Theme.Icon.taskPlan,
                    title: String(localized: "No Open Tasks on Board [Tasks Kernel]"),
                    message: String(localized: "Create a task or move active work into directions to organize them here. [Tasks Kernel]"),
                    action: session.canWriteCore
                        ? (title: String(localized: "New Task [Tasks Kernel]"), run: { showCreate = true })
                        : nil
                )
            }
        }
        .padding(.vertical, Theme.Space.xl)
        .accessibilityIdentifier("tasksKernel.workspace.board.empty")
    }

    private func columnSection(_ column: TaskWorkspaceBoardColumnModel) -> some View {
        let placement = SecondaryLayout<TaskBoardPlacement>(model.hub).choice(.openDetail)
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            TaskWorkspaceBoardColumnHeader(column: column)

            if column.cards.isEmpty {
                Text("No open tasks [Tasks Kernel]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(Theme.Space.m)
                    .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
            } else {
                LazyVStack(alignment: .leading, spacing: Theme.Space.s) {
                    ForEach(column.cards) { card in
                        TaskWorkspaceBoardCard(
                            card: card,
                            showsDirectionChip: grouping == .status,
                            canWrite: canWrite,
                            moveBusy: store.reorganization.isLoading,
                            detailPlacement: placement,
                            onOpen: {
                                Haptics.tap()
                                openDetail(card.address)
                            },
                            onMove: {
                                Haptics.tap()
                                movingCard = card
                            }
                        )
                    }
                }
            }
        }
        .padding(Theme.Space.m)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityIdentifier("tasksKernel.workspace.board.column.\(column.id)")
    }

    private func refreshBoard() async {
        await store.send(.refresh)
        if let board = store.board.value {
            await session.hydrateWorkspaceTasksIfNeeded(for: board, manager: store.manager)
        }
    }

    private func moveTask(_ card: TaskWorkspaceBoardCardModel, to destination: ConversationID, includeChildren: Bool) async {
        guard destination != card.directionID || includeChildren else { return }
        dismissedReorgError = false
        let request = TaskWorkspaceReorganizeRequest(
            ids: [card.id],
            directionID: destination,
            includeChildren: includeChildren ? true : nil
        )
        await store.send(.reorganize(request))
        if case .loaded = store.reorganization {
            Haptics.tap()
            session.showToast(Toast(String(localized: "Task moved [Tasks Kernel]"), style: .success))
            if let board = store.board.value {
                await session.hydrateWorkspaceTasksIfNeeded(for: board, manager: store.manager)
            }
        }
    }
}

/// Direction filter strip + grouping switcher housed in one native `CapsuleFilterBar` (P5).
private struct TaskWorkspaceBoardFilterBar: View {
    let items: [CapsuleFilterItemData]
    @Binding var selectedDirection: ConversationID?
    @Binding var grouping: TaskWorkspaceBoardGrouping

    var body: some View {
        CapsuleFilterBar(
            items: items,
            selection: TaskWorkspaceBoardProjection.filterID(for: selectedDirection),
            choose: { chosen in
                Haptics.tap()
                selectedDirection = TaskWorkspaceBoardProjection.directionID(from: chosen)
            },
            scrollID: "tasksKernel.workspace.board.filters",
            itemIDPrefix: "tasksKernel.workspace.board.filter.",
            revealsSelection: true,
            showsTrailing: true
        ) {
            Menu {
                Picker(String(localized: "Group By [Tasks Kernel]"), selection: $grouping) {
                    ForEach(TaskWorkspaceBoardGrouping.allCases, id: \.self) { mode in
                        Label(mode.title, systemImage: mode.symbol).tag(mode)
                    }
                }
            } label: {
                ThemedIcon(Theme.Icon.capsuleGrouping)
                    .font(Theme.Font.secondaryMedium)
                    .foregroundStyle(grouping == .status ? Theme.accent : .secondary)
                    .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                    .contentShape(.rect)
            }
            .labelOnlyMenu()
            .accessibilityLabel(String(localized: "Group By [Tasks Kernel]"))
            .accessibilityIdentifier("tasksKernel.workspace.board.grouping")
        }
    }
}

/// Direction or status column header showing icon, title, open count, and Needs You indicator.
private struct TaskWorkspaceBoardColumnHeader: View, Equatable {
    let column: TaskWorkspaceBoardColumnModel

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            ThemedIcon(column.symbol)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(column.isUnassigned ? .secondary : Theme.accent)
                .accessibilityHidden(true)

            Text(column.title)
                .font(Theme.Font.heading)
                .foregroundStyle(.primary)
                .lineLimit(1)

            CountBadge(count: column.openCount, look: .neutral)

            Spacer(minLength: Theme.Space.xs)

            if column.needsYouCount > 0 {
                CountBadge(
                    count: column.needsYouCount,
                    look: .needs,
                    label: String(localized: "\(column.needsYouCount) need you [Tasks Kernel]")
                )
            }
        }
        .padding(.horizontal, Theme.Space.xs)
    }
}

/// Task card on the Task Workspace board with tap-to-detail, context menu, and quick move action (P6).
private struct TaskWorkspaceBoardCard: View {
    let card: TaskWorkspaceBoardCardModel
    let showsDirectionChip: Bool
    let canWrite: Bool
    let moveBusy: Bool
    let detailPlacement: UIPlacementVisibility?
    let onOpen: () -> Void
    let onMove: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.s) {
            Button(action: onOpen) {
                TaskWorkspaceBoardCardContent(card: card, showsDirectionChip: showsDirectionChip)
            }
            .buttonStyle(.plain)
            .frame(maxWidth: .infinity, alignment: .leading)

            if card.isMoving {
                RowProgress()
                    .padding(.top, Theme.Space.xxs)
            } else {
                if detailPlacement == .pinned {
                    openButton.labelStyle(.iconOnly).buttonStyle(.plain).tapTargetOutset()
                }
                if canWrite || detailPlacement == .more { actionsMenu }
            }
        }
        .card()
        .contextMenu {
            if detailPlacement == nil { openButton }
            if canWrite { moveButton }
        }
        .accessibilityIdentifier("tasksKernel.workspace.board.card.\(card.id.rawValue)")
    }

    private var openButton: some View {
        Button(action: onOpen) {
            Label("Open Task [Tasks Kernel]", systemImage: Theme.Icon.open)
        }
    }

    private var moveButton: some View {
        Button(action: onMove) {
            Label("Move to Direction… [Tasks Kernel]", systemImage: Theme.Icon.moveTo)
        }
        .disabled(moveBusy)
    }

    private var actionsMenu: some View {
        Menu {
            if detailPlacement == nil || detailPlacement == .more { openButton }
            if canWrite { moveButton }
        } label: {
            ThemedIcon(Theme.Icon.more)
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .scaledFrame(width: Theme.Size.wellXS, height: Theme.Size.wellXS)
                .contentShape(.rect)
        }
        .labelOnlyMenu()
        .tapTargetOutset(.all)
        .disabled(moveBusy)
        .accessibilityLabel(String(localized: "Task Actions [Tasks Kernel]"))
        .accessibilityIdentifier("tasksKernel.workspace.board.card.menu.\(card.id.rawValue)")
    }
}

/// Pure `Equatable` inner content of a board card so SwiftUI skips redrawing unchanged cards (P6).
private struct TaskWorkspaceBoardCardContent: View, Equatable {
    let card: TaskWorkspaceBoardCardModel
    let showsDirectionChip: Bool

    var body: some View {
        let tone = card.statusTone
        HStack(alignment: .top, spacing: Theme.Space.s) {
            ThemedIcon(card.statusSymbol)
                .font(Theme.Font.secondaryStrong)
                .foregroundStyle(tone.dot)
                .padding(.top, Theme.Space.xxs)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(card.title)
                    .font(card.isNeedsYou ? Theme.Font.bodyStrong : Theme.Font.body)
                    .foregroundStyle(.primary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)

                if let waitSummary = card.waitSummary {
                    Text(waitSummary)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                } else if let parentTitle = card.parentTitle {
                    Label(parentTitle, systemImage: Theme.Icon.followOn)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                FlowLayoutRow(spacing: Theme.Space.sm) {
                    Chip(text: card.statusTitle, look: .tone(tone), compact: true)

                    if card.isMoving {
                        Chip(text: String(localized: "Moving… [Tasks Kernel]"), look: .tint(Theme.accent), compact: true)
                    } else if card.hasPendingDecision && !card.isNeedsYou {
                        Chip(
                            text: String(localized: "Needs Decision [Tasks Kernel]"),
                            look: .tone(StatusPalette.needsYou),
                            compact: true
                        )
                    }

                    if showsDirectionChip {
                        Chip(
                            text: card.directionLabel,
                            symbol: card.isUnassignedDirection ? Theme.Icon.folder : Theme.Icon.directions,
                            look: .neutral,
                            compact: true
                        )
                    }

                    if let progress = card.childProgressText {
                        Chip(text: progress, symbol: Theme.Icon.todo, look: .neutral, compact: true)
                    }

                    if let managerLabel = card.managerLabel, !managerLabel.isEmpty {
                        Chip(text: managerLabel, symbol: Theme.Icon.person, look: .neutral, compact: true)
                    }

                    if !card.updatedText.isEmpty {
                        Text(card.updatedText)
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }
        }
        .contentShape(.rect)
    }
}

/// Native direction picker sheet for moving a task to a destination direction or clearing its direction.
private struct TaskWorkspaceDirectionPickerSheet: View {
    let card: TaskWorkspaceBoardCardModel
    let destinations: [TaskWorkspaceBoardDestination]
    let onSelect: (ConversationID, Bool) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var includeChildren = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        Text(card.title)
                            .font(Theme.Font.heading)
                            .foregroundStyle(.primary)
                            .lineLimit(2)
                        Label(
                            String(localized: "Current: \(card.directionLabel) [Tasks Kernel]"),
                            systemImage: card.isUnassignedDirection ? Theme.Icon.folder : Theme.Icon.directions
                        )
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    }
                    .padding(.vertical, Theme.Space.xs)
                    .themedRow()
                }

                if card.hasChildren {
                    Section {
                        Toggle(String(localized: "Include subtasks [Tasks Kernel]"), isOn: $includeChildren)
                            .font(Theme.Font.body)
                            .themedRow()
                            .accessibilityIdentifier("tasksKernel.workspace.move.includeChildren")
                    }
                }

                Section(String(localized: "Choose Direction [Tasks Kernel]")) {
                    ForEach(destinations) { destination in
                        let isCurrent = destination.id == card.directionID
                        Button {
                            Haptics.tap()
                            dismiss()
                            if !isCurrent || includeChildren {
                                onSelect(destination.id, includeChildren)
                            }
                        } label: {
                            HStack(spacing: Theme.Space.s) {
                                ThemedIcon(destination.isUnassigned ? Theme.Icon.folder : Theme.Icon.directions)
                                    .font(Theme.Font.secondary)
                                    .foregroundStyle(destination.isUnassigned ? .secondary : Theme.accent)
                                    .accessibilityHidden(true)
                                Text(destination.title)
                                    .font(Theme.Font.body)
                                    .foregroundStyle(.primary)
                                    .lineLimit(1)
                                Spacer()
                                if isCurrent {
                                    ThemedIcon(Theme.Icon.done)
                                        .font(Theme.Font.secondaryStrong)
                                        .foregroundStyle(Theme.accent)
                                }
                            }
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .themedRow()
                        .accessibilityIdentifier("tasksKernel.workspace.move.destination.\(TaskWorkspaceBoardProjection.filterID(for: destination.id))")
                    }
                }
            }
            .themedPage()
            .navigationTitle(String(localized: "Move to Direction [Tasks Kernel]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(disabled: false) { dismiss() }
            }
        }
        .presentationDetents([.medium, .large])
        .accessibilityIdentifier("tasksKernel.workspace.move.sheet")
    }
}
#endif
