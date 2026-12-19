import XCTest

/// The entries over the assistant's composer, drawn as the web's (#26826; the web's #24551): the open one raised (the
/// segmented control's selected segment, never the accent behind white), each led by its mark, Needs You standing out by
/// its mark and its count on the same fill as the rest. Against scripts/mock/mock_hub.py with
/// `MOCK_AGENTS=1 MOCK_TASKS=1 MOCK_ASK_LONG=source MOCK_CARD_SOURCE=1 MOCK_DOCK=1 MOCK_TASKS_FINISHED=1`
/// (PERSONA_ENTRIES_HUB): the main chat with To Decide, Needs You, In Progress and Finished. `testShots` asserts nothing,
/// so it also takes the "before" pictures on a build from before #26826: the row as it opens, then with In Progress and
/// Needs You open, in each look of PERSONA_LOOKS (`light,dark`) at each size of PERSONA_SIZES (`L,XXXL`), kept as
/// `entries-<shot>-<look>-<size>.png` in PERSONA_SHOTS.
final class ActionBarEntriesUITests: XCTestCase {
    @MainActor private var app: XCUIApplication!
    private let env = ProcessInfo.processInfo.environment
    private static let main = "server/b2e4d6f8-0000-4000-8000-000000000001"
    private static let flags = "MOCK_AGENTS=1 MOCK_TASKS=1 MOCK_ASK_LONG=source MOCK_CARD_SOURCE=1 MOCK_DOCK=1 MOCK_TASKS_FINISHED=1"

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone only") }
    }

    override func tearDown() {
        XCUIDevice.shared.appearance = .light
        super.tearDown()
    }

    /// One entry open at a time, and the open one says so (selected); opening another moves it.
    @MainActor func testTheOpenEntryIsSelected() throws {
        let hub = try UITestHub.url("PERSONA_ENTRIES_HUB", flags: Self.flags)
        launch(hub)
        defer { app.terminate() }
        let running = app.buttons["action-bar.running"]
        let needs = app.buttons["action-bar.needs-you"]
        XCTAssertTrue(running.waitForExistence(timeout: 20), "no In Progress entry:\n\(app.debugDescription)")
        XCTAssertTrue(needs.exists, "no Needs You entry")
        running.tap()
        XCTAssertTrue(app.otherElements["action-tray.running"].waitForExistence(timeout: 5) || running.isSelected,
                      "In Progress did not open:\n\(app.debugDescription)")
        XCTAssertTrue(running.isSelected, "the open entry is not marked selected")
        XCTAssertFalse(needs.isSelected)
        needs.tap()
        XCTAssertTrue(needs.waitForSelected(), "Needs You did not take the selection")
        XCTAssertFalse(running.isSelected, "two entries selected")
    }

    @MainActor func testShots() throws {
        let hub = try UITestHub.url("PERSONA_ENTRIES_HUB", flags: Self.flags)
        for look in (env["PERSONA_LOOKS"] ?? "light,dark").split(separator: ",").map(String.init) {
            for size in (env["PERSONA_SIZES"] ?? "L,XXXL").split(separator: ",").map(String.init) {
                launch(hub, look: look, size: size)
                let tag = "\(look)-\(size)"
                _ = app.buttons["action-bar.running"].waitForExistence(timeout: 20)
                sleep(2)
                shot("bar-\(tag)")
                for (entry, name) in [("action-bar.running", "running"), ("action-bar.needs-you", "needs")] {
                    let button = app.buttons[entry]
                    guard button.exists, button.isHittable else { continue }
                    button.tap()
                    sleep(2)
                    shot("\(name)-\(tag)")
                }
            }
        }
        app?.terminate()
    }

    /// The main chat, from a reset hub, as To Decide's tests open it.
    @MainActor private func launch(_ hub: String, look: String = "light", size: String = "L") {
        app?.terminate()
        _ = try? Data(contentsOf: URL(string: hub + "/mock/reset")!)
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // `-ui.scheme system`: the app follows the simulator's look and keeps its icon, so no icon notice comes over it.
        app.launchArguments = ["-pairURL", pair, "-openChatsFresh", "YES", "-ui.scheme", "system", "-ui.questionCardHeight", "",
                               "-app.tab", "assistant", "-tab", "assistant", "-openAssistant", Self.main,
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
            + (size == "L" ? [] : ["-UIPreferredContentSizeCategoryName", "UICTContentSizeCategory" + size])
        app.launchPinned()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let deny = springboard.buttons.matching(NSPredicate(format: "label IN %@", ["Don’t Allow", "Don't Allow", "不允许"])).firstMatch
        if deny.waitForExistence(timeout: 3) { deny.tap() }
        // the system's "You have changed the icon" notice, as To Decide's tests take it away
        let ok = springboard.alerts.buttons.matching(NSPredicate(format: "label IN %@", ["OK", "好"])).firstMatch
        if ok.waitForExistence(timeout: 2) { ok.tap() }
    }

    @MainActor private func shot(_ name: String) {
        let s = app.screenshot()
        let a = XCTAttachment(screenshot: s)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = env["PERSONA_SHOTS"] {
            try? s.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("entries-\(name).png"))
        }
    }
}

private extension XCUIElement {
    /// Selected within `timeout` seconds.
    @MainActor func waitForSelected(timeout: TimeInterval = 5) -> Bool {
        let deadline = Date.now.addingTimeInterval(timeout)
        while Date.now < deadline {
            if isSelected { return true }
            Thread.sleep(forTimeInterval: 0.2)
        }
        return isSelected
    }
}
