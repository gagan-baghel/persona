import Foundation
import Observation
#if os(iOS)
import UIKit
#endif

// Selecting several to-dos in the To-dos list and acting on them together (#23288; the web's #21999 / #22000, whose touch
// keeps the long press and the Select button): which rows are picked, what each of the bar's actions does to which of
// them, and their Undo. The list (`TodosView`) draws it; every write is one the row already makes for one to-do.

/// The rows picked while the list is selecting; the list keeps none while it is not.
nonisolated struct TodoPicks: Equatable, Sendable {
    private(set) var ids: Set<String>

    /// Selecting starts with the row whose menu said Select picked, or with none (the page's Select).
    init(_ first: String? = nil) {
        ids = first.map { [$0] } ?? []
    }

    func has(_ id: String) -> Bool { ids.contains(id) }

    /// A tap on a row while selecting: picks it, or unpicks it.
    mutating func toggle(_ id: String) {
        if ids.remove(id) == nil { ids.insert(id) }
    }

    /// What the bar acts on: the picked ones among the to-dos the list shows, in their order. One deleted elsewhere, or
    /// left out by a search typed since, drops out, so nothing out of sight is acted on.
    func chosen(_ shown: [TodoItem]) -> [TodoItem] {
        ids.isEmpty ? [] : shown.filter { ids.contains($0.id) }
    }
}

/// What each of the bar's actions does to the picked to-dos, as the web's bar does it (`useTodoBulk`).
nonisolated enum TodoBulkPlan {
    /// Complete: the open ones, as each row's tick reads it (`TodoTriageLogic.checksAsOpen`), and not a concern, which
    /// only its report closes; `concerns` counts those left out so the list can say why. A closed one stays as it is.
    static func completing(_ todos: [TodoItem], isOpen: (TodoItem) -> Bool) -> (todos: [TodoItem], concerns: Int) {
        let open = todos.filter(isOpen)
        let concerns = open.filter(\.isConcern)
        return (open.filter { !$0.isConcern }, concerns.count)
    }

    /// Change Date to `day` (nil: No Due Date): what `todo`'s due becomes, as the web's `duePatch` moves it. Due at a
    /// time, it keeps that time on the new day; due on a day, or not due, it is due on that day. nil: it stays as it is
    /// (due then already, or without a date to remove).
    static func due(_ todo: TodoItem, on day: Date?, calendar: Calendar) -> APIClient.TodoPlanChange.Due? {
        guard let day else { return todo.dueAt == nil && todo.dueDate == nil ? nil : APIClient.TodoPlanChange.Due.none }
        let to: APIClient.TodoPlanChange.Due
        if let at = todo.dueAt {
            let time = calendar.dateComponents([.hour, .minute], from: at)
            guard let moved = calendar.date(bySettingHour: time.hour ?? 0, minute: time.minute ?? 0, second: 0,
                                            of: calendar.startOfDay(for: day)) else { return nil }
            to = .at(moved)
        } else {
            to = .day(TodosLogic.dayKey(day, calendar: calendar))
        }
        return to == TodoCalendar.due(of: todo) ? nil : to
    }

    /// Change Date's quick days (the web's `dueChoices`): today, tomorrow, and next week's first day by `calendar`'s
    /// first weekday.
    static func quickDays(now: Date, calendar: Calendar) -> (today: Date, tomorrow: Date, nextWeek: Date) {
        let today = calendar.startOfDay(for: now)
        let tomorrow = calendar.date(byAdding: .day, value: 1, to: today) ?? today
        let week = calendar.dateInterval(of: .weekOfYear, for: now)?.start ?? today
        return (today, tomorrow, calendar.date(byAdding: .day, value: 7, to: week) ?? tomorrow)
    }
}

/// The bar's writes and their Undo (#23288). Complete and Change Date are drawn at once and sent at once, as a row's tick
/// and the calendar's move are, and Undo takes them back with the reverse write. Delete has no reverse (nothing undeletes
/// a to-do on the hub): the rows leave the list at once and their DELETEs wait on this device until the Undo toast is
/// gone and its window (`Theme.Motion.todoUndo`, longer with VoiceOver or Switch Control) is over, so Undo sends nothing
/// (DESIGN_SYSTEM 4.4). Held in memory only: an app ended inside the window deletes nothing.
@MainActor @Observable
final class TodoBulkActions {
    static let shared = TodoBulkActions(deps: .live)

    struct Deps {
        /// Closes (true) or reopens a to-do, drawn at once (`TodoStore.toggleDone`); the task ends with whether it was saved.
        var setDone: @MainActor (_ todo: TodoItem, _ done: Bool, _ failed: @escaping @MainActor (Error) -> Void) -> Task<Bool, Never>
        /// Moves a to-do's due date, drawn at once (`TodoStore.reschedule`); a failure puts it back and says why.
        var reschedule: @MainActor (_ id: String, _ due: APIClient.TodoPlanChange.Due) -> Task<Bool, Never>
        var delete: @MainActor (_ id: String) async throws -> Void
        /// The to-do as the list has it now.
        var current: @MainActor (_ id: String) -> TodoItem?
        var toast: @MainActor (Toast) -> Void
        /// Why a write failed, once for the batch (`TodoStore.reportWriteFailure`).
        var report: @MainActor (Error) -> Void
        /// The hub-level group shown: an Undo or a held delete for another hub's to-dos sends nothing.
        var hub: @MainActor () -> String?
        /// How long Undo stays up and a delete waits.
        var undoWindow: @MainActor () -> Duration
        /// Waits until `deadline` (tests: at once).
        var sleep: @MainActor (_ deadline: ContinuousClock.Instant) async -> Void = { try? await ContinuousClock().sleep(until: $0) }

        static var live: Deps {
            Deps(setDone: { todo, done, failed in TodoStore.shared.toggleDone(todo, done: done, onFailure: failed) },
                 reschedule: { TodoStore.shared.reschedule($0, to: $1) },
                 delete: { try await TodoStore.shared.delete(id: $0) },
                 current: { TodoStore.shared.todo(id: $0) },
                 toast: { AppModel.shared.toast = $0 },
                 report: { TodoStore.reportWriteFailure($0) },
                 hub: { AppModel.shared.hub?.group },
                 undoWindow: { TodoBulkActions.assistive ? Theme.Motion.todoUndoAssistive : Theme.Motion.todoUndo })
        }
    }

    /// To-dos deleted in a batch whose Undo is still up, or whose DELETE is under way: the list leaves them out.
    private(set) var holding: Set<String> = []
    @ObservationIgnored private let deps: Deps

    init(deps: Deps) { self.deps = deps }

    /// VoiceOver or Switch Control is on: Undo takes longer to reach (HIG-005).
    static var assistive: Bool {
        #if os(iOS)
        UIAccessibility.isVoiceOverRunning || UIAccessibility.isSwitchControlRunning
        #else
        false
        #endif
    }

    /// Complete: closes `todos` at once, with "N to-dos completed · Undo". Undo reopens each one the hub closed that is
    /// still closed, as a row's Undo does (`TodoDoneUndo`). `concerns`: picked concerns left open, said in the toast.
    func complete(_ todos: [TodoItem], concerns: Int) {
        guard !todos.isEmpty else {
            if concerns > 0 { deps.toast(Toast(String(localized: "Concerns stay open until you report them."))) }
            return
        }
        let group = deps.hub()
        let failures = Failures()
        let writes = todos.map { todo in BulkWrite(id: todo.id, saved: deps.setDone(todo, true) { failures.add($0) }) }
        Haptics.success()
        let words = concerns > 0
            ? String(localized: "\(todos.count) to-dos completed. Concerns stay open until you report them.")
            : String(localized: "\(todos.count) to-dos completed")
        deps.toast(Toast(words, style: .success, action: Toast.Action(title: String(localized: "Undo")) { [weak self] in
            self?.reopen(writes, on: group)
        }, duration: deps.undoWindow()))
        Task { [weak self] in await self?.report(failures, after: writes) }
    }

    /// Says why the batch's last failed write failed, once all of them answered.
    private func report(_ failures: Failures, after writes: [BulkWrite]) async {
        for write in writes { _ = await write.saved.value }
        if let last = failures.last { deps.report(last) }
    }

    private func reopen(_ writes: [BulkWrite], on group: String?) {
        Task { [weak self] in
            for write in writes {
                guard await write.saved.value, let self, deps.hub() == group,
                      let now = deps.current(write.id), now.doneAt != nil else { continue }
                _ = deps.setDone(now, false) { [weak self] in self?.deps.report($0) }
            }
        }
    }

    /// Change Date: moves each of `todos` to `day` (nil: No Due Date) as `TodoBulkPlan.due` says, with "Due date changed
    /// on N to-dos · Undo"; Undo moves each one that was saved back to where it was, as the calendar's move does
    /// (`TodoCalendarMove`). Returns how many it moved (none: all were there already).
    @discardableResult
    func changeDue(_ todos: [TodoItem], to day: Date?, calendar: Calendar) -> Int {
        let moves = todos.compactMap { todo in
            TodoBulkPlan.due(todo, on: day, calendar: calendar).map { (id: todo.id, back: TodoCalendar.due(of: todo), to: $0) }
        }
        guard !moves.isEmpty else { return 0 }
        let group = deps.hub()
        let saves = moves.map { move in BulkWrite(id: move.id, saved: deps.reschedule(move.id, move.to), back: move.back) }
        Haptics.success()
        let words = day == nil ? String(localized: "Due date removed from \(moves.count) to-dos")
            : String(localized: "Due date changed on \(moves.count) to-dos")
        deps.toast(Toast(words, style: .success, action: Toast.Action(title: String(localized: "Undo")) { [weak self] in
            self?.moveBack(saves, on: group)
        }, duration: deps.undoWindow()))
        return moves.count
    }

    private func moveBack(_ saves: [BulkWrite], on group: String?) {
        Task { [weak self] in
            for save in saves {
                guard await save.saved.value, let self, deps.hub() == group, deps.current(save.id) != nil,
                      let back = save.back else { continue }
                _ = deps.reschedule(save.id, back)
            }
        }
    }

    /// Delete, once its confirmation said what goes: `todos` leave the list at once, with "N to-dos deleted · Undo". Their
    /// DELETEs go once the toast is gone and the window is over (a toast that replaces it ends it sooner, never the
    /// window), unless Undo took them back or another hub is shown by then (nothing is sent; that hub still has them). A
    /// refused one comes back, and the list says why.
    func delete(_ todos: [TodoItem]) async {
        let ids = todos.map(\.id).filter { !holding.contains($0) }
        guard !ids.isEmpty else { return }
        let group = deps.hub()
        let window = deps.undoWindow()
        let earliest = ContinuousClock.now.advanced(by: window)
        holding.formUnion(ids)
        Haptics.success()
        await withCheckedContinuation { (gone: CheckedContinuation<Void, Never>) in
            deps.toast(Toast(String(localized: "\(ids.count) to-dos deleted"), style: .success,
                             action: Toast.Action(title: String(localized: "Undo")) { [weak self] in
                self?.holding.subtract(ids)
            }, duration: window, onDismiss: { gone.resume() }))
        }
        let still = ids.filter(holding.contains)
        guard !still.isEmpty else { return }
        await deps.sleep(earliest)
        defer { holding.subtract(still) }
        guard deps.hub() == group else { return }
        // one after another: the rows are out of the list already, so nobody waits on them
        var failed: Error?
        for id in still {
            do { try await deps.delete(id) } catch { failed = error }
        }
        if let failed, !failed.isCancellation { deps.report(failed) }
    }
}

/// One write of a batch: its to-do, whether the hub saved it, and where a moved one was (for Undo).
private struct BulkWrite: Sendable {
    var id: String
    var saved: Task<Bool, Never>
    var back: APIClient.TodoPlanChange.Due? = nil
}

/// A batch's failed writes, said once when every write has answered: each failed row is already back as it was.
@MainActor private final class Failures {
    private(set) var last: Error?

    func add(_ error: Error) { last = error }
}
