import CryptoKit
import Foundation
import Network
import XCTest
@testable import PersonaMacKit

/// A plain-TCP HTTP server on the loopback (Network.framework) for the tests below: it records the head of every request
/// (the request target exactly as sent, header names lowercased) and answers it as `answer` says. A WebSocket upgrade it
/// accepts gets one text frame and stays open.
final class LoopbackHTTPServer: @unchecked Sendable {
    struct Head: Sendable {
        let target: String
        let headers: [String: String]
    }

    enum Answer: Sendable {
        case status(Int, location: String?)
        case webSocket(frame: String)
    }

    private let listener: NWListener
    private let queue = DispatchQueue(label: "loopback-http")
    private let answer: @Sendable (Head) -> Answer
    private var heads: [Head] = []
    private var connections: [NWConnection] = []

    init(answer: @escaping @Sendable (Head) -> Answer) throws {
        let params = NWParameters.tcp
        params.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
        listener = try NWListener(using: params)
        self.answer = answer
        listener.newConnectionHandler = { [weak self] connection in self?.accept(connection) }
        let ready = DispatchSemaphore(value: 0)
        listener.stateUpdateHandler = { state in
            switch state {
            case .ready, .failed, .cancelled: ready.signal()
            default: break
            }
        }
        listener.start(queue: queue)
        guard ready.wait(timeout: .now() + 5) == .success, port != 0 else { throw URLError(.cannotConnectToHost) }
    }

    var port: UInt16 { listener.port?.rawValue ?? 0 }
    var base: URL { URL(string: "http://127.0.0.1:\(port)")! }
    var received: [Head] { queue.sync { heads } }

    func stop() {
        listener.cancel()
        queue.sync { connections.forEach { $0.cancel() } }
    }

    private func accept(_ connection: NWConnection) {
        connections.append(connection)
        connection.start(queue: queue)
        read(connection, Data())
    }

    private func read(_ connection: NWConnection, _ buffer: Data) {
        connection.receive(minimumIncompleteLength: 1, maximumLength: 64 << 10) { [weak self] data, _, done, error in
            guard let self else { return }
            var buffer = buffer
            if let data { buffer.append(data) }
            if let end = buffer.range(of: Data("\r\n\r\n".utf8)) {
                self.respond(connection, String(decoding: buffer[..<end.lowerBound], as: UTF8.self))
            } else if error == nil, !done {
                self.read(connection, buffer)
            }
        }
    }

    private func respond(_ connection: NWConnection, _ text: String) {
        let lines = text.components(separatedBy: "\r\n")
        let requestLine = lines.first?.split(separator: " ") ?? []
        var headers: [String: String] = [:]
        for line in lines.dropFirst() {
            guard let colon = line.firstIndex(of: ":") else { continue }
            headers[line[..<colon].lowercased()] = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
        }
        let head = Head(target: requestLine.count > 1 ? String(requestLine[1]) : "", headers: headers)
        heads.append(head)
        switch answer(head) {
        case let .status(code, location):
            var reply = "HTTP/1.1 \(code) Test\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n"
            if let location { reply += "Location: \(location)\r\n" }
            reply += "\r\n{}"
            connection.send(content: Data(reply.utf8), completion: .contentProcessed { _ in connection.cancel() })
        case let .webSocket(frame):
            let key = (headers["sec-websocket-key"] ?? "") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
            let accept = Data(Insecure.SHA1.hash(data: Data(key.utf8))).base64EncodedString()
            var reply = Data(("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                + "Sec-WebSocket-Accept: \(accept)\r\n\r\n").utf8)
            let payload = Data(frame.utf8)
            precondition(payload.count < 126, "one short frame")
            reply.append(contentsOf: [0x81, UInt8(payload.count)]) // FIN, text; a server's frame is not masked
            reply.append(payload)
            connection.send(content: reply, completion: .contentProcessed { _ in })
        }
    }
}

/// Every Mac request carries the device token in `Authorization`; a redirect is followed only within its origin.
final class HubRedirectTests: XCTestCase {
    func testRedirectsStayOnTheOrigin() {
        func follows(_ from: String, _ to: String) -> Bool {
            var original = URLRequest(url: URL(string: from)!)
            original.setValue("Bearer jd_sample", forHTTPHeaderField: "Authorization")
            var next = URLRequest(url: URL(string: to)!)
            next.setValue("Bearer jd_sample", forHTTPHeaderField: "Authorization")
            return PinnedSessionDelegate.redirect(next, from: original) != nil
        }
        XCTAssertTrue(follows("https://hub.example.com:18663/api/v1/a", "https://hub.example.com:18663/api/v1/b"))
        XCTAssertTrue(follows("https://hub.example.com/api/v1/a", "https://HUB.example.com:443/api/v1/b"), "case and the default port")
        XCTAssertTrue(follows("wss://hub.example.com/api/v1/ws", "https://hub.example.com/api/v1/ws"), "a socket's origin is its https one")
        XCTAssertFalse(follows("https://hub.example.com/api/v1/a", "https://other.example.com/api/v1/a"), "another host")
        XCTAssertFalse(follows("https://hub.example.com:18663/api/v1/a", "https://hub.example.com:18664/api/v1/a"), "another port")
        XCTAssertFalse(follows("https://hub.example.com/api/v1/a", "http://hub.example.com/api/v1/a"), "plaintext")
        XCTAssertFalse(follows("wss://hub.example.com/api/v1/ws", "wss://other.example.com/api/v1/ws"), "a socket to another host")
        XCTAssertFalse(follows("https://hub.example.com/api/v1/a", "https://team.cloudflareaccess.com/login"), "Access's login")
        XCTAssertNil(PinnedSessionDelegate.redirect(URLRequest(url: URL(string: "https://hub.example.com/b")!), from: nil),
                     "without the original request there is no origin to keep")
    }

    /// The rule only says where a redirect may go. What goes with it is URLSession's: the delegate passes its proposed
    /// request on unchanged, as iOS's does (on macOS 26 that request no longer has a caller-set `Authorization`).
    func testRESTFollowsARedirectOnItsOrigin() async throws {
        let hub = try LoopbackHTTPServer { head in head.target == "/api/v1/old" ? .status(302, location: "/api/v1/new") : .status(200, location: nil) }
        defer { hub.stop() }
        let client = HubClient(base: hub.base, token: "jd_sample", transport: URLSessionTransport(pin: nil))
        _ = try await client.get("/api/v1/old")
        XCTAssertEqual(hub.received.map(\.target), ["/api/v1/old", "/api/v1/new"])
        XCTAssertEqual(hub.received.first?.headers["authorization"], "Bearer jd_sample")
    }

    func testRESTStopsAtARedirectToAnotherOrigin() async throws {
        let elsewhere = try LoopbackHTTPServer { _ in .status(200, location: nil) }
        defer { elsewhere.stop() }
        let location = elsewhere.base.absoluteString + "/api/v1/sessions"
        let hub = try LoopbackHTTPServer { _ in .status(302, location: location) }
        defer { hub.stop() }
        let client = HubClient(base: hub.base, token: "jd_sample", transport: URLSessionTransport(pin: nil))
        do {
            _ = try await client.get("/api/v1/sessions")
            XCTFail("the redirect's own answer is the result")
        } catch {
            XCTAssertEqual(error as? HubError, .http(status: 302, code: nil, message: nil))
        }
        XCTAssertEqual(hub.received.count, 1)
        XCTAssertTrue(elsewhere.received.isEmpty, "another origin (here another port) never gets the request or its token")
    }
}

/// The event socket opens from `HubClient.socketRequest`: the token in `Authorization`, none in the address.
final class HubSocketOpenTests: XCTestCase {
    func testTheSocketOpensWithTheTokenInAHeaderAndNoneInItsAddress() throws {
        let hub = try LoopbackHTTPServer { _ in .webSocket(frame: #"{"type":"hello","protocol":1}"#) }
        defer { hub.stop() }
        let identity = HubClientIdentity(shortVersion: "1.4.0", build: "52")
        let socket = HubSocket(client: HubClient(base: hub.base, token: "jd_sample", transport: MockTransport([]), identity: identity), pin: nil)
        let hello = expectation(description: "the hub's hello arrives")
        socket.onEvent = { event in if event.type == "hello" { hello.fulfill() } }
        socket.start()
        wait(for: [hello], timeout: 10)
        socket.stop()

        let head = try XCTUnwrap(hub.received.first)
        XCTAssertEqual(hub.received.count, 1)
        XCTAssertEqual(head.target,
                       "/api/v1/ws?features=" + MacClientFeatures.socket.joined(separator: ",")
                           + "&client_protocol=2&min_hub_protocol=1&app_build=52")
        XCTAssertFalse(head.target.contains("jd_sample"), "the token stays out of the address")
        XCTAssertFalse(head.target.contains("token="))
        XCTAssertEqual(head.headers["authorization"], "Bearer jd_sample")
        XCTAssertEqual(head.headers["x-persona-client"], "macos-app/1.4.0+52")
        XCTAssertEqual(head.headers["x-persona-client-protocol"], "2")
        XCTAssertEqual(head.headers["x-persona-min-hub-protocol"], "1")
        XCTAssertEqual(head.headers["x-persona-app-build"], "52")
        XCTAssertEqual(head.headers["upgrade"]?.lowercased(), "websocket")
        XCTAssertNil(head.headers["sec-websocket-protocol"], "the header alone authenticates, on hubs old and new")
    }

    func testTheSocketDoesNotFollowARedirectToAnotherOrigin() throws {
        let elsewhere = try LoopbackHTTPServer { _ in .webSocket(frame: #"{"type":"hello"}"#) }
        defer { elsewhere.stop() }
        let location = elsewhere.base.absoluteString + "/api/v1/ws"
        let hub = try LoopbackHTTPServer { _ in .status(302, location: location) }
        defer { hub.stop() }
        let socket = HubSocket(client: HubClient(base: hub.base, token: "jd_sample", transport: MockTransport([])), pin: nil)
        var events: [String] = []
        let failed = expectation(description: "the connection fails and waits to retry")
        failed.assertForOverFulfill = false
        socket.onEvent = { events.append($0.type) }
        socket.onLink = { link in
            if case .retrying = link {
                socket.stop()
                failed.fulfill()
            }
        }
        socket.start()
        wait(for: [failed], timeout: 10)

        XCTAssertEqual(hub.received.count, 1)
        XCTAssertEqual(hub.received.first?.headers["authorization"], "Bearer jd_sample")
        XCTAssertTrue(elsewhere.received.isEmpty, "another origin never gets the upgrade or its token")
        XCTAssertTrue(events.isEmpty)
    }
}
