import Foundation
import PersonaWire

/// Use the host's authenticated transport with the same credentials and TLS policy as its other Hub requests.
public struct TaskTransport: Sendable {
    public typealias Send = @Sendable (URLRequest) async throws -> (Data, HTTPURLResponse)

    private let baseURL: URL
    private let send: Send

    public init(baseURL: URL, send: @escaping Send) {
        self.baseURL = baseURL
        self.send = send
    }

    package func request(
        _ path: [String],
        method: String = "GET",
        manager: TaskManagerID? = nil,
        query: [URLQueryItem] = [],
        headers: [String: String] = [:],
        body: Data? = nil
    ) async throws -> Response {
        try Task.checkCancellation()
        guard var components = URLComponents(url: baseURL, resolvingAgainstBaseURL: false),
              components.host != nil,
              components.scheme == "https" || components.scheme == "http" else {
            throw TaskRequestError.invalidURL
        }
        let segmentCharacters = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")
        let segments = try path.map { segment in
            guard !segment.isEmpty, segment != ".", segment != "..",
                  let encoded = segment.addingPercentEncoding(withAllowedCharacters: segmentCharacters) else {
                throw TaskRequestError.invalidURL
            }
            return encoded
        }
        let prefix = components.percentEncodedPath.replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
        components.percentEncodedPath = prefix + "/api/v1/" + segments.joined(separator: "/")
        components.queryItems = query.isEmpty ? nil : query
        // Foundation leaves a literal + in queries. Go's form query parser reads it as a space.
        components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        components.fragment = nil
        guard let url = components.url else { throw TaskRequestError.invalidURL }

        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData)
        request.httpMethod = method
        request.httpBody = body
        for (field, value) in headers { request.setValue(value, forHTTPHeaderField: field) }
        if let body, !body.isEmpty { request.setValue("application/json", forHTTPHeaderField: "Content-Type") }
        if let manager { request.setValue(manager.rawValue, forHTTPHeaderField: "X-Persona-Manager") }

        let (data, response) = try await send(request)
        try Task.checkCancellation()
        return Response(data: data, http: response)
    }

    package struct Response: Sendable {
        let data: Data
        let http: HTTPURLResponse

        package func checked() throws -> Response {
            guard (200..<300).contains(http.statusCode) else {
                let error = try? JSONDecoder().decode(ErrorBody.self, from: data)
                throw TaskRequestError.http(status: http.statusCode, code: error?.code, message: error?.error)
            }
            return self
        }

        package func decode<T: Decodable>(_ type: T.Type) throws -> T {
            let decoder = JSONDecoder()
            decoder.dateDecodingStrategy = .custom { decoder in
                let value = try decoder.singleValueContainer()
                guard let date = JSON.parseDate(try value.decode(String.self)) else {
                    throw DecodingError.dataCorruptedError(in: value, debugDescription: "Expected an RFC 3339 timestamp")
                }
                return date
            }
            return try decoder.decode(type, from: checked().data)
        }

        private struct ErrorBody: Decodable {
            let code: String?
            let error: String?
        }
    }
}

public enum TaskRequestError: Error, Equatable, Sendable {
    case invalidURL
    case invalidResponse
    case http(status: Int, code: String?, message: String?)
    case revisionUnavailable
    case revisionConflict(expected: TaskRevision, current: TaskRevision)
    case invalidRevisionScope
    case writeInProgress

    /// A generic proxy or route 404 does not establish that the task is gone.
    public var isTaskNotFound: Bool {
        if case .http(404, "task_not_found", _) = self { return true }
        return false
    }

    /// The hub would not pass a search on (#24893): a manager it would ask does not search. Search the rows loaded.
    public var isSearchUnavailable: Bool {
        if case .http(409, "task_search_unavailable", _) = self { return true }
        return false
    }
}
