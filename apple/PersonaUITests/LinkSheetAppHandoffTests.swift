import XCTest

/// Uses scripts/mock/mock_hub.py with MOCK_LINKS=1 and TEST_RUNNER_PERSONA_LINKS_HUB set to its address.
final class LinkSheetAppHandoffTests: XCTestCase {
    override func setUpWithError() throws { continueAfterFailure = false }

    @MainActor func testAppLinksKeepThePageWhenReturningFromMaps() throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_LINKS_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_LINKS=1 (PERSONA_LINKS_HUB)")
        }
        let app = XCUIApplication()
        let maps = XCUIApplication(bundleIdentifier: "com.apple.Maps")
        let address = try XCTUnwrap(hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        let pair = "persona://pair?url=\(address)&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "assistant", "-tab", "assistant", "-openAssistant",
                               "server/b2e4d6f8-0000-4000-8000-000000000001", "-openChatsFresh", "YES"]
        app.launchPinned()

        let link = app.links["App handoff test page"].firstMatch
        XCTAssertTrue(link.waitForExistence(timeout: 30))
        link.tap()
        let page = app.webViews.firstMatch
        let direct = page.links["Open Maps link"]
        XCTAssertTrue(direct.waitForExistence(timeout: 15))
        shot(app, "Handoff page")

        // The link changes text in the live DOM. This text would be lost if returning reloaded the page.
        let retainedText = page.staticTexts["Maps link selected"]
        direct.tap()
        verifyHandoff(maps, returningTo: app, retainedText: retainedText, shotName: "Maps from link")
        shot(app, "Returned to page")

        page.buttons["Open Maps with script"].tap()
        // WebPageView presents this as a native alert. Match its labels in the Persona scheme's zh-Hans locale.
        let confirmation = app.alerts
            .containing(.staticText, identifier: "要在其他 App 中打开此链接吗？")["确认"]
        XCTAssertTrue(confirmation.waitForExistence(timeout: 5))
        XCTAssertEqual(app.state, .runningForeground)
        shot(app, "Handoff confirmation")
        confirmation.buttons["确定"].tap()
        verifyHandoff(maps, returningTo: app, retainedText: retainedText, shotName: "Maps from script")

        // The target=_blank anchor is a link activation and should open Maps directly.
        page.links["Open Maps in new window"].tap()
        verifyHandoff(maps, returningTo: app, retainedText: retainedText, shotName: "Maps from popup")
    }

    @MainActor private func verifyHandoff(_ maps: XCUIApplication, returningTo app: XCUIApplication,
                                          retainedText: XCUIElement, shotName: String) {
        XCTAssertTrue(maps.wait(for: .runningForeground, timeout: 10), "Maps did not open")
        shot(maps, shotName)
        app.activate()
        XCTAssertTrue(app.buttons["link-close"].waitForExistence(timeout: 10), "LinkSheet closed after switching apps")
        XCTAssertTrue(retainedText.waitForExistence(timeout: 5), "The page did not keep its live content")
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
