import XCTest

/// The Settings-root shortcut "Scan to sign in on the web" (#26595) against scripts/mock/mock_hub.py
/// (PERSONA_MOCK_HUB): the row is on the Settings root and presents the same `BrowserLoginSheet` the Devices page
/// presents; the existing Devices entry stays in place (covered by `BrowserLoginApprovalUITests`).
final class ScanWebSignInShortcutUITests: XCTestCase {
    private var hub: String!

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let value = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        hub = value
    }

    @MainActor
    func testRootRowPresentsBrowserLoginSheet() throws {
        let app = XCUIApplication()
        // `-showBrowserLoginSample none` keeps the DEBUG availability gate open (the mock may not advertise
        // browser_qr_match) while `BrowserLoginSample.current` stays nil, so no sample sheet opens by itself.
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "settings", "-dev.openChat", "",
                               "-showBrowserLoginSample", "none"]
        app.launchPinned()

        let row = app.descendants(matching: .any)["settings.scanWebSignIn"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 20), "no 'Scan to sign in on the web' row on the Settings root")
        XCTAssertTrue(row.isHittable, "the Settings-root shortcut row is not tappable")
        row.tap()

        // The sheet's close button (SheetClose id "browserLogin.close") is unique to BrowserLoginSheet and is
        // language-independent (Apple UI tests run in zh-Hans, so asserting the English title would be fragile).
        let close = app.descendants(matching: .any)["browserLogin.close"].firstMatch
        XCTAssertTrue(close.waitForExistence(timeout: 15), "tapping the root row did not present BrowserLoginSheet")
    }
}
