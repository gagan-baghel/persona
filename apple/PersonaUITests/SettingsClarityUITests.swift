import XCTest

final class SettingsClarityUITests: XCTestCase {
    override func setUp() { continueAfterFailure = false }

    @MainActor func testCallQuietHoursUseTimeLabels() throws {
        let hub = try UITestHub.url("PERSONA_SETTINGS_CALL_HUB", flags: "MOCK_URGENT_CALL=1")
        let app = launch(hub, page: ["-openNotificationSettings", "YES", "-openUrgentCallSettings", "YES"], chinese: true)
        let quiet = app.switches["urgentCall.quiet"].firstMatch
        XCTAssertTrue(app.switches["urgentCall.enabled"].firstMatch.waitForExistence(timeout: 15))
        reveal(quiet, in: app)
        if quiet.value as? String == "0" { tapSwitch(quiet) }

        let start = app.staticTexts["开始"].firstMatch
        reveal(start, in: app)
        XCTAssertTrue(app.staticTexts["结束"].firstMatch.exists)
        XCTAssertFalse(app.staticTexts["发件人"].firstMatch.exists)
    }

    @MainActor func testTranslationExampleFollowsDisplayChoice() throws {
        let app = launch(try UITestHub.url(), page: ["-openTranslationSettings", "YES"])
        let picker = app.buttons["settings.translation.replyMode"].firstMatch
        XCTAssertTrue(picker.waitForExistence(timeout: 15))
        let example = app.descendants(matching: .any)["settings-preview-translation"].firstMatch
        XCTAssertTrue(example.waitForExistence(timeout: 5))

        for choice in ["Translation Only", "Original and Translation"] {
            picker.tap()
            app.buttons[choice].firstMatch.tap()
            XCTAssertEqual(example.value as? String, choice)
        }
    }

    @MainActor func testReplyMotionExampleFollowsSwitch() throws {
        let app = launch(try UITestHub.url(), page: [])
        let appearance = app.descendants(matching: .any)["settings-v2-category-appearance"].firstMatch
        XCTAssertTrue(appearance.waitForExistence(timeout: 15))
        appearance.tap()
        let motion = app.switches["settings-reply-motion"].firstMatch
        reveal(motion, in: app)
        let example = app.descendants(matching: .any)["settings-preview-reply-motion"].firstMatch
        XCTAssertTrue(example.waitForExistence(timeout: 5))
        let wasOn = motion.value as? String == "1"
        XCTAssertEqual(example.value as? String, wasOn ? "On" : "Off")
        tapSwitch(motion)
        XCTAssertEqual(example.value as? String, wasOn ? "Off" : "On")
        tapSwitch(motion)
    }

    @MainActor private func launch(_ hub: String, page: [String], chinese: Bool = false) -> XCUIApplication {
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-dev.openChat", "",
                               "-AppleLanguages", chinese ? "(zh-Hans)" : "(en)", "-AppleLocale", chinese ? "zh_CN" : "en_US"] + page
        app.launchPinned()
        return app
    }

    @MainActor private func reveal(_ element: XCUIElement, in app: XCUIApplication, file: StaticString = #filePath, line: UInt = #line) {
        for _ in 0..<8 where !element.isHittable { app.swipeUp(velocity: .slow) }
        XCTAssertTrue(element.isHittable, "Could not reach \(element)", file: file, line: line)
    }

    @MainActor private func tapSwitch(_ element: XCUIElement) {
        element.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.5)).tap()
    }
}
