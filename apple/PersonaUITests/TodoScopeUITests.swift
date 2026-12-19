import XCTest

/// Run with MOCK_TODO_LIST=calm MOCK_LEADERS=1 and TEST_RUNNER_PERSONA_TODO_SCOPE_HUB=<mock URL>.
final class TodoScopeUITests: XCTestCase {
    @MainActor func testScopeFollowsViewAndGroupingAndSurvivesRelaunch() async throws {
        guard let hub = ProcessInfo.processInfo.environment["PERSONA_TODO_SCOPE_HUB"] else {
            throw XCTSkip("Needs the To-dos mock hub")
        }
        continueAfterFailure = false
        let day = DateFormatter()
        day.locale = Locale(identifier: "en_US_POSIX")
        day.dateFormat = "yyyy-MM-dd"
        for id in ["tl_nas", "tl_inbox"] {
            var request = URLRequest(url: try XCTUnwrap(URL(string: "\(hub)/api/v1/todos/\(id)")))
            request.httpMethod = "PATCH"
            request.setValue("Bearer mock", forHTTPHeaderField: "Authorization")
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try JSONEncoder().encode(["due_date": day.string(from: .now)])
            let (_, response) = try await URLSession.shared.data(for: request)
            XCTAssertEqual((response as? HTTPURLResponse)?.statusCode, 200)
        }

        let app = XCUIApplication()
        let encodedHub = try XCTUnwrap(hub.addingPercentEncoding(withAllowedCharacters: .alphanumerics))
        app.launchArguments = ["-pairURL", "persona://pair?url=\(encodedHub)&token=mock",
                               "-tab", "assistant", "-openShellPage", "todos", "-calendarStartsAt", "day",
                               "-todos.filter", "all", "-todos.calendar.showDone", "NO",
                               "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launchPinned()

        let scope = app.buttons["todos.scope"]
        XCTAssertTrue(scope.waitForExistence(timeout: 60))
        XCTAssertEqual(scope.value as? String, "全部")
        let list = app.buttons["列表"]
        if !list.isSelected { list.tap() }
        let grouping = app.buttons["todos.grouping"]
        func choose(_ label: String, in menu: XCUIElement) {
            menu.tap()
            let choice = app.buttons[label].firstMatch
            XCTAssertTrue(choice.waitForExistence(timeout: 10))
            choice.tap()
        }
        func row(_ id: String) -> XCUIElement {
            app.descendants(matching: .any)["todos.row.\(id)"].firstMatch
        }
        func entry(_ title: String) -> XCUIElement {
            app.descendants(matching: .any)
                .matching(NSPredicate(format: "label BEGINSWITH %@", title + ",")).firstMatch
        }

        choose("状态", in: grouping)
        choose("个人", in: scope)
        XCTAssertTrue(row("tl_nas").waitForExistence(timeout: 15))
        XCTAssertFalse(row("tl_inbox").exists)

        choose("常驻", in: grouping)
        XCTAssertTrue(app.descendants(matching: .any)["todos.direction"].firstMatch.waitForExistence(timeout: 10))
        XCTAssertTrue(row("tl_nas").exists)
        XCTAssertFalse(row("lead_review").exists)
        XCTAssertEqual(scope.value as? String, "个人")

        app.buttons["日历"].tap()
        let personal = entry("给 NAS 配自动备份")
        let work = entry("收件箱分拣加批量操作")
        XCTAssertTrue(personal.waitForExistence(timeout: 10))
        XCTAssertFalse(work.exists)
        choose("工作", in: scope)
        XCTAssertTrue(work.waitForExistence(timeout: 10))
        XCTAssertFalse(personal.exists)

        app.terminate()
        app.launchPinned()
        XCTAssertTrue(scope.waitForExistence(timeout: 30))
        XCTAssertEqual(scope.value as? String, "工作")
        XCTAssertTrue(work.waitForExistence(timeout: 10))
        XCTAssertFalse(personal.exists)

        list.tap()
        XCTAssertTrue(row("lead_review").waitForExistence(timeout: 10))
        XCTAssertFalse(row("tl_nas").exists)

        app.buttons["新建待办"].tap()
        let title = app.textFields["标题"]
        XCTAssertTrue(title.waitForExistence(timeout: 10))
        title.tap()
        title.typeText("Example personal reminder")
        app.buttons["todo.create.add"].tap()
        let showAll = app.buttons["toast-action"]
        XCTAssertTrue(showAll.waitForExistence(timeout: 10))
        XCTAssertEqual(scope.value as? String, "工作")
        showAll.tap()
        XCTAssertEqual(scope.value as? String, "全部")
    }
}
