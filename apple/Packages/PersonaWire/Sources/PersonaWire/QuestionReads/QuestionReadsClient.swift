import Foundation

/// The entry ID of the user input that the answer belongs to.
public nonisolated struct QuestionReadID: Hashable, Sendable {
    public let rawValue: String

    public init?(_ rawValue: String) {
        guard !rawValue.isEmpty, rawValue.utf8.count <= 256 else { return nil }
        self.rawValue = rawValue
    }
}

/// The HTTP contract documented in docs/protocol/protocol.md, "Question reads".
public nonisolated struct QuestionReadsClient: Sendable {
    public enum Method: String, Sendable {
        case get = "GET"
        case post = "POST"
    }

    public struct Request: Sendable {
        public let method: Method
        public let percentEncodedPath: String
        public let body: MarkRequest?
    }

    public struct MarkRequest: Encodable, Sendable {
        public let ids: [String]
    }

    /// The transport throws this for an HTTP failure, including responses without a JSON body.
    public struct HTTPFailure: Error, Sendable {
        public let status: Int

        public init(status: Int) {
            self.status = status
        }

        var isUnsupported: Bool { status == 404 || status == 405 }
    }

    enum InvalidResponse: Error {
        case missingAcknowledgement
    }

    struct LoadedReads: Decodable {
        let since: Date
        let ids: [String]

        private enum CodingKeys: String, CodingKey {
            case since, ids
        }

        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            let timestamp = try container.decode(String.self, forKey: .since)
            guard let since = JSON.parseDate(timestamp) else {
                throw DecodingError.dataCorruptedError(forKey: .since, in: container, debugDescription: "Invalid question reads timestamp")
            }
            self.since = since
            ids = try container.decode([String].self, forKey: .ids)
        }
    }

    private struct MarkResponse: Decodable {
        let ok: Bool
    }

    static let batchLimit = 200

    /// Returns the successful response body through the app's authenticated Hub transport.
    public typealias Send = @Sendable (Request) async throws -> Data
    private let send: Send

    public init(send: @escaping Send) {
        self.send = send
    }

    public static func path(for session: AgentRef) -> String {
        let machine = HubPath.segment(session.machine.rawValue)
        let id = HubPath.segment(session.session.rawValue)
        return "/api/v1/sessions/\(machine)/\(id)/question-reads"
    }

    func load(_ session: AgentRef) async throws -> LoadedReads {
        let data = try await send(Request(method: .get, percentEncodedPath: Self.path(for: session), body: nil))
        return try JSONDecoder().decode(LoadedReads.self, from: data)
    }

    func post(_ ids: [QuestionReadID], in session: AgentRef) async throws {
        let body = MarkRequest(ids: ids.map(\.rawValue))
        let data = try await send(Request(method: .post, percentEncodedPath: Self.path(for: session), body: body))
        guard try JSONDecoder().decode(MarkResponse.self, from: data).ok else {
            throw InvalidResponse.missingAcknowledgement
        }
    }
}
