import Foundation
import PersonaWire
import Testing
@testable import Persona

struct AcceptAllVerificationsTests {
    private let round = "2026-12-03T13:00:00.123456789Z"

    @Test func usesOnlyDisplayedRoundsInTrayOrder() throws {
        let plain = try todo("plain", fields: ["ask": ["asked_at": round, "verdict": "Ready"]])
        let done = try todo("done", fields: ["ask": ["asked_at": round, "verdict": "Finished", "outcome": "done"]])
        let withoutRound = try todo("without-round")
        let unseen = try todo("unseen")
        let batch = try #require(request([plain, done, withoutRound, unseen], displayed: [done.id, withoutRound.id, plain.id]))
        #expect(batch.conversation == "main")
        #expect(batch.items == [.init(todoID: done.id, askedAt: round), .init(todoID: withoutRound.id, askedAt: nil),
                                .init(todoID: plain.id, askedAt: round)])
    }

    @Test func requiresAtLeastTwoEligibleTasksInTheMainConversation() throws {
        let first = try todo("first")
        let second = try todo("second")
        #expect(request([first]) == nil)
        #expect(request([first, second], conversation: "side") == nil)
        #expect(request([first, second])?.items.count == 2)
    }

    @Test func excludesRowsWithAnOwnerActionOrClosedReview() throws {
        let plain = try todo("plain")
        let closed = try todo("closed", fields: ["done_at": round])
        let waiting = try todo("waiting", state: "needs_user")
        let dismissed = try todo("dismissed", fields: ["decision_review": ["review_at": round, "dismissal_id": "receipt"]])
        let held = try todo("held", fields: ["delivery": ["state": "pr", "unblock": "user", "at": round]])
        let question = try todo("question", fields: ["ask": ["asked_at": round, "question": "Which format?"]])
        let active = try todo("active", fields: ["agents": [["machine_id": "node", "session_id": "agent"]]])
        let interaction = try JSON.decoder.decode(Interaction.self, from:
            Data(#"{"id":"question","kind":"question","machine_id":"node","session_id":"agent"}"#.utf8))
        #expect(request([plain, closed, waiting, dismissed, held, question, active], interactions: [interaction]) == nil)
        #expect(request([plain, active])?.items.count == 2)
    }

    @Test(arguments: ["decide", "cannot", "unknown"])
    func excludesOtherConclusions(outcome: String) throws {
        let plain = try todo("plain")
        let conclusion = try todo("conclusion", fields: ["ask": ["asked_at": round, "verdict": "Ready", "outcome": outcome]])
        #expect(request([plain, conclusion]) == nil)
    }

    @Test func capsTheBatchAtFiftyInTrayOrder() throws {
        let todos = try (0..<55).map { try todo("task-\($0)") }
        #expect(request(todos)?.items.map(\.todoID) == todos.prefix(50).map(\.id))
    }

    @Test func sendsRoundsAndReadsTheHubCounts() async throws {
        let hub = FakeHub()
        let path = "/api/v1/todos/accept-verifications"
        hub.on("POST", path, json: #"{"results":[],"accepted":1,"handled":1,"skipped":1,"failed":1}"#)
        let reply = try await hub.client.showing("sample").acceptVerifications(conversation: "main", items: [
            .init(todoID: "a", askedAt: round), .init(todoID: "b", askedAt: nil),
            .init(todoID: "c", askedAt: round), .init(todoID: "d", askedAt: nil)
        ])
        let sent = try #require(hub.sent("POST", path).first)
        #expect(sent.headers[APIClient.managerHeader] == "sample")
        let data = try #require(sent.body)
        let body = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(body["conversation"] as? String == "main")
        #expect(body["items"] as? [[String: String]] == [["todo_id": "a", "asked_at": round], ["todo_id": "b"],
                                                         ["todo_id": "c", "asked_at": round], ["todo_id": "d"]])
        #expect(reply.verified == 2)
        #expect(reply.remaining == 2)
    }

    private func todo(_ id: String, state: String = "user_check", fields: [String: Any] = [:]) throws -> TodoItem {
        var wire = fields
        wire["id"] = id
        wire["title"] = id
        wire["supervision"] = ["supervisor": "main", "state": state]
        return try JSON.decoder.decode(TodoItem.self, from: JSONSerialization.data(withJSONObject: wire))
    }

    private func request(_ todos: [TodoItem], displayed: [String]? = nil, conversation: String = "main",
                         interactions: [Interaction] = []) -> AcceptAllVerifications.Request? {
        let rows = (displayed ?? todos.map(\.id)).map { ActionTrayContent.Row.entry(.task(id: $0, status: .needsYou, agents: 0)) }
        return AcceptAllVerifications.request(conversation: conversation, main: "main", group: "", rows: rows,
            todos: Dictionary(uniqueKeysWithValues: todos.map { ($0.id, $0) }), interactions: interactions)
    }
}
