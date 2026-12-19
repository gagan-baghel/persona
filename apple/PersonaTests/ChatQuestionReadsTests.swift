import Foundation
import PersonaWire
import XCTest
@testable import Persona

@MainActor
final class ChatQuestionReadsTests: XCTestCase {
    private let key = SessionKey(machineID: "computer", sessionID: "conversation")
    private let target = ChatQuestionReadTarget(inputID: "question#2", answeredAt: nil)!

    func testOnlyTheVisibleActiveChatReports() async throws {
        let hub = ChatQuestionReads { nil }
        let display = ChatQuestionReadDisplay()
        display.update(key: key, hub: hub, isActive: true)
        XCTAssertNil(display.opening(for: key))

        display.update(shown: true, key: key, hub: hub, isActive: false)
        let opening = try XCTUnwrap(display.opening(for: key)?.1)
        hub.jump(target, in: opening)
        await hub.drain()
        let inactive = await hub.reporter.snapshot(for: opening.session)
        XCTAssertEqual(inactive?.ids, [])

        display.update(key: key, hub: hub, isActive: true)
        XCTAssertEqual(display.opening(for: key)?.1, opening)
        hub.jump(target, in: opening)
        await hub.drain()
        let active = await hub.reporter.snapshot(for: opening.session)
        XCTAssertEqual(active?.ids, [target.id])

        display.update(shown: false, key: key, hub: hub, isActive: true)
        XCTAssertNil(display.opening(for: key))
        let late = ChatQuestionReadTarget(inputID: "late", answeredAt: nil)!
        hub.jump(late, in: opening)
        await hub.drain()
        let afterClose = await hub.reporter.snapshot(for: opening.session)
        XCTAssertEqual(afterClose?.ids, [target.id])
    }

    func testJumpPostsOwningEntryImmediatelyThroughSessionTransport() async throws {
        let posted = expectation(description: "The explicit jump posts without any layout samples")
        let addressed = SessionKey(machineID: "computer/a", sessionID: "conversation%2Fnext")
        let hub = ChatQuestionReads {
            var api = APIClient(config: .init(url: URL(string: "https://example.com")!, token: "fixture"))
            api.transport = { request in
                XCTAssertEqual(request.path, "/api/v1/sessions/computer%2Fa/conversation%252Fnext/question-reads")
                if request.method == "GET" {
                    return Data(#"{"since":"2026-01-01T00:00:00Z","ids":[]}"#.utf8)
                }
                XCTAssertEqual(request.method, "POST")
                let body = try XCTUnwrap(request.body)
                let ids = try JSONDecoder().decode([String: [String]].self, from: body)
                XCTAssertEqual(ids, ["ids": ["question"]])
                posted.fulfill()
                return Data(#"{"ok":true}"#.utf8)
            }
            return api
        }
        let opening = hub.open(addressed, isActive: true)
        hub.jump(target, in: opening)
        await fulfillment(of: [posted], timeout: 3)
    }

    func testSwitchAndReopenRejectCallbacksFromEarlierOpenings() async {
        let hub = ChatQuestionReads { nil }
        let other = SessionKey(machineID: key.machineID, sessionID: "other")
        let first = hub.open(key, isActive: true)
        hub.jump(target, in: first)
        let second = hub.open(other, isActive: true)
        hub.close(first)
        hub.jump(ChatQuestionReadTarget(inputID: "late", answeredAt: nil)!, in: first)
        hub.jump(ChatQuestionReadTarget(inputID: "second", answeredAt: nil)!, in: second)
        let reopened = hub.open(key, isActive: true)
        hub.jump(ChatQuestionReadTarget(inputID: "stale", answeredAt: nil)!, in: first)

        await hub.drain()
        XCTAssertNotEqual(first, reopened)
        let firstBook = await hub.reporter.snapshot(for: first.session)
        let secondBook = await hub.reporter.snapshot(for: second.session)
        XCTAssertEqual(firstBook?.ids, [target.id])
        XCTAssertEqual(secondBook?.ids, [QuestionReadID("second")!])
    }

    func testReopensAndRetriesPendingIDs() async {
        let failed = expectation(description: "The first send fails")
        let retried = expectation(description: "Reopen sends the pending receipt")
        let attempts = SendAttempts()
        let hub = ChatQuestionReads {
            var api = APIClient(config: .init(url: URL(string: "https://example.com")!, token: "fixture"))
            api.transport = { request in
                if request.method == "GET" {
                    return Data(#"{"since":"2026-01-01T00:00:00Z","ids":[]}"#.utf8)
                }
                let body = try XCTUnwrap(request.body)
                XCTAssertEqual(try JSONDecoder().decode([String: [String]].self, from: body), ["ids": ["question"]])
                if await attempts.next() == 1 {
                    failed.fulfill()
                    throw APIError(status: 503, message: "Try again")
                }
                retried.fulfill()
                return Data(#"{"ok":true}"#.utf8)
            }
            return api
        }
        let first = hub.open(key, isActive: true)
        hub.jump(target, in: first)
        await fulfillment(of: [failed], timeout: 3)
        hub.close(first)
        _ = hub.open(key, isActive: true)
        await fulfillment(of: [retried], timeout: 3)
    }

    func testBodyless404And405StayLocalWithAuthenticatedEncodedRequests() async throws {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [LegacyQuestionReadsProtocol.self]
        let session = URLSession(configuration: configuration)
        defer { session.invalidateAndCancel() }
        let hub = ChatQuestionReads {
            APIClient(config: .init(url: URL(string: "https://example.com/prefix")!, token: "fixture"), session: session)
        }
        for status in [404, 405] {
            let key = SessionKey(machineID: "a/b", sessionID: "legacy \(status)")
            let opening = hub.open(key, isActive: true)
            hub.jump(target, in: opening)
            await hub.drain()
            let deadline = ContinuousClock.now + .seconds(3)
            while await hub.reporter.snapshot(for: opening.session)?.isLocalOnly == false,
                  ContinuousClock.now < deadline { await Task.yield() }
            let snapshot = await hub.reporter.snapshot(for: opening.session)
            XCTAssertEqual(snapshot?.ids, [target.id])
            XCTAssertEqual(snapshot?.isLocalOnly, true, "HTTP \(status)")
            hub.close(opening)
        }
    }

    func testPairingReplacementRetiresTheReporter() throws {
        let config = ServerConfig(url: URL(string: "https://example.com")!, token: "fixture")
        let link = HubLink(group: "", config: config, pins: PinsStore(deps: .init(api: { nil }, report: { _ in }, suffix: "")))
        var pairing = PairedHub(id: "pairing", config: config)
        link.updateQuestionReadPairings([pairing])
        let first = try XCTUnwrap(link.questionReads)
        let opening = first.open(key, isActive: false)
        pairing.hubName = "Hub"
        link.updateQuestionReadPairings([pairing])
        XCTAssertTrue(link.questionReads === first)

        pairing.config.token = "replacement"
        link.updateQuestionReadPairings([pairing])
        XCTAssertNotEqual(link.questionReads?.id, first.id)
        first.setConversationActive(true, for: opening)
        XCTAssertFalse(first.needsObservation(target, in: opening))
        link.updateQuestionReadPairings([])
        XCTAssertNil(link.questionReads)
    }
}

private actor SendAttempts {
    private var count = 0

    func next() -> Int {
        count += 1
        return count
    }
}

private nonisolated final class LegacyQuestionReadsProtocol: URLProtocol, @unchecked Sendable {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let path = URLComponents(url: url, resolvingAgainstBaseURL: false)?.percentEncodedPath
        let base = "/prefix/api/v1/sessions/a%2Fb/legacy%20"
        let status: Int
        if request.httpMethod == "GET", request.value(forHTTPHeaderField: "Authorization") == "Bearer fixture" {
            switch path {
            case base + "404/question-reads": status = 404
            case base + "405/question-reads": status = 405
            default: status = 400
            }
        } else {
            status = 400
        }
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
