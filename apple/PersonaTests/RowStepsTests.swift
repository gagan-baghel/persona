import Foundation
import Testing
@testable import Persona
import PersonaWire

/// What an In Progress row says and opens onto (#25668; the web's `ProgressTaskRow`, `buildRowSteps`), and the tray's
/// fold of subtasks into their parent's row (the web's `trayTaskRoots`, #25173). Tests run in zh-Hans.
@MainActor
struct RowStepsTests {
    private func decode<T: Decodable>(_ json: [String: Any]) -> T {
        try! JSON.decoder.decode(T.self, from: JSONSerialization.data(withJSONObject: json))
    }

    private func todo(_ id: String, partOf: String? = nil, done: Bool = false, cancelled: Bool = false, step: Int? = nil,
                      steps: Int? = nil, at: Int = 0) -> TodoItem {
        var t: [String: Any] = ["id": id, "title": "任务 \(id)", "origin": "main",
                                "created_at": Date(timeIntervalSince1970: 1_800_000_000 + Double(at)).formatted(.iso8601)]
        if let partOf { t["part_of"] = partOf }
        if done { t["done_at"] = "2027-01-15T08:00:00Z" }
        if cancelled { t["done_at"] = "2027-01-15T08:00:00Z"; t["done_by"] = "cancelled" }
        if let step, let steps {
            t["supervision"] = ["supervisor": "main", "state": "", "progress": ["kind": "progress", "step": step, "steps": steps, "text": "x"]]
        }
        return decode(t)
    }

    private func lead(summary: String? = nil, original: String? = nil, activity: String? = nil, plan: [String: Any]? = nil) -> Session {
        var s: [String: Any] = ["machine_id": "mac", "session_id": "s", "title": "s", "cwd": "/w", "state": "working", "status": "working"]
        if let summary { s["activity_summary"] = summary }
        if let original { s["activity_original"] = original }
        if let activity { s["activity"] = activity }
        if let plan { s["plan"] = plan }
        return decode(s)
    }

    private func state(_ t: TodoItem) -> TaskState { t.isDone ? .done : t.id.hasSuffix("w") ? .working : .notStarted }

    /// The hub's new fields decode, leniently: an odd item status reads as pending, an odd plan drops only the plan.
    @Test func sessionFieldsDecode() {
        let s = lead(summary: "在跑测试", original: "swift test", plan: ["done": 2, "total": 5, "current": "Run the tests",
            "items": [["text": "Read", "status": "done"], ["text": "Run", "status": "in_progress"], ["text": "Odd", "status": "later"], ["text": "", "status": "done"]]])
        #expect(s.activitySummary == "在跑测试" && s.activityOriginal == "swift test")
        #expect(s.checklist?.done == 2 && s.checklist?.total == 5 && s.checklist?.current == "Run the tests")
        #expect(s.checklist?.items?.map(\.status) == [.done, .inProgress, .pending], "an empty item is left out")
        let odd: Session = decode(["machine_id": "mac", "session_id": "s", "title": "s", "cwd": "/w", "state": "working", "status": "working", "plan": "weird"])
        #expect(odd.checklist == nil && odd.activitySummary == nil, "an older node or an odd plan: none, and the session still decodes")
    }

    /// 7c (the owner, 2026-12-07): without subtasks the count is the Agent's latest progress report's step; the summary
    /// follows it; the row opens on its Agent's own words.
    @Test func reportStepLeadsTheLine() {
        let steps = RowSteps(todo: todo("t", step: 3, steps: 5), lead: lead(summary: "在跑测试", original: "swift test"), children: [], state: state)
        #expect(steps.count == RowSteps.Count(value: 3, total: 5, source: .steps))
        #expect(steps.line(steps.summary) == "第 3/5 步 · 在跑测试")
        #expect(steps.original == "swift test" && steps.opens)
        #expect(steps.line(nil) == "第 3/5 步", "an older hub: the count alone")
    }

    /// No report: the checklist's done of total, and its items open the row; the item in progress already says the
    /// original, so it is not said twice.
    @Test func checklistCountsWhenNoReport() {
        let plan: [String: Any] = ["done": 1, "total": 3, "current": "Run", "items": [["text": "Read", "status": "done"], ["text": "Run", "status": "in_progress"], ["text": "Ship", "status": "pending"]]]
        let steps = RowSteps(todo: todo("t"), lead: lead(original: "Run", plan: plan), children: [], state: state)
        #expect(steps.count == RowSteps.Count(value: 1, total: 3, source: .steps))
        #expect(steps.checklist.map(\.text) == ["Read", "Run", "Ship"] && steps.original == nil && steps.opens)
    }

    /// Subtasks count before anything else, through subtasks of subtasks, cancelled ones left out, in a checklist's
    /// order; with subtasks the Agent's checklist is not listed.
    @Test func subtasksCountAndOrder() {
        let parent = todo("p", step: 1, steps: 9)
        let kids = [todo("a", partOf: "p", at: 3), todo("bw", partOf: "p", at: 2), todo("c", partOf: "p", done: true, at: 4),
                    todo("d", partOf: "a", at: 1), todo("x", partOf: "p", cancelled: true), todo("other", partOf: "q")]
        let steps = RowSteps(todo: parent, lead: lead(plan: ["done": 0, "total": 2, "items": [["text": "x", "status": "pending"]]]), children: kids + [parent], state: state)
        #expect(steps.subtasks.map(\.id) == ["c", "bw", "d", "a"], "done, at work, then the rest by when they came")
        #expect(steps.count == RowSteps.Count(value: 1, total: 4, source: .subtasks))
        #expect(steps.count?.label == "子任务 1/4")
        #expect(steps.checklist.isEmpty && steps.opens)
    }

    /// A row with nothing to open onto opens its task; a usage limit opens only onto subtasks.
    @Test func whatOpens() {
        #expect(!RowSteps(todo: todo("t"), lead: lead(), children: [], state: state).opens)
        #expect(RowSteps(todo: todo("t"), lead: lead(activity: "在读 tasks.go"), children: [], state: state).original == "在读 tasks.go",
                "an older hub without the summary: the Agent's step is the original")
        #expect(RowSteps(todo: todo("t"), lead: lead(summary: "在读代码", activity: "在读 tasks.go"), children: [], state: state).original == nil,
                "a summary without its original: nothing quoted")
        #expect(!RowSteps(todo: todo("t"), lead: lead(original: "x"), children: [], state: state, usageLimit: true).opens)
        #expect(RowSteps(todo: todo("t"), lead: lead(), children: [todo("k", partOf: "t")], state: state, usageLimit: true).opens)
        #expect(RowSteps(todo: todo("t", step: 0, steps: 0), lead: nil, children: [], state: state).count == nil, "no real count")
        #expect(RowSteps(todo: todo("t", step: 6, steps: 5), lead: nil, children: [], state: state).count == nil)
    }

    /// The fold (the web's `trayTaskRoots`): each task joins its highest ancestor in the tray, through ancestors outside it;
    /// a cycle's members stay their own.
    @Test func taskRootsFold() {
        let parent: [String: String] = ["b": "a", "c": "off", "off": "a", "d": "e", "e": "d", "f": "d"]
        let roots = ActionTrayContent.taskRoots(["a", "b", "c", "d", "e", "f", "g"], parent: { parent[$0] })
        #expect(roots["a"] == "a" && roots["b"] == "a" && roots["c"] == "a", "through an ancestor not in the tray")
        #expect(roots["d"] == "d" && roots["e"] == "e", "a cycle's members stay their own")
        #expect(roots["f"] == "d", "a tail joins the first listed member it reaches")
        #expect(roots["g"] == "g")
        #expect(ActionTrayContent.taskRoots(["b"], parent: { parent[$0] }) == ["b": "b"], "its parent not in the tray: its own row")
    }

    /// Folded rows leave the In Progress list but stay in its count (the hub is to give the number of groups).
    @Test func foldKeepsTheCount() {
        var content = ActionTrayContent()
        content.running = ["a", "b", "c"].map { .entry(.task(id: $0, status: .working, agents: 1)) }
        content.foldRunning { ["b": "a", "c": "b"][$0] }
        #expect(content.running.map(\.id) == ["task:a"])
        #expect(content.count(.running) == 3)
    }
}
