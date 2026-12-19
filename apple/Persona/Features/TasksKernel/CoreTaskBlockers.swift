#if os(iOS)
import Foundation
import PersonaWire
import SwiftUI
import TasksKernel

// What a task waits for and what waits for it (#26743, the web's `TaskBlockers.tsx`). "Blocked by" lists the tasks,
// pull requests and other things a task waits for before it starts, each task by its title and a way to its page;
// "Blocks" lists the open tasks waiting for this one. The owner adds a blocker by picking a task by its title, pasting a
// pull request's link, or naming something else they mark done: never an id to type, and never the words gate or epoch
// (docs/design/DESIGN_SYSTEM.md 5.6).

/// The words and choices of the blocker sections, kept out of the views so they can be tested.
nonisolated enum CoreTaskBlockers {
    /// What Add Blocker waits for: another task to be done, a pull request to merge, or something the owner marks done.
    enum Kind: String, CaseIterable, Hashable, Sendable {
        case task, pullRequest, manual

        var title: String {
            switch self {
            case .task: String(localized: "Task [Task Blockers]")
            case .pullRequest: String(localized: "Pull Request [Task Blockers]")
            case .manual: String(localized: "Something Else [Task Blockers]")
            }
        }
    }

    /// How many tasks the picker lists at once; the search narrows the rest.
    static let pickerRows = 50

    /// A pull request's link as people read it: owner/repo#12 for a GitHub- or GitLab-style address, else the address.
    static func pullRequestName(_ link: String) -> String {
        let text = link.trimmingCharacters(in: .whitespacesAndNewlines)
        let range = NSRange(text.startIndex..., in: text)
        guard let match = pullRequestPath.firstMatch(in: text, range: range),
              let repo = Range(match.range(at: 1), in: text), let number = Range(match.range(at: 2), in: text) else { return text }
        return "\(text[repo])#\(text[number])"
    }

    private static let pullRequestPath = try! NSRegularExpression(
        pattern: #"^https?://[^/]+/([^/]+/[^/]+)/(?:pull|pulls|merge_requests|-/merge_requests)/(\d+)"#)

    /// A web link a pull request blocker can wait on: http or https with a host.
    static func pullRequestLink(_ text: String) -> URL? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: trimmed), let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http",
              url.host?.isEmpty == false else { return nil }
        return url
    }

    /// A blocking task's state in the words the Tasks page uses (the web's phase words): open, done or cancelled.
    static func statusTitle(_ status: CoreTaskDetail.Gate.TargetStatus?) -> String {
        switch status {
        case .done: String(localized: "Done [Tasks Kernel]")
        case .cancelled: String(localized: "Cancelled [Tasks Kernel]")
        case .open, .unknown, nil: String(localized: "Open [Task Blockers]")
        }
    }

    /// The open tasks the picker offers for `query`: the ones read once, narrowed here as the owner types (title,
    /// case and width ignored), then those the hub's search found that are not among them, without this task and the
    /// ones already blocking it.
    static func candidates(loaded: [TaskSummary], found: [TaskSummary] = [], query: String,
                           excluding: Set<TaskID>, limit: Int = pickerRows) -> [TaskSummary] {
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        var seen = excluding
        let local = loaded.filter { words.isEmpty || $0.title.rawValue.localizedStandardContains(words) }
        return (local + found).filter { seen.insert($0.id).inserted }.prefix(limit).map { $0 }
    }
}

/// "Blocked by": the blockers in force, each with what can be done with it. Drawn only while something blocks the task.
struct CoreTaskBlockedBySection: View {
    let gates: [CoreTaskDetail.Gate]
    let canWrite: Bool
    let terminal: Bool
    let busy: Bool
    var onOpenTask: (TaskID) -> Void
    var openLink: (URL) -> Void
    var markDone: (CoreTaskDetail.Gate) -> Void
    var remove: (CoreTaskDetail.Gate) -> Void
    var add: () -> Void

    var body: some View {
        Section {
            ForEach(gates) { gate in
                row(gate)
                    .themedRow()
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                        if canWrite {
                            // No `.destructive` role: that takes the row away at once, before the hub answers; red from the tint.
                            Button { remove(gate) } label: {
                                Label(String(localized: "Remove [Task Blockers]"), systemImage: Theme.Icon.unblock)
                            }
                            .tint(Theme.danger)
                            if gate.kind == .manual {
                                Button { markDone(gate) } label: {
                                    Label(String(localized: "Mark as Done [Task Blockers]"), systemImage: Theme.Icon.done)
                                }
                                .tint(Theme.positive)
                            }
                        }
                    }
                    .contextMenu { if canWrite { menu(gate) } }
                    .accessibilityActions { if canWrite { menu(gate) } }
            }
            if canWrite && !terminal {
                Button(action: add) {
                    HStack(spacing: Theme.Space.m) {
                        lead(Theme.Icon.add, tint: Theme.accent)
                        Text("Add Blocker [Task Blockers]")
                            .font(Theme.Font.body)
                            .foregroundStyle(Theme.accent)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(busy)
                .themedRow()
                .accessibilityIdentifier("tasksKernel.core.detail.blockers.add")
            }
        } header: {
            Text("Blocked By [Task Blockers]")
        }
        .accessibilityIdentifier("tasksKernel.core.detail.blockedBy")
    }

    @ViewBuilder private func menu(_ gate: CoreTaskDetail.Gate) -> some View {
        if gate.kind == .manual {
            Button { markDone(gate) } label: {
                Label(String(localized: "Mark as Done [Task Blockers]"), systemImage: Theme.Icon.done)
            }
        }
        Button(role: .destructive) { remove(gate) } label: {
            Label(String(localized: "Remove [Task Blockers]"), systemImage: Theme.Icon.unblock)
        }
    }

    @ViewBuilder private func row(_ gate: CoreTaskDetail.Gate) -> some View {
        switch gate.kind {
        case .todoDone:
            if let title = gate.targetTitle {
                Button { onOpenTask(TaskID(gate.target)) } label: {
                    HStack(spacing: Theme.Space.m) {
                        lead(Theme.Icon.todo)
                        Text(title)
                            .font(Theme.Font.body)
                            .foregroundStyle(.primary)
                            .multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        Chip(text: CoreTaskBlockers.statusTitle(gate.targetStatus),
                             look: gate.targetStatus == .done ? .tone(TasksKernelFormat.phaseTone(.done)) : .neutral, compact: true)
                        ThemedIcon(Theme.Icon.disclosure)
                            .font(Theme.Font.label)
                            .foregroundStyle(.tertiary)
                            .accessibilityHidden(true)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("tasksKernel.core.detail.blocker.task")
            } else {
                HStack(spacing: Theme.Space.m) {
                    lead(Theme.Icon.todo)
                    Text("A task that was deleted [Task Blockers]")
                        .font(Theme.Font.body)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        case .pullRequest:
            let link = CoreTaskBlockers.pullRequestLink(gate.target)
            Button { if let link { openLink(link) } } label: {
                HStack(spacing: Theme.Space.m) {
                    lead(Theme.Icon.pullRequest)
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text(CoreTaskBlockers.pullRequestName(gate.target))
                            .font(Theme.Font.body)
                            .foregroundStyle(link == nil ? AnyShapeStyle(.primary) : AnyShapeStyle(Theme.accent))
                            .lineLimit(2)
                        Text("Starts once it merges [Task Blockers]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    if link != nil {
                        ThemedIcon(Theme.Icon.open)
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .accessibilityHidden(true)
                    }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .disabled(link == nil)
            .accessibilityIdentifier("tasksKernel.core.detail.blocker.pullRequest")
        case .manual, .unknown:
            HStack(spacing: Theme.Space.m) {
                lead(Theme.Icon.waitsForYou)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(gate.target)
                        .font(Theme.Font.body)
                        .foregroundStyle(.primary)
                    if gate.kind == .manual {
                        Text("You mark it done [Task Blockers]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if canWrite && gate.kind == .manual {
                    Button { markDone(gate) } label: {
                        Text("Mark as Done [Task Blockers]").lineLimit(1).minimumScaleFactor(0.8)
                    }
                    .themedButton()
                    .controlSize(.small)
                    .disabled(busy)
                    .accessibilityIdentifier("tasksKernel.core.detail.blocker.markDone")
                }
            }
            .accessibilityElement(children: .combine)
        }
    }

    private func lead(_ icon: String, tint: Color? = nil) -> some View {
        ThemedIcon(icon)
            .font(Theme.Font.secondary)
            .foregroundStyle(tint.map { AnyShapeStyle($0) } ?? AnyShapeStyle(.secondary))
            .scaledFrame(width: Theme.Size.markL)
            .accessibilityHidden(true)
    }
}

/// "Blocks": the open tasks waiting for this one to be done, each a way to its page. Nothing when none waits.
struct CoreTaskBlocksSection: View {
    let blocks: [CoreTaskDetail.Dependent]
    var onOpenTask: (TaskID) -> Void

    var body: some View {
        Section {
            ForEach(blocks) { dependent in
                Button { onOpenTask(dependent.id) } label: {
                    HStack(spacing: Theme.Space.m) {
                        ThemedIcon(Theme.Icon.todo)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                            .scaledFrame(width: Theme.Size.markL)
                            .accessibilityHidden(true)
                        Text(dependent.title)
                            .font(Theme.Font.body)
                            .foregroundStyle(.primary)
                            .multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        ThemedIcon(Theme.Icon.disclosure)
                            .font(Theme.Font.label)
                            .foregroundStyle(.tertiary)
                            .accessibilityHidden(true)
                    }
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .themedRow()
                .accessibilityIdentifier("tasksKernel.core.detail.blocks.task")
            }
        } header: {
            Text("Blocks [Task Blockers]")
        } footer: {
            Text("These start once this task is done. [Task Blockers]")
        }
        .accessibilityIdentifier("tasksKernel.core.detail.blocks")
    }
}

/// Add Blocker: a task picked by its title (searched as the owner types), a pull request's link, or something else
/// the owner marks done. A task is added as soon as it is picked; the other two with the ✓.
struct CoreTaskAddBlockerSheet: View {
    let address: TaskAddress
    let session: TasksKernelSession
    /// This task and the tasks already blocking it: never offered.
    let excluded: Set<TaskID>

    @Environment(\.dismiss) private var dismiss
    @State private var kind: CoreTaskBlockers.Kind = .task
    @State private var query = ""
    @State private var text = ""
    /// The open tasks read once (nil while reading), and whether the hub has more than that read holds.
    @State private var loaded: [TaskSummary]? = nil
    @State private var more = false
    /// The hub's search for `foundFor`, when the read did not hold every task.
    @State private var found: [TaskSummary] = []
    @State private var foundFor = ""
    @State private var adding: String? = nil
    @State private var errorMessage: String? = nil
    /// The link or the words take the keyboard as soon as their kind is picked.
    @FocusState private var typing: Bool

    private var rows: [TaskSummary] {
        CoreTaskBlockers.candidates(loaded: loaded ?? [], found: foundFor == query.trimmed ? found : [], query: query,
                                    excluding: excluded)
    }

    private var canAdd: Bool {
        switch kind {
        case .task: false
        case .pullRequest: CoreTaskBlockers.pullRequestLink(text) != nil
        case .manual: !text.trimmed.isEmpty
        }
    }

    var body: some View {
        NavigationStack {
            Group {
                if kind == .task {
                    form.pageSearchable(text: $query, prompt: String(localized: "Search Tasks by Title [Task Blockers]"))
                } else {
                    form
                }
            }
            .themedPage()
            .navigationTitle(String(localized: "Add Blocker [Task Blockers]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(disabled: adding != nil) { dismiss() }
                if kind != .task {
                    SheetConfirm(id: "tasksKernel.core.blockers.addConfirm", name: String(localized: "Add [Task Blockers]"),
                                 disabled: !canAdd, busy: adding != nil) {
                        Task { await add(kind == .pullRequest ? .pullRequest(text) : .manual(text), key: kind.rawValue) }
                    }
                }
            }
        }
        .presentationDetents([.large])
        .interactiveDismissDisabled(adding != nil)
        .task { await loadCandidates() }
        .task(id: query.trimmed) { await search(query.trimmed) }
        .accessibilityIdentifier("tasksKernel.core.blockers.sheet")
    }

    private var form: some View {
        List {
            Section {
                SegmentedChoice(String(localized: "What It Waits For [Task Blockers]"),
                                CoreTaskBlockers.Kind.allCases.map { (value: $0, label: $0.title) }, selection: $kind)
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("tasksKernel.core.blockers.kind")
            }
            if let errorMessage {
                Section {
                    NoticeBanner(text: errorMessage, tone: .danger, symbol: Theme.Icon.error, dismiss: { self.errorMessage = nil })
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
            }
            switch kind {
            case .task: taskRows
            case .pullRequest:
                Section {
                    TextField(String(localized: "Link to the Pull Request [Task Blockers]"), text: $text)
                        .font(Theme.Font.body)
                        .keyboardType(.URL)
                        .textContentType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .focused($typing)
                        .onAppear { typing = true }
                        .onSubmit { if canAdd { Task { await add(.pullRequest(text), key: kind.rawValue) } } }
                        .themedRow()
                        .accessibilityIdentifier("tasksKernel.core.blockers.pullRequest")
                } footer: {
                    Text("Starts once it merges [Task Blockers]")
                }
            case .manual:
                Section {
                    TextField(String(localized: "What it waits for, such as a sign-off [Task Blockers]"), text: $text, axis: .vertical)
                        .font(Theme.Font.body)
                        .lineLimit(1...4)
                        .focused($typing)
                        .onAppear { typing = true }
                        .themedRow()
                        .accessibilityIdentifier("tasksKernel.core.blockers.manual")
                } footer: {
                    Text("You mark it done [Task Blockers]")
                }
            }
        }
        .onChange(of: kind) {
            text = ""
            errorMessage = nil
        }
    }

    @ViewBuilder private var taskRows: some View {
        Section {
            if loaded == nil {
                HStack(spacing: Theme.Space.s) {
                    RowProgress()
                    Text("Loading tasks… [Task Blockers]")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
                .themedRow()
            } else if rows.isEmpty {
                Text("No open task matches [Task Blockers]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .themedRow()
                    .accessibilityIdentifier("tasksKernel.core.blockers.empty")
            } else {
                ForEach(rows, id: \.id) { row in
                    Button { Task { await add(.task(row.id), key: row.id.rawValue) } } label: {
                        HStack(spacing: Theme.Space.m) {
                            ThemedIcon(Theme.Icon.todo)
                                .font(Theme.Font.secondary)
                                .foregroundStyle(.secondary)
                                .scaledFrame(width: Theme.Size.markL)
                                .accessibilityHidden(true)
                            Text(row.title.rawValue)
                                .font(Theme.Font.body)
                                .foregroundStyle(.primary)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            if adding == row.id.rawValue { RowProgress() }
                        }
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .disabled(adding != nil)
                    .themedRow()
                    .accessibilityIdentifier("tasksKernel.core.blockers.option")
                }
            }
        } header: {
            Text("Open Tasks [Task Blockers]")
        } footer: {
            Text("This task starts once the one you pick is done. [Task Blockers]")
        }
    }

    private func loadCandidates() async {
        guard loaded == nil else { return }
        do {
            let read = try await session.blockerCandidates(on: address.manager)
            loaded = read?.tasks ?? []
            more = read?.more ?? false
        } catch {
            guard !Task.isCancelled else { return }
            loaded = []
            more = true
        }
    }

    /// The hub's search for `words` once the owner stops typing, when the first read did not hold every open task.
    private func search(_ words: String) async {
        guard !words.isEmpty else { return }
        try? await Task.sleep(for: .milliseconds(250))
        guard !Task.isCancelled, more,
              let read = try? await session.blockerCandidates(on: address.manager, search: words), !Task.isCancelled else { return }
        found = read.tasks
        foundFor = words
    }

    private func add(_ input: CoreTaskGateInput, key: String) async {
        guard adding == nil else { return }
        adding = key
        errorMessage = nil
        do {
            try await session.addCoreTaskBlocker(input, to: address)
            Haptics.tap()
            session.showToast(Toast(String(localized: "Blocker added [Task Blockers]"), style: .success))
            dismiss()
        } catch {
            adding = nil
            errorMessage = TasksKernelFormat.errorMessage(error)
        }
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
#endif
