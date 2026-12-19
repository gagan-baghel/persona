import SwiftUI
import PersonaWire

/// Compact inline badge beside an assistant chat's title button (standalone `ChatView`).
/// Narrow reader (P5); zero presence when empty or unavailable.
struct ConversationTopicsInlineBadge: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey

    private var cell: ConversationTopicsCell { ConversationTopicsStore.shared.cell(for: key) }

    var body: some View {
        let badge = cell.badge
        Group {
            if badge.shown {
                if badge.needsAction > 0 {
                    CountBadge(
                        count: badge.needsAction,
                        look: .needs,
                        label: String(localized: "\(badge.needsAction) needs action [Conversation Topics]")
                    )
                    .accessibilityIdentifier("overview.topics.inline-badge")
                } else if badge.total > 0 {
                    Circle()
                        .fill(StatusPalette.unread.dot)
                        .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                        .accessibilityIdentifier("overview.topics.inline-dot")
                }
            }
        }
        .task(id: "\(key.path)|\(model.features(key.group).contains(ConversationTopicsWire.feature))") {
            await ConversationTopicsStore.shared.load(
                key: key,
                features: model.features(key.group),
                api: model.api(key.group),
                silent: true
            )
        }
    }
}

/// Top "What we talked about" (Conversation Topics) section inside `SessionOverviewSheet`.
/// Empty state has zero presence; unavailable/unknown states stay honest and never show "0 needs action".
struct ConversationTopicsSection: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    var onCloseOverview: () -> Void

    @State private var showAddSheet = false
    @State private var resolvingTopic: ConversationTopic?
    @State private var deletingTopic: ConversationTopic?
    @State private var openTodoID: String?

    private var cell: ConversationTopicsCell { ConversationTopicsStore.shared.cell(for: key) }

    var body: some View {
        Group {
            switch cell.state {
            case .idle, .loading, .empty, .hidden:
                EmptyView()
            case .unavailable(let label):
                unavailableSection(message: label ?? String(localized: "Conversation review is unavailable [Conversation Topics]"))
            case .unknown(let message):
                unknownSection(message: message ?? String(localized: "Review status is unknown [Conversation Topics]"))
            case .ready(let board, let labels, let refreshing, let mutating, let actionError):
                readySection(board: board, labels: labels, refreshing: refreshing, mutating: mutating, actionError: actionError)
            }
        }
        .task(id: "\(key.path)|\(model.features(key.group).contains(ConversationTopicsWire.feature))") {
            await ConversationTopicsStore.shared.load(
                key: key,
                features: model.features(key.group),
                api: model.api(key.group)
            )
        }
        .sheet(isPresented: $showAddSheet) {
            AddConversationTopicSheet { title, resolved, resolution in
                Task {
                    await ConversationTopicsStore.shared.addTopic(
                        key: key,
                        title: title,
                        resolved: resolved,
                        resolution: resolution,
                        features: model.features(key.group),
                        api: model.api(key.group)
                    )
                }
            }
        }
        .sheet(item: $resolvingTopic) { topic in
            ResolveConversationTopicSheet(topic: topic) { resolution in
                Task {
                    await ConversationTopicsStore.shared.resolveTopic(
                        key: key,
                        topic: topic,
                        resolution: resolution,
                        features: model.features(key.group),
                        api: model.api(key.group)
                    )
                }
            }
        }
        .sheet(item: Binding(
            get: { openTodoID.map(TodoSheetTarget.init) },
            set: { openTodoID = $0?.id }
        )) { target in
            NavigationStack {
                TodoDetailView(todoID: target.id).sheetDone { openTodoID = nil }
            }
            #if os(iOS)
            .presentationSizing(.page)
            #endif
        }
        .accessibleConfirmationDialog(
            String(localized: "Delete topic? [Conversation Topics]"),
            isPresented: Binding(get: { deletingTopic != nil }, set: { if !$0 { deletingTopic = nil } }),
            titleVisibility: .visible,
            hasCancel: true
        ) {
            Button(String(localized: "Delete [Conversation Topics]"), role: .destructive) {
                if let topic = deletingTopic {
                    deletingTopic = nil
                    Task {
                        await ConversationTopicsStore.shared.deleteTopic(
                            key: key,
                            topic: topic,
                            features: model.features(key.group),
                            api: model.api(key.group)
                        )
                    }
                }
            }
            Button(String(localized: "Cancel"), role: .cancel) { deletingTopic = nil }
        } message: {
            Text("This topic will be removed from the review and will not be added back automatically. [Conversation Topics]")
        }
    }

    private func unavailableSection(message: String) -> some View {
        Section {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.info)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.secondary)
                Text(message)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
            .accessibilityIdentifier("overview.topics.unavailable")
        } header: {
            sectionHeader(showControls: false, refreshing: false, mutating: false)
        }
        .id(SessionOverviewSection.topics)
    }

    private func unknownSection(message: String) -> some View {
        Section {
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.error)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(Theme.cautionText)
                Text(message)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                Spacer(minLength: Theme.Space.xs)
                Button(String(localized: "Retry [Conversation Topics]")) {
                    Task {
                        await ConversationTopicsStore.shared.load(
                            key: key,
                            features: model.features(key.group),
                            api: model.api(key.group)
                        )
                    }
                }
                .font(Theme.Font.captionStrong)
                .lineLimit(1)
            }
            .accessibilityIdentifier("overview.topics.unknown")
        } header: {
            sectionHeader(showControls: false, refreshing: false, mutating: false)
        }
        .id(SessionOverviewSection.topics)
    }

    @ViewBuilder
    private func readySection(
        board: ConversationTopicBoard,
        labels: ConversationTopicLabels,
        refreshing: Bool,
        mutating: Bool,
        actionError: String?
    ) -> some View {
        let grouped = cell.grouped
        Section {
            if !board.goal.isEmpty || summaryText(board: board, labels: labels) != nil {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    if !board.goal.isEmpty {
                        Text(board.goal)
                            .font(Theme.Font.secondaryMedium)
                            .foregroundStyle(Color.primary)
                            .lineLimit(2)
                    }
                    if let summary = summaryText(board: board, labels: labels) {
                        Text(summary)
                            .font(Theme.Font.caption)
                            .foregroundStyle(board.counts.needsAction > 0 ? StatusPalette.needsYou.text : Color.secondary)
                            .lineLimit(1)
                            .accessibilityIdentifier("overview.topics.summary")
                    }
                }
            }

            if let freshness = freshnessInfo(board: board, labels: labels) {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(freshness.isError ? Theme.Icon.error : Theme.Icon.info)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(freshness.isError ? Theme.danger : Theme.cautionText)
                    Text(freshness.text)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                    Spacer(minLength: Theme.Space.xs)
                    if freshness.canRefresh && !refreshing {
                        Button(String(localized: "Refresh [Conversation Topics]")) {
                            triggerRefresh()
                        }
                        .font(Theme.Font.captionStrong)
                        .lineLimit(1)
                    }
                }
                .accessibilityIdentifier("overview.topics.freshness")
            }

            if let actionError, !actionError.isEmpty {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.error)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.danger)
                    Text(actionError)
                        .font(Theme.Font.caption)
                        .foregroundStyle(Theme.danger)
                    Spacer(minLength: Theme.Space.xs)
                    Button(String(localized: "Dismiss [Conversation Topics]")) {
                        ConversationTopicsStore.shared.dismissError(key: key)
                    }
                    .font(Theme.Font.captionStrong)
                    .lineLimit(1)
                }
                .accessibilityIdentifier("overview.topics.error")
            }

            topicGroupRows(
                title: labels.needsAction.isEmpty ? String(localized: "Needs action [Conversation Topics]") : labels.needsAction,
                topics: grouped.needsAction,
                labels: labels,
                mutating: mutating
            )
            topicGroupRows(
                title: labels.handedOff.isEmpty ? String(localized: "Handed off [Conversation Topics]") : labels.handedOff,
                topics: grouped.handedOff,
                labels: labels,
                mutating: mutating
            )
            topicGroupRows(
                title: labels.resolved.isEmpty ? String(localized: "Resolved [Conversation Topics]") : labels.resolved,
                topics: grouped.resolved,
                labels: labels,
                mutating: mutating
            )
            topicGroupRows(
                title: String(localized: "Other [Conversation Topics]"),
                topics: grouped.other,
                labels: labels,
                mutating: mutating
            )
        } header: {
            sectionHeader(showControls: true, refreshing: refreshing, mutating: mutating)
        }
        .id(SessionOverviewSection.topics)
    }

    @ViewBuilder
    private func topicGroupRows(
        title: String,
        topics: [ConversationTopic],
        labels: ConversationTopicLabels,
        mutating: Bool
    ) -> some View {
        if !topics.isEmpty {
            Text(verbatim: "\(title) · \(topics.count)")
                .font(Theme.Font.sectionHeader)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .listRowSeparator(.hidden)
            ForEach(topics) { topic in
                ConversationTopicRowView(
                    topic: topic,
                    labels: labels,
                    canOpenTodo: !topic.todoID.isEmpty && TodosLogic.isOnTodosHub(sessionGroup: key.group, hubGroup: model.hub?.group),
                    mutating: mutating,
                    onJumpSource: {
                        onCloseOverview()
                        model.messageJump = MessageJump(key: key, item: topic.sourceItemID)
                    },
                    onOpenTodo: { openTodoID = topic.todoID },
                    onResolve: { resolvingTopic = topic },
                    onReopen: {
                        Task {
                            await ConversationTopicsStore.shared.reopenTopic(
                                key: key,
                                topic: topic,
                                features: model.features(key.group),
                                api: model.api(key.group)
                            )
                        }
                    },
                    onDelete: { deletingTopic = topic }
                )
            }
        }
    }

    private func sectionHeader(showControls: Bool, refreshing: Bool, mutating: Bool) -> some View {
        HStack(spacing: Theme.Space.xs) {
            ThemedIcon(Theme.Icon.conversation)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
            Text("What we talked about [Conversation Topics]")
                .font(Theme.Font.sectionHeader)
                .lineLimit(1)
            Spacer(minLength: Theme.Space.xs)
            if showControls {
                if refreshing {
                    ProgressView().controlSize(.mini)
                } else {
                    Button {
                        Haptics.tap()
                        triggerRefresh()
                    } label: {
                        ThemedIcon(Theme.Icon.retry)
                            .font(Theme.Font.captionStrong)
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.plain)
                    .disabled(mutating)
                    .accessibilityLabel(String(localized: "Refresh review [Conversation Topics]"))
                    .accessibilityIdentifier("overview.topics.refresh")
                }
                Button {
                    Haptics.tap()
                    showAddSheet = true
                } label: {
                    ThemedIcon(Theme.Icon.add)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .disabled(mutating)
                .accessibilityLabel(String(localized: "Add missed topic [Conversation Topics]"))
                .accessibilityIdentifier("overview.topics.add")
            }
        }
        .accessibilityIdentifier("overview.topics.header")
    }

    private func triggerRefresh() {
        Task {
            await ConversationTopicsStore.shared.refresh(
                key: key,
                features: model.features(key.group),
                api: model.api(key.group)
            )
        }
    }

    /// Long-lived conversations (main chat & persistent directions) never show closing/wrap-up/archive copy.
    private func summaryText(board: ConversationTopicBoard, labels: ConversationTopicLabels) -> String? {
        var parts: [String] = []
        if board.counts.needsAction > 0 {
            parts.append(String(localized: "\(board.counts.needsAction) needs action [Conversation Topics]"))
        }
        if board.counts.handedOff > 0 {
            parts.append(String(localized: "\(board.counts.handedOff) handed off [Conversation Topics]"))
        }
        if board.counts.resolved > 0 {
            parts.append(String(localized: "\(board.counts.resolved) resolved [Conversation Topics]"))
        }
        if !parts.isEmpty { return parts.joined(separator: " · ") }
        if !board.persistent && board.freshness == .fresh {
            return labels.fresh.isEmpty ? String(localized: "Recorded topics are up to date [Conversation Topics]") : labels.fresh
        }
        return nil
    }

    private func freshnessInfo(
        board: ConversationTopicBoard,
        labels: ConversationTopicLabels
    ) -> (text: String, isError: Bool, canRefresh: Bool)? {
        switch board.freshness {
        case .stale:
            return (labels.stale.isEmpty ? String(localized: "New content is waiting to be organized [Conversation Topics]") : labels.stale, false, true)
        case .incomplete:
            return (labels.incomplete.isEmpty ? String(localized: "This review is incomplete [Conversation Topics]") : labels.incomplete, false, true)
        case .error:
            return (labels.error.isEmpty ? String(localized: "The last organization attempt failed [Conversation Topics]") : labels.error, true, true)
        case .unavailable:
            return (labels.unavailable.isEmpty ? String(localized: "Conversation review is unavailable [Conversation Topics]") : labels.unavailable, false, false)
        case .unknown where !board.topics.isEmpty || !board.goal.isEmpty:
            return (labels.unknown.isEmpty ? String(localized: "Review status is unknown [Conversation Topics]") : labels.unknown, false, true)
        default:
            return nil
        }
    }
}

private struct TodoSheetTarget: Identifiable {
    let id: String
}

func conversationTopicIsPendingDelivery(_ topic: ConversationTopic) -> Bool {
    topic.status == .needsAction && (
        !topic.targetConversationID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
            !topic.todoID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    )
}

private struct ConversationTopicRowView: View {
    let topic: ConversationTopic
    let labels: ConversationTopicLabels
    let canOpenTodo: Bool
    let mutating: Bool
    var onJumpSource: () -> Void
    var onOpenTodo: () -> Void
    var onResolve: () -> Void
    var onReopen: () -> Void
    var onDelete: () -> Void

    private var canJumpSource: Bool {
        topic.sourceState == .available && !topic.sourceItemID.isEmpty
    }

    private var pendingDelivery: Bool {
        conversationTopicIsPendingDelivery(topic)
    }

    private var statusDotState: AgentState {
        switch topic.status {
        case .needsAction: .needsYou
        case .handedOff: .working
        case .resolved: .idle
        case .unknown: .unknown
        }
    }

    private var todoBadge: (text: String, look: Chip.Look, openable: Bool)? {
        guard !topic.todoID.isEmpty else { return nil }
        guard let projection = topic.todo else {
            return (String(localized: "To-do status unknown [Conversation Topics]"), .neutral, canOpenTodo)
        }
        switch projection.state {
        case .missing:
            return (String(localized: "To-do unavailable [Conversation Topics]"), .tone(StatusPalette.error), false)
        case .unavailable, .unknown:
            return (String(localized: "To-do status unknown [Conversation Topics]"), .neutral, canOpenTodo)
        case .available:
            guard let summary = projection.summary else {
                return (String(localized: "To-do status unknown [Conversation Topics]"), .neutral, canOpenTodo)
            }
            if summary.reason == .failedStart {
                return (String(localized: "Start failed [Conversation Topics]"), .tone(StatusPalette.error), canOpenTodo)
            }
            if summary.reason == .canceled {
                return (String(localized: "Canceled [Conversation Topics]"), .neutral, canOpenTodo)
            }
            switch summary.phase {
            case .needsYou: return (StateName.needsYou.text, .tone(StatusPalette.needsYou), canOpenTodo)
            case .working: return (StateName.taskWorking, .tone(StatusPalette.working), canOpenTodo)
            case .waiting: return (StateName.taskWaiting.text, .tone(StatusPalette.backgroundWaiting), canOpenTodo)
            case .ready: return (StateName.justFinished.text, .tone(StatusPalette.unread), canOpenTodo)
            case .done: return (StateName.done.text, .tone(StatusPalette.idle), canOpenTodo)
            case .todo: return (StateName.todoToDo, .neutral, canOpenTodo)
            case .someday: return (StateName.todoSomeday, .neutral, canOpenTodo)
            case .unknown: return (StateName.unknown.text, .neutral, canOpenTodo)
            }
        }
    }

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.s) {
            StatusDot(state: statusDotState, size: Theme.Size.dotS)
                .padding(.top, Theme.Space.xs)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Text(topic.title)
                    .font(topic.status == .needsAction ? Theme.Font.secondaryStrong : Theme.Font.secondaryMedium)
                    .foregroundStyle(topic.status == .resolved ? Color.secondary : Color.primary)
                    .lineLimit(2)
                if !topic.resolution.isEmpty {
                    Text(topic.resolution)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                if pendingDelivery || todoBadge != nil || canJumpSource || (!topic.sourceItemID.isEmpty && topic.sourceState == .missing) {
                    FlowLayoutRow(spacing: Theme.Space.xs) {
                        if pendingDelivery {
                            Chip(
                                text: labels.pendingDelivery.isEmpty
                                    ? String(localized: "Waiting for delivery [Conversation Topics]")
                                    : labels.pendingDelivery,
                                look: .tone(StatusPalette.backgroundWaiting),
                                compact: true
                            )
                        }
                        if let badge = todoBadge {
                            if badge.openable {
                                Button(action: onOpenTodo) {
                                    Chip(text: badge.text, symbol: Theme.Icon.todo, look: badge.look, compact: true)
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("overview.topics.todo.\(topic.id)")
                            } else {
                                Chip(text: badge.text, symbol: Theme.Icon.todo, look: badge.look, compact: true)
                                    .accessibilityIdentifier("overview.topics.todo.\(topic.id)")
                            }
                        }
                        if canJumpSource {
                            Button(action: onJumpSource) {
                                Chip(
                                    text: String(localized: "View message [Conversation Topics]"),
                                    symbol: Theme.Icon.conversation,
                                    look: .outline,
                                    compact: true
                                )
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("overview.topics.source.\(topic.id)")
                        } else if !topic.sourceItemID.isEmpty && topic.sourceState == .missing {
                            Chip(
                                text: String(localized: "Original message unavailable [Conversation Topics]"),
                                look: .neutral,
                                compact: true
                            )
                        }
                    }
                }
            }
            Spacer(minLength: Theme.Space.xs)
            Menu {
                if canJumpSource {
                    Button(action: onJumpSource) {
                        Label(String(localized: "View message [Conversation Topics]"), systemImage: Theme.Icon.conversation).lineLimit(1)
                    }
                }
                if let badge = todoBadge, badge.openable {
                    Button(action: onOpenTodo) {
                        Label(String(localized: "Open to-do [Conversation Topics]"), systemImage: Theme.Icon.todo).lineLimit(1)
                    }
                }
                if topic.status == .resolved {
                    Button(action: onReopen) {
                        Label(String(localized: "Reopen [Conversation Topics]"), systemImage: Theme.Icon.retry).lineLimit(1)
                    }
                } else {
                    Button(action: onResolve) {
                        Label(String(localized: "Mark Resolved [Conversation Topics]"), systemImage: Theme.Icon.done).lineLimit(1)
                    }
                }
                Button(role: .destructive, action: onDelete) {
                    Label(String(localized: "Delete [Conversation Topics]"), systemImage: Theme.Icon.delete).lineLimit(1)
                }
            } label: {
                ThemedIcon(Theme.Icon.more)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.secondary)
                    .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                    .contentShape(.rect)
            }
            .disabled(mutating)
            .accessibilityLabel(String(localized: "Topic actions [Conversation Topics]"))
            .accessibilityIdentifier("overview.topics.menu.\(topic.id)")
        }
        .accessibilityIdentifier("overview.topics.row.\(topic.id)")
    }
}

private struct AddConversationTopicSheet: View {
    @Environment(\.dismiss) private var dismiss
    var onSubmit: (_ title: String, _ resolved: Bool, _ resolution: String) -> Void

    @State private var title = ""
    @State private var resolved = false
    @State private var resolution = ""

    private var canSubmit: Bool {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedResolution = resolution.trimmingCharacters(in: .whitespacesAndNewlines)
        return !trimmedTitle.isEmpty && (!resolved || !trimmedResolution.isEmpty)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section(String(localized: "Topic [Conversation Topics]")) {
                    TextField(
                        String(localized: "What was discussed or still needs action? [Conversation Topics]"),
                        text: $title
                    )
                    Picker(String(localized: "Status [Conversation Topics]"), selection: $resolved) {
                        Text("Needs action [Conversation Topics]").tag(false)
                        Text("Resolved [Conversation Topics]").tag(true)
                    }
                    .pickerStyle(.segmented)
                }
                if resolved {
                    Section(String(localized: "Outcome [Conversation Topics]")) {
                        TextField(
                            String(localized: "One-line outcome (e.g. done or decided not to do) [Conversation Topics]"),
                            text: $resolution
                        )
                    }
                }
            }
            .navigationTitle(String(localized: "Add Missed Topic [Conversation Topics]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose { dismiss() }
                SheetConfirm(name: String(localized: "Add [Conversation Topics]"), disabled: !canSubmit) {
                    onSubmit(title, resolved, resolution)
                    dismiss()
                }
            }
        }
        .presentationDetents([.medium])
    }
}

private struct ResolveConversationTopicSheet: View {
    @Environment(\.dismiss) private var dismiss
    let topic: ConversationTopic
    var onConfirm: (String) -> Void

    @State private var resolution: String

    init(topic: ConversationTopic, onConfirm: @escaping (String) -> Void) {
        self.topic = topic
        self.onConfirm = onConfirm
        _resolution = State(initialValue: topic.resolution)
    }

    private var canSave: Bool {
        !resolution.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text(topic.title)
                        .font(Theme.Font.secondaryMedium)
                }
                Section(String(localized: "Outcome [Conversation Topics]")) {
                    HStack(spacing: Theme.Space.s) {
                        Button(String(localized: "Completed [Conversation Topics]")) {
                            resolution = String(localized: "Completed [Conversation Topics]")
                        }
                        .buttonStyle(.bordered)
                        .lineLimit(1)
                        Button(String(localized: "Decided not to proceed [Conversation Topics]")) {
                            resolution = String(localized: "Decided not to proceed [Conversation Topics]")
                        }
                        .buttonStyle(.bordered)
                        .lineLimit(1)
                    }
                    TextField(
                        String(localized: "One-line outcome (e.g. done or decided not to do) [Conversation Topics]"),
                        text: $resolution
                    )
                }
            }
            .navigationTitle(String(localized: "Mark Topic Resolved [Conversation Topics]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose { dismiss() }
                SheetConfirm(name: String(localized: "Save [Conversation Topics]"), disabled: !canSave) {
                    onConfirm(resolution)
                    dismiss()
                }
            }
        }
        .presentationDetents([.medium])
    }
}
