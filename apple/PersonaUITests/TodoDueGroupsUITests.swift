import XCTest

/// By Due Date on the To-dos list (#19376) against scripts/mock/mock_hub.py with `MOCK_TODO_BOARD=1`
/// (`TEST_RUNNER_PERSONA_MOCK_HUB=<mock URL>`): grouped by due date, the list draws the hub's buckets in its order,
/// Overdue, Today and Later, each headed by the hub's number, with an overdue to-do under Overdue and the undated ones
/// last under Later; the Group By menu offers By Due Date. Which to-do is in which bucket depends on the hour the mock
/// started (`todo_board_mock.py`), so the test reads the buckets from the mock. `TEST_RUNNER_PERSONA_SHOTS=<dir>` keeps
/// todo-due-<look>-list.png, -list-scrolled.png (when the list is longer than the screen) and -menu.png; the app
/// follows the simulator's look (`-ui.scheme system`, set with `simctl ui <udid> appearance`), which
/// `TEST_RUNNER_PERSONA_SHOTS_APPEARANCE=light|dark` names.
final class TodoDueGroupsUITests: XCTestCase {
    private var hub = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
        guard let h = ProcessInfo.processInfo.environment["PERSONA_MOCK_HUB"] else {
            throw XCTSkip("needs scripts/mock/mock_hub.py (PERSONA_MOCK_HUB)")
        }
        hub = h
    }

    @MainActor func testTheListGroupsByTheHubsDueBuckets() throws {
        let buckets = dueBuckets()
        guard !buckets.isEmpty else { throw XCTSkip("needs MOCK_TODO_BOARD=1") }
        XCTAssertEqual(buckets.map { $0.key }, ["overdue", "due_today", "later"], "the hub lists every bucket, in order")
        let overdueIDs = try XCTUnwrap(buckets.first { $0.key == "overdue" }?.ids)
        let laterIDs = try XCTUnwrap(buckets.first { $0.key == "later" }?.ids)
        let late = try XCTUnwrap(overdueIDs.first, "the mock has an overdue to-do")
        let last = try XCTUnwrap(laterIDs.last, "the mock has a to-do without a due date")

        let app = XCUIApplication()
        let pair = "persona://pair?url=" + hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics)! + "&token=mock"
        // The list, whatever view, scope, filter or order an earlier test left (each device keeps them).
        app.launchArguments = ["-pairURL", pair, "-tab", "assistant", "-openAssistantPage", "todos", "-todos.view", "list",
                               "-todos.grouping", "due", "-todos.scope", "all", "-todos.filter", "all",
                               "-todos.sort", "recent", "-ui.scheme", "system"]
        app.launchPinned()

        let overdue = header("overdue", in: app), today = header("due_today", in: app), later = header("later", in: app)
        XCTAssertTrue(overdue.waitForExistence(timeout: 60), "no Overdue section:\n\(app.debugDescription)")
        XCTAssertTrue(today.waitForExistence(timeout: 10), "no Today section:\n\(app.debugDescription)")
        for (element, bucket) in [(overdue, "overdue"), (today, "due_today")] {
            let count = try XCTUnwrap(buckets.first { $0.key == bucket }?.count)
            XCTAssertTrue(element.label.hasSuffix(String(count)), "\(bucket) does not say the hub's \(count): \(element.label)")
        }
        XCTAssertFalse(app.descendants(matching: .any)["todos.section.working"].exists, "the status sections are still drawn")

        // The overdue to-do sits under Overdue, above Today.
        let lateRow = row(late, in: app)
        XCTAssertTrue(lateRow.waitForExistence(timeout: 10), "the overdue to-do \(late) is not listed")
        XCTAssertLessThan(overdue.frame.minY, today.frame.minY, "Overdue comes before Today")
        XCTAssertGreaterThanOrEqual(lateRow.frame.minY, overdue.frame.maxY - 1, "\(late) is above Overdue's title")
        XCTAssertLessThanOrEqual(lateRow.frame.maxY, today.frame.minY + 1, "\(late) is under Today, not Overdue")
        shot(app, "list")

        // Later comes after Today, and ends with the to-dos without a due date.
        let list = app.collectionViews.firstMatch
        let lastRow = row(last, in: app)
        var scrolled = false
        for _ in 0..<12 where !(visible(later, in: app) && visible(lastRow, in: app)) {
            list.swipeUp(velocity: .slow)
            scrolled = true
        }
        XCTAssertTrue(visible(later, in: app), "no Later section:\n\(app.debugDescription)")
        XCTAssertTrue(visible(lastRow, in: app), "the undated \(last) is not listed")
        if today.exists, !today.frame.isEmpty { XCTAssertLessThan(today.frame.minY, later.frame.minY, "Today comes before Later") }
        let laterCount = try XCTUnwrap(buckets.first { $0.key == "later" }?.count)
        XCTAssertTrue(later.label.hasSuffix(String(laterCount)), "Later does not say the hub's \(laterCount): \(later.label)")
        XCTAssertGreaterThanOrEqual(lastRow.frame.minY, later.frame.maxY - 1, "\(last) is not under Later")
        if scrolled { shot(app, "list-scrolled") }

        // The Group By menu offers it, and says it is the one shown.
        for _ in 0..<12 where !visible(overdue, in: app) { list.swipeDown(velocity: .slow) }
        let grouping = app.buttons["todos.grouping"]
        XCTAssertTrue(grouping.waitForExistence(timeout: 10), app.debugDescription)
        grouping.tap()
        let byDue = app.buttons.matching(NSPredicate(format: "label IN %@", ["截止日期", "Due Date", "期限"])).firstMatch // i18n-ignore
        XCTAssertTrue(byDue.waitForExistence(timeout: 10), "Group By does not offer Due Date:\n\(app.debugDescription)")
        shot(app, "menu")
        byDue.tap()
        XCTAssertTrue(overdue.waitForExistence(timeout: 10), "choosing Due Date again left the buckets")
    }

    // MARK: Helpers

    @MainActor private func header(_ key: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)["todos.due.\(key)"].firstMatch
    }

    @MainActor private func row(_ id: String, in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)["todos.row.\(id)"].firstMatch
    }

    /// On screen whole: a List keeps no row far off screen, and one just off it may still be in the tree.
    @MainActor private func visible(_ element: XCUIElement, in app: XCUIApplication) -> Bool {
        element.exists && !element.frame.isEmpty && app.windows.firstMatch.frame.contains(element.frame)
    }

    /// The board's buckets as the mock serves them now: each key, its number and its to-dos in order.
    private func dueBuckets() -> [(key: String, count: Int, ids: [String])] {
        guard let data = try? Data(contentsOf: URL(string: hub + "/api/v1/todos")!),
              let list = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let due = (list["board"] as? [String: Any])?["due"] as? [String: Any],
              let groups = due["groups"] as? [[String: Any]] else { return [] }
        return groups.map { ($0["key"] as? String ?? "", $0["total_count"] as? Int ?? -1, $0["todo_ids"] as? [String] ?? []) }
    }

    @MainActor private func shot(_ app: XCUIApplication, _ name: String) {
        let look = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] ?? "light"
        let screen = app.screenshot()
        let a = XCTAttachment(screenshot: screen)
        a.name = "todo-due-\(look)-\(name) \(UITestStyle.name)"
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] {
            try? screen.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("todo-due-\(look)-\(name).png"))
        }
    }
}
