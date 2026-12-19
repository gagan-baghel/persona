import Foundation

/// What an In Progress task row says and opens onto (#25668; the web's `ProgressTaskRow`, `buildRowSteps`, #24591, #24769,
/// #25173): a count leading its line, the step in the owner's language after it, and, opened in place, its subtasks or its
/// Agent's checklist, the Agent's own words as the original, and Open Task. Worked out without drawing, so its rules are
/// tested on their own.
nonisolated struct RowSteps: Equatable, Sendable {
    /// What a count counts: the Agent's steps (its latest progress report, else its checklist) or the task's subtasks.
    enum Source: Equatable, Sendable { case steps, subtasks }

    struct Count: Equatable, Sendable {
        var value: Int
        var total: Int
        var source: Source

        /// "Step 3/5", "Subtasks 1/3".
        var label: String {
            switch source {
            case .steps: String(localized: "Step \(value)/\(total) [Row Steps]")
            case .subtasks: String(localized: "Subtasks \(value)/\(total) [Row Steps]")
            }
        }
    }

    /// A subtask as one of its parent's steps.
    struct Subtask: Equatable, Sendable, Identifiable {
        var id: String
        var title: String
        var state: TaskState
    }

    var count: Count?
    /// The task's subtasks (`part_of`) and theirs, in the order a checklist reads: done, at work, waiting, the rest.
    var subtasks: [Subtask]
    /// Its Agent's checklist (`plan.items`), only for a task with no subtasks.
    var checklist: [SessionChecklist.Item]
    /// The step in the owner's language (`activity_summary`), what the line says after the count.
    var summary: String?
    /// The Agent's own words for the opened row: the words the summary quotes (`activity_original`), else, from a hub
    /// without the summary, its current item or step; never what the checklist's item in progress already says.
    var original: String?
    /// The row opens in place onto these instead of opening the task.
    var opens: Bool

    /// `lead`: the task's lead Agent; `children`: the to-dos the app has, its subtasks among them (a cycle is walked
    /// once); `state`: a subtask's
    /// state; `usageLimit`: the row waits on a usage limit (it keeps its own line and Continue: only subtasks open it).
    init(todo: TodoItem, lead: Session?, children: [TodoItem], state: (TodoItem) -> TaskState, usageLimit: Bool = false) {
        func clean(_ s: String?) -> String? {
            let t = s?.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }
                .filter { !$0.isEmpty }.joined(separator: " ") ?? ""
            return t.isEmpty ? nil : t
        }
        // every descendant, through subtasks of subtasks (a folded row's whole group), each once
        var under: [String: [TodoItem]] = [:]
        for c in children {
            let p = c.partOf?.trimmingCharacters(in: .whitespaces) ?? ""
            if !p.isEmpty, p != c.id { under[p, default: []].append(c) }
        }
        var mine: [TodoItem] = []
        var seen: Set<String> = [todo.id]
        var queue = under[todo.id] ?? []
        while !queue.isEmpty {
            let c = queue.removeFirst()
            guard seen.insert(c.id).inserted else { continue }
            if !c.isCancelled { mine.append(c) }
            queue += under[c.id] ?? []
        }
        subtasks = mine
            .map { Subtask(id: $0.id, title: $0.title, state: state($0)) }
            .enumerated()
            .sorted { a, b in
                let (x, y) = (Self.order(a.element.state), Self.order(b.element.state))
                if x != y { return x < y }
                let (ca, cb) = (mine[a.offset].createdAt ?? .distantPast, mine[b.offset].createdAt ?? .distantPast)
                return ca != cb ? ca < cb : a.element.id < b.element.id
            }
            .map(\.element)
        let plan = lead?.checklist
        checklist = subtasks.isEmpty ? (plan?.items ?? []) : []
        if !subtasks.isEmpty {
            count = Count(value: subtasks.filter { $0.state == .done }.count, total: subtasks.count, source: .subtasks)
        } else {
            let progress = todo.supervision?.progress
            count = Self.count(progress?.step, progress?.steps, .steps) ?? Self.count(plan?.done, plan?.total, .steps)
        }
        summary = clean(lead?.activitySummary)
        let words = clean(plan?.current) ?? TaskNow(lead: lead, working: true).flatMap { clean($0.text) }
        let quoted = clean(lead?.activityOriginal) ?? (summary == nil ? words : nil)
        let saidByItem = checklist.contains { $0.status == .inProgress && clean($0.text) == quoted }
        original = saidByItem ? nil : quoted
        opens = !subtasks.isEmpty || (!usageLimit && (!checklist.isEmpty || original != nil))
    }

    /// The row's line: the count first, then `detail` (the summary, else what the line said without steps); nil with neither.
    func line(_ detail: String?) -> String? {
        let parts = [count?.label, detail].compactMap { $0?.isEmpty == false ? $0 : nil }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// A count the hub really reported: a positive total, the value within it.
    private static func count(_ value: Int?, _ total: Int?, _ source: Source) -> Count? {
        guard let value, let total, total > 0, value >= 0, value <= total else { return nil }
        return Count(value: value, total: total, source: source)
    }

    /// Where a subtask sorts (the web's `stepOrder`): done first, then at work, waiting on something, the rest.
    private static func order(_ state: TaskState) -> Int {
        switch state {
        case .done: 0
        case .working: 1
        case .waiting, .needsYou: 3
        case .unread, .followup: 4
        case .notStarted: 5
        case .failed: 6
        }
    }
}

extension SessionChecklist.Item.Status {
    /// What a checklist item's state is called, for VoiceOver and a step that failed or was skipped.
    var word: String {
        switch self {
        case .done: String(localized: "Done [Row Steps]")
        case .inProgress: String(localized: "In progress [Row Steps]")
        case .pending: String(localized: "Pending [Row Steps]")
        case .skipped: String(localized: "Skipped [Row Steps]")
        case .failed: String(localized: "Failed [Row Steps]")
        }
    }
}
