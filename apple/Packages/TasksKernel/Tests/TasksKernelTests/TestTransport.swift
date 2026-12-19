import Foundation
import PersonaWire
import TasksKernel
import Testing

struct StubResponse: Sendable {
    var status = 200
    var headers: [String: String] = [:]
    var json = ""

    func answer(_ request: URLRequest) throws -> (Data, HTTPURLResponse) {
        let url = try #require(request.url)
        let response = try #require(HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: headers))
        return (Data(json.utf8), response)
    }
}

actor StubHub {
    private var replies: [StubResponse]
    private(set) var requests: [URLRequest] = []

    init(_ replies: [StubResponse]) {
        self.replies = replies
    }

    nonisolated var transport: TaskTransport {
        TaskTransport(baseURL: URL(string: "https://example.com")!) { try await self.send($0) }
    }

    func send(_ request: URLRequest) throws -> (Data, HTTPURLResponse) {
        requests.append(request)
        let reply = try #require(replies.first, "Unexpected HTTP request")
        replies.removeFirst()
        return try reply.answer(request)
    }
}

let primary = TaskManagerID("primary")
let secondary = TaskManagerID("secondary")
let coreAddress = TaskAddress(manager: primary, id: TaskID("item-1"))
let personalID = TodoID("item-1")
let stamp = "2026-01-12T08:00:00.123456789Z"

func coreRow(_ id: String, manager: TaskManagerID = primary, title: String = "Review the draft") -> String {
    """
    {"id":"\(id)","manager":"\(manager.rawValue)","title":"\(title)","phase":"needs_you","updated_at":"\(stamp)"}
    """
}

func taskPage(_ rows: [String], cursor: String? = nil, revision: String? = "rev-1", etag: String? = "page-1",
              openCount: Int = 42) -> StubResponse {
    var headers: [String: String] = [:]
    headers["ETag"] = etag
    headers["X-Persona-Tasks-Revision"] = revision
    let next = cursor.map { #","next_cursor":"\#($0)""# } ?? ""
    let json = """
    {"tasks":[\(rows.joined(separator: ","))],"counts":{"open":\(openCount),"closed":9,"needs_you":3}\(next)}
    """
    return StubResponse(headers: headers, json: json)
}

func taskDetail(_ id: String = "item-1", manager: TaskManagerID = primary, title: String = "Review the draft")
    -> StubResponse {
    let row = coreRow(id, manager: manager, title: title).dropLast()
    return StubResponse(json: """
    {"task":\(row),"notes":"Draft","created_at":"\(stamp)","done_at":null,"quiet":false,"stage":"review",
      "stage_kind":"code","brief":{"goal":"Review the draft"},"agents":[]},"criteria":[],"rounds":[],"decisions":[]}
    """)
}

func personalRow(_ id: String = "item-1", title: String = "Buy a notebook") -> String {
    """
    {"id":"\(id)","title":"\(title)","notes":"","created_at":"\(stamp)","updated_at":"\(stamp)",
     "due_date":"2026-01-13","remind_at":"\(stamp)","checklist":[{"id":"step-1","title":"Check stock","done":false}]}
    """
}

func revised(_ value: String) -> StubResponse {
    StubResponse(headers: ["ETag": value, "X-Persona-Tasks-Revision": value], json: #"{"revision":"\#(value)"}"#)
}

func requestQuery(_ request: URLRequest) throws -> [String: String] {
    let url = try #require(request.url)
    return Dictionary(uniqueKeysWithValues: (URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? [])
        .compactMap { query in query.value.map { (query.name, $0) } })
}

func jsonBody(_ request: URLRequest) throws -> [String: Any] {
    let body = try #require(request.httpBody)
    return try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
}

actor PausedHub {
    private var requester: CheckedContinuation<(Data, HTTPURLResponse), any Error>?
    private var observer: CheckedContinuation<URLRequest, Never>?
    private var pendingRequest: URLRequest?

    nonisolated var transport: TaskTransport {
        TaskTransport(baseURL: URL(string: "https://example.com")!) { try await self.send($0) }
    }

    private func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try await withCheckedThrowingContinuation { continuation in
            requester = continuation
            pendingRequest = request
            observer?.resume(returning: request)
            observer = nil
        }
    }

    func waitForRequest() async -> URLRequest {
        if let pendingRequest { return pendingRequest }
        return await withCheckedContinuation { observer = $0 }
    }

    func reply(_ response: StubResponse) throws {
        let request = try #require(pendingRequest)
        let continuation = try #require(requester)
        requester = nil
        pendingRequest = nil
        continuation.resume(returning: try response.answer(request))
    }
}
