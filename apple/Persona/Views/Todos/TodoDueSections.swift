import PersonaWire
import SwiftUI

// By Due Date (#19376, docs/protocol/protocol.md "Due buckets on the to-do board (#19376)"): the hub's due buckets for
// the open to-dos (`board.due`), drawn as they come. The hub decides which bucket each to-do is in, their order and
// their counts, in the owner's time zone; the app only joins its ids to the rows the page shows, and reads the list
// again when the hub says the buckets next change. The web's twin is web/src/features/todos/due-groups.ts.

/// The due buckets as the To-dos list draws them, and when it reads them again.
nonisolated enum TodoDueGroups {
    /// One bucket as the list draws it: the to-dos of it the page shows, in the hub's order, and the number its title
    /// shows.
    nonisolated struct Section: Identifiable, Equatable, Sendable {
        var key: TodoBoardDueKey
        var todos: [TodoItem]
        var count: Int
        var id: String { key.rawValue }
    }

    /// The hub's buckets joined to the rows the page shows (`shown`, by id), with no bucketing or ordering of its own:
    /// in the hub's order, an id the page does not show (not loaded, searched or filtered out) or already drawn
    /// skipped, a bucket this build does not know and one with no rows left out. Its number is the hub's `total_count`
    /// while the page narrows nothing, else the rows it shows, as the status sections count (`narrowed`).
    static func sections(_ due: TodoBoardDue, shown: [String: TodoItem], narrowed: Bool) -> [Section] {
        var drawn: Set<String> = []
        return due.groups.compactMap { group -> Section? in
            guard TodoBoardDueKey.all.contains(group.key) else { return nil }
            let todos = group.todoIds.compactMap { id -> TodoItem? in
                guard let todo = shown[id.rawValue], drawn.insert(id.rawValue).inserted else { return nil }
                return todo
            }
            guard !todos.isEmpty else { return nil }
            return Section(key: group.key, todos: todos, count: narrowed ? todos.count : group.totalCount)
        }
    }

    /// `sections` of the page's to-dos: `searched` (what its scope and search leave) under its due-date `filter` at
    /// `now`, as the status sections take them (`TodoListLogic.list`). `narrowed`: the scope or the search left some
    /// out; a filter other than All narrows too.
    static func sections(_ due: TodoBoardDue, searched: [TodoItem], filter: TodoListFilter, narrowed: Bool, now: Date,
                         calendar: Calendar) -> [Section] {
        var shown: [String: TodoItem] = [:]
        for todo in searched where TodoListLogic.matches(todo, filter, now: now, calendar: calendar) { shown[todo.id] = todo }
        return sections(due, shown: shown, narrowed: narrowed || filter != .all)
    }

    /// Each shown to-do's place by status (`result`'s triage), which its row reads as the status sections' rows do.
    static func triage(_ result: TodoTriageResult) -> [String: TodoTriage] {
        result.sections.values.joined().reduce(into: [String: TodoTriage]()) { all, group in
            all.merge(group.triage) { first, _ in first }
        }
    }

    /// A bucket's title: the web's words (`todos.due_group_*`).
    static func title(_ key: TodoBoardDueKey) -> String {
        switch key {
        case .overdue: String(localized: "Overdue [Due Groups]")
        case .dueToday: String(localized: "Today [To-dos Due]")
        case .later: String(localized: "Later [Due Groups]")
        case .unknown: ""
        }
    }

    // MARK: Reading again at the boundary

    /// How long after the hub's boundary the list is read, so the hub's clock has passed it too.
    static let grace: TimeInterval = 1
    /// A boundary a read did not move (this device's clock runs ahead of the hub's): read again this much later.
    static let retry: TimeInterval = 60
    /// How many reads one boundary gets.
    static let tries = 3
    /// A boundary days away is waited for in steps no longer than this, each looking at the clock again.
    static let step: TimeInterval = 6 * 3600

    /// The moment `next_boundary` (RFC 3339, in the owner's offset) names; nil for none or one that does not parse.
    static func moment(_ boundary: String?) -> Date? {
        boundary.flatMap { JSON.parseDate($0) }
    }

    /// How long to wait at `now` before looking at `at` again: a `step` while it is further away than that, else until a
    /// `grace` past it; once it has passed, `grace` before the first read (the page came back after it) and `retry`
    /// after each read that did not move it (`tried`).
    static func wait(until at: Date, now: Date, tried: Int) -> TimeInterval {
        let left = at.timeIntervalSince(now)
        if left > step { return step }
        if left > 0 { return left + grace }
        return tried == 0 ? grace : retry
    }
}

/// By Due Date's sections (#19376): each bucket headed by its title and number, its to-dos in the hub's order drawn by
/// `row`, the page's own row (tick, swipes and menu included).
struct TodoDueSections<Row: View>: View {
    private let sections: [TodoDueGroups.Section]
    private let row: (TodoItem) -> Row

    init(sections: [TodoDueGroups.Section], @ViewBuilder row: @escaping (TodoItem) -> Row) {
        self.sections = sections
        self.row = row
    }

    var body: some View {
        ForEach(sections) { section in
            Section {
                ForEach(section.todos) { todo in row(todo) }
            } header: {
                TodoDueHeader(key: section.key, count: section.count)
            }
            .listSectionSpacing(.compact)
        }
    }
}

/// A bucket's header, as the status sections' (`SectionHeader`: the title and a `CountBadge`): Overdue's title and number
/// in the red a row's overdue due date is drawn in (`TodoPlanLine`), Today's and Later's plain. Personal To-dos' due
/// sections draw it too (#24893).
struct TodoDueHeader: View {
    var key: TodoBoardDueKey
    var count: Int

    var body: some View {
        Group {
            if key == .overdue {
                SectionHeader(title: TodoDueGroups.title(key), count: count,
                              tone: StatusTone(dot: Theme.danger, text: Theme.danger))
                    .foregroundStyle(Theme.danger)
            } else {
                SectionHeader(title: TodoDueGroups.title(key), count: count, tone: StatusPalette.idle)
            }
        }
        .font(Theme.Font.sectionHeader)
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
        .accessibilityIdentifier("todos.due.\(key.rawValue)")
    }
}

/// Reads the list again a `TodoDueGroups.grace` after `boundary` (the hub's `due.next_boundary`) while the page is in
/// front and the scene active, so a to-do moves from Today to Overdue, or from Later to Today at midnight, without a
/// pull to refresh. A read that brings a new boundary starts the wait again; one that does not is tried again up to
/// `TodoDueGroups.tries` times. The wait ends with the page (P9); nil waits for nothing.
private struct TodoDueBoundaryRead: ViewModifier {
    var boundary: String?
    var read: @MainActor () async -> Void

    func body(content: Content) -> some View {
        content.tabActiveTask(id: boundary ?? "") {
            guard let at = TodoDueGroups.moment(boundary) else { return }
            var tried = 0
            while tried < TodoDueGroups.tries {
                do {
                    try await Task.sleep(for: .seconds(TodoDueGroups.wait(until: at, now: Date(), tried: tried)))
                } catch {
                    return
                }
                guard Date() >= at else { continue } // a step of a long wait
                await read()
                tried += 1
            }
        }
    }
}

extension View {
    /// By Due Date's read at the hub's next due boundary (`TodoDueBoundaryRead`).
    func todoDueBoundaryRead(_ boundary: String?, read: @escaping @MainActor () async -> Void) -> some View {
        modifier(TodoDueBoundaryRead(boundary: boundary, read: read))
    }
}
