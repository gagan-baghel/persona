import PersonaKit
import SwiftUI

/// The same dispatch calls that Hub history retains outside its pre-folded work ranges.
nonisolated struct CollaborationCall: Sendable {
    let call: ToolCall
    let handle: String?
    let receipt: Receipt?
    let title: String?
    let request: String?
    let modelID: String?

    /// The model as a person reads it; resolved on the main actor, where the catalog is.
    @MainActor var modelName: String? { modelID.map(replyModelName) }

    init(_ call: ToolCall, handle: String) {
        self.call = call
        let receipt = Receipt(call)
        self.receipt = receipt
        self.handle = handle.isEmpty ? Self.handle(in: receipt?.launch?.preset) : handle
        let nestedTask = call.input["tasks"]?.array?.first
        request = call.input["prompt"]?.string ?? nestedTask?["prompt"]?.string
        title = call.input["title"]?.string ?? nestedTask?["title"]?.string
        modelID = receipt?.launch?.actualModel ?? receipt?.launch?.model ?? call.input["model"]?.string
    }

    /// The tool this attempt called: `task_spawn`, `agent_start` or a single-task `task_plan`.
    var tool: String { ToolPresentation.baseName(call.name) }

    /// A successful spawn stands for its launched child and stays a card of its own. Dispatch attempts (a plan, an
    /// Agent start, a failed spawn) stay with the execution trace, as Web's `isStandaloneCollaboration`.
    var isStandalone: Bool { Self.isStandalone(call) }

    static func isStandalone(_ call: ToolCall) -> Bool {
        guard handle(call) != nil else { return false }
        return ToolPresentation.baseName(call.name) == "task_spawn" && call.result != nil && call.result?.isError != true
    }

    /// An empty handle means a task spawn where the hub chose the collaborator.
    static func handle(_ call: ToolCall) -> String? {
        let name = call.name
        let tool = ToolPresentation.baseName(name)
        guard tool == name || PersonaToolNames.isPersona(name) else { return nil }
        switch tool {
        case "task_spawn": return handle(in: call.input["tier"]?.string ?? call.input["role"]?.string) ?? ""
        case "agent_start": return handle(in: call.input["tier"]?.string ?? call.input["role"]?.string)
        case "task_plan":
            guard let tasks = call.input["tasks"]?.array, tasks.count == 1 else { return nil }
            return handle(in: tasks.first?["tier"]?.string ?? tasks.first?["role"]?.string)
        default: return nil
        }
    }

    /// The Agent that ran the role, recorded on the launch: the same source a handoff card names.
    @MainActor var engineName: String? {
        guard let launch = receipt?.launch else { return nil }
        let raw = [launch.agent, launch.runtime, launch.legacyLauncher].compactMap {
            let trimmed = $0?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return trimmed.isEmpty ? nil : trimmed
        }.first
        return raw.map(AssistantModelChoice.otherEngineName)
    }

    /// The role's display name: the name recorded on the launch first, then the owning Assistant's catalog, then the
    /// handle for a role the catalog does not know; nil for an attempt with no role identity.
    func displayName(catalog: ModelRoles?) -> String? {
        if let recorded = receipt?.launch?.presetDisplayName?.trimmingCharacters(in: .whitespacesAndNewlines), !recorded.isEmpty {
            return recorded
        }
        if let handle, let role = catalog?.roles[handle] {
            let name = role.displayName.trimmingCharacters(in: .whitespacesAndNewlines)
            if !name.isEmpty { return name }
        }
        return handle.map { "@" + $0 }
    }

    private static func handle(in raw: String?) -> String? {
        guard let raw else { return nil }
        let handle = (raw.hasPrefix("@") ? String(raw.dropFirst()) : raw).lowercased()
        guard !handle.isEmpty, handle.utf8.allSatisfy({ (97...122).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95 }) else { return nil }
        return handle
    }

    nonisolated struct Receipt: Decodable, Sendable {
        struct Launch: Decodable, Sendable {
            var preset: String?
            var presetDisplayName: String?
            var model: String?
            var actualModel: String?
            var agent: String?
            var runtime: String?
            var legacyLauncher: String?
            var speed: String?

            enum CodingKeys: String, CodingKey {
                case preset, model, speed, agent, runtime
                case presetDisplayName = "preset_display_name"
                case actualModel = "actual_model"
                case legacyLauncher = "legacy_launcher"
            }
        }

        var sessionID: String
        var machineID: String?
        var launch: Launch?

        enum CodingKeys: String, CodingKey {
            case sessionID = "session_id", machineID = "machine_id", launch
        }

        init?(_ call: ToolCall) {
            guard !call.isError, let text = call.result?.text, text.first(where: { !$0.isWhitespace }) == "{" else { return nil }
            guard let receipt = try? JSONDecoder().decode(Self.self, from: Data(text.utf8)), !receipt.sessionID.isEmpty else { return nil }
            self = receipt
        }

        func target(relativeTo parent: SessionKey) -> SessionKey {
            SessionKey(group: parent.group, machineID: machineID ?? parent.machineID, sessionID: sessionID)
        }
    }
}

/// How a role card and a dispatch row read a child: its own session while there is one, its receipt and notices after.
nonisolated enum CollaborationRoleStatus: Equatable, Sendable {
    case running, needsYou, done, failed, stopped

    static func of(_ call: ToolCall, tasks: TaskIndex, agent: Subagent?, child: Session?) -> Self {
        if let child {
            if child.state == .needsYou || child.status == .blocked { return .needsYou }
            if child.status.isActive || child.state == .working { return .running }
            if child.wasInterrupted { return .stopped }
        }
        switch SubagentCardStatus.of(call, tasks: tasks, agent: agent) {
        case .running: return .running
        case .done: return .done
        case .failed: return .failed
        case .stopped: return .stopped
        }
    }

    var text: String {
        switch self {
        case .running: String(localized: "Running")
        case .needsYou: StateName.todoNeedsYou
        case .done: String(localized: "Done")
        case .failed: String(localized: "Failed")
        case .stopped: String(localized: "Stopped")
        }
    }

    var symbol: String {
        switch self {
        case .running: Theme.Icon.working
        case .needsYou: Theme.Icon.needsYou
        case .done: Theme.Icon.success
        case .failed: Theme.Icon.error
        case .stopped: Theme.Icon.interrupt
        }
    }

    var tint: Color {
        switch self {
        case .running: Theme.accent
        case .needsYou: Theme.needsYou
        case .done: .secondary
        case .failed: Theme.danger
        case .stopped: .secondary
        }
    }
}

/// A successful `task_spawn` child, as the Web's role activity card: the same card surface, mark, title, role chip and
/// status as the supervision card, opening to the request, the launch and the child's reports. Dispatch attempts stay in
/// the work summary (`CollaborationTraceRow`); this card always stands for the child itself.
struct CollaborationRoleLine: View {
    var collaboration: CollaborationCall
    var parent: SessionKey
    var pinKey: String
    @Environment(AppModel.self) private var model
    @Environment(\.taskIndex) private var tasks
    @Environment(\.subagentsByCall) private var agents
    @Environment(\.chatPin) private var pin
    @Environment(\.fullPageExport) private var exporting
    @State private var open = false
    @State private var unfold = Unfolding()

    private var call: ToolCall { collaboration.call }

    var body: some View {
        let target = collaboration.receipt?.target(relativeTo: parent)
        let child = target.flatMap { model.session($0) }
        let subagent = call.use.toolUseID.flatMap { agents[$0] }
        let status = CollaborationRoleStatus.of(call, tasks: tasks, agent: subagent, child: child)
        let role = collaboration.displayName(catalog: model.modelRoles.catalog)
        let name = role ?? String(localized: "Collaborator [Collaboration Role Line]")
        let title = cardTitle(child: child)
        let binding = [collaboration.engineName, collaboration.modelName].compactMap { $0 }.joined(separator: " · ")
        VStack(alignment: .leading, spacing: 0) {
            Button {
                Haptics.tap()
                toggleInPlace(pin, pinKey, animation: Theme.Motion.state, unfold: $unfold, closing: open) { open.toggle() }
            } label: {
                CollaborationRoleHeader(status: status, title: title, role: name, binding: binding, open: open)
                    .padding(.horizontal, Theme.Space.m)
                    .padding(.vertical, Theme.Space.s)
                    .tapTargetHeight(alignment: .leading)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .chatPinned(pinKey)
            .accessibilityIdentifier("chat.collaboration-role.\(collaboration.handle ?? "")")
            .accessibilityValue(open ? String(localized: "Expanded") : String(localized: "Collapsed"))
            if open {
                Divider()
                detail(target: target)
                    .padding(Theme.Space.m)
                    .unfolding(unfold)
            }
        }
        .background(Theme.card, in: .rect(cornerRadius: Theme.Radius.card))
        .clipShape(.rect(cornerRadius: Theme.Radius.card))
        .overlay {
            RoundedRectangle(cornerRadius: Theme.Radius.card)
                .strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline)
                .allowsHitTesting(false)
        }
        .task(id: collaboration.handle) {
            if model.modelRoles.catalog == nil, model.collaborationRolesEnabled { await model.modelRoles.load() }
        }
    }

    /// The call's own title, then the child's, then the request: one line, as the Web card's title.
    private func cardTitle(child: Session?) -> String {
        for value in [collaboration.title, child?.title, collaboration.request] {
            let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !trimmed.isEmpty { return trimmed }
        }
        return String(localized: "Untitled task [Collaboration Role Line]")
    }

    private func detail(target: SessionKey?) -> some View {
        CollaborationRoleDetails(collaboration: collaboration, target: target, title: cardTitle(child: nil))
    }
}

/// The shared row of a role card: the state mark, the title with the role chip and model, the state word and the
/// chevron. `titleRow` is the card; the quiet dispatch row uses the same content in a lighter container.
struct CollaborationRoleHeader: View {
    var status: CollaborationRoleStatus
    var title: String
    var role: String
    var binding: String
    var open: Bool

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            ThemedIcon(status.symbol).foregroundStyle(status.tint).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(title).font(Theme.Font.secondaryStrong).lineLimit(1)
                HStack(spacing: Theme.Space.xs) {
                    Chip(text: role, shrinks: true, compact: true)
                    if !binding.isEmpty {
                        Text(binding).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
            }
            Spacer(minLength: Theme.Space.xs)
            Text(status.text).font(Theme.Font.caption).foregroundStyle(status.tint).lineLimit(1)
            DisclosureChevron(open: open).accessibilityHidden(true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// What a role card and a dispatch row open to: the request, the launch model and the child's reports.
struct CollaborationRoleDetails: View {
    var collaboration: CollaborationCall
    var target: SessionKey?
    var title: String
    @Environment(AppModel.self) private var model
    @Environment(\.taskIndex) private var tasks
    @Environment(\.fullPageExport) private var exporting

    private var call: ToolCall { collaboration.call }

    var body: some View {
        let receipt = collaboration.receipt
        let reports = SubagentResult.reports(call, tasks: tasks)
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let request = collaboration.request?.trimmingCharacters(in: .whitespacesAndNewlines), !request.isEmpty,
               request != title {
                Text(verbatim: request).font(Theme.Font.secondary).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if let modelName = collaboration.modelName, !modelName.isEmpty {
                Text(verbatim: modelName).font(Theme.Font.caption).foregroundStyle(.secondary)
            }
            ForEach(reports) { report in
                if receipt == nil || report.id != call.result?.id { result(report) }
            }
            if reports.isEmpty, let response = call.result, receipt == nil { result(response) }
            if let target, !exporting {
                Button { model.openLinked(target, item: nil) } label: {
                    Label("View Subagent", systemImage: Theme.Icon.open)
                        .font(Theme.Font.labelStrong)
                        .lineLimit(1)
                        .tapTargetHeight()
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .foregroundStyle(Theme.accent)
            }
        }
    }

    private func result(_ item: Item) -> some View {
        ResultBlock(text: item.cutText, isError: item.isError == true, cut: item.fullSize.map { (item.id, $0) }, outcome: item.outcome)
    }
}

/// A dispatch attempt (`task_plan`, `agent_start`, a failed `task_spawn`) inside the work summary: the Web's quiet
/// disclosure row. It stays collapsed until opened and uses the same role, state and details as the card.
struct CollaborationTraceRow: View {
    var collaboration: CollaborationCall
    var parent: SessionKey
    /// Its place among the open work line's steps: the first one rounds the card's top, later ones draw the hairline.
    var first: Bool
    @Environment(AppModel.self) private var model
    @Environment(\.taskIndex) private var tasks
    @Environment(\.subagentsByCall) private var agents
    @State private var open = false

    private var call: ToolCall { collaboration.call }

    var body: some View {
        let target = collaboration.receipt?.target(relativeTo: parent)
        let child = target.flatMap { model.session($0) }
        let subagent = call.use.toolUseID.flatMap { agents[$0] }
        let status = CollaborationRoleStatus.of(call, tasks: tasks, agent: subagent, child: child)
        let role = collaboration.displayName(catalog: model.modelRoles.catalog)
            ?? String(localized: "Collaborator [Collaboration Role Line]")
        VStack(alignment: .leading, spacing: 0) {
            Button {
                Haptics.tap()
                withAnimation(Theme.Motion.state) { open.toggle() }
            } label: {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(status.symbol).font(Theme.Font.label).foregroundStyle(status.tint).accessibilityHidden(true)
                    Text(role).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
                    if let title = collaboration.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                        Text(title).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                    Spacer(minLength: Theme.Space.xs)
                    Text(status.text).font(Theme.Font.caption).foregroundStyle(status.tint).lineLimit(1)
                    DisclosureChevron(open: open).accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Theme.Space.s)
                .padding(.vertical, Theme.Space.xs)
                .tapTargetHeight(alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("chat.collaboration-trace.\(collaboration.handle ?? "")")
            .accessibilityValue(open ? String(localized: "Expanded") : String(localized: "Collapsed"))
            if open {
                CollaborationRoleDetails(collaboration: collaboration, target: target,
                                         title: collaboration.title ?? "")
                    .padding(.horizontal, Theme.Space.s)
                    .padding(.bottom, Theme.Space.s)
            }
        }
        .task(id: collaboration.handle) {
            if model.modelRoles.catalog == nil, model.collaborationRolesEnabled { await model.modelRoles.load() }
        }
        .workStepSlice(WorkStepSlice(first: first))
    }
}

/// The subagents of the chat's session by the call that launched them (`tool_use_id`), for their cards
/// (`SubagentCard`): set by the chat, each running or not as its own lines tell it (`Subagent.running(in:)`).
extension EnvironmentValues {
    @Entry var subagentsByCall: [String: Subagent] = [:]
    /// The chat the cards are in: a subagent's own conversation is `<session>@<agent>` on its machine, which its open
    /// card follows (`SubagentRecentSteps`). Nil where there is no chat around the card.
    @Entry var subagentParent: SessionKey? = nil
}

/// A subagent's authoritative task status, with legacy call-result and background-notice fallbacks.
nonisolated enum SubagentCardStatus: Equatable, Sendable {
    case running, done, failed, stopped

    /// From its Agent call, the chat's background tasks and the hub's word on it.
    static func of(_ call: ToolCall, tasks: TaskIndex, agent: Subagent?) -> SubagentCardStatus {
        if let id = call.use.toolUseID, let status = tasks.agentStatuses[id] {
            switch status {
            case "completed": return .done
            case "failed", "error": return .failed
            case "killed", "stopped": return .stopped
            default: return .running
            }
        }
        if let id = call.use.toolUseID, tasks.started.contains(id) {
            // Sent to the background: its receipt is the result; how it went is its notice.
            guard let last = tasks.notes[id]?.last(where: { $0.status != "event" }) else {
                return agent?.running == false ? .stopped : .running
            }
            switch last.status {
            case "failed", "error": return .failed
            case "killed", "stopped": return .stopped
            default: return .done
            }
        }
        guard let result = call.result else { return .running }
        return result.isError == true ? .failed : .done
    }

    /// What a background subagent reported: its last notice's detail (nil before it is over).
    static func report(_ call: String, tasks: TaskIndex) -> String? {
        tasks.reports[call]?.last?.text ?? tasks.notes[call]?.last(where: { $0.status != "event" })?.detail.flatMap { $0.isEmpty ? nil : $0 }
    }
}

nonisolated enum SubagentResult {
    static func call(_ call: ToolCall, tasks: TaskIndex, agent: Subagent?) -> ToolCall? {
        guard SubagentCardStatus.of(call, tasks: tasks, agent: agent) != .running else { return nil }
        let reports = reports(call, tasks: tasks)
        if !reports.isEmpty {
            var finished = call
            finished.result = reports.last
            finished.results = reports
            finished.agentStatus = call.use.toolUseID.flatMap { tasks.agentStatuses[$0] }
            return finished
        }
        if let id = call.use.toolUseID, tasks.started.contains(id), tasks.agentStatuses[id] == nil { return nil }
        return call.result == nil ? nil : call
    }

    static func reports(_ call: ToolCall, tasks: TaskIndex) -> [Item] {
        if let id = call.use.toolUseID, let reports = tasks.reports[id] { return reports }
        return call.results.filter { !SubagentDelivery.isReceipt($0) && !($0.text ?? "").isEmpty }
    }
}

/// What an open card shows of a subagent's own conversation: its latest few tool calls, oldest first, each with its
/// result once it is in (the web's `RecentSteps`).
nonisolated enum SubagentRecent {
    static let count = 3

    static func calls(_ items: [Item], last n: Int = count) -> [ToolCall] {
        var results: [String: [Item]] = [:]
        for it in items where it.kind == .toolResult { if let id = it.toolUseID { results[id, default: []].append(it) } }
        return items.filter { $0.kind == .toolUse }.suffix(n).map { use in
            let deliveries = use.toolUseID.flatMap { results[$0] } ?? []
            return ToolCall(use: use, result: deliveries.last, results: use.toolName == "Agent" || use.toolName == "Task" ? deliveries : [],
                            agentStatus: deliveries.last(where: { $0.task?.kind == "agent" }).map { $0.task?.status ?? "" })
        }
    }

    /// The most calls a fold may hold for the card to open it (`foldToOpen`).
    static let foldLimit = 40

    /// The fold to open for the latest calls: the hub folds the work it replays (`fold_work`), and a subagent's run is
    /// one stretch of work, so only calls made since the card subscribed are out. Its newest fold when fewer than
    /// `count` calls follow it; not a long one (it is fetched whole for three rows: its next steps come in as they happen).
    static func foldToOpen(_ items: [Item]) -> Item? {
        guard let i = items.lastIndex(where: { $0.kind == .fold }), let tools = items[i].fold?.tools,
              (1...foldLimit).contains(tools),
              items[(i + 1)...].filter({ $0.kind == .toolUse }).count < count else { return nil }
        return items[i]
    }
}

/// A subagent's latest steps in its open card (#5602): it follows the subagent's own conversation while shown (the hub
/// pushes what it writes), instead of what the card knew when it opened.
struct SubagentRecentSteps: View {
    @Environment(AppModel.self) private var model
    /// Drawn for Full Page (#1609): what the store has, without following or fetching.
    @Environment(\.fullPageExport) private var exporting
    var key: SessionKey
    @State private var owner = UUID()

    var body: some View {
        let store = model.chat(key)
        let calls = SubagentRecent.calls(store.items)
        let fold = SubagentRecent.foldToOpen(store.items)
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if calls.isEmpty {
                if !store.loadedOnce { ProgressView().controlSize(.mini) }
            } else {
                ForEach(calls) { ToolCallRow(call: $0, autoExpand: false) }
            }
        }
        .animation(Theme.Motion.state, value: calls.map(\.id))
        .task(id: fold?.id) { if let fold, !exporting { try? await model.unfold(key, fold) } }
        .onAppear { if !exporting { model.subscribe(key, by: owner) } }
        .onDisappear { if !exporting { model.unsubscribe(key, by: owner) } }
        .accessibilityIdentifier("chat.subagent-steps")
    }
}

/// What a subagent's card says under its title: what it is doing while it runs ("Running the tests…", or
/// "Starting…" before its first call), then how it went and how many steps it took ("Done · 7 steps · 1 min 20 s").
enum SubagentCardText {
    static func line(_ status: SubagentCardStatus, agent: Subagent?, took: Int?) -> String {
        let steps = agent?.steps.flatMap { $0 > 0 ? String(localized: "\($0) steps [Subagent Card]") : nil }
        switch status {
        case .running:
            if let t = agent?.lastTool, let what = (t.summary?.isEmpty == false ? t.summary : t.name) {
                return [what + "…", steps].compactMap { $0 }.joined(separator: " · ")
            }
            return String(localized: "Starting… [Subagent Card]")
        case .done, .failed, .stopped:
            let word = switch status {
            case .failed: String(localized: "Failed [Subagent Card]")
            case .stopped: String(localized: "Stopped [Subagent Card]")
            default: String(localized: "Done [Subagent Card]")
            }
            return [word, steps, took.map { TaskNoteText.took($0) }].compactMap { $0 }.joined(separator: " · ")
        }
    }
}

/// A subagent the agent launched (an Agent / Task call), in its work line where it launched it (#5602, as the web's
/// `SubagentCard` and Claude Desktop): its title, what it is doing or how it went with its steps; open, what it was
/// asked, what it reported, and its conversation (read-only, "View Subagent").
struct SubagentCard: View {
    @Environment(\.taskIndex) private var tasks
    @Environment(\.subagentsByCall) private var agents
    @Environment(\.openSubagent) private var openSubagent
    @Environment(\.openTools) private var openTools
    @Environment(\.chatPin) private var pin
    @Environment(\.subagentParent) private var parent
    @Environment(\.dynamicTypeSize) private var typeSize
    var call: ToolCall
    @State private var openHere = Self.debugOpen

    /// Screenshots: `-showSubagentDetails YES` opens every subagent card (its latest steps) without a tap.
    #if DEBUG
    static let debugOpen = UserDefaults.standard.bool(forKey: "showSubagentDetails")
    #else
    static let debugOpen = false
    #endif

    /// An Agent / Task call: drawn as its subagent's card.
    nonisolated static func isAgent(_ call: ToolCall) -> Bool { call.name == "Agent" || call.name == "Task" }
    @State private var unfold = Unfolding()

    private var key: String { "agent-" + call.id }
    private var open: Bool { openTools?.isOpen(key) ?? openHere }
    private var agent: Subagent? { call.use.toolUseID.flatMap { agents[$0] } }
    private var status: SubagentCardStatus { .of(call, tasks: tasks, agent: agent) }

    private var title: String {
        if let d = call.input["description"]?.string, !d.isEmpty { return d }
        return agent?.title ?? String(localized: "Subagent [Task Note Row 70da69]")
    }

    /// How long it ran: from its start to its result (a background one: to its last line, its receipt is written at
    /// once); nil while it runs.
    private var took: Int? {
        guard status != .running, let start = agent?.startedAt ?? call.use.ts else { return nil }
        let id = call.use.toolUseID ?? ""
        let end = tasks.started.contains(id) ? agent?.updatedAt : call.result?.ts
        guard let end, end > start else { return nil }
        return Int(end.timeIntervalSince(start))
    }

    private var tint: Color {
        switch status {
        case .running: Theme.busy
        case .done: Theme.positive
        case .failed: Theme.danger
        case .stopped: .secondary
        }
    }

    var body: some View {
        if let finished = SubagentResult.call(call, tasks: tasks, agent: agent) {
            ToolCallRow(call: finished, autoExpand: false, grouped: true, headerID: "chat.subagent-result")
        } else {
            progressCard
        }
    }

    private var progressCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                Haptics.tap()
                toggleInPlace(pin, key, animation: Theme.Motion.state, unfold: $unfold, closing: open) {
                    if let openTools { openTools.set(key, !open) } else { openHere.toggle() }
                }
            } label: { header }
                .buttonStyle(.plain)
                .chatPinned(key)
            if open { details.unfolding(unfold).transition(.opacity.combined(with: .move(edge: .top))) }
        }
        .accessibilityIdentifier("chat.subagent-card")
    }

    private var header: some View {
        HStack(alignment: .top, spacing: Theme.Space.m) {
            ZStack {
                if WorkCardSlice.timeline { Circle().fill(Theme.pageBackground).scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon) }
                Circle().fill(tint.opacity(0.14)).scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                if status == .running {
                    ProgressView().controlSize(.mini).tint(tint)
                } else {
                    ThemedIcon(ToolPresentation.symbol(call.name))
                        .font(Theme.Font.labelStrong).dynamicTypeSize(...DynamicTypeSize.xLarge)
                        .foregroundStyle(tint)
                }
            }
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(title).font(Theme.Font.secondaryStrong).lineLimit(1)
                Text(SubagentCardText.line(status, agent: agent, took: took))
                    .font(Theme.Font.label)
                    .foregroundStyle(status == .failed ? Theme.danger : Color.secondary)
                    .lineLimit(1)
                    .contentTransition(.opacity)
            }
            Spacer(minLength: Theme.Space.xs)
            DisclosureChevron(open: open)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.tertiary)
                .padding(.top, Theme.Space.xxs)
        }
        .padding(.vertical, WorkCardSlice.timeline ? Theme.Space.s : Theme.Space.m)
        .padding(.leading, WorkCardSlice.iconLeading)
        .padding(.trailing, WorkCardSlice.inset)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .accessibilityHint(open ? String(localized: "Collapses the details") : String(localized: "Shows the details"))
    }

    @ViewBuilder private var details: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let prompt = call.input["prompt"]?.string, !prompt.isEmpty {
                Text(prompt).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(6)
            }
            let reports = SubagentResult.reports(call, tasks: tasks)
            if !reports.isEmpty {
                ForEach(reports) { report in
                    FoldedReport(id: key + "/" + report.id, text: report.cutText, isError: report.isError ?? false) {
                        ResultBlock(text: report.cutText, isError: report.isError ?? false, cut: report.fullSize.map { (report.id, $0) })
                    }
                }
            } else if let result = call.result, !SubagentDelivery.isReceipt(result) {
                FoldedReport(id: key, text: result.cutText, isError: result.isError ?? false) {
                    ResultBlock(text: result.cutText, isError: result.isError ?? false, cut: result.fullSize.map { (result.id, $0) })
                }
            }
            if let agent, let parent { SubagentRecentSteps(key: ChatView.shownKey(parent, viewing: agent)) }
            if let open = openSubagent, let id = call.use.toolUseID {
                Button { open(id) } label: {
                    Label("View Subagent", systemImage: Theme.Icon.open).font(Theme.Font.labelStrong).lineLimit(1)
                }
                .buttonStyle(.plain)
                .foregroundStyle(Theme.accent)
            }
        }
        .padding(.leading, WorkCardSlice.textColumn(typeSize))
        .padding(.trailing, WorkCardSlice.inset)
        .padding(.bottom, Theme.Space.m)
    }
}

/// Subagents launched one after another (in parallel), as one line of a work line (#5602, the web's `AgentGrid`): "Running
/// 3 agents" while any runs, "Ran 3 agents · 12 steps" after; their cards in a grid, two side by side where there is room
/// (an iPad, a Mac), in the order they were launched. `alone`: the running ones under their folded work line.
struct SubagentGrid: View {
    @Environment(\.taskIndex) private var tasks
    @Environment(\.subagentsByCall) private var agents
    var calls: [ToolCall]
    var first: Bool
    var alone: Bool

    private var running: Int {
        calls.filter { c in SubagentCardStatus.of(c, tasks: tasks, agent: c.use.toolUseID.flatMap { agents[$0] }) == .running }.count
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            LazyVGrid(columns: [GridItem(.adaptive(minimum: Theme.Size.subagentColumn), spacing: 0, alignment: .top)],
                      alignment: .leading, spacing: 0) {
                ForEach(calls, id: \.id) { SubagentCard(call: $0) }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background {
            if alone {
                if !WorkCardSlice.timeline { WorkCardSlice(top: true, bottom: true) }
            } else {
                WorkCardSlice(top: first, bottom: false)
            }
        }
        .overlay(alignment: .top) { if !alone && !first { WorkCardSlice.separator } }
        .accessibilityIdentifier("chat.subagent-grid")
    }

    private var header: some View {
        let n = running
        return HStack(spacing: Theme.Space.m) {
            ZStack {
                if WorkCardSlice.timeline { Circle().fill(Theme.pageBackground).scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon) }
                Circle().fill((n > 0 ? Theme.busy : Color.secondary).opacity(0.14)).scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                if n > 0 {
                    ProgressView().controlSize(.mini).tint(Theme.busy)
                } else {
                    ThemedIcon(ToolPresentation.symbol("Agent"))
                        .font(Theme.Font.labelStrong).dynamicTypeSize(...DynamicTypeSize.xLarge)
                        .foregroundStyle(.secondary)
                }
            }
            Text(SubagentGridText.head(count: calls.count, running: n, steps: calls.compactMap { $0.use.toolUseID.flatMap { agents[$0]?.steps } }.reduce(0, +)))
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .contentTransition(.opacity)
        }
        .padding(.top, alone || WorkCardSlice.timeline ? Theme.Space.s : Theme.Space.m)
        .padding(.leading, WorkCardSlice.iconLeading)
        .padding(.trailing, WorkCardSlice.inset)
        .accessibilityElement(children: .combine)
    }
}

/// What a grid of subagents says over its cards.
enum SubagentGridText {
    static func head(count: Int, running: Int, steps: Int) -> String {
        if running > 0 { return String(localized: "Running \(running) agents [Subagent Grid]") }
        let ran = String(localized: "Ran \(count) agents [Subagent Grid]")
        return steps > 0 ? ran + " · " + String(localized: "\(steps) steps in all [Subagent Grid]") : ran
    }

    /// The running work line's words while the agent waits on subagents it launched in the foreground (#5602, the
    /// web's running bar): "2 subagents working — Running the tests… · 1 more"; `short`, the count alone.
    static func working(count: Int, doing: [String], short: Bool) -> String {
        let head = String(localized: "\(count) subagents working [Work Line]")
        guard !short, let now = doing.first else { return head + (short ? "" : "…") }
        let more = doing.count > 1 ? " · " + String(localized: "\(doing.count - 1) more [Work Line]") : ""
        return head + " — " + now + "…" + more
    }
}

/// The subagents the agent waits on (#5602, the web's `agentsWorking`, Claude Desktop's "2 agents working — …"): running
/// ones it launched in the foreground whose calls have no result yet, and what they do, newest call first.
nonisolated struct AgentsWorking: Equatable, Sendable {
    var count: Int
    var doing: [String]

    /// Nil when there are none.
    static func of(_ subagents: [Subagent], tasks: TaskIndex) -> AgentsWorking? {
        let waiting = subagents.filter { a in
            guard a.running, a.background != true, let id = a.toolUseID else { return false }
            return !tasks.answered.contains(id) && !tasks.started.contains(id)
        }
        guard !waiting.isEmpty else { return nil }
        var doing: [String] = []
        for a in waiting.sorted(by: { ($0.updatedAt ?? .distantPast) > ($1.updatedAt ?? .distantPast) }) {
            guard let t = a.lastTool else { continue }
            let summary = t.summary?.trimmingCharacters(in: .whitespaces)
            guard let what = summary?.isEmpty == false ? summary : t.name, !what.isEmpty else { continue }
            if !doing.contains(what) { doing.append(what) }
        }
        return AgentsWorking(count: waiting.count, doing: doing)
    }
}
