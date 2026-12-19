import Foundation
import Testing
@testable import Persona

/// Selecting several to-dos and acting on them together (#23288): the picks, what each action does to which to-dos, and
/// the Undo windows (`TodoBulk.swift`).
@MainActor @Suite struct TodoBulkTests {
    private typealias Due = APIClient.TodoPlanChange.Due

    private static var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        c.firstWeekday = 2 // Monday
        return c
    }

    /// 2026-12-05 (a Saturday) 10:30 in Shanghai.
    private static let now: Date = calendar.date(from: DateComponents(year: 2026, month: 12, day: 5, hour: 10, minute: 30))!

    private static func day(_ d: Int, hour: Int = 0, minute: Int = 0) -> Date {
        calendar.date(from: DateComponents(year: 2026, month: 12, day: d, hour: hour, minute: minute))!
    }

    // MARK: Picks

    @Test func selectFromARowStartsWithThatRowAndTheMenusSelectWithNone() {
        #expect(TodoPicks("a").ids == ["a"])
        #expect(TodoPicks().ids.isEmpty)
    }

    @Test func aTapPicksAndASecondTapUnpicks() {
        var picks = TodoPicks("a")
        picks.toggle("b")
        picks.toggle("c")
        #expect(picks.ids == ["a", "b", "c"])
        picks.toggle("a")
        #expect(picks.ids == ["b", "c"])
        #expect(!picks.has("a"))
        #expect(picks.has("b"))
    }

    @Test func theBarActsOnlyOnPickedRowsTheListStillShowsInItsOrder() {
        var picks = TodoPicks("c")
        picks.toggle("a")
        picks.toggle("gone")
        let shown = [TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"), TodoItem(id: "c", title: "C")]
        #expect(picks.chosen(shown).map(\.id) == ["a", "c"])
        #expect(TodoPicks().chosen(shown).isEmpty)
    }

    // MARK: Plans

    @Test func completeTakesOpenRowsAndLeavesConcernsAndClosedOnes() {
        let todos = [TodoItem(id: "open", title: "Open"),
                     TodoItem(id: "closed", title: "Closed", doneAt: Self.now),
                     TodoItem(id: "concern", title: "Concern", kind: "concern"),
                     TodoItem(id: "failed", title: "Failed", doneAt: Self.now, startError: "boom")]
        // the row's tick reads a failed start as open (`checksAsOpen`): it is closed for good
        let plan = TodoBulkPlan.completing(todos) { $0.doneAt == nil || $0.startError != nil }
        #expect(plan.todos.map(\.id) == ["open", "failed"])
        #expect(plan.concerns == 1)
    }

    @Test func aNewDayKeepsATimedToDosTimeAndMakesTheOthersDueThatDay() throws {
        let timed = TodoItem(id: "t", title: "Timed", dueAt: Self.day(3, hour: 16, minute: 45))
        let dated = TodoItem(id: "d", title: "Dated", dueDate: "2026-12-01")
        let none = TodoItem(id: "n", title: "None")
        let target = Self.day(9, hour: 13) // any moment of the day
        #expect(TodoBulkPlan.due(timed, on: target, calendar: Self.calendar) == Due.at(Self.day(9, hour: 16, minute: 45)))
        #expect(TodoBulkPlan.due(dated, on: target, calendar: Self.calendar) == Due.day("2026-12-09"))
        #expect(TodoBulkPlan.due(none, on: target, calendar: Self.calendar) == Due.day("2026-12-09"))
    }

    @Test func aToDoAlreadyDueThenOrWithoutADateToRemoveIsLeftAlone() {
        let dated = TodoItem(id: "d", title: "Dated", dueDate: "2026-12-09")
        let timed = TodoItem(id: "t", title: "Timed", dueAt: Self.day(9, hour: 8))
        let none = TodoItem(id: "n", title: "None")
        #expect(TodoBulkPlan.due(dated, on: Self.day(9), calendar: Self.calendar) == nil)
        #expect(TodoBulkPlan.due(timed, on: Self.day(9, hour: 20), calendar: Self.calendar) == nil)
        #expect(TodoBulkPlan.due(none, on: nil, calendar: Self.calendar) == nil)
        #expect(TodoBulkPlan.due(dated, on: nil, calendar: Self.calendar) == Due.none)
        #expect(TodoBulkPlan.due(timed, on: nil, calendar: Self.calendar) == Due.none)
    }

    @Test func theQuickDaysAreTodayTomorrowAndNextWeeksFirstDay() {
        let days = TodoBulkPlan.quickDays(now: Self.now, calendar: Self.calendar)
        #expect(days.today == Self.day(5))
        #expect(days.tomorrow == Self.day(6))
        #expect(days.nextWeek == Self.day(7)) // Monday-first: Saturday the 5th's next week starts Monday the 7th
        var sunday = Self.calendar
        sunday.firstWeekday = 1
        #expect(TodoBulkPlan.quickDays(now: Self.now, calendar: sunday).nextWeek == Self.day(6))
    }

    // MARK: Actions and Undo

    /// A fake list and hub for `TodoBulkActions`.
    @MainActor private final class Fake {
        var todos: [String: TodoItem] = [:]
        var calls: [String] = []
        var toasts: [Toast] = []
        var reported: [String] = []
        var hub: String? = "home"
        var refuse: Set<String> = []

        func deps() -> TodoBulkActions.Deps {
            TodoBulkActions.Deps(
                setDone: { [self] todo, done, failed in
                    calls.append("\(done ? "close" : "reopen") \(todo.id)")
                    let refused = refuse.contains(todo.id)
                    if !refused { todos[todo.id]?.doneAt = done ? Date() : nil }
                    return Task { @MainActor in
                        if refused { failed(APIError(status: 409, message: "no \(todo.id)")) }
                        return !refused
                    }
                },
                reschedule: { [self] id, due in
                    calls.append("move \(id) \(due)")
                    todos[id] = todos[id].map { TodoCalendar.moved($0, to: due) }
                    return Task { true }
                },
                delete: { [self] id in
                    calls.append("delete \(id)")
                    if refuse.contains(id) { throw APIError(status: 409, message: "no \(id)") }
                    todos[id] = nil
                },
                current: { [self] in todos[$0] },
                toast: { [self] in toasts.append($0) },
                report: { [self] in reported.append($0.localizedDescription) },
                hub: { [self] in hub },
                undoWindow: { .zero },
                sleep: { _ in })
        }

        func add(_ items: TodoItem...) { for t in items { todos[t.id] = t } }
    }

    /// Lets the tasks a write or an Undo started run to their end.
    private func settle() async {
        for _ in 0..<20 { await Task.yield() }
    }

    @Test func completeClosesEachAtOnceAndUndoReopensThoseStillClosed() async throws {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"))
        let actions = TodoBulkActions(deps: fake.deps())
        actions.complete([fake.todos["a"]!, fake.todos["b"]!], concerns: 0)
        #expect(fake.calls == ["close a", "close b"])
        #expect(fake.todos["a"]?.doneAt != nil && fake.todos["b"]?.doneAt != nil)
        let toast = try #require(fake.toasts.last)
        #expect(toast.message.contains("2"))
        // b was reopened elsewhere meanwhile: Undo leaves it
        fake.todos["b"]?.doneAt = nil
        toast.action?.run()
        await settle()
        #expect(fake.calls == ["close a", "close b", "reopen a"])
        #expect(fake.todos["a"]?.doneAt == nil)
    }

    @Test func aRefusedCompleteIsSaidOnceAndUndoDoesNotReopenIt() async {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"))
        fake.refuse = ["b"]
        let actions = TodoBulkActions(deps: fake.deps())
        actions.complete([fake.todos["a"]!, fake.todos["b"]!], concerns: 0)
        await settle()
        #expect(fake.reported.count == 1)
        #expect(fake.reported.first?.contains("no b") == true)
        fake.toasts.first?.action?.run()
        await settle()
        #expect(fake.calls == ["close a", "close b", "reopen a"])
    }

    @Test func onlyConcernsPickedSaysWhyAndSendsNothing() {
        let fake = Fake()
        let actions = TodoBulkActions(deps: fake.deps())
        actions.complete([], concerns: 2)
        #expect(fake.calls.isEmpty)
        #expect(fake.toasts.count == 1)
        #expect(fake.toasts.allSatisfy { $0.action == nil }, "Undo on a toast that changed nothing")
    }

    @Test func undoAfterAnotherHubIsShownSendsNothing() async {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"))
        let actions = TodoBulkActions(deps: fake.deps())
        actions.complete([fake.todos["a"]!], concerns: 0)
        fake.hub = "office"
        fake.toasts.last?.action?.run()
        await settle()
        #expect(fake.calls == ["close a"])
    }

    @Test func changeDateMovesEachOnceAndUndoMovesThemBack() async {
        let fake = Fake()
        fake.add(TodoItem(id: "timed", title: "Timed", dueAt: Self.day(3, hour: 16)),
                 TodoItem(id: "none", title: "None"),
                 TodoItem(id: "there", title: "There", dueDate: "2026-12-09"))
        let actions = TodoBulkActions(deps: fake.deps())
        let moved = actions.changeDue(["timed", "none", "there"].map { fake.todos[$0]! }, to: Self.day(9), calendar: Self.calendar)
        #expect(moved == 2)
        #expect(fake.todos["timed"]?.dueAt == Self.day(9, hour: 16))
        #expect(fake.todos["none"]?.dueDate == "2026-12-09")
        #expect(fake.calls.count == 2)
        fake.toasts.last?.action?.run()
        await settle()
        #expect(fake.todos["timed"]?.dueAt == Self.day(3, hour: 16))
        #expect(fake.todos["none"]?.dueDate == nil && fake.todos["none"]?.dueAt == nil)
        #expect(fake.todos["there"]?.dueDate == "2026-12-09")
    }

    @Test func changeDateToWhereTheyAreAlreadySendsNothing() {
        let fake = Fake()
        fake.add(TodoItem(id: "n", title: "None"))
        let actions = TodoBulkActions(deps: fake.deps())
        #expect(actions.changeDue([fake.todos["n"]!], to: nil, calendar: Self.calendar) == 0)
        #expect(fake.calls.isEmpty)
        #expect(fake.toasts.isEmpty)
    }

    @Test func deleteHidesTheRowsAtOnceAndSendsOnlyOnceTheToastIsGone() async throws {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"))
        let actions = TodoBulkActions(deps: fake.deps())
        let deleting = Task { await actions.delete([fake.todos["a"]!, fake.todos["b"]!]) }
        await settle()
        #expect(actions.holding == ["a", "b"])
        #expect(fake.calls.isEmpty, "a DELETE went before Undo's time was over")
        let toast = try #require(fake.toasts.last)
        #expect(toast.message.contains("2"))
        toast.onDismiss?()
        await deleting.value
        #expect(fake.calls == ["delete a", "delete b"])
        #expect(actions.holding.isEmpty)
        #expect(fake.todos.isEmpty)
    }

    @Test func undoOnADeleteBringsTheRowsBackAndSendsNothing() async throws {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"))
        let actions = TodoBulkActions(deps: fake.deps())
        let deleting = Task { await actions.delete([fake.todos["a"]!]) }
        await settle()
        let toast = try #require(fake.toasts.last)
        toast.action?.run()
        #expect(actions.holding.isEmpty)
        toast.onDismiss?()
        await deleting.value
        #expect(fake.calls.isEmpty)
        #expect(fake.todos["a"] != nil)
    }

    @Test func aRefusedDeleteComesBackAndIsSaid() async {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"))
        fake.refuse = ["b"]
        let actions = TodoBulkActions(deps: fake.deps())
        let deleting = Task { await actions.delete([fake.todos["a"]!, fake.todos["b"]!]) }
        await settle()
        fake.toasts.last?.onDismiss?()
        await deleting.value
        #expect(fake.todos["a"] == nil)
        #expect(fake.todos["b"] != nil)
        #expect(actions.holding.isEmpty)
        #expect(fake.reported.count == 1)
    }

    @Test func aDeleteHeldWhileAnotherHubIsShownIsNotSent() async {
        let fake = Fake()
        fake.add(TodoItem(id: "a", title: "A"))
        let actions = TodoBulkActions(deps: fake.deps())
        let deleting = Task { await actions.delete([fake.todos["a"]!]) }
        await settle()
        fake.hub = "office"
        fake.toasts.last?.onDismiss?()
        await deleting.value
        #expect(fake.calls.isEmpty)
        #expect(actions.holding.isEmpty)
    }
}
