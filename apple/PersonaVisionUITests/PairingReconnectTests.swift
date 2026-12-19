import Foundation
import XCTest

final class PairingReconnectTests: XCTestCase {
    override func setUp() {
        super.setUp()
        continueAfterFailure = false
    }

    @MainActor func testLightPairAndReconnect() async throws {
        try await pairAndReconnect(appearance: "light")
    }

    @MainActor func testDarkPairAndReconnect() async throws {
        try await pairAndReconnect(appearance: "dark")
    }

    @MainActor private func pairAndReconnect(appearance: String) async throws {
        let mock = try VisionMockHub()
        try await waitUntil("the fresh mock Hub to answer the preflight reads") {
            let initial = try await mock.restartState()
            let initialClients = try await mock.clients()
            let validCode = try await mock.status(token: mock.code)
            let unissued = try await mock.status(token: "jd_mock_1")
            XCTAssertEqual(initial.restarts, 0)
            XCTAssertTrue(initialClients.isEmpty, "Each appearance needs its own fresh mock")
            XCTAssertEqual(validCode, 200, "The mock must accept the supplied one-time code")
            XCTAssertEqual(unissued, 401, "The mock must enforce one-time pairing and start without device credentials")
            return true
        }

        let app = XCUIApplication()
        app.launchArguments = ["-ui.scheme", appearance]
        app.launch()
        defer { app.terminate() }
        let welcome = app.buttons["welcome.pair"]
        XCTAssertTrue(welcome.waitForExistence(timeout: 20), "Start each invocation with an unpaired simulator")
        welcome.tap()
        let field = app.textFields["pair.link"]
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText(try mock.pairingLink())
        let submit = app.buttons["pair.link.confirm"]
        XCTAssertTrue(submit.wait(for: \.isHittable, toEqual: true, timeout: 10))
        submit.tap()
        let approve = app.buttons["pair.confirm"]
        XCTAssertTrue(approve.wait(for: \.isHittable, toEqual: true, timeout: 10))
        let beforeApproval = try await mock.status(token: "jd_mock_1")
        XCTAssertEqual(beforeApproval, 401, "The exchange must wait for Connect")
        try await capture("pairing", appearance)
        approve.tap()

        // The mock accepts its temporary token until the first exchange plus its grace period.
        // After it expires, only a device credential can complete a new /api/v1/ws handshake.
        try await waitUntil("the exchanged pairing code to expire") {
            try await mock.status(token: mock.code) == 401
        }
        let issued = try await mock.status(token: "jd_mock_1")
        XCTAssertEqual(issued, 200, "The first device credential must now be usable")
        try await waitUntil("the initial WebSocket to deliver sessions") {
            try await mock.clients().contains(where: \.ready)
        }
        try await verifyPaired(app)
        try await capture("paired", appearance)

        let beforeRestart = Set(try await mock.clients().map(\.id))
        let restarted = try await mock.restartState(gapMilliseconds: 1500)
        XCTAssertEqual(restarted.restarts, 1)
        try await waitUntil("a new device-authenticated WebSocket after the hub restart") {
            try await mock.clients().contains { $0.ready && !beforeRestart.contains($0.id) }
        }
        try await verifyPaired(app)
        try await capture("restart-reconnected", appearance)

        app.terminate()
        XCTAssertTrue(app.wait(for: .notRunning, timeout: 10))
        try await waitUntil("the restarted connection to close after termination") {
            try await !mock.clients().contains { $0.connected && !beforeRestart.contains($0.id) }
        }
        let beforeRelaunch = Set(try await mock.clients().map(\.id))
        app.launch()
        try await waitUntil("a new device-authenticated WebSocket after cold launch") {
            try await mock.clients().contains { $0.ready && !beforeRelaunch.contains($0.id) }
        }
        try await verifyPaired(app)
        // mock_hub.py numbers every issued token sequentially for the lifetime of this process.
        let secondCredential = try await mock.status(token: "jd_mock_2")
        XCTAssertEqual(secondCredential, 401, "A second exchange issued another credential")
        try await capture("cold-reconnected", appearance)
    }

    @MainActor private func verifyPaired(_ app: XCUIApplication) async throws {
        // RootView can show engine selection, the onboarding checklist, or the visionOS tab ornament.
        try await waitUntil("a paired Persona Vision screen") {
            guard !app.buttons["welcome.pair"].exists, !app.buttons["pair.confirm"].exists else { return false }
            return app.staticTexts["Which engine does this computer use?"].exists
                || app.buttons["engine.save"].exists || app.buttons["checklist.later"].exists
                || app.buttons["checklist.done"].exists || app.tabBars.firstMatch.exists || app.buttons["Persona"].exists
        }
    }

    @MainActor private func waitUntil(_ description: String, _ condition: @MainActor () async throws -> Bool) async throws {
        let clock = ContinuousClock()
        let deadline = clock.now.advanced(by: .seconds(40))
        var timedOutReads = 0
        repeat {
            do {
                if try await condition() { return }
            } catch let error as URLError where error.code == .timedOut {
                timedOutReads += 1
            }
            try await Task.sleep(for: .milliseconds(250))
        } while clock.now < deadline
        XCTFail("Timed out waiting for \(description) (\(timedOutReads) timed-out reads)")
    }
}

private extension VisionMockHub {
    struct Client: Decodable {
        let id: String
        let connected: Bool
        let session_frames: Int
        var ready: Bool { connected && session_frames > 0 }
    }

    func clients() async throws -> [Client] {
        struct History: Decodable { let clients: [Client] }
        let (data, response) = try await get(base.appendingPathComponent("mock/ws_clients"))
        XCTAssertEqual(response.statusCode, 200)
        return try JSONDecoder().decode(History.self, from: data).clients
    }

    struct Restart: Decodable { let restarts: Int }

    func restartState(gapMilliseconds: Int? = nil) async throws -> Restart {
        var url = base.appendingPathComponent("mock/restart")
        if let gapMilliseconds {
            url.append(queryItems: [URLQueryItem(name: "gap_ms", value: String(gapMilliseconds))])
        }
        let (data, response) = try await get(url)
        XCTAssertEqual(response.statusCode, 200, "Start the mock with MOCK_RESTART=1")
        return try JSONDecoder().decode(Restart.self, from: data)
    }

    func status(token: String) async throws -> Int {
        let (_, response) = try await get(base.appendingPathComponent("api/v1/machines"), token: token)
        return response.statusCode
    }

    private func get(_ url: URL, token: String? = nil) async throws -> (Data, HTTPURLResponse) {
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 5)
        if let token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        let (data, response) = try await URLSession.shared.data(for: request)
        return (data, try XCTUnwrap(response as? HTTPURLResponse))
    }
}
