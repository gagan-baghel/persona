import XCTest

/// Disconnect and Forget Hub forgets the hub's saved lists too (#28380): the next launch, in Demo Mode or paired
/// with another hub that cannot be reached yet, shows nothing of the hub forgotten. Each test pairs with the first hub
/// (its Agents listed, the lists written as the app goes to the background), disconnects it in Settings, then goes on
/// as a person might, and the app is killed before it writes anything again (as a crash would).
///
/// Against two mock hubs: PERSONA_UNPAIR_HUB with `MOCK_AGENTS=1`, whose Agents (the "platform" project's, among
/// others) are what a leftover shows, and PERSONA_UNPAIR_OTHER_HUB plain, which has none of them; its `/mock/down` keeps it unreachable over
/// the relaunch, so what the list shows then is only what the app saved.
final class UnpairForgetsListsTests: XCTestCase {
    private var first = ""
    private var other = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        first = try UITestHub.url("PERSONA_UNPAIR_HUB", flags: "MOCK_AGENTS=1")
        other = try UITestHub.url("PERSONA_UNPAIR_OTHER_HUB")
    }

    private func pairLink(_ hub: String) -> String {
        "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
    }

    private static let agents = ["-app.tab", "chats", "-dev.openChat", "", "-tab", "dev", "-openAgentsFresh", "YES"]

    /// One of the first hub's Agents in the Agents list (the "platform" project's third waits for a reply, near the
    /// top): only `MOCK_AGENTS` has them.
    private func leftover(_ app: XCUIApplication) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "platform 任务")).firstMatch
    }

    /// Whether `e` shows at any moment in the next `seconds`: another hub's or the demo's lists can replace a leftover
    /// within moments, so it is looked for often rather than waited for once.
    private func seen(_ e: XCUIElement, within seconds: TimeInterval) -> Bool {
        let end = Date().addingTimeInterval(seconds)
        while Date() < end {
            if e.exists { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.2))
        }
        return false
    }

    private func dismissSystemAlerts() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["Don’t Allow", "Don't Allow", "不允许", "OK", "好", "打开", "Open"] {
            let button = springboard.buttons[label].firstMatch
            if button.waitForExistence(timeout: 1) { button.tap() }
        }
    }

    /// Paired with the first hub, its Agents listed and written, then Settings › Devices & Pairing › Disconnect and
    /// Forget Hub: the welcome page, unpaired.
    @MainActor private func pairedThenForgotten() -> XCUIApplication {
        var app = XCUIApplication()
        app.launchArguments = ["-openWelcome", "YES", "-pairURL", pairLink(first)] + Self.agents
        app.launchPinned()
        dismissSystemAlerts()
        XCTAssertTrue(leftover(app).waitForExistence(timeout: 20), "the first hub's Agents are not listed:\n\(app.debugDescription)")
        XCUIDevice.shared.press(.home) // to the background: the lists are written at once
        RunLoop.current.run(until: Date().addingTimeInterval(2))
        app.terminate()

        app = XCUIApplication()
        app.launchArguments = ["-app.tab", "settings", "-tab", "settings"]
        app.launchPinned()
        // Settings › Devices & Hub › Devices & Pairing
        let devices = app.buttons["settings-v2-category-devices"].firstMatch
        XCTAssertTrue(devices.waitForExistence(timeout: 15), "no Devices & Hub in Settings:\n\(app.debugDescription)")
        devices.tap()
        let pairing = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", "设备与配对")).firstMatch
        for _ in 0..<6 where !(pairing.exists && pairing.isHittable) { app.swipeUp() }
        XCTAssertTrue(pairing.waitForExistence(timeout: 5), "no Devices & Pairing:\n\(app.debugDescription)")
        pairing.tap()
        let forget = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "断开并忘记")).firstMatch
        for _ in 0..<6 where !(forget.exists && forget.isHittable) { app.swipeUp() }
        XCTAssertTrue(forget.waitForExistence(timeout: 5), "no Disconnect and Forget Hub:\n\(app.debugDescription)")
        forget.tap()
        let confirm = app.buttons.matching(NSPredicate(format: "label == %@", "断开")).firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "no confirmation:\n\(app.debugDescription)")
        confirm.tap()
        XCTAssertTrue(app.buttons["welcome.demo"].waitForExistence(timeout: 20), "not back on the welcome page:\n\(app.debugDescription)")
        return app
    }

    /// Demo Mode after forgetting the hub, the app killed before it writes: the next launch is Demo Mode, and none of the
    /// forgotten hub's Agents show in it.
    @MainActor func testDemoModeAfterForgettingAHubShowsNoneOfIt() {
        let app = pairedThenForgotten()
        app.buttons["welcome.demo"].tap()
        XCTAssertTrue(app.buttons["welcome.demo"].waitForNonExistence(timeout: 10), "Demo Mode did not start")
        app.terminate()

        let again = XCUIApplication()
        again.launchArguments = Self.agents
        again.launchPinned()
        XCTAssertFalse(seen(leftover(again), within: 8), "the forgotten hub's Agents show in Demo Mode:\n\(again.debugDescription)")
    }

    /// Another hub paired from its link after forgetting the first, the app killed before it writes, and that hub not
    /// reachable at the next launch: the list shows none of the first hub's Agents.
    @MainActor func testAnotherHubAfterForgettingTheFirstShowsNoneOfIt() {
        let app = pairedThenForgotten()
        XCUIDevice.shared.system.open(URL(string: pairLink(other))!)
        dismissSystemAlerts()
        // A link only asks; Connect pairs (#9929).
        let connect = app.buttons.matching(identifier: "pair.confirm").firstMatch
        XCTAssertTrue(connect.waitForExistence(timeout: 10), "no Connect for the other hub's link:\n\(app.debugDescription)")
        connect.tap()
        XCTAssertTrue(app.buttons["welcome.demo"].waitForNonExistence(timeout: 20), "the other hub did not pair:\n\(app.debugDescription)")
        app.terminate()
        _ = try? Data(contentsOf: URL(string: other + "/mock/down?s=120")!)

        let again = XCUIApplication()
        again.launchArguments = Self.agents
        again.launchPinned()
        XCTAssertFalse(seen(leftover(again), within: 8), "the forgotten hub's Agents show under the other hub:\n\(again.debugDescription)")
    }
}
