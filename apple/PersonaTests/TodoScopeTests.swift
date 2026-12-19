import Foundation
import Testing
@testable import Persona

@Suite
struct TodoScopeTests {
    @Test(arguments: ["personal", "quick", "concern"])
    func explicitPersonalWinsOverTaskSignals(_ type: String) throws {
        let item = try todo(#""item_type": "\#(type)", "audience": "autonomous", "plan_id": "plan""#)
        #expect(TodoScope.personal.matches(item))
        #expect(!TodoScope.work.matches(item))
    }

    @Test(arguments: ["task", "goal"])
    func explicitTaskWinsOverHumanAudience(_ type: String) throws {
        let item = try todo(#""item_type": "\#(type)", "audience": "human""#)
        #expect(TodoScope.work.matches(item))
        #expect(!TodoScope.personal.matches(item))
    }

    @Test(arguments: [
        #""audience": "autonomous""#,
        #""agents": [{"machine_id": "example", "session_id": "session", "released_at": null}]"#,
        #""supervision": {}"#,
        #""origin": "conversation""#,
        #""plan_id": "plan""#,
        #""brief": {}"#,
        #""start_error": "Could not start""#,
        #""item_type": "future_type", "origin": "conversation""#,
    ])
    func legacyTaskSignalsMatchWeb(_ fields: String) throws {
        let item = try todo(fields)
        #expect(TodoScope.work.matches(item))
        let cached = try JSONDecoder().decode(TodoItem.self, from: JSONEncoder().encode(item))
        #expect(TodoScope.work.matches(cached))
    }

    @Test(arguments: [
        #""audience": "human", "brief": {}, "origin": "conversation""#,
        #""origin": "", "plan_id": "", "start_error": "", "brief": null"#,
        #""due_date": "2026-12-05""#,
    ])
    func legacyPersonalSignalsMatchWeb(_ fields: String) throws {
        #expect(TodoScope.personal.matches(try todo(fields)))
    }

    @Test(arguments: [TodoScope.personal, .work])
    func uniformDataLeavesTheOppositeScopeEmpty(_ scope: TodoScope) throws {
        let items = try [todo(#""item_type": "\#(scope == .work ? "task" : "personal")""#),
                         todo(scope == .work ? #""origin": "conversation""# : #""audience": "human""#)]
        let opposite: TodoScope = scope == .work ? .personal : .work
        #expect(items.filter(TodoScope.all.matches) == items)
        #expect(items.filter(scope.matches) == items)
        #expect(items.filter(opposite.matches).isEmpty)
    }

    @Test(arguments: [#""item_type": "task""#, #""brief": {}"#])
    @MainActor func editKeepsClassificationOmittedByTheWriteReply(_ fields: String) async throws {
        let item = try todo(fields)
        let store = TodoStore(cachedTodos: [item], cacheWriter: nil, hubListChanged: {})
        let hub = FakeHub()
        hub.on("PATCH", "/api/v1/todos/todo",
               json: #"{"todo":{"id":"todo","title":"Edited"}}"#)
        let edited = try await store.update(id: item.id, title: "Edited", api: hub.client)
        #expect(edited.title == "Edited")
        #expect(TodoScope.work.matches(edited))
        #expect(store.byID[item.id] == edited)
    }

    private func todo(_ fields: String) throws -> TodoItem {
        try JSONDecoder().decode(TodoItem.self, from: Data(#"{"id":"todo","title":"Example",\#(fields)}"#.utf8))
    }
}
