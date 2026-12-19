import XCTest

/// The drawer in the Tab Bar layout (#24480 batch 2, docs/apple/ios.md「Tab Bar layout」): over the chats it holds the
/// same places as the bar, in the same order, and the chats end with View All Chats, as the web's sidebar does
/// (#25970); the archived ones are All Chats' Archived filter. The bar is the system `TabView`'s (#26806). The pages are gone from it — they are More's cards.
/// Against scripts/mock/mock_hub.py (PERSONA_MOCK_HUB; MOCK_ASSISTANT_ARCHIVED=<n> gives the archived chats), on an
/// iPhone simulator. TEST_RUNNER_PERSONA_SHOTS=<dir> keeps screenshots.
final class TabBarDrawerTests: XCTestCase {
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

    @MainActor private func launch(_ extra: [String] = []) {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-dev.openChat", "", "-app.navigation", "tabs",
                               "-shell.tabs.noticeSeen", "YES"] + extra
        app.launchPinned(navigation: false)
    }

    @MainActor private func element(_ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }

    @MainActor private func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        try? app.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("drawer-\(name).png"))
    }

    @MainActor private func openDrawer() {
        let menu = app.buttons["assistant-sidebar-button"].firstMatch
        let ready = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in menu.exists && menu.isHittable }, object: nil)
        XCTAssertEqual(XCTWaiter().wait(for: [ready], timeout: 20), .completed, "no hittable ☰ on the Assistant page")
        menu.tapCenter()
        usleep(1_500_000)
    }

    /// The drawer's places are the bar's, in the bar's order, with no page among them.
    @MainActor func testTheDrawerHoldsTheBarsPlacesOverTheChats() {
        launch(["-tab", "assistant"])
        openDrawer()
        // The bar's order since #26012: Assistant · Agents · More.
        let places = ["sidebar-place-assistant", "sidebar-place-agents", "sidebar-place-more"]
        for id in places {
            XCTAssertTrue(element(id).exists, "\(id) is not in the drawer:\n\(app.debugDescription)")
        }
        let order = places.map { element($0).frame.minY }
        XCTAssertEqual(order, order.sorted(), "the places are out of order: \(order)")
        // The pages live under More now, so the drawer no longer lists them, and its Main Chat row is gone: Assistant
        // is the way back to that conversation.
        XCTAssertFalse(element("sidebar-inbox").exists, "the Inbox is still a row of the drawer")
        XCTAssertFalse(element("sidebar-machines").exists, "Resources is still a row of the drawer")
        XCTAssertFalse(element("sidebar-main").exists, "the Main Chat row is still in the drawer")
        // The drawer is the navigation while it is out: the bar would stand over its New Chat and Settings.
        XCTAssertFalse(app.systemTabBarShown, "the bar is drawn over the open drawer")
        shot("places")
    }

    @MainActor func testFooterStaysPinnedAndFollowsItsSearchKeyboard() {
        launch(["-tab", "assistant"])
        openDrawer()
        let search = app.textFields["assistant-sidebar-search"].firstMatch
        XCTAssertTrue(search.waitForExistence(timeout: 5), "no inline search in the open drawer")
        let settings = app.drawerSettingsButton
        let newChat = app.drawerNewChatButton
        XCTAssertTrue(search.isHittable && settings.isHittable && newChat.isHittable)
        XCTAssertLessThan(settings.frame.midX, search.frame.midX)
        XCTAssertLessThan(search.frame.midX, newChat.frame.midX)
        XCTAssertGreaterThan(search.frame.midY, app.frame.midY)
        XCTAssertEqual(app.buttons.matching(identifier: "sidebar-new").count, 1)

        let restingY = search.frame.midY
        app.collectionViews["assistant-sidebar"].firstMatch.swipeUp(velocity: .slow)
        XCTAssertEqual(search.frame.midY, restingY, accuracy: 1, "scrolling moved the footer")

        search.tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        search.typeText("ZebraPier")
        XCTAssertEqual(search.value as? String, "ZebraPier")
        XCTAssertLessThan(search.frame.midY, restingY)
        XCTAssertLessThanOrEqual(max(search.frame.maxY, settings.frame.maxY, newChat.frame.maxY),
                                 keyboard.frame.minY + 1, "the keyboard covers a footer control")
        XCTAssertTrue(settings.isHittable && newChat.isHittable)

        element("assistant-drawer-close").tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5))
        XCTAssertTrue(search.waitForNonExistence(timeout: 5))
        openDrawer()
        XCTAssertNotEqual(search.value as? String, "ZebraPier", "the previous query survived closing the drawer")
        XCTAssertTrue(element("sidebar-place-assistant").exists)
    }

    @MainActor func testRecentChatCanStillSwipeToArchiveAboveTheFooter() {
        launch(["-tab", "assistant", "-assistant.sidebar.recent.folded", "NO"])
        openDrawer()
        let row = app.buttons.matching(identifier: "sidebar-conversation").firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 5) && row.isHittable)
        let touch = row.coordinate(withNormalizedOffset: CGVector(dx: 0.75, dy: 0.5))
        touch.press(forDuration: 0.05, thenDragTo: touch.withOffset(CGVector(dx: -100, dy: 0)))
        XCTAssertTrue(app.buttons["归档"].firstMatch.waitForExistence(timeout: 5))
        XCTAssertTrue(app.drawerNewChatButton.isHittable)
    }

    /// View All Chats ends the chats, under the last of them as the web's sidebar has it, and opens every chat. The
    /// drawer has no Archived row: All Chats' Archived filter lists them.
    @MainActor func testViewAllChatsEndsTheChats() {
        launch(["-tab", "assistant"])
        openDrawer()
        let all = element("sidebar-all-chats")
        XCTAssertTrue(all.exists, "no way to all the chats:\n\(app.debugDescription)")
        let heading = element("sidebar-recent-fold")
        XCTAssertTrue(heading.exists, "no Recent heading (the mock has chats):\n\(app.debugDescription)")
        let rows = app.buttons.matching(identifier: "sidebar-conversation").allElementsBoundByIndex.filter(\.exists)
        XCTAssertFalse(rows.isEmpty, "no chats under Recent:\n\(app.debugDescription)")
        XCTAssertGreaterThan(all.frame.minY, heading.frame.maxY, "View All Chats is not under the heading")
        for row in rows {
            XCTAssertGreaterThanOrEqual(all.frame.minY, row.frame.maxY - 1,
                                        "View All Chats is above a chat: \(all.frame) vs \(row.frame)")
        }
        XCTAssertFalse(element("sidebar-archived").exists, "the drawer still has its Archived row")
        shot("view-all")
        all.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        let first = element("auto-conversation")
        XCTAssertTrue(first.waitForExistence(timeout: 10), "View All Chats opened nothing:\n\(app.debugDescription)")
        let archived = element("auto-filter-archived")
        if !archived.exists {
            // A mock with no archived chat (MOCK_ASSISTANT_ARCHIVED unset): archive one, as the user would.
            first.swipeLeft()
            let archive = app.buttons["归档"].firstMatch
            XCTAssertTrue(archive.waitForExistence(timeout: 3), "the swipe did not show 归档")
            archive.tap()
        }
        XCTAssertTrue(archived.waitForExistence(timeout: 10), "All Chats has no Archived filter:\n\(app.debugDescription)")
        shot("all-chats")
        archived.tap()
        XCTAssertTrue(element("archived-conversation").waitForExistence(timeout: 5),
                      "Archived lists nothing:\n\(app.debugDescription)")
        XCTAssertFalse(element("auto-conversation").exists, "Archived still lists the open chats")
        shot("all-chats-archived")
    }

    /// Folded, Recent hides its chats, and View All Chats is still there.
    @MainActor func testViewAllChatsStaysWhileRecentIsFolded() {
        launch(["-tab", "assistant", "-assistant.sidebar.recent.folded", "YES"])
        openDrawer()
        XCTAssertTrue(element("sidebar-recent-fold").exists, "no Recent heading:\n\(app.debugDescription)")
        XCTAssertTrue(element("sidebar-all-chats").exists, "View All Chats went with the folded chats")
    }

    /// A place in the drawer goes where the bar's does: More opens the cards.
    @MainActor func testADrawerPlaceGoesWhereTheBarGoes() {
        launch(["-tab", "assistant"])
        openDrawer()
        element("sidebar-place-more").coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        usleep(1_500_000)
        XCTAssertTrue(element("more-page").waitForExistence(timeout: 10), "More did not open:\n\(app.debugDescription)")
        XCTAssertTrue(app.waitSystemTabBar(true), "the bar is gone after the drawer opened More:\n\(app.debugDescription)")
        shot("more-from-drawer")
    }
}
