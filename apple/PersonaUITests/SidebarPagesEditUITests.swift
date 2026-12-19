import XCTest

/// The sidebar's pages are arranged from the sidebar itself (#24252): a page row's long-press menu has Edit Pages…, which
/// opens Settings › Sidebar Pages, and there Reset to Default puts the hub's arrangement back to the defaults once saved.
/// Against scripts/mock/mock_hub.py (PERSONA_MOCK_HUB); PERSONA_SHOTS=<dir> keeps the screens.
final class SidebarPagesEditUITests: XCTestCase {
    private var env: [String: String] { ProcessInfo.processInfo.environment }

    @discardableResult
    private func call(_ method: String, _ hub: String, body: [String: Any]? = nil) throws -> [String: Any] {
        var request = URLRequest(url: URL(string: hub + "/api/v1/navigation")!)
        request.httpMethod = method
        request.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let done = expectation(description: "\(method) navigation")
        var out = Data()
        var status = 0
        URLSession.shared.dataTask(with: request) { data, response, _ in
            out = data ?? Data()
            status = (response as? HTTPURLResponse)?.statusCode ?? 0
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 10)
        XCTAssertEqual(status, 200)
        return (try? JSONSerialization.jsonObject(with: out) as? [String: Any]) ?? [:]
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let s = XCTAttachment(screenshot: app.screenshot())
        s.name = name
        s.lifetime = .keepAlways
        add(s)
        if let dir = env["PERSONA_SHOTS"] {
            try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
        }
    }

    /// The system's notification permission alert, which a launch can bring up over the app.
    private func dismissNotificationAlert() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["不允许", "Don’t Allow", "Don't Allow"] where springboard.alerts.buttons[label].waitForExistence(timeout: 2) {
            springboard.alerts.buttons[label].tap()
            break
        }
    }

    private func labeled(_ query: XCUIElementQuery, _ labels: [String]) -> XCUIElement {
        query.matching(NSPredicate(format: "label IN %@", labels)).firstMatch
    }

    /// Pairs with the mock hub holding an arrangement made elsewhere (Knowledge first) and opens the drawer.
    @MainActor private func openDrawer() throws -> (XCUIApplication, String) {
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone: the sidebar is a drawer over the page") }
        guard let hub = env["PERSONA_MOCK_HUB"] else { throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)") }
        continueAfterFailure = false
        try call("PUT", hub, body: ["pages": ["order": ["kb", "inbox", "todos", "routines"], "shown": [], "hidden": []]])

        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-app.tab", "assistant", "-app.navigation", "separate",
                               "-openChatsFresh", "YES", "-dev.openChat", "", "-ui.scheme", "system"]
        app.launchPinned()
        dismissNotificationAlert()
        let button = app.buttons["assistant-sidebar-button"].firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 30), "no sidebar button:\n\(app.debugDescription)")
        sleep(2) // the navigation read lands after the first screen
        button.tapCenter()
        XCTAssertTrue(app.buttons["assistant-drawer-close"].firstMatch.waitForExistence(timeout: 10), "the sidebar did not open")
        sleep(1)
        shot(app, "drawer")
        return (app, hub)
    }

    private func editPages(_ app: XCUIApplication) -> XCUIElement {
        labeled(app.buttons, ["Edit Pages…", "编辑页面…", "ページを編集…"])
    }

    /// Screens only, for before / after pairs (PERSONA_SHOTS): the drawer, a page row held, and Sidebar Pages opened
    /// directly, with an arrangement made elsewhere. Asserts nothing about Edit Pages… or Reset, so it also runs
    /// against a build from before them.
    @MainActor func testShots() throws {
        guard env["PERSONA_SHOTS"] != nil else { throw XCTSkip("screens only (PERSONA_SHOTS)") }
        let (app, hub) = try openDrawer()
        let inbox = app.buttons["sidebar-inbox"].firstMatch
        XCTAssertTrue(inbox.waitForExistence(timeout: 10), "no Inbox row:\n\(app.debugDescription)")
        inbox.press(forDuration: 1.2)
        sleep(2)
        shot(app, "row-held")
        app.terminate()

        let editor = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        editor.launchArguments = ["-pairURL", pair, "-tab", "settings", "-openAppearance", "sidebarPages", "-ui.scheme", "system"]
        editor.launchPinned()
        dismissNotificationAlert()
        XCTAssertTrue(editor.descendants(matching: .any)["sidebar-page-row-inbox"].firstMatch.waitForExistence(timeout: 30),
                      "Sidebar Pages did not open:\n\(editor.debugDescription)")
        sleep(2)
        shot(editor, "editor")
    }

    @MainActor func testEditPagesFromAPageRowAndResetToDefault() throws {
        let (app, hub) = try openDrawer()

        // a page row's long press: Edit Pages…
        let inbox = app.buttons["sidebar-inbox"].firstMatch
        XCTAssertTrue(inbox.waitForExistence(timeout: 10), "no Inbox row:\n\(app.debugDescription)")
        inbox.press(forDuration: 1.2)
        let edit = editPages(app)
        XCTAssertTrue(edit.waitForExistence(timeout: 5), "no Edit Pages… in the row's menu:\n\(app.debugDescription)")
        sleep(1)
        shot(app, "edit-pages-menu")
        edit.tap()

        // Settings › Sidebar Pages, with Reset to Default while something is arranged
        let reset = labeled(app.buttons, ["Reset to Default", "恢复默认", "デフォルトに戻す"])
        XCTAssertTrue(reset.waitForExistence(timeout: 15), "Sidebar Pages did not open with Reset to Default:\n\(app.debugDescription)")
        sleep(1)
        shot(app, "sidebar-pages-arranged")
        reset.tap()
        let save = app.buttons["sidebar-pages-save"].firstMatch
        XCTAssertTrue(save.waitForExistence(timeout: 5), "no Save after Reset:\n\(app.debugDescription)")
        XCTAssertTrue(reset.waitForNonExistence(timeout: 5), "Reset still offered with the defaults drafted")
        shot(app, "sidebar-pages-reset-draft")
        save.tap()
        XCTAssertTrue(save.waitForNonExistence(timeout: 10), "the reset was not saved:\n\(app.debugDescription)")

        let pages = try call("GET", hub)["pages"] as? [String: Any] ?? [:]
        XCTAssertEqual(pages["order"] as? [String] ?? [], [])
        XCTAssertEqual(pages["shown"] as? [String] ?? [], [])
        XCTAssertEqual(pages["hidden"] as? [String] ?? [], [])
        shot(app, "sidebar-pages-saved")
    }
}
