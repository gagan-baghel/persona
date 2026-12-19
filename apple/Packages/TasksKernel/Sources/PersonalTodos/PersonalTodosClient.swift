import Foundation
import PersonaWire
import TasksKernel

/// One read of the checklist: its items and, when the module sends them, the active ones by when they are due.
public struct PersonalTodoPage: Sendable {
    public let items: [PersonalTodoItem]
    public let due: TodoBoardDue?

    public init(items: [PersonalTodoItem], due: TodoBoardDue? = nil) {
        self.items = items
        self.due = due
    }
}

public actor PersonalTodosClient {
    public nonisolated let manager: TaskManagerID
    private let transport: TaskTransport
    private let prefix = ["modules", "personal-todos"]

    public init(transport: TaskTransport, manager: TaskManagerID) {
        self.transport = transport
        self.manager = manager
    }

    public func list() async throws -> [PersonalTodoItem] {
        try await page().items
    }

    /// The list and, from a module that sends it (#24893), its active items by when they are due: the To-dos board's
    /// buckets in the same shape (`TodoBoardDue`), worked out by the module in the owner's time zone.
    public func page() async throws -> PersonalTodoPage {
        let result = try await transport.request(prefix + ["items"], manager: manager).decode(ListReply.self)
        return PersonalTodoPage(items: result.items ?? [], due: result.due)
    }

    public func detail(_ id: PersonalTodoID) async throws -> PersonalTodoItem {
        try await itemReply(itemPath(id), id: id)
    }

    public func create(_ input: PersonalTodoCreate) async throws -> PersonalTodoItem {
        try await itemReply(prefix + ["items"], method: "POST", input: input)
    }

    public func edit(_ id: PersonalTodoID, _ input: PersonalTodoEdit) async throws -> PersonalTodoItem {
        try await itemReply(itemPath(id), id: id, method: "PATCH", input: input)
    }

    public func delete(_ id: PersonalTodoID) async throws {
        _ = try await transport.request(itemPath(id), method: "DELETE", manager: manager).checked()
    }

    public func markSomeday(_ id: PersonalTodoID, until: String? = nil) async throws -> PersonalTodoItem {
        try await itemReply(itemPath(id) + ["someday"], id: id, method: "PUT", input: until.map { ["until": $0] })
    }

    public func clearSomeday(_ id: PersonalTodoID) async throws -> PersonalTodoItem {
        try await itemReply(itemPath(id) + ["someday"], id: id, method: "DELETE")
    }

    public func restore(_ id: PersonalTodoID) async throws -> PersonalTodoItem {
        try await itemReply(itemPath(id) + ["restored"], id: id, method: "PUT")
    }

    public func delegate(_ id: PersonalTodoID) async throws -> TaskAddress {
        let response = try await transport.request(itemPath(id) + ["delegate"], method: "POST", manager: manager)
            .decode(DelegationReply.self)
        return TaskAddress(manager: manager, id: response.taskID)
    }

    public func handoffOffers(_ id: PersonalTodoID, allConversations: Bool = false) async throws
        -> PersonalTodoHandoffOffers {
        let query = allConversations ? [URLQueryItem(name: "handoff_conversations", value: "all")] : []
        return try await transport.request(itemPath(id) + ["handoff"], manager: manager, query: query)
            .decode(PersonalTodoHandoffOffers.self)
    }

    public func sendToMain(_ id: PersonalTodoID, text: String, clientID: String) async throws
        -> PersonalTodoHandoffResult {
        try await handoff(id, HandoffInput(text: text, clientID: clientID))
    }

    public enum RecordedDestination: String, Sendable {
        case conversation, agent
    }

    public func recordHandoff(
        _ id: PersonalTodoID, to session: PersonalTodoSession, kind: RecordedDestination, title: String?, clientID: String
    ) async throws -> PersonalTodoHandoffResult {
        try await handoff(id, HandoffInput(clientID: clientID, session: session, kind: kind.rawValue, title: title))
    }

    /// Both parameters are civil dates. The upper day bound is exclusive.
    public func calendar(from: String, to: String, showDone: Bool = false) async throws -> PersonalTodoCalendar {
        var query = [URLQueryItem(name: "from", value: from), URLQueryItem(name: "to", value: to)]
        if showDone { query.append(URLQueryItem(name: "show_done", value: "true")) }
        return try await transport.request(prefix + ["calendar"], manager: manager, query: query)
            .decode(PersonalTodoCalendar.self)
    }

    public func importReminders(_ items: [PersonalReminderImport]) async throws -> PersonalReminderImportResult {
        let body = try JSONEncoder().encode(["items": items])
        return try await transport.request(prefix + ["import", "reminders"], method: "POST", manager: manager, body: body)
            .decode(PersonalReminderImportResult.self)
    }

    private func itemPath(_ id: PersonalTodoID) -> [String] { prefix + ["items", id.rawValue] }

    private func itemReply(
        _ path: [String], id: PersonalTodoID? = nil, method: String = "GET", input: (any Encodable)? = nil
    ) async throws -> PersonalTodoItem {
        let body = try input.map { try JSONEncoder().encode($0) }
        let response = try await transport.request(path, method: method, manager: manager, body: body).decode(ItemReply.self)
        if let id, response.item.id != id { throw TaskRequestError.invalidResponse }
        return response.item
    }

    private func handoff(_ id: PersonalTodoID, _ input: HandoffInput) async throws -> PersonalTodoHandoffResult {
        let body = try JSONEncoder().encode(input)
        let response = try await transport.request(itemPath(id) + ["handoff"], method: "POST", manager: manager, body: body)
            .decode(PersonalTodoHandoffResult.self)
        guard response.item.id == id else { throw TaskRequestError.invalidResponse }
        return response
    }

    private struct ListReply: Decodable {
        let items: [PersonalTodoItem]?
        let due: TodoBoardDue?
    }
    private struct ItemReply: Decodable { let item: PersonalTodoItem }
    private struct DelegationReply: Decodable {
        let taskID: TaskID
        enum CodingKeys: String, CodingKey { case taskID = "task_id" }
    }
    private struct HandoffInput: Encodable {
        var text: String?
        let clientID: String
        var session: PersonalTodoSession?
        var kind: String?
        var title: String?

        enum CodingKeys: String, CodingKey {
            case text, session, kind, title
            case clientID = "client_id"
        }
    }
}
