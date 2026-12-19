import Foundation
import Testing
@testable import Persona
import PersonaWire

/// The answered cards and made decisions in the Inbox History (#23025), built as the web's `notifications-timeline.ts`
/// builds them: only what ended (a waiting card or decision is Needs you's), how it ended and where it was answered;
/// a card of several questions pairs each answer with its question (#23282).
@MainActor
struct InboxHistoryAnsweredTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)
    private func iso(_ minutesAgo: Double) -> String { (now - minutesAgo * 60).formatted(.iso8601) }

    private func decode<T: Decodable>(_ json: [String: Any]) throws -> T {
        try JSON.decoder.decode(T.self, from: JSONSerialization.data(withJSONObject: json))
    }

    private func record(_ id: String, kind: String = "permission", status: String = "resolved", at: Double = 10,
                        questions: [[String: Any]]? = nil, resolution: [String: Any]? = nil,
                        via: [String: Any]? = nil) throws -> InteractionRecord {
        var ix: [String: Any] = ["id": id, "machine_id": "studio", "session_id": "s1", "kind": kind, "created_at": iso(at + 1),
                                 "tool_name": "Bash", "tool_input": ["command": "npm run build"]]
        if let questions { ix["questions"] = questions }
        var r: [String: Any] = ["interaction": ix, "status": status, "resolved_at": iso(at)]
        if let resolution { r["resolution"] = resolution }
        if let via { r["answered_via"] = via }
        return try decode(r)
    }

    private func question(_ text: String, header: String? = nil) -> [String: Any] {
        var q: [String: Any] = ["question": text, "options": [["label": "A"]], "multi_select": false]
        if let header { q["header"] = header }
        return q
    }

    @Test func onlyCardsThatEndedAndOncePerCard() throws {
        let rows = [
            try record("waiting", status: "pending"),
            try record("still-pending-here"),
            try record("allowed", resolution: ["allow": true]),
            try record("allowed", resolution: ["allow": true]),
            try record("declined", resolution: ["allow": false]),
            try record("expired", status: "expired"),
            try record("cancelled", status: "cancelled"),
            try record("dismissed", resolution: ["dismiss": true]),
        ]
        let answers = InboxHistoryAnswered.answers(rows, pending: ["still-pending-here"])
        #expect(answers.map(\.id) == ["ix:allowed", "ix:declined", "ix:expired", "ix:cancelled", "ix:dismissed"])
        #expect(answers.map(\.outcome) == [.allowed, .declined, .expired, .cancelled, .dismissed])
        // A plain command, from the shared table's fallback (#23884): "Allow the Agent to run npm run build".
        #expect(answers[0].title == PermissionTitle.text(toolName: "Bash", command: "npm run build"))
        #expect(answers[0].title.contains("npm run build"))
        #expect(answers[0].summary == nil)
        #expect(answers[0].destination == .conversation(machineID: "studio", sessionID: "s1"))
        #expect(answers[0].date == now - 600)
    }

    @Test func aQuestionsAnswerAndWhoAnswered() throws {
        let mine = try record("q", kind: "question", questions: [question("Which library?", header: "Library")],
                              resolution: ["answers": ["Which library?": "pgx"]])
        let assistants = try record("qa", kind: "question", questions: [question("Which library?")],
                                    resolution: ["answers": ["Which library?": "pgx"], "answered_by": "assistant"])
        let answers = InboxHistoryAnswered.answers([mine, assistants], pending: [])
        #expect(answers[0].outcome == .answered)
        #expect(answers[0].answer == "pgx")
        #expect(answers[0].title == "Library")
        #expect(answers[0].summary == "Which library?")
        #expect(answers[0].isQuestion)
        #expect(answers[1].outcome == .answeredByAssistant)
        #expect(answers[1].title == "Which library?")
        #expect(answers[1].summary == nil)
    }

    /// Several questions: titled by all of them; each answer after its question, in the questions' order, matched by
    /// the question's text or its header; an answer whose question is gone comes last (#23282).
    @Test func severalQuestionsPairTheirAnswers() throws {
        let rec = try record("multi", kind: "question", questions: [
            question("How should the new items be handled?", header: "Benchmark"),
            question("Approve the faster process?", header: "Merge train"),
            question("What to do with the model tests?"),
        ], resolution: ["answers": [
            "What to do with the model tests?": "Move them",
            "Merge train": "Not now",
            "How should the new items be handled?": "Hand it over",
            "A question no longer asked": "Kept",
        ]])
        let answer = try #require(InboxHistoryAnswered.answers([rec], pending: []).first)
        #expect(answer.summary == nil)
        #expect(answer.title.contains("Benchmark") && answer.title.contains("Merge train")
            && answer.title.contains("What to do with the model tests?"))
        let text = try #require(answer.answer)
        let parts = text.components(separatedBy: " · ")
        #expect(parts.count == 4)
        #expect(parts[0].hasPrefix("Benchmark") && parts[0].hasSuffix("Hand it over"))
        #expect(parts[1].hasPrefix("Merge train") && parts[1].hasSuffix("Not now"))
        #expect(parts[2].hasPrefix("What to do with the model tests?") && parts[2].hasSuffix("Move them"))
        #expect(parts[3] == "Kept")
    }

    /// The details pair each answer with its question, in the questions' order, under its header when it has one; an
    /// answer whose question is gone comes last. A permission has no pairs, its call as made instead.
    @Test func detailsPairEachAnswerAndKeepAPermissionsCall() throws {
        let rec = try record("multi", kind: "question", questions: [
            question("How should the new items be handled?", header: "Benchmark"),
            question("What to do with the model tests?"),
        ], resolution: ["answers": [
            "What to do with the model tests?": "Move them",
            "Benchmark": "Hand it over",
            "A question no longer asked": "Kept",
        ]])
        let answer = try #require(InboxHistoryAnswered.answers([rec], pending: []).first)
        #expect(answer.pairs == [
            .init(question: "Benchmark · How should the new items be handled?", answer: "Hand it over"),
            .init(question: "What to do with the model tests?", answer: "Move them"),
            .init(question: "A question no longer asked", answer: "Kept"),
        ])
        #expect(answer.raw == nil)

        let one = try record("one", kind: "question", questions: [question("Which library?", header: "Library")],
                             resolution: ["option": "pgx"])
        #expect(InboxHistoryAnswered.answers([one], pending: []).first?.pairs == [
            .init(question: "Library · Which library?", answer: "pgx"),
        ])

        let permission = try #require(InboxHistoryAnswered.answers([try record("p", resolution: ["allow": true])], pending: []).first)
        #expect(permission.pairs.isEmpty)
        #expect(permission.raw == "Bash\n{\"command\":\"npm run build\"}")
    }

    /// A permission card's title (#23884): the hub's sentence for the card wins, then the shared table (one of Persona's
    /// own actions by what it does), then what the card acts on.
    @Test func aPermissionIsTitledInTheOwnersWords() throws {
        func ix(_ tool: String, _ input: [String: Any], summary: String? = nil) throws -> Interaction {
            var j: [String: Any] = ["id": "p", "machine_id": "m", "session_id": "s", "kind": "permission", "created_at": iso(1),
                                    "tool_name": tool, "tool_input": input]
            if let summary { j["summary"] = summary }
            return try decode(j)
        }
        let calendar = try ix("Bash", ["command": "ol POST /calendar/events '{\"summary\":\"Weekly sync\"}'"])
        #expect(InboxHistoryAnswered.text(calendar).title == PermissionTitle.text(PermissionTitle.Pick(key: "permission_calendar_event_add")))
        #expect(!InboxHistoryAnswered.text(calendar).title.contains("ol POST"))
        let own = try ix("personal_todo_complete", ["id": "td_42"])
        #expect(InboxHistoryAnswered.text(own).title == PermissionTitle.text(PermissionTitle.Pick(key: "permission_todo_complete")))
        let said = try ix("Bash", ["command": "ol POST /calendar/events '{}'"], summary: "Book the weekly sync")
        #expect(InboxHistoryAnswered.text(said).title == "Book the weekly sync")
    }

    /// Where it was answered only when that says something: a named device, an extension, a channel.
    @Test func whereItWasAnswered() {
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "device", device: "Apple Watch")) == .device("Apple Watch"))
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "device")) == nil)
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "token")) == nil)
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "extension", extensionName: "example-reviewer")) ==
            .extensionNamed("example-reviewer"))
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "channel", channel: "lark")) == .lark)
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "channel", channel: "slack")) == .channel("slack"))
        #expect(InboxHistoryAnswered.via(InteractionAnsweredVia(kind: "something new", device: "x")) == nil)
        #expect(InboxHistoryAnswered.via(nil) == nil)
    }

    @Test func answeredViaDecodes() throws {
        let rec = try record("v", resolution: ["allow": true],
                             via: ["kind": "device", "device": "Apple Watch", "platform": "watchos", "owner": true])
        #expect(rec.answeredVia == InteractionAnsweredVia(kind: "device", device: "Apple Watch"))
        #expect(InboxHistoryAnswered.answers([rec], pending: []).first?.via == .device("Apple Watch"))
    }

    private func todo(_ id: String, state: String, verdicts: [String], done: Bool = false, cancelled: Bool = false,
                      dismissal: Bool = false) throws -> TodoItem {
        var t: [String: Any] = ["id": id, "title": "to-do \(id)", "origin": "main", "created_at": iso(120), "updated_at": iso(60)]
        let reviews: [[String: Any]] = verdicts.enumerated().map { i, v in
            ["at": iso(Double(50 - i * 10)), "verdict": v, "round": i + 1, "checks": [], "note": "note \(v)"]
        }
        t["supervision"] = ["supervisor": "main", "state": state, "round": verdicts.count, "reviews": reviews, "done_when": []]
        if done { t["done_at"] = iso(5) }
        if cancelled { t["cancelled_at"] = iso(5) }
        if dismissal, let last = reviews.last?["at"] { t["decision_review"] = ["review_at": last, "dismissal_id": "d1"] }
        return try decode(t)
    }

    @Test func decisionsMadeAndNotTheOnesWaiting() throws {
        let todos = [
            try todo("waiting", state: "needs_user", verdicts: ["needs_user"]),
            try todo("accepted", state: "accepted", verdicts: ["needs_user", "accepted"], done: true),
            try todo("rework", state: "rework", verdicts: ["needs_user", "rework"]),
            try todo("cancelled", state: "cancelled", verdicts: ["needs_user"], cancelled: true),
            try todo("put-away", state: "needs_user", verdicts: ["needs_user"], dismissal: true),
            try todo("never-asked", state: "accepted", verdicts: ["accepted"], done: true),
        ]
        let decisions = InboxHistoryAnswered.decisions(todos).sorted { $0.todoID < $1.todoID }
        #expect(decisions.map(\.todoID) == ["accepted", "cancelled", "put-away", "rework"])
        #expect(decisions.map(\.outcome) == [.accepted, .cancelled, .dismissed, .rework])
        #expect(decisions.first?.summary == "note needs_user")
        #expect(decisions.first?.id == "todo:accepted")
    }

    /// The "All ⌄" menu (the redesign's P4) shows every line, or one kind: notifications, scheduled tasks, cards, decisions.
    @Test func theKindMenuShowsOneKind() throws {
        let entries = AssistantNotificationsLogic.entries(from: [
            AssistantNotification(id: "note", title: "Note", at: iso(1)),
            AssistantNotification(id: "run", kind: "routine_push", title: "Run", at: iso(2), taskID: "t", taskTitle: "Run",
                                  runStatus: "ok"),
        ])
        let answers = InboxHistoryAnswered.answers([try record("card", at: 3, resolution: ["allow": true])], pending: [])
        let decisions = InboxHistoryAnswered.decisions([
            try todo("made", state: "accepted", verdicts: ["needs_user", "accepted"], done: true),
        ])
        let items = InboxHistoryRows.items(entries, answers: answers, decisions: decisions)
        func ids(_ kind: InboxHistoryKind) -> Set<String> { Set(items.filter(kind.shows).map(\.id)) }
        #expect(ids(.all) == ["note", "run", "ix:card", "todo:made"])
        #expect(ids(.notifications) == ["note"])
        #expect(ids(.scheduled) == ["run"])
        #expect(ids(.cards) == ["ix:card"])
        #expect(ids(.decisions) == ["todo:made"])
    }

    /// The answered cards and decisions sit among the records by time, newest first.
    @Test func everythingInOneListByTime() throws {
        let entries = AssistantNotificationsLogic.entries(from: [
            AssistantNotification(id: "new", title: "New", at: iso(1)),
            AssistantNotification(id: "old", title: "Old", at: iso(100)),
        ])
        let answers = InboxHistoryAnswered.answers([try record("mid", at: 50, resolution: ["allow": true])], pending: [])
        let decisions = InboxHistoryAnswered.decisions([
            try todo("late", state: "accepted", verdicts: ["needs_user", "accepted"], done: true),
        ])
        let items = InboxHistoryRows.items(entries, answers: answers, decisions: decisions)
        #expect(items.map(\.id) == ["new", "todo:late", "ix:mid", "old"])
    }
}
