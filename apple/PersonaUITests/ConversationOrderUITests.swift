import XCTest

/// The Assistant's conversations in the user's own order on the iPhone (#23285; the web's #21214 / #21215): the
/// sidebar's Recent lists them as the hub's `conversation_order` says, a row pressed and held lifts and moves and the
/// release saves the whole order without opening the row, and the row's menu has Move Up / Move Down and Use Activity
/// Time (with Undo). Against scripts/mock/mock_hub.py with MOCK_RECENT=1 and MOCK_CONVERSATION_ORDER=1 at
/// PERSONA_ORDER_HUB; each test writes the order it starts from. SHOT_DIR keeps screenshots of `testShots`, named
/// SHOT_PREFIX-<what>-SHOT_SUFFIX (the look); SHOT_PREFIX=before starts with no saved order, the activity-time list the
/// app drew before it read the hub's order. With SHOT_DRAG=1 it also holds a drag still after writing
/// `<SHOT_DIR>/<prefix>-drag-<suffix>.ready`, for the run script to shoot the simulator mid-drag.
final class ConversationOrderUITests: XCTestCase {
    private var hub: String!
    private var app: XCUIApplication!

    /// The user's own conversations the mock adds with MOCK_RECENT=1, which this test arranges. Not the mock's first
    /// four: two of those are scheduled tasks' chats, which Recent leaves out (#6228).
    private enum Chat {
        static let trip = "mine0000-0000-4000-8000-000000000000" // the newest
        static let repair = "mine0001-0000-4000-8000-000000000001" // the second newest
        static let water = "mine0002-0000-4000-8000-000000000002" // a day old
        static let spanish = "mine0004-0000-4000-8000-000000000004" // the oldest, a week old
    }

    /// The order the tests start from: the oldest first, then three newer ones in another order than their activity.
    private let seeded = [Chat.spanish, Chat.repair, Chat.trip, Chat.water]

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_ORDER_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py with MOCK_RECENT=1 MOCK_CONVERSATION_ORDER=1 (PERSONA_ORDER_HUB)")
        }
        self.hub = hub
        guard (try call("GET", "/mock/conversation_order"))["order"] != nil else {
            throw XCTSkip("the mock at PERSONA_ORDER_HUB has no conversation order (MOCK_CONVERSATION_ORDER=1)")
        }
        let before = ProcessInfo.processInfo.environment["SHOT_PREFIX"] == "before"
        try call("PUT", "/api/v1/assistant", body: ["conversation_order": before ? [] : seeded])
    }

    // MARK: Helpers

    @discardableResult
    private func call(_ method: String, _ path: String, body: [String: Any]? = nil) throws -> [String: Any] {
        var req = URLRequest(url: URL(string: hub + path)!)
        req.httpMethod = method
        req.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        var out: Data?
        let done = expectation(description: path)
        URLSession.shared.dataTask(with: req) { d, _, _ in out = d; done.fulfill() }.resume()
        wait(for: [done], timeout: 10)
        return (try? JSONSerialization.jsonObject(with: out ?? Data()) as? [String: Any]) ?? [:]
    }

    /// The order the mock keeps now.
    private func savedOrder() throws -> [String] { try call("GET", "/mock/conversation_order")["order"] as? [String] ?? [] }

    /// Each conversation's title by id, as the hub lists them.
    private func titles() throws -> [String: String] {
        let conversations = try call("GET", "/api/v1/assistant")["conversations"] as? [[String: Any]] ?? []
        var out: [String: String] = [:]
        for c in conversations {
            if let id = c["session_id"] as? String, let title = c["title"] as? String { out[id] = title }
        }
        return out
    }

    @MainActor private func launch() {
        app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // The look the run script gave the simulator (no alternate icon, so no icon notice over the shots).
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-newAssistant", "YES", "-dev.openChat", "",
                               "-ui.scheme", "system"]
        app.launchPinned()
    }

    /// Opens the drawer and waits for Recent's rows; returns the All Chats row (there while the drawer is out, under
    /// Recent: below the fold at the largest text sizes).
    @MainActor @discardableResult private func openSidebar() -> XCUIElement {
        let menu = app.buttons["assistant-sidebar-button"].firstMatch
        let all = app.buttons["sidebar-all-chats"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 20), "no sidebar button:\n\(app.debugDescription)")
        sleep(1)
        menu.tapCenter()
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10), "no Recent rows:\n\(app.debugDescription)")
        _ = all.waitForExistence(timeout: 3)
        sleep(1)
        return all
    }

    @MainActor private var rows: XCUIElementQuery { app.buttons.matching(identifier: "sidebar-conversation") }

    /// A drag that keeps moving past the row's lift and its menu's opening, as a finger does (points a second).
    private let dragSpeed = XCUIGestureVelocity(80)

    /// Recent's rows top to bottom.
    @MainActor private func shownRows() -> [XCUIElement] {
        (0..<rows.count).map { rows.element(boundBy: $0) }.filter(\.exists).sorted { $0.frame.minY < $1.frame.minY }
    }

    /// The titles Recent shows, top to bottom (a row's label starts with its title).
    @MainActor private func shownTitles(_ names: [String: String]) -> [String] {
        shownRows().map { row in names.values.filter { row.label.hasPrefix($0) }.max { $0.count < $1.count } ?? row.label }
    }

    @MainActor private func expectRecent(_ ids: [String], _ names: [String: String], _ why: String,
                                         file: StaticString = #filePath, line: UInt = #line) {
        let want = ids.map { names[$0] ?? $0 }
        let end = Date().addingTimeInterval(10)
        var got = shownTitles(names)
        while got.prefix(want.count) != want[...] && Date() < end {
            usleep(300_000)
            got = shownTitles(names)
        }
        XCTAssertEqual(Array(got.prefix(want.count)), want, why, file: file, line: line)
    }

    @MainActor private func menuItem(_ title: String) -> XCUIElement { app.buttons[title].firstMatch }

    @MainActor private func shot(_ name: String) {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["SHOT_DIR"] else { return }
        let prefix = env["SHOT_PREFIX"] ?? "after", suffix = env["SHOT_SUFFIX"] ?? "light"
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: "\(dir)/\(prefix)-\(name)-\(suffix).png"))
    }

    // MARK: Tests

    /// Recent follows the hub's order; a row pressed, held and dragged two rows down lands there, the whole order is
    /// saved (every chat this device lists, the scheduled tasks' too), and the drawer stays out: the release opened
    /// nothing. The finger keeps moving for about two seconds (`dragSpeed`), as a finger does: a quick move that then
    /// holds still can end while the row's menu is still opening, and the menu keeps it (in a probe the quick move failed
    /// 4 of 4 times at one hold time, the steady one moved the row 9 of 9 times at 0.7, 1.0 and 1.5 s).
    @MainActor func testRecentFollowsTheOrderAndAHeldRowMoves() throws {
        let names = try titles()
        launch()
        openSidebar()
        expectRecent(seeded, names, "Recent does not follow the hub's conversation_order")
        let shown = shownRows()
        XCTAssertGreaterThanOrEqual(shown.count, 4)
        let from = shown[0].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        let to = shown[2].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.8))
        from.press(forDuration: 0.7, thenDragTo: to, withVelocity: dragSpeed, thenHoldForDuration: 0.8)
        let end = Date().addingTimeInterval(10)
        var saved = try savedOrder()
        while saved.first == Chat.spanish && Date() < end {
            usleep(300_000)
            saved = try savedOrder()
        }
        XCTAssertEqual(Array(saved.prefix(4)), [Chat.repair, Chat.trip, Chat.spanish, Chat.water],
                       "the held row did not land two rows down")
        XCTAssertGreaterThan(saved.count, 4, "the save left out the conversations the order did not name yet")
        expectRecent([Chat.repair, Chat.trip, Chat.spanish, Chat.water], names, "Recent does not show the saved order")
        XCTAssertTrue(rows.firstMatch.isHittable, "the release opened a conversation: the drawer went away")
    }

    /// All Chats lists by the same order, and a row held there moves the same way, without opening the conversation.
    /// Its rows are high on the screen, so a row's menu opens below it and the drag goes up, away from the menu: a finger
    /// that slides onto an open menu picks along its items, as any iOS menu does.
    @MainActor func testAllChatsFollowsTheOrderAndAHeldRowMoves() throws {
        launch()
        // Under Recent's five rows All Chats is below the fold, and the lazy list has not made its row yet: scroll to it.
        let all = openSidebar()
        for _ in 0..<4 where !(all.exists && all.isHittable) {
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.75))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.4)))
            sleep(1)
        }
        all.tap()
        let rows = app.buttons.matching(identifier: "auto-conversation")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10), "All Chats did not open:\n\(app.debugDescription)")
        sleep(1)
        let shown = (0..<rows.count).map { rows.element(boundBy: $0) }.filter(\.exists).sorted { $0.frame.minY < $1.frame.minY }
        XCTAssertGreaterThanOrEqual(shown.count, 4)
        let names = try titles()
        XCTAssertTrue(shown[0].label.hasPrefix(names[Chat.spanish] ?? "?"), "All Chats does not start with the order's first chat")
        XCTAssertTrue(shown[3].label.hasPrefix(names[Chat.water] ?? "?"), "All Chats does not list the order's fourth chat fourth")
        shown[3].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.7, thenDragTo: shown[1].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.2)),
                   withVelocity: dragSpeed, thenHoldForDuration: 0.8)
        let end = Date().addingTimeInterval(10)
        var saved = try savedOrder()
        while Array(saved.prefix(4)) == seeded && Date() < end {
            usleep(300_000)
            saved = try savedOrder()
        }
        XCTAssertEqual(Array(saved.prefix(4)), [Chat.spanish, Chat.water, Chat.repair, Chat.trip],
                       "the held row did not land two rows up in All Chats")
        XCTAssertTrue(rows.firstMatch.exists, "the release opened a conversation: All Chats went away")
    }

    /// The row menu: Move Up and Move Down move a row one place (disabled at either end), Use Activity Time goes back to
    /// activity time, and its Undo brings the order back.
    @MainActor func testRowMenuMovesAndResetsWithUndo() throws {
        let names = try titles()
        launch()
        openSidebar()
        expectRecent(seeded, names, "Recent does not follow the hub's conversation_order")
        shownRows()[1].press(forDuration: 1.0)
        XCTAssertTrue(menuItem("上移").waitForExistence(timeout: 5), "no Move Up in the row's menu:\n\(app.debugDescription)")
        XCTAssertTrue(menuItem("下移").exists, "no Move Down in the row's menu")
        XCTAssertTrue(menuItem("恢复按时间排序").exists, "no Use Activity Time while the order is the user's own")
        menuItem("上移").tap()
        expectRecent([Chat.repair, Chat.spanish, Chat.trip, Chat.water], names, "Move Up did not move the row one place")
        XCTAssertEqual(Array(try savedOrder().prefix(4)), [Chat.repair, Chat.spanish, Chat.trip, Chat.water])
        shownRows()[0].press(forDuration: 1.0)
        XCTAssertTrue(menuItem("上移").waitForExistence(timeout: 5))
        XCTAssertFalse(menuItem("上移").isEnabled, "Move Up is offered on the first row")
        menuItem("恢复按时间排序").tap()
        let undo = app.buttons["撤销"].firstMatch
        XCTAssertTrue(undo.waitForExistence(timeout: 10), "no Undo after Use Activity Time:\n\(app.debugDescription)")
        XCTAssertEqual(try savedOrder(), [], "Use Activity Time did not clear the order")
        undo.tap()
        let end = Date().addingTimeInterval(10)
        while (try savedOrder()).isEmpty && Date() < end { usleep(300_000) }
        XCTAssertEqual(Array(try savedOrder().prefix(4)), [Chat.repair, Chat.spanish, Chat.trip, Chat.water], "Undo did not bring the order back")
    }

    /// The review screenshots (SHOT_DIR): the sidebar's Recent; with SHOT_DRAG=1 a row held mid-drag (recorded by the
    /// run script, which the marker file starts) and the list after the drop, whose saved order goes to a `.result`
    /// file; then a row's menu. SHOT_PREFIX=before takes the list only.
    @MainActor func testShots() throws {
        let env = ProcessInfo.processInfo.environment
        guard let dir = env["SHOT_DIR"] else { throw XCTSkip("SHOT_DIR: where the screenshots go") }
        launch()
        openSidebar()
        sleep(2)
        shot("list")
        guard env["SHOT_PREFIX"] != "before" else { return }
        if env["SHOT_DRAG"] == "1" {
            let shown = shownRows()
            let name = "\(dir)/\(env["SHOT_PREFIX"] ?? "after")-drag-\(env["SHOT_SUFFIX"] ?? "light")"
            FileManager.default.createFile(atPath: name + ".ready", contents: Data())
            sleep(1) // the recording has started
            shown[0].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                .press(forDuration: 1.0, thenDragTo: shown[2].coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.8)),
                       withVelocity: dragSpeed, thenHoldForDuration: 2)
            sleep(3)
            let saved = try savedOrder()
            try? "moved=\(saved.first != Chat.spanish) order=\(saved.prefix(4).map { String($0.prefix(8)) })\n"
                .write(toFile: name + ".result", atomically: true, encoding: .utf8)
            shot("dropped")
        }
        shownRows()[1].press(forDuration: 1.0)
        sleep(2)
        shot("menu")
    }
}
