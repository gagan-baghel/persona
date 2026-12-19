import Foundation
import Testing
@testable import Persona
import PersonaWire

/// A plan's (TodoWrite's) progress in the one sentence the web says it too (#5901).
@MainActor
struct PlanProgressTests {
    private func plan(_ status: [String]) -> [JSONValue] {
        status.enumerated().map { n, s in .object(["content": .string("step \(n)"), "status": .string(s)]) }
    }

    @Test func theCurrentStepIsTheFirstInProgressElseTheFirstToDo() {
        #expect(PlanProgress.text(plan(["completed", "completed", "in_progress", "pending"])) == String(localized: "Step \(3) of \(4) [Plan Progress]"))
        // Nothing in progress (it waits for an answer): the first still to do.
        #expect(PlanProgress.text(plan(["completed", "pending", "pending", "pending"])) == String(localized: "Step \(2) of \(4) [Plan Progress]"))
        // One in progress after one left to do: the one in progress.
        #expect(PlanProgress.text(plan(["pending", "in_progress"])) == String(localized: "Step \(2) of \(2) [Plan Progress]"))
    }

    @Test func allDoneSaysSo() {
        #expect(PlanProgress.text(plan(["completed", "completed", "completed", "completed"])) == String(localized: "All \(4) steps done [Plan Progress]"))
        #expect(PlanProgress.text([]) == "")
    }

    private func use(_ seq: Int, _ id: String, _ status: [String]) -> Item {
        Item(id: "\(seq)#0", seq: seq, ts: nil, role: "assistant", kind: .toolUse, text: nil, toolUseID: id, toolName: "TodoWrite",
             toolInput: .object(["todos": .array(plan(status))]), isError: nil, image: nil)
    }

    /// The chat's newest plan: its latest TodoWrite of two or more steps that did not fail, or the list a fold kept.
    @Test func theNewestPlanIsTheLatestListThatWentThrough() {
        let first = use(1, "a", ["completed", "in_progress", "pending"])
        let failed = use(2, "b", ["completed", "completed", "completed"])
        let error = Item(id: "3#0", seq: 3, ts: nil, role: "user", kind: .toolResult, text: "bad", toolUseID: "b", toolName: nil,
                         toolInput: nil, isError: true, image: nil)
        let one = use(4, "c", ["in_progress"]) // a list of one is no plan
        let latest = ChatPlan.latest([first, failed, error, one])
        #expect(latest?.callID == first.id)
        #expect(latest.map(PlanProgress.summary) == String(localized: "Step \(2) of \(3) [Plan Progress]") + " · step 1")
        // Folded with its work: the fold's list.
        var fold = Item(id: "fold:5#0", seq: 5, ts: nil, role: "assistant", kind: .fold, text: nil, toolUseID: nil, toolName: nil,
                        toolInput: nil, isError: nil, image: nil)
        fold.fold = Fold(items: 4, tools: 2, thoughts: 0, until: nil, throughSeq: 8, throughID: "8#0",
                         tasks: [FoldTasks(replace: "todo", entries: [.init(id: "todo:0", subject: "建", status: "completed"),
                                                                      .init(id: "todo:1", subject: "测", status: "completed")],
                                           sourceItemID: "6#0")])
        let folded = ChatPlan.latest([first, fold])
        #expect(folded?.callID == "6#0")
        #expect(folded?.allDone == true)
        #expect(folded.map(PlanProgress.summary) == String(localized: "All \(2) steps done [Plan Progress]"))
    }

    private struct Fixtures: Decodable {
        struct Sample: Decodable {
            struct Call: Decodable {
                var tool: String
                var input: JSONValue
                var result: String?
                var is_error: Bool?
            }
            struct Input: Decodable { var calls: [Call] }
            struct Expected: Decodable { var plan_snapshots: [JSONValue?] }
            var name: String
            var input: Input
            var expected: Expected
        }
        var cases: [Sample]
    }

    private func item(_ fields: [String: JSONValue], seq: Int, role: String, kind: String) throws -> Item {
        var wire = fields
        wire["id"] = .string("\(seq)#0")
        wire["seq"] = .number(Double(seq))
        wire["role"] = .string(role)
        wire["kind"] = .string(kind)
        return try JSONDecoder().decode(Item.self, from: JSONEncoder().encode(JSONValue.object(wire)))
    }

    @Test func sharedSnapshotsDecideThePlanAfterEveryCall() throws {
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appending(path: "spec/fixtures/plan-snapshot/cases.json")
        let samples = try JSONDecoder().decode(Fixtures.self, from: Data(contentsOf: url)).cases
        #expect(!samples.isEmpty)
        for sample in samples {
            var items: [Item] = []
            var work: [WorkItem] = []
            var latest: (callID: String, snapshot: JSONValue)?
            let snapshots = sample.expected.plan_snapshots
            try #require(snapshots.count == sample.input.calls.count)
            for (index, call) in sample.input.calls.enumerated() {
                let id = JSONValue.string("call-\(index)")
                let use = try item(["tool_use_id": id, "tool_name": .string(call.tool), "tool_input": call.input],
                                   seq: index * 2 + 1, role: "assistant", kind: "tool_use")
                items.append(use)
                let result = try call.result.map { text in
                    try item(["tool_use_id": id, "text": .string(text), "is_error": .bool(call.is_error == true),
                              "plan_snapshot": snapshots[index] ?? .null], seq: index * 2 + 2, role: "user", kind: "tool_result")
                }
                if let result { items.append(result) }
                work.append(.step(.call(ToolCall(use: use, result: result))))
                if let snapshot = snapshots[index] { latest = (use.id, snapshot) }
                let plan = ChatPlan.latest(items)
                let context = Comment(rawValue: "\(sample.name) after call \(index + 1)")
                #expect(ChatPlan.card(in: work) == plan, context)
                if let latest, (latest.snapshot["total"]?.int ?? 0) >= 2 {
                    #expect(plan?.callID == latest.callID, context)
                    #expect(plan?.done == latest.snapshot["done"]?.int, context)
                    #expect(plan?.todos.map(\.content) == latest.snapshot["items"]?.array?.compactMap { $0["subject"]?.string }, context)
                } else {
                    #expect(plan == nil, context)
                }
            }
        }
    }

    @Test func foldedAndPartialHistoryUseTheCompleteServerCounts() throws {
        let snapshot: JSONValue = .object([
            "items": .array([.object(["id": .string("task:1"), "subject": .string("One"), "status": .string("completed")])]),
            "done": .number(10), "total": .number(12), "current": .string("Working past the window"),
        ])
        let fold = try item(["fold": .object(["plan_snapshot": snapshot, "through_seq": .number(3), "through_id": .string("3#0")])], seq: 3, role: "assistant", kind: "fold")
        let orphanResult = try item(["tool_use_id": .string("before-page"), "plan_snapshot": snapshot],
                                    seq: 4, role: "user", kind: "tool_result")
        let older = use(1, "a", ["completed", "pending"])
        for item in [fold, orphanResult] {
            let restored = try JSONDecoder().decode(Item.self, from: JSONEncoder().encode(item))
            #expect(restored == item)
        }
        for items in [[older, fold], [orphanResult]] {
            let plan = ChatPlan.latest(items)
            #expect(plan?.done == 10)
            #expect(plan?.allDone == false)
            #expect(plan?.todos.map(\.content) == ["One"])
            #expect(plan.map(PlanProgress.summary) == String(localized: "\(10) of \(12) steps done") + " · Working past the window")
        }
        let emptyFold = try item(["fold": .object(["through_seq": .number(4), "through_id": .string("4#0"), "plan_snapshot": .object([
            "items": .array([]), "done": .number(0), "total": .number(0),
        ])])], seq: 4, role: "assistant", kind: "fold")
        #expect(ChatPlan.latest([older, fold, emptyFold]) == nil)
        #expect(ChatPlan.card(in: [.step(.call(ToolCall(use: older, result: nil))), .step(.folded(emptyFold))]) == nil)
    }

    @Test func planCardAndPillFollowResultOrderWhenCallsFinishOutOfOrder() throws {
        let first = use(1, "a", ["completed", "pending"])
        let second = use(2, "b", ["pending", "pending"])
        let empty: JSONValue = .object(["items": .array([]), "done": .number(0), "total": .number(0)])
        let listed: JSONValue = .object([
            "items": .array([.object(["id": .string("todo:0"), "subject": .string("Write a test"), "status": .string("pending")])]),
            "done": .number(0), "total": .number(2),
        ])
        let listedFirst = try item(["tool_use_id": .string("b"), "plan_snapshot": listed], seq: 3, role: "user", kind: "tool_result")
        let clearedLast = try item(["tool_use_id": .string("a"), "plan_snapshot": empty], seq: 4, role: "user", kind: "tool_result")
        let work: [WorkItem] = [.step(.call(ToolCall(use: first, result: clearedLast))),
                                .step(.call(ToolCall(use: second, result: listedFirst)))]
        #expect(ChatPlan.card(in: work) == nil)
        #expect(ChatPlan.latest([first, second, listedFirst, clearedLast]) == nil)
        #expect(ChatPlan.latest([first, second, listedFirst])?.callID == second.id)
    }

    @Test func anAnsweredTodoWriteWithoutASnapshotCannotOverrideAClear() throws {
        let clear = JSONValue.object(["items": .array([]), "done": .number(0), "total": .number(0)])
        let latest = try item(["plan_snapshot": clear], seq: 1, role: "user", kind: "tool_result")
        let write = use(2, "old-todo", ["pending", "pending"])
        let failed = try item(["tool_use_id": .string("old-todo"), "text": .string(#"{"success":false}"#)],
                              seq: 3, role: "user", kind: "tool_result")
        #expect(ChatPlan.latest([latest, write, failed]) == nil)
        #expect(ChatPlan.latest([latest, write])?.callID == write.id)
        #expect(ChatPlan.latest([write, failed]) == nil)
        #expect(ChatPlan.card(in: [.step(.call(ToolCall(use: write, result: failed)))]) == nil)
        let work: [WorkItem] = [.step(.planResult(latest)), .step(.call(ToolCall(use: write, result: failed)))]
        #expect(ChatPlan.card(in: work) == nil)
    }

    @Test func olderMixedCallsUseResultOrderBeforeAndAfterFolding() throws {
        let task = try item(["tool_use_id": .string("task"), "tool_name": .string("TaskCreate")],
                            seq: 1, role: "assistant", kind: "tool_use")
        let write = use(2, "todo", ["pending", "pending"])
        let writeResult = try item(["tool_use_id": .string("todo"), "text": .string("Updated")],
                                    seq: 3, role: "user", kind: "tool_result")
        let taskResult = try item(["tool_use_id": .string("task"), "text": .string("Task #1 created")],
                                   seq: 4, role: "user", kind: "tool_result")
        let checklist = SessionChecklist(done: 1, total: 3)
        #expect(ChatPlan.latest([task, write, writeResult, taskResult], checklist: checklist)?.total == 3)
        var failed = taskResult
        let wrapped = """
            Created At: 2026-01-01T10:00:00Z
            Completed At: 2026-01-01T10:00:01Z
            {"success":false}
            """
        for output in [#"{"success":false,"error":"Task is blocked"}"#, "Task #1 not found", wrapped] {
            failed.text = output
            #expect(ChatPlan.latest([task, write, writeResult, failed], checklist: checklist)?.total == 2)
        }
    }

    @Test func olderTaskCallsUseTheSessionChecklistOnlyForThePill() throws {
        let task = try item(["tool_use_id": .string("old"), "tool_name": .string("TaskUpdate")],
                            seq: 3, role: "assistant", kind: "tool_use")
        let result = try item(["tool_use_id": .string("old"), "text": .string("Updated task #2 status")],
                              seq: 4, role: "user", kind: "tool_result")
        let checklist = SessionChecklist(done: 8, total: 20, current: "Write the test",
                                         items: [.init(text: "Write the test", status: .inProgress)])
        #expect(ChatPlan.card(in: [.step(.call(ToolCall(use: task, result: result)))]) == nil)
        #expect(ChatPlan.latest([task]) == nil)
        #expect(ChatPlan.latest([task, result]) == nil)
        let plan = ChatPlan.latest([task, result], checklist: checklist)
        #expect(plan?.callID == task.id)
        #expect(plan?.done == 8)
        #expect(plan?.total == 20)
        #expect(plan?.current == "Write the test")
        let folded = try item(["fold": .object(["tasks": .array([.object([
            "replace": .string(""), "entries": .array([]), "source_item_id": .string(task.id),
        ])])])], seq: 5, role: "assistant", kind: "fold")
        #expect(ChatPlan.latest([folded], checklist: checklist)?.todos == plan?.todos)
        #expect(ChatPlan.latest([task, result], checklist: SessionChecklist(done: 8, total: 20))?.total == 20)
        var mixed = folded
        mixed.fold?.tasks?.append(FoldTasks(replace: "todo", entries: [.init(id: "todo:0", subject: "Read the log"),
                                                                        .init(id: "todo:1", subject: "Write a test")],
                                             sourceItemID: "newer-todo"))
        #expect(ChatPlan.latest([mixed], checklist: checklist)?.callID == "newer-todo")
        var failed = result
        failed.isError = true
        #expect(ChatPlan.latest([task, failed], checklist: checklist) == nil)
        let legacy = use(1, "todo", ["completed", "pending"])
        #expect(ChatPlan.latest([legacy], checklist: checklist)?.callID == legacy.id)
    }
}
