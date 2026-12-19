import LocalAuthentication
import XCTest

/// A real WebKit click must reach the native destructive alert. An approved
/// action returns to its own page and switching views discards that browser.
final class WebBundlePageTests: XCTestCase {
    @MainActor func testConsentActionAndStandardView() {
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-webBundleSample", "consent"]
        app.launchPinned()
        let allow = app.buttons["web-bundle-allow"]
        XCTAssertTrue(allow.waitForExistence(timeout: 15), app.debugDescription)
        XCTAssertFalse(app.webViews.firstMatch.exists)
        allow.tap()
        let remove = app.webViews.buttons["Remove"]
        XCTAssertTrue(remove.waitForExistence(timeout: 10), app.debugDescription)
        remove.tap()
        let confirm = app.alerts.buttons.matching(identifier: "web-bundle-confirm").firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), app.debugDescription)
        let alert = XCTAttachment(screenshot: app.screenshot())
        alert.name = "Native destructive confirmation"
        alert.lifetime = .keepAlways
        add(alert)
        app.alerts.buttons.matching(identifier: "web-bundle-cancel").firstMatch.tap()
        XCTAssertTrue(app.alerts.firstMatch.waitForNonExistence(timeout: 5))
        XCTAssertTrue(remove.exists)
        remove.tap()
        XCTAssertTrue(confirm.waitForExistence(timeout: 5))
        confirm.tap()
        XCTAssertTrue(app.webViews.buttons["Removed"].waitForExistence(timeout: 5), app.debugDescription)
        app.buttons["web-bundle-standard"].tap()
        XCTAssertTrue(app.staticTexts["Notes from the coast"].waitForExistence(timeout: 5), app.debugDescription)
        XCTAssertFalse(app.webViews.firstMatch.exists)
        let standard = XCTAttachment(screenshot: app.screenshot())
        standard.name = "Standard view"
        standard.lifetime = .keepAlways
        add(standard)
    }

    @MainActor func testConsentKeepsVerificationAndAllowAccessibleAtLargeText() {
        let app = XCUIApplication()
        app.launchArguments = ["-webBundleSample", "consent", "-UIPreferredContentSizeCategoryName",
                               "UICTContentSizeCategoryAccessibilityXXXL"]
        app.launchPinned()
        let allow = app.buttons["web-bundle-allow"]
        let scroll = app.scrollViews.firstMatch
        XCTAssertTrue(scroll.waitForExistence(timeout: 15))
        for _ in 0..<5 where !allow.isHittable { scroll.swipeUp() }
        XCTAssertTrue(allow.isHittable)
        let row = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@ AND label CONTAINS %@",
                                                                         "copy", "ID")).firstMatch
        XCTAssertTrue(row.exists)
        let consent = XCTAttachment(screenshot: app.screenshot())
        consent.name = "Verification at the largest text size"
        consent.lifetime = .keepAlways
        add(consent)
    }

    @MainActor func testUnenrolledDeviceRefusesRequiredActionAndCanConfirmProtectedCopy() throws {
        let context = LAContext()
        try XCTSkipIf(context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil),
                      "This case exercises a device without enrolled biometrics.")
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchArguments = ["-webBundleSample", "running"]
        app.launchPinned()
        let strict = app.webViews.buttons["Private excerpt"]
        XCTAssertTrue(strict.waitForExistence(timeout: 15))
        strict.tap()
        XCTAssertTrue(app.staticTexts["web-bundle-verification-error"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.alerts.firstMatch.exists)
        let failure = XCTAttachment(screenshot: app.screenshot())
        failure.name = "Required verification unavailable"
        failure.lifetime = .keepAlways
        add(failure)

        app.webViews.buttons["Save excerpt"].tap()
        let confirm = app.alerts.buttons.matching(identifier: "web-bundle-confirm").firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5))
        confirm.tap()
        let receipt = "copied=true label=Excerpt protectedCopyApplied=true toast=Copied"
        XCTAssertTrue(app.webViews.buttons[receipt].waitForExistence(timeout: 5))
    }
}
