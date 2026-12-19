import Foundation
import PersonaWire
import TasksKernel
import Testing
@testable import Persona

/// Task dependencies by title (#26928, the hub's and web's #26743 and #25039): the Tasks list's wait words, the task
/// page's Blocked by and Blocks, Add Blocker's choices, and a dispatched task with no Agent yet because it waits for
/// another task.
struct TaskDependenciesTests {
    // MARK: - The Tasks list's wait words

    /// A task waiting on other tasks is "Blocked by <title>" (one named, the rest counted); without names the hub's
    /// reason, then the kind's plain words, never "dependency" or an id.
    @Test func aWaitNamesTheTaskThatBlocksIt() {
        let one = CoreTaskWait(kind: .dependency, blockedBy: [CoreTaskPrerequisite(id: TaskID("todo_prep"), title: " Organize the test data ")])
        #expect(TasksKernelFormat.waitSummary(one) == String(localized: "Blocked by \("Organize the test data") [Tasks Kernel]"))

        let three = CoreTaskWait(kind: .dependency, reason: TaskWaitReason("Waiting for 3 prerequisites"), blockedBy: [
            CoreTaskPrerequisite(id: TaskID("a"), title: "Organize the test data"),
            CoreTaskPrerequisite(id: TaskID("b"), title: "Check the numbers"),
            CoreTaskPrerequisite(id: TaskID("c"), title: "Draft the summary"),
        ])
        let more = TasksKernelFormat.waitSummary(three)
        #expect(more == String(localized: "Blocked by \("Organize the test data") and \(2) more [Tasks Kernel]"))
        #expect(more?.contains("Organize the test data") == true && more?.contains("2") == true)

        // names the hub left empty do not count; its reason, then the kind's words, come next
        let unnamed = CoreTaskWait(kind: .dependency, reason: TaskWaitReason("Waiting for the deploy"),
                                   blockedBy: [CoreTaskPrerequisite(id: TaskID("hidden"), title: "  ")])
        #expect(TasksKernelFormat.waitSummary(unnamed) == "Waiting for the deploy")
        let bare = CoreTaskWait(kind: .dependency)
        #expect(TasksKernelFormat.waitSummary(bare) == String(localized: "Waiting on a prerequisite [Tasks Kernel]"))
        #expect(TasksKernelFormat.waitSummary(bare)?.contains("hidden") == false)
        #expect(TasksKernelFormat.waitSummary(nil) == nil)
    }

    /// The new words are in all three languages, the title and the count in place.
    @Test func theWaitWordsAreLocalizedInEveryLanguage() throws {
        let catalog = try Self.catalog()
        for key in ["Blocked by %@ [Tasks Kernel]", "Blocked by %@ and %lld more [Tasks Kernel]",
                    "Waiting on a prerequisite [Tasks Kernel]", "Waiting on a prerequisite [Task Handoff]",
                    "Waiting for %@ [Task Handoff]", "Waiting for %@ and %lld more [Task Handoff]",
                    "Blocked By [Task Blockers]", "Blocks [Task Blockers]", "Add Blocker [Task Blockers]",
                    "Mark as Done [Task Blockers]", "Remove [Task Blockers]"] {
            let languages = try #require(catalog[key]?["localizations"] as? [String: Any], "missing \(key)")
            #expect(Set(languages.keys) == ["en", "zh-Hans", "ja"], "\(key)")
        }
        #expect(catalog["Waiting on dependency [Tasks Kernel]"] == nil, "the internal word is gone")
    }

    // MARK: - The task page

    /// The page's gate records decode typed, a task blocker with its title and state; one this build cannot read is
    /// left out, and `blocks` lists the tasks waiting for this one.
    @Test func theTaskPageReadsBlockersAndWhatItBlocks() throws {
        let json = #"""
        {"task":{"id":"todo_report","manager":"assistant","title":"Generate the report","phase":"waiting",
                 "updated_at":"2026-12-09T05:00:00Z","notes":"","created_at":"2026-12-09T04:00:00Z","quiet":false,"agents":[],
                 "wait":{"kind":"dependency","blocked_by":[{"id":"todo_prep","title":"Organize the test data"}]}},
         "criteria":[],"rounds":[],"decisions":[],
         "gates":[
           {"id":"blk_1","kind":"todo_done","target":"todo_prep","state":"active","edge_epoch":1,
            "created_at":"2026-12-09T04:00:00Z","updated_at":"2026-12-09T04:00:00Z","target_title":"Organize the test data","target_status":"open"},
           {"id":"blk_2","kind":"pr_merged","target":"https://example.com/team/app/pull/42","state":"active","edge_epoch":1,
            "created_at":"2026-12-09T04:00:00Z","updated_at":"2026-12-09T04:00:00Z"},
           {"id":"blk_3","kind":"manual_wait","target":"Legal sign-off","state":"satisfied","edge_epoch":1,
            "created_at":"2026-12-09T04:00:00Z","updated_at":"2026-12-09T04:00:00Z"},
           {"id":"blk_4","kind":"later_kind","target":"x","state":"active"},
           {"kind":"todo_done"},
           {"id":"blk_5","kind":"todo_done","target":"todo_gone","state":"active","target_title":"  "}
         ],
         "blocks":[{"id":"todo_publish","title":"Publish the report"}]}
        """#
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let value = try decoder.singleValueContainer().decode(String.self)
            return try #require(JSON.parseDate(value))
        }
        let detail = try decoder.decode(CoreTaskDetail.self, from: Data(json.utf8))
        let gates = try #require(detail.gates)
        #expect(gates.map(\.id) == ["blk_1", "blk_2", "blk_3", "blk_4", "blk_5"])
        #expect(gates[0].kind == .todoDone && gates[0].targetTitle == "Organize the test data" && gates[0].targetStatus == .open)
        #expect(gates[1].kind == .pullRequest && gates[1].targetTitle == nil)
        #expect(gates[3].kind == .unknown("later_kind"))
        #expect(gates[4].targetTitle == nil, "a blank title is a task the reader cannot see")
        #expect(detail.activeGates.map(\.id) == ["blk_1", "blk_2", "blk_4", "blk_5"])
        #expect(detail.blocks == [CoreTaskDetail.Dependent(id: TaskID("todo_publish"), title: "Publish the report")])
        #expect(detail.task.summary.wait?.blockedBy?.first?.title == "Organize the test data")
    }

    /// A pull request reads as owner/repo#number; another link stays as written; only web links can be waited on.
    @Test func aPullRequestBlockerReadsByItsName() {
        #expect(CoreTaskBlockers.pullRequestName("https://example.com/team/app/pull/42") == "team/app#42")
        #expect(CoreTaskBlockers.pullRequestName("https://example.com/group/project/-/merge_requests/7") == "group/project#7")
        #expect(CoreTaskBlockers.pullRequestName(" https://example.com/notes ") == "https://example.com/notes")
        #expect(CoreTaskBlockers.pullRequestLink("https://example.com/team/app/pull/42") != nil)
        #expect(CoreTaskBlockers.pullRequestLink("example.com/team/app/pull/42") == nil)
        #expect(CoreTaskBlockers.pullRequestLink("ftp://example.com/x") == nil)
        #expect(CoreTaskBlockers.pullRequestLink("   ") == nil)
    }

    /// A blocking task's state is the Tasks page's word for it.
    @Test func aBlockingTasksStateReadsInPlainWords() {
        #expect(CoreTaskBlockers.statusTitle(.done) == String(localized: "Done [Tasks Kernel]"))
        #expect(CoreTaskBlockers.statusTitle(.cancelled) == String(localized: "Cancelled [Tasks Kernel]"))
        #expect(CoreTaskBlockers.statusTitle(.open) == String(localized: "Open [Task Blockers]"))
        #expect(CoreTaskBlockers.statusTitle(.unknown("later")) == CoreTaskBlockers.statusTitle(nil))
    }

    /// Add Blocker offers open tasks by title: narrowed as the owner types (case ignored), the hub's search results
    /// after the loaded ones, never this task or one already blocking it, each once.
    @Test func thePickerOffersOpenTasksByTitle() {
        func row(_ id: String, _ title: String) -> TaskSummary {
            TaskSummary(id: TaskID(id), manager: TaskManagerID("assistant"), title: TaskTitle(title), phase: .idle)
        }
        let loaded = [row("self", "Generate the report"), row("prep", "Organize the test data"),
                      row("check", "Check the numbers"), row("taken", "Draft the summary")]
        let excluded: Set<TaskID> = [TaskID("self"), TaskID("taken")]
        #expect(CoreTaskBlockers.candidates(loaded: loaded, query: "", excluding: excluded).map(\.id.rawValue) == ["prep", "check"])
        #expect(CoreTaskBlockers.candidates(loaded: loaded, query: "TEST", excluding: excluded).map(\.id.rawValue) == ["prep"])
        let found = [row("prep", "Organize the test data"), row("older", "Test the old export")]
        #expect(CoreTaskBlockers.candidates(loaded: loaded, found: found, query: "test", excluding: excluded)
            .map(\.id.rawValue) == ["prep", "older"])
        #expect(CoreTaskBlockers.candidates(loaded: loaded, query: "", excluding: [], limit: 2).count == 2)
        #expect(CoreTaskBlockers.Kind.allCases == [.task, .pullRequest, .manual])
    }

    // MARK: - A dispatched task waiting for a prerequisite

    /// The hub's `after` and `prerequisites` reach the plan task and the to-do, and plan edits never send them back.
    @Test func planTasksAndToDosReadTheirPrerequisites() throws {
        let raw = #"""
        {"title":"Generate the report","prompt":"Work","machine":"computer","cwd":"/example","todo_id":"report",
         "after":["prep"],"prerequisites":[{"todo_id":"prep","title":"Organize the test data","done":false}],
         "queue":{"key":"todo_blockers","reason":"Waiting for 1 prerequisite"}}
        """#
        let task = try JSONDecoder().decode(PlanTask.self, from: Data(raw.utf8))
        #expect(task.after == ["prep"])
        #expect(task.prerequisites == [TodoPrerequisite(todoID: "prep", title: "Organize the test data", done: false)])
        #expect(task.placementWait == nil, "a prerequisite is not a placement wait")
        let sent = try #require(String(data: JSONEncoder().encode(task), encoding: .utf8))
        #expect(!sent.contains("prerequisites") && !sent.contains("\"after\""))

        let todo = try JSONDecoder().decode(TodoItem.self, from: Data(#"""
        {"id":"report","title":"Generate the report","agents":[],"after":["prep"],
         "prerequisites":[{"todo_id":"prep","title":"Organize the test data","done":true},{"todo_id":"other"}]}
        """#.utf8))
        #expect(todo.prerequisites == [TodoPrerequisite(todoID: "prep", title: "Organize the test data", done: true),
                                       TodoPrerequisite(todoID: "other")])

        let p = TaskPlan(id: "plan", conversation: "main", tasks: [task], state: .started)
        let item = FeedItem(id: "feed", conversation: "main", at: .now, kind: .plan, ref: "plan", body: nil)
        let entry = try #require(DispatchedTasks.entries(for: item, plans: [p.id: p], titleOf: { _ in nil }, fallback: "Task")?.first)
        #expect(entry.prerequisites == task.prerequisites && entry.after == ["prep"])
    }

    /// Which prerequisites a task with no Agent still waits for: its to-do's read first, then `after` from an older
    /// hub, then its plan task's; done ones drop out, a title comes from the loaded to-do when the hub left it out,
    /// an id is never a title, and a closed task waits for nothing.
    @Test func aTaskWithNoAgentSaysWhichTasksItWaitsFor() {
        let prep = TodoItem(id: "prep", title: "Organize the test data")
        let finished = TodoItem(id: "done", title: "Collect the files", doneAt: .now)
        let todos = [prep.id: prep, finished.id: finished]
        let lookup = { (id: String) in todos[id] }
        func waiting(_ todo: TodoItem?, planned: [TodoPrerequisite]? = nil, after: [String]? = nil) -> [String]? {
            DispatchedTasks.waitingPrerequisites(todo: todo, planned: planned, plannedAfter: after, lookup: lookup)
        }

        var report = TodoItem(id: "report", title: "Generate the report")
        report.prerequisites = [TodoPrerequisite(todoID: "prep", title: "Organize  the test\ndata"),
                                TodoPrerequisite(todoID: "done", title: "Collect the files", done: true)]
        #expect(waiting(report) == ["Organize the test data"])
        report.prerequisites = [TodoPrerequisite(todoID: "prep"), TodoPrerequisite(todoID: "ghost", title: "ghost")]
        #expect(waiting(report) == ["Organize the test data"], "a loaded title fills in; an id is never one")
        report.prerequisites = [TodoPrerequisite(todoID: "ghost")]
        #expect(waiting(report) == [], "still waiting, nothing to name")
        report.prerequisites = [TodoPrerequisite(todoID: "prep", done: true)]
        #expect(waiting(report) == nil)

        // an older hub: `after` alone, done when the loaded to-do is
        report.prerequisites = nil
        report.after = ["prep", "done"]
        #expect(waiting(report) == ["Organize the test data"])
        report.after = ["done"]
        #expect(waiting(report) == nil)

        // before its to-do is read, the plan task's
        #expect(waiting(nil, planned: [TodoPrerequisite(todoID: "prep", title: "Organize the test data")]) == ["Organize the test data"])
        #expect(waiting(nil, planned: [TodoPrerequisite(todoID: "done", title: "Collect the files")]) == nil)
        #expect(waiting(nil, after: ["prep"]) == ["Organize the test data"])
        #expect(waiting(nil) == nil)

        report.after = ["prep"]
        report.doneAt = .now
        #expect(waiting(report) == nil, "a closed task waits for nothing")
    }

    /// The card's line names up to three prerequisites, then the first two and how many more.
    @Test func theCardNamesThePrerequisites() {
        #expect(DispatchedTasks.prerequisiteLine([]) == nil)
        let separator = String(localized: ", [List Separator]")
        #expect(DispatchedTasks.prerequisiteLine(["A", "B"]) == String(localized: "Waiting for \("A" + separator + "B") [Task Handoff]"))
        #expect(DispatchedTasks.prerequisiteLine(["A", "B", "C", "D"])
            == String(localized: "Waiting for \("A" + separator + "B") and \(2) more [Task Handoff]"))
    }

    /// A task with no Agent that waits for a prerequisite says so, never "Starting the agent"; covered, failed and
    /// closed still come first, and a placement wait comes after.
    @Test func waitingOnAPrerequisiteIsNotStarting() {
        let entry = DispatchedTasks.Entry(id: "plan:p:1", todoID: "report", title: "Generate the report",
                                          placementWait: "Waiting for a free computer")
        let todo = TodoItem(id: "report", title: "Generate the report")
        func meta(_ entry: DispatchedTasks.Entry = entry, todo: TodoItem? = todo, failure: String? = nil,
                  waitingFor: [String]?) -> DispatchHandoffCard.Meta {
            DispatchHandoffCard.resolveUnstartedMeta(entry: entry, todo: todo, superseded: nil, startFailureCard: failure,
                                                     fallbackFailure: nil, sync: .init(loaded: true), waitingFor: waitingFor)
        }
        #expect(meta(waitingFor: ["Organize the test data"]) == .waitingPrerequisites(["Organize the test data"]))
        #expect(meta(waitingFor: []) == .waitingPrerequisites([]))
        #expect(meta(waitingFor: nil) == .placementWait("Waiting for a free computer"))
        var plain = entry
        plain.placementWait = nil
        #expect(meta(plain, waitingFor: nil) == .starting)
        #expect(meta(failure: "Didn't start", waitingFor: ["A"]) == .failed("Didn't start"))
        #expect(meta(todo: TodoItem(id: "report", title: "Generate the report", doneAt: .now), waitingFor: ["A"]) == .closedEarly)
    }

    // MARK: -

    private static func catalog() throws -> [String: [String: Any]] {
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "Shared/Localization/Localizable.xcstrings")
        let root = try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any]
        return try #require(root?["strings"] as? [String: [String: Any]])
    }
}
