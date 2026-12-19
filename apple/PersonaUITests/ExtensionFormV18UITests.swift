import XCTest

/// Opens an ordinary extension page over HTTP using Fixtures/extension_forms_hub.py.
final class ExtensionFormV18UITests: XCTestCase {
    @MainActor func testLocalFormDisclosureCopyAndSheet() throws {
        continueAfterFailure = false
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_FORM_HUB"] else {
            throw XCTSkip("Requires the extension_forms_hub.py loopback fixture")
        }
        let app = XCUIApplication()
        app.launchArguments = ["-pairURL", "persona://pair?url=\(hub)&token=mock", "-openExtension", "showcase",
                               "-openExtensionPage", "registration", "-tab", "settings", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launchPinned()
        let venue = app.buttons["plugin-ui-fold-venue"].firstMatch
        let access = app.buttons["plugin-ui-fold-access"].firstMatch
        let address = app.staticTexts["Meet in the garden room."].firstMatch
        let copy = app.buttons["plugin-ui-action-copy-entry"].firstMatch
        XCTAssertTrue(venue.waitForExistence(timeout: 25), app.debugDescription)
        XCTAssertTrue(address.exists)
        XCTAssertFalse(copy.exists)
        capture(app, "form")
        access.tap()
        XCTAssertTrue(copy.exists)
        XCTAssertTrue(address.exists)
        venue.tap()
        XCTAssertFalse(address.exists)
        XCTAssertTrue(copy.exists)
        copy.tap()
        XCTAssertTrue(app.staticTexts["Entry code copied"].firstMatch.waitForExistence(timeout: 5))
        let first = app.textFields["plugin-ui-field-first"].firstMatch
        first.tap()
        first.typeText("a")
        let badge = app.textFields["plugin-ui-field-badge"].firstMatch
        XCTAssertEqual(first.value as? String, "Sama")
        XCTAssertEqual(badge.value as? String, "Sama")
        if app.keyboards.firstMatch.exists { app.swipeDown() }
        let open = app.buttons["plugin-ui-action-guest"].firstMatch
        if !open.isHittable { app.swipeUp() }
        open.tap()
        let close = app.buttons["plugin-ui-sheet-close"].firstMatch
        XCTAssertTrue(close.waitForExistence(timeout: 10))
        let guestFields = app.textFields.matching(identifier: "plugin-ui-field-first")
        let guest = guestFields.matching(NSPredicate(format: "value == %@", "Guest")).firstMatch
        XCTAssertTrue(app.staticTexts["Guest name"].firstMatch.waitForExistence(timeout: 10))
        XCTAssertTrue(guest.waitForExistence(timeout: 5))
        capture(app, "sheet")
        guest.tap()
        guest.typeText("b")
        XCTAssertTrue(guestFields.matching(NSPredicate(format: "value == %@", "Guestb")).firstMatch.exists)
        close.tap()
        XCTAssertTrue(badge.waitForExistence(timeout: 5))
        XCTAssertEqual(badge.value as? String, "Sama")
        XCTAssertFalse(address.exists)
        XCTAssertTrue(copy.exists)
    }

    @MainActor private func capture(_ app: XCUIApplication, _ name: String) {
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = name
        shot.lifetime = .keepAlways
        add(shot)
    }
}
