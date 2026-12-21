import XCTest

/// Owner-confirmed scoped Agent communication (#31885) against scripts/mock/mock_hub.py with
/// MOCK_AGENT_COMMUNICATION=1 (PERSONA_MOCK_HUB): verifies the default-off Agent communication switch,
/// owner-approval pending banner and confirmed state change, full active grant scope display, and confirmed
/// revocation, capturing Light / Dark / .xxxLarge review screenshots when PERSONA_SHOTS is set.
final class AgentCommunicationUITests: XCTestCase {
    private var hub: String!

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let value = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_AGENT_COMMUNICATION=1 (PERSONA_MOCK_HUB)")
        }
        hub = value
    }

    @MainActor private func call(_ path: String, method: String = "GET") async throws -> Data {
        var request = URLRequest(url: try XCTUnwrap(URL(string: hub + path)))
        request.httpMethod = method
        request.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        return try await URLSession.shared.data(for: request).0
    }

    @MainActor private func prepare() async throws {
        _ = try await call("/mock/reset")
        let body = try JSONSerialization.jsonObject(with: try await call("/api/v1/assistant/standing-authorizations")) as? [String: Any]
        let ids = (body?["authorizations"] as? [[String: Any]] ?? []).compactMap { $0["id"] as? String }
        guard ids.contains("sa_mock_agent_comm") else {
            throw XCTSkip("mock hub has no Agent communication grant: start it with MOCK_AGENT_COMMUNICATION=1")
        }
    }

    @MainActor private func launch(_ page: String) -> XCUIApplication {
        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-dev.openChat", "", "-openAssistantPage", page]
        if let size = ProcessInfo.processInfo.environment["PERSONA_SHOTS_SIZE"] {
            app.launchArguments += ["-UIPreferredContentSizeCategoryName", size]
        }
        app.launchPinned()
        return app
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) throws {
        let env = ProcessInfo.processInfo.environment
        let image = app.screenshot()
        let attachment = XCTAttachment(screenshot: image)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        guard let dir = env["PERSONA_SHOTS"] else { return }
        let device = env["PERSONA_SHOTS_DEVICE"] ?? "iphone"
        let size = env["PERSONA_SHOTS_SIZE"].map { $0.contains("XXXL") ? "-xxxl" : "-" + $0 } ?? ""
        let appearance = env["PERSONA_SHOTS_APPEARANCE"] ?? "unknown"
        try image.pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/agent-comm-\(device)-\(appearance)\(size)-\(name).png"))
    }

    private func element(_ app: XCUIApplication, _ id: String) -> XCUIElement {
        app.descendants(matching: .any)[id].firstMatch
    }

    private func confirmRevoke(_ app: XCUIApplication) -> XCUIElement {
        let byID = app.buttons["standing.confirm"].firstMatch
        if byID.exists { return byID }
        return app.buttons.matching(NSPredicate(format: "label IN %@", ["撤销授权", "Revoke Authorization", "承認を取り消す"])).firstMatch
    }

    @MainActor func testSwitchRequiresApprovalAndScopedGrantRevokes() async throws {
        try await prepare()
        let app = launch("standing")

        let toggle = app.switches["agent-comm.switch"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 20), "missing agent communication switch:\n\(app.debugDescription)")
        XCTAssertEqual(toggle.value as? String, "0", "switch must default off")

        let grantCard = element(app, "agent-comm.grant.sa_mock_agent_comm")
        XCTAssertTrue(grantCard.waitForExistence(timeout: 15), "missing scoped grant card:\n\(app.debugDescription)")
        try shot(app, "overview")

        // Flip switch -> stays off while pending owner confirmation banner appears.
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.5)).tap()
        let checkBtn = app.buttons["agent-comm.pending.check"].firstMatch
        XCTAssertTrue(checkBtn.waitForExistence(timeout: 10), "missing pending approval banner:\n\(app.debugDescription)")
        XCTAssertEqual(toggle.value as? String, "0", "must never pretend saved before owner approves")
        try shot(app, "pending")

        // Approve on hub -> Check Status updates switch to enabled.
        _ = try await call("/mock/outbound-approval?status=approved")
        if checkBtn.exists && checkBtn.isHittable { checkBtn.tap() }
        let saved = element(app, "agent-comm.saved")
        XCTAssertTrue(saved.waitForExistence(timeout: 10), "missing approved confirmation notice:\n\(app.debugDescription)")
        XCTAssertEqual(toggle.value as? String, "1", "switch should reflect server-approved enabled state")

        // Revoke scoped grant -> asks confirmation first, then removes grant.
        let revokeBtn = app.buttons["agent-comm.revoke.sa_mock_agent_comm"].firstMatch
        for _ in 0..<5 where !revokeBtn.isHittable { app.swipeUp() }
        XCTAssertTrue(revokeBtn.waitForExistence(timeout: 10), "missing revoke button:\n\(app.debugDescription)")
        revokeBtn.tap()
        XCTAssertTrue(confirmRevoke(app).waitForExistence(timeout: 5), "missing revoke confirmation:\n\(app.debugDescription)")
        confirmRevoke(app).tap()

        XCTAssertTrue(grantCard.waitForNonExistence(timeout: 10), "revoked grant card should disappear")
    }
}
