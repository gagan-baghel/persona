import Foundation
import Testing
@testable import Persona
import PersonaWire

/// By Due Date on the To-dos list (#19376, `TodoDueSections.swift`): the board's due buckets read beside the list, a
/// missing or broken one never losing it; the buckets joined to the rows in the hub's order; the grouping offered and
/// kept only with them; the store holding the last read's; and when the list is read again at the hub's boundary.
@MainActor
struct TodoDueGroupsTests {
    private static let list = """
    {"todos":[{"id":"a","title":"Late"},{"id":"b","title":"Today"},{"id":"c","title":"Undated"},
              {"id":"d","title":"Done","done_at":"2026-12-05T08:00:00Z"}],
     "board":{"status_groups":[],"direction_groups":[],"sidebar_tree":[],
       "due":{"groups":[{"key":"overdue","total_count":1,"visible_count":1,"todo_ids":["a"]},
                        {"key":"due_today","total_count":1,"visible_count":1,"todo_ids":["b"]},
                        {"key":"later","total_count":1,"visible_count":1,"todo_ids":["c"]}],
              "next_boundary":"2026-12-06T00:00:00+08:00","zone":"Asia/Shanghai"}}}
    """

    // MARK: Reading

    @Test func theListCarriesTheBoardsDueBuckets() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/todos", json: Self.list)
        let page = try await hub.client.todos(etag: nil)
        #expect(page.list?.map(\.id) == ["a", "b", "c", "d"])
        let due = try #require(page.due)
        #expect(due.groups.map(\.key) == [.overdue, .dueToday, .later])
        #expect(due.groups.map { $0.todoIds.map(\.rawValue) } == [["a"], ["b"], ["c"]])
        #expect(due.groups.map(\.totalCount) == [1, 1, 1])
        #expect(due.nextBoundary == "2026-12-06T00:00:00+08:00" && due.zone == "Asia/Shanghai")
        // The list's older read, without the tag, still reads the rows.
        let rows = try await hub.client.todos()
        #expect(rows.map(\.id) == ["a", "b", "c", "d"])
    }

    /// An older hub sends no board, or a board without `due`; a board or a `due` that does not decode, or one naming no
    /// bucket this build knows, is none too. The rows always stay.
    @Test(arguments: [
        #"{"todos":[{"id":"a","title":"A"}]}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":{"status_groups":[]}}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":null}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":[1,2]}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":{"due":"soon"}}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":{"due":{"groups":"all"}}}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":{"due":{"groups":[]}}}"#,
        #"{"todos":[{"id":"a","title":"A"}],"board":{"due":{"groups":[{"key":"next_week","todo_ids":["a"]}]}}}"#,
    ])
    func aMissingOrBrokenDueIsNoneAndTheListStays(_ json: String) async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/todos", json: json)
        let page = try await hub.client.todos(etag: nil)
        #expect(page.list?.map(\.id) == ["a"])
        #expect(page.due == nil)
    }

    /// The store keeps the last read's buckets: a 304 applies them again, a read without them has none, and another
    /// hub's are forgotten.
    @Test func theStoreHoldsTheBucketsOfTheLastRead() async {
        let due = TodoBoardDue(groups: [TodoBoardDueGroup(key: .overdue, totalCount: 1, visibleCount: 1, todoIds: [TodoID("a")])],
                               nextBoundary: "2026-12-06T00:00:00+08:00")
        let rows = [TodoItem(id: "a", title: "A")]
        var answers = [TodosPage(list: rows, due: due, etag: "t1"), TodosPage(list: nil, etag: "t1"),
                       TodosPage(list: rows, etag: "t2"), TodosPage(list: rows, due: due, etag: "t3")]
        let store = TodoStore(cachedTodos: [], cacheWriter: nil, hubListChanged: {}, read: { _, _ in answers.removeFirst() })
        defer { store.forget() }
        let api = FakeHub().client
        #expect(store.due == nil, "none until the list is read")
        await store.refresh(api: api)
        #expect(store.due == due)
        await store.refresh(api: api)
        #expect(store.due == due, "a 304: the buckets of the tagged list stand")
        await store.refresh(api: api)
        #expect(store.due == nil, "a list without them: none")
        await store.refresh(api: api)
        #expect(store.due == due)
        store.forget()
        #expect(store.due == nil, "another hub: the last one's are gone")
    }

    // MARK: Joining

    /// The hub's buckets in its order, its rows in its order: an id not loaded and one already drawn skipped, an empty
    /// bucket and one this build does not know left out; the hub's numbers until the page narrows the list.
    @Test func theBucketsAreTheHubsJoinedToTheRowsShown() {
        let rows = [TodoItem(id: "a", title: "A"), TodoItem(id: "b", title: "B"),
                    TodoItem(id: "c", title: "C", dueDate: "2026-12-04"), TodoItem(id: "d", title: "D")]
        let due = TodoBoardDue(groups: [
            TodoBoardDueGroup(key: .overdue, totalCount: 3, visibleCount: 3, todoIds: [TodoID("c"), TodoID("gone"), TodoID("a")]),
            TodoBoardDueGroup(key: .dueToday, totalCount: 0, visibleCount: 0, todoIds: []),
            TodoBoardDueGroup(key: .unknown("next_week"), totalCount: 1, visibleCount: 1, todoIds: [TodoID("d")]),
            TodoBoardDueGroup(key: .later, totalCount: 2, visibleCount: 2, todoIds: [TodoID("b"), TodoID("a")]),
        ])
        let shown = Dictionary(uniqueKeysWithValues: rows.map { ($0.id, $0) })

        let all = TodoDueGroups.sections(due, shown: shown, narrowed: false)
        #expect(all.map(\.key) == [.overdue, .later])
        #expect(all.map { $0.todos.map(\.id) } == [["c", "a"], ["b"]])
        #expect(all.map(\.count) == [3, 2], "the hub's numbers while nothing narrows the list")

        let searched = TodoDueGroups.sections(due, shown: shown.filter { $0.key != "c" }, narrowed: true)
        #expect(searched.map { $0.todos.map(\.id) } == [["a"], ["b"]])
        #expect(searched.map(\.count) == [1, 1], "a search counts the rows it shows")

        // No Due Date leaves c out: the filter narrows the buckets as it does the status sections.
        let filtered = TodoDueGroups.sections(due, searched: rows, filter: .noDue, narrowed: false, now: Date(),
                                              calendar: TodoCalendar.userCalendar)
        #expect(filtered.map { $0.todos.map(\.id) } == [["a"], ["b"]])
        #expect(filtered.map(\.count) == [1, 1])

        #expect(TodoDueGroups.sections(due, shown: [:], narrowed: false).isEmpty, "nothing loaded: no bucket is drawn")
    }

    // MARK: The grouping

    @Test func byDueDateIsOfferedAndShownOnlyWithTheBuckets() {
        #expect(TodosGrouping(rawValue: "due") == .due, "`-todos.grouping due`")
        #expect(TodosGrouping.offered(hasTree: false, hasDue: true) == [.status, .due, .project])
        #expect(TodosGrouping.offered(hasTree: true, hasDue: true) == [.status, .due, .project, .direction])
        #expect(TodosGrouping.offered(hasTree: true, hasDue: false) == [.status, .project, .direction])
        #expect(TodosGrouping.resolved(.due, hasTree: true, hasDue: false) == .status,
                "kept from a hub that sent them: an older hub, or before the list is read, shows Status")
        #expect(TodosGrouping.resolved(.due, hasTree: false, hasDue: true) == .due)
        #expect(TodosGrouping.resolved(.direction, hasTree: false, hasDue: true) == .status)
        #expect(TodosGrouping.resolved(.status, hasTree: false, hasDue: true) == .status)
    }

    // MARK: Reading again at the boundary

    @Test func theBoundaryIsTheHubsMoment() throws {
        let at = try #require(TodoDueGroups.moment("2026-12-06T00:00:00+08:00"))
        #expect(at == Date(timeIntervalSince1970: 1_796_486_400), "midnight in Shanghai is 16:00 UTC the day before")
        #expect(TodoDueGroups.moment("2026-12-05T16:00:00.000000000Z") == at, "Go's fractional seconds")
        #expect(TodoDueGroups.moment(nil) == nil)
        #expect(TodoDueGroups.moment("") == nil)
        #expect(TodoDueGroups.moment("tomorrow") == nil)
    }

    /// A second past the boundary; a boundary days away in steps; one already past (the page came back after it) at
    /// once, and a minute later after each read that did not move it.
    @Test func theListIsReadAgainASecondAfterTheBoundary() throws {
        let at = try #require(TodoDueGroups.moment("2026-12-06T00:00:00+08:00"))
        #expect(TodoDueGroups.wait(until: at, now: at.addingTimeInterval(-90), tried: 0) == 91)
        #expect(TodoDueGroups.wait(until: at, now: at.addingTimeInterval(-3 * 86_400), tried: 0) == TodoDueGroups.step)
        #expect(TodoDueGroups.wait(until: at, now: at.addingTimeInterval(5), tried: 0) == TodoDueGroups.grace)
        #expect(TodoDueGroups.wait(until: at, now: at.addingTimeInterval(1), tried: 1) == TodoDueGroups.retry)
        #expect(TodoDueGroups.grace == 1 && TodoDueGroups.retry == 60 && TodoDueGroups.tries == 3)
    }
}
