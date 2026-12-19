import XCTest

/// Settings › Agent › "Changed files after each reply" (#23287) against scripts/mock/mock_hub.py with
/// MOCK_TURN_CHANGES (PERSONA_MOCK_HUB): the switch is the hub's, off by default; turned on in Settings, the finished
/// blog migration's chat ends with the Changed files card, and turned off (on the hub, as from another device) it ends
/// without one. With MOCK_TURN_CHANGES=old the hub has no switch: it shows off and unavailable, and the card stays off.
/// With PERSONA_SHOTS set it writes what it saw there (PERSONA_SHOTS_APPEARANCE names the appearance).
final class TurnChangesSettingUITests: XCTestCase {
    private var hub: String!
    private static let blog = "studio/a1f3c2d4-0000-4000-8000-000000000003"

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let value = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else { throw XCTSkip("needs scripts/mock/mock_hub.py") }
        hub = value
    }

    /// The switch's route on the mock: its status and answer.
    @MainActor private func settings(_ method: String = "GET", shown: Bool? = nil) async throws -> (Int, [String: Any]) {
        var r = URLRequest(url: try XCTUnwrap(URL(string: hub + "/api/v1/agents/turn-changes/settings")))
        r.httpMethod = method
        r.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        if let shown {
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
            r.httpBody = try JSONSerialization.data(withJSONObject: ["shown": shown])
        }
        let (data, response) = try await URLSession.shared.data(for: r)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        return (status, (try? JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:])
    }

    @MainActor private func launch(_ arguments: [String]) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // the look follows the simulator's appearance (`simctl ui appearance`), set by the run for light and dark
        app.launchArguments = ["-pairURL", pair, "-dev.openChat", "", "-ui.scheme", "system"] + arguments
        app.launchPinned()
        dismissPermissionPrompt()
        return app
    }

    /// The notification permission prompt left over from launch, declined; any other alert is left alone.
    @MainActor private func dismissPermissionPrompt() {
        let board = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["不允许", "Don’t Allow", "Don't Allow"] where board.alerts.buttons[label].waitForExistence(timeout: 1) {
            board.alerts.buttons[label].tap()
            return
        }
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        let image = app.screenshot()
        let a = XCTAttachment(screenshot: image)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try image.pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/\(name)-\(appearance).png"))
    }

    /// Scrolls until `e` is on screen and clear of the bars.
    @MainActor private func reveal(_ e: XCUIElement, in app: XCUIApplication) {
        let band = app.windows.firstMatch.frame.insetBy(dx: 0, dy: 140)
        for _ in 0..<10 where !(e.exists && e.isHittable && band.contains(CGPoint(x: band.midX, y: e.frame.midY))) {
            let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.7))
            let to = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
            from.press(forDuration: 0.05, thenDragTo: to)
        }
    }

    @MainActor private func agentSettings() -> (XCUIApplication, XCUIElement) {
        let app = launch(["-tab", "settings", "-openAgentSettings", "YES"])
        let toggle = app.switches["settings-turn-changes-card"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 30), "no Changed files switch:\n\(app.debugDescription)")
        reveal(toggle, in: app)
        return (app, toggle)
    }

    /// The blog migration's chat, opened at its end: the answer is there, and the card after it or not.
    @MainActor private func blogChat() -> (XCUIApplication, XCUIElement) {
        let app = launch(["-tab", "dev", "-openSession", Self.blog])
        let answer = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "迁移完成")).firstMatch
        XCTAssertTrue(answer.waitForExistence(timeout: 30), "the blog migration's answer is not drawn:\n\(app.debugDescription)")
        return (app, app.descendants(matching: .any)["turn-changes.card"].firstMatch)
    }

    @MainActor private func hubShows(_ shown: Bool) async throws {
        var now = try await settings().1["shown"] as? Bool
        for _ in 0..<40 where now != shown {
            try await Task.sleep(for: .milliseconds(250))
            now = try await settings().1["shown"] as? Bool
        }
        XCTAssertEqual(now, shown, "the hub's switch")
    }

    @MainActor func testTheSwitchIsTheHubsAndDecidesTheCard() async throws {
        let (status, _) = try await settings()
        guard status == 200 else { throw XCTSkip("this mock hub has no Changed files switch (MOCK_TURN_CHANGES=old)") }
        _ = try await settings("PUT", shown: false)

        var (app, toggle) = agentSettings()
        XCTAssertEqual(toggle.value as? String, "0", "off by default")
        XCTAssertTrue(toggle.isEnabled)
        try shot(app, "settings-off")
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.5)).tap() // the switch, not the label
        let on = expectation(for: NSPredicate(format: "value == '1'"), evaluatedWith: toggle)
        XCTAssertEqual(XCTWaiter.wait(for: [on], timeout: 15), .completed, "the switch did not turn on")
        try await hubShows(true)
        try shot(app, "settings-on")
        app.terminate()

        var card: XCUIElement
        (app, card) = blogChat()
        XCTAssertTrue(card.waitForExistence(timeout: 15), "no Changed files card with the switch on:\n\(app.debugDescription)")
        try shot(app, "chat-on")
        app.terminate()

        _ = try await settings("PUT", shown: false) // off on the hub, as from another device
        (app, card) = blogChat()
        try await Task.sleep(for: .seconds(2)) // the lines are built: a card would be drawn by now
        XCTAssertFalse(card.exists, "a Changed files card with the switch off")
        try shot(app, "chat-off")
        app.terminate()

        (app, toggle) = agentSettings()
        XCTAssertEqual(toggle.value as? String, "0", "the other device's choice")
    }

    @MainActor func testAnOlderHubKeepsItOffAndSaysWhy() async throws {
        let (status, _) = try await settings()
        guard status == 404 else { throw XCTSkip("this mock hub has the switch (run with MOCK_TURN_CHANGES=old)") }
        var (app, toggle) = agentSettings()
        XCTAssertEqual(toggle.value as? String, "0")
        XCTAssertFalse(toggle.isEnabled, "nothing to turn on on a hub without the switch")
        let why = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Persona 服务器")).firstMatch
        XCTAssertTrue(why.exists, "no note to update the hub:\n\(app.debugDescription)")
        try shot(app, "settings-old")
        app.terminate()

        var card: XCUIElement
        (app, card) = blogChat()
        try await Task.sleep(for: .seconds(2)) // the lines are built: a card would be drawn by now
        XCTAssertFalse(card.exists, "a Changed files card on a hub without the switch")
        try shot(app, "chat-old")
    }
}
