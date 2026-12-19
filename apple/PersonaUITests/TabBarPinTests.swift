import XCTest

/// Pinning pages to the Tab Bar layout's bar (#24480's third batch, docs/apple/ios.md "Tab Bar layout"): touch and hold a
/// card of More to pin it, unpin it or reorder, and a third pin asks which one it replaces. The pins sit between Agents
/// and More on the system tab bar (Assistant · Agents · pins · More, #26806), found there by their cards' titles
/// (`SystemTabBar.swift`).
///
/// The flow is one test, in order, because the pins are one list kept by the hub (navigation's `tabs`, #24479) for the
/// whole run; the class runs on a mock hub of its own (it leaves pins and read Inbox items behind).
/// Against scripts/mock/mock_hub.py (PERSONA_MOCK_HUB), which keeps `tabs` and lists `navigation_tabs`.
final class TabBarPinTests: XCTestCase {
    private var app: XCUIApplication!
    private var hub = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard UIDevice.current.userInterfaceIdiom == .phone else { throw XCTSkip("iPhone only") }
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        self.hub = hub
    }

    @MainActor private func launch(_ extra: [String] = ["-tab", "dev"]) {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-dev.openChat", "", "-app.navigation", "tabs",
                               "-shell.tabs.noticeSeen", "YES", "-probes", "YES"] + extra
        app.launchPinned(navigation: false)
    }

    /// A page pinned before launch (the device's own pins, `shell.tabs.pins`) is on the bar from the start, between
    /// Agents and More, and leaves the Agents list under it reachable: the system bar floats over the list, which
    /// scrolls under it. Runs first, on the run's fresh mock hub, which then takes the device's pins up once.
    @MainActor func testAPinnedPageIsOnTheBarAtLaunchAndLeavesAgentsReachable() throws {
        launch(["-tab", "dev", "-openAgentsFresh", "YES", "-shell.tabs.pins", "(routines)"])
        XCTAssertTrue(app.waitSystemTabBar(true, timeout: 20), "no tab bar:\n\(app.debugDescription)")
        XCTAssertEqual(app.shellShown?.pinKeys, ["routines"], "the shell has no slot for it:\n\(app.shellTrace)")
        XCTAssertEqual(app.systemPinTitles.count, 1, "the pin is not between Agents and More: \(app.systemTabs.map(\.label))")
        let rows = app.buttons.matching(identifier: "agents.row")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 20), "no Agents rows:\n\(app.debugDescription)")
        let reachable = (0..<min(rows.count, 8)).map { rows.element(boundBy: $0) }.contains { $0.isHittable }
        XCTAssertTrue(reachable, "a pin left no Agents row reachable:\n\(app.debugDescription)")
    }

    @MainActor private func element(_ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }

    @MainActor private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("pins-\(name).png"))
    }

    @MainActor private func settle() { usleep(900_000) }

    /// A menu or sheet item by its id, or by its name in any of the app's languages (the tests run in zh-Hans).
    @MainActor private func item(_ id: String, _ names: [String]) -> XCUIElement {
        let byID = element(id)
        if byID.waitForExistence(timeout: 3) { return byID }
        return app.buttons.matching(NSPredicate(format: "label IN %@", names)).firstMatch
    }

    @MainActor private func hold(_ id: String) {
        let target = element(id)
        XCTAssertTrue(target.waitForExistence(timeout: 10), "no \(id):\n\(app.debugDescription)")
        target.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).press(forDuration: 1.2)
        settle()
    }

    private static let pinNames = ["Pin to Tab Bar", "置顶到标签栏", "タブバーにピン留め"]
    private static let unpinNames = ["Unpin from Tab Bar", "从标签栏取消置顶", "タブバーのピン留めを外す"]
    private static let reorderNames = ["Reorder", "重新排序", "並べ替え"]

    /// More, through its tab, with its cards up.
    @MainActor private func openMore() {
        let more = app.systemTab(XCUIApplication.moreTabNames)
        XCTAssertTrue(more.waitForExistence(timeout: 10), "no More tab: \(app.systemTabs.map(\.label))")
        more.tap()
        XCTAssertTrue(element("more-card-inbox").waitForExistence(timeout: 10), "More has no cards:\n\(app.debugDescription)")
        settle()
    }

    /// A card's title, which is its pin's title on the bar.
    @MainActor private func title(_ card: String) -> String { element("more-card-" + card).label }

    @MainActor private func pin(_ card: String) {
        hold("more-card-" + card)
        let pin = item("more-pin", Self.pinNames)
        XCTAssertTrue(pin.exists, "no Pin to Tab Bar in \(card)'s menu:\n\(app.debugDescription)")
        pin.tap()
        settle()
    }

    @MainActor private func unpin(_ card: String) {
        hold("more-card-" + card)
        let unpin = item("more-unpin", Self.unpinNames)
        XCTAssertTrue(unpin.exists, "no Unpin from Tab Bar in \(card)'s menu:\n\(app.debugDescription)")
        unpin.tap()
        settle()
    }

    @MainActor func testPinningUnpinningReplacingAndReordering() throws {
        launch()
        XCTAssertTrue(app.waitSystemTabBar(true, timeout: 20), "no tab bar:\n\(app.debugDescription)")
        openMore()
        // The launch test before this one left `routines` pinned (put up from the device); start from no pins.
        for key in app.shellShown?.pinKeys ?? [] { unpin(key) }
        XCTAssertEqual(app.systemPinTitles, [], "pins left on the bar: \(app.systemTabs.map(\.label))")
        let inboxTitle = title("inbox"), kbTitle = title("kb"), routinesTitle = title("routines")

        // 1. The menu on a card.
        hold("more-card-inbox")
        shot("1-menu")
        let pin = item("more-pin", Self.pinNames)
        XCTAssertTrue(pin.exists, "no Pin to Tab Bar:\n\(app.debugDescription)")
        XCTAssertTrue(item("more-reorder", Self.reorderNames).exists, "no Reorder:\n\(app.debugDescription)")
        pin.tap()
        settle()

        // 2. The pin on the bar, between Agents and More.
        XCTAssertEqual(app.systemPinTitles, [inboxTitle], "the pin is not between Agents and More: \(app.systemTabs.map(\.label))")
        shot("2-pinned-one")
        app.systemTab(titled: inboxTitle).tap()
        settle()
        XCTAssertEqual(app.shellShown?.pinKey, "inbox", "the pin did not come to the front:\n\(app.shellTrace)")
        shot("3-pin-in-front")

        // 3. A second pin goes after the first.
        openMore()
        self.pin("kb")
        XCTAssertEqual(app.systemPinTitles, [inboxTitle, kbTitle], "the second pin is not on the bar: \(app.systemTabs.map(\.label))")
        shot("4-pinned-two")

        // 4. A third asks which one it replaces; the rest stays where it was.
        hold("more-card-routines")
        item("more-pin", Self.pinNames).tap()
        // An alert with its own Cancel, never a popover that hides it (DESIGN_SYSTEM.md 7).
        let alert = app.alerts.firstMatch
        XCTAssertTrue(alert.waitForExistence(timeout: 10), "no replace alert:\n\(app.debugDescription)")
        XCTAssertTrue(alert.buttons.matching(NSPredicate(format: "label IN %@", ["Cancel", "取消", "キャンセル"])).firstMatch.exists,
                      "the replace prompt has no visible Cancel:\n\(app.debugDescription)")
        // The alert lists the button's id twice (the action and its label); one match is the one to tap.
        let byID = alert.buttons.matching(identifier: "pins-replace-inbox").firstMatch
        let replaceInbox = byID.exists ? byID
            : alert.buttons.matching(NSPredicate(format: "label CONTAINS %@", inboxTitle)).firstMatch
        XCTAssertTrue(replaceInbox.exists, "no Replace for the Inbox pin:\n\(app.debugDescription)")
        shot("5-replace")
        replaceInbox.tap()
        settle()
        XCTAssertEqual(app.systemPinTitles, [routinesTitle, kbTitle],
                       "the new pin did not take the replaced one's place: \(app.systemTabs.map(\.label))")
        shot("6-replaced")

        // 5. Unpinning is on the card (the system bar has no menu of ours).
        unpin("kb")
        XCTAssertEqual(app.systemPinTitles, [routinesTitle], "the pin is still on the bar: \(app.systemTabs.map(\.label))")
        shot("7-unpinned")

        // 6. Reorder opens the pages' arrangement.
        hold("more-card-inbox")
        item("more-reorder", Self.reorderNames).tap()
        let done = element("more-reorder-done")
        XCTAssertTrue(done.waitForExistence(timeout: 10), "Reorder did not open:\n\(app.debugDescription)")
        settle()
        shot("8-reorder")
        done.tap()
    }

    /// The drawer's places are the bar's, pins included, in the bar's order: Assistant · Agents · the pins · More. A
    /// pin's row brings it to the front and is shaded while it is there. Runs last: the hub keeps whatever the flow
    /// before it left pinned, and the device's own pin goes up only if it keeps none.
    @MainActor func testTheDrawerListsThePinsBetweenAgentsAndMore() throws {
        launch(["-tab", "assistant", "-shell.tabs.pins", "(routines)"])
        let menu = element("assistant-sidebar-button")
        XCTAssertTrue(menu.waitForExistence(timeout: 20), "no ☰ on the Assistant page:\n\(app.debugDescription)")
        settle()
        let pin = try XCTUnwrap(app.shellShown?.pinKeys.first, "nothing pinned:\n\(app.shellTrace)")
        menu.tap()
        settle()
        let rows = ["sidebar-place-assistant", "sidebar-place-agents", "sidebar-place-pin-" + pin, "sidebar-place-more"]
        for id in rows {
            XCTAssertTrue(element(id).waitForExistence(timeout: 10), "\(id) is not in the drawer:\n\(app.debugDescription)")
        }
        let order = rows.map { element($0).frame.minY }
        XCTAssertEqual(order, order.sorted(), "the drawer's places are not in the bar's order: \(order)")
        shot("10-drawer")

        let row = element("sidebar-place-pin-" + pin)
        XCTAssertTrue(row.isHittable, "the pin's row cannot be reached:\n\(app.debugDescription)")
        row.tap()
        settle()
        XCTAssertEqual(app.shellShown?.pinKey, pin, "the pin's row did not bring it to the front:\n\(app.shellTrace)")
        XCTAssertEqual(app.shellShown?.drawerOpen, false, "the drawer stayed open")
        // Back in the drawer from the pin's page: its row is the shaded one.
        let placeMenu = element("shell-place-sidebar")
        XCTAssertTrue(placeMenu.waitForExistence(timeout: 10), "the pin's page has no ☰:\n\(app.debugDescription)")
        placeMenu.tap()
        settle()
        XCTAssertTrue(element("sidebar-place-pin-" + pin).isSelected, "the pin in front is not the shaded row")
        shot("11-drawer-pin-in-front")
    }
}

