import Foundation
import Testing

@testable import PersonaWire

@Suite struct QuestionReadsClientTests {
    @Test func pathEncodesEachOpaqueSegmentExactlyOnce() throws {
        let session = AgentRef(machine: MachineID("node /?#%"), session: SessionID("run:%2F/日本語+"))
        let path = QuestionReadsClient.path(for: session)
        #expect(path == "/api/v1/sessions/node%20%2F%3F%23%25/run%3A%252F%2F%E6%97%A5%E6%9C%AC%E8%AA%9E%2B/question-reads")
        var components = try #require(URLComponents(string: "https://example.com"))
        components.percentEncodedPath = "/hub" + path
        #expect(components.url?.absoluteString == "https://example.com/hub" + path)
        let segments = components.percentEncodedPath.split(separator: "/")
        #expect(segments.count == 7)
        #expect(segments[4].removingPercentEncoding == session.machine.rawValue)
        #expect(segments[5].removingPercentEncoding == session.session.rawValue)
        #expect(components.query == nil)
        #expect(components.fragment == nil)
    }

    @Test func pathKeepsWholeDotSegmentsOpaque() {
        let session = AgentRef(machine: MachineID(".."), session: SessionID("."))
        #expect(QuestionReadsClient.path(for: session) == "/api/v1/sessions/%2E%2E/%2E/question-reads")
    }

    @Test func distinguishesGetFromPostAndUsesTheServerJSONKeys() async throws {
        let session = AgentRef(machine: MachineID("mac"), session: SessionID("main"))
        let client = QuestionReadsClient { request in
            #expect(request.percentEncodedPath == "/api/v1/sessions/mac/main/question-reads")
            switch request.method {
            case .get:
                #expect(request.body == nil)
                return Data(#"{"since":"2026-11-01T09:00:00Z","ids":["u1"],"future":true}"#.utf8)
            case .post:
                let body = try #require(request.body)
                #expect(String(decoding: try JSONEncoder().encode(body), as: UTF8.self) == #"{"ids":["u2"]}"#)
                return Data(#"{"ok":true}"#.utf8)
            }
        }
        let loaded = try await client.load(session)
        #expect(loaded.ids == ["u1"])
        #expect(loaded.since == Date(timeIntervalSince1970: 1793523600))
        try await client.post([try #require(QuestionReadID("u2"))], in: session)
    }

    @Test func postRequiresAnExplicitAcknowledgement() async throws {
        let client = QuestionReadsClient { _ in Data(#"{"ok":false}"#.utf8) }
        let id = try #require(QuestionReadID("u1"))
        await #expect(throws: QuestionReadsClient.InvalidResponse.self) {
            try await client.post([id], in: AgentRef(machine: MachineID("mac"), session: SessionID("main")))
        }
    }

    @Test func inputIDsMatchTheServersUTF8ByteLimit() {
        #expect(QuestionReadID("") == nil)
        #expect(QuestionReadID(String(repeating: "é", count: 128)) != nil)
        #expect(QuestionReadID(String(repeating: "é", count: 129)) == nil)
    }
}
