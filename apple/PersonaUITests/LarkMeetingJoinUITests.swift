import XCTest

/// End-to-end UI tests and screenshot capture for sending the Persona Feishu meeting bot into a
/// meeting the owner picks (phase 1, docs/protocol/protocol.md "Joining a Feishu meeting the owner picks")
/// against `scripts/mock/mock_hub.py` with `MOCK_LARK_MEETING_JOIN=1` (no real Feishu APIs).
///
/// Set `PERSONA_MOCK_HUB=http://127.0.0.1:<port>`, `PERSONA_SHOTS=<dir>`, and
/// `PERSONA_SHOTS_APPEARANCE=light|dark` to capture review screenshots of every state.
final class LarkMeetingJoinUITests: XCTestCase {
    override func setUpWithError() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else { return }
        try get(hub, "/mock/reset")
        try get(hub, "/mock/lark-meeting-join?feature=1&calendar=ready&join=joined&delay=0")
    }

    /// Walks through every picker, authorization, status-card, and Recording Elsewhere state
    /// against `lark_meeting_join_mock.py` and captures light/dark screenshots when `PERSONA_SHOTS` is set.
    @MainActor func testPickerAuthorizationStatusCardsAndElsewhere() throws {
        let hub = try mockHub()
        let appearance = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] == "dark" ? "dark" : "light"
        XCUIDevice.shared.appearance = appearance == "dark" ? .dark : .light

        let app = XCUIApplication()
        app.launchArguments = [
            "-pairURL", pair(hub),
            "-ui.scheme", appearance,
            "-tab", "assistant",
            "-openShellPage", "recordings",
            "-larkJoinHoldJoined",
        ]
        app.launchPinned()

        // 1. Meetings page with "Feishu Meeting" entry row in Quick Start.
        let entry = element(app, "meeting-lark-entry")
        XCTAssertTrue(entry.waitForExistence(timeout: 20), "Feishu Meeting row missing:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "entry")

        // 2. Picker with upcoming meetings (calendar=ready).
        entry.tap()
        let firstEvent = app.descendants(matching: .any).matching(identifier: "lark-upcoming-event").firstMatch
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10), "Upcoming Feishu events missing:\n\(app.debugDescription)")
        firstEvent.tap()
        sleep(1)
        try shot(app, "picker")
        closePicker(app)

        // 3. Calendar authorization row: needs_grant -> Allow.
        try get(hub, "/mock/lark-meeting-join?calendar=needs_grant")
        entry.tap()
        let allowBtn = app.buttons["lark-grant-allow"].firstMatch
        XCTAssertTrue(allowBtn.waitForExistence(timeout: 10), "Allow button missing:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "auth-needs-grant")

        // Tapping Allow transitions to grant_pending with the tappable Open Feishu link.
        try get(hub, "/mock/lark-meeting-join?grant_after=300")
        allowBtn.tap()
        let openFeishuBtn = app.buttons["lark-grant-open"].firstMatch
        XCTAssertTrue(openFeishuBtn.waitForExistence(timeout: 10), "Open Feishu link missing:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "auth-grant-pending")
        closePicker(app)

        // 4. Status card: waiting for start (with give-up time and Cancel).
        try get(hub, "/mock/lark-meeting-join?calendar=ready&join=waiting&delay=0")
        entry.tap()
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10))
        firstEvent.tap()
        app.buttons["lark-join-submit"].firstMatch.tap()
        let waitingCard = element(app, "lark-status-waiting")
        XCTAssertTrue(waitingCard.waitForExistence(timeout: 10), "Waiting card missing:\n\(app.debugDescription)")
        XCTAssertTrue(element(app, "lark-status-give-up").exists, "Give-up time missing")
        XCTAssertFalse(entry.isEnabled, "Feishu Meeting row must be disabled while a meeting join is waiting")
        sleep(1)
        try shot(app, "status-waiting")

        // Cancel stops the wait via POST /api/v1/recordings/{id}/stop.
        app.buttons["lark-status-cancel"].firstMatch.tap()
        XCTAssertTrue(waitFor(10) { !waitingCard.exists }, "Waiting card stayed after Cancel")

        // 5. Status card: failed with action=password (SecretField + Try Again + Record on This Device Instead).
        try get(hub, "/mock/lark-meeting-join?calendar=ready&join=failed&reason=password_required&delay=0")
        entry.tap()
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10))
        firstEvent.tap()
        app.buttons["lark-join-submit"].firstMatch.tap()
        let failedCard = element(app, "lark-status-failed")
        XCTAssertTrue(failedCard.waitForExistence(timeout: 10), "Failed password card missing:\n\(app.debugDescription)")
        XCTAssertTrue(element(app, "lark-retry-password").exists, "Password field missing")
        XCTAssertTrue(app.buttons["lark-status-retry"].firstMatch.exists, "Try Again button missing")
        XCTAssertTrue(app.buttons["lark-status-record-here"].firstMatch.exists, "Record on This Device Instead missing")
        sleep(1)
        try shot(app, "status-failed-password")
        app.buttons["lark-status-dismiss"].firstMatch.tap()
        XCTAssertTrue(waitFor(5) { !failedCard.exists })

        // 6. Status card: failed with action=enable_permissions -> Enable -> Approve Permissions link.
        try get(hub, "/mock/lark-meeting-join?calendar=ready&join=failed&reason=no_permission&permissions=apply&delay=0")
        entry.tap()
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10))
        firstEvent.tap()
        app.buttons["lark-join-submit"].firstMatch.tap()
        XCTAssertTrue(failedCard.waitForExistence(timeout: 10))
        let enableBtn = app.buttons["lark-permissions-enable"].firstMatch
        XCTAssertTrue(enableBtn.waitForExistence(timeout: 5), "Enable Meeting Permissions missing")
        enableBtn.tap()
        XCTAssertTrue(app.buttons["lark-permissions-link"].firstMatch.waitForExistence(timeout: 10),
                      "Approve Permissions link missing after configure:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "status-failed-permissions")
        app.buttons["lark-status-dismiss"].firstMatch.tap()
        XCTAssertTrue(waitFor(5) { !failedCard.exists })

        // 7. Status card: failed with retryable=false, action=none (ONLY Record on This Device Instead + Dismiss).
        try get(hub, "/mock/lark-meeting-join?calendar=ready&join=failed&reason=meeting_not_found&delay=0")
        entry.tap()
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10))
        firstEvent.tap()
        app.buttons["lark-join-submit"].firstMatch.tap()
        XCTAssertTrue(failedCard.waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["lark-status-retry"].firstMatch.exists, "Non-retryable failure must not show Try Again")
        XCTAssertFalse(element(app, "lark-retry-password").exists, "action=none must not show password field")
        XCTAssertFalse(app.buttons["lark-permissions-enable"].firstMatch.exists, "action=none must not show permissions button")
        XCTAssertTrue(app.buttons["lark-status-record-here"].firstMatch.exists)
        sleep(1)
        try shot(app, "status-failed-none")
        app.buttons["lark-status-dismiss"].firstMatch.tap()
        XCTAssertTrue(waitFor(5) { !failedCard.exists })

        // 8. Status card: joining (delayed response) -> transitions to joined, then Recording Elsewhere shows bot.
        try get(hub, "/mock/lark-meeting-join?calendar=ready&join=joined&delay=3")
        entry.tap()
        XCTAssertTrue(firstEvent.waitForExistence(timeout: 10))
        firstEvent.tap()
        app.buttons["lark-join-submit"].firstMatch.tap()
        let joiningCard = element(app, "lark-status-joining")
        XCTAssertTrue(joiningCard.waitForExistence(timeout: 5), "Joining card missing:\n\(app.debugDescription)")
        try shot(app, "status-joining")

        let joinedCard = element(app, "lark-status-joined")
        XCTAssertTrue(joinedCard.waitForExistence(timeout: 15), "Joined card missing:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "status-joined")

        // Open Meeting opens the bot's recording page (`KnowledgeDetailView`), then returning shows Recording Elsewhere.
        app.buttons["lark-status-open"].firstMatch.tap()
        XCTAssertTrue(element(app, "kb-recording-device").waitForExistence(timeout: 15),
                      "Bot recording detail did not open:\n\(app.debugDescription)")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        // Recording Elsewhere row lists the bot recording as Feishu meeting bot, not a phone.
        let elsewhereRow = element(app, "meeting-elsewhere")
        XCTAssertTrue(elsewhereRow.waitForExistence(timeout: 15), "Recording Elsewhere bot row missing:\n\(app.debugDescription)")
        sleep(1)
        try shot(app, "elsewhere-lark")
    }

    /// Without the `lark_meeting_join` capability, nothing Feishu-join-related appears on the Meetings page.
    @MainActor func testHiddenWithoutCapability() throws {
        let hub = try mockHub()
        let appearance = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] == "dark" ? "dark" : "light"
        XCUIDevice.shared.appearance = appearance == "dark" ? .dark : .light
        try get(hub, "/mock/lark-meeting-join?feature=0")

        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair(hub), "-ui.scheme", appearance, "-tab", "assistant", "-openShellPage", "recordings"]
        app.launchPinned()

        XCTAssertTrue(app.buttons["recording-meeting-start"].waitForExistence(timeout: 20), app.debugDescription)
        sleep(2)
        XCTAssertFalse(element(app, "meeting-lark-entry").exists, "Feishu Meeting row must stay hidden without capability")
    }

    // MARK: Helpers

    @MainActor private func closePicker(_ app: XCUIApplication) {
        let close = app.buttons["lark-join-close"].firstMatch
        if close.waitForExistence(timeout: 3) {
            close.tap()
        } else {
            app.swipeDown()
        }
        _ = waitFor(5) { !app.buttons["lark-join-submit"].firstMatch.exists }
    }

    @MainActor private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: id).firstMatch
    }

    @MainActor private func waitFor(_ seconds: TimeInterval = 10, _ ok: () -> Bool) -> Bool {
        let deadline = Date.now.addingTimeInterval(seconds)
        while Date.now < deadline {
            if ok() { return true }
            usleep(200_000)
        }
        return ok()
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/lark-join-\(appearance)-\(name).png"))
    }

    private func mockHub() throws -> String {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("Requires PERSONA_MOCK_HUB")
        }
        return hub
    }

    private func pair(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    private func get(_ hub: String, _ path: String) throws {
        var request = URLRequest(url: URL(string: hub + path)!)
        request.httpMethod = "GET"
        let done = expectation(description: path)
        var failure: Error?
        URLSession.shared.dataTask(with: request) { _, resp, err in
            if let err { failure = err }
            else if let http = resp as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                failure = NSError(domain: "LarkMeetingJoinUITests", code: http.statusCode)
            }
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 5)
        if let failure { throw failure }
    }
}
