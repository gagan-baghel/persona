import XCTest

/// An Idle Spaces row and a space's header answer a long press with the space's menu, the ⋯'s items (#19119), and By
/// Project lists an Agent outside any terminal in its folder's space (one "course", not two) or in a group named
/// after its own folder. Against scripts/mock/mock_hub.py with MOCK_LOOSE=1 (PERSONA_IDLE_SPACES_HUB).
/// TEST_RUNNER_PERSONA_SHOTS=<dir> keeps each screen, named with TEST_RUNNER_PERSONA_SHOT_TAG.
final class IdleSpaceMenuUITests: XCTestCase {
    private var app: XCUIApplication!
    /// The Agents list's column, from the window's left edge (an iPad shows the page beside it).
    private var column: CGFloat = 0

    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    @MainActor func testIdleSpaceAndHeaderLongPressOpenTheSpaceMenu() throws {
        let hub = try UITestHub.url("PERSONA_IDLE_SPACES_HUB", flags: "MOCK_LOOSE=1")
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        app.launchArguments = ["-pairURL", pair, "-app.tab", "chats", "-tab", "dev", "-dev.openChat", "",
                               "-openAgentsFresh", "YES", "-dev.grouping", "space", "-dev.compact", "NO",
                               "-ui.style", ProcessInfo.processInfo.environment["PERSONA_UI_STYLE"] ?? "beautiful",
                               "-ui.scheme", "system"]
        app.launchPinned()
        XCTAssertTrue(app.buttons["agents.filter.all"].waitForExistence(timeout: 20), "no Agents list")
        column = app.buttons["agents.filter.all"].frame.midX - app.windows.firstMatch.frame.minX

        // One course: the Agent outside a terminal in its folder is in the space, not a second row with its name.
        let course = quietRow("course")
        scrollDown(to: course)
        XCTAssertTrue(course.waitForExistence(timeout: 10), "no course idle row:\n\(app.debugDescription)")
        XCTAssertEqual(app.buttons.matching(identifier: "agents.quietSpace")
            .matching(NSPredicate(format: "label CONTAINS %@", "course")).count, 1, "course listed twice")
        XCTAssertTrue(course.label.contains("2 个 Agent") || course.label.contains("2 agents"),
                      "course does not count the Agent outside the terminal: \(course.label)")
        // Agents outside a terminal in other folders: a group each, named after the folder.
        for folder in ["notes", "drafts"] {
            XCTAssertTrue(quietRow(folder).exists, "no idle row for the folder \(folder)")
        }
        try shot("idle-spaces")

        longPress(course)
        let pin = menuItem(["置顶空间", "取消置顶空间", "Pin Space", "Unpin Space"])
        XCTAssertTrue(pin.waitForExistence(timeout: 5), "the idle row's long press opened no menu")
        XCTAssertTrue(menuItem(["打开空间", "Open Space"]).exists, "the idle row's menu has no Open Space")
        XCTAssertTrue(menuItem(["屏蔽这个空间", "取消屏蔽空间", "Mute Space", "Unmute Space"]).exists, "the idle row's menu has no Mute")
        try shot("idle-space-menu")
        dismissMenu(pin)

        // On an iPad the list is the sidebar, whose foot covers its last rows: the rows' menus are the phone's views.
        guard UIDevice.current.userInterfaceIdiom == .phone else { return }

        // A folder's own group: the same menu, without Open Space (its page lists terminal spaces only).
        let notes = quietRow("notes")
        scrollDown(to: notes)
        longPress(notes)
        let folderPin = menuItem(["置顶空间", "取消置顶空间", "Pin Space", "Unpin Space"])
        XCTAssertTrue(folderPin.waitForExistence(timeout: 5), "the folder group's long press opened no menu")
        XCTAssertFalse(menuItem(["打开空间", "Open Space"]).exists, "Open Space offered for a folder group")
        try shot("folder-group-menu")
        dismissMenu(folderPin)

        // An active space's header: its long press opens the ⋯'s items too.
        let header = app.buttons.matching(identifier: "agents.space").firstMatch
        scrollUp(to: header)
        longPress(header)
        let headerPin = menuItem(["置顶空间", "取消置顶空间", "Pin Space", "Unpin Space"])
        XCTAssertTrue(headerPin.waitForExistence(timeout: 5), "the header's long press opened no menu")
        try shot("space-header-menu")
        dismissMenu(headerPin)
    }

    /// Idle Spaces close the list, below every active space: drags in the list's own column (on an iPad the window's
    /// middle is the page beside it) until the row is built and clear of the bottom edge.
    @MainActor private func scrollDown(to element: XCUIElement) {
        let window = app.windows.firstMatch
        let from = window.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: column, dy: window.frame.height * 0.7))
        for _ in 0..<40 where !element.exists {
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -420)), withVelocity: .fast, thenHoldForDuration: 0.2)
        }
        let bottom = window.frame.maxY - 48 // clear of the home indicator, as `bringAboveTabBar` (the list may end here)
        for _ in 0..<12 where element.exists && element.frame.maxY > bottom {
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: -200)), withVelocity: .slow, thenHoldForDuration: 0.3)
        }
        XCTAssertTrue(element.exists && element.frame.maxY <= bottom, "\(element) is not on screen")
    }

    /// Back up the list's column until `element` is on screen, clear of both edges.
    @MainActor private func scrollUp(to element: XCUIElement) {
        let window = app.windows.firstMatch
        let from = window.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: column, dy: window.frame.height * 0.35))
        let shown = { element.exists && element.frame.minY > window.frame.minY + 160 && element.frame.maxY < window.frame.maxY - 48 }
        for _ in 0..<30 where !shown() {
            from.press(forDuration: 0.05, thenDragTo: from.withOffset(CGVector(dx: 0, dy: 260)), withVelocity: .slow, thenHoldForDuration: 0.3)
        }
        XCTAssertTrue(shown(), "\(element) is not on screen")
    }

    /// A long press where the row is drawn: once a context menu closes, the query's first match can be a copy with no
    /// hit point for a moment.
    @MainActor private func longPress(_ element: XCUIElement) {
        for _ in 0..<20 where !(element.exists && element.isHittable) { usleep(250_000) }
        element.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).press(forDuration: 1.2)
    }

    @MainActor private func quietRow(_ name: String) -> XCUIElement {
        app.buttons.matching(identifier: "agents.quietSpace").matching(NSPredicate(format: "label CONTAINS %@", name)).firstMatch
    }

    @MainActor private func menuItem(_ labels: [String]) -> XCUIElement {
        app.buttons.matching(NSPredicate(format: "label IN %@", labels)).firstMatch
    }

    /// A tap on the dimmed list, at its edge and away from the menu that `item` is in, closes the menu without choosing
    /// anything (the status bar under the top edge does not).
    @MainActor private func dismissMenu(_ item: XCUIElement) {
        let window = app.windows.firstMatch
        let menuHigh = item.frame.midY < window.frame.midY
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.02, dy: menuHigh ? 0.9 : 0.25)).tap()
        for _ in 0..<12 where item.exists { usleep(250_000) }
    }

    @MainActor private func shot(_ name: String) throws {
        let screenshot = XCUIScreen.main.screenshot()
        let attachment = XCTAttachment(screenshot: screenshot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            let tag = ProcessInfo.processInfo.environment["PERSONA_SHOT_TAG"].map { "-" + $0 } ?? ""
            try screenshot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + tag + ".png"))
        }
    }
}
